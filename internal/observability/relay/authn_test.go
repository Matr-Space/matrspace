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
	authenticationv1client "k8s.io/client-go/kubernetes/typed/authentication/v1"
	k8stesting "k8s.io/client-go/testing"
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

// saJWT 造一个带 kubernetes.io.serviceaccount.uid 声明的令牌，形如绑定 Pod 的投射令牌（签名同样是假的）。
func saJWT(id, saUID string, exp time.Time) string {
	enc := base64.RawURLEncoding.EncodeToString
	payload := fmt.Sprintf(`{"aud":[%q],"exp":%d,"jti":%q,"kubernetes.io":{"namespace":%q,"pod":{"name":"vmagent-0","uid":"pod-uid"},`+
		`"serviceaccount":{"name":%q,"uid":%q}},"sub":%q}`,
		testAudience, exp.Unix(), id, MemberCollectorNamespace, CollectorServiceAccountName, saUID, testUsername)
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
			a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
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
			a := newTestAuthenticator(t, reviews, clock, denyCacheSize)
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

// TestTokenReviewCacheEviction：通过与拒绝各有各的 LRU。
func TestTokenReviewCacheEviction(t *testing.T) {
	t.Run("通过的 LRU", func(t *testing.T) {
		reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
			return allowedStatus(), nil
		}}
		a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
		for i := range passCacheSize + 1 {
			if err := a.Authenticate(t.Context(), jwt(fmt.Sprint(i), time.Time{})); err != nil {
				t.Fatal(err)
			}
		}
		// 容量 passCacheSize：第 0 个被挤出，最后一个还在。
		_ = a.Authenticate(t.Context(), jwt(fmt.Sprint(passCacheSize), time.Time{}))
		if got := reviews.calls.Load(); got != passCacheSize+1 {
			t.Fatalf("最后一个应命中缓存，TokenReview 次数 = %d", got)
		}
		_ = a.Authenticate(t.Context(), jwt("0", time.Time{}))
		if got := reviews.calls.Load(); got != passCacheSize+2 {
			t.Fatalf("第 0 个应已被挤出缓存，TokenReview 次数 = %d", got)
		}
	})
	t.Run("拒绝的 LRU", func(t *testing.T) {
		reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
			return authenticationv1.TokenReviewStatus{Error: "invalid"}, nil
		}}
		a := newTestAuthenticator(t, reviews, newFakeClock(), 2)
		for _, id := range []string{"a", "b", "c"} {
			_ = a.Authenticate(t.Context(), jwt(id, time.Time{}))
		}
		_ = a.Authenticate(t.Context(), jwt("c", time.Time{}))
		if got := reviews.calls.Load(); got != 3 {
			t.Fatalf("c 应命中缓存，TokenReview 次数 = %d", got)
		}
		_ = a.Authenticate(t.Context(), jwt("a", time.Time{}))
		if got := reviews.calls.Load(); got != 4 {
			t.Fatalf("a 应已被挤出缓存，TokenReview 次数 = %d", got)
		}
	})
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
	a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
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
	a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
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
		a := newTokenReviewAuthenticator(reviews, o, time.Now, denyCacheSize)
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
	a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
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

