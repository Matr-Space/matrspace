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
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

type fakeProber struct{ p Probe }

func (f fakeProber) Probe(context.Context) (Probe, error) { return f.p, nil }

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := clusterv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithStatusSubresource(&clusterv1alpha1.Cluster{}).Build()
}

func TestHubClusterGetsIDNamespaceAndStatus(t *testing.T) {
	hub := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "host", Generation: 1},
		Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub},
	}
	c := newClient(t, hub)
	r := &ClusterReconciler{
		Client: c,
		Prober: fakeProber{Probe{Version: "v1.36.6", Nodes: 1, Ready: 1, Minor: 36, MinorOkay: true}},
		Now:    func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
	ctx := context.Background()
	res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "host"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != ProbeInterval {
		t.Fatalf("hub should be re-probed, got %+v", res)
	}
	var got clusterv1alpha1.Cluster
	if err := c.Get(ctx, types.NamespacedName{Name: "host"}, &got); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Spec.ClusterID, "c-") || len(got.Spec.ClusterID) != 14 {
		t.Fatalf("unexpected cluster ID %q", got.Spec.ClusterID)
	}
	if got.Status.KubernetesVersion != "v1.36.6" || got.Status.ReadyNodeCount != 1 {
		t.Fatalf("unexpected status %+v", got.Status)
	}
	if !meta.IsStatusConditionTrue(got.Status.Conditions, clusterv1alpha1.ClusterReady) ||
		!meta.IsStatusConditionTrue(got.Status.Conditions, clusterv1alpha1.ClusterImpersonationReady) {
		t.Fatalf("conditions not true: %+v", got.Status.Conditions)
	}
	if cond := meta.FindStatusCondition(got.Status.Conditions, clusterv1alpha1.ClusterImpersonationReady); cond.Reason != clusterv1alpha1.ImpersonationReasonConstrained {
		t.Fatalf("want reason %s, got %+v", clusterv1alpha1.ImpersonationReasonConstrained, cond)
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: "matr-cluster-host"}, &ns); err != nil {
		t.Fatalf("cluster namespace: %v", err)
	}
	if ns.Labels[clusterv1alpha1.LabelClusterName] != "host" {
		t.Fatalf("cluster namespace labels %v", ns.Labels)
	}

	// 再调谐一次：集群 ID 不变。
	id := got.Spec.ClusterID
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "host"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: "host"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.ClusterID != id {
		t.Fatalf("cluster ID changed from %s to %s", id, got.Spec.ClusterID)
	}
}

func TestOldVersionAndUnsupportedType(t *testing.T) {
	ctx := context.Background()
	hub := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "host"}, Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub}}
	managed := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge"}, Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged}}
	c := newClient(t, hub, managed)
	r := &ClusterReconciler{Client: c, Prober: fakeProber{Probe{Version: "v1.35.2", Nodes: 1, Ready: 1, Minor: 35}}}
	for _, n := range []string{"host", "edge", "missing"} {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: n}}); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	var got clusterv1alpha1.Cluster
	_ = c.Get(ctx, types.NamespacedName{Name: "host"}, &got)
	if cond := meta.FindStatusCondition(got.Status.Conditions, clusterv1alpha1.ClusterImpersonationReady); cond == nil ||
		cond.Status != metav1.ConditionFalse || cond.Reason != clusterv1alpha1.ImpersonationReasonConstrainedUnavailable {
		t.Fatalf("want False/%s, got %+v", clusterv1alpha1.ImpersonationReasonConstrainedUnavailable, cond)
	}
	_ = c.Get(ctx, types.NamespacedName{Name: "edge"}, &got)
	if cond := meta.FindStatusCondition(got.Status.Conditions, clusterv1alpha1.ClusterReady); cond == nil || cond.Reason != "NotSupported" {
		t.Fatalf("want NotSupported, got %+v", cond)
	}
}

func TestHubRegistration(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	h := &HubRegistration{Client: c, Name: "host"}
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var got clusterv1alpha1.Cluster
	if err := c.Get(ctx, types.NamespacedName{Name: "host"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Type != clusterv1alpha1.ClusterTypeHub || got.Spec.Impersonation.Mode != clusterv1alpha1.ImpersonationConstrained {
		t.Fatalf("unexpected spec %+v", got.Spec)
	}
	// 已有时不改。
	got.Spec.DisplayName = "renamed"
	if err := c.Update(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	_ = c.Get(ctx, types.NamespacedName{Name: "host"}, &got)
	if got.Spec.DisplayName != "renamed" {
		t.Fatal("registration overwrote an existing cluster")
	}
}
