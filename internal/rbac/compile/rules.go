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
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	rbacv1 "k8s.io/api/rbac/v1"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// atom 是规则拆到最细的一个授权：资源规则是一个 API 组里一个资源（带或不带对象名集合）上的一个动词；
// 非资源规则是一个路径上的一个动词。RBAC 的授权是全部规则授权的并集，一条规则授权的是各字段的笛卡儿积，
// 所以拆成 atom 再合并不改变授出的权限：规范化、拆分作用域对象都在 atom 上做。
type atom struct {
	nonResource bool
	group       string
	resource    string
	// names 是 resourceNames 排序去重后的集合键（setKey），空串表示不限对象名。对象名集合整体作为键，不拆成
	// 单个名字：带对象名的规则与不带的规则授出的范围不同，不能合并。
	names string
	url   string
	verb  string
}

// atomize 把规则拆成 atom。字段为空的规则什么都不授予，拆出来也是空的。
func atomize(rules []rbacv1.PolicyRule) []atom {
	var out []atom
	for _, r := range rules {
		rn := namesKey(r.ResourceNames)
		for _, v := range r.Verbs {
			for _, g := range r.APIGroups {
				for _, res := range r.Resources {
					out = append(out, atom{group: g, resource: res, names: rn, verb: v})
				}
			}
			for _, u := range r.NonResourceURLs {
				out = append(out, atom{nonResource: true, url: u, verb: v})
			}
		}
	}
	return out
}

// namesKey 返回对象名集合的键：不带对象名（不限）是空串，resourceNames: [""] 是 setKey([""])，两者不同——
// [""] 只匹配不带对象名的请求（如 list），不能当成不限对象名。
func namesKey(rn []string) string {
	s := slices.Clone(rn)
	slices.Sort(s)
	return setKey(slices.Compact(s))
}

