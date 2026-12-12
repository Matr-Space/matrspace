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

package apply

import (
	"slices"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"

	"matrspace.com/matrspace/internal/rbac/names"
)

func shardCR(t *testing.T, ch names.Channel, shard string, groups ...string) *rbacv1.ClusterRole {
	t.Helper()
	return &rbacv1.ClusterRole{
		ObjectMeta: om("", names.GroupShard(names.SideMember, ch, shard)),
		Rules:      []rbacv1.PolicyRule{rule(ss("authentication.k8s.io"), ss("groups"), ss(verbImpersonateUserInfo), groups...)},
	}
}

func TestImpersonationGroups(t *testing.T) {
	hubShard := crU(t, names.GroupShard(names.SideHub, names.ChannelConsole, "platform"),
		rule(ss("authentication.k8s.io"), ss("groups"), ss(verbImpersonateUserInfo), "hub-only"))
	unnamed := crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, "ws:wild"),
		rule(ss("authentication.k8s.io"), ss("groups"), ss(verbImpersonateUserInfo)))
	otherVerb := crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, "ws:verb"),
		rule(ss("authentication.k8s.io"), ss("groups"), ss("impersonate"), "wrong-verb"))
	g := impersonationGroups(objs(
		crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, "platform"), shardCR(t, names.ChannelConsole, "platform", "matr:authenticated", "matr:global:viewer").Rules...),
		crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, "ws:shop"), shardCR(t, names.ChannelConsole, "ws:shop", "matr:workspace:shop:admin").Rules...),
		crU(t, names.GroupShard(names.SideMember, names.ChannelMCP, "platform"), shardCR(t, names.ChannelMCP, "platform", "matr:authenticated").Rules...),
		crU(t, names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorCeiling), rule(ss("*"), ss("*"), ss("get"))),
		hubShard, unnamed, otherVerb,
	))
	if got := g[names.ChannelConsole].List(); !slices.Equal(got, []string{"matr:authenticated", "matr:global:viewer", "matr:workspace:shop:admin"}) {
		t.Fatalf("console groups = %v", got)
	}
	if got := g[names.ChannelMCP].List(); !slices.Equal(got, []string{"matr:authenticated"}) {
		t.Fatalf("mcp groups = %v", got)
	}
}

func TestNarrowGroupsBeforeWrites(t *testing.T) {
	a := &Applier{}
	if _, ok := a.AppliedImpersonationGroups(names.ChannelConsole); ok {
		t.Fatal("groups must be unknown before the first apply")
	}
	old := objs(crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, "platform"), shardCR(t, names.ChannelConsole, "platform", "a", "b").Rules...))
	next := objs(crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, "platform"), shardCR(t, names.ChannelConsole, "platform", "b", "c").Rules...))
	a.setGroups(old)
	a.narrowGroups(next, old)
	g, ok := a.AppliedImpersonationGroups(names.ChannelConsole)
	if !ok || !slices.Equal(g.List(), []string{"b"}) || g.Has("a") || g.Has("c") || g.Len() != 1 {
		t.Fatalf("narrowed groups = %v", g.List())
	}
	a.setGroups(next)
	if g, _ := a.AppliedImpersonationGroups(names.ChannelConsole); !g.Has("c") {
		t.Fatal("widened groups must include c")
	}
}
