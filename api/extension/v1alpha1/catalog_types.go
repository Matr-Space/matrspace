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

// CatalogSpec 是 Catalog 的期望状态。
type CatalogSpec struct {
	// TODO(RFC 0003 §5.1)：字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：source.registry、
	// source.prefix、source.index 或 source.repositories[]、source.caBundleRef、
	// source.pullSecretRef（Secret 在 matr-platform）、signers[]（§4.3）、syncInterval、suspend、
	// maxIndexAge、versionRetention。最大代数记在注解 extension.matrspace.com/index-generation，不
	// 放在 status。
}

// CatalogStatus 是 Catalog 的观测状态，由控制器写。
type CatalogStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// TODO(RFC 0003 §5.1)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：最近同步时
	// 间、索引的生成时间、扩展数与错误；条件 Ready、Synced、IndexVerified、IndexStale。
}

// Catalog 是扩展的来源目录：读一份由目录签名者签名的目录索引，或直接列出仓库，据此生成
// Extension 与 ExtensionVersion。创建 Catalog 或修改它的签名者，效果等同于修改信任根。
//
// 范围：集群级（RFC 0003 附录 B.3 的示例不带命名空间）。
//
// 依据：总体设计 4.7、4.10、第 6 节；RFC 0003 §4.3、§5.1、§15、附录 B.3。
//
// 名称已按 RFC 定稿；字段与短名（ctlg）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=ctlg
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Catalog struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec CatalogSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status CatalogStatus `json:"status,omitempty"`
}

// CatalogList 是 Catalog 的列表。
//
// +kubebuilder:object:root=true
type CatalogList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Catalog `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Catalog{}, &CatalogList{}))
}
