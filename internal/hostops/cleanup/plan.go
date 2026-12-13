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

package cleanup

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"matrspace.com/matrspace/internal/hostagent/inventory"
)

// Semantics 是 Reset 的语义（RFC 0004 §11.2；HostTask 的 ResetOp.semantics）。
type Semantics string

const (
	// Reentry 是同机重入：保留本地卷、镜像、已落盘的制品与预检修复。
	Reentry Semantics = "Reentry"
	// Reclaim 是回收：另删 containerd 的 k8s.io 名字空间里的全部镜像（不只是登记的）、已落盘的制品与
	// 声明的本地卷目录里的内容。
	Reclaim Semantics = "Reclaim"
)

// Tree 是 kubeadm reset 自己负责的一棵目录树（白名单里不经安装清单的那一部分，总体设计 4.5）。
type Tree struct {
	// Path 是树根。
	Path string `json:"path"`
	// UnmountBelow 表示树里的挂载点可以先卸载再删：kubelet 给 Pod 的卷做的挂载（kubeadm reset 同样卸载
	// /var/lib/kubelet 下的挂载）。别的树里出现挂载点时不卸载，也不进到里面去删。
	UnmountBelow bool `json:"unmountBelow,omitempty"`
}

// kubeletDir 是 kubelet 的根目录：kubeadmTrees 里唯一 UnmountBelow 的一棵，本地卷不能在它里面
// （localVolumeForbidden），kubelet 或容器可能还在时 Run 不删它（workloadsGone）。
const kubeletDir = "/var/lib/kubelet"

// kubeadmTrees 是 kubeadm 拥有的目录树（lifecycle §9.7.6 的倒数第二步）。kubeadm reset 已经删了其中
// 它生成的文件；这里把剩下的连同目录一起删，保留的子树见 Plan.Keep 与 platformConfigDir。
var kubeadmTrees = []Tree{
	{Path: "/etc/kubernetes"},
	{Path: kubeletDir, UnmountBelow: true},
	{Path: "/var/lib/etcd"},
	{Path: "/run/kubeadm"},
	{Path: "/run/cluster-api"},
}

// kubelet 的 Pod 日志（RFC 0004 §11.2 “kubelet 的 Pod 目录”；检查点 1 的 S17）。kubeadm reset 不删它们，安装
// 清单也登记不了（/var/log 是系统目录，KubeletData 只能登记在 /var/lib/kubelet 下），所以同 kubeadmTrees
// 一样是固定的名字，两种语义都删，kubelet 或容器可能还在时不删（workloadsGone）。
const (
	// podLogDir 是 kubelet 的 podLogsDir：容器的标准输出与标准错误写在 <命名空间>_<Pod>_<UID>/<容器>/<n>.log。
	// 取默认值：引导适配器不接受 KubeletConfiguration（internal/hostops/kubeadm），平台改不了它。
	podLogDir = "/var/log/pods"
	// containerLogDir 是 kubelet 给每个容器的日志建符号链接的目录（<Pod>_<命名空间>_<容器>-<容器 ID>.log
	// → podLogDir 里的文件），日志采集器按它找日志。目录本身与里面别的东西不是 kubelet 的，不动。
	containerLogDir = "/var/log/containers"
)

// 清理从不删除的位置（Plan.Keep 的固定部分）。它们和它们下面的东西都不删，也不能是任何删除项。
const (
	// nfdDir 是 node-feature-discovery 的本地特征目录（features.d 与 source.d）：GPU 驱动与特征钩子写在
	// 这里，Reset 不删（计划 XK27）。它在 /etc/kubernetes 下，所以要在删那棵树时跳过。
	nfdDir = "/etc/kubernetes/node-feature-discovery"
	// containerdDropInDir 是 containerd 的配置片段目录：GPU 容器工具包的片段写在这里（计划 XK27）。
	containerdDropInDir = "/etc/containerd/conf.d"
	// agentDataDir 与 agentConfigDir 是主机 agent 自己的目录：身份、状态、安装清单、审计永不删除
	// （lifecycle §9.7.6 “Never”）。回收时 artifacts/ 下登记的制品例外。
	agentDataDir      = "/var/lib/matr-hostagent"
	agentArtifactsDir = agentDataDir + "/artifacts"
	agentConfigDir    = "/etc/matr-hostagent"
)

