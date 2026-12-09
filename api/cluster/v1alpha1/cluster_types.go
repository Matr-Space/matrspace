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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterSpec 是 Cluster 的期望状态。
type ClusterSpec struct {
	// TODO(RFC 0002 §8.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：clusterID（写入后不
	// 可变）、type（Hub、SelfBuilt、Managed，创建后不可变）、displayName、capiClusterRef、
	// registry、registration.approval、agent（privilegeProfile、upgradePolicy、
	// certificateValidity、certificatesNotBefore、artifactVerification）、impersonation.mode
	// （RFC 0001 §9.3；只有 spec.type 为 Hub 时可取 HubLegacyScoped，由 CRD 校验，决定 H-7）、
	// tenancy.allowNewEnvironments（可选字段，CRD 不设默认值，决定 H-2）、deletionPolicy。
}

// ClusterStatus 是 Cluster 的观测状态，由控制器写。
type ClusterStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §8.2；RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候
	// 选：phase（从条件派生，只供展示）、agent、profile；条件 Registered、AgentConnected、
	// TunnelReachable、CertificateExpiring、ImpersonationReady、RoleBindingBudget、
	// GroupListBudget、MCPPolicyApplied 等。
	// 打印列：RFC 0002 §8.2 没有 Ready 条件，所以不设 Ready 列；实现时按 §8.2 的条件（如
	// AgentConnected、TunnelReachable）与只供展示的 phase 补列。
}

// Cluster 是平台 Cluster：所有成员集群（纳管、自建与 hub 自己）的清单与事实来源。它不是
// Cluster API 的 Cluster，后者只有自建集群有；代码与文档里不带组名的 Cluster 均指本资源。
// 每个 Cluster 有一个同名的专属命名空间 matr-cluster-<名>，Cluster 对象本身不在其中，
// 所以集群名至多 50 个字符。
//
// 范围：集群级（RFC 0002 §8.1）。
//
// 在 hub 上用 kubectl 时，复数 clusters 与 Cluster API 的 clusters.cluster.x-k8s.io 同名，
// kubectl get clusters 有歧义。请写全名 kubectl get clusters.cluster.matrspace.com，或用短名
// kubectl get pcl（平台 Cluster；Cluster API 的 Cluster 短名是 cl）。
//
// 依据：总体设计文首“术语”、4.3、4.4“集群清单”、第 6 节；RFC 0002 §4.1、§8.1、§8.2、§8.3；
// RFC 0001 §9.3、§14。
//
// 名称已按 RFC 定稿；字段与短名（pcl）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=pcl
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Cluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ClusterSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ClusterStatus `json:"status,omitempty"`
}

// ClusterList 是 Cluster 的列表。
//
// +kubebuilder:object:root=true
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Cluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Cluster{}, &ClusterList{}))
}
