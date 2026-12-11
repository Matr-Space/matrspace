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

// reauthWiring 是高危写操作的重新认证（RFC 0001 §6.10）：/oauth/reauth（Handlers.Reauth）与网关对
// Matr-Reauth 请求头的核验。
//
// 尚未接线：Handlers.Reauth 为空，/oauth/reauth 回 501（gateway.Routes）。v0.3.0 计划 P3.4 在这里接上。
func (h *hubDeps) reauthWiring() wiring {
	return wiring{name: "reauth"}
}
