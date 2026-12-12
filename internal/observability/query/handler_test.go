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

package query

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 路由与方法：路径之外的一切都是 404，路径对而方法不是 GET 是 405；两种情况后端都收不到请求
// （obs §10.2 A10 的处理器一侧）。
func TestRoutes(t *testing.T) {
	e := newEnv(t)
	notFound := []string{
		"/ext/-/observability/",
		"/ext/-/observability",
		"/ext/-/observability/query/",
		"/ext/-/observability/api/v1/query?query=up",
		"/ext/-/observability/api/v1/query_range?query=up",
		"/ext/-/observability/api/v1/write",
		"/ext/-/observability/query/cluster.cpu.usage/extra?cluster=prod-1",
		"/ext/-/observability/query/../access?cluster=prod-1",
		"/ext/-/observability/query/..%2Fapi%2Fv1%2Fquery?cluster=prod-1",
		"/ext/-/observability/query/%2e%2e/access?cluster=prod-1",
		"/ext/-/observability/query%2Fcluster.cpu.usage?cluster=prod-1",
		"/ext/-/observability/%71uery",
		"/ext/-/observability//query",
		"/ext/-/observability/QUERY",
		"/ext/-/observability/access/",
		"/ext/-/observability/access/prod-1",
		"/ext/-/observability/query/Cluster.cpu.usage?cluster=prod-1",
		"/ext/-/observability/query/cluster?cluster=prod-1",
		"/ext/-%2Fobservability/query",
		"/ext/x/observability/query",
	}
	for _, target := range notFound {
		rec := e.do(admin, target)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s：得到 %d，期望 404", target, rec.Code)
			continue
		}
		checkSecureHeaders(t, rec)
		status(t, rec)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodHead, http.MethodOptions} {
		for _, target := range []string{Prefix + "query", Prefix + "access?cluster=prod-1", queryPath("cluster.cpu.usage", "cluster=prod-1")} {
			rec := e.doWith(e.console, method, admin, "", target)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
				t.Errorf("%s %s：得到 %d、Allow=%q，期望 405 与 Allow: GET", method, target, rec.Code, rec.Header().Get("Allow"))
			}
		}
	}
	if n := len(e.backend.Calls()); n != 0 {
		t.Fatalf("后端不应收到任何请求，收到 %d 个", n)
	}
	if n := e.authz.Calls(); n != 0 {
		t.Fatalf("路由与方法不对时不应做访问检查，做了 %d 次", n)
	}
}

// 第 1 步：只收 console 通道的会话、oidc 访问令牌与个人访问令牌。
func TestCredentials(t *testing.T) {
	e := newEnv(t)
	target := queryPath("cluster.cpu.usage", "cluster=prod-1")

	// 没有经过认证过滤器（上下文里没有 Identity）：401。
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("没有 Identity 时应 401，得到 %d", rec.Code)
	}
	checkSecureHeaders(t, rec)

	for _, cred := range []assertion.CredentialKind{assertion.CredentialSession, assertion.CredentialOIDC, assertion.CredentialPAT} {
		if rec := e.doWith(e.console, http.MethodGet, admin, cred, target); rec.Code != http.StatusOK {
			t.Errorf("凭据 %s 应能查询，得到 %d：%s", cred, rec.Code, rec.Body.String())
		}
	}
	for _, cred := range []assertion.CredentialKind{assertion.CredentialExtension, assertion.CredentialDelegated,
		assertion.CredentialServiceAccount, "bogus"} {
		for _, path := range []string{target, Prefix + "access?cluster=prod-1", Prefix + "query"} {
			if rec := e.doWith(e.console, http.MethodGet, admin, cred, path); rec.Code != http.StatusForbidden {
				t.Errorf("凭据 %s 访问 %s 应 403，得到 %d", cred, path, rec.Code)
			}
		}
	}
	// mcp 通道（MCP 令牌本该在认证一步就被拒，这里是第二道）。
	mcp := withAuth(e.handler, assertion.ChannelMCP)
	for _, path := range []string{target, Prefix + "access?cluster=prod-1", Prefix + "query"} {
		rec := e.doWith(mcp, http.MethodGet, admin, assertion.CredentialOIDC, path)
		if rec.Code != http.StatusForbidden {
			t.Errorf("mcp 通道访问 %s 应 403，得到 %d", path, rec.Code)
		}
		checkSecureHeaders(t, rec)
	}
	if n := e.authz.Calls(); n != 3 {
		t.Fatalf("只有被接受的三种凭据才做访问检查，期望 3 次，得到 %d", n)
	}
}

