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

package write

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
	"k8s.io/apimachinery/pkg/util/validation"

	"matrspace.com/matrspace/internal/observability/backend"
)

// Prometheus 远程写入 1.0 报文（prompb）里用到的字段号。只认这些字段：其余字段（含元数据）一律
// 丢掉，不转给后端。
const (
	// WriteRequest.timeseries。WriteRequest 的另一个字段 metadata（3）丢弃：后端不需要，且带客户端
	// 自报的说明文字。
	fieldWriteRequestTimeseries = 1

	fieldTimeSeriesLabels     = 1 // TimeSeries.labels
	fieldTimeSeriesSamples    = 2 // TimeSeries.samples，原样复制
	fieldTimeSeriesExemplars  = 3 // TimeSeries.exemplars，原样复制
	fieldTimeSeriesHistograms = 4 // TimeSeries.histograms，原样复制

	fieldLabelName  = 1 // Label.name
	fieldLabelValue = 2 // Label.value
)

const (
	// MaxLabelBytes 是标签名与标签值的上限（4 KiB）。超过的序列整条丢掉，不截断：截断会把不同的
	// 序列合成一条。
	MaxLabelBytes = 4 << 10
	// MaxLabelsPerSeries 是改写后一条序列的标签数上限（含 __name__ 与 cluster_id），与
	// VictoriaMetrics -maxLabelsPerTimeseries 的默认值 40 相同。超过的序列整条丢掉，而不是交给后端
	// 去丢“多余的”标签：后端按顺序丢时可能丢的正是 cluster_id。
	MaxLabelsPerSeries = 40
)

// ReservedLabels 是客户端不能自己写的标签：集群与租户的身份由网关决定（总体设计 4.1“覆盖写入集群
// 标签，丢弃客户端自带的同名标签”），也不让客户端借 VictoriaMetrics 集群版的租户标签换租户。
// 除了这些，所有以 "__" 开头的标签（__name__ 除外）也是保留的。
var ReservedLabels = []string{
	backend.ClusterIDLabel, "cluster", "cluster_name",
	"tenant", "tenant_id", "workspace", "project",
	"__tenant_id__", "vm_account_id", "vm_project_id",
}

const metricNameLabel = "__name__"

// IsReserved 报告 name 是不是保留标签。
func IsReserved(name string) bool { return isReserved([]byte(name)) }

// isReserved 是 IsReserved 的字节版本；与字符串的比较不分配内存。
func isReserved(name []byte) bool {
	if len(name) >= 2 && name[0] == '_' && name[1] == '_' {
		return string(name) != metricNameLabel
	}
	for _, r := range ReservedLabels {
		if string(name) == r {
			return true
		}
	}
	return false
}

// DropReason 是整条序列被丢掉的原因。
type DropReason int

const (
	// DropMissingName：没有 __name__ 或它的值为空。
	DropMissingName DropReason = iota
	// DropInvalidLabelName：标签名不合 ^[a-zA-Z_][a-zA-Z0-9_]*$ 或超过 4 KiB。
	DropInvalidLabelName
	// DropInvalidLabelValue：标签值不是 UTF-8 或超过 4 KiB。
	DropInvalidLabelValue
	// DropDuplicateLabel：同一个标签名出现两次（含两个 __name__）。
	DropDuplicateLabel
	// DropTooManyLabels：改写后超过 MaxLabelsPerSeries 个标签。
	DropTooManyLabels
	// DropNotInCatalog：指标名不在白名单里（固定查询目录引用的指标名加 up，见 AllowedMetricNames）。
	// 只有写入代理按白名单筛（S15），导出的 Rewrite 不筛。
	DropNotInCatalog
	// DropCardinality：本集群这个小时窗口或天窗口的序列预算、或所有集群合计的序列上限用完了，这是
	// 一条新序列（见 Limits.MaxClusterSeriesPerHour、Limits.MaxClusterSeriesPerDay 与
	// Limits.MaxTrackedSeries；S15）。只有写入代理会这样丢。
	DropCardinality
	// DropSeriesTooLarge：改写后标签部分超过 MaxSeriesLabelBytes（S15）。只有写入代理会这样丢，导出的
	// Rewrite 只按每个标签 4 KiB 查。
	DropSeriesTooLarge

	// NumDropReasons 是原因的个数。
	NumDropReasons
)

