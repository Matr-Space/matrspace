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

// oauthWiring 是 OAuth 2.1 授权服务器（RFC 0001 §6.4、§8.2；决定 C-1）：/oauth/{authorize,token,revoke,
// jwks} 与发现文档（Handlers.OAuth），以及认证源分流（决定 H-2，用 wiring.wrap 包在路由外面）。
//
// 尚未接线：Handlers.OAuth 为空，这些路径回 501（gateway.Routes）；没有认证源分流。v0.3.0 计划 P2.9
// 在这里接上（认证源的包由 P1.7 提供）。
func (h *hubDeps) oauthWiring() wiring {
	return wiring{name: "oauth"}
}