// 第 2 步：参数严格白名单。不合要求的一律 400，而且在访问检查与后端之前。
func TestParams(t *testing.T) {
	e := newEnv(t)
	long := "cluster=prod-1&start=" + strings.Repeat("1", maxRawQuery)
	cases := []struct {
		path string
		raw  string
	}{
		{queryPath("cluster.cpu.usage", ""), ""},
		{queryPath("cluster.cpu.usage", ""), "query=up"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&query=up"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&match[]=up"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&extra_label=cluster_id%3Dx"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&extra_filters[]=%7Bcluster_id%3D%22x%22%7D"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&cluster_id=" + prod2ID},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&cluster=prod-2"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&cluster=prod-1"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&timeout=1s"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&nocache=1"},
		{queryPath("cluster.cpu.usage", ""), "cluster="},
		{queryPath("cluster.cpu.usage", ""), "cluster"},
		{queryPath("cluster.cpu.usage", ""), "cluster=Prod-1"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod_1"},
		{queryPath("cluster.cpu.usage", ""), "cluster=-prod"},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1%20"},
		{queryPath("cluster.cpu.usage", ""), "cluster=" + strings.Repeat("a", names.MaxClusterNameLength+1)},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1;start=1"},
		{queryPath("cluster.cpu.usage", ""), "cluster=%zz"},
		{queryPath("cluster.cpu.usage", ""), long},
		{queryPath("cluster.cpu.usage", ""), "cluster=prod-1&Cluster=prod-1"},
		{Prefix + "access", ""},
		{Prefix + "access", "cluster=prod-1&start=1"},
		{Prefix + "access", "cluster=prod-1&cluster=prod-2"},
		{Prefix + "query", "cluster=prod-1"},
		{Prefix + "query", "x"},
	}
	for _, tc := range cases {
		target := tc.path
		if tc.raw != "" {
			target += "?" + tc.raw
		}
		rec := e.do(admin, target)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s：得到 %d，期望 400；%s", clip(target, 120), rec.Code, rec.Body.String())
			continue
		}
		checkSecureHeaders(t, rec)
		status(t, rec)
	}
	if n := e.authz.Calls(); n != 0 {
		t.Fatalf("参数不合要求时不应做访问检查，做了 %d 次", n)
	}
	if n := len(e.backend.Calls()); n != 0 {
		t.Fatalf("参数不合要求时后端不应收到请求，收到 %d 个", n)
	}
	// 恰好到上限的集群名是合法的形状（这里不存在，管理员得到 404 而不是 400）。
	maxName := strings.Repeat("a", names.MaxClusterNameLength)
	if rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster="+maxName)); rec.Code != http.StatusNotFound {
		t.Fatalf("%d 个字符的集群名应通过参数核对，得到 %d：%s", names.MaxClusterNameLength, rec.Code, rec.Body.String())
	}
}

