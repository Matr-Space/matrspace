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
	RoleSpec `json:",inline"`

	// BindClusterAdmin 为 true 时，在完整档的成员集群上另把本角色的组绑到 Kubernetes 的 cluster-admin
	// （经 system.admin 下发）。这是“成员集群规则不得含动词通配”的唯一例外（RFC 0001 §10.3）；Hub 类型
	// 与受限档的集群不下发（RFC 0001 §9.5，RFC 0002 §13.3），角色状态里报 ClusterAdminNotOnHub。
	// +optional
	BindClusterAdmin bool `json:"bindClusterAdmin,omitempty"`
}

// 内置全局角色。角色 r 展开成平台组 matr:global:<r>（RFC 0001 §10.2）。
const (
	// GlobalRolePlatformAdmin 是平台管理员。
	GlobalRolePlatformAdmin = "platform-admin"
	// GlobalRolePlatformViewer 是平台只读。
	GlobalRolePlatformViewer = "platform-viewer"
)

// BuiltinGlobalRoles 是 v0.3.0-alpha.1 的两个内置全局角色：alpha 的组展开（internal/authserver）只认它们，
// 随新的组展开一起退役。
var BuiltinGlobalRoles = []string{GlobalRolePlatformAdmin, GlobalRolePlatformViewer}

// GlobalRoleGroup 返回全局角色 role 展开成的平台组（RFC 0001 §10.2）。
func GlobalRoleGroup(role string) string { return "matr:global:" + role }

// GlobalRole 是平台级角色。1.0 内四级角色都是集群级的定义，只由平台管理员管理，内置角色随版本发布；
// 租户只能创建绑定，不能自定义角色（RFC 0001 §10.1、§17 第 2 条，决定 H-2）。
//
// 范围：集群级（RFC 0001 §10.1、§14）。
//
// 依据：总体设计 4.3 租户层级表、4.3“角色的作用域与组名”、第 6 节；RFC 0001 §10.1、§10.2、
// §10.3、§14。
//
// 名字是 DNS 标签（至多 63 个字符）：它是组名 matr:global:<角色> 的一段，组名的长度上限靠它
// （RFC 0001 §10.2）。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=gr
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="role name must be a DNS label (at most 63 characters)"
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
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
	Status RoleStatus `json:"status,omitempty"`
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
