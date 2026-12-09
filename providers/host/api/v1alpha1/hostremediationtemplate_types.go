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

// HostRemediationTemplateSpec 是 HostRemediationTemplate 的期望状态。
type HostRemediationTemplateSpec struct {
	// TODO(RFC 0004 §14.1)：模板的 metadata 接入 Cluster API 时补；不破坏状态的重启的次数与间隔等参
	// 数随实现写定，以 RFC 定稿文本为准。

	// Template 是据以创建 HostRemediation 的模板（Cluster API 契约要求的
	// spec.template.spec）。
	Template HostRemediationTemplateResource `json:"template"`
}

// HostRemediationTemplateResource 是 HostRemediationTemplate 里描述的 HostRemediation。
type HostRemediationTemplateResource struct {
	// Spec 是按本模板创建的 HostRemediation 的 spec。
	Spec HostRemediationSpec `json:"spec"`
}

// HostRemediationTemplateStatus 是 HostRemediationTemplate 的观测状态，由控制器写。
type HostRemediationTemplateStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §14.1)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// HostRemediationTemplate 是 MachineHealthCheck 外部修复的模板，由平台控制器创建。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§14.1、§14.2、§21、附录 B.5。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hremt）随实现写定，以 RFC 定稿文
// 本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hremt
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostRemediationTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostRemediationTemplateSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostRemediationTemplateStatus `json:"status,omitempty"`
}

// HostRemediationTemplateList 是 HostRemediationTemplate 的列表。
//
// +kubebuilder:object:root=true
type HostRemediationTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostRemediationTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostRemediationTemplate{}, &HostRemediationTemplateList{}))
}
