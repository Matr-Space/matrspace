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

// RevocationSpec 是 Revocation 的期望状态。
type RevocationSpec struct {
	// TODO(RFC 0001 §8.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：spec.type
	// （Session、User、Grant、Token）、spec.subject（只存标识，不存令牌）、spec.notBefore（仅 User
	// 类型）、spec.expiresAt。
}

// RevocationStatus 是 Revocation 的观测状态，由控制器写。
type RevocationStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §8.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。
	// 打印列：记录类对象，没有控制器写条件，所以不设 Ready 列；spec.type 与 spec.expiresAt 定下后
	// 加 Type、Expires 列（RFC 0001 §8.3）。
}

// Revocation 是撤销列表的一个条目：一个会话、一个用户在某时刻之前签发的全部凭据、
// 一条授权记录签发的全部令牌，或单个令牌；也用作一次性凭据的“已使用”标记。条目有 TTL，
// 对象数由 ResourceQuota 给出硬上限。
//
// 范围：带命名空间，放在 matr-identity（RFC 0001 §8.1、§8.3）。
//
// 依据：总体设计 4.2、4.6、第 6 节；RFC 0001 §8.1、§8.3、§14。
//
// 名称已按 RFC 定稿（RFC 0001 §8.3、§14，决定 H-2）；字段与短名（rvk）随实现写定，以 RFC 定稿文本为
// 准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=rvk
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Revocation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec RevocationSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status RevocationStatus `json:"status,omitempty"`
}

// RevocationList 是 Revocation 的列表。
//
// +kubebuilder:object:root=true
type RevocationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Revocation `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Revocation{}, &RevocationList{}))
}
