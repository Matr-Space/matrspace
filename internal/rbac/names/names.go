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

// Package names 是 RBAC 编译、下发与 impersonation 用到的名字的唯一出处：组名、hub 与成员集群上编译出的
// 角色与绑定、按通道的组清单分片、impersonator 与平台身份、hub 上的命名空间、标签与注解的键
// （RFC 0001 §10.2、§10.3；RFC 0002 §6.3、§6.5；v0.3.0 集成计划 §3.5，冲突 K22、K25、K26）。
//
// 网关、agent、编译器与测试都从这里取名字，chart 里的同名对象由 make generate 或测试比对，免得各写各的。
// 拼名字的函数不做校验：入参来自已经过 CRD 校验的对象名（DNS 标签，长度见下面的常量）。从外部读到的
// 组名用 ParseGroup 解析，它逐段校验。
//
// 已经写在 API 包里的名字不在这里重复：BundleDeployment 的名字与归属标签键在 api/delivery/v1alpha1
// （SystemImpersonation、TenantWorkspaceName、LabelOwner 等），集群命名空间的前缀与集群名的上限在
// api/cluster/v1alpha1。这里与 API 包里写法相同的少数名字（集群命名空间、企业空间命名空间、全局角色的组）
// 由测试逐一比对。
//
// 包只依赖标准库，agent 与网关都可以引用。
package names

import (
	"fmt"
	"strconv"
	"strings"
)

// Prefix 是平台主体名、组名与平台 RBAC 对象名的固定前缀（RFC 0001 §3.1；与 internal/assertion.Prefix
// 相同，测试比对）。
const Prefix = "matr:"

// 名字各段的长度上限。组名按冒号切分，各段都是 DNS 标签，所以不含冒号，切分没有歧义（RFC 0001 §10.2）。
const (
	// MaxRoleNameLength 是四种角色名的上限：DNS 标签（RFC 0001 §10.2）。
	MaxRoleNameLength = 63
	// MaxClusterNameLength 是平台 Cluster 名的上限：matr-cluster-<集群名> 要是 DNS 标签。
	MaxClusterNameLength = 63 - len(clusterNamespacePrefix)
	// MaxWorkspaceNameLength 是企业空间名的上限（Workspace 的 CRD 校验）。
	MaxWorkspaceNameLength = 40
	// MaxProjectNameLength 是项目名的上限（Project 的 CRD 校验）。
	MaxProjectNameLength = 40
	// MaxGroupNameLength 是组名的上限（RFC 0001 §10.2“最长的组名约 200 字节”）；按上面的段长，最长的
	// 项目组是 158 字节。
	MaxGroupNameLength = 200
)

// Level 是角色的级别在名字里的写法（小写）。API 里的级别枚举是首字母大写的 Global、Cluster、Workspace、
// Project（RoleTemplate.spec.levels），两者一一对应。
type Level string

// 四个级别（RFC 0001 §10.1）。
const (
	LevelGlobal    Level = "global"
	LevelCluster   Level = "cluster"
	LevelWorkspace Level = "workspace"
	LevelProject   Level = "project"
)

// Valid 报告 l 是不是四个级别之一。
func (l Level) Valid() bool {
	switch l {
	case LevelGlobal, LevelCluster, LevelWorkspace, LevelProject:
		return true
	}
	return false
}

// --- 组名（RFC 0001 §10.2） ---

// Authenticated 是全部平台用户与平台服务账号都带的组。
const Authenticated = Prefix + "authenticated"

// GlobalGroup 返回平台级角色 role 的组：matr:global:<角色>。
func GlobalGroup(role string) string { return Prefix + "global:" + role }

// ClusterGroup 返回集群级角色的组：matr:cluster:<集群名>:<角色>。
func ClusterGroup(cluster, role string) string { return Prefix + "cluster:" + cluster + ":" + role }

// WorkspaceGroup 返回企业空间级角色的组：matr:workspace:<企业空间>:<角色>。
func WorkspaceGroup(workspace, role string) string {
	return Prefix + "workspace:" + workspace + ":" + role
}

