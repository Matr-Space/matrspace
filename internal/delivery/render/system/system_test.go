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

package system

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/content"
	"matrspace.com/matrspace/internal/delivery/render/tenant"
	"matrspace.com/matrspace/internal/rbac/builtin"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func cluster(name string, typ clusterv1alpha1.ClusterType) *clusterv1alpha1.Cluster {
	return &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: clusterv1alpha1.ClusterSpec{Type: typ}}
}

func toU(t testing.TB, o runtime.Object, apiVersion, kind string) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: m}
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	return u
}

func group(n string) rbacv1.Subject {
	return rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: n}
}

// mcpCeiling 是内核默认策略在成员集群上编出的上限的一个缩短版（MCP 规格 15.2、15.3 的形状）。
func mcpCeiling() []rbacv1.PolicyRule {
	read := ceiling.ImpersonateOn("get", "list", "watch")
	return []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"configmaps", "events", "namespaces", "nodes", "pods", "pods/log", "services"}, Verbs: read},
		{APIGroups: []string{"apps"}, Resources: []string{"daemonsets", "deployments", "replicasets", "statefulsets"}, Verbs: read},
		{NonResourceURLs: []string{"/api", "/api/*", "/apis", "/apis/*", "/openapi", "/openapi/*", "/version"}, Verbs: ceiling.ImpersonateOn("get")},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"selfsubjectreviews"}, Verbs: ceiling.ImpersonateOn("create")},
		{APIGroups: []string{"authorization.k8s.io"}, Resources: []string{"selfsubjectaccessreviews", "selfsubjectrulesreviews"}, Verbs: ceiling.ImpersonateOn("create")},
	}
}

// fixtureInput 是多集群规格 MC-09 的“内置渲染器”留作的测试夹具（K-23）：按内置角色目录为集群拼一份租户
// 渲染结果，只取系统渲染器用到的部分。完整档的 platform-admin 带 bindClusterAdmin，进 system.admin。
func fixtureInput(t testing.TB, p tenant.Profile) Input {
	t.Helper()
	c, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Profile: p}
	if p == tenant.ProfileHub {
		in.Cluster = cluster("host", clusterv1alpha1.ClusterTypeHub)
	} else {
		in.Cluster = cluster("prod", clusterv1alpha1.ClusterTypeManaged)
		in.MCPCeiling = mcpCeiling()
		in.ReservedNamespaces = ReservedNamespaces{Names: []string{"monitoring"}, Prefixes: []string{"cilium"}}
	}
	platform := []string{names.Authenticated}
	for _, r := range c.Roles {
		level := r.Kind.Level().Name()
		if level == names.LevelGlobal {
			platform = append(platform, names.GlobalGroup(r.Name))
		}
		if level == names.LevelCluster {
			platform = append(platform, names.ClusterGroup(in.Cluster.Name, r.Name))
		}
		if !r.Spec.BindClusterAdmin || tenant.PlaceClusterAdmin(level, p).Destination != tenant.DestinationSystemAdmin {
			continue
		}
		subject := names.GlobalGroup(r.Name)
		if level == names.LevelCluster {
			subject = names.ClusterGroup(in.Cluster.Name, r.Name)
		}
		in.Tenant.AdminObjects = append(in.Tenant.AdminObjects, toU(t, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: names.MemberAdminBinding(level, r.Name)},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.ClusterAdmin},
			Subjects:   []rbacv1.Subject{group(subject)},
		}, "rbac.authorization.k8s.io/v1", "ClusterRoleBinding"))
	}
	in.Tenant.ImpersonationGroups = map[string][]string{
		names.ShardPlatform:             platform,
		names.WorkspaceShard("shop", 0): {names.WorkspaceGroup("shop", "admin"), names.ProjectGroup("shop", "web", "developer")},
	}
	if p == tenant.ProfileHub {
		in.Tenant.HubEnvironmentNamespaces = []string{"shop-web-prod", "shop-web-dev"}
		// 环境命名空间在企业空间分片里，带声明的 UID（系统类渲染器只取命名空间与它的归属）。
		shard := tenant.WorkspaceShard{Workspace: "shop", WorkspaceUID: "uid-ws-shop"}
		for _, ns := range in.Tenant.HubEnvironmentNamespaces {
			shard.Objects = append(shard.Objects, toU(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns,
				Labels: map[string]string{names.LabelNamespaceOwner: "uid-claim-" + ns}}}, "v1", "Namespace"))
		}
		in.Tenant.Workspaces = []tenant.WorkspaceShard{shard}
	}
	return in
}

