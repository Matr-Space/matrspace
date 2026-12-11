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

package main

// mcpWiring 是 MCP 端点 /mcp（Handlers.MCP，mcp 通道）与它的资源服务器元数据
// /.well-known/oauth-protected-resource[/mcp]（Handlers.ProtectedResource，RFC 9728）
// （总体设计 4.9 A；RFC 0001 §6.4、§12）。
//
// 尚未接线：两个字段为空，这些路径回 501（gateway.Routes）。v0.3.0 计划 P3.1 在这里接上（访问令牌
// 的认证与元数据由 P2.10 提供）。
func (h *hubDeps) mcpWiring() wiring {
	return wiring{name: "mcp"}
}
