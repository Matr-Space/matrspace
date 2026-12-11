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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// OAuthGrantType 是客户端可用的授权类型。
//
// +kubebuilder:validation:Enum=authorization_code;refresh_token;client_credentials;"urn:ietf:params:oauth:grant-type:token-exchange"
type OAuthGrantType string

const (
	// GrantTypeAuthorizationCode 是授权码（加 PKCE）。
	GrantTypeAuthorizationCode OAuthGrantType = "authorization_code"
	// GrantTypeRefreshToken 是刷新令牌。
	GrantTypeRefreshToken OAuthGrantType = "refresh_token"
	// GrantTypeClientCredentials 是客户端凭据（平台服务账号，v0.6）。
	GrantTypeClientCredentials OAuthGrantType = "client_credentials"
	// GrantTypeTokenExchange 是令牌交换（助手委托，RFC 0001 §6.5，v0.6）。
	GrantTypeTokenExchange OAuthGrantType = "urn:ietf:params:oauth:grant-type:token-exchange"
)

// OAuthScope 是客户端最多能得到的权限范围（RFC 0001 §6.4）。
//
// +kubebuilder:validation:Enum="mcp:read";"mcp:write";read;write;admin
type OAuthScope string

const (
	// ScopeMCPRead 是 MCP 只读。
	ScopeMCPRead OAuthScope = "mcp:read"
	// ScopeMCPWrite 是 MCP 写，也是按客户端的写开关（RFC 0001 §12.2）。v0.3.0 不签发。
	ScopeMCPWrite OAuthScope = "mcp:write"
	// ScopeRead、ScopeWrite、ScopeAdmin 是受众为平台 API 的令牌的操作范围，含义同 AccessTokenOperation。
	ScopeRead  OAuthScope = "read"
	ScopeWrite OAuthScope = "write"
	ScopeAdmin OAuthScope = "admin"
)

// OAuthResource 是客户端可以申请的资源（令牌的受众）。
//
// +kubebuilder:validation:Enum=MCP;PlatformAPI
type OAuthResource string

const (
	// ResourceMCP 是 <入口>/mcp。
	ResourceMCP OAuthResource = "MCP"
	// ResourcePlatformAPI 是平台 API（受众 matr:api）。
	ResourcePlatformAPI OAuthResource = "PlatformAPI"
)

// OAuthClientUsage 是客户端的用途，RFC 0002 §9.6 按它把控制器类消费方的流量归为非交互。
//
// +kubebuilder:validation:Enum=Interactive;Controller
type OAuthClientUsage string

const (
	// UsageInteractive 是交互式客户端（默认）。
	UsageInteractive OAuthClientUsage = "Interactive"
	// UsageController 是控制器类消费方。
	UsageController OAuthClientUsage = "Controller"
)

// OAuthClientSpec 是 OAuthClient 的期望状态。
//
// +kubebuilder:validation:XValidation:rule="!self.grantTypes.exists(g, g == 'client_credentials') || !self.allowedScopes.exists(s, s == 'mcp:write')",message="clients allowed client_credentials must not have mcp:write (RFC 0001 §6.4)"
// +kubebuilder:validation:XValidation:rule="!self.public || !self.grantTypes.exists(g, g == 'client_credentials')",message="public clients cannot use client_credentials"
type OAuthClientSpec struct {
	// DisplayName 是同意页显示的名字：由服务端渲染，不取客户端在请求里给的文字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Public 为 true 是公开客户端：令牌端点不做客户端认证，强制 PKCE。v0.3.0 只给公开客户端签发。
	Public bool `json:"public"`

	// RedirectURIs 是登记的重定向地址：https，或 http 的回环地址。回环地址的端口不参与匹配（RFC 8252
	// §7.3），localhost 与 127.0.0.1 要各登记一条。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=2048
	// +kubebuilder:validation:items:XValidation:rule="self.startsWith('https://') || self.matches('^http://(localhost|127\\\\.0\\\\.0\\\\.1|\\\\[::1\\\\])(:[0-9]{1,5})?/')",message="redirect URIs must use https, or http on a loopback address"
	RedirectURIs []string `json:"redirectURIs"`

	// GrantTypes 是允许的授权类型。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	GrantTypes []OAuthGrantType `json:"grantTypes"`

	// AllowedScopes 是该客户端最多能得到的范围（RFC 0001 §6.4）。mcp:write 默认不在其中，它就是按客户端
	// 的写开关（RFC 0001 §12.2）。
	// +listType=set
	// +kubebuilder:validation:MaxItems=5
	AllowedScopes []OAuthScope `json:"allowedScopes"`

	// AllowedResources 是允许申请的资源。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=2
	AllowedResources []OAuthResource `json:"allowedResources"`

	// FirstParty 标记平台自己的客户端（如 matrctl）。
	// +optional
	FirstParty bool `json:"firstParty,omitempty"`

	// Usage 是用途。
	// +kubebuilder:default=Interactive
	// +optional
	Usage OAuthClientUsage `json:"usage,omitempty"`

	// Disabled 为 true 时停用：/mcp 立即拒绝它签出的访问令牌，刷新失败，授权端点拒绝。
	// +optional
	Disabled bool `json:"disabled,omitempty"`

	// 令牌交换的开关与绑定的扩展、绑定的平台服务账号、机密客户端的密钥引用随助手委托与平台服务账号在
	// v0.6 加入（RFC 0001 §6.3、§6.5、§14）。
}

// OAuthClientStatus 是 OAuthClient 的观测状态，由控制器写。
type OAuthClientStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并：Ready 由控制器核对重定向地址、范围与资源的组合后写。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// OAuthClient 是在内嵌授权服务器登记的 OAuth 客户端：预注册的 MCP 客户端、matrctl
// 等第一方客户端、平台服务账号的机密客户端，以及扩展控制器为申明了 identity.oauthClient
// 的扩展创建的 ext-<扩展名>。对象名就是 client_id。
//
// 范围：集群级（扩展的客户端名 ext-<扩展名> 在一个 hub 内唯一，RFC 0003 §3.3）。
//
// 依据：总体设计 4.2、4.9 A、第 6 节；RFC 0001 §6.3、§6.4、§6.5、§12.2、§14；RFC 0002
// §9.6；RFC 0003 §3.3。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=oac
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
// +kubebuilder:printcolumn:name="Public",type="boolean",JSONPath=".spec.public"
// +kubebuilder:printcolumn:name="Disabled",type="boolean",JSONPath=".spec.disabled"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type OAuthClient struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	Spec OAuthClientSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status OAuthClientStatus `json:"status,omitempty"`
}

// OAuthClientList 是 OAuthClient 的列表。
//
// +kubebuilder:object:root=true
type OAuthClientList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthClient `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&OAuthClient{}, &OAuthClientList{}))
}
