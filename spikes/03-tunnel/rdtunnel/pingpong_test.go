package rdtunnel

// remotedialer v0.6.2 第三处竞争（ping、pong 处理函数不持锁调 SetWriteDeadline）在包装层规避的
// 回归用例，与 rdrepro 的 TestPingPongWriteDeadline 同构：会话上有几条流两个方向持续写 1 KiB，
// 持续两个以上的 ping 周期（PingWriteInterval 为 5 秒，两端都发 ping）。用 go test -race 运行，
// 有竞争报告即失败。
//
//   - TestPingPongNoRace：agent 直接连到网关副本 A，A 经会话拨号。
//   - TestPingPongNoRacePeer：agent 连到 A，副本 B 经 peer 链路拨号（链路两端同样换了处理函数）。
//   - 对照：V03_LIBRARY_HANDLERS=1 时保留库的处理函数，同一个用例应当报出竞争（见 scripts/wrap-races.sh）。
//   - TestWriteTimeout：换掉处理函数之后，写超时由 writeTimeoutConn 给出。
//   - TestPeerRegistryAndDuplicate：会话登记经 peer 链路传播；另一个副本上的重复登记被拒绝。
//
// V03_PINGPONG_DUR 改写流量的时长（默认 15 秒；超过 PingWaitDuration 的 60 秒时，同时验证读超时
// 照常被延长、会话不断开）。

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/agentsim"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

func TestMain(m *testing.M) {
	if os.Getenv("V03_LIBRARY_HANDLERS") == "1" {
		libraryHandlers = true
	}
	os.Exit(m.Run())
}

func pingPongDuration() time.Duration {
	if v := os.Getenv("V03_PINGPONG_DUR"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return 15 * time.Second
}

// echoListener 是 agent 一侧的本地目标：原样回写。
func echoListener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	return ln
}

// echoConnector 返回一个本地拨号接到 echo 的 agent。
func (f *fixture) echoConnector(t *testing.T, id string, echo net.Listener) *Connector {
	c := f.connector(t, id)
	c.testLocalDial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", echo.Addr().String())
	}
	return c
}

