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

// Package gateway 是 matr-apiserver 的网关实现：过滤器链、代理、查询、审计、MCP。
//
// 设计依据：总体设计 3.4、4.1（含五条硬约束）、4.9 A；RFC 0001 第 4 节（URL 空间与
// 过滤器链）、第 5 节（硬约束的实现与测试）、第 11 节（授权判定点）、第 12 节（MCP 路径）。
package gateway
