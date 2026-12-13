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

// Package tenant 定义租户类内容的渲染接口（RFC 0002 §6.5；多集群规格 MC-09；v0.3.0 集成计划 §3.4、K-23）：
// 内容控制器（P2.7）对每个集群调用 Renderer，得到 tenant.roles、tenant.cluster、企业空间分片与要并进
// system.admin、system.impersonation 的部分；实现在 compiled.go（P2.7），它是 internal/rbac/compile 的适配层。
//
// 本包另给出：
//
//   - Classify、Place：按租户上限给角色定去向（classify.go）；
//   - Bucket：命名空间落进企业空间分片的哪个桶；
//   - Output.Validate 与几个 Validate* 函数：下发前对渲染结果做结构检查。成员集群上有护栏（system.guards）
//     与 RBAC 的防提权兜底，这里在 hub 上先查一遍，是为了让编译器的缺陷表现为 hub 上的一条错误，而不是
//     成员集群上应用到一半的内容。
package tenant

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Profile 是一个集群的内容按哪一档编译（RFC 0002 §7.2、§13.3）。
type Profile string

const (
	// ProfileFull 是完整档：纳管集群（privilegeProfile 为 Full）与自建集群。下发 system.admin 与 system.guards。
	ProfileFull Profile = "Full"
	// ProfileHub 是 Hub 类型的集群：按受限档的编译规则（RFC 0002 §13.3 候选一），不下发 system.admin，
	// 护栏随 hub chart 静态安装（决定 K-27），tenant.cluster 只有只读、不含敏感资源的角色。
	ProfileHub Profile = "Hub"
)

// ErrUnsupportedProfile 表示集群的档位在 v0.3.0 不受支持：受限档推迟到 v0.6（决定 K-78），注册控制器拒绝
// 这类集群入网，内容控制器也不为它渲染。
var ErrUnsupportedProfile = errors.New("privilege profile not supported in v0.3.0")

// ProfileOf 返回集群 c 的档位：Hub 类型为 ProfileHub；纳管与自建集群按 spec.agent.privilegeProfile，未设
// 即 Full（CRD 默认值）。档位以 hub 上的字段为准，不看 agent 上报的值（RFC 0002 §7.2）。
func ProfileOf(c *clusterv1alpha1.Cluster) (Profile, error) {
	switch c.Spec.Type {
	case clusterv1alpha1.ClusterTypeHub:
		return ProfileHub, nil
	case clusterv1alpha1.ClusterTypeManaged, clusterv1alpha1.ClusterTypeSelfBuilt:
		if c.Spec.Agent == nil || c.Spec.Agent.PrivilegeProfile == "" || c.Spec.Agent.PrivilegeProfile == clusterv1alpha1.PrivilegeProfileFull {
			return ProfileFull, nil
		}
		return "", fmt.Errorf("%w: cluster %s has privilegeProfile %s", ErrUnsupportedProfile, c.Name, c.Spec.Agent.PrivilegeProfile)
	}
	return "", fmt.Errorf("cluster %s has unknown type %q", c.Name, c.Spec.Type)
}

// Input 是一次渲染的输入：一个集群与它的档位。
//
// 集成计划 §3.4 的 Input 另有 Snapshot *compile.Snapshot。compile 包（P1.3）与本包同批，这里不引用它：
// 编译器的快照由实现（compiled.go，P2.7）持有，每轮调谐建一个新的实现，接口不必暴露实现的类型。
type Input struct {
	Cluster *clusterv1alpha1.Cluster
	Profile Profile
}

// WorkspaceShard 是一个企业空间在本集群上的一个分片：BundleDeployment tenant.ws.<企业空间名>.<桶号>。
type WorkspaceShard struct {
	// Workspace 是企业空间名，用在 BundleDeployment 名里。
	Workspace string
	// WorkspaceUID 是企业空间的 UID，用在归属标签 delivery.matrspace.com/owner=tenant.ws.<UID> 里：标签值
	// 至多 63 个字符放不下名字加前缀，同名重建的企业空间也不会接管旧对象（RFC 0002 §6.5、附录 B.4）。
	WorkspaceUID string
	// Bucket 是桶号，见 Bucket。v0.3.0 每个企业空间只有桶 0（多集群规格 MC-09）。
	Bucket int
	// Objects 是这个桶里的环境命名空间与其中的 RoleBinding（以及以后的 ResourceQuota、LimitRange、
	// NetworkPolicy）。每个对象都要带归属标签 delivery.matrspace.com/owner=Owner()，由实现盖上：应用器
	// （internal/agent/apply.ValidateContent）只能从内容里拿到企业空间 UID（BundleDeployment 名里只有企业空间名），
	// 不带或不一致的分片整个不应用。其余租户类来源的归属标签等于 BundleDeployment 名，由应用器盖上。
	Objects []*unstructured.Unstructured
}

