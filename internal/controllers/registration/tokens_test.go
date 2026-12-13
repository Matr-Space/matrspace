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
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
	"matrspace.com/matrspace/internal/scheme"
)

type tokenFixture struct {
	t   *testing.T
	ctx context.Context
	now time.Time
	c   client.Client
	r   *TokenReconciler
}

func newTokenFixture(t *testing.T, objs ...client.Object) *tokenFixture {
	t.Helper()
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithStatusSubresource(&clusterv1alpha1.Enrollment{}).Build()
	f := &tokenFixture{t: t, ctx: context.Background(), now: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC), c: c}
	f.r = &TokenReconciler{Client: c, Tokens: c, APIReader: c, Now: func() time.Time { return f.now }}
	return f
}

func (f *tokenFixture) reconcile(name string) ctrl.Result {
	f.t.Helper()
	res, err := f.r.Reconcile(f.ctx, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: names.RegistrationNamespace, Name: name}})
	if err != nil {
		f.t.Fatalf("Reconcile %s: %v", name, err)
	}
	return res
}

func (f *tokenFixture) exists(name string) bool {
	f.t.Helper()
	err := f.c.Get(f.ctx, client.ObjectKey{Namespace: names.RegistrationNamespace, Name: name}, &corev1.Secret{})
	if err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

func annotate(s *corev1.Secret, kv ...string) *corev1.Secret {
	if s.Annotations == nil {
		s.Annotations = map[string]string{}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		s.Annotations[kv[i]] = kv[i+1]
	}
	return s
}

func TestTokenReconciler(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	c := testCluster(clusterv1alpha1.ApprovalManual)

	t.Run("valid token is kept until it expires", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now.Add(-time.Hour), token.DefaultTTL)
		f := newTokenFixture(t, c, s)
		res := f.reconcile(tok.SecretName())
		if !f.exists(tok.SecretName()) || res.RequeueAfter != 23*time.Hour {
			t.Fatalf("exists %v, requeue %s; want kept and requeued at expiry", f.exists(tok.SecretName()), res.RequeueAfter)
		}
		f.now = now.Add(23 * time.Hour)
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("expired token was kept")
		}
	})
	t.Run("failures", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
		f := newTokenFixture(t, c, annotate(s, token.AnnotationFailures, "5"))
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("token with 5 failures was kept")
		}
	})
	t.Run("corrupted failure count", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
		f := newTokenFixture(t, c, annotate(s, token.AnnotationFailures, "many"))
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("token with a corrupted failure count was kept")
		}
	})
	t.Run("newer token supersedes older ones", func(t *testing.T) {
		old1, s1 := issueToken(t, token.KindJoin, c, now.Add(-2*time.Hour), token.DefaultTTL)
		old2, s2 := issueToken(t, token.KindJoin, c, now.Add(-time.Hour), token.DefaultTTL)
		used, s3 := issueToken(t, token.KindJoin, c, now.Add(-90*time.Minute), token.DefaultTTL)
		recov, s4 := issueToken(t, token.KindRecovery, c, now.Add(-3*time.Hour), token.DefaultTTL)
		fresh, s5 := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
		f := newTokenFixture(t, c, s1, s2, annotate(s3, token.AnnotationConsumedBy, requestID(1)), s4, s5)
		f.reconcile(fresh.SecretName())
		for name, want := range map[string]bool{
			old1.SecretName(): false, old2.SecretName(): false, // 未消费的旧 join token 作废
			used.SecretName():  true, // 已消费的留到到期
			recov.SecretName(): true, // 恢复令牌另成一组
			fresh.SecretName(): true,
		} {
			if f.exists(name) != want {
				t.Errorf("%s exists = %v, want %v", name, !want, want)
			}
		}
	})
	t.Run("older token deletes itself", func(t *testing.T) {
		old, s1 := issueToken(t, token.KindJoin, c, now.Add(-time.Hour), token.DefaultTTL)
		_, s2 := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
		f := newTokenFixture(t, c, s1, s2)
		f.reconcile(old.SecretName())
		if f.exists(old.SecretName()) {
			t.Fatal("superseded token was kept")
		}
	})
	t.Run("consumed token waits for its enrollment", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now.Add(-2*token.DefaultTTL), token.DefaultTTL)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		e.Status.Phase = clusterv1alpha1.EnrollmentPhaseAwaitingApproval
		f := newTokenFixture(t, c, annotate(s, token.AnnotationConsumedBy, requestID(1),
			token.AnnotationConsumedByKey, requestKeyFingerprint(e)), e)
		if res := f.reconcile(tok.SecretName()); !f.exists(tok.SecretName()) || res.RequeueAfter != consumerRecheck {
			t.Fatal("expired token was deleted while its enrollment awaits approval")
		}
		var cur clusterv1alpha1.Enrollment
		_ = f.c.Get(f.ctx, client.ObjectKeyFromObject(e), &cur)
		cur.Status.Phase = clusterv1alpha1.EnrollmentPhaseIssued
		if err := f.c.Status().Update(f.ctx, &cur); err != nil {
			t.Fatal(err)
		}
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("expired token was kept after its enrollment completed")
		}
	})
	// 同请求 ID、另一把钥匙的 Enrollment 不是消费者（重放，会被拒绝），留不住到期的令牌。
	t.Run("a replayed enrollment does not hold the token", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now.Add(-2*token.DefaultTTL), token.DefaultTTL)
		consumer := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		replay := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		replay.Name += "x"
		f := newTokenFixture(t, c, annotate(s, token.AnnotationConsumedBy, requestID(1),
			token.AnnotationConsumedByKey, requestKeyFingerprint(consumer)), replay)
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("an enrollment with the consumer's request ID but another key kept the expired token")
		}
	})
	t.Run("consumed token of a collected enrollment", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now.Add(-2*token.DefaultTTL), token.DefaultTTL)
		f := newTokenFixture(t, c, annotate(s, token.AnnotationConsumedBy, requestID(1)))
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("expired consumed token was kept")
		}
	})
	t.Run("consumed token before expiry", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now.Add(-time.Hour), token.DefaultTTL)
		f := newTokenFixture(t, c, annotate(s, token.AnnotationConsumedBy, requestID(1)))
		if res := f.reconcile(tok.SecretName()); !f.exists(tok.SecretName()) || res.RequeueAfter != 23*time.Hour {
			t.Fatal("consumed token was not kept until expiry")
		}
	})
	t.Run("cluster removed", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
		f := newTokenFixture(t, s)
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("token of a missing cluster was kept")
		}
	})
	t.Run("cluster recreated", func(t *testing.T) {
		old := c.DeepCopy()
		old.UID = "older-uid"
		tok, s := issueToken(t, token.KindJoin, old, now, token.DefaultTTL)
		f := newTokenFixture(t, c, s)
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("token of a recreated cluster was kept")
		}
	})
	// “吊销并要求重新入网”之后，之前签出的令牌一并作废；之后签出的照常保留。已消费的也不等到期（检查点 1 的复核
	// S1）：消费它的 Enrollment 完结或已被回收即删除，还在处理中的等它完结（Enrollment 控制器会因吊销拒绝它）。
	t.Run("revocation", func(t *testing.T) {
		revoked := c.DeepCopy()
		revoked.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: now.Add(-30 * time.Minute)}
		before, s1 := issueToken(t, token.KindRecovery, revoked, now.Add(-time.Hour), token.DefaultTTL)
		after, s2 := issueToken(t, token.KindJoin, revoked, now.Add(-10*time.Minute), token.DefaultTTL)
		used, s3 := issueToken(t, token.KindJoin, revoked, now.Add(-2*time.Hour), 7*24*time.Hour)
		usedAfter, s4 := issueToken(t, token.KindRecovery, revoked, now.Add(-5*time.Minute), token.DefaultTTL)
		f := newTokenFixture(t, revoked, s1, s2, annotate(s3, token.AnnotationConsumedBy, requestID(1)),
			annotate(s4, token.AnnotationConsumedBy, requestID(2)))
		for _, name := range []string{before.SecretName(), after.SecretName(), used.SecretName(), usedAfter.SecretName()} {
			f.reconcile(name)
		}
		for name, want := range map[string]bool{
			before.SecretName(): false, after.SecretName(): true,
			used.SecretName(): false, usedAfter.SecretName(): true,
		} {
			if f.exists(name) != want {
				t.Errorf("%s exists = %v, want %v", name, !want, want)
			}
		}
	})
	t.Run("consumed token issued before the revocation waits for its enrollment", func(t *testing.T) {
		revoked := c.DeepCopy()
		revoked.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: now.Add(-30 * time.Minute)}
		tok, s := issueToken(t, token.KindJoin, revoked, now.Add(-2*time.Hour), 7*24*time.Hour)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		e.Status.Phase = clusterv1alpha1.EnrollmentPhaseApproved
		f := newTokenFixture(t, revoked, annotate(s, token.AnnotationConsumedBy, requestID(1),
			token.AnnotationConsumedByKey, requestKeyFingerprint(e)), e)
		if res := f.reconcile(tok.SecretName()); !f.exists(tok.SecretName()) || res.RequeueAfter != consumerRecheck {
			t.Fatal("the token was deleted while its enrollment is still being processed")
		}
		var cur clusterv1alpha1.Enrollment
		_ = f.c.Get(f.ctx, client.ObjectKeyFromObject(e), &cur)
		cur.Status.Phase, cur.Status.Reason = clusterv1alpha1.EnrollmentPhaseDenied, clusterv1alpha1.EnrollmentReasonCertificateRevoked
		if err := f.c.Status().Update(f.ctx, &cur); err != nil {
			t.Fatal(err)
		}
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("a consumed token issued before the revocation was kept after its enrollment completed")
		}
	})
	t.Run("consumed token of a removed cluster", func(t *testing.T) {
		tok, s := issueToken(t, token.KindJoin, c, now.Add(-time.Hour), token.DefaultTTL)
		f := newTokenFixture(t, annotate(s, token.AnnotationConsumedBy, requestID(1)))
		f.reconcile(tok.SecretName())
		if f.exists(tok.SecretName()) {
			t.Fatal("a consumed token of a missing cluster was kept until it expires")
		}
	})
	t.Run("malformed token secret", func(t *testing.T) {
		_, s := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
		s.Data[token.KeySecretHash] = []byte("plaintext")
		f := newTokenFixture(t, c, s)
		f.reconcile(s.Name)
		if f.exists(s.Name) {
			t.Fatal("malformed token secret was kept")
		}
	})
	t.Run("host tokens are not ours", func(t *testing.T) {
		host := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: "ht-0123456789",
				Labels: map[string]string{token.LabelKind: "host"}},
			Type: "matrspace.com/host-enrollment-token",
		}
		f := newTokenFixture(t, host)
		f.reconcile(host.Name)
		if !f.exists(host.Name) {
			t.Fatal("a host token was deleted")
		}
	})
}

// Cluster 的事件映射到该集群的令牌（吊销、删除之后及时回收），别的集群与主机令牌不在其中。
func TestClusterTokens(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	c := testCluster(clusterv1alpha1.ApprovalManual)
	other := c.DeepCopy()
	other.Name, other.UID = "other", "other-uid"
	mine1, s1 := issueToken(t, token.KindJoin, c, now, token.DefaultTTL)
	mine2, s2 := issueToken(t, token.KindRecovery, c, now, token.DefaultTTL)
	_, s3 := issueToken(t, token.KindJoin, other, now, token.DefaultTTL)
	host := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: "ht-0123456789",
			Labels: map[string]string{token.LabelKind: "host", token.LabelCluster: c.Name}},
		Type: "matrspace.com/host-enrollment-token",
	}
	f := newTokenFixture(t, c, s1, s2, s3, host)
	got := map[string]bool{}
	for _, req := range f.r.clusterTokens(f.ctx, c) {
		got[req.Name] = true
	}
	if len(got) != 2 || !got[mine1.SecretName()] || !got[mine2.SecretName()] {
		t.Fatalf("clusterTokens = %v, want %s and %s", got, mine1.SecretName(), mine2.SecretName())
	}
}
