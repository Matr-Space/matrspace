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

// Package filters 放网关过滤器链（RFC 0001 §4.2）里本平台自己的过滤器，以及复用 k8s.io/apiserver
// 过滤器的适配层（RFC 0001 §4.3）。
//
// 身份类请求头（Impersonate-*、X-Remote-*）只允许在三个包里出现：本包（入站检查）、将来的
// internal/gateway/hubproxy 与 internal/agent/impersonation（出站构造）。其余包里出现这些字面量、
// client-go 的 impersonation 传输层或 apimachinery 的可升级代理处理器，由 .golangci.yml 的 forbidigo
// 与 hack/verify-identity-headers.sh 作为 CI 门禁拦下（RFC 0001 §5.1 第 3 点）。
//
// 设计依据：总体设计 4.1 五条硬约束的第 1 条；RFC 0001 §4.2（过滤器链）、§5.1（带 Impersonate-* 的
// 请求以 400 拒绝，其余身份类头丢弃）。
package filters

import (
	"net/http"

	authenticationv1 "k8s.io/api/authentication/v1"
	auditinternal "k8s.io/apiserver/pkg/apis/audit"

	"matrspace.com/matrspace/internal/assertion"
)

// InboundIdentityHeaders 是入口过滤器要检查的精确请求头名（RFC 0001 §5.1 第 1 点）。Impersonate-*
// 取 k8s.io/api/authentication/v1 的常量，Audit-ID 取 k8s.io/apiserver 审计的常量；X-Remote-* 是
// kube-apiserver 请求头认证的默认头名，没有现成的常量。名字不一定是 net/http 的规范形式（Audit-ID
// 的规范形式是 Audit-Id），检查时一律先做 http.CanonicalHeaderKey。
var InboundIdentityHeaders = []string{
	authenticationv1.ImpersonateUserHeader,
	authenticationv1.ImpersonateGroupHeader,
	authenticationv1.ImpersonateUIDHeader,
	"X-Remote-User",
	"X-Remote-Group",
	assertion.Header,            // 平台内部用的断言头（RFC 0002 §9.5）
	auditinternal.HeaderAuditID, // 只用网关自己生成的值（RFC 0001 §3.3、§4.2 第 1 步）
	"Matr-Reauth",               // 重新认证凭据头（RFC 0001 §6.10，决定 H-7）：第 2 步把值移进请求上下文供第 10 步核对，不转发
}

// InboundIdentityHeaderPrefixes 是入口过滤器要检查的请求头前缀（RFC 0001 §5.1 第 1 点）。
var InboundIdentityHeaderPrefixes = []string{
	authenticationv1.ImpersonateUserExtraHeaderPrefix,
	"X-Remote-Extra-",
}

// IdentityHeaderGuard 是过滤器链第 2 步（RFC 0001 §4.2），在认证之前运行。
//
// 带 Impersonate-*（含 Impersonate-Extra-*）的请求以 400 拒绝，不转发、不采信（RFC 0001 §5.1 第 2 点，
// 决定 H-3）；重新认证凭据头先把值移进请求上下文再删除（RFC 0001 §5.1 第 1 点、§6.10）；其余几种头
// 静默丢弃。
// TODO(RFC 0001 §5.1 第 1 点)：表驱动覆盖大小写变体、HTTP/1.1 与 HTTP/2、同名头重复、经 Connection
// 声明为逐跳头、走私类畸形请求。
type IdentityHeaderGuard interface {
	// Guard 检查并原地删除要静默丢弃的请求头；返回错误表示以 400 拒绝该请求。
	Guard(r *http.Request) error
}
