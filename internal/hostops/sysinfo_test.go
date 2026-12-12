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

package hostops

import (
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"
)

const mountsV2 = `22 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw
23 22 0:21 / /proc rw,nosuid,nodev,noexec,relatime shared:12 - proc proc rw
24 22 0:22 / /sys rw,nosuid,nodev,noexec,relatime shared:2 - sysfs sysfs rw
25 24 0:23 / /sys/fs/cgroup rw,nosuid,nodev,noexec,relatime shared:3 - cgroup2 cgroup2 rw,nsdelegate
26 22 252:2 / /var/lib/containerd rw,noexec,relatime shared:5 - xfs /dev/vdb1 rw,attr2
27 22 0:30 / /mnt/with\040space rw shared:6 - tmpfs tmp\040fs ro,size=10k
`

const mountsHybrid = `22 1 252:1 / / rw,relatime - ext4 /dev/vda1 rw
25 22 0:23 / /sys/fs/cgroup ro,nosuid - tmpfs tmpfs ro,mode=755
26 25 0:24 / /sys/fs/cgroup/unified rw - cgroup2 cgroup2 rw
27 25 0:25 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory
`

const mountsV1 = `22 1 252:1 / / rw,relatime - ext4 /dev/vda1 rw
25 22 0:23 / /sys/fs/cgroup ro,nosuid - tmpfs tmpfs ro,mode=755
27 25 0:25 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory
`

func file(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func TestParseOSRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want OSRelease
	}{
		{"ubuntu", "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nID=ubuntu\nID_LIKE=debian\nVERSION_CODENAME=noble\nPRETTY_NAME=\"Ubuntu 24.04.3 LTS\"\n",
			OSRelease{ID: "ubuntu", IDLike: []string{"debian"}, VersionID: "24.04", VersionCodename: "noble", PrettyName: "Ubuntu 24.04.3 LTS"}},
		{"rocky", "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.6\"\n",
			OSRelease{ID: "rocky", IDLike: []string{"rhel", "centos", "fedora"}, VersionID: "9.6"}},
		{"单引号与转义", "ID='debian'\nPRETTY_NAME=\"Debian \\\"trixie\\\" \\$x\"\nVERSION_ID=13\n",
			OSRelease{ID: "debian", VersionID: "13", PrettyName: `Debian "trixie" $x`}},
		{"大写 ID 转小写", "ID=AlmaLinux\nVERSION_ID=9.5\n", OSRelease{ID: "almalinux", VersionID: "9.5"}},
		{"没有 ID 时取 linux", "VERSION_ID=1\n", OSRelease{ID: "linux", VersionID: "1"}},
		{"坏行跳过", "garbage\nID=\"unterminated\nVERSION_ID=9 extra\n1BAD=x\nID=ol\n", OSRelease{ID: "ol"}},
		{"控制字符去掉", "ID=centos\nPRETTY_NAME=\"a\x1bb\"\n", OSRelease{ID: "centos", PrettyName: "ab"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseOSRelease([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("得到 %+v，期望 %+v", got, tc.want)
			}
		})
	}
	if _, err := ParseOSRelease([]byte("ID=\xff\n")); err == nil {
		t.Fatal("非 UTF-8 应当报错")
	}
}

func TestOSReleaseFamily(t *testing.T) {
	for _, tc := range []struct {
		o          OSRelease
		el, debian bool
		major      int
	}{
		{OSRelease{ID: "rocky", VersionID: "9.6"}, true, false, 9},
		{OSRelease{ID: "almalinux", VersionID: "10.0"}, true, false, 10},
		{OSRelease{ID: "openeuler", IDLike: []string{"fedora"}}, true, false, -1},
		{OSRelease{ID: "ubuntu", VersionID: "24.04"}, false, true, 24},
		{OSRelease{ID: "linuxmint", IDLike: []string{"ubuntu"}, VersionID: "22"}, false, true, 22},
		{OSRelease{ID: "debian", VersionID: "13"}, false, true, 13},
		{OSRelease{ID: "arch"}, false, false, -1},
	} {
		if tc.o.IsEL() != tc.el || tc.o.IsDebian() != tc.debian || tc.o.Major() != tc.major {
			t.Errorf("%+v：EL %v Debian %v 主版本 %d", tc.o, tc.o.IsEL(), tc.o.IsDebian(), tc.o.Major())
		}
	}
}

