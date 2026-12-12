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
	// BundleClassComponent 是组件类：内容控制器按 Bundle 生成，名字 component.<Bundle 名>，内容是 OCI 里
	// 按摘要指定的 Helm chart，在成员集群由 matr-installer 以 Helm 4 SDK 应用（RFC 0002 §6.3、§7.1；
	// 组件包规格 §7）。不支持它的 agent 报 Held/Unsupported（决定 X3-D9）。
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
	// tenant.cluster、tenant.ws.<企业空间 UID>、component.<Bundle 名>）。组件类只在 BundleDeployment
	// 驱动的应用里加；hub 的引导安装不加（计划 XK11）。
	LabelOwner = "delivery.matrspace.com/owner"
	// LabelBundleDeployment 标记属于某个 BundleDeployment 的对象，值是它的名字：hub 上承载生成内容的
	// ConfigMap 与组件类的 values Secret；成员集群上组件类的 Helm release 记录（组件包规格 §6.5、§7.4）。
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

// BundleSource 是内容的来源，二者取一：generated（系统类与租户类）或 oci（组件类；扩展类在 v0.6 加）。
// Bundle 与 BundleDeployment 共用。RFC 0002 §6.2 的 source.inline 推迟到 v0.6（决定 X3-D3）。
//
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="!(has(self.generated) && has(self.oci))",message="source carries exactly one of generated and oci"
type BundleSource struct {
	// Generated 是 hub 生成的内容。
	// +optional
	Generated *GeneratedSource `json:"generated,omitempty"`

	// OCI 是 OCI 仓库里的制品。
	// +optional
	OCI *OCISource `json:"oci,omitempty"`
}

// Compatibility 是应用这份内容的前提（RFC 0002 §6.1、§6.2）。Bundle 与 BundleDeployment 共用。
type Compatibility struct {
	// AgentContract 是应用这份内容所需的最低 agent 契约版本；agent 低于它时不应用，在状态里报告。
	// +kubebuilder:validation:Minimum=1
	// +optional
	AgentContract int32 `json:"agentContract,omitempty"`

	// KubernetesVersions 是成员集群 Kubernetes 版本的范围，写成 Masterminds semver 的约束，如
	// ">=1.36.0-0 <1.38.0-0"。不满足的集群由 hub 跳过（组件包规格 §6.4）；能否解析由写入方核对
	// （版本清单的校验），CRD 只限字符集与长度。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:Pattern=`^[0-9A-Za-z.<>=!~^*+,| -]+$`
	// +optional
	KubernetesVersions string `json:"kubernetesVersions,omitempty"`
}

// BundleRef 指向组件类与扩展类 BundleDeployment 的来源 Bundle（RFC 0002 §6.3 spec.bundleRef）。
type BundleRef struct {
	// Name 是 Bundle 的名字；BundleDeployment 的名字是 <类别小写>.<Name>。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=50
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`

	// UID 是 Bundle 的 metadata.uid：同名的 Bundle 删了重建时，旧的 BundleDeployment 与它对不上。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`

	// Revision 是这份内容对应的 Bundle 修订：解析后的输入的哈希的前 10 位十六进制（RFC 0002 §6.2）。
	// agent 应用完成后写进 status.appliedRevision。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{10}$`
	Revision string `json:"revision"`
}