// TestReviewSlots：没见过的令牌只用公共名额，满了立刻得到 ErrBusy，不排队；通过过的令牌重新复核时用保留
// 名额；保留名额也占着时同样 ErrBusy。名额空出来后照常复核。
func TestReviewSlots(t *testing.T) {
	const open = maxConcurrentReviews - reservedReviews
	clock := newFakeClock()
	passed := jwt("passed", clock.Now().Add(time.Hour))
	passed2 := jwt("passed-2", clock.Now().Add(time.Hour))
	blocking := map[string]bool{passed: false, passed2: false}
	for i := range open {
		blocking[jwt(fmt.Sprintf("blocking-%d", i), time.Time{})] = true
	}
	var block atomic.Bool
	entered := make(chan struct{}, maxConcurrentReviews)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock) // 中途失败时放走卡住的复核
	reviews := &fakeReviews{respond: func(_ context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		if blocking[spec.Token] || (spec.Token == passed && block.Load()) {
			entered <- struct{}{}
			<-release
		}
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, clock, denyCacheSize)
	for _, tok := range []string{passed, passed2} {
		if err := a.Authenticate(t.Context(), tok); err != nil {
			t.Fatal(err)
		}
	}
	clock.Step(allowTTL + time.Second) // 两个通过的结果都到期，要重新复核

	errs := make(chan error, maxConcurrentReviews)
	for tok, b := range blocking {
		if b {
			go func() { errs <- a.Authenticate(t.Context(), tok) }()
		}
	}
	for range open {
		<-entered
	}
	late := jwt("late", time.Time{})
	if err := a.Authenticate(t.Context(), late); !errors.Is(err, ErrBusy) {
		t.Fatalf("公共名额满时没见过的令牌期望 ErrBusy，得到 %v", err)
	}
	// 通过过的令牌占保留名额，复核卡在 apiserver 那里。
	block.Store(true)
	go func() { errs <- a.Authenticate(t.Context(), passed) }()
	select {
	case <-entered:
	case err := <-errs:
		t.Fatalf("公共名额满时通过过的令牌应占到保留名额，得到 %v", err)
	}
	if err := a.Authenticate(t.Context(), passed2); !errors.Is(err, ErrBusy) {
		t.Fatalf("保留名额也占着时期望 ErrBusy，得到 %v", err)
	}
	unblock()
	for range open + 1 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	for _, tok := range []string{late, passed2} {
		if err := a.Authenticate(t.Context(), tok); err != nil {
			t.Fatalf("名额空出后应放行（繁忙不缓存），得到 %v", err)
		}
	}
}

// TestFloodDoesNotStarvePassedToken：伪造令牌把拒绝缓存挤满、把公共名额与限速占光，通过过的 vmagent
// 令牌仍在通过缓存里；60 秒的结果到期后它照常重新复核、放行，而不是 ErrBusy。
func TestFloodDoesNotStarvePassedToken(t *testing.T) {
	clock := newFakeClock()
	vmagent := jwt("vmagent", clock.Now().Add(time.Hour))
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock) // 中途失败时放走卡住的复核
	entered := make(chan struct{}, maxConcurrentReviews)
	blocking := map[string]bool{}
	for i := range maxConcurrentReviews - reservedReviews {
		blocking[jwt(fmt.Sprintf("blocking-%d", i), time.Time{})] = true
	}
	reviews := &fakeReviews{respond: func(_ context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		switch {
		case spec.Token == vmagent:
			return allowedStatus(), nil
		case blocking[spec.Token]:
			entered <- struct{}{}
			<-release
		}
		return authenticationv1.TokenReviewStatus{Error: "invalid bearer token"}, nil
	}}
	// 限速之下拒绝缓存里同时活着的最多约 denyTTL·速率 = 100 项，填不满 1024；用容量 8 的拒绝缓存让 LRU
	// 一直在淘汰。
	const denySize = 8
	a := newTestAuthenticator(t, reviews, clock, denySize)
	if err := a.Authenticate(t.Context(), vmagent); err != nil {
		t.Fatal(err)
	}

	// 1. 远多于拒绝缓存容量的、各不相同的伪造令牌；每个之间隔 100 毫秒（限速恰好补回一个），一共 112 秒
	//    多，vmagent 通过的结果早已到期。
	for i := range denyCacheSize + 100 {
		clock.Step(100 * time.Millisecond)
		if err := a.Authenticate(t.Context(), jwt(fmt.Sprintf("forged-%d", i), time.Time{})); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("第 %d 个伪造令牌：%v", i, err)
		}
	}
	if n := len(a.denials.Keys()); n != denySize {
		t.Fatalf("拒绝缓存应已满：%d", n)
	}
	if _, ok := a.passes.Get(sha256Key(vmagent)); !ok {
		t.Fatal("vmagent 的令牌被挤出了通过缓存")
	}
	// 2. 同一时刻用光限速的额度。
	drained := false
	for i := range newTokenReviewBurst + 1 {
		if errors.Is(a.Authenticate(t.Context(), jwt(fmt.Sprintf("drain-%d", i), time.Time{})), ErrBusy) {
			drained = true
			break
		}
	}
	if !drained {
		t.Fatal("限速的额度应已用光")
	}
	// 3. 等额度恰好补回公共名额那么多个，占满公共名额（复核卡在 apiserver 那里）；额度随之又用光。
	clock.Step(time.Duration(len(blocking)) * time.Second / newTokenReviewRate)
	errs := make(chan error, len(blocking))
	for tok := range blocking {
		go func() { errs <- a.Authenticate(t.Context(), tok) }()
	}
	for range blocking {
		select {
		case <-entered:
		case err := <-errs:
			t.Fatalf("占公共名额的复核没有发出：%v", err)
		}
	}
	// 4. 同一时刻再来一批伪造令牌：名额满、额度也没了，一律 ErrBusy。
	for i := range 2 * newTokenReviewBurst {
		if err := a.Authenticate(t.Context(), jwt(fmt.Sprintf("late-%d", i), time.Time{})); !errors.Is(err, ErrBusy) {
			t.Fatalf("第 %d 个：期望 ErrBusy，得到 %v", i, err)
		}
	}
	before := reviews.calls.Load()
	if err := a.Authenticate(t.Context(), vmagent); err != nil {
		t.Fatalf("vmagent 的重新复核：%v", err)
	}
	if got := reviews.calls.Load(); got != before+1 {
		t.Fatalf("vmagent 应重新复核一次：%d → %d", before, got)
	}
	unblock()
	for range blocking {
		if err := <-errs; !errors.Is(err, ErrUnauthenticated) {
			t.Fatal(err)
		}
	}
}

