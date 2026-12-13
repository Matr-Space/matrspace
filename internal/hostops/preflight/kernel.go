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
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
)

// KernelFloor 是平台对内核版本的下限（RFC 0004 §6.2 K-02）：版本元组里各组件官方要求的内核下限取最高者。
// 已核对的组件里最高的是 Cilium 1.20 的 5.10（Kubernetes 对 cgroup v2 要 5.8，containerd 2.3 写 4.x）；
// 只比版本号，不认“等价内核”。CNI 适配层给出更高的值时取它（决定 T-2（2026-12-06））。
const KernelFloor = "5.10"

// kubeadmKernelGroup 是平台自己（kubeadm 与 containerd）要求的内核功能：overlayfs 与网桥的 netfilter
// （K-05 的 bridge-nf-call-* 要它）。CNI 的要求另由适配层给出。
var kubeadmKernelGroup = KernelGroup{
	Name: "kubeadm", Severity: SeverityRequired,
	Options: []KernelOption{{Name: "CONFIG_OVERLAY_FS", Module: "overlay"}, {Name: "CONFIG_BRIDGE_NETFILTER", Module: "br_netfilter"}},
}

// platformSysctls 是平台自己要求的 sysctl（K-05）：转发，以及 kubeadm 对桥接流量过 iptables 的要求。
var platformSysctls = map[string]string{
	"net.ipv4.ip_forward":                 "1",
	"net.bridge.bridge-nf-call-iptables":  "1",
	"net.bridge.bridge-nf-call-ip6tables": "1",
}

// x86-64-v3 的 CPU 特性在 /proc/cpuinfo 里的写法（含 v2 的各项）。LZCNT 在 Linux 里显示为 abm（CPUID
// 0x80000001 ECX 第 5 位）；OSXSAVE 不单列，看 xsave。
var x86v3Flags = []string{
	"cx16", "lahf_lm", "popcnt", "sse4_1", "sse4_2", "ssse3", // v2
	"avx", "avx2", "bmi1", "bmi2", "f16c", "fma", "abm", "movbe", "xsave", // v3
}

func checkCgroup(_ context.Context, e *Env) Result {
	const id = "K-01"
	mounts, err := e.mounts()
	if err != nil {
		return failed(id, err)
	}
	switch v := hostops.CgroupFromMounts(mounts); v {
	case hostops.CgroupV2:
		return pass(id, "cgroup-v2", "/sys/fs/cgroup is the cgroup v2 unified hierarchy")
	default:
		return reject(id, "cgroup-not-v2", "/sys/fs/cgroup is %s, not the cgroup v2 unified hierarchy; "+
			"boot with systemd.unified_cgroup_hierarchy=1 (and without cgroup_no_v1 overrides) and reboot", v)
	}
}

// KernelVersion 是内核版本号的前三段（5.14.0-570.el9 → 5.14.0）。
type KernelVersion [3]int

// ParseKernelVersion 解析内核版本串的数字前缀，至少要有主、次两段。
func ParseKernelVersion(s string) (KernelVersion, error) {
	var v KernelVersion
	parts := strings.SplitN(s, ".", 4)
	n := 0
	for i := 0; i < len(parts) && i < 3; i++ {
		digits := leadingDigits(parts[i])
		if digits == "" {
			break
		}
		x, err := strconv.Atoi(digits)
		if err != nil || x > 1<<20 {
			return v, fmt.Errorf("bad kernel version %q", s)
		}
		v[i] = x
		n++
		if len(digits) != len(parts[i]) {
			break
		}
	}
	if n < 2 {
		return v, fmt.Errorf("bad kernel version %q", s)
	}
	return v, nil
}

// Compare 返回 -1、0、1。
func (v KernelVersion) Compare(w KernelVersion) int {
	return slices.Compare(v[:], w[:])
}

func (v KernelVersion) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

