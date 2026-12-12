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
	"errors"
	"fmt"
	"strconv"
	"strings"

	"matrspace.com/matrspace/internal/observability/catalog"
)

// 响应的格式（obs §4.5 “Wire formats”）。字节一律由 encoding/json 从下面的结构体生成，后端的字节从
// 不原样写回（硬约束 5；RFC 0001 §5.5 第 3 点）。控制台（X2.10）按这些字段解析，改字段名要同时改它。

// APIVersion 是三种响应共用的 apiVersion。observability.matrspace.com 是平台保留的虚拟资源组，没有
// CRD（RFC 0001 §11.3），这里只借它的名字标明格式。
const APIVersion = "observability.matrspace.com/v1alpha1"

// Kind 的取值。
const (
	KindQueryCatalog = "QueryCatalog"
	KindAccessReview = "AccessReview"
	KindQueryResult  = "QueryResult"
)

// maxLabelValueBytes 是输出里标签值的上限（Kubernetes 名字的上限）。
const maxLabelValueBytes = 253

// QueryCatalog 是 GET /ext/-/observability/query 的响应。
type QueryCatalog struct {
	APIVersion string             `json:"apiVersion"`
	Kind       string             `json:"kind"`
	Items      []QueryCatalogItem `json:"items"`
}

// QueryCatalogItem 是目录里的一条查询。区间字段只对区间查询给出。
type QueryCatalogItem struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Unit         string   `json:"unit"`
	Labels       []string `json:"labels"`
	DefaultRange string   `json:"defaultRange,omitempty"`
	MaxRange     string   `json:"maxRange,omitempty"`
	MinStep      string   `json:"minStep,omitempty"`
}

// AccessReview 是 GET /ext/-/observability/access 的响应。
type AccessReview struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Cluster    string `json:"cluster"`
	Allowed    bool   `json:"allowed"`
}

// QueryResult 是 GET /ext/-/observability/query/{id} 的响应。区间查询给出 start、end、step（Unix 秒与
// 秒），即时查询给出 time。
type QueryResult struct {
	APIVersion string        `json:"apiVersion"`
	Kind       string        `json:"kind"`
	Query      string        `json:"query"`
	Cluster    string        `json:"cluster"`
	Unit       string        `json:"unit"`
	ResultType string        `json:"resultType"`
	Start      *int64        `json:"start,omitempty"`
	End        *int64        `json:"end,omitempty"`
	Step       *int64        `json:"step,omitempty"`
	Time       *int64        `json:"time,omitempty"`
	Series     []QuerySeries `json:"series"`
	Truncated  bool          `json:"truncated"`
	Warnings   []string      `json:"warnings"`
}

// QuerySeries 是一条序列：只含目录列出的标签，点按后端的顺序。
type QuerySeries struct {
	Labels map[string]string `json:"labels"`
	Points []QueryPoint      `json:"points"`
}

// QueryPoint 序列化为 [时间戳, "数值"]：时间戳是 Unix 秒（JSON 数，可带毫秒），数值是字符串，NaN、
// +Inf、-Inf 原样保留（JSON 没有这几个数）。
type QueryPoint struct {
	TimestampMillis int64
	Value           string
}

// MarshalJSON 实现 json.Marshaler。
func (p QueryPoint) MarshalJSON() ([]byte, error) {
	ts := strconv.FormatFloat(float64(p.TimestampMillis)/1000, 'f', -1, 64)
	return json.Marshal([2]any{json.Number(ts), p.Value})
}

func newCatalog() QueryCatalog {
	all := catalog.All()
	items := make([]QueryCatalogItem, 0, len(all))
	for _, q := range all {
		it := QueryCatalogItem{ID: q.ID, Kind: string(q.Kind), Unit: string(q.Unit), Labels: q.Labels}
		if q.Kind == catalog.KindRange {
			it.DefaultRange = formatDuration(q.DefaultRange)
			it.MaxRange = formatDuration(q.MaxRange)
			it.MinStep = formatDuration(q.MinStep)
		}
		items = append(items, it)
	}
	return QueryCatalog{APIVersion: APIVersion, Kind: KindQueryCatalog, Items: items}
}

