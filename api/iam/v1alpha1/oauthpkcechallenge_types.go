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

// OAuthPKCEChallengeSpec 是一条 PKCE 重用记录，创建后不可变。不存挑战本身。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type OAuthPKCEChallengeSpec struct {
	// ClientID 是 OAuthClient 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	ClientID string `json:"clientID"`

	// ExpiresAt 是授权库传入的到期时间（补测 S2：签发后 60 秒）。
	ExpiresAt metav1.Time `json:"expiresAt"`
}

// OAuthPKCEChallenge 是同一客户端用过的一个 PKCE code_challenge：授权库要求原子地记录它，以拒绝重用
// （决定 C-4）。授权端点直接创建它，已存在且未到期即判重用。对象名由 OAuthPKCEChallengeName 从（客户端,
// 挑战）算出。没有 status。
//
// 范围：带命名空间，放在 matr-identity（RFC 0001 §8.1、§14）。
//
// 依据：总体设计 4.2、第 6 节；RFC 0001 §8.1、§14；决定 C-4、H-7，补测 S2。
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Client",type="string",JSONPath=".spec.clientID"
// +kubebuilder:printcolumn:name="Expires",type="date",JSONPath=".spec.expiresAt"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type OAuthPKCEChallenge struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec 必填（不带 omitempty）：不可变规则写在 spec 上，spec 能整个删掉的话就能绕过它。

	// Spec 是重用记录的内容。
	Spec OAuthPKCEChallengeSpec `json:"spec"`
}

// OAuthPKCEChallengeList 是 OAuthPKCEChallenge 的列表。
//
// +kubebuilder:object:root=true
type OAuthPKCEChallengeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthPKCEChallenge `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&OAuthPKCEChallenge{}, &OAuthPKCEChallengeList{}))
}
