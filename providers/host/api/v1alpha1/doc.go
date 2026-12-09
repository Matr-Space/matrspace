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

// Package v1alpha1 是 infrastructure.cluster.x-k8s.io 组的 v1alpha1 版本：已有主机的
// Cluster API provider 的类型。
//
// 归属：集群生命周期系统扩展（总体设计 3.2、第 6 节）。依据：总体设计 4.5、第 6 节；
// RFC 0004（已有主机 provider 与集群生命周期）§4、§21。
//
// 本组的资源如下，名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2），字段随实现写定、以 RFC 定稿
// 文本为准；各类型的注释写明用途、范围与依据：
//
//   - Host（集群级）
//   - HostPool（集群级）
//   - HostAction（集群级）
//   - HostCluster（带命名空间）
//   - HostClusterTemplate（带命名空间）
//   - HostMachine（带命名空间）
//   - HostMachineTemplate（带命名空间）
//   - HostRemediation（带命名空间）
//   - HostRemediationTemplate（带命名空间）
//   - HostTask（带命名空间）
//
// 全部 CRD 带 Cluster API 的契约标签 cluster.x-k8s.io/v1beta2: v1alpha1（RFC 0004 §4.1、
// 附录 A 第 1 条）。这些 CRD 由集群生命周期系统扩展安装，不随内核安装。
//
// 按验证 1 的结论自研 provider，只沿用主机池与认领模型，不复用 k0smotron RemoteMachine（RFC 0004 §3）。
//
// TODO(RFC 0004 §4.2)：Cluster API v1beta2 契约要求的字段（providerID、
// controlPlaneEndpoint、status.initialization 等）在接入 Cluster API 时补，脚手架不引用
// sigs.k8s.io/cluster-api 的类型。
//
// +kubebuilder:object:generate=true
// +groupName=infrastructure.cluster.x-k8s.io
package v1alpha1
