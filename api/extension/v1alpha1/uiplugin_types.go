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

// UIPluginSpec 是 UIPlugin 的期望状态。
type UIPluginSpec struct {
	// TODO(RFC 0003 §9.5)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选（都由扩展控制器
	// 写）：extensionVersion、uiDigest、layerDigest、i18nDigest、pluginJSONDigest、pluginAPI、
	// trustLevel（1.0 只有 Trusted，§6.1）、enabled、suspended。
}

// UIPluginStatus 是 UIPlugin 的观测状态，由控制器写。
type UIPluginStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §9.5)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：条件
	// Ready、Compatible。网关只读。
}

// UIPlugin 登记一个扩展的前端插件：ui 与 i18n 所在层的 digest。网关只提供 UIPlugin 登记、
// 且没有被暂停的 digest 对应的层；签名者或版本被撤销时置 suspended。
//
// 范围：集群级（RFC 0003 未写明范围；脚手架时按其余扩展生命周期对象取集群级，随实现写定，以 RFC 定
// 稿文本为准）。
//
// 依据：总体设计 4.7、4.8、第 6 节；RFC 0003 §4.7、§6.1、§9.5、§15。
//
// 名称已按 RFC 定稿；字段与短名（uip）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=uip
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type UIPlugin struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec UIPluginSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status UIPluginStatus `json:"status,omitempty"`
}

// UIPluginList 是 UIPlugin 的列表。
//
// +kubebuilder:object:root=true
type UIPluginList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []UIPlugin `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&UIPlugin{}, &UIPluginList{}))
}
