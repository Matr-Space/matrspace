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
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// baseFixture 是一个完整档集群 prod、一个授权它的企业空间 shop、项目 web 在 prod 上一个环境，内置角色各绑一次。
func baseFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.cluster("prod", clusterv1alpha1.ClusterTypeManaged, memberClusterID)
	f.workspace("shop", "prod")
	f.project("shop", "web", env{"prod", "prod", ""})
	f.grb("admins", iamv1alpha1.GlobalRolePlatformAdmin, "root")
	f.mcrb("prod", "prod-viewers", "viewer", "sre")
	f.wrb("shop", "shop-viewers", "viewer", "carol")
	f.prb("shop", "web", "web-devs", "developer", "bob")
	return f
}

func shardContent(shards []GroupShard) []string {
	var out []string
	for _, s := range shards {
		out = append(out, s.Groups...)
	}
	slices.Sort(out)
	return out
}

func objectNames[T metav1.Object](objs []T) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o.GetName()
		if ns := o.GetNamespace(); ns != "" {
			out[i] = ns + "/" + out[i]
		}
	}
	return out
}

// TestInUse：只为在用的（作用域, 角色）生成产物，在用的判定与网关组展开采信绑定的条件一致（tenancy 规格 §6.3、
// §11.2）。每个用例在基础场景上改一处，核对对应的组从 hub 与 prod 的组清单里消失。
func TestInUse(t *testing.T) {
	baseline := func(t *testing.T) []string {
		c := compileFixture(t, baseFixture(t).s)
		return shardContent(mustHub(t, c).GroupShards)
	}(t)
	want := []string{
		"matr:authenticated", "matr:cluster:prod:viewer", "matr:global:platform-admin",
		"matr:project:shop:web:developer", "matr:workspace:shop:viewer",
	}
	if !reflect.DeepEqual(baseline, want) {
		t.Fatalf("baseline hub groups = %v, want %v", baseline, want)
	}

	now := metav1.Now()
	for _, tc := range []struct {
		name   string
		modify func(f *fixture)
		gone   []string
	}{
		{"deleting GlobalRoleBinding", func(f *fixture) { f.s.GlobalRoleBindings[0].DeletionTimestamp = &now }, ss("matr:global:platform-admin")},
		{"GlobalRoleBinding to a missing role", func(f *fixture) { f.s.GlobalRoleBindings[0].Spec.RoleRef.Name = "nobody" }, ss("matr:global:platform-admin")},
		{"binding without subjects", func(f *fixture) { f.s.GlobalRoleBindings[0].Spec.Subjects = nil }, ss("matr:global:platform-admin")},
		{"deleting role", func(f *fixture) {
			for i := range f.s.GlobalRoles {
				f.s.GlobalRoles[i].DeletionTimestamp = &now
			}
		}, ss("matr:global:platform-admin")},
		{"stale cluster UID on MemberClusterRoleBinding", func(f *fixture) {
			f.s.MemberClusterRoleBindings[0].Status.ClusterUID = "uid-of-a-deleted-cluster"
		}, ss("matr:cluster:prod:viewer")},
		{"cluster UID not written yet", func(f *fixture) { f.s.MemberClusterRoleBindings[0].Status.ClusterUID = "" }, ss("matr:cluster:prod:viewer")},
		{"MemberClusterRoleBinding of a deleting cluster", func(f *fixture) { f.s.Clusters[0].DeletionTimestamp = &now }, ss("matr:cluster:prod:viewer")},
		{"MemberClusterRoleBinding outside a cluster namespace", func(f *fixture) {
			f.s.MemberClusterRoleBindings[0].Namespace = "matr-ws-shop"
		}, ss("matr:cluster:prod:viewer")},
		{"deleting workspace", func(f *fixture) { f.s.Workspaces[0].DeletionTimestamp = &now },
			ss("matr:workspace:shop:viewer", "matr:project:shop:web:developer")},
		{"WorkspaceRoleBinding of an unknown workspace", func(f *fixture) {
			f.s.WorkspaceRoleBindings[0].Namespace = names.WorkspaceNamespace("nowhere")
		}, ss("matr:workspace:shop:viewer")},
		{"ProjectRoleBinding of a deleting project", func(f *fixture) { f.s.Projects[0].DeletionTimestamp = &now }, ss("matr:project:shop:web:developer")},
		{"ProjectRoleBinding outside a project namespace", func(f *fixture) {
			f.s.ProjectRoleBindings[0].Namespace = "matr-proj-unknown"
		}, ss("matr:project:shop:web:developer")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := baseFixture(t)
			tc.modify(f)
			c := compileFixture(t, f.s)
			got := shardContent(mustHub(t, c).GroupShards)
			want := slices.DeleteFunc(slices.Clone(baseline), func(g string) bool { return slices.Contains(tc.gone, g) })
			if !reflect.DeepEqual(got, want) {
				t.Errorf("hub groups = %v, want the baseline without %v", got, tc.gone)
			}
			if p, err := c.Cluster("prod"); err == nil {
				for _, g := range tc.gone {
					if slices.Contains(shardContent(p.ImpersonationGroups), g) {
						t.Errorf("%s still in prod's group list", g)
					}
				}
			}
		})
	}
}

