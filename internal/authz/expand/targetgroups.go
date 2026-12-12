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

// Package expand 是网关的组展开与按目标裁剪（RFC 0001 §4.2 第 11 步、§10.4）：认证时把用户展开成
// 全部平台组，每个下游请求再按目标（成员集群、hub 上的命名空间或对象）裁剪成 TargetGroups。
//
// 本文件只有裁剪结果这一个类型（v0.3.0 计划 §3.1，P0.4）。它的字段不导出，只能由本包构造：签发
// 集群断言与写 hub 侧 impersonation 的函数只接受 TargetGroups，不接受字符串形式的组，组因此只能来自
// 已认证的主体（硬约束 2）。展开索引、Trim 与过滤器 WithGroupExpansion 由 v0.3.0 计划 P2.8 补上；在那
// 之前调用方用 Untrimmed，行为与 v0.3.0-alpha.1 相同。
package expand

import (
	"context"
	"slices"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// Target 是一个下游请求的裁剪目标（RFC 0001 §10.4）。零值表示没有按目标裁剪（Untrimmed）。
//
// v0.3.0 计划 P2.8 按租户规格 §11.3 的表补全 hub 一侧的字段（命名空间、资源与对象名）。
type Target struct {
	// Path 是下游路径：assertion.PathMember（经隧道到成员集群）或 assertion.PathHub（/apis）。
	Path string
	// Cluster 是成员路径上目标集群的不可变 ID（硬约束 3）。
	Cluster assertion.ClusterID
}

// TargetGroups 是按目标裁剪之后的组，绑定到算出它的那个已认证主体。字段不导出，只在本包里构造；
// 零值不代表任何主体，签发方拒收。
type TargetGroups struct {
	groups  []string
	dropped []string
	target  Target
	subject *identity.Identity
}

// Untrimmed 返回不按目标裁剪的组：认证时得到的全部组（v0.3.0-alpha.1 的行为，那时只有内置全局角色的
// 组）。只是 P2.8 装上 WithGroupExpansion 之前的过渡，之后调用方改用 FromContext。
func Untrimmed(id *identity.Identity) TargetGroups {
	if id == nil {
		return TargetGroups{}
	}
	groups := id.Groups() // 已是副本
	if groups == nil {
		groups = []string{}
	}
	return TargetGroups{groups: groups, subject: id}
}

// Groups 返回裁剪后的组的副本：写进断言的 groups 或 hub 侧的 Impersonate-Group。
func (t TargetGroups) Groups() []string { return slices.Clone(t.groups) }

// Dropped 返回裁剪时因与已应用的组清单求交集而去掉的组（只写审计，租户规格 §11.3）。
func (t TargetGroups) Dropped() []string { return slices.Clone(t.dropped) }

// Target 返回裁剪所按的目标；Untrimmed 的为零值。
func (t TargetGroups) Target() Target { return t.target }

// Of 判断这组是不是由 id 这个已认证主体算出来的（同一个 *identity.Identity，即同一个请求）。签发方
// 据此拒绝拿别的请求的组配本请求的主体。
func (t TargetGroups) Of(id *identity.Identity) bool {
	return id != nil && t.subject == id
}

// ForCluster 判断这组能否写进发给集群 c 的断言：没有按目标裁剪（Untrimmed），或正是按成员路径上的
// c 裁剪的。为 hub 命名空间或别的集群裁剪的组不能签给 c（硬约束 3：绑定的集群等于请求的集群）。
func (t TargetGroups) ForCluster(c assertion.ClusterID) bool {
	if t.target == (Target{}) {
		return true
	}
	return c != "" && t.target.Path == assertion.PathMember && t.target.Cluster == c
}

type contextKey struct{}

// NewContext 把裁剪结果放进请求上下文（P2.8 的 WithGroupExpansion 调用）。零值不放。
func NewContext(ctx context.Context, tg TargetGroups) context.Context {
	if tg.subject == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, tg)
}

// FromContext 取出请求上下文里的裁剪结果；没有经过 WithGroupExpansion 时返回 false。
func FromContext(ctx context.Context) (TargetGroups, bool) {
	tg, ok := ctx.Value(contextKey{}).(TargetGroups)
	return tg, ok && tg.subject != nil
}
