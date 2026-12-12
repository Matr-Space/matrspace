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

// HostActionType 是人对主机的一次动作（RFC 0004 §4.3“人的动作经 HostAction”）。
//
// +kubebuilder:validation:Enum=ReleaseReservation;ConfirmReclaim;ConfirmRetire;ReleaseClaim
type HostActionType string

const (
	// HostActionReleaseReservation 解除预留，主机转入待回收（原因 Released）。
	HostActionReleaseReservation HostActionType = "ReleaseReservation"
	// HostActionConfirmReclaim 确认回收：清除数据后回池（PendingReclaim、PendingDecision 时）。
	HostActionConfirmReclaim HostActionType = "ConfirmReclaim"
	// HostActionConfirmRetire 确认报废：身份退役，不清除数据。
	HostActionConfirmRetire HostActionType = "ConfirmRetire"
	// HostActionReleaseClaim 只在 hub 恢复后可用（RFC 0004 §17.5），随恢复流程在 v0.6 实现；v0.3.0 的
	// CRD 拒绝它。留在枚举里，是为了让拒绝原因说清楚，而不是一句“不在枚举里”。
	HostActionReleaseClaim HostActionType = "ReleaseClaim"
)

// HostActionSpec 是一次动作。创建后整个 spec 不可变：动作是一次性的请求，要改就新建一个。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
// +kubebuilder:validation:XValidation:rule="self.action != 'ReleaseClaim'",message="ReleaseClaim is only available after a hub restore (v0.6)"
type HostActionSpec struct {
	// HostRef 是目标 Host 的名字与 UID；UID 与执行时不同即拒绝（HostUIDMismatch）。
	HostRef HostRef `json:"hostRef"`

	// Action 是动作。
	Action HostActionType `json:"action"`

	// ObservedGeneration 是发起者看到的 Host 的 metadata.generation；与执行时不同即拒绝
	// （GenerationMismatch），防止对着过期的页面确认。
	// +kubebuilder:validation:Minimum=1
	ObservedGeneration int64 `json:"observedGeneration"`

	// Epoch 是发起时的 hub 纪元；两个字段与执行时有一个不同即作废（EpochMismatch，RFC 0004 §17.5）。
	Epoch EpochRef `json:"epoch"`
}

// HostActionPhase 是动作的结果。
//
// +kubebuilder:validation:Enum=Executed;Rejected
type HostActionPhase string

const (
	// HostActionExecuted 是已执行。
	HostActionExecuted HostActionPhase = "Executed"
	// HostActionRejected 是被拒绝，原因写在 status.reason。
	HostActionRejected HostActionPhase = "Rejected"
)

// Rejected 时 status.reason 的取值（生命周期规格 §8.4.6）。
const (
	HostActionReasonHostNotFound       = "HostNotFound"
	HostActionReasonHostUIDMismatch    = "HostUIDMismatch"
	HostActionReasonGenerationMismatch = "GenerationMismatch"
	HostActionReasonEpochMismatch      = "EpochMismatch"
	HostActionReasonNotApplicable      = "NotApplicable"
	HostActionReasonHostUnreachable    = "HostUnreachable"
)

// HostActionStatus 是动作的结果，由 provider 写。provider 在执行时间 7 天后删除 HostAction（RFC 0004
// §4.3“执行后 7 天删除”）。
type HostActionStatus struct {
	// Phase 是结果。
	// +optional
	Phase HostActionPhase `json:"phase,omitempty"`

	// Reason 是 Rejected 的原因。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message 是给人看的说明。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Message string `json:"message,omitempty"`

	// ExecutionTime 是执行或拒绝的时间。
	// +optional
	ExecutionTime *metav1.Time `json:"executionTime,omitempty"`
}

// HostAction 是人对一台主机的一次动作：解除预留、确认回收、确认报废（以及 v0.6 的恢复后修正）。
// 控制器写的 Host 字段不让人直接改，人的意图写成单独的请求对象，由 provider 核对 Host 的 UID、
// generation 与 hub 纪元后执行。重新认证清单、mcp 通道的“仅经审批”和审计都可以按“创建
// HostAction 且 action 为某值”匹配（RFC 0004 §24 第 8 条）；v0.3.0 只有本地管理员能创建（准入策略 P4，
// 决定 L-11）。
//
// 范围：集群级（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.3、§17.5、§21、附录 B.7；生命周期规格 §6.3。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hac
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Host",type="string",JSONPath=".spec.hostRef.name"
// +kubebuilder:printcolumn:name="Action",type="string",JSONPath=".spec.action"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Reason",type="string",JSONPath=".status.reason"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostAction struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是动作本身。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec HostActionSpec `json:"spec"`

	// Status 是结果。
	// +optional
	Status HostActionStatus `json:"status,omitzero"`
}

// HostActionList 是 HostAction 的列表。
//
// +kubebuilder:object:root=true
type HostActionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostAction `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostAction{}, &HostActionList{}))
}
