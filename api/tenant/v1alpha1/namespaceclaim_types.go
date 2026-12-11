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

// NamespaceClaimSpec 是 NamespaceClaim 的期望状态，创建后不可变（RFC 0001 §10.5 第 1 条）。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type NamespaceClaimSpec struct {
	// Cluster 是命名空间所在的集群。
	Cluster ClaimCluster `json:"cluster"`

	// Namespace 是被认领的命名空间。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Namespace string `json:"namespace"`

	// Project 是认领它的项目。
	Project ClaimProject `json:"project"`

	// TODO(RFC 0001 §10.5 第 4 条)：导入以后加；hub 的准入策略 matr-tenant-claims 拒绝 imported 为 true 的
	// 创建、只放行控制器写 NamespaceClaim（租户规格 §13.4，计划 P3.C）。在那之前 CRD 接受 true，也没有
	// 控制器处理它。

	// Imported 为 true 表示认领的是已存在的命名空间，只有平台管理员能建，且在 RFC 0001 §6.10 的重新
	// 认证清单内（RFC 0001 §10.5 第 4 条）。当前还不支持导入。
	// +optional
	Imported bool `json:"imported,omitempty"`
}

// ClaimCluster 是认领时的集群。
type ClaimCluster struct {
	// Name 是平台 Cluster 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=50
	Name string `json:"name"`

	// ClusterID 是平台 Cluster 的 spec.clusterID（RFC 0002 §4.1），也是对象名的前半段。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	ClusterID string `json:"clusterID"`

	// UID 是认领时平台 Cluster 的 metadata.uid。对象名相同而 UID 与当前 Cluster 不同的声明是接管或重建
	// 留下的残留，由控制器回收后才能重新认领（RFC 0001 §10.2）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
}

// ClaimProject 是认领命名空间的项目。
type ClaimProject struct {
	// Workspace 是企业空间名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	Workspace string `json:"workspace"`

	// Name 是项目名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	Name string `json:"name"`

	// UID 是项目的 metadata.uid：同名重建的项目不是同一个认领方。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
}

// NamespaceClaimStatus 是 NamespaceClaim 的观测状态。
type NamespaceClaimStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// NamespaceClaimName 返回（集群 ID, 命名空间）的声明名：<集群 ID>.<命名空间>。
func NamespaceClaimName(clusterID, namespace string) string { return clusterID + "." + namespace }

// NamespaceClaim 是（集群, 命名空间）归属的唯一性声明，对象名为 <集群 ID>.<命名空间>；由
// etcd 的对象名唯一性保证一个（集群, 命名空间）在全平台至多属于一个 Project。
// 租户控制器先创建声明，创建成功才渲染下发。对象名必须与 spec 一致，否则唯一性就落空了。
//
// 范围：集群级（RFC 0001 §10.5、§14）。
//
// 依据：总体设计 4.3“命名空间归属与引用校验”；RFC 0001 §10.5、§14；RFC 0002 §6.5。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=nsc
// +kubebuilder:validation:XValidation:rule="self.metadata.name == self.spec.cluster.clusterID + '.' + self.spec.__namespace__",message="name must be <spec.cluster.clusterID>.<spec.namespace>"
// +kubebuilder:printcolumn:name="Cluster",type="string",JSONPath=".spec.cluster.name"
// +kubebuilder:printcolumn:name="Namespace",type="string",JSONPath=".spec.namespace"
// +kubebuilder:printcolumn:name="Workspace",type="string",JSONPath=".spec.project.workspace"
// +kubebuilder:printcolumn:name="Project",type="string",JSONPath=".spec.project.name"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type NamespaceClaim struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：不可变规则写在 spec 上，spec 能整个删掉的话就能绕过它。

	// Spec 是期望状态。
	Spec NamespaceClaimSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status NamespaceClaimStatus `json:"status,omitempty"`
}

// NamespaceClaimList 是 NamespaceClaim 的列表。
//
// +kubebuilder:object:root=true
type NamespaceClaimList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NamespaceClaim `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&NamespaceClaim{}, &NamespaceClaimList{}))
}
