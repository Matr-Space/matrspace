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

import (
	"encoding/json"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/assertion"
)

// 下面几个接口是各类路径的处理器（RFC 0001 §4.2 第 12 步“分类处理器”）。脚手架里它们都没有实现，
// 路由对未提供的处理器返回 501。

// HubProxy 处理 /apis/<组>/...：hub 上的平台资源，经网关的 impersonation 访问 hub apiserver。
//
// TODO(RFC 0001 §4.1)：只代理白名单内的 API 组；Cluster API 一侧按资源逐个列出（RFC 0004 §21）。
// TODO(RFC 0001 §9.2)：经 HubImpersonator（硬约束 2）构造出站请求。
type HubProxy interface{ http.Handler }

// ClusterProxy 处理 /clusters/{name}/...：成员集群的 Kubernetes API，签发断言并经隧道转给 agent。
//
// TODO(RFC 0001 §5.3、§6.6；RFC 0002 §9.1)：从上下文取 ResolvedCluster（硬约束 3），按集群 ID 拨号，
// 每个下游请求签发一枚新断言；响应经 UntrustedResponseFilter（硬约束 5）。
type ClusterProxy interface{ http.Handler }

// QueryHandler 处理 /query/...：分页、搜索、过滤视图，转给数据所在集群的 agent。
//
// TODO(RFC 0001 §11.2；RFC 0002 §10.3)：网关只做认证、签发断言与转发，访问检查在 agent（硬约束 4）；
// 跨集群搜索并发扇出（RFC 0001 §11.1）。
type QueryHandler interface{ http.Handler }

// ExtensionProxy 处理 /ext/{extension}/...：扩展 API。
//
// TODO(RFC 0001 §11.4；RFC 0003 §8)：按路由的权限点向 hub apiserver 做访问检查，后端只能是 hub 上
// 本扩展命名空间内的 Service；响应经 UntrustedResponseFilter（硬约束 5）。扩展框架后端在阶段二交付。
type ExtensionProxy interface{ http.Handler }

// ObservabilityProxy 处理 /ext/-/observability/...：可观测访问代理。
//
// TODO(RFC 0001 §11.3；总体设计 4.1“可观测访问代理”)：阶段一只做指标、只对平台管理员与集群管理员
// 开放、只调用网关内置的固定查询；租户隔离的白名单重写在阶段二。
type ObservabilityProxy interface{ http.Handler }

// MCPHandler 处理 /mcp：MCP 端点，通道为 mcp。
//
// TODO(总体设计 4.9 A；RFC 0001 §12)：按 MCP 2026-07-28 规范的无状态模型实现（官方 Go SDK，脚手架阶
// 段不引入）；工具层按决定 E-1 取接法 B：只复用 kubernetes-mcp-server 的工具实现与 pkg/kubernetes，
// MCP 服务端、工具注册、确认与 tools/list 裁剪由网关基于官方 Go SDK 实现（总体设计 4.9 A）。
type MCPHandler interface{ http.Handler }

// Handlers 是网关各类路径的处理器。为 nil 的一律返回 501。接口类型的字段为 nil 时，转成 http.Handler
// 仍是 nil，所以路由能区分“未提供”。
//
// 一个字段对应一个子系统，由 cmd/matr-apiserver 里该子系统的 wire_*.go 填上；子系统要的路径都已在
// Routes 里挂好，接上处理器不用改本文件（v0.3.0 计划 K55）。
type Handlers struct {
	APIs          HubProxy
	Clusters      ClusterProxy
	Query         QueryHandler
	Extensions    ExtensionProxy
	Observability ObservabilityProxy
	MCP           MCPHandler

	// FilterViews 处理过滤视图 /query/v1/filters/...：只列出调用者看得到的命名空间与企业空间
	// （RFC 0001 §4.1、§11.2）。
	FilterViews http.Handler
	// ProtectedResource 处理 /.well-known/oauth-protected-resource[/mcp]：MCP 端点的资源服务器元数据
	// （RFC 9728；RFC 0001 §4.1）。
	ProtectedResource http.Handler

	// AuthServer 处理 /login、/logout、/oauth/userinfo，以及 /oauth/... 与 /.well-known/... 下没有单独
	// 挂载的路径（internal/authserver）。
	AuthServer http.Handler
	// OAuth 处理 OAuth 2.1 授权服务器的端点 /oauth/{authorize,token,revoke,jwks} 与发现文档
	// /.well-known/{oauth-authorization-server,openid-configuration}（RFC 0001 §4.1、§6.4、§8.2）。
	OAuth http.Handler
	// Reauth 处理高危写操作的重新认证 /oauth/reauth（RFC 0001 §6.10）。
	Reauth http.Handler
	// PersonalTokens 处理个人访问令牌的签发、列出与撤销 /oauth/tokens/personal[/<名>]（RFC 0001 §6.3）。
	PersonalTokens http.Handler
	// IngressCA 处理 /.well-known/matrspace/ingress-ca.crt：hub 入口的信任锚（PEM），生成 kubeconfig
	// 时用（RFC 0002 §4.3）。
	IngressCA http.Handler

	// Machine 处理机器端点 /agent/v1/...、/host/v1/...（RFC 0002 §5.1、§11.6）。
	Machine http.Handler
	// Registration 处理 /registration/v1/...（RFC 0002 §5.1）。
	Registration http.Handler
	// Ops 处理 /ops/v1/...（RFC 0002 §14）。
	Ops http.Handler
	// Plugins 处理 /plugins/<扩展名>/<digest>/...（RFC 0003 §9.5）。
	Plugins http.Handler
	// Console 处理其余路径：控制台自身的页面与静态资源（internal/gateway/console）。控制台只占
	// console.Prefix（/console/）这一个前缀，只在这个前缀里回退到 index.html；根路径重定向过去，
	// 其余未匹配的路径一律 404。
	Console http.Handler
}

