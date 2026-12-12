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

// Package longconn 是网关的长连接运行时（RFC 0001 §6.9；RFC 0002 §9.6、§9.7；长连接规格 W3）：
// exec、attach、端口转发（升级）与 watch、跟随的日志（流）在网关里的登记、寿命、空闲与收回。
//
// 组成：
//
//   - Registry（registry.go）：长连接登记表。Admit 按（用户, 凭据, 组集合哈希）登记一条连接，每集群
//     并发不超过上限（RFC 0002 §9.6 的 128；决定 K-87 只计长连接），返回一个到最长寿命即取消、取消时
//     带原因的上下文。登出、用户禁用、组变化、删 PAT 时由组装代码先更新各自的状态、再调 CloseSession、
//     CloseUser、CloseGroupsChanged、CloseCredential（都经 CloseWhere）关闭受影响的连接（决定 K-11），
//     进程退出前 CloseAll(ErrShutdown)。认证与 Admit 之间落下的撤销由 Options.Revalidate 兜住：Admit
//     先进表再核对一次撤销状态，撤销要么被核对看到，要么扫表时已能关到这条连接。
//   - 取消原因与关闭码（causes.go）：每个原因对应一个 WebSocket 关闭码（4001–4004、1001，长连接
//     规格 §5），客户端据此区分“到期”“空闲”“被撤销”“集群断开”“网关退出”。
//   - 劫持包装（conn.go）：升级请求的 ResponseWriter 包装。ReverseProxy 劫持客户端连接之后，经包装的
//     连接做三件事：按客户端方向的 WebSocket 数据帧计空闲（决定 K-84），取消时在服务端方向的帧边界上
//     补一个关闭帧再断开，隧道会话断开时以 ErrTunnelLost 取消（TunnelConn）。
//   - 帧扫描器（wsframe.go）：被动解析 RFC 6455 §5.2 的帧头，从不修改字节。解析不了的流退化为按字节计
//     活动、不注入关闭帧——扫描器的缺陷最多让空闲判定变宽，不会伤到会话。
//   - 响应体截止（body.go）：watch 与跟随的日志到期时正常结束响应体（分块编码的终止块），而不是中止
//     连接（决定 K-86）。
//   - 指标（metrics.go）：注册到 controller-runtime 的 metrics.Registry，与 internal/health 的 /metrics
//     同一处；标签只有 kind 与 reason，不带集群与用户。
//
// 本包只提供运行时，不接线：集群代理（/clusters）、hub 代理（/apis 的 watch）、MCP 的
// subscriptions/listen 与组装代码（cmd/matr-apiserver/wire_longconn.go、wire_authn.go）由各自的计划项
// 接上（v0.3.0 计划 P2.2、P2.3、P2.8）。
package longconn
