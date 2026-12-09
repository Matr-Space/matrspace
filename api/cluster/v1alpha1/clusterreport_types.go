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

// ClusterReportSpec 是 ClusterReport 的期望状态。
type ClusterReportSpec struct {
	// TODO(RFC 0002 §6.9、§6.10)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：从
	// Recovery.spec.clusters[] 镜像来的本集群放行（纪元与方式）；orphanDecisions[]（以对象 UID 与
	// hub 纪元为键）；漂移修正开关的 hub 侧默认值。
}

// ClusterReportStatus 是 ClusterReport 的观测状态，由控制器写。
type ClusterReportStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §6.10)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：集群画像、
	// agent（版本、契约版本、档位、证书、公钥集与信任包版本）、能力（受限 impersonation 的探测结
	// 果）、时钟、缓存、下发（暂停、代数倒退、孤儿）、About API 冲突。
}

// ClusterReport 是 agent 的状态上报：status 由 agent 写，spec 由集群控制器写（放行镜像、
// 孤儿处置决定、漂移修正开关的 hub 侧默认值）。agent 读不到也写不了平台 Cluster，
// 上报一律先落在这里，再由集群控制器汇总进 Cluster 的 status。
//
// 范围：带命名空间，每个集群命名空间 matr-cluster-<名> 一个，对象名为 report（RFC 0002
// §6.10、§15）。
//
// 依据：总体设计 4.4；RFC 0002 §5.4、§6.9、§6.10、§12.6、§15；RFC 0001 §7.4、§9.3、§14。
//
// 名称已按 RFC 定稿；字段与短名（pclr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=pclr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ClusterReport struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ClusterReportSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ClusterReportStatus `json:"status,omitempty"`
}

// ClusterReportList 是 ClusterReport 的列表。
//
// +kubebuilder:object:root=true
type ClusterReportList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterReport `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ClusterReport{}, &ClusterReportList{}))
}
