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

// Package cni 是主机一侧的 CNI 适配层（RFC 0004 §10 “CNI 适配层”，lc §9.8）：所选 CNI 对主机提出的
// 要求与它在主机上留下的名字，由预检、修复与清理共用，不各写一份。
//
// 适配层只描述，不执行：
//   - 预检（internal/hostops/preflight）按 KernelMin 判 K-02，按 KernelConfig 判 K-04，按 Sysctls 判 K-05，
//     按 Ports 判 N-06、N-07，按 NMUnmanaged 判 C-04；
//   - 修复（internal/hostops/remedy）按同样的清单加载模块、写 NetworkManager 配置、放行防火墙端口；
//   - 清理（internal/hostops/cleanup）只删 CleanupNames 列出的名字（RFC 0004 §11.2 的白名单）。
//     这些名字由 kubeadm.Run 在 Bootstrap 时按 Patterns 登记进安装清单（类别 CNI，lc §9.2.4），在 kubeadm
//     运行之前：Cilium 由 provider 之后装进成员集群，名字登记在先，清理才覆盖得到它留下的东西。
//
// 1.0 只有一种实现：cni/cilium（决定 A-3、S-1）。CNI 本身由 provider 经连接 (1) 装进成员集群（lc §8.6.2），
// 不在主机上安装，所以这里没有“安装”一项。
package cni

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Adapter 是一种 CNI 对主机的要求与它在主机上留下的名字。实现必须是纯数据：同一个版本每次返回相同的值
// （单元测试把它钉住），不读主机。
type Adapter interface {
	// Name 是 CNI 的名字，例如 cilium。
	Name() string
	// Version 是适配的 CNI 版本（版本元组里的值，例如 1.20.5）。
	Version() string
	// KernelMin 是该 CNI 要求的最低内核版本（K-02 与版本元组里其他组件的下限取高者）。
	KernelMin() string
	// KernelConfig 是该 CNI 要求的内核配置项，按组给出（K-04）。
	KernelConfig() []ConfigGroup
	// Sysctls 是该 CNI 要求主机在它启动之前就设好的 sysctl（K-05）。CNI 自己在运行时写的不在这里。
	Sysctls() map[string]string
	// Ports 是该 CNI 在节点上占用或要求节点之间放通的端口（N-06、N-07、C-03）。
	Ports() []Port
	// NMUnmanaged 是 NetworkManager 不该接管的接口，写法为 NetworkManager 的 unmanaged-devices
	// 规格（例如 interface-name:cilium_*）（C-04）。
	NMUnmanaged() []string
	// CleanupNames 是该 CNI 在主机上留下、重置时要删的名字（RFC 0004 §11.2 白名单里属于 CNI 的部分）。
	CleanupNames() CleanupSpec
	// HostBinaries 是该 CNI 要求宿主上存在的用户态程序（S-01）。以容器镜像运行的 CNI 通常没有。
	HostBinaries() []string
}

// Severity 是一组内核配置项缺失时的处置（RFC 0004 §6.1 的“拒绝/告警”）。
type Severity string

const (
	// SeverityRequired：缺项时拒绝；可作为模块加载而没有加载时可修复（K-04）。
	SeverityRequired Severity = "Required"
	// SeverityWarn：缺项时只告警，CNI 照常运行，只是对应的功能不可用。
	SeverityWarn Severity = "Warn"
)

// KernelOption 是一个内核配置项。
type KernelOption struct {
	// Name 是配置项名，带 CONFIG_ 前缀。
	Name string `json:"name"`
	// Module 是该项编为模块（=m）时的模块名，预检据此查 modules.dep 与 /proc/modules，修复据此 modprobe。
	// 只能编入（bool）的项为空：它们只有 =y 与未设两种状态。
	Module string `json:"module,omitempty"`
}

// ConfigGroup 是一组内核配置项，按 CNI 文档的分组给出，处置按组定。
type ConfigGroup struct {
	// Name 是组名（英文，稳定，进预检结果的原因里）。
	Name string `json:"name"`
	// Severity 是组内任一项缺失时的处置。
	Severity Severity `json:"severity"`
	// Options 是组内的配置项。
	Options []KernelOption `json:"options"`
}

