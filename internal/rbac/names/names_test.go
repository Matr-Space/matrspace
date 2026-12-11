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

package names

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/validate/content"
	"k8s.io/apimachinery/pkg/util/validation"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	tenantcontroller "matrspace.com/matrspace/internal/controllers/tenant"
)

// 各段取上限长度的名字，用来检查拼出的名字仍在各自的限制之内。
var (
	maxRole      = strings.Repeat("r", MaxRoleNameLength)
	maxCluster   = strings.Repeat("c", MaxClusterNameLength)
	maxWorkspace = strings.Repeat("w", MaxWorkspaceNameLength)
	maxProject   = strings.Repeat("p", MaxProjectNameLength)
	// Kubernetes 的 UID 是 36 个字符的 UUID。
	sampleUID = "0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
)

func TestBuilders(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{Authenticated, "matr:authenticated"},
		{GlobalGroup("platform-admin"), "matr:global:platform-admin"},
		{ClusterGroup("prod", "admin"), "matr:cluster:prod:admin"},
		{WorkspaceGroup("shop", "viewer"), "matr:workspace:shop:viewer"},
		{ProjectGroup("shop", "storefront", "developer"), "matr:project:shop:storefront:developer"},

		{MemberRole(LevelGlobal, "platform-viewer"), "matr:role:global:platform-viewer"},
		{MemberRole(LevelProject, "developer"), "matr:role:project:developer"},
		{MemberBinding(LevelGlobal, "platform-viewer"), "matr:global:platform-viewer"},
		{MemberBinding(LevelCluster, "viewer"), "matr:cluster:viewer"},
		{MemberBinding(LevelWorkspace, "admin"), "matr:workspace:admin"},
		{MemberBinding(LevelProject, "developer"), "matr:project:developer"},
		{MemberAdminBinding(LevelGlobal, "platform-admin"), "matr:admin:global:platform-admin"},
		{MemberAdminBinding(LevelCluster, "admin"), "matr:admin:cluster:admin"},

		{HubRole(LevelWorkspace, "admin"), "matr:hub:role:workspace:admin"},
		{HubBinding(LevelGlobal, "platform-admin"), "matr:hub:global:platform-admin"},
		{HubBinding(LevelCluster, "admin"), "matr:hub:cluster:admin"},
		{HubBinding(LevelProject, "viewer"), "matr:hub:project:viewer"},
		{HubScopeGrant(LevelWorkspace, "shop", "admin"), "matr:hub:workspace:shop:admin"},
		{HubScopeGrant(LevelCluster, "prod", "viewer"), "matr:hub:cluster:prod:viewer"},
		{HubScopeGrant(LevelProject, "storefront", "admin"), "matr:hub:project:storefront:admin"},

		{GroupShard(SideMember, ChannelConsole, ShardPlatform), "matr:impersonator:console:groups:platform"},
		{GroupShard(SideMember, ChannelMCP, WorkspaceShard("shop", 0)), "matr:impersonator:mcp:groups:ws:shop"},
		{GroupShard(SideHub, ChannelConsole, WorkspaceShard("shop", 2)), "matr:hub-impersonator:console:groups:ws:shop:2"},
		{GroupShard(SideHub, ChannelMCP, ShardPlatform), "matr:hub-impersonator:mcp:groups:platform"},

		{ImpersonatorRole(SideHub, ChannelConsole, ImpersonatorIdentity), "matr:hub-impersonator:console:identity"},
		{ImpersonatorRole(SideHub, ChannelMCP, ImpersonatorCeiling), "matr:hub-impersonator:mcp:ceiling"},
		{ImpersonatorRole(SideMember, ChannelConsole, ImpersonatorEnvironment), "matr:impersonator:console:environment"},
		{ImpersonatorRole(SideMember, ChannelConsole, ImpersonatorHubRead), "matr:impersonator:console:hub-read"},
		{ImpersonatorServiceAccount(SideHub, ChannelConsole), "matr-hub-impersonator-console"},
		{ImpersonatorServiceAccount(SideMember, ChannelMCP), "matr-impersonator-mcp"},
		{RoleTenantCeiling, "matr:agent:tenant-ceiling"},
		{RoleTenantCeilingBuiltin, "matr:agent:tenant-ceiling:builtin"},

		{ClusterNamespace("prod"), "matr-cluster-prod"},
		{CAPINamespace("prod"), "matr-capi-prod"},
		{WorkspaceNamespace("shop"), "matr-ws-shop"},
		{ProjectHubNamespace(sampleUID), "matr-proj-" + sampleUID},

		{TenantWorkspaceOwner(sampleUID), "tenant.ws." + sampleUID},
		{AgentFieldManager(deliveryv1alpha1.SystemImpersonation), "matr-agent/system.impersonation"},
		{AgentFieldManager(TenantWorkspaceOwner(sampleUID)), "matr-agent/tenant.ws." + sampleUID},
		{AuthorizedClusterLabel("prod"), "clusters.tenant.matrspace.com/prod"},
		{MCPPolicyRef("default", 3), "default@3"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestParseGroupRoundTrip(t *testing.T) {
	for _, s := range []Scope{
		{Level: LevelGlobal, Role: "platform-admin"},
		{Level: LevelCluster, Cluster: "prod-1", Role: "admin"},
		{Level: LevelWorkspace, Workspace: "shop", Role: "viewer"},
		{Level: LevelProject, Workspace: "shop", Project: "storefront", Role: "developer"},
		{Level: LevelGlobal, Role: maxRole},
		{Level: LevelCluster, Cluster: maxCluster, Role: maxRole},
		{Level: LevelWorkspace, Workspace: maxWorkspace, Role: maxRole},
		{Level: LevelProject, Workspace: maxWorkspace, Project: maxProject, Role: maxRole},
		// 与平台分片、级别同名的段也照常解析：各段的位置决定含义。
		{Level: LevelWorkspace, Workspace: "platform", Role: "global"},
		{Level: LevelProject, Workspace: "project", Project: "workspace", Role: "cluster"},
	} {
		g := s.Group()
		if err := s.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", s, err)
		}
		got, ok := ParseGroup(g)
		if !ok || got != s {
			t.Errorf("ParseGroup(%q) = %+v, %v; want %+v", g, got, ok, s)
		}
		if len(g) > MaxGroupNameLength {
			t.Errorf("group %q is %d bytes, over %d", g, len(g), MaxGroupNameLength)
		}
	}
}

func TestParseGroupRejects(t *testing.T) {
	for _, g := range []string{
		"",
		Authenticated,
		"matr:",
		"matr:global:",
		"matr:global:a:b",
		"matr:cluster:c",
		"matr:cluster:c:r:x",
		"matr:workspace:w",
		"matr:project:w:p",
		"matr:project:w:p:r:x",
		"matr:other:r",
		"other:global:r",
		"matr:Global:r",
		"matr:global:Admin",
		"matr:global:-admin",
		"matr:global:admin-",
		"matr:global:a_b",
		"matr:global:a.b",
		"matr:global:" + maxRole + "r",
		"matr:cluster:" + maxCluster + "c:r",
		"matr:workspace:" + maxWorkspace + "w:r",
		"matr:project:w:" + maxProject + "p:r",
		"matr:project:" + maxWorkspace + "w:p:r",
		// 断言的受众与组同前缀，但段数不同，不会被当成集群组。
		assertion.Audience("0123456789ab"),
	} {
		if s, ok := ParseGroup(g); ok {
			t.Errorf("ParseGroup(%q) = %+v, want rejection", g, s)
		}
	}
}

func TestScopeValidateRejectsStraySegments(t *testing.T) {
	for _, s := range []Scope{
		{Level: LevelGlobal, Cluster: "c", Role: "r"},
		{Level: LevelCluster, Role: "r"},
		{Level: LevelCluster, Cluster: "c", Workspace: "w", Role: "r"},
		{Level: LevelWorkspace, Workspace: "w", Project: "p", Role: "r"},
		{Level: LevelProject, Project: "p", Role: "r"},
		{Level: "tenant", Role: "r"},
		{Level: LevelGlobal},
	} {
		if err := s.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want error", s)
		}
	}
}

