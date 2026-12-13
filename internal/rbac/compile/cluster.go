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
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 环境命名空间的 Pod 安全标签（tenancy 规格 §6.5）：强制 baseline，对 restricted 告警。
const (
	labelPSAEnforce = "pod-security.kubernetes.io/enforce"
	labelPSAWarn    = "pod-security.kubernetes.io/warn"
)

// ErrRestrictedProfile：受限档在 v0.3.0 不提供（决定 K-77），注册控制器已拒绝这类集群入网。
var ErrRestrictedProfile = errors.New("the Restricted profile is not available in v0.3.0")

// ClusterProducts 是一个集群成员一侧的编译产物（tenancy 规格 §6.5；RFC 0002 §6.5、§7.1、§13.3）。各列表已排序。
//
// 归属标签 delivery.matrspace.com/owner 不在这里加（RFC 0002 §6.5，决定 K-22）：tenant.roles、tenant.cluster 与
// system.* 的值是 BundleDeployment 名，由应用器盖上；企业空间分片的值是 tenant.ws.<WorkspaceUID>，应用器从
// BundleDeployment 名里拿不到 UID，由租户渲染器的实现盖在分片的每个对象上（render/tenant.WorkspaceShard.Objects，
// Output.Validate 核对）。
type ClusterProducts struct {
	Cluster string
	Profile Profile

	// Roles → tenant.roles：在租户上限之内、与本集群有关的角色的 ClusterRole matr:role:<级别>:<角色>。
	Roles []*rbacv1.ClusterRole
	// ClusterBindings → tenant.cluster：只读、不含敏感资源的平台级与集群级角色的 ClusterRoleBinding
	// matr:global:<角色>、matr:cluster:<角色>。
	ClusterBindings []*rbacv1.ClusterRoleBinding
	// AdminRoles、AdminBindings → system.admin（只完整档）：其余平台级与集群级角色的 ClusterRole 与绑定，
	// 以及 bindClusterAdmin 的 matr:admin:<级别>:<角色> → cluster-admin（决定 K-26）。
	AdminRoles    []*rbacv1.ClusterRole
	AdminBindings []*rbacv1.ClusterRoleBinding
	// Workspaces → tenant.ws.<企业空间>.0：在本集群有环境的企业空间各一片（v0.3.0 每个企业空间一个桶，
	// tenancy 规格 §16）。
	Workspaces []WorkspaceShard
	// ImpersonationGroups → system.impersonation：成员角色 impersonator 的组清单分片。按通道的对象由系统类
	// 渲染器用 ShardObjects 生成（决定 K-24、K-25）。
	ImpersonationGroups []GroupShard
	// HubEnvironmentBindings → system.impersonation（只 Hub 类型）：每个环境命名空间里的 RoleBinding
	// matr:impersonator:console:environment，主体 matr-system/matr-impersonator-console（RFC 0002 §13.3 ③）。
	// 每个带注解 AnnotationOwnerClaim，值是该命名空间的声明 UID。
	HubEnvironmentBindings []*rbacv1.RoleBinding

	// RBAC 是两项预算的用量（Cluster.status.rbac），条件原因见 BudgetReason。
	RBAC clusterv1alpha1.ClusterRBACStatus
	// Undelivered 是与本集群有关、但没有下发到本集群的角色及原因（角色的 status.undeliveredClusters）。
	Undelivered []Undelivered
	// Skipped 是认领了本集群的命名空间、但这一版没有渲染的环境及原因，供诊断与测试。
	Skipped []SkippedEnvironment
}

// WorkspaceShard 是一个企业空间在本集群的租户分片内容。
type WorkspaceShard struct {
	Workspace string
	// WorkspaceUID 用于归属标签 tenant.ws.<企业空间 UID>（names.TenantWorkspaceOwner）。
	WorkspaceUID string
	// Namespaces 是环境命名空间，带归属与 Pod 安全标签；要显式删除的另带 matrspace.com/deletion: Requested。
	Namespaces []*corev1.Namespace
	// RoleBindings 是环境命名空间里的 matr:workspace:<角色>、matr:project:<角色>。
	RoleBindings []*rbacv1.RoleBinding
}

