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

// Package assertion 是网关与 agent 之间唯一的安全契约：集群断言。网关（internal/gateway、
// internal/authserver）与 agent（internal/agent）都只依赖本包，彼此不相互依赖。
//
// 本包放两侧必须逐字一致的部分：请求头名与格式版本、不可变集群 ID、通道与凭据类别、平台前缀、
// 声明集、受众的格式、请求绑定 rth 的计算，以及签发与校验的接口。“已认证的请求主体”这一类型
// （只能由认证过滤器构造，硬约束 2）不在这里，在 internal/gateway/identity。
//
// 设计依据：总体设计 4.2、4.4；RFC 0001 §3.1（主体与名字）、§3.2（通道与凭据类别）、§6.6（集群
// 断言）、附录 B.1；RFC 0002 §4.1（集群 ID）、§9.5（断言的送达与 agent 端点）。
//
// 声明集、rth 的编码与请求目标的取法按 RFC 0001 §6.6 写。JWT 的头与签名算法在 internal/assertion/jws：
// ES256（RFC 0001 §6.1，决定 K-2），只用标准库，断言路径不引入 JOSE 库。
package assertion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const (
	// Header 是网关送达断言所用的请求头（RFC 0002 §9.5）。只在隧道内层 TLS 之上出现；入口过滤器
	// 一律丢弃外部传入的同名头（硬约束 1），agent 校验通过后删除它。
	Header = "Matr-Assertion"

	// Version 是断言格式的主版本，即声明 ver（RFC 0001 §6.6）。agent 不认识的主版本一律拒绝。
	Version = 1

	// Prefix 是平台主体名与组名的固定前缀（RFC 0001 §3.1）。
	Prefix = "matr:"

	// Lifetime 是断言的有效期（RFC 0001 §6.6 的初值）。
	Lifetime = 30 * time.Second
	// MaxLifetime 是 agent 接受的 exp - iat 上限，签发方出错时的硬上限（RFC 0001 §6.6 第 4 步）。
	MaxLifetime = 60 * time.Second
	// ClockSkew 是 agent 校验有效期时容忍的偏差（RFC 0001 §6.6 第 4 步）。
	ClockSkew = 10 * time.Second

	// MaxConnectionAgeLimit 是 cmax 的上限：长连接的最长寿命至多调到 24 小时（RFC 0001 §6.9）。签发方
	// 不签更长的，agent 也不接受更长的（长连接规格 §2 第 5 条，决定 K-85）。
	MaxConnectionAgeLimit = 24 * time.Hour

	// DefaultMaxBytes 是一枚断言（Header 的值）的默认字节上限，即网关参数 --assertion-max-bytes 的
	// 默认值（决定 K-4）。组按目标裁剪之后仍超过它的请求由网关拒绝，不发出去碰成员 apiserver 与
	// 隧道的请求头上限。
	DefaultMaxBytes = 64 << 10
)

// ClusterID 是平台分配的不可变集群 ID（RFC 0002 §4.1）。拨号与断言受众都用它，不用集群名
// （总体设计 4.4；RFC 0001 §5.3）。它只从请求上下文取得：集群在网关的过滤器链里解析一次
// （RFC 0001 §4.2 第 3 步），之后不再从 URL 解析。
type ClusterID string

// Audience 返回断言的受众 aud：matr:cluster:<集群 ID>（RFC 0001 §6.6）。
func Audience(id ClusterID) string {
	return Prefix + "cluster:" + string(id)
}

// Channel 是通道（RFC 0001 §3.2）。通道由验证凭据的端点决定，不由客户端声明。
type Channel string

const (
	// ChannelNone 表示不属于任何通道：机器端点、授权服务器、/registration/v1、/ops/v1、/plugins。
	ChannelNone Channel = ""
	// ChannelConsole 是 /apis、/clusters、/query、/ext 的通道。
	ChannelConsole Channel = "console"
	// ChannelMCP 是 /mcp 的通道。
	ChannelMCP Channel = "mcp"
)

// CredentialKind 是凭据类别（RFC 0001 §3.2），写进断言与附加信息，供执行层区分
// “人在浏览器里”与“令牌”。
type CredentialKind string

const (
	// CredentialSession 是浏览器会话 cookie。
	CredentialSession CredentialKind = "session"
	// CredentialOIDC 是交互式登录得到的访问令牌（matrctl login 的 exec 插件）。
	CredentialOIDC CredentialKind = "oidc"
	// CredentialPAT 是个人访问令牌。
	CredentialPAT CredentialKind = "pat"
	// CredentialServiceAccount 是平台服务账号经 client credentials 得到的令牌。
	CredentialServiceAccount CredentialKind = "serviceaccount"
	// CredentialDelegated 是助手委托令牌。
	CredentialDelegated CredentialKind = "delegated"
	// CredentialExtension 是扩展后端带身份凭据回调。
	CredentialExtension CredentialKind = "extension"
)

