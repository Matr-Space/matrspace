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

package cilium

import (
	"bufio"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/hostops/cni"
)

// TestVersionMatchesTuple 让版本元组的 Cilium 升级在这里失败，直到有人按新版本的文档重核本包的清单。
func TestVersionMatchesTuple(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "..", "..", "hack", "release", "versions.env"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var tuple string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "CILIUM_VERSION="); ok {
			tuple = v
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if tuple != Version {
		t.Fatalf("版本元组的 CILIUM_VERSION 是 %q，适配器核对的是 %q：按新版本的系统要求、kube-proxy 替代文档与 chart 默认值"+
			"重核 KernelConfig、Ports、CleanupNames 后再改 Version", tuple, Version)
	}
}

func TestValidate(t *testing.T) {
	if err := cni.Validate(New()); err != nil {
		t.Fatal(err)
	}
}

// TestPinnedValues 钉住 RFC 0004 §10 与附录 A 第 30 条的清单（lc §9.8 “a unit test pins them”）。改这里的期望值
// 要有出处：新版本的 Cilium 文档或 chart，或者产品配置的开关变了。
func TestPinnedValues(t *testing.T) {
	a := New()
	if a.Name() != "cilium" || a.KernelMin() != "5.10" {
		t.Fatalf("名字或内核下限变了：%s %s", a.Name(), a.KernelMin())
	}

	wantGroups := map[string]struct {
		severity cni.Severity
		options  []string
	}{
		"base": {cni.SeverityRequired, []string{"CONFIG_BPF", "CONFIG_BPF_EVENTS", "CONFIG_BPF_SYSCALL", "CONFIG_NET_CLS_BPF",
			"CONFIG_BPF_JIT", "CONFIG_NET_CLS_ACT", "CONFIG_NET_SCH_INGRESS", "CONFIG_DEBUG_INFO_BTF", "CONFIG_CRYPTO_SHA1",
			"CONFIG_CGROUPS", "CONFIG_CGROUP_BPF", "CONFIG_PERF_EVENTS", "CONFIG_SCHEDSTATS"}},
		"iptables-masquerade": {cni.SeverityRequired, []string{"CONFIG_NETFILTER_XT_SET", "CONFIG_IP_SET", "CONFIG_IP_SET_HASH_IP",
			"CONFIG_NETFILTER_XT_MATCH_COMMENT"}},
		"tunnel-routing": {cni.SeverityRequired, []string{"CONFIG_VXLAN", "CONFIG_GENEVE", "CONFIG_FIB_RULES"}},
		"l7-fqdn-policy": {cni.SeverityRequired, []string{"CONFIG_NETFILTER_XT_TARGET_TPROXY", "CONFIG_NETFILTER_XT_TARGET_MARK",
			"CONFIG_NETFILTER_XT_TARGET_CT", "CONFIG_NETFILTER_XT_MATCH_MARK", "CONFIG_NETFILTER_XT_MATCH_SOCKET"}},
		"socket-lb-destroy": {cni.SeverityWarn, []string{"CONFIG_INET_DIAG", "CONFIG_INET_UDP_DIAG", "CONFIG_INET_DIAG_DESTROY"}},
	}
	groups := a.KernelConfig()
	if len(groups) != len(wantGroups) {
		t.Fatalf("内核配置分组数 %d，期望 %d", len(groups), len(wantGroups))
	}
	for _, g := range groups {
		want, ok := wantGroups[g.Name]
		if !ok {
			t.Fatalf("多出分组 %q", g.Name)
		}
		var got []string
		for _, o := range g.Options {
			got = append(got, o.Name)
		}
		if g.Severity != want.severity || !slices.Equal(got, want.options) {
			t.Errorf("分组 %s：得到 %s %v，期望 %s %v", g.Name, g.Severity, got, want.severity, want.options)
		}
	}

	if len(a.Sysctls()) != 0 {
		t.Errorf("Sysctls 应为空（Cilium 运行时自己写 sysctl；RFC 0004 §10 该行待核对），得到 %v", a.Sysctls())
	}
	var ports []string
	for _, p := range a.Ports() {
		ports = append(ports, p.String())
		if !p.InterNode {
			t.Errorf("%s 应是节点之间的端口", p)
		}
	}
	if !slices.Equal(ports, []string{"8472/udp", "4240/tcp"}) {
		t.Errorf("端口 %v，期望 [8472/udp 4240/tcp]（Hubble 关着，不含 4244/tcp）", ports)
	}
	if !a.Ports()[0].Required || a.Ports()[1].Required {
		t.Error("VXLAN 必须通，cilium-health 只是推荐")
	}
	if !slices.Equal(a.NMUnmanaged(), []string{"interface-name:cilium_*", "interface-name:lxc*"}) {
		t.Errorf("NetworkManager 不受管接口 %v", a.NMUnmanaged())
	}
	if a.HostBinaries() != nil {
		t.Errorf("Cilium 不要求宿主二进制，得到 %v", a.HostBinaries())
	}

	want := cni.CleanupSpec{
		Links:                 []string{"cilium_*", "lxc*"},
		NetNamespaces:         []string{"cilium-*"},
		TCFilters:             []string{"cil_*", "cilium*"},
		XDPPrograms:           []string{"cil_*"},
		BPFPins:               []string{"/sys/fs/bpf/tc/globals/cilium_*"},
		BPFDirs:               []string{"/sys/fs/bpf/cilium"},
		Mounts:                []string{"/run/cilium/cgroupv2"},
		IPRulePrefs:           []int{9, 10},
		RouteTables:           []int{2004, 2005},
		IPTablesChainPrefixes: []string{"CILIUM_"},
		Dirs:                  []string{"/var/run/cilium", "/var/lib/cilium"},
		Files:                 []string{"/opt/cni/bin/cilium-cni", "/etc/sysctl.d/99-zzz-override_cilium.conf"},
		CNIConfigs:            []string{"/etc/cni/net.d/05-cilium.conflist", "/etc/cni/net.d/*.cilium_bak"},
	}
	if got := a.CleanupNames(); !reflect.DeepEqual(got, want) {
		t.Errorf("清理名单变了：\n得到 %+v\n期望 %+v", got, want)
	}
}

// TestModulesForTristateOptions：可作为模块的项都带模块名，修复与预检才能 modprobe 与查 /proc/modules。
func TestModulesForTristateOptions(t *testing.T) {
	bools := map[string]bool{
		"CONFIG_BPF": true, "CONFIG_BPF_EVENTS": true, "CONFIG_BPF_SYSCALL": true, "CONFIG_BPF_JIT": true,
		"CONFIG_NET_CLS_ACT": true, "CONFIG_DEBUG_INFO_BTF": true, "CONFIG_CGROUPS": true, "CONFIG_CGROUP_BPF": true,
		"CONFIG_PERF_EVENTS": true, "CONFIG_SCHEDSTATS": true, "CONFIG_FIB_RULES": true, "CONFIG_INET_DIAG_DESTROY": true,
	}
	for _, g := range New().KernelConfig() {
		for _, o := range g.Options {
			if bools[o.Name] != (o.Module == "") {
				t.Errorf("%s：模块名 %q 与它是否只能编入（%v）不符", o.Name, o.Module, bools[o.Name])
			}
		}
	}
}
