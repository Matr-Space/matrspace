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

// BundleSpec 是 Bundle 的期望状态。
type BundleSpec struct {
	// TODO(RFC 0002 §6.2、§6.7)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：class
	// （Component、Extension）、source.oci 或 source.inline、helm（releaseName、namespace、values、
	// valuesFrom[]）、secretsFrom[]、targets、overrides[]、compatibility、applyOptions、rollout、
	// dependsOn[]、priority、ownerRef、adopts。名字至多 50 个字符，不得以 system.、tenant.、
	// component.、extension. 开头。
}

// BundleStatus 是 Bundle 的观测状态，由控制器写。
type BundleStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0002 §6.2)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：rollout
	// （updateRevision、stableRevision、当前批次、阶段）、summary；条件 RolloutBlocked 等。
}

// Bundle 表示“把一个制品按某种策略交付到一组集群”，面向平台管理员与平台控制器，
// 不面向租户（租户应用的多集群交付归 GitOps 扩展）。delivery 控制器按它为每个目标集群生成
// BundleDeployment。
//
// 范围：集群级（RFC 0002 §6.2、§15）。
//
// 依据：总体设计 3.2、4.4、第 6 节；RFC 0002 §6.2、§6.6、§6.7、§15、附录 B.3；RFC 0003
// §5.4。
//
// 名称已按 RFC 定稿；字段与短名（bdl）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=bdl
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Bundle struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec BundleSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status BundleStatus `json:"status,omitempty"`
}

// BundleList 是 Bundle 的列表。
//
// +kubebuilder:object:root=true
type BundleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Bundle `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Bundle{}, &BundleList{}))
}
