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

// GlobalRoleSpec 是 GlobalRole 的期望状态。
type GlobalRoleSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// TODO(RFC 0001 §10.1)：聚合哪些 RoleTemplate、编译成平台组 matr:global:<角色> 所需的元数据，随
	// RBAC 编译实现补上。v0.3.0-alpha.1 只有两个内置角色（BuiltinGlobalRoles），它们在 hub 上的规则随
	// chart 安装，不经编译。
}

// 内置全局角色（v0.3.0-alpha.1）。角色 r 展开成平台组 matr:global:<r>（RFC 0001 §10.2）。
const (
	// GlobalRolePlatformAdmin 是平台管理员。
	GlobalRolePlatformAdmin = "platform-admin"
	// GlobalRolePlatformViewer 是平台只读。
	GlobalRolePlatformViewer = "platform-viewer"
)

// BuiltinGlobalRoles 是内置全局角色。
var BuiltinGlobalRoles = []string{GlobalRolePlatformAdmin, GlobalRolePlatformViewer}

// GlobalRoleGroup 返回全局角色 role 展开成的平台组（RFC 0001 §10.2）。
func GlobalRoleGroup(role string) string { return "matr:global:" + role }

// GlobalRoleStatus 是 GlobalRole 的观测状态，由控制器写。
type GlobalRoleStatus struct {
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

// GlobalRole 是平台级角色。1.0 内四级角色都是集群级的定义，只由平台管理员管理，内置角色随版本发布；
// 租户只能创建绑定，不能自定义角色（RFC 0001 §10.1、§17 第 2 条，决定 H-2）。
//
// 范围：集群级（RFC 0001 §10.1、§14）。
//
// 依据：总体设计 4.3 租户层级表、4.3“角色的作用域与组名”、第 6 节；RFC 0001 §10.1、§10.2、
// §10.3、§14。
//
// 名称已按 RFC 定稿；字段与短名（gr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=gr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type GlobalRole struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec GlobalRoleSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status GlobalRoleStatus `json:"status,omitempty"`
}

// GlobalRoleList 是 GlobalRole 的列表。
//
// +kubebuilder:object:root=true
type GlobalRoleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GlobalRole `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&GlobalRole{}, &GlobalRoleList{}))
}
