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

package loginlimit

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Unix(1_797_000_000, 0)

// failN 在 ip 上对 name 连续失败 n 次（每次都应被放行）。
func failN(t *testing.T, l *Limiter, ip, name string, n int, now time.Time) {
	t.Helper()
	for i := range n {
		a, err := l.Begin(ip, name, now)
		if err != nil {
			t.Fatalf("第 %d 次尝试应放行，得到 %v", i+1, err)
		}
		a.Fail(now)
	}
}

// counts 是计数表的快照（键到失败次数），用于断言与失败信息。
func counts(l *Limiter) map[string]int {
	m := make(map[string]int, len(l.failures))
	for k, t := range l.failures {
		m[k] = t.n
	}
	return m
}

// stampsOf 是清理队列里键 k 的各项的时刻，按入队的先后。
func stampsOf(l *Limiter, k string) []time.Time {
	var at []time.Time
	for _, s := range l.stamps {
		if s.t.key == k {
			at = append(at, s.at)
		}
	}
	return at
}

func wantErr(t *testing.T, l *Limiter, ip, name string, now time.Time, want error) {
	t.Helper()
	a, err := l.Begin(ip, name, now)
	if !errors.Is(err, want) {
		t.Fatalf("Begin(%q, %q) = %v，期望 %v", ip, name, err, want)
	}
	if a != nil {
		a.Succeed()
	}
}

// 同一来源或同一用户名在窗口内失败 Limit 次后拒绝，窗口过去后恢复；用户名不分大小写；登录成功只清用户名的计数。
func TestFailureWindow(t *testing.T) {
	l := New(Options{})
	failN(t, l, "203.0.113.7", "alice", DefaultLimit, t0)
	wantErr(t, l, "198.51.100.1", "ALICE", t0, ErrThrottled) // 换来源、换大小写也算同一个用户名
	wantErr(t, l, "203.0.113.7", "bob", t0, ErrThrottled)    // 同一来源换用户名
	wantErr(t, l, "198.51.100.1", "bob", t0, nil)            // 两样都不同的放行
	wantErr(t, l, "203.0.113.7", "alice", t0.Add(DefaultWindow-time.Second), ErrThrottled)
	wantErr(t, l, "203.0.113.7", "alice", t0.Add(DefaultWindow), nil)

	// 成功清掉用户名的计数，来源的不清。
	l = New(Options{})
	failN(t, l, "203.0.113.7", "alice", DefaultLimit-1, t0)
	a, err := l.Begin("203.0.113.7", "alice", t0)
	if err != nil {
		t.Fatal(err)
	}
	a.Succeed()
	failN(t, l, "198.51.100.1", "alice", DefaultLimit-1, t0) // 用户名的计数已归零
	failN(t, l, "203.0.113.7", "carol", 1, t0)               // 来源上第 10 次失败
	wantErr(t, l, "203.0.113.7", "dave", t0, ErrThrottled)
}

// S8 的回归：同时到达的尝试在 Begin 里一次检查并占位，在途的与已记下的失败一起计数。64 个同时到达的尝试
// 恰好 Limit 个放行（槽位足够时），其余全部 ErrThrottled；之后的尝试照样 ErrThrottled。
func TestConcurrentBeginReservesAtomically(t *testing.T) {
	const n = 64
	l := New(Options{Slots: n})
	var (
		mu         sync.Mutex
		admitted   []*Attempt
		throttled  int
		begun, all sync.WaitGroup
	)
	start := make(chan struct{})
	release := make(chan struct{})
	begun.Add(n)
	all.Add(n)
	for range n {
		go func() {
			defer all.Done()
			<-start
			a, err := l.Begin("203.0.113.7", "alice", t0)
			mu.Lock()
			switch {
			case err == nil:
				admitted = append(admitted, a)
			case errors.Is(err, ErrThrottled):
				throttled++
			default:
				t.Errorf("Begin = %v", err)
			}
			mu.Unlock()
			begun.Done()
			if err == nil {
				// 等全部 64 个都过了 Begin 才结束：放行的尝试在这段时间里都在途，正是 S8 的竞争窗口。
				<-release
				a.Fail(t0)
			}
		}()
	}
	close(start)
	begun.Wait()
	close(release)
	all.Wait()
	if len(admitted) != DefaultLimit || throttled != n-DefaultLimit {
		t.Fatalf("放行 %d、限速 %d，期望恰好放行 %d 个", len(admitted), throttled, DefaultLimit)
	}
	wantErr(t, l, "203.0.113.7", "alice", t0, ErrThrottled)
	if len(l.pending) != 0 || l.active != 0 {
		t.Fatalf("结束后占位应全部归还：pending=%v active=%d", l.pending, l.active)
	}
}

