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
	"k8s.io/apimachinery/pkg/types"
)

// HostTaskSpec 是一台主机当前这一个类型化的操作（RFC 0004 §5.5；生命周期规格 §6.6）。只有 provider
// 写 spec（扩展的准入策略 P2）。
//
// 主机 agent 按（任务对象 UID, 纪元, 序号）只执行一次（RFC 0002 §11.5）。下面的规则让这个标识在
// hub 上就站得住，而不只靠 provider 写对：
//
//   - hostID 不可变；
//   - sequence 只增不减，序号 0 表示还没有操作；
//   - 一个操作只能以新的序号写入，写入后在这个序号下不再改（操作、前置条件、发起者、纪元、截止
//     时间都不变）。provider 可以撤下过期未开始的操作（RFC 0004 §5.5“截止时间”），撤下后同一个
//     序号不能再放别的操作，否则主机 agent 无从判断重放的是哪一个；
//   - 与集群绑定的操作必须带前置条件：Bootstrap、ApplyNodeConfig 与 Reset(Reentry)。
//     Reset(Reclaim) 可以不带：回收常发生在 Reset(Reentry) 已经解除绑定之后，这时没有可核对的
//     绑定。这是对 RFC 0004 §5.5（Reset 与集群绑定、必带前置条件）与生命周期规格 §6.6 的澄清：
//     照原文，解除绑定之后的每个 Reset(Reclaim) 都会被拒为 Stale。主机 agent 一侧的规则相应是：
//     不带前置条件的 Reset(Reclaim) 只在主机既没有 Binding 也没有 PendingBinding 时执行，带了就
//     必须与其中之一一致，否则拒绝（Stale）。一台仍在集群里的主机因此不会被清除数据。
//
// 前置条件从哪里来：认领期间取自 Host.spec.claim（集群 ID、Machine UID）与 spec.hostname。等人决定
// 的主机（reclaim 的原因是 MachineForceRemoved，阶段 PendingDecision）已经没有 claim，取自
// Host.spec.reclaim.binding：重新上线后的 Reset(Reentry) 以它为前置条件；随后的 Reset(Reclaim) 在这次
// Reentry 成功之后不带（绑定已解除），Reentry 没有成功时同样以它为前置条件。
//
// +kubebuilder:validation:XValidation:rule="self.hostID == oldSelf.hostID",message="hostID is immutable"
// +kubebuilder:validation:XValidation:rule="self.sequence >= oldSelf.sequence",message="sequence never decreases"
// +kubebuilder:validation:XValidation:rule="self.sequence > 0 || !has(self.operation)",message="an operation needs a sequence above 0"
// +kubebuilder:validation:XValidation:rule="!has(self.operation) || self.sequence != oldSelf.sequence || (has(oldSelf.operation) && self.operation == oldSelf.operation && self.epoch == oldSelf.epoch && has(self.preconditions) == has(oldSelf.preconditions) && (!has(self.preconditions) || self.preconditions == oldSelf.preconditions) && has(self.origin) == has(oldSelf.origin) && (!has(self.origin) || self.origin == oldSelf.origin) && has(self.deadline) == has(oldSelf.deadline) && (!has(self.deadline) || self.deadline == oldSelf.deadline))",message="an operation is written with a new sequence and does not change under it"
// +kubebuilder:validation:XValidation:rule="!has(self.operation) || !(self.operation.type in ['Bootstrap', 'ApplyNodeConfig']) || has(self.preconditions)",message="Bootstrap and ApplyNodeConfig carry preconditions"
// +kubebuilder:validation:XValidation:rule="!has(self.operation) || self.operation.type != 'Reset' || !has(self.operation.reset) || self.operation.reset.semantics != 'Reentry' || has(self.preconditions)",message="Reset with semantics Reentry carries preconditions"
type HostTaskSpec struct {
	// HostID 等于 Host.spec.hostID；主机 agent 核对它与本机的主机 ID 相同。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	HostID string `json:"hostID"`

	// Epoch 是写这个操作时的 hub 纪元（HubEpoch/current）；与主机 agent 记录的纪元有一个字段不同即
	// 不执行（EpochChanged）。
	Epoch EpochRef `json:"epoch"`

	// Sequence 是操作的序号：0 表示还没有操作；provider 每写一个新操作取
	// max(spec.sequence, status.completed.sequence) + 1（生命周期规格 §8.4.1）。
	// +kubebuilder:validation:Minimum=0
	Sequence int64 `json:"sequence"`

	// Operation 是操作。
	// +optional
	Operation *HostOperation `json:"operation,omitempty"`

	// Preconditions 是与集群绑定的操作的前置条件，主机 agent 对着状态文件里的绑定核对。
	// +optional
	Preconditions *TaskPreconditions `json:"preconditions,omitempty"`

	// Origin 是发起者；主机 agent 把它写进本地审计，provider 按它与类型判断操作是否已下发（RFC 0004
	// §4.4 不变量第 2 条）。
	// +optional
	Origin *TaskOrigin `json:"origin,omitempty"`

	// Deadline 是截止时间（hub 时间）；过期未开始的不再执行（DeadlineExceeded）。
	// +optional
	Deadline *metav1.Time `json:"deadline,omitempty"`
}

