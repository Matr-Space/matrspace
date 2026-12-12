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
	"errors"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

const wsOwner = "tenant.ws.0b6a43a4-1f0c-4c8e-9a6e-3f6e7b9b2d11"

func obj(apiVersion, kind, ns, name string, labels map[string]string, fields map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": kind}}
	for k, v := range fields {
		u.Object[k] = v
	}
	u.SetName(name)
	if ns != "" {
		u.SetNamespace(ns)
	}
	if labels != nil {
		u.SetLabels(labels)
	}
	return u
}

func owned(owner string, extra ...string) map[string]string {
	l := map[string]string{deliveryv1alpha1.LabelOwner: owner}
	for i := 0; i+1 < len(extra); i += 2 {
		l[extra[i]] = extra[i+1]
	}
	return l
}

func TestValidateContent(t *testing.T) {
	sys, ten := deliveryv1alpha1.BundleClassSystem, deliveryv1alpha1.BundleClassTenant
	ns := func(name string, labels map[string]string) *unstructured.Unstructured {
		return obj("v1", "Namespace", "", name, labels, nil)
	}
	ref := func(kind, name string) map[string]any {
		return map[string]any{"roleRef": map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": kind, "name": name}}
	}
	rb := func(ns, name, owner string, roleRef map[string]any) *unstructured.Unstructured {
		kind := "RoleBinding"
		if ns == "" {
			kind = "ClusterRoleBinding"
		}
		return obj("rbac.authorization.k8s.io/v1", kind, ns, name, owned(owner), roleRef)
	}
	member := ref("ClusterRole", "matr:role:workspace:admin")
	cases := []struct {
		name      string
		class     deliveryv1alpha1.BundleClass
		bd        string
		objs      []*unstructured.Unstructured
		wantOwner string
		wantErr   string
	}{
		{name: "system impersonation", class: sys, bd: "system.impersonation", wantOwner: "system.impersonation",
			objs: []*unstructured.Unstructured{
				obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:impersonator:console:groups:platform", nil, nil),
				obj("rbac.authorization.k8s.io/v1", "ClusterRoleBinding", "", "matr:impersonator:console:groups:platform", nil, nil),
			}},
		{name: "system guards with params", class: sys, bd: "system.guards", wantOwner: "system.guards",
			objs: []*unstructured.Unstructured{
				obj("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "matr-guard-tenant-namespaces", nil, nil),
				obj("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "", "matr-guard-tenant-namespaces", nil, nil),
				obj("v1", "ConfigMap", "matr-system", "matr-reserved-namespaces", nil, nil),
			}},
		{name: "empty registration", class: sys, bd: "system.registration", wantOwner: "system.registration"},
		{name: "tenant roles", class: ten, bd: "tenant.roles", wantOwner: "tenant.roles",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:role:global:viewer", owned("tenant.roles"), nil)}},
		{name: "tenant cluster", class: ten, bd: "tenant.cluster", wantOwner: "tenant.cluster",
			objs: []*unstructured.Unstructured{rb("", "matr:global:viewer", "tenant.cluster", ref("ClusterRole", "matr:role:global:viewer"))}},
		{name: "workspace shard", class: ten, bd: "tenant.ws.shop.0", wantOwner: wsOwner,
			objs: []*unstructured.Unstructured{
				ns("shop-web-dev", owned(wsOwner, names.LabelNamespaceOwner, "claim-1")),
				rb("shop-web-dev", "matr:workspace:admin", wsOwner, member),
				obj("v1", "ResourceQuota", "shop-web-dev", "matr-quota", owned(wsOwner), nil),
				obj("v1", "LimitRange", "shop-web-dev", "matr-limits", owned(wsOwner), nil),
				obj("networking.k8s.io/v1", "NetworkPolicy", "shop-web-dev", "matr-default", owned(wsOwner), nil),
			}},
		{name: "empty workspace shard", class: ten, bd: "tenant.ws.shop.0", wantOwner: ""},

		// 租户类按 BundleDeployment 名收窄种类（RFC 0002 §6.5 的切分表）。
		{name: "unknown tenant bundle deployment", class: ten, bd: "tenant.extra", wantErr: "none of"},
		{name: "binding in tenant roles", class: ten, bd: "tenant.roles",
			objs: []*unstructured.Unstructured{rb("", "matr:global:viewer", "tenant.roles", ref("ClusterRole", "matr:role:global:viewer"))}, wantErr: "not allowed"},
		{name: "role in tenant cluster", class: ten, bd: "tenant.cluster",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:role:global:x", nil, nil)}, wantErr: "not allowed"},
		{name: "role binding in tenant cluster", class: ten, bd: "tenant.cluster",
			objs: []*unstructured.Unstructured{rb("a", "x", "tenant.cluster", member)}, wantErr: "not allowed"},
		{name: "namespace in tenant cluster", class: ten, bd: "tenant.cluster",
			objs: []*unstructured.Unstructured{ns("a", map[string]string{names.LabelNamespaceOwner: "c"})}, wantErr: "not allowed"},
		{name: "cluster role in a workspace shard", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:role:global:x", owned(wsOwner), nil)}, wantErr: "not allowed"},
		{name: "cluster role binding in a workspace shard", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{rb("", "matr:global:x", wsOwner, ref("ClusterRole", "matr:role:global:x"))}, wantErr: "not allowed"},
		{name: "tenant binding to a built-in role", class: ten, bd: "tenant.cluster",
			objs: []*unstructured.Unstructured{rb("", "matr:global:x", "tenant.cluster", ref("ClusterRole", "cluster-admin"))}, wantErr: "must refer"},
		{name: "tenant binding to a Role", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{
				ns("a", owned(wsOwner, names.LabelNamespaceOwner, "c")),
				rb("a", "x", wsOwner, ref("Role", "matr:role:workspace:admin")),
			}, wantErr: "must refer"},
		{name: "tenant binding without a roleRef", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{
				ns("a", owned(wsOwner, names.LabelNamespaceOwner, "c")),
				rb("a", "x", wsOwner, nil),
			}, wantErr: "must refer"},
		// 企业空间分片里的对象只能在同一分片列出的命名空间里：命名空间规则表只看列出的 Namespace。
		{name: "binding in a namespace the shard does not declare", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{
				ns("a", owned(wsOwner, names.LabelNamespaceOwner, "c")),
				rb("someone-elses", "matr:workspace:admin", wsOwner, member),
			}, wantErr: "not declared"},
		{name: "network policy without any namespace", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{obj("networking.k8s.io/v1", "NetworkPolicy", "a", "p", owned(wsOwner), nil)}, wantErr: "not declared"},
		{name: "system role binding outside declared namespaces is fine", class: sys, bd: "system.impersonation", wantOwner: "system.impersonation",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "RoleBinding", "env-a", "matr:impersonator:console:environment", nil, ref("ClusterRole", "matr:impersonator:console:environment"))}},

		{name: "component class", class: deliveryv1alpha1.BundleClassComponent, bd: "component.x", wantErr: "not applied"},
		{name: "name does not match class", class: sys, bd: "tenant.roles", wantErr: "does not match class"},
		{name: "malformed shard name", class: ten, bd: "tenant.ws.shop", wantErr: "malformed"},
		{name: "namespace in system content", class: sys, bd: "system.admin",
			objs: []*unstructured.Unstructured{ns("x", nil)}, wantErr: "not allowed"},
		{name: "configmap in tenant content", class: ten, bd: "tenant.roles",
			objs: []*unstructured.Unstructured{obj("v1", "ConfigMap", "a", "b", nil, nil)}, wantErr: "not allowed"},
		{name: "wrong version", class: ten, bd: "tenant.roles",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1beta1", "ClusterRole", "", "matr:role:global:x", nil, nil)}, wantErr: "not allowed"},
		{name: "cluster-scoped with namespace", class: sys, bd: "system.admin",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "ClusterRole", "kube-system", "matr:x", nil, nil)}, wantErr: "scope"},
		{name: "namespaced without namespace", class: sys, bd: "system.admin",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "RoleBinding", "", "matr:x", nil, nil)}, wantErr: "scope"},
		{name: "tenant cluster role outside matr:role:", class: ten, bd: "tenant.roles",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "cluster-admin", nil, nil)}, wantErr: "must be named"},
		{name: "duplicate", class: ten, bd: "tenant.roles",
			objs: []*unstructured.Unstructured{
				obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:role:global:x", nil, nil),
				obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:role:global:x", nil, nil),
			}, wantErr: "twice"},
		{name: "owner label of another source", class: ten, bd: "tenant.roles",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "matr:role:global:x", owned("tenant.cluster"), nil)}, wantErr: "differs"},
		{name: "shard object without owner label", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{ns("a", map[string]string{names.LabelNamespaceOwner: "c"})}, wantErr: "must carry"},
		{name: "shard objects disagree on owner", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{
				ns("a", owned(wsOwner, names.LabelNamespaceOwner, "c")),
				rb("a", "matr:workspace:admin", "tenant.ws.other", member),
			}, wantErr: "differs"},
		{name: "namespace without claim", class: ten, bd: "tenant.ws.shop.0",
			objs: []*unstructured.Unstructured{ns("a", owned(wsOwner))}, wantErr: "carries no"},
		{name: "generateName", class: sys, bd: "system.admin",
			objs: []*unstructured.Unstructured{func() *unstructured.Unstructured {
				u := obj("rbac.authorization.k8s.io/v1", "ClusterRole", "", "x", nil, nil)
				u.SetGenerateName("x-")
				return u
			}()}, wantErr: "generateName"},
		{name: "bad namespace name", class: sys, bd: "system.admin",
			objs: []*unstructured.Unstructured{obj("rbac.authorization.k8s.io/v1", "RoleBinding", "Bad_NS", "x", nil, nil)}, wantErr: "namespace"},
		{name: "nil object", class: sys, bd: "system.admin", objs: []*unstructured.Unstructured{nil}, wantErr: "null"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, owner, err := ValidateContent(c.class, c.bd, c.objs)
			if c.wantErr != "" {
				if err == nil || !errors.Is(err, ErrInvalidContent) || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want ErrInvalidContent containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if owner != c.wantOwner {
				t.Fatalf("owner = %q, want %q", owner, c.wantOwner)
			}
			for _, u := range out {
				if owner != "" && u.GetLabels()[deliveryv1alpha1.LabelOwner] != owner {
					t.Errorf("%s: owner label = %q", RefOf(u), u.GetLabels()[deliveryv1alpha1.LabelOwner])
				}
			}
		})
	}
}