// setKey 把排好序、去过重的字符串集合编成一个键，splitKey 是它的逆。每一项写成“十进制字节数:内容”，所以
// 不同的集合一定得到不同的键，键也能原样还原：项里含 \x00、冒号或任何别的字节都不会与相邻的项混淆。
// 规范化按键合并规则、再从键还原字段，键不单射就会把 ["get\x00escalate"] 这样一个动词还原成 get 与
// escalate 两个，凭空授出模板没有写的权限；空集合是空串，与只含空串的集合（"0:"）不同。
func setKey(sorted []string) string {
	var b strings.Builder
	for _, s := range sorted {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	return b.String()
}

// splitKey 还原 setKey 编的集合；空串还原成 nil。键只由 setKey 产生，格式不对说明本包有错，直接 panic，
// 不猜一个结果出来。
func splitKey(key string) []string {
	var out []string
	for rest := key; rest != ""; {
		n, item, ok := strings.Cut(rest, ":")
		size, err := strconv.Atoi(n)
		if !ok || err != nil || size < 0 || size > len(item) {
			panic(fmt.Sprintf("malformed set key %q", key))
		}
		out = append(out, item[:size])
		rest = item[size:]
	}
	return out
}

// canonical 把 atom 合并成规范形式的规则：
//
//  1. 同一个（组, 资源, 对象名集合）或同一个路径的动词取并集；含 * 时只留 *（* 已匹配全部动词）。
//  2. 资源规则先按（对象名集合, 动词集合, 组）合并资源，再按（对象名集合, 动词集合, 资源集合）合并组：
//     只把资源集合完全相同的组并进一条规则，所以合并后授出的仍恰好是原来的笛卡儿积。
//  3. 非资源规则按动词集合合并路径。
//  4. 每个字段排序，规则按 JSON 排序。
//
// 结果与输入授出完全相同的权限（测试与模糊测试用 Covers 双向核对），且只取决于授出的权限本身：模板怎样
// 拆分、顺序怎样排、写没写重复的规则都不影响结果。集合的键用 setKey，所以这对没有校验过的输入（空串、
// 含 \x00 等任意字节的项）同样成立。
func canonical(atoms []atom) []rbacv1.PolicyRule {
	type target struct {
		nonResource         bool
		group, resource, rn string
		url                 string
	}
	verbs := map[target]map[string]bool{}
	for _, a := range atoms {
		t := target{nonResource: a.nonResource, group: a.group, resource: a.resource, rn: a.names, url: a.url}
		if verbs[t] == nil {
			verbs[t] = map[string]bool{}
		}
		verbs[t][a.verb] = true
	}

	// 第一层：（对象名集合, 动词集合, 组）→ 资源；非资源：动词集合 → 路径。
	type byGroup struct{ rn, verbs, group string }
	resources := map[byGroup][]string{}
	urls := map[string][]string{}
	for t, vs := range verbs {
		vk := verbsKey(vs)
		if t.nonResource {
			urls[vk] = append(urls[vk], t.url)
			continue
		}
		k := byGroup{rn: t.rn, verbs: vk, group: t.group}
		resources[k] = append(resources[k], t.resource)
	}

	// 第二层：（对象名集合, 动词集合, 资源集合）→ 组。
	type byResources struct{ rn, verbs, resources string }
	groups := map[byResources][]string{}
	for k, rs := range resources {
		slices.Sort(rs)
		rk := byResources{rn: k.rn, verbs: k.verbs, resources: setKey(slices.Compact(rs))}
		groups[rk] = append(groups[rk], k.group)
	}

	out := make([]rbacv1.PolicyRule, 0, len(groups)+len(urls))
	for k, gs := range groups {
		slices.Sort(gs)
		out = append(out, rbacv1.PolicyRule{
			APIGroups:     slices.Compact(gs),
			Resources:     splitKey(k.resources),
			ResourceNames: splitKey(k.rn),
			Verbs:         splitKey(k.verbs),
		})
	}
	for vk, us := range urls {
		slices.Sort(us)
		out = append(out, rbacv1.PolicyRule{
			NonResourceURLs: slices.Compact(us),
			Verbs:           splitKey(vk),
		})
	}
	sortRules(out)
	return out
}

// verbsKey 返回动词集合的键（setKey）；含 * 时集合只有 *。
func verbsKey(vs map[string]bool) string {
	if vs[rbacv1.VerbAll] {
		return setKey([]string{rbacv1.VerbAll})
	}
	return setKey(slices.Sorted(maps.Keys(vs)))
}

// sortRules 按 JSON 排序规则（各字段已排好序，JSON 是确定的）。
func sortRules(rules []rbacv1.PolicyRule) {
	type keyed struct {
		key  string
		rule rbacv1.PolicyRule
	}
	ks := make([]keyed, len(rules))
	for i, r := range rules {
		b, err := json.Marshal(r)
		if err != nil {
			// PolicyRule 只有字符串切片，编码不会失败。
			panic(fmt.Sprintf("marshal PolicyRule: %v", err))
		}
		ks[i] = keyed{string(b), r}
	}
	slices.SortFunc(ks, func(a, b keyed) int { return strings.Compare(a.key, b.key) })
	for i := range ks {
		rules[i] = ks[i].rule
	}
}

// Canonical 返回与 rules 授出完全相同权限的规范形式规则（见 canonical）。不改 rules。
func Canonical(rules []rbacv1.PolicyRule) []rbacv1.PolicyRule { return canonical(atomize(rules)) }

// scopeObject 是集群级、企业空间级、项目级角色的作用域对象本身的资源：这些资源是集群级的（clusters、
// workspaces），或在别的命名空间里（projects 在 matr-ws-<企业空间>），作用域命名空间里的 RoleBinding 授不到，
// 要按（作用域对象, 角色）单独授予，规则带 resourceNames: [<对象>]（tenancy C8，RFC 0001 §10.1）。
var scopeObject = map[names.Level]struct{ group, resource string }{
	names.LevelCluster:   {clusterv1alpha1.GroupVersion.Group, "clusters"},
	names.LevelWorkspace: {tenantv1alpha1.GroupVersion.Group, "workspaces"},
	names.LevelProject:   {tenantv1alpha1.GroupVersion.Group, "projects"},
}

// splitScopeObject 把 hub 规则的 atom 分成两部分：落在 level 的作用域对象上的（资源本身与它的子资源，
// 如 workspaces、workspaces/status），其余的。平台级没有作用域对象。
//
// 只按写明的资源名拆：资源写 * 的规则留在其余部分里，编进作用域命名空间的 RoleBinding，那里授不到集群级的
// 作用域对象，所以通配不会变成对作用域对象的授权。要授予作用域对象，模板须写明资源名。
func splitScopeObject(level names.Level, atoms []atom) (rest, scope []atom) {
	so, ok := scopeObject[level]
	if !ok {
		return atoms, nil
	}
	for _, a := range atoms {
		if !a.nonResource && a.group == so.group &&
			(a.resource == so.resource || strings.HasPrefix(a.resource, so.resource+"/")) {
			scope = append(scope, a)
			continue
		}
		rest = append(rest, a)
	}
	return rest, scope
}

// bindScopeObject 把作用域对象规则限定到对象 object：不带对象名的规则加上 resourceNames: [object]；带对象名
// 的规则只在对象名集合含 object 时保留，并收窄成只含 object。结果为空表示对这个对象什么都不授予。
func bindScopeObject(rules []rbacv1.PolicyRule, object string) []rbacv1.PolicyRule {
	var atoms []atom
	key := setKey([]string{object})
	for _, a := range atomize(rules) {
		if a.names != "" && !slices.Contains(splitKey(a.names), object) {
			continue
		}
		a.names = key
		atoms = append(atoms, a)
	}
	if len(atoms) == 0 {
		return nil
	}
	return canonical(atoms)
}

// hubGroups 是 hub 规则允许的 API 组：内核六组与可观测的虚拟资源组（RoleTemplate 的 CRD 校验）。
func hubGroups() []string {
	return append(ceiling.KernelPlatformGroups(), ceiling.ObservabilityGroup)
}

// HubGrantableRules 返回 hub 编译产物可能授出的全部权限：hub 规则允许的各平台组上的全部资源与动词，加
// hub 组清单分片用的 authentication.k8s.io groups 的 impersonate:user-info（不带对象名）。
//
// RBAC 编译身份 matr-rbac-compiler 持有这些权限，就能按 RBAC 防提权规则写出 Hub 的每一个对象，不需要
// escalate（tenancy C3、§9）；chart 里它的 ClusterRole 可以与这里核对。模板的 hub 规则超出第一条时，模板
// 判为不合法、不参与编译（角色状态 InvalidRules），不会等到写入时才被 apiserver 拒绝。
func HubGrantableRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		{APIGroups: hubGroups(), Resources: []string{rbacv1.ResourceAll}, Verbs: []string{rbacv1.VerbAll}},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"groups"}, Verbs: []string{verbImpersonateUserInfo}},
	}
}

