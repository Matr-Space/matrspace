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
// 另有没有校验过的输入才会有的项：空串（resourceNames: [""] 只匹配不带对象名的请求，不等于不限对象名），
// 以及含 \x00 的项（与别的项拼起来像几个合法的项，如 "get\x00escalate"、"pods\x00*"、"a\x00b"）。
// 规范化要对它们同样精确：键不单射时，这些项会被还原成模板没有写的动词、通配资源或对象名。
var (
	fuzzGroups    = []string{"", "apps", "tenant.matrspace.com", "cluster.matrspace.com", "*", "apps\x00*"}
	fuzzResources = []string{"pods", "pods/log", "workspaces", "workspaces/status", "projects", "clusters", "*", "*/scale",
		"", "pods\x00*", "workspaces\x00projects"}
	fuzzVerbs = []string{"get", "list", "watch", "create", "delete", "*", "", "get\x00escalate"}
	fuzzNames = []string{"a", "b", "shop", "", "a\x00b"}
	fuzzURLs  = []string{"/api", "/version", "/apis/*", "", "/api\x00/version"}
)

// decodeRules 把任意字节确定地解成一组规则：每条规则 6 个字节，依次是组位图、资源位图（两个字节）、动词位图、
// 对象名位图，以及“非资源规则”的标志（最高位）与路径位图。
func decodeRules(data []byte) []rbacv1.PolicyRule {
	pick := func(bits uint16, from []string) []string {
		var out []string
		for i, s := range from {
			if bits&(1<<i) != 0 {
				out = append(out, s)
			}
		}
		return out
	}
	var rules []rbacv1.PolicyRule
	for len(data) >= 6 && len(rules) < 16 {
		b := data[:6]
		data = data[6:]
		if b[5]&0x80 != 0 {
			rules = append(rules, rbacv1.PolicyRule{NonResourceURLs: pick(uint16(b[5]), fuzzURLs), Verbs: pick(uint16(b[3]), fuzzVerbs)})
			continue
		}
		rules = append(rules, rbacv1.PolicyRule{
			APIGroups:     pick(uint16(b[0]), fuzzGroups),
			Resources:     pick(uint16(b[1])|uint16(b[2])<<8, fuzzResources),
			Verbs:         pick(uint16(b[3]), fuzzVerbs),
			ResourceNames: pick(uint16(b[4]), fuzzNames),
		})
	}
	return rules
}

// FuzzCanonical 核对规范化的三条不变式：授出的权限不变（Covers 双向）；再规范化一次不变（幂等）；各字段与
// 规则都已排序、无重复。另核对作用域对象拆分：两部分合起来是原来的权限，作用域部分只有作用域对象的资源。
func FuzzCanonical(f *testing.F) {
	f.Add([]byte{0x03, 0x01, 0x00, 0x07, 0x00, 0x00})
	f.Add([]byte{0x04, 0x0c, 0x00, 0x01, 0x04, 0x00, 0x04, 0x04, 0x00, 0x02, 0x00, 0x00})
	f.Add([]byte{0x10, 0x40, 0x00, 0x20, 0x00, 0x00, 0x01, 0x01, 0x00, 0x01, 0x03, 0x00})
	f.Add([]byte{0x01, 0x80, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x83})
	// 拼起来像别的项：get 与 "get\x00escalate"，pods、* 与 "pods\x00*"，a、b 与 "a\x00b"；resourceNames: [""]。
	f.Add([]byte{0x01, 0x41, 0x02, 0x81, 0x13, 0x00, 0x01, 0x01, 0x00, 0x01, 0x08, 0x00})
	// 空串与含 \x00 的路径。
	f.Add([]byte{0x00, 0x00, 0x00, 0x01, 0x00, 0x9b})
	f.Fuzz(func(t *testing.T, data []byte) {
		rules := decodeRules(data)
		got := Canonical(rules)
		if ok, missing := rbacvalidation.Covers(got, rules); !ok {
			t.Fatalf("canonical form lost permissions %s\n in: %s\nout: %s", js(missing), js(rules), js(got))
		}
		if ok, extra := rbacvalidation.Covers(rules, got); !ok {
			t.Fatalf("canonical form added permissions %s\n in: %s\nout: %s", js(extra), js(rules), js(got))
		}
		// 通过模板校验的规则，规范形式也通过：规范化不会把合法的输入变成带禁用动词或通配的规则。
		if valid := !slices.ContainsFunc(rules, func(r rbacv1.PolicyRule) bool { return len(memberRuleProblems(r)) > 0 }); valid {
			for _, r := range got {
				if p := memberRuleProblems(r); len(p) > 0 {
					t.Fatalf("canonical form of valid member rules is invalid: %v\n in: %s\nout: %s", p, js(rules), js(got))
				}
			}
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
