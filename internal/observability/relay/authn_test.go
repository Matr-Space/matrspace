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

package relay

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	authenticationv1client "k8s.io/client-go/kubernetes/typed/authentication/v1"
)

const (
	testAudience = DefaultAudience
	testSA       = DefaultMemberAllowedServiceAccount
	testUsername = "system:serviceaccount:" + MemberCollectorNamespace + ":" + CollectorServiceAccountName
)

// fakeReviews 是 TokenReviewInterface 的替身：每次 Create 调 respond（可以阻塞），并记下请求。不用 client-go 的
// fake clientset：它在调用反应器时持锁，阻塞一个调用就阻塞了全部，测不了并发。
type fakeReviews struct {
	authenticationv1client.TokenReviewInterface

	respond func(ctx context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error)

	mu    sync.Mutex
	specs []authenticationv1.TokenReviewSpec
	calls atomic.Int32
}

func (f *fakeReviews) Create(ctx context.Context, tr *authenticationv1.TokenReview, _ metav1.CreateOptions) (*authenticationv1.TokenReview, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.specs = append(f.specs, *tr.Spec.DeepCopy())
	f.mu.Unlock()
	st, err := f.respond(ctx, tr.Spec)
	if err != nil {
		return nil, err
	}
	out := tr.DeepCopy()
	out.Status = st
	return out, nil
}

// allowedStatus 是放行的那个 ServiceAccount、绑定 Pod、带本中继受众的结果。
func allowedStatus() authenticationv1.TokenReviewStatus {
	return authenticationv1.TokenReviewStatus{
		Authenticated: true,
		Audiences:     []string{testAudience},
		User: authenticationv1.UserInfo{
			Username: testUsername,
			UID:      "sa-uid",
			Groups:   []string{"system:serviceaccounts", "system:serviceaccounts:" + MemberCollectorNamespace, "system:authenticated"},
			Extra: map[string]authenticationv1.ExtraValue{
				PodUIDExtraKey:                          {"pod-uid"},
				"authentication.kubernetes.io/pod-name": {"vmagent-0"},
			},
		},
	}
}

// fakeClock 是可以拨动的时钟。
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Step(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// jwt 造一个形如 ServiceAccount 令牌的字符串（签名是假的，替身不验签）。exp 为 0 时不带 exp；id 让令牌各不相同。
func jwt(id string, exp time.Time) string {
	enc := base64.RawURLEncoding.EncodeToString
	payload := fmt.Sprintf(`{"iss":"https://kubernetes.default.svc","sub":%q,"jti":%q}`, testUsername, id)
	if !exp.IsZero() {
		payload = fmt.Sprintf(`{"iss":"https://kubernetes.default.svc","sub":%q,"jti":%q,"exp":%d}`, testUsername, id, exp.Unix())
	}
	return enc([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + enc([]byte(payload)) + "." + enc([]byte("signature-"+id))
}

func newTestAuthenticator(t *testing.T, reviews *fakeReviews, clock *fakeClock, size int) *tokenReviewAuthenticator {
	t.Helper()
	o := DefaultMemberOptions()
	return newTokenReviewAuthenticator(reviews, o, clock.Now, size)
}

func TestTokenReviewJudgement(t *testing.T) {
	mutate := func(f func(*authenticationv1.TokenReviewStatus)) authenticationv1.TokenReviewStatus {
		st := allowedStatus()
		f(&st)
		return st
	}
	cases := []struct {
		name   string
		status authenticationv1.TokenReviewStatus
		reason string // 空表示放行
	}{
		{"放行", allowedStatus(), ""},
		{"受众里另有别的值也放行", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.Audiences = []string{"other", testAudience}
		}), ""},
		{"apiserver 不认", authenticationv1.TokenReviewStatus{Error: "invalid bearer token"}, ReasonUnauthenticated},
		{"不认但带着用户信息也不放行", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.Authenticated = false
		}), ReasonUnauthenticated},
		{"受众为空（只对 apiserver 自己的受众有效）", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.Audiences = nil
		}), ReasonAudience},
		{"受众不含本中继", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.Audiences = []string{"https://kubernetes.default.svc"}
		}), ReasonAudience},
		{"受众只差大小写", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.Audiences = []string{strings.ToUpper(testAudience)}
		}), ReasonAudience},
		{"同名 ServiceAccount 在租户命名空间", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Username = "system:serviceaccount:tenant-a:" + CollectorServiceAccountName
		}), ReasonServiceAccount},
		{"同命名空间的别的 ServiceAccount", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Username = "system:serviceaccount:" + MemberCollectorNamespace + ":default"
		}), ReasonServiceAccount},
		{"名字带后缀", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Username = testUsername + "x"
		}), ReasonServiceAccount},
		{"普通用户", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Username = "kubernetes-admin"
		}), ReasonServiceAccount},
		{"没有绑定 Pod", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Extra = nil
		}), ReasonNotPodBound},
		{"只有 pod-name", mutate(func(st *authenticationv1.TokenReviewStatus) {
			delete(st.User.Extra, PodUIDExtraKey)
		}), ReasonNotPodBound},
		{"pod-uid 为空", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Extra[PodUIDExtraKey] = authenticationv1.ExtraValue{""}
		}), ReasonNotPodBound},
		{"pod-uid 有两个", mutate(func(st *authenticationv1.TokenReviewStatus) {
			st.User.Extra[PodUIDExtraKey] = authenticationv1.ExtraValue{"a", "b"}
		}), ReasonNotPodBound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
				return tc.status, nil
			}}
			a := newTestAuthenticator(t, reviews, newFakeClock(), cacheSize)
			token := jwt(tc.name, time.Time{})
			err := a.Authenticate(t.Context(), token)
			if tc.reason == "" {
				if err != nil {
					t.Fatalf("期望放行，得到 %v", err)
				}
			} else {
				if !errors.Is(err, ErrUnauthenticated) || DenialReason(err) != tc.reason {
					t.Fatalf("期望拒绝（%s），得到 %v（原因 %q）", tc.reason, err, DenialReason(err))
				}
				if errors.Is(err, ErrUnavailable) || errors.Is(err, ErrBusy) {
					t.Fatalf("拒绝不应同时是不可用或繁忙：%v", err)
				}
			}
			if len(reviews.specs) != 1 {
				t.Fatalf("TokenReview 次数 = %d，期望 1", len(reviews.specs))
			}
			// 请求里带令牌与本中继的受众（apiserver 据此只在受众相交时才认）。
			spec := reviews.specs[0]
			if spec.Token != token || !slices.Equal(spec.Audiences, []string{testAudience}) {
				t.Fatalf("TokenReview 的 spec = %+v", spec)
			}
		})
	}
}