// TestEnvironments 覆盖 E(c) 的每条规则（tenancy 规格 §6.5；RFC 0001 §10.2、§10.5；RFC 0002 §6.5、§13.3）。
func TestEnvironments(t *testing.T) {
	const ns = "shop-web-prod"
	now := metav1.Now()
	type want struct {
		rendered bool   // 命名空间在 tenant.ws 里
		deleting bool   // 带 matrspace.com/deletion: Requested、没有绑定
		skipped  string // Skipped 里的原因；空表示不在 Skipped 里
	}
	for _, tc := range []struct {
		name   string
		modify func(f *fixture)
		want   want
	}{
		{"active", func(*fixture) {}, want{rendered: true}},
		{"cluster UID not recorded yet", func(f *fixture) { f.s.Projects[0].Status.Environments[0].ClusterUID = "" }, want{skipped: SkipUnconfirmed}},
		{"no status for the environment", func(f *fixture) { f.s.Projects[0].Status.Environments = nil }, want{skipped: SkipUnconfirmed}},
		{"cluster recreated under the same name", func(f *fixture) {
			f.s.Projects[0].Status.Environments[0].ClusterUID = "uid-of-the-old-cluster"
		}, want{skipped: SkipClusterUIDChanged}},
		{"workspace no longer authorizes the cluster", func(f *fixture) { f.s.Workspaces[0].Spec.Clusters = []string{"other"} }, want{skipped: SkipNotAuthorized}},
		{"empty authorization means the hub only", func(f *fixture) { f.s.Workspaces[0].Spec.Clusters = nil }, want{skipped: SkipNotAuthorized}},
		{"removed environment, Retain", func(f *fixture) { f.s.Projects[0].Spec.Environments = nil }, want{skipped: SkipRemoved}},
		{"removed environment, Delete", func(f *fixture) {
			f.s.Projects[0].Spec.Environments = nil
			f.s.Projects[0].Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
		}, want{rendered: true, deleting: true}},
		{"deleting project, Retain", func(f *fixture) { f.s.Projects[0].DeletionTimestamp = &now }, want{skipped: SkipRemoved}},
		{"deleting project, Delete", func(f *fixture) {
			f.s.Projects[0].DeletionTimestamp = &now
			f.s.Projects[0].Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
		}, want{rendered: true, deleting: true}},
		// 显式删除不受授权收回影响：删除是收窄，停在半路反而让项目控制器等到保留期满。
		{"removed environment, Delete, de-authorized", func(f *fixture) {
			f.s.Projects[0].Spec.Environments = nil
			f.s.Projects[0].Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
			f.s.Workspaces[0].Spec.Clusters = nil
		}, want{rendered: true, deleting: true}},
		{"environment moved to another namespace", func(f *fixture) { f.s.Projects[0].Spec.Environments[0].Namespace = "elsewhere" }, want{skipped: SkipRemoved}},
		{"imported claim", func(f *fixture) { f.s.NamespaceClaims[0].Spec.Imported = true }, want{skipped: SkipImported}},
		{"reserved namespace", func(f *fixture) {
			f.s.Projects[0].Spec.Environments[0].Namespace = "kube-system"
			f.s.Projects[0].Status.Environments[0].Namespace = "kube-system"
			f.s.NamespaceClaims[0].Spec.Namespace = "kube-system"
			f.s.NamespaceClaims[0].Name = tenantv1alpha1.NamespaceClaimName(memberClusterID, "kube-system")
		}, want{skipped: SkipReserved}},
		{"claim names another project", func(f *fixture) { f.s.NamespaceClaims[0].Spec.Project.Name = "api" }, want{skipped: SkipClaimMismatch}},
		{"claim without UID", func(f *fixture) { f.s.NamespaceClaims[0].UID = "" }, want{skipped: SkipClaimMismatch}},
		{"claim of a vanished project", func(f *fixture) { f.s.Projects = nil }, want{skipped: SkipProjectNotFound}},
		// 删除企业空间先删它的项目（tenancy 规格 §7.3）：项目在删除期间按已移除渲染，企业空间的分片不整个丢掉，
		// Delete 策略的命名空间照样显式删除（§7.4 第 7 步）。项目对象还没被删的也一样：企业空间在删除就不再授权。
		{"deleting workspace and project, Retain", func(f *fixture) {
			f.s.Workspaces[0].DeletionTimestamp = &now
			f.s.Projects[0].DeletionTimestamp = &now
		}, want{skipped: SkipRemoved}},
		{"deleting workspace and project, Delete", func(f *fixture) {
			f.s.Workspaces[0].DeletionTimestamp = &now
			f.s.Projects[0].DeletionTimestamp = &now
			f.s.Projects[0].Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
		}, want{rendered: true, deleting: true}},
		{"deleting workspace, project not deleted yet, Retain", func(f *fixture) { f.s.Workspaces[0].DeletionTimestamp = &now }, want{skipped: SkipRemoved}},
		{"deleting workspace, project not deleted yet, Delete", func(f *fixture) {
			f.s.Workspaces[0].DeletionTimestamp = &now
			f.s.Projects[0].Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
		}, want{rendered: true, deleting: true}},
		{"claim of a project in a vanished workspace", func(f *fixture) { f.s.Workspaces = nil }, want{skipped: SkipProjectNotFound}},
		// 接管或重建留下的声明与当前集群无关：既不渲染，也不报。
		{"claim of another cluster incarnation", func(f *fixture) { f.s.NamespaceClaims[0].Spec.Cluster.UID = "uid-old" }, want{}},
		{"claim with a mismatched name", func(f *fixture) { f.s.NamespaceClaims[0].Name = "x.shop-web-prod" }, want{}},
		{"deleting claim", func(f *fixture) { f.s.NamespaceClaims[0].DeletionTimestamp = &now }, want{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := baseFixture(t)
			tc.modify(f)
			p := mustCluster(t, compileFixture(t, f.s), "prod")
			var nsObj *namespaceView
			var bindings []string
			for _, w := range p.Workspaces {
				for _, n := range w.Namespaces {
					if n.Name == ns {
						nsObj = &namespaceView{labels: n.Labels, annotations: n.Annotations}
					}
				}
				for _, b := range w.RoleBindings {
					if b.Namespace == ns {
						bindings = append(bindings, b.Name)
					}
				}
			}
			if (nsObj != nil) != tc.want.rendered {
				t.Fatalf("namespace rendered = %v, want %v (skipped %v)", nsObj != nil, tc.want.rendered, p.Skipped)
			}
			if nsObj != nil {
				deleting := nsObj.annotations[names.AnnotationNamespaceDeletion] == names.NamespaceDeletionRequested
				if deleting != tc.want.deleting {
					t.Errorf("deletion requested = %v, want %v", deleting, tc.want.deleting)
				}
				if tc.want.deleting && len(bindings) > 0 {
					t.Errorf("a namespace being deleted must carry no bindings, got %v", bindings)
				}
				// 企业空间 admin 经 globalRoleSubjects 在用（基础场景有平台管理员）。
				if !tc.want.deleting && !reflect.DeepEqual(bindings, ss(names.MemberBinding(names.LevelProject, "developer"),
					names.MemberBinding(names.LevelWorkspace, "admin"), names.MemberBinding(names.LevelWorkspace, "viewer"))) {
					t.Errorf("bindings in %s = %v", ns, bindings)
				}
				if got := nsObj.labels[names.LabelNamespaceOwner]; got != "uid-claim-"+memberClusterID+"."+ns {
					t.Errorf("owner label = %q, want the claim UID", got)
				}
			}
			var reasons []string
			for _, s := range p.Skipped {
				reasons = append(reasons, s.Reason)
			}
			if tc.want.skipped == "" && len(reasons) > 0 || tc.want.skipped != "" && !reflect.DeepEqual(reasons, ss(tc.want.skipped)) {
				t.Errorf("skipped = %v, want %q", reasons, tc.want.skipped)
			}
		})
	}
}

