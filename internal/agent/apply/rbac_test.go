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
	"math/rand/v2"
	"reflect"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"
)

func rule(groups, resources, verbs []string, names ...string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: groups, Resources: resources, Verbs: verbs, ResourceNames: names}
}

func ss(s ...string) []string { return s }

func TestIntersectRules(t *testing.T) {
	cases := []struct {
		name string
		a, b []rbacv1.PolicyRule
		want []rbacv1.PolicyRule
	}{
		{name: "identical",
			a:    []rbacv1.PolicyRule{rule(ss(""), ss("pods"), ss("get", "list"))},
			b:    []rbacv1.PolicyRule{rule(ss(""), ss("pods"), ss("list", "get"))},
			want: []rbacv1.PolicyRule{rule(ss(""), ss("pods"), ss("get", "list"))}},
		{name: "verbs narrowed",
			a:    []rbacv1.PolicyRule{rule(ss(""), ss("pods", "services"), ss("get", "list", "delete"))},
			b:    []rbacv1.PolicyRule{rule(ss(""), ss("pods", "services"), ss("get", "watch"))},
			want: []rbacv1.PolicyRule{rule(ss(""), ss("pods", "services"), ss("get"))}},
		{name: "wildcard resource against explicit list keeps the explicit side",
			a:    []rbacv1.PolicyRule{rule(ss(""), ss("*"), ss("get"))},
			b:    []rbacv1.PolicyRule{rule(ss(""), ss("pods", "secrets"), ss("get", "list"))},
			want: []rbacv1.PolicyRule{rule(ss(""), ss("pods", "secrets"), ss("get"))}},
		{name: "wildcard verbs and groups",
			a:    []rbacv1.PolicyRule{rule(ss("*"), ss("deployments"), ss("*"))},
			b:    []rbacv1.PolicyRule{rule(ss("apps"), ss("deployments", "statefulsets"), ss("get", "patch"))},
			want: []rbacv1.PolicyRule{rule(ss("apps"), ss("deployments"), ss("get", "patch"))}},
		{name: "resource names: named ⊆ all names",
			a:    []rbacv1.PolicyRule{rule(ss("authentication.k8s.io"), ss("groups"), ss("impersonate:user-info"), "g1", "g2", "g3")},
			b:    []rbacv1.PolicyRule{rule(ss("authentication.k8s.io"), ss("groups"), ss("impersonate:user-info"), "g2", "g3", "g4")},
			want: []rbacv1.PolicyRule{rule(ss("authentication.k8s.io"), ss("groups"), ss("impersonate:user-info"), "g2", "g3")}},
		{name: "unnamed rule covers named atoms of the other side",
			a:    []rbacv1.PolicyRule{rule(ss(""), ss("configmaps"), ss("get"))},
			b:    []rbacv1.PolicyRule{rule(ss(""), ss("configmaps"), ss("get", "update"), "cm1")},
			want: []rbacv1.PolicyRule{rule(ss(""), ss("configmaps"), ss("get"), "cm1")}},
		{name: "subresource wildcard",
			a:    []rbacv1.PolicyRule{rule(ss("apps"), ss("*/scale"), ss("update"))},
			b:    []rbacv1.PolicyRule{rule(ss("apps"), ss("deployments", "deployments/scale"), ss("update"))},
			want: []rbacv1.PolicyRule{rule(ss("apps"), ss("deployments/scale"), ss("update"))}},
		{name: "non-resource URLs with a star suffix",
			a:    []rbacv1.PolicyRule{{NonResourceURLs: ss("/api*"), Verbs: ss("get")}},
			b:    []rbacv1.PolicyRule{{NonResourceURLs: ss("/api", "/apis/apps", "/healthz"), Verbs: ss("get", "post")}},
			want: []rbacv1.PolicyRule{{NonResourceURLs: ss("/api", "/apis/apps"), Verbs: ss("get")}}},
		{name: "disjoint", a: []rbacv1.PolicyRule{rule(ss(""), ss("pods"), ss("get"))}, b: []rbacv1.PolicyRule{rule(ss(""), ss("secrets"), ss("get"))}},
		{name: "empty", a: nil, b: []rbacv1.PolicyRule{rule(ss(""), ss("pods"), ss("get"))}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := IntersectRules(c.a, c.b)
			if !RulesEqual(got, c.want) {
				t.Fatalf("got %+v\nwant %+v", got, c.want)
			}
			if !rulesCover(c.a, got) || !rulesCover(c.b, got) {
				t.Fatalf("result %+v is wider than an input", got)
			}
			if again := IntersectRules(c.b, c.a); !reflect.DeepEqual(again, got) {
				t.Fatalf("not symmetric: %+v vs %+v", again, got)
			}
		})
	}
}

