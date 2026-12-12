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
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/assertion"
)

// Kind 是查询的类别。
type Kind string

const (
	// KindRange 是区间查询（Prometheus 查询 API 的 query_range），结果是 matrix。
	KindRange Kind = "range"
	// KindInstant 是即时查询（query），结果是 vector。
	KindInstant Kind = "instant"
)

// Unit 是结果数值的单位，控制台按它格式化。
type Unit string

const (
	// UnitCores 是 CPU 核数。
	UnitCores Unit = "cores"
	// UnitBytes 是字节。
	UnitBytes Unit = "bytes"
	// UnitRatio 是 0 到 1 之间的比例。
	UnitRatio Unit = "ratio"
	// UnitCount 是个数。
	UnitCount Unit = "count"
	// UnitSeconds 是秒。
	UnitSeconds Unit = "seconds"
)

const (
	// Placeholder 是表达式里唯一的占位符，代入不可变集群 ID。它只出现在 ClusterIDMatcher 里。
	Placeholder = "$CLUSTER_ID"
	// ClusterIDLabel 是每条序列上标识集群的标签，值是不可变集群 ID，不存集群名（决定 OB-9）。写入时由
	// 网关的写代理盖上，查询时既在表达式里匹配，也作为后端的 extra_label。它从不出现在输出里。
	ClusterIDLabel = "cluster_id"
	// ClusterIDMatcher 是每个指标选择器都带的匹配，见包注释。
	ClusterIDMatcher = ClusterIDLabel + `="` + Placeholder + `"`
)

// 区间查询的默认取值（obs §4.4）：默认看最近 1 小时，最长 7 天，步长至少 30 秒（与采集间隔相同，
// 再细只会得到重复的点）。
const (
	defaultRange = time.Hour
	maxRange     = 7 * 24 * time.Hour
	minStep      = 30 * time.Second

	// 一般查询最多返回的序列数；按节点或按 GPU 设备的查询放宽到 500（一个集群的节点数与 GPU 数
	// 都可能过百，200 会把正常结果截断）。
	maxSeries       = 200
	maxSeriesPerObj = 500
)

// FixedQuery 是一条固定查询。
type FixedQuery struct {
	// ID 是查询的标识，形如 cluster.cpu.usage；控制台与 URL 里都用它。
	ID string
	// Kind 是查询的类别。
	Kind Kind
	// Expr 是 MetricsQL 表达式，只含占位符 Placeholder（见包注释）。
	Expr string
	// Unit 是结果的单位。
	Unit Unit
	// Labels 是输出里保留的标签（白名单，可以为空）：结果里其余标签一律丢掉。
	Labels []string
	// DefaultRange 是区间查询不带 start 时回看的时长；即时查询为零。
	DefaultRange time.Duration
	// MaxRange 是区间查询允许的最长时间跨度，不超过 7 天；即时查询为零。
	MaxRange time.Duration
	// MinStep 是区间查询的最小步长，至少 30 秒；即时查询为零。
	MinStep time.Duration
	// MaxSeries 是输出的序列数上限，多出的截掉，响应里标明 truncated。
	MaxSeries int
}

// c 是表达式里的集群匹配，只为让下面的表读起来短一些。
const c = ClusterIDMatcher