// 按查询类别的二次核对与时间参数（在访问检查之后，查到查询之后）。
func TestParamsByKind(t *testing.T) {
	e := newEnv(t)
	now := testNow.Unix()
	bad := []string{
		queryPath("cluster.cpu.usage", "cluster=prod-1&time=1"),
		queryPath("cluster.cpu.capacity", "cluster=prod-1&start=1"),
		queryPath("cluster.cpu.capacity", "cluster=prod-1&step=30"),
		queryPath("cluster.cpu.capacity", "cluster=prod-1&end=1"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&start=-1"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&start=1.5"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&start=1e9"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&start=%2B1"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&start="),
		queryPath("cluster.cpu.usage", "cluster=prod-1&end=2026-12-12T00:00:00Z"),
		queryPath("cluster.cpu.usage", fmt.Sprintf("cluster=prod-1&end=%d", now+61)),
		queryPath("cluster.cpu.usage", fmt.Sprintf("cluster=prod-1&start=%d&end=%d", now-10, now-10)),
		queryPath("cluster.cpu.usage", fmt.Sprintf("cluster=prod-1&start=%d", now-int64((168*time.Hour+time.Second)/time.Second))),
		queryPath("cluster.cpu.usage", "cluster=prod-1&step=3601"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&step=0"),
		queryPath("cluster.cpu.usage", "cluster=prod-1&step=30s"),
		queryPath("cluster.cpu.capacity", fmt.Sprintf("cluster=prod-1&time=%d", now+61)),
		queryPath("cluster.cpu.capacity", fmt.Sprintf("cluster=prod-1&time=%d", now-int64(DefaultRetention/time.Second)-1)),
	}
	for _, target := range bad {
		if rec := e.do(admin, target); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s：得到 %d，期望 400；%s", target, rec.Code, rec.Body.String())
		}
	}
	if n := len(e.backend.Calls()); n != 0 {
		t.Fatalf("时间参数不合要求时后端不应收到请求，收到 %d 个", n)
	}
}

// 第 3 至 6 步的状态码矩阵（obs §10.1 query 行）：无权的调用者一律 403，不论集群在不在、ID 是否冲突、
// 解析是否出错；有权之后才区分 404、409、503。
func TestDecisionMatrix(t *testing.T) {
	cases := []struct {
		name      string
		who       string
		cluster   string
		scopeDeny bool
		authzErr  bool
		wantQuery int
		// access 路由：200 时看 allowed，否则看状态码。
		wantAccess  int
		wantAllowed bool
		wantRetry   string
		authzCalled bool
	}{
		{name: "平台管理员", who: admin, cluster: "prod-1", wantQuery: 200, wantAccess: 200, wantAllowed: true, authzCalled: true},
		{name: "集群管理员读自己的集群", who: alice, cluster: "prod-1", wantQuery: 200, wantAccess: 200, wantAllowed: true, authzCalled: true},
		{name: "集群管理员读别的集群", who: alice, cluster: "prod-2", wantQuery: 403, wantAccess: 200, authzCalled: true},
		{name: "无权者读不存在的集群", who: alice, cluster: "ghost", wantQuery: 403, wantAccess: 200, authzCalled: true},
		{name: "有权者读不存在的集群", who: admin, cluster: "ghost", wantQuery: 404, wantAccess: 404, authzCalled: true},
		{name: "无权者遇到 ID 冲突", who: alice, cluster: "conflict", wantQuery: 403, wantAccess: 200, authzCalled: true},
		{name: "有权者遇到 ID 冲突", who: admin, cluster: "conflict", wantQuery: 409, wantAccess: 409, authzCalled: true},
		{name: "集群还没有 ID", who: admin, cluster: "pending", wantQuery: 503, wantAccess: 503, wantRetry: "5", authzCalled: true},
		{name: "解析器给了空 ID", who: admin, cluster: "no-id", wantQuery: 503, wantAccess: 503, wantRetry: "5", authzCalled: true},
		{name: "无权者遇到解析出错", who: alice, cluster: "broken", wantQuery: 403, wantAccess: 200, authzCalled: true},
		{name: "有权者遇到解析出错", who: admin, cluster: "broken", wantQuery: 503, wantAccess: 503, wantRetry: "5", authzCalled: true},
		{name: "哪里都无权", who: mallory, cluster: "prod-1", wantQuery: 403, wantAccess: 200, authzCalled: true},
		{name: "令牌范围不含该集群", who: admin, cluster: "prod-1", scopeDeny: true, wantQuery: 403, wantAccess: 200},
		{name: "令牌范围不含不存在的集群", who: admin, cluster: "ghost", scopeDeny: true, wantQuery: 403, wantAccess: 200},
		{name: "访问检查出错", who: admin, cluster: "prod-1", authzErr: true, wantQuery: 503, wantAccess: 503, wantRetry: "5", authzCalled: true},
		{name: "访问检查出错且集群不存在", who: alice, cluster: "ghost", authzErr: true, wantQuery: 503, wantAccess: 503, wantRetry: "5", authzCalled: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, route := range []string{"query", "access"} {
				e := newEnv(t)
				if tc.scopeDeny {
					e.scope.deny[tc.who+"/"+tc.cluster] = true
				}
				if tc.authzErr {
					e.authz.err = errors.New("hub apiserver unreachable")
				}
				target := queryPath("cluster.cpu.usage", "cluster="+tc.cluster)
				want := tc.wantQuery
				if route == "access" {
					target = Prefix + "access?cluster=" + tc.cluster
					want = tc.wantAccess
				}
				rec := e.do(tc.who, target)
				if rec.Code != want {
					t.Fatalf("%s：得到 %d，期望 %d；%s", route, rec.Code, want, rec.Body.String())
				}
				checkSecureHeaders(t, rec)
				if got := rec.Header().Get("Retry-After"); want != 200 && got != tc.wantRetry {
					t.Fatalf("%s：Retry-After = %q，期望 %q", route, got, tc.wantRetry)
				}
				if called := e.authz.Calls() > 0; called != tc.authzCalled {
					t.Fatalf("%s：访问检查是否发生 = %v，期望 %v", route, called, tc.authzCalled)
				}
				switch {
				case rec.Code != 200:
					s := status(t, rec)
					// 错误消息里不带集群 ID，也不带解析器或访问检查的原始错误。
					for _, leak := range []string{prod1ID, prod2ID, "not synced", "unreachable"} {
						if strings.Contains(s.Message, leak) {
							t.Fatalf("%s：错误消息泄露了 %q：%s", route, leak, s.Message)
						}
					}
				case route == "access":
					ar := mustDecode[AccessReview](t, rec)
					if ar.Allowed != tc.wantAllowed || ar.Cluster != tc.cluster || ar.Kind != KindAccessReview || ar.APIVersion != APIVersion {
						t.Fatalf("AccessReview 不对：%+v", ar)
					}
				}
				wantBackend := 0
				if route == "query" && want == 200 {
					wantBackend = 1
				}
				if n := len(e.backend.Calls()); n != wantBackend {
					t.Fatalf("%s：后端收到 %d 个请求，期望 %d", route, n, wantBackend)
				}
			}
		})
	}
}