type namespaceView struct{ labels, annotations map[string]string }

// TestHubClusterAuthorizedByDefault：spec.clusters 为空的企业空间只授权 Hub 类型的集群；授权不看 hub 是否还
// “接受新环境”，接入别的集群之后已有的 hub 环境照常渲染（RFC 0002 §13.3、§13.4）。
func TestHubClusterAuthorizedByDefault(t *testing.T) {
	f := newFixture(t)
	f.cluster(clusterv1alpha1.HubClusterName, clusterv1alpha1.ClusterTypeHub, hubClusterID)
	f.cluster("prod", clusterv1alpha1.ClusterTypeManaged, memberClusterID)
	no := false
	f.clusterObj(clusterv1alpha1.HubClusterName).Spec.Tenancy = &clusterv1alpha1.ClusterTenancy{AllowNewEnvironments: &no}
	f.workspace("lab")
	f.project("lab", "demo", env{"dev", clusterv1alpha1.HubClusterName, ""})
	f.prb("lab", "demo", "admins", "admin", "erin")
	p := mustCluster(t, compileFixture(t, f.s), clusterv1alpha1.HubClusterName)
	if len(p.Workspaces) != 1 || len(p.Workspaces[0].Namespaces) != 1 || len(p.HubEnvironmentBindings) != 1 {
		t.Fatalf("hub environment not rendered: %+v, skipped %v", p.Workspaces, p.Skipped)
	}
	if b := p.HubEnvironmentBindings[0]; b.Namespace != "lab-demo-dev" || b.RoleRef.Name != "matr:impersonator:console:environment" ||
		!reflect.DeepEqual(b.Subjects, []rbacv1.Subject{serviceAccount("matr-system", "matr-impersonator-console")}) {
		t.Errorf("hub environment binding = %+v", b)
	}
	// 绑定带着声明 UID，系统类应用器据此只在归平台的命名空间里建它（RFC 0002 §13.3 ③）。
	claim := tenantv1alpha1.NamespaceClaimName(hubClusterID, "lab-demo-dev")
	if got, want := p.HubEnvironmentBindings[0].Annotations[AnnotationOwnerClaim], "uid-claim-"+claim; got != want {
		t.Errorf("owner-claim annotation = %q, want %q", got, want)
	}
	if got := p.Workspaces[0].Namespaces[0].Labels[names.LabelNamespaceOwner]; got != p.HubEnvironmentBindings[0].Annotations[AnnotationOwnerClaim] {
		t.Errorf("binding owner-claim %q differs from the namespace owner label %q", p.HubEnvironmentBindings[0].Annotations[AnnotationOwnerClaim], got)
	}
}

