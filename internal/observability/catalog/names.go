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
	"regexp"
	"slices"
)

// selectorName 匹配表达式里的一个指标选择器，取它的指标名：名字后面紧跟花括号，花括号里有集群匹配。
// 目录的每个选择器都恰好带一个 cluster_id="$CLUSTER_ID"（catalog_test.go 用 MetricsQL 解析器检查），
// 所以“名字{…集群匹配…}”就是表达式里全部的选择器。不在花括号前写名字的选择器（{__name__="…"}、正则
// 名字）这里取不到：catalog_test.go 拿解析器得到的指标名与 MetricNames 逐个核对，表里出现这种写法时
// 测试失败，而不是让写入代理悄悄丢掉它要读的序列。
var selectorName = regexp.MustCompile(`([a-zA-Z_:][a-zA-Z0-9_:]*)\{[^{}]*` + regexp.QuoteMeta(ClusterIDMatcher) + `[^{}]*\}`)

// metricNames 是目录引用的全部指标名，按字典序、去重；表在包初始化后不再变。
var metricNames = func() []string {
	var names []string
	for _, q := range queries {
		names = append(names, exprMetricNames(q.Expr)...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}()

// exprMetricNames 按出现的顺序返回 expr 里带集群匹配的选择器的指标名（可能重复）。
func exprMetricNames(expr string) []string {
	var names []string
	for _, m := range selectorName.FindAllStringSubmatch(expr, -1) {
		names = append(names, m[1])
	}
	return names
}

// MetricNames 返回目录里的表达式引用的全部指标名（副本，按字典序）。
//
// 写入代理按它定指标名的白名单（再加上 up，S15）：目录之外的指标没有任何查询会读到（阶段一不接受用户
// 的 PromQL，决定 OB-4），写进共享的后端只会占它的序列预算。白名单从这里推出来，目录增删查询时两边
// 不会走样。
func MetricNames() []string { return slices.Clone(metricNames) }
