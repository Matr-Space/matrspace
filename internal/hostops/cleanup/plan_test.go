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
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/inventory"
)

func itemPaths(items []inventory.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, string(it.Kind)+" "+it.Path)
	}
	return out
}

func targetPaths(ts []PathTarget) []string {
	var out []string
	for _, t := range ts {
		s := t.Path
		if t.Dir {
			s += "/"
		}
		out = append(out, s)
	}
	return out
}

// TestBuildPlanReentryVsReclaim 是 lc §13.1 的计划用例：同一份安装清单，重入与回收各删什么、留什么。
func TestBuildPlanReentryVsReclaim(t *testing.T) {
	for _, tc := range []struct {
		sem        Semantics
		images     []string
		staged     []string
		keptStaged bool
	}{
		{sem: Reentry, keptStaged: true},
		{sem: Reclaim,
			images: []string{"registry.k8s.io/kube-apiserver:v1.36.8", "registry.k8s.io/pause:3.10.1"},
			staged: []string{"/var/lib/matr-hostagent/artifacts/sha256-1111/"}},
	} {
		t.Run(string(tc.sem), func(t *testing.T) {
			p := mustPlan(t, nodeOptions(t, tc.sem))

			// 镜像与已落盘的制品：重入保留，回收删除。
			if !slices.Equal(p.Images, tc.images) {
				t.Errorf("Images = %v, want %v", p.Images, tc.images)
			}
			if got := targetPaths(p.StagedArtifacts); !slices.Equal(got, tc.staged) {
				t.Errorf("StagedArtifacts = %v, want %v", got, tc.staged)
			}
			kept := itemPaths(p.Kept)
			for _, s := range []string{"Image registry.k8s.io/pause:3.10.1", "Dir /var/lib/matr-hostagent/artifacts/sha256-1111"} {
				if slices.Contains(kept, s) != tc.keptStaged {
					t.Errorf("Kept contains %q = %v, want %v", s, !tc.keptStaged, tc.keptStaged)
				}
			}
			// 本地卷：两种语义都不删目录本身，删树时都跳过；回收时由 LocalVolumes 一步清内容。
			if !slices.Equal(p.LocalVolumes, []string{testLocalVol}) || !slices.Contains(p.Keep, testLocalVol) {
				t.Errorf("LocalVolumes = %v, Keep = %v", p.LocalVolumes, p.Keep)
			}

			// 预检修复、宿主包、agent、节点运行时从不删。
			for _, s := range []string{
				"Sysctl /etc/sysctl.d/99-kubernetes.conf", "ModulesLoad /etc/modules-load.d/matrspace.conf", "HostsBlock /etc/hosts",
				"FirewallRule firewalld:service:matrspace", "File /etc/fstab", "Package conntrack",
				"File /usr/local/bin/matr-hostagent", "SystemdUnit matr-hostagent.service", "Dir /etc/matr-hostagent",
				"File /usr/local/bin/containerd", "File /opt/cni/bin/loopback", "File /etc/containerd/config.toml", "SystemdUnit containerd.service",
			} {
				if !slices.Contains(kept, s) {
					t.Errorf("%s is not kept", s)
				}
				if slices.Contains(itemPaths(p.Removed), s) {
					t.Errorf("%s is removed", s)
				}
			}
			for _, it := range p.Removed {
				switch it.Category {
				case inventory.PreflightFix, inventory.OSPackage, inventory.Agent, inventory.Runtime:
					t.Errorf("removed %s item %s %q", it.Category, it.Kind, it.Path)
				case inventory.StagedArtifact:
					if tc.sem == Reentry {
						t.Errorf("Reentry removes staged artifact %s %q", it.Kind, it.Path)
					}
				}
			}
			if p.HostsBlock {
				t.Error("the PreflightFix hosts block is planned for removal")
			}

			// CNI 的名字（Cilium 适配器登记的）与固定的名字。
			checks := []struct {
				name      string
				got, want []string
			}{
				{"Links", p.Links, []string{"cilium_*", "lxc*"}},
				{"NetNamespaces", p.NetNamespaces, []string{"cilium-*", "cni-*"}},
				{"TCFilters", p.TCFilters, []string{"cil_*", "cilium*"}},
				{"XDPPrograms", p.XDPPrograms, []string{"cil_*"}},
				{"Mounts", p.Mounts, []string{"/run/cilium/cgroupv2"}},
				{"IPTablesChains", p.IPTablesChains, []string{"CILIUM_*", "KUBE-FIREWALL", "KUBE-KUBELET-CANARY"}},
				{"BPF", targetPaths(p.BPF), []string{"/sys/fs/bpf/cilium/", "/sys/fs/bpf/tc/globals/cilium_*"}},
				{"CNIFiles", targetPaths(p.CNIFiles), []string{
					"/etc/cni/net.d/*.cilium_bak", "/etc/cni/net.d/05-cilium.conflist", "/etc/sysctl.d/99-zzz-override_cilium.conf",
					"/opt/cni/bin/cilium-cni", "/var/lib/cilium/", "/var/run/cilium/"}},
				{"NodeFiles", targetPaths(p.NodeFiles), []string{
					"/etc/containerd/certs.d/hub.example.test:8443/", "/etc/kubernetes/manifests/kube-vip.yaml",
					"/etc/kubernetes/matrspace/audit-policy.yaml", "/etc/kubernetes/pki/ca.crt",
					"/run/cluster-api/bootstrap-success.complete", "/run/kubeadm/kubeadm.yaml"}},
				{"Keep", p.Keep, []string{testLocalVol, containerdDropInDir, nfdDir, agentConfigDir, agentDataDir}},
			}
			for _, c := range checks {
				if !slices.Equal(c.got, c.want) {
					t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
				}
			}
			if !slices.Equal(p.IPRulePrefs, []int{9, 10}) || !slices.Equal(p.RouteTables, []uint32{2004, 2005}) {
				t.Errorf("IPRulePrefs = %v, RouteTables = %v", p.IPRulePrefs, p.RouteTables)
			}
			if !slices.Equal(p.VIPs, []netip.Addr{netip.MustParseAddr(testVIP)}) {
				t.Errorf("VIPs = %v", p.VIPs)
			}
			if !slices.EqualFunc(p.Trees, kubeadmTrees, func(a, b Tree) bool { return a == b }) {
				t.Errorf("Trees = %v", p.Trees)
			}

			// 注销的就是删除的登记项。
			keys := p.Unregister()
			if len(keys) != len(p.Removed) || len(p.Removed)+len(p.Kept) != len(nodeManifest(t).Items) {
				t.Errorf("Unregister %d keys, Removed %d, Kept %d", len(keys), len(p.Removed), len(p.Kept))
			}
		})
	}
}

