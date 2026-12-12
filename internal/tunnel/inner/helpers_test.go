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
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-logr/logr"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/tunneltest"
)

// testPKI 是按平台模板签出的一套证书（internal/pki），另有一个与平台无关的根做反例。
type testPKI struct {
	root                         *pki.CA
	roots                        *x509.CertPool
	agentCA, gatewayCA, hostCA   *pki.CA
	extraAgentCA                 *pki.CA // 同一个根签的第二个 agent 中间 CA，不在信任材料里
	rogueRoot                    *pki.CA
	rogueAgentCA, rogueGatewayCA *pki.CA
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
		root:           root,
		roots:          x509.NewCertPool(),
		agentCA:        inter(root, pki.KindAgent),
		gatewayCA:      inter(root, pki.KindGateway),
		hostCA:         inter(root, pki.KindHost),
		extraAgentCA:   inter(root, pki.KindAgent),
		rogueRoot:      rogue,
		rogueAgentCA:   inter(rogue, pki.KindAgent),
		rogueGatewayCA: inter(rogue, pki.KindGateway),
	}
	p.roots.AddCert(root.Cert)
	return p
}

func issue(t testing.TB, ca *pki.CA, tmpl pki.LeafTemplate) *tls.Certificate {
	t.Helper()
	l, err := pki.IssueLeaf(ca, tmpl, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tlsCert(l.Cert, l.Key, l.Chain...)
}

func tlsCert(leaf *x509.Certificate, key any, chain ...*x509.Certificate) *tls.Certificate {
	c := &tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf}
	for _, x := range chain {
		c.Certificate = append(c.Certificate, x.Raw)
	}
	return c
}

func (p *testPKI) agentCert(t testing.TB, id tunnel.ClusterID) *tls.Certificate {
	return issue(t, p.agentCA, pki.AgentTemplate(string(id), pki.DefaultAgentValidity))
}

func (p *testPKI) gatewayCert(t testing.TB) *tls.Certificate {
	return issue(t, p.gatewayCA, pki.GatewayTunnelTemplate())
}

func (p *testPKI) hostCert(t testing.TB, id string) *tls.Certificate {
	return issue(t, p.hostCA, pki.HostTemplate(id, pki.DefaultHostValidity))
}

func (p *testPKI) agentTrust() Trust {
	return Trust{Roots: p.roots, Intermediates: []*x509.Certificate{p.agentCA.Cert}}
}

func (p *testPKI) gatewayTrust() Trust {
	return Trust{Roots: p.roots, Intermediates: []*x509.Certificate{p.gatewayCA.Cert}}
}

// craft 绕过平台模板直接签一张叶子（模板不允许签的反例）。
func craft(t testing.TB, parent *pki.CA, mutate func(*x509.Certificate)) *tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: "crafted"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	mutate(tmpl)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent.Cert, &key.PublicKey, parent.Key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	var chain []*x509.Certificate
	if parent.Kind != "" {
		chain = append(chain, parent.Cert)
	}
	return tlsCert(leaf, key, chain...)
}

func mustURI(t testing.TB, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func fixed[T any](v T) func() (T, error) { return func() (T, error) { return v, nil } }

// testAgent 是 agent 一侧：在内存隧道上登记一个会话，拨入的连接交给内层 TLS 服务。
type testAgent struct {
	id      tunnel.ClusterID
	accepts atomic.Int64 // 拨入的连接数（每条都要做一次内层 TLS 握手）
	hits    atomic.Int64 // 到达处理器的请求数
}

// agentHandler 是测试用的 agent 端点：每个响应都带本集群 ID，调用方据此检查串集群。
//
//	/healthz  200 "ok"
//	/echo     JSON {"cluster","proto"}
//	/upgrade  101 之后回显，直到连接出错
func (a *testAgent) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(HealthzPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Cluster", string(a.id))
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Cluster", string(a.id))
		_ = json.NewEncoder(w).Encode(map[string]string{"cluster": string(a.id), "proto": r.Proto})
	})
	mux.HandleFunc("/upgrade", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" || r.ProtoMajor != 1 {
			http.Error(w, "upgrade required", http.StatusBadRequest)
			return
		}
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test\r\nX-Cluster: " + string(a.id) + "\r\n\r\n")
		_ = brw.Flush()
		_, _ = io.Copy(c, brw.Reader)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		mux.ServeHTTP(w, r)
	})
}

