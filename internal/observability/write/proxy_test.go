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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/klauspost/compress/snappy"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/observability/backend"
	"matrspace.com/matrspace/internal/requestid"
)

const (
	member1 assertion.ClusterID = "c-0000000000a1"
	member2 assertion.ClusterID = "c-0000000000b2"
)

// fakeBackend 记录收到的写入，按 respond 回应。
type fakeBackend struct {
	mu      sync.Mutex
	bodies  [][]byte
	code    int
	err     error
	block   chan struct{} // 不为空时 Write 等它关闭
	entered chan struct{} // 不为空时 Write 进来先发一个信号
}

func (f *fakeBackend) Write(ctx context.Context, body []byte) (int, error) {
	if f.entered != nil {
		f.entered <- struct{}{}
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bodies = append(f.bodies, bytes.Clone(body))
	if f.err != nil {
		return f.code, f.err
	}
	if f.code == 0 {
		return http.StatusNoContent, nil
	}
	return f.code, nil
}

func (f *fakeBackend) calls() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies
}

// fakeClusters 按集群 ID 给出可写状态。
type fakeClusters map[assertion.ClusterID]error

func (f fakeClusters) Writable(id assertion.ClusterID) error {
	if err, ok := f[id]; ok {
		return err
	}
	return ErrClusterUnknown
}

// logSink 收集 funcr 输出的结构化日志。
type logSink struct {
	mu    sync.Mutex
	lines []map[string]any
}

func (s *logSink) logger() logr.Logger {
	return funcr.NewJSON(func(obj string) {
		var m map[string]any
		if err := json.Unmarshal([]byte(obj), &m); err != nil {
			panic(err)
		}
		s.mu.Lock()
		s.lines = append(s.lines, m)
		s.mu.Unlock()
	}, funcr.Options{})
}

func (s *logSink) withMsg(msg string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, l := range s.lines {
		if l["msg"] == msg {
			out = append(out, l)
		}
	}
	return out
}