// errBadResponse 表示后端的结果不合预期（类型不对、数值解析不了）；处理器回 502（RFC 0001 §5.5 第 3 点
// “解析失败返回 502”）。
var errBadResponse = errors.New("unexpected metrics backend response")

// convert 把后端结果重新组装成 QueryResult 的 series、truncated 与 warnings。
//
//   - 区间查询要 matrix；即时查询要 vector（scalar 当作一条没有标签的序列），每条序列恰好一个点；
//   - 序列多于 MaxSeries 时截掉，区间查询每条序列的点多于按步长能有的个数时也截掉，都标 truncated；
//   - 标签只留目录列出的，cluster_id 与 __ 开头的标签无论如何不留；
//   - 数值经 strconv.ParseFloat 解析后用 FormatFloat(v, 'g', -1, 64) 重新格式化。
func convert(q catalog.FixedQuery, w window, res *Result) (series []QuerySeries, resultType string, truncated bool, warnings []string, err error) {
	if res == nil {
		return nil, "", false, nil, fmt.Errorf("%w: empty result", errBadResponse)
	}
	maxPoints := 1
	switch {
	case q.Kind == catalog.KindRange && res.Type == ResultMatrix:
		resultType = ResultMatrix
		maxPoints = int(w.end.Sub(w.start)/w.step) + 2 // 两端各算一个点，另留一个余量
	case q.Kind == catalog.KindInstant && (res.Type == ResultVector || res.Type == ResultScalar):
		resultType = ResultVector
	default:
		return nil, "", false, nil, fmt.Errorf("%w: result type %q for a %s query", errBadResponse, clip(res.Type, 32), q.Kind)
	}

	in := res.Series
	if len(in) > q.MaxSeries {
		in, truncated = in[:q.MaxSeries], true
	}
	series = make([]QuerySeries, 0, len(in))
	for _, s := range in {
		if resultType == ResultVector && len(s.Points) != 1 {
			return nil, "", false, nil, fmt.Errorf("%w: a vector sample has %d points", errBadResponse, len(s.Points))
		}
		pts := s.Points
		if len(pts) > maxPoints {
			pts, truncated = pts[:maxPoints], true
		}
		out := QuerySeries{Labels: make(map[string]string, len(q.Labels)), Points: make([]QueryPoint, 0, len(pts))}
		for _, l := range q.Labels {
			if l == catalog.ClusterIDLabel || strings.HasPrefix(l, "__") {
				continue
			}
			if v, ok := s.Metric[l]; ok {
				out.Labels[l] = clip(v, maxLabelValueBytes)
			}
		}
		for _, p := range pts {
			// 超出 float64 范围的数（ErrRange）取 ParseFloat 给出的 ±Inf 或 0，与后端自己的解析一致。
			v, perr := strconv.ParseFloat(p.Value, 64)
			if perr != nil && !errors.Is(perr, strconv.ErrRange) {
				return nil, "", false, nil, fmt.Errorf("%w: sample value %q", errBadResponse, clip(p.Value, 32))
			}
			out.Points = append(out.Points, QueryPoint{TimestampMillis: p.TimestampMillis, Value: strconv.FormatFloat(v, 'g', -1, 64)})
		}
		series = append(series, out)
	}

	// 后端警告的原文不转交：它可能带着渲染后的表达式与后端的参数名，调用者用不上，也不该看到后端的
	// 内部细节。只给一条固定的提示，原文由处理器记进日志。
	warnings = []string{}
	if len(res.Warnings) > 0 {
		warnings = append(warnings, WarningBackend)
	}
	if truncated {
		warnings = append(warnings, WarningTruncated)
	}
	return series, resultType, truncated, warnings, nil
}

// 响应里可能出现的警告（固定文本）。
const (
	WarningBackend   = "the metrics backend reported warnings; the result may be incomplete"
	WarningTruncated = "the result was truncated to the query's series and point limits"
)
