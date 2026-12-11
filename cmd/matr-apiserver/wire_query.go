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

// queryWiring 是查询下推 /query/...（Handlers.Query）：网关认证、签发断言后转给数据所在集群的 agent，
// 访问检查在 agent（硬约束 4；RFC 0001 §5.4、§11.2）。过滤视图 /query/v1/filters/ 另由 wire_authn.go
// 接（Handlers.FilterViews）。
//
// 尚未接线：Handlers.Query 为空，/query/ 回 501（gateway.Routes）。v0.3.0 计划 P3.5 在这里接上。
func (h *hubDeps) queryWiring() wiring {
	return wiring{name: "query"}
}
