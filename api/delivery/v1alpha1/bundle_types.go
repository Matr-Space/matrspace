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
	"unicode/utf8"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BundleHelm 是 Bundle 的 Helm 设置（RFC 0002 §6.2 spec.helm 的 v0.3.0 子集：valuesFrom[] 推迟到 v0.6，
// 决定 X3-D3）。
type BundleHelm struct {
	// ReleaseName 是 release 名：成员集群侧为 <Bundle 名>-cluster，hub 侧为 <Bundle 名>（RFC 0003 §5.12、
	// §12.3 第 1 条；对象一层的规则核对它与 Bundle 名的关系）。Helm 的 release 名至多 53 个字符。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=53
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ReleaseName string `json:"releaseName"`

	// Namespace 是 release 所在的命名空间 matr-ext-<Bundle 名>。hub 这个集群上成员集群侧的 release 在
	// matr-ext-<Bundle 名>-cluster，这个按集群的值由内容控制器写进 BundleDeployment，不写在这里
	// （组件包规格 §6.5）。
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^matr-ext-[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Namespace string `json:"namespace"`

	// Values 是 chart 的 values，在 chart 自带的默认值之上合并；平台按集群注入的 matrspace 一块最后合并、
	// 不可覆盖，所以这里不得出现（RFC 0003 §3.6；计划 XK36）。
	// +optional
	Values *HelmValues `json:"values,omitempty"`
}

// BundleTargets 选出投放到哪些集群（RFC 0002 §6.2、§6.6；clusterSets[] 推迟到 v0.6，决定 X3-D3）。
// 全空表示不投放到任何集群。Hub 类型的集群不被选择器选中，只能按名字点名（RFC 0002 §6.6）。
type BundleTargets struct {
	// ClusterSelector 对平台 Cluster 的标签求值。不写表示不按标签选；写成 {} 表示每个非 Hub 集群。
	// +optional
	ClusterSelector *metav1.LabelSelector `json:"clusterSelector,omitempty"`

	// Clusters 按名字点名的集群，是点到 Hub 类型集群的唯一办法。
	// +kubebuilder:validation:MaxItems=500
	// +kubebuilder:validation:items:MaxLength=50
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +listType=set
	// +optional
	Clusters []string `json:"clusters,omitempty"`

	// ExcludeClusters 排除的集群，优先于选择器与点名。
	// +kubebuilder:validation:MaxItems=500
	// +kubebuilder:validation:items:MaxLength=50
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +listType=set
	// +optional
	ExcludeClusters []string `json:"excludeClusters,omitempty"`
}

// RolloutStrategy 是发布策略（RFC 0002 §6.7）。
//
// +kubebuilder:validation:Enum=AllAtOnce;Batched
type RolloutStrategy string

const (
	// RolloutAllAtOnce 一次把新修订写进全部目标集群的 BundleDeployment。
	RolloutAllAtOnce RolloutStrategy = "AllAtOnce"
	// RolloutBatched 是分批发布。总体设计 11.3 把它排在 B 线阶段二，v0.3.0 的 CRD 拒绝它（决定 X3-D3）。
	RolloutBatched RolloutStrategy = "Batched"
)

// RolloutSpec 是发布设置。
type RolloutSpec struct {
	// Strategy 是发布策略，v0.3.0 只有 AllAtOnce。
	Strategy RolloutStrategy `json:"strategy"`
}

// BundleSpec 是 Bundle 的期望状态（RFC 0002 §6.2 的 v0.3.0 子集，组件包规格 §4.1）。
//
// v0.3.0 的 Bundle 只有平台内置的组件类：由 Bundle 物化器按已验签的版本清单写，准入策略
// matr-bundle-writers 只放行 matr-controller-manager（决定 X3-D1、X3-D2）。Extension 类、
// spec.source.inline、valuesFrom[]、secretsFrom[]、overrides[]、clusterSets[]、ownerRef、adopts 与
// 分批发布随扩展框架在 v0.6 加（决定 X3-D3）。
//
// +kubebuilder:validation:XValidation:rule="self.class == 'Component'",message="v0.3.0 serves Bundles of class Component only; Extension arrives with the extension framework in v0.6 (decision X3-D3)"
// +kubebuilder:validation:XValidation:rule="has(self.source.oci) && !has(self.source.generated)",message="Component bundles use source.oci"
// +kubebuilder:validation:XValidation:rule="!has(self.rollout) || self.rollout.strategy == 'AllAtOnce'",message="Batched rollout arrives in v0.6 (decision X3-D3)"
type BundleSpec struct {
	// Class 是类别，创建后不可变。
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="class is immutable"
	Class BundleClass `json:"class"`

	// Source 是内容的来源：组件类是 OCI 里按摘要指定的 Helm chart。
	Source BundleSource `json:"source"`

	// Helm 是 release 名、命名空间与 values。
	Helm BundleHelm `json:"helm"`

	// Targets 选出投放到哪些集群。
	Targets BundleTargets `json:"targets"`

	// Compatibility 是应用的前提；不满足的集群跳过并在状态里报告，不影响其他集群（总体设计 4.7）。
	// +optional
	Compatibility *Compatibility `json:"compatibility,omitempty"`

	// ApplyOptions 是应用选项，复制到每个 BundleDeployment。
	// +optional
	ApplyOptions *ApplyOptions `json:"applyOptions,omitempty"`

	// Rollout 是发布设置；不写等同 AllAtOnce。
	// +optional
	Rollout *RolloutSpec `json:"rollout,omitempty"`

	// DependsOn 是其他 Bundle 的名字：在同一个集群上先应用并就绪（RFC 0002 §6.2、§6.8）。
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=50
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +listType=set
	// +optional
	DependsOn []string `json:"dependsOn,omitempty"`

	// Priority 决定同一集群内组件类之间的应用顺序，大的先应用（RFC 0002 §6.8）。
	// +optional
	Priority int32 `json:"priority,omitempty"`
}

// RolloutPhase 是发布的阶段。RFC 0002 §6.2 另有 Paused、Blocked，随分批发布在 v0.6 加。
//
// +kubebuilder:validation:Enum=Progressing;Complete
type RolloutPhase string

const (
	RolloutProgressing RolloutPhase = "Progressing"
	// RolloutComplete 表示每个投放到的集群都已应用目标修订并就绪。
	RolloutComplete RolloutPhase = "Complete"
)

// BundleRollout 是发布的进度。
type BundleRollout struct {
	// UpdateRevision 是目标修订：解析后的输入（来源、values、兼容性、应用选项、依赖）的哈希的前 10 位
	// 十六进制（RFC 0002 §6.2“修订”）。v0.3.0 不写修订记录 ConfigMap（决定 X3-D3）。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{10}$`
	// +optional
	UpdateRevision string `json:"updateRevision,omitempty"`

	// Phase 是阶段。
	// +optional
	Phase RolloutPhase `json:"phase,omitempty"`
}

// BundleSummary 是按集群计的交付情况（RFC 0002 §6.2 status.summary）。
type BundleSummary struct {
	// Targeted 是投放到的集群数。
	// +kubebuilder:validation:Minimum=0
	Targeted int32 `json:"targeted"`
	// Updated 是已应用目标修订的集群数。
	// +kubebuilder:validation:Minimum=0
	Updated int32 `json:"updated"`
	// Ready 是已应用目标修订且就绪的集群数。
	// +kubebuilder:validation:Minimum=0
	Ready int32 `json:"ready"`
	// Failed 是应用失败的集群数。
	// +kubebuilder:validation:Minimum=0
	Failed int32 `json:"failed"`
	// Unreachable 是断连、状态无从得知的集群数。
	// +kubebuilder:validation:Minimum=0
	Unreachable int32 `json:"unreachable"`
	// Skipped 是被选中、但因事实不满足（版本、仓库、依赖）而跳过的集群数。
	// +kubebuilder:validation:Minimum=0
	Skipped int32 `json:"skipped"`
	// Held 是 agent 暂停了这份内容的集群数。
	// +kubebuilder:validation:Minimum=0
	Held int32 `json:"held"`
}

// BundleProblemState 是一个集群上出问题的类别。
//
// +kubebuilder:validation:Enum=Skipped;Failed;Held;Unreachable
type BundleProblemState string

const (
	BundleProblemSkipped     BundleProblemState = "Skipped"
	BundleProblemFailed      BundleProblemState = "Failed"
	BundleProblemHeld        BundleProblemState = "Held"
	BundleProblemUnreachable BundleProblemState = "Unreachable"
)

// BundleProblem 是一个集群上的问题，只列跳过、失败、暂停与不可达的集群。逐对象的细节在该集群的
// BundleDeployment 状态里。
//
// 写的一方用 NewBundleProblem 构造它，不把 BundleDeployment 条件的原因与消息原样抄过来：那些条件由成员
// 集群的 agent 写，metav1.Condition 允许原因长到 1024 个字符、消息长到 32768 个字符，比这里宽得多；而所有
// 集群的问题都在同一个 Bundle 的状态里，一条过不了校验的问题会让整个状态写入被拒，summary、rollout 与
// Ready 对所有集群一起停住。
type BundleProblem struct {
	// Cluster 是平台 Cluster 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=50
	Cluster string `json:"cluster"`

	// State 是问题的类别。
	State BundleProblemState `json:"state"`

	// Reason 是 CamelCase 的原因，取自目标求值（如 IncompatibleKubernetesVersion）或该集群
	// BundleDeployment 的条件原因（如 SignatureInvalid）。后者由 agent 写，为空、长于 64 个字符或不合
	// 格式时换成 Unknown。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`
	Reason string `json:"reason"`

	// Message 是说明，至多 256 个字符（按 Unicode 字符计）；更长的消息截到 255 个字符再加“…”。
	// +kubebuilder:validation:MaxLength=256
	// +optional
	Message string `json:"message,omitempty"`
}

// BundleProblem 两个字段的规则与顶替值。校验标记只能写字面量，这几个常量是它们的副本：
// internal/controllers/crds 的测试对着生成的 CRD 核对二者一致，本包的测试核对 validProblemReason 与
// BundleProblemReasonPattern 等价。
const (
	BundleProblemReasonPattern    = `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`
	BundleProblemReasonMaxLength  = 64
	BundleProblemMessageMaxLength = 256

	// BundleProblemReasonUnknown 顶替不能原样写进 status.problems[].reason 的原因。
	BundleProblemReasonUnknown = "Unknown"
)

// NewBundleProblem 构造一条必能通过 CRD 校验的问题。reason 合格式且不长于 64 个字符时原样保留（较新的
// agent 带来的新原因照样显示），否则换成 BundleProblemReasonUnknown；message 长于 256 个字符时截到 255 个
// 字符再加“…”，按字符而不是字节截，因为 apiserver 的 maxLength 数的是 Unicode 字符。cluster 与 state
// 来自 hub 自己的对象（Cluster 名已由它的 CRD 校验，state 是本包的常量），这里不整理。
func NewBundleProblem(cluster string, state BundleProblemState, reason, message string) BundleProblem {
	if !validProblemReason(reason) {
		reason = BundleProblemReasonUnknown
	}
	return BundleProblem{Cluster: cluster, State: state, Reason: reason, Message: truncateProblemMessage(message)}
}

// validProblemReason 按 Reason 字段的 CRD 规则核对：首字符是字母，中间是字母、数字、_、, 与 :，末字符是
// 字母、数字或 _，至多 64 个字符。手写而不用正则，规则只有 ASCII，字节数即字符数。
func validProblemReason(s string) bool {
	if s == "" || len(s) > BundleProblemReasonMaxLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9'
		switch {
		case i == 0:
			if !('A' <= c && c <= 'Z' || 'a' <= c && c <= 'z') {
				return false
			}
		case i == len(s)-1:
			if !alnum && c != '_' {
				return false
			}
		default:
			if !alnum && c != '_' && c != ',' && c != ':' {
				return false
			}
		}
	}
	return true
}