// queries 是 v0.3.0 的目录（obs §4.4 的表）。顺序就是 GET /ext/-/observability/query 列出的顺序。
//
// 指标来源（obs §5.2 的抓取配置）：node_*、pod_* 来自 kubelet 的 /metrics/resource，machine_* 来自
// /metrics/cadvisor，up 由 vmagent 为每个抓取目标生成，DCGM_* 来自带抓取注解的 dcgm-exporter Pod
// （GPU 扩展，计划 §12.2.6 第 3 条）。node 标签由 vmagent 按节点名或 Pod 所在节点打上，namespace 与
// pod 在 kubelet 的序列里本来就有；带注解的 Pod 的同名标签按 honor_labels: false 被改名，不会冒充。
var queries = []FixedQuery{
	rangeQuery("cluster.cpu.usage", UnitCores, maxSeries,
		`sum(rate(node_cpu_usage_seconds_total{`+c+`}[5m]))`),
	instantQuery("cluster.cpu.capacity", UnitCores, maxSeries,
		`sum(max by (node) (machine_cpu_cores{`+c+`}))`),
	rangeQuery("cluster.memory.usage", UnitBytes, maxSeries,
		`sum(node_memory_working_set_bytes{`+c+`})`),
	instantQuery("cluster.memory.capacity", UnitBytes, maxSeries,
		`sum(max by (node) (machine_memory_bytes{`+c+`}))`),
	rangeQuery("cluster.pods.running", UnitCount, maxSeries,
		`count(count by (namespace, pod) (pod_memory_working_set_bytes{`+c+`}))`),
	rangeQuery("node.cpu.usage", UnitCores, maxSeriesPerObj,
		`sum by (node) (rate(node_cpu_usage_seconds_total{`+c+`}[5m]))`, "node"),
	rangeQuery("node.memory.usage", UnitBytes, maxSeriesPerObj,
		`sum by (node) (node_memory_working_set_bytes{`+c+`})`, "node"),
	instantQuery("namespace.cpu.top", UnitCores, maxSeries,
		`topk(10, sum by (namespace) (rate(pod_cpu_usage_seconds_total{`+c+`}[5m])))`, "namespace"),
	instantQuery("namespace.memory.top", UnitBytes, maxSeries,
		`topk(10, sum by (namespace) (pod_memory_working_set_bytes{`+c+`}))`, "namespace"),
	instantQuery("collector.freshness", UnitSeconds, maxSeries,
		`time() - max(timestamp(up{`+c+`}))`),
	instantQuery("collector.targets.down", UnitCount, maxSeries,
		`count by (job) (up{`+c+`} == 0)`, "job"),

	// GPU（决定 OB-10）：先取 dcgm-exporter 4.9 起的名字，没有时回落到旧名字。旧名字里利用率是百分数、
	// 显存是 MiB，回落的一支换算成比例与字节。or 的优先级最低，“a or b / 100”是“a or (b / 100)”。
	instantQuery("cluster.gpu.count", UnitCount, maxSeries,
		`count(DCGM_FI_DEV_GPU_UTIL_RATIO{`+c+`}) or count(DCGM_FI_DEV_GPU_UTIL{`+c+`})`),
	rangeQuery("cluster.gpu.utilization", UnitRatio, maxSeries,
		`avg(DCGM_FI_DEV_GPU_UTIL_RATIO{`+c+`}) or avg(DCGM_FI_DEV_GPU_UTIL{`+c+`}) / 100`),
	rangeQuery("cluster.gpu.memory.used", UnitBytes, maxSeries,
		`sum(DCGM_FI_DEV_FB_USED_BYTES{`+c+`}) or sum(DCGM_FI_DEV_FB_USED{`+c+`}) * 1048576`),
	// 总显存比规格多一支：4.9 起有 _FB_CAPACITY_BYTES，但它是否在采集的计数器清单里由 GPU 扩展的
	// 配置决定；没有它时先用 4.9 的 _FB_USED_BYTES + _FB_FREE_BYTES，再回落到旧名字。
	instantQuery("cluster.gpu.memory.capacity", UnitBytes, maxSeries,
		`sum(DCGM_FI_DEV_FB_CAPACITY_BYTES{`+c+`})`+
			` or sum(DCGM_FI_DEV_FB_USED_BYTES{`+c+`} + DCGM_FI_DEV_FB_FREE_BYTES{`+c+`})`+
			` or sum(DCGM_FI_DEV_FB_USED{`+c+`} + DCGM_FI_DEV_FB_FREE{`+c+`}) * 1048576`),
	instantQuery("gpu.device.utilization", UnitRatio, maxSeriesPerObj,
		`avg by (node, gpu, modelName) (DCGM_FI_DEV_GPU_UTIL_RATIO{`+c+`})`+
			` or avg by (node, gpu, modelName) (DCGM_FI_DEV_GPU_UTIL{`+c+`}) / 100`,
		"node", "gpu", "modelName"),
	instantQuery("gpu.device.memory.used", UnitBytes, maxSeriesPerObj,
		`sum by (node, gpu, modelName) (DCGM_FI_DEV_FB_USED_BYTES{`+c+`})`+
			` or sum by (node, gpu, modelName) (DCGM_FI_DEV_FB_USED{`+c+`}) * 1048576`,
		"node", "gpu", "modelName"),
}

