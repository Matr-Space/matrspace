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
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"
	"sigs.k8s.io/yaml"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// TestBuiltinCatalogProperties 是计划 P1.3 要求的性质：内置角色展平后的成员规则 ⊆ 租户上限（企业空间级、项目级
// ⊆ 命名空间内能授予的部分），进 tenant.cluster 的平台级、集群级角色只读且不含敏感资源（护栏 3 在各档位一致），
// 内置角色在完整档上全部下发，在 Hub 类型上只有 cluster-admin 绑定不下发（RFC 0001 §9.5）。
func TestBuiltinCatalogProperties(t *testing.T) {
	c := compileFixture(t, catalogSnapshot(t))
	tenant, namespaced := ceiling.TenantCeilingRules(), ceiling.Namespaced()
	for _, r := range c.Roles() {
		if !r.Ready() {
			t.Errorf("built-in role %s: %s %s", r.Key, r.Reason, r.Message)
		}
		f, _ := c.Flat(r.Key)
		if ok, missing := rbacvalidation.Covers(tenant, f.Member); !ok {
			t.Errorf("%s: member rules beyond the tenant ceiling: %s", r.Key, js(missing))
		}
		if l := r.Key.Level(); l == names.LevelWorkspace || l == names.LevelProject {
			if ok, missing := rbacvalidation.Covers(namespaced, f.Member); !ok {
				t.Errorf("%s: member rules beyond the namespaced ceiling: %s", r.Key, js(missing))
			}
		}
		for _, p := range []Profile{ProfileFull, ProfileHub} {
			cls := Classify(f, p)
			if cls.Member == PlacementTenantCluster && !ceiling.IsReadOnlyNonSensitive(f.Member) {
				t.Errorf("%s on %s: tenant.cluster role is not read-only non-sensitive", r.Key, p)
			}
			if cls.Member == PlacementUndeliverable || cls.Member == PlacementSystemAdmin {
				t.Errorf("%s on %s: built-in member rules placed %s %s", r.Key, p, cls.Member, cls.MemberReason)
			}
			if cls.ClusterAdmin == PlacementUndeliverable && p == ProfileFull {
				t.Errorf("%s: cluster-admin binding not delivered on a Full cluster", r.Key)
			}
		}
		if ok, missing := rbacvalidation.Covers(HubGrantableRules(), slices.Concat(f.Hub, f.ScopeObject)); !ok {
			t.Errorf("%s: hub rules beyond what the RBAC compiler may grant: %s", r.Key, js(missing))
		}
	}
}

// TestDeterministic：同一份输入无论各列表怎样排序，编出的 hub 与每个集群的产物逐字节相同；编译不改输入。
func TestDeterministic(t *testing.T) {
	f := standardFixture(t)
	want := renderAll(t, f.s)
	before := deepCopySnapshot(f.s)
	if again := renderAll(t, f.s); !bytes.Equal(again, want) {
		t.Fatal("two compilations of the same snapshot differ")
	}
	if !reflect.DeepEqual(f.s, before) {
		t.Fatal("Compile modified its input")
	}
	for seed := range uint64(10) {
		s := deepCopySnapshot(f.s)
		shuffleSnapshot(rand.New(rand.NewPCG(seed, seed+1)), s)
		if got := renderAll(t, s); !bytes.Equal(got, want) {
			t.Fatalf("seed %d: output depends on input order", seed)
		}
	}
}

