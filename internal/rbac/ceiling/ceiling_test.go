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
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"
)

func pr(groups, resources, verbs []string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: groups, Resources: resources, Verbs: verbs}
}

func l(s ...string) []string { return s }

func TestIsReadOnlyNonSensitive(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules []rbacv1.PolicyRule
		want  bool
	}{
		{"non-sensitive read", NonSensitiveRead("get", "list", "watch"), true},
		{"hub non-sensitive", HubNonSensitive(), true},
		{"write verb", []rbacv1.PolicyRule{pr(l(""), l("configmaps"), l("get", "update"))}, false},
		{"verb wildcard", []rbacv1.PolicyRule{pr(l(""), l("configmaps"), l("*"))}, false},
		{"secrets", []rbacv1.PolicyRule{pr(l(""), l("secrets"), l("get"))}, false},
		{"exec", []rbacv1.PolicyRule{pr(l(""), l("pods/exec"), l("get"))}, false},
		{"node proxy", []rbacv1.PolicyRule{pr(l(""), l("nodes/proxy"), l("get"))}, false},
		{"resource wildcard in core", []rbacv1.PolicyRule{pr(l(""), l("*"), l("get"))}, false},
		{"subresource wildcard", []rbacv1.PolicyRule{pr(l(""), l("*/portforward"), l("get"))}, false},
		{"group wildcard", []rbacv1.PolicyRule{pr(l("*"), l("secrets"), l("list"))}, false},
		{"secrets of another group", []rbacv1.PolicyRule{pr(l("example.com"), l("secrets"), l("get"))}, true},
		{"resource wildcard elsewhere", []rbacv1.PolicyRule{pr(l("apps"), l("*"), l("get"))}, true},
		{"discovery", []rbacv1.PolicyRule{{NonResourceURLs: l("/apis", "/apis/*"), Verbs: l("get")}}, true},
	} {
		if got := IsReadOnlyNonSensitive(tc.rules); got != tc.want {
			t.Errorf("%s: IsReadOnlyNonSensitive = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestRulesAreCopies 检查返回规则的函数每次给新副本：调用方就地改动不影响下一次调用。
func TestRulesAreCopies(t *testing.T) {
	for name, f := range map[string]func() []rbacv1.PolicyRule{
		"NonSensitiveRead":       func() []rbacv1.PolicyRule { return NonSensitiveRead("get") },
		"HubNonSensitive":        HubNonSensitive,
		"TenantCeilingRules":     TenantCeilingRules,
		"Namespaced":             Namespaced,
		"HubConsoleCeilingRules": HubConsoleCeilingRules,
	} {
		want := f()
		got := f()
		for i := range got {
			got[i].APIGroups[0] = "mutated"
			got[i].Resources[0] = "mutated"
			got[i].Verbs[0] = "mutated"
		}
		if again := f(); !reflect.DeepEqual(again, want) {
			t.Errorf("%s: mutating a result changed the next call", name)
		}
	}
}

// TestTablesAreCopies 检查返回表的函数每次给新副本：调用方就地排序或改写，不影响包里的表与按表做的判断。
func TestTablesAreCopies(t *testing.T) {
	groups := KernelPlatformGroups()
	slices.Sort(groups)
	groups[0] = "mutated"
	if got := KernelPlatformGroups(); !reflect.DeepEqual(got, kernelPlatformGroups) || got[0] != "iam.matrspace.com" {
		t.Errorf("KernelPlatformGroups changed: %v", got)
	}

	resources := KernelPlatformResources()
	resources[0] = PlatformResource{Group: "mutated", Resource: "mutated", MCPRead: true}
	if got := KernelPlatformResources(); got[0] != (PlatformResource{"iam.matrspace.com", "users", true}) {
		t.Errorf("KernelPlatformResources changed: %v", got[0])
	}

	for name, f := range map[string]func() []schema.GroupResource{
		"IdentityStateResources": IdentityStateResources,
		"Sensitive":              Sensitive,
	} {
		want := f()
		got := f()
		got[0] = schema.GroupResource{Group: "mutated", Resource: "mutated"}
		if again := f(); !reflect.DeepEqual(again, want) {
			t.Errorf("%s: mutating a result changed the table: %v", name, again)
		}
	}
	// 两张表的第一行（accesstokens、secrets）在上面的副本里被改掉了，判断照旧。
	if !IsIdentityState("iam.matrspace.com", "accesstokens") {
		t.Errorf("accesstokens is no longer identity state")
	}
	if IsReadOnlyNonSensitive([]rbacv1.PolicyRule{pr(l(""), l("secrets"), l("get"))}) {
		t.Errorf("secrets read counts as non-sensitive")
	}
}

func TestNonSensitiveReadHasNoVerbsWhenAskedForNone(t *testing.T) {
	for _, r := range NonSensitiveRead() {
		if r.Verbs != nil {
			t.Errorf("rule %v has verbs", r)
		}
	}
	got := NonSensitiveRead("get")
	if len(got) != len(nonSensitiveRead) || !reflect.DeepEqual(got[0].Verbs, l("get")) {
		t.Errorf("NonSensitiveRead(get) = %v", got)
	}
}

func TestTenantCeiling(t *testing.T) {
	ceil := TenantCeilingRules()

	// 内置部分逐条照抄附录 B.9，只有 namespaces 多了 delete（K28）。
	if got := policyRules(tenantCeilingBuiltin); !reflect.DeepEqual(ceil[:len(got)], got) {
		t.Errorf("ceiling does not start with the B.9 rules")
	}
	for _, want := range []rbacv1.PolicyRule{
		pr(l(""), l("namespaces"), l("get", "list", "watch", "create", "patch", "delete")),
		pr(l(""), l("pods/exec", "pods/attach", "pods/portforward", "serviceaccounts/token", "secrets"), requestVerbs),
		pr(l("rbac.authorization.k8s.io"), l("roles", "rolebindings", "clusterroles", "clusterrolebindings"), rbacVerbs),
	} {
		if ok, missing := rbacvalidation.Covers(ceil, []rbacv1.PolicyRule{want}); !ok {
			t.Errorf("ceiling misses %v", missing)
		}
	}

	// C23：B.9 之后追加的只读规则正好是多集群规格列出的那些资源。
	var tail []string
	for _, r := range ceil[len(tenantCeilingBuiltin):] {
		if !reflect.DeepEqual(r.Verbs, readVerbs) {
			t.Errorf("C23 rule %v is not read-only", r)
		}
		for _, res := range r.Resources {
			tail = append(tail, r.APIGroups[0]+"/"+res)
		}
	}
	wantTail := []string{"/replicationcontrollers", "networking.k8s.io/ingressclasses", "discovery.k8s.io/endpointslices",
		"storage.k8s.io/csidrivers", "storage.k8s.io/csinodes", "storage.k8s.io/volumeattachments", "events.k8s.io/events",
		"apiextensions.k8s.io/customresourcedefinitions", "metrics.k8s.io/pods", "metrics.k8s.io/nodes"}
	if !reflect.DeepEqual(tail, wantTail) {
		t.Errorf("C23 read rules = %v, want %v", tail, wantTail)
	}

	// 平台只读角色要能由 matr-applier-tenant 创建并经 ClusterRoleBinding 绑定。
	if ok, missing := rbacvalidation.Covers(ceil, HubNonSensitive()); !ok {
		t.Errorf("ceiling does not cover HubNonSensitive: %v", missing)
	}

	// RFC 0002 §7.1：没有通配、escalate、bind、impersonate 一类；动词只用八个请求动词。
	for _, r := range ceil {
		for _, v := range r.Verbs {
			if !slices.Contains(requestVerbs, v) {
				t.Errorf("rule %v has verb %q", r, v)
			}
		}
		if slices.Contains(r.APIGroups, "*") || slices.Contains(r.Resources, "*") || len(r.NonResourceURLs) > 0 || len(r.ResourceNames) > 0 {
			t.Errorf("rule %v is not an explicit resource rule", r)
		}
	}
	// 集群级资源只读，例外是 Namespace 与 RBAC 对象（附录 B.9 的说明）。
	for _, r := range ceil {
		for _, res := range r.Resources {
			gr := schema.GroupResource{Group: r.APIGroups[0], Resource: res}
			if !clusterScoped[gr] || gr.Resource == "namespaces" || gr.Group == "rbac.authorization.k8s.io" {
				continue
			}
			if !reflect.DeepEqual(r.Verbs, readVerbs) {
				t.Errorf("cluster-scoped %v has verbs %v", gr, r.Verbs)
			}
		}
	}
}

func TestNamespaced(t *testing.T) {
	ns := Namespaced()
	if ok, missing := rbacvalidation.Covers(TenantCeilingRules(), ns); !ok {
		t.Errorf("Namespaced is not within the tenant ceiling: %v", missing)
	}
	for _, r := range ns {
		for _, res := range r.Resources {
			gr := schema.GroupResource{Group: r.APIGroups[0], Resource: res}
			if gr == (schema.GroupResource{Resource: "namespaces"}) {
				if !reflect.DeepEqual(r.Verbs, l("get")) {
					t.Errorf("namespaces in Namespaced has verbs %v, want only get", r.Verbs)
				}
				continue
			}
			if clusterScoped[gr] {
				t.Errorf("Namespaced contains cluster-scoped %v", gr)
			}
		}
	}
	// env-edit 要用到的命名空间级资源都在里面（K38：exec、attach、portforward 的 get 与 create）。
	for _, want := range []rbacv1.PolicyRule{
		pr(l(""), l("pods/exec", "pods/attach", "pods/portforward"), l("get", "create")),
		pr(l(""), l("secrets", "configmaps", "pods/log"), requestVerbs),
		pr(l("rbac.authorization.k8s.io"), l("roles", "rolebindings"), rbacVerbs),
		pr(l("discovery.k8s.io"), l("endpointslices"), readVerbs),
	} {
		if ok, missing := rbacvalidation.Covers(ns, []rbacv1.PolicyRule{want}); !ok {
			t.Errorf("Namespaced misses %v", missing)
		}
	}
	for _, unwanted := range []rbacv1.PolicyRule{
		pr(l("rbac.authorization.k8s.io"), l("clusterroles"), l("get")),
		pr(l(""), l("nodes"), l("get")),
		pr(l(""), l("namespaces"), l("delete")),
	} {
		if ok, _ := rbacvalidation.Covers(ns, []rbacv1.PolicyRule{unwanted}); ok {
			t.Errorf("Namespaced covers %v", unwanted)
		}
	}
}

func TestHubNonSensitive(t *testing.T) {
	got := HubNonSensitive()
	if !IsReadOnlyNonSensitive(got) {
		t.Errorf("HubNonSensitive is not read-only non-sensitive")
	}
	last := got[len(got)-1]
	if !reflect.DeepEqual(last, pr(l(""), l("pods/log"), l("get"))) {
		t.Errorf("last rule = %v, want pods/log get", last)
	}
}

// pendingCRDs 是表里已列出、CRD 由 P0.5b（MCP 规格 W1）补上的资源。补上之后这里可以删掉。
var pendingCRDs = map[schema.GroupResource]bool{
	{Group: "iam.matrspace.com", Resource: "oauthgrants"}:             true,
	{Group: "iam.matrspace.com", Resource: "oauthauthorizationcodes"}: true,
	{Group: "iam.matrspace.com", Resource: "oauthpkcechallenges"}:     true,
}

// TestKernelPlatformResourcesMatchCRDs 按 config/crd/bases（文件名 <组>_<复数>.yaml）核对平台资源表：内核
// 六组的每个 CRD 都在表里，表里的每一行都有 CRD（或在 pendingCRDs 里）。
func TestKernelPlatformResourcesMatchCRDs(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "config", "crd", "bases", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no CRDs found: %v", err)
	}
	crds := map[schema.GroupResource]bool{}
	for _, f := range files {
		group, plural, ok := strings.Cut(strings.TrimSuffix(filepath.Base(f), ".yaml"), "_")
		if !ok {
			t.Fatalf("unexpected CRD file name %s", f)
		}
		crds[schema.GroupResource{Group: group, Resource: plural}] = true
	}

	table := map[schema.GroupResource]bool{}
	for _, r := range kernelPlatformResources {
		gr := schema.GroupResource{Group: r.Group, Resource: r.Resource}
		if table[gr] {
			t.Errorf("duplicate row %v", gr)
		}
		table[gr] = true
		if !slices.Contains(kernelPlatformGroups, r.Group) {
			t.Errorf("row %v is not in a kernel platform group", gr)
		}
		if !crds[gr] && !pendingCRDs[gr] {
			t.Errorf("row %v has no CRD in config/crd/bases", gr)
		}
	}
	for gr := range crds {
		if slices.Contains(kernelPlatformGroups, gr.Group) && !table[gr] {
			t.Errorf("CRD %v is missing from KernelPlatformResources", gr)
		}
	}
}

func TestIdentityState(t *testing.T) {
	for _, gr := range identityStateResources {
		if !slices.ContainsFunc(kernelPlatformResources, func(r PlatformResource) bool {
			return r.Group == gr.Group && r.Resource == gr.Resource
		}) {
			t.Errorf("identity state %v is not in KernelPlatformResources", gr)
		}
	}
	// RFC 0001 §12.3 的 hub 资源表里，内核六组只有身份状态不可经 mcp 通道读（AccessToken 按 K18 也算身份
	// 状态，hub 代理对它 403）。
	for _, r := range kernelPlatformResources {
		if identity := IsIdentityState(r.Group, r.Resource); r.MCPRead == identity {
			t.Errorf("%s/%s: MCPRead = %v, identity state = %v", r.Group, r.Resource, r.MCPRead, identity)
		}
	}
	for _, tc := range []struct {
		group, resource string
		want            bool
	}{
		{"iam.matrspace.com", "accesstokens", true},
		{"iam.matrspace.com", "accesstokens/status", true},
		{"iam.matrspace.com", "revocations", true},
		{"iam.matrspace.com", "users", false},
		{"tenant.matrspace.com", "accesstokens", false},
	} {
		if got := IsIdentityState(tc.group, tc.resource); got != tc.want {
			t.Errorf("IsIdentityState(%q, %q) = %v, want %v", tc.group, tc.resource, got, tc.want)
		}
	}
}

func TestHubConsoleCeilingRules(t *testing.T) {
	rules := HubConsoleCeilingRules()
	allVerbs := ImpersonateOn(requestVerbs...)
	// 只会比原先的 resources: ["*"] 窄。
	old := []rbacv1.PolicyRule{pr(kernelPlatformGroups, l("*"), allVerbs)}
	if ok, missing := rbacvalidation.Covers(old, rules); !ok {
		t.Errorf("new ceiling is wider than the alpha ceiling: %v", missing)
	}
	for _, r := range kernelPlatformResources {
		probe := []rbacv1.PolicyRule{pr(l(r.Group), l(r.Resource), allVerbs)}
		covered, _ := rbacvalidation.Covers(rules, probe)
		if identity := IsIdentityState(r.Group, r.Resource); covered == identity {
			t.Errorf("%s/%s: covered = %v, identity state = %v", r.Group, r.Resource, covered, identity)
		}
	}
	for _, r := range rules {
		if !slices.IsSorted(r.Resources) {
			t.Errorf("resources of %v are not sorted", r.APIGroups)
		}
		// 决定 K-107：v0.3.0 不含任何子资源（也不写 */<子资源> 一类的通配）。
		for _, res := range r.Resources {
			if strings.Contains(res, "/") || res == "*" {
				t.Errorf("%v: resource %q is a subresource or a wildcard", r.APIGroups, res)
			}
		}
	}
	// 子资源一律不覆盖，包括 RFC 0001 §6.10、§13 里批准人经控制台写的 approvalrequests/status（随 v0.6 的
	// 审批流加回）。内核 CRD 都有 status 子资源，逐个探测。
	for _, r := range kernelPlatformResources {
		probe := []rbacv1.PolicyRule{pr(l(r.Group), l(r.Resource+"/status"), ImpersonateOn("get", "update", "patch"))}
		for _, sub := range rbacvalidation.BreakdownRule(probe[0]) {
			if covered, _ := rbacvalidation.Covers(rules, []rbacv1.PolicyRule{sub}); covered {
				t.Errorf("console ceiling covers %v", sub)
			}
		}
	}
}

func TestImpersonateOn(t *testing.T) {
	if got := ImpersonateOn("get", "list"); !reflect.DeepEqual(got, l("impersonate-on:user-info:get", "impersonate-on:user-info:list")) {
		t.Errorf("ImpersonateOn = %v", got)
	}
}
