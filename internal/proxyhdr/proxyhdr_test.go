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

package proxyhdr_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/request/websocket"

	"matrspace.com/matrspace/internal/proxyhdr"
	"matrspace.com/matrspace/internal/requestinfo"
)

// hostile 是客户端可能带来的、一个都不能到达 apiserver 的请求头。
var hostile = map[string][]string{
	"Cookie":                   {"__Host-matr-session=s"},
	"Authorization":            {"Bearer t"},
	"Proxy-Authorization":      {"Basic x"},
	"Origin":                   {"https://evil.example"},
	"Referer":                  {"https://evil.example/"},
	"X-Csrf-Token":             {"c"},
	"Sec-Websocket-Extensions": {"permessage-deflate"},
	"Forwarded":                {"for=1.2.3.4"},
	"X-Forwarded-For":          {"1.2.3.4"},
	"X-Forwarded-Host":         {"evil"},
	"X-Forwarded-Proto":        {"http"},
	"Te":                       {"trailers"},
	"Trailer":                  {"X-T"},
	"Matr-Assertion":           {"forged"},
	"Matr-Reauth":              {"forged"},
	"Audit-Id":                 {"forged"},
	"Impersonate-User":         {"system:admin"},
	"Impersonate-Group":        {"system:masters"},
	"Impersonate-Extra-Scopes": {"x"},
	"X-Remote-User":            {"admin"},
	"Kubectl-Command":          {"kubectl exec"},
	"X-Custom":                 {"1"},
}

func inbound(extra map[string][]string) http.Header {
	h := http.Header{}
	for k, v := range hostile {
		h[k] = slices.Clone(v)
	}
	for k, v := range extra {
		h[http.CanonicalHeaderKey(k)] = slices.Clone(v)
	}
	return h
}

var common = map[string][]string{
	"Accept":          {"application/json", "*/*"},
	"Accept-Encoding": {"gzip"},
	"Content-Type":    {"application/json"},
	"User-Agent":      {"kubectl/v1.37.0"},
}

func merge(ms ...map[string][]string) http.Header {
	out := http.Header{}
	for _, m := range ms {
		for k, v := range m {
			out[http.CanonicalHeaderKey(k)] = slices.Clone(v)
		}
	}
	return out
}

var (
	wsHeaders = map[string][]string{
		"Sec-WebSocket-Key":      {"dGhlIHNhbXBsZSBub25jZQ=="},
		"Sec-WebSocket-Version":  {"13"},
		"Sec-WebSocket-Protocol": {"v5.channel.k8s.io", "v4.channel.k8s.io"},
	}
	spdyHeaders = map[string][]string{
		"X-Stream-Protocol-Version": {"v4.channel.k8s.io", "v3.channel.k8s.io", "channel.k8s.io"},
	}
	// bearerProtocol 是子协议里的持有者令牌“tok”（base64url 不带填充），kube-apiserver 会拿它认证。
	bearerProtocol = "base64url.bearer.authorization.k8s.io.dG9r"
)

func TestOutbound(t *testing.T) {
	cases := []struct {
		name    string
		in      http.Header
		upgrade requestinfo.Protocol
		want    http.Header
	}{
		{
			name: "普通请求只有 Common",
			in:   inbound(merge(common, wsHeaders, spdyHeaders, map[string][]string{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}})),
			want: merge(common),
		},
		{
			name:    "WebSocket",
			in:      inbound(merge(common, wsHeaders, spdyHeaders, map[string][]string{"Connection": {"keep-alive, Upgrade"}, "Upgrade": {"WebSocket"}})),
			upgrade: requestinfo.WebSocket,
			want:    merge(common, wsHeaders, map[string][]string{"Connection": {"Upgrade"}, "Upgrade": {"WebSocket"}}),
		},
		{
			name:    "SPDY",
			in:      inbound(merge(common, wsHeaders, spdyHeaders, map[string][]string{"Connection": {"Upgrade"}, "Upgrade": {"SPDY/3.1"}})),
			upgrade: requestinfo.SPDY,
			want:    merge(common, spdyHeaders, map[string][]string{"Connection": {"Upgrade"}, "Upgrade": {"SPDY/3.1"}}),
		},
		{
			name:    "入站的 Upgrade 与分类不一致时写分类的协议",
			in:      inbound(merge(map[string][]string{"Upgrade": {"h2c"}})),
			upgrade: requestinfo.SPDY,
			want:    merge(map[string][]string{"Connection": {"Upgrade"}, "Upgrade": {"SPDY/3.1"}}),
		},
		{
			name:    "不认识的协议不写升级头",
			in:      inbound(merge(common, wsHeaders, map[string][]string{"Upgrade": {"h2c"}})),
			upgrade: requestinfo.Protocol("h2c"),
			want:    merge(common),
		},
		{
			name: "空的入站头",
			in:   nil,
			want: http.Header{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.in.Clone()
			got := proxyhdr.Outbound(tc.in, tc.upgrade)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Outbound =\n%v\n期望\n%v", got, tc.want)
			}
			if !reflect.DeepEqual(tc.in, before) {
				t.Fatal("入站请求头被修改")
			}
			// 出站头的值是副本：改它不影响入站头。
			for k := range got {
				got[k][0] = "changed"
			}
			if !reflect.DeepEqual(tc.in, before) {
				t.Fatal("出站头与入站头共用了底层数组")
			}
		})
	}
}