// TestDNSLabelMatchesKubernetes 用 Kubernetes 自己的 DNS 标签规则核对本包的实现（本包只依赖标准库）。
func TestDNSLabelMatchesKubernetes(t *testing.T) {
	samples := []string{"", "a", "0", "-", "a-", "-a", "a-b", "a--b", "A", "a.b", "a_b", "a:b", "ab9", "9ab", "é"}
	rng := rand.New(rand.NewPCG(1, 2))
	const alphabet = "abz09-.:A_"
	for range 2000 {
		b := make([]byte, 1+rng.IntN(6))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		samples = append(samples, string(b))
	}
	for _, s := range samples {
		want := len(validation.IsDNS1123Label(s)) == 0
		if got := ValidateRoleName(s) == nil; got != want {
			t.Errorf("ValidateRoleName(%q) ok = %v, Kubernetes says %v", s, got, want)
		}
	}
	for _, tc := range []struct {
		validate func(string) error
		max      int
	}{
		{ValidateRoleName, MaxRoleNameLength},
		{ValidateClusterName, MaxClusterNameLength},
		{ValidateWorkspaceName, MaxWorkspaceNameLength},
		{ValidateProjectName, MaxProjectNameLength},
	} {
		if err := tc.validate(strings.Repeat("a", tc.max)); err != nil {
			t.Errorf("%d characters rejected: %v", tc.max, err)
		}
		if tc.validate(strings.Repeat("a", tc.max+1)) == nil {
			t.Errorf("%d characters accepted", tc.max+1)
		}
	}
}

