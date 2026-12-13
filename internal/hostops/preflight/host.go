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
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/hostops"
)

var machineIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

func checkMachineID(_ context.Context, e *Env) Result {
	const id = "I-01"
	mid := hostops.MachineID(e.fsys())
	switch {
	case mid == "":
		return fixable(id, "machine-id-empty", "/etc/machine-id is empty (regenerated before enrollment)")
	case !machineIDRE.MatchString(mid):
		return reject(id, "machine-id-malformed", "/etc/machine-id is not 32 lowercase hex digits; fix it by hand")
	}
	return pass(id, "machine-id", "machine-id present (uniqueness is checked on the hub)")
}

// T-01 的阈值（RFC 0004 §6.2）。
const (
	skewWarn   = 500 * time.Millisecond
	skewReject = 5 * time.Second
)

// TimeSourceSite 是 HostCluster.spec.time.source 的 Site：T-01 的修复把时间同步指向站点的源。
const TimeSourceSite = "Site"

func checkClockSkew(_ context.Context, e *Env) Result {
	const id = "T-01"
	if e.Params.ClockSkew == nil {
		return skipped(id, "no-measurement", "no clock measurement against the hub yet")
	}
	skew := *e.Params.ClockSkew
	if skew < 0 {
		skew = -skew
	}
	switch {
	case skew >= skewReject && e.Params.TimeSource == TimeSourceSite:
		return fixable(id, "clock-skew", "clock differs from the hub by %s (≥ %s); fixable by syncing to the site time servers", skew, skewReject)
	case skew >= skewReject:
		return reject(id, "clock-skew", "clock differs from the hub by %s (≥ %s); configure time synchronization", skew, skewReject)
	case skew >= skewWarn:
		return warn(id, "clock-skew", "clock differs from the hub by %s (≥ %s)", skew, skewWarn)
	}
	return pass(id, "clock-in-sync", "clock within %s of the hub", skew)
}

// hasChrony 报告本机是否装了 chrony。
func hasChrony(e *Env) bool { return e.onPath("chronyd") }

func checkTimeSync(ctx context.Context, e *Env) Result {
	const id = "T-03"
	out, err := e.output(ctx, "timedatectl", "show", "-p", "NTPSynchronized", "--value")
	if err == nil {
		switch out {
		case "yes":
			return pass(id, "time-synchronized", "the time synchronization service reports synchronized")
		case "no":
			return warn(id, "time-not-synchronized", "the clock is not synchronized by a time service")
		}
	}
	if hasChrony(e) {
		out, err := e.output(ctx, "chronyc", "tracking")
		if err == nil {
			for line := range strings.SplitSeq(out, "\n") {
				k, v, ok := strings.Cut(line, ":")
				if ok && strings.TrimSpace(k) == "Leap status" {
					if strings.TrimSpace(v) == "Normal" {
						return pass(id, "time-synchronized", "chrony reports synchronized")
					}
					return warn(id, "time-not-synchronized", "chrony leap status is %q", strings.TrimSpace(v))
				}
			}
		}
	}
	return warn(id, "no-time-sync", "cannot confirm a running, synchronized time service")
}

// GiB 是 2^30 字节。
const GiB = uint64(1) << 30

// DataDir 是 D-01 要求可用空间的一个目录。
type DataDir struct {
	// Role 是用途：containerd、kubelet、etcd、agent。
	Role string
	// Path 是目录。
	Path string
	// Floor 是下限（字节）。
	Floor uint64
}

// 标准数据目录（RFC 0004 §6.2 D-01、D-04）。
const (
	containerdDir = "/var/lib/containerd"
	kubeletDir    = "/var/lib/kubelet"
	etcdDir       = "/var/lib/etcd"
	agentDir      = "/var/lib/matr-hostagent"
)

// DataDirs 返回 D-01 的目录与下限：containerd 数据目录 50 GiB、kubelet 数据目录 20 GiB、控制面的 etcd 目录
// 20 GiB、主机 agent 缓存目录 10 GiB。声明的 Containerd、Kubelet、Etcd 数据目录取代对应的标准目录。
func (e *Env) DataDirs() []DataDir {
	dirs := []DataDir{
		{"containerd", containerdDir, 50 * GiB},
		{"kubelet", kubeletDir, 20 * GiB},
	}
	if e.controlPlane() {
		dirs = append(dirs, DataDir{"etcd", etcdDir, 20 * GiB})
	}
	dirs = append(dirs, DataDir{"agent", agentDir, 10 * GiB})
	for _, dp := range e.Params.DataPaths {
		role := map[DataPathClass]string{DataContainerd: "containerd", DataKubelet: "kubelet", DataEtcd: "etcd"}[dp.Class]
		for i := range dirs {
			if role != "" && dirs[i].Role == role {
				dirs[i].Path = path.Clean(dp.Path)
			}
		}
	}
	return dirs
}

