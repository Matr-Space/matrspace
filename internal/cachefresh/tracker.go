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
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Kind 是一类身份缓存，出现在指标标签 kind 与错误里。
type Kind string

// 已知的几类缓存。标签值是固定的少数几个，不随用户或集群增长。
const (
	// KindRevocation 是撤销列表（RFC 0001 §8.3；MCP 规格 10.3）：用心跳。
	KindRevocation Kind = "revocation"
	// KindExpansion 是组展开的索引（租户规格 §11.1；v0.3.0 计划 P2.8）。
	KindExpansion Kind = "expansion"
)

const (
	// DefaultMaxStaleness 是落后的上限初值（RFC 0001 §8.3：任一类落后超过 60 秒即 503）。
	DefaultMaxStaleness = 60 * time.Second
	// RetryAfter 是落后时 503 响应的 Retry-After（决定 K-40）。identity.WithAuthentication 写的就是这个
	// 秒数；不经认证过滤器的端点（令牌端点的刷新）按它写。
	RetryAfter = 5 * time.Second
	// DefaultCheckInterval 是 Run 重新评估的间隔：没有请求时指标与告警日志也在这个间隔内跟上。
	DefaultCheckInterval = 5 * time.Second
)

// ErrStale 表示缓存落后，依赖它的请求应以 503 拒绝（不当作凭据无效）。Check 返回的 *StaleError
// 对它 errors.Is 成立。
var ErrStale = errors.New("identity cache is stale")

// Reason 是落后的原因。
type Reason string

// 落后的几种原因。
const (
	// ReasonNotSynced：informer 还没有完成首次同步（§8.3：未同步时副本不就绪）。
	ReasonNotSynced Reason = "NotSynced"
	// ReasonWatchError：第一次未恢复的 watch 错误已超过 MaxStaleness。
	ReasonWatchError Reason = "WatchError"
	// ReasonNoHeartbeat：还没有见到过心跳。
	ReasonNoHeartbeat Reason = "NoHeartbeat"
	// ReasonHeartbeatTooOld：最近一次心跳已超过 MaxStaleness。
	ReasonHeartbeatTooOld Reason = "HeartbeatTooOld"
)

// StaleError 是 Check 在缓存落后时返回的错误。
type StaleError struct {
	// Kind 是哪一类缓存。
	Kind Kind
	// Reason 是原因。
	Reason Reason
	// Age 是落后了多久：watch 错误持续的时长，或心跳距今的时长；NotSynced、NoHeartbeat 时为 0。
	Age time.Duration
	// Cause 是最近一次 watch 错误（只在 ReasonWatchError 时有）。
	Cause error
}

