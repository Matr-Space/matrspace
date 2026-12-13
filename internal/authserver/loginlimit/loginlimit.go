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
// 规则：
//
//   - 失败计数：同一来源或同一用户名（不分大小写）在 5 分钟内失败 10 次后，拒绝到窗口过去（ErrThrottled，
//     调用方回 429）。来源按 IPv4 地址、IPv6 的 /64 计数：一个 IPv6 用户通常分到整个 /64，按完整地址计数时
//     每个请求换一个地址就绕过了。IPv6 来源另按所在的 /48 合计，上限是 10 倍（100 次）：隧道服务商免费发给
//     任何人一个 /48，里面有 65536 个 /64，只按 /64 计数时一个人就有六万多个来源，拿同一个口令对许多用户名
//     逐个试（口令喷洒）时用户名的计数挡不住，只有来源的计数挡得住。IPv4 仍按完整地址，不按网段合计，免得把
//     同一个 NAT 后面的用户一起挡住。登录成功清掉该用户名的计数，来源的不清（同一来源上的猜测不因猜中一个而
//     归零）。超过 253 字节的用户名不可能是平台用户（用户名是 Kubernetes 对象名），一律记在同一个键上，免得
//     一个 16 KB 的表单让计数表替攻击者存 16 KB 的键。
//   - 检查与占位是一步（Checkpoint 1 审计 S8）：Begin 在同一把锁里检查并为这次尝试占位，在途的尝试与已记下的
//     失败一起计数，两者之和达到上限即拒绝；结束时 Attempt.Fail 把占位换成一次失败，Attempt.Succeed 释放占位。
//     原先先检查、放锁、花约 100 毫秒算 PBKDF2，算完才记失败，同时到达的请求都看到“不足 10 次”，一阵并发就能
//     对一个账号试任意多个口令。
//   - 并发上限：全进程同时在核对的口令至多 GOMAXPROCS 个（Options.Slots），一个 IPv6 的 /48 至多占一半；满时
//     立即拒绝（ErrBusy，调用方回 503 加 Retry-After），不排队。每次核对约 100 毫秒 CPU，网关的同一个监听还
//     承载主入口、/clusters 与 agent 隧道；不设上限时，一个客户端用 HTTP/2 的多路复用就能让网关同时算几百个
//     哈希，把这些一起拖垮。
//   - 计数表：过期的失败按记下的先后从队列头上逐项清掉，每次失败摊到的清理是常数（S8 的复核：原先计数表超过
//     软上限后每记一次失败都把整张表扫一遍，窗口内的项清不掉，表大了以后每次失败都在两个登录页共用的锁里
//     花 O(n)，几万个 /64 的空口令请求就能让锁一直被占着、登录全部卡住）。表里的键数有硬上限
//     （Options.MaxKeys）：到了上限，带着表里没有的键的尝试按 ErrBusy 拒绝（失败即关闭），已在表里的来源与
//     用户名照常计数。不淘汰旧键：淘汰的话，攻击者灌满表就能把某个账号的失败计数挤掉，接着再试。
//
// 计数只在进程内存里，多副本时各副本各计各的（RFC 0001 §6.10“失败计数”）。不锁定账号：窗口过去即恢复，免得
// 被人用来长期锁死别人。§6.10 的退避写法（连续 5 次后每次等待加倍，上限 15 分钟）还没有实现，这里仍是固定窗口。
//
// 计数的主体是登录名。别的端点要按别的主体计数（例如令牌端点按 client_id，MCP 规格 9.5）时，另用 New 建一个
// Limiter，不要与登录名共用一张表。
package loginlimit

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 默认取值（Options 里为零的项用这些）。
const (
	// DefaultWindow 是失败计数的窗口。
	DefaultWindow = 5 * time.Minute
	// DefaultLimit 是窗口内允许的失败次数（在途的尝试一起算）。IPv6 的 /48 合计的上限是它的 blockLimitFactor 倍。
	DefaultLimit = 10
	// DefaultMaxKeys 是计数表里键数的硬上限：到了上限，带着表里没有的键的尝试按 ErrBusy 拒绝。表满时的
	// 内存约十几 MB（最坏是每个键都记满 10 次失败：4 万个键、40 万个队列项）。正常的登录失败远到不了这个数：
	// 一个来源一个窗口至多带进 1 个来源键（IPv6 另加 1 个 /48 的键）与 10 个用户名，一个 /48 合计至多 100 次
	// 失败，灌满这张表要几千个 IPv4 地址或几百个 /48 在同一个窗口里一起失败。
	DefaultMaxKeys = 40000
	// BusyRetryAfter 是槽位满时 503 响应的 Retry-After：一次核对约 100 毫秒，1 秒后多半已有空位。
	BusyRetryAfter = time.Second

	// ipv6Prefix 是 IPv6 来源的计数粒度。
	ipv6Prefix = 64
	// ipv6BlockPrefix 是 IPv6 来源合计的粒度：隧道服务商与许多运营商发给一个用户的是一个 /48。
	ipv6BlockPrefix = 48
	// blockLimitFactor 是一个 /48 合计的失败上限相对 Limit 的倍数。一个 /48 里通常不止一个用户（一个家庭、
	// 一个办公室），上限比单个来源宽；但也只有 10 倍，同一个人换遍 6 万多个 /64 也只多这些次。
	blockLimitFactor = 10
	// maxUsernameLength 是平台用户名的最大长度（Kubernetes 对象名，DNS 子域名至多 253 字节），与
	// authserver.Local、authorigin.Server 核对口令前的长度检查一致。
	maxUsernameLength = 253
	// overlongUserKey 是超长用户名共用的键。它没有 "user:" 前缀，与任何用户名的键都不相同。
	overlongUserKey = "user-overlong"
)