// renderAll 把 hub 与全部集群的产物序列化成一份字节，便于整体比较。
func renderAll(t *testing.T, s *Snapshot) []byte {
	t.Helper()
	c := compileFixture(t, s)
	all := map[string]any{"hub": viewHub(t, mustHub(t, c))}
	for _, cl := range s.Clusters {
		if p, err := c.Cluster(cl.Name); err == nil {
			all["cluster/"+cl.Name] = viewCluster(t, p)
		}
	}
	undelivered := map[string]any{}
	for k, v := range c.UndeliveredClusters() {
		undelivered[k.String()] = v
	}
	all["undelivered"], all["roles"], all["templates"] = undelivered, c.Roles(), c.Templates()
	b, err := yaml.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func deepCopySnapshot(s *Snapshot) *Snapshot {
	out := &Snapshot{}
	copyList := func(src, dst any) {
		sv, dv := reflect.ValueOf(src), reflect.ValueOf(dst).Elem()
		dv.Set(reflect.MakeSlice(sv.Type(), sv.Len(), sv.Len()))
		for i := range sv.Len() {
			o := sv.Index(i).Addr().Interface().(runtime.Object).DeepCopyObject()
			dv.Index(i).Set(reflect.ValueOf(o).Elem())
		}
	}
	copyList(s.Templates, &out.Templates)
	copyList(s.GlobalRoles, &out.GlobalRoles)
	copyList(s.MemberClusterRoles, &out.MemberClusterRoles)
	copyList(s.WorkspaceRoles, &out.WorkspaceRoles)
	copyList(s.ProjectRoles, &out.ProjectRoles)
	copyList(s.GlobalRoleBindings, &out.GlobalRoleBindings)
	copyList(s.MemberClusterRoleBindings, &out.MemberClusterRoleBindings)
	copyList(s.WorkspaceRoleBindings, &out.WorkspaceRoleBindings)
	copyList(s.ProjectRoleBindings, &out.ProjectRoleBindings)
	copyList(s.Workspaces, &out.Workspaces)
	copyList(s.Projects, &out.Projects)
	copyList(s.NamespaceClaims, &out.NamespaceClaims)
	copyList(s.Clusters, &out.Clusters)
	return out
}

// shuffleSnapshot 打乱每个列表的顺序，以及模板规则、角色模板列表等内部列表的顺序。
func shuffleSnapshot(rng *rand.Rand, s *Snapshot) {
	shuffle := func(n int, swap func(i, j int)) { rng.Shuffle(n, swap) }
	sw := func(v any) {
		rv := reflect.ValueOf(v)
		shuffle(rv.Len(), reflect.Swapper(v))
	}
	sw(s.Templates)
	sw(s.GlobalRoles)
	sw(s.MemberClusterRoles)
	sw(s.WorkspaceRoles)
	sw(s.ProjectRoles)
	sw(s.GlobalRoleBindings)
	sw(s.MemberClusterRoleBindings)
	sw(s.WorkspaceRoleBindings)
	sw(s.ProjectRoleBindings)
	sw(s.Workspaces)
	sw(s.Projects)
	sw(s.NamespaceClaims)
	sw(s.Clusters)
	for i := range s.Templates {
		sw(s.Templates[i].Spec.MemberRules)
		sw(s.Templates[i].Spec.HubRules)
		for j := range s.Templates[i].Spec.MemberRules {
			sw(s.Templates[i].Spec.MemberRules[j].Verbs)
			sw(s.Templates[i].Spec.MemberRules[j].Resources)
		}
	}
	for i := range s.GlobalRoles {
		sw(s.GlobalRoles[i].Spec.Templates)
	}
	for i := range s.WorkspaceRoles {
		sw(s.WorkspaceRoles[i].Spec.Templates)
	}
	for i := range s.ProjectRoles {
		sw(s.ProjectRoles[i].Spec.Templates)
	}
	for i := range s.Projects {
		sw(s.Projects[i].Spec.Environments)
		sw(s.Projects[i].Status.Environments)
	}
	for i := range s.Workspaces {
		sw(s.Workspaces[i].Spec.Clusters)
	}
}

// TestRandomSnapshots 在随机生成的输入上核对编译产物的不变式（种子固定，失败可复现）：
//
//   - tenant.roles 的每个角色 ⊆ 租户上限，matr-applier-tenant 按 RBAC 防提权规则建得出来；tenant.cluster 只绑
//     tenant.roles 里只读、不含敏感资源的角色；环境命名空间里的绑定只引用 ⊆ 命名空间内上限的角色；
//   - Hub 类型没有 system.admin，任何档位的租户内容都不绑定 cluster-admin；
//   - 绑定只落在本分片里不在删除的命名空间，引用的角色都在产物里；
//   - 成员与 hub 的绑定里出现的组都在各自的组清单里（agent 与网关求交集时不会丢掉在用的组）；
//   - hub 产物都带编译标签，授出的权限 ⊆ HubGrantableRules；
//   - 分片不超过名字数上限、互不重叠；预算用量与产物一致。
func TestRandomSnapshots(t *testing.T) {
	// seen 统计各类产物在全部种子上出现的次数：生成器退化成只出空产物时，不变式会空洞地成立。
	seen := map[string]int{}
	for seed := range uint64(60) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			s := randomSnapshot(t, rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)))
			o := DefaultOptions()
			o.MaxShardNames = 4 // 让企业空间分片经常拆开
			o.HubImpersonators[names.ChannelMCP] = []rbacv1.Subject{serviceAccount("matr-platform", "matr-hub-impersonator-mcp")}
			c, err := Compile(s, o)
			if err != nil {
				t.Fatal(err)
			}
			h, err := c.Hub()
			if errors.Is(err, ErrShardLimit) {
				// hub 的平台分片（matr:authenticated、全部平台级与集群级的组）超过 4 个名字：放宽上限重编，核对它
				// 确实超过，其余不变式在放宽的参数下核对。
				seen["platform shard over the limit"]++
				o.MaxShardNames = DefaultMaxShardNames
				if c, err = Compile(s, o); err != nil {
					t.Fatal(err)
				}
				if h, err = c.Hub(); err == nil && len(h.GroupShards[0].Groups) <= 4 {
					t.Errorf("Hub reported ErrShardLimit for a platform shard of %d names", len(h.GroupShards[0].Groups))
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			checkHubInvariants(t, h, o)
			checkDeletingWorkspaces(t, s, "hub", h.GroupShards, nil)
			seen["hub scope-object role"] += len(h.Roles)
			for _, cl := range s.Clusters {
				p, err := c.Cluster(cl.Name)
				if errors.Is(err, ErrShardLimit) {
					// 成员一侧的平台分片是 hub 的子集（本集群的集群级组），hub 没超过它就不会超过。
					t.Errorf("cluster %s: %v although the hub platform shard fits", cl.Name, err)
				}
				if err != nil {
					continue
				}
				checkClusterInvariants(t, p, o)
				seen["deleting workspace namespace"] += checkDeletingWorkspaces(t, s, "cluster "+p.Cluster, p.ImpersonationGroups, p.Workspaces)
				seen["tenant.roles"] += len(p.Roles)
				seen["system.admin"] += len(p.AdminRoles)
				seen["undelivered"] += len(p.Undelivered)
				seen["skipped"] += len(p.Skipped)
				seen["split shard"] += len(p.ImpersonationGroups) - len(p.Workspaces) - 1
				for _, w := range p.Workspaces {
					seen["environment binding"] += len(w.RoleBindings)
					for _, n := range w.Namespaces {
						if n.Annotations[names.AnnotationNamespaceDeletion] != "" {
							seen["namespace deletion"]++
						}
					}
				}
			}
		})
	}
	for _, k := range []string{"hub scope-object role", "tenant.roles", "system.admin", "undelivered", "skipped",
		"split shard", "environment binding", "namespace deletion", "deleting workspace namespace", "platform shard over the limit"} {
		if seen[k] == 0 {
			t.Errorf("the random snapshots never produced a %s; the generator no longer covers that path", k)
		}
	}
}

