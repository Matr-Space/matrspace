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
// SourceAddress 由网关取连接对端，不是自报。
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
}

// EnrollmentSpec 是请求本身，由网关创建（RecoveryWindow 由平台管理员创建）。除 decision 外创建后都
// 不可变；规则放在 spec 这一层，不放在各字段上：可选字段上的转换规则不作用于设置或删除这个字段的更新
// （RFC 0002 附录 A 第 19 条）。decision 一旦离开 Pending 就不再改。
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
	// 创建或更新主机对象（RFC 0002 §11.2 第 6 步）。Agent 主体不用。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	HostID string `json:"hostID,omitempty"`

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
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=enr
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".spec.type"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Decision",type="string",JSONPath=".spec.decision"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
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
