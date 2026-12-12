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

// HostClusterSpec 是 HostCluster 的期望状态（RFC 0004 §4.5、§9；生命周期规格 §6.4）。这些字段只有
// 平台管理员能写；端点与入口方式创建后不可改（CRD 规则，扩展的准入策略 P5 另查一遍）。
//
// RFC 0004 §4.5 的 nodeConfig（审计策略档位、直连认证配置）与 nodePools[]（排空告警时限、门禁、
// 禁止回落）不在 v0.3.0：控制面节点上的平台配置属阶段二（§15.3），v0.3.0 没有 rollout 与升级
// （决定 L-19）。
type HostClusterSpec struct {
	// ControlPlaneEndpoint 是控制面端点（Cluster API v1beta2 契约的 InfraCluster 字段）。由平台管理员
	// 填写，provider 校验后原样作为端点（RFC 0004 §9.1）；创建后不可改。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="controlPlaneEndpoint is immutable"
	ControlPlaneEndpoint APIEndpoint `json:"controlPlaneEndpoint"`

	// EndpointMode 是对外入口方式（RFC 0004 §9.2）；创建后不可改。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="endpointMode is immutable"
	EndpointMode EndpointMode `json:"endpointMode"`

	// Time 是节点的时间源（RFC 0004 §6.3）。不写即 None。
	// +optional
	Time ClusterTime `json:"time,omitzero"`

	// DNS 是集群内 DNS 的上游与静态解析条目（RFC 0004 §6.4，决定 L-24）。
	// +optional
	DNS ClusterDNS `json:"dns,omitzero"`
}

// APIEndpoint 是控制面端点。host 是 IPv4 地址或 DNS 名；它不能是任何一台主机的节点 IP，也不能与
// 别的集群或 hub 的地址相同，这几条要看别的对象，由 provider 的创建前检查判（EndpointValid）。
type APIEndpoint struct {
	// Host 是 IPv4 地址或 DNS 名。没有 DNS 的站点（spec.dns.upstreams 为空）只能用 IP，由 provider 判。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[0-9.]+$') ? (isIP(self) && ip(self).family() == 4) : self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="host must be an IPv4 address or a DNS name"
	Host string `json:"host"`

	// Port 是端口。
	// +kubebuilder:default=6443
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`
}

// EndpointModeType 是对外入口方式（RFC 0004 §9.2）。
//
// +kubebuilder:validation:Enum=ExternalLB;KubeVIPARP;KubeVIPBGP
type EndpointModeType string

const (
	// EndpointExternalLB 是外部负载均衡器：端点由用户提供，provider 只做一次 TCP 探测。
	EndpointExternalLB EndpointModeType = "ExternalLB"
	// EndpointKubeVIPARP 是 kube-vip 的 ARP 模式：VIP 在本池的 vipRanges 内。
	EndpointKubeVIPARP EndpointModeType = "KubeVIPARP"
	// EndpointKubeVIPBGP 是 kube-vip 的 BGP 模式，推迟（总体设计 11.6 阶段一第 1 条）；枚举里保留，
	// 由规则拒绝并说明原因。
	EndpointKubeVIPBGP EndpointModeType = "KubeVIPBGP"
)

// EndpointMode 是对外入口方式与 kube-vip 的参数。
//
// +kubebuilder:validation:XValidation:rule="self.type != 'KubeVIPBGP'",message="KubeVIPBGP is not supported in v0.3.0"
// +kubebuilder:validation:XValidation:rule="self.type == 'ExternalLB' ? !has(self.kubeVIP) : has(self.kubeVIP)",message="kubeVIP is required for kube-vip modes and not allowed for ExternalLB"
type EndpointMode struct {
	// Type 是入口方式。
	Type EndpointModeType `json:"type"`

	// KubeVIP 是 kube-vip 的参数。
	// +optional
	KubeVIP *KubeVIPSpec `json:"kubeVIP,omitempty"`
}

// KubeVIPSpec 是 kube-vip 的参数。
type KubeVIPSpec struct {
	// Interface 是控制面主机上承载 VIP 的网卡名（各控制面主机相同）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_.:-]+$`
	Interface string `json:"interface"`
}