// TestOutboundDropsBearerProtocol：Sec-WebSocket-Protocol 里携带令牌的子协议不转发，其余子协议照旧。
// 每组都用 kube-apiserver 自己的子协议认证器（k8s.io/apiserver 的 request/websocket）核对：入站头里
// 它能取到令牌，出站头里取不到。
func TestOutboundDropsBearerProtocol(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string // nil 表示出站没有这个头
		inToken bool     // apiserver 能从入站头里取到令牌（核对用例本身）
	}{
		{
			name:    "令牌与正常子协议在同一行",
			in:      []string{bearerProtocol + ", v5.channel.k8s.io"},
			want:    []string{"v5.channel.k8s.io"},
			inToken: true,
		},
		{
			name:    "只重写含令牌的那一行，其余行照抄",
			in:      []string{"v5.channel.k8s.io,v4.channel.k8s.io", " " + bearerProtocol + " ,, v4.channel.k8s.io "},
			want:    []string{"v5.channel.k8s.io,v4.channel.k8s.io", "v4.channel.k8s.io"},
			inToken: true,
		},
		{
			name:    "令牌单独一行",
			in:      []string{"v5.channel.k8s.io", bearerProtocol},
			want:    []string{"v5.channel.k8s.io"},
			inToken: true,
		},
		{
			// apiserver 要求令牌之外至少还有一个子协议，否则不认证；这里同样不转发。
			name: "只有令牌时不写这个头",
			in:   []string{bearerProtocol},
		},
		{
			// apiserver 区分大小写，不会拿它认证；这里多去掉也无害。
			name: "前缀不区分大小写",
			in:   []string{"Base64URL.Bearer.Authorization.K8s.io.dG9r, SPDY/3.1+portforward.k8s.io"},
			want: []string{"SPDY/3.1+portforward.k8s.io"},
		},
		{
			name: "没有令牌时原样转发",
			in:   []string{"v5.channel.k8s.io, v4.channel.k8s.io"},
			want: []string{"v5.channel.k8s.io, v4.channel.k8s.io"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := merge(common, map[string][]string{
				"Connection": {"Upgrade"}, "Upgrade": {"websocket"},
				"Sec-WebSocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}, "Sec-WebSocket-Version": {"13"},
				"Sec-WebSocket-Protocol": tc.in,
			})
			before := in.Clone()
			out := proxyhdr.Outbound(in, requestinfo.WebSocket)
			if got := out.Values("Sec-WebSocket-Protocol"); !slices.Equal(got, tc.want) {
				t.Fatalf("Sec-WebSocket-Protocol = %q，期望 %q", got, tc.want)
			}
			if _, ok := out["Sec-Websocket-Protocol"]; ok != (tc.want != nil) {
				t.Fatalf("出站有没有 Sec-WebSocket-Protocol = %v，期望 %v", ok, tc.want != nil)
			}
			if !reflect.DeepEqual(in, before) {
				t.Fatal("入站请求头被修改")
			}
			if tokens := apiserverTokens(t, in); slices.Equal(tokens, []string{"tok"}) != tc.inToken {
				t.Fatalf("入站头里 apiserver 取到的令牌 = %q，与用例不符", tokens)
			}
			if tokens := apiserverTokens(t, out); len(tokens) != 0 {
				t.Fatalf("出站头里 apiserver 仍取到令牌 %q", tokens)
			}
		})
	}
}

