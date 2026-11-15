// Package spec 是验证 4 原型的共同约定：签发方、受众、客户端、有效期、用户与集群。
// 取值按 RFC 0001 §6.1 的线格式与总表；只用于原型，不连外网。
package spec

import (
	"strings"
	"time"
)

// 签发方与受众（RFC 0001 §6.1）。签发方只是字符串，原型的副本监听在本机端口上。
const (
	Issuer       = "https://matr.spike.test"
	MCPResource  = Issuer + "/mcp"
	APIAudience  = "matr:api"
	DirectIssuer = Issuer + "/oauth/direct"
	ExtIssuer    = Issuer + "/oauth/ext"
	ClusterAud   = "matr:cluster:"
)

// 客户端（预注册，RFC 0001 §6.3、§6.4、§6.5）。
const (
	RedirectURI = "http://127.0.0.1:9/cb"

	ClientMatrctl   = "matrctl"    // 公开客户端，授权码 + PKCE，换直连令牌
	ClientMCP       = "mcp-client" // 预注册的外部 MCP 客户端，公开客户端
	ClientAssistant = "assistant"  // 助手扩展的机密客户端，令牌交换
	// AssistantSecret 只用于本地原型。
	AssistantSecret = "spike-assistant-secret-0123456789abcdef"
	// AssistantExt 是助手客户端绑定的扩展名；扩展身份凭据的受众是 matr:ext:<扩展名>。
	AssistantExt = "assistant"
)

// 令牌交换用的令牌类型标识（RFC 0001 §6.5、§6.7）。
const (
	TokenTypeAccess = "urn:ietf:params:oauth:token-type:access_token"
	TokenTypeJWT    = "urn:ietf:params:oauth:token-type:jwt"
	// TokenTypeExt 是扩展身份凭据作为 subject_token 时的自定义类型。
	TokenTypeExt = "https://matrspace.com/oauth/token-type/ext"
	// TokenTypeDirect 是直连令牌的 requested_token_type（RFC 0001 §6.7 原文）。
	TokenTypeDirect = "https://matrspace.com/oauth/token-type/direct"
	// TokenTypeWorkload 是助手工作负载令牌（投射 ServiceAccount 令牌的替身）作为 actor_token 时的类型。
	TokenTypeWorkload = "https://matrspace.com/oauth/token-type/workload"
	WorkloadIssuer    = "https://kubernetes.default.svc.spike"

	GrantTypeTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
)

// 有效期（RFC 0001 §6.1 总表与 §8.1）。
const (
	CodeLifespan      = 60 * time.Second
	AccessLifespan    = 10 * time.Minute
	DelegatedLifespan = 5 * time.Minute
	DirectLifespan    = 10 * time.Minute
	AssertionLifespan = 30 * time.Second
	RefreshIdle       = 7 * 24 * time.Hour
	RefreshAbsolute   = 30 * 24 * time.Hour
	RefreshGrace      = 10 * time.Second

	MaxGrantsPerUserClient = 5
)

// Namespace 是授权码、授权记录与撤销条目所在的命名空间（RFC 0001 §8.1）。
const Namespace = "matr-identity"

// User 是原型的用户目录（登录界面与身份源不在本项范围）。
type User struct {
	Name   string // 平台用户名，不带前缀
	UID    string
	Groups []string // 平台组，已带前缀
}

// Users 是固定的两个用户。
var Users = map[string]User{
	"alice": {Name: "alice", UID: "6f1c0b7e-0000-4000-8000-00000000a11c", Groups: []string{"matr:authenticated", "matr:ws:ws1:admin", "matr:proj:p1:viewer"}},
	"bob":   {Name: "bob", UID: "6f1c0b7e-0000-4000-8000-000000000b0b", Groups: []string{"matr:authenticated", "matr:ws:ws2:viewer"}},
}

// Subject 是用户的主体名（RFC 0001 §3.1）。
func Subject(name string) string { return "matr:user:" + name }

// LookupUser 按名字找用户。负载测试用 load-<n> 形式的合成用户，免得撞上“每（用户, 客户端）5 条”的软上限。
func LookupUser(name string) (User, bool) {
	if u, ok := Users[name]; ok {
		return u, true
	}
	if strings.HasPrefix(name, "load-") && len(name) <= 40 {
		return User{Name: name, UID: "uid-" + name, Groups: []string{"matr:authenticated"}}, true
	}
	return User{}, false
}

// UserByUID 按 UID 找用户。
func UserByUID(uid string) (User, bool) {
	for _, u := range Users {
		if u.UID == uid {
			return u, true
		}
	}
	if name, ok := strings.CutPrefix(uid, "uid-"); ok {
		return LookupUser(name)
	}
	return User{}, false
}

// UserBySubject 按主体名找用户。
func UserBySubject(sub string) (User, bool) {
	name, ok := strings.CutPrefix(sub, "matr:user:")
	if !ok {
		return User{}, false
	}
	return LookupUser(name)
}

// Clusters 是集群的不可变 ID；值表示是否开启直连模式（RFC 0001 §6.7）。
var Clusters = map[string]bool{
	"c-7a1f0e2d": true,
	"c-3b9c41aa": false,
}

// ClusterGroups 返回按目标集群裁剪后的组（RFC 0001 §10.4 的替身：只保留 matr:authenticated 与本集群可见的组）。
// 断言与直连令牌用同一段代码（RFC 0001 §6.7）。
func ClusterGroups(u User, clusterID string) []string {
	out := []string{}
	for _, g := range u.Groups {
		if g == "matr:authenticated" || clusterID == "c-7a1f0e2d" {
			out = append(out, g)
		}
	}
	return out
}