// Name 返回分片的 BundleDeployment 名。
func (s *WorkspaceShard) Name() string {
	return deliveryv1alpha1.TenantWorkspaceName(s.Workspace, s.Bucket)
}

// Owner 返回分片里对象的归属标签值。
func (s *WorkspaceShard) Owner() string { return names.TenantWorkspaceOwner(s.WorkspaceUID) }

// UndeliveredRole 是一个没有下发到本集群的角色，写进角色的 status.undeliveredClusters（hub 编译器）与
// Cluster 的状态（内容控制器）。
type UndeliveredRole struct {
	Kind iamv1alpha1.RoleKind
	Name string
	// Reason 取 iamv1alpha1.UndeliveredReason* 之一（见 Place、PlaceClusterAdmin）。
	Reason string
}

// Output 是一个集群的租户类渲染结果（集成计划 §3.4）。
type Output struct {
	// Roles 进 tenant.roles：ClusterRole matr:role:<级别>:<角色>，在 hub 上展平、不带聚合规则（决定 H-2）。
	Roles []*unstructured.Unstructured
	// ClusterBindings 进 tenant.cluster：ClusterRoleBinding matr:global:<角色>、matr:cluster:<角色>，只绑只读、
	// 不含敏感资源的角色（tenancy C7）。
	ClusterBindings []*unstructured.Unstructured
	// AdminObjects 并进 system.admin，只对完整档：超出租户上限或带写的平台级、集群级角色与其
	// ClusterRoleBinding，以及 bindClusterAdmin 的 matr:admin:<级别>:<角色> → cluster-admin（决定 K-26）。
	AdminObjects []*unstructured.Unstructured
	// Workspaces 是各企业空间的分片。
	Workspaces []WorkspaceShard
	// ImpersonationGroups 是成员角色 impersonator 可模拟的组清单，按分片：键是分片名（platform、ws:<企业空间>、
	// ws:<企业空间>:<n>），值是组名。系统渲染器为每个通道各写一个 ClusterRole 与 ClusterRoleBinding
	// matr:impersonator:<通道>:groups:<分片>（决定 K-25），两个通道的清单相同。
	ImpersonationGroups map[string][]string
	// HubEnvironmentNamespaces 只对 Hub 档：本集群上的环境命名空间。系统渲染器在每个里写 RoleBinding
	// matr:impersonator:console:environment（RFC 0002 §13.3 ③），注解 names.AnnotationOwnerClaim 取该命名空间在
	// Workspaces 里的归属标签，所以每个都必须是某个分片里带归属的命名空间（Validate 核对）。集成计划 §3.4 原写的是现成的 RoleBinding
	// 对象；改成命名空间名，是因为这条绑定给 impersonator 授的是该命名空间里的全部写，它的形状只该有一处
	// 决定（系统渲染器），渲染器的实现只需给出“哪些命名空间”。
	HubEnvironmentNamespaces []string
	// Budget 是 RoleBinding 与组名的用量与预算，内容控制器写进 Cluster.status.rbac 并据此置预算条件。
	Budget clusterv1alpha1.ClusterRBACStatus
	// Undelivered 是没有下发到本集群的角色。
	Undelivered []UndeliveredRole
}

// Renderer 渲染一个集群的租户类内容。实现必须是确定的：同样的输入得到同样的输出（对象顺序不要求，内容
// 编码时会规范化），否则每轮调谐都会换一版内容。
type Renderer interface {
	Render(ctx context.Context, in Input) (Output, error)
}

// Bucket 返回命名空间 namespace 在有 buckets 个桶的企业空间里落进哪个桶：名字的 FNV-1a（32 位）哈希对桶数
// 取模（多集群规格 MC-09，RFC 0002 §6.5）。桶数从 1 开始、只翻倍，必须是 2 的幂；翻倍时每个命名空间要么留在
// 原桶 b，要么去 b+原桶数，新插入的命名空间只影响它所在的那一个桶。buckets 不是正的 2 的幂时 panic：这是
// 调用方的缺陷，算错了桶会让命名空间在分片之间来回移动。
func Bucket(namespace string, buckets int) int {
	if buckets <= 0 || buckets&(buckets-1) != 0 {
		panic(fmt.Sprintf("tenant.Bucket: %d buckets is not a positive power of two", buckets))
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(namespace))
	return int(h.Sum32() & uint32(buckets-1))
}

