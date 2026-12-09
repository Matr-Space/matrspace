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

// RoleTemplateSpec 是 RoleTemplate 的期望状态。
type RoleTemplateSpec struct {
	// TODO(RFC 0001 §10.1；RFC 0003 §7.6)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：hub
	// 规则、成员集群规则、聚合到哪些角色；扩展携带时的限制（例如成员集群规则只能引用本扩展列出的资
	// 源，RFC 0003 §16）。
}

// RoleTemplateStatus 是 RoleTemplate 的观测状态，由控制器写。
type RoleTemplateStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §10.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// RoleTemplate 是角色内容的组成单元：四级角色的内容都由 RoleTemplate 聚合而成。
// 规则分两部分：对 hub 平台资源的规则，对成员集群 Kubernetes 资源的规则。扩展可以自带
// RoleTemplate，每条扩展路由与每个 MCP 工具都对应一个 RoleTemplate 权限点。
//
// 范围：集群级（RFC 0003 §10.1：声明式资源都是集群级，扩展带的对象名以 <扩展名>. 开头）。
//
// 依据：总体设计 4.3“授权”、4.7、4.9 A、第 6 节；RFC 0001 §10.1、§10.3；RFC 0003 §5.4、
// §7.6、§10.1。
//
// 名称已按 RFC 定稿；字段与短名（rtpl）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=rtpl
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type RoleTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec RoleTemplateSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status RoleTemplateStatus `json:"status,omitempty"`
}

// RoleTemplateList 是 RoleTemplate 的列表。
//
// +kubebuilder:object:root=true
type RoleTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RoleTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&RoleTemplate{}, &RoleTemplateList{}))
}