type proxyHarness struct {
	p        *Proxy
	backend  *fakeBackend
	clusters fakeClusters
	logs     *logSink
	clock    *testClock
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newProxyHarness(t *testing.T, l Limits) *proxyHarness {
	t.Helper()
	h := &proxyHarness{
		backend:  &fakeBackend{},
		clusters: fakeClusters{member1: nil, member2: nil},
		logs:     &logSink{},
		clock:    &testClock{t: time.Unix(1765353600, 0)},
	}
	p, err := NewProxy(h.backend, h.clusters, l, h.logs.logger())
	if err != nil {
		t.Fatal(err)
	}
	p.now = h.clock.Now
	h.p = p
	return h
}

func rwHeaders() http.Header {
	return http.Header{
		"Content-Type":                      {"application/x-protobuf"},
		"Content-Encoding":                  {"snappy"},
		"X-Prometheus-Remote-Write-Version": {"0.1.0"},
	}
}

// spoofBody 是一个想冒充 member2 的报文：自带 cluster_id 与 cluster（规格 X2 §10.3 E1 的单元版）。
// 合成的序列用白名单里的指标名 up、另带一个 matr_e2e 标签区分：写入代理只把固定查询目录引用的指标与
// up 写进后端（S15），E1 原来的 matr_e2e_spoof 会被当作 not_in_catalog 丢掉（见
// TestUnlistedMetricsDropped）。
func spoofBody(t testing.TB) []byte {
	t.Helper()
	return snappy.Encode(nil, encodeWriteRequest(t, []tSeries{
		{
			Labels:  []tLabel{{"__name__", "up"}, {"matr_e2e", "spoof"}, {"cluster_id", string(member2)}, {"cluster", "member-2"}},
			Samples: []tSample{{1, 1765353600000}},
		},
		{Labels: []tLabel{{"__name__", "up"}, {"job", "kubelet"}}, Samples: []tSample{{1, 1765353600000}}},
	}, nil))
}

func machineRequest(method string, h http.Header, body []byte) *http.Request {
	r := httptest.NewRequest(method, "/agent/v1/metrics/write", bytes.NewReader(body))
	r.Header = h
	return r
}

func principalOf(id assertion.ClusterID) ClusterPrincipalFunc {
	return func(*http.Request) (assertion.ClusterID, bool) { return id, id != "" }
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLimitsValidate(t *testing.T) {
	if err := DefaultLimits().Validate(); err != nil {
		t.Fatalf("default limits: %v", err)
	}
	mutate := []func(*Limits){
		func(l *Limits) { l.MaxBodyBytes = 0 },
		func(l *Limits) { l.MaxDecodedBytes = -1 },
		func(l *Limits) { l.MaxSeries = 0 },
		func(l *Limits) { l.BytesPerSecond = 0 },
		func(l *Limits) { l.Burst = 0 },
		func(l *Limits) { l.MaxInFlightPerCluster = 0 },
		func(l *Limits) { l.MemoryBudgetBytes = 0 },
		func(l *Limits) { l.MaxClusterSeriesPerHour = 0 },
		func(l *Limits) { l.MaxClusterSeriesPerDay = 0 },
		func(l *Limits) { l.MaxTrackedSeries = -1 },
		func(l *Limits) { l.Burst = l.MaxBodyBytes - 1 },
		// 一个集群的序列预算超过合计的上限：合计先用完，单集群的预算形同虚设。
		func(l *Limits) { l.MaxClusterSeriesPerHour = l.MaxTrackedSeries + 1 },
		// 一个集群用满两个预算要占小时与天各一份，合计放不下也一样（S15）。
		func(l *Limits) { l.MaxTrackedSeries = l.MaxClusterSeriesPerHour + l.MaxClusterSeriesPerDay - 1 },
		// 每天的预算小于每小时的：小时窗口里的序列总在天窗口里，小时预算永远用不满。
		func(l *Limits) { l.MaxClusterSeriesPerDay = l.MaxClusterSeriesPerHour - 1 },
		// 合计的上限大到序列预算的哈希表能吃掉网关的大半内存。
		func(l *Limits) { l.MaxTrackedSeries = maxTrackedSeriesLimit + 1 },
		// 最大的请求放不进内存预算：它会永远等不到预留。
		func(l *Limits) { l.MemoryBudgetBytes = l.maxRequestCost() - 1 },
		func(l *Limits) { l.MaxDecodedBytes = maxLimitBytes + 1; l.MemoryBudgetBytes = 1 << 40 },
		// 序列数上限大到改写输出超出 snappy 块的长度上限：成本按无穷大算，不能因溢出而通过。
		func(l *Limits) {
			l.MaxDecodedBytes = maxLimitBytes
			l.MaxSeries = 1 << 40
			l.MemoryBudgetBytes = 1 << 62
		},
	}
	for i, m := range mutate {
		l := DefaultLimits()
		m(&l)
		if err := l.Validate(); err == nil {
			t.Errorf("case %d: invalid limits %+v accepted", i, l)
		}
		if _, err := NewProxy(&fakeBackend{}, fakeClusters{}, l, logr.Discard()); err == nil {
			t.Errorf("case %d: NewProxy accepted invalid limits", i)
		}
	}
	if _, err := NewProxy(nil, fakeClusters{}, DefaultLimits(), logr.Discard()); err == nil {
		t.Error("NewProxy accepted a nil backend")
	}
	// 预算恰好等于最大请求的成本是合法的。
	l := DefaultLimits()
	l.MemoryBudgetBytes = l.maxRequestCost()
	if err := l.Validate(); err != nil {
		t.Errorf("budget equal to the largest request: %v", err)
	}
	// 默认的预算放得下最大的请求，且离网关容器的 512 MiB 上限足够远。
	if d := DefaultLimits(); d.maxRequestCost() > d.MemoryBudgetBytes || d.MemoryBudgetBytes > 128<<20 {
		t.Errorf("default budget %d, largest request %d", d.MemoryBudgetBytes, d.maxRequestCost())
	}
	// 合计的上限可以取到最大值，恰好放得下一个集群的两个预算也合法；默认的序列预算记满时，哈希表
	// 每条至多约 22 字节，合计约 21 MiB（S15，Limits 的说明）。
	l = DefaultLimits()
	l.MaxTrackedSeries = maxTrackedSeriesLimit
	if err := l.Validate(); err != nil {
		t.Errorf("tracked series at its maximum: %v", err)
	}
	l = DefaultLimits()
	l.MaxClusterSeriesPerDay = l.MaxClusterSeriesPerHour
	l.MaxTrackedSeries = 2 * l.MaxClusterSeriesPerHour
	if err := l.Validate(); err != nil {
		t.Errorf("tracked series equal to one cluster's budgets: %v", err)
	}
	if d := DefaultLimits(); seriesSetBound(d.MaxTrackedSeries)/2 > 22*int64(d.MaxTrackedSeries) || 22*int64(d.MaxTrackedSeries) > 22<<20 {
		t.Errorf("a full default series budget holds up to %d bytes of hash tables", 22*int64(d.MaxTrackedSeries))
	}
}

// TestCheckOrder 按规格 §4.2 的顺序逐项核对失败码：每个用例同时违反排在它后面的检查，结果必须是
// 排在前面的那个码，而且后端一次也没被调用。
func TestCheckOrder(t *testing.T) {
	small := DefaultLimits()
	small.MaxBodyBytes = 1 << 10
	small.Burst = 4 << 10
	small.BytesPerSecond = 1

	bomb := protoVarintBody(1<<31, 16)                                         // snappy 头声称 2 GiB
	justOver := protoVarintBody(uint64(DefaultLimits().MaxDecodedBytes)+1, 16) // 比解压后的上限多一个字节
	notSnappy := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}
	notProto := snappy.Encode(nil, []byte{0x0a, 0x05, 0x01})
	tooBig := bytes.Repeat([]byte{0}, int(small.MaxBodyBytes)+1)
	gone := assertion.ClusterID("c-deleted")

	withHeader := func(k string, vs ...string) http.Header {
		h := rwHeaders()
		if vs == nil {
			h.Del(k)
		} else {
			h[k] = vs
		}
		return h
	}
	cases := []struct {
		name       string
		id         assertion.ClusterID
		method     string
		h          http.Header
		body       []byte
		limits     Limits
		wantCode   int
		wantRetry  string
		wantReason metav1.StatusReason
	}{
		{"no principal", "", http.MethodPost, rwHeaders(), tooBig, small, 403, "", metav1.StatusReasonForbidden},
		{"method", member1, http.MethodPut, withHeader("Content-Encoding", "zstd"), tooBig, small, 405, "", metav1.StatusReasonMethodNotAllowed},
		{"invalid cluster ID", "Hub_Cluster", http.MethodPost, withHeader("Content-Encoding", "zstd"), tooBig, small, 503, "10", metav1.StatusReasonServiceUnavailable},
		{"GET", member1, http.MethodGet, rwHeaders(), nil, small, 405, "", metav1.StatusReasonMethodNotAllowed},
		{"no encoding", member1, http.MethodPost, withHeader("Content-Encoding"), tooBig, small, 415, "", metav1.StatusReasonUnsupportedMediaType},
		{"zstd (VictoriaMetrics protocol)", member1, http.MethodPost, withHeader("Content-Encoding", "zstd"), tooBig, small, 415, "", metav1.StatusReasonUnsupportedMediaType},
		{"gzip", member1, http.MethodPost, withHeader("Content-Encoding", "gzip"), nil, small, 415, "", ""},
		{"stacked encodings", member1, http.MethodPost, withHeader("Content-Encoding", "snappy, gzip"), nil, small, 415, "", ""},
		{"two encoding headers", member1, http.MethodPost, withHeader("Content-Encoding", "snappy", "snappy"), nil, small, 415, "", ""},
		{"no content type", member1, http.MethodPost, withHeader("Content-Type"), tooBig, small, 415, "", ""},
		{"remote write 2.0", member1, http.MethodPost, withHeader("Content-Type", "application/x-protobuf;proto=io.prometheus.write.v2.Request"), tooBig, small, 415, "", ""},
		{"json", member1, http.MethodPost, withHeader("Content-Type", "application/json"), nil, small, 415, "", ""},
		{"bad media type", member1, http.MethodPost, withHeader("Content-Type", "application/x-protobuf; ="), nil, small, 415, "", ""},
		{"body too large", gone, http.MethodPost, rwHeaders(), tooBig, small, 413, "", metav1.StatusReasonRequestEntityTooLarge},
		{"decompression bomb", gone, http.MethodPost, rwHeaders(), bomb, DefaultLimits(), 413, "", metav1.StatusReasonRequestEntityTooLarge},
		{"decoded one byte over", gone, http.MethodPost, rwHeaders(), justOver, DefaultLimits(), 413, "", ""},
		{"not snappy", gone, http.MethodPost, rwHeaders(), notSnappy, DefaultLimits(), 400, "", metav1.StatusReasonBadRequest},
		{"not a WriteRequest", gone, http.MethodPost, rwHeaders(), notProto, DefaultLimits(), 400, "", ""},
		{"cluster gone", gone, http.MethodPost, rwHeaders(), spoofBody(t), DefaultLimits(), 403, "", metav1.StatusReasonForbidden},
		{"accepted with proto parameter", member1, http.MethodPost,
			withHeader("Content-Type", "Application/X-Protobuf; proto=prometheus.WriteRequest"), spoofBody(t), DefaultLimits(), 204, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newProxyHarness(t, tc.limits)
			w := serve(h.p.MachineHandler(principalOf(tc.id)), machineRequest(tc.method, tc.h, tc.body))
			if w.Code != tc.wantCode {
				t.Fatalf("code = %d, want %d; body %s", w.Code, tc.wantCode, w.Body)
			}
			if got := w.Header().Get("Retry-After"); got != tc.wantRetry {
				t.Errorf("Retry-After = %q, want %q", got, tc.wantRetry)
			}
			if tc.wantCode == 204 {
				if w.Body.Len() != 0 {
					t.Errorf("204 with a body: %q", w.Body)
				}
				return
			}
			if tc.wantCode == 405 && w.Header().Get("Allow") != http.MethodPost {
				t.Errorf("405 without Allow: POST")
			}
			var st metav1.Status
			if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.Kind != "Status" || int(st.Code) != tc.wantCode {
				t.Fatalf("body is not a Status for %d: %s (%v)", tc.wantCode, w.Body, err)
			}
			if tc.wantReason != "" && st.Reason != tc.wantReason {
				t.Errorf("reason = %q, want %q", st.Reason, tc.wantReason)
			}
			if n := len(h.backend.calls()); n != 0 {
				t.Errorf("backend called %d times for a rejected request", n)
			}
		})
	}
}

