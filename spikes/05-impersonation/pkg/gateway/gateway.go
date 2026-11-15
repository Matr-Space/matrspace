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

// Package gateway 是网关的最小原型，只做验证 5 用得到的部分：
//   - 静态测试令牌认证（每个令牌对应一个平台主体与通道，代替真实的端点分通道）；
//   - 丢弃外部传入的 Impersonate-* 与 Audit-ID，自己生成请求 ID；
//   - /clusters/{name}/...：签发绑定单次请求的断言，Audit-ID 取断言的 jti，经 remotedialer 隧道内的
//     内层 TLS（HTTP/2，升级请求另走 HTTP/1.1）转给 agent；
//   - /apis/<*.matrspace.com>/...：hub 路径，以 hub 侧两个 impersonator 身份直接访问 hub apiserver。
package gateway

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rancher/remotedialer"

	"spike.local/impersonation/pkg/agent"
	"spike.local/impersonation/pkg/assertion"
	"spike.local/impersonation/pkg/common"
	"spike.local/impersonation/pkg/headers"
	"spike.local/impersonation/pkg/pki"
	"spike.local/impersonation/pkg/tokens"
)

// Principal 是一个测试令牌对应的平台主体。
type Principal struct {
	User       string   `json:"user"`
	UID        string   `json:"uid"`
	Groups     []string `json:"groups"`
	Channel    string   `json:"channel"`
	Credential string   `json:"credential"`
	Scope      string   `json:"scope,omitempty"`
	MCPClient  string   `json:"mcpClient,omitempty"`
	MCPTool    string   `json:"mcpTool,omitempty"`
	Ext        string   `json:"ext,omitempty"`
	OCred      string   `json:"ocred,omitempty"`
	Reauth     bool     `json:"reauth,omitempty"`
}

// Config 是网关的配置。
type Config struct {
	Listen        string
	CertDir       string
	TokensFile    string
	Clusters      map[string]string // 集群名 → 集群 ID
	HubKubeconfig string            // 网关自己的身份（matr-apiserver）；为空时不提供 hub 路径
	HubNamespace  string
	HubIdentities map[string]string // console、mcp、ext:<名>:<通道> → ServiceAccount 名
	HubMode       headers.Mode
	AuditLog      string
	ReqIDInExtra  bool // 候选 B 的对照：请求 ID 放进附加信息
}

// Gateway 是运行中的网关。
type Gateway struct {
	cfg     Config
	key     *ecdsa.PrivateKey
	tokens  map[string]Principal
	tunnel  *remotedialer.Server
	inner   *tls.Config
	hubUp   *common.Upstream
	hubToks *tokens.Source

	mu       sync.Mutex
	auditOut io.Writer
	h2       map[string]*http.Transport
}

// New 建网关。
func New(cfg Config) (*Gateway, error) {
	key, err := pki.LoadSigningKey(cfg.CertDir + "/assertion.key")
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(cfg.TokensFile)
	if err != nil {
		return nil, err
	}
	toks := map[string]Principal{}
	if err := json.Unmarshal(b, &toks); err != nil {
		return nil, err
	}
	pool, err := pki.LoadPool(cfg.CertDir + "/ca.crt")
	if err != nil {
		return nil, err
	}
	tc, err := pki.LoadPair(cfg.CertDir, "tunnel-client")
	if err != nil {
		return nil, err
	}
	g := &Gateway{cfg: cfg, key: key, tokens: toks, h2: map[string]*http.Transport{},
		inner: &tls.Config{Certificates: []tls.Certificate{tc}, RootCAs: pool, MinVersion: tls.VersionTLS13}}
	g.tunnel = remotedialer.New(g.authAgent, remotedialer.DefaultErrorWriter)
	if cfg.HubKubeconfig != "" {
		rc, err := common.LoadConfig(cfg.HubKubeconfig)
		if err != nil {
			return nil, err
		}
		if g.hubUp, err = common.NewUpstream(rc); err != nil {
			return nil, err
		}
		g.hubToks = &tokens.Source{Client: common.Clientset(rc), Namespace: cfg.HubNamespace, Expiration: 600 * time.Second, RenewAhead: 2 * time.Minute}
	}
	g.auditOut = os.Stdout
	if cfg.AuditLog != "" {
		f, err := os.OpenFile(cfg.AuditLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		g.auditOut = f
	}
	return g, nil
}

// authAgent：会话的集群身份只取自 agent 的客户端证书（RFC 0002 §9.5 外层）。
func (g *Gateway) authAgent(r *http.Request) (string, bool, error) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return "", false, nil
	}
	cn := r.TLS.VerifiedChains[0][0].Subject.CommonName
	id, ok := strings.CutPrefix(cn, "matr:agent:")
	return id, ok, nil
}

