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

package compile

import (
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Placement 是角色的成员规则下发到哪里（RFC 0002 §6.5、§7.1）。
type Placement string

const (
	// PlacementNone：没有成员规则，成员集群上不建角色与绑定（组仍进组清单，见 Cluster）。
	PlacementNone Placement = ""
	// PlacementTenantRoles：企业空间级、项目级角色，ClusterRole 进 tenant.roles，RoleBinding 进企业空间分片。
	PlacementTenantRoles Placement = "TenantRoles"
	// PlacementTenantCluster：只读、不含敏感资源、在租户上限之内的平台级、集群级角色，ClusterRole 进
	// tenant.roles，ClusterRoleBinding 进 tenant.cluster。
	PlacementTenantCluster Placement = "TenantCluster"
	// PlacementSystemAdmin：完整档上其余的平台级、集群级角色，角色与绑定都进 system.admin，由
	// matr-applier-system 应用（tenancy C7）。也用于 bindClusterAdmin 的 cluster-admin 绑定。
	PlacementSystemAdmin Placement = "SystemAdmin"
	// PlacementUndeliverable：不下发，原因取 iamv1alpha1.UndeliveredReason*。
	PlacementUndeliverable Placement = "Undeliverable"
)

// Classification 是一个角色在某个档位上的去向。
type Classification struct {
	// Member 是成员规则的去向；Undeliverable 时 MemberReason 是原因。
	Member       Placement
	MemberReason string
	// ClusterAdmin 是 bindClusterAdmin 的 cluster-admin 绑定的去向：不带它时为 PlacementNone；完整档为
	// SystemAdmin；Hub 类型与受限档为 Undeliverable，原因 ClusterAdminNotOnHub（RFC 0001 §9.5）。
	ClusterAdmin       Placement
	ClusterAdminReason string
}

// Classify 按档位给展平后的角色分类（tenancy 规格 §6.2，K-47 的 C7）：
//
//   - 企业空间级、项目级：成员规则在 ceiling.Namespaced 之内 → TenantRoles，否则不下发（ExceedsTenantCeiling）。
//     这类角色编译成环境命名空间里的 RoleBinding，三个档位一样。
//   - 平台级、集群级：只读、不含敏感资源、且在租户上限之内 → TenantCluster（任何档位，护栏 3 因此在各档位
//     一致）；否则完整档 → SystemAdmin；Hub 类型与受限档不下发：不是只读或含敏感资源时原因为
//     NotReadOnlyOnHub，只读但超出租户上限时为 ExceedsTenantCeiling。
//
// 受限档按 RFC 0002 §7.1 表里与 Hub 类型同一列的规则分类；v0.3.0 不提供受限档，Cluster 对它直接报错。
func Classify(f Flat, p Profile) Classification {
	var c Classification
	if f.BindClusterAdmin && (f.Key.Kind == iamv1alpha1.RoleKindGlobal || f.Key.Kind == iamv1alpha1.RoleKindMemberCluster) {
		if p == ProfileFull {
			c.ClusterAdmin = PlacementSystemAdmin
		} else {
			c.ClusterAdmin, c.ClusterAdminReason = PlacementUndeliverable, iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub
		}
	}
	if len(f.Member) == 0 {
		return c
	}
	switch f.Key.Level() {
	case names.LevelWorkspace, names.LevelProject:
		if covers(namespacedCeiling(), f.Member) {
			c.Member = PlacementTenantRoles
		} else {
			c.Member, c.MemberReason = PlacementUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling
		}
	case names.LevelGlobal, names.LevelCluster:
		readOnly := readOnlyNonSensitive(f.Member)
		within := covers(tenantCeiling(), f.Member)
		switch {
		case readOnly && within:
			c.Member = PlacementTenantCluster
		case p == ProfileFull:
			c.Member = PlacementSystemAdmin
		case !readOnly:
			c.Member, c.MemberReason = PlacementUndeliverable, iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub
		default:
			c.Member, c.MemberReason = PlacementUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling
		}
	}
	return c
}
