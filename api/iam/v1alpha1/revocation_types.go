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

// RevocationType 是撤销的对象（RFC 0001 §8.3）。
//
// +kubebuilder:validation:Enum=Session;User;Grant;Token
type RevocationType string

const (
	// RevocationSession 撤销一个会话。
	RevocationSession RevocationType = "Session"
	// RevocationUser 撤销一个用户在 notBefore 之前签发的全部会话、访问令牌与刷新令牌族。个人访问令牌
	// 不受它影响。同一用户可以有多条，以 notBefore 最晚的为准（决定 K-104）。
	RevocationUser RevocationType = "User"
	// RevocationGrant 撤销一条授权记录签发的全部令牌。
	RevocationGrant RevocationType = "Grant"
	// RevocationToken 撤销单个令牌，或标记一次性凭据已使用。
	RevocationToken RevocationType = "Token"
)

// RevocationSpec 是 Revocation 的期望状态，创建后不可变：改动一条撤销等于部分取消撤销。要把一个用户的
// notBefore 往后移，另建一条 User 条目（UserRevocationName，决定 K-104）。
//
// User 条目必须带 notBefore：没有它的条目，读者无从判断是“什么都不撤”还是“全部都撤”。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
// +kubebuilder:validation:XValidation:rule="self.type == 'User' || !has(self.notBefore)",message="notBefore is only allowed for type User"
// +kubebuilder:validation:XValidation:rule="self.type != 'User' || has(self.notBefore)",message="notBefore is required for type User"
type RevocationSpec struct {
	// Type 是撤销的对象。
	Type RevocationType `json:"type"`

	// Subject 是对应的标识：会话 ID、用户 UID、授权记录标识（族 ID）、令牌的 jti 或一次性凭据的标识。
	// 只存标识，不存令牌。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Subject string `json:"subject"`

	// NotBefore 只用于 User，且 User 必填：早于这个时刻签发的会话、访问令牌与刷新令牌族一律无效。只存到
	// 秒，所以写入方把撤销时刻向上取整到整秒，同一秒里早于撤销签发的凭据也算无效（失败方向是撤得多）。
	// +optional
	NotBefore *metav1.Time `json:"notBefore,omitempty"`

	// ExpiresAt 是条目自己的到期时间，取被撤销对象的自然到期时间；到期由控制器回收。
	ExpiresAt metav1.Time `json:"expiresAt"`

	// Reason 是原因，见 RevocationReason* 常量。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`
}

// 撤销的原因。
const (
	RevocationReasonLogout          = "Logout"
	RevocationReasonAdminRevoke     = "AdminRevoke"
	RevocationReasonPasswordChanged = "PasswordChanged"
	RevocationReasonReplayDetected  = "ReplayDetected"
	RevocationReasonClientRevoked   = "ClientRevoked"
	RevocationReasonOneTimeUsed     = "OneTimeUsed"
	// RevocationReasonHeartbeat 只用于心跳对象 RevocationHeartbeatName。
	RevocationReasonHeartbeat = "Heartbeat"
)

// RevocationHeartbeatName 是撤销列表心跳对象的名字：controller-manager 定期改它的注解，网关据此判断
// 撤销列表的缓存是否新鲜（RFC 0001 §8.3“缓存的新鲜度”）。回收控制器不删它。
const RevocationHeartbeatName = "heartbeat"

// RevocationStatus 是 Revocation 的观测状态。
type RevocationStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// TODO(RFC 0001 §8.1、§8.3；决定 K-18、K-42)：撤销条目只该由网关与控制器写、删：hub 代理对
// revocations 回 403（计划 P2.3），准入策略 matr-identity-state-protect 拒绝别的身份写（计划 P3.C）；
// 对象数由 ResourceQuota matr-identity-objects 封顶（计划 P3.C）。这些都还没有：现在 chart 的
// platform-admin 对 iam 组有 *，hub 代理也放行整个 iam 组，经 /apis 能删撤销条目，等于取消撤销。

// Revocation 是撤销列表的一个条目：一个会话、一个用户在某时刻之前签发的全部凭据、
// 一条授权记录签发的全部令牌，或单个令牌；也用作一次性凭据的“已使用”标记。条目有 TTL，
// 到期由控制器回收。
//
// 对象名由 RevocationName 算出：同一主体重复撤销即 AlreadyExists，视为成功；一次性标记以“直接创建，
// 创建成功才放行”实现（RFC 0001 §8.3）。User 条目的名字由 UserRevocationName 算出，带 notBefore 的
// Unix 秒，同一用户再撤销是新对象；名字的形状与后缀由 CRD 对照 spec.notBefore 校验，写入方误用不带时刻的
// 名字会得到 Invalid，而不是悄悄得到 AlreadyExists（决定 K-104）。
//
// 范围：带命名空间，放在 matr-identity（RFC 0001 §8.1、§8.3）。
//
// 依据：总体设计 4.2、4.6、第 6 节；RFC 0001 §8.1、§8.3、§14；决定 K-104。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=rvk
// +kubebuilder:validation:XValidation:rule="self.spec.type != 'User' || (has(self.spec.notBefore) && self.metadata.name.matches('^user-[0-9a-f]{40}-[0-9]{1,10}$') && int(self.metadata.name.substring(46)) == int(self.spec.notBefore))",message="the name of a User revocation must be user-<40 hex>-<spec.notBefore in Unix seconds> (UserRevocationName)"
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".spec.type"
// +kubebuilder:printcolumn:name="Expires",type="date",JSONPath=".spec.expiresAt"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Revocation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：不可变规则写在 spec 上，spec 能整个删掉的话就能绕过它。

	// Spec 是期望状态。
	Spec RevocationSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status RevocationStatus `json:"status,omitempty"`
}

// RevocationList 是 Revocation 的列表。
//
// +kubebuilder:object:root=true
type RevocationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Revocation `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Revocation{}, &RevocationList{}))
}
