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
	"bytes"
	"crypto/ecdsa"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
)

// 检查点 1 的复核里注册控制器的几项（S1、S2、S3、S5 的控制器一侧）的回归测试。复核者的概念验证测试原样移植在这里，
// 断言从“复现了漏洞”改为“漏洞不再出现”。

// revoke 把集群的 certificatesNotBefore 设为 at，返回写回之后的 Cluster。
func (f *fixture) revoke(at time.Time) *clusterv1alpha1.Cluster {
	f.t.Helper()
	f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: at} })
	var cur clusterv1alpha1.Cluster
	if err := f.c.Get(f.ctx, client.ObjectKey{Name: testClusterName}, &cur); err != nil {
		f.t.Fatal(err)
	}
	return &cur
}

// collect 让 e 过了保留期之后被回收。
func (f *fixture) collect(e *clusterv1alpha1.Enrollment) {
	f.t.Helper()
	f.now = f.now.Add(EnrollmentRetention + time.Second)
	if got := f.reconcile(e); got != nil {
		f.t.Fatalf("enrollment %s was not collected: %s/%s", got.Name, got.Status.Phase, got.Status.Reason)
	}
}

// recordsWithKey 返回身份记录里公钥是 key 的条数。
func (f *fixture) recordsWithKey(key *ecdsa.PrivateKey) int {
	f.t.Helper()
	e := tokenEnrollment(f.t, token.Token{Kind: token.KindJoin, Cluster: testClusterName, ID: "aaaaaaaaaa"}, clusterv1alpha1.EnrollmentInitial, requestID(0), key, "")
	fp := requestKeyFingerprint(e)
	n := 0
	for _, r := range f.identity().records {
		if r.PublicKeySHA256 == fp {
			n++
		}
	}
	return n
}

// S1 第一种：令牌 T 被（请求 R、私钥 K1）消费并签发；K1、R、T 一起泄漏，平台管理员吊销并让集群凭新令牌重新入网。
// 消费它的 Enrollment 被回收之后，拿着泄漏材料的人按同一个确定的名字重建请求：以前 checkToken 在核对吊销时刻之前就
// 以“已被本请求消费”放行，K1 拿到一张生效时间被夹到 certificatesNotBefore 之后、网关拦不住的新证书。
func TestRevokedConsumedTokenCannotBeReplayed(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), 7*24*time.Hour)
	k1 := newKey(t)
	e1 := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k1, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e1)
	verifyIssued(t, f, f.reconcile(e1), k1)

	f.now = f.now.Add(2 * time.Hour)
	revokedAt := f.now
	cur := f.revoke(revokedAt)
	f.now = f.now.Add(time.Minute)
	f.collect(e1)

	t2, s2 := issueToken(t, token.KindJoin, cur, f.now, token.DefaultTTL)
	f.create(s2)
	k3 := newKey(t)
	e3 := tokenEnrollment(t, t2, clusterv1alpha1.EnrollmentInitial, requestID(3), k3, clusterv1alpha1.PrivilegeProfileFull)
	f.create(e3)
	expectPhase(t, f.reconcile(e3), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonClusterRevoked)
	f.setDecision(e3, clusterv1alpha1.DecisionApproved)
	verifyIssued(t, f, f.reconcile(e3), k3)

	f.now = f.now.Add(time.Hour)
	before := f.identity().secret.Data[clusterv1alpha1.AgentIdentityRecordsKey]
	replay := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k1, clusterv1alpha1.PrivilegeProfileFull)
	f.create(replay)
	got := f.reconcile(replay)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
	if got.Spec.Decision == clusterv1alpha1.DecisionApproved || got.Status.Certificate != "" {
		t.Fatal("the replay was approved or carries a certificate")
	}
	if after := f.identity().secret.Data[clusterv1alpha1.AgentIdentityRecordsKey]; !bytes.Equal(before, after) {
		t.Fatalf("the replay rewrote the identity records:\nbefore %s\nafter  %s", before, after)
	}
	if last, _ := f.identity().latest(); last.Enrollment != e3.Name {
		t.Fatalf("the latest identity record is %s, want the re-enrollment %s", last.Enrollment, e3.Name)
	}
}

