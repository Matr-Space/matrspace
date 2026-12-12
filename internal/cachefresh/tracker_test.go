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

package cachefresh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// clock 是可拨动的测试时钟。
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Unix(1_797_000_000, 0)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTracker(t *testing.T, kind Kind, p Policy, c *clock) (*Tracker, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	return New(kind, Options{Policy: p, Now: c.Now, Registerer: reg}), reg
}

func staleValue(t *testing.T, reg *prometheus.Registry, kind Kind) float64 {
	t.Helper()
	return testutil.ToFloat64(staleGauge(reg).WithLabelValues(string(kind)))
}

func reasonOf(err error) Reason {
	var se *StaleError
	if errors.As(err, &se) {
		return se.Reason
	}
	return ""
}

var errConnRefused = errors.New("dial tcp 10.0.0.1:6443: connect: connection refused")

// 按 Policy 与信号逐项判断：未同步一律落后；watch 错误与心跳只在 Policy 选了时才算；落后的界线是严格
// 大于 MaxStaleness（正好 60 秒仍新鲜）。
func TestCheckTable(t *testing.T) {
	const max = DefaultMaxStaleness
	cases := []struct {
		name   string
		policy Policy
		// setup 在时刻 0 打信号，返回之后把时钟拨到 advance。
		setup   func(tr *Tracker, c *clock)
		advance time.Duration
		want    Reason
	}{
		{name: "未同步", policy: Policy{}, setup: func(*Tracker, *clock) {}, want: ReasonNotSynced},
		{name: "同步判断为假", policy: Policy{}, setup: func(tr *Tracker, _ *clock) { tr.AddSynced(func() bool { return false }) }, want: ReasonNotSynced},
		{name: "只要同步：已同步", policy: Policy{}, setup: func(tr *Tracker, _ *clock) { tr.AddSynced(func() bool { return true }) }},
		{
			name: "不看 watch 错误时 watch 错误不算", policy: Policy{},
			setup:   func(tr *Tracker, _ *clock) { tr.MarkSynced(); tr.ObserveWatchError(errConnRefused) },
			advance: time.Hour,
		},
		{
			name: "watch 错误正好 60 秒仍新鲜", policy: Policy{WatchErrors: true},
			setup:   func(tr *Tracker, _ *clock) { tr.MarkSynced(); tr.ObserveWatchError(errConnRefused) },
			advance: max,
		},
		{
			name: "watch 错误超过 60 秒落后", policy: Policy{WatchErrors: true},
			setup:   func(tr *Tracker, _ *clock) { tr.MarkSynced(); tr.ObserveWatchError(errConnRefused) },
			advance: max + time.Second, want: ReasonWatchError,
		},
		{
			name: "连续出错从第一次算", policy: Policy{WatchErrors: true},
			setup: func(tr *Tracker, c *clock) {
				tr.MarkSynced()
				tr.ObserveWatchError(errConnRefused)
				c.Advance(50 * time.Second)
				tr.ObserveWatchError(errConnRefused)
			},
			advance: 11 * time.Second, want: ReasonWatchError,
		},
		{
			name: "事件清掉 watch 错误", policy: Policy{WatchErrors: true},
			setup: func(tr *Tracker, _ *clock) {
				tr.MarkSynced()
				tr.ObserveWatchError(errConnRefused)
				tr.ObserveEvent()
			},
			advance: time.Hour,
		},
		{
			name: "watch 正常结束与资源版本过期不算错误", policy: Policy{WatchErrors: true},
			setup: func(tr *Tracker, _ *clock) {
				tr.MarkSynced()
				tr.ObserveWatchError(io.EOF)
				tr.ObserveWatchError(fmt.Errorf("watch: %w", io.EOF))
				tr.ObserveWatchError(apierrors.NewResourceExpired("too old resource version"))
				tr.ObserveWatchError(&apierrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: 410, Reason: metav1.StatusReasonGone}})
			},
			advance: time.Hour,
		},
		{
			name: "资源版本变了清掉 watch 错误", policy: Policy{WatchErrors: true},
			setup: func(tr *Tracker, _ *clock) {
				tr.MarkSynced()
				tr.ObserveResourceVersion("100")
				tr.ObserveWatchError(errConnRefused)
				tr.ObserveResourceVersion("101")
			},
			advance: time.Hour,
		},
		{
			name: "资源版本没变不算恢复", policy: Policy{WatchErrors: true},
			setup: func(tr *Tracker, _ *clock) {
				tr.MarkSynced()
				tr.ObserveResourceVersion("100")
				tr.ObserveWatchError(errConnRefused)
				tr.ObserveResourceVersion("100")
				tr.ObserveResourceVersion("")
			},
			advance: max + time.Second, want: ReasonWatchError,
		},
		{
			name: "第一次见到的资源版本不算恢复", policy: Policy{WatchErrors: true},
			setup: func(tr *Tracker, _ *clock) {
				tr.MarkSynced()
				tr.ObserveWatchError(errConnRefused)
				tr.ObserveResourceVersion("100")
			},
			advance: max + time.Second, want: ReasonWatchError,
		},
		{name: "要心跳而没见过", policy: Policy{Heartbeat: true}, setup: func(tr *Tracker, _ *clock) { tr.MarkSynced() }, want: ReasonNoHeartbeat},
		{
			name: "心跳正好 60 秒仍新鲜", policy: Policy{Heartbeat: true},
			setup:   func(tr *Tracker, c *clock) { tr.MarkSynced(); tr.ObserveHeartbeat(c.Now()) },
			advance: max,
		},
		{
			name: "心跳超过 60 秒落后", policy: Policy{Heartbeat: true},
			setup:   func(tr *Tracker, c *clock) { tr.MarkSynced(); tr.ObserveHeartbeat(c.Now()) },
			advance: max + time.Second, want: ReasonHeartbeatTooOld,
		},
		{
			name: "晚于现在的心跳按现在算", policy: Policy{Heartbeat: true},
			setup:   func(tr *Tracker, c *clock) { tr.MarkSynced(); tr.ObserveHeartbeat(c.Now().Add(time.Hour)) },
			advance: max + time.Second, want: ReasonHeartbeatTooOld,
		},
		{
			name: "更早的心跳不把时刻往回拨", policy: Policy{Heartbeat: true},
			setup: func(tr *Tracker, c *clock) {
				tr.MarkSynced()
				tr.ObserveHeartbeat(c.Now())
				tr.ObserveHeartbeat(c.Now().Add(-time.Hour))
			},
			advance: max,
		},
		{
			name: "心跳也清掉 watch 错误", policy: Policy{Heartbeat: true, WatchErrors: true},
			setup: func(tr *Tracker, c *clock) {
				tr.MarkSynced()
				tr.ObserveWatchError(errConnRefused)
				c.Advance(30 * time.Second)
				tr.ObserveHeartbeat(c.Now())
			},
			advance: 40 * time.Second,
		},
		{
			name: "自定义上限", policy: Policy{Heartbeat: true, MaxStaleness: 10 * time.Second},
			setup:   func(tr *Tracker, c *clock) { tr.MarkSynced(); tr.ObserveHeartbeat(c.Now()) },
			advance: 11 * time.Second, want: ReasonHeartbeatTooOld,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newClock()
			tr, reg := newTracker(t, KindRevocation, tc.policy, c)
			tc.setup(tr, c)
			c.Advance(tc.advance)
			err := tr.Check()
			if got := reasonOf(err); got != tc.want {
				t.Fatalf("Check() = %v（原因 %q），期望原因 %q", err, got, tc.want)
			}
			wantGauge := 0.0
			if tc.want != "" {
				wantGauge = 1
				if !errors.Is(err, ErrStale) {
					t.Fatalf("落后时 errors.Is(err, ErrStale) 应成立：%v", err)
				}
			} else if err != nil {
				t.Fatalf("新鲜时 Check() 应返回 nil 接口值，得到 %#v", err)
			}
			if got := staleValue(t, reg, KindRevocation); got != wantGauge {
				t.Fatalf("%s{kind=revocation} = %v，期望 %v", MetricStale, got, wantGauge)
			}
		})
	}
}