// Objects 返回分片里的全部对象：先命名空间后绑定（RFC 0002 §6.5 的应用顺序）。
func (w *WorkspaceShard) Objects() []runtime.Object {
	var out []runtime.Object
	for _, o := range w.Namespaces {
		out = append(out, o)
	}
	for _, o := range w.RoleBindings {
		out = append(out, o)
	}
	return out
}

// Undelivered 是一个没有下发的角色。Reason 取 iamv1alpha1.UndeliveredReason*。
type Undelivered struct {
	Role   RoleKey
	Reason string
}

// SkippedEnvironment 是没有渲染的环境。
type SkippedEnvironment struct {
	Workspace string
	Project   string
	Namespace string
	Reason    string
}

// 环境没有渲染的原因。
const (
	// SkipProjectNotFound：声明指向的项目不存在，或所属企业空间不存在。声明是残留，由项目控制器回收。
	SkipProjectNotFound = "ProjectNotFound"
	// SkipClaimMismatch：声明记的企业空间、项目名与项目对不上。
	SkipClaimMismatch = "ClaimMismatch"
	// SkipImported：导入已有命名空间的声明，v0.3.0 不支持（RFC 0001 §10.5 第 4 条）。
	SkipImported = "ImportNotSupported"
	// SkipUnconfirmed：项目还没有为这个环境记下集群 UID（RFC 0001 §10.2 认领在先）。
	SkipUnconfirmed = "ClusterUIDUnconfirmed"
	// SkipClusterUIDChanged：环境记下的集群 UID 不是当前集群的，环境“待确认”，不渲染（RFC 0001 §10.2）。
	SkipClusterUIDChanged = "ClusterUIDChanged"
	// SkipNotAuthorized：企业空间不再授权本集群，命名空间由租户同步器停用（RFC 0001 §10.5 第 3 条）。
	SkipNotAuthorized = "NotAuthorized"
	// SkipRemoved：环境已从项目移除（或项目、所属企业空间在删除），删除策略为 Retain，命名空间由租户同步器停用。
	SkipRemoved = "Removed"
	// SkipReserved：保留命名空间（default、kube-*、matr-*）不能被项目引用（RFC 0001 §10.5 第 2 条）。准入策略与
	// 项目控制器已经拦下；声明仍指向它时编译器也不渲染，免得给系统命名空间打上租户的归属标签与绑定。
	SkipReserved = "ReservedNamespace"
)

// AnnotationOwnerClaim 记在 HubEnvironmentBindings 的每个 RoleBinding 上，值是该环境命名空间的 NamespaceClaim
// UID，即租户分片里这个命名空间的归属标签 matrspace.com/owner 的值。
//
// system.impersonation 由系统类应用器应用，不经租户同步器的归属规则（RFC 0002 §6.5）。项目引用 hub 上一个已有、
// 不归平台的命名空间时，租户分片报冲突、不应用，但这个绑定若照样建出来，成员角色 impersonator 就在不属于任何
// 环境的命名空间里拿到 impersonate-on 写，违反 RFC 0002 §13.3 ③。所以应用器要在活的命名空间的
// matrspace.com/owner 等于这个值时才建或更新绑定，否则报这个对象失败（跟进项：P2.7 的进程内系统应用器）。
// 编译器看不到成员集群上活的命名空间，只能把归属带过去。
//
// 名字与系统类渲染器写的同一条绑定共用 names.AnnotationOwnerClaim。
const AnnotationOwnerClaim = names.AnnotationOwnerClaim

// reservedNamespace 报告 ns 是不是保留命名空间（RFC 0001 §10.5 第 2 条的固定部分；管理员在参数对象里追加的
// 名单由准入策略执行，编译器看不到）。
func reservedNamespace(ns string) bool {
	return ns == "default" || strings.HasPrefix(ns, "kube-") || strings.HasPrefix(ns, "matr-")
}

// environment 是一个要渲染的环境命名空间。
type environment struct {
	namespace string
	claimUID  string
	project   *project
	envName   string
	// deleting 为 true 时命名空间带 matrspace.com/deletion: Requested，不带任何绑定（RFC 0002 §6.5 的显式删除）。
	deleting bool
}

// memberPlan 是一个集群上要渲染什么：环境、与本集群有关的角色。
type memberPlan struct {
	cluster *clusterv1alpha1.Cluster
	profile Profile
	envs    map[string][]environment // 企业空间 → 环境，按命名空间名排序
	skipped []SkippedEnvironment
}

