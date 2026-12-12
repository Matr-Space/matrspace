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

// 会话身份的用例（总体设计 4.4“隧道会话的集群身份只取自 agent 的 mTLS 客户端证书，拒绝自报标识与重复登记”；
// RFC 0002 §9.3 的重复会话规则；RFC 0001 §5.3 的串集群用例在网关一侧的部分；RFC 0002 §16“隧道的连接授权”）。

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/inner"
)

func TestIdentity(t *testing.T) {
	f := newFixture(t)
	id1, id2, id3 := clusterID(1), clusterID(2), clusterID(3)

	// 1. 正常会话：会话键等于证书里的集群 ID。
	a1 := f.connector(t, id1)
	run(t, a1, agentHandler(id1))
	waitFor(t, "cl-0001 的会话", func() bool { return f.srv.Connected(id1) })
	if got, err := f.healthz(t, id1); err != nil || got != string(id1) {
		t.Fatalf("经隧道访问 cl-0001：%q %v", got, err)
	}

	// 2. 同一张证书的第二个会话一律拒绝（疑似私钥被复制），409 {"reason":"DuplicateSession"}；原会话不受影响。
	var mu sync.Mutex
	var rejections []error
	dup := f.connector(t, id1, func(o *ConnectorOptions) {
		o.OnError = func(err error) { mu.Lock(); rejections = append(rejections, err); mu.Unlock() }
	})
	stopDup := run(t, dup, agentHandler(id1))
	waitFor(t, "连接器收到拒绝", func() bool { mu.Lock(); defer mu.Unlock(); return len(rejections) > 0 })
	stopDup()
	if counter(f.srv.m.rejected.WithLabelValues(rejectDuplicate)) < 1 {
		t.Fatal("rejected{duplicate} 没有计数")
	}
	if dup.Connected() || dup.connects.Load() != 0 {
		t.Fatal("重复会话被接受了")
	}
	mu.Lock()
	var he *HandshakeError
	if len(rejections) == 0 || !errors.As(rejections[0], &he) || he.StatusCode != http.StatusConflict || he.Reason != ReasonDuplicateSession {
		t.Fatalf("连接器收到的拒绝 = %v，期望 409 %s", rejections, ReasonDuplicateSession)
	}
	mu.Unlock()
	if n := len(f.srv.LocalSessions()); n != 1 {
		t.Fatalf("本副本会话数 = %d，期望 1", n)
	}
	if got, err := f.healthz(t, id1); err != nil || got != string(id1) {
		t.Fatalf("重复会话被拒绝后原会话不可用：%q %v", got, err)
	}

	// 3. 别的根签的、自称 cl-0001 的证书，与不带客户端证书，都被拒绝（401）。
	rogue := issue(t, f.pki.rogueAgentCA, pki.AgentTemplate(string(id1), pki.DefaultAgentValidity))
	before := counter(f.srv.m.rejected.WithLabelValues(rejectUnauthenticated))
	for name, certs := range map[string][]tls.Certificate{"别的根": {*rogue}, "无证书": nil} {
		d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: certs, RootCAs: f.pki.roots}}
		_, resp, err := d.Dial(f.url, nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s：err=%v resp=%v，期望 401", name, err, resp)
		}
	}
	if got := counter(f.srv.m.rejected.WithLabelValues(rejectUnauthenticated)) - before; got != 2 {
		t.Fatalf("rejected{unauthenticated} 增加 %d，期望 2", got)
	}

	// 4. 公共端口上没有 peer 认证：带着 remotedialer 的 peer 认证头连入的 agent 仍按证书登记为普通会话，不会
	//    成为 peer；公共端口上也没有 peer 链路的路径。
	cert2 := f.pki.agentCert(t, id2)
	h := http.Header{remotedialer.ID: {"gw-other"}, remotedialer.Token: {"known-token"}}
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert2}, RootCAs: f.pki.roots}}
	ws, _, err := d.Dial(f.url, h)
	if err != nil {
		t.Fatalf("带 peer 认证头的 cl-0002：%v", err)
	}
	defer func() { _ = ws.Close() }()
	waitFor(t, "cl-0002 的会话", func() bool { return f.srv.Connected(id2) })
	if f.srv.Connected("gw-other") || len(f.srv.PeerStatus()) != 0 {
		t.Fatal("公共端口登记了 peer")
	}
	peerURL := strings.Replace(f.url, "/agent/v1/tunnel", PeerLinkPath, 1)
	if _, resp, err := d.Dial(peerURL, nil); err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("公共端口上的 peer 链路：err=%v resp=%v，期望 404", err, resp)
	}

	// 5. 拨号只按 ID：cl-0003 没有会话时返回 ErrNoSession，不落到别的会话上。
	if _, err := f.srv.Dial(context.Background(), id3); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("拨没有会话的 cl-0003：%v", err)
	}
}