// goldenYAML 把渲染结果写成按 BundleDeployment 分节的 YAML：每节的对象按规范化的顺序、去掉服务端字段，
// 即 agent 解码后看到的内容。
func goldenYAML(t testing.TB, out map[string][]*unstructured.Unstructured) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, bd := range slices.Sorted(func(yield func(string) bool) {
		for k := range out {
			if !yield(k) {
				return
			}
		}
	}) {
		enc, err := content.Encode(out[bd])
		if err != nil {
			t.Fatalf("%s: %v", bd, err)
		}
		objs, err := content.Decode(enc.Source(), func(name string) ([]byte, error) {
			for _, p := range enc.Parts {
				if p.Name == name {
					return p.Data, nil
				}
			}
			return nil, errors.New("missing part")
		})
		if err != nil {
			t.Fatal(err)
		}
		buf.WriteString("# ---- " + bd + " (" + enc.Digest + ")\n")
		if len(objs) == 0 {
			buf.WriteString("# (no objects)\n")
		}
		for _, o := range objs {
			b, err := yaml.Marshal(o.Object)
			if err != nil {
				t.Fatal(err)
			}
			buf.WriteString("---\n")
			buf.Write(b)
		}
	}
	return buf.Bytes()
}

// hubChartSection 是 Hub 档黄金文件里 hub chart 护栏一节的节名（agent 的 envtest 按它取 hub 的护栏 1）。
const hubChartSection = "hub chart: " + GuardTenantNamespaces