// 第 7 步：查询 ID 形状对而目录里没有，有权者 404，无权者仍是 403。
func TestUnknownQuery(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(admin, queryPath("nope.nope", "cluster=prod-1")); rec.Code != http.StatusNotFound {
		t.Fatalf("有权者查不存在的查询应 404，得到 %d", rec.Code)
	}
	if rec := e.do(alice, queryPath("nope.nope", "cluster=prod-2")); rec.Code != http.StatusForbidden {
		t.Fatalf("无权者查不存在的查询应 403，得到 %d", rec.Code)
	}
	if n := len(e.backend.Calls()); n != 0 {
		t.Fatalf("后端不应收到请求，收到 %d 个", n)
	}
}

// 第 6 步与返回后的再核对：请求期间集群被删除重建（同名、新 ID）时 409，不交出结果。
func TestClusterChangesDuringRequest(t *testing.T) {
	p1 := resolveResult{c: Cluster{Name: "prod-1", ID: prod1ID}}
	recreated := resolveResult{c: Cluster{Name: "prod-1", ID: "11111111-2222-4333-8444-555555555555"}}
	gone := resolveResult{err: ErrClusterNotFound}
	cases := []struct {
		name        string
		seq         []resolveResult
		wantBackend int
	}{
		{name: "访问检查之后 ID 变了", seq: []resolveResult{p1, recreated}, wantBackend: 0},
		{name: "访问检查之后集群没了", seq: []resolveResult{p1, gone}, wantBackend: 0},
		{name: "后端返回之后 ID 变了", seq: []resolveResult{p1, p1, recreated}, wantBackend: 1},
		{name: "后端返回之后集群没了", seq: []resolveResult{p1, p1, gone}, wantBackend: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.resolver.seq["prod-1"] = tc.seq
			rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1"))
			if rec.Code != http.StatusConflict {
				t.Fatalf("得到 %d，期望 409；%s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "0.531") {
				t.Fatal("409 的响应里不应有查询结果")
			}
			if n := len(e.backend.Calls()); n != tc.wantBackend {
				t.Fatalf("后端收到 %d 个请求，期望 %d", n, tc.wantBackend)
			}
		})
	}
	// access 路由同样做第 6 步。
	e := newEnv(t)
	e.resolver.seq["prod-1"] = []resolveResult{p1, recreated}
	if rec := e.do(admin, Prefix+"access?cluster=prod-1"); rec.Code != http.StatusConflict {
		t.Fatalf("access：得到 %d，期望 409", rec.Code)
	}
}

