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
	"errors"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/builtin"
	"matrspace.com/matrspace/internal/rbac/names"
)

func TestProfileOf(t *testing.T) {
	cluster := func(typ clusterv1alpha1.ClusterType, p clusterv1alpha1.PrivilegeProfile) *clusterv1alpha1.Cluster {
		c := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c"}, Spec: clusterv1alpha1.ClusterSpec{Type: typ}}
		if p != "" {
			c.Spec.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: p}
		}
		return c
	}
	for _, tc := range []struct {
		c    *clusterv1alpha1.Cluster
		want Profile
		err  bool
	}{
		{cluster(clusterv1alpha1.ClusterTypeHub, ""), ProfileHub, false},
		{cluster(clusterv1alpha1.ClusterTypeSelfBuilt, ""), ProfileFull, false},
		{cluster(clusterv1alpha1.ClusterTypeManaged, ""), ProfileFull, false},
		{cluster(clusterv1alpha1.ClusterTypeManaged, clusterv1alpha1.PrivilegeProfileFull), ProfileFull, false},
		{cluster(clusterv1alpha1.ClusterTypeManaged, clusterv1alpha1.PrivilegeProfileRestricted), "", true},
		{cluster("Other", ""), "", true},
	} {
		got, err := ProfileOf(tc.c)
		if got != tc.want || (err != nil) != tc.err {
			t.Errorf("ProfileOf(%s/%v) = %q, %v", tc.c.Spec.Type, tc.c.Spec.Agent, got, err)
		}
		if tc.c.Spec.Agent != nil && tc.c.Spec.Agent.PrivilegeProfile == clusterv1alpha1.PrivilegeProfileRestricted && !errors.Is(err, ErrUnsupportedProfile) {
			t.Errorf("Restricted: err = %v, want ErrUnsupportedProfile", err)
		}
	}
}

func TestBucket(t *testing.T) {
	// FNV-1a 32 位的公开测试向量："a" → 0xe40c292c，"foobar" → 0xbf9cf968。
	for _, tc := range []struct {
		ns      string
		buckets int
		want    int
	}{
		{"a", 1, 0}, {"a", 8, 0x2c & 7}, {"foobar", 16, 0x68 & 15}, {"foobar", 1 << 10, 0x968 & 1023},
	} {
		if got := Bucket(tc.ns, tc.buckets); got != tc.want {
			t.Errorf("Bucket(%q, %d) = %d, want %d", tc.ns, tc.buckets, got, tc.want)
		}
	}
	// 翻倍时每个命名空间要么留在原桶，要么去 b+n。
	for i := range 1000 {
		ns := fmt.Sprintf("ns-%d", i)
		for n := 1; n <= 64; n *= 2 {
			b, b2 := Bucket(ns, n), Bucket(ns, 2*n)
			if b2 != b && b2 != b+n {
				t.Fatalf("%s: bucket %d of %d moved to %d of %d", ns, b, n, b2, 2*n)
			}
		}
	}
	for _, bad := range []int{0, -1, 3, 6, 100} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Bucket(_, %d) did not panic", bad)
				}
			}()
			Bucket("x", bad)
		}()
	}
}

func TestIsReservedNamespace(t *testing.T) {
	for ns, want := range map[string]bool{
		"default": true, "kube-system": true, "kube-public": true, "matr-system": true, "matr-capi-prod": true,
		"shop-web": false, "kubernetes": false, "matrix": false, "defaults": false,
	} {
		if got := IsReservedNamespace(ns); got != want {
			t.Errorf("IsReservedNamespace(%q) = %v", ns, got)
		}
	}
}

func toU(t testing.TB, o runtime.Object, gvk string) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: m}
	gv, kind, _ := strings.Cut(gvk, " ")
	u.SetAPIVersion(gv)
	u.SetKind(kind)
	return u
}

func group(name string) rbacv1.Subject {
	return rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: name}
}

func crole(t testing.TB, name string, r []rbacv1.PolicyRule) *unstructured.Unstructured {
	return toU(t, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: r}, "rbac.authorization.k8s.io/v1 ClusterRole")
}

func crb(t testing.TB, name, role string, subjects ...rbacv1.Subject) *unstructured.Unstructured {
	return toU(t, &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name},
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}, Subjects: subjects},
		"rbac.authorization.k8s.io/v1 ClusterRoleBinding")
}

