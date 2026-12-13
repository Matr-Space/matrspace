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

// AccessLabelPrefix 是“平台管理员授权给这个集群的东西”的保留标签前缀（RFC 0004 §4.1）。hub 准入只
// 允许平台管理员在平台 Cluster 上写它，内核的 lifecycle 控制器把它同步到 Cluster API Cluster 上；
// 池的 allowedClusters 只能按这个前缀的标签选集群，集群自己写不出能通过的标签。
const AccessLabelPrefix = "access.lifecycle.matrspace.com/"

// HostPoolSpec 是 HostPool 的期望状态（RFC 0004 §4.4；生命周期规格 §6.2）。全部字段都有默认值，
// 空的 spec 就是最保守的池：不允许任何集群认领、脚本入网要人批准、跨集群先重新入网、回收要人确认。
//
// RFC 0004 §4.4 的 remediation（自动修复）与 network.bgp 不在 v0.3.0：修复整体推迟（生命周期规格
// §1.2），BGP 入口推迟（总体设计 11.6）。
type HostPoolSpec struct {
	// AllowedClusters 选择哪些集群能从本池认领，对 Cluster API Cluster 上的标签求值，键只能用
	// access.lifecycle.matrspace.com/ 前缀（RFC 0004 §4.1）。不设即不允许任何集群。设了就至少要有
	// 一条条件：空的选择器按 Kubernetes 的语义选中全部集群，一个误写的 {} 会把池开放给所有集群。
	// 条件只能是 In 或 Exists：这些标签表达管理员授予了集群什么，NotIn 与 DoesNotExist 选中的是
	// “没被授予”的集群，包括以后新建的每一个，同样绕过了“至少一条条件”。扩展的准入策略 P3 另外检查
	// 同一条前缀规则。
	// +kubebuilder:validation:XValidation:rule="(has(self.matchLabels) && size(self.matchLabels) > 0) || (has(self.matchExpressions) && size(self.matchExpressions) > 0)",message="allowedClusters needs at least one requirement; leave it unset to allow no cluster"
	// +kubebuilder:validation:XValidation:rule="(!has(self.matchLabels) || self.matchLabels.all(k, k.startsWith('access.lifecycle.matrspace.com/'))) && (!has(self.matchExpressions) || self.matchExpressions.all(e, e.key.startsWith('access.lifecycle.matrspace.com/')))",message="allowedClusters keys must start with access.lifecycle.matrspace.com/"
	// +kubebuilder:validation:XValidation:rule="!has(self.matchExpressions) || self.matchExpressions.all(e, e.operator in ['In', 'Exists'])",message="allowedClusters selects clusters by labels the admin granted (In or Exists)"
	// +optional
	AllowedClusters *metav1.LabelSelector `json:"allowedClusters,omitempty"`

	// Enrollment 是脚本入网的批准策略。SSH 入网按事先核对的主机密钥自动批准，不看它（RFC 0002 §11.2）。
	// +kubebuilder:default={}
	// +optional
	Enrollment PoolEnrollment `json:"enrollment,omitzero"`

	// ReuseAcrossClusters 是主机从集群 A 释放后被集群 B 认领时怎样处理（RFC 0004 §4.4“跨集群复用”）。
	// +kubebuilder:default=Reenroll
	// +optional
	ReuseAcrossClusters ReusePolicy `json:"reuseAcrossClusters,omitempty"`

	// ReclaimPolicy 是下线回池时怎样处理数据。
	// +kubebuilder:default=ConfirmWipe
	// +optional
	ReclaimPolicy ReclaimPolicy `json:"reclaimPolicy,omitempty"`

	// Bootstrap 是主机一侧对引导数据的放行。
	// +optional
	Bootstrap PoolBootstrap `json:"bootstrap,omitzero"`

	// Network 是本池主机所在二层上的网络授权。
	// +optional
	Network PoolNetwork `json:"network,omitzero"`

	// Preflight 是本池的预检放宽。
	// +optional
	Preflight PoolPreflight `json:"preflight,omitzero"`
}

// EnrollmentApproval 是脚本入网的批准策略。
//
// +kubebuilder:validation:Enum=Manual;Automatic
type EnrollmentApproval string

const (
	// EnrollmentApprovalManual 是由平台管理员批准（v0.3.0 用 hub 的管理员 kubeconfig，决定 L-11）。
	EnrollmentApprovalManual EnrollmentApproval = "Manual"
	// EnrollmentApprovalAutomatic 是注册控制器核对令牌后自动批准。
	EnrollmentApprovalAutomatic EnrollmentApproval = "Automatic"
)

// PoolEnrollment 是入网策略。
type PoolEnrollment struct {
	// Approval 是脚本入网的批准策略。
	// +kubebuilder:default=Manual
	// +optional
	Approval EnrollmentApproval `json:"approval,omitempty"`
}

// ReusePolicy 是跨集群复用策略（RFC 0004 §4.4）。
//
// +kubebuilder:validation:Enum=Reenroll;Direct
type ReusePolicy string

const (
	// ReuseReenroll 是被另一个集群认领之前先重新入网：跨集群复用必须经过平台管理员的显式动作。
	ReuseReenroll ReusePolicy = "Reenroll"
	// ReuseDirect 是直接认领：平台管理员声明池里的全部集群属于同一个信任域，一个集群的集群管理员在
	// 节点上取得的 root 会随主机带到下一个集群。控制面资格不论策略都在跨集群时撤销。
	ReuseDirect ReusePolicy = "Direct"
)