// fsGroup 是同一文件系统上的 D-01 目录（决定 L-15：按文件系统累加下限）。
type fsGroup struct {
	mount hostops.Mount
	dirs  []DataDir
	floor uint64
}

func (e *Env) groupByFilesystem(dirs []DataDir) ([]fsGroup, error) {
	mounts, err := e.mounts()
	if err != nil {
		return nil, err
	}
	var groups []fsGroup
	for _, d := range dirs {
		m, ok := hostops.MountFor(mounts, d.Path)
		if !ok {
			return nil, fmt.Errorf("no mount contains %s", d.Path)
		}
		i := slices.IndexFunc(groups, func(g fsGroup) bool { return g.mount.Device == m.Device })
		if i < 0 {
			groups = append(groups, fsGroup{mount: m})
			i = len(groups) - 1
		}
		groups[i].dirs = append(groups[i].dirs, d)
		groups[i].floor += d.Floor
	}
	return groups, nil
}

func checkDiskSpace(_ context.Context, e *Env) Result {
	const id = "D-01"
	groups, err := e.groupByFilesystem(e.DataDirs())
	if err != nil {
		return failed(id, err)
	}
	var low, tight []string
	for _, g := range groups {
		sp, err := e.system().Statfs(e.hostPath(g.mount.MountPoint))
		if err != nil {
			return failed(id, fmt.Errorf("statfs %s: %w", g.mount.MountPoint, err))
		}
		var roles []string
		for _, d := range g.dirs {
			roles = append(roles, d.Role)
		}
		desc := fmt.Sprintf("%s (%s) has %s free, needs %s", g.mount.MountPoint, strings.Join(roles, "+"), gib(sp.Available), gib(g.floor))
		switch {
		case sp.Available < g.floor:
			low = append(low, desc)
		case sp.Available/2 < g.floor:
			tight = append(tight, desc)
		}
	}
	switch {
	case len(low) > 0:
		return reject(id, "disk-below-floor", "%s", strings.Join(low, "; "))
	case len(tight) > 0:
		return warn(id, "disk-below-twice-floor", "%s (below twice the floor)", strings.Join(tight, "; "))
	}
	return pass(id, "disk-space-ok", "%d filesystems have at least twice the required space", len(groups))
}

func gib(b uint64) string {
	return strconv.FormatFloat(float64(b)/float64(GiB), 'f', 1, 64) + " GiB"
}

func checkMountOptions(_ context.Context, e *Env) Result {
	const id = "D-02"
	mounts, err := e.mounts()
	if err != nil {
		return failed(id, err)
	}
	var bad []string
	for _, d := range e.DataDirs() {
		m, ok := hostops.MountFor(mounts, d.Path)
		if !ok {
			return failed(id, fmt.Errorf("no mount contains %s", d.Path))
		}
		var opts []string
		for _, o := range []string{"ro", "noexec"} {
			if m.HasOption(o) {
				opts = append(opts, o)
			}
		}
		if len(opts) > 0 {
			bad = append(bad, fmt.Sprintf("%s on %s is %s", d.Path, m.MountPoint, strings.Join(opts, ",")))
		}
	}
	if len(bad) > 0 {
		return reject(id, "mount-options", "%s", strings.Join(bad, "; "))
	}
	return pass(id, "mount-options-ok", "data directories are on writable, exec-capable filesystems")
}

// existingAncestor 返回 p 或它最近的、已存在的祖先目录（D-03、D-05 的实测放在那里：数据目录在装 containerd
// 或 etcd 之前还不存在，预检不替它们建目录）。它们在同一个文件系统上，因为挂载点本身总是存在的。
func (e *Env) existingAncestor(p string) string {
	for cur := path.Clean(p); cur != "/"; cur = path.Dir(cur) {
		if st, err := fs.Stat(e.fsys(), strings.TrimPrefix(cur, "/")); err == nil && st.IsDir() {
			return cur
		}
	}
	return "/"
}

func (e *Env) dataDir(role string) DataDir {
	for _, d := range e.DataDirs() {
		if d.Role == role {
			return d
		}
	}
	return DataDir{Role: role, Path: map[string]string{"etcd": etcdDir}[role]}
}