// 在途的尝试也占名额：已失败 Limit-1 次时只放行一个在途的尝试；它成功后计数归零，失败后仍拒绝。
func TestPendingCountsTowardLimit(t *testing.T) {
	l := New(Options{})
	failN(t, l, "203.0.113.7", "alice", DefaultLimit-1, t0)
	a, err := l.Begin("203.0.113.7", "alice", t0)
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, l, "198.51.100.1", "alice", t0, ErrThrottled) // 用户名键：9 次失败 + 1 个在途
	wantErr(t, l, "203.0.113.7", "bob", t0, ErrThrottled)    // 来源键同样
	a.Fail(t0)
	wantErr(t, l, "198.51.100.1", "alice", t0, ErrThrottled)
}

// 槽位满时立即 ErrBusy，不排队、不占位、不计失败；有尝试结束后又能进来。被限速的请求不占槽位，先报 ErrThrottled。
func TestSlots(t *testing.T) {
	l := New(Options{Slots: 2, Limit: 3})
	a1, err := l.Begin("203.0.113.1", "alice", t0)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := l.Begin("203.0.113.2", "bob", t0)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		wantErr(t, l, "203.0.113.3", "carol", t0, ErrBusy)
	}
	if _, ok := l.failures["user:carol"]; ok || l.pending["user:carol"] != 0 {
		t.Fatalf("ErrBusy 不应计失败或占位：failures=%v pending=%v", counts(l), l.pending)
	}
	a1.Fail(t0)
	a3, err := l.Begin("203.0.113.3", "carol", t0)
	if err != nil {
		t.Fatalf("有空位后应放行：%v", err)
	}
	// 槽位又满了；alice 的来源与用户名各已失败 1 次，再记 2 次就到 Limit=3。
	a2.Succeed()
	failN(t, l, "203.0.113.1", "alice", 2, t0)
	a4, err := l.Begin("203.0.113.4", "dave", t0)
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, l, "203.0.113.1", "alice", t0, ErrThrottled) // 槽位满且被限速：报限速
	wantErr(t, l, "203.0.113.5", "erin", t0, ErrBusy)
	a3.Succeed()
	a4.Succeed()
	if l.active != 0 {
		t.Fatalf("active = %d", l.active)
	}
}

// 默认槽位数是 GOMAXPROCS。
func TestDefaultSlots(t *testing.T) {
	if got, want := New(Options{}).slots, max(1, runtime.GOMAXPROCS(0)); got != want {
		t.Fatalf("默认槽位 %d，期望 GOMAXPROCS=%d", got, want)
	}
	first, second := Default(), Default()
	if first == nil || first != second {
		t.Fatal("Default 应总是同一个实例")
	}
}

