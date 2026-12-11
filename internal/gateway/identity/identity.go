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

// Package identity 定义网关里“已认证的请求主体”这一类型。
//
// 硬约束 2（总体设计 4.1；RFC 0001 §5.2 第 1 点）：被模拟的身份只取自已认证的请求上下文。
// 做法是让 Identity 只能由本包的认证过滤器 WithAuthentication 构造（构造函数不导出）；签发集群
// 断言与构造 hub 侧 impersonation 的函数只接受 *Identity，不接受字符串形式的用户名或组。
//
// 通道、凭据类别与平台前缀是网关与 agent 共用的契约，在 internal/assertion；本包只放“已认证的
// 请求主体”这一网关自己的类型。本包不依赖网关的其他包，授权服务器（internal/authserver）与网关
// （internal/gateway）都可以引用它。
package identity

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
)

// Identity 是已认证的请求主体。它只能由 WithAuthentication 构造；零值不代表任何主体。
type Identity struct {
	user         *user.DefaultInfo
	channel      assertion.Channel
	credential   assertion.CredentialKind
	authTime     time.Time
	sessionID    string
	credentialID string
}

// newIdentity 是 Identity 唯一的构造函数，只在认证过滤器里调用（RFC 0001 §5.2 第 1 点）。
func newIdentity(res *Result, ch assertion.Channel, authTime time.Time) *Identity {
	u := res.User
	extra := make(map[string][]string, len(u.GetExtra()))
	for k, v := range u.GetExtra() {
		extra[k] = slices.Clone(v)
	}
	return &Identity{
		user: &user.DefaultInfo{
			Name:   u.GetName(),
			UID:    u.GetUID(),
			Groups: slices.Clone(u.GetGroups()),
			Extra:  extra,
		},
		channel:      ch,
		credential:   res.Credential,
		authTime:     authTime,
		sessionID:    res.SessionID,
		credentialID: res.CredentialID,
	}
}

// Name 返回主体名，如 matr:user:<名>（RFC 0001 §3.1）。
func (i *Identity) Name() string { return i.user.Name }

// UID 返回平台主体的 UID。
func (i *Identity) UID() string { return i.user.UID }

// Groups 返回认证得到的组的副本。按目标裁剪的组在过滤器链第 11 步另算（RFC 0001 §4.2、§10.4）。
func (i *Identity) Groups() []string { return slices.Clone(i.user.Groups) }

// Extra 返回认证得到的附加信息的副本。
func (i *Identity) Extra() map[string][]string {
	out := make(map[string][]string, len(i.user.Extra))
	for k, v := range i.user.Extra {
		out[k] = slices.Clone(v)
	}
	return out
}

// Channel 返回本次请求的通道。
func (i *Identity) Channel() assertion.Channel { return i.channel }

// Credential 返回凭据类别。
func (i *Identity) Credential() assertion.CredentialKind { return i.credential }

// AuthTime 返回认证时间，供重新认证的判定（RFC 0001 §6.10）。
func (i *Identity) AuthTime() time.Time { return i.authTime }

// SessionID 返回凭据所属的浏览器会话的 ID（RFC 0001 §6.2）；不属于会话的凭据（个人访问令牌等）为空。
// 长连接按它登记，登出或强制下线时断开（RFC 0001 §6.9）。
func (i *Identity) SessionID() string { return i.sessionID }

// CredentialID 返回这份凭据的标识：会话凭据是会话 ID，个人访问令牌是令牌的标识。撤销一份凭据时按它
// 找到经它建立的长连接（RFC 0001 §6.9；决定 K-11）。
func (i *Identity) CredentialID() string { return i.credentialID }

type contextKey struct{}

// From 取出请求上下文里的 Identity；没有经过认证过滤器时返回 false。
func From(ctx context.Context) (*Identity, bool) {
	id, ok := ctx.Value(contextKey{}).(*Identity)
	return id, ok && id != nil
}

// Result 是一个验证器的认证结果。
type Result struct {
	// User 是认证得到的主体。
	User user.Info
	// Credential 是凭据类别。
	Credential assertion.CredentialKind
	// AuthTime 是认证时间；为零时取当前时间。
	AuthTime time.Time
	// SessionID 是凭据所属会话的 ID；不属于会话时为空。
	SessionID string
	// CredentialID 是这份凭据的标识（会话 ID、个人访问令牌的标识等），见 Identity.CredentialID。
	CredentialID string
}

// ErrUnavailable 表示认证所依赖的状态暂时不可用：撤销列表或组展开的缓存不新鲜、心跳过期（RFC 0001
// §8.3）。验证器用 fmt.Errorf("%w: …", ErrUnavailable) 返回它，认证过滤器以 503 加 Retry-After 拒绝，
// 不当作凭据无效（客户端不该因此丢掉令牌或重新登录）。
var ErrUnavailable = errors.New("authentication state unavailable")

