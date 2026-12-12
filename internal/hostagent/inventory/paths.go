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

package inventory

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 路径类登记项的位置规则。清理删的是登记的路径，所以“登记错了会删错东西”在这里挡；有的路径由
// hub 给的名字拼成（例如 XK21 的 /etc/containerd/certs.d/<镜像仓库>/），拼错时也要挡住。
//
//   - 重置时要删的类别（Retention 不是 KeptByReset）的文件、目录与挂载点，只能在这个类别的允许
//     位置下（categoryRoots，白名单），不靠排除列表：排除列表总会漏掉 /etc/default、/var/lib/dpkg
//     这样的目录。
//   - Agent 类同样只能是固定的几处：二进制与它的链接、单元文件、配置目录。数据目录本身、身份、状态
//     文件、本清单与审计都不能登记成 Agent：Retire 只卸载单元与二进制、销毁身份私钥，审计与状态要
//     保留（RFC 0004 §5.8，lifecycle §9.7.7），不能让“按 Agent 项删除”的实现删掉它们。
//   - 保留的类别（Runtime、PreflightFix）不被重置删除：文件只受下面的排除列表约束（它们装在
//     /usr/local/bin、/etc/containerd 等处，也改 /etc/fstab 之类的系统文件）；目录只能是 systemd 的
//     配置片段目录，免得一个登记过宽的目录让 S-03、S-06 把别人的文件当成平台写的。
//   - /etc/hosts 只能作 HostsBlock 登记（平台只管其中一段）；系统的核心文件不能作 File 登记，只有
//     预检修复改写的三个（/etc/fstab、/etc/hostname、/etc/machine-id）可以登记为 PreflightFix：
//     那是“改过”的记录，任何重置都不删。
//   - 模式（最后一段里的一个 *）只用于要删的类别的文件与挂载点，且只在允许模式的位置下；目录与
//     配置片段不能是模式。
//   - 另有排除列表（protectedPaths）：系统目录本身任何时候都不能登记。

// agent 自己的位置（实现规格 lifecycle §9.1；与 internal/hostagent/config 的 Layout 相同，那边的测试
// 核对两者一致）。
const (
	agentDataDir      = "/var/lib/matr-hostagent"
	agentArtifactsDir = agentDataDir + "/artifacts"
	agentBinDir       = agentDataDir + "/bin"
	agentConfigDir    = "/etc/matr-hostagent"
	agentBinaryLink   = "/usr/local/bin/matr-hostagent"
	agentUnitFile     = "/etc/systemd/system/matr-hostagent.service"
	agentUnitName     = "matr-hostagent.service"
)

// hostsFile 是 /etc/hosts：只能作 HostsBlock 登记。
const hostsFile = "/etc/hosts"

// 不能作为登记项路径的系统目录。它们下面具体的文件或子目录是否可以登记，由上面的位置规则决定。
var protectedPaths = map[string]bool{}

func init() {
	for _, p := range []string{
		"/", "/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib32", "/lib64", "/libx32", "/media", "/mnt",
		"/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/tmp", "/usr", "/var",
		"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib32", "/usr/lib64", "/usr/libexec", "/usr/share", "/usr/include",
		"/usr/local", "/usr/local/bin", "/usr/local/sbin", "/usr/local/lib", "/usr/local/share",
		"/var/lib", "/var/log", "/var/run", "/var/tmp", "/var/cache", "/var/spool", "/var/mail",
		"/etc/systemd", "/etc/systemd/system", "/usr/lib/systemd", "/usr/lib/systemd/system", "/lib/systemd", "/lib/systemd/system",
		"/usr/local/lib/systemd", "/usr/local/lib/systemd/system",
		"/etc/sysctl.d", "/etc/modules-load.d", "/etc/NetworkManager", "/etc/NetworkManager/conf.d",
		"/etc/cni", "/etc/cni/net.d", "/opt/cni", "/opt/cni/bin", "/etc/containerd", "/etc/containerd/certs.d",
		"/etc/kubernetes", "/etc/kubernetes/manifests", "/etc/kubernetes/pki", "/etc/kubernetes/matrspace",
		"/etc/apt", "/etc/yum.repos.d", "/etc/pki", "/etc/ssl", "/etc/ssh",
		"/etc/kubernetes/node-feature-discovery", "/etc/containerd/conf.d",
		"/etc/default", "/etc/security", "/etc/pam.d", "/etc/sudoers.d", "/etc/profile.d", "/etc/cron.d",
		"/etc/udev", "/etc/modprobe.d", "/etc/selinux", "/etc/apparmor.d", "/etc/netplan", "/etc/network", "/etc/chrony",
		"/var/lib/dpkg", "/var/lib/rpm", "/var/lib/apt", "/var/lib/dnf", "/var/lib/containerd", "/var/lib/systemd",
		"/var/lib/kubelet", "/run/netns", "/var/run/netns", "/run/systemd",
		"/sys/fs", "/sys/fs/bpf", "/sys/fs/bpf/tc", "/sys/fs/bpf/tc/globals", "/sys/fs/cgroup",
		agentDataDir, agentArtifactsDir,
	} {
		protectedPaths[p] = true
	}
}