// TestBuildPlanNeverWholeTable 守住“从不整表清空”：链只是登记的名字（不是整张表），内置链与系统路由表
// 不会出现在计划里，即使清单里登记的是同样受限的写法也一样（inventory 先挡，这里再核对一次计划本身）。
func TestBuildPlanNeverWholeTable(t *testing.T) {
	for _, sem := range []Semantics{Reentry, Reclaim} {
		p := mustPlan(t, nodeOptions(t, sem))
		for _, c := range p.IPTablesChains {
			if c == "*" || strings.HasPrefix(c, "*") || slices.ContainsFunc([]string{"INPUT", "OUTPUT", "FORWARD", "PREROUTING", "POSTROUTING"}, func(b string) bool { return matchName(c, b) }) {
				t.Errorf("%s: chain pattern %q covers a whole table or a built-in chain", sem, c)
			}
		}
		for _, rt := range p.RouteTables {
			if rt == 0 || (rt >= 253 && rt <= 255) {
				t.Errorf("%s: system route table %d", sem, rt)
			}
		}
		for _, pref := range p.IPRulePrefs {
			if pref == 0 || pref >= 32766 {
				t.Errorf("%s: kernel rule priority %d", sem, pref)
			}
		}
		for _, l := range p.Links {
			if matchName(l, "eth0") || matchName(l, "lo") {
				t.Errorf("%s: link pattern %q covers a host interface", sem, l)
			}
		}
	}
}

