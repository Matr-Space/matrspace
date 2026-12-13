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
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"matrspace.com/matrspace/internal/hostops/kubeadm"
)

// fakeHost 是 Run 测试里的主机：文件在临时目录树里（Env.Root），命令与挂载表由它按内存里的状态回答，
// 删除类的命令改变这些状态。它按 iproute2、tc、iptables-save/-restore、crictl、ctr、systemctl 的输出
// 形状回答，并且像真的工具一样拒绝不存在的对象（删一条不存在的规则报错），所以清理的“先列出再删”
// 走错一步就会失败。它另记下“越界”的命令（整表清空、删内置链、删没登记的东西），测试断言为空。
type fakeHost struct {
	t    *testing.T
	root string

	mu   sync.Mutex
	cmds []Command
	// violations 是清理不该做的事（整表清空、删内置链……）。
	violations []string
	// missing 是没有安装的程序（按 Command.Name）。
	missing map[string]bool
	// failures 让某条命令（按 Command.String() 的前缀）失败，值是标准错误。
	failures map[string]string
	// flaky 让某条命令（按前缀）先失败这么多次。
	flaky map[string]int

	kubeletActive bool
	// kubeletRecreates 为真时，kubelet 在运行期间会把删掉的静态 Pod 沙箱重建出来（补测 S1 的情形）。
	kubeletRecreates bool
	staticPods       []string
	sandboxes        []string
	containers       []string // CRI 容器
	ctrContainers    []string // containerd k8s.io 名字空间里的容器（含 CRI 之外的）
	images           []string
	containerdRuns   int
	// containerd 的内容库（k8s.io 名字空间）：blobs 是在的 blob，imageBlobs、leaseBlobs 是镜像与租约引用的
	// blob。删镜像、删租约只删记录；blob 只在垃圾回收（删租约时带 --sync）时按引用清掉，像真的 containerd
	// 那样，所以清理漏了回收，残留扫描就会看到内容。
	blobs      []string
	imageBlobs map[string][]string
	leases     []string
	leaseBlobs map[string][]string
	gcRuns     int

	netns   []string
	links   []fakeLink
	qdiscs  map[string]string // 接口 → clsact|ingress
	filters []TCFilter
	rules   []Rule
	routes  map[string]int // "<族> <表>" → 条数
	tables  map[string]bool
	addrs   []Address
	ipt     map[string]map[string]*fakeTable // 命令名（iptables、ip6tables-legacy…）→ 表名 → 表

	mounts []Mount
	// busy 的挂载点普通卸载失败（EBUSY）；stuck 的连懒卸载也失败。
	busy, stuck map[string]bool
	// hang 的挂载点卸载时一直不返回（服务端不可达的 hard NFS），直到通道关闭，然后报 EBUSY。
	hang map[string]chan struct{}

	// verified 记下 Env.VerifyLocalVolumes 收到的路径；verifyErr 是它返回的错误。
	verified  [][]string
	verifyErr error
}

type fakeLink struct {
	name string
	xdp  []XDPAttachment
	// peer 是 veth 的另一端：删一端另一端随之消失。
	peer string
}

type fakeTable struct {
	chains []iptChain
	rules  []string // "-A <链> …"
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	return &fakeHost{
		t: t, root: t.TempDir(),
		missing: map[string]bool{}, failures: map[string]string{}, flaky: map[string]int{},
		qdiscs: map[string]string{}, routes: map[string]int{}, tables: map[string]bool{},
		imageBlobs: map[string][]string{}, leaseBlobs: map[string][]string{},
		ipt:  map[string]map[string]*fakeTable{},
		busy: map[string]bool{}, stuck: map[string]bool{}, hang: map[string]chan struct{}{},
	}
}

func (h *fakeHost) env() Env {
	return Env{Root: h.root, Exec: h, Mounter: fakeMounter{h}, VerifyLocalVolumes: h.verifyLocalVolumes}
}

// verifyLocalVolumes 是调用方的 D-04 再校验（主机 agent 接到预检）：记下参数，返回 verifyErr。
func (h *fakeHost) verifyLocalVolumes(_ context.Context, paths []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.verified = append(h.verified, paths)
	return h.verifyErr
}

