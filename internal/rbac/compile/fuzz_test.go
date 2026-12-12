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
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"

	"matrspace.com/matrspace/internal/rbac/names"
)

// 模糊测试用的小字母表：取值少，随机规则之间才会大量重叠，合并与拆分的各条路径都走得到；含各种通配。
var (
	fuzzGroups    = []string{"", "apps", "tenant.matrspace.com", "cluster.matrspace.com", "*"}
	fuzzResources = []string{"pods", "pods/log", "workspaces", "workspaces/status", "projects", "clusters", "*", "*/scale"}
	fuzzVerbs     = []string{"get", "list", "watch", "create", "delete", "*"}
	fuzzNames     = []string{"a", "b", "shop"}
	fuzzURLs      = []string{"/api", "/version", "/apis/*"}
)

// decodeRules 把任意字节确定地解成一组规则：每条规则 5 个字节，依次是组、资源、动词三个位图，对象名位图，
// 以及“非资源规则”的标志与路径位图。
func decodeRules(data []byte) []rbacv1.PolicyRule {
	pick := func(b byte, from []string) []string {
		var out []string
		for i, s := range from {
			if b&(1<<i) != 0 {
				out = append(out, s)
			}
		}
		return out
	}
	var rules []rbacv1.PolicyRule
	for len(data) >= 5 && len(rules) < 16 {
		b := data[:5]
		data = data[5:]
		if b[4]&0x80 != 0 {
			rules = append(rules, rbacv1.PolicyRule{NonResourceURLs: pick(b[4], fuzzURLs), Verbs: pick(b[2], fuzzVerbs)})
			continue
		}
		rules = append(rules, rbacv1.PolicyRule{
			APIGroups:     pick(b[0], fuzzGroups),
			Resources:     pick(b[1], fuzzResources),
			Verbs:         pick(b[2], fuzzVerbs),
			ResourceNames: pick(b[3], fuzzNames),
		})
	}
	return rules
}

// FuzzCanonical 核对规范化的三条不变式：授出的权限不变（Covers 双向）；再规范化一次不变（幂等）；各字段与
// 规则都已排序、无重复。另核对作用域对象拆分：两部分合起来是原来的权限，作用域部分只有作用域对象的资源。
func FuzzCanonical(f *testing.F) {
	f.Add([]byte{0x03, 0x01, 0x07, 0x00, 0x00})
	f.Add([]byte{0x04, 0x0c, 0x01, 0x04, 0x00, 0x04, 0x04, 0x02, 0x00, 0x00})
	f.Add([]byte{0x10, 0x40, 0x20, 0x00, 0x00, 0x01, 0x01, 0x01, 0x03, 0x00})
	f.Add([]byte{0x01, 0x80, 0x01, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x83})
	f.Fuzz(func(t *testing.T, data []byte) {
		rules := decodeRules(data)
		got := Canonical(rules)
		if ok, missing := rbacvalidation.Covers(got, rules); !ok {
			t.Fatalf("canonical form lost permissions %s\n in: %s\nout: %s", js(missing), js(rules), js(got))
		}
		if ok, extra := rbacvalidation.Covers(rules, got); !ok {
			t.Fatalf("canonical form added permissions %s\n in: %s\nout: %s", js(extra), js(rules), js(got))
		}
		if again := Canonical(got); !reflect.DeepEqual(again, got) {
			t.Fatalf("canonical form is not idempotent:\n once: %s\ntwice: %s", js(got), js(again))
		}
		for i, r := range got {
			for _, field := range [][]string{r.APIGroups, r.Resources, r.ResourceNames, r.NonResourceURLs, r.Verbs} {
				if !slices.IsSorted(field) || len(slices.Compact(slices.Clone(field))) != len(field) {
					t.Fatalf("rule %d has an unsorted or duplicated field: %s", i, js(r))
				}
			}
			if len(r.Verbs) > 1 && slices.Contains(r.Verbs, rbacv1.VerbAll) {
				t.Fatalf("rule %d keeps other verbs next to *: %s", i, js(r))
			}
		}
		for _, level := range []names.Level{names.LevelCluster, names.LevelWorkspace, names.LevelProject} {
			rest, scope := splitScopeObject(level, atomize(rules))
			merged := append(canonical(rest), canonical(scope)...)
			if ok, _ := rbacvalidation.Covers(merged, rules); !ok {
				t.Fatalf("%s split lost permissions: %s", level, js(rules))
			}
			so := scopeObject[level]
			for _, a := range scope {
				if a.group != so.group || (a.resource != so.resource && !strings.HasPrefix(a.resource, so.resource+"/")) {
					t.Fatalf("%s split put %+v into the scope-object part", level, a)
				}
			}
			for _, obj := range fuzzNames {
				for _, r := range bindScopeObject(canonical(scope), obj) {
					if !reflect.DeepEqual(r.ResourceNames, []string{obj}) {
						t.Fatalf("scope-object rule for %q not bound to it: %s", obj, js(r))
					}
				}
			}
		}
	})
}