// TimeSource 是节点的时间源（RFC 0004 §6.3）。
//
// +kubebuilder:validation:Enum=None;Site;Hub
type TimeSource string

const (
	// TimeSourceNone 是不配置：只测量偏差（T-01、T-02、T-03）。
	TimeSourceNone TimeSource = "None"
	// TimeSourceSite 是站点 NTP：Remediate T-01 按 servers 配置 chrony 或 timesyncd。
	TimeSourceSite TimeSource = "Site"
	// TimeSourceHub 是以 hub 为时间源，推迟（RFC 0004 §6.3“默认不开启”）；由规则拒绝。
	TimeSourceHub TimeSource = "Hub"
)

// ClusterTime 是节点的时间源。
//
// +kubebuilder:validation:XValidation:rule="!has(self.source) || self.source != 'Hub'",message="time source Hub is not supported in v0.3.0"
// +kubebuilder:validation:XValidation:rule="has(self.source) && self.source == 'Site' ? (has(self.servers) && size(self.servers) > 0) : !has(self.servers)",message="servers are required for source Site and not allowed otherwise"
type ClusterTime struct {
	// Source 是时间源。
	// +kubebuilder:default=None
	// +optional
	Source TimeSource `json:"source,omitempty"`

	// Servers 是站点 NTP 服务器（IPv4 地址或 DNS 名），至多 4 个。
	// +listType=set
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:MaxLength=253
	// +kubebuilder:validation:items:XValidation:rule="self.matches('^[0-9.]+$') ? (isIP(self) && ip(self).family() == 4) : self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="time servers must be IPv4 addresses or DNS names"
	// +optional
	Servers []string `json:"servers,omitempty"`
}

// ClusterDNS 是集群内 DNS 的配置。upstreams 为空时 CoreDNS 不向集群外转发：离线时一条无法访问的
// forward 会让 CoreDNS 起不来（决定 L-24）。
type ClusterDNS struct {
	// Upstreams 是集群外的 DNS 服务器（IP），至多 4 个。
	// +listType=set
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:MaxLength=39
	// +kubebuilder:validation:items:XValidation:rule="isIP(self)",message="upstreams must be IP addresses"
	// +optional
	Upstreams []string `json:"upstreams,omitempty"`

	// Hosts 是静态解析条目（CoreDNS 的 hosts 段），供成员集群的 Pod 在没有 DNS 的站点解析 hub 的名字，
	// 至多 16 条。
	// +listType=map
	// +listMapKey=ip
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Hosts []HostAlias `json:"hosts,omitempty"`
}

// HostAlias 是一条静态解析条目。
type HostAlias struct {
	// IP 是地址。
	// +kubebuilder:validation:MaxLength=39
	// +kubebuilder:validation:XValidation:rule="isIP(self)",message="ip must be an IP address"
	IP string `json:"ip"`

	// Hostnames 是解析到这个地址的名字，1 至 8 个。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=253
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	Hostnames []string `json:"hostnames"`
}

// HostCluster 的条件类型与原因（RFC 0004 §9.1；生命周期规格 §8.6）。CNIReady 为真、原因 CiliumReady 是
// 平台集群控制器推送 matr-agent 的信号（P3.3 的契约，RFC 0004 §4.6 第 4 步）。Paused 按 Cluster API
// 契约设置。
const (
	HostClusterRegistered        = "Registered"
	HostClusterEndpointValid     = "EndpointValid"
	HostClusterEndpointReachable = "EndpointReachable"
	HostClusterCNIReady          = "CNIReady"
	HostClusterPaused            = "Paused"
	HostClusterReady             = "Ready"

	HostClusterReasonCiliumReady          = "CiliumReady"
	HostClusterReasonRegistrationMissing  = "RegistrationMissing"
	HostClusterReasonRegistrationConflict = "RegistrationConflict"
	HostClusterReasonCIDROverlap          = "CIDROverlap"
	HostClusterReasonRenderError          = "RenderError"
)

