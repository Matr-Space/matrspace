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
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"matrspace.com/matrspace/internal/hostagent/inventory"
)

func runPlan(t *testing.T, h *fakeHost, p *Plan, mod ...func(*Env)) (*Report, []Change) {
	t.Helper()
	env := h.env()
	var changes []Change
	env.OnChange = func(c Change) { changes = append(changes, c) }
	for _, m := range mod {
		m(&env)
	}
	rep, err := Run(context.Background(), env, p)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep, changes
}

func assertNoViolations(t *testing.T, h *fakeHost) {
	t.Helper()
	for _, v := range h.violations {
		t.Errorf("violation: %s", v)
	}
	// 从不整表清空：没有不带链名的 -F/-X，没有不带 --noflush 的 restore，没有 nft 整表操作，没有
	// 不带优先级与句柄的 tc filter del（fakeHost 另把这些记为越界）。
	for _, c := range h.commands() {
		f := strings.Fields(c)
		if strings.HasPrefix(f[0], "nft") || slices.Contains(f, "-F") || slices.Contains(f, "-X") || slices.Contains(f, "--flush") {
			t.Errorf("whole-table command: %s", c)
		}
	}
}

func hasChange(cs []Change, event, kind, name string) bool {
	return slices.Contains(cs, Change{Event: event, Kind: kind, Name: name})
}

