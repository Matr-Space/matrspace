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
	"crypto/sha256"
	"encoding/hex"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EnrollmentType 是请求的类型（RFC 0002 §4.2、§4.4、§4.6、§12.5）。
//
// +kubebuilder:validation:Enum=Initial;Renewal;Recovery;RecoveryWindow;Adoption
type EnrollmentType string

const (
	// EnrollmentInitial 是首次入网，凭 join token（RFC 0002 §4.2）。
	EnrollmentInitial EnrollmentType = "Initial"
	// EnrollmentRenewal 是续期，凭当前证书私钥的持有证明，自动批准（RFC 0002 §4.4）。
	EnrollmentRenewal EnrollmentType = "Renewal"
	// EnrollmentRecovery 是恢复：凭恢复令牌重走入网（RFC 0002 §4.6 路径二），或凭过期证书的持有证明
	// 受限续期（路径一，v0.6）。
	EnrollmentRecovery EnrollmentType = "Recovery"
	// EnrollmentRecoveryWindow 是平台管理员为受限续期打开的恢复窗口（RFC 0002 §4.6 路径一，v0.6）。
	EnrollmentRecoveryWindow EnrollmentType = "RecoveryWindow"
	// EnrollmentAdoption 是 hub 恢复后网关为不认识的集群 ID 建的接管记录（RFC 0002 §12.5，v0.6）。
	EnrollmentAdoption EnrollmentType = "Adoption"
)

// EnrollmentSubjectKind 是请求的主体类型。
//
// +kubebuilder:validation:Enum=Agent;Host
type EnrollmentSubjectKind string

const (
	// SubjectAgent 是成员集群的 agent。
	SubjectAgent EnrollmentSubjectKind = "Agent"
	// SubjectHost 是主机 agent（RFC 0002 §11.2），由 C 线实现。
	SubjectHost EnrollmentSubjectKind = "Host"
)

// EnrollmentSubject 是请求的主体。Agent 主体总带集群 ID；Host 主体不带集群 ID，主机 ID 可有可无：
// 首次入网时还没有，注册控制器批准时才分配，写在 status.hostID（RFC 0002 §11.2 第 6 步）；subject
// 创建后不可变，所以不能等批准后再补进 spec。spec 里带主机 ID 的只有带原 ID 重新入网之类的请求
// （§11.3）。各类型的 Host 请求还要带什么，由 C 线（计划 X1）定。
//
// +kubebuilder:validation:XValidation:rule="self.kind == 'Agent' ? (has(self.clusterID) && !has(self.hostID)) : !has(self.clusterID)",message="an Agent subject names a clusterID and no hostID, a Host subject names no clusterID"
type EnrollmentSubject struct {
	// Kind 是主体类型。
	Kind EnrollmentSubjectKind `json:"kind"`

	// ClusterID 是集群 ID，由网关从 Cluster 取（不信请求里的自报）。字符集同 Cluster 的 spec.clusterID。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	ClusterID string `json:"clusterID,omitempty"`

	// HostID 是请求所指的已有主机 ID（RFC 0002 §11.3）；首次入网不带。它要进证书的 URI SAN
	// matr:host:<ID> 与 RoleBinding 名，字符集限为 DNS 标签。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	HostID string `json:"hostID,omitempty"`
}

// EnrollmentDecision 是批准决定。
//
// +kubebuilder:validation:Enum=Pending;Approved;Denied
type EnrollmentDecision string

const (
	// DecisionPending 是待定。
	DecisionPending EnrollmentDecision = "Pending"
	// DecisionApproved 是批准：Manual 时由平台管理员写（要求 console 通道、session 类别与重新认证，
	// hub 准入策略），Automatic 时由注册控制器写。
	DecisionApproved EnrollmentDecision = "Approved"
	// DecisionDenied 是拒绝。
	DecisionDenied EnrollmentDecision = "Denied"
)

