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

// AccessTokenSpec 是 AccessToken 的期望状态。
type AccessTokenSpec struct {
	// TODO(RFC 0001 §6.3、§14)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：密文哈希、所有
	// 者、权限范围（操作与作用域）、到期时间、签发时的 HubEpoch.spec.sequence（RFC 0001 §7.4）；
	// spec 不可变，用 x-kubernetes-validations 强制。
}

// AccessTokenStatus 是 AccessToken 的观测状态，由控制器写。
type AccessTokenStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §6.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。“最近使用时间”只进审计，不
	// 写回对象。
	// 打印列：记录类对象，没有控制器写条件，所以不设 Ready 列；所有者与到期时间定下后补列
	// （RFC 0001 §6.3）。
}

// AccessToken 是个人访问令牌在 hub 上的记录：只存哈希，明文只在签发响应里出现一次。
// 它经网关的自有端点签发，不能用“创建一个 CR”的方式签发，因为明文不能进 etcd。
//
// 范围：带命名空间（RFC 0001 §9.1 网关权限表写“所在命名空间”）；放在哪个命名空间 RFC 0001 没有写
// 明，随实现写定，以 RFC 定稿文本为准。
//
// 依据：总体设计 4.2“密钥与令牌状态”、第 6 节；RFC 0001 §6.3、§7.4、§9.1、§14。
//
// 名称已按 RFC 定稿；字段与短名（at）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=at
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type AccessToken struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec AccessTokenSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status AccessTokenStatus `json:"status,omitempty"`
}

// AccessTokenList 是 AccessToken 的列表。
//
// +kubebuilder:object:root=true
type AccessTokenList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AccessToken `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&AccessToken{}, &AccessTokenList{}))
}
