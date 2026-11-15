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

// Package agent 是成员集群 agent 的 impersonation 代理原型（RFC 0001 §6.6、§9；RFC 0002 §9.5）。
//
// 流程：经 remotedialer 隧道连到网关；隧道内由网关拨到本地的内层 TLS 端点；端点核对断言、
// 请求绑定与 Audit-ID，按通道（与扩展）选 impersonator 身份，写 impersonation 头后转给本集群 apiserver。
package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"
	"k8s.io/apimachinery/pkg/util/proxy"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/request"

	"spike.local/impersonation/pkg/assertion"
	"spike.local/impersonation/pkg/common"
	"spike.local/impersonation/pkg/headers"
	"spike.local/impersonation/pkg/pki"
	"spike.local/impersonation/pkg/tokens"
)

// TunnelAddress 是网关在隧道里拨的固定地址；agent 只允许这一个。
const TunnelAddress = "agent-endpoint:443"

// Config 是 agent 的配置。
type Config struct {
	ClusterID   string
	GatewayURL  string // wss://<网关>/agent/v1/connect；为空时不连隧道（压测时直接访问内层端点）
	CertDir     string
	InnerListen string
	Kubeconfig  string // matr-agent 身份；也给出 apiserver 地址与 CA
	Namespace   string
	// Identities：键为 console、mcp，或 ext:<扩展名>:<通道>；值为 ServiceAccount 名。
	Identities map[string]string
	Mode       headers.Mode
	Path       string
	// CheckAuditID 为真时（候选 A）要求 Audit-ID 等于断言的 jti。
	CheckAuditID bool
	// MCPReadOnly 与 MCPAllow：回退档下 mcp 通道只放行读动词与清单内的资源（agent 代码过滤，RFC 0001 §9.4）。
	MCPReadOnly bool
	MCPAllow    []string // 形如 "/pods"、"apps/deployments"、"/pods/log"
	// RejectPlatformGroups：Hub 类型集群上成员路径拒绝平台 API 组（RFC 0001 §9.5）。
	RejectPlatformGroups bool
	MaxGroups            int
}

// Agent 是运行中的 agent。
type Agent struct {
	cfg      Config
	verifier *assertion.Verifier
	up       *common.Upstream
	tokens   *tokens.Source
	rif      *request.RequestInfoFactory
	rec      common.Recorder
	mcpAllow sets.Set[string]
}

// New 建 agent。
func New(cfg Config) (*Agent, error) {
	pub, err := pki.LoadPublicKey(cfg.CertDir + "/assertion.pub")
	if err != nil {
		return nil, err
	}
	rc, err := common.LoadConfig(cfg.Kubeconfig)
	if err != nil {
		return nil, err
	}
	up, err := common.NewUpstream(rc)
	if err != nil {
		return nil, err
	}
	a := &Agent{
		cfg: cfg,
		verifier: &assertion.Verifier{
			Keys:      map[string]*ecdsa.PublicKey{"assertion-v05": pub},
			Audience:  "matr:cluster:" + cfg.ClusterID,
			Skew:      10 * time.Second,
			MaxGroups: cfg.MaxGroups,
		},
		up:       up,
		tokens:   &tokens.Source{Client: common.Clientset(rc), Namespace: cfg.Namespace, Expiration: 600 * time.Second, RenewAhead: 2 * time.Minute},
		rif:      &request.RequestInfoFactory{APIPrefixes: sets.NewString("api", "apis"), GrouplessAPIPrefixes: sets.NewString("api")},
		mcpAllow: sets.New(cfg.MCPAllow...),
	}
	return a, nil
}