var (
	// ErrThrottled 表示这个来源或用户名的失败次数（加在途的尝试）已到上限，暂时拒绝。
	ErrThrottled = errors.New("too many failed sign-in attempts")
	// ErrBusy 表示同时在核对的口令已到上限（全进程的槽位，或这个 /48 能占的槽位），或者计数表已满，暂时拒绝；
	// 不计为失败。下面两个错误包着它，调用方用 errors.Is 判断。
	ErrBusy = errors.New("too many sign-in attempts in progress, retry shortly")

	// errBlockBusy 是这个 IPv6 /48 在途的核对已占到它能占的槽位。
	errBlockBusy = fmt.Errorf("%w: too many password checks in progress from this IPv6 /48", ErrBusy)
	// errTableFull 是计数表已到硬上限，这次尝试带着表里没有的键。
	errTableFull = fmt.Errorf("%w: sign-in failure table is full", ErrBusy)
)

// Options 是 Limiter 的取值，为零的项用默认值。
type Options struct {
	// Window 是失败计数的窗口，默认 DefaultWindow。
	Window time.Duration
	// Limit 是窗口内允许的失败次数，默认 DefaultLimit。
	Limit int
	// MaxKeys 是计数表里键数的硬上限，默认 DefaultMaxKeys。
	MaxKeys int
	// Slots 是同时核对口令的上限，默认 runtime.GOMAXPROCS(0)：PBKDF2 是纯 CPU 计算，多于核数的并发只会让
	// 每个请求都更慢、让同一进程里的别的请求排更久的队。一个 IPv6 的 /48 至多占其中一半（至少 1 个）。
	Slots int
}

// Limiter 是失败计数与口令核对的并发上限。零值不可用，用 New 或 Default。
type Limiter struct {
	window     time.Duration
	limit      int
	blockLimit int
	maxKeys    int
	slots      int
	blockSlots int

	mu sync.Mutex
	// failures 是各键在窗口内的失败次数。
	failures map[string]*tally
	// stamps 是记下的每次失败（每个键一项），按记录的先后排列；过期的从头上逐项出队，各减一次对应键的计数，
	// 减到零时把键从表里删掉。每次失败只进队、出队各一次，清理摊到每次失败上是常数，不必扫整张表；表里也
	// 不必再为每个键另存一份失败时刻。
	stamps []stamp
	// pending 是各键在途的尝试数：Begin 时加一，结束时减一。
	pending map[string]int
	// active 是占着槽位的尝试数。
	active int
}

