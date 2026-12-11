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

// ClusterType 是平台 Cluster 的类型，创建后不可变（RFC 0002 §8.1）。
//
// +kubebuilder:validation:Enum=Hub;SelfBuilt;Managed
type ClusterType string

const (
	// ClusterTypeHub 是 hub 自己（RFC 0002 §13.3）。所有部署里 hub 都注册为这一类型的 Cluster。
	ClusterTypeHub ClusterType = "Hub"
	// ClusterTypeSelfBuilt 是平台经 Cluster API 创建并管理生命周期的自建集群。
	ClusterTypeSelfBuilt ClusterType = "SelfBuilt"
	// ClusterTypeManaged 是已存在、只安装 agent 的纳管集群。
	ClusterTypeManaged ClusterType = "Managed"
)

// ImpersonationMode 是 hub 进入 (h1) 的确认（RFC 0001 §9.3）。
//
// +kubebuilder:validation:Enum=Constrained;HubLegacyScoped
type ImpersonationMode string

const (
	// ImpersonationConstrained 是主路径：受限 impersonation。
	ImpersonationConstrained ImpersonationMode = "Constrained"
	// ImpersonationHubLegacyScoped 只是允许：集群控制器连续判定受限 impersonation 不可用时才切到 (h1)。
	ImpersonationHubLegacyScoped ImpersonationMode = "HubLegacyScoped"
)

// ImpersonationSpec 是 impersonation 的设置。
type ImpersonationSpec struct {
	// Mode 只对 Hub 类型有效：成员集群上取值只有 Constrained（决定 D-1）。
	// +kubebuilder:default=Constrained
	// +optional
	Mode ImpersonationMode `json:"mode,omitempty"`
}

// CAPIClusterReference 指向自建集群的 Cluster API Cluster（RFC 0002 §8.1、§8.3）。
type CAPIClusterReference struct {
	// Namespace 是 Cluster API Cluster 所在的命名空间（matr-capi-<集群名>，RFC 0004 §4.1）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace"`

	// Name 是 Cluster API Cluster 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// UID 是 Cluster API Cluster 的 metadata.uid：同名重建的 Cluster API Cluster 不会被当成同一个。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	UID string `json:"uid,omitempty"`
}