// truncateProblemMessage 把消息截到至多 BundleProblemMessageMaxLength 个字符。非法的 UTF-8 字节各算一个
// 字符，与 JSON 编码时把它们各换成一个 U+FFFD 一致。
func truncateProblemMessage(s string) string {
	if utf8.RuneCountInString(s) <= BundleProblemMessageMaxLength {
		return s
	}
	n := 0
	for i := range s {
		if n == BundleProblemMessageMaxLength-1 {
			return s[:i] + "…"
		}
		n++
	}
	return s // 不会走到：字符数超过上限时循环里必然返回
}

// BundleStatus 是 Bundle 的观测状态，由 hub 的控制器写：Resolved 条件由 Bundle 物化器写，其余由状态循环
// 写（组件包规格 §6.3、§6.6）。
type BundleStatus struct {
	// ObservedGeneration 是控制器最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions 是标准条件，按 type 合并：Ready、Resolved。
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Rollout 是发布的进度。
	// +optional
	Rollout *BundleRollout `json:"rollout,omitempty"`

	// Summary 是按集群计的交付情况。
	// +optional
	Summary *BundleSummary `json:"summary,omitempty"`

	// Problems 是出问题的集群，按集群名排序，至多 50 条。
	// +kubebuilder:validation:MaxItems=50
	// +listType=map
	// +listMapKey=cluster
	// +optional
	Problems []BundleProblem `json:"problems,omitempty"`
}