func TestClusterErrors(t *testing.T) {
	f := baseFixture(t)
	f.cluster("noid", clusterv1alpha1.ClusterTypeManaged, "")
	f.cluster("restricted", clusterv1alpha1.ClusterTypeManaged, "c-restricted00")
	f.clusterObj("restricted").Spec.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted}
	f.cluster("going", clusterv1alpha1.ClusterTypeManaged, "c-going0000000")
	f.clusterObj("going").DeletionTimestamp = &metav1.Time{}
	c := compileFixture(t, f.s)
	for _, name := range []string{"missing", "noid", "restricted", "going"} {
		if _, err := c.Cluster(name); err == nil {
			t.Errorf("Cluster(%q): expected an error", name)
		}
	}
	if _, err := c.Cluster("restricted"); !errors.Is(err, ErrRestrictedProfile) {
		t.Errorf("Cluster(restricted) = %v, want ErrRestrictedProfile", err)
	}
	if _, err := RenderCluster(f.s, DefaultOptions(), "prod"); err != nil {
		t.Errorf("RenderCluster: %v", err)
	}
	if _, err := RenderHub(f.s, DefaultOptions()); err != nil {
		t.Errorf("RenderHub: %v", err)
	}
}

// TestGlobalRoleSubjects：WorkspaceRole 的 globalRoleSubjects 只在成员一侧起作用，且只加在用的全局角色的组
// （tenancy 规格 §5，K-47）。
func TestGlobalRoleSubjects(t *testing.T) {
	adminRB := func(p *ClusterProducts) []string {
		for _, w := range p.Workspaces {
			for _, b := range w.RoleBindings {
				if b.Name == names.MemberBinding(names.LevelWorkspace, "admin") {
					return groupSubjectNames(b.Subjects)
				}
			}
		}
		return nil
	}

	// 没有 WorkspaceRoleBinding 指向 admin，但有平台管理员：环境命名空间里仍有 matr:workspace:admin，主体只有
	// 平台管理员的组；hub 上没有对应的产物，企业空间的组清单里也没有 matr:workspace:shop:admin。
	f := baseFixture(t)
	c := compileFixture(t, f.s)
	p := mustCluster(t, c, "prod")
	if got := adminRB(p); !reflect.DeepEqual(got, ss("matr:global:platform-admin")) {
		t.Errorf("admin RoleBinding subjects = %v", got)
	}
	if slices.Contains(shardContent(p.ImpersonationGroups), "matr:workspace:shop:admin") {
		t.Error("matr:workspace:shop:admin is not in use but is in the group list")
	}
	for _, b := range mustHub(t, c).RoleBindings {
		if b.Name == names.HubBinding(names.LevelWorkspace, "admin") {
			t.Errorf("hub binding %s/%s without a WorkspaceRoleBinding", b.Namespace, b.Name)
		}
	}

	// 加上企业空间管理员的绑定：两个主体。
	f.wrb("shop", "shop-admins", "admin", "alice")
	if got := adminRB(mustCluster(t, compileFixture(t, f.s), "prod")); !reflect.DeepEqual(got, ss("matr:global:platform-admin", "matr:workspace:shop:admin")) {
		t.Errorf("admin RoleBinding subjects = %v", got)
	}

	// 没有平台管理员的绑定：只有企业空间的组。
	f.s.GlobalRoleBindings = nil
	if got := adminRB(mustCluster(t, compileFixture(t, f.s), "prod")); !reflect.DeepEqual(got, ss("matr:workspace:shop:admin")) {
		t.Errorf("admin RoleBinding subjects = %v", got)
	}

	// 两者都没有：不出这个 RoleBinding。
	f.s.WorkspaceRoleBindings = slices.DeleteFunc(f.s.WorkspaceRoleBindings, func(b iamv1alpha1.WorkspaceRoleBinding) bool {
		return b.Spec.RoleRef.Name == "admin"
	})
	if got := adminRB(mustCluster(t, compileFixture(t, f.s), "prod")); got != nil {
		t.Errorf("admin RoleBinding rendered without any binding: %v", got)
	}
}

