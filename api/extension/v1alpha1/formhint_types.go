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

// FormHintSpec 是 FormHint 的期望状态。
type FormHintSpec struct {
	// TODO(RFC 0003 §10.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：target（组、版本、
	// kind）、priority、steps[]、hidden[]。不写默认值与校验规则。
}

// FormHintStatus 是 FormHint 的观测状态，由控制器写。
type FormHintStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §10.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// FormHint 是表单的界面提示：表单三层（schema 骨架、界面提示、YAML 兜底）里的第二层，
// 平台自有、带版本，由宿主编译成表单库的 uiSchema。文字一律写 i18n 键。
//
// 范围：集群级（RFC 0003 §10.1、§15）。
//
// 依据：总体设计 4.7、4.8、第 6 节；RFC 0003 §10.1、§10.2、§15。
//
// 名称已按 RFC 定稿（RFC 0003 §15，决定 H-7）；字段与短名（fh）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=fh
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type FormHint struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec FormHintSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status FormHintStatus `json:"status,omitempty"`
}

// FormHintList 是 FormHint 的列表。
//
// +kubebuilder:object:root=true
type FormHintList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FormHint `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&FormHint{}, &FormHintList{}))
}
