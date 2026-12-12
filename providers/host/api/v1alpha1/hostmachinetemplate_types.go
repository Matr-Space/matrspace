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

// HostMachineTemplateSpec 是 HostMachineTemplate 的期望状态。整个 spec 创建后不可变：上游文档写明
// 基础设施机器模板应当不可变，原地改模板在重入模型下会让未经审阅的改动随下一次逐台重入落到节点上
// （RFC 0004 §4.5“模板不可变”）。改动走“新建模板 + 改引用”。扩展的准入策略 P6 另查一遍。
//
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable; create a new template and change the reference"
type HostMachineTemplateSpec struct {
	// Template 是据以创建 HostMachine 的模板（Cluster API 契约的 spec.template）。
	Template HostMachineTemplateResource `json:"template"`
}

// HostMachineTemplateResource 是 HostMachineTemplate 里描述的 HostMachine。模板只带主机选择条件，
// 不带任何按主机的数据，所以同一个模板可以给整个节点池用：providerID 与 hostRef 是认领结果，
// 不能出现在模板里。
//
// +kubebuilder:validation:XValidation:rule="!has(self.spec.providerID) && !has(self.spec.hostRef)",message="a template carries no providerID or hostRef"
type HostMachineTemplateResource struct {
	// ObjectMeta 是按本模板创建的 HostMachine 带的标签与注解（Cluster API 契约）。
	// +optional
	ObjectMeta TemplateObjectMeta `json:"metadata,omitzero"`

	// Spec 是按本模板创建的 HostMachine 的 spec。
	Spec HostMachineSpec `json:"spec"`
}

// TemplateObjectMeta 是模板里允许的元数据：标签与注解（与 Cluster API 的 ObjectMeta 相同的子集）。
type TemplateObjectMeta struct {
	// Labels 是标签。
	// +kubebuilder:validation:MaxProperties=32
	// +optional
	Labels map[string]string `json:"labels,omitempty"`

	// Annotations 是注解。
	// +kubebuilder:validation:MaxProperties=32
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`
}

// HostMachineTemplate 是本 provider 的 InfraMachineTemplate：节点池的主机选择条件。
//
// 没有 status：模板没有控制器调谐，Cluster API v1beta2 契约里模板的 status（自动扩缩用的
// capacity）在 v0.3.0 不提供。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.2、§4.5、§21；生命周期规格 §6.5。
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced,shortName=hmt
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Pool",type="string",JSONPath=".spec.template.spec.selector.pool"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostMachineTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec HostMachineTemplateSpec `json:"spec"`
}

// HostMachineTemplateList 是 HostMachineTemplate 的列表。
//
// +kubebuilder:object:root=true
type HostMachineTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostMachineTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostMachineTemplate{}, &HostMachineTemplateList{}))
}