// EnrollmentFacts 是 agent 自报的事实，只用于核对与展示（RFC 0002 §4.2 第 5、8 步；§5.6）。
// SourceAddress 由网关取连接对端，不是自报。Host 是主机 agent 的事实，只出现在 Host 主体的请求上。
type EnrollmentFacts struct {
	// KubeSystemUID 是成员集群 kube-system 命名空间的 UID。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	KubeSystemUID string `json:"kubeSystemUID,omitempty"`

	// KubernetesVersion 是成员集群的 Kubernetes 版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`

	// Nodes 是节点数。
	// +optional
	Nodes int32 `json:"nodes,omitempty"`

	// AgentVersion 是 agent 的版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	AgentVersion string `json:"agentVersion,omitempty"`

	// AgentContract 是 agent 的契约版本。
	// +optional
	AgentContract int32 `json:"agentContract,omitempty"`

	// PrivilegeProfile 是成员集群管理员安装时选的档位。
	// +optional
	PrivilegeProfile PrivilegeProfile `json:"privilegeProfile,omitempty"`

	// SourceAddress 是请求的来源地址。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	SourceAddress string `json:"sourceAddress,omitempty"`

	// Host 是主机 agent 上报的事实（生命周期规格 §6.7、§7.4）。Initial 的 Host 请求必带。
	// +optional
	Host *HostEnrollmentFacts `json:"host,omitempty"`
}

// HostEnrollmentFacts 是主机首次入网时上报的事实（RFC 0002 §11.2；生命周期规格 §6.7、§7.4）。
//
// pool 由网关从入网令牌取，不是自报。machineID、productUUID、macs、sshHostKeys 批准后成为
// Host.spec.identity（provider 原样抄写），所以按身份指纹的格式校验：格式不对的身份在这里就被拒，
// 不会等到签发证书之后才在 provider 写 Host 时失败。其余几项只用于核对与展示，只按长度设界：
// 例如新装的 Rocky 主机名常是 localhost.localdomain，SSH 入网的主机名由预检 N-05 修复，不该挡住入网；
// 脚本入网用它作 Host 的名字，是否是合法的 DNS 标签由注册控制器判并给出原因。
type HostEnrollmentFacts struct {
	// Pool 是 HostPool 的名字，网关从令牌 mht1.<池>.<id>.<密文> 取得。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Pool string `json:"pool"`

	// Hostname 是主机的实际主机名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	Hostname string `json:"hostname"`

	// MachineID 是 /etc/machine-id：32 位小写十六进制。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{32}$`
	MachineID string `json:"machineID"`

	// ProductUUID 是 /sys/class/dmi/id/product_uuid（内核按 SMBIOS 版本输出大写或小写）。
	// +kubebuilder:validation:Pattern=`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`
	ProductUUID string `json:"productUUID"`

	// OSID 是 /etc/os-release 的 ID。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	OSID string `json:"osID,omitempty"`

	// OSVersionID 是 /etc/os-release 的 VERSION_ID。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	OSVersionID string `json:"osVersionID,omitempty"`

	// Kernel 是 uname -r。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Kernel string `json:"kernel,omitempty"`

	// Arch 是 Go 的架构名（amd64）。
	// +kubebuilder:validation:MaxLength=32
	// +optional
	Arch string `json:"arch,omitempty"`

	// MACs 是物理网卡的硬件地址（小写；以太网 6 个八位组，InfiniBand 20 个），1 至 16 个。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=59
	// +kubebuilder:validation:items:Pattern=`^[0-9a-f]{2}(:[0-9a-f]{2}){5,19}$`
	MACs []string `json:"macs"`

	// Addresses 是主机上的 IP 地址，至多 16 个。
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=45
	// +kubebuilder:validation:items:XValidation:rule="isIP(self)",message="addresses must be IP addresses"
	// +optional
	Addresses []string `json:"addresses,omitempty"`

	// SSHHostKeys 是 SSH 主机密钥的指纹："SHA256:<无填充 base64>"，至多 8 个。SSH 入网时注册控制器拿它与
	// Host.spec.bootstrap.ssh.hostKeyFingerprints 比对后才自动批准。
	// +listType=set
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:Pattern=`^SHA256:[A-Za-z0-9+/]{43}$`
	// +optional
	SSHHostKeys []string `json:"sshHostKeys,omitempty"`
}