// String 返回指标 matr_observability_write_dropped_total 的 reason 标签值。
func (r DropReason) String() string {
	switch r {
	case DropMissingName:
		return "missing_name"
	case DropInvalidLabelName:
		return "invalid_label_name"
	case DropInvalidLabelValue:
		return "invalid_label_value"
	case DropDuplicateLabel:
		return "duplicate_label"
	case DropTooManyLabels:
		return "too_many_labels"
	case DropNotInCatalog:
		return "not_in_catalog"
	case DropCardinality:
		return "cardinality"
	case DropSeriesTooLarge:
		return "series_too_large"
	}
	return "unknown"
}

// Stats 是一次改写的计数。
type Stats struct {
	// In 是请求里的序列数。
	In int
	// Series 是改写后留下的序列数。
	Series int
	// Relabeled 是带了保留标签（已删去）的序列数，含因别的原因被丢掉的序列。它不为 0 说明客户端
	// 在冒充别的集群或租户，或者采集配置写错了。
	Relabeled int
	// Dropped 按原因计数被丢掉的序列。
	Dropped [NumDropReasons]int
}

// DroppedTotal 返回被丢掉的序列总数。
func (s Stats) DroppedTotal() int {
	n := 0
	for _, d := range s.Dropped {
		n += d
	}
	return n
}

var (
	// ErrMalformed 表示报文不是合法的远程写入 1.0 WriteRequest。
	ErrMalformed = errors.New("malformed remote-write request")
	// ErrTooManySeries 表示请求里的序列数超过上限。
	ErrTooManySeries = errors.New("too many series in one remote-write request")
)

// Rewrite 改写一个未压缩的远程写入 1.0 WriteRequest，是纯函数：
//
//   - 每条序列删掉保留标签（ReservedLabels 与 "__" 开头的，__name__ 除外）与值为空的标签（Prometheus
//     里值为空的标签等于没有），追加 cluster_id=<clusterID>，按标签名排序；
//   - 缺 __name__、标签名或值不合法、标签名重复、标签过多的序列整条丢掉，计入 st.Dropped；
//   - 样本、exemplar 与原生直方图逐字节复制，不解码；
//   - 元数据（字段 3）与不认识的字段丢掉。
//
// clusterID 必须是合法的集群 ID（DNS 标签，同 Cluster 的 spec.clusterID）。maxSeries > 0 时，请求里
// 的序列数超过它就返回 ErrTooManySeries，这在分配输出之前就查出来。报文不合法时返回 ErrMalformed。
// 输出里每条序列恰好有一个 cluster_id，值就是 clusterID；对输出再调一次 Rewrite 得到相同的字节。
//
// Rewrite 只改写标签，不按策略筛：写入代理另外只留指标名在白名单里、标签部分不超过
// MaxSeriesLabelBytes 的序列（DropNotInCatalog、DropSeriesTooLarge），再按每集群的序列预算筛
// （DropCardinality），见 Proxy.write（S15）。
//
// 内存：输出只分配一次，大小是 outputBound 算出的上限（输入长度加每条可能留下的序列至多变长的
// 字节数），改写过程中不再扩容；另外只有至多 MaxLabelsPerSeries 个标签的切片头。写入代理按这个上限
// 预留内存（proxy.go）。
func Rewrite(uncompressed []byte, clusterID string, maxSeries int) ([]byte, Stats, error) {
	if err := validClusterID(clusterID); err != nil {
		return nil, Stats{}, err
	}
	in, growable, err := countSeries(uncompressed, maxSeries)
	if err != nil {
		return nil, Stats{In: in}, err
	}
	return rewrite(uncompressed, clusterID, make([]byte, 0, outputBound(len(uncompressed), growable, clusterID)), nil)
}

// validClusterID 检查集群 ID 是 DNS 标签（同 Cluster 的 spec.clusterID）。
func validClusterID(id string) error {
	if errs := validation.IsDNS1123Label(id); len(errs) > 0 {
		return fmt.Errorf("invalid cluster ID %q: %s", id, strings.Join(errs, "; "))
	}
	return nil
}

// minKeptSeriesBytes 是一条能留下的序列的负载下限：它至少有一个 __name__ 标签，值不为空，编码后是
// 标签字段头 2 字节、名字字段 2+8 字节、值字段至少 2+1 字节。更短的序列一定被丢掉，不会变长。
const minKeptSeriesBytes = 2 + (2 + len(metricNameLabel)) + (2 + 1)

