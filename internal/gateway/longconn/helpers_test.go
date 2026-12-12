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

package longconn

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// logSink 收集 funcr 的 JSON 日志行，供断言开始、结束与审计行的字段。
type logSink struct {
	mu    sync.Mutex
	lines []map[string]any
}

func newLogSink() (*logSink, logr.Logger) {
	s := &logSink{}
	return s, funcr.NewJSON(func(obj string) {
		var m map[string]any
		if err := json.Unmarshal([]byte(obj), &m); err != nil {
			panic(err)
		}
		s.mu.Lock()
		s.lines = append(s.lines, m)
		s.mu.Unlock()
	}, funcr.Options{})
}

// find 返回消息为 msg 的全部行。
func (s *logSink) find(msg string) []map[string]any {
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

// waitFor 等到消息为 msg 的行至少有 n 条（结束日志在处理器返回之后才写）。
func (s *logSink) waitFor(t *testing.T, msg string, n int) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := s.find(msg); len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("等不到 %d 条 %q 日志", n, msg)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// fakeClock 是可以手动拨动的时钟（Options.Now）。
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// testRegistry 返回一个指标注册在独立注册处的登记表。没给 Revalidate 时用一个总是通过的：撤销窗口的
// 用例（revalidate_test.go）自己给。
func testRegistry(t *testing.T, o Options) (*Registry, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewPedanticRegistry()
	o.Registerer = reg
	if o.Revalidate == nil {
		o.Revalidate = func(context.Context, *Entry) error { return nil }
	}
	return NewRegistry(o), reg
}

func gaugeValue(r *Registry, kind Kind) float64 {
	return testutil.ToFloat64(r.metrics.active.WithLabelValues(string(kind)))
}

func closedValue(r *Registry, kind Kind, reason string) float64 {
	return testutil.ToFloat64(r.metrics.closed.WithLabelValues(string(kind), reason))
}

func rejectedValue(r *Registry, reason string) float64 {
	return testutil.ToFloat64(r.metrics.rejected.WithLabelValues(reason))
}

// waitDone 等 ctx 结束，超时即失败。
func waitDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("等不到%s", what)
	}
}