// TestNewTokenReviewRate：没见过的令牌的复核按 newTokenReviewRate 限速：一个时间窗里 N 个各不相同的伪造
// 令牌，发出去的 TokenReview 不超过 burst + rate·t，其余 ErrBusy；通过过的令牌重新复核不受这个限速。
func TestNewTokenReviewRate(t *testing.T) {
	clock := newFakeClock()
	vmagent := jwt("vmagent", clock.Now().Add(time.Hour))
	reviews := &fakeReviews{respond: func(_ context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		if spec.Token == vmagent {
			return allowedStatus(), nil
		}
		return authenticationv1.TokenReviewStatus{Error: "invalid bearer token"}, nil
	}}
	a := newTestAuthenticator(t, reviews, clock, denyCacheSize)
	if err := a.Authenticate(t.Context(), vmagent); err != nil {
		t.Fatal(err)
	}
	clock.Step(allowTTL + time.Second)
	base := reviews.calls.Load()

	const (
		n      = 3000
		window = 3 * time.Second
	)
	var busy int
	for i := range n {
		clock.Step(window / n)
		err := a.Authenticate(t.Context(), jwt(fmt.Sprintf("forged-%d", i), time.Time{}))
		switch {
		case errors.Is(err, ErrBusy):
			busy++
		case !errors.Is(err, ErrUnauthenticated):
			t.Fatalf("第 %d 个：%v", i, err)
		}
	}
	limit := newTokenReviewBurst + int32(newTokenReviewRate*window.Seconds())
	got := reviews.calls.Load() - base
	if got > limit || got < limit-1 {
		t.Fatalf("%d 个伪造令牌在 %v 里发出 %d 次 TokenReview，期望约 %d（突发 + 速率·时间）", n, window, got, limit)
	}
	if busy != n-int(got) {
		t.Fatalf("ErrBusy %d 次，期望 %d", busy, n-int(got))
	}
	// 限速的额度此刻已用光；通过过的令牌照常重新复核。
	if err := a.Authenticate(t.Context(), vmagent); err != nil {
		t.Fatalf("vmagent 的重新复核：%v", err)
	}
}

