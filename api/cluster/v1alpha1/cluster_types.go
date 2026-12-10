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

// ClusterType 是平台 Cluster 的类型，创建后不可变（RFC 0002 §8.1）。
//
// +kubebuilder:validation:Enum=Hub;SelfBuilt;Managed
type ClusterType string

const (
	// ClusterTypeHub 是 hub 自己（RFC 0002 §13.3）。所有部署里 hub 都注册为这一类型的 Cluster。
	ClusterTypeHub ClusterType = "Hub"
	// ClusterTypeSelfBuilt 是平台经 Cluster API 创建并管理生命周期的自建集群。
	ClusterTypeSelfBuilt ClusterType = "SelfBuilt"
	// ClusterTypeManaged 是已存在、只安装 agent 的纳管集群。
	ClusterTypeManaged ClusterType = "Managed"
)

// ImpersonationMode 是 hub 进入 (h1) 的确认（RFC 0001 §9.3）。
//
// +kubebuilder:validation:Enum=Constrained;HubLegacyScoped
type ImpersonationMode string

const (
	// ImpersonationConstrained 是主路径：受限 impersonation。
	ImpersonationConstrained ImpersonationMode = "Constrained"
	// ImpersonationHubLegacyScoped 只是允许：集群控制器连续判定受限 impersonation 不可用时才切到 (h1)。
	ImpersonationHubLegacyScoped ImpersonationMode = "HubLegacyScoped"
)

// ImpersonationSpec 是 impersonation 的设置。
type ImpersonationSpec struct {
	// Mode 只对 Hub 类型有效：成员集群上取值只有 Constrained（决定 D-1）。
	// +kubebuilder:default=Constrained
	// +optional
	Mode ImpersonationMode `json:"mode,omitempty"`
}

// ClusterSpec 是 Cluster 的期望状态。
//
// v0.3.0-alpha.1 只实现单集群模式用到的字段。
// TODO(RFC 0002 §8.1)：其余字段随多集群与自建集群实现补上：capiClusterRef、registry、
// registration.approval、agent（privilegeProfile、upgradePolicy、certificateValidity、
// certificatesNotBefore、artifactVerification）、tenancy.allowNewEnvironments（可选字段，CRD 不设
// 默认值，决定 H-2）、deletionPolicy。
//
// +kubebuilder:validation:XValidation:rule="self.type == 'Hub' || !has(self.impersonation) || !has(self.impersonation.mode) || self.impersonation.mode == 'Constrained'",message="only a Hub cluster may set impersonation.mode to HubLegacyScoped"
type ClusterSpec struct {
	// Type 是集群类型，创建后不可变。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="type is immutable"
	Type ClusterType `json:"type"`

	// ClusterID 是平台分配的不可变集群 ID（RFC 0002 §4.1）：拨号与断言受众都用它。为空时由集群控制器
	// 写入，写入后不可变。
	// +kubebuilder:validation:XValidation:rule="oldSelf == '' || self == oldSelf",message="clusterID is immutable once set"
	// +kubebuilder:validation:MaxLength=63
	// +optional
	ClusterID string `json:"clusterID,omitempty"`

	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Impersonation 是 impersonation 的设置（RFC 0001 §9.3）。
	// +optional
	Impersonation *ImpersonationSpec `json:"impersonation,omitempty"`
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

	// KubernetesVersion 是集群 apiserver 报告的版本（/version 的 gitVersion）。
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`

	// NodeCount 与 ReadyNodeCount 是节点总数与 Ready 节点数，只供展示。
	// +optional
	NodeCount int32 `json:"nodeCount,omitempty"`
	// +optional
	ReadyNodeCount int32 `json:"readyNodeCount,omitempty"`

	// LastProbeTime 是最近一次探测集群的时间。
	// +optional
	LastProbeTime *metav1.Time `json:"lastProbeTime,omitempty"`

	// TODO(RFC 0002 §8.2；RFC 0001 §14)：其余状态字段随多集群实现补上：phase（从条件派生，只供展示）、
	// agent、profile；条件 Registered、AgentConnected、TunnelReachable、CertificateExpiring、
	// RoleBindingBudget、GroupListBudget、MCPPolicyApplied 等。v0.3.0-alpha.1 的集群控制器写
	// Ready（hub 自身经 /version 与节点列表探测）与 ImpersonationReady。
}

// Cluster 条件的类型。
const (
	// ClusterReady 表示集群可达且至少有一个 Ready 节点。
	ClusterReady = "Ready"
	// ClusterImpersonationReady 表示受限 impersonation 可用（RFC 0001 §9.3）。
	ClusterImpersonationReady = "ImpersonationReady"
)

// HubClusterName 是单集群模式下 hub 自身的平台 Cluster 的默认名字（RFC 0002 §13.3）。
const HubClusterName = "host"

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
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".spec.type"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Version",type="string",JSONPath=".status.kubernetesVersion"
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
