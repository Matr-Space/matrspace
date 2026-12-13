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

package authorigin

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/authserver"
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

func loginForm(user, pw string) url.Values {
	return url.Values{"username": {user}, "password": {pw}}
}

// burst 让 n 个错误口令的登录同时打到认证源（同一来源、同一用户名），按状态码计数。
func burst(t *testing.T, h *harness, n int) map[int]int {
	t.Helper()
	var (
		mu    sync.Mutex
		codes = map[int]int{}
		wg    sync.WaitGroup
	)
	start := make(chan struct{})
	for range n {
		wg.Go(func() {
			<-start
			rec := h.do(t, http.MethodPost, LoginPath, loginForm(username, "wrong-password-xx"), nil, sameOrigin)
			mu.Lock()
			codes[rec.Code]++
			mu.Unlock()
		})
	}
	close(start)
	wg.Wait()
	return codes
}

// Checkpoint 1 审计 S8 的回归：原先限速先检查、放锁、算约 100 毫秒的 PBKDF2，算完才记失败，64 个同时到达的错误
// 口令全部进了口令核对（审计的复现：核对 64 次、限速 0 次）。现在检查与占位是一步，在途的尝试与已记下的失败
// 一起计数：进入口令核对的至多 10 次，其余 429；全进程的槽位满时 503。
func TestConcurrentSignInsHashAtMostLimit(t *testing.T) {
	const n = 64
	t.Run("槽位足够", func(t *testing.T) {
		// 槽位不少于并发数，排除 503 的干扰，只看计数：恰好 10 个进入核对，54 个 429。
		g := &gatedReader{}
		h := newHarnessWith(t, harnessOptions{limiter: loginlimit.New(loginlimit.Options{Slots: n}), wrapReader: g.wrap})
		codes := burst(t, h, n)
		if got := int(g.passwordReads.Load()); got != loginlimit.DefaultLimit {
			t.Fatalf("进入口令核对 %d 次，期望恰好 %d 次（状态码 %v）", got, loginlimit.DefaultLimit, codes)
		}
		if codes[http.StatusUnauthorized] != loginlimit.DefaultLimit || codes[http.StatusTooManyRequests] != n-loginlimit.DefaultLimit {
			t.Fatalf("状态码 %v，期望 %d 个 401、%d 个 429", codes, loginlimit.DefaultLimit, n-loginlimit.DefaultLimit)
		}
		if rec := h.do(t, http.MethodPost, LoginPath, loginForm(username, password), nil, sameOrigin); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("并发失败满 10 次之后口令对也应 429，得到 %d", rec.Code)
		}
	})
	t.Run("默认槽位", func(t *testing.T) {
		g := &gatedReader{}
		h := newHarnessWith(t, harnessOptions{wrapReader: g.wrap})
		codes := burst(t, h, n)
		hashed := int(g.passwordReads.Load())
		if hashed > loginlimit.DefaultLimit || hashed != codes[http.StatusUnauthorized] {
			t.Fatalf("进入口令核对 %d 次（401 %d 个），至多 %d 次", hashed, codes[http.StatusUnauthorized], loginlimit.DefaultLimit)
		}
		if codes[http.StatusUnauthorized]+codes[http.StatusTooManyRequests]+codes[http.StatusServiceUnavailable] != n {
			t.Fatalf("只应有 401、429、503：%v", codes)
		}
	})
}

