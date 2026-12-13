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
	"fmt"
	"maps"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/delivery/render/tenant"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 受限 impersonation 的两类动词（RFC 0001 §9.2；验证 5）。
const verbImpersonate = "impersonate:user-info"

// requestVerbs 是八个请求动词。
var requestVerbs = []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"}

// discoveryURLs 是发现类非资源请求（RFC 0001 §9.2，决定 H-6）：四类上限都授它们的 impersonate-on get，去掉后
// kubectl api-versions 失败、/version 返回 403。与 hub chart 的 impersonation.yaml 相同。
var discoveryURLs = []string{"/api", "/api/*", "/apis", "/apis/*", "/openapi", "/openapi/*", "/version", "/version/"}

// channels 是两个通道，按名字排序。
var channels = []names.Channel{names.ChannelConsole, names.ChannelMCP}

// extra 是“可模拟谁”里的一个附加信息键与它允许的取值；values 为 nil 表示不限值。
type extra struct {
	key    string
	values []string
}

// identityExtras 是两个通道“可模拟谁”里附加信息的取值（RFC 0001 §9.2 的表）：
//
//   - console 与 hub chart 里成员角色的 matr:impersonator:console:identity 逐条相同（MC-09），path 只能是 member；
//   - mcp 取 MCP 规格 14.1 的 v0.3 取值：凭据只有 oidc、范围只有 read（serviceaccount、delegated、write 随 v0.6）。
//     范围钉死为 read，加上 system.guards 里的 matr-scope-read-deny-write，mcp 通道在成员集群上写不了任何东西。
func identityExtras(ch names.Channel) []extra {
	if ch == names.ChannelConsole {
		return []extra{
			{assertion.ExtraChannel, []string{string(assertion.ChannelConsole)}},
			{assertion.ExtraCredential, []string{string(assertion.CredentialSession), string(assertion.CredentialOIDC),
				string(assertion.CredentialPAT), string(assertion.CredentialServiceAccount)}},
			{assertion.ExtraScope, []string{assertion.ScopeRead, assertion.ScopeWrite, assertion.ScopeAdmin}},
			{assertion.ExtraPath, []string{assertion.PathMember}},
			{assertion.ExtraUser, nil},
		}
	}
	return []extra{
		{assertion.ExtraChannel, []string{string(assertion.ChannelMCP)}},
		{assertion.ExtraCredential, []string{string(assertion.CredentialOIDC)}},
		{assertion.ExtraScope, []string{assertion.ScopeRead}},
		{assertion.ExtraPath, []string{assertion.PathMember}},
		{assertion.ExtraUser, nil},
		{assertion.ExtraMCPClient, nil},
		{assertion.ExtraMCPTool, nil},
	}
}

// identityRules 返回通道 ch 的“可模拟谁”：只能模拟占位用户 matr:proxy（决定 D-2 取 (u2)），UID 不限，附加
// 信息按 identityExtras（键的写法 userextras/<键> 加 resourceNames，验证 5）。组不在这里，在组清单分片里。
func identityRules(ch names.Channel) []rbacv1.PolicyRule {
	out := []rbacv1.PolicyRule{
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"users"}, Verbs: []string{verbImpersonate}, ResourceNames: []string{assertion.ProxyUser}},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"uids"}, Verbs: []string{verbImpersonate}},
	}
	var unrestricted []string
	for _, e := range identityExtras(ch) {
		res := "userextras/" + e.key
		if e.values == nil {
			unrestricted = append(unrestricted, res)
			continue
		}
		out = append(out, rbacv1.PolicyRule{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{res}, Verbs: []string{verbImpersonate}, ResourceNames: e.values})
	}
	return append(out, rbacv1.PolicyRule{APIGroups: []string{"authentication.k8s.io"}, Resources: unrestricted, Verbs: []string{verbImpersonate}})
}

// consoleCeilingRules 是成员集群上 console 通道的上限：全部资源的八个请求动词（逐个列出，动词通配会连旧的
// impersonate 一起授出），加发现类请求（RFC 0001 §9.2）。它的上限就是“用户本人的 RBAC”。
func consoleCeilingRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		{APIGroups: []string{"*"}, Resources: []string{"*"}, Verbs: ceiling.ImpersonateOn(requestVerbs...)},
		{NonResourceURLs: slices.Clone(discoveryURLs), Verbs: ceiling.ImpersonateOn("get")},
	}
}

// renderImpersonation 渲染 system.impersonation（K-24）。
func renderImpersonation(in Input) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	if in.Profile == tenant.ProfileFull {
		for _, ch := range channels {
			sa := subjectSA(ch)
			identity := names.ImpersonatorRole(names.SideMember, ch, names.ImpersonatorIdentity)
			out = append(out, clusterRole(identity, nil, identityRules(ch)), clusterRoleBinding(identity, identity, sa))
			ceilingRole := names.ImpersonatorRole(names.SideMember, ch, names.ImpersonatorCeiling)
			rules := consoleCeilingRules()
			if ch == names.ChannelMCP {
				rules = clonePolicyRules(in.MCPCeiling)
			}
			out = append(out, clusterRole(ceilingRole, nil, rules), clusterRoleBinding(ceilingRole, ceilingRole, sa))
		}
	}
	for _, shard := range slices.Sorted(maps.Keys(in.Tenant.ImpersonationGroups)) {
		groups := slices.Clone(in.Tenant.ImpersonationGroups[shard])
		slices.Sort(groups)
		for _, ch := range channels {
			name := names.GroupShard(names.SideMember, ch, shard)
			rules := []rbacv1.PolicyRule{{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"groups"}, Verbs: []string{verbImpersonate}, ResourceNames: groups}}
			labels := map[string]string{names.LabelImpersonatorGroups: string(names.SideMember)}
			out = append(out, clusterRole(name, labels, rules), clusterRoleBinding(name, name, subjectSA(ch)))
		}
	}
	if in.Profile == tenant.ProfileHub {
		// 每条绑定带命名空间应有的归属（names.AnnotationOwnerClaim）：系统类应用器不经租户同步器的归属规则，
		// 要据此在命名空间不归平台时不建这条全部写的绑定（RFC 0002 §13.3 ③）。
		env := names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorEnvironment)
		owners := environmentOwners(in.Tenant)
		for _, ns := range slices.Sorted(slices.Values(in.Tenant.HubEnvironmentNamespaces)) {
			out = append(out, toUnstructured(&rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: env, Namespace: ns, Annotations: map[string]string{names.AnnotationOwnerClaim: owners[ns]}},
				RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: env},
				Subjects:   []rbacv1.Subject{subjectSA(names.ChannelConsole)},
			}, rbacv1.SchemeGroupVersion.String(), "RoleBinding"))
		}
	}
	return out
}

