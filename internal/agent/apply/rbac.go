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
	"cmp"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"
)

// IntersectRules 返回规则集 a 与 b 的交集：允许的每个请求，a 与 b 都允许。
//
// 做法：把两边的规则拆成原子规则（一个组、一个资源、一个动词、至多一个资源名；或一个非资源路径、一个动词），
// 保留被对方覆盖的那些（覆盖按 kube-apiserver 授权的匹配规则判断，含 *、*/子资源、资源名缺省即全部、
// 非资源路径的 * 后缀，与 RBAC 防提权检查用的是同一个函数），再按（组, 资源, 动词）合并资源名、按动词合并
// 非资源路径。来自 a 而被 b 覆盖的原子 ⊆ a ∩ b，反之亦然，所以结果不比任何一边宽；两边各自的原子凡是另一边
// 允许的都留下，所以带通配的一边与写明的一边相交时不丢权限。
//
// 结果是确定的：与输入的写法与顺序无关，只与两边允许的请求有关（到原子的粒度）。
func IntersectRules(a, b []rbacv1.PolicyRule) []rbacv1.PolicyRule {
	var atoms []rbacv1.PolicyRule
	for _, pair := range [2][2][]rbacv1.PolicyRule{{a, b}, {b, a}} {
		for _, r := range pair[0] {
			for _, atom := range rbacvalidation.BreakdownRule(r) {
				if ok, _ := rbacvalidation.Covers(pair[1], []rbacv1.PolicyRule{atom}); ok {
					atoms = append(atoms, atom)
				}
			}
		}
	}
	return compactRules(atoms)
}

// RulesEqual 报告两组规则允许的请求是否相同（互相覆盖）。
func RulesEqual(a, b []rbacv1.PolicyRule) bool {
	return rulesCover(a, b) && rulesCover(b, a)
}

// rulesCover 报告 owner 是否允许 servant 允许的每个请求。
func rulesCover(owner, servant []rbacv1.PolicyRule) bool {
	ok, _ := rbacvalidation.Covers(owner, servant)
	return ok
}

// compactRules 把原子规则合并成确定顺序的少量规则：资源规则按（组, 资源, 动词）收集资源名（有不带资源名的
// 原子时它覆盖全部名字，名字不再列出），再把资源名集合相同的按（组, 资源名集合）合并动词与资源；非资源规则按
// 路径合并动词。
func compactRules(atoms []rbacv1.PolicyRule) []rbacv1.PolicyRule {
	type grv struct{ group, resource, verb string }
	names := map[grv]map[string]bool{} // nil 表示全部名字
	urls := map[string]map[string]bool{}
	for _, a := range atoms {
		if len(a.NonResourceURLs) > 0 {
			u := a.NonResourceURLs[0]
			if urls[u] == nil {
				urls[u] = map[string]bool{}
			}
			urls[u][a.Verbs[0]] = true
			continue
		}
		k := grv{a.APIGroups[0], a.Resources[0], a.Verbs[0]}
		cur, seen := names[k]
		switch {
		case len(a.ResourceNames) == 0:
			names[k] = nil
		case !seen:
			names[k] = map[string]bool{a.ResourceNames[0]: true}
		case cur != nil:
			cur[a.ResourceNames[0]] = true
		}
	}

	// 第一层：（组, 资源名集合, 资源）→ 动词；第二层：（组, 资源名集合, 动词集合）→ 资源。
	type grn struct{ group, resource, names string }
	verbs := map[grn][]string{}
	nameLists := map[string][]string{}
	for k, set := range names {
		list := sortedKeys(set)
		nk := strings.Join(list, "\x00")
		if set == nil {
			nk = "\x01" // 全部名字，与任何具体名字集合都不同
		}
		nameLists[nk] = list
		g := grn{k.group, k.resource, nk}
		verbs[g] = append(verbs[g], k.verb)
	}
	type gnv struct{ group, names, verbs string }
	resources := map[gnv][]string{}
	verbLists := map[string][]string{}
	for k, vs := range verbs {
		slices.Sort(vs)
		vk := strings.Join(vs, "\x00")
		verbLists[vk] = vs
		g := gnv{k.group, k.names, vk}
		resources[g] = append(resources[g], k.resource)
	}

	var out []rbacv1.PolicyRule
	for k, rs := range resources {
		slices.Sort(rs)
		r := rbacv1.PolicyRule{APIGroups: []string{k.group}, Resources: rs, Verbs: verbLists[k.verbs]}
		if l := nameLists[k.names]; len(l) > 0 {
			r.ResourceNames = l
		}
		out = append(out, r)
	}
	byVerbs := map[string][]string{}
	for u, vs := range urls {
		list := sortedKeys(vs)
		vk := strings.Join(list, "\x00")
		verbLists[vk] = list
		byVerbs[vk] = append(byVerbs[vk], u)
	}
	for vk, us := range byVerbs {
		slices.Sort(us)
		out = append(out, rbacv1.PolicyRule{NonResourceURLs: us, Verbs: verbLists[vk]})
	}
	slices.SortFunc(out, compareRules)
	return out
}

func compareRules(a, b rbacv1.PolicyRule) int {
	return cmp.Or(
		slices.Compare(a.NonResourceURLs, b.NonResourceURLs),
		slices.Compare(a.APIGroups, b.APIGroups),
		slices.Compare(a.Resources, b.Resources),
		slices.Compare(a.ResourceNames, b.ResourceNames),
		slices.Compare(a.Verbs, b.Verbs),
	)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// subjectKey 是绑定主体的比较键。User 与 Group 的 apiGroup 缺省为 rbac.authorization.k8s.io，ServiceAccount
// 的缺省为空（与 kube-apiserver 的默认值一致），所以写法不同的同一主体算同一个。
type subjectKey struct{ kind, apiGroup, namespace, name string }

func keyOfSubject(s rbacv1.Subject) subjectKey {
	g := s.APIGroup
	if g == "" && (s.Kind == rbacv1.UserKind || s.Kind == rbacv1.GroupKind) {
		g = rbacv1.GroupName
	}
	ns := ""
	if s.Kind == rbacv1.ServiceAccountKind {
		ns = s.Namespace
	}
	return subjectKey{s.Kind, g, ns, s.Name}
}

// IntersectSubjects 返回同时在 a 与 b 里的主体，保持 b 里的顺序与写法。
func IntersectSubjects(a, b []rbacv1.Subject) []rbacv1.Subject {
	in := make(map[subjectKey]bool, len(a))
	for _, s := range a {
		in[keyOfSubject(s)] = true
	}
	out := []rbacv1.Subject{}
	seen := map[subjectKey]bool{}
	for _, s := range b {
		k := keyOfSubject(s)
		if in[k] && !seen[k] {
			out = append(out, s)
			seen[k] = true
		}
	}
	return out
}

// subjectsSubset 报告 a 的每个主体都在 b 里。
func subjectsSubset(a, b []rbacv1.Subject) bool {
	in := make(map[subjectKey]bool, len(b))
	for _, s := range b {
		in[keyOfSubject(s)] = true
	}
	for _, s := range a {
		if !in[keyOfSubject(s)] {
			return false
		}
	}
	return true
}
