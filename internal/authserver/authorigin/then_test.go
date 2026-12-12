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
	"net/url"
	"strings"
	"testing"
)

func TestSafeAuthThen(t *testing.T) {
	ok := []string{
		"/oauth/authorize",
		"/oauth/authorize?",
		"/oauth/authorize?response_type=code&client_id=claude-code&redirect_uri=http%3A%2F%2F127.0.0.1%3A33418%2Fcallback&state=abc",
		"/oauth/authorize?resource=https%3A%2F%2Fhub.example.internal%3A30443%2Fmcp&scope=mcp%3Aread",
		"/oauth/authorize?x=%2F%2Fevil.example",
	}
	for _, in := range ok {
		if got := SafeAuthThen(in); got != in {
			t.Errorf("SafeAuthThen(%q) = %q，应原样接受", in, got)
		}
	}
	bad := []string{
		"",
		"/",
		"/console/",
		"/login",
		"/oauth/authorizeX",
		"/oauth/authorize/",
		"/oauth/authorize/../token",
		"/oauth/authorize#frag",
		"/oauth/authorize?redirect_uri=http://evil.example/",
		"//evil.example/oauth/authorize",
		"https://evil.example/oauth/authorize",
		"/oauth/authorize?\\evil",
		"/oauth/authorize?a=b c",
		"/oauth/authorize?a=b\tc",
		"/oauth/authorize?a=b\r\nLocation: https://evil.example",
		"/oauth/authorize?a=\x00",
		"/oauth/authorize?a=\x7f",
		"/oauth/authorize?a=é",
		"/oauth/%61uthorize",
		"/oauth/authorize%3Fa=b",
		" /oauth/authorize",
		"/oauth/authorize?" + strings.Repeat("a", maxThenLen),
	}
	for _, in := range bad {
		if got := SafeAuthThen(in); got != "" {
			t.Errorf("SafeAuthThen(%q) = %q，应拒绝", in, got)
		}
	}
}

// 授权请求的查询串经 url.Values.Encode 重新编码后总能通过 SafeAuthThen：客户端没有转义回调地址里的 //
// 时（查询串里的 / 与 : 本来就合法），登录后也不会丢掉授权请求。
func TestAuthorizeThenReencodes(t *testing.T) {
	raw := "response_type=code&client_id=codex-cli&redirect_uri=http://127.0.0.1:41234/callback&state=s&code_challenge=c&code_challenge_method=S256&resource=https://hub.example.internal:30443/mcp"
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	then := authorizeThen(q)
	if then == "" {
		t.Fatal("合法的授权请求应生成 then")
	}
	u, err := url.Parse(then)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query(); got.Get("redirect_uri") != "http://127.0.0.1:41234/callback" || got.Get("resource") != q.Get("resource") || len(got) != len(q) {
		t.Fatalf("重新编码后参数变了：%v", got)
	}
	if authorizeThen(url.Values{}) != AuthorizePath {
		t.Fatal("没有参数时 then 是授权端点本身")
	}
	if authorizeThen(url.Values{"x": {strings.Repeat("a", maxThenLen)}}) != "" {
		t.Fatal("太长的授权请求不生成 then")
	}
}

// FuzzSafeAuthThen：不崩溃；接受的结果与输入相同，只能是认证源上的授权端点——相对地址，按任意认证源解析后
// 主机不变、路径恰好是 /oauth/authorize，没有片段。
func FuzzSafeAuthThen(f *testing.F) {
	for _, s := range []string{
		"/oauth/authorize?client_id=x&redirect_uri=http%3A%2F%2F127.0.0.1%2Fcallback",
		"/oauth/authorize", "//evil", "/oauth/authorize?a=//b", "/oauth/authorize\\..", "/oauth/authorize?%zz",
		"/oauth/authorize?@evil.example", "/oauth/authorize?a=%0d%0a", "http:/oauth/authorize",
	} {
		f.Add(s)
	}
	base, _ := url.Parse("https://auth.example.internal:30443/login")
	f.Fuzz(func(t *testing.T, in string) {
		got := SafeAuthThen(in)
		if got == "" {
			return
		}
		if got != in {
			t.Fatalf("SafeAuthThen(%q) = %q：接受时必须原样返回", in, got)
		}
		u, err := url.Parse(got)
		if err != nil {
			t.Fatalf("接受了解析不了的 %q：%v", got, err)
		}
		r := base.ResolveReference(u)
		if r.Scheme != "https" || r.Host != base.Host || r.Path != AuthorizePath || r.Fragment != "" || r.User != nil {
			t.Fatalf("SafeAuthThen 接受的 %q 解析到了 %s", got, r)
		}
		if strings.Contains(got, "//") || strings.ContainsAny(got, "\\\r\n\t #") {
			t.Fatalf("SafeAuthThen 接受了 %q", got)
		}
	})
}
