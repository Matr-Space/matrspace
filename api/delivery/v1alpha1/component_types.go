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
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// 组件类（Component）的名字、标签、注解与字段管理者（组件包规格 §4.4；计划 §12.2.3）。Bundle 与
// BundleDeployment 共用；成员集群上由 agent 的组件引擎打上，hub 上由 Bundle 物化器与内容控制器打上。
//
// extension.matrspace.com/* 三个键是阶段一对阶段二的接管契约（RFC 0003 §12.3 第 2、3 条）：阶段二的
// 扩展控制器靠它们认出阶段一装的 CRD 与对象，所以名字定下后不改。
const (
	// ComponentBDPrefix 是组件类 BundleDeployment 的名字前缀：component.<Bundle 名>（RFC 0002 §6.3）。
	ComponentBDPrefix = "component."
	// ValuesSecretPrefix 是存放某集群覆盖之后的 values 的不可变 Secret 的名字前缀：
	// bdv-<Bundle 名>-<valuesDigest 的前 12 位十六进制>，与 BundleDeployment 同在 matr-cluster-<名>（RFC 0002 §6.4）。
	ValuesSecretPrefix = "bdv-"
	// ValuesKey 是 values Secret 里唯一的键，内容是规范化的 JSON。
	ValuesKey = "values.json"
	// ExtensionNamespacePrefix 是组件 release 所在命名空间的前缀：matr-ext-<Bundle 名>；hub 这个集群上
	// 成员集群侧 release 的命名空间另加 -cluster 后缀（RFC 0003 §5.12、§12.3 第 1 条）。
	ExtensionNamespacePrefix = "matr-ext-"
	// ClusterReleaseSuffix 是成员集群侧 release 名的后缀：<Bundle 名>-cluster（RFC 0003 §12.3 第 1 条）。
	ClusterReleaseSuffix = "-cluster"

	// LabelBundle 标记属于某个 Bundle 的 BundleDeployment 与 values Secret，值是 Bundle 名。
	LabelBundle = "delivery.matrspace.com/bundle"
	// LabelBuiltin 标记由 Bundle 物化器按版本清单生成的内置 Bundle，值为 "true"。v0.3.0 只有内置 Bundle
	// （决定 X3-D2）；物化器只删除带这个标签的 Bundle。
	LabelBuiltin = "delivery.matrspace.com/builtin"
	// AnnotationBundleSide 记内置 Bundle 来自版本清单的哪一侧：cluster（成员集群侧 release）或 hub
	// （hub 侧 release）。spec 里没有“侧”，渲染每个集群的 release 名与命名空间时要用它（组件包规格 §6.5）。
	AnnotationBundleSide = "delivery.matrspace.com/side"
	// AnnotationPodSecurity 记 release 命名空间的 Pod 安全级别：restricted、baseline 或 privileged（决定 X3-D6）。
	AnnotationPodSecurity = "delivery.matrspace.com/pod-security"
	// AnnotationReleaseVersion 记内置 Bundle 来自哪个平台版本。
	AnnotationReleaseVersion = "delivery.matrspace.com/release-version"
	// AnnotationManifestDigest 记内置 Bundle 来自哪份已验签的版本清单（sha256:<64 位十六进制>）。
	AnnotationManifestDigest = "delivery.matrspace.com/manifest-digest"

	// LabelExtensionName 标记阶段一装的全部对象（命名空间、CRD、chart 渲染出的对象），值是 Bundle 名，
	// 也就是将来的扩展名（RFC 0003 §12.3 第 3 条）。
	LabelExtensionName = "extension.matrspace.com/name"
	// AnnotationInstallationUID 标记阶段一装的 CRD，值是 stage1:<Bundle 名>（RFC 0003 §12.3 第 2 条）。
	AnnotationInstallationUID = "extension.matrspace.com/installation-uid"
	// InstallationUIDStage1Prefix 是 AnnotationInstallationUID 取值的前缀。
	InstallationUIDStage1Prefix = "stage1:"
	// LabelExtensionState 标记卸载后保留下来的命名空间，值为 uninstalled（总体设计 4.7 第 1 条：卸载保留
	// 命名空间与 CRD）。
	LabelExtensionState = "extension.matrspace.com/state"
	// ExtensionStateUninstalled 是 LabelExtensionState 的取值。
	ExtensionStateUninstalled = "uninstalled"

	// RegistryPullSecretName 是每个组件命名空间里的拉取凭据 Secret，经平台取值 matrspace.imagePullSecrets
	// 交给 chart（计划 XK9）。
	RegistryPullSecretName = "matr-registry-pull"

	// FieldManagerHelm 是 Helm 以 server-side apply 写 chart 对象时的字段管理者，agent、hubagent 与 hub
	// 引导安装都用它（决定 X3-D7）。Helm 的默认值是二进制名，各进程不同，阶段二接管时对不上。
	FieldManagerHelm = "matr-helm"
	// FieldManagerExtension 是写组件 CRD、release 命名空间与拉取凭据时的字段管理者（RFC 0003 §12.3 第 2 条）。
	FieldManagerExtension = "matr-extension"
	// FieldManagerBuiltinBundles 是 Bundle 物化器写内置 Bundle 时的字段管理者。
	FieldManagerBuiltinBundles = "matr-builtin-bundles"
)

