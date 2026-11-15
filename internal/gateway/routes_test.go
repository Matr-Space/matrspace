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
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/gateway/console"
)

func TestRouterNotImplemented(t *testing.T) {
	h := NewRouter(Handlers{})
	for _, path := range []string{
		"/apis/iam.matrspace.com/v1alpha1/users",
		"/clusters/prod-1",
		"/clusters/prod-1/api/v1/namespaces/shop/pods",
		"/query/v1/clusters/prod-1/namespaces/shop/core/v1/pods",
		"/ext/demo/api/items",
		"/ext/-/observability/api/v1/query",
		"/mcp",
		"/oauth/token",
		"/.well-known/openid-configuration",
		"/login",
		"/agent/v1/info",
		"/host/v1/info",
		"/registration/v1/tokens",
		"/ops/v1/supportbundles/x",
		"/plugins/demo/sha256-abc/index.js",
		"/",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s = %d，期望 501", path, rec.Code)
			continue
		}
		var st metav1.Status
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Code != http.StatusNotImplemented || st.Kind != "Status" {
			t.Errorf("%s 的响应体不是 501 的 Status：%s（%v）", path, rec.Body.String(), err)
		}
	}
}

// 业务端口上没有健康检查：/healthz 与 /readyz 不在 RFC 0001 §4.1 的 URL 表里，落到“其余路径”。
func TestBusinessPortHasNoHealthEndpoints(t *testing.T) {
	var hit string
	h := NewRouter(Handlers{Console: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = r.URL.Path
		w.WriteHeader(http.StatusNotFound)
	})})
	for _, path := range []string{"/healthz", "/readyz"} {
		hit = ""
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusOK || hit != path {
			t.Errorf("%s 应落到控制台处理器（得到 %d，hit=%q）", path, rec.Code, hit)
		}
	}
}

// TestConsolePrefixOnlyMatchesRoot：控制台的前缀 /console/ 不与网关的任何其他路径重合，只命中 "/"
// （RFC 0001 §4.1“其余路径”）。所以控制台页面的深链接不会落进成员集群的 API 或扩展的路径。
func TestConsolePrefixOnlyMatchesRoot(t *testing.T) {
	for _, r := range Routes {
		if r.Pattern == "/" {
			continue
		}
		p := strings.TrimSuffix(r.Pattern, "/")
		if strings.HasPrefix(console.Prefix, p+"/") || strings.HasPrefix(r.Pattern, strings.TrimSuffix(console.Prefix, "/")) {
			t.Errorf("路由 %s 与控制台前缀 %s 重合", r.Pattern, console.Prefix)
		}
	}
	mux, ok := NewRouter(Handlers{}).(*http.ServeMux)
	if !ok {
		t.Fatal("NewRouter 应返回 *http.ServeMux")
	}
	for _, path := range []string{"/console/", "/console/clusters/prod-1", "/console/platform/clusters", "/console/static/js/index.js"} {
		if _, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, path, nil)); pattern != "/" {
			t.Errorf("%s 命中了 %q，应只命中 \"/\"", path, pattern)
		}
	}
}

func TestRouterDispatchesToHandlers(t *testing.T) {
	var gotName string
	clusters := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotName = r.PathValue("name")
		w.WriteHeader(http.StatusTeapot)
	})
	observability := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	h := NewRouter(Handlers{Clusters: clusters, Observability: observability})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/clusters/prod-1/api/v1/pods", nil))
	if rec.Code != http.StatusTeapot || gotName != "prod-1" {
		t.Fatalf("/clusters/{name}/... 没有交给 Clusters：%d，name=%q", rec.Code, gotName)
	}

	// /ext/-/observability/ 比 /ext/ 更具体，交给可观测访问代理。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ext/-/observability/api/v1/query", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("/ext/-/observability/ 没有交给 Observability：%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ext/demo/x", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("/ext/demo 应返回 501，得到 %d", rec.Code)
	}
}

func TestServerServesAndStops(t *testing.T) {
	opts := DefaultOptions()
	opts.InsecureServePlaintext = true
	srv, err := NewServer(opts, NewRouter(Handlers{}), logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/apis/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("/apis/ = %d %q，期望 501", resp.StatusCode, body)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve 返回错误：%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 Serve 没有返回")
	}
}

func TestOptionsValidate(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Options)
		wantErr bool
	}{
		{name: "默认值没有证书，拒绝启动", mutate: func(*Options) {}, wantErr: true},
		{name: "只给证书不给私钥", mutate: func(o *Options) { o.TLSCertFile = "cert.pem" }, wantErr: true},
		{name: "证书与私钥", mutate: func(o *Options) { o.TLSCertFile, o.TLSKeyFile = "cert.pem", "key.pem" }},
		{name: "显式明文", mutate: func(o *Options) { o.InsecureServePlaintext = true }},
		{name: "明文与证书冲突", mutate: func(o *Options) {
			o.TLSCertFile, o.TLSKeyFile, o.InsecureServePlaintext = "cert.pem", "key.pem", true
		}, wantErr: true},
		{name: "对外地址", mutate: func(o *Options) {
			o.InsecureServePlaintext, o.ExternalURL = true, "https://hub.example.internal:30443"
		}},
		{name: "对外地址不是 https", mutate: func(o *Options) {
			o.InsecureServePlaintext, o.ExternalURL = true, "http://hub.example.internal"
		}, wantErr: true},
		{name: "对外地址带路径", mutate: func(o *Options) {
			o.InsecureServePlaintext, o.ExternalURL = true, "https://hub.example.internal/x"
		}, wantErr: true},
		{name: "开发源可以是 http", mutate: func(o *Options) {
			o.InsecureServePlaintext, o.DevAllowedOrigins = true, []string{"http://localhost:3000"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := DefaultOptions()
			tc.mutate(&o)
			if err := o.Validate(); (err != nil) != tc.wantErr {
				t.Fatalf("Validate() = %v，期望出错：%v", err, tc.wantErr)
			}
		})
	}
}

func TestAllowedOrigins(t *testing.T) {
	o := DefaultOptions()
	o.ExternalURL = "https://Hub.Example.Internal:30443/"
	o.DevAllowedOrigins = []string{"https://localhost:3000"}
	got := o.AllowedOrigins()
	if len(got) != 2 || got[0] != "https://hub.example.internal:30443" || got[1] != "https://localhost:3000" {
		t.Fatalf("AllowedOrigins() = %v", got)
	}
}