// Bundle 的条件类型。
const (
	// BundleConditionReady 表示每个投放到的集群都已应用目标修订并就绪。
	BundleConditionReady = "Ready"
	// BundleConditionResolved 表示内置 Bundle 已按当前版本清单解析：清单验签通过，chart 制品在 hub 仓库里。
	BundleConditionResolved = "Resolved"
)

// Bundle 条件的原因（组件包规格 §6.3、§6.6）。
const (
	// Resolved 的原因。
	BundleReasonResolved                   = "Resolved"
	BundleReasonReleaseManifestUnavailable = "ReleaseManifestUnavailable"
	BundleReasonArtifactNotInRegistry      = "ArtifactNotInRegistry" // 例如 gpu 包没有导入
	BundleReasonInvalidOverride            = "InvalidOverride"

	// Ready 的原因。
	BundleReasonAllClustersReady = "AllClustersReady"
	BundleReasonProgressing      = "Progressing"
	BundleReasonClustersFailed   = "ClustersFailed"
	BundleReasonNoTargets        = "NoTargets"
)

// 目标求值不投放的原因（组件包规格 §6.4），写进 status.problems[].reason。第一组三个是“选择”上的原因
// （Bundle 被删除或停用也属此类）：已有的 BundleDeployment 随之删除，随即卸载。第二组里 ClusterDeleting
// 与 ClusterIDPending 不动 BundleDeployment：前者由多集群的删除流程处理，后者的集群还没有 ID，也就还没有
// BundleDeployment。其余是“事实”上的原因：已有的 BundleDeployment 原样冻结，不删除，以免一次上报空缺
// 就卸载组件（决定 X3-D13）。
const (
	TargetReasonExcluded    = "Excluded"
	TargetReasonHubNotNamed = "HubNotNamed"
	TargetReasonNotSelected = "NotSelected"

	TargetReasonClusterDeleting               = "ClusterDeleting"
	TargetReasonClusterIDPending              = "ClusterIDPending"
	TargetReasonClusterFactsUnknown           = "ClusterFactsUnknown"
	TargetReasonIncompatibleKubernetesVersion = "IncompatibleKubernetesVersion"
	TargetReasonRegistryNotConfigured         = ReasonRegistryNotConfigured
	TargetReasonRegistryMismatch              = "RegistryMismatch"
	TargetReasonDependencyNotTargeted         = "DependencyNotTargeted"
)

