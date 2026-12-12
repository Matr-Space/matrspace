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
// 本组的资源如下，名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段按生命周期规格 §6 写定
// （计划工作项 X1-1）：
//
//   - Host（集群级，短名 hst）
//   - HostPool（集群级，短名 hpl）
//   - HostAction（集群级，短名 hac）
//   - HostCluster（带命名空间，短名 hcl）
//   - HostMachine（带命名空间，短名 hm）
//   - HostMachineTemplate（带命名空间，短名 hmt）
//   - HostTask（带命名空间，短名 htask）
//
// 以上七种随集群生命周期系统扩展安装（生命周期规格 §6.9 的 chart 生成器只拷这七份 CRD）。另外三种
// HostClusterTemplate、HostRemediation、HostRemediationTemplate 仍是脚手架，v0.3.0 不安装：模板与
// 节点故障处置属阶段二（总体设计 11.3；RFC 0004 §14、§18）。
//
// 全部 CRD 带 Cluster API 的契约标签 cluster.x-k8s.io/v1beta2: v1alpha1（RFC 0004 §4.1、附录 A 第 1 条）；
// HostCluster、HostMachine 与 HostMachineTemplate 按 v1beta2 契约提供 spec.controlPlaneEndpoint、
// spec.providerID、status.initialization.provisioned 与 status.addresses。本包不引用
// sigs.k8s.io/cluster-api 的类型（Cluster API 按契约以非类型化的方式读这些对象），只依赖 apimachinery
// 与 k8s.io/api：主机 agent 也引用本包（计划 XK25）。
//
// 只看本对象就能判的规则写在 CRD 里（OpenAPI 与 CEL），对所有写入者生效；要看请求者或别的对象的
// 规则（谁能写哪个字段、池的选择器之外的认领条件、修复项是否已授权）分别归扩展的准入策略
// P1–P10、内核的准入策略 H1–H5 与 provider 的检查（生命周期规格 §10.4）。
//
// 按验证 1 的结论自研 provider，只沿用主机池与认领模型，不复用 k0smotron RemoteMachine（RFC 0004 §3）。
//
// +kubebuilder:object:generate=true
// +groupName=infrastructure.cluster.x-k8s.io
package v1alpha1
