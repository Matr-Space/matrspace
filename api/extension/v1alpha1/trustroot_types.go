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

// TrustRootSpec 是 TrustRoot 的期望状态。
type TrustRootSpec struct {
	// TODO(RFC 0003 §4.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：displayName、keys[]
	// （id、publicKey、notAfter）、names（允许签名的扩展名模式）、allowClusterAdmin、
	// transparencyLog。
}

// TrustRootStatus 是 TrustRoot 的观测状态，由控制器写。
type TrustRootStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §4.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// TrustRoot 是信任根配置：一个对象代表一个签名者（一个组织或一套密钥），含公钥、私有 CA
// 与身份约束；只有平台管理员能改，扩展是否受信据此判定。
//
// 范围：集群级（RFC 0003 §4.2、§15）。
//
// 依据：总体设计 4.7、第 6 节；RFC 0003 §4.2、§4.5、§4.7、§15、附录 B.3。
//
// 名称已按 RFC 定稿（RFC 0003 §15，决定 H-7）；字段与短名（trt）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=trt
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type TrustRoot struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec TrustRootSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status TrustRootStatus `json:"status,omitempty"`
}

// TrustRootList 是 TrustRoot 的列表。
//
// +kubebuilder:object:root=true
type TrustRootList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TrustRoot `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&TrustRoot{}, &TrustRootList{}))
}
