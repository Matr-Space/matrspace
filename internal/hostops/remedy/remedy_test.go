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

package remedy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostops/preflight"
)

func TestApplyValidatesInput(t *testing.T) {
	_, e := newHost(t)
	ctx := context.Background()
	if _, err := Apply(ctx, e, []string{"K-99"}); err == nil {
		t.Error("未知的修复编号应当报错")
	}
	if _, err := Apply(ctx, e, []string{"K-01"}); err == nil {
		t.Error("K-01 不可修复，应当报错")
	}
	bad := *e
	bad.Op = "Remediate"
	if _, err := Apply(ctx, &bad, []string{FixK04}); err == nil {
		t.Error("来源操作不合格式应当报错")
	}
	bad = *e
	bad.Registrar = nil
	if _, err := Apply(ctx, &bad, []string{FixK04}); err == nil {
		t.Error("没有安装清单应当报错")
	}
	if _, err := Apply(ctx, &Env{}, nil); err == nil {
		t.Error("没有预检输入应当报错")
	}
	bad = *e
	chk := *e.Check
	chk.GOOS = "darwin"
	bad.Check = &chk
	if _, err := Apply(ctx, &bad, []string{FixK04}); err == nil {
		t.Error("不是 Linux 应当报错")
	}
	if want := []string{"S-01", "C-02", "K-04", "K-05", "C-01", "C-02:permissive", "C-03:disable", "C-03", "C-04", "N-04", "N-05", "I-01", "T-01"}; !reflect.DeepEqual(FixIDs(), want) {
		t.Errorf("修复编号：%v", FixIDs())
	}
}

// 修复编号就是可修复的预检编号：每个会出 Fixable 的检查都有对应的修复。
func TestEveryFixableCheckHasAFix(t *testing.T) {
	for _, id := range []string{"K-04", "K-05", "C-01", "C-02", "C-03", "C-04", "S-01", "N-04", "N-05", "I-01", "T-01"} {
		if !slices.Contains(FixIDs(), id) {
			t.Errorf("%s 没有修复", id)
		}
		if _, ok := preflight.Lookup(id); !ok {
			t.Errorf("%s 不是预检编号", id)
		}
	}
}

func kernelSim(s *sim, name string, args []string) (string, error, bool) {
	switch {
	case name == "modprobe" && len(args) == 1:
		s.appendTo("proc/modules", args[0]+" 1 0 - Live 0\n")
		if args[0] == "br_netfilter" {
			s.write("proc/sys/net/bridge/bridge-nf-call-iptables", "0\n")
			s.write("proc/sys/net/bridge/bridge-nf-call-ip6tables", "0\n")
		}
		return "", nil, true
	case name == "sysctl" && len(args) == 1 && args[0] == "--system":
		for _, l := range strings.Split(s.read("etc/sysctl.d/90-matrspace.conf"), "\n") {
			k, v, ok := strings.Cut(l, " = ")
			if !ok || strings.HasPrefix(l, "#") {
				continue
			}
			p := "proc/sys/" + strings.ReplaceAll(k, ".", "/")
			if strings.HasPrefix(k, "net.bridge.") && !s.exists(p) {
				return "sysctl: cannot stat /" + p + ": No such file or directory", errExit, true
			}
			s.write(p, v+"\n")
		}
		return "", nil, true
	}
	return "", nil, false
}

func TestModulesAndSysctls(t *testing.T) {
	s, e := newHost(t)
	s.handle = kernelSim
	s.write("proc/modules", "overlay 1 0 - Live 0\nvxlan 1 0 - Live 0\n")
	s.write("proc/sys/net/ipv4/ip_forward", "0\n")
	for _, p := range []string{"proc/sys/net/bridge/bridge-nf-call-iptables", "proc/sys/net/bridge/bridge-nf-call-ip6tables"} {
		if err := os.Remove(filepath.Join(s.root, p)); err != nil {
			t.Fatal(err)
		}
	}

	// 请求的顺序反过来也按固定顺序：先加载模块，网桥的 sysctl 才存在。
	out := apply(t, e, FixK05, FixK04)
	wantOutcomes(t, out, Applied, Applied)
	if out[0].Fix != FixK04 || !slices.Contains(out[0].Changes, "modprobe br_netfilter") {
		t.Fatalf("%+v", out[0])
	}
	if got, want := s.read("etc/modules-load.d/90-matrspace.conf"),
		"# Managed by MatrSpace (preflight fix K-04): kernel modules the platform and its CNI need at boot.\nbr_netfilter\noverlay\nvxlan\n"; got != want {
		t.Fatalf("模块片段：%q", got)
	}
	if got, want := s.read("etc/sysctl.d/90-matrspace.conf"), "# Managed by MatrSpace (preflight fix K-05): sysctls the platform and its CNI need.\n"+
		"net.bridge.bridge-nf-call-ip6tables = 1\nnet.bridge.bridge-nf-call-iptables = 1\nnet.ipv4.ip_forward = 1\n"; got != want {
		t.Fatalf("sysctl 片段：%q", got)
	}
	ml, ok := s.reg.has(KindModulesLoad, modulesLoadPath)
	if !ok || ml.Category != CategoryPreflightFix || ml.Op != "Remediate#7" || ml.Digest != digestOf([]byte(s.read("etc/modules-load.d/90-matrspace.conf"))) {
		t.Fatalf("模块片段的登记不对：%+v", ml)
	}
	if _, ok := s.reg.has(KindSysctl, sysctlPath); !ok {
		t.Fatal("sysctl 片段没有登记")
	}
	// 先登记、后落盘：modprobe 运行时片段已经登记。
	if s.regAtCmd["modprobe br_netfilter"] < 1 {
		t.Fatal("modprobe 之前应已登记")
	}

	// 幂等：再跑一次不动，清单仍是两项。
	n := len(s.reg.order)
	wantOutcomes(t, apply(t, e, FixK04, FixK05), Unchanged, Unchanged)
	if len(s.reg.items) != 2 || len(s.reg.order) != n {
		t.Fatalf("再跑一次不应再登记：%v", s.reg.order)
	}
}

