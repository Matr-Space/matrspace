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
	RoleSpec `json:",inline"`

	// GlobalRoleSubjects 是全局角色名：它们的组 matr:global:<角色> 另作为本角色在每个环境命名空间里的
	// RoleBinding 的主体（只在成员集群一侧）。用于让平台级角色在环境命名空间里得到某个企业空间角色的
	// 权限，而不必为每个企业空间建绑定。
	// +listType=set
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	GlobalRoleSubjects []string `json:"globalRoleSubjects,omitempty"`
}

// WorkspaceRole 是企业空间级角色。1.0 内四级角色都是集群级的定义，只由平台管理员管理，内置角色随版
// 本发布；租户只能创建绑定，不能自定义角色（RFC 0001 §10.1、§17 第 2 条，决定 H-2）。
//
// 范围：集群级（RFC 0001 §10.1、§14）。
//
// 依据：总体设计 4.3、4.3“角色的作用域与组名”、第 6 节；RFC 0001 §10.1、§10.2、§10.3、
// §14。
//
// 名字是 DNS 标签（至多 63 个字符），理由同 GlobalRole（RFC 0001 §10.2）。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=wsr
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="role name must be a DNS label (at most 63 characters)"
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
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
	Status RoleStatus `json:"status,omitempty"`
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
