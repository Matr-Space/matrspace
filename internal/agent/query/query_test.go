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
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNoopHandlerNotImplemented(t *testing.T) {
	var m Module = Noop{}
	if m.Name() != Name {
		t.Fatalf("Name() = %q，期望 %q", m.Name(), Name)
	}
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/query/v1/core/v1/pods", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("空实现应返回 501，得到 %d", rec.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start 返回错误：%v", err)
	}
}

// TestQueryMatchesClusters 是硬约束 4 的差分测试占位（RFC 0001 §5.4“测试”）。
func TestQueryMatchesClusters(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.4)：随机生成 RBAC 与用户，比较 /query 与 /clusters 的结果（单命名空间一致；" +
		"跨命名空间不多给、不少给；回落时 /clusters 至少允许一种带名字或选择器的请求），待查询下推实现")
}
