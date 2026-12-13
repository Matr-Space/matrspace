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
		t.Fatalf("ErrBusy 不应计失败或占位：failures=%v pending=%v", l.failures, l.pending)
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
	if l.active != 0 || len(l.failures["user:alice"]) != 1 || !l.failures["user:alice"][0].Equal(t0) {
		t.Fatalf("panic 后应归还槽位并记一次失败：active=%d failures=%v", l.active, l.failures)
	}

	a, err := l.Begin("203.0.113.7", "alice", t0)
	if err != nil {
		t.Fatal(err)
	}
	a.Fail(t0)
	a.Fail(t0)
	a.Succeed()
	a.Close()
	if l.active != 0 || len(l.failures["user:alice"]) != 2 || len(l.pending) != 0 {
		t.Fatalf("重复结束不应再改计数：active=%d failures=%v pending=%v", l.active, l.failures, l.pending)
	}
}

// 计数表超过上限时先清掉窗口外的项。
func TestMaxKeysSweep(t *testing.T) {
	l := New(Options{MaxKeys: 4})
	for i := range 4 {
		failN(t, l, fmt.Sprintf("203.0.113.%d", i), fmt.Sprintf("u%d", i), 1, t0)
	}
	if len(l.failures) != 8 {
		t.Fatalf("表项 %d", len(l.failures))
	}
	later := t0.Add(DefaultWindow)
	failN(t, l, "198.51.100.1", "fresh", 1, later)
	if len(l.failures) != 2 {
		t.Fatalf("窗口外的项应被清掉，剩 %v", l.failures)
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