// TestRunReentry：一台跑过 Cilium 的控制面节点做 Reset(Reentry)：平台与 Cilium 留下的东西都删掉，
// 白名单之外的东西（管理员的文件、接口、规则、链、XDP、tc 过滤器、网络命名空间）、保留的类别、镜像、
// 已落盘的制品与本地卷原样留下；没有残留。
func TestRunReentry(t *testing.T) {
	h := ciliumNode(t)
	rep, changes := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if err := rep.Err(); err != nil {
		t.Fatalf("Reset(Reentry) failed: %v\nsteps: %+v", err, rep.Steps)
	}
	assertNoViolations(t, h)

	for _, p := range []string{
		"/etc/kubernetes/admin.conf", "/etc/kubernetes/manifests", "/etc/kubernetes/pki", "/etc/kubernetes/super-admin.conf",
		"/etc/kubernetes/matrspace/audit-policy.yaml", "/var/lib/kubelet", "/var/lib/etcd", "/run/kubeadm", "/run/cluster-api",
		"/etc/containerd/certs.d/hub.example.test:8443",
		"/etc/cni/net.d/05-cilium.conflist", "/etc/cni/net.d/10-flannel.conflist.cilium_bak", "/opt/cni/bin/cilium-cni",
		"/etc/sysctl.d/99-zzz-override_cilium.conf", "/var/lib/cilium", "/run/cilium",
		"/sys/fs/bpf/cilium", "/sys/fs/bpf/tc/globals/cilium_calls_00001", "/sys/fs/bpf/tc/globals/cilium_lb4_services_v2",
	} {
		if h.exists(p) {
			t.Errorf("%s survived Reset(Reentry)", p)
		}
	}
	for p, content := range foreignFiles {
		if got := h.read(p); got != content {
			t.Errorf("%s changed: %q", p, got)
		}
	}
	if got := h.read("/etc/hosts"); got != hostsFile {
		t.Errorf("/etc/hosts changed (the managed block is a PreflightFix): %q", got)
	}
	if !h.exists("/etc/kubernetes/matrspace") {
		t.Error("/etc/kubernetes/matrspace was removed")
	}
	assertPodLogsRemoved(t, h)
	if h.verified != nil {
		t.Errorf("Reentry ran the local-volume re-check: %v", h.verified)
	}

	// 容器与 Pod：第一遍删完 kubelet 又重建了静态 Pod 的沙箱，停 kubelet 之后的第二遍删掉它们。
	if len(h.sandboxes) != 0 || len(h.containers) != 0 || len(h.ctrContainers) != 0 || h.kubeletActive {
		t.Errorf("sandboxes %v, containers %v, ctr containers %v, kubelet active %v", h.sandboxes, h.containers, h.ctrContainers, h.kubeletActive)
	}
	if !slices.Equal(h.images, []string{"registry.k8s.io/pause:3.10.1", "registry.k8s.io/kube-apiserver:v1.36.8", "docker.io/library/site-tool:1"}) {
		t.Errorf("images = %v; Reentry keeps images", h.images)
	}
	// 重入不碰镜像、租约与内容库，也不做垃圾回收（RFC 0004 §11.2 “containerd 的镜像：重入 保留”）。
	if len(h.blobs) != 8 || h.gcRuns != 0 {
		t.Errorf("blobs = %v, %d garbage collections; Reentry keeps the content store", h.blobs, h.gcRuns)
	}
	for _, c := range h.commands() {
		if strings.Contains(c, " images ") || strings.Contains(c, " leases ") || strings.Contains(c, " content ") {
			t.Errorf("Reentry ran %s", c)
		}
	}
	if h.containerdRuns != 1 {
		t.Errorf("containerd restarted %d times", h.containerdRuns)
	}

	// 网络。
	if !slices.Equal(h.netns, []string{"site-blue"}) {
		t.Errorf("netns = %v", h.netns)
	}
	var links []string
	for _, l := range h.links {
		links = append(links, l.name)
		if l.name == "eth1" && (len(l.xdp) != 1 || l.xdp[0].Name != "site_xdp_fw") {
			t.Errorf("eth1 XDP = %v; another program's XDP must stay", l.xdp)
		}
	}
	if !slices.Equal(links, []string{"lo", "eth0", "eth1", "br-site"}) {
		t.Errorf("links = %v", links)
	}
	if len(h.filters) != 1 || h.filters[0].ProgName != "site_ingress" {
		t.Errorf("tc filters = %+v; only the site filter must stay", h.filters)
	}
	var prefs []int
	for _, r := range h.rules {
		if r.Family == "-4" {
			prefs = append(prefs, r.Priority)
		}
	}
	if !slices.Equal(prefs, []int{0, 100, 32766, 32767}) {
		t.Errorf("IPv4 rule priorities = %v", prefs)
	}
	if h.routes["-4 2004"] != 0 || h.routes["-4 2005"] != 0 || h.routes["-4 100"] != 3 {
		t.Errorf("routes = %v", h.routes)
	}
	var addrs []string
	for _, a := range h.addrs {
		addrs = append(addrs, a.Prefix.String()+"@"+a.Link)
	}
	if !slices.Equal(addrs, []string{"127.0.0.1/8@lo", "192.0.2.11/24@eth0", "10.0.0.21/32@cilium_host"}) {
		t.Errorf("addresses = %v", addrs)
	}

	// iptables：Cilium 与 kubelet 的链连同跳转一起删掉，管理员的链与它的跳转留下。
	for _, c := range [][3]string{
		{"iptables", "filter", "CILIUM_INPUT"}, {"iptables", "filter", "CILIUM_FORWARD"}, {"iptables", "filter", "KUBE-FIREWALL"},
		{"iptables", "nat", "CILIUM_POST_nat"}, {"iptables", "nat", "CILIUM_PRE_nat"}, {"iptables", "mangle", "KUBE-KUBELET-CANARY"},
		{"ip6tables", "mangle", "KUBE-KUBELET-CANARY"}, {"iptables-legacy", "filter", "CILIUM_INPUT"},
	} {
		if h.hasChain(c[0], c[1], c[2]) {
			t.Errorf("chain %v survived", c)
		}
	}
	if !h.hasChain("iptables", "filter", "SITE-INPUT") || !h.hasChain("ip6tables", "filter", "SITE6-INPUT") {
		t.Error("an admin chain was removed")
	}
	if got := h.ipt["iptables"]["filter"].rules; !slices.Equal(got, []string{"-A SITE-INPUT -p tcp --dport 22 -j ACCEPT", "-A INPUT -i eth0 -j SITE-INPUT"}) {
		t.Errorf("filter rules = %q", got)
	}

	// 挂载：叠加的 cgroup2 卸了两层；kubelet 的卷挂载卸掉；本地卷的挂载与别的挂载不动。
	var points []string
	for _, m := range h.mounts {
		points = append(points, m.Point)
	}
	if !slices.Equal(points, []string{"/", "/sys/fs/bpf", "/run", "/run/netns/cni-1111", "/run/netns/cilium-health", testLocalVol}) {
		t.Errorf("mounts = %v", points)
	}

	// 本地审计的改动记录。
	for _, c := range []Change{
		{EventFileDelete, "", "/etc/cni/net.d/05-cilium.conflist"},
		{EventFileDelete, "", "/run/cilium"},
		{EventNetRule, "iptables-chain", "iptables/nat/CILIUM_POST_nat"},
		{EventNetRule, "iptables-chain", "iptables-legacy/filter/CILIUM_INPUT"},
		{EventNetRule, "link", "cilium_host"},
		{EventNetRule, "address", "192.0.2.5/32 dev eth0"},
		{EventNetRule, "mount", "/run/cilium/cgroupv2"},
		{EventNetRule, "netns", "cni-1111"},
		{EventNetRule, "ip-rule", "-4 pref 9"},
		{EventNetRule, "route-table", "-4 table 2004"},
		{EventNetRule, "xdp-program", "cilium_host cil_xdp_entry"},
		{EventFileDelete, "", "/var/log/pods/team-a_secret-app-7d9f_uid-b"},
		{EventFileDelete, "", "/var/log/containers/secret-app-7d9f_team-a_app-0123abcd.log"},
	} {
		if !hasChange(changes, c.Event, c.Kind, c.Name) {
			t.Errorf("no change event %+v", c)
		}
	}
	for _, c := range changes {
		if strings.Contains(c.Name, "site") || strings.Contains(c.Name, "matr-hostagent") || strings.Contains(c.Name, testLocalVol) {
			t.Errorf("change outside the whitelist: %+v", c)
		}
	}

	// 步骤按 lc §9.7.6 的顺序，重入没有回收的三步。
	var steps []Step
	for _, s := range rep.Steps {
		steps = append(steps, s.Step)
	}
	want := []Step{StepRemovePods, StepKubeadmReset, StepStopKubelet, StepRemoveContainers, StepNetNamespaces, StepTCAndXDP, StepBPFFS,
		StepMounts, StepPolicyRouting, StepLinks, StepVIPAddresses, StepCNIFiles, StepIPTables, StepKubeadmFiles, StepPodLogs, StepRestartContainerd}
	if !slices.Equal(steps, want) {
		t.Errorf("steps = %v", steps)
	}
	if s := rep.Summary(); s != "Reset(Reentry): all steps done, no residue" {
		t.Errorf("Summary = %q", s)
	}
}

