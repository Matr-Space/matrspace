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

package preflight

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

type checkCase struct {
	name   string
	id     string
	prof   Profile
	mutate func(f *fixture)
	status Status
	code   string
	// contains 是原因里必须出现的片段（可选）。
	contains string
}

func runCases(t *testing.T, cases []checkCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.id+"/"+tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.prof != "" {
				f.prof = tc.prof
			}
			if tc.mutate != nil {
				tc.mutate(f)
			}
			r := f.runOneCheck(t, tc.id)
			if r.Status != tc.status || (tc.code != "" && code(r) != tc.code) {
				t.Fatalf("得到 %s %q，期望 %s %s", r.Status, r.Reason, tc.status, tc.code)
			}
			if tc.contains != "" && !strings.Contains(r.Reason, tc.contains) {
				t.Fatalf("原因 %q 里没有 %q", r.Reason, tc.contains)
			}
			if r.Status == StatusFixable && r.Fix != tc.id {
				t.Fatalf("Fixable 的修复编号应等于检查编号：%+v", r)
			}
			if len(r.Reason) > MaxReasonBytes {
				t.Fatalf("原因超长：%d 字节", len(r.Reason))
			}
		})
	}
}

// 常用的改法。
func setOS(id, ver string) func(*fixture) {
	return func(f *fixture) {
		f.fs["etc/os-release"] = file("ID=" + id + "\nVERSION_ID=\"" + ver + "\"\n")
	}
}

func rocky(ver string) func(*fixture) {
	return func(f *fixture) {
		f.fs["etc/os-release"] = file("ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"" + ver + "\"\n")
	}
}

func both(fns ...func(*fixture)) func(*fixture) {
	return func(f *fixture) {
		for _, fn := range fns {
			fn(f)
		}
	}
}

// dataPaths 加挂载（mountinfo 的行）、建目录（各放一个文件）并声明数据目录（D-04）。
func dataPaths(mounts string, files []string, dps ...DataPath) func(*fixture) {
	return func(f *fixture) {
		f.fs["proc/self/mountinfo"] = file(fixtureMounts + mounts)
		for _, p := range files {
			f.fs[p] = file("")
		}
		f.env.Params.DataPaths = dps
	}
}

// addModulesDep 在夹具内核的 modules.dep 末尾加几行。
func addModulesDep(f *fixture, lines string) {
	p := "lib/modules/" + fixtureKernel + "/modules.dep"
	f.fs[p] = file(string(f.fs[p].Data) + lines)
}

func set(name, content string) func(*fixture) {
	return func(f *fixture) { f.fs[name] = file(content) }
}

func del(names ...string) func(*fixture) {
	return func(f *fixture) {
		for _, n := range names {
			delete(f.fs, n)
		}
	}
}

func cmd(c, out string, err error) func(*fixture) {
	return func(f *fixture) { f.run.set(c, out, err) }
}

func TestKernelChecks(t *testing.T) {
	gz := func(s string) string {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = w.Write([]byte(s))
		_ = w.Close()
		return b.String()
	}
	elModuleMissing := both(rocky("9.6"), set("proc/sys/kernel/osrelease", "5.14.0-570.el9.x86_64\n"),
		set("boot/config-5.14.0-570.el9.x86_64", "CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_BPF=y\nCONFIG_BPF_SYSCALL=y\nCONFIG_VXLAN=m\nCONFIG_NET_SCH_INGRESS=m\nCONFIG_INET_DIAG=m\nCONFIG_INET_DIAG_DESTROY=y\n"),
		set("lib/modules/5.14.0-570.el9.x86_64/modules.dep", "kernel/fs/overlayfs/overlay.ko.xz:\nkernel/net/bridge/br_netfilter.ko.xz:\nkernel/drivers/net/vxlan/vxlan.ko.xz:\nkernel/net/ipv4/inet_diag.ko.xz:\n"),
		set("proc/modules", "overlay 1 0 - Live 0\nbr_netfilter 1 0 - Live 0\nvxlan 1 0 - Live 0\ninet_diag 1 0 - Live 0\n"))
	// 只缺 socket-LB 一组（SeverityWarn）的模块：K-04 只告警，K-06 不能因此要求 kernel-modules-extra。
	elOptionalMissing := both(rocky("9.6"), set("proc/sys/kernel/osrelease", "5.14.0-570.el9.x86_64\n"),
		set("boot/config-5.14.0-570.el9.x86_64", "CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_BPF=y\nCONFIG_BPF_SYSCALL=y\nCONFIG_VXLAN=m\nCONFIG_NET_SCH_INGRESS=m\nCONFIG_INET_DIAG=m\nCONFIG_INET_DIAG_DESTROY=y\n"),
		set("lib/modules/5.14.0-570.el9.x86_64/modules.dep", "kernel/fs/overlayfs/overlay.ko.xz:\nkernel/net/bridge/br_netfilter.ko.xz:\nkernel/drivers/net/vxlan/vxlan.ko.xz:\nkernel/net/sched/sch_ingress.ko.xz:\n"),
		set("proc/modules", "overlay 1 0 - Live 0\nbr_netfilter 1 0 - Live 0\nvxlan 1 0 - Live 0\nsch_ingress 1 0 - Live 0\n"))
	runCases(t, []checkCase{
		{name: "cgroup v2", id: "K-01", status: StatusPass, code: "cgroup-v2"},
		{name: "混合模式", id: "K-01", status: StatusReject, code: "cgroup-not-v2", contains: "systemd.unified_cgroup_hierarchy=1",
			mutate: set("proc/self/mountinfo", "22 1 252:1 / / rw - ext4 /dev/vda1 rw\n25 22 0:23 / /sys/fs/cgroup ro - tmpfs tmpfs ro\n26 25 0:24 / /sys/fs/cgroup/unified rw - cgroup2 cgroup2 rw\n27 25 0:25 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory\n")},
		{name: "没有 mountinfo", id: "K-01", status: StatusError, mutate: del("proc/self/mountinfo")},

		{name: "6.8", id: "K-02", status: StatusPass},
		{name: "恰好 5.10", id: "K-02", status: StatusPass, mutate: set("proc/sys/kernel/osrelease", "5.10.0-35-amd64\n")},
		{name: "低于 5.10", id: "K-02", status: StatusReject, code: "kernel-too-old", contains: "5.10",
			mutate: set("proc/sys/kernel/osrelease", "5.4.0-200-generic\n")},
		{name: "CNI 要求更高", id: "K-02", status: StatusReject, contains: "6.10",
			mutate: func(f *fixture) { f.env.Params.CNI.KernelMin = "6.10" }},
		{name: "没有 CNI 时按平台下限", id: "K-02", status: StatusReject, contains: "5.10",
			mutate: both(set("proc/sys/kernel/osrelease", "5.8.0\n"), func(f *fixture) { f.env.Params.CNI = nil })},
		{name: "版本串不合格式", id: "K-02", status: StatusError, mutate: set("proc/sys/kernel/osrelease", "linux\n")},

		{name: "非 EL10", id: "K-03", status: StatusSkipped, code: "not-el10"},
		{name: "EL10 v3", id: "K-03", status: StatusPass, mutate: rocky("10.0")},
		{name: "EL10 只有 v2", id: "K-03", status: StatusReject, code: "cpu-below-x86-64-v3", contains: "avx2",
			mutate: both(rocky("10.0"), set("proc/cpuinfo", "flags\t: fpu sse sse2 ssse3 sse4_1 sse4_2 cx16 lahf_lm popcnt\n"))},
		{name: "EL10 非 x86", id: "K-03", status: StatusSkipped, code: "not-x86-64", mutate: both(rocky("10.0"), func(f *fixture) { f.env.Arch = "arm64" })},

		{name: "全部满足", id: "K-04", status: StatusPass},
		{name: "能加载而没有加载", id: "K-04", status: StatusFixable, code: "modules-not-loaded", contains: "br_netfilter",
			mutate: set("proc/modules", "overlay 1 0 - Live 0\nvxlan 1 0 - Live 0\nsch_ingress 1 0 - Live 0\ninet_diag 1 0 - Live 0\n")},
		{name: "内核没有该项", id: "K-04", status: StatusReject, code: "kernel-feature-missing", contains: "CONFIG_VXLAN",
			mutate: set("boot/config-"+fixtureKernel, "CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_BPF=y\nCONFIG_BPF_SYSCALL=y\nCONFIG_NET_SCH_INGRESS=m\nCONFIG_INET_DIAG=m\nCONFIG_INET_DIAG_DESTROY=y\n")},
		{name: "EL 上 =m 而模块文件不在", id: "K-04", status: StatusReject, contains: "kernel-modules-extra", mutate: elModuleMissing},
		{name: "socket-LB 一组缺项只告警", id: "K-04", status: StatusWarn, code: "optional-kernel-feature",
			mutate: set("boot/config-"+fixtureKernel, "CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_BPF=y\nCONFIG_BPF_SYSCALL=y\nCONFIG_VXLAN=m\nCONFIG_NET_SCH_INGRESS=m\nCONFIG_INET_DIAG=m\n")},
		{name: "没有内核配置", id: "K-04", status: StatusWarn, code: "kernel-config-unavailable", contains: "CONFIG_BPF",
			mutate: del("boot/config-" + fixtureKernel)},
		{name: "读 /proc/config.gz", id: "K-04", status: StatusPass, mutate: func(f *fixture) {
			f.fs["proc/config.gz"] = file(gz(string(f.fs["boot/config-"+fixtureKernel].Data)))
			delete(f.fs, "boot/config-"+fixtureKernel)
		}},
		{name: "没有 CNI 时只看 kubeadm 的模块", id: "K-04", status: StatusPass, mutate: func(f *fixture) { f.env.Params.CNI = nil }},

		{name: "sysctl 合格", id: "K-05", status: StatusPass},
		{name: "没开转发", id: "K-05", status: StatusFixable, code: "sysctl-not-set", contains: "net.ipv4.ip_forward=0", mutate: set("proc/sys/net/ipv4/ip_forward", "0\n")},
		{name: "网桥项不存在", id: "K-05", status: StatusFixable, contains: "(absent)", mutate: del("proc/sys/net/bridge/bridge-nf-call-iptables")},
		{name: "CNI 的 sysctl", id: "K-05", status: StatusFixable, contains: "rp_filter", mutate: set("proc/sys/net/ipv4/conf/all/rp_filter", "1\n")},

		{name: "非 EL", id: "K-06", status: StatusSkipped, code: "not-el"},
		{name: "EL 不缺模块", id: "K-06", status: StatusPass, code: "not-needed", mutate: rocky("9.6")},
		{name: "EL 缺 kernel-modules-extra", id: "K-06", status: StatusReject, code: "kernel-modules-extra-missing",
			mutate: both(elModuleMissing, cmd("rpm -q kernel-modules-extra-5.14.0-570.el9.x86_64", "package kernel-modules-extra-5.14.0-570.el9.x86_64 is not installed", errExit))},
		{name: "EL 已装", id: "K-06", status: StatusPass, code: "installed",
			mutate: both(elModuleMissing, cmd("rpm -q kernel-modules-extra-5.14.0-570.el9.x86_64", "kernel-modules-extra-5.14.0-570.el9.x86_64", nil))},
		{name: "EL 只缺可选组的模块时 K-04 告警", id: "K-04", status: StatusWarn, code: "optional-kernel-feature", contains: "socket-lb:CONFIG_INET_DIAG",
			mutate: elOptionalMissing},
		{name: "EL 只缺可选组的模块时不要求 kernel-modules-extra", id: "K-06", status: StatusPass, code: "not-needed", mutate: elOptionalMissing},
		{name: "rpm 出错", id: "K-06", status: StatusError,
			mutate: both(elModuleMissing, cmd("rpm -q kernel-modules-extra-5.14.0-570.el9.x86_64", "rpmdb: lock", errExit))},
	})
}

