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

// 本包在脚手架阶段只有接口：授权服务器的库已按验证 4 选定 authelia.com/provider/oauth2
// （RFC 0001 §16 验证 4，决定 C-1），随实现引入；在那之前不引入任何 OIDC / OAuth 或 JOSE 库，接口里
// 只出现标准库与平台自己的类型。

import (
	"context"
	"crypto"
	"errors"
	"fmt"
	"net/http"
	"time"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/authz/expand"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// Endpoints 是授权服务器对外提供的路径（RFC 0001 §4.1“授权服务器的端点”），都由网关挂载，但不都
// 交给 Server.Handler：/oauth/{authorize,token,revoke,jwks} 与两份发现文档挂在 gateway.Handlers.OAuth，
// /oauth/reauth 挂在 Handlers.Reauth，/.well-known/oauth-protected-resource/mcp 挂在
// Handlers.ProtectedResource（gateway.Routes；v0.3.0 计划 K55），由各自的 wire_*.go 接上；其余
// （/login、/logout、/oauth/userinfo、/oauth/direct/...）交给 Handler。只在内部监听端口上提供的
// /oauth/ext/... 不在这里。
var Endpoints = []string{
	"/.well-known/openid-configuration",
	"/.well-known/oauth-authorization-server",
	"/.well-known/oauth-protected-resource/mcp",
	"/oauth/authorize",
	"/oauth/token",
	"/oauth/revoke",
	"/oauth/jwks",
	"/oauth/userinfo",
	"/oauth/direct/.well-known/openid-configuration",
	"/oauth/direct/jwks",
	"/oauth/reauth",
	"/login",
	"/logout",
}

// Server 是内嵌授权服务器（总体设计 4.2）：OIDC / OAuth 2.1、浏览器会话（BFF）、令牌与集群断言的
// 签发。网关把 Endpoints 里没有单独挂载的路径交给 Handler 处理（见 Endpoints），并把 Authenticators
// 挂到过滤器链第 7 步。
//
// TODO(RFC 0001 §8、§16 验证 4)：按验证 4 的结论用 authelia.com/provider/oauth2 实现（决定 C-1）：
// 授权码取候选 B，刷新令牌与同意记录取候选 A（RFC 0001 §8.2，决定 C-2）。明确排除独立的 ory/fosite
// 与 Zitadel 服务端。
type Server interface {
	// Handler 处理 /login、/logout、/oauth/userinfo、/oauth/direct/...，以及 /oauth/ 与 /.well-known/
	// 下其他没有单独挂载的路径。单独挂载的那几个（见 Endpoints）到不了这里，在这里实现它们是死代码。
	Handler() http.Handler
	// Authenticators 返回各类凭据的验证器：会话、平台签发的访问令牌、个人访问令牌（RFC 0001 §3.2）。
	Authenticators() []identity.Authenticator
	// Assertions 返回集群断言的签发器。
	Assertions() AssertionIssuer
	// Revocations 返回撤销条目的写入器。
	Revocations() RevocationWriter
	// Identities 返回上游身份的同步器。
	Identities() IdentitySync
}

// SessionManager 管理浏览器会话（RFC 0001 §6.2）：浏览器只持有 HttpOnly 会话 cookie，不接触任何
// OIDC 令牌（总体设计 3.4 第 1 步）。
//
// TODO(RFC 0001 §6.2、§8)：按 §8.1 的状态去处表实现：浏览器会话就是 cookie 本身，服务端无状态；上游
// IdP 的令牌默认不保存，只在 IdentityProvider 打开“保存上游刷新令牌”时保存（§8.4）。
type SessionManager interface {
	identity.Authenticator
	// Revoke 撤销一个会话，例如登出或管理员强制下线。
	Revoke(ctx context.Context, sessionID string) error
}

// IssueOptions 是一次签发里随请求而定的部分（v0.3.0 计划 §3.1；决定 K-4）。
type IssueOptions struct {
	// MaxConnectionAge 大于 0 时写进 cmax（向上取整到秒）：只给长连接（requestinfo 判为 Stream 或
	// Upgrade 的请求），不超过 assertion.MaxConnectionAgeLimit（RFC 0001 §6.9；长连接规格 W6）。
	MaxConnectionAge time.Duration
	// MCP 是 mcp 声明：主体的通道是 mcp 时必带，否则不许带（MCP 规格 13.4）。
	MCP *assertion.MCPClaims
	// RequestID 与 DownstreamID 是入口请求 ID 与下游请求 ID（jti，即 Audit-ID）。两项要么都给、要么都
	// 不给；不给时取 requestid.Next(ctx)。MCP 的绑定传输层取不到入口 ctx，在构造时绑定序号后传进来
	// （MCP 规格 13.2）。
	RequestID, DownstreamID string
}

// ErrAssertionTooLarge 表示签出的断言超过 --assertion-max-bytes（决定 K-4）：通常是按目标裁剪之后组仍
// 太多。调用方以 403 拒绝这个请求，不发出去。ClusterAssertions 返回的是带数目的
// *AssertionTooLargeError，errors.Is 对它成立。
var ErrAssertionTooLarge = errors.New("cluster assertion too large")

// AssertionTooLargeError 是 ErrAssertionTooLarge 的具体形式：调用方用 errors.As 取出组数与字节上限，
// 写进 403 的说明（与组数超过硬上限时同一句，租户规格 §11.3、§11.4）。
type AssertionTooLargeError struct {
	// Groups 是断言里的组数。
	Groups int
	// Bytes 是签出的断言（Matr-Assertion 头的值）的字节数。
	Bytes int
	// Limit 是字节上限（--assertion-max-bytes）。
	Limit int
}

func (e *AssertionTooLargeError) Error() string {
	return fmt.Sprintf("%v: %d bytes with %d groups exceeds %d", ErrAssertionTooLarge, e.Bytes, e.Groups, e.Limit)
}

// Is 让 errors.Is(err, ErrAssertionTooLarge) 成立。
func (e *AssertionTooLargeError) Is(target error) bool { return target == ErrAssertionTooLarge }

// AssertionIssuer 为每个经隧道转发的下游请求签发一枚新断言，不在网关侧缓存复用（RFC 0001 §6.6）。
// 断言的头名、声明集、受众格式与 rth 的计算是网关与 agent 共用的契约，在 internal/assertion；
// binding 的 Hash() 写进声明 rth，结果的 Token 经 assertion.Header 送达。
//
// 硬约束 2：主体只接受 *identity.Identity（只能由认证过滤器构造），不接受字符串形式的用户名或组；组只
// 接受由同一个主体算出的 expand.TargetGroups（按目标裁剪，RFC 0001 §10.4）。由它们构造
// assertion.Claims 后交给 assertion.Issuer 签名，网关的其他代码不直接调用后者。
// 硬约束 3：受众是不可变集群 ID，取自过滤器链第 3 步解析出的 ResolvedCluster，不从 URL 取。
type AssertionIssuer interface {
	IssueClusterAssertion(ctx context.Context, subject *identity.Identity, groups expand.TargetGroups,
		audience assertion.ClusterID, binding assertion.RequestBinding, o IssueOptions) (assertion.Signed, error)
}

// KeyUse 是签名密钥的用途（RFC 0001 §7.1）。
type KeyUse string

// RFC 0001 §7.1 的九种用途（决定 H-6 加了 authcode）。
const (
	KeyUseOIDC      KeyUse = "oidc"
	KeyUseAssertion KeyUse = "assertion"
	KeyUseSession   KeyUse = "session"
	KeyUseDirect    KeyUse = "direct"
	KeyUseExt       KeyUse = "ext"
	KeyUseHandle    KeyUse = "handle"
	KeyUseReauth    KeyUse = "reauth"
	// KeyUseAuthState 只用于认证加密自包含的刷新令牌：授权记录按决定 C-2 取候选 A，所以这一用途存在
	// （RFC 0001 §7.1、§8.2）。
	KeyUseAuthState KeyUse = "authstate"
	// KeyUseAuthCode 是授权服务器库签授权码用的 HMAC 全局密钥（authelia 的 Config.GlobalSecret；
	// RFC 0001 §7.1，决定 H-6）。
	KeyUseAuthCode KeyUse = "authcode"
)

// SigningRing 是一种非对称用途（oidc、assertion，以后 direct、ext）的密钥环（RFC 0001 §7.2）：存放在
// matr-keys 命名空间，由网关维护。调用方只经这个接口取在用密钥与公钥，日后接轮换（待用、已退役，
// §7.4）或外部密钥管理时不用改调用方（MCP 规格 §7）。
//
// v0.3.0 每个环只有一把密钥（决定 R-4：首次生成、单副本、不轮换），实现是 StaticSigningRing。
type SigningRing interface {
	// Active 返回当前在用的签名器与密钥标识。
	Active() (signer crypto.Signer, keyID string, err error)
	// Lookup 按密钥标识找公钥（在用、待用与尚未过期的已退役密钥）。
	Lookup(keyID string) (crypto.PublicKey, bool)
	// PublicKeys 返回环里全部公钥（kid → 公钥），由各签发方的 jwks 端点发布。
	PublicKeys() map[string]crypto.PublicKey
	// Version 是公钥集的版本（Unix 毫秒）：公钥集最近一次变化的时间，agent 公钥集的 version 取它
	// （决定 K-2；RFC 0002 §6.1）。
	Version() int64
}

// SymmetricRing 是一种对称用途（session、authstate、authcode，以后 handle、reauth）的密钥环。对称密钥
// 只在网关进程内使用，不出进程（RFC 0001 §7.1）。
type SymmetricRing interface {
	// Active 返回当前在用的密钥与密钥标识。
	Active() (key []byte, keyID string, err error)
	// Lookup 按密钥标识找密钥（解密旧的密文时用）。
	Lookup(keyID string) ([]byte, bool)
}

// RevocationChecker 查询撤销列表（RFC 0001 §8.3）。认证所依赖的缓存落后时，验证器返回错误，
// 过滤器链以 503 拒绝。
//
// TODO(RFC 0001 §8.3)：撤销列表的 TTL、数量上限与 hub 从旧快照恢复后的回退（RFC 0002 §12.4），按
// RFC 定稿文本实现。
type RevocationChecker interface {
	IsRevoked(ctx context.Context, subjectUID, tokenID string) (bool, error)
}

// RevocationKind 是撤销条目的类型（RFC 0001 §8.3 的 spec.type）。
type RevocationKind string

// RFC 0001 §8.3 的四种撤销条目。
const (
	RevokeSession RevocationKind = "Session"
	RevokeUser    RevocationKind = "User"
	RevokeGrant   RevocationKind = "Grant"
	RevokeToken   RevocationKind = "Token"
)

// RevocationWriter 新建撤销条目（matr-identity 里的 Revocation）。只有网关自己的身份能写撤销与
// 决定权限的对象（RFC 0001 §9.1 网关权限表、§14 命名空间表）：登出、管理员强制下线、改密码、检测到
// 重放、一次性凭据已使用，以及禁用用户时写 User 类条目，都经它。控制器只回收已到期的条目
// （internal/controllers/iam），不新建。
//
// TODO(RFC 0001 §8.3)：条目名、到达 10,000 条上限时合并为 User 条目与自动轮换密钥的兜底、按主体与客
// 户端的限流，按 RFC 定稿文本实现。一次性标记以凭据标识的哈希为对象名直接创建，不经缓存（§6.10、
// §8.2 候选 A）。
type RevocationWriter interface {
	// Revoke 写一条撤销。subject 是对应的标识（会话 ID、用户 UID、授权记录标识或令牌 jti），
	// notBefore 只对 RevokeUser 有意义，expiresAt 取被撤销对象的自然到期时间。
	Revoke(ctx context.Context, kind RevocationKind, subject string, notBefore, expiresAt time.Time, reason string) error
}

// UpstreamIdentity 是一次上游登录得到的身份事实（RFC 0001 §8.4），只在授权服务器内部使用，上游的
// 令牌随即丢弃（“保存上游刷新令牌”打开时除外）。
type UpstreamIdentity struct {
	// IdentityProvider 是 IdentityProvider 对象名。
	IdentityProvider string
	// Issuer 是上游签发方。
	Issuer string
	// Subject 是上游主体标识。
	Subject string
	// Groups 是上游的组关系快照。
	Groups []string
	// AuthTime 是上游的认证时间（RFC 0001 §6.10）。
	AuthTime time.Time
}

// IdentitySync 把上游身份同步成平台用户（RFC 0001 §8.4）。spec.identities 决定组展开，也就决定权限，
// 所以只有网关自己的身份能写它（hub 准入策略），这一步在授权服务器里做，不在控制器里。
//
// TODO(RFC 0001 §8.4)：按（身份源, 签发方, 上游主体）找或建 User（名字取三项的哈希
// u-<16 位十六进制>，不按邮箱或登录名自动关联），把组快照写进 spec.identities，记下认证时间，按 RFC
// 定稿文本实现。
// TODO(RFC 0001 §8.4)：LDAP 用 IdentityProvider 上的绑定账号定期重查（初值每小时），连续失败超过
// 24 小时丢弃来自 LDAP 的组；目录里查不到时禁用，并经 RevocationWriter 写 User 类条目。
// TODO(RFC 0001 §8.4)：“保存上游刷新令牌”打开时，刷新令牌存成 matr-identity 里的 Secret，
// 每个（用户, 身份源）至多一个。
type IdentitySync interface {
	// SyncLogin 在一次上游登录后找到或创建 User 并更新组快照，返回平台用户名（不带 matr:user: 前缀）。
	SyncLogin(ctx context.Context, id UpstreamIdentity) (userName string, err error)
	// Resync 按身份源定期重查（LDAP），直到 ctx 取消。
	Resync(ctx context.Context) error
}
