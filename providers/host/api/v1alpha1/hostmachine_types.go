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

// HostMachineSpec 是 HostMachine 的期望状态（RFC 0004 §4.2、§4.5；生命周期规格 §6.5）：模板给的主机
// 选择条件，加 provider 写的认领结果 providerID 与 hostRef。
//
// 规则（同样作用于 HostMachineTemplate 的 spec.template.spec）：providerID 与 hostRef 一经写入不可变，
// providerID 只在 hostRef 之后写；选择条件不可变——HostMachine 的 spec 只能经 rollout 改变
// （RFC 0004 §4.2“原地变更”一行）。
//
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.providerID) || (has(self.providerID) && self.providerID == oldSelf.providerID)",message="providerID is immutable once set"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.hostRef) || (has(self.hostRef) && self.hostRef == oldSelf.hostRef)",message="hostRef is immutable once set"
// +kubebuilder:validation:XValidation:rule="!has(self.providerID) || has(self.hostRef)",message="providerID is written after hostRef"
// +kubebuilder:validation:XValidation:rule="self.selector == oldSelf.selector",message="selector is immutable"
type HostMachineSpec struct {
	// ProviderID 是 Cluster API 契约的 providerID：matr-host://<主机 ID>（ProviderIDForHost）。主机 agent
	// 在引导时把同一个值作为 kubelet 的 --provider-id。由 provider 在 Bootstrap 成功后写入。
	// +kubebuilder:validation:Pattern=`^matr-host://[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	// +optional
	ProviderID string `json:"providerID,omitempty"`

	// HostRef 是认领到的 Host，由 provider 在写好 Host.spec.claim 之后写入。
	// +optional
	HostRef *HostRef `json:"hostRef,omitempty"`

	// Selector 是主机选择条件，来自模板。
	Selector HostSelector `json:"selector"`
}

// HostSelector 是主机选择条件：池名加标签。控制面 Machine 只能认领资格有效的主机，这一条写在认领
// 逻辑里，不靠选择器（RFC 0004 §4.4 认领规则 3）。
type HostSelector struct {
	// Pool 是 HostPool 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Pool string `json:"pool"`

	// MatchLabels 是 Host 必须带的标签，至多 16 个。
	// +kubebuilder:validation:MaxProperties=16
	// +optional
	MatchLabels map[string]string `json:"matchLabels,omitempty"`
}

// MachineAddressType 是节点地址的类型（与 Cluster API 的 MachineAddressType 相同）。
//
// +kubebuilder:validation:Enum=Hostname;ExternalIP;InternalIP;ExternalDNS;InternalDNS
type MachineAddressType string

const (
	MachineHostName    MachineAddressType = "Hostname"
	MachineExternalIP  MachineAddressType = "ExternalIP"
	MachineInternalIP  MachineAddressType = "InternalIP"
	MachineExternalDNS MachineAddressType = "ExternalDNS"
	MachineInternalDNS MachineAddressType = "InternalDNS"
)

// MachineAddress 是节点的一个地址，形状与 Cluster API v1beta2 的 MachineAddress 相同。Cluster API 按
// 契约以非类型化的方式读 InfraMachine，所以这里不引用 sigs.k8s.io/cluster-api 的类型：本包也被主机
// agent 引用（计划 XK25），不该把 Cluster API 的依赖带进主机上的二进制。
type MachineAddress struct {
	// Type 是地址类型。
	Type MachineAddressType `json:"type"`

	// Address 是地址。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Address string `json:"address"`
}

// HostMachine 的条件类型与 HostClaimed 为假时的原因（RFC 0004 §4.4、§4.5；生命周期规格 §6.5、§8.5）。
const (
	HostMachineHostClaimed        = "HostClaimed"
	HostMachineBootstrapSucceeded = "BootstrapSucceeded"
	HostMachineReady              = "Ready"

	HostMachineReasonNoHostAvailable        = "NoHostAvailable"
	HostMachineReasonPoolNotAllowed         = "PoolNotAllowed"
	HostMachineReasonReenrollRequired       = "ReenrollRequired"
	HostMachineReasonWaitingForEndpoint     = "WaitingForEndpoint"
	HostMachineReasonWaitingForReservedHost = "WaitingForReservedHost"
	HostMachineReasonPreflightRejected      = "PreflightRejected"
	HostMachineReasonClusterNotRegistered   = "ClusterNotRegistered"
)

// HostMachineStatus 是 HostMachine 的观测状态，由 provider 写。
type HostMachineStatus struct {
	// ObservedGeneration 是 provider 最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Initialization 是 Cluster API v1beta2 契约的初始化状态：Bootstrap 成功后 provisioned 置真，
	// 与 spec.providerID 一起写入。
	// +optional
	Initialization MachineInitialization `json:"initialization,omitzero"`

	// Addresses 是节点地址：InternalIP 为节点 IP（预检 N-02），另有 Hostname。
	// +kubebuilder:validation:MaxItems=8
	// +optional
	Addresses []MachineAddress `json:"addresses,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// MachineInitialization 是 InfraMachine 的初始化状态（Cluster API v1beta2 契约）。
type MachineInitialization struct {
	// Provisioned 表示这台主机已完成引导（kubeadm init 或 join 成功）。
	// +optional
	Provisioned *bool `json:"provisioned,omitempty"`
}

// HostMachine 是本 provider 的 InfraMachine：一台 Machine 对应的主机。它由 Cluster API
// 从模板克隆，provider 写 providerID 与 hostRef（认领结果）。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.2、§4.4、§4.5、§21；生命周期规格 §6.5。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hm
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Host",type="string",JSONPath=".spec.hostRef.name"
// +kubebuilder:printcolumn:name="Pool",type="string",JSONPath=".spec.selector.pool"
// +kubebuilder:printcolumn:name="Provisioned",type="boolean",JSONPath=".status.initialization.provisioned"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostMachine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec HostMachineSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status HostMachineStatus `json:"status,omitzero"`
}

// HostMachineList 是 HostMachine 的列表。
//
// +kubebuilder:object:root=true
type HostMachineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostMachine `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostMachine{}, &HostMachineList{}))
}