func TestParseKernelVersion(t *testing.T) {
	for in, want := range map[string]KernelVersion{
		"5.14.0-570.el9.x86_64": {5, 14, 0}, "6.8.0-45-generic": {6, 8, 0}, "5.10": {5, 10, 0}, "6.12.38+deb13-amd64": {6, 12, 38}, "6.1rc1": {6, 1, 0},
	} {
		got, err := ParseKernelVersion(in)
		if err != nil || got != want {
			t.Errorf("%s：%v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "6", "abc", "6.x"} {
		if _, err := ParseKernelVersion(bad); err == nil {
			t.Errorf("%q 应当报错", bad)
		}
	}
}

func FuzzParseKernelVersion(f *testing.F) {
	for _, s := range []string{"5.14.0-570.el9.x86_64", "6.8", "1.2.3.4.5", "9999999999.1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := ParseKernelVersion(s)
		if err == nil && (v[0] < 0 || v[1] < 0 || v[2] < 0) {
			t.Fatalf("负的版本号：%v", v)
		}
	})
}

func TestOSChecks(t *testing.T) {
	cases := []checkCase{
		{name: "ubuntu 24.04", id: "O-01", status: StatusPass, code: "tier-1"},
		{name: "ubuntu 22.04", id: "O-01", status: StatusPass, code: "tier-2", mutate: setOS("ubuntu", "22.04")},
		{name: "ubuntu 26.04", id: "O-01", status: StatusPass, code: "tier-2", mutate: setOS("ubuntu", "26.04")},
		{name: "ubuntu 20.04", id: "O-01", status: StatusReject, code: "unsupported", mutate: setOS("ubuntu", "20.04")},
		{name: "ubuntu 18.04", id: "O-01", status: StatusReject, code: "unsupported", mutate: setOS("ubuntu", "18.04")},
		{name: "ubuntu 25.10", id: "O-01", status: StatusReject, code: "out-of-matrix", mutate: setOS("ubuntu", "25.10")},
		{name: "debian 13", id: "O-01", status: StatusPass, code: "tier-1", mutate: setOS("debian", "13")},
		{name: "debian 12", id: "O-01", status: StatusWarn, code: "best-effort", mutate: setOS("debian", "12")},
		{name: "debian 11", id: "O-01", status: StatusReject, code: "unsupported", mutate: setOS("debian", "11")},
		{name: "rocky 9.6", id: "O-01", status: StatusPass, code: "tier-1", mutate: rocky("9.6")},
		{name: "alma 10.0", id: "O-01", status: StatusPass, code: "tier-2", mutate: setOS("almalinux", "10.0")},
		{name: "rocky 8.10", id: "O-01", status: StatusReject, code: "unsupported", mutate: rocky("8.10")},
		{name: "RHEL 8 开关也不放宽", id: "O-01", status: StatusReject, code: "unsupported",
			mutate: both(setOS("rhel", "8.10"), func(f *fixture) { f.env.Params.AllowOutOfMatrix = true })},
		{name: "centos 7", id: "O-01", status: StatusReject, code: "unsupported", mutate: setOS("centos", "7")},
		{name: "RHEL 9 矩阵外", id: "O-01", status: StatusReject, code: "out-of-matrix", mutate: setOS("rhel", "9.4")},
		{name: "RHEL 9 开关打开", id: "O-01", status: StatusWarn, code: "out-of-matrix-allowed",
			mutate: both(setOS("rhel", "9.4"), func(f *fixture) { f.env.Params.AllowOutOfMatrix = true })},
		{name: "openEuler", id: "O-01", status: StatusReject, code: "out-of-matrix", mutate: setOS("openEuler", "22.03")},
		{name: "没有 VERSION_ID", id: "O-01", status: StatusReject, code: "out-of-matrix", mutate: set("etc/os-release", "ID=debian\n")},
		{name: "没有 os-release", id: "O-01", status: StatusError, mutate: del("etc/os-release")},

		{name: "非 EL", id: "O-02", status: StatusSkipped, code: "not-el"},
		{name: "受测小版本", id: "O-02", status: StatusPass, mutate: both(rocky("9.6"), withOSRepos("rocky", "9.5", "9.6"))},
		{name: "不受测的小版本", id: "O-02", status: StatusWarn, code: "untested-minor", contains: "9.5, 9.6",
			mutate: both(rocky("9.4"), withOSRepos("rocky", "9.5", "9.6"))},
		{name: "没有版本清单", id: "O-02", status: StatusSkipped, code: "no-release-manifest",
			mutate: both(rocky("9.6"), func(f *fixture) { f.env.Params.Release = nil })},

		{name: "不缺包", id: "O-03", status: StatusPass, code: "no-packages-needed"},
		{name: "缺包且有软件源", id: "O-03", status: StatusPass, code: "osrepo-available", mutate: del("usr/sbin/tc")},
		{name: "缺包而没有软件源", id: "O-03", status: StatusReject, code: "no-osrepo", contains: "S-01",
			mutate: both(del("usr/sbin/tc"), withOSRepos("rocky", "9.6"))},
		{name: "缺包而没有版本清单", id: "O-03", status: StatusError, code: "no-release-manifest",
			mutate: both(del("usr/sbin/tc"), func(f *fixture) { f.env.Params.Release = nil })},
		{name: "EL 缺 container-selinux", id: "O-03", status: StatusReject, contains: "C-02",
			mutate: both(rocky("9.6"), set("sys/fs/selinux/enforce", "1"), cmd("rpm -q container-selinux", "package container-selinux is not installed", errExit))},
		{name: "T-01 按 Site 修复而没有 chrony", id: "O-03", status: StatusPass, contains: "T-01", mutate: func(f *fixture) {
			skew := 10 * time.Second
			f.env.Params.ClockSkew, f.env.Params.TimeSource = &skew, TimeSourceSite
		}},

		{name: "签名校验可用", id: "O-04", status: StatusPass},
		{name: "厂商公钥不在", id: "O-04", status: StatusReject, code: "vendor-keyring-missing", mutate: del("usr/share/keyrings/ubuntu-archive-keyring.gpg")},
		{name: "没有本机的软件源", id: "O-04", status: StatusSkipped, code: "no-osrepo", mutate: func(f *fixture) { f.env.Params.Release = nil }},
		{name: "dnf 关了 gpgcheck", id: "O-04", status: StatusReject, code: "gpgcheck-disabled",
			mutate: both(rocky("9.6"), elRepo, set("etc/dnf/dnf.conf", "[main]\ngpgcheck=False\n"))},
		{name: "dnf 只在别的段里关", id: "O-04", status: StatusPass,
			mutate: both(rocky("9.6"), elRepo, set("etc/dnf/dnf.conf", "[main]\ngpgcheck=1\n[other]\ngpgcheck=0\n"))},
		{name: "apt 允许未认证", id: "O-04", status: StatusReject, code: "apt-unauthenticated-allowed",
			mutate: set("etc/apt/apt.conf.d/99insecure", "APT::Get::AllowUnauthenticated \"true\";\n")},
		{name: "apt 注释掉的设置不算", id: "O-04", status: StatusPass,
			mutate: set("etc/apt/apt.conf.d/99insecure", "// APT::Get::AllowUnauthenticated \"true\";\n")},

		{name: "systemd", id: "O-05", status: StatusPass},
		{name: "不是 systemd", id: "O-05", status: StatusReject, code: "no-systemd", mutate: set("proc/1/comm", "init\n")},
	}
	runCases(t, cases)
}

func withOSRepos(distro string, versions ...string) func(*fixture) {
	return func(f *fixture) {
		f.env.Params.Release = &ReleaseInfo{}
		for _, v := range versions {
			f.env.Params.Release.OSRepos = append(f.env.Params.Release.OSRepos,
				OSRepo{Name: "osrepo/" + distro + v, Distro: distro, VersionID: v, VendorKeyring: "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9"})
		}
	}
}

func elRepo(f *fixture) {
	withOSRepos("rocky", "9.6")(f)
	f.fs["etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9"] = file("key")
}

func TestSoftwareChecks(t *testing.T) {
	digest := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return "sha256:" + hex.EncodeToString(h[:])
	}
	runCases(t, []checkCase{
		{name: "齐全", id: "S-01", status: StatusPass},
		{name: "缺 iptables 与 tc", id: "S-01", status: StatusFixable, code: "missing-binaries", contains: "iptables, tc", mutate: del("usr/sbin/iptables", "usr/sbin/tc")},
		{name: "不可执行的不算", id: "S-01", status: StatusFixable, contains: "cp", mutate: set("usr/bin/cp", "x")},
		{name: "在 /usr/local/bin 也算", id: "S-01", status: StatusPass, mutate: func(f *fixture) {
			f.fs["usr/local/bin/tc"] = execFile()
			delete(f.fs, "usr/sbin/tc")
		}},
		{name: "CNI 要求的程序", id: "S-01", status: StatusFixable, contains: "conntrack",
			mutate: func(f *fixture) { f.env.Params.CNI.HostBinaries = []string{"conntrack"} }},

		{name: "还没落盘", id: "S-02", status: StatusSkipped, code: "not-staged"},
		{name: "kubelet 能运行", id: "S-02", status: StatusPass, mutate: both(func(f *fixture) { f.env.Params.StagedKubelet = "/usr/local/bin/kubelet" },
			cmd("/usr/local/bin/kubelet --version", "Kubernetes v1.36.8", nil))},
		{name: "kubelet 跑不起来", id: "S-02", status: StatusReject, code: "kubelet-not-executable",
			mutate: both(func(f *fixture) { f.env.Params.StagedKubelet = "/usr/local/bin/kubelet" },
				cmd("/usr/local/bin/kubelet --version", "/lib64/libc.so.6: version `GLIBC_2.34' not found", errExit))},
		{name: "路径不规范", id: "S-02", status: StatusError, mutate: func(f *fixture) { f.env.Params.StagedKubelet = "usr/bin/kubelet" }},

		{name: "干净", id: "S-03", status: StatusPass, code: "no-residue"},
		{name: "kubelet 在跑", id: "S-03", status: StatusReject, code: "old-cluster-residue", contains: "kubelet is running",
			mutate: cmd("systemctl is-active kubelet.service", "active", nil)},
		{name: "etcd 目录非空", id: "S-03", status: StatusReject, contains: "/var/lib/etcd is not empty (member)", mutate: set("var/lib/etcd/member", "")},
		{name: "平台保留目录不算", id: "S-03", status: StatusPass, mutate: set("etc/kubernetes/matrspace/x", "")},
		{name: "清单登记的不算", id: "S-03", status: StatusPass, mutate: both(set("etc/kubernetes/manifests/kube-vip.yaml", ""), func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "Dir", Path: "/etc/kubernetes/manifests", Category: "NodeConfig"}}
		})},
		{name: "6443 被占用", id: "S-03", status: StatusReject, contains: "6443/tcp by kube-apiserver (pid 4242)", mutate: both(
			set("proc/net/tcp6", procNetHeader+listenLine(6443, tcpListen, 5555)), set("proc/4242/comm", "kube-apiserver\n"),
			func(f *fixture) { f.fs["proc/4242/fd/7"] = symlink("socket:[5555]") })},
		{name: "已绑定的主机", id: "S-03", status: StatusPass, code: "bound", mutate: both(cmd("systemctl is-active kubelet.service", "active", nil),
			func(f *fixture) { f.env.Params.Bound = true })},
		{name: "systemctl 坏了", id: "S-03", status: StatusError, mutate: cmd("systemctl is-active kubelet.service", "Failed to connect to bus", errExit)},

		{name: "没有别的运行时", id: "S-04", status: StatusPass},
		{name: "别人的 containerd", id: "S-04", status: StatusReject, code: "foreign-containerd", contains: "Docker",
			mutate: both(set("run/containerd/containerd.sock", ""), set("run/docker.sock", ""))},
		{name: "平台的 containerd", id: "S-04", status: StatusPass, mutate: both(set("run/containerd/containerd.sock", ""), func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "SystemdUnit", Path: "containerd.service", Category: "Runtime"}}
		})},
		{name: "装着 docker", id: "S-04", status: StatusWarn, code: "other-runtime-present", contains: "docker", mutate: set("var/run/docker.sock", "")},
		{name: "装着 cri-o", id: "S-04", status: StatusWarn, contains: "cri-o", mutate: set("run/crio/crio.sock", "")},

		{name: "没有清单", id: "S-05", status: StatusSkipped, code: "no-install-manifest", mutate: func(f *fixture) { f.env.Params.Manifest = nil }},
		{name: "一致", id: "S-05", status: StatusPass, mutate: both(set("etc/sysctl.d/90-matrspace.conf", "a=1\n"), func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "Sysctl", Path: "/etc/sysctl.d/90-matrspace.conf", Digest: digest("a=1\n")},
				{Kind: "Dir", Path: "/var/lib"}, {Kind: "NetIface", Path: "cilium_*"}, {Kind: "File", Path: "/opt/cni/bin/cilium-*"}}
		})},
		{name: "改过", id: "S-05", status: StatusWarn, code: "manifest-drift", contains: "changed", mutate: both(set("etc/sysctl.d/90-matrspace.conf", "a=2\n"), func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "Sysctl", Path: "/etc/sysctl.d/90-matrspace.conf", Digest: digest("a=1\n")}}
		})},
		{name: "目录不在", id: "S-05", status: StatusWarn, contains: "/var/lib/cilium missing", mutate: func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "Dir", Path: "/var/lib/cilium"}}
		}},

		{name: "没有基线", id: "S-06", status: StatusSkipped, code: "no-baseline", mutate: func(f *fixture) { f.env.Params.Baseline = nil }},
		{name: "与基线一致", id: "S-06", status: StatusPass},
		{name: "新的单元", id: "S-06", status: StatusWarn, code: "persistence-diff", contains: "units +backdoor.service",
			mutate: set("etc/systemd/system/backdoor.service", "")},
		{name: "清单登记的单元", id: "S-06", status: StatusPass, mutate: both(set("etc/systemd/system/kubelet.service", ""), set("etc/systemd/system/containerd.service", ""), func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "SystemdUnit", Path: "kubelet.service"}, {Kind: "File", Path: "/etc/systemd/system/containerd.service"}}
		})},
		{name: "新的模块", id: "S-06", status: StatusWarn, contains: "modules +rootkit", mutate: func(f *fixture) {
			f.fs["proc/modules"] = file(string(f.fs["proc/modules"].Data) + "rootkit 1 0 - Live 0\n")
		}},
		{name: "网络栈按需加载的模块", id: "S-06", status: StatusPass, mutate: func(f *fixture) {
			f.fs["proc/modules"] = file(string(f.fs["proc/modules"].Data) + "xt_conntrack 1 0 - Live 0\nnf_conntrack 1 0 - Live 0\nip_tables 1 0 - Live 0\n")
			addModulesDep(f, "kernel/net/netfilter/xt_conntrack.ko.zst: kernel/net/netfilter/nf_conntrack.ko.zst kernel/net/netfilter/x_tables.ko.zst\n"+
				"kernel/net/netfilter/nf_conntrack.ko.zst:\nkernel/net/ipv4/netfilter/ip_tables.ko.zst: kernel/net/netfilter/x_tables.ko.zst\n")
		}},
		// 名字像网络栈的模块，modules.dep 解析不到内核包自带的树里：照常报告。
		{name: "名字像网络栈的外来模块", id: "S-06", status: StatusWarn, code: "persistence-diff", contains: "modules +nf_backdoor, xt_conntrack, xt_rootkit",
			mutate: func(f *fixture) {
				f.fs["proc/modules"] = file(string(f.fs["proc/modules"].Data) + "xt_rootkit 1 0 - Live 0\nnf_backdoor 1 0 - Live 0\nxt_conntrack 1 0 - Live 0\nnf_conntrack 1 0 - Live 0\n")
				addModulesDep(f, "extra/nf_backdoor.ko:\nupdates/dkms/xt_conntrack.ko.zst: kernel/net/netfilter/nf_conntrack.ko.zst\nkernel/net/netfilter/nf_conntrack.ko.zst:\n")
			}},
		{name: "名字族在内核树的别处", id: "S-06", status: StatusWarn, contains: "modules +nf_odd",
			mutate: func(f *fixture) {
				f.fs["proc/modules"] = file(string(f.fs["proc/modules"].Data) + "nf_odd 1 0 - Live 0\n")
				addModulesDep(f, "kernel/drivers/misc/nf_odd.ko.zst:\n")
			}},
		{name: "没有 modules.dep 时名字族也报告", id: "S-06", status: StatusWarn, contains: "modules +nf_conntrack",
			mutate: func(f *fixture) {
				f.fs["proc/modules"] = file(string(f.fs["proc/modules"].Data) + "nf_conntrack 1 0 - Live 0\n")
				delete(f.fs, "lib/modules/"+fixtureKernel+"/modules.dep")
			}},
		{name: "修复写的开机加载模块", id: "S-06", status: StatusPass, mutate: func(f *fixture) {
			f.fs["proc/modules"] = file(string(f.fs["proc/modules"].Data) + "dummy_mod 1 0 - Live 0\n")
			f.fs["etc/modules-load.d/90-matrspace.conf"] = file("# x\ndummy-mod\n")
			f.env.Params.Manifest = []ManifestItem{{Kind: "ModulesLoad", Path: "/etc/modules-load.d/90-matrspace.conf"}}
		}},
		{name: "平台装的包带来的单元", id: "S-06", status: StatusPass, mutate: both(set("usr/lib/systemd/system/chrony.service", ""),
			cmd("dpkg-query -L chrony", "/.\n/etc/chrony/chrony.conf\n/usr/lib/systemd/system/chrony.service\n", nil),
			cmd("dpkg-query -L gone", "dpkg-query: package 'gone' is not installed", errExit), func(f *fixture) {
				f.env.Params.Manifest = []ManifestItem{{Kind: "Package", Path: "chrony", Category: "OSPackage"}, {Kind: "Package", Path: "gone", Category: "OSPackage"}}
			})},
		{name: "清单里的包名不合法", id: "S-06", status: StatusError, mutate: func(f *fixture) {
			f.env.Params.Manifest = []ManifestItem{{Kind: "Package", Path: "-x; rm"}}
		}},
		{name: "外来的静态 Pod", id: "S-06", status: StatusWarn, contains: "static Pods +miner.yaml",
			mutate: both(set("etc/kubernetes/manifests/miner.yaml", ""), set("etc/kubernetes/manifests/kube-apiserver.yaml", ""))},
	})
}