func TestReadOSReleaseFallback(t *testing.T) {
	o, err := ReadOSRelease(fstest.MapFS{"usr/lib/os-release": file("ID=debian\nVERSION_ID=13\n")})
	if err != nil || o.ID != "debian" {
		t.Fatalf("应退回 usr/lib/os-release：%+v %v", o, err)
	}
	if _, err := ReadOSRelease(fstest.MapFS{}); err == nil {
		t.Fatal("两处都没有时应当报错")
	}
}

func FuzzParseOSRelease(f *testing.F) {
	f.Add([]byte("ID=ubuntu\nVERSION_ID=\"24.04\"\n"))
	f.Add([]byte("ID='x'\nPRETTY_NAME=\"a\\\"b\"\n# c\n"))
	f.Add([]byte("ID=\"\\"))
	f.Fuzz(func(t *testing.T, data []byte) {
		o, err := ParseOSRelease(data)
		if err != nil {
			return
		}
		if o.ID == "" {
			t.Fatal("ID 不应为空")
		}
		for _, s := range append([]string{o.ID, o.VersionID, o.PrettyName, o.VersionCodename}, o.IDLike...) {
			if !utf8.ValidString(s) || strings.ContainsAny(s, "\n\r\x00") {
				t.Fatalf("值里有控制字符：%q", s)
			}
		}
	})
}

func TestParseMountInfo(t *testing.T) {
	mounts, err := ParseMountInfo([]byte(mountsV2))
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 6 {
		t.Fatalf("得到 %d 条", len(mounts))
	}
	want := Mount{ID: 26, Parent: 22, Device: "252:2", Root: "/", MountPoint: "/var/lib/containerd",
		Options: []string{"rw", "noexec", "relatime"}, FSType: "xfs", Source: "/dev/vdb1", SuperOptions: []string{"rw", "attr2"}}
	if !reflect.DeepEqual(mounts[4], want) {
		t.Fatalf("得到 %+v", mounts[4])
	}
	if mounts[5].MountPoint != "/mnt/with space" || mounts[5].Source != "tmp fs" || !mounts[5].HasOption("ro") {
		t.Fatalf("转义或超级块选项不对：%+v", mounts[5])
	}
	for _, bad := range []string{
		"", "1 2 3:4 / /x rw\n", "a 1 0:1 / / rw - ext4 /dev/x rw\n", "1 1 x / / rw - ext4 /dev/x rw\n",
		"1 1 0:1 / rel rw - ext4 /dev/x rw\n", "1 1 0:1 / / rw - ext4\n",
	} {
		if _, err := ParseMountInfo([]byte(bad)); err == nil {
			t.Errorf("%q 应当报错", bad)
		}
	}
}

func FuzzParseMountInfo(f *testing.F) {
	f.Add([]byte(mountsV2))
	f.Add([]byte(mountsHybrid))
	f.Add([]byte("1 1 0:1 / /a\\134b rw - x y z\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		mounts, err := ParseMountInfo(data)
		if err != nil {
			return
		}
		for _, m := range mounts {
			if !strings.HasPrefix(m.MountPoint, "/") || m.FSType == "" {
				t.Fatalf("不合规的挂载：%+v", m)
			}
		}
		_ = CgroupFromMounts(mounts)
		_, _ = MountFor(mounts, "/var/lib/containerd")
	})
}

func TestCgroupFromMounts(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{mountsV2, CgroupV2}, {mountsHybrid, CgroupHybrid}, {mountsV1, CgroupV1},
		{"22 1 252:1 / / rw - ext4 /dev/vda1 rw\n", CgroupUnknown},
	} {
		mounts, err := ParseMountInfo([]byte(tc.in))
		if err != nil {
			t.Fatal(err)
		}
		if got := CgroupFromMounts(mounts); got != tc.want {
			t.Errorf("得到 %s，期望 %s", got, tc.want)
		}
	}
}