// labelPSAEnforce 是 Pod 安全准入的 enforce 级别标签。
const labelPSAEnforce = "pod-security.kubernetes.io/enforce"

// MaxShardNames 是一个组清单分片至多列几个组名（RFC 0001 §10.3、tenancy 规格 §10）。分片的 ClusterRole
// 每多一个名字，apiserver 对每个带组的模拟请求就多一次授权检查（RFC 0001 附录 A 第 2 条），所以单片要小。
const MaxShardNames = 1000

// reserved 是不能做环境命名空间、不能被租户内容碰到的命名空间（RFC 0001 §10.5 第 2 条；RFC 0002 §7.2
// 的保护命名空间）。管理员在 hub 上追加的名单由系统渲染器另行编进护栏。
var (
	reservedNamespaceNames    = []string{"default"}
	reservedNamespacePrefixes = []string{"kube-", "matr-"}
)

// ReservedNamespaceNames 返回内置的保留命名空间名（新副本）。
func ReservedNamespaceNames() []string { return slices.Clone(reservedNamespaceNames) }

// ReservedNamespacePrefixes 返回内置的保留命名空间前缀（新副本）。
func ReservedNamespacePrefixes() []string { return slices.Clone(reservedNamespacePrefixes) }

// IsReservedNamespace 报告 ns 是否是内置的保留命名空间：default、kube-*、matr-*。
func IsReservedNamespace(ns string) bool {
	if slices.Contains(reservedNamespaceNames, ns) {
		return true
	}
	return slices.ContainsFunc(reservedNamespacePrefixes, func(p string) bool { return strings.HasPrefix(ns, p) })
}