// startAgent 登记集群 id 的会话：agent 按 o 终结内层 TLS，端点是 testAgent.handler。
func startAgent(t testing.TB, tun *tunneltest.InMemory, id tunnel.ClusterID, o ServerOptions) *testAgent {
	t.Helper()
	return startAgentWith(t, tun, id, o, nil)
}

// startAgentWith 同 startAgent，端点换成 h（h 为空时用 testAgent.handler）。
func startAgentWith(t testing.TB, tun *tunneltest.InMemory, id tunnel.ClusterID, o ServerOptions, h http.Handler) *testAgent {
	t.Helper()
	a := &testAgent{id: id}
	if h == nil {
		h = a.handler()
	}
	ln := NewPipeListener()
	srv := NewServer(h, ServerConfig(o), logr.Discard())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close(); _ = ln.Close(); <-done })
	if err := tun.Connect(id, func(c net.Conn) {
		a.accepts.Add(1)
		x, y, err := loopbackPair()
		if err != nil {
			_ = c.Close()
			return
		}
		relay(c, x)
		if ln.Push(context.Background(), y) != nil {
			_ = y.Close()
		}
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

// loopbackPair 返回经本机 TCP 相连的两端。内存隧道的连接是 net.Pipe，两端都同步：TLS 1.3 的服务端拒绝客户端
// 证书、发告警时，与正在写请求的客户端互相等待，直到握手超时。真实隧道里 remotedialer 的流有读缓冲，不会
// 这样；在 agent 一侧插一段带内核缓冲的转发，让测试里的时序与真实隧道一致。
func loopbackPair() (net.Conn, net.Conn, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			c = nil
		}
		accepted <- c
	}()
	d, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return nil, nil, err
	}
	a := <-accepted
	if a == nil {
		_ = d.Close()
		return nil, nil, net.ErrClosed
	}
	return d, a, nil
}

// relay 在 a、b 之间双向拷贝，任一方向结束时关闭两端。
func relay(a, b net.Conn) {
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		_ = dst.Close()
		_ = src.Close()
	}
	go cp(a, b)
	go cp(b, a)
}

// agentOptions 是正常的 agent 一侧参数。
func (p *testPKI) agentOptions(t testing.TB, id tunnel.ClusterID) ServerOptions {
	return ServerOptions{Certificate: fixed(p.agentCert(t, id)), Trust: fixed(p.gatewayTrust())}
}

// newPool 返回经 d 拨号的网关一侧连接池（正常的网关证书与信任材料）。
func (p *testPKI) newPool(t testing.TB, d tunnel.Dialer, sessions tunnel.SessionRegistry) *Pool {
	t.Helper()
	pool, err := NewPool(PoolOptions{
		Dialer: d, Sessions: sessions,
		Certificate: fixed(p.gatewayCert(t)), Trust: fixed(p.agentTrust()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// response 是一次请求的结果，响应体已读完并关闭。
type response struct {
	StatusCode int
	Proto      string
	ProtoMajor int
	Header     http.Header
	Body       []byte
}

// get 经 rt 请求集群 id 的 agent 端点，读完响应体。
func get(t testing.TB, rt http.RoundTripper, id tunnel.ClusterID, path string) (response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+AgentHost(id)+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return response{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return response{resp.StatusCode, resp.Proto, resp.ProtoMajor, resp.Header, body}, err
}

// upgrade 经 rt 发一个升级请求。101 时返回之后的双向流（调用方负责关闭），否则流为空。
func upgrade(t testing.TB, rt http.RoundTripper, id tunnel.ClusterID) (response, io.ReadWriteCloser, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+AgentHost(id)+"/upgrade", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "test")
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return response{}, nil, err
	}
	r := response{StatusCode: resp.StatusCode, Proto: resp.Proto, ProtoMajor: resp.ProtoMajor, Header: resp.Header}
	rwc, ok := resp.Body.(io.ReadWriteCloser)
	if resp.StatusCode != http.StatusSwitchingProtocols || !ok {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusSwitchingProtocols {
			t.Fatalf("101 的响应体不是 io.ReadWriteCloser：%T", resp.Body)
		}
		return r, nil, nil
	}
	return r, rwc, nil
}

// echoLine 经双向流写一行并读回。
func echoLine(rwc io.ReadWriter, line string) (string, error) {
	if _, err := io.WriteString(rwc, line+"\n"); err != nil {
		return "", err
	}
	got, err := bufio.NewReader(rwc).ReadString('\n')
	if err != nil {
		return "", err
	}
	return got[:len(got)-1], nil
}