// pumpEcho 在 dial 得到的 streams 条流上两个方向持续写 1 KiB，直到 dur 结束；核对回写的数据。
func pumpEcho(t *testing.T, dial func() (net.Conn, error), streams int, dur time.Duration) (read int64) {
	t.Helper()
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64)
	stop := time.Now().Add(dur)
	var wg sync.WaitGroup
	var nread, bad, werr atomic.Int64
	for k := 0; k < streams; k++ {
		c, err := dial()
		if err != nil {
			t.Fatalf("dial stream %d: %v", k, err)
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			for time.Now().Before(stop) {
				if _, err := c.Write(payload); err != nil {
					werr.Add(1)
					break
				}
			}
			time.Sleep(time.Second) // 让回写读完
			c.Close()
		}()
		go func() {
			defer wg.Done()
			buf := make([]byte, len(payload))
			off := 0
			for {
				n, err := c.Read(buf[off:])
				for i := 0; i < n; i++ {
					if buf[off+i] != payload[(off+i)%len(payload)] {
						bad.Add(1)
						break
					}
				}
				off = (off + n) % len(payload)
				nread.Add(int64(n))
				if err != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
	t.Logf("streams=%d dur=%s read=%d corrupt=%d writeErrs=%d", streams, dur, nread.Load(), bad.Load(), werr.Load())
	if nread.Load() == 0 || bad.Load() != 0 || werr.Load() != 0 {
		t.Fatalf("data path failed: read=%d corrupt=%d writeErrs=%d", nread.Load(), bad.Load(), werr.Load())
	}
	return nread.Load()
}

// echoOnce 经 dial 发 4 个字节并读回，核对会话仍可用。
func echoOnce(t *testing.T, dial func() (net.Conn, error)) {
	t.Helper()
	c, err := dial()
	if err != nil {
		t.Fatalf("dial after load: %v", err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatalf("write after load: %v", err)
	}
	b := make([]byte, 4)
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "ping" {
		t.Fatalf("echo after load: %q %v", b, err)
	}
}

func TestPingPongNoRace(t *testing.T) {
	f := newFixture(t, 1)
	echo := echoListener(t)
	id := pki.ClusterID(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := f.echoConnector(t, id, echo)
	done := make(chan struct{})
	go func() { defer close(done); _ = a.Serve(ctx, http.NotFoundHandler()) }()
	waitFor(t, "session", func() bool { return f.srv.Connected(tunnel.ClusterID(id)) && a.Connected() })
	connects := a.Connects.Load()

	dial := func() (net.Conn, error) { return f.srv.Dial(ctx, tunnel.ClusterID(id)) }
	pumpEcho(t, dial, 8, pingPongDuration())
	echoOnce(t, dial)
	if a.Connects.Load() != connects {
		t.Fatalf("session reconnected during the test (%d -> %d)", connects, a.Connects.Load())
	}
	cancel()
	<-done
}

// peerPair 起两个副本 A、B：A 的公共端口接 agent；两边的 peer 端口互相建链路。
type peerPair struct {
	a      *fixture
	b      *Server
	cancel context.CancelFunc
}

func newPeerPair(t *testing.T, n int) *peerPair {
	t.Helper()
	fa := newFixture(t, n)
	agentCAs, _ := pki.Pool(fa.dir, "agent-ca")
	gwCAs, _ := pki.Pool(fa.dir, "gateway-ca")
	b := NewServer("gw-b", agentCAs, fa.gwCert, gwCAs)
	fa.srv.ReplicaID = "gw-a"
	peerTS := func(s *Server) *httptest.Server {
		ts := httptest.NewUnstartedServer(s.PeerHandler())
		ts.Listener = WrapListener(ts.Listener)
		ts.TLS = &tls.Config{Certificates: []tls.Certificate{fa.gwCert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: gwCAs}
		ts.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context { return WithConn(ctx, c) }
		ts.StartTLS()
		t.Cleanup(ts.Close)
		return ts
	}
	pa, pb := peerTS(fa.srv), peerTS(b)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	fa.srv.AddPeer(ctx, "gw-b", pb.Listener.Addr().String())
	b.AddPeer(ctx, "gw-a", pa.Listener.Addr().String())
	waitFor(t, "peer links", func() bool { return fa.srv.PeerStatus()["gw-b"] >= 0 && b.PeerStatus()["gw-a"] >= 0 })
	return &peerPair{a: fa, b: b, cancel: cancel}
}

func TestPingPongNoRacePeer(t *testing.T) {
	pp := newPeerPair(t, 1)
	echo := echoListener(t)
	id := pki.ClusterID(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := pp.a.echoConnector(t, id, echo)
	done := make(chan struct{})
	go func() { defer close(done); _ = a.Serve(ctx, http.NotFoundHandler()) }()
	waitFor(t, "session on A seen by B", func() bool { return pp.b.Connected(tunnel.ClusterID(id)) && a.Connected() })
	if pp.b.LocalCount() != 0 {
		t.Fatal("B should not hold the session")
	}
	connects := a.Connects.Load()
	dial := func() (net.Conn, error) { return pp.b.Dial(ctx, tunnel.ClusterID(id)) }
	pumpEcho(t, dial, 8, pingPongDuration())
	echoOnce(t, dial)
	if a.Connects.Load() != connects {
		t.Fatalf("session reconnected during the test (%d -> %d)", connects, a.Connects.Load())
	}
	if pp.b.Stats.DialViaPeer.Load() == 0 || pp.a.srv.Stats.PeerServed.Load() == 0 {
		t.Fatalf("dials did not go through the peer link: viaPeer=%d served=%d", pp.b.Stats.DialViaPeer.Load(), pp.a.srv.Stats.PeerServed.Load())
	}
	cancel()
	<-done
}

// TestPeerRegistryAndDuplicate：A 上的会话经登记出现在 B；同一张证书再连 B 被拒绝（409）；
// agent 断开后 B 的登记随之清掉。
func TestPeerRegistryAndDuplicate(t *testing.T) {
	pp := newPeerPair(t, 1)
	id := pki.ClusterID(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := pp.a.connector(t, id)
	done := make(chan struct{})
	go func() { defer close(done); _ = a.Serve(ctx, agentsim.Handler(id, nil, &agentsim.Stats{})) }()
	waitFor(t, "registry on B", func() bool { return pp.b.Connected(tunnel.ClusterID(id)) })

	// B 的公共端口
	mux := http.NewServeMux()
	mux.Handle("/agent/v1/tunnel", pp.b.AgentHandler())
	entry, _ := pki.LoadPair(pp.a.dir, "entry")
	tsb := httptest.NewUnstartedServer(mux)
	tsb.Listener = WrapListener(tsb.Listener)
	tsb.TLS = &tls.Config{Certificates: []tls.Certificate{entry}, ClientAuth: tls.RequestClientCert}
	tsb.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context { return WithConn(ctx, c) }
	tsb.StartTLS()
	defer tsb.Close()
	cert, _ := pki.AgentPair(pp.a.dir, id)
	gwCAs, _ := pki.Pool(pp.a.dir, "gateway-ca")
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: gwCAs, ServerName: "hub.v03.test"}}
	_, resp, err := d.Dial("wss://"+tsb.Listener.Addr().String()+"/agent/v1/tunnel", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate on peer: err=%v resp=%v, want 409", err, resp)
	}
	if pp.b.Stats.RejectedDup.Load() != 1 {
		t.Fatalf("rejectedDup on B = %d", pp.b.Stats.RejectedDup.Load())
	}
	cancel()
	<-done
	waitFor(t, "registry cleared on B", func() bool { return !pp.b.Connected(tunnel.ClusterID(id)) })
}

// freezeProxy 是 agent 与网关之间的 TCP 转发，可以冻结（停止转发、不关连接）。
type freezeProxy struct {
	ln     net.Listener
	target string
	frozen atomic.Bool
}

func (p *freezeProxy) run() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			u, err := net.Dial("tcp", p.target)
			if err != nil {
				c.Close()
				return
			}
			cp := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					for p.frozen.Load() {
						time.Sleep(10 * time.Millisecond)
					}
					n, err := src.Read(buf)
					if n > 0 {
						for p.frozen.Load() {
							time.Sleep(10 * time.Millisecond)
						}
						if _, werr := dst.Write(buf[:n]); werr != nil {
							break
						}
					}
					if err != nil {
						break
					}
				}
				dst.Close()
				src.Close()
			}
			go cp(u, c)
			cp(c, u)
		}()
	}
}