// Protocol 是端口的协议。
type Protocol string

// 端口协议的取值。
const (
	TCP Protocol = "tcp"
	UDP Protocol = "udp"
)

// Port 是 CNI 用到的一个端口。
type Port struct {
	// Number 是端口号。
	Number int `json:"number"`
	// Protocol 是协议。
	Protocol Protocol `json:"protocol"`
	// InterNode 为真时节点之间要通：防火墙放行（C-03），节点间探测（N-07）。为假时只在本机监听。
	InterNode bool `json:"interNode"`
	// Required 为真时不通就不能工作；为假时是 CNI 文档写的“推荐”（如健康检查），不通只告警。
	Required bool `json:"required"`
	// Purpose 是用途，给人读。
	Purpose string `json:"purpose"`
}

// String 返回 8472/udp 这样的写法。
func (p Port) String() string { return fmt.Sprintf("%d/%s", p.Number, p.Protocol) }

// CleanupSpec 是 CNI 在主机上留下的名字（RFC 0004 §11.2）。模式只支持末尾一个 *（前缀匹配），
// 清理按名字逐个删除，从不整表清空。
type CleanupSpec struct {
	// Links 是网络接口名的模式（ip link del）。
	Links []string `json:"links"`
	// NetNamespaces 是 CNI 自己建的网络命名空间名的模式（/var/run/netns/<名字>）。容器运行时为 Pod 建的
	// cni-* 不属于某一种 CNI，由通用清理处理。
	NetNamespaces []string `json:"netNamespaces"`
	// TCFilters 是 tc 过滤器名（BPF 程序名）的模式，只删名字匹配的过滤器。
	TCFilters []string `json:"tcFilters"`
	// XDPPrograms 是挂在接口上的 XDP 程序名的模式，只卸下名字匹配的程序，不动别人的 XDP。
	XDPPrograms []string `json:"xdpPrograms"`
	// BPFPins 是 bpffs 下单个钉住的对象（map、程序）的路径或模式，按文件逐个删（unlink）。
	BPFPins []string `json:"bpfPins"`
	// BPFDirs 是 CNI 在 bpffs 下建的目录（Cilium 在 /sys/fs/bpf/cilium 下按 devices/、socketlb/ 等再分层钉住
	// 对象），连同里面的东西一起删。只能是确切的路径，不带模式。
	BPFDirs []string `json:"bpfDirs"`
	// Mounts 是 CNI 自己做的挂载点，先卸载再删目录。
	Mounts []string `json:"mounts"`
	// IPRulePrefs 是策略路由规则的优先级（ip rule del pref N）。
	IPRulePrefs []int `json:"ipRulePrefs"`
	// RouteTables 是 CNI 专用的路由表号（ip route flush table N）。
	RouteTables []int `json:"routeTables"`
	// IPTablesChainPrefixes 是 iptables 链名前缀：删除这些链和跳到它们的规则，不清空整张表。
	IPTablesChainPrefixes []string `json:"iptablesChainPrefixes"`
	// Dirs 是 CNI 的状态目录，连同里面的东西一起删。只能是确切的路径，不带模式。
	Dirs []string `json:"dirs"`
	// Files 是 CNI 写在主机上的单个文件（含 CNI 插件二进制与 sysctl 覆盖文件）。
	Files []string `json:"files"`
	// CNIConfigs 是 CNI 写进 /etc/cni/net.d/ 的配置（含模式），只删这些，不删目录里的其他文件。
	CNIConfigs []string `json:"cniConfigs"`
}

// 安装清单条目的种类（lc §9.2.4 的 Item.Kind 取值里，CNI 用到的几种）。
const (
	KindFile     = "File"
	KindDir      = "Dir"
	KindNetIface = "NetIface"
	KindNetRule  = "NetRule"
	KindMount    = "Mount"
)