func (e *StaleError) Error() string {
	msg := fmt.Sprintf("%v: %s cache %s", ErrStale, e.Kind, e.Reason)
	if e.Age > 0 {
		msg += fmt.Sprintf(" for %s", e.Age.Truncate(time.Second))
	}
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

// Is 让 errors.Is(err, ErrStale) 成立。
func (e *StaleError) Is(target error) bool { return target == ErrStale }

// Unwrap 返回最近一次 watch 错误。
func (e *StaleError) Unwrap() error { return e.Cause }

// Policy 选用哪几个信号。已同步总是要检查的。
type Policy struct {
	// Heartbeat 为真时，从没见过心跳、或最近一次心跳超过 MaxStaleness，都算落后。
	Heartbeat bool
	// WatchErrors 为真时，第一次未恢复的 watch 错误超过 MaxStaleness 算落后。
	WatchErrors bool
	// MaxStaleness 是落后的上限；为 0 时取 DefaultMaxStaleness。
	MaxStaleness time.Duration
}

// Options 是 New 的可选项。
type Options struct {
	Policy
	// Now 供测试替换时钟。
	Now func() time.Time
	// Registerer 是指标的注册处；为空时用 controller-runtime 的 metrics.Registry（与 internal/health 的
	// /metrics、Manager 的 /metrics 同一处）。
	Registerer prometheus.Registerer
	// Log 记录“新鲜 ↔ 落后”的转变；为空时不记。
	Log logr.Logger
}

// Tracker 记一类缓存的新鲜度信号。并发安全：信号由 informer 的事件处理协程写，Check 由请求协程读。
type Tracker struct {
	kind   Kind
	policy Policy
	now    func() time.Time
	gauge  prometheus.Gauge
	log    logr.Logger

	mu sync.Mutex
	// synced 是各 informer（或事件处理器登记）的 HasSynced；全部为真才算已同步。markedSynced 为真时
	// 不再调用它们：首次同步只发生一次。
	synced       []func() bool
	markedSynced bool
	// watchErrSince 是第一次未恢复的 watch 错误的时刻；零值表示没有。
	watchErrSince time.Time
	lastWatchErr  error
	// lastBeat 是最近一次心跳的时刻；零值表示没见过。
	lastBeat time.Time
	// lastRV 是 ObserveResourceVersion 最近见到的值。
	lastRV string
	// stale 是上一次评估的结论，只用于记录转变。
	stale bool
}

// New 返回一类缓存的 Tracker。同一个 kind 在同一个注册处只有一条指标：几个 Tracker 共用同一个 kind
// 时它们写同一条，测试里请用各自的 Registerer。
func New(kind Kind, o Options) *Tracker {
	if o.MaxStaleness <= 0 {
		o.MaxStaleness = DefaultMaxStaleness
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	t := &Tracker{
		kind:   kind,
		policy: o.Policy,
		now:    now,
		gauge:  staleGauge(o.Registerer).WithLabelValues(string(kind)),
		log:    o.Log,
	}
	// 新建时还没有同步：指标先记为落后，与 Check 的结论一致。
	t.gauge.Set(1)
	t.stale = true
	return t
}

// Kind 返回这类缓存的种类。
func (t *Tracker) Kind() Kind { return t.kind }

// MaxStaleness 返回落后的上限。
func (t *Tracker) MaxStaleness() time.Duration { return t.policy.MaxStaleness }

// AddSynced 加一个“已同步”的判断，通常是 informer 或事件处理器登记的 HasSynced。全部为真才算已同步。
func (t *Tracker) AddSynced(fn func() bool) {
	if fn == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.synced = append(t.synced, fn)
	t.markedSynced = false
}

// MarkSynced 直接记为已同步（不经 HasSynced 的调用方用）。
func (t *Tracker) MarkSynced() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.synced = nil
	t.markedSynced = true
}

// Synced 报告是否已同步：MarkSynced 过，或者加过至少一个判断且全部为真。
func (t *Tracker) Synced() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.syncedLocked()
}

func (t *Tracker) syncedLocked() bool {
	if t.markedSynced {
		return true
	}
	if len(t.synced) == 0 {
		return false
	}
	for _, fn := range t.synced {
		if !fn() {
			return false
		}
	}
	// 首次同步只发生一次（之后 HasSynced 一直为真），不必每次都问。
	t.markedSynced = true
	t.synced = nil
	return true
}

// ObserveWatchError 记一次 watch 错误。连续出错时只记第一次的时刻：落后从第一次算起。
//
// watch 正常结束（io.EOF）与资源版本过期（410 Expired / Gone）不算：reflector 随即重新 list，不是断连；
// 把它们记成错误，安静期里就要等不到恢复信号而误报。
func (t *Tracker) ObserveWatchError(err error) {
	if err == nil || benignWatchError(err) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.watchErrSince.IsZero() {
		t.watchErrSince = t.now()
	}
	t.lastWatchErr = err
}

func benignWatchError(err error) bool {
	return errors.Is(err, io.EOF) || apierrors.IsResourceExpired(err) || apierrors.IsGone(err)
}

// ObserveEvent 记一次 informer 事件（增、改、删）。事件说明 watch 是活的，未恢复的 watch 错误就此清掉。
func (t *Tracker) ObserveEvent() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clearWatchErrorLocked()
}