// S1 的变体（复核者的反驳尝试）：吊销之后先重放、等合法的恢复之后再处理一次。重放一开始就被拒，之后也不会被签发。
func TestReplayDuringRevocationStaysDenied(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now, token.DefaultTTL)
	k1 := newKey(t)
	e1 := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k1, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e1)
	verifyIssued(t, f, f.reconcile(e1), k1)
	f.now = f.now.Add(2 * time.Hour)
	cur := f.revoke(f.now)
	f.now = f.now.Add(time.Minute)
	f.collect(e1)

	replay := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k1, clusterv1alpha1.PrivilegeProfileFull)
	f.create(replay)
	expectPhase(t, f.reconcile(replay), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)

	rt, rs := issueToken(t, token.KindRecovery, cur, f.now, token.DefaultTTL)
	f.create(rs)
	k3 := newKey(t)
	e3 := tokenEnrollment(t, rt, clusterv1alpha1.EnrollmentRecovery, requestID(3), k3, clusterv1alpha1.PrivilegeProfileFull)
	f.create(e3)
	expectPhase(t, f.reconcile(e3), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonClusterRevoked)
	f.setDecision(e3, clusterv1alpha1.DecisionApproved)
	verifyIssued(t, f, f.reconcile(e3), k3)

	f.now = f.now.Add(10 * time.Minute)
	before := f.identity().secret.Data[clusterv1alpha1.AgentIdentityRecordsKey]
	if got := f.reconcile(replay); got != nil && got.Status.Phase == clusterv1alpha1.EnrollmentPhaseIssued {
		t.Fatal("the replay was issued after the recovery")
	}
	if after := f.identity().secret.Data[clusterv1alpha1.AgentIdentityRecordsKey]; !bytes.Equal(before, after) {
		t.Fatalf("the replay rewrote the identity records:\nbefore %s\nafter  %s", before, after)
	}
}

// S1 第二种：令牌控制器对已消费、签发早于吊销时刻的令牌，消费它的 Enrollment 完结或被回收即删除，不等到期。
func TestConsumedTokenIssuedBeforeRevocationIsDeleted(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), 7*24*time.Hour)
	k1 := newKey(t)
	e1 := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k1, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e1)
	verifyIssued(t, f, f.reconcile(e1), k1)
	f.now = f.now.Add(2 * time.Hour)
	f.revoke(f.now)
	f.now = f.now.Add(time.Minute)
	f.collect(e1)

	tr := &TokenReconciler{Client: f.c, Tokens: f.c, APIReader: f.c, Now: func() time.Time { return f.now }}
	if _, err := tr.Reconcile(f.ctx, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: names.RegistrationNamespace, Name: tok.SecretName()}}); err != nil {
		t.Fatal(err)
	}
	if f.tokenSecret(tok) != nil {
		t.Fatalf("a consumed token issued before the revocation survives until it expires (%s)", f.now.Add(7*24*time.Hour))
	}
}

// S1 第三种：Automatic 下吊销之前已经批准、只是在等 agent 中间 CA 的请求，吊销之后不签发（以前 spec.decision 已是
// Approved，跳过了“吊销之后人工批准”）。这次拒绝发生在消费之后：结果记在令牌上，保留 1 小时。
func TestApprovedBeforeRevocationIsNotIssued(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	enroll(t, f, c, 1)
	if err := f.c.Delete(f.ctx, caSecret(t, f.pki.agent)); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	tok, ts := issueToken(t, token.KindJoin, c, f.now, token.DefaultTTL)
	k := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(2), k, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseApproved, ReasonAgentCAUnavailable)
	f.now = f.now.Add(time.Hour)
	f.revoke(f.now)
	f.now = f.now.Add(time.Minute)
	f.create(caSecret(t, f.pki.agent))

	got := f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonCertificateRevoked)
	if f.recordsWithKey(k) != 0 {
		t.Fatal("the request made before the revocation left an identity record")
	}
	if s := f.tokenSecret(tok); token.OutcomeOf(s) != token.OutcomeDenied {
		t.Fatalf("token outcome %q, want Denied", token.OutcomeOf(s))
	}
	f.now = f.now.Add(UnauthenticatedDenialRetention + time.Second)
	if f.reconcile(e) == nil {
		t.Fatal("a denial after consumption was collected with the short retention")
	}
}

