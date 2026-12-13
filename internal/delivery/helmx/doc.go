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

// Package helmx 是阶段一唯一的平台 release 引擎：用 Helm 4 SDK 安装、升级、卸载内置组件（扩展的
// 阶段一形态）的 chart（集成计划 §12.2.1，决定 XK4）。agent（成员集群，经 internal/agent/component）、
// matr-controller-manager 里的进程内 agent（hub 这个集群）与 matrctl hub extension install（hub 安装时的
// bootstrap 行）共用它，所以三处装出来的 release 身份、字段管理者、标签与镜像规则逐字节一致。
//
// 依据：RFC 0002 §6.7（集群内回滚、CRD 存储版本）、§6.8（Helm 4 SDK、先 CRD 后 chart、就绪）；RFC 0003
// §3.2（不做 values schema 校验）、§3.6（镜像仓库注入、只认 digest）、§12.3（阶段一的四条约束）；实现规格
// X3 §5.4（组件 chart 契约）、§7.3–§7.5；决定 X3-D5、X3-D6、X3-D7、X3-D12、XK1、XK9–XK11、XK36。
//
// 组成：
//   - PlatformValues：平台注入的 values 块（matrspace 与 global.matrspace），各调用方算出的字节相同；
//   - EnsureNamespace：以 server-side apply 建 release 命名空间并写 Pod 安全标签与拉取凭据（决定 X3-D6）；
//   - EnabledCRDs、ApplyCRDs：按 values 处理依赖之后 chart 实际带上的 crds/，先于 chart 以 matr-extension 为
//     字段管理者应用，存储版本不得丢（RFC 0002 §6.7），内核 API 组的 CRD 不碰；
//   - PostRenderer：强制组件 chart 契约第 2–4 条并加归属标签（实现规格 X3 §7.5），检查落在 Helm 解码出的对象上；
//   - InstallOrUpgrade、Uninstall、Reapply：Helm 动作，release 卡在 pending-* 时不自动解锁（决定 X3-D12）；
//     动手之前核对 release 的 Helm 记录（BundleDeployment 驱动时要带它的标签，调用方记下的内容摘要
//     RecordDigests 之外的记录一律不认，Secret 名与记录里的版本号也要一一对应：Helm 的回滚按名字读目标），
//     因为能写 release 命名空间里 Secret 的人都能写这些记录；动作期间 Helm 自己的每次读都经 recordGuard 再
//     核对一次，Result.Written 是 Helm 在动作里写下的记录；动作成功时 Result.Record 是 Helm 交回的那条记录
//     的摘要，调用方据以确认部署着的正是自己写下的那一版（ReadRecords）。
//
// Helm 的 server-side apply 字段管理者是进程级的全局变量 kube.ManagedFieldsManager，本包的 init 把它
// 固定为 matr-helm（决定 X3-D7）。不固定时 Helm 取二进制名，agent 与 controller-manager 写出的管理者
// 不同，阶段二接管时要认两个名字。引用本包的二进制里的任何 Helm 调用都因此用这个名字。
package helmx

import (
	"helm.sh/helm/v4/pkg/kube"
)

// 字段管理者（决定 X3-D7；RFC 0003 §12.3 第 2 条）。两个名字都是阶段二接管时要认的契约。
const (
	// FieldManagerHelm 是 Helm 以 server-side apply 写 chart 对象时的字段管理者。
	FieldManagerHelm = "matr-helm"
	// FieldManagerExtension 是 CRD、扩展命名空间与其中拉取凭据的字段管理者。
	FieldManagerExtension = "matr-extension"
)

// 标签与注解（RFC 0003 §12.3；集成计划 §12.2.3）。
const (
	// LabelExtensionName 标出属于某个扩展（阶段一即内置组件）的对象：chart 渲染出的每个顶层对象、CRD 与
	// 扩展命名空间（RFC 0003 §12.3 第 3 条）。
	LabelExtensionName = "extension.matrspace.com/name"
	// AnnotationInstallationUID 标在 CRD 上，阶段一的值是 stage1:<扩展名>（RFC 0003 §12.3 第 2 条）。
	AnnotationInstallationUID = "extension.matrspace.com/installation-uid"
	// LabelExtensionState 为 StateUninstalled 时表示组件已卸载、命名空间按设计保留（总体设计 4.7 第 1 条）。
	LabelExtensionState = "extension.matrspace.com/state"
	// StateUninstalled 是 LabelExtensionState 在卸载后的值。
	StateUninstalled = "uninstalled"
	// LabelBundleDeployment 标在 Helm 的 release 记录上，值是驱动这次应用的 BundleDeployment 名。
	LabelBundleDeployment = "delivery.matrspace.com/bundledeployment"
	// LabelOwner 是成员集群上下发对象的归属标签（同 api/delivery/v1alpha1.LabelOwner），组件对象的值是
	// component.<Bundle 名>。只在 BundleDeployment 驱动的应用里加（决定 XK11）。
	LabelOwner = "delivery.matrspace.com/owner"
)

// Pod 安全级别（决定 X3-D6）。
const (
	PodSecurityRestricted = "restricted"
	PodSecurityBaseline   = "baseline"
	PodSecurityPrivileged = "privileged"
	// DefaultPodSecurity 是发布清单一行没写 podSecurity 时的级别。
	DefaultPodSecurity = PodSecurityBaseline
)

func init() {
	kube.ManagedFieldsManager = FieldManagerHelm
}

// ValidPodSecurity 报告 level 是否是三种 Pod 安全级别之一。
func ValidPodSecurity(level string) bool {
	switch level {
	case PodSecurityRestricted, PodSecurityBaseline, PodSecurityPrivileged:
		return true
	}
	return false
}