func TestValidateContentSanitizes(t *testing.T) {
	in := obj("v1", "Namespace", "", "shop-web-dev", map[string]string{
		names.LabelNamespaceOwner:            "claim-1",
		"matrspace.com/workspace":            "shop",
		"pod-security.kubernetes.io/enforce": "baseline",
		"app.kubernetes.io/managed-by":       "matrspace",
		deliveryv1alpha1.LabelOwner:          wsOwner,
	}, map[string]any{"spec": map[string]any{"finalizers": []any{"kubernetes"}}, "status": map[string]any{"phase": "Active"}})
	in.SetAnnotations(map[string]string{"matrspace.com/project-uid": "p1", "example.com/note": "x"})
	in.SetResourceVersion("42")
	in.SetUID("u1")
	in.SetFinalizers([]string{"f"})
	rb := obj("rbac.authorization.k8s.io/v1", "RoleBinding", "shop-web-dev", "matr:workspace:admin", owned(wsOwner, "app.kubernetes.io/managed-by", "matrspace"),
		map[string]any{"roleRef": map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "matr:role:workspace:admin"}})
	rb.SetResourceVersion("7")
	rb.SetManagedFields(nil)
	rb.Object["metadata"].(map[string]any)["managedFields"] = []any{map[string]any{"manager": "x"}}

	out, _, err := ValidateContent(deliveryv1alpha1.BundleClassTenant, "tenant.ws.shop.0", []*unstructured.Unstructured{in, rb})
	if err != nil {
		t.Fatal(err)
	}
	ns := out[0]
	if _, ok := ns.Object["status"]; ok {
		t.Error("status kept")
	}
	if _, ok := ns.Object["spec"]; ok {
		t.Error("namespace spec kept")
	}
	if ns.GetResourceVersion() != "" || ns.GetUID() != "" || len(ns.GetFinalizers()) != 0 {
		t.Error("server metadata kept")
	}
	if _, ok := ns.GetLabels()["app.kubernetes.io/managed-by"]; ok {
		t.Error("non-platform label kept on the namespace")
	}
	if _, ok := ns.GetAnnotations()["example.com/note"]; ok {
		t.Error("non-platform annotation kept on the namespace")
	}
	for _, k := range []string{names.LabelNamespaceOwner, "matrspace.com/workspace", "pod-security.kubernetes.io/enforce", deliveryv1alpha1.LabelOwner} {
		if _, ok := ns.GetLabels()[k]; !ok {
			t.Errorf("platform label %s dropped", k)
		}
	}
	if out[1].GetLabels()["app.kubernetes.io/managed-by"] != "matrspace" {
		t.Error("labels of non-namespace objects must be kept")
	}
	if out[1].GetResourceVersion() != "" || out[1].GetManagedFields() != nil {
		t.Error("server metadata kept on the role binding")
	}
	if in.GetResourceVersion() != "42" {
		t.Error("input was modified")
	}
}

