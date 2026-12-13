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

package registration

import (
	"time"

	corev1 "k8s.io/api/core/v1"
)

// 注册控制器写的对象与读的对象上的名字（多集群规格 MC-05）。API 包、internal/pki 与 internal/registration/token
// 里已有的名字不在这里重复。
const (
	// FieldManager 是注册控制器写对象时的字段管理者，也是它写的事件的 reportingController。
	FieldManager = "matr-registration-controller"

	// IdentitySecretType 是集群命名空间里身份 Secret（clusterv1alpha1.AgentIdentitySecret）的类型。Secret 由集群
	// 控制器建（脚手架），内容只由注册控制器写（RFC 0002 §4.2 第 9 步；多集群规格 C11）。
	IdentitySecretType corev1.SecretType = "matrspace.com/agent-identity"
	// IdentityRecordsKey 是签发记录：JSON 数组，按签发时刻升序，至多 MaxIdentityRecords 条（identityRecord）。
	// 集群控制器读它判断 Registered 与证书到期，网关按它为 M1 令牌绑定对象。
	IdentityRecordsKey = "records.json"
	// IdentityKubeSystemUIDKey 是首次入网时上报的成员集群 kube-system 命名空间 UID。签发记录只留最近两条，
	// 首次入网的事实因此单独存放，恢复时拿它核对（多集群规格 MC-05 第 8 步）。
	IdentityKubeSystemUIDKey = "kubeSystemUID"
	// MaxIdentityRecords 是身份 Secret 保留的签发记录数：当前证书与上一张。续期证明在最后一张从未被网关见到时
	// 也接受上一张的公钥（RFC 0002 §4.4 第 6 步）。
	MaxIdentityRecords = 2

	// EnrollmentRetention 是 Issued 或 Denied 的 Enrollment 在 completionTime 之后保留的时长；集群命名空间对
	// Enrollment 有 10 个的配额（多集群规格 MC-05 第 9 步）。
	EnrollmentRetention = time.Hour
)

// Enrollment 的 status.reason 里 API 包没有列出的取值。
//
// Denied 的原因：
const (
	// ReasonClusterRemoved：Enrollment 所在命名空间的 Cluster 不存在或正在删除。
	ReasonClusterRemoved = "ClusterRemoved"
	// ReasonClusterIDMismatch：spec.subject.clusterID 与 Cluster 的 spec.clusterID 不同。
	ReasonClusterIDMismatch = "ClusterIDMismatch"
	// ReasonCertificateExpired：续期证明对上的证书已过期；过期后的恢复走恢复令牌（RFC 0002 §4.6 路径二），
	// 凭过期证书的受限续期（路径一）随 v0.6。
	ReasonCertificateExpired = "CertificateExpired"
	// ReasonUnsupported：v0.3.0 不处理的请求：RecoveryWindow、Adoption 与凭持有证明的 Recovery（RFC 0002 §4.6
	// 路径一、§12.5，v0.6）。
	ReasonUnsupported = "Unsupported"
)

// AwaitingApproval 的原因（等平台管理员在 spec.decision 上批准）：
const (
	// ReasonManualApproval：Cluster 的 spec.registration.approval 是 Manual（纳管集群的默认，决定 H-2）。
	ReasonManualApproval = "ManualApproval"
	// ReasonPrivilegeProfileMismatch：Automatic，但上报的档位与 spec.agent.privilegeProfile 不同（RFC 0002 §4.2
	// 第 8 步）。
	ReasonPrivilegeProfileMismatch = "PrivilegeProfileMismatch"
	// ReasonClusterRevoked：集群的证书已被吊销（spec.agent.certificatesNotBefore 晚于最后一张证书的生效时间），
	// 吊销之后的第一次重新入网（Initial 或 Recovery）一律人工批准（RFC 0002 §4.5、§4.6 路径二第 3 步）。
	ReasonClusterRevoked = "ClusterRevoked"
	// ReasonKubeSystemUIDChanged：上报的 kube-system UID 与首次入网时记下的不同。
	ReasonKubeSystemUIDChanged = "KubeSystemUIDChanged"
	// ReasonKubeSystemUIDUnreported：请求没有上报 kube-system UID（CRD 里是可选字段，RFC 0002 §4.2 第 5 步 ④
	// 要求 agent 上报）。不报就既比不了、首次入网时也记不下，不自动批准。
	ReasonKubeSystemUIDUnreported = "KubeSystemUIDUnreported"
	// ReasonKubeSystemUIDUnverified：自建集群，但注册控制器还读不到新集群的 kube-system UID（连接 (1) 的读取由
	// 计划 P3.3 接上），不自动批准。
	ReasonKubeSystemUIDUnverified = "KubeSystemUIDUnverified"
)

// 停在 Pending、稍后重试的原因：
const (
	// ReasonWaitingForClusterID：集群控制器还没有写 spec.clusterID。
	ReasonWaitingForClusterID = "WaitingForClusterID"
	// ReasonClusterIDConflict：另有 Cluster 声明同一集群 ID；冲突期间这个 ID 一律不签发（RFC 0002 §4.1）。
	ReasonClusterIDConflict = "ClusterIDConflict"
	// ReasonWaitingForIdentitySecret：集群命名空间里还没有身份 Secret（集群控制器的脚手架未完成）。
	ReasonWaitingForIdentitySecret = "WaitingForIdentitySecret"
	// ReasonInvalidIdentityRecords：身份 Secret 里的签发记录解析不了；不覆盖它，等人处理。
	ReasonInvalidIdentityRecords = "InvalidIdentityRecords"
	// ReasonAgentCAUnavailable：matr-pki/matr-ca-agent 不存在或读不出（matrctl pki publish 还没跑）。
	ReasonAgentCAUnavailable = "AgentCAUnavailable"
)

// 事件的原因。
const (
	EventReenrolled            = "ConnectedClusterReenrolled"
	EventKubeSystemUIDMismatch = "KubeSystemUIDMismatch"
	EventKubeSystemUIDChanged  = "KubeSystemUIDChanged"
	EventTunnelCertNotRenewed  = "GatewayTunnelCertificateNotRenewed"
	// EventUntrustedCertificate：Issued 的 Enrollment 的 status 里有一张不是注册控制器为这条记录签的证书（status
	// 被网关或别人改过）；身份记录不照它改。
	EventUntrustedCertificate = "UntrustedEnrollmentCertificate"
	// EventTokenReplayed：已被消费的令牌又被同一个请求 ID 带着另一把钥匙拿来入网（令牌明文泄漏，或网关失守）。
	EventTokenReplayed = "EnrollmentTokenReplayed"
)

// 重排的间隔。
const (
	holdRetry       = 15 * time.Second
	conflictRetry   = 30 * time.Second
	caRetry         = time.Minute
	consumerRecheck = 10 * time.Minute
	// conflictBackoff 是写冲突后重排的基准间隔（加至多一倍的抖动）。
	conflictBackoff = 100 * time.Millisecond
)
