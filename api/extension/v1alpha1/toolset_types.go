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

// ToolSetSpec 是 ToolSet 的期望状态。
type ToolSetSpec struct {
	// TODO(RFC 0003 §11.1、§11.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：工具列表
	// （名字、描述、读写属性、执行体）。启用与发现的机制按 RFC 0003 §11.3 取 B：目录搜索加按名调用
	// （已验证 11，决定 E-3）。
}

// ToolSetStatus 是 ToolSet 的观测状态，由控制器写。
type ToolSetStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §11)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// ToolSet 是扩展贡献给 MCP 端点的一组工具的声明。执行体不得绕开内核的护栏：读写
// Kubernetes 资源的工具只能是资源操作模板，调用扩展服务的工具只能指向本扩展的 APIRoute。
// 对象名为 <扩展名>.<工具集名>。
//
// 范围：集群级（RFC 0003 §11.1）。
//
// 依据：总体设计 4.7、4.9 A“扩展工具的执行约束”、第 6 节；RFC 0003 §11、§15；RFC 0001
// §6.4。
//
// 名称已按 RFC 定稿；字段与短名（tset）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=tset
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ToolSet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ToolSetSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ToolSetStatus `json:"status,omitempty"`
}

// ToolSetList 是 ToolSet 的列表。
//
// +kubebuilder:object:root=true
type ToolSetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ToolSet `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ToolSet{}, &ToolSetList{}))
}
