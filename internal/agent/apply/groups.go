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
	"slices"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"matrspace.com/matrspace/internal/rbac/names"
)

// verbImpersonateUserInfo 是受限 impersonation 里“可模拟哪些组”的动词（RFC 0001 §9.2）。
const verbImpersonateUserInfo = "impersonate:user-info"

// GroupSet 是一个通道当前可模拟的组：只读，可在多个 goroutine 里共用。
type GroupSet struct{ m map[string]struct{} }

// Has 报告 group 在集合里。
func (g GroupSet) Has(group string) bool {
	_, ok := g.m[group]
	return ok
}

// Len 返回组的个数。
func (g GroupSet) Len() int { return len(g.m) }

// List 返回排好序的组名。
func (g GroupSet) List() []string {
	out := make([]string, 0, len(g.m))
	for k := range g.m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// AppliedImpersonationGroups 返回通道 ch 当前可模拟的组：本集群上已应用的 system.impersonation 里，该通道
// 成员角色的各个组清单分片 matr:impersonator:<通道>:groups:<分片>（K-25）的 resourceNames 的并集（K-13）。
// 远端 agent 的组过滤（internal/agent/groupset.FromApplied）用它丢掉断言里 impersonator 模拟不了的组，不需要额外
// 的 RBAC。
//
// 集合跟着写入走：收窄时在写第一步之前就收到新旧两版的交集，放宽时在第二步写完之后才放宽，所以它从不比集群里
// 已生效的 RBAC 宽。没有通配的规则才计入：不带 resourceNames 的规则（允许任意组）编译器与护栏都不会产出，
// 万一出现也不计，过滤只会更严。第二个返回值为假表示还没有应用过 system.impersonation。
func (a *Applier) AppliedImpersonationGroups(ch names.Channel) (GroupSet, bool) {
	a.groupsMu.RLock()
	defer a.groupsMu.RUnlock()
	if a.groups == nil {
		return GroupSet{}, false
	}
	return a.groups[ch], true
}

// setGroups 按对象 objs（system.impersonation 当前在集群里的样子）重算各通道的组。
func (a *Applier) setGroups(objs []*unstructured.Unstructured) {
	g := impersonationGroups(objs)
	a.groupsMu.Lock()
	a.groups = g
	a.groupsMu.Unlock()
}

// narrowGroups 在写第一步之前把各通道的组收到“现状 ∩ 目标”。
func (a *Applier) narrowGroups(desired, live []*unstructured.Unstructured) {
	want := impersonationGroups(desired)
	a.groupsMu.Lock()
	defer a.groupsMu.Unlock()
	cur := a.groups
	if cur == nil {
		cur = impersonationGroups(live)
	}
	out := map[names.Channel]GroupSet{}
	for _, ch := range []names.Channel{names.ChannelConsole, names.ChannelMCP} {
		m := map[string]struct{}{}
		for g := range cur[ch].m {
			if want[ch].Has(g) {
				m[g] = struct{}{}
			}
		}
		out[ch] = GroupSet{m: m}
	}
	a.groups = out
}

// impersonationGroups 从 ClusterRole 里收集两个通道的组清单分片。
func impersonationGroups(objs []*unstructured.Unstructured) map[names.Channel]GroupSet {
	out := map[names.Channel]GroupSet{}
	for _, ch := range []names.Channel{names.ChannelConsole, names.ChannelMCP} {
		prefix := names.GroupShard(names.SideMember, ch, "")
		m := map[string]struct{}{}
		for _, u := range objs {
			gvk := u.GroupVersionKind()
			if gvk.Group != rbacv1.GroupName || gvk.Kind != kindClusterRole || !strings.HasPrefix(u.GetName(), prefix) {
				continue
			}
			var cr struct {
				Rules []rbacv1.PolicyRule `json:"rules"`
			}
			if fromUnstructured(u, &cr) != nil {
				continue
			}
			for _, r := range cr.Rules {
				if len(r.ResourceNames) == 0 || !slices.Contains(r.APIGroups, authenticationv1.GroupName) ||
					!slices.Contains(r.Resources, "groups") || !slices.Contains(r.Verbs, verbImpersonateUserInfo) {
					continue
				}
				for _, n := range r.ResourceNames {
					m[n] = struct{}{}
				}
			}
		}
		out[ch] = GroupSet{m: m}
	}
	return out
}