// write 在主机树里写一个文件（目录按需建）。
func (h *fakeHost) write(p, content string) {
	h.t.Helper()
	full := filepath.Join(h.root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *fakeHost) mkdir(p string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Join(h.root, p), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

func (h *fakeHost) symlink(target, p string) {
	h.t.Helper()
	full := filepath.Join(h.root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		h.t.Fatal(err)
	}
}

// removeHostPath 删掉主机树里的一个路径（测试布置用）。
func removeHostPath(h *fakeHost, p string) error {
	return os.RemoveAll(filepath.Join(h.root, p))
}

func (h *fakeHost) exists(p string) bool {
	_, err := os.Lstat(filepath.Join(h.root, p))
	return err == nil
}

func (h *fakeHost) read(p string) string {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.root, p))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *fakeHost) iptTable(backend, table string) *fakeTable {
	if h.ipt[backend] == nil {
		h.ipt[backend] = map[string]*fakeTable{}
	}
	t := h.ipt[backend][table]
	if t == nil {
		t = &fakeTable{}
		builtins := map[string][]string{
			"filter": {"INPUT", "FORWARD", "OUTPUT"},
			"nat":    {"PREROUTING", "INPUT", "OUTPUT", "POSTROUTING"},
			"mangle": {"PREROUTING", "INPUT", "FORWARD", "OUTPUT", "POSTROUTING"},
			"raw":    {"PREROUTING", "OUTPUT"},
		}[table]
		for _, b := range builtins {
			t.chains = append(t.chains, iptChain{Name: b, Builtin: true})
		}
		h.ipt[backend][table] = t
	}
	return t
}

// addChain 加一条用户链与它的规则；jumps 是从别的链跳到它的规则（“<链> <匹配…>”）。
func (h *fakeHost) addChain(backend, table, chain string, rules []string, jumps ...string) {
	t := h.iptTable(backend, table)
	t.chains = append(t.chains, iptChain{Name: chain})
	for _, r := range rules {
		t.rules = append(t.rules, "-A "+chain+" "+r)
	}
	for _, j := range jumps {
		t.rules = append(t.rules, "-A "+j+" -j "+chain)
	}
}

func (h *fakeHost) hasChain(backend, table, chain string) bool {
	t := h.ipt[backend][table]
	return t != nil && slices.ContainsFunc(t.chains, func(c iptChain) bool { return c.Name == chain })
}

func (h *fakeHost) commands() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.cmds))
	for _, c := range h.cmds {
		out = append(out, c.String())
	}
	return out
}

func (h *fakeHost) violation(format string, a ...any) {
	h.violations = append(h.violations, fmt.Sprintf(format, a...))
}

// exitErr 是命令以非零状态退出（真实的 exec.ExitError 造不出来，用一个满足 error 的值代替）。
type exitErr struct{ code int }

func (e exitErr) Error() string { return "exit status " + strconv.Itoa(e.code) }

func fail(stderr string) (Output, error) {
	return Output{Stderr: []byte(stderr)}, exitErr{1}
}

func ok(stdout string) (Output, error) { return Output{Stdout: []byte(stdout)}, nil }

func jsonOut(v any) (Output, error) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return Output{Stdout: b}, nil
}

// Run 实现 Executor。
func (h *fakeHost) Run(ctx context.Context, c Command) (Output, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cmds = append(h.cmds, c)
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if h.missing[c.Name] {
		return Output{}, &exec.Error{Name: c.Name, Err: exec.ErrNotFound}
	}
	for prefix, n := range h.flaky {
		if n > 0 && strings.HasPrefix(c.String(), prefix) {
			h.flaky[prefix] = n - 1
			return fail("connect: connection refused")
		}
	}
	if stderr, failing := h.failing(c.String()); failing {
		return fail(stderr)
	}
	args := strings.Join(c.Args, " ")
	switch c.Name {
	case kubeadm.CrictlBinary:
		return h.crictl(strings.TrimPrefix(args, "--runtime-endpoint "+kubeadm.CRISocket+" "))
	case kubeadm.KubeadmBinary:
		if args != "reset -f --cleanup-tmp-dir" {
			h.violation("unexpected kubeadm %s", args)
		}
		return h.kubeadmReset()
	case "systemctl":
		return h.systemctl(args)
	case ctrBinary:
		return h.ctr(strings.TrimPrefix(args, "--namespace k8s.io "))
	case "ip":
		return h.ip(c.Args)
	case "tc":
		return h.tc(c.Args)
	}
	for _, b := range iptablesBackends {
		switch c.Name {
		case b.save():
			return ok(h.iptSave(b.Name))
		case b.restore():
			if args != "--noflush --wait" {
				h.violation("%s without --noflush: %s", c.Name, args)
			}
			return h.iptRestore(b.Name, string(c.Stdin))
		}
	}
	h.violation("unexpected command %s", c)
	return fail("unknown command")
}

