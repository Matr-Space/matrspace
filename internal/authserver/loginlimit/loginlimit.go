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

// Package loginlimit 是口令登录的失败限速与口令核对的并发上限（RFC 0001 §4.2 第 6 步“认证失败限速”的
// 最小形态）。主入口的 /login（authserver.Local）与认证源的 /login、重新认证页（authorigin.Server）默认共用
// 进程里的同一个 Limiter（Default）：同一个用户名在两处合计每 5 分钟至多 10 次失败，口令核对的并发也按两处
// 合计。原先两处各有一个计数器，同一个用户名合计每 5 分钟能试 20 次。
//
// 三条规则：
//
//   - 失败计数：同一来源或同一用户名（不分大小写）在 5 分钟内失败 10 次后，拒绝到窗口过去（ErrThrottled，
//     调用方回 429）。来源按 IPv4 地址、IPv6 的 /64 计数：一个 IPv6 用户通常分到整个 /64，按完整地址计数时
//     每个请求换一个地址就绕过了。登录成功清掉该用户名的计数，来源的不清（同一来源上的猜测不因猜中一个而
//     归零）。
//   - 检查与占位是一步（Checkpoint 1 审计 S8）：Begin 在同一把锁里检查并为这次尝试占位，在途的尝试与已记下的
//     失败一起计数，两者之和达到上限即拒绝；结束时 Attempt.Fail 把占位换成一次失败，Attempt.Succeed 释放占位。
//     原先先检查、放锁、花约 100 毫秒算 PBKDF2，算完才记失败，同时到达的请求都看到“不足 10 次”，一阵并发就能
//     对一个账号试任意多个口令。
//   - 并发上限：全进程同时在核对的口令至多 GOMAXPROCS 个（Options.Slots）；槽位满时立即拒绝（ErrBusy，调用方
//     回 503 加 Retry-After），不排队。每次核对约 100 毫秒 CPU，网关的同一个监听还承载主入口、/clusters 与
//     agent 隧道；不设上限时，一个客户端用 HTTP/2 的多路复用就能让网关同时算几百个哈希，把这些一起拖垮。
//
// 计数只在进程内存里，多副本时各副本各计各的（RFC 0001 §6.10“失败计数”）。不锁定账号：窗口过去即恢复，免得
// 被人用来长期锁死别人。§6.10 的退避写法（连续 5 次后每次等待加倍，上限 15 分钟）还没有实现，这里仍是固定窗口。
//
// 计数的主体是登录名。别的端点要按别的主体计数（例如令牌端点按 client_id，MCP 规格 9.5）时，另用 New 建一个
// Limiter，不要与登录名共用一张表。
package loginlimit

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 默认取值（Options 里为零的项用这些）。
const (
	// DefaultWindow 是失败计数的窗口。
	DefaultWindow = 5 * time.Minute
	// DefaultLimit 是窗口内允许的失败次数（在途的尝试一起算）。
	DefaultLimit = 10
	// DefaultMaxKeys 是计数表的软上限：超过时先清掉窗口外的项，免得过期的用户名与来源越积越多。窗口内的项清不掉，
	// 它们的增长受来源计数约束：每个来源（IPv4 地址或 IPv6 的 /64）每个窗口至多记 10 次失败，也就至多带进 10 个
	// 用户名。
	DefaultMaxKeys = 10000
	// BusyRetryAfter 是槽位满时 503 响应的 Retry-After：一次核对约 100 毫秒，1 秒后多半已有空位。
	BusyRetryAfter = time.Second

	// ipv6Prefix 是 IPv6 来源的计数粒度。
	ipv6Prefix = 64
)

var (
	// ErrThrottled 表示这个来源或用户名的失败次数（加在途的尝试）已到上限，暂时拒绝。
	ErrThrottled = errors.New("too many failed sign-in attempts")
	// ErrBusy 表示全进程同时在核对的口令已到上限，暂时拒绝；不计为失败。
	ErrBusy = errors.New("too many sign-in attempts in progress, retry shortly")
)

// Options 是 Limiter 的取值，为零的项用默认值。
type Options struct {
	// Window 是失败计数的窗口，默认 DefaultWindow。
	Window time.Duration
	// Limit 是窗口内允许的失败次数，默认 DefaultLimit。
	Limit int
	// MaxKeys 是计数表的大小，默认 DefaultMaxKeys。
	MaxKeys int
	// Slots 是同时核对口令的上限，默认 runtime.GOMAXPROCS(0)：PBKDF2 是纯 CPU 计算，多于核数的并发只会让
	// 每个请求都更慢、让同一进程里的别的请求排更久的队。
	Slots int
}

// Limiter 是失败计数与口令核对的并发上限。零值不可用，用 New 或 Default。
type Limiter struct {
	window  time.Duration
	limit   int
	maxKeys int
	slots   int

	mu sync.Mutex
	// failures 是各键在窗口内的失败时刻，按记录的先后排列。
	failures map[string][]time.Time
	// pending 是各键在途的尝试数：Begin 时加一，结束时减一。
	pending map[string]int
	// active 是占着槽位的尝试数。
	active int
}

