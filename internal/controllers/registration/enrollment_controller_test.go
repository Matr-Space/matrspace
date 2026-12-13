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
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
	"matrspace.com/matrspace/internal/scheme"
)

// fixture 是 Enrollment 控制器的单元测试环境：假客户端（Enrollment 带 status 子资源）、固定的时钟、一套测试 PKI。
type fixture struct {
	t      *testing.T
	ctx    context.Context
	now    time.Time
	pki    *testPKI
	c      client.Client
	r      *EnrollmentReconciler
	events *events.FakeRecorder
}

func newFixture(t *testing.T, cluster *clusterv1alpha1.Cluster, objs ...client.Object) *fixture {
	t.Helper()
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	all := append([]client.Object{cluster, identitySecret(testNamespace), caSecret(t, p.agent)}, objs...)
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(all...).
		WithStatusSubresource(&clusterv1alpha1.Enrollment{}, &clusterv1alpha1.Cluster{}).Build()
	f := &fixture{t: t, ctx: context.Background(), now: now, pki: p, c: c, events: events.NewFakeRecorder(100)}
	f.r = &EnrollmentReconciler{
		Client: c, APIReader: c, Recorder: f.events,
		AgentCertificateValidity: pki.DefaultAgentValidity,
		Now:                      func() time.Time { return f.now },
	}
	return f
}

// create 建对象。假客户端不像 apiserver 那样写 metadata.uid 与 creationTimestamp，Enrollment 的这两项这里补上
// （creationTimestamp 按 apiserver 的写法截到秒）：控制器靠 UID 区分消费令牌的对象与回收后重建的同一请求，靠
// creationTimestamp 判断请求是否早于吊销。
func (f *fixture) create(objs ...client.Object) {
	f.t.Helper()
	for _, o := range objs {
		if _, ok := o.(*clusterv1alpha1.Enrollment); ok {
			if o.GetUID() == "" {
				o.SetUID(uuid.NewUUID())
			}
			if ts := o.GetCreationTimestamp(); ts.IsZero() {
				o.SetCreationTimestamp(metav1.NewTime(f.now.Truncate(time.Second)))
			}
		}
		if err := f.c.Create(f.ctx, o); err != nil {
			f.t.Fatalf("create %T %s: %v", o, o.GetName(), err)
		}
	}
}

// reconcile 反复处理 e，直到 status 不再变化（冲突照常重排），返回最新的 Enrollment（已删除时返回 nil）。
func (f *fixture) reconcile(e *clusterv1alpha1.Enrollment) *clusterv1alpha1.Enrollment {
	f.t.Helper()
	key := client.ObjectKeyFromObject(e)
	var last string
	for range 10 {
		_, err := f.r.Reconcile(f.ctx, ctrl.Request{NamespacedName: key})
		if err != nil && !apierrors.IsConflict(err) {
			f.t.Fatalf("Reconcile %s: %v", key, err)
		}
		var got clusterv1alpha1.Enrollment
		if err := f.c.Get(f.ctx, key, &got); apierrors.IsNotFound(err) {
			return nil
		} else if err != nil {
			f.t.Fatal(err)
		}
		state := string(got.Status.Phase) + "|" + got.Status.Reason + "|" + got.Status.Message + "|" + string(got.Spec.Decision)
		if err == nil && state == last {
			return &got
		}
		last = state
	}
	f.t.Fatalf("enrollment %s did not settle", key)
	return nil
}

func (f *fixture) tokenSecret(tok token.Token) *corev1.Secret {
	f.t.Helper()
	var s corev1.Secret
	err := f.c.Get(f.ctx, client.ObjectKey{Namespace: names.RegistrationNamespace, Name: tok.SecretName()}, &s)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return &s
}

func (f *fixture) identity() *identity {
	f.t.Helper()
	id, err := loadIdentity(f.ctx, f.c, testNamespace)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) setCluster(mut func(*clusterv1alpha1.Cluster)) {
	f.t.Helper()
	var c clusterv1alpha1.Cluster
	if err := f.c.Get(f.ctx, client.ObjectKey{Name: testClusterName}, &c); err != nil {
		f.t.Fatal(err)
	}
	mut(&c)
	if err := f.c.Update(f.ctx, &c); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) setDecision(e *clusterv1alpha1.Enrollment, d clusterv1alpha1.EnrollmentDecision) {
	f.t.Helper()
	var cur clusterv1alpha1.Enrollment
	if err := f.c.Get(f.ctx, client.ObjectKeyFromObject(e), &cur); err != nil {
		f.t.Fatal(err)
	}
	cur.Spec.Decision = d
	if err := f.c.Update(f.ctx, &cur); err != nil {
		f.t.Fatal(err)
	}
}

func expectPhase(t *testing.T, e *clusterv1alpha1.Enrollment, phase clusterv1alpha1.EnrollmentPhase, reason string) {
	t.Helper()
	if e == nil {
		t.Fatalf("enrollment was deleted, want %s/%s", phase, reason)
	}
	if e.Status.Phase != phase || e.Status.Reason != reason {
		t.Fatalf("enrollment %s: phase %s reason %q (%s), want %s/%q", e.Name, e.Status.Phase, e.Status.Reason, e.Status.Message, phase, reason)
	}
}

