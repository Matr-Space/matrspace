package rdtunnel

// 本文件是 (a) 的“自带并发与断连压测”在单元测试里的部分（总体设计 11.1 第 3 项；RFC 0002 §9.2 第 3 条）。
// 用 go test -race 运行；检测到数据竞争时测试失败。
//
//   - TestConnectorCancelNoRace：上游 issue #269（Session.pingCancel）在包装层的规避的回归用例。
//     上游的复现做法是连接建立后很快取消传给 ConnectToProxy 的上下文；Connector 用同样的时序取消，
//     必须没有竞争报告。
//   - ping、pong 处理函数的写超时竞争（第三处）的回归用例在 pingpong_test.go。
//   - TestStressConcurrentDisconnect：多个会话、复用与独占两种连接、并发请求，同时从 agent 一侧与
//     网关一侧随机断开会话、取消并重启 agent；核对不串集群。

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/agentsim"
	"matrspace.com/matrspace/spikes/03-tunnel/inner"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

type fixture struct {
	dir    string
	srv    *Server
	ts     *httptest.Server
	url    string
	gwCert tls.Certificate
	pool   *inner.Pool
}

func newFixture(t *testing.T, n int) *fixture {
	t.Helper()
	dir := t.TempDir()
	if err := pki.Generate(dir, n); err != nil {
		t.Fatal(err)
	}
	agentCAs, err := pki.Pool(dir, "agent-ca")
	if err != nil {
		t.Fatal(err)
	}
	entry, err := pki.LoadPair(dir, "entry")
	if err != nil {
		t.Fatal(err)
	}
	gwCert, err := pki.LoadPair(dir, "gateway")
	if err != nil {
		t.Fatal(err)
	}
	gwCAs, err := pki.Pool(dir, "gateway-ca")
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer("gw-test", agentCAs, gwCert, gwCAs)
	mux := http.NewServeMux()
	mux.Handle("/agent/v1/tunnel", s.AgentHandler())
	ts := httptest.NewUnstartedServer(mux)
	ts.Listener = WrapListener(ts.Listener)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{entry}, ClientAuth: tls.RequestClientCert}
	ts.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context { return WithConn(ctx, c) }
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &fixture{
		dir: dir, srv: s, ts: ts, gwCert: gwCert,
		url:  "wss://" + ts.Listener.Addr().String() + "/agent/v1/tunnel",
		pool: inner.NewPool(s, gwCert, agentCAs),
	}
}

func (f *fixture) connector(t *testing.T, id string) *Connector {
	t.Helper()
	cert, err := pki.AgentPair(f.dir, id)
	if err != nil {
		t.Fatal(err)
	}
	gwCAs, err := pki.Pool(f.dir, "gateway-ca")
	if err != nil {
		t.Fatal(err)
	}
	return &Connector{
		ID:  id,
		URL: f.url,
		OuterTLS: &tls.Config{
			Certificates: []tls.Certificate{cert}, RootCAs: gwCAs, ServerName: "hub.v03.test",
		},
		InnerTLS:  inner.ServerConfig(cert, gwCAs),
		MinDelay:  5 * time.Millisecond,
		MaxDelay:  50 * time.Millisecond,
		ResetHeld: 100 * time.Millisecond,
	}
}

// TestConnectorCancelNoRace 用上游 issue #269 的时序（连接建立后 0–3 毫秒取消）反复启停 Connector。
func TestConnectorCancelNoRace(t *testing.T) {
	f := newFixture(t, 1)
	id := pki.ClusterID(1)
	for i := 0; i < 60; i++ {
		c := f.connector(t, id)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = c.Serve(ctx, agentsim.Handler(id, nil, &agentsim.Stats{}))
		}()
		// 等到会话建立（或最多 1 秒），再在 0–3 毫秒内取消。
		deadline := time.Now().Add(time.Second)
		for !c.Connected() && time.Now().Before(deadline) {
			time.Sleep(200 * time.Microsecond)
		}
		time.Sleep(time.Duration(rand.IntN(3000)) * time.Microsecond)
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("iteration %d: Serve did not return after cancel", i)
		}
		// 等网关一侧移除会话，下一轮才不会被当作重复会话拒绝。
		for f.srv.LocalCount() != 0 {
			time.Sleep(time.Millisecond)
		}
	}
}