// TestObjectNamesFitKubernetesLimits 用各段取上限的名字拼出全部对象名，按 Kubernetes 对各类名字的规则
// 检查：RBAC 对象名是合法的路径段，命名空间名是 DNS 标签，BundleDeployment 名是 DNS 子域名，标签键与值、
// 字段管理者都在各自的长度之内。
func TestObjectNamesFitKubernetesLimits(t *testing.T) {
	var rbacNames []string
	for _, l := range []Level{LevelGlobal, LevelCluster, LevelWorkspace, LevelProject} {
		rbacNames = append(rbacNames,
			MemberRole(l, maxRole), MemberBinding(l, maxRole), HubRole(l, maxRole), HubBinding(l, maxRole))
	}
	rbacNames = append(rbacNames,
		MemberAdminBinding(LevelGlobal, maxRole), MemberAdminBinding(LevelCluster, maxRole),
		HubScopeGrant(LevelCluster, maxCluster, maxRole),
		HubScopeGrant(LevelWorkspace, maxWorkspace, maxRole),
		HubScopeGrant(LevelProject, maxProject, maxRole),
	)
	for _, side := range []Side{SideMember, SideHub} {
		for _, ch := range []Channel{ChannelConsole, ChannelMCP} {
			rbacNames = append(rbacNames,
				GroupShard(side, ch, ShardPlatform),
				GroupShard(side, ch, WorkspaceShard(maxWorkspace, 0)),
				GroupShard(side, ch, WorkspaceShard(maxWorkspace, 999)))
			for _, k := range []ImpersonatorRoleKind{ImpersonatorIdentity, ImpersonatorCeiling, ImpersonatorEnvironment, ImpersonatorHubRead} {
				rbacNames = append(rbacNames, ImpersonatorRole(side, ch, k))
			}
			sa := ImpersonatorServiceAccount(side, ch)
			if errs := validation.IsDNS1123Subdomain(sa); len(errs) > 0 {
				t.Errorf("service account %q: %v", sa, errs)
			}
		}
	}
	rbacNames = append(rbacNames, RoleAgent, RoleGatewayTokenAgent, RoleControllerManagerClusterNS,
		RoleRBACCompiler, RoleApplierSystemHub, RoleTenantCeiling, RoleTenantCeilingBuiltin, RoleHubAuthenticated,
		RoleHubSelfServiceTokens)
	for _, n := range rbacNames {
		if errs := content.IsPathSegmentName(n); len(errs) > 0 || len(n) > validation.DNS1123SubdomainMaxLength {
			t.Errorf("RBAC object name %q (%d bytes): %v", n, len(n), errs)
		}
		if !strings.HasPrefix(n, Prefix) {
			t.Errorf("RBAC object name %q lacks prefix %q", n, Prefix)
		}
	}

	for _, ns := range []string{
		PlatformNamespace, SystemNamespace, IdentityNamespace, KeysNamespace, PKINamespace, PKIServerNamespace,
		PKIExtNamespace, RegistrationNamespace, GatewayCertsNamespace,
		ClusterNamespace(maxCluster), CAPINamespace(maxCluster), WorkspaceNamespace(maxWorkspace),
		ProjectHubNamespace(sampleUID),
	} {
		if errs := validation.IsDNS1123Label(ns); len(errs) > 0 {
			t.Errorf("namespace %q: %v", ns, errs)
		}
	}
	for _, sa := range []string{ServiceAccountAPIServer, ServiceAccountControllerManager, ServiceAccountRBACCompiler,
		ServiceAccountAgent, ServiceAccountApplierSystem, ServiceAccountApplierTenant} {
		if errs := validation.IsDNS1123Subdomain(sa); len(errs) > 0 {
			t.Errorf("service account %q: %v", sa, errs)
		}
	}

	// 归属标签的值：BD 名（api/delivery/v1alpha1）与企业空间 UID。字段管理者的上限是 128 字节（apiserver 的
	// 校验）。
	owners := []string{TenantWorkspaceOwner(sampleUID), deliveryv1alpha1.SystemRegistration,
		deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.SystemAdmin, deliveryv1alpha1.SystemGuards,
		deliveryv1alpha1.SystemAbout, deliveryv1alpha1.TenantRoles, deliveryv1alpha1.TenantCluster}
	for _, v := range owners {
		if errs := validation.IsValidLabelValue(v); len(errs) > 0 {
			t.Errorf("owner label value %q: %v", v, errs)
		}
		if fm := AgentFieldManager(v); len(fm) > 128 {
			t.Errorf("field manager %q is %d bytes, over 128", fm, len(fm))
		}
	}
	for _, v := range []string{CompiledHub, string(SideMember), string(SideHub), NamespaceStateDisabled,
		NamespaceDeletionRequested, string(LevelWorkspace), string(LevelProject), string(LevelCluster)} {
		if errs := validation.IsValidLabelValue(v); len(errs) > 0 {
			t.Errorf("label value %q: %v", v, errs)
		}
	}
	for _, k := range []string{LabelCompiled, LabelImpersonatorGroups, LabelBuiltin, LabelTenantCeiling,
		LabelNamespaceOwner, LabelNamespaceState, AnnotationNamespaceDeletion, LabelScope,
		AnnotationMCPPolicy, AuthorizedClusterLabel(maxCluster)} {
		if errs := validation.IsQualifiedName(k); len(errs) > 0 {
			t.Errorf("label or annotation key %q: %v", k, errs)
		}
	}
}

