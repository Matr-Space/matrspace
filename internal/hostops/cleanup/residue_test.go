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
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestJudge(t *testing.T) {
	p := mustPlan(t, nodeOptions(t, Reclaim))
	vip := netip.MustParsePrefix(testVIP + "/32")
	s := &Snapshot{
		KubeletState:  "active",
		Containers:    []string{"c1"},
		Sandboxes:     []string{"s1"},
		NetNamespaces: []string{"cni-1", "cilium-health", "site-blue"},
		TCFilters: []TCFilter{
			{Dev: "eth0", Direction: "ingress", BPFName: "cil_from_netdev-eth0"},
			{Dev: "eth0", Direction: "ingress", BPFName: "site.o", ProgName: "site_cls"},
		},
		Links: []Link{
			{Name: "eth0", XDP: []XDPAttachment{{Mode: 1, Name: "site_fw"}}},
			{Name: "cilium_host", XDP: []XDPAttachment{{Mode: 2, Name: "cil_xdp_entry"}}},
			{Name: "lxc_health"},
		},
		Mounts:    []string{"/run/cilium/cgroupv2"},
		Rules:     []Rule{{Family: "-4", Priority: 9, Table: "2004"}, {Family: "-4", Priority: 100, Table: "100"}},
		Routes:    map[uint32]int{2004: 2, 2005: 0, 100: 7},
		Addresses: []Address{{Link: "eth0", Prefix: vip}, {Link: "eth0", Prefix: netip.MustParsePrefix(testVIP + "/24")}},
		Chains: []IPTablesChain{
			{Backend: "iptables", Table: "nat", Name: "CILIUM_POST_nat"},
			{Backend: "ip6tables", Table: "filter", Name: "KUBE-FIREWALL"},
			{Backend: "iptables", Table: "filter", Name: "SITE-INPUT"},
		},
		Paths: []PathResidue{
			{Check: "path", Path: "/opt/cni/bin/cilium-cni"},
			{Check: "tree", Path: "/var/lib/etcd/member"},
			{Check: "local-volume", Path: testLocalVol + "/pv-a"},
			{Check: "pod-log", Path: "/var/log/pods/team-a_secret-app-7d9f_uid-b"},
		},
		Images:      []string{"registry.k8s.io/pause:3.10.1", "docker.io/library/site-tool:1"},
		Content:     []string{"sha256:site-layer"},
		ProbeErrors: []string{"ip -json netns list: exit status 1"},
	}
	want := []Finding{
		{"probe", "ip -json netns list: exit status 1"},
		{"kubelet", "active"},
		{"cri-container", "c1"},
		{"cri-sandbox", "s1"},
		{"netns", "cni-1"},
		{"netns", "cilium-health"},
		{"tc-filter", "eth0 ingress cil_from_netdev-eth0"},
		{"xdp-program", "cilium_host cil_xdp_entry"},
		{"link", "cilium_host"},
		{"link", "lxc_health"},
		{"mount", "/run/cilium/cgroupv2"},
		{"ip-rule", "-4 pref 9 table 2004"},
		{"route-table", "table 2004: 2 routes"},
		{"vip", testVIP + "/32 dev eth0"},
		{"iptables-chain", "iptables/nat/CILIUM_POST_nat"},
		{"iptables-chain", "ip6tables/filter/KUBE-FIREWALL"},
		{"path", "/opt/cni/bin/cilium-cni"},
		{"tree", "/var/lib/etcd/member"},
		{"pod-log", "/var/log/pods/team-a_secret-app-7d9f_uid-b"},
		{"local-volume", testLocalVol + "/pv-a"},
		{"image", "registry.k8s.io/pause:3.10.1"},
		{"image", "docker.io/library/site-tool:1"}, // 没登记的镜像同样是残留（S16）
		{"content", "sha256:site-layer"},
	}
	if got := Judge(p, s); !reflect.DeepEqual(got, want) {
		t.Errorf("Judge =\n%v\nwant\n%v", got, want)
	}
	// 重入不核对镜像与内容。
	if got := Judge(mustPlan(t, nodeOptions(t, Reentry)), &Snapshot{Images: s.Images, Content: s.Content}); len(got) != 0 {
		t.Errorf("Reentry judged images: %v", got)
	}
	if got := Judge(p, &Snapshot{KubeletState: "inactive"}); len(got) != 0 {
		t.Errorf("a clean snapshot: %v", got)
	}
}

