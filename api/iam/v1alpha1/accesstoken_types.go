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

// AccessTokenSpec 是 AccessToken 的期望状态，创建后不可变（RFC 0001 §14）。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type AccessTokenSpec struct {
	// Owner 是令牌的所有者。
	Owner AccessTokenOwner `json:"owner"`

	// SecretHash 是密文的哈希 sha256:<64 位十六进制>，算法见网关的个人访问令牌实现。明文只在签发响应里
	// 出现一次，不进 etcd。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	SecretHash string `json:"secretHash"`

	// Scope 是权限范围，签发时必须显式选择，没有“全部”这个默认值（RFC 0001 §6.3）。
	Scope AccessTokenScope `json:"scope"`

	// ExpiresAt 是到期时间。
	ExpiresAt metav1.Time `json:"expiresAt"`

	// HubEpochSequence 是签发时 HubEpoch/current 的 spec.sequence（RFC 0001 §7.4）：hub 从旧备份恢复后
	// 纪元前进，早于新纪元签发的令牌一律失效。签发时还没有 HubEpoch 则为 0。
	// +kubebuilder:validation:Minimum=0
	HubEpochSequence int64 `json:"hubEpochSequence"`

	// Description 是所有者写的说明，只作展示。
	// +kubebuilder:validation:MaxLength=256
	// +optional
	Description string `json:"description,omitempty"`
}

// AccessTokenOwnerKind 是令牌所有者的类型。PlatformServiceAccount 随客户端凭据在 v0.6 加入。
//
// +kubebuilder:validation:Enum=User
type AccessTokenOwnerKind string

// AccessTokenOwnerUser 是平台用户。
const AccessTokenOwnerUser AccessTokenOwnerKind = "User"

// AccessTokenOwner 是令牌的所有者。
type AccessTokenOwner struct {
	// Kind 是所有者类型。
	Kind AccessTokenOwnerKind `json:"kind"`

	// Name 是所有者的对象名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// UID 是签发时所有者的 metadata.uid：同名重建的用户拿不到旧用户的令牌（RFC 0001 §10.2）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
}

// AccessTokenOperation 是令牌的操作范围（RFC 0001 §6.3）。
//
// +kubebuilder:validation:Enum=read;write;admin
type AccessTokenOperation string

const (
	// AccessTokenRead 只读：网关只放行读请求（计划 P2.8），hub 与成员集群的准入策略
	// matr-scope-read-deny-write 另拒绝写请求（决定 K-19，计划 P3.C）。
	AccessTokenRead AccessTokenOperation = "read"
	// AccessTokenWrite 可读写，不能做 RFC 0001 §6.10 清单内的非凭据类操作。
	AccessTokenWrite AccessTokenOperation = "write"
	// AccessTokenAdmin 另可做 RFC 0001 §6.10 清单内的非凭据类操作。
	AccessTokenAdmin AccessTokenOperation = "admin"
)

// AccessTokenScope 是令牌的权限范围：操作与作用域两个维度（RFC 0001 §6.3）。
type AccessTokenScope struct {
	// Operation 是操作范围。
	Operation AccessTokenOperation `json:"operation"`

	// Workspaces 与 Clusters 是作用域，可以组合；都为空表示不限。限定作用域时组展开只保留所选作用域
	// 的组与 matr:authenticated，不带平台级组。
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=40
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Workspaces []string `json:"workspaces,omitempty"`

	// Clusters 是平台 Cluster 的名字。
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=50
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Clusters []string `json:"clusters,omitempty"`
}

// AccessToken 的对象名与标签（网关签发时写）。
const (
	// AccessTokenNamePrefix 是对象名前缀：pat-<令牌标识>，令牌标识是明文 matr_pat_<标识>_<密文> 的中段。
	AccessTokenNamePrefix = "pat-"
	// LabelAccessTokenOwner 是所有者的对象名。
	LabelAccessTokenOwner = "iam.matrspace.com/owner"
	// LabelAccessTokenOwnerUID 是所有者的 metadata.uid，用户清理按它找令牌。
	LabelAccessTokenOwnerUID = "iam.matrspace.com/owner-uid"
)

// AccessTokenStatus 是 AccessToken 的观测状态。
type AccessTokenStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// “最近使用时间”是流水型数据，只进审计，不写回对象（RFC 0001 §6.3）。
}

// TODO(RFC 0001 §6.3、§9.1；决定 K-18、K-42、K-79)：AccessToken 只该由网关写，经 /apis 不可访问——hub
// 代理对 accesstokens 回 403（计划 P2.3），准入策略 matr-identity-state-protect 扩到 accesstokens（计划
// P3.C）；对象数由 ResourceQuota matr-identity-objects 封顶（计划 P3.C）。这些都还没有：现在 chart 的
// platform-admin 对 iam 组有 *、platform-viewer 能读，hub 代理也放行整个 iam 组，经 /apis 能读到
// secretHash，有 create 权限的人能直接建一个任意所有者的令牌。

// AccessToken 是个人访问令牌在 hub 上的记录：只存哈希，明文只在签发响应里出现一次。
// 它经网关的自有端点签发，不能用“创建一个 CR”的方式签发，因为明文不能进 etcd。
//
// 范围：带命名空间，一律放在 matr-identity（IdentityNamespace，决定 K-79）。
//
// 依据：总体设计 4.2“密钥与令牌状态”、第 6 节；RFC 0001 §6.3、§7.4、§9.1、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=at
// +kubebuilder:printcolumn:name="Owner",type="string",JSONPath=".spec.owner.name"
// +kubebuilder:printcolumn:name="Operation",type="string",JSONPath=".spec.scope.operation"
// +kubebuilder:printcolumn:name="Expires",type="date",JSONPath=".spec.expiresAt"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type AccessToken struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：不可变规则写在 spec 上，spec 能整个删掉的话就能绕过它。

	// Spec 是期望状态。
	Spec AccessTokenSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status AccessTokenStatus `json:"status,omitempty"`
}

// AccessTokenList 是 AccessToken 的列表。
//
// +kubebuilder:object:root=true
type AccessTokenList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AccessToken `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&AccessToken{}, &AccessTokenList{}))
}
