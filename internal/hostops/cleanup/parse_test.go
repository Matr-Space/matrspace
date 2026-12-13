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
	"errors"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// 下面的样例是 iproute2 6.x 与 iptables 1.8 在一台 Cilium 1.20 节点上的输出形状（地址用文档地址段）。

const sampleLinks = `[{"ifindex":1,"ifname":"lo","flags":["LOOPBACK","UP","LOWER_UP"],"mtu":65536,"qdisc":"noqueue","operstate":"UNKNOWN","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"loopback","address":"00:00:00:00:00:00","broadcast":"00:00:00:00:00:00"},
{"ifindex":2,"ifname":"enp1s0","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],"mtu":1500,"qdisc":"fq_codel","operstate":"UP","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"ether","address":"52:54:00:12:34:56","broadcast":"ff:ff:ff:ff:ff:ff","xdp":{"mode":4,"attached":[{"mode":1,"prog":{"id":10,"name":"site_fw","tag":"0123456789abcdef","jited":1}},{"mode":2,"prog":{"id":11,"name":"cil_xdp_entry","tag":"fedcba9876543210","jited":1}}]}},
{"ifindex":3,"link_index":4,"ifname":"cilium_net","flags":["BROADCAST","MULTICAST","NOARP","UP","LOWER_UP"],"mtu":1500,"qdisc":"noqueue","operstate":"UP","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"ether","address":"9a:00:00:00:00:01","broadcast":"ff:ff:ff:ff:ff:ff"},
{"ifindex":4,"link_index":3,"ifname":"cilium_host","flags":["BROADCAST","MULTICAST","NOARP","UP","LOWER_UP"],"mtu":1500,"qdisc":"noqueue","operstate":"UP","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"ether","address":"9a:00:00:00:00:02","broadcast":"ff:ff:ff:ff:ff:ff","xdp":{"mode":2,"prog":{"id":321,"name":"cil_xdp_entry","tag":"a1b2c3d4e5f60718","jited":1}}},
{"ifindex":7,"link_index":6,"ifname":"lxc_health","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],"mtu":1500,"qdisc":"noqueue","operstate":"UP","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"ether","address":"9a:00:00:00:00:03","broadcast":"ff:ff:ff:ff:ff:ff","link_netnsid":0},
{"ifindex":8,"ifname":"eth9","flags":["BROADCAST"],"mtu":1500,"xdp":{"mode":3}}]`

func TestParseLinks(t *testing.T) {
	links, err := ParseLinks([]byte(sampleLinks))
	if err != nil {
		t.Fatal(err)
	}
	want := []Link{
		{Name: "lo"},
		{Name: "enp1s0", XDP: []XDPAttachment{{Mode: xdpAttachedDrv, Name: "site_fw"}, {Mode: xdpAttachedSKB, Name: "cil_xdp_entry"}}},
		{Name: "cilium_net"},
		{Name: "cilium_host", XDP: []XDPAttachment{{Mode: xdpAttachedSKB, Name: "cil_xdp_entry"}}},
		{Name: "lxc_health"},
		// 读不到程序名（权限、程序已卸）：记下但名字为空，不会匹配任何模式。
		{Name: "eth9", XDP: []XDPAttachment{{Mode: xdpAttachedHW}}},
	}
	if !reflect.DeepEqual(links, want) {
		t.Errorf("ParseLinks = %+v", links)
	}
	if matchAny([]string{"cil_*"}, links[5].XDP[0].Name) {
		t.Error("an unnamed XDP program matched")
	}
}

