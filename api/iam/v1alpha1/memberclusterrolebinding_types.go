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

// MemberClusterRoleBindingStatus 是 MemberClusterRoleBinding 的观测状态，由控制器写。
type MemberClusterRoleBindingStatus struct {
	RoleBindingStatus `json:",inline"`

	// ClusterUID 是控制器第一次调谐时所在集群（matr-cluster-<集群> 对应的平台 Cluster）的 metadata.uid，
	// 写入后不可改（CRD 校验）。组展开只在它等于当前 Cluster 的 UID 时采信这条绑定：同名重建的集群不继承
	// 旧集群上的绑定（RFC 0001 §10.2“名字不复用”）。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	ClusterUID string `json:"clusterUID,omitempty"`
}

// status.clusterUID 的不可变规则写在对象的根上，不写在 status 上：status 是可选的，写在 status 上的转换规则
// 在 status 整个删掉时不求值，“先清空 status、再写别的 UID”两步就绕过了。绑定的防提权检查（租户规格
// §13.1）只看 spec 的写入，经 status 子资源把旧绑定指到同名重建的集群不过它，所以由 CRD 自己挡。

// MemberClusterRoleBinding 把集群级角色绑定到主体（User、Group；PlatformServiceAccount 在 v0.6）。
// 成员集群里的绑定只指向平台组 matr:cluster:<集群>:<角色>，用户加入或退出角色只改变断言里的组声明。
//
// 范围：带命名空间，放在 matr-cluster-<集群>（RFC 0001 §10.1）。
//
// 依据：总体设计第 6 节、4.3；RFC 0001 §10.1、§10.2、§10.3、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=mcrb
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.status) || !has(oldSelf.status.clusterUID) || (has(self.status) && has(self.status.clusterUID) && self.status.clusterUID == oldSelf.status.clusterUID)",message="status.clusterUID is immutable once set"
// +kubebuilder:printcolumn:name="Role",type="string",JSONPath=".spec.roleRef.name"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type MemberClusterRoleBinding struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：roleRef 的不可变规则写在 spec.roleRef 上，spec 能整个删掉的话就能绕过它。

	// Spec 是期望状态，roleRef 指向一个 MemberClusterRole。
	Spec RoleBindingSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status MemberClusterRoleBindingStatus `json:"status,omitempty"`
}

// MemberClusterRoleBindingList 是 MemberClusterRoleBinding 的列表。
//
// +kubebuilder:object:root=true
type MemberClusterRoleBindingList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MemberClusterRoleBinding `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&MemberClusterRoleBinding{}, &MemberClusterRoleBindingList{}))
}
