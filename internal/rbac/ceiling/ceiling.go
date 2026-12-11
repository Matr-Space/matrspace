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

// Package ceiling 是权限上限与资源分类的唯一一份表（v0.3.0 集成计划 K18、K28、K29）：
//
//   - NonSensitiveRead：非敏感资源（不含 secrets）的读，Hub 类型集群成员路径上的全集群只读（RFC 0001
//     §9.5）。chart 的 matrspace.nonSensitiveRead 助手由 make generate 从这里生成。
//   - HubNonSensitive：上面的读加 pods/log 的 get，即 hub 上平台用户经成员路径能有的全集群只读。
//   - Sensitive：集群级角色不能含的敏感资源（RFC 0002 §7.2 护栏 3）。
//   - TenantCeilingRules：租户应用身份 matr-applier-tenant 的上限 matr:agent:tenant-ceiling:builtin（RFC 0002
//     附录 B.9 的初值，加多集群规格 C23 的只读清单（K76）与 namespaces 的 delete（K28））。
//   - Namespaced：上限里能在命名空间内授予的部分，即企业空间级、项目级角色的成员集群规则不能超出的范围。
//   - KernelPlatformResources、IdentityStateResources：hub 平台资源表与其中的身份状态；hub 上 console 通道的
//     impersonator 上限（HubConsoleCeilingRules）由它生成，身份状态不在其中（K18，MCP 规格 C4）。
//
// 规则是否“⊆ 上限”用 k8s.io/component-helpers/auth/rbac/validation.Covers 判断：kube-apiserver 创建、修改
// 角色时的防提权检查用的是同一份代码，所以租户应用身份能否建出某个角色可以事先算出来。
//
// 表都不导出，经函数取，每次返回新的副本：编译器会就地排序、合并规则，共用一份表就会改到别人，而这些表
// 同时决定 hubproxy 的 403、console 上限与 MCP 上限的编译输入。
package ceiling

import (
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"
)

// 动词。
var (
	// requestVerbs 是八个请求动词（RFC 0002 §7.1：租户上限不含 impersonate 一类与 escalate、bind）。
	requestVerbs = []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"}
	readVerbs    = []string{"get", "list", "watch"}
	// rbacVerbs 是租户上限对四种 RBAC 对象的动词：附录 B.9 不给 deletecollection。
	rbacVerbs = []string{"get", "list", "watch", "create", "update", "patch", "delete"}
	// namespaceVerbs 是租户上限对 Namespace 的动词：附录 B.9 的 create、patch，加显式删除用的 delete（K28，
	// tenancy C6；护栏 1 只放行带归属标签且带 matrspace.com/deletion: Requested 的命名空间）。
	namespaceVerbs = []string{"get", "list", "watch", "create", "patch", "delete"}
)

// ImpersonateOnPrefix 是受限 impersonation 里“模拟时可做什么”的动词前缀（RFC 0001 §9.2）。
const ImpersonateOnPrefix = "impersonate-on:user-info:"

// ImpersonateOn 把请求动词换成受限 impersonation 的 impersonate-on:user-info:<动词>。
func ImpersonateOn(verbs ...string) []string {
	out := make([]string, len(verbs))
	for i, v := range verbs {
		out[i] = ImpersonateOnPrefix + v
	}
	return out
}

// rule 是表里的一行：一个 API 组、若干资源、若干动词。
type rule struct {
	group     string
	resources []string
	verbs     []string
}

func (r rule) policyRule() rbacv1.PolicyRule {
	return rbacv1.PolicyRule{
		APIGroups: []string{r.group},
		Resources: slices.Clone(r.resources),
		Verbs:     slices.Clone(r.verbs),
	}
}

func policyRules(rows []rule) []rbacv1.PolicyRule {
	out := make([]rbacv1.PolicyRule, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.policyRule())
	}
	return out
}

