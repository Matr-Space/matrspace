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

// InstallationSpec 是 Installation 的期望状态。
type InstallationSpec struct {
	// TODO(RFC 0003 §5.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：版本与升级策略
	// （upgradePolicy.minAge）、目标集群选择器、approvedPermissions、toolsets[].approvedDigest、
	// clusterOverrides、valuesFrom、secretsFrom、includeHubCluster（RFC 0002 §6.6）、crdAdoption、
	// adopt、ui.enabled。
}

// InstallationStatus 是 Installation 的观测状态，由控制器写。
type InstallationStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §5.3、§5.14)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：阶段
	// （从条件派生）、成员集群侧的汇总（clusters）、等待批准时的完整权限申明；条件 Paused 等。
}

// Installation 是扩展的安装对象，系统扩展与普通扩展共用。对象名等于扩展名，所以一个 hub
// 内同名的扩展至多装一个。1.0 内只有平台管理员能创建与修改，创建、
// 修改与批准都要求重新认证。
//
// 范围：集群级（RFC 0003 §3.8、§5.3）。
//
// 依据：总体设计 3.2“交付形态”、4.7、第 6 节；RFC 0003 §3.8、§5.3、§5.5–§5.14、§15；
// RFC 0002 §6.6。
//
// 名称已按 RFC 定稿；字段与短名（inst）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=inst
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Installation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec InstallationSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status InstallationStatus `json:"status,omitempty"`
}

// InstallationList 是 Installation 的列表。
//
// +kubebuilder:object:root=true
type InstallationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Installation `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Installation{}, &InstallationList{}))
}