// 全进程同时在核对的口令已满时立即 503，带 Retry-After，页面照常给出登录表单；这次拒绝不计为失败。
func TestSignInBusy(t *testing.T) {
	g := &gatedReader{entered: make(chan struct{}, 8), gate: make(chan struct{})}
	h := newHarnessWith(t, harnessOptions{limiter: loginlimit.New(loginlimit.Options{Slots: 1, Limit: 1}), wrapReader: g.wrap})
	first := make(chan int, 1)
	go func() {
		first <- h.do(t, http.MethodPost, LoginPath, loginForm(username, password), nil, sameOrigin).Code
	}()
	<-g.entered // alice 的登录占着唯一的槽位

	const other = "198.51.100.7:40000"
	busy := h.doFrom(t, other, http.MethodPost, LoginPath, loginForm("bob", "wrong-password-x"), nil, sameOrigin)
	body := busy.Body.String()
	if busy.Code != http.StatusServiceUnavailable || busy.Header().Get("Retry-After") != "1" ||
		!strings.Contains(body, "Too many sign-in attempts in progress") || !strings.Contains(body, `name="password"`) {
		t.Fatalf("槽位满时应 503 加 Retry-After: 1 与登录表单：%d %q\n%s", busy.Code, busy.Header().Get("Retry-After"), body)
	}
	if got := g.passwordReads.Load(); got != 1 {
		t.Fatalf("503 的请求不应进入口令核对，读口令 %d 次", got)
	}
	close(g.gate)
	if code := <-first; code != http.StatusSeeOther {
		t.Fatalf("占着槽位的登录应照常成功，得到 %d", code)
	}

	// Limit=1：503 若计了失败，下一次就是 429。实际仍能核对一次（401），再下一次才 429。
	if rec := h.doFrom(t, other, http.MethodPost, LoginPath, loginForm("bob", "wrong-password-x"), nil, sameOrigin); rec.Code != http.StatusUnauthorized {
		t.Fatalf("503 不应计为失败：之后的第一次应 401，得到 %d", rec.Code)
	}
	if rec := h.doFrom(t, other, http.MethodPost, LoginPath, loginForm("bob", "wrong-password-x"), nil, sameOrigin); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("Limit=1 下失败一次后应 429，得到 %d", rec.Code)
	}
}

// 认证源与主入口的 /login 共用同一个 Limiter：同一个用户名、同一个来源在两处合计每 5 分钟至多失败 10 次
// （原先各计各的，合计 20 次）。
func TestSignInSharesLimiterWithMainEntry(t *testing.T) {
	lim := loginlimit.New(loginlimit.Options{})
	h := newHarnessWith(t, harnessOptions{limiter: lim})
	codec, err := authserver.NewSessionCodec("session-main", bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	local := &authserver.Local{Directory: &authserver.Directory{Reader: h.client}, Codec: codec, Log: logr.Discard(), Now: h.clock.Now, Limiter: lim}
	mainLogin := func(remote, user, pw string) int {
		req := httptest.NewRequest(http.MethodPost, "https://hub.example.internal/login", strings.NewReader(loginForm(user, pw).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		local.Handler().ServeHTTP(rec, req)
		return rec.Code
	}

	// 用户名：在主入口失败 10 次，认证源上同一用户名（换个来源、口令对）429。
	for i := range loginlimit.DefaultLimit {
		if code := mainLogin("198.51.100.1:1000", username, "wrong-password-x"); code != http.StatusUnauthorized {
			t.Fatalf("主入口第 %d 次错误口令应 401，得到 %d", i+1, code)
		}
	}
	if rec := h.do(t, http.MethodPost, LoginPath, loginForm(username, password), nil, sameOrigin); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("主入口失败 10 次后认证源应 429，得到 %d", rec.Code)
	}

	// 来源：在认证源上从同一来源换着用户名失败 10 次，主入口上这个来源的登录 429。
	const remote = "203.0.113.9:2000"
	for i := range loginlimit.DefaultLimit {
		if rec := h.doFrom(t, remote, http.MethodPost, LoginPath, loginForm(fmt.Sprintf("nobody%d", i), "wrong-password-x"), nil, sameOrigin); rec.Code != http.StatusUnauthorized {
			t.Fatalf("认证源第 %d 次失败应 401，得到 %d", i+1, rec.Code)
		}
	}
	if code := mainLogin(remote, "carol", "some-password-x"); code != http.StatusTooManyRequests {
		t.Fatalf("认证源上这个来源失败 10 次后主入口应 429，得到 %d", code)
	}
}

// 没有另给 Limiter 时用进程共用的 loginlimit.Default()，与主入口的 authserver.Local 相同，接线处不必传同一个实例。
func TestNewDefaultsToProcessLimiter(t *testing.T) {
	h := newHarness(t)
	srv, err := New(Config{Origin: authOrigin, Directory: h.srv.cfg.Directory, SessionKeys: testRing(), Revocations: h.index, Revoker: h.revoker})
	if err != nil {
		t.Fatal(err)
	}
	if srv.limiter != loginlimit.Default() {
		t.Fatal("没有另给 Limiter 时应用 loginlimit.Default()")
	}
	own := loginlimit.New(loginlimit.Options{})
	if srv, err := New(Config{Origin: authOrigin, Directory: h.srv.cfg.Directory, SessionKeys: testRing(), Revocations: h.index, Revoker: h.revoker, Limiter: own}); err != nil || srv.limiter != own {
		t.Fatalf("另给的 Limiter 应照用：%v", err)
	}
}
