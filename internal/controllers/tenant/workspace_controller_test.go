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

package tenant

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		tenantv1alpha1.AddToScheme, clusterv1alpha1.AddToScheme, corev1.AddToScheme, rbacv1.AddToScheme,
	} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithStatusSubresource(&tenantv1alpha1.Workspace{}, &tenantv1alpha1.Project{}).Build()
}

func TestWorkspaceCreatesNamespace(t *testing.T) {
	ctx := context.Background()
	c := newClient(t, &tenantv1alpha1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "shop", Generation: 1}})
	r := &WorkspaceReconciler{Client: c}
	for _, n := range []string{"shop", "missing"} {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: n}}); err != nil {
			t.Fatal(err)
		}
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: "matr-ws-shop"}, &ns); err != nil {
		t.Fatal(err)
	}
	if ns.Labels[tenantv1alpha1.LabelWorkspace] != "shop" {
		t.Fatalf("labels %v", ns.Labels)
	}
	var ws tenantv1alpha1.Workspace
	_ = c.Get(ctx, types.NamespacedName{Name: "shop"}, &ws)
	if ws.Status.Namespace != "matr-ws-shop" || !meta.IsStatusConditionTrue(ws.Status.Conditions, ReadyCondition) {
		t.Fatalf("status %+v", ws.Status)
	}
	if len(ws.Finalizers) != 1 {
		t.Fatalf("finalizer missing: %v", ws.Finalizers)
	}
}

func TestProjectEnvironments(t *testing.T) {
	ctx := context.Background()
	hub := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "host", UID: "hub-uid"},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub, ClusterID: "c-1"}}
	ws := &tenantv1alpha1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "shop"}}
	proj := &tenantv1alpha1.Project{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "matr-ws-shop", UID: "p-uid", Generation: 1},
		Spec: tenantv1alpha1.ProjectSpec{Environments: []tenantv1alpha1.ProjectEnvironment{
			{Name: "dev", Cluster: "host"},
			{Name: "bad", Cluster: "host", Namespace: "kube-system"},
			{Name: "nowhere", Cluster: "missing"},
		}},
	}
	taken := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "taken"}}
	c := newClient(t, hub, ws, proj, taken)
	r := &ProjectReconciler{Client: c}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "matr-ws-shop", Name: "web"}}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: "shop-web-dev"}, &ns); err != nil {
		t.Fatalf("environment namespace: %v", err)
	}
	if ns.Labels[tenantv1alpha1.LabelProjectEnvironment] != "true" || ns.Annotations[tenantv1alpha1.AnnotationProjectUID] != "p-uid" {
		t.Fatalf("namespace metadata %+v", ns.ObjectMeta)
	}
	for _, name := range []string{BindingAdmins, BindingViewers, BindingImpersonator} {
		var rb rbacv1.RoleBinding
		if err := c.Get(ctx, types.NamespacedName{Namespace: "shop-web-dev", Name: name}, &rb); err != nil {
			t.Fatalf("role binding %s: %v", name, err)
		}
	}
	var got tenantv1alpha1.Project
	_ = c.Get(ctx, req.NamespacedName, &got)
	phases := map[string]string{}
	for _, e := range got.Status.Environments {
		phases[e.Name] = e.Phase
	}
	if phases["dev"] != "Ready" || phases["bad"] != "Failed" || phases["nowhere"] != "Failed" {
		t.Fatalf("phases %v", phases)
	}
	if meta.IsStatusConditionTrue(got.Status.Conditions, ReadyCondition) {
		t.Fatal("project with failed environments must not be Ready")
	}

	// 去掉 dev 环境：命名空间被删除。
	got.Spec.Environments = got.Spec.Environments[1:]
	if err := c.Update(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: "shop-web-dev"}, &ns); err == nil {
		t.Fatal("removed environment namespace still exists")
	}
	// 不认领别人的命名空间。
	_ = c.Get(ctx, req.NamespacedName, &got)
	got.Spec.Environments = []tenantv1alpha1.ProjectEnvironment{{Name: "x", Cluster: "host", Namespace: "taken"}}
	if err := c.Update(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	_ = c.Get(ctx, req.NamespacedName, &got)
	if got.Status.Environments[0].Phase != "Failed" {
		t.Fatalf("foreign namespace claimed: %+v", got.Status.Environments)
	}
}

func TestEnvironmentNamespaceRules(t *testing.T) {
	if got := EnvironmentNamespace("shop", "web", tenantv1alpha1.ProjectEnvironment{Name: "dev"}); got != "shop-web-dev" {
		t.Fatal(got)
	}
	for ns, want := range map[string]bool{"default": true, "matr-platform": true, "kube-system": true, "cilium-secrets": true, "shop-web-dev": false} {
		if ReservedNamespace(ns) != want {
			t.Fatalf("ReservedNamespace(%s) != %v", ns, want)
		}
	}
}