// TestHubProjectNamespaces：企业空间角色编进每个项目的 hub 命名空间，但只在项目控制器建好命名空间之后，且不进
// 在删除的项目。
func TestHubProjectNamespaces(t *testing.T) {
	f := baseFixture(t)
	f.project("shop", "pending", env{"dev", "prod", ""}).Status.HubNamespace = ""
	f.project("shop", "leaving").DeletionTimestamp = &metav1.Time{}
	h := mustHub(t, compileFixture(t, f.s))
	var got []string
	for _, b := range h.RoleBindings {
		if b.Name == names.HubBinding(names.LevelWorkspace, "viewer") {
			got = append(got, b.Namespace)
		}
	}
	want := ss(names.ProjectHubNamespace(string(projectUID("shop", "web"))), names.WorkspaceNamespace("shop"))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("workspace viewer bound in %v, want %v", got, want)
	}
}

// TestScopeObjectGrants：作用域对象的授权只覆盖本对象（tenancy C8；RFC 0001 §10.1）。
func TestScopeObjectGrants(t *testing.T) {
	f := baseFixture(t)
	f.project("shop", "api")
	f.prb("shop", "api", "api-admins", "admin", "dave")
	h := mustHub(t, compileFixture(t, f.s))
	byName := map[string][]rbacv1.PolicyRule{}
	for _, r := range h.ClusterRoles {
		byName[r.Name] = r.Rules
	}
	for _, r := range h.Roles {
		byName[r.Namespace+"/"+r.Name] = r.Rules
	}
	for name, want := range map[string]rbacv1.PolicyRule{
		"matr:hub:workspace:shop:viewer":              pr(ss("tenant.matrspace.com"), ss("workspaces"), ss("get"), "shop"),
		"matr:hub:cluster:prod:viewer":                pr(ss("cluster.matrspace.com"), ss("clusters"), ss("get"), "prod"),
		"matr-ws-shop/matr:hub:project:api:admin":     pr(ss("tenant.matrspace.com"), ss("projects"), ss("get", "patch", "update"), "api"),
		"matr-ws-shop/matr:hub:project:web:developer": pr(ss("tenant.matrspace.com"), ss("projects"), ss("get"), "web"),
	} {
		if got := byName[name]; !reflect.DeepEqual(got, []rbacv1.PolicyRule{want}) {
			t.Errorf("%s rules = %s, want %s", name, js(got), js(want))
		}
	}
	// 主规则里不再有作用域对象本身。
	for _, r := range h.ClusterRoles {
		if !strings.HasPrefix(r.Name, "matr:hub:role:") {
			continue
		}
		for _, rule := range r.Rules {
			if (strings.HasSuffix(r.Name, ":workspace:viewer") && slices.Contains(rule.Resources, "workspaces")) ||
				(strings.Contains(r.Name, ":project:") && slices.Contains(rule.Resources, "projects")) {
				t.Errorf("%s still grants its scope object: %s", r.Name, js(rule))
			}
		}
	}
}