// Cluster 渲染集群 name 成员一侧的产物（tenancy 规格 §6.5）。集群不存在、在删除、还没有集群 ID 或 UID 时
// 返回错误（内容控制器跳过这类集群，tenancy 规格 §7.5）；受限档返回 ErrRestrictedProfile；平台分片超过
// 名字数或体积上限时返回包着 ErrShardLimit 的错误。
func (c *Compiled) Cluster(name string) (*ClusterProducts, error) {
	pl, err := c.plan(name)
	if err != nil {
		return nil, err
	}
	out := &ClusterProducts{Cluster: name, Profile: pl.profile}
	undelivered := map[Undelivered]bool{}
	tenantRoles := map[RoleKey]bool{}
	adminRoles := map[RoleKey]bool{}

	// 平台级与集群级：ClusterRoleBinding。
	scoped := func(k RoleKey, group string) {
		cls := c.roles[k].classes[pl.profile]
		binding := names.MemberBinding(k.Level(), k.Name)
		role := names.MemberRole(k.Level(), k.Name)
		switch cls.Member {
		case PlacementTenantCluster:
			tenantRoles[k] = true
			out.ClusterBindings = append(out.ClusterBindings, newClusterRoleBinding(binding, role, groupSubjects(group), nil))
		case PlacementSystemAdmin:
			adminRoles[k] = true
			out.AdminBindings = append(out.AdminBindings, newClusterRoleBinding(binding, role, groupSubjects(group), nil))
		case PlacementUndeliverable:
			undelivered[Undelivered{k, cls.MemberReason}] = true
		}
		switch cls.ClusterAdmin {
		case PlacementSystemAdmin:
			out.AdminBindings = append(out.AdminBindings, newClusterRoleBinding(names.MemberAdminBinding(k.Level(), k.Name),
				names.ClusterAdmin, groupSubjects(group), nil))
		case PlacementUndeliverable:
			undelivered[Undelivered{k, cls.ClusterAdminReason}] = true
		}
	}
	platform := []string{names.Authenticated}
	for _, r := range slices.Sorted(maps.Keys(c.globalInUse)) {
		group := names.GlobalGroup(r)
		platform = append(platform, group)
		scoped(RoleKey{iamv1alpha1.RoleKindGlobal, r}, group)
	}
	for _, r := range slices.Sorted(maps.Keys(c.clusterInUse[name])) {
		group := names.ClusterGroup(name, r)
		platform = append(platform, group)
		scoped(RoleKey{iamv1alpha1.RoleKindMemberCluster, r}, group)
	}

	// 企业空间级与项目级：环境命名空间里的 RoleBinding。
	nsRole := func(k RoleKey) bool {
		cls := c.roles[k].classes[pl.profile]
		switch cls.Member {
		case PlacementTenantRoles:
			tenantRoles[k] = true
			return true
		case PlacementUndeliverable:
			undelivered[Undelivered{k, cls.MemberReason}] = true
		}
		return false
	}
	workspaceGroups := map[string][]string{}
	for _, ws := range slices.Sorted(maps.Keys(pl.envs)) {
		wsRoles := c.workspaceRoles(ws)
		for r, viaBinding := range wsRoles {
			if viaBinding {
				workspaceGroups[ws] = append(workspaceGroups[ws], names.WorkspaceGroup(ws, r))
			}
		}
		shard := WorkspaceShard{Workspace: ws, WorkspaceUID: string(c.workspaces[ws].UID)}
		projectsSeen := map[types.UID]bool{}
		for _, e := range pl.envs[ws] {
			p := e.project
			if !projectsSeen[p.obj.UID] {
				projectsSeen[p.obj.UID] = true
				for r := range c.projectInUse[p.obj.UID] {
					workspaceGroups[ws] = append(workspaceGroups[ws], names.ProjectGroup(ws, p.obj.Name, r))
				}
			}
			shard.Namespaces = append(shard.Namespaces, envNamespace(ws, e))
			if e.deleting {
				continue
			}
			for _, r := range slices.Sorted(maps.Keys(wsRoles)) {
				k := RoleKey{iamv1alpha1.RoleKindWorkspace, r}
				if !nsRole(k) {
					continue
				}
				var groups []string
				if wsRoles[r] {
					groups = append(groups, names.WorkspaceGroup(ws, r))
				}
				groups = append(groups, c.globalSubjects(r)...)
				shard.RoleBindings = append(shard.RoleBindings, newRoleBinding(e.namespace, names.MemberBinding(names.LevelWorkspace, r),
					"ClusterRole", names.MemberRole(names.LevelWorkspace, r), groupSubjects(groups...), nil))
			}
			for _, r := range slices.Sorted(maps.Keys(c.projectInUse[p.obj.UID])) {
				k := RoleKey{iamv1alpha1.RoleKindProject, r}
				if !nsRole(k) {
					continue
				}
				shard.RoleBindings = append(shard.RoleBindings, newRoleBinding(e.namespace, names.MemberBinding(names.LevelProject, r),
					"ClusterRole", names.MemberRole(names.LevelProject, r), groupSubjects(names.ProjectGroup(ws, p.obj.Name, r)), nil))
			}
			if pl.profile == ProfileHub {
				env := names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorEnvironment)
				b := newRoleBinding(e.namespace, env, "ClusterRole", env,
					[]rbacv1.Subject{serviceAccount(names.SystemNamespace, names.ImpersonatorServiceAccount(names.SideMember, names.ChannelConsole))}, nil)
				b.Annotations = map[string]string{AnnotationOwnerClaim: e.claimUID}
				out.HubEnvironmentBindings = append(out.HubEnvironmentBindings, b)
			}
		}
		slices.SortFunc(shard.Namespaces, byNamespacedName)
		slices.SortFunc(shard.RoleBindings, byNamespacedName)
		out.Workspaces = append(out.Workspaces, shard)
		out.RBAC.RoleBindings += int32(len(shard.RoleBindings))
	}
	out.RBAC.RoleBindings += int32(len(out.HubEnvironmentBindings))

	for _, k := range slices.SortedFunc(maps.Keys(tenantRoles), compareKeys) {
		out.Roles = append(out.Roles, newClusterRole(names.MemberRole(k.Level(), k.Name), c.roles[k].flat.Member, nil))
	}
	for _, k := range slices.SortedFunc(maps.Keys(adminRoles), compareKeys) {
		out.AdminRoles = append(out.AdminRoles, newClusterRole(names.MemberRole(k.Level(), k.Name), c.roles[k].flat.Member, nil))
	}

	shards, err := shardGroups(platform, workspaceGroups, c.opts)
	if err != nil {
		return nil, fmt.Errorf("cluster %q: %w", name, err)
	}
	out.ImpersonationGroups = shards
	out.RBAC.GroupNames, out.RBAC.GroupNameBudget = shardNameCount(shards), c.opts.GroupListBudget
	out.RBAC.RoleBindingBudget = c.opts.RoleBindingBudget

	out.Undelivered = slices.SortedFunc(maps.Keys(undelivered), func(a, b Undelivered) int {
		if x := compareKeys(a.Role, b.Role); x != 0 {
			return x
		}
		return strings.Compare(a.Reason, b.Reason)
	})
	out.Skipped = pl.skipped
	slices.SortFunc(out.ClusterBindings, byNamespacedName)
	slices.SortFunc(out.AdminBindings, byNamespacedName)
	slices.SortFunc(out.HubEnvironmentBindings, byNamespacedName)
	return out, nil
}

