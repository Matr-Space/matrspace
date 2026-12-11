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

// 本文件放四级角色、四种绑定与 RoleTemplate 共用的类型（RFC 0001 §10.1–§10.3）。

// 不直接用 rbacv1.PolicyRule：一是 api module 只依赖 k8s.io/apimachinery（groupversion_info.go）；二是
// RoleTemplate 上的 CEL 要逐条遍历规则里的列表，列表没有上限时 apiserver 估算的规则开销会超出预算，所以
// 这里给每个列表与字符串加了上限。

// PolicyRule 是一条 RBAC 规则，字段与 JSON 名同 rbac.authorization.k8s.io/v1 的 PolicyRule，编译器原样
// 转成 rbacv1.PolicyRule。规则的形状照 Kubernetes RBAC 的校验：资源规则必须有 apiGroups 与 resources，
// 非资源规则只能有 nonResourceURLs。
//
// +kubebuilder:validation:XValidation:rule="has(self.nonResourceURLs) ? (!has(self.apiGroups) && !has(self.resources) && !has(self.resourceNames)) : (has(self.apiGroups) && has(self.resources))",message="a rule either lists apiGroups and resources, or only nonResourceURLs"
type PolicyRule struct {
	// Verbs 是动词。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=64
	Verbs []string `json:"verbs"`

	// APIGroups 是 API 组，"" 为核心组。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MaxLength=253
	// +optional
	APIGroups []string `json:"apiGroups,omitempty"`

	// Resources 是资源，或“资源/子资源”。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +optional
	Resources []string `json:"resources,omitempty"`

	// ResourceNames 把规则限定到这些对象名。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +optional
	ResourceNames []string `json:"resourceNames,omitempty"`

	// NonResourceURLs 是非资源路径。RoleTemplate 的两部分规则都不允许它（见 RoleTemplateSpec）。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=512
	// +optional
	NonResourceURLs []string `json:"nonResourceURLs,omitempty"`
}

// RoleLevel 是角色的作用域级别（RFC 0001 §10.1）。
//
// +kubebuilder:validation:Enum=Global;Cluster;Workspace;Project
type RoleLevel string

const (
	// RoleLevelGlobal 是平台级（GlobalRole）。
	RoleLevelGlobal RoleLevel = "Global"
	// RoleLevelCluster 是集群级（MemberClusterRole）。
	RoleLevelCluster RoleLevel = "Cluster"
	// RoleLevelWorkspace 是企业空间级（WorkspaceRole）。
	RoleLevelWorkspace RoleLevel = "Workspace"
	// RoleLevelProject 是项目级（ProjectRole）。
	RoleLevelProject RoleLevel = "Project"
)

// RoleKind 是四种角色资源的 kind。
//
// +kubebuilder:validation:Enum=GlobalRole;MemberClusterRole;WorkspaceRole;ProjectRole
type RoleKind string

const (
	// RoleKindGlobal 对应 RoleLevelGlobal。
	RoleKindGlobal RoleKind = "GlobalRole"
	// RoleKindMemberCluster 对应 RoleLevelCluster。
	RoleKindMemberCluster RoleKind = "MemberClusterRole"
	// RoleKindWorkspace 对应 RoleLevelWorkspace。
	RoleKindWorkspace RoleKind = "WorkspaceRole"
	// RoleKindProject 对应 RoleLevelProject。
	RoleKindProject RoleKind = "ProjectRole"
)

// Level 返回角色 kind 对应的级别；未知的 kind 返回空串。
func (k RoleKind) Level() RoleLevel {
	switch k {
	case RoleKindGlobal:
		return RoleLevelGlobal
	case RoleKindMemberCluster:
		return RoleLevelCluster
	case RoleKindWorkspace:
		return RoleLevelWorkspace
	case RoleKindProject:
		return RoleLevelProject
	}
	return ""
}

// RoleSpec 是四种角色共有的字段，以 inline 方式嵌进各自的 Spec。
//
// 角色的内容 = Templates 里列出的 RoleTemplate，加上 spec.aggregateTo 指向本角色的 RoleTemplate；由 RBAC
// 编译控制器在 hub 上展平后编译，hub 与成员集群两侧都不用聚合规则（RFC 0001 §10.3，决定 H-2）。
type RoleSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Templates 是本角色包含的 RoleTemplate 的名字。级别不含本角色级别的模板不参与编译，角色的 Ready
	// 条件报 TemplateLevelMismatch。
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +optional
	Templates []string `json:"templates,omitempty"`
}

