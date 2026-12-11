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

package requestinfo_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/filters"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/klog/v2"

	"matrspace.com/matrspace/internal/requestinfo"
)

// RequestInfoFactory 对解析不了的查询参数打 klog 错误日志；测试与模糊测试里不要它刷屏。
func TestMain(m *testing.M) {
	klog.SetLogger(logr.Discard())
	os.Exit(m.Run())
}

// apiserverResolver 是 kube-apiserver 的解析器：k8s.io/apiserver/pkg/server.NewRequestInfoResolver
// 在 LegacyAPIGroupPrefixes 只有 DefaultLegacyAPIPrefix（/api）时的结果。那个包引入 etcd 客户端等一大
// 串依赖，所以这里按它的代码另写一份，不复用被测包里的配置。
func apiserverResolver() request.RequestInfoResolver {
	return &request.RequestInfoFactory{
		APIPrefixes:          sets.NewString("apis", "api"),
		GrouplessAPIPrefixes: sets.NewString("api"),
	}
}

// corpus 是解析的对照用例，也是模糊测试的种子：覆盖资源与非资源路径、特殊动词、命名空间子资源、
// 选择器、编码变体与 kube-apiserver 自己报错的路径。
var corpus = []struct{ method, target string }{
	{"GET", "/"},
	{"GET", "/healthz"},
	{"GET", "/version"},
	{"GET", "/api"},
	{"GET", "/api/v1"},
	{"GET", "/apis"},
	{"GET", "/apis/apps"},
	{"GET", "/apis/apps/v1"},
	{"GET", "/apis/iam.matrspace.com/v1alpha1"},
	{"GET", "/api/v1/namespaces"},
	{"GET", "/api/v1/namespaces/a"},
	{"PUT", "/api/v1/namespaces/a/finalize"},
	{"GET", "/api/v1/namespaces/a/status"},
	{"GET", "/api/v1/namespaces/a/pods"},
	{"GET", "/api/v1/namespaces/a/pods?watch=true"},
	{"GET", "/api/v1/namespaces/a/pods?watch=1&resourceVersion=10"},
	{"GET", "/api/v1/namespaces/a/pods?watch=yes"},
	{"GET", "/api/v1/namespaces/a/pods?watch=false"},
	{"GET", "/api/v1/namespaces/a/pods?watch=1&limit=abc"},
	{"GET", "/api/v1/namespaces/a/pods?fieldSelector=metadata.name%3Dweb-0"},
	{"GET", "/api/v1/namespaces/a/pods?fieldSelector=metadata.name%3D..&labelSelector=app%3Dweb"},
	{"GET", "/api/v1/namespaces/a/pods/web-0"},
	{"HEAD", "/api/v1/namespaces/a/pods/web-0"},
	{"GET", "/api/v1/namespaces/a/pods/web-0?watch=1"},
	{"POST", "/api/v1/namespaces/a/pods"},
	{"PATCH", "/api/v1/namespaces/a/pods/web-0"},
	{"DELETE", "/api/v1/namespaces/a/pods"},
	{"DELETE", "/api/v1/namespaces/a/pods/web-0"},
	{"OPTIONS", "/api/v1/namespaces/a/pods/web-0"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/log?follow=true&container=web"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/exec?command=sh&container=web&stdin=true&stdout=true&tty=true"},
	{"POST", "/api/v1/namespaces/a/pods/web-0/exec?command=sh&command=-c&command=ls"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/portforward?ports=8080"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/proxy/metrics"},
	{"GET", "/api/v1/namespaces/a/services/https:web:443/proxy/"},
	{"GET", "/api/v1/nodes/n1/proxy/stats/summary"},
	{"GET", "/api/v1/proxy/namespaces/a/pods/web-0"},
	{"GET", "/api/v1/watch/namespaces/a/pods"},
	{"GET", "/api/v1/watch/namespaces/a/pods/web-0"},
	{"GET", "/api/v1/watch"},
	{"GET", "/api/v1/proxy"},
	{"GET", "/apis/apps/v1/namespaces/a/deployments?watch=true"},
	{"GET", "/apis/apps/v1/namespaces/a/deployments/web/scale"},
	{"GET", "/apis/iam.matrspace.com/v1alpha1/users/alice"},
	{"GET", "/apis//v1/namespaces/a/pods/web-0/exec"},
	{"GET", "/api/v1/namespaces/a/pods/web-0%2Fexec"},
	{"GET", "/api/v1/namespaces/a/pods/w%65b-0/exec"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/exec/.."},
	{"GET", "/api/v1/namespaces/a/pods/../exec"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/%2E%2E/exec"},
	{"GET", "//api/v1/namespaces/a/pods"},
	{"GET", "/api/v1//namespaces/a/pods"},
	{"GET", "/api/v1/namespaces/a/pods/web-0/"},
	{"GET", "/API/v1/namespaces/a/pods"},
}

// TestParseMatchesAPIServer 是与 k8s.io/apiserver 的对照测试（query.md 风险表）：同一个请求行经
// net/http 服务端解析、再经 kube-apiserver 的 WithRequestInfo 过滤器得出的 RequestInfo，必须与
// Parse 对着原始目标得出的完全相同；过滤器回 500 的，Parse 必须报错。
func TestParseMatchesAPIServer(t *testing.T) {
	srv := httptest.NewServer(filters.WithRequestInfo(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 放在响应头里：HEAD 没有响应体。
		info, _ := request.RequestInfoFrom(r.Context())
		b, _ := json.Marshal(info)
		w.Header().Set("Request-Info", string(b))
	}), apiserverResolver()))
	defer srv.Close()

	for _, tc := range corpus {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			code, gotHeader, body := rawRequest(t, srv.Listener.Addr().String(), tc.method, tc.target)
			got, err := requestinfo.Parse(tc.method, tc.target)
			switch code {
			case http.StatusInternalServerError:
				if err == nil {
					t.Fatalf("apiserver 报错，Parse 却成功：%+v", got)
				}
				return
			case http.StatusOK:
			default:
				t.Fatalf("对照服务端返回 %d：%s", code, body)
			}
			if err != nil {
				t.Fatalf("Parse 报错 %v，apiserver 得出 %s", err, gotHeader)
			}
			want, _ := json.Marshal(got)
			if gotHeader != string(want) {
				t.Fatalf("RequestInfo 不一致\napiserver: %s\nParse:     %s", gotHeader, want)
			}
		})
	}
}