func TestSystemConfigChecks(t *testing.T) {
	firewalld := both(cmd("systemctl is-active firewalld.service", "active", nil),
		cmd("firewall-cmd --get-default-zone", "public", nil), cmd("firewall-cmd --zone=public --list-ports", "", nil),
		cmd("firewall-cmd --zone=public --list-services", "ssh dhcpv6-client", nil),
		cmd("firewall-cmd --info-service=ssh", "ssh\n  ports: 22/tcp\n", nil), cmd("firewall-cmd --info-service=dhcpv6-client", "dhcpv6-client\n  ports: 546/udp\n", nil))
	ufw := func(rules string) func(*fixture) {
		return cmd("ufw status", "Status: active\n\nTo                         Action      From\n--                         ------      ----\n"+rules, nil)
	}
	allUFW := "22/tcp ALLOW Anywhere\n10250/tcp ALLOW Anywhere\n30000:32767/tcp ALLOW Anywhere # matrspace\n8472/udp ALLOW Anywhere\n4240 ALLOW 192.0.2.0/24\n10250/tcp (v6) ALLOW Anywhere (v6)\nOpenSSH ALLOW Anywhere\n"
	nm := cmd("systemctl is-active NetworkManager.service", "active", nil)
	proxy := set("etc/environment", "HTTPS_PROXY=http://proxy.example.test:3128\nNO_PROXY=.example.test,192.0.2.0/24,10.244.0.0/16\n")
	runCases(t, []checkCase{
		{name: "没有交换区", id: "C-01", status: StatusPass},
		{name: "开着交换区", id: "C-01", status: StatusFixable, code: "swap-on", contains: "/swap.img",
			mutate: set("proc/swaps", "Filename\tType\tSize\tUsed\tPriority\n/swap.img                               file\t\t2097148\t\t0\t\t-2\n")},

		{name: "非 EL", id: "C-02", status: StatusSkipped},
		{name: "enforcing 且有 container-selinux", id: "C-02", status: StatusPass, code: "selinux-enforcing",
			mutate: both(rocky("9.6"), set("sys/fs/selinux/enforce", "1"), cmd("rpm -q container-selinux", "container-selinux-2.229", nil))},
		{name: "缺 container-selinux", id: "C-02", status: StatusFixable, code: "container-selinux-missing",
			mutate: both(rocky("9.6"), set("sys/fs/selinux/enforce", "0"), cmd("rpm -q container-selinux", "package container-selinux is not installed", errExit))},
		{name: "SELinux 关着", id: "C-02", status: StatusWarn, code: "selinux-disabled", mutate: rocky("9.6")},

		{name: "没有防火墙", id: "C-03", status: StatusPass, code: "no-firewall"},
		{name: "firewalld 没放行", id: "C-03", status: StatusFixable, code: "ports-blocked", contains: "firewalld zone public does not allow 10250/tcp", mutate: firewalld},
		{name: "firewalld 的平台服务放行了", id: "C-03", status: StatusPass, mutate: both(firewalld,
			cmd("firewall-cmd --zone=public --list-services", "ssh matrspace", nil),
			cmd("firewall-cmd --info-service=matrspace", "matrspace\n  ports: 10250/tcp 30000-32767/tcp 8472/udp 4240/tcp\n", nil))},
		{name: "firewalld 用网卡所在的区", id: "C-03", status: StatusFixable, contains: "zone internal", mutate: both(firewalld,
			func(f *fixture) { f.env.Params.Interface = "ens3" }, cmd("firewall-cmd --get-zone-of-interface=ens3", "internal", nil),
			cmd("firewall-cmd --zone=internal --list-ports", "10250/tcp", nil), cmd("firewall-cmd --zone=internal --list-services", "", nil))},
		{name: "控制面要更多端口", id: "C-03", prof: ProfileControlPlane, status: StatusFixable, contains: "6443/tcp", mutate: both(firewalld,
			cmd("firewall-cmd --zone=public --list-ports", "10250/tcp 30000-32767/tcp 8472/udp 4240/tcp", nil))},
		{name: "ufw 全部放行", id: "C-03", status: StatusPass, mutate: ufw(allUFW)},
		{name: "ufw 缺端口", id: "C-03", status: StatusFixable, contains: "ufw does not allow 30000-32767/tcp, 8472/udp", mutate: ufw("10250/tcp ALLOW Anywhere\n4240/tcp ALLOW Anywhere\n")},
		{name: "ufw 的 DENY 不算", id: "C-03", status: StatusFixable, contains: "10250/tcp", mutate: ufw("10250/tcp DENY Anywhere\n")},
		{name: "nftables 默认丢弃", id: "C-03", status: StatusWarn, code: "input-policy-drop", contains: "inet filter/input",
			mutate: cmd("nft list chains", "table inet filter {\n\tchain input {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n}\n", nil)},
		{name: "只有 iptables 的默认丢弃", id: "C-03", status: StatusWarn, contains: "iptables filter/INPUT",
			mutate: both(del("usr/sbin/nft"), cmd("iptables -S INPUT", "-P INPUT DROP\n-A INPUT -i lo -j ACCEPT", nil))},

		{name: "NetworkManager 没在跑", id: "C-04", status: StatusPass, code: "networkmanager-inactive"},
		{name: "会接管 CNI 接口", id: "C-04", status: StatusFixable, code: "cni-interfaces-managed", mutate: nm},
		{name: "平台的片段", id: "C-04", status: StatusPass, mutate: both(nm, set("etc/NetworkManager/conf.d/90-matrspace.conf",
			"[keyfile]\nunmanaged-devices+=interface-name:cilium_*;interface-name:lxc*\n"))},
		{name: "后面的片段整个覆盖", id: "C-04", status: StatusFixable, contains: "cilium_", mutate: both(nm,
			set("etc/NetworkManager/conf.d/90-matrspace.conf", "[keyfile]\nunmanaged-devices+=interface-name:cilium_*;interface-name:lxc*\n"),
			set("etc/NetworkManager/conf.d/99-site.conf", "[keyfile]\nunmanaged-devices=interface-name:docker0\n"))},
		{name: "主配置里写全了", id: "C-04", status: StatusPass, mutate: both(nm, set("etc/NetworkManager/NetworkManager.conf",
			"[main]\nplugins=keyfile\n[keyfile]\nunmanaged-devices=interface-name:lxc*;interface-name:cilium_*;mac:00:11:22:33:44:55\n"))},
		{name: "没有 CNI 的接口模式", id: "C-04", status: StatusSkipped, mutate: both(nm, func(f *fixture) { f.env.Params.CNI = nil })},

		{name: "没有代理", id: "C-05", status: StatusPass, code: "no-proxy"},
		{name: "有代理而没有目标", id: "C-05", status: StatusWarn, code: "proxy-set", mutate: proxy},
		{name: "NO_PROXY 覆盖", id: "C-05", status: StatusPass, code: "no-proxy-covers", mutate: both(proxy, func(f *fixture) {
			f.env.Params.NoProxyTargets = []string{"hub.example.test", "192.0.2.10", "10.244.0.0/16", "10.244.1.0/24"}
		})},
		{name: "NO_PROXY 没覆盖", id: "C-05", status: StatusWarn, code: "no-proxy-incomplete", contains: "registry.other.test, 10.96.0.0/12",
			mutate: both(proxy, func(f *fixture) {
				f.env.Params.NoProxyTargets = []string{"hub.example.test", "registry.other.test", "10.96.0.0/12"}
			})},
		{name: "systemd 的 DefaultEnvironment", id: "C-05", status: StatusWarn, code: "no-proxy-incomplete", mutate: both(
			set("etc/systemd/system.conf.d/proxy.conf", "[Manager]\nDefaultEnvironment=\"HTTP_PROXY=http://p:3128\" NO_PROXY=localhost\n"),
			func(f *fixture) { f.env.Params.NoProxyTargets = []string{"192.0.2.10"} })},
	})
}

