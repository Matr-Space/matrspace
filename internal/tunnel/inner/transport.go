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

package inner

import (
	"net/http"
	"net/url"

	"matrspace.com/matrspace/internal/assertion"
)

// AgentTransport 是远端隧道下到集群 agent 端点的传输层，按结构满足 clusterproxy.AgentTransport（长连接
// 规格 §3.4，集成计划 §3.3，决定 K-9）：
//
//	BaseURL(id)             https://<id>.agent.matrspace.invalid
//	RoundTripper(id)        内层 TLS 上按集群复用的 HTTP/2（Pool.Transport）
//	UpgradeRoundTripper(id) 每个请求新拨一条、ALPN 只给 http/1.1、不复用（Pool.FreshTransport）
//
// 它是具体类型而不是本包定义的接口，所以 internal/tunnel 不引用 internal/gateway；
// cmd/matr-apiserver/transports.go 按集群 ID 在它与本地实现之间选择（hub 自己的 ID 走本地）。
type AgentTransport struct {
	pool *Pool
}

// NewAgentTransport 返回 p 之上的 AgentTransport。
func NewAgentTransport(p *Pool) *AgentTransport { return &AgentTransport{pool: p} }

// BaseURL 返回出站请求的 scheme 与 host（不含路径）。两个传输层只放行指向这个地址的请求。
func (t *AgentTransport) BaseURL(id assertion.ClusterID) *url.URL {
	return &url.URL{Scheme: "https", Host: AgentHost(id)}
}

// RoundTripper 返回普通请求的传输层。
func (t *AgentTransport) RoundTripper(id assertion.ClusterID) http.RoundTripper {
	return t.pool.Transport(id)
}

// UpgradeRoundTripper 返回升级请求的传输层。
func (t *AgentTransport) UpgradeRoundTripper(id assertion.ClusterID) http.RoundTripper {
	return t.pool.FreshTransport(id)
}