// StaleError 带上原因、时长与最近一次 watch 错误，errors.Is 能穿到底层错误。
func TestStaleErrorDetails(t *testing.T) {
	c := newClock()
	tr, _ := newTracker(t, KindExpansion, Policy{WatchErrors: true}, c)
	tr.MarkSynced()
	tr.ObserveWatchError(errConnRefused)
	c.Advance(90 * time.Second)
	err := tr.Check()
	var se *StaleError
	if !errors.As(err, &se) {
		t.Fatalf("Check() = %v，期望 *StaleError", err)
	}
	if se.Kind != KindExpansion || se.Reason != ReasonWatchError || se.Age != 90*time.Second || !errors.Is(err, errConnRefused) {
		t.Fatalf("StaleError = %+v", se)
	}
	for _, s := range []string{"expansion", "WatchError", "1m30s", "connection refused"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("错误信息 %q 里没有 %q", err.Error(), s)
		}
	}
	if since, ok := tr.WatchErrorSince(); !ok || !since.Equal(c.Now().Add(-90*time.Second)) {
		t.Errorf("WatchErrorSince() = %v, %v", since, ok)
	}
}

// 首次同步只问到为真为止，之后不再调用 HasSynced；后加的判断要重新满足。
func TestSyncedLatches(t *testing.T) {
	c := newClock()
	tr, _ := newTracker(t, KindRevocation, Policy{}, c)
	var calls atomic.Int32
	ready := atomic.Bool{}
	tr.AddSynced(func() bool { calls.Add(1); return ready.Load() })
	if tr.Synced() {
		t.Fatal("HasSynced 为假时不应已同步")
	}
	ready.Store(true)
	for range 2 {
		if !tr.Synced() {
			t.Fatal("HasSynced 为真后应已同步")
		}
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("同步之后不应再调用 HasSynced，共调用 %d 次", n)
	}
	tr.AddSynced(func() bool { return false })
	if tr.Synced() {
		t.Fatal("后加的判断为假时不应已同步")
	}
	tr.AddSynced(nil) // 忽略
}

