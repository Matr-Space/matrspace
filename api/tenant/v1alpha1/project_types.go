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

// ProjectSpec 是 Project 的期望状态。
type ProjectSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// TODO(RFC 0001 §10.5；租户规格 §13.3、§7.4)：保留命名空间与集群授权改由 hub 的准入策略
	// matr-tenant-project-references 在写入时校验（计划 P3.C），（集群, 命名空间）的唯一归属改由
	// NamespaceClaim 保证（计划 P2.6）。导入已有命名空间以后加。

	// Environments 是项目的环境：每个环境是一个（集群, 命名空间）。当前由项目控制器校验：命名空间是
	// 保留的、集群不是 Hub 类型、或同名命名空间已属于别的项目时，该环境报 Failed；只新建命名空间，不导入
	// 已有的。
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Environments []ProjectEnvironment `json:"environments,omitempty"`

	// TODO(RFC 0002 §6.5)：项目控制器改为经 NamespaceClaim 与租户分片下发（计划 P2.6）之后才按
	// EnvironmentDeletionPolicy 处理。

	// EnvironmentDeletionPolicy 决定环境被移除或项目被删除时环境命名空间怎样处理。Retain（默认）保留
	// 命名空间与其中的工作负载，标为已停用（matrspace.com/state=disabled），由平台管理员决定清理；
	// Delete 让 agent 删除命名空间（RFC 0002 §6.5 的显式删除）。
	//
	// 当前项目控制器还不读这个字段：移除环境或删除项目仍直接删除 hub 上的环境命名空间，取值是什么都
	// 一样。
	// +kubebuilder:default=Retain
	// +optional
	EnvironmentDeletionPolicy EnvironmentDeletionPolicy `json:"environmentDeletionPolicy,omitempty"`
}

// EnvironmentDeletionPolicy 是环境命名空间的删除策略。
//
// +kubebuilder:validation:Enum=Retain;Delete
type EnvironmentDeletionPolicy string

const (
	// EnvironmentDeletionRetain 保留命名空间，标为已停用。
	EnvironmentDeletionRetain EnvironmentDeletionPolicy = "Retain"
	// EnvironmentDeletionDelete 删除命名空间。
	EnvironmentDeletionDelete EnvironmentDeletionPolicy = "Delete"
)

// 下面的不可变规则写在列表元素上：listType=map 的元素按键（环境名）与旧值对应，转换规则只对同名环境生效。
// namespace 是可选字段，所以先比较“有没有”再比较值，不把规则写在字段上（可选字段上的转换规则不管设置与
// 清除，RFC 0002 附录 A 第 19 条）。规则里不写空串字面量：gofmt 会把文档注释里的两个单引号改成弯引号。

// ProjectEnvironment 是项目的一个环境。
//
// 环境的集群与命名空间写入后不可变：环境按名字对应，同名环境的 cluster 与 namespace（含“为空取默认
// 名”）都不能改。要换，先移除该环境，再以新的集群或命名空间加回来（RFC 0001 §10.2 的“待确认”也这样
// 重新确认）。
//
// +kubebuilder:validation:XValidation:rule="self.cluster == oldSelf.cluster && has(self.__namespace__) == has(oldSelf.__namespace__) && (!has(self.__namespace__) || self.__namespace__ == oldSelf.__namespace__)",message="cluster and namespace of an environment are immutable; remove the environment and add it again"
type ProjectEnvironment struct {
	// Name 是环境名，如 dev、prod。
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=20
	Name string `json:"name"`

	// Cluster 是平台 Cluster 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=50
	Cluster string `json:"cluster"`

	// Namespace 是环境在该集群上的命名空间。为空时取 <企业空间>-<项目>-<环境名>。不能以 matr-、
	// kube- 开头，也不能是 default（保留命名空间不能被 Project 引用，总体设计 4.3）。
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ProjectStatus 是 Project 的观测状态，由控制器写。
type ProjectStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并：Ready，以及 ProjectCondition* 常量列出的几种（RFC 0001 §14）。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// HubNamespace 是项目在 hub 上的命名空间 matr-proj-<项目 UID>，放项目级绑定与项目范围的对象
	// （RFC 0001 §10.1）。
	// +optional
	HubNamespace string `json:"hubNamespace,omitempty"`

	// Environments 是各环境的观测状态。
	// +listType=map
	// +listMapKey=name
	// +optional
	Environments []ProjectEnvironmentStatus `json:"environments,omitempty"`
}