// platformConfigDir 是控制面节点上保留的平台配置目录（RFC 0004 §15.3）：删 /etc/kubernetes 时跳过它
// （lifecycle §9.7.6 “except matrspace/”），但登记在它下面的节点配置照样按登记项删除。
const platformConfigDir = "/etc/kubernetes/matrspace"

// 不经安装清单的固定名字（lifecycle §9.7.6）。
var (
	// runtimeNetNamespaces 是容器运行时为每个 Pod 沙箱建的网络命名空间（containerd 的 CRI 起名
	// cni-<UUID>）：属于“containerd 的容器”（RFC 0004 §11.2），不属于某一种 CNI，所以不由 CNI 适配层
	// 登记。
	runtimeNetNamespaces = []string{"cni-*"}
	// kubeletChains 是 kubelet 自己建的 iptables 链（存在时才删）。
	kubeletChains = []string{"KUBE-FIREWALL", "KUBE-KUBELET-CANARY"}
)

// PathTarget 是一个要删的文件系统路径。
type PathTarget struct {
	// Path 是主机路径；文件的最后一段可以带一个 *（登记的模式，如 /etc/cni/net.d/*.cilium_bak）。
	Path string `json:"path"`
	// Dir 表示目录：连同内容一起删（不进到挂载点与保留的子树里）。为假时只删文件，模式也只匹配文件。
	Dir bool `json:"dir,omitempty"`
}

// Plan 是一次 Reset 要做的事：按 lifecycle §9.7.6 的顺序分组，每组的内容来自安装清单里登记的项
// （RFC 0004 §11.2 白名单）与上面几项固定的名字。Plan 是纯数据，BuildPlan 生成，Run 执行，测试可以
// 直接比对。
type Plan struct {
	Semantics Semantics `json:"semantics"`

	// NetNamespaces 是要删的网络命名空间名（模式）：cni-* 与登记在 /var/run/netns/、/run/netns/ 下的。
	NetNamespaces []string `json:"netNamespaces,omitempty"`
	// TCFilters 是要删的 tc 过滤器名（BPF 程序名的模式）。
	TCFilters []string `json:"tcFilters,omitempty"`
	// XDPPrograms 是要从接口上卸下的 XDP 程序名（模式）。
	XDPPrograms []string `json:"xdpPrograms,omitempty"`
	// BPF 是 bpffs 里登记的钉住对象（文件，可为模式）与目录。
	BPF []PathTarget `json:"bpf,omitempty"`
	// Mounts 是要卸载的挂载点（网络命名空间之外的，如 /run/cilium/cgroupv2），可为模式。
	Mounts []string `json:"mounts,omitempty"`
	// IPRulePrefs 是要删的策略路由规则的优先级。
	IPRulePrefs []int `json:"ipRulePrefs,omitempty"`
	// RouteTables 是要清空的路由表号。
	RouteTables []uint32 `json:"routeTables,omitempty"`
	// Links 是要删的网络接口名（模式）。
	Links []string `json:"links,omitempty"`
	// VIPs 是要从任何接口上删掉的 <VIP>/32（本机运行 kube-vip 时状态文件里的地址，lifecycle F-8）。
	VIPs []netip.Addr `json:"vips,omitempty"`
	// CNIFiles 是 CNI 类别里登记的文件与目录（bpffs 之外）。
	CNIFiles []PathTarget `json:"cniFiles,omitempty"`
	// IPTablesChains 是要删的 iptables 链（名字或末尾带 * 的前缀模式）：登记的 iptables-chain 与 kubelet
	// 的两条链。只删这些链与跳到它们的规则，从不清空整张表。
	IPTablesChains []string `json:"iptablesChains,omitempty"`
	// Trees 是 kubeadm 拥有的目录树。
	Trees []Tree `json:"trees,omitempty"`
	// NodeFiles 是 kubeadm 生成的文件、etcd 与 kubelet 数据、平台写入的节点配置里登记的文件与目录。
	// 多半已经随 Trees 删掉；/etc/kubernetes/matrspace 下的、/etc/containerd/certs.d 下的只经这里删。
	NodeFiles []PathTarget `json:"nodeFiles,omitempty"`
	// PodLogDir 是 kubelet 的 Pod 日志目录（/var/log/pods）：两种语义都删里面的全部东西，目录本身留下。
	PodLogDir string `json:"podLogDir,omitempty"`
	// ContainerLogDir 是 kubelet 给容器日志建符号链接的目录（/var/log/containers）：只删其中名字以 .log
	// 结尾、目标落在 PodLogDir 之内的符号链接（kubelet 建的那些），目录与别的项留下。
	ContainerLogDir string `json:"containerLogDir,omitempty"`
	// HostsBlock 表示 /etc/hosts 里平台管理的那一段登记在要删的类别里：删掉那一段，不动别的行。
	HostsBlock bool `json:"hostsBlock,omitempty"`
	// Images 是安装清单里登记的镜像（只在回收时；已暂存的平台镜像），Run 成功之后随 Removed 注销。
	// 回收删的不只是它们：Images 一步删 containerd 的 k8s.io 名字空间里的全部镜像（RFC 0004 §11.2
	// “containerd 的镜像：回收 删”，见 runner.images），kubelet 为租户的 Pod 拉下的镜像从不登记。
	Images []string `json:"images,omitempty"`
	// StagedArtifacts 是要删的已落盘制品（只在回收时）。
	StagedArtifacts []PathTarget `json:"stagedArtifacts,omitempty"`
	// LocalVolumes 是声明的本地卷目录（Host.spec.storage.dataPaths 里 class 为 LocalVolume 的路径）。
	// 两种语义下都不删目录本身、删树时都跳过；回收时删它们里面的内容（Run 先经 Env.VerifyLocalVolumes
	// 按 D-04 再校验一次，RFC 0004 §11.2 “路径校验”）。不能在 /var/lib/kubelet 里：kubeadm reset 会清空
	// 那里（见 localVolumeForbidden）。
	LocalVolumes []string `json:"localVolumes,omitempty"`
	// Keep 是清理从不进入的子树：node-feature-discovery 与 containerd 的配置片段目录（XK27）、agent
	// 的目录、本地卷。删除项不能落在它们里面。
	Keep []string `json:"keep,omitempty"`

	// Removed 是这次 Reset 删除的登记项：Run 成功之后调用方把它们从安装清单注销（先删除、后注销）。
	Removed []inventory.Item `json:"removed,omitempty"`
	// Kept 是保留的登记项（预检修复、宿主包、agent、节点运行时；重入时另有镜像与已落盘的制品）。
	Kept []inventory.Item `json:"kept,omitempty"`
}