// Run 启动网关。
func (g *Gateway) Run(ctx context.Context) error {
	cert, err := pki.LoadPair(g.cfg.CertDir, "gateway")
	if err != nil {
		return err
	}
	pool, _ := pki.LoadPool(g.cfg.CertDir + "/ca.crt")
	srv := &http.Server{
		Addr:    g.cfg.Listen,
		Handler: g,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			ClientCAs:    pool,
			// 只索取、不判定客户端证书；判定在处理器里逐请求做（RFC 0002 §5.2）。
			ClientAuth: tls.VerifyClientCertIfGiven,
			MinVersion: tls.VersionTLS12,
		},
		ReadHeaderTimeout: 30 * time.Second,
	}
	if g.hubToks != nil {
		names := []string{}
		for _, n := range g.cfg.HubIdentities {
			names = append(names, n)
		}
		go g.hubToks.Maintain(ctx, names)
	}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	err = srv.ListenAndServeTLS("", "")
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func newRequestID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "req-" + strings.ToUpper(hex.EncodeToString(b))
}

type auditRecord struct {
	Time      string `json:"time"`
	RID       string `json:"rid"`
	JTI       string `json:"jti"`
	User      string `json:"user"`
	Channel   string `json:"channel"`
	MCPClient string `json:"mcpClient,omitempty"`
	MCPTool   string `json:"mcpTool,omitempty"`
	MCPCall   string `json:"mcpCall,omitempty"`
	Ext       string `json:"ext,omitempty"`
	Method    string `json:"method"`
	URI       string `json:"uri"`
	Route     string `json:"route"`
	Cluster   string `json:"cluster,omitempty"`
	Status    int    `json:"status"`
	UpAudit   string `json:"upstreamAuditID,omitempty"`
}

func (g *Gateway) audit(rec auditRecord) {
	b, _ := json.Marshal(rec)
	g.mu.Lock()
	defer g.mu.Unlock()
	_, _ = g.auditOut.Write(append(b, '\n'))
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/agent/v1/connect") {
		g.tunnel.ServeHTTP(w, r)
		return
	}
	// 硬约束 1：丢弃外部传入的 Impersonate-*；入口处丢弃外部传入的 Audit-ID（RFC 0001 §3.3、§5.1）。
	headers.Strip(r.Header)
	r.Header.Del("Audit-ID")
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	p, ok := g.tokens[tok]
	if !ok || tok == "" {
		http.Error(w, "gateway: 未认证", http.StatusUnauthorized)
		return
	}
	rid := newRequestID()
	jti := rid + ".1"
	sw := &statusWriter{ResponseWriter: w, code: 200}
	rec := auditRecord{Time: time.Now().UTC().Format(time.RFC3339Nano), RID: rid, JTI: jti, User: p.User, Channel: p.Channel,
		MCPClient: p.MCPClient, MCPTool: p.MCPTool, Ext: p.Ext, Method: r.Method, URI: r.RequestURI}
	if p.Channel == "mcp" {
		rec.MCPCall = "call-" + rid[4:12]
	}
	defer func() {
		rec.Status = sw.code
		rec.UpAudit = sw.Header().Get("Audit-Id")
		g.audit(rec)
	}()
	switch {
	case strings.HasPrefix(r.URL.Path, "/clusters/"):
		rec.Route = "member"
		rec.Cluster, _, _ = strings.Cut(strings.TrimPrefix(r.URL.Path, "/clusters/"), "/")
		g.serveCluster(sw, r, p, rid, jti)
	case g.hubUp != nil && (strings.HasPrefix(r.URL.Path, "/apis/") || hubDiscovery(r.URL.Path)):
		rec.Route = "hub"
		rec.Cluster = "hub"
		g.serveHub(sw, r, p, rid, jti)
	default:
		rec.Route = "none"
		http.Error(sw, "gateway: 不受理的路径", http.StatusNotFound)
	}
}

func (g *Gateway) claims(p Principal, aud, rid, jti, rth string) *assertion.Claims {
	now := time.Now().Unix()
	c := &assertion.Claims{Ver: 1, Iss: "https://hub.v05.invalid", Aud: aud, Sub: p.User, UID: p.UID, Groups: p.Groups,
		Chan: p.Channel, Cred: p.Credential, OCred: p.OCred, Scope: p.Scope, JTI: jti, RID: rid, RTH: rth,
		Iat: now, Exp: now + 30, Ext: p.Ext, ReqIDInExtra: g.cfg.ReqIDInExtra}
	if p.Channel == "mcp" {
		c.MCP = &assertion.MCP{Client: p.MCPClient, Tool: p.MCPTool}
	}
	return c
}

func readBody(r *http.Request) ([]byte, error) {
	if common.IsUpgrade(r) || r.Body == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r.Body, 3<<20+1))
}

