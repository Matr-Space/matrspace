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

// Package impersonation 是 agent 的 impersonation 代理：校验网关签发的集群断言，再以本集群
// console 或 mcp ServiceAccount 的身份 impersonate 断言里的用户，把请求转给本集群 apiserver。
// agent 端点上的路径是 /k8s/...（RFC 0002 §9.5）。
//
// 设计依据：总体设计 3.4 第 4 步、4.1 五条硬约束、4.2；RFC 0001 §5.1 第 3、4 点（出站请求头只能由
// 网关的 hub 代理包与本包写入；经隧道到达的 Impersonate-* 一律拒绝）、§6.6（集群断言的校验）、
// §9（分通道 impersonation）；RFC 0002 §7.1（agent 在成员集群内的身份）、§9.5（断言的送达）。
package impersonation

import (
	"context"
	"net/http"

	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
)

// Name 是本模块的名字。
const Name = "impersonation"

// Subject 是从已验证的断言里取出、要模拟的主体。断言本身（头名 assertion.Header、声明集、受众、
// rth）的契约在 internal/assertion，与网关共用；本包不引用网关的任何包。
type Subject struct {
	// User 是被模拟的用户、组与附加信息，均带平台前缀 assertion.Prefix（RFC 0001 §3.1）。
	User user.Info
	// Channel 是通道：console 或 mcp（RFC 0001 §3.2）。
	Channel assertion.Channel
	// Credential 是凭据类别（RFC 0001 §3.2）。
	Credential assertion.CredentialKind
	// RequestID 是下游请求 ID，即断言的 jti（RFC 0001 §6.6）。
	RequestID string
}

// SubjectFromClaims 由 assertion.Verifier 校验通过的声明构造要模拟的主体。
//
// TODO(RFC 0001 §6.6 第 6 步、§10.4)：组与本地已应用的组清单求交集、附加信息只放通道、MCP 客户端、
// 工具标识等低基数的键（RFC 0001 §3.3），按 RFC 定稿文本实现。
type SubjectFromClaims func(c *assertion.Claims) (*Subject, error)

// Module 是 impersonation 代理模块。
type Module interface {
	// Name 返回模块名。
	Name() string
	// Start 维护本模块需要的状态（如公钥集的刷新），直到 ctx 取消。
	Start(ctx context.Context) error
	// Handler 返回 agent 端点上 /k8s/... 的处理器。
	Handler() http.Handler
}

// Noop 是空实现：处理器一律返回 501。
type Noop struct{}

var _ Module = Noop{}

// Name 实现 Module。
func (Noop) Name() string { return Name }

// Start 实现 Module。
//
// TODO(RFC 0001 §7.4；RFC 0002 §6.1)：经 /agent/v1/jwks 刷新断言验签公钥集。
func (Noop) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// Handler 实现 Module。
//
// TODO(RFC 0001 §6.6)：取 assertion.Header，按 r.RequestURI 经 assertion.Target 得请求目标、读完请求体
// 算摘要，交 assertion.Verifier 校验（受众是本集群 ID），通过后删除该头。
// TODO(RFC 0001 §5.1、§9)：拒绝外来的 Impersonate-*；按白名单从空白构造出站请求头；按通道选 console
// 或 mcp 的 ServiceAccount 令牌 impersonate；受限 impersonation 已验证 5；成员集群的回退档取 (b)，
// 不接受 (a1)、(a2)（RFC 0001 §9.4，决定 D-1）。
func (Noop) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not implemented: impersonation proxy (RFC 0001 §9, RFC 0002 §9.5)", http.StatusNotImplemented)
	})
}
