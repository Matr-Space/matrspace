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

// IdentityProviderSpec 是 IdentityProvider 的期望状态。
type IdentityProviderSpec struct {
	// TODO(RFC 0001 §8.4)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：类型与连接参数；
	// LDAP 的绑定账号与重查周期；上游 OIDC 的“保存上游刷新令牌”开关；客户端密钥的 Secret 引用
	// （Secret 在 matr-identity）。
}

// IdentityProviderStatus 是 IdentityProvider 的观测状态，由控制器写。
type IdentityProviderStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §8.4)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// IdentityProvider 是本地用户之外的身份来源配置：LDAP、上游 OIDC；Dex
// 只作联邦上游的可选连接器。钉钉、企业微信、飞书的身份连接器排在 1.0 之后。
//
// 范围：集群级（平台级配置，由平台管理员管理；RFC 未写明范围，脚手架时按平台级取集群级，随实现写
// 定，以 RFC 定稿文本为准）。
//
// 依据：总体设计 4.2“身份来源”、第 6 节；RFC 0001 §6.10、§8.4、§12.3。
//
// 名称已按 RFC 定稿；字段与短名（idp）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=idp
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type IdentityProvider struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec IdentityProviderSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status IdentityProviderStatus `json:"status,omitempty"`
}

// IdentityProviderList 是 IdentityProvider 的列表。
//
// +kubebuilder:object:root=true
type IdentityProviderList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []IdentityProvider `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&IdentityProvider{}, &IdentityProviderList{}))
}