// tally 是一个键在窗口内的失败次数。
//
// 清理队列里的项指向记下它们时的那个 tally，而不是按键名去找：登录成功清掉用户名的计数时表里的 tally 被删掉，
// 之后再失败会建一个新的；旧项出队时只减旧的那个，不会把成功之后重新记下的失败减掉。
type tally struct {
	key string
	n   int
}

// stamp 是清理队列里的一项：t 的键在 at 记了一次失败。
type stamp struct {
	at time.Time
	t  *tally
}

// New 返回一个 Limiter。
func New(o Options) *Limiter {
	l := &Limiter{
		window:   o.Window,
		limit:    o.Limit,
		maxKeys:  o.MaxKeys,
		slots:    o.Slots,
		failures: map[string]*tally{},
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
	l.blockLimit = blockLimitFactor * l.limit
	l.blockSlots = max(1, l.slots/2)
	return l
}

var defaultLimiter = sync.OnceValue(func() *Limiter { return New(Options{}) })

// Default 返回进程里共用的 Limiter。authserver.Local 与 authorigin.Server 没有另给 Limiter 时都用它，两个
// 登录页由此共用同一份计数与同一组槽位，不必在接线处传同一个实例。
func Default() *Limiter { return defaultLimiter() }

// Attempt 的计数键的下标。
const (
	keyUser   = iota // 用户名
	keySource        // 来源：IPv4 地址或 IPv6 的 /64
	keyBlock         // IPv6 来源所在的 /48；IPv4 来源没有，为空
	numKeys
)

// Begin 为来源 remoteIP（ClientIP 的结果）上对登录名 name 的一次口令核对占位：检查与占位在同一把锁里完成。
// 这个来源（或它所在的 /48）或登录名已记下的失败加在途的尝试达到上限时返回 ErrThrottled；同时在核对的口令
// 已满（全进程的槽位，或这个 /48 能占的一半）、或者计数表已满而这次尝试带着表里没有的键时，返回包着 ErrBusy
// 的错误（先查限速：被限速的请求不算哈希，不必占槽位）。拒绝都不占位、不计失败。
//
// 成功时调用方必须以 Fail 或 Succeed 结束这次尝试，并且应当 defer Close：核对中途 panic 时 Close 把这次尝试
// 记为失败并归还槽位，槽位不会漏掉。
func (l *Limiter) Begin(remoteIP, name string, now time.Time) (*Attempt, error) {
	a := &Attempt{l: l, begun: now}
	a.keys[keyUser] = userKey(name)
	a.keys[keySource] = ipKey(remoteIP)
	a.keys[keyBlock] = blockKey(remoteIP)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expire(now)
	for i, k := range a.keys {
		if k != "" && l.count(k)+l.pending[k] >= l.limitOf(i) {
			return nil, ErrThrottled
		}
	}
	if len(l.failures) >= l.maxKeys {
		// 失败即关闭：表满时不再收新键，也不淘汰旧键（淘汰的话灌满表就能挤掉别人的失败计数）。已在表里的键
		// 照常计数，被限速的照样限速（上面已查过）。在途尝试带进的新键至多 numKeys*slots 个，表的大小因此
		// 不超过 maxKeys+numKeys*slots。
		for _, k := range a.keys {
			if _, ok := l.failures[k]; k != "" && !ok {
				return nil, errTableFull
			}
		}
	}
	if b := a.keys[keyBlock]; b != "" && l.pending[b] >= l.blockSlots {
		return nil, errBlockBusy
	}
	if l.active >= l.slots {
		return nil, ErrBusy
	}
	l.active++
	for _, k := range a.keys {
		if k != "" {
			l.pending[k]++
		}
	}
	return a, nil
}

// count 是键 k 在窗口内记下的失败次数。调用方持锁，并且先 expire。
func (l *Limiter) count(k string) int {
	if t := l.failures[k]; t != nil {
		return t.n
	}
	return 0
}

// limitOf 是第 i 个计数键的上限。
func (l *Limiter) limitOf(i int) int {
	if i == keyBlock {
		return l.blockLimit
	}
	return l.limit
}

// Attempt 是 Begin 占下的一次口令核对。
type Attempt struct {
	l *Limiter
	// keys 是用户名键、来源键与 /48 键（下标见 keyUser 等），没有的为空。
	keys  [numKeys]string
	begun time.Time
	// done 由 l.mu 保护：每次尝试只结束一次，重复的 Fail、Succeed、Close 不再改计数。
	done bool
}

type outcome int

const (
	failed outcome = iota
	succeeded
)

// Fail 结束这次尝试并记一次失败（用户名、来源与来源所在的 /48 各一次）。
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
		if k == "" {
			continue
		}
		l.pending[k]--
		if l.pending[k] <= 0 {
			delete(l.pending, k)
		}
	}
	switch o {
	case failed:
		l.record(a.keys, now)
	case succeeded:
		// 清理队列里这个键的项留到过期时出队：它们指向被删掉的旧 tally，出队时不影响之后新记的失败。
		delete(l.failures, a.keys[keyUser])
	}
}