// countSeries 只走一遍 WriteRequest 的顶层字段，不分配内存：数出序列数 in（超过 maxSeries 时返回
// ErrTooManySeries）与负载不短于 minKeptSeriesBytes、可能留下的序列数 growable。顶层不合法时返回
// ErrMalformed；序列内部留给 rewrite 检查。
func countSeries(b []byte, maxSeries int) (in, growable int, err error) {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return in, growable, fmt.Errorf("%w: %w", ErrMalformed, protowire.ParseError(n))
		}
		b = b[n:]
		if num != fieldWriteRequestTimeseries {
			// 元数据（字段 3）与不认识的字段：跳过（仍要能解析，否则整个报文不合法）。
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return in, growable, fmt.Errorf("%w: field %d: %w", ErrMalformed, num, protowire.ParseError(m))
			}
			b = b[m:]
			continue
		}
		if typ != protowire.BytesType {
			return in, growable, fmt.Errorf("%w: timeseries has wire type %d", ErrMalformed, typ)
		}
		ts, m := protowire.ConsumeBytes(b)
		if m < 0 {
			return in, growable, fmt.Errorf("%w: timeseries: %w", ErrMalformed, protowire.ParseError(m))
		}
		b = b[m:]
		in++
		if maxSeries > 0 && in > maxSeries {
			return in, growable, fmt.Errorf("%w: more than %d", ErrTooManySeries, maxSeries)
		}
		if len(ts) >= minKeptSeriesBytes {
			growable++
		}
	}
	return in, growable, nil
}

// seriesGrowth 是改写让一条序列至多变长的字节数：多一个 cluster_id 标签字段，序列的长度前缀至多多
// 一个字节（变长不到 128 字节，而能留下的序列负载至少 minKeptSeriesBytes 字节）。别的部分不会变长：
// 标签只重新编码名字与值，长度用最短的 varint；样本等字段逐字节复制；删掉的标签与字段只会变短。
func seriesGrowth(clusterID string) int {
	l := label{name: []byte(backend.ClusterIDLabel), value: []byte(clusterID)}
	return protowire.SizeTag(fieldTimeSeriesLabels) + protowire.SizeBytes(labelSize(l)) + 1
}

// outputBound 是改写输出的长度上限：n 是输入长度，growable 是 countSeries 数出的可能留下的序列数。
func outputBound(n, growable int, clusterID string) int {
	return n + growable*seriesGrowth(clusterID)
}

// rewrite 是 Rewrite 的主体：clusterID 已检查过，out 是按 outputBound 预先分配的空切片。policy 不为
// nil 时另按它筛（写入代理用，见 proxyPolicy；Rewrite 传 nil）。
func rewrite(uncompressed []byte, clusterID string, out []byte, policy *proxyPolicy) ([]byte, Stats, error) {
	var st Stats
	rw := rewriter{
		clusterID: label{name: []byte(backend.ClusterIDLabel), value: []byte(clusterID)},
		policy:    policy,
		// 至多记 MaxLabelsPerSeries 个，再插一个 cluster_id：一次分配，之后不扩容。
		kept: make([]label, 0, MaxLabelsPerSeries+1),
	}
	b := uncompressed
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, st, fmt.Errorf("%w: %w", ErrMalformed, protowire.ParseError(n))
		}
		b = b[n:]
		if num != fieldWriteRequestTimeseries {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return nil, st, fmt.Errorf("%w: field %d: %w", ErrMalformed, num, protowire.ParseError(m))
			}
			b = b[m:]
			continue
		}
		if typ != protowire.BytesType {
			return nil, st, fmt.Errorf("%w: timeseries has wire type %d", ErrMalformed, typ)
		}
		ts, m := protowire.ConsumeBytes(b)
		if m < 0 {
			return nil, st, fmt.Errorf("%w: timeseries: %w", ErrMalformed, protowire.ParseError(m))
		}
		b = b[m:]
		st.In++
		var err error
		if out, err = rw.appendSeries(out, ts, &st); err != nil {
			return nil, st, err
		}
	}
	return out, st, nil
}

type label struct{ name, value []byte }

