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
// 实现按决定 B-1 取 (a)：内嵌 remotedialer v0.6.2，只用它的会话层，WebSocket 的升级与拨号、ping/pong 处理
// 函数、写超时、会话表与 peering 都由包装层做（RFC 0002 §9.2、§9.3，决定 B-2）。
//
// TODO(RFC 0002 §9.2 (a)、§9.3)：按上面的做法实现；隧道代码移进来之前先按决定 C-3 把 Go 升到 1.27.3 以上
// （remotedialer v0.6.2 的要求）。
package tunnel
