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

// MemberClusterRoleBindingSpec 是 MemberClusterRoleBinding 的期望状态。
type MemberClusterRoleBindingSpec struct {
	// TODO(RFC 0001 §10.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：roleRef、
	// subjects[]。防提权按 Kubernetes RBAC 的 bind 语义由准入策略执行，不靠本对象的字段。
}

// MemberClusterRoleBindingStatus 是 MemberClusterRoleBinding 的观测状态，由控制器写。
type MemberClusterRoleBindingStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §10.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// MemberClusterRoleBinding 把集群级角色绑定到主体（User、Group、PlatformServiceAccount）。
// 成员集群里的绑定只指向平台组 matr:cluster:<集群>:<角色>，
// 用户加入或退出角色只改变断言里的组声明。
//
// 范围：带命名空间，放在 matr-cluster-<集群>（RFC 0001 §10.1）。
//
// 依据：总体设计第 6 节、4.3；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// 名称已按 RFC 定稿（RFC 0001 §10.1、§14，决定 H-2）；字段与短名（mcrb）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=mcrb
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type MemberClusterRoleBinding struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec MemberClusterRoleBindingSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status MemberClusterRoleBindingStatus `json:"status,omitempty"`
}

// MemberClusterRoleBindingList 是 MemberClusterRoleBinding 的列表。
//
// +kubebuilder:object:root=true
type MemberClusterRoleBindingList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MemberClusterRoleBinding `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&MemberClusterRoleBinding{}, &MemberClusterRoleBindingList{}))
}