// ObserveResourceVersion 记 informer 的 LastSyncResourceVersion。值变了说明 reflector 在那之后成功 list
// 过、或收到过事件或书签，未恢复的 watch 错误就此清掉；值没变不说明任何事。
func (t *Tracker) ObserveResourceVersion(rv string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if rv == "" || rv == t.lastRV {
		return
	}
	first := t.lastRV == ""
	t.lastRV = rv
	if !first {
		t.clearWatchErrorLocked()
	}
}

// ObserveHeartbeat 记一次心跳，at 是心跳的时刻（通常是看到心跳事件的本地时刻；晚于现在的按现在算，
// 早于已记的按已记的算）。心跳也说明 watch 是活的。
func (t *Tracker) ObserveHeartbeat(at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now := t.now(); at.After(now) {
		at = now
	}
	if at.After(t.lastBeat) {
		t.lastBeat = at
	}
	t.clearWatchErrorLocked()
}

func (t *Tracker) clearWatchErrorLocked() {
	t.watchErrSince = time.Time{}
	t.lastWatchErr = nil
}

// WatchErrorSince 返回第一次未恢复的 watch 错误的时刻；没有时 ok 为 false。
func (t *Tracker) WatchErrorSince() (since time.Time, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.watchErrSince, !t.watchErrSince.IsZero()
}

// HeartbeatAge 返回最近一次心跳距今多久；没见过心跳时 ok 为 false。
func (t *Tracker) HeartbeatAge() (age time.Duration, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lastBeat.IsZero() {
		return 0, false
	}
	return t.now().Sub(t.lastBeat), true
}

// Check 按 Policy 判断是否落后：新鲜时返回 nil，否则返回 *StaleError。顺带更新指标与转变日志。
func (t *Tracker) Check() error {
	t.mu.Lock()
	err := t.evaluateLocked()
	t.recordLocked(err)
	t.mu.Unlock()
	if err == nil {
		return nil
	}
	return err
}

func (t *Tracker) evaluateLocked() *StaleError {
	if !t.syncedLocked() {
		return &StaleError{Kind: t.kind, Reason: ReasonNotSynced}
	}
	now := t.now()
	if t.policy.WatchErrors && !t.watchErrSince.IsZero() {
		if age := now.Sub(t.watchErrSince); age > t.policy.MaxStaleness {
			return &StaleError{Kind: t.kind, Reason: ReasonWatchError, Age: age, Cause: t.lastWatchErr}
		}
	}
	if t.policy.Heartbeat {
		if t.lastBeat.IsZero() {
			return &StaleError{Kind: t.kind, Reason: ReasonNoHeartbeat}
		}
		if age := now.Sub(t.lastBeat); age > t.policy.MaxStaleness {
			return &StaleError{Kind: t.kind, Reason: ReasonHeartbeatTooOld, Age: age}
		}
	}
	return nil
}

// recordLocked 更新指标；结论变了时写一条日志（落后是告警级别的事，§8.3“并告警”）。
func (t *Tracker) recordLocked(err *StaleError) {
	stale := err != nil
	if stale {
		t.gauge.Set(1)
	} else {
		t.gauge.Set(0)
	}
	if stale == t.stale {
		return
	}
	t.stale = stale
	if t.log.GetSink() == nil {
		return
	}
	if stale {
		t.log.Error(err, "identity cache became stale; requests that depend on it get 503", "kind", t.kind, "reason", err.Reason)
	} else {
		t.log.Info("identity cache is fresh again", "kind", t.kind)
	}
}

// Run 每隔 every（为 0 时取 DefaultCheckInterval）评估一次，直到 ctx 取消：没有请求时指标与告警日志
// 也能跟上。返回 nil。
func (t *Tracker) Run(ctx context.Context, every time.Duration) error {
	if every <= 0 {
		every = DefaultCheckInterval
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		_ = t.Check()
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
