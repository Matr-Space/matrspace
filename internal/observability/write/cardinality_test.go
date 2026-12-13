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

// 按集群限制序列基数与索引的字节数（S15）：指标名的白名单、每条序列标签部分的字节数上限、每集群
// 小时窗口与天窗口的序列预算、合计的上限。

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/snappy"
	"google.golang.org/protobuf/encoding/protowire"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/observability/catalog"
)

// seriesSetBound 是一个从空长到 n 条序列的哈希表累计分配的字节数：表从 minSeriesSlots 起翻倍，装填率
// 不超过 3/4，各张表合计 8·(2S − minSeriesSlots) 字节，S 是最后一张的槽数。
func seriesSetBound(n int) int64 {
	if n == 0 {
		return 0
	}
	s := minSeriesSlots
	for n*4 > s*3 {
		s *= 2
	}
	return int64(8 * (2*s - minSeriesSlots))
}

// seriesRaw 用 protowire 直接拼 n 条 name{key="<prefix><i>"} 序列（i 从 from 起，各一个样本），给大批量
// 的测试用：官方实现编码几十万条太慢。
func seriesRaw(name, key, prefix string, from, n int) []byte {
	var sample []byte
	sample = protowire.AppendTag(sample, 1, protowire.Fixed64Type)
	sample = protowire.AppendFixed64(sample, 0x3ff0000000000000) // 1.0
	sample = protowire.AppendTag(sample, 2, protowire.VarintType)
	sample = protowire.AppendVarint(sample, 1765353600000)
	nameLabel := wireLabel([]byte("__name__"), []byte(name))
	out := make([]byte, 0, n*(len(nameLabel)+len(key)+len(prefix)+len(sample)+24))
	val := []byte(prefix)
	var lbl, ts []byte
	for i := from; i < from+n; i++ {
		val = strconv.AppendInt(val[:len(prefix)], int64(i), 10)
		lbl = protowire.AppendTag(lbl[:0], fieldLabelName, protowire.BytesType)
		lbl = protowire.AppendString(lbl, key)
		lbl = protowire.AppendTag(lbl, fieldLabelValue, protowire.BytesType)
		lbl = protowire.AppendBytes(lbl, val)
		ts = protowire.AppendTag(ts[:0], fieldTimeSeriesLabels, protowire.BytesType)
		ts = protowire.AppendBytes(ts, nameLabel)
		ts = protowire.AppendTag(ts, fieldTimeSeriesLabels, protowire.BytesType)
		ts = protowire.AppendBytes(ts, lbl)
		ts = protowire.AppendTag(ts, fieldTimeSeriesSamples, protowire.BytesType)
		ts = protowire.AppendBytes(ts, sample)
		out = protowire.AppendTag(out, fieldWriteRequestTimeseries, protowire.BytesType)
		out = protowire.AppendBytes(out, ts)
	}
	return out
}

// backendSeries 解出后端收到的全部写入，按集群 ID 给出不同的序列（标签集合，形如 name="value",…），并
// 核对每条序列的指标名都在白名单里。只用 protowire 解标签（几十万条时 wireDecodeLabels 太慢）；输出的
// 结构另由 assertSingleClusterID 与 FuzzSeriesBudget 核对。
func backendSeries(t testing.TB, bodies [][]byte) map[string]map[string]bool {
	t.Helper()
	field := func(b []byte) (protowire.Number, []byte, int) {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 || typ != protowire.BytesType {
			return 0, nil, -1
		}
		v, m := protowire.ConsumeBytes(b[n:])
		if m < 0 {
			return 0, nil, -1
		}
		return num, v, n + m
	}
	out := map[string]map[string]bool{}
	for _, body := range bodies {
		for _, ts := range rawSeries(t, snappyDecode(t, body)) {
			var id, name string
			var key strings.Builder
			for b := ts; len(b) > 0; {
				num, l, n := field(b)
				if n < 0 {
					t.Fatalf("backend got a malformed series %x", ts)
				}
				b = b[n:]
				if num != fieldTimeSeriesLabels {
					continue
				}
				var ln, lv []byte
				for len(l) > 0 {
					f, v, m := field(l)
					if m < 0 {
						t.Fatalf("backend got a malformed label in %x", ts)
					}
					if f == fieldLabelName {
						ln = v
					} else {
						lv = v
					}
					l = l[m:]
				}
				switch string(ln) {
				case "cluster_id":
					id = string(lv)
				case "__name__":
					name = string(lv)
				}
				key.WriteString(string(ln) + "=" + strconv.Quote(string(lv)) + ",")
			}
			if !catalogAllowlist.allows([]byte(name)) {
				t.Fatalf("backend got series %s outside the allowlist", key.String())
			}
			if out[id] == nil {
				out[id] = map[string]bool{}
			}
			out[id][key.String()] = true
		}
	}
	return out
}

// TestAllowedMetricNames：白名单是目录引用的指标名加上 up，与目录同步（S15）。
func TestAllowedMetricNames(t *testing.T) {
	want := append(catalog.MetricNames(), "up")
	slices.Sort(want)
	want = slices.Compact(want)
	got := AllowedMetricNames()
	if !slices.Equal(got, want) {
		t.Fatalf("AllowedMetricNames() = %v, want %v", got, want)
	}
	for _, name := range []string{"up", "node_cpu_usage_seconds_total", "pod_memory_working_set_bytes", "machine_cpu_cores",
		"DCGM_FI_DEV_GPU_UTIL_RATIO", "DCGM_FI_DEV_FB_USED"} {
		if !catalogAllowlist.allows([]byte(name)) {
			t.Errorf("%s is not allowed", name)
		}
	}
	for _, name := range []string{"", "UP", "up ", "matr_e2e_spoof", "container_cpu_usage_seconds_total", "scrape_duration_seconds",
		"node_cpu_usage_seconds_total_x", "DCGM_FI_DEV_GPU_UTIL_RATI"} {
		if catalogAllowlist.allows([]byte(name)) {
			t.Errorf("%q is allowed", name)
		}
	}
	got[0] = "mutated"
	if AllowedMetricNames()[0] == "mutated" {
		t.Fatal("AllowedMetricNames returns shared storage")
	}
}

