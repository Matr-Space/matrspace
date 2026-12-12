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

package inner

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/tunneltest"
)

// agentTransport 与 clusterproxy.AgentTransport（长连接规格 §3.4）逐字相同：本包不引用网关，按结构满足它。
type agentTransport interface {
	BaseURL(id assertion.ClusterID) *url.URL
	RoundTripper(id assertion.ClusterID) http.RoundTripper
	UpgradeRoundTripper(id assertion.ClusterID) http.RoundTripper
}

var _ agentTransport = (*AgentTransport)(nil)

func readEcho(t *testing.T, resp response) (cluster, proto string) {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(resp.Body, &m); err != nil {
		t.Fatal(err)
	}
	return m["cluster"], m["proto"]
}

// TestPoolReusesHTTP2PerCluster：普通请求在内层 TLS 上走 HTTP/2，按集群复用一条连接，连接从不跨集群。
//
// 冷启动时并发的第一批请求会各拨一条（net/http 在协议协商完成之前不知道能复用），多出的连接在握手后即被
// 关闭；所以先各发一个请求预热，再核对并发请求不再拨号。
func TestPoolReusesHTTP2PerCluster(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	a := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	b := startAgent(t, tun, "cl-b", p.agentOptions(t, "cl-b"))
	at := NewAgentTransport(p.newPool(t, tun, tun))
	ids := []assertion.ClusterID{"cl-a", "cl-b"}
	for _, id := range ids {
		resp, err := get(t, at.RoundTripper(id), id, "/echo")
		if err != nil {
			t.Fatal(err)
		}
		readEcho(t, resp)
	}

	var wg sync.WaitGroup
	var cross atomic.Int64
	for i := 0; i < 20; i++ {
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if at.BaseURL(id).String() != "https://"+AgentHost(id) {
					t.Errorf("BaseURL = %s", at.BaseURL(id))
				}
				resp, err := get(t, at.RoundTripper(id), id, "/echo")
				if err != nil {
					t.Error(err)
					return
				}
				cluster, proto := readEcho(t, resp)
				if cluster != string(id) || resp.Header.Get("X-Cluster") != string(id) {
					cross.Add(1)
				}
				if proto != "HTTP/2.0" {
					t.Errorf("内层协议 = %s，期望 HTTP/2.0", proto)
				}
			}()
		}
	}
	wg.Wait()
	if cross.Load() != 0 {
		t.Fatalf("串集群的响应 %d 个", cross.Load())
	}
	if a.accepts.Load() != 1 || b.accepts.Load() != 1 {
		t.Fatalf("内层连接数 A=%d B=%d，期望各 1 条（HTTP/2 按集群复用）", a.accepts.Load(), b.accepts.Load())
	}
}

// TestUpgradeTransportIsFreshHTTP1：升级请求每个新拨一条、ALPN 只给 http/1.1、101 之后连接归调用方（决定 K-83）。
func TestUpgradeTransportIsFreshHTTP1(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	a := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	at := NewAgentTransport(p.newPool(t, tun, tun))
	for i := 1; i <= 3; i++ {
		resp, rwc, err := upgrade(t, at.UpgradeRoundTripper("cl-a"), "cl-a")
		if err != nil {
			t.Fatal(err)
		}
		if rwc == nil {
			t.Fatalf("升级失败：%d", resp.StatusCode)
		}
		if resp.ProtoMajor != 1 || resp.Header.Get("X-Cluster") != "cl-a" {
			t.Fatalf("响应 %s %v", resp.Proto, resp.Header)
		}
		if got, err := echoLine(rwc, "hello"); err != nil || got != "hello" {
			t.Fatalf("回显 %q %v", got, err)
		}
		_ = rwc.Close()
		if n := a.accepts.Load(); n != int64(i) {
			t.Fatalf("第 %d 个升级请求后内层连接数 = %d：升级请求不应复用连接", i, n)
		}
	}
	// 升级传输层上的普通请求也只走 HTTP/1.1。
	resp, err := get(t, at.UpgradeRoundTripper("cl-a"), "cl-a", "/echo")
	if err != nil {
		t.Fatal(err)
	}
	if _, proto := readEcho(t, resp); proto != "HTTP/1.1" {
		t.Fatalf("升级传输层的协议 = %s，期望 HTTP/1.1", proto)
	}
}

