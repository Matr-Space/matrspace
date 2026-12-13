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
	"errors"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/timescale"
)

// ConditionVerified 是组件类 BundleDeployment 的验签条件（RFC 0002 §6.3 的条件表）。
const ConditionVerified = "Verified"

// 条件原因（实现规格 X3 §7.7）。失败原因决定阶段与落在哪个条件上，见 phaseFor。
const (
	// Verified 条件。
	ReasonSignatureValid          = "SignatureValid"
	ReasonNotRequiredOnHub        = "NotRequiredOnHub"
	ReasonSignatureUnavailable    = sigverify.ReasonSignatureUnavailable
	ReasonSignatureInvalid        = sigverify.ReasonSignatureInvalid
	ReasonReleaseIdentityMismatch = "ReleaseIdentityMismatch"
	// ReasonReleaseNotOwned：同名 release 已经存在，却不是本 BundleDeployment 装的（例如 bootstrap 装的
	// hub 侧 release），平台不接管它。
	ReasonReleaseNotOwned = helmx.ReasonReleaseNotOwned

	// Applied 条件。
	ReasonApplied                 = "Applied"
	ReasonInProgress              = "InProgress"
	ReasonWaitingForDependency    = "WaitingForDependency"
	ReasonValuesDigestMismatch    = "ValuesDigestMismatch"
	ReasonValuesInvalid           = "ValuesInvalid"
	ReasonValuesUnavailable       = "ValuesUnavailable"
	ReasonPostRenderRejected      = helmx.ReasonPostRenderRejected
	ReasonCRDStoredVersionRemoved = helmx.ReasonCRDStoredVersionRemoved
	ReasonCRDNotEstablished       = helmx.ReasonCRDNotEstablished
	ReasonCRDConflict             = helmx.ReasonCRDConflict
	ReasonCRDApplyFailed          = "CRDApplyFailed"
	ReasonNamespaceFailed         = helmx.ReasonNamespaceFailed
	ReasonHelmPending             = helmx.ReasonHelmPending
	ReasonHelmFailed              = helmx.ReasonHelmFailed
	ReasonRolledBack              = helmx.ReasonRolledBack
	ReasonInventoryWriteFailed    = "InventoryWriteFailed"
	// ReasonReleaseRecordChanged：release 的 Helm 记录里有平台没写过的内容（Record.ReleaseRecords），或 Helm
	// 按 Secret 名读到的记录与按标签列出来的对不上（复制、改名、去掉标签的记录），不按它升级、纠正或卸载。
	// 也用在 Drifted 条件上，另指最新一版不是平台最后部署的那一版（Record.DeployedRecord：helm rollback 或
	// 复制出的更早内容），以及纠正之后读回的最新一条不再是它，这时不纠正（或不报 Corrected）、不采信，由
	// Apply 升级回当前的输入。
	ReasonReleaseRecordChanged = helmx.ReasonReleaseRecordChanged

	// Ready 条件。
	ReasonReady                = "Ready"
	ReasonHealthChecksDisabled = "HealthChecksDisabled"
	ReasonDegraded             = "Degraded"

	// Held 条件。
	ReasonInstallerUnavailable = "InstallerUnavailable"
	ReasonUnsupported          = "Unsupported"
	ReasonNotHeld              = "NotHeld"

	// Drifted 条件。
	ReasonObjectsMissing = "ObjectsMissing"
	ReasonCorrected      = "Corrected"
	ReasonNoDrift        = "NoDrift"
	ReasonReleaseMissing = "ReleaseMissing"
)

// 取 chart 与仓库配置的三个原因由 fetch.go 与 registry.go（工作项 X3-W2，与本文件同包）导出为
// ReasonChartInvalid、ReasonChartFetchFailed 与 ReasonRegistryNotConfigured。本包这里用同值的未导出名字：
// 两个工作项各自能编译，合并后也不重名（复核发现两边导出同名常量，合并即编译失败）。X3-W2 合入主干之后，
// 这三行改用它的名字并删掉。ChartInvalid 也是 helmx 的原因（crds/ 不合规时由它报）。
const (
	reasonChartInvalid          = helmx.ReasonChartInvalid
	reasonChartFetchFailed      = "ChartFetchFailed"
	reasonRegistryNotConfigured = "RegistryNotConfigured"
)

