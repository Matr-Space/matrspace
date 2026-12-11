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

	// TODO(RFC 0001 §10.5)：企业空间控制器解析 Clusters、写 status.clusters 与 matr-ws-<名> 上的授权标签
	// （计划 P2.6），准入策略 matr-tenant-project-references 按标签校验 Project 引用的集群（租户规格
	// §13.3，计划 P3.C）。

	// Clusters 是被授权给本企业空间放环境的平台 Cluster 的名字（总体设计 4.3 约束 3，RFC 0001 §10.5
	// 第 3 条）。为空时只有 hub（在 hub 接受新环境期间，RFC 0002 §13.3）。只有对 workspaces 有 update
	// 权限的人（平台管理员）能改，租户角色没有这个权限。收回授权时，控制器撤销该集群上属于本企业空间
	// 的绑定，命名空间与工作负载保留、环境标为已停用（RFC 0001 §10.5）。
	//
	// 按标签选择器、ClusterSet 授权（RFC 0002 §6.6）以后加。
	//
	// 当前企业空间控制器还不解析它，项目只能放在 hub 上，这里列出的集群不起作用。
	// +listType=set
	// +kubebuilder:validation:MaxItems=256
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=50
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Clusters []string `json:"clusters,omitempty"`
}

// WorkspaceClusterStatus 是一个集群对本企业空间的授权结果。
type WorkspaceClusterStatus struct {
	// Name 是平台 Cluster 的名字。
	Name string `json:"name"`

	// UID 是解析时平台 Cluster 的 metadata.uid：授权按 UID 记，同名重建的集群不继承（RFC 0001 §10.2）。
	// +optional
	UID string `json:"uid,omitempty"`

	// Authorized 为 true 时本企业空间可以在该集群上放新环境。
	Authorized bool `json:"authorized"`

	// Reason 说明没有授权的原因，见 WorkspaceClusterReason* 常量。
	// +optional
	Reason string `json:"reason,omitempty"`
}

// 集群授权结果的原因。
const (
	// WorkspaceClusterReasonNotFound：spec.clusters 里的名字没有对应的平台 Cluster。
	WorkspaceClusterReasonNotFound = "NotFound"
	// WorkspaceClusterReasonNotAcceptingEnvironments：集群不接受新环境（RFC 0002 §13.3）。
	WorkspaceClusterReasonNotAcceptingEnvironments = "NotAcceptingEnvironments"
)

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

	// Clusters 是 spec.clusters（为空时是 hub）逐个解析的授权结果。
	// +listType=map
	// +listMapKey=name
	// +optional
	Clusters []WorkspaceClusterStatus `json:"clusters,omitempty"`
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
// 名字是至多 40 个字符的 DNS 标签：它进命名空间名 matr-ws-<名>、组名 matr:workspace:<名>:<角色> 与环境
// 命名空间的默认名 <企业空间>-<项目>-<环境>（RFC 0001 §10.2）。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=ws
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 40",message="workspace name must be at most 40 characters"
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="workspace name must be a DNS label"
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