// failing 返回 failures 里与命令 cmd（Command.String()）匹配的一项。
func (h *fakeHost) failing(cmd string) (string, bool) {
	for prefix, stderr := range h.failures {
		if strings.HasPrefix(cmd, prefix) {
			return stderr, true
		}
	}
	return "", false
}

// kubeadmReset 照 kubeadm reset 的 cleanup-node 阶段（cmd/kubeadm/app/cmd/phases/reset/cleanupnode.go）
// 改变主机：先停 kubelet（停不下只告警，照样往下做）；解析 /var/lib/kubelet 的符号链接，逐个卸载它下面
// 的挂载点（普通卸载，读 /proc/mounts 的每一行）；有一个卸不掉时这一阶段报错，什么都不删；都卸掉了就
// 清空 /var/lib/kubelet、/etc/kubernetes/manifests、/etc/kubernetes/pki（目录本身留下），删 kubeadm 写的
// kubeconfig。它不知道哪些是本地卷：本地卷落在 /var/lib/kubelet 里，目录里的数据被删，挂载的被卸载、
// 挂载点被删（所以 BuildPlan 拒绝那样的本地卷，TestRunReentryKeepsLocalVolumeData）。etcd 的数据目录与
// /etc/kubernetes/tmp 不模拟：前者要先从集群摘除成员，后者测试里没有。
func (h *fakeHost) kubeadmReset() (Output, error) {
	if _, failing := h.failing("systemctl stop " + kubeletUnit); !failing {
		h.kubeletActive = false
	}
	rootReal, err := filepath.EvalSymlinks(h.root)
	if err != nil {
		h.t.Fatal(err)
	}
	kubeletReal, err := filepath.EvalSymlinks(filepath.Join(h.root, kubeletDir))
	if err == nil {
		dir := "/" + strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(kubeletReal, rootReal)), "/")
		var failed []string
		for _, m := range slices.Clone(h.mounts) {
			if !strings.HasPrefix(m.Point, dir+"/") {
				continue
			}
			// hang：真的 kubeadm 卡在这里，直到它的时限（DefaultKubeadmResetTimeout）到了被杀掉。
			if h.stuck[m.Point] || h.busy[m.Point] || h.hang[m.Point] != nil {
				failed = append(failed, m.Point)
				continue
			}
			for j := len(h.mounts) - 1; j >= 0; j-- {
				if h.mounts[j].Point == m.Point {
					h.mounts = slices.Delete(h.mounts, j, j+1)
					break
				}
			}
		}
		if len(failed) > 0 {
			return fail(`error execution phase cleanup-node: could not unmount mounted directories in "/var/lib/kubelet": failed to unmount ` + strings.Join(failed, ", "))
		}
		h.cleanDir(kubeletReal)
	}
	for _, d := range []string{"/etc/kubernetes/manifests", "/etc/kubernetes/pki"} {
		h.cleanDir(filepath.Join(h.root, d))
	}
	for _, f := range []string{"admin.conf", "super-admin.conf", "kubelet.conf", "bootstrap-kubelet.conf", "controller-manager.conf", "scheduler.conf"} {
		_ = os.Remove(filepath.Join(h.root, "/etc/kubernetes", f))
	}
	return ok("[reset] Deleting contents of directories: [/etc/kubernetes/manifests /var/lib/kubelet /etc/kubernetes/pki]\n")
}

