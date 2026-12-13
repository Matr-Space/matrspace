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

package authserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/authserver/loginlimit"
)

// gatedReader 包住 Directory 读的缓存：每次读口令 Secret（每个过了限速、进入口令核对的尝试恰好一次）先计数；
// entered 不为空时发一个信号，gate 不为空时等它关闭再读，模拟一次还没核对完、占着槽位的登录。
type gatedReader struct {
	client.Reader
	passwordReads atomic.Int32
	entered       chan struct{}
	gate          chan struct{}
}

func (g *gatedReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, ok := obj.(*corev1.Secret); ok {
		g.passwordReads.Add(1)
		if g.entered != nil {
			g.entered <- struct{}{}
		}
		if g.gate != nil {
			<-g.gate
		}
	}
	return g.Reader.Get(ctx, key, obj, opts...)
}

func (g *gatedReader) wrap(c client.Reader) client.Reader {
	g.Reader = c
	return g
}

// postLogin 从对端地址 remote 向主入口的 /login 提交一次登录。
func postLogin(l *Local, remote, user, pw string) *httptest.ResponseRecorder {
	form := url.Values{"username": {user}, "password": {pw}, "then": {"/console/"}}
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.internal/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	l.Handler().ServeHTTP(rec, req)
	return rec
}

// loginBurst 让 n 个错误口令的登录同时打到 /login（同一来源、同一用户名），按状态码计数。
func loginBurst(l *Local, n int) map[int]int {
	var (
		mu    sync.Mutex
		codes = map[int]int{}
		wg    sync.WaitGroup
	)
	start := make(chan struct{})
	for range n {
		wg.Go(func() {
			<-start
			code := postLogin(l, "203.0.113.7:4444", "alice", "wrong-password-xx").Code
			mu.Lock()
			codes[code]++
			mu.Unlock()
		})
	}
	close(start)
	wg.Wait()
	return codes
}

// Checkpoint 1 审计 S8 的回归（主入口的 /login，今天就在线上）：原先先检查、放锁、算约 100 毫秒的 PBKDF2，算完
// 才记失败，64 个同时到达的错误口令全部进了口令核对。现在检查与占位是一步，在途的尝试与已记下的失败一起计数：
// 进入口令核对的至多 10 次，其余 429；全进程的槽位满时 503。
func TestLoginConcurrentAttemptsHashAtMostLimit(t *testing.T) {
	const n = 64
	t.Run("槽位足够", func(t *testing.T) {
		g := &gatedReader{}
		l := newTestLocalWith(t, loginlimit.New(loginlimit.Options{Slots: n}), g.wrap)
		codes := loginBurst(l, n)
		if got := int(g.passwordReads.Load()); got != loginlimit.DefaultLimit {
			t.Fatalf("进入口令核对 %d 次，期望恰好 %d 次（状态码 %v）", got, loginlimit.DefaultLimit, codes)
		}
		if codes[http.StatusUnauthorized] != loginlimit.DefaultLimit || codes[http.StatusTooManyRequests] != n-loginlimit.DefaultLimit {
			t.Fatalf("状态码 %v，期望 %d 个 401、%d 个 429", codes, loginlimit.DefaultLimit, n-loginlimit.DefaultLimit)
		}
		if rec := postLogin(l, "198.51.100.1:1000", "alice", "correct-horse-battery"); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("并发失败满 10 次之后口令对也应 429，得到 %d", rec.Code)
		}
	})
	t.Run("默认槽位", func(t *testing.T) {
		g := &gatedReader{}
		l := newTestLocalWith(t, nil, g.wrap)
		codes := loginBurst(l, n)
		hashed := int(g.passwordReads.Load())
		if hashed > loginlimit.DefaultLimit || hashed != codes[http.StatusUnauthorized] {
			t.Fatalf("进入口令核对 %d 次（401 %d 个），至多 %d 次", hashed, codes[http.StatusUnauthorized], loginlimit.DefaultLimit)
		}
		if codes[http.StatusUnauthorized]+codes[http.StatusTooManyRequests]+codes[http.StatusServiceUnavailable] != n {
			t.Fatalf("只应有 401、429、503：%v", codes)
		}
	})
}

