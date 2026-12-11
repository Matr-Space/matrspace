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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// handlerHeader 是测试处理器写回的响应头：值是它所在的 Handlers 字段名。
const handlerHeader = "X-Test-Handler"

// allHandlers 把 Handlers 的每个字段都填上一个只回自己字段名的处理器。
func allHandlers(t *testing.T) Handlers {
	t.Helper()
	var h Handlers
	v := reflect.ValueOf(&h).Elem()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		v.Field(i).Set(reflect.ValueOf(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(handlerHeader, name)
			w.WriteHeader(http.StatusNoContent)
		})))
	}
	return h
}

func serve(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// TestRoutesResolveToHandlers 锁住挂载表：前一组是 v0.3.0-alpha.1 已有的路径，拆成挂载表之后必须
// 落到同一个处理器；后一组是为后续子系统预先挂好的路径。
func TestRoutesResolveToHandlers(t *testing.T) {
	router := NewRouter(allHandlers(t))
	cases := []struct{ path, want string }{
		// v0.3.0-alpha.1 已有的路径。
		{"/apis/iam.matrspace.com/v1alpha1/users", "APIs"},
		{"/clusters/prod-1", "Clusters"},
		{"/clusters/prod-1/api/v1/namespaces/shop/pods", "Clusters"},
		{"/query/v1/clusters/prod-1/namespaces/shop/core/v1/pods", "Query"},
		{"/ext/demo/api/items", "Extensions"},
		{"/ext/-/observability/api/v1/query", "Observability"},
		{"/mcp", "MCP"},
		{"/login", "AuthServer"},
		{"/logout", "AuthServer"},
		{"/oauth/userinfo", "AuthServer"},
		{"/oauth/direct/jwks", "AuthServer"},
		{"/oauth/ext/renew", "AuthServer"},
		{"/.well-known/security.txt", "AuthServer"},
		{"/agent/v1/info", "Machine"},
		{"/host/v1/info", "Machine"},
		{"/registration/v1/tokens", "Registration"},
		{"/ops/v1/supportbundles/x", "Ops"},
		{"/plugins/demo/sha256-abc/index.js", "Plugins"},
		{"/", "Console"},
		{"/console/", "Console"},
		{"/console/clusters/prod-1", "Console"},
		{"/api", "Console"},
		{"/api/v1/namespaces", "Console"},
		{"/healthz", "Console"},
		{"/readyz", "Console"},
		{"/mcp/x", "Console"},

		// 预先挂好的路径（v0.3.0 计划 §3.5 的端点表）。
		{"/query/v1/filters", "FilterViews"},
		{"/query/v1/filters/namespaces", "FilterViews"},
		{"/.well-known/oauth-protected-resource", "ProtectedResource"},
		{"/.well-known/oauth-protected-resource/mcp", "ProtectedResource"},
		{"/oauth/authorize", "OAuth"},
		{"/oauth/token", "OAuth"},
		{"/oauth/revoke", "OAuth"},
		{"/oauth/jwks", "OAuth"},
		{"/.well-known/oauth-authorization-server", "OAuth"},
		{"/.well-known/openid-configuration", "OAuth"},
		{"/oauth/reauth", "Reauth"},
		{"/oauth/tokens/personal", "PersonalTokens"},
		{"/oauth/tokens/personal/pat-1", "PersonalTokens"},
		{"/.well-known/matrspace/ingress-ca.crt", "IngressCA"},
	}
	for _, tc := range cases {
		rec := serve(router, http.MethodGet, tc.path)
		if got := rec.Header().Get(handlerHeader); got != tc.want {
			t.Errorf("%s 落到了 %q（%d），期望 %s", tc.path, got, rec.Code, tc.want)
		}
	}

	// 带结尾斜杠的前缀不挂裸路径时，ServeMux 照旧重定向到带斜杠的路径（状态码随 Go 版本）。
	if rec := serve(router, http.MethodGet, "/apis"); rec.Code/100 != 3 || rec.Header().Get("Location") != "/apis/" {
		t.Errorf("/apis = %d Location=%q，期望重定向到 /apis/", rec.Code, rec.Header().Get("Location"))
	}
}

// TestStubMountsAnswerNotImplemented：子系统还没接上时，它的路径回 501 与 Kubernetes Status，且不会
// 漏到 AuthServer 或控制台。
func TestStubMountsAnswerNotImplemented(t *testing.T) {
	h := allHandlers(t)
	h.Machine, h.Registration, h.MCP, h.Query, h.FilterViews = nil, nil, nil, nil, nil
	h.ProtectedResource, h.OAuth, h.Reauth, h.PersonalTokens, h.IngressCA = nil, nil, nil, nil, nil
	router := NewRouter(h)

	cases := []struct{ method, path, mount string }{
		{http.MethodGet, "/agent/v1/bootstrap", "/agent/v1/"},
		{http.MethodPost, "/agent/v1/enroll", "/agent/v1/"},
		{http.MethodGet, "/host/v1/info", "/host/v1/"},
		{http.MethodPost, "/registration/v1/clusters/prod-1/join-tokens", "/registration/v1/"},
		{http.MethodPost, "/mcp", "/mcp"},
		{http.MethodGet, "/query/v1/clusters/prod-1/apps/v1/deployments", "/query/"},
		{http.MethodGet, "/query/v1/filters", "/query/v1/filters/"},
		{http.MethodGet, "/query/v1/filters/workspaces", "/query/v1/filters/"},
		{http.MethodGet, "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/"},
		{http.MethodGet, "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource/"},
		{http.MethodGet, "/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server"},
		{http.MethodGet, "/.well-known/openid-configuration", "/.well-known/openid-configuration"},
		{http.MethodGet, "/.well-known/matrspace/ingress-ca.crt", "/.well-known/matrspace/ingress-ca.crt"},
		{http.MethodGet, "/oauth/authorize", "/oauth/authorize"},
		{http.MethodPost, "/oauth/token", "/oauth/token"},
		{http.MethodPost, "/oauth/revoke", "/oauth/revoke"},
		{http.MethodGet, "/oauth/jwks", "/oauth/jwks"},
		{http.MethodPost, "/oauth/reauth", "/oauth/reauth"},
		{http.MethodPost, "/oauth/tokens/personal", "/oauth/tokens/personal/"},
		{http.MethodDelete, "/oauth/tokens/personal/pat-1", "/oauth/tokens/personal/"},
	}
	for _, tc := range cases {
		rec := serve(router, tc.method, tc.path)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s = %d（处理器 %q），期望 501", tc.method, tc.path, rec.Code, rec.Header().Get(handlerHeader))
			continue
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s %s 的 Content-Type = %q", tc.method, tc.path, ct)
		}
		// 拆分之前这些路径多数由 AuthServer 回 501，带 no-store；拆分后不能丢。
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s %s 的 Cache-Control = %q，期望 no-store", tc.method, tc.path, cc)
		}
		var st metav1.Status
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Kind != "Status" || st.APIVersion != "v1" ||
			st.Status != metav1.StatusFailure || st.Reason != "NotImplemented" || st.Code != http.StatusNotImplemented {
			t.Errorf("%s %s 的响应体不是 501 的 Status：%s（%v）", tc.method, tc.path, rec.Body.String(), err)
			continue
		}
		if !strings.Contains(st.Message, " "+tc.mount+" (") {
			t.Errorf("%s %s 的消息 %q 应指明挂载点 %s", tc.method, tc.path, st.Message, tc.mount)
		}
	}
}

// 每个 Handlers 字段至少挂在一个路径上；每个挂载点都写了设计依据，且模式互不重复。
func TestEveryHandlerIsMounted(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Routes {
		if r.Ref == "" {
			t.Errorf("%s 没有设计依据", r.Pattern)
		}
		if seen[r.Pattern] {
			t.Errorf("%s 挂了两次", r.Pattern)
		}
		seen[r.Pattern] = true
	}

	all := allHandlers(t)
	typ := reflect.TypeFor[Handlers]()
	for i := range typ.NumField() {
		var h Handlers
		reflect.ValueOf(&h).Elem().Field(i).Set(reflect.ValueOf(all).Field(i))
		mounted := false
		for _, r := range Routes {
			mounted = mounted || r.handler(h) != nil
		}
		if !mounted {
			t.Errorf("Handlers.%s 没有挂在任何路径上", typ.Field(i).Name)
		}
	}
}
