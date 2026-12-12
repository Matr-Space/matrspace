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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/cache"
	"k8s.io/client-go/kubernetes"
	authenticationv1client "k8s.io/client-go/kubernetes/typed/authentication/v1"
)

// 认证的结果。Authenticator 返回 nil 或包着下面某一个的错误；Server 按它们决定状态码。
var (
	// ErrUnauthenticated：令牌不对（401）。errors.Is 认得出；具体原因见 DenialReason。
	ErrUnauthenticated = errors.New("metrics relay: unauthenticated")
	// ErrUnavailable：这次没法判断（TokenReview 调用失败、超时、配置有误），回 503 让 vmagent 稍后重试。
	// 不缓存。
	ErrUnavailable = errors.New("metrics relay: token review unavailable")
	// ErrBusy：同时进行的 TokenReview 已到上限（429）。不缓存。
	ErrBusy = errors.New("metrics relay: too many token reviews in flight")
)

// 拒绝原因。只作日志字段与指标标签，取值固定（低基数）；不写给客户端。
const (
	ReasonMalformed       = "malformed"       // 不像 ServiceAccount 令牌（不是三段 base64url，或超长），不发 TokenReview
	ReasonUnauthenticated = "unauthenticated" // apiserver 不认这个令牌（签名、过期、绑定的对象不在、受众不含本中继）
	ReasonAudience        = "audience"        // apiserver 认了，但 status.audiences 里没有本中继的受众
	ReasonServiceAccount  = "serviceaccount"  // 不是放行的那个 ServiceAccount
	ReasonNotPodBound     = "not-pod-bound"   // 没有绑定 Pod（Secret 令牌、绑定 Secret 的令牌、不绑定对象的令牌）
)

// PodUIDExtraKey 是 apiserver 给绑定 Pod 的 ServiceAccount 令牌加在 user.extra 里的键。
const PodUIDExtraKey = "authentication.kubernetes.io/pod-uid"

// MaxTokenBytes 是令牌的长度上限。ServiceAccount 令牌是 JWS 紧凑序列化，带 Pod 与节点的声明也在
// 2 KiB 以内；超出的不发 TokenReview，免得把任意大的字符串交给 apiserver。
const MaxTokenBytes = 8 << 10

const (
	// allowTTL、denyTTL、cacheSize 是 TokenReview 结果的缓存（规格 X2 §4.3）。通过的结果另不超过令牌
	// 自身的 exp：过期的令牌不会因为缓存多活一分钟。拒绝只缓存 10 秒：刚建好的 vmagent Pod 不必久等。
	allowTTL  = 60 * time.Second
	denyTTL   = 10 * time.Second
	cacheSize = 1024

	// reviewTimeout 是一次 TokenReview 的上限。
	reviewTimeout = 10 * time.Second
	// maxConcurrentReviews 是同时进行的 TokenReview 上限。缓存未命中的令牌才要复核，所以伪造令牌的洪水
	// 只占这几个名额，打不到 apiserver 上，也不影响缓存里已经通过的 vmagent。
	maxConcurrentReviews = 4
)

// Authenticator 认证中继的调用方。bearer 是 Authorization 头里 Bearer 之后的令牌。返回 nil 表示放行；
// 否则返回包着 ErrUnauthenticated、ErrUnavailable 或 ErrBusy 的错误，别的错误按 ErrUnavailable 处理
// （失败即关闭）。
type Authenticator interface {
	Authenticate(ctx context.Context, bearer string) error
}

// deniedError 是一次拒绝：errors.Is(err, ErrUnauthenticated) 为真，reason 是上面的拒绝原因之一。
type deniedError struct{ reason string }

func (e *deniedError) Error() string { return "metrics relay: token rejected (" + e.reason + ")" }

func (e *deniedError) Is(target error) bool { return target == ErrUnauthenticated }

func denied(reason string) error { return &deniedError{reason: reason} }

// DenialReason 返回 err 里的拒绝原因；err 不是拒绝时返回空串。
func DenialReason(err error) string {
	if d, ok := errors.AsType[*deniedError](err); ok {
		return d.reason
	}
	return ""
}

// NewTokenReviewAuthenticator 返回经 c 所在集群的 apiserver 做 TokenReview 的认证器：成员集群上是 agent
// 的本地客户端，hub 上是网关的客户端；两边的 ClusterRole 都已有 tokenreviews create（决定 H-5，由 OB-2
// 扩充）。要求：
//
//   - status.authenticated 为真；
//   - o.Audience 在 status.audiences 里。请求里带了受众，apiserver 只在令牌的受众与之相交时才认，
//     status.audiences 是交集；仍逐项核对，因为 apiserver 文档要求设了 spec.audiences 的调用方核对返回
//     的受众，以确认对方真的按受众检查了（空的 status.audiences 表示“对 apiserver 自己的受众有效”）；
//   - 用户名是 system:serviceaccount:<命名空间>:<名字>，即 o.AllowedSA；
//   - user.extra 里有且只有一个非空的 authentication.kubernetes.io/pod-uid（令牌绑定了 Pod）。
//
// o 应先经 Options.Validate；AllowedSA 解析不了时认证器对每个令牌都返回 ErrUnavailable（失败即关闭，
// Server.Start 也会因同一个错误拒绝启动）。
func NewTokenReviewAuthenticator(c kubernetes.Interface, o Options) Authenticator {
	return newTokenReviewAuthenticator(c.AuthenticationV1().TokenReviews(), o, time.Now, cacheSize)
}