func rangeQuery(id string, unit Unit, series int, expr string, labels ...string) FixedQuery {
	return FixedQuery{
		ID: id, Kind: KindRange, Expr: expr, Unit: unit, Labels: labels,
		DefaultRange: defaultRange, MaxRange: maxRange, MinStep: minStep, MaxSeries: series,
	}
}

func instantQuery(id string, unit Unit, series int, expr string, labels ...string) FixedQuery {
	return FixedQuery{ID: id, Kind: KindInstant, Expr: expr, Unit: unit, Labels: labels, MaxSeries: series}
}

// byID 是按 ID 的索引；表在包初始化后不再变。
var byID = func() map[string]int {
	m := make(map[string]int, len(queries))
	for i, q := range queries {
		m[q.ID] = i
	}
	return m
}()

// All 返回整个目录的副本，顺序固定。改动返回值不影响目录本身。
func All() []FixedQuery {
	out := make([]FixedQuery, len(queries))
	for i, q := range queries {
		out[i] = q.clone()
	}
	return out
}

// Get 按 ID 取一条查询的副本。
func Get(id string) (FixedQuery, bool) {
	i, ok := byID[id]
	if !ok {
		return FixedQuery{}, false
	}
	return queries[i].clone(), true
}

func (q FixedQuery) clone() FixedQuery {
	q.Labels = slices.Clone(q.Labels)
	if q.Labels == nil {
		q.Labels = []string{}
	}
	return q
}

// idPattern 是查询 ID 的形状：小写字母与数字组成的段，至少两段，以点分隔。
var idPattern = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9]+)+$`)

// ValidID 报告 s 是否具备查询 ID 的形状（不管目录里有没有）。网关在路由时用它挡掉形状不对的路径，
// 形状对而目录里没有的，在访问检查之后才回 404（obs §4.5 第 7 步）。
func ValidID(s string) bool {
	return len(s) <= 128 && idPattern.MatchString(s)
}

// clusterIDPattern 是能代入表达式的集群 ID：DNS 标签（与 Cluster 的 spec.clusterID 的校验相同，
// RFC 0002 §4.1）。没有引号、反斜杠、花括号、空白与大写字母，代入后不会跳出带引号的匹配值。
var clusterIDPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// ErrInvalidClusterID 表示集群 ID 不能代入表达式。
var ErrInvalidClusterID = errors.New("observability catalog: invalid cluster ID")

// Render 把集群 ID 代入表达式。ID 必须是 DNS 标签，否则返回 ErrInvalidClusterID；渲染结果里不再有
// 占位符。
func (q FixedQuery) Render(clusterID assertion.ClusterID) (string, error) {
	if !clusterIDPattern.MatchString(string(clusterID)) {
		return "", fmt.Errorf("%w: %q", ErrInvalidClusterID, truncate(string(clusterID), 80))
	}
	if q.Expr == "" || !strings.Contains(q.Expr, ClusterIDMatcher) {
		// 不经目录构造的 FixedQuery（零值或手写的表达式）没有集群匹配，绝不能发给后端。
		return "", fmt.Errorf("observability catalog: query %q has no %s matcher", q.ID, ClusterIDLabel)
	}
	return strings.ReplaceAll(q.Expr, Placeholder, string(clusterID)), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
