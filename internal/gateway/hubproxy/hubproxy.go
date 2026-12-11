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

// Package hubproxy 是 /apis/<组>/... 的处理器：以 hub 侧 console impersonator 的身份、按 (u2) 模拟
// 已认证的用户，把白名单内平台 API 组的请求转给 hub apiserver（RFC 0001 §4.1、§9.1、§9.2；决定
// D-2、H-7）。它与 internal/gateway/filters、internal/agent/impersonation 是仅有的三处可以写身份类
// 请求头的包（RFC 0001 §5.1 第 3 点；hack/verify-identity-headers.sh）。
package hubproxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
	"matrspace.com/matrspace/internal/requestinfo"
	"matrspace.com/matrspace/internal/tokens"
)

// AllowedGroups 是 /apis 上可代理的平台 API 组（RFC 0001 §4.1 的白名单，内核六组）。
//
// TODO(RFC 0001 §4.1；RFC 0004 §21)：Cluster API 一侧按资源逐个列出，随自建集群实现补上。
var AllowedGroups = []string{
	"iam.matrspace.com",
	"tenant.matrspace.com",
	"cluster.matrspace.com",
	"extension.matrspace.com",
	"delivery.matrspace.com",
	"ops.matrspace.com",
}

// Options 是 hub 代理的参数。
type Options struct {
	// HubConfig 是 hub apiserver 的连接配置；只用其中的地址与 TLS 设置，凭据一律不用。
	HubConfig *rest.Config
	// Tokens 为 Impersonator 取令牌。
	Tokens *tokens.Source
	// Impersonator 是 hub 侧 console 通道的 impersonator（RFC 0001 §9.1：matr-platform 里的
	// matr-hub-impersonator-console）。
	Impersonator tokens.Identity
	Log          logr.Logger
}

// New 返回 /apis/ 的处理器。
func New(o Options) (http.Handler, error) {
	target, err := url.Parse(o.HubConfig.Host)
	if err != nil || target.Host == "" {
		return nil, fmt.Errorf("invalid hub host %q", o.HubConfig.Host)
	}
	if target.Scheme == "" {
		target.Scheme = "https"
	}
	base, err := AnonymousTransport(o.HubConfig)
	if err != nil {
		return nil, err
	}
	rp := &httputil.ReverseProxy{
		Transport:     o.Tokens.Transport(base, o.Impersonator),
		FlushInterval: -1, // watch 逐条转发
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = pr.In.URL.Path
			pr.Out.URL.RawPath = pr.In.URL.RawPath
			pr.Out.Host = target.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			o.Log.Error(err, "hub proxy", "path", r.URL.Path)
			WriteStatus(w, http.StatusBadGateway, "BadGateway", "hub apiserver unavailable")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := identity.From(r.Context())
		if !ok {
			WriteStatus(w, http.StatusUnauthorized, "Unauthorized", "not authenticated")
			return
		}
		// 组只从共用的解析器取（决定 K-7）。/apis/<组>/<版本>/watch 这类以特殊动词结尾的路径解析报错，
		// 但组已解析出来：照旧按组判定、转发，由 hub apiserver 回错误，与改用 requestinfo 之前一致。
		info, _ := requestinfo.Parse(r.Method, r.URL.RequestURI())
		group, ok := requestinfo.APIGroup(info)
		if !ok || !slices.Contains(AllowedGroups, group) {
			WriteStatus(w, http.StatusForbidden, "Forbidden",
				"only platform API groups are served under /apis; use /clusters/{name}/... for Kubernetes APIs")
			return
		}
		out := r.Clone(r.Context())
		SetImpersonation(out.Header, id, assertion.PathHub)
		_, downstream := requestid.Next(r.Context())
		out.Header.Set("Audit-ID", downstream)
		rp.ServeHTTP(w, out)
	}), nil
}

// StripCredentials 删掉入站请求里一切凭据与身份类请求头：cookie、Authorization、CSRF 头与全部
// Impersonate-*（RFC 0001 §5.1）。
func StripCredentials(h http.Header) {
	h.Del("Cookie")
	h.Del("Authorization")
	h.Del("X-CSRF-Token")
	h.Del("Matr-Assertion")
	for k := range h {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "impersonate-") || strings.HasPrefix(lk, "x-remote-") {
			delete(h, k)
		}
	}
}

// SetImpersonation 按 (u2) 写 hub 侧的 impersonation 头：用户名是占位名，真实用户进附加信息与
// Impersonate-Uid；组只取已认证主体的组（硬约束 2）。
func SetImpersonation(h http.Header, id *identity.Identity, path string) {
	StripCredentials(h)
	h.Set("Impersonate-User", assertion.ProxyUser)
	if id.UID() != "" {
		h.Set("Impersonate-Uid", id.UID())
	}
	for _, g := range id.Groups() {
		h.Add("Impersonate-Group", g)
	}
	extras := map[string]string{
		assertion.ExtraChannel:    string(id.Channel()),
		assertion.ExtraCredential: string(id.Credential()),
		assertion.ExtraPath:       path,
		assertion.ExtraUser:       id.Name(),
	}
	for k, v := range extras {
		h.Set("Impersonate-Extra-"+EscapeExtraKey(k), v)
	}
}

// EscapeExtraKey 与 client-go 的 headerKeyEscape 相同：请求头名里不合法的字节与 % 做百分号编码。
// 带域名前缀的键里有 “/”，不编码就不是合法的请求头名。
func EscapeExtraKey(key string) string {
	var b strings.Builder
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c == '%' || !tokenChar(c) {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func tokenChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$&'*+-.^_`|~", c) >= 0
}

// AnonymousTransport 返回只带 TLS 设置、不带任何凭据的 RoundTripper。
func AnonymousTransport(cfg *rest.Config) (http.RoundTripper, error) {
	anon := rest.AnonymousClientConfig(cfg)
	anon.Timeout = 0
	rt, err := rest.TransportFor(anon)
	if err != nil {
		return nil, fmt.Errorf("hub transport: %w", err)
	}
	return rt, nil
}

// WriteStatus 写一个 Kubernetes Status 形式的错误。
func WriteStatus(w http.ResponseWriter, code int, reason, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message,
		Reason: metav1.StatusReason(reason), Code: int32(code),
	})
}
