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
	"errors"
	"fmt"
	"maps"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"

	"matrspace.com/matrspace/internal/rbac/names"
)

// GroupShard 是 impersonator“可模拟谁”组清单的一个分片（RFC 0001 §10.3、附录 B.2；tenancy 规格 §10）。
type GroupShard struct {
	// Name 是分片名：platform、ws:<企业空间>、ws:<企业空间>:<n>（names.ShardPlatform、names.WorkspaceShard）。
	Name string
	// Groups 是分片里的组名，已排序、无重复。
	Groups []string
}

// shardOverheadBytes 是分片 ClusterRole 除组名以外的体积的保守估计（元数据、标签、规则的其余字段）。
const shardOverheadBytes = 1 << 10

// nameBytes 是一个组名在 resourceNames 里占的字节：名字加两个引号与一个逗号。
func nameBytes(g string) int { return len(g) + 3 }

// ErrShardLimit：平台分片超过单个分片的名字数上限（MaxShardNames）或体积上限（MaxShardBytes）。Hub 与 Cluster
// 返回的错误包着它，错误文本写明分片、名字数与体积；编译控制器据此在状态里置条件。失败即关：不出这一版，
// 新的授权不生效，已应用的产物不动。删掉的绑定照样立即失效（网关的组展开不再带这个组，tenancy 规格 §11.2），
// 角色内容的收窄则要等分片回到上限之内才下发。
var ErrShardLimit = errors.New("group shard exceeds its limit")

// shardGroups 把组分片（tenancy 规格 §10）：
//
//   - platform：matr:authenticated、平台级与集群级的组。不拆：K-25 定的分片名里没有平台分片的续片。超过名字数
//     或体积上限时返回包着 ErrShardLimit 的错误，不悄悄截断（截断会让这些组的用户在目标上什么都做不了），
//     也不悄悄超限。成员一侧的平台分片只有本集群的集群级组，到不了上限；hub 一侧放全部集群的集群级组，
//     集群数 × 每个集群在用的集群角色数接近 MaxShardNames（初值 1,000）时会到。RFC 0001 §10.3 说任何一片超过
//     1,000 个名字都要再拆，平台分片续片的名字要补进决定记录（跟进项），之后改成与企业空间分片一样按序切分。
//   - ws:<企业空间>：每个企业空间一片，放企业空间与其中项目的组。组名排序后按顺序装，名字数到
//     MaxShardNames 或体积到 MaxShardBytes 时开下一片 ws:<企业空间>:1、:2……同样的输入得到同样的切分。
//
// 空的企业空间不出分片。返回的分片按 platform、企业空间名、片号排序。
func shardGroups(platform []string, workspaces map[string][]string, o Options) ([]GroupShard, error) {
	p := sortedUnique(platform)
	size := shardOverheadBytes
	for _, g := range p {
		size += nameBytes(g)
	}
	if len(p) > o.MaxShardNames || size > o.MaxShardBytes {
		return nil, fmt.Errorf("%w: shard %s would have %d names (limit %d) and %d bytes (limit %d)",
			ErrShardLimit, names.ShardPlatform, len(p), o.MaxShardNames, size, o.MaxShardBytes)
	}
	out := []GroupShard{{Name: names.ShardPlatform, Groups: p}}
	for _, ws := range slices.Sorted(maps.Keys(workspaces)) {
		groups := sortedUnique(workspaces[ws])
		var chunk []string
		size, n := shardOverheadBytes, 0
		flush := func() {
			if len(chunk) > 0 {
				out = append(out, GroupShard{Name: names.WorkspaceShard(ws, n), Groups: chunk})
				n++
			}
			chunk, size = nil, shardOverheadBytes
		}
		for _, g := range groups {
			if len(chunk) == o.MaxShardNames || (len(chunk) > 0 && size+nameBytes(g) > o.MaxShardBytes) {
				flush()
			}
			chunk = append(chunk, g)
			size += nameBytes(g)
		}
		flush()
	}
	return out, nil
}

func sortedUnique(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return slices.Compact(out)
}

// shardNameCount 是全部分片的组名总数，即一个通道的组清单用量（RFC 0001 §10.3 的组清单预算按通道计，
// 各通道内容相同）。
func shardNameCount(shards []GroupShard) int32 {
	n := 0
	for _, s := range shards {
		n += len(s.Groups)
	}
	return int32(n)
}

// ShardObjects 返回一侧一个通道的组清单分片对象：每个分片一个 ClusterRole
// matr:[hub-]impersonator:<通道>:groups:<分片>，规则是 authentication.k8s.io groups 的 impersonate:user-info，
// resourceNames 是分片里的组；一个同名的 ClusterRoleBinding，主体是该通道的 impersonator（决定 K-25）。
// 对象带标签 iam.matrspace.com/impersonator-groups: <side>（网关与 agent 按它读已应用的组清单）；hub 一侧另带
// iam.matrspace.com/compiled: hub。没有 impersonator 时不出对象。
//
// hub 一侧由 Hub 调用；成员一侧（system.impersonation）由系统类渲染器用 ClusterProducts.ImpersonationGroups
// 与成员角色 impersonator 调用（决定 K-24）。
func ShardObjects(side names.Side, ch names.Channel, impersonators []rbacv1.Subject, shards []GroupShard) ([]*rbacv1.ClusterRole, []*rbacv1.ClusterRoleBinding) {
	if len(impersonators) == 0 {
		return nil, nil
	}
	labels := func() map[string]string {
		l := map[string]string{names.LabelImpersonatorGroups: string(side)}
		if side == names.SideHub {
			l[names.LabelCompiled] = names.CompiledHub
		}
		return l
	}
	roles := make([]*rbacv1.ClusterRole, 0, len(shards))
	bindings := make([]*rbacv1.ClusterRoleBinding, 0, len(shards))
	for _, s := range shards {
		if len(s.Groups) == 0 {
			continue
		}
		name := names.GroupShard(side, ch, s.Name)
		roles = append(roles, newClusterRole(name, []rbacv1.PolicyRule{{
			APIGroups:     []string{"authentication.k8s.io"},
			Resources:     []string{"groups"},
			Verbs:         []string{verbImpersonateUserInfo},
			ResourceNames: slices.Clone(s.Groups),
		}}, labels()))
		bindings = append(bindings, newClusterRoleBinding(name, name, impersonators, labels()))
	}
	return roles, bindings
}
