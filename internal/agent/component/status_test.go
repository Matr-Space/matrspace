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
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

// TestStatusMappingTable 是实现规格 X3 §7.7 的表：每个失败原因落在哪个阶段与条件上。
func TestStatusMappingTable(t *testing.T) {
	type row struct {
		phase deliveryv1alpha1.BundleDeploymentPhase
		typ   string
		st    metav1.ConditionStatus
	}
	failedVerified := row{deliveryv1alpha1.BundleDeploymentFailed, ConditionVerified, metav1.ConditionFalse}
	failedApplied := row{deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse}
	held := row{deliveryv1alpha1.BundleDeploymentHeld, deliveryv1alpha1.ConditionHeld, metav1.ConditionTrue}
	for reason, want := range map[string]row{
		ReasonSignatureUnavailable:    failedVerified,
		ReasonSignatureInvalid:        failedVerified,
		ReasonReleaseIdentityMismatch: failedVerified,
		ReasonReleaseNotOwned:         failedVerified,
		reasonChartInvalid:            failedVerified,
		ReasonValuesDigestMismatch:    failedApplied,
		ReasonValuesInvalid:           failedApplied,
		ReasonValuesUnavailable:       failedApplied,
		reasonRegistryNotConfigured:   failedApplied,
		reasonChartFetchFailed:        failedApplied,
		ReasonPostRenderRejected:      failedApplied,
		ReasonCRDStoredVersionRemoved: failedApplied,
		ReasonCRDNotEstablished:       failedApplied,
		ReasonCRDConflict:             failedApplied,
		ReasonCRDApplyFailed:          failedApplied,
		ReasonNamespaceFailed:         failedApplied,
		ReasonHelmPending:             failedApplied,
		ReasonHelmFailed:              failedApplied,
		ReasonRolledBack:              failedApplied,
		ReasonInventoryWriteFailed:    failedApplied,
		ReasonReleaseRecordChanged:    failedApplied,
		ReasonInstallerUnavailable:    held,
		ReasonUnsupported:             held,
		ReasonWaitingForDependency:    {deliveryv1alpha1.BundleDeploymentPending, deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse},
	} {
		phase, typ, st := phaseFor(reason)
		if (row{phase, typ, st}) != want {
			t.Errorf("%s: (%s, %s, %s), want %+v", reason, phase, typ, st, want)
		}
		res := newApplyStatus(SideMember, 7, time.Unix(0, 0)).fail(Fail(reason, errors.New("x")), &Record{})
		if res.Phase != want.phase || res.Reason != reason {
			t.Errorf("%s: fail() phase %s reason %s", reason, res.Phase, res.Reason)
		}
		c := findCond(res.Conditions, want.typ)
		if c == nil || c.Status != want.st || c.Reason != reason || c.ObservedGeneration != 7 {
			t.Errorf("%s: condition %+v", reason, c)
		}
		if held := findCond(res.Conditions, deliveryv1alpha1.ConditionHeld); want.typ != deliveryv1alpha1.ConditionHeld && (held == nil || held.Status != metav1.ConditionFalse) {
			t.Errorf("%s: a non-held failure must clear Held, got %+v", reason, held)
		}
	}
}