// EnrollmentSpec 是请求本身，由网关创建（RecoveryWindow 由平台管理员创建）。除 decision 外创建后都
// 不可变；规则放在 spec 这一层，不放在各字段上：可选字段上的转换规则不作用于设置或删除这个字段的更新
// （RFC 0002 附录 A 第 19 条）。decision 一旦离开 Pending 就不再改。Host 的 Initial 请求必带
// reported.host：批准后 provider 按它写 Host 的身份指纹（生命周期规格 §6.7）；Agent 的请求不带它。
//
// +kubebuilder:validation:XValidation:rule="self.type == oldSelf.type && self.subject == oldSelf.subject",message="type and subject are immutable"
// +kubebuilder:validation:XValidation:rule="has(self.requestID) == has(oldSelf.requestID) && (!has(self.requestID) || self.requestID == oldSelf.requestID) && has(self.tokenID) == has(oldSelf.tokenID) && (!has(self.tokenID) || self.tokenID == oldSelf.tokenID) && has(self.tokenSecretHash) == has(oldSelf.tokenSecretHash) && (!has(self.tokenSecretHash) || self.tokenSecretHash == oldSelf.tokenSecretHash)",message="requestID, tokenID and tokenSecretHash are immutable"
// +kubebuilder:validation:XValidation:rule="has(self.publicKey) == has(oldSelf.publicKey) && (!has(self.publicKey) || self.publicKey == oldSelf.publicKey) && has(self.csr) == has(oldSelf.csr) && (!has(self.csr) || self.csr == oldSelf.csr) && has(self.proof) == has(oldSelf.proof) && (!has(self.proof) || self.proof == oldSelf.proof)",message="publicKey, csr and proof are immutable"
// +kubebuilder:validation:XValidation:rule="has(self.reported) == has(oldSelf.reported) && (!has(self.reported) || self.reported == oldSelf.reported) && has(self.expiresAt) == has(oldSelf.expiresAt) && (!has(self.expiresAt) || self.expiresAt == oldSelf.expiresAt)",message="reported and expiresAt are immutable"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.decision) || oldSelf.decision == 'Pending' || (has(self.decision) && self.decision == oldSelf.decision)",message="decision is final once it leaves Pending"
// +kubebuilder:validation:XValidation:rule="!(self.type in ['Initial', 'Renewal', 'Recovery']) || (has(self.requestID) && has(self.publicKey) && has(self.csr))",message="Initial, Renewal and Recovery requests carry requestID, publicKey and csr"
// +kubebuilder:validation:XValidation:rule="self.type != 'Initial' || (has(self.tokenID) && has(self.tokenSecretHash))",message="an Initial request carries a join token"
// +kubebuilder:validation:XValidation:rule="self.type != 'Renewal' || has(self.proof)",message="a Renewal request carries a proof of possession"
// +kubebuilder:validation:XValidation:rule="self.type != 'Recovery' || (has(self.tokenID) && has(self.tokenSecretHash)) || has(self.proof)",message="a Recovery request carries a recovery token or a proof of possession"
// +kubebuilder:validation:XValidation:rule="self.type != 'RecoveryWindow' || has(self.expiresAt)",message="a RecoveryWindow carries expiresAt"
// +kubebuilder:validation:XValidation:rule="self.subject.kind != 'Host' || self.type != 'Initial' || (has(self.reported) && has(self.reported.host))",message="an Initial Host request carries reported.host"
// +kubebuilder:validation:XValidation:rule="self.subject.kind == 'Host' || !has(self.reported) || !has(self.reported.host)",message="only Host requests carry reported.host"
type EnrollmentSpec struct {
	// Type 是请求的类型。
	Type EnrollmentType `json:"type"`

	// Subject 是请求的主体。
	Subject EnrollmentSubject `json:"subject"`

	// RequestID 是 agent 生成的请求 ID（小写 UUID）；同一令牌加同一请求 ID 的重试得到同一个 Enrollment。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	// +optional
	RequestID string `json:"requestID,omitempty"`

	// TokenID 是入网令牌或恢复令牌的公开标识。
	// +kubebuilder:validation:Pattern=`^[a-z0-9]{1,32}$`
	// +optional
	TokenID string `json:"tokenID,omitempty"`

	// TokenSecretHash 是令牌密文的哈希：sha256:<64 位十六进制>。网关只转交，比对在注册控制器里
	// （RFC 0002 §4.2 第 6、7 步）。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	// +optional
	TokenSecretHash string `json:"tokenSecretHash,omitempty"`

	// PublicKey 是请求的公钥（PEM，PKIX）；网关用它核对轮询签名，注册控制器核对它与 CSR 里的公钥相同。
	// +kubebuilder:validation:MaxLength=4096
	// +optional
	PublicKey string `json:"publicKey,omitempty"`

	// CSR 是证书请求（PEM，PKCS#10），至多 4 KiB；签发只取其中的公钥（RFC 0002 §4.3）。
	// +kubebuilder:validation:MaxLength=4096
	// +optional
	CSR string `json:"csr,omitempty"`

	// Proof 是持有证明（base64 编码的 ASN.1 ECDSA 签名）：Renewal 用当前证书的私钥签（RFC 0002 §4.4）。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Proof string `json:"proof,omitempty"`

	// Reported 是 agent 自报的事实。
	// +optional
	Reported *EnrollmentFacts `json:"reported,omitempty"`

	// Decision 是批准决定。
	// +kubebuilder:default=Pending
	// +optional
	Decision EnrollmentDecision `json:"decision,omitempty"`

	// ExpiresAt 是恢复窗口的到期时间，至多 7 天之后（只对 RecoveryWindow）。
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}

