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

// HostMachineSpec 是 HostMachine 的期望状态。
type HostMachineSpec struct {
	// TODO(RFC 0004 §4.2、§4.5)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：模板内容（池
	// 名与标签选择器）、providerID（matr-host://<主机 ID>，Cluster API 契约必选）、hostRef。接入
	// Cluster API 时按 v1beta2 契约补齐。
}

// HostMachineStatus 是 HostMachine 的观测状态，由控制器写。
type HostMachineStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §4.2、§4.5)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：
	// initialization.provisioned（契约必选）、addresses；条件 HostClaimed、BootstrapSucceeded、
	// EndpointReachable。
}

// HostMachine 是本 provider 的 InfraMachine：一台 Machine 对应的主机。它由 Cluster API
// 从模板克隆，provider 写 providerID 与 hostRef（认领结果）。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.2、§4.4、§4.5、§21。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hm）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hm
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostMachine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostMachineSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostMachineStatus `json:"status,omitempty"`
}

// HostMachineList 是 HostMachine 的列表。
//
// +kubebuilder:object:root=true
type HostMachineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostMachine `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostMachine{}, &HostMachineList{}))
}