// 全进程同时在核对的口令已满时立即 503，带 Retry-After 与安全头，页面照常给出登录表单；这次拒绝不计为失败。
func TestLoginBusy(t *testing.T) {
	g := &gatedReader{entered: make(chan struct{}, 8), gate: make(chan struct{})}
	l := newTestLocalWith(t, loginlimit.New(loginlimit.Options{Slots: 1, Limit: 1}), g.wrap)
	first := make(chan int, 1)
	go func() { first <- postLogin(l, "192.0.2.10:5000", "alice", "correct-horse-battery").Code }()
	<-g.entered // alice 的登录占着唯一的槽位

	const other = "198.51.100.7:40000"
	busy := postLogin(l, other, "bob", "wrong-password-x")
	body := busy.Body.String()
	if busy.Code != http.StatusServiceUnavailable || busy.Header().Get("Retry-After") != "1" ||
		busy.Header().Get("X-Frame-Options") != "DENY" ||
		!strings.Contains(body, "Too many sign-in attempts in progress") || !strings.Contains(body, `name="password"`) {
		t.Fatalf("槽位满时应 503 加 Retry-After: 1 与登录表单：%d %v\n%s", busy.Code, busy.Header(), body)
	}
	if got := g.passwordReads.Load(); got != 1 {
		t.Fatalf("503 的请求不应进入口令核对，读口令 %d 次", got)
	}
	close(g.gate)
	if code := <-first; code != http.StatusSeeOther {
		t.Fatalf("占着槽位的登录应照常成功，得到 %d", code)
	}

	// Limit=1：503 若计了失败，下一次就是 429。实际仍能核对一次（401），再下一次才 429。
	if code := postLogin(l, other, "bob", "wrong-password-x").Code; code != http.StatusUnauthorized {
		t.Fatalf("503 不应计为失败：之后的第一次应 401，得到 %d", code)
	}
	if code := postLogin(l, other, "bob", "wrong-password-x").Code; code != http.StatusTooManyRequests {
		t.Fatalf("Limit=1 下失败一次后应 429，得到 %d", code)
	}
}

// IPv6 来源按 /64 计数：同一个 /64 里换着地址与用户名失败 10 次后，这个 /64 里的任何地址都 429（口令对也一样），
// 别的 /64 不受影响。原先按完整地址计数，IPv6 客户端每个请求换一个地址就绕过了来源的计数。
func TestLoginGroupsIPv6By64(t *testing.T) {
	l := newTestLocal(t)
	for i := range loginlimit.DefaultLimit {
		remote := fmt.Sprintf("[2001:db8:a:b::%x]:443", i+1)
		if code := postLogin(l, remote, fmt.Sprintf("nobody%d", i), "wrong-password-x").Code; code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次失败应 401，得到 %d", i+1, code)
		}
	}
	if code := postLogin(l, "[2001:db8:a:b:ffff:ffff:ffff:1]:443", "alice", "correct-horse-battery").Code; code != http.StatusTooManyRequests {
		t.Fatalf("同一个 /64 里的另一个地址应 429，得到 %d", code)
	}
	if code := postLogin(l, "[2001:db8:a:c::1]:443", "alice", "correct-horse-battery").Code; code != http.StatusSeeOther {
		t.Fatalf("别的 /64 应能登录，得到 %d", code)
	}
}

// 没有另给 Limiter 时用进程共用的 loginlimit.Default()：与认证源的登录页共用同一份计数与同一组槽位，接线处
// （cmd/matr-apiserver）不必传同一个实例。
func TestLocalDefaultsToProcessLimiter(t *testing.T) {
	if (&Local{}).loginLimiter() != loginlimit.Default() {
		t.Fatal("没有另给 Limiter 时应用 loginlimit.Default()")
	}
	own := loginlimit.New(loginlimit.Options{})
	if (&Local{Limiter: own}).loginLimiter() != own {
		t.Fatal("另给的 Limiter 应照用")
	}
}