// 状态字段的上限（RFC 0002 §6.3：状态总大小不超过 16 KiB）。
const (
	statusMaxMessageBytes = 1024
	statusMaxFailures     = 10
	statusMaxFailureBytes = 512
)

// Failure 是带条件原因的失败。Options 里的函数可以用 Fail 返回更具体的原因；没有原因的错误按出错的
// 那一步取默认原因。
type Failure struct {
	Reason string
	Err    error
}

func (f *Failure) Error() string {
	if f.Err == nil {
		return f.Reason
	}
	return f.Reason + ": " + f.Err.Error()
}

func (f *Failure) Unwrap() error { return f.Err }

// Fail 返回带原因 reason 的失败。
func Fail(reason string, err error) error { return &Failure{Reason: reason, Err: err} }

// failDefault 给没有原因的错误加上 reason；已经带原因（Failure、helmx 的错误）的原样返回。
func failDefault(reason string, err error) error {
	if ReasonFor(err) != "" {
		return err
	}
	return Fail(reason, err)
}

// verifyFailure 把验签的错误归类：sigverify 的两类原因原样报告，其余（取签名时的网络错误等）报
// ChartFetchFailed，按重试处理，不当作“没有签名”（sigverify.Reason 的约定）。
func verifyFailure(err error) error {
	if r := sigverify.Reason(err); r != "" {
		return Fail(r, err)
	}
	return failDefault(reasonChartFetchFailed, err)
}

// ReasonFor 返回错误链上的条件原因；没有时为空。
func ReasonFor(err error) string {
	if err == nil {
		return ""
	}
	var f *Failure
	if errors.As(err, &f) {
		return f.Reason
	}
	return helmx.ReasonOf(err)
}

// phaseFor 返回失败原因对应的阶段，以及它落在哪个条件上、条件的状态（实现规格 X3 §7.7 的表）。
func phaseFor(reason string) (deliveryv1alpha1.BundleDeploymentPhase, string, metav1.ConditionStatus) {
	switch reason {
	case ReasonSignatureUnavailable, ReasonSignatureInvalid, ReasonReleaseIdentityMismatch, ReasonReleaseNotOwned, reasonChartInvalid:
		return deliveryv1alpha1.BundleDeploymentFailed, ConditionVerified, metav1.ConditionFalse
	case ReasonInstallerUnavailable, ReasonUnsupported:
		return deliveryv1alpha1.BundleDeploymentHeld, deliveryv1alpha1.ConditionHeld, metav1.ConditionTrue
	case ReasonWaitingForDependency:
		return deliveryv1alpha1.BundleDeploymentPending, deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse
	default:
		return deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse
	}
}

// Result 是一次应用的结果，字段对应 BundleDeployment 的状态（实现规格 X3 §7.7）。条件的
// lastTransitionTime 是本次的时间；调用方用 meta.SetStatusCondition 合并，状态没变的条件保留原来的时间。
type Result struct {
	Phase      deliveryv1alpha1.BundleDeploymentPhase
	Conditions []metav1.Condition
	// Reason 是失败原因（成功时为空）。
	Reason string
	// AppliedRevision、AppliedDigest、AppliedGeneration 只在成功时填（status.appliedRevision、
	// appliedDigest、appliedGeneration）。
	AppliedRevision   string
	AppliedDigest     string
	AppliedGeneration int64
	// HelmRevision 是集群里部署着的 Helm 版本号（回滚后是回滚写的那一版）。
	HelmRevision int32
	Summary      *deliveryv1alpha1.ApplySummary
	Failures     []deliveryv1alpha1.ApplyFailure
	// Record 是要写回本地清单的记录，总不为空。
	Record *Record
	// NoOp 表示输入没变，没有执行 Helm。
	NoOp bool
	// LastAppliedTime 只在执行了 Helm 并成功时填。
	LastAppliedTime *metav1.Time
}

