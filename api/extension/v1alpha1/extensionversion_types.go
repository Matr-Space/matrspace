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

// ExtensionVersionSpec 是 ExtensionVersion 的期望状态。
type ExtensionVersionSpec struct {
	// TODO(RFC 0003 §5.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：顶层 index 的
	// digest、签名者、首次见到的时间；元数据摘要（宿主 API 范围、依赖与冲突、权限申明的规范化摘要与
	// 高危项、镜像数、外部状态依赖、ToolSet 名单、是否带 ui）。每个对象不超过 16 KiB。
}

// ExtensionVersionStatus 是 ExtensionVersion 的观测状态，由控制器写。
type ExtensionVersionStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §5.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：条件
	// Verified、Compatible、Available、Revoked。
}

// ExtensionVersion 是一个扩展的一个版本，由控制器从 Catalog 生成，只放摘要，
// 不放完整的元数据。对象名为 <Catalog 名>.<扩展名>.<版本>。
//
// 范围：集群级（RFC 0003 §5.2）。
//
// 依据：总体设计 4.7、第 6 节；RFC 0003 §3.8、§5.2、§15。
//
// 名称已按 RFC 定稿；字段与短名（extv）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=extv
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ExtensionVersion struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ExtensionVersionSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ExtensionVersionStatus `json:"status,omitempty"`
}

// ExtensionVersionList 是 ExtensionVersion 的列表。
//
// +kubebuilder:object:root=true
type ExtensionVersionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ExtensionVersion `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ExtensionVersion{}, &ExtensionVersionList{}))
}
