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

// BundleDeploymentSpec 是 BundleDeployment 的期望状态。
type BundleDeploymentSpec struct {
	// TODO(RFC 0002 §6.3)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：class、epoch、
	// bundleRef、source.oci 或 source.generated、helm、secretRefs[]、ownerRef、adopts、
	// applyOptions、compatibility、dependsOn[]、priority、install。
}

// BundleDeploymentStatus 是 BundleDeployment 的观测状态，由控制器写。
type BundleDeploymentStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §6.3)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：
	// appliedEpoch、appliedGeneration、appliedRevision、appliedDigest、phase、summary、failures[]、
	// namespaces、helmRevision、installedVersion、lastAppliedTime；条件 Applied、Ready、Drifted、
	// Verified、Held、Conflict、Adopted、OutsideUpgradeWindow。status 总大小不超过 16 KiB。
}

// BundleDeployment 是 agent 唯一要读的期望状态：每个（来源, 集群）一个，分 System、
// Tenant、Component、Extension 四类。创建时带终结器，只有 agent 在清理完成后移除。
//
// 范围：带命名空间，放在 matr-cluster-<名>（RFC 0002 §6.3、§15）。
//
// 依据：总体设计 4.4；RFC 0002 §6.3、§6.4、§6.5、§6.8、§6.9、§15、附录 B.4。
//
// 名称已按 RFC 定稿；字段与短名（bdld）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=bdld
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type BundleDeployment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec BundleDeploymentSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status BundleDeploymentStatus `json:"status,omitempty"`
}

// BundleDeploymentList 是 BundleDeployment 的列表。
//
// +kubebuilder:object:root=true
type BundleDeploymentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []BundleDeployment `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&BundleDeployment{}, &BundleDeploymentList{}))
}