// status 在 Apply 的过程中累积条件：前面的步骤成功时它们的条件照样报告（例如验签通过而 Helm 失败时
// Verified=True、Applied=False）。
type applyStatus struct {
	side         Side
	gen          int64
	now          metav1.Time
	verified     *metav1.Condition
	helmRevision int32
}

func newApplyStatus(side Side, gen int64, now time.Time) *applyStatus {
	return &applyStatus{side: side, gen: gen, now: metav1.NewTime(now)}
}

func (s *applyStatus) cond(t string, st metav1.ConditionStatus, reason, msg string) metav1.Condition {
	return metav1.Condition{Type: t, Status: st, Reason: reason, Message: clipMessage(msg, statusMaxMessageBytes), ObservedGeneration: s.gen, LastTransitionTime: s.now}
}

func (s *applyStatus) verifiedNow() {
	c := s.cond(ConditionVerified, metav1.ConditionTrue, ReasonSignatureValid, "signature verified against matr-system/matr-trust")
	s.verified = &c
}

func (s *applyStatus) verifiedCached() {
	if s.side == SideHub {
		s.verifiedNotRequired()
		return
	}
	c := s.cond(ConditionVerified, metav1.ConditionTrue, ReasonSignatureValid, "chart digest already verified on this cluster")
	s.verified = &c
}

func (s *applyStatus) verifiedNotRequired() {
	c := s.cond(ConditionVerified, metav1.ConditionUnknown, ReasonNotRequiredOnHub, "the hub does not verify its own components (RFC 0003 §5.12)")
	s.verified = &c
}

// fail 把失败写成 Result。
func (s *applyStatus) fail(err error, rec *Record) Result {
	reason := ReasonFor(err)
	if reason == "" {
		reason = ReasonHelmFailed
	}
	phase, ctype, cstatus := phaseFor(reason)
	res := Result{Phase: phase, Reason: reason, Record: rec, HelmRevision: s.helmRevision}
	if res.HelmRevision == 0 && rec != nil {
		res.HelmRevision = rec.HelmRevision
	}
	if ctype != ConditionVerified && s.verified != nil {
		res.Conditions = append(res.Conditions, *s.verified)
	}
	res.Conditions = append(res.Conditions, s.cond(ctype, cstatus, reason, err.Error()))
	if ctype != deliveryv1alpha1.ConditionHeld {
		res.Conditions = append(res.Conditions, s.cond(deliveryv1alpha1.ConditionHeld, metav1.ConditionFalse, ReasonNotHeld, ""))
	}
	return res
}

// applied 是应用成功（或无需执行 Helm）的 Result。
func (s *applyStatus) applied(req Request, rec *Record, h healthReport) Result {
	res := Result{
		Phase:             deliveryv1alpha1.BundleDeploymentApplied,
		AppliedRevision:   req.Revision,
		AppliedDigest:     req.ChartDigest,
		AppliedGeneration: req.Generation,
		HelmRevision:      rec.HelmRevision,
		Record:            rec,
		Summary:           &deliveryv1alpha1.ApplySummary{Objects: h.objects, Ready: h.ready, Failed: h.failed},
		Failures:          h.failures,
	}
	t := s.now
	res.LastAppliedTime = &t
	if s.verified != nil {
		res.Conditions = append(res.Conditions, *s.verified)
	}
	res.Conditions = append(res.Conditions,
		s.cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionTrue, ReasonApplied, ""),
		h.condition(s),
		s.cond(deliveryv1alpha1.ConditionHeld, metav1.ConditionFalse, ReasonNotHeld, ""))
	return res
}

// HeldResult 是拉取循环自己决定暂停时的 Result，例如 Extension 类（ReasonUnsupported）或 hub 上没开
// matr-installer（ReasonInstallerUnavailable，此时不去取令牌）。
func HeldResult(reason, message string, generation int64, now time.Time) Result {
	s := newApplyStatus(SideMember, generation, now)
	return Result{Phase: deliveryv1alpha1.BundleDeploymentHeld, Reason: reason,
		Conditions: []metav1.Condition{s.cond(deliveryv1alpha1.ConditionHeld, metav1.ConditionTrue, reason, message)}}
}