func TestBuildPlanDeterministic(t *testing.T) {
	a, err := json.Marshal(mustPlan(t, nodeOptions(t, Reclaim)))
	if err != nil {
		t.Fatal(err)
	}
	o := nodeOptions(t, Reclaim)
	o.LocalVolumes = []string{testLocalVol, testLocalVol}
	o.VIPs = append(o.VIPs, o.VIPs...)
	b, err := json.Marshal(mustPlan(t, o))
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Errorf("plans differ:\n%s\n%s", a, b)
	}
}

func TestBuildPlanHostsBlockInNodeConfig(t *testing.T) {
	m := testManifest(t, inventory.Item{Kind: inventory.KindHostsBlock, Path: "/etc/hosts", Category: inventory.NodeConfig, Op: "ApplyNodeConfig#9"})
	for _, sem := range []Semantics{Reentry, Reclaim} {
		p := mustPlan(t, Options{Semantics: sem, Manifest: m})
		if !p.HostsBlock {
			t.Errorf("%s: a NodeConfig hosts block is not planned for removal", sem)
		}
	}
}

// TestBuildPlanRejects：输入不能生成安全计划时整个拒绝，什么都不删。
func TestBuildPlanRejects(t *testing.T) {
	vip := []netip.Addr{netip.MustParseAddr(testVIP)}
	for _, tc := range []struct {
		name string
		o    func(t *testing.T) Options
	}{
		{"unknown semantics", func(t *testing.T) Options { return Options{Semantics: "Wipe", Manifest: nodeManifest(t)} }},
		{"no manifest", func(*testing.T) Options { return Options{Semantics: Reentry} }},
		{"unsorted manifest", func(t *testing.T) Options {
			m := nodeManifest(t)
			m.Items[0], m.Items[1] = m.Items[1], m.Items[0]
			return Options{Semantics: Reentry, Manifest: m}
		}},
		{"manifest item outside its category's locations", func(t *testing.T) Options {
			m := nodeManifest(t)
			m.Items = append(m.Items, inventory.Item{Kind: inventory.KindImage, Path: "zzz.example.test/x:1", Category: inventory.StagedArtifact, Op: "X#1"},
				inventory.Item{Kind: inventory.KindNetRule, Path: "iptables-chain:*", Category: inventory.CNI, Op: "X#1"})
			return Options{Semantics: Reentry, Manifest: m}
		}},
		{"relative local volume", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), LocalVolumes: []string{"data/vol1"}}
		}},
		{"unclean local volume", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), LocalVolumes: []string{"/data/../etc"}}
		}},
		{"local volume is a system directory", func(t *testing.T) Options {
			return Options{Semantics: Reclaim, Manifest: nodeManifest(t), LocalVolumes: []string{"/var/lib"}}
		}},
		{"local volume in /etc", func(t *testing.T) Options {
			return Options{Semantics: Reclaim, Manifest: nodeManifest(t), LocalVolumes: []string{"/etc/data"}}
		}},
		{"local volume holds the agent's data", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), LocalVolumes: []string{"/var/lib/matr-hostagent/vol"}}
		}},
		{"local volume in containerd's data", func(t *testing.T) Options {
			return Options{Semantics: Reclaim, Manifest: nodeManifest(t), LocalVolumes: []string{"/var/lib/containerd/vol"}}
		}},
		{"local volume is /var", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), LocalVolumes: []string{"/var"}}
		}},
		{"IPv6 VIP", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), VIPs: []netip.Addr{netip.MustParseAddr("2001:db8::5")}}
		}},
		{"loopback VIP", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), VIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
		}},
		{"unspecified VIP", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t), VIPs: append(vip, netip.IPv4Unspecified())}
		}},
		{"systemd unit in a removed category", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t,
				inventory.Item{Kind: inventory.KindSystemdUnit, Path: "kube-vip-watch.service", Category: inventory.NodeConfig, Op: "ApplyNodeConfig#9"})}
		}},
		{"firewall rule in a removed category", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t,
				inventory.Item{Kind: inventory.KindFirewallRule, Path: "nft:inet:cilium", Category: inventory.CNI, Op: "Bootstrap#7"})}
		}},
		{"node config inside node-feature-discovery (XK27)", func(t *testing.T) Options {
			return Options{Semantics: Reentry, Manifest: nodeManifest(t,
				inventory.Item{Kind: inventory.KindFile, Path: "/etc/kubernetes/node-feature-discovery/features.d/matr", Category: inventory.NodeConfig, Op: "ApplyNodeConfig#9"})}
		}},
		{"CNI data inside a local volume", func(t *testing.T) Options {
			return Options{Semantics: Reclaim, LocalVolumes: []string{"/var/lib/cilium/local/vol1"}, Manifest: nodeManifest(t,
				inventory.Item{Kind: inventory.KindDir, Path: "/var/lib/cilium/local/vol1/cache", Category: inventory.CNI, Op: "Bootstrap#7"})}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := BuildPlan(tc.o(t))
			if !errors.Is(err, ErrInvalidPlan) || p != nil {
				t.Fatalf("BuildPlan = %v, %v; want ErrInvalidPlan", p, err)
			}
		})
	}
}