// Options 是 BuildPlan 的输入。
type Options struct {
	// Semantics 是 Reset 的语义。
	Semantics Semantics
	// Manifest 是安装清单（inventory.Store.Load 的结果）。
	Manifest *inventory.Manifest
	// LocalVolumes 是 Host.spec.storage.dataPaths 里 class 为 LocalVolume 的路径（经 hub 代理读到的）。
	LocalVolumes []string
	// VIPs 是状态文件里本机 kube-vip 的地址（state.KubeVIP.Address）；没有运行 kube-vip 时为空。
	VIPs []netip.Addr
}

// ErrInvalidPlan 表示输入不能生成一份安全的计划：什么都不删。
var ErrInvalidPlan = errors.New("cleanup: invalid plan input")

// removes 表示类别在这一语义下要删除。
func (s Semantics) removes(c inventory.Category) bool {
	switch c.Retention() {
	case inventory.RemovedByReentry:
		return true
	case inventory.RemovedByReclaim:
		return s == Reclaim
	}
	return false
}

// BuildPlan 按安装清单与语义生成计划。
//
// 每个登记项按类别决定去留（inventory.Category.Retention，RFC 0004 §11.2 的表）：kubeadm 生成的文件、
// etcd 与 kubelet 数据、CNI、平台写入的节点配置两种语义都删；镜像与已落盘的制品只在回收时删；预检
// 修复、宿主包、agent 与节点运行时从不删。删除的项按种类分进各组（接口、规则、挂载、文件……）。
//
// 输入不合规时返回 ErrInvalidPlan，不给出部分计划：清单违反规则、语义未知、本地卷不是规范路径或落在
// 系统目录、/var/lib/kubelet 这类子树里（checkLocalVolume）、VIP 不是单播 IPv4、删除项落在 Keep 的
// 子树里，或者登记了清理不认识的“种类 × 类别”组合（例如要删的类别里登记了 systemd 单元）。宁可整个
// Reset 失败，也不静默漏删或多删。
func BuildPlan(o Options) (*Plan, error) {
	bad := func(format string, a ...any) (*Plan, error) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidPlan, fmt.Sprintf(format, a...))
	}
	if o.Semantics != Reentry && o.Semantics != Reclaim {
		return bad("unknown semantics %q", o.Semantics)
	}
	if o.Manifest == nil {
		return bad("no install manifest")
	}
	if err := o.Manifest.Validate(); err != nil {
		return bad("install manifest: %v", err)
	}
	p := &Plan{Semantics: o.Semantics}

	for _, lv := range o.LocalVolumes {
		if !filepath.IsAbs(lv) || filepath.Clean(lv) != lv || lv == "/" {
			return bad("local volume %q is not a clean absolute path", lv)
		}
		// 重入也查：本地卷进 Keep，一个声明成 /var 的本地卷会让清理跳过整棵树（D-04 本来就拒绝它）。
		if err := checkLocalVolume(lv); err != nil {
			return bad("local volume %q: %v", lv, err)
		}
		p.LocalVolumes = append(p.LocalVolumes, lv)
	}
	for _, v := range o.VIPs {
		if !v.Is4() || !v.IsGlobalUnicast() {
			return bad("VIP %s is not a unicast IPv4 address", v)
		}
		p.VIPs = append(p.VIPs, v)
	}

	p.Keep = append([]string{nfdDir, containerdDropInDir, agentDataDir, agentConfigDir}, p.LocalVolumes...)
	p.NetNamespaces = slices.Clone(runtimeNetNamespaces)
	p.IPTablesChains = slices.Clone(kubeletChains)
	p.Trees = slices.Clone(kubeadmTrees)
	p.PodLogDir, p.ContainerLogDir = podLogDir, containerLogDir

	for _, it := range o.Manifest.Items {
		if !o.Semantics.removes(it.Category) {
			p.Kept = append(p.Kept, it)
			continue
		}
		if err := p.add(it); err != nil {
			return bad("%s %q (%s): %v", it.Kind, it.Path, it.Category, err)
		}
		p.Removed = append(p.Removed, it)
	}
	p.normalize()
	return p, nil
}