// ProjectGroup 返回项目级角色的组：matr:project:<企业空间>:<项目>:<角色>。
func ProjectGroup(workspace, project, role string) string {
	return Prefix + "project:" + workspace + ":" + project + ":" + role
}

// Scope 是一个角色组表示的（作用域, 角色）。只有与 Level 对应的字段有值。
type Scope struct {
	Level     Level
	Cluster   string // LevelCluster
	Workspace string // LevelWorkspace、LevelProject
	Project   string // LevelProject
	Role      string
}

// Group 返回 s 对应的组名。
func (s Scope) Group() string {
	switch s.Level {
	case LevelGlobal:
		return GlobalGroup(s.Role)
	case LevelCluster:
		return ClusterGroup(s.Cluster, s.Role)
	case LevelWorkspace:
		return WorkspaceGroup(s.Workspace, s.Role)
	case LevelProject:
		return ProjectGroup(s.Workspace, s.Project, s.Role)
	}
	return ""
}

// Validate 检查 s 的级别与各段：级别用到的段都是长度合规的 DNS 标签，用不到的段为空。
func (s Scope) Validate() error {
	if err := ValidateRoleName(s.Role); err != nil {
		return err
	}
	var cluster, workspace, project bool // 该级别用到哪些段
	switch s.Level {
	case LevelGlobal:
	case LevelCluster:
		cluster = true
	case LevelWorkspace:
		workspace = true
	case LevelProject:
		workspace, project = true, true
	default:
		return fmt.Errorf("unknown level %q", s.Level)
	}
	if err := segment(s.Level, "cluster", s.Cluster, cluster, ValidateClusterName); err != nil {
		return err
	}
	if err := segment(s.Level, "workspace", s.Workspace, workspace, ValidateWorkspaceName); err != nil {
		return err
	}
	return segment(s.Level, "project", s.Project, project, ValidateProjectName)
}

// segment 校验级别 level 用到的段，用不到的段必须为空。
func segment(level Level, what, value string, used bool, validate func(string) error) error {
	if used {
		return validate(value)
	}
	if value != "" {
		return fmt.Errorf("level %s has no %s segment", level, what)
	}
	return nil
}

// ParseGroup 解析角色组名。只认四种角色组：matr:authenticated 与其他名字返回 false；段数不对、
// 有段不是合规的 DNS 标签时也返回 false。
func ParseGroup(group string) (Scope, bool) {
	rest, ok := strings.CutPrefix(group, Prefix)
	if !ok || len(group) > MaxGroupNameLength {
		return Scope{}, false
	}
	seg := strings.Split(rest, ":")
	var s Scope
	switch {
	case len(seg) == 2 && seg[0] == string(LevelGlobal):
		s = Scope{Level: LevelGlobal, Role: seg[1]}
	case len(seg) == 3 && seg[0] == string(LevelCluster):
		s = Scope{Level: LevelCluster, Cluster: seg[1], Role: seg[2]}
	case len(seg) == 3 && seg[0] == string(LevelWorkspace):
		s = Scope{Level: LevelWorkspace, Workspace: seg[1], Role: seg[2]}
	case len(seg) == 4 && seg[0] == string(LevelProject):
		s = Scope{Level: LevelProject, Workspace: seg[1], Project: seg[2], Role: seg[3]}
	default:
		return Scope{}, false
	}
	if s.Validate() != nil {
		return Scope{}, false
	}
	return s, true
}

// --- 成员集群上的编译产物（RFC 0001 §10.3；集成计划 K26） ---

// MemberRole 返回角色在成员集群上展平后的 ClusterRole：matr:role:<级别>:<角色>（tenant.roles，超出租户
// 上限的平台级、集群级角色在 system.admin）。
func MemberRole(level Level, role string) string {
	return Prefix + "role:" + string(level) + ":" + role
}

// MemberBinding 返回成员集群上把角色绑定到组的对象名：平台级、集群级是 ClusterRoleBinding
// matr:global:<角色>、matr:cluster:<角色>；企业空间级、项目级是每个环境命名空间里的 RoleBinding
// matr:workspace:<角色>、matr:project:<角色>。
func MemberBinding(level Level, role string) string {
	return Prefix + string(level) + ":" + role
}

