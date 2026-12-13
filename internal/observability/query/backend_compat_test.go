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

package query_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/observability/backend"
	"matrspace.com/matrspace/internal/observability/catalog"
	"matrspace.com/matrspace/internal/observability/query"
)

// 批次 1 整合的跨项核对：查询处理器（X2.2）按 XK14 只依赖自己的适配类型，组装代码（X2.5）把后端客户端
// （X2.1）的结果逐字段转换过来。下面的适配器能编译，说明方法签名对得上；反射比对说明结果类型的字段一一
// 相同，组装时不会悄悄丢字段。

type backendAdapter struct{ c *backend.Client }

var _ query.Backend = backendAdapter{}

func (a backendAdapter) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration, clusterID string) (*query.Result, error) {
	r, err := a.c.QueryRange(ctx, expr, start, end, step, clusterID)
	return convertResult(r), err
}

func (a backendAdapter) Query(ctx context.Context, expr string, at time.Time, clusterID string) (*query.Result, error) {
	r, err := a.c.Query(ctx, expr, at, clusterID)
	return convertResult(r), err
}

func convertResult(r *backend.Result) *query.Result {
	if r == nil {
		return nil
	}
	out := &query.Result{Type: r.Type, Warnings: r.Warnings, Series: make([]query.Series, 0, len(r.Series))}
	for _, s := range r.Series {
		qs := query.Series{Metric: s.Metric, Points: make([]query.Point, 0, len(s.Points))}
		for _, p := range s.Points {
			qs.Points = append(qs.Points, query.Point(p))
		}
		out.Series = append(out.Series, qs)
	}
	return out
}

// fieldShape 返回结构体的字段名与类型（嵌套的本包类型只比名字）。
func fieldShape(t reflect.Type) []string {
	var out []string
	for i := range t.NumField() {
		f := t.Field(i)
		out = append(out, f.Name+" "+f.Type.Kind().String()+" "+f.Type.Name())
	}
	return out
}

func TestBackendResultShapeMatches(t *testing.T) {
	for _, tc := range []struct{ ours, theirs any }{
		{query.Result{}, backend.Result{}},
		{query.Series{}, backend.Series{}},
		{query.Point{}, backend.Point{}},
	} {
		ours, theirs := reflect.TypeOf(tc.ours), reflect.TypeOf(tc.theirs)
		if a, b := fieldShape(ours), fieldShape(theirs); !reflect.DeepEqual(a, b) {
			t.Errorf("%s has fields %v, %s has %v", ours, a, theirs, b)
		}
	}
	for _, tc := range []struct{ ours, theirs string }{
		{query.ResultMatrix, backend.ResultMatrix},
		{query.ResultVector, backend.ResultVector},
		{query.ResultScalar, backend.ResultScalar},
		// 目录里匹配的标签与写入时盖上、查询时作 extra_label 的标签是同一个（决定 OB-9）。
		{catalog.ClusterIDLabel, backend.ClusterIDLabel},
	} {
		if tc.ours != tc.theirs {
			t.Errorf("%q here, %q in internal/observability/backend", tc.ours, tc.theirs)
		}
	}
	got := convertResult(&backend.Result{Type: backend.ResultVector, Warnings: []string{"w"},
		Series: []backend.Series{{Metric: map[string]string{"node": "n1"}, Points: []backend.Point{{TimestampMillis: 1, Value: "2"}}}}})
	want := &query.Result{Type: query.ResultVector, Warnings: []string{"w"},
		Series: []query.Series{{Metric: map[string]string{"node": "n1"}, Points: []query.Point{{TimestampMillis: 1, Value: "2"}}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("converted %+v, want %+v", got, want)
	}
}
