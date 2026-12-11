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

// GroupSpec 是 Group 的期望状态。
type GroupSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Members 是本地成员：User 的名字。
	// +listType=set
	// +kubebuilder:validation:MaxItems=1000
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +optional
	Members []string `json:"members,omitempty"`

	// ExternalGroups 是映射进本组的上游组（RFC 0001 §8.4）：上游组只经这里的显式映射进入平台。只在
	// User.spec.identities（上游身份源）实现之后才参与组展开，在那之前不起作用。改动在 RFC 0001 §6.10
	// 的重新认证清单内。
	// +listType=map
	// +listMapKey=identityProvider
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	// +optional
	ExternalGroups []ExternalGroup `json:"externalGroups,omitempty"`
}

// ExternalGroup 是一个上游组。
type ExternalGroup struct {
	// IdentityProvider 是 IdentityProvider 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	IdentityProvider string `json:"identityProvider"`

	// Name 是上游的组名（LDAP 的组 DN，或上游 OIDC 的 groups 声明里的值）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Name string `json:"name"`
}

// GroupStatus 是 Group 的观测状态，由控制器写。
type GroupStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// Group 是平台用户组，可作角色绑定的主体。上游组只经平台用户组上显式的映射进入平台，
// 没有映射的上游组不产生任何权限。
//
// 平台用户组不直接出现在断言里：它只是绑定的主体，展开后变成角色组（RFC 0001 §10.2，决定 H-2）。
//
// 范围：集群级（总体设计 4.3 租户层级表：平台级 CR）。
//
// 依据：总体设计 4.3、第 6 节；RFC 0001 §8.4、§10.1、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=grp
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Group struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec GroupSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status GroupStatus `json:"status,omitempty"`
}

// GroupList 是 Group 的列表。
//
// +kubebuilder:object:root=true
type GroupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Group `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Group{}, &GroupList{}))
}