func TestSysctlWithoutModuleFails(t *testing.T) {
	s, e := newHost(t)
	s.handle = kernelSim
	s.write("proc/modules", "overlay 1 0 - Live 0\nvxlan 1 0 - Live 0\n")
	for _, p := range []string{"proc/sys/net/bridge/bridge-nf-call-iptables", "proc/sys/net/bridge/bridge-nf-call-ip6tables"} {
		_ = os.Remove(filepath.Join(s.root, p))
	}
	out := apply(t, e, FixK05)
	wantOutcomes(t, out, Failed)
	if !strings.Contains(out[0].Message, "bridge-nf-call") {
		t.Fatalf("应说明网桥项不存在：%s", out[0].Message)
	}
}

func TestRejectIsNotFixed(t *testing.T) {
	s, e := newHost(t)
	s.write("boot/config-"+kernel, "CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_BPF=y\n")
	out := apply(t, e, FixK04)
	wantOutcomes(t, out, Failed)
	if !strings.Contains(out[0].Message, "is Reject, not fixable") || len(s.reg.order) != 0 {
		t.Fatalf("%+v", out[0])
	}
}

func TestSwap(t *testing.T) {
	s, e := newHost(t)
	s.write("proc/swaps", "Filename\tType\tSize\tUsed\tPriority\n/swap.img file 2097148 0 -2\n")
	fstab := "UUID=abc / ext4 defaults 0 1\n/swap.img\tnone\tswap\tsw\t0\t0\n# /old none swap sw 0 0\n"
	s.write("etc/fstab", fstab)
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		switch strings.Join(append([]string{name}, args...), " ") {
		case "systemctl list-units --type=swap --all --plain --no-legend --no-pager":
			return "swap.img.swap loaded active active /swap.img\ndev-disk-by\\x2dlabel-swap.swap loaded inactive dead x\n", nil, true
		case "systemctl mask swap.img.swap", "systemctl mask dev-disk-by\\x2dlabel-swap.swap":
			return "", nil, true
		case "swapoff -a":
			s.write("proc/swaps", "Filename\tType\tSize\tUsed\tPriority\n")
			return "", nil, true
		}
		return "", nil, false
	}
	out := apply(t, e, FixC01)
	wantOutcomes(t, out, Applied)
	if got := s.read("etc/fstab"); got != "UUID=abc / ext4 defaults 0 1\n# matrspace C-01: /swap.img\tnone\tswap\tsw\t0\t0\n# /old none swap sw 0 0\n" {
		t.Fatalf("fstab：%q", got)
	}
	for _, k := range [][2]string{{KindFile, "/etc/fstab"}, {KindSystemdUnit, "swap.img.swap"}, {KindSystemdUnit, `dev-disk-by\x2dlabel-swap.swap`}} {
		if _, ok := s.reg.has(k[0], k[1]); !ok {
			t.Errorf("没有登记 %v", k)
		}
	}
	wantOutcomes(t, apply(t, e, FixC01), Unchanged)
}

func TestCommentSwapLines(t *testing.T) {
	got, n := commentSwapLines([]byte("a b swap c\n  # x y swap\n\nd e ext4 f\n/dev/sdb2 none swap defaults\n"))
	if n != 2 || string(got) != "# matrspace C-01: a b swap c\n  # x y swap\n\nd e ext4 f\n# matrspace C-01: /dev/sdb2 none swap defaults\n" {
		t.Fatalf("%d %q", n, got)
	}
	if got, n := commentSwapLines(nil); got != nil || n != 0 {
		t.Fatal("没有 fstab 时什么也不做")
	}
}