// Validate 对渲染结果做结构检查（见包文档）。只查形状与彼此的引用，不查内容是否“正确”（是否该有这条
// 绑定由编译器负责）：
//
//   - Roles：ClusterRole matr:role:<级别>:<角色>，不带聚合规则与聚合标签，规则按 Place 的去向是 tenant；
//   - ClusterBindings：ClusterRoleBinding matr:<global|cluster>:<角色>，引用 Roles 里同级同名的角色，主体
//     只有该角色的组；
//   - AdminObjects：见 ValidateAdminObjects；Hub 档必须为空；同一个 ClusterRole 或 ClusterRoleBinding 不能既在
//     Roles、ClusterBindings 里又在 AdminObjects 里：两个 BundleDeployment 由两个应用身份写同一个对象，系统
//     应用器强制接管、租户应用器撞上 SSA 冲突，任一方的清单回收还会删掉另一方的对象；
//   - Workspaces：分片名不重复；对象只有 Namespace、RoleBinding、ResourceQuota、LimitRange、NetworkPolicy，
//     都带分片的归属标签 delivery.matrspace.com/owner=tenant.ws.<企业空间 UID>（见 WorkspaceShard.Objects）；
//     命名空间带归属标签、Pod 安全的 enforce 标签与企业空间、项目标签（企业空间标签等于分片的企业空间），
//     不是保留命名空间，不出现在两个分片里；命名空间级对象落在本分片的命名空间里；
//     RoleBinding 引用 Roles 里同级同名的角色，主体是本企业空间的组：企业空间级绑定另可有平台级的组
//     （WorkspaceRole 的 globalRoleSubjects，决定 K-47），项目级绑定的组属于命名空间的项目标签所指的项目；
//   - ImpersonationGroups、HubEnvironmentNamespaces：见对应的 Validate* 函数；Hub 档的环境命名空间另须是
//     某个分片里的命名空间（成员角色 impersonator 在其中有全部写，RFC 0002 §13.3 ③，只能落在平台拥有的
//     命名空间里）。
func (o *Output) Validate(in Input) error {
	if in.Cluster == nil {
		return errors.New("no cluster")
	}
	if in.Profile != ProfileFull && in.Profile != ProfileHub {
		return fmt.Errorf("%w: %q", ErrUnsupportedProfile, in.Profile)
	}
	roles := map[string]names.Level{}
	bindings := map[string]bool{} // tenant.cluster 里的 ClusterRoleBinding 名
	for _, u := range o.Roles {
		cr, err := asClusterRole(u)
		if err != nil {
			return fmt.Errorf("tenant.roles: %w", err)
		}
		level, _, ok := parseMemberRole(cr.Name)
		if !ok {
			return fmt.Errorf("tenant.roles: ClusterRole %q is not named matr:role:<level>:<role>", cr.Name)
		}
		if err := checkFlat(cr); err != nil {
			return fmt.Errorf("tenant.roles: %w", err)
		}
		if d := Place(level, cr.Rules, in.Profile); d.Destination != DestinationTenant {
			return fmt.Errorf("tenant.roles: ClusterRole %q belongs to %s (%s), not tenant.roles", cr.Name, d.Destination, d.Reason)
		}
		if _, dup := roles[cr.Name]; dup {
			return fmt.Errorf("tenant.roles: ClusterRole %q appears twice", cr.Name)
		}
		roles[cr.Name] = level
	}
	for _, u := range o.ClusterBindings {
		crb, err := asClusterRoleBinding(u)
		if err != nil {
			return fmt.Errorf("tenant.cluster: %w", err)
		}
		level, role, ok := parseBinding(crb.Name, "")
		if !ok || (level != names.LevelGlobal && level != names.LevelCluster) {
			return fmt.Errorf("tenant.cluster: ClusterRoleBinding %q is not named matr:<global|cluster>:<role>", crb.Name)
		}
		if want := names.MemberRole(level, role); crb.RoleRef.Name != want || !isClusterRoleRef(crb.RoleRef) {
			return fmt.Errorf("tenant.cluster: ClusterRoleBinding %q must refer to ClusterRole %q", crb.Name, want)
		}
		if _, ok := roles[crb.RoleRef.Name]; !ok {
			return fmt.Errorf("tenant.cluster: ClusterRoleBinding %q refers to %q, which is not in tenant.roles", crb.Name, crb.RoleRef.Name)
		}
		if err := checkSubjects(crb.Subjects, []string{roleGroup(level, in.Cluster.Name, role)}); err != nil {
			return fmt.Errorf("tenant.cluster: ClusterRoleBinding %q: %w", crb.Name, err)
		}
		if bindings[crb.Name] {
			return fmt.Errorf("tenant.cluster: ClusterRoleBinding %q appears twice", crb.Name)
		}
		bindings[crb.Name] = true
	}
	if in.Profile == ProfileHub && len(o.AdminObjects) > 0 {
		return errors.New("system.admin is never delivered to a Hub cluster (RFC 0002 §13.3)")
	}
	if err := ValidateAdminObjects(in.Cluster.Name, o.AdminObjects); err != nil {
		return err
	}
	for _, u := range o.AdminObjects {
		_, inRoles := roles[u.GetName()]
		if (u.GetKind() == "ClusterRole" && inRoles) || (u.GetKind() == "ClusterRoleBinding" && bindings[u.GetName()]) {
			return fmt.Errorf("%s %q is in both system.admin and tenant.roles or tenant.cluster", u.GetKind(), u.GetName())
		}
	}
	owned, err := o.validateWorkspaces(roles)
	if err != nil {
		return err
	}
	if err := ValidateImpersonationGroups(o.ImpersonationGroups); err != nil {
		return err
	}
	if in.Profile != ProfileHub && len(o.HubEnvironmentNamespaces) > 0 {
		return errors.New("environment bindings for the impersonator are only for Hub clusters")
	}
	if err := ValidateHubEnvironmentNamespaces(o.HubEnvironmentNamespaces); err != nil {
		return err
	}
	for _, ns := range o.HubEnvironmentNamespaces {
		if _, ok := owned[ns]; !ok {
			return fmt.Errorf("hub environment namespace %q is not a namespace of any workspace shard", ns)
		}
	}
	return nil
}

// shardKinds 是企业空间分片里允许的对象（RFC 0002 §6.5、§7.2 护栏 1）。扩展声明进租户内容的命名空间级对象
// （RFC 0003 §3.3 tenantResources）随 v0.6 加。
var shardKinds = map[string]bool{
	"/v1, Kind=Namespace":                            true,
	"/v1, Kind=ResourceQuota":                        true,
	"/v1, Kind=LimitRange":                           true,
	"rbac.authorization.k8s.io/v1, Kind=RoleBinding": true,
	"networking.k8s.io/v1, Kind=NetworkPolicy":       true,
}