// rewriter 在序列之间复用切片，免得每条序列都分配。
type rewriter struct {
	clusterID label
	// policy 不为 nil 时是写入代理另加的筛选。
	policy *proxyPolicy
	kept   []label
}

// seriesFlags 是解析一条序列时顺带做的检查，按标签逐个累计。
type seriesFlags struct {
	relabeled    bool // 有保留标签（已删去）
	hasName      bool // 有值不为空的 __name__
	invalidName  bool // 有不合法的标签名
	invalidValue bool // 有不合法的标签值
	tooMany      bool // 留下的标签超过 MaxLabelsPerSeries，后面的没有记下
	unlisted     bool // 有 __name__ 的值不在白名单里（只在 policy 不为 nil 时查）
}

// appendSeries 解析一条 TimeSeries，改写后追加到 out；序列被丢掉时 out 不变。
//
// 第一遍只为留下的标签记切片头，至多 MaxLabelsPerSeries 个：保留标签与值为空的标签当场跳过，超出
// 上限的不再记（这条序列反正要丢）。样本、exemplar、直方图只累计长度，第二遍直接从 ts 复制。这样
// 解析用的内存随标签数上限而不是随报文里的字段数增长：几个字节一个的空标签或空样本不会被放大成
// 每个几十字节的切片头。
func (rw *rewriter) appendSeries(out, ts []byte, st *Stats) ([]byte, error) {
	rw.kept = rw.kept[:0]
	var f seriesFlags
	rawSize := 0
	for b := ts; len(b) > 0; {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return out, fmt.Errorf("%w: timeseries: %w", ErrMalformed, protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case fieldTimeSeriesLabels, fieldTimeSeriesSamples, fieldTimeSeriesExemplars, fieldTimeSeriesHistograms:
			if typ != protowire.BytesType {
				return out, fmt.Errorf("%w: timeseries field %d has wire type %d", ErrMalformed, num, typ)
			}
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out, fmt.Errorf("%w: timeseries field %d: %w", ErrMalformed, num, protowire.ParseError(m))
			}
			b = b[m:]
			if num != fieldTimeSeriesLabels {
				// 样本、exemplar、直方图：连同字段头逐字节留下，第二遍复制。
				rawSize += n + m
				continue
			}
			l, err := parseLabel(v)
			if err != nil {
				return out, err
			}
			rw.observe(l, &f)
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return out, fmt.Errorf("%w: timeseries field %d: %w", ErrMalformed, num, protowire.ParseError(m))
			}
			b = b[m:]
		}
	}

	if f.relabeled {
		st.Relabeled++
	}
	if reason, ok := rw.check(f); !ok {
		st.Dropped[reason]++
		return out, nil
	}
	// kept 已按名字排好序且不含 cluster_id，插到它该在的位置。
	i, _ := slices.BinarySearchFunc(rw.kept, rw.clusterID, compareLabels)
	rw.kept = slices.Insert(rw.kept, i, rw.clusterID)

	labelsSize := 0
	for _, l := range rw.kept {
		labelsSize += protowire.SizeTag(fieldTimeSeriesLabels) + protowire.SizeBytes(labelSize(l))
	}
	// 写入代理的标签字节数上限（S15）：量的正是下面写出的标签部分，也就是 nextSeries 取出的那一段。
	if rw.policy != nil && labelsSize > rw.policy.maxLabelBytes {
		st.Dropped[DropSeriesTooLarge]++
		return out, nil
	}
	size := rawSize + labelsSize
	out = protowire.AppendTag(out, fieldWriteRequestTimeseries, protowire.BytesType)
	out = protowire.AppendVarint(out, uint64(size))
	for _, l := range rw.kept {
		out = protowire.AppendTag(out, fieldTimeSeriesLabels, protowire.BytesType)
		out = protowire.AppendVarint(out, uint64(labelSize(l)))
		out = protowire.AppendTag(out, fieldLabelName, protowire.BytesType)
		out = protowire.AppendBytes(out, l.name)
		out = protowire.AppendTag(out, fieldLabelValue, protowire.BytesType)
		out = protowire.AppendBytes(out, l.value)
	}
	// 第二遍：按原来的顺序复制样本、exemplar、直方图。第一遍已确认每个字段都能解析。
	for b := ts; len(b) > 0; {
		num, typ, n := protowire.ConsumeTag(b)
		m := protowire.ConsumeFieldValue(num, typ, b[n:])
		switch num {
		case fieldTimeSeriesSamples, fieldTimeSeriesExemplars, fieldTimeSeriesHistograms:
			out = append(out, b[:n+m]...)
		}
		b = b[n+m:]
	}
	st.Series++
	return out, nil
}