// rawRequest 原样写出请求行（不经 http.Client，免得客户端改写目标），返回状态码、Request-Info 响应头
// 与响应体。
func rawRequest(t *testing.T, addr, method, target string) (int, string, string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, method+" "+target+" HTTP/1.1\r\nHost: apiserver\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("Request-Info"), string(b)
}

func TestParseInvalidTarget(t *testing.T) {
	for _, target := range []string{"", "*", "api/v1/pods", "http://evil/api/v1/pods", "/api/v1/%zz"} {
		info, err := requestinfo.Parse(http.MethodGet, target)
		if !errors.Is(err, requestinfo.ErrInvalidTarget) || info != nil {
			t.Errorf("Parse(%q) = %+v, %v，期望 ErrInvalidTarget", target, info, err)
		}
		if _, err := requestinfo.Classify(http.MethodGet, target, nil); !errors.Is(err, requestinfo.ErrInvalidTarget) {
			t.Errorf("Classify(%q) 的错误 = %v，期望 ErrInvalidTarget", target, err)
		}
	}
	// RequestInfoFactory 自己报错时返回已解析的部分（与 k8s 相同）。
	info, err := requestinfo.Parse(http.MethodGet, "/apis/iam.matrspace.com/v1alpha1/watch")
	if err == nil || errors.Is(err, requestinfo.ErrInvalidTarget) || info == nil || info.APIGroup != "iam.matrspace.com" {
		t.Fatalf("特殊动词结尾 = %+v, %v，期望部分结果与解析错误", info, err)
	}
}

func hdr(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Add(kv[i], kv[i+1])
	}
	return h
}

var (
	ws   = hdr("Connection", "Upgrade", "Upgrade", "websocket")
	spdy = hdr("Connection", "Upgrade", "Upgrade", "SPDY/3.1")
)

const execPath = "/api/v1/namespaces/a/pods/web-0/exec?command=sh&stdin=true&stdout=true"