// TestReports：角色与模板的编译结果（hub 编译控制器写进 status）。
func TestReports(t *testing.T) {
	f := baseFixture(t)
	f.s.Templates = append(f.s.Templates, tpl("bad", lvProject, nil, []rbacv1.PolicyRule{pr(ss(""), ss("*"), ss("get"))}))
	f.s.ProjectRoles = append(f.s.ProjectRoles,
		iamv1alpha1.ProjectRole{ObjectMeta: metav1.ObjectMeta{Name: "broken"},
			Spec: iamv1alpha1.ProjectRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: ss("env-view", "bad", "gone")}}},
		// 名字不是 DNS 标签（CRD 校验之外写入的）：按不存在处理。
		iamv1alpha1.ProjectRole{ObjectMeta: metav1.ObjectMeta{Name: "Not_A_Label"}},
	)
	c := compileFixture(t, f.s)
	var broken *RoleReport
	for _, r := range c.Roles() {
		if r.Key.Name == "Not_A_Label" {
			t.Error("a role with an invalid name was compiled")
		}
		if r.Key == (RoleKey{iamv1alpha1.RoleKindProject, "broken"}) {
			broken = &r
		} else if !r.Ready() {
			t.Errorf("built-in role %s not ready: %s %s", r.Key, r.Reason, r.Message)
		}
	}
	if broken == nil || broken.Ready() || broken.Reason != iamv1alpha1.RoleReasonInvalidRules ||
		!strings.Contains(broken.Message, `"gone" not found`) || !reflect.DeepEqual(broken.EffectiveTemplates, ss("env-view")) ||
		broken.MemberRuleCount == 0 || broken.HubRuleCount != 0 {
		t.Errorf("broken role report = %+v", broken)
	}
	for _, r := range c.Templates() {
		if r.Name == "bad" {
			if r.Reason != iamv1alpha1.RoleTemplateReasonInvalid || !strings.Contains(r.Message, "wildcard") {
				t.Errorf("bad template report = %+v", r)
			}
		} else if r.Reason != iamv1alpha1.RoleTemplateReasonValid {
			t.Errorf("template %s = %+v", r.Name, r)
		}
	}
	// Flat 返回副本：改它不影响之后的渲染。
	fl, ok := c.Flat(RoleKey{iamv1alpha1.RoleKindProject, "developer"})
	if !ok {
		t.Fatal("developer not compiled")
	}
	fl.Member[0].Verbs[0] = "escalate"
	again, _ := c.Flat(RoleKey{iamv1alpha1.RoleKindProject, "developer"})
	if again.Member[0].Verbs[0] == "escalate" {
		t.Error("Flat returns shared rule slices")
	}
}