// OperationType 是操作的类型。v0.3.0 只有这七种；RFC 0004 §5.5 的 RestartService、RenewCertificates、
// KubeadmUpgrade、EtcdSnapshot、EtcdRestore、CollectDiagnostics、UpgradeHostAgent 在 v0.6，主机 agent
// 对不认识的类型答 Rejected/Unsupported。没有“执行命令”或“执行脚本”的类型。
//
// +kubebuilder:validation:Enum=Preflight;Remediate;StageArtifacts;Bootstrap;ApplyNodeConfig;Reset;Retire
type OperationType string

const (
	OperationPreflight       OperationType = "Preflight"
	OperationRemediate       OperationType = "Remediate"
	OperationStageArtifacts  OperationType = "StageArtifacts"
	OperationBootstrap       OperationType = "Bootstrap"
	OperationApplyNodeConfig OperationType = "ApplyNodeConfig"
	OperationReset           OperationType = "Reset"
	OperationRetire          OperationType = "Retire"
)

// HostOperation 是类型化的联合体：type 加该类型的参数，恰好设置 type 所指的那一个成员。
//
// +kubebuilder:validation:XValidation:rule="has(self.preflight) == (self.type == 'Preflight') && has(self.remediate) == (self.type == 'Remediate') && has(self.stageArtifacts) == (self.type == 'StageArtifacts') && has(self.bootstrap) == (self.type == 'Bootstrap') && has(self.applyNodeConfig) == (self.type == 'ApplyNodeConfig') && has(self.reset) == (self.type == 'Reset') && has(self.retire) == (self.type == 'Retire')",message="exactly the member named by type is set"
type HostOperation struct {
	// Type 是类型。
	Type OperationType `json:"type"`

	// Preflight 按档位运行预检，只读。
	// +optional
	Preflight *PreflightOp `json:"preflight,omitempty"`

	// Remediate 执行已授权的修复。
	// +optional
	Remediate *RemediateOp `json:"remediate,omitempty"`

	// StageArtifacts 取制品、校验、落盘并导入 containerd（决定 L-28）。
	// +optional
	StageArtifacts *StageArtifactsOp `json:"stageArtifacts,omitempty"`

	// Bootstrap 经引导适配器执行绑定到本主机 Machine 的引导数据（RFC 0004 §5.6）。
	// +optional
	Bootstrap *BootstrapOp `json:"bootstrap,omitempty"`

	// ApplyNodeConfig 写平台管理的节点配置。
	// +optional
	ApplyNodeConfig *ApplyNodeConfigOp `json:"applyNodeConfig,omitempty"`

	// Reset 是 kubeadm reset 加白名单清理（RFC 0004 §11.2）。
	// +optional
	Reset *ResetOp `json:"reset,omitempty"`

	// Retire 是身份退役：卸载主机 agent、销毁身份私钥，不清除数据（RFC 0004 §5.2）。
	// +optional
	Retire *RetireOp `json:"retire,omitempty"`
}

