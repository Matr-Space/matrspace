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

package cluster

import (
	"time"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 集群控制器写的对象与它读的对象上的名字（多集群规格 MC-04；RFC 0002 §4.1、§5.3、§5.4、§6.10、§15）。
// API 包与 internal/rbac/names 里已有的名字不在这里重复。
const (
	// FieldManager 是集群控制器以 server-side apply 写脚手架时的字段管理者。
	FieldManager = "matr-cluster-controller"

	// LabelClusterType 标记集群命名空间，值是集群类型。cluster.matrspace.com/ 前缀的标签只由控制器写。
	LabelClusterType = "cluster.matrspace.com/type"
	// LabelManagedBy 与 ManagedByMatrSpace 标出平台建的对象。
	LabelManagedBy     = "app.kubernetes.io/managed-by"
	ManagedByMatrSpace = "matrspace"
	// LabelPodSecurityEnforce 是 Pod 安全准入的执行级别；集群命名空间里不跑 Pod，按 restricted 执行。
	LabelPodSecurityEnforce = "pod-security.kubernetes.io/enforce"

	// ControllerManagerBinding 是每个集群命名空间里第一个建的 RoleBinding：把
	// names.RoleControllerManagerClusterNS 授予 matr-controller-manager（多集群规格 MC-03）。
	ControllerManagerBinding = "matr:controller-manager"

	// IdentitySecretType 是身份 Secret（clusterv1alpha1.AgentIdentitySecret）的类型，IdentityRecordsKey 是其中签发
	// 记录的键（JSON 数组，只由注册控制器写，保留最近两条，多集群规格 MC-05 第 8 步）；集群控制器只建空数组并读它。
	// 两者只是 API 包里同一取值的别名：定义只有一处（clusterv1alpha1.AgentIdentitySecretType、AgentIdentityRecordsKey），
	// 注册控制器与网关用的是同一份。
	IdentitySecretType = clusterv1alpha1.AgentIdentitySecretType
	IdentityRecordsKey = clusterv1alpha1.AgentIdentityRecordsKey

	// ResourceQuotaName 是集群命名空间里对象数配额的名字（RFC 0002 §5.5）。
	ResourceQuotaName = "matr-cluster-objects"
	// EnrollmentQuotaResource 是配额里 Enrollment 的对象计数项；上限是 clusterv1alpha1.MaxEnrollmentsPerCluster。
	EnrollmentQuotaResource = "count/enrollments.cluster.matrspace.com"

	// HeartbeatLeaseDurationSeconds 是心跳 Lease 的 leaseDurationSeconds 初值。
	HeartbeatLeaseDurationSeconds = 90

	// TokenNamespace 是 join 令牌与恢复令牌所在的命名空间；令牌 Secret 带标签 LabelClusterName（多集群规格
	// MC-05）。集群删除时控制器删掉该集群的令牌。
	TokenNamespace = names.RegistrationNamespace

	// SupportedContractMin 与 SupportedContractMax 是 hub 支持的 agent 契约版本范围（RFC 0002 §6.1）。
	SupportedContractMin = 1
	SupportedContractMax = 1
)

// 判定新鲜度与重排的间隔（多集群规格 MC-04 第 7 步）。
const (
	// HeartbeatWindow：Lease 的 renewTime 距今不超过它时 AgentConnected 为真。
	HeartbeatWindow = 90 * time.Second
	// TunnelProbeWindow：ClusterReport 里最后一次收到网关隧道探测的时刻距今不超过它时 TunnelReachable 为真。
	TunnelProbeWindow = 90 * time.Second
	// ClockSkewTolerance：Lease 的 renewTime 与上报的探测时刻最多比 hub 的时钟晚这么多。这两个时刻都由成员集群的
	// agent 写（RFC 0002 把成员集群当作可信度更低的一方），晚得更多的时刻不可信：照常按“距今多久”判断，一个远在
	// 将来的时刻会一直算新鲜，agent 写一次就能在停止心跳之后让集群一直显示在线。
	ClockSkewTolerance = 30 * time.Second
	// StatusInterval 是非 Hub 集群的重排间隔：条件的新鲜度靠它重新判定。
	StatusInterval = 30 * time.Second
	// CertificateCriticalWindow：证书剩余不足它时 CertificateExpiring 的原因是 Critical，并写 Warning 事件。
	CertificateCriticalWindow = 48 * time.Hour
	// ScaffoldResync 是已建好的脚手架重新 apply 一遍的间隔：期间只在命名空间或集群 ID 变化时重写。
	ScaffoldResync = 10 * time.Minute
	// coarseStatusTime：lastProbeTime 与 status.agent.lastHeartbeatTime 只有这一项变化、且变化不到这么久时不写
	// status，免得每次重排都写 etcd。
	coarseStatusTime = 5 * time.Minute
	// deletionPoll 是删除时等命名空间消失的重排间隔。
	deletionPoll = 2 * time.Second
)

// 条件的原因。ImpersonationReady 的原因用 API 包里 RFC 0001 §14 的常量；这里是集群控制器自己写的其余条件。
const (
	ReasonIssued            = "Issued"
	ReasonNotIssued         = "NotIssued"
	ReasonInvalidRecords    = "InvalidIdentityRecords"
	ReasonResidualNamespace = "ResidualNamespace"

	ReasonLeaseRenewed     = "LeaseRenewed"
	ReasonLeaseExpired     = "LeaseExpired"
	ReasonNeverConnected   = "NeverConnected"
	ReasonInvalidRenewTime = "InvalidRenewTime"

	ReasonProbeReceived    = "ProbeReceived"
	ReasonNoRecentProbe    = "NoRecentProbe"
	ReasonInvalidProbeTime = "InvalidProbeTime"

	ReasonCertificateValid    = "Valid"
	ReasonCertificateExpiring = "Expiring"
	ReasonCertificateCritical = "Critical"
	ReasonCertificateExpired  = "Expired"
	ReasonNoCertificate       = "NoCertificate"

	ReasonNotReported = "NotReported"
	ReasonMatch       = "Match"
	ReasonMismatch    = "Mismatch"
	ReasonSupported   = "Supported"
	ReasonUnsupported = "Unsupported"
	ReasonDelivering  = "Delivering"
	ReasonPaused      = "Paused"
	ReasonNoConflict  = "NoConflict"
	ReasonConflict    = "Conflict"
	ReasonUniqueID    = "Unique"
	ReasonDuplicateID = "DuplicateID"

	ReasonConnected         = "Connected"
	ReasonNotRegistered     = "NotRegistered"
	ReasonAgentDisconnected = "AgentNotConnected"
	ReasonDeleting          = "Deleting"
)

// clusterNamespace 返回 c 的专属命名空间名。
func clusterNamespace(c *clusterv1alpha1.Cluster) string {
	return clusterv1alpha1.NamespaceName(c.Name)
}