// S1 第三种的另一条路：网关副本的时钟快了，令牌的 issuedAt 晚于吊销时刻，令牌的核对挡不住；请求的
// creationTimestamp（apiserver 写）早于吊销时刻，照样拒绝。
func TestRequestMadeBeforeRevocationWithSkewedTokenClock(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	enroll(t, f, c, 1)
	f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Registration.Approval = clusterv1alpha1.ApprovalManual })
	f.now = f.now.Add(time.Hour)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(10*time.Minute), token.DefaultTTL) // 快 10 分钟的网关副本
	k := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(2), k, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	f.now = f.now.Add(5 * time.Minute)
	f.revoke(f.now)
	f.setDecision(e, clusterv1alpha1.DecisionApproved)
	f.now = f.now.Add(time.Minute)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonCertificateRevoked)
	if f.recordsWithKey(k) != 0 {
		t.Fatal("the request made before the revocation was issued")
	}
}

// 崩溃重试（RFC 0002 §4.2 第 5–10 步之后的说明）在吊销之后同样不成立：吊销之后要凭新令牌重新入网。
func TestCrashRetryAcrossRevocationIsDenied(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	verifyIssued(t, f, f.reconcile(e), key)
	f.collect(e)
	f.revoke(f.now)
	f.now = f.now.Add(time.Minute)
	retry := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(retry)
	expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
}

// 消费记录的各项在同一次更新里写入：请求 ID、公钥、Enrollment 的 UID、上报事实的摘要、当时的批准方式；签发之前
// 把结果 Issued 写在令牌上（S2、S5）。
func TestConsumptionRecord(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	got := f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	s := f.tokenSecret(tok)
	for k, want := range map[string]string{
		token.AnnotationConsumedBy:       requestID(1),
		token.AnnotationConsumedByKey:    requestKeyFingerprint(e),
		token.AnnotationConsumedByUID:    string(got.UID),
		token.AnnotationConsumedReported: token.ReportedDigest(e.Spec.Reported),
		token.AnnotationConsumedApproval: string(clusterv1alpha1.ApprovalManual),
	} {
		if s.Annotations[k] != want {
			t.Errorf("annotation %s = %q, want %q", k, s.Annotations[k], want)
		}
	}
	if token.OutcomeOf(s) != "" {
		t.Fatalf("outcome %q before the request completed", token.OutcomeOf(s))
	}
	f.setDecision(e, clusterv1alpha1.DecisionApproved)
	verifyIssued(t, f, f.reconcile(e), key)
	if s := f.tokenSecret(tok); token.OutcomeOf(s) != token.OutcomeIssued || token.ConsumedByUID(s) != string(got.UID) {
		t.Fatalf("after issuance: outcome %q, consumer %q", token.OutcomeOf(s), token.ConsumedByUID(s))
	}
}