// record 给各键记一次失败。调用方持锁。
func (l *Limiter) record(keys [numKeys]string, now time.Time) {
	l.expire(now)
	for _, k := range keys {
		if k == "" {
			continue
		}
		t := l.failures[k]
		if t == nil {
			t = &tally{key: k}
			l.failures[k] = t
		}
		t.n++
		l.stamps = append(l.stamps, stamp{at: now, t: t})
	}
}

// expire 从清理队列头上清掉窗口外的项，各减一次对应键的计数，键的失败全部过期时把它从表里删掉。调用方持锁。
//
// 队列按记录的先后排列，时刻大体递增，但不严格：Close 记的是 Begin 的时刻，几个请求各自取了时间再先后进锁
// 也会差一点。乱序的项要等排在它前面的项过期才出队，也就是多算一会儿（至多一次核对的时长），偏向多限速，
// 不会少算。生产环境的时刻来自 time.Now，带单调时钟读数，墙上时钟往回拨不会让队列卡住。
func (l *Limiter) expire(now time.Time) {
	n := 0
	for n < len(l.stamps) && now.Sub(l.stamps[n].at) >= l.window {
		t := l.stamps[n].t
		t.n--
		if t.n <= 0 && l.failures[t.key] == t {
			delete(l.failures, t.key)
		}
		n++
	}
	if n == 0 {
		return
	}
	// 清零出队的项，它们指向的 tally 与键的字符串才能被回收；队列空了就放掉底层数组，攻击过后不一直占着
	// 那么大的数组。
	clear(l.stamps[:n])
	l.stamps = l.stamps[n:]
	if len(l.stamps) == 0 {
		l.stamps = nil
	}
}

// userKey 是登录名的键：不分大小写（平台的用户名本来就是小写，大小写不同的写法不能各算一份）。超过 253 字节
// 的登录名不可能是平台用户，共用一个键：键的长度因此有界（"user:" 加至多 253 字节的小写形式），一个来源一个
// 窗口带进计数表的键也就至多几 KB，而不是表单上限 16 KB 乘以失败次数；这些名字合计 10 次失败后一起限速，不影响
// 任何真实用户。
func userKey(name string) string {
	if len(name) > maxUsernameLength {
		return overlongUserKey
	}
	return "user:" + strings.ToLower(name)
}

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

// blockKey 是 IPv6 来源合计的键：所在的 /48（去掉 zone）。IPv4（含 IPv4 映射的 IPv6 地址）与解析不了的来源
// 返回空串，不另合计：IPv4 按网段合计会把同一个运营商 NAT 后面的用户一起挡住。
func blockKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	a = a.Unmap()
	if !a.Is6() {
		return ""
	}
	p, err := a.WithZone("").Prefix(ipv6BlockPrefix)
	if err != nil {
		return ""
	}
	return "ip48:" + p.String()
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