func TestClassify(t *testing.T) {
	type want struct {
		kind  requestinfo.ConnKind
		proto requestinfo.Protocol
		sub   string
		tty   bool
		err   error // errors.Is；nil 表示成功
	}
	upgrade := func(p requestinfo.Protocol, sub string, tty bool) want {
		return want{kind: requestinfo.Upgrade, proto: p, sub: sub, tty: tty}
	}
	unsupported := want{err: requestinfo.ErrUnsupportedUpgrade}
	cases := []struct {
		name   string
		method string
		target string
		h      http.Header
		want   want
	}{
		// 升级：子资源 × 方法 × 协议，Upgrade 头不区分大小写。
		{"ws exec GET", "GET", execPath, ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"ws exec POST", "POST", execPath, ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"spdy exec POST", "POST", execPath, spdy, upgrade(requestinfo.SPDY, "exec", false)},
		{"spdy exec GET", "GET", execPath, spdy, upgrade(requestinfo.SPDY, "exec", false)},
		{"ws attach", "GET", "/api/v1/namespaces/a/pods/web-0/attach?stdin=true", ws, upgrade(requestinfo.WebSocket, "attach", false)},
		{"spdy attach", "POST", "/api/v1/namespaces/a/pods/web-0/attach?tty=1", spdy, upgrade(requestinfo.SPDY, "attach", true)},
		{"ws portforward", "GET", "/api/v1/namespaces/a/pods/web-0/portforward?ports=8080", ws, upgrade(requestinfo.WebSocket, "portforward", false)},
		{"spdy portforward", "POST", "/api/v1/namespaces/a/pods/web-0/portforward", spdy, upgrade(requestinfo.SPDY, "portforward", false)},
		{"WebSocket 大写", "GET", execPath, hdr("Connection", "upgrade", "Upgrade", "WebSocket"), upgrade(requestinfo.WebSocket, "exec", false)},
		{"spdy 小写", "POST", execPath, hdr("Connection", "UPGRADE", "Upgrade", "spdy/3.1"), upgrade(requestinfo.SPDY, "exec", false)},
		{"Connection 多个令牌", "GET", execPath, hdr("Connection", "keep-alive, Upgrade", "Upgrade", "websocket"), upgrade(requestinfo.WebSocket, "exec", false)},
		{"Connection 多行", "GET", execPath, hdr("Connection", "keep-alive", "Connection", "Upgrade", "Upgrade", "websocket"), upgrade(requestinfo.WebSocket, "exec", false)},

		// tty 按 kube-apiserver 的布尔规则：缺省、0、false 为假，其余为真。
		{"tty=true", "GET", execPath + "&tty=true", ws, upgrade(requestinfo.WebSocket, "exec", true)},
		{"tty=1", "GET", execPath + "&tty=1", ws, upgrade(requestinfo.WebSocket, "exec", true)},
		{"tty=t", "GET", execPath + "&tty=t", ws, upgrade(requestinfo.WebSocket, "exec", true)},
		{"tty=false", "GET", execPath + "&tty=false", ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"tty=FALSE", "GET", execPath + "&tty=FALSE", ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"tty=0", "GET", execPath + "&tty=0", ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"tty 缺失", "GET", execPath, ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"tty=f（apiserver 为真）", "GET", execPath + "&tty=f", ws, upgrade(requestinfo.WebSocket, "exec", true)},
		{"tty=yes（apiserver 为真）", "GET", execPath + "&tty=yes", ws, upgrade(requestinfo.WebSocket, "exec", true)},
		{"tty 空值（apiserver 为真）", "GET", execPath + "&tty=", ws, upgrade(requestinfo.WebSocket, "exec", true)},
		{"tty 取第一个值", "GET", execPath + "&tty=false&tty=true", ws, upgrade(requestinfo.WebSocket, "exec", false)},
		{"portforward 不看 tty", "GET", "/api/v1/namespaces/a/pods/web-0/portforward?tty=true", ws, upgrade(requestinfo.WebSocket, "portforward", false)},

		// 不完整的升级头不算升级：ReverseProxy 同样按普通请求转发。
		{"只有 Upgrade 头", "GET", execPath, hdr("Upgrade", "websocket"), want{kind: requestinfo.Normal}},
		{"只有 Connection 令牌", "GET", execPath, hdr("Connection", "Upgrade"), want{kind: requestinfo.Normal}},
		{"Connection 子串不是令牌", "GET", execPath, hdr("Connection", "x-upgrade", "Upgrade", "websocket"), want{kind: requestinfo.Normal}},

		// 其余升级一律拒绝。
		{"h2c", "GET", execPath, hdr("Connection", "Upgrade", "Upgrade", "h2c"), unsupported},
		{"多个协议", "GET", execPath, hdr("Connection", "Upgrade", "Upgrade", "websocket, h2c"), unsupported},
		{"PUT", "PUT", execPath, ws, unsupported},
		{"小写方法", "get", execPath, ws, unsupported},
		{"services proxy", "GET", "/api/v1/namespaces/a/services/web/proxy/", ws, unsupported},
		{"pods proxy", "GET", "/api/v1/namespaces/a/pods/web-0/proxy/ws", ws, unsupported},
		{"log", "GET", "/api/v1/namespaces/a/pods/web-0/log?follow=true", ws, unsupported},
		{"watch over websocket", "GET", "/api/v1/namespaces/a/pods?watch=1", ws, unsupported},
		{"pods 本身", "GET", "/api/v1/namespaces/a/pods/web-0", ws, unsupported},
		{"非核心组", "GET", "/apis/apps/v1/namespaces/a/pods/web-0/exec", ws, unsupported},
		{"空组名", "GET", "/apis//v1/namespaces/a/pods/web-0/exec", ws, unsupported},
		{"非 v1", "GET", "/api/v2/namespaces/a/pods/web-0/exec", ws, unsupported},
		{"没有命名空间", "GET", "/api/v1/pods/web-0/exec", ws, unsupported},
		{"非资源路径", "GET", "/healthz", ws, unsupported},
		{"%2F", "GET", "/api/v1/namespaces/a/pods/web-0%2Fexec", ws, unsupported},
		{"非规范编码", "GET", "/api/v1/namespaces/a/pods/w%65b-0/exec", ws, unsupported},
		{"多余路径段", "GET", "/api/v1/namespaces/a/pods/web-0/exec/..", ws, unsupported},
		{"名字是 ..", "GET", "/api/v1/namespaces/a/pods/../exec", ws, unsupported},
		{"命名空间是 ..", "GET", "/api/v1/namespaces/../pods/web-0/exec", ws, unsupported},
		{"编码的 ..", "GET", "/api/v1/namespaces/a/pods/%2E%2E/exec", ws, unsupported},
		{"proxy 动词", "GET", "/api/v1/proxy/namespaces/a/pods/web-0", ws, unsupported},

		// 流。
		{"watch=true", "GET", "/api/v1/namespaces/a/pods?watch=true", nil, want{kind: requestinfo.Stream}},
		{"watch=1", "GET", "/api/v1/namespaces/a/pods?watch=1", nil, want{kind: requestinfo.Stream}},
		{"watch=yes", "GET", "/api/v1/namespaces/a/pods?watch=yes", nil, want{kind: requestinfo.Stream}},
		{"watch 与解析不了的参数", "GET", "/api/v1/namespaces/a/pods?watch=1&limit=abc", nil, want{kind: requestinfo.Stream}},
		{"旧式 watch 路径", "GET", "/api/v1/watch/namespaces/a/pods", nil, want{kind: requestinfo.Stream}},
		{"旧式 watch 单个对象", "GET", "/api/v1/watch/namespaces/a/pods/web-0", nil, want{kind: requestinfo.Stream}},
		{"集群范围 watch", "GET", "/api/v1/pods?watch=true", nil, want{kind: requestinfo.Stream}},
		{"apps watch", "GET", "/apis/apps/v1/namespaces/a/deployments?watch=true", nil, want{kind: requestinfo.Stream}},
		{"平台组 watch", "GET", "/apis/cluster.matrspace.com/v1alpha1/clusters?watch=1", nil, want{kind: requestinfo.Stream}},
		{"follow=true", "GET", "/api/v1/namespaces/a/pods/web-0/log?follow=true", nil, want{kind: requestinfo.Stream, sub: "log"}},
		{"follow=1", "GET", "/api/v1/namespaces/a/pods/web-0/log?container=web&follow=1", nil, want{kind: requestinfo.Stream, sub: "log"}},
		{"follow=yes（apiserver 为真）", "GET", "/api/v1/namespaces/a/pods/web-0/log?follow=yes", nil, want{kind: requestinfo.Stream, sub: "log"}},
		{"follow 空值（apiserver 为真）", "GET", "/api/v1/namespaces/a/pods/web-0/log?follow", nil, want{kind: requestinfo.Stream, sub: "log"}},
		{"只有 Upgrade 头的 watch", "GET", "/api/v1/namespaces/a/pods?watch=1", hdr("Upgrade", "websocket"), want{kind: requestinfo.Stream}},

		// 普通请求。
		{"watch=false", "GET", "/api/v1/namespaces/a/pods?watch=false", nil, want{kind: requestinfo.Normal}},
		{"watch=0", "GET", "/api/v1/namespaces/a/pods?watch=0", nil, want{kind: requestinfo.Normal}},
		{"带名字的 get 加 watch=1（apiserver 按 get）", "GET", "/api/v1/namespaces/a/pods/web-0?watch=1", nil, want{kind: requestinfo.Normal}},
		{"follow=false", "GET", "/api/v1/namespaces/a/pods/web-0/log?follow=false", nil, want{kind: requestinfo.Normal}},
		{"follow=0", "GET", "/api/v1/namespaces/a/pods/web-0/log?follow=0", nil, want{kind: requestinfo.Normal}},
		{"没有 follow", "GET", "/api/v1/namespaces/a/pods/web-0/log?tailLines=10", nil, want{kind: requestinfo.Normal}},
		{"非核心组的 log", "GET", "/apis/x.io/v1/namespaces/a/pods/web-0/log?follow=true", nil, want{kind: requestinfo.Normal}},
		{"list", "GET", "/api/v1/namespaces/a/pods", nil, want{kind: requestinfo.Normal}},
		{"create", "POST", "/api/v1/namespaces/a/pods", nil, want{kind: requestinfo.Normal}},
		{"exec 不带升级头", "POST", execPath, nil, want{kind: requestinfo.Normal}},
		{"version", "GET", "/version", nil, want{kind: requestinfo.Normal}},

		// 解析错误。
		{"特殊动词结尾", "GET", "/api/v1/watch", nil, want{err: errAny}},
		{"非 origin-form", "GET", "http://evil/api/v1/pods", nil, want{err: requestinfo.ErrInvalidTarget}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := requestinfo.Classify(tc.method, tc.target, tc.h)
			if tc.want.err != nil {
				if err == nil || (!errors.Is(tc.want.err, errAny) && !errors.Is(err, tc.want.err)) {
					t.Fatalf("错误 = %v，期望 %v（结果 %+v）", err, tc.want.err, got)
				}
				if got.Kind != requestinfo.Normal || got.Protocol != "" || got.Subresource != "" || got.TTY {
					t.Fatalf("出错时只应带 Info：%+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外的错误 %v", err)
			}
			if got.Kind != tc.want.kind || got.Protocol != tc.want.proto || got.Subresource != tc.want.sub || got.TTY != tc.want.tty {
				t.Fatalf("结果 = {%s %q %q tty=%v}，期望 {%s %q %q tty=%v}", got.Kind, got.Protocol, got.Subresource, got.TTY,
					tc.want.kind, tc.want.proto, tc.want.sub, tc.want.tty)
			}
			info, _ := requestinfo.Parse(tc.method, tc.target)
			if !reflect.DeepEqual(got.Info, info) {
				t.Fatalf("Classify 的 Info 与 Parse 不同：%+v vs %+v", got.Info, info)
			}
		})
	}
}

