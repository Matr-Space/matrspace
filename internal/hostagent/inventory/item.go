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
	"strconv"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/opencontainers/go-digest"
)

// Kind 是登记项的种类，决定 Path 的含义。
type Kind string

// 种类（实现规格 lifecycle §9.2.4）。
const (
	// KindFile 是一个文件。
	KindFile Kind = "File"
	// KindDir 是一个目录（清理时连同内容一起删）。
	KindDir Kind = "Dir"
	// KindSystemdUnit 是 systemd 单元名（单元文件另作 File 登记）。
	KindSystemdUnit Kind = "SystemdUnit"
	// KindSysctl 是 /etc/sysctl.d/ 下的配置片段。
	KindSysctl Kind = "Sysctl"
	// KindModulesLoad 是 /etc/modules-load.d/ 下的配置片段。
	KindModulesLoad Kind = "ModulesLoad"
	// KindPackage 是经离线软件源安装的包名。
	KindPackage Kind = "Package"
	// KindNetIface 是网络接口名或名字模式（cilium_*、lxc*）。
	KindNetIface Kind = "NetIface"
	// KindNetRule 是网络规则的标识（表名、链名或其模式，如 iptables:filter:CILIUM_*）。
	KindNetRule Kind = "NetRule"
	// KindMount 是挂载点。
	KindMount Kind = "Mount"
	// KindHostsBlock 是 /etc/hosts 里平台管理的那一段（# BEGIN matrspace-managed … # END）。
	KindHostsBlock Kind = "HostsBlock"
	// KindNMConfig 是 /etc/NetworkManager/conf.d/ 下的配置片段。
	KindNMConfig Kind = "NMConfig"
	// KindFirewallRule 是防火墙规则的标识（firewalld 服务、ufw 规则、nft 表）。
	KindFirewallRule Kind = "FirewallRule"
	// KindImage 是导入 containerd 的镜像引用。
	KindImage Kind = "Image"
)

// Kinds 是全部种类。
var Kinds = []Kind{KindFile, KindDir, KindSystemdUnit, KindSysctl, KindModulesLoad, KindPackage, KindNetIface,
	KindNetRule, KindMount, KindHostsBlock, KindNMConfig, KindFirewallRule, KindImage}

// IsPath 表示这一种类的 Path 是文件系统路径。
func (k Kind) IsPath() bool {
	switch k {
	case KindFile, KindDir, KindSysctl, KindModulesLoad, KindMount, KindHostsBlock, KindNMConfig:
		return true
	}
	return false
}

// hasContent 表示这一种类可以带内容的 digest（文件类与镜像）。
func (k Kind) hasContent() bool {
	switch k {
	case KindFile, KindSysctl, KindModulesLoad, KindHostsBlock, KindNMConfig, KindImage:
		return true
	}
	return false
}

// Category 是登记项的类别：RFC 0004 §11.2 那张表的一行，决定它在 Reset 时的去留。
type Category string

// 类别（实现规格 lifecycle §9.2.4）。
const (
	// KubeadmGenerated 是 kubeadm 生成的文件（静态 Pod 清单、节点 kubeconfig 与证书）。
	KubeadmGenerated Category = "KubeadmGenerated"
	// EtcdData 是控制面的 etcd 数据目录。
	EtcdData Category = "EtcdData"
	// KubeletData 是 kubelet 的 Pod 目录与卷挂载点。
	KubeletData Category = "KubeletData"
	// CNI 是 CNI 配置、接口与网络规则（按 CNI 适配层登记的名字）。
	CNI Category = "CNI"
	// NodeConfig 是平台写入的节点配置（镜像源、审计策略、认证配置、kube-vip 清单、hosts 条目）。
	NodeConfig Category = "NodeConfig"
	// Runtime 是节点运行时（containerd、runc、CNI 插件、crictl、kubeadm/kubelet/kubectl、单元与配置）。
	Runtime Category = "Runtime"
	// StagedArtifact 是已落盘的制品与导入的镜像。
	StagedArtifact Category = "StagedArtifact"
	// PreflightFix 是预检修复的改动。
	PreflightFix Category = "PreflightFix"
	// OSPackage 是经离线软件源安装的宿主包。
	OSPackage Category = "OSPackage"
	// Agent 是主机 agent 自己（二进制、单元、配置、数据目录）。
	Agent Category = "Agent"
)