// validateWorkspaces 检查企业空间分片（见 Validate），返回各分片的命名空间：命名空间 → 分片名。
func (o *Output) validateWorkspaces(roles map[string]names.Level) (map[string]string, error) {
	shards := map[string]bool{}
	owned := map[string]string{}    // 命名空间 → 分片名
	projects := map[string]string{} // 命名空间 → 项目名（命名空间的项目标签）
	for i := range o.Workspaces {
		s := &o.Workspaces[i]
		if err := names.ValidateWorkspaceName(s.Workspace); err != nil {
			return nil, fmt.Errorf("workspace shard %d: %w", i, err)
		}
		if s.Bucket < 0 {
			return nil, fmt.Errorf("workspace shard %s: negative bucket", s.Workspace)
		}
		if errs := validation.IsValidLabelValue(s.Owner()); s.WorkspaceUID == "" || len(errs) > 0 {
			return nil, fmt.Errorf("workspace shard %s: workspace UID %q does not make a valid owner label: %v", s.Workspace, s.WorkspaceUID, errs)
		}
		name := s.Name()
		if shards[name] {
			return nil, fmt.Errorf("workspace shard %s appears twice", name)
		}
		shards[name] = true
		for _, u := range s.Objects {
			if u == nil || u.GetNamespace() != "" || u.GroupVersionKind().String() != "/v1, Kind=Namespace" {
				continue
			}
			ns := u.GetName()
			labels := u.GetLabels()
			if errs := validation.IsDNS1123Label(ns); len(errs) > 0 {
				return nil, fmt.Errorf("%s: namespace %q: %v", name, ns, errs)
			}
			if IsReservedNamespace(ns) {
				return nil, fmt.Errorf("%s: namespace %q is reserved", name, ns)
			}
			if labels[names.LabelNamespaceOwner] == "" {
				return nil, fmt.Errorf("%s: namespace %q has no %s label", name, ns, names.LabelNamespaceOwner)
			}
			// 级别由渲染器定（项目要求更宽的级别时可以写 privileged，成员集群管理员加了允许特权的注解才生效），
			// 但不能不写：不写就落到集群的默认级别，成员集群上的护栏 1 也会拒绝。
			if labels[labelPSAEnforce] == "" {
				return nil, fmt.Errorf("%s: namespace %q has no %s label", name, ns, labelPSAEnforce)
			}
			// 企业空间与项目标签（tenancy 规格 §6.5）：项目级 RoleBinding 的组按项目标签核对。
			if labels[tenantv1alpha1.LabelWorkspace] != s.Workspace {
				return nil, fmt.Errorf("%s: namespace %q has %s=%q, want %q", name, ns, tenantv1alpha1.LabelWorkspace, labels[tenantv1alpha1.LabelWorkspace], s.Workspace)
			}
			project := labels[tenantv1alpha1.LabelProject]
			if err := names.ValidateProjectName(project); err != nil {
				return nil, fmt.Errorf("%s: namespace %q: label %s: %w", name, ns, tenantv1alpha1.LabelProject, err)
			}
			if other, dup := owned[ns]; dup {
				return nil, fmt.Errorf("namespace %q is in both %s and %s", ns, other, name)
			}
			owned[ns] = name
			projects[ns] = project
		}
		for _, u := range s.Objects {
			if u == nil {
				return nil, fmt.Errorf("%s: nil object", name)
			}
			gvk := u.GroupVersionKind().String()
			if !shardKinds[gvk] {
				return nil, fmt.Errorf("%s: %s %s is not allowed in a workspace shard", name, gvk, u.GetName())
			}
			if gvk == "/v1, Kind=Namespace" {
				if u.GetNamespace() != "" {
					return nil, fmt.Errorf("%s: Namespace %s has a namespace", name, u.GetName())
				}
				continue
			}
			if owned[u.GetNamespace()] != name {
				return nil, fmt.Errorf("%s: %s %s/%s is not in a namespace of this shard", name, u.GetKind(), u.GetNamespace(), u.GetName())
			}
			if u.GetKind() != "RoleBinding" {
				continue
			}
			if err := validateShardBinding(u, s.Workspace, projects[u.GetNamespace()], roles); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		// 归属标签最后查，形状上的错误先报。
		for _, u := range s.Objects {
			if got := u.GetLabels()[deliveryv1alpha1.LabelOwner]; got != s.Owner() {
				return nil, fmt.Errorf("%s: %s %s carries %s=%q, want %q", name, u.GetKind(), refName(u), deliveryv1alpha1.LabelOwner, got, s.Owner())
			}
		}
	}
	return owned, nil
}

// refName 返回对象的 <命名空间>/<名字>，集群级对象只有名字。
func refName(u *unstructured.Unstructured) string {
	if ns := u.GetNamespace(); ns != "" {
		return ns + "/" + u.GetName()
	}
	return u.GetName()
}

// validateShardBinding 检查企业空间 workspace 的分片里、项目 project 的命名空间里的一个 RoleBinding。成员集群
// 上兜不住这里：租户应用身份持有这些权限，RBAC 的防提权检查放行，护栏也只看名字前缀与组的形状。
func validateShardBinding(u *unstructured.Unstructured, workspace, project string, roles map[string]names.Level) error {
	var rb rbacv1.RoleBinding
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &rb); err != nil {
		return fmt.Errorf("RoleBinding %s/%s: %w", u.GetNamespace(), u.GetName(), err)
	}
	level, role, ok := parseBinding(rb.Name, "")
	if !ok || (level != names.LevelWorkspace && level != names.LevelProject) {
		return fmt.Errorf("RoleBinding %s/%s is not named matr:<workspace|project>:<role>", rb.Namespace, rb.Name)
	}
	if want := names.MemberRole(level, role); rb.RoleRef.Name != want || !isClusterRoleRef(rb.RoleRef) {
		return fmt.Errorf("RoleBinding %s/%s must refer to ClusterRole %q", rb.Namespace, rb.Name, want)
	}
	if _, ok := roles[rb.RoleRef.Name]; !ok {
		return fmt.Errorf("RoleBinding %s/%s refers to %q, which is not in tenant.roles", rb.Namespace, rb.Name, rb.RoleRef.Name)
	}
	if len(rb.Subjects) == 0 {
		return fmt.Errorf("RoleBinding %s/%s has no subjects", rb.Namespace, rb.Name)
	}
	for _, s := range rb.Subjects {
		sc, ok := names.ParseGroup(s.Name)
		valid := ok && s.Kind == rbacv1.GroupKind && s.APIGroup == rbacv1.GroupName && s.Namespace == ""
		switch {
		case !valid:
		case sc.Level == names.LevelGlobal:
			// globalRoleSubjects 只在 WorkspaceRole 上（决定 K-47）：平台级的组只作企业空间级绑定的附加主体。
			valid = level == names.LevelWorkspace
		case level == names.LevelWorkspace:
			valid = sc.Level == level && sc.Workspace == workspace && sc.Role == role
		default:
			valid = sc.Level == level && sc.Workspace == workspace && sc.Project == project && sc.Role == role
		}
		if !valid {
			return fmt.Errorf("RoleBinding %s/%s: subject %s %q is not the group of role %s in this namespace (workspace %s, project %s)",
				rb.Namespace, rb.Name, s.Kind, s.Name, role, workspace, project)
		}
	}
	return nil
}