// errAny 表示只要求出错，不限定是哪个错误。
var errAny = errors.New("any error")

func TestIsUpgrade(t *testing.T) {
	cases := []struct {
		h    http.Header
		want bool
	}{
		{nil, false},
		{hdr("Connection", "Upgrade", "Upgrade", "websocket"), true},
		{hdr("Connection", "keep-alive,upgrade", "Upgrade", "anything"), true},
		{hdr("Connection", "Upgrade"), false},
		{hdr("Upgrade", "websocket"), false},
		{hdr("Connection", "upgraded", "Upgrade", "websocket"), false},
		{hdr("Connection", "Upgrade", "Upgrade", ""), false},
	}
	for _, tc := range cases {
		if got := requestinfo.IsUpgrade(tc.h); got != tc.want {
			t.Errorf("IsUpgrade(%v) = %v，期望 %v", tc.h, got, tc.want)
		}
	}
}

func TestConnKindString(t *testing.T) {
	for k, want := range map[requestinfo.ConnKind]string{
		requestinfo.Normal: "normal", requestinfo.Stream: "stream", requestinfo.Upgrade: "upgrade", 7: "ConnKind(7)",
	} {
		if got := k.String(); got != want {
			t.Errorf("%d.String() = %q，期望 %q", k, got, want)
		}
	}
}

