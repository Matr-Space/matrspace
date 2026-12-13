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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
)

// 宿主二进制的来历（S-01，决定 L-16、T-2）：kubeadm 的预检要 PATH 里有 losetup、mount、cp（1.36、1.37
// 相同）；平台自己的动作要 iptables（重置时删 CILIUM_ 链，任一后端）与 iproute2 的 ip、tc（重置时删策略
// 路由、tc 过滤器）。CNI 要求的另由适配层给出（Cilium 以容器镜像运行时没有）。时间同步服务由 T-03 判。
var platformBinaries = []string{"losetup", "mount", "cp", "iptables", "ip", "tc"}

// 安装清单里预检要认的种类与类别（与 internal/hostagent/inventory 的取值相同）。
const (
	kindFile        = "File"
	kindDir         = "Dir"
	kindSystemdUnit = "SystemdUnit"
	kindModulesLoad = "ModulesLoad"
	kindSysctl      = "Sysctl"
	kindNMConfig    = "NMConfig"
	kindHostsBlock  = "HostsBlock"
	kindPackage     = "Package"
)

// RequiredBinaries 返回 S-01 要求的宿主二进制：平台的，加 CNI 适配层的。
func (e *Env) RequiredBinaries() []string {
	out := slices.Clone(platformBinaries)
	if c := e.Params.CNI; c != nil {
		for _, b := range c.HostBinaries {
			if !slices.Contains(out, b) {
				out = append(out, b)
			}
		}
	}
	return out
}

// MissingBinaries 返回 PATH（HostPath 的各目录）里找不到可执行文件的宿主二进制（S-01；修复按它装包）。
func MissingBinaries(e *Env) ([]string, error) {
	return memoize(e, "missing-binaries", func() ([]string, error) {
		var missing []string
		for _, b := range e.RequiredBinaries() {
			if strings.ContainsAny(b, "/ ") || b == "" {
				return nil, fmt.Errorf("invalid binary name %q", b)
			}
			if !e.onPath(b) {
				missing = append(missing, b)
			}
		}
		return missing, nil
	})
}

// onPath 报告 HostPath 的某个目录里是否有名为 name 的可执行普通文件（符号链接按目标判断）。
func (e *Env) onPath(name string) bool {
	for _, dir := range strings.Split(HostPath, ":") {
		st, err := fs.Stat(e.fsys(), strings.TrimPrefix(dir, "/")+"/"+name)
		if err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
			return true
		}
	}
	return false
}

func checkHostBinaries(_ context.Context, e *Env) Result {
	const id = "S-01"
	missing, err := MissingBinaries(e)
	if err != nil {
		return failed(id, err)
	}
	if len(missing) > 0 {
		return fixable(id, "missing-binaries", "not found in %s: %s (installable from the osrepo package)", HostPath, strings.Join(missing, ", "))
	}
	return pass(id, "binaries-present", "%s found", strings.Join(e.RequiredBinaries(), ", "))
}

func checkKubeletExecutes(ctx context.Context, e *Env) Result {
	const id = "S-02"
	p := e.Params.StagedKubelet
	if p == "" {
		return skipped(id, "not-staged", "kubelet is not staged yet (runs after StageArtifacts)")
	}
	if !path.IsAbs(p) || path.Clean(p) != p {
		return failed(id, fmt.Errorf("staged kubelet path %q is not a clean absolute path", p))
	}
	out, err := e.output(ctx, e.hostPath(p), "--version")
	if err != nil {
		return reject(id, "kubelet-not-executable", "staged kubelet does not run on this host (glibc or architecture): %v: %s", err, firstLine(out))
	}
	if !strings.HasPrefix(out, "Kubernetes v") {
		return reject(id, "kubelet-not-executable", "staged kubelet printed %q for --version", firstLine(out))
	}
	return pass(id, "kubelet-runs", "%s", firstLine(out))
}

// manifestHas 报告安装清单里是否有（种类, 路径）这一项。
func (e *Env) manifestHas(kind, p string) bool {
	return slices.ContainsFunc(e.Params.Manifest, func(it ManifestItem) bool { return it.Kind == kind && it.Path == p })
}

// manifestCovers 报告路径 p 是否由安装清单登记：本身登记了，或在登记的目录之下。
func (e *Env) manifestCovers(p string) bool {
	for _, it := range e.Params.Manifest {
		if strings.ContainsAny(it.Path, "*?") {
			continue
		}
		if it.Path == p || (it.Kind == kindDir && strings.HasPrefix(p, it.Path+"/")) {
			return true
		}
	}
	return false
}

