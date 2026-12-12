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
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

// ClusterReportSpec 是集群控制器写给 agent 的内容。v0.3.0 没有字段：从 Recovery 镜像的放行、孤儿
// 处置决定与漂移修正开关的 hub 侧默认值随 hub 恢复流程在 v0.6 加（RFC 0002 §6.9、§6.10、§12.6）。
type ClusterReportSpec struct{}

// ReportProfile 是集群画像。
type ReportProfile struct {
	// KubernetesVersion 是成员集群 apiserver 报告的版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`

	// Nodes 是节点总数。
	// +optional
	Nodes int32 `json:"nodes,omitempty"`

	// ReadyNodes 是 Ready 节点数。
	// +optional
	ReadyNodes int32 `json:"readyNodes,omitempty"`

	// Capacity 是按资源名汇总的节点容量（含 GPU 等扩展资源），形同 corev1.ResourceList。
	// +kubebuilder:validation:MaxProperties=64
	// +optional
	Capacity map[string]resource.Quantity `json:"capacity,omitempty"`
}

// ReportAgent 是 agent 自身的情况。
type ReportAgent struct {
	// Version 是 agent 的版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Version string `json:"version,omitempty"`

	// Contract 是 agent 的契约版本（RFC 0002 §6.1）。
	// +optional
	Contract int32 `json:"contract,omitempty"`

	// Instance 是上报的 agent 实例（Pod 名）。
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Instance string `json:"instance,omitempty"`

	// Leader 表示这个实例持有成员集群内的选主 Lease（RFC 0002 §6.8）。
	// +optional
	Leader bool `json:"leader,omitempty"`

	// StartTime 是这个实例的启动时间。
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// PrivilegeProfile 是安装时所选的档位，只用来核对（RFC 0002 §5.6、§7.2）。
	// +optional
	PrivilegeProfile PrivilegeProfile `json:"privilegeProfile,omitempty"`

	// CertificateSerial 是 agent 当前使用的证书序列号（十六进制）。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	CertificateSerial string `json:"certificateSerial,omitempty"`

	// CertificateNotAfter 是该证书的到期时间。
	// +optional
	CertificateNotAfter *metav1.Time `json:"certificateNotAfter,omitempty"`

	// JWKSVersion 是 agent 持有的断言公钥集版本（RFC 0001 §7.4）。
	// +optional
	JWKSVersion int64 `json:"jwksVersion,omitempty"`

	// TrustBundleVersion 是 agent 持有的信任包版本（RFC 0002 §4.3）。
	// +optional
	TrustBundleVersion int64 `json:"trustBundleVersion,omitempty"`

	// KubeSystemUID 是成员集群 kube-system 命名空间的 UID。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	KubeSystemUID string `json:"kubeSystemUID,omitempty"`

	// RegistryEndpoint 是 agent 拉组件 chart 用的仓库：<主机>[:<端口>][/<前缀>]，取自成员集群本地的 Secret
	// matr-system/matr-registry（安装 agent 时写入，hub 不写它；决定 X3-D10）。纳管集群上它与
	// Cluster.spec.registry.endpoint 都有值又不同时，内容控制器冻结该集群的组件（RegistryMismatch），因为
	// hub 注入 chart 的镜像仓库取自后者。格式与上限同 Cluster.spec.registry.endpoint；为空表示没有配置。
	//
	// 上报方的义务：这个值来自成员集群管理员可以手改的 Secret，而 agent 的事实、隧道与交付情况在同一次
	// ClusterReport 状态写入里，一个过不了校验的值会让整次写入被拒、hub 上这个集群的事实随之过期。所以
	// agent 只上报它读 Secret 时校验通过的值（<主机>[:<端口>][/<前缀>]，不带协议，至多 512 个字符）；
	// Secret 缺失或值不合格式时报空，原因由该集群组件类 BundleDeployment 的条件说明（计划 X3-W2、X3-W7）。
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:XValidation:rule="!self.contains('://')",message="registryEndpoint must not include a scheme"
	// +optional
	RegistryEndpoint string `json:"registryEndpoint,omitempty"`

	// TrustSigners 是成员集群本地的 Secret matr-system/matr-trust 里组件签名者公钥的指纹
	// （sha256:<SubjectPublicKeyInfo 的 SHA-256 十六进制>），至多 8 个。agent 只用这些公钥在本地验 chart 的
	// 签名（RFC 0002 §7.3），上报只供核对与排障。
	//
	// 上报方的义务（理由同 RegistryEndpoint）：只报信任文件校验通过（至多 8 个签名者、指纹与公钥相符）
	// 之后的指纹，去重并排序——同一把公钥可以用不同的 names 列两次，而这里是集合，重复会让整次写入被拒；
	// 信任文件缺失或校验不过时报空（计划 X3-W2、X3-W7）。
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:Pattern=`^sha256:[0-9a-f]{64}$`
	// +listType=set
	// +optional
	TrustSigners []string `json:"trustSigners,omitempty"`
}

