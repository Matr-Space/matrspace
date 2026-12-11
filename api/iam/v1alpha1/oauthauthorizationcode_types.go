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

// OAuthAuthorizationCodeSpec 是一个授权码（候选 B，验证 4）。
//
// 兑换以 resourceVersion 为前置条件把 Used 置真，etcd 保证并发兑换只有一个成功（决定 H-6）。置真而不
// 删除，是为了重放时还能按 RequestID 找到并撤销它签出的授权记录；对象到期后由回收控制器删除。所以除
// 了 used 与 usedAt，其余字段创建后不变，已用的码也不能改回未用。
//
// +kubebuilder:validation:XValidation:rule="self.clientID == oldSelf.clientID && self.subject == oldSelf.subject && self.requestID == oldSelf.requestID && self.expiresAt == oldSelf.expiresAt && self.request == oldSelf.request",message="only used and usedAt may change"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.used) || !oldSelf.used || (has(self.used) && self.used)",message="a used authorization code cannot be marked unused"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.usedAt) || (has(self.usedAt) && self.usedAt == oldSelf.usedAt)",message="usedAt is immutable once set"
type OAuthAuthorizationCodeSpec struct {
	// ClientID 是 OAuthClient 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	ClientID string `json:"clientID"`

	// Subject 是令牌的主体 matr:user:<用户名>。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=320
	Subject string `json:"subject"`

	// RequestID 是授权请求 ID，即它兑换出的授权记录的族 ID。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	RequestID string `json:"requestID"`

	// ExpiresAt 是到期时间（签发后 60 秒，RFC 0001 §8.2）。
	ExpiresAt metav1.Time `json:"expiresAt"`

	// Used 为 true 表示已兑换。
	// +optional
	Used bool `json:"used,omitempty"`

	// UsedAt 是兑换时间。
	// +optional
	UsedAt *metav1.Time `json:"usedAt,omitempty"`

	// Request 是授权库对授权请求的序列化（含 PKCE 挑战、授予的范围与会话的附加信息），内容由网关的适配
	// 层决定。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=16384
	Request string `json:"request"`
}

// OAuthAuthorizationCode 是授权码。对象名由 OAuthAuthorizationCodeName 从授权库给的码签名算出，不含码本
// 身。没有 status。
//
// 范围：带命名空间，放在 matr-identity（RFC 0001 §8.1、§14）。
//
// 依据：总体设计 4.2、第 6 节；RFC 0001 §8.1、§8.2、§14；验证 4，决定 H-6、H-7。
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Client",type="string",JSONPath=".spec.clientID"
// +kubebuilder:printcolumn:name="Used",type="boolean",JSONPath=".spec.used"
// +kubebuilder:printcolumn:name="Expires",type="date",JSONPath=".spec.expiresAt"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type OAuthAuthorizationCode struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是授权码的内容。
	Spec OAuthAuthorizationCodeSpec `json:"spec"`
}

// OAuthAuthorizationCodeList 是 OAuthAuthorizationCode 的列表。
//
// +kubebuilder:object:root=true
type OAuthAuthorizationCodeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthAuthorizationCode `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&OAuthAuthorizationCode{}, &OAuthAuthorizationCodeList{}))
}
