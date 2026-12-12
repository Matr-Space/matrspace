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

// hostWiring 是主机面：已有主机上的 matr-hostagent 经 /host/v1/... 入网、续期、取 hub 信息与信任包、
// 对时，并经 /host/v1/hub/... 取本主机的任务、写回结果与心跳（RFC 0002 §11.4–§11.6）；以及管理员为
// 主机池签发入网令牌的 /registration/v1/hostpools/...。
//
// /host/v1/ 与 /agent/v1/ 挂在同一个 Handlers.Machine 上（同一个 mTLS 监听，两类身份由不同的中间 CA
// 签发），主机池令牌在 /registration/v1/ 下，所以本块不填 Handlers：主机面的处理器放进 h.hostPlane，
// 主机池令牌的处理器放进 h.hostPools，由排在后面的 wire_machine.go 分别交给 machine.Options.Host 与
// registration.Handlers.HostPools（v0.3.0 计划 XK12、XK13、XK37）。
//
// 尚未接线：两个字段都为空，/host/v1/ 随机器端点回 501（gateway.Routes）。v0.3.0 计划 X1-4b 在这里接上
// 主机的认证器、端点与 hub 代理，X1-4c 接上主机池令牌；没有开启主机面时两个字段照旧为空，机器端点对
// /host/ 下的路径一律回 404（RFC 0002 §11.6）。
func (h *hubDeps) hostWiring() wiring {
	return wiring{name: "host"}
}

// hostOptions 是主机面接线的命令行参数（wireOptions 的一项，绑定与校验的时机见那里）。
//
// 尚无参数。X1-4b 在这里绑定主机面的开关（--host-plane，默认关闭）。
type hostOptions struct{}

func (*hostOptions) bindFlags(*flag.FlagSet) {}

func (*hostOptions) validate() error { return nil }