func TestJudgeCapsEachCheck(t *testing.T) {
	p := mustPlan(t, nodeOptions(t, Reentry))
	s := &Snapshot{}
	for i := range 300 {
		s.Links = append(s.Links, Link{Name: fmt.Sprintf("lxc%08x", i)})
	}
	got := Judge(p, s)
	if len(got) != maxFindingsPerCheck+1 || got[maxFindingsPerCheck] != (Finding{"link", "and 284 more"}) {
		t.Errorf("Judge = %d findings, last %v", len(got), got[len(got)-1])
	}
}

// hostcheckReport 是 hostcheck.sh 一台主机的输出换成的 Snapshot。
type hostcheckReport struct {
	host string
	snap *Snapshot
}

var (
	hcHostRE     = regexp.MustCompile(`\bhost-\d+\b`)
	hcCRIRE      = regexp.MustCompile(`^容器: (\d+) 个；Pod 沙箱: (\d+) 个$`)
	hcBPFRE      = regexp.MustCompile(`^Cilium bpffs: (\d+) 个目录；tc/globals 下 cilium_ map (\d+) 个$`)
	hcRoutesRE   = regexp.MustCompile(`^Cilium 路由规则（表 2004/2005）: (\d+)；表内路由 (\d+)/(\d+)$`)
	hcIPTablesRE = regexp.MustCompile(`^iptables CILIUM_ 规则: nft (\d+)，legacy (\d+)$`)
	hcTreeRE     = regexp.MustCompile(`^残留 (/\S+): (\d+) 项$`)
)

