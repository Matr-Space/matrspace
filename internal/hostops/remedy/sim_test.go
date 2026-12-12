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
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostops/preflight"
)

// 修复的测试在临时目录里搭一棵主机文件树（修复真的写文件），命令由 sim 模拟：它按命令改文件树（modprobe
// 往 /proc/modules 加一行、sysctl --system 把片段里的值写进 /proc/sys），这样修复之后的复查看到的是改动
// 之后的“主机”。地址用文档地址段（RFC 5737）。

const kernel = "6.8.0-45-generic"

var errExit = errors.New("exit status 1")

type sim struct {
	t     *testing.T
	root  string
	calls []string
	// handle 返回 ok=false 时按 fallback 回答；都没有时命令失败。
	handle   func(s *sim, cmd string, args []string) (string, error, bool)
	units    map[string]string // systemctl is-active 的回答
	reg      *fakeRegistrar
	regAtCmd map[string]int // 每条命令运行时清单里已登记的项数
}

func (s *sim) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	s.calls = append(s.calls, line)
	if s.reg != nil {
		s.regAtCmd[line] = len(s.reg.order)
	}
	if s.handle != nil {
		if out, err, ok := s.handle(s, name, args); ok {
			return []byte(out), err
		}
	}
	if name == "systemctl" && len(args) == 2 && args[0] == "is-active" {
		if st, ok := s.units[args[1]]; ok {
			if st == "active" {
				return []byte(st), nil
			}
			return []byte(st), errExit
		}
		return []byte("inactive"), errExit
	}
	switch line {
	case "ufw status":
		return []byte("Status: inactive"), nil
	case "nft list chains":
		return nil, nil
	case "iptables -S INPUT":
		return []byte("-P INPUT ACCEPT"), nil
	}
	return nil, fmt.Errorf("unexpected command %q", line)
}

func (s *sim) write(p, content string) {
	s.t.Helper()
	full := filepath.Join(s.root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sim) read(p string) string {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.root, p))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func (s *sim) appendTo(p, content string) { s.write(p, s.read(p)+content) }

func (s *sim) exists(p string) bool {
	_, err := os.Stat(filepath.Join(s.root, p))
	return err == nil
}

func (s *sim) ran(line string) bool {
	for _, c := range s.calls {
		if c == line {
			return true
		}
	}
	return false
}

// fakeRegistrar 按（种类, 路径）存登记项：同一项再登记只更新，与 inventory.Store 一致。
type fakeRegistrar struct {
	items map[[2]string]Item
	order []Item
	err   error
}

func (r *fakeRegistrar) Register(items ...Item) error {
	if r.err != nil {
		return r.err
	}
	for _, it := range items {
		r.items[[2]string{it.Kind, it.Path}] = it
		r.order = append(r.order, it)
	}
	return nil
}

func (r *fakeRegistrar) has(kind, path string) (Item, bool) {
	it, ok := r.items[[2]string{kind, path}]
	return it, ok
}

// fakeNet 按主机文件树里的 /etc/hosts 受管段解析名字（模拟解析器读 /etc/hosts）。
type fakeNet struct{ s *sim }

func (n fakeNet) LookupHost(_ context.Context, h string) ([]string, error) {
	data, _ := os.ReadFile(filepath.Join(n.s.root, "etc/hosts"))
	for _, l := range strings.Split(string(data), "\n") {
		f := strings.Fields(l)
		for _, name := range f[min(1, len(f)):] {
			if len(f) > 1 && name == h {
				return []string{f[0]}, nil
			}
		}
	}
	return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
}

func (fakeNet) DialTCP(context.Context, string, time.Duration) error { return nil }

func (fakeNet) ARPProbe(context.Context, string, netip.Addr, netip.Addr, int, time.Duration) (net.HardwareAddr, bool, error) {
	return nil, false, nil
}

// newHost 搭一台 Ubuntu 24.04 主机：各项本来都合格，测试再改出要修的状态。
func newHost(t *testing.T) (*sim, *Env) {
	t.Helper()
	s := &sim{t: t, root: t.TempDir(), units: map[string]string{}, regAtCmd: map[string]int{}}
	for p, c := range map[string]string{
		"etc/os-release":               "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\n",
		"etc/hosts":                    "127.0.0.1 localhost\n::1 ip6-localhost\n",
		"etc/machine-id":               "0123456789abcdef0123456789abcdef\n",
		"proc/sys/kernel/osrelease":    kernel + "\n",
		"proc/sys/kernel/hostname":     "xh1\n",
		"proc/self/mountinfo":          "22 1 252:1 / / rw - ext4 /dev/vda1 rw\n25 22 0:23 / /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n",
		"proc/modules":                 "overlay 1 0 - Live 0\nbr_netfilter 1 0 - Live 0\nvxlan 1 0 - Live 0\n",
		"proc/swaps":                   "Filename\tType\tSize\tUsed\tPriority\n",
		"proc/sys/net/ipv4/ip_forward": "1\n",
		"proc/sys/net/bridge/bridge-nf-call-iptables":  "1\n",
		"proc/sys/net/bridge/bridge-nf-call-ip6tables": "1\n",
		"boot/config-" + kernel:                        "CONFIG_OVERLAY_FS=m\nCONFIG_BRIDGE_NETFILTER=m\nCONFIG_VXLAN=m\nCONFIG_BPF=y\n",
		"lib/modules/" + kernel + "/modules.dep":       "kernel/fs/overlayfs/overlay.ko.zst:\nkernel/net/bridge/br_netfilter.ko.zst:\nkernel/drivers/net/vxlan/vxlan.ko.zst:\n",
	} {
		s.write(p, c)
	}
	for _, b := range []string{"usr/bin/mount", "usr/bin/cp", "usr/sbin/losetup", "usr/sbin/iptables", "usr/sbin/ip", "usr/sbin/tc"} {
		s.write(b, "")
		if err := os.Chmod(filepath.Join(s.root, b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.reg = &fakeRegistrar{items: map[[2]string]Item{}}
	cni := &preflight.CNIRequirements{
		Name:         "cilium 1.20.5",
		KernelConfig: []preflight.KernelGroup{{Name: "tunnel", Severity: preflight.SeverityRequired, Options: []preflight.KernelOption{{Name: "CONFIG_VXLAN", Module: "vxlan"}, {Name: "CONFIG_BPF"}}}},
		Ports:        []preflight.Port{{Number: 8472, Protocol: "udp", InterNode: true}},
		NMUnmanaged:  []string{"interface-name:cilium_*", "interface-name:lxc*"},
	}
	e := &Env{
		Check: &preflight.Env{
			FS: os.DirFS(s.root), Root: s.root, GOOS: "linux", Arch: "amd64", Exec: s, Net: fakeNet{s},
			Params: preflight.Params{Hostname: "xh1", CNI: cni},
		},
		Registrar: s.reg, Op: "Remediate#7", TempDir: t.TempDir(),
	}
	return s, e
}

func makeRocky(s *sim) {
	s.write("etc/os-release", "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.6\"\n")
}

func apply(t *testing.T, e *Env, fixes ...string) []Outcome {
	t.Helper()
	out, err := Apply(context.Background(), e, fixes)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantOutcomes(t *testing.T, got []Outcome, want ...Status) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("得到 %d 个结果，期望 %d：%+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].Status != want[i] {
			t.Fatalf("%s：得到 %s（%s），期望 %s", got[i].Fix, got[i].Status, got[i].Message, want[i])
		}
	}
}