// Run 启动内层端点、令牌维护与隧道，直到 ctx 结束。
func (a *Agent) Run(ctx context.Context) error {
	names := []string{}
	for _, n := range a.cfg.Identities {
		names = append(names, n)
	}
	go a.tokens.Maintain(ctx, names)

	cert, err := pki.LoadPair(a.cfg.CertDir, "agent-"+a.cfg.ClusterID)
	if err != nil {
		return err
	}
	pool, err := pki.LoadPool(a.cfg.CertDir + "/ca.crt")
	if err != nil {
		return err
	}
	inner := &http.Server{
		Handler: a.mux(),
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			ClientCAs:    pool,
			ClientAuth:   tls.RequireAndVerifyClientCert,
			MinVersion:   tls.VersionTLS13,
			VerifyPeerCertificate: func(_ [][]byte, chains [][]*x509.Certificate) error {
				// 只接受网关的隧道客户端证书（RFC 0002 §9.5）。
				if len(chains) == 0 || chains[0][0].Subject.CommonName != "matr:gateway" {
					return fmt.Errorf("内层 TLS 只接受 matr:gateway")
				}
				return nil
			},
		},
		ReadHeaderTimeout: 30 * time.Second,
	}
	ln, err := net.Listen("tcp", a.cfg.InnerListen)
	if err != nil {
		return err
	}
	go func() {
		if err := inner.ServeTLS(ln, "", ""); err != nil && err != http.ErrServerClosed {
			fmt.Println("内层端点：", err)
		}
	}()
	go func() { <-ctx.Done(); _ = inner.Close() }()

	if a.cfg.GatewayURL == "" {
		<-ctx.Done()
		return nil
	}
	d := &websocket.Dialer{
		TLSClientConfig:  &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: pool, MinVersion: tls.VersionTLS12},
		HandshakeTimeout: 10 * time.Second,
	}
	auth := func(proto, address string) bool { return proto == "tcp" && address == TunnelAddress }
	local := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var nd net.Dialer
		return nd.DialContext(ctx, "tcp", ln.Addr().String())
	}
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := remotedialer.ConnectToProxyWithDialer(ctx, a.cfg.GatewayURL, nil, auth, d, local, nil)
		if ctx.Err() != nil {
			break
		}
		fmt.Println("隧道断开：", err)
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		time.Sleep(backoff)
		if backoff < 60*time.Second {
			backoff *= 2
		}
	}
	return nil
}

func (a *Agent) mux() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	m.HandleFunc("/debug/stats", a.stats)
	m.HandleFunc("/k8s/", a.serveK8s)
	return m
}

func (a *Agent) stats(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	common.ServeJSON(w, map[string]any{
		"latency":         a.rec.Snapshot(r.URL.Query().Get("reset") == "1"),
		"tokenRequests":   a.tokens.Requests.Load(),
		"heapInuseMiB":    float64(ms.HeapInuse) / (1 << 20),
		"sysMiB":          float64(ms.Sys) / (1 << 20),
		"rssMiB":          rssMiB(),
		"identityCount":   len(a.cfg.Identities),
		"goroutines":      runtime.NumGoroutine(),
		"sampledAtUnixMs": time.Now().UnixMilli(),
	})
}

func rssMiB() float64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return -1
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			var kb float64
			_, _ = fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(l, "VmRSS:")), "%f", &kb)
			return kb / 1024
		}
	}
	return -1
}

const maxBody = 3 << 20

func deny(w http.ResponseWriter, code int, format string, args ...any) {
	http.Error(w, "agent: "+fmt.Sprintf(format, args...), code)
}