func TestNoProxyCovers(t *testing.T) {
	entries := []string{"*.bad", ".example.test", "corp.test", "192.0.2.0/24", "198.51.100.7", "registry.test:5000"}
	for target, want := range map[string]bool{
		"a.example.test": true, "example.test": false, "corp.test": true, "x.corp.test": true, "xcorp.test": false,
		"192.0.2.99": true, "192.0.2.0/25": true, "192.0.0.0/16": false, "198.51.100.7": true, "198.51.100.8": false,
		"registry.test": true, "other.test": false,
	} {
		if got := noProxyCovers(entries, target); got != want {
			t.Errorf("%s：得到 %v", target, got)
		}
	}
	if !noProxyCovers([]string{"*"}, "anything") {
		t.Error("* 覆盖一切")
	}
}

func TestNetworkChecks(t *testing.T) {
	dhcp := cmd("ip -j -4 addr show", `[{"ifname":"ens3","addr_info":[{"family":"inet","local":"`+nodeIP+`","prefixlen":24,"dynamic":true}]}]`, nil)
	cp := ProfileControlPlane
	vip := func(v string) func(*fixture) { return func(f *fixture) { f.env.Params.VIPProbe = v } }
	runCases(t, []checkCase{
		{name: "有默认路由", id: "N-01", status: StatusPass, code: "default-route"},
		{name: "没有默认路由只记录", id: "N-01", status: StatusPass, code: "no-default-route", mutate: set("proc/net/route", "Iface\tDestination\n")},

		{name: "按到 hub 的路由选出", id: "N-02", status: StatusPass, code: "node-ip", contains: "selected by the route"},
		{name: "声明的地址在网卡上", id: "N-02", status: StatusPass, contains: "declared", mutate: func(f *fixture) { f.env.Params.NodeIP = nodeIP }},
		{name: "声明的地址不在", id: "N-02", status: StatusReject, code: "no-node-ip", mutate: func(f *fixture) { f.env.Params.NodeIP = "192.0.2.99" }},
		{name: "声明的网卡不对", id: "N-02", status: StatusReject, code: "no-node-ip", contains: "eth1",
			mutate: func(f *fixture) { f.env.Params.NodeIP, f.env.Params.Interface = nodeIP, "eth1" }},
		{name: "只声明网卡", id: "N-02", status: StatusPass, contains: "the only address on the declared interface",
			mutate: func(f *fixture) { f.env.Params.Interface = "ens3" }},
		{name: "声明的网卡没有地址", id: "N-02", status: StatusReject, contains: "eth9 has no IPv4 address",
			mutate: func(f *fixture) { f.env.Params.Interface = "eth9" }},
		{name: "声明的网卡有两个地址", id: "N-02", status: StatusReject, contains: "declare nodeIP", mutate: both(func(f *fixture) { f.env.Params.Interface = "ens3" },
			cmd("ip -j -4 addr show", `[{"ifname":"ens3","addr_info":[{"family":"inet","local":"192.0.2.21","prefixlen":24},{"family":"inet","local":"192.0.2.22","prefixlen":24}]}]`, nil))},
		{name: "DHCP 地址", id: "N-02", status: StatusWarn, code: "dhcp-address", mutate: dhcp},
		{name: "没有到 hub 的路由", id: "N-02", status: StatusReject, code: "no-node-ip", mutate: cmd("ip -j -4 route get "+hubIP, "RTNETLINK answers: Network is unreachable", errExit)},
		{name: "hub 是名字", id: "N-02", status: StatusPass, mutate: func(f *fixture) {
			f.env.Params.HubDialAddress = "hub.example.test:443"
			f.net.hosts["hub.example.test"] = []string{"2001:db8::1", hubIP}
		}},
		{name: "没有 hub 地址", id: "N-02", status: StatusSkipped, code: "no-hub-address", mutate: func(f *fixture) { f.env.Params.HubDialAddress = "" }},
		{name: "ip 命令失败", id: "N-02", status: StatusError, mutate: cmd("ip -j -4 addr show", "", errExit)},

		{name: "hub 可达", id: "N-03", status: StatusPass},
		{name: "hub 不可达", id: "N-03", status: StatusReject, code: "hub-unreachable", contains: "x509",
			mutate: func(f *fixture) {
				f.env.Hub = fakeHub{hubErr: errors.New("x509: certificate signed by unknown authority")}
			}},
		{name: "没有 hub 配置", id: "N-03", status: StatusSkipped, mutate: func(f *fixture) { f.env.Hub = nil }},

		{name: "名字能解析", id: "N-04", status: StatusPass, code: "names-resolve"},
		{name: "只有 IP", id: "N-04", status: StatusPass, code: "ips-only", mutate: func(f *fixture) { f.env.Params.Names = []string{"192.0.2.30"} }},
		{name: "解析不了也没有映射", id: "N-04", status: StatusReject, code: "name-unresolvable",
			mutate: func(f *fixture) { f.env.Params.Names = []string{"endpoint.example.test"} }},
		{name: "解析不了而有映射", id: "N-04", status: StatusFixable, code: "name-wrong", mutate: func(f *fixture) {
			f.env.Params.Names = []string{"endpoint.example.test"}
			f.env.Params.HostsEntries = []HostsEntry{{IP: "192.0.2.40", Names: []string{"endpoint.example.test"}}}
		}},
		{name: "解析结果不对", id: "N-04", status: StatusFixable, contains: "want 192.0.2.31", mutate: func(f *fixture) {
			f.env.Params.HostsEntries = []HostsEntry{{IP: "192.0.2.31", Names: []string{"registry.example.test"}}}
		}},
		{name: "名字不合法", id: "N-04", status: StatusError, mutate: func(f *fixture) { f.env.Params.Names = []string{"bad name"} }},
		{name: "没有名字", id: "N-04", status: StatusSkipped, mutate: func(f *fixture) { f.env.Params.Names = nil }},

		{name: "主机名一致", id: "N-05", status: StatusPass},
		{name: "与 spec 不一致", id: "N-05", status: StatusFixable, code: "hostname-mismatch", mutate: set("proc/sys/kernel/hostname", "localhost.localdomain\n")},
		{name: "没有 spec 而主机名不合法", id: "N-05", status: StatusReject, code: "hostname-invalid",
			mutate: both(set("proc/sys/kernel/hostname", "Node_1\n"), func(f *fixture) { f.env.Params.Hostname = "" })},
		{name: "spec 不合法", id: "N-05", status: StatusError, mutate: func(f *fixture) { f.env.Params.Hostname = "XH1" }},

		{name: "端口空闲", id: "N-06", status: StatusPass},
		{name: "10250 被占用", id: "N-06", status: StatusReject, code: "ports-in-use", contains: "10250/tcp", mutate: set("proc/net/tcp", procNetHeader+listenLine(10250, tcpListen, 77))},
		{name: "NodePort 段被占用", id: "N-06", status: StatusReject, contains: "31000/tcp", mutate: set("proc/net/tcp6", procNetHeader+listenLine(31000, tcpListen, 78))},
		{name: "VXLAN 端口被占用", id: "N-06", status: StatusReject, contains: "8472/udp", mutate: set("proc/net/udp", procNetHeader+listenLine(8472, udpBound, 79))},
		{name: "工作节点不管 2379", id: "N-06", status: StatusPass, mutate: set("proc/net/tcp", procNetHeader+listenLine(2379, tcpListen, 80))},
		{name: "控制面的 2379", id: "N-06", prof: cp, status: StatusReject, contains: "2379/tcp", mutate: set("proc/net/tcp", procNetHeader+listenLine(2379, tcpListen, 80))},
		{name: "已连接的 TCP 不算", id: "N-06", status: StatusPass, mutate: set("proc/net/tcp", procNetHeader+listenLine(10250, "01", 81))},

		{name: "没有探测目标", id: "N-07", status: StatusSkipped},
		{name: "都通", id: "N-07", status: StatusPass, mutate: func(f *fixture) {
			f.env.Params.PeerProbe = []ProbeTarget{{Address: "192.0.2.22", TCPPorts: []int{6443, 2379, 2380}}}
		}},
		{name: "工作节点不通只告警", id: "N-07", status: StatusWarn, code: "peer-unreachable", mutate: func(f *fixture) {
			f.env.Params.PeerProbe = []ProbeTarget{{Address: "192.0.2.22", TCPPorts: []int{6443, 2379}}}
			f.net.refused = map[string]bool{"192.0.2.22:6443": true, "192.0.2.22:2379": true}
		}},
		{name: "控制面之间 2379 不通", id: "N-07", prof: cp, status: StatusReject, code: "etcd-peer-unreachable", contains: "192.0.2.22:2379", mutate: func(f *fixture) {
			f.env.Params.PeerProbe = []ProbeTarget{{Address: "192.0.2.22", TCPPorts: []int{6443, 2379}}}
			f.net.refused = map[string]bool{"192.0.2.22:2379": true}
		}},
		{name: "控制面 6443 不通只告警", id: "N-07", prof: cp, status: StatusWarn, mutate: func(f *fixture) {
			f.env.Params.PeerProbe = []ProbeTarget{{Address: "192.0.2.22", TCPPorts: []int{6443}}}
			f.net.refused = map[string]bool{"192.0.2.22:6443": true}
		}},
		{name: "端口越界", id: "N-07", status: StatusError, mutate: func(f *fixture) {
			f.env.Params.PeerProbe = []ProbeTarget{{Address: "192.0.2.22", TCPPorts: []int{70000}}}
		}},

		{name: "没有 VIP", id: "N-09", prof: cp, status: StatusSkipped},
		{name: "VIP 空闲", id: "N-09", prof: cp, status: StatusPass, code: "vip-free", mutate: vip("192.0.2.100")},
		{name: "VIP 有回应", id: "N-09", prof: cp, status: StatusReject, code: "vip-in-use", contains: "52:54:00:00:00:99",
			mutate: both(vip("192.0.2.100"), func(f *fixture) { f.net.arpMAC = net.HardwareAddr{0x52, 0x54, 0, 0, 0, 0x99} })},
		{name: "VIP 在别的网段", id: "N-09", prof: cp, status: StatusReject, code: "vip-other-subnet", mutate: vip("198.51.100.100")},
		{name: "VIP 是节点地址", id: "N-09", prof: cp, status: StatusReject, code: "vip-is-node-ip", mutate: vip(nodeIP)},
		{name: "ARP 探测出错", id: "N-09", prof: cp, status: StatusError,
			mutate: both(vip("192.0.2.100"), func(f *fixture) { f.net.arpErr = errors.New("operation not permitted") })},

		{name: "仓库可达", id: "N-11", status: StatusPass},
		{name: "仓库不可达", id: "N-11", status: StatusReject, code: "registry-unreachable",
			mutate: func(f *fixture) { f.env.Hub = fakeHub{regErr: errors.New("GET /v2/ returned 200, want 401")} }},
	})
}