// TestNoCollisions 检查同一类对象的名字两两不同，包括用与级别、分片同名的企业空间与角色构造的边角情况。
func TestNoCollisions(t *testing.T) {
	roles := []string{"admin", "viewer", "role", "platform", "global", "groups", "ws"}
	objects := []string{"platform", "groups", "ws", "role", "console", "1"}
	levels := []Level{LevelGlobal, LevelCluster, LevelWorkspace, LevelProject}
	impersonatorKinds := []ImpersonatorRoleKind{ImpersonatorIdentity, ImpersonatorCeiling, ImpersonatorEnvironment, ImpersonatorHubRead}

	// seen[类别][名字] = 产生它的调用。
	seen := map[string]map[string]string{}
	add := func(kind, name string, call string, args ...any) {
		what := fmt.Sprintf(call, args...)
		if seen[kind] == nil {
			seen[kind] = map[string]string{}
		}
		if prev, dup := seen[kind][name]; dup {
			t.Errorf("%s name %q produced by both %s and %s", kind, name, prev, what)
		}
		seen[kind][name] = what
	}

	for _, r := range roles {
		for _, l := range levels {
			add("member ClusterRole", MemberRole(l, r), "MemberRole(%s, %s)", l, r)
			add("hub ClusterRole", HubRole(l, r), "HubRole(%s, %s)", l, r)
			if l == LevelGlobal || l == LevelCluster {
				add("member ClusterRoleBinding", MemberBinding(l, r), "MemberBinding(%s, %s)", l, r)
				add("member ClusterRoleBinding", MemberAdminBinding(l, r), "MemberAdminBinding(%s, %s)", l, r)
			} else {
				add("member RoleBinding", MemberBinding(l, r), "MemberBinding(%s, %s)", l, r)
			}
		}
		for _, o := range objects {
			for _, l := range []Level{LevelCluster, LevelWorkspace} {
				add("hub ClusterRole", HubScopeGrant(l, o, r), "HubScopeGrant(%s, %s, %s)", l, o, r)
			}
		}
	}
	for _, side := range []Side{SideMember, SideHub} {
		kind := "member ClusterRole"
		if side == SideHub {
			kind = "hub ClusterRole"
		}
		for _, ch := range []Channel{ChannelConsole, ChannelMCP} {
			add(kind, GroupShard(side, ch, ShardPlatform), "GroupShard(%s, %s, platform)", side, ch)
			for _, o := range objects {
				for n := range 3 {
					add(kind, GroupShard(side, ch, WorkspaceShard(o, n)), "GroupShard(%s, %s, WorkspaceShard(%s, %d))", side, ch, o, n)
				}
			}
			for _, k := range impersonatorKinds {
				add(kind, ImpersonatorRole(side, ch, k), "ImpersonatorRole(%s, %s, %s)", side, ch, k)
			}
		}
	}
	for _, n := range []string{RoleAgent, RoleGatewayTokenAgent, RoleControllerManagerClusterNS, RoleRBACCompiler,
		RoleApplierSystemHub, RoleTenantCeiling, RoleTenantCeilingBuiltin, RoleHubAuthenticated, RoleHubSelfServiceTokens} {
		add("hub ClusterRole", n, "fixed %s", n)
	}
	// hub 的固定 ClusterRoleBinding 与编译出的平台级绑定也不撞名。
	for _, r := range roles {
		add("hub ClusterRoleBinding", HubBinding(LevelGlobal, r), "HubBinding(global, %s)", r)
		for _, o := range objects {
			add("hub ClusterRoleBinding", HubScopeGrant(LevelWorkspace, o, r), "HubScopeGrant(workspace, %s, %s)", o, r)
			add("hub ClusterRoleBinding", HubScopeGrant(LevelCluster, o, r), "HubScopeGrant(cluster, %s, %s)", o, r)
		}
	}
	add("hub ClusterRoleBinding", RoleHubAuthenticated, "RoleHubAuthenticated")
	add("member ClusterRole", RoleTenantCeiling, "RoleTenantCeiling")
	add("member ClusterRole", RoleTenantCeilingBuiltin, "RoleTenantCeilingBuiltin")
	add("member ClusterRole", ClusterAdmin, "ClusterAdmin")

	if WorkspaceShard("platform", 0) == ShardPlatform {
		t.Error("workspace named platform collides with the platform shard")
	}
}