// ErrProbeSetup 表示 D-03、D-05 的实测没能准备起来（没有权限、建不了临时目录）：检查记 Error，而不是把主机
// 判为不合格。
var ErrProbeSetup = errors.New("probe setup failed")

func checkOverlay(ctx context.Context, e *Env) Result {
	const id = "D-03"
	d := e.dataDir("containerd")
	dir := e.existingAncestor(d.Path)
	err := e.system().OverlayProbe(ctx, e.hostPath(dir))
	switch {
	case errors.Is(err, ErrProbeSetup), errors.Is(err, errors.ErrUnsupported):
		return failed(id, err)
	case err != nil:
		return reject(id, "overlay-unusable", "the filesystem of %s cannot be an overlayfs lower/upper layer: %v", d.Path, err)
	}
	return pass(id, "overlay-ok", "overlay mount works on the filesystem of %s", d.Path)
}

// D-04 的路径规则（RFC 0004 §6.2 D-04 “任何路径本身都不能是 / /etc /usr /var /boot /home 这类系统目录”）。
// D-04 也是 Reset(Reclaim) 在清空本地卷目录的内容之前再跑一次的安全闸（§11.2 “路径校验”，lifecycle §9.7），
// 所以“这类系统目录”按清空它会毁掉什么来定，不只是六个确切的路径：
//
//   - systemDirs：本身不能是声明的目录（它们下面的独立挂载点可以，如 /home/data）。
//   - forbiddenTrees：本身与其下都不能是：伪文件系统与运行时目录（/proc、/sys、/dev、/run）、引导分区（/boot，
//     含 EFI 系统分区 /boot/efi）、系统配置与程序（/etc、/usr）。
//   - protectedDirs：任何声明的目录都不能是它们或它们的上级（清空 /var/lib 会带走包数据库与 agent 身份）。
//   - agentDir：任何声明的目录都不能与它重叠（agent 的身份、日志与安装清单在这里）。
//   - 本地卷目录另外不能与 containerd、kubelet、etcd 的数据目录（标准的与声明的）以及别的声明目录重叠。
var (
	systemDirs     = []string{"/", "/etc", "/usr", "/var", "/home"}
	forbiddenTrees = []string{"/proc", "/sys", "/dev", "/run", "/boot", "/etc", "/usr"}
	protectedDirs  = []string{"/var/lib", "/var/log", "/root"}
)

// pseudoFSTypes 是伪文件系统或易失的文件系统：声明的数据目录不能在它们上面（数据不落盘，或清空它等于改内核
// 与 systemd 的状态）。overlay 也在其中：数据目录在 overlay 上，不是一块真实的数据盘。
var pseudoFSTypes = []string{"proc", "sysfs", "devtmpfs", "devpts", "tmpfs", "cgroup", "cgroup2", "efivarfs", "securityfs",
	"bpf", "debugfs", "tracefs", "configfs", "overlay", "autofs", "nsfs", "pstore", "hugetlbfs", "mqueue", "fusectl", "binfmt_misc"}

// pathAtOrUnder 报告 p 是否就是 dir 或在 dir 之下（两者都是干净的绝对路径）。
func pathAtOrUnder(p, dir string) bool {
	return dir == "/" || p == dir || strings.HasPrefix(p, dir+"/")
}

// overlaps 报告两个目录是否相同或一个在另一个之下。
func overlaps(a, b string) bool { return pathAtOrUnder(a, b) || pathAtOrUnder(b, a) }

// symlinkOnPath 返回 p 的各级路径里第一个是符号链接的（不存在的部分不看）；没有时返回空串。FS 不能读符号
// 链接（没有实现 fs.ReadLinkFS）时报错：判断不了就不能放行。
func symlinkOnPath(fsys fs.FS, p string) (string, error) {
	if _, ok := fsys.(fs.ReadLinkFS); !ok {
		return "", errors.New("the host filesystem view cannot report symbolic links")
	}
	cur := ""
	for part := range strings.SplitSeq(strings.TrimPrefix(p, "/"), "/") {
		cur = path.Join(cur, part)
		st, err := fs.Lstat(fsys, cur)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return "/" + cur, nil
		}
	}
	return "", nil
}

// role 是数据目录用途对应的 D-01 角色名；本地卷没有。
func (c DataPathClass) role() string {
	return map[DataPathClass]string{DataContainerd: "containerd", DataKubelet: "kubelet", DataEtcd: "etcd"}[c]
}