// coreFiles 是系统的核心文件：不能作 File 登记（fixEditedFiles 里的除外）。
var coreFiles = map[string]bool{
	"/etc/passwd": true, "/etc/shadow": true, "/etc/group": true, "/etc/gshadow": true, "/etc/sudoers": true,
	"/etc/fstab": true, "/etc/crypttab": true, "/etc/resolv.conf": true, "/etc/nsswitch.conf": true,
	"/etc/hostname": true, "/etc/machine-id": true, "/etc/os-release": true,
}

// fixEditedFiles 是预检修复改写、要登记改动的核心文件（lifecycle §9.5：C-01 注释掉 fstab 里的交换
// 分区，N-05 改主机名，I-01 重新生成 machine-id）。只能登记为 PreflightFix，任何重置都不删。
var fixEditedFiles = map[string]bool{"/etc/fstab": true, "/etc/hostname": true, "/etc/machine-id": true}

// root 是一个类别的允许位置。
type root struct {
	dir string
	// self 表示 dir 本身可以登记，below 表示 dir 之下（任意深度）可以登记。
	self, below bool
	// filesOnly 表示这里只能登记文件（例如 /etc/cni/net.d 只删 CNI 写的那几个文件，不删目录）。
	filesOnly bool
	// patterns 表示 dir 之下的项最后一段可以带 *。
	patterns bool
}

func (r root) allows(k Kind, p string, pattern bool) bool {
	if (r.filesOnly && k != KindFile) || (pattern && !r.patterns) {
		return false
	}
	switch {
	case p == r.dir:
		return r.self
	case strings.HasPrefix(p, r.dir+"/"):
		return r.below
	}
	return false
}

// categoryRoots 是重置时要删的类别的允许位置（RFC 0004 §11.2 那张表，lifecycle §9.7.6 的清理顺序）。
var categoryRoots = map[Category][]root{
	// kubeadm 与引导数据写的文件：/etc/kubernetes 下（含 pki、静态 Pod 清单），kubelet 的配置，
	// cloud-init 的 write_files 目标与引导完成的哨兵。
	KubeadmGenerated: {
		{dir: "/etc/kubernetes", below: true},
		{dir: "/var/lib/kubelet", below: true},
		{dir: "/run/kubeadm", self: true, below: true},
		{dir: "/run/cluster-api", self: true, below: true},
	},
	EtcdData: {
		{dir: "/var/lib/etcd", self: true, below: true},
	},
	// kubelet 的 Pod 目录与卷挂载点；/var/lib/kubelet 本身不行（声明在它下面的本地卷要保留）。
	KubeletData: {
		{dir: "/var/lib/kubelet", below: true},
	},
	// CNI 适配层登记的名字（RFC 0004 §11.2 所选 CNI 的清单）。
	CNI: {
		{dir: "/etc/cni/net.d", below: true, filesOnly: true, patterns: true},
		{dir: "/opt/cni/bin", below: true, filesOnly: true},
		{dir: "/etc/sysctl.d", below: true, filesOnly: true},
		{dir: "/var/lib/cilium", self: true, below: true},
		{dir: "/run/cilium", self: true, below: true},
		{dir: "/var/run/cilium", self: true, below: true},
		{dir: "/sys/fs/bpf/cilium", self: true, below: true},
		{dir: "/sys/fs/bpf/tc/globals", below: true, patterns: true},
		{dir: "/run/netns", below: true, patterns: true},
		{dir: "/var/run/netns", below: true, patterns: true},
	},
	// 平台写入的节点配置：kube-vip 清单与 /etc/kubernetes/matrspace 下的配置、镜像仓库的
	// certs.d/<仓库>/（XK21）、引导数据写的文件。hosts 条目是 HostsBlock，不在这里。
	NodeConfig: {
		{dir: "/etc/kubernetes", below: true},
		{dir: "/etc/containerd/certs.d", below: true},
		{dir: "/run/kubeadm", self: true, below: true},
		{dir: "/run/cluster-api", self: true, below: true},
	},
	// 已落盘的制品：agent 数据目录的 artifacts/ 下（RFC 0004 §7.3 第 4 步）。
	StagedArtifact: {
		{dir: agentArtifactsDir, below: true},
	},
}

