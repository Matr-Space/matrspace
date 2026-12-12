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
	"k8s.io/apimachinery/pkg/types"
)

// 本文件是几种资源共用的引用与预检类型（RFC 0004 §4.3–§4.5、§5.5、§6；生命周期规格 §6）。
//
// 字段的校验写成 CRD 的 OpenAPI 与 CEL 规则，不写成 Go 方法：主机 agent、SSH 引导组件、
// provider 与 matrctl 都经 hub 的 kube-apiserver 写这些对象，校验只在那里做一次，谁都绕不过去。
// CEL 的字符串字面量不认 `\.` 这种转义，正则里的点一律写成 `[.]`。

// EpochRef 是一个 hub 纪元：（sequence, id），取自 HubEpoch/current（RFC 0002 §12.1）。
//
// 形状与内核 ops.matrspace.com/v1alpha1 的 EpochRef 相同（线上字段与校验一致，单元测试核对）。这里另
// 定义一份而不引用内核的类型：本包也被主机 agent 引用（计划 XK25），API 包只依赖 apimachinery。
// 判“相同”时两个字段都比；判“新旧”只比 Sequence。
type EpochRef struct {
	// Sequence 是纪元的序号，只增不减，首次安装为 1。
	// +kubebuilder:validation:Minimum=1
	Sequence int64 `json:"sequence"`

	// ID 是每次恢复重新生成的随机值（12 位小写十六进制）。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{12}$`
	ID string `json:"id"`
}

// ObjectRef 引用一个 hub 上的对象。命名空间对集群级对象为空；UID 在引用必须区分“同名重建”的
// 地方由使用处的规则要求（Host.spec.claim.hostMachine、Host.spec.reclaim.confirmation）。
type ObjectRef struct {
	// Namespace 是对象所在的命名空间；集群级对象不填。
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// Name 是对象名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	Name string `json:"name"`

	// UID 是对象的 metadata.uid。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	// +optional
	UID types.UID `json:"uid,omitempty"`
}

// ClusterRef 引用一个自建集群。凡判断“是不是同一个集群”的地方（认领、预留、跨集群复用）只比
// UID，不比 ID：接管可以沿用原来的集群 ID（RFC 0004 §4.3 表后注；RFC 0002 §4.1）。
type ClusterRef struct {
	// ID 是平台 Cluster 的 spec.clusterID，provider 从 Cluster API Cluster 的标签
	// cluster.matrspace.com/id 读取；只用于审计、展示与前置条件。字符集同 Cluster 的 spec.clusterID。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ID string `json:"id"`

	// UID 是 Cluster API Cluster 的 metadata.uid。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	UID types.UID `json:"uid"`
}

// NodePoolKind 是节点池对象的种类。
//
// +kubebuilder:validation:Enum=KubeadmControlPlane;MachineDeployment
type NodePoolKind string

const (
	// NodePoolKubeadmControlPlane 是控制面节点池。
	NodePoolKubeadmControlPlane NodePoolKind = "KubeadmControlPlane"
	// NodePoolMachineDeployment 是工作节点池。
	NodePoolMachineDeployment NodePoolKind = "MachineDeployment"
)

// NodePoolRef 引用一个节点池对象（KubeadmControlPlane 或 MachineDeployment）。预留按 UID 匹配：
// 同名重建的节点池不继承预留（RFC 0004 §4.4 认领规则 1）。
type NodePoolRef struct {
	// Kind 是节点池的种类。
	Kind NodePoolKind `json:"kind"`

	// Name 是节点池对象的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// UID 是节点池对象的 metadata.uid。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	UID types.UID `json:"uid"`
}

// HostRef 引用一个 Host：名字加 UID，UID 防止对着同名重建的 Host 执行。
type HostRef struct {
	// Name 是 Host 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`

	// UID 是 Host 的 metadata.uid。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	UID types.UID `json:"uid"`
}

