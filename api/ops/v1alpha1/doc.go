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

// Package v1alpha1 是 ops.matrspace.com 组的 v1alpha1 版本：运维对象：审批、支持包、hub
// 纪元与恢复、自建集群的升级与 etcd 运维。
//
// 归属：内核。依据：总体设计 4.5、4.6、4.9 A、10.3、第 6 节；RFC 0001 §13；RFC 0002 §12、
// §14、§15；RFC 0004 §21。
//
// 本组的资源如下，名称已按 RFC 定稿，字段随实现写定、以 RFC 定稿文本为准；各类型的注释写明用途、
// 范围与依据：
//
//   - ApprovalRequest（带命名空间）
//   - SupportBundle（集群级）
//   - UpgradePlan（带命名空间）
//   - CollectionTask（带命名空间）
//   - HubEpoch（集群级）
//   - Recovery（集群级）
//   - NodeMaintenance（带命名空间）
//   - EtcdBackupPolicy（带命名空间）
//   - EtcdRestore（带命名空间）
//
// UpgradePlan、NodeMaintenance、EtcdBackupPolicy、EtcdRestore 四个 CRD
// 由内核安装（只纳管的用户同样装上，只是没有实例），
// 控制器在集群生命周期系统扩展里（RFC 0004 §21）。它们的所属集群由命名空间
// matr-capi-<集群名> 推出，不设 clusterRef。
//
// +kubebuilder:object:generate=true
// +groupName=ops.matrspace.com
package v1alpha1
