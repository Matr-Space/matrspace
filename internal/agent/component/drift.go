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
	// Corrected 为真时缺失的对象已经按 release 部署着的那一版原样再应用补回（helmx.Reapply）。
	Corrected bool
	// NeedsApply 为真时要等连上 hub 后由 Apply 处理：release 整个不见了（例如被人 helm uninstall，没有 chart
	// 可用，Apply 重装），release 的记录核对不过（ReleaseRecordChanged：不按别人写的记录纠正，Apply 重新取
	// chart，并在记录恢复之前同样停下报告），或最新一版不是平台最后部署的那一版（同样报
	// ReleaseRecordChanged：helm rollback 或复制出的更早内容，Apply 按当前的输入升级回来，见
	// Record.DeployedRecord）。
	NeedsApply bool
	// Record 是更新后的记录（纠正会产生新的 Helm 版本）。
	Record *Record
}

// Check 检查一个已应用的组件（实现规格 X3 §7.8；决定 X3-D11）：按 release 最新一版的清单逐个 GET 对象，
// 缺失的报 Drifted=True/ObjectsMissing；correct 为真且该组件开着漂移纠正时，把最新一版原样再应用一次
// （helmx.Reapply，不需要 hub 与仓库），报 Drifted=False/Corrected。字段级的改动不检测。健康检查开着时
// 同时用 kstatus 重算 Ready。
//
// 动手之前先核对 release 的记录（复核修正）：记录必须都是本 engine 写下的（Record.ReleaseRecords），最新
// 一条要带本 BundleDeployment 的标签。不过时报 Drifted=True/ReleaseRecordChanged 并置 NeedsApply，不纠正：
// Helm 按记录里的清单以 matr-installer 的身份建对象，能在组件命名空间里建 Secret 的人不能借此拿到
// cluster-admin。Record 里还没有记录摘要时同样不纠正（无从核对）。
//
// 最新一条还必须正是平台最后部署的那一条（Record.DeployedRecord，复核修正 S13）：能写这些 Secret 的人
// 把更早的一版复制成版本号更大的 deployed 记录、或集群管理员 helm rollback 到更早的一版时，每条记录都
// 还是平台写过的内容，按最新一版纠正就是把组件退回旧版本（例如带已知漏洞的旧镜像），还会把它报成
// HelmRevision 与 Corrected。这时同样报 Drifted=True/ReleaseRecordChanged 并置 NeedsApply，不改
// HelmRevision、不纠正，Apply 按当前的输入升级回来。
//
// correct 由调用方按 CorrectionAllowed 决定（断连超过 T 后传假）。correct 为真时还按记录的 Pod 安全级别与
// 当前的仓库配置对齐命名空间（refreshNamespace）。
//
// 纠正之后同样不轻信（复核 S13 的复核）：只有 Reapply 成功、它读回的新一条与 rebind 读回的最新一条都仍是
// DeployedRecord 时才报 Drifted=False/Corrected 与新的 HelmRevision；否则报 Drifted=True/ReleaseRecordChanged
// 并置 NeedsApply，HelmRevision 保持动作之前核对过的那一版。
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
	bd := componentname.BDName(rec.Bundle)
	rel := helmx.Release{Extension: rec.Bundle, Name: rec.Release, Namespace: rec.Namespace}
	hopts := e.helmOptions(cfg, bd, "", rec.Options, rec.ReleaseRecords)
	last, err := helmx.LatestChecked(ctx, rel, hopts)
	switch r := helmx.ReasonOf(err); {
	case r == helmx.ReasonReleaseRecordChanged || r == helmx.ReasonReleaseNotOwned:
		out.NeedsApply = true
		out.Conditions = append(out.Conditions, st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, r, err.Error()+"; not correcting"))
		return out, nil
	case err != nil:
		return out, err
	}
	if last == nil {
		out.NeedsApply = true
		out.Conditions = append(out.Conditions,
			st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonReleaseMissing, fmt.Sprintf("release %s no longer exists", rel)),
			st.cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonDegraded, fmt.Sprintf("release %s no longer exists", rel)))
		return out, nil
	}
	if len(rec.ReleaseRecords) == 0 {
		// 应用之后没读回记录（见 Engine.rebind）：无从核对，不纠正，交给下一次 Apply 重新记下。
		out.NeedsApply = true
		out.Conditions = append(out.Conditions, st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonReleaseRecordChanged,
			fmt.Sprintf("release %s: this agent holds no digest of the release's Helm records, so they cannot be checked; not correcting until the next apply records them", rel)))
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
	latestDigest, err := helmx.RecordDigest(last)
	if err != nil {
		return out, err
	}
	if rec.DeployedRecord == "" || latestDigest != rec.DeployedRecord {
		out.NeedsApply = true
		msg := fmt.Sprintf("release %s: the latest Helm record (revision %d) is not the revision the platform deployed last "+
			"(it holds other content the platform wrote earlier, e.g. after `helm rollback` or a copied record); "+
			"not correcting from it and not adopting it, the next apply upgrades back to the current inputs", rel, last.Version)
		if rec.DeployedRecord == "" {
			msg = fmt.Sprintf("release %s: this agent does not know which Helm record it deployed last (its last action failed, "+
				"or what it read back was not the record it wrote), so revision %d cannot be confirmed; not correcting until the next apply", rel, last.Version)
		}
		out.Conditions = append(out.Conditions, st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonReleaseRecordChanged, msg))
		return out, nil
	}
	refs, err := helmx.ManifestObjects(last.Manifest)
	if err != nil {
		return out, err
	}
	var checkErr error
	if correct {
		if err := e.refreshNamespace(ctx, c, rel, rec.PodSecurity, bd); err != nil {
			checkErr = fmt.Errorf("refresh namespace %s: %w", rel.Namespace, err)
		}
	}
	h, err := inspectRelease(ctx, c, rel.Namespace, refs, rec.Options.HealthChecks)
	if err != nil {
		return out, err
	}
	// 记录核对过，最新一版就是本 engine 最后部署的那一条（集群管理员 helm rollback 到这一版、复制出的同样
	// 内容也算，例如按决定 X3-D12 从 pending-upgrade 回滚之后）。
	out.Record.HelmRevision = int32(last.Version)

	drift := st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionFalse, ReasonNoDrift, "")
	if len(h.missing) > 0 {
		missing := make([]string, 0, len(h.missing))
		for _, m := range h.missing {
			missing = append(missing, m.String())
		}
		out.Missing = missing
		msg := fmt.Sprintf("%d object(s) missing: %s", len(missing), strings.Join(missing, ", "))
		drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonObjectsMissing, msg)
		if correct && rec.Options.DriftCorrection {
			res, err := e.correct(ctx, rel, hopts, bd, rec.DeployedRecord)
			if res.Action != "" {
				// 纠正把同样的内容复制成新的一版：DeployedRecord 只在读回的最新一条仍是它时保留。
				e.rebind(ctx, rel, hopts, bd, out.Record, "", 0, res.Written)
			}
			switch r := helmx.ReasonOf(err); {
			case r == helmx.ReasonReleaseRecordChanged || r == helmx.ReasonReleaseNotOwned:
				// 上面核对之后记录又变了（helmx.Reapply 在 Helm 动作之前按 Helm 读的方式再核对一次），或动作之后
				// 读回的最新一条不是部署着的那份内容（res.Action 非空）：都不算纠正，交给 Apply 按当前的输入升级回来。
				out.NeedsApply = true
				how := "; not correcting: "
				if res.Action != "" {
					how = "; the re-apply ran, but its result is not the revision the platform deployed last: "
				}
				drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, r, msg+how+err.Error())
			case err != nil:
				checkErr = errors.Join(checkErr, fmt.Errorf("re-apply %s: %w", rel, err))
				drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonObjectsMissing, msg+"; correction failed: "+err.Error())
			case res.Record != rec.DeployedRecord || out.Record.DeployedRecord != rec.DeployedRecord:
				// 纵深防御（复核 S13 的复核）：Reapply 成功返回时读回的最新一条应当就是部署着的那份内容，rebind 也
				// 应当保留绑定。两者有一项不成立（例如 Helm 按 Secret 名读到的回滚目标与核对过的那条不是同一条，
				// 或动作结束到 rebind 读回之间有人写了记录），就不能报 Corrected 与新的 HelmRevision：报
				// ReleaseRecordChanged 并置 NeedsApply，HelmRevision 仍是动作之前核对过的那一版，Apply 随即
				// 按当前的输入升级回来（rebind 已清空绑定，输入不变的 Apply 也不会跳过 Helm）。
				out.NeedsApply = true
				drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionTrue, ReasonReleaseRecordChanged,
					fmt.Sprintf("%s; the re-apply ran, but the latest Helm record of %s read back afterwards (revision %d) could not be confirmed as the revision the platform deployed last; "+
						"not treating it as corrected, the next apply upgrades back to the current inputs", msg, rel, res.Revision))
			default:
				e.o.Metrics.observeDriftCorrection(rec.Bundle)
				out.Corrected = true
				out.Record.HelmRevision = int32(res.Revision)
				drift = st.cond(deliveryv1alpha1.ConditionDrifted, metav1.ConditionFalse, ReasonCorrected, msg+"; re-created by re-applying the deployed revision")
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

// correct 把最新一版原样再应用一次（helmx.Reapply：用记录里已渲染好的清单，不重新渲染，见它的说明）；
// deployed 是 Record.DeployedRecord，Reapply 在 Helm 动作之前再核对最新一版就是它。前后写进行中标记，
// agent 在纠正中途被强杀时下一次 Apply 的 HelmPending 消息能说明原因。
func (e *Engine) correct(ctx context.Context, rel helmx.Release, o helmx.Options, bd, deployed string) (helmx.Result, error) {
	if e.o.Progress != nil {
		mark := &InProgress{Action: string(helmx.ActionReapply), StartedAt: metav1.NewTime(e.o.Now())}
		if err := e.o.Progress(ctx, bd, mark); err != nil {
			return helmx.Result{}, Fail(ReasonInventoryWriteFailed, fmt.Errorf("record in-progress marker: %w", err))
		}
		defer func() {
			if err := e.o.Progress(context.WithoutCancel(ctx), bd, nil); err != nil {
				e.o.Log.Error(err, "clear in-progress marker", "bundleDeployment", bd)
			}
		}()
	}
	return helmx.Reapply(ctx, rel, deployed, o)
}
