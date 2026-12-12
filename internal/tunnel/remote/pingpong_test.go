/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package remote

// remotedialer v0.6.2 第三处竞争（ping、pong 处理函数不持锁调 SetWriteDeadline）在包装层规避的回归用例，与
// upstream_repro_test.go 的 TestUpstreamPingPongWriteDeadline 同构：会话上有几条流两个方向持续写 1 KiB，持续
// 两个以上的 ping 周期（PingWriteInterval 为 5 秒，两端都发 ping）。用 go test -race 运行，有竞争报告即失败。
//
//   - TestPingPongNoRace：agent 直接连到网关副本 A，A 经会话拨号。
//   - TestPingPongNoRacePeer：agent 连到 A，副本 B 经 peer 链路拨号（链路两端同样换了处理函数）。
//   - 对照：MATR_TUNNEL_LIBRARY_HANDLERS=1 时保留库的处理函数，同一个用例应当报出竞争。
//   - TestWriteTimeout：换掉处理函数之后，写超时由 writeTimeoutConn 给出。
//   - TestPeerRegistryAndDuplicate：会话登记经 peer 链路传播；另一个副本上的重复登记被拒绝。
//
// MATR_TUNNEL_PINGPONG_DURATION 改写流量的时长（默认 -race 下 12 秒，否则 6 秒；超过 PingWaitDuration 的
// 60 秒时，同时验证读超时照常被延长、会话不断开）。

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"matrspace.com/matrspace/internal/tunnel"
)

func pingPongDuration() time.Duration {
	def := 6 * time.Second
	if raceEnabled {
		def = 12 * time.Second
	}
	return envDuration("MATR_TUNNEL_PINGPONG_DURATION", def)
}

// pumpEcho 在 dial 得到的 streams 条流上两个方向持续写 1 KiB，直到 dur 结束；核对回写的数据。流停住时
// 看门狗（bulkWatch）打印全部协程的栈、关掉流并失败，不会一直挂到测试超时。
func pumpEcho(t *testing.T, dial func() (net.Conn, error), streams int, dur time.Duration) {
	t.Helper()
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64)
	stop := time.Now().Add(dur)
	var wg sync.WaitGroup
	var nread, bad, werr atomic.Int64
	var p progress
	var closers []io.Closer
	for k := 0; k < streams; k++ {
		c, err := dial()
		if err != nil {
			t.Fatalf("拨第 %d 条流：%v", k, err)
		}
		closers = append(closers, c)
		wg.Add(2)
		go func() {
			defer wg.Done()
			for time.Now().Before(stop) {
				if _, err := c.Write(payload); err != nil {
					werr.Add(1)
					break
				}
				p.add(len(payload))
			}
			time.Sleep(time.Second) // 让回写读完
			_ = c.Close()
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
				p.add(n)
				if err != nil {
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	if !bulkWatch(t, done, &p, dur+bulkLimit, closers...) {
		t.FailNow()
	}
	t.Logf("streams=%d dur=%s read=%d corrupt=%d writeErrs=%d", streams, dur, nread.Load(), bad.Load(), werr.Load())
	if nread.Load() == 0 || bad.Load() != 0 || werr.Load() != 0 {
		t.Fatalf("数据通路出错：read=%d corrupt=%d writeErrs=%d", nread.Load(), bad.Load(), werr.Load())
	}
}

// echoOnce 经 dial 发 4 个字节并读回，核对会话仍可用。
func echoOnce(t *testing.T, dial func() (net.Conn, error)) {
	t.Helper()
	c, err := dial()
	if err != nil {
		t.Fatalf("压测之后拨号：%v", err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatalf("压测之后写：%v", err)
	}
	b := make([]byte, 4)
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "ping" {
		t.Fatalf("压测之后回显：%q %v", b, err)
	}
}

func TestPingPongNoRace(t *testing.T) {
	f := newFixture(t)
	echo := echoListener(t)
	id := clusterID(1)
	a := f.connector(t, id)
	localTo(a, echo)
	run(t, a, http.NotFoundHandler())
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) && a.Connected() })
	connects := a.connects.Load()

	dial := func() (net.Conn, error) { return f.srv.Dial(context.Background(), id) }
	pumpEcho(t, dial, 8, pingPongDuration())
	echoOnce(t, dial)
	if a.connects.Load() != connects {
		t.Fatalf("测试期间会话重连了（%d → %d）", connects, a.connects.Load())
	}
}