// TestUnlistedMetricsDropped：目录之外的指标在网关被丢掉，计入 not_in_catalog；冒充别的集群的标签照样
// 计入 relabeled（告警不因为序列被丢而漏掉）；目录里的指标与 up 照常写入。
func TestUnlistedMetricsDropped(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	before := metricValue(t, "matr_observability_write_dropped_total", "reason", "not_in_catalog")
	body := snappy.Encode(nil, encodeWriteRequest(t, []tSeries{
		{Labels: []tLabel{{"__name__", "matr_e2e_spoof"}, {"cluster_id", string(member2)}}, Samples: []tSample{{1, 1}}},
		{Labels: []tLabel{{"__name__", "container_cpu_usage_seconds_total"}, {"pod", "p"}}, Samples: []tSample{{1, 1}}},
		{Labels: []tLabel{{"__name__", "scrape_duration_seconds"}, {"job", "kubelet-resource"}}, Samples: []tSample{{1, 1}}},
		{Labels: []tLabel{{"__name__", "pod_memory_working_set_bytes"}, {"namespace", "kube-system"}, {"pod", "p"}}, Samples: []tSample{{1, 1}}},
		{Labels: []tLabel{{"__name__", "up"}, {"job", "kubelet-resource"}}, Samples: []tSample{{1, 1}}},
		// 两个 __name__：一个在白名单里也不行（照旧算标签重复之前先按白名单丢）。
		{Labels: []tLabel{{"__name__", "up"}, {"__name__", "evil_total"}}, Samples: []tSample{{1, 1}}},
		// 标签名不合法排在白名单之前：原因按规格的检查记。
		{Labels: []tLabel{{"__name__", "evil_total"}, {"1bad", "x"}}, Samples: []tSample{{1, 1}}},
	}, nil))
	res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(body))
	if res.Code != http.StatusNoContent || res.In != 7 || res.Series != 2 || res.Relabeled != 1 {
		t.Fatalf("result = %+v", res)
	}
	if res.Dropped[DropNotInCatalog] != 4 || res.Dropped[DropInvalidLabelName] != 1 || res.DroppedTotal() != 5 {
		t.Fatalf("dropped = %v", res.Dropped)
	}
	series := backendSeries(t, h.backend.calls())[string(member1)]
	if len(series) != 2 {
		t.Fatalf("backend got %v", series)
	}
	if d := metricValue(t, "matr_observability_write_dropped_total", "reason", "not_in_catalog") - before; d != 4 {
		t.Fatalf("dropped_total{reason=not_in_catalog} grew by %v, want 4", d)
	}
	if warn := h.logs.withMsg("observability.write.reservedLabelsOverwritten"); len(warn) != 1 {
		t.Fatalf("spoofing warnings = %v", warn)
	}

	// 全部不在白名单里：不调后端，回 204，也不在序列预算里留记录。
	h2 := newProxyHarness(t, DefaultLimits())
	only := snappy.Encode(nil, seriesRaw("matr_e2e_spoof", "x", "", 0, 10))
	if res := h2.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(only)); res.Code != 204 ||
		res.Dropped[DropNotInCatalog] != 10 || len(h2.backend.calls()) != 0 {
		t.Fatalf("result %+v, backend calls %d", res, len(h2.backend.calls()))
	}
	if n := len(h2.p.series.clusters); n != 0 {
		t.Fatalf("%d series budget entries for a request with nothing to write", n)
	}

	// 导出的 Rewrite 只改写标签、不按白名单筛（策略在写入代理里）。
	if _, st, err := Rewrite(snappyDecode(t, only), testClusterID, 0); err != nil || st.Series != 10 {
		t.Fatalf("Rewrite = %+v, %v", st, err)
	}
}

func snappyDecode(t testing.TB, b []byte) []byte {
	t.Helper()
	out, err := snappy.Decode(nil, b)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSeriesBudgetPerCluster：一个集群一小时里至多写 MaxClusterSeriesPerHour 条不同的序列。窗口里已有的
// 序列照常写入；预算用完之后的新序列丢掉、计入 reason="cardinality"，请求照常 204；别的集群不受影响；
// 一小时之后窗口滚动，预算从零算起。告警日志每集群每分钟至多一条。天预算放宽到不起作用，见
// TestSeriesBudgetDaily。
func TestSeriesBudgetPerCluster(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 10
	l.MaxClusterSeriesPerDay = 100
	h := newProxyHarness(t, l)
	ctx := context.Background()
	before := metricValue(t, "matr_observability_write_dropped_total", "reason", "cardinality")
	write := func(id assertion.ClusterID, prefix string, from, n int) Result {
		t.Helper()
		body := snappy.Encode(nil, seriesRaw("up", "x", prefix, from, n))
		res := h.p.Write(ctx, id, rwHeaders(), bytes.NewReader(body))
		if res.Code != http.StatusNoContent {
			t.Fatalf("result = %+v", res)
		}
		return res
	}

	// 15 条新序列：前 10 条写入，后 5 条丢掉。
	if res := write(member1, "a", 0, 15); res.Series != 10 || res.Dropped[DropCardinality] != 5 || res.DroppedTotal() != 5 {
		t.Fatalf("first request: %+v", res)
	}
	// 同样的 15 条再来：窗口里的 10 条照常写入，另外 5 条仍被丢掉。
	if res := write(member1, "a", 0, 15); res.Series != 10 || res.Dropped[DropCardinality] != 5 {
		t.Fatalf("resend: %+v", res)
	}
	// 只送窗口里已有的序列：全部写入。
	if res := write(member1, "a", 3, 5); res.Series != 5 || res.DroppedTotal() != 0 {
		t.Fatalf("known series: %+v", res)
	}
	// member2 有自己的预算。
	if res := write(member2, "a", 0, 10); res.Series != 10 || res.DroppedTotal() != 0 {
		t.Fatalf("member2: %+v", res)
	}
	got := backendSeries(t, h.backend.calls())
	if len(got[string(member1)]) != 10 || len(got[string(member2)]) != 10 {
		t.Fatalf("backend got %d series of member1, %d of member2", len(got[string(member1)]), len(got[string(member2)]))
	}
	for i := range 10 {
		if !got[string(member1)][fmt.Sprintf("__name__=%q,cluster_id=%q,x=%q,", "up", member1, fmt.Sprint("a", i))] {
			t.Fatalf("member1's series a%d (inside the budget) did not reach the backend: %v", i, got[string(member1)])
		}
	}
	if d := metricValue(t, "matr_observability_write_dropped_total", "reason", "cardinality") - before; d != 10 {
		t.Fatalf("dropped_total{reason=cardinality} grew by %v, want 10", d)
	}
	warn := h.logs.withMsg("observability.write.seriesLimited")
	if len(warn) != 1 || warn[0]["principal"] != "matr:collector:"+string(member1) || warn[0]["dropped"] != float64(5) ||
		warn[0]["hourlyLimitReached"] != true || warn[0]["dailyLimitReached"] != false || warn[0]["globalLimitReached"] != false ||
		warn[0]["hourlySeries"] != float64(10) || warn[0]["dailySeries"] != float64(10) || warn[0]["dailySeriesLimit"] != float64(100) {
		t.Fatalf("series limit warnings = %v", warn)
	}
	audit := h.logs.withMsg("observability.write")
	if audit[0]["series"] != float64(10) || audit[0]["dropped"] != float64(5) {
		t.Fatalf("audit = %v", audit[0])
	}

	// 一小时之内：新序列仍被丢掉。到一小时：窗口滚动，新的 10 条写入。
	h.clock.Advance(hourWindow - time.Second)
	if res := write(member1, "b", 0, 3); res.Series != 0 || res.Dropped[DropCardinality] != 3 {
		t.Fatalf("before the window ends: %+v", res)
	}
	if n := len(h.logs.withMsg("observability.write.seriesLimited")); n != 2 {
		t.Fatalf("got %d series limit warnings, want one more after a minute", n)
	}
	h.clock.Advance(time.Second)
	if res := write(member1, "b", 0, 12); res.Series != 10 || res.Dropped[DropCardinality] != 2 {
		t.Fatalf("after the window ends: %+v", res)
	}
}

// TestSeriesBudgetGlobalLimit：所有集群的两个窗口合计记着的序列（一条序列在小时窗口与天窗口里各算
// 一次）到了 MaxTrackedSeries，任何集群的新序列都丢掉；已在窗口里的序列照常写入；一个集群的窗口
// 滚动或过期后，它占的份额还回来。
func TestSeriesBudgetGlobalLimit(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 10
	l.MaxClusterSeriesPerDay = 20
	l.MaxTrackedSeries = 30
	h := newProxyHarness(t, l)
	ctx := context.Background()
	write := func(id assertion.ClusterID, prefix string, from, n int) Result {
		t.Helper()
		body := snappy.Encode(nil, seriesRaw("up", "x", prefix, from, n))
		res := h.p.Write(ctx, id, rwHeaders(), bytes.NewReader(body))
		if res.Code != http.StatusNoContent {
			t.Fatalf("result = %+v", res)
		}
		return res
	}
	tracked := func(want int64) {
		t.Helper()
		if got := h.p.series.tracked.Load(); got != want {
			t.Fatalf("tracked = %d, want %d", got, want)
		}
	}
	// member1：10 条新序列，两个窗口各记 10 条。
	if res := write(member1, "a", 0, 10); res.Series != 10 {
		t.Fatalf("member1: %+v", res)
	}
	tracked(20)
	// member2：合计只剩 10 个位置，每条新序列占两个，写进 5 条。
	h.clock.Advance(10 * time.Minute)
	res := write(member2, "a", 0, 10)
	if res.Series != 5 || res.Dropped[DropCardinality] != 5 || !res.series.globalLimit || res.series.hourLimit || res.series.dayLimit {
		t.Fatalf("member2 over the global limit: %+v", res)
	}
	tracked(30)
	if g := gaugeValue(t, "matr_observability_write_tracked_series"); g != 30 {
		t.Fatalf("tracked_series gauge = %v, want 30", g)
	}
	warn := h.logs.withMsg("observability.write.seriesLimited")
	if len(warn) != 1 || warn[0]["globalLimitReached"] != true || warn[0]["hourlyLimitReached"] != false ||
		warn[0]["dailyLimitReached"] != false {
		t.Fatalf("warnings = %v", warn)
	}
	// member1 的已有序列照常写入。
	if res := write(member1, "a", 0, 10); res.Series != 10 {
		t.Fatalf("member1's known series: %+v", res)
	}
	// member1 的小时窗口滚动（它的第一次写入在一小时前）：小时窗口的 10 个位置还回来，它的新序列
	// 又写得进去（两个窗口各记一条）。
	h.clock.Advance(hourWindow - 10*time.Minute)
	if res := write(member1, "c", 0, 1); res.Series != 1 || res.series.hourSeries != 1 || res.series.daySeries != 11 {
		t.Fatalf("member1 after its hour window: %+v", res)
	}
	tracked(22)
	// 一天之后 member1 不再写：清理时它的两个窗口过期、记录删掉，份额全部还回来；member2 的小时窗口
	// 也过期了，天窗口里的 5 条重新进小时窗口各占一个位置，另外 5 条新序列各占两个，10 条都写得进去。
	h.clock.Advance(dayWindow - hourWindow)
	if res := write(member2, "a", 0, 10); res.Series != 10 || res.DroppedTotal() != 0 ||
		res.series.hourSeries != 10 || res.series.daySeries != 10 {
		t.Fatalf("member2 after member1's windows expired: %+v", res)
	}
	tracked(20)
	h.p.series.mu.Lock()
	_, kept := h.p.series.clusters[member1]
	h.p.series.mu.Unlock()
	if kept {
		t.Fatal("member1's expired windows are still tracked")
	}
}

func gaugeValue(t *testing.T, name string) float64 {
	t.Helper()
	mfs, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() == name && len(mf.GetMetric()) == 1 {
			return mf.GetMetric()[0].GetGauge().GetValue()
		}
	}
	t.Fatalf("gauge %s not found", name)
	return 0
}

