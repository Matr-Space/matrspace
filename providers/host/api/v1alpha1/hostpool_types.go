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

// HostPoolSpec 是 HostPool 的期望状态。
type HostPoolSpec struct {
	// TODO(RFC 0004 §4.4)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：allowedClusters、
	// enrollment.approval、reuseAcrossClusters、reclaimPolicy、remediation（auto、maxConcurrent）、
	// bootstrap.allowCustomCommands、network.vipRanges、network.bgp、preflight.allowOutOfMatrix。
}

// HostPoolStatus 是 HostPool 的观测状态，由控制器写。
type HostPoolStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §4.4)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// HostPool 是一组主机及其入网、认领、复用、回收、修复策略；一台主机只属于一个池。
//
// 范围：集群级（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.4、§21、附录 B.2。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hp）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hp
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostPool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostPoolSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostPoolStatus `json:"status,omitempty"`
}

// HostPoolList 是 HostPool 的列表。
//
// +kubebuilder:object:root=true
type HostPoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostPool `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostPool{}, &HostPoolList{}))
}