func TestMountFor(t *testing.T) {
	mounts, _ := ParseMountInfo([]byte(mountsV2 + "28 22 252:3 / /var/lib/containerd rw - ext4 /dev/vdc rw\n"))
	for _, tc := range []struct {
		p, want string
		dev     string
	}{
		{"/var/lib/containerd/io.containerd.snapshotter", "/var/lib/containerd", "252:3"},
		{"/var/lib/containerd", "/var/lib/containerd", "252:3"},
		{"/var/lib/containerdx", "/", "252:1"},
		{"/var/lib/kubelet", "/", "252:1"},
		{"var/lib/etcd", "/", "252:1"},
	} {
		m, ok := MountFor(mounts, tc.p)
		if !ok || m.MountPoint != tc.want || m.Device != tc.dev {
			t.Errorf("%s：得到 %+v", tc.p, m)
		}
	}
	if !IsMountPoint(mounts, "/var/lib/containerd") || IsMountPoint(mounts, "/var/lib") {
		t.Fatal("IsMountPoint 不对")
	}
}

func TestProbeSystem(t *testing.T) {
	kernel := file("6.8.0-45-generic\n")
	dir := &fstest.MapFile{Mode: fs.ModeDir}
	for _, tc := range []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{"mountinfo v2", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "proc/self/mountinfo": file(mountsV2)}, CgroupV2},
		{"mountinfo hybrid", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "proc/self/mountinfo": file(mountsHybrid)}, CgroupHybrid},
		{"文件 v2", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "sys/fs/cgroup/cgroup.controllers": &fstest.MapFile{}}, CgroupV2},
		{"文件 hybrid", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "sys/fs/cgroup/unified/cgroup.controllers": &fstest.MapFile{}}, CgroupHybrid},
		{"文件 v1", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "sys/fs/cgroup": dir}, CgroupV1},
		{"unknown", fstest.MapFS{"proc/sys/kernel/osrelease": kernel}, CgroupUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, err := ProbeSystem(tc.fsys)
			if err != nil {
				t.Fatal(err)
			}
			if info.KernelVersion != "6.8.0-45-generic" || info.CgroupVersion != tc.want {
				t.Fatalf("得到 %+v，期望内核 6.8.0-45-generic、cgroup %s", info, tc.want)
			}
		})
	}

	if _, err := ProbeSystem(fstest.MapFS{}); err == nil {
		t.Fatal("没有 /proc 时应当报错")
	}

	full := fstest.MapFS{
		"proc/sys/kernel/osrelease":        file("5.14.0-570.el9.x86_64\n"),
		"proc/sys/kernel/hostname":         file("xh1\n"),
		"proc/self/mountinfo":              file(mountsV2),
		"proc/meminfo":                     file("MemTotal:        3963892 kB\nMemFree:  100 kB\n"),
		"proc/net/route":                   file("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\nens3\t00000000\t0102000A\t0003\t0\t0\t100\t00000000\n"),
		"etc/os-release":                   file("ID=rocky\nVERSION_ID=9.6\n"),
		"etc/machine-id":                   file("0123456789abcdef0123456789abcdef\n"),
		"sys/class/dmi/id/product_uuid":    file("ABCDEF01-0000-0000-0000-000000000000\n"),
		"sys/devices/system/cpu/online":    file("0-1\n"),
		"sys/class/net/ens3/address":       file("52:54:00:AA:BB:CC\n"),
		"sys/class/net/ens3/mtu":           file("1500\n"),
		"sys/class/net/ens3/device/uevent": file(""),
		"sys/class/net/lo/address":         file("00:00:00:00:00:00\n"),
		"sys/class/net/lo/mtu":             file("65536\n"),
	}
	info, err := ProbeSystem(full)
	if err != nil {
		t.Fatal(err)
	}
	want := SystemInfo{
		KernelVersion: "5.14.0-570.el9.x86_64", CgroupVersion: CgroupV2, OS: OSRelease{ID: "rocky", VersionID: "9.6"},
		Hostname: "xh1", MachineID: "0123456789abcdef0123456789abcdef", ProductUUID: "abcdef01-0000-0000-0000-000000000000",
		CPUs: 2, MemoryBytes: 3963892 * 1024, DefaultRoute: true,
		Interfaces: []Interface{{Name: "ens3", MAC: "52:54:00:aa:bb:cc", MTU: 1500}, {Name: "lo", MTU: 65536, Virtual: true}},
	}
	if !reflect.DeepEqual(info, want) {
		t.Fatalf("得到 %+v\n期望 %+v", info, want)
	}
}