// TestRunReclaim：回收另删 containerd k8s.io 名字空间里的全部镜像（登记的与没登记的都删，S16）并同步
// 做垃圾回收、删登记的已落盘制品与本地卷里的内容（目录本身与挂载留下）；没登记的制品、agent 的状态、
// 白名单之外的文件照样留下。本地卷先经调用方的 D-04 再校验。
func TestRunReclaim(t *testing.T) {
	h := ciliumNode(t)
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if err := rep.Err(); err != nil {
		t.Fatalf("Reset(Reclaim) failed: %v\nsteps: %+v", err, rep.Steps)
	}
	assertNoViolations(t, h)
	if len(h.verified) != 1 || !slices.Equal(h.verified[0], []string{testLocalVol}) {
		t.Errorf("VerifyLocalVolumes calls = %v", h.verified)
	}
	// 白名单之外的文件：回收多出的几步（镜像、制品、本地卷）也不碰它们。只有本地卷里的内容与登记的
	// 制品 sha256-1111 例外。计划 XK27 的两处点名核对：GPU 的特征文件与容器工具包的配置片段。
	for _, p := range []string{"/etc/kubernetes/node-feature-discovery/features.d/gpu", "/etc/containerd/conf.d/99-nvidia.toml"} {
		if _, ok := foreignFiles[p]; !ok {
			t.Fatalf("foreignFiles lacks the XK27 path %s", p)
		}
	}
	for p, content := range foreignFiles {
		if strings.HasPrefix(p, testLocalVol+"/") || strings.HasPrefix(p, "/var/lib/matr-hostagent/artifacts/sha256-1111/") {
			continue
		}
		if !h.exists(p) {
			t.Errorf("%s removed by Reclaim", p)
			continue
		}
		if got := h.read(p); got != content {
			t.Errorf("%s changed by Reclaim: %q", p, got)
		}
	}
	if got := h.read("/etc/hosts"); got != hostsFile {
		t.Errorf("/etc/hosts changed (the managed block is a PreflightFix): %q", got)
	}
	assertPodLogsRemoved(t, h)
	if len(h.images) != 0 || len(h.blobs) != 0 || len(h.leases) != 0 || h.gcRuns != 1 {
		t.Errorf("images %v, blobs %v, leases %v, %d garbage collections; Reclaim removes every image and collects garbage once",
			h.images, h.blobs, h.leases, h.gcRuns)
	}
	if h.exists("/var/lib/matr-hostagent/artifacts/sha256-1111") {
		t.Error("the registered staged artifact survived Reclaim")
	}
	if !h.exists("/var/lib/matr-hostagent/artifacts/sha256-2222/unrelated") {
		t.Error("an unregistered directory under artifacts/ was removed")
	}
	if h.exists(testLocalVol+"/pv-a") || !h.exists(testLocalVol) {
		t.Error("Reclaim must empty the local volume and keep its directory")
	}
	for _, p := range []string{"/var/lib/matr-hostagent/state.json", "/var/lib/matr-hostagent/id/key.pem", "/var/lib/matr-hostagent/journal/000001.log", "/etc/matr-hostagent/config.json", "/etc/sysctl.d/99-kubernetes.conf"} {
		if !h.exists(p) {
			t.Errorf("%s removed by Reclaim", p)
		}
	}
	if !slices.Contains(h.mountPoints(), testLocalVol) {
		t.Error("the local volume was unmounted")
	}
	var steps []Step
	for _, s := range rep.Steps {
		steps = append(steps, s.Step)
	}
	if !slices.Equal(steps[len(steps)-4:], []Step{StepImages, StepStagedArtifacts, StepLocalVolumes, StepRestartContainerd}) {
		t.Errorf("steps = %v", steps)
	}
}

func (h *fakeHost) mountPoints() []string {
	var out []string
	for _, m := range h.mounts {
		out = append(out, m.Point)
	}
	return out
}

// TestRunIdempotent：第二次 Run 在已经清理过的主机上照样成功，而且不再删任何东西。
func TestRunIdempotent(t *testing.T) {
	h := ciliumNode(t)
	p := mustPlan(t, nodeOptions(t, Reentry))
	if rep, _ := runPlan(t, h, p); rep.Err() != nil {
		t.Fatal(rep.Err())
	}
	h.cmds = nil
	rep, changes := runPlan(t, h, p)
	if err := rep.Err(); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(changes) != 0 {
		t.Errorf("second run changed %+v", changes)
	}
	for _, c := range h.commands() {
		for _, verb := range []string{" delete", " flush", "-restore", " off"} {
			if strings.Contains(c, verb) && !strings.HasPrefix(c, "/usr/local/bin/ctr") {
				t.Errorf("second run ran %s", c)
			}
		}
	}
	assertNoViolations(t, h)
}

