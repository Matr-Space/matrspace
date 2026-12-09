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

// UpgradePlanSpec 是 UpgradePlan 的期望状态。
type UpgradePlanSpec struct {
	// TODO(RFC 0004 §12.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：target（目标版本元
	// 组）、scope（控制面与工作节点池）、approval（planDigest、approvedBy、epoch）、paused。
}

// UpgradePlanStatus 是 UpgradePlan 的观测状态，由控制器写。
type UpgradePlanStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §12.1、§12.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：
	// plan（计划内容与摘要）、approval.observedAt、steps（每一步的进度）；阶段含 Halted。
}

// UpgradePlan 是一个自建集群的 Kubernetes 升级计划：先出可审阅的计划，
// 批准只经控制台会话加重新认证。CRD 由内核安装，控制器在集群生命周期系统扩展里。
//
// 范围：带命名空间，放在 matr-capi-<集群名>；所属集群由命名空间推出，不设
// clusterRef（RFC 0004 §12.2、§21）。
//
// 依据：总体设计 4.5、4.9 A、第 6 节；RFC 0004 §12.1、§12.2、§18、§21、附录 B.6；RFC 0001
// §12.3。
//
// 名称已按 RFC 定稿；字段与短名（upl）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=upl
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type UpgradePlan struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec UpgradePlanSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status UpgradePlanStatus `json:"status,omitempty"`
}

// UpgradePlanList 是 UpgradePlan 的列表。
//
// +kubebuilder:object:root=true
type UpgradePlanList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []UpgradePlan `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&UpgradePlan{}, &UpgradePlanList{}))
}