// verbImpersonateUserInfo 是受限 impersonation 里“可模拟谁”的动词（RFC 0001 §9.2）。
const verbImpersonateUserInfo = "impersonate:user-info"

// 租户上限与它在命名空间内能授予的部分，各算一次。ceiling 每次返回新副本，这里只读不改。
var (
	tenantCeiling     = sync.OnceValue(ceiling.TenantCeilingRules)
	namespacedCeiling = sync.OnceValue(ceiling.Namespaced)
	hubTemplateBound  = sync.OnceValue(func() []rbacv1.PolicyRule { return HubGrantableRules()[:1] })
)

// toRBAC 把 API 的 PolicyRule 转成 rbacv1.PolicyRule（字段与 JSON 名相同）。返回新切片，不与输入共用。
func toRBAC(rules []iamv1alpha1.PolicyRule) []rbacv1.PolicyRule {
	out := make([]rbacv1.PolicyRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, rbacv1.PolicyRule{
			Verbs:           slices.Clone(r.Verbs),
			APIGroups:       slices.Clone(r.APIGroups),
			Resources:       slices.Clone(r.Resources),
			ResourceNames:   slices.Clone(r.ResourceNames),
			NonResourceURLs: slices.Clone(r.NonResourceURLs),
		})
	}
	return out
}

// templateProblems 按 RoleTemplate 的 CRD 校验在 Go 里再查一遍模板（纵深防御，tenancy 规格 §6.1 第 4 步）：
// 对象可能在 CRD 规则收紧之前写入，也可能经绕过校验的途径写入。返回全部问题，空表示合法。
func templateProblems(t *iamv1alpha1.RoleTemplate) []string {
	var out []string
	if len(t.Spec.Levels) == 0 {
		out = append(out, "levels must not be empty")
	}
	for _, l := range t.Spec.Levels {
		if levelName(l) == "" {
			out = append(out, fmt.Sprintf("unknown level %q", l))
		}
	}
	hub, member := toRBAC(t.Spec.HubRules), toRBAC(t.Spec.MemberRules)
	for i, r := range member {
		for _, p := range memberRuleProblems(r) {
			out = append(out, fmt.Sprintf("memberRules[%d]: %s", i, p))
		}
	}
	allowed := hubGroups()
	for i, r := range hub {
		for _, p := range hubRuleProblems(r, allowed) {
			out = append(out, fmt.Sprintf("hubRules[%d]: %s", i, p))
		}
	}
	if len(out) == 0 {
		// 形状都合法时再核对“编译身份能授出”：对上面的规则它恒成立，留着是为了 hubGroups 与
		// HubGrantableRules 以后各改各的时不会悄悄放过超出的规则。
		if ok, missing := rbacvalidation.Covers(hubTemplateBound(), hub); !ok {
			out = append(out, fmt.Sprintf("hubRules grant more than the RBAC compiler may grant: %v", missing))
		}
	}
	return out
}

