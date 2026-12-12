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

package compile

import (
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/builtin"
	"matrspace.com/matrspace/internal/rbac/names"
)

// catalogSnapshot 返回只含内置目录（模板与四种角色）的 Snapshot：目录按 builtin.Objects 写到 hub 上的样子，
// 再按 API 的 Go 类型解码，与 hub 编译控制器从缓存里读到的相同。
func catalogSnapshot(t testing.TB) *Snapshot {
	t.Helper()
	cat, err := builtin.Load()
	if err != nil {
		t.Fatalf("builtin.Load: %v", err)
	}
	objs, err := cat.Objects()
	if err != nil {
		t.Fatalf("Objects: %v", err)
	}
	s := &Snapshot{}
	for _, u := range objs {
		var into any
		switch builtin.Kind(u.GetKind()) {
		case builtin.KindRoleTemplate:
			s.Templates = append(s.Templates, iamv1alpha1.RoleTemplate{})
			into = &s.Templates[len(s.Templates)-1]
		case builtin.KindGlobalRole:
			s.GlobalRoles = append(s.GlobalRoles, iamv1alpha1.GlobalRole{})
			into = &s.GlobalRoles[len(s.GlobalRoles)-1]
		case builtin.KindMemberClusterRole:
			s.MemberClusterRoles = append(s.MemberClusterRoles, iamv1alpha1.MemberClusterRole{})
			into = &s.MemberClusterRoles[len(s.MemberClusterRoles)-1]
		case builtin.KindWorkspaceRole:
			s.WorkspaceRoles = append(s.WorkspaceRoles, iamv1alpha1.WorkspaceRole{})
			into = &s.WorkspaceRoles[len(s.WorkspaceRoles)-1]
		case builtin.KindProjectRole:
			s.ProjectRoles = append(s.ProjectRoles, iamv1alpha1.ProjectRole{})
			into = &s.ProjectRoles[len(s.ProjectRoles)-1]
		default:
			t.Fatalf("unexpected kind %q", u.GetKind())
		}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(u.Object, into, true); err != nil {
			t.Fatalf("decode %s %q: %v", u.GetKind(), u.GetName(), err)
		}
	}
	return s
}

// fixture 往 Snapshot 里加租户对象。UID 由名字确定地算出，便于黄金文件稳定。
type fixture struct {
	t testing.TB
	s *Snapshot
}

func newFixture(t testing.TB) *fixture { return &fixture{t: t, s: catalogSnapshot(t)} }

func clusterUID(name string) types.UID { return types.UID("uid-cluster-" + name) }

func projectUID(ws, name string) types.UID { return types.UID("uid-project-" + ws + "-" + name) }

func (f *fixture) cluster(name string, typ clusterv1alpha1.ClusterType, id string) *clusterv1alpha1.Cluster {
	f.s.Clusters = append(f.s.Clusters, clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: clusterUID(name)},
		Spec:       clusterv1alpha1.ClusterSpec{Type: typ, ClusterID: id},
	})
	return &f.s.Clusters[len(f.s.Clusters)-1]
}

func (f *fixture) clusterObj(name string) *clusterv1alpha1.Cluster {
	for i := range f.s.Clusters {
		if f.s.Clusters[i].Name == name {
			return &f.s.Clusters[i]
		}
	}
	f.t.Fatalf("cluster %q not in fixture", name)
	return nil
}

func (f *fixture) workspace(name string, clusters ...string) {
	f.s.Workspaces = append(f.s.Workspaces, tenantv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("uid-ws-" + name)},
		Spec:       tenantv1alpha1.WorkspaceSpec{Clusters: clusters},
		Status:     tenantv1alpha1.WorkspaceStatus{Namespace: names.WorkspaceNamespace(name)},
	})
}

// env 是测试里的一个环境：名字、集群、可选的命名空间。
type env struct{ name, cluster, namespace string }

