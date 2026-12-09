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

// ProjectSpec 是 Project 的期望状态。
type ProjectSpec struct {
	// TODO(RFC 0001 §10.5)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：环境列表（集群、命
	// 名空间、是否导入）。引用的集群与命名空间按总体设计 4.3 的六条约束在准入层校验。
}

// ProjectStatus 是 Project 的观测状态，由控制器写。
type ProjectStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：hub 命名空间
	// 名、每个环境认领时的集群 UID；条件 NamespacesClaimed（原因 Conflict）、EnvironmentsConfirmed
	// （原因 ClusterUIDChanged）。
}

// Project 是项目：hub 上的逻辑对象，映射到 1..N 个（集群, 命名空间），即“环境”。
// 每个项目在 hub 上另有命名空间 matr-proj-<项目 UID>，放项目级绑定与项目范围的对象。
//
// 范围：带命名空间，放在所属企业空间的 matr-ws-<企业空间>（总体设计 4.3；RFC 0001
// §10.1）。
//
// 依据：总体设计 4.3、第 6 节；RFC 0001 §10.1、§10.2、§10.5、§14。
//
// 名称已按 RFC 定稿；字段与短名（proj）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=proj
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Project struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ProjectSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ProjectStatus `json:"status,omitempty"`
}

// ProjectList 是 Project 的列表。
//
// +kubebuilder:object:root=true
type ProjectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Project `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Project{}, &ProjectList{}))
}
