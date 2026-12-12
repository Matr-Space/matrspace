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

package authorigin

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// 认证源上的路径（MCP 规格第 8 节）。
const (
	// LoginPath 是登录页。
	LoginPath = "/login"
	// LogoutPath 是登出。
	LogoutPath = "/logout"
	// AuthorizePath 是 OAuth 授权端点（同意页），只在认证源上。
	AuthorizePath = "/oauth/authorize"
	// ReauthPath 是重新认证（RFC 0001 §6.10），只在认证源上。
	ReauthPath = "/oauth/reauth"
)

// authOriginOnly 是只在认证源上提供的路径：主入口上返回 404。
var authOriginOnly = map[string]bool{AuthorizePath: true, ReauthPath: true}

// authOriginPaths 是认证源上的全部路径：别的一律 404。
var authOriginPaths = map[string]bool{LoginPath: true, LogoutPath: true, AuthorizePath: true, ReauthPath: true}

// Split 按请求的 Host 分流（MCP 规格第 8 节）：规范化之后等于 authHost 的请求交给 authHandler，其余交给
// mainHandler。认证源上只放 authOriginPaths 里的路径（路径里有转义字符也不放），其余 404；主入口上的
// /oauth/authorize 与 /oauth/reauth 返回 404。认证源的全部响应（含 404）先写 SecurityHeaders，处理器可以
// 改写其中的项。authHost 是 --auth-url 的主机部分（host[:port]）；为空时一律交给 mainHandler（不分流，
// 主入口上的那两个路径照样 404）。
//
// 它挂在 RejectIdentityHeaders 之后、路由之前（cmd/matr-apiserver 的 wire_oauth.go 用 wiring.wrap）。
func Split(authHandler, mainHandler http.Handler, authHost string) http.Handler {
	want := NormalizeHost(authHost)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want != "" && NormalizeHost(r.Host) == want {
			SecurityHeaders(w)
			if r.URL.RawPath != "" || !authOriginPaths[r.URL.Path] {
				notFound(w)
				return
			}
			authHandler.ServeHTTP(w, r)
			return
		}
		if authOriginOnly[r.URL.Path] {
			notFound(w)
			return
		}
		mainHandler.ServeHTTP(w, r)
	})
}

// NormalizeHost 把 Host（或 URL 的主机部分）规范化：小写，去掉主机名结尾的点，去掉 https 的默认端口 443，
// IPv6 字面量保留方括号。解析不了的返回空串（不等于任何配置的主机）。
func NormalizeHost(hostport string) string {
	h := strings.ToLower(hostport)
	if h == "" || strings.ContainsAny(h, " \t\r\n/\\@?#") {
		return ""
	}
	host, port := h, ""
	bracketed := strings.HasPrefix(h, "[")
	if hh, p, err := net.SplitHostPort(h); err == nil {
		host, port = hh, p
	} else if bracketed && strings.HasSuffix(h, "]") {
		host = h[1 : len(h)-1]
	} else if strings.Contains(h, ":") {
		// 不带方括号的 IPv6，或者端口写坏了：不认。
		return ""
	}
	host = strings.TrimSuffix(host, ".")
	// 方括号只用于 IPv6 字面量：带方括号的主机名、不带方括号的 IPv6 都不认。
	if host == "" || strings.ContainsAny(host, "[]") || bracketed != strings.Contains(host, ":") {
		return ""
	}
	if bracketed {
		host = "[" + host + "]"
	}
	if port == "" || port == "443" {
		return host
	}
	return host + ":" + port
}

// NormalizeOrigin 把源（scheme://host[:port]）规范化：scheme 小写，主机按 NormalizeHost。只接受 https；
// 带路径、查询、用户信息的，或解析不了的，返回空串。
func NormalizeOrigin(origin string) string {
	u, err := url.Parse(origin)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := NormalizeHost(u.Host)
	if host == "" {
		return ""
	}
	return "https://" + host
}

// SecurityHeaders 写认证源的安全响应头（与主入口登录页的 authserver.securityHeaders 同一组取值）：
// 只许本源的样式与表单提交、不许被嵌入（frame-ancestors 'none'、X-Frame-Options: DENY）、不缓存、不带
// Referer（授权请求的查询串里有 state 与 code_challenge）。页面里没有脚本。
//
// 同意页（v0.3.0 计划 P2.9）提交后 302 到客户端的回环回调地址；浏览器按 form-action 检查表单提交之后的
// 重定向，那一页要把 form-action 放宽到该客户端登记的回调地址，其余各项照这里。
func SecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "404 page not found\n")
}
