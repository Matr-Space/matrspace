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

package impersonation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/assertion"
)

// MaxBodyBytes 是请求体上限，与网关一致。
const MaxBodyBytes = 3 << 20

// Proxy 是 impersonation 代理模块的实现：校验断言（RFC 0001 §6.6 的七项检查与 Audit-ID 等于 jti），
// 再以本集群对应通道的 impersonator 身份、按 (u2) 模拟断言里的主体，把请求转给本集群 apiserver。
type Proxy struct {
	// ClusterID 是本集群的不可变 ID：断言的受众必须是它。
	ClusterID assertion.ClusterID
	// IsHub 为 true 表示本集群是 hub 自己（spec.type: Hub）：平台 API 组在成员路径上一律拒绝，
	// 读也拒绝，错误信息指向 /apis（RFC 0001 §9.5）。
	IsHub bool
	// Verifier 校验断言。
	Verifier assertion.Verifier
	// APIServer 是本集群 apiserver 的地址。
	APIServer *url.URL
	// Transports 按通道给出带该通道 impersonator 令牌的 RoundTripper；缺少的通道一律拒绝。
	Transports map[assertion.Channel]http.RoundTripper
	Log        logr.Logger

	proxies map[assertion.Channel]*httputil.ReverseProxy
}

var _ Module = (*Proxy)(nil)

// Name 实现 Module。
func (p *Proxy) Name() string { return Name }

// Start 实现 Module。单集群模式下公钥集取自进程内的密钥环，不需要刷新。
//
// TODO(RFC 0001 §7.4；RFC 0002 §6.1)：多集群时经 /agent/v1/jwks 刷新断言验签公钥集。
func (p *Proxy) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// Handler 实现 Module：处理 /k8s/...。
func (p *Proxy) Handler() http.Handler {
	p.proxies = map[assertion.Channel]*httputil.ReverseProxy{}
	for ch, rt := range p.Transports {
		p.proxies[ch] = &httputil.ReverseProxy{
			Transport:     rt,
			FlushInterval: -1,
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.Out.URL.Scheme = p.APIServer.Scheme
				pr.Out.URL.Host = p.APIServer.Host
				pr.Out.Host = p.APIServer.Host
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if r.Context().Err() == nil {
					p.Log.Error(err, "proxy to apiserver", "path", r.URL.Path)
				}
				writeStatus(w, http.StatusBadGateway, "BadGateway", "apiserver unavailable")
			},
		}
	}
	return http.HandlerFunc(p.serve)
}

func (p *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	// 经隧道到达的 Impersonate-* 一律拒绝（RFC 0001 §5.1 第 4 点）。
	for k := range r.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "impersonate-") || strings.HasPrefix(lk, "x-remote-") {
			writeStatus(w, http.StatusBadRequest, "BadRequest", "identity headers are not accepted")
			return
		}
	}
	target, err := assertion.Target(r.RequestURI)
	if err != nil || !strings.HasPrefix(target, "/") {
		writeStatus(w, http.StatusBadRequest, "BadRequest", "bad request target")
		return
	}
	var body []byte
	if r.Body != nil && r.Body != http.NoBody {
		b, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
		if err != nil || len(b) > MaxBodyBytes {
			writeStatus(w, http.StatusRequestEntityTooLarge, "RequestEntityTooLarge", "request body too large")
			return
		}
		if len(b) > 0 {
			body = b
		}
	}
	binding := assertion.RequestBinding{Method: r.Method, ContentType: r.Header.Get("Content-Type"), Target: target}
	if body != nil {
		binding.BodySHA256 = assertion.BodyDigest(body)
	}
	claims, err := p.Verifier.Verify(r.Context(), r.Header.Get(assertion.Header), p.ClusterID, binding)
	if err != nil {
		p.Log.Info("assertion rejected", "reason", err.Error(), "target", pathOnly(target))
		writeStatus(w, http.StatusUnauthorized, "Unauthorized", "invalid cluster assertion")
		return
	}
	// 请求 ID 取候选 A：Audit-ID 必须等于 jti（RFC 0001 §3.3，已验证 5）。
	if r.Header.Get("Audit-ID") != claims.ID {
		writeStatus(w, http.StatusUnauthorized, "Unauthorized", "Audit-ID does not match the assertion")
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeStatus(w, http.StatusBadRequest, "BadRequest", "bad request target")
		return
	}
	if p.IsHub && isPlatformGroupPath(u.Path) {
		writeStatus(w, http.StatusForbidden, "Forbidden",
			"platform API groups of the hub are served under /apis, not /clusters/{hub}/... (RFC 0001 §9.5)")
		return
	}
	rp, ok := p.proxies[claims.Channel]
	if !ok {
		writeStatus(w, http.StatusForbidden, "Forbidden", fmt.Sprintf("channel %q is not enabled on this cluster", claims.Channel))
		return
	}

	out := r.Clone(r.Context())
	out.Header.Del(assertion.Header)
	out.Header.Del("Cookie")
	out.Header.Del("Authorization")
	setImpersonation(out.Header, claims)
	out.Header.Set("Audit-ID", claims.ID)
	out.URL = &url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	out.RequestURI = ""
	if body != nil {
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.ContentLength = int64(len(body))
	} else {
		out.Body = http.NoBody
		out.ContentLength = 0
	}
	rp.ServeHTTP(w, out)
}

// setImpersonation 按 (u2) 写成员侧的 impersonation 头：用户名是占位名，真实用户进附加信息与
// Impersonate-Uid，附加信息 path 取 member（RFC 0001 §9.2、§9.5；决定 D-2）。
func setImpersonation(h http.Header, c *assertion.Claims) {
	h.Set("Impersonate-User", assertion.ProxyUser)
	if c.UID != "" {
		h.Set("Impersonate-Uid", c.UID)
	}
	for _, g := range c.Groups {
		h.Add("Impersonate-Group", g)
	}
	extras := map[string]string{
		assertion.ExtraChannel:    string(c.Channel),
		assertion.ExtraCredential: string(c.Credential),
		assertion.ExtraPath:       assertion.PathMember,
		assertion.ExtraUser:       c.Subject,
	}
	if c.Scope != "" {
		extras[assertion.ExtraScope] = c.Scope
	}
	for k, v := range extras {
		h.Set("Impersonate-Extra-"+escapeExtraKey(k), v)
	}
}

func escapeExtraKey(key string) string {
	var b strings.Builder
	for i := 0; i < len(key); i++ {
		c := key[i]
		legal := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte("!#$&'*+-.^_`|~", c) >= 0
		if c == '%' || !legal {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// isPlatformGroupPath 判断路径是否落在平台 API 组上：/apis/<组>[/...]，组以 .matrspace.com 结尾。
func isPlatformGroupPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/apis/")
	if !ok {
		return false
	}
	group, _, _ := strings.Cut(rest, "/")
	group, _ = url.PathUnescape(group)
	return strings.HasSuffix(strings.ToLower(group), assertion.PlatformAPIGroupSuffix) ||
		strings.EqualFold(group, strings.TrimPrefix(assertion.PlatformAPIGroupSuffix, "."))
}

func pathOnly(target string) string {
	p, _, _ := strings.Cut(target, "?")
	return p
}

func writeStatus(w http.ResponseWriter, code int, reason, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message,
		Reason: metav1.StatusReason(reason), Code: int32(code),
	})
}
