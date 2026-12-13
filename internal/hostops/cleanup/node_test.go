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
	"net/netip"
	"path/filepath"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/inventory"
	"matrspace.com/matrspace/internal/hostops/cni/cilium"
)

// 测试里的一台控制面节点：按 lifecycle §9.2.4 登记的安装清单，加上主机上平台之外的东西（管理员的文件、
// 接口、规则、链），后者清理之后必须原样留下。地址用文档地址段。

const (
	testVIP      = "192.0.2.5"
	testLocalVol = "/data/vol1"
)

// cniItems 是 kubeadm.Run 在 Bootstrap 时登记的 Cilium 名字（cni.CleanupSpec.Patterns，类别 CNI）。
func cniItems() []inventory.Item {
	var out []inventory.Item
	for _, p := range cilium.New().CleanupNames().Patterns() {
		out = append(out, inventory.Item{Kind: inventory.Kind(p.Kind), Path: p.Path, Category: inventory.CNI, Op: "Bootstrap#7"})
	}
	return out
}

// nodeItems 是一台引导过的控制面节点的安装清单（除 CNI 之外的部分）。
func nodeItems() []inventory.Item {
	it := func(kind inventory.Kind, path string, c inventory.Category, op string) inventory.Item {
		return inventory.Item{Kind: kind, Path: path, Category: c, Op: op}
	}
	return []inventory.Item{
		// matr-hostagent install。
		it(inventory.KindFile, "/usr/local/bin/matr-hostagent", inventory.Agent, "Install#0"),
		it(inventory.KindSystemdUnit, "matr-hostagent.service", inventory.Agent, "Install#0"),
		it(inventory.KindDir, "/etc/matr-hostagent", inventory.Agent, "Install#0"),
		// 预检修复（lifecycle §9.5）。
		it(inventory.KindSysctl, "/etc/sysctl.d/99-kubernetes.conf", inventory.PreflightFix, "Remediate#2"),
		it(inventory.KindModulesLoad, "/etc/modules-load.d/matrspace.conf", inventory.PreflightFix, "Remediate#2"),
		it(inventory.KindHostsBlock, "/etc/hosts", inventory.PreflightFix, "Remediate#2"),
		it(inventory.KindFirewallRule, "firewalld:service:matrspace", inventory.PreflightFix, "Remediate#2"),
		it(inventory.KindFile, "/etc/fstab", inventory.PreflightFix, "Remediate#2"),
		it(inventory.KindPackage, "conntrack", inventory.OSPackage, "Remediate#2"),
		// StageArtifacts：节点运行时与制品（lifecycle §9.7.3）。
		it(inventory.KindFile, "/usr/local/bin/containerd", inventory.Runtime, "StageArtifacts#4"),
		it(inventory.KindFile, "/usr/local/bin/kubeadm", inventory.Runtime, "StageArtifacts#4"),
		it(inventory.KindFile, "/opt/cni/bin/loopback", inventory.Runtime, "StageArtifacts#4"),
		it(inventory.KindFile, "/etc/containerd/config.toml", inventory.Runtime, "StageArtifacts#4"),
		it(inventory.KindSystemdUnit, "containerd.service", inventory.Runtime, "StageArtifacts#4"),
		it(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/sha256-1111", inventory.StagedArtifact, "StageArtifacts#4"),
		it(inventory.KindImage, "registry.k8s.io/pause:3.10.1", inventory.StagedArtifact, "StageArtifacts#4"),
		it(inventory.KindImage, "registry.k8s.io/kube-apiserver:v1.36.8", inventory.StagedArtifact, "StageArtifacts#4"),
		// Bootstrap（kubeadm.Run）：引导数据写的文件、kube-vip 清单、哨兵。
		it(inventory.KindFile, "/run/kubeadm/kubeadm.yaml", inventory.KubeadmGenerated, "Bootstrap#7"),
		it(inventory.KindFile, "/etc/kubernetes/pki/ca.crt", inventory.KubeadmGenerated, "Bootstrap#7"),
		it(inventory.KindFile, "/run/cluster-api/bootstrap-success.complete", inventory.KubeadmGenerated, "Bootstrap#7"),
		it(inventory.KindFile, "/etc/kubernetes/manifests/kube-vip.yaml", inventory.NodeConfig, "Bootstrap#7"),
		// 平台配置目录里的节点配置（RFC 0004 §15.3）与镜像仓库主机项（XK21）。
		it(inventory.KindFile, "/etc/kubernetes/matrspace/audit-policy.yaml", inventory.NodeConfig, "ApplyNodeConfig#8"),
		it(inventory.KindDir, "/etc/containerd/certs.d/hub.example.test:8443", inventory.NodeConfig, "ApplyNodeConfig#8"),
	}
}

// testManifest 经 inventory.Store 登记（套用 X1-3a 的全部登记规则）后读回。
func testManifest(t *testing.T, items ...inventory.Item) *inventory.Manifest {
	t.Helper()
	s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if err := s.Create(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(items...); err != nil {
		t.Fatalf("register: %v", err)
	}
	m, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func nodeManifest(t *testing.T, extra ...inventory.Item) *inventory.Manifest {
	t.Helper()
	return testManifest(t, append(append(cniItems(), nodeItems()...), extra...)...)
}

func mustPlan(t *testing.T, o Options) *Plan {
	t.Helper()
	p, err := BuildPlan(o)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	return p
}

func nodeOptions(t *testing.T, s Semantics) Options {
	return Options{
		Semantics:    s,
		Manifest:     nodeManifest(t),
		LocalVolumes: []string{testLocalVol},
		VIPs:         []netip.Addr{netip.MustParseAddr(testVIP)},
	}
}

// foreign 是主机上平台之外、清理必须原样留下的文件。
var foreignFiles = map[string]string{
	"/etc/cni/net.d/99-site.conflist":                         "site cni config\n",
	"/etc/kubernetes/matrspace/site-notes.txt":                "kept with the platform config dir\n",
	"/etc/kubernetes/node-feature-discovery/features.d/gpu":   "nvidia.com/gpu.present=true\n",
	"/etc/containerd/conf.d/99-nvidia.toml":                   "[plugins]\n",
	"/etc/sysctl.d/90-site.conf":                              "vm.swappiness=10\n",
	"/sys/fs/bpf/tc/globals/site_map":                         "",
	"/sys/fs/bpf/site/prog":                                   "",
	"/var/lib/matr-hostagent/state.json":                      "{}\n",
	"/var/lib/matr-hostagent/manifest.json":                   "{}\n",
	"/var/lib/matr-hostagent/journal/000001.log":              "{}\n",
	"/var/lib/matr-hostagent/id/key.pem":                      "key\n",
	"/etc/matr-hostagent/config.json":                         "{}\n",
	"/opt/cni/bin/loopback":                                   "bin\n",
	"/etc/sysctl.d/99-kubernetes.conf":                        "net.ipv4.ip_forward=1\n",
	testLocalVol + "/pv-a/data.db":                            "precious\n",
	"/var/lib/containerd/io.containerd.content.v1.content/x":  "blob\n",
	"/var/lib/cni/results/cilium-xyz":                         "runtime cache, not registered\n",
	"/etc/admin-notes":                                        "admin\n",
	"/usr/local/bin/containerd":                               "bin\n",
	"/usr/local/bin/kubeadm":                                  "bin\n",
	"/usr/local/bin/matr-hostagent":                           "bin\n",
	"/var/lib/matr-hostagent/artifacts/sha256-1111/kubelet":   "staged\n",
	"/var/lib/matr-hostagent/artifacts/sha256-2222/unrelated": "not registered\n",
	// /var/log 里不是 kubelet 的东西：系统日志、管理员放在 /var/log/containers 里的普通文件（名字也以
	// .log 结尾）与它指向的日志。
	"/var/log/syslog":                    "system log\n",
	"/var/log/containers/site-agent.log": "a regular file, not a kubelet link\n",
	"/var/log/site/agent.log":            "site agent log\n",
}

// podLogFiles 是前一个集群的 Pod 写到标准输出的日志（kubelet 的 podLogsDir，S17）。
var podLogFiles = []string{
	"/var/log/pods/kube-system_kube-apiserver-cp1_uid-a/kube-apiserver/0.log",
	"/var/log/pods/team-a_secret-app-7d9f_uid-b/app/0.log",
	"/var/log/pods/team-a_secret-app-7d9f_uid-b/app/0.log.20261201-000000.gz",
}

// kubeletLogLinks 是 kubelet 在 /var/log/containers 里给容器日志建的符号链接（链接 → 目标）。kubelet 写
// 绝对路径；相对的一条核对按链接所在的目录解析。
var kubeletLogLinks = map[string]string{
	"/var/log/containers/secret-app-7d9f_team-a_app-0123abcd.log":                  "/var/log/pods/team-a_secret-app-7d9f_uid-b/app/0.log",
	"/var/log/containers/kube-apiserver-cp1_kube-system_kube-apiserver-4567ef.log": "/var/log/pods/kube-system_kube-apiserver-cp1_uid-a/kube-apiserver/0.log",
	"/var/log/containers/relative_team-a_app-89ab.log":                             "../pods/team-a_secret-app-7d9f_uid-b/app/0.log",
}

// foreignLogLinks 是 /var/log/containers 里不是 kubelet 建的符号链接（目标不在 /var/log/pods 里，或者
// 名字不以 .log 结尾），清理不动。
var foreignLogLinks = map[string]string{
	"/var/log/containers/site-agent-link.log": "/var/log/site/agent.log",
	"/var/log/containers/site-escape.log":     "/var/log/pods/../site/agent.log",
	"/var/log/containers/site-pods-link":      "/var/log/pods/team-a_secret-app-7d9f_uid-b/app/0.log",
}

// hostsFile 带一段预检修复写的平台管理的 hosts 条目。
const hostsFile = "127.0.0.1 localhost\n# BEGIN matrspace-managed\n192.0.2.30 hub.example.test\n# END matrspace-managed\n192.0.2.77 site.example.test\n"

// ciliumNode 返回一台跑过 Cilium 的控制面节点：平台与 Cilium 留下的东西都在，另有管理员的东西。
func ciliumNode(t *testing.T) *fakeHost {
	t.Helper()
	h := newFakeHost(t)
	// /var/run → /run（各发行版都是这样；测试根里的链接是相对的）。
	h.mkdir("/run")
	h.symlink("../run", "/var/run")
	for p, c := range foreignFiles {
		h.write(p, c)
	}
	h.write("/etc/hosts", hostsFile)
	// kubeadm 与 kubelet 的文件。
	for _, p := range []string{
		"/etc/kubernetes/admin.conf", "/etc/kubernetes/super-admin.conf", "/etc/kubernetes/kubelet.conf",
		"/etc/kubernetes/manifests/kube-apiserver.yaml", "/etc/kubernetes/manifests/etcd.yaml",
		"/etc/kubernetes/manifests/kube-vip.yaml", "/etc/kubernetes/pki/ca.crt", "/etc/kubernetes/pki/ca.key",
		"/etc/kubernetes/matrspace/audit-policy.yaml",
		"/var/lib/kubelet/config.yaml", "/var/lib/kubelet/pki/kubelet.crt",
		"/var/lib/kubelet/pods/uid-1/etc-hosts",
		"/var/lib/etcd/member/snap/db", "/run/kubeadm/kubeadm.yaml", "/run/cluster-api/bootstrap-success.complete",
	} {
		h.write(p, "x\n")
	}
	// kubelet 给 Pod 的本地卷做的绑定挂载：挂载点里的内容属于本地卷，清理只能卸载，不能删进去。
	bind := "/var/lib/kubelet/pods/uid-1/volumes/kubernetes.io~local-volume/pv-a"
	h.write(bind+"/data.db", "precious (seen through the bind mount)\n")
	h.write("/etc/containerd/certs.d/hub.example.test:8443/hosts.toml", "server = \"https://hub.example.test:8443\"\n")
	h.write("/etc/containerd/certs.d/hub.example.test:8443/ca.crt", "ca\n")
	// Cilium 留在主机上的文件。
	for _, p := range []string{
		"/etc/cni/net.d/05-cilium.conflist", "/etc/cni/net.d/10-flannel.conflist.cilium_bak",
		"/opt/cni/bin/cilium-cni", "/etc/sysctl.d/99-zzz-override_cilium.conf",
		"/var/lib/cilium/bpf/ep.o", "/run/cilium/cilium.pid", "/run/cilium/state/health",
		"/sys/fs/bpf/cilium/devices/eth0/links/cil_from_netdev", "/sys/fs/bpf/tc/globals/cilium_calls_00001",
		"/sys/fs/bpf/tc/globals/cilium_lb4_services_v2",
	} {
		h.write(p, "")
	}
	h.mkdir("/run/cilium/cgroupv2")
	// kubelet 的 Pod 日志与链接，/var/log/containers 里别人的链接。
	for _, p := range podLogFiles {
		h.write(p, "password=hunter2\n")
	}
	for l, target := range kubeletLogLinks {
		h.symlink(target, l)
	}
	for l, target := range foreignLogLinks {
		h.symlink(target, l)
	}
	h.write("/proc/net/ip_tables_names", "filter\nnat\n")
	h.mkdir("/proc/self")

	h.mounts = []Mount{
		{Point: "/", FSType: "ext4"},
		{Point: "/sys/fs/bpf", FSType: "bpf"},
		{Point: "/run", FSType: "tmpfs"},
		{Point: "/run/cilium/cgroupv2", FSType: "cgroup2"},
		{Point: "/run/cilium/cgroupv2", FSType: "cgroup2"}, // mount-cgroup init 容器叠加挂了两次
		{Point: "/run/netns/cni-1111", FSType: "nsfs"},
		{Point: "/run/netns/cilium-health", FSType: "nsfs"},
		{Point: testLocalVol, FSType: "xfs"},
		{Point: bind, FSType: "xfs"},
		{Point: "/var/lib/kubelet/pods/uid-1/volumes/kubernetes.io~projected/kube-api-access", FSType: "tmpfs"},
	}

	h.kubeletActive = true
	h.kubeletRecreates = true
	h.staticPods = []string{"sandbox-kube-apiserver", "sandbox-etcd"}
	h.sandboxes = []string{"sandbox-kube-apiserver", "sandbox-etcd", "sandbox-cilium"}
	h.containers = []string{"ctr-apiserver", "ctr-cilium-agent"}
	h.ctrContainers = []string{"sandbox-kube-apiserver", "sandbox-etcd", "sandbox-cilium", "ctr-apiserver", "ctr-cilium-agent", "orphan-0001"}
	h.images = []string{"registry.k8s.io/pause:3.10.1", "registry.k8s.io/kube-apiserver:v1.36.8", "docker.io/library/site-tool:1"}
	// 内容库：每个镜像的清单、配置与层（两个镜像共用一层，像真的内容库那样去重）。
	h.imageBlobs = map[string][]string{
		"registry.k8s.io/pause:3.10.1":           {"sha256:pause-manifest", "sha256:pause-config", "sha256:layer-base"},
		"registry.k8s.io/kube-apiserver:v1.36.8": {"sha256:apiserver-manifest", "sha256:apiserver-config", "sha256:layer-base", "sha256:apiserver-layer"},
		"docker.io/library/site-tool:1":          {"sha256:site-manifest", "sha256:site-layer"},
	}
	h.blobs = []string{"sha256:pause-manifest", "sha256:pause-config", "sha256:layer-base", "sha256:apiserver-manifest",
		"sha256:apiserver-config", "sha256:apiserver-layer", "sha256:site-manifest", "sha256:site-layer"}

	h.netns = []string{"cni-1111", "cilium-health", "site-blue"}
	h.links = []fakeLink{
		{name: "lo"},
		{name: "eth0"},
		{name: "eth1", xdp: []XDPAttachment{{Mode: xdpAttachedDrv, Name: "site_xdp_fw"}}},
		{name: "cilium_net", peer: "cilium_host"},
		{name: "cilium_host", peer: "cilium_net", xdp: []XDPAttachment{{Mode: xdpAttachedSKB, Name: "cil_xdp_entry"}}},
		{name: "cilium_vxlan"},
		{name: "lxc_health"},
		{name: "lxc8a3f1b2c"},
		{name: "br-site"},
	}
	h.qdiscs = map[string]string{"eth0": "clsact", "cilium_host": "clsact", "lxc8a3f1b2c": "clsact"}
	h.filters = []TCFilter{
		{Dev: "eth0", Direction: "ingress", Protocol: "all", Pref: 1, Handle: "0x1", BPFName: "cil_from_netdev-eth0", ProgName: "cil_from_netdev"},
		{Dev: "eth0", Direction: "egress", Protocol: "all", Pref: 1, Handle: "0x1", BPFName: "cil_to_netdev-eth0", ProgName: "cil_to_netdev"},
		{Dev: "eth0", Direction: "ingress", Protocol: "ip", Pref: 49152, Handle: "0x1", BPFName: "site_ingress.o:[tc]", ProgName: "site_ingress"},
		{Dev: "cilium_host", Direction: "ingress", Protocol: "all", Pref: 1, Handle: "0x1", BPFName: "cil_to_host-cilium_host", ProgName: "cil_to_host"},
		{Dev: "lxc8a3f1b2c", Direction: "ingress", Protocol: "all", Pref: 1, Handle: "0x1", BPFName: "cil_from_container-lxc8a3f1b2c", ProgName: "cil_from_contai"},
	}
	h.rules = []Rule{
		{Family: "-4", Priority: 0, Table: "local"},
		{Family: "-4", Priority: 9, Table: "2004"},
		{Family: "-4", Priority: 10, Table: "2005"},
		{Family: "-4", Priority: 100, Table: "100"}, // 管理员的策略路由
		{Family: "-4", Priority: 32766, Table: "main"},
		{Family: "-4", Priority: 32767, Table: "default"},
		{Family: "-6", Priority: 0, Table: "local"},
		{Family: "-6", Priority: 32766, Table: "main"},
	}
	h.tables = map[string]bool{"-4 2004": true, "-4 2005": true, "-4 100": true}
	h.routes = map[string]int{"-4 2004": 2, "-4 2005": 1, "-4 100": 3}
	h.addrs = []Address{
		{Link: "lo", Prefix: netip.MustParsePrefix("127.0.0.1/8")},
		{Link: "eth0", Prefix: netip.MustParsePrefix("192.0.2.11/24")},
		{Link: "eth0", Prefix: netip.MustParsePrefix(testVIP + "/32")},
		{Link: "cilium_host", Prefix: netip.MustParsePrefix("10.0.0.21/32")},
	}

	// iptables-nft：Cilium 的链与跳转、kubelet 的链、管理员的链。
	h.addChain("iptables", "filter", "CILIUM_INPUT", []string{`-m mark --mark 0x200/0xf00 -m comment --comment "cilium: ACCEPT for proxy traffic" -j ACCEPT`},
		`INPUT -m comment --comment "cilium-feeder: CILIUM_INPUT"`)
	h.addChain("iptables", "filter", "CILIUM_FORWARD", []string{`-o cilium_host -m comment --comment "cilium: any->cluster on cilium_host forward accept" -j ACCEPT`},
		`FORWARD -m comment --comment "cilium-feeder: CILIUM_FORWARD"`)
	h.addChain("iptables", "filter", "KUBE-FIREWALL", []string{`! -s 127.0.0.0/8 -d 127.0.0.0/8 -m comment --comment "block incoming localnet connections" -m conntrack ! --ctstate RELATED,ESTABLISHED,DNAT -j DROP`},
		"INPUT", "OUTPUT")
	h.addChain("iptables", "filter", "SITE-INPUT", []string{"-p tcp --dport 22 -j ACCEPT"}, "INPUT -i eth0")
	h.addChain("iptables", "nat", "CILIUM_POST_nat", []string{`-s 10.0.0.0/24 ! -d 10.0.0.0/24 ! -o cilium_+ -m comment --comment "cilium masquerade non-cluster" -j MASQUERADE`},
		`POSTROUTING -m comment --comment "cilium-feeder: CILIUM_POST_nat"`)
	h.addChain("iptables", "nat", "CILIUM_PRE_nat", nil, `PREROUTING -m comment --comment "cilium-feeder: CILIUM_PRE_nat"`)
	h.addChain("iptables", "mangle", "KUBE-KUBELET-CANARY", nil)
	h.addChain("ip6tables", "mangle", "KUBE-KUBELET-CANARY", nil)
	h.addChain("ip6tables", "filter", "SITE6-INPUT", nil, "INPUT")
	// iptables-legacy：只有 Cilium 早先写下的一条链。
	h.addChain("iptables-legacy", "filter", "CILIUM_INPUT", nil, `INPUT -m comment --comment "cilium-feeder: CILIUM_INPUT"`)
	h.missing["ip6tables-legacy-save"] = true
	return h
}
