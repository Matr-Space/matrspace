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
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"

	"matrspace.com/matrspace/internal/tunnel"
)

// 探测的默认值（RFC 0002 §9.7；多集群规格 MC-07）。
const (
	DefaultProbeInterval    = 30 * time.Second
	DefaultProbeTimeout     = 10 * time.Second
	DefaultProbeMaxFailures = 3
	defaultProbeConcurrency = 16
)

// LocalSessions 是探测需要的会话视图：本副本上已建立的会话（集群 ID 到建立时间），以及按建立时间关闭
// 其中一个。remote.Server 实现它。探测按（集群 ID, 建立时间）计失败次数，所以 agent 重连之后的新会话
// 从零算起，旧会话的失败不会让新会话被关掉。
type LocalSessions interface {
	LocalSessions() map[tunnel.ClusterID]time.Time
	// CloseSessionStartedAt 关闭集群 id 的会话，仅当它的建立时间仍是 since；返回是否关闭了。
	CloseSessionStartedAt(id tunnel.ClusterID, since time.Time) bool
}

// ProberOptions 是探测的参数。
type ProberOptions struct {
	// Interval 是两轮探测的间隔；为 0 时取 30 秒。
	Interval time.Duration
	// Timeout 是单次探测的上限；为 0 时取 10 秒。
	Timeout time.Duration
	// MaxFailures 是连续失败多少次后关闭会话；为 0 时取 3。
	MaxFailures int
	// Concurrency 是一轮里同时进行的探测数；为 0 时取 16。
	Concurrency int
	// OnResult 在每次探测之后调用（err 为 nil 表示成功），用于指标；可以为空。网关自己的隧道证书或信任材料
	// 取不到时 err 匹配 ErrLocalCredentials：这一次不算 agent 的失败，宜单列指标。
	OnResult func(id tunnel.ClusterID, err error)
	Log      logr.Logger
}

// Prober 经内层 TLS 探测本副本上每个会话的 /healthz（RFC 0002 §9.7）：连续 MaxFailures 次失败（出错或
// 状态码不是 200）就关闭该会话，agent 随之重连。探测走 Pool 的复用连接，所以它同时验证了隧道、内层 TLS
// 与 agent 端点三层。
//
// 网关自己的隧道证书或信任材料取不到（ErrLocalCredentials：启动时 Secret 还没加载、轮换途中出错）时，探测
// 根本没有拨号，结果既不计失败也不清零：否则每 90 秒就把所有还没有复用连接的会话关掉一遍，agent 重连、再被
// 关掉，而它们本来是好的。
type Prober struct {
	pool     *Pool
	sessions LocalSessions
	o        ProberOptions

	mu       sync.Mutex
	failures map[sessionKey]int
}

type sessionKey struct {
	id    tunnel.ClusterID
	since time.Time
}

// NewProber 返回探测器。
func NewProber(pool *Pool, sessions LocalSessions, o ProberOptions) *Prober {
	if o.Interval <= 0 {
		o.Interval = DefaultProbeInterval
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultProbeTimeout
	}
	if o.MaxFailures <= 0 {
		o.MaxFailures = DefaultProbeMaxFailures
	}
	if o.Concurrency <= 0 {
		o.Concurrency = defaultProbeConcurrency
	}
	return &Prober{pool: pool, sessions: sessions, o: o, failures: map[sessionKey]int{}}
}

// Run 每 Interval 探测一轮，直到 ctx 取消。
func (p *Prober) Run(ctx context.Context) {
	t := time.NewTicker(p.o.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.ProbeOnce(ctx)
		}
	}
}

// ProbeOnce 探测一轮，返回本轮因连续失败而关闭的会话。
func (p *Prober) ProbeOnce(ctx context.Context) []tunnel.ClusterID {
	sessions := p.sessions.LocalSessions()
	type result struct {
		key sessionKey
		err error
	}
	results := make(chan result, len(sessions))
	sem := make(chan struct{}, p.o.Concurrency)
	var wg sync.WaitGroup
	for id, since := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			err := p.probe(ctx, id)
			if p.o.OnResult != nil {
				p.o.OnResult(id, err)
			}
			results <- result{sessionKey{id, since}, err}
		}()
	}
	wg.Wait()
	close(results)

	var closed []tunnel.ClusterID
	p.mu.Lock()
	defer p.mu.Unlock()
	seen := make(map[sessionKey]bool, len(sessions))
	localErrs := 0
	var localErr error
	for r := range results {
		seen[r.key] = true
		if r.err == nil {
			delete(p.failures, r.key)
			continue
		}
		if ctx.Err() != nil {
			continue // 网关自己在退出，不算 agent 的失败
		}
		if errors.Is(r.err, ErrLocalCredentials) {
			localErrs++
			localErr = r.err
			continue // 网关自己的证书或信任材料取不到，不算 agent 的失败（见类型注释）
		}
		n := p.failures[r.key] + 1
		p.failures[r.key] = n
		p.o.Log.Info("Tunnel health probe failed", "cluster", r.key.id, "consecutiveFailures", n, "reason", r.err.Error())
		if n >= p.o.MaxFailures {
			delete(p.failures, r.key)
			if p.sessions.CloseSessionStartedAt(r.key.id, r.key.since) {
				p.o.Log.Info("Closed tunnel session after failed health probes", "cluster", r.key.id, "failures", n)
				closed = append(closed, r.key.id)
			}
		}
	}
	// 不在本轮里的会话（已断开或换了新的）不再计数。
	for k := range p.failures {
		if !seen[k] {
			delete(p.failures, k)
		}
	}
	if localErrs > 0 {
		p.o.Log.Info("Skipped tunnel health probes: the gateway tunnel credentials are not available",
			"sessions", localErrs, "reason", localErr.Error())
	}
	return closed
}

// errProbeStatus 表示 /healthz 返回了 200 以外的状态码。
var errProbeStatus = errors.New("inner: unexpected health probe status")

func (p *Prober) probe(ctx context.Context, id tunnel.ClusterID) error {
	ctx, cancel := context.WithTimeout(ctx, p.o.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+AgentHost(id)+HealthzPath, nil)
	if err != nil {
		return err
	}
	resp, err := p.pool.Transport(id).RoundTrip(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w %d", errProbeStatus, resp.StatusCode)
	}
	return nil
}

// ProbeTracker 记 agent 最后一次收到网关经隧道的 /healthz 探测的时刻（决定 K-72：agent 上报到
// ClusterReport.status.tunnel，集群控制器据此写 TunnelReachable，网关不必有写 Cluster 状态的权限）。
// 只有经内层 TLS 进来的请求会到它包住的处理器，所以记下的就是“网关的探测”。
type ProbeTracker struct {
	clock func() time.Time
	last  atomic.Int64 // Unix 纳秒；0 表示还没有收到
}

// NewProbeTracker 返回记录器；clock 是 hub 时钟，为空时用 time.Now。
func NewProbeTracker(clock func() time.Time) *ProbeTracker {
	if clock == nil {
		clock = time.Now
	}
	return &ProbeTracker{clock: clock}
}

// Wrap 返回记录探测之后交给 h 的处理器。
func (t *ProbeTracker) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == HealthzPath {
			t.last.Store(t.clock().UnixNano())
		}
		h.ServeHTTP(w, r)
	})
}

// Last 返回最后一次收到探测的时刻；还没有收到时为零值。
func (t *ProbeTracker) Last() time.Time {
	ns := t.last.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}