// TestSessionLostDuringUpgradedStream：101 之后会话断开，网关一侧读写报 tunnel.ErrSessionLost（经内层 TLS 仍可
// 用 errors.Is 判断），长连接据此补关闭码 4004（长连接规格 §5、W5）。
func TestSessionLostDuringUpgradedStream(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	pool := p.newPool(t, tun, tun)
	_, rwc, err := upgrade(t, pool.FreshTransport("cl-a"), "cl-a")
	if err != nil || rwc == nil {
		t.Fatalf("升级失败：%v", err)
	}
	defer func() { _ = rwc.Close() }()
	if got, err := echoLine(rwc, "before"); err != nil || got != "before" {
		t.Fatalf("回显 %q %v", got, err)
	}
	tun.Disconnect("cl-a")
	_, err = rwc.Read(make([]byte, 16))
	if !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("会话断开后读到 %v，期望 tunnel.ErrSessionLost", err)
	}
}

// TestMisroutedDialRejected：RFC 0001 §5.3 的故障注入在隧道层的对应——拨号器把发往 A 的请求交给 B 的会话。
// 拦住它的是内层 TLS：网关要求 agent 证书的 URI 主体备用名等于 matr:agent:<目标集群 ID>（RFC 0002 §16 第二行）。
func TestMisroutedDialRejected(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	b := startAgent(t, tun, "cl-b", p.agentOptions(t, "cl-b"))
	wrong := tunnel.DialFunc(func(ctx context.Context, _ tunnel.ClusterID) (net.Conn, error) {
		return tun.Dial(ctx, "cl-b") // 不论要哪个集群，都给 B 的会话
	})
	pool := p.newPool(t, wrong, nil)
	for name, rt := range map[string]http.RoundTripper{"复用": pool.Transport("cl-a"), "升级": pool.FreshTransport("cl-a")} {
		resp, err := get(t, rt, "cl-a", HealthzPath)
		if err == nil {
			t.Fatalf("%s：串到了 %s", name, resp.Header.Get("X-Cluster"))
		}
		if !errors.Is(err, tunnel.ErrDialFailed) || !strings.Contains(err.Error(), "identity is matr:agent:cl-b, want matr:agent:cl-a") {
			t.Fatalf("%s：错误 = %v", name, err)
		}
	}
	if b.hits.Load() != 0 {
		t.Fatalf("B 的端点收到了 %d 个请求", b.hits.Load())
	}
	// 对照：正确路由时可达。
	resp, err := get(t, pool.Transport("cl-b"), "cl-b", HealthzPath)
	if err != nil || resp.Header.Get("X-Cluster") != "cl-b" {
		t.Fatalf("正确路由失败：%v", err)
	}
}

