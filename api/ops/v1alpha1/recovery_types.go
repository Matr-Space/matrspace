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

// RecoverySpec 是 Recovery 的期望状态。
type RecoverySpec struct {
	// TODO(RFC 0002 §12.6)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：epoch、快照时间、
	// clusters[]、hostPools[]、extensions、completed；每一项都带它所针对的纪元。
}

// RecoveryStatus 是 Recovery 的观测状态，由控制器写。
type RecoveryStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §12.6)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// Recovery 记一次 hub 恢复：它的纪元、快照时间、逐集群与逐主机池的放行、扩展子系统的放行。
// 它是放行的唯一来源，不作纪元的来源；首次安装时没有 Recovery。
//
// 范围：集群级（RFC 0002 §15）。
//
// 依据：总体设计 4.6；RFC 0002 §12.1、§12.6、§15、附录 B.8；RFC 0003 §5.13；RFC 0004
// §17.5。
//
// 名称已按 RFC 定稿；字段与短名（rcv）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=rcv
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Recovery struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec RecoverySpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status RecoveryStatus `json:"status,omitempty"`
}

// RecoveryList 是 Recovery 的列表。
//
// +kubebuilder:object:root=true
type RecoveryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Recovery `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Recovery{}, &RecoveryList{}))
}
