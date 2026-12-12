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
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

func tpl(name string, levels []iamv1alpha1.RoleLevel, hub, member []rbacv1.PolicyRule, aggregateTo ...iamv1alpha1.RoleTemplateTarget) iamv1alpha1.RoleTemplate {
	return iamv1alpha1.RoleTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: iamv1alpha1.RoleTemplateSpec{Levels: levels, HubRules: iamRules(hub...), MemberRules: iamRules(member...),
			AggregateTo: aggregateTo},
	}
}

var (
	lvWorkspace = []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelWorkspace}
	lvProject   = []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelProject}
)

func TestFlatten(t *testing.T) {
	read := ss("get", "list", "watch")
	templates := []iamv1alpha1.RoleTemplate{
		tpl("pods-read", lvWorkspace, nil, []rbacv1.PolicyRule{pr(ss(""), ss("pods"), read)}),
		tpl("svc-read", lvWorkspace, nil, []rbacv1.PolicyRule{pr(ss(""), ss("services", "pods"), ss("get"))}),
		tpl("ws-get", lvWorkspace, []rbacv1.PolicyRule{pr(ss("tenant.matrspace.com"), ss("workspaces", "projects"), ss("get"))}, nil),
		tpl("project-only", lvProject, nil, []rbacv1.PolicyRule{pr(ss(""), ss("configmaps"), read)}),
		tpl("broken", lvWorkspace, nil, []rbacv1.PolicyRule{pr(ss(""), ss("*"), ss("get"))}),
		// 扩展式的模板名（带点，K-105），经 aggregateTo 并进角色。
		tpl("ext.metrics", lvWorkspace, []rbacv1.PolicyRule{pr(ss("observability.matrspace.com"), ss("metrics"), ss("get"))}, nil,
			iamv1alpha1.RoleTemplateTarget{Kind: iamv1alpha1.RoleKindWorkspace, Name: "dev"}),
		// 指向别的角色的 aggregateTo 不影响 dev。
		tpl("ext.other", lvWorkspace, nil, []rbacv1.PolicyRule{pr(ss(""), ss("secrets"), read)},
			iamv1alpha1.RoleTemplateTarget{Kind: iamv1alpha1.RoleKindWorkspace, Name: "admin"},
			iamv1alpha1.RoleTemplateTarget{Kind: iamv1alpha1.RoleKindProject, Name: "dev"}),
	}
	deleting := tpl("deleting", lvWorkspace, nil, []rbacv1.PolicyRule{pr(ss(""), ss("secrets"), read)})
	deleting.DeletionTimestamp = &metav1.Time{}
	templates = append(templates, deleting)

	role := Role{Key: RoleKey{iamv1alpha1.RoleKindWorkspace, "dev"},
		Templates: ss("svc-read", "pods-read", "ws-get", "missing", "project-only", "broken", "pods-read", "deleting")}
	f, problems := Flatten(role, templates)

	if want := ss("ext.metrics", "pods-read", "svc-read", "ws-get"); !reflect.DeepEqual(f.EffectiveTemplates, want) {
		t.Errorf("EffectiveTemplates = %v, want %v", f.EffectiveTemplates, want)
	}
	wantMember := []rbacv1.PolicyRule{pr(ss(""), ss("pods"), read), pr(ss(""), ss("services"), ss("get"))}
	if !reflect.DeepEqual(f.Member, wantMember) {
		t.Errorf("Member:\n got %s\nwant %s", js(f.Member), js(wantMember))
	}
	wantHub := []rbacv1.PolicyRule{
		pr(ss("observability.matrspace.com"), ss("metrics"), ss("get")),
		pr(ss("tenant.matrspace.com"), ss("projects"), ss("get")),
	}
	if !reflect.DeepEqual(f.Hub, wantHub) {
		t.Errorf("Hub:\n got %s\nwant %s", js(f.Hub), js(wantHub))
	}
	wantScope := []rbacv1.PolicyRule{pr(ss("tenant.matrspace.com"), ss("workspaces"), ss("get"))}
	if !reflect.DeepEqual(f.ScopeObject, wantScope) {
		t.Errorf("ScopeObject:\n got %s\nwant %s", js(f.ScopeObject), js(wantScope))
	}

	var reasons []string
	for _, p := range problems {
		reasons = append(reasons, p.Reason+": "+p.Message)
	}
	got := strings.Join(reasons, "\n")
	for _, want := range []string{
		`InvalidRules: RoleTemplate "broken" is invalid: memberRules[0]: wildcard resources are not allowed in memberRules`,
		`TemplateNotFound: RoleTemplate "deleting" not found`,
		`TemplateNotFound: RoleTemplate "missing" not found`,
		`TemplateLevelMismatch: RoleTemplate "project-only" is not allowed at level Workspace`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("problems do not contain %q:\n%s", want, got)
		}
	}
	if len(problems) != 4 {
		t.Errorf("got %d problems, want 4:\n%s", len(problems), got)
	}
	reason, msg := summarize(problems)
	if reason != iamv1alpha1.RoleReasonInvalidRules || !strings.Contains(msg, "missing") {
		t.Errorf("summarize = %q, %q", reason, msg)
	}
}

