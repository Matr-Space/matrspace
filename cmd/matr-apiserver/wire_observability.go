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

import "flag"

// observabilityWiring 是最小可观测在网关里的部分：可观测访问代理 /ext/-/observability/...
// （Handlers.Observability；阶段一只对平台管理员与集群管理员开放、只调用内置的固定查询，RFC 0001 §11.3），
// 成员集群 agent 经机器端点送来的指标 POST /agent/v1/metrics/write（h.metricsWrite，由排在后面的
// wire_machine.go 交给 machine.Options.MetricsWrite），以及 hub 自己的指标中继（run）。
//
// 尚未接线：Handlers.Observability 与 h.metricsWrite 都为空，/ext/-/observability/ 回 501
// （gateway.Routes），/agent/v1/metrics/write 随 /agent/v1/ 归机器端点处理。v0.3.0 计划 X2.5 在这里接上
// （计划 XK12、XK13）：参数、后端客户端、写入代理、查询处理器与 hub 的指标中继；P2.8 的访问检查、组展开
// 与集群解析接口的适配也只放在本文件，接口签名变了在这里消化。没有开启可观测时各项照旧为空。
func (h *hubDeps) observabilityWiring() wiring {
	return wiring{name: "observability"}
}

// observabilityOptions 是可观测接线的命令行参数（wireOptions 的一项，绑定与校验的时机见那里）。
//
// 尚无参数。X2.5 在这里绑定 internal/observability 的参数（--observability-*、--metrics-relay-*），
// 开关默认关闭，关闭时上面的处理器都不接；零值也要表示关闭（见 wireOptions）。
type observabilityOptions struct{}

func (*observabilityOptions) bindFlags(*flag.FlagSet) {}

func (*observabilityOptions) validate() error { return nil }
