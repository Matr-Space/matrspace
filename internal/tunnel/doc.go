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

// Package tunnel 定义隧道的拨号接口与实现。网关的 impersonation 转发、/query 与
// MCP 端点只依赖拨号接口，按不可变的集群 ID 拨号。
//
// 设计依据：总体设计 3.3 连接 (3)、4.4；RFC 0002 第 9 节。
//
// 实现（RFC 0002 §9.1）：
//
//   - internal/tunnel/remote：远端隧道，按决定 B-1 取 (a)，内嵌 remotedialer v0.6.2，只用它的会话层；WebSocket
//     的升级与拨号、ping/pong 处理函数、写超时、会话表与 peering 都由包装层做（RFC 0002 §9.2、§9.3，决定 B-2）。
//     网关一侧的 remote.Server 实现 Tunnel，agent 一侧的 remote.Connector 实现 Connector。
//   - internal/tunnel/inner：远端隧道之上的内层 TLS（RFC 0002 §9.5）：网关以 matr:gateway 证书作客户端、核对
//     agent 证书的 URI 主体备用名等于目标集群 ID；inner.AgentTransport 是网关集群代理用的传输层（普通请求按
//     集群复用 HTTP/2，升级请求每个新拨一条 HTTP/1.1，决定 K-9、K-83）。
//   - internal/tunnel/local：单集群模式下 hub 自己这个集群的进程内实现（RFC 0002 §13.1）。
//   - internal/tunnel/tunneltest：只用于测试的内存实现，供注入故障。
//
// 本包与这些实现包的产品代码不引用 internal/gateway、internal/agent、internal/authserver 与 internal/controllers：
// 网关与 agent 两侧共用它们（集成计划 §3.3、决定 K-7 的依赖方向；remote 包的 TestImportDirection 检查）。
package tunnel