// TestSeriesBudgetSkipsRejectedRequests：被拒的请求（集群不可写、集群状态不可用、报文不合法）不占
// 预算，也不在网关里给这个集群 ID 留记录。
func TestSeriesBudgetSkipsRejectedRequests(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 5
	h := newProxyHarness(t, l)
	ctx := context.Background()
	gone := assertion.ClusterID("c-deleted")
	body := snappy.Encode(nil, seriesRaw("up", "x", "", 0, 5))
	h.clusters[member2] = errors.New("cluster cache not synced")
	if res := h.p.Write(ctx, gone, rwHeaders(), bytes.NewReader(body)); res.Code != http.StatusForbidden {
		t.Fatalf("unknown cluster: %+v", res)
	}
	if res := h.p.Write(ctx, member2, rwHeaders(), bytes.NewReader(body)); res.Code != http.StatusServiceUnavailable {
		t.Fatalf("cluster state unavailable: %+v", res)
	}
	// 第二条序列内部不合法（标签字段是 varint）：rewrite 才查得出来，整个请求 400。
	bad := slices.Concat(seriesRaw("up", "x", "", 0, 1), wireRequest([]byte{0x08, 0x01}))
	if res := h.p.Write(ctx, member1, rwHeaders(), bytes.NewReader(snappy.Encode(nil, bad))); res.Code != http.StatusBadRequest {
		t.Fatalf("malformed: %+v", res)
	}
	if n, tracked := len(h.p.series.clusters), h.p.series.tracked.Load(); n != 0 || tracked != 0 {
		t.Fatalf("%d series budget entries, %d tracked series after rejected requests", n, tracked)
	}
	// member2 的集群状态恢复后，五条序列都写得进去（前面那次 503 没有占它的预算）。
	h.clusters[member2] = nil
	if res := h.p.Write(ctx, member2, rwHeaders(), bytes.NewReader(body)); res.Code != 204 || res.Series != 5 {
		t.Fatalf("member2 after recovery: %+v", res)
	}
}

