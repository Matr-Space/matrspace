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

package builtin

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"
	"sigs.k8s.io/yaml"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

func load(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func template(t *testing.T, c *Catalog, name string) RoleTemplate {
	t.Helper()
	tpl, ok := c.Template(name)
	if !ok {
		t.Fatalf("template %q not found", name)
	}
	return tpl
}

func role(t *testing.T, c *Catalog, kind Kind, name string) Role {
	t.Helper()
	r, ok := c.Role(kind, name)
	if !ok {
		t.Fatalf("%s %q not found", kind, name)
	}
	return r
}

func TestCatalogContents(t *testing.T) {
	c := load(t)
	var got []string
	for _, r := range c.Roles {
		got = append(got, string(r.Kind)+"/"+r.Name+"="+strings.Join(r.Spec.Templates, ","))
	}
	want := []string{
		"GlobalRole/platform-admin=platform-manage,cluster-view",
		"GlobalRole/platform-viewer=platform-view,cluster-view",
		"MemberClusterRole/admin=cluster-manage,cluster-view",
		"MemberClusterRole/viewer=cluster-view,cluster-members-view",
		"WorkspaceRole/admin=workspace-manage,workspace-view,project-view,env-admin",
		"WorkspaceRole/viewer=workspace-view,project-view,env-view",
		"WorkspaceRole/member=workspace-view",
		"ProjectRole/admin=project-manage,project-view,env-admin",
		"ProjectRole/developer=project-view,env-edit",
		"ProjectRole/viewer=project-view,env-view",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("roles:\n got %q\nwant %q", got, want)
	}

	for _, r := range c.Roles {
		wantAdmin := (r.Kind == KindGlobalRole && r.Name == "platform-admin") || (r.Kind == KindMemberClusterRole && r.Name == "admin")
		if r.Spec.BindClusterAdmin != wantAdmin {
			t.Errorf("%s/%s bindClusterAdmin = %v", r.Kind, r.Name, r.Spec.BindClusterAdmin)
		}
	}
	if ws := role(t, c, KindWorkspaceRole, "admin"); !reflect.DeepEqual(ws.Spec.GlobalRoleSubjects, []string{iamv1alpha1.GlobalRolePlatformAdmin}) {
		t.Errorf("WorkspaceRole admin globalRoleSubjects = %v", ws.Spec.GlobalRoleSubjects)
	}
	// alpha.1 的两个内置全局角色仍在（名字被网关、matrctl 与 chart 引用）。
	for _, name := range iamv1alpha1.BuiltinGlobalRoles {
		role(t, c, KindGlobalRole, name)
	}
}

// TestEveryTemplateIsUsed 防止目录里留下没有角色引用的模板。
func TestEveryTemplateIsUsed(t *testing.T) {
	c := load(t)
	for _, tpl := range c.Templates {
		if !slices.ContainsFunc(c.Roles, func(r Role) bool { return slices.Contains(r.Spec.Templates, tpl.Name) }) {
			t.Errorf("template %q is not used by any role", tpl.Name)
		}
	}
}

// TestMemberRulesWithinTenantCeiling：全部内置成员集群规则 ⊆ 租户上限（tenancy 规格 §5、§19.1），所以
// matr-applier-tenant 按 RBAC 防提权规则能创建它们；企业空间级、项目级能用的模板另 ⊆ ceiling.Namespaced，
// 它们编译成环境命名空间里的 RoleBinding。
func TestMemberRulesWithinTenantCeiling(t *testing.T) {
	c := load(t)
	tenant, namespaced := ceiling.TenantCeilingRules(), ceiling.Namespaced()
	for _, tpl := range c.Templates {
		if ok, missing := rbacvalidation.Covers(tenant, tpl.Spec.MemberRules); !ok {
			t.Errorf("template %q exceeds the tenant ceiling: %v", tpl.Name, missing)
		}
		if slices.Contains(tpl.Spec.Levels, LevelWorkspace) || slices.Contains(tpl.Spec.Levels, LevelProject) {
			if ok, missing := rbacvalidation.Covers(namespaced, tpl.Spec.MemberRules); !ok {
				t.Errorf("template %q (levels %v) exceeds the namespaced ceiling: %v", tpl.Name, tpl.Spec.Levels, missing)
			}
		}
	}
}

// TestClusterLevelRolesAreReadOnly：内置平台级、集群级角色的成员集群规则只读、不含敏感资源（RFC 0002 §7.2
// 护栏 3），所以在每种档位上都进 tenant.cluster（tenancy C7）；写权限只经 bindClusterAdmin 的 cluster-admin。
func TestClusterLevelRolesAreReadOnly(t *testing.T) {
	c := load(t)
	for _, r := range c.Roles {
		if r.Kind != KindGlobalRole && r.Kind != KindMemberClusterRole {
			continue
		}
		if rules := c.MemberRules(r); !ceiling.IsReadOnlyNonSensitive(rules) {
			t.Errorf("%s %q member rules are not read-only non-sensitive: %v", r.Kind, r.Name, rules)
		}
	}
}

func TestClusterViewIsHubNonSensitive(t *testing.T) {
	c := load(t)
	if got, want := template(t, c, "cluster-view").Spec.MemberRules, ceiling.HubNonSensitive(); !reflect.DeepEqual(got, want) {
		t.Errorf("cluster-view memberRules differ from ceiling.HubNonSensitive:\n got %v\nwant %v", got, want)
	}
}

func TestEnvironmentTemplates(t *testing.T) {
	c := load(t)
	view := template(t, c, "env-view").Spec.MemberRules
	edit := template(t, c, "env-edit").Spec.MemberRules
	admin := template(t, c, "env-admin").Spec.MemberRules

	if !ceiling.IsReadOnlyNonSensitive(view) {
		t.Errorf("env-view is not read-only non-sensitive")
	}
	// env-view 就是 ceiling.HubNonSensitive 里能在命名空间内授予的部分，加 namespaces 的 get：两边互相覆盖。
	// 非敏感清单增减时，env-view 跟着改，否则这里报错。
	var nsRead []rbacv1.PolicyRule
	for _, r := range ceiling.HubNonSensitive() {
		for _, sub := range rbacvalidation.BreakdownRule(r) {
			if ok, _ := rbacvalidation.Covers(ceiling.Namespaced(), []rbacv1.PolicyRule{sub}); ok {
				nsRead = append(nsRead, sub)
			}
		}
	}
	nsRead = append(nsRead, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"namespaces"}, Verbs: []string{"get"}})
	if ok, missing := rbacvalidation.Covers(view, nsRead); !ok {
		t.Errorf("env-view misses namespaced non-sensitive reads: %v", missing)
	}
	if ok, extra := rbacvalidation.Covers(nsRead, view); !ok {
		t.Errorf("env-view grants more than the namespaced non-sensitive reads: %v", extra)
	}
	for _, tc := range []struct {
		name         string
		outer, inner []rbacv1.PolicyRule
	}{{"env-edit ⊇ env-view", edit, view}, {"env-admin ⊇ env-edit", admin, edit}} {
		if ok, missing := rbacvalidation.Covers(tc.outer, tc.inner); !ok {
			t.Errorf("%s: missing %v", tc.name, missing)
		}
	}

	// K38：env-edit 给 exec、attach、端口转发的 get 与 create；只读角色没有。
	exec := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods/exec", "pods/attach", "pods/portforward"}, Verbs: []string{"get", "create"}}}
	for _, tc := range []struct {
		kind Kind
		name string
		want bool
	}{
		{KindProjectRole, "developer", true},
		{KindProjectRole, "admin", true},
		{KindWorkspaceRole, "admin", true},
		{KindProjectRole, "viewer", false},
		{KindWorkspaceRole, "viewer", false},
		{KindWorkspaceRole, "member", false},
		{KindGlobalRole, "platform-viewer", false},
	} {
		if got, _ := rbacvalidation.Covers(c.MemberRules(role(t, c, tc.kind, tc.name)), exec); got != tc.want {
			t.Errorf("%s %q can exec = %v, want %v", tc.kind, tc.name, got, tc.want)
		}
	}
	// 只读角色读不到 Secret。
	secrets := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}}}
	for _, r := range []Role{role(t, c, KindProjectRole, "viewer"), role(t, c, KindWorkspaceRole, "viewer")} {
		if ok, _ := rbacvalidation.Covers(c.MemberRules(r), secrets); ok {
			t.Errorf("%s %q can read secrets", r.Kind, r.Name)
		}
	}
}