// checkDeletingWorkspaces：在删除的企业空间不授予任何权限——组清单里没有它与它项目的组，它的分片里没有绑定，
// 分片里的命名空间都是显式删除的（Retain 策略的不渲染，由租户同步器停用）。返回这类命名空间的个数。
func checkDeletingWorkspaces(t *testing.T, s *Snapshot, what string, shards []GroupShard, workspaces []WorkspaceShard) int {
	t.Helper()
	n := 0
	for _, ws := range s.Workspaces {
		if ws.DeletionTimestamp == nil {
			continue
		}
		for _, sh := range shards {
			for _, g := range sh.Groups {
				if strings.HasPrefix(g, "matr:workspace:"+ws.Name+":") || strings.HasPrefix(g, "matr:project:"+ws.Name+":") {
					t.Errorf("%s: group %s of deleting workspace %s in the group list", what, g, ws.Name)
				}
			}
		}
		for _, w := range workspaces {
			if w.Workspace != ws.Name {
				continue
			}
			if len(w.RoleBindings) > 0 {
				t.Errorf("%s: deleting workspace %s still has bindings %v", what, ws.Name, objectNames(w.RoleBindings))
			}
			for _, ns := range w.Namespaces {
				n++
				if ns.Annotations[names.AnnotationNamespaceDeletion] != names.NamespaceDeletionRequested {
					t.Errorf("%s: namespace %s of deleting workspace %s rendered without the deletion request", what, ns.Name, ws.Name)
				}
			}
		}
	}
	return n
}

