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

package token

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

func testCluster() *clusterv1alpha1.Cluster {
	return &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-2", UID: types.UID("0f9e8d7c-0000-4000-8000-000000000001")},
		Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: "4d1a3c2b-6f5e-4a7b-8c9d-0e1f2a3b4c5d"},
	}
}

func testRecord(t *testing.T) (Token, Record) {
	t.Helper()
	tok, err := New(KindJoin, "prod-2")
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Date(2026, 12, 12, 8, 0, 0, 123456789, time.UTC)
	return tok, NewRecord(tok, testCluster(), "alice", issued, DefaultTTL)
}

func TestRecordSecretRoundTrip(t *testing.T) {
	tok, rec := testRecord(t)
	s, err := rec.Secret()
	if err != nil {
		t.Fatal(err)
	}
	if s.Namespace != names.RegistrationNamespace || s.Name != "jt-"+tok.ID || s.Type != SecretType {
		t.Fatalf("Secret() = %s/%s type %s", s.Namespace, s.Name, s.Type)
	}
	if s.Labels[LabelKind] != "join" || s.Labels[clusterv1alpha1.LabelClusterName] != "prod-2" {
		t.Fatalf("labels = %v", s.Labels)
	}
	// 网关建的 Secret 不带注解：消费与失败计数只由控制器写（准入策略 matr-registration-secrets）。
	if len(s.Annotations) != 0 {
		t.Fatalf("annotations = %v, want none", s.Annotations)
	}
	if string(s.Data[KeySecretHash]) != tok.Hash() {
		t.Fatal("data.secretHash is not the token hash")
	}
	for _, v := range s.Data {
		if strings.Contains(string(v), tok.secret) {
			t.Fatal("the secret holds the token plaintext")
		}
	}
	if !IsTokenSecret(s) {
		t.Fatal("IsTokenSecret is false for a token secret")
	}
	got, err := RecordFromSecret(s)
	if err != nil {
		t.Fatal(err)
	}
	// 纳秒精度往返：同一秒里签出的两枚令牌也分得出先后。
	if got != rec {
		t.Fatalf("RecordFromSecret = %+v, want %+v", got, rec)
	}
	if !got.ExpiresAt.Equal(rec.IssuedAt.Add(24 * time.Hour)) {
		t.Fatalf("expiresAt = %s", got.ExpiresAt)
	}
}

func TestRecordFromSecretRejects(t *testing.T) {
	_, rec := testRecord(t)
	base, err := rec.Secret()
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*corev1.Secret){
		"type":                 func(s *corev1.Secret) { s.Type = corev1.SecretTypeOpaque },
		"host type":            func(s *corev1.Secret) { s.Type = "matrspace.com/host-enrollment-token" },
		"name prefix":          func(s *corev1.Secret) { s.Name = "ht-" + rec.ID },
		"name id":              func(s *corev1.Secret) { s.Name = "jt-NOTANID" },
		"kind label":           func(s *corev1.Secret) { s.Labels[LabelKind] = "host" },
		"no kind label":        func(s *corev1.Secret) { delete(s.Labels, LabelKind) },
		"cluster label":        func(s *corev1.Secret) { s.Labels[LabelCluster] = "other" },
		"cluster data":         func(s *corev1.Secret) { s.Data[KeyCluster] = []byte("other") },
		"bad cluster":          func(s *corev1.Secret) { s.Data[KeyCluster] = []byte("Bad"); s.Labels[LabelCluster] = "Bad" },
		"no uid":               func(s *corev1.Secret) { delete(s.Data, KeyClusterUID) },
		"no cluster id":        func(s *corev1.Secret) { delete(s.Data, KeyClusterID) },
		"bad hash":             func(s *corev1.Secret) { s.Data[KeySecretHash] = []byte("sha256:xyz") },
		"plaintext as hash":    func(s *corev1.Secret) { s.Data[KeySecretHash] = []byte(validSecret) },
		"bad expiry":           func(s *corev1.Secret) { s.Data[KeyExpiresAt] = []byte("tomorrow") },
		"no issued":            func(s *corev1.Secret) { delete(s.Data, KeyIssuedAt) },
		"expiry before issued": func(s *corev1.Secret) { s.Data[KeyExpiresAt] = []byte("2026-01-01T00:00:00Z") },
	} {
		s := base.DeepCopy()
		mutate(s)
		if _, err := RecordFromSecret(s); err == nil {
			t.Errorf("%s: RecordFromSecret succeeded", name)
		}
	}
	// 网关可以只写到秒（RFC 3339 不带小数）。
	s := base.DeepCopy()
	s.Data[KeyIssuedAt] = []byte("2026-12-12T08:00:00Z")
	s.Data[KeyExpiresAt] = []byte("2026-12-13T08:00:00Z")
	if _, err := RecordFromSecret(s); err != nil {
		t.Errorf("second-precision timestamps: %v", err)
	}
}

