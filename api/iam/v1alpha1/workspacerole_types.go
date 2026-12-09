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

// WorkspaceRoleSpec 是 WorkspaceRole 的期望状态。
type WorkspaceRoleSpec struct {
	// TODO(RFC 0001 §10.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：聚合哪些
	// RoleTemplate；编译成平台组 matr:workspace:<企业空间>:<角色> 所需的元数据。
}

// WorkspaceRoleStatus 是 WorkspaceRole 的观测状态，由控制器写。
type WorkspaceRoleStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §10.3)：其余状态字段随实现写定，以 RFC 定稿文本为准（脚手架时的候选：编译与下发
	// 结果）。
}

// WorkspaceRole 是企业空间级角色。1.0 内四级角色都是集群级的定义，只由平台管理员管理，内置角色随版
// 本发布；租户只能创建绑定，不能自定义角色（RFC 0001 §10.1、§17 第 2 条，决定 H-2）。
//
// 范围：集群级（RFC 0001 §10.1、§14）。
//
// 依据：总体设计 4.3、4.3“角色的作用域与组名”、第 6 节；RFC 0001 §10.1、§10.2、§10.3、
// §14。
//
// 名称已按 RFC 定稿；字段与短名（wsr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=wsr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type WorkspaceRole struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec WorkspaceRoleSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status WorkspaceRoleStatus `json:"status,omitempty"`
}

// WorkspaceRoleList 是 WorkspaceRole 的列表。
//
// +kubebuilder:object:root=true
type WorkspaceRoleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []WorkspaceRole `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&WorkspaceRole{}, &WorkspaceRoleList{}))
}