func rpmSim(installed map[string]bool, onInstall func(s *sim, pkgs []string)) func(s *sim, name string, args []string) (string, error, bool) {
	return func(s *sim, name string, args []string) (string, error, bool) {
		switch {
		case name == "rpm" && len(args) == 2 && args[0] == "-q":
			if installed[args[1]] {
				return args[1] + "-1.0", nil, true
			}
			return "package " + args[1] + " is not installed", errExit, true
		case name == "dnf":
			i := slices.Index(args, "install")
			var reposdir string
			for _, a := range args {
				if v, ok := strings.CutPrefix(a, "--setopt=reposdir="); ok {
					reposdir = v
				}
			}
			repo, err := os.ReadFile(filepath.Join(reposdir, "matrspace-osrepo.repo"))
			if err != nil || !strings.Contains(string(repo), "gpgcheck=1") {
				s.t.Errorf("安装时临时源配置应在 %s：%v", reposdir, err)
			}
			for _, p := range args[i+1:] {
				installed[p] = true
			}
			if onInstall != nil {
				onInstall(s, args[i+1:])
			}
			return "Complete!", nil, true
		}
		return "", nil, false
	}
}

func rockyRepo() *PackageSource {
	return &PackageSource{Name: "osrepo/rocky9.6", Format: FormatRPM, RepoDir: "/var/lib/matrspace/osrepo/rocky9.6",
		VendorKeyring: "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9", Config: []byte(rpmRepo)}
}

func ubuntuRepo() *PackageSource {
	return &PackageSource{Name: "osrepo/ubuntu24.04", Format: FormatDeb, RepoDir: "/var/lib/matrspace/osrepo/ubuntu24.04",
		VendorKeyring: "/usr/share/keyrings/ubuntu-archive-keyring.gpg",
		Config:        []byte("deb [signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg check-valid-until=no] file:/var/lib/matrspace/osrepo/ubuntu24.04 noble main\n")}
}

const rpmRepo = "[matrspace-osrepo]\nname=MatrSpace offline repository rocky9.6\nbaseurl=file:///var/lib/matrspace/osrepo/rocky9.6\nenabled=0\ngpgcheck=1\nrepo_gpgcheck=0\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9\n"

func TestBinariesFromOSRepoEL(t *testing.T) {
	s, e := newHost(t)
	makeRocky(s)
	_ = os.Remove(filepath.Join(s.root, "usr/sbin/tc"))
	installed := map[string]bool{"iproute": true}
	s.handle = rpmSim(installed, func(s *sim, pkgs []string) {
		if slices.Contains(pkgs, "iproute-tc") {
			s.write("usr/sbin/tc", "")
			_ = os.Chmod(filepath.Join(s.root, "usr/sbin/tc"), 0o755)
		}
	})

	// 没有离线软件源：失败，不登记。
	out := apply(t, e, FixS01)
	wantOutcomes(t, out, Failed)
	if !strings.Contains(out[0].Message, "iproute-tc") || len(s.reg.order) != 0 {
		t.Fatalf("%+v %v", out[0], s.reg.order)
	}

	e.Packages = rockyRepo()
	out = apply(t, e, FixS01)
	wantOutcomes(t, out, Applied)
	it, ok := s.reg.has(KindPackage, "iproute-tc")
	if !ok || it.Category != CategoryOSPackage {
		t.Fatalf("包应登记为 OSPackage：%+v", s.reg.order)
	}
	if _, ok := s.reg.has(KindPackage, "iproute"); ok {
		t.Fatal("本来就装着的包不应登记")
	}
	var dnf string
	for _, c := range s.calls {
		if strings.HasPrefix(c, "dnf ") {
			dnf = c
		}
	}
	if !strings.Contains(dnf, "--disablerepo=* --enablerepo=matrspace-osrepo") || strings.Contains(dnf, "nogpgcheck") || s.regAtCmd[dnf] < 1 {
		t.Fatalf("dnf 的参数或登记顺序不对：%q（登记 %d）", dnf, s.regAtCmd[dnf])
	}
	if entries, _ := os.ReadDir(e.TempDir); len(entries) != 0 {
		t.Fatalf("临时源配置应删掉：%v", entries)
	}
	wantOutcomes(t, apply(t, e, FixS01), Unchanged)
}

func TestContainerSELinux(t *testing.T) {
	s, e := newHost(t)
	makeRocky(s)
	s.write("sys/fs/selinux/enforce", "1\n")
	s.handle = rpmSim(map[string]bool{}, nil)
	e.Packages = rockyRepo()
	wantOutcomes(t, apply(t, e, FixC02), Applied)
	if _, ok := s.reg.has(KindPackage, "container-selinux"); !ok {
		t.Fatal("container-selinux 没有登记")
	}
}

