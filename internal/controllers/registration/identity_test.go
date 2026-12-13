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

package registration

import (
	"encoding/json"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/pki"
)

func rec(serial, enrollment string, issued time.Time, seen bool) identityRecord {
	r := identityRecord{
		Serial: serial, Enrollment: enrollment, PublicKeyPEM: "pem-" + serial,
		NotBefore: issued.Add(-5 * time.Minute), NotAfter: issued.Add(30 * 24 * time.Hour), IssuedAt: issued,
		Type: clusterv1alpha1.EnrollmentRenewal,
	}
	if seen {
		t := issued.Add(time.Minute)
		r.FirstSeenTime = &t
	}
	return r
}

func TestParseRecords(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, empty := range []string{"", "  ", "[]", "null"} {
		rs, err := parseRecords([]byte(empty))
		if err != nil || len(rs) != 0 {
			t.Errorf("parseRecords(%q) = %v, %v", empty, rs, err)
		}
	}
	// 数组的顺序不可信：按签发时刻排序，最后一条是最新的。
	data, _ := json.Marshal([]identityRecord{rec("b", "e2", t0.Add(time.Hour), false), rec("a", "e1", t0, true)})
	rs, err := parseRecords(data)
	if err != nil {
		t.Fatal(err)
	}
	if rs[0].Serial != "a" || rs[1].Serial != "b" {
		t.Fatalf("records not sorted by issuedAt: %+v", rs)
	}
	for name, bad := range map[string]identityRecord{
		"no serial":     func() identityRecord { r := rec("a", "e", t0, false); r.Serial = ""; return r }(),
		"no enrollment": func() identityRecord { r := rec("a", "e", t0, false); r.Enrollment = ""; return r }(),
		"no key":        func() identityRecord { r := rec("a", "e", t0, false); r.PublicKeyPEM = ""; return r }(),
		"inverted":      func() identityRecord { r := rec("a", "e", t0, false); r.NotAfter = r.NotBefore; return r }(),
	} {
		data, _ := json.Marshal([]identityRecord{bad})
		if _, err := parseRecords(data); err == nil {
			t.Errorf("%s: parseRecords succeeded", name)
		}
	}
	if _, err := parseRecords([]byte(`{"serial":"a"}`)); err == nil {
		t.Error("parseRecords accepted an object")
	}
}

func TestUpsertKeepsLatestTwo(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	id := &identity{}
	id.upsert(rec("1", "e1", t0, true))
	id.upsert(rec("2", "e2", t0.Add(time.Hour), true))
	id.upsert(rec("3", "e3", t0.Add(2*time.Hour), false))
	if len(id.records) != 2 || id.records[0].Serial != "2" || id.records[1].Serial != "3" {
		t.Fatalf("records = %+v, want serials 2 and 3", id.records)
	}
	// 同一个 Enrollment 重签（上次的 status 没写成）：替换，不追加。
	id.upsert(rec("3b", "e3", t0.Add(3*time.Hour), false))
	if len(id.records) != 2 || id.records[0].Serial != "2" || id.records[1].Serial != "3b" {
		t.Fatalf("records = %+v, want serials 2 and 3b", id.records)
	}
	if last, ok := id.latest(); !ok || last.Serial != "3b" {
		t.Fatalf("latest = %+v", last)
	}
}

func TestRenewalCandidates(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	serials := func(rs []identityRecord) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Serial)
		}
		return out
	}
	for name, tc := range map[string]struct {
		records []identityRecord
		want    []string
	}{
		"none":                      {nil, nil},
		"one unseen":                {[]identityRecord{rec("1", "e1", t0, false)}, []string{"1"}},
		"last seen":                 {[]identityRecord{rec("1", "e1", t0, true), rec("2", "e2", t0.Add(time.Hour), true)}, []string{"2"}},
		"last never seen":           {[]identityRecord{rec("1", "e1", t0, true), rec("2", "e2", t0.Add(time.Hour), false)}, []string{"2", "1"}},
		"previous seen state moot":  {[]identityRecord{rec("1", "e1", t0, false), rec("2", "e2", t0.Add(time.Hour), false)}, []string{"2", "1"}},
		"previous unseen last seen": {[]identityRecord{rec("1", "e1", t0, false), rec("2", "e2", t0.Add(time.Hour), true)}, []string{"2"}},
	} {
		id := &identity{records: tc.records}
		got := serials(id.renewalCandidates())
		if len(got) != len(tc.want) {
			t.Errorf("%s: candidates %v, want %v", name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: candidates %v, want %v", name, got, tc.want)
			}
		}
	}
}