// 拒绝先记在令牌上、再写 Enrollment 的终态 status；status 没写成、导致拒绝的条件随后又变了（这里用管理员之后写的
// Approved 模拟“条件不再拒绝”）时照旧拒绝，不签发。
func TestRecordedDenialIsFinal(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	s := f.tokenSecret(tok)
	s.Annotations[token.AnnotationOutcome] = string(token.OutcomeDenied)
	if err := f.c.Update(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	f.setDecision(e, clusterv1alpha1.DecisionApproved)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	if f.recordsWithKey(key) != 0 {
		t.Fatal("a request whose denial was recorded on the token was issued")
	}
}

// S2：Automatic 下拿着泄漏令牌的第一次请求因 kube-system UID 不同停在待批准，平台管理员拒绝；回收之后，同一令牌、
// 请求 ID 与私钥、改报记录里的 UID 重建请求。以前重建的对象从 decision Pending 起步、自动批准并签发；现在令牌上
// 记着这次消费以 Denied 告终，重建的请求一律 TokenAlreadyUsed。S3：待批准的说明里没有记录里的 UID。
func TestAdministratorDenialIsFinal(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	enroll(t, f, c, 1)
	f.now = f.now.Add(time.Hour)
	tok, ts := issueToken(t, token.KindRecovery, c, f.now, token.DefaultTTL)
	f.create(ts)
	attacker := newKey(t)
	const wrongUID = "99999999-0000-4000-8000-000000000000"
	first := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(9), attacker, clusterv1alpha1.PrivilegeProfileFull)
	first.Spec.Reported.KubeSystemUID = wrongUID
	f.create(first)
	got := f.reconcile(first)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonKubeSystemUIDChanged)
	if strings.Contains(got.Status.Message, testKubeSystem) || strings.Contains(got.Status.Message, wrongUID) {
		t.Fatalf("the hold message returned to the requester carries a kube-system UID: %q", got.Status.Message)
	}
	expectEventWith(t, f, EventKubeSystemUIDChanged, testKubeSystem, wrongUID)

	f.setDecision(first, clusterv1alpha1.DecisionDenied)
	expectPhase(t, f.reconcile(first), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonRejected)
	if s := f.tokenSecret(tok); token.OutcomeOf(s) != token.OutcomeDenied || token.ConsumedByUID(s) != string(got.UID) {
		t.Fatalf("after the denial: outcome %q, consumer %q", token.OutcomeOf(s), token.ConsumedByUID(s))
	}
	f.collect(first)

	second := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(9), attacker, clusterv1alpha1.PrivilegeProfileFull)
	second.Spec.Reported.KubeSystemUID = testKubeSystem
	f.create(second)
	got = f.reconcile(second)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	if got.Spec.Decision == clusterv1alpha1.DecisionApproved || f.recordsWithKey(attacker) != 0 {
		t.Fatal("the re-created request was approved or issued for the attacker's key")
	}
	expectEvent(t, f.events, EventTokenReplayed)
}

// S2 与 S3 在自建集群上：第一次报错 UID 被拒（说明里没有经连接 (1) 读到的真实 UID），回收之后带着真实 UID 重建也
// 不再受理。以前拒绝说明里写着真实 UID，重建的请求过了核对就被自动批准（自建集群固定 Automatic）。
func TestSelfBuiltUIDMismatchIsFinal(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	c.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
	f := newFixture(t, c)
	f.r.KubeSystemUIDs = staticUID(testKubeSystem)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Minute), token.DefaultTTL)
	f.create(ts)
	attacker := newKey(t)
	const wrongUID = "99999999-0000-4000-8000-000000000000"
	first := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(7), attacker, clusterv1alpha1.PrivilegeProfileFull)
	first.Spec.Reported.KubeSystemUID = wrongUID
	f.create(first)
	got := f.reconcile(first)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonKubeSystemUIDMismatch)
	if strings.Contains(got.Status.Message, testKubeSystem) || strings.Contains(got.Status.Message, wrongUID) {
		t.Fatalf("the denial message returned to the requester carries a kube-system UID: %q", got.Status.Message)
	}
	expectEventWith(t, f, EventKubeSystemUIDMismatch, testKubeSystem, wrongUID)
	f.collect(first)

	second := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(7), attacker, clusterv1alpha1.PrivilegeProfileFull)
	f.create(second)
	expectPhase(t, f.reconcile(second), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	if f.recordsWithKey(attacker) != 0 {
		t.Fatal("the attacker's key was issued after learning the UID")
	}
}

// S3：Manual 下的合并说明同样不带 UID。
func TestManualHoldMessageCarriesNoKubeSystemUID(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	enroll(t, f, c, 1) // 先入网一次记下 UID，再改成 Manual
	f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Registration.Approval = clusterv1alpha1.ApprovalManual })
	tok, ts := issueToken(t, token.KindRecovery, c, f.now, token.DefaultTTL)
	const wrongUID = "99999999-0000-4000-8000-000000000000"
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(2), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	e.Spec.Reported.KubeSystemUID = wrongUID
	f.create(ts, e)
	got := f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	if !strings.Contains(got.Status.Message, "kube-system UID differs") {
		t.Fatalf("the message %q does not say that the kube-system UID differs", got.Status.Message)
	}
	if strings.Contains(got.Status.Message, testKubeSystem) || strings.Contains(got.Status.Message, wrongUID) {
		t.Fatalf("the hold message carries a kube-system UID: %q", got.Status.Message)
	}
}

