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
	user       *user.DefaultInfo
	channel    assertion.Channel
	credential assertion.CredentialKind
	authTime   time.Time
}

// newIdentity 是 Identity 唯一的构造函数，只在认证过滤器里调用（RFC 0001 §5.2 第 1 点）。
func newIdentity(u user.Info, ch assertion.Channel, cred assertion.CredentialKind, authTime time.Time) *Identity {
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
		channel:    ch,
		credential: cred,
		authTime:   authTime,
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
}

// Authenticator 是各验证器（会话、JWT、个人访问令牌、mTLS）的共同接口，形状对照
// k8s.io/apiserver 的 authenticator.Request（RFC 0001 §4.3）。
type Authenticator interface {
	// Authenticate 认证一个请求。ok 为 false 表示本验证器不认得这种凭据；err 非空表示认证出错。
	Authenticate(r *http.Request) (res *Result, ok bool, err error)
}

// AuthenticatorFunc 让普通函数满足 Authenticator。
type AuthenticatorFunc func(r *http.Request) (*Result, bool, error)

// Authenticate 调用 f。
func (f AuthenticatorFunc) Authenticate(r *http.Request) (*Result, bool, error) { return f(r) }

// WithAuthentication 是过滤器链第 7 步（RFC 0001 §4.2）：认证成功时把 Identity 写入请求上下文，
// 否则以 401 拒绝。channel 由挂载这个过滤器的端点决定（RFC 0001 §3.2）。
//
// TODO(RFC 0001 §4.2 第 7 步)：按端点选择验证器；cookie 鉴权的 CSRF 与 Origin 校验；认证所依赖的
// 缓存落后时返回 503（RFC 0001 §8.3）；拒绝以 system: 开头的用户名与组名（RFC 0001 §3.1）。
// 这些按 RFC 0001 定稿文本实现。
// TODO(RFC 0001 §4.3)：认证失败的审计复用 k8s.io/apiserver 的过滤器，经 internal/gateway/filters 适配。
func WithAuthentication(next http.Handler, auth Authenticator, channel assertion.Channel) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, ok, err := auth.Authenticate(r)
		if err != nil || !ok || res == nil || res.User == nil {
			unauthorized(w)
			return
		}
		if rejectSystem(res.User) {
			unauthorized(w)
			return
		}
		at := res.AuthTime
		if at.IsZero() {
			at = time.Now()
		}
		id := newIdentity(res.User, channel, res.Credential, at)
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