// 组件类应用选项的默认值与上限（RFC 0002 §6.2 applyOptions；组件包规格 §4.2）。上限由 CRD 规则核对。
const (
	// DefaultComponentTimeout 是 applyOptions.timeout 不写时的取值。
	DefaultComponentTimeout = 10 * time.Minute
	// MaxComponentTimeout 是 applyOptions.timeout 的上限：Helm 的等待占着组件的工作协程，
	// 过长的超时会把后面的组件拖住。
	MaxComponentTimeout = 30 * time.Minute
)

// PodSecurityLevel 是组件命名空间的 Pod 安全级别（AnnotationPodSecurity 的取值；决定 X3-D6），与
// Kubernetes Pod Security Admission 的级别一致。
type PodSecurityLevel string

const (
	PodSecurityRestricted PodSecurityLevel = "restricted"
	PodSecurityBaseline   PodSecurityLevel = "baseline"
	PodSecurityPrivileged PodSecurityLevel = "privileged"
)

// BundleSide 是内置 Bundle 来自版本清单的哪一侧（AnnotationBundleSide 的取值）。
type BundleSide string

const (
	// BundleSideCluster 是成员集群侧的 release：<名>-cluster，在 matr-ext-<名>（hub 这个集群上
	// 在 matr-ext-<名>-cluster）。
	BundleSideCluster BundleSide = "cluster"
	// BundleSideHub 是 hub 侧的 release：<名>，在 hub 的 matr-ext-<名>。
	BundleSideHub BundleSide = "hub"
)

// ArtifactType 是 OCI 制品的类别。RFC 0002 §6.2 还列了 manifests 与 extension，v0.3.0 只有 Helm chart
// （决定 X3-D3）。
//
// +kubebuilder:validation:Enum=helm-chart
type ArtifactType string

// ArtifactTypeHelmChart 是 Helm chart：OCI 里的 chart 制品（配置层 application/vnd.cncf.helm.config.v1+json）。
const ArtifactTypeHelmChart ArtifactType = "helm-chart"

// OCISource 是 OCI 仓库里的一个制品。仓库地址不写在这里：agent 按本集群的配置补上（RFC 0002 §6.3、
// §6.4；决定 X3-D10），同一份 Bundle 因此能投放到各用各的仓库的集群。
type OCISource struct {
	// Repository 是仓库内的路径，相对于本集群仓库端点（含前缀），如 charts/observability-cluster。
	// 语法取 OCI distribution 规范的仓库名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*$`
	Repository string `json:"repository"`

	// Digest 是制品清单的摘要：sha256:<64 位十六进制>。只按摘要取，不认标签（RFC 0002 §6.2）。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	Digest string `json:"digest"`

	// ArtifactType 是制品的类别。
	ArtifactType ArtifactType `json:"artifactType"`
}

