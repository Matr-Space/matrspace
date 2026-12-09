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

// PlatformServiceAccountSpec 是 PlatformServiceAccount 的期望状态。
type PlatformServiceAccountSpec struct {
	// TODO(RFC 0001 §6.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：显示名、停用标记。
}

// PlatformServiceAccountStatus 是 PlatformServiceAccount 的观测状态，由控制器写。
type PlatformServiceAccountStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §6.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// PlatformServiceAccount 是平台服务账号：没有交互登录、没有会话的平台身份（不是
// Kubernetes ServiceAccount），供 CI 等自动化、无人值守的 AI Agent 与 ClusterProfile
// 的消费方取令牌；可作角色绑定的主体。凭据是绑定到它的 OAuthClient（client credentials）
// 或个人访问令牌。
//
// 范围：带命名空间：放在 matr-ws-<企业空间> 的归该企业空间管理，放在 matr-platform
// 的归平台管理员（RFC 0001 §6.3）。
//
// 依据：总体设计 4.2、4.4、4.9 A、第 6 节；RFC 0001 §3.1、§6.3、§14。
//
// 名称已按 RFC 定稿（RFC 0001 §6.3、§14，决定 H-2）；字段与短名（psa）随实现写定，以 RFC 定稿文本为
// 准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=psa
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type PlatformServiceAccount struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec PlatformServiceAccountSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status PlatformServiceAccountStatus `json:"status,omitempty"`
}

// PlatformServiceAccountList 是 PlatformServiceAccount 的列表。
//
// +kubebuilder:object:root=true
type PlatformServiceAccountList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []PlatformServiceAccount `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&PlatformServiceAccount{}, &PlatformServiceAccountList{}))
}