// parseHostcheck 把原型 host/hostcheck.sh 的“清理”与 “Cilium” 两节换成 Snapshot：数出来的个数换成同样
// 多的占位名字（hostcheck 只打印个数），路径一行换成 Paths（与 collect 一样只记仍在的）。不认识的行
// 让测试失败：换算漏掉一行就可能把残留当成干净。
//
// 不换算的行：清理日志的末尾（带“清理前”的计数、“已删掉残留的 VIP”、cleanup done）；Calico 的接口与
// /var/lib/calico（1.0 只带 Cilium，T-4）；/etc/cni/net.d 的总项数（白名单只管 Cilium 写的几个文件，它们
// 在 Cilium 一节逐个核对）；nft 的表名（iptables-nft 留下的空基础表不属平台写入，RFC 0004 §11.2）。
func parseHostcheck(t *testing.T, data string) []hostcheckReport {
	t.Helper()
	var out []hostcheckReport
	var s *Snapshot
	n := func(v string) int {
		i, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("count %q: %v", v, err)
		}
		return i
	}
	placeholders := func(prefix string, k int) []string {
		var ps []string
		for i := range k {
			ps = append(ps, fmt.Sprintf("%s-%d", prefix, i+1))
		}
		return ps
	}
	for _, line := range strings.Split(data, "\n") {
		if strings.HasPrefix(line, "## ") {
			host := hcHostRE.FindString(line)
			if host == "" {
				t.Fatalf("no host in %q", line)
			}
			s = &Snapshot{Routes: map[uint32]int{}}
			out = append(out, hostcheckReport{host: host, snap: s})
			continue
		}
		if s == nil {
			if strings.TrimSpace(line) != "" {
				t.Fatalf("line before the first host: %q", line)
			}
			continue
		}
		var m []string
		switch {
		case line == "" || line == "### 清理" || line == "### Cilium" || strings.Contains(line, "（清理前）") ||
			strings.HasPrefix(line, "== ") || strings.HasPrefix(line, "已删掉残留的 VIP") || strings.HasPrefix(line, "接口:") ||
			strings.HasPrefix(line, "nft 表:") || strings.HasSuffix(line, "/var/lib/calico") || strings.HasPrefix(line, "残留 /etc/cni/net.d:"):
		case strings.HasPrefix(line, "kubelet: "):
			s.KubeletState = strings.TrimPrefix(line, "kubelet: ")
		case hcCRIRE.FindStringSubmatch(line) != nil:
			m = hcCRIRE.FindStringSubmatch(line)
			s.Containers = placeholders("container", n(m[1]))
			s.Sandboxes = placeholders("sandbox", n(m[2]))
		case strings.HasPrefix(line, "iptables KUBE-/cali- 规则: "):
			// 有 Cilium 而没有 kube-proxy 时，KUBE- 开头的规则只能是 kubelet 的链里的。
			for range n(strings.TrimPrefix(line, "iptables KUBE-/cali- 规则: ")) {
				s.Chains = append(s.Chains, IPTablesChain{Backend: "iptables", Table: "filter", Name: "KUBE-FIREWALL"})
			}
		case strings.HasPrefix(line, "VIP: "):
			for range n(strings.TrimPrefix(line, "VIP: ")) {
				s.Addresses = append(s.Addresses, Address{Link: "eth0", Prefix: netip.MustParsePrefix(testVIP + "/32")})
			}
		case strings.HasPrefix(line, "Cilium 接口: "):
			for _, l := range strings.Fields(strings.TrimPrefix(line, "Cilium 接口: ")) {
				s.Links = append(s.Links, Link{Name: l})
			}
		case hcBPFRE.FindStringSubmatch(line) != nil:
			m = hcBPFRE.FindStringSubmatch(line)
			if n(m[1]) > 0 {
				s.Paths = append(s.Paths, PathResidue{Check: "path", Path: "/sys/fs/bpf/cilium"})
			}
			for i := range n(m[2]) {
				s.Paths = append(s.Paths, PathResidue{Check: "path", Path: fmt.Sprintf("/sys/fs/bpf/tc/globals/cilium_map_%d", i)})
			}
		case strings.HasPrefix(line, "Cilium cgroup2 挂载: "):
			for range n(strings.TrimPrefix(line, "Cilium cgroup2 挂载: ")) {
				s.Mounts = append(s.Mounts, "/run/cilium/cgroupv2")
			}
		case strings.HasPrefix(line, "无 /"):
		case hcTreeRE.FindStringSubmatch(line) != nil:
			m = hcTreeRE.FindStringSubmatch(line)
			for i := range n(m[2]) {
				s.Paths = append(s.Paths, PathResidue{Check: "tree", Path: fmt.Sprintf("%s/entry-%d", m[1], i)})
			}
		case strings.HasPrefix(line, "残留 /"):
			s.Paths = append(s.Paths, PathResidue{Check: "path", Path: strings.TrimPrefix(line, "残留 ")})
		case hcRoutesRE.FindStringSubmatch(line) != nil:
			m = hcRoutesRE.FindStringSubmatch(line)
			for range n(m[1]) {
				s.Rules = append(s.Rules, Rule{Family: "-4", Priority: 9, Table: "2004"})
			}
			s.Routes[2004], s.Routes[2005] = n(m[2]), n(m[3])
		case hcIPTablesRE.FindStringSubmatch(line) != nil:
			m = hcIPTablesRE.FindStringSubmatch(line)
			for i := range n(m[1]) {
				s.Chains = append(s.Chains, IPTablesChain{Backend: "iptables", Table: "filter", Name: fmt.Sprintf("CILIUM_rule_%d", i)})
			}
			for i := range n(m[2]) {
				s.Chains = append(s.Chains, IPTablesChain{Backend: "iptables-legacy", Table: "filter", Name: fmt.Sprintf("CILIUM_rule_%d", i)})
			}
		case strings.HasPrefix(line, "tc 过滤器（cil_）: "):
			for i := range n(strings.TrimPrefix(line, "tc 过滤器（cil_）: ")) {
				s.TCFilters = append(s.TCFilters, TCFilter{Dev: "eth0", Direction: "ingress", BPFName: fmt.Sprintf("cil_filter_%d", i)})
			}
		case strings.HasPrefix(line, "网络命名空间: "):
			s.NetNamespaces = strings.Fields(strings.TrimPrefix(line, "网络命名空间: "))
		default:
			t.Fatalf("unknown hostcheck line %q", line)
		}
	}
	return out
}