// Categories 是全部类别。
var Categories = []Category{KubeadmGenerated, EtcdData, KubeletData, CNI, NodeConfig, Runtime, StagedArtifact, PreflightFix, OSPackage, Agent}

// Retention 是一个类别在 Reset 时的去留，按“留得多久”排序。
type Retention int

const (
	// RemovedByReentry：重入（Reset(Reentry)）与回收（Reset(Reclaim)）都删。
	RemovedByReentry Retention = iota
	// RemovedByReclaim：重入保留，回收删。
	RemovedByReclaim
	// KeptByReset：重入与回收都保留（Retire 另有规则：卸载 agent 自己的单元与二进制）。
	KeptByReset
)

// Retention 返回类别在 Reset 时的去留（RFC 0004 §11.2）：
//
//   - kubeadm 生成的文件、etcd 数据、kubelet 数据、CNI、平台写入的节点配置：重入、回收都删。
//   - 已落盘的制品与镜像：重入保留，回收删。
//   - 预检修复、宿主包、agent 自己：都保留。
//   - 节点运行时：都保留。§11.2 的表里没有单列这一行；Reset 自己要用 containerd 与 ctr（删容器、
//     删镜像、最后重启 containerd），回收之后的下一次 StageArtifacts 会重新安装并覆盖它们（决定 L-28），
//     所以它按“宿主上的软件”保留，不按“已落盘的制品”删除。
func (c Category) Retention() Retention {
	switch c {
	case KubeadmGenerated, EtcdData, KubeletData, CNI, NodeConfig:
		return RemovedByReentry
	case StagedArtifact:
		return RemovedByReclaim
	}
	return KeptByReset
}

// Item 是安装清单里的一项。
type Item struct {
	// Kind 是种类。
	Kind Kind `json:"kind"`
	// Path 是路径，或单元名、包名、接口名模式、规则标识、镜像引用（按 Kind）。
	Path string `json:"path"`
	// Category 是类别。
	Category Category `json:"category"`
	// Digest 是内容的 sha256:<hex>（文件类与镜像，可选）。
	Digest string `json:"digest,omitempty"`
	// Op 是来源操作，形如 "<类型>#<序号>"（见 OpRef）。
	Op string `json:"op"`
}

// Key 是一项的标识：种类与路径。
type Key struct {
	Kind Kind
	Path string
}

// Key 返回这一项的标识。
func (it Item) Key() Key { return Key{Kind: it.Kind, Path: it.Path} }

// OpRef 返回来源操作的写法 "<类型>#<序号>"：HostTask 的操作用它的类型与序号；不来自任务的写入
// （matr-hostagent install）用 "Install" 与 0。
func OpRef(opType string, sequence int64) string {
	return opType + "#" + strconv.FormatInt(sequence, 10)
}

// ErrInvalidItem 表示一项不合规。
var ErrInvalidItem = errors.New("invalid install manifest item")

var (
	opRE       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}#[0-9]{1,19}$`)
	unitRE     = regexp.MustCompile(`^[A-Za-z0-9:_.\\@-]{1,250}\.(service|socket|device|mount|automount|swap|target|path|timer|slice|scope)$`)
	packageRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]{0,127}$`)
	ifaceRE    = regexp.MustCompile(`^[A-Za-z0-9_.:@*?-]{1,15}$`)
	ruleNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/=@*?+-]{2,127}$`)
)

// minLiteralPrefix 是名字模式里第一个通配符之前至少要有的字符数：挡住“*”“l*”之类会匹配到别人的
// 接口或规则的模式。
const minLiteralPrefix = 3

// 不能作为登记项路径的系统目录。清理会删登记的目录，所以这些目录本身任何时候都不能登记；它们下面
// 具体的文件或子目录可以。
var protectedPaths = map[string]bool{}

func init() {
	for _, p := range []string{
		"/", "/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib32", "/lib64", "/libx32", "/media", "/mnt",
		"/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/tmp", "/usr", "/var",
		"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib32", "/usr/lib64", "/usr/libexec", "/usr/share", "/usr/include",
		"/usr/local", "/usr/local/bin", "/usr/local/sbin", "/usr/local/lib", "/usr/local/share",
		"/var/lib", "/var/log", "/var/run", "/var/tmp", "/var/cache", "/var/spool", "/var/mail",
		"/etc/systemd", "/etc/systemd/system", "/usr/lib/systemd", "/usr/lib/systemd/system", "/lib/systemd", "/lib/systemd/system",
		"/etc/sysctl.d", "/etc/modules-load.d", "/etc/NetworkManager", "/etc/NetworkManager/conf.d",
		"/etc/cni", "/etc/cni/net.d", "/opt/cni", "/opt/cni/bin", "/etc/containerd", "/etc/containerd/certs.d",
		"/etc/kubernetes", "/etc/kubernetes/manifests", "/etc/kubernetes/pki", "/etc/kubernetes/matrspace",
		"/etc/apt", "/etc/yum.repos.d", "/etc/pki", "/etc/ssl", "/etc/ssh",
		"/etc/kubernetes/node-feature-discovery", "/etc/containerd/conf.d",
	} {
		protectedPaths[p] = true
	}
}

