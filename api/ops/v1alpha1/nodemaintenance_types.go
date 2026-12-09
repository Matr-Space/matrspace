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

// NodeMaintenanceSpec 是 NodeMaintenance 的期望状态。
type NodeMaintenanceSpec struct {
	// TODO(RFC 0004 §14.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：nodeName、action
	// （Drain、DrainAndRestart、Cordon）、release、drain（排空告警时限）。
}

// NodeMaintenanceStatus 是 NodeMaintenance 的观测状态，由控制器写。
type NodeMaintenanceStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §14.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：阶段、被驱
	// 逐与被 PDB 阻塞的 Pod 列表摘要。
}

// NodeMaintenance 是排空节点的承载对象，只用于自建集群。排空是多步的命令式过程，放不进
// ApprovalRequest；在 ApprovalRequest 里它就是一条“创建 NodeMaintenance”的写请求，
// 批准后由生命周期控制器以自身身份执行。
//
// 范围：带命名空间，放在 matr-capi-<集群名>；所属集群由命名空间推出，不设
// clusterRef（RFC 0004 §14.3、§21）。
//
// 依据：总体设计 4.5、4.9 A、第 6 节；RFC 0004 §14.3、§21；RFC 0001 §13。
//
// 名称已按 RFC 定稿；字段与短名（nmt）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=nmt
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type NodeMaintenance struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec NodeMaintenanceSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status NodeMaintenanceStatus `json:"status,omitempty"`
}

// NodeMaintenanceList 是 NodeMaintenance 的列表。
//
// +kubebuilder:object:root=true
type NodeMaintenanceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NodeMaintenance `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&NodeMaintenance{}, &NodeMaintenanceList{}))
}