// verifyIssued 核对签出的证书：链经 agent 中间 CA 到根，URI matr:agent:<ID>，公钥是 key 的，记录里有它。
func verifyIssued(t *testing.T, f *fixture, e *clusterv1alpha1.Enrollment, key *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	expectPhase(t, e, clusterv1alpha1.EnrollmentPhaseIssued, "")
	certs, err := pki.ParseCertsPEM([]byte(e.Status.Certificate))
	if err != nil || len(certs) != 2 {
		t.Fatalf("status.certificate: %d certs, %v", len(certs), err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(f.pki.root.Cert)
	id, leaf, err := pki.VerifyMachineChain(certs, []*x509.Certificate{f.pki.agent.Cert}, roots, f.now, pki.KindAgent)
	if err != nil || id != testClusterID {
		t.Fatalf("VerifyMachineChain = %q, %v", id, err)
	}
	if !leaf.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey) {
		t.Fatal("certificate does not carry the requested public key")
	}
	if e.Status.SerialNumber != leaf.SerialNumber.Text(16) || !e.Status.NotAfter.Equal(&metav1.Time{Time: leaf.NotAfter}) {
		t.Fatalf("serial %s notAfter %v do not match the certificate", e.Status.SerialNumber, e.Status.NotAfter)
	}
	if e.Status.CompletionTime == nil {
		t.Fatal("completionTime not set")
	}
	found := false
	for _, r := range f.identity().records {
		found = found || (r.Serial == e.Status.SerialNumber && r.Enrollment == e.Name)
	}
	if !found {
		t.Fatalf("identity records %+v lack serial %s", f.identity().records, e.Status.SerialNumber)
	}
	return leaf
}

func TestAutomaticInitialIssues(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)

	got := f.reconcile(e)
	leaf := verifyIssued(t, f, got, key)
	if got.Spec.Decision != clusterv1alpha1.DecisionApproved {
		t.Fatalf("decision %s, want the controller to approve", got.Spec.Decision)
	}
	if !leaf.NotAfter.Equal(f.now.Add(pki.DefaultAgentValidity)) {
		t.Fatalf("NotAfter %s, want now + 30d", leaf.NotAfter)
	}
	if s := f.tokenSecret(tok); s == nil || token.ConsumedBy(s) != requestID(1) || token.ConsumedByKey(s) != requestKeyFingerprint(e) {
		t.Fatalf("token not consumed by the request and its key: %v", s)
	}
	id := f.identity()
	if id.kubeSystemUID != testKubeSystem || len(id.records) != 1 || id.records[0].Type != clusterv1alpha1.EnrollmentInitial {
		t.Fatalf("identity = uid %q records %+v", id.kubeSystemUID, id.records)
	}
	// 重排不重签：已签出的证书原样留着。
	again := f.reconcile(got)
	if again.Status.SerialNumber != got.Status.SerialNumber {
		t.Fatal("a reconcile of an issued enrollment re-issued the certificate")
	}
}

func TestManualApproval(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)

	got := f.reconcile(e)
	expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	if got.Spec.Decision != clusterv1alpha1.DecisionPending || got.Status.Certificate != "" {
		t.Fatal("a Manual cluster was approved or issued without an administrator")
	}
	// 待批准期间令牌已消费：同一令牌的第二个请求 ID 不能也排队等批准。
	if s := f.tokenSecret(tok); token.ConsumedBy(s) != requestID(1) {
		t.Fatal("the token was not consumed before approval")
	}
	second := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(2), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	f.create(second)
	expectPhase(t, f.reconcile(second), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)

	// 令牌到期之后批准仍然有效：消费发生在有效期之内。
	f.now = f.now.Add(2 * token.DefaultTTL)
	f.setDecision(e, clusterv1alpha1.DecisionApproved)
	verifyIssued(t, f, f.reconcile(e), key)
}

func TestManualDenied(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
	f.setDecision(e, clusterv1alpha1.DecisionDenied)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonRejected)
}

