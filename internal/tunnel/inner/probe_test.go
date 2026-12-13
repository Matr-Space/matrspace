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

package inner

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/tunneltest"
)

// fakeSessions 是 LocalSessions 的测试实现。
type fakeSessions struct {
	mu       sync.Mutex
	sessions map[tunnel.ClusterID]time.Time
	closed   []tunnel.ClusterID
}

func (f *fakeSessions) LocalSessions() map[tunnel.ClusterID]time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[tunnel.ClusterID]time.Time{}
	for k, v := range f.sessions {
		out[k] = v
	}
	return out
}

func (f *fakeSessions) CloseSessionStartedAt(id tunnel.ClusterID, since time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if got, ok := f.sessions[id]; !ok || !got.Equal(since) {
		return false
	}
	delete(f.sessions, id)
	f.closed = append(f.closed, id)
	return true
}

func (f *fakeSessions) set(id tunnel.ClusterID, since time.Time) {
	f.mu.Lock()
	f.sessions[id] = since
	f.mu.Unlock()
}

// TestProberClosesAfterConsecutiveFailures：经内层 TLS 探测 /healthz，连续 3 次失败才关闭会话；成功一次即清零；
// 重连之后的新会话（建立时间变了）从零算起（RFC 0002 §9.7）。
func TestProberClosesAfterConsecutiveFailures(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	good := startAgent(t, tun, "cl-good", p.agentOptions(t, "cl-good"))
	var bad atomic.Bool
	bad.Store(true)
	startAgentWith(t, tun, "cl-bad", p.agentOptions(t, "cl-bad"), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if bad.Load() {
			http.Error(w, "unhealthy", http.StatusInternalServerError)
		}
	}))
	pool := p.newPool(t, tun, tun)
	t0 := time.Now()
	// cl-gone 登记在本副本上，隧道里却没有它的会话：探测报 ErrNoSession，同样算失败。
	fs := &fakeSessions{sessions: map[tunnel.ClusterID]time.Time{"cl-good": t0, "cl-bad": t0, "cl-gone": t0}}
	var probes atomic.Int64
	pr := NewProber(pool, fs, ProberOptions{Timeout: 2 * time.Second, OnResult: func(tunnel.ClusterID, error) { probes.Add(1) }})
	ctx := context.Background()
	round := func(want ...tunnel.ClusterID) {
		t.Helper()
		got := pr.ProbeOnce(ctx)
		if len(got) != len(want) || (len(want) == 1 && got[0] != want[0]) {
			t.Fatalf("本轮关闭 %v，期望 %v", got, want)
		}
	}
	round()
	round()
	bad.Store(false)
	round("cl-gone") // cl-gone 连续第 3 次失败；cl-bad 恢复，计数清零
	bad.Store(true)
	round()
	round()
	fs.set("cl-bad", t0.Add(time.Second)) // agent 重连：新会话从零算起
	round()
	round()
	round("cl-bad")
	if len(fs.closed) != 2 || fs.closed[0] != "cl-gone" || fs.closed[1] != "cl-bad" {
		t.Fatalf("关闭的会话 %v", fs.closed)
	}
	if good.hits.Load() != 8 {
		t.Fatalf("cl-good 收到 %d 次探测，期望 8", good.hits.Load())
	}
	if probes.Load() != 3*3+2*5 {
		t.Fatalf("探测 %d 次，期望 %d", probes.Load(), 3*3+2*5)
	}
	if len(pr.failures) != 0 {
		t.Fatalf("会话都关掉之后仍有失败计数：%v", pr.failures)
	}

	// ctx 取消（网关自己在退出）时的失败不计。
	fs.set("cl-bad", t0.Add(2*time.Second))
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	for i := 0; i < 5; i++ {
		if got := pr.ProbeOnce(cctx); len(got) != 0 {
			t.Fatalf("ctx 取消后关闭了 %v", got)
		}
	}
}

// TestProberRun：Run 按间隔探测，ctx 取消后返回。
func TestProberRun(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	fs := &fakeSessions{sessions: map[tunnel.ClusterID]time.Time{"cl-gone": time.Now()}}
	pr := NewProber(p.newPool(t, tun, tun), fs, ProberOptions{Interval: 5 * time.Millisecond, MaxFailures: 1})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); pr.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		fs.mu.Lock()
		n := len(fs.closed)
		fs.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("5 秒内没有关闭探测失败的会话")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 Run 没有返回")
	}
	if d := NewProber(nil, fs, ProberOptions{}); d.o.Interval != DefaultProbeInterval || d.o.Timeout != DefaultProbeTimeout || d.o.MaxFailures != DefaultProbeMaxFailures {
		t.Fatalf("默认值 %+v", d.o)
	}
}