// TestConsistentWithExistingConstants 核对仓库里其他地方已有的同一批名字，免得两处各改各的。
func TestConsistentWithExistingConstants(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{Prefix, assertion.Prefix},
		{string(ChannelConsole), string(assertion.ChannelConsole)},
		{string(ChannelMCP), string(assertion.ChannelMCP)},
		{GlobalGroup("platform-admin"), iamv1alpha1.GlobalRoleGroup("platform-admin")},
		{IdentityNamespace, iamv1alpha1.IdentityNamespace},
		{WorkspaceNamespace("shop"), tenantv1alpha1.WorkspaceNamespacePrefix + "shop"},
		{ClusterNamespace("prod"), clusterv1alpha1.NamespacePrefix + "prod"},
		{strconv.Itoa(MaxClusterNameLength), strconv.Itoa(clusterv1alpha1.MaxClusterNameLength)},
		{ServiceAccountAgent, clusterv1alpha1.AgentServiceAccount},
		// 企业空间分片的归属标签值与 BD 名同前缀，只是名字换成 UID。
		{TenantWorkspaceOwner("x"), deliveryv1alpha1.TenantWorkspacePrefix + "x"},
		{ImpersonatorRole(SideMember, ChannelConsole, ImpersonatorEnvironment), tenantcontroller.ImpersonatorEnvironmentRole},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

// TestChartUsesTheseNames 检查 hub chart 里 impersonator 的对象名与本包一致（chart 是 Helm 模板，这里只查
// 名字出现在模板文本里）。
func TestChartUsesTheseNames(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "charts", "matrspace", "templates", "impersonation.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, n := range []string{
		ImpersonatorRole(SideHub, ChannelConsole, ImpersonatorIdentity),
		ImpersonatorRole(SideHub, ChannelConsole, ImpersonatorCeiling),
		ImpersonatorRole(SideMember, ChannelConsole, ImpersonatorIdentity),
		ImpersonatorRole(SideMember, ChannelConsole, ImpersonatorHubRead),
		ImpersonatorRole(SideMember, ChannelConsole, ImpersonatorEnvironment),
		ImpersonatorServiceAccount(SideHub, ChannelConsole),
		ImpersonatorServiceAccount(SideMember, ChannelConsole),
	} {
		if !strings.Contains(text, n) {
			t.Errorf("charts/matrspace/templates/impersonation.yaml does not mention %q", n)
		}
	}
}