func TestReasonFor(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{errors.New("plain"), ""},
		{Fail(ReasonValuesInvalid, errors.New("x")), ReasonValuesInvalid},
		{fmt.Errorf("wrapped: %w", Fail(ReasonHelmPending, nil)), ReasonHelmPending},
		{&helmx.Error{Reason: helmx.ReasonRolledBack}, ReasonRolledBack},
		{fmt.Errorf("error while running post render on files: %w", &helmx.PostRenderError{Rule: helmx.RejectImageNotPinned}), ReasonPostRenderRejected},
		{verifyFailure(fmt.Errorf("x: %w", sigverify.ErrSignatureInvalid)), ReasonSignatureInvalid},
		{verifyFailure(sigverify.ErrSignatureUnavailable), ReasonSignatureUnavailable},
		{verifyFailure(errors.New("dial tcp: i/o timeout")), reasonChartFetchFailed},
		{failDefault(ReasonHelmFailed, Fail(reasonChartInvalid, nil)), reasonChartInvalid},
	} {
		if got := ReasonFor(tc.err); got != tc.want {
			t.Errorf("ReasonFor(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	if (&Failure{Reason: "R"}).Error() != "R" || Fail("R", errors.New("x")).Error() != "R: x" {
		t.Error("Failure.Error format changed")
	}
}

func TestStatusKeepsEarlierConditions(t *testing.T) {
	s := newApplyStatus(SideMember, 3, time.Unix(0, 0))
	s.verifiedNow()
	res := s.fail(Fail(ReasonHelmFailed, errors.New("boom")), &Record{HelmRevision: 2})
	if c := findCond(res.Conditions, ConditionVerified); c == nil || c.Status != metav1.ConditionTrue {
		t.Fatalf("Verified lost after a later failure: %+v", res.Conditions)
	}
	if res.HelmRevision != 2 {
		t.Fatalf("HelmRevision = %d, want the deployed revision 2", res.HelmRevision)
	}
	hub := newApplyStatus(SideHub, 3, time.Unix(0, 0))
	hub.verifiedCached()
	if hub.verified.Reason != ReasonNotRequiredOnHub || hub.verified.Status != metav1.ConditionUnknown {
		t.Fatalf("hub verified = %+v", hub.verified)
	}
}

func TestHelperResults(t *testing.T) {
	now := time.Unix(100, 0)
	h := HeldResult(ReasonUnsupported, "Extension class arrives in v0.6", 4, now)
	if h.Phase != deliveryv1alpha1.BundleDeploymentHeld || findCond(h.Conditions, deliveryv1alpha1.ConditionHeld).Reason != ReasonUnsupported {
		t.Fatalf("HeldResult = %+v", h)
	}
	w := WaitingResult("component.a is not ready", 4, now)
	if w.Phase != deliveryv1alpha1.BundleDeploymentPending || findCond(w.Conditions, deliveryv1alpha1.ConditionApplied).Reason != ReasonWaitingForDependency {
		t.Fatalf("WaitingResult = %+v", w)
	}
	a := ApplyingResult(4, now)
	if a.Phase != deliveryv1alpha1.BundleDeploymentApplying || findCond(a.Conditions, deliveryv1alpha1.ConditionApplied).Status != metav1.ConditionUnknown {
		t.Fatalf("ApplyingResult = %+v", a)
	}
}

func TestRetryAfter(t *testing.T) {
	for attempt, want := range map[int]time.Duration{0: 5 * time.Minute, 1: 5 * time.Minute, 2: 10 * time.Minute, 3: 20 * time.Minute, 4: time.Hour, 50: time.Hour} {
		if got := RetryAfter(attempt); got != want {
			t.Errorf("RetryAfter(%d) = %s, want %s", attempt, got, want)
		}
	}
}

func TestDriftSchedule(t *testing.T) {
	if got := NextCheck(func() float64 { return 0 }); got != 8*time.Minute {
		t.Errorf("NextCheck(0) = %s", got)
	}
	if got := NextCheck(func() float64 { return 0.999999 }); got < 11*time.Minute || got > 12*time.Minute {
		t.Errorf("NextCheck(~1) = %s", got)
	}
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		last time.Time
		want bool
	}{
		{now, true},
		{now.Add(-14 * 24 * time.Hour), true},
		{now.Add(-CorrectionWindow), true},
		{now.Add(-CorrectionWindow - time.Second), false},
		{now.Add(time.Hour), false},
	} {
		if got := CorrectionAllowed(tc.last, now); got != tc.want {
			t.Errorf("CorrectionAllowed(%s) = %v", now.Sub(tc.last), got)
		}
	}
}