// IPv6 来源按 /64 计数（含 zone 的链路本地地址去掉 zone）；IPv4 映射的 IPv6 地址与对应的 IPv4 地址是同一个来源。
func TestIPKey(t *testing.T) {
	for _, tc := range []struct{ a, b string }{
		{"2001:db8:a:b::1", "2001:db8:a:b:ffff:ffff:ffff:ffff"},
		{"2001:db8:a:b::1", "2001:DB8:A:B:1:2:3:4"},
		{"fe80::1%en0", "fe80::2%en1"},
		{"::ffff:203.0.113.7", "203.0.113.7"},
	} {
		if ipKey(tc.a) != ipKey(tc.b) {
			t.Errorf("%s 与 %s 应是同一个来源：%q != %q", tc.a, tc.b, ipKey(tc.a), ipKey(tc.b))
		}
	}
	for _, tc := range []struct{ a, b string }{
		{"2001:db8:a:b::1", "2001:db8:a:c::1"},
		{"203.0.113.7", "203.0.113.8"},
		{"@", "@other"},
	} {
		if ipKey(tc.a) == ipKey(tc.b) {
			t.Errorf("%s 与 %s 应是不同的来源：%q", tc.a, tc.b, ipKey(tc.a))
		}
	}

	// /48 的键：同一个 /48 里的地址相同（zone 去掉），不同的 /48 不同；IPv4、IPv4 映射的地址与解析不了的来源没有。
	for _, tc := range []struct{ a, b string }{
		{"2001:db8:a:b::1", "2001:db8:a:ffff:1:2:3:4"},
		{"fe80::1%en0", "fe80::ffff:1%en1"},
	} {
		if blockKey(tc.a) == "" || blockKey(tc.a) != blockKey(tc.b) {
			t.Errorf("%s 与 %s 应在同一个 /48：%q != %q", tc.a, tc.b, blockKey(tc.a), blockKey(tc.b))
		}
	}
	if blockKey("2001:db8:a::1") == blockKey("2001:db8:b::1") {
		t.Errorf("不同的 /48 应是不同的键：%q", blockKey("2001:db8:a::1"))
	}
	for _, ip := range []string{"203.0.113.7", "::ffff:203.0.113.7", "@"} {
		if got := blockKey(ip); got != "" {
			t.Errorf("%s 不应有 /48 的键，得到 %q", ip, got)
		}
	}

	l := New(Options{})
	for i := range DefaultLimit {
		failN(t, l, fmt.Sprintf("2001:db8:a:b::%x", i+1), fmt.Sprintf("user%d", i), 1, t0)
	}
	wantErr(t, l, "2001:db8:a:b:dead:beef::1", "fresh", t0, ErrThrottled)
	wantErr(t, l, "2001:db8:a:c::1", "fresh", t0, nil)
}

// Close 只在尝试没有结束时起作用：按失败计（Begin 的时刻）并归还槽位；Fail、Succeed 之后的 Close 与重复结束都不再改计数。
func TestCloseAndIdempotentEnd(t *testing.T) {
	l := New(Options{Slots: 1})
	func() {
		a, err := l.Begin("203.0.113.7", "alice", t0)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		defer func() { _ = recover() }()
		panic("核对中途出错")
	}()
	if at := stampsOf(l, "user:alice"); l.active != 0 || l.count("user:alice") != 1 || len(at) != 1 || !at[0].Equal(t0) {
		t.Fatalf("panic 后应归还槽位并记一次失败（时刻取 Begin 时）：active=%d failures=%v stamps=%v", l.active, counts(l), at)
	}

	a, err := l.Begin("203.0.113.7", "alice", t0)
	if err != nil {
		t.Fatal(err)
	}
	a.Fail(t0)
	a.Fail(t0)
	a.Succeed()
	a.Close()
	if l.active != 0 || l.count("user:alice") != 2 || len(stampsOf(l, "user:alice")) != 2 || len(l.pending) != 0 {
		t.Fatalf("重复结束不应再改计数：active=%d failures=%v pending=%v", l.active, counts(l), l.pending)
	}
}

