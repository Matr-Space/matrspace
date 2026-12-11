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

// longConnWiring 是长连接表（RFC 0001 §6.9；RFC 0002 §9.6）：exec、attach、端口转发、watch 与日志跟随
// 的登记，以及登出、用户禁用、退出时的收回。
//
// 尚未接线：没有长连接表。v0.3.0 计划 P2.2 在这里建表，交给集群代理与 hub 代理（参数在
// gateway.LongConnOptions），并接上会话撤销与退出时的收回。
func (h *hubDeps) longConnWiring() wiring {
	return wiring{name: "longconn"}
}