// TestJudgeS1Hostcheck 是 lc §13.1 的残留扫描用例：补测 S1 在 Rocky 9 与 Debian 13 上按清理第 4 版清理之后
// 的 hostcheck 记录（testdata/s1-hostcheck，来源见那里的 README）。Cilium 一节逐项为零的主机判为干净；
// CRI 里留下已停止的 Pod 沙箱的主机（dc 一台、rc 两台）判出 cri-sandbox。
func TestJudgeS1Hostcheck(t *testing.T) {
	p := mustPlan(t, nodeOptions(t, Reentry))
	want := map[string]map[string][]Finding{
		"dc-after-delete.txt":  {"host-2": {{"cri-sandbox", "sandbox-1"}}},
		"dc2-after-delete.txt": {},
		"dc2-idle.txt":         {},
		"rc-after-delete.txt":  {"host-1": {{"cri-sandbox", "sandbox-1"}, {"cri-sandbox", "sandbox-2"}}, "host-2": {{"cri-sandbox", "sandbox-1"}}},
		"rc-idle.txt":          {},
	}
	files, err := filepath.Glob(filepath.Join("testdata", "s1-hostcheck", "*.txt"))
	if err != nil || len(files) != len(want) {
		t.Fatalf("fixtures %v, %v", files, err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		reports := parseHostcheck(t, string(data))
		if len(reports) < 2 {
			t.Fatalf("%s: %d hosts", f, len(reports))
		}
		for _, r := range reports {
			got := Judge(p, r.snap)
			if w := want[filepath.Base(f)][r.host]; !slices.Equal(got, w) {
				t.Errorf("%s %s: Judge = %v, want %v", filepath.Base(f), r.host, got, w)
			}
		}
	}
}

// TestJudgeHostcheckEveryLine 用一份每一项都不为零的 hostcheck 输出（合成的，不是记录）核对换算的每一行
// 都进了判定：任何一项残留都让 Reset 失败。
func TestJudgeHostcheckEveryLine(t *testing.T) {
	const dirty = `## host-9 2026-12-12T00:00:00Z
### 清理
iptables CILIUM_ 规则（清理前）：42
== 2026-12-12T00:00:00Z cleanup done
残留 /etc/kubernetes: 2 项
无 /var/lib/kubelet
残留 /var/lib/etcd: 1 项
残留 /etc/cni/net.d: 3 项
kubelet: active
容器: 1 个；Pod 沙箱: 1 个
接口:
iptables KUBE-/cali- 规则: 1
nft 表: table ip filter
VIP: 1
### Cilium
Cilium 接口: cilium_host lxc_health
Cilium bpffs: 1 个目录；tc/globals 下 cilium_ map 1 个
Cilium cgroup2 挂载: 1
残留 /var/run/cilium
无 /var/lib/cilium
残留 /opt/cni/bin/cilium-cni
无 /etc/cni/net.d/05-cilium.conflist
无 /etc/sysctl.d/99-zzz-override_cilium.conf
Cilium 路由规则（表 2004/2005）: 1；表内路由 2/0
iptables CILIUM_ 规则: nft 1，legacy 1
tc 过滤器（cil_）: 1
网络命名空间: cilium-health site-blue
`
	reports := parseHostcheck(t, dirty)
	got := Judge(mustPlan(t, nodeOptions(t, Reentry)), reports[0].snap)
	var checks []string
	for _, f := range got {
		if !slices.Contains(checks, f.Check) {
			checks = append(checks, f.Check)
		}
	}
	want := []string{"kubelet", "cri-container", "cri-sandbox", "netns", "tc-filter", "link", "mount", "ip-rule", "route-table", "vip", "iptables-chain", "path", "tree"}
	if !slices.Equal(checks, want) {
		t.Errorf("checks = %v, want %v\nfindings: %v", checks, want, got)
	}
	if !slices.Contains(got, Finding{"iptables-chain", "iptables/filter/KUBE-FIREWALL"}) {
		t.Error("the kubelet rule count was not judged")
	}
	if slices.Contains(got, Finding{"netns", "site-blue"}) {
		t.Error("a foreign network namespace was judged residue")
	}
}