// DriftCorrection 决定 agent 发现对象缺失时是否修正（RFC 0002 §6.2、§6.8）。
//
// +kubebuilder:validation:Enum=Enabled;Disabled
type DriftCorrection string

const (
	DriftCorrectionEnabled  DriftCorrection = "Enabled"
	DriftCorrectionDisabled DriftCorrection = "Disabled"
)

// DeletionPolicy 决定 BundleDeployment 删除时 agent 怎样处理已应用的内容（RFC 0002 §6.3）。
//
// +kubebuilder:validation:Enum=Delete;Orphan
type DeletionPolicy string

const (
	// DeletionPolicyDelete 卸载 release；组件的 CRD 与命名空间保留（总体设计 4.7 第 1、3 条）。
	DeletionPolicyDelete DeletionPolicy = "Delete"
	// DeletionPolicyOrphan 只丢掉 agent 本地清单里的记录，成员集群上的对象不动。
	DeletionPolicyOrphan DeletionPolicy = "Orphan"
)

// HealthChecks 决定应用后是否等对象就绪（RFC 0002 §6.2、§6.8）。
//
// +kubebuilder:validation:Enum=Default;None
type HealthChecks string

const (
	// HealthChecksDefault 按种类判断就绪（kstatus），Helm 等到全部就绪或超时。
	HealthChecksDefault HealthChecks = "Default"
	// HealthChecksNone 以 Helm 应用成功为准，不等就绪。
	HealthChecksNone HealthChecks = "None"
)