// clustersPattern 是 /clusters/{name}/... 的模式；{name} 只在过滤器链第 3 步解析一次（硬约束 3）。
const clustersPattern = "/clusters/{name}/"

// Route 是 URL 空间里的一个挂载点（RFC 0001 §4.1）。
type Route struct {
	// Pattern 是 net/http.ServeMux 的模式。
	Pattern string
	// Channel 是这类路径的通道；机器端点、授权服务器等不属于任何通道（RFC 0001 §3.2）。
	Channel assertion.Channel
	// Ref 是设计依据，出现在 501 的响应里。
	Ref string

	handler func(Handlers) http.Handler
	// bare 为真时，去掉结尾斜杠的路径（例如 /clusters/{name}）也挂同一个处理器；否则 ServeMux 把它
	// 重定向到带斜杠的路径。
	bare bool
}

// Routes 是网关的挂载表：业务端口上的全部路径（总体设计 4.1；RFC 0001 §4.1）。顺序只影响阅读，
// 匹配按 ServeMux 的规则，更具体的模式优先：/ext/-/observability/ 优先于 /ext/，/oauth/token 优先于
// /oauth/。
//
// 后续子系统要的路径（v0.3.0 计划 §3.5 的端点表）都先挂在这里，处理器为 nil 时回 501；子系统在
// cmd/matr-apiserver 的 wire_*.go 里填上 Handlers 的字段即可，不改这张表。/oauth/ 与 /.well-known/
// 下没有单独挂载的路径仍交给 AuthServer（RFC 0001 §4.1 表里 /oauth/direct/、/oauth/ext/ 等）。
//
// 业务端口上没有 /healthz 与 /readyz：它们不在 RFC 0001 §4.1 的 URL 表里，探针走单独的健康检查
// 端口（internal/health，8081）。/api 也不在表里：hub 的核心资源不经网关暴露，它落到控制台（404）。
//
// TODO(RFC 0001 §4.1)：只在 hub 集群内可达的内部监听端口（扩展回调、令牌交换）与 peer 端口（副本间
// 转发隧道流量，包装层自建的 peer 链路，RFC 0002 §9.3，决定 B-2）不在这张表里，各自另起监听。
var Routes = []Route{
	// console 通道：hub 平台资源、成员集群、查询与扩展。
	{Pattern: "/apis/", Channel: assertion.ChannelConsole, Ref: "RFC 0001 §4.1, §9.2", handler: func(h Handlers) http.Handler { return h.APIs }},
	{Pattern: clustersPattern, Channel: assertion.ChannelConsole, Ref: "RFC 0001 §5.3, §6.6; RFC 0002 §9", handler: func(h Handlers) http.Handler { return h.Clusters }, bare: true},
	{Pattern: "/query/", Channel: assertion.ChannelConsole, Ref: "RFC 0001 §5.4, §11.2; RFC 0002 §10", handler: func(h Handlers) http.Handler { return h.Query }},
	{Pattern: "/query/v1/filters/", Channel: assertion.ChannelConsole, Ref: "RFC 0001 §4.1, §11.2", handler: func(h Handlers) http.Handler { return h.FilterViews }, bare: true},
	{Pattern: "/ext/", Channel: assertion.ChannelConsole, Ref: "RFC 0001 §11.4; RFC 0003 §8", handler: func(h Handlers) http.Handler { return h.Extensions }},
	{Pattern: "/ext/-/observability/", Channel: assertion.ChannelConsole, Ref: "RFC 0001 §11.3", handler: func(h Handlers) http.Handler { return h.Observability }},

	// mcp 通道与它的资源服务器元数据。
	{Pattern: "/mcp", Channel: assertion.ChannelMCP, Ref: "design 4.9 A; RFC 0001 §12", handler: func(h Handlers) http.Handler { return h.MCP }},
	{Pattern: "/.well-known/oauth-protected-resource/", Ref: "RFC 0001 §4.1, §6.4", handler: func(h Handlers) http.Handler { return h.ProtectedResource }, bare: true},

	// 授权服务器与登录界面：不属于任何通道。
	{Pattern: "/login", Ref: "RFC 0001 §4.1, §6.2", handler: func(h Handlers) http.Handler { return h.AuthServer }},
	{Pattern: "/logout", Ref: "RFC 0001 §4.1, §6.2", handler: func(h Handlers) http.Handler { return h.AuthServer }},
	{Pattern: "/oauth/userinfo", Ref: "RFC 0001 §4.1", handler: func(h Handlers) http.Handler { return h.AuthServer }},
	{Pattern: "/oauth/", Ref: "RFC 0001 §4.1, §6", handler: func(h Handlers) http.Handler { return h.AuthServer }},
	{Pattern: "/.well-known/", Ref: "RFC 0001 §4.1", handler: func(h Handlers) http.Handler { return h.AuthServer }},
	{Pattern: "/oauth/authorize", Ref: "RFC 0001 §4.1, §6.4", handler: func(h Handlers) http.Handler { return h.OAuth }},
	{Pattern: "/oauth/token", Ref: "RFC 0001 §4.1, §6.4", handler: func(h Handlers) http.Handler { return h.OAuth }},
	{Pattern: "/oauth/revoke", Ref: "RFC 0001 §4.1, §8.3", handler: func(h Handlers) http.Handler { return h.OAuth }},
	{Pattern: "/oauth/jwks", Ref: "RFC 0001 §4.1, §7.3", handler: func(h Handlers) http.Handler { return h.OAuth }},
	{Pattern: "/.well-known/oauth-authorization-server", Ref: "RFC 0001 §4.1", handler: func(h Handlers) http.Handler { return h.OAuth }},
	{Pattern: "/.well-known/openid-configuration", Ref: "RFC 0001 §4.1", handler: func(h Handlers) http.Handler { return h.OAuth }},
	{Pattern: "/oauth/reauth", Ref: "RFC 0001 §4.1, §6.10", handler: func(h Handlers) http.Handler { return h.Reauth }},
	{Pattern: "/oauth/tokens/personal/", Ref: "RFC 0001 §6.3", handler: func(h Handlers) http.Handler { return h.PersonalTokens }, bare: true},
	{Pattern: "/.well-known/matrspace/ingress-ca.crt", Ref: "RFC 0002 §4.3", handler: func(h Handlers) http.Handler { return h.IngressCA }},

	// 机器端点与平台自身的端点：不属于任何通道。
	{Pattern: "/agent/v1/", Ref: "RFC 0002 §5.1, §6.1", handler: func(h Handlers) http.Handler { return h.Machine }},
	{Pattern: "/host/v1/", Ref: "RFC 0002 §11.5, §11.6", handler: func(h Handlers) http.Handler { return h.Machine }},
	{Pattern: "/registration/v1/", Ref: "RFC 0002 §5.1", handler: func(h Handlers) http.Handler { return h.Registration }},
	{Pattern: "/ops/v1/", Ref: "RFC 0002 §14", handler: func(h Handlers) http.Handler { return h.Ops }},
	{Pattern: "/plugins/", Ref: "RFC 0003 §9.5", handler: func(h Handlers) http.Handler { return h.Plugins }},

	// 其余路径：控制台。
	{Pattern: "/", Ref: "design 4.8; RFC 0001 §4.1", handler: func(h Handlers) http.Handler { return h.Console }},
}

