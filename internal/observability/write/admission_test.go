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

// 写入代理在规格 §4.2 之外加的几层：集群 ID 的检查、每集群的位置、读请求体的时限、内存预算。

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/klauspost/compress/snappy"

	"matrspace.com/matrspace/internal/assertion"
)

// lenBackend 只记收到的长度，不复制请求体（量内存时不把测试替身自己的分配算进去）。
type lenBackend struct {
	mu      sync.Mutex
	lens    []int
	delay   time.Duration // 不为 0 时每次写入耗时这么久（遵守 ctx）
	block   chan struct{} // 不为空时 Write 等它关闭
	entered chan struct{} // 不为空时 Write 进来先发一个信号
}

func (b *lenBackend) Write(ctx context.Context, body []byte) (int, error) {
	if b.entered != nil {
		b.entered <- struct{}{}
	}
	if b.block != nil {
		<-b.block
	}
	if b.delay > 0 {
		select {
		case <-time.After(b.delay):
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	b.mu.Lock()
	b.lens = append(b.lens, len(body))
	b.mu.Unlock()
	return http.StatusNoContent, nil
}

func (b *lenBackend) total() (n, sum int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, l := range b.lens {
		sum += l
	}
	return len(b.lens), sum
}

// maxZeroRunBody 是规格上限之内解压后最大的请求：一条序列，一个样本字段里是一长串 0，压缩后不到
// 1 MiB，解压后贴着 MaxDecodedBytes。
func maxZeroRunBody(t testing.TB, l Limits) []byte {
	t.Helper()
	name := wireField(1, wireLabel([]byte("__name__"), []byte("up")))
	raw := wireRequest(wireSeries(name, wireField(2, make([]byte, l.MaxDecodedBytes-64))))
	if int64(len(raw)) > l.MaxDecodedBytes {
		t.Fatalf("test body decodes to %d bytes, over the limit", len(raw))
	}
	return snappy.Encode(nil, raw)
}

// tinySeriesBody 是 n 条最短的、都能留下的序列：每条都多一个 cluster_id，改写输出比输入长得最多。
// up 是白名单里最短的指标名（S15）。
func tinySeriesBody(t testing.TB, n int) []byte {
	t.Helper()
	series := wireSeries(wireField(1, wireLabel([]byte("__name__"), []byte("up"))))
	return snappy.Encode(nil, bytes.Repeat(wireRequest(series), n))
}

// randomBody 是一个压不动的请求：样本字段里是随机字节，压缩后与解压后差不多大。
func randomBody(t testing.TB, n int) []byte {
	t.Helper()
	payload := make([]byte, n)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	name := wireField(1, wireLabel([]byte("__name__"), []byte("up")))
	return snappy.Encode(nil, wireRequest(wireSeries(name, wireField(2, payload))))
}

// realisticBody 是 vmagent 平常送来的样子：几千条九个标签、一个样本的序列，指标名在白名单里，标签
// 集合各不相同（每条都是序列预算里的新序列）。
func realisticBody(t testing.TB) []byte {
	t.Helper()
	var series []tSeries
	for i := range 5000 {
		series = append(series, tSeries{
			Labels: []tLabel{
				{"__name__", "pod_cpu_usage_seconds_total"}, {"container", "c"}, {"cpu", "total"},
				{"id", fmt.Sprintf("/kubepods/pod%04d", i)}, {"image", "registry/x@sha256:abc"}, {"instance", "10.0.0.1:10250"},
				{"job", "kubelet"}, {"namespace", "kube-system"}, {"pod", fmt.Sprintf("pod-%d", i)},
			},
			Samples: []tSample{{float64(i), 1765353600000}},
		})
	}
	return snappy.Encode(nil, encodeWriteRequest(t, series, nil))
}

// TestReservationCoversAllocations：一个请求从读完请求体起分配的全部内存（解压、改写、编码、复制，
// 连同读请求体的缓冲）不超过它从预算里预留的最大字节数。预算因此限住的是真实的内存，不是估计。
// 量的是 TotalAlloc（累计分配，不减回收），比任一时刻存活的内存更严。序列预算的哈希表跨请求存在、
// 由 MaxTrackedSeries 另外限住（S15），它这次长出来的字节单独核对：不超过两个窗口的 seriesSetBound 之和。
func TestReservationCoversAllocations(t *testing.T) {
	l := DefaultLimits()
	cases := []struct {
		name string
		body []byte
	}{
		{"zero run at the decoded limit", maxZeroRunBody(t, l)},
		{"max series of the shortest kept kind", tinySeriesBody(t, l.MaxSeries)},
		{"incompressible near the body limit", randomBody(t, int(l.MaxBodyBytes)-64<<10)},
		{"realistic", realisticBody(t)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if int64(len(tc.body)) > l.MaxBodyBytes {
				t.Fatalf("test body has %d bytes, over the body limit", len(tc.body))
			}
			be := &lenBackend{}
			p, err := NewProxy(be, fakeClusters{member1: nil}, l, logr.Discard())
			if err != nil {
				t.Fatal(err)
			}
			req := request{id: member1, header: rwHeaders(), body: bytes.NewReader(tc.body), size: int64(len(tc.body))}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			res := p.serve(context.Background(), req)
			runtime.ReadMemStats(&after)
			if res.Code != http.StatusNoContent || res.Series == 0 {
				t.Fatalf("result = %+v", res)
			}
			tracker := p.series.allocated.Load()
			if bound := seriesSetBound(res.series.hourSeries) + seriesSetBound(res.series.daySeries); tracker > bound {
				t.Fatalf("the series budget allocated %d bytes for %d+%d series, over its bound %d",
					tracker, res.series.hourSeries, res.series.daySeries, bound)
			}
			alloc := int64(after.TotalAlloc-before.TotalAlloc) - tracker
			t.Logf("body %d bytes, allocated %d (plus %d for the series budget), reserved %d (at most %d before the series count)",
				len(tc.body), alloc, tracker, res.reservedCost, res.reservedPeak)
			if res.reservedCost <= 0 || alloc > res.reservedCost {
				t.Fatalf("allocated %d bytes, more than the %d reserved", alloc, res.reservedCost)
			}
			if res.reservedPeak < res.reservedCost {
				t.Fatalf("the up-front reservation %d is below the exact cost %d", res.reservedPeak, res.reservedCost)
			}
			if res.reservedPeak > l.MemoryBudgetBytes {
				t.Fatalf("reserved %d bytes, over the budget %d", res.reservedPeak, l.MemoryBudgetBytes)
			}
			if got := p.reserved.Load(); got != 0 {
				t.Fatalf("%d bytes still reserved after the request", got)
			}
		})
	}
}

// TestBudgetBoundsConcurrentRequests：多个集群同时送最大的请求，预算取最小的合法值（放不下两个
// 最大的请求同时解压改写）。任一时刻的预留合计不超过预算，所有请求的分配合计不超过各自预留的
// 合计；进了后端之后每个请求只留压缩后的大小，16 MiB 的解压结果与改写输出不跟着等后端。
func TestBudgetBoundsConcurrentRequests(t *testing.T) {
	l := DefaultLimits()
	l.MemoryBudgetBytes = l.maxRequestCost()
	body := maxZeroRunBody(t, l)
	const n = 8
	clusters := fakeClusters{}
	ids := make([]assertion.ClusterID, n)
	for i := range ids {
		ids[i] = assertion.ClusterID(fmt.Sprintf("c-%012d", i))
		clusters[ids[i]] = nil
	}
	be := &lenBackend{block: make(chan struct{}), entered: make(chan struct{}, n)}
	p, err := NewProxy(be, clusters, l, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	// 这里只看预算：等预留不设时限（-race 下解压改写一个 16 MiB 的请求要几百毫秒）。
	p.admitWait = time.Minute
	var mu sync.Mutex
	var peak int64
	p.onReserve = func(total int64) {
		mu.Lock()
		peak = max(peak, total)
		mu.Unlock()
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	results := make(chan Result, n)
	for _, id := range ids {
		go func() {
			results <- p.serve(context.Background(), request{id: id, header: rwHeaders(), body: bytes.NewReader(body), size: int64(len(body))})
		}()
	}
	for range n {
		<-be.entered
	}
	held := p.reserved.Load()
	close(be.block)
	var reservedSum int64
	for range n {
		res := <-results
		if res.Code != http.StatusNoContent {
			t.Fatalf("result = %+v", res)
		}
		reservedSum += res.reservedPeak
	}
	runtime.ReadMemStats(&after)

	if peak > l.MemoryBudgetBytes {
		t.Fatalf("reservations peaked at %d bytes, over the budget %d", peak, l.MemoryBudgetBytes)
	}
	if alloc := int64(after.TotalAlloc - before.TotalAlloc); alloc > reservedSum {
		t.Fatalf("%d requests allocated %d bytes, more than the %d they reserved", n, alloc, reservedSum)
	}
	calls, sent := be.total()
	if calls != n || held != int64(sent) {
		t.Fatalf("while all %d requests waited on the backend %d bytes were reserved; they sent %d bytes in %d writes",
			n, held, sent, calls)
	}
	if got := p.reserved.Load(); got != 0 {
		t.Fatalf("%d bytes still reserved", got)
	}
	t.Logf("budget %d, peak %d, held during backend writes %d", l.MemoryBudgetBytes, peak, held)
}

// TestBudgetExhausted：预算被别的请求占着时，等至多 admitWait，仍不够就 429（Retry-After: 5），
// 不调后端；预算空出来之后照常。
func TestBudgetExhausted(t *testing.T) {
	l := DefaultLimits()
	h := newProxyHarness(t, l)
	h.p.admitWait = 50 * time.Millisecond
	taken := l.MemoryBudgetBytes - 1<<10
	if err := h.p.budget.Acquire(context.Background(), taken); err != nil {
		t.Fatal(err)
	}
	res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(spoofBody(t)))
	if res.Code != http.StatusTooManyRequests || res.RetryAfter != retryAfterRateLimited ||
		!strings.Contains(res.Reason, "memory budget") {
		t.Fatalf("result = %+v", res)
	}
	if len(h.backend.calls()) != 0 {
		t.Fatal("backend called without a reservation")
	}
	h.p.budget.Release(taken)
	if res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(spoofBody(t))); res.Code != http.StatusNoContent {
		t.Fatalf("after the budget is free: %+v", res)
	}
	if got := h.p.reserved.Load(); got != 0 {
		t.Fatalf("%d bytes still reserved", got)
	}
}

// TestEncodeRightSizes：压得小的报文复制成恰好大小，后端写入期间不占 snappy 的最坏长度；压不动的
// 原样用。两种都能原样解开。
func TestEncodeRightSizes(t *testing.T) {
	zeros := make([]byte, 1<<20)
	if enc := encode(zeros); cap(enc) != len(enc) || cap(enc) > len(zeros)/8 {
		t.Fatalf("compressible: len %d cap %d", len(enc), cap(enc))
	} else if dec, err := snappy.Decode(nil, enc); err != nil || !bytes.Equal(dec, zeros) {
		t.Fatalf("round trip: %v", err)
	}
	random := make([]byte, 1<<20)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	enc := encode(random)
	if cap(enc) != snappy.MaxEncodedLen(len(random)) {
		t.Fatalf("incompressible: cap %d, want the worst case %d", cap(enc), snappy.MaxEncodedLen(len(random)))
	}
	if dec, err := snappy.Decode(nil, enc); err != nil || !bytes.Equal(dec, random) {
		t.Fatalf("round trip: %v", err)
	}
}

// signalReader 在第一次 Read 时关掉 reading：请求已经占到本集群的位置，开始读请求体了。
type signalReader struct {
	r       io.Reader
	once    sync.Once
	reading chan struct{}
}

func (s *signalReader) Read(b []byte) (int, error) {
	s.once.Do(func() { close(s.reading) })
	return s.r.Read(b)
}

// TestStalledBodiesOnlyBlockTheirCluster：member1（比如 agent 证书泄露了）开满它的位置，请求体都
// 送一半就停。member1 再来的请求等 admitWait 后 429；member2 与 hub 中继照常写入。卡住的连接断掉
// 之后位置放掉，member1 照常写入，位置表清空。
func TestStalledBodiesOnlyBlockTheirCluster(t *testing.T) {
	l := DefaultLimits()
	h := newProxyHarness(t, l)
	h.clusters["c-hub"] = nil
	h.p.admitWait = 50 * time.Millisecond
	body := spoofBody(t)

	type stalled struct {
		pw   *io.PipeWriter
		done chan Result
	}
	var stalls []stalled
	for range l.MaxInFlightPerCluster {
		pr, pw := io.Pipe()
		s := stalled{pw: pw, done: make(chan Result, 1)}
		sr := &signalReader{r: pr, reading: make(chan struct{})}
		go func() { s.done <- h.p.Write(context.Background(), member1, rwHeaders(), sr) }()
		go func() { _, _ = pw.Write(body[:len(body)/2]) }()
		<-sr.reading
		stalls = append(stalls, s)
	}

	res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(body))
	if res.Code != http.StatusTooManyRequests || res.RetryAfter != retryAfterRateLimited || !strings.Contains(res.Reason, "this cluster") {
		t.Fatalf("member1 over its slots: %+v", res)
	}
	for i := range 3 {
		if res := h.p.Write(context.Background(), member2, rwHeaders(), bytes.NewReader(body)); res.Code != http.StatusNoContent {
			t.Fatalf("member2 write %d while member1 stalls: %+v", i, res)
		}
	}
	if res := h.p.Write(WithVia(context.Background(), ViaHubRelay), "c-hub", rwHeaders(), bytes.NewReader(body)); res.Code != http.StatusNoContent {
		t.Fatalf("hub relay write while member1 stalls: %+v", res)
	}

	for _, s := range stalls {
		s.pw.CloseWithError(errors.New("connection reset by peer"))
		if res := <-s.done; res.Code != http.StatusBadRequest {
			t.Fatalf("stalled write after the connection broke: %+v", res)
		}
	}
	if res := h.p.Write(context.Background(), member1, rwHeaders(), bytes.NewReader(body)); res.Code != http.StatusNoContent {
		t.Fatalf("member1 after its slots are free: %+v", res)
	}
	h.p.mu.Lock()
	n := len(h.p.slots)
	h.p.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d slot entries left after all writes finished", n)
	}
}