func TestSSHHostKeyFingerprints(t *testing.T) {
	// 向量由 ssh-keygen 生成并用 ssh-keygen -lf 取指纹（只用于测试的公钥）。
	fsys := fstest.MapFS{
		"etc/ssh/ssh_host_ed25519_key.pub": file("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMvqyshmtQc8Z63fr/57dgW63pps88Kmg6kIbB+b1ztm root@x\n"),
		"etc/ssh/ssh_host_rsa_key.pub":     file("garbage\n"),
		"etc/ssh/ssh_host_dsa_key.pub":     file("ssh-dss !!!notbase64\n"),
		"etc/ssh/ssh_host_ed25519_key":     file("private"),
	}
	got := SSHHostKeyFingerprints(fsys)
	if want := []string{"SHA256:qPC/+hgncD4KWF+QPZySVRQpb4KBGogPkS0r71gITrc"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("得到 %v", got)
	}
	if SSHHostKeyFingerprints(fstest.MapFS{}) != nil {
		t.Fatal("没有主机密钥时为 nil")
	}
}

func TestMachineIDUninitialized(t *testing.T) {
	if got := MachineID(fstest.MapFS{"etc/machine-id": file("uninitialized\n")}); got != "" {
		t.Fatalf("uninitialized 应当算空，得到 %q", got)
	}
}

func TestParseCPUList(t *testing.T) {
	for in, want := range map[string]int{"0": 1, "0-3": 4, "0-3,6,8-9": 7} {
		if got, err := ParseCPUList(in); err != nil || got != want {
			t.Errorf("%s：%d %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "a", "3-1", "-1", "0-", "0-99999999"} {
		if _, err := ParseCPUList(bad); err == nil {
			t.Errorf("%q 应当报错", bad)
		}
	}
}

func TestUnitFilesAndModules(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/systemd/system/kubelet.service":                      file(""),
		"etc/systemd/system/multi-user.target.wants/sshd.service": file(""),
		"etc/systemd/system/getty.target.wants":                   &fstest.MapFile{Mode: fs.ModeDir},
		"usr/lib/systemd/system/sshd.service":                     file(""),
		"usr/lib/systemd/system/kubelet.service":                  file(""),
		"usr/lib/systemd/system/README":                           file(""),
		"usr/lib/systemd/system/.service":                         file(""),
		"proc/modules":                                            file("overlay 151552 0 - Live 0x0\nbr_netfilter 32768 0 - Live 0x0\noverlay 1 0 - Live 0\n"),
	}
	units, err := UnitFiles(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"kubelet.service", "sshd.service"}; !reflect.DeepEqual(units, want) {
		t.Fatalf("单元：%v", units)
	}
	mods, err := LoadedModules(fsys)
	if err != nil || !reflect.DeepEqual(mods, []string{"br_netfilter", "overlay"}) {
		t.Fatalf("模块：%v %v", mods, err)
	}
	if _, err := UnitFiles(fstest.MapFS{}); err == nil {
		t.Fatal("没有任何单元目录时应当报错")
	}
}

func TestReadFileLimit(t *testing.T) {
	fsys := fstest.MapFS{"big": file(strings.Repeat("x", 10))}
	if _, err := ReadFileLimit(fsys, "big", 9); err == nil {
		t.Fatal("超过上限应当报错")
	}
	if b, err := ReadFileLimit(fsys, "big", 10); err != nil || len(b) != 10 {
		t.Fatalf("恰好到上限应当成功：%v", err)
	}
}
