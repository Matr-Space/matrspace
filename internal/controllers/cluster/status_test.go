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

package cluster

import (
	"errors"
	"strings"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

func TestParseIdentityRecords(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		n          int
		err        string
	}{
		{"empty value", "", 0, ""},
		{"blank", "  \n", 0, ""},
		{"empty array", "[]", 0, ""},
		{"two records, extra fields ignored", `[{"serial":"01","notBefore":"2026-11-01T00:00:00Z","notAfter":"2026-12-01T00:00:00Z","type":"Initial"},` +
			`{"serial":"02","notBefore":"2026-11-20T00:00:00Z","notAfter":"2026-12-20T00:00:00Z","firstSeenTime":null}]`, 2, ""},
		{"not JSON", "{", 0, "not a JSON array"},
		{"object instead of array", `{"serial":"01"}`, 0, "not a JSON array"},
		{"no serial", `[{"notBefore":"2026-11-01T00:00:00Z","notAfter":"2026-12-01T00:00:00Z"}]`, 0, "no serial"},
		{"no validity", `[{"serial":"01"}]`, 0, "no validity period"},
		{"reversed validity", `[{"serial":"01","notBefore":"2026-12-01T00:00:00Z","notAfter":"2026-11-01T00:00:00Z"}]`, 0, "expires before"},
		{"bad time", `[{"serial":"01","notBefore":"yesterday","notAfter":"2026-11-01T00:00:00Z"}]`, 0, "not a JSON array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, err := parseIdentityRecords([]byte(tc.data))
			switch {
			case tc.err == "" && err != nil:
				t.Fatalf("unexpected error %v", err)
			case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
				t.Fatalf("error %v, want %q", err, tc.err)
			case len(rs) != tc.n:
				t.Fatalf("%d records, want %d", len(rs), tc.n)
			}
		})
	}
	// 最近签出的是生效时间最晚的那条，与数组顺序无关。
	rs, _ := parseIdentityRecords([]byte(`[{"serial":"02","notBefore":"2026-11-20T00:00:00Z","notAfter":"2026-12-20T00:00:00Z"},` +
		`{"serial":"01","notBefore":"2026-11-01T00:00:00Z","notAfter":"2026-12-01T00:00:00Z"}]`))
	if r, ok := latestRecord(rs); !ok || r.Serial != "02" {
		t.Fatalf("latestRecord = %+v %v", r, ok)
	}
}

func record(serial string, notBefore time.Time, validity time.Duration) identityRecord {
	return identityRecord{Serial: serial, NotBefore: notBefore, NotAfter: notBefore.Add(validity)}
}

func leaseRenewedAt(t time.Time) *coordinationv1.Lease {
	mt := metav1.NewMicroTime(t)
	return &coordinationv1.Lease{Spec: coordinationv1.LeaseSpec{RenewTime: &mt}}
}

func managedCluster() *clusterv1alpha1.Cluster {
	return &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge", Generation: 3},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: "x"}}
}

// 证书的三个阈值：剩余不足有效期的三分之一为 Expiring，不足两天为 Critical，过期为 Expired（RFC 0002 §4.4）。
func TestCertificateConditions(t *testing.T) {
	const validity = 30 * 24 * time.Hour
	issued := testNow.Add(-validity) // 恰好到期的那张的签发时刻
	for _, tc := range []struct {
		name                string
		notBefore           time.Time
		expiring, expired   metav1.ConditionStatus
		expReason, expdReas string
		phase               clusterv1alpha1.ClusterPhase
	}{
		{"fresh", testNow.Add(-time.Hour), metav1.ConditionFalse, metav1.ConditionFalse, ReasonCertificateValid, ReasonCertificateValid, clusterv1alpha1.ClusterPhaseConnected},
		{"just above a third", issued.Add(validity/3 + time.Minute), metav1.ConditionFalse, metav1.ConditionFalse, ReasonCertificateValid, ReasonCertificateValid, clusterv1alpha1.ClusterPhaseConnected},
		{"below a third", issued.Add(validity/3 - time.Minute), metav1.ConditionTrue, metav1.ConditionFalse, ReasonCertificateExpiring, ReasonCertificateValid, clusterv1alpha1.ClusterPhaseConnected},
		{"below two days", issued.Add(47 * time.Hour), metav1.ConditionTrue, metav1.ConditionFalse, ReasonCertificateCritical, ReasonCertificateValid, clusterv1alpha1.ClusterPhaseConnected},
		{"expired", issued.Add(-time.Second), metav1.ConditionTrue, metav1.ConditionTrue, ReasonCertificateCritical, ReasonCertificateExpired, clusterv1alpha1.ClusterPhaseCertificateExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := managedCluster()
			applyStatus(c, observation{now: testNow, records: []identityRecord{record("ab", tc.notBefore, validity)},
				lease: leaseRenewedAt(testNow.Add(-10 * time.Second))})
			wantCondition(t, c, clusterv1alpha1.ClusterCertificateExpiring, tc.expiring, tc.expReason)
			wantCondition(t, c, clusterv1alpha1.ClusterCertificateExpired, tc.expired, tc.expdReas)
			if c.Status.Phase != tc.phase {
				t.Fatalf("phase %s, want %s", c.Status.Phase, tc.phase)
			}
		})
	}
}