// add 把一个要删的登记项分进对应的组。
func (p *Plan) add(it inventory.Item) error {
	switch it.Kind {
	case inventory.KindNetIface:
		p.Links = append(p.Links, it.Path)
		return nil
	case inventory.KindNetRule:
		return p.addNetRule(it.Path)
	case inventory.KindImage:
		p.Images = append(p.Images, it.Path)
		return nil
	case inventory.KindHostsBlock:
		p.HostsBlock = true
		return nil
	case inventory.KindMount:
		if err := p.checkNotKept(it.Path); err != nil {
			return err
		}
		if ns, ok := netnsName(it.Path); ok {
			p.NetNamespaces = append(p.NetNamespaces, ns)
		} else {
			p.Mounts = append(p.Mounts, it.Path)
		}
		return nil
	case inventory.KindFile, inventory.KindDir, inventory.KindSysctl, inventory.KindModulesLoad, inventory.KindNMConfig:
		if err := p.checkNotKept(it.Path); err != nil {
			return err
		}
		t := PathTarget{Path: it.Path, Dir: it.Kind == inventory.KindDir}
		switch {
		case under(it.Path, bpffsRoot):
			p.BPF = append(p.BPF, t)
		case it.Category == inventory.CNI:
			p.CNIFiles = append(p.CNIFiles, t)
		case it.Category == inventory.StagedArtifact:
			p.StagedArtifacts = append(p.StagedArtifacts, t)
		default:
			p.NodeFiles = append(p.NodeFiles, t)
		}
		return nil
	}
	// SystemdUnit、Package、FirewallRule 只出现在保留的类别里（v0.3.0 没有别的写法）；出现在要删的类别里
	// 说明登记方与本包对不上，不猜怎样删。
	return fmt.Errorf("cleanup does not remove %s items", it.Kind)
}

