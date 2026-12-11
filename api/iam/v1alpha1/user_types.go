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

// UserSpec 是 User 的期望状态。
type UserSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Email 是邮箱，只作展示。
	// +kubebuilder:validation:MaxLength=254
	// +optional
	Email string `json:"email,omitempty"`

	// Disabled 为 true 时用户不能登录，已有会话在下一个请求被拒绝（RFC 0001 §6.2：用户被禁用直接读
	// User 对象的缓存）。
	// +optional
	Disabled bool `json:"disabled,omitempty"`

	// TODO(RFC 0001 §8.4)：只有网关能写 LastInteractiveLoginTime，由准入策略
	// matr-iam-user-gateway-fields 强制（租户规格 §13.5，计划 P3.C）；在那之前，对 users 有 update 权限的人
	// 也能改它，让长期不登录的用户的个人访问令牌免于暂停。

	// LastInteractiveLoginTime 是最近一次交互登录的时间，由网关写，至多一小时写一次。所有者 30 天没有
	// 交互登录时，个人访问令牌暂停使用（RFC 0001 §6.3、§8.4）；为空等同于很久没有登录。放在 spec 而不是
	// status，因为备份恢复会丢弃 status（总体设计 4.6）。
	// +optional
	LastInteractiveLoginTime *metav1.Time `json:"lastInteractiveLoginTime,omitempty"`

	// TODO(RFC 0001 §3.1、§8.4)：spec.identities[]（身份源、签发方、上游主体标识、组快照、同步时间，
	// 只有网关能写）随上游身份源实现补上，同样放在 spec。v0.3.0 只有本地用户：登录名就是
	// metadata.name，口令的哈希在 hub 的 matr-identity 命名空间里（见 LocalPasswordSecretName）。
}

// UserCleanupFinalizer 是 User 删除时的清理：从各绑定的主体与 Group 的成员里去掉该用户，删除它的
// AccessToken 与本地口令 Secret，做完才放行删除，免得同名重建的用户继承这些授权（RFC 0001 §10.2）。
const UserCleanupFinalizer = "iam.matrspace.com/user-cleanup"

// 本地用户口令的存放（v0.3.0-alpha.1）。
const (
	// IdentityNamespace 是授权服务器状态所在的命名空间（RFC 0001 §8）。
	IdentityNamespace = "matr-identity"
	// LocalPasswordSecretPrefix 是本地用户口令 Secret 的名字前缀：local-user-<User 名>。
	LocalPasswordSecretPrefix = "local-user-"
	// LocalPasswordKey 是 Secret 里口令哈希的键。
	LocalPasswordKey = "password-hash"
	// LabelLocalUser 标记本地用户口令 Secret，值是 User 名。
	LabelLocalUser = "iam.matrspace.com/local-user"
)

// LocalPasswordSecretName 返回本地用户 user 的口令 Secret 名。
func LocalPasswordSecretName(user string) string { return LocalPasswordSecretPrefix + user }

// UserStatus 是 User 的观测状态，由控制器写。
type UserStatus struct {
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

// User 是平台用户：本地用户，或经上游身份源（LDAP、上游 OIDC）登录时即时创建的用户。
// metadata.name 是稳定的、符合 DNS-1123 的标识；登录名、邮箱、显示名只作展示。即时创建的
// User 名字由平台从上游身份算出，不取上游声明。
//
// 范围：集群级（总体设计 4.3 租户层级表：平台级 CR；RFC 0001 §3.1）。
//
// 依据：总体设计 4.2、4.3、第 6 节；RFC 0001 §3.1、§8.4、§10.2、§14。
//
// 名称已按 RFC 定稿；字段与短名（usr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=usr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type User struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec UserSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status UserStatus `json:"status,omitempty"`
}

// UserList 是 User 的列表。
//
// +kubebuilder:object:root=true
type UserList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []User `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&User{}, &UserList{}))
}
