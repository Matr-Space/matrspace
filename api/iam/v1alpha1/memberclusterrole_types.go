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

// MemberClusterRoleSpec 是 MemberClusterRole 的期望状态。
type MemberClusterRoleSpec struct {
	// TODO(RFC 0001 §10.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：聚合哪些
	// RoleTemplate；编译成平台组 matr:cluster:<集群>:<角色> 所需的元数据。
}

// MemberClusterRoleStatus 是 MemberClusterRole 的观测状态，由控制器写。
type MemberClusterRoleStatus struct {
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

// MemberClusterRole 是集群级角色。不叫 ClusterRole，避免与 Kubernetes 的 ClusterRole 重名
// （RFC 0001 §10.1）。1.0 内四级角色都是集群级的定义，只由平台管理员管理，内置角色随版本发布；租户
// 只能创建绑定，不能自定义角色（RFC 0001 §10.1、§17 第 2 条，决定 H-2）。
//
// 范围：集群级（RFC 0001 §10.1、§14）。
//
// 依据：总体设计第 6 节、4.3“角色的作用域与组名”；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// 名称已按 RFC 定稿（RFC 0001 §10.1、§14，决定 H-2）；字段与短名（mcr）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=mcr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type MemberClusterRole struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec MemberClusterRoleSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status MemberClusterRoleStatus `json:"status,omitempty"`
}

// MemberClusterRoleList 是 MemberClusterRole 的列表。
//
// +kubebuilder:object:root=true
type MemberClusterRoleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MemberClusterRole `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&MemberClusterRole{}, &MemberClusterRoleList{}))
}