func TestBinariesFromOSRepoDebian(t *testing.T) {
	s, e := newHost(t)
	_ = os.Remove(filepath.Join(s.root, "usr/sbin/iptables"))
	installed := map[string]bool{}
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		switch {
		case name == "dpkg-query":
			p := args[len(args)-1]
			if installed[p] {
				return "install ok installed", nil, true
			}
			return "dpkg-query: no packages found matching " + p, errExit, true
		case name == "env" && slices.Contains(args, "update"):
			list := strings.TrimPrefix(args[3], "Dir::Etc::sourcelist=")
			if b, err := os.ReadFile(list); err != nil || !strings.Contains(string(b), "signed-by=") {
				s.t.Errorf("apt 的临时源列表不对：%v", err)
			}
			if args[0] != "DEBIAN_FRONTEND=noninteractive" || !slices.Contains(args, "Dir::Etc::sourceparts=-") {
				s.t.Errorf("apt 的参数不对：%v", args)
			}
			return "", nil, true
		case name == "env" && slices.Contains(args, "install"):
			installed["iptables"] = true
			s.write("usr/sbin/iptables", "")
			_ = os.Chmod(filepath.Join(s.root, "usr/sbin/iptables"), 0o755)
			return "", nil, true
		}
		return "", nil, false
	}
	e.Packages = ubuntuRepo()
	wantOutcomes(t, apply(t, e, FixS01), Applied)
	if _, ok := s.reg.has(KindPackage, "iptables"); !ok {
		t.Fatal("iptables 没有登记")
	}
}

