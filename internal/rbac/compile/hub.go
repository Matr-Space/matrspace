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
	"maps"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// HubProducts 是 hub 上的编译产物（tenancy 规格 §6.4；RFC 0001 §10.1、§10.3 末段）。全部对象带标签
// iam.matrspace.com/compiled: hub，绑定的主体都是平台组；各列表按（命名空间, 名字）排序。
type HubProducts struct {
	// ClusterRoles：每个在用角色的 hub 规则 matr:hub:role:<级别>:<角色>（规则为空的不出），以及按作用域对象
	// 的授权 matr:hub:cluster:<集群>:<角色>、matr:hub:workspace:<企业空间>:<角色>。
	ClusterRoles []*rbacv1.ClusterRole
	// Roles：项目对象的授权 matr:hub:project:<项目>:<角色>，在 matr-ws-<企业空间> 里。
	Roles []*rbacv1.Role
	// ClusterRoleBindings：平台级 matr:hub:global:<角色>，与按作用域对象的集群级授权同名的绑定。
	ClusterRoleBindings []*rbacv1.ClusterRoleBinding
	// RoleBindings：集群级 matr:hub:cluster:<角色>（matr-cluster-<集群>）；企业空间级 matr:hub:workspace:<角色>
	// （matr-ws-<企业空间> 与它每个项目的 matr-proj-<UID>）；项目级 matr:hub:project:<角色>（matr-proj-<UID>）；
	// 项目对象授权的同名绑定（matr-ws-<企业空间>）。
	RoleBindings []*rbacv1.RoleBinding

	// GroupShards 是 hub 角色 impersonator 的组清单：全部在用的组加 matr:authenticated（tenancy 规格 §10）。
	GroupShards []GroupShard
	// ShardRoles、ShardBindings 是按通道的分片对象（ShardObjects，Options.HubImpersonators 的每个通道一套）。
	ShardRoles    []*rbacv1.ClusterRole
	ShardBindings []*rbacv1.ClusterRoleBinding
	// GroupNames 是一个通道的组清单名字数，GroupNameBudget 是它的预算。
	GroupNames      int32
	GroupNameBudget int32
}

// Objects 按写入顺序返回全部对象：先角色、后绑定、最后组清单分片。新的组晚于用到它的绑定生效，网关的求交集
// 在此之前丢掉这些组，只会让新权限晚一点生效（RFC 0001 §10.4）。删除的顺序相反，由调用方负责（先绑定后角色，
// RFC 0002 §6.8 的先收窄）。
func (h *HubProducts) Objects() []runtime.Object {
	var out []runtime.Object
	for _, o := range h.ClusterRoles {
		out = append(out, o)
	}
	for _, o := range h.Roles {
		out = append(out, o)
	}
	for _, o := range h.ClusterRoleBindings {
		out = append(out, o)
	}
	for _, o := range h.RoleBindings {
		out = append(out, o)
	}
	for _, o := range h.ShardRoles {
		out = append(out, o)
	}
	for _, o := range h.ShardBindings {
		out = append(out, o)
	}
	return out
}