// Pattern 是登记进安装清单的一个名字（可以带末尾的 *）。Path 对文件与目录是绝对路径；对网络规则是
// “<类别>:<名字>”，类别取 iptables-chain、ip-rule-pref、route-table、tc-filter、xdp-program。
//
// Kind 决定清理的删法：KindDir 连同内容一起删，KindFile 只删这一项（目录删不掉）。所以 bpffs 下的目录
// （BPFDirs）登记为 KindDir，钉住的单个对象（BPFPins）登记为 KindFile。
type Pattern struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// Patterns 把 CleanupSpec 展开成安装清单条目，顺序固定：清单与清理看到的是同一份名字。kubeadm.Run 在
// Bootstrap 时把它们登记进安装清单（类别 CNI，lc §9.2.4），清理按登记的条目删。
func (s CleanupSpec) Patterns() []Pattern {
	var out []Pattern
	add := func(kind string, paths []string) {
		for _, p := range paths {
			out = append(out, Pattern{Kind: kind, Path: p})
		}
	}
	add(KindNetIface, s.Links)
	for _, n := range s.NetNamespaces {
		out = append(out, Pattern{Kind: KindMount, Path: "/var/run/netns/" + n})
	}
	for _, f := range s.TCFilters {
		out = append(out, Pattern{Kind: KindNetRule, Path: "tc-filter:" + f})
	}
	for _, p := range s.XDPPrograms {
		out = append(out, Pattern{Kind: KindNetRule, Path: "xdp-program:" + p})
	}
	add(KindFile, s.BPFPins)
	add(KindDir, s.BPFDirs)
	add(KindMount, s.Mounts)
	for _, p := range s.IPRulePrefs {
		out = append(out, Pattern{Kind: KindNetRule, Path: fmt.Sprintf("ip-rule-pref:%d", p)})
	}
	for _, t := range s.RouteTables {
		out = append(out, Pattern{Kind: KindNetRule, Path: fmt.Sprintf("route-table:%d", t)})
	}
	for _, c := range s.IPTablesChainPrefixes {
		out = append(out, Pattern{Kind: KindNetRule, Path: "iptables-chain:" + c + "*"})
	}
	add(KindDir, s.Dirs)
	add(KindFile, s.Files)
	add(KindFile, s.CNIConfigs)
	return out
}

// bpffsRoot 是 bpffs 的挂载点。
const bpffsRoot = "/sys/fs/bpf"

