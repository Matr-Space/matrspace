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
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

// BundleClass 是 BundleDeployment 的类别，决定由谁创建、内容从哪里来、在成员集群由哪个身份应用
// （RFC 0002 §6.3 的四类表）。创建后不可变。
//
// +kubebuilder:validation:Enum=System;Tenant;Component;Extension
type BundleClass string

const (
	// BundleClassSystem 是系统类：集群控制器与 RBAC 编译控制器生成，名字 system.<用途>，
	// 在成员集群由 matr-applier-system 应用。
	BundleClassSystem BundleClass = "System"
	// BundleClassTenant 是租户类：租户内容，名字 tenant.roles、tenant.cluster、tenant.ws.<企业空间>.<桶号>，
	// 在成员集群由 matr-applier-tenant 应用（RFC 0002 §6.5）。
	BundleClassTenant BundleClass = "Tenant"
	// BundleClassComponent 是组件类：按 Bundle 生成，内容是 OCI 制品。v0.3.0 的 agent 不支持，报 Unsupported。
	BundleClassComponent BundleClass = "Component"
	// BundleClassExtension 是扩展类：按 Installation 生成的 Bundle。v0.3.0 的 agent 不支持，报 Unsupported。
	BundleClassExtension BundleClass = "Extension"
)

// 系统类与租户类 BundleDeployment 的名字（RFC 0002 §6.3）。名字的前缀必须是类别的小写加点，
// 由 CRD 校验。
const (
	// SystemRegistration 不含对象，只带终结器；删除它就是注销指令（RFC 0002 §8.3）。
	SystemRegistration = "system.registration"
	// SystemImpersonation 是两个共用 impersonator 的规则与组清单分片（RFC 0001 §9.2、§10.3）。
	SystemImpersonation = "system.impersonation"
	// SystemAdmin 是超出租户上限的平台级与集群级角色及其绑定，只对完整档下发。
	SystemAdmin = "system.admin"
	// SystemGuards 是成员集群侧的护栏，只对完整档下发（计划 K27）。
	SystemGuards = "system.guards"
	// SystemAbout 是 About API 的 CRD。
	SystemAbout = "system.about"
	// TenantRoles 是成员集群上的租户角色。
	TenantRoles = "tenant.roles"
	// TenantCluster 是集群级的租户绑定。
	TenantCluster = "tenant.cluster"
	// TenantWorkspacePrefix 是企业空间分片的名字前缀：tenant.ws.<企业空间名>.<桶号>。
	TenantWorkspacePrefix = "tenant.ws."
)

// TenantWorkspaceName 返回企业空间 ws 的第 bucket 个分片的名字 tenant.ws.<ws>.<bucket>
// （v0.3.0 只用桶 0）。名字里用企业空间名；成员集群上的归属标签值用企业空间的 UID（RFC 0002 附录 B.4）。
func TenantWorkspaceName(ws string, bucket int) string {
	return TenantWorkspacePrefix + ws + "." + strconv.Itoa(bucket)
}

const (
	// AgentCleanupFinalizer 由控制器在创建时加上，只有 agent 在按删除策略清理完成后移除（RFC 0002 §6.3、§6.9）。
	AgentCleanupFinalizer = "delivery.matrspace.com/agent-cleanup"
	// LabelOwner 标记成员集群上由某个 BundleDeployment 应用的对象，值是来源（system.<用途>、tenant.roles、
	// tenant.cluster、tenant.ws.<企业空间 UID>）。
	LabelOwner = "delivery.matrspace.com/owner"
	// LabelBundleDeployment 标记 hub 上承载生成内容的 ConfigMap，值是所属 BundleDeployment 的名字。
	LabelBundleDeployment = "delivery.matrspace.com/bundledeployment"
	// ContentKey 是生成内容的 ConfigMap 里唯一的 binaryData 键。
	ContentKey = "content.json.gz"
	// ContentConfigMapPrefix 是生成内容的 ConfigMap 名字前缀：bdc-<该片摘要的前 20 位十六进制>。
	ContentConfigMapPrefix = "bdc-"
	// MaxGeneratedParts 是单个 BundleDeployment 的生成内容至多分几片（RFC 0002 §6.4）。
	MaxGeneratedParts = 5
	// MaxPartBytes 是每片压缩后的字节数上限：900 KiB，ConfigMap 的上限是 1 MiB（RFC 0002 §6.4）。
	MaxPartBytes = 900 * 1024
)

// ContentEncoding 是生成内容的编码。
//
// +kubebuilder:validation:Enum="gzip+json"
type ContentEncoding string

// EncodingGzipJSON 是生成内容唯一的编码：规范化的对象数组序列化成 JSON 后 gzip 压缩。
const EncodingGzipJSON ContentEncoding = "gzip+json"