// 旧集群残留的目录（S-03；RFC 0004 §6.2）。/etc/kubernetes/matrspace 是平台保留的配置目录（RFC 0004 §15.3）。
var residueDirs = []string{"/etc/kubernetes", "/var/lib/kubelet", "/var/lib/etcd"}

func checkOldCluster(ctx context.Context, e *Env) Result {
	const id = "S-03"
	if e.Params.Bound {
		return pass(id, "bound", "the host runs a platform node; its kubelet and data are the platform's")
	}
	var findings []string
	active, err := e.unitActive(ctx, "kubelet.service")
	if err != nil {
		return failed(id, err)
	}
	if active {
		findings = append(findings, "kubelet is running")
	}
	for _, d := range residueDirs {
		entries, err := fs.ReadDir(e.fsys(), strings.TrimPrefix(d, "/"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return failed(id, fmt.Errorf("read %s: %w", d, err))
		}
		var foreign []string
		for _, en := range entries {
			p := d + "/" + en.Name()
			if p == "/etc/kubernetes/matrspace" || e.manifestCovers(p) {
				continue
			}
			foreign = append(foreign, en.Name())
		}
		if len(foreign) > 0 {
			findings = append(findings, fmt.Sprintf("%s is not empty (%s)", d, list(foreign, 4)))
		}
	}
	used, err := e.portsInUse([]Port{{Number: 6443, Protocol: "tcp"}, {Number: 10250, Protocol: "tcp"}, {Number: 2379, Protocol: "tcp"}})
	if err != nil {
		return failed(id, err)
	}
	for _, u := range used {
		findings = append(findings, "port "+u)
	}
	if len(findings) > 0 {
		return reject(id, "old-cluster-residue", "%s; the platform does not clean what it did not install (RFC 0004 §20)", strings.Join(findings, "; "))
	}
	return pass(id, "no-residue", "no kubelet, cluster data or occupied cluster ports")
}

// 其他容器运行时的套接字（S-04）。/var/run 通常是到 /run 的链接，两处都看。
var (
	containerdSockets = []string{"run/containerd/containerd.sock", "var/run/containerd/containerd.sock"}
	dockerSockets     = []string{"run/docker.sock", "var/run/docker.sock"}
	crioSockets       = []string{"run/crio/crio.sock", "var/run/crio/crio.sock"}
)

func (e *Env) anyExists(names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool {
		_, err := fs.Stat(e.fsys(), n)
		return err == nil
	})
}

func checkOtherRuntimes(_ context.Context, e *Env) Result {
	const id = "S-04"
	ours := e.manifestHas(kindSystemdUnit, "containerd.service")
	if e.anyExists(containerdSockets) && !ours {
		hint := ""
		if e.anyExists(dockerSockets) {
			hint = " (Docker's containerd)"
		}
		return reject(id, "foreign-containerd", "a containerd not installed by the platform%s occupies /run/containerd/containerd.sock", hint)
	}
	var present []string
	if e.anyExists(dockerSockets) {
		present = append(present, "docker")
	}
	if e.anyExists(crioSockets) {
		present = append(present, "cri-o")
	}
	if len(present) > 0 {
		return warn(id, "other-runtime-present", "%s present; it does not occupy the containerd path, kubelet uses the platform's containerd socket",
			strings.Join(present, ", "))
	}
	return pass(id, "no-other-runtime", "no other container runtime found")
}

// maxHashBytes 是 S-05 为单个文件算 digest 的上限：落盘的二进制有上百 MiB，异常大的不读完。
const maxHashBytes = 2 << 30

func checkManifestDrift(_ context.Context, e *Env) Result {
	const id = "S-05"
	if e.Params.Manifest == nil {
		return skipped(id, "no-install-manifest", "the install manifest is not available")
	}
	var drift []string
	for _, it := range e.Params.Manifest {
		if strings.ContainsAny(it.Path, "*?") || !strings.HasPrefix(it.Path, "/") {
			continue
		}
		name := strings.TrimPrefix(it.Path, "/")
		switch it.Kind {
		case kindDir:
			st, err := fs.Stat(e.fsys(), name)
			if err != nil || !st.IsDir() {
				drift = append(drift, it.Path+" missing")
			}
		case kindFile, kindSysctl, kindModulesLoad, kindNMConfig, kindHostsBlock:
			st, err := fs.Stat(e.fsys(), name)
			if err != nil || !st.Mode().IsRegular() {
				drift = append(drift, it.Path+" missing")
				continue
			}
			if it.Digest == "" {
				continue
			}
			got, err := fileDigest(e.fsys(), name)
			if err != nil {
				return failed(id, err)
			}
			if got != it.Digest {
				drift = append(drift, it.Path+" changed")
			}
		}
	}
	if len(drift) > 0 {
		return warn(id, "manifest-drift", "%d registered items differ: %s; Reset cleans the platform's items by the whitelist", len(drift), list(drift, 4)).
			withDetails("drift", strings.Join(drift, "\n"))
	}
	return pass(id, "manifest-matches", "%d registered items checked", len(e.Params.Manifest))
}