// cleanDir 删目录里的东西、留下目录（kubeadm 的 CleanDir：os.RemoveAll 每一项，会跨文件系统）。
func (h *fakeHost) cleanDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *fakeHost) crictl(args string) (Output, error) {
	switch args {
	case "rmp --force --all":
		for _, s := range h.sandboxes {
			h.ctrContainers = slices.DeleteFunc(h.ctrContainers, func(c string) bool { return strings.HasPrefix(c, s) })
		}
		h.sandboxes, h.containers = nil, nil
		if h.kubeletActive && h.kubeletRecreates {
			h.sandboxes = slices.Clone(h.staticPods)
		}
		return ok("")
	case "ps --all --quiet":
		return ok(strings.Join(h.containers, "\n"))
	case "pods --quiet":
		return ok(strings.Join(h.sandboxes, "\n"))
	}
	h.violation("unexpected crictl %s", args)
	return fail("unknown")
}

func (h *fakeHost) systemctl(args string) (Output, error) {
	switch args {
	case "stop kubelet.service":
		h.kubeletActive = false
		return ok("")
	case "is-active kubelet.service":
		if h.kubeletActive {
			return ok("active\n")
		}
		return Output{Stdout: []byte("inactive\n")}, exitErr{3}
	case "restart containerd.service":
		h.containerdRuns++
		return ok("")
	}
	h.violation("unexpected systemctl %s", args)
	return fail("unknown")
}

func (h *fakeHost) ctr(args string) (Output, error) {
	f := strings.Fields(args)
	switch {
	case args == "containers list --quiet":
		return ok(strings.Join(h.ctrContainers, "\n"))
	case len(f) == 5 && strings.Join(f[:4], " ") == "tasks kill --signal SIGKILL":
		return ok("")
	case len(f) == 4 && strings.Join(f[:3], " ") == "tasks delete --force":
		return ok("")
	case len(f) == 3 && strings.Join(f[:2], " ") == "containers delete":
		if !slices.Contains(h.ctrContainers, f[2]) {
			return fail("ctr: container \"" + f[2] + "\" not found")
		}
		h.ctrContainers = slices.DeleteFunc(h.ctrContainers, func(c string) bool { return c == f[2] })
		return ok("")
	case args == "images list --quiet":
		return ok(strings.Join(h.images, "\n"))
	case strings.HasPrefix(args, "images delete "):
		// 名字原样是一个参数（可以带空格），所以不按 f 切。
		ref := strings.TrimPrefix(args, "images delete ")
		if strings.HasPrefix(ref, "-") {
			h.violation("ctr images delete with an option-like name %q", ref)
		}
		if !slices.Contains(h.images, ref) {
			return fail("ctr: image \"" + ref + "\": not found")
		}
		h.images = slices.DeleteFunc(h.images, func(i string) bool { return i == ref })
		return ok("")
	case args == "content list --quiet":
		return ok(strings.Join(h.blobs, "\n"))
	case args == "leases list --quiet":
		return ok(strings.Join(h.leases, "\n"))
	case len(f) == 4 && strings.Join(f[:3], " ") == "leases create --id":
		if slices.Contains(h.leases, f[3]) {
			return fail("ctr: lease \"" + f[3] + "\": already exists")
		}
		h.leases = append(h.leases, f[3])
		return ok(f[3] + "\n")
	case (len(f) == 3 && strings.Join(f[:2], " ") == "leases delete") || (len(f) == 4 && strings.Join(f[:3], " ") == "leases delete --sync"):
		id := f[len(f)-1]
		if !slices.Contains(h.leases, id) {
			return fail("ctr: lease \"" + id + "\": not found")
		}
		h.leases = slices.DeleteFunc(h.leases, func(l string) bool { return l == id })
		if len(f) == 4 {
			h.collectGarbage()
		}
		return ok("")
	}
	h.violation("unexpected ctr %s", args)
	return fail("unknown")
}

// collectGarbage 是 containerd 的垃圾回收：没有镜像或租约引用的 blob 删掉。
func (h *fakeHost) collectGarbage() {
	h.gcRuns++
	var refs []string
	for _, i := range h.images {
		refs = append(refs, h.imageBlobs[i]...)
	}
	for _, l := range h.leases {
		refs = append(refs, h.leaseBlobs[l]...)
	}
	h.blobs = slices.DeleteFunc(h.blobs, func(b string) bool { return !slices.Contains(refs, b) })
}