func leadingDigits(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

// kernelMinimum 是 K-02 的下限：平台下限与 CNI 适配层的值取高者。
func (e *Env) kernelMinimum() (string, error) {
	floor := KernelFloor
	if c := e.Params.CNI; c != nil && c.KernelMin != "" {
		fv, _ := ParseKernelVersion(floor)
		cv, err := ParseKernelVersion(c.KernelMin)
		if err != nil {
			return "", fmt.Errorf("CNI %s: %w", c.Name, err)
		}
		if cv.Compare(fv) > 0 {
			floor = c.KernelMin
		}
	}
	return floor, nil
}

func checkKernelVersion(_ context.Context, e *Env) Result {
	const id = "K-02"
	rel, err := e.kernelRelease()
	if err != nil {
		return failed(id, err)
	}
	have, err := ParseKernelVersion(rel)
	if err != nil {
		return failed(id, err)
	}
	minStr, err := e.kernelMinimum()
	if err != nil {
		return failed(id, err)
	}
	want, _ := ParseKernelVersion(minStr)
	if have.Compare(want) < 0 {
		return reject(id, "kernel-too-old", "kernel %s is older than the required %s", rel, minStr)
	}
	return pass(id, "kernel-ok", "kernel %s meets the minimum %s", rel, minStr)
}

func checkMicroarch(_ context.Context, e *Env) Result {
	const id = "K-03"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	if !o.IsEL() || o.Major() != 10 {
		return skipped(id, "not-el10", "x86-64-v3 is required only on EL10 (this is %s)", o)
	}
	if e.Arch != "amd64" {
		return skipped(id, "not-x86-64", "microarchitecture level applies to x86-64 only (this is %s)", e.Arch)
	}
	flags, err := cpuFlags(e)
	if err != nil {
		return failed(id, err)
	}
	var missing []string
	for _, f := range x86v3Flags {
		if !flags[f] {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return reject(id, "cpu-below-x86-64-v3", "%s needs an x86-64-v3 CPU; missing flags: %s", o, list(missing, 8))
	}
	return pass(id, "x86-64-v3", "CPU supports x86-64-v3")
}

// cpuFlags 读 /proc/cpuinfo 第一个处理器的 flags。
func cpuFlags(e *Env) (map[string]bool, error) {
	data, err := hostops.ReadFileLimit(e.fsys(), "proc/cpuinfo", 16<<20)
	if err != nil {
		return nil, fmt.Errorf("read cpuinfo: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(key) == "flags" {
			out := map[string]bool{}
			for _, f := range strings.Fields(val) {
				out[f] = true
			}
			return out, nil
		}
	}
	return nil, errors.New("cpuinfo has no flags line")
}

// OptionState 是一个内核配置项在本机的状态。
type OptionState string

// 内核配置项的状态。
const (
	// OptionBuiltin：编入内核（=y），或模块名在 modules.builtin 里。
	OptionBuiltin OptionState = "builtin"
	// OptionLoaded：编为模块且已加载。
	OptionLoaded OptionState = "loaded"
	// OptionLoadable：编为模块、模块文件在，没有加载（可修复：加载并写开机加载配置）。
	OptionLoadable OptionState = "loadable"
	// OptionModuleMissing：配置是 =m，模块文件却不在（EL 上常见于没装 kernel-modules-extra）。
	OptionModuleMissing OptionState = "module-missing"
	// OptionAbsent：内核里没有这一项（没有编入，也没有模块）。
	OptionAbsent OptionState = "absent"
	// OptionUnknown：本机既没有内核配置文件，模块信息也不足以判断。
	OptionUnknown OptionState = "unknown"
)

// OptionStatus 是一个配置项的判定结果。
type OptionStatus struct {
	Group    string
	Severity Severity
	Option   KernelOption
	State    OptionState
}

// Required 报告这一项缺失时是否拒绝：只有 SeverityWarn 一组（Cilium 的 socket-LB）缺项只告警，没写处置的按
// 必需处理。K-04 与 K-06 用同一个判断：K-04 只告警的缺项，K-06 不能因为它要求装 kernel-modules-extra。
func (o OptionStatus) Required() bool { return o.Severity != SeverityWarn }

// KernelAnalysis 是 K-04 对全部要求的内核配置项的判定，修复（hostops/remedy 的 K-04）按它加载模块。
type KernelAnalysis struct {
	// Release 是运行的内核版本。
	Release string
	// ConfigSource 是读到的内核配置文件（boot/config-<版本> 或 proc/config.gz），没有时为空。
	ConfigSource string
	// Options 是每个配置项的状态，按组的顺序。
	Options []OptionStatus
}

// Groups 返回这次要判定的内核配置组：平台自己的一组，加 CNI 适配层的各组。
func (e *Env) kernelGroups() []KernelGroup {
	groups := []KernelGroup{kubeadmKernelGroup}
	if c := e.Params.CNI; c != nil {
		groups = append(groups, c.KernelConfig...)
	}
	return groups
}

// AnalyzeKernel 判定本机对平台与 CNI 要求的每个内核配置项的状态。读：boot/config-<版本> 或
// proc/config.gz（内核配置），lib/modules/<版本>/modules.dep 与 modules.builtin（可加载与编入的模块），
// proc/modules（已加载的模块）。
func AnalyzeKernel(e *Env) (KernelAnalysis, error) {
	return memoize(e, "kernel-analysis", func() (KernelAnalysis, error) { return analyzeKernel(e) })
}

func analyzeKernel(e *Env) (KernelAnalysis, error) {
	rel, err := e.kernelRelease()
	if err != nil {
		return KernelAnalysis{}, err
	}
	a := KernelAnalysis{Release: rel}
	fsys := e.fsys()
	config, src, err := readKernelConfig(fsys, rel)
	if err != nil {
		return a, err
	}
	a.ConfigSource = src
	modDir := moduleDir(fsys, rel)
	loadable, err := moduleNames(fsys, modDir+"/modules.dep", true)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return a, err
	}
	builtin, err := moduleNames(fsys, modDir+"/modules.builtin", false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return a, err
	}
	loadedList, err := hostops.LoadedModules(fsys)
	if err != nil {
		return a, fmt.Errorf("read loaded modules: %w", err)
	}
	loaded := map[string]bool{}
	for _, m := range loadedList {
		loaded[normalizeModule(m)] = true
	}

	for _, g := range e.kernelGroups() {
		for _, opt := range g.Options {
			mod := normalizeModule(opt.Module)
			st := OptionUnknown
			val, known := config[opt.Name]
			switch {
			case config != nil && known && val == "y":
				st = OptionBuiltin
			case config != nil && known && val == "m":
				switch {
				case mod == "":
					// 没有模块名就查不了加载状态；=m 本身说明内核带着它。
					st = OptionLoadable
				case loaded[mod]:
					st = OptionLoaded
				case loadable[mod]:
					st = OptionLoadable
				case builtin[mod]:
					st = OptionBuiltin
				default:
					st = OptionModuleMissing
				}
			case config != nil:
				st = OptionAbsent
			case mod != "" && loaded[mod]:
				st = OptionLoaded
			case mod != "" && builtin[mod]:
				st = OptionBuiltin
			case mod != "" && loadable[mod]:
				st = OptionLoadable
			}
			a.Options = append(a.Options, OptionStatus{Group: g.Name, Severity: g.Severity, Option: opt, State: st})
		}
	}
	return a, nil
}

// readKernelConfig 读内核配置：先 boot/config-<版本>，再 proc/config.gz。都没有时返回 nil 而不报错。
func readKernelConfig(fsys fs.FS, rel string) (map[string]string, string, error) {
	name := "boot/config-" + rel
	data, err := hostops.ReadFileLimit(fsys, name, 8<<20)
	if errors.Is(err, fs.ErrNotExist) {
		name = "proc/config.gz"
		data, err = readGzipLimit(fsys, name, 8<<20)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("read kernel config %s: %w", name, err)
	}
	return ParseKernelConfig(data), "/" + name, nil
}

// ParseKernelConfig 解析内核 .config：CONFIG_X=y、=m 或其他值；“# CONFIG_X is not set” 与没出现的项
// 都不进结果。
func ParseKernelConfig(data []byte) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "CONFIG_") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || v == "n" {
			continue
		}
		out[k] = strings.Trim(v, `"`)
	}
	return out
}

