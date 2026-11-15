package rdtunnel

// 会话身份的用例（总体设计 4.4“隧道会话的集群身份只取自 agent 的 mTLS 客户端证书，拒绝自报标识与重复登记”；
// RFC 0002 §9.3 的重复会话规则；RFC 0001 §5.3 的串集群用例在网关一侧的部分）。

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/agentsim"
	"matrspace.com/matrspace/spikes/03-tunnel/inner"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestIdentity(t *testing.T) {
	f := newFixture(t, 3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gwCAs, err := pki.Pool(f.dir, "gateway-ca")
	if err != nil {
		t.Fatal(err)
	}

	// 1. 正常会话：会话键等于证书里的集群 ID。
	a1 := f.connector(t, pki.ClusterID(1))
	go func() { _ = a1.Serve(ctx, agentsim.Handler(pki.ClusterID(1), nil, &agentsim.Stats{})) }()
	waitFor(t, "cl-0001 session", func() bool { return f.srv.Connected(tunnel.ClusterID(pki.ClusterID(1))) })

	// 2. 同一张证书的第二个会话一律拒绝（疑似私钥被复制），原会话不受影响。
	dup := f.connector(t, pki.ClusterID(1))
	dctx, dcancel := context.WithCancel(ctx)
	go func() { _ = dup.Serve(dctx, agentsim.Handler(pki.ClusterID(1), nil, &agentsim.Stats{})) }()
	waitFor(t, "duplicate rejected", func() bool { return f.srv.Stats.RejectedDup.Load() >= 1 })
	if dup.Connected() {
		t.Fatal("duplicate session was accepted")
	}
	dcancel()
	if f.srv.LocalCount() != 1 {
		t.Fatalf("local sessions = %d, want 1", f.srv.LocalCount())
	}

	// 3. 别的 CA 签发的、自称 cl-0001 的证书被拒绝。
	rogue, err := pki.LoadPair(f.dir, "rogue-"+pki.ClusterID(1))
	if err != nil {
		t.Fatal(err)
	}
	before := f.srv.Stats.RejectedAuth.Load()
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{rogue}, RootCAs: gwCAs, ServerName: "hub.v03.test"}}
	if _, resp, err := d.Dial(f.url, nil); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("rogue CA: err=%v resp=%v, want 403", err, resp)
	}
	// 4. 不带客户端证书被拒绝。
	d = websocket.Dialer{TLSClientConfig: &tls.Config{RootCAs: gwCAs, ServerName: "hub.v03.test"}}
	if _, resp, err := d.Dial(f.url, nil); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("no cert: err=%v resp=%v, want 403", err, resp)
	}
	if got := f.srv.Stats.RejectedAuth.Load() - before; got != 2 {
		t.Fatalf("rejectedAuth delta = %d, want 2", got)
	}

	// 5. 公共端口上没有 peer 认证：带着 remotedialer 的 peer 认证头连入的 agent 仍按证书登记为普通会话，
	//    不会成为 peer；公共端口上也没有 peer 链路的路径。
	cert2, err := pki.AgentPair(f.dir, pki.ClusterID(2))
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{remotedialer.ID: {"gw-other"}, remotedialer.Token: {"known-token"}}
	d = websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert2}, RootCAs: gwCAs, ServerName: "hub.v03.test"}}
	ws, _, err := d.Dial(f.url, h)
	if err != nil {
		t.Fatalf("cl-0002 with peer headers: %v", err)
	}
	defer ws.Close()
	waitFor(t, "cl-0002 session", func() bool { return f.srv.Connected(tunnel.ClusterID(pki.ClusterID(2))) })
	if f.srv.Connected("gw-other") || len(f.srv.PeerStatus()) != 0 {
		t.Fatal("public port registered a peer")
	}
	peerURL := strings.Replace(f.url, "/agent/v1/tunnel", PeerLinkPath, 1)
	if _, resp, err := d.Dial(peerURL, nil); err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("peer link on public port: err=%v resp=%v, want 404", err, resp)
	}

	// 6. 拨号只按 ID：cl-0003 没有会话时返回 ErrNoSession，不落到别的会话上。
	if _, err := f.srv.Dial(ctx, tunnel.ClusterID(pki.ClusterID(3))); err == nil {
		t.Fatal("dial to cluster without session succeeded")
	}
}

// TestMisroutedDialRejected：RFC 0001 §5.3 的故障注入在隧道层的对应——拨号器把发往 A 的请求交给 B 的会话。
// 原型里没有断言，拦住它的是内层 TLS：网关要求 agent 证书的 SAN 等于目标集群 ID。
func TestMisroutedDialRejected(t *testing.T) {
	f := newFixture(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := f.connector(t, pki.ClusterID(2))
	go func() { _ = b.Serve(ctx, agentsim.Handler(pki.ClusterID(2), nil, &agentsim.Stats{})) }()
	waitFor(t, "cl-0002 session", func() bool { return f.srv.Connected(tunnel.ClusterID(pki.ClusterID(2))) })

	agentCAs, err := pki.Pool(f.dir, "agent-ca")
	if err != nil {
		t.Fatal(err)
	}
	wrong := tunnel.DialFunc(func(ctx context.Context, _ tunnel.ClusterID) (net.Conn, error) {
		return f.srv.Dial(ctx, tunnel.ClusterID(pki.ClusterID(2))) // 不论要哪个集群，都给 B 的会话
	})
	pool := inner.NewPool(wrong, f.gwCert, agentCAs)
	for _, rt := range []http.RoundTripper{pool.Transport(tunnel.ClusterID(pki.ClusterID(1))), pool.FreshTransport(tunnel.ClusterID(pki.ClusterID(1)))} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://agent/healthz", nil)
		resp, err := rt.RoundTrip(req)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("misrouted request reached %s", resp.Header.Get("X-Cluster"))
		}
		if !strings.Contains(err.Error(), "certificate is valid for cl-0002, not cl-0001") {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	// 对照：正确路由时可达。
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://agent/healthz", nil)
	resp, err := f.pool.Transport(tunnel.ClusterID(pki.ClusterID(2))).RoundTrip(req)
	if err != nil || resp.Header.Get("X-Cluster") != pki.ClusterID(2) {
		t.Fatalf("correct route failed: %v", err)
	}
	resp.Body.Close()
}