// 拒绝表：每行一个场景，核对拒绝原因与令牌是否被消费（签发模板反正会拒的请求不该用掉令牌）。
func TestTokenEnrollmentDenials(t *testing.T) {
	type env struct {
		f   *fixture
		c   *clusterv1alpha1.Cluster
		tok token.Token
		e   *clusterv1alpha1.Enrollment
	}
	for name, tc := range map[string]struct {
		setup        func(*env)
		reason       string
		consumed     bool
		tokenDeleted bool
	}{
		"wrong secret": {
			setup:  func(v *env) { v.e.Spec.TokenSecretHash = token.HashSecret("guess") },
			reason: clusterv1alpha1.EnrollmentReasonTokenMismatch,
		},
		"token missing": {
			setup:  func(v *env) { v.e.Spec.TokenID = "zzzzzzzzzz" },
			reason: clusterv1alpha1.EnrollmentReasonTokenInvalid,
		},
		"token expired": {
			setup:  func(v *env) { v.f.now = v.f.now.Add(2 * token.DefaultTTL) },
			reason: clusterv1alpha1.EnrollmentReasonTokenInvalid,
		},
		"recovery token for an initial request": {
			setup: func(v *env) {
				tok, s := issueToken(v.f.t, token.KindRecovery, v.c, v.f.now.Add(-time.Minute), token.DefaultTTL)
				v.f.create(s)
				v.e.Spec.TokenID, v.e.Spec.TokenSecretHash = tok.ID, tok.Hash()
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenInvalid,
		},
		"token of a recreated cluster": {
			setup: func(v *env) {
				old := v.c.DeepCopy()
				old.UID = "older-uid"
				tok, s := issueToken(v.f.t, token.KindJoin, old, v.f.now.Add(-time.Minute), token.DefaultTTL)
				v.f.create(s)
				v.e.Spec.TokenID, v.e.Spec.TokenSecretHash = tok.ID, tok.Hash()
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenClusterMismatch,
		},
		"token of another cluster": {
			setup: func(v *env) {
				other := v.c.DeepCopy()
				other.Name, other.UID = "other", "other-uid"
				tok, s := issueToken(v.f.t, token.KindJoin, other, v.f.now.Add(-time.Minute), token.DefaultTTL)
				v.f.create(s)
				v.e.Spec.TokenID, v.e.Spec.TokenSecretHash = tok.ID, tok.Hash()
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenClusterMismatch,
		},
		"superseded by a newer token": {
			setup: func(v *env) {
				_, s := issueToken(v.f.t, token.KindJoin, v.c, v.f.now.Add(-time.Second), token.DefaultTTL)
				v.f.create(s)
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenInvalid,
		},
		"token used by another request": {
			setup: func(v *env) {
				s := v.f.tokenSecret(v.tok)
				s.Annotations = map[string]string{token.AnnotationConsumedBy: requestID(9)}
				if err := v.f.c.Update(v.f.ctx, s); err != nil {
					v.f.t.Fatal(err)
				}
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
		},
		"token issued before revocation": {
			setup: func(v *env) {
				v.f.setCluster(func(c *clusterv1alpha1.Cluster) {
					c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: v.f.now.Add(-30 * time.Minute)}
				})
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenInvalid,
		},
		"token invalidated after failures": {
			setup: func(v *env) {
				s := v.f.tokenSecret(v.tok)
				s.Annotations = map[string]string{token.AnnotationFailures: "5"}
				if err := v.f.c.Update(v.f.ctx, s); err != nil {
					v.f.t.Fatal(err)
				}
			},
			reason: clusterv1alpha1.EnrollmentReasonTokenInvalid,
		},
		"CSR with a DNS name": {
			setup: func(v *env) {
				key := newKey(v.f.t)
				tmpl := csrTemplate()
				tmpl.DNSNames = []string{"evil.example.com"}
				v.e.Spec.CSR, v.e.Spec.PublicKey = makeCSR(v.f.t, key, tmpl)
			},
			reason: clusterv1alpha1.EnrollmentReasonCSRInvalid,
		},
		"Restricted cluster": {
			setup: func(v *env) {
				v.f.setCluster(func(c *clusterv1alpha1.Cluster) {
					c.Spec.Agent.PrivilegeProfile = clusterv1alpha1.PrivilegeProfileRestricted
				})
			},
			reason: clusterv1alpha1.EnrollmentReasonRestrictedProfileNotAvailable,
		},
		"agent reports Restricted": {
			setup:  func(v *env) { v.e.Spec.Reported.PrivilegeProfile = clusterv1alpha1.PrivilegeProfileRestricted },
			reason: clusterv1alpha1.EnrollmentReasonRestrictedProfileNotAvailable,
		},
		"cluster ID mismatch": {
			setup:  func(v *env) { v.e.Spec.Subject.ClusterID = "00000000-0000-4000-8000-000000000000" },
			reason: ReasonClusterIDMismatch,
		},
		"hub cluster": {
			setup: func(v *env) {
				v.f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Type = clusterv1alpha1.ClusterTypeHub })
			},
			reason: ReasonHubCluster,
		},
		"cluster removed": {
			setup: func(v *env) {
				if err := v.f.c.Delete(v.f.ctx, v.c.DeepCopy()); err != nil {
					v.f.t.Fatal(err)
				}
			},
			reason: ReasonClusterRemoved,
		},
		"recovery by proof (v0.6)": {
			setup: func(v *env) {
				v.e.Spec.Type = clusterv1alpha1.EnrollmentRecovery
				v.e.Spec.TokenID, v.e.Spec.TokenSecretHash, v.e.Spec.Proof = "", "", "cHJvb2Y="
			},
			reason: ReasonUnsupported,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := testCluster(clusterv1alpha1.ApprovalAutomatic)
			f := newFixture(t, c)
			tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
			f.create(ts)
			v := &env{f: f, c: c, tok: tok,
				e: tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)}
			tc.setup(v)
			f.create(v.e)
			got := f.reconcile(v.e)
			expectPhase(t, got, clusterv1alpha1.EnrollmentPhaseDenied, tc.reason)
			if got.Status.CompletionTime == nil || got.Status.Certificate != "" {
				t.Fatal("a denied enrollment has no completion time or carries a certificate")
			}
			if s := f.tokenSecret(tok); s != nil && token.ConsumedBy(s) == requestID(1) {
				t.Fatal("a denied request consumed the token")
			}
			if len(f.identity().records) != 0 {
				t.Fatal("a denied request left an identity record")
			}
		})
	}
}

// 比对失败计数，满 5 次作废令牌；之后连正确的密文也用不了（RFC 0002 §4.2 第 7 步）。
func TestTokenFailuresInvalidate(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
	f.create(ts)
	for i := 1; i <= token.MaxFailures; i++ {
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(i), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.TokenSecretHash = token.HashSecret("guess")
		f.create(e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenMismatch)
		s := f.tokenSecret(tok)
		if i < token.MaxFailures {
			if n, _ := token.Failures(s); n != i {
				t.Fatalf("after %d mismatches the failure count is %d", i, n)
			}
		} else if s != nil {
			t.Fatalf("token survived %d mismatches", i)
		}
	}
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(99), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	f.create(e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
}

// 停在 Pending 等前提的场景，前提满足后继续。
func TestHolds(t *testing.T) {
	t.Run("cluster ID not assigned", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.ClusterID = "" })
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhasePending, ReasonWaitingForClusterID)
	})
	t.Run("cluster ID conflict", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		dup := testCluster(clusterv1alpha1.ApprovalAutomatic)
		dup.Name, dup.UID = "copy", "copy-uid"
		f := newFixture(t, c, dup)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		got := f.reconcile(e)
		expectPhase(t, got, clusterv1alpha1.EnrollmentPhasePending, ReasonClusterIDConflict)
		if !strings.Contains(got.Status.Message, "copy") {
			t.Fatalf("message %q does not name the conflicting cluster", got.Status.Message)
		}
		if err := f.c.Delete(f.ctx, dup); err != nil {
			t.Fatal(err)
		}
		verifyIssued(t, f, f.reconcile(e), key)
	})
	t.Run("identity secret missing", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		if err := f.c.Delete(f.ctx, identitySecret(testNamespace)); err != nil {
			t.Fatal(err)
		}
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhasePending, ReasonWaitingForIdentitySecret)
		if token.ConsumedBy(f.tokenSecret(tok)) != "" {
			t.Fatal("token consumed while the identity secret is missing")
		}
		f.create(identitySecret(testNamespace))
		verifyIssued(t, f, f.reconcile(e), key)
	})
	t.Run("agent CA not published", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		if err := f.c.Delete(f.ctx, caSecret(t, f.pki.agent)); err != nil {
			t.Fatal(err)
		}
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseApproved, ReasonAgentCAUnavailable)
		f.create(caSecret(t, f.pki.agent))
		verifyIssued(t, f, f.reconcile(e), key)
	})
	t.Run("corrupted identity records", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		bad := identitySecret(testNamespace)
		bad.Data[clusterv1alpha1.AgentIdentityRecordsKey] = []byte("{not json")
		f := newFixture(t, c)
		if err := f.c.Update(f.ctx, bad); err != nil {
			t.Fatal(err)
		}
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhasePending, ReasonInvalidIdentityRecords)
	})
}

