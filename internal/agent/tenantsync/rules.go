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

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 命名空间冲突的原因（写进 BundleDeployment 的 Conflict 条件，项目控制器据此把环境置为失败）。
const (
	// ReasonOwnedElsewhere：命名空间的归属标签是别的 NamespaceClaim，或不是本来源写的。
	ReasonOwnedElsewhere = "NamespaceOwnedElsewhere"
	// ReasonUnowned：命名空间已存在、没有归属标签，或已被停用（释放），平台不接管。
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
//	  归属标签是别的值               → 冲突：不应用、不停用、不删除
//	  已停用（state: disabled）      → 冲突：释放后的命名空间只能走导入，不重新应用、不接管
//	  归属标签等于内容给出的值       → 照常应用
//	  没有归属标签                   → 冲突，不接管；只有 adoptAlpha1 为真、且符合 alpha.1 的接管规则时接管
//	内容里删掉了（desired 为空、清单里有）：
//	  集群里没有、已没有归属标签，或已停用 → 照常（停用已经做过或无需做）
//	  归属标签仍是本来源写的         → 照常停用
//	  归属标签不是本来源写的         → 冲突：不停用
//
// “本来源写的”看集群里的对象本身：带本来源标记 delivery.matrspace.com/owner，且本来源的字段管理者仍拥有
// matrspace.com/owner（apply.OwnsLabel）——值被别人改过，字段就不再归本来源。不看清单里上次的内容：清单在应用
// 之前就先写成了新一版，上一次停用没做完（绑定删失败、进程崩溃）时，拿它来比会把自己的命名空间当成别人的，
// 收回授权就永远做不完。
//
// alpha.1 的接管规则（租户规格 §8.6，只用于 hub，v0.6 去掉）：命名空间没有归属标签，没有 matrspace.com/state
// （没有被停用过），带 matrspace.com/project-environment=true，且注解 matrspace.com/project-uid 等于内容里同一
// 注解的值——alpha.1 的项目控制器在 hub 上建的环境命名空间就是这样。被停用过的不再接管：停用去不掉 alpha.1
// 控制器同样拥有的这两个标记（见 apply 的 disableConfig）。hub 的护栏 1 有同样条件的接管条款
// （render/system.HubTenantNamespacesGuard）；成员集群的护栏 1 没有，那里接管的写入会被拒绝。导入标记（NamespaceClaim 的导入，RFC 0001 §10.5 第 4 条）在 v0.3.0 不存在
// （hub 准入策略拒绝带导入标记的认领），所以没有对应的一行。
//
// live 是集群里的命名空间（nil 表示不存在），要带 managedFields；src 是这次应用的来源。
func Decide(live *metav1.ObjectMeta, desired *unstructured.Unstructured, src apply.Source, adoptAlpha1 bool) Decision {
	if live == nil {
		return Decision{}
	}
	liveOwner := live.Labels[names.LabelNamespaceOwner]
	if desired == nil {
		if liveOwner == "" || live.Labels[names.LabelNamespaceState] == names.NamespaceStateDisabled || ownedBy(live, src) {
			return Decision{}
		}
		return Decision{Hold: true, Reason: ReasonOwnedElsewhere,
			Message: fmt.Sprintf("namespace carries %s=%s that %s did not write; it is left as is instead of being disabled", names.LabelNamespaceOwner, liveOwner, src.Owner)}
	}
	claim := desired.GetLabels()[names.LabelNamespaceOwner]
	switch {
	case liveOwner != "" && liveOwner != claim:
		return Decision{Hold: true, Reason: ReasonOwnedElsewhere,
			Message: fmt.Sprintf("namespace is claimed by %s, not by %s; it is not applied, disabled or deleted", liveOwner, claim)}
	case live.Labels[names.LabelNamespaceState] == names.NamespaceStateDisabled:
		return Decision{Hold: true, Reason: ReasonUnowned,
			Message: fmt.Sprintf("namespace was released (%s: %s); a released namespace comes back only through import", names.LabelNamespaceState, names.NamespaceStateDisabled)}
	case liveOwner == claim:
		return Decision{}
	case adoptAlpha1 && alpha1Environment(live, desired):
		return Decision{Adopt: true}
	}
	return Decision{Hold: true, Reason: ReasonUnowned,
		Message: fmt.Sprintf("namespace exists without %s; an existing namespace is never taken over", names.LabelNamespaceOwner)}
}

// ownedBy 报告 live 的归属标签是来源 src 写的：带 src 的来源标记，且 src 的字段管理者仍拥有归属标签。
func ownedBy(live *metav1.ObjectMeta, src apply.Source) bool {
	return live.Labels[deliveryv1alpha1.LabelOwner] == src.Owner && apply.OwnsLabel(live, src.FieldManager(), names.LabelNamespaceOwner)
}

// alpha1Environment 报告 live 是 alpha.1 为内容里同一个项目建的环境命名空间。
func alpha1Environment(live *metav1.ObjectMeta, desired *unstructured.Unstructured) bool {
	uid := live.Annotations[tenantv1alpha1.AnnotationProjectUID]
	_, stated := live.Labels[names.LabelNamespaceState]
	return live.Labels[tenantv1alpha1.LabelProjectEnvironment] == "true" && !stated && uid != "" &&
		uid == desired.GetAnnotations()[tenantv1alpha1.AnnotationProjectUID]
}