// TestSmuggledRulesAreInvalid：CRD 放得过、但项里带 \x00 的模板（复核时在 envtest 上写进去过）整个不参与编译。
// 它经 aggregateTo 指向内置的 platform-viewer 与成员集群角色 viewer：键不单射时，["get\x00escalate\x00bind"]
// 会被还原成 get、escalate、bind 三个动词，"pods\x00*" 变成通配资源，角色随之进 system.admin，由完整档的
// cluster-admin 应用器下发。现在模板报 Invalid，角色报 InvalidRules，编出的规则里没有它的任何一项，角色仍是
// 只读、进 tenant.cluster。
func TestSmuggledRulesAreInvalid(t *testing.T) {
	levels := []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelGlobal, iamv1alpha1.RoleLevelCluster}
	smuggled := tpl("ext.smuggle", levels,
		[]rbacv1.PolicyRule{pr(ss("tenant.matrspace.com"), ss("projects\x00workspaces"), ss("get"))},
		[]rbacv1.PolicyRule{
			pr(ss("rbac.authorization.k8s.io"), ss("clusterroles"), ss("get\x00escalate\x00bind")),
			pr(ss(""), ss("users"), ss("get\x00impersonate")),
			pr(ss(""), ss("pods\x00*"), ss("*\x00get")),
		},
		iamv1alpha1.RoleTemplateTarget{Kind: iamv1alpha1.RoleKindGlobal, Name: iamv1alpha1.GlobalRolePlatformViewer},
		iamv1alpha1.RoleTemplateTarget{Kind: iamv1alpha1.RoleKindMemberCluster, Name: "viewer"})

	f := baseFixture(t)
	f.grb("auditors", iamv1alpha1.GlobalRolePlatformViewer, "auditor")
	without := compileFixture(t, deepCopySnapshot(f.s))
	f.s.Templates = append(f.s.Templates, smuggled)
	c := compileFixture(t, f.s)

	for _, r := range c.Templates() {
		if r.Name == smuggled.Name && (r.Reason != iamv1alpha1.RoleTemplateReasonInvalid || !strings.Contains(r.Message, "contains control")) {
			t.Errorf("template report = %+v, want Invalid", r)
		}
	}
	for _, k := range []RoleKey{{iamv1alpha1.RoleKindGlobal, iamv1alpha1.GlobalRolePlatformViewer}, {iamv1alpha1.RoleKindMemberCluster, "viewer"}} {
		var report RoleReport
		for _, r := range c.Roles() {
			if r.Key == k {
				report = r
			}
		}
		if report.Reason != iamv1alpha1.RoleReasonInvalidRules || !strings.Contains(report.Message, smuggled.Name) {
			t.Errorf("%s: report = %+v, want InvalidRules naming %s", k, report, smuggled.Name)
		}
		flat, _ := c.Flat(k)
		want, _ := without.Flat(k)
		if slices.Contains(flat.EffectiveTemplates, smuggled.Name) || !reflect.DeepEqual(
			[][]rbacv1.PolicyRule{flat.Hub, flat.ScopeObject, flat.Member}, [][]rbacv1.PolicyRule{want.Hub, want.ScopeObject, want.Member}) {
			t.Errorf("%s: the smuggled template changed the compiled rules:\n got %s\nwant %s", k, js(flat), js(want))
		}
		if cls := Classify(flat, ProfileFull); cls.Member != PlacementTenantCluster {
			t.Errorf("%s: placed %s on a Full cluster, want tenant.cluster (read-only)", k, cls.Member)
		}
	}
	p := mustCluster(t, c, "prod")
	for _, r := range p.AdminRoles {
		if r.Name == names.MemberRole(names.LevelGlobal, iamv1alpha1.GlobalRolePlatformViewer) ||
			r.Name == names.MemberRole(names.LevelCluster, "viewer") {
			t.Errorf("%s delivered through system.admin", r.Name)
		}
	}
}

func TestSummarize(t *testing.T) {
	for _, tc := range []struct {
		reasons []string
		want    string
	}{
		{nil, iamv1alpha1.RoleReasonCompiled},
		{ss(iamv1alpha1.RoleReasonTemplateLevelMismatch), iamv1alpha1.RoleReasonTemplateLevelMismatch},
		{ss(iamv1alpha1.RoleReasonTemplateLevelMismatch, iamv1alpha1.RoleReasonTemplateNotFound), iamv1alpha1.RoleReasonTemplateNotFound},
		{ss(iamv1alpha1.RoleReasonTemplateNotFound, iamv1alpha1.RoleReasonInvalidRules), iamv1alpha1.RoleReasonInvalidRules},
	} {
		var problems []Problem
		for _, r := range tc.reasons {
			problems = append(problems, Problem{Reason: r, Message: r})
		}
		if got, _ := summarize(problems); got != tc.want {
			t.Errorf("summarize(%v) = %q, want %q", tc.reasons, got, tc.want)
		}
	}
}