// namePattern 是网络对象名（接口、命名空间、BPF 程序、链名前缀）里允许的字符，外加末尾一个 *。
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+\*?$`)

// pathPattern 是主机上的绝对路径，最后一段可以带末尾的 * 或 *.<后缀>。
var pathPattern = regexp.MustCompile(`^(/[A-Za-z0-9_.-]+)+(/\*?[A-Za-z0-9_.-]*\*?)?$`)

var (
	versionPattern = regexp.MustCompile(`^\d+\.\d+(\.\d+)?$`)
	modulePattern  = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	sysctlPattern  = regexp.MustCompile(`^[a-z0-9_.*-]+$`)
	binaryPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
)

// Validate 检查一个适配器给出的值都可以安全地交给清理与预检：名字与路径的写法、端口与协议、组的
// 处置、内核下限的写法。它防的是以后加适配器或改清单时写出“/”或“*”这类会把清理变成整片删除的值。
func Validate(a Adapter) error {
	if a.Name() == "" || a.Version() == "" {
		return fmt.Errorf("cni adapter: empty name or version")
	}
	if !versionPattern.MatchString(a.KernelMin()) {
		return fmt.Errorf("cni adapter %s: kernel minimum %q is not a dotted version", a.Name(), a.KernelMin())
	}
	seen := map[string]bool{}
	for _, g := range a.KernelConfig() {
		if g.Name == "" || len(g.Options) == 0 {
			return fmt.Errorf("cni adapter %s: kernel config group %q is empty", a.Name(), g.Name)
		}
		if g.Severity != SeverityRequired && g.Severity != SeverityWarn {
			return fmt.Errorf("cni adapter %s: kernel config group %s has severity %q", a.Name(), g.Name, g.Severity)
		}
		for _, o := range g.Options {
			if !strings.HasPrefix(o.Name, "CONFIG_") || strings.ToUpper(o.Name) != o.Name {
				return fmt.Errorf("cni adapter %s: kernel option %q is not a CONFIG_ name", a.Name(), o.Name)
			}
			if seen[o.Name] {
				return fmt.Errorf("cni adapter %s: kernel option %s is listed twice", a.Name(), o.Name)
			}
			seen[o.Name] = true
			if o.Module != "" && !modulePattern.MatchString(o.Module) {
				return fmt.Errorf("cni adapter %s: module name %q for %s is invalid", a.Name(), o.Module, o.Name)
			}
		}
	}
	for k, v := range a.Sysctls() {
		if !sysctlPattern.MatchString(k) || v == "" {
			return fmt.Errorf("cni adapter %s: sysctl %q=%q is invalid", a.Name(), k, v)
		}
	}
	for _, p := range a.Ports() {
		if p.Number < 1 || p.Number > 65535 || (p.Protocol != TCP && p.Protocol != UDP) {
			return fmt.Errorf("cni adapter %s: port %s is invalid", a.Name(), p)
		}
	}
	for _, d := range a.NMUnmanaged() {
		name, ok := strings.CutPrefix(d, "interface-name:")
		if !ok || !namePattern.MatchString(name) {
			return fmt.Errorf("cni adapter %s: NetworkManager unmanaged spec %q is not interface-name:<pattern>", a.Name(), d)
		}
	}
	s := a.CleanupNames()
	for _, n := range slices.Concat(s.Links, s.NetNamespaces, s.TCFilters, s.XDPPrograms, s.IPTablesChainPrefixes) {
		if !namePattern.MatchString(n) {
			return fmt.Errorf("cni adapter %s: cleanup name %q is not a name or name prefix", a.Name(), n)
		}
	}
	for _, p := range slices.Concat(s.BPFPins, s.BPFDirs, s.Mounts, s.Dirs, s.Files, s.CNIConfigs) {
		if !pathPattern.MatchString(p) || strings.Contains(p+"/", "/../") || strings.Contains(p+"/", "/./") {
			return fmt.Errorf("cni adapter %s: cleanup path %q is not an absolute path or path pattern", a.Name(), p)
		}
		// 一段以 * 开头的模式（/etc/cni/net.d/*.x）至少要带后缀，且父目录不是根下的系统目录本身。
		if dir, last := splitLast(p); last == "*" || strings.Count(dir, "/") < 2 {
			return fmt.Errorf("cni adapter %s: cleanup path %q is too broad", a.Name(), p)
		}
	}
	// 目录连同内容一起删，模式一旦写宽，删掉的就是整片别人的东西，所以目录只能是确切的路径。
	for _, p := range slices.Concat(s.BPFDirs, s.Dirs) {
		if strings.Contains(p, "*") {
			return fmt.Errorf("cni adapter %s: cleanup directory %q must be an exact path (directories are removed recursively)", a.Name(), p)
		}
	}
	// bpffs 的两类只在 bpffs 里：钉住的对象与目录都不能指到别的文件系统上。
	for _, p := range slices.Concat(s.BPFPins, s.BPFDirs) {
		if !strings.HasPrefix(p, bpffsRoot+"/") {
			return fmt.Errorf("cni adapter %s: BPF cleanup path %q is not under %s", a.Name(), p, bpffsRoot)
		}
	}
	for _, n := range slices.Concat(s.IPRulePrefs, s.RouteTables) {
		if n <= 0 {
			return fmt.Errorf("cni adapter %s: cleanup rule or table number %d is invalid", a.Name(), n)
		}
	}
	for _, b := range a.HostBinaries() {
		if !binaryPattern.MatchString(b) {
			return fmt.Errorf("cni adapter %s: host binary %q is invalid", a.Name(), b)
		}
	}
	return nil
}

func splitLast(p string) (dir, last string) {
	i := strings.LastIndexByte(p, '/')
	return p[:i], p[i+1:]
}