// nonSensitiveRead 是非敏感只读的资源表。行与资源的顺序就是 chart 助手的顺序，改动会出现在 chart 的
// 渲染结果里。
var nonSensitiveRead = []rule{
	{"", []string{"namespaces", "nodes", "pods", "services", "endpoints", "configmaps", "events",
		"persistentvolumeclaims", "persistentvolumes", "serviceaccounts", "resourcequotas", "limitranges",
		"replicationcontrollers"}, nil},
	{"apps", []string{"deployments", "statefulsets", "daemonsets", "replicasets", "controllerrevisions"}, nil},
	{"batch", []string{"jobs", "cronjobs"}, nil},
	{"autoscaling", []string{"horizontalpodautoscalers"}, nil},
	{"networking.k8s.io", []string{"ingresses", "ingressclasses", "networkpolicies"}, nil},
	{"discovery.k8s.io", []string{"endpointslices"}, nil},
	{"storage.k8s.io", []string{"storageclasses", "csidrivers", "csinodes", "volumeattachments"}, nil},
	{"policy", []string{"poddisruptionbudgets"}, nil},
	{"events.k8s.io", []string{"events"}, nil},
	{"apiextensions.k8s.io", []string{"customresourcedefinitions"}, nil},
	{"metrics.k8s.io", []string{"pods", "nodes"}, nil},
}

// NonSensitiveRead 返回非敏感资源的读规则，每个 API 组一条，动词为 verbs（chart 里 hub-read 上限用
// impersonate-on 动词，平台角色用 get、list、watch）。verbs 为空时规则不带动词，供生成 chart 助手用。
func NonSensitiveRead(verbs ...string) []rbacv1.PolicyRule {
	out := make([]rbacv1.PolicyRule, 0, len(nonSensitiveRead))
	for _, r := range nonSensitiveRead {
		r.verbs = verbs
		pr := r.policyRule()
		if len(verbs) == 0 {
			pr.Verbs = nil
		}
		out = append(out, pr)
	}
	return out
}

// HubNonSensitive 返回非敏感资源的 get、list、watch 加 pods/log 的 get：Hub 类型集群成员路径上平台用户
// 的全集群只读（chart 的 matr:cluster:hub-viewer 与 matr:impersonator:console:hub-read 的资源部分；
// 内置模板 cluster-view 的成员集群规则）。
func HubNonSensitive() []rbacv1.PolicyRule {
	return append(NonSensitiveRead(readVerbs...), rule{"", []string{"pods/log"}, []string{"get"}}.policyRule())
}

// sensitive 是集群级角色（matr:role:global:*、matr:role:cluster:*）不能含的资源（RFC 0002 §7.2 护栏 3）。
var sensitive = []schema.GroupResource{
	{Group: "", Resource: "secrets"},
	{Group: "", Resource: "pods/exec"},
	{Group: "", Resource: "pods/attach"},
	{Group: "", Resource: "pods/portforward"},
	{Group: "", Resource: "serviceaccounts/token"},
	{Group: "", Resource: "nodes/proxy"},
}

// Sensitive 返回集群级角色不能含的敏感资源（新副本）。
func Sensitive() []schema.GroupResource { return slices.Clone(sensitive) }

// IsReadOnlyNonSensitive 报告 rules 是否只有 get、list、watch 且碰不到 Sensitive 里的资源：护栏 3 对集群级
// 角色的要求，也是集群级角色能进 tenant.cluster 的条件（tenancy C7）。动词、API 组与资源的通配按
// Kubernetes RBAC 的匹配规则算（* 与 */<子资源>），所以写通配的规则不算只读非敏感。
func IsReadOnlyNonSensitive(rules []rbacv1.PolicyRule) bool {
	for _, r := range rules {
		for _, v := range r.Verbs {
			if !slices.Contains(readVerbs, v) {
				return false
			}
		}
		for _, s := range sensitive {
			if (slices.Contains(r.APIGroups, rbacv1.APIGroupAll) || slices.Contains(r.APIGroups, s.Group)) &&
				resourceMatches(r.Resources, s.Resource) {
				return false
			}
		}
	}
	return true
}

// resourceMatches 按 Kubernetes RBAC 授权器的规则判断 resources 是否覆盖 resource（可带子资源）：
// 相等、*，或者 */<子资源>。
func resourceMatches(resources []string, resource string) bool {
	_, sub, hasSub := strings.Cut(resource, "/")
	for _, r := range resources {
		if r == rbacv1.ResourceAll || r == resource || (hasSub && r == "*/"+sub) {
			return true
		}
	}
	return false
}