func checkDataPaths(_ context.Context, e *Env) Result {
	const id = "D-04"
	if len(e.Params.DataPaths) == 0 {
		return pass(id, "no-declared-paths", "no data paths declared")
	}
	mounts, err := e.mounts()
	if err != nil {
		return failed(id, err)
	}
	standard := map[DataPathClass]string{DataContainerd: containerdDir, DataKubelet: kubeletDir, DataEtcd: etcdDir}
	// occupied 是平台占用的目录：标准的与声明的 containerd、kubelet、etcd 数据目录与 agent 目录。
	type use struct{ role, path string }
	occupied := []use{{"containerd", containerdDir}, {"kubelet", kubeletDir}, {"etcd", etcdDir}, {"agent", agentDir}}
	classCount := map[DataPathClass]int{}
	for _, dp := range e.Params.DataPaths {
		if r := dp.Class.role(); r != "" && strings.HasPrefix(dp.Path, "/") && path.Clean(dp.Path) == dp.Path {
			occupied = append(occupied, use{r, dp.Path})
		}
		classCount[dp.Class]++
	}
	var bad []string
	for _, c := range []DataPathClass{DataContainerd, DataKubelet, DataEtcd} {
		if n := classCount[c]; n > 1 {
			bad = append(bad, fmt.Sprintf("%s is declared %d times", c, n))
		}
	}
	for i, dp := range e.Params.DataPaths {
		p := dp.Path
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
			bad = append(bad, fmt.Sprintf("%q is not a clean absolute path", p))
			continue
		}
		if dp.Class != DataLocalVolume && dp.Class.role() == "" {
			bad = append(bad, fmt.Sprintf("%s has unknown class %q", p, dp.Class))
			continue
		}
		if why := pathRuleViolation(p); why != "" {
			bad = append(bad, why)
			continue
		}
		if m, ok := hostops.MountFor(mounts, p); ok && slices.Contains(pseudoFSTypes, m.FSType) {
			bad = append(bad, fmt.Sprintf("%s is on a %s filesystem (%s)", p, m.FSType, m.MountPoint))
			continue
		}
		// 与平台占用的目录重叠：本地卷不能与任何一个重叠；containerd、kubelet、etcd 的目录不能与别的角色的重叠。
		if j := slices.IndexFunc(occupied, func(u use) bool {
			return (dp.Class == DataLocalVolume || u.role != dp.Class.role()) && overlaps(p, u.path)
		}); j >= 0 {
			bad = append(bad, fmt.Sprintf("%s (%s) overlaps the %s directory %s", p, dp.Class, occupied[j].role, occupied[j].path))
			continue
		}
		if j := slices.IndexFunc(e.Params.DataPaths[:i], func(o DataPath) bool { return overlaps(p, o.Path) }); j >= 0 {
			bad = append(bad, fmt.Sprintf("%s overlaps the declared path %s", p, e.Params.DataPaths[j].Path))
			continue
		}
		if std, isStd := standard[dp.Class]; isStd && p == std {
			continue
		}
		link, err := symlinkOnPath(e.fsys(), p)
		if err != nil {
			return failed(id, fmt.Errorf("check %s for symbolic links: %w", p, err))
		}
		if link != "" {
			bad = append(bad, fmt.Sprintf("%s goes through the symbolic link %s", p, link))
			continue
		}
		st, err := fs.Stat(e.fsys(), strings.TrimPrefix(p, "/"))
		if err != nil || !st.IsDir() {
			bad = append(bad, p+" does not exist or is not a directory")
			continue
		}
		mp := hostops.IsMountPoint(mounts, p)
		switch dp.Class {
		case DataContainerd, DataKubelet, DataEtcd:
			if !mp {
				bad = append(bad, fmt.Sprintf("%s (%s) is neither %s nor a mount point", p, dp.Class, standard[dp.Class]))
			}
		case DataLocalVolume:
			under := slices.ContainsFunc(e.Params.DataPrefixes, func(pre string) bool {
				return strings.HasPrefix(p, strings.TrimSuffix(pre, "/")+"/")
			})
			if !mp && !under {
				bad = append(bad, p+" (LocalVolume) is not a mount point or under a declared data prefix")
			}
		}
	}
	if len(bad) > 0 {
		return reject(id, "data-path-invalid", "%s", list(bad, 3)).withDetails("invalid", strings.Join(bad, "\n"))
	}
	return pass(id, "data-paths-ok", "%d declared data paths are valid", len(e.Params.DataPaths))
}