// ValidateAdminObjects 检查要并进 system.admin 的对象（完整档）：只有 ClusterRole matr:role:<global|cluster>:<角色>
// （按 Place 的去向是 system.admin）与 ClusterRoleBinding。绑定 matr:<global|cluster>:<角色> 引用同名的 matr:role: 角色；绑定
// matr:admin:<global|cluster>:<角色> 引用 cluster-admin（决定 K-26）；主体只有该角色的组
// （matr:global:<角色> 或 matr:cluster:<集群名>:<角色>）。system.admin 由集群管理员身份应用、能授出整个集群，
// 所以这里不许出现任何别的主体或角色。
func ValidateAdminObjects(cluster string, objs []*unstructured.Unstructured) error {
	seen := map[string]bool{}
	var refs []*rbacv1.ClusterRoleBinding // 引用 matr:role: 角色的绑定，角色要在同一批对象里
	for _, u := range objs {
		if u == nil {
			return errors.New("system.admin: nil object")
		}
		key := u.GetKind() + "/" + u.GetName()
		if seen[key] {
			return fmt.Errorf("system.admin: %s appears twice", key)
		}
		seen[key] = true
		switch u.GetKind() {
		case "ClusterRole":
			cr, err := asClusterRole(u)
			if err != nil {
				return fmt.Errorf("system.admin: %w", err)
			}
			level, _, ok := parseMemberRole(cr.Name)
			if !ok || (level != names.LevelGlobal && level != names.LevelCluster) {
				return fmt.Errorf("system.admin: ClusterRole %q is not named matr:role:<global|cluster>:<role>", cr.Name)
			}
			if err := checkFlat(cr); err != nil {
				return fmt.Errorf("system.admin: %w", err)
			}
			// 只读、不含敏感资源且在租户上限之内的角色属于 tenant.roles（tenancy C7）。按内置上限判断：带扩展的
			// 集群上限更大，在内置上限之内的角色在那里同样属于 tenant.roles。
			if d := Place(level, cr.Rules, ProfileFull); d.Destination != DestinationSystemAdmin {
				return fmt.Errorf("system.admin: ClusterRole %q belongs to %s, not system.admin", cr.Name, d.Destination)
			}
		case "ClusterRoleBinding":
			crb, err := asClusterRoleBinding(u)
			if err != nil {
				return fmt.Errorf("system.admin: %w", err)
			}
			admin := strings.HasPrefix(crb.Name, names.Prefix+"admin:")
			prefix := ""
			if admin {
				prefix = "admin:"
			}
			level, role, ok := parseBinding(crb.Name, prefix)
			if !ok || (level != names.LevelGlobal && level != names.LevelCluster) {
				return fmt.Errorf("system.admin: ClusterRoleBinding %q is not named matr:[admin:]<global|cluster>:<role>", crb.Name)
			}
			want := names.MemberRole(level, role)
			if admin {
				want = names.ClusterAdmin
			}
			if crb.RoleRef.Name != want || !isClusterRoleRef(crb.RoleRef) {
				return fmt.Errorf("system.admin: ClusterRoleBinding %q must refer to ClusterRole %q", crb.Name, want)
			}
			if err := checkSubjects(crb.Subjects, []string{roleGroup(level, cluster, role)}); err != nil {
				return fmt.Errorf("system.admin: ClusterRoleBinding %q: %w", crb.Name, err)
			}
			if !admin {
				refs = append(refs, crb)
			}
		default:
			return fmt.Errorf("system.admin: %s %s is not allowed (only ClusterRole and ClusterRoleBinding)", u.GetKind(), u.GetName())
		}
	}
	for _, crb := range refs {
		if !seen["ClusterRole/"+crb.RoleRef.Name] {
			return fmt.Errorf("system.admin: ClusterRoleBinding %q refers to %q, which is not in system.admin", crb.Name, crb.RoleRef.Name)
		}
	}
	return nil
}