// agent 自己的目录（实现规格 lifecycle §9.1）。
const (
	agentDataDir      = "/var/lib/matr-hostagent"
	agentArtifactsDir = agentDataDir + "/artifacts"
	agentConfigDir    = "/etc/matr-hostagent"
)

// Validate 核对一项本身（与清单里别的项无关的规则）。
func (it Item) Validate() error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s %q: %s", ErrInvalidItem, it.Kind, it.Path, fmt.Sprintf(format, a...))
	}
	if !knownKind(it.Kind) {
		return bad("unknown kind")
	}
	if !knownCategory(it.Category) {
		return bad("unknown category %q", it.Category)
	}
	if !opRE.MatchString(it.Op) {
		return bad("op %q is not <type>#<sequence>", it.Op)
	}
	if it.Digest != "" {
		if !it.Kind.hasContent() {
			return bad("a %s carries no content digest", it.Kind)
		}
		d, err := digest.Parse(it.Digest)
		if err != nil || d.Algorithm() != digest.SHA256 {
			return bad("digest %q is not sha256:<64 lowercase hex>", it.Digest)
		}
	}
	// 种类与类别的搭配：包只属于“宿主包”，宿主包只能是包；镜像只属于“已落盘的制品”；agent 自己只有
	// 文件、目录与单元。
	switch {
	case (it.Kind == KindPackage) != (it.Category == OSPackage):
		return bad("packages and only packages are OSPackage")
	case it.Kind == KindImage && it.Category != StagedArtifact:
		return bad("images are StagedArtifact")
	case it.Category == Agent && it.Kind != KindFile && it.Kind != KindDir && it.Kind != KindSystemdUnit:
		return bad("the agent registers files, directories and units only")
	}
	if it.Kind.IsPath() {
		if err := validatePath(it); err != nil {
			return bad("%v", err)
		}
		return nil
	}
	switch it.Kind {
	case KindSystemdUnit:
		if !unitRE.MatchString(it.Path) {
			return bad("not a systemd unit name")
		}
	case KindPackage:
		if !packageRE.MatchString(it.Path) {
			return bad("not a package name")
		}
	case KindNetIface:
		if !ifaceRE.MatchString(it.Path) {
			return bad("not an interface name or pattern (at most 15 characters)")
		}
		if err := checkPattern(it.Path); err != nil {
			return bad("%v", err)
		}
	case KindNetRule, KindFirewallRule:
		if !ruleNameRE.MatchString(it.Path) {
			return bad("not a rule identifier")
		}
		if err := checkPattern(it.Path); err != nil {
			return bad("%v", err)
		}
	case KindImage:
		if _, err := name.ParseReference(it.Path, name.StrictValidation); err != nil {
			return bad("not an image reference with a tag or digest: %v", err)
		}
	}
	return nil
}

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
		if p != "/etc/hosts" {
			return errors.New("the managed hosts block lives in /etc/hosts")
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
	return nil
}

// checkPattern 要求名字模式在第一个通配符之前至少有 minLiteralPrefix 个字符。
func checkPattern(s string) error {
	if i := strings.IndexAny(s, "*?"); i >= 0 && i < minLiteralPrefix {
		return fmt.Errorf("pattern needs at least %d literal characters before a wildcard", minLiteralPrefix)
	}
	return nil
}

func inDirWithSuffix(p, dir, suffix string) bool {
	return filepath.Dir(p) == dir && strings.HasSuffix(p, suffix) && len(filepath.Base(p)) > len(suffix)
}

// under 表示 p 是 dir 本身或在 dir 之下。
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}

func knownKind(k Kind) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

func knownCategory(c Category) bool {
	for _, x := range Categories {
		if x == c {
			return true
		}
	}
	return false
}