// WaitingResult 是 dependsOn 里的 BundleDeployment 还没就绪时的 Result（实现规格 X3 §7.9）。
func WaitingResult(message string, generation int64, now time.Time) Result {
	s := newApplyStatus(SideMember, generation, now)
	return Result{Phase: deliveryv1alpha1.BundleDeploymentPending, Reason: ReasonWaitingForDependency,
		Conditions: []metav1.Condition{s.cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse, ReasonWaitingForDependency, message)}}
}

// ApplyingResult 是 Helm 动作开始前写的状态（Applying，Applied=Unknown/InProgress）：Helm 的等待可能长达
// 时限，其间状态要能看出它在做什么。
func ApplyingResult(generation int64, now time.Time) Result {
	s := newApplyStatus(SideMember, generation, now)
	return Result{Phase: deliveryv1alpha1.BundleDeploymentApplying,
		Conditions: []metav1.Condition{s.cond(deliveryv1alpha1.ConditionApplied, metav1.ConditionUnknown, ReasonInProgress, "")}}
}

// RetryAfter 返回第 attempt 次（从 1 起）失败之后等多久再试：5、10、20 分钟，之后每小时一次（实现规格
// X3 §7.7）。generation 变化时调用方把 attempt 归零。测试时间构建按 timescale 压缩。
func RetryAfter(attempt int) time.Duration {
	d := time.Hour
	switch {
	case attempt <= 1:
		d = 5 * time.Minute
	case attempt == 2:
		d = 10 * time.Minute
	case attempt == 3:
		d = 20 * time.Minute
	}
	return timescale.Scale(d)
}

func clipMessage(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// Metrics 是组件应用的指标（实现规格 X3 §7.9）。agent 用前缀 matr_agent，hub 上的进程内 agent 用调用方
// 给的前缀，两侧的名字因此不冲突。
type Metrics struct {
	applyTotal       *prometheus.CounterVec
	applyDuration    *prometheus.HistogramVec
	verifyFailures   *prometheus.CounterVec
	driftCorrections *prometheus.CounterVec
}

// NewMetrics 建指标：<prefix>_component_apply_total{bundle,result}、
// <prefix>_component_apply_duration_seconds{bundle}、<prefix>_component_verify_failures_total{reason}、
// <prefix>_component_drift_corrections_total{bundle}。agent 的 prefix 是 matr_agent。
func NewMetrics(prefix string) *Metrics {
	return &Metrics{
		applyTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: prefix + "_component_apply_total",
			Help: "Component bundle applies by bundle and result (applied, unchanged, failed, held, pending).",
		}, []string{"bundle", "result"}),
		applyDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    prefix + "_component_apply_duration_seconds",
			Help:    "Duration of component bundle applies, including Helm waits.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800},
		}, []string{"bundle"}),
		verifyFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: prefix + "_component_verify_failures_total",
			Help: "Component chart signature verification failures by reason.",
		}, []string{"reason"}),
		driftCorrections: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: prefix + "_component_drift_corrections_total",
			Help: "Component releases re-applied because objects were missing.",
		}, []string{"bundle"}),
	}
}

// Collectors 返回要注册的指标。
func (m *Metrics) Collectors() []prometheus.Collector {
	return []prometheus.Collector{m.applyTotal, m.applyDuration, m.verifyFailures, m.driftCorrections}
}

func (m *Metrics) observeApply(bundle string, res Result, err error, d time.Duration) {
	if m == nil {
		return
	}
	result := "applied"
	switch {
	case res.NoOp:
		result = "unchanged"
	case res.Phase == deliveryv1alpha1.BundleDeploymentHeld:
		result = "held"
	case res.Phase == deliveryv1alpha1.BundleDeploymentPending:
		result = "pending"
	case err != nil:
		result = "failed"
	}
	m.applyTotal.WithLabelValues(bundle, result).Inc()
	m.applyDuration.WithLabelValues(bundle).Observe(d.Seconds())
}

func (m *Metrics) observeVerifyFailure(reason string) {
	if m == nil {
		return
	}
	m.verifyFailures.WithLabelValues(reason).Inc()
}

func (m *Metrics) observeDriftCorrection(bundle string) {
	if m == nil {
		return
	}
	m.driftCorrections.WithLabelValues(bundle).Inc()
}