// GeneratedPart 是生成内容的一片：存在集群命名空间里的一个不可变 ConfigMap。
//
// +kubebuilder:validation:XValidation:rule="self.configMapName == 'bdc-' + self.digest.substring(7, 27)",message="configMapName must be bdc- followed by the first 20 hex digits of the part digest"
type GeneratedPart struct {
	// ConfigMapName 是承载这一片的 ConfigMap：bdc-<该片摘要的前 20 位十六进制>。名字取每片自己的摘要，
	// 内容只变了一片时其余片可以复用（RFC 0002 §6.4）。
	// +kubebuilder:validation:Pattern=`^bdc-[0-9a-f]{20}$`
	ConfigMapName string `json:"configMapName"`

	// Digest 是这一片未压缩字节的 SHA-256：sha256:<64 位十六进制>。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	Digest string `json:"digest"`

	// Size 是这一片压缩后的字节数，即 ConfigMap 里 content.json.gz 的长度；agent 取回后先核对它。
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=921600
	Size int64 `json:"size"`
}

// GeneratedSource 是 hub 生成的内容（系统类与租户类）：对象数组按规范化排序与键排序序列化，
// 分片存进不可变 ConfigMap。agent 取回各片、解压、拼接，核对每片与整体的摘要后才应用（RFC 0002 §6.4）。
type GeneratedSource struct {
	// Digest 是整体未压缩的规范化内容的 SHA-256：sha256:<64 位十六进制>。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	Digest string `json:"digest"`

	// Encoding 固定为 gzip+json。
	Encoding ContentEncoding `json:"encoding"`

	// Parts 是各片，按顺序拼接。
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=5
	// +listType=atomic
	Parts []GeneratedPart `json:"parts"`
}

// BundleSource 是内容的来源。v0.3.0 只有 generated（系统类与租户类）；OCI 制品（组件类与扩展类）在 v0.6 加。
//
// +kubebuilder:validation:MinProperties=1
type BundleSource struct {
	// Generated 是 hub 生成的内容。
	// +optional
	Generated *GeneratedSource `json:"generated,omitempty"`
}

// Compatibility 是应用这份内容的前提（RFC 0002 §6.1、§6.2）。
type Compatibility struct {
	// AgentContract 是应用这份内容所需的最低 agent 契约版本；agent 低于它时不应用，在状态里报告。
	// +kubebuilder:validation:Minimum=1
	// +optional
	AgentContract int32 `json:"agentContract,omitempty"`
}

// BundleDeploymentSpec 是 BundleDeployment 的期望状态。
//
// v0.3.0 只有系统类与租户类用到的字段（RFC 0002 §6.3 的子集）：bundleRef、source.oci、helm、
// secretRefs[]、ownerRef、adopts、applyOptions、dependsOn[]、install 随组件类与扩展类在 v0.6 加。
// 系统类与租户类的应用选项是固定值（RFC 0002 §6.3 的固定应用选项表），不写在对象上。
//
// +kubebuilder:validation:XValidation:rule="(self.class != 'System' && self.class != 'Tenant') || has(self.source.generated)",message="System and Tenant bundle deployments carry generated content"
type BundleDeploymentSpec struct {
	// Class 是类别，创建后不可变。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="class is immutable"
	Class BundleClass `json:"class"`

	// Epoch 是控制器写入时的 hub 纪元（取自 HubEpoch/current）。agent 只在纪元相同时比较代数
	// （RFC 0002 §6.9、§12.1）。
	Epoch opsv1alpha1.EpochRef `json:"epoch"`

	// Source 是内容的来源。
	Source BundleSource `json:"source"`

	// Priority 决定同一集群内的应用顺序，大的先应用；系统类总在租户类之前（RFC 0002 §6.8）。
	// +optional
	Priority int32 `json:"priority,omitempty"`

	// Compatibility 是应用这份内容的前提。
	// +optional
	Compatibility *Compatibility `json:"compatibility,omitempty"`
}

// BundleDeploymentPhase 是 agent 上报的阶段，只供展示；判断以条件为准。
//
// +kubebuilder:validation:Enum=Pending;Applying;Applied;Failed;Held;Deleting
type BundleDeploymentPhase string

const (
	BundleDeploymentPending  BundleDeploymentPhase = "Pending"
	BundleDeploymentApplying BundleDeploymentPhase = "Applying"
	BundleDeploymentApplied  BundleDeploymentPhase = "Applied"
	BundleDeploymentFailed   BundleDeploymentPhase = "Failed"
	BundleDeploymentHeld     BundleDeploymentPhase = "Held"
	BundleDeploymentDeleting BundleDeploymentPhase = "Deleting"
)