func TestHubRules(t *testing.T) {
	c := load(t)
	groups := append(slices.Clone(ceiling.KernelPlatformGroups), ceiling.ObservabilityGroup)
	for _, tc := range []struct {
		template string
		verbs    []string
	}{{"platform-manage", []string{"*"}}, {"platform-view", []string{"get", "list", "watch"}}} {
		want := []rbacv1.PolicyRule{{APIGroups: groups, Resources: []string{"*"}, Verbs: tc.verbs}}
		if got := template(t, c, tc.template).Spec.HubRules; !reflect.DeepEqual(got, want) {
			t.Errorf("%s hubRules = %v, want %v", tc.template, got, want)
		}
	}
	// 管理绑定的角色都带对应角色种类的 bind（RFC 0001 §10.1 防提权第 2 条）。
	for _, tc := range []struct {
		kind  Kind
		name  string
		roles string
	}{
		{KindMemberClusterRole, "admin", "memberclusterroles"},
		{KindWorkspaceRole, "admin", "workspaceroles"},
		{KindWorkspaceRole, "admin", "projectroles"},
		{KindProjectRole, "admin", "projectroles"},
	} {
		bind := []rbacv1.PolicyRule{{APIGroups: []string{"iam.matrspace.com"}, Resources: []string{tc.roles}, Verbs: []string{"bind"}}}
		if ok, _ := rbacvalidation.Covers(c.HubRules(role(t, c, tc.kind, tc.name)), bind); !ok {
			t.Errorf("%s %q lacks bind on %s", tc.kind, tc.name, tc.roles)
		}
	}
}