func readGzipLimit(fsys fs.FS, name string, limit int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(io.LimitReader(f, limit))
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: larger than %d bytes uncompressed", name, limit)
	}
	return data, nil
}

// moduleDir 返回 lib/modules/<版本>（合并 /usr 的系统上 /lib 是到 usr/lib 的链接；两处都试）。
func moduleDir(fsys fs.FS, rel string) string {
	for _, d := range []string{"lib/modules/" + rel, "usr/lib/modules/" + rel} {
		if st, err := fs.Stat(fsys, d); err == nil && st.IsDir() {
			return d
		}
	}
	return "lib/modules/" + rel
}

// moduleNames 从 modules.dep（每行 “路径: 依赖”）或 modules.builtin（每行一个路径）里取模块名。
func moduleNames(fsys fs.FS, name string, dep bool) (map[string]bool, error) {
	data, err := hostops.ReadFileLimit(fsys, name, 32<<20)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		p := strings.TrimSpace(line)
		if dep {
			p, _, _ = strings.Cut(p, ":")
		}
		if p == "" {
			continue
		}
		base := path.Base(p)
		i := strings.Index(base, ".ko")
		if i <= 0 {
			continue
		}
		out[normalizeModule(base[:i])] = true
	}
	return out, nil
}

// normalizeModule 把模块名里的 - 换成 _：内核把两者看作同一个名字。
func normalizeModule(m string) string { return strings.ReplaceAll(m, "-", "_") }

