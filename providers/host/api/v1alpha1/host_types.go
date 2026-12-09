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

// HostSpec 是 Host 的期望状态。
type HostSpec struct {
	// TODO(RFC 0004 §4.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：管理员写的
	// hostname、pool、roles.controlPlane、network、storage、nodeAttributes、bootstrap、preflight、
	// disposition、certificatesNotBefore；只有 provider 控制器写的 hostID、identity、claim、
	// reservation、reclaim、lastCluster。
}

// HostStatus 是 Host 的观测状态，由控制器写。
type HostStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §4.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：phase
	// （Enrolling、Available、Provisioning、Provisioned、Releasing、Reserved、PendingReclaim、
	// PendingDecision、Reclaiming、Retired）、硬件与系统事实、预检结果、主机 agent 版本、证书到期时
	// 间、时钟偏差；条件 AgentConnected、IdentityVerified、PreflightPassed、ReuseAllowed、
	// ClockInSync。
}

// Host 是一台已登记的主机：平台资产，在不同集群之间回收与再认领。认领关系、预留、待回收、
// 上次服务的集群、身份指纹不能由外部重建，所以放在 spec，由 hub 准入策略限定只有 provider
// 的控制器能写；人要改变它们只能创建 HostAction。
//
// 范围：集群级（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5、第 6 节；RFC 0004 §4.1、§4.3、§5.2、§5.3、§21、附录 B.1。
//
// 名称已按 RFC 定稿（RFC 0004 §24 第 2 条，决定 H-2）；字段与短名（hst）随实现写定，以 RFC 定稿文本
// 为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hst
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Host struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec HostSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status HostStatus `json:"status,omitempty"`
}

// HostList 是 Host 的列表。
//
// +kubebuilder:object:root=true
type HostList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Host `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Host{}, &HostList{}))
}