func checkShards(t *testing.T, what string, shards []GroupShard, o Options) map[string]bool {
	t.Helper()
	groups := map[string]bool{}
	seen := map[string]bool{}
	for _, s := range shards {
		if seen[s.Name] {
			t.Errorf("%s: shard %s twice", what, s.Name)
		}
		seen[s.Name] = true
		if len(s.Groups) > o.MaxShardNames {
			t.Errorf("%s: shard %s has %d names", what, s.Name, len(s.Groups))
		}
		for _, g := range s.Groups {
			if groups[g] {
				t.Errorf("%s: group %s in two shards", what, g)
			}
			groups[g] = true
		}
	}
	if !groups[names.Authenticated] {
		t.Errorf("%s: matr:authenticated missing from the group list", what)
	}
	return groups
}

func checkClusterInvariants(t *testing.T, p *ClusterProducts, o Options) {
	t.Helper()
	groups := checkShards(t, "cluster "+p.Cluster, p.ImpersonationGroups, o)
	tenant, namespaced := ceiling.TenantCeilingRules(), ceiling.Namespaced()
	roles := map[string][]rbacv1.PolicyRule{}
	for _, r := range p.Roles {
		roles[r.Name] = r.Rules
		if ok, missing := rbacvalidation.Covers(tenant, r.Rules); !ok {
			t.Errorf("%s: tenant.roles %s beyond the tenant ceiling: %s", p.Cluster, r.Name, js(missing))
		}
	}
	admin := map[string]bool{}
	for _, r := range p.AdminRoles {
		admin[r.Name] = true
	}
	if p.Profile != ProfileFull && (len(p.AdminRoles) > 0 || len(p.AdminBindings) > 0) {
		t.Errorf("%s (%s): system.admin is only for Full clusters", p.Cluster, p.Profile)
	}
	checkGroups := func(where string, subjects []rbacv1.Subject) {
		for _, g := range groupSubjectNames(subjects) {
			if !groups[g] {
				t.Errorf("%s: %s binds group %s that is not in the group list", p.Cluster, where, g)
			}
		}
	}
	for _, b := range p.ClusterBindings {
		rules, ok := roles[b.RoleRef.Name]
		if !ok || !ceiling.IsReadOnlyNonSensitive(rules) {
			t.Errorf("%s: tenant.cluster %s binds %s (in tenant.roles: %v)", p.Cluster, b.Name, b.RoleRef.Name, ok)
		}
		checkGroups(b.Name, b.Subjects)
	}
	for _, b := range p.AdminBindings {
		if b.RoleRef.Name != names.ClusterAdmin && !admin[b.RoleRef.Name] {
			t.Errorf("%s: system.admin %s binds %s, which is not in system.admin", p.Cluster, b.Name, b.RoleRef.Name)
		}
		checkGroups(b.Name, b.Subjects)
	}
	var rbs int32
	allNS := map[string]bool{}
	owners := map[string]string{}
	for _, w := range p.Workspaces {
		live := map[string]bool{}
		for _, n := range w.Namespaces {
			if allNS[n.Name] {
				t.Errorf("%s: namespace %s rendered twice", p.Cluster, n.Name)
			}
			allNS[n.Name] = true
			owners[n.Name] = n.Labels[names.LabelNamespaceOwner]
			if n.Labels[names.LabelNamespaceOwner] == "" || n.Labels[labelPSAEnforce] != "baseline" {
				t.Errorf("%s: namespace %s labels %v", p.Cluster, n.Name, n.Labels)
			}
			if n.Annotations[names.AnnotationNamespaceDeletion] == "" {
				live[n.Name] = true
			}
		}
		for _, b := range w.RoleBindings {
			rbs++
			rules, ok := roles[b.RoleRef.Name]
			switch {
			case !live[b.Namespace]:
				t.Errorf("%s: binding %s/%s outside the shard's live namespaces", p.Cluster, b.Namespace, b.Name)
			case !ok:
				t.Errorf("%s: binding %s/%s refers to %s, not in tenant.roles", p.Cluster, b.Namespace, b.Name, b.RoleRef.Name)
			default:
				if covered, missing := rbacvalidation.Covers(namespaced, rules); !covered {
					t.Errorf("%s: %s bound in a namespace but beyond the namespaced ceiling: %s", p.Cluster, b.RoleRef.Name, js(missing))
				}
			}
			checkGroups(b.Namespace+"/"+b.Name, b.Subjects)
		}
	}
	if p.Profile == ProfileHub {
		rbs += int32(len(p.HubEnvironmentBindings))
	} else if len(p.HubEnvironmentBindings) > 0 {
		t.Errorf("%s: hub environment bindings on a %s cluster", p.Cluster, p.Profile)
	}
	for _, b := range p.HubEnvironmentBindings {
		if !allNS[b.Namespace] {
			t.Errorf("%s: hub environment binding in unknown namespace %s", p.Cluster, b.Namespace)
		}
		if got := b.Annotations[AnnotationOwnerClaim]; got == "" || got != owners[b.Namespace] {
			t.Errorf("%s: hub environment binding in %s carries owner claim %q, namespace owner is %q", p.Cluster, b.Namespace, got, owners[b.Namespace])
		}
	}
	if p.RBAC.RoleBindings != rbs || p.RBAC.GroupNames != int32(len(groups)) {
		t.Errorf("%s: budget usage %+v, counted %d bindings and %d groups", p.Cluster, p.RBAC, rbs, len(groups))
	}
}