func subjectSA(ch names.Channel) rbacv1.Subject {
	return rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: names.ImpersonatorServiceAccount(names.SideMember, ch), Namespace: names.SystemNamespace}
}

func clusterRole(name string, labels map[string]string, rules []rbacv1.PolicyRule) *unstructured.Unstructured {
	if rules == nil {
		rules = []rbacv1.PolicyRule{}
	}
	return toUnstructured(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}, Rules: rules},
		rbacv1.SchemeGroupVersion.String(), "ClusterRole")
}

func clusterRoleBinding(name, role string, subject rbacv1.Subject) *unstructured.Unstructured {
	return toUnstructured(&rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
		Subjects:   []rbacv1.Subject{subject},
	}, rbacv1.SchemeGroupVersion.String(), "ClusterRoleBinding")
}

func clonePolicyRules(rules []rbacv1.PolicyRule) []rbacv1.PolicyRule {
	out := make([]rbacv1.PolicyRule, len(rules))
	for i := range rules {
		rules[i].DeepCopyInto(&out[i])
	}
	return out
}

// neverViaMCP 是 mcp 上限里永远不能出现的子资源（RFC 0001 §12.3 成员集群不变量；MCP 规格 14.5 第 4 条、16 节
// 自检第 3、4 项）：连接类与 proxy 子资源、取令牌，以及 ephemeralcontainers（往运行中的 Pod 里加一个容器，
// 等同 exec）。
var neverViaMCP = []string{"exec", "attach", "portforward", "proxy", "token", "ephemeralcontainers"}

// validateMCPCeiling 对 mcp 上限做结构检查。规则由 mcpceiling.Compile 编出、mcpceiling.Validate 查过不变量
// （MCP 规格 15.2）；这里只查本包写进 system.impersonation 的东西不会越出“模拟时可做什么”这一类：
//
//   - 动词只有 impersonate-on:user-info:<八个请求动词之一>，不写通配，也没有 impersonate:user-info（那会把
//     “可模拟谁”扩大到这个 ClusterRole 之外）；
//   - 资源规则不写组与资源的通配，碰不到敏感资源（ceiling.Sensitive）与 neverViaMCP 里的子资源；
//   - 非资源规则只有发现类 URL 的 get。
func validateMCPCeiling(rules []rbacv1.PolicyRule) error {
	allowed := ceiling.ImpersonateOn(requestVerbs...)
	for i, r := range rules {
		if len(r.Verbs) == 0 {
			return fmt.Errorf("mcp ceiling rule %d has no verbs", i)
		}
		for _, v := range r.Verbs {
			if !slices.Contains(allowed, v) {
				return fmt.Errorf("mcp ceiling rule %d: verb %q is not an impersonate-on request verb", i, v)
			}
		}
		if len(r.NonResourceURLs) > 0 {
			if len(r.APIGroups) > 0 || len(r.Resources) > 0 || len(r.ResourceNames) > 0 {
				return fmt.Errorf("mcp ceiling rule %d mixes resources and non-resource URLs", i)
			}
			for _, u := range r.NonResourceURLs {
				if !slices.Contains(discoveryURLs, u) {
					return fmt.Errorf("mcp ceiling rule %d: non-resource URL %q is not a discovery path", i, u)
				}
			}
			if !slices.Equal(r.Verbs, ceiling.ImpersonateOn("get")) {
				return fmt.Errorf("mcp ceiling rule %d: discovery paths only allow get", i)
			}
			continue
		}
		if len(r.APIGroups) == 0 || len(r.Resources) == 0 {
			return fmt.Errorf("mcp ceiling rule %d has no API groups or resources", i)
		}
		if slices.Contains(r.APIGroups, "*") {
			return fmt.Errorf("mcp ceiling rule %d uses an API group wildcard", i)
		}
		for _, res := range r.Resources {
			if strings.Contains(res, "*") {
				return fmt.Errorf("mcp ceiling rule %d uses a resource wildcard %q", i, res)
			}
			if _, sub, ok := strings.Cut(res, "/"); ok && slices.Contains(neverViaMCP, sub) {
				return fmt.Errorf("mcp ceiling rule %d: subresource %q is never reachable through mcp", i, res)
			}
			for _, g := range r.APIGroups {
				if slices.Contains(ceiling.Sensitive(), schema.GroupResource{Group: g, Resource: res}) {
					return fmt.Errorf("mcp ceiling rule %d: %s is sensitive", i, schema.GroupResource{Group: g, Resource: res})
				}
			}
		}
	}
	return nil
}