// envNamespace 返回环境命名空间对象（tenancy 规格 §6.5）。
func envNamespace(ws string, e environment) *corev1.Namespace {
	labels := map[string]string{
		names.LabelNamespaceOwner:              e.claimUID,
		tenantv1alpha1.LabelWorkspace:          ws,
		tenantv1alpha1.LabelProject:            e.project.obj.Name,
		tenantv1alpha1.LabelProjectEnvironment: "true", // alpha.1 的标签，hub 的 Hub 类型路径与旧的检查仍按它识别
		labelPSAEnforce:                        "baseline",
		labelPSAWarn:                           "restricted",
	}
	if e.envName != "" {
		labels[tenantv1alpha1.LabelEnvironment] = e.envName
	}
	annotations := map[string]string{tenantv1alpha1.AnnotationProjectUID: string(e.project.obj.UID)}
	if e.deleting {
		annotations[names.AnnotationNamespaceDeletion] = names.NamespaceDeletionRequested
	}
	return &corev1.Namespace{
		TypeMeta:   namespaceType,
		ObjectMeta: metav1.ObjectMeta{Name: e.namespace, Labels: labels, Annotations: annotations},
	}
}

// plan 算出集群上的环境 E(c)（tenancy 规格 §6.5）。以 NamespaceClaim 为准：声明记的集群 UID 与集群 ID 都等于
// 当前集群的（否则是接管或重建留下的残留，与本集群无关）；然后
//
//   - 项目还在、环境还在 spec 里：环境记下的集群 UID 等于当前集群的，且企业空间授权本集群（spec.clusters 含它，
//     或 spec.clusters 为空而它是 Hub 类型），才渲染；
//   - 环境已移除，或项目、所属企业空间在删除：删除策略为 Delete 时渲染成带 matrspace.com/deletion: Requested
//     的命名空间、不带绑定，直到项目控制器确认删除后回收声明；Retain 时不渲染，由租户同步器停用（RFC 0002
//     §6.5；tenancy 规格 §7.4 第 7 步）。删除企业空间先删它的项目（tenancy 规格 §7.3），企业空间的分片在这期间
//     不能整个丢掉：丢掉等于把 Delete 策略的命名空间停用而不删除，项目控制器也等不到删除完成。
//
// 企业空间的授权不看 hub 是否“接受新环境”：那只管新环境，已有的 hub 环境不受影响（RFC 0002 §13.3、§13.4）。
func (c *Compiled) plan(name string) (*memberPlan, error) {
	cl := c.clusters[name]
	switch {
	case cl == nil:
		return nil, fmt.Errorf("cluster %q not found", name)
	case cl.DeletionTimestamp != nil:
		return nil, fmt.Errorf("cluster %q is being deleted", name)
	case cl.Spec.ClusterID == "" || cl.UID == "":
		return nil, fmt.Errorf("cluster %q has no cluster ID or UID yet", name)
	}
	pl := &memberPlan{cluster: cl, profile: ProfileOf(cl), envs: map[string][]environment{}}
	if pl.profile == ProfileRestricted {
		return nil, fmt.Errorf("cluster %q: %w", name, ErrRestrictedProfile)
	}
	for _, claim := range c.claims {
		ns := claim.Spec.Namespace
		if claim.Spec.Cluster.UID != string(cl.UID) || claim.Spec.Cluster.ClusterID != cl.Spec.ClusterID ||
			claim.Spec.Cluster.Name != cl.Name || claim.Name != tenantv1alpha1.NamespaceClaimName(cl.Spec.ClusterID, ns) ||
			len(validation.IsDNS1123Label(ns)) > 0 {
			continue
		}
		skip := func(reason string) {
			pl.skipped = append(pl.skipped, SkippedEnvironment{Workspace: claim.Spec.Project.Workspace,
				Project: claim.Spec.Project.Name, Namespace: ns, Reason: reason})
		}
		p := c.projects[types.UID(claim.Spec.Project.UID)]
		switch {
		case reservedNamespace(ns):
			skip(SkipReserved)
			continue
		case p == nil:
			skip(SkipProjectNotFound)
			continue
		case p.workspace != claim.Spec.Project.Workspace || p.obj.Name != claim.Spec.Project.Name || claim.UID == "":
			skip(SkipClaimMismatch)
			continue
		case claim.Spec.Imported:
			skip(SkipImported)
			continue
		}
		e := environment{namespace: ns, claimUID: string(claim.UID), project: p}
		spec := specEnvironment(p, cl.Name, ns)
		if spec != nil {
			e.envName = spec.Name
		} else if st := statusEnvironment(p, cl.Name, ns); st != nil {
			e.envName = st.Name // 已移除的环境只在 status 里还有名字
		}
		if spec == nil || !p.live() {
			if p.obj.Spec.EnvironmentDeletionPolicy != tenantv1alpha1.EnvironmentDeletionDelete {
				skip(SkipRemoved)
				continue
			}
			e.deleting = true
		} else {
			st := statusEnvironment(p, cl.Name, ns)
			switch {
			case st == nil || st.ClusterUID == "":
				skip(SkipUnconfirmed)
				continue
			case st.ClusterUID != string(cl.UID):
				skip(SkipClusterUIDChanged)
				continue
			case !authorizes(c.workspaces[p.workspace], cl):
				skip(SkipNotAuthorized)
				continue
			}
		}
		pl.envs[p.workspace] = append(pl.envs[p.workspace], e)
	}
	for ws := range pl.envs {
		slices.SortFunc(pl.envs[ws], func(a, b environment) int { return strings.Compare(a.namespace, b.namespace) })
	}
	return pl, nil
}

