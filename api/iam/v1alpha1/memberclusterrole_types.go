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
	RoleSpec `json:",inline"`

	// BindClusterAdmin 为 true 时，在完整档的成员集群上另把本角色的组 matr:cluster:<集群>:<角色> 绑到
	// Kubernetes 的 cluster-admin（经 system.admin 下发），含义同 GlobalRoleSpec.BindClusterAdmin。
	// +optional
	BindClusterAdmin bool `json:"bindClusterAdmin,omitempty"`
}

// MemberClusterRole 是集群级角色。不叫 ClusterRole，避免与 Kubernetes 的 ClusterRole 重名
// （RFC 0001 §10.1）。1.0 内四级角色都是集群级的定义，只由平台管理员管理，内置角色随版本发布；租户
// 只能创建绑定，不能自定义角色（RFC 0001 §10.1、§17 第 2 条，决定 H-2）。
//
// 范围：集群级（RFC 0001 §10.1、§14）。
//
// 依据：总体设计第 6 节、4.3“角色的作用域与组名”；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// 名字是 DNS 标签（至多 63 个字符），理由同 GlobalRole（RFC 0001 §10.2）。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=mcr
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="role name must be a DNS label (at most 63 characters)"
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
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
	Status RoleStatus `json:"status,omitempty"`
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
