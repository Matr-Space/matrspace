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

// EtcdRestoreSpec 是 EtcdRestore 的期望状态。
type EtcdRestoreSpec struct {
	// TODO(RFC 0004 §13.3)：字段随实现写定，以 RFC 定稿文本为准（§13.3 待原型）。脚手架时的候选：快
	// 照、wrappedKeys、approval（带纪元）。
}

// EtcdRestoreStatus 是 EtcdRestore 的观测状态，由控制器写。
type EtcdRestoreStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0004 §13.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// EtcdRestore 是一个自建集群 etcd 恢复与回滚的发起。写入要求重新认证，mcp
// 通道连审批也不开放：恢复要人在本地完成密钥包封。
//
// 范围：带命名空间，放在 matr-capi-<集群名>；所属集群由命名空间推出，不设
// clusterRef（RFC 0004 §21）。
//
// 依据：总体设计 4.5、第 6 节；RFC 0004 §12.6、§13.3、§21。
//
// 名称已按 RFC 定稿；字段与短名（ers）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=ers
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type EtcdRestore struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec EtcdRestoreSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status EtcdRestoreStatus `json:"status,omitempty"`
}

// EtcdRestoreList 是 EtcdRestore 的列表。
//
// +kubebuilder:object:root=true
type EtcdRestoreList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EtcdRestore `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&EtcdRestore{}, &EtcdRestoreList{}))
}
