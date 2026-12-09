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

// ClusterTemplateSpec 是 ClusterTemplate 的期望状态。
type ClusterTemplateSpec struct {
	// TODO(RFC 0004 §18)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：集群形状（阶段二起引
	// 用一个 ClusterClass）；spec.components[]（name、category、extension.name 与
	// extension.version、storage）；默认策略（MachineHealthCheck 参数、节点池策略、备份策略、审计策
	// 略档位、时间源与 DNS）；适用的平台版本与 Kubernetes 次版本。
}

// ClusterTemplateStatus 是 ClusterTemplate 的观测状态，由控制器写。
type ClusterTemplateStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §18)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// ClusterTemplate 是集群模板：ClusterClass + 组件清单 + 默认策略，
// 随它版本化成员集群的基础组件（CNI、控制面 VIP、Service 负载均衡、默认存储驱动等）。
// 阶段一还没有集群模板，组件清单是固定的，用同一结构随内核发布。
//
// 范围：集群级（RFC 0004 附录 B.8 的示例不带命名空间）。
//
// 依据：总体设计 3.2“交付形态”、4.5、第 6 节；RFC 0004 §16、§18、§21、附录 B.8。
//
// 名称已按 RFC 定稿；字段与短名（pclt）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=pclt
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ClusterTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ClusterTemplateSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ClusterTemplateStatus `json:"status,omitempty"`
}

// ClusterTemplateList 是 ClusterTemplate 的列表。
//
// +kubebuilder:object:root=true
type ClusterTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ClusterTemplate{}, &ClusterTemplateList{}))
}
