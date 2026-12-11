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

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/tokens"
)

func namespaces(ns ...string) *cache.ByObject {
	b := &cache.ByObject{Namespaces: map[string]cache.Config{}}
	for _, n := range ns {
		b.Namespaces[n] = cache.Config{}
	}
	return b
}

func TestMergeCacheSpecs(t *testing.T) {
	secretIn := func(ns ...string) cacheSpec { return cacheSpec{obj: &corev1.Secret{}, by: namespaces(ns...)} }
	secretWith := func(ns string, c cache.Config) cacheSpec {
		return cacheSpec{obj: &corev1.Secret{}, by: &cache.ByObject{Namespaces: map[string]cache.Config{ns: c}}}
	}
	cases := []struct {
		name    string
		specs   [][]cacheSpec // 每个元素是一块接线
		wantNS  []string      // Secret 的命名空间；nil 表示不限
		wantErr string
	}{
		{name: "一块不限命名空间", specs: [][]cacheSpec{{{obj: &corev1.Secret{}}}}},
		{name: "两块都不限，合成一项", specs: [][]cacheSpec{{{obj: &corev1.Secret{}}}, {{obj: &corev1.Secret{}}}}},
		{name: "两块各限一个命名空间，取并集", specs: [][]cacheSpec{{secretIn("matr-identity")}, {secretIn("matr-pki")}},
			wantNS: []string{"matr-identity", "matr-pki"}},
		{name: "同一命名空间两块都要、设置相同，算一项", specs: [][]cacheSpec{{secretIn("matr-identity")}, {secretIn("matr-identity", "matr-pki")}},
			wantNS: []string{"matr-identity", "matr-pki"}},
		{name: "同一命名空间两块都要、选择器相同，算一项", specs: [][]cacheSpec{
			{secretWith("matr-identity", cache.Config{LabelSelector: labels.SelectorFromSet(labels.Set{"app": "x"}), FieldSelector: fields.OneTermEqualSelector("metadata.name", "a")})},
			{secretWith("matr-identity", cache.Config{LabelSelector: labels.SelectorFromSet(labels.Set{"app": "x"}), FieldSelector: fields.OneTermEqualSelector("metadata.name", "a")})},
		}, wantNS: []string{"matr-identity"}},
		{name: "同一命名空间的标签选择器不同", specs: [][]cacheSpec{
			{secretWith("matr-identity", cache.Config{LabelSelector: labels.SelectorFromSet(labels.Set{"app": "x"})})},
			{secretWith("matr-identity", cache.Config{LabelSelector: labels.SelectorFromSet(labels.Set{"app": "y"})})},
		}, wantErr: `namespace "matr-identity" is configured twice with different settings`},
		{name: "同一命名空间的字段选择器不同", specs: [][]cacheSpec{
			{secretWith("matr-identity", cache.Config{FieldSelector: fields.OneTermEqualSelector("metadata.name", "a")})},
			{secretWith("matr-identity", cache.Config{FieldSelector: fields.OneTermEqualSelector("metadata.name", "b")})},
		}, wantErr: `namespace "matr-identity" is configured twice with different settings`},
		{name: "同一命名空间一块带选择器、一块不带", specs: [][]cacheSpec{
			{secretIn("matr-identity")},
			{secretWith("matr-identity", cache.Config{FieldSelector: fields.OneTermEqualSelector("metadata.name", "a")})},
		}, wantErr: `namespace "matr-identity" is configured twice with different settings`},
		{name: "一块限、一块不限", specs: [][]cacheSpec{{secretIn("matr-identity")}, {{obj: &corev1.Secret{}}}},
			wantErr: "both cluster-wide and per namespace"},
		{name: "一块不限、一块限", specs: [][]cacheSpec{{{obj: &corev1.Secret{}}}, {secretIn("matr-identity")}},
			wantErr: "both cluster-wide and per namespace"},
		{name: "带标签选择器的不合并", specs: [][]cacheSpec{
			{secretIn("matr-identity")},
			{{obj: &corev1.Secret{}, by: &cache.ByObject{Namespaces: namespaces("matr-pki").Namespaces, Label: labels.Everything()}}},
		}, wantErr: "only namespace lists can be merged"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ws []wiring
			for i, s := range tc.specs {
				ws = append(ws, wiring{name: fmt.Sprintf("w%d", i), cache: s})
			}
			byObject, objs, err := mergeCacheSpecs(ws)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v，期望含 %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(objs) != 1 {
				t.Fatalf("同一类对象应只预热一次，得到 %d 个", len(objs))
			}
			b, restricted := byObject[objs[0]]
			if tc.wantNS == nil {
				if restricted {
					t.Fatalf("不应限命名空间，得到 %v", b.Namespaces)
				}
				return
			}
			var got []string
			for ns := range b.Namespaces {
				got = append(got, ns)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.wantNS) {
				t.Fatalf("命名空间 = %v，期望 %v", got, tc.wantNS)
			}
		})
	}

	// 合并不改调用方给的 map。
	first := namespaces("matr-identity")
	if _, _, err := mergeCacheSpecs([]wiring{
		{cache: []cacheSpec{{obj: &corev1.Secret{}, by: first}}},
		{cache: []cacheSpec{secretIn("matr-pki")}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(first.Namespaces) != 1 {
		t.Fatalf("调用方的命名空间表被改了：%v", first.Namespaces)
	}
}

var testSingleCluster = singleClusterOptions{
	hubClusterName: "host", platformNamespace: "matr-platform", agentNamespace: "matr-system",
	hubImpersonator: "matr-hub-impersonator-console", memberImpersonator: "matr-impersonator-console",
}

func testGatewayOptions() gateway.Options {
	gw := gateway.DefaultOptions()
	gw.InsecureServePlaintext = true
	gw.ExternalURL = "https://hub.example.internal:30443"
	return gw
}

// newTestHub 不连任何集群：挂载处理器只用到地址、密钥与令牌来源，用不到缓存；下面打的请求都在读缓存
// 之前就有了结果（没有会话、身份类请求头、501、控制台）。
func newTestHub() *hubDeps {
	h := &hubDeps{
		opts: testSingleCluster, gw: testGatewayOptions(), log: logr.Discard(),
		cfg:     &rest.Config{Host: "https://127.0.0.1:1"},
		tokens:  &tokens.Source{},
		keyring: testKeyring(),
	}
	h.wirings = h.wiringList()
	return h
}

func testKeyring() *authserver.Keyring {
	signing := func(use string) *authserver.StaticSigningRing {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		kid, err := jws.KeyID(use, key.Public())
		if err != nil {
			panic(err)
		}
		return &authserver.StaticSigningRing{KeyID: kid, Signer: key, Generated: time.Unix(1_800_000_000, 0)}
	}
	symmetric := func(kid string, b byte) *authserver.StaticSymmetricRing {
		return &authserver.StaticSymmetricRing{KeyID: kid, Key: bytes.Repeat([]byte{b}, 32)}
	}
	return &authserver.Keyring{
		Session:   symmetric("session-test", 1),
		Assertion: signing("assertion"),
		OIDC:      signing("oidc"),
		AuthState: symmetric("authstate-test", 3),
		AuthCode:  symmetric("authcode-test", 4),
	}
}

// 拆成 wire_*.go 之后，网关缓存的对象与 v0.3.0-alpha.1 相同：User、GlobalRoleBinding、Cluster 与只在
// matr-identity 里的 Secret。
func TestHubCachesTheSameObjects(t *testing.T) {
	h := newTestHub()
	byObject, cached, err := mergeCacheSpecs(h.wirings)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, obj := range cached {
		got = append(got, reflect.TypeOf(obj).String())
	}
	slices.Sort(got)
	want := []string{"*v1.Secret", "*v1alpha1.Cluster", "*v1alpha1.GlobalRoleBinding", "*v1alpha1.User"}
	if !slices.Equal(got, want) {
		t.Fatalf("缓存的对象 = %v，期望 %v", got, want)
	}
	if len(byObject) != 1 {
		t.Fatalf("只有 Secret 应限命名空间，得到 %d 项", len(byObject))
	}
	for obj, b := range byObject {
		if _, ok := obj.(*corev1.Secret); !ok || len(b.Namespaces) != 1 {
			t.Fatalf("%T 的范围 = %v", obj, b.Namespaces)
		}
		if _, ok := b.Namespaces[iamv1alpha1.IdentityNamespace]; !ok {
			t.Fatalf("Secret 应只缓存 %s，得到 %v", iamv1alpha1.IdentityNamespace, b.Namespaces)
		}
	}
	if n := len(h.runners()); n != 1 {
		t.Fatalf("后台任务应只有进程内 agent，得到 %d 个", n)
	}
}

// 拆成 wire_*.go 之后，网关接上的处理器与 v0.3.0-alpha.1 相同：/apis、/clusters、授权服务器与控制台，
// 其余为空（路由回 501）。经完整的过滤器链与路由各打一枪，确认它们仍是原来那几个处理器。
func TestHubWiresTheSameHandlers(t *testing.T) {
	h := newTestHub()
	console := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	hs, err := h.handlers(console)
	if err != nil {
		t.Fatal(err)
	}
	wired := map[string]bool{"APIs": true, "Clusters": true, "AuthServer": true, "Console": true}
	v := reflect.ValueOf(hs)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if set := !v.Field(i).IsNil(); set != wired[name] {
			t.Errorf("Handlers.%s 接上了：%v，期望 %v", name, set, wired[name])
		}
	}

	srv := h.chain(gateway.NewRouter(hs))
	cases := []struct {
		path   string
		header http.Header
		want   int
	}{
		{path: "/login", want: http.StatusOK},                    // 登录页
		{path: "/oauth/userinfo", want: http.StatusUnauthorized}, // 没有会话
		{path: "/apis/iam.matrspace.com/v1alpha1/users", want: http.StatusUnauthorized},
		{path: "/clusters/host/api/v1/namespaces", want: http.StatusUnauthorized},
		{path: "/oauth/token", want: http.StatusNotImplemented},
		{path: "/oauth/jwks", want: http.StatusNotImplemented},
		{path: "/oauth/reauth", want: http.StatusNotImplemented},
		{path: "/oauth/tokens/personal", want: http.StatusNotImplemented},
		{path: "/oauth/direct/jwks", want: http.StatusNotImplemented}, // 仍由授权服务器自己回 501
		{path: "/.well-known/openid-configuration", want: http.StatusNotImplemented},
		{path: "/.well-known/oauth-protected-resource/mcp", want: http.StatusNotImplemented},
		{path: "/.well-known/matrspace/ingress-ca.crt", want: http.StatusNotImplemented},
		{path: "/agent/v1/bootstrap", want: http.StatusNotImplemented},
		{path: "/registration/v1/clusters/host/join-tokens", want: http.StatusNotImplemented},
		{path: "/query/v1/clusters/host/apps/v1/deployments", want: http.StatusNotImplemented},
		{path: "/mcp", want: http.StatusNotImplemented},
		{path: "/console/", want: http.StatusTeapot},
		{path: "/api/v1/namespaces", want: http.StatusTeapot}, // hub 的核心资源不经网关暴露，落到控制台
		{path: "/healthz", want: http.StatusTeapot},           // 探针走单独的健康检查端口
		{path: "/apis/iam.matrspace.com/v1alpha1/users", header: http.Header{"Impersonate-User": {"x"}}, want: http.StatusBadRequest},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		for k, v := range tc.header {
			req.Header[k] = v
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("GET %s（%v）= %d，期望 %d：%s", tc.path, tc.header, rec.Code, tc.want, rec.Body.String())
		}
		if rec.Header().Get("X-Request-Id") == "" {
			t.Errorf("GET %s 没有经过请求 ID 过滤器", tc.path)
		}
		// 拆分之前 /oauth/ 与 /.well-known/ 下的路径都由 AuthServer 回答，带 no-store；改挂到各自的
		// 字段、由路由回 501 之后也不能丢。
		if strings.HasPrefix(tc.path, "/oauth/") || strings.HasPrefix(tc.path, "/.well-known/") {
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("GET %s 的 Cache-Control = %q，期望 no-store", tc.path, cc)
			}
		}
	}
}