func (h *fakeHost) ip(a []string) (Output, error) {
	s := strings.Join(a, " ")
	switch {
	case s == "-json netns list":
		var out []map[string]any
		for _, n := range h.netns {
			out = append(out, map[string]any{"name": n})
		}
		if len(out) == 0 {
			return ok("") // 没有命名空间时 ip -j netns list 什么也不打印
		}
		return jsonOut(out)
	case len(a) == 3 && a[0] == "netns" && a[1] == "delete":
		if !slices.Contains(h.netns, a[2]) {
			return fail("Cannot remove namespace file \"/run/netns/" + a[2] + "\": No such file or directory")
		}
		h.netns = slices.DeleteFunc(h.netns, func(n string) bool { return n == a[2] })
		return ok("")
	case s == "-json link show":
		out := []map[string]any{}
		for i, l := range h.links {
			o := map[string]any{"ifindex": i + 1, "ifname": l.name, "flags": []string{"UP"}, "mtu": 1500}
			switch len(l.xdp) {
			case 0:
			case 1:
				o["xdp"] = map[string]any{"mode": l.xdp[0].Mode, "prog": map[string]any{"id": 40 + i, "name": l.xdp[0].Name, "tag": "0011223344556677", "jited": 1}}
			default:
				var att []map[string]any
				for _, x := range l.xdp {
					att = append(att, map[string]any{"mode": x.Mode, "prog": map[string]any{"id": 50 + i, "name": x.Name}})
				}
				o["xdp"] = map[string]any{"mode": xdpAttachedMulti, "attached": att}
			}
			out = append(out, o)
		}
		return jsonOut(out)
	case len(a) == 6 && a[0] == "link" && a[1] == "set" && a[2] == "dev" && a[5] == "off":
		i := slices.IndexFunc(h.links, func(l fakeLink) bool { return l.name == a[3] })
		if i < 0 {
			return fail("Cannot find device \"" + a[3] + "\"")
		}
		before := len(h.links[i].xdp)
		h.links[i].xdp = slices.DeleteFunc(h.links[i].xdp, func(x XDPAttachment) bool { kw, _ := xdpOffKeyword(x.Mode); return kw == a[4] })
		if len(h.links[i].xdp) == before {
			h.violation("xdp off on %s with no %s program", a[3], a[4])
		}
		return ok("")
	case len(a) == 4 && a[0] == "link" && a[1] == "delete" && a[2] == "dev":
		i := slices.IndexFunc(h.links, func(l fakeLink) bool { return l.name == a[3] })
		if i < 0 {
			return fail("Cannot find device \"" + a[3] + "\"")
		}
		peer := h.links[i].peer
		h.links = slices.DeleteFunc(h.links, func(l fakeLink) bool { return l.name == a[3] || (peer != "" && l.name == peer) })
		return ok("")
	case len(a) == 4 && a[0] == "-json" && a[2] == "rule" && a[3] == "show":
		out := []map[string]any{}
		for _, r := range h.rules {
			if r.Family == a[1] {
				out = append(out, map[string]any{"priority": r.Priority, "src": "all", "table": r.Table})
			}
		}
		return jsonOut(out)
	case len(a) == 5 && a[1] == "rule" && a[2] == "delete" && a[3] == "pref":
		pref, _ := strconv.Atoi(a[4])
		i := slices.IndexFunc(h.rules, func(r Rule) bool { return r.Family == a[0] && r.Priority == pref })
		if i < 0 {
			return fail("RTNETLINK answers: No such file or directory")
		}
		h.rules = slices.Delete(h.rules, i, i+1)
		return ok("")
	case len(a) == 6 && a[0] == "-json" && a[2] == "route" && a[3] == "show" && a[4] == "table":
		key := a[1] + " " + a[5]
		if !h.tables[key] {
			return fail("Error: ipv4: FIB table does not exist.\nDump terminated")
		}
		out := []map[string]any{}
		for i := range h.routes[key] {
			out = append(out, map[string]any{"dst": fmt.Sprintf("10.0.%d.0/24", i), "dev": "cilium_host"})
		}
		return jsonOut(out)
	case len(a) == 5 && a[1] == "route" && a[2] == "flush" && a[3] == "table":
		switch a[4] {
		case "0", "253", "254", "255", "main", "local", "default":
			h.violation("flush of system route table %s", a[4])
		}
		h.routes[a[0]+" "+a[4]] = 0
		return ok("")
	case s == "-json -4 address show":
		out := []map[string]any{}
		byLink := map[string][]map[string]any{}
		var order []string
		for _, ad := range h.addrs {
			if !slices.Contains(order, ad.Link) {
				order = append(order, ad.Link)
			}
			byLink[ad.Link] = append(byLink[ad.Link], map[string]any{"family": "inet", "local": ad.Prefix.Addr().String(), "prefixlen": ad.Prefix.Bits()})
		}
		for _, l := range order {
			out = append(out, map[string]any{"ifname": l, "addr_info": byLink[l]})
		}
		return jsonOut(out)
	case len(a) == 5 && a[0] == "address" && a[1] == "delete" && a[3] == "dev":
		pfx := netip.MustParsePrefix(a[2])
		i := slices.IndexFunc(h.addrs, func(ad Address) bool { return ad.Link == a[4] && ad.Prefix == pfx })
		if i < 0 {
			return fail("RTNETLINK answers: Cannot assign requested address")
		}
		h.addrs = slices.Delete(h.addrs, i, i+1)
		return ok("")
	}
	h.violation("unexpected ip %s", s)
	return fail("unknown")
}

