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

package cni

import (
	"reflect"
	"strings"
	"testing"
)

// fake 是一个可改的适配器，用来逐项喂给 Validate 坏值。
type fake struct {
	name, version, kernelMin string
	groups                   []ConfigGroup
	sysctls                  map[string]string
	ports                    []Port
	nm                       []string
	cleanup                  CleanupSpec
	bins                     []string
}

func (f fake) Name() string                { return f.name }
func (f fake) Version() string             { return f.version }
func (f fake) KernelMin() string           { return f.kernelMin }
func (f fake) KernelConfig() []ConfigGroup { return f.groups }
func (f fake) Sysctls() map[string]string  { return f.sysctls }
func (f fake) Ports() []Port               { return f.ports }
func (f fake) NMUnmanaged() []string       { return f.nm }
func (f fake) CleanupNames() CleanupSpec   { return f.cleanup }
func (f fake) HostBinaries() []string      { return f.bins }

func good() fake {
	return fake{
		name: "x", version: "1.0.0", kernelMin: "5.10",
		groups:  []ConfigGroup{{Name: "base", Severity: SeverityRequired, Options: []KernelOption{{Name: "CONFIG_BPF"}, {Name: "CONFIG_VXLAN", Module: "vxlan"}}}},
		sysctls: map[string]string{"net.ipv4.conf.all.rp_filter": "0"},
		ports:   []Port{{Number: 8472, Protocol: UDP, InterNode: true, Required: true}},
		nm:      []string{"interface-name:x_*"},
		cleanup: CleanupSpec{
			Links: []string{"x_*"}, NetNamespaces: []string{"x-*"}, TCFilters: []string{"x_*"}, XDPPrograms: []string{"x_*"},
			BPFPins: []string{"/sys/fs/bpf/tc/globals/x_*"}, BPFDirs: []string{"/sys/fs/bpf/x"}, Mounts: []string{"/run/x/cgroupv2"}, IPRulePrefs: []int{9}, RouteTables: []int{2004},
			IPTablesChainPrefixes: []string{"X_"}, Dirs: []string{"/var/lib/x"}, Files: []string{"/opt/cni/bin/x"},
			CNIConfigs: []string{"/etc/cni/net.d/05-x.conflist", "/etc/cni/net.d/*.x_bak"},
		},
	}
}

func TestValidate(t *testing.T) {
	if err := Validate(good()); err != nil {
		t.Fatalf("合法的适配器被拒：%v", err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*fake)
		want   string
	}{
		{"空名字", func(f *fake) { f.name = "" }, "empty name"},
		{"内核下限不是版本", func(f *fake) { f.kernelMin = "5.10-rc1" }, "kernel minimum"},
		{"空分组", func(f *fake) { f.groups = []ConfigGroup{{Name: "base", Severity: SeverityRequired}} }, "is empty"},
		{"未知处置", func(f *fake) { f.groups[0].Severity = "Fatal" }, "severity"},
		{"不是 CONFIG_ 名", func(f *fake) { f.groups[0].Options[0].Name = "BPF" }, "not a CONFIG_ name"},
		{"重复配置项", func(f *fake) { f.groups[0].Options[1].Name = "CONFIG_BPF" }, "listed twice"},
		{"模块名带路径", func(f *fake) { f.groups[0].Options[1].Module = "../vxlan" }, "module name"},
		{"sysctl 空值", func(f *fake) { f.sysctls = map[string]string{"net.x": ""} }, "sysctl"},
		{"端口越界", func(f *fake) { f.ports[0].Number = 70000 }, "port"},
		{"未知协议", func(f *fake) { f.ports[0].Protocol = "sctp" }, "port"},
		{"NM 规格不是接口名", func(f *fake) { f.nm = []string{"mac:00:11"} }, "NetworkManager"},
		{"接口名是全部", func(f *fake) { f.cleanup.Links = []string{"*"} }, "cleanup name"},
		{"命名空间带斜杠", func(f *fake) { f.cleanup.NetNamespaces = []string{"../x"} }, "cleanup name"},
		{"根目录", func(f *fake) { f.cleanup.Dirs = []string{"/"} }, "cleanup path"},
		{"系统目录本身", func(f *fake) { f.cleanup.Dirs = []string{"/var"} }, "too broad"},
		{"目录下全部", func(f *fake) { f.cleanup.CNIConfigs = []string{"/etc/cni/net.d/*"} }, "too broad"},
		{"相对路径", func(f *fake) { f.cleanup.Files = []string{"opt/cni/bin/x"} }, "cleanup path"},
		{"上级目录", func(f *fake) { f.cleanup.Files = []string{"/opt/cni/../../etc"} }, "cleanup path"},
		{"路由表号", func(f *fake) { f.cleanup.RouteTables = []int{0} }, "rule or table"},
		{"目录带模式", func(f *fake) { f.cleanup.Dirs = []string{"/var/lib/x*"} }, "exact path"},
		{"bpffs 目录带模式", func(f *fake) { f.cleanup.BPFDirs = []string{"/sys/fs/bpf/x*"} }, "exact path"},
		{"BPF 目录不在 bpffs", func(f *fake) { f.cleanup.BPFDirs = []string{"/var/lib/x"} }, "not under /sys/fs/bpf"},
		{"BPF 对象不在 bpffs", func(f *fake) { f.cleanup.BPFPins = []string{"/run/x/x_*"} }, "not under /sys/fs/bpf"},
		{"宿主二进制带路径", func(f *fake) { f.bins = []string{"/usr/bin/x"} }, "host binary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := good()
			f.groups = []ConfigGroup{{Name: "base", Severity: SeverityRequired, Options: []KernelOption{{Name: "CONFIG_BPF"}, {Name: "CONFIG_VXLAN", Module: "vxlan"}}}}
			f.ports = []Port{{Number: 8472, Protocol: UDP, InterNode: true, Required: true}}
			tc.mutate(&f)
			err := Validate(f)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("得到 %v，期望含 %q 的错误", err, tc.want)
			}
		})
	}
}

func TestPatterns(t *testing.T) {
	got := good().cleanup.Patterns()
	want := []Pattern{
		{KindNetIface, "x_*"},
		{KindMount, "/var/run/netns/x-*"},
		{KindNetRule, "tc-filter:x_*"},
		{KindNetRule, "xdp-program:x_*"},
		{KindFile, "/sys/fs/bpf/tc/globals/x_*"},
		{KindDir, "/sys/fs/bpf/x"},
		{KindMount, "/run/x/cgroupv2"},
		{KindNetRule, "ip-rule-pref:9"},
		{KindNetRule, "route-table:2004"},
		{KindNetRule, "iptables-chain:X_*"},
		{KindDir, "/var/lib/x"},
		{KindFile, "/opt/cni/bin/x"},
		{KindFile, "/etc/cni/net.d/05-x.conflist"},
		{KindFile, "/etc/cni/net.d/*.x_bak"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("得到 %v\n期望 %v", got, want)
	}
}