func TestCheckRepoConfig(t *testing.T) {
	const (
		repoDir = "/var/lib/matrspace/osrepo/rocky9.6"
		rpmKey  = "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9"
		debDir  = "/var/lib/matrspace/osrepo/ubuntu24.04"
		debKey  = "/usr/share/keyrings/ubuntu-archive-keyring.gpg"
		debLine = "deb [signed-by=" + debKey + " check-valid-until=no] file:" + debDir + " noble main\n"
	)
	rpm := func(cfg string) PackageSource {
		return PackageSource{Format: FormatRPM, RepoDir: repoDir, VendorKeyring: rpmKey, Config: []byte(cfg)}
	}
	deb := func(cfg string) PackageSource {
		return PackageSource{Format: FormatDeb, RepoDir: debDir, VendorKeyring: debKey, Config: []byte(cfg)}
	}
	with := func(src PackageSource, f func(*PackageSource)) PackageSource { f(&src); return src }
	for _, tc := range []struct {
		name string
		src  PackageSource
		ok   bool
	}{
		{"rpm 合格", rpm(rpmRepo), true},
		{"rpm 带注释与空行", rpm("# generated\n\n" + rpmRepo), true},
		{"rpm 关掉 gpgcheck", rpm(strings.Replace(rpmRepo, "gpgcheck=1", "gpgcheck=0", 1)), false},
		{"rpm 设两次 gpgcheck", rpm(rpmRepo + "gpgcheck=0\n"), false},
		{"rpm 别的仓库名", rpm("[other]\ngpgcheck=1\n"), false},
		{"rpm 两个仓库", rpm(rpmRepo + "[extra]\nbaseurl=file:///tmp/x\n"), false},
		{"rpm 带 mirrorlist", rpm(rpmRepo + "mirrorlist=https://mirrors.example.test/list\n"), false},
		{"rpm 带 metalink", rpm(rpmRepo + "metalink=https://mirrors.example.test/metalink\n"), false},
		{"rpm dnf5 的 pkg_gpgcheck", rpm(rpmRepo + "pkg_gpgcheck=0\n"), false},
		{"rpm 两个 baseurl", rpm(strings.Replace(rpmRepo, "baseurl=file://"+repoDir, "baseurl=file://"+repoDir+" https://mirror.example.test/", 1)), false},
		{"rpm baseurl 不在解出的目录", rpm(strings.Replace(rpmRepo, repoDir, "/tmp/osrepo", 1)), false},
		{"rpm baseurl 是网络地址", rpm(strings.Replace(rpmRepo, "file://"+repoDir, "https://mirror.example.test/rocky", 1)), false},
		{"rpm 没有 baseurl", rpm(strings.Replace(rpmRepo, "baseurl=file://"+repoDir+"\n", "", 1)), false},
		// gpgkey 指向源里的钥匙：dnf -y 会自动导入，制品给自己作保。
		{"rpm gpgkey 指向源里的钥匙", rpm(strings.Replace(rpmRepo, "gpgkey=file://"+rpmKey, "gpgkey=file://"+repoDir+"/RPM-GPG-KEY", 1)), false},
		{"rpm gpgkey 多一把", rpm(strings.Replace(rpmRepo, "gpgkey=file://"+rpmKey, "gpgkey=file://"+rpmKey+" file:///tmp/k", 1)), false},
		{"rpm 没有 gpgkey", rpm(strings.Replace(rpmRepo, "gpgkey=file://"+rpmKey+"\n", "", 1)), false},
		{"rpm 键在节之前", rpm("gpgcheck=1\n" + rpmRepo), false},
		{"厂商钥匙在解出的目录里", with(rpm(strings.Replace(rpmRepo, rpmKey, repoDir+"/key", 1)), func(s *PackageSource) { s.VendorKeyring = repoDir + "/key" }), false},
		{"厂商钥匙不是绝对路径", with(rpm(rpmRepo), func(s *PackageSource) { s.VendorKeyring = "key" }), false},
		{"解出的目录不在 osrepo 下", with(rpm(strings.Replace(rpmRepo, repoDir, "/tmp/r", 1)), func(s *PackageSource) { s.RepoDir = "/tmp/r" }), false},
		{"解出的目录是 osrepo 本身", with(rpm(rpmRepo), func(s *PackageSource) { s.RepoDir = OSRepoRoot }), false},
		{"解出的目录不规范", with(rpm(rpmRepo), func(s *PackageSource) { s.RepoDir = OSRepoRoot + "/../x" }), false},

		{"deb 合格", deb(debLine), true},
		{"deb file:// 写法", deb(strings.Replace(debLine, "file:", "file://", 1)), true},
		{"deb trusted=yes", deb(strings.Replace(debLine, "[", "[trusted=yes ", 1)), false},
		{"deb allow-insecure", deb(strings.Replace(debLine, "[", "[allow-insecure=yes ", 1)), false},
		{"deb allow-weak", deb(strings.Replace(debLine, "[", "[allow-weak=yes ", 1)), false},
		{"deb allow-downgrade-to-insecure", deb(strings.Replace(debLine, "[", "[allow-downgrade-to-insecure=yes ", 1)), false},
		{"deb signed-by 别的钥匙", deb(strings.Replace(debLine, debKey, "/var/lib/matrspace/osrepo/ubuntu24.04/key.gpg", 1)), false},
		{"deb signed-by 两把钥匙", deb(strings.Replace(debLine, debKey, debKey+",/tmp/k.gpg", 1)), false},
		{"deb 网络源", deb("deb [signed-by=" + debKey + "] http://archive.example.test/ubuntu noble main\n"), false},
		{"deb 别的本地目录", deb("deb [signed-by=" + debKey + "] file:/tmp/r noble main\n"), false},
		{"deb 没有选项", deb("deb file:" + debDir + " noble main\n"), false},
		{"deb 没有组件", deb("deb [signed-by=" + debKey + "] file:" + debDir + " noble\n"), false},
		{"deb-src", deb("deb-src [signed-by=" + debKey + "] file:" + debDir + " noble main\n"), false},
		{"deb 空", deb("\n"), false},
		{"未知格式", PackageSource{Format: "apk", RepoDir: repoDir, VendorKeyring: rpmKey}, false},
	} {
		if err := checkRepoConfig(&tc.src); (err == nil) != tc.ok {
			t.Errorf("%s：%q：%v", tc.name, tc.src.Config, err)
		}
	}
}

func TestPackageTable(t *testing.T) {
	for _, tc := range []struct {
		format string
		bins   []string
		want   []string
	}{
		{FormatDeb, []string{"iptables", "ip", "tc"}, []string{"iproute2", "iptables"}},
		{FormatRPM, []string{"iptables", "ip", "tc"}, []string{"iproute", "iproute-tc", "iptables-nft"}},
		{FormatRPM, []string{"losetup", "mount", "cp"}, []string{"coreutils", "util-linux"}},
		{FormatDeb, nil, nil},
	} {
		got, err := PackagesForBinaries(tc.format, tc.bins)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s %v：%v %v", tc.format, tc.bins, got, err)
		}
	}
	if _, err := PackagesForBinaries(FormatDeb, []string{"conntrack"}); err == nil {
		t.Error("不认的二进制应当报错")
	}
	if got := PackagesForFix(FormatRPM, FixC02); !slices.Equal(got, []string{"container-selinux"}) {
		t.Error(got)
	}
	if got := PackagesForFix(FormatDeb, FixC02); len(got) != 0 {
		t.Error("Debian 系没有 container-selinux")
	}
	if got := AllPackages(FormatRPM); !slices.Equal(got, []string{"chrony", "container-selinux", "coreutils", "iproute", "iproute-tc", "iptables-nft", "util-linux"}) {
		t.Errorf("rpm 的全部包：%v", got)
	}
	if got := AllPackages(FormatDeb); !slices.Equal(got, []string{"chrony", "coreutils", "iproute2", "iptables", "mount"}) {
		t.Errorf("deb 的全部包：%v", got)
	}
}