func TestVIPProbeArguments(t *testing.T) {
	f := newFixture()
	f.prof = ProfileControlPlane
	f.env.Params.VIPProbe = "192.0.2.100"
	if r := f.runOneCheck(t, "N-09"); r.Status != StatusPass {
		t.Fatal(r)
	}
	if len(f.net.arpArgs) != 1 || f.net.arpArgs[0] != "ens3 "+nodeIP+" 192.0.2.100 3 1s" {
		t.Fatalf("应在节点网卡上以节点地址探测 3 次：%v", f.net.arpArgs)
	}
}

func TestHostChecks(t *testing.T) {
	skew := func(d time.Duration, site bool) func(*fixture) {
		return func(f *fixture) {
			f.env.Params.ClockSkew = &d
			if site {
				f.env.Params.TimeSource = TimeSourceSite
			}
		}
	}
	runCases(t, []checkCase{
		{name: "有 machine-id", id: "I-01", status: StatusPass},
		{name: "空的", id: "I-01", status: StatusFixable, code: "machine-id-empty", mutate: set("etc/machine-id", "\n")},
		{name: "uninitialized", id: "I-01", status: StatusFixable, mutate: set("etc/machine-id", "uninitialized\n")},
		{name: "不存在", id: "I-01", status: StatusFixable, mutate: del("etc/machine-id")},
		{name: "格式不对", id: "I-01", status: StatusReject, code: "machine-id-malformed", mutate: set("etc/machine-id", "abc\n")},

		{name: "还没测", id: "T-01", status: StatusSkipped},
		{name: "0.1 秒", id: "T-01", status: StatusPass, mutate: skew(100*time.Millisecond, false)},
		{name: "1 秒", id: "T-01", status: StatusWarn, mutate: skew(-time.Second, false)},
		{name: "6 秒", id: "T-01", status: StatusReject, mutate: skew(6*time.Second, false)},
		{name: "6 秒而集群用 Site", id: "T-01", status: StatusFixable, mutate: skew(6*time.Second, true)},
		{name: "1 秒而集群用 Site 只告警", id: "T-01", status: StatusWarn, mutate: skew(time.Second, true)},

		{name: "已同步", id: "T-03", status: StatusPass},
		{name: "没同步", id: "T-03", status: StatusWarn, code: "time-not-synchronized", mutate: cmd("timedatectl show -p NTPSynchronized --value", "no", nil)},
		{name: "退回 chronyc", id: "T-03", status: StatusPass, mutate: both(cmd("timedatectl show -p NTPSynchronized --value", "", errExit),
			func(f *fixture) { f.fs["usr/sbin/chronyd"] = execFile() }, cmd("chronyc tracking", "Reference ID    : C0000201\nLeap status     : Normal\n", nil))},
		{name: "chrony 没同步", id: "T-03", status: StatusWarn, mutate: both(cmd("timedatectl show -p NTPSynchronized --value", "", errExit),
			func(f *fixture) { f.fs["usr/sbin/chronyd"] = execFile() }, cmd("chronyc tracking", "Leap status     : Not synchronised\n", nil))}, //nolint:misspell // chronyc 的原文是英式拼写
		{name: "什么都没有", id: "T-03", status: StatusWarn, code: "no-time-sync", mutate: cmd("timedatectl show -p NTPSynchronized --value", "", errExit)},
	})
}

