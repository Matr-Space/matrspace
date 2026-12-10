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

// GlobalRoleBindingSpec 是 GlobalRoleBinding 的期望状态。
type GlobalRoleBindingSpec struct {
	// RoleRef 指向一个 GlobalRole，写入后不可变。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="roleRef is immutable"
	RoleRef GlobalRoleRef `json:"roleRef"`

	// Subjects 是被绑定的主体。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=256
	Subjects []Subject `json:"subjects"`

	// TODO(RFC 0001 §10.1)：防提权按 Kubernetes RBAC 的 bind 语义由准入策略执行，不靠本对象的字段，
	// 随 RBAC 编译实现补上。
}

// GlobalRoleRef 指向一个 GlobalRole。
type GlobalRoleRef struct {
	// Name 是 GlobalRole 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`
}

// SubjectKind 是被绑定主体的类型。
//
// +kubebuilder:validation:Enum=User;Group
type SubjectKind string

const (
	// SubjectUser 是平台用户（User 的 metadata.name）。
	SubjectUser SubjectKind = "User"
	// SubjectGroup 是平台用户组（Group 的 metadata.name）。
	SubjectGroup SubjectKind = "Group"
)

// Subject 是被绑定的主体。
type Subject struct {
	// Kind 是 User 或 Group。
	Kind SubjectKind `json:"kind"`
	// Name 是对象名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// GlobalRoleBindingStatus 是 GlobalRoleBinding 的观测状态，由控制器写。
type GlobalRoleBindingStatus struct {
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

// GlobalRoleBinding 把平台级角色绑定到主体（User、Group、PlatformServiceAccount）。
// 成员集群里的绑定只指向平台组 matr:global:<角色>，
// 用户加入或退出角色只改变断言里的组声明。
//
// 范围：集群级（RFC 0001 §10.1）。
//
// 依据：总体设计 4.3 租户层级表、4.3、第 6 节；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// 名称已按 RFC 定稿；字段与短名（grb）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=grb
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type GlobalRoleBinding struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec GlobalRoleBindingSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status GlobalRoleBindingStatus `json:"status,omitempty"`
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