func checkHubInvariants(t *testing.T, h *HubProducts, o Options) {
	t.Helper()
	groups := checkShards(t, "hub", h.GroupShards, o)
	grantable := HubGrantableRules()
	clusterRoles := map[string]bool{}
	roles := map[string]bool{}
	for _, r := range slices.Concat(h.ClusterRoles, h.ShardRoles) {
		clusterRoles[r.Name] = true
		if r.Labels[names.LabelCompiled] != names.CompiledHub {
			t.Errorf("hub ClusterRole %s without the compiled label", r.Name)
		}
		if ok, missing := rbacvalidation.Covers(grantable, r.Rules); !ok {
			t.Errorf("hub ClusterRole %s grants more than the RBAC compiler may: %s", r.Name, js(missing))
		}
	}
	for _, r := range h.Roles {
		roles[r.Namespace+"/"+r.Name] = true
		if ok, _ := rbacvalidation.Covers(grantable, r.Rules); !ok || r.Labels[names.LabelCompiled] != names.CompiledHub {
			t.Errorf("hub Role %s/%s: covered %v, labels %v", r.Namespace, r.Name, ok, r.Labels)
		}
	}
	for _, b := range h.ClusterRoleBindings {
		if !clusterRoles[b.RoleRef.Name] || b.Labels[names.LabelCompiled] != names.CompiledHub {
			t.Errorf("hub ClusterRoleBinding %s refers to %s", b.Name, b.RoleRef.Name)
		}
		for _, g := range groupSubjectNames(b.Subjects) {
			if !groups[g] {
				t.Errorf("hub ClusterRoleBinding %s binds %s, not in the hub group list", b.Name, g)
			}
		}
	}
	for _, b := range h.RoleBindings {
		ok := clusterRoles[b.RoleRef.Name]
		if b.RoleRef.Kind == "Role" {
			ok = roles[b.Namespace+"/"+b.RoleRef.Name]
		}
		if !ok || b.Labels[names.LabelCompiled] != names.CompiledHub {
			t.Errorf("hub RoleBinding %s/%s refers to %s %s", b.Namespace, b.Name, b.RoleRef.Kind, b.RoleRef.Name)
		}
		for _, g := range groupSubjectNames(b.Subjects) {
			if !groups[g] {
				t.Errorf("hub RoleBinding %s/%s binds %s, not in the hub group list", b.Namespace, b.Name, g)
			}
		}
	}
	// 每个有 impersonator 的通道各有一套分片对象。
	if want := len(o.HubImpersonators.Channels()) * len(h.GroupShards); len(h.ShardRoles) != want || len(h.ShardBindings) != want {
		t.Errorf("shard objects: %d roles, %d bindings, want %d each", len(h.ShardRoles), len(h.ShardBindings), want)
	}
	if h.GroupNames != int32(len(groups)) {
		t.Errorf("hub group names = %d, counted %d", h.GroupNames, len(groups))
	}
}