// expectEventWith 等一条原因为 reason、内容含全部 values 的事件（具体的值只写进事件，给平台管理员看）。
func expectEventWith(t *testing.T, f *fixture, reason string, values ...string) {
	t.Helper()
	for {
		select {
		case ev := <-f.events.Events:
			if !strings.Contains(ev, " "+reason+" ") {
				continue
			}
			for _, v := range values {
				if !strings.Contains(ev, v) {
					t.Fatalf("event %q lacks %q", ev, v)
				}
			}
			return
		default:
			t.Fatalf("no %s event", reason)
		}
	}
}

// 回收之后按同一个名字重建的请求（S2）：只在原请求已签发、令牌仍有效、原请求签出的证书从未被用过时才算 agent 的
// 重试；上报的事实变了要人工批准。
func TestRecreatedRequest(t *testing.T) {
	// issued 让请求 1 用 key 签发并被回收，返回令牌与原 Enrollment。
	issued := func(t *testing.T, f *fixture, c *clusterv1alpha1.Cluster, key *ecdsa.PrivateKey) (token.Token, *clusterv1alpha1.Enrollment) {
		t.Helper()
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		got := f.reconcile(e)
		if approvalMode(c) == clusterv1alpha1.ApprovalManual {
			f.setDecision(e, clusterv1alpha1.DecisionApproved)
			got = f.reconcile(e)
		}
		verifyIssued(t, f, got, key)
		f.collect(e)
		return tok, got
	}
	again := func(t *testing.T, f *fixture, tok token.Token, key *ecdsa.PrivateKey, mut func(*clusterv1alpha1.Enrollment)) *clusterv1alpha1.Enrollment {
		t.Helper()
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		if mut != nil {
			mut(e)
		}
		f.create(e)
		return e
	}

	t.Run("same facts after issuance is a retry", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		retry := again(t, f, tok, key, nil)
		verifyIssued(t, f, f.reconcile(retry), key)
		if s := f.tokenSecret(tok); token.OutcomeOf(s) != token.OutcomeIssued {
			t.Fatalf("outcome %q after the retry", token.OutcomeOf(s))
		}
	})
	t.Run("a retry under Manual approval waits for the administrator again", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalManual)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		retry := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
		f.setDecision(retry, clusterv1alpha1.DecisionApproved)
		verifyIssued(t, f, f.reconcile(retry), key)
	})
	t.Run("changed facts need manual approval", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		retry := again(t, f, tok, key, func(e *clusterv1alpha1.Enrollment) { e.Spec.Reported.Nodes = 5 })
		got := f.reconcile(retry)
		expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonRecreatedRequest)
		if got.Spec.Decision != clusterv1alpha1.DecisionPending {
			t.Fatal("a re-created request with different facts was approved")
		}
		f.setDecision(retry, clusterv1alpha1.DecisionApproved)
		verifyIssued(t, f, f.reconcile(retry), key)
	})
	t.Run("denying the re-created request is final too", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		retry := again(t, f, tok, key, func(e *clusterv1alpha1.Enrollment) { e.Spec.Reported.Nodes = 5 })
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonRecreatedRequest)
		f.setDecision(retry, clusterv1alpha1.DecisionDenied)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonRejected)
		if s := f.tokenSecret(tok); token.OutcomeOf(s) != token.OutcomeDenied {
			t.Fatalf("outcome %q after denying the re-created request", token.OutcomeOf(s))
		}
		f.collect(retry)
		third := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(third), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	})
	t.Run("the issued certificate is already in use", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, e := issued(t, f, c, key)
		id := f.identity()
		seen := f.now
		for i := range id.records {
			if id.records[i].Enrollment == e.Name {
				id.records[i].FirstSeenTime = &seen
			}
		}
		if err := id.save(f.ctx, f.c); err != nil {
			t.Fatal(err)
		}
		retry := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
		expectEvent(t, f.events, EventTokenReplayed)
	})
	t.Run("the cluster renewed since", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		f.now = f.now.Add(16 * 24 * time.Hour)
		next := newKey(t)
		r := renewalEnrollment(t, requestID(2), key, next)
		f.create(r)
		verifyIssued(t, f, f.reconcile(r), next)
		f.now = f.now.Add(-16*24*time.Hour + time.Hour) // 令牌还没到期
		retry := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	})
	t.Run("the earlier enrollment was removed before it completed", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalManual)
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
		if err := f.c.Delete(f.ctx, e); err != nil {
			t.Fatal(err)
		}
		retry := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	})
	t.Run("the token expired", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		f.now = f.now.Add(token.DefaultTTL)
		retry := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
	})
	t.Run("the token was superseded", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		_, newer := issueToken(t, token.KindJoin, c, f.now, token.DefaultTTL)
		f.create(newer)
		retry := again(t, f, tok, key, nil)
		expectPhase(t, f.reconcile(retry), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
	})
	// 失守的网关另起一个名字、抄同一请求的 spec：身份记录里没有这个名字，不算重试。
	t.Run("a copy under another name", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		key := newKey(t)
		tok, _ := issued(t, f, c, key)
		dup := again(t, f, tok, key, func(e *clusterv1alpha1.Enrollment) { e.Name += "x" })
		expectPhase(t, f.reconcile(dup), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
	})
}