type tokenReviewAuthenticator struct {
	reviews  authenticationv1client.TokenReviewInterface
	audience string
	username string
	// configErr 不为空时一律 ErrUnavailable。
	configErr error

	now     func() time.Time
	results *cache.LRUExpireCache // [sha256.Size]byte → reviewResult
	flights singleflight.Group
	slots   chan struct{}
}

// reviewResult 是缓存里的一项；err 为 nil 表示通过，否则是 *deniedError。
type reviewResult struct{ err error }

// clockFunc 让 LRUExpireCache 与认证器用同一个时钟（测试换成假时钟）。
type clockFunc func() time.Time

func (f clockFunc) Now() time.Time { return f() }

func newTokenReviewAuthenticator(reviews authenticationv1client.TokenReviewInterface, o Options, now func() time.Time, size int) *tokenReviewAuthenticator {
	a := &tokenReviewAuthenticator{
		reviews:  reviews,
		audience: o.Audience,
		now:      now,
		results:  cache.NewLRUExpireCacheWithClock(size, clockFunc(now)),
		slots:    make(chan struct{}, maxConcurrentReviews),
	}
	ns, name, err := ParseServiceAccount(o.AllowedSA)
	switch {
	case err != nil:
		a.configErr = fmt.Errorf("allowed service account: %w", err)
	case o.Audience == "":
		a.configErr = errors.New("audience is empty")
	default:
		a.username = serviceAccountUsername(ns, name)
	}
	return a
}

// Authenticate 实现 Authenticator。
func (a *tokenReviewAuthenticator) Authenticate(ctx context.Context, token string) error {
	if a.configErr != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, a.configErr)
	}
	if !wellFormedToken(token) {
		return denied(ReasonMalformed)
	}
	key := sha256.Sum256([]byte(token))
	if v, ok := a.results.Get(key); ok {
		return v.(reviewResult).err
	}
	// 同一令牌同时到来的请求合并成一次复核。复核用的上下文去掉了第一个调用方的取消：它断开不该连累
	// 等着同一结果的其他调用方；每个调用方各自按自己的 ctx 放弃等待。
	ch := a.flights.DoChan(string(key[:]), func() (any, error) {
		return nil, a.review(context.WithoutCancel(ctx), token, key)
	})
	select {
	case r := <-ch:
		return r.Err
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrUnavailable, ctx.Err())
	}
}

// review 做一次 TokenReview 并把明确的结果写进缓存；调用失败与名额已满不缓存。
func (a *tokenReviewAuthenticator) review(ctx context.Context, token string, key [sha256.Size]byte) error {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		return ErrBusy
	}
	// 排队期间别的调用方可能已经把结果写进了缓存。
	if v, ok := a.results.Get(key); ok {
		return v.(reviewResult).err
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	tr, err := a.reviews.Create(ctx, &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{Token: token, Audiences: []string{a.audience}},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := a.judge(tr.Status); err != nil {
		a.results.Add(key, reviewResult{err: err}, denyTTL)
		return err
	}
	ttl := allowTTL
	if exp, ok := tokenExpiry(token); ok {
		ttl = min(ttl, exp.Sub(a.now()))
	}
	if ttl > 0 {
		a.results.Add(key, reviewResult{}, ttl)
	}
	return nil
}

// judge 按 NewTokenReviewAuthenticator 的四条要求判断 TokenReview 的结果。
func (a *tokenReviewAuthenticator) judge(st authenticationv1.TokenReviewStatus) error {
	if !st.Authenticated {
		return denied(ReasonUnauthenticated)
	}
	if !slices.Contains(st.Audiences, a.audience) {
		return denied(ReasonAudience)
	}
	if st.User.Username != a.username {
		return denied(ReasonServiceAccount)
	}
	if uid := st.User.Extra[PodUIDExtraKey]; len(uid) != 1 || uid[0] == "" {
		return denied(ReasonNotPodBound)
	}
	return nil
}

// wellFormedToken 报告 token 是否形如 JWS 紧凑序列化：三段非空的 base64url（不带填充），总长不超过
// MaxTokenBytes。ServiceAccount 令牌（绑定的与旧式的）都是这种形态；别的字符串不必劳动 apiserver。
func wellFormedToken(token string) bool {
	if token == "" || len(token) > MaxTokenBytes {
		return false
	}
	segments := 0
	for seg := range strings.SplitSeq(token, ".") {
		segments++
		if seg == "" || segments > 3 {
			return false
		}
		for i := range len(seg) {
			if !isBase64URL(seg[i]) {
				return false
			}
		}
	}
	return segments == 3
}

func isBase64URL(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_'
}

// tokenExpiry 读令牌载荷里的 exp。只在 TokenReview 通过之后调用：签名已由 apiserver 验过，载荷里的 exp
// 因而可信。读不出（不是 JWT、没有 exp、值不合理）时返回 false，缓存按 allowTTL。
func tokenExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp == "" {
		return time.Time{}, false
	}
	f, err := claims.Exp.Float64()
	// NumericDate 可以带小数；上限取到公元 10000 年左右，再大的值转成 int64 会溢出。
	if err != nil || math.IsNaN(f) || f <= 0 || f > 253402300799 {
		return time.Time{}, false
	}
	return time.Unix(int64(f), 0), true
}
