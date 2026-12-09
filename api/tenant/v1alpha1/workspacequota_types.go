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

// WorkspaceQuotaSpec 是 WorkspaceQuota 的期望状态。
type WorkspaceQuotaSpec struct {
	// TODO(RFC 0001 §10.6、§14)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：spec.hard；
	// spec.allocations[]（列表类型为 map，键为 project、cluster、namespace）。
}

// WorkspaceQuotaStatus 是 WorkspaceQuota 的观测状态，由控制器写。
type WorkspaceQuotaStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：用量汇总；条
	// 件 AllocationsValid（原因 OverTotal）。
}

// WorkspaceQuota 是企业空间的配额总额与切分：hub 把总额切成每个（集群, 命名空间）的
// ResourceQuota 份额下发，只校验份额之和不超过总额，并汇总用量用于展示。
//
// 范围：带命名空间，放在 matr-ws-<企业空间>（RFC 0001 §14 命名空间表）。
//
// 依据：总体设计 4.3“配额与默认策略”、第 6 节；RFC 0001 §10.6、§14。
//
// 名称已按 RFC 定稿；字段与短名（wsq）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=wsq
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type WorkspaceQuota struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec WorkspaceQuotaSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status WorkspaceQuotaStatus `json:"status,omitempty"`
}

// WorkspaceQuotaList 是 WorkspaceQuota 的列表。
//
// +kubebuilder:object:root=true
type WorkspaceQuotaList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []WorkspaceQuota `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&WorkspaceQuota{}, &WorkspaceQuotaList{}))
}
