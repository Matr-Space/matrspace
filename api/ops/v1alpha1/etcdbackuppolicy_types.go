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

// EtcdBackupPolicySpec 是 EtcdBackupPolicy 的期望状态。
type EtcdBackupPolicySpec struct {
	// TODO(RFC 0004 §13.1、§13.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：周期、目标
	// （仓库的备份路径）、加密与保留。
}

// EtcdBackupPolicyStatus 是 EtcdBackupPolicy 的观测状态，由控制器写。
type EtcdBackupPolicyStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §13)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：最近一次备份
	// 的时间与结果。
}

// EtcdBackupPolicy 是一个自建集群的 etcd 备份策略：备份周期、目标与保留。
//
// 范围：带命名空间，放在 matr-capi-<集群名>；所属集群由命名空间推出，不设
// clusterRef（RFC 0004 §21）。
//
// 依据：总体设计 4.5、第 6 节；RFC 0004 §13.1、§13.2、§21。
//
// 名称已按 RFC 定稿；字段与短名（ebp）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=ebp
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type EtcdBackupPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec EtcdBackupPolicySpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status EtcdBackupPolicyStatus `json:"status,omitempty"`
}

// EtcdBackupPolicyList 是 EtcdBackupPolicy 的列表。
//
// +kubebuilder:object:root=true
type EtcdBackupPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EtcdBackupPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&EtcdBackupPolicy{}, &EtcdBackupPolicyList{}))
}