// peerPair 是两个副本 A、B：A 的公共端口接 agent；两边的 peer 端口互相建链路。
type peerPair struct {
	a *fixture
	b *Server
}

func newPeerPair(t *testing.T) *peerPair {
	t.Helper()
	p := newTestPKI(t)
	fa := newFixtureWithPKI(t, p, true, func(o *Options) { o.ReplicaID = "gw-a"; o.Peer = p.peerOptions() })
	b, err := NewServer(Options{ReplicaID: "gw-b", Authenticate: p.authenticate, Peer: p.peerOptions()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = b.Shutdown(ctx)
	})
	pa, pb := peerServer(t, fa.srv, p), peerServer(t, b, p)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := fa.srv.AddPeer(ctx, "gw-b", pb.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if err := b.AddPeer(ctx, "gw-a", pa.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "peer 链路", func() bool { return fa.srv.PeerStatus()["gw-b"] >= 0 && b.PeerStatus()["gw-a"] >= 0 })
	return &peerPair{a: fa, b: b}
}

// peerServer 起 s 的 peer 端口：与生产一样包 WrapListener、用 PeerServerTLSConfig。
func peerServer(t *testing.T, s *Server, p *testPKI) *httptest.Server {
	t.Helper()
	ts := httptest.NewUnstartedServer(s.PeerHandler())
	ts.Listener = WrapListener(ts.Listener)
	ts.TLS = PeerServerTLSConfig(p.peerOptions())
	// httptest 在没有 Certificates 时塞进它自己的证书；生产的监听只有 GetCertificate。
	ts.TLS.Certificates = []tls.Certificate{*p.gateway}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

func TestPingPongNoRacePeer(t *testing.T) {
	pp := newPeerPair(t)
	echo := echoListener(t)
	id := clusterID(1)
	a := pp.a.connector(t, id)
	localTo(a, echo)
	run(t, a, http.NotFoundHandler())
	waitFor(t, "B 看到 A 上的会话", func() bool { return pp.b.Connected(id) && a.Connected() })
	if len(pp.b.LocalSessions()) != 0 {
		t.Fatal("B 不应持有会话")
	}
	connects := a.connects.Load()
	dial := func() (net.Conn, error) { return pp.b.Dial(context.Background(), id) }
	pumpEcho(t, dial, 8, pingPongDuration())
	echoOnce(t, dial)
	if a.connects.Load() != connects {
		t.Fatalf("测试期间会话重连了（%d → %d）", connects, a.connects.Load())
	}
	viaPeer := counter(pp.b.m.dials.WithLabelValues("peer", dialOK))
	served := counter(pp.a.srv.m.peerServed)
	if viaPeer == 0 || served == 0 {
		t.Fatalf("拨号没有经过 peer 链路：viaPeer=%d served=%d", viaPeer, served)
	}
}

// TestPeerRegistryAndDuplicate：A 上的会话经登记出现在 B；同一张证书再连 B 被拒绝（409）；agent 断开后 B 的
// 登记随之清掉。
func TestPeerRegistryAndDuplicate(t *testing.T) {
	pp := newPeerPair(t)
	id := clusterID(1)
	watchCtx, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	events := pp.b.Watch(watchCtx, id)

	stop := run(t, pp.a.connector(t, id), agentHandler(id))
	waitFor(t, "B 上的登记", func() bool { return pp.b.Connected(id) })
	expectEvent(t, events, tunnel.SessionConnected)

	// B 的公共端口
	mux := http.NewServeMux()
	mux.Handle("/agent/v1/tunnel", pp.b.AgentHandler())
	tsb := httptest.NewUnstartedServer(mux)
	tsb.Listener = WrapListener(tsb.Listener)
	tsb.TLS = &tls.Config{Certificates: []tls.Certificate{*pp.a.pki.entry}, ClientAuth: tls.RequestClientCert}
	tsb.StartTLS()
	defer tsb.Close()
	cert := pp.a.pki.agentCert(t, id)
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: pp.a.pki.roots}}
	_, status, _, err := wsDial(&d, "wss://"+tsb.Listener.Addr().String()+"/agent/v1/tunnel", nil)
	if err == nil || status != http.StatusConflict {
		t.Fatalf("peer 上的重复会话：err=%v status=%d，期望 409", err, status)
	}
	if got := counter(pp.b.m.rejected.WithLabelValues(rejectDuplicate)); got != 1 {
		t.Fatalf("B 的 rejected{duplicate} = %d", got)
	}
	stop()
	waitFor(t, "B 清掉登记", func() bool { return !pp.b.Connected(id) })
	expectEvent(t, events, tunnel.SessionDisconnected)
}

