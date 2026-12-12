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

package inventory_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/inventory"
	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

var (
	digA = "sha256:" + strings.Repeat("a", 64)
	digB = "sha256:" + strings.Repeat("b", 64)
)

func item(kind inventory.Kind, path string, cat inventory.Category) inventory.Item {
	return inventory.Item{Kind: kind, Path: path, Category: cat, Op: inventory.OpRef("StageArtifacts", 3)}
}

func TestItemValidate(t *testing.T) {
	valid := []inventory.Item{
		{Kind: inventory.KindFile, Path: "/usr/local/bin/kubelet", Category: inventory.Runtime, Digest: digA, Op: "StageArtifacts#3"},
		item(inventory.KindDir, "/var/lib/cilium", inventory.CNI),
		item(inventory.KindSystemdUnit, "kubelet.service", inventory.Runtime),
		item(inventory.KindSystemdUnit, `dev-disk-by\x2dlabel.swap`, inventory.PreflightFix),
		item(inventory.KindSysctl, "/etc/sysctl.d/90-matrspace.conf", inventory.PreflightFix),
		item(inventory.KindModulesLoad, "/etc/modules-load.d/90-matrspace.conf", inventory.PreflightFix),
		item(inventory.KindPackage, "iproute-tc", inventory.OSPackage),
		item(inventory.KindNetIface, "cilium_*", inventory.CNI),
		item(inventory.KindNetIface, "lxc*", inventory.CNI),
		item(inventory.KindMount, "/run/cilium/cgroupv2", inventory.CNI),
		item(inventory.KindHostsBlock, "/etc/hosts", inventory.PreflightFix),
		item(inventory.KindNMConfig, "/etc/NetworkManager/conf.d/90-matrspace.conf", inventory.PreflightFix),
		item(inventory.KindImage, "registry.k8s.io/pause:3.10.1", inventory.StagedArtifact),
		{Kind: inventory.KindImage, Path: "registry.k8s.io/etcd@" + digA, Category: inventory.StagedArtifact, Digest: digA, Op: "StageArtifacts#3"},
		item(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/sha256-"+strings.Repeat("a", 64), inventory.StagedArtifact),
		item(inventory.KindFile, "/etc/kubernetes/manifests/kube-vip.yaml", inventory.NodeConfig),

		// 网络规则：CNI 适配层登记的几类（lifecycle §9.7.6、§9.8）。
		item(inventory.KindNetRule, "iptables-chain:CILIUM_*", inventory.CNI),
		item(inventory.KindNetRule, "iptables-chain:KUBE-FIREWALL", inventory.CNI),
		item(inventory.KindNetRule, "ip-rule-pref:9", inventory.CNI),
		item(inventory.KindNetRule, "route-table:2004", inventory.CNI),
		item(inventory.KindNetRule, "tc-filter:cil_*", inventory.CNI),
		item(inventory.KindNetRule, "xdp-program:cil_*", inventory.CNI),
		// 防火墙规则：预检修复 C-03 加的（lifecycle §9.5）。
		item(inventory.KindFirewallRule, "firewalld:service:matrspace", inventory.PreflightFix),
		item(inventory.KindFirewallRule, "firewalld:zone:public:service:matrspace", inventory.PreflightFix),
		item(inventory.KindFirewallRule, "ufw:allow:6443/tcp", inventory.PreflightFix),
		item(inventory.KindFirewallRule, "ufw:allow:30000:32767/tcp", inventory.PreflightFix),
		item(inventory.KindFirewallRule, "ufw:state:disabled", inventory.PreflightFix),
		item(inventory.KindFirewallRule, "nft:inet:matrspace", inventory.PreflightFix),

		// 重置时要删的类别：各自的允许位置。
		item(inventory.KindFile, "/etc/kubernetes/pki/ca.crt", inventory.KubeadmGenerated),
		item(inventory.KindFile, "/run/kubeadm/kubeadm.yaml", inventory.KubeadmGenerated),
		item(inventory.KindFile, "/run/cluster-api/bootstrap-success.complete", inventory.KubeadmGenerated),
		item(inventory.KindFile, "/var/lib/kubelet/config.yaml", inventory.KubeadmGenerated),
		item(inventory.KindDir, "/var/lib/etcd", inventory.EtcdData),
		item(inventory.KindDir, "/var/lib/kubelet/pods", inventory.KubeletData),
		item(inventory.KindDir, "/etc/containerd/certs.d/registry.example.com:5000", inventory.NodeConfig),
		item(inventory.KindFile, "/etc/containerd/certs.d/registry.example.com:5000/hosts.toml", inventory.NodeConfig),
		item(inventory.KindFile, "/etc/kubernetes/matrspace/audit-policy.yaml", inventory.NodeConfig),
		item(inventory.KindFile, "/opt/cni/bin/cilium-cni", inventory.CNI),
		item(inventory.KindFile, "/etc/sysctl.d/99-zzz-override_cilium.conf", inventory.CNI),
		item(inventory.KindFile, "/etc/cni/net.d/05-cilium.conflist", inventory.CNI),
		item(inventory.KindFile, "/etc/cni/net.d/*.cilium_bak", inventory.CNI),
		item(inventory.KindFile, "/sys/fs/bpf/tc/globals/cilium_*", inventory.CNI),
		item(inventory.KindDir, "/sys/fs/bpf/cilium", inventory.CNI),
		item(inventory.KindDir, "/var/run/cilium", inventory.CNI),
		item(inventory.KindMount, "/var/run/netns/cilium-*", inventory.CNI),

		// 保留的类别：文件只受排除列表约束，目录只能是 systemd 的配置片段目录。
		item(inventory.KindFile, "/etc/fstab", inventory.PreflightFix),
		item(inventory.KindFile, "/etc/hostname", inventory.PreflightFix),
		item(inventory.KindFile, "/etc/machine-id", inventory.PreflightFix),
		item(inventory.KindFile, "/etc/selinux/config", inventory.PreflightFix),
		item(inventory.KindFile, "/etc/chrony/chrony.conf", inventory.PreflightFix),
		item(inventory.KindDir, "/etc/systemd/timesyncd.conf.d", inventory.PreflightFix),
		item(inventory.KindDir, "/etc/systemd/system/kubelet.service.d", inventory.Runtime),
		item(inventory.KindFile, "/etc/systemd/system/kubelet.service.d/10-kubeadm.conf", inventory.Runtime),
		item(inventory.KindFile, "/etc/containerd/config.toml", inventory.Runtime),

		// agent 自己：二进制与链接、单元文件与单元、配置目录。
		{Kind: inventory.KindFile, Path: "/usr/local/bin/matr-hostagent", Category: inventory.Agent, Op: inventory.OpRef("Install", 0)},
		item(inventory.KindDir, "/var/lib/matr-hostagent/bin", inventory.Agent),
		item(inventory.KindFile, "/var/lib/matr-hostagent/bin/matr-hostagent", inventory.Agent),
		item(inventory.KindFile, "/etc/systemd/system/matr-hostagent.service", inventory.Agent),
		item(inventory.KindSystemdUnit, "matr-hostagent.service", inventory.Agent),
		item(inventory.KindDir, "/etc/matr-hostagent", inventory.Agent),
		item(inventory.KindFile, "/etc/matr-hostagent/config.json", inventory.Agent),
	}
	for _, it := range valid {
		if err := it.Validate(); err != nil {
			t.Errorf("%s %q（%s）应当有效：%v", it.Kind, it.Path, it.Category, err)
		}
	}

	for _, tc := range []struct {
		name string
		it   inventory.Item
	}{
		{"未知种类", item("Script", "/tmp/x/y", inventory.CNI)},
		{"未知类别", item(inventory.KindFile, "/opt/x/y", "Misc")},
		{"来源没有序号", inventory.Item{Kind: inventory.KindFile, Path: "/opt/x/y", Category: inventory.Runtime, Op: "Bootstrap"}},
		{"来源没有类型", inventory.Item{Kind: inventory.KindFile, Path: "/opt/x/y", Category: inventory.Runtime, Op: "#1"}},
		{"目录带 digest", inventory.Item{Kind: inventory.KindDir, Path: "/var/lib/cilium", Category: inventory.CNI, Digest: digA, Op: "A#1"}},
		{"digest 不是 sha256", inventory.Item{Kind: inventory.KindFile, Path: "/opt/x/y", Category: inventory.Runtime, Digest: "md5:00", Op: "A#1"}},
		{"包不是宿主包类", item(inventory.KindPackage, "iproute", inventory.Runtime)},
		{"宿主包类不是包", item(inventory.KindFile, "/opt/x/y", inventory.OSPackage)},
		{"镜像不是制品类", item(inventory.KindImage, "registry.k8s.io/pause:3.10.1", inventory.Runtime)},
		{"agent 类的 sysctl", item(inventory.KindSysctl, "/etc/sysctl.d/90-matrspace.conf", inventory.Agent)},
		{"相对路径", item(inventory.KindFile, "var/lib/x", inventory.Runtime)},
		{"不规范的路径", item(inventory.KindDir, "/var/lib/cilium/", inventory.CNI)},
		{"带 .. 的路径", item(inventory.KindFile, "/var/lib/../etc/passwd", inventory.CNI)},
		{"根目录", item(inventory.KindDir, "/", inventory.CNI)},
		{"/etc", item(inventory.KindDir, "/etc", inventory.NodeConfig)},
		{"/var/lib", item(inventory.KindDir, "/var/lib", inventory.KubeletData)},
		{"/usr/local/bin", item(inventory.KindDir, "/usr/local/bin", inventory.Runtime)},
		{"/etc/cni/net.d", item(inventory.KindDir, "/etc/cni/net.d", inventory.CNI)},
		{"/etc/kubernetes", item(inventory.KindDir, "/etc/kubernetes", inventory.KubeadmGenerated)},
		{"GPU 的 containerd 片段目录（XK27）", item(inventory.KindDir, "/etc/containerd/conf.d", inventory.Runtime)},
		{"顶层路径", item(inventory.KindDir, "/data", inventory.KubeletData)},
		{"路径里有换行", item(inventory.KindFile, "/opt/x/a\nb", inventory.Runtime)},
		{"sysctl 片段不在 sysctl.d", item(inventory.KindSysctl, "/etc/sysctl.conf", inventory.PreflightFix)},
		{"sysctl 片段没有 .conf", item(inventory.KindSysctl, "/etc/sysctl.d/90-matrspace", inventory.PreflightFix)},
		{"sysctl 片段只有 .conf", item(inventory.KindSysctl, "/etc/sysctl.d/.conf", inventory.PreflightFix)},
		{"hosts 段不在 /etc/hosts", item(inventory.KindHostsBlock, "/etc/hosts.allow", inventory.PreflightFix)},
		{"agent 状态文件登记为节点配置", item(inventory.KindFile, "/var/lib/matr-hostagent/state.json", inventory.NodeConfig)},
		{"agent 身份目录登记为制品", item(inventory.KindDir, "/var/lib/matr-hostagent/id", inventory.StagedArtifact)},
		{"agent 配置登记为修复", item(inventory.KindFile, "/etc/matr-hostagent/config.json", inventory.PreflightFix)},
		{"单元名没有类型后缀", item(inventory.KindSystemdUnit, "kubelet", inventory.Runtime)},
		{"单元名是路径", item(inventory.KindSystemdUnit, "/etc/systemd/system/kubelet.service", inventory.Runtime)},
		{"包名大写", item(inventory.KindPackage, "IPRoute", inventory.OSPackage)},
		{"接口模式 *", item(inventory.KindNetIface, "*", inventory.CNI)},
		{"接口模式 l*", item(inventory.KindNetIface, "l*", inventory.CNI)},
		{"接口名过长", item(inventory.KindNetIface, "cilium_vxlan_abcdef", inventory.CNI)},
		{"镜像没有标签", item(inventory.KindImage, "registry.k8s.io/pause", inventory.StagedArtifact)},

		// 网络规则：每一段都不能写成删掉整张表的通配（复核：这三条曾能登记）。
		{"规则 iptables:filter:*", item(inventory.KindNetRule, "iptables:filter:*", inventory.CNI)},
		{"规则 iptables:nat:KU*", item(inventory.KindNetRule, "iptables:nat:KU*", inventory.CNI)},
		{"规则 nft:*", item(inventory.KindNetRule, "nft:*", inventory.CNI)},
		{"规则模式 *", item(inventory.KindNetRule, "*", inventory.CNI)},
		{"规则模式 ab*", item(inventory.KindNetRule, "ab*", inventory.CNI)},
		{"规则没有值", item(inventory.KindNetRule, "iptables-chain:", inventory.CNI)},
		{"链模式 *", item(inventory.KindNetRule, "iptables-chain:*", inventory.CNI)},
		{"链模式 KU*", item(inventory.KindNetRule, "iptables-chain:KU*", inventory.CNI)},
		{"内置链", item(inventory.KindNetRule, "iptables-chain:INPUT", inventory.CNI)},
		{"匹配到内置链的模式", item(inventory.KindNetRule, "iptables-chain:POST*", inventory.CNI)},
		{"链名中间的通配", item(inventory.KindNetRule, "iptables-chain:CIL*UM", inventory.CNI)},
		{"链名过长", item(inventory.KindNetRule, "iptables-chain:"+strings.Repeat("C", 29), inventory.CNI)},
		{"策略路由优先级 0", item(inventory.KindNetRule, "ip-rule-pref:0", inventory.CNI)},
		{"策略路由优先级 main", item(inventory.KindNetRule, "ip-rule-pref:32766", inventory.CNI)},
		{"策略路由优先级有前导零", item(inventory.KindNetRule, "ip-rule-pref:09", inventory.CNI)},
		{"路由表 main", item(inventory.KindNetRule, "route-table:254", inventory.CNI)},
		{"路由表号超出范围", item(inventory.KindNetRule, "route-table:4294967296", inventory.CNI)},
		{"路由表号带正号", item(inventory.KindNetRule, "route-table:+2004", inventory.CNI)},
		{"tc 过滤器模式 *", item(inventory.KindNetRule, "tc-filter:*", inventory.CNI)},
		{"XDP 程序模式 ci*", item(inventory.KindNetRule, "xdp-program:ci*", inventory.CNI)},
		{"未知的规则类别", item(inventory.KindNetRule, "ip6tables-chain:CILIUM_*", inventory.CNI)},

		// 防火墙规则：不接受模式，nft 只能指名平台自己的表。
		{"防火墙规则 nft:*", item(inventory.KindFirewallRule, "nft:*", inventory.PreflightFix)},
		{"nft 的 filter 表", item(inventory.KindFirewallRule, "nft:inet:filter", inventory.PreflightFix)},
		{"nft 的 firewalld 表", item(inventory.KindFirewallRule, "nft:inet:firewalld", inventory.PreflightFix)},
		{"nft 没有表名", item(inventory.KindFirewallRule, "nft:inet", inventory.PreflightFix)},
		{"nft 未知的地址族", item(inventory.KindFirewallRule, "nft:ipx:matrspace", inventory.PreflightFix)},
		{"firewalld 服务模式", item(inventory.KindFirewallRule, "firewalld:service:*", inventory.PreflightFix)},
		{"空的一段", item(inventory.KindFirewallRule, "firewalld::matrspace", inventory.PreflightFix)},
		{"未知的防火墙后端", item(inventory.KindFirewallRule, "iptables:filter:x", inventory.PreflightFix)},
		{"规则名带空格", item(inventory.KindFirewallRule, "ufw allow 6443", inventory.PreflightFix)},

		// /etc/hosts 只作 HostsBlock；核心文件不作 File（预检修复改写的三个除外）。
		{"/etc/hosts 作文件", item(inventory.KindFile, "/etc/hosts", inventory.NodeConfig)},
		{"/etc/hosts 作修复的文件", item(inventory.KindFile, "/etc/hosts", inventory.PreflightFix)},
		{"/etc/fstab 作节点配置", item(inventory.KindFile, "/etc/fstab", inventory.NodeConfig)},
		{"/etc/fstab 作运行时", item(inventory.KindFile, "/etc/fstab", inventory.Runtime)},
		{"/etc/passwd 作修复", item(inventory.KindFile, "/etc/passwd", inventory.PreflightFix)},
		{"/etc/resolv.conf 作修复", item(inventory.KindFile, "/etc/resolv.conf", inventory.PreflightFix)},

		// 重置时要删的类别只在允许位置下（复核：这些曾能登记）。
		{"CNI 的 /etc/default", item(inventory.KindDir, "/etc/default", inventory.CNI)},
		{"节点配置的 /etc/security", item(inventory.KindDir, "/etc/security", inventory.NodeConfig)},
		{"kubelet 数据的 /var/lib/dpkg", item(inventory.KindDir, "/var/lib/dpkg", inventory.KubeletData)},
		{"kubelet 数据的 /var/lib/containerd", item(inventory.KindDir, "/var/lib/containerd", inventory.KubeletData)},
		{"节点配置的 /etc/default/grub", item(inventory.KindFile, "/etc/default/grub", inventory.NodeConfig)},
		{"拼错的镜像仓库目录（XK21）落到 /etc/containerd", item(inventory.KindDir, "/etc/containerd/registry", inventory.NodeConfig)},
		{"kubelet 数据的 /var/lib/kubelet 本身", item(inventory.KindDir, "/var/lib/kubelet", inventory.KubeletData)},
		{"etcd 数据在别处", item(inventory.KindDir, "/data/etcd/member", inventory.EtcdData)},
		{"CNI 配置目录下的目录", item(inventory.KindDir, "/etc/cni/net.d/x", inventory.CNI)},
		{"CNI 配置模式 *", item(inventory.KindFile, "/etc/cni/net.d/*", inventory.CNI)},
		{"CNI 配置模式 *.*", item(inventory.KindFile, "/etc/cni/net.d/*.*", inventory.CNI)},
		{"CNI 配置模式带 ?", item(inventory.KindFile, "/etc/cni/net.d/cil?um.conf", inventory.CNI)},
		{"sysctl.d 下的模式", item(inventory.KindFile, "/etc/sysctl.d/*cilium.conf", inventory.CNI)},
		{"CNI 插件目录下的模式", item(inventory.KindFile, "/opt/cni/bin/cil*", inventory.CNI)},
		{"目录是模式", item(inventory.KindDir, "/var/lib/cil*", inventory.CNI)},
		{"通配在中间一段", item(inventory.KindFile, "/var/lib/*/cilium", inventory.CNI)},
		{"网络命名空间模式 *", item(inventory.KindMount, "/var/run/netns/*", inventory.CNI)},
		{"配置片段是模式", item(inventory.KindSysctl, "/etc/sysctl.d/*-cilium.conf", inventory.CNI)},
		{"制品不在 artifacts 下", item(inventory.KindDir, "/var/lib/other/x", inventory.StagedArtifact)},

		// agent 自己：数据目录、审计、状态、清单、身份都不能登记成 Agent（Retire 要保留它们）。
		{"agent 数据目录", item(inventory.KindDir, "/var/lib/matr-hostagent", inventory.Agent)},
		{"agent 审计目录", item(inventory.KindDir, "/var/lib/matr-hostagent/journal", inventory.Agent)},
		{"agent 审计文件", item(inventory.KindFile, "/var/lib/matr-hostagent/journal/000001.log", inventory.Agent)},
		{"agent 状态文件", item(inventory.KindFile, "/var/lib/matr-hostagent/state.json", inventory.Agent)},
		{"agent 安装清单", item(inventory.KindFile, "/var/lib/matr-hostagent/manifest.json", inventory.Agent)},
		{"agent 身份目录", item(inventory.KindDir, "/var/lib/matr-hostagent/id", inventory.Agent)},
		{"agent 身份私钥", item(inventory.KindFile, "/var/lib/matr-hostagent/id/key.pem", inventory.Agent)},
		{"agent 制品目录", item(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/x", inventory.Agent)},
		{"agent 之外的二进制", item(inventory.KindFile, "/usr/local/bin/kubelet", inventory.Agent)},
		{"agent 二进制的模式", item(inventory.KindFile, "/var/lib/matr-hostagent/bin/*", inventory.Agent)},
		{"agent 的单元不是它自己的", item(inventory.KindSystemdUnit, "sshd.service", inventory.Agent)},

		// 保留的类别：目录只能是 systemd 的配置片段目录，没有挂载点与模式。
		{"运行时的 /etc/default", item(inventory.KindDir, "/etc/default", inventory.Runtime)},
		{"运行时的普通目录", item(inventory.KindDir, "/opt/containerd", inventory.Runtime)},
		{"运行时的 conf.d 片段目录", item(inventory.KindDir, "/etc/systemd/journald.conf.d", inventory.Runtime)},
		{"修复的挂载点", item(inventory.KindMount, "/run/matrspace/x", inventory.PreflightFix)},
		{"运行时文件的模式", item(inventory.KindFile, "/usr/local/bin/containerd-*", inventory.Runtime)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.it.Validate(); !errors.Is(err, inventory.ErrInvalidItem) {
				t.Fatalf("应当无效：%v", err)
			}
		})
	}
}

func TestRetention(t *testing.T) {
	want := map[inventory.Category]inventory.Retention{
		inventory.KubeadmGenerated: inventory.RemovedByReentry,
		inventory.EtcdData:         inventory.RemovedByReentry,
		inventory.KubeletData:      inventory.RemovedByReentry,
		inventory.CNI:              inventory.RemovedByReentry,
		inventory.NodeConfig:       inventory.RemovedByReentry,
		inventory.StagedArtifact:   inventory.RemovedByReclaim,
		inventory.Runtime:          inventory.KeptByReset,
		inventory.PreflightFix:     inventory.KeptByReset,
		inventory.OSPackage:        inventory.KeptByReset,
		inventory.Agent:            inventory.KeptByReset,
	}
	if len(want) != len(inventory.Categories) {
		t.Fatalf("表里有 %d 个类别，包里有 %d 个", len(want), len(inventory.Categories))
	}
	for c, r := range want {
		if got := c.Retention(); got != r {
			t.Errorf("%s 的去留 %d，应为 %d", c, got, r)
		}
	}
}

func newStore(t *testing.T) *inventory.Store {
	t.Helper()
	s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if err := s.Create(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRegister(t *testing.T) {
	s := newStore(t)
	if err := s.Create(); !errors.Is(err, inventory.ErrExists) {
		t.Fatalf("已存在时 Create 应报 ErrExists：%v", err)
	}
	unit := item(inventory.KindSystemdUnit, "containerd.service", inventory.Runtime)
	bin := inventory.Item{Kind: inventory.KindFile, Path: "/usr/local/bin/containerd", Category: inventory.Runtime, Digest: digA, Op: "StageArtifacts#3"}
	pkg := item(inventory.KindPackage, "iptables", inventory.OSPackage)
	if err := s.Register(unit, bin, pkg); err != nil {
		t.Fatal(err)
	}
	m, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := []inventory.Item{bin, pkg, unit}; !reflect.DeepEqual(m.Items, want) {
		t.Fatalf("清单应按（种类, 路径）排序：%+v", m.Items)
	}

	// 重跑（修复或暂存的幂等）：同一项只更新 digest 与来源，仍是一项。
	bin2 := bin
	bin2.Digest, bin2.Op = digB, "StageArtifacts#7"
	if err := s.Register(bin2); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(bin2); err != nil {
		t.Fatal(err)
	}
	m, _ = s.Load()
	if got, _ := m.Lookup(inventory.KindFile, bin.Path); got != bin2 || len(m.Items) != 3 {
		t.Fatalf("重登记之后 %+v，共 %d 项", got, len(m.Items))
	}

	// 换类别要先注销；一批里有一项失败，整批都不登记。
	before, _ := os.ReadFile(s.Path())
	other := item(inventory.KindFile, "/etc/containerd/config.toml", inventory.Runtime)
	conflict := bin
	conflict.Category = inventory.PreflightFix
	if err := s.Register(other, conflict); !errors.Is(err, inventory.ErrCategoryConflict) {
		t.Fatalf("应报 ErrCategoryConflict：%v", err)
	}
	if err := s.Register(other, item(inventory.KindDir, "/", inventory.CNI)); !errors.Is(err, inventory.ErrInvalidItem) {
		t.Fatalf("应报 ErrInvalidItem：%v", err)
	}
	if after, _ := os.ReadFile(s.Path()); !bytes.Equal(before, after) {
		t.Fatal("失败的登记改了清单")
	}

	if err := s.Unregister(bin.Key(), inventory.Key{Kind: inventory.KindFile, Path: "/not/registered"}); err != nil {
		t.Fatal(err)
	}
	m, _ = s.Load()
	if _, ok := m.Lookup(inventory.KindFile, bin.Path); ok || len(m.Items) != 2 {
		t.Fatalf("注销之后仍有 %+v", m.Items)
	}
	if got := m.Select(inventory.OSPackage); len(got) != 1 || got[0] != pkg {
		t.Fatalf("Select(OSPackage) = %+v", got)
	}
	if got := m.Select(); len(got) != 2 {
		t.Fatalf("Select() = %+v", got)
	}
	if st, err := os.Stat(s.Path()); err != nil || st.Mode().Perm() != inventory.FileMode {
		t.Fatalf("清单权限 %v, %v", st, err)
	}
}

// TestNesting：目录会连同内容一起删，所以目录里的项不能比目录留得更久。
func TestNesting(t *testing.T) {
	s := newStore(t)
	if err := s.Register(item(inventory.KindDir, "/var/lib/cilium", inventory.CNI)); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(item(inventory.KindFile, "/var/lib/cilium/x.conf", inventory.PreflightFix)); !errors.Is(err, inventory.ErrNestingConflict) {
		t.Fatalf("重入时要删的目录里不能有要保留的项：%v", err)
	}
	if err := s.Register(item(inventory.KindFile, "/var/lib/cilium/y", inventory.CNI)); err != nil {
		t.Fatalf("同类别的项可以在里面：%v", err)
	}
	// 后登记的目录把已登记的、留得更久的项包进去，同样拒绝。
	if err := s.Register(item(inventory.KindFile, "/run/cilium/fix.conf", inventory.PreflightFix)); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(item(inventory.KindDir, "/run/cilium", inventory.CNI)); !errors.Is(err, inventory.ErrNestingConflict) {
		t.Fatalf("目录不能包住留得更久的项：%v", err)
	}
	// 留得一样久的项可以在里面：kubelet 数据目录里 kubeadm 写的文件，重入时都删。
	if err := s.Register(
		item(inventory.KindDir, "/var/lib/kubelet/pki", inventory.KubeletData),
		item(inventory.KindFile, "/var/lib/kubelet/pki/kubelet.crt", inventory.KubeadmGenerated),
	); err != nil {
		t.Fatal(err)
	}
	// 前缀相同而不在目录之下的路径不算嵌套。
	if err := s.Register(item(inventory.KindFile, "/var/lib/ciliumx/keep", inventory.PreflightFix)); err != nil {
		t.Fatalf("/var/lib/ciliumx 不在 /var/lib/cilium 之下：%v", err)
	}
}

func TestManagedPath(t *testing.T) {
	m := sorted(t, &inventory.Manifest{Version: inventory.CurrentVersion, Items: []inventory.Item{
		item(inventory.KindFile, "/etc/kubernetes/manifests/kube-vip.yaml", inventory.NodeConfig),
		item(inventory.KindDir, "/var/lib/cilium", inventory.CNI),
		item(inventory.KindDir, "/var/lib/matr-hostagent/bin", inventory.Agent),
		item(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/abc", inventory.StagedArtifact),
		item(inventory.KindFile, "/etc/cni/net.d/*.cilium_bak", inventory.CNI),
		item(inventory.KindFile, "/usr/lib/systemd/system/containerd.service", inventory.Runtime),
		item(inventory.KindFile, "/bin/crictl", inventory.Runtime),
		item(inventory.KindNetIface, "cilium_*", inventory.CNI),
	}})
	enc, err := inventory.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if m, err = inventory.Decode(enc); err != nil {
		t.Fatal(err)
	}

	// 模拟一台 /usr 合并的主机：/lib → usr/lib、/bin → usr/bin（相对链接，与发行版相同）。
	root := t.TempDir()
	for _, d := range []string{"usr/lib/systemd/system", "usr/bin", "etc/cni/net.d", "var/lib/cilium"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"lib": "usr/lib", "bin": "usr/bin", "loop": "loop", "escape": "/"} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	resolve := inventory.RootResolver(root)

	for _, tc := range []struct {
		path, want string
	}{
		{"/etc/kubernetes/manifests/kube-vip.yaml", "/etc/kubernetes/manifests/kube-vip.yaml"},
		{"/etc/kubernetes/manifests/etcd.yaml", ""},
		{"/var/lib/cilium", "/var/lib/cilium"},
		{"/var/lib/cilium/bpf/x", "/var/lib/cilium"},
		{"/var/lib/ciliumx", ""},
		{"/var/lib/matr-hostagent/artifacts/abc/bin/kubelet", "/var/lib/matr-hostagent/artifacts/abc"},
		{"/var/lib/matr-hostagent/bin/matr-hostagent", "/var/lib/matr-hostagent/bin"},
		// agent 自己的数据目录与配置目录不登记，同样是平台管理的。
		{"/var/lib/matr-hostagent/state.json", "/var/lib/matr-hostagent"},
		{"/var/lib/matr-hostagent/id/key.pem", "/var/lib/matr-hostagent"},
		{"/etc/matr-hostagent/config.json", "/etc/matr-hostagent"},
		{"/var/lib/matr-hostagentx", ""},
		// 模式只匹配同一目录里的名字。
		{"/etc/cni/net.d/05-cilium.conflist.cilium_bak", "/etc/cni/net.d/*.cilium_bak"},
		{"/etc/cni/net.d/10-calico.conflist", ""},
		{"/etc/cni/net.d/sub/x.cilium_bak", ""},
		// /usr 合并：经 /lib、/bin 的写法与登记的 /usr/lib、/bin 是同一个文件（复核：曾判为“不管”）。
		{"/usr/lib/systemd/system/containerd.service", "/usr/lib/systemd/system/containerd.service"},
		{"/lib/systemd/system/containerd.service", "/usr/lib/systemd/system/containerd.service"},
		{"/usr/bin/crictl", "/bin/crictl"},
		{"/lib/systemd/system/kubelet.service", ""},
		// 父目录还不存在：解析最长的存在的祖先，其余各段原样接上。
		{"/var/lib/cilium/not/yet/there", "/var/lib/cilium"},
		{"/lib/systemd/system/containerd.service.d/x.conf", ""},
		{"/run/x", ""},
		{"/", ""},
		{"cilium_host", ""},
	} {
		got, ok, err := m.ManagedPathWith(tc.path, resolve)
		if tc.path == "cilium_host" {
			if !errors.Is(err, inventory.ErrInvalidPath) {
				t.Errorf("ManagedPath(%q) 应报 ErrInvalidPath：%v", tc.path, err)
			}
			continue
		}
		if err != nil || (tc.want == "") == ok || got.Path != tc.want {
			t.Errorf("ManagedPath(%q) = %q, %v, %v，应为 %q", tc.path, got.Path, ok, err, tc.want)
		}
	}
	if got, _, _ := m.ManagedPathWith("/var/lib/matr-hostagent/state.json", resolve); got.Category != inventory.Agent || got.Kind != inventory.KindDir {
		t.Fatalf("agent 数据目录的合成项 %+v", got)
	}

	// 非规范的路径报错，调用方必须拒绝（复核：/usr/local/bin/../bin/kubelet 曾被判为“不管”）。
	for _, p := range []string{"/usr/local/bin/../bin/kubelet", "/usr/local//bin/kubelet", "/var/lib/cilium/", "var/lib/cilium", ""} {
		if _, ok, err := m.ManagedPathWith(p, resolve); ok || !errors.Is(err, inventory.ErrInvalidPath) {
			t.Errorf("ManagedPath(%q) = %v, %v，应报 ErrInvalidPath", p, ok, err)
		}
	}
	// 解析出错（链接成环、解析到根之外）时报错，不回答“不管”。
	for _, p := range []string{"/loop/x", "/escape/x"} {
		if _, ok, err := m.ManagedPathWith(p, resolve); ok || err == nil || errors.Is(err, inventory.ErrInvalidPath) {
			t.Errorf("ManagedPath(%q) = %v, %v，应报解析错误", p, ok, err)
		}
	}
	// 本机的解析（filepath.EvalSymlinks）：父目录不存在时同样按最长的存在的祖先比对。
	if got, ok, err := m.ManagedPath("/var/lib/cilium/x"); err != nil || !ok || got.Path != "/var/lib/cilium" {
		t.Fatalf("ManagedPath = %+v, %v, %v", got, ok, err)
	}
	if _, _, err := m.ManagedPath("/var/lib/../lib/cilium"); !errors.Is(err, inventory.ErrInvalidPath) {
		t.Fatalf("应报 ErrInvalidPath：%v", err)
	}
}

func sorted(t *testing.T, m *inventory.Manifest) *inventory.Manifest {
	t.Helper()
	s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if err := s.Create(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(m.Items...); err != nil {
		t.Fatal(err)
	}
	out, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestFailsClosed：清单缺失或损坏时登记与读取都失败，不从空清单重新开始；被改过的清单不能让清理
// 去删系统目录。
func TestFailsClosed(t *testing.T) {
	missing := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if _, err := missing.Load(); !errors.Is(err, inventory.ErrNotFound) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("缺失时 Load 应报 ErrNotFound：%v", err)
	}
	if err := missing.Register(item(inventory.KindPackage, "chrony", inventory.OSPackage)); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("缺失时 Register 应报 ErrNotFound：%v", err)
	}
	if _, err := os.Stat(missing.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Register 不应创建清单")
	}

	for _, tc := range []struct {
		name string
		data string
		mode fs.FileMode
	}{
		{"语法错误", `{"version":1,"items":[`, 0o600},
		{"未知字段", `{"version":1,"items":[],"x":1}`, 0o600},
		{"版本不符", `{"version":2,"items":[]}`, 0o600},
		{"尾随内容", `{"version":1,"items":[]} {}`, 0o600},
		{"登记了根目录", `{"version":1,"items":[{"kind":"Dir","path":"/","category":"CNI","op":"Reset#1"}]}`, 0o600},
		{"登记了 agent 的身份目录", `{"version":1,"items":[{"kind":"Dir","path":"/var/lib/matr-hostagent/id","category":"NodeConfig","op":"Reset#1"}]}`, 0o600},
		{"未排序", `{"version":1,"items":[{"kind":"Package","path":"b","category":"OSPackage","op":"R#1"},{"kind":"Package","path":"a","category":"OSPackage","op":"R#1"}]}`, 0o600},
		{"重复", `{"version":1,"items":[{"kind":"Package","path":"a","category":"OSPackage","op":"R#1"},{"kind":"Package","path":"a","category":"OSPackage","op":"R#2"}]}`, 0o600},
		{"嵌套去留冲突", `{"version":1,"items":[{"kind":"Dir","path":"/var/lib/cilium","category":"CNI","op":"R#1"},{"kind":"File","path":"/var/lib/cilium/f","category":"PreflightFix","op":"R#1"}]}`, 0o600},
		{"登记了整张表的规则", `{"version":1,"items":[{"kind":"NetRule","path":"iptables:filter:*","category":"CNI","op":"R#1"}]}`, 0o600},
		{"登记了 agent 的数据目录", `{"version":1,"items":[{"kind":"Dir","path":"/var/lib/matr-hostagent","category":"Agent","op":"Install#0"}]}`, 0o600},
		{"其他用户可写", `{"version":1,"items":[]}`, 0o606},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
			if err := os.WriteFile(s.Path(), []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(s.Path(), tc.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Load(); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("Load 应报 ErrCorrupt：%v", err)
			}
			if err := s.Register(item(inventory.KindPackage, "chrony", inventory.OSPackage)); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("Register 应报 ErrCorrupt：%v", err)
			}
			if after, _ := os.ReadFile(s.Path()); string(after) != tc.data {
				t.Fatal("损坏的清单被改写了")
			}
			if err := s.Create(); !errors.Is(err, inventory.ErrExists) {
				t.Fatalf("损坏的清单也不能被 Create 覆盖：%v", err)
			}
		})
	}
}

// TestRegisterCrashPoints：登记写到任何一步崩溃，之后读到的是登记前或登记后的清单之一。
func TestRegisterCrashPoints(t *testing.T) {
	for _, step := range atomicfile.Steps {
		t.Run(string(step), func(t *testing.T) {
			s := newStore(t)
			first := item(inventory.KindPackage, "chrony", inventory.OSPackage)
			if err := s.Register(first); err != nil {
				t.Fatal(err)
			}
			restore := atomicfile.SetHookForTesting(func(p string, got atomicfile.Step) error {
				if p == s.Path() && got == step {
					return errors.New("crash")
				}
				return nil
			})
			err := s.Register(item(inventory.KindPackage, "iptables", inventory.OSPackage))
			restore()
			if err == nil {
				t.Fatal("注入的崩溃没有生效")
			}
			m, err := s.Load()
			if err != nil {
				t.Fatalf("崩溃之后清单应可读：%v", err)
			}
			want := 1
			if step == atomicfile.StepSyncDir {
				want = 2
			}
			if len(m.Items) != want {
				t.Fatalf("%d 项，应为 %d", len(m.Items), want)
			}
		})
	}
}

// FuzzDecode：任意输入不 panic；解得出的清单满足全部规则，编码再解码不变，且没有一项是系统目录。
func FuzzDecode(f *testing.F) {
	f.Add([]byte(`{"version":1,"items":[]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"Dir","path":"/var/lib/cilium","category":"CNI","op":"Bootstrap#2"},{"kind":"NetIface","path":"cilium_*","category":"CNI","op":"Bootstrap#2"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"Dir","path":"/","category":"CNI","op":"Reset#1"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"File","path":"/etc/../x","category":"CNI","op":"A#1"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"NetRule","path":"iptables-chain:CILIUM_*","category":"CNI","op":"Bootstrap#2"},{"kind":"NetRule","path":"route-table:2004","category":"CNI","op":"Bootstrap#2"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"File","path":"/etc/cni/net.d/*.cilium_bak","category":"CNI","op":"Bootstrap#2"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"FirewallRule","path":"nft:inet:matrspace","category":"PreflightFix","op":"Remediate#1"}]}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := inventory.Decode(data)
		if err != nil {
			if !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("解码失败应报 ErrCorrupt：%v", err)
			}
			return
		}
		for _, it := range m.Items {
			if it.Kind.IsPath() && (it.Path == "/" || strings.Count(it.Path, "/") < 2 || filepath.Clean(it.Path) != it.Path) {
				t.Fatalf("解出了不该登记的路径：%+v", it)
			}
			if it.Kind.IsPath() && strings.ContainsAny(filepath.Dir(it.Path), "*?") {
				t.Fatalf("解出了中间一段带通配的路径：%+v", it)
			}
			if it.Kind == inventory.KindFile && it.Path == "/etc/hosts" {
				t.Fatalf("/etc/hosts 只能作 HostsBlock：%+v", it)
			}
			if it.Category == inventory.Agent && strings.HasPrefix(it.Path, "/var/lib/matr-hostagent") &&
				!strings.HasPrefix(it.Path, "/var/lib/matr-hostagent/bin") {
				t.Fatalf("agent 的数据目录、身份、状态与审计不能登记成 Agent：%+v", it)
			}
			if it.Kind == inventory.KindNetRule {
				class, val, _ := strings.Cut(it.Path, ":")
				if !slices.Contains(inventory.RuleClasses, class) || val == "*" || strings.ContainsAny(strings.TrimSuffix(val, "*"), "*?") {
					t.Fatalf("解出了不合写法的网络规则：%+v", it)
				}
			}
			if it.Kind == inventory.KindFirewallRule && strings.ContainsAny(it.Path, "*?") {
				t.Fatalf("防火墙规则不应是模式：%+v", it)
			}
		}
		enc, err := inventory.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		again, err := inventory.Decode(enc)
		if err != nil || !reflect.DeepEqual(m, again) {
			t.Fatalf("编码再解码不一致：%v", err)
		}
	})
}

// FuzzRuleIdentifier：任意标识都不 panic；被接受的网络规则不会覆盖内置链、不会是不到 3 个字符的
// 前缀模式，被接受的防火墙规则没有模式、没有空的一段、不指名别人的 nft 表。
func FuzzRuleIdentifier(f *testing.F) {
	for _, s := range []string{
		"iptables-chain:CILIUM_*", "iptables-chain:KUBE-FIREWALL", "ip-rule-pref:9", "route-table:2004",
		"tc-filter:cil_*", "xdp-program:cil_*", "iptables:filter:*", "nft:*", "nft:inet:matrspace",
		"firewalld:zone:public:service:matrspace", "ufw:allow:30000:32767/tcp", "iptables-chain:INP*",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if err := item(inventory.KindNetRule, s, inventory.CNI).Validate(); err == nil {
			class, val, _ := strings.Cut(s, ":")
			if !slices.Contains(inventory.RuleClasses, class) {
				t.Fatalf("接受了未知类别：%q", s)
			}
			literal, isPattern := strings.CutSuffix(val, "*")
			if strings.ContainsAny(literal, "*?") || (isPattern && len(literal) < 3) {
				t.Fatalf("接受了过宽的模式：%q", s)
			}
			if class == inventory.RuleIPTablesChain {
				for _, b := range []string{"INPUT", "OUTPUT", "FORWARD", "PREROUTING", "POSTROUTING"} {
					if b == val || (isPattern && strings.HasPrefix(b, literal)) {
						t.Fatalf("接受了覆盖内置链 %s 的标识：%q", b, s)
					}
				}
			}
		}
		if err := item(inventory.KindFirewallRule, s, inventory.PreflightFix).Validate(); err == nil {
			if strings.ContainsAny(s, "*?") || strings.Contains(s, "::") || strings.HasSuffix(s, ":") {
				t.Fatalf("接受了带模式或空段的防火墙规则：%q", s)
			}
			if rest, ok := strings.CutPrefix(s, "nft:"); ok {
				parts := strings.Split(rest, ":")
				if len(parts) != 2 || slices.Contains([]string{"filter", "nat", "mangle", "raw", "security", "broute", "firewalld"}, parts[1]) {
					t.Fatalf("接受了别人的 nft 表：%q", s)
				}
			}
		}
	})
}