// TestRunCgroupStaysMounted：Cilium 的 cgroup2 卸不掉时，Mounts 一步失败，/run/cilium 里别的东西照样删，
// 挂载点本身不进去；残留扫描报告这个挂载，Reset 失败（lc §9.7.6 “keep /run/cilium if it stays mounted”）。
func TestRunCgroupStaysMounted(t *testing.T) {
	h := ciliumNode(t)
	h.stuck["/run/cilium/cgroupv2"] = true
	h.write("/run/cilium/cgroupv2/cgroup.procs", "1\n") // 主机 cgroup 树里的文件：绝不能删进去
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	err := rep.Err()
	if !errors.Is(err, ErrStepFailed) || !errors.Is(err, ErrResidue) {
		t.Fatalf("Err = %v", err)
	}
	if !h.exists("/run/cilium/cgroupv2/cgroup.procs") {
		t.Error("cleanup removed files inside a mounted cgroup2")
	}
	if h.exists("/run/cilium/cilium.pid") || h.exists("/run/cilium/state") {
		t.Error("the rest of /run/cilium was kept")
	}
	if !slices.Contains(rep.Residue, Finding{Check: "mount", Name: "/run/cilium/cgroupv2"}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	for _, s := range rep.Steps {
		switch s.Step {
		case StepMounts:
			if !strings.Contains(s.Error, "still mounted after 5 attempts") {
				t.Errorf("Mounts error = %q", s.Error)
			}
		case StepCNIFiles:
			if !strings.Contains(s.Error, "/run/cilium/cgroupv2 is a mount point inside /run/cilium") {
				t.Errorf("CNIFiles error = %q", s.Error)
			}
		}
	}
	// 每次尝试先普通卸载、再懒卸载。
	n := 0
	for _, c := range h.commands() {
		if strings.HasPrefix(c, "umount2 /run/cilium/cgroupv2") {
			n++
		}
	}
	if n != 2*maxUnmountAttempts {
		t.Errorf("%d unmount calls, want %d", n, 2*maxUnmountAttempts)
	}
	assertNoViolations(t, h)
}

// TestRunKubeletVolumeStaysMounted：kubelet 给 Pod 的本地卷做的绑定挂载卸不掉时，不能删进去（里面是
// 本地卷的数据），这一棵子树跳过，Reset 失败并列出残留。
func TestRunKubeletVolumeStaysMounted(t *testing.T) {
	h := ciliumNode(t)
	bind := "/var/lib/kubelet/pods/uid-1/volumes/kubernetes.io~local-volume/pv-a"
	h.stuck[bind] = true
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if got := h.read(bind + "/data.db"); got != "precious (seen through the bind mount)\n" {
		t.Errorf("data under the bind mount: %q", got)
	}
	if h.exists("/var/lib/kubelet/config.yaml") || h.exists("/var/lib/kubelet/pods/uid-1/etc-hosts") {
		t.Error("the rest of /var/lib/kubelet was kept")
	}
	if !slices.Contains(rep.Residue, Finding{Check: "tree", Name: bind}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	// kubelet 的卷挂载直接懒卸载（不先做可能卡在服务端上的普通卸载），每次一次调用。
	var calls []string
	for _, c := range h.commands() {
		if strings.HasPrefix(c, "umount2 "+bind+" ") {
			calls = append(calls, c)
		}
	}
	if len(calls) != maxUnmountAttempts || slices.ContainsFunc(calls, func(c string) bool { return !strings.HasSuffix(c, " true") }) {
		t.Errorf("unmount calls for the kubelet volume: %q", calls)
	}
}

// TestRunKubeletVolumeUnmountHangs：服务端不可达的 NFS 卷卸载时一直不返回：那一次卸载在 CommandTimeout
// 后算失败，不再重试，这棵子树跳过，Reset 失败而不是卡住（主机不会一直停在 Releasing）。
func TestRunKubeletVolumeUnmountHangs(t *testing.T) {
	h := ciliumNode(t)
	bind := "/var/lib/kubelet/pods/uid-1/volumes/kubernetes.io~local-volume/pv-a"
	release := make(chan struct{})
	h.hang[bind] = release
	t.Cleanup(func() { close(release) })
	p := mustPlan(t, nodeOptions(t, Reentry))
	env := h.env()
	env.CommandTimeout = time.Second
	type result struct {
		rep *Report
		err error
	}
	done := make(chan result, 1)
	go func() {
		rep, err := Run(context.Background(), env, p)
		done <- result{rep, err}
	}()
	var rep *Report
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("Run: %v", res.err)
		}
		rep = res.rep
	case <-time.After(10 * time.Second):
		t.Fatal("Run hangs on an unmount that never returns")
	}
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if got := h.read(bind + "/data.db"); got != "precious (seen through the bind mount)\n" {
		t.Errorf("data under the hanging mount: %q", got)
	}
	for _, s := range rep.Steps {
		if s.Step == StepKubeadmFiles && !strings.Contains(s.Error, "did not return in time") {
			t.Errorf("KubeadmFiles error = %q", s.Error)
		}
	}
	n := 0
	for _, c := range h.commands() {
		if strings.HasPrefix(c, "umount2 "+bind+" ") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d unmount calls after a timeout, want 1", n)
	}
}