// TestBodyReadDeadline 用真的 HTTP 服务（HTTP/1.1 与 HTTP/2）核对机器端点读请求体的时限：请求体送
// 一半就停的请求到时限得 408，位置随即放掉；读完请求体之后时限清掉，后端写入比时限还久也不会被
// 取消（HTTP/1 的服务端读完请求体就在后台读连接，那里读超时会取消请求的 context）。
func TestBodyReadDeadline(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		name := "HTTP/1.1"
		if h2 {
			name = "HTTP/2"
		}
		t.Run(name, func(t *testing.T) {
			const readTimeout = 200 * time.Millisecond
			// 后端写入耗时是读时限的两倍：读完请求体之后时限若没清掉，HTTP/1 的请求会被取消。
			be := &lenBackend{delay: 2 * readTimeout}
			p, err := NewProxy(be, fakeClusters{member1: nil}, DefaultLimits(), logr.Discard())
			if err != nil {
				t.Fatal(err)
			}
			p.bodyReadTimeout = readTimeout
			srv := httptest.NewUnstartedServer(p.MachineHandler(principalOf(member1)))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			defer srv.Close()
			c := srv.Client()
			body := spoofBody(t)
			url := srv.URL + "/agent/v1/metrics/write"
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			pr, pw := io.Pipe()
			defer func() { _ = pw.Close() }()
			go func() { _, _ = pw.Write(body[:len(body)/2]) }()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, pr)
			if err != nil {
				t.Fatal(err)
			}
			req.Header = rwHeaders()
			req.ContentLength = int64(len(body))
			start := time.Now()
			resp, err := c.Do(req)
			if err != nil {
				t.Fatalf("stalled request: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusRequestTimeout {
				t.Fatalf("stalled request: %d", resp.StatusCode)
			}
			if h2 && resp.ProtoMajor != 2 {
				t.Fatalf("served over %s, want HTTP/2", resp.Proto)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("408 took %v", d)
			}

			// 卡住的请求已放掉 member1 的位置；完整的请求照常 204，后端写入比读时限久也不被取消。
			// 发两次：HTTP/1 的第二次复用连接，核对上一个请求的时限没有留在连接上。
			for range 2 {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header = rwHeaders()
				resp, err := c.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusNoContent {
					t.Fatalf("complete request with a slow backend: %d", resp.StatusCode)
				}
			}
		})
	}
}

