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

// HostTaskSpec 是 HostTask 的期望状态。
type HostTaskSpec struct {
	// TODO(RFC 0004 §5.5)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：hostID、epoch
	// （sequence, id）、sequence、operation（类型化的联合体：Preflight、Remediate、StageArtifacts、
	// Bootstrap、ApplyNodeConfig、Reset、RestartService、RenewCertificates 等）、preconditions、
	// origin、deadline。
}

// HostTaskStatus 是 HostTask 的观测状态，由控制器写。
type HostTaskStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §5.5)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：completed
	// （已完成的任务对象 UID、纪元、序号）、当前操作的阶段与步骤、至多 10 条消息、已核对的制品
	// digest；结果摘要不超过 4 KiB。
	// 打印列：HostTask 与 Host 同名、每台主机一个（RFC 0004 §5.5）；主机与已完成的纪元、
	// 序号定下后补列。
}

// HostTask 放一台主机当前这一个类型化的操作，带（hub 纪元, 序号）。每台主机一个，与 Host
// 同名；只有 provider 控制器写 spec，主机 agent 只写 status。没有“执行命令”或“执行脚本”
// 的类型。
//
// 范围：带命名空间，放在 matr-hosts（RFC 0004 §4.1、§5.5）。
//
// 依据：总体设计 4.5“主机身份与入网”；RFC 0004 §4.1、§5.5、§21、附录 B.4；RFC 0002 §11.1、
// §11.5。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（htask）随实现写定，以 RFC 定稿文
// 本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=htask
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostTask struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostTaskSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostTaskStatus `json:"status,omitempty"`
}

// HostTaskList 是 HostTask 的列表。
//
// +kubebuilder:object:root=true
type HostTaskList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostTask `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostTask{}, &HostTaskList{}))
}
