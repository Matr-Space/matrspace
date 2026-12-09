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

// HostMachineTemplateSpec 是 HostMachineTemplate 的期望状态。
type HostMachineTemplateSpec struct {
	// TODO(RFC 0004 §4.5)：模板的 metadata（契约允许的 labels、annotations）接入 Cluster API
	// 时补；spec 不可变由 hub 准入策略强制。

	// Template 是据以创建 HostMachine 的模板（Cluster API 契约要求的 spec.template.spec）。
	Template HostMachineTemplateResource `json:"template"`
}

// HostMachineTemplateResource 是 HostMachineTemplate 里描述的 HostMachine。
type HostMachineTemplateResource struct {
	// Spec 是按本模板创建的 HostMachine 的 spec。
	Spec HostMachineSpec `json:"spec"`
}

// HostMachineTemplateStatus 是 HostMachineTemplate 的观测状态，由控制器写。
type HostMachineTemplateStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §4.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// HostMachineTemplate 是本 provider 的 InfraMachineTemplate：节点池的主机选择条件，
// 不带任何按主机的数据；spec 创建后不可变，改动走“新建模板 + 改引用”。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.2、§4.5、§21。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hmt）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hmt
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostMachineTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostMachineTemplateSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostMachineTemplateStatus `json:"status,omitempty"`
}

// HostMachineTemplateList 是 HostMachineTemplate 的列表。
//
// +kubebuilder:object:root=true
type HostMachineTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostMachineTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostMachineTemplate{}, &HostMachineTemplateList{}))
}
