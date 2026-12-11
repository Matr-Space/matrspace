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
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// kernelPlatformGroups 是内核的六个平台 API 组，即 /apis 上可代理的白名单（RFC 0001 §4.1；与
// internal/gateway/hubproxy.AllowedGroups 相同，consistency_test.go 比对）。
var kernelPlatformGroups = []string{
	"iam.matrspace.com",
	"tenant.matrspace.com",
	"cluster.matrspace.com",
	"extension.matrspace.com",
	"delivery.matrspace.com",
	"ops.matrspace.com",
}

// KernelPlatformGroups 返回内核的六个平台 API 组（新副本）。
func KernelPlatformGroups() []string { return slices.Clone(kernelPlatformGroups) }

// ObservabilityGroup 是可观测查询的虚拟资源组（RFC 0001 §11.3）：平台保留，不建 CRD，只出现在 hub 规则里。
const ObservabilityGroup = "observability.matrspace.com"

// PlatformResource 是 hub 平台资源表的一行（RFC 0001 §12.3 的 hub 资源表）。
type PlatformResource struct {
	Group    string
	Resource string
	// MCPRead 为 true 表示内核不变量允许经 mcp 通道读（是否真能读还看生效的 MCPAccessPolicy）。身份状态
	// 一律为 false。
	MCPRead bool
}

// kernelPlatformResources 是内核六组的全部资源。新增内核 CRD 时要在这里加一行，测试按 config/crd/bases 核对。
//
// 表里只有顶层资源，所以 hub console 上限不含任何子资源，比 alpha 的 resources: ["*"] 窄（决定 K-107）。
// 内核 CRD 可用的子资源只有 status，其中绝大多数只由控制器与网关以自身身份写，不经 /apis。例外是
// approvalrequests/status：批准人经控制台写批准记录（RFC 0001 §6.10 清单的“AI”行、§13），要经 console
// 通道。审批流随 v0.6 落地（MCP 规格的 W 清单），届时给 PlatformResource 加子资源字段，并为
// approvalrequests 加上 status；v0.3.0 不经 /apis 写任何平台资源的子资源。
var kernelPlatformResources = []PlatformResource{
	{"iam.matrspace.com", "users", true},
	{"iam.matrspace.com", "groups", true},
	{"iam.matrspace.com", "identityproviders", true},
	{"iam.matrspace.com", "oauthclients", true},
	{"iam.matrspace.com", "platformserviceaccounts", true},
	{"iam.matrspace.com", "roletemplates", true},
	{"iam.matrspace.com", "globalroles", true},
	{"iam.matrspace.com", "globalrolebindings", true},
	{"iam.matrspace.com", "memberclusterroles", true},
	{"iam.matrspace.com", "memberclusterrolebindings", true},
	{"iam.matrspace.com", "workspaceroles", true},
	{"iam.matrspace.com", "workspacerolebindings", true},
	{"iam.matrspace.com", "projectroles", true},
	{"iam.matrspace.com", "projectrolebindings", true},
	{"iam.matrspace.com", "mcpaccesspolicies", true},
	// 身份状态（K18）：只由网关与 controller-manager 以自身身份读写，任何通道都不经 /apis 暴露。
	{"iam.matrspace.com", "accesstokens", false},
	{"iam.matrspace.com", "revocations", false},
	{"iam.matrspace.com", "oauthgrants", false},
	{"iam.matrspace.com", "oauthauthorizationcodes", false},
	{"iam.matrspace.com", "oauthpkcechallenges", false},

	{"tenant.matrspace.com", "workspaces", true},
	{"tenant.matrspace.com", "projects", true},
	{"tenant.matrspace.com", "workspacequotas", true},
	{"tenant.matrspace.com", "namespaceclaims", true},

	{"cluster.matrspace.com", "clusters", true},
	{"cluster.matrspace.com", "enrollments", true},
	{"cluster.matrspace.com", "clusterreports", true},
	{"cluster.matrspace.com", "clustersets", true},
	{"cluster.matrspace.com", "clustertemplates", true},

	{"extension.matrspace.com", "trustroots", true},
	{"extension.matrspace.com", "catalogs", true},
	{"extension.matrspace.com", "extensions", true},
	{"extension.matrspace.com", "extensionversions", true},
	{"extension.matrspace.com", "installations", true},
	{"extension.matrspace.com", "toolsets", true},
	{"extension.matrspace.com", "uiplugins", true},
	{"extension.matrspace.com", "apiroutes", true},
	{"extension.matrspace.com", "dashboards", true},
	{"extension.matrspace.com", "formhints", true},
	{"extension.matrspace.com", "columnsets", true},

	{"delivery.matrspace.com", "bundles", true},
	{"delivery.matrspace.com", "bundledeployments", true},

	{"ops.matrspace.com", "approvalrequests", true},
	{"ops.matrspace.com", "supportbundles", true},
	{"ops.matrspace.com", "collectiontasks", true},
	{"ops.matrspace.com", "upgradeplans", true},
	{"ops.matrspace.com", "nodemaintenances", true},
	{"ops.matrspace.com", "etcdbackuppolicies", true},
	{"ops.matrspace.com", "etcdrestores", true},
	{"ops.matrspace.com", "hubepochs", true},
	{"ops.matrspace.com", "recoveries", true},
}

