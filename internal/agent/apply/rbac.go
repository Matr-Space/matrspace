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

// IntersectRules 返回规则集 a 与 b 的交集：允许的请求恰好是 a 与 b 都允许的请求。
//
// 一条规则是各维的笛卡儿积（组 × 资源 × 动词 × 资源名，或非资源路径 × 动词），两组规则各是这种“盒子”的并，
// 所以交集是两两相交的并，两个盒子相交就是逐维相交。每一维按 kube-apiserver 授权的匹配规则求交：组与动词的
// *；资源的 *、精确的 资源[/子资源] 与 */子资源；资源名缺省即全部名字；非资源路径的精确值与 * 后缀的前缀。
// 这样两边在不同维上用通配时（例如 {*, pods} 与 {apps, *}）也不丢掉两边都允许的请求。
//
// 结果先拆成原子规则再按 compactRules 合并，与输入的写法和顺序无关。
func IntersectRules(a, b []rbacv1.PolicyRule) []rbacv1.PolicyRule {
	var boxes []rbacv1.PolicyRule
	for _, ra := range a {
		for _, rb := range b {
			if r, ok := intersectResourceRules(ra, rb); ok {
				boxes = append(boxes, r)
			}
			if r, ok := intersectNonResourceRules(ra, rb); ok {
				boxes = append(boxes, r)
			}
		}
	}
	var atoms []rbacv1.PolicyRule
	for _, r := range boxes {
		atoms = append(atoms, rbacvalidation.BreakdownRule(r)...)
	}
	return compactRules(atoms)
}

func intersectResourceRules(a, b rbacv1.PolicyRule) (rbacv1.PolicyRule, bool) {
	groups := intersectWithStar(a.APIGroups, b.APIGroups, rbacv1.APIGroupAll)
	verbs := intersectWithStar(a.Verbs, b.Verbs, rbacv1.VerbAll)
	var resources []string
	for _, x := range a.Resources {
		for _, y := range b.Resources {
			if r, ok := intersectResource(x, y); ok && !slices.Contains(resources, r) {
				resources = append(resources, r)
			}
		}
	}
	var names []string
	switch {
	case len(a.ResourceNames) == 0:
		names = slices.Clone(b.ResourceNames)
	case len(b.ResourceNames) == 0:
		names = slices.Clone(a.ResourceNames)
	default:
		for _, n := range a.ResourceNames {
			if slices.Contains(b.ResourceNames, n) && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		if len(names) == 0 {
			return rbacv1.PolicyRule{}, false // 两边各自限了名字，且没有共同的名字
		}
	}
	if len(groups) == 0 || len(verbs) == 0 || len(resources) == 0 {
		return rbacv1.PolicyRule{}, false
	}
	return rbacv1.PolicyRule{APIGroups: groups, Resources: resources, Verbs: verbs, ResourceNames: names}, true
}

func intersectNonResourceRules(a, b rbacv1.PolicyRule) (rbacv1.PolicyRule, bool) {
	verbs := intersectWithStar(a.Verbs, b.Verbs, rbacv1.VerbAll)
	var urls []string
	for _, x := range a.NonResourceURLs {
		for _, y := range b.NonResourceURLs {
			if u, ok := intersectURL(x, y); ok && !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
	}
	if len(verbs) == 0 || len(urls) == 0 {
		return rbacv1.PolicyRule{}, false
	}
	return rbacv1.PolicyRule{NonResourceURLs: urls, Verbs: verbs}, true
}

// intersectWithStar 求组或动词这一维的交集：一边有 star 时取另一边。
func intersectWithStar(a, b []string, star string) []string {
	switch {
	case slices.Contains(a, star):
		return slices.Clone(b)
	case slices.Contains(b, star):
		return slices.Clone(a)
	}
	var out []string
	for _, x := range a {
		if slices.Contains(b, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// intersectResource 求两个资源写法的交集：* 匹配一切（含子资源）；*/<子资源> 匹配任意资源的该子资源；其余精确匹配
// （与 kube-apiserver 的 rbac.ResourceMatches 一致）。
func intersectResource(x, y string) (string, bool) {
	switch {
	case x == rbacv1.ResourceAll:
		return y, true
	case y == rbacv1.ResourceAll:
		return x, true
	case x == y:
		return x, true
	}
	sx, wx := strings.CutPrefix(x, "*/")
	sy, wy := strings.CutPrefix(y, "*/")
	switch {
	case wx && wy:
		return "", false // 两个不同的 */<子资源>
	case wx:
		if _, sub, ok := strings.Cut(y, "/"); ok && sub == sx {
			return y, true
		}
	case wy:
		if _, sub, ok := strings.Cut(x, "/"); ok && sub == sy {
			return x, true
		}
	}
	return "", false
}

// intersectURL 求两个非资源路径写法的交集：以 * 结尾的是前缀（单独的 * 匹配一切），其余精确匹配（与
// kube-apiserver 的 rbac.NonResourceURLMatches 一致）。
func intersectURL(x, y string) (string, bool) {
	px, wx := strings.CutSuffix(x, "*")
	py, wy := strings.CutSuffix(y, "*")
	switch {
	case wx && wy:
		if strings.HasPrefix(py, px) {
			return y, true
		}
		if strings.HasPrefix(px, py) {
			return x, true
		}
	case wx:
		if strings.HasPrefix(y, px) {
			return y, true
		}
	case wy:
		if strings.HasPrefix(x, py) {
			return x, true
		}
	case x == y:
		return x, true
	}
	return "", false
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
