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

// HubEpochSpec 是 HubEpoch 的期望状态。
type HubEpochSpec struct {
	// TODO(RFC 0002 §12.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：sequence（整数，首
	// 次安装为 1，只增不减）、id（随机值，每次恢复重新生成）；对象名只能是 current 的约束。
}

// HubEpochStatus 是 HubEpoch 的观测状态，由控制器写。
type HubEpochStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §12.1)：其余状态字段随实现写定，以 RFC 定稿文本为准。
	// 打印列：单例记录，没有控制器写条件，所以不设 Ready 列；sequence 与 id 定下后补列
	// （RFC 0002 §12.1）。
}

// HubEpoch 是 hub 纪元的唯一来源：集群级单例，名为 current。其他对象上凡记纪元的，
// 一律记（sequence, id）两项；spec.sequence 同时是 RFC 0001 §7.4 的恢复代数。
//
// 范围：集群级单例，对象名为 current（RFC 0002 §12.1、§15）。
//
// 依据：总体设计 4.6；RFC 0002 §12.1、§15、附录 B.8；RFC 0001 §7.4。
//
// 名称已按 RFC 定稿；字段与短名（hep）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,path=hubepochs,shortName=hep
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HubEpoch struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HubEpochSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HubEpochStatus `json:"status,omitempty"`
}

// HubEpochList 是 HubEpoch 的列表。
//
// +kubebuilder:object:root=true
type HubEpochList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HubEpoch `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HubEpoch{}, &HubEpochList{}))
}