// SecretNameRef 只给 Secret 的名字；命名空间由使用处固定（SSH 凭据一律在 matr-host-bootstrap）。
// 不给命名空间字段，引用就不可能指到别处。
type SecretNameRef struct {
	// Name 是 Secret 的名字。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	Name string `json:"name"`
}

// PreflightProfile 是预检的档位（RFC 0004 §6.1）。Install 与 ControlPlane 是基本档位，一次预检
// 恰好一个；GPU 是附加档位，只出现在 additionalProfiles 里（计划 XK26、XK27：带
// hosts.matrspace.com/gpu 标签的主机由 provider 附加）。Upgrade 随 UpgradePlan 在 v0.6 加入；
// Hub 档只由 matrctl 在 hub 主机上用，不经 HostTask。
//
// +kubebuilder:validation:Enum=Install;ControlPlane;GPU
type PreflightProfile string

const (
	// PreflightProfileInstall 是入池与认领前的档位。
	PreflightProfileInstall PreflightProfile = "Install"
	// PreflightProfileControlPlane 是有控制面资格的主机的档位：Install 加更严的阈值。
	PreflightProfileControlPlane PreflightProfile = "ControlPlane"
	// PreflightProfileGPU 是 GPU 节点的附加档位（检查项 G-01…G-06）。
	PreflightProfileGPU PreflightProfile = "GPU"
)

// PreflightStatus 是一项检查的结果（RFC 0004 §6.1 的三种处置，加不适用与执行出错）。
//
// +kubebuilder:validation:Enum=Pass;Warn;Reject;Fixable;Skipped;Error
type PreflightStatus string

const (
	// PreflightPass 是通过。
	PreflightPass PreflightStatus = "Pass"
	// PreflightWarn 是告警：可以继续，结果留在 status 里。
	PreflightWarn PreflightStatus = "Warn"
	// PreflightReject 是拒绝：不能装、不能认领。
	PreflightReject PreflightStatus = "Reject"
	// PreflightFixable 是可修复：管理员在 spec.preflight.allowedFixes 里授权后由 Remediate 修复。
	PreflightFixable PreflightStatus = "Fixable"
	// PreflightSkipped 是不适用（档位或系统不涉及，或前置的操作还没做）。
	PreflightSkipped PreflightStatus = "Skipped"
	// PreflightError 是检查本身执行出错；按不通过处理。
	PreflightError PreflightStatus = "Error"
)

// PreflightFixID 是一项修复的编号：等于可修复检查的编号，另有生命周期规格决定 L-17 的两项只能
// 显式授权的变体（C-02:permissive、C-03:disable，从不默认）。清单与 internal/hostops/remedy 的
// 修复一一对应（生命周期规格 §9.5）；hub 侧检查的 I-01、N-05 可修复项也由主机上的同名修复完成。
//
// +kubebuilder:validation:Enum="K-04";"K-05";"C-01";"C-02";"C-03";"C-04";"S-01";"N-04";"N-05";"I-01";"T-01";"C-02:permissive";"C-03:disable"
type PreflightFixID string

// PreflightResult 是一项预检的结果。编号稳定，“被预检拦下并给出原因”按编号验收（RFC 0004 §6.1、
// §22.2）。
//
// +kubebuilder:validation:XValidation:rule="!has(self.fix) || self.status == 'Fixable'",message="fix is only set on a Fixable result"
type PreflightResult struct {
	// ID 是检查编号，如 K-01、N-09、G-03（RFC 0004 §6.2；GPU 的 G-01…G-06）。
	// +kubebuilder:validation:Pattern=`^[A-Z]-[0-9]{2}$`
	ID string `json:"id"`

	// Status 是结果。
	Status PreflightStatus `json:"status"`

	// Reason 是给人和程序看的原因：英文，以机器可解析的前缀 "<code>: " 开头，至多 256 字节。
	// +kubebuilder:validation:MaxLength=256
	// +optional
	Reason string `json:"reason,omitempty"`

	// Fix 是可修复时对应的修复编号（通常等于 ID）。
	// +optional
	Fix PreflightFixID `json:"fix,omitempty"`
}