// TestDuplicateResponseBody：409 的响应体是 {"reason":"DuplicateSession"}（多集群规格 MC-07、§6）。
func TestDuplicateResponseBody(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	run(t, f.connector(t, id), agentHandler(id))
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
	cert := f.pki.agentCert(t, id)
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots}}
	_, resp, err := d.Dial(f.url, nil)
	if !errors.Is(err, websocket.ErrBadHandshake) || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("err=%v resp=%v，期望 409", err, resp)
	}
	var body struct{ Reason string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.Reason != ReasonDuplicateSession {
		t.Fatalf("响应体 %+v %v", body, err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
}

// TestRejectsNonAgentRequests：不是 WebSocket 升级的请求 400；带 Origin（浏览器发起）的升级 403。
func TestRejectsNonAgentRequests(t *testing.T) {
	f := newFixture(t)
	cert := f.pki.agentCert(t, clusterID(1))
	tlsConf := &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConf}}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+f.ts.Listener.Addr().String()+"/agent/v1/tunnel", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("普通 GET：%d，期望 400", resp.StatusCode)
	}
	d := websocket.Dialer{TLSClientConfig: tlsConf}
	_, resp, err = d.Dial(f.url, http.Header{"Origin": {"https://evil.example"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("带 Origin：err=%v resp=%v，期望 403", err, resp)
	}
	if f.srv.Connected(clusterID(1)) {
		t.Fatal("带 Origin 的请求建了会话")
	}
}

// TestMisroutedDialRejected：RFC 0001 §5.3 的故障注入在隧道层的对应——拨号器把发往 A 的请求交给 B 的会话。
// 拦住它的是内层 TLS：网关要求 agent 证书的 URI 主体备用名等于目标集群 ID（RFC 0002 §16 第二行）。
func TestMisroutedDialRejected(t *testing.T) {
	f := newFixture(t)
	a, b := clusterID(1), clusterID(2)
	run(t, f.connector(t, b), agentHandler(b))
	waitFor(t, "cl-0002 的会话", func() bool { return f.srv.Connected(b) })

	wrong := tunnel.DialFunc(func(ctx context.Context, _ tunnel.ClusterID) (net.Conn, error) {
		return f.srv.Dial(ctx, b) // 不论要哪个集群，都给 B 的会话
	})
	pool, err := inner.NewPool(inner.PoolOptions{Dialer: wrong, Certificate: fixed(f.pki.gateway), Trust: fixed(f.pki.agentTrust())})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, rt := range []http.RoundTripper{pool.Transport(a), pool.FreshTransport(a)} {
		resp, err := get(context.Background(), rt, a, inner.HealthzPath)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("串集群的请求到达了 %s", resp.Header.Get("X-Cluster"))
		}
		if !errors.Is(err, tunnel.ErrDialFailed) || !strings.Contains(err.Error(), "identity is matr:agent:cl-0002, want matr:agent:cl-0001") {
			t.Fatalf("错误 = %v", err)
		}
	}
	// 对照：正确路由时可达。
	if got, err := f.healthz(t, b); err != nil || got != string(b) {
		t.Fatalf("正确路由失败：%q %v", got, err)
	}
}

// TestAgentRefusesNonPseudoAddress：经隧道让 agent 拨固定伪地址以外的地址，agent 的连接授权回调拒绝，并结束
// 整个会话（remotedialer 的行为）；目标从未被连上，agent 随后重连（RFC 0002 §9.2、§16“隧道的连接授权”）。
func TestAgentRefusesNonPseudoAddress(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()
	var reached atomic.Int64
	go func() {
		for {
			c, err := target.Accept()
			if err != nil {
				return
			}
			reached.Add(1)
			_ = c.Close()
		}
	}()
	c := f.connector(t, id)
	run(t, c, agentHandler(id))
	waitFor(t, "会话", func() bool { return c.Connected() && f.srv.Connected(id) })
	connects := c.connects.Load()

	for _, addr := range []string{target.Addr().String(), "agent.invalid:80", "kubernetes.default.svc:443"} {
		conn, err := f.srv.dial(context.Background(), id, addr)
		if err == nil {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, err = conn.Read(make([]byte, 1))
			_ = conn.Close()
		}
		if err == nil {
			t.Fatalf("拨 %s 成功了", addr)
		}
		waitFor(t, "agent 重连", func() bool { return c.connects.Load() > connects && f.srv.Connected(id) })
		connects = c.connects.Load()
	}
	if reached.Load() != 0 {
		t.Fatalf("非伪地址的目标被连上 %d 次", reached.Load())
	}
	if got, err := f.healthz(t, id); err != nil || got != string(id) {
		t.Fatalf("重连后经伪地址访问：%q %v", got, err)
	}
}

// TestGatewayRefusesAgentDials：网关一侧的会话不接受 agent 发起的拨号；试图经隧道访问 hub 网络的会话被断开。
func TestGatewayRefusesAgentDials(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()
	var reached atomic.Int64
	go func() {
		for {
			c, err := target.Accept()
			if err != nil {
				return
			}
			reached.Add(1)
			_ = c.Close()
		}
	}()
	cert := f.pki.agentCert(t, id)
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots, NextProtos: []string{"http/1.1"}}}
	ws, _, err := d.Dial(f.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess := remotedialer.NewClientSessionWithDialer(authorize, ws, nil)
	installHandlers(ws, nil)
	served := make(chan struct{})
	go func() {
		defer close(served)
		_, _ = sess.Serve(context.Background())
		_ = ws.Close()
		sess.Close()
	}()
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
	conn, err := sess.Dial(context.Background(), "tcp", target.Addr().String())
	if err == nil {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.ReadAll(conn)
		_ = conn.Close()
	}
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Fatal("网关没有断开试图反向拨号的会话")
	}
	waitFor(t, "网关摘掉会话", func() bool { return !f.srv.Connected(id) })
	if reached.Load() != 0 {
		t.Fatalf("hub 一侧的目标被连上 %d 次", reached.Load())
	}
}