func (a *Agent) serveK8s(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	// 硬约束 1：经隧道到达的请求带任何 Impersonate-* 一律拒绝（RFC 0001 §5.1）。
	if headers.HasImpersonation(r.Header) {
		deny(w, http.StatusBadRequest, "入站请求带 Impersonate-* 头")
		return
	}
	c, err := a.verifier.Verify(r.Header.Get(assertion.HeaderName))
	if err != nil {
		deny(w, http.StatusUnauthorized, "断言无效：%v", err)
		return
	}
	target := strings.TrimPrefix(r.RequestURI, "/k8s")
	upgrade := common.IsUpgrade(r)
	var body []byte
	if !upgrade && r.Body != nil {
		body, err = io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil || len(body) > maxBody {
			deny(w, http.StatusRequestEntityTooLarge, "请求体过大或读取失败")
			return
		}
	}
	if got := assertion.Binding(r.Method, r.Header.Get("Content-Type"), target, body); got != c.RTH {
		deny(w, http.StatusUnauthorized, "请求绑定不符")
		return
	}
	if a.cfg.CheckAuditID && r.Header.Get("Audit-ID") != c.JTI {
		deny(w, http.StatusBadRequest, "Audit-ID %q 不等于断言的 jti %q", r.Header.Get("Audit-ID"), c.JTI)
		return
	}
	key := c.Chan
	if c.Ext != "" {
		key = "ext:" + c.Ext + ":" + c.Chan
	}
	sa, ok := a.cfg.Identities[key]
	if !ok {
		deny(w, http.StatusForbidden, "本集群没有身份 %s", key)
		return
	}
	// 解析请求属性：回退档下 mcp 通道的过滤、Hub 类型集群上的平台组拒绝都要用。
	probe, _ := http.NewRequest(r.Method, target, nil)
	info, err := a.rif.NewRequestInfo(probe)
	if err != nil {
		deny(w, http.StatusBadRequest, "解析请求：%v", err)
		return
	}
	if a.cfg.RejectPlatformGroups && info.IsResourceRequest && strings.HasSuffix(info.APIGroup, "matrspace.com") {
		deny(w, http.StatusForbidden, "成员路径不受理平台 API 组 %s，改用 /apis", info.APIGroup)
		return
	}
	if c.Chan == "mcp" && a.cfg.MCPReadOnly {
		res := info.APIGroup + "/" + info.Resource
		if info.Subresource != "" {
			res += "/" + info.Subresource
		}
		readVerb := info.Verb == "get" || info.Verb == "list" || info.Verb == "watch"
		if !info.IsResourceRequest {
			readVerb = r.Method == http.MethodGet
			res = "nonresource"
		}
		if !readVerb || (info.IsResourceRequest && !a.mcpAllow.Has(res)) {
			deny(w, http.StatusForbidden, "回退档：mcp 通道不放行 %s %s", info.Verb, res)
			return
		}
	}
	tok, err := a.tokens.Token(r.Context(), sa)
	if err != nil {
		deny(w, http.StatusServiceUnavailable, "取令牌：%v", err)
		return
	}
	rt := a.up.H2
	if upgrade {
		rt = a.up.H1
	}
	tu, err := url.Parse(target)
	if err != nil {
		deny(w, http.StatusBadRequest, "请求目标：%v", err)
		return
	}
	// 出站请求头：去掉断言与凭据，换成 impersonator 的令牌，再按断言写 impersonation 头。
	h := r.Header
	h.Del(assertion.HeaderName)
	h.Del("Authorization")
	h.Del("Cookie")
	h.Set("Authorization", "Bearer "+tok)
	headers.Apply(h, c, headers.Options{Mode: a.cfg.Mode, Path: a.cfg.Path})
	if a.cfg.CheckAuditID {
		h.Set("Audit-ID", c.JTI)
	} else {
		h.Del("Audit-ID")
	}
	if body != nil {
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
	}
	// 转发用 apimachinery 的可升级代理处理器（RFC 0001 §4.3：exec、日志流、watch 都经它）。
	// 路径保留原始编码（RawPath），查询串原样保留；升级请求的目标只取 Location，所以查询串也写进 Location。
	r.URL.RawQuery = tu.RawQuery
	loc := &url.URL{Scheme: a.up.URL.Scheme, Host: a.up.URL.Host, Path: tu.Path, RawPath: tu.RawPath, RawQuery: tu.RawQuery}
	ph := proxy.NewUpgradeAwareHandler(loc, rt, false, false, responder{})
	ph.UseLocationHost = true
	ph.FlushInterval = -1
	ph.ServeHTTP(w, r)
	d := time.Since(start)
	a.rec.Add(key, d)
	// 汇总标签：回调请求与直接请求各一组（RFC 0003 §8.7 的比较用）。
	if c.Ext != "" {
		a.rec.Add("all:callback", d)
	} else {
		a.rec.Add("all:direct", d)
	}
}

type responder struct{}

func (responder) Error(w http.ResponseWriter, _ *http.Request, err error) {
	deny(w, http.StatusBadGateway, "转发：%v", err)
}