func rb(t testing.TB, ns, name, role string, subjects ...rbacv1.Subject) *unstructured.Unstructured {
	return toU(t, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}, Subjects: subjects},
		"rbac.authorization.k8s.io/v1 RoleBinding")
}

func namespace(t testing.TB, name string, labels map[string]string) *unstructured.Unstructured {
	return toU(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}, "v1 Namespace")
}

// envNamespace 是企业空间 ws 的项目 project 的一个环境命名空间，带 tenancy 规格 §6.5 的标签。
func envNamespace(t testing.TB, name, ws, project string) *unstructured.Unstructured {
	return namespace(t, name, map[string]string{
		names.LabelNamespaceOwner: "claim-" + name, "pod-security.kubernetes.io/enforce": "baseline",
		tenantv1alpha1.LabelWorkspace: ws, tenantv1alpha1.LabelProject: project,
	})
}

// fixture 用内置目录拼一份合格的渲染结果：集群 prod，企业空间 shop 的项目 web 有一个环境命名空间。
func fixture(t testing.TB, p Profile) (Input, *Output) {
	t.Helper()
	c, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	cluster := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod"}}
	out := &Output{}
	for _, r := range c.Roles {
		level := r.Kind.Level().Name()
		role := names.MemberRole(level, r.Name)
		out.Roles = append(out.Roles, crole(t, role, c.MemberRules(r)))
		switch level {
		case names.LevelGlobal:
			out.ClusterBindings = append(out.ClusterBindings, crb(t, names.MemberBinding(level, r.Name), role, group(names.GlobalGroup(r.Name))))
		case names.LevelCluster:
			out.ClusterBindings = append(out.ClusterBindings, crb(t, names.MemberBinding(level, r.Name), role, group(names.ClusterGroup("prod", r.Name))))
		}
		if r.Spec.BindClusterAdmin && p == ProfileFull {
			subject := names.GlobalGroup(r.Name)
			if level == names.LevelCluster {
				subject = names.ClusterGroup("prod", r.Name)
			}
			out.AdminObjects = append(out.AdminObjects, crb(t, names.MemberAdminBinding(level, r.Name), names.ClusterAdmin, group(subject)))
		}
	}
	const ns = "shop-web-prod"
	shard := WorkspaceShard{
		Workspace: "shop", WorkspaceUID: "5f0e4b8a-9d6c-4f1e-8a3b-2c7d9e0f1a2b",
		Objects: []*unstructured.Unstructured{
			envNamespace(t, ns, "shop", "web"),
			rb(t, ns, "matr:workspace:admin", "matr:role:workspace:admin", group(names.WorkspaceGroup("shop", "admin")), group(names.GlobalGroup("platform-admin"))),
			rb(t, ns, "matr:project:developer", "matr:role:project:developer", group(names.ProjectGroup("shop", "web", "developer"))),
		},
	}
	for _, u := range shard.Objects {
		setLabel(u, deliveryv1alpha1.LabelOwner, shard.Owner())
	}
	out.Workspaces = []WorkspaceShard{shard}
	out.ImpersonationGroups = map[string][]string{
		names.ShardPlatform:             {names.Authenticated, names.GlobalGroup("platform-admin"), names.GlobalGroup("platform-viewer"), names.ClusterGroup("prod", "admin")},
		names.WorkspaceShard("shop", 0): {names.WorkspaceGroup("shop", "admin"), names.ProjectGroup("shop", "web", "developer")},
	}
	if p == ProfileHub {
		out.HubEnvironmentNamespaces = []string{ns}
	}
	return Input{Cluster: cluster, Profile: p}, out
}

// setLabel 给对象加一个标签。
func setLabel(u *unstructured.Unstructured, key, value string) {
	labels := u.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[key] = value
	u.SetLabels(labels)
}