// Automatic 时不自动批准的情形（RFC 0002 §4.2 第 8 步、“自建集群”、§4.6 路径二第 3 步）。
func TestAutomaticHolds(t *testing.T) {
	t.Run("reported profile differs", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, "")
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonPrivilegeProfileMismatch)
		// 平台管理员核对后批准。
		f.setDecision(e, clusterv1alpha1.DecisionApproved)
		verifyIssued(t, f, f.reconcile(e), key)
	})
	// 不报 kube-system UID 就什么都记不下、之后也比不了：不自动批准；管理员批准后照常签发，记录里不留 UID。
	t.Run("kube-system UID not reported", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.Reported.KubeSystemUID = ""
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonKubeSystemUIDUnreported)
		f.setDecision(e, clusterv1alpha1.DecisionApproved)
		verifyIssued(t, f, f.reconcile(e), key)
		if uid := f.identity().kubeSystemUID; uid != "" {
			t.Fatalf("recorded kube-system UID %q from a request that reported none", uid)
		}
	})
	t.Run("recovery without a kube-system UID", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		enroll(t, f, c, 1)
		tok, ts := issueToken(t, token.KindRecovery, c, f.now, token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(2), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.Reported = nil
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonKubeSystemUIDUnreported)
	})
	t.Run("self-built without a UID reader", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		c.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonKubeSystemUIDUnverified)
	})
	t.Run("self-built UID mismatch", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		c.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
		f := newFixture(t, c)
		f.r.KubeSystemUIDs = staticUID("99999999-0000-4000-8000-000000000000")
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonKubeSystemUIDMismatch)
		expectEvent(t, f.events, EventKubeSystemUIDMismatch)
	})
	t.Run("self-built UID matches", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		c.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
		f := newFixture(t, c)
		f.r.KubeSystemUIDs = staticUID(testKubeSystem)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		verifyIssued(t, f, f.reconcile(e), key)
	})
	t.Run("self-built UID read fails", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		c.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
		f := newFixture(t, c)
		f.r.KubeSystemUIDs = failingUID{}
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		if _, err := f.r.Reconcile(f.ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(e)}); err == nil {
			t.Fatal("a failed UID read did not return an error")
		}
		var got clusterv1alpha1.Enrollment
		_ = f.c.Get(f.ctx, client.ObjectKeyFromObject(e), &got)
		if got.Status.Phase == clusterv1alpha1.EnrollmentPhaseIssued || got.Spec.Decision == clusterv1alpha1.DecisionApproved {
			t.Fatal("approved without verifying the kube-system UID")
		}
	})
}

type staticUID string

func (s staticUID) KubeSystemUID(context.Context, *clusterv1alpha1.Cluster) (string, error) {
	return string(s), nil
}

type failingUID struct{}

func (failingUID) KubeSystemUID(context.Context, *clusterv1alpha1.Cluster) (string, error) {
	return "", errors.New("connection (1) unavailable")
}

