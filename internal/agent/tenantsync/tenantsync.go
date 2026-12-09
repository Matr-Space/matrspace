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

// Package tenantsync 是 agent 的租户同步：应用租户类内容（项目的环境命名空间、平台编译的
// RBAC、ResourceQuota、默认 NetworkPolicy、Pod 安全标签），维护命名空间的平台归属标签，并为
// 查询的过滤视图提供“平台组 → 有它的平台绑定的命名空间”的索引。
//
// 设计依据：总体设计 4.3、4.4；RFC 0001 §10（RBAC 编译）、§10.5（命名空间归属）；RFC 0002 §6.5
// （租户内容）、§7.1（命名空间与身份）、§10.5（跨命名空间的候选）。
package tenantsync

import "context"

// Name 是本模块的名字。
const Name = "tenantsync"

// Syncer 是租户同步模块。Start 一直运行到 ctx 取消。
type Syncer interface {
	// Name 返回模块名。
	Name() string
	// Start 运行同步循环，直到 ctx 取消。
	Start(ctx context.Context) error
	// NamespacesForGroups 返回断言里的企业空间组或项目组在其中有平台编译绑定的命名空间，
	// 供 /query 的过滤视图求候选（RFC 0001 §5.4 第 2 点、RFC 0002 §10.5）。
	NamespacesForGroups(groups []string) []string
}

// Noop 是空实现：不应用任何租户内容，索引为空。
type Noop struct{}

var _ Syncer = Noop{}

// Name 实现 Syncer。
func (Noop) Name() string { return Name }

// Start 实现 Syncer。
//
// TODO(RFC 0002 §6.5)：租户分片的应用（按企业空间共用字段管理者）、先收窄后新增，按 RFC 定稿文本实
// 现。
// TODO(RFC 0001 §10.5)：命名空间归属标签 matrspace.com/owner 的维护与引用校验，按 RFC 定稿文本实
// 现。
func (Noop) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// NamespacesForGroups 实现 Syncer。空实现没有任何候选。
//
// TODO(RFC 0002 §10.5)：由常驻缓存里的 Namespace 与 RoleBinding 算出索引。
func (Noop) NamespacesForGroups([]string) []string { return nil }