func TestValidateFixture(t *testing.T) {
	for _, p := range []Profile{ProfileFull, ProfileHub} {
		in, out := fixture(t, p)
		if err := out.Validate(in); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestValidateRejects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile Profile
		mutate  func(t testing.TB, o *Output)
		want    string
	}{
		{"role not flat", ProfileFull, func(t testing.TB, o *Output) {
			o.Roles[0].Object["aggregationRule"] = map[string]any{"clusterRoleSelectors": []any{}}
		}, "aggregationRule"},
		{"aggregation label", ProfileFull, func(t testing.TB, o *Output) {
			o.Roles[0].SetLabels(map[string]string{"rbac.authorization.k8s.io/aggregate-to-admin": "true"})
		}, "aggregation label"},
		{"role with a bad name", ProfileFull, func(t testing.TB, o *Output) { o.Roles[0].SetName("cluster-admin") }, "matr:role:"},
		{"write role in tenant.roles", ProfileFull, func(t testing.TB, o *Output) {
			o.Roles = append(o.Roles, crole(t, "matr:role:global:editor", rules(rule("", "configmaps", "update"))))
		}, "SystemAdmin"},
		{"role kind", ProfileFull, func(t testing.TB, o *Output) { o.Roles[0].SetKind("Role") }, "not a ClusterRole"},
		{"duplicate role", ProfileFull, func(t testing.TB, o *Output) { o.Roles = append(o.Roles, o.Roles[0].DeepCopy()) }, "twice"},
		{"binding to a missing role", ProfileFull, func(t testing.TB, o *Output) {
			o.ClusterBindings = append(o.ClusterBindings, crb(t, "matr:global:ghost", "matr:role:global:ghost", group(names.GlobalGroup("ghost"))))
		}, "not in tenant.roles"},
		{"binding to another role", ProfileFull, func(t testing.TB, o *Output) {
			o.ClusterBindings = append(o.ClusterBindings, crb(t, "matr:global:platform-viewer", "matr:role:global:platform-admin", group(names.GlobalGroup("platform-viewer"))))
		}, "must refer to"},
		{"binding to a user", ProfileFull, func(t testing.TB, o *Output) {
			o.ClusterBindings[0] = crb(t, o.ClusterBindings[0].GetName(), "matr:role:"+strings.TrimPrefix(o.ClusterBindings[0].GetName(), "matr:"),
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "alice"})
		}, "not one of the groups"},
		{"cluster binding for another cluster", ProfileFull, func(t testing.TB, o *Output) {
			o.ClusterBindings = append(o.ClusterBindings, crb(t, "matr:cluster:viewer", "matr:role:cluster:viewer", group(names.ClusterGroup("staging", "viewer"))))
		}, "not one of the groups"},
		{"admin objects on hub", ProfileHub, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects, crb(t, "matr:admin:global:platform-admin", names.ClusterAdmin, group(names.GlobalGroup("platform-admin"))))
		}, "Hub cluster"},
		{"cluster-admin to a service account", ProfileFull, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects, crb(t, "matr:admin:global:ops", names.ClusterAdmin,
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "x", Namespace: "kube-system"}))
		}, "not one of the groups"},
		{"admin binding to cluster-admin under a role name", ProfileFull, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects, crb(t, "matr:global:ops", names.ClusterAdmin, group(names.GlobalGroup("ops"))))
		}, "must refer to"},
		{"admin binding without its role", ProfileFull, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects, crb(t, "matr:global:ops", "matr:role:global:ops", group(names.GlobalGroup("ops"))))
		}, "not in system.admin"},
		{"read-only role in system.admin", ProfileFull, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects, crole(t, "matr:role:global:reader", rules(rule("", "pods", "get"))))
		}, "belongs to Tenant"},
		{"role in tenant.roles and system.admin", ProfileFull, func(t testing.TB, o *Output) {
			// 同名的角色带写进了 system.admin，只读的那份还留在 tenant.roles：两个应用器写同一个对象。
			name := "matr:role:global:platform-viewer"
			o.AdminObjects = append(o.AdminObjects, crole(t, name, rules(rule("", "configmaps", "get", "update"))))
		}, "in both system.admin and tenant.roles"},
		{"binding in tenant.cluster and system.admin", ProfileFull, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects,
				crb(t, "matr:global:platform-viewer", "matr:role:global:platform-viewer", group(names.GlobalGroup("platform-viewer"))),
				crole(t, "matr:role:global:platform-viewer", rules(rule("", "configmaps", "get", "update"))))
		}, `ClusterRoleBinding "matr:global:platform-viewer" is in both`},
		{"admin object kind", ProfileFull, func(t testing.TB, o *Output) {
			o.AdminObjects = append(o.AdminObjects, namespace(t, "x", nil))
		}, "not allowed"},
		{"shard kind", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects,
				toU(t, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "shop-web-prod"}}, "v1 Secret"))
		}, "not allowed in a workspace shard"},
		{"shard object outside its namespaces", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, rb(t, "kube-system", "matr:workspace:admin", "matr:role:workspace:admin", group(names.WorkspaceGroup("shop", "admin"))))
		}, "not in a namespace of this shard"},
		{"reserved namespace", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, namespace(t, "kube-system", map[string]string{names.LabelNamespaceOwner: "x", "pod-security.kubernetes.io/enforce": "baseline"}))
		}, "reserved"},
		{"namespace without owner", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, namespace(t, "shop-web-dev", nil))
		}, "no matrspace.com/owner"},
		{"namespace without enforce", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, namespace(t, "shop-web-dev", map[string]string{names.LabelNamespaceOwner: "x"}))
		}, "no pod-security.kubernetes.io/enforce"},
		{"namespace in two shards", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces = append(o.Workspaces, WorkspaceShard{Workspace: "other", WorkspaceUID: "u2",
				Objects: []*unstructured.Unstructured{envNamespace(t, "shop-web-prod", "other", "web")}})
		}, "in both"},
		{"namespace of another workspace", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, envNamespace(t, "other-web-prod", "other", "web"))
		}, "want \"shop\""},
		{"namespace without a project", ProfileFull, func(t testing.TB, o *Output) {
			n := envNamespace(t, "shop-web-dev", "shop", "web")
			labels := n.GetLabels()
			delete(labels, tenantv1alpha1.LabelProject)
			n.SetLabels(labels)
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, n)
		}, tenantv1alpha1.LabelProject},
		{"duplicate shard", ProfileFull, func(t testing.TB, o *Output) { o.Workspaces = append(o.Workspaces, o.Workspaces[0]) }, "twice"},
		{"shard without uid", ProfileFull, func(t testing.TB, o *Output) { o.Workspaces[0].WorkspaceUID = "" }, "owner label"},
		{"shard object without the owner label", ProfileFull, func(t testing.TB, o *Output) {
			// 应用器只能从内容里拿到企业空间 UID：不带归属标签的分片在成员集群上整个不应用。
			labels := o.Workspaces[0].Objects[1].GetLabels()
			delete(labels, deliveryv1alpha1.LabelOwner)
			o.Workspaces[0].Objects[1].SetLabels(labels)
		}, `carries delivery.matrspace.com/owner=""`},
		{"shard object owned by another workspace", ProfileFull, func(t testing.TB, o *Output) {
			setLabel(o.Workspaces[0].Objects[0], deliveryv1alpha1.LabelOwner, names.TenantWorkspaceOwner("another-uid"))
		}, "want \"tenant.ws.5f0e4b8a"},
		{"shard objects owned by the bundle deployment name", ProfileFull, func(t testing.TB, o *Output) {
			for _, u := range o.Workspaces[0].Objects {
				setLabel(u, deliveryv1alpha1.LabelOwner, o.Workspaces[0].Name())
			}
		}, "want \"tenant.ws.5f0e4b8a"},
		{"shard binding to another workspace's group", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, rb(t, "shop-web-prod", "matr:workspace:viewer", "matr:role:workspace:viewer", group(names.WorkspaceGroup("other", "viewer"))))
		}, "workspace shop"},
		{"global group on a project binding", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, rb(t, "shop-web-prod", "matr:project:viewer", "matr:role:project:viewer",
				group(names.ProjectGroup("shop", "web", "viewer")), group(names.GlobalGroup("platform-admin"))))
		}, "is not the group of role viewer"},
		{"project binding for another project", ProfileFull, func(t testing.TB, o *Output) {
			// 编译器把 api 项目的组放进了 web 项目的命名空间。
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, rb(t, "shop-web-prod", "matr:project:viewer", "matr:role:project:viewer",
				group(names.ProjectGroup("shop", "api", "viewer"))))
		}, "project web"},
		{"workspace binding to another role's group", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, rb(t, "shop-web-prod", "matr:workspace:viewer", "matr:role:workspace:viewer",
				group(names.WorkspaceGroup("shop", "admin"))))
		}, "is not the group of role viewer"},
		{"shard binding to a missing role", ProfileFull, func(t testing.TB, o *Output) {
			o.Workspaces[0].Objects = append(o.Workspaces[0].Objects, rb(t, "shop-web-prod", "matr:project:ghost", "matr:role:project:ghost", group(names.ProjectGroup("shop", "web", "ghost"))))
		}, "not in tenant.roles"},
		{"system group in a shard", ProfileFull, func(t testing.TB, o *Output) {
			o.ImpersonationGroups[names.ShardPlatform] = append(o.ImpersonationGroups[names.ShardPlatform], "system:masters")
		}, "does not belong"},
		{"empty shard", ProfileFull, func(t testing.TB, o *Output) { o.ImpersonationGroups["ws:empty"] = nil }, "0 names"},
		{"environment bindings on a full cluster", ProfileFull, func(t testing.TB, o *Output) {
			o.HubEnvironmentNamespaces = []string{"shop-web-prod"}
		}, "only for Hub"},
		{"hub environment in matr-platform", ProfileHub, func(t testing.TB, o *Output) {
			o.HubEnvironmentNamespaces = append(o.HubEnvironmentNamespaces, "matr-platform")
		}, "reserved"},
		{"hub environment outside the shards", ProfileHub, func(t testing.TB, o *Output) {
			o.HubEnvironmentNamespaces = append(o.HubEnvironmentNamespaces, "monitoring")
		}, "not a namespace of any workspace shard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, out := fixture(t, tc.profile)
			tc.mutate(t, out)
			err := out.Validate(in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
	in, out := fixture(t, ProfileFull)
	in.Profile = "Restricted"
	if err := out.Validate(in); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("Restricted: %v", err)
	}
}