// ValidateImpersonationGroups 检查组清单分片：分片名是 platform、ws:<企业空间> 或 ws:<企业空间>:<n>（n ≥ 1）；
// 每片 1 到 MaxShardNames 个不重复的组；platform 分片只有 matr:authenticated 与平台级、集群级的组，
// ws:<企业空间> 分片只有该企业空间的企业空间级、项目级的组（tenancy 规格 §10）。
//
// 每个名字都必须是平台的组：分片的 ClusterRole 决定 impersonator 能模拟哪些组，混进一个 system: 开头的组
// 就让断言路径能冒充它（RFC 0001 §9.2“组是否限名”）。空的分片也不许：resourceNames 为空的规则对全部组
// 生效。
func ValidateImpersonationGroups(groups map[string][]string) error {
	for shard, list := range groups {
		workspace, ok := parseShard(shard)
		if !ok {
			return fmt.Errorf("impersonation groups: bad shard name %q", shard)
		}
		if len(list) == 0 || len(list) > MaxShardNames {
			return fmt.Errorf("impersonation groups: shard %s has %d names, want 1 to %d", shard, len(list), MaxShardNames)
		}
		seen := map[string]bool{}
		for _, g := range list {
			if seen[g] {
				return fmt.Errorf("impersonation groups: shard %s lists %q twice", shard, g)
			}
			seen[g] = true
			if !groupInShard(g, workspace) {
				return fmt.Errorf("impersonation groups: %q does not belong in shard %s", g, shard)
			}
		}
	}
	return nil
}

// parseShard 解析分片名，返回企业空间名（platform 分片为空）。
func parseShard(shard string) (workspace string, ok bool) {
	if shard == names.ShardPlatform {
		return "", true
	}
	rest, ok := strings.CutPrefix(shard, "ws:")
	if !ok {
		return "", false
	}
	ws, n, hasN := strings.Cut(rest, ":")
	if names.ValidateWorkspaceName(ws) != nil {
		return "", false
	}
	if hasN {
		i, err := strconv.Atoi(n)
		if err != nil || i < 1 || strconv.Itoa(i) != n {
			return "", false
		}
	}
	return ws, true
}

func groupInShard(g, workspace string) bool {
	if g == names.Authenticated {
		return workspace == ""
	}
	sc, ok := names.ParseGroup(g)
	if !ok {
		return false
	}
	if workspace == "" {
		return sc.Level == names.LevelGlobal || sc.Level == names.LevelCluster
	}
	return (sc.Level == names.LevelWorkspace || sc.Level == names.LevelProject) && sc.Workspace == workspace
}

