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

// HostActionSpec 是 HostAction 的期望状态。
type HostActionSpec struct {
	// TODO(RFC 0004 §4.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：hostRef（名字与
	// UID）、action（ReleaseReservation、ConfirmReclaim、ConfirmRetire、ReleaseClaim）、
	// observedGeneration（发起者看到的 Host 代数）、epoch（sequence, id）。
}

// HostActionStatus 是 HostAction 的观测状态，由控制器写。
type HostActionStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §4.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：Executed 或
	// Rejected 及原因、执行时间。
}

// HostAction 是人对一台主机的一次动作：解除预留、确认回收、确认报废，
// 以及只在恢复后可用的修正。控制器写的字段不让人直接改，人的意图写成这个请求对象，
// 由控制器核对后执行。
//
// 范围：集群级（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.3、§17.5、§21、附录 B.7。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hact）随实现写定，以 RFC 定稿文
// 本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hact
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostAction struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostActionSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostActionStatus `json:"status,omitempty"`
}

// HostActionList 是 HostAction 的列表。
//
// +kubebuilder:object:root=true
type HostActionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostAction `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostAction{}, &HostActionList{}))
}