// TestInnerTLSRejectsNonGatewayClients：agent 的内层 TLS 只接受 matr:gateway；agent 证书、主机证书、别的根签的
// 网关证书都连不上，请求到不了 agent 端点（RFC 0002 §16“安全”②；多集群规格 MC-07 新增用例）。
func TestInnerTLSRejectsNonGatewayClients(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	a := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	clients := map[string]*tls.Certificate{
		"agent 证书当网关证书":      p.agentCert(t, "cl-a"),
		"另一个集群的 agent 证书":    p.agentCert(t, "cl-b"),
		"主机证书":               p.hostCert(t, "h-1"),
		"别的根签的 matr:gateway": issue(t, p.rogueGatewayCA, pki.GatewayTunnelTemplate()),
		"对照：matr:gateway":    p.gatewayCert(t),
	}
	for name, cert := range clients {
		control := strings.HasPrefix(name, "对照")
		pool, err := NewPool(PoolOptions{Dialer: tun, Certificate: fixed(cert), Trust: fixed(p.agentTrust())})
		if err != nil {
			t.Fatal(err)
		}
		for kind, rt := range map[string]http.RoundTripper{"复用": pool.Transport("cl-a"), "升级": pool.FreshTransport("cl-a")} {
			// TLS 1.3 的客户端在服务端核对客户端证书之前就完成握手，拒绝出现在之后的读写上：多半是告警
			// （bad certificate；HTTP/2 一侧报“连接建立不了”），也可能是 agent 一侧已经关掉连接。对照组用同样的
			// 连接池参数只换成网关证书，所以失败只能来自客户端证书。
			before := a.hits.Load()
			resp, err := get(t, rt, "cl-a", HealthzPath)
			switch {
			case control && (err != nil || resp.StatusCode != http.StatusOK):
				t.Fatalf("%s（%s）：%d %v", name, kind, resp.StatusCode, err)
			case control:
			case err == nil:
				t.Fatalf("%s（%s）：内层 TLS 接受了非 matr:gateway 的客户端证书", name, kind)
			case a.hits.Load() != before:
				t.Fatalf("%s（%s）：请求到达了 agent 端点", name, kind)
			}
		}
		pool.Close()
	}
}

// TestGatewayRejectsWrongAgentServerCerts：agent 一侧拿网关证书、别的根签的同名证书、过期证书当服务端证书时，
// 网关的握手失败，归为 tunnel.ErrDialFailed（返回 502）。
func TestGatewayRejectsWrongAgentServerCerts(t *testing.T) {
	p := newTestPKI(t)
	cases := map[string]struct {
		cert  *tls.Certificate
		clock func() time.Time
	}{
		"网关证书":      {cert: p.gatewayCert(t)},
		"别的根签的同名证书": {cert: issue(t, p.rogueAgentCA, pki.AgentTemplate("cl-a", pki.DefaultAgentValidity))},
		"已过期（网关时钟）": {cert: p.agentCert(t, "cl-a"), clock: func() time.Time { return time.Now().Add(pki.MaxAgentValidity) }},
	}
	for name, tc := range cases {
		tun := tunneltest.New()
		a := startAgent(t, tun, "cl-a", ServerOptions{Certificate: fixed(tc.cert), Trust: fixed(p.gatewayTrust())})
		pool, err := NewPool(PoolOptions{Dialer: tun, Certificate: fixed(p.gatewayCert(t)), Trust: fixed(p.agentTrust()), Clock: tc.clock})
		if err != nil {
			t.Fatal(err)
		}
		_, err = get(t, pool.Transport("cl-a"), "cl-a", HealthzPath)
		if err == nil {
			t.Fatalf("%s：网关接受了它", name)
		}
		if !errors.Is(err, tunnel.ErrDialFailed) {
			t.Fatalf("%s：错误 = %v，期望 ErrDialFailed", name, err)
		}
		if a.hits.Load() != 0 {
			t.Fatalf("%s：请求到达了 agent 端点", name)
		}
		pool.Close()
	}
}

// TestAgentUsesHubClock：agent 按 hub 时钟判断网关证书的有效期（RFC 0002 §4.4、§9.5）。
func TestAgentUsesHubClock(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	opts := p.agentOptions(t, "cl-a")
	opts.Clock = func() time.Time { return time.Now().Add(pki.GatewayTunnelValidity + time.Hour) }
	a := startAgent(t, tun, "cl-a", opts)
	pool := p.newPool(t, tun, nil)
	if _, err := get(t, pool.Transport("cl-a"), "cl-a", HealthzPath); err == nil {
		t.Fatal("hub 时钟已过网关证书有效期，agent 仍接受了它")
	}
	if a.hits.Load() != 0 {
		t.Fatal("请求到达了 agent 端点")
	}
}