// Hub 渲染 hub 上的产物（tenancy 规格 §6.4）。按（作用域, 角色）在用才生成：
//
//   - 平台级：ClusterRoleBinding matr:hub:global:<角色>，主体 matr:global:<角色>。
//   - 集群级（matr-cluster-<集群> 里的绑定）：该命名空间里的 RoleBinding matr:hub:cluster:<角色>；作用域对象
//     规则编成 ClusterRole 加 ClusterRoleBinding matr:hub:cluster:<集群>:<角色>，规则带 resourceNames: [<集群>]。
//     自建集群的 matr-capi-<集群> 要等生命周期扩展给出规则模板（RFC 0004 §24 第 7 条），v0.3.0 不生成。
//   - 企业空间级：matr-ws-<企业空间> 与每个已建好 hub 命名空间、没有在删除的项目的 matr-proj-<UID> 里各一个
//     RoleBinding matr:hub:workspace:<角色>；作用域对象规则编成 matr:hub:workspace:<企业空间>:<角色>。
//   - 项目级：matr-proj-<UID> 里的 RoleBinding matr:hub:project:<角色>；作用域对象规则编成 matr-ws-<企业空间>
//     里的 Role 加 RoleBinding matr:hub:project:<项目>:<角色>，只覆盖本项目的 Project 对象（RFC 0001 §10.1）。
//   - 组清单：分片 platform 放 matr:authenticated、平台级与集群级的组；每个企业空间一片放企业空间与项目的组。
//
// 只在平台分片超过名字数或体积上限时返回错误（包着 ErrShardLimit，见 shardGroups）。
func (c *Compiled) Hub() (*HubProducts, error) {
	h := &HubProducts{GroupNameBudget: c.opts.GroupListBudget}
	used := map[RoleKey]bool{} // 要出 matr:hub:role:* 的角色
	mainRole := func(k RoleKey) (string, bool) {
		if len(c.roles[k].flat.Hub) == 0 {
			return "", false
		}
		used[k] = true
		return names.HubRole(k.Level(), k.Name), true
	}
	scopeGrant := func(k RoleKey, object string) []rbacv1.PolicyRule {
		return bindScopeObject(c.roles[k].flat.ScopeObject, object)
	}
	platform := []string{names.Authenticated}
	workspaceGroups := map[string][]string{}

	for _, r := range slices.Sorted(maps.Keys(c.globalInUse)) {
		k := RoleKey{iamv1alpha1.RoleKindGlobal, r}
		group := names.GlobalGroup(r)
		platform = append(platform, group)
		if ref, ok := mainRole(k); ok {
			h.ClusterRoleBindings = append(h.ClusterRoleBindings,
				newClusterRoleBinding(names.HubBinding(names.LevelGlobal, r), ref, groupSubjects(group), hubLabels()))
		}
	}

	for _, cl := range slices.Sorted(maps.Keys(c.clusterInUse)) {
		for _, r := range slices.Sorted(maps.Keys(c.clusterInUse[cl])) {
			k := RoleKey{iamv1alpha1.RoleKindMemberCluster, r}
			group := names.ClusterGroup(cl, r)
			platform = append(platform, group)
			if ref, ok := mainRole(k); ok {
				h.RoleBindings = append(h.RoleBindings, newRoleBinding(names.ClusterNamespace(cl),
					names.HubBinding(names.LevelCluster, r), "ClusterRole", ref, groupSubjects(group), hubLabels()))
			}
			if rules := scopeGrant(k, cl); len(rules) > 0 {
				name := names.HubScopeGrant(names.LevelCluster, cl, r)
				h.ClusterRoles = append(h.ClusterRoles, newClusterRole(name, rules, hubLabels()))
				h.ClusterRoleBindings = append(h.ClusterRoleBindings, newClusterRoleBinding(name, name, groupSubjects(group), hubLabels()))
			}
		}
	}

	for _, ws := range slices.Sorted(maps.Keys(c.workspaceInUse)) {
		for _, r := range slices.Sorted(maps.Keys(c.workspaceInUse[ws])) {
			k := RoleKey{iamv1alpha1.RoleKindWorkspace, r}
			group := names.WorkspaceGroup(ws, r)
			workspaceGroups[ws] = append(workspaceGroups[ws], group)
			if ref, ok := mainRole(k); ok {
				binding := names.HubBinding(names.LevelWorkspace, r)
				h.RoleBindings = append(h.RoleBindings, newRoleBinding(names.WorkspaceNamespace(ws), binding,
					"ClusterRole", ref, groupSubjects(group), hubLabels()))
				// 企业空间角色同时编进它每个项目的 hub 命名空间（RFC 0001 §10.1）。命名空间由项目控制器建，
				// 写进 status.hubNamespace 之后才生成，免得写进不存在的命名空间；在删除的项目不再写。
				for _, p := range c.byWS[ws] {
					if ns := names.ProjectHubNamespace(string(p.obj.UID)); p.live() && p.obj.Status.HubNamespace == ns {
						h.RoleBindings = append(h.RoleBindings, newRoleBinding(ns, binding, "ClusterRole", ref,
							groupSubjects(group), hubLabels()))
					}
				}
			}
			if rules := scopeGrant(k, ws); len(rules) > 0 {
				name := names.HubScopeGrant(names.LevelWorkspace, ws, r)
				h.ClusterRoles = append(h.ClusterRoles, newClusterRole(name, rules, hubLabels()))
				h.ClusterRoleBindings = append(h.ClusterRoleBindings, newClusterRoleBinding(name, name, groupSubjects(group), hubLabels()))
			}
		}
	}

	for _, uid := range c.projectsInUse() {
		p := c.projects[uid]
		ns := names.ProjectHubNamespace(string(uid))
		for _, r := range slices.Sorted(maps.Keys(c.projectInUse[uid])) {
			k := RoleKey{iamv1alpha1.RoleKindProject, r}
			group := names.ProjectGroup(p.workspace, p.obj.Name, r)
			workspaceGroups[p.workspace] = append(workspaceGroups[p.workspace], group)
			if ref, ok := mainRole(k); ok {
				h.RoleBindings = append(h.RoleBindings, newRoleBinding(ns, names.HubBinding(names.LevelProject, r),
					"ClusterRole", ref, groupSubjects(group), hubLabels()))
			}
			if rules := scopeGrant(k, p.obj.Name); len(rules) > 0 {
				name := names.HubScopeGrant(names.LevelProject, p.obj.Name, r)
				wsNS := names.WorkspaceNamespace(p.workspace)
				h.Roles = append(h.Roles, newRole(wsNS, name, rules, hubLabels()))
				h.RoleBindings = append(h.RoleBindings, newRoleBinding(wsNS, name, "Role", name, groupSubjects(group), hubLabels()))
			}
		}
	}

	for _, k := range slices.SortedFunc(maps.Keys(used), compareKeys) {
		h.ClusterRoles = append(h.ClusterRoles, newClusterRole(names.HubRole(k.Level(), k.Name), c.roles[k].flat.Hub, hubLabels()))
	}

	shards, err := shardGroups(platform, workspaceGroups, c.opts)
	if err != nil {
		return nil, err
	}
	h.GroupShards, h.GroupNames = shards, shardNameCount(shards)
	for _, ch := range c.opts.HubImpersonators.Channels() {
		roles, bindings := ShardObjects(names.SideHub, ch, c.opts.HubImpersonators[ch], shards)
		h.ShardRoles = append(h.ShardRoles, roles...)
		h.ShardBindings = append(h.ShardBindings, bindings...)
	}

	slices.SortFunc(h.ClusterRoles, byNamespacedName)
	slices.SortFunc(h.Roles, byNamespacedName)
	slices.SortFunc(h.ClusterRoleBindings, byNamespacedName)
	slices.SortFunc(h.RoleBindings, byNamespacedName)
	slices.SortFunc(h.ShardRoles, byNamespacedName)
	slices.SortFunc(h.ShardBindings, byNamespacedName)
	return h, nil
}

// projectsInUse 返回有在用项目角色的项目 UID，按（企业空间, 项目名）排序。
func (c *Compiled) projectsInUse() []types.UID {
	uids := slices.Collect(maps.Keys(c.projectInUse))
	slices.SortFunc(uids, func(a, b types.UID) int {
		pa, pb := c.projects[a], c.projects[b]
		if x := strings.Compare(pa.workspace, pb.workspace); x != 0 {
			return x
		}
		return strings.Compare(pa.obj.Name, pb.obj.Name)
	})
	return uids
}

// RenderHub 是 Compile 加 Hub 的简写。
func RenderHub(s *Snapshot, o Options) (*HubProducts, error) {
	c, err := Compile(s, o)
	if err != nil {
		return nil, err
	}
	return c.Hub()
}
