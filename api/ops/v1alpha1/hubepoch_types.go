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

// HubEpochName 是 HubEpoch 单例的对象名（RFC 0002 §12.1、§15）。
const HubEpochName = "current"

// EpochRef 是一个 hub 纪元。凡在别的对象上记纪元的（BundleDeployment 的 spec.epoch 与
// status.appliedEpoch、ClusterReport 上报的纪元、Recovery 与任务对象记下的决定纪元），一律记这两项，
// 来源只有 HubEpoch/current（RFC 0002 §12.1，裁定 x-20）。
//
// 比较规则：判“相同”两项都比，判“新旧”只比 Sequence。Sequence 小于本地记录时另报告纪元倒退，
// 同样按纪元变化处理。
type EpochRef struct {
	// Sequence 是纪元的序号：首次安装为 1，每次恢复取 max（快照里的值加 1，恢复时刻的 Unix 秒数），
	// 只增不减。它同时是 RFC 0001 §7.4 的“恢复代数”（裁定 x-21）。
	// +kubebuilder:validation:Minimum=1
	Sequence int64 `json:"sequence"`

	// ID 是每次恢复重新生成的随机值（12 位小写十六进制），防两次恢复撞号。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{12}$`
	ID string `json:"id"`
}

// HubEpochSpec 是当前的 hub 纪元。
//
// 只能向前走：换 id 必须同时增大 sequence。恢复围栏写的是 max（快照里的值加 1，恢复时刻的 Unix
// 秒数），比恢复出来的那份大，所以只要 hub 时钟不倒退，这条规则对恢复同样成立（RFC 0002 §12.1）。
//
// +kubebuilder:validation:XValidation:rule="self.sequence > oldSelf.sequence || (self.sequence == oldSelf.sequence && self.id == oldSelf.id)",message="the hub epoch only moves forward: a new id needs a larger sequence"
type HubEpochSpec struct {
	EpochRef `json:",inline"`
}

// HubEpochStatus 是 HubEpoch 的观测状态。RFC 0002 §12.1 没有给 HubEpoch 定状态字段，这里只留标准骨架。
type HubEpochStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// HubEpoch 是 hub 纪元的唯一来源：集群级单例，名为 current。其他对象上凡记纪元的，
// 一律记（sequence, id）两项（EpochRef）；spec.sequence 同时是 RFC 0001 §7.4 的恢复代数。
//
// 首次安装时由 matrctl（或用 Helm 安装时由集群控制器）创建，sequence 为 1；之后只有恢复围栏改它
// （RFC 0002 §12.1 第 6 步）。网关在 /agent/v1/info 里给出它；控制器写 BundleDeployment 时把它写进
// spec.epoch；agent 见到纪元变化即暂停下发。
//
// 范围：集群级单例，对象名为 current（RFC 0002 §12.1、§15）。
//
// 依据：总体设计 4.6；RFC 0002 §12.1、§15、附录 B.8；RFC 0001 §7.4。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,path=hubepochs,shortName=hep
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'current'",message="the hub epoch is a singleton named current"
// +kubebuilder:printcolumn:name="Sequence",type="integer",JSONPath=".spec.sequence"
// +kubebuilder:printcolumn:name="ID",type="string",JSONPath=".spec.id"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HubEpoch struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是当前的 hub 纪元。必填：转换规则只在新旧两边都有 spec 时求值，spec 可删的话，先删掉
	// spec 再写一个更小的 sequence 就绕过了“只向前走”。
	Spec HubEpochSpec `json:"spec"`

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
