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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/observability/catalog"
)

// FuzzServeHTTP 对任意路径后缀与查询串核对处理器的不变式：
//   - 不 panic，状态码在预期的集合里，响应带安全头、是合法 JSON；
//   - 后端只在“有权的调用者、目录里的查询、解析出的集群”时被调用，表达式里的集群匹配与 extra_label 的
//     参数都是那个集群的 ID，没有残留的占位符；
//   - 对 prod-2 无权的 alice 永远到不了后端。
func FuzzServeHTTP(f *testing.F) {
	seeds := []struct {
		suffix, raw string
		asAlice     bool
	}{
		{"query", "", false},
		{"access", "cluster=prod-1", true},
		{"query/cluster.cpu.usage", "cluster=prod-1", false},
		{"query/cluster.cpu.usage", "cluster=prod-2", true},
		{"query/node.memory.usage", "cluster=prod-1&start=1765350000&end=1765357200&step=60", true},
		{"query/namespace.memory.top", "cluster=prod-2&time=1765357000", false},
		{"query/cluster.cpu.usage", "cluster=prod-1&query=up", false},
		{"query/cluster.cpu.usage", "cluster=prod-1&cluster=prod-2", false},
		{"query/cluster.cpu.usage", `cluster=x%22%7D+or+up%7Bcluster_id%3D%22y`, false},
		{"query/../access", "cluster=prod-1", false},
		{"query/%2e%2e/access", "cluster=prod-1", false},
		{"api/v1/query", "query=up", false},
		{"query/cluster.gpu.count", "cluster=ghost", false},
		{"query/cluster.gpu.count", "cluster=conflict", true},
		{"query/gpu.device.utilization", "cluster=prod-1&time=0", false},
		{"query/cluster.cpu.usage", "cluster=prod-1;x", false},
	}
	for _, s := range seeds {
		f.Add(s.suffix, s.raw, s.asAlice)
	}
	allowedCodes := map[int]bool{200: true, 400: true, 403: true, 404: true, 409: true, 429: true, 500: true, 502: true, 503: true}
	f.Fuzz(func(t *testing.T, suffix, raw string, asAlice bool) {
		u, err := url.Parse("http://gateway.test" + Prefix + suffix)
		if err != nil {
			return
		}
		u.RawQuery = raw
		e := newEnv(t, func(o *Options) { o.UserBurst = 1000 })
		who := admin
		if asAlice {
			who = alice
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL = u
		req.RequestURI = u.RequestURI()
		req.Header.Set("X-Test-User", who)
		rec := httptest.NewRecorder()
		e.console.ServeHTTP(rec, req)

		if !allowedCodes[rec.Code] {
			t.Fatalf("意外的状态码 %d：%s?%s", rec.Code, suffix, raw)
		}
		checkSecureHeaders(t, rec)
		if !json.Valid(rec.Body.Bytes()) {
			t.Fatalf("响应不是合法 JSON：%q", rec.Body.String())
		}
		calls := e.backend.Calls()
		if len(calls) == 0 {
			return
		}
		if len(calls) != 1 {
			t.Fatalf("一个请求至多调用一次后端，调用了 %d 次", len(calls))
		}
		rt, qid := route(u)
		q, ok := catalog.Get(qid)
		if rt != routeQuery || !ok {
			t.Fatalf("不是目录里的查询却调用了后端：%s", suffix)
		}
		cluster := u.Query().Get("cluster")
		wantID := map[string]string{"prod-1": prod1ID, "prod-2": prod2ID}[cluster]
		if wantID == "" {
			t.Fatalf("集群 %q 没有解析出 ID 却调用了后端", cluster)
		}
		if asAlice && cluster != "prod-1" {
			t.Fatalf("alice 对 %q 无权却调用了后端", cluster)
		}
		c := calls[0]
		want, _ := q.Render(assertion.ClusterID(wantID))
		if c.clusterID != wantID || c.expr != want || strings.Contains(c.expr, "$") {
			t.Fatalf("后端调用不对：%+v", c)
		}
	})
}