// specEnvironment 返回项目 spec 里落在（集群, 命名空间）上的环境。
func specEnvironment(p *project, cluster, ns string) *tenantv1alpha1.ProjectEnvironment {
	for i := range p.obj.Spec.Environments {
		e := &p.obj.Spec.Environments[i]
		if e.Cluster == cluster && environmentNamespace(p.workspace, p.obj.Name, e) == ns {
			return e
		}
	}
	return nil
}

// statusEnvironment 返回项目 status 里落在（集群, 命名空间）上的环境。
func statusEnvironment(p *project, cluster, ns string) *tenantv1alpha1.ProjectEnvironmentStatus {
	for i := range p.obj.Status.Environments {
		e := &p.obj.Status.Environments[i]
		if e.Cluster == cluster && e.Namespace == ns {
			return e
		}
	}
	return nil
}

// environmentNamespace 返回环境的命名空间：spec 里给了就用它，否则取 <企业空间>-<项目>-<环境名>（与项目控制器的
// EnvironmentNamespace 相同，测试比对；这里不引用控制器包，控制器以后要引用本包）。
func environmentNamespace(ws, project string, e *tenantv1alpha1.ProjectEnvironment) string {
	if e.Namespace != "" {
		return e.Namespace
	}
	return ws + "-" + project + "-" + e.Name
}

