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

// ClusterSetSpec 是 ClusterSet 的期望状态。
type ClusterSetSpec struct {
	// TODO(RFC 0002 §6.6、§15)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：成员（按名字列
	// 出或标签选择器）。
}

// ClusterSetStatus 是 ClusterSet 的观测状态，由控制器写。
type ClusterSetStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §6.6)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// ClusterSet 是平台自己的集群分组（不是 SIG-Multicluster 的 ClusterSet）：
// 成员按名字列出或按标签选择，只由平台管理员写；Bundle、Installation
// 的目标与企业空间的集群授权都可以引用它。
//
// 范围：集群级（RFC 未写明范围；脚手架时按平台管理员管理的平台级分组取集群级，随实现写定，以 RFC 定
// 稿文本为准）。
//
// 依据：总体设计 4.4、第 6 节；RFC 0002 §4.1、§6.6、§15。
//
// 名称已按 RFC 定稿；字段与短名（pcls）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=pcls
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ClusterSet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ClusterSetSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ClusterSetStatus `json:"status,omitempty"`
}

// ClusterSetList 是 ClusterSet 的列表。
//
// +kubebuilder:object:root=true
type ClusterSetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterSet `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ClusterSet{}, &ClusterSetList{}))
}