func expectEvent(t *testing.T, rec *events.FakeRecorder, reason string) {
	t.Helper()
	for {
		select {
		case ev := <-rec.Events:
			if strings.Contains(ev, " "+reason+" ") {
				return
			}
		default:
			t.Fatalf("no %s event", reason)
		}
	}
}

// enroll 让集群先入网一次（Automatic），返回 agent 的私钥与 Enrollment。
func enroll(t *testing.T, f *fixture, c *clusterv1alpha1.Cluster, rid int) (*ecdsa.PrivateKey, *clusterv1alpha1.Enrollment) {
	t.Helper()
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Minute), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(rid), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	got := f.reconcile(e)
	verifyIssued(t, f, got, key)
	return key, got
}

func TestRecovery(t *testing.T) {
	t.Run("automatic recovery", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		enroll(t, f, c, 1)
		f.now = f.now.Add(40 * 24 * time.Hour) // 证书已过期
		tok, ts := issueToken(t, token.KindRecovery, c, f.now.Add(-time.Minute), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(2), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		verifyIssued(t, f, f.reconcile(e), key)
		if id := f.identity(); len(id.records) != 2 || id.kubeSystemUID != testKubeSystem {
			t.Fatalf("identity after recovery: %+v", id)
		}
	})
	t.Run("revoked cluster needs approval", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		enroll(t, f, c, 1)
		f.now = f.now.Add(time.Hour)
		f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: f.now} })
		var cur clusterv1alpha1.Cluster
		_ = f.c.Get(f.ctx, client.ObjectKey{Name: testClusterName}, &cur)
		tok, ts := issueToken(t, token.KindRecovery, &cur, f.now, token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(2), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonClusterRevoked)
		f.setDecision(e, clusterv1alpha1.DecisionApproved)
		leaf := verifyIssued(t, f, f.reconcile(e), key)
		// 吊销之后重签的证书生效时间不早于 certificatesNotBefore，否则会被网关的复查拒绝（RFC 0002 §4.5）。
		if leaf.NotBefore.Before(cur.Spec.Agent.CertificatesNotBefore.Time) {
			t.Fatalf("NotBefore %s precedes certificatesNotBefore %s", leaf.NotBefore, cur.Spec.Agent.CertificatesNotBefore)
		}
	})
	t.Run("changed kube-system UID needs approval", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		enroll(t, f, c, 1)
		tok, ts := issueToken(t, token.KindRecovery, c, f.now, token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentRecovery, requestID(2), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.Reported.KubeSystemUID = "99999999-0000-4000-8000-000000000000"
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonKubeSystemUIDChanged)
		expectEvent(t, f.events, EventKubeSystemUIDChanged)
	})
	t.Run("connected cluster re-enrolled warns", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		enroll(t, f, c, 1)
		var cur clusterv1alpha1.Cluster
		_ = f.c.Get(f.ctx, client.ObjectKey{Name: testClusterName}, &cur)
		meta.SetStatusCondition(&cur.Status.Conditions, metav1.Condition{Type: clusterv1alpha1.ClusterAgentConnected,
			Status: metav1.ConditionTrue, Reason: "LeaseRenewed", LastTransitionTime: metav1.NewTime(f.now)})
		if err := f.c.Status().Update(f.ctx, &cur); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(time.Minute)
		enroll(t, f, c, 2)
		expectEvent(t, f.events, EventReenrolled)
	})
}

func TestRenewal(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalManual) // 续期不看批准方式
	f := newFixture(t, c)
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Minute), token.DefaultTTL)
	k0 := newKey(t)
	initial := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k0, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, initial)
	f.reconcile(initial)
	f.setDecision(initial, clusterv1alpha1.DecisionApproved)
	verifyIssued(t, f, f.reconcile(initial), k0)

	// 第一次续期：用 k0 签证明。
	f.now = f.now.Add(16 * 24 * time.Hour)
	k1 := newKey(t)
	r1 := renewalEnrollment(t, requestID(2), k0, k1)
	f.create(r1)
	verifyIssued(t, f, f.reconcile(r1), k1)
	if id := f.identity(); len(id.records) != 2 || id.records[1].Type != clusterv1alpha1.EnrollmentRenewal {
		t.Fatalf("records after renewal: %+v", id.records)
	}

	// 第二次续期仍用 k0：上一张（k1 的）从未被网关见到，agent 手里可能还是 k0 的证书，接受。
	f.now = f.now.Add(time.Minute)
	k2 := newKey(t)
	r2 := renewalEnrollment(t, requestID(3), k0, k2)
	f.create(r2)
	verifyIssued(t, f, f.reconcile(r2), k2)

	// 网关见到了 k2 的证书之后，k1（已被挤出记录）与 k0 都不再被接受。
	f.now = f.now.Add(time.Minute)
	var cur clusterv1alpha1.Enrollment
	_ = f.c.Get(f.ctx, client.ObjectKeyFromObject(r2), &cur)
	seen := metav1.NewTime(f.now)
	cur.Status.FirstSeenTime = &seen
	if err := f.c.Status().Update(f.ctx, &cur); err != nil {
		t.Fatal(err)
	}
	f.reconcile(&cur)
	if last, _ := f.identity().latest(); last.FirstSeenTime == nil {
		t.Fatal("firstSeenTime was not copied into the identity record")
	}
	stale := renewalEnrollment(t, requestID(4), k0, newKey(t))
	f.create(stale)
	expectPhase(t, f.reconcile(stale), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonProofInvalid)

	// 别的私钥签的证明。
	forged := renewalEnrollment(t, requestID(5), newKey(t), newKey(t))
	f.create(forged)
	expectPhase(t, f.reconcile(forged), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonProofInvalid)

	// 证明挪到另一个 Enrollment 名上验不过。
	moved := renewalEnrollment(t, requestID(6), k2, newKey(t))
	moved.Name += "x"
	f.create(moved)
	expectPhase(t, f.reconcile(moved), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonProofInvalid)

	// 吊销后用当前证书续期被拒。
	f.setCluster(func(c *clusterv1alpha1.Cluster) {
		c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: f.now.Add(time.Minute)}
	})
	revoked := renewalEnrollment(t, requestID(7), k2, newKey(t))
	f.create(revoked)
	expectPhase(t, f.reconcile(revoked), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonCertificateRevoked)
}

