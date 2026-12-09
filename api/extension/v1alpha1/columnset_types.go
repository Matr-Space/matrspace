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

// ColumnSetSpec 是 ColumnSet 的期望状态。
type ColumnSetSpec struct {
	// TODO(RFC 0003 §10.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：target（组、版本、
	// 资源）、priority、columns[]（id、title、jsonPath、type、format、priority、sortable、
	// filterable、render）。列在哪一侧求值随 RFC 0002 §10.4 定。
}

// ColumnSetStatus 是 ColumnSet 的观测状态，由控制器写。
type ColumnSetStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §10.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// ColumnSet 是列表的列定义：平台自有、带版本的声明式资源。
//
// 范围：集群级（RFC 0003 §10.1、§15）。
//
// 依据：总体设计 4.7、4.8、第 6 节；RFC 0003 §10.1、§10.3、§15；RFC 0002 §10.4。
//
// 名称已按 RFC 定稿（RFC 0003 §15，决定 H-7）；字段与短名（cols）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=cols
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ColumnSet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ColumnSetSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ColumnSetStatus `json:"status,omitempty"`
}

// ColumnSetList 是 ColumnSet 的列表。
//
// +kubebuilder:object:root=true
type ColumnSetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ColumnSet `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ColumnSet{}, &ColumnSetList{}))
}