// TestBodyTooLargeWithoutContentLength：不知道长度的请求体至多读 MaxBodyBytes+1 字节就 413；知道
// 长度且超过上限的，一个字节也不读。
func TestBodyTooLargeWithoutContentLength(t *testing.T) {
	l := DefaultLimits()
	h := newProxyHarness(t, l)
	cr := &countingReader{r: io.LimitReader(zeroReader{}, 1<<40)}
	res := h.p.Write(context.Background(), member1, rwHeaders(), cr)
	if res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("result = %+v", res)
	}
	if cr.n > l.MaxBodyBytes+1 {
		t.Fatalf("read %d bytes of an oversized body, limit %d", cr.n, l.MaxBodyBytes)
	}

	cr = &countingReader{r: io.LimitReader(zeroReader{}, 1<<40)}
	res = h.p.serve(context.Background(), request{id: member1, header: rwHeaders(), body: cr, size: l.MaxBodyBytes + 1})
	if res.Code != http.StatusRequestEntityTooLarge || cr.n != 0 {
		t.Fatalf("Content-Length over the limit: %+v after reading %d bytes", res, cr.n)
	}
}

type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) {
	clear(b)
	return len(b), nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	return n, err
}

// TestInvalidClusterID：集群 ID 来自认证，不合法（例如 hub 中继接线时 hub 的集群 ID 还没解析出来）
// 是服务端的状态问题：503 带 Retry-After: 10，采集器缓冲后重试，而不是 400（vmagent 会丢掉这块
// 数据）。不扣令牌桶、不建表项、不调后端，审计日志照记。
func TestInvalidClusterID(t *testing.T) {
	for _, id := range []assertion.ClusterID{"", "Hub_Cluster", assertion.ClusterID(strings.Repeat("c", 64))} {
		t.Run(string(id), func(t *testing.T) {
			h := newProxyHarness(t, DefaultLimits())
			res := h.p.Write(WithVia(context.Background(), ViaHubRelay), id, rwHeaders(), bytes.NewReader(spoofBody(t)))
			if res.Code != http.StatusServiceUnavailable || res.RetryAfter != retryAfterUnavailable ||
				!strings.Contains(res.Reason, "cluster identity") {
				t.Fatalf("result = %+v", res)
			}
			h.p.mu.Lock()
			buckets, slots := len(h.p.buckets), len(h.p.slots)
			h.p.mu.Unlock()
			if buckets != 0 || slots != 0 || len(h.backend.calls()) != 0 {
				t.Fatalf("buckets %d, slots %d, backend calls %d", buckets, slots, len(h.backend.calls()))
			}
			if audit := h.logs.withMsg("observability.write"); len(audit) != 1 || audit[0]["code"] != float64(503) {
				t.Fatalf("audit = %v", audit)
			}
		})
	}
}
