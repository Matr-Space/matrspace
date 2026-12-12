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

// Package inner 是远端隧道之上的内层 TLS（RFC 0002 §9.5；多集群规格 MC-07；决定 K-9、K-83）：网关以
// matr:gateway 隧道客户端证书作客户端，agent 以自己的 agent 证书作服务端，TLS 跑在 tunnel.Dialer 给出的
// 字节流上。隧道服务端与副本之间的转发因此只搬运密文，看不到断言明文（总体设计 4.2）。
//
// 网关一侧：
//
//   - Pool 为每个集群 ID 保留一个独立的 http.Transport（HTTP/2，按集群复用连接），连接从不跨集群复用；
//     会话断开（tunnel.SessionRegistry.Watch）时丢弃该集群的连接（RFC 0002 §9.1）。
//   - FreshTransport 给升级请求（exec、attach、端口转发）用：每个请求新拨一条隧道流、单独握手，ALPN 只给
//     http/1.1、不复用（HTTP/2 上没有 HTTP/1.1 式的升级，决定 K-83）。
//   - 握手时网关自己核对 agent 证书（VerifyPeer）：只经 agent 中间 CA 链到平台根，叶子的 AuthorityKeyId
//     对上该中间 CA，用途含服务端认证，唯一的 URI 主体备用名恰为 matr:agent:<目标集群 ID>。Go 的主机名
//     校验不认 URI 主体备用名，所以关掉内建校验（InsecureSkipVerify）改在 VerifyConnection 里做。拨号器
//     把发往集群 A 的请求交给了 B 的会话时（硬约束 3 的故障注入，RFC 0001 §5.3），握手在这里失败。
//   - AgentTransport 在 Pool 之上满足 clusterproxy.AgentTransport（长连接规格 §3.4，集成计划 §3.3）。它是
//     具体类型、按结构满足接口，所以本包不引用 internal/gateway。
//   - Prober 每 30 秒经内层 TLS 探测本副本上每个会话的 /healthz，连续 3 次失败关闭该会话（RFC 0002 §9.7）。
//
// agent 一侧：
//
//   - ServerConfig 是内层 TLS 的服务端配置：每次握手取当前 agent 证书（续期后新连接即用新证书），要求
//     客户端证书并自己核对：只经信任包里的网关中间 CA 链到平台根，用途含客户端认证，URI 主体备用名恰为
//     matr:gateway；时间取 hub 时钟（RFC 0002 §4.4）。agent 证书、主机证书、别的 CA 签发的证书都被拒绝。
//   - NewServer 在内层 TLS 上同时提供 HTTP/2 与 HTTP/1.1（升级请求走后者）；PipeListener 把隧道拨入的
//     进程内连接交给它，agent 不监听任何网络端口。
//   - ProbeTracker 记最后一次收到网关经隧道的 /healthz 探测的时刻，供 ClusterReport.status.tunnel 上报
//     （决定 K-72）。
//
// 本包只依赖 internal/tunnel 的拨号与会话登记接口和 internal/pki 的身份格式，网关与 agent 两侧共用。
package inner