// S5（控制器一侧）：Manual 时到达、停在待批准的请求，Cluster 改成 Automatic 之后仍要平台管理员明确批准；改了之后
// 才到达的请求照 Automatic 处理。网关改写 Enrollment 的 status（它有写权限）也绕不过：依据是令牌上记的消费时的
// 批准方式。
func TestApprovalChangeIsNotRetroactive(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)

	f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Registration.Approval = clusterv1alpha1.ApprovalAutomatic })
	got := f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	if got.Spec.Decision != clusterv1alpha1.DecisionPending || got.Status.Certificate != "" {
		t.Fatal("switching the cluster to Automatic approved a request that was waiting")
	}
	if !strings.Contains(got.Status.Message, "does not approve requests that were already waiting") {
		t.Fatalf("the message %q does not explain why the request is still waiting", got.Status.Message)
	}

	// 网关把 status 改回 Pending、去掉原因：令牌上记着消费时是 Manual，照样不自动批准。
	f.forgeStatus(e, func(st *clusterv1alpha1.EnrollmentStatus) {
		st.Phase, st.Reason, st.Message = clusterv1alpha1.EnrollmentPhasePending, "", ""
	})
	got = f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	if got.Spec.Decision != clusterv1alpha1.DecisionPending {
		t.Fatal("a forged status let the controller approve the request")
	}

	// 改成 Automatic 之后到达的请求照 Automatic 处理（这里换一个集群的令牌，免得与上面那枚冲突）。
	f.now = f.now.Add(time.Minute)
	t2, s2 := issueToken(t, token.KindRecovery, c, f.now, token.DefaultTTL)
	k2 := newKey(t)
	later := tokenEnrollment(t, t2, clusterv1alpha1.EnrollmentRecovery, requestID(2), k2, clusterv1alpha1.PrivilegeProfileFull)
	f.create(s2, later)
	verifyIssued(t, f, f.reconcile(later), k2)

	f.setDecision(e, clusterv1alpha1.DecisionApproved)
	verifyIssued(t, f, f.reconcile(e), key)
}

// S5 的第二道：令牌上没有消费时的批准方式（不该出现），status 里记着因 Manual 停在待批准，同样不自动批准。
func TestApprovalChangeHeldByRecordedReason(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	s := f.tokenSecret(tok)
	delete(s.Annotations, token.AnnotationConsumedApproval)
	if err := f.c.Update(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Registration.Approval = clusterv1alpha1.ApprovalAutomatic })
	got := f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	if got.Spec.Decision != clusterv1alpha1.DecisionPending {
		t.Fatal("the request was approved after the cluster switched to Automatic")
	}
}