// TestUndeliveredClusters：不下发的角色按集群报告，至多 50 个集群（RoleStatus 的上限）。
func TestUndeliveredClusters(t *testing.T) {
	f := newFixture(t)
	f.s.Templates = append(f.s.Templates,
		tpl("node-admin", []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelGlobal}, nil, []rbacv1.PolicyRule{pr(ss(""), ss("nodes"), ss("delete"))}),
		tpl("ns-delete", lvWorkspace, nil, []rbacv1.PolicyRule{pr(ss(""), ss("namespaces"), ss("delete"))}),
	)
	f.s.GlobalRoles = append(f.s.GlobalRoles, iamv1alpha1.GlobalRole{ObjectMeta: metav1.ObjectMeta{Name: "node-admin"},
		Spec: iamv1alpha1.GlobalRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: ss("node-admin")}}})
	f.s.WorkspaceRoles = append(f.s.WorkspaceRoles, iamv1alpha1.WorkspaceRole{ObjectMeta: metav1.ObjectMeta{Name: "ns-deleter"},
		Spec: iamv1alpha1.WorkspaceRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: ss("ns-delete")}}})
	f.cluster(clusterv1alpha1.HubClusterName, clusterv1alpha1.ClusterTypeHub, hubClusterID)
	var clusters []string
	for i := range 55 {
		name := fmt.Sprintf("m%02d", i)
		f.cluster(name, clusterv1alpha1.ClusterTypeManaged, fmt.Sprintf("c-%012d", i))
		clusters = append(clusters, name)
	}
	f.workspace("shop", append(ss(clusterv1alpha1.HubClusterName), clusters...)...)
	var es []env
	for _, cl := range clusters {
		es = append(es, env{cl, cl, ""})
	}
	f.project("shop", "web", es...)
	f.grb("nodes", "node-admin", "ops")
	f.grb("admins", iamv1alpha1.GlobalRolePlatformAdmin, "root")
	f.wrb("shop", "deleters", "ns-deleter", "x")
	c := compileFixture(t, f.s)

	got := c.UndeliveredClusters()
	// node-admin 只在 Hub 类型上不下发（完整档进 system.admin）；platform-admin 的 cluster-admin 同样只在 hub 上。
	wantHub := []iamv1alpha1.UndeliveredCluster{{Name: clusterv1alpha1.HubClusterName, Reason: iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub}}
	if g := got[RoleKey{iamv1alpha1.RoleKindGlobal, "node-admin"}]; !reflect.DeepEqual(g, wantHub) {
		t.Errorf("node-admin undelivered = %v", g)
	}
	if g := got[RoleKey{iamv1alpha1.RoleKindGlobal, iamv1alpha1.GlobalRolePlatformAdmin}]; len(g) != 1 ||
		g[0].Reason != iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub {
		t.Errorf("platform-admin undelivered = %v", g)
	}
	// ns-deleter 在每个有环境的集群上都超出命名空间内的上限（hub 上没有这个项目的环境）；只报前 50 个。
	g := got[RoleKey{iamv1alpha1.RoleKindWorkspace, "ns-deleter"}]
	if len(g) != maxUndeliveredClusters || g[0].Name != "m00" || g[49].Name != "m49" ||
		g[0].Reason != iamv1alpha1.UndeliveredReasonExceedsTenantCeiling {
		t.Errorf("ns-deleter undelivered: %d entries, first %v", len(g), g[:min(len(g), 2)])
	}
	// 完整档上超出租户上限的平台级角色进 system.admin。
	p := mustCluster(t, c, "m00")
	if !slices.Contains(objectNames(p.AdminRoles), "matr:role:global:node-admin") ||
		!slices.Contains(objectNames(p.AdminBindings), "matr:global:node-admin") ||
		slices.Contains(objectNames(p.Roles), "matr:role:global:node-admin") {
		t.Errorf("node-admin on a Full cluster: roles %v, admin %v / %v", objectNames(p.Roles), objectNames(p.AdminRoles), objectNames(p.AdminBindings))
	}
	if slices.Contains(objectNames(p.Roles), "matr:role:workspace:ns-deleter") {
		t.Error("an undeliverable workspace role is in tenant.roles")
	}
}