func fileDigest(fsys fs.FS, name string) (string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxHashBytes+1))
	if err != nil {
		return "", fmt.Errorf("hash /%s: %w", name, err)
	}
	if n > maxHashBytes {
		return "", fmt.Errorf("hash /%s: larger than %d bytes", name, int64(maxHashBytes))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// kubeadm 自己写的静态 Pod 清单（由 kubeadm reset 负责，不登记进安装清单；RFC 0004 §11.2）。
var kubeadmStaticPods = []string{"etcd.yaml", "kube-apiserver.yaml", "kube-controller-manager.yaml", "kube-scheduler.yaml"}

// 平台的网络栈运行时由内核按需加载的模块（iptables、nftables、conntrack、隧道、veth、网桥）：基线之后出现
// 它们不是持久化迹象。只凭名字不够（xt_rootkit、nf_backdoor 这样的名字谁都能起；RFC 0004 §6.2 S-06 比的
// 是“基线减安装清单”，防的是跨集群复用），所以另要运行内核的 modules.dep 把它解析到内核包自带的树里：
// 名字族（expectedModulePrefixes）必须在 kernel/net/ 或 kernel/drivers/net/ 下，全名（expectedModules）
// 必须在 kernel/ 下；extra/、updates/（DKMS 与第三方模块）以及 modules.dep 里没有的（insmod 从别处加载
// 的）都照常报告。平台与 CNI 内核配置组里列出的模块按名字放过（K-04 要求它们加载）。
var expectedModulePrefixes = []string{"nf_", "nft_", "xt_", "iptable_", "ip6table_", "ip_set", "ebt", "ebtable_"}
var expectedModules = []string{"x_tables", "ip_tables", "ip6_tables", "nfnetlink", "nf_tables", "veth", "vxlan", "udp_tunnel",
	"ip6_udp_tunnel", "bridge", "stp", "llc", "overlay", "br_netfilter", "tun", "geneve", "cls_bpf", "sch_ingress", "act_bpf", "libcrc32c"}

func (e *Env) expectedModule(m string, paths map[string]string) bool {
	m = normalizeModule(m)
	for _, g := range e.kernelGroups() {
		for _, o := range g.Options {
			if o.Module != "" && normalizeModule(o.Module) == m {
				return true
			}
		}
	}
	p, ok := paths[m]
	if !ok || !strings.HasPrefix(p, "kernel/") {
		return false
	}
	if slices.Contains(expectedModules, m) {
		return true
	}
	return slices.ContainsFunc(expectedModulePrefixes, func(pre string) bool { return strings.HasPrefix(m, pre) }) &&
		(strings.HasPrefix(p, "kernel/net/") || strings.HasPrefix(p, "kernel/drivers/net/"))
}

// modulePaths 返回运行内核的 modules.dep 里每个模块的路径，相对 lib/modules/<版本>/（如
// kernel/net/netfilter/xt_conntrack.ko.zst）。同名模块 depmod 只列 modprobe 会加载的那一个（updates/ 优先
// 于 kernel/），所以这就是这个名字实际对应的文件。没有 modules.dep 时返回空表：什么都解析不到，按名字族
// 也不放过。老格式里的绝对路径去掉 lib/modules/<版本>/ 前缀。
func (e *Env) modulePaths() (map[string]string, error) {
	return memoize(e, "module-paths", func() (map[string]string, error) {
		rel, err := e.kernelRelease()
		if err != nil {
			return nil, err
		}
		fsys := e.fsys()
		data, err := hostops.ReadFileLimit(fsys, moduleDir(fsys, rel)+"/modules.dep", 32<<20)
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]string{}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read modules.dep: %w", err)
		}
		out := map[string]string{}
		add := func(p string, primary bool) {
			p = strings.TrimPrefix(p, "/")
			for _, pre := range []string{"lib/modules/" + rel + "/", "usr/lib/modules/" + rel + "/"} {
				p = strings.TrimPrefix(p, pre)
			}
			base := path.Base(p)
			i := strings.Index(base, ".ko")
			if i <= 0 {
				return
			}
			name := normalizeModule(base[:i])
			if _, seen := out[name]; primary || !seen {
				out[name] = path.Clean(p)
			}
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			key, deps, ok := strings.Cut(strings.TrimSpace(line), ":")
			if !ok || key == "" {
				continue
			}
			add(key, true)
			for _, d := range strings.Fields(deps) {
				add(d, false)
			}
		}
		return out, nil
	})
}