// hubChartYAML 把 hub chart 静态安装、由本包定义的护栏（HubTenantNamespacesGuard）写成一节，附在 Hub 档的黄金
// 文件末尾。它们不是 BundleDeployment 的内容，节名标明来源；保留命名空间的追加名单与完整档的夹具相同（chart 的
// 默认值带 cilium 前缀，tenancy 13.3）。agent 的包不能引用本包（决定 XK16），它们的 envtest 从这一节取 hub 的
// 护栏 1。
func hubChartYAML(t testing.TB) []byte {
	t.Helper()
	objs, err := HubTenantNamespacesGuard(ReservedNamespaces{Names: []string{"monitoring"}, Prefixes: []string{"cilium"}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("# ---- " + hubChartSection + " (installed statically by the hub chart, K-27; not delivered)\n")
	for _, o := range objs {
		b, err := yaml.Marshal(o.Object)
		if err != nil {
			t.Fatal(err)
		}
		buf.WriteString("---\n")
		buf.Write(b)
	}
	return buf.Bytes()
}

// TestRenderGolden 比对两种档位的渲染结果与 testdata/ 下的黄金文件（Hub 档另附 hub chart 的护栏 1，见
// hubChartYAML）。改了渲染器之后用 go test ./internal/delivery/render/system/ -run TestRenderGolden -update 重写，
// 并逐行看 diff。
func TestRenderGolden(t *testing.T) {
	for _, p := range []tenant.Profile{tenant.ProfileFull, tenant.ProfileHub} {
		t.Run(string(p), func(t *testing.T) {
			out, err := Render(fixtureInput(t, p))
			if err != nil {
				t.Fatal(err)
			}
			got := goldenYAML(t, out)
			if p == tenant.ProfileHub {
				got = append(got, hubChartYAML(t)...)
			}
			path := filepath.Join("testdata", strings.ToLower(string(p))+".golden.yaml")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s differs from the rendered output; rerun with -update and review the diff", path)
			}
		})
	}
}

func TestRenderKeysAndLabels(t *testing.T) {
	for p, want := range map[tenant.Profile][]string{
		tenant.ProfileFull: {deliveryv1alpha1.SystemAbout, deliveryv1alpha1.SystemAdmin, deliveryv1alpha1.SystemGuards,
			deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.SystemRegistration},
		tenant.ProfileHub: {deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.SystemRegistration},
	} {
		out, err := Render(fixtureInput(t, p))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for bd, objs := range out {
			got = append(got, bd)
			for _, o := range objs {
				l := o.GetLabels()
				if l[deliveryv1alpha1.LabelOwner] != bd || l[LabelManagedBy] != ManagedBy {
					t.Errorf("%s: %s %s labels %v", bd, o.GetKind(), o.GetName(), l)
				}
			}
			if Priority(bd) == 0 {
				t.Errorf("%s has no priority", bd)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: bundle deployments %v, want %v", p, got, want)
		}
		if len(out[deliveryv1alpha1.SystemRegistration]) != 0 {
			t.Errorf("%s: system.registration carries no objects", p)
		}
	}
	if !slices.Equal(Names(), []string{deliveryv1alpha1.SystemAbout, deliveryv1alpha1.SystemAdmin, deliveryv1alpha1.SystemGuards,
		deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.SystemRegistration}) {
		t.Errorf("Names() = %v", Names())
	}
	if Priority(deliveryv1alpha1.SystemGuards) <= Priority(deliveryv1alpha1.SystemImpersonation) {
		t.Error("guards must be applied before the impersonation rules")
	}
}

// ruleSet 取出 system.impersonation 里各 ClusterRole 的规则。
func ruleSet(t testing.TB, objs []*unstructured.Unstructured) map[string]*rbacv1.ClusterRole {
	t.Helper()
	out := map[string]*rbacv1.ClusterRole{}
	for _, o := range objs {
		if o.GetKind() != "ClusterRole" {
			continue
		}
		var cr rbacv1.ClusterRole
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &cr); err != nil {
			t.Fatal(err)
		}
		out[cr.Name] = &cr
	}
	return out
}

// TestImpersonationRules 检查 system.impersonation 的不变量（RFC 0001 §9.2）：没有动词通配与旧的 impersonate；
// “可模拟谁”只用 impersonate:user-info，用户只有 matr:proxy，通道钉死；“模拟时可做什么”只用 impersonate-on；
// 每个组清单分片都有 resourceNames（为空就是全部组）；每个 ClusterRole 都有同名绑定，主体是该通道的成员角色。
func TestImpersonationRules(t *testing.T) {
	for _, p := range []tenant.Profile{tenant.ProfileFull, tenant.ProfileHub} {
		out, err := Render(fixtureInput(t, p))
		if err != nil {
			t.Fatal(err)
		}
		objs := out[deliveryv1alpha1.SystemImpersonation]
		roles := ruleSet(t, objs)
		bindings := map[string]*rbacv1.ClusterRoleBinding{}
		for _, o := range objs {
			if o.GetKind() == "ClusterRoleBinding" {
				var b rbacv1.ClusterRoleBinding
				if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &b); err != nil {
					t.Fatal(err)
				}
				bindings[b.Name] = &b
			}
		}
		for name, cr := range roles {
			ch := names.ChannelConsole
			if strings.HasPrefix(name, "matr:impersonator:mcp:") {
				ch = names.ChannelMCP
			}
			b := bindings[name]
			if b == nil || b.RoleRef.Name != name || len(b.Subjects) != 1 ||
				b.Subjects[0].Name != names.ImpersonatorServiceAccount(names.SideMember, ch) || b.Subjects[0].Namespace != names.SystemNamespace {
				t.Errorf("%s: %s has no binding to the %s impersonator: %+v", p, name, ch, b)
			}
			for _, r := range cr.Rules {
				for _, v := range r.Verbs {
					if v == "*" || v == "impersonate" {
						t.Errorf("%s: %s grants %q", p, name, v)
					}
					isWho := v == verbImpersonate
					if isWho != (strings.HasSuffix(name, ":identity") || strings.Contains(name, ":groups:")) {
						t.Errorf("%s: %s has verb %q", p, name, v)
					}
					if !isWho && !strings.HasPrefix(v, ceiling.ImpersonateOnPrefix) {
						t.Errorf("%s: %s has verb %q", p, name, v)
					}
				}
				if slices.Contains(r.Resources, "groups") && len(r.ResourceNames) == 0 {
					t.Errorf("%s: %s lets the impersonator impersonate any group", p, name)
				}
				if slices.Contains(r.Resources, "users") && !slices.Equal(r.ResourceNames, []string{"matr:proxy"}) {
					t.Errorf("%s: %s users %v", p, name, r.ResourceNames)
				}
			}
			if strings.Contains(name, ":groups:") && cr.Labels[names.LabelImpersonatorGroups] != string(names.SideMember) {
				t.Errorf("%s: shard %s lacks the %s label", p, name, names.LabelImpersonatorGroups)
			}
		}
		// 两个通道的组清单相同。
		for shard := range fixtureInput(t, p).Tenant.ImpersonationGroups {
			c := roles[names.GroupShard(names.SideMember, names.ChannelConsole, shard)]
			m := roles[names.GroupShard(names.SideMember, names.ChannelMCP, shard)]
			if c == nil || m == nil || !slices.Equal(c.Rules[0].ResourceNames, m.Rules[0].ResourceNames) {
				t.Errorf("%s: shard %s differs between channels", p, shard)
			}
		}
		_, hasIdentity := roles["matr:impersonator:console:identity"]
		if hasIdentity != (p == tenant.ProfileFull) {
			t.Errorf("%s: identity roles present = %v (on Hub they are in the chart, K-24)", p, hasIdentity)
		}
	}
	// 通道钉死：console 写不出 mcp，mcp 只能是 oidc、read。
	full, _ := Render(fixtureInput(t, tenant.ProfileFull))
	roles := ruleSet(t, full[deliveryv1alpha1.SystemImpersonation])
	extraValues := func(role, key string) []string {
		for _, r := range roles[role].Rules {
			if slices.Equal(r.Resources, []string{"userextras/" + key}) {
				return r.ResourceNames
			}
		}
		return nil
	}
	for _, tc := range []struct {
		role, key string
		want      []string
	}{
		{"matr:impersonator:console:identity", "matrspace.com/channel", []string{"console"}},
		{"matr:impersonator:console:identity", "matrspace.com/path", []string{"member"}},
		{"matr:impersonator:mcp:identity", "matrspace.com/channel", []string{"mcp"}},
		{"matr:impersonator:mcp:identity", "matrspace.com/credential", []string{"oidc"}},
		{"matr:impersonator:mcp:identity", "matrspace.com/scope", []string{"read"}},
		{"matr:impersonator:mcp:identity", "matrspace.com/path", []string{"member"}},
	} {
		if got := extraValues(tc.role, tc.key); !slices.Equal(got, tc.want) {
			t.Errorf("%s %s = %v, want %v", tc.role, tc.key, got, tc.want)
		}
	}
	if got := roles["matr:impersonator:mcp:ceiling"].Rules; len(got) != len(mcpCeiling()) {
		t.Errorf("mcp ceiling has %d rules, want the %d given", len(got), len(mcpCeiling()))
	}
}

