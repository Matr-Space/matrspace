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

// ExtensionSpec 是 Extension 的期望状态。
type ExtensionSpec struct {
	// TODO(RFC 0003 §5.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选（控制器写）：来源
	// Catalog、扩展名、显示名、发布者；ledger[]（每个见过的版本的 digest 与首次见到的时间，至多
	// 2,000 条）。
}

// ExtensionStatus 是 Extension 的观测状态，由控制器写。
type ExtensionStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §5.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：最新版本、
	// 已装版本；条件 DigestChanged。
}

// Extension 是 Catalog 里的一个扩展，由控制器从 Catalog 生成，用户与 mcp 通道都不能写。
// 对象名为 <Catalog 名>.<扩展名>。
//
// 范围：集群级（RFC 0003 §5.2）。
//
// 依据：总体设计 4.7、第 6 节；RFC 0003 §3.8、§5.2、§15。
//
// 名称已按 RFC 定稿；字段与短名（extn）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=extn
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Extension struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ExtensionSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ExtensionStatus `json:"status,omitempty"`
}

// ExtensionList 是 Extension 的列表。
//
// +kubebuilder:object:root=true
type ExtensionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Extension `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Extension{}, &ExtensionList{}))
}