// NewRouter 按 Routes 返回网关的根处理器。没有提供处理器的路径返回 501。
//
// TODO(RFC 0001 §4.2)：过滤器链（崩溃恢复与请求 ID、硬约束 1 的身份头检查、路径归一化与集群解析、
// 请求信息解析、超时与优雅关闭、认证失败限速、认证、审计、限流、凭据类别规则、组展开）挂在路由
// 之前；复用 k8s.io/apiserver 的过滤器经 internal/gateway/filters 一层适配（RFC 0001 §4.3）。
func NewRouter(h Handlers) http.Handler {
	mux := http.NewServeMux()
	for _, r := range Routes {
		handler := r.handler(h)
		if handler == nil {
			handler = notImplemented(r.Pattern, r.Ref)
		}
		mux.Handle(r.Pattern, handler)
		if r.bare {
			mux.Handle(strings.TrimSuffix(r.Pattern, "/"), handler)
		}
	}
	return mux
}

// notImplemented 返回 501，响应体是 Kubernetes 的 Status，kubectl 能直接显示。501 按 RFC 9111 §4.2.2
// 可以被启发式缓存，所以带 no-store（与 authserver 的 writeStatus 相同）：发现文档、令牌端点等的 501
// 不能在接上处理器之后还留在缓存里。
func notImplemented(pattern, ref string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		status := metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Message:  "not implemented: " + pattern + " (" + ref + ")",
			Reason:   "NotImplemented",
			Code:     http.StatusNotImplemented,
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(status)
	})
}