// project 加一个项目：每个环境在 status 里记下集群当前的 UID，并为它建好 NamespaceClaim（项目控制器正常
// 工作后的样子）。
func (f *fixture) project(ws, name string, envs ...env) *tenantv1alpha1.Project {
	p := tenantv1alpha1.Project{
		ObjectMeta: metav1.ObjectMeta{Namespace: names.WorkspaceNamespace(ws), Name: name, UID: projectUID(ws, name)},
	}
	p.Status.HubNamespace = names.ProjectHubNamespace(string(p.UID))
	for _, e := range envs {
		pe := tenantv1alpha1.ProjectEnvironment{Name: e.name, Cluster: e.cluster, Namespace: e.namespace}
		p.Spec.Environments = append(p.Spec.Environments, pe)
		ns := environmentNamespace(ws, name, &pe)
		cl := f.clusterObj(e.cluster)
		claim := tenantv1alpha1.NamespaceClaimName(cl.Spec.ClusterID, ns)
		p.Status.Environments = append(p.Status.Environments, tenantv1alpha1.ProjectEnvironmentStatus{
			Name: e.name, Cluster: e.cluster, ClusterUID: string(cl.UID), Namespace: ns, Claim: claim,
		})
		f.claim(e.cluster, ns, ws, name, p.UID)
	}
	f.s.Projects = append(f.s.Projects, p)
	return &f.s.Projects[len(f.s.Projects)-1]
}

func (f *fixture) claim(cluster, ns, ws, project string, uid types.UID) *tenantv1alpha1.NamespaceClaim {
	cl := f.clusterObj(cluster)
	name := tenantv1alpha1.NamespaceClaimName(cl.Spec.ClusterID, ns)
	f.s.NamespaceClaims = append(f.s.NamespaceClaims, tenantv1alpha1.NamespaceClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("uid-claim-" + name)},
		Spec: tenantv1alpha1.NamespaceClaimSpec{
			Cluster:   tenantv1alpha1.ClaimCluster{Name: cluster, ClusterID: cl.Spec.ClusterID, UID: string(cl.UID)},
			Namespace: ns,
			Project:   tenantv1alpha1.ClaimProject{Workspace: ws, Name: project, UID: string(uid)},
		},
	})
	return &f.s.NamespaceClaims[len(f.s.NamespaceClaims)-1]
}

func subjects(users ...string) []iamv1alpha1.Subject {
	out := make([]iamv1alpha1.Subject, len(users))
	for i, u := range users {
		out[i] = iamv1alpha1.Subject{Kind: iamv1alpha1.SubjectUser, Name: u}
	}
	return out
}

func bindingSpec(role string, users ...string) iamv1alpha1.RoleBindingSpec {
	return iamv1alpha1.RoleBindingSpec{RoleRef: iamv1alpha1.RoleRef{Name: role}, Subjects: subjects(users...)}
}

func (f *fixture) grb(name, role string, users ...string) {
	f.s.GlobalRoleBindings = append(f.s.GlobalRoleBindings, iamv1alpha1.GlobalRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: bindingSpec(role, users...),
	})
}

// mcrb 加一个已由绑定状态控制器写好 clusterUID 的 MemberClusterRoleBinding。
func (f *fixture) mcrb(cluster, name, role string, users ...string) *iamv1alpha1.MemberClusterRoleBinding {
	b := iamv1alpha1.MemberClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: names.ClusterNamespace(cluster), Name: name},
		Spec:       bindingSpec(role, users...),
	}
	b.Status.ClusterUID = string(clusterUID(cluster))
	f.s.MemberClusterRoleBindings = append(f.s.MemberClusterRoleBindings, b)
	return &f.s.MemberClusterRoleBindings[len(f.s.MemberClusterRoleBindings)-1]
}

func (f *fixture) wrb(ws, name, role string, users ...string) {
	f.s.WorkspaceRoleBindings = append(f.s.WorkspaceRoleBindings, iamv1alpha1.WorkspaceRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: names.WorkspaceNamespace(ws), Name: name}, Spec: bindingSpec(role, users...),
	})
}