func TestRevoked(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	id := &identity{records: []identityRecord{rec("1", "e1", t0, true)}}
	if id.revoked(c) {
		t.Fatal("revoked without certificatesNotBefore")
	}
	c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: t0.Add(time.Hour)}
	if !id.revoked(c) {
		t.Fatal("certificatesNotBefore after the last certificate does not revoke")
	}
	c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: t0.Add(-time.Hour)}
	if id.revoked(c) {
		t.Fatal("certificatesNotBefore before the last certificate revokes")
	}
	if (&identity{}).revoked(c) {
		t.Fatal("a cluster without certificates is revoked")
	}
}

// syncIssued 按 Enrollment 的 status 改正记录：两个副本各签一张时记录与 agent 拿到的证书一致；补抄首次见到的时刻；
// 被挤掉的记录不补回。
func TestSyncIssued(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	key := newKey(t)
	winner, err := issueAgentCertificate(p.agent, &key.PublicKey, c, pki.DefaultAgentValidity, now)
	if err != nil {
		t.Fatal(err)
	}
	loser, err := issueAgentCertificate(p.agent, &key.PublicKey, c, pki.DefaultAgentValidity, now)
	if err != nil {
		t.Fatal(err)
	}
	e := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Name: "prod-2-initial-0123456789"},
		Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentInitial}}
	id := &identity{}
	id.upsert(newRecord(e, loser, now))
	if !id.syncIssued(e, winner) {
		t.Fatal("syncIssued reported no change")
	}
	if id.records[0].Serial != serialHex(winner) {
		t.Fatalf("record serial %s, want the winner %s", id.records[0].Serial, serialHex(winner))
	}
	if id.syncIssued(e, winner) {
		t.Fatal("second syncIssued changed the record again")
	}
	seen := metav1.NewTime(now.Add(time.Minute))
	e.Status.FirstSeenTime = &seen
	if !id.syncIssued(e, winner) || id.records[0].FirstSeenTime == nil || !id.records[0].FirstSeenTime.Equal(seen.Time) {
		t.Fatalf("firstSeenTime not copied: %+v", id.records[0])
	}
	other := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Name: "displaced"}}
	if id.syncIssued(other, winner) || len(id.records) != 1 {
		t.Fatal("syncIssued added a record for an enrollment that has none")
	}
}

func TestAgentValidity(t *testing.T) {
	day := 24 * time.Hour
	withValidity := func(d time.Duration) *clusterv1alpha1.Cluster {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		c.Spec.Agent.CertificateValidity = &metav1.Duration{Duration: d}
		return c
	}
	for name, tc := range map[string]struct {
		platform time.Duration
		c        *clusterv1alpha1.Cluster
		want     time.Duration
	}{
		"platform default":       {30 * day, testCluster(clusterv1alpha1.ApprovalAutomatic), 30 * day},
		"cluster shortens":       {30 * day, withValidity(7 * day), 7 * day},
		"cluster cannot extend":  {30 * day, withValidity(90 * day), 30 * day},
		"platform above maximum": {120 * day, testCluster(clusterv1alpha1.ApprovalAutomatic), 90 * day},
		"platform below minimum": {day, testCluster(clusterv1alpha1.ApprovalAutomatic), 7 * day},
		"cluster below minimum":  {30 * day, withValidity(time.Hour), 7 * day},
		"no agent spec":          {14 * day, &clusterv1alpha1.Cluster{}, 14 * day},
	} {
		if got := agentValidity(tc.platform, tc.c); got != tc.want {
			t.Errorf("%s: agentValidity = %s, want %s", name, got, tc.want)
		}
	}
}

// 签发模板：URI 与有效期；吊销之后重签的证书生效时间不早于 certificatesNotBefore（向上取整到秒）。
func TestIssueAgentCertificate(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	key := newKey(t)
	leaf, err := issueAgentCertificate(p.agent, &key.PublicKey, c, 7*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.URIs) != 1 || leaf.URIs[0].String() != agentURI {
		t.Fatalf("URIs = %v", leaf.URIs)
	}
	if !leaf.NotBefore.Equal(now.Add(-pki.ClockSkew)) || !leaf.NotAfter.Equal(now.Add(7*24*time.Hour)) {
		t.Fatalf("validity %s – %s", leaf.NotBefore, leaf.NotAfter)
	}
	cnb := now.Add(-time.Minute).Add(300 * time.Millisecond)
	c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: cnb}
	leaf, err = issueAgentCertificate(p.agent, &key.PublicKey, c, 7*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.NotBefore.Before(cnb) || leaf.NotBefore.After(cnb.Add(time.Second)) {
		t.Fatalf("NotBefore %s is not clamped to certificatesNotBefore %s", leaf.NotBefore, cnb)
	}
	chain := certificateChainPEM(leaf, p.agent)
	got, err := leafFromChain(chain)
	if err != nil || !got.Equal(leaf) {
		t.Fatalf("leafFromChain = %v, %v", got, err)
	}
}