func (g *Gateway) clusterTransport(id string, upgrade bool) *http.Transport {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return g.tunnel.Dialer(id)(ctx, "tcp", agent.TunnelAddress)
	}
	tc := g.inner.Clone()
	tc.ServerName = pki.AgentDNS(id)
	if upgrade {
		tc.NextProtos = []string{"http/1.1"}
		return &http.Transport{DialContext: dial, TLSClientConfig: tc, ForceAttemptHTTP2: false,
			TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if t, ok := g.h2[id]; ok {
		return t
	}
	// 内层 TLS 用 HTTP/2，按集群复用连接（RFC 0002 §9.5）。
	t := &http.Transport{DialContext: dial, TLSClientConfig: tc, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second}
	g.h2[id] = t
	return t
}

func (g *Gateway) serveCluster(w http.ResponseWriter, r *http.Request, p Principal, rid, jti string) {
	rest := strings.TrimPrefix(r.URL.Path, "/clusters/")
	name, _, _ := strings.Cut(rest, "/")
	id, ok := g.cfg.Clusters[name]
	if !ok {
		http.Error(w, "gateway: 没有这个集群", http.StatusNotFound)
		return
	}
	if !g.tunnel.HasSession(id) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "gateway: 隧道未连接", http.StatusServiceUnavailable)
		return
	}
	// 请求目标：网关写在出站请求行上的字节去掉 agent 端点前缀，即原始请求行去掉 /clusters/<名>（RFC 0001 §6.6）。
	target := strings.TrimPrefix(r.RequestURI, "/clusters/"+name)
	if target == "" {
		target = "/"
	}
	body, err := readBody(r)
	if err != nil {
		http.Error(w, "gateway: 读请求体失败", http.StatusBadRequest)
		return
	}
	c := g.claims(p, "matr:cluster:"+id, rid, jti, assertion.Binding(r.Method, r.Header.Get("Content-Type"), target, body))
	sig, err := assertion.Sign(g.key, "assertion-v05", c)
	if err != nil {
		http.Error(w, "gateway: 签发断言失败", http.StatusInternalServerError)
		return
	}
	upgrade := common.IsUpgrade(r)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			raw := "/k8s" + target
			pathPart, query, _ := strings.Cut(raw, "?")
			pu, _ := url.Parse(pathPart)
			pr.Out.URL = &url.URL{Scheme: "https", Host: agent.TunnelAddress, Path: pu.Path, RawPath: pu.RawPath, RawQuery: query}
			pr.Out.Host = pki.AgentDNS(id)
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Set(assertion.HeaderName, sig)
			pr.Out.Header.Set("Audit-ID", jti)
			if body != nil {
				pr.Out.Body = io.NopCloser(bytes.NewReader(body))
				pr.Out.ContentLength = int64(len(body))
			}
		},
		Transport:     g.clusterTransport(id, upgrade),
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, fmt.Sprintf("gateway: 经隧道转发失败：%v", err), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

// hubDiscovery：hub 路径上放行的发现类非资源请求（kubectl 要靠它们找到平台 API 组）。
// RFC 0001 §4.1 没有写 /apis 根路径与发现文档怎样处理，原型先原样放行，由 hub 侧 impersonator 的
// nonResourceURLs 规则裁决。
func hubDiscovery(p string) bool {
	switch p {
	case "/api", "/api/v1", "/apis", "/version", "/openapi/v2", "/openapi/v3":
		return true
	}
	return strings.HasPrefix(p, "/openapi/v3/apis/") && strings.Contains(p, "matrspace.com/")
}

func (g *Gateway) serveHub(w http.ResponseWriter, r *http.Request, p Principal, rid, jti string) {
	// /apis 只代理白名单内的组：原型里只放 *.matrspace.com（RFC 0001 §4.1）。
	if !hubDiscovery(r.URL.Path) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/apis/"), "/")
		if len(parts) == 0 || !strings.HasSuffix(parts[0], "matrspace.com") {
			http.Error(w, "gateway: /apis 只代理平台 API 组", http.StatusNotFound)
			return
		}
	}
	key := p.Channel
	if p.Ext != "" {
		key = "ext:" + p.Ext + ":" + p.Channel
	}
	sa, ok := g.cfg.HubIdentities[key]
	if !ok {
		http.Error(w, "gateway: hub 上没有身份 "+key, http.StatusForbidden)
		return
	}
	tok, err := g.hubToks.Token(r.Context(), sa)
	if err != nil {
		http.Error(w, "gateway: 取令牌失败："+err.Error(), http.StatusServiceUnavailable)
		return
	}
	c := g.claims(p, "matr:cluster:hub", rid, jti, "")
	upgrade := common.IsUpgrade(r)
	rt := g.hubUp.H2
	if upgrade {
		rt = g.hubUp.H1
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pathPart, query, _ := strings.Cut(r.RequestURI, "?")
			pu, _ := url.Parse(pathPart)
			pr.Out.URL = &url.URL{Scheme: g.hubUp.URL.Scheme, Host: g.hubUp.URL.Host, Path: pu.Path, RawPath: pu.RawPath, RawQuery: query}
			pr.Out.Host = g.hubUp.URL.Host
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Set("Authorization", "Bearer "+tok)
			headers.Apply(pr.Out.Header, c, headers.Options{Mode: g.cfg.HubMode, Path: "hub", Reauth: p.Reauth})
			pr.Out.Header.Set("Audit-ID", jti)
		},
		Transport:     rt,
		FlushInterval: -1,
	}
	proxy.ServeHTTP(w, r)
}