// TestRenderWithoutMCPPolicy 检查没有生效的 MCP 策略时 mcp 的上限是空的：mcp 通道在本集群一律 403。
func TestRenderWithoutMCPPolicy(t *testing.T) {
	in := fixtureInput(t, tenant.ProfileFull)
	in.MCPCeiling = nil
	out, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	cr := ruleSet(t, out[deliveryv1alpha1.SystemImpersonation])["matr:impersonator:mcp:ceiling"]
	if cr == nil || len(cr.Rules) != 0 {
		t.Fatalf("mcp ceiling = %+v, want an empty rule list", cr)
	}
}

func TestRenderHubEnvironmentBindings(t *testing.T) {
	out, err := Render(fixtureInput(t, tenant.ProfileHub))
	if err != nil {
		t.Fatal(err)
	}
	var nss []string
	for _, o := range out[deliveryv1alpha1.SystemImpersonation] {
		if o.GetKind() != "RoleBinding" {
			continue
		}
		var rb rbacv1.RoleBinding
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &rb); err != nil {
			t.Fatal(err)
		}
		if rb.Name != "matr:impersonator:console:environment" || rb.RoleRef.Name != rb.Name || rb.RoleRef.Kind != "ClusterRole" ||
			len(rb.Subjects) != 1 || rb.Subjects[0].Name != "matr-impersonator-console" || rb.Subjects[0].Namespace != "matr-system" {
			t.Errorf("binding %+v", rb)
		}
		nss = append(nss, rb.Namespace)
	}
	if !slices.Equal(nss, []string{"shop-web-dev", "shop-web-prod"}) {
		t.Fatalf("environment bindings in %v", nss)
	}
}