// sinkListener 是 agent 一侧的本地目标：读掉一切（不回写，agent 一侧的读缓冲不会积压到触发反压）。
func sinkListener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); c.Close() }()
		}
	}()
	return ln
}

// TestWriteTimeout：会话两端之间的网络冻结后，网关一侧持续写的流在 WriteTimeout 左右收到错误，
// 会话随之结束；解冻后 agent 重新连上。处理函数换掉之后，写超时只来自 writeTimeoutConn。
func TestWriteTimeout(t *testing.T) {
	old := WriteTimeout()
	SetWriteTimeout(2 * time.Second)
	defer SetWriteTimeout(old)

	f := newFixture(t, 1)
	sink := sinkListener(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	px := &freezeProxy{ln: ln, target: f.ts.Listener.Addr().String()}
	go px.run()

	id := pki.ClusterID(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := f.echoConnector(t, id, sink)
	a.URL = "wss://" + ln.Addr().String() + "/agent/v1/tunnel"
	done := make(chan struct{})
	go func() { defer close(done); _ = a.Serve(ctx, http.NotFoundHandler()) }()
	waitFor(t, "session", func() bool { return f.srv.Connected(tunnel.ClusterID(id)) })

	c, err := f.srv.Dial(ctx, tunnel.ClusterID(id))
	if err != nil {
		t.Fatal(err)
	}
	before := WriteTimeouts()
	werrc := make(chan error, 1)
	var frozenAt atomic.Int64
	go func() {
		payload := make([]byte, 32<<10)
		for {
			if _, err := c.Write(payload); err != nil {
				werrc <- err
				return
			}
		}
	}()
	time.Sleep(300 * time.Millisecond)
	px.frozen.Store(true)
	frozenAt.Store(time.Now().UnixNano())
	var werr error
	select {
	case werr = <-werrc:
	case <-time.After(30 * time.Second):
		t.Fatal("no write error within 30s of freezing")
	}
	el := time.Since(time.Unix(0, frozenAt.Load()))
	t.Logf("write error %s after freezing: %v; writeTimeouts +%d", el.Round(time.Millisecond), werr, WriteTimeouts()-before)
	if el > 15*time.Second {
		t.Fatalf("write error took %s, want about the write timeout (%s)", el, WriteTimeout())
	}
	if WriteTimeouts()-before == 0 {
		t.Fatal("error did not come from the write timeout")
	}
	waitFor(t, "gateway session gone", func() bool { return f.srv.LocalCount() == 0 })
	px.frozen.Store(false)
	deadline := time.Now().Add(20 * time.Second)
	for !f.srv.Connected(tunnel.ClusterID(id)) {
		if time.Now().After(deadline) {
			t.Fatal("agent did not reconnect after unfreezing")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
}