func TestValidateImpersonationGroups(t *testing.T) {
	ok := map[string][]string{
		"platform":       {names.Authenticated, names.GlobalGroup("viewer"), names.ClusterGroup("c", "admin")},
		"ws:shop":        {names.WorkspaceGroup("shop", "member")},
		"ws:shop:1":      {names.ProjectGroup("shop", "web", "developer")},
		"ws:platform":    {names.WorkspaceGroup("platform", "admin")}, // 名为 platform 的企业空间不与平台分片撞名（K-25）
		"ws:a-b":         {names.ProjectGroup("a-b", "c", "d")},
		"ws:shop:100000": {names.WorkspaceGroup("shop", "x")},
	}
	if err := ValidateImpersonationGroups(ok); err != nil {
		t.Fatal(err)
	}
	for name, groups := range map[string]map[string][]string{
		"bad shard":                   {"workspace:shop": {names.WorkspaceGroup("shop", "a")}},
		"shard index zero":            {"ws:shop:0": {names.WorkspaceGroup("shop", "a")}},
		"shard index leading zero":    {"ws:shop:01": {names.WorkspaceGroup("shop", "a")}},
		"bad workspace":               {"ws:Shop": {names.WorkspaceGroup("shop", "a")}},
		"workspace group in platform": {"platform": {names.WorkspaceGroup("shop", "a")}},
		"global group in ws":          {"ws:shop": {names.GlobalGroup("a")}},
		"other workspace":             {"ws:shop": {names.WorkspaceGroup("other", "a")}},
		"authenticated in ws":         {"ws:shop": {names.Authenticated}},
		"system group":                {"platform": {"system:authenticated"}},
		"not a group":                 {"platform": {"matr:proxy"}},
		"duplicate":                   {"platform": {names.Authenticated, names.Authenticated}},
		"empty":                       {"platform": {}},
		"too many":                    {"ws:shop": manyGroups(MaxShardNames + 1)},
	} {
		if err := ValidateImpersonationGroups(groups); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func manyGroups(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = names.WorkspaceGroup("shop", fmt.Sprintf("r%d", i))
	}
	return out
}

func TestValidateHubEnvironmentNamespaces(t *testing.T) {
	if err := ValidateHubEnvironmentNamespaces([]string{"a", "shop-web-prod"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"kube-system"}, {"matr-platform"}, {"default"}, {"Bad"}, {"a", "a"}, {""}} {
		if err := ValidateHubEnvironmentNamespaces(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