func TestRulesAreCopies(t *testing.T) {
	c := load(t)
	r := role(t, c, KindProjectRole, "developer")
	got := c.MemberRules(r)
	got[0].Resources[0] = "mutated"
	if again := c.MemberRules(r); again[0].Resources[0] == "mutated" {
		t.Error("MemberRules returned shared slices")
	}
}

// TestObjects 检查 Objects 给出可直接应用的对象，且再解析回来与目录相同。
func TestObjects(t *testing.T) {
	c := load(t)
	objs, err := c.Objects()
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != len(c.Templates)+len(c.Roles) {
		t.Fatalf("got %d objects, want %d", len(objs), len(c.Templates)+len(c.Roles))
	}
	var docs []string
	for _, o := range objs {
		if o.GetAPIVersion() != APIVersion || o.GetName() == "" {
			t.Errorf("object %v/%v: bad header", o.GetKind(), o.GetName())
		}
		if o.GetLabels()[names.LabelBuiltin] != "true" {
			t.Errorf("%s %q lacks label %s", o.GetKind(), o.GetName(), names.LabelBuiltin)
		}
		// 标签由 Objects 加，目录里只允许 metadata.name：去掉标签再解析。
		o = o.DeepCopy()
		o.SetLabels(nil)
		b, err := yaml.Marshal(o.Object)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, string(b))
	}
	back, err := Parse([]byte(strings.Join(docs, "---\n")))
	if err != nil {
		t.Fatalf("Parse(Objects()) = %v", err)
	}
	if !reflect.DeepEqual(back, c) {
		t.Error("Parse(Objects()) differs from the catalog")
	}
}

func TestDeterministic(t *testing.T) {
	a, b := load(t), load(t)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two loads differ")
	}
	oa, err := a.Objects()
	if err != nil {
		t.Fatal(err)
	}
	ob, err := b.Objects()
	if err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(oa)
	jb, _ := json.Marshal(ob)
	if string(ja) != string(jb) {
		t.Error("Objects() is not deterministic")
	}
}