// authorizes 报告企业空间授权集群放环境：spec.clusters 含它；spec.clusters 为空时只有 Hub 类型（RFC 0001 §10.5
// 第 3 条，tenancy 规格 §7.3）。
func authorizes(ws *tenantv1alpha1.Workspace, cl *clusterv1alpha1.Cluster) bool {
	if len(ws.Spec.Clusters) == 0 {
		return cl.Spec.Type == clusterv1alpha1.ClusterTypeHub
	}
	return slices.Contains(ws.Spec.Clusters, cl.Name)
}

// UndeliveredClusters 返回每个角色没有下发到的集群（角色 status.undeliveredClusters，tenancy 规格 §7.2；决定
// K-23 归 hub 编译器写）：按集群名排序，至多 50 个（CRD 的上限）。同一集群上有多个原因时取成员规则的原因：
// 它说明角色的常规权限没有到达；cluster-admin 绑定不下发到 Hub 类型是预期之内的。跳过不能编译的集群
// （在删除、没有集群 ID、受限档）。
func (c *Compiled) UndeliveredClusters() map[RoleKey][]iamv1alpha1.UndeliveredCluster {
	out := map[RoleKey][]iamv1alpha1.UndeliveredCluster{}
	for _, name := range slices.Sorted(maps.Keys(c.clusters)) {
		p, err := c.Cluster(name)
		if err != nil {
			continue
		}
		reasons := map[RoleKey]string{}
		for _, u := range p.Undelivered {
			if prev, ok := reasons[u.Role]; !ok || prev == iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub {
				reasons[u.Role] = u.Reason
			}
		}
		for k, reason := range reasons {
			if len(out[k]) < maxUndeliveredClusters {
				out[k] = append(out[k], iamv1alpha1.UndeliveredCluster{Name: name, Reason: reason})
			}
		}
	}
	return out
}

// maxUndeliveredClusters 是 RoleStatus.undeliveredClusters 的上限（CRD 的 MaxItems）。
const maxUndeliveredClusters = 50

// RenderCluster 是 Compile 加 Cluster 的简写。
func RenderCluster(s *Snapshot, o Options, cluster string) (*ClusterProducts, error) {
	c, err := Compile(s, o)
	if err != nil {
		return nil, err
	}
	return c.Cluster(cluster)
}

// BudgetReason 返回预算条件的原因（RFC 0001 §10.3、§14）：用量达到预算为 Exhausted，达到 80% 为 NearLimit，
// 否则 WithinLimit。预算不为正时按 Exhausted 处理。
func BudgetReason(used, budget int32) string {
	switch {
	case budget <= 0 || used >= budget:
		return clusterv1alpha1.BudgetReasonExhausted
	case int64(used)*10 >= int64(budget)*8:
		return clusterv1alpha1.BudgetReasonNearLimit
	}
	return clusterv1alpha1.BudgetReasonWithinLimit
}
