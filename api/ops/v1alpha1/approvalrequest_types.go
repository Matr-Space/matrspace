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

// ApprovalRequestSpec 是 ApprovalRequest 的期望状态。
type ApprovalRequestSpec struct {
	// TODO(RFC 0001 §13)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：申请人、目标、
	// operations[]（至多 16 条，请求体合计至多 64 KiB，同一对象至多一条）、计划摘要、说明（服务端生
	// 成的摘要与申请方的理由）、requireDistinctApprover、到期时间。spec 创建后不可变，用
	// x-kubernetes-validations（self == oldSelf）强制。
}

// ApprovalRequestStatus 是 ApprovalRequest 的观测状态，由控制器写。
type ApprovalRequestStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §13)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：phase（状态
	// 机见 §13）、approvals[]、execution。RFC 0001 §14 写明 ApprovalRequest 不用条件、用阶段；脚手
	// 架按统一骨架保留 Conditions，实现时按 RFC 0001 §14 改为只用阶段。
	// 打印列：ApprovalRequest 用阶段、不用条件（RFC 0001 §13），所以不设 Ready 列；
	// phase 字段定下后加 Phase 列。
}

// ApprovalRequest 是审批对象：AI Agent 经 MCP 遇到“仅经审批”的不可逆操作时由网关生成，
// 由人在控制台以浏览器会话批准，并以执行者本人的身份经 console 通道执行；
// 平台不会自行执行已批准的操作。mcp 通道对它只可创建。
//
// 范围：带命名空间，放在目标所属作用域的 hub 命名空间：项目的 matr-proj-<项目 UID>、
// 企业空间的 matr-ws-<名>、集群的 matr-cluster-<名>、平台的 matr-platform（RFC 0001
// §13）。
//
// 依据：总体设计 4.2、4.6、4.9 A、第 6 节；RFC 0001 §12.3、§13、§14。
//
// 名称已按 RFC 定稿；字段与短名（apr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=apr
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ApprovalRequest struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ApprovalRequestSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ApprovalRequestStatus `json:"status,omitempty"`
}

// ApprovalRequestList 是 ApprovalRequest 的列表。
//
// +kubebuilder:object:root=true
type ApprovalRequestList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ApprovalRequest `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ApprovalRequest{}, &ApprovalRequestList{}))
}
