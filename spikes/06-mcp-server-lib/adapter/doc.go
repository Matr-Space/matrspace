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

// Package adapter 是总体设计 11.1 第 6 项的原型：把 containers/kubernetes-mcp-server v0.1.3
// 作为库引入，试三问：
//
//	① provider 接口能否按请求注入身份；
//	② 工具集能否在 Go SDK 的 Stateless 模式下使用；
//	③ 能否关闭上游确认规则、由适配层强制回落为拒绝。
//
// 两种接法都做了：
//
//   - 接法 A（上游服务端，组装在 ../whole）：上游的 pkg/mcp.Server 原样使用，只换成本包的 Provider，
//     Stateless 由上游配置项打开。上游不暴露 SDK 的 Server，适配层的确认与 tools/list 裁剪只能放在
//     HTTP 层的 Shim 里；Shim 先把请求体规范化，交给上游的只有规范字节（canonical.go）。Shim 不做
//     确认时记为接法 A0。
//   - 接法 B（只取工具实现，NewOwnHandler）：自己建官方 Go SDK 的 Server（Stateless），只取上游 core
//     工具集的工具定义与 handler，注册、确认与 tools/list 裁剪由本包实现。
//
// 判定标准（11.1）只区分“整体复用 / 部分复用 / 自研”，没有规定 A、B 哪个算整体复用；报告里的对应
// 是作者的操作性定义，见报告第 2 节。
//
// 几种接法共用 Provider：身份只取自 internal/gateway/identity 的 *Identity（已认证的请求上下文），
// hub 路径以 Impersonate-* 头注入，成员路径经 tunnel.Dialer 拨到 agent，并为每个下游 HTTP 请求
// 签一枚带请求绑定的断言（原型用 HMAC，不是 RFC 0001 §6.6 的签名实现）。写请求一律经 writeGate：
// 没有本包确认标记的写请求，以及内核不变量不开放的子资源，在发出前就被拒绝。writeGate 用
// kube-apiserver 自己的 RequestInfo 解析器分类请求（复核 r06-01 之后）。
package adapter
