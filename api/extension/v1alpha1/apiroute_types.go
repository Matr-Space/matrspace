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

// APIRouteSpec 是 APIRoute 的期望状态。
type APIRouteSpec struct {
	// TODO(RFC 0003 §8.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：路由表（路径、方
	// 法、后端、对应的权限点、scope）、suspended。
}

// APIRouteStatus 是 APIRoute 的观测状态，由控制器写。
type APIRouteStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §8.1)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// APIRoute 是一个扩展的全部 /ext 路由：每个扩展一个对象，对象名等于扩展名，
// 由扩展控制器按元数据的 apiRoutes 生成，只有控制器能写。
//
// 范围：集群级（RFC 0003 §8.1）。
//
// 依据：总体设计 4.7、第 6 节；RFC 0003 §8.1、§8.5、§15。
//
// 名称已按 RFC 定稿；字段与短名（apirt）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=apirt
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type APIRoute struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec APIRouteSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status APIRouteStatus `json:"status,omitempty"`
}

// APIRouteList 是 APIRoute 的列表。
//
// +kubebuilder:object:root=true
type APIRouteList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []APIRoute `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&APIRoute{}, &APIRouteList{}))
}
