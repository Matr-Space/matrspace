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

// Command matr-agent 是每个成员集群里的 agent：拉取并应用期望状态、租户同步、
// 本地查询、身份断言校验与 impersonation、状态上报、隧道客户端。
//
// 设计依据：总体设计 3.2、3.3、4.4；RFC 0002。
// 实现放在 internal/agent 与 internal/tunnel，本目录只放进程入口。
package main