// KernelPlatformResources 返回内核六组的全部资源（新副本），即 RFC 0001 §12.3 的 hub 资源表。
func KernelPlatformResources() []PlatformResource { return slices.Clone(kernelPlatformResources) }

// identityStateResources 是身份状态（K18）：hub 的 console 上限不含它们，hubproxy 对它们返回 403，准入策略
// matr-identity-state-protect 只放行网关与 controller-manager。
var identityStateResources = []schema.GroupResource{
	{Group: "iam.matrspace.com", Resource: "accesstokens"},
	{Group: "iam.matrspace.com", Resource: "revocations"},
	{Group: "iam.matrspace.com", Resource: "oauthgrants"},
	{Group: "iam.matrspace.com", Resource: "oauthauthorizationcodes"},
	{Group: "iam.matrspace.com", Resource: "oauthpkcechallenges"},
}

// IdentityStateResources 返回身份状态的资源（新副本）。
func IdentityStateResources() []schema.GroupResource { return slices.Clone(identityStateResources) }

// IsIdentityState 报告 group 里的 resource（可带子资源，如 accesstokens/status）是不是身份状态。
func IsIdentityState(group, resource string) bool {
	res, _, _ := strings.Cut(resource, "/")
	return slices.Contains(identityStateResources, schema.GroupResource{Group: group, Resource: res})
}

// HubConsoleCeilingRules 返回 hub 上 console 通道 impersonator 上限（matr:hub-impersonator:console:ceiling）里
// 平台组的那部分：每个平台组一条，逐个列出资源（不含身份状态，也不含子资源，决定 K-107），动词是八个请求
// 动词的 impersonate-on 形式。原先的 resources: ["*"] 会把身份状态经 /apis 暴露给平台管理员（MCP 规格 C4）。
// make generate 把它写成 charts/matrspace/files/hub-console-ceiling-rules.yaml。
func HubConsoleCeilingRules() []rbacv1.PolicyRule {
	var out []rbacv1.PolicyRule
	for _, g := range kernelPlatformGroups {
		var resources []string
		for _, r := range kernelPlatformResources {
			if r.Group == g && !IsIdentityState(r.Group, r.Resource) {
				resources = append(resources, r.Resource)
			}
		}
		if len(resources) == 0 {
			continue
		}
		slices.Sort(resources)
		out = append(out, rbacv1.PolicyRule{
			APIGroups: []string{g},
			Resources: resources,
			Verbs:     ImpersonateOn(requestVerbs...),
		})
	}
	return out
}