// RoleStatus 是四种角色共用的观测状态，由 RBAC 编译控制器写。
type RoleStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。Ready 的原因见 RoleReason* 常量。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// EffectiveTemplates 是实际参与编译的 RoleTemplate 名，已排序。
	// +optional
	EffectiveTemplates []string `json:"effectiveTemplates,omitempty"`

	// HubRuleCount 与 MemberRuleCount 是展平后 hub 规则与成员集群规则的条数，只供展示。
	// +optional
	HubRuleCount int32 `json:"hubRuleCount,omitempty"`
	// +optional
	MemberRuleCount int32 `json:"memberRuleCount,omitempty"`

	// UndeliveredClusters 是本角色没有下发到的集群（超出租户上限、Hub 类型只下发只读等，RFC 0002 §7.1、
	// §13.3），至多 50 个，多出的截断。
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=50
	// +optional
	UndeliveredClusters []UndeliveredCluster `json:"undeliveredClusters,omitempty"`
}

// UndeliveredCluster 是一个没有下发某角色的集群。
type UndeliveredCluster struct {
	// Name 是平台 Cluster 的名字。
	Name string `json:"name"`
	// Reason 是原因，见 UndeliveredReason* 常量。
	Reason string `json:"reason"`
}

// 角色 Ready 条件的原因。
const (
	// RoleReasonCompiled：角色已编译。
	RoleReasonCompiled = "Compiled"
	// RoleReasonTemplateNotFound：引用的 RoleTemplate 不存在。
	RoleReasonTemplateNotFound = "TemplateNotFound"
	// RoleReasonTemplateLevelMismatch：引用的 RoleTemplate 不允许本角色的级别。
	RoleReasonTemplateLevelMismatch = "TemplateLevelMismatch"
	// RoleReasonInvalidRules：展平后的规则不合法（例如超出编译身份能授出的范围）。
	RoleReasonInvalidRules = "InvalidRules"
)

// 角色不下发到某集群的原因。
const (
	// UndeliveredReasonExceedsTenantCeiling：规则超出租户上限，而该集群不收 system.admin。
	UndeliveredReasonExceedsTenantCeiling = "ExceedsTenantCeiling"
	// UndeliveredReasonNotReadOnlyOnHub：Hub 类型的集群只下发只读、不含敏感资源的集群级角色。
	UndeliveredReasonNotReadOnlyOnHub = "NotReadOnlyOnHub"
	// UndeliveredReasonClusterAdminNotOnHub：集群管理员绑定不下发到 Hub 类型的集群（RFC 0001 §9.5）。
	UndeliveredReasonClusterAdminNotOnHub = "ClusterAdminNotOnHub"
)

// RoleRef 指向与绑定同一级别的角色：GlobalRoleBinding 指向 GlobalRole，MemberClusterRoleBinding 指向
// MemberClusterRole，依此类推。
type RoleRef struct {
	// Name 是角色名，DNS 标签。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
}

// SubjectKind 是被绑定主体的类型。PlatformServiceAccount 在它有凭据（v0.6）时加入（RFC 0001 §10.1）。
//
// +kubebuilder:validation:Enum=User;Group
type SubjectKind string

const (
	// SubjectUser 是平台用户（User 的 metadata.name）。
	SubjectUser SubjectKind = "User"
	// SubjectGroup 是平台用户组（Group 的 metadata.name）。
	SubjectGroup SubjectKind = "Group"
)

// Subject 是被绑定的主体。
type Subject struct {
	// Kind 是 User 或 Group。
	Kind SubjectKind `json:"kind"`
	// Name 是对象名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// TODO(RFC 0001 §10.1)：防提权按 Kubernetes RBAC 的 bind 语义由准入策略 matr-iam-bind-escalation 执行
// （租户规格 §13.1，计划 P3.C），不靠本对象的字段。在那之前只有 hub 的原生 RBAC 决定谁能建、改绑定，不
// 检查绑定的角色是否超出写绑定的人自己的权限。

// RoleBindingSpec 是四种绑定共用的期望状态。谁能建、改绑定由 hub 的原生 RBAC 决定。
type RoleBindingSpec struct {
	// RoleRef 指向同一级别的角色，写入后不可变。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="roleRef is immutable"
	RoleRef RoleRef `json:"roleRef"`

	// Subjects 是被绑定的主体，按（kind, name）去重。
	// +listType=map
	// +listMapKey=kind
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=256
	Subjects []Subject `json:"subjects"`
}

// RoleBindingStatus 是绑定共用的观测状态，由控制器写。
type RoleBindingStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并：Ready；SubjectsResolved（主体都存在；不存在时原因
	// UnknownSubjects，消息列出至多 10 个）。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// 绑定的条件类型与原因。
const (
	// BindingSubjectsResolved 表示绑定的主体都存在。
	BindingSubjectsResolved = "SubjectsResolved"
	// BindingReasonUnknownSubjects：有主体不存在。
	BindingReasonUnknownSubjects = "UnknownSubjects"
)
