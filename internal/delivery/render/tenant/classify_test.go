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
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/builtin"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

func rule(group, resource string, verbs ...string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: []string{group}, Resources: []string{resource}, Verbs: verbs}
}

func rules(r ...rbacv1.PolicyRule) []rbacv1.PolicyRule { return r }

func TestPlace(t *testing.T) {
	read := []string{"get", "list", "watch"}
	for _, tc := range []struct {
		name  string
		level names.Level
		rules []rbacv1.PolicyRule
		full  Destination
		hub   Destination
		// 不下发时的原因（两档相同时只写一个；hubReason 为空则同 reason）。
		reason, hubReason string
	}{
		{"global non-sensitive read", names.LevelGlobal, ceiling.HubNonSensitive(), DestinationTenant, DestinationTenant, "", ""},
		{"cluster read of pods", names.LevelCluster, rules(rule("", "pods", read...)), DestinationTenant, DestinationTenant, "", ""},
		{"global write inside the ceiling", names.LevelGlobal, rules(rule("", "configmaps", "get", "update")),
			DestinationSystemAdmin, DestinationUndeliverable, "", iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub},
		{"global read of secrets", names.LevelGlobal, rules(rule("", "secrets", "get")),
			DestinationSystemAdmin, DestinationUndeliverable, "", iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub},
		{"cluster node deletion", names.LevelCluster, rules(rule("", "nodes", "delete")),
			DestinationSystemAdmin, DestinationUndeliverable, "", iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub},
		{"global read outside the ceiling", names.LevelGlobal, rules(rule("example.com", "widgets", read...)),
			DestinationSystemAdmin, DestinationUndeliverable, "", iamv1alpha1.UndeliveredReasonExceedsTenantCeiling},
		{"global verb wildcard", names.LevelGlobal, rules(rule("", "pods", "*")),
			DestinationSystemAdmin, DestinationUndeliverable, "", iamv1alpha1.UndeliveredReasonNotReadOnlyOnHub},
		{"workspace edit with exec", names.LevelWorkspace, rules(rule("", "pods/exec", "get", "create"), rule("apps", "deployments", "create", "delete")),
			DestinationTenant, DestinationTenant, "", ""},
		{"project secrets", names.LevelProject, rules(rule("", "secrets", "get", "create", "delete")), DestinationTenant, DestinationTenant, "", ""},
		{"workspace cluster-scoped read", names.LevelWorkspace, rules(rule("", "nodes", "get")),
			DestinationUndeliverable, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, ""},
		{"project namespace deletion", names.LevelProject, rules(rule("", "namespaces", "delete")),
			DestinationUndeliverable, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, ""},
		{"workspace resource wildcard", names.LevelWorkspace, rules(rule("", "*", "get")),
			DestinationUndeliverable, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, ""},
		{"workspace escalate", names.LevelWorkspace, rules(rule("rbac.authorization.k8s.io", "roles", "escalate")),
			DestinationUndeliverable, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, ""},
		{"empty", names.LevelProject, nil, DestinationTenant, DestinationTenant, "", ""},
		{"unknown level", names.Level("org"), rules(rule("", "pods", "get")),
			DestinationUndeliverable, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hubReason := tc.hubReason
			if hubReason == "" {
				hubReason = tc.reason
			}
			if d := Place(tc.level, tc.rules, ProfileFull); d.Destination != tc.full || d.Reason != tc.reason {
				t.Errorf("Full: %s (%s), want %s (%s)", d.Destination, d.Reason, tc.full, tc.reason)
			}
			if d := Place(tc.level, tc.rules, ProfileHub); d.Destination != tc.hub || d.Reason != hubReason {
				t.Errorf("Hub: %s (%s), want %s (%s)", d.Destination, d.Reason, tc.hub, hubReason)
			}
		})
	}
}

func TestPlaceClusterAdmin(t *testing.T) {
	for _, tc := range []struct {
		level  names.Level
		p      Profile
		want   Destination
		reason string
	}{
		{names.LevelGlobal, ProfileFull, DestinationSystemAdmin, ""},
		{names.LevelCluster, ProfileFull, DestinationSystemAdmin, ""},
		{names.LevelGlobal, ProfileHub, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub},
		{names.LevelCluster, ProfileHub, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonClusterAdminNotOnHub},
		{names.LevelWorkspace, ProfileFull, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling},
		{names.LevelProject, ProfileHub, DestinationUndeliverable, iamv1alpha1.UndeliveredReasonExceedsTenantCeiling},
	} {
		if d := PlaceClusterAdmin(tc.level, tc.p); d.Destination != tc.want || d.Reason != tc.reason {
			t.Errorf("PlaceClusterAdmin(%s, %s) = %s (%s), want %s (%s)", tc.level, tc.p, d.Destination, d.Reason, tc.want, tc.reason)
		}
	}
}

// TestBuiltinRolesAreTenant 检查内置目录里每个角色的成员集群规则在两种档位上都进 tenant：内置角色不应需要
// system.admin 才能生效，也不应在 Hub 上被拒（只有 bindClusterAdmin 的那条绑定例外）。
func TestBuiltinRolesAreTenant(t *testing.T) {
	c, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range c.Roles {
		level := r.Kind.Level().Name()
		for _, p := range []Profile{ProfileFull, ProfileHub} {
			if d := Place(level, c.MemberRules(r), p); d.Destination != DestinationTenant {
				t.Errorf("%s %s on %s: %s (%s), uncovered %v", r.Kind, r.Name, p, d.Destination, d.Reason, d.Placement.Uncovered)
			}
		}
	}
}

func TestClassify(t *testing.T) {
	ceil := TenantCeiling()
	if p := Classify(ceil, ceil); !p.Covered || len(p.Uncovered) != 0 {
		t.Fatalf("the ceiling must cover itself: %+v", p)
	}
	// 超出的部分拆成原子规则列出，至多 MaxUncovered 条。
	var many []rbacv1.PolicyRule
	for i := range 2 * MaxUncovered {
		many = append(many, rule("example.com", "r"+string(rune('a'+i)), "get"))
	}
	p := Classify(many, ceil)
	if p.Covered || len(p.Uncovered) != MaxUncovered || !p.ReadOnly {
		t.Fatalf("Classify = covered %v, %d uncovered, read-only %v", p.Covered, len(p.Uncovered), p.ReadOnly)
	}
	p = Classify(rules(rule("", "nodes", "get", "delete")), ceil)
	if p.Covered || p.ReadOnly || len(p.Uncovered) != 1 || p.Uncovered[0].Verbs[0] != "delete" {
		t.Fatalf("Classify = %+v", p)
	}
}