// LocalSecretReference 指向本集群专属命名空间 matr-cluster-<名> 里的一个 Secret。只有名字、没有
// 命名空间段：能写 Cluster 的人不能借它让控制器读出或复制 hub 别处的 Secret（如签名密钥）。
type LocalSecretReference struct {
	// Name 是 Secret 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// RegistrySpec 是节点与 agent 可达的仓库（总体设计 4.10；RFC 0002 §6.4、§8.1）。纳管集群的平台制品要先
// 镜像到这里；自建集群默认用 hub 仓库。v0.3.0 只存不用：系统类与租户类内容不经仓库。
type RegistrySpec struct {
	// Endpoint 是仓库地址：<主机>[:<端口>][/<路径>]，不带协议。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:XValidation:rule="!self.contains('://')",message="endpoint must not include a scheme"
	Endpoint string `json:"endpoint"`

	// CABundle 是校验仓库证书的 CA（PEM）；为空时用节点的系统信任。
	// +optional
	CABundle []byte `json:"caBundle,omitempty"`

	// PullSecretRef 是这个仓库的拉取凭据，Secret 固定在本集群的命名空间 matr-cluster-<名> 里。纳管集群
	// 节点与 agent 用的凭据由成员集群管理员在安装 agent 时提供（RFC 0002 §6.4）。
	// +optional
	PullSecretRef *LocalSecretReference `json:"pullSecretRef,omitempty"`
}

// RegistrationApproval 是入网请求的批准方式（RFC 0002 §4.2 第 8 步）。
//
// +kubebuilder:validation:Enum=Manual;Automatic
type RegistrationApproval string

const (
	// ApprovalManual 是纳管集群的默认：平台管理员核对 Enrollment 里的事实后批准（决定 H-2）。
	ApprovalManual RegistrationApproval = "Manual"
	// ApprovalAutomatic 由注册控制器直接批准，join token 即入网资格；SelfBuilt 固定取它。
	ApprovalAutomatic RegistrationApproval = "Automatic"
)

// RegistrationSpec 是注册的设置。
type RegistrationSpec struct {
	// Approval 是批准方式。
	// +kubebuilder:default=Manual
	// +optional
	Approval RegistrationApproval `json:"approval,omitempty"`
}

// PrivilegeProfile 是 agent 在成员集群里的权限档位（RFC 0002 §7.2），下发内容按它选择。
//
// +kubebuilder:validation:Enum=Full;Restricted
type PrivilegeProfile string

const (
	// PrivilegeProfileFull 是完整档：下发 system.admin 与 system.guards。
	PrivilegeProfileFull PrivilegeProfile = "Full"
	// PrivilegeProfileRestricted 是受限档：v0.3.0 不提供，注册控制器拒绝这类集群入网。
	PrivilegeProfileRestricted PrivilegeProfile = "Restricted"
)

// UpgradePolicy 是 agent 自身的升级方式（RFC 0002 §4.2）。
//
// +kubebuilder:validation:Enum=Platform;Manual
type UpgradePolicy string

const (
	// UpgradePolicyPlatform 经系统类 BundleDeployment（system.agent）升级。
	UpgradePolicyPlatform UpgradePolicy = "Platform"
	// UpgradePolicyManual 由成员集群管理员自己升级；受限档固定取它。
	UpgradePolicyManual UpgradePolicy = "Manual"
)

// ArtifactVerification 是成员集群上扩展与组件制品的校验方式（RFC 0002 §7.3）。
//
// +kubebuilder:validation:Enum=Signature;DigestOnly
type ArtifactVerification string

const (
	// ArtifactVerificationSignature 在成员集群本地验签。
	ArtifactVerificationSignature ArtifactVerification = "Signature"
	// ArtifactVerificationDigestOnly 只核对摘要，只对完整档。
	ArtifactVerificationDigestOnly ArtifactVerification = "DigestOnly"
)

// AgentSpec 是本集群 agent 的设置（RFC 0002 §8.1）。Hub 类型不用它，按 RFC 0002 §13.3 的规则编译。
//
// +kubebuilder:validation:XValidation:rule="!has(self.privilegeProfile) || self.privilegeProfile != 'Restricted' || (has(self.upgradePolicy) && self.upgradePolicy == 'Manual')",message="a Restricted agent must use upgradePolicy Manual"
// +kubebuilder:validation:XValidation:rule="!has(self.artifactVerification) || self.artifactVerification != 'DigestOnly' || !has(self.privilegeProfile) || self.privilegeProfile == 'Full'",message="artifactVerification DigestOnly is only for the Full profile"
type AgentSpec struct {
	// PrivilegeProfile 是权限档位。改它属于高危操作，要求重新认证（RFC 0001 §6.10）。
	// +kubebuilder:default=Full
	// +optional
	PrivilegeProfile PrivilegeProfile `json:"privilegeProfile,omitempty"`

	// UpgradePolicy 是 agent 的升级方式。v0.3.0 只存不用：纳管集群的 agent 由成员集群管理员升级。
	// +kubebuilder:default=Platform
	// +optional
	UpgradePolicy UpgradePolicy `json:"upgradePolicy,omitempty"`

	// CertificateValidity 是本集群 agent 证书的有效期，7 天到 90 天（写成小时，如 720h），
	// 且不长于平台值；更长时按平台值签发（RFC 0002 §4.4）。
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('168h') && duration(self) <= duration('2160h')",message="certificateValidity must be between 168h (7d) and 2160h (90d)"
	// +optional
	CertificateValidity *metav1.Duration `json:"certificateValidity,omitempty"`

	// CertificatesNotBefore 吊销此刻之前签出的全部 agent 证书（RFC 0002 §4.5）：写成当前时刻即
	// “吊销并要求重新入网”。高危操作，要求重新认证；控制器不改它。写入后只能往后移、不能删（见
	// ClusterSpec 的规则）：往前移或删掉会让已吊销的证书重新有效（RFC 0002 §12.4）；重新入网签出的
	// 证书生效时间更晚，用不着往前移。也因此写成将来的时刻会连新证书一起挡住，直到那一刻。
	// +optional
	CertificatesNotBefore *metav1.Time `json:"certificatesNotBefore,omitempty"`

	// ArtifactVerification 是制品的校验方式。v0.3.0 只存不用：组件类与扩展类在 v0.6 加。
	// +kubebuilder:default=Signature
	// +optional
	ArtifactVerification ArtifactVerification `json:"artifactVerification,omitempty"`
}

// ClusterTenancy 是集群承载租户的设置（RFC 0002 §8.1、§13.3）。
type ClusterTenancy struct {
	// AllowNewEnvironments 决定新的项目环境能否落到这个集群；已有环境不受影响。CRD 不给它设默认值
	// （决定 H-2）：不设时 Managed 与 SelfBuilt 按真处理；Hub 在没有别的（非 Hub、未删除完的）
	// Cluster 时按真处理，有时按假处理。由放置新环境的控制器求值，不改写 spec。
	// +optional
	AllowNewEnvironments *bool `json:"allowNewEnvironments,omitempty"`
}

// ClusterDeletionPolicy 是删除纳管集群的平台 Cluster 时怎样处理已下发的内容（RFC 0002 §8.3）。
//
// +kubebuilder:validation:Enum=Cleanup;Orphan
type ClusterDeletionPolicy string

const (
	// DeletionPolicyCleanup 让 agent 先清理平台下发的内容再注销。v0.3.0 按 Orphan 执行，并在状态里写明。
	DeletionPolicyCleanup ClusterDeletionPolicy = "Cleanup"
	// DeletionPolicyOrphan 只注销，成员集群上的内容保留。
	DeletionPolicyOrphan ClusterDeletionPolicy = "Orphan"
)

// ClusterSpec 是 Cluster 的期望状态（RFC 0002 §8.1）。
//
// clusterID 的不可变规则放在 spec 这一层而不放在字段上：可选字段上的转换规则不作用于设置或删除这个
// 字段的更新，放在字段上就可以先删掉再写一个新值（RFC 0002 §4.1、附录 A 第 19 条）。同理 Cluster 的
// spec 本身必填，免得整个删掉再写回。从空写成非空只能由集群控制器做、创建时直接带上只能是接管，
// 这两条由 hub 的准入策略限定（RFC 0002 §4.1）。agent.certificatesNotBefore 只能往后移，规则放在
// 这一层的理由相同，并且管得到整个删掉 agent 的更新。
//
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.clusterID) || (has(self.clusterID) && self.clusterID == oldSelf.clusterID)",message="clusterID is immutable once set"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.agent) || !has(oldSelf.agent.certificatesNotBefore) || (has(self.agent) && has(self.agent.certificatesNotBefore) && self.agent.certificatesNotBefore >= oldSelf.agent.certificatesNotBefore)",message="agent.certificatesNotBefore can only move forward once set"
// +kubebuilder:validation:XValidation:rule="self.type == 'Hub' || !has(self.impersonation) || !has(self.impersonation.mode) || self.impersonation.mode == 'Constrained'",message="only a Hub cluster may set impersonation.mode to HubLegacyScoped"
// +kubebuilder:validation:XValidation:rule="self.type == 'SelfBuilt' || !has(self.capiClusterRef)",message="capiClusterRef is only for SelfBuilt clusters"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.capiClusterRef) || (has(self.capiClusterRef) && self.capiClusterRef == oldSelf.capiClusterRef)",message="capiClusterRef is immutable once set"
// +kubebuilder:validation:XValidation:rule="self.type != 'SelfBuilt' || ((!has(self.registration) || !has(self.registration.approval) || self.registration.approval == 'Automatic') && (!has(self.agent) || !has(self.agent.privilegeProfile) || self.agent.privilegeProfile == 'Full'))",message="SelfBuilt clusters are approved Automatically and use the Full profile"
type ClusterSpec struct {
	// Type 是集群类型，创建后不可变。Hub 与 SelfBuilt 只能由控制器创建（准入策略）。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="type is immutable"
	Type ClusterType `json:"type"`

	// ClusterID 是平台分配的不可变集群 ID（RFC 0002 §4.1）：拨号、证书与断言受众都用它，授权状态用
	// metadata.uid。新 ID 是小写 UUIDv4；不限定为 UUID，兼容 v0.3.0-alpha.1 已分配的 c-<12 位十六进制>，
	// 但字符集限为 DNS 标签：它要进证书的 URI SAN matr:agent:<ID>、Lease 持有者、NamespaceClaim 名
	// <ID>.<命名空间> 与 About API 的属性值（RFC-1123 DNS 子域名，RFC 0002 §4.1），接管时由管理员给出的
	// 值也照存。为空时由集群控制器写入，写入后不可变（见 ClusterSpec 的规则）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	ClusterID string `json:"clusterID,omitempty"`

	// DisplayName 是显示名，只作展示。
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Description 是说明，只作展示。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// Impersonation 是 impersonation 的设置（RFC 0001 §9.3）。
	// +optional
	Impersonation *ImpersonationSpec `json:"impersonation,omitempty"`

	// CAPIClusterRef 指向 Cluster API Cluster；只对 SelfBuilt，由集群控制器写，写入后不可变。
	// +optional
	CAPIClusterRef *CAPIClusterReference `json:"capiClusterRef,omitempty"`

	// Registry 是节点与 agent 可达的仓库。
	// +optional
	Registry *RegistrySpec `json:"registry,omitempty"`

	// Registration 是注册的设置；SelfBuilt 固定为 Automatic。
	// +optional
	Registration *RegistrationSpec `json:"registration,omitempty"`

	// Agent 是 agent 的设置；SelfBuilt 固定为完整档。
	// +optional
	Agent *AgentSpec `json:"agent,omitempty"`

	// Tenancy 是承载租户的设置。
	// +optional
	Tenancy *ClusterTenancy `json:"tenancy,omitempty"`

	// DeletionPolicy 只对 Managed 有意义（RFC 0002 §8.3）。
	// +kubebuilder:default=Cleanup
	// +optional
	DeletionPolicy ClusterDeletionPolicy `json:"deletionPolicy,omitempty"`
}