// Authenticator 是各验证器（会话、JWT、个人访问令牌、mTLS）的共同接口，形状对照
// k8s.io/apiserver 的 authenticator.Request（RFC 0001 §4.3）。
type Authenticator interface {
	// Authenticate 认证一个请求。ok 为 false 表示本验证器不认得这种凭据；err 非空表示认证出错，
	// 其中包着 ErrUnavailable 的是认证状态暂时不可用。
	Authenticate(r *http.Request) (res *Result, ok bool, err error)
}

// AuthenticatorFunc 让普通函数满足 Authenticator。
type AuthenticatorFunc func(r *http.Request) (*Result, bool, error)

// Authenticate 调用 f。
func (f AuthenticatorFunc) Authenticate(r *http.Request) (*Result, bool, error) { return f(r) }

// ChallengeReason 是 401 的原因，供按通道写挑战（RFC 6750 §3；MCP 规格 11.3）。
type ChallengeReason int

const (
	// ChallengeMissing：请求里没有本端点认得的凭据。
	ChallengeMissing ChallengeReason = iota
	// ChallengeInvalid：带了凭据，但它无效、已过期、已撤销，或主体被拒绝（system: 前缀）。
	ChallengeInvalid
)

// Options 是 WithAuthenticationOptions 的可选项。
type Options struct {
	// Challenge 写 401 响应（例如 MCP 的 WWW-Authenticate: Bearer resource_metadata=…）。为空时写
	// Kubernetes Status 形式的 401，与 WithAuthentication 相同。
	Challenge func(w http.ResponseWriter, r *http.Request, reason ChallengeReason)
}

// WithAuthentication 是过滤器链第 7 步（RFC 0001 §4.2）：认证成功时把 Identity 写入请求上下文，
// 否则以 401 拒绝；认证状态暂时不可用（ErrUnavailable）时以 503 拒绝。channel 由挂载这个过滤器的
// 端点决定（RFC 0001 §3.2）。以 system: 开头的用户名与组名一律拒绝（RFC 0001 §3.1）。cookie 鉴权的
// CSRF 与 Origin 校验在外层的 filters.WithCSRF。
//
// TODO(RFC 0001 §4.2 第 7 步)：按端点组合验证器（会话、个人访问令牌、访问令牌；v0.3.0 计划 P2.8 的
// authn.Chain）。
// TODO(RFC 0001 §4.3)：认证失败的审计复用 k8s.io/apiserver 的过滤器，经 internal/gateway/filters 适配。
func WithAuthentication(next http.Handler, auth Authenticator, channel assertion.Channel) http.Handler {
	return WithAuthenticationOptions(next, auth, channel, Options{})
}

// WithAuthenticationOptions 同 WithAuthentication，另可按通道定制 401 的挑战（MCP 规格 11.3，C11）。
func WithAuthenticationOptions(next http.Handler, auth Authenticator, channel assertion.Channel, o Options) http.Handler {
	challenge := o.Challenge
	if challenge == nil {
		challenge = func(w http.ResponseWriter, _ *http.Request, _ ChallengeReason) { unauthorized(w) }
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, ok, err := auth.Authenticate(r)
		switch {
		case errors.Is(err, ErrUnavailable):
			unavailable(w)
			return
		case err != nil:
			challenge(w, r, ChallengeInvalid)
			return
		case !ok || res == nil || res.User == nil:
			challenge(w, r, ChallengeMissing)
			return
		case rejectSystem(res.User):
			challenge(w, r, ChallengeInvalid)
			return
		}
		at := res.AuthTime
		if at.IsZero() {
			at = time.Now()
		}
		id := newIdentity(res, channel, at)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, id)))
	})
}

// rejectSystem 拒绝以 system: 开头的用户名与组名（RFC 0001 §3.1）。
func rejectSystem(u user.Info) bool {
	if strings.HasPrefix(u.GetName(), "system:") {
		return true
	}
	for _, g := range u.GetGroups() {
		if strings.HasPrefix(g, "system:") {
			return true
		}
	}
	return false
}

// unauthorized 写 401，响应体是 Kubernetes Status，kubectl 与控制台都能解析。
func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"Unauthorized","reason":"Unauthorized","code":401}`+"\n")
}

// unavailable 写 503 与 Retry-After（RFC 0001 §8.3：认证所依赖的缓存落后时拒绝，而不是放行或当作
// 凭据无效）。
func unavailable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "5")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"authentication is temporarily unavailable","reason":"ServiceUnavailable","code":503}`+"\n")
}