func firewalldSim(state map[string]bool) func(s *sim, name string, args []string) (string, error, bool) {
	return func(s *sim, name string, args []string) (string, error, bool) {
		if name != "firewall-cmd" {
			return "", nil, false
		}
		switch line := strings.Join(args, " "); {
		case line == "--get-default-zone":
			return "public", nil, true
		case line == "--zone=public --list-ports":
			return "", nil, true
		case line == "--zone=public --list-services":
			if state["zone"] {
				return "ssh matrspace", nil, true
			}
			return "ssh", nil, true
		case line == "--info-service=ssh":
			return "ssh\n  ports: 22/tcp", nil, true
		case line == "--info-service=matrspace" && state["reloaded"]:
			return "matrspace\n  ports: 10250/tcp 30000-32767/tcp 8472/udp", nil, true
		case line == "--permanent --info-service=matrspace":
			if state["service"] {
				return "matrspace", nil, true
			}
			return "Error: INVALID_SERVICE: matrspace", errExit, true
		case line == "--permanent --new-service=matrspace":
			state["service"] = true
			return "success", nil, true
		case strings.HasPrefix(line, "--permanent --service=matrspace --add-port="):
			return "success", nil, true
		case line == "--permanent --zone=public --add-service=matrspace":
			state["zone"] = true
			return "success", nil, true
		case line == "--reload":
			state["reloaded"] = true
			return "success", nil, true
		}
		return "", nil, false
	}
}

func TestFirewalld(t *testing.T) {
	s, e := newHost(t)
	s.units["firewalld.service"] = "active"
	s.handle = firewalldSim(map[string]bool{})
	out := apply(t, e, FixC03)
	wantOutcomes(t, out, Applied)
	for _, p := range []string{"firewalld:service:matrspace", "firewalld:zone:public:service:matrspace"} {
		if _, ok := s.reg.has(KindFirewallRule, p); !ok {
			t.Errorf("没有登记 %s", p)
		}
	}
	for _, c := range []string{"firewall-cmd --permanent --service=matrspace --add-port=10250/tcp",
		"firewall-cmd --permanent --service=matrspace --add-port=30000-32767/tcp", "firewall-cmd --permanent --service=matrspace --add-port=8472/udp"} {
		if !s.ran(c) {
			t.Errorf("没有运行 %s", c)
		}
	}
	if s.ran("systemctl disable --now firewalld.service") {
		t.Fatal("放行端口不应停用防火墙")
	}
}

func TestUFW(t *testing.T) {
	s, e := newHost(t)
	rules := "10250/tcp ALLOW Anywhere\n"
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		if name != "ufw" {
			return "", nil, false
		}
		if args[0] == "status" {
			return "Status: active\n\nTo Action From\n-- ------ ----\n" + rules, nil, true
		}
		if args[0] == "allow" && len(args) == 4 && args[2] == "comment" && args[3] == "matrspace" {
			rules += args[1] + " ALLOW Anywhere # matrspace\n"
			return "Rule added", nil, true
		}
		return "", nil, false
	}
	wantOutcomes(t, apply(t, e, FixC03), Applied)
	for _, p := range []string{"ufw:allow:30000:32767/tcp", "ufw:allow:8472/udp"} {
		if _, ok := s.reg.has(KindFirewallRule, p); !ok {
			t.Errorf("没有登记 %s：%v", p, s.reg.order)
		}
	}
	if _, ok := s.reg.has(KindFirewallRule, "ufw:allow:10250/tcp"); ok {
		t.Error("已放行的端口不应再加")
	}
	wantOutcomes(t, apply(t, e, FixC03), Unchanged)
}

// 决定 L-17 的退路只在授权时执行：两者都授权时先停防火墙，放行就不必做了。
func TestFirewallDisableOptIn(t *testing.T) {
	s, e := newHost(t)
	s.units["firewalld.service"] = "active"
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		if strings.Join(append([]string{name}, args...), " ") == "systemctl disable --now firewalld.service" {
			s.units["firewalld.service"] = "inactive"
			return "", nil, true
		}
		return firewalldSim(map[string]bool{})(s, name, args)
	}
	out := apply(t, e, FixC03, FixC03Disable)
	wantOutcomes(t, out, Applied, Unchanged)
	if out[0].Fix != FixC03Disable {
		t.Fatal(out)
	}
	if _, ok := s.reg.has(KindSystemdUnit, "firewalld.service"); !ok {
		t.Fatal("停用的单元应登记")
	}
	wantOutcomes(t, apply(t, e, FixC03Disable), Unchanged)
}