// ProbeResult 是受限 impersonation 探测的结论（RFC 0001 §9.3 的两步探测）。
//
// +kubebuilder:validation:Enum=Available;Unavailable;Misconfigured
type ProbeResult string

const (
	// ProbeAvailable：第 1 步允许、第 2 步成功，受限 impersonation 可用。
	ProbeAvailable ProbeResult = "Available"
	// ProbeUnavailable：第 1 步允许、第 2 步被拒，受限 impersonation 不可用。
	ProbeUnavailable ProbeResult = "Unavailable"
	// ProbeMisconfigured：第 1 步不允许，规则没有下发或被改动；不作为进入回退档的依据。
	ProbeMisconfigured ProbeResult = "Misconfigured"
)

// ConstrainedImpersonationProbe 是一次受限 impersonation 探测。集群控制器据此写平台 Cluster 的
// ImpersonationReady 条件（RFC 0002 §6.10、§8.2）。
type ConstrainedImpersonationProbe struct {
	// Result 是探测结论。
	Result ProbeResult `json:"result"`

	// Message 是探测的细节（被拒请求返回的消息等）。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Message string `json:"message,omitempty"`

	// ProbeTime 是探测的时间。探测在启动时、与 apiserver 重新建立连接后、之后每 10 分钟各做一次。
	// +optional
	ProbeTime *metav1.Time `json:"probeTime,omitempty"`
}

// SelfCheckOutcome 是一项自检的结论。
//
// +kubebuilder:validation:Enum=Passed;Failed;Error
type SelfCheckOutcome string

const (
	// SelfCheckPassed：被检身份没有不该有的权限。
	SelfCheckPassed SelfCheckOutcome = "Passed"
	// SelfCheckFailed：访问检查允许了不该允许的动作；对应目标的 MCP 关闭。
	SelfCheckFailed SelfCheckOutcome = "Failed"
	// SelfCheckError：访问检查没有做成，按失败处理（失败方向是关闭）。
	SelfCheckError SelfCheckOutcome = "Error"
)

// SelfCheckResult 是一个被检身份的一项自检的结果（RFC 0001 §9.2“自检与不变量检查”；计划 K14）。
// 检查由 internal/impcheck 定义，agent 以 matr-agent 身份发 SubjectAccessReview 执行。
type SelfCheckResult struct {
	// Identity 是被检身份：<命名空间>/<ServiceAccount 名>。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Identity string `json:"identity"`

	// Check 是检查项的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Check string `json:"check"`

	// Outcome 是结论。
	Outcome SelfCheckOutcome `json:"outcome"`

	// Message 说明失败在哪个动词与资源上，或访问检查的错误。
	// +kubebuilder:validation:MaxLength=512
	// +optional
	Message string `json:"message,omitempty"`
}

// ReportCapabilities 是成员集群的能力。
type ReportCapabilities struct {
	// ConstrainedImpersonation 是受限 impersonation 的最近一次探测。
	// +optional
	ConstrainedImpersonation *ConstrainedImpersonationProbe `json:"constrainedImpersonation,omitempty"`

	// SelfCheck 是最近一轮自检的逐项结果，按（identity, check）合并。
	// +listType=map
	// +listMapKey=identity
	// +listMapKey=check
	// +kubebuilder:validation:MaxItems=64
	// +optional
	SelfCheck []SelfCheckResult `json:"selfCheck,omitempty"`

	// SelfCheckTime 是最近一轮自检完成的时间；为空表示首轮自检尚未完成。
	// +optional
	SelfCheckTime *metav1.Time `json:"selfCheckTime,omitempty"`
}

// ReportClock 是成员集群相对 hub 的时钟偏差，agent 在拉取连接上按 NTP 四时间戳测量（RFC 0002 §6.1）。
// 偏差超过 2 秒或变化超过 1 秒时才写。
type ReportClock struct {
	// OffsetMilliseconds 是本地时钟减 hub 时钟的估计值。
	// +optional
	OffsetMilliseconds int64 `json:"offsetMilliseconds,omitempty"`

	// RTTMilliseconds 是测量时的往返时间。
	// +optional
	RTTMilliseconds int64 `json:"rttMilliseconds,omitempty"`

	// MeasureTime 是测量的时间。
	// +optional
	MeasureTime *metav1.Time `json:"measureTime,omitempty"`
}

// ReportTunnel 是隧道的情况。网关对 Cluster 的 status 没有写权限，集群控制器据此写 TunnelReachable，
// 只作展示。
type ReportTunnel struct {
	// Connected 表示 agent 一侧的隧道会话已建立。
	// +optional
	Connected bool `json:"connected,omitempty"`

	// ConnectedSince 是会话建立的时间。
	// +optional
	ConnectedSince *metav1.Time `json:"connectedSince,omitempty"`

	// LastInboundProbeTime 是最后一次收到网关经隧道发来的 /healthz 探测的时间。
	// +optional
	LastInboundProbeTime *metav1.Time `json:"lastInboundProbeTime,omitempty"`
}