func checkKernelConfig(_ context.Context, e *Env) Result {
	const id = "K-04"
	a, err := AnalyzeKernel(e)
	if err != nil {
		return failed(id, err)
	}
	var absent, missingMod, loadable, warnAbsent, warnLoadable, unknown []string
	for _, o := range a.Options {
		name := o.Option.Name
		if o.Option.Module != "" && (o.State == OptionLoadable || o.State == OptionModuleMissing) {
			name += "(" + o.Option.Module + ")"
		}
		req := o.Required()
		switch {
		case o.State == OptionAbsent && req:
			absent = append(absent, name)
		case o.State == OptionModuleMissing && req:
			missingMod = append(missingMod, name)
		case o.State == OptionLoadable && req && o.Option.Module != "":
			loadable = append(loadable, name)
		case (o.State == OptionAbsent || o.State == OptionModuleMissing) && !req:
			warnAbsent = append(warnAbsent, o.Group+":"+name)
		case o.State == OptionLoadable && !req && o.Option.Module != "":
			warnLoadable = append(warnLoadable, name)
		case o.State == OptionUnknown:
			unknown = append(unknown, name)
		}
	}
	details := []string{"config", a.ConfigSource}
	if e.Params.CNI == nil {
		details = append(details, "cni", "none given: only the kubeadm modules were checked")
	}
	o, _ := e.osRelease()
	switch {
	case len(absent)+len(missingMod) > 0:
		hint := ""
		if o.IsEL() && len(missingMod) > 0 {
			hint = "; install kernel-modules-extra for the running kernel from the OS installation media"
		}
		return reject(id, "kernel-feature-missing", "kernel %s lacks %s%s", a.Release, list(append(absent, missingMod...), 6), hint).
			withDetails(append(details, "absent", strings.Join(absent, " "), "moduleMissing", strings.Join(missingMod, " "))...)
	case len(loadable) > 0:
		return fixable(id, "modules-not-loaded", "loadable but not loaded: %s", list(loadable, 8)).
			withDetails(append(details, "loadable", strings.Join(loadable, " "))...)
	case len(unknown) > 0:
		return warn(id, "kernel-config-unavailable", "no /boot/config-%s or /proc/config.gz; cannot verify %s", a.Release, list(unknown, 6)).
			withDetails(append(details, "unknown", strings.Join(unknown, " "))...)
	case len(warnAbsent)+len(warnLoadable) > 0:
		return warn(id, "optional-kernel-feature", "optional features unavailable or not loaded: %s", list(append(warnAbsent, warnLoadable...), 6)).
			withDetails(details...)
	}
	return pass(id, "kernel-features-ok", "all %d kernel options present", len(a.Options)).withDetails(details...)
}