func TestNetworkManager(t *testing.T) {
	s, e := newHost(t)
	s.units["NetworkManager.service"] = "active"
	s.handle = func(_ *sim, name string, args []string) (string, error, bool) {
		return "", nil, name == "systemctl" && args[0] == "reload"
	}
	wantOutcomes(t, apply(t, e, FixC04), Applied)
	if got := s.read("etc/NetworkManager/conf.d/90-matrspace.conf"); got != "# Managed by MatrSpace (preflight fix C-04): interfaces the CNI creates.\n[keyfile]\nunmanaged-devices+=interface-name:cilium_*;interface-name:lxc*\n" {
		t.Fatalf("%q", got)
	}
	if _, ok := s.reg.has(KindNMConfig, nmConfigPath); !ok {
		t.Fatal("没有登记")
	}
	wantOutcomes(t, apply(t, e, FixC04), Unchanged)

	// 接口模式里的换行一类注入被拒。
	_, e2 := newHost(t)
	e2.Check.Exec.(*sim).units["NetworkManager.service"] = "active"
	e2.Check.Params.CNI.NMUnmanaged = []string{"interface-name:x\n[main]"}
	wantOutcomes(t, apply(t, e2, FixC04), Failed)
}

func TestHosts(t *testing.T) {
	s, e := newHost(t)
	s.write("etc/hosts", "127.0.0.1 localhost\n# BEGIN matrspace-managed\n192.0.2.9 stale.example.test\n# END matrspace-managed\n192.0.2.77 site.example.test\n")
	e.Check.Params.Names = []string{"registry.example.test", "192.0.2.40"}
	e.Check.Params.HostsEntries = []preflight.HostsEntry{{IP: "192.0.2.30", Names: []string{"registry.example.test", "hub.example.test"}}}
	wantOutcomes(t, apply(t, e, FixN04), Applied)
	if got := s.read("etc/hosts"); got != "127.0.0.1 localhost\n192.0.2.77 site.example.test\n# BEGIN matrspace-managed\n192.0.2.30 registry.example.test hub.example.test\n# END matrspace-managed\n" {
		t.Fatalf("别人的行要保留，受管段换新：%q", got)
	}
	if _, ok := s.reg.has(KindHostsBlock, hostsPath); !ok {
		t.Fatal("没有登记")
	}
	wantOutcomes(t, apply(t, e, FixN04), Unchanged)
	if len(s.reg.items) != 1 {
		t.Fatalf("清单只该有一项：%v", s.reg.items)
	}

	// 名字里的注入被拒，文件不动。
	before := s.read("etc/hosts")
	e.Check.Params.Names = []string{"evil.example.test"}
	e.Check.Params.HostsEntries = []preflight.HostsEntry{{IP: "192.0.2.31", Names: []string{"evil.example.test\n0.0.0.0 hub.example.test"}}}
	wantOutcomes(t, apply(t, e, FixN04), Failed)
	if s.read("etc/hosts") != before {
		t.Fatal("被拒的修复不应改文件")
	}
}

func TestReplaceBlock(t *testing.T) {
	for _, tc := range []struct {
		in    string
		block []string
		want  string
		err   bool
	}{
		{"a\nb\n", []string{"x"}, "a\nb\n# BEGIN matrspace-managed\nx\n# END matrspace-managed\n", false},
		{"a\n# BEGIN matrspace-managed\nold\n# END matrspace-managed\nb", []string{"x", "y"}, "a\nb\n# BEGIN matrspace-managed\nx\ny\n# END matrspace-managed\n", false},
		{"a\n# BEGIN matrspace-managed\nold\n# END matrspace-managed\n", nil, "a\n", false},
		{"", []string{"x"}, "# BEGIN matrspace-managed\nx\n# END matrspace-managed\n", false},
		{"a\n# BEGIN matrspace-managed\n", []string{"x"}, "", true},
		{"# END matrspace-managed\n# BEGIN matrspace-managed\n", []string{"x"}, "", true},
		{"# BEGIN matrspace-managed\n# END matrspace-managed\n# BEGIN matrspace-managed\n# END matrspace-managed\n", nil, "", true},
	} {
		got, err := replaceBlock([]byte(tc.in), tc.block)
		if (err != nil) != tc.err || (!tc.err && string(got) != tc.want) {
			t.Errorf("%q：得到 %q %v", tc.in, got, err)
		}
	}
	if got := managedBlock([]byte("a\n# BEGIN matrspace-managed\nx\ny\n# END matrspace-managed\n")); !slices.Equal(got, []string{"x", "y"}) {
		t.Errorf("%v", got)
	}
}