// MemberAdminBinding 返回带 bindClusterAdmin 的平台级、集群级角色在完整档成员集群上绑定 cluster-admin 的
// ClusterRoleBinding：matr:admin:global:<角色>、matr:admin:cluster:<角色>（system.admin）。matr:global:<角色>
// 与 matr:cluster:<角色> 留给编译出的角色本身（K26）。
func MemberAdminBinding(level Level, role string) string {
	return Prefix + "admin:" + string(level) + ":" + role
}

// ClusterAdmin 是 Kubernetes 自带的集群管理员 ClusterRole。
const ClusterAdmin = "cluster-admin"

// --- hub 上的编译产物（tenancy 规格 §4、§6.4） ---

// HubRole 返回角色的 hub 规则编译成的 ClusterRole：matr:hub:role:<级别>:<角色>。前缀 matr:hub: 让单集群
// 模式下 hub 与成员两侧的同名对象不冲突（tenancy C2）。
func HubRole(level Level, role string) string {
	return Prefix + "hub:role:" + string(level) + ":" + role
}

// HubBinding 返回 hub 上把角色绑定到组的对象名 matr:hub:<级别>:<角色>：平台级是 ClusterRoleBinding；
// 集群级是 matr-cluster-<集群> 里的 RoleBinding；企业空间级在 matr-ws-<企业空间> 与该企业空间每个项目的
// matr-proj-<UID> 里；项目级在 matr-proj-<UID> 里。
func HubBinding(level Level, role string) string {
	return Prefix + "hub:" + string(level) + ":" + role
}

// HubScopeGrant 返回按（作用域对象, 角色）生成的授权名：matr:hub:<级别>:<对象>:<角色>。企业空间与集群是
// 同名的 ClusterRole 加 ClusterRoleBinding（规则带 resourceNames: [<对象>]，tenancy C8），项目是
// matr-ws-<企业空间> 里同名的 Role 加 RoleBinding（RFC 0001 §10.1）。level 只能是集群、企业空间、项目。
func HubScopeGrant(level Level, object, role string) string {
	return Prefix + "hub:" + string(level) + ":" + object + ":" + role
}

// --- impersonator 的组清单分片（RFC 0001 §10.3；集成计划 K25） ---

// Side 区分 hub 角色与成员角色的 impersonator，也是分片 ClusterRole 上 LabelImpersonatorGroups 的值。
type Side string

const (
	// SideMember 是成员角色（matr-system/matr-impersonator-<通道>），成员集群与 Hub 类型集群的成员路径。
	SideMember Side = "member"
	// SideHub 是 hub 角色（matr-platform/matr-hub-impersonator-<通道>），hub 的 /apis 路径。
	SideHub Side = "hub"
)

// Channel 是通道（RFC 0001 §3.2；与 internal/assertion 的通道取值相同，测试比对）。
type Channel string

// 两个通道。
const (
	ChannelConsole Channel = "console"
	ChannelMCP     Channel = "mcp"
)

// ShardPlatform 是平台级与集群级的组所在的分片。
const ShardPlatform = "platform"

// WorkspaceShard 返回企业空间 workspace 的第 n 个分片：n 为 0 时是 ws:<企业空间>，之后是
// ws:<企业空间>:<n>。ws: 前缀让名为 platform 的企业空间不与平台分片撞名（K25 对 RFC 0001 §10.3 示例的
// 唯一改动）。
func WorkspaceShard(workspace string, n int) string {
	if n == 0 {
		return "ws:" + workspace
	}
	return "ws:" + workspace + ":" + strconv.Itoa(n)
}

// GroupShard 返回“可模拟谁”组清单分片的 ClusterRole 名，同名的 ClusterRoleBinding 的主体是该侧该通道的
// impersonator：成员角色 matr:impersonator:<通道>:groups:<分片>，hub 角色
// matr:hub-impersonator:<通道>:groups:<分片>。预算（5,000 个名字）按通道分别计算。
func GroupShard(side Side, ch Channel, shard string) string {
	return impersonatorPrefix(side) + string(ch) + ":groups:" + shard
}

func impersonatorPrefix(side Side) string {
	if side == SideHub {
		return Prefix + "hub-impersonator:"
	}
	return Prefix + "impersonator:"
}