// apiserverTokens 用 kube-apiserver 的子协议认证器认证一个带 h 的请求，返回它交给令牌认证器的令牌。
func apiserverTokens(t *testing.T, h http.Header) []string {
	t.Helper()
	var tokens []string
	auth := websocket.NewProtocolAuthenticator(authenticator.TokenFunc(
		func(_ context.Context, token string) (*authenticator.Response, bool, error) {
			tokens = append(tokens, token)
			return nil, false, nil
		}))
	r := httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/a/pods/web-0/exec?command=sh&stdout=true", nil)
	r.Header = h.Clone()
	_, _, _ = auth.AuthenticateRequest(r)
	return tokens
}

func TestForwardedFor(t *testing.T) {
	out := http.Header{"X-Forwarded-For": {"stale"}}
	proxyhdr.ForwardedFor(http.Header{}, out)
	if _, ok := out["X-Forwarded-For"]; ok {
		t.Fatalf("入站没有时出站也不应有：%v", out)
	}
	in := http.Header{"X-Forwarded-For": {"10.0.0.1", "10.0.0.2"}}
	proxyhdr.ForwardedFor(in, out)
	if got := out.Values("X-Forwarded-For"); !slices.Equal(got, []string{"10.0.0.1", "10.0.0.2"}) {
		t.Fatalf("X-Forwarded-For = %v", got)
	}
	out["X-Forwarded-For"][0] = "changed"
	if in.Get("X-Forwarded-For") != "10.0.0.1" {
		t.Fatal("出站头与入站头共用了底层数组")
	}
}