// HeartbeatAge 在没见过心跳时 ok 为假。
func TestHeartbeatAge(t *testing.T) {
	c := newClock()
	tr, _ := newTracker(t, KindRevocation, Policy{Heartbeat: true}, c)
	if _, ok := tr.HeartbeatAge(); ok {
		t.Fatal("没见过心跳时 HeartbeatAge 的 ok 应为假")
	}
	tr.ObserveHeartbeat(c.Now())
	c.Advance(7 * time.Second)
	if age, ok := tr.HeartbeatAge(); !ok || age != 7*time.Second {
		t.Fatalf("HeartbeatAge() = %v, %v", age, ok)
	}
}

// 新建的 Tracker 指标先记为落后；“新鲜 ↔ 落后”的转变各写一条日志，结论不变时不重复写。
func TestTransitionsLoggedOnce(t *testing.T) {
	c := newClock()
	var mu sync.Mutex
	var lines []string
	log := funcr.New(func(prefix, args string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, args)
	}, funcr.Options{})
	reg := prometheus.NewRegistry()
	tr := New(KindRevocation, Options{Policy: Policy{Heartbeat: true}, Now: c.Now, Registerer: reg, Log: log})
	if got := staleValue(t, reg, KindRevocation); got != 1 {
		t.Fatalf("新建时指标 = %v，期望 1", got)
	}
	tr.MarkSynced()
	tr.ObserveHeartbeat(c.Now())
	for range 3 {
		_ = tr.Check()
	}
	c.Advance(2 * time.Minute)
	for range 3 {
		_ = tr.Check()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 || !strings.Contains(lines[0], "fresh again") || !strings.Contains(lines[1], "became stale") {
		t.Fatalf("日志 = %q，期望先一条“fresh again”、再一条“became stale”", lines)
	}
}

// Run 在没有请求时也更新指标，ctx 取消后返回。
func TestRunUpdatesGauge(t *testing.T) {
	c := newClock()
	tr, reg := newTracker(t, KindRevocation, Policy{Heartbeat: true}, c)
	tr.MarkSynced()
	tr.ObserveHeartbeat(c.Now())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- tr.Run(ctx, 5*time.Millisecond) }()
	waitFor(t, func() bool { return staleValue(t, reg, KindRevocation) == 0 })
	c.Advance(time.Hour)
	waitFor(t, func() bool { return staleValue(t, reg, KindRevocation) == 1 })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() = %v", err)
	}
}

// 同一注册处的同名指标只注册一次；别处已经注册了同名同定义的指标时沿用它。
func TestGaugeRegisteredOnce(t *testing.T) {
	reg := prometheus.NewRegistry()
	pre := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: MetricStale,
		Help: "Whether an identity cache the gateway authenticates against is stale (1) or fresh (0); stale caches make dependent requests fail with 503.",
	}, []string{"kind"})
	reg.MustRegister(pre)
	a := New(KindRevocation, Options{Registerer: reg})
	b := New(KindExpansion, Options{Registerer: reg})
	a.MarkSynced()
	_ = a.Check()
	_ = b.Check()
	if v := testutil.ToFloat64(pre.WithLabelValues(string(KindRevocation))); v != 0 {
		t.Fatalf("沿用已注册的指标：revocation = %v，期望 0", v)
	}
	if v := testutil.ToFloat64(pre.WithLabelValues(string(KindExpansion))); v != 1 {
		t.Fatalf("沿用已注册的指标：expansion = %v，期望 1", v)
	}
	if n := testutil.CollectAndCount(reg, MetricStale); n != 2 {
		t.Fatalf("%s 有 %d 条，期望 2", MetricStale, n)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("等待超时")
		}
		time.Sleep(time.Millisecond)
	}
}