func TestTokenReviewCache(t *testing.T) {
	type step struct {
		advance time.Duration
		token   string
		reviews int32 // 这一步之后累计的 TokenReview 次数
	}
	clockStart := newFakeClock().Now()
	shortLived := jwt("short", clockStart.Add(20*time.Second))
	expired := jwt("expired", clockStart.Add(-time.Second))
	cases := []struct {
		name   string
		status func(token string) authenticationv1.TokenReviewStatus
		steps  []step
	}{
		{
			name:   "通过的结果缓存 60 秒",
			status: func(string) authenticationv1.TokenReviewStatus { return allowedStatus() },
			steps: []step{
				{0, jwt("a", time.Time{}), 1},
				{59 * time.Second, jwt("a", time.Time{}), 1},
				{2 * time.Second, jwt("a", time.Time{}), 2},
				{0, jwt("a", time.Time{}), 2},
			},
		},
		{
			name: "拒绝的结果缓存 10 秒",
			status: func(string) authenticationv1.TokenReviewStatus {
				return authenticationv1.TokenReviewStatus{Error: "invalid"}
			},
			steps: []step{
				{0, jwt("d", time.Time{}), 1},
				{9 * time.Second, jwt("d", time.Time{}), 1},
				{2 * time.Second, jwt("d", time.Time{}), 2},
			},
		},
		{
			name:   "通过的结果不超过令牌的 exp",
			status: func(string) authenticationv1.TokenReviewStatus { return allowedStatus() },
			steps: []step{
				{0, shortLived, 1},
				{19 * time.Second, shortLived, 1},
				{2 * time.Second, shortLived, 2},
			},
		},
		{
			name:   "apiserver 的时钟认为没过期、本地认为已过期：放行这一次但不缓存",
			status: func(string) authenticationv1.TokenReviewStatus { return allowedStatus() },
			steps: []step{
				{0, expired, 1},
				{0, expired, 2},
			},
		},
		{
			name:   "不同令牌各自复核",
			status: func(string) authenticationv1.TokenReviewStatus { return allowedStatus() },
			steps: []step{
				{0, jwt("x", time.Time{}), 1},
				{0, jwt("y", time.Time{}), 2},
				{0, jwt("x", time.Time{}), 2},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newFakeClock()
			reviews := &fakeReviews{respond: func(_ context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
				return tc.status(spec.Token), nil
			}}
			a := newTestAuthenticator(t, reviews, clock, cacheSize)
			for i, s := range tc.steps {
				clock.Step(s.advance)
				_ = a.Authenticate(t.Context(), s.token)
				if got := reviews.calls.Load(); got != s.reviews {
					t.Fatalf("第 %d 步之后 TokenReview 次数 = %d，期望 %d", i, got, s.reviews)
				}
			}
		})
	}
}