func mustParse(t *testing.T, method, target string) *request.RequestInfo {
	t.Helper()
	info, err := requestinfo.Parse(method, target)
	if info == nil {
		t.Fatalf("Parse(%q): %v", target, err)
	}
	return info
}

func TestIsProxySubresource(t *testing.T) {
	cases := []struct {
		target string
		want   bool
	}{
		{"/api/v1/namespaces/a/pods/web-0/proxy", true},
		{"/api/v1/namespaces/a/pods/web-0/proxy/metrics", true},
		{"/api/v1/namespaces/a/pods/web-0:8080/proxy/", true},
		{"/api/v1/namespaces/a/services/https:web:443/proxy/", true},
		{"/api/v1/nodes/n1/proxy/stats/summary", true},
		{"/api/v1/proxy/namespaces/a/pods/web-0", true},
		{"/api/v1/proxy/nodes/n1", true},
		{"/api/v1/namespaces/a/configmaps/c/proxy", true}, // 拒绝侧偏宽：核心组任何资源
		{"/api/v1/namespaces/a/pods/web-0", false},
		{"/api/v1/namespaces/a/pods/web-0/exec", false},
		{"/api/v1/namespaces/a/services", false},
		{"/apis/x.io/v1/namespaces/a/things/t/proxy", false},
		{"/healthz/proxy", false},
	}
	for _, tc := range cases {
		if got := requestinfo.IsProxySubresource(mustParse(t, http.MethodGet, tc.target)); got != tc.want {
			t.Errorf("IsProxySubresource(%q) = %v，期望 %v", tc.target, got, tc.want)
		}
	}
	if requestinfo.IsProxySubresource(nil) {
		t.Error("nil 不应是 proxy 子资源")
	}
}