// ruleShapeProblems 是两部分规则共同的形状要求（同 API 的 PolicyRule 校验）。
//
// 另查每一项字符串：不得为空（apiGroups 的 "" 是核心组，除外），不得含控制字符或别的不可打印字符，必须是
// 合法的 UTF-8。CRD 有 items 的 MinLength，但没有限制字符（跟进项：P0.5b 给 PolicyRule 的各字符串列表加
// 排除控制字符的 Pattern）；带 \x00 的动词能过 CEL 的 v != 'escalate'，审阅扩展模板的人也看不见它。这里先
// 判为不合法，模板整个不参与编译，不依赖规范化对这类输入恰好不出错。
func ruleShapeProblems(r rbacv1.PolicyRule) []string {
	var out []string
	if len(r.NonResourceURLs) > 0 {
		out = append(out, "nonResourceURLs are not allowed")
	}
	if len(r.APIGroups) == 0 || len(r.Resources) == 0 {
		out = append(out, "apiGroups and resources must not be empty")
	}
	if len(r.Verbs) == 0 {
		out = append(out, "verbs must not be empty")
	}
	for _, f := range []struct {
		name       string
		items      []string
		emptyValid bool
	}{
		{"verbs", r.Verbs, false},
		{"apiGroups", r.APIGroups, true},
		{"resources", r.Resources, false},
		{"resourceNames", r.ResourceNames, false},
		{"nonResourceURLs", r.NonResourceURLs, false},
	} {
		for _, s := range f.items {
			switch {
			case s == "" && !f.emptyValid:
				out = append(out, fmt.Sprintf("%s must not contain empty strings", f.name))
			case !printable(s):
				out = append(out, fmt.Sprintf("%s entry %q contains control or non-printable characters", f.name, s))
			}
		}
	}
	for _, v := range r.Verbs {
		if isImpersonateVerb(v) {
			out = append(out, fmt.Sprintf("verb %q is not allowed", v))
		}
	}
	return out
}

// printable 报告 s 是合法的 UTF-8，且每个字符都可打印（unicode.IsPrint：字母、标记、数字、标点、符号与
// ASCII 空格）。控制字符、零宽字符等格式字符、ASCII 空格以外的空白都不算。
func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

func isImpersonateVerb(v string) bool {
	return v == "impersonate" || strings.HasPrefix(v, "impersonate:") || strings.HasPrefix(v, "impersonate-on:")
}

// memberRuleProblems：成员集群规则不得有任何通配，不得含 escalate、bind 与 impersonate 一类动词
// （RFC 0001 §10.3；RFC 0002 §7.1、§7.2 护栏 3）。
func memberRuleProblems(r rbacv1.PolicyRule) []string {
	out := ruleShapeProblems(r)
	for _, v := range r.Verbs {
		if v == rbacv1.VerbAll || v == "escalate" || v == "bind" {
			out = append(out, fmt.Sprintf("verb %q is not allowed in memberRules", v))
		}
	}
	if slices.Contains(r.APIGroups, rbacv1.APIGroupAll) {
		out = append(out, "wildcard apiGroups are not allowed in memberRules")
	}
	if slices.ContainsFunc(r.Resources, func(s string) bool { return s == rbacv1.ResourceAll || strings.HasPrefix(s, "*/") }) {
		out = append(out, "wildcard resources are not allowed in memberRules")
	}
	return out
}

// hubRuleProblems：hub 规则只能落在平台组与可观测的虚拟资源组（RFC 0001 §10.1、§11.3）。
func hubRuleProblems(r rbacv1.PolicyRule, allowed []string) []string {
	out := ruleShapeProblems(r)
	for _, g := range r.APIGroups {
		if !slices.Contains(allowed, g) {
			out = append(out, fmt.Sprintf("API group %q is not a platform group", g))
		}
	}
	return out
}

// readOnlyNonSensitive 是护栏 3 对集群级角色的要求（tenancy C7），见 ceiling.IsReadOnlyNonSensitive。
func readOnlyNonSensitive(rules []rbacv1.PolicyRule) bool {
	return ceiling.IsReadOnlyNonSensitive(rules)
}

// covers 报告 owner 是否覆盖 servant（kube-apiserver 防提权检查用的同一份代码）。
func covers(owner, servant []rbacv1.PolicyRule) bool {
	ok, _ := rbacvalidation.Covers(owner, servant)
	return ok
}
