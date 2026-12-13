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

package tunnel

import (
	"context"
	"errors"
	"net"
	"net/http"

	"matrspace.com/matrspace/internal/assertion"
)

// ClusterID 是平台分配的不可变集群 ID，定义在网关与 agent 共用的契约包 internal/assertion
// （RFC 0002 §4.1）。总体设计 4.4 写的是“按集群的不可变 ID（不是集群名）返回一个拨号函数”，
// 所以接口按 ID 拨号。
type ClusterID = assertion.ClusterID

// 拨号的三类错误（RFC 0002 §9.1）。调用方据此决定返回码。
var (
	// ErrNoSession 表示该集群当前没有隧道会话；调用方返回 503 并带 Retry-After（RFC 0002 §9.6）。
	ErrNoSession = errors.New("tunnel: no session for cluster")
	// ErrDialFailed 表示会话存在但经它拨号失败；调用方返回 502。
	ErrDialFailed = errors.New("tunnel: dial through session failed")
	// ErrSessionLost 表示已返回的连接所属的会话断开；进行中的请求中止，调用方返回 503（RFC 0002 §9.7）。
	ErrSessionLost = errors.New("tunnel: session lost")
)

// Dialer 按集群 ID 拨到该集群 agent 的端点。
//
// impersonation 转发、/query 与 MCP 端点只依赖这个接口与 SessionRegistry（总体设计 4.4；
// RFC 0002 §9.1）。隧道会话的集群身份只来自 agent 的 mTLS 客户端证书，拒绝自报标识与重复登记
// （总体设计 4.4“agent 在 hub 侧的权限契约”）。
type Dialer interface {
	// Dial 返回到该集群 agent 端点的一条字节流。调用方在它之上建立内层 TLS（RFC 0002 §9.5），
	// 隧道服务端与副本间转发因此看不到断言明文。会话断开时，已返回的连接被关闭，读写返回
	// ErrSessionLost。
	Dial(ctx context.Context, id ClusterID) (net.Conn, error)
}

// DialFunc 让普通函数满足 Dialer。总体设计 4.4 的“返回一个拨号函数”即此形态。
type DialFunc func(ctx context.Context, id ClusterID) (net.Conn, error)

// Dial 调用 f。
func (f DialFunc) Dial(ctx context.Context, id ClusterID) (net.Conn, error) { return f(ctx, id) }

// SessionEventType 是会话事件的类型。
type SessionEventType string

const (
	// SessionConnected 表示会话建立。
	SessionConnected SessionEventType = "Connected"
	// SessionDisconnected 表示会话断开。
	SessionDisconnected SessionEventType = "Disconnected"
)

// SessionEvent 是一个集群的会话建立或断开。
type SessionEvent struct {
	Cluster ClusterID
	Type    SessionEventType
}

// SessionRegistry 记录哪些集群在哪个网关副本上有会话。它由网关自己维护，不依赖隧道库提供
// 查询（RFC 0002 §9.1）。
//
// 多副本时，远端隧道（internal/tunnel/remote）经包装层自建的 peer 链路订阅别的副本的登记表：先全量，
// 再逐条增减，链路断开时清掉该副本的登记（RFC 0002 §9.3，决定 B-2；peering 在 v0.3.0 默认不启用）。
type SessionRegistry interface {
	// Connected 报告该集群当前是否有会话（本副本或 peer 上）。
	Connected(id ClusterID) bool
	// Watch 在该集群的会话建立或断开时通知，连接池据此淘汰旧连接。ctx 取消后通道关闭。
	Watch(ctx context.Context, id ClusterID) <-chan SessionEvent
}

// Tunnel 是网关侧隧道的全部能力：拨号与会话登记。
//
// 三种实现（RFC 0002 §9.1）：
//
//   - (a) 内嵌 rancher/remotedialer（按决定 B-1 采用）：internal/tunnel/remote 的 Server，只用库的会话层，
//     WebSocket、心跳、会话表与 peering 由包装层做（RFC 0002 §9.2、§9.3）；
//   - (b) 独立部署 apiserver-network-proxy，网关只导入 konnectivity-client（决定 B-1 未采用，不引入）；
//   - 本地实现：单集群模式下 hub 自己这个集群，返回进程内的连接（RFC 0002 §13.1），
//     在 internal/tunnel/local。
//
// tunneltest 包另有供测试注入故障的内存实现。
//
// 远端隧道是两层 TLS（RFC 0002 §9.5）：外层由 agent 证书定会话的集群身份（remote.Server 只从这张客户端
// 证书取集群 ID，不看 agent 自报的标识）；内层是网关到 agent 的端到端加密（internal/tunnel/inner：网关
// 以 matr:gateway 证书作客户端、核对 agent 证书的集群 ID），隧道服务端与副本间转发只搬运密文。
type Tunnel interface {
	Dialer
	SessionRegistry
}

// Connector 是隧道的 agent 一侧：拨向 hub 建立会话，并在会话的入站流上用 h 提供 agent 端点
// （internal/agent/endpoint 的 /k8s、/query、/healthz）。Serve 一直运行到 ctx 取消或会话无法恢复；
// 断线重连由实现负责。
//
// 两种实现：
//
//   - 远端隧道（internal/tunnel/remote 的 Connector，决定 B-1 取 (a)）：拨向 hub，外层以 agent 证书认证会话，
//     拨入的流先由内层 TLS 终结（agent 证书作服务端证书，只接受网关中间 CA 签发的 matr:gateway 客户端证书，
//     RFC 0002 §9.5），再交给 h；断开后按退避重连（RFC 0002 §9.7）。
//   - 本地实现（internal/tunnel/local）把 h 直接接到进程内的网关拨号器，用于单集群模式。
type Connector interface {
	Serve(ctx context.Context, h http.Handler) error
}
