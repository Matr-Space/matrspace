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
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeHost(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"auth.example.internal", "auth.example.internal"},
		{"AUTH.Example.Internal", "auth.example.internal"},
		{"auth.example.internal.", "auth.example.internal"},
		{"auth.example.internal:443", "auth.example.internal"},
		{"auth.example.internal.:443", "auth.example.internal"},
		{"auth.example.internal:30443", "auth.example.internal:30443"},
		{"10.0.0.2:30443", "10.0.0.2:30443"},
		{"[::1]:30443", "[::1]:30443"},
		{"[::1]:443", "[::1]"},
		{"[::1]", "[::1]"},
		{"[FE80::1]", "[fe80::1]"},
		{"::1", ""},
		{"", ""},
		{":443", ""},
		{"auth.example.internal:", "auth.example.internal"},
		{"a b", ""},
		{"evil.example/auth.example.internal", ""},
		{"user@auth.example.internal", ""},
		{"[auth.example.internal]", ""},
		{"[auth.example.internal]:443", ""},
	} {
		if got := NormalizeHost(tc.in); got != tc.want {
			t.Errorf("NormalizeHost(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeOrigin(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://auth.example.internal", "https://auth.example.internal"},
		{"HTTPS://Auth.Example.Internal:443/", "https://auth.example.internal"},
		{"https://auth.example.internal:30443", "https://auth.example.internal:30443"},
		{"http://auth.example.internal", ""},
		{"https://auth.example.internal/path", ""},
		{"https://auth.example.internal?x=1", ""},
		{"https://user@auth.example.internal", ""},
		{"https://", ""},
		{"null", ""},
		{"", ""},
	} {
		if got := NormalizeOrigin(tc.in); got != tc.want {
			t.Errorf("NormalizeOrigin(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

// 分流表（MCP 规格第 8 节）：认证源上只有四个路径，其余 404（路径里有转义字符的也 404）；主入口上的
// /oauth/authorize 与 /oauth/reauth 404，其余照常；Host 按规范化比较（大小写、结尾的点、默认端口）。
func TestSplit(t *testing.T) {
	auth := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("X-Handler", "auth") })
	main := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("X-Handler", "main") })
	const authHost = "auth.example.internal:30443"
	h := Split(auth, main, authHost)
	for _, tc := range []struct {
		host, target string
		want         string // auth、main 或 404
	}{
		{"auth.example.internal:30443", "/login", "auth"},
		{"auth.example.internal:30443", "/login?then=%2Foauth%2Fauthorize", "auth"},
		{"AUTH.example.internal.:30443", "/logout", "auth"},
		{"auth.example.internal:30443", "/oauth/authorize?client_id=x", "auth"},
		{"auth.example.internal:30443", "/oauth/reauth", "auth"},
		{"auth.example.internal:30443", "/console/", "404"},
		{"auth.example.internal:30443", "/", "404"},
		{"auth.example.internal:30443", "/apis/iam.matrspace.com/v1alpha1/users", "404"},
		{"auth.example.internal:30443", "/oauth/token", "404"},
		{"auth.example.internal:30443", "/oauth/userinfo", "404"},
		{"auth.example.internal:30443", "/mcp", "404"},
		{"auth.example.internal:30443", "/login/", "404"},
		{"auth.example.internal:30443", "/%6Cogin", "404"},
		{"auth.example.internal:30443", "/oauth%2Fauthorize", "404"},
		{"auth.example.internal:30443", "/.well-known/oauth-authorization-server", "404"},
		{"auth.example.internal", "/login", "main"}, // 端口不同：不是认证源
		{"hub.example.internal:30443", "/login", "main"},
		{"hub.example.internal:30443", "/oauth/authorize?client_id=x", "404"},
		{"hub.example.internal:30443", "/oauth/reauth", "404"},
		{"hub.example.internal:30443", "/oauth/token", "main"},
		{"hub.example.internal:30443", "/console/", "main"},
		{"10.0.0.2:30443", "/oauth/authorize", "404"},
	} {
		req := httptest.NewRequest(http.MethodGet, "https://"+tc.host+tc.target, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		got := rec.Header().Get("X-Handler")
		if rec.Code == http.StatusNotFound {
			got = "404"
		}
		if got != tc.want {
			t.Errorf("%s%s → %s，期望 %s", tc.host, tc.target, got, tc.want)
		}
		if NormalizeHost(tc.host) == NormalizeHost(authHost) {
			if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("Cache-Control") != "no-store" ||
				rec.Header().Get("Referrer-Policy") != "no-referrer" || rec.Header().Get("Content-Security-Policy") == "" {
				t.Errorf("%s%s：认证源的响应缺安全头：%v", tc.host, tc.target, rec.Header())
			}
		}
	}

	// 没有配置认证源时不分流，主入口上的两个路径照样 404。
	none := Split(auth, main, "")
	for target, want := range map[string]string{"/login": "main", "/oauth/authorize": "404", "/oauth/reauth": "404"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		none.ServeHTTP(rec, req)
		got := rec.Header().Get("X-Handler")
		if rec.Code == http.StatusNotFound {
			got = "404"
		}
		if got != want {
			t.Errorf("不分流时 %s → %s，期望 %s", target, got, want)
		}
	}
}