// ReclaimPolicy 是回收策略（RFC 0004 §4.4、§11.2）。
//
// +kubebuilder:validation:Enum=ConfirmWipe;AutoWipe;Retain
type ReclaimPolicy string

const (
	// ReclaimConfirmWipe 是经人确认（HostAction ConfirmReclaim）后清除再回池。
	ReclaimConfirmWipe ReclaimPolicy = "ConfirmWipe"
	// ReclaimAutoWipe 是自动清除再回池。
	ReclaimAutoWipe ReclaimPolicy = "AutoWipe"
	// ReclaimRetain 是不清除，停在待回收。
	ReclaimRetain ReclaimPolicy = "Retain"
)

// PoolBootstrap 是主机一侧对引导数据的放行。
type PoolBootstrap struct {
	// AllowCustomCommands 表示主机一侧是否接受引导数据里的用户命令与用户文件（RFC 0004 §5.6）。
	// v0.3.0 只支持 false：用户命令要 hub（命名空间标签）与主机两处同时放行，hub 一侧没有实现。
	// +kubebuilder:validation:XValidation:rule="!self",message="allowCustomCommands is not supported in v0.3.0"
	// +optional
	AllowCustomCommands bool `json:"allowCustomCommands,omitempty"`
}

// PoolNetwork 是本池的网络授权。
type PoolNetwork struct {
	// VIPRanges 是本池主机所在二层上允许用作控制面 VIP 的地址段（IPv4 CIDR，网络地址形式，至多
	// 16 个）。为空即本池的集群不能用 kube-vip（RFC 0004 §9.1）。
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=18
	// +kubebuilder:validation:items:XValidation:rule="isCIDR(self) && cidr(self).ip().family() == 4 && cidr(self) == cidr(self).masked()",message="vipRanges must be IPv4 CIDRs in network form, such as 10.20.0.48/29"
	// +optional
	VIPRanges []string `json:"vipRanges,omitempty"`
}

// PoolPreflight 是本池的预检放宽。
type PoolPreflight struct {
	// AllowOutOfMatrix 让矩阵外的系统降为尽力支持（O-01 由拒绝降为告警，总体设计 7.2）；不放宽 K-01、
	// K-02。
	// +optional
	AllowOutOfMatrix bool `json:"allowOutOfMatrix,omitempty"`
}

// HostPoolStatus 是 HostPool 的观测状态，由 provider 写。
type HostPoolStatus struct {
	// ObservedGeneration 是 provider 最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Hosts 是本池主机按阶段的计数。
	// +optional
	Hosts PoolCounts `json:"hosts,omitzero"`
}

// PoolCounts 是本池主机按阶段的计数。
type PoolCounts struct {
	// Total 是全部主机数。
	// +optional
	Total int32 `json:"total,omitempty"`
	// Available 是可认领的主机数。
	// +optional
	Available int32 `json:"available,omitempty"`
	// Claimed 是被认领的主机数（Provisioning、Provisioned、Releasing）。
	// +optional
	Claimed int32 `json:"claimed,omitempty"`
	// Reserved 是预留中的主机数。
	// +optional
	Reserved int32 `json:"reserved,omitempty"`
	// PendingReclaim 是待回收的主机数（含 Reclaiming）。
	// +optional
	PendingReclaim int32 `json:"pendingReclaim,omitempty"`
	// PendingDecision 是等人决定的主机数。
	// +optional
	PendingDecision int32 `json:"pendingDecision,omitempty"`
	// Retired 是已报废的主机数。
	// +optional
	Retired int32 `json:"retired,omitempty"`
}

// HostPool 是一组主机及其入网、认领、复用、回收策略；一台主机只属于一个池。
//
// 范围：集群级（RFC 0004 §4.1）。名字是小写 DNS 标签、至多 63 个字符：它是主机入网令牌
// mht1.<池>.<id>.<密文> 的一段（以点分隔），也作为标签值 hosts.matrspace.com/pool 写在令牌 Secret 上
// （决定 L-7）。
//
// 依据：总体设计 4.5；RFC 0004 §4.1、§4.4、§21、附录 B.2；生命周期规格 §6.2。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hpl
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Approval",type="string",JSONPath=".spec.enrollment.approval"
// +kubebuilder:printcolumn:name="Reuse",type="string",JSONPath=".spec.reuseAcrossClusters"
// +kubebuilder:printcolumn:name="Reclaim",type="string",JSONPath=".spec.reclaimPolicy"
// +kubebuilder:printcolumn:name="Hosts",type="integer",JSONPath=".status.hosts.total"
// +kubebuilder:printcolumn:name="Available",type="integer",JSONPath=".status.hosts.available"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="pool name must be a DNS label of at most 63 characters"
type HostPool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。不写时按 {} 补全，各字段再取默认值。
	// +kubebuilder:default={}
	// +optional
	Spec HostPoolSpec `json:"spec,omitzero"`

	// Status 是观测状态。
	// +optional
	Status HostPoolStatus `json:"status,omitzero"`
}

// HostPoolList 是 HostPool 的列表。
//
// +kubebuilder:object:root=true
type HostPoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostPool `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostPool{}, &HostPoolList{}))
}