// 后端拿到的是已授权集群的 ID：表达式里的匹配、extra_label 的参数都是它，时间参数是校验过的值。
func TestBackendReceivesAuthorizedCluster(t *testing.T) {
	e := newEnv(t)
	now := testNow.Unix()
	rec := e.do(alice, queryPath("node.cpu.usage", fmt.Sprintf("cluster=prod-1&start=%d&end=%d&step=60", now-7200, now-3600)))
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d：%s", rec.Code, rec.Body.String())
	}
	calls := e.backend.Calls()
	if len(calls) != 1 {
		t.Fatalf("后端收到 %d 个请求", len(calls))
	}
	c := calls[0]
	want := `sum by (node) (rate(node_cpu_usage_seconds_total{cluster_id="` + prod1ID + `"}[5m]))`
	if c.kind != "range" || c.expr != want || c.clusterID != prod1ID {
		t.Fatalf("后端调用不对：%+v", c)
	}
	if !c.start.Equal(time.Unix(now-7200, 0)) || !c.end.Equal(time.Unix(now-3600, 0)) || c.step != time.Minute {
		t.Fatalf("时间参数不对：%v %v %v", c.start, c.end, c.step)
	}

	rec = e.do(admin, queryPath("namespace.cpu.top", "cluster=prod-2"))
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d：%s", rec.Code, rec.Body.String())
	}
	c = e.backend.Calls()[1]
	if c.kind != "instant" || c.clusterID != prod2ID || !strings.Contains(c.expr, `cluster_id="`+prod2ID+`"`) ||
		strings.Contains(c.expr, "$") || !c.at.Equal(testNow) {
		t.Fatalf("即时查询的后端调用不对：%+v", c)
	}
}

// 解析器给出的 ID 不是 DNS 标签时不拼表达式（适配器的缺陷），回 500。
func TestUnusableClusterID(t *testing.T) {
	e := newEnv(t)
	rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=bad-id"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("得到 %d，期望 500", rec.Code)
	}
	if n := len(e.backend.Calls()); n != 0 {
		t.Fatalf("后端不应收到请求，收到 %d 个", n)
	}
}

