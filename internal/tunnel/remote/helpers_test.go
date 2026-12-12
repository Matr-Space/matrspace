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

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/inner"
)

func TestMain(m *testing.M) {
	// 先于任何会话关掉库的日志：之后的写与会话协程里的读之间有先后关系（见 quietLibrary）。
	quietLibrary()
	// 对照实验：保留库的 ping、pong 处理函数，pingpong 用例应当在 -race 下报出竞争。
	if os.Getenv("MATR_TUNNEL_LIBRARY_HANDLERS") == "1" {
		keepLibraryHandlers = true
	}
	os.Exit(m.Run())
}

// envDuration 读一个时长环境变量；没有或写错时取 def。
func envDuration(name string, def time.Duration) time.Duration {
	if v := os.Getenv(name); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func waitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("等待超时：%s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func counter(c prometheus.Collector) int { return int(testutil.ToFloat64(c)) }

func fixed[T any](v T) func() (T, error) { return func() (T, error) { return v, nil } }

// clusterID 返回第 i 个模拟集群的 ID。
func clusterID(i int) tunnel.ClusterID { return tunnel.ClusterID(fmt.Sprintf("cl-%04d", i)) }

// testPKI 是按平台模板签出的一套证书（internal/pki）：根、五个中间 CA 里用到的四个、入口证书、网关隧道证书，
// 另有一个与平台无关的根做反例。
type testPKI struct {
	roots                                *x509.CertPool
	agentCA, gatewayCA, serverCA, hostCA *pki.CA
	rogueAgentCA                         *pki.CA
	entry, gateway                       *tls.Certificate
}

func newTestPKI(t testing.TB) *testPKI {
	t.Helper()
	now := time.Now()
	root, err := pki.NewRoot(now)
	if err != nil {
		t.Fatal(err)
	}
	rogue, err := pki.NewRoot(now)
	if err != nil {
		t.Fatal(err)
	}
	inter := func(r *pki.CA, k pki.Kind) *pki.CA {
		ca, err := pki.IssueIntermediate(r, k, now)
		if err != nil {
			t.Fatal(err)
		}
		return ca
	}
	p := &testPKI{
		roots:        x509.NewCertPool(),
		agentCA:      inter(root, pki.KindAgent),
		gatewayCA:    inter(root, pki.KindGateway),
		serverCA:     inter(root, pki.KindServer),
		hostCA:       inter(root, pki.KindHost),
		rogueAgentCA: inter(rogue, pki.KindAgent),
	}
	p.roots.AddCert(root.Cert)
	local, err := pki.ParseNames("127.0.0.1", "::1", "localhost")
	if err != nil {
		t.Fatal(err)
	}
	p.entry = issue(t, p.serverCA, pki.IngressTemplate(local, pki.Names{}))
	p.gateway = issue(t, p.gatewayCA, pki.GatewayTunnelTemplate())
	return p
}

func issue(t testing.TB, ca *pki.CA, tmpl pki.LeafTemplate) *tls.Certificate {
	t.Helper()
	l, err := pki.IssueLeaf(ca, tmpl, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := &tls.Certificate{Certificate: [][]byte{l.Cert.Raw}, PrivateKey: l.Key, Leaf: l.Cert}
	for _, x := range l.Chain {
		c.Certificate = append(c.Certificate, x.Raw)
	}
	return c
}

func (p *testPKI) agentCert(t testing.TB, id tunnel.ClusterID) *tls.Certificate {
	return issue(t, p.agentCA, pki.AgentTemplate(string(id), pki.DefaultAgentValidity))
}

func (p *testPKI) agentTrust() inner.Trust {
	return inner.Trust{Roots: p.roots, Intermediates: []*x509.Certificate{p.agentCA.Cert}}
}

func (p *testPKI) gatewayTrust() inner.Trust {
	return inner.Trust{Roots: p.roots, Intermediates: []*x509.Certificate{p.gatewayCA.Cert}}
}

func (p *testPKI) peerOptions() PeerOptions {
	return PeerOptions{Certificate: fixed(p.gateway), Trust: fixed(p.gatewayTrust())}
}

// authenticate 是测试用的 Authenticator：网关的机器面认证中间件（多集群规格 MC-06）在这里的替身，按同样的
// 规则核对客户端证书（只经 agent 中间 CA 链到平台根、URI matr:agent:<ID>）。
func (p *testPKI) authenticate(r *http.Request) (tunnel.ClusterID, error) {
	if r.TLS == nil {
		return "", errors.New("tls required")
	}
	id, _, err := pki.VerifyMachineChain(r.TLS.PeerCertificates, []*x509.Certificate{p.agentCA.Cert}, p.roots, time.Now(), pki.KindAgent)
	return tunnel.ClusterID(id), err
}

// fixture 是一个网关副本：公共端口（与生产一样包 WrapListener、只索取客户端证书、通告 h2 与 http/1.1）上的
// /agent/v1/tunnel，以及经它拨号的内层 TLS 连接池。
type fixture struct {
	pki  *testPKI
	srv  *Server
	ts   *httptest.Server
	url  string
	pool *inner.Pool
}

func newFixture(t testing.TB, mutate ...func(*Options)) *fixture {
	t.Helper()
	return newFixtureWithPKI(t, newTestPKI(t), true, mutate...)
}

func newFixtureWithPKI(t testing.TB, p *testPKI, wrap bool, mutate ...func(*Options)) *fixture {
	t.Helper()
	o := Options{ReplicaID: "gw-a", Authenticate: p.authenticate}
	for _, m := range mutate {
		m(&o)
	}
	srv, err := NewServer(o)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/agent/v1/tunnel", srv.AgentHandler())
	ts := httptest.NewUnstartedServer(mux)
	if wrap {
		ts.Listener = WrapListener(ts.Listener)
	}
	ts.EnableHTTP2 = true
	ts.TLS = &tls.Config{
		Certificates: []tls.Certificate{*p.entry},
		ClientAuth:   tls.RequestClientCert,
		NextProtos:   []string{"h2", "http/1.1"},
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown：%v", err)
		}
	})
	pool, err := inner.NewPool(inner.PoolOptions{
		Dialer: srv, Sessions: srv,
		Certificate: fixed(p.gateway), Trust: fixed(p.agentTrust()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &fixture{
		pki: p, srv: srv, ts: ts, pool: pool,
		url: "wss://" + ts.Listener.Addr().String() + "/agent/v1/tunnel",
	}
}

// connector 返回集群 id 的 agent 一侧（退避缩短到毫秒级）。
func (f *fixture) connector(t testing.TB, id tunnel.ClusterID, mutate ...func(*ConnectorOptions)) *Connector {
	t.Helper()
	cert := f.pki.agentCert(t, id)
	o := ConnectorOptions{
		URL:        f.url,
		TLS:        &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots},
		InnerTLS:   inner.ServerConfig(inner.ServerOptions{Certificate: fixed(cert), Trust: fixed(f.pki.gatewayTrust())}),
		MinBackoff: 5 * time.Millisecond,
		MaxBackoff: 50 * time.Millisecond,
		ResetAfter: 100 * time.Millisecond,
	}
	for _, m := range mutate {
		m(&o)
	}
	c, err := NewConnector(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// run 在后台运行 c.Serve(h)，返回停止它的函数（等 Serve 返回）。
func run(t testing.TB, c *Connector, h http.Handler) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Serve(ctx, h) }()
	var once atomic.Bool
	stop = func() {
		if !once.CompareAndSwap(false, true) {
			return
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve 返回 %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("ctx 取消后 Serve 没有返回")
		}
	}
	t.Cleanup(stop)
	return stop
}

// agentHandler 是测试用的 agent 端点（移植自验证 3 原型的 agentsim）：每个响应都带本集群 ID，调用方据此检查
// 串集群。
//
//	/healthz          隧道连通性探测
//	/echo?size=N      返回本集群 ID 与 N 字节负载（交互请求）
//	/watch?interval=  长连接，每隔 interval 写一行事件（非交互的长连接 watch），dur 之后结束
func agentHandler(id tunnel.ClusterID) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(inner.HealthzPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Cluster", string(id))
		_, _ = io.WriteString(w, "ok "+string(id))
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("size"))
		if n < 0 || n > 1<<20 {
			n = 0
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cluster", string(id))
		_ = json.NewEncoder(w).Encode(map[string]any{"cluster": string(id), "payload": strings.Repeat("x", n)})
	})
	mux.HandleFunc("/watch", func(w http.ResponseWriter, r *http.Request) {
		iv, err := time.ParseDuration(r.URL.Query().Get("interval"))
		if err != nil || iv < 10*time.Millisecond {
			iv = time.Second
		}
		dur, _ := time.ParseDuration(r.URL.Query().Get("dur"))
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Cluster", string(id))
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		tk := time.NewTicker(iv)
		defer tk.Stop()
		var end <-chan time.Time
		if dur > 0 {
			end = time.After(dur)
		}
		for seq := 1; ; seq++ {
			select {
			case <-r.Context().Done():
				return
			case <-end:
				return
			case <-tk.C:
				if _, err := fmt.Fprintf(w, "{\"cluster\":%q,\"seq\":%d}\n", id, seq); err != nil {
					return
				}
				if rc.Flush() != nil {
					return
				}
			}
		}
	})
	return mux
}

// get 经 rt 请求集群 id 的 agent 端点。
func get(ctx context.Context, rt http.RoundTripper, id tunnel.ClusterID, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+inner.AgentHost(id)+path, nil)
	if err != nil {
		return nil, err
	}
	return rt.RoundTrip(req)
}

// healthz 经 f 的内层 TLS 连接池探测集群 id，返回响应里的集群 ID。
func (f *fixture) healthz(t testing.TB, id tunnel.ClusterID) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := get(ctx, f.pool.Transport(id), id, inner.HealthzPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Header.Get("X-Cluster"), nil
}

// echoListener 是 agent 一侧的本地目标：原样回写（pingpong 与写超时用例接到它，测隧道本身的数据通路）。
func echoListener(t testing.TB) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()
	return ln
}

// sinkListener 是 agent 一侧的本地目标：读掉一切、不回写。
func sinkListener(t testing.TB) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close() }()
		}
	}()
	return ln
}

// wsDial 拨 WebSocket，返回连接与握手响应的状态码、响应体（握手失败时连接为空）；响应体在这里读完关闭。
func wsDial(d *websocket.Dialer, url string, h http.Header) (*websocket.Conn, int, []byte, error) {
	ws, resp, err := d.Dial(url, h)
	status := 0
	var body []byte
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			body, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
	}
	return ws, status, body, err
}

// localTo 让连接器放行伪地址之后接到 ln，而不是内层 TLS 服务。
func localTo(c *Connector, ln net.Listener) {
	c.testLocalDial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}
}
