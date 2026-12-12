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

package apply

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

func testBD() *deliveryv1alpha1.BundleDeployment {
	return &deliveryv1alpha1.BundleDeployment{
		ObjectMeta: metav1.ObjectMeta{Name: "tenant.ws.shop.0", Generation: 7},
		Spec: deliveryv1alpha1.BundleDeploymentSpec{
			Class: deliveryv1alpha1.BundleClassTenant,
			Epoch: opsv1alpha1.EpochRef{Sequence: 2, ID: "e"},
			Source: deliveryv1alpha1.BundleSource{Generated: &deliveryv1alpha1.GeneratedSource{
				Digest: "sha256:" + strings.Repeat("b", 64), Encoding: deliveryv1alpha1.EncodingGzipJSON,
			}},
		},
	}
}

func TestFillStatusApplied(t *testing.T) {
	bd := testBD()
	now := metav1.NewTime(time.Unix(1800000000, 0))
	var st deliveryv1alpha1.BundleDeploymentStatus
	FillStatus(&st, bd, Result{Applied: true, Complete: true, Objects: 5,
		Conflicts:          []Failure{{Object: "core/Namespace shop-a", Message: "NamespaceOwnedElsewhere: x"}},
		NamespacesDeleting: []string{"z", "y"}, NamespacesDeleted: []string{"x"}}, nil, now)
	if st.Phase != deliveryv1alpha1.BundleDeploymentApplied || st.AppliedGeneration != 7 || st.AppliedDigest != bd.Spec.Source.Generated.Digest ||
		st.AppliedEpoch == nil || *st.AppliedEpoch != bd.Spec.Epoch || st.LastAppliedTime == nil || st.ObservedGeneration != 7 {
		t.Fatalf("applied fields: %+v", st)
	}
	if !meta.IsStatusConditionTrue(st.Conditions, deliveryv1alpha1.ConditionApplied) || !meta.IsStatusConditionTrue(st.Conditions, deliveryv1alpha1.ConditionReady) {
		t.Fatal("Applied and Ready must be true")
	}
	c := meta.FindStatusCondition(st.Conditions, deliveryv1alpha1.ConditionConflict)
	if c == nil || c.Status != metav1.ConditionTrue || !strings.Contains(c.Message, "core/Namespace shop-a") {
		t.Fatalf("Conflict condition must name the namespace: %+v", c)
	}
	if st.Namespaces == nil || fmt.Sprint(st.Namespaces.Deleting) != "[y z]" || fmt.Sprint(st.Namespaces.Deleted) != "[x]" {
		t.Fatalf("namespaces: %+v", st.Namespaces)
	}
}

// TestFillStatusTightenOnly：只做了第一步的结果不能让 hub 以为这一版已应用。
func TestFillStatusTightenOnly(t *testing.T) {
	bd := testBD()
	prev := "sha256:" + strings.Repeat("a", 64)
	st := deliveryv1alpha1.BundleDeploymentStatus{AppliedGeneration: 6, AppliedDigest: prev}
	FillStatus(&st, bd, Result{Applied: true, Objects: 5}, nil, metav1.Now())
	if st.Phase != deliveryv1alpha1.BundleDeploymentApplying || st.AppliedGeneration != 6 || st.AppliedDigest != prev || st.LastAppliedTime != nil {
		t.Fatalf("a tighten-only result must not move the applied version: %+v", st)
	}
	for _, c := range []string{deliveryv1alpha1.ConditionApplied, deliveryv1alpha1.ConditionReady} {
		if cond := meta.FindStatusCondition(st.Conditions, c); cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != ReasonApplying {
			t.Fatalf("%s: %+v", c, cond)
		}
	}
	// 随后的完整应用才写 applied*。
	FillStatus(&st, bd, Result{Applied: true, Complete: true, Objects: 5}, nil, metav1.Now())
	if st.Phase != deliveryv1alpha1.BundleDeploymentApplied || st.AppliedGeneration != 7 || !meta.IsStatusConditionTrue(st.Conditions, deliveryv1alpha1.ConditionReady) {
		t.Fatalf("complete apply: %+v", st)
	}
}

func TestFillStatusFailedKeepsAppliedVersion(t *testing.T) {
	bd := testBD()
	st := deliveryv1alpha1.BundleDeploymentStatus{AppliedGeneration: 6, AppliedDigest: "sha256:" + strings.Repeat("a", 64)}
	var failures []Failure
	for i := range 15 {
		failures = append(failures, Failure{Object: fmt.Sprintf("rbac.authorization.k8s.io/RoleBinding n/%d", i), Message: strings.Repeat("é", 600)})
	}
	FillStatus(&st, bd, Result{Objects: 20, Failed: 15, Failures: failures}, nil, metav1.Now())
	if st.AppliedGeneration != 6 || st.Phase != deliveryv1alpha1.BundleDeploymentFailed {
		t.Fatalf("a failed apply must not move the applied version: %+v", st)
	}
	if len(st.Failures) != maxFailures {
		t.Fatalf("failures = %d, want %d", len(st.Failures), maxFailures)
	}
	for _, f := range st.Failures {
		if len(f.Message) > maxMessageBytes || !utf8.ValidString(f.Message) {
			t.Fatalf("message not truncated on a rune boundary: %d bytes", len(f.Message))
		}
	}
	if st.Summary.Failed != 15 || st.Summary.Ready != 5 {
		t.Fatalf("summary %+v", st.Summary)
	}
	if meta.IsStatusConditionTrue(st.Conditions, deliveryv1alpha1.ConditionApplied) {
		t.Fatal("Applied must be false")
	}
	if size(&st) > maxStatusBytes {
		t.Fatalf("status is %d bytes", size(&st))
	}
}

func TestFillStatusInvalidContent(t *testing.T) {
	var st deliveryv1alpha1.BundleDeploymentStatus
	FillStatus(&st, testBD(), Result{Objects: 3}, invalidf("bad"), metav1.Now())
	c := meta.FindStatusCondition(st.Conditions, deliveryv1alpha1.ConditionApplied)
	if c == nil || c.Reason != ReasonInvalidContent || st.Summary.Failed != 3 {
		t.Fatalf("invalid content: %+v %+v", c, st.Summary)
	}
}

func TestFillStatusSizeBudget(t *testing.T) {
	var many []string
	for i := range 400 {
		many = append(many, fmt.Sprintf("%s-%040d", "ns", i))
	}
	var st deliveryv1alpha1.BundleDeploymentStatus
	FillStatus(&st, testBD(), Result{Applied: true, NamespacesDeleting: many, NamespacesDeleted: many}, nil, metav1.Now())
	if size(&st) > maxStatusBytes {
		t.Fatalf("status is %d bytes, over %d", size(&st), maxStatusBytes)
	}
	if len(st.Namespaces.Deleting) == 0 || len(st.Namespaces.Deleting) > maxNamespaces {
		t.Fatalf("deleting list: %d", len(st.Namespaces.Deleting))
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("short"); got != "short" {
		t.Fatal(got)
	}
	long := strings.Repeat("中", 400)
	got := truncate(long)
	if len(got) > maxMessageBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncate: %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
}
