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

package config

import (
	"errors"
	"fmt"
	"path/filepath"

	"matrspace.com/matrspace/internal/hostagent/inventory"
	"matrspace.com/matrspace/internal/hostagent/journal"
	"matrspace.com/matrspace/internal/hostagent/state"
	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

// 主机上的固定位置（实现规格 lifecycle §9.1）。
const (
	// DefaultConfigFile 是配置文件。
	DefaultConfigFile = "/etc/matr-hostagent/config.json"
	// DefaultDataDir 是 agent 的数据目录（0700）。
	DefaultDataDir = "/var/lib/matr-hostagent"
	// UnitFile 是 systemd 单元文件。
	UnitFile = "/etc/systemd/system/matr-hostagent.service"
	// UnitName 是 systemd 单元名。
	UnitName = "matr-hostagent.service"
	// BinaryLink 是 PATH 里的符号链接，指向数据目录 bin/ 下校验过的二进制（Retire 只删一个文件）。
	BinaryLink = "/usr/local/bin/matr-hostagent"
	// PlatformConfigDir 是控制面节点上保留的平台配置目录（RFC 0004 §15.3；v0.3.0 为空）。
	PlatformConfigDir = "/etc/kubernetes/matrspace"
)

const privateDirMode = 0o700

// Layout 是配置文件与数据目录的位置。生产用 DefaultLayout；测试与主机模拟（L-18）用 Under 把它们
// 挪到一个根目录下。
type Layout struct {
	ConfigFile string
	DataDir    string
}

// DefaultLayout 返回主机上的默认位置。
func DefaultLayout() Layout {
	return Layout{ConfigFile: DefaultConfigFile, DataDir: DefaultDataDir}
}

// Under 返回把各路径挂到 root 之下的布局。
func (l Layout) Under(root string) Layout {
	return Layout{ConfigFile: filepath.Join(root, l.ConfigFile), DataDir: filepath.Join(root, l.DataDir)}
}

// StateFile 是状态文件（§9.2.2）。
func (l Layout) StateFile() string { return filepath.Join(l.DataDir, state.FileName) }

// ManifestFile 是安装清单（§9.2.4）。
func (l Layout) ManifestFile() string { return filepath.Join(l.DataDir, inventory.FileName) }

// JournalDir 是本地审计目录（§9.2.3）。
func (l Layout) JournalDir() string { return filepath.Join(l.DataDir, journal.DirName) }

// IdentityDir 是身份目录：key.pem、cert.pem、pending.key、pending.json、入网前的 token（0700）。
func (l Layout) IdentityDir() string { return filepath.Join(l.DataDir, "id") }

// ArtifactsDir 是按 digest 落盘的制品目录（RFC 0004 §7.3 第 4 步）。
func (l Layout) ArtifactsDir() string { return filepath.Join(l.DataDir, "artifacts") }

// BinDir 是校验过的 agent 二进制所在的目录。
func (l Layout) BinDir() string { return filepath.Join(l.DataDir, "bin") }

// Ensure 创建（或核对）配置目录与数据目录下的私有目录：本进程有效用户所有、0700、组与其他用户
// 不可写、不是符号链接。审计目录由 journal.Open 创建。
func (l Layout) Ensure() error {
	var errs []error
	for _, d := range []string{filepath.Dir(l.ConfigFile), l.DataDir, l.IdentityDir(), l.ArtifactsDir(), l.BinDir()} {
		if err := atomicfile.EnsurePrivateDir(d, privateDirMode); err != nil {
			errs = append(errs, fmt.Errorf("host agent layout: %w", err))
		}
	}
	return errors.Join(errs...)
}