// TestProbeTracker：只记 GET /healthz，时间取给定的时钟。
func TestProbeTracker(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	tr := NewProbeTracker(func() time.Time { return now })
	if !tr.Last().IsZero() {
		t.Fatal("还没有探测时 Last 应为零值")
	}
	var served atomic.Int64
	h := tr.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served.Add(1) }))
	for _, r := range []*http.Request{
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, HealthzPath, nil),
		httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/k8s/api", nil),
	} {
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if !tr.Last().IsZero() {
		t.Fatal("非 GET /healthz 的请求不应算探测")
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, HealthzPath, nil))
	if !tr.Last().Equal(now) {
		t.Fatalf("Last = %v，期望 %v", tr.Last(), now)
	}
	if served.Load() != 3 {
		t.Fatalf("处理器收到 %d 个请求，期望 3", served.Load())
	}
	if NewProbeTracker(nil).clock == nil {
		t.Fatal("clock 为空时应取 time.Now")
	}
}

// TestProberSkipsLocalCredentialFailures：网关自己的隧道证书或信任材料取不到时（启动时 Secret 还没加载、轮换
// 途中出错），没有复用连接的会话的探测不拨号、不算 agent 的失败，多少轮都不关会话；之前的失败计数也不清零。
// 已有复用连接的会话照常探测成功。证书恢复之后照常拨号、计数。
func TestProberSkipsLocalCredentialFailures(t *testing.T) {
	p := newTestPKI(t)
	tun := tunneltest.New()
	agent := startAgent(t, tun, "cl-a", p.agentOptions(t, "cl-a"))
	gw := p.gatewayCert(t)
	var certErr, trustErr atomic.Bool
	pool, err := NewPool(PoolOptions{
		Dialer: tun, Sessions: tun,
		Certificate: func() (*tls.Certificate, error) {
			if certErr.Load() {
				return nil, errors.New("gateway tunnel certificate not loaded yet")
			}
			return gw, nil
		},
		Trust: func() (Trust, error) {
			if trustErr.Load() {
				return Trust{}, errors.New("platform trust bundle not loaded yet")
			}
			return p.agentTrust(), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	t0 := time.Now()
	// cl-gone 没有隧道会话：证书取得到时真的失败，照常计数。
	fs := &fakeSessions{sessions: map[tunnel.ClusterID]time.Time{"cl-a": t0, "cl-gone": t0}}
	var local atomic.Int64
	pr := NewProber(pool, fs, ProberOptions{Timeout: 2 * time.Second, OnResult: func(_ tunnel.ClusterID, err error) {
		if errors.Is(err, ErrLocalCredentials) {
			if !errors.Is(err, tunnel.ErrDialFailed) {
				t.Errorf("本端证书取不到的错误也应归为 ErrDialFailed：%v", err)
			}
			local.Add(1)
		}
	}})
	ctx := context.Background()
	rounds := func(n int) {
		t.Helper()
		for range n {
			if got := pr.ProbeOnce(ctx); len(got) != 0 {
				t.Fatalf("关闭了 %v", got)
			}
		}
	}
	check := func(wantLocal, wantHits int64) {
		t.Helper()
		if local.Load() != wantLocal {
			t.Fatalf("ErrLocalCredentials 的探测 %d 次，期望 %d", local.Load(), wantLocal)
		}
		if agent.hits.Load() != wantHits {
			t.Fatalf("cl-a 收到 %d 次探测，期望 %d", agent.hits.Load(), wantHits)
		}
	}

	// 网关刚启动、证书与信任材料先后取不到：两个会话都还没有复用连接，探测都不拨号、都不计失败。
	for _, broken := range []*atomic.Bool{&certErr, &trustErr} {
		broken.Store(true)
		rounds(5)
		broken.Store(false)
	}
	check(2*5*2, 0)
	if len(pr.failures) != 0 {
		t.Fatalf("本端证书取不到时记了失败：%v", pr.failures)
	}

	// 证书恢复：cl-a 成功（建起复用连接），cl-gone 第 1 次失败。
	rounds(1)
	check(20, 1)

	// 轮换途中证书又取不到：cl-a 走复用连接照常成功；cl-gone 要新拨号，不拨、不计，也不清零。
	certErr.Store(true)
	rounds(3)
	certErr.Store(false)
	check(20+3, 4)

	// cl-gone 的计数没有被清零：再失败两次即连续第 3 次。
	rounds(1)
	if got := pr.ProbeOnce(ctx); len(got) != 1 || got[0] != "cl-gone" {
		t.Fatalf("本轮关闭 %v，期望 [cl-gone]", got)
	}
	if len(fs.closed) != 1 {
		t.Fatalf("关闭的会话 %v", fs.closed)
	}
}
