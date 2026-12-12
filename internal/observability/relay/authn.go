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
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"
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
	// ErrBusy：这次的 TokenReview 排不上（429）：复核名额已满，或者这一路的复核超出了限速（见
	// tokenReviewAuthenticator.Authenticate）。不缓存。
	ErrBusy = errors.New("metrics relay: too many token reviews")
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
	// allowTTL、denyTTL 是 TokenReview 结果的缓存时间（规格 X2 §4.3）。通过的结果另不超过令牌自身的 exp：
	// 过期的令牌不会因为缓存多活一分钟。拒绝只缓存 10 秒：刚建好的 vmagent Pod 不必久等。
	allowTTL = 60 * time.Second
	denyTTL  = 10 * time.Second
	// 通过与拒绝分开缓存。拒绝按规格是 LRU 1024：伪造的令牌各不相同，缓存拒绝挡不住洪水，只省下同一个坏
	// 令牌反复来时的复核。通过的另放一个小 LRU，拒绝再多也挤不掉它：只放行一个 ServiceAccount，通过的
	// 令牌只有 vmagent 各个 Pod 当前的与刚轮换下来的几个，16 个足够。
	denyCacheSize = 1024
	passCacheSize = 16

	// reviewTimeout 是一次 TokenReview 的上限。
	reviewTimeout = 10 * time.Second

	// 复核的名额与限速（分三路，见 Authenticate）。同时进行的复核最多 maxConcurrentReviews 个，其中
	// reservedReviews 个只给通过过的令牌与同一 ServiceAccount 的新令牌。
	maxConcurrentReviews = 4
	reservedReviews      = 1
	// 没见过的令牌的复核每秒 newTokenReviewRate 次、突发 newTokenReviewBurst 次。正常时远用不到：vmagent
	// 的投射令牌 1 小时有效，kubelet 约 48 分钟换一次；伪造令牌的洪水给 apiserver 加的 TokenReview 以此为限。
	newTokenReviewRate  = 10
	newTokenReviewBurst = 20
	// 同一 ServiceAccount 的新令牌另有一份限速：知道 ServiceAccount UID 的人也只能占满这一份。
	serviceAccountReviewRate  = 1
	serviceAccountReviewBurst = 5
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
	return newTokenReviewAuthenticator(c.AuthenticationV1().TokenReviews(), o, time.Now, denyCacheSize)
}

type tokenReviewAuthenticator struct {
	reviews  authenticationv1client.TokenReviewInterface
	audience string
	username string
	// configErr 不为空时一律 ErrUnavailable。
	configErr error

	now func() time.Time
	// passes 是通过过的令牌：sha256 → passEntry，留到令牌的 exp（读不出 exp 时留到 passEntry.until）。
	// denials 是拒绝：sha256 → error（*deniedError），留 denyTTL。
	passes  *cache.LRUExpireCache
	denials *cache.LRUExpireCache
	// serviceAccountUID 是最近一个通过的令牌所属 ServiceAccount 的 UID（经 apiserver 验过）；还没有令牌
	// 通过时为 nil。
	serviceAccountUID atomic.Pointer[string]
	flights           singleflight.Group

	// open 是三路共用的复核名额，reserved 只给前两路（lanePassed、laneServiceAccount）。
	open, reserved chan struct{}
	// 第三路与第二路各自的限速；第一路不限速。
	newTokens, serviceAccountTokens *rate.Limiter
}

// passEntry 是通过缓存里的一项：until 之前直接放行；之后要重新复核，但在令牌的 exp 之前仍算通过过的令牌，
// 复核走第一路。
type passEntry struct{ until time.Time }

// lane 是一次复核走哪一路（见 Authenticate）。
type lane int

const (
	laneNew            lane = iota // 没见过的令牌
	laneServiceAccount             // 载荷里的 ServiceAccount UID 与通过过的令牌相同
	lanePassed                     // 通过过、还没到 exp 的令牌
)

// clockFunc 让 LRUExpireCache 与认证器用同一个时钟（测试换成假时钟）。
type clockFunc func() time.Time

func (f clockFunc) Now() time.Time { return f() }