// 阶段按 RFC 0002 §8.2 的优先级取第一个成立的。
func TestPhasePriority(t *testing.T) {
	fresh := []identityRecord{record("ab", testNow.Add(-time.Hour), 30*24*time.Hour)}
	expired := []identityRecord{record("ab", testNow.Add(-31*24*time.Hour), 30*24*time.Hour)}
	live := leaseRenewedAt(testNow.Add(-30 * time.Second))
	stale := leaseRenewedAt(testNow.Add(-91 * time.Second))
	future := leaseRenewedAt(testNow.Add(time.Hour))
	deleting := metav1.NewTime(testNow)
	for _, tc := range []struct {
		name     string
		deleting bool
		o        observation
		want     clusterv1alpha1.ClusterPhase
	}{
		{"nothing yet", false, observation{}, clusterv1alpha1.ClusterPhasePending},
		{"awaiting approval", false, observation{awaitingApproval: true}, clusterv1alpha1.ClusterPhaseEnrolling},
		{"registered, never connected", false, observation{records: fresh}, clusterv1alpha1.ClusterPhaseDisconnected},
		{"registered, stale lease", false, observation{records: fresh, lease: stale}, clusterv1alpha1.ClusterPhaseDisconnected},
		{"connected", false, observation{records: fresh, lease: live}, clusterv1alpha1.ClusterPhaseConnected},
		{"enrolling beats connected", false, observation{records: fresh, lease: live, awaitingApproval: true}, clusterv1alpha1.ClusterPhaseEnrolling},
		{"expired beats enrolling", false, observation{records: expired, lease: live, awaitingApproval: true}, clusterv1alpha1.ClusterPhaseCertificateExpired},
		{"deleting beats everything", true, observation{records: expired, lease: live, awaitingApproval: true}, clusterv1alpha1.ClusterPhaseDeleting},
		{"lease without a certificate is not connected", false, observation{lease: live}, clusterv1alpha1.ClusterPhasePending},
		{"invalid records are not registered", false, observation{lease: live, recordsErr: errors.New("bad")}, clusterv1alpha1.ClusterPhasePending},
		// renewTime 远在将来：不因为它一直显示 Connected。
		{"registered, lease from the future", false, observation{records: fresh, lease: future}, clusterv1alpha1.ClusterPhaseDisconnected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := managedCluster()
			if tc.deleting {
				c.DeletionTimestamp = &deleting
			}
			tc.o.now = testNow
			applyStatus(c, tc.o)
			if c.Status.Phase != tc.want {
				t.Fatalf("phase %s, want %s (conditions %+v)", c.Status.Phase, tc.want, c.Status.Conditions)
			}
			if c.Status.ObservedGeneration != 3 {
				t.Fatalf("observedGeneration %d", c.Status.ObservedGeneration)
			}
		})
	}
}