// Claims 是集群断言的声明集（RFC 0001 §6.6 的声明表，示例见附录 B.1）。校验方忽略不认识的声明，
// 认识的声明类型与取值都严格检查（RFC 0001 §6.1、§6.6 第 2、6 项；决定 K-5），见 internal/assertion/jws。
type Claims struct {
	// Version 是格式主版本，等于 Version。
	Version int `json:"ver"`
	// Issuer 是平台签发方：hub 的对外入口地址（RFC 0001 §4.1）。
	Issuer string `json:"iss"`
	// Audience 是 Audience(集群 ID)。
	Audience string `json:"aud"`
	// Subject 是平台主体名，如 matr:user:<名>（RFC 0001 §3.1）。
	Subject string `json:"sub"`
	// UID 是平台主体的 UID。
	UID string `json:"uid"`
	// Groups 是按目标集群裁剪后的组（RFC 0001 §10.4），由签发方取自 expand.TargetGroups。
	Groups []string `json:"groups"`
	// Channel 是通道。
	Channel Channel `json:"chan"`
	// Credential 是凭据类别。
	Credential CredentialKind `json:"cred"`
	// OriginalCredential 只在 Credential 为 extension 时出现：原请求的凭据类别，只供审计。
	OriginalCredential CredentialKind `json:"ocred,omitempty"`
	// Scope 只在 pat、serviceaccount 与 mcp 通道出现：read、write 或 admin（RFC 0001 §6.3、§12.2）。
	Scope string `json:"scope,omitempty"`
	// ID 是下游请求 ID（<请求 ID>.<序号>），即 jti；按 RFC 0001 §3.3 的候选 A 同时用作 Audit-ID。
	ID string `json:"jti"`
	// RequestID 是入口请求 ID。
	RequestID string `json:"rid"`
	// RequestHash 是请求绑定，见 RequestBinding.Hash。
	RequestHash string `json:"rth"`
	// IssuedAt 与 ExpiresAt 是签发与到期时间（Unix 秒）。
	IssuedAt  int64 `json:"iat"`
	ExpiresAt int64 `json:"exp"`
	// MaxConnectionAge 只在长连接出现：长连接的最长寿命，秒（RFC 0001 §6.9），不超过
	// MaxConnectionAgeLimit。
	MaxConnectionAge int64 `json:"cmax,omitempty"`
	// Extension 只在扩展回调出现：扩展标识。
	Extension string `json:"ext,omitempty"`
	// MCP 只在 mcp 通道出现：MCP 客户端与工具标识。
	MCP *MCPClaims `json:"mcp,omitempty"`
	// Approval 只在执行已批准的操作时出现：审批对象的引用（RFC 0001 §13）。
	Approval string `json:"apr,omitempty"`
}

// MCPClaims 是 mcp 通道的 MCP 客户端与工具标识（RFC 0001 §6.6 的 mcp 声明）：mcp 通道的断言必带，
// 两项都不能为空；console 通道的断言不带（MCP 规格 13.5）。agent 把它们写进附加信息 ExtraMCPClient
// 与 ExtraMCPTool，只供审计。
type MCPClaims struct {
	// Client 是 OAuth 客户端标识（OAuthClient 的名字）。
	Client string `json:"client,omitempty"`
	// Tool 是本次调用的工具名（改名后的 matr.<名>，MCP 规格 C8）。
	Tool string `json:"tool,omitempty"`
}

// EmptyBodySHA256 是空请求体的 SHA-256 十六进制串：没有请求体时 rth 的第四项取它（RFC 0001 §6.6）。
const EmptyBodySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// HashPrefix 是 rth 取值的前缀（RFC 0001 附录 B.1）。
const HashPrefix = "sha256:"

// RequestBinding 是请求绑定 rth 的四项输入（RFC 0001 §6.6）：方法；Content-Type（没有时为空串）；
// 请求目标；请求体的 SHA-256 十六进制串（没有请求体时为空，按 EmptyBodySHA256 计）。
type RequestBinding struct {
	Method      string
	ContentType string
	// Target 是请求目标：网关写在出站请求行上的字节去掉 agent 端点前缀之后的部分，路径保持原始编码，
	// 查询串原样保留，见 Target。
	Target string
	// BodySHA256 是请求体的 SHA-256 十六进制串；为空表示没有请求体。升级请求（exec、attach、
	// 端口转发）没有请求体。
	BodySHA256 string
}

// BodyDigest 返回请求体的 SHA-256 十六进制串，供 RequestBinding.BodySHA256 使用。
func BodyDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Hash 计算 rth：四项以换行符连接后取 SHA-256，记为 sha256:<十六进制>（RFC 0001 §6.6）。
// 这是两侧唯一的一份实现：网关签发与 agent 校验都调用它。
func (b RequestBinding) Hash() string {
	body := b.BodySHA256
	if body == "" {
		body = EmptyBodySHA256
	}
	sum := sha256.Sum256([]byte(b.Method + "\n" + b.ContentType + "\n" + b.Target + "\n" + body))
	return HashPrefix + hex.EncodeToString(sum[:])
}