// TestRenderDoesNotAliasInput 检查 Render 不改调用方的输入、返回的对象不与输入或包内模板共用。
func TestRenderDoesNotAliasInput(t *testing.T) {
	in := fixtureInput(t, tenant.ProfileFull)
	admin := in.Tenant.AdminObjects[0].DeepCopy()
	groups := slices.Clone(in.Tenant.ImpersonationGroups[names.ShardPlatform])
	out, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if !equality(in.Tenant.AdminObjects[0], admin) {
		t.Fatal("Render modified the caller's admin objects")
	}
	if !slices.Equal(in.Tenant.ImpersonationGroups[names.ShardPlatform], groups) {
		t.Fatal("Render reordered the caller's group list")
	}
	out[deliveryv1alpha1.SystemAdmin][0].SetName("changed")
	if in.Tenant.AdminObjects[0].GetName() != admin.GetName() {
		t.Fatal("Render returned the caller's admin objects")
	}
	out[deliveryv1alpha1.SystemAbout][0].SetName("changed")
	again, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if again[deliveryv1alpha1.SystemAbout][0].GetName() != AboutCRDName {
		t.Fatal("the About API CRD template is shared with callers")
	}
}

func equality(a, b *unstructured.Unstructured) bool {
	x, _ := a.MarshalJSON()
	y, _ := b.MarshalJSON()
	return bytes.Equal(x, y)
}