// manifestModules 是安装清单登记的开机加载配置（ModulesLoad）里列的模块。
func (e *Env) manifestModules() map[string]bool {
	out := map[string]bool{}
	for _, it := range e.Params.Manifest {
		if it.Kind != kindModulesLoad {
			continue
		}
		data, err := hostops.ReadFileLimit(e.fsys(), strings.TrimPrefix(it.Path, "/"), 1<<20)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, ";") {
				out[normalizeModule(t)] = true
			}
		}
	}
	return out
}

// packageUnits 返回安装清单登记的包（平台从离线软件源装的）带来的单元文件名：它们是平台装的，不是持久化
// 迹象。包已经不在时跳过。
func (e *Env) packageUnits(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	o, err := e.osRelease()
	if err != nil {
		return nil, err
	}
	for _, it := range e.Params.Manifest {
		if it.Kind != kindPackage {
			continue
		}
		if !packageNameRE.MatchString(it.Path) {
			return nil, fmt.Errorf("invalid package name %q in the install manifest", it.Path)
		}
		var files string
		switch {
		case o.IsEL():
			files, err = e.output(ctx, "rpm", "-ql", it.Path)
		case o.IsDebian():
			files, err = e.output(ctx, "dpkg-query", "-L", it.Path)
		default:
			continue
		}
		if err != nil {
			continue
		}
		for f := range strings.SplitSeq(files, "\n") {
			if f = strings.TrimSpace(f); isUnitPath(f) {
				out[path.Base(f)] = true
			}
		}
	}
	return out, nil
}

var packageNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]{0,127}$`)

func checkPersistence(ctx context.Context, e *Env) Result {
	const id = "S-06"
	if e.Params.Baseline == nil {
		return skipped(id, "no-baseline", "no system baseline was recorded at enrollment")
	}
	units, err := hostops.UnitFiles(e.fsys())
	if err != nil {
		return failed(id, err)
	}
	modules, err := hostops.LoadedModules(e.fsys())
	if err != nil {
		return failed(id, fmt.Errorf("read loaded modules: %w", err))
	}
	ownUnits, err := e.packageUnits(ctx)
	if err != nil {
		return failed(id, err)
	}
	for _, it := range e.Params.Manifest {
		switch {
		case it.Kind == kindSystemdUnit:
			ownUnits[it.Path] = true
		case it.Kind == kindFile && isUnitPath(it.Path):
			ownUnits[path.Base(it.Path)] = true
		}
	}
	var newUnits []string
	for _, u := range units {
		if !slices.Contains(e.Params.Baseline.Units, u) && !ownUnits[u] {
			newUnits = append(newUnits, u)
		}
	}
	ownModules := e.manifestModules()
	paths, err := e.modulePaths()
	if err != nil {
		return failed(id, err)
	}
	baseModules := map[string]bool{}
	for _, m := range e.Params.Baseline.Modules {
		baseModules[normalizeModule(m)] = true
	}
	var newModules []string
	for _, m := range modules {
		n := normalizeModule(m)
		if !baseModules[n] && !ownModules[n] && !e.expectedModule(n, paths) {
			newModules = append(newModules, m)
		}
	}
	var staticPods []string
	if entries, err := fs.ReadDir(e.fsys(), "etc/kubernetes/manifests"); err == nil {
		for _, en := range entries {
			p := "/etc/kubernetes/manifests/" + en.Name()
			if !slices.Contains(kubeadmStaticPods, en.Name()) && !e.manifestCovers(p) {
				staticPods = append(staticPods, en.Name())
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return failed(id, err)
	}
	if len(newUnits)+len(newModules)+len(staticPods) == 0 {
		return pass(id, "baseline-matches", "no units, modules or static Pods beyond the baseline and the install manifest")
	}
	var parts []string
	if len(newUnits) > 0 {
		parts = append(parts, "units +"+list(newUnits, 3))
	}
	if len(newModules) > 0 {
		parts = append(parts, "modules +"+list(newModules, 3))
	}
	if len(staticPods) > 0 {
		parts = append(parts, "static Pods +"+list(staticPods, 3))
	}
	return warn(id, "persistence-diff", "%s", strings.Join(parts, "; ")).withDetails(
		"units", strings.Join(newUnits, " "), "modules", strings.Join(newModules, " "), "staticPods", strings.Join(staticPods, " "))
}

func isUnitPath(p string) bool {
	for _, d := range []string{"/etc/systemd/system/", "/usr/local/lib/systemd/system/", "/usr/lib/systemd/system/", "/lib/systemd/system/"} {
		if strings.HasPrefix(p, d) && !strings.Contains(strings.TrimPrefix(p, d), "/") {
			return true
		}
	}
	return false
}
