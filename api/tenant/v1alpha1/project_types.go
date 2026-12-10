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

// ProjectSpec 是 Project 的期望状态。
type ProjectSpec struct {
	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Environments 是项目的环境：每个环境是一个（集群, 命名空间）。
	// TODO(RFC 0001 §10.5)：导入已有命名空间、按总体设计 4.3 的六条约束在准入层校验，随实现补上；
	// v0.3.0-alpha.1 由项目控制器校验并新建命名空间，不导入已有的命名空间。
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Environments []ProjectEnvironment `json:"environments,omitempty"`
}

// ProjectEnvironment 是项目的一个环境。
type ProjectEnvironment struct {
	// Name 是环境名，如 dev、prod。
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=20
	Name string `json:"name"`

	// Cluster 是平台 Cluster 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=50
	Cluster string `json:"cluster"`

	// Namespace 是环境在该集群上的命名空间。为空时取 <企业空间>-<项目>-<环境名>。不能以 matr-、
	// kube- 开头，也不能是 default（保留命名空间不能被 Project 引用，总体设计 4.3）。写入后不可变。
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ProjectStatus 是 Project 的观测状态，由控制器写。
type ProjectStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Environments 是各环境的观测状态。
	// +listType=map
	// +listMapKey=name
	// +optional
	Environments []ProjectEnvironmentStatus `json:"environments,omitempty"`

	// TODO(RFC 0001 §14)：其余状态字段随实现写定，以 RFC 定稿文本为准。脚手架时的候选：hub 命名空间
	// 名；条件 NamespacesClaimed（原因 Conflict）、EnvironmentsConfirmed（原因 ClusterUIDChanged）。
}

// ProjectEnvironmentStatus 是一个环境的观测状态。
type ProjectEnvironmentStatus struct {
	// Name 是环境名。
	Name string `json:"name"`
	// Cluster 是平台 Cluster 的名字。
	Cluster string `json:"cluster"`
	// ClusterUID 是认领时平台 Cluster 的 metadata.uid（RFC 0001 §10.2“名字不复用”）。
	// +optional
	ClusterUID string `json:"clusterUID,omitempty"`
	// Namespace 是实际使用的命名空间。
	Namespace string `json:"namespace"`
	// Phase 是 Pending、Ready 或 Failed，只供展示。
	// +optional
	Phase string `json:"phase,omitempty"`
	// Message 说明 Phase 的原因。
	// +optional
	Message string `json:"message,omitempty"`
}

// 环境命名空间上的标签（总体设计 4.3：命名空间归属）。
const (
	// LabelProjectEnvironment 标记项目环境命名空间，值为 "true"。hub 在成员路径上的写权限只落在带
	// 这个标签、由项目控制器创建的命名空间里（RFC 0001 §9.5）。
	LabelProjectEnvironment = "matrspace.com/project-environment"
	// LabelWorkspace 是企业空间名。
	LabelWorkspace = "matrspace.com/workspace"
	// LabelProject 是项目名。
	LabelProject = "matrspace.com/project"
	// LabelEnvironment 是环境名。
	LabelEnvironment = "matrspace.com/environment"
	// AnnotationProjectUID 是认领命名空间的 Project 的 metadata.uid。
	AnnotationProjectUID = "matrspace.com/project-uid"
)

// Project 是项目：hub 上的逻辑对象，映射到 1..N 个（集群, 命名空间），即“环境”。
// 每个项目在 hub 上另有命名空间 matr-proj-<项目 UID>，放项目级绑定与项目范围的对象。
//
// 范围：带命名空间，放在所属企业空间的 matr-ws-<企业空间>（总体设计 4.3；RFC 0001
// §10.1）。
//
// 依据：总体设计 4.3、第 6 节；RFC 0001 §10.1、§10.2、§10.5、§14。
//
// 名称已按 RFC 定稿；字段与短名（proj）随实现写定，以 RFC 定稿文本为准。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=proj
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 40",message="project name must be at most 40 characters"
// +kubebuilder:printcolumn:name="Display Name",type="string",JSONPath=".spec.displayName"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Project struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	// +optional
	Spec ProjectSpec `json:"spec,omitempty"`

	// Status 是观测状态。
	// +optional
	Status ProjectStatus `json:"status,omitempty"`
}

// ProjectList 是 Project 的列表。
//
// +kubebuilder:object:root=true
type ProjectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Project `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Project{}, &ProjectList{}))
}