// protoVarintBody 造一个 snappy 块：头部声称解压后有 n 字节，后面跟 pad 个字面量字节。
func protoVarintBody(n uint64, pad int) []byte {
	var b []byte
	for n >= 0x80 {
		b = append(b, byte(n)|0x80)
		n >>= 7
	}
	b = append(b, byte(n))
	return append(b, make([]byte, pad)...)
}

// TestDecompressionBombDoesNotAllocate：snappy 头声称的大小超过上限时，不按它分配内存。
func TestDecompressionBombDoesNotAllocate(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	body := protoVarintBody(1<<31, 64)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(body))
	runtime.ReadMemStats(&after)
	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code = %d", res.Code)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 1<<20 {
		t.Fatalf("allocated %d bytes for a %d-byte bomb", grew, len(body))
	}
}

func TestTooManySeries(t *testing.T) {
	l := DefaultLimits()
	l.MaxSeries = 1
	h := newProxyHarness(t, l)
	res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(spoofBody(t)))
	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code = %d", res.Code)
	}
}

// TestRateLimitPerCluster：令牌桶按集群分开，按压缩后的字节计；429 带 Retry-After: 5。
func TestRateLimitPerCluster(t *testing.T) {
	body := spoofBody(t)
	l := DefaultLimits()
	l.MaxBodyBytes = int64(len(body))
	l.Burst = int64(2 * len(body))
	l.BytesPerSecond = int64(len(body)) // 每秒回一个请求的量
	h := newProxyHarness(t, l)
	handler := h.p.MachineHandler(principalOf(member1))
	send := func(id assertion.ClusterID) *httptest.ResponseRecorder {
		return serve(h.p.MachineHandler(principalOf(id)), machineRequest(http.MethodPost, rwHeaders(), body))
	}
	for i := range 2 {
		if w := serve(handler, machineRequest(http.MethodPost, rwHeaders(), body)); w.Code != 204 {
			t.Fatalf("request %d within the burst: %d", i, w.Code)
		}
	}
	w := send(member1)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "5" {
		t.Fatalf("over the burst: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	if w := send(member2); w.Code != 204 {
		t.Fatalf("another cluster is limited by member1's bucket: %d", w.Code)
	}
	h.clock.Advance(time.Second)
	if w := send(member1); w.Code != 204 {
		t.Fatalf("after refill: %d", w.Code)
	}
	if w := send(member1); w.Code != http.StatusTooManyRequests {
		t.Fatalf("refill is faster than the configured rate: %d", w.Code)
	}

	// 空闲一分钟后桶回满，清理把它删掉；表的大小不随历史上的集群增长。
	h.clock.Advance(time.Hour)
	send(member2)
	h.p.mu.Lock()
	_, kept1 := h.p.buckets[member1]
	n := len(h.p.buckets)
	h.p.mu.Unlock()
	if kept1 || n != 1 {
		t.Fatalf("after a sweep: member1 kept %v, %d buckets", kept1, n)
	}
}

// TestSpoofedLabelsOverwritten 是规格 §10.3 E1 的单元版：member1 的凭据写入带 member2 标签的数据，
// 后端收到的每条序列都只有 cluster_id=member1；审计日志记采集器主体与经由的 agent，并有每分钟至多
// 一条的冒充告警。
func TestSpoofedLabelsOverwritten(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	handler := h.p.MachineHandler(principalOf(member1))
	r := machineRequest(http.MethodPost, rwHeaders(), spoofBody(t))
	r = r.WithContext(requestid.With(r.Context(), "rid-1"))
	if w := serve(handler, r); w.Code != 204 {
		t.Fatalf("code = %d, body %s", w.Code, w.Body)
	}
	calls := h.backend.calls()
	if len(calls) != 1 {
		t.Fatalf("backend got %d writes", len(calls))
	}
	decoded, err := snappy.Decode(nil, calls[0])
	if err != nil {
		t.Fatalf("backend body is not snappy: %v", err)
	}
	series := assertSingleClusterID(t, decoded, string(member1))
	if len(series) != 2 {
		t.Fatalf("backend got %d series", len(series))
	}
	decodeWriteRequest(t, decoded) // 官方实现也能解开

	audit := h.logs.withMsg("observability.write")
	if len(audit) != 1 {
		t.Fatalf("got %d audit lines", len(audit))
	}
	want := map[string]any{
		"principal": "matr:collector:" + string(member1), "via": "matr:agent:" + string(member1),
		"requestID": "rid-1", "code": float64(204), "series": float64(2), "relabeled": float64(1), "dropped": float64(0),
	}
	for k, v := range want {
		if audit[0][k] != v {
			t.Errorf("audit %s = %v, want %v", k, audit[0][k], v)
		}
	}
	if warn := h.logs.withMsg("observability.write.reservedLabelsOverwritten"); len(warn) != 1 || warn[0]["principal"] != "matr:collector:"+string(member1) {
		t.Fatalf("spoofing warnings = %v", warn)
	}
	// 一分钟之内再来：照常改写，不再告警；一分钟之后再告警一次。
	serve(handler, machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
	if n := len(h.logs.withMsg("observability.write.reservedLabelsOverwritten")); n != 1 {
		t.Fatalf("got %d warnings within a minute", n)
	}
	h.clock.Advance(time.Minute)
	serve(handler, machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
	if n := len(h.logs.withMsg("observability.write.reservedLabelsOverwritten")); n != 2 {
		t.Fatalf("got %d warnings after a minute", n)
	}
}

func TestHubRelayVia(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	res := h.p.Write(WithVia(context.Background(), ViaHubRelay), member1, rwHeaders(), bytes.NewReader(spoofBody(t)))
	if res.Code != 204 || res.Series != 2 || res.Relabeled != 1 {
		t.Fatalf("result = %+v", res)
	}
	if audit := h.logs.withMsg("observability.write"); len(audit) != 1 || audit[0]["via"] != ViaHubRelay {
		t.Fatalf("audit = %v", audit)
	}
}

func TestClusterNotWritable(t *testing.T) {
	cases := []struct {
		err       error
		wantCode  int
		wantRetry string
	}{
		{ErrClusterUnknown, 403, ""},
		{ErrClusterDeleting, 403, ""},
		{fmt.Errorf("cluster %q: %w", "m", ErrClusterIDConflict), 403, ""},
		{errors.New("cluster cache not synced"), 503, "10"},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			h := newProxyHarness(t, DefaultLimits())
			h.clusters[member1] = tc.err
			w := serve(h.p.MachineHandler(principalOf(member1)), machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
			if w.Code != tc.wantCode || w.Header().Get("Retry-After") != tc.wantRetry {
				t.Fatalf("code %d Retry-After %q, want %d %q", w.Code, w.Header().Get("Retry-After"), tc.wantCode, tc.wantRetry)
			}
			if len(h.backend.calls()) != 0 {
				t.Fatal("backend called for a cluster that may not write")
			}
		})
	}
}

func TestBackendResultMapping(t *testing.T) {
	cases := []struct {
		name      string
		code      int
		err       error
		wantCode  int
		wantRetry string
	}{
		{"204", 204, nil, 204, ""},
		{"200", 200, nil, 204, ""},
		{"400", 400, &backend.StatusError{Code: 400, Message: "bad"}, 400, ""},
		{"401", 401, &backend.StatusError{Code: 401}, 503, "10"},
		{"403", 403, &backend.StatusError{Code: 403}, 503, "10"},
		{"404", 404, &backend.StatusError{Code: 404}, 503, "10"},
		{"429", 429, &backend.StatusError{Code: 429}, 503, "10"},
		{"500", 500, &backend.StatusError{Code: 500}, 503, "10"},
		{"unavailable", 0, backend.ErrUnavailable, 503, "10"},
		{"timeout", 0, fmt.Errorf("%w: %w", backend.ErrUnavailable, context.DeadlineExceeded), 503, "10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newProxyHarness(t, DefaultLimits())
			h.backend.code, h.backend.err = tc.code, tc.err
			w := serve(h.p.MachineHandler(principalOf(member1)), machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
			if w.Code != tc.wantCode || w.Header().Get("Retry-After") != tc.wantRetry {
				t.Fatalf("code %d Retry-After %q, want %d %q", w.Code, w.Header().Get("Retry-After"), tc.wantCode, tc.wantRetry)
			}
			if strings.Contains(w.Body.String(), "bad") {
				t.Errorf("backend text leaked to the client: %s", w.Body)
			}
		})
	}
}

// TestAllDroppedSkipsBackend：没有留下任何序列时不调后端，回 204。
func TestAllDroppedSkipsBackend(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	body := snappy.Encode(nil, encodeWriteRequest(t, []tSeries{{Labels: []tLabel{{"job", "no-name"}}}}, nil))
	res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(body))
	if res.Code != 204 || res.Dropped[DropMissingName] != 1 || len(h.backend.calls()) != 0 {
		t.Fatalf("result %+v, backend calls %d", res, len(h.backend.calls()))
	}
}

// TestMaxBytesReader：外层（P2.1 的机器端点）用 http.MaxBytesReader 先拦下的请求体也是 413。
func TestMaxBytesReader(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 8)
		h.p.MachineHandler(principalOf(member1)).ServeHTTP(w, r)
	})
	w := serve(handler, machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code = %d", w.Code)
	}
}

