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

	"matrspace.com/matrspace/internal/gateway/hubproxy"
)

func pr(groups, resources, verbs []string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: groups, Resources: resources, Verbs: verbs}
}

func l(s ...string) []string { return s }

func TestCovers(t *testing.T) {
	for _, tc := range []struct {
		name           string
		owner, servant []rbacv1.PolicyRule
		want           bool
	}{
		{"exact", []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get", "list"))}, []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get"))}, true},
		{"missing verb", []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get"))}, []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get", "delete"))}, false},
		{"other group", []rbacv1.PolicyRule{pr(l("apps"), l("pods"), l("get"))}, []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get"))}, false},
		{"verb wildcard", []rbacv1.PolicyRule{pr(l(""), l("pods"), l("*"))}, []rbacv1.PolicyRule{pr(l(""), l("pods"), l("escalate"))}, true},
		{"group wildcard", []rbacv1.PolicyRule{pr(l("*"), l("pods"), l("get"))}, []rbacv1.PolicyRule{pr(l("x.io"), l("pods"), l("get"))}, true},
		{"resource wildcard", []rbacv1.PolicyRule{pr(l(""), l("*"), l("get"))}, []rbacv1.PolicyRule{pr(l(""), l("secrets", "pods/log"), l("get"))}, true},
		{"subresource wildcard", []rbacv1.PolicyRule{pr(l(""), l("*/exec"), l("create"))}, []rbacv1.PolicyRule{pr(l(""), l("pods/exec"), l("create"))}, true},
		{"subresource wildcard does not cover the resource", []rbacv1.PolicyRule{pr(l(""), l("*/exec"), l("create"))}, []rbacv1.PolicyRule{pr(l(""), l("pods"), l("create"))}, false},
		{"resource does not cover its subresource", []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get"))}, []rbacv1.PolicyRule{pr(l(""), l("pods/log"), l("get"))}, false},
		{"owner without names covers names", []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get"))},
			[]rbacv1.PolicyRule{{APIGroups: l(""), Resources: l("pods"), Verbs: l("get"), ResourceNames: l("a")}}, true},
		{"owner names do not cover all", []rbacv1.PolicyRule{{APIGroups: l(""), Resources: l("pods"), Verbs: l("get"), ResourceNames: l("a")}},
			[]rbacv1.PolicyRule{pr(l(""), l("pods"), l("get"))}, false},
		{"owner names cover the same name", []rbacv1.PolicyRule{{APIGroups: l(""), Resources: l("pods"), Verbs: l("get"), ResourceNames: l("a", "b")}},
			[]rbacv1.PolicyRule{{APIGroups: l(""), Resources: l("pods"), Verbs: l("get"), ResourceNames: l("b")}}, true},
		{"union of owner rules", []rbacv1.PolicyRule{pr(l(""), l("pods"), l("get")), pr(l(""), l("pods"), l("list"))},
			[]rbacv1.PolicyRule{pr(l(""), l("pods"), l("get", "list"))}, true},
		{"url prefix", []rbacv1.PolicyRule{{NonResourceURLs: l("/apis/*"), Verbs: l("get")}},
			[]rbacv1.PolicyRule{{NonResourceURLs: l("/apis/apps"), Verbs: l("get")}}, true},
		{"url not covered by resource rule", []rbacv1.PolicyRule{pr(l("*"), l("*"), l("*"))},
			[]rbacv1.PolicyRule{{NonResourceURLs: l("/version"), Verbs: l("get")}}, false},
		{"url exact", []rbacv1.PolicyRule{{NonResourceURLs: l("/version"), Verbs: l("get")}},
			[]rbacv1.PolicyRule{{NonResourceURLs: l("/version/"), Verbs: l("get")}}, false},
		{"empty servant", nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, missing := Covers(tc.owner, tc.servant)
			if got != tc.want {
				t.Errorf("Covers = %v (missing %v), want %v", got, missing, tc.want)
			}
			if got != (len(missing) == 0) {
				t.Errorf("result %v disagrees with missing %v", got, missing)
			}
		})
	}
}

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
		if ok, missing := Covers(ceil, []rbacv1.PolicyRule{want}); !ok {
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
	if ok, missing := Covers(ceil, HubNonSensitive()); !ok {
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
	if ok, missing := Covers(TenantCeilingRules(), ns); !ok {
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
		if ok, missing := Covers(ns, []rbacv1.PolicyRule{want}); !ok {
			t.Errorf("Namespaced misses %v", missing)
		}
	}
	for _, unwanted := range []rbacv1.PolicyRule{
		pr(l("rbac.authorization.k8s.io"), l("clusterroles"), l("get")),
		pr(l(""), l("nodes"), l("get")),
		pr(l(""), l("namespaces"), l("delete")),
	} {
		if ok, _ := Covers(ns, []rbacv1.PolicyRule{unwanted}); ok {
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
	for _, r := range KernelPlatformResources {
		gr := schema.GroupResource{Group: r.Group, Resource: r.Resource}
		if table[gr] {
			t.Errorf("duplicate row %v", gr)
		}
		table[gr] = true
		if !slices.Contains(KernelPlatformGroups, r.Group) {
			t.Errorf("row %v is not in a kernel platform group", gr)
		}
		if !crds[gr] && !pendingCRDs[gr] {
			t.Errorf("row %v has no CRD in config/crd/bases", gr)
		}
	}
	for gr := range crds {
		if slices.Contains(KernelPlatformGroups, gr.Group) && !table[gr] {
			t.Errorf("CRD %v is missing from KernelPlatformResources", gr)
		}
	}
}

func TestKernelPlatformGroupsMatchHubProxy(t *testing.T) {
	if !reflect.DeepEqual(KernelPlatformGroups, hubproxy.AllowedGroups) {
		t.Errorf("KernelPlatformGroups = %v, hubproxy.AllowedGroups = %v", KernelPlatformGroups, hubproxy.AllowedGroups)
	}
}

func TestIdentityState(t *testing.T) {
	for _, gr := range IdentityStateResources {
		i := slices.IndexFunc(KernelPlatformResources, func(r PlatformResource) bool {
			return r.Group == gr.Group && r.Resource == gr.Resource
		})
		if i < 0 {
			t.Errorf("identity state %v is not in KernelPlatformResources", gr)
		} else if KernelPlatformResources[i].MCPRead {
			t.Errorf("identity state %v is readable over MCP", gr)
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
	old := []rbacv1.PolicyRule{pr(KernelPlatformGroups, l("*"), allVerbs)}
	if ok, missing := Covers(old, rules); !ok {
		t.Errorf("new ceiling is wider than the alpha ceiling: %v", missing)
	}
	for _, r := range KernelPlatformResources {
		probe := []rbacv1.PolicyRule{pr(l(r.Group), l(r.Resource), allVerbs)}
		covered, _ := Covers(rules, probe)
		if identity := IsIdentityState(r.Group, r.Resource); covered == identity {
			t.Errorf("%s/%s: covered = %v, identity state = %v", r.Group, r.Resource, covered, identity)
		}
	}
	for _, r := range rules {
		if !slices.IsSorted(r.Resources) {
			t.Errorf("resources of %v are not sorted", r.APIGroups)
		}
	}
}

func TestImpersonateOn(t *testing.T) {
	if got := ImpersonateOn("get", "list"); !reflect.DeepEqual(got, l("impersonate-on:user-info:get", "impersonate-on:user-info:list")) {
		t.Errorf("ImpersonateOn = %v", got)
	}
}
