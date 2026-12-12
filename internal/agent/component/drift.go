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

package component

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	rcommon "helm.sh/helm/v4/pkg/release/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/componentname"
	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/timescale"
)

// 漂移检查的节奏（RFC 0002 §6.8、§6.9；决定 X3-D11）。
const (
	// DriftInterval 是 chart 类内容的漂移检查间隔，每次加减 20% 的抖动。
	DriftInterval = 10 * time.Minute
	// CorrectionWindow 是断连之后还做漂移纠正的期限 T。纠正会重建组件的对象（可能包括 RBAC），不是“只朝
	// 收紧的方向”，所以断连超过 T 后只报告不纠正（RFC 0002 §6.9）。
	CorrectionWindow = 15 * 24 * time.Hour
)

// NextCheck 返回到下一次漂移检查的间隔：DriftInterval 加减 20%；random 返回 [0, 1) 的随机数。测试时间
// 构建按 timescale 压缩（kind e2e 每分钟一次）。
func NextCheck(random func() float64) time.Duration {
	f := 0.8 + 0.4*random()
	return timescale.Scale(time.Duration(float64(DriftInterval) * f))
}

// CorrectionAllowed 报告最近一次与 hub 连通在 lastConnected 时，now 这一刻是否还做漂移纠正。
func CorrectionAllowed(lastConnected, now time.Time) bool {
	return !now.Before(lastConnected) && now.Sub(lastConnected) <= timescale.Scale(CorrectionWindow)
}

// CheckResult 是一次漂移与健康检查的结果。
type CheckResult struct {
	// Conditions 是 Drifted 与 Ready（release 不在 deployed 时只有 Ready）。没有检查（Record 有进行中标记）
	// 时为空，调用方不改状态。
	Conditions []metav1.Condition
	Summary    *deliveryv1alpha1.ApplySummary
	Failures   []deliveryv1alpha1.ApplyFailure
	// Missing 是缺失的对象。
	Missing []string
	// Corrected 为真时缺失的对象已经用同样的输入重新升级补回。
	Corrected bool
	// NeedsApply 为真时 release 整个不见了（例如被人 helm uninstall）：没有 chart 可用，要等连上 hub 后由
	// Apply 重装。
	NeedsApply bool
	// Record 是更新后的记录（纠正会产生新的 Helm 版本）。
	Record *Record
}

// Check 检查一个已应用的组件（实现规格 X3 §7.8；决定 X3-D11）：按 release 最新一版的清单逐个 GET 对象，
// 缺失的报 Drifted=True/ObjectsMissing；correct 为真且该组件开着漂移纠正时，用 release 自己记录的 chart 与
// values 再升级一次（不需要 hub 与仓库），报 Drifted=False/Corrected。字段级的改动不检测。健康检查开着时
// 同时用 kstatus 重算 Ready。
//
// correct 由调用方按 CorrectionAllowed 决定（断连超过 T 后传假）。
func (e *Engine) Check(ctx context.Context, rec *Record, correct bool) (CheckResult, error) {
	if rec == nil || rec.Release == "" || rec.Bundle == "" {
		return CheckResult{}, errors.New("component: no applied record to check")
	}
	if rec.InProgress != nil {
		// Helm 动作可能正在进行，或 agent 在动作中途被打断（下一次 Apply 会报 HelmPending）：不检查，记录
		// 原样交回（标记保留）。
		same := rec.clone()
		p := *rec.InProgress
		same.InProgress = &p
		return CheckResult{Record: same}, nil
	}
	out := CheckResult{Record: rec.clone()}
	out.Record.InProgress = nil
	st := newApplyStatus(e.o.Side, rec.AppliedGeneration, e.o.Now())
	cfg, c, err := e.installer(ctx)
	if err != nil {
		return out, err
	}
	rel := helmx.Release{Extension: rec.Bundle, Name: rec.Release, Namespace: rec.Namespace}
	hopts := e.helmOptions(cfg, componentname.BDName(rec.Bundle), "", rec.Options)
	last, err := helmx.Latest(ctx, rel, hopts)
	if err != nil {
		return out, err
	}
	if last == nil {
		out.NeedsApply = true
		out.Conditions = append(out.Conditions,
			st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonReleaseMissing, fmt.Sprintf("release %s no longer exists", rel)),
			st.cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonDegraded, fmt.Sprintf("release %s no longer exists", rel)))
		return out, nil
	}
	if last.Info == nil || last.Info.Status != rcommon.StatusDeployed {
		state := "unknown"
		if last.Info != nil {
			state = string(last.Info.Status)
		}
		out.Conditions = append(out.Conditions, st.cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonDegraded,
			fmt.Sprintf("release %s revision %d is %s", rel, last.Version, state)))
		return out, nil
	}
	refs, err := helmx.ManifestObjects(last.Manifest)
	if err != nil {
		return out, err
	}
	h, err := inspectRelease(ctx, c, rel.Namespace, refs, rec.Options.HealthChecks)
	if err != nil {
		return out, err
	}
	out.Record.HelmRevision = int32(last.Version)

	drift := st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionFalse, ReasonNoDrift, "")
	var checkErr error
	if len(h.missing) > 0 {
		missing := make([]string, 0, len(h.missing))
		for _, m := range h.missing {
			missing = append(missing, m.String())
		}
		out.Missing = missing
		msg := fmt.Sprintf("%d object(s) missing: %s", len(missing), strings.Join(missing, ", "))
		drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonObjectsMissing, msg)
		if correct && rec.Options.DriftCorrection {
			res, err := e.correct(ctx, rel, hopts, last.Config)
			if err != nil {
				checkErr = fmt.Errorf("re-apply %s: %w", rel, err)
				drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonObjectsMissing, msg+"; correction failed: "+err.Error())
			} else {
				e.o.Metrics.observeDriftCorrection(rec.Bundle)
				out.Corrected = true
				out.Record.HelmRevision = int32(res.Revision)
				drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionFalse, ReasonCorrected, msg+"; re-created by a same-input upgrade")
				if refs2, err := helmx.ManifestObjects(res.Manifest); err == nil {
					if h2, err := inspectRelease(ctx, c, rel.Namespace, refs2, rec.Options.HealthChecks); err == nil {
						h = h2
					}
				}
			}
		}
	}
	out.Summary = &deliveryv1alpha1.ApplySummary{Objects: h.objects, Ready: h.ready, Failed: h.failed}
	out.Failures = h.failures
	out.Conditions = append(out.Conditions, drift, h.condition(st))
	return out, checkErr
}

// correct 用 release 记录的 chart 与 values 再升级一次。PostRenderer 照样检查，镜像仓库取自记录的 values。
func (e *Engine) correct(ctx context.Context, rel helmx.Release, o helmx.Options, config map[string]any) (helmx.Result, error) {
	p, err := helmx.ParsePlatform(config)
	if err != nil {
		return helmx.Result{}, fmt.Errorf("stored values: %w", err)
	}
	o.ImageRegistry = p.ImageRegistry
	return helmx.Reapply(ctx, rel, o)
}