// HostClusterStatus 是 HostCluster 的观测状态，由 provider 写。
type HostClusterStatus struct {
	// ObservedGeneration 是 provider 最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Initialization 是 Cluster API v1beta2 契约的初始化状态：创建前检查（RFC 0004 §9.1）通过后
	// provisioned 置真。
	// +optional
	Initialization ClusterInitialization `json:"initialization,omitzero"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Addons 是 provider 经连接 (1) 装进成员集群的 Cilium 与 CoreDNS 配置（生命周期规格 §8.6.2）。
	// +optional
	Addons *AddonsStatus `json:"addons,omitempty"`

	// VIPHolder 是当前持有控制面 VIP 的节点（RFC 0004 §9.1 持续检查；生命周期规格 §8.6.3）。
	// +optional
	VIPHolder *VIPHolderStatus `json:"vipHolder,omitempty"`
}

// ClusterInitialization 是 InfraCluster 的初始化状态（Cluster API v1beta2 契约）。
type ClusterInitialization struct {
	// Provisioned 表示基础设施已就绪。
	// +optional
	Provisioned *bool `json:"provisioned,omitempty"`
}

// AddonsStatus 是最近一次应用的成员集群组件。
type AddonsStatus struct {
	// CiliumVersion 是 Cilium 的版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	CiliumVersion string `json:"ciliumVersion,omitempty"`

	// CiliumDigest 是替换哨兵之后的 Cilium 清单的摘要。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	// +optional
	CiliumDigest string `json:"ciliumDigest,omitempty"`

	// CorefileDigest 是 provider 写入的 Corefile 的摘要；Gate A 用它核对 KCP 不改写 Corefile。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	// +optional
	CorefileDigest string `json:"corefileDigest,omitempty"`

	// LastAppliedTime 是最近一次应用的时间。
	// +optional
	LastAppliedTime *metav1.Time `json:"lastAppliedTime,omitempty"`
}

// VIPHolderStatus 是当前持有控制面 VIP 的节点：kube-vip 租约 kube-system/plndr-cp-lock 的持有者，
// 以及控制面主机探测到的应答 MAC。
type VIPHolderStatus struct {
	// NodeName 是持有者的节点名。
	// +kubebuilder:validation:MaxLength=253
	// +optional
	NodeName string `json:"nodeName,omitempty"`

	// MAC 是应答 ARP 的硬件地址。
	// +kubebuilder:validation:MaxLength=59
	// +optional
	MAC string `json:"mac,omitempty"`

	// ObservedTime 是观测时间。
	// +optional
	ObservedTime *metav1.Time `json:"observedTime,omitempty"`
}

// HostCluster 是本 provider 的 InfraCluster：控制面端点与入口方式、时间源与集群内 DNS。
//
// 范围：带命名空间，放在 matr-capi-<集群名>（RFC 0004 §4.1）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.2、§4.5、§9、§21、附录 B.3；生命周期规格 §6.4。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=hcl
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Endpoint",type="string",JSONPath=".spec.controlPlaneEndpoint.host"
// +kubebuilder:printcolumn:name="Mode",type="string",JSONPath=".spec.endpointMode.type"
// +kubebuilder:printcolumn:name="Provisioned",type="boolean",JSONPath=".status.initialization.provisioned"
// +kubebuilder:printcolumn:name="CNI",type="string",JSONPath=".status.conditions[?(@.type==\"CNIReady\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type HostCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。
	Spec HostClusterSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status HostClusterStatus `json:"status,omitzero"`
}

// HostClusterList 是 HostCluster 的列表。
//
// +kubebuilder:object:root=true
type HostClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostCluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostCluster{}, &HostClusterList{}))
}
