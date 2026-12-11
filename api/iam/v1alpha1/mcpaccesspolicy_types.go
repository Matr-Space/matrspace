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

// MCPAccessPolicySpec 是 MCPAccessPolicy 的期望状态（RFC 0001 §12.1）。
//
// 读方向取允许清单（决定 D-5）：清单外的资源 mcp 身份读不到，新装的 CRD 默认也读不到。内核不变量
// （Secret、连接类与 proxy 子资源、ServiceAccount 的令牌子资源等，RFC 0001 §12.3）不能被策略放开：编译器
// 不为它们生成规则并对产物再校验（计划 P3.2），hub 的准入策略另拒绝试图放开它们的对象（当前还没有，见
// MCPAccessPolicy 前的 TODO）。这里的 CEL 只挡通配。
//
// 按客户端再收窄（spec.clients[]）与审批设置（spec.approval）只对写生效，随 MCP 写在 v0.6 加入。
type MCPAccessPolicySpec struct {
	// Targets 是策略适用的目标。
	Targets MCPPolicyTargets `json:"targets"`

	// Priority 是优先级：多条策略匹配同一目标时取最大的；相同则按名字字典序取第一条。
	// +kubebuilder:validation:Minimum=0
	// +optional
	Priority int32 `json:"priority,omitempty"`

	// Read 是读方向的允许清单。
	Read MCPReadRules `json:"read"`

	// Write 是写方向：按集群的写开关与允许清单（RFC 0001 §12.2）。v0.3.0 不开放 MCP 写：编译出的上限
	// 不含任何写动词（产物的不变量校验拒绝写动词），这里的取值要到 MCP 写落地后才起作用。
	// +optional
	Write MCPWriteRules `json:"write,omitempty"`
}

// MCPPolicyTargets 是策略适用的目标。
type MCPPolicyTargets struct {
	// Hub 为 true 时适用于平台 API（hub 路径，MCP 目标名 _platform）。
	// +optional
	Hub bool `json:"hub,omitempty"`

	// Clusters 选中平台 Cluster（含 Hub 类型的 Cluster 的成员路径）。为空不选；{} 选全部。选择器只对
	// 平台管理员在 hub 上设置的标签求值（RFC 0001 §12.1）。
	// +optional
	Clusters *metav1.LabelSelector `json:"clusters,omitempty"`
}

// MCPResourceRule 是允许清单的一行：一个 API 组里的若干资源。
type MCPResourceRule struct {
	// APIGroup 是 API 组，"" 为核心组；不允许 "*"。
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self != '*'",message="apiGroup must not be a wildcard"
	APIGroup string `json:"apiGroup"`

	// Resources 是资源，或“资源/子资源”；不允许任何通配。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=128
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +kubebuilder:validation:items:XValidation:rule="self != '*' && !self.startsWith('*/') && !self.endsWith('/*')",message="resources must not contain wildcards"
	Resources []string `json:"resources"`
}

// MCPReadRules 是读方向的允许清单。
type MCPReadRules struct {
	// Allow 是允许读的资源。
	// +kubebuilder:validation:MaxItems=128
	// +optional
	Allow []MCPResourceRule `json:"allow,omitempty"`
}

// MCPWriteVerb 是写方向的动词。
//
// +kubebuilder:validation:Enum=create;update;patch;delete;deletecollection
type MCPWriteVerb string

// MCPWriteRule 是写方向允许清单的一行。
type MCPWriteRule struct {
	MCPResourceRule `json:",inline"`

	// Verbs 是允许的写动词。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=5
	Verbs []MCPWriteVerb `json:"verbs"`
}

// MCPWriteRules 是写方向。
type MCPWriteRules struct {
	// Enabled 是按集群的写开关（RFC 0001 §12.2）。
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Allow 是允许写的资源与动词。
	// +kubebuilder:validation:MaxItems=128
	// +optional
	Allow []MCPWriteRule `json:"allow,omitempty"`
}

// MCPAccessPolicyStatus 是 MCPAccessPolicy 的观测状态，由控制器写。逐集群的结果写进平台 Cluster 的
// MCPPolicyApplied 条件，免得几百个集群的下发确认都去更新同一个对象（RFC 0001 §12.1）。
type MCPAccessPolicyStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// MatchedClusters 是本策略生效的集群数。
	// +optional
	MatchedClusters int32 `json:"matchedClusters,omitempty"`

	// PendingClusters 是本策略生效、但还没有下发确认的集群数。
	// +optional
	PendingClusters int32 `json:"pendingClusters,omitempty"`

	// Conditions 是标准条件，按 type 合并：Ready。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// MCPAccessPolicyDefault 是内核默认策略的名字：匹配全部集群与 hub，随内核发布，平台管理员可改
// （RFC 0001 §12.1）。
const MCPAccessPolicyDefault = "default"

// TODO(RFC 0001 §6.10、§12.1、§12.3)：hub 的准入策略 matr-mcpaccesspolicy-invariants 拒绝试图放开内核
// 不变量的对象，matr-reauth-gated-writes 让这类对象只能在本地或带重新认证时写（MCP 规格 14.5 第 3、4 条，
// 计划 P3.C）。两条都还没有：现在对 mcpaccesspolicies 有写权限的人经 /apis 写什么都过 CRD 校验，不要求
// 重新认证，只靠编译器挡内核不变量。

// MCPAccessPolicy 是 MCP 路径的权限上限的承载对象，含按集群的写开关。只有平台管理员能写。修改要求
// 重新认证、不可经 mcp 通道修改，这两条由 hub 的准入策略执行，当前还没有。它编译成 mcp impersonator
// 的授权与按客户端匹配的准入策略。
//
// 范围：集群级（RFC 0001 §12.1、§14）。
//
// 依据：总体设计 4.9 A、第 6 节；RFC 0001 §12.1、§12.2、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=mcpap
// +kubebuilder:printcolumn:name="Priority",type="integer",JSONPath=".spec.priority"
// +kubebuilder:printcolumn:name="Write",type="boolean",JSONPath=".spec.write.enabled"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type MCPAccessPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	Spec MCPAccessPolicySpec `json:"spec"`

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