// observe 处理一个解析出来的标签：保留标签与值为空的标签跳过，其余的做逐个能做的检查，并在
// MaxLabelsPerSeries 之内记下。
func (rw *rewriter) observe(l label, f *seriesFlags) {
	switch {
	case isReserved(l.name):
		f.relabeled = true
		return
	case len(l.value) == 0:
		return
	}
	if string(l.name) == metricNameLabel {
		f.hasName = true
		if rw.policy != nil && !rw.policy.allow.allows(l.value) {
			f.unlisted = true
		}
	}
	if !validLabelName(l.name) {
		f.invalidName = true
	}
	if len(l.value) > MaxLabelBytes || !utf8.Valid(l.value) {
		f.invalidValue = true
	}
	if len(rw.kept) < MaxLabelsPerSeries {
		rw.kept = append(rw.kept, l)
	} else {
		f.tooMany = true
	}
}

// check 按固定的先后给出丢弃的原因：缺 __name__、标签名不合法、标签值不合法、指标名不在白名单里、
// 标签名重复、标签过多（写入代理的标签部分过大在插入 cluster_id 之后才查，排在这些之后）。前四项在
// 解析时已逐个标签查过；重复只在记下的标签里查（就地排序），标签多到没有全记下的序列若在记下的部分
// 里没有重复，原因记为标签过多——反正都要丢。白名单排在排序之前：采集器平常送来的序列里多数不在
// 白名单里（kubelet 的 container_*、vmagent 自己的 scrape_*），不必为它们排序。
func (rw *rewriter) check(f seriesFlags) (DropReason, bool) {
	switch {
	case !f.hasName:
		return DropMissingName, false
	case f.invalidName:
		return DropInvalidLabelName, false
	case f.invalidValue:
		return DropInvalidLabelValue, false
	case f.unlisted:
		return DropNotInCatalog, false
	}
	slices.SortFunc(rw.kept, compareLabels)
	for i := 1; i < len(rw.kept); i++ {
		if bytes.Equal(rw.kept[i-1].name, rw.kept[i].name) {
			return DropDuplicateLabel, false
		}
	}
	if f.tooMany || len(rw.kept)+1 > MaxLabelsPerSeries {
		return DropTooManyLabels, false
	}
	return 0, true
}

func compareLabels(a, b label) int { return bytes.Compare(a.name, b.name) }

func labelSize(l label) int {
	return protowire.SizeTag(fieldLabelName) + protowire.SizeBytes(len(l.name)) +
		protowire.SizeTag(fieldLabelValue) + protowire.SizeBytes(len(l.value))
}

// parseLabel 解析一个 Label。同一字段出现多次时取最后一次（protobuf 的语义）；不认识的字段跳过。
func parseLabel(b []byte) (label, error) {
	var l label
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return l, fmt.Errorf("%w: label: %w", ErrMalformed, protowire.ParseError(n))
		}
		b = b[n:]
		if num != fieldLabelName && num != fieldLabelValue {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return l, fmt.Errorf("%w: label field %d: %w", ErrMalformed, num, protowire.ParseError(m))
			}
			b = b[m:]
			continue
		}
		if typ != protowire.BytesType {
			return l, fmt.Errorf("%w: label field %d has wire type %d", ErrMalformed, num, typ)
		}
		v, m := protowire.ConsumeBytes(b)
		if m < 0 {
			return l, fmt.Errorf("%w: label field %d: %w", ErrMalformed, num, protowire.ParseError(m))
		}
		b = b[m:]
		if num == fieldLabelName {
			l.name = v
		} else {
			l.value = v
		}
	}
	return l, nil
}

// validLabelName 报告 name 是否合 ^[a-zA-Z_][a-zA-Z0-9_]*$ 且不超过 4 KiB（Prometheus 传统的标签名
// 字符集；不接受 Prometheus 3 的 UTF-8 标签名）。
func validLabelName(name []byte) bool {
	if len(name) == 0 || len(name) > MaxLabelBytes {
		return false
	}
	for i, c := range name {
		switch {
		case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