func TestTokenReviewCacheEviction(t *testing.T) {
	reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, newFakeClock(), 2)
	for _, id := range []string{"a", "b", "c"} {
		if err := a.Authenticate(t.Context(), jwt(id, time.Time{})); err != nil {
			t.Fatal(err)
		}
	}
	// 容量 2：a 被挤出，c 还在。
	_ = a.Authenticate(t.Context(), jwt("c", time.Time{}))
	if got := reviews.calls.Load(); got != 3 {
		t.Fatalf("c 应命中缓存，TokenReview 次数 = %d", got)
	}
	_ = a.Authenticate(t.Context(), jwt("a", time.Time{}))
	if got := reviews.calls.Load(); got != 4 {
		t.Fatalf("a 应已被挤出缓存，TokenReview 次数 = %d", got)
	}
}

func TestTokenReviewErrorsAreNotCached(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		if fail.Load() {
			return authenticationv1.TokenReviewStatus{}, errors.New("connection refused")
		}
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, newFakeClock(), cacheSize)
	token := jwt("t", time.Time{})
	err := a.Authenticate(t.Context(), token)
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("调用失败应是 ErrUnavailable，得到 %v", err)
	}
	fail.Store(false)
	if err := a.Authenticate(t.Context(), token); err != nil {
		t.Fatalf("恢复之后应放行（失败不缓存），得到 %v", err)
	}
	if got := reviews.calls.Load(); got != 2 {
		t.Fatalf("TokenReview 次数 = %d，期望 2", got)
	}
}

func TestMalformedTokensSkipReview(t *testing.T) {
	reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		t.Error("不应发 TokenReview")
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, newFakeClock(), cacheSize)
	good := jwt("g", time.Time{})
	for _, token := range []string{
		"",
		"opaque-token",
		"a.b",
		"a.b.c.d",
		"a..c",
		".b.c",
		"a.b.",
		good + "=",
		good[:10] + "+" + good[11:],
		good[:10] + "/" + good[11:],
		good + " ",
		"é.b.c",
		"a.b.c\x00",
		strings.Repeat("a", MaxTokenBytes-3) + ".b.c", // 比上限多一个字节
	} {
		err := a.Authenticate(t.Context(), token)
		if DenialReason(err) != ReasonMalformed {
			t.Errorf("%q：期望 malformed，得到 %v", token, err)
		}
	}
	// 恰好等于上限的令牌形态合格：上面最后一个用例被拒的原因是超长。
	if atLimit := strings.Repeat("a", MaxTokenBytes-4) + ".b.c"; len(atLimit) != MaxTokenBytes || !wellFormedToken(atLimit) {
		t.Error("恰好等于上限的令牌应形态合格")
	}
	if !wellFormedToken(good) {
		t.Error("jwt() 造的令牌应形态合格")
	}
}

func TestAuthenticatorMisconfigured(t *testing.T) {
	reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		t.Error("配置有误时不应发 TokenReview")
		return allowedStatus(), nil
	}}
	for _, o := range []Options{
		{AllowedSA: "no-slash", Audience: testAudience},
		{AllowedSA: "Bad_NS/x", Audience: testAudience},
		{AllowedSA: testSA},
	} {
		a := newTokenReviewAuthenticator(reviews, o, time.Now, cacheSize)
		err := a.Authenticate(t.Context(), jwt("t", time.Time{}))
		if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%+v：期望 ErrUnavailable，得到 %v", o, err)
		}
	}
}

// TestConcurrentReviewsOfOneToken：同一令牌并发到来，只发一次 TokenReview。
func TestConcurrentReviewsOfOneToken(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		entered <- struct{}{}
		<-release
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, newFakeClock(), cacheSize)
	token := jwt("same", time.Time{})

	const n = 32
	errs := make(chan error, n)
	var started sync.WaitGroup
	started.Add(n)
	for range n {
		go func() {
			started.Done()
			errs <- a.Authenticate(t.Context(), token)
		}()
	}
	started.Wait()
	<-entered
	close(release)
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := reviews.calls.Load(); got != 1 {
		t.Fatalf("TokenReview 次数 = %d，期望 1", got)
	}
}