const separateContainerdMount = "30 22 252:2 / /var/lib/containerd rw,relatime - xfs /dev/vdb rw\n"

func TestDiskChecks(t *testing.T) {
	space := func(m map[string]uint64) func(*fixture) {
		return func(f *fixture) {
			for p, g := range m {
				f.sys.space[p] = Space{Available: g * GiB}
			}
		}
	}
	cp := ProfileControlPlane
	runCases(t, []checkCase{
		// 工作节点一个根文件系统：50 + 20 + 10 = 80 GiB；两倍 160。
		{name: "工作节点 200 GiB", id: "D-01", status: StatusPass},
		{name: "工作节点 100 GiB", id: "D-01", status: StatusWarn, code: "disk-below-twice-floor", contains: "needs 80.0 GiB", mutate: space(map[string]uint64{"/": 100})},
		{name: "工作节点 79 GiB", id: "D-01", status: StatusReject, code: "disk-below-floor", contains: "containerd+kubelet+agent", mutate: space(map[string]uint64{"/": 79})},
		// 控制面一个根文件系统：100 GiB（决定 L-15）。
		{name: "控制面 100 GiB", id: "D-01", prof: cp, status: StatusWarn, contains: "needs 100.0 GiB", mutate: space(map[string]uint64{"/": 100})},
		{name: "控制面 99 GiB", id: "D-01", prof: cp, status: StatusReject, mutate: space(map[string]uint64{"/": 99})},
		{name: "containerd 在独立的盘", id: "D-01", status: StatusWarn, contains: "/var/lib/containerd (containerd) has 60.0 GiB free, needs 50.0 GiB",
			mutate: both(func(f *fixture) {
				f.fs["proc/self/mountinfo"] = file(fixtureMounts + separateContainerdMount)
			}, space(map[string]uint64{"/": 70, "/var/lib/containerd": 60}))},
		{name: "声明的 containerd 目录", id: "D-01", status: StatusReject, contains: "/data", mutate: both(func(f *fixture) {
			f.fs["proc/self/mountinfo"] = file(fixtureMounts + "31 22 252:3 / /data rw - ext4 /dev/vdc rw\n")
			f.env.Params.DataPaths = []DataPath{{Path: "/data/containerd", Class: DataContainerd}}
		}, space(map[string]uint64{"/data": 10}))},
		{name: "statfs 失败", id: "D-01", status: StatusError, mutate: func(f *fixture) { f.sys.space = nil }},

		{name: "挂载选项正常", id: "D-02", status: StatusPass},
		{name: "noexec", id: "D-02", status: StatusReject, code: "mount-options", contains: "noexec",
			mutate: set("proc/self/mountinfo", fixtureMounts+"30 22 0:40 / /var/lib/containerd rw,noexec - tmpfs tmpfs rw\n")},
		{name: "只读的根", id: "D-02", status: StatusReject, contains: "ro", mutate: set("proc/self/mountinfo", strings.Replace(fixtureMounts, "/ / rw,relatime", "/ / ro,relatime", 1))},

		{name: "overlay 可用", id: "D-03", status: StatusPass},
		{name: "overlay 不可用", id: "D-03", status: StatusReject, code: "overlay-unusable",
			mutate: func(f *fixture) { f.sys.overlay = errors.New("invalid argument") }},
		{name: "实测没准备起来", id: "D-03", status: StatusError, mutate: func(f *fixture) { f.sys.overlay = ErrProbeSetup }},

		{name: "没有声明", id: "D-04", status: StatusPass},
		{name: "系统目录", id: "D-04", status: StatusReject, code: "data-path-invalid", contains: "/var is a system directory",
			mutate: func(f *fixture) { f.env.Params.DataPaths = []DataPath{{Path: "/var", Class: DataLocalVolume}} }},
		{name: "不规范的路径", id: "D-04", status: StatusReject, mutate: func(f *fixture) { f.env.Params.DataPaths = []DataPath{{Path: "/data/../etc", Class: DataLocalVolume}} }},
		{name: "标准路径不必存在", id: "D-04", status: StatusPass, mutate: func(f *fixture) { f.env.Params.DataPaths = []DataPath{{Path: "/var/lib/etcd", Class: DataEtcd}} }},
		{name: "containerd 目录不是挂载点", id: "D-04", status: StatusReject, contains: "neither /var/lib/containerd nor a mount point",
			mutate: both(set("data/containerd/x", ""), func(f *fixture) {
				f.env.Params.DataPaths = []DataPath{{Path: "/data/containerd", Class: DataContainerd}}
			})},
		{name: "containerd 目录是挂载点", id: "D-04", status: StatusPass, mutate: both(set("data/containerd/x", ""), func(f *fixture) {
			f.fs["proc/self/mountinfo"] = file(fixtureMounts + "31 22 252:3 / /data/containerd rw - ext4 /dev/vdc rw\n")
			f.env.Params.DataPaths = []DataPath{{Path: "/data/containerd", Class: DataContainerd}}
		})},
		{name: "本地卷不是挂载点", id: "D-04", status: StatusReject, contains: "LocalVolume",
			mutate: both(set("srv/vol/x", ""), func(f *fixture) { f.env.Params.DataPaths = []DataPath{{Path: "/srv/vol", Class: DataLocalVolume}} })},
		{name: "本地卷在数据前缀下", id: "D-04", status: StatusPass, mutate: both(set("srv/vol/x", ""), func(f *fixture) {
			f.env.Params.DataPaths = []DataPath{{Path: "/srv/vol", Class: DataLocalVolume}}
			f.env.Params.DataPrefixes = []string{"/srv/"}
		})},
		{name: "目录不存在", id: "D-04", status: StatusReject, contains: "does not exist",
			mutate: func(f *fixture) { f.env.Params.DataPaths = []DataPath{{Path: "/srv/none", Class: DataLocalVolume}} }},
		{name: "本地卷是挂载点", id: "D-04", status: StatusPass, mutate: dataPaths("31 22 252:3 / /data/vol rw - xfs /dev/vdc rw\n",
			[]string{"data/vol/x"}, DataPath{"/data/vol", DataLocalVolume})},
		// 回收清空本地卷目录的内容：系统目录、伪文件系统、平台自己的目录不能被声明为本地卷（RFC 0004 §11.2 路径校验）。
		{name: "本地卷在 /proc", id: "D-04", status: StatusReject, contains: "/proc is under the system directory /proc",
			mutate: dataPaths("", nil, DataPath{"/proc", DataLocalVolume})},
		{name: "本地卷在 /sys 下", id: "D-04", status: StatusReject, contains: "under the system directory /sys",
			mutate: dataPaths("", nil, DataPath{"/sys/fs/cgroup", DataLocalVolume})},
		{name: "containerd 目录在 /run", id: "D-04", status: StatusReject, contains: "/run is under the system directory /run",
			mutate: dataPaths("", nil, DataPath{"/run", DataContainerd})},
		{name: "本地卷是 EFI 系统分区", id: "D-04", status: StatusReject, contains: "/boot/efi is under the system directory /boot",
			mutate: dataPaths("31 22 252:2 / /boot/efi rw - vfat /dev/vda2 rw\n", []string{"boot/efi/EFI/x"}, DataPath{"/boot/efi", DataLocalVolume})},
		{name: "本地卷是单独挂载的 /var/lib", id: "D-04", status: StatusReject, contains: "/var/lib is or contains /var/lib",
			mutate: dataPaths("31 22 252:3 / /var/lib rw - ext4 /dev/vdc rw\n", []string{"var/lib/x"}, DataPath{"/var/lib", DataLocalVolume})},
		{name: "本地卷是 /var/log", id: "D-04", status: StatusReject, contains: "contains /var/log",
			mutate: dataPaths("31 22 252:3 / /var/log rw - ext4 /dev/vdc rw\n", []string{"var/log/x"}, DataPath{"/var/log", DataLocalVolume})},
		{name: "本地卷是 /root", id: "D-04", status: StatusReject, contains: "contains /root",
			mutate: dataPaths("31 22 252:3 / /root rw - ext4 /dev/vdc rw\n", []string{"root/x"}, DataPath{"/root", DataLocalVolume})},
		{name: "本地卷是 agent 目录", id: "D-04", status: StatusReject, contains: "overlaps the agent directory /var/lib/matr-hostagent",
			mutate: dataPaths("31 22 252:3 / /var/lib/matr-hostagent rw - ext4 /dev/vdc rw\n", []string{"var/lib/matr-hostagent/x"},
				DataPath{"/var/lib/matr-hostagent", DataLocalVolume})},
		{name: "本地卷在 agent 目录下", id: "D-04", status: StatusReject, contains: "overlaps the agent directory",
			mutate: dataPaths("31 22 252:3 / /var/lib/matr-hostagent/identity rw - ext4 /dev/vdc rw\n", []string{"var/lib/matr-hostagent/identity/x"},
				DataPath{"/var/lib/matr-hostagent/identity", DataLocalVolume})},
		{name: "本地卷包含声明的 containerd 目录", id: "D-04", status: StatusReject, contains: "/data (LocalVolume) overlaps the containerd directory /data/containerd",
			mutate: dataPaths("31 22 252:3 / /data rw - ext4 /dev/vdc rw\n32 31 252:4 / /data/containerd rw - ext4 /dev/vdd rw\n",
				[]string{"data/containerd/x"}, DataPath{"/data/containerd", DataContainerd}, DataPath{"/data", DataLocalVolume})},
		{name: "本地卷在标准 kubelet 目录下", id: "D-04", status: StatusReject, contains: "overlaps the kubelet directory /var/lib/kubelet",
			mutate: dataPaths("31 22 252:3 / /var/lib/kubelet/pods rw - ext4 /dev/vdc rw\n", []string{"var/lib/kubelet/pods/x"},
				DataPath{"/var/lib/kubelet/pods", DataLocalVolume})},
		{name: "kubelet 目录在 containerd 目录下", id: "D-04", status: StatusReject, contains: "overlaps the containerd directory",
			mutate: dataPaths("31 22 252:3 / /var/lib/containerd/kubelet rw - ext4 /dev/vdc rw\n", []string{"var/lib/containerd/kubelet/x"},
				DataPath{"/var/lib/containerd/kubelet", DataKubelet})},
		{name: "两个本地卷重叠", id: "D-04", status: StatusReject, contains: "/data/a/b overlaps the declared path /data/a",
			mutate: dataPaths("31 22 252:3 / /data/a rw - ext4 /dev/vdc rw\n32 31 252:4 / /data/a/b rw - ext4 /dev/vdd rw\n",
				[]string{"data/a/b/x"}, DataPath{"/data/a", DataLocalVolume}, DataPath{"/data/a/b", DataLocalVolume})},
		{name: "containerd 声明两次", id: "D-04", status: StatusReject, contains: "Containerd is declared 2 times",
			mutate: dataPaths("31 22 252:3 / /data/c1 rw - ext4 /dev/vdc rw\n32 22 252:4 / /data/c2 rw - ext4 /dev/vdd rw\n",
				[]string{"data/c1/x", "data/c2/x"}, DataPath{"/data/c1", DataContainerd}, DataPath{"/data/c2", DataContainerd})},
		{name: "本地卷在 tmpfs 上", id: "D-04", status: StatusReject, contains: "/mnt/scratch is on a tmpfs filesystem",
			mutate: dataPaths("31 22 0:40 / /mnt/scratch rw - tmpfs tmpfs rw\n", []string{"mnt/scratch/x"}, DataPath{"/mnt/scratch", DataLocalVolume})},
		{name: "本地卷在 overlay 上", id: "D-04", status: StatusReject, contains: "overlay filesystem",
			mutate: dataPaths("31 22 0:41 / /mnt/ovl rw - overlay overlay rw\n", []string{"mnt/ovl/x"}, DataPath{"/mnt/ovl", DataLocalVolume})},
		{name: "本地卷是符号链接", id: "D-04", status: StatusReject, contains: "/data/vol goes through the symbolic link /data/vol",
			mutate: both(dataPaths("31 22 252:3 / /data/vol rw - ext4 /dev/vdc rw\n", []string{"srv/real/x"}, DataPath{"/data/vol", DataLocalVolume}),
				func(f *fixture) { f.fs["data/vol"] = symlink("../srv/real") })},
		{name: "本地卷的上级是符号链接", id: "D-04", status: StatusReject, contains: "goes through the symbolic link /data",
			mutate: both(dataPaths("31 22 252:3 / /data/vol rw - ext4 /dev/vdc rw\n", []string{"srv/real/vol/x"}, DataPath{"/data/vol", DataLocalVolume}),
				func(f *fixture) { f.fs["data"] = symlink("srv/real") })},

		{name: "fsync 快", id: "D-05", prof: cp, status: StatusPass},
		{name: "fsync 慢", id: "D-05", prof: cp, status: StatusWarn, code: "slow-fsync", mutate: func(f *fixture) {
			f.sys.fsync = make([]time.Duration, 100)
			for i := range f.sys.fsync {
				f.sys.fsync[i] = time.Millisecond
			}
			f.sys.fsync[98], f.sys.fsync[99] = 20*time.Millisecond, 30*time.Millisecond
		}},
		{name: "fsync 出错", id: "D-05", prof: cp, status: StatusError, mutate: func(f *fixture) { f.sys.fsyncErr = ErrProbeSetup }},
	})
}