// --- impersonator 与平台身份（RFC 0001 §9.1；RFC 0002 §7.1、§13.2） ---

// ImpersonatorRoleKind 是 impersonator 的固定 ClusterRole 的用途段。
type ImpersonatorRoleKind string

const (
	// ImpersonatorIdentity 是“可模拟谁”里固定的部分：占位用户名与附加信息。
	ImpersonatorIdentity ImpersonatorRoleKind = "identity"
	// ImpersonatorCeiling 是“模拟时可做什么”的上限。
	ImpersonatorCeiling ImpersonatorRoleKind = "ceiling"
	// ImpersonatorEnvironment 是 Hub 类型集群上成员角色在环境命名空间里的上限（经 RoleBinding 授予）。
	ImpersonatorEnvironment ImpersonatorRoleKind = "environment"
	// ImpersonatorHubRead 是 Hub 类型集群上成员角色的全集群非敏感只读上限。
	ImpersonatorHubRead ImpersonatorRoleKind = "hub-read"
)

// ImpersonatorRole 返回 impersonator 的固定 ClusterRole：成员角色 matr:impersonator:<通道>:<用途>，hub 角色
// matr:hub-impersonator:<通道>:<用途>。
func ImpersonatorRole(side Side, ch Channel, kind ImpersonatorRoleKind) string {
	return impersonatorPrefix(side) + string(ch) + ":" + string(kind)
}

// ImpersonatorServiceAccount 返回 impersonator 的 ServiceAccount 名：hub 角色在平台命名空间里的
// matr-hub-impersonator-<通道>，成员角色在 matr-system 里的 matr-impersonator-<通道>。
func ImpersonatorServiceAccount(side Side, ch Channel) string {
	if side == SideHub {
		return "matr-hub-impersonator-" + string(ch)
	}
	return "matr-impersonator-" + string(ch)
}

// 平台身份的 ServiceAccount 名。前三个在平台命名空间；后四个在成员集群与 hub 的 matr-system（hub 上由
// matr-controller-manager 里的进程内 agent 使用）；matr-agent 另在每个 matr-cluster-<集群> 里有一个。
//
// ServiceAccountInstaller 是应用组件类内容的身份（RFC 0002 §7.1；集成计划 §12.2.3）：成员集群上绑定
// cluster-admin（完整档），hub 上只在 delivery.hubInstaller.enabled 时存在。它的名字字面量只许出现在
// 本包、internal/agent/component 与 internal/agent/install 里（hack/verify-agent-identities.sh），
// 别处（例如 hub 护栏放行它）引用这个常量。
const (
	ServiceAccountAPIServer         = "matr-apiserver"
	ServiceAccountControllerManager = "matr-controller-manager"
	ServiceAccountRBACCompiler      = "matr-rbac-compiler"
	ServiceAccountAgent             = "matr-agent"
	ServiceAccountApplierSystem     = "matr-applier-system"
	ServiceAccountApplierTenant     = "matr-applier-tenant"
	ServiceAccountInstaller         = "matr-installer"
)

// hub chart 里的固定 ClusterRole（impersonator 的见 ImpersonatorRole）。
const (
	RoleAgent                      = Prefix + "agent"
	RoleGatewayTokenAgent          = Prefix + "gateway-token:agent"
	RoleControllerManagerClusterNS = Prefix + "controller-manager:cluster-ns"
	RoleRBACCompiler               = Prefix + "rbac-compiler"
	RoleApplierSystemHub           = Prefix + "applier-system:hub"
	// RoleTenantCeiling 是租户上限的聚合 ClusterRole（RFC 0002 §7.1、附录 B.9）。
	RoleTenantCeiling = Prefix + "agent:tenant-ceiling"
	// RoleTenantCeilingBuiltin 是租户上限的内置部分，规则由 internal/rbac/ceiling.TenantCeilingRules 生成。
	RoleTenantCeilingBuiltin = RoleTenantCeiling + ":builtin"
	// RoleHubAuthenticated 是 hub 上全部平台用户（组 matr:authenticated）都有的只读角色目录，ClusterRole 与
	// ClusterRoleBinding 同名（tenancy 规格 §5）。
	RoleHubAuthenticated = Prefix + "hub:authenticated"
	// RoleHubSelfServiceTokens 授予签发个人访问令牌的权限点，ClusterRole 与 matr-identity 里同名的
	// RoleBinding（tenancy 规格 §5）。
	RoleHubSelfServiceTokens = Prefix + "hub:self-service-tokens"
)