func (f *fixture) prb(ws, project, name, role string, users ...string) {
	f.s.ProjectRoleBindings = append(f.s.ProjectRoleBindings, iamv1alpha1.ProjectRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: names.ProjectHubNamespace(string(projectUID(ws, project))), Name: name},
		Spec:       bindingSpec(role, users...),
	})
}

// 标准场景里两个集群的 ID：hub 沿用 alpha.1 的 c-<12 位十六进制>，成员集群是 UUIDv4（RFC 0002 §4.1）。
const (
	hubClusterID    = "c-0a1b2c3d4e5f"
	memberClusterID = "6f1c0e2a-4b7d-4c3e-9a8b-1d2e3f405162"
)

// standardFixture 是黄金文件用的场景：hub（Hub 类型，名字 host）与一个完整档的纳管集群 prod；企业空间 shop
// 授权两者，lab 不写 spec.clusters（只有 hub）；三个项目覆盖两个集群上的环境，api 的删除策略是 Delete，并有一个
// 已移除、声明还在的环境；prod 上另有一条项目已不存在的残留声明。全部内置角色在至少一个作用域里被绑定。
func standardFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.cluster(clusterv1alpha1.HubClusterName, clusterv1alpha1.ClusterTypeHub, hubClusterID)
	f.cluster("prod", clusterv1alpha1.ClusterTypeManaged, memberClusterID)
	f.workspace("shop", clusterv1alpha1.HubClusterName, "prod")
	f.workspace("lab")

	f.project("shop", "web", env{"dev", clusterv1alpha1.HubClusterName, ""}, env{"prod", "prod", ""})
	api := f.project("shop", "api", env{"prod", "prod", "api-prod"})
	api.Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
	f.claim("prod", "shop-api-old", "shop", "api", api.UID) // 已从 spec 移除，等待显式删除
	api.Status.Environments = append(api.Status.Environments, tenantv1alpha1.ProjectEnvironmentStatus{
		Name: "old", Cluster: "prod", ClusterUID: string(clusterUID("prod")), Namespace: "shop-api-old",
	})
	f.project("lab", "demo", env{"dev", clusterv1alpha1.HubClusterName, ""})
	f.claim("prod", "gone-prod", "shop", "gone", "uid-project-shop-gone") // 项目已删除的残留声明

	f.grb("admins", iamv1alpha1.GlobalRolePlatformAdmin, "root")
	f.grb("auditors", iamv1alpha1.GlobalRolePlatformViewer, "auditor")
	f.mcrb("prod", "prod-admins", "admin", "ops")
	f.mcrb(clusterv1alpha1.HubClusterName, "host-viewers", "viewer", "sre")
	f.wrb("shop", "shop-admins", "admin", "alice")
	f.wrb("shop", "shop-members", "member", "bob")
	f.wrb("lab", "lab-viewers", "viewer", "carol")
	f.prb("shop", "web", "web-devs", "developer", "bob")
	f.prb("shop", "api", "api-viewers", "viewer", "dave")
	f.prb("lab", "demo", "demo-admins", "admin", "erin")
	return f
}

func compileFixture(t *testing.T, s *Snapshot) *Compiled {
	t.Helper()
	c, err := Compile(s, DefaultOptions())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return c
}

func mustCluster(t *testing.T, c *Compiled, name string) *ClusterProducts {
	t.Helper()
	p, err := c.Cluster(name)
	if err != nil {
		t.Fatalf("Cluster(%q): %v", name, err)
	}
	return p
}

func mustHub(t *testing.T, c *Compiled) *HubProducts {
	t.Helper()
	h, err := c.Hub()
	if err != nil {
		t.Fatalf("Hub: %v", err)
	}
	return h
}

// groupSubjectNames 返回绑定里的组主体名。
func groupSubjectNames(subjects []rbacv1.Subject) []string {
	var out []string
	for _, s := range subjects {
		if s.Kind == rbacv1.GroupKind {
			out = append(out, s.Name)
		}
	}
	return out
}