// 后端失败：一般错误 503 带 Retry-After，超时 504，响应解析不了 502 且不带 Retry-After；错误原文不进
// 响应（决定 OB-13；RFC 0001 §5.5 第 3 点）。
func TestBackendFailures(t *testing.T) {
	t.Run("不可用", func(t *testing.T) {
		e := newEnv(t)
		e.backend.err = errors.New("dial tcp 10.96.0.10:8428: connect: connection refused")
		rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1"))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "10" {
			t.Fatalf("得到 %d、Retry-After=%q，期望 503 与 10", rec.Code, rec.Header().Get("Retry-After"))
		}
		if strings.Contains(rec.Body.String(), "10.96.0.10") {
			t.Fatal("响应泄露了后端的地址")
		}
		checkSecureHeaders(t, rec)
	})
	t.Run("包着截止时间的错误", func(t *testing.T) {
		e := newEnv(t)
		e.backend.err = fmt.Errorf("backend unavailable: %w", context.DeadlineExceeded)
		if rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1")); rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("得到 %d，期望 504", rec.Code)
		}
	})
	t.Run("超时", func(t *testing.T) {
		e := newEnv(t, func(o *Options) { o.Timeout = 20 * time.Millisecond })
		e.backend.block = make(chan struct{})
		defer close(e.backend.block)
		if rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1")); rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("得到 %d，期望 504", rec.Code)
		}
	})
	t.Run("后端不理会截止时间", func(t *testing.T) {
		e := newEnv(t, func(o *Options) { o.Timeout = 20 * time.Millisecond })
		e.backend.block = make(chan struct{})
		e.backend.ignoreDL = true
		go func() { time.Sleep(60 * time.Millisecond); close(e.backend.block) }()
		if rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1")); rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("时限已过的结果不应交出，得到 %d", rec.Code)
		}
	})
	t.Run("后端客户端报告响应解析不了", func(t *testing.T) {
		// 后端客户端（X2.1）自己的哨兵错误由适配器包成 ErrBadResponse；超长的响应在客户端那边本身又包着
		// 它的 ErrBadResponse，这里用两层包装模拟。
		clientBad := errors.New("observability backend returned a malformed response")
		for name, err := range map[string]error{
			"JSON 不合法": fmt.Errorf("%w: %w: invalid character '<' looking for beginning of value", ErrBadResponse, clientBad),
			"响应超长":     fmt.Errorf("%w: %w", ErrBadResponse, fmt.Errorf("%w: response exceeds 33554432 bytes", clientBad)),
			"状态不是成功":   fmt.Errorf("adapter: %w", fmt.Errorf("%w: status \"error\" (bad_data: <script>)", ErrBadResponse)),
		} {
			e := newEnv(t)
			e.backend.err = err
			rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1"))
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("%s：得到 %d，期望 502", name, rec.Code)
			}
			if ra := rec.Header().Get("Retry-After"); ra != "" {
				t.Fatalf("%s：502 不应带 Retry-After，得到 %q", name, ra)
			}
			if st := status(t, rec); st.Reason != reasonBadGateway {
				t.Fatalf("%s：reason 为 %q，期望 %q", name, st.Reason, reasonBadGateway)
			}
			if strings.Contains(rec.Body.String(), "<script>") || strings.Contains(rec.Body.String(), "invalid character") {
				t.Fatalf("%s：响应带出了错误原文：%s", name, rec.Body.String())
			}
			checkSecureHeaders(t, rec)
		}
	})
	t.Run("超时优先于解析失败", func(t *testing.T) {
		e := newEnv(t)
		e.backend.err = fmt.Errorf("%w: %w", ErrBadResponse, context.DeadlineExceeded)
		if rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1")); rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("得到 %d，期望 504", rec.Code)
		}
	})
	t.Run("结果不合预期", func(t *testing.T) {
		for name, res := range map[string]*Result{
			"类型为空":   {},
			"类型不对":   {Type: ResultVector},
			"数值不对":   {Type: ResultMatrix, Series: []Series{{Points: []Point{{TimestampMillis: 1, Value: "<b>1</b>"}}}}},
			"类型是字符串": {Type: "string"},
		} {
			e := newEnv(t)
			e.backend.result = res
			rec := e.do(admin, queryPath("cluster.cpu.usage", "cluster=prod-1"))
			if rec.Code != http.StatusBadGateway || rec.Header().Get("Retry-After") != "" {
				t.Fatalf("%s：得到 %d、Retry-After=%q，期望 502、不带 Retry-After", name, rec.Code, rec.Header().Get("Retry-After"))
			}
			if strings.Contains(rec.Body.String(), "<b>") {
				t.Fatalf("%s：响应带出了后端的内容", name)
			}
		}
	})
}