func TestTruncate(t *testing.T) {
	s := strings.Repeat("签", 600) // 每个字 3 字节
	got := clipMessage(s, statusMaxMessageBytes)
	if len(got) > statusMaxMessageBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("clipMessage: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	if clipMessage("short", 10) != "short" {
		t.Fatal("short string changed")
	}
}

func TestRecordVerifiedList(t *testing.T) {
	r := &Record{}
	for i := range maxVerifiedDigests + 5 {
		r.addVerified(fmt.Sprintf("sha256:%064d", i))
	}
	if len(r.Verified) != maxVerifiedDigests || r.Verified[0] != fmt.Sprintf("sha256:%064d", maxVerifiedDigests+4) {
		t.Fatalf("verified list = %d entries, first %s", len(r.Verified), r.Verified[0])
	}
	again := fmt.Sprintf("sha256:%064d", 10)
	r.addVerified(again)
	if r.Verified[0] != again || len(r.Verified) != maxVerifiedDigests {
		t.Fatalf("re-adding a digest did not move it to the front: %v", r.Verified[:2])
	}
	c := r.clone()
	c.Verified[0] = "changed"
	if r.Verified[0] == "changed" {
		t.Fatal("clone shares the verified slice")
	}
	if (*Record)(nil).clone() == nil {
		t.Fatal("clone of nil is nil")
	}
}

func TestOptionsHash(t *testing.T) {
	a := DefaultApplyOptions()
	b := a
	if a.hash() != b.hash() {
		t.Fatal("hash not stable")
	}
	b.Timeout = 2 * time.Minute
	if a.hash() == b.hash() {
		t.Fatal("hash ignores the timeout")
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []ApplyOptions{{Timeout: 0, DeletionPolicy: DeletionPolicyDelete}, {Timeout: time.Minute, DeletionPolicy: "Keep"}} {
		if bad.validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestMetrics(t *testing.T) {
	m := NewMetrics("matr_agent")
	reg := prometheus.NewPedanticRegistry()
	for _, c := range m.Collectors() {
		if err := reg.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	m.observeApply("gpu", Result{Phase: deliveryv1alpha1.BundleDeploymentApplied}, nil, time.Second)
	m.observeApply("gpu", Result{NoOp: true, Phase: deliveryv1alpha1.BundleDeploymentApplied}, nil, time.Second)
	m.observeApply("gpu", Result{Phase: deliveryv1alpha1.BundleDeploymentFailed}, errors.New("x"), time.Second)
	m.observeApply("gpu", Result{Phase: deliveryv1alpha1.BundleDeploymentHeld}, errors.New("x"), time.Second)
	m.observeVerifyFailure(ReasonSignatureInvalid)
	m.observeDriftCorrection("gpu")
	for result, want := range map[string]float64{"applied": 1, "unchanged": 1, "failed": 1, "held": 1} {
		if got := testutil.ToFloat64(m.applyTotal.WithLabelValues("gpu", result)); got != want {
			t.Errorf("apply_total{result=%s} = %v", result, got)
		}
	}
	if testutil.ToFloat64(m.verifyFailures.WithLabelValues(ReasonSignatureInvalid)) != 1 || testutil.ToFloat64(m.driftCorrections.WithLabelValues("gpu")) != 1 {
		t.Error("verify or drift counters not incremented")
	}
	if n, err := testutil.GatherAndCount(reg, "matr_agent_component_apply_total"); err != nil || n != 4 {
		t.Errorf("gathered %d series, %v", n, err)
	}
	var nilMetrics *Metrics
	nilMetrics.observeApply("x", Result{}, nil, 0) // 不 panic
}

func findCond(cs []metav1.Condition, t string) *metav1.Condition {
	for i := range cs {
		if cs[i].Type == t {
			return &cs[i]
		}
	}
	return nil
}
