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

package gateway

// 本文件给出五条硬约束（总体设计 4.1；RFC 0001 §5）各自的接口或函数签名。实现按 RFC 0001 定稿文本
// 补上；回归测试的占位在 constraints_test.go，目前全部 Skip。五条同样适用于 MCP 路径：MCP 的
// 工具执行最终落到与控制台相同的 hub 代理与集群代理处理器上，不另写一套转发代码（RFC 0001 §5）。

import (
	"context"
	"net/http"

	"k8s.io/apiserver/pkg/endpoints/request"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// ---------------------------------------------------------------------------------------------
// 硬约束 1：带 Impersonate-* 的请求以 400 拒绝，不转发、不采信（RFC 0001 §5.1 第 2 点，决定 H-3）。
//
// 入站身份类请求头的清单与 IdentityHeaderGuard 在 internal/gateway/filters：身份类请求头只能在那里、
// hub 代理包与 agent 的 impersonation 包里出现，由 golangci-lint 的 forbidigo 与
// hack/verify-identity-headers.sh 检查（RFC 0001 §5.1 第 3 点）。

// ---------------------------------------------------------------------------------------------
// 硬约束 2：被模拟的身份只取自已认证的请求上下文（RFC 0001 §5.2）。
//
// 身份类型 identity.Identity 只能由认证过滤器构造；下面的接口与 authserver.AssertionIssuer
// 只接受 *identity.Identity，不接受字符串形式的用户名或组。

// HubImpersonator 为 /apis 构造到 hub kube-apiserver 的出站传输层：按通道选 console 或 mcp 的
// impersonator 身份，模拟已认证的主体（总体设计 3.4 第 5 步；RFC 0001 §9.1、§9.2）。
//
// TODO(RFC 0001 §9.1、§9.2)：hub 侧两个 impersonator 的令牌来源与受限 impersonation 的规则，按
// RFC 0001 定稿文本实现。被模拟的用户名同成员集群取 (u2)：users 只列占位名，真实用户放进附加信息
// matrspace.com/user 与 Impersonate-Uid（决定 H-7）；附加信息按 RFC 0001 §3.3 的键构造。
type HubImpersonator interface {
	Transport(id *identity.Identity) (http.RoundTripper, error)
}

// ---------------------------------------------------------------------------------------------
// 硬约束 3：授权判定与请求执行必须针对同一个集群（RFC 0001 §5.3）。

// ResolvedCluster 是在过滤器链第 3 步解析一次得到的集群（RFC 0001 §4.2）。此后所有组件只从
// 请求上下文取它，不再读 URL、查询参数或请求体。
type ResolvedCluster struct {
	// Name 是 URL 里的集群名，只作展示与审计。
	Name string
	// ID 是不可变集群 ID：拨号、断言受众都用它（RFC 0001 §5.3 第 2、3 点）。
	ID assertion.ClusterID
}

// ClusterResolver 把 /clusters/{name} 里的集群名解析成（名字, 不可变 ID）。
//
// TODO(RFC 0001 §5.3)：从平台 Cluster 的缓存解析；路径混淆（编码斜杠、..、重复段、大小写变体）在
// 第 3 步的归一化里处理，按 RFC 定稿文本实现。
type ClusterResolver interface {
	Resolve(ctx context.Context, name string) (ResolvedCluster, error)
}

type resolvedClusterKey struct{}

// WithResolvedCluster 把解析结果写入请求上下文。只在过滤器链第 3 步调用。
func WithResolvedCluster(ctx context.Context, c ResolvedCluster) context.Context {
	return context.WithValue(ctx, resolvedClusterKey{}, c)
}

// ResolvedClusterFrom 取出请求上下文里的解析结果；没有经过第 3 步时返回 false。
func ResolvedClusterFrom(ctx context.Context) (ResolvedCluster, bool) {
	c, ok := ctx.Value(resolvedClusterKey{}).(ResolvedCluster)
	return c, ok && c.ID != ""
}

// ---------------------------------------------------------------------------------------------
// 硬约束 4：/query 的访问检查使用断言里的身份、针对数据所在的同一个集群逐项进行（RFC 0001 §5.4）。
//
// 判定点在数据所在集群的 agent（RFC 0001 §11.2），接口是 internal/agent/query 的 AccessChecker；
// 网关不引用 agent 的包（.golangci.yml 的 depguard）。单集群模式下网关进程内也用 agent 的同一份实现，
// 组装放在 cmd/matr-apiserver（RFC 0002 §13.1）。网关一侧的责任是：断言里的身份取自
// identity.Identity（硬约束 2），断言受众与拨号目标都取自 ResolvedCluster（硬约束 3）。

// ---------------------------------------------------------------------------------------------
// 硬约束 5：同源下不得返回可被浏览器当作页面或脚本执行的、来自工作负载或扩展后端的内容（RFC 0001 §5.5）。

// ProxySubresourcePolicy 是过滤器链第 10 步里凭据类别规则的前半（RFC 0001 §4.2、§5.5 第 1 点）。
//
// TODO(RFC 0001 §5.5 第 1 点)：凭据类别为 session、资源为 pods、services、nodes 且子资源为 proxy 时
// 拒绝（403）；判定用归一化之后的请求信息，不用字符串匹配路径。
type ProxySubresourcePolicy interface {
	Check(cred assertion.CredentialKind, info *request.RequestInfo) error
}

// UntrustedResponseFilter 包装响应字节来自 hub 之外的路径（/clusters/*、/ext/*；按 RFC 0001 §5.5
// 第 2 点另含 /query/* 与跨集群搜索，决定 H-3），由网关覆盖写入 X-Content-Type-Options: nosniff 与
// Content-Security-Policy: sandbox; default-src 'none'。
//
// TODO(RFC 0001 §5.5 第 2、3 点)：Content-Type 白名单之外的响应按附件下发；/query 的响应由网关按自
// 己的 schema 重新序列化（决定 H-3）。
// TODO(RFC 0001 §5.5 第 4 点)：删除代理响应里的 Set-Cookie；重定向只允许指向同一类路径之内
// （决定 H-3，总体设计 4.1 硬约束第 5 条）。
// TODO(RFC 0001 §5.5 第 5 点；总体设计 4.8)：cookie 鉴权的 WebSocket / SSE 升级校验 Origin。
type UntrustedResponseFilter interface {
	Wrap(next http.Handler) http.Handler
}