func TestMetrics(t *testing.T) {
	h := newProxyHarness(t, DefaultLimits())
	before := map[string]float64{
		"204":       metricValue(t, "matr_observability_write_requests_total", "code", "204"),
		"415":       metricValue(t, "matr_observability_write_requests_total", "code", "415"),
		"relabeled": metricValue(t, "matr_observability_write_relabeled_total", "", ""),
		"series":    metricValue(t, "matr_observability_write_series_total", "", ""),
		"missing":   metricValue(t, "matr_observability_write_dropped_total", "reason", "missing_name"),
		"bytes":     metricValue(t, "matr_observability_write_bytes_total", "", ""),
	}
	body := snappy.Encode(nil, encodeWriteRequest(t, []tSeries{
		{Labels: []tLabel{{"__name__", "up"}, {"cluster", "x"}}},
		{Labels: []tLabel{{"job", "no-name"}}},
	}, nil))
	h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(body))
	h.p.Write(context.Background(), member1, http.Header{}, bytes.NewReader(body))
	delta := func(key, name, label, value string) float64 {
		return metricValue(t, name, label, value) - before[key]
	}
	checks := []struct {
		key, name, label, value string
		want                    float64
	}{
		{"204", "matr_observability_write_requests_total", "code", "204", 1},
		{"415", "matr_observability_write_requests_total", "code", "415", 1},
		{"relabeled", "matr_observability_write_relabeled_total", "", "", 1},
		{"series", "matr_observability_write_series_total", "", "", 1},
		{"missing", "matr_observability_write_dropped_total", "reason", "missing_name", 1},
		{"bytes", "matr_observability_write_bytes_total", "", "", float64(len(body))},
	}
	for _, c := range checks {
		if got := delta(c.key, c.name, c.label, c.value); got != c.want {
			t.Errorf("%s{%s=%q} grew by %v, want %v", c.name, c.label, c.value, got, c.want)
		}
	}
	// 每个丢弃原因从一开始就有序列（值可以是 0）。
	for r := range NumDropReasons {
		if !metricExists(t, "matr_observability_write_dropped_total", "reason", r.String()) {
			t.Errorf("dropped_total{reason=%q} is not pre-created", r)
		}
	}
}