// ClusterPhase 是从条件派生的一个值，只供展示：连接、证书、隔离、删除是互相独立的维度，可能同时
// 成立，控制台与选择器只读条件（RFC 0002 §8.2）。
//
// +kubebuilder:validation:Enum=Pending;Enrolling;Connected;Disconnected;CertificateExpired;Quarantined;Deleting
type ClusterPhase string

// 阶段按优先级取第一个成立的：Deleting > Quarantined > CertificateExpired > Enrolling >
// Disconnected > Connected > Pending（RFC 0002 §8.2）。
const (
	ClusterPhasePending            ClusterPhase = "Pending"
	ClusterPhaseEnrolling          ClusterPhase = "Enrolling"
	ClusterPhaseConnected          ClusterPhase = "Connected"
	ClusterPhaseDisconnected       ClusterPhase = "Disconnected"
	ClusterPhaseCertificateExpired ClusterPhase = "CertificateExpired"
	ClusterPhaseQuarantined        ClusterPhase = "Quarantined"
	ClusterPhaseDeleting           ClusterPhase = "Deleting"
)

// ClusterAgentStatus 是 agent 的概况，由集群控制器从 ClusterReport、心跳 Lease 与身份 Secret 里的
// 签发记录汇总（RFC 0002 §8.2）。
type ClusterAgentStatus struct {
	// Version 是 agent 的版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Version string `json:"version,omitempty"`

	// Contract 是 agent 的契约版本（RFC 0002 §6.1）。
	// +optional
	Contract int32 `json:"contract,omitempty"`

	// ReportedPrivilegeProfile 是 agent 上报的档位，只用来与 spec.agent.privilegeProfile 核对（RFC 0002 §5.6、§7.2）。
	// +optional
	ReportedPrivilegeProfile PrivilegeProfile `json:"reportedPrivilegeProfile,omitempty"`

	// CertificateSerial 是当前 agent 证书的序列号（十六进制）。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	CertificateSerial string `json:"certificateSerial,omitempty"`

	// CertificateNotAfter 是当前 agent 证书的到期时间，取自 hub 一侧的签发记录。
	// +optional
	CertificateNotAfter *metav1.Time `json:"certificateNotAfter,omitempty"`

	// LastHeartbeatTime 是最后一次心跳（Lease 续约）的时间。
	// +optional
	LastHeartbeatTime *metav1.Time `json:"lastHeartbeatTime,omitempty"`

	// JWKSVersion 是 agent 持有的断言公钥集版本；hub 恢复后只用它定下一次轮换的版本号（RFC 0001 §7.4）。
	// +optional
	JWKSVersion int64 `json:"jwksVersion,omitempty"`

	// TrustBundleVersion 是 agent 持有的信任包版本（RFC 0002 §4.3）。
	// +optional
	TrustBundleVersion int64 `json:"trustBundleVersion,omitempty"`
}

