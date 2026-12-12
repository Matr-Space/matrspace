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

package apply

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
)

// BundleDeployment 条件的原因。
const (
	ReasonApplied        = "Applied"
	ReasonApplying       = "Applying"
	ReasonApplyFailed    = "ApplyFailed"
	ReasonConflict       = "Conflict"
	ReasonNoConflict     = "NoConflict"
	ReasonInvalidContent = "InvalidContent"
)

const (
	// maxStatusBytes 是 status 序列化后的上限（RFC 0002 §6.3）。
	maxStatusBytes = 16 << 10
	// maxFailures、maxNamespaces 是 CRD 对 failures 与 namespaces.* 的条数上限。
	maxFailures   = 10
	maxNamespaces = 200
	// maxConflictMessage 是 Conflict 条件消息的上限：点名冲突的对象，项目控制器据此判断环境失败（多集群规格 MC-09）。
	maxConflictMessage = 4 << 10
)

// FillStatus 把 bd 的一次应用结果 r 写进 st（远端 agent 的拉取模块与 hub 进程内 agent 共用，状态的写法只有一份）：
// observedGeneration；两步都做完（r.Complete）时的 appliedGeneration、appliedEpoch、appliedDigest、
// lastAppliedTime；phase；条件 Applied、Ready（系统类与租户类以 apply 成功为准，RFC 0002 §6.3）、Conflict（消息
// 逐个点名冲突的对象）；summary；至多 10 条 failures；租户分片的 namespaces.deleting/deleted。序列化后超过
// 16 KiB 时依次截短 namespaces 与 failures。contentErr 不为空表示内容不合契约（ErrInvalidContent），这时 Applied
// 为假、原因 InvalidContent。
//
// 只做了第一步的结果（ModeTightenOnly：一轮里的收紧阶段、断连太久之后的漂移修正）报 Applying，不动 applied*：
// 新版的新增与放宽还没写，hub 不能据此认为这一版已应用（K-37 的 MCPPolicyApplied、租户控制器的桶搬家都看
// appliedDigest）。
func FillStatus(st *deliveryv1alpha1.BundleDeploymentStatus, bd *deliveryv1alpha1.BundleDeployment, r Result, contentErr error, now metav1.Time) {
	st.ObservedGeneration = bd.Generation
	gen := bd.Generation
	cond := func(t string, s metav1.ConditionStatus, reason, msg string) {
		meta.SetStatusCondition(&st.Conditions, metav1.Condition{Type: t, Status: s, Reason: reason, Message: msg, ObservedGeneration: gen, LastTransitionTime: now})
	}
	switch {
	case contentErr != nil:
		st.Phase = deliveryv1alpha1.BundleDeploymentFailed
		cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse, ReasonInvalidContent, truncate(contentErr.Error()))
		cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonInvalidContent, "content was not applied")
	case r.Applied && !r.Complete:
		st.Phase = deliveryv1alpha1.BundleDeploymentApplying
		msg := "removals and narrowing are applied; additions are not applied yet"
		cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse, ReasonApplying, msg)
		cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonApplying, msg)
	case r.Applied:
		st.Phase = deliveryv1alpha1.BundleDeploymentApplied
		st.AppliedGeneration = gen
		e := bd.Spec.Epoch
		st.AppliedEpoch = &e
		if g := bd.Spec.Source.Generated; g != nil {
			st.AppliedDigest = g.Digest
		}
		st.LastAppliedTime = &now
		cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionTrue, ReasonApplied, "")
		cond(deliveryv1alpha1.ConditionReady, metav1.ConditionTrue, ReasonApplied, "")
	default:
		st.Phase = deliveryv1alpha1.BundleDeploymentFailed
		msg := fmt.Sprintf("%d of %d objects failed", len(r.Failures), r.Objects)
		cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse, ReasonApplyFailed, msg)
		cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonApplyFailed, msg)
	}
	if len(r.Conflicts) > 0 {
		var b strings.Builder
		for i, c := range r.Conflicts {
			line := c.Object + ": " + c.Message
			if b.Len()+len(line)+1 > maxConflictMessage {
				fmt.Fprintf(&b, "… and %d more", len(r.Conflicts)-i)
				break
			}
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(line)
		}
		cond(deliveryv1alpha1.ConditionConflict, metav1.ConditionTrue, ReasonConflict, b.String())
	} else {
		cond(deliveryv1alpha1.ConditionConflict, metav1.ConditionFalse, ReasonNoConflict, "")
	}

	failed := int32(min(r.Failed, r.Objects))
	st.Summary = &deliveryv1alpha1.ApplySummary{Objects: int32(r.Objects), Ready: int32(r.Objects) - failed, Failed: failed}
	if contentErr != nil {
		st.Summary = &deliveryv1alpha1.ApplySummary{Objects: int32(r.Objects), Failed: int32(r.Objects)}
	}
	st.Failures = nil
	for _, f := range r.Failures[:min(len(r.Failures), maxFailures)] {
		st.Failures = append(st.Failures, deliveryv1alpha1.ApplyFailure{Object: truncate(f.Object), Message: truncate(f.Message)})
	}
	st.Namespaces = nil
	if len(r.NamespacesDeleting)+len(r.NamespacesDeleted) > 0 {
		st.Namespaces = &deliveryv1alpha1.NamespaceProgress{
			Deleting: sortedFirst(r.NamespacesDeleting, maxNamespaces),
			Deleted:  sortedFirst(r.NamespacesDeleted, maxNamespaces),
		}
	}
	// 16 KiB 的总上限：先截已删除的（租户控制器据它从内容里去掉命名空间，下一轮还会报出剩下的），再截删除中的，
	// 最后截失败。
	for size(st) > maxStatusBytes {
		switch {
		case st.Namespaces != nil && len(st.Namespaces.Deleted) > 0:
			st.Namespaces.Deleted = st.Namespaces.Deleted[:len(st.Namespaces.Deleted)/2]
		case st.Namespaces != nil && len(st.Namespaces.Deleting) > 0:
			st.Namespaces.Deleting = st.Namespaces.Deleting[:len(st.Namespaces.Deleting)/2]
		case len(st.Failures) > 1:
			st.Failures = st.Failures[:len(st.Failures)-1]
		default:
			return
		}
	}
}

func sortedFirst(s []string, n int) []string {
	if len(s) == 0 {
		return nil
	}
	out := slices.Clone(s)
	slices.Sort(out)
	return out[:min(len(out), n)]
}

func size(st *deliveryv1alpha1.BundleDeploymentStatus) int {
	b, err := json.Marshal(st)
	if err != nil {
		return 0
	}
	return len(b)
}