func (h *fakeHost) tc(a []string) (Output, error) {
	s := strings.Join(a, " ")
	switch {
	case s == "-json qdisc show":
		out := []map[string]any{{"kind": "noqueue", "handle": "0:", "dev": "lo", "root": true}}
		names := make([]string, 0, len(h.qdiscs))
		for d := range h.qdiscs {
			names = append(names, d)
		}
		slices.Sort(names)
		for _, d := range names {
			out = append(out, map[string]any{"kind": h.qdiscs[d], "handle": "ffff:", "dev": d, "parent": "ffff:fff1"})
		}
		return jsonOut(out)
	case len(a) == 6 && a[0] == "-json" && a[1] == "filter" && a[2] == "show" && a[3] == "dev":
		if _, ok := h.qdiscs[a[4]]; !ok {
			return fail("Cannot find device \"" + a[4] + "\"")
		}
		out := []map[string]any{}
		for _, f := range h.filters {
			if f.Dev != a[4] || f.Direction != a[5] {
				continue
			}
			out = append(out, map[string]any{"protocol": f.Protocol, "pref": f.Pref, "kind": "bpf", "chain": f.Chain})
			out = append(out, map[string]any{"protocol": f.Protocol, "pref": f.Pref, "kind": "bpf", "chain": f.Chain,
				"options": map[string]any{"handle": f.Handle, "bpf_name": f.BPFName, "direct-action": true,
					"prog": map[string]any{"id": 7, "name": f.ProgName, "tag": "8899aabbccddeeff", "jited": 1}}})
		}
		return jsonOut(out)
	case len(a) >= 12 && a[0] == "filter" && a[1] == "delete" && a[2] == "dev":
		if a[len(a)-1] != "bpf" || !slices.Contains(a, "pref") || !slices.Contains(a, "handle") {
			h.violation("tc filter delete without pref, handle and kind: %s", s)
		}
		dev, dir, proto, pref, handle := a[3], a[4], a[6], a[8], a[len(a)-2]
		i := slices.IndexFunc(h.filters, func(f TCFilter) bool {
			return f.Dev == dev && f.Direction == dir && f.Protocol == proto && strconv.Itoa(f.Pref) == pref && f.Handle == handle
		})
		if i < 0 {
			return fail("Error: Filter with specified priority/protocol not found.")
		}
		h.filters = slices.Delete(h.filters, i, i+1)
		return ok("")
	}
	h.violation("unexpected tc %s", s)
	return fail("unknown")
}

func (h *fakeHost) iptSave(backend string) string {
	var b strings.Builder
	b.WriteString("# Generated by " + backend + "-save v1.8.10 (nf_tables)\n")
	names := make([]string, 0, len(h.ipt[backend]))
	for n := range h.ipt[backend] {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		t := h.ipt[backend][n]
		b.WriteString("*" + n + "\n")
		for _, c := range t.chains {
			policy := "-"
			if c.Builtin {
				policy = "ACCEPT"
			}
			b.WriteString(":" + c.Name + " " + policy + " [0:0]\n")
		}
		for _, r := range t.rules {
			b.WriteString(r + "\n")
		}
		b.WriteString("COMMIT\n")
	}
	return b.String()
}