// TestRunWorkloadsStillPresent：kubelet 停不下、容器删不掉，或 kubelet 在停下之后又被启动时，
// /var/lib/kubelet 里的东西与本地卷都不删（kubelet 可能在读挂载表之后再挂上卷；容器可能正往本地卷里写），
// 记为失败；别的树照样删。kubeadm reset 在这些用例里都失败（例如 API 不可达，它在 preflight 就停下），
// 不然它已经清空了 /var/lib/kubelet，看不出白名单这一步做了什么。
func TestRunWorkloadsStillPresent(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(h *fakeHost, e *Env)
		want string
	}{
		{"kubelet does not stop", func(h *fakeHost, _ *Env) {
			h.failures["systemctl stop kubelet.service"] = "Failed to stop kubelet.service: Access denied"
		}, "StopKubelet failed"},
		{"containers remain", func(h *fakeHost, _ *Env) {
			h.failures["/usr/local/bin/ctr --namespace k8s.io containers delete orphan-0001"] = "ctr: cannot delete a non stopped container"
		}, "RemoveContainers failed"},
		{"kubelet started again", func(h *fakeHost, e *Env) {
			e.Progress = func(step Step, _ string) {
				if step == StepKubeadmFiles {
					h.mu.Lock()
					h.kubeletActive = true
					h.mu.Unlock()
				}
			}
		}, "kubelet is active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := ciliumNode(t)
			h.failures["/usr/local/bin/kubeadm reset"] = "error execution phase preflight: couldn't create a Kubernetes client"
			rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)), func(e *Env) { tc.prep(h, e) })
			if !errors.Is(rep.Err(), ErrStepFailed) {
				t.Fatalf("Err = %v", rep.Err())
			}
			if !h.exists("/var/lib/kubelet/config.yaml") || !h.exists("/var/lib/kubelet/pods/uid-1/etc-hosts") {
				t.Error("/var/lib/kubelet was removed while kubelet or containers may still be present")
			}
			if got := h.read(testLocalVol + "/pv-a/data.db"); got != "precious\n" {
				t.Errorf("local volume wiped while kubelet or containers may still be present: %q", got)
			}
			if h.exists("/var/lib/etcd") || h.exists("/run/kubeadm") {
				t.Error("the other kubeadm trees were kept")
			}
			// Pod 日志同样不删：容器可能还在写，kubelet 可能还在建链接（S17）。
			for _, p := range podLogFiles {
				if !h.exists(p) {
					t.Errorf("%s was removed while kubelet or containers may still be present", p)
				}
			}
			for l := range kubeletLogLinks {
				if !h.exists(l) {
					t.Errorf("%s was removed while kubelet or containers may still be present", l)
				}
			}
			if !slices.ContainsFunc(rep.Residue, func(f Finding) bool { return f.Check == "pod-log" }) {
				t.Errorf("residue = %v; the pod logs left behind must be reported", rep.Residue)
			}
			for _, s := range rep.Steps {
				switch s.Step {
				case StepKubeadmFiles:
					if !strings.Contains(s.Error, "/var/lib/kubelet not removed: not run") || !strings.Contains(s.Error, tc.want) {
						t.Errorf("KubeadmFiles error = %q", s.Error)
					}
				case StepLocalVolumes:
					if !strings.Contains(s.Error, "local volumes not wiped: not run") || !strings.Contains(s.Error, tc.want) {
						t.Errorf("LocalVolumes error = %q", s.Error)
					}
				case StepPodLogs:
					if !strings.Contains(s.Error, "pod logs not removed: not run") || !strings.Contains(s.Error, tc.want) {
						t.Errorf("PodLogs error = %q", s.Error)
					}
				}
			}
		})
	}
}

// TestRunReentryKeepsLocalVolumeData：重入不动本地卷（RFC 0004 §11.2 “重入：本地卷的数据目录不动”，§11.3
// 不变量 3），目录里的数据与挂载都留下。BuildPlan 接受的位置都在假主机上跑一遍重入；/var/lib/kubelet 里的
// 会被 kubeadm reset 的 cleanup-node 卸载、清空（fakeHost 照它的行为），所以 BuildPlan 必须拒绝：把
// /var/lib/kubelet 从 localVolumeForbidden 里去掉，这个用例就会因为数据丢失而失败。
func TestRunReentryKeepsLocalVolumeData(t *testing.T) {
	for _, tc := range []struct {
		lv      string
		mounted bool
	}{
		{lv: "/data/vol2"},
		{lv: "/var/lib/local-volumes/vol2", mounted: true},
		{lv: "/var/lib/kubelet/local/vol2"},
		{lv: "/var/lib/kubelet/local/vol3", mounted: true},
	} {
		t.Run(tc.lv, func(t *testing.T) {
			h := ciliumNode(t)
			h.write(tc.lv+"/pv-b/data.db", "precious\n")
			if tc.mounted {
				h.mounts = append(h.mounts, Mount{Point: tc.lv, FSType: "xfs"})
			}
			o := nodeOptions(t, Reentry)
			o.LocalVolumes = append(o.LocalVolumes, tc.lv)
			p, err := BuildPlan(o)
			if err != nil {
				if under(tc.lv, kubeletDir) && errors.Is(err, ErrInvalidPlan) {
					return // 拒绝是对的（TestBuildPlanRejectsLocalVolume）；接受了就会在下面丢数据
				}
				t.Fatal(err)
			}
			rep, _ := runPlan(t, h, p)
			if err := rep.Err(); err != nil {
				t.Fatalf("Reset(Reentry): %v", err)
			}
			if !h.exists(tc.lv+"/pv-b/data.db") || h.read(tc.lv+"/pv-b/data.db") != "precious\n" {
				t.Errorf("Reentry lost the data in local volume %s", tc.lv)
			}
			if tc.mounted && !slices.Contains(h.mountPoints(), tc.lv) {
				t.Errorf("Reentry unmounted local volume %s", tc.lv)
			}
		})
	}
}

