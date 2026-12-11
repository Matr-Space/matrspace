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

// GlobalRoleBinding 把平台级角色绑定到主体（User、Group；PlatformServiceAccount 在 v0.6）。
// 成员集群里的绑定只指向平台组 matr:global:<角色>，用户加入或退出角色只改变断言里的组声明。
//
// 范围：集群级（RFC 0001 §10.1）。
//
// 依据：总体设计 4.3 租户层级表、4.3、第 6 节；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=grb
// +kubebuilder:printcolumn:name="Role",type="string",JSONPath=".spec.roleRef.name"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type GlobalRoleBinding struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：roleRef 的不可变规则写在 spec.roleRef 上，spec 能整个删掉的话就能绕过它。

	// Spec 是期望状态，roleRef 指向一个 GlobalRole。
	Spec RoleBindingSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status RoleBindingStatus `json:"status,omitempty"`
}

// GlobalRoleBindingList 是 GlobalRoleBinding 的列表。
//
// +kubebuilder:object:root=true
type GlobalRoleBindingList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GlobalRoleBinding `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&GlobalRoleBinding{}, &GlobalRoleBindingList{}))
}
