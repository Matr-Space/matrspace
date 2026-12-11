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

// RoleTemplateSpec 是 RoleTemplate 的期望状态。
//
// 两部分规则各有一条 CEL：
//   - 成员集群规则不得含动词通配、escalate、bind、impersonate 以及 impersonate:、impersonate-on: 开头的
//     动词（RFC 0001 §10.3），也不得用 API 组或资源的通配、非资源路径：成员集群的租户应用身份既没有
//     全部资源的 *，也没有 escalate，带通配的规则下发不了（RFC 0002 §7.1、§7.2 护栏 3）。平台集群管理
//     员这唯一的例外不走模板，见 GlobalRoleSpec.BindClusterAdmin。
//   - hub 规则只能落在平台的 API 组与可观测的虚拟资源组（RFC 0001 §10.1“对 hub 平台资源的规则”、
//     §11.3），不得含 impersonate 类动词与非资源路径。Cluster API 的资源（RFC 0004 §21）与扩展的
//     *.ext.matrspace.com 随生命周期扩展与扩展框架加进来。
//
// 级别与聚合目标的一致性也在这里校验；spec.templates 引用的一致性跨对象，由编译器在角色状态里报告。
//
// +kubebuilder:validation:XValidation:rule="!has(self.memberRules) || self.memberRules.all(r, !has(r.nonResourceURLs) && (!has(r.apiGroups) || r.apiGroups.all(g, g != '*')) && (!has(r.resources) || r.resources.all(x, x != '*' && !x.startsWith('*/'))) && r.verbs.all(v, v != '*' && v != 'escalate' && v != 'bind' && v != 'impersonate' && !v.startsWith('impersonate:') && !v.startsWith('impersonate-on:')))",message="memberRules must not use nonResourceURLs, wildcard apiGroups/resources, or the verbs *, escalate, bind, impersonate, impersonate:*, impersonate-on:*"
// +kubebuilder:validation:XValidation:rule="!has(self.hubRules) || self.hubRules.all(r, !has(r.nonResourceURLs) && has(r.apiGroups) && r.apiGroups.all(g, g in ['iam.matrspace.com', 'tenant.matrspace.com', 'cluster.matrspace.com', 'extension.matrspace.com', 'delivery.matrspace.com', 'ops.matrspace.com', 'observability.matrspace.com']) && r.verbs.all(v, v != 'impersonate' && !v.startsWith('impersonate:') && !v.startsWith('impersonate-on:')))",message="hubRules may only grant platform API groups and must not use nonResourceURLs or impersonate verbs"
// +kubebuilder:validation:XValidation:rule="!has(self.aggregateTo) || self.aggregateTo.all(t, (t.kind == 'GlobalRole' && 'Global' in self.levels) || (t.kind == 'MemberClusterRole' && 'Cluster' in self.levels) || (t.kind == 'WorkspaceRole' && 'Workspace' in self.levels) || (t.kind == 'ProjectRole' && 'Project' in self.levels))",message="every aggregateTo target must be a role of a level listed in levels"
type RoleTemplateSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Levels 是允许包含本模板的角色级别。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	Levels []RoleLevel `json:"levels"`

	// AggregateTo 是本模板要并入的角色（RFC 0003 §7.6 的 spec.aggregateTo[]）：效果与在这些角色的
	// spec.templates 里列出本模板相同。
	// +listType=map
	// +listMapKey=kind
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	// +optional
	AggregateTo []RoleTemplateTarget `json:"aggregateTo,omitempty"`

	// HubRules 是对 hub 平台资源的规则（RFC 0001 §10.1）。
	// +kubebuilder:validation:MaxItems=64
	// +optional
	HubRules []PolicyRule `json:"hubRules,omitempty"`

	// MemberRules 是对成员集群 Kubernetes 资源的规则（RFC 0001 §10.1）。
	// +kubebuilder:validation:MaxItems=64
	// +optional
	MemberRules []PolicyRule `json:"memberRules,omitempty"`
}

// RoleTemplateTarget 是 RoleTemplate 要并入的一个角色。
type RoleTemplateTarget struct {
	// Kind 是角色的 kind。
	Kind RoleKind `json:"kind"`

	// Name 是角色名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
}

// RoleTemplateStatus 是 RoleTemplate 的观测状态，由 RBAC 编译控制器写。
type RoleTemplateStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并：Ready 的原因是 Valid 或 Invalid。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// RoleTemplate Ready 条件的原因。
const (
	// RoleTemplateReasonValid：模板可以参与编译。
	RoleTemplateReasonValid = "Valid"
	// RoleTemplateReasonInvalid：模板不能参与编译（例如规则超出编译身份能授出的范围），消息写明原因。
	RoleTemplateReasonInvalid = "Invalid"
)

// RoleTemplate 是角色内容的组成单元：四级角色的内容都由 RoleTemplate 组成。
// 规则分两部分：对 hub 平台资源的规则，对成员集群 Kubernetes 资源的规则。扩展可以自带
// RoleTemplate，每条扩展路由与每个 MCP 工具都对应一个 RoleTemplate 权限点。
//
// 范围：集群级（RFC 0003 §10.1：声明式资源都是集群级，扩展带的对象名以 <扩展名>. 开头）。所以模板名
// 不像角色名那样限为 DNS 标签（决定 K-105）：模板只在 hub 上展平进角色，名字不进组名，也不进成员集群的
// 对象名。
//
// 依据：总体设计 4.3“授权”、4.7、4.9 A、第 6 节；RFC 0001 §10.1、§10.3；RFC 0003 §5.4、
// §7.6、§10.1。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=rtpl
// +kubebuilder:printcolumn:name="Levels",type="string",JSONPath=".spec.levels"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type RoleTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	Spec RoleTemplateSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status RoleTemplateStatus `json:"status,omitempty"`
}

// RoleTemplateList 是 RoleTemplate 的列表。
//
// +kubebuilder:object:root=true
type RoleTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RoleTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&RoleTemplate{}, &RoleTemplateList{}))
}