// TestSeriesBudgetSweep：清理时各集群过期的窗口清空、记着的序列从合计里减去，哈希表随之放掉；两个
// 窗口都空了的集群从表里删掉。表的大小随最近一天里写过的集群变化。
func TestSeriesBudgetSweep(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	ctx := context.Background()
	for i := range 20 {
		id := assertion.ClusterID(fmt.Sprintf("c-%012d", i))
		h.clusters[id] = nil
		body := snappy.Encode(nil, seriesRaw("up", "x", "", 0, 100))
		if res := h.p.Write(ctx, id, rwHeaders(), bytes.NewReader(body)); res.Series != 100 {
			t.Fatalf("cluster %s: %+v", id, res)
		}
	}
	state := func() (entries int, hasMember1 bool, tracked int64) {
		h.p.series.mu.Lock()
		defer h.p.series.mu.Unlock()
		_, hasMember1 = h.p.series.clusters[member1]
		return len(h.p.series.clusters), hasMember1, h.p.series.tracked.Load()
	}
	if n, _, tracked := state(); n != 20 || tracked != 4000 {
		t.Fatalf("%d entries, %d tracked", n, tracked)
	}
	write := func(n int) {
		t.Helper()
		body := snappy.Encode(nil, seriesRaw("up", "x", "", 0, n))
		if res := h.p.Write(ctx, member1, rwHeaders(), bytes.NewReader(body)); res.Series != n {
			t.Fatalf("member1: %+v", res)
		}
	}
	// 一小时零一分钟之后，只有 member1 在写：其余 20 个集群的小时窗口在清理时清空，天窗口还在，记录
	// 留着。
	h.clock.Advance(hourWindow + time.Minute)
	write(3)
	if n, m1, tracked := state(); n != 21 || !m1 || tracked != 20*100+2*3 {
		t.Fatalf("after the hour windows expired: %d entries (member1 %v), %d tracked", n, m1, tracked)
	}
	// 一天零两分钟之后：其余 20 个集群的天窗口也过期，记录删掉；member1 的天窗口（从一小时零一分钟起）
	// 还在，小时窗口过期，三条序列重新进小时窗口。
	h.clock.Advance(dayWindow - hourWindow + time.Minute)
	write(3)
	if n, m1, tracked := state(); n != 1 || !m1 || tracked != 2*3 {
		t.Fatalf("after the day windows expired: %d entries (member1 %v), %d tracked", n, m1, tracked)
	}
}

// TestSeriesBudgetConcurrent：多个集群并发写入，期间两个窗口都滚动、清理删记录（-race 下跑）。每个
// 集群任何时候都不超过自己的两个预算；结束时合计恰好等于各集群两个窗口里的序列数之和、不超过上限，
// 小时窗口里的序列都在天窗口里。
func TestSeriesBudgetConcurrent(t *testing.T) {
	const perHour, perDay, global, clusters, rounds = 300, 500, 4000, 8, 40
	lim := newSeriesLimiter(perHour, perDay, global)
	var clockMu sync.Mutex
	now := time.Unix(1765353600, 0)
	tick := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		// 八个集群各四十轮共 320 次，合计约 27 小时：小时窗口约每 12 次滚动一次，天窗口滚动一次，
		// 清理也会发生。
		now = now.Add(5 * time.Minute)
		return now
	}
	var wg sync.WaitGroup
	errs := make(chan error, clusters*rounds)
	for c := range clusters {
		id := assertion.ClusterID(fmt.Sprintf("c-%012d", c))
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(c), 1))
			for range rounds {
				raw := seriesRaw("up", "x", "", rng.IntN(1000), 200)
				out, _, err := rewrite(raw, string(id), make([]byte, 0, len(raw)+200*seriesGrowth(string(id))), writeProxyPolicy)
				if err != nil {
					errs <- err
					return
				}
				kept, res, err := lim.admit(id, tick(), out)
				if err != nil {
					errs <- err
					return
				}
				if res.hourSeries > perHour || res.daySeries > perDay || res.hourSeries > res.daySeries {
					errs <- fmt.Errorf("%s holds %d series in its hour window and %d in its day window, over its budget",
						id, res.hourSeries, res.daySeries)
					return
				}
				if n, _, err := countSeries(kept, 0); err != nil || n+res.dropped != 200 {
					errs <- fmt.Errorf("%s: kept %d + dropped %d != 200 (%w)", id, n, res.dropped, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	lim.mu.Lock()
	defer lim.mu.Unlock()
	sum := 0
	for id, cs := range lim.clusters {
		cs.mu.Lock()
		sum += cs.hour.set.n + cs.day.set.n
		for _, h := range cs.hour.set.slots {
			if _, inDay := cs.day.set.find(h); h != 0 && !inDay {
				t.Errorf("%s: series %x is in the hour window but not in the day window", id, h)
			}
		}
		cs.mu.Unlock()
	}
	if got := lim.tracked.Load(); got != int64(sum) || got > global {
		t.Fatalf("tracked = %d, clusters hold %d (global limit %d)", got, sum, global)
	}
}

// TestSeriesSet：哈希表的成员关系、计数与内存上限；哈希值 0 留作空槽。
func TestSeriesSet(t *testing.T) {
	var s seriesSet
	if _, found := s.find(42); found {
		t.Fatal("empty set has 42")
	}
	rng := rand.New(rand.NewPCG(1, 2))
	seen := map[uint64]bool{}
	var allocated int64
	for len(seen) < 100000 {
		h := rng.Uint64() | 1
		i, found := s.find(h)
		if found != seen[h] {
			t.Fatalf("find(%x) = %v, want %v", h, found, seen[h])
		}
		if !found {
			allocated += s.insert(i, h)
			seen[h] = true
		}
	}
	if s.n != len(seen) {
		t.Fatalf("n = %d, want %d", s.n, len(seen))
	}
	for h := range seen {
		if _, found := s.find(h); !found {
			t.Fatalf("lost %x", h)
		}
	}
	if s.n*4 > len(s.slots)*3 || allocated != seriesSetBound(s.n) || int64(8*len(s.slots)) > 22*int64(s.n) {
		t.Fatalf("%d series in %d slots, %d bytes allocated (bound %d)", s.n, len(s.slots), allocated, seriesSetBound(s.n))
	}
	s.reset()
	if s.n != 0 || s.slots != nil {
		t.Fatal("reset keeps the table")
	}
	lim := newSeriesLimiter(1, 1, 2)
	if lim.hash(nil) == 0 {
		t.Fatal("hash 0 is the empty slot")
	}
}

// TestNextSeriesRejectsForeignInput：按预算筛只接受 rewrite 的输出；别的字节（不该出现）报错，不 panic。
func TestNextSeriesRejectsForeignInput(t *testing.T) {
	cases := map[string][]byte{
		"truncated tag":        {0x80},
		"metadata field":       wireField(3, nil),
		"timeseries as varint": {0x08, 0x01},
		"truncated length":     {0x0a, 0x05, 0x01},
		"no labels":            wireRequest(wireField(2, []byte{0x09, 0, 0, 0, 0, 0, 0, 0xf0, 0x3f})),
		"labels as varint":     wireRequest([]byte{0x08, 0x01}),
		"truncated label":      wireRequest([]byte{0x0a, 0x05}),
		"bad tag in series":    wireRequest([]byte{0x80}),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := nextSeries(b); !errors.Is(err, errNotRewritten) {
				t.Fatalf("nextSeries = %v", err)
			}
			lim := newSeriesLimiter(10, 10, 20)
			if _, _, err := lim.admit(member1, time.Now(), slices.Clone(b)); !errors.Is(err, errNotRewritten) {
				t.Fatalf("admit = %v", err)
			}
		})
	}
}