// BundleDeploymentHelm 是一个集群上的 Helm release 与它的 values（RFC 0002 §6.3 spec.helm）。
//
// release 名与命名空间是内容控制器为这个集群算出的值（hub 这个集群上成员集群侧的命名空间带 -cluster
// 后缀，组件包规格 §6.5）。CRD 只核对格式：agent 按阶段一的约定自己核对它们与 Bundle 名、本集群类型的
// 关系，不符即不应用（决定 X3-D5，Verified=False/ReleaseIdentityMismatch）。核对放在 agent 一侧，是因为
// hub 失守时 CRD 本身也可能被改。
type BundleDeploymentHelm struct {
	// ReleaseName 是 release 名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=53
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ReleaseName string `json:"releaseName"`

	// Namespace 是 release 所在的命名空间。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Namespace string `json:"namespace"`

	// ValuesDigest 是该集群覆盖之后的 values（规范化 JSON）的 SHA-256：sha256:<64 位十六进制>。
	// agent 取回 values Secret 后先核对它。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	ValuesDigest string `json:"valuesDigest"`

	// ValuesSecretRef 是同命名空间里存放这份 values 的不可变 Secret：bdv-<Bundle 名>-<valuesDigest 的前
	// 12 位十六进制>（RFC 0002 §6.4；对象一层的规则核对它与名字、摘要的关系）。
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^bdv-[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ValuesSecretRef string `json:"valuesSecretRef"`
}

// BundleDeploymentSpec 是 BundleDeployment 的期望状态。
//
// v0.3.0 的字段是 RFC 0002 §6.3 的子集：系统类与租户类用 source.generated；组件类（X3）另用 bundleRef、
// source.oci、helm、applyOptions、dependsOn[]。secretRefs[]、ownerRef、adopts、install 随扩展类在 v0.6 加。
// 系统类与租户类的应用选项是固定值（RFC 0002 §6.3 的固定应用选项表），不写在对象上。
//
// +kubebuilder:validation:XValidation:rule="(self.class != 'System' && self.class != 'Tenant') || has(self.source.generated)",message="System and Tenant bundle deployments carry generated content"
// +kubebuilder:validation:XValidation:rule="!has(self.source.generated) || self.class == 'System' || self.class == 'Tenant'",message="only System and Tenant bundle deployments carry generated content"
// +kubebuilder:validation:XValidation:rule="self.class != 'Component' || (has(self.source.oci) && has(self.helm) && has(self.bundleRef))",message="Component bundle deployments carry source.oci, helm and bundleRef"
// +kubebuilder:validation:XValidation:rule="!has(self.source.oci) || self.class == 'Component' || self.class == 'Extension'",message="only Component and Extension bundle deployments carry source.oci"
// +kubebuilder:validation:XValidation:rule="self.class == 'Component' || self.class == 'Extension' || (!has(self.helm) && !has(self.bundleRef) && !has(self.applyOptions) && !has(self.dependsOn))",message="helm, bundleRef, applyOptions and dependsOn are for Component and Extension bundle deployments; System and Tenant use the fixed options of RFC 0002 §6.3"
type BundleDeploymentSpec struct {
	// Class 是类别，创建后不可变。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="class is immutable"
	Class BundleClass `json:"class"`

	// Epoch 是控制器写入时的 hub 纪元（取自 HubEpoch/current）。agent 只在纪元相同时比较代数
	// （RFC 0002 §6.9、§12.1）。
	Epoch opsv1alpha1.EpochRef `json:"epoch"`

	// BundleRef 是来源 Bundle 与修订，只对组件类与扩展类。
	// +optional
	BundleRef *BundleRef `json:"bundleRef,omitempty"`

	// Source 是内容的来源。
	Source BundleSource `json:"source"`

	// Helm 是这个集群上的 release 与 values，只对组件类与扩展类。
	// +optional
	Helm *BundleDeploymentHelm `json:"helm,omitempty"`

	// ApplyOptions 是应用选项，从 Bundle 复制，只对组件类与扩展类。
	// +optional
	ApplyOptions *ApplyOptions `json:"applyOptions,omitempty"`

	// DependsOn 是同一命名空间里须先应用并就绪的 BundleDeployment 的名字，从 Bundle 的 dependsOn
	// 换算而来（component.<依赖的 Bundle 名>），只对组件类与扩展类。
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=60
	// +kubebuilder:validation:items:Pattern=`^(component|extension)\.[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +listType=set
	// +optional
	DependsOn []string `json:"dependsOn,omitempty"`

	// Priority 决定同一集群内的应用顺序，大的先应用；系统类总在租户类之前，组件类在二者之后（RFC 0002 §6.8）。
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

// BundleDeployment 条件的类型（RFC 0002 §6.3；Adopted、OutsideUpgradeWindow 随扩展类在 v0.6 加）。组件类
// 的原因见 component_types.go。
const (
	// ConditionVerified 表示内容的来源核对过：组件类是 chart 的签名与 release 的身份（RFC 0002 §7.3；
	// 决定 X3-D4、X3-D5）。hub 这个集群不验签，置 Unknown（RFC 0003 §5.12 第 5 条）。
	ConditionVerified = "Verified"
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

	// AppliedRevision 是已应用的 Bundle 修订（等于当时的 spec.bundleRef.revision），只对组件类与扩展类。
	// hub 的状态循环用它判断该集群是否已更新到目标修订。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{10}$`
	// +optional
	AppliedRevision string `json:"appliedRevision,omitempty"`

	// AppliedDigest 是已应用内容的摘要：生成的内容是整体摘要，组件类是 chart 制品的摘要。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	// +optional
	AppliedDigest string `json:"appliedDigest,omitempty"`

	// HelmRevision 是 release 当前的 Helm 修订号，只对组件类与扩展类。升级失败并回滚后是回滚到的修订
	// （RFC 0002 §6.7）。
	// +kubebuilder:validation:Minimum=0
	// +optional
	HelmRevision int32 `json:"helmRevision,omitempty"`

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
// +kubebuilder:validation:XValidation:rule="!has(self.spec.bundleRef) || self.metadata.name == self.spec.class.lowerAscii() + '.' + self.spec.bundleRef.name",message="the name must be the lower-case class, a dot and spec.bundleRef.name, e.g. component.observability"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.helm) || !has(self.spec.bundleRef) || self.spec.helm.valuesSecretRef == 'bdv-' + self.spec.bundleRef.name + '-' + self.spec.helm.valuesDigest.substring(7, 19)",message="spec.helm.valuesSecretRef must be bdv-<bundle name>-<first 12 hex digits of valuesDigest>"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.dependsOn) || !(self.metadata.name in self.spec.dependsOn)",message="a bundle deployment cannot depend on itself"
// +kubebuilder:printcolumn:name="Class",type="string",JSONPath=".spec.class"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Revision",type="string",JSONPath=".status.appliedRevision",priority=1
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