func TestParseTCAndQdisc(t *testing.T) {
	devs, err := ParseClsactDevices([]byte(`[{"kind":"noqueue","handle":"0:","dev":"lo","root":true,"refcnt":2,"options":{}},
{"kind":"fq_codel","handle":"0:","dev":"enp1s0","root":true,"refcnt":2,"options":{"limit":10240}},
{"kind":"clsact","handle":"ffff:","dev":"enp1s0","parent":"ffff:fff1","options":{}},
{"kind":"ingress","handle":"ffff:","dev":"eth1","parent":"ffff:fff1","options":{}}]`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(devs, map[string][]string{"enp1s0": {"ingress", "egress"}, "eth1": {"ingress"}}) {
		t.Errorf("ParseClsactDevices = %v", devs)
	}
	fs, err := ParseTCFilters([]byte(`[{"protocol":"all","pref":1,"kind":"bpf","chain":0},
{"protocol":"all","pref":1,"kind":"bpf","chain":0,"options":{"handle":"0x1","bpf_name":"cil_from_netdev-enp1s0","direct-action":true,"not_in_hw":true,"prog":{"id":412,"name":"cil_from_netdev","tag":"1b2c3d4e5f607182","jited":1}}},
{"protocol":"ip","pref":49152,"kind":"u32","chain":0,"options":{"handle":"800::800","fh":"800::800"}},
{"protocol":"ip","pref":49153,"kind":"bpf","chain":2,"options":{"handle":"0x2a","bpf_name":"site.o:[classifier]","prog":{"id":9,"name":"site_cls"}}}]`), "enp1s0", "ingress")
	if err != nil {
		t.Fatal(err)
	}
	want := []TCFilter{
		{Dev: "enp1s0", Direction: "ingress", Protocol: "all", Pref: 1, Handle: "0x1", BPFName: "cil_from_netdev-enp1s0", ProgName: "cil_from_netdev"},
		{Dev: "enp1s0", Direction: "ingress", Protocol: "ip", Pref: 49153, Chain: 2, Handle: "0x2a", BPFName: "site.o:[classifier]", ProgName: "site_cls"},
	}
	if !reflect.DeepEqual(fs, want) {
		t.Errorf("ParseTCFilters = %+v", fs)
	}
	if !fs[0].Matches([]string{"cil_*"}) || fs[1].Matches([]string{"cil_*", "cilium*"}) {
		t.Error("filter name matching is wrong")
	}
	for _, bad := range []string{
		`[{"protocol":"all","pref":1,"kind":"bpf","options":{"handle":"1; rm -rf /"}}]`,
		`[{"protocol":"all","pref":0,"kind":"bpf","options":{"handle":"0x1"}}]`,
		`[{"pref":1,"kind":"bpf","options":{"handle":"0x1"}}]`,
		`[{"protocol":"--help","pref":1,"kind":"bpf","options":{"handle":"0x1"}}]`,
		`{"protocol":"all"}`,
	} {
		if _, err := ParseTCFilters([]byte(bad), "x", "ingress"); err == nil {
			t.Errorf("ParseTCFilters(%s) accepted", bad)
		}
	}
}

func TestParseRulesRoutesAddrsNetns(t *testing.T) {
	rules, err := ParseRules([]byte(`[{"priority":0,"src":"all","table":"local"},{"priority":9,"src":"all","fwmark":"0x200","fwmask":"0xf00","table":"2004"},{"priority":10,"src":"all","fwmark":"0xa00","fwmask":"0xf00","table":"2005"},{"priority":32766,"src":"all","table":"main"},{"priority":32767,"src":"all","table":"default"}]`), "-4")
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 5 || rules[1] != (Rule{Family: "-4", Priority: 9, Table: "2004"}) {
		t.Errorf("ParseRules = %+v", rules)
	}
	if _, err := ParseRules([]byte(`[{"src":"all","table":"main"}]`), "-4"); err == nil {
		t.Error("a rule without priority was accepted")
	}

	n, err := ParseRouteCount([]byte(`[{"type":"local","dst":"default","dev":"lo","scope":"host","flags":[]},{"dst":"10.0.0.0/24","dev":"cilium_host","flags":[]}]`))
	if err != nil || n != 2 {
		t.Errorf("ParseRouteCount = %d, %v", n, err)
	}
	if n, err := ParseRouteCount(nil); err != nil || n != 0 {
		t.Errorf("ParseRouteCount(empty) = %d, %v", n, err)
	}

	addrs, err := ParseAddresses([]byte(`[{"ifindex":2,"ifname":"enp1s0","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],"mtu":1500,"addr_info":[{"family":"inet","local":"192.0.2.11","prefixlen":24,"broadcast":"192.0.2.255","scope":"global","dynamic":true,"label":"enp1s0","valid_life_time":86000,"preferred_life_time":86000},{"family":"inet","local":"192.0.2.5","prefixlen":32,"scope":"global","label":"enp1s0","valid_life_time":4294967295,"preferred_life_time":4294967295}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(addrs, []Address{{Link: "enp1s0", Prefix: netip.MustParsePrefix("192.0.2.11/24")}, {Link: "enp1s0", Prefix: netip.MustParsePrefix("192.0.2.5/32")}}) {
		t.Errorf("ParseAddresses = %v", addrs)
	}
	for _, bad := range []string{`[{"ifname":"x","addr_info":[{"local":"not-an-ip","prefixlen":24}]}]`, `[{"ifname":"x","addr_info":[{"local":"192.0.2.1","prefixlen":40}]}]`} {
		if _, err := ParseAddresses([]byte(bad)); err == nil {
			t.Errorf("ParseAddresses(%s) accepted", bad)
		}
	}

	ns, err := ParseNetNamespaces([]byte(`[{"name":"cni-6f1c2a1e-0000-4000-8000-000000000001","id":0},{"name":"cilium-health"}]`))
	if err != nil || !slices.Equal(ns, []string{"cni-6f1c2a1e-0000-4000-8000-000000000001", "cilium-health"}) {
		t.Errorf("ParseNetNamespaces = %v, %v", ns, err)
	}
	if ns, err := ParseNetNamespaces([]byte("\n")); err != nil || len(ns) != 0 {
		t.Errorf("ParseNetNamespaces(empty) = %v, %v", ns, err)
	}
	if _, err := ParseLinks([]byte(`[{"ifindex":1}]`)); err == nil {
		t.Error("an interface without a name was accepted")
	}
}

const sampleIPTablesSave = `# Generated by iptables-save v1.8.10 (nf_tables) on Sat Dec 12 10:00:00 2026
*mangle
:PREROUTING ACCEPT [0:0]
:INPUT ACCEPT [0:0]
:FORWARD ACCEPT [0:0]
:OUTPUT ACCEPT [0:0]
:POSTROUTING ACCEPT [0:0]
:CILIUM_POST_mangle - [0:0]
:CILIUM_PRE_mangle - [0:0]
:KUBE-KUBELET-CANARY - [0:0]
-A PREROUTING -m comment --comment "cilium-feeder: CILIUM_PRE_mangle" -j CILIUM_PRE_mangle
-A POSTROUTING -m comment --comment "cilium-feeder: CILIUM_POST_mangle" -j CILIUM_POST_mangle
-A CILIUM_PRE_mangle ! -o lo -m socket --transparent -m mark ! --mark 0xa00/0xf00 -m mark ! --mark 0x800/0xf00 -m comment --comment "cilium: any->pod redirect proxied traffic to host proxy" -j MARK --set-xmark 0x200/0xffffffff
COMMIT
# Completed on Sat Dec 12 10:00:00 2026
# Warning: iptables-legacy tables present, use iptables-legacy-save to see them
*filter
:INPUT ACCEPT [120:9000]
:FORWARD DROP [0:0]
:OUTPUT ACCEPT [118:8800]
:CILIUM_FORWARD - [0:0]
:CILIUM_INPUT - [0:0]
:CILIUM_OUTPUT - [0:0]
:KUBE-FIREWALL - [0:0]
:SITE-SSH - [0:0]
-A INPUT -m comment --comment "cilium-feeder: CILIUM_INPUT" -j CILIUM_INPUT
-A INPUT -j KUBE-FIREWALL
-A INPUT -p tcp -m tcp --dport 22 -j SITE-SSH
-A INPUT -m comment --comment "a \"quoted\" -j CILIUM_INPUT note" -j ACCEPT
-A FORWARD -m comment --comment "cilium-feeder: CILIUM_FORWARD" -j CILIUM_FORWARD
-A OUTPUT -m comment --comment "cilium-feeder: CILIUM_OUTPUT" -j CILIUM_OUTPUT
-A OUTPUT -j KUBE-FIREWALL
-A CILIUM_FORWARD -o cilium_host -m comment --comment "cilium: any->cluster on cilium_host forward accept" -j ACCEPT
-A CILIUM_INPUT -m mark --mark 0x200/0xf00 -m comment --comment "cilium: ACCEPT for proxy traffic" -j ACCEPT
-A CILIUM_OUTPUT -m mark --mark 0xa00/0xe00 -m comment --comment "cilium: ACCEPT for proxy traffic" -j ACCEPT
-A KUBE-FIREWALL ! -s 127.0.0.0/8 -d 127.0.0.0/8 -m comment --comment "block incoming localnet connections" -m conntrack ! --ctstate RELATED,ESTABLISHED,DNAT -j DROP
-A SITE-SSH -s 192.0.2.0/24 -g CILIUM_INPUT
COMMIT
`

func TestParseIPTablesSaveAndChainDeletion(t *testing.T) {
	tables, err := ParseIPTablesSave([]byte(sampleIPTablesSave))
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 2 || tables[0].Name != "mangle" || tables[1].Name != "filter" {
		t.Fatalf("tables = %+v", tables)
	}
	patterns := []string{"CILIUM_*", "KUBE-FIREWALL", "KUBE-KUBELET-CANARY"}
	script, chains := chainDeletion(tables[1], patterns)
	want := `*filter
-D INPUT -m comment --comment "cilium-feeder: CILIUM_INPUT" -j CILIUM_INPUT
-D INPUT -j KUBE-FIREWALL
-D FORWARD -m comment --comment "cilium-feeder: CILIUM_FORWARD" -j CILIUM_FORWARD
-D OUTPUT -m comment --comment "cilium-feeder: CILIUM_OUTPUT" -j CILIUM_OUTPUT
-D OUTPUT -j KUBE-FIREWALL
-D SITE-SSH -s 192.0.2.0/24 -g CILIUM_INPUT
-F CILIUM_FORWARD
-F CILIUM_INPUT
-F CILIUM_OUTPUT
-F KUBE-FIREWALL
-X CILIUM_FORWARD
-X CILIUM_INPUT
-X CILIUM_OUTPUT
-X KUBE-FIREWALL
COMMIT
`
	if script != want {
		t.Errorf("chainDeletion =\n%s\nwant\n%s", script, want)
	}
	if !slices.Equal(chains, []string{"CILIUM_FORWARD", "CILIUM_INPUT", "CILIUM_OUTPUT", "KUBE-FIREWALL"}) {
		t.Errorf("chains = %v", chains)
	}
	// 引号里的 “-j CILIUM_INPUT” 是注释，不是跳转：那条规则（-j ACCEPT）留下。
	if strings.Contains(script, "quoted") {
		t.Error("a rule whose comment mentions a chain was deleted")
	}
	// 内置链即使名字匹配也不动；没有匹配的表什么也不输出。
	if s, c := chainDeletion(tables[1], []string{"INPUT", "FORWARD", "OUTPUT", "SITE-*X"}); s != "" || c != nil {
		t.Errorf("chainDeletion(built-ins) = %q, %v", s, c)
	}
	mangle, _ := chainDeletion(tables[0], patterns)
	if !strings.Contains(mangle, "-X KUBE-KUBELET-CANARY\n") || !strings.Contains(mangle, "-D PREROUTING -m comment") {
		t.Errorf("mangle deletion = %s", mangle)
	}
}

func TestParseIPTablesSaveRejects(t *testing.T) {
	for name, in := range map[string]string{
		"rule outside a table":     "-A INPUT -j ACCEPT\n",
		"undeclared chain":         "*filter\n:INPUT ACCEPT [0:0]\n-A CILIUM_X -j ACCEPT\nCOMMIT\n",
		"missing COMMIT":           "*filter\n:INPUT ACCEPT [0:0]\n",
		"nested table":             "*filter\n*nat\nCOMMIT\n",
		"unknown line":             "*filter\nflush ruleset\nCOMMIT\n",
		"unterminated quote":       "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m comment --comment \"x -j ACCEPT\nCOMMIT\n",
		"COMMIT outside a table":   "COMMIT\n",
		"bad chain declaration":    "*filter\n:INPUT\nCOMMIT\n",
		"bad table name":           "*Filter Table\nCOMMIT\n",
		"chain name with wildcard": "*filter\n:CILIUM_* - [0:0]\nCOMMIT\n",
	} {
		if _, err := ParseIPTablesSave([]byte(in)); !errors.Is(err, errIPTablesSave) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if tables, err := ParseIPTablesSave(nil); err != nil || tables != nil {
		t.Errorf("empty output: %v, %v", tables, err)
	}
}

func TestTokenizeRule(t *testing.T) {
	for in, want := range map[string][]string{
		`INPUT -j ACCEPT`:                         {"INPUT", "-j", "ACCEPT"},
		`INPUT -m comment --comment "a b" -j X`:   {"INPUT", "-m", "comment", "--comment", "a b", "-j", "X"},
		`INPUT --comment "say \"hi\" \\ ok" -g Y`: {"INPUT", "--comment", `say "hi" \ ok`, "-g", "Y"},
		`INPUT  -s 192.0.2.0/24	-j  DROP`:         {"INPUT", "-s", "192.0.2.0/24", "-j", "DROP"},
		`INPUT --comment "" -j ACCEPT`:            {"INPUT", "--comment", "", "-j", "ACCEPT"},
	} {
		got, err := tokenizeRule(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("tokenizeRule(%q) = %q, %v", in, got, err)
		}
	}
	if ruleTarget([]string{"-m", "comment", "--comment", "-j CILIUM_X", "-j", "ACCEPT"}) != "ACCEPT" {
		t.Error("ruleTarget read a comment")
	}
}

const sampleMountInfo = `22 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw
25 22 0:22 / /sys rw,nosuid,nodev,noexec,relatime shared:7 - sysfs sysfs rw
30 25 0:26 / /sys/fs/bpf rw,nosuid,nodev,noexec,relatime shared:12 - bpf bpf rw,mode=700
98 26 0:29 / /run/cilium/cgroupv2 rw,relatime shared:200 - cgroup2 none rw
99 98 0:29 / /run/cilium/cgroupv2 rw,relatime shared:201 - cgroup2 none rw
512 22 253:16 /pv-a /var/lib/kubelet/pods/u/volumes/kubernetes.io~local-volume/pv\040a rw,relatime - xfs /dev/vdb rw
600 22 0:4 net:[4026532481] /run/netns/cni-1 rw shared:300 - nsfs nsfs rw
`

func TestParseMountInfo(t *testing.T) {
	ms, err := ParseMountInfo([]byte(sampleMountInfo))
	if err != nil {
		t.Fatal(err)
	}
	var points []string
	for _, m := range ms {
		points = append(points, m.Point+"|"+m.FSType)
	}
	want := []string{"/|ext4", "/sys|sysfs", "/sys/fs/bpf|bpf", "/run/cilium/cgroupv2|cgroup2", "/run/cilium/cgroupv2|cgroup2",
		"/var/lib/kubelet/pods/u/volumes/kubernetes.io~local-volume/pv a|xfs", "/run/netns/cni-1|nsfs"}
	if !slices.Equal(points, want) {
		t.Errorf("points = %q", points)
	}
	below, root := mountsUnder(ms, "/run/cilium")
	if root || !slices.Equal(below, []string{"/run/cilium/cgroupv2"}) {
		t.Errorf("mountsUnder(/run/cilium) = %v, %v", below, root)
	}
	if _, root := mountsUnder(ms, "/sys/fs/bpf"); !root {
		t.Error("/sys/fs/bpf is a mount point")
	}
	for _, bad := range []string{
		"22 1 252:1 / / rw,relatime shared:1 ext4 /dev/vda1 rw\n", // 没有分隔符
		"x 1 252:1 / / rw - ext4 /dev/vda1 rw\n",
		"22 1 252:1 / relative rw - ext4 /dev/vda1 rw\n",
		"22 1 252:1 / /a\\04 rw - ext4 /dev/vda1 rw\n",
		"22 1 252:1 / /a\\999 rw - ext4 /dev/vda1 rw\n",
		"22 1 252:1 / / rw -\n",
	} {
		if _, err := ParseMountInfo([]byte(bad)); err == nil {
			t.Errorf("ParseMountInfo(%q) accepted", bad)
		}
	}
}

func TestOSMounterReadsMountInfoUnderRoot(t *testing.T) {
	h := newFakeHost(t)
	h.write("/proc/self/mountinfo", sampleMountInfo)
	ms, err := OSMounter{Root: h.root}.Mounts()
	if err != nil || len(ms) != 7 {
		t.Fatalf("Mounts = %v, %v", ms, err)
	}
	if _, err := (OSMounter{Root: filepath.Join(h.root, "missing")}).Mounts(); err == nil {
		t.Error("a missing mount table was accepted")
	}
	if err := (OSMounter{Root: h.root}).Unmount("relative/path", false); err == nil {
		t.Error("Unmount accepted a relative path")
	}
}

func FuzzParseMountInfo(f *testing.F) {
	f.Add([]byte(sampleMountInfo))
	f.Add([]byte("1 1 0:1 / /a\\040b rw - tmpfs t rw\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		ms, err := ParseMountInfo(data)
		if err != nil {
			return
		}
		for _, m := range ms {
			if !filepath.IsAbs(m.Point) || filepath.Clean(m.Point) != m.Point {
				t.Fatalf("mount point %q is not a clean absolute path", m.Point)
			}
		}
	})
}

// FuzzParseIPTablesSave：解析任意输入不 panic；解析成功时，删除脚本只含 *表、-D、带链名的 -F/-X、
// COMMIT，-F/-X 只指向匹配的用户链，-D 只删别的链里跳到它们的规则。
func FuzzParseIPTablesSave(f *testing.F) {
	f.Add([]byte(sampleIPTablesSave), "CILIUM_*")
	f.Add([]byte("*nat\n:POSTROUTING ACCEPT [0:0]\n:X - [0:0]\n-A POSTROUTING -j X\nCOMMIT\n"), "X")
	f.Fuzz(func(t *testing.T, data []byte, pattern string) {
		tables, err := ParseIPTablesSave(data)
		if err != nil {
			return
		}
		for _, tb := range tables {
			script, chains := chainDeletion(tb, []string{pattern})
			for _, c := range chains {
				i := slices.IndexFunc(tb.Chains, func(ch iptChain) bool { return ch.Name == c })
				if i < 0 || tb.Chains[i].Builtin || !matchName(pattern, c) {
					t.Fatalf("chain %q deleted from %s", c, tb.Name)
				}
			}
			if script == "" {
				continue
			}
			for _, line := range strings.Split(strings.TrimSuffix(script, "\n"), "\n") {
				f := strings.Fields(line)
				switch {
				case line == "*"+tb.Name || line == "COMMIT":
				case len(f) == 2 && (f[0] == "-F" || f[0] == "-X"):
					if !slices.Contains(chains, f[1]) {
						t.Fatalf("%s of a chain not deleted: %q", f[0], line)
					}
				case strings.HasPrefix(line, "-D "):
					toks, err := tokenizeRule(strings.TrimPrefix(line, "-D "))
					if err != nil || slices.Contains(chains, toks[0]) || !slices.Contains(chains, ruleTarget(toks[1:])) {
						t.Fatalf("unexpected deletion %q", line)
					}
				default:
					t.Fatalf("unexpected script line %q", line)
				}
			}
		}
	})
}

// FuzzParseNetJSON：iproute2 的 JSON 解析不 panic；解析出的 tc 过滤器句柄与优先级都可以安全地作为
// tc filter del 的参数。
func FuzzParseNetJSON(f *testing.F) {
	f.Add([]byte(sampleLinks))
	f.Add([]byte(`[{"protocol":"all","pref":1,"kind":"bpf","options":{"handle":"0x1","bpf_name":"cil_from_netdev-eth0"}}]`))
	f.Add([]byte(`[{"ifname":"eth0","addr_info":[{"local":"192.0.2.1","prefixlen":24}]}]`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseLinks(data)
		_, _ = ParseNetNamespaces(data)
		_, _ = ParseRules(data, "-4")
		_, _ = ParseRouteCount(data)
		_, _ = ParseAddresses(data)
		_, _ = ParseClsactDevices(data)
		fs, err := ParseTCFilters(data, "eth0", "ingress")
		if err != nil {
			return
		}
		for _, f := range fs {
			if f.Pref <= 0 || !handleRE(f.Handle) || !protocolRE.MatchString(f.Protocol) {
				t.Fatalf("unsafe filter %+v", f)
			}
		}
	})
}
