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

// SupportBundleSpec 是 SupportBundle 的期望状态。
type SupportBundleSpec struct {
	// TODO(RFC 0002 §14)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：targets（hub、集群选
	// 择器或名字、自建集群的主机）、since、redaction（默认 standard）、requester（准入策略要求它等
	// 于创建者）、retention（默认 7 天）。
}

// SupportBundleStatus 是 SupportBundle 的观测状态，由控制器写。
type SupportBundleStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：逐目标的进度
	// 与产物的引用。
}

// SupportBundle 是一次支持包采集：按目标展开为各集群的 CollectionTask 与主机的
// CollectDiagnostics 操作。采集结果是文件，存进内置仓库或 hub 的持久卷，不进 etcd。
//
// 范围：集群级（RFC 0002 §14）。
//
// 依据：总体设计 10.3、第 6 节；RFC 0002 §14。
//
// 名称已按 RFC 定稿；字段与短名（sb）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=sb
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type SupportBundle struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec SupportBundleSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status SupportBundleStatus `json:"status,omitempty"`
}

// SupportBundleList 是 SupportBundle 的列表。
//
// +kubebuilder:object:root=true
type SupportBundleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SupportBundle `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&SupportBundle{}, &SupportBundleList{}))
}
