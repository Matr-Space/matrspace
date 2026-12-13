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

// Package supplychain 放供应链的集成测试（实现规格 supplychain §17.2，计划 v0.3.0 检查点 1 的 CI job supplychain）：
// 在真实的 zot v2.1.24（TLS、htpasswd 与访问控制按 §12.2 渲染）与 distribution 3.x（没有 Referrers API，走回退标签）
// 上跑 mirror push 与深度 verify、ext mirror 往返、cosign v3.1.6 的双向互通，以及 zot 的保留策略与垃圾回收。
//
// 测试文件都带构建标签 integration，默认的 go test ./... 不编译它们；运行方法与环境变量见同目录的 README.md。
// 本文件不带标签，只为让这个目录在默认构建里也是一个包（go vet ./... 等不因“所有文件都被构建约束排除”而报错）。
package supplychain
