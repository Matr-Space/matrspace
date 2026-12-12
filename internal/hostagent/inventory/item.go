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
	// KindFile 是一个文件；清理要删的类别在允许的位置可以写成模式（最后一段一个 *，如
	// /etc/cni/net.d/*.cilium_bak）。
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
	// KindNetRule 是网络规则的标识，写法是“<类别>:<值>”（见 RuleIPTablesChain 等），如
	// iptables-chain:CILIUM_*。
	KindNetRule Kind = "NetRule"
	// KindMount 是挂载点；同样可以写成模式（如网络命名空间 /var/run/netns/cilium-*）。
	KindMount Kind = "Mount"
	// KindHostsBlock 是 /etc/hosts 里平台管理的那一段（# BEGIN matrspace-managed … # END）。
	KindHostsBlock Kind = "HostsBlock"
	// KindNMConfig 是 /etc/NetworkManager/conf.d/ 下的配置片段。
	KindNMConfig Kind = "NMConfig"
	// KindFirewallRule 是防火墙规则的标识，写法是“<后端>:<…>”（firewalld 的服务、ufw 的规则、nft 的
	// 平台表；见 validateFirewallRule）。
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
	opRE      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}#[0-9]{1,19}$`)
	unitRE    = regexp.MustCompile(`^[A-Za-z0-9:_.\\@-]{1,250}\.(service|socket|device|mount|automount|swap|target|path|timer|slice|scope)$`)
	packageRE = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]{0,127}$`)
	ifaceRE   = regexp.MustCompile(`^[A-Za-z0-9_.:@*?-]{1,15}$`)
)

// minLiteralPrefix 是名字模式里第一个通配符之前至少要有的字符数：挡住“*”“l*”之类会匹配到别人的
// 接口或规则的模式。
const minLiteralPrefix = 3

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
		// Retire 停用并删掉 agent 自己的单元（lifecycle §9.7.7）：登记成 Agent 的只能是它的单元。
		if it.Category == Agent && it.Path != agentUnitName {
			return bad("the agent's only unit is %s", agentUnitName)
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
	case KindNetRule:
		if err := validateNetRule(it.Path); err != nil {
			return bad("%v", err)
		}
	case KindFirewallRule:
		if err := validateFirewallRule(it.Path); err != nil {
			return bad("%v", err)
		}
	case KindImage:
		if _, err := name.ParseReference(it.Path, name.StrictValidation); err != nil {
			return bad("not an image reference with a tag or digest: %v", err)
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
