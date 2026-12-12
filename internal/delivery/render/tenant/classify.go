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

package tenant

import (
	rbacv1 "k8s.io/api/rbac/v1"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// MaxUncovered 是 Placement.Uncovered 至多列几条：只给状态消息用，角色的规则再多也不必全列。
const MaxUncovered = 10

// Placement 是一组成员集群规则相对一个上限的位置。
type Placement struct {
	// Covered 表示规则 ⊆ 上限：持有上限的身份按 RBAC 的防提权规则能建出这个角色、能绑定它
	// （RFC 0002 §7.1“集群级绑定的后果”，附录 A 第 8 条）。
	Covered bool
	// ReadOnly 表示规则只有 get、list、watch，且碰不到敏感资源（ceiling.Sensitive）：护栏 3 对集群级角色的
	// 要求，也是集群级角色进 tenant.cluster 的条件（tenancy C7，决定 K-47）。
	ReadOnly bool
	// Uncovered 是上限覆盖不到的部分，拆成只含一个组、一个资源、一个动词的规则，至多 MaxUncovered 条，
	// 供 Cluster 与角色的状态消息说明“超出了哪里”。
	Uncovered []rbacv1.PolicyRule
}

// Classify 判断 rules 相对上限 ceilingRules 的位置。“⊆”用 kube-apiserver 防提权检查的同一份代码
// （k8s.io/component-helpers/auth/rbac/validation.Covers）计算，所以结论就是成员集群的 apiserver 会不会
// 让持有 ceiling 的身份建出这个角色。动词、组与资源的通配按 RBAC 的匹配规则算：上限里没有通配，写通配的
// 规则不会被覆盖。
//
// 内置上限用 TenantCeiling（集群级角色）与 NamespacedCeiling（企业空间级、项目级角色）；带扩展的集群由
// 调用方把扩展的上限部分并进 ceilingRules 再调用。
func Classify(rules, ceilingRules []rbacv1.PolicyRule) Placement {
	covered, uncovered := rbacvalidation.Covers(ceilingRules, rules)
	if len(uncovered) > MaxUncovered {
		uncovered = uncovered[:MaxUncovered]
	}
	return Placement{Covered: covered, ReadOnly: ceiling.IsReadOnlyNonSensitive(rules), Uncovered: uncovered}
}

// TenantCeiling 返回内置的租户上限（matr:agent:tenant-ceiling:builtin）：平台级、集群级角色按它分类。
func TenantCeiling() []rbacv1.PolicyRule { return ceiling.TenantCeilingRules() }

// NamespacedCeiling 返回租户上限里能在命名空间内授予的部分：企业空间级、项目级角色编译成环境命名空间里的
// RoleBinding，按它分类（tenancy 规格 §6.2）。
func NamespacedCeiling() []rbacv1.PolicyRule { return ceiling.Namespaced() }

// Destination 是一个角色的成员集群规则在某个集群上的去向。
type Destination string

const (
	// DestinationTenant：角色进 tenant.roles，绑定进 tenant.cluster（平台级、集群级）或企业空间分片
	// 里的 RoleBinding（企业空间级、项目级），由 matr-applier-tenant 应用。
	DestinationTenant Destination = "Tenant"
	// DestinationSystemAdmin：角色与绑定进 system.admin，由 matr-applier-system 应用，只对完整档。
	DestinationSystemAdmin Destination = "SystemAdmin"
	// DestinationUndeliverable：不下发到这个集群，Reason 说明原因，写进角色的 status.undeliveredClusters
	// 与 Cluster 的状态。
	DestinationUndeliverable Destination = "Undeliverable"
)

// Decision 是 Place 的结论。
type Decision struct {
	Destination Destination
	// Reason 只在 DestinationUndeliverable 时有值，取 iamv1alpha1.UndeliveredReason* 之一。
	Reason string
	// Placement 是分类的依据。
	Placement Placement
}

// Place 按 RFC 0002 §7.1 的“集群级绑定的后果”表、§13.3 与 tenancy C7（决定 K-47）决定级别为 level 的角色的
// 成员集群规则在档位为 p 的集群上去向：
//
//   - 企业空间级、项目级：规则 ⊆ NamespacedCeiling 进 tenant（两种档位相同，另受护栏 1 限定在带归属标签的
//     命名空间里）；否则不下发，ExceedsTenantCeiling。
//   - 平台级、集群级：只读、不含敏感资源且 ⊆ TenantCeiling 的进 tenant（tenant.cluster 在任何档位都只读、
//     不含敏感资源，C7）；其余在完整档进 system.admin（含 ⊆ 上限的写：租户应用身份对集群级资源只有读，
//     建不出它的 ClusterRoleBinding），在 Hub 档不下发：不是只读非敏感的报 NotReadOnlyOnHub，只读但超出
//     上限的（如读扩展的资源）报 ExceedsTenantCeiling。
//
// 规则为空时去向是 tenant：没有可授的，调用方一般不为它生成对象。bindClusterAdmin 另见 PlaceClusterAdmin。
func Place(level names.Level, rules []rbacv1.PolicyRule, p Profile) Decision {
	switch level {
	case names.LevelWorkspace, names.LevelProject:
		pl := Classify(rules, NamespacedCeiling())
		if pl.Covered {
			return Decision{Destination: DestinationTenant, Placement: pl}
		}
		return Decision{Destination: DestinationUndeliverable, Reason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, Placement: pl}
	case names.LevelGlobal, names.LevelCluster:
		pl := Classify(rules, TenantCeiling())
		switch {
		case pl.Covered && pl.ReadOnly:
			return Decision{Destination: DestinationTenant, Placement: pl}
		case p == ProfileFull:
			return Decision{Destination: DestinationSystemAdmin, Placement: pl}
		case !pl.ReadOnly:
			return Decision{Destination: DestinationUndeliverable, Reason: iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub, Placement: pl}
		default:
			return Decision{Destination: DestinationUndeliverable, Reason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, Placement: pl}
		}
	}
	// 未知的级别不下发：宁可少给。
	return Decision{Destination: DestinationUndeliverable, Reason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling}
}

// PlaceClusterAdmin 决定带 bindClusterAdmin 的角色在档位为 p 的集群上，把它的组绑到 cluster-admin 的
// ClusterRoleBinding（matr:admin:<级别>:<角色>，决定 K-26）去向：完整档进 system.admin；Hub 档不下发，
// ClusterAdminNotOnHub（hub 的集群管理员本来就等同平台管理员，RFC 0001 §9.5、RFC 0002 §13.3 ①）。
// 只有平台级与集群级角色能带 bindClusterAdmin（CRD 校验），其他级别一律不下发。
func PlaceClusterAdmin(level names.Level, p Profile) Decision {
	if level != names.LevelGlobal && level != names.LevelCluster {
		return Decision{Destination: DestinationUndeliverable, Reason: iamv1alpha1.UndeliveredReasonExceedsTenantCeiling}
	}
	if p == ProfileFull {
		return Decision{Destination: DestinationSystemAdmin}
	}
	return Decision{Destination: DestinationUndeliverable, Reason: iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub}
}
