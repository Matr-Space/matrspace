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

// OAuthClientSpec 是 OAuthClient 的期望状态。
type OAuthClientSpec struct {
	// TODO(RFC 0001 §14)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：spec.allowedScopes
	// （mcp:read、mcp:write、read、write、admin，候选 A（验证 11 未采用）下另有
	// mcp:toolset:<扩展名>.<工具集名>；允许 client credentials 的客户端不得有 mcp:write）；允许的资
	// 源；是否第一方；spec.tokenExchange（开关与绑定的扩展）；绑定的平台服务账号；spec.usage
	// （Interactive、Controller，RFC 0002 §9.6）。
}

// OAuthClientStatus 是 OAuthClient 的观测状态，由控制器写。
type OAuthClientStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。
}

// OAuthClient 是在内嵌授权服务器登记的 OAuth 客户端：预注册的 MCP 客户端、matrctl
// 等第一方客户端、平台服务账号的机密客户端，以及扩展控制器为申明了 identity.oauthClient
// 的扩展创建的 ext-<扩展名>。
//
// 范围：集群级（RFC 未写明范围，脚手架时取集群级，随实现写定，以 RFC 定稿文本为准；扩展的客户端名
// ext-<扩展名> 在一个 hub 内唯一，RFC 0003 §3.3）。
//
// 依据：总体设计 4.2、4.9 A、第 6 节；RFC 0001 §6.3、§6.4、§6.5、§12.2、§14；RFC 0002
// §9.6；RFC 0003 §3.3。
//
// 名称已按 RFC 定稿；字段与短名（oac）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=oac
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type OAuthClient struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec OAuthClientSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status OAuthClientStatus `json:"status,omitempty"`
}

// OAuthClientList 是 OAuthClient 的列表。
//
// +kubebuilder:object:root=true
type OAuthClientList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthClient `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&OAuthClient{}, &OAuthClientList{}))
}