// PreflightOp 是预检的参数。
//
// +kubebuilder:validation:XValidation:rule="self.profile != 'GPU'",message="profile is Install or ControlPlane; GPU is an additional profile"
type PreflightOp struct {
	// Profile 是基本档位：Install，或有控制面资格的主机用 ControlPlane。
	Profile PreflightProfile `json:"profile"`

	// AdditionalProfiles 是附加档位，v0.3.0 只有 GPU：带 hosts.matrspace.com/gpu: "true" 标签的主机由
	// provider 附加（计划 XK27）。
	// +listType=set
	// +kubebuilder:validation:MaxItems=2
	// +kubebuilder:validation:XValidation:rule="self.all(p, p == 'GPU')",message="only GPU is an additional profile"
	// +optional
	AdditionalProfiles []PreflightProfile `json:"additionalProfiles,omitempty"`

	// PeerProbe 是节点间连通探测（N-07）：认领后、引导前，加入的控制面探测已在运行的控制面（决定 L-29）。
	// +optional
	PeerProbe *PeerProbe `json:"peerProbe,omitempty"`

	// VIPProbe 是控制面 VIP 的 ARP 探测（N-09）：首台控制面、KubeVIPARP 时。
	// +optional
	VIPProbe *VIPProbe `json:"vipProbe,omitempty"`
}

// PeerProbe 是节点间连通探测的目标。
type PeerProbe struct {
	// Targets 是探测目标，1 至 16 个。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Targets []ProbeTarget `json:"targets"`
}

// ProbeTarget 是一个探测目标。
type ProbeTarget struct {
	// Address 是目标的 IPv4 地址。
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:XValidation:rule="isIP(self) && ip(self).family() == 4",message="address must be an IPv4 address"
	Address string `json:"address"`

	// TCPPorts 是要连的 TCP 端口，1 至 8 个。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:Minimum=1
	// +kubebuilder:validation:items:Maximum=65535
	TCPPorts []int32 `json:"tcpPorts"`
}

// VIPProbe 是 VIP 的 ARP 探测参数：VIP 有人应答即拒绝。
type VIPProbe struct {
	// Address 是 VIP。
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:XValidation:rule="isIP(self) && ip(self).family() == 4",message="address must be an IPv4 address"
	Address string `json:"address"`
}

// RemediateOp 是修复的参数。fixes 必须是 Host.spec.preflight.allowedFixes 的子集：provider 写入时
// 核对，主机 agent 执行前另经 hub 代理读 Host 再核对一次（生命周期规格 §9.7.2）。这一条要看 Host，
// CRD 规则做不到。
//
// +kubebuilder:validation:XValidation:rule="!has(self.osrepo) || has(self.releaseManifestDigest)",message="osrepo needs releaseManifestDigest"
type RemediateOp struct {
	// Fixes 是要执行的修复，1 至 16 项。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Fixes []PreflightFixID `json:"fixes"`

	// OSRepo 是需要装包时用的离线软件源制品名（如 osrepo/rocky9.8）；制品 digest 由主机 agent 从
	// 已验签的版本清单里解析，不接受操作里直接给出的 digest（RFC 0004 §5.5“制品的来源”）。
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^osrepo/[A-Za-z0-9][A-Za-z0-9._+-]*$`
	// +optional
	OSRepo string `json:"osrepo,omitempty"`

	// ReleaseManifestDigest 是版本清单的 digest。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	// +optional
	ReleaseManifestDigest string `json:"releaseManifestDigest,omitempty"`
}

// StageArtifactsOp 是落盘制品的参数：只写版本清单（按 digest）与制品名，制品的 digest 由主机 agent
// 从已验签的清单里解析（RFC 0004 §5.5、§7.3）。
type StageArtifactsOp struct {
	// ReleaseManifestDigest 是版本清单的 digest（matr-platform/matr-release 的 manifestDigest）。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	ReleaseManifestDigest string `json:"releaseManifestDigest"`

	// Artifacts 是制品名（如 host-binaries/v1.36.8、host-images/v1.36.8），1 至 8 个。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=128
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9][a-z0-9-]*/[A-Za-z0-9][A-Za-z0-9._+-]*$`
	Artifacts []string `json:"artifacts"`
}