// TestOutboundThroughTwoProxies 按网关与 agent 的用法串两段 ReverseProxy（RFC 0001 §5.1 的测试“出站
// 请求头的集合恰好等于白名单”在本包的形态；各条路径的同名测试见计划 P3.6）：到达假 apiserver 的头集合
// 恰好是白名单，加上网关写的 Audit-ID 与 X-Forwarded-For（agent 原样转发）。普通请求与两种升级各一组。
// WebSocket 一组的子协议里另带持有者令牌：到达 apiserver 时已去掉，apiserver 的子协议认证器取不到。
func TestOutboundThroughTwoProxies(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		target  string
		in      http.Header
		upgrade requestinfo.Protocol
		want    []string
		values  map[string][]string // 到达 apiserver 时不等于入站原值的白名单头
	}{
		{
			name: "普通请求", method: http.MethodGet, target: "/api/v1/namespaces/a/pods",
			in:   inbound(merge(common, wsHeaders, spdyHeaders)),
			want: []string{"Accept", "Accept-Encoding", "Content-Type", "User-Agent"},
		},
		{
			name: "WebSocket exec", method: http.MethodGet,
			target: "/api/v1/namespaces/a/pods/web-0/exec?command=sh&stdin=true&stdout=true&tty=true",
			in: inbound(merge(common, wsHeaders, spdyHeaders, map[string][]string{
				"Connection": {"Upgrade"}, "Upgrade": {"websocket"},
				"Sec-WebSocket-Protocol": {bearerProtocol + ", v5.channel.k8s.io", "v4.channel.k8s.io"},
			})),
			upgrade: requestinfo.WebSocket,
			want: []string{"Accept", "Accept-Encoding", "Content-Type", "User-Agent", "Connection", "Upgrade",
				"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol"},
			values: map[string][]string{"Sec-WebSocket-Protocol": {"v5.channel.k8s.io", "v4.channel.k8s.io"}},
		},
		{
			name: "SPDY exec", method: http.MethodPost,
			target:  "/api/v1/namespaces/a/pods/web-0/exec?command=sh&stdin=true&stdout=true",
			in:      inbound(merge(common, wsHeaders, spdyHeaders, map[string][]string{"Connection": {"Upgrade"}, "Upgrade": {"SPDY/3.1"}})),
			upgrade: requestinfo.SPDY,
			want: []string{"Accept", "Accept-Encoding", "Content-Type", "User-Agent", "Connection", "Upgrade",
				"X-Stream-Protocol-Version"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := make(chan http.Header, 1)
			apiserver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got <- r.Header.Clone()
				if tc.upgrade == "" {
					w.WriteHeader(http.StatusOK)
					return
				}
				conn, brw, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = conn.Close() }()
				_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + r.Header.Get("Upgrade") + "\r\n\r\n")
				_ = brw.Flush()
				_, _ = io.Copy(conn, brw) // 回显
			}))
			defer apiserver.Close()
			agent := httptest.NewServer(proxy(t, apiserver.URL, func(pr *httputil.ProxyRequest) {
				proxyhdr.ForwardedFor(pr.In.Header, pr.Out.Header)
				pr.Out.Header.Set("Audit-ID", pr.In.Header.Get("Audit-ID"))
			}))
			defer agent.Close()
			gateway := httptest.NewServer(proxy(t, agent.URL, func(pr *httputil.ProxyRequest) {
				host, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
				pr.Out.Header.Set("X-Forwarded-For", host)
				pr.Out.Header.Set("Matr-Assertion", "signed")
				pr.Out.Header.Set("Audit-ID", "rid.1")
			}))
			defer gateway.Close()

			code, conn := send(t, gateway.Listener.Addr().String(), tc.method, tc.target, tc.in)
			defer func() { _ = conn.Close() }()
			h := <-got
			// agent 不转发断言（它在出站头里不写），其余是白名单加 Audit-ID 与 X-Forwarded-For。
			want := append(slices.Clone(tc.want), "Audit-ID", "X-Forwarded-For")
			for i := range want {
				want[i] = http.CanonicalHeaderKey(want[i])
			}
			slices.Sort(want)
			var keys []string
			for k := range h {
				// 分帧头由 net/http 按请求体自己写（POST 的空体带 Content-Length: 0），不来自入站头。
				if k != "Content-Length" && k != "Transfer-Encoding" {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			if !slices.Equal(keys, want) {
				t.Fatalf("到达 apiserver 的请求头 = %v\n期望 %v", keys, want)
			}
			if h.Get("X-Forwarded-For") != "127.0.0.1" || h.Get("Audit-ID") != "rid.1" {
				t.Fatalf("X-Forwarded-For = %q，Audit-ID = %q", h.Get("X-Forwarded-For"), h.Get("Audit-ID"))
			}
			for _, k := range tc.want {
				if k == "Connection" || k == "Upgrade" {
					continue
				}
				want, ok := tc.values[k]
				if !ok {
					want = tc.in.Values(k)
				}
				if !slices.Equal(h.Values(k), want) {
					t.Fatalf("%s = %q，期望 %q", k, h.Values(k), want)
				}
			}
			if tokens := apiserverTokens(t, h); len(tokens) != 0 {
				t.Fatalf("apiserver 从请求头里取到令牌 %q", tokens)
			}
			if tc.upgrade == "" {
				if code != http.StatusOK {
					t.Fatalf("状态 = %d", code)
				}
				return
			}
			if code != http.StatusSwitchingProtocols {
				t.Fatalf("状态 = %d，期望 101", code)
			}
			// 两段代理都切换了协议：字节原样往返。
			if _, err := io.WriteString(conn, "ping"); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 4)
			if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
				t.Fatalf("回显 = %q, %v", buf, err)
			}
		})
	}
}

// proxy 是网关或 agent 的一段代理：按共用的分类取协议，用 Outbound 整体替换出站头，再写这一段自己的头。
func proxy(t *testing.T, next string, set func(*httputil.ProxyRequest)) http.Handler {
	u, err := url.Parse(next)
	if err != nil {
		t.Fatal(err)
	}
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			cls, err := requestinfo.Classify(pr.In.Method, pr.In.URL.RequestURI(), pr.In.Header)
			if err != nil {
				t.Errorf("Classify: %v", err)
			}
			pr.SetURL(u)
			pr.Out.Header = proxyhdr.Outbound(pr.In.Header, cls.Protocol)
			set(pr)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			t.Errorf("proxy: %v", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}

// send 原样写出请求（不经 http.Client，免得客户端改写请求头），返回状态码与连接。
func send(t *testing.T, addr, method, target string, h http.Header) (int, net.Conn) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	var b strings.Builder
	b.WriteString(method + " " + target + " HTTP/1.1\r\nHost: gateway\r\n")
	for k, vs := range h {
		for _, v := range vs {
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	return resp.StatusCode, &bufferedConn{Conn: conn, r: br}
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
