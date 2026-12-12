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

package tenantsync

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 命名空间冲突的原因（写进 BundleDeployment 的 Conflict 条件，项目控制器据此把环境置为失败）。
const (
	// ReasonOwnedElsewhere：命名空间的归属标签是别的 NamespaceClaim。
	ReasonOwnedElsewhere = "NamespaceOwnedElsewhere"
	// ReasonUnowned：命名空间已存在、没有归属标签，平台不接管。
	ReasonUnowned = "NamespaceUnowned"
)

// Decision 是命名空间规则表对一个命名空间的判断。
type Decision struct {
	// Hold 为真时这次不动它：不应用、不停用、不删除，其中的对象也不动（RFC 0002 §6.5）。
	Hold bool
	// Reason 与 Message 说明 Hold 的原因。
	Reason, Message string
	// Adopt 为真表示按 alpha.1 的接管规则接管一个没有归属标签的命名空间（应用时加上归属标签）。
	Adopt bool
}

// Decide 按 RFC 0002 §6.5 的命名空间规则表判断一个命名空间：
//
//	内容里有它（desired 不为空）：
//	  集群里没有                     → 照常（创建；带删除注解的不创建，报告已删除）
//	  归属标签等于内容给出的值       → 照常应用
//	  归属标签是别的值               → 冲突：不应用、不停用、不删除
//	  没有归属标签                   → 冲突，不接管；只有 adoptAlpha1 为真、且符合 alpha.1 的接管规则时接管
//	内容里删掉了（desired 为空、清单里有）：
//	  集群里没有，或已没有归属标签   → 照常（停用已经做过或无需做）
//	  归属标签等于上次内容给出的值   → 照常停用
//	  归属标签是别的值               → 冲突：不停用
//
// alpha.1 的接管规则（租户规格 §8.6，只用于 hub，v0.6 去掉）：命名空间没有归属标签，带
// matrspace.com/project-environment=true，且注解 matrspace.com/project-uid 等于内容里同一注解的值——alpha.1 的
// 项目控制器在 hub 上建的环境命名空间就是这样。导入标记（NamespaceClaim 的导入，RFC 0001 §10.5 第 4 条）在 v0.3.0
// 不存在（hub 准入策略拒绝带导入标记的认领），所以没有对应的一行。
//
// live 是集群里的命名空间（nil 表示不存在）；previous 是清单里上次的内容（可以为 nil）。
func Decide(live *metav1.ObjectMeta, desired, previous *unstructured.Unstructured, adoptAlpha1 bool) Decision {
	if live == nil {
		return Decision{}
	}
	liveOwner := live.Labels[names.LabelNamespaceOwner]
	if desired == nil {
		prevOwner := ""
		if previous != nil {
			prevOwner = previous.GetLabels()[names.LabelNamespaceOwner]
		}
		if liveOwner == "" || liveOwner == prevOwner {
			return Decision{}
		}
		return Decision{Hold: true, Reason: ReasonOwnedElsewhere,
			Message: fmt.Sprintf("namespace is now claimed by %s; it is left as is instead of being disabled", liveOwner)}
	}
	claim := desired.GetLabels()[names.LabelNamespaceOwner]
	switch {
	case liveOwner == claim:
		return Decision{}
	case liveOwner != "":
		return Decision{Hold: true, Reason: ReasonOwnedElsewhere,
			Message: fmt.Sprintf("namespace is claimed by %s, not by %s; it is not applied, disabled or deleted", liveOwner, claim)}
	case adoptAlpha1 && alpha1Environment(live, desired):
		return Decision{Adopt: true}
	}
	return Decision{Hold: true, Reason: ReasonUnowned,
		Message: fmt.Sprintf("namespace exists without %s; an existing namespace is never taken over", names.LabelNamespaceOwner)}
}

// alpha1Environment 报告 live 是 alpha.1 为内容里同一个项目建的环境命名空间。
func alpha1Environment(live *metav1.ObjectMeta, desired *unstructured.Unstructured) bool {
	uid := live.Annotations[tenantv1alpha1.AnnotationProjectUID]
	return live.Labels[tenantv1alpha1.LabelProjectEnvironment] == "true" && uid != "" &&
		uid == desired.GetAnnotations()[tenantv1alpha1.AnnotationProjectUID]
}