func TestHeartbeatAndTunnelWindows(t *testing.T) {
	at := func(d time.Duration) *metav1.Time { v := metav1.NewTime(testNow.Add(-d)); return &v }
	for _, tc := range []struct {
		name          string
		lease         *coordinationv1.Lease
		probe         *metav1.Time
		agent, tunnel string
	}{
		{"none", nil, nil, ReasonNeverConnected, ReasonNotReported},
		{"lease without renewTime", &coordinationv1.Lease{}, nil, ReasonNeverConnected, ReasonNotReported},
		{"at the window", leaseRenewedAt(testNow.Add(-HeartbeatWindow)), at(TunnelProbeWindow), ReasonLeaseRenewed, ReasonProbeReceived},
		{"past the window", leaseRenewedAt(testNow.Add(-HeartbeatWindow - time.Second)), at(TunnelProbeWindow + time.Second), ReasonLeaseExpired, ReasonNoRecentProbe},
		// 成员集群的时钟略快：容差之内照常算新鲜。
		{"ahead within the skew", leaseRenewedAt(testNow.Add(ClockSkewTolerance)), at(-ClockSkewTolerance), ReasonLeaseRenewed, ReasonProbeReceived},
		// 远在将来的时刻不算新鲜：否则 agent 写一次就能在停止心跳后一直显示在线。
		{"ahead past the skew", leaseRenewedAt(testNow.Add(ClockSkewTolerance + time.Second)), at(-ClockSkewTolerance - time.Second), ReasonInvalidRenewTime, ReasonInvalidProbeTime},
		{"an hour ahead", leaseRenewedAt(testNow.Add(time.Hour)), at(-time.Hour), ReasonInvalidRenewTime, ReasonInvalidProbeTime},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := managedCluster()
			o := observation{now: testNow, lease: tc.lease}
			if tc.probe != nil {
				o.report = &clusterv1alpha1.ClusterReport{Status: clusterv1alpha1.ClusterReportStatus{
					Tunnel: &clusterv1alpha1.ReportTunnel{LastInboundProbeTime: tc.probe}}}
			}
			applyStatus(c, o)
			agent := meta.FindStatusCondition(c.Status.Conditions, clusterv1alpha1.ClusterAgentConnected)
			if agent.Reason != tc.agent || (agent.Status == metav1.ConditionTrue) != (tc.agent == ReasonLeaseRenewed) {
				t.Fatalf("AgentConnected %+v, want reason %s", agent, tc.agent)
			}
			tunnel := meta.FindStatusCondition(c.Status.Conditions, clusterv1alpha1.ClusterTunnelReachable)
			if tunnel.Reason != tc.tunnel || (tunnel.Status == metav1.ConditionTrue) != (tc.tunnel == ReasonProbeReceived) {
				t.Fatalf("TunnelReachable %+v, want reason %s", tunnel, tc.tunnel)
			}
			// 不可信的 renewTime 不进 status.agent.lastHeartbeatTime。
			hb := c.Status.Agent != nil && c.Status.Agent.LastHeartbeatTime != nil
			if want := tc.lease != nil && tc.lease.Spec.RenewTime != nil && tc.agent != ReasonInvalidRenewTime; hb != want {
				t.Fatalf("lastHeartbeatTime set = %v, want %v", hb, want)
			}
		})
	}
}

// 依据 ClusterReport 的条件：没有上报时为 Unknown；有上报时按表映射。
func TestReportConditions(t *testing.T) {
	full, restricted := clusterv1alpha1.PrivilegeProfileFull, clusterv1alpha1.PrivilegeProfileRestricted
	type want struct {
		typ    string
		status metav1.ConditionStatus
		reason string
	}
	for _, tc := range []struct {
		name   string
		spec   *clusterv1alpha1.AgentSpec
		report *clusterv1alpha1.ClusterReportStatus
		want   []want
	}{
		{"no report", nil, nil, []want{
			{clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionUnknown, ReasonNotReported},
			{clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionUnknown, ReasonNotReported},
			{clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionUnknown, ReasonNotReported},
			{clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionUnknown, ReasonNotReported},
			{clusterv1alpha1.ClusterAboutAPIConflict, metav1.ConditionUnknown, ReasonNotReported},
		}},
		{"healthy", nil, &clusterv1alpha1.ClusterReportStatus{
			Agent:        &clusterv1alpha1.ReportAgent{Contract: 1, PrivilegeProfile: full},
			Capabilities: &clusterv1alpha1.ReportCapabilities{ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{Result: clusterv1alpha1.ProbeAvailable}},
			Delivery:     &clusterv1alpha1.ReportDelivery{},
		}, []want{
			{clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionTrue, clusterv1alpha1.ImpersonationReasonConstrained},
			{clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionFalse, ReasonMatch},
			{clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionFalse, ReasonSupported},
			{clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionFalse, ReasonDelivering},
			{clusterv1alpha1.ClusterAboutAPIConflict, metav1.ConditionFalse, ReasonNoConflict},
		}},
		{"unhealthy", &clusterv1alpha1.AgentSpec{PrivilegeProfile: full}, &clusterv1alpha1.ClusterReportStatus{
			Agent:            &clusterv1alpha1.ReportAgent{Contract: 2, PrivilegeProfile: restricted},
			Capabilities:     &clusterv1alpha1.ReportCapabilities{ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{Result: clusterv1alpha1.ProbeUnavailable}},
			Delivery:         &clusterv1alpha1.ReportDelivery{Paused: true, Reason: "EpochChanged"},
			AboutAPIConflict: true,
		}, []want{
			{clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse, clusterv1alpha1.ImpersonationReasonConstrainedUnavailable},
			{clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionTrue, ReasonMismatch},
			{clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionTrue, ReasonUnsupported},
			{clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionTrue, ReasonPaused},
			{clusterv1alpha1.ClusterAboutAPIConflict, metav1.ConditionTrue, ReasonConflict},
		}},
		{"misconfigured, spec asks Restricted", &clusterv1alpha1.AgentSpec{PrivilegeProfile: restricted}, &clusterv1alpha1.ClusterReportStatus{
			Agent:        &clusterv1alpha1.ReportAgent{PrivilegeProfile: restricted},
			Capabilities: &clusterv1alpha1.ReportCapabilities{ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{Result: clusterv1alpha1.ProbeMisconfigured}},
		}, []want{
			{clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse, clusterv1alpha1.ImpersonationReasonMisconfigured},
			{clusterv1alpha1.ClusterPrivilegeProfileMismatch, metav1.ConditionFalse, ReasonMatch},
			{clusterv1alpha1.ClusterContractUnsupported, metav1.ConditionUnknown, ReasonNotReported},
			{clusterv1alpha1.ClusterDeliveryHeld, metav1.ConditionUnknown, ReasonNotReported},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := managedCluster()
			c.Spec.Agent = tc.spec
			o := observation{now: testNow}
			if tc.report != nil {
				o.report = &clusterv1alpha1.ClusterReport{Status: *tc.report}
			}
			applyStatus(c, o)
			for _, w := range tc.want {
				wantCondition(t, c, w.typ, w.status, w.reason)
			}
		})
	}
}

