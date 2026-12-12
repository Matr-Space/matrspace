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

package gateway

import (
	"slices"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/authserver/authorigin"
)

// --auth-url 的校验（决定 H-2、K-44；MCP 规格第 8 节）：可选；给了就必须是 https 的源、必须同时给
// --external-url，主机名必须不同（只差端口、只差大小写或结尾的点都算同一个主机）。
func TestAuthURLValidation(t *testing.T) {
	const ext = "https://hub.example.internal:30443"
	for _, tc := range []struct {
		name, external, auth string
		wantErr              string
	}{
		{name: "不给", external: ext},
		{name: "不给也不给入口"},
		{name: "域名", external: ext, auth: "https://auth.example.internal:30443"},
		{name: "入口是 IP、认证源是名字", external: "https://10.0.0.2:30443", auth: "https://auth.matr.test:30443"},
		{name: "两个 IP", external: "https://10.0.0.2:30443", auth: "https://10.0.0.3:30443"},
		{name: "只差端口", external: ext, auth: "https://hub.example.internal:31443", wantErr: "different host name"},
		{name: "只差大小写与结尾的点", external: ext, auth: "https://HUB.example.internal.:30443", wantErr: "different host name"},
		{name: "不是 https", external: ext, auth: "http://auth.example.internal", wantErr: "--auth-url"},
		{name: "带路径", external: ext, auth: "https://auth.example.internal/login", wantErr: "--auth-url"},
		{name: "没有入口", auth: "https://auth.example.internal", wantErr: "requires --external-url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := DefaultOptions()
			o.InsecureServePlaintext = true
			o.ExternalURL, o.AuthURL = tc.external, tc.auth
			err := o.Validate()
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate() = %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Validate() = %v，期望含 %q", err, tc.wantErr)
			}
		})
	}
}

// AuthOrigin、AuthHost 给分流用：AuthHost 经 authorigin.NormalizeHost 之后等于浏览器发来的 Host；认证源
// 不在主入口允许的 Origin 名单里。
func TestAuthOriginAndHost(t *testing.T) {
	o := DefaultOptions()
	o.ExternalURL = "https://hub.example.internal:30443"
	if o.AuthOrigin() != "" || o.AuthHost() != "" {
		t.Fatal("没有配置时应为空")
	}
	for _, tc := range []struct{ auth, origin, host, browserHost string }{
		{"https://Auth.Example.Internal:30443", "https://auth.example.internal:30443", "auth.example.internal:30443", "auth.example.internal:30443"},
		{"https://auth.example.internal:443/", "https://auth.example.internal:443", "auth.example.internal:443", "auth.example.internal"},
		{"https://auth.example.internal", "https://auth.example.internal", "auth.example.internal", "auth.example.internal:443"},
	} {
		o.AuthURL = tc.auth
		if got := o.AuthOrigin(); got != tc.origin {
			t.Errorf("AuthOrigin(%q) = %q，期望 %q", tc.auth, got, tc.origin)
		}
		if got := o.AuthHost(); got != tc.host {
			t.Errorf("AuthHost(%q) = %q，期望 %q", tc.auth, got, tc.host)
		}
		if authorigin.NormalizeHost(o.AuthHost()) != authorigin.NormalizeHost(tc.browserHost) {
			t.Errorf("AuthHost(%q) 与浏览器的 Host %q 规范化之后不等", tc.auth, tc.browserHost)
		}
		if slices.Contains(o.AllowedOrigins(), o.AuthOrigin()) {
			t.Errorf("认证源 %q 不应在主入口允许的 Origin 里", o.AuthOrigin())
		}
	}
	o.AuthURL = "http://bad"
	if o.AuthOrigin() != "" || o.AuthHost() != "" {
		t.Fatal("不合法的地址应为空")
	}
}