// ReportCache 是查询下推缓存的规模（RFC 0002 §6.10、§10.1）。
type ReportCache struct {
	// Types 是缓存的资源类型数。
	// +optional
	Types int32 `json:"types,omitempty"`

	// Objects 是缓存的对象数。
	// +optional
	Objects int64 `json:"objects,omitempty"`

	// MemoryBytes 是缓存占用的内存估计。
	// +optional
	MemoryBytes int64 `json:"memoryBytes,omitempty"`
}

// DeliveryEntry 是一个被暂停或成为孤儿的 BundleDeployment（RFC 0002 §6.9 重连后的比对表）。
type DeliveryEntry struct {
	// UID 是 BundleDeployment 的 UID。孤儿是 agent 本地清单里记着、hub 上没经过删除时间戳就消失了的
	// 那一个；孤儿处置决定以（UID, hub 纪元）为键。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	UID string `json:"uid,omitempty"`

	// Name 是 BundleDeployment 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// Reason 是暂停或成为孤儿的原因，如代数倒退。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`
}

// ReportDelivery 是下发的情况（RFC 0002 §6.9）。
type ReportDelivery struct {
	// Paused 表示 agent 暂停了全部下发。
	// +optional
	Paused bool `json:"paused,omitempty"`

	// Reason 是暂停的原因。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`

	// Epoch 是 agent 持久化的、最后一次见到的 hub 纪元。
	// +optional
	Epoch *opsv1alpha1.EpochRef `json:"epoch,omitempty"`

	// Held 是因代数倒退等原因暂停的 BundleDeployment，至多 50 条。
	// +kubebuilder:validation:MaxItems=50
	// +listType=atomic
	// +optional
	Held []DeliveryEntry `json:"held,omitempty"`

	// Orphans 是孤儿：成员集群上有内容、hub 上已没有对应的 BundleDeployment，至多 50 条。
	// +kubebuilder:validation:MaxItems=50
	// +listType=atomic
	// +optional
	Orphans []DeliveryEntry `json:"orphans,omitempty"`
}

// ClusterReportStatus 是 agent 的上报（RFC 0002 §6.10）。变化时写，两次之间至少 30 秒；每 10 分钟
// 全量一次。上报只进 status，不参与涉及授权的选择（RFC 0002 §5.6）。
type ClusterReportStatus struct {
	// ObservedGeneration 是 agent 最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Profile 是集群画像。
	// +optional
	Profile *ReportProfile `json:"profile,omitempty"`

	// Agent 是 agent 自身的情况。
	// +optional
	Agent *ReportAgent `json:"agent,omitempty"`

	// Capabilities 是能力：受限 impersonation 的探测与自检。
	// +optional
	Capabilities *ReportCapabilities `json:"capabilities,omitempty"`

	// Clock 是相对 hub 的时钟偏差。
	// +optional
	Clock *ReportClock `json:"clock,omitempty"`

	// Tunnel 是隧道的情况。
	// +optional
	Tunnel *ReportTunnel `json:"tunnel,omitempty"`

	// Cache 是查询下推缓存的规模。
	// +optional
	Cache *ReportCache `json:"cache,omitempty"`

	// Delivery 是下发的情况。
	// +optional
	Delivery *ReportDelivery `json:"delivery,omitempty"`

	// AboutAPIConflict 表示成员集群的 About API 属性已被写成另一个值，agent 没有覆盖（RFC 0002 §4.1）。
	// +optional
	AboutAPIConflict bool `json:"aboutAPIConflict,omitempty"`
}

// ClusterReport 是 agent 的状态上报：status 由 agent 写，spec 由集群控制器写。
// agent 读不到也写不了平台 Cluster，上报一律先落在这里，再由集群控制器汇总进 Cluster 的 status。
// Hub 类型同样有一份，由网关进程内的 agent 写（计划 K15）。
//
// 范围：带命名空间，每个集群命名空间 matr-cluster-<名> 一个，对象名为 report（RFC 0002
// §6.10、§15）。
//
// 依据：总体设计 4.4；RFC 0002 §5.4、§6.9、§6.10、§12.6、§15；RFC 0001 §7.4、§9.3、§14。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=pclr
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'report'",message="each cluster namespace has one ClusterReport named report"
// +kubebuilder:printcolumn:name="Agent",type="string",JSONPath=".status.agent.version"
// +kubebuilder:printcolumn:name="Impersonation",type="string",JSONPath=".status.capabilities.constrainedImpersonation.result"
// +kubebuilder:printcolumn:name="Tunnel",type="boolean",JSONPath=".status.tunnel.connected"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ClusterReport struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是集群控制器写给 agent 的内容。
	// +optional
	Spec ClusterReportSpec `json:"spec,omitempty"`

	// Status 是 agent 的上报。
	// +optional
	Status ClusterReportStatus `json:"status,omitempty"`
}

// ClusterReportList 是 ClusterReport 的列表。
//
// +kubebuilder:object:root=true
type ClusterReportList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterReport `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&ClusterReport{}, &ClusterReportList{}))
}