var (
	// systemd 单元的配置片段目录（<单元>.d）。
	unitDropInRE = regexp.MustCompile(`^[A-Za-z0-9:_.\\@-]{1,250}\.(service|socket|device|mount|automount|swap|target|path|timer|slice|scope)\.d$`)
	// systemd 自身组件的配置片段目录（timesyncd.conf.d 等，/etc/systemd 下）。
	confDropInRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}\.conf\.d$`)
	// 放单元配置片段目录的地方。
	unitDirs = []string{"/etc/systemd/system", "/usr/local/lib/systemd/system"}
)

func validatePath(it Item) error {
	p := it.Path
	switch {
	case !filepath.IsAbs(p) || !strings.HasPrefix(p, "/"):
		return errors.New("not an absolute path")
	case filepath.Clean(p) != p:
		return errors.New("not a clean path")
	case strings.ContainsAny(p, "\x00\n\r"):
		return errors.New("control characters in the path")
	case len(p) > 4096:
		return errors.New("path too long")
	case protectedPaths[p]:
		return errors.New("a system directory cannot be registered")
	case strings.Count(p, "/") < 2:
		return errors.New("top-level paths cannot be registered")
	}
	pattern := strings.ContainsAny(p, "*?")
	if pattern {
		if strings.ContainsAny(filepath.Dir(p), "*?") {
			return errors.New("wildcards are allowed in the last path element only")
		}
		if it.Kind != KindFile && it.Kind != KindMount {
			return errors.New("only File and Mount items can be patterns")
		}
		if err := checkPathPattern(filepath.Base(p)); err != nil {
			return err
		}
	}
	switch it.Kind {
	case KindSysctl:
		if !inDirWithSuffix(p, "/etc/sysctl.d", ".conf") {
			return errors.New("sysctl fragments live in /etc/sysctl.d/*.conf")
		}
	case KindModulesLoad:
		if !inDirWithSuffix(p, "/etc/modules-load.d", ".conf") {
			return errors.New("modules-load fragments live in /etc/modules-load.d/*.conf")
		}
	case KindNMConfig:
		if !inDirWithSuffix(p, "/etc/NetworkManager/conf.d", ".conf") {
			return errors.New("NetworkManager fragments live in /etc/NetworkManager/conf.d/*.conf")
		}
	case KindHostsBlock:
		if p != hostsFile {
			return errors.New("the managed hosts block lives in /etc/hosts")
		}
	case KindFile:
		if p == hostsFile {
			return errors.New("/etc/hosts is registered as a HostsBlock (the managed block only), never as a whole file")
		}
		if coreFiles[p] && (it.Category != PreflightFix || !fixEditedFiles[p]) {
			return errors.New("a core system file cannot be registered as a File (only /etc/fstab, /etc/hostname and /etc/machine-id, as PreflightFix edits)")
		}
	}
	// agent 自己的目录：Agent 类可以；数据目录的 artifacts/ 下还可以是 StagedArtifact。身份、审计、
	// 状态文件与本清单因此不会被登记成清理时要删的东西。
	if under(p, agentDataDir) || under(p, agentConfigDir) {
		switch {
		case it.Category == Agent:
		case it.Category == StagedArtifact && strings.HasPrefix(p, agentArtifactsDir+"/"):
		default:
			return fmt.Errorf("only Agent items (and StagedArtifact under %s/) live in the agent's own directories", agentArtifactsDir)
		}
	}
	switch it.Kind {
	case KindFile, KindDir, KindMount:
		return checkLocation(it, pattern)
	}
	return nil
}

// checkLocation 按类别核对文件、目录与挂载点的位置（见本文件开头）。
func checkLocation(it Item, pattern bool) error {
	p := it.Path
	switch {
	case it.Category == Agent:
		if !pattern {
			switch it.Kind {
			case KindFile:
				if p == agentBinaryLink || p == agentUnitFile || strings.HasPrefix(p, agentBinDir+"/") || strings.HasPrefix(p, agentConfigDir+"/") {
					return nil
				}
			case KindDir:
				if p == agentBinDir || p == agentConfigDir {
					return nil
				}
			}
		}
		return fmt.Errorf("the agent registers its binary (%s, under %s/), unit file %s and config directory %s only; "+
			"the data directory, identity, state, manifest and journal are never Agent items (Retire keeps them)",
			agentBinaryLink, agentBinDir, agentUnitFile, agentConfigDir)
	case it.Category.Retention() != KeptByReset:
		roots := categoryRoots[it.Category]
		for _, r := range roots {
			if r.allows(it.Kind, p, pattern) {
				return nil
			}
		}
		var where []string
		for _, r := range roots {
			w := r.dir + "/…"
			if r.self {
				w = r.dir + "[/…]"
			}
			if r.filesOnly {
				w += " (files)"
			}
			if r.patterns {
				w += " (patterns)"
			}
			where = append(where, w)
		}
		return fmt.Errorf("%s %s items that cleanup deletes live only under %s", it.Category, it.Kind, strings.Join(where, ", "))
	default:
		// Runtime 与 PreflightFix：重置不删。
		switch {
		case pattern:
			return errors.New("patterns are only for items that cleanup deletes")
		case it.Kind == KindFile:
			return nil
		case it.Kind == KindMount:
			return fmt.Errorf("%s registers no mounts", it.Category)
		case dropInDir(it.Category, p):
			return nil
		}
		return fmt.Errorf("a %s directory must be a systemd drop-in directory (<unit>.d under %s)", it.Category, strings.Join(unitDirs, " or "))
	}
}

// dropInDir 表示 p 是 systemd 的配置片段目录：单元的 <单元>.d；预检修复另可以是 /etc/systemd 下
// systemd 组件的 <名字>.conf.d（例如 T-01 的 timesyncd.conf.d）。
func dropInDir(c Category, p string) bool {
	d, b := filepath.Dir(p), filepath.Base(p)
	if slices.Contains(unitDirs, d) && unitDropInRE.MatchString(b) {
		return true
	}
	return c == PreflightFix && d == "/etc/systemd" && confDropInRE.MatchString(b)
}

// checkPathPattern 核对路径模式的最后一段：只能有一个 *（不支持 ?），* 之前至少 minLiteralPrefix 个
// 字符（cilium_*），或者 * 在开头而之后至少 minLiteralPrefix 个字符（*.cilium_bak）。
func checkPathPattern(base string) error {
	if strings.ContainsAny(base, "?[]\\") {
		return errors.New("only * is supported in path patterns")
	}
	if strings.Count(base, "*") > 1 {
		return errors.New("at most one * in a path pattern")
	}
	i := strings.IndexByte(base, '*')
	if i >= minLiteralPrefix || (i == 0 && len(base)-1 >= minLiteralPrefix) {
		return nil
	}
	return fmt.Errorf("path pattern needs at least %d literal characters before the * (or after a leading *)", minLiteralPrefix)
}

func inDirWithSuffix(p, dir, suffix string) bool {
	return filepath.Dir(p) == dir && strings.HasSuffix(p, suffix) && len(filepath.Base(p)) > len(suffix)
}

// under 表示 p 是 dir 本身或在 dir 之下。
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}
