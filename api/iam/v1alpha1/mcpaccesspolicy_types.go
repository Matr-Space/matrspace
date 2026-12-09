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

// MCPAccessPolicySpec 是 MCPAccessPolicy 的期望状态。
type MCPAccessPolicySpec struct {
	// TODO(RFC 0001 §12.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：spec.targets、
	// spec.priority、spec.read.allow、spec.write.enabled（按集群的写开关，§12.2）、
	// spec.write.allow、spec.clients[]、spec.approval.requireDistinctApprover。读方向的排除取允许清
	// 单（RFC 0001 §12.1，决定 D-5）。
}

// MCPAccessPolicyStatus 是 MCPAccessPolicy 的观测状态，由控制器写。
type MCPAccessPolicyStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §12.1)：status 只留 observedGeneration、匹配的集群数、未下发的集群数与
	// Ready 条件；逐集群的结果写进平台 Cluster 的 MCPPolicyApplied 条件。
}

// MCPAccessPolicy 是 MCP 路径的权限上限的承载对象，含按集群的写开关。只有平台管理员能写，
// 修改要求重新认证，也不可经 mcp 通道修改。它编译成 mcp impersonator
// 的授权与按客户端匹配的准入策略。
//
// 范围：集群级（RFC 0001 §12.1、§14）。
//
// 依据：总体设计 4.9 A、第 6 节；RFC 0001 §12.1、§12.2、§14。
//
// 名称已按 RFC 定稿（RFC 0001 §12.1、§14，决定 H-2）；字段与短名（mcpap）随实现写定，以 RFC 定稿文
// 本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=mcpap
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type MCPAccessPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec MCPAccessPolicySpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status MCPAccessPolicyStatus `json:"status,omitempty"`
}

// MCPAccessPolicyList 是 MCPAccessPolicy 的列表。
//
// +kubebuilder:object:root=true
type MCPAccessPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MCPAccessPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&MCPAccessPolicy{}, &MCPAccessPolicyList{}))
}