func TestProbesUseNearestExistingDir(t *testing.T) {
	f := newFixture()
	f.prof = ProfileControlPlane
	if _, err := Run(t.Context(), f.env, f.prof); err != nil {
		t.Fatal(err)
	}
	want := []string{"overlay /var/lib", "fsync /var/lib 100 8192"}
	for _, w := range want {
		found := false
		for _, c := range f.sys.calls {
			found = found || c == w
		}
		if !found {
			t.Errorf("没有 %q：%v", w, f.sys.calls)
		}
	}
}

func TestPercentile(t *testing.T) {
	d := make([]time.Duration, 100)
	for i := range d {
		d[i] = time.Duration(100-i) * time.Millisecond
	}
	if got := percentile(d, 0.99); got != 99*time.Millisecond {
		t.Fatalf("P99 = %s", got)
	}
	if got := percentile([]time.Duration{5}, 0.99); got != 5 {
		t.Fatalf("单个样本：%s", got)
	}
}

func TestResourceChecks(t *testing.T) {
	cp := ProfileControlPlane
	blocks := func(n int) func(*fixture) {
		return func(f *fixture) {
			f.fs["sys/devices/system/memory/block_size_bytes"] = file("8000000\n")
			for i := range n {
				f.fs["sys/devices/system/memory/memory"+strconv.Itoa(i)+"/online"] = file("1\n")
			}
			f.fs["sys/devices/system/memory/memory99/online"] = file("0\n")
		}
	}
	runCases(t, []checkCase{
		{name: "够", id: "R-01", status: StatusPass},
		{name: "内存不够", id: "R-01", status: StatusReject, code: "below-minimum", contains: "memory", mutate: set("proc/meminfo", "MemTotal: 1572864 kB\n")},
		{name: "2 GiB 的机器按装机内存算", id: "R-01", status: StatusPass, contains: "online memory blocks",
			mutate: both(set("proc/meminfo", "MemTotal: 1990000 kB\n"), blocks(16))},
		{name: "工作节点 1 个 CPU", id: "R-01", status: StatusPass, mutate: set("sys/devices/system/cpu/online", "0\n")},
		{name: "控制面 1 个 CPU", id: "R-01", prof: cp, status: StatusReject, contains: "1 CPUs < 2", mutate: set("sys/devices/system/cpu/online", "0\n")},
	})
}