func TestRenewalOfExpiredCertificate(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	k0, _ := enroll(t, f, c, 1)
	f.now = f.now.Add(31 * 24 * time.Hour)
	r := renewalEnrollment(t, requestID(2), k0, newKey(t))
	f.create(r)
	expectPhase(t, f.reconcile(r), clusterv1alpha1.EnrollmentPhaseDenied, ReasonCertificateExpired)
}

func TestRenewalWithoutRecords(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	r := renewalEnrollment(t, requestID(1), newKey(t), newKey(t))
	f.create(r)
	expectPhase(t, f.reconcile(r), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonProofInvalid)
}

// 回收：完结 1 小时后删除；主机的 Enrollment 与 v0.6 的类型不动或拒绝。
func TestCompletedEnrollmentsAreCollected(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	_, e := enroll(t, f, c, 1)
	res, err := f.r.Reconcile(f.ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(e)})
	if err != nil || res.RequeueAfter <= 0 || res.RequeueAfter > EnrollmentRetention {
		t.Fatalf("Reconcile = %+v, %v; want a requeue within the retention", res, err)
	}
	f.now = f.now.Add(EnrollmentRetention + time.Second)
	if got := f.reconcile(e); got != nil {
		t.Fatalf("enrollment %s survived its retention", got.Name)
	}
	// 记录不随 Enrollment 删除。
	if len(f.identity().records) != 1 {
		t.Fatal("collecting the enrollment dropped its identity record")
	}
}

func TestIgnoredAndUnsupported(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	host := &clusterv1alpha1.Enrollment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "matr-hosts", Name: "host-initial-0123456789"},
		Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentInitial,
			Subject: clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost}},
	}
	window := &clusterv1alpha1.Enrollment{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "window"},
		Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentRecoveryWindow,
			Subject:   clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: testClusterID},
			ExpiresAt: &metav1.Time{Time: f.now.Add(time.Hour)}},
	}
	f.create(host, window)
	if got := f.reconcile(host); got.Status.Phase != "" {
		t.Fatalf("host enrollment was touched: %+v", got.Status)
	}
	if isAgentEnrollment(host) {
		t.Fatal("the predicate admits host enrollments")
	}
	expectPhase(t, f.reconcile(window), clusterv1alpha1.EnrollmentPhaseDenied, ReasonUnsupported)
}

// 平台级有效期与集群的 certificateValidity 取短者。
func TestIssuedValidityFollowsCluster(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	c.Spec.Agent.CertificateValidity = &metav1.Duration{Duration: 7 * 24 * time.Hour}
	f := newFixture(t, c)
	_, e := enroll(t, f, c, 1)
	if !e.Status.NotAfter.Time.Equal(f.now.Add(7 * 24 * time.Hour)) {
		t.Fatalf("notAfter %s, want now + 7d", e.Status.NotAfter)
	}
}

// forgeStatus 改写 Enrollment e 的 status，扮演对 enrollments/status 有写权限的网关（RFC 0002 §5.7 的失守网关）。
func (f *fixture) forgeStatus(e *clusterv1alpha1.Enrollment, mut func(*clusterv1alpha1.EnrollmentStatus)) {
	f.t.Helper()
	var cur clusterv1alpha1.Enrollment
	if err := f.c.Get(f.ctx, client.ObjectKeyFromObject(e), &cur); err != nil {
		f.t.Fatal(err)
	}
	mut(&cur.Status)
	if err := f.c.Status().Update(f.ctx, &cur); err != nil {
		f.t.Fatal(err)
	}
}