// TestCardinalityFlood 是 S15 的回归测试，照检查点 1 的复现场景：member1 的集群管理员拿到采集器的身份，
// 经机器端点在令牌桶允许的速率下不停地送新序列（up{x="<新值>"}，每批五万条，连同它自己真正的几条
// 序列）。修复之前每批都整批写进后端，复现时二十批、两百万条新序列全部到达共享的后端；现在后端收到的
// member1 的不同序列恰好是它这一小时的预算，多出的计入 reason="cardinality"，请求仍是 204，真正的
// 序列每批照常写入。member2 同时写入的序列一条不少。一小时后小时窗口滚动，member1 只能再写到它这一天
// 的预算为止（一天里的整个过程见 TestSeriesBudgetDailyFlood）。网关为此占的内存不超过各窗口的哈希表。
func TestCardinalityFlood(t *testing.T) {
	l := DefaultLimits()
	h := newProxyHarness(t, l)
	attacker := h.p.MachineHandler(principalOf(member1))
	victim := h.p.MachineHandler(principalOf(member2))
	beforeDropped := metricValue(t, "matr_observability_write_dropped_total", "reason", "cardinality")
	// 每个集群真正的三条序列（各抓取目标的 up）。
	own := seriesRaw("up", "job", "kubelet-", 0, 3)
	victimBody := snappy.Encode(nil, slices.Concat(own, seriesRaw("pod_memory_working_set_bytes", "pod", "p-", 0, 200)))

	const perBatch = 50000
	send := func(handler http.Handler, body []byte) {
		t.Helper()
		// 令牌桶按 2 MiB/s 回满这个请求的量：攻击者守着速率限制，挡住它的只能是序列预算。
		h.clock.Advance(time.Duration(float64(len(body))/float64(l.BytesPerSecond)*float64(time.Second)) + time.Millisecond)
		if w := serve(handler, machineRequest(http.MethodPost, rwHeaders(), body)); w.Code != http.StatusNoContent {
			t.Fatalf("code = %d, body %s", w.Code, w.Body)
		}
	}
	flood := func(window, batches int) {
		for b := range batches {
			raw := slices.Concat(own, seriesRaw("up", "x", fmt.Sprintf("w%d-b%d-", window, b), 0, perBatch))
			body := snappy.Encode(nil, raw)
			if int64(len(body)) > l.MaxBodyBytes {
				t.Fatalf("flood batch has %d bytes, over the body limit", len(body))
			}
			send(attacker, body)
			send(victim, victimBody)
		}
	}

	// 一批填满预算，其余各批的新序列全被丢掉。
	const batches = 4
	flood(0, batches)
	got := backendSeries(t, h.backend.calls())
	if n := len(got[string(member1)]); n != l.MaxClusterSeriesPerHour {
		t.Fatalf("backend got %d distinct series of member1, want exactly its budget %d", n, l.MaxClusterSeriesPerHour)
	}
	if n := len(got[string(member2)]); n != 203 {
		t.Fatalf("backend got %d distinct series of member2, want 203", n)
	}
	// member1 真正的三条序列每批都写进了后端；member2 每批 203 条全到。
	var m1Writes, m2Writes int
	for _, body := range h.backend.calls() {
		series := rawSeries(t, snappyDecode(t, body))
		first := wireDecodeLabels(t, wireRequest(series[0]))[0].Labels
		switch cid := first[1].Value; cid {
		case string(member1):
			m1Writes++
			if first[0].Value != "up" || first[2] != (tLabel{"job", "kubelet-0"}) {
				t.Fatalf("member1's own series missing from a write: %+v", first)
			}
		case string(member2):
			m2Writes++
			if len(series) != 203 {
				t.Fatalf("member2 write carried %d series, want 203", len(series))
			}
		}
	}
	if m1Writes != batches || m2Writes != batches {
		t.Fatalf("%d writes of member1, %d of member2, want %d each", m1Writes, m2Writes, batches)
	}
	wantDropped := float64(batches*(perBatch+3) - l.MaxClusterSeriesPerHour - (batches-1)*3)
	if d := metricValue(t, "matr_observability_write_dropped_total", "reason", "cardinality") - beforeDropped; d != wantDropped {
		t.Fatalf("dropped_total{reason=cardinality} grew by %v, want %v", d, wantDropped)
	}
	// 几批在几秒（模拟时间）里送完：告警只有一条。
	if warn := h.logs.withMsg("observability.write.seriesLimited"); len(warn) != 1 || warn[0]["principal"] != "matr:collector:"+string(member1) {
		t.Fatalf("series limit warnings = %v", warn)
	}

	// 一小时后小时窗口滚动：member1 只能再写到天预算为止（它真正的三条序列已在天窗口里，不多占）。
	h.clock.Advance(hourWindow)
	flood(1, 2)
	got = backendSeries(t, h.backend.calls())
	if n := len(got[string(member1)]); n != l.MaxClusterSeriesPerDay {
		t.Fatalf("after the hour window rolled over: %d distinct series of member1, want its daily budget %d", n, l.MaxClusterSeriesPerDay)
	}
	// 两个小时窗口与一个天窗口的哈希表，两个集群各一份。
	bound := 2*seriesSetBound(l.MaxClusterSeriesPerHour) + seriesSetBound(l.MaxClusterSeriesPerDay) + 3*seriesSetBound(203)
	if a := h.p.series.allocated.Load(); a > bound {
		t.Fatalf("the series budget allocated %d bytes, over %d", a, bound)
	}
}

// FuzzSeriesBudget：对任意输入，写入代理的改写（带白名单与标签字节数上限）成功时，按预算筛不出错，
// 筛后仍是合法的 WriteRequest，每条序列的指标名都在白名单里、标签部分不超过 MaxSeriesLabelBytes，
// 留下的与丢掉的条数对得上；筛后的报文再筛一次一条也不丢（留下的序列都在窗口里）。
func FuzzSeriesBudget(f *testing.F) {
	f.Add(seriesRaw("up", "x", "", 0, 5))
	f.Add(slices.Concat(seriesRaw("up", "x", "", 0, 3), seriesRaw("other", "x", "", 0, 3), seriesRaw("up", "x", "", 0, 3)))
	f.Add(encodeWriteRequest(f, []tSeries{
		{Labels: []tLabel{{"__name__", "up"}, {"cluster_id", "other"}, {"job", "kubelet"}}, Samples: []tSample{{1, 1}}},
		{Labels: []tLabel{{"__name__", "node_cpu_usage_seconds_total"}, {"node", "n"}}, Histograms: []tHistogram{{Count: 1}}},
		{Labels: []tLabel{{"__name__", "evil"}}},
	}, []tMetadata{{Family: "up"}}))
	f.Fuzz(func(t *testing.T, in []byte) {
		const maxSeries, budget = 64, 4
		in2, growable, err := countSeries(in, maxSeries)
		if err != nil {
			return
		}
		out, st, err := rewrite(in, testClusterID, make([]byte, 0, outputBound(len(in), growable, testClusterID)), writeProxyPolicy)
		if err != nil {
			return
		}
		if st.In != in2 || st.Series+st.DroppedTotal() != st.In {
			t.Fatalf("inconsistent stats %+v", st)
		}
		lim := newSeriesLimiter(budget, budget, 2*budget)
		now := time.Unix(1765353600, 0)
		kept, res, err := lim.admit(member1, now, out)
		if err != nil {
			t.Fatalf("admit on rewrite output: %v", err)
		}
		series := assertSingleClusterID(t, kept, testClusterID)
		if len(series)+res.dropped != st.Series || res.hourSeries > budget || res.daySeries > budget {
			t.Fatalf("kept %d + dropped %d != %d series; %d+%d in the windows", len(series), res.dropped, st.Series,
				res.hourSeries, res.daySeries)
		}
		for r := 0; r < len(kept); {
			labels, n, err := nextSeries(kept[r:])
			if err != nil || len(labels) > MaxSeriesLabelBytes {
				t.Fatalf("kept a series with %d label bytes (%v)", len(labels), err)
			}
			r += n
		}
		for _, s := range series {
			for _, l := range s.Labels {
				if l.Name == "__name__" && !catalogAllowlist.allows([]byte(l.Value)) {
					t.Fatalf("series %+v outside the allowlist", s.Labels)
				}
			}
		}
		again, res2, err := lim.admit(member1, now, slices.Clone(kept))
		if err != nil || res2.dropped != 0 || !bytes.Equal(again, kept) {
			t.Fatalf("admitting the kept series again: dropped %d, %v", res2.dropped, err)
		}
	})
}