// TestRunForeignMountInCNIDir：CNI 目录里出现别人的挂载点时不卸载、不删进去。
func TestRunForeignMountInCNIDir(t *testing.T) {
	h := ciliumNode(t)
	h.mounts = append(h.mounts, Mount{Point: "/var/lib/cilium/site-data", FSType: "ext4"})
	h.write("/var/lib/cilium/site-data/keep", "k\n")
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if !errors.Is(rep.Err(), ErrStepFailed) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !h.exists("/var/lib/cilium/site-data/keep") || h.exists("/var/lib/cilium/bpf") {
		t.Error("cleanup entered a foreign mount, or kept the rest of /var/lib/cilium")
	}
	if !slices.Contains(h.mountPoints(), "/var/lib/cilium/site-data") {
		t.Error("cleanup unmounted a foreign mount")
	}
}

// TestRunTreeIsSymlink：kubelet 的目录是指向别处的符号链接时（D-04 不接受），白名单的删树不跟随、不删
// 链接。kubeadm reset 自己会跟随（它用 EvalSymlinks 解析 /var/lib/kubelet，清空链接指向的目录，fakeHost
// 照此模拟），这里让它失败，只看白名单这一步；这样的主机预检 D-04 就拒绝了。
func TestRunTreeIsSymlink(t *testing.T) {
	h := ciliumNode(t)
	h.failures["/usr/local/bin/kubeadm reset"] = "error execution phase preflight: couldn't create a Kubernetes client"
	h.write("/srv/kubelet/config.yaml", "x\n")
	if err := removeHostPath(h, "/var/lib/kubelet"); err != nil {
		t.Fatal(err)
	}
	h.mounts = slices.DeleteFunc(h.mounts, func(m Mount) bool { return strings.HasPrefix(m.Point, "/var/lib/kubelet/") })
	h.symlink("../../srv/kubelet", "/var/lib/kubelet")
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if !errors.Is(rep.Err(), ErrStepFailed) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !h.exists("/srv/kubelet/config.yaml") || !h.exists("/var/lib/kubelet") {
		t.Error("cleanup followed or removed the symbolic link")
	}
}

// TestRunReclaimLocalVolumeIsSymlink：回收时本地卷是符号链接（指向 /etc）就不清，Reset 失败。
func TestRunReclaimLocalVolumeIsSymlink(t *testing.T) {
	h := ciliumNode(t)
	h.mounts = slices.DeleteFunc(h.mounts, func(m Mount) bool { return m.Point == testLocalVol })
	if err := removeHostPath(h, testLocalVol); err != nil {
		t.Fatal(err)
	}
	h.symlink("../etc", testLocalVol)
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if !errors.Is(rep.Err(), ErrStepFailed) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !h.exists("/etc/admin-notes") {
		t.Error("Reclaim wiped through a symbolic link")
	}
	for _, s := range rep.Steps {
		if s.Step == StepLocalVolumes && !strings.Contains(s.Error, "not a directory") {
			t.Errorf("LocalVolumes error = %q", s.Error)
		}
	}
}

// TestRunHostsBlockInNodeConfig：登记在 NodeConfig 里的 hosts 段被删掉，别的行原样留下。
func TestRunHostsBlockInNodeConfig(t *testing.T) {
	h := ciliumNode(t)
	m := testManifest(t, inventory.Item{Kind: inventory.KindHostsBlock, Path: "/etc/hosts", Category: inventory.NodeConfig, Op: "ApplyNodeConfig#9"})
	rep, changes := runPlan(t, h, mustPlan(t, Options{Semantics: Reentry, Manifest: m}))
	for _, s := range rep.Steps {
		if s.Step == StepKubeadmFiles && s.Error != "" {
			t.Fatalf("KubeadmFiles: %s", s.Error)
		}
	}
	if got := h.read("/etc/hosts"); got != "127.0.0.1 localhost\n192.0.2.77 site.example.test\n" {
		t.Errorf("/etc/hosts = %q", got)
	}
	if !hasChange(changes, EventFileDelete, "", "/etc/hosts (managed block)") {
		t.Errorf("changes = %+v", changes)
	}
}

