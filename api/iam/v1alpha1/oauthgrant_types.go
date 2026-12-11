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

// OAuthGrantSpec 是一条授权记录：一个刷新令牌族的状态加同意记录（候选 A，决定 C-2，补测 S2）。
//
// 不存令牌、不存令牌哈希、不存库的请求序列化：刷新令牌是自包含的密封串，族的状态只要当前代数与轮换
// 时刻（RFC 0001 §8.2）。族属于哪个客户端与用户不会变；代数只增不减，否则重放检测会被绕过；绝对到期
// 时间是族寿命的硬上限，写入后不可改，否则轮换时顺延就能让一个族永远有效。
//
// +kubebuilder:validation:XValidation:rule="self.clientID == oldSelf.clientID && self.subject == oldSelf.subject && self.userUID == oldSelf.userUID",message="clientID, subject and userUID are immutable"
// +kubebuilder:validation:XValidation:rule="self.generation >= oldSelf.generation",message="generation must not decrease"
// +kubebuilder:validation:XValidation:rule="self.absoluteExpiresAt == oldSelf.absoluteExpiresAt",message="absoluteExpiresAt is immutable"
type OAuthGrantSpec struct {
	// ClientID 是 OAuthClient 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	ClientID string `json:"clientID"`

	// Subject 是令牌的主体 matr:user:<用户名>。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=320
	Subject string `json:"subject"`

	// UserUID 是用户的 metadata.uid。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UserUID string `json:"userUID"`

	// Generation 是当前一代刷新令牌的代数，从 1 开始，每次轮换加一。
	// +kubebuilder:validation:Minimum=1
	Generation int64 `json:"generation"`

	// RotatedAt 是签出当前一代的请求到达副本的时刻 t_c，宽限期从它算起。
	RotatedAt metav1.MicroTime `json:"rotatedAt"`

	// IdleExpiresAt 是空闲到期时间，每次轮换顺延。
	IdleExpiresAt metav1.Time `json:"idleExpiresAt"`

	// AbsoluteExpiresAt 是绝对到期时间，写入后不可改：不顺延，也不提前（要提前结束一个族，写 Grant
	// 撤销条目）。
	AbsoluteExpiresAt metav1.Time `json:"absoluteExpiresAt"`

	// Consent 是同意记录。
	Consent OAuthConsent `json:"consent"`
}

// OAuthConsent 是用户对一个客户端的同意记录（RFC 0001 §6.4）。
type OAuthConsent struct {
	// Scopes 是同意的权限范围。
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=256
	// +optional
	Scopes []string `json:"scopes,omitempty"`

	// Resources 是同意的资源（受众）。
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=512
	// +optional
	Resources []string `json:"resources,omitempty"`

	// GrantedAt 是同意的时间。
	GrantedAt metav1.Time `json:"grantedAt"`
}

// OAuthGrant 等三类授权服务器状态对象上的标签。值都是 OAuthLabelValue 算出的哈希前缀，满足标签值的长度
// 与字符限制，也不把用户名与客户端名写进标签。
const (
	// LabelOAuthUser 是用户 UID 的哈希：同意页按它与 LabelOAuthClient 列出已有的授权记录。
	LabelOAuthUser = "iam.matrspace.com/user"
	// LabelOAuthClient 是 client_id 的哈希。
	LabelOAuthClient = "iam.matrspace.com/client"
	// LabelOAuthCode 是签发该授权记录的授权码签名的哈希：并发重复兑换时，败者按它撤销胜者签出的族
	// （RFC 0001 §8.2）。
	LabelOAuthCode = "iam.matrspace.com/code"
)

// OAuthGrant 是授权记录：刷新令牌族与同意记录。对象名是族 ID，即授权请求 ID（访问令牌里的 gid）。
// 没有 status。
//
// 范围：带命名空间，放在 matr-identity（RFC 0001 §8.1、§14）。
//
// 依据：总体设计 4.2、第 6 节；RFC 0001 §6.4、§8.1、§8.2、§14；决定 C-2、H-7。
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Client",type="string",JSONPath=".spec.clientID"
// +kubebuilder:printcolumn:name="Generation",type="integer",JSONPath=".spec.generation"
// +kubebuilder:printcolumn:name="Expires",type="date",JSONPath=".spec.absoluteExpiresAt"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type OAuthGrant struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是授权记录的内容。
	Spec OAuthGrantSpec `json:"spec"`
}

// OAuthGrantList 是 OAuthGrant 的列表。
//
// +kubebuilder:object:root=true
type OAuthGrantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthGrant `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&OAuthGrant{}, &OAuthGrantList{}))
}
