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
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

func pr(groups, resources, verbs []string, rn ...string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: groups, Resources: resources, Verbs: verbs, ResourceNames: rn}
}

func ss(s ...string) []string { return s }

func TestCanonical(t *testing.T) {
	read := ss("get", "list", "watch")
	for _, tc := range []struct {
		name string
		in   []rbacv1.PolicyRule
		want []rbacv1.PolicyRule
	}{
		{
			name: "verbs of the same resource are merged and sorted",
			in:   []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("watch", "get")), pr(ss(""), ss("pods"), ss("list", "get"))},
			want: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), read)},
		},
		{
			name: "resources with the same verbs are merged",
			in:   []rbacv1.PolicyRule{pr(ss(""), ss("services"), read), pr(ss(""), ss("pods"), read)},
			want: []rbacv1.PolicyRule{pr(ss(""), ss("pods", "services"), read)},
		},
		{
			name: "groups with identical resource sets are merged, others stay apart",
			in: []rbacv1.PolicyRule{
				pr(ss("apps"), ss("deployments"), read), pr(ss("batch"), ss("deployments"), read),
				pr(ss("batch"), ss("jobs"), read),
			},
			want: []rbacv1.PolicyRule{pr(ss("apps"), ss("deployments"), read), pr(ss("batch"), ss("deployments", "jobs"), read)},
		},
		{
			name: "a wildcard verb absorbs the others",
			in:   []rbacv1.PolicyRule{pr(ss("x.io"), ss("a"), ss("get")), pr(ss("x.io"), ss("a"), ss("*", "list"))},
			want: []rbacv1.PolicyRule{pr(ss("x.io"), ss("a"), ss("*"))},
		},
		{
			name: "rules with resourceNames are not merged with unrestricted ones",
			in:   []rbacv1.PolicyRule{pr(ss(""), ss("configmaps"), ss("get"), "b", "a", "a"), pr(ss(""), ss("configmaps"), ss("list"))},
			want: []rbacv1.PolicyRule{pr(ss(""), ss("configmaps"), ss("get"), "a", "b"), pr(ss(""), ss("configmaps"), ss("list"))},
		},
		{
			name: "rules that grant nothing disappear",
			in:   []rbacv1.PolicyRule{pr(nil, ss("pods"), read), pr(ss(""), nil, read), pr(ss(""), ss("pods"), nil)},
			want: []rbacv1.PolicyRule{},
		},
		// 没有校验过的输入也要精确：resourceNames: [""] 只匹配不带对象名的请求，不能变成不限对象名。
		{
			name: "resourceNames with the empty name stay restricted",
			in:   []rbacv1.PolicyRule{pr(ss(""), ss("configmaps"), ss("list"), ""), pr(ss(""), ss("configmaps"), ss("get"))},
			want: []rbacv1.PolicyRule{pr(ss(""), ss("configmaps"), ss("get")), pr(ss(""), ss("configmaps"), ss("list"), "")},
		},
		// 含 \x00 的项原样保留，不会与相邻的项拼成别的动词、资源或对象名。
		{
			name: "items containing NUL are not split",
			in: []rbacv1.PolicyRule{
				pr(ss(""), ss("pods\x00*"), ss("get\x00escalate\x00bind")), pr(ss(""), ss("pods\x00*"), ss("create")),
				pr(ss(""), ss("secrets"), ss("get"), "a\x00b"),
			},
			want: []rbacv1.PolicyRule{
				pr(ss(""), ss("pods\x00*"), ss("create", "get\x00escalate\x00bind")),
				pr(ss(""), ss("secrets"), ss("get"), "a\x00b"),
			},
		},
		{
			name: "non-resource URLs are kept and merged by verbs",
			in: []rbacv1.PolicyRule{
				{NonResourceURLs: ss("/version"), Verbs: ss("get")}, {NonResourceURLs: ss("/api"), Verbs: ss("get")},
				pr(ss(""), ss("pods"), ss("get")),
			},
			want: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("get")), {NonResourceURLs: ss("/api", "/version"), Verbs: ss("get")}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Canonical(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Canonical:\n got %s\nwant %s", js(got), js(tc.want))
			}
			assertEquivalent(t, tc.in, got)
		})
	}
}

// TestSetKey：集合的键单射、可还原；空集合与只含空串的集合不同。
func TestSetKey(t *testing.T) {
	sets := [][]string{
		nil, ss(""), ss("", "a"), ss("a"), ss("a", "b"), ss("a\x00b"), ss("a:b"), ss("1:a"), ss("a", "b:c"), ss("a:b", "c"),
		ss("get", "get\x00escalate"), ss("get\x00escalate", "bind"), ss("\xff", "\xfe"), ss("é"),
	}
	seen := map[string][]string{}
	for _, set := range sets {
		key := setKey(set)
		if prev, ok := seen[key]; ok {
			t.Errorf("setKey(%q) = setKey(%q) = %q", set, prev, key)
		}
		seen[key] = set
		if got := splitKey(key); !reflect.DeepEqual(got, set) {
			t.Errorf("splitKey(setKey(%q)) = %q", set, got)
		}
	}
	for _, bad := range []string{"x", "3:ab", "-1:", "1"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("splitKey(%q) did not panic on a malformed key", bad)
				}
			}()
			splitKey(bad)
		}()
	}
}