// ApplyOptions 是组件类与扩展类的应用选项，从 Bundle 复制到每个 BundleDeployment（RFC 0002 §6.2、§6.3）。
// 系统类与租户类用 RFC 0002 §6.3 固定值表里的值，不写在对象上。
//
// 字段不写时取注释里的默认值。默认值由应用的一方（agent 的组件引擎）补上，CRD 不写 default：内置
// Bundle 由物化器把每一项写全（组件包规格 §6.3），修订哈希按写出的内容计算，不依赖 apiserver 补的值。
type ApplyOptions struct {
	// ForceConflicts 表示 server-side apply 遇到其他字段管理者的冲突时强制接管。默认 false；内置
	// Bundle 写 true，平台是它们唯一的写入者（组件包规格 §6.3）。
	// +optional
	ForceConflicts *bool `json:"forceConflicts,omitempty"`

	// DriftCorrection 默认 Enabled。
	// +optional
	DriftCorrection DriftCorrection `json:"driftCorrection,omitempty"`

	// DeletionPolicy 默认 Delete。
	// +optional
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`

	// Timeout 是一次 Helm 安装或升级（含等待就绪）的时限，默认 10 分钟，至多 30 分钟。
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s') && duration(self) <= duration('30m')",message="timeout must be greater than 0 and at most 30m"
	// +optional
	Timeout *metav1.Duration `json:"timeout,omitempty"`

	// HealthChecks 默认 Default。
	// +optional
	HealthChecks HealthChecks `json:"healthChecks,omitempty"`

	// RollbackOnFailure 表示升级失败时在集群内回滚到上一修订、安装失败时卸载，默认 true（RFC 0002 §6.2、§6.7）。
	// +optional
	RollbackOnFailure *bool `json:"rollbackOnFailure,omitempty"`
}

// HelmValues 是 Helm 的 values：一个 JSON 对象，原样保存，结构由 chart 决定。
//
// 编码：内嵌 runtime.RawExtension，JSON 与 CBOR 的编解码、深拷贝都用它的方法（方法提升上来），Raw 是
// 对象的编码。经 JSON 解码时 Raw 是 JSON；要确定拿到 JSON 时调用 MarshalJSON。没有用 apiextensions 的
// JSON 类型：API module 只依赖 k8s.io/apimachinery。
//
// 平台保留的键：matrspace 与 global.matrspace 由 hub 按集群注入、不可覆盖（RFC 0003 §3.6；组件包规格
// §6.5；计划 XK1、XK36），这里不得出现。apiserver 的 CEL 只看得见 schema 里声明过的字段，保留未知字段的
// 对象也一样（k8s.io/apiserver 的 SchemaDeclType 不为未声明的字段建类型），所以 schema 另外声明了这两个
// 键，规则才写得出“不得出现”。Matrspace 与 Global 两个字段只为这一点而在：编解码不经过它们，在 Go 里
// 总是空的，不要读写。
//
// 大小（至多 64 KiB，组件包规格 §4.1）CRD 表达不了，由写入方核对：版本清单的校验与 Bundle 物化器。
//
// +kubebuilder:validation:XValidation:rule="!has(self.matrspace)",message="values must not set matrspace: the platform injects it per cluster (RFC 0003 §3.6, decision XK36)"
// +kubebuilder:validation:XValidation:rule="!has(self.global) || !has(self.global.matrspace)",message="values must not set global.matrspace: the platform injects it per cluster (decision XK36)"
type HelmValues struct {
	runtime.RawExtension `json:",inline"`

	// Matrspace 是平台保留的键，不得设置。
	// +optional
	Matrspace *runtime.RawExtension `json:"matrspace,omitempty"`

	// Global 是 Helm 的全局 values，子 chart 也读得到。必须是对象（Helm 只认对象形式的 global）；
	// 其中的 matrspace 是平台保留的键，不得设置。
	// +optional
	Global *HelmGlobalValues `json:"global,omitempty"`
}

// HelmGlobalValues 是 values 里的 global：其余的键原样保留，只在 schema 里声明平台保留的
// global.matrspace（见 HelmValues）。在 Go 里不单独编解码，总是空的。
//
// +kubebuilder:pruning:PreserveUnknownFields
type HelmGlobalValues struct {
	// Matrspace 是平台保留的键，不得设置。
	// +optional
	Matrspace *runtime.RawExtension `json:"matrspace,omitempty"`
}

// 组件类 BundleDeployment 的条件原因（组件包规格 §7.7），由 agent 与 hubagent 的组件引擎写，Bundle 的
// 状态循环与控制台读。条件类型见 bundledeployment_types.go。
const (
	// Verified 的原因。
	ReasonSignatureValid          = "SignatureValid"
	ReasonNotRequiredOnHub        = "NotRequiredOnHub" // hub 这个集群不验签（RFC 0003 §5.12 第 5 条），Verified=Unknown
	ReasonSignatureUnavailable    = "SignatureUnavailable"
	ReasonSignatureInvalid        = "SignatureInvalid"
	ReasonReleaseIdentityMismatch = "ReleaseIdentityMismatch" // release 名或命名空间不合阶段一的约定（决定 X3-D5）
	ReasonChartInvalid            = "ChartInvalid"

	// Applied 的原因。
	ReasonWaitingForDependency    = "WaitingForDependency"
	ReasonInProgress              = "InProgress"
	ReasonApplied                 = "Applied"
	ReasonValuesDigestMismatch    = "ValuesDigestMismatch"
	ReasonValuesInvalid           = "ValuesInvalid"
	ReasonRegistryNotConfigured   = "RegistryNotConfigured"
	ReasonChartFetchFailed        = "ChartFetchFailed"
	ReasonPostRenderRejected      = "PostRenderRejected"
	ReasonCRDStoredVersionRemoved = "CRDStoredVersionRemoved"
	ReasonCRDNotEstablished       = "CRDNotEstablished"
	ReasonHelmPending             = "HelmPending" // release 停在 pending-*，不自动解锁（决定 X3-D12）
	ReasonHelmFailed              = "HelmFailed"
	ReasonRolledBack              = "RolledBack"

	// Ready 的原因。
	ReasonReady                = "Ready"
	ReasonHealthChecksDisabled = "HealthChecksDisabled"
	ReasonDegraded             = "Degraded"

	// Held 的原因。
	ReasonInstallerUnavailable = "InstallerUnavailable" // hub 的 matr-installer 没有开（决定 X3-D8）
	ReasonUnsupported          = "Unsupported"          // 这个 agent 不支持该类别（决定 X3-D9）

	// Drifted 的原因。
	ReasonObjectsMissing = "ObjectsMissing"
	ReasonCorrected      = "Corrected"
)
