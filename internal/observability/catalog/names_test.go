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

package catalog

import (
	"slices"
	"testing"

	"github.com/VictoriaMetrics/metricsql"
)

// parsedMetricNames 用 VictoriaMetrics 的 MetricsQL 解析器取出 e 里每个选择器（含 or 分隔的每一组匹配）
// 的指标名。一组匹配里没有恰好一个等值的 __name__（没写名字、正则名字、不等匹配）时记一条问题：这样的
// 选择器给不出确定的指标名，写入代理的白名单也就放不进它要读的序列。
func parsedMetricNames(e metricsql.Expr) (names, errs []string) {
	metricsql.VisitAll(e, func(x metricsql.Expr) {
		me, ok := x.(*metricsql.MetricExpr)
		if !ok {
			return
		}
		for _, group := range me.LabelFilterss {
			n := 0
			for _, lf := range group {
				if lf.Label != "__name__" {
					continue
				}
				n++
				if lf.IsNegative || lf.IsRegexp || lf.Value == "" {
					errs = append(errs, "指标名不是等值匹配："+string(me.AppendString(nil)))
					continue
				}
				names = append(names, lf.Value)
			}
			if n != 1 {
				errs = append(errs, "选择器没有恰好一个指标名："+string(me.AppendString(nil)))
			}
		}
	})
	return names, errs
}

// TestMetricNames：MetricNames（产品代码里按“名字{…集群匹配…}”取出）与解析器从每条表达式里取出的
// 指标名逐个相同（S15：写入代理按它定白名单，两边不能走样）。
func TestMetricNames(t *testing.T) {
	var want []string
	for _, q := range All() {
		e, err := metricsql.Parse(q.Expr)
		if err != nil {
			t.Fatalf("%s：表达式解析失败：%v", q.ID, err)
		}
		names, errs := parsedMetricNames(e)
		if len(errs) > 0 {
			t.Fatalf("%s：%v", q.ID, errs)
		}
		if got := exprMetricNames(q.Expr); !slices.Equal(got, names) {
			t.Errorf("%s：按正则取出的指标名 %v，解析器取出的 %v", q.ID, got, names)
		}
		want = append(want, names...)
	}
	slices.Sort(want)
	want = slices.Compact(want)
	got := MetricNames()
	if !slices.Equal(got, want) {
		t.Fatalf("MetricNames() = %v\n解析器取出的是 %v", got, want)
	}
	// 采集器的新鲜度与目标状态要 up；GPU 的新旧两代名字都在（决定 OB-10）。
	for _, name := range []string{"up", "node_cpu_usage_seconds_total", "DCGM_FI_DEV_GPU_UTIL_RATIO", "DCGM_FI_DEV_GPU_UTIL"} {
		if !slices.Contains(got, name) {
			t.Errorf("MetricNames() 缺少 %s", name)
		}
	}
	// 返回副本。
	got[0] = "mutated"
	if MetricNames()[0] == "mutated" {
		t.Fatal("MetricNames 返回的切片与包里的共用底层数组")
	}
}

// 上面的核对本身要能抓出取不到名字的写法，否则它通过说明不了什么。
func TestMetricNamesCrossCheckCatchesNamelessSelectors(t *testing.T) {
	const c = ClusterIDMatcher
	cases := map[string]struct {
		expr      string
		wantMatch bool // 正则与解析器取出的名字相同，且解析器没有报问题
	}{
		"普通选择器":       {`sum(rate(node_cpu_usage_seconds_total{` + c + `}[5m]))`, true},
		"带别的匹配":       {`up{job="kubelet",` + c + `}`, true},
		"两支 or":       {`count(a_b{` + c + `}) or count(c_d{` + c + `})`, true},
		"名字写在匹配里":     {`sum({__name__="up",` + c + `})`, false},
		"正则名字":        {`sum({__name__=~"up|other",` + c + `})`, false},
		"一支写在匹配里":     {`up{` + c + `} or {__name__="node_cpu_usage_seconds_total",` + c + `}`, false},
		"匹配里带花括号的字符串": {`up{job="{x}",` + c + `}`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e, err := metricsql.Parse(tc.expr)
			if err != nil {
				t.Fatalf("解析 %q 失败：%v", tc.expr, err)
			}
			names, errs := parsedMetricNames(e)
			match := len(errs) == 0 && slices.Equal(exprMetricNames(tc.expr), names)
			if match != tc.wantMatch {
				t.Fatalf("%q：一致 = %v，期望 %v（正则 %v，解析器 %v，问题 %v）",
					tc.expr, match, tc.wantMatch, exprMetricNames(tc.expr), names, errs)
			}
		})
	}
}