// fatSeriesRaw 拼 n 条 up 序列，每条另有 labels 个标签，标签值是 valueLen 个字符的随机十六进制串（各条
// 不同，都是新序列）。检查点 1 复审的复现用的就是这种序列：每个标签都在规格的 4 KiB 之内，整条却有
// 几十 KiB，令牌桶的速率之内每小时能写进几 GiB 压不动的标签。
func fatSeriesRaw(rng *rand.ChaCha8, n, labels, valueLen int) []byte {
	var sample []byte
	sample = protowire.AppendTag(sample, 1, protowire.Fixed64Type)
	sample = protowire.AppendFixed64(sample, 0x3ff0000000000000)
	nameLabel := wireField(fieldTimeSeriesLabels, wireLabel([]byte("__name__"), []byte("up")))
	raw := make([]byte, valueLen/2)
	var out []byte
	for range n {
		parts := [][]byte{nameLabel}
		for i := range labels {
			_, _ = rng.Read(raw)
			name := []byte{'a', byte('a' + i%26), byte('a' + i/26)}
			parts = append(parts, wireField(fieldTimeSeriesLabels, wireLabel(name, []byte(hex.EncodeToString(raw)))))
		}
		parts = append(parts, wireField(fieldTimeSeriesSamples, sample))
		out = append(out, wireRequest(wireSeries(parts...))...)
	}
	return out
}

// TestSeriesTooLargeDropped 是检查点 1 复审（S15 的“写满磁盘”）的回归测试：member1 的集群管理员拿到
// 采集器的身份，经机器端点在令牌桶允许的速率下送带 37 个各 4 KiB 随机标签的 up 序列（每个标签都合
// 规格 §4.2，整条约 150 KiB）。修复之前它们都在序列预算之内写进后端（复现时 600 秒里 8840 条新序列、
// 1.28 GiB 压不动的标签数据，照此每小时约 7.5 GiB），后端的卷几小时就满；现在后端一条也收不到，每条
// 都计入 reason="series_too_large"，不占序列预算，请求照常 204，同一请求里真正的序列照常写入。只低于
// VictoriaMetrics 64 KiB 索引项上限的变体（15 个标签）一样被丢掉。导出的 Rewrite 不按这条规则筛。
func TestSeriesTooLargeDropped(t *testing.T) {
	l := DefaultLimits()
	h := newProxyHarness(t, l)
	attacker := h.p.MachineHandler(principalOf(member1))
	before := metricValue(t, "matr_observability_write_dropped_total", "reason", "series_too_large")
	rng := rand.NewChaCha8([32]byte{15, 37})
	own := seriesRaw("up", "job", "kubelet-", 0, 3)
	sent := 0
	send := func(labels, perRequest, requests int) {
		t.Helper()
		for range requests {
			body := snappy.Encode(nil, slices.Concat(own, fatSeriesRaw(rng, perRequest, labels, MaxLabelBytes)))
			if int64(len(body)) > l.MaxBodyBytes {
				t.Fatalf("fat batch has %d bytes, over the body limit", len(body))
			}
			// 令牌桶按 2 MiB/s 回满这个请求的量：攻击者守着速率限制。
			h.clock.Advance(time.Duration(float64(len(body))/float64(l.BytesPerSecond)*float64(time.Second)) + time.Millisecond)
			if w := serve(attacker, machineRequest(http.MethodPost, rwHeaders(), body)); w.Code != http.StatusNoContent {
				t.Fatalf("code = %d, body %s", w.Code, w.Body)
			}
			sent += perRequest
		}
	}
	send(37, 24, 4) // 每批约 3.6 MiB（随机的十六进制串 snappy 压不动）
	send(15, 60, 2) // 约 60 KiB 一条，低于后端索引项的 64 KiB

	got := backendSeries(t, h.backend.calls())
	if n := len(got[string(member1)]); n != 3 {
		t.Fatalf("backend got %d distinct series of member1, want only its 3 own series: %v", n, got[string(member1)])
	}
	if calls := len(h.backend.calls()); calls != 6 {
		t.Fatalf("backend got %d writes, want one per request for the own series", calls)
	}
	for _, body := range h.backend.calls() {
		for _, ts := range rawSeries(t, snappyDecode(t, body)) {
			if labels, _, err := nextSeries(wireRequest(ts)); err != nil || len(labels) > MaxSeriesLabelBytes {
				t.Fatalf("backend got a series with %d label bytes (%v)", len(labels), err)
			}
		}
	}
	if d := metricValue(t, "matr_observability_write_dropped_total", "reason", "series_too_large") - before; d != float64(sent) {
		t.Fatalf("dropped_total{reason=series_too_large} grew by %v, want %d", d, sent)
	}
	// 被丢的大序列不占序列预算：两个窗口里只有真正的三条。
	if tracked := h.p.series.tracked.Load(); tracked != 2*3 {
		t.Fatalf("tracked = %d, want 6", tracked)
	}
	warn := h.logs.withMsg("observability.write.seriesTooLarge")
	if len(warn) != 1 || warn[0]["principal"] != "matr:collector:"+string(member1) || warn[0]["dropped"] != float64(24) ||
		warn[0]["maxSeriesLabelBytes"] != float64(MaxSeriesLabelBytes) {
		t.Fatalf("series too large warnings = %v", warn)
	}

	// 导出的 Rewrite 只按每个标签 4 KiB 查（规格 §4.2），大序列照常改写。
	fat := fatSeriesRaw(rng, 2, 37, MaxLabelBytes)
	if _, st, err := Rewrite(fat, testClusterID, 0); err != nil || st.Series != 2 || st.DroppedTotal() != 0 {
		t.Fatalf("Rewrite = %+v, %v", st, err)
	}
}

