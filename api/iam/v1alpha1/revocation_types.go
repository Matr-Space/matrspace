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
	// 不受它影响。
	RevocationUser RevocationType = "User"
	// RevocationGrant 撤销一条授权记录签发的全部令牌。
	RevocationGrant RevocationType = "Grant"
	// RevocationToken 撤销单个令牌，或标记一次性凭据已使用。
	RevocationToken RevocationType = "Token"
)

// RevocationSpec 是 Revocation 的期望状态，创建后不可变：改动一条撤销等于部分取消撤销。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
// +kubebuilder:validation:XValidation:rule="self.type == 'User' || !has(self.notBefore)",message="notBefore is only allowed for type User"
type RevocationSpec struct {
	// Type 是撤销的对象。
	Type RevocationType `json:"type"`

	// Subject 是对应的标识：会话 ID、用户 UID、授权记录标识（族 ID）、令牌的 jti 或一次性凭据的标识。
	// 只存标识，不存令牌。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Subject string `json:"subject"`

	// NotBefore 只用于 User：早于这个时刻签发的会话、访问令牌与刷新令牌族一律无效。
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

// Revocation 是撤销列表的一个条目：一个会话、一个用户在某时刻之前签发的全部凭据、
// 一条授权记录签发的全部令牌，或单个令牌；也用作一次性凭据的“已使用”标记。条目有 TTL，
// 对象数由 ResourceQuota 给出硬上限。
//
// 对象名由 RevocationName 算出：同一主体重复撤销即 AlreadyExists，视为成功；一次性标记以“直接创建，
// 创建成功才放行”实现（RFC 0001 §8.3）。
//
// 范围：带命名空间，放在 matr-identity（RFC 0001 §8.1、§8.3）。
//
// 依据：总体设计 4.2、4.6、第 6 节；RFC 0001 §8.1、§8.3、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=rvk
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