// TestReviewSlots：同时进行的复核到上限时，新的令牌立刻得到 ErrBusy，不排队；名额空出来后照常复核。
func TestReviewSlots(t *testing.T) {
	entered := make(chan struct{}, maxConcurrentReviews)
	release := make(chan struct{})
	reviews := &fakeReviews{respond: func(_ context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		if spec.Token != jwt("late", time.Time{}) {
			entered <- struct{}{}
			<-release
		}
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, newFakeClock(), cacheSize)

	errs := make(chan error, maxConcurrentReviews)
	for i := range maxConcurrentReviews {
		go func() { errs <- a.Authenticate(t.Context(), jwt(fmt.Sprintf("blocking-%d", i), time.Time{})) }()
	}
	for range maxConcurrentReviews {
		<-entered
	}
	late := jwt("late", time.Time{})
	if err := a.Authenticate(t.Context(), late); !errors.Is(err, ErrBusy) {
		t.Fatalf("名额满时期望 ErrBusy，得到 %v", err)
	}
	close(release)
	for range maxConcurrentReviews {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Authenticate(t.Context(), late); err != nil {
		t.Fatalf("名额空出后应放行（繁忙不缓存），得到 %v", err)
	}
}

// TestCallerCancelDoesNotAbortSharedReview：第一个调用方放弃等待，不取消共享的复核；结果仍写进缓存。
func TestCallerCancelDoesNotAbortSharedReview(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var reviewCtxErr atomic.Value
	reviews := &fakeReviews{respond: func(ctx context.Context, _ authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		entered <- struct{}{}
		<-release
		reviewCtxErr.Store(fmt.Sprint(ctx.Err()))
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, newFakeClock(), cacheSize)
	token := jwt("cancel", time.Time{})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Authenticate(ctx, token) }()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.Canceled) {
		t.Fatalf("放弃等待应得到 ErrUnavailable（context.Canceled），得到 %v", err)
	}
	close(release)
	// 复核在后台完成并写进缓存；之后同一令牌命中缓存。
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, ok := a.results.Get(sha256Key(token)); ok {
			if v.(reviewResult).err != nil {
				t.Fatalf("缓存的结果应是放行：%v", v.(reviewResult).err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("复核结果没有写进缓存")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := reviewCtxErr.Load(); got != "<nil>" {
		t.Fatalf("共享复核的上下文被取消了：%v", got)
	}
	if err := a.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if got := reviews.calls.Load(); got != 1 {
		t.Fatalf("TokenReview 次数 = %d，期望 1", got)
	}
}

func sha256Key(token string) [sha256.Size]byte { return sha256.Sum256([]byte(token)) }

// TestNewTokenReviewAuthenticatorUsesClientset：公开的构造函数经 clientset 的 authentication/v1 发 TokenReview。
func TestNewTokenReviewAuthenticatorUsesClientset(t *testing.T) {
	cs := fake.NewClientset()
	var got *authenticationv1.TokenReview
	cs.PrependReactor("create", "tokenreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		got = action.(k8stesting.CreateAction).GetObject().(*authenticationv1.TokenReview).DeepCopy()
		out := got.DeepCopy()
		out.Status = allowedStatus()
		return true, out, nil
	})
	a := NewTokenReviewAuthenticator(cs, DefaultMemberOptions())
	token := jwt("cs", time.Time{})
	if err := a.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Spec.Token != token || !slices.Equal(got.Spec.Audiences, []string{testAudience}) {
		t.Fatalf("TokenReview = %+v", got)
	}
}

func TestTokenExpiry(t *testing.T) {
	enc := base64.RawURLEncoding.EncodeToString
	tok := func(payload string) string { return enc([]byte(`{}`)) + "." + enc([]byte(payload)) + ".c2ln" }
	cases := []struct {
		token string
		want  int64 // 0 表示读不出
	}{
		{tok(`{"exp":1800000000}`), 1800000000},
		{tok(`{"exp":1800000000.75}`), 1800000000},
		{tok(`{"exp":"1800000000"}`), 1800000000},
		{tok(`{}`), 0},
		{tok(`{"exp":0}`), 0},
		{tok(`{"exp":-5}`), 0},
		{tok(`{"exp":1e400}`), 0},
		{tok(`{"exp":99999999999999}`), 0},
		{tok(`{"exp":null}`), 0},
		{tok(`{"exp":true}`), 0},
		{tok(`not json`), 0},
		{"a.!!!.c", 0},
		{"a.b", 0},
	}
	for _, tc := range cases {
		got, ok := tokenExpiry(tc.token)
		if tc.want == 0 {
			if ok {
				t.Errorf("%q：不应读出 exp，得到 %v", tc.token, got)
			}
			continue
		}
		if !ok || got.Unix() != tc.want {
			t.Errorf("%q：exp = %v %v，期望 %d", tc.token, got, ok, tc.want)
		}
	}
}

// TestDenialReason：DenialReason 只认拒绝，包了一层也认得出。
func TestDenialReason(t *testing.T) {
	if r := DenialReason(fmt.Errorf("wrapped: %w", denied(ReasonAudience))); r != ReasonAudience {
		t.Fatalf("包了一层的拒绝：%q", r)
	}
	for _, err := range []error{nil, ErrUnavailable, ErrBusy, ErrUnauthenticated, errors.New("x")} {
		if r := DenialReason(err); r != "" {
			t.Errorf("%v：%q", err, r)
		}
	}
}