// Sysctls 返回 K-05 要求的 sysctl：平台自己的，加 CNI 适配层的（同名时以平台的为准）。
func (e *Env) Sysctls() map[string]string {
	out := map[string]string{}
	if c := e.Params.CNI; c != nil {
		for k, v := range c.Sysctls {
			out[k] = v
		}
	}
	for k, v := range platformSysctls {
		out[k] = v
	}
	return out
}

// SysctlPath 把点分的 sysctl 名换成 proc/sys 下的路径（net.ipv4.ip_forward → proc/sys/net/ipv4/ip_forward）。
// 名字里的 / 不合法，返回空串。
func SysctlPath(key string) string {
	if key == "" || strings.ContainsAny(key, "/ \t\n") || strings.Contains(key, "..") {
		return ""
	}
	return "proc/sys/" + strings.ReplaceAll(key, ".", "/")
}

func checkSysctls(_ context.Context, e *Env) Result {
	const id = "K-05"
	want := e.Sysctls()
	var wrong []string
	for _, k := range slices.Sorted(maps.Keys(want)) {
		p := SysctlPath(k)
		if p == "" {
			return failed(id, fmt.Errorf("invalid sysctl name %q", k))
		}
		data, err := hostops.ReadFileLimit(e.fsys(), p, 4096)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			wrong = append(wrong, k+" (absent)")
		case err != nil:
			return failed(id, fmt.Errorf("read %s: %w", k, err))
		case strings.Join(strings.Fields(string(data)), " ") != strings.Join(strings.Fields(want[k]), " "):
			wrong = append(wrong, fmt.Sprintf("%s=%s", k, strings.TrimSpace(string(data))))
		}
	}
	if len(wrong) > 0 {
		return fixable(id, "sysctl-not-set", "need %s; have %s", formatSysctls(want), list(wrong, 6))
	}
	return pass(id, "sysctls-ok", "%d sysctls as required", len(want))
}

func formatSysctls(m map[string]string) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, k+"="+m[k])
	}
	return list(parts, 4)
}

func checkKernelBoundPackages(ctx context.Context, e *Env) Result {
	const id = "K-06"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	if !o.IsEL() {
		return skipped(id, "not-el", "kernel-bound packages are checked on EL only (this is %s)", o)
	}
	a, err := AnalyzeKernel(e)
	if err != nil {
		return failed(id, err)
	}
	needed := slices.ContainsFunc(a.Options, func(s OptionStatus) bool { return s.State == OptionModuleMissing && s.Required() })
	if !needed {
		return pass(id, "not-needed", "no required module is missing from the running kernel's packages")
	}
	pkg := "kernel-modules-extra-" + a.Release
	out, err := e.output(ctx, "rpm", "-q", pkg)
	switch {
	case err == nil:
		return pass(id, "installed", "%s is installed", pkg)
	case strings.Contains(out, "is not installed"):
		return reject(id, "kernel-modules-extra-missing", "%s is not installed; install it from the OS installation media "+
			"(it must match the running kernel exactly)", pkg)
	}
	return failed(id, fmt.Errorf("rpm -q %s: %w: %s", pkg, err, firstLine(out)))
}