func TestParseRejects(t *testing.T) {
	const tpl = `apiVersion: iam.matrspace.com/v1alpha1
kind: RoleTemplate
metadata:
  name: t
spec:
  levels: [Project]
  memberRules:
  - apiGroups: [""]
    resources: [pods]
    verbs: [get]
`
	const role = `---
apiVersion: iam.matrspace.com/v1alpha1
kind: ProjectRole
metadata:
  name: r
spec:
  templates: [t]
`
	// hub 规则版本的模板：平台组可以写通配，只禁 impersonate 一类动词与非资源 URL。
	hubTpl := strings.Replace(strings.Replace(tpl, "memberRules:", "hubRules:", 1), `apiGroups: [""]`, "apiGroups: [iam.matrspace.com]", 1)
	// 先确认基准能通过，下面每个用例只改一处。
	for _, base := range []string{tpl, hubTpl, strings.Replace(hubTpl, "verbs: [get]", `verbs: ["*"]`, 1)} {
		if _, err := Parse([]byte(base + role)); err != nil {
			t.Fatalf("baseline rejected: %v", err)
		}
	}
	for _, tc := range []struct {
		name, yaml, want string
	}{
		{"unknown spec field", strings.Replace(tpl, "levels:", "aggregateTo: []\n  levels:", 1), "unknown field"},
		{"duplicate key", strings.Replace(tpl, "levels: [Project]", "levels: [Project]\n  levels: [Global]", 1), "already set"},
		{"labels in catalog", strings.Replace(tpl, "  name: t\n", "  name: t\n  labels: {a: b}\n", 1), "unknown field"},
		{"wrong apiVersion", strings.Replace(tpl, "v1alpha1", "v1", 1), "apiVersion"},
		{"unknown kind", strings.Replace(tpl, "kind: RoleTemplate", "kind: ClusterRole", 1), "unknown kind"},
		{"missing spec", "apiVersion: iam.matrspace.com/v1alpha1\nkind: RoleTemplate\nmetadata: {name: t}\n", "missing spec"},
		{"verb wildcard", strings.Replace(tpl, "verbs: [get]", `verbs: ["*"]`, 1), `verb "*"`},
		{"escalate", strings.Replace(tpl, "verbs: [get]", "verbs: [escalate]", 1), `verb "escalate"`},
		{"bind", strings.Replace(tpl, "verbs: [get]", "verbs: [bind]", 1), `verb "bind"`},
		{"impersonate-on", strings.Replace(tpl, "verbs: [get]", `verbs: ["impersonate-on:user-info:get"]`, 1), "impersonate-on"},
		{"resource wildcard", strings.Replace(tpl, "resources: [pods]", `resources: ["*"]`, 1), "wildcard"},
		{"subresource wildcard", strings.Replace(tpl, "resources: [pods]", `resources: ["*/exec"]`, 1), "wildcard"},
		{"group wildcard", strings.Replace(tpl, `apiGroups: [""]`, `apiGroups: ["*"]`, 1), "wildcard"},
		{"non-resource URL", strings.Replace(tpl, "resources: [pods]", "nonResourceURLs: [/healthz]", 1), "nonResourceURLs"},
		{"empty verbs", strings.Replace(tpl, "verbs: [get]", "verbs: []", 1), "must not be empty"},
		{"hub rule outside platform groups", strings.Replace(tpl, "memberRules:", "hubRules:", 1), "not a platform group"},
		{"hub rule impersonate", strings.Replace(hubTpl, "verbs: [get]", "verbs: [impersonate]", 1), `verb "impersonate"`},
		{"hub rule non-resource URL", strings.Replace(hubTpl, "resources: [pods]", "nonResourceURLs: [/version]", 1), "nonResourceURLs"},
		{"no rules", strings.Replace(tpl, "  memberRules:\n  - apiGroups: [\"\"]\n    resources: [pods]\n    verbs: [get]\n", "", 1), "neither"},
		{"empty levels", strings.Replace(tpl, "levels: [Project]", "levels: []", 1), "levels must not be empty"},
		{"lowercase level", strings.Replace(tpl, "levels: [Project]", "levels: [project]", 1), "unknown level"},
		{"duplicate level", strings.Replace(tpl, "levels: [Project]", "levels: [Project, Project]", 1), "duplicate level"},
		{"bad name", strings.Replace(tpl, "name: t", "name: T", 1), "DNS label"},
		{"long displayName", strings.Replace(tpl, "levels:", "displayName: "+strings.Repeat("名", 129)+"\n  levels:", 1), "displayName has 129 characters"},
		{"long description", strings.Replace(role, "templates: [t]", "templates: [t]\n  description: "+strings.Repeat("x", 1025), 1), "description has 1025 characters"},
		{"duplicate template", tpl + "---\n" + tpl, "duplicate"},
		{"missing template", strings.Replace(role, "templates: [t]", "templates: [t, x]", 1), `template "x" not found`},
		{"duplicate template reference", strings.Replace(role, "templates: [t]", "templates: [t, t]", 1), "duplicate template"},
		{"no templates", strings.Replace(role, "templates: [t]", "templates: []", 1), "templates must not be empty"},
		{"level mismatch", strings.Replace(role, "kind: ProjectRole", "kind: WorkspaceRole", 1), "not allowed at level Workspace"},
		{"bindClusterAdmin on project role", strings.Replace(role, "templates: [t]", "templates: [t]\n  bindClusterAdmin: true", 1), "bindClusterAdmin"},
		{"globalRoleSubjects on project role", strings.Replace(role, "templates: [t]", "templates: [t]\n  globalRoleSubjects: [x]", 1), "only for WorkspaceRole"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.yaml
			if !strings.Contains(data, "kind: ProjectRole") && !strings.Contains(data, "kind: WorkspaceRole") {
				data += role
			} else if !strings.Contains(data, "kind: RoleTemplate") {
				data = tpl + data
			}
			_, err := Parse([]byte(data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse error = %v, want it to mention %q", err, tc.want)
			}
		})
	}

	// globalRoleSubjects 只能引用目录里的 GlobalRole。
	ws := strings.Replace(tpl, "[Project]", "[Workspace]", 1) + `---
apiVersion: iam.matrspace.com/v1alpha1
kind: WorkspaceRole
metadata:
  name: w
spec:
  templates: [t]
  globalRoleSubjects: [nobody]
`
	if _, err := Parse([]byte(ws)); err == nil || !strings.Contains(err.Error(), `unknown GlobalRole "nobody"`) {
		t.Errorf("Parse error = %v, want unknown GlobalRole", err)
	}
}