// S4/S7：没通过凭据核对就被拒的 Enrollment 只留一会儿（UnauthenticatedDenialRetention），别的终态留 1 小时。
func TestDenialRetention(t *testing.T) {
	short := []string{
		clusterv1alpha1.EnrollmentReasonTokenInvalid, clusterv1alpha1.EnrollmentReasonTokenMismatch,
		clusterv1alpha1.EnrollmentReasonTokenClusterMismatch, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
		clusterv1alpha1.EnrollmentReasonCSRInvalid, clusterv1alpha1.EnrollmentReasonProofInvalid,
		clusterv1alpha1.EnrollmentReasonRestrictedProfileNotAvailable,
		ReasonClusterIDMismatch, ReasonClusterRemoved, ReasonHubCluster, ReasonUnsupported,
	}
	long := []string{
		clusterv1alpha1.EnrollmentReasonRejected, clusterv1alpha1.EnrollmentReasonKubeSystemUIDMismatch,
		clusterv1alpha1.EnrollmentReasonCertificateRevoked, ReasonCertificateExpired, "SomethingNew", "",
	}
	r := &EnrollmentReconciler{}
	denied := func(reason string) *clusterv1alpha1.Enrollment {
		return &clusterv1alpha1.Enrollment{Status: clusterv1alpha1.EnrollmentStatus{Phase: clusterv1alpha1.EnrollmentPhaseDenied, Reason: reason}}
	}
	for _, reason := range short {
		if got := r.retention(denied(reason)); got != UnauthenticatedDenialRetention {
			t.Errorf("retention of Denied/%s = %s, want %s", reason, got, UnauthenticatedDenialRetention)
		}
	}
	for _, reason := range long {
		if got := r.retention(denied(reason)); got != EnrollmentRetention {
			t.Errorf("retention of Denied/%q = %s, want %s", reason, got, EnrollmentRetention)
		}
	}
	issuedE := &clusterv1alpha1.Enrollment{Status: clusterv1alpha1.EnrollmentStatus{Phase: clusterv1alpha1.EnrollmentPhaseIssued}}
	if got := r.retention(issuedE); got != EnrollmentRetention {
		t.Errorf("retention of an issued enrollment = %s", got)
	}
	if UnauthenticatedDenialRetention > 2*time.Minute || DefaultOptions().UnauthenticatedDenialRetention != UnauthenticatedDenialRetention {
		t.Errorf("the default short retention is %s", DefaultOptions().UnauthenticatedDenialRetention)
	}

	// 走一遍控制器：不存在的令牌（不知道令牌的人能发的请求）一分钟后被回收；平台管理员拒绝的留 1 小时。
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	junk := tokenEnrollment(t, token.Token{Kind: token.KindJoin, Cluster: testClusterName, ID: "zzzzzzzzzz"},
		clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	rejected := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(2), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	f.create(junk, ts, rejected)
	expectPhase(t, f.reconcile(junk), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
	res, err := f.r.Reconcile(f.ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(junk)})
	if err != nil || res.RequeueAfter <= 0 || res.RequeueAfter > UnauthenticatedDenialRetention {
		t.Fatalf("Reconcile of a junk denial = %+v, %v; want a requeue within %s", res, err, UnauthenticatedDenialRetention)
	}
	expectPhase(t, f.reconcile(rejected), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	f.setDecision(rejected, clusterv1alpha1.DecisionDenied)
	expectPhase(t, f.reconcile(rejected), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonRejected)

	f.now = f.now.Add(UnauthenticatedDenialRetention + time.Second)
	if got := f.reconcile(junk); got != nil {
		t.Fatalf("the junk denial survived %s", UnauthenticatedDenialRetention)
	}
	if f.reconcile(rejected) == nil {
		t.Fatal("an administrator's denial was collected with the short retention")
	}
	f.collect(rejected)
}