// --- 命名空间（RFC 0001 §14；集成计划 §3.5） ---

const (
	// PlatformNamespace 是内核所在的平台命名空间（决定 H-5）。
	PlatformNamespace = "matr-platform"
	// SystemNamespace 是 agent 与成员角色身份所在的命名空间（成员集群与 hub 都有）。
	SystemNamespace = "matr-system"
	// IdentityNamespace 存放身份状态：本地用户的口令、AccessToken、撤销与授权记录。
	IdentityNamespace = "matr-identity"
	// KeysNamespace 存放网关的签名密钥。
	KeysNamespace         = "matr-keys"
	PKINamespace          = "matr-pki"
	PKIServerNamespace    = "matr-pki-server"
	PKIExtNamespace       = "matr-pki-ext"
	RegistrationNamespace = "matr-registration"
	GatewayCertsNamespace = "matr-gateway-certs"
)

const (
	clusterNamespacePrefix   = "matr-cluster-"
	capiNamespacePrefix      = "matr-capi-"
	workspaceNamespacePrefix = "matr-ws-"
	projectNamespacePrefix   = "matr-proj-"
)

// ClusterNamespace 返回平台 Cluster 在 hub 上的命名空间 matr-cluster-<集群名>。
func ClusterNamespace(cluster string) string { return clusterNamespacePrefix + cluster }

// CAPINamespace 返回自建集群的 Cluster API 对象所在的命名空间 matr-capi-<集群名>。
func CAPINamespace(cluster string) string { return capiNamespacePrefix + cluster }

// WorkspaceNamespace 返回企业空间在 hub 上的命名空间 matr-ws-<企业空间>。
func WorkspaceNamespace(workspace string) string { return workspaceNamespacePrefix + workspace }

// ProjectHubNamespace 返回项目在 hub 上的命名空间 matr-proj-<Project 的 UID>（RFC 0001 §10.1：用 UID，
// 企业空间名加项目名可能超长、可能拼出相同的串，UID 也不随同名重建而复用）。
func ProjectHubNamespace(projectUID string) string { return projectNamespacePrefix + projectUID }

// --- 下发来源（RFC 0002 §6.5；集成计划 K22） ---
//
// BundleDeployment 的名字与归属标签键见 api/delivery/v1alpha1。

// TenantWorkspaceOwner 返回企业空间分片下发的对象的归属标签值 tenant.ws.<企业空间 UID>：BD 名里用企业空间名，
// 归属标签用 UID，同名重建的企业空间不会接管旧对象（RFC 0002 附录 B.4）。其他来源的归属标签值就是 BD 名。
func TenantWorkspaceOwner(workspaceUID string) string { return "tenant.ws." + workspaceUID }

// AgentFieldManager 返回应用器以 server-side apply 写某个来源时用的字段管理者 matr-agent/<来源>；来源是
// 归属标签的值（system.*、tenant.roles、tenant.cluster 为 BD 名，企业空间分片为 TenantWorkspaceOwner）。
func AgentFieldManager(owner string) string { return "matr-agent/" + owner }

// --- 标签与注解 ---