// TestIntersectRulesProperty：随机规则集上，交集不比任何一边宽，而且两边都允许的每个原子请求都在交集里。
func TestIntersectRulesProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pick := func(pool []string) []string {
		var out []string
		for _, p := range pool {
			if rng.IntN(3) == 0 {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			out = []string{pool[rng.IntN(len(pool))]}
		}
		return out
	}
	groups := []string{"", "apps", "*"}
	resources := []string{"pods", "pods/log", "deployments", "deployments/scale", "*/scale", "*", "secrets"}
	verbs := []string{"get", "list", "update", "*"}
	resNames := []string{"a", "b", "c"}
	gen := func() []rbacv1.PolicyRule {
		var rs []rbacv1.PolicyRule
		for range 1 + rng.IntN(3) {
			if rng.IntN(6) == 0 {
				rs = append(rs, rbacv1.PolicyRule{NonResourceURLs: pick([]string{"/healthz", "/api", "/api*", "*"}), Verbs: pick(verbs)})
				continue
			}
			r := rule(pick(groups), pick(resources), pick(verbs))
			if rng.IntN(3) == 0 {
				r.ResourceNames = pick(resNames)
			}
			rs = append(rs, r)
		}
		return rs
	}
	// 原子请求的全集：具体的组、资源、动词、名字（不含通配：通配不是请求）。
	var probes []rbacv1.PolicyRule
	for _, g := range []string{"", "apps"} {
		for _, r := range []string{"pods", "pods/log", "deployments", "deployments/scale", "secrets"} {
			for _, v := range []string{"get", "list", "update"} {
				probes = append(probes, rule(ss(g), ss(r), ss(v)))
				for _, n := range resNames {
					probes = append(probes, rule(ss(g), ss(r), ss(v), n))
				}
			}
		}
	}
	for _, u := range []string{"/healthz", "/api", "/apis"} {
		for _, v := range []string{"get", "list"} {
			probes = append(probes, rbacv1.PolicyRule{NonResourceURLs: ss(u), Verbs: ss(v)})
		}
	}
	allows := func(rules []rbacv1.PolicyRule, p rbacv1.PolicyRule) bool {
		ok, _ := rbacvalidation.Covers(rules, []rbacv1.PolicyRule{p})
		return ok
	}
	for i := range 2000 {
		a, b := gen(), gen()
		got := IntersectRules(a, b)
		for _, p := range probes {
			if allows(got, p) != (allows(a, p) && allows(b, p)) {
				t.Fatalf("case %d: probe %+v: intersection %v, a %v, b %v\na=%+v\nb=%+v\ngot=%+v",
					i, p, allows(got, p), allows(a, p), allows(b, p), a, b, got)
			}
		}
	}
}

func TestIntersectSubjects(t *testing.T) {
	g := func(n string) rbacv1.Subject {
		return rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: n}
	}
	gNoAPI := func(n string) rbacv1.Subject { return rbacv1.Subject{Kind: rbacv1.GroupKind, Name: n} }
	sa := func(ns, n string) rbacv1.Subject {
		return rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: ns, Name: n}
	}

	got := IntersectSubjects([]rbacv1.Subject{g("a"), g("b"), sa("x", "s")}, []rbacv1.Subject{gNoAPI("b"), g("c"), sa("x", "s"), sa("y", "s")})
	want := []rbacv1.Subject{gNoAPI("b"), sa("x", "s")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got := IntersectSubjects(nil, []rbacv1.Subject{g("a")}); got == nil || len(got) != 0 {
		t.Fatalf("empty intersection must be an empty, non-nil list, got %#v", got)
	}
	if !subjectsSubset([]rbacv1.Subject{gNoAPI("a")}, []rbacv1.Subject{g("a"), g("b")}) {
		t.Fatal("subset with defaulted apiGroup")
	}
	if subjectsSubset([]rbacv1.Subject{sa("x", "s")}, []rbacv1.Subject{sa("y", "s")}) {
		t.Fatal("service accounts in different namespaces are different subjects")
	}
}