// Bundle 表示“把一个制品按某种策略交付到一组集群”，面向平台管理员与平台控制器，
// 不面向租户（租户应用的多集群交付归 GitOps 扩展）。内容控制器按它为每个目标集群生成
// component.<名> BundleDeployment。
//
// 范围：集群级（RFC 0002 §6.2、§15）。
//
// 依据：总体设计 3.2、4.4、第 6 节；RFC 0002 §6.2、§6.6、§6.7、§15、附录 B.3；RFC 0003
// §5.4、§5.12、§12.3；组件包规格 §4.1。
//
// 名字：至多 50 个字符的 DNS 标签（它要拼进 BundleDeployment 名与归属标签的值 component.<名>，标签值
// 至多 63 个字符），不含点号，所以不会以 system.、tenant.、component.、extension. 开头（RFC 0002
// §6.2）；不得以 -cluster 结尾，否则与另一个组件在 hub 上的成员集群侧命名空间撞名（RFC 0003 §3.8，
// 裁定 U0003-9）。release 名与命名空间由名字决定（阶段一的约定，RFC 0003 §12.3 第 1 条；决定 X3-D5）：
// 命名空间 matr-ext-<名>，release 名 <名>-cluster（成员集群侧）或 <名>（hub 侧）。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=bdl
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 50 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && !self.metadata.name.endsWith('-cluster')",message="Bundle names are DNS labels of at most 50 characters that do not end in -cluster (RFC 0002 §6.2, RFC 0003 §3.8)"
// +kubebuilder:validation:XValidation:rule="self.spec.helm.namespace == 'matr-ext-' + self.metadata.name",message="spec.helm.namespace must be matr-ext-<bundle name> (RFC 0003 §12.3, decision X3-D5)"
// +kubebuilder:validation:XValidation:rule="self.spec.helm.releaseName == self.metadata.name || self.spec.helm.releaseName == self.metadata.name + '-cluster'",message="spec.helm.releaseName must be <bundle name>-cluster, or <bundle name> for a hub-side release (RFC 0003 §12.3, decision X3-D5)"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.dependsOn) || !(self.metadata.name in self.spec.dependsOn)",message="a Bundle cannot depend on itself"
// +kubebuilder:printcolumn:name="Class",type="string",JSONPath=".spec.class"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Targeted",type="integer",JSONPath=".status.summary.targeted"
// +kubebuilder:printcolumn:name="Updated",type="integer",JSONPath=".status.summary.updated"
// +kubebuilder:printcolumn:name="Failed",type="integer",JSONPath=".status.summary.failed"
// +kubebuilder:printcolumn:name="Revision",type="string",JSONPath=".status.rollout.updateRevision",priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Bundle struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：类别不可变的转换规则只在新旧两边都有 spec 时求值。
	Spec BundleSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status BundleStatus `json:"status,omitempty"`
}

// BundleList 是 Bundle 的列表。
//
// +kubebuilder:object:root=true
type BundleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Bundle `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Bundle{}, &BundleList{}))
}
