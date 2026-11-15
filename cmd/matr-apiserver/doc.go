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

// Command matr-apiserver 是网关，hub 的唯一入口：内嵌授权服务器与浏览器会话、认证、
// 审计、hub 资源的 impersonation、成员集群断言的签发与代理、查询与过滤 API、
// 可观测访问代理、扩展 API 路由、MCP 端点、控制台与插件静态资源。
//
// 设计依据：总体设计 3.2、3.4、4.1；RFC 0001 第 4、5 节。
// 实现放在 internal/gateway 与 internal/authserver，本目录只放进程入口。
package main