// TestBuildPlanRejectsLocalVolume：本地卷落在系统目录、包管理器与 systemd 的状态、SSH 目录、agent、
// containerd、etcd、kubelet 的目录里时，两种语义都拒绝（重入也查：本地卷进 Keep，声明错了会让清理跳过
// 整棵树，回收则会清空它）。
//
// /var/lib/kubelet 里的本地卷不能接受：Run 在白名单的删树之前运行 kubeadm reset，它的 cleanup-node
// 阶段卸载 /var/lib/kubelet 下的每一个挂载点再清空整个目录，Keep 管不到（lc §9.7.6 的“声明的本地卷
// 路径除外”做不到，已报给计划负责人与 X1-2）。TestRunKubeadmResetEmptiesKubeletDir 在假主机上演示。
func TestBuildPlanRejectsLocalVolume(t *testing.T) {
	for _, lv := range []string{
		"/var/lib/kubelet", "/var/lib/kubelet/local/vol1", "/var/lib/kubelet/pods/uid-1/volumes/x",
		"/var/lib/dpkg", "/var/lib/rpm/vol", "/var/lib/apt/lists", "/var/lib/dnf/vol", "/var/lib/yum/vol", "/var/lib/systemd/vol",
		"/root", "/root/data", "/root/.ssh", "/home/alice/.ssh", "/data/.ssh/keys", "/opt/cni", "/opt/cni/bin",
		"/var/lib/etcd/vol", "/var/log/vol", "/usr/local", "/usr/local/data", "/srv", "/mnt",
	} {
		for _, sem := range []Semantics{Reentry, Reclaim} {
			p, err := BuildPlan(Options{Semantics: sem, Manifest: nodeManifest(t), LocalVolumes: []string{lv}})
			if !errors.Is(err, ErrInvalidPlan) || p != nil {
				t.Errorf("%s with local volume %s: BuildPlan returned a plan (%v) or a different error %v; want ErrInvalidPlan", sem, lv, p != nil, err)
			}
		}
	}
	// 合规的写法：挂载点或池的数据前缀下（RFC 0004 附录的示例）、家目录下的数据目录、/opt 下驱动的目录。
	for _, lv := range []string{"/data/local-volumes", "/data/vol1", "/home/alice/data", "/opt/local-path-provisioner", "/mnt/disk1", "/srv/pv", "/var/lib/local-volumes"} {
		p := mustPlan(t, Options{Semantics: Reclaim, Manifest: nodeManifest(t), LocalVolumes: []string{lv}})
		if !slices.Equal(p.LocalVolumes, []string{lv}) || !slices.Contains(p.Keep, lv) {
			t.Errorf("%s: LocalVolumes = %v, Keep = %v", lv, p.LocalVolumes, p.Keep)
		}
	}
}
