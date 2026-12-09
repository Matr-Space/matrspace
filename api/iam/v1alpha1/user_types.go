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

// UserSpec 是 User 的期望状态。
type UserSpec struct {
	// TODO(RFC 0001 §3.1、§8.4)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：登录名、邮
	// 箱、显示名；spec.identities[]（身份源、签发方、上游主体标识、组快照、同步时间，只有网关能
	// 写）；本地用户的登录时间；禁用标记。这些放在 spec 而不是 status，因为备份恢复会丢弃 status
	// （总体设计 4.6）。
}

// UserStatus 是 User 的观测状态，由控制器写。
type UserStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// User 是平台用户：本地用户，或经上游身份源（LDAP、上游 OIDC）登录时即时创建的用户。
// metadata.name 是稳定的、符合 DNS-1123 的标识；登录名、邮箱、显示名只作展示。即时创建的
// User 名字由平台从上游身份算出，不取上游声明。
//
// 范围：集群级（总体设计 4.3 租户层级表：平台级 CR；RFC 0001 §3.1）。
//
// 依据：总体设计 4.2、4.3、第 6 节；RFC 0001 §3.1、§8.4、§10.2、§14。
//
// 名称已按 RFC 定稿；字段与短名（usr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=usr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type User struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec UserSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status UserStatus `json:"status,omitempty"`
}

// UserList 是 User 的列表。
//
// +kubebuilder:object:root=true
type UserList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []User `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&User{}, &UserList{}))
}