// authserver.Endpoints 与网关的挂载表要对得上：授权服务器的每个端点都落到 AuthServer 或单独挂给授权
// 服务器的字段（OAuth、Reauth、ProtectedResource），不会漏到控制台或别的子系统。哪些落到 AuthServer、
// 哪些单独挂载，写在 authserver.Endpoints 的注释里；挂到单独字段的路径，Server.Handler 收不到。
func TestAuthServerEndpointsAreMounted(t *testing.T) {
	const tag = "X-Test-Handler"
	var hs gateway.Handlers
	v := reflect.ValueOf(&hs).Elem()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		v.Field(i).Set(reflect.ValueOf(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(tag, name)
		})))
	}
	router := gateway.NewRouter(hs)
	authFields := []string{"AuthServer", "OAuth", "Reauth", "ProtectedResource"}
	for _, path := range authserver.Endpoints {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get(tag); !slices.Contains(authFields, got) {
			t.Errorf("授权服务器的端点 %s 落到了 %q（%d），期望 %v 之一", path, got, rec.Code, authFields)
		}
	}
}

// 各块的 wrap 按 wiringList 的顺序由外到内包在路由外面，都在身份类请求头检查之内；mount 出错时带上
// 那块接线的名字。
func TestWiringWrapOrderAndErrors(t *testing.T) {
	var trace []string
	wrap := func(name string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				trace = append(trace, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	h := &hubDeps{log: logr.Discard(), wirings: []wiring{{name: "a", wrap: wrap("a")}, {name: "b"}, {name: "c", wrap: wrap("c")}}}
	router := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { trace = append(trace, "router") })
	srv := h.chain(router)

	srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	if want := []string{"a", "c", "router"}; !slices.Equal(trace, want) {
		t.Fatalf("顺序 = %v，期望 %v", trace, want)
	}
	trace = nil
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Impersonate-User", "x")
	srv.ServeHTTP(httptest.NewRecorder(), req)
	if len(trace) != 0 {
		t.Fatalf("带 Impersonate-* 的请求不应进到各块的 wrap：%v", trace)
	}

	boom := errors.New("boom")
	h.wirings = []wiring{{name: "ok", mount: func(*gateway.Handlers) error { return nil }}, {name: "bad", mount: func(*gateway.Handlers) error { return boom }}}
	if _, err := h.handlers(nil); !errors.Is(err, boom) || !strings.Contains(err.Error(), "wire bad") {
		t.Fatalf("handlers() = %v，期望带接线名的 boom", err)
	}
}