func TestHostnameAndMachineID(t *testing.T) {
	s, e := newHost(t)
	s.write("proc/sys/kernel/hostname", "localhost\n")
	s.write("etc/machine-id", "uninitialized\n")
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		switch name {
		case "hostnamectl":
			s.write("proc/sys/kernel/hostname", args[1]+"\n")
			return "", nil, true
		case "systemd-machine-id-setup":
			if s.read("etc/machine-id") != "" {
				return "", errors.New("machine-id is not empty"), true
			}
			s.write("etc/machine-id", "fedcba9876543210fedcba9876543210\n")
			return "", nil, true
		}
		return "", nil, false
	}
	wantOutcomes(t, apply(t, e, FixN05, FixI01), Applied, Applied)
	if !s.ran("hostnamectl set-hostname xh1") {
		t.Fatal(s.calls)
	}
	for _, p := range []string{hostnamePath, machineIDPath} {
		if _, ok := s.reg.has(KindFile, p); !ok {
			t.Errorf("没有登记 %s", p)
		}
	}
	wantOutcomes(t, apply(t, e, FixN05, FixI01), Unchanged, Unchanged)
}

func TestSELinuxPermissive(t *testing.T) {
	s, e := newHost(t)
	wantOutcomes(t, apply(t, e, FixC02Permissive), Unchanged) // 非 EL
	makeRocky(s)
	s.write("sys/fs/selinux/enforce", "1\n")
	s.write("etc/selinux/config", "# comment\nSELINUX=enforcing\nSELINUXTYPE=targeted\n")
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		switch name {
		case "setenforce":
			s.write("sys/fs/selinux/enforce", "0\n")
			return "", nil, true
		case "rpm":
			return "container-selinux-2.229", nil, true
		}
		return "", nil, false
	}
	wantOutcomes(t, apply(t, e, FixC02Permissive), Applied)
	if got := s.read("etc/selinux/config"); got != "# comment\nSELINUX=permissive\nSELINUXTYPE=targeted\n" {
		t.Fatalf("%q", got)
	}
	wantOutcomes(t, apply(t, e, FixC02Permissive), Unchanged)
}

func TestTimeSync(t *testing.T) {
	s, e := newHost(t)
	skew := 8 * time.Second
	e.Check.Params.ClockSkew = &skew
	vendor := "confdir /etc/chrony/conf.d\npool ntp.ubuntu.com iburst maxsources 4\nmakestep 1 3\n"

	// 集群没有用 Site：≥ 5 秒是 Reject，不靠修复解决。
	wantOutcomes(t, apply(t, e, FixT01), Failed)

	e.Check.Params.TimeSource = preflight.TimeSourceSite
	e.TimeServers = []string{"192.0.2.50", "ntp.example.test"}
	e.Packages = ubuntuRepo()
	chrony := false
	s.handle = func(s *sim, name string, args []string) (string, error, bool) {
		line := strings.Join(append([]string{name}, args...), " ")
		switch {
		case name == "dpkg-query":
			if chrony {
				return "install ok installed", nil, true
			}
			return "dpkg-query: no packages found matching chrony", errExit, true
		case name == "env" && slices.Contains(args, "update"):
			return "", nil, true
		case name == "env" && slices.Contains(args, "install") && args[len(args)-1] == "chrony":
			chrony = true
			s.write("etc/chrony/chrony.conf", vendor)
			return "", nil, true
		case line == "systemctl enable chrony.service", line == "systemctl restart chrony.service":
			s.units["chrony.service"] = "active"
			return "", nil, true
		}
		return "", nil, false
	}
	out := apply(t, e, FixT01)
	wantOutcomes(t, out, Applied)
	want := vendor + "# BEGIN matrspace-managed\n# preflight fix T-01: site time servers (RFC 0004 §6.3)\nserver 192.0.2.50 iburst\nserver ntp.example.test iburst\nmakestep 1.0 1\nmaxchange 60 1 -1\n# END matrspace-managed\n"
	if got := s.read("etc/chrony/chrony.conf"); got != want {
		t.Fatalf("chrony 配置：%q", got)
	}
	if _, ok := s.reg.has(KindPackage, "chrony"); !ok {
		t.Fatal("chrony 没有登记")
	}
	if _, ok := s.reg.has(KindFile, "/etc/chrony/chrony.conf"); !ok {
		t.Fatal("chrony 配置没有登记")
	}

	// 时间源的写法不对被拒。
	e.TimeServers = []string{"192.0.2.50 iburst\nallow all"}
	wantOutcomes(t, apply(t, e, FixT01), Failed)
}

func TestRegistrarFailureStopsTheFix(t *testing.T) {
	s, e := newHost(t)
	s.handle = kernelSim
	s.write("proc/modules", "overlay 1 0 - Live 0\nvxlan 1 0 - Live 0\n")
	s.reg.err = errors.New("manifest corrupt")
	out := apply(t, e, FixK04)
	wantOutcomes(t, out, Failed)
	if s.exists("etc/modules-load.d/90-matrspace.conf") || s.ran("modprobe br_netfilter") {
		t.Fatal("登记失败时不应落盘")
	}
}