// BootstrapOp 是引导的参数（RFC 0004 §5.6；生命周期规格 §9.7.4）。主机 agent 按 dataSecret 的名字经
// hub 代理直接 get 这份 Secret，只在 provider 为这次认领建了授权时读得到（§8.5.3）。
//
// +kubebuilder:validation:XValidation:rule="has(self.dataSecret.namespace) && self.dataSecret.namespace.startsWith('matr-capi-')",message="dataSecret lives in a matr-capi-<cluster> namespace"
// +kubebuilder:validation:XValidation:rule="!has(self.kubeVIP) || self.controlPlane",message="kubeVIP is only for control-plane hosts"
type BootstrapOp struct {
	// DataSecret 是 Machine 的 spec.bootstrap.dataSecretName，在 matr-capi-<集群名>。
	DataSecret ObjectRef `json:"dataSecret"`

	// KubernetesVersion 是 Machine 的 spec.version：join 的引导数据里没有 Kubernetes 版本，主机 agent
	// 按它选用已落盘的主机二进制（RFC 0004 §5.6，决定 H-6）。
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^v[0-9]+[.][0-9]+[.][0-9]+$`
	KubernetesVersion string `json:"kubernetesVersion"`

	// ControlPlane 表示控制面 Machine。
	// +optional
	ControlPlane bool `json:"controlPlane,omitempty"`

	// NodeIP 是 provider 按预检 N-02 记下的节点 IP；确定性补全用它填 kubelet 的 node-ip 与控制面的
	// advertiseAddress。
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:XValidation:rule="isIP(self) && ip(self).family() == 4",message="nodeIP must be an IPv4 address"
	NodeIP string `json:"nodeIP"`

	// KubeVIP 是 kube-vip 的参数：控制面且 KubeVIPARP 时。
	// +optional
	KubeVIP *KubeVIPConfig `json:"kubeVIP,omitempty"`
}

// KubeVIPConfig 是主机上 kube-vip 静态 Pod 的参数。
type KubeVIPConfig struct {
	// Address 是 VIP（IPv4）。
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:XValidation:rule="isIP(self) && ip(self).family() == 4",message="address must be an IPv4 address"
	Address string `json:"address"`

	// Port 是 API 端口。
	// +kubebuilder:default=6443
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`

	// Interface 是承载 VIP 的网卡名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_.:-]+$`
	Interface string `json:"interface"`

	// Image 是版本元组里 kube-vip 镜像的规范引用（已由 StageArtifacts 固定导入）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:Pattern=`^[^\s]+$`
	Image string `json:"image"`
}

// ApplyNodeConfigOp 是写平台管理的节点配置的参数，至少一项。
//
// +kubebuilder:validation:XValidation:rule="has(self.kubeVIP) || has(self.registryHost)",message="applyNodeConfig names at least one item"
type ApplyNodeConfigOp struct {
	// KubeVIP 是 kube-vip 清单的去留：present 为假时把清单移出静态 Pod 目录并等 kubelet 删掉镜像
	// Pod，为真时放回（VIP 交接，生命周期规格 §8.6.4）。
	// +optional
	KubeVIP *KubeVIPDesired `json:"kubeVIP,omitempty"`

	// RegistryHost 是 hub 仓库的 containerd 主机项（计划 XK21，批次 5 的 X1-16 使用）。
	// +optional
	RegistryHost *RegistryHost `json:"registryHost,omitempty"`
}