// TestServiceAccountLane：同一 ServiceAccount 轮换出的新令牌（载荷里的 ServiceAccount UID 与通过过的令牌
// 相同）不受没见过的令牌的限速；照抄这个 UID 的伪造令牌另受一份限速。
func TestServiceAccountLane(t *testing.T) {
	clock := newFakeClock()
	exp := clock.Now().Add(time.Hour)
	first := saJWT("vmagent-1", "sa-uid", exp)
	rotated := saJWT("vmagent-2", "sa-uid", exp)
	reviews := &fakeReviews{respond: func(_ context.Context, spec authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		if spec.Token == first || spec.Token == rotated {
			return allowedStatus(), nil // allowedStatus 的用户 UID 是 sa-uid
		}
		return authenticationv1.TokenReviewStatus{Error: "invalid bearer token"}, nil
	}}
	a := newTestAuthenticator(t, reviews, clock, denyCacheSize)
	if l := a.classify(rotated, sha256Key(rotated)); l != laneNew {
		t.Fatalf("还没有令牌通过时应走第三路：%v", l)
	}
	if err := a.Authenticate(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	// 用光没见过的令牌的额度。
	drained := false
	for i := range newTokenReviewBurst + 1 {
		if errors.Is(a.Authenticate(t.Context(), jwt(fmt.Sprintf("forged-%d", i), time.Time{})), ErrBusy) {
			drained = true
			break
		}
	}
	if !drained {
		t.Fatal("没见过的令牌的额度应已用光")
	}
	if l := a.classify(rotated, sha256Key(rotated)); l != laneServiceAccount {
		t.Fatalf("轮换出的新令牌应走第二路：%v", l)
	}
	if err := a.Authenticate(t.Context(), rotated); err != nil {
		t.Fatalf("轮换出的新令牌：%v", err)
	}
	// 照抄 UID 的伪造令牌：第二路的额度（突发 serviceAccountReviewBurst，上面用掉一个）用光后 ErrBusy。
	before := reviews.calls.Load()
	var busy int
	for i := range 2 * serviceAccountReviewBurst {
		err := a.Authenticate(t.Context(), saJWT(fmt.Sprintf("forged-sa-%d", i), "sa-uid", exp))
		if errors.Is(err, ErrBusy) {
			busy++
		} else if !errors.Is(err, ErrUnauthenticated) {
			t.Fatal(err)
		}
	}
	if got := reviews.calls.Load() - before; got != serviceAccountReviewBurst-1 || busy != serviceAccountReviewBurst+1 {
		t.Fatalf("照抄 UID 的伪造令牌：复核 %d 次、ErrBusy %d 次", got, busy)
	}
	// UID 不对的令牌走第三路，额度已用光。
	other := saJWT("other", "other-uid", exp)
	if l := a.classify(other, sha256Key(other)); l != laneNew {
		t.Fatalf("别的 UID 应走第三路：%v", l)
	}
	if err := a.Authenticate(t.Context(), other); !errors.Is(err, ErrBusy) {
		t.Fatalf("别的 UID：期望 ErrBusy，得到 %v", err)
	}

	t.Run("声明里的 UID 与 apiserver 给的用户 UID 对不上时不记", func(t *testing.T) {
		reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
			st := allowedStatus()
			st.User.UID = "different"
			return st, nil
		}}
		a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
		if err := a.Authenticate(t.Context(), first); err != nil {
			t.Fatal(err)
		}
		if uid := a.serviceAccountUID.Load(); uid != nil {
			t.Fatalf("不应记下 UID：%q", *uid)
		}
	})
}

// TestRejectedPassedTokenLosesPriority：通过过的令牌重新复核被拒（Pod 删了），不再算通过过的：拒绝缓存
// 10 秒，之后走第三路。
func TestRejectedPassedTokenLosesPriority(t *testing.T) {
	clock := newFakeClock()
	var revoked atomic.Bool
	reviews := &fakeReviews{respond: func(context.Context, authenticationv1.TokenReviewSpec) (authenticationv1.TokenReviewStatus, error) {
		if revoked.Load() {
			return authenticationv1.TokenReviewStatus{Error: "pod not found"}, nil
		}
		return allowedStatus(), nil
	}}
	a := newTestAuthenticator(t, reviews, clock, denyCacheSize)
	token := jwt("vmagent", clock.Now().Add(time.Hour))
	if err := a.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	clock.Step(allowTTL + time.Second)
	if l := a.classify(token, sha256Key(token)); l != lanePassed {
		t.Fatalf("到期的通过应走第一路：%v", l)
	}
	revoked.Store(true)
	if err := a.Authenticate(t.Context(), token); DenialReason(err) != ReasonUnauthenticated {
		t.Fatalf("期望拒绝，得到 %v", err)
	}
	if _, ok := a.passes.Get(sha256Key(token)); ok {
		t.Fatal("被拒的令牌仍在通过缓存里")
	}
	_ = a.Authenticate(t.Context(), token)
	if got := reviews.calls.Load(); got != 2 {
		t.Fatalf("拒绝应缓存：TokenReview 次数 = %d", got)
	}
	clock.Step(denyTTL + time.Second)
	if l := a.classify(token, sha256Key(token)); l != laneNew {
		t.Fatalf("拒绝过期后应走第三路：%v", l)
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
	a := newTestAuthenticator(t, reviews, newFakeClock(), denyCacheSize)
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
		if hit, err := a.cached(sha256Key(token)); hit {
			if err != nil {
				t.Fatalf("缓存的结果应是放行：%v", err)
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
