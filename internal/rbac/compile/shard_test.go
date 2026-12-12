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
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"matrspace.com/matrspace/internal/rbac/names"
)

func groupsN(prefix string, n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("%s%04d", prefix, i)
	}
	return out
}

func shardNames(shards []GroupShard) []string {
	out := make([]string, len(shards))
	for i, s := range shards {
		out[i] = s.Name + "=" + fmt.Sprint(len(s.Groups))
	}
	return out
}

func TestShardGroups(t *testing.T) {
	o := DefaultOptions()
	o.MaxShardNames = 3

	t.Run("split by name count", func(t *testing.T) {
		got, err := shardGroups(ss("matr:authenticated", "matr:global:b", "matr:global:a", "matr:global:a"),
			map[string][]string{"shop": groupsN("matr:workspace:shop:r", 7), "lab": groupsN("matr:workspace:lab:r", 3), "empty": nil}, o)
		if err != nil {
			t.Fatal(err)
		}
		want := ss("platform=3", "ws:lab=3", "ws:shop=3", "ws:shop:1=3", "ws:shop:2=1")
		if !reflect.DeepEqual(shardNames(got), want) {
			t.Errorf("shards = %v, want %v", shardNames(got), want)
		}
		if !reflect.DeepEqual(got[0].Groups, ss("matr:authenticated", "matr:global:a", "matr:global:b")) {
			t.Errorf("platform shard = %v", got[0].Groups)
		}
		// 名字排序后按顺序装：同样的输入同样的切分，片与片之间不重叠，合起来是全部名字。
		var all []string
		for _, s := range got[2:] {
			if !slices.IsSorted(s.Groups) {
				t.Errorf("shard %s not sorted: %v", s.Name, s.Groups)
			}
			all = append(all, s.Groups...)
		}
		if !reflect.DeepEqual(all, groupsN("matr:workspace:shop:r", 7)) {
			t.Errorf("shop shards = %v", all)
		}
		if n := shardNameCount(got); n != 3+3+7 {
			t.Errorf("shardNameCount = %d", n)
		}
	})

	t.Run("split by bytes", func(t *testing.T) {
		o := DefaultOptions()
		o.MaxShardBytes = minShardBytes
		long := make([]string, 100)
		for i := range long {
			long[i] = fmt.Sprintf("matr:project:%s:%s:%02d", strings.Repeat("w", 40), strings.Repeat("p", 40), i)
		}
		got, err := shardGroups(nil, map[string][]string{"w": long}, o)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) < 3 {
			t.Fatalf("expected the bytes limit to split %d long names, got %v", len(long), shardNames(got))
		}
		for _, s := range got[1:] {
			if size := shardBytes(s); size > o.MaxShardBytes {
				t.Errorf("shard %s estimated %d bytes, limit %d", s.Name, size, o.MaxShardBytes)
			}
			// 估计值不小于真实的序列化体积（ShardObjects 生成的 ClusterRole）。
			roles, _ := ShardObjects(names.SideMember, names.ChannelConsole, DefaultMemberImpersonators()[names.ChannelConsole], []GroupShard{s})
			b, err := yaml.Marshal(roles[0])
			if err != nil {
				t.Fatal(err)
			}
			if len(b) > shardBytes(s) {
				t.Errorf("shard %s: estimate %d below the serialized size %d", s.Name, shardBytes(s), len(b))
			}
		}
	})

	t.Run("platform shard over the byte limit is an error", func(t *testing.T) {
		o := DefaultOptions()
		o.MaxShardBytes = minShardBytes
		if _, err := shardGroups(groupsN("matr:cluster:"+strings.Repeat("c", 50)+":r", 100), nil, o); err == nil {
			t.Error("expected an error, got none")
		}
	})
}

func shardBytes(s GroupShard) int {
	n := shardOverheadBytes
	for _, g := range s.Groups {
		n += nameBytes(g)
	}
	return n
}

func TestShardObjects(t *testing.T) {
	shards := []GroupShard{{Name: "platform", Groups: ss("matr:authenticated")}, {Name: "ws:shop", Groups: ss("matr:workspace:shop:admin")}, {Name: "ws:empty"}}
	imps := []rbacv1.Subject{serviceAccount("matr-platform", "b"), serviceAccount("matr-platform", "a")}

	roles, bindings := ShardObjects(names.SideHub, names.ChannelMCP, imps, shards)
	if len(roles) != 2 || len(bindings) != 2 {
		t.Fatalf("got %d roles, %d bindings, want 2 each (empty shards produce nothing)", len(roles), len(bindings))
	}
	r, b := roles[1], bindings[1]
	if r.Name != "matr:hub-impersonator:mcp:groups:ws:shop" || b.Name != r.Name || b.RoleRef.Name != r.Name {
		t.Errorf("names: role %q, binding %q -> %q", r.Name, b.Name, b.RoleRef.Name)
	}
	wantRule := rbacv1.PolicyRule{APIGroups: ss("authentication.k8s.io"), Resources: ss("groups"),
		Verbs: ss("impersonate:user-info"), ResourceNames: ss("matr:workspace:shop:admin")}
	if !reflect.DeepEqual(r.Rules, []rbacv1.PolicyRule{wantRule}) {
		t.Errorf("rules = %s", js(r.Rules))
	}
	if r.Labels[names.LabelImpersonatorGroups] != "hub" || r.Labels[names.LabelCompiled] != names.CompiledHub {
		t.Errorf("hub shard labels = %v", r.Labels)
	}
	if !reflect.DeepEqual(b.Subjects, []rbacv1.Subject{imps[1], imps[0]}) {
		t.Errorf("subjects not sorted: %v", b.Subjects)
	}

	roles, _ = ShardObjects(names.SideMember, names.ChannelConsole, imps, shards)
	if roles[0].Name != "matr:impersonator:console:groups:platform" {
		t.Errorf("member shard name = %q", roles[0].Name)
	}
	if roles[0].Labels[names.LabelImpersonatorGroups] != "member" || roles[0].Labels[names.LabelCompiled] != "" {
		t.Errorf("member shard labels = %v (compiled=hub is only for hub objects)", roles[0].Labels)
	}
	// 输出不与输入共用切片：改输出不改分片。
	roles[0].Rules[0].ResourceNames[0] = "changed"
	if shards[0].Groups[0] != "matr:authenticated" {
		t.Error("ShardObjects shares the group slice with its input")
	}

	if roles, bindings := ShardObjects(names.SideMember, names.ChannelMCP, nil, shards); roles != nil || bindings != nil {
		t.Error("a channel without impersonators must produce no objects")
	}
}