// addNetRule 按标识的类别（inventory.RuleIPTablesChain 等）分组。
func (p *Plan) addNetRule(id string) error {
	class, val, _ := strings.Cut(id, ":")
	switch class {
	case inventory.RuleIPTablesChain:
		p.IPTablesChains = append(p.IPTablesChains, val)
	case inventory.RuleIPRulePref:
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		p.IPRulePrefs = append(p.IPRulePrefs, n)
	case inventory.RuleRouteTable:
		n, err := strconv.ParseUint(val, 10, 32)
		if err != nil {
			return err
		}
		p.RouteTables = append(p.RouteTables, uint32(n))
	case inventory.RuleTCFilter:
		p.TCFilters = append(p.TCFilters, val)
	case inventory.RuleXDPProgram:
		p.XDPPrograms = append(p.XDPPrograms, val)
	default:
		return fmt.Errorf("unknown rule class %q", class)
	}
	return nil
}

// checkNotKept 拒绝落在 Keep 子树里的删除项。安装清单的位置规则已经挡住了 agent 的目录（回收时
// artifacts/ 下的制品除外）与系统目录；这里再挡一次，另加 XK27 的两个目录与本地卷：本地卷可能声明在
// 登记位置之下（例如 /var/lib/cilium 里），清单的规则不知道它们。
func (p *Plan) checkNotKept(path string) error {
	literal := path
	if i := strings.IndexByte(path, '*'); i >= 0 {
		literal = filepath.Dir(path)
	}
	for _, k := range p.Keep {
		if p.Semantics == Reclaim && k == agentDataDir && strings.HasPrefix(literal, agentArtifactsDir+"/") {
			continue
		}
		if under(literal, k) {
			return fmt.Errorf("inside %s, which cleanup never removes", k)
		}
	}
	return nil
}

// normalize 排序、去重，让同一份清单总是生成同一份计划。
func (p *Plan) normalize() {
	for _, s := range []*[]string{&p.NetNamespaces, &p.TCFilters, &p.XDPPrograms, &p.Mounts, &p.Links,
		&p.IPTablesChains, &p.Images, &p.LocalVolumes, &p.Keep} {
		slices.Sort(*s)
		*s = slices.Compact(*s)
	}
	slices.Sort(p.IPRulePrefs)
	p.IPRulePrefs = slices.Compact(p.IPRulePrefs)
	slices.Sort(p.RouteTables)
	p.RouteTables = slices.Compact(p.RouteTables)
	slices.SortFunc(p.VIPs, netip.Addr.Compare)
	p.VIPs = slices.Compact(p.VIPs)
	for _, t := range []*[]PathTarget{&p.BPF, &p.CNIFiles, &p.NodeFiles, &p.StagedArtifacts} {
		slices.SortFunc(*t, func(a, b PathTarget) int { return cmp.Compare(a.Path, b.Path) })
		*t = slices.CompactFunc(*t, func(a, b PathTarget) bool { return a.Path == b.Path })
	}
}

// Validate 核对计划与它记下的登记项一致：用 Removed 与 Kept 重新生成一份计划，必须与这一份完全相同。
// Run 不信任传进来的计划（它可能被调用方改过，或者是从别处读回的）：只有每一项删除都出自合规的登记项
// 或固定的名字、Keep 与 Trees 都是 BuildPlan 给的，才执行。
func (p *Plan) Validate() error {
	items := slices.Concat(p.Removed, p.Kept)
	slices.SortFunc(items, func(a, b inventory.Item) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Path, b.Path))
	})
	q, err := BuildPlan(Options{
		Semantics:    p.Semantics,
		Manifest:     &inventory.Manifest{Version: inventory.CurrentVersion, Items: items},
		LocalVolumes: p.LocalVolumes,
		VIPs:         p.VIPs,
	})
	if err != nil {
		return err
	}
	a, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPlan, err)
	}
	b, err := json.Marshal(q)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPlan, err)
	}
	if !bytes.Equal(a, b) {
		return fmt.Errorf("%w: the plan does not match the install manifest items it records", ErrInvalidPlan)
	}
	return nil
}

// Unregister 返回 Run 成功之后要从安装清单注销的项（inventory.Store.Unregister 的参数）。Run 失败时
// 不注销：下一次 Reset 照样按这些登记项清理。
func (p *Plan) Unregister() []inventory.Key {
	keys := make([]inventory.Key, 0, len(p.Removed))
	for _, it := range p.Removed {
		keys = append(keys, it.Key())
	}
	return keys
}