// agent 端点的前缀（RFC 0002 §9.5；internal/agent/endpoint）：请求目标去掉的部分（RFC 0001 §6.6）。
const (
	k8sEndpointPrefix   = "/k8s"
	queryEndpointPrefix = "/query/v1"
)

// ErrNotEndpointTarget 表示请求行不在 agent 的 /k8s 或 /query/v1 端点之下。
var ErrNotEndpointTarget = errors.New("assertion: request target is not under /k8s or /query/v1")

// Target 从出站（网关）或入站（agent）的原始请求行目标（request-URI，含查询串）取请求目标：
// 去掉 /k8s 或 /query/v1 前缀，其余字节原样保留，不解码、不重排（RFC 0001 §6.6）。
// agent 必须用收到的原始请求行（http.Request.RequestURI），不能用解析后再重编码的 URL。
func Target(requestURI string) (string, error) {
	for _, prefix := range []string{k8sEndpointPrefix, queryEndpointPrefix} {
		rest, ok := strings.CutPrefix(requestURI, prefix)
		if ok && strings.HasPrefix(rest, "/") {
			return rest, nil
		}
	}
	return "", ErrNotEndpointTarget
}

// Signed 是一枚已签发的集群断言。
type Signed struct {
	// Token 是经 Header 请求头送达 agent 的值。
	Token string
	// ID 是下游请求 ID，即 jti。
	ID string
	// ExpiresAt 是到期时间。
	ExpiresAt time.Time
}

// Issuer 把一组声明签成断言，每个经隧道转发的下游请求一枚，不缓存复用（RFC 0001 §6.6）。签名用
// assertion 用途的密钥（RFC 0001 §7.1），实现在 internal/assertion/jws。
//
// 硬约束 2：声明里的主体必须取自已认证的请求上下文。本接口只由 internal/authserver 的
// AssertionIssuer 调用，后者只接受 *identity.Identity、受众只取自 ResolvedCluster（硬约束 3），
// 再构造 Claims；网关的其他代码不直接调用 Issuer。
type Issuer interface {
	Issue(ctx context.Context, claims Claims) (Signed, error)
}

// Verifier 是 agent 一侧的校验（RFC 0001 §6.6 的七项检查）：签名与密钥标识、格式版本、受众等于
// audience、有效期（按 hub 时钟的估计值）、rth 等于 binding.Hash()、通道与凭据类别的取值与前缀、
// jti 去重。逐项都过才返回声明；不依赖 hub 的正确性。Audit-ID 等于 jti 由调用方（agent 的
// impersonation 代理）核对。
//
// TODO(RFC 0001 §6.6、§7.4；RFC 0002 §6.1)：多集群时公钥集经 /agent/v1/jwks 刷新（v0.3.0 计划 P2.4）。
type Verifier interface {
	Verify(ctx context.Context, token string, audience ClusterID, binding RequestBinding) (*Claims, error)
}

// ProxyUser 是被模拟的占位用户名（决定 D-2 取 (u2)；hub 侧 /apis 同取，决定 H-7）：成员集群与 hub
// 上 impersonator 可模拟的用户名都由 RBAC 限死在它，真实用户放进附加信息 ExtraUser 与 Impersonate-Uid。
const ProxyUser = Prefix + "proxy"

// 附加信息的键（RFC 0001 §3.3）。只放低基数的键与真实用户。
const (
	ExtraChannel    = "matrspace.com/channel"
	ExtraCredential = "matrspace.com/credential"
	ExtraScope      = "matrspace.com/scope"
	ExtraPath       = "matrspace.com/path"
	ExtraUser       = "matrspace.com/user"
	// ExtraMCPClient 与 ExtraMCPTool 只在 mcp 通道写：MCPClaims 的两项（MCP 规格 11.3、13.7）。
	ExtraMCPClient = "matrspace.com/mcp-client"
	ExtraMCPTool   = "matrspace.com/mcp-tool"
)

// scope 的取值（RFC 0001 §6.3、§12.2）。
const (
	ScopeRead  = "read"
	ScopeWrite = "write"
	ScopeAdmin = "admin"
)

// 附加信息 ExtraPath 的取值（RFC 0001 §9.2、§9.5）：由 RBAC 钉死，hub 角色的身份只能写 hub，成员
// 角色的身份只能写 member。
const (
	PathHub    = "hub"
	PathMember = "member"
)

// PlatformAPIGroupSuffix 是平台 API 组的后缀（RFC 0001 §4.1 的白名单都在它之下）。
const PlatformAPIGroupSuffix = ".matrspace.com"
