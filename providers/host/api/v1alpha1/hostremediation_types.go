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

// HostRemediationSpec 是 HostRemediation 的期望状态。
type HostRemediationSpec struct {
	// TODO(RFC 0004 §14.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：decision（动作
	// Reenter、Dismiss、Wait、Retire，决定者，作出决定时的 hub 纪元）。
}

// HostRemediationStatus 是 HostRemediation 的观测状态，由控制器写。
type HostRemediationStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §14.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：阶段（含
	// AwaitingDecision）、已做的重启次数。
}

// HostRemediation 是一次外部修复：由 MachineHealthCheck 按 HostRemediationTemplate 创建，
// 与 Machine 同名；人只写 decision 字段。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5“节点故障处置”；RFC 0004 §4.1、§14.1、§14.2、§21、附录 B.5。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hrem）随实现写定，以 RFC 定稿文
// 本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hrem
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostRemediation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostRemediationSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostRemediationStatus `json:"status,omitempty"`
}

// HostRemediationList 是 HostRemediation 的列表。
//
// +kubebuilder:object:root=true
type HostRemediationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostRemediation `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostRemediation{}, &HostRemediationList{}))
}