// newTokenReviewAuthenticator 是 NewTokenReviewAuthenticator 的内部版本：时钟与拒绝缓存的容量可换（测试用）。
func newTokenReviewAuthenticator(reviews authenticationv1client.TokenReviewInterface, o Options, now func() time.Time, denySize int) *tokenReviewAuthenticator {
	a := &tokenReviewAuthenticator{
		reviews:              reviews,
		audience:             o.Audience,
		now:                  now,
		passes:               cache.NewLRUExpireCacheWithClock(passCacheSize, clockFunc(now)),
		denials:              cache.NewLRUExpireCacheWithClock(denySize, clockFunc(now)),
		open:                 make(chan struct{}, maxConcurrentReviews-reservedReviews),
		reserved:             make(chan struct{}, reservedReviews),
		newTokens:            rate.NewLimiter(newTokenReviewRate, newTokenReviewBurst),
		serviceAccountTokens: rate.NewLimiter(serviceAccountReviewRate, serviceAccountReviewBurst),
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
//
// 结果按令牌的 SHA-256 缓存，未命中时做一次 TokenReview，同一令牌同时到来的请求合并成一次。中继在集群
// 网络里谁都连得上，形态检查挡不住任意的“x.y.z”，伪造的令牌又各不相同、缓存拒绝挡不住，所以未命中的
// 复核分三路，各有名额与限速；排不上时立刻返回 ErrBusy（429），不排队：
//
//  1. 通过过的令牌（还在通过缓存里、没到 exp，只是 60 秒的结果到期了）：不限速，先用保留名额。要拿着
//     真的通过过的令牌才进得了这一路，vmagent 每分钟一次的重新复核走这里。
//  2. 同一 ServiceAccount 的新令牌：载荷里（未验签）的 kubernetes.io.serviceaccount.uid 等于最近一个
//     通过的令牌的 ServiceAccount UID。kubelet 轮换投射令牌、vmagent 换了 Pod 都属此类。每秒 1 次、
//     突发 5 次，先用保留名额。UID 是 apiserver 生成的随机值，租户读不到采集器命名空间里的
//     ServiceAccount，造不出它；知道它的人（读得到那个 ServiceAccount，或在网络上截到了令牌）伪造的令牌
//     也只占满这一路的限速。载荷只用来分路，放不放行仍只看 TokenReview。
//  3. 其余没见过的令牌：每秒 10 次、突发 20 次，只用 maxConcurrentReviews-reservedReviews 个名额。
//
// 于是伪造令牌的洪水给 apiserver 加的 TokenReview 每秒不超过十来次（加上 vmagent 自己的复核），只挤得掉
// 第三路：已经通过过的 vmagent 照常重新复核，轮换出的新令牌也照常复核。没有这层保护的是第三路里的
// vmagent 令牌——中继刚启动（内存里还没有通过过的令牌）或 ServiceAccount 重建之后的第一个令牌：洪水
// 期间它多半排不上，vmagent 留着数据在磁盘缓冲里重试，直到洪水停下。
func (a *tokenReviewAuthenticator) Authenticate(ctx context.Context, token string) error {
	if a.configErr != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, a.configErr)
	}
	if !wellFormedToken(token) {
		return denied(ReasonMalformed)
	}
	key := sha256.Sum256([]byte(token))
	if hit, err := a.cached(key); hit {
		return err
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

// cached 查缓存：还在 until 之前的通过，或还没过期的拒绝。hit 为假时要复核。
func (a *tokenReviewAuthenticator) cached(key [sha256.Size]byte) (hit bool, err error) {
	if v, ok := a.passes.Get(key); ok && a.now().Before(v.(passEntry).until) {
		return true, nil
	}
	if v, ok := a.denials.Get(key); ok {
		return true, v.(error)
	}
	return false, nil
}

// review 做一次 TokenReview 并把明确的结果写进缓存；调用失败与排不上不缓存。
func (a *tokenReviewAuthenticator) review(ctx context.Context, token string, key [sha256.Size]byte) error {
	// 上一次同一令牌的复核可能刚在 Authenticate 查过缓存之后写进去。
	if hit, err := a.cached(key); hit {
		return err
	}
	release, err := a.acquire(a.classify(token, key))
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	tr, err := a.reviews.Create(ctx, &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{Token: token, Audiences: []string{a.audience}},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := a.judge(tr.Status); err != nil {
		// 通过过的令牌这次被拒（Pod 删了、令牌吊销了）：不再算通过过的，10 秒之后再来就走第三路。
		a.passes.Remove(key)
		a.denials.Add(key, err, denyTTL)
		return err
	}
	a.remember(token, key, tr.Status.User.UID)
	return nil
}

// remember 记下通过的令牌：until 是 now+allowTTL 与令牌 exp 中较早的一个，这一项留到 exp。apiserver 已
// 验过签名，载荷里的声明可信。
func (a *tokenReviewAuthenticator) remember(token string, key [sha256.Size]byte, userUID string) {
	now := a.now()
	c, _ := readClaims(token)
	until, keep := now.Add(allowTTL), allowTTL
	if !c.exp.IsZero() {
		if c.exp.Before(until) {
			until = c.exp
		}
		keep = c.exp.Sub(now)
	}
	// 本地的时钟认为已经过期（apiserver 的认为没有）：放行这一次，但不缓存。
	if keep > 0 && until.After(now) {
		a.passes.Add(key, passEntry{until: until}, keep)
	}
	// 只在声明里的 UID 与 apiserver 给的用户 UID（ServiceAccount 令牌即 ServiceAccount 的 UID）相同时
	// 记下：两者对不上就不给第二路，宁可让新令牌走第三路。
	if uid := c.serviceAccountUID; uid != "" && uid == userUID {
		a.serviceAccountUID.Store(&uid)
	}
}

// classify 决定一次复核走哪一路。载荷未验签，只用来分路。
func (a *tokenReviewAuthenticator) classify(token string, key [sha256.Size]byte) lane {
	if _, ok := a.passes.Get(key); ok {
		return lanePassed
	}
	if uid := a.serviceAccountUID.Load(); uid != nil {
		if c, ok := readClaims(token); ok && c.serviceAccountUID == *uid {
			return laneServiceAccount
		}
	}
	return laneNew
}

// acquire 按 l 占一个复核名额、扣一次限速；排不上时返回 ErrBusy。返回的函数归还名额。先占名额再扣
// 限速：限速的额度只花在真正发出去的复核上。
func (a *tokenReviewAuthenticator) acquire(l lane) (release func(), err error) {
	slot := a.takeSlot(l != laneNew)
	if slot == nil {
		return nil, ErrBusy
	}
	var limiter *rate.Limiter
	switch l {
	case laneNew:
		limiter = a.newTokens
	case laneServiceAccount:
		limiter = a.serviceAccountTokens
	}
	if limiter != nil && !limiter.AllowN(a.now(), 1) {
		<-slot
		return nil, ErrBusy
	}
	return func() { <-slot }, nil
}

// takeSlot 不等待地占一个名额，返回占到的那个 channel，没有时返回 nil。priority 为真时先占保留名额，
// 把公共名额留给第三路。
func (a *tokenReviewAuthenticator) takeSlot(priority bool) chan struct{} {
	if priority {
		select {
		case a.reserved <- struct{}{}:
			return a.reserved
		default:
		}
	}
	select {
	case a.open <- struct{}{}:
		return a.open
	default:
		return nil
	}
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

// claims 是令牌载荷里本包用到的声明。
type claims struct {
	// exp 是令牌的过期时间；零值表示没有或值不合理。
	exp time.Time
	// serviceAccountUID 是 kubernetes.io.serviceaccount.uid（绑定的投射令牌才有）。
	serviceAccountUID string
}

// readClaims 读令牌的载荷（JWS 的第二段）。不验签：TokenReview 通过之后读的值可信（exp、记下的 UID）；
// 复核之前读的只用来分路，不据此放行。不是三段、base64 或 JSON 不对时返回 false。
func readClaims(token string) (claims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return claims{}, false
	}
	var raw struct {
		Exp        json.Number `json:"exp"`
		Kubernetes struct {
			ServiceAccount struct {
				UID string `json:"uid"`
			} `json:"serviceaccount"`
		} `json:"kubernetes.io"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return claims{}, false
	}
	c := claims{serviceAccountUID: raw.Kubernetes.ServiceAccount.UID}
	if raw.Exp != "" {
		f, err := raw.Exp.Float64()
		// NumericDate 可以带小数；上限取到公元 10000 年左右，再大的值转成 int64 会溢出。
		if err == nil && !math.IsNaN(f) && f > 0 && f <= 253402300799 {
			c.exp = time.Unix(int64(f), 0)
		}
	}
	return c, true
}

// tokenExpiry 读令牌载荷里的 exp（见 readClaims）。读不出（不是 JWT、没有 exp、值不合理）时返回 false，
// 缓存按 allowTTL。
func tokenExpiry(token string) (time.Time, bool) {
	c, _ := readClaims(token)
	return c.exp, !c.exp.IsZero()
}