func stressDuration() time.Duration {
	if v := os.Getenv("V03_STRESS_DURATION"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return 60 * time.Second
}

// TestStressConcurrentDisconnect 是包装层加上游库的并发与断连压测。
func TestStressConcurrentDisconnect(t *testing.T) {
	const n = 16
	const workers = 8
	f := newFixture(t, n)
	dur := stressDuration()
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()

	type agentRun struct {
		mu     sync.Mutex
		c      *Connector
		cancel context.CancelFunc
		done   chan struct{}
	}
	start := func(ar *agentRun, id string) {
		c := f.connector(t, id)
		actx, acancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = c.Serve(actx, agentsim.Handler(id, nil, &agentsim.Stats{}))
		}()
		ar.mu.Lock()
		ar.c, ar.cancel, ar.done = c, acancel, done
		ar.mu.Unlock()
	}
	runs := make([]*agentRun, n)
	for i := range runs {
		runs[i] = &agentRun{}
		start(runs[i], pki.ClusterID(i+1))
	}

	var ok, fail, cross, chaos atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		id := pki.ClusterID(i + 1)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for ctx.Err() == nil {
					var rt http.RoundTripper = f.pool.Transport(tunnel.ClusterID(id))
					if rand.IntN(4) == 0 {
						rt = f.pool.FreshTransport(tunnel.ClusterID(id))
					}
					rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
					path := "/echo?size=2048"
					if rand.IntN(5) == 0 {
						path = "/watch?interval=100ms&dur=1s"
					}
					req, _ := http.NewRequestWithContext(rctx, http.MethodGet, "https://agent"+path, nil)
					resp, err := rt.RoundTrip(req)
					if err != nil {
						rcancel()
						fail.Add(1)
						time.Sleep(time.Millisecond)
						continue
					}
					body, err := io.ReadAll(resp.Body)
					resp.Body.Close()
					rcancel()
					if resp.Header.Get("X-Cluster") != id {
						cross.Add(1)
						continue
					}
					if strings.HasPrefix(path, "/echo") && err == nil {
						var m struct{ Cluster string }
						if json.Unmarshal(body, &m) != nil || m.Cluster != id {
							cross.Add(1)
							continue
						}
					}
					if err != nil {
						fail.Add(1)
						continue
					}
					ok.Add(1)
				}
			}()
		}
	}
	// 故障注入：agent 一侧断开、网关一侧关闭会话、取消并重启 agent，三者随机。
	wg.Add(1)
	go func() {
		defer wg.Done()
		iv := 300 * time.Millisecond
		if v := os.Getenv("V03_STRESS_CHAOS_EVERY"); v != "" {
			if d, err := time.ParseDuration(v); err == nil {
				iv = d
			}
		}
		tk := time.NewTicker(iv)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			i := rand.IntN(n)
			id := pki.ClusterID(i + 1)
			ar := runs[i]
			switch rand.IntN(3) {
			case 0:
				ar.mu.Lock()
				ar.c.Disconnect()
				ar.mu.Unlock()
			case 1:
				f.srv.CloseSession(tunnel.ClusterID(id))
			case 2:
				ar.mu.Lock()
				ar.cancel()
				done := ar.done
				ar.mu.Unlock()
				<-done
				start(ar, id)
			}
			chaos.Add(1)
		}
	}()
	wg.Wait()
	for _, ar := range runs {
		ar.mu.Lock()
		ar.cancel()
		done := ar.done
		ar.mu.Unlock()
		<-done
	}
	t.Logf("ok=%d fail=%d cross=%d chaos=%d dur=%s", ok.Load(), fail.Load(), cross.Load(), chaos.Load(), dur)
	if cross.Load() != 0 {
		t.Fatalf("cross-cluster responses: %d", cross.Load())
	}
	if ok.Load() == 0 {
		t.Fatal("no successful requests")
	}
	fmt.Fprintf(os.Stderr, "V03_STRESS ok=%d fail=%d cross=%d chaos=%d\n", ok.Load(), fail.Load(), cross.Load(), chaos.Load())
}