// ClusterRBACStatus 是本集群上 RBAC 编译产物的用量与预算（RFC 0001 §10.3、§10.4），由内容控制器写。
type ClusterRBACStatus struct {
	// RoleBindings 是下发到本集群的 RoleBinding 数。
	// +optional
	RoleBindings int32 `json:"roleBindings,omitempty"`

	// RoleBindingBudget 是 RoleBinding 数的预算。
	// +optional
	RoleBindingBudget int32 `json:"roleBindingBudget,omitempty"`

	// GroupNames 是 impersonator 组清单里的组名数（按通道中较大的一个计）。
	// +optional
	GroupNames int32 `json:"groupNames,omitempty"`

	// GroupNameBudget 是组名数的预算。
	// +optional
	GroupNameBudget int32 `json:"groupNameBudget,omitempty"`
}

// ClusterStatus 是 Cluster 的观测状态。集群控制器汇总 ClusterReport、Lease 与签发记录；RBAC 编译
// 产物的用量与预算条件由内容控制器写，MCPPolicyApplied 由 MCP 策略控制器写，各用自己的字段管理者。
// 每一项都能从这些来源重建，恢复时丢失没有后果（总体设计 4.6）。
//
// 集群画像沿用 kubernetesVersion、nodeCount、readyNodeCount 三个字段（控制台已用），不另设
// status.profile。
type ClusterStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Phase 是从条件派生的阶段，只供展示。
	// +optional
	Phase ClusterPhase `json:"phase,omitempty"`

	// KubernetesVersion 是集群 apiserver 报告的版本（/version 的 gitVersion）。
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`

	// NodeCount 与 ReadyNodeCount 是节点总数与 Ready 节点数，只供展示。
	// +optional
	NodeCount int32 `json:"nodeCount,omitempty"`
	// +optional
	ReadyNodeCount int32 `json:"readyNodeCount,omitempty"`

	// LastProbeTime 是最近一次探测集群的时间。
	// +optional
	LastProbeTime *metav1.Time `json:"lastProbeTime,omitempty"`

	// Agent 是 agent 的概况；Hub 类型没有远端 agent，不写。
	// +optional
	Agent *ClusterAgentStatus `json:"agent,omitempty"`

	// RBAC 是 RBAC 编译产物的用量与预算。
	// +optional
	RBAC *ClusterRBACStatus `json:"rbac,omitempty"`
}

// Cluster 条件的类型（RFC 0002 §8.2；impersonation、预算与 MCP 几行的名字、原因与含义以 RFC 0001
// §14 为准）。
const (
	// ClusterReady 表示集群可达且至少有一个 Ready 节点。
	ClusterReady = "Ready"
	// ClusterImpersonationReady 表示受限 impersonation 可用（RFC 0001 §9.3）。原因见 Impersonation* 常量。
	ClusterImpersonationReady = "ImpersonationReady"
	// ClusterRegistered 表示至少有一张 agent 证书已签出。
	ClusterRegistered = "Registered"
	// ClusterAgentConnected 依据心跳 Lease。
	ClusterAgentConnected = "AgentConnected"
	// ClusterTunnelReachable 依据 agent 上报的“最后一次收到网关经隧道的探测”时刻，只作展示；网关的请求
	// 路径用它自己内存里的会话登记表。
	ClusterTunnelReachable = "TunnelReachable"
	// ClusterCertificateExpiring 表示 agent 证书剩余不足有效期的三分之一（RFC 0002 §4.4）。
	ClusterCertificateExpiring = "CertificateExpiring"
	// ClusterCertificateExpired 表示 agent 证书已过期。
	ClusterCertificateExpired = "CertificateExpired"
	// ClusterDeliveryHeld 表示 agent 暂停了下发（纪元变化等，RFC 0002 §6.9）。
	ClusterDeliveryHeld = "DeliveryHeld"
	// ClusterQuarantined 表示 hub 恢复后本集群尚未放行（RFC 0002 §12）。
	ClusterQuarantined = "Quarantined"
	// ClusterPrivilegeProfileMismatch 表示上报的档位与 spec.agent.privilegeProfile 不一致（RFC 0002 §7.2）。
	ClusterPrivilegeProfileMismatch = "PrivilegeProfileMismatch"
	// ClusterContractUnsupported 表示 agent 的契约版本不在 hub 支持的范围内（RFC 0002 §6.1）。
	ClusterContractUnsupported = "ContractUnsupported"
	// ClusterAboutAPIConflict 表示成员集群的 About API 已被别的多集群系统写成另一个值（RFC 0002 §4.1）。
	ClusterAboutAPIConflict = "AboutAPIConflict"
	// ClusterIDConflict 表示另一个 Cluster 声明了同一个集群 ID；网关对这个 ID 的证书一律拒绝（RFC 0002 §4.1）。
	ClusterIDConflict = "ClusterIDConflict"
	// ClusterAdoptionBlocked 表示接管的前提不满足（RFC 0002 §4.1）。
	ClusterAdoptionBlocked = "AdoptionBlocked"
	// ClusterRoleBindingBudget 是 RoleBinding 预算（RFC 0001 §14），原因见 Budget* 常量。
	ClusterRoleBindingBudget = "RoleBindingBudget"
	// ClusterGroupListBudget 是 impersonator 组清单预算（RFC 0001 §14），原因见 Budget* 常量。
	ClusterGroupListBudget = "GroupListBudget"
	// ClusterContentBudget 是生成内容的字节预算（RFC 0002 §5.5），原因见 Budget* 常量。
	ClusterContentBudget = "ContentBudget"
	// ClusterMCPPolicyApplied 表示生效的 MCPAccessPolicy 已下发到本集群（RFC 0001 §14），原因见 MCPPolicy* 常量。
	ClusterMCPPolicyApplied = "MCPPolicyApplied"
)

// ImpersonationReady 条件的原因（RFC 0001 §14）。
const (
	// ImpersonationReasonConstrained：受限 impersonation 可用，走主路径（状态 True）。
	ImpersonationReasonConstrained = "Constrained"
	// ImpersonationReasonConstrainedUnavailable：受限 impersonation 不可用（低于 1.36，或特性门控被关闭）。
	// 成员集群的代理关闭；hub 上 spec.impersonation.mode 为 Constrained 时 /apis 关闭，消息指向本地
	// matrctl 的确认命令（状态 False）。
	ImpersonationReasonConstrainedUnavailable = "ConstrainedUnavailable"
	// ImpersonationReasonFallbackConfirmed：只用于 hub 的 (h1)，spec.impersonation.mode 为 HubLegacyScoped
	// 且连续判定不可用后已切到 (h1)；成员集群不出现（决定 D-1、H-7）。
	ImpersonationReasonFallbackConfirmed = "FallbackConfirmed"
	// ImpersonationReasonMisconfigured：探测第 1 步的访问检查不通过，规则没有下发或被改动（状态 False）。
	ImpersonationReasonMisconfigured = "Misconfigured"
)

// RoleBindingBudget、GroupListBudget、ContentBudget 条件的原因。RFC 0001 §14 只列了异常时的两个
// （状态 True）；正常时条件为 False，原因取 BudgetReasonWithinLimit。
//
// 到达告警线与上限时 hub 怎么做，两类预算不同，条件只报告用量，不替控制器决定：
//   - RoleBindingBudget、GroupListBudget（RFC 0001 §10.3）：NearLimit 只是告警；Exhausted 时 hub 拒绝在
//     本集群上新建项目环境，已有的不受影响。
//   - ContentBudget（RFC 0002 §5.5）：超过 80% 时租户控制器已拒绝把新环境与新绑定落到本集群，并在
//     Project 或 Workspace 上置条件；某一片渲染后仍超限时只下发收窄（v0.3.0 推迟，决定 K-77）。
const (
	// BudgetReasonWithinLimit：用量在告警线以下（状态 False）。
	BudgetReasonWithinLimit = "WithinLimit"
	// BudgetReasonNearLimit：用量超过告警线（初值 80%）（状态 True）。
	BudgetReasonNearLimit = "NearLimit"
	// BudgetReasonExhausted：用量达到上限（状态 True）。
	BudgetReasonExhausted = "Exhausted"
)

// MCPPolicyApplied 条件的原因（RFC 0001 §14）；消息带生效策略的名字与 generation。
const (
	// MCPPolicyReasonApplied：生效策略已下发并已应用（状态 True）。
	MCPPolicyReasonApplied = "Applied"
	// MCPPolicyReasonPending：已编译，尚未确认应用（状态 False）。
	MCPPolicyReasonPending = "Pending"
	// MCPPolicyReasonNoPolicy：没有匹配本集群的策略（状态 False）。
	MCPPolicyReasonNoPolicy = "NoPolicy"
)

// 集群控制器、注册控制器、网关与 agent 共用的名字（RFC 0002 §4.1、§5.3、§5.4、§6.10、§15）。
const (
	// HubClusterName 是单集群模式下 hub 自身的平台 Cluster 的默认名字（RFC 0002 §13.3）。
	HubClusterName = "host"
	// NamespacePrefix 是每个平台 Cluster 的专属命名空间的前缀：matr-cluster-<名>。
	NamespacePrefix = "matr-cluster-"
	// MaxClusterNameLength 是集群名的上限：命名空间名至多 63 个字符，减去前缀的 13 个。
	MaxClusterNameLength = 50
	// LabelClusterName 标记集群命名空间，值是集群名。
	LabelClusterName = "cluster.matrspace.com/name"
	// LabelClusterID 标记集群命名空间，值是集群 ID；hub 的准入策略经 namespaceObject 读它。
	// cluster.matrspace.com/ 前缀的标签只由控制器写。
	LabelClusterID = "cluster.matrspace.com/id"
	// ClusterFinalizer 是集群控制器在平台 Cluster 上的终结器：删除时先收尾，再放行同名（RFC 0002 §8.3）。
	ClusterFinalizer = "cluster.matrspace.com/cleanup"
	// ReportName 是每个集群命名空间里 ClusterReport 的对象名。
	ReportName = "report"
	// HeartbeatLeaseName 是每个集群命名空间里心跳 Lease 的对象名，持有者是集群 ID。
	HeartbeatLeaseName = "agent"
	// AgentServiceAccount 是 agent 在 hub 上的身份（每个集群命名空间一个，RFC 0002 §5.3）。
	AgentServiceAccount = "matr-agent"
	// AgentIdentitySecret 是集群命名空间里的身份 Secret：签发记录，只由注册控制器写（RFC 0002 §4.2 第 9 步）。
	AgentIdentitySecret = "matr-agent-identity"
)

// NamespaceName 返回平台 Cluster name 的专属命名空间名 matr-cluster-<name>。
func NamespaceName(name string) string { return NamespacePrefix + name }

// Cluster 是平台 Cluster：所有成员集群（纳管、自建与 hub 自己）的清单与事实来源。它不是
// Cluster API 的 Cluster，后者只有自建集群有；代码与文档里不带组名的 Cluster 均指本资源。
// 每个 Cluster 有一个同名的专属命名空间 matr-cluster-<名>，Cluster 对象本身不在其中，
// 所以集群名至多 50 个字符，且必须是 DNS 标签。
//
// 范围：集群级（RFC 0002 §8.1）。
//
// 在 hub 上用 kubectl 时，复数 clusters 与 Cluster API 的 clusters.cluster.x-k8s.io 同名，
// kubectl get clusters 有歧义。请写全名 kubectl get clusters.cluster.matrspace.com，或用短名
// kubectl get pcl（平台 Cluster；Cluster API 的 Cluster 短名是 cl）。
//
// 依据：总体设计文首“术语”、4.3、4.4“集群清单”、第 6 节；RFC 0002 §4.1、§8.1、§8.2、§8.3；
// RFC 0001 §9.3、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=pcl
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 50 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="cluster name must be a DNS label of at most 50 characters (it names the namespace matr-cluster-<name>)"
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".spec.type"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Version",type="string",JSONPath=".status.kubernetesVersion"
// +kubebuilder:printcolumn:name="ID",type="string",JSONPath=".spec.clusterID",priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Cluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec ClusterSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status ClusterStatus `json:"status,omitempty"`
}

// ClusterList 是 Cluster 的列表。
//
// +kubebuilder:object:root=true
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Cluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Cluster{}, &ClusterList{}))
}
