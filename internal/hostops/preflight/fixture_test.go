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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// 测试夹具：一台各项都合格的 Ubuntu 24.04 主机（文件树、命令输出、statfs 与网络都是假的）。各项检查的
// 用例在它上面改一处，看处置与原因代码。地址用文档地址段（RFC 5737）。

const (
	fixtureKernel = "6.8.0-45-generic"
	hubIP         = "192.0.2.10"
	nodeIP        = "192.0.2.21"
)

var errExit = errors.New("exit status 3")

func file(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s), Mode: 0o644} }
func execFile() *fstest.MapFile     { return &fstest.MapFile{Data: []byte("\x7fELF"), Mode: 0o755} }
func dir() *fstest.MapFile          { return &fstest.MapFile{Mode: fs.ModeDir | 0o755} }
func symlink(t string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(t), Mode: fs.ModeSymlink | 0o777}
}

const fixtureMounts = `22 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw
23 22 0:21 / /proc rw,nosuid,nodev,noexec,relatime shared:12 - proc proc rw
24 22 0:22 / /sys rw,nosuid,nodev,noexec,relatime shared:2 - sysfs sysfs rw
25 24 0:23 / /sys/fs/cgroup rw,nosuid,nodev,noexec,relatime shared:3 - cgroup2 cgroup2 rw,nsdelegate
26 22 0:24 / /run rw,nosuid,nodev,noexec,relatime shared:5 - tmpfs tmpfs rw,size=401836k
`

const procNetHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

// listenLine 是 /proc/net/tcp 里一个监听套接字的行。
func listenLine(port int, state string, inode int) string {
	return fmt.Sprintf("   0: 00000000:%04X 00000000:0000 %s 00000000:00000000 00:00000000 00000000     0        0 %d 1 0000000000000000 100 0 0 10 0\n", port, state, inode)
}

func healthyFS() fstest.MapFS {
	return fstest.MapFS{
		"etc/os-release":            file("NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble\n"),
		"etc/machine-id":            file("0123456789abcdef0123456789abcdef\n"),
		"etc/hosts":                 file("127.0.0.1 localhost\n"),
		"etc/environment":           file("PATH=\"/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin\"\n"),
		"proc/sys/kernel/osrelease": file(fixtureKernel + "\n"),
		"proc/sys/kernel/hostname":  file("xh1\n"),
		"proc/self/mountinfo":       file(fixtureMounts),
		"proc/1/comm":               file("systemd\n"),
		"proc/cpuinfo":              file("processor\t: 0\nflags\t\t: fpu sse sse2 ssse3 sse4_1 sse4_2 cx16 lahf_lm popcnt avx avx2 bmi1 bmi2 f16c fma abm movbe xsave\n"),
		"proc/meminfo":              file("MemTotal:        8131104 kB\nMemFree:         7000000 kB\n"),
		"proc/swaps":                file("Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n"),
		"proc/modules": file("overlay 151552 0 - Live 0x0\nbr_netfilter 32768 0 - Live 0x0\nbridge 315392 1 br_netfilter, Live 0x0\n" +
			"vxlan 98304 0 - Live 0x0\nsch_ingress 16384 0 - Live 0x0\ninet_diag 28672 0 - Live 0x0\n"),
		"proc/net/tcp":  file(procNetHeader + listenLine(22, tcpListen, 1001)),
		"proc/net/tcp6": file(procNetHeader),
		"proc/net/udp":  file(procNetHeader),
		"proc/net/udp6": file(procNetHeader),
		"proc/net/route": file("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
			"ens3\t00000000\t010200C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"),
		"proc/sys/net/ipv4/ip_forward":                 file("1\n"),
		"proc/sys/net/bridge/bridge-nf-call-iptables":  file("1\n"),
		"proc/sys/net/bridge/bridge-nf-call-ip6tables": file("1\n"),
		"proc/sys/net/ipv4/conf/all/rp_filter":         file("0\n"),
		"sys/devices/system/cpu/online":                file("0-3\n"),
		"boot/config-" + fixtureKernel: file("CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_BPF=y\nCONFIG_BPF_SYSCALL=y\n" +
			"CONFIG_VXLAN=m\nCONFIG_NET_SCH_INGRESS=m\nCONFIG_INET_DIAG=m\nCONFIG_INET_DIAG_DESTROY=y\n"),
		"lib/modules/" + fixtureKernel + "/modules.dep": file("kernel/fs/overlayfs/overlay.ko.zst:\nkernel/net/bridge/br_netfilter.ko.zst: kernel/net/bridge/bridge.ko.zst\n" +
			"kernel/drivers/net/vxlan/vxlan.ko.zst: kernel/net/ipv4/udp_tunnel.ko.zst\nkernel/net/sched/sch_ingress.ko.zst:\nkernel/net/ipv4/inet_diag.ko.zst:\n"),
		"lib/modules/" + fixtureKernel + "/modules.builtin": file("kernel/net/ipv4/tcp_bbr.ko\n"),
		"usr/bin/mount":              execFile(),
		"usr/bin/cp":                 execFile(),
		"usr/sbin/losetup":           execFile(),
		"usr/sbin/iptables":          execFile(),
		"usr/sbin/ip":                execFile(),
		"usr/sbin/tc":                execFile(),
		"usr/sbin/nft":               execFile(),
		"usr/lib/systemd/system":     dir(),
		"etc/systemd/system/a.timer": file(""),
		"var/lib":                    dir(),
	}
}