// 过期的失败按队列逐项清掉，不等计数表涨到上限（原先的软上限只在表超过 MaxKeys 时才扫一遍）；表里的键数到了
// 硬上限后，带着新键的尝试按 ErrBusy 拒绝（失败即关闭，不淘汰旧键），已在表里的来源与用户名照常计数与限速；
// 窗口过去后表清空，又能收新键。
func TestExpiryAndHardCap(t *testing.T) {
	l := New(Options{MaxKeys: 8})
	for i := range 4 {
		failN(t, l, fmt.Sprintf("203.0.113.%d", i), fmt.Sprintf("u%d", i), 1, t0)
	}
	if len(l.failures) != 8 || len(l.stamps) != 8 {
		t.Fatalf("表项 %d、队列 %d，期望各 8", len(l.failures), len(l.stamps))
	}
	// 表满：来源或用户名有一样是新的就拒绝，不计失败、不占位、不挤掉旧键。
	for _, tc := range []struct{ ip, name string }{
		{"198.51.100.1", "fresh"},
		{"203.0.113.0", "fresh"},
		{"198.51.100.1", "u0"},
	} {
		a, err := l.Begin(tc.ip, tc.name, t0)
		if !errors.Is(err, ErrBusy) || a != nil {
			t.Fatalf("表满时 Begin(%q, %q) = %v，期望 ErrBusy", tc.ip, tc.name, err)
		}
	}
	if len(l.failures) != 8 || len(l.pending) != 0 || l.active != 0 {
		t.Fatalf("表满的拒绝不应改计数：failures=%v pending=%v active=%d", counts(l), l.pending, l.active)
	}
	// 已在表里的键照常计数：u0 在 203.0.113.0 上再失败到 Limit 次后限速（报限速，不是表满）。
	failN(t, l, "203.0.113.0", "u0", DefaultLimit-1, t0)
	wantErr(t, l, "203.0.113.0", "u0", t0, ErrThrottled)
	if len(l.failures) != 8 {
		t.Fatalf("表项 %d", len(l.failures))
	}

	// 窗口过去后，下一次 Begin 先把过期的项全部清掉，表与队列都空了，新键又能进来。
	later := t0.Add(DefaultWindow)
	a, err := l.Begin("198.51.100.1", "fresh", later)
	if err != nil {
		t.Fatalf("窗口过去后应放行：%v", err)
	}
	if len(l.failures) != 0 || l.stamps != nil {
		t.Fatalf("窗口外的项应全部清掉：failures=%v stamps=%d", counts(l), len(l.stamps))
	}
	a.Fail(later)
	if len(l.failures) != 2 || len(l.stamps) != 2 {
		t.Fatalf("表项 %v、队列 %d，期望各 2", counts(l), len(l.stamps))
	}

	// 表远没到上限时过期的项照样清：记失败时就出队，不等表涨上去。
	l = New(Options{})
	failN(t, l, "203.0.113.7", "alice", 3, t0)
	failN(t, l, "203.0.113.8", "bob", 1, later)
	if _, ok := l.failures["user:alice"]; ok || len(l.failures) != 2 || len(l.stamps) != 2 {
		t.Fatalf("过期的项应在记下一次失败时清掉：failures=%v stamps=%d", counts(l), len(l.stamps))
	}

	// 登录成功清掉用户名的计数后再失败：成功之前记下的项出队时只减旧的计数，不减成功之后新记的失败。
	l = New(Options{})
	failN(t, l, "203.0.113.7", "alice", 5, t0)
	a, err = l.Begin("203.0.113.7", "alice", t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	a.Succeed()
	failN(t, l, "198.51.100.1", "alice", DefaultLimit-1, t0.Add(2*time.Minute))
	a, err = l.Begin("203.0.113.9", "alice", later) // 早先的 5 项在这里出队
	if err != nil {
		t.Fatal(err)
	}
	if got := l.count("user:alice"); got != DefaultLimit-1 {
		t.Fatalf("成功之前的项出队后用户名应仍记 %d 次，得到 %d", DefaultLimit-1, got)
	}
	a.Fail(later)
	wantErr(t, l, "203.0.113.10", "alice", later, ErrThrottled)
	wantErr(t, l, "203.0.113.10", "alice", t0.Add(2*time.Minute+DefaultWindow), nil)
}

// S8 复核（登录的拒绝服务）：原先计数表超过软上限（1 万个键）后，每记一次失败都在两个登录页共用的锁里把整张
// 表扫一遍；窗口内的项清不掉，空口令、超长用户名这类不算哈希的失败又几乎不占槽位，用一个 /48 里的几千个 /64
// 各失败 10 次，表里就有几万个键，此后每次失败都在锁里花约 10 毫秒，2 万个 /64 时 10 分钟也跑不完（耗时随键数
// 平方增长）。现在清理按队列逐项出队，每次失败摊到的是常数；表到硬上限后新键失败即关闭，表的大小有界。
//
// 2 万个来源（每个 /64 在不同的 /48 里，绕开 /48 的合计）各用不同的用户名失败 10 次，时间每次前进 2 毫秒：
// 前半段把表灌到上限，后半段越过一个窗口，过期的项一边出队、一边腾出位置收新键。全部 20 万次尝试应在 5 秒内
// 跑完（实际约 0.1 秒，-race 下约 1 秒；改回原先的逐次扫表要几分钟，哪怕每次只把表遍历一遍、不做别的，也要
// 十秒以上），表的大小始终不超过 MaxKeys+numKeys*Slots。
func TestManySourcesStayCheap(t *testing.T) {
	const sources = 20000
	l := New(Options{Slots: 4})
	bound := l.maxKeys + numKeys*l.slots
	now := t0
	var admitted, busy, admittedAfterWindow int
	start := time.Now()
	for i := range sources {
		ip := fmt.Sprintf("2001:db8:%x:1::1", i)
		for j := range DefaultLimit {
			a, err := l.Begin(ip, fmt.Sprintf("spray-%d-%d", i, j), now)
			switch {
			case err == nil:
				admitted++
				if now.Sub(t0) >= DefaultWindow {
					admittedAfterWindow++
				}
				a.Fail(now)
			case errors.Is(err, ErrBusy):
				busy++
			default:
				t.Fatalf("来源 %d 第 %d 次：%v", i, j+1, err)
			}
			now = now.Add(2 * time.Millisecond)
		}
		if len(l.failures) > bound {
			t.Fatalf("来源 %d 之后表项 %d，超过上限 %d", i, len(l.failures), bound)
		}
	}
	elapsed := time.Since(start)
	t.Logf("%d 次尝试：放行 %d（越过窗口后 %d）、表满拒绝 %d，用时 %v，表项 %d、队列 %d",
		sources*DefaultLimit, admitted, admittedAfterWindow, busy, elapsed, len(l.failures), len(l.stamps))
	if elapsed > 5*time.Second {
		t.Fatalf("%d 次尝试用了 %v：清理不应随表的大小增长", sources*DefaultLimit, elapsed)
	}
	if busy == 0 || admittedAfterWindow == 0 {
		t.Fatalf("应先灌满表（表满拒绝 %d 次），越过窗口后又腾出位置（放行 %d 次）", busy, admittedAfterWindow)
	}
	// 队列里的项与表里的时刻一一对应（没有成功清掉的用户名时）。
	var held int
	for _, c := range l.failures {
		held += c.n
	}
	if held != len(l.stamps) {
		t.Fatalf("表里合计 %d 次失败、队列 %d 项，应相等", held, len(l.stamps))
	}
	// 再过一个窗口，一次 Begin 清空全部。
	now = now.Add(DefaultWindow)
	a, err := l.Begin("2001:db8:ffff:1::1", "fresh", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.failures) != 0 || l.stamps != nil {
		t.Fatalf("窗口过去后应全部清掉：表项 %d、队列 %d", len(l.failures), len(l.stamps))
	}
	a.Succeed()
}

// S8 复核（键的大小）：超过 253 字节的用户名共用一个键。原先用户名进键之前不限长度，表单上限 16 KB，一个 IPv4
// 来源一个窗口就让计数表存 160 KB 的键；现在至多几百字节。这些名字合计 Limit 次失败后一起限速，正常长度的
// 用户名不受影响；253 字节的仍各算各的。
func TestOverlongUsernamesShareOneKey(t *testing.T) {
	long := strings.Repeat("a", 16<<10)
	l := New(Options{})
	for i := range DefaultLimit {
		failN(t, l, "203.0.113.7", fmt.Sprintf("%d%s", i, long), 1, t0)
	}
	var keyBytes int
	for k := range l.failures {
		keyBytes += len(k)
	}
	if len(l.failures) != 2 || keyBytes > 64 {
		t.Fatalf("一个来源用 16 KB 的用户名失败 %d 次，表里 %d 个键共 %d 字节，期望 2 个键、几十字节",
			DefaultLimit, len(l.failures), keyBytes)
	}
	wantErr(t, l, "198.51.100.1", "z"+long, t0, ErrThrottled) // 别的来源、别的超长名字：同一个键
	wantErr(t, l, "198.51.100.1", "alice", t0, nil)

	max := strings.Repeat("b", maxUsernameLength)
	if got := userKey(max); got != "user:"+max {
		t.Fatalf("253 字节的用户名应保留自己的键，得到 %q", got)
	}
	if got := userKey(strings.ToUpper(max)); got != "user:"+max {
		t.Fatalf("用户名不分大小写，得到 %q", got)
	}
	if userKey(max+"b") != overlongUserKey || strings.HasPrefix(overlongUserKey, "user:") {
		t.Fatalf("254 字节的用户名应落到共用的键，且这个键不与任何用户名的键相同：%q", userKey(max+"b"))
	}
}

// S8 复核（口令喷洒）：一个 /48 里的各个 /64 合计每个窗口至多 blockLimitFactor*Limit 次失败。原先只按 /64
// 计数，隧道服务商免费给的一个 /48 有 65536 个 /64，换着 /64、拿同一个口令对许多用户名逐个试，一个窗口能核对
// 几十万次，用户名的计数挡不住。到了上限，这个 /48 里新的 /64 也被限速；别的 /48 不受影响；IPv4 仍按完整地址。
func TestIPv6BlockLimit(t *testing.T) {
	l := New(Options{})
	blockLimit := blockLimitFactor * DefaultLimit
	for i := range blockLimit {
		failN(t, l, fmt.Sprintf("2001:db8:a:%x::1", i), fmt.Sprintf("spray%d", i), 1, t0)
	}
	if got := l.count("ip48:2001:db8:a::/48"); got != blockLimit {
		t.Fatalf("/48 的键记了 %d 次失败，期望 %d", got, blockLimit)
	}
	wantErr(t, l, "2001:db8:a:ffff::1", "fresh", t0, ErrThrottled)
	wantErr(t, l, "2001:db8:b:1::1", "fresh", t0, nil)
	wantErr(t, l, "2001:db8:a:ffff::1", "fresh", t0.Add(DefaultWindow), nil)

	// IPv4 不按网段合计：同一个 /24 里 blockLimit 个地址各失败一次后，另一个地址照样放行。
	l = New(Options{})
	for i := range blockLimit {
		failN(t, l, fmt.Sprintf("10.0.%d.%d", i/250, i%250+1), fmt.Sprintf("spray%d", i), 1, t0)
	}
	wantErr(t, l, "10.0.0.251", "fresh", t0, nil)

	// 在途的尝试也计入 /48 的合计：差一次到上限时只放行一个在途的。
	l = New(Options{Slots: 4})
	for i := range blockLimit - 1 {
		failN(t, l, fmt.Sprintf("2001:db8:a:%x::1", i), fmt.Sprintf("spray%d", i), 1, t0)
	}
	a, err := l.Begin("2001:db8:a:fff0::1", "x", t0)
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, l, "2001:db8:a:fff1::1", "y", t0, ErrThrottled)
	a.Succeed()
	wantErr(t, l, "2001:db8:a:fff1::1", "y", t0, nil)
}