func TestRecordSecretValidates(t *testing.T) {
	_, rec := testRecord(t)
	bad := rec
	bad.SecretHash = "plain"
	if _, err := bad.Secret(); err == nil {
		t.Fatal("Secret() accepted a record without a hash")
	}
	bad = rec
	bad.ExpiresAt = bad.IssuedAt
	if _, err := bad.Secret(); err == nil {
		t.Fatal("Secret() accepted a zero TTL")
	}
}

func TestAnnotations(t *testing.T) {
	s := &corev1.Secret{}
	if ConsumedBy(s) != "" || ConsumedByKey(s) != "" {
		t.Fatal("ConsumedBy or ConsumedByKey of a fresh secret is not empty")
	}
	if n, err := Failures(s); n != 0 || err != nil {
		t.Fatalf("Failures of a fresh secret = %d, %v", n, err)
	}
	s.Annotations = map[string]string{AnnotationConsumedBy: "req", AnnotationConsumedByKey: "sha256:ab", AnnotationFailures: "3"}
	if ConsumedBy(s) != "req" || ConsumedByKey(s) != "sha256:ab" {
		t.Fatal("ConsumedBy or ConsumedByKey")
	}
	if n, err := Failures(s); n != 3 || err != nil {
		t.Fatalf("Failures = %d, %v", n, err)
	}
	for _, v := range []string{"-1", "x", "", "1.5"} {
		s.Annotations[AnnotationFailures] = v
		if _, err := Failures(s); err == nil {
			t.Errorf("Failures(%q) succeeded", v)
		}
	}
}

// 消费记录的其余几项与结果（检查点 1 的复核 S2、S5）：结果写坏了往拒绝的一边猜；上报事实的摘要只随内容变。
func TestConsumptionAnnotations(t *testing.T) {
	s := &corev1.Secret{}
	if ConsumedByUID(s) != "" || ConsumedReported(s) != "" || ConsumedApproval(s) != "" || OutcomeOf(s) != "" {
		t.Fatal("the consumption record of a fresh secret is not empty")
	}
	s.Annotations = map[string]string{
		AnnotationConsumedByUID: "uid-1", AnnotationConsumedReported: "sha256:cd",
		AnnotationConsumedApproval: string(clusterv1alpha1.ApprovalManual), AnnotationOutcome: "Issued",
	}
	if ConsumedByUID(s) != "uid-1" || ConsumedReported(s) != "sha256:cd" || ConsumedApproval(s) != clusterv1alpha1.ApprovalManual {
		t.Fatal("ConsumedByUID, ConsumedReported or ConsumedApproval")
	}
	for v, want := range map[string]Outcome{"Issued": OutcomeIssued, "Denied": OutcomeDenied, "": "", "issued": OutcomeDenied, "x": OutcomeDenied} {
		s.Annotations[AnnotationOutcome] = v
		if got := OutcomeOf(s); got != want {
			t.Errorf("OutcomeOf(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestReportedDigest(t *testing.T) {
	facts := &clusterv1alpha1.EnrollmentFacts{KubeSystemUID: "11111111-2222-4333-8444-555555555555", Nodes: 3,
		PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull, SourceAddress: "192.0.2.10"}
	d := ReportedDigest(facts)
	if !ValidHash(d) {
		t.Fatalf("ReportedDigest = %q, want sha256:<64 hex digits>", d)
	}
	if ReportedDigest(facts.DeepCopy()) != d {
		t.Fatal("the digest of equal facts differs")
	}
	if ReportedDigest(nil) == d || !ValidHash(ReportedDigest(nil)) {
		t.Fatal("the digest of no facts")
	}
	for name, mut := range map[string]func(*clusterv1alpha1.EnrollmentFacts){
		"kube-system UID": func(f *clusterv1alpha1.EnrollmentFacts) { f.KubeSystemUID = "99999999-0000-4000-8000-000000000000" },
		"profile":         func(f *clusterv1alpha1.EnrollmentFacts) { f.PrivilegeProfile = "" },
		"nodes":           func(f *clusterv1alpha1.EnrollmentFacts) { f.Nodes = 4 },
		"source address":  func(f *clusterv1alpha1.EnrollmentFacts) { f.SourceAddress = "192.0.2.11" },
	} {
		changed := facts.DeepCopy()
		mut(changed)
		if ReportedDigest(changed) == d {
			t.Errorf("changing the %s does not change the digest", name)
		}
	}
}

func TestNewer(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	created := metav1.NewTime(t0)
	later := metav1.NewTime(t0.Add(time.Second))
	a := Record{ID: "aaaaaaaaaa", IssuedAt: t0}
	b := Record{ID: "bbbbbbbbbb", IssuedAt: t0.Add(time.Nanosecond)}
	if !Newer(b, created, a, created) || Newer(a, created, b, created) {
		t.Error("issuedAt decides first")
	}
	b.IssuedAt = t0
	if !Newer(b, later, a, created) || Newer(a, created, b, later) {
		t.Error("creation time decides on equal issuedAt")
	}
	if !Newer(b, created, a, created) || Newer(a, created, b, created) {
		t.Error("the id breaks the remaining tie")
	}
	if Newer(a, created, a, created) {
		t.Error("a record is not newer than itself")
	}
}