// TestRunToolsMissingAndBestEffort：没装的可选工具跳过并记说明；尽力而为的两步失败只记说明；主机关了
// IPv6 时 IPv6 一遍只记说明；没有 legacy 的表时不运行 iptables-legacy-save。
func TestRunToolsMissingAndBestEffort(t *testing.T) {
	h := ciliumNode(t)
	h.failures["/usr/local/bin/kubeadm reset"] = "error execution phase preflight: couldn't create a Kubernetes client"
	h.failures["ip -json -6 rule show"] = "RTNETLINK answers: Address family not supported by protocol"
	h.missing["ip6tables-save"] = true
	if err := removeHostPath(h, "/proc/net/ip_tables_names"); err != nil {
		t.Fatal(err)
	}
	delete(h.ipt, "iptables-legacy")
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if err := rep.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	notes := map[Step]string{}
	for _, s := range rep.Steps {
		notes[s.Step] = strings.Join(s.Notes, "; ")
	}
	for step, want := range map[Step]string{
		StepKubeadmReset:  "best effort",
		StepPolicyRouting: "IPv6 (best effort)",
		StepIPTables:      "ip6tables-save is not installed",
	} {
		if !strings.Contains(notes[step], want) {
			t.Errorf("%s notes = %q, want %q", step, notes[step], want)
		}
	}
	for _, c := range h.commands() {
		if strings.HasPrefix(c, "iptables-legacy") {
			t.Errorf("ran %s without legacy tables", c)
		}
	}
	// ip6tables 里的 kubelet 链读不到，也就没有删：残留扫描同样读不到（没有安装），不算残留。
}

// TestRunNoRuntime：没有装节点运行时与 kubeadm 的主机（例如 StageArtifacts 之前）上，相关步骤跳过。
func TestRunNoRuntime(t *testing.T) {
	h := ciliumNode(t)
	for _, n := range []string{"/usr/local/bin/crictl", "/usr/local/bin/ctr", "/usr/local/bin/kubeadm"} {
		h.missing[n] = true
	}
	h.sandboxes, h.containers, h.ctrContainers = nil, nil, nil
	if err := removeHostPath(h, "/usr/local/bin/containerd"); err != nil {
		t.Fatal(err)
	}
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if err := rep.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	if h.containerdRuns != 0 {
		t.Error("restarted containerd on a host without it")
	}
	for _, s := range rep.Steps {
		if (s.Step == StepRestartContainerd || s.Step == StepImages || s.Step == StepKubeadmReset) && len(s.Notes) == 0 {
			t.Errorf("%s has no note", s.Step)
		}
	}
}