// netnsDirs 是网络命名空间的挂载点所在的目录（ip netns 的 NETNS_RUN_DIR；/var/run 是 /run 的链接）。
var netnsDirs = []string{"/var/run/netns", "/run/netns"}

// netnsName 表示挂载点 p 是一个网络命名空间（名字或模式），返回名字。
func netnsName(p string) (string, bool) {
	for _, d := range netnsDirs {
		if filepath.Dir(p) == d {
			return filepath.Base(p), true
		}
	}
	return "", false
}

// bpffsRoot 是 bpffs 的挂载点。
const bpffsRoot = "/sys/fs/bpf"

// localVolumeForbidden 是本地卷不能落在其中的子树。回收会删本地卷里的全部内容，声明错一个路径就会删掉
// 这些东西；重入时本地卷进 Keep，但有的子树别的程序会整片清掉，Keep 管不到：
//
//   - 内核与系统的目录、包管理器与 systemd 的状态（/var/lib/dpkg、rpm、apt、dnf、yum、systemd）、root
//     的家目录、CNI 插件目录：与安装清单不能登记的系统目录（inventory 的 protectedPaths）同一批，回收
//     清空其中任何一处，主机就坏了或者登不上了。
//   - 主机 agent 的目录、containerd 与 etcd 的数据目录。
//   - /var/lib/kubelet：kubeadm reset 的 cleanup-node 阶段卸载它下面的每一个挂载点，再清空整个目录
//     （“Deleting contents of directories: [… /var/lib/kubelet …]”），不知道哪些是本地卷。声明在这里的
//     本地卷，重入时目录里的数据被删掉，是挂载点的被卸载、挂载点目录被删，之后的 Pod 写到根文件系统上
//     （违反 RFC 0004 §11.2 “重入：本地卷的数据目录不动”与 §11.3 不变量 3）。lc §9.7.6 的
//     “/var/lib/kubelet（声明的本地卷路径除外）”因此不成立，已报给计划负责人与 X1-2（D-04）。
var localVolumeForbidden = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32", "/proc", "/root", "/run", "/sbin", "/sys", "/usr",
	"/opt/cni", "/var/run", "/var/log",
	"/var/lib/apt", "/var/lib/dnf", "/var/lib/dpkg", "/var/lib/rpm", "/var/lib/systemd", "/var/lib/yum",
	"/var/lib/containerd", "/var/lib/etcd", kubeletDir, agentDataDir,
}

// localVolumeSystemDirs 是本地卷不能等于的目录（它们下面另有可用的子目录，例如 /home/<用户>/data）。
var localVolumeSystemDirs = []string{
	"/home", "/media", "/mnt", "/opt", "/srv", "/tmp", "/var", "/var/lib", "/var/tmp", "/var/cache",
	"/var/spool", "/var/mail", "/usr/local",
}

// localVolumeForbiddenNames 是本地卷路径里不能出现的一段：用户的 SSH 目录（/home/<用户>/.ssh）在家目录
// 下，按前缀挡不住。
var localVolumeForbiddenNames = []string{".ssh"}

// checkLocalVolume 是对本地卷路径本身的检查：D-04 里不必读主机就能判的一半（RFC 0004 §6.2），另加上面
// 几处别的程序会整片清掉的子树。它是第二道防线：回收之前 Run 经 Env.VerifyLocalVolumes 要求调用方按
// 预检 D-04 完整地再校验一次（挂载点、卷组或池的数据前缀，RFC 0004 §11.2 “路径校验”），并在主机上
// 核对目录存在、不是符号链接、解析出的真实路径同样满足这些规则。
func checkLocalVolume(p string) error {
	for _, d := range localVolumeSystemDirs {
		if p == d {
			return fmt.Errorf("%s is a system directory (RFC 0004 §6.2 D-04)", d)
		}
	}
	for _, d := range localVolumeForbidden {
		if under(p, d) {
			return fmt.Errorf("inside %s, which is never a local volume", d)
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if slices.Contains(localVolumeForbiddenNames, seg) {
			return fmt.Errorf("contains %s, which is never a local volume", seg)
		}
	}
	return nil
}

// under 表示 p 是 dir 本身或在 dir 之下。
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// strictlyUnder 表示 p 在 dir 之下（不含 dir 本身）。
func strictlyUnder(p, dir string) bool {
	if dir == "/" {
		return p != "/"
	}
	return strings.HasPrefix(p, dir+"/")
}