// tenantCeilingBuiltin 是 RFC 0002 附录 B.9 的租户上限（初值），namespaces 另加 delete（K28）。
var tenantCeilingBuiltin = []rule{
	// 命名空间级资源逐个列出，不写资源通配：资源通配经 ClusterRoleBinding 授予时也覆盖集群级资源。
	{"", []string{"pods", "pods/log", "pods/exec", "pods/attach", "pods/portforward", "services", "endpoints",
		"configmaps", "secrets", "serviceaccounts", "serviceaccounts/token", "persistentvolumeclaims",
		"resourcequotas", "limitranges", "events"}, requestVerbs},
	{"apps", []string{"deployments", "deployments/scale", "statefulsets", "statefulsets/scale", "daemonsets",
		"replicasets", "replicasets/scale", "controllerrevisions"}, requestVerbs},
	{"batch", []string{"jobs", "cronjobs"}, requestVerbs},
	{"networking.k8s.io", []string{"ingresses", "networkpolicies"}, requestVerbs},
	{"autoscaling", []string{"horizontalpodautoscalers"}, requestVerbs},
	{"policy", []string{"poddisruptionbudgets"}, requestVerbs},
	{"rbac.authorization.k8s.io", []string{"roles", "rolebindings", "clusterroles", "clusterrolebindings"}, rbacVerbs},
	// 集群级资源只读；Namespace 另可创建、打标签与显式删除。
	{"", []string{"nodes", "persistentvolumes"}, readVerbs},
	{"", []string{"namespaces"}, namespaceVerbs},
	{"storage.k8s.io", []string{"storageclasses"}, readVerbs},
}

// TenantCeilingRules 返回租户上限的内置部分 matr:agent:tenant-ceiling:builtin 的规则：附录 B.9（含
// namespaces 的 delete），后接 NonSensitiveRead 里 B.9 还没有覆盖的资源的 get、list、watch（多集群规格
// C23、K76：否则 matr-applier-tenant 按 RBAC 防提权规则建不出 cluster-view 这类平台只读角色）。成员集群的 agent
// 渲染器与 hub 的 appliers.yaml 都用它，chart 里的副本由 make generate 生成。
func TenantCeilingRules() []rbacv1.PolicyRule {
	out := policyRules(tenantCeilingBuiltin)
	for _, r := range nonSensitiveRead {
		var missing []string
		for _, res := range r.resources {
			want := rbacv1.PolicyRule{APIGroups: []string{r.group}, Resources: []string{res}, Verbs: readVerbs}
			if ok, _ := rbacvalidation.Covers(out[:len(tenantCeilingBuiltin)], []rbacv1.PolicyRule{want}); !ok {
				missing = append(missing, res)
			}
		}
		if len(missing) > 0 {
			out = append(out, rule{r.group, missing, readVerbs}.policyRule())
		}
	}
	return out
}

// clusterScoped 是上面各表里的集群级资源。Namespaced 用它把集群级资源从上限里去掉；envtest 用真实
// apiserver 的发现文档核对它（ceiling_envtest_test.go）。
var clusterScoped = map[schema.GroupResource]bool{
	{Group: "", Resource: "namespaces"}:                                    true,
	{Group: "", Resource: "nodes"}:                                         true,
	{Group: "", Resource: "persistentvolumes"}:                             true,
	{Group: "rbac.authorization.k8s.io", Resource: "clusterroles"}:         true,
	{Group: "rbac.authorization.k8s.io", Resource: "clusterrolebindings"}:  true,
	{Group: "networking.k8s.io", Resource: "ingressclasses"}:               true,
	{Group: "storage.k8s.io", Resource: "storageclasses"}:                  true,
	{Group: "storage.k8s.io", Resource: "csidrivers"}:                      true,
	{Group: "storage.k8s.io", Resource: "csinodes"}:                        true,
	{Group: "storage.k8s.io", Resource: "volumeattachments"}:               true,
	{Group: "apiextensions.k8s.io", Resource: "customresourcedefinitions"}: true,
	{Group: "metrics.k8s.io", Resource: "nodes"}:                           true,
}

// Namespaced 返回租户上限里能在命名空间内授予的部分：TenantCeilingRules 去掉集群级资源，加上 namespaces 的
// get（RoleBinding 授予的 get 只作用于所在的那个命名空间）。企业空间级与项目级角色的成员集群规则编译成
// 环境命名空间里的 RoleBinding，规则不超出这个范围才能下发（tenancy 规格 §6.2）。
func Namespaced() []rbacv1.PolicyRule {
	var out []rbacv1.PolicyRule
	for _, r := range TenantCeilingRules() {
		var keep []string
		for _, res := range r.Resources {
			if !clusterScoped[schema.GroupResource{Group: r.APIGroups[0], Resource: res}] {
				keep = append(keep, res)
			}
		}
		if len(keep) > 0 {
			r.Resources = keep
			out = append(out, r)
		}
	}
	return append(out, rule{"", []string{"namespaces"}, []string{"get"}}.policyRule())
}
