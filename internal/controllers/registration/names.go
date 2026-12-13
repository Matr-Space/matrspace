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
)

// 注册控制器写的对象与读的对象上的名字（多集群规格 MC-05）。API 包、internal/pki 与 internal/registration/token
// 里已有的名字不在这里重复。
const (
	// FieldManager 是注册控制器写对象时的字段管理者，也是它写的事件的 reportingController。
	FieldManager = "matr-registration-controller"

	// 身份 Secret 的类型与键在 API 包里（clusterv1alpha1.AgentIdentitySecretType、AgentIdentityRecordsKey、
	// AgentIdentityKubeSystemUIDKey），与集群控制器、网关共用一份。

	// MaxIdentityRecords 是身份 Secret 保留的签发记录数：当前证书与上一张。续期证明在最后一张从未被网关见到时
	// 也接受上一张的公钥（RFC 0002 §4.4 第 6 步）。
	MaxIdentityRecords = 2

	// EnrollmentRetention 是 Issued 或 Denied 的 Enrollment 在 completionTime 之后保留的时长；集群命名空间对
	// Enrollment 有 10 个的配额（多集群规格 MC-05 第 9 步）。没通过凭据核对就被拒的例外，见
	// UnauthenticatedDenialRetention。
	EnrollmentRetention = time.Hour
	// UnauthenticatedDenialRetention 是没通过凭据核对就被拒（见 shortLived）的 Enrollment 的保留时长：两个长轮询
	// 周期（网关的 GET /agent/v1/enroll 每次至多等 30 秒，多集群规格 MC-06）。这类拒绝发生在网关建出 Enrollment
	// 之后的第一次处理，agent 此时正在轮询，状态一变轮询就返回；留 1 小时的话，不知道令牌的人能用它们一直占满
	// 配额、挡住续期（检查点 1 的复核 S4/S7）。集群命名空间拥挤时连这一分钟也不留，见 keepFor。
	UnauthenticatedDenialRetention = time.Minute
)

// Enrollment 的条件。
const (
	// ConditionCredentialVerified 随 Denied 一起写：请求在被拒绝之前证明过自己持有这个集群的凭据，reason 是下面
	// Credential* 之一。有它的拒绝不论原因都保留 EnrollmentRetention（见 retention）：例如消费了令牌、在等批准时
	// Cluster 改成了受限档的请求，原因 RestrictedProfileNotAvailable 本身也可能出自不认识的请求，单看原因会被当成
	// 没通过核对，一分钟后回收，断网一会儿的 agent 回来重建同一请求时只看到 TokenAlreadyUsed，看不到真正的原因。
	//
	// 它只决定保留多久，不是任何“签不签”的依据：网关能写 Enrollment 的 status，伪造它至多让一个对象多占一会儿
	// 配额，而失守的网关本来就能不转交续期。
	ConditionCredentialVerified = "CredentialVerified"
	// CredentialTokenConsumed：这个对象消费了令牌（令牌的消费记录里是它的 UID）。
	CredentialTokenConsumed = "TokenConsumed"
	// CredentialConsumedKeyProven：回收之后按同一个名字重建的同一请求，CSR 验得过消费记录里的那把钥匙。
	CredentialConsumedKeyProven = "ConsumedKeyProven"
	// CredentialRenewalProof：续期的持有证明验得过身份记录里的公钥。
	CredentialRenewalProof = "RenewalProofVerified"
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
	// ReasonHubCluster：请求落在 Hub 类型 Cluster 的命名空间里；hub 没有远程 agent，它的 agent 在网关进程里
	// （RFC 0002 §13.3）。此前用的是 Rejected，与平台管理员的拒绝分不开，保留时长也就分不开（见 retention）。
	ReasonHubCluster = "HubCluster"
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
	// ReasonRecreatedRequest：Automatic，但这是回收之后按同一个名字重建的请求，原请求签出过证书，这次上报的事实
	// （spec.reported）与当初不同（检查点 1 的复核 S2）。
	ReasonRecreatedRequest = "RecreatedRequest"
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
	// EventTokenReplayed：已被消费的令牌又被拿来入网，而且不是 agent 的重试：同一个请求 ID 带着另一把钥匙；重建的
	// 同一请求证明不了消费记录里的钥匙（CSR 不是那把私钥签的）；或者同一请求在被拒绝、未完结就被删除、或签出的
	// 证书已经用上之后又被重建（令牌明文与私钥泄漏，或网关失守）。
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
