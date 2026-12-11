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

package ceiling

import (
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
)

// Covers 报告 owner 是否覆盖 servant 的全部权限，并返回没被覆盖的部分（拆成单个动词、单个资源的子规则）。
// 语义与 kube-apiserver 创建、修改角色时的防提权检查相同（k8s.io/component-helpers/auth/rbac/validation
// 的 Covers）：动词、API 组、资源的 * 通配，资源的 */<子资源>，owner 不限 resourceNames 时覆盖任何名字，
// 非资源 URL 末尾的 * 前缀匹配。规则“⊆ 上限”就是 Covers(上限, 规则) 为真，所以租户应用身份能否创建某个
// 角色可以事先算出来。
func Covers(owner, servant []rbacv1.PolicyRule) (bool, []rbacv1.PolicyRule) {
	var missing []rbacv1.PolicyRule
	for _, r := range servant {
		for _, sub := range breakdown(r) {
			if !slices.ContainsFunc(owner, func(o rbacv1.PolicyRule) bool { return ruleCovers(o, sub) }) {
				missing = append(missing, sub)
			}
		}
	}
	return len(missing) == 0, missing
}

// breakdown 把一条规则拆成只含一个动词、一个组、一个资源（与一个名字）或一个非资源 URL 的子规则。
func breakdown(r rbacv1.PolicyRule) []rbacv1.PolicyRule {
	var out []rbacv1.PolicyRule
	for _, g := range r.APIGroups {
		for _, res := range r.Resources {
			for _, v := range r.Verbs {
				if len(r.ResourceNames) == 0 {
					out = append(out, rbacv1.PolicyRule{APIGroups: []string{g}, Resources: []string{res}, Verbs: []string{v}})
					continue
				}
				for _, n := range r.ResourceNames {
					out = append(out, rbacv1.PolicyRule{APIGroups: []string{g}, Resources: []string{res}, Verbs: []string{v}, ResourceNames: []string{n}})
				}
			}
		}
	}
	for _, u := range r.NonResourceURLs {
		for _, v := range r.Verbs {
			out = append(out, rbacv1.PolicyRule{NonResourceURLs: []string{u}, Verbs: []string{v}})
		}
	}
	return out
}

// ruleCovers 报告 owner 这一条规则是否覆盖子规则 sub。
func ruleCovers(owner, sub rbacv1.PolicyRule) bool {
	verbs := slices.Contains(owner.Verbs, rbacv1.VerbAll) || hasAll(owner.Verbs, sub.Verbs)
	groups := slices.Contains(owner.APIGroups, rbacv1.APIGroupAll) || hasAll(owner.APIGroups, sub.APIGroups)
	resources := resourcesCoverAll(owner.Resources, sub.Resources)
	urls := urlsCoverAll(owner.NonResourceURLs, sub.NonResourceURLs)
	names := len(owner.ResourceNames) == 0 || (len(sub.ResourceNames) > 0 && hasAll(owner.ResourceNames, sub.ResourceNames))
	return verbs && groups && resources && urls && names
}

func hasAll(set, items []string) bool {
	for _, i := range items {
		if !slices.Contains(set, i) {
			return false
		}
	}
	return true
}

func resourcesCoverAll(set, items []string) bool {
	if slices.Contains(set, rbacv1.ResourceAll) {
		return true
	}
	for _, i := range items {
		if !resourceMatches(set, i) {
			return false
		}
	}
	return true
}

func urlsCoverAll(set, items []string) bool {
	for _, i := range items {
		if !slices.ContainsFunc(set, func(s string) bool {
			return s == i || (strings.HasSuffix(s, "*") && strings.HasPrefix(i, strings.TrimRight(s, "*")))
		}) {
			return false
		}
	}
	return true
}