// iptRestore 按 iptables-restore --noflush 的语义执行输入，每张表原子地生效：有一行失败整张表不变。
func (h *fakeHost) iptRestore(backend, input string) (Output, error) {
	var cur string
	var work *fakeTable
	for i, line := range strings.Split(strings.TrimSuffix(input, "\n"), "\n") {
		f := strings.Fields(line)
		switch {
		case strings.HasPrefix(line, "*"):
			cur = line[1:]
			orig := h.iptTable(backend, cur)
			work = &fakeTable{chains: slices.Clone(orig.chains), rules: slices.Clone(orig.rules)}
		case line == "COMMIT":
			*h.iptTable(backend, cur) = *work
			work = nil
		case work == nil:
			return fail(fmt.Sprintf("iptables-restore: line %d failed: outside a table", i+1))
		case len(f) == 1 && (f[0] == "-F" || f[0] == "-X" || f[0] == "-Z"):
			h.violation("whole-table %s on %s/%s", f[0], backend, cur)
			return fail("refusing")
		case f[0] == "-D":
			spec := "-A " + strings.TrimPrefix(line, "-D ")
			j := slices.Index(work.rules, spec)
			if j < 0 {
				return fail(fmt.Sprintf("iptables-restore: line %d failed: Bad rule (does a matching rule exist in that chain?)", i+1))
			}
			work.rules = slices.Delete(work.rules, j, j+1)
		case f[0] == "-F" && len(f) == 2:
			c := slices.IndexFunc(work.chains, func(ch iptChain) bool { return ch.Name == f[1] })
			if c < 0 {
				return fail(fmt.Sprintf("iptables-restore: line %d failed: No chain/target/match by that name.", i+1))
			}
			if work.chains[c].Builtin {
				h.violation("flush of built-in chain %s/%s/%s", backend, cur, f[1])
			}
			work.rules = slices.DeleteFunc(work.rules, func(r string) bool { return strings.Fields(r)[1] == f[1] })
		case f[0] == "-X" && len(f) == 2:
			c := slices.IndexFunc(work.chains, func(ch iptChain) bool { return ch.Name == f[1] })
			if c < 0 || work.chains[c].Builtin {
				return fail(fmt.Sprintf("iptables-restore: line %d failed: No chain/target/match by that name.", i+1))
			}
			for _, r := range work.rules {
				rf, _ := tokenizeRule(r)
				if rf[1] == f[1] || ruleTarget(rf) == f[1] {
					return fail(fmt.Sprintf("iptables-restore: line %d failed: Directory not empty / chain in use", i+1))
				}
			}
			work.chains = slices.Delete(work.chains, c, c+1)
		default:
			h.violation("unexpected restore line %q", line)
			return fail("unexpected")
		}
	}
	if work != nil {
		return fail("iptables-restore: COMMIT expected")
	}
	return ok("")
}

// fakeMounter 是 fakeHost 的挂载表。
type fakeMounter struct{ h *fakeHost }

func (m fakeMounter) Mounts() ([]Mount, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	return slices.Clone(m.h.mounts), nil
}

func (m fakeMounter) Unmount(target string, detach bool) error {
	h := m.h
	h.mu.Lock()
	h.cmds = append(h.cmds, Command{Name: "umount2", Args: []string{target, strconv.FormatBool(detach)}})
	if ch := h.hang[target]; ch != nil {
		h.mu.Unlock()
		<-ch
		return fmt.Errorf("unmount %s: %w", target, syscall.EBUSY)
	}
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.mounts, func(mt Mount) bool { return mt.Point == target })
	if i < 0 {
		return fmt.Errorf("unmount %s: %w", target, syscall.EINVAL)
	}
	if h.stuck[target] || (h.busy[target] && !detach) {
		return fmt.Errorf("unmount %s: %w", target, syscall.EBUSY)
	}
	// 叠加的挂载：卸掉最上面的一层。
	for j := len(h.mounts) - 1; j >= 0; j-- {
		if h.mounts[j].Point == target {
			h.mounts = slices.Delete(h.mounts, j, j+1)
			break
		}
	}
	return nil
}
