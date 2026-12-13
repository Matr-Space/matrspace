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

// 按集群限制序列基数（S15）：指标名的白名单、每集群每小时的序列预算、合计的上限。

import (
	"bytes"
	"context"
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
// 一小时之后窗口滚动，预算从零算起。告警日志每集群每分钟至多一条。
func TestSeriesBudgetPerCluster(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 10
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
		warn[0]["clusterLimitReached"] != true || warn[0]["globalLimitReached"] != false || warn[0]["clusterSeries"] != float64(10) {
		t.Fatalf("series limit warnings = %v", warn)
	}
	audit := h.logs.withMsg("observability.write")
	if audit[0]["series"] != float64(10) || audit[0]["dropped"] != float64(5) {
		t.Fatalf("audit = %v", audit[0])
	}

	// 一小时之内：新序列仍被丢掉。到一小时：窗口滚动，新的 10 条写入。
	h.clock.Advance(seriesWindow - time.Second)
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

// TestSeriesBudgetGlobalLimit：所有集群合计记着的序列到了 MaxTrackedSeries，任何集群的新序列都丢掉；
// 已在窗口里的序列照常写入；一个集群的窗口滚动或过期后，它占的份额还回来。
func TestSeriesBudgetGlobalLimit(t *testing.T) {
	l := DefaultLimits()
	l.MaxClusterSeriesPerHour = 10
	l.MaxTrackedSeries = 15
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
	if res := write(member1, "a", 0, 10); res.Series != 10 {
		t.Fatalf("member1: %+v", res)
	}
	h.clock.Advance(10 * time.Minute)
	res := write(member2, "a", 0, 10)
	if res.Series != 5 || res.Dropped[DropCardinality] != 5 || !res.series.globalLimit || res.series.clusterLimit {
		t.Fatalf("member2 over the global limit: %+v", res)
	}
	if got := h.p.series.tracked.Load(); got != 15 {
		t.Fatalf("tracked = %d, want 15", got)
	}
	if g := gaugeValue(t, "matr_observability_write_tracked_series"); g != 15 {
		t.Fatalf("tracked_series gauge = %v, want 15", g)
	}
	warn := h.logs.withMsg("observability.write.seriesLimited")
	if len(warn) != 1 || warn[0]["globalLimitReached"] != true || warn[0]["clusterLimitReached"] != false {
		t.Fatalf("warnings = %v", warn)
	}
	// member1 的已有序列照常写入。
	if res := write(member1, "a", 0, 10); res.Series != 10 {
		t.Fatalf("member1's known series: %+v", res)
	}
	// member1 的窗口滚动（它的第一次写入在 70 分钟前）：份额还回来，member2 补齐自己的预算。
	h.clock.Advance(seriesWindow - 10*time.Minute)
	if res := write(member1, "c", 0, 1); res.Series != 1 {
		t.Fatalf("member1 after its window: %+v", res)
	}
	if res := write(member2, "a", 0, 10); res.Series != 10 || res.DroppedTotal() != 0 {
		t.Fatalf("member2 after member1's window rolled over: %+v", res)
	}
	if got := h.p.series.tracked.Load(); got != 11 {
		t.Fatalf("tracked = %d, want 11", got)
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

// TestSeriesBudgetSweep：窗口过期之后不再写的集群在下一次清理时删掉，它记着的序列从合计里减去，哈希表
// 随之放掉；表的大小随最近一小时里写过的集群变化。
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
	if n, tracked := len(h.p.series.clusters), h.p.series.tracked.Load(); n != 20 || tracked != 2000 {
		t.Fatalf("%d entries, %d tracked", n, tracked)
	}
	// 一小时零一分钟之后，只有 member1 还在写：其余 20 个集群的记录在清理时删掉。
	h.clock.Advance(seriesWindow + time.Minute)
	body := snappy.Encode(nil, seriesRaw("up", "x", "", 0, 3))
	if res := h.p.Write(ctx, member1, rwHeaders(), bytes.NewReader(body)); res.Series != 3 {
		t.Fatalf("member1: %+v", res)
	}
	h.p.series.mu.Lock()
	n := len(h.p.series.clusters)
	_, kept := h.p.series.clusters[member1]
	h.p.series.mu.Unlock()
	if n != 1 || !kept || h.p.series.tracked.Load() != 3 {
		t.Fatalf("after a sweep: %d entries (member1 kept %v), %d tracked", n, kept, h.p.series.tracked.Load())
	}
}

// TestSeriesBudgetConcurrent：多个集群并发写入，期间窗口滚动、清理删记录（-race 下跑）。结束时合计
// 恰好等于各集群窗口里的序列数之和，且每个集群都不超过自己的预算、合计不超过上限。
func TestSeriesBudgetConcurrent(t *testing.T) {
	const perCluster, global, clusters, rounds = 300, 2000, 8, 40
	lim := newSeriesLimiter(perCluster, global)
	var clockMu sync.Mutex
	now := time.Unix(1765353600, 0)
	tick := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(97 * time.Second) // 四十轮约一小时，窗口与清理都会发生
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
				out, _, err := rewrite(raw, string(id), make([]byte, 0, len(raw)+200*seriesGrowth(string(id))), catalogAllowlist)
				if err != nil {
					errs <- err
					return
				}
				kept, res, err := lim.admit(id, tick(), out)
				if err != nil {
					errs <- err
					return
				}
				if res.clusterSeries > perCluster {
					errs <- fmt.Errorf("%s holds %d series, over its budget", id, res.clusterSeries)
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
	for _, cs := range lim.clusters {
		cs.mu.Lock()
		sum += cs.set.n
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
	lim := newSeriesLimiter(1, 1)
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
			lim := newSeriesLimiter(10, 10)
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
// 序列每批照常写入。member2 同时写入的序列一条不少。一小时后窗口滚动，member1 只能再写一个预算的量。
// 网关为此占的内存不超过两个窗口的哈希表。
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

	// 一小时后窗口滚动：member1 再写一个预算的量，不多。
	h.clock.Advance(seriesWindow)
	flood(1, 2)
	got = backendSeries(t, h.backend.calls())
	if n := len(got[string(member1)]); n != 2*l.MaxClusterSeriesPerHour-3 {
		t.Fatalf("after the window rolled over: %d distinct series of member1, want %d", n, 2*l.MaxClusterSeriesPerHour-3)
	}
	if a, bound := h.p.series.allocated.Load(), 2*seriesSetBound(l.MaxClusterSeriesPerHour)+2*seriesSetBound(203); a > bound {
		t.Fatalf("the series budget allocated %d bytes, over %d", a, bound)
	}
}

// FuzzSeriesBudget：对任意输入，写入代理的改写（带白名单）成功时，按预算筛不出错，筛后仍是合法的
// WriteRequest，每条序列的指标名都在白名单里，留下的与丢掉的条数对得上；筛后的报文再筛一次一条也
// 不丢（留下的序列都在窗口里）。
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
		out, st, err := rewrite(in, testClusterID, make([]byte, 0, outputBound(len(in), growable, testClusterID)), catalogAllowlist)
		if err != nil {
			return
		}
		if st.In != in2 || st.Series+st.DroppedTotal() != st.In {
			t.Fatalf("inconsistent stats %+v", st)
		}
		lim := newSeriesLimiter(budget, budget)
		now := time.Unix(1765353600, 0)
		kept, res, err := lim.admit(member1, now, out)
		if err != nil {
			t.Fatalf("admit on rewrite output: %v", err)
		}
		series := assertSingleClusterID(t, kept, testClusterID)
		if len(series)+res.dropped != st.Series || res.clusterSeries > budget {
			t.Fatalf("kept %d + dropped %d != %d series; %d in the window", len(series), res.dropped, st.Series, res.clusterSeries)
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