const (
	// LabelCompiled 标出 RBAC 编译器在 hub 上写的对象，值为 CompiledHub。
	LabelCompiled = "iam.matrspace.com/compiled"
	CompiledHub   = "hub"

	// LabelImpersonatorGroups 标出组清单分片 ClusterRole，值为 Side（member 或 hub）。
	LabelImpersonatorGroups = "iam.matrspace.com/impersonator-groups"

	// LabelBuiltin 标出随版本发布的内置角色与模板，值为 "true"。
	LabelBuiltin = "iam.matrspace.com/builtin"

	// LabelTenantCeiling 是租户上限的聚合标签，值为 "true"（RFC 0002 附录 B.9）。
	LabelTenantCeiling = "agent.matrspace.com/tenant-ceiling"

	// LabelNamespaceOwner 是环境命名空间的归属标签，值为 NamespaceClaim 的 UID（RFC 0002 §6.5，K30）。
	LabelNamespaceOwner = "matrspace.com/owner"
	// LabelNamespaceState 为 NamespaceStateDisabled 时表示命名空间已从租户内容里移除、被停用。
	LabelNamespaceState    = "matrspace.com/state"
	NamespaceStateDisabled = "disabled"
	// AnnotationNamespaceDeletion 为 NamespaceDeletionRequested 时，租户应用器显式删除该命名空间（K28）。
	AnnotationNamespaceDeletion = "matrspace.com/deletion"
	NamespaceDeletionRequested  = "Requested"

	// LabelScope 标出 hub 上作用域命名空间（matr-ws-*、matr-proj-*、matr-cluster-*）的级别，值为
	// LevelWorkspace、LevelProject 或 LevelCluster。
	LabelScope = "tenant.matrspace.com/scope"

	// AnnotationMCPPolicy 记在 system.impersonation 上，值为 MCPPolicyRef 的结果（K37）。
	AnnotationMCPPolicy = "iam.matrspace.com/mcp-policy"
	// AnnotationOwnerClaim 记在 Hub 类型集群的 system.impersonation 里每个 RoleBinding
	// matr:impersonator:console:environment 上，值是该环境命名空间的 NamespaceClaim UID，即命名空间的
	// LabelNamespaceOwner 应有的值。system.impersonation 由系统类应用器应用、不经租户同步器的归属规则，应用器
	// 要在活的命名空间归属等于它时才建或更新这条绑定（RFC 0002 §13.3 ③：成员角色 impersonator 的全部写只能
	// 落在平台拥有的环境命名空间里）。编译器与系统类渲染器都写它。
	AnnotationOwnerClaim = "matrspace.com/owner-claim"
)

// authorizedClusterLabelPrefix 见 AuthorizedClusterLabel。
const authorizedClusterLabelPrefix = "clusters.tenant.matrspace.com/"

// AuthorizedClusterLabel 返回 matr-ws-<企业空间> 上表示“已授权集群 cluster”的标签键
// clusters.tenant.matrspace.com/<集群名>，值为集群 UID（RFC 0001 §10.5 第 3 条：键用名字，便于准入策略查找）。
func AuthorizedClusterLabel(cluster string) string { return authorizedClusterLabelPrefix + cluster }

// MCPPolicyRef 返回 AnnotationMCPPolicy 的值 <策略名>@<generation>。
func MCPPolicyRef(policy string, generation int64) string {
	return policy + "@" + strconv.FormatInt(generation, 10)
}

// --- 校验 ---

// ValidateRoleName 检查角色名是 DNS 标签。
func ValidateRoleName(s string) error { return validateLabel("role", s, MaxRoleNameLength) }

// ValidateClusterName 检查平台 Cluster 名是 DNS 标签且不超过 MaxClusterNameLength。
func ValidateClusterName(s string) error { return validateLabel("cluster", s, MaxClusterNameLength) }

// ValidateWorkspaceName 检查企业空间名是 DNS 标签且不超过 MaxWorkspaceNameLength。
func ValidateWorkspaceName(s string) error {
	return validateLabel("workspace", s, MaxWorkspaceNameLength)
}

// ValidateProjectName 检查项目名是 DNS 标签且不超过 MaxProjectNameLength。
func ValidateProjectName(s string) error { return validateLabel("project", s, MaxProjectNameLength) }

func validateLabel(what, s string, maxLen int) error {
	if len(s) == 0 || len(s) > maxLen {
		return fmt.Errorf("%s name %q must be 1-%d characters", what, s, maxLen)
	}
	if !isDNSLabel(s) {
		return fmt.Errorf("%s name %q must be a DNS label (lowercase alphanumerics and '-', starting and ending with an alphanumeric)", what, s)
	}
	return nil
}

// isDNSLabel 按 RFC 1123 标签的字符规则检查 s（长度另查）。
func isDNSLabel(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(s)-1:
		default:
			return false
		}
	}
	return s != ""
}