// Warning 事件只在条件刚变成告警状态时写一次。
func TestTransitions(t *testing.T) {
	c := managedCluster()
	critical := []identityRecord{record("ab", testNow.Add(-29*24*time.Hour), 30*24*time.Hour)}
	o := observation{now: testNow, records: critical,
		report: &clusterv1alpha1.ClusterReport{Status: clusterv1alpha1.ClusterReportStatus{
			Agent: &clusterv1alpha1.ReportAgent{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted}}}}
	reasons := func(ws []warning) string {
		var out []string
		for _, w := range ws {
			out = append(out, w.reason)
		}
		return strings.Join(out, ",")
	}
	if got := reasons(applyStatus(c, o)); got != ReasonCertificateCritical+","+ReasonMismatch {
		t.Fatalf("warnings %v", got)
	}
	if ws := applyStatus(c, o); len(ws) != 0 {
		t.Fatalf("the same state must not warn twice: %v", ws)
	}
	// 冲突出现：只多一条 DuplicateID，其余条件保持上次的值。
	o.conflictWith = []string{"other"}
	if got := reasons(applyStatus(c, o)); got != ReasonDuplicateID {
		t.Fatalf("warnings %v", got)
	}
	wantCondition(t, c, clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonDuplicateID)
	wantCondition(t, c, clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionTrue, ReasonCertificateCritical)
}

func TestStatusEqualIgnoresCoarseTimes(t *testing.T) {
	t0 := metav1.NewTime(testNow)
	t1 := metav1.NewTime(testNow.Add(coarseStatusTime - time.Second))
	t2 := metav1.NewTime(testNow.Add(coarseStatusTime))
	for _, tc := range []struct {
		name  string
		next  metav1.Time
		equal bool
	}{
		{"same", t0, true},
		{"within the window", t1, true},
		{"at the window", t2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := &clusterv1alpha1.ClusterStatus{LastProbeTime: t0.DeepCopy(), Agent: &clusterv1alpha1.ClusterAgentStatus{LastHeartbeatTime: t0.DeepCopy()}}
			next := &clusterv1alpha1.ClusterStatus{LastProbeTime: tc.next.DeepCopy(), Agent: &clusterv1alpha1.ClusterAgentStatus{LastHeartbeatTime: tc.next.DeepCopy()}}
			if got := statusEqual(prev, next); got != tc.equal {
				t.Fatalf("statusEqual = %v, want %v", got, tc.equal)
			}
		})
	}
	prev := &clusterv1alpha1.ClusterStatus{LastProbeTime: t0.DeepCopy(), Phase: clusterv1alpha1.ClusterPhasePending}
	next := &clusterv1alpha1.ClusterStatus{LastProbeTime: t1.DeepCopy(), Phase: clusterv1alpha1.ClusterPhaseConnected}
	if statusEqual(prev, next) {
		t.Fatal("a phase change must be written")
	}
	if !next.LastProbeTime.Equal(&t0) {
		t.Fatal("when written, the coarse time keeps the previous value")
	}
}