// TestRunCommandFailureFailsStep：iptables-restore 失败时 IPTables 一步失败，后面的步骤照样执行，残留
// 扫描列出没删掉的链。
func TestRunCommandFailureFailsStep(t *testing.T) {
	h := ciliumNode(t)
	h.failures["iptables-restore"] = "iptables-restore: line 3 failed"
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !slices.Contains(rep.Residue, Finding{Check: "iptables-chain", Name: "iptables/filter/CILIUM_INPUT"}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	if h.exists("/var/lib/etcd") || h.containerdRuns != 1 {
		t.Error("later steps did not run after a failed step")
	}
	if !strings.Contains(rep.Summary(), "IPTables") {
		t.Errorf("Summary = %q", rep.Summary())
	}
}

// TestRunInterrupted：ctx 在中途取消时停下，后面的步骤与残留扫描都不做，Err 带着取消的原因。
func TestRunInterrupted(t *testing.T) {
	h := ciliumNode(t)
	ctx, cancel := context.WithCancel(context.Background())
	env := h.env()
	env.Progress = func(step Step, _ string) {
		if step == StepLinks {
			cancel()
		}
	}
	rep, err := Run(ctx, env, mustPlan(t, nodeOptions(t, Reentry)))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Interrupted || !errors.Is(rep.Err(), context.Canceled) || rep.Residue != nil {
		t.Fatalf("report = %+v, Err = %v", rep, rep.Err())
	}
	if last := rep.Steps[len(rep.Steps)-1].Step; last != StepLinks {
		t.Errorf("last step = %s", last)
	}
	if !h.exists("/var/lib/etcd") {
		t.Error("steps after the interruption ran")
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	h := ciliumNode(t)
	p := mustPlan(t, nodeOptions(t, Reentry))
	for _, tc := range []struct {
		name string
		env  Env
		p    *Plan
	}{
		{"nil plan", h.env(), nil},
		{"no executor", Env{Root: h.root}, p},
		{"relative root", Env{Root: "host", Exec: h}, p},
		{"unknown semantics", h.env(), &Plan{Semantics: "Wipe"}},
		{"Reclaim without the D-04 re-check", Env{Root: h.root, Exec: h, Mounter: fakeMounter{h}}, mustPlan(t, nodeOptions(t, Reclaim))},
		{"local volumes fail the D-04 re-check", Env{Root: h.root, Exec: h, Mounter: fakeMounter{h},
			VerifyLocalVolumes: func(_ context.Context, paths []string) error {
				return errors.New("D-04: " + paths[0] + " is not a mount point, a volume group or under the pool's data prefix")
			}}, mustPlan(t, nodeOptions(t, Reclaim))},
	} {
		if rep, err := Run(context.Background(), tc.env, tc.p); !errors.Is(err, ErrInvalidPlan) || rep != nil {
			t.Errorf("%s: Run = %v, %v", tc.name, rep, err)
		}
	}
	if len(h.commands()) != 0 {
		t.Errorf("commands ran: %v", h.commands())
	}
	if got := h.read(testLocalVol + "/pv-a/data.db"); got != "precious\n" {
		t.Errorf("local volume touched: %q", got)
	}
}

func TestReportSummaryLimit(t *testing.T) {
	r := &Report{Semantics: Reclaim}
	for i := range 400 {
		r.Residue = append(r.Residue, Finding{Check: "path", Name: strings.Repeat("残", 3) + "/" + strings.Repeat("x", i%17)})
	}
	s := r.Summary()
	if len(s) > maxSummary || !utf8.ValidString(s) || !strings.HasSuffix(s, "…") {
		t.Errorf("Summary is %d bytes, valid UTF-8 %v", len(s), utf8.ValidString(s))
	}
}

func TestStripManagedBlock(t *testing.T) {
	for _, tc := range []struct {
		in, out string
		changed bool
		bad     bool
	}{
		{in: "a\nb\n", out: "a\nb\n"},
		{in: "a\n# BEGIN matrspace-managed\n192.0.2.1 x\n# END matrspace-managed\nb\n", out: "a\nb\n", changed: true},
		{in: "# BEGIN matrspace-managed\r\nx\r\n# END matrspace-managed\r\nb", out: "b", changed: true},
		{in: "a\n# BEGIN matrspace-managed\nx\n", bad: true},
		{in: "  # BEGIN matrspace-managed\n", out: "  # BEGIN matrspace-managed\n"},
	} {
		out, changed, err := stripManagedBlock(tc.in)
		if (err != nil) != tc.bad || (!tc.bad && (out != tc.out || changed != tc.changed)) {
			t.Errorf("stripManagedBlock(%q) = %q, %v, %v", tc.in, out, changed, err)
		}
	}
}

// TestRunRejectsTamperedPlan：Run 不信任传进来的计划：改过的计划（多一棵树、去掉保留的位置、整片的名字、
// 删内置链、换掉本地卷）在执行任何命令之前被拒绝；原样序列化再读回的计划照常执行。
func TestRunRejectsTamperedPlan(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(p *Plan)
	}{
		{"extra tree", func(p *Plan) { p.Trees = append(p.Trees, Tree{Path: "/"}) }},
		{"no keep", func(p *Plan) { p.Keep = nil }},
		{"wildcard link", func(p *Plan) { p.Links = append(p.Links, "*") }},
		{"built-in chain", func(p *Plan) { p.IPTablesChains = append(p.IPTablesChains, "INPUT") }},
		{"unregistered file", func(p *Plan) { p.CNIFiles = append(p.CNIFiles, PathTarget{Path: "/etc/passwd"}) }},
		{"kubelet tree may unmount nothing else", func(p *Plan) { p.Trees[0].UnmountBelow = true }},
		{"local volume swapped", func(p *Plan) { p.LocalVolumes = []string{"/data/other"} }},
		{"removed item edited", func(p *Plan) { p.Removed[0].Path = "/etc/cni/net.d/*" }},
		{"semantics flipped", func(p *Plan) { p.Semantics = Reclaim }},
		{"pod log dir moved", func(p *Plan) { p.PodLogDir = "/" }},
		{"container log dir moved", func(p *Plan) { p.ContainerLogDir = "/etc" }},
		{"pod logs dropped", func(p *Plan) { p.PodLogDir, p.ContainerLogDir = "", "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := ciliumNode(t)
			p := mustPlan(t, nodeOptions(t, Reentry))
			tc.edit(p)
			if rep, err := Run(context.Background(), h.env(), p); !errors.Is(err, ErrInvalidPlan) || rep != nil {
				t.Fatalf("Run = %v, %v", rep, err)
			}
			if len(h.commands()) != 0 {
				t.Errorf("commands ran: %v", h.commands())
			}
		})
	}
	h := ciliumNode(t)
	data, err := json.Marshal(mustPlan(t, nodeOptions(t, Reentry)))
	if err != nil {
		t.Fatal(err)
	}
	var back Plan
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if rep, _ := runPlan(t, h, &back); rep.Err() != nil {
		t.Errorf("a plan read back from JSON: %v", rep.Err())
	}
}

// TestResidueRetriesCRI：containerd 刚重启、CRI 还不接受请求时，残留扫描重试，不把“查不到”当成残留。
func TestResidueRetriesCRI(t *testing.T) {
	h := ciliumNode(t)
	h.flaky["/usr/local/bin/crictl --runtime-endpoint unix:///run/containerd/containerd.sock ps --all"] = 2
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)), func(e *Env) { e.ProbeRetryInterval = time.Millisecond })
	if err := rep.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	h.flaky["/usr/local/bin/crictl --runtime-endpoint unix:///run/containerd/containerd.sock pods"] = probeAttempts
	rep, _ = runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)), func(e *Env) { e.ProbeRetryInterval = time.Millisecond })
	if len(rep.Residue) != 1 || rep.Residue[0].Check != "probe" {
		t.Errorf("residue = %v", rep.Residue)
	}
}