// selfSignedPEM 用 key 自签一张带 agent URI 的证书（伪造的 status.certificate）。
func selfSignedPEM(t *testing.T, key *ecdsa.PrivateKey, notBefore, notAfter time.Time) string {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42), Subject: pkix.Name{CommonName: "matr:agent"},
		NotBefore: notBefore, NotAfter: notAfter, URIs: []*url.URL{mustURL(t, agentURI)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// status 是不可信的输入：网关改写 Issued 的 Enrollment 的 status.certificate，或在 Enrollment 被回收后另建一个与记录
// 同名的 Enrollment、把它的 status 写成 Issued，身份记录都不变，之后凭那把钥匙的续期被拒，吊销也绕不过（RFC 0002
// §4.4 第 4 步、§5.7）。
func TestForgedStatusCertificateIsIgnored(t *testing.T) {
	far := 365 * 24 * time.Hour
	for name, tc := range map[string]struct {
		// forge 返回要写进 status.certificate 的证书链；revokedAt 是吊销时刻，伪造的有效期都在它之后。
		forge func(f *fixture, agentKey, attacker *ecdsa.PrivateKey, revokedAt time.Time) string
		// renewWithAgentKey 为真时续期证明用 agent 自己的私钥签（私钥泄漏之后），否则用攻击者的。
		renewWithAgentKey bool
		reason            string
	}{
		"self-signed with the attacker's key": {
			forge: func(f *fixture, _, attacker *ecdsa.PrivateKey, at time.Time) string {
				return selfSignedPEM(f.t, attacker, at.Add(time.Minute), at.Add(far))
			},
			reason: clusterv1alpha1.EnrollmentReasonProofInvalid,
		},
		"agent CA certificate for the attacker's key": {
			forge: func(f *fixture, _, attacker *ecdsa.PrivateKey, at time.Time) string {
				var c clusterv1alpha1.Cluster
				if err := f.c.Get(f.ctx, client.ObjectKey{Name: testClusterName}, &c); err != nil {
					f.t.Fatal(err)
				}
				leaf, err := issueAgentCertificate(f.pki.agent, &attacker.PublicKey, &c, pki.MaxAgentValidity, at.Add(time.Minute))
				if err != nil {
					f.t.Fatal(err)
				}
				return certificateChainPEM(leaf, f.pki.agent)
			},
			reason: clusterv1alpha1.EnrollmentReasonProofInvalid,
		},
		"the agent's key with a validity after the revocation": {
			forge: func(f *fixture, agentKey, _ *ecdsa.PrivateKey, at time.Time) string {
				return selfSignedPEM(f.t, agentKey, at.Add(time.Minute), at.Add(far))
			},
			renewWithAgentKey: true,
			reason:            clusterv1alpha1.EnrollmentReasonCertificateRevoked,
		},
	} {
		for _, recreate := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/recreated=%v", name, recreate), func(t *testing.T) {
				c := testCluster(clusterv1alpha1.ApprovalAutomatic)
				f := newFixture(t, c)
				agentKey, e := enroll(t, f, c, 1)
				f.now = f.now.Add(30 * time.Minute)
				revokedAt := f.now
				f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: revokedAt} })
				before := f.identity().secret.Data[clusterv1alpha1.AgentIdentityRecordsKey]
				if recreate {
					f.now = f.now.Add(EnrollmentRetention)
					if got := f.reconcile(e); got != nil {
						t.Fatalf("enrollment %s was not collected", got.Name)
					}
					again := &clusterv1alpha1.Enrollment{
						ObjectMeta: metav1.ObjectMeta{Namespace: e.Namespace, Name: e.Name},
						Spec:       *e.Spec.DeepCopy(),
					}
					f.create(again)
					e = again
				}
				attacker := newKey(t)
				forged := tc.forge(f, agentKey, attacker, revokedAt)
				f.forgeStatus(e, func(st *clusterv1alpha1.EnrollmentStatus) {
					st.Phase, st.Certificate, st.CompletionTime = clusterv1alpha1.EnrollmentPhaseIssued, forged, nil
				})
				f.reconcile(e)
				if after := f.identity().secret.Data[clusterv1alpha1.AgentIdentityRecordsKey]; !bytes.Equal(before, after) {
					t.Fatalf("a forged status rewrote the identity records:\nbefore %s\nafter  %s", before, after)
				}
				expectEvent(t, f.events, EventUntrustedCertificate)

				f.now = f.now.Add(2 * time.Minute)
				prover := attacker
				if tc.renewWithAgentKey {
					prover = agentKey
				}
				r := renewalEnrollment(t, requestID(9), prover, newKey(t))
				f.create(r)
				expectPhase(t, f.reconcile(r), clusterv1alpha1.EnrollmentPhaseDenied, tc.reason)
			})
		}
	}
}