// 按用户的令牌桶：突发用完后 429，别的用户不受影响，时间过去后恢复；目录不计数。
func TestUserRateLimit(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.UserQPS = 1; o.UserBurst = 3 })
	q := queryPath("cluster.cpu.usage", "cluster=prod-1")
	for i := range 2 {
		if rec := e.do(admin, q); rec.Code != http.StatusOK {
			t.Fatalf("第 %d 个请求：%d", i+1, rec.Code)
		}
	}
	if rec := e.do(admin, Prefix+"access?cluster=prod-1"); rec.Code != http.StatusOK {
		t.Fatalf("access 也取令牌，第 3 个应通过：%d", rec.Code)
	}
	for range 5 {
		if rec := e.do(admin, Prefix+"query"); rec.Code != http.StatusOK {
			t.Fatalf("目录不限流：%d", rec.Code)
		}
	}
	rec := e.do(admin, q)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("突发用完后应 429 带 Retry-After: 1，得到 %d", rec.Code)
	}
	checkSecureHeaders(t, rec)
	// 参数不合要求的请求在限流之前就被拒，不取令牌也不被限流挡住。
	if rec := e.do(admin, queryPath("cluster.cpu.usage", "query=up")); rec.Code != http.StatusBadRequest {
		t.Fatalf("参数不合要求应 400，得到 %d", rec.Code)
	}
	if rec := e.do(alice, q); rec.Code != http.StatusOK {
		t.Fatalf("别的用户不受影响：%d", rec.Code)
	}
	e.clock.Advance(time.Second)
	if rec := e.do(admin, q); rec.Code != http.StatusOK {
		t.Fatalf("一秒后应恢复一个令牌：%d", rec.Code)
	}
	if rec := e.do(admin, q); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("恢复的令牌用完后又应 429：%d", rec.Code)
	}
	if n := e.authz.Calls(); n != 5 {
		t.Fatalf("被限流的请求不做访问检查：期望 5 次访问检查，得到 %d", n)
	}
}

// 全局并发上限：位置占满且等不到时 429，占着的请求照常完成。
func TestConcurrencyLimit(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.Concurrency = 1; o.QueueWait = 20 * time.Millisecond })
	e.backend.entered = make(chan struct{}, 4)
	e.backend.block = make(chan struct{})
	q := queryPath("cluster.cpu.usage", "cluster=prod-1")
	done := make(chan int)
	go func() { done <- e.do(admin, q).Code }()
	<-e.backend.entered

	rec := e.do(alice, q)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("位置占满时应 429，得到 %d", rec.Code)
	}
	close(e.backend.block)
	if code := <-done; code != http.StatusOK {
		t.Fatalf("占着位置的请求应 200，得到 %d", code)
	}
	// 位置还回之后又能查询。
	e.backend.entered = nil
	if rec := e.do(alice, q); rec.Code != http.StatusOK {
		t.Fatalf("位置还回之后应 200，得到 %d", rec.Code)
	}
}

// 后端实现 panic 时并发位置照样还回：net/http 与网关的崩溃恢复接住 panic 后进程照常运行，位置要是
// 漏掉，几次 panic 之后所有查询都会 429。
func TestBackendPanicReleasesSlot(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.Concurrency = 1; o.QueueWait = 20 * time.Millisecond })
	q := queryPath("cluster.cpu.usage", "cluster=prod-1")
	e.backend.panics = "backend bug"
	for i := range 3 {
		func() {
			defer func() {
				if r := recover(); r != "backend bug" {
					t.Fatalf("第 %d 次：期望后端的 panic 原样传出，得到 %v", i+1, r)
				}
			}()
			e.do(admin, q)
		}()
	}
	e.backend.panics = nil
	if rec := e.do(admin, q); rec.Code != http.StatusOK {
		t.Fatalf("后端 panic 之后位置应已还回，得到 %d：%s", rec.Code, rec.Body.String())
	}
}