// TestBudgets：两项预算的用量与条件原因（RFC 0001 §10.3）。
func TestBudgets(t *testing.T) {
	f := baseFixture(t)
	f.project("shop", "api", env{"a", "prod", ""}, env{"b", "prod", ""}, env{"c", "prod", ""})
	f.prb("shop", "api", "api-viewers", "viewer", "dave")
	o := DefaultOptions()
	o.RoleBindingBudget, o.GroupListBudget = 15, 8
	c, err := Compile(f.s, o)
	if err != nil {
		t.Fatal(err)
	}
	p := mustCluster(t, c, "prod")
	// 四个环境命名空间，每个三个：企业空间 viewer、经 globalRoleSubjects 的企业空间 admin、一个项目角色。
	if p.RBAC.RoleBindings != 12 || p.RBAC.RoleBindingBudget != 15 {
		t.Errorf("role bindings = %+v", p.RBAC)
	}
	if got := BudgetReason(p.RBAC.RoleBindings, p.RBAC.RoleBindingBudget); got != clusterv1alpha1.BudgetReasonNearLimit {
		t.Errorf("RoleBindingBudget reason = %s", got)
	}
	// matr:authenticated、全局、集群、企业空间、两个项目的组，共 6 个。
	if p.RBAC.GroupNames != 6 || p.RBAC.GroupNameBudget != 8 {
		t.Errorf("group names = %+v, groups %v", p.RBAC, shardContent(p.ImpersonationGroups))
	}
}
