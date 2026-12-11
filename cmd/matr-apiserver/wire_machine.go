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

// machineWiring 是机器端点 /agent/v1/、/host/v1/（Handlers.Machine）与 /registration/v1/
// （Handlers.Registration）：成员集群 agent 的入网、续期、拉取与隧道，join token 与恢复令牌的签发
// （RFC 0002 §5.1、§6.1）。
//
// 尚未接线：两个字段为空，这些路径回 501（gateway.Routes）。v0.3.0 计划 P2.1 在这里接上，连同远端
// 隧道服务端与机器端点要的缓存（Enrollment、HubEpoch、matr-pki-public 等，写进 wiring.cache）。
func (h *hubDeps) machineWiring() wiring {
	return wiring{name: "machine"}
}
