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

// ProjectRoleBinding 把项目级角色绑定到主体（User、Group；PlatformServiceAccount 在 v0.6）。成员集群里
// 的绑定只指向平台组 matr:project:<企业空间>:<项目>:<角色>，用户加入或退出角色只改变断言里的组声明。项
// 目命名空间已定为每个项目在 hub 上另设的 matr-proj-<项目 UID>，备选（spec.project 加准入）不用
// （RFC 0001 §10.1、§17 第 15 条，决定 H-2）。
//
// 范围：带命名空间，放在该项目的 hub 命名空间 matr-proj-<项目 UID>（RFC 0001 §10.1）。
//
// 依据：总体设计第 6 节、4.3；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=projrb
// +kubebuilder:printcolumn:name="Role",type="string",JSONPath=".spec.roleRef.name"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ProjectRoleBinding struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：roleRef 的不可变规则写在 spec.roleRef 上，spec 能整个删掉的话就能绕过它。

	// Spec 是期望状态，roleRef 指向一个 ProjectRole。
	Spec RoleBindingSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status RoleBindingStatus `json:"status,omitempty"`
}

// ProjectRoleBindingList 是 ProjectRoleBinding 的列表。
//
// +kubebuilder:object:root=true
type ProjectRoleBindingList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ProjectRoleBinding `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ProjectRoleBinding{}, &ProjectRoleBindingList{}))
}