// pathRuleViolation 按 systemDirs、forbiddenTrees、protectedDirs 判断一个干净的绝对路径；合格时返回空串。
func pathRuleViolation(p string) string {
	switch {
	case slices.Contains(systemDirs, p):
		return p + " is a system directory"
	}
	for _, d := range forbiddenTrees {
		if pathAtOrUnder(p, d) {
			return fmt.Sprintf("%s is under the system directory %s", p, d)
		}
	}
	for _, d := range protectedDirs {
		if pathAtOrUnder(d, p) {
			return fmt.Sprintf("%s is or contains %s", p, d)
		}
	}
	return ""
}

// D-05 的参数：100 次 8 KiB 写加 fdatasync，P99 < 10 ms（RFC 0004 §6.2 的初值，lifecycle §9.4）。
const (
	fsyncSamples = 100
	fsyncSize    = 8 << 10
	fsyncP99Max  = 10 * time.Millisecond
)

func checkEtcdFsync(ctx context.Context, e *Env) Result {
	const id = "D-05"
	d := e.dataDir("etcd")
	dir := e.existingAncestor(d.Path)
	lat, err := e.system().FsyncProbe(ctx, e.hostPath(dir), fsyncSamples, fsyncSize)
	if err != nil {
		return failed(id, fmt.Errorf("fsync probe in %s: %w", dir, err))
	}
	if len(lat) == 0 {
		return failed(id, errors.New("fsync probe returned no samples"))
	}
	p99 := percentile(lat, 0.99)
	if p99 >= fsyncP99Max {
		return warn(id, "slow-fsync", "fdatasync P99 on the etcd filesystem is %s (want < %s)", p99, fsyncP99Max)
	}
	return pass(id, "fsync-ok", "fdatasync P99 on the etcd filesystem is %s", p99)
}

// percentile 取第 q 分位（最近秩法）。
func percentile(d []time.Duration, q float64) time.Duration {
	s := slices.Clone(d)
	slices.Sort(s)
	i := int(math.Ceil(q*float64(len(s)))) - 1
	return s[max(0, min(i, len(s)-1))]
}

// R-01 的下限（kubeadm 的最低要求，附录 A 第 12 条）。推荐值由 C 线按实测写进安装文档，给出之前不告警
// （决定 H-8）。
const (
	minMemory = 2 * GiB
	minCPUsCP = 2
)

// installedMemory 返回装机内存：/sys/devices/system/memory 下在线内存块之和（含内核保留的部分，一台
// “2 GiB” 的机器就是 2 GiB）；没有这个目录时退回 /proc/meminfo 的 MemTotal（略小于装机内存）。
func installedMemory(fsys fs.FS) (uint64, string, error) {
	if raw, err := hostops.ReadFileLimit(fsys, "sys/devices/system/memory/block_size_bytes", 64); err == nil {
		bs, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 16, 64)
		entries, derr := fs.ReadDir(fsys, "sys/devices/system/memory")
		if err == nil && derr == nil && bs > 0 {
			var n uint64
			for _, en := range entries {
				if !strings.HasPrefix(en.Name(), "memory") {
					continue
				}
				if _, err := strconv.Atoi(strings.TrimPrefix(en.Name(), "memory")); err != nil {
					continue
				}
				if st, err := hostops.ReadFileLimit(fsys, "sys/devices/system/memory/"+en.Name()+"/online", 16); err == nil && strings.TrimSpace(string(st)) == "1" {
					n++
				}
			}
			if n > 0 && n <= math.MaxUint64/bs {
				return n * bs, "online memory blocks", nil
			}
		}
	}
	m, err := hostops.ReadMemInfo(fsys)
	if err != nil {
		return 0, "", fmt.Errorf("read memory size: %w", err)
	}
	return uint64(m["MemTotal"]), "MemTotal", nil
}

func checkResources(_ context.Context, e *Env) Result {
	const id = "R-01"
	mem, src, err := installedMemory(e.fsys())
	if err != nil {
		return failed(id, err)
	}
	cpus, err := hostops.OnlineCPUs(e.fsys())
	if err != nil {
		return failed(id, fmt.Errorf("read online CPUs: %w", err))
	}
	var short []string
	if mem < minMemory {
		short = append(short, fmt.Sprintf("memory %s < %s", gib(mem), gib(minMemory)))
	}
	if e.controlPlane() && cpus < minCPUsCP {
		short = append(short, fmt.Sprintf("%d CPUs < %d for a control plane", cpus, minCPUsCP))
	}
	if len(short) > 0 {
		return reject(id, "below-minimum", "%s", strings.Join(short, "; "))
	}
	return pass(id, "resources-ok", "%d CPUs, %s memory (%s)", cpus, gib(mem), src)
}
