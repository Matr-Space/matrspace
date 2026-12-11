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

// Package requestinfo 是平台里唯一的 Kubernetes 请求解析器（决定 K-7）：网关（集群代理、hub 代理、
// 租户的过滤器、MCP 的写闸门）与 agent（impersonation 代理）都经它从请求目标得出 RequestInfo，并按同
// 一份规则把请求分成普通请求、流（watch、跟随的日志）与升级（exec、attach、端口转发）。
//
// 两侧必须得出同样的结论（RFC 0001 §4.3“网关与 agent 都用 RequestInfo…两侧必须用同一个版本”）：
// 网关按分类决定要不要给断言带 cmax、要不要登记长连接，agent 按同一个分类要求长连接必须带 cmax
// （RFC 0001 §6.6，决定 K-85）。所以这里不做字符串匹配，一律对 k8s.io/apiserver 的 RequestInfo 判定，
// 解析规则与 kube-apiserver 的默认配置相同（APIPrefixes 为 api、apis，GrouplessAPIPrefixes 为 api）。
//
// 查询参数里的布尔值（tty、follow）按 kube-apiserver 解码参数的规则取：只有缺省、"0"、"false"（不区分
// 大小写）为假，其余一律为真（k8s.io/apimachinery 的 runtime.Convert_Slice_string_To_bool）。规格
// 原写 strconv.ParseBool，但那样 follow=yes 在 apiserver 是跟随的流、这里却判成普通请求，长连接就
// 绕过了 cmax；与 apiserver 一致才失败即拒。
//
// 本包是网关与 agent 共用的（.golangci.yml 的 depguard），不引用任何一侧的包。
package requestinfo