// ProjectEnvironmentStatus 是一个环境的观测状态。
type ProjectEnvironmentStatus struct {
	// Name 是环境名。
	Name string `json:"name"`
	// Cluster 是平台 Cluster 的名字。
	Cluster string `json:"cluster"`
	// ClusterUID 是认领时平台 Cluster 的 metadata.uid（RFC 0001 §10.2“名字不复用”）。
	// +optional
	ClusterUID string `json:"clusterUID,omitempty"`
	// Namespace 是实际使用的命名空间。
	Namespace string `json:"namespace"`
	// Claim 是认领该（集群, 命名空间）的 NamespaceClaim 的名字。
	// +optional
	Claim string `json:"claim,omitempty"`
	// Phase 是 Pending、Ready、Failed 或 Disabled（见 EnvironmentPhase* 常量），只供展示。
	// +optional
	Phase string `json:"phase,omitempty"`
	// Reason 是 Phase 的机器可读原因，例如 BudgetExhausted、ClusterNotAcceptingEnvironments。
	// +optional
	Reason string `json:"reason,omitempty"`
	// Message 说明 Phase 的原因。
	// +optional
	Message string `json:"message,omitempty"`
}

// 环境的阶段。
const (
	// EnvironmentPhasePending：还没有下发完成。
	EnvironmentPhasePending = "Pending"
	// EnvironmentPhaseReady：命名空间与绑定已在目标集群上生效。
	EnvironmentPhaseReady = "Ready"
	// EnvironmentPhaseFailed：下发不了，原因见 Reason 与 Message。
	EnvironmentPhaseFailed = "Failed"
	// EnvironmentPhaseDisabled：集群授权已收回，或环境已移除而命名空间按 Retain 保留。
	EnvironmentPhaseDisabled = "Disabled"
)

// Project 的条件类型与原因（RFC 0001 §14 的条件表）。
const (
	// ProjectConditionNamespacesClaimed 表示各环境的（集群, 命名空间）都已认领；被别的 Project 占用时为
	// False，原因 ProjectReasonConflict。
	ProjectConditionNamespacesClaimed = "NamespacesClaimed"
	// ProjectConditionEnvironmentsConfirmed 表示各环境引用的集群仍是认领时的那个；集群 UID 变了时为
	// False，原因 ProjectReasonClusterUIDChanged，该环境不再渲染，直到移除后重新加入。
	ProjectConditionEnvironmentsConfirmed = "EnvironmentsConfirmed"
	// ProjectConditionExtensionObjectsRendered 表示扩展声明的命名空间级对象都渲染成功（RFC 0001
	// §10.6）；失败时原因 ProjectReasonInvalid。
	ProjectConditionExtensionObjectsRendered = "ExtensionObjectsRendered"

	// ProjectReasonConflict：（集群, 命名空间）已被别的 Project 认领。
	ProjectReasonConflict = "Conflict"
	// ProjectReasonClusterUIDChanged：环境引用的集群名已对应另一个 Cluster。
	ProjectReasonClusterUIDChanged = "ClusterUIDChanged"
	// ProjectReasonInvalid：扩展对象渲染后不合法。
	ProjectReasonInvalid = "Invalid"
)

// 环境命名空间上的标签（总体设计 4.3：命名空间归属）。
const (
	// LabelProjectEnvironment 标记项目环境命名空间，值为 "true"。hub 在成员路径上的写权限只落在带
	// 这个标签、由项目控制器创建的命名空间里（RFC 0001 §9.5）。
	LabelProjectEnvironment = "matrspace.com/project-environment"
	// LabelWorkspace 是企业空间名。
	LabelWorkspace = "matrspace.com/workspace"
	// LabelProject 是项目名。
	LabelProject = "matrspace.com/project"
	// LabelEnvironment 是环境名。
	LabelEnvironment = "matrspace.com/environment"
	// AnnotationProjectUID 是认领命名空间的 Project 的 metadata.uid。
	AnnotationProjectUID = "matrspace.com/project-uid"
)

// Project 是项目：hub 上的逻辑对象，映射到 1..N 个（集群, 命名空间），即“环境”。
// 每个项目在 hub 上另有命名空间 matr-proj-<项目 UID>，放项目级绑定与项目范围的对象。
//
// 范围：带命名空间，放在所属企业空间的 matr-ws-<企业空间>（总体设计 4.3；RFC 0001
// §10.1）。
//
// 依据：总体设计 4.3、第 6 节；RFC 0001 §10.1、§10.2、§10.5、§14。
//
// 名字是至多 40 个字符的 DNS 标签：它进组名 matr:project:<企业空间>:<项目>:<角色> 与环境命名空间的默认名
// （RFC 0001 §10.2）。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=proj
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 40",message="project name must be at most 40 characters"
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="project name must be a DNS label"
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Project struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ProjectSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ProjectStatus `json:"status,omitempty"`
}

// ProjectList 是 Project 的列表。
//
// +kubebuilder:object:root=true
type ProjectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Project `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Project{}, &ProjectList{}))
}
