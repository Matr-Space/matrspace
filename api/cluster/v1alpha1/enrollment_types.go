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

// EnrollmentSpec 是 Enrollment 的期望状态。
type EnrollmentSpec struct {
	// TODO(RFC 0002 §4.2)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：type、subject（kind
	// 为 Agent 或 Host，及集群 ID 或主机 ID）、requestID、tokenID、tokenSecretHash、publicKey、
	// csr、reported（自报信息，只用于核对与展示）、decision（Pending、Approved、Denied）、expiresAt
	// （RecoveryWindow）。
}

// EnrollmentStatus 是 Enrollment 的观测状态，由控制器写。
type EnrollmentStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §4.2、§4.4)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：
	// phase、used、第一次在 mTLS 中见到新证书的时刻。
}

// Enrollment 是入网、续期、恢复、恢复窗口与接管的请求与批准，类型为 Initial、Renewal、
// Recovery、RecoveryWindow、Adoption。一次性的操作写成单独的请求对象，不放进 Cluster 或
// Host 的 spec。
//
// 范围：带命名空间：集群命名空间 matr-cluster-<名>、主机的在 matr-hosts、接管记录在
// matr-registration（RFC 0002 §15）。
//
// 依据：总体设计 4.4、4.5；RFC 0002 §4.2、§4.4、§4.6、§11.2、§12.5、§15、附录 B.2。
//
// 名称已按 RFC 定稿；字段与短名（enr）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=enr
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Enrollment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec EnrollmentSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status EnrollmentStatus `json:"status,omitempty"`
}

// EnrollmentList 是 Enrollment 的列表。
//
// +kubebuilder:object:root=true
type EnrollmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Enrollment `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Enrollment{}, &EnrollmentList{}))
}