// 随机输入的取值范围。
var (
	randomMemberRules = []rbacv1.PolicyRule{
		pr(ss(""), ss("pods", "services"), ss("get", "list", "watch")),
		pr(ss(""), ss("secrets"), ss("get")),
		pr(ss(""), ss("pods/exec"), ss("get", "create")),
		pr(ss("apps"), ss("deployments"), ss("create", "update", "patch", "delete")),
		pr(ss(""), ss("nodes"), ss("get", "list")),
		pr(ss(""), ss("nodes"), ss("delete")),
		pr(ss(""), ss("namespaces"), ss("delete")),
		pr(ss("storage.k8s.io"), ss("storageclasses"), ss("create")),
		pr(ss("example.com"), ss("widgets"), ss("get")),
		pr(ss("rbac.authorization.k8s.io"), ss("roles", "rolebindings"), ss("get", "create")),
		pr(ss(""), ss("configmaps"), ss("get"), "only-this"),
	}
	randomHubRules = []rbacv1.PolicyRule{
		pr(ss("tenant.matrspace.com"), ss("workspaces"), ss("get")),
		pr(ss("tenant.matrspace.com"), ss("projects"), ss("get", "update")),
		pr(ss("tenant.matrspace.com"), ss("projects/status"), ss("get")),
		pr(ss("cluster.matrspace.com"), ss("clusters", "clusterreports"), ss("get", "list")),
		pr(ss("iam.matrspace.com"), ss("projectrolebindings"), ss("*")),
		pr(ss("observability.matrspace.com"), ss("metrics"), ss("get")),
		pr(ss("tenant.matrspace.com"), ss("*"), ss("list")),
		pr(ss("tenant.matrspace.com"), ss("workspaces"), ss("update"), "w1"),
	}
	allLevels = []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelGlobal, iamv1alpha1.RoleLevelCluster, iamv1alpha1.RoleLevelWorkspace, iamv1alpha1.RoleLevelProject}
)

func pickN[T any](rng *rand.Rand, from []T, maxN int) []T {
	n := rng.IntN(maxN + 1)
	out := make([]T, 0, n)
	for range n {
		out = append(out, from[rng.IntN(len(from))])
	}
	return out
}

func one[T any](rng *rand.Rand, from []T) T { return from[rng.IntN(len(from))] }