func expectEvent(t *testing.T, ch <-chan tunnel.SessionEvent, want tunnel.SessionEventType) {
	t.Helper()
	select {
	case ev := <-ch:
		if ev.Type != want {
			t.Fatalf("事件 %+v，期望 %s", ev, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("10 秒内没有收到 %s", want)
	}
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
				_ = c.Close()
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
				_ = dst.Close()
				_ = src.Close()
			}
			go cp(u, c)
			cp(c, u)
		}()
	}
}

// TestWriteTimeout：会话两端之间的网络冻结后，网关一侧持续写的流在写超时左右收到错误，会话随之结束；解冻后
// agent 重新连上（RFC 0002 §9.7）。处理函数换掉之后，写超时只来自 writeTimeoutConn。
func TestWriteTimeout(t *testing.T) {
	old := currentWriteTimeout()
	writeTimeout.Store(int64(2 * time.Second))
	defer writeTimeout.Store(int64(old))

	f := newFixture(t)
	sink := sinkListener(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	px := &freezeProxy{ln: ln, target: f.ts.Listener.Addr().String()}
	go px.run()

	id := clusterID(1)
	a := f.connector(t, id, func(o *ConnectorOptions) { o.URL = "wss://" + ln.Addr().String() + "/agent/v1/tunnel" })
	localTo(a, sink)
	run(t, a, http.NotFoundHandler())
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })

	c, err := f.srv.Dial(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	before := counter(f.srv.m.writeTimeouts)
	werrc := make(chan error, 1)
	go func() {
		// 限速写：agent 一侧（-race 下更慢）跟不上时会发 Pause，写方停在 remotedialer 的反压里、不再写底层连接，
		// 冻结之后就等不到写超时（只剩 60 秒的读超时）。16 KiB/ms 远低于 agent 一侧的处理速度，冻结之后几秒内
		// 填满两端的套接字缓冲。
		payload := make([]byte, 16<<10)
		for {
			if _, err := c.Write(payload); err != nil {
				werrc <- err
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	time.Sleep(300 * time.Millisecond)
	px.frozen.Store(true)
	frozenAt := time.Now()
	var werr error
	select {
	case werr = <-werrc:
	case <-time.After(30 * time.Second):
		t.Fatal("冻结 30 秒内没有写错误")
	}
	el := time.Since(frozenAt)
	t.Logf("冻结 %s 后写出错：%v；写超时 +%d", el.Round(time.Millisecond), werr, counter(f.srv.m.writeTimeouts)-before)
	if el > 15*time.Second {
		t.Fatalf("写错误用了 %s，期望在写超时（%s）左右", el, currentWriteTimeout())
	}
	if counter(f.srv.m.writeTimeouts)-before == 0 {
		t.Fatal("错误不是来自写超时")
	}
	waitFor(t, "网关摘掉会话", func() bool { return len(f.srv.LocalSessions()) == 0 })
	if _, err := c.Write([]byte("x")); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("会话结束后写：%v，期望 ErrSessionLost", err)
	}
	px.frozen.Store(false)
	deadline := time.Now().Add(20 * time.Second)
	for !f.srv.Connected(id) {
		if time.Now().After(deadline) {
			t.Fatal("解冻后 agent 没有重连")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