// labelValueForSize 返回一个值的长度，使 up{x="<值>"} 在 clusterID 下改写后的标签部分恰好 size 字节。
func labelValueForSize(t *testing.T, clusterID string, size int) int {
	t.Helper()
	for n := 0; n < 2*size; n++ {
		raw := seriesRaw("up", "x", strings.Repeat("v", n), 0, 1)
		// seriesRaw 在前缀后面接序号 0：值的长度是 n+1。
		out, _, err := Rewrite(raw, clusterID, 0)
		if err != nil {
			t.Fatal(err)
		}
		labels, _, err := nextSeries(out)
		if err != nil {
			t.Fatal(err)
		}
		if len(labels) == size {
			return n
		}
	}
	t.Fatalf("no value length gives %d label bytes", size)
	return 0
}

// TestSeriesLabelBytesBoundary：标签部分恰好 MaxSeriesLabelBytes 的序列写进后端，多一个字节就丢掉。
// 量的是改写之后的标签部分：含 cluster_id，不含客户端送来、被删掉的保留标签。
func TestSeriesLabelBytesBoundary(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	n := labelValueForSize(t, string(member1), MaxSeriesLabelBytes)
	write := func(prefix string) Result {
		t.Helper()
		// 客户端自带一个大的保留标签：改写时删掉，不计入大小。
		raw := seriesRaw("up", "x", prefix, 0, 1)
		ts := rawSeries(t, raw)[0]
		ts = slices.Concat(wireField(fieldTimeSeriesLabels, wireLabel([]byte("cluster"), bytes.Repeat([]byte("c"), 2000))), ts)
		res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(snappy.Encode(nil, wireRequest(ts))))
		if res.Code != http.StatusNoContent {
			t.Fatalf("result = %+v", res)
		}
		return res
	}
	if res := write(strings.Repeat("v", n)); res.Series != 1 || res.DroppedTotal() != 0 || res.Relabeled != 1 {
		t.Fatalf("series of exactly %d label bytes: %+v", MaxSeriesLabelBytes, res)
	}
	if res := write(strings.Repeat("v", n+1)); res.Series != 0 || res.Dropped[DropSeriesTooLarge] != 1 {
		t.Fatalf("series of %d label bytes: %+v", MaxSeriesLabelBytes+1, res)
	}
	if got := backendSeries(t, h.backend.calls())[string(member1)]; len(got) != 1 {
		t.Fatalf("backend got %v", got)
	}
}

// TestCatalogSeriesFitLabelBytes：目录用到的序列在名字取到常见的上限时也远在 MaxSeriesLabelBytes 之内
// （MaxSeriesLabelBytes 的说明）。最长的是 dcgm-exporter 的序列：它自己的标签（GPU-to-Pod 映射的
// namespace、pod、container 按 honor_labels: false 改名为 exported_*），加上抓取目标的 job、instance、
// namespace、pod、node 与网关的 cluster_id。生成的 Pod 名、节点名、命名空间、容器名与集群 ID 都取 63 个
// 字符。
func TestCatalogSeriesFitLabelBytes(t *testing.T) {
	long := func(c byte) string { return strings.Repeat(string(c), 63) }
	longest := ""
	for _, n := range AllowedMetricNames() {
		if len(n) > len(longest) {
			longest = n
		}
	}
	cases := map[string][]tLabel{
		"dcgm-exporter": {
			{"__name__", longest}, {"gpu", "7"}, {"UUID", "GPU-5a9e3a2b-8c71-4d0f-9d3e-1f2a3b4c5d6e"},
			{"pci_bus_id", "00000000:3B:00.0"}, {"device", "nvidia7"}, {"modelName", "NVIDIA H100 80GB HBM3 (SXM5) rev2"},
			{"Hostname", long('h')}, {"DCGM_FI_DRIVER_VERSION", "595.91.07"},
			{"exported_namespace", long('e')}, {"exported_pod", long('p')}, {"exported_container", long('c')},
			{"job", "platform-pods"}, {"instance", "[fd00:10:244:123:4567:89ab:cdef:1234]:9400"},
			{"namespace", "matr-ext-gpu"}, {"pod", "nvidia-dcgm-exporter-x2v4q"}, {"node", long('n')},
		},
		"kubelet pod": {
			{"__name__", "pod_memory_working_set_bytes"}, {"namespace", long('e')}, {"pod", long('p')},
			{"job", "kubelet-resource"}, {"instance", "[fd00:10:244:123:4567:89ab:cdef:1234]:10250"}, {"node", long('n')},
		},
		"cadvisor machine": {
			{"__name__", "machine_memory_bytes"}, {"boot_id", "3f2a9c1e-7b4d-4e8a-9c2f-1a2b3c4d5e6f"},
			{"machine_id", "0123456789abcdef0123456789abcdef"}, {"system_uuid", "3f2a9c1e-7b4d-4e8a-9c2f-1a2b3c4d5e6f"},
			{"job", "kubelet-cadvisor"}, {"instance", "[fd00:10:244:123:4567:89ab:cdef:1234]:10250"}, {"node", long('n')},
		},
	}
	clusterID := long('k')
	for name, labels := range cases {
		raw := encodeWriteRequest(t, []tSeries{{Labels: labels, Samples: []tSample{{1, 1}}}}, nil)
		out, st, err := rewrite(raw, clusterID, make([]byte, 0, outputBound(len(raw), 1, clusterID)), writeProxyPolicy)
		if err != nil || st.Series != 1 {
			t.Fatalf("%s: rewrite = %+v, %v", name, st, err)
		}
		labelsPart, _, err := nextSeries(out)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d label bytes", name, len(labelsPart))
		// 留出一成余量：采集侧多一两个标签也不会把目录的序列挡在外面。
		if len(labelsPart)*10 > MaxSeriesLabelBytes*9 {
			t.Errorf("%s: %d label bytes, too close to MaxSeriesLabelBytes %d", name, len(labelsPart), MaxSeriesLabelBytes)
		}
	}
}

// TestSeriesBudgetLongLivedSeries：长期存在的序列每个天窗口只记一次。一个集群 80 条一直在的序列每小时
// 照写，另有每小时 2 条新序列（Pod 换代）：30 个小时里一条也不丢，天窗口滚动之后照常。若天预算按
// “每小时新进小时窗口的序列”累计，第二个小时就会用完。
func TestSeriesBudgetLongLivedSeries(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 100
	l.MaxClusterSeriesPerDay = 150
	h := newProxyHarness(t, l)
	ctx := context.Background()
	for hour := range 30 {
		raw := slices.Concat(seriesRaw("up", "x", "steady-", 0, 80), seriesRaw("up", "x", fmt.Sprintf("churn-%d-", hour), 0, 2))
		res := h.p.Write(ctx, member1, rwHeaders(), bytes.NewReader(snappy.Encode(nil, raw)))
		if res.Code != http.StatusNoContent || res.Series != 82 || res.DroppedTotal() != 0 {
			t.Fatalf("hour %d: %+v", hour, res)
		}
		// 天窗口从第 0 小时起，第 24 小时滚动：之前累计 80 + 2·(hour+1) 条，之后从 82 条重新算起。
		wantDay := 80 + 2*(hour%24+1)
		if res.series.hourSeries != 82 || res.series.daySeries != wantDay {
			t.Fatalf("hour %d: %d series in the hour window, %d in the day window, want 82 and %d",
				hour, res.series.hourSeries, res.series.daySeries, wantDay)
		}
		h.clock.Advance(hourWindow)
	}
}