// BundleDeployment 条件的类型（RFC 0002 §6.3；Verified、Adopted、OutsideUpgradeWindow 随扩展类在 v0.6 加）。
const (
	// ConditionApplied 表示当前内容已应用。
	ConditionApplied = "Applied"
	// ConditionReady 表示已应用且对象都就绪（系统类与租户类以 apply 成功为准）。
	ConditionReady = "Ready"
	// ConditionHeld 表示 agent 暂停了这份内容：纪元变化、代数倒退或兼容性不满足（RFC 0002 §6.9）。
	ConditionHeld = "Held"
	// ConditionConflict 表示 server-side apply 报出了跨分片或跨企业空间的冲突（RFC 0002 §6.5）。
	ConditionConflict = "Conflict"
	// ConditionDrifted 表示成员集群上的对象偏离了已应用的内容。
	ConditionDrifted = "Drifted"
)

// ApplySummary 是应用结果的计数。
type ApplySummary struct {
	// Objects 是内容里的对象数。
	Objects int32 `json:"objects"`
	// Ready 是已就绪的对象数。
	Ready int32 `json:"ready"`
	// Failed 是失败的对象数。
	Failed int32 `json:"failed"`
}

// ApplyFailure 是一个失败的对象。逐对象的清单不进 hub，留在成员集群的本地清单里（RFC 0002 §6.8）。
type ApplyFailure struct {
	// Object 标识失败的对象，形如 <组>/<种类> <命名空间>/<名字>。
	// +kubebuilder:validation:MaxLength=512
	Object string `json:"object"`
	// Message 是失败原因。
	// +kubebuilder:validation:MaxLength=512
	Message string `json:"message"`
}

// NamespaceProgress 是租户分片里命名空间删除的进度（RFC 0002 §6.5）。
type NamespaceProgress struct {
	// Deleting 是正在删除的命名空间。
	// +kubebuilder:validation:MaxItems=200
	// +kubebuilder:validation:items:MaxLength=63
	// +listType=atomic
	// +optional
	Deleting []string `json:"deleting,omitempty"`
	// Deleted 是已删除完成的命名空间。
	// +kubebuilder:validation:MaxItems=200
	// +kubebuilder:validation:items:MaxLength=63
	// +listType=atomic
	// +optional
	Deleted []string `json:"deleted,omitempty"`
}

// BundleDeploymentStatus 是 BundleDeployment 的观测状态，由 agent 写。总大小不超过 16 KiB
// （RFC 0002 §6.3）。
type BundleDeploymentStatus struct {
	// ObservedGeneration 是 agent 最近一次看到的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// AppliedGeneration 是已应用的 metadata.generation。
	// +optional
	AppliedGeneration int64 `json:"appliedGeneration,omitempty"`

	// AppliedEpoch 是已应用那一版的 hub 纪元。
	// +optional
	AppliedEpoch *opsv1alpha1.EpochRef `json:"appliedEpoch,omitempty"`

	// AppliedDigest 是已应用内容的整体摘要。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	// +optional
	AppliedDigest string `json:"appliedDigest,omitempty"`

	// Phase 是阶段，只供展示。
	// +optional
	Phase BundleDeploymentPhase `json:"phase,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Summary 是应用结果的计数。
	// +optional
	Summary *ApplySummary `json:"summary,omitempty"`

	// Failures 是失败的对象，至多 10 条。
	// +kubebuilder:validation:MaxItems=10
	// +listType=atomic
	// +optional
	Failures []ApplyFailure `json:"failures,omitempty"`

	// Namespaces 是命名空间删除的进度，只对租户分片。
	// +optional
	Namespaces *NamespaceProgress `json:"namespaces,omitempty"`

	// LastAppliedTime 是最近一次应用完成的时间。
	// +optional
	LastAppliedTime *metav1.Time `json:"lastAppliedTime,omitempty"`
}

// BundleDeployment 是 agent 唯一要读的期望状态：每个（来源, 集群）一个，分 System、
// Tenant、Component、Extension 四类。创建时带终结器，只有 agent 在清理完成后移除。
//
// 范围：带命名空间，放在 matr-cluster-<名>（RFC 0002 §6.3、§15）。
//
// 依据：总体设计 4.4；RFC 0002 §6.3、§6.4、§6.5、§6.8、§6.9、§15、附录 B.4。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=bdld
// +kubebuilder:validation:XValidation:rule="self.metadata.name.startsWith(self.spec.class.lowerAscii() + '.')",message="the name must start with the lower-case class and a dot, e.g. system.admin or tenant.roles"
// +kubebuilder:printcolumn:name="Class",type="string",JSONPath=".spec.class"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type BundleDeployment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：类别不可变的转换规则只在新旧两边都有 spec 时求值。
	Spec BundleDeploymentSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status BundleDeploymentStatus `json:"status,omitempty"`
}

// BundleDeploymentList 是 BundleDeployment 的列表。
//
// +kubebuilder:object:root=true
type BundleDeploymentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []BundleDeployment `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&BundleDeployment{}, &BundleDeploymentList{}))
}