// fakeRunner 按完整命令行回答；没登记的命令返回错误（检查不该运行没想到的命令）。
type fakeRunner struct {
	mu    sync.Mutex
	resp  map[string]fakeResp
	calls []string
}

type fakeResp struct {
	out string
	err error
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, key)
	if r, ok := f.resp[key]; ok {
		return []byte(r.out), r.err
	}
	return nil, fmt.Errorf("unexpected command %q", key)
}

func (f *fakeRunner) set(cmd, out string, err error) { f.resp[cmd] = fakeResp{out, err} }

const fixtureIPAddr = `[{"ifindex":1,"ifname":"lo","addr_info":[{"family":"inet","local":"127.0.0.1","prefixlen":8}]},` +
	`{"ifindex":2,"ifname":"ens3","addr_info":[{"family":"inet","local":"` + nodeIP + `","prefixlen":24,"scope":"global"}]}]`

func healthyRunner() *fakeRunner {
	r := &fakeRunner{resp: map[string]fakeResp{}}
	for _, u := range []string{"kubelet.service", "firewalld.service", "NetworkManager.service"} {
		r.set("systemctl is-active "+u, "inactive", errExit)
	}
	r.set("ufw status", "Status: inactive", nil)
	r.set("nft list chains", "table inet filter {\n\tchain input {\n\t\ttype filter hook input priority filter; policy accept;\n\t}\n}\n", nil)
	r.set("timedatectl show -p NTPSynchronized --value", "yes", nil)
	r.set("ip -j -4 addr show", fixtureIPAddr, nil)
	r.set("ip -j -4 route get "+hubIP, `[{"dst":"`+hubIP+`","dev":"ens3","prefsrc":"`+nodeIP+`","flags":[],"uid":0,"cache":[]}]`, nil)
	return r
}

type fakeSys struct {
	space    map[string]Space
	overlay  error
	fsync    []time.Duration
	fsyncErr error
	calls    []string
}

func (f *fakeSys) Statfs(p string) (Space, error) {
	f.calls = append(f.calls, "statfs "+p)
	if s, ok := f.space[p]; ok {
		return s, nil
	}
	return Space{}, fmt.Errorf("no statfs fixture for %s", p)
}

func (f *fakeSys) OverlayProbe(_ context.Context, d string) error {
	f.calls = append(f.calls, "overlay "+d)
	return f.overlay
}

func (f *fakeSys) FsyncProbe(_ context.Context, d string, n, size int) ([]time.Duration, error) {
	f.calls = append(f.calls, fmt.Sprintf("fsync %s %d %d", d, n, size))
	return f.fsync, f.fsyncErr
}

type fakeNet struct {
	hosts   map[string][]string
	refused map[string]bool
	arpMAC  net.HardwareAddr
	arpErr  error
	arpArgs []string
}