// TestSeriesBudgetHourlyDistinct：天窗口里已有的序列每个小时窗口仍要各占一份小时预算，与后端的小时
// 过滤器一样（它对每条写进来的序列都记）。否则一个集群攒满天预算之后，每小时都能把整个天预算的
// 序列写进后端的小时过滤器，超过它的四分之一（检查点 1 复审建议的“小时预算只限新进天窗口的序列”
// 就会这样）。
func TestSeriesBudgetHourlyDistinct(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 10
	l.MaxClusterSeriesPerDay = 30
	h := newProxyHarness(t, l)
	ctx := context.Background()
	write := func(raw []byte) Result {
		t.Helper()
		res := h.p.Write(ctx, member1, rwHeaders(), bytes.NewReader(snappy.Encode(nil, raw)))
		if res.Code != http.StatusNoContent {
			t.Fatalf("result = %+v", res)
		}
		return res
	}
	if res := write(seriesRaw("up", "x", "a", 0, 10)); res.Series != 10 {
		t.Fatalf("hour 0: %+v", res)
	}
	h.clock.Advance(hourWindow)
	if res := write(seriesRaw("up", "x", "b", 0, 10)); res.Series != 10 || res.series.daySeries != 20 {
		t.Fatalf("hour 1: %+v", res)
	}
	h.clock.Advance(hourWindow)
	calls := len(h.backend.calls())
	res := write(slices.Concat(seriesRaw("up", "x", "a", 0, 10), seriesRaw("up", "x", "b", 0, 10)))
	if res.Series != 10 || res.Dropped[DropCardinality] != 10 || !res.series.hourLimit || res.series.dayLimit ||
		res.series.hourSeries != 10 || res.series.daySeries != 20 {
		t.Fatalf("hour 2, all known series: %+v", res)
	}
	if got := backendSeries(t, h.backend.calls()[calls:])[string(member1)]; len(got) != 10 {
		t.Fatalf("backend got %d distinct series of member1 in hour 2, want its hourly budget 10", len(got))
	}
}

// TestSeriesBudgetDayRollClearsHour：天窗口过期时小时窗口跟着清空，小时窗口里的序列在新的一天里照样
// 计入天预算，不能借着还没过期的小时窗口免记。
func TestSeriesBudgetDayRollClearsHour(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 10
	l.MaxClusterSeriesPerDay = 15
	h := newProxyHarness(t, l)
	ctx := context.Background()
	write := func() Result {
		t.Helper()
		res := h.p.Write(ctx, member1, rwHeaders(), bytes.NewReader(snappy.Encode(nil, seriesRaw("up", "x", "a", 0, 10))))
		if res.Code != http.StatusNoContent || res.Series != 10 {
			t.Fatalf("result = %+v", res)
		}
		return res
	}
	write()
	// 23 小时 30 分：小时窗口重新开始（到 24 小时 30 分才过期），天窗口还在。
	h.clock.Advance(dayWindow - 30*time.Minute)
	write()
	// 24 小时：天窗口过期，小时窗口虽未到期也一起清空，十条序列重新计入新的天窗口。
	h.clock.Advance(30 * time.Minute)
	if res := write(); res.series.hourSeries != 10 || res.series.daySeries != 10 {
		t.Fatalf("after the day window expired: %d series in the hour window, %d in the day window", res.series.hourSeries, res.series.daySeries)
	}
	if got := h.p.series.tracked.Load(); got != 20 {
		t.Fatalf("tracked = %d, want 20", got)
	}
}

// TestSeriesBudgetDailyFlood 是检查点 1 复审的回归测试：只有每小时的预算时，窗口每小时从零开始，
// member1 每个模拟小时送 60000 条新序列，24 小时里有 120 万条不同的新序列到达后端，是后端每天上限
// （默认 300000，旧默认 600000）的几倍，一个集群就能占满它，那一天里所有集群的新序列都在后端被丢掉。
// 现在一天里后端收到的 member1 的不同序列恰好是它的天预算，其中每个小时至多一个小时预算；多出的计入
// reason="cardinality"，请求照常 204。member2 每小时照写的序列一条不少。天窗口滚动之后 member1 又
// 只能写一个小时预算的量。
func TestSeriesBudgetDailyFlood(t *testing.T) {
	l := DefaultLimits()
	h := newProxyHarness(t, l)
	attacker := h.p.MachineHandler(principalOf(member1))
	victim := h.p.MachineHandler(principalOf(member2))
	before := metricValue(t, "matr_observability_write_dropped_total", "reason", "cardinality")
	victimBody := snappy.Encode(nil, slices.Concat(seriesRaw("up", "job", "kubelet-", 0, 3),
		seriesRaw("pod_memory_working_set_bytes", "pod", "p-", 0, 200)))
	const perHour = 60000
	seen := map[string]bool{}
	hour := func(i int) (fresh int) {
		t.Helper()
		calls := len(h.backend.calls())
		body := snappy.Encode(nil, seriesRaw("up", "x", fmt.Sprintf("h%d-", i), 0, perHour))
		if w := serve(attacker, machineRequest(http.MethodPost, rwHeaders(), body)); w.Code != http.StatusNoContent {
			t.Fatalf("hour %d: code %d, body %s", i, w.Code, w.Body)
		}
		h.clock.Advance(10 * time.Second)
		if w := serve(victim, machineRequest(http.MethodPost, rwHeaders(), victimBody)); w.Code != http.StatusNoContent {
			t.Fatalf("hour %d: member2 code %d", i, w.Code)
		}
		got := backendSeries(t, h.backend.calls()[calls:])
		if n := len(got[string(member1)]); n > l.MaxClusterSeriesPerHour {
			t.Fatalf("hour %d: backend got %d distinct series of member1, over its hourly budget", i, n)
		}
		if n := len(got[string(member2)]); n != 203 {
			t.Fatalf("hour %d: backend got %d series of member2, want 203", i, n)
		}
		for s := range got[string(member1)] {
			if !seen[s] {
				seen[s] = true
				fresh++
			}
		}
		h.clock.Advance(hourWindow - 10*time.Second)
		return fresh
	}
	total := 0
	for i := range 24 {
		total += hour(i)
	}
	if total != l.MaxClusterSeriesPerDay {
		t.Fatalf("one cluster pushed %d distinct new series in a day, want its daily budget %d", total, l.MaxClusterSeriesPerDay)
	}
	if d := metricValue(t, "matr_observability_write_dropped_total", "reason", "cardinality") - before; d != float64(24*perHour-total) {
		t.Fatalf("dropped_total{reason=cardinality} grew by %v, want %d", d, 24*perHour-total)
	}
	// 第 24 小时：天窗口从第一次写入算起刚好过期，又只能写一个小时预算的量。
	if fresh := hour(24); fresh != l.MaxClusterSeriesPerHour {
		t.Fatalf("after the day window rolled over: %d new series, want the hourly budget %d", fresh, l.MaxClusterSeriesPerHour)
	}
}