// TestPoolErrors：拨号错误原样透出（ErrNoSession → 503）；本端证书或信任材料取不到时不占用隧道流，归为
// ErrDialFailed；指向别的集群或明文的请求被拒绝；关闭之后一律报 ErrPoolClosed。
func TestPoolErrors(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	a := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	pool := p.newPool(t, tun, tun)

	if _, err := get(t, pool.Transport("cl-none"), "cl-none", HealthzPath); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("没有会话：%v", err)
	}

	for name, rawURL := range map[string]string{
		"别的集群": "https://" + AgentHost("cl-b") + HealthzPath,
		"明文":   "http://" + AgentHost("cl-a") + HealthzPath,
		"真实主机": "https://example.com" + HealthzPath,
	} {
		for kind, rt := range map[string]http.RoundTripper{"复用": pool.Transport("cl-a"), "升级": pool.FreshTransport("cl-a")} {
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
			resp, err := rt.RoundTrip(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			if !errors.Is(err, ErrWrongAgentHost) {
				t.Fatalf("%s（%s）：%v", name, kind, err)
			}
		}
	}
	if a.accepts.Load() != 0 {
		t.Fatalf("被拒绝的请求拨了 %d 条连接", a.accepts.Load())
	}

	var dials atomic.Int64
	counting := tunnel.DialFunc(func(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
		dials.Add(1)
		return tun.Dial(ctx, id)
	})
	for name, o := range map[string]PoolOptions{
		"证书取不到":   {Dialer: counting, Certificate: func() (*tls.Certificate, error) { return nil, errors.New("secret not found") }, Trust: fixed(p.agentTrust())},
		"证书还没有":   {Dialer: counting, Certificate: fixed[*tls.Certificate](nil), Trust: fixed(p.agentTrust())},
		"信任材料取不到": {Dialer: counting, Certificate: fixed(p.gatewayCert(t)), Trust: func() (Trust, error) { return Trust{}, errors.New("configmap not found") }},
	} {
		bad, err := NewPool(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := get(t, bad.Transport("cl-a"), "cl-a", HealthzPath); !errors.Is(err, tunnel.ErrDialFailed) {
			t.Fatalf("%s：%v", name, err)
		}
		bad.Close()
	}
	if dials.Load() != 0 {
		t.Fatalf("取不到本端证书或信任材料时仍拨了 %d 次", dials.Load())
	}

	pool.Close()
	if _, err := get(t, pool.Transport("cl-a"), "cl-a", HealthzPath); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("关闭后：%v", err)
	}
	if _, err := get(t, pool.FreshTransport("cl-a"), "cl-a", HealthzPath); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("关闭后（升级）：%v", err)
	}

	for name, o := range map[string]PoolOptions{
		"没有拨号器":  {Certificate: fixed(p.gatewayCert(t)), Trust: fixed(p.agentTrust())},
		"没有证书":   {Dialer: tun, Trust: fixed(p.agentTrust())},
		"没有信任材料": {Dialer: tun, Certificate: fixed(p.gatewayCert(t))},
	} {
		if _, err := NewPool(o); err == nil {
			t.Fatalf("%s：NewPool 应报错", name)
		}
	}
}

// TestPoolForgetsOnDisconnect：会话断开时丢弃该集群的连接（RFC 0002 §9.1），重连后的请求经新会话。
func TestPoolForgetsOnDisconnect(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	pool := p.newPool(t, tun, tun)
	if _, err := get(t, pool.Transport("cl-a"), "cl-a", HealthzPath); err != nil {
		t.Fatal(err)
	}
	pool.mu.Lock()
	first := pool.ts["cl-a"]
	pool.mu.Unlock()
	if first == nil {
		t.Fatal("请求之后连接池里没有集群 A")
	}

	tun.Disconnect("cl-a")
	deadline := time.Now().Add(5 * time.Second)
	for {
		pool.mu.Lock()
		_, still := pool.ts["cl-a"]
		pool.mu.Unlock()
		if !still {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("会话断开 5 秒后连接池仍保留集群 A 的连接")
		}
		time.Sleep(5 * time.Millisecond)
	}

	a2 := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	if resp, err := get(t, pool.Transport("cl-a"), "cl-a", HealthzPath); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("重连后：%d %v", resp.StatusCode, err)
	}
	if a2.accepts.Load() != 1 {
		t.Fatalf("重连后的新会话收到 %d 条连接，期望 1", a2.accepts.Load())
	}

	// Forget 之后再用旧的 RoundTripper：它属于被丢弃的 http.Transport，但仍能按需重新拨号。
	pool.Forget("cl-a")
	pool.Forget("cl-none") // 不存在的集群：什么也不做
}