// TestFlattenUnknownKind：未知的角色种类不展平。
func TestFlattenUnknownKind(t *testing.T) {
	f, problems := Flatten(Role{Key: RoleKey{"ClusterRole", "x"}, Templates: ss("a")}, nil)
	if len(problems) != 1 || problems[0].Reason != iamv1alpha1.RoleReasonInvalidRules || len(f.Member)+len(f.Hub) != 0 {
		t.Errorf("Flatten(unknown kind) = %+v, %+v", f, problems)
	}
}

func TestClassify(t *testing.T) {
	read := ss("get", "list", "watch")
	podsRead := []rbacv1.PolicyRule{pr(ss(""), ss("pods"), read)}
	podsWrite := []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("create"))}
	secretsRead := []rbacv1.PolicyRule{pr(ss(""), ss("secrets"), read)}
	nodesDelete := []rbacv1.PolicyRule{pr(ss(""), ss("nodes"), ss("delete"))}
	// 只读、不敏感，但不在租户上限之内（上限里没有这个组）。
	foreignRead := []rbacv1.PolicyRule{pr(ss("example.com"), ss("widgets"), read)}

	type want struct {
		member       Placement
		memberReason string
		admin        Placement
		adminReason  string
	}
	for _, tc := range []struct {
		name    string
		kind    iamv1alpha1.RoleKind
		member  []rbacv1.PolicyRule
		cadmin  bool
		profile Profile
		want    want
	}{
		{"global read on Full", iamv1alpha1.RoleKindGlobal, podsRead, false, ProfileFull, want{member: PlacementTenantCluster}},
		{"global read on Hub", iamv1alpha1.RoleKindGlobal, podsRead, false, ProfileHub, want{member: PlacementTenantCluster}},
		{"global write on Full", iamv1alpha1.RoleKindGlobal, podsWrite, false, ProfileFull, want{member: PlacementSystemAdmin}},
		{"global write on Hub", iamv1alpha1.RoleKindGlobal, podsWrite, false, ProfileHub,
			want{member: PlacementUndeliverable, memberReason: iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub}},
		{"cluster secrets on Full", iamv1alpha1.RoleKindMemberCluster, secretsRead, false, ProfileFull, want{member: PlacementSystemAdmin}},
		{"cluster secrets on Hub", iamv1alpha1.RoleKindMemberCluster, secretsRead, false, ProfileHub,
			want{member: PlacementUndeliverable, memberReason: iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub}},
		{"cluster node delete on Full", iamv1alpha1.RoleKindMemberCluster, nodesDelete, false, ProfileFull, want{member: PlacementSystemAdmin}},
		{"cluster foreign read on Full", iamv1alpha1.RoleKindMemberCluster, foreignRead, false, ProfileFull, want{member: PlacementSystemAdmin}},
		{"cluster foreign read on Hub", iamv1alpha1.RoleKindMemberCluster, foreignRead, false, ProfileHub,
			want{member: PlacementUndeliverable, memberReason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling}},
		{"restricted like Hub", iamv1alpha1.RoleKindGlobal, podsWrite, true, ProfileRestricted,
			want{member: PlacementUndeliverable, memberReason: iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub,
				admin: PlacementUndeliverable, adminReason: iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub}},
		{"cluster admin on Full", iamv1alpha1.RoleKindGlobal, podsRead, true, ProfileFull,
			want{member: PlacementTenantCluster, admin: PlacementSystemAdmin}},
		{"cluster admin on Hub", iamv1alpha1.RoleKindMemberCluster, nil, true, ProfileHub,
			want{admin: PlacementUndeliverable, adminReason: iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub}},
		{"no member rules", iamv1alpha1.RoleKindGlobal, nil, false, ProfileFull, want{}},
		{"workspace write in namespaces", iamv1alpha1.RoleKindWorkspace, append(podsWrite, secretsRead...), false, ProfileHub,
			want{member: PlacementTenantRoles}},
		{"project beyond namespaced ceiling", iamv1alpha1.RoleKindProject, nodesDelete, false, ProfileFull,
			want{member: PlacementUndeliverable, memberReason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling}},
		// namespaces 的 delete 在租户上限里，但不在命名空间内能授予的部分里。
		{"project namespace delete", iamv1alpha1.RoleKindProject, []rbacv1.PolicyRule{pr(ss(""), ss("namespaces"), ss("delete"))}, false, ProfileFull,
			want{member: PlacementUndeliverable, memberReason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling}},
		// bindClusterAdmin 只对平台级与集群级角色有意义。
		{"workspace bindClusterAdmin ignored", iamv1alpha1.RoleKindWorkspace, podsRead, true, ProfileFull, want{member: PlacementTenantRoles}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Flat{Role: Role{Key: RoleKey{tc.kind, "r"}, BindClusterAdmin: tc.cadmin}, Member: Canonical(tc.member)}
			got := Classify(f, tc.profile)
			w := Classification{Member: tc.want.member, MemberReason: tc.want.memberReason,
				ClusterAdmin: tc.want.admin, ClusterAdminReason: tc.want.adminReason}
			if got != w {
				t.Errorf("Classify = %+v, want %+v", got, w)
			}
		})
	}
}