func (f *fakeNet) LookupHost(_ context.Context, h string) ([]string, error) {
	if ips, ok := f.hosts[h]; ok {
		return ips, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
}

func (f *fakeNet) DialTCP(_ context.Context, a string, _ time.Duration) error {
	if f.refused[a] {
		return errors.New("connection refused")
	}
	return nil
}

func (f *fakeNet) ARPProbe(_ context.Context, iface string, src, target netip.Addr, tries int, wait time.Duration) (net.HardwareAddr, bool, error) {
	f.arpArgs = append(f.arpArgs, fmt.Sprintf("%s %s %s %d %s", iface, src, target, tries, wait))
	return f.arpMAC, f.arpMAC != nil, f.arpErr
}

type fakeHub struct{ hubErr, regErr error }

func (f fakeHub) DialHub(context.Context) error       { return f.hubErr }
func (f fakeHub) ProbeRegistry(context.Context) error { return f.regErr }

// ciliumLike 是测试用的 CNI 要求，形状与 Cilium 适配器相同（值不必与真实的一致）。
func ciliumLike() *CNIRequirements {
	return &CNIRequirements{
		Name: "cilium 1.20.5", KernelMin: "5.10",
		KernelConfig: []KernelGroup{
			{Name: "base", Severity: SeverityRequired, Options: []KernelOption{{Name: "CONFIG_BPF"}, {Name: "CONFIG_BPF_SYSCALL"},
				{Name: "CONFIG_NET_SCH_INGRESS", Module: "sch_ingress"}}},
			{Name: "tunnel", Severity: SeverityRequired, Options: []KernelOption{{Name: "CONFIG_VXLAN", Module: "vxlan"}}},
			{Name: "socket-lb", Severity: SeverityWarn, Options: []KernelOption{{Name: "CONFIG_INET_DIAG", Module: "inet_diag"},
				{Name: "CONFIG_INET_DIAG_DESTROY"}}},
		},
		Sysctls:     map[string]string{"net.ipv4.conf.all.rp_filter": "0"},
		Ports:       []Port{{Number: 8472, Protocol: "udp", InterNode: true}, {Number: 4240, Protocol: "tcp", InterNode: true}},
		NMUnmanaged: []string{"interface-name:cilium_*", "interface-name:lxc*"},
	}
}

type fixture struct {
	fs   fstest.MapFS
	run  *fakeRunner
	sys  *fakeSys
	net  *fakeNet
	env  *Env
	prof Profile
}

func newFixture() *fixture {
	f := &fixture{
		fs:  healthyFS(),
		run: healthyRunner(),
		sys: &fakeSys{space: map[string]Space{"/": {Available: 200 * GiB, Total: 250 * GiB}},
			fsync: []time.Duration{time.Millisecond, 2 * time.Millisecond}},
		net:  &fakeNet{hosts: map[string][]string{"registry.example.test": {"192.0.2.30"}}},
		prof: ProfileInstall,
	}
	f.env = &Env{
		FS: f.fs, Root: "/", GOOS: "linux", Arch: "amd64", Exec: f.run, Sys: f.sys, Net: f.net, Hub: fakeHub{},
		Now: func() time.Time { return time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC) },
		Params: Params{
			Hostname: "xh1", HubDialAddress: hubIP + ":443", Names: []string{"registry.example.test"},
			CNI: ciliumLike(), Manifest: []ManifestItem{}, Baseline: &Baseline{Units: []string{"a.timer"}, Modules: []string{"overlay", "br_netfilter", "bridge"}},
			Release: &ReleaseInfo{OSRepos: []OSRepo{{Name: "osrepo/ubuntu24.04", Distro: "ubuntu", VersionID: "24.04", VendorKeyring: "/usr/share/keyrings/ubuntu-archive-keyring.gpg"}}},
		},
	}
	f.fs["usr/share/keyrings/ubuntu-archive-keyring.gpg"] = file("key")
	return f
}

// runOneCheck 按夹具的档位运行一项检查（经 RunChecks，走默认值、缓存与规整）。
func (f *fixture) runOneCheck(t *testing.T, id string) Result {
	t.Helper()
	c, ok := Lookup(id)
	if !ok {
		t.Fatalf("目录里没有 %s", id)
	}
	res, err := RunChecks(context.Background(), f.env, []Check{c}, f.prof)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 {
		t.Fatalf("%s 在档位 %s 下没有运行", id, f.prof)
	}
	return res[0]
}

// code 返回原因里的代码（冒号之前）。
func code(r Result) string {
	c, _, _ := strings.Cut(r.Reason, ":")
	return c
}