func TestRenderRejects(t *testing.T) {
	sa := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "x", Namespace: "default"}
	for _, tc := range []struct {
		name    string
		profile tenant.Profile
		mutate  func(*Input)
	}{
		{"no cluster", tenant.ProfileFull, func(in *Input) { in.Cluster = nil }},
		{"profile does not match the cluster", tenant.ProfileFull, func(in *Input) { in.Profile = tenant.ProfileHub }},
		{"restricted cluster", tenant.ProfileFull, func(in *Input) {
			in.Cluster.Spec.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted}
		}},
		{"admin objects on hub", tenant.ProfileHub, func(in *Input) {
			in.Tenant.AdminObjects = fixtureInput(t, tenant.ProfileFull).Tenant.AdminObjects
		}},
		{"mcp ceiling on hub", tenant.ProfileHub, func(in *Input) { in.MCPCeiling = mcpCeiling() }},
		{"hub environments on a member", tenant.ProfileFull, func(in *Input) { in.Tenant.HubEnvironmentNamespaces = []string{"a"} }},
		{"cluster-admin for a service account", tenant.ProfileFull, func(in *Input) {
			in.Tenant.AdminObjects = append(in.Tenant.AdminObjects, toU(t, &rbacv1.ClusterRoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: "matr:admin:global:ops"},
				RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.ClusterAdmin},
				Subjects:   []rbacv1.Subject{sa},
			}, "rbac.authorization.k8s.io/v1", "ClusterRoleBinding"))
		}},
		{"system group in a shard", tenant.ProfileFull, func(in *Input) {
			in.Tenant.ImpersonationGroups[names.ShardPlatform] = append(in.Tenant.ImpersonationGroups[names.ShardPlatform], "system:nodes")
		}},
		{"hub environment in kube-system", tenant.ProfileHub, func(in *Input) {
			in.Tenant.HubEnvironmentNamespaces = append(in.Tenant.HubEnvironmentNamespaces, "kube-system")
		}},
		{"hub environment outside the shards", tenant.ProfileHub, func(in *Input) {
			in.Tenant.HubEnvironmentNamespaces = append(in.Tenant.HubEnvironmentNamespaces, "monitoring")
		}},
		{"hub environment namespace without an owner", tenant.ProfileHub, func(in *Input) {
			in.Tenant.Workspaces[0].Objects[0].SetLabels(nil)
		}},
		{"mcp ceiling with impersonate:user-info", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"groups"}, Verbs: []string{"impersonate:user-info"}})
		}},
		{"mcp ceiling with a plain verb", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}})
		}},
		{"mcp ceiling with a verb wildcard", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"impersonate-on:user-info:*"}})
		}},
		{"mcp ceiling with secrets", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: ceiling.ImpersonateOn("get")})
		}},
		{"mcp ceiling with exec", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: ceiling.ImpersonateOn("get")})
		}},
		{"mcp ceiling with ephemeralcontainers", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods/ephemeralcontainers"}, Verbs: ceiling.ImpersonateOn("patch")})
		}},
		{"mcp ceiling with service proxy", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"services/proxy"}, Verbs: ceiling.ImpersonateOn("get")})
		}},
		{"mcp ceiling with a resource wildcard", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{"apps"}, Resources: []string{"*"}, Verbs: ceiling.ImpersonateOn("get")})
		}},
		{"mcp ceiling with a group wildcard", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{APIGroups: []string{"*"}, Resources: []string{"pods"}, Verbs: ceiling.ImpersonateOn("get")})
		}},
		{"mcp ceiling with a non-discovery URL", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{NonResourceURLs: []string{"/metrics"}, Verbs: ceiling.ImpersonateOn("get")})
		}},
		{"mcp ceiling writing discovery", tenant.ProfileFull, func(in *Input) {
			in.MCPCeiling = append(in.MCPCeiling, rbacv1.PolicyRule{NonResourceURLs: []string{"/api"}, Verbs: ceiling.ImpersonateOn("create")})
		}},
		{"bad reserved name", tenant.ProfileFull, func(in *Input) { in.ReservedNamespaces.Names = []string{"a'b"} }},
		{"bad reserved prefix", tenant.ProfileFull, func(in *Input) { in.ReservedNamespaces.Prefixes = []string{"A"} }},
		{"empty reserved prefix", tenant.ProfileFull, func(in *Input) { in.ReservedNamespaces.Prefixes = []string{""} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := fixtureInput(t, tc.profile)
			tc.mutate(&in)
			if _, err := Render(in); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("err = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestAboutCRD(t *testing.T) {
	crd := aboutCRD()
	if crd.GetName() != AboutCRDName || crd.GetAnnotations()["api-approved.kubernetes.io"] == "" {
		t.Fatalf("About API CRD %s, annotations %v", crd.GetName(), crd.GetAnnotations())
	}
	if group, _, _ := unstructured.NestedString(crd.Object, "spec", "group"); group != "about.k8s.io" {
		t.Fatalf("group %q", group)
	}
}