// KubeVIPDesired 是 kube-vip 清单的期望状态。
type KubeVIPDesired struct {
	// Present 表示清单应当在静态 Pod 目录里。
	Present bool `json:"present"`

	// Config 是 kube-vip 的参数。
	Config KubeVIPConfig `json:"config"`
}

// RegistryHost 是一条 containerd 仓库主机项（不是镜像源，决定 L-4、计划 XK21）：
// /etc/containerd/certs.d/<address>/hosts.toml 加 ca.crt，格式照供应链规格 §12.3。CA 是平台根，由
// 主机 agent 从自己的信任包取，操作里不带任何证书材料；成员上的系统镜像仍只用固定导入的本地镜像。
type RegistryHost struct {
	// Address 是仓库的 host:port。
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=259
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?:[0-9]{1,5}$`
	Address string `json:"address"`
}

// ResetSemantics 是 Reset 的语义（RFC 0004 §11.2）。
//
// +kubebuilder:validation:Enum=Reentry;Reclaim
type ResetSemantics string

const (
	// ResetReentry 是同机重入：保留本地卷、镜像与预检修复。
	ResetReentry ResetSemantics = "Reentry"
	// ResetReclaim 是回收：另清除本地卷与已落盘的制品。
	ResetReclaim ResetSemantics = "Reclaim"
)

// ResetOp 是 Reset 的参数。
type ResetOp struct {
	// Semantics 是语义。
	Semantics ResetSemantics `json:"semantics"`
}

// RetireOp 是 Retire 的参数（没有参数）。
type RetireOp struct{}

// TaskPreconditions 是与集群绑定的操作的前置条件：主机 agent 用状态文件里的当前绑定核对，不一致即
// 拒绝并回报 Stale（RFC 0004 §5.5“前置条件”，§17.5 的主机一侧防线）。
type TaskPreconditions struct {
	// ClusterID 是平台的集群 ID。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ClusterID string `json:"clusterID"`

	// MachineUID 是 Machine 的 UID。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	MachineUID types.UID `json:"machineUID"`

	// NodeName 是节点名（= Host.spec.hostname）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	NodeName string `json:"nodeName"`
}

// TaskOrigin 是发起操作的对象（HostMachine、Host、HostAction、HostCluster，v0.6 起另有 UpgradePlan、
// HostRemediation、EtcdRestore、NodeMaintenance）。
type TaskOrigin struct {
	// Kind 是对象的种类。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[A-Z][A-Za-z0-9]*$`
	Kind string `json:"kind"`

	// Namespace 是对象的命名空间；集群级对象不填。
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// Name 是对象名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// UID 是对象的 UID。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	UID types.UID `json:"uid"`
}

// OperationPhase 是当前操作的阶段。
//
// +kubebuilder:validation:Enum=Running;Succeeded;Failed;Interrupted;Rejected
type OperationPhase string

const (
	OperationRunning     OperationPhase = "Running"
	OperationSucceeded   OperationPhase = "Succeeded"
	OperationFailed      OperationPhase = "Failed"
	OperationInterrupted OperationPhase = "Interrupted"
	OperationRejected    OperationPhase = "Rejected"
)

// 主机 agent 拒绝操作时 status.current.reason 的取值（生命周期规格 §6.6、§9.3）。
const (
	TaskReasonStale             = "Stale"
	TaskReasonEpochChanged      = "EpochChanged"
	TaskReasonNotReleased       = "NotReleased"
	TaskReasonSequenceRegressed = "SequenceRegressed"
	TaskReasonTaskUIDChanged    = "TaskUIDChanged"
	TaskReasonUnsupported       = "Unsupported"
	TaskReasonDeadlineExceeded  = "DeadlineExceeded"
	TaskReasonInvalidParameters = "InvalidParameters"
	TaskReasonStateLost         = "StateLost"
)

