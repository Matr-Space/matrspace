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

// Package controllers 放 matr-controller-manager 的各组控制器（总体设计 10.1 的 controllers/）：
//
//   - iam：撤销列表回收、平台服务账号、MCP 路径的权限上限；
//   - tenant：企业空间、项目与 RBAC 编译；
//   - cluster：平台 Cluster、集群命名空间、状态汇总、ClusterProfile 投影；
//   - registration：Enrollment 的核对与批准、中间 CA 签发、hub 上的机器身份；
//   - extension：扩展生命周期；
//   - delivery：分发编排；
//   - ops：支持包展开为采集任务；
//   - crds：内核 CRD 的安装、升级与存储版本迁移。
//
// 本包只放 Manager 的组装与控制器的登记表（registry.go）。各控制器包在自己的 setup.go 里用 Register
// 登记，由 internal/controllers/all 统一引入；本包不引用任何控制器包。
//
// 设计依据：总体设计 3.2、4.3（租户与 RBAC 编译）、4.4（集群注册）、4.6（CRD 生命周期）、
// 4.7（扩展生命周期）、10.3（支持包）；RFC 0001 第 10、12 节，RFC 0002 第 4、5、6、8、14 节，
// RFC 0003 第 5 节。
package controllers
