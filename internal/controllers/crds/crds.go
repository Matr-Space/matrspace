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

// Package crds 放内核 CRD 的生命周期：以 server-side apply 安装与升级内核自己的六个 API 组的 CRD，
// 以及存储版本迁移。它是总体设计 3.2 列给 matr-controller-manager 的“CRD 生命周期与存储版本迁移”
// 一项的落点。
//
// 为什么不交给 Helm：CRD schema 的演进等同于数据库迁移，Helm 只在首装时创建 crds/ 里的 CRD，之后
// 不升级也不删除；放进 templates/ 又会在 helm uninstall 时连带删除全部平台对象（总体设计 4.6；
// charts/matrspace/README.md）。所以内核 chart 不带 CRD，由本包安装。
//
// 范围只是内核自己的 CRD。扩展包自带的 CRD（含集群生命周期系统扩展）由扩展控制器接管与升级
// （RFC 0003 §5.3 crdAdoption、§5.5、§5.8；internal/controllers/extension）；阶段一的
// cluster-lifecycle 由 matrctl 单独安装（RFC 0004 §17.2 第 7 步）。
//
// 设计依据：总体设计 3.2、4.6“CRD 生命周期”、11.3（存储版本迁移器排在 A 线阶段三，并入
// “CRD 迁移与升级路径”）。
//
// TODO(总体设计 4.6)：内核 CRD 的打包方式，例如以 go:embed 嵌入 config/crd/bases（要先把生成目录
// 挪到可嵌入的包内，或由构建步骤复制），随安装器的实现定。
// TODO(总体设计 4.6)：安装要先于各控制器的 informer（缺 CRD 时缓存同步不了）：例如在 Manager 启动前
// 单独运行一次，或让控制器等到 CRD 为 Established；顺序随实现定。在那之前开发期手工安装
// （make install-crds）。
package crds

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// Name 是本 Runnable 在日志里的名字。
const Name = "crd-lifecycle"

// FieldManager 是安装内核 CRD 时 server-side apply 的字段管理者。
//
// TODO(总体设计 4.6)：名字随实现写定，以 RFC 定稿文本为准（脚手架时取 matr-controller-manager）；扩展的
// CRD 用 matr-extension（RFC 0004 §17.2 第 7 步）。
const FieldManager = "matr-controller-manager"

// Installer 以 server-side apply 安装与升级内核 CRD。
//
// TODO(总体设计 4.6)：升级前的兼容检查（只允许向后兼容的 schema 变更）与失败时的回退。
type Installer interface {
	// Install 把内核 CRD 应用到当前版本，并等它们 Established。
	Install(ctx context.Context) error
}

// StorageVersionMigrator 把某个 CRD 的已存对象重写成当前的存储版本，之后才能从 CRD 的
// status.storedVersions 里去掉旧版本。
//
// Kubernetes 内置的 StorageVersionMigration 到 1.37 才 GA，以 1.36 为基线时不能依赖它，所以自带
// 迁移器（总体设计 4.6）。
//
// TODO(总体设计 4.6、11.3)：迁移器排在 A 线阶段三（v0.6 → 1.0 的升级路径），在那之前只有接口。
type StorageVersionMigrator interface {
	// Migrate 迁移名为 crd 的 CRD 的全部对象。
	Migrate(ctx context.Context, crd string) error
}

// Runnable 是挂在 Manager 上的 CRD 生命周期任务，只在选主的持有者上运行。
//
// 脚手架阶段 Installer 与 Migrator 都没有实现，Runnable 只等待 ctx 取消。
type Runnable struct {
	// Installer 为 nil 时不安装。
	Installer Installer
	// Migrator 为 nil 时不迁移。
	Migrator StorageVersionMigrator
}

var (
	_ manager.Runnable               = (*Runnable)(nil)
	_ manager.LeaderElectionRunnable = (*Runnable)(nil)
)

// Start 实现 manager.Runnable。
//
// TODO(总体设计 4.6)：调用 Installer.Install，再对需要的 CRD 调用 Migrator.Migrate。
func (r *Runnable) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// NeedLeaderElection 实现 manager.LeaderElectionRunnable：多副本时只有持有者安装与迁移。
func (r *Runnable) NeedLeaderElection() bool { return true }