// TestCanonicalIgnoresOrder：同一份权限怎样拆、怎样排，规范形式都相同（确定性的基础）。
func TestCanonicalIgnoresOrder(t *testing.T) {
	s := catalogSnapshot(t)
	rng := rand.New(rand.NewPCG(1, 2))
	for _, tpl := range s.Templates {
		rules := toRBAC(tpl.Spec.MemberRules)
		if len(rules) == 0 {
			rules = toRBAC(tpl.Spec.HubRules)
		}
		want := Canonical(rules)
		for range 20 {
			shuffled := cloneRules(rules)
			rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			for i := range shuffled {
				r := &shuffled[i]
				rng.Shuffle(len(r.Verbs), func(i, j int) { r.Verbs[i], r.Verbs[j] = r.Verbs[j], r.Verbs[i] })
				rng.Shuffle(len(r.Resources), func(i, j int) { r.Resources[i], r.Resources[j] = r.Resources[j], r.Resources[i] })
			}
			// 再拆一条规则、重复一条，授出的权限不变。
			if len(shuffled[0].Verbs) > 1 {
				extra := *shuffled[0].DeepCopy()
				extra.Verbs = extra.Verbs[:1]
				shuffled = append(shuffled, extra)
			}
			if got := Canonical(shuffled); !reflect.DeepEqual(got, want) {
				t.Fatalf("template %q: canonical form depends on order:\n got %s\nwant %s", tpl.Name, js(got), js(want))
			}
		}
		assertEquivalent(t, rules, want)
	}
}