// 每个 access 与 query 请求写一行 observability.query；拒绝的请求没有集群 ID。
func TestAuditLog(t *testing.T) {
	e := newEnv(t)
	e.do(alice, queryPath("cluster.cpu.usage", "cluster=prod-1"))
	e.do(alice, queryPath("cluster.cpu.usage", "cluster=prod-2"))
	e.do(admin, Prefix+"query")
	var audit []string
	for _, l := range e.logs.Lines() {
		if strings.Contains(l, `"msg"="observability.query"`) {
			audit = append(audit, l)
		}
	}
	if len(audit) != 2 {
		t.Fatalf("期望 2 行审计日志，得到 %d：%v", len(audit), audit)
	}
	for _, want := range []string{`"decision"="allow"`, `"code"=200`, `"clusterID"="` + prod1ID + `"`, `"query"="cluster.cpu.usage"`,
		`"user"="matr:user:alice"`, `"credential"="session"`, `"start"=`, `"step"=30`} {
		if !strings.Contains(audit[0], want) {
			t.Errorf("放行的日志缺 %s：%s", want, audit[0])
		}
	}
	for _, want := range []string{`"decision"="deny:rbac"`, `"code"=403`, `"clusterID"=""`, `"cluster"="prod-2"`} {
		if !strings.Contains(audit[1], want) {
			t.Errorf("拒绝的日志缺 %s：%s", want, audit[1])
		}
	}
	if strings.Contains(audit[1], prod2ID) {
		t.Errorf("拒绝的日志不应解析出集群 ID：%s", audit[1])
	}
}

func TestNewHandlerValidation(t *testing.T) {
	a, r, s, b := &fakeAuthz{}, &fakeResolver{}, &fakeScope{}, &fakeBackend{}
	if _, err := NewHandler(Options{}, nil, r, s, b, logr.Discard()); err == nil {
		t.Error("缺访问检查时应出错")
	}
	if _, err := NewHandler(Options{}, a, nil, s, b, logr.Discard()); err == nil {
		t.Error("缺集群解析时应出错")
	}
	if _, err := NewHandler(Options{}, a, r, nil, b, logr.Discard()); err == nil {
		t.Error("缺凭据范围时应出错")
	}
	if _, err := NewHandler(Options{}, a, r, s, nil, logr.Discard()); err == nil {
		t.Error("缺后端时应出错")
	}
	for _, o := range []Options{
		{Timeout: -1}, {Concurrency: -1}, {UserQPS: -1}, {UserBurst: -1}, {QueueWait: -1}, {Retention: -1}, {Retention: time.Minute},
		// NaN 与 ±Inf 会让令牌桶放行一切（rate.Inf 即不限），按用户的限流不能这样被关掉。
		{UserQPS: math.NaN()}, {UserQPS: math.Inf(1)}, {UserQPS: math.Inf(-1)},
	} {
		if _, err := NewHandler(o, a, r, s, b, logr.Discard()); err == nil {
			t.Errorf("选项 %+v 应出错", o)
		}
	}
	h, err := NewHandler(Options{}, a, r, s, b, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if h.opts.Timeout != DefaultTimeout || h.opts.Concurrency != DefaultConcurrency || h.opts.QueueWait != DefaultQueueWait ||
		h.opts.UserQPS != DefaultUserQPS || h.opts.UserBurst != DefaultUserBurst || h.opts.Retention != DefaultRetention || h.opts.Now == nil {
		t.Fatalf("默认值不对：%+v", h.opts)
	}
}