// EnrollmentPhase 是处理的阶段。
//
// +kubebuilder:validation:Enum=Pending;AwaitingApproval;Approved;Issued;Denied
type EnrollmentPhase string

const (
	// EnrollmentPhasePending 是注册控制器尚未处理。
	EnrollmentPhasePending EnrollmentPhase = "Pending"
	// EnrollmentPhaseAwaitingApproval 是核对通过，等平台管理员批准（或 Automatic 下档位不一致）。
	EnrollmentPhaseAwaitingApproval EnrollmentPhase = "AwaitingApproval"
	// EnrollmentPhaseApproved 是已批准、尚未签发。
	EnrollmentPhaseApproved EnrollmentPhase = "Approved"
	// EnrollmentPhaseIssued 是证书已签发，写在 status.certificate。
	EnrollmentPhaseIssued EnrollmentPhase = "Issued"
	// EnrollmentPhaseDenied 是拒绝，原因写在 status.reason。
	EnrollmentPhaseDenied EnrollmentPhase = "Denied"
)

// Denied 时 status.reason 的取值。
const (
	EnrollmentReasonTokenInvalid                  = "TokenInvalid"
	EnrollmentReasonTokenMismatch                 = "TokenMismatch"
	EnrollmentReasonTokenAlreadyUsed              = "TokenAlreadyUsed"
	EnrollmentReasonTokenClusterMismatch          = "TokenClusterMismatch"
	EnrollmentReasonCSRInvalid                    = "CSRInvalid"
	EnrollmentReasonProofInvalid                  = "ProofInvalid"
	EnrollmentReasonCertificateRevoked            = "CertificateRevoked"
	EnrollmentReasonKubeSystemUIDMismatch         = "KubeSystemUIDMismatch"
	EnrollmentReasonRestrictedProfileNotAvailable = "RestrictedProfileNotAvailable"
	EnrollmentReasonRejected                      = "Rejected"
)