func TestPipeListener(t *testing.T) {
	ln := NewPipeListener()
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ln.Push(ctx, a); !errors.Is(err, context.Canceled) {
		t.Fatalf("ctx 已取消时 Push = %v", err)
	}
	go func() { _ = ln.Push(context.Background(), a) }()
	c, err := ln.Accept()
	if err != nil || c != a {
		t.Fatalf("Accept = %v %v", c, err)
	}
	if ln.Addr().Network() != "pipe" {
		t.Fatal("Addr")
	}
	_ = ln.Close()
	_ = ln.Close()
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("关闭后 Accept = %v", err)
	}
	if err := ln.Push(context.Background(), b); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("关闭后 Push = %v", err)
	}
}

func TestServerConfigAdvertisesBothProtocols(t *testing.T) {
	cfg := ServerConfig(ServerOptions{})
	if cfg.MinVersion != tls.VersionTLS13 || cfg.ClientAuth != tls.RequireAnyClientCert || !cfg.SessionTicketsDisabled {
		t.Fatalf("配置 %+v", cfg)
	}
	if strings.Join(cfg.NextProtos, ",") != "h2,http/1.1" {
		t.Fatalf("NextProtos = %v", cfg.NextProtos)
	}
	if _, err := cfg.GetCertificate(nil); err == nil {
		t.Fatal("没有证书来源时 GetCertificate 应报错")
	}
	if err := cfg.VerifyConnection(tls.ConnectionState{}); err == nil {
		t.Fatal("没有信任材料时应拒绝")
	}
	_, _ = io.Discard.Write(nil)
}

// TestRedialWhenStreamClosedDuringHandshake：握手途中流被对端关掉（remotedialer 的流清单误关刚拨出的流）时重拨
// 一次；证书核对失败不重拨。
func TestRedialWhenStreamClosedDuringHandshake(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	a := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	var dials atomic.Int64
	flaky := tunnel.DialFunc(func(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
		if dials.Add(1) == 1 {
			c, peer := net.Pipe()
			_ = peer.Close() // 第一条流一拨出就被对端关掉
			return c, nil
		}
		return tun.Dial(ctx, id)
	})
	pool := p.newPool(t, flaky, nil)
	for name, rt := range map[string]http.RoundTripper{"复用": pool.Transport("cl-a"), "升级": pool.FreshTransport("cl-a")} {
		dials.Store(0)
		resp, err := get(t, rt, "cl-a", HealthzPath)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s：%d %v", name, resp.StatusCode, err)
		}
		if dials.Load() != 2 {
			t.Fatalf("%s：拨了 %d 次，期望 2", name, dials.Load())
		}
	}
	if a.hits.Load() != 2 {
		t.Fatalf("agent 端点收到 %d 个请求", a.hits.Load())
	}

	// 证书核对失败（拨 A 拿到 B）：不重拨。
	startAgent(t, tun, "cl-b", p.agentOptions(t, "cl-b"))
	var misrouted atomic.Int64
	wrong := tunnel.DialFunc(func(ctx context.Context, _ tunnel.ClusterID) (net.Conn, error) {
		misrouted.Add(1)
		return tun.Dial(ctx, "cl-b")
	})
	if _, err := get(t, p.newPool(t, wrong, nil).Transport("cl-a"), "cl-a", HealthzPath); !errors.Is(err, tunnel.ErrDialFailed) {
		t.Fatalf("串集群：%v", err)
	}
	if misrouted.Load() != 1 {
		t.Fatalf("证书核对失败后拨了 %d 次，期望 1", misrouted.Load())
	}
}