func randomSnapshot(t *testing.T, rng *rand.Rand) *Snapshot {
	f := newFixture(t)
	// 额外的模板与角色：规则从上面的表里取，可能超出上限、可能落在作用域对象上。
	var tplNames []string
	for i := range 6 {
		name := fmt.Sprintf("rnd-%d", i)
		tplNames = append(tplNames, name)
		levels := slices.Compact(slices.Sorted(slices.Values(pickN(rng, allLevels, 3))))
		if len(levels) == 0 {
			levels = allLevels[rng.IntN(4):][:1]
		}
		var aggregate []iamv1alpha1.RoleTemplateTarget
		if rng.IntN(3) == 0 {
			aggregate = append(aggregate, iamv1alpha1.RoleTemplateTarget{Kind: kindOrder[rng.IntN(4)], Name: fmt.Sprintf("r%d", rng.IntN(3))})
		}
		f.s.Templates = append(f.s.Templates, tpl(name, levels, pickN(rng, randomHubRules, 3), pickN(rng, randomMemberRules, 3), aggregate...))
	}
	for i := range 3 {
		name := fmt.Sprintf("r%d", i)
		templates := pickN(rng, append(tplNames, "env-view", "cluster-view", "project-manage"), 3)
		meta := metav1.ObjectMeta{Name: name}
		f.s.GlobalRoles = append(f.s.GlobalRoles, iamv1alpha1.GlobalRole{ObjectMeta: meta,
			Spec: iamv1alpha1.GlobalRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: templates}, BindClusterAdmin: rng.IntN(4) == 0}})
		f.s.MemberClusterRoles = append(f.s.MemberClusterRoles, iamv1alpha1.MemberClusterRole{ObjectMeta: meta,
			Spec: iamv1alpha1.MemberClusterRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: templates}, BindClusterAdmin: rng.IntN(4) == 0}})
		var subjects []string
		if rng.IntN(2) == 0 {
			subjects = ss(fmt.Sprintf("r%d", rng.IntN(3)), iamv1alpha1.GlobalRolePlatformViewer)
		}
		f.s.WorkspaceRoles = append(f.s.WorkspaceRoles, iamv1alpha1.WorkspaceRole{ObjectMeta: meta,
			Spec: iamv1alpha1.WorkspaceRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: templates}, GlobalRoleSubjects: subjects}})
		f.s.ProjectRoles = append(f.s.ProjectRoles, iamv1alpha1.ProjectRole{ObjectMeta: meta,
			Spec: iamv1alpha1.ProjectRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: templates}}})
	}
	roleNames := func(kind iamv1alpha1.RoleKind) []string {
		builtinNames := map[iamv1alpha1.RoleKind][]string{
			iamv1alpha1.RoleKindGlobal:        ss("platform-admin", "platform-viewer"),
			iamv1alpha1.RoleKindMemberCluster: ss("admin", "viewer"),
			iamv1alpha1.RoleKindWorkspace:     ss("admin", "viewer", "member"),
			iamv1alpha1.RoleKindProject:       ss("admin", "developer", "viewer"),
		}
		return append(builtinNames[kind], "r0", "r1", "r2", "missing")
	}

	clusters := ss(clusterv1alpha1.HubClusterName)
	f.cluster(clusterv1alpha1.HubClusterName, clusterv1alpha1.ClusterTypeHub, hubClusterID)
	for i := range 1 + rng.IntN(3) {
		name := fmt.Sprintf("m%d", i)
		f.cluster(name, clusterv1alpha1.ClusterTypeManaged, fmt.Sprintf("c-%012d", i))
		clusters = append(clusters, name)
	}
	for i := range 1 + rng.IntN(3) {
		ws := fmt.Sprintf("w%d", i)
		f.workspace(ws, pickN(rng, clusters, 2)...)
		f.s.Workspaces[len(f.s.Workspaces)-1].Spec.Clusters = slices.Compact(slices.Sorted(slices.Values(f.s.Workspaces[len(f.s.Workspaces)-1].Spec.Clusters)))
		for j := range 1 + rng.IntN(3) {
			project := fmt.Sprintf("p%d", j)
			var envs []env
			for k, cl := range slices.Compact(slices.Sorted(slices.Values(pickN(rng, clusters, 3)))) {
				envs = append(envs, env{fmt.Sprintf("e%d", k), cl, ""})
			}
			p := f.project(ws, project, envs...)
			if rng.IntN(3) == 0 {
				p.Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
			}
			if rng.IntN(6) == 0 && len(p.Spec.Environments) > 0 { // 移除一个环境，声明留着
				p.Spec.Environments = p.Spec.Environments[1:]
			}
			if rng.IntN(8) == 0 { // 集群重建：记下的 UID 不再是当前的
				for k := range p.Status.Environments {
					p.Status.Environments[k].ClusterUID = "uid-stale"
				}
			}
			for k := range rng.IntN(3) {
				f.prb(ws, project, fmt.Sprintf("b%d", k), one(rng, roleNames(iamv1alpha1.RoleKindProject)), "u")
			}
			if rng.IntN(8) == 0 {
				p.DeletionTimestamp = &metav1.Time{}
			}
		}
		for k := range rng.IntN(3) {
			f.wrb(ws, fmt.Sprintf("b%d", k), one(rng, roleNames(iamv1alpha1.RoleKindWorkspace)), "u")
		}
		if rng.IntN(6) == 0 { // 企业空间在删除：项目还在（可能也在删除），绑定都还在
			f.s.Workspaces[len(f.s.Workspaces)-1].DeletionTimestamp = &metav1.Time{}
		}
	}
	for k := range rng.IntN(4) {
		f.grb(fmt.Sprintf("g%d", k), one(rng, roleNames(iamv1alpha1.RoleKindGlobal)), "u")
	}
	for k, cl := range clusters {
		if rng.IntN(2) == 0 {
			b := f.mcrb(cl, fmt.Sprintf("c%d", k), one(rng, roleNames(iamv1alpha1.RoleKindMemberCluster)), "u")
			if rng.IntN(5) == 0 {
				b.Status.ClusterUID = "uid-stale"
			}
		}
	}
	return f.s
}