func TestAPIGroupAndIsPlatformGroup(t *testing.T) {
	cases := []struct {
		target   string
		group    string
		inApis   bool
		platform bool
	}{
		{"/apis/iam.matrspace.com/v1alpha1/users/alice", "iam.matrspace.com", true, true},
		{"/apis/iam.matrspace.com/v1alpha1/users", "iam.matrspace.com", true, true},
		{"/apis/iam.matrspace.com/v1alpha1", "iam.matrspace.com", true, true},
		{"/apis/iam.matrspace.com", "iam.matrspace.com", true, true},
		{"/apis/iam.matrspace.com/", "iam.matrspace.com", true, true},
		{"/apis/matrspace.com/v1/things", "matrspace.com", true, true},
		{"/apis/IAM.MatrSpace.com/v1alpha1/users", "IAM.MatrSpace.com", true, true},
		{"/apis/iam.matrspace.com/v1alpha1/watch", "iam.matrspace.com", true, true}, // 解析报错，组已解析出来
		{"/apis/iam.matrspace%252Ecom/v1alpha1/users", "iam.matrspace%2Ecom", true, true},
		{"//apis/iam.matrspace.com/v1alpha1/users", "iam.matrspace.com", true, true},
		{"/apis/xmatrspace.com/v1/things", "xmatrspace.com", true, false},
		{"/apis/matrspace.com.evil/v1/things", "matrspace.com.evil", true, false},
		{"/apis/apps/v1/namespaces/a/deployments", "apps", true, false},
		{"/apis/apps", "apps", true, false},
		{"/apis//v1/namespaces/a/pods", "", true, false},
		{"/apis/", "", false, false},
		{"/apis", "", false, false},
		{"/api/v1/namespaces/a/pods", "", false, false},
		{"/api", "", false, false},
		{"/version", "", false, false},
		{"/APIS/iam.matrspace.com/v1alpha1/users", "", false, false},
	}
	for _, tc := range cases {
		info, _ := requestinfo.Parse(http.MethodGet, tc.target)
		g, ok := requestinfo.APIGroup(info)
		if g != tc.group || ok != tc.inApis {
			t.Errorf("APIGroup(%q) = %q, %v，期望 %q, %v", tc.target, g, ok, tc.group, tc.inApis)
		}
		if got := requestinfo.IsPlatformGroup(info); got != tc.platform {
			t.Errorf("IsPlatformGroup(%q) = %v，期望 %v", tc.target, got, tc.platform)
		}
	}
	if g, ok := requestinfo.APIGroup(nil); g != "" || ok || requestinfo.IsPlatformGroup(nil) {
		t.Error("nil 的组应为空")
	}
}
