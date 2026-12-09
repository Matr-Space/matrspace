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

// DashboardSpec 是 Dashboard 的期望状态。
type DashboardSpec struct {
	// TODO(RFC 0003 §10.4)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：scope（platform、
	// cluster、workspace、project）、title、description、placement[]、format、formatVersion、perses
	// （Perses 看板规格，datasources 必须为空）。
}

// DashboardStatus 是 Dashboard 的观测状态，由控制器写。
type DashboardStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §10.4)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// Dashboard 是看板定义：平台外壳加 Perses 内层（RFC 0003 §10.4 的方案 B）。
// 本资源只承载扩展随包带来的看板；数据源由平台注入，查询一律经可观测访问代理。
//
// 范围：集群级（RFC 0003 §10.1、§15）。租户自己创建的看板是否用带命名空间的同名 kind，
// 在可观测扩展设计里定。
//
// 依据：总体设计 4.1、4.7、第 6 节；RFC 0003 §10.1、§10.4、§15。
//
// 名称已按 RFC 定稿（RFC 0003 §15，决定 H-7）；字段与短名（dash）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=dash
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Dashboard struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec DashboardSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status DashboardStatus `json:"status,omitempty"`
}

// DashboardList 是 Dashboard 的列表。
//
// +kubebuilder:object:root=true
type DashboardList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Dashboard `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Dashboard{}, &DashboardList{}))
}
