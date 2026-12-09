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

// HostClusterSpec 是 HostCluster 的期望状态。
type HostClusterSpec struct {
	// TODO(RFC 0004 §4.2、§4.5)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：
	// controlPlaneEndpoint（Cluster API 契约字段，创建后不可改）、endpointMode、time、dns、
	// nodeConfig、nodePools[]。接入 Cluster API 时按 v1beta2 契约补齐。
}

// HostClusterStatus 是 HostCluster 的观测状态，由控制器写。
type HostClusterStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §4.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：
	// initialization.provisioned（契约必选）。
}

// HostCluster 是本 provider 的 InfraCluster：控制面端点与入口方式、集群级的节点配置、
// 各节点池的策略。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.2、§4.5、§9、§21、附录 B.3。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hcl）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hcl
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostClusterSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostClusterStatus `json:"status,omitempty"`
}

// HostClusterList 是 HostCluster 的列表。
//
// +kubebuilder:object:root=true
type HostClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostCluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostCluster{}, &HostClusterList{}))
}
