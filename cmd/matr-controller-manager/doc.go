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

// Command matr-controller-manager 是 hub 上的控制器进程：IAM、租户与 RBAC 编译、
// 集群注册与 ClusterProfile 投影、扩展生命周期（验签、依赖、兼容校验）、分发编排、
// CRD 生命周期与存储版本迁移。
//
// 设计依据：总体设计 3.2、4.3、4.4、4.7。
// 控制器实现放在 internal/controllers，本目录只放进程入口。
package main
