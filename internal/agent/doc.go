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

// Package agent 是 matr-agent 的实现：拉取与应用、租户同步、查询、impersonation、
// 状态上报。单集群模式下这部分逻辑编入 hub 侧进程运行。
//
// 设计依据：总体设计 3.2、4.4；RFC 0002 第 6 节（拉取协议）、第 7 节（agent 在成员集群
// 内的权限）、第 10 节（查询下推）、第 13 节（单集群模式）。
//
// TODO(RFC 0002 §3)：自研薄 agent 还是以 OCM 为内核，待总体设计 11.1 第 2 项验证。
package agent