// assertEquivalent 用 kube-apiserver 防提权检查的 Covers 双向核对两组规则授出的权限相同。
func assertEquivalent(t *testing.T, a, b []rbacv1.PolicyRule) {
	t.Helper()
	if ok, missing := rbacvalidation.Covers(b, a); !ok {
		t.Errorf("canonical form lost permissions: %s", js(missing))
	}
	if ok, extra := rbacvalidation.Covers(a, b); !ok {
		t.Errorf("canonical form added permissions: %s", js(extra))
	}
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSplitScopeObject(t *testing.T) {
	tenantGroup, clusterGroup := "tenant.matrspace.com", "cluster.matrspace.com"
	rules := []rbacv1.PolicyRule{
		pr(ss(tenantGroup, "iam.matrspace.com"), ss("workspaces", "projects", "workspacerolebindings"), ss("get")),
		pr(ss(tenantGroup), ss("workspaces/status"), ss("update")),
		pr(ss(tenantGroup), ss("*"), ss("list")),
		pr(ss(clusterGroup), ss("clusters"), ss("get")),
	}
	for _, tc := range []struct {
		level       names.Level
		rest, scope []rbacv1.PolicyRule
	}{
		{
			level: names.LevelGlobal,
			rest:  Canonical(rules),
		},
		{
			level: names.LevelWorkspace,
			rest: Canonical([]rbacv1.PolicyRule{
				pr(ss("iam.matrspace.com"), ss("workspaces", "projects", "workspacerolebindings"), ss("get")),
				pr(ss(tenantGroup), ss("projects", "workspacerolebindings"), ss("get")),
				// 资源通配留在作用域命名空间的规则里：只写明的资源名才变成对作用域对象的授权。
				pr(ss(tenantGroup), ss("*"), ss("list")),
				pr(ss(clusterGroup), ss("clusters"), ss("get")),
			}),
			scope: []rbacv1.PolicyRule{pr(ss(tenantGroup), ss("workspaces"), ss("get")), pr(ss(tenantGroup), ss("workspaces/status"), ss("update"))},
		},
		{
			level: names.LevelProject,
			rest: Canonical([]rbacv1.PolicyRule{
				pr(ss(tenantGroup, "iam.matrspace.com"), ss("workspaces", "workspacerolebindings"), ss("get")),
				pr(ss("iam.matrspace.com"), ss("projects"), ss("get")),
				pr(ss(tenantGroup), ss("workspaces/status"), ss("update")),
				pr(ss(tenantGroup), ss("*"), ss("list")),
				pr(ss(clusterGroup), ss("clusters"), ss("get")),
			}),
			scope: []rbacv1.PolicyRule{pr(ss(tenantGroup), ss("projects"), ss("get"))},
		},
		{
			level: names.LevelCluster,
			rest: Canonical([]rbacv1.PolicyRule{
				pr(ss(tenantGroup, "iam.matrspace.com"), ss("workspaces", "projects", "workspacerolebindings"), ss("get")),
				pr(ss(tenantGroup), ss("workspaces/status"), ss("update")),
				pr(ss(tenantGroup), ss("*"), ss("list")),
			}),
			scope: []rbacv1.PolicyRule{pr(ss(clusterGroup), ss("clusters"), ss("get"))},
		},
	} {
		t.Run(string(tc.level), func(t *testing.T) {
			rest, scope := splitScopeObject(tc.level, atomize(rules))
			gotRest, gotScope := canonical(rest), canonical(scope)
			if !reflect.DeepEqual(gotRest, tc.rest) {
				t.Errorf("rest:\n got %s\nwant %s", js(gotRest), js(tc.rest))
			}
			if len(tc.scope) == 0 {
				tc.scope = []rbacv1.PolicyRule{}
			}
			if !reflect.DeepEqual(gotScope, tc.scope) {
				t.Errorf("scope:\n got %s\nwant %s", js(gotScope), js(tc.scope))
			}
			// 拆开的两部分合起来还是原来的权限。
			assertEquivalent(t, rules, append(slices.Clone(gotRest), gotScope...))
		})
	}
}

func TestBindScopeObject(t *testing.T) {
	g := "tenant.matrspace.com"
	rules := []rbacv1.PolicyRule{
		pr(ss(g), ss("workspaces"), ss("get")),
		pr(ss(g), ss("workspaces"), ss("update"), "shop", "lab"),
		pr(ss(g), ss("workspaces/status"), ss("patch"), "other"),
	}
	got := bindScopeObject(rules, "shop")
	want := []rbacv1.PolicyRule{pr(ss(g), ss("workspaces"), ss("get", "update"), "shop")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bindScopeObject(shop):\n got %s\nwant %s", js(got), js(want))
	}
	if got := bindScopeObject(rules[2:], "shop"); got != nil {
		t.Errorf("rules naming only other objects must grant nothing on shop, got %s", js(got))
	}
	if got := bindScopeObject(nil, "shop"); got != nil {
		t.Errorf("no rules: got %s", js(got))
	}
}

func iamRules(rules ...rbacv1.PolicyRule) []iamv1alpha1.PolicyRule {
	out := make([]iamv1alpha1.PolicyRule, len(rules))
	for i, r := range rules {
		out[i] = iamv1alpha1.PolicyRule{Verbs: r.Verbs, APIGroups: r.APIGroups, Resources: r.Resources,
			ResourceNames: r.ResourceNames, NonResourceURLs: r.NonResourceURLs}
	}
	return out
}

// TestTemplateProblems：RoleTemplate 的 CRD 校验在 Go 里再查一遍，每条规则各有一例。
func TestTemplateProblems(t *testing.T) {
	levels := []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelProject}
	good := pr(ss(""), ss("pods"), ss("get"))
	for _, tc := range []struct {
		name        string
		levels      []iamv1alpha1.RoleLevel
		hub, member []rbacv1.PolicyRule
		want        string // 问题里应有的片段；空表示合法
	}{
		{name: "valid", member: []rbacv1.PolicyRule{good}, hub: []rbacv1.PolicyRule{pr(ss("tenant.matrspace.com"), ss("*"), ss("*"))}},
		{name: "no levels", levels: []iamv1alpha1.RoleLevel{}, want: "levels must not be empty"},
		{name: "unknown level", levels: []iamv1alpha1.RoleLevel{"Cosmic"}, want: `unknown level "Cosmic"`},
		{name: "member wildcard verb", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("*"))}, want: `verb "*" is not allowed in memberRules`},
		{name: "member escalate", member: []rbacv1.PolicyRule{pr(ss("rbac.authorization.k8s.io"), ss("roles"), ss("escalate"))}, want: `verb "escalate"`},
		{name: "member bind", member: []rbacv1.PolicyRule{pr(ss("rbac.authorization.k8s.io"), ss("roles"), ss("bind"))}, want: `verb "bind"`},
		{name: "member impersonate", member: []rbacv1.PolicyRule{pr(ss(""), ss("users"), ss("impersonate"))}, want: `verb "impersonate" is not allowed`},
		{name: "member constrained impersonate", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("impersonate-on:user-info:get"))}, want: "is not allowed"},
		{name: "member wildcard group", member: []rbacv1.PolicyRule{pr(ss("*"), ss("pods"), ss("get"))}, want: "wildcard apiGroups"},
		{name: "member wildcard resource", member: []rbacv1.PolicyRule{pr(ss(""), ss("*"), ss("get"))}, want: "wildcard resources"},
		{name: "member wildcard subresource", member: []rbacv1.PolicyRule{pr(ss(""), ss("*/status"), ss("get"))}, want: "wildcard resources"},
		{name: "member non-resource URL", member: []rbacv1.PolicyRule{{NonResourceURLs: ss("/healthz"), Verbs: ss("get")}}, want: "nonResourceURLs"},
		{name: "member empty verbs", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), nil)}, want: "verbs must not be empty"},
		{name: "hub foreign group", hub: []rbacv1.PolicyRule{pr(ss(""), ss("secrets"), ss("get"))}, want: `API group "" is not a platform group`},
		{name: "hub wildcard group", hub: []rbacv1.PolicyRule{pr(ss("*"), ss("*"), ss("get"))}, want: `API group "*" is not a platform group`},
		{name: "hub impersonate", hub: []rbacv1.PolicyRule{pr(ss("iam.matrspace.com"), ss("users"), ss("impersonate:user-info"))}, want: "is not allowed"},
		{name: "hub missing resources", hub: []rbacv1.PolicyRule{pr(ss("iam.matrspace.com"), nil, ss("get"))}, want: "apiGroups and resources must not be empty"},
		// 空串与控制字符（CRD 的 CEL 只比整串，带 \x00 的动词过得了 v != 'escalate'）。
		{name: "core group is valid", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("get"))}},
		{name: "member empty verb", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("get", ""))}, want: "verbs must not contain empty strings"},
		{name: "member empty resource", member: []rbacv1.PolicyRule{pr(ss(""), ss(""), ss("get"))}, want: "resources must not contain empty strings"},
		{name: "member empty resource name", member: []rbacv1.PolicyRule{pr(ss(""), ss("configmaps"), ss("get"), "")}, want: "resourceNames must not contain empty strings"},
		{name: "hub empty resource name", hub: []rbacv1.PolicyRule{pr(ss("tenant.matrspace.com"), ss("workspaces"), ss("get"), "")}, want: "resourceNames must not contain empty strings"},
		{name: "member NUL in verbs", member: []rbacv1.PolicyRule{pr(ss("rbac.authorization.k8s.io"), ss("clusterroles"), ss("get\x00escalate\x00bind"))},
			want: `verbs entry "get\x00escalate\x00bind" contains control or non-printable characters`},
		{name: "member NUL in resources", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods\x00*"), ss("get"))},
			want: `resources entry "pods\x00*" contains control`},
		{name: "member NUL in apiGroups", member: []rbacv1.PolicyRule{pr(ss("apps\x00*"), ss("pods"), ss("get"))}, want: `apiGroups entry "apps\x00*" contains control`},
		{name: "member NUL in resourceNames", member: []rbacv1.PolicyRule{pr(ss(""), ss("secrets"), ss("get"), "a\x00b")}, want: `resourceNames entry "a\x00b" contains control`},
		{name: "member newline", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("get\nlist"))}, want: "contains control"},
		{name: "member zero-width space", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("get\u200b"))}, want: "non-printable"},
		{name: "member invalid UTF-8", member: []rbacv1.PolicyRule{pr(ss(""), ss("pods\xff"), ss("get"))}, want: "non-printable"},
		{name: "hub NUL in verbs", hub: []rbacv1.PolicyRule{pr(ss("iam.matrspace.com"), ss("users"), ss("get\x00impersonate"))}, want: "contains control"},
		{name: "hub NUL in resources", hub: []rbacv1.PolicyRule{pr(ss("tenant.matrspace.com"), ss("projects\x00workspaces"), ss("get"))}, want: "contains control"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := levels
			if tc.levels != nil {
				l = tc.levels
			}
			tpl := &iamv1alpha1.RoleTemplate{Spec: iamv1alpha1.RoleTemplateSpec{Levels: l, HubRules: iamRules(tc.hub...), MemberRules: iamRules(tc.member...)}}
			got := strings.Join(templateProblems(tpl), "; ")
			switch {
			case tc.want == "" && got != "":
				t.Errorf("unexpected problems: %s", got)
			case tc.want != "" && !strings.Contains(got, tc.want):
				t.Errorf("problems %q do not mention %q", got, tc.want)
			}
		})
	}
}

// TestBuiltinTemplatesAreValid：内置目录的模板全部通过编译器的校验，hub 规则都在编译身份能授出的范围之内。
func TestBuiltinTemplatesAreValid(t *testing.T) {
	s := catalogSnapshot(t)
	grantable := HubGrantableRules()
	for i := range s.Templates {
		tpl := &s.Templates[i]
		if p := templateProblems(tpl); len(p) > 0 {
			t.Errorf("built-in template %q: %v", tpl.Name, p)
		}
		if ok, missing := rbacvalidation.Covers(grantable, toRBAC(tpl.Spec.HubRules)); !ok {
			t.Errorf("built-in template %q: hub rules beyond HubGrantableRules: %s", tpl.Name, js(missing))
		}
	}
}