// 合法的改正：另一个副本为同一个 CSR 签的那一张（当前 agent 中间 CA）留在了 status 里，记录照它改正序列号与有效期，
// 公钥不变，续期照常。
func TestSyncRecordFollowsTheOtherReplica(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	key, e := enroll(t, f, c, 1)
	recorded, _ := f.identity().recordOf(e.Name)
	twin, err := issueAgentCertificate(f.pki.agent, &key.PublicKey, c, pki.DefaultAgentValidity, f.now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	f.forgeStatus(e, func(st *clusterv1alpha1.EnrollmentStatus) {
		st.Certificate, st.SerialNumber = certificateChainPEM(twin, f.pki.agent), serialHex(twin)
	})
	f.reconcile(e)
	got, ok := f.identity().recordOf(e.Name)
	if !ok || got.Serial != serialHex(twin) || !got.NotBefore.Equal(twin.NotBefore) || !got.NotAfter.Equal(twin.NotAfter) {
		t.Fatalf("record %+v was not corrected to the certificate in the status (serial %s)", got, serialHex(twin))
	}
	if got.PublicKeyPEM != recorded.PublicKeyPEM || got.PublicKeySHA256 != recorded.PublicKeySHA256 {
		t.Fatal("the correction changed the recorded public key")
	}
	f.now = f.now.Add(16 * 24 * time.Hour)
	next := newKey(t)
	r := renewalEnrollment(t, requestID(2), key, next)
	f.create(r)
	verifyIssued(t, f, f.reconcile(r), next)
}

// 令牌的消费绑定到（请求 ID, 公钥）：消费它的 Enrollment 被回收之后，同一请求 ID 换一把钥匙重放被拒；合法的 agent
// 用身份 Secret 里存着的同一把钥匙重试照常签发（RFC 0002 §4.2 第 7 步与第 5–10 步之后的重试说明）。
func TestConsumedTokenReplay(t *testing.T) {
	t.Run("after the consuming enrollment was collected", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalAutomatic)
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		verifyIssued(t, f, f.reconcile(e), key)
		f.now = f.now.Add(EnrollmentRetention + time.Second)
		if got := f.reconcile(e); got != nil {
			t.Fatal("the consuming enrollment was not collected")
		}

		replay := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		f.create(replay)
		expectPhase(t, f.reconcile(replay), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
		expectEvent(t, f.events, EventTokenReplayed)
		f.now = f.now.Add(EnrollmentRetention + time.Second)
		if got := f.reconcile(replay); got != nil {
			t.Fatal("the replayed enrollment was not collected")
		}

		retry := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(retry)
		verifyIssued(t, f, f.reconcile(retry), key)
	})
	// 失守的网关不必等回收：另建一个同请求 ID、另一把钥匙的 Enrollment。原来那个照常等批准。
	t.Run("a second enrollment with the same request ID", func(t *testing.T) {
		c := testCluster(clusterv1alpha1.ApprovalManual)
		f := newFixture(t, c)
		tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Hour), token.DefaultTTL)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		f.create(ts, e)
		expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonManualApproval)
		dup := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		dup.Name += "x"
		f.create(dup)
		expectPhase(t, f.reconcile(dup), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed)
		f.setDecision(e, clusterv1alpha1.DecisionApproved)
		verifyIssued(t, f, f.reconcile(e), key)
	})
}

// “吊销并要求重新入网”之后：吊销之前签出的未用令牌作废；吊销之后签出的令牌入网，Automatic 也要人工批准；重新入网
// 之后吊销不再成立，之后的请求照常（RFC 0002 §4.5、§4.6 路径二第 3 步）。
func TestRevocationInvalidatesEarlierTokens(t *testing.T) {
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	enroll(t, f, c, 1)
	f.now = f.now.Add(time.Hour)
	early, s1 := issueToken(t, token.KindJoin, c, f.now, token.DefaultTTL)
	f.create(s1)
	f.now = f.now.Add(time.Minute)
	revokedAt := f.now
	f.setCluster(func(c *clusterv1alpha1.Cluster) { c.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: revokedAt} })
	f.now = f.now.Add(time.Minute)

	leaked := tokenEnrollment(t, early, clusterv1alpha1.EnrollmentInitial, requestID(2), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
	f.create(leaked)
	expectPhase(t, f.reconcile(leaked), clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonTokenInvalid)
	if token.ConsumedBy(f.tokenSecret(early)) != "" {
		t.Fatal("a token issued before the revocation was consumed")
	}

	fresh, s2 := issueToken(t, token.KindJoin, c, f.now, token.DefaultTTL)
	f.create(s2)
	key := newKey(t)
	e := tokenEnrollment(t, fresh, clusterv1alpha1.EnrollmentInitial, requestID(3), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(e)
	expectPhase(t, f.reconcile(e), clusterv1alpha1.EnrollmentPhaseAwaitingApproval, ReasonClusterRevoked)
	f.setDecision(e, clusterv1alpha1.DecisionApproved)
	if leaf := verifyIssued(t, f, f.reconcile(e), key); leaf.NotBefore.Before(revokedAt) {
		t.Fatalf("NotBefore %s precedes certificatesNotBefore %s", leaf.NotBefore, revokedAt)
	}

	f.now = f.now.Add(10 * time.Minute)
	enroll(t, f, c, 4)
}

// Cluster 的 watch 只放行 spec 变化与进入删除：集群控制器随心跳改写 status 时不重排。
func TestClusterChangedPredicate(t *testing.T) {
	base := testCluster(clusterv1alpha1.ApprovalManual)
	base.Generation = 3
	statusOnly := base.DeepCopy()
	meta.SetStatusCondition(&statusOnly.Status.Conditions, metav1.Condition{Type: clusterv1alpha1.ClusterAgentConnected,
		Status: metav1.ConditionTrue, Reason: "LeaseRenewed"})
	labeled := base.DeepCopy()
	labeled.Labels = map[string]string{"team": "a"}
	revoked := base.DeepCopy()
	revoked.Generation = 4
	revoked.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: time.Now()}
	deleting := base.DeepCopy()
	deleting.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	deleting.Finalizers = []string{"cluster.matrspace.com/cleanup"}
	for name, tc := range map[string]struct {
		obj  *clusterv1alpha1.Cluster
		want bool
	}{
		"status only":    {statusOnly, false},
		"labels only":    {labeled, false},
		"spec changed":   {revoked, true},
		"being deleted":  {deleting, true},
		"nothing at all": {base.DeepCopy(), false},
	} {
		if got := clusterChanged.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: tc.obj}); got != tc.want {
			t.Errorf("%s: Update = %v, want %v", name, got, tc.want)
		}
	}
	if !clusterChanged.Create(event.CreateEvent{Object: base}) || !clusterChanged.Delete(event.DeleteEvent{Object: base}) {
		t.Error("creates and deletes must pass")
	}
}