// EnrollmentStatus 是 Enrollment 的处理结果，由注册控制器写；FirstSeenTime 由网关写。
type EnrollmentStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Phase 是处理的阶段。
	// +optional
	Phase EnrollmentPhase `json:"phase,omitempty"`

	// Reason 是 Denied 或停在 AwaitingApproval 的原因。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message 是给人看的说明。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Message string `json:"message,omitempty"`

	// HostID 是 Host 主体批准时分配（或带原 ID 重新入网时保留）的主机 ID，证书按它签发；provider 据此
	// 创建或更新主机对象（RFC 0002 §11.2 第 6 步）。一经写入不能改也不能删（Enrollment 根上的规则）。
	// Agent 主体不用。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	HostID string `json:"hostID,omitempty"`

	// HostName 是这个 Enrollment 所属的 Host 的名字，由注册控制器写（生命周期规格 §6.7、§7.2）：SSH
	// 入网是令牌绑定的 Host，脚本入网是按上报的主机名新建的 Host。provider 据此关联（§8.4.5）。一经
	// 写入不能改也不能删（Enrollment 根上的规则）。Agent 主体不用。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	HostName string `json:"hostName,omitempty"`

	// Certificate 是签出的证书链（PEM：叶子加 agent 中间 CA）。
	// +kubebuilder:validation:MaxLength=16384
	// +optional
	Certificate string `json:"certificate,omitempty"`

	// SerialNumber 是签出证书的序列号（十六进制）；网关按它找到 Enrollment，写 FirstSeenTime。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	SerialNumber string `json:"serialNumber,omitempty"`

	// NotAfter 是签出证书的到期时间。
	// +optional
	NotAfter *metav1.Time `json:"notAfter,omitempty"`

	// FirstSeenTime 是网关第一次在 mTLS 里见到这张证书的时刻（RFC 0002 §4.4 第 6 步）。
	// +optional
	FirstSeenTime *metav1.Time `json:"firstSeenTime,omitempty"`

	// CompletionTime 是进入 Issued 或 Denied 的时刻；控制器在此 1 小时后回收对象。
	// +optional
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`
}

// Enrollment 是入网、续期、恢复、恢复窗口与接管的请求与批准，类型为 Initial、Renewal、
// Recovery、RecoveryWindow、Adoption。一次性的操作写成单独的请求对象，不放进 Cluster 或
// Host 的 spec。v0.3.0 实现 Initial、Renewal 与凭恢复令牌的 Recovery；RecoveryWindow 与 Adoption
// 随受限续期与 hub 恢复流程在 v0.6 实现。
//
// 范围：带命名空间：集群命名空间 matr-cluster-<名>、主机的在 matr-hosts、接管记录在
// matr-registration（RFC 0002 §15）。
//
// 依据：总体设计 4.4、4.5；RFC 0002 §4.2、§4.4、§4.6、§11.2、§12.5、§15、附录 B.2。
//
// status.hostID 与 status.hostName 一经写入不能改也不能删，只出现在 Host 主体的请求上。provider 读
// Issued 的主机 Enrollment，把一次写入的 spec.hostID 与 spec.identity 给 status.hostName 所指的 Host
// （生命周期规格 §8.4.5）；签发之后改写其中任一个，一台机器已签出的身份就落到另一台还没入网的 Host
// 上，无法撤回。规则写在根上而不在 EnrollmentStatus 上：经状态子资源去掉整段 status 时，类型上的
// 转换规则不求值，根上的照样求值（状态子资源的更新也要过根上的规则）。谁能写这两个字段归准入策略。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=enr
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".spec.type"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Decision",type="string",JSONPath=".spec.decision"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.status) || !has(oldSelf.status.hostID) || (has(self.status) && has(self.status.hostID) && self.status.hostID == oldSelf.status.hostID)",message="status.hostID is written once"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.status) || !has(oldSelf.status.hostName) || (has(self.status) && has(self.status.hostName) && self.status.hostName == oldSelf.status.hostName)",message="status.hostName is written once"
// +kubebuilder:validation:XValidation:rule="!has(self.status) || (!has(self.status.hostID) && !has(self.status.hostName)) || self.spec.subject.kind == 'Host'",message="only Host requests carry status.hostID and status.hostName"
type Enrollment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是请求本身。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec EnrollmentSpec `json:"spec"`

	// Status 是处理结果。
	// +optional
	Status EnrollmentStatus `json:"status,omitempty"`
}

// EnrollmentList 是 Enrollment 的列表。
//
// +kubebuilder:object:root=true
type EnrollmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Enrollment `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Enrollment{}, &EnrollmentList{}))
}

// 主机的 Enrollment 名字（生命周期规格 §6.7）。名字由请求的身份推出，同一请求的重试落到同一个对象上：
// 网关按名字 get，已存在就核对请求 ID 与公钥后返回它，不再新建（RFC 0002 §4.2 的幂等）。
const (
	// HostInitialEnrollmentPrefix 是首次入网请求名字的前缀。
	HostInitialEnrollmentPrefix = "host-initial-"
	// HostRenewalEnrollmentPrefix 是续期请求名字的前缀。
	HostRenewalEnrollmentPrefix = "host-renewal-"
)

// HostInitialEnrollmentName 返回主机首次入网请求的名字：host-initial- 加 sha256(令牌 ID + "/" + 请求 ID)
// 的前 10 位十六进制。
func HostInitialEnrollmentName(tokenID, requestID string) string {
	return HostInitialEnrollmentPrefix + hex10(tokenID+"/"+requestID)
}

// HostRenewalEnrollmentName 返回主机续期请求的名字：host-renewal- 加 sha256(主机 ID + "/" + 请求 ID)
// 的前 10 位十六进制。
func HostRenewalEnrollmentName(hostID, requestID string) string {
	return HostRenewalEnrollmentPrefix + hex10(hostID+"/"+requestID)
}

// hex10 返回 sha256(s) 的前 10 位十六进制。
func hex10(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:5])
}