func metricValue(t *testing.T, name, label, value string) float64 {
	t.Helper()
	v, _ := findMetric(t, name, label, value)
	return v
}

func metricExists(t *testing.T, name, label, value string) bool {
	t.Helper()
	_, ok := findMetric(t, name, label, value)
	return ok
}

func findMetric(t *testing.T, name, label, value string) (float64, bool) {
	t.Helper()
	mfs, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			match := label == ""
			for _, lp := range m.GetLabel() {
				if lp.GetName() == label && lp.GetValue() == value {
					match = true
				}
			}
			if match {
				return m.GetCounter().GetValue(), true
			}
		}
	}
	return 0, false
}

// --- 与真实的后端客户端一起：请求头不转发；后端 401 → 503 并重读凭据 ---

type countingSecrets struct {
	mu   sync.Mutex
	gets int
}

func (c *countingSecrets) Get(_ context.Context, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	c.mu.Lock()
	c.gets++
	c.mu.Unlock()
	obj.(*corev1.Secret).Data = map[string][]byte{"username": []byte("gw"), "password": []byte("pw")}
	return nil
}

func (c *countingSecrets) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return errors.New("not allowed")
}

func (c *countingSecrets) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets
}

func TestWithRealBackendClient(t *testing.T) {
	var mu sync.Mutex
	var got []*http.Request
	status := http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		got = append(got, r.Clone(context.Background()))
		code := status
		mu.Unlock()
		w.WriteHeader(code)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	secrets := &countingSecrets{}
	bc, err := backend.New(backend.Options{URL: u, AuthSecret: types.NamespacedName{Namespace: "ns", Name: "auth"}}, secrets, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProxy(bc, fakeClusters{member1: nil}, DefaultLimits(), logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	handler := p.MachineHandler(principalOf(member1))

	hdr := rwHeaders()
	hdr.Set("Authorization", "Bearer client-token")
	hdr.Set("Cookie", "matr_session=x")
	hdr.Set("X-Forwarded-For", "10.0.0.9")
	hdr.Set("X-Scope-OrgID", "tenant-b")
	hdr.Set("AccountID", "7")
	if w := serve(handler, machineRequest(http.MethodPost, hdr, spoofBody(t))); w.Code != 204 {
		t.Fatalf("code = %d, body %s", w.Code, w.Body)
	}
	mu.Lock()
	first := got[0]
	mu.Unlock()
	if first.URL.Path != backend.WritePath || first.URL.RawQuery != "" {
		t.Fatalf("backend request %s?%s", first.URL.Path, first.URL.RawQuery)
	}
	for _, k := range []string{"Cookie", "X-Forwarded-For", "X-Scope-Orgid", "Accountid"} {
		if first.Header.Get(k) != "" {
			t.Errorf("client header %s reached the backend", k)
		}
	}
	if a := first.Header.Get("Authorization"); !strings.HasPrefix(a, "Basic ") {
		t.Errorf("backend Authorization = %q, want the gateway's basic auth", a)
	}

	// 后端回 401：客户端得到 503 与 Retry-After，下一次调用重读凭据。
	mu.Lock()
	status = http.StatusUnauthorized
	mu.Unlock()
	w := serve(handler, machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "10" {
		t.Fatalf("401 from the backend: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	serve(handler, machineRequest(http.MethodPost, rwHeaders(), spoofBody(t)))
	if n := secrets.count(); n != 2 {
		t.Fatalf("secret read %d times, want 2 (the 401 forces one re-read)", n)
	}
}