// HostTaskStatus 是主机 agent 写的执行结果。结果摘要总量不超过 4 KiB（RFC 0004 §5.5）：消息至多
// 10 条、每条至多 256 字节。
type HostTaskStatus struct {
	// Completed 是已完成的（任务对象 UID, 纪元, 序号），与主机 agent 的状态文件一致。
	// +optional
	Completed *CompletedOp `json:"completed,omitempty"`

	// Current 是当前（或最近一个）操作的进展。
	// +optional
	Current *CurrentOp `json:"current,omitempty"`

	// Messages 是有界的消息。
	// +kubebuilder:validation:MaxItems=10
	// +kubebuilder:validation:items:MaxLength=256
	// +optional
	Messages []string `json:"messages,omitempty"`

	// Artifacts 是本次操作已核对的制品。
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=20
	// +optional
	Artifacts []VerifiedArtifact `json:"artifacts,omitempty"`
}

// CompletedOp 是已完成的操作标识。taskUID 必须等于本对象的 metadata.uid（准入策略 H1，CRD 规则
// 读不到 metadata.uid）。
type CompletedOp struct {
	// TaskUID 是任务对象的 UID。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	TaskUID types.UID `json:"taskUID"`

	// Epoch 是纪元。
	Epoch EpochRef `json:"epoch"`

	// Sequence 是序号。
	// +kubebuilder:validation:Minimum=0
	Sequence int64 `json:"sequence"`
}

// CurrentOp 是当前（或最近一个）操作的进展。
type CurrentOp struct {
	// Sequence 是操作的序号。
	// +kubebuilder:validation:Minimum=1
	Sequence int64 `json:"sequence"`

	// Type 是操作的类型。
	Type OperationType `json:"type"`

	// Phase 是阶段。
	Phase OperationPhase `json:"phase"`

	// Reason 是 Failed、Interrupted、Rejected 的原因（Rejected 时取上面的 TaskReason* 之一）。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`

	// Step 是当前步骤（例如 Bootstrap 的 FetchData、Validate、WriteFiles、KubeVIP、Kubeadm、Finalize）。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Step string `json:"step,omitempty"`

	// StartTime 是开始时间。
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// CompletionTime 是结束时间。
	// +optional
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`
}

// HostTask 放一台主机当前这一个类型化的操作，带（hub 纪元, 序号）。每台主机一个，与 Host
// 同名；只有 provider 写 spec，主机 agent 只写 status。没有“执行命令”或“执行脚本”的类型。
// 不并行：上一个操作结束后才写下一个（RFC 0004 §5.5，§24 第 12 条）。
//
// 范围：带命名空间，放在 matr-hosts（RFC 0004 §4.1、§5.5）。名字与 Host 相同，是至多 63 个字符的
// 小写 DNS 标签。
//
// 依据：总体设计 4.5“主机身份与入网”；RFC 0004 §4.1、§5.5、§21、附录 B.4；RFC 0002 §11.1、
// §11.5；生命周期规格 §6.6。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=htask
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Seq",type="integer",JSONPath=".spec.sequence"
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".spec.operation.type"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.current.phase"
// +kubebuilder:printcolumn:name="Completed",type="integer",JSONPath=".status.completed.sequence"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="host task name must be a DNS label of at most 63 characters (the Host name)"
type HostTask struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec HostTaskSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status HostTaskStatus `json:"status,omitzero"`
}

// HostTaskList 是 HostTask 的列表。
//
// +kubebuilder:object:root=true
type HostTaskList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostTask `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&HostTask{}, &HostTaskList{}))
}