// ValidateHubEnvironmentNamespaces 检查 Hub 档的环境命名空间：DNS 标签、不重复、不是保留命名空间。成员角色
// impersonator 在这些命名空间里有全部写（RFC 0002 §13.3 ③），落进 kube-*、matr-* 就破坏了“经 /clusters/<hub>
// 碰不到 hub 的 Secret”这条保证。
func ValidateHubEnvironmentNamespaces(namespaces []string) error {
	seen := map[string]bool{}
	for _, ns := range namespaces {
		if errs := validation.IsDNS1123Label(ns); len(errs) > 0 {
			return fmt.Errorf("hub environment namespace %q: %v", ns, errs)
		}
		if IsReservedNamespace(ns) {
			return fmt.Errorf("hub environment namespace %q is reserved", ns)
		}
		if seen[ns] {
			return fmt.Errorf("hub environment namespace %q appears twice", ns)
		}
		seen[ns] = true
	}
	return nil
}

// parseMemberRole 解析 matr:role:<级别>:<角色>。
func parseMemberRole(name string) (names.Level, string, bool) {
	return parseLevelRole(name, names.Prefix+"role:")
}

// parseBinding 解析 matr:<prefix><级别>:<角色>（prefix 为空或 admin:）。
func parseBinding(name, prefix string) (names.Level, string, bool) {
	return parseLevelRole(name, names.Prefix+prefix)
}

func parseLevelRole(name, prefix string) (names.Level, string, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return "", "", false
	}
	l, role, ok := strings.Cut(rest, ":")
	level := names.Level(l)
	if !ok || !level.Valid() || names.ValidateRoleName(role) != nil {
		return "", "", false
	}
	return level, role, true
}

// roleGroup 返回平台级、集群级角色在集群 cluster 上绑定的组。
func roleGroup(level names.Level, cluster, role string) string {
	if level == names.LevelCluster {
		return names.ClusterGroup(cluster, role)
	}
	return names.GlobalGroup(role)
}

func checkSubjects(subjects []rbacv1.Subject, allowed []string) error {
	if len(subjects) == 0 {
		return errors.New("no subjects")
	}
	for _, s := range subjects {
		if s.Kind != rbacv1.GroupKind || s.APIGroup != rbacv1.GroupName || s.Namespace != "" || !slices.Contains(allowed, s.Name) {
			return fmt.Errorf("subject %s %q is not one of the groups %v", s.Kind, s.Name, allowed)
		}
	}
	return nil
}

func isClusterRoleRef(r rbacv1.RoleRef) bool {
	return r.APIGroup == rbacv1.GroupName && r.Kind == "ClusterRole"
}

// checkFlat 检查角色是展平的：不带聚合规则，不带会被并进别的角色的聚合标签（决定 H-2；RFC 0002 §7.2 护栏 3）。
func checkFlat(cr *rbacv1.ClusterRole) error {
	if cr.AggregationRule != nil {
		return fmt.Errorf("ClusterRole %q has an aggregationRule", cr.Name)
	}
	for k := range cr.Labels {
		if strings.HasPrefix(k, "rbac.authorization.k8s.io/aggregate-to-") || k == names.LabelTenantCeiling {
			return fmt.Errorf("ClusterRole %q has the aggregation label %q", cr.Name, k)
		}
	}
	return nil
}

func asClusterRole(u *unstructured.Unstructured) (*rbacv1.ClusterRole, error) {
	if u == nil || u.GetAPIVersion() != rbacv1.SchemeGroupVersion.String() || u.GetKind() != "ClusterRole" {
		return nil, fmt.Errorf("%s is not a ClusterRole", describe(u))
	}
	var cr rbacv1.ClusterRole
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &cr); err != nil {
		return nil, fmt.Errorf("ClusterRole %s: %w", u.GetName(), err)
	}
	return &cr, nil
}

func asClusterRoleBinding(u *unstructured.Unstructured) (*rbacv1.ClusterRoleBinding, error) {
	if u == nil || u.GetAPIVersion() != rbacv1.SchemeGroupVersion.String() || u.GetKind() != "ClusterRoleBinding" {
		return nil, fmt.Errorf("%s is not a ClusterRoleBinding", describe(u))
	}
	var crb rbacv1.ClusterRoleBinding
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &crb); err != nil {
		return nil, fmt.Errorf("ClusterRoleBinding %s: %w", u.GetName(), err)
	}
	return &crb, nil
}

func describe(u *unstructured.Unstructured) string {
	if u == nil {
		return "nil object"
	}
	return u.GroupVersionKind().String() + " " + u.GetName()
}