// New 返回一个 Limiter。
func New(o Options) *Limiter {
	l := &Limiter{
		window:   o.Window,
		limit:    o.Limit,
		maxKeys:  o.MaxKeys,
		slots:    o.Slots,
		failures: map[string][]time.Time{},
		pending:  map[string]int{},
	}
	if l.window <= 0 {
		l.window = DefaultWindow
	}
	if l.limit <= 0 {
		l.limit = DefaultLimit
	}
	if l.maxKeys <= 0 {
		l.maxKeys = DefaultMaxKeys
	}
	if l.slots <= 0 {
		l.slots = max(1, runtime.GOMAXPROCS(0))
	}
	return l
}

var defaultLimiter = sync.OnceValue(func() *Limiter { return New(Options{}) })

// Default 返回进程里共用的 Limiter。authserver.Local 与 authorigin.Server 没有另给 Limiter 时都用它，两个
// 登录页由此共用同一份计数与同一组槽位，不必在接线处传同一个实例。
func Default() *Limiter { return defaultLimiter() }

// Begin 为来源 remoteIP（ClientIP 的结果）上对登录名 name 的一次口令核对占位：检查与占位在同一把锁里完成。
// 这个来源或登录名已记下的失败加在途的尝试达到上限时返回 ErrThrottled；全进程的槽位用完时返回 ErrBusy（先查
// 前者：被限速的请求不算哈希，不必占槽位）。两种拒绝都不占位、不计失败。
//
// 成功时调用方必须以 Fail 或 Succeed 结束这次尝试，并且应当 defer Close：核对中途 panic 时 Close 把这次尝试
// 记为失败并归还槽位，槽位不会漏掉。
func (l *Limiter) Begin(remoteIP, name string, now time.Time) (*Attempt, error) {
	a := &Attempt{l: l, keys: [2]string{ipKey(remoteIP), userKey(name)}, begun: now}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range a.keys {
		if len(l.recent(k, now))+l.pending[k] >= l.limit {
			return nil, ErrThrottled
		}
	}
	if l.active >= l.slots {
		return nil, ErrBusy
	}
	l.active++
	for _, k := range a.keys {
		l.pending[k]++
	}
	return a, nil
}

// Attempt 是 Begin 占下的一次口令核对。
type Attempt struct {
	l *Limiter
	// keys 是来源键与用户名键。
	keys  [2]string
	begun time.Time
	// done 由 l.mu 保护：每次尝试只结束一次，重复的 Fail、Succeed、Close 不再改计数。
	done bool
}

type outcome int

const (
	failed outcome = iota
	succeeded
)

// Fail 结束这次尝试并记一次失败（来源与登录名各一次）。
func (a *Attempt) Fail(now time.Time) { a.end(failed, now) }

// Succeed 结束这次尝试，清掉该登录名的失败计数（来源的不清）。
func (a *Attempt) Succeed() { a.end(succeeded, time.Time{}) }

// Close 在这次尝试还没有结束时把它记为失败（时刻取 Begin 时），已结束时什么也不做。正常路径总会先调 Fail 或
// Succeed，走到这里的只有核对中途 panic 之类的异常：按失败计数比白白归还占位更保守。
func (a *Attempt) Close() { a.end(failed, a.begun) }

func (a *Attempt) end(o outcome, now time.Time) {
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.done {
		return
	}
	a.done = true
	l.active--
	for _, k := range a.keys {
		l.pending[k]--
		if l.pending[k] <= 0 {
			delete(l.pending, k)
		}
	}
	switch o {
	case failed:
		l.record(a.keys, now)
	case succeeded:
		delete(l.failures, a.keys[1])
	}
}

// record 给各键记一次失败。调用方持锁。
func (l *Limiter) record(keys [2]string, now time.Time) {
	if len(l.failures) > l.maxKeys {
		for k := range l.failures {
			l.recent(k, now)
		}
	}
	for _, k := range keys {
		l.failures[k] = append(l.recent(k, now), now)
	}
}

// recent 返回 k 在窗口内的失败时刻，顺带清掉窗口外的。调用方持锁。
func (l *Limiter) recent(k string, now time.Time) []time.Time {
	keep := slices.DeleteFunc(l.failures[k], func(t time.Time) bool { return now.Sub(t) >= l.window })
	if len(keep) == 0 {
		delete(l.failures, k)
		return nil
	}
	l.failures[k] = keep
	return keep
}

// userKey 是登录名的键：不分大小写（平台的用户名本来就是小写，大小写不同的写法不能各算一份）。
func userKey(name string) string { return "user:" + strings.ToLower(name) }

// ipKey 是来源的键：IPv4（含 IPv4 映射的 IPv6 地址）按完整地址，IPv6 按所在的 /64（去掉 zone）。解析不了的
// （例如监听在 Unix 套接字上）原样计数。
func ipKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "ip:" + ip
	}
	a = a.Unmap()
	if a.Is4() {
		return "ip:" + a.String()
	}
	p, err := a.Prefix(ipv6Prefix)
	if err != nil {
		return "ip:" + a.WithZone("").String()
	}
	return "ip:" + p.String()
}

// ClientIP 取直连的对端地址（不带端口），用于计数与日志。不信任 X-Forwarded-For：网关直接对外监听（总体设计
// 4.1），前面没有可信的代理，客户端自己写的转发头不能决定按哪个来源计数。
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// SetBusyRetryAfter 写槽位满时 503 响应的 Retry-After（秒）。
func SetBusyRetryAfter(h http.Header) {
	h.Set("Retry-After", strconv.Itoa(int(BusyRetryAfter/time.Second)))
}
