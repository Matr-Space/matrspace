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

// WorkspaceSpec 是 Workspace 的期望状态。
type WorkspaceSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// TODO(RFC 0001 §10；RFC 0002 §6.6)：被授权可用的集群（标签选择器、ClusterSet、按名字列出，与
	// Bundle 的 targets 共用一套求值规则）随多集群实现补上。v0.3.0-alpha.1 只有 hub 一个集群，
	// 企业空间默认可用它。
}

// WorkspaceStatus 是 Workspace 的观测状态，由控制器写。
type WorkspaceStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Namespace 是企业空间在 hub 上的命名空间 matr-ws-<名>，放企业空间级绑定与 Project。
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// TODO(RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// WorkspaceNamespacePrefix 是企业空间在 hub 上的命名空间前缀（总体设计 4.3）。
const WorkspaceNamespacePrefix = "matr-ws-"

// WorkspaceNamespace 返回企业空间 ws 在 hub 上的命名空间。
func WorkspaceNamespace(ws string) string { return WorkspaceNamespacePrefix + ws }

// Workspace 是企业空间：租户边界，含成员、配额与被授权可用的集群。每个企业空间在 hub
// 上有命名空间 matr-ws-<名>，放企业空间级绑定、Project、WorkspaceQuota 与企业空间范围的
// ApprovalRequest；Workspace 对象本身不在其中。
//
// 范围：集群级（总体设计 4.3 租户层级表；与平台 Cluster 同理，先有对象才有命名空间，
// RFC 0002 §8.1）。
//
// 依据：总体设计 4.3、第 6 节；RFC 0001 §10.1、§10.2、§14；RFC 0002 §6.5、§6.6。
//
// 名称已按 RFC 定稿；字段与短名（ws）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=ws
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 40",message="workspace name must be at most 40 characters"
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Workspace struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec WorkspaceSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status WorkspaceStatus `json:"status,omitempty"`
}

// WorkspaceList 是 Workspace 的列表。
//
// +kubebuilder:object:root=true
type WorkspaceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Workspace `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Workspace{}, &WorkspaceList{}))
}
