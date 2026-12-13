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

// Package remote 是远端隧道（RFC 0002 §9.2 (a)，决定 B-1、B-2；多集群规格 MC-07）：内嵌
// rancher/remotedialer v0.6.2，只用它的会话层。WebSocket 的升级与拨号、ping/pong 处理函数、写超时、会话表
// 与 peering 都由本包做，移植自验证 3 原型的第二版（spike/03-tunnel 的 rdtunnel）。
//
// 网关一侧（Server，实现 tunnel.Tunnel）：
//
//   - /agent/v1/tunnel 与拉取共用网关同一个 TLS 监听（监听只索取客户端证书，机器面认证中间件核对它，
//     多集群规格 MC-06）；会话的集群身份只取自这张客户端证书（Options.Authenticate 从请求上下文取），
//     不看 agent 自报的任何标识，库的 peer 认证头在公共端口上也没有意义；
//   - 同一个集群 ID 已有活着的会话（本副本或 peer 上）时一律拒绝新连接，409 {"reason":"DuplicateSession"}，
//     记 Warning 日志与 matr_tunnel_sessions_rejected_total{reason="duplicate"}；旧会话 60 秒没有心跳则
//     视为已死，关闭它、接受新的（RFC 0002 §9.3）。两个副本在会话登记经 peer 链路互通之前各自接受了同一个
//     集群时，登记互通后两边都记日志，副本名大的一方关掉自己的会话（closed{reason="duplicate"}，peer.go 的
//     peerClaims）；
//   - Dial 只拨固定伪地址 PseudoAddr，拿到的字节流交给 internal/tunnel/inner 做内层 TLS；会话断开时，经它
//     拨出的连接读写报 tunnel.ErrSessionLost（与本地实现 internal/tunnel/local 的契约相同）；
//   - peering（peer.go）：副本之间双向 TLS 的 WebSocket 链路，会话登记经链路订阅；v0.3.0 默认不启用。
//
// agent 一侧（Connector，实现 tunnel.Connector）：拨 WebSocket、只放行 PseudoAddr，拨入的流接到内层 TLS
// 服务；断开后按退避重连（RFC 0002 §9.7）。ConnectedSince（hub 时钟）供 ClusterReport.status.tunnel；
// OnConnect 在每次会话开始处理消息之前调用，agent 在这里关上隧道请求的门、刷新信任包之后再打开（§9.7）。
// 内层服务停了时 Serve 关掉会话并返回错误。
//
// 上游的三处数据竞争（总体设计 4.4 引用的 #269、#254，以及验证 3 发现的 ping/pong 处理函数写超时竞争）
// 都在本包规避，回归用例（*_test.go）在 CI 里以 -race -count=3 运行（mk/tunnel.mk）；只用上游库与标准库的
// 复现用例默认跳过，设 MATR_TUNNEL_UPSTREAM_REPRO=1 才跑，用来核对换版本时它们是否还在。
//
// 包装层绕不开的库内缺陷改在库里：go.mod 用 replace 接入 third_party/remotedialer（v0.6.2 加补丁，RFC 0002
// §9.2 的补丁分支备选；补丁与换版本的步骤见那里的 MATRSPACE.md）。补丁 1 修正反压：上游的接收方缓冲越过
// 2 MiB 时连自己的写也停住，双向流（exec、attach、端口转发）会永久停住；回归用例是 backpressure_test.go。
//
// 每条 WebSocket（agent 会话两端、peer 链路两端）都设读上限 maxTunnelMessage：库把一条消息整条读进内存
// （SyncConnections 的 io.ReadAll、Data 整条拷进流的接收缓冲），没有上限时持有有效证书的 agent 一帧就能
// 让网关分配任意多的内存。本端发出的 Data 消息由 trackedConn 按 maxWriteChunk 切分，远在上限之下。
package remote