// 一个 /48 在途的核对至多占一半槽位（至少 1 个），满时 ErrBusy、不计失败；别的 /48 与 IPv4 来源照样能用
// 剩下的槽位。原先一个 /48 能把全部槽位一直占着，让所有口令登录都回 503。
func TestIPv6BlockSlots(t *testing.T) {
	l := New(Options{Slots: 4})
	var held []*Attempt
	for i := range 2 {
		a, err := l.Begin(fmt.Sprintf("2001:db8:a:%x::1", i), fmt.Sprintf("u%d", i), t0)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, a)
	}
	a, err := l.Begin("2001:db8:a:2::1", "u2", t0)
	if !errors.Is(err, ErrBusy) || a != nil {
		t.Fatalf("/48 已占一半槽位时 Begin = %v，期望 ErrBusy", err)
	}
	if _, ok := l.pending["ip48:2001:db8:a::/48"]; !ok || l.pending["ip48:2001:db8:a::/48"] != 2 || len(l.failures) != 0 {
		t.Fatalf("ErrBusy 不应占位或计失败：pending=%v failures=%v", l.pending, counts(l))
	}
	for _, ip := range []string{"2001:db8:b::1", "203.0.113.7"} {
		a, err := l.Begin(ip, "other", t0)
		if err != nil {
			t.Fatalf("别的来源 %s 应能用剩下的槽位：%v", ip, err)
		}
		held = append(held, a)
	}
	for _, a := range held {
		a.Succeed()
	}
	if got := New(Options{Slots: 1}).blockSlots; got != 1 {
		t.Fatalf("单槽位时一个 /48 也应能占 1 个，得到 %d", got)
	}
}

func TestClientIPAndRetryAfter(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/login", nil)
	r.RemoteAddr = "[2001:db8::1]:443"
	if got := ClientIP(r); got != "2001:db8::1" {
		t.Fatalf("ClientIP = %q", got)
	}
	r.Header.Set("X-Forwarded-For", "198.51.100.9")
	r.RemoteAddr = "203.0.113.7:51000"
	if got := ClientIP(r); got != "203.0.113.7" {
		t.Fatalf("ClientIP 不应信任 X-Forwarded-For：%q", got)
	}
	r.RemoteAddr = "@"
	if got := ClientIP(r); got != "@" {
		t.Fatalf("ClientIP = %q", got)
	}
	h := http.Header{}
	SetBusyRetryAfter(h)
	if h.Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q", h.Get("Retry-After"))
	}
}