func TestPlatformKey(t *testing.T) {
	for k, want := range map[string]bool{
		"matrspace.com/owner":                true,
		"delivery.matrspace.com/owner":       true,
		"pod-security.kubernetes.io/enforce": true,
		"pod-security.kubernetes.io":         false,
		"notmatrspace.com/x":                 false,
		"matrspace.com.evil.io/x":            false,
		"kubernetes.io/metadata.name":        false,
		"owner":                              false,
	} {
		if got := platformKey(k); got != want {
			t.Errorf("platformKey(%q) = %v, want %v", k, got, want)
		}
	}
}

func TestWorkspaceName(t *testing.T) {
	for in, want := range map[string]string{
		"tenant.ws.shop.0":     "shop",
		"tenant.ws.a-b.12":     "a-b",
		"tenant.ws.shop":       "",
		"tenant.ws..0":         "",
		"tenant.roles":         "",
		"system.impersonation": "",
	} {
		if got := workspaceName(in); got != want {
			t.Errorf("workspaceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRefString(t *testing.T) {
	got := []string{
		ObjectRef{Version: "v1", Kind: "Namespace", Name: "a"}.String(),
		ObjectRef{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "RoleBinding", Namespace: "a", Name: "b"}.String(),
	}
	want := []string{"core/Namespace a", "rbac.authorization.k8s.io/RoleBinding a/b"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
