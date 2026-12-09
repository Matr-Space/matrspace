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

// NamespaceClaimSpec 是 NamespaceClaim 的期望状态。
type NamespaceClaimSpec struct {
	// TODO(RFC 0001 §10.5)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：cluster（名字、
	// clusterID、平台 Cluster 的 metadata.uid）、namespace、project（企业空间与名字）、imported；
	// spec 不可变。
}

// NamespaceClaimStatus 是 NamespaceClaim 的观测状态，由控制器写。
type NamespaceClaimStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §10.5)：其余状态字段随实现写定，以 RFC 定稿文本为准。
	// 打印列：记录类对象，没有控制器写条件，所以不设 Ready 列；认领方字段定下后补列
	// （RFC 0001 §10.5）。
}

// NamespaceClaim 是（集群, 命名空间）归属的唯一性声明，对象名为 <集群 ID>.<命名空间>；由
// etcd 的对象名唯一性保证一个（集群, 命名空间）在全平台至多属于一个 Project。
// 租户控制器先创建声明，创建成功才渲染下发。
//
// 范围：集群级（RFC 0001 §10.5、§14）。
//
// 依据：总体设计 4.3“命名空间归属与引用校验”；RFC 0001 §10.5、§14；RFC 0002 §6.5。
//
// 名称已按 RFC 定稿（RFC 0001 §10.5、§14，决定 H-2）；字段与短名（nsc）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=nsc
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type NamespaceClaim struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec NamespaceClaimSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status NamespaceClaimStatus `json:"status,omitempty"`
}

// NamespaceClaimList 是 NamespaceClaim 的列表。
//
// +kubebuilder:object:root=true
type NamespaceClaimList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NamespaceClaim `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&NamespaceClaim{}, &NamespaceClaimList{}))
}
