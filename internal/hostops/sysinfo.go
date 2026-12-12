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
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 本文件是主机事实的只读采集：发行版、内核、cgroup、挂载、单元与模块清单。预检（hostops/preflight）、
// 修复（hostops/remedy）与主机 agent 上报的 Host.status.facts 都从这里取，同一事实只有一种读法。
//
// 所有函数都以一个根文件系统 fsys 为起点读文件（路径不带前导 /），生产里是 os.DirFS("/")，测试里是
// fstest.MapFS 或临时目录：判定逻辑能用夹具树测，不碰真实主机。

// cgroup 版本的取值。
const (
	CgroupV2      = "v2"
	CgroupV1      = "v1"
	CgroupHybrid  = "v1+v2 (hybrid)"
	CgroupUnknown = "unknown"
)

// OSRelease 是 /etc/os-release 里预检用到的字段（os-release(5)）。
type OSRelease struct {
	// ID 是小写的发行版标识，如 ubuntu、rocky、almalinux、debian。文件没写时按 os-release(5) 取 linux。
	ID string `json:"id"`
	// IDLike 是 ID_LIKE 的各项（空格分隔），如 rocky 的 ["rhel", "centos", "fedora"]。
	IDLike []string `json:"idLike,omitempty"`
	// VersionID 是 VERSION_ID，如 24.04、9.6、13。
	VersionID string `json:"versionID,omitempty"`
	// VersionCodename 是 VERSION_CODENAME，如 noble、trixie。
	VersionCodename string `json:"versionCodename,omitempty"`
	// PrettyName 是 PRETTY_NAME，给人读。
	PrettyName string `json:"prettyName,omitempty"`
}

// elIDs 是按 ID 直接认作 EL 系的发行版。其余的看 ID_LIKE 是否含 rhel、centos 或 fedora。
var elIDs = []string{"rhel", "rocky", "almalinux", "centos", "ol", "fedora"}

// IsEL 报告是否 EL 系（RHEL 及其衍生版）：SELinux、rpm、dnf 与 kernel-modules-extra 这些判定只对它们成立。
func (o OSRelease) IsEL() bool {
	if slices.Contains(elIDs, o.ID) {
		return true
	}
	for _, l := range o.IDLike {
		if l == "rhel" || l == "centos" || l == "fedora" {
			return true
		}
	}
	return false
}

// IsDebian 报告是否 Debian 系（Debian、Ubuntu 及以它们为基础的发行版）：apt 与 dpkg 的判定只对它们成立。
func (o OSRelease) IsDebian() bool {
	return o.ID == "debian" || o.ID == "ubuntu" || slices.Contains(o.IDLike, "debian") || slices.Contains(o.IDLike, "ubuntu")
}

// Major 返回 VersionID 的主版本号（24.04 → 24，9.6 → 9，13 → 13）；不是数字开头时返回 -1。
func (o OSRelease) Major() int {
	major, _, _ := strings.Cut(o.VersionID, ".")
	n, err := strconv.Atoi(major)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// String 返回“ID VERSION_ID”，给原因与日志用。
func (o OSRelease) String() string {
	if o.VersionID == "" {
		return o.ID
	}
	return o.ID + " " + o.VersionID
}

// maxOSReleaseSize 是 os-release 文件的读取上限：正常文件不到 1 KiB，超长的当作损坏。
const maxOSReleaseSize = 64 << 10

// ErrOSRelease 表示 os-release 文件缺失或不能解析。
var ErrOSRelease = errors.New("os-release")

// ReadOSRelease 读 etc/os-release，不存在时读 usr/lib/os-release（os-release(5) 的查找顺序）。
func ReadOSRelease(fsys fs.FS) (OSRelease, error) {
	var firstErr error
	for _, name := range []string{"etc/os-release", "usr/lib/os-release"} {
		data, err := ReadFileLimit(fsys, name, maxOSReleaseSize)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return OSRelease{}, fmt.Errorf("%w: %w", ErrOSRelease, err)
		}
		return ParseOSRelease(data)
	}
	return OSRelease{}, fmt.Errorf("%w: %w", ErrOSRelease, firstErr)
}

// ParseOSRelease 解析 os-release 的内容。格式是 shell 兼容的 KEY=VALUE 行（os-release(5)）：值可以不加
// 引号，或用双引号、单引号括起；双引号里 \" \\ \$ \` 是转义。注释行与不合格式的行跳过（与 systemd 的读法
// 一致：一行写坏不影响其他行）。ID 没写时取 linux。值里的控制字符一律去掉，它们会进原因与日志。
func ParseOSRelease(data []byte) (OSRelease, error) {
	if !utf8.Valid(data) {
		return OSRelease{}, fmt.Errorf("%w: not valid UTF-8", ErrOSRelease)
	}
	var o OSRelease
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), maxOSReleaseSize)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok || !validEnvKey(key) {
			continue
		}
		val, ok := unquoteShell(raw)
		if !ok {
			continue
		}
		val = stripControl(val)
		switch key {
		case "ID":
			o.ID = strings.ToLower(val)
		case "ID_LIKE":
			o.IDLike = strings.Fields(strings.ToLower(val))
		case "VERSION_ID":
			o.VersionID = val
		case "VERSION_CODENAME":
			o.VersionCodename = val
		case "PRETTY_NAME":
			o.PrettyName = val
		}
	}
	if err := sc.Err(); err != nil {
		return OSRelease{}, fmt.Errorf("%w: %w", ErrOSRelease, err)
	}
	if o.ID == "" {
		o.ID = "linux"
	}
	return o, nil
}

func validEnvKey(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// unquoteShell 去掉一个值的 shell 引号。不成对的引号返回 false。
func unquoteShell(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	switch s[0] {
	case '"':
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			c := s[i]
			switch c {
			case '\\':
				if i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0 {
					i++
					b.WriteByte(s[i])
					continue
				}
				b.WriteByte(c)
			case '"':
				if strings.TrimSpace(s[i+1:]) != "" {
					return "", false
				}
				return b.String(), true
			default:
				b.WriteByte(c)
			}
		}
		return "", false
	case '\'':
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 || strings.TrimSpace(s[end+2:]) != "" {
			return "", false
		}
		return s[1 : end+1], true
	default:
		if strings.ContainsAny(s, "\"'` \t") {
			return "", false
		}
		return s, true
	}
}

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// Mount 是 /proc/self/mountinfo 的一行（proc(5)）。
type Mount struct {
	// ID 是挂载 ID。
	ID int
	// Parent 是父挂载 ID。
	Parent int
	// Device 是 major:minor，同一文件系统的不同挂载点（bind mount）相同。
	Device string
	// Root 是该挂载在其文件系统里的根。
	Root string
	// MountPoint 是挂载点（绝对路径，八进制转义已还原）。
	MountPoint string
	// Options 是每个挂载点自己的选项（ro、noexec 等）。
	Options []string
	// FSType 是文件系统类型，如 ext4、xfs、cgroup2、overlay。
	FSType string
	// Source 是挂载源，如 /dev/sda1。
	Source string
	// SuperOptions 是文件系统（超级块）的选项。
	SuperOptions []string
}

// HasOption 报告挂载点选项或超级块选项里是否有 opt（ro 两处都可能出现）。
func (m Mount) HasOption(opt string) bool {
	return slices.Contains(m.Options, opt) || slices.Contains(m.SuperOptions, opt)
}

// maxMountInfoSize 是 mountinfo 的读取上限：容器密集的主机也只有几千行。
const maxMountInfoSize = 16 << 20

// ErrMountInfo 表示 mountinfo 缺失或不能解析。
var ErrMountInfo = errors.New("mountinfo")

// ReadMountInfo 读 proc/self/mountinfo。
func ReadMountInfo(fsys fs.FS) ([]Mount, error) {
	data, err := ReadFileLimit(fsys, "proc/self/mountinfo", maxMountInfoSize)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMountInfo, err)
	}
	return ParseMountInfo(data)
}

// ParseMountInfo 解析 mountinfo 的内容（proc(5)）：
//
//	36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 - ext3 /dev/root rw,errors=continue
//
// 可选字段的个数不定，以单独的 “-” 结束。任何一行不合格式都报错：预检据此判断挂载选项与 cgroup，宁可报
// 错也不按读错的数据放行。
func ParseMountInfo(data []byte) ([]Mount, error) {
	var out []Mount
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Fields(line)
		sep := slices.Index(f, "-")
		if sep < 6 || len(f) < sep+4 {
			return nil, fmt.Errorf("%w: line %d: malformed", ErrMountInfo, n)
		}
		id, err1 := strconv.Atoi(f[0])
		parent, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || !validDevice(f[2]) {
			return nil, fmt.Errorf("%w: line %d: malformed id or device", ErrMountInfo, n)
		}
		mp := unescapeOctal(f[4])
		if !strings.HasPrefix(mp, "/") {
			return nil, fmt.Errorf("%w: line %d: mount point is not absolute", ErrMountInfo, n)
		}
		out = append(out, Mount{
			ID: id, Parent: parent, Device: f[2], Root: unescapeOctal(f[3]), MountPoint: path.Clean(mp),
			Options: strings.Split(f[5], ","), FSType: f[sep+1], Source: unescapeOctal(f[sep+2]),
			SuperOptions: strings.Split(f[sep+3], ","),
		})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMountInfo, err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: empty", ErrMountInfo)
	}
	return out, nil
}

func validDevice(s string) bool {
	maj, min, ok := strings.Cut(s, ":")
	if !ok {
		return false
	}
	_, err1 := strconv.ParseUint(maj, 10, 32)
	_, err2 := strconv.ParseUint(min, 10, 32)
	return err1 == nil && err2 == nil
}

// unescapeOctal 还原 mountinfo 里空格、制表符、换行与反斜杠的 \ooo 转义。
func unescapeOctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// MountFor 返回包含路径 p 的挂载（挂载点是 p 或 p 的祖先，取最长的；同一挂载点有多次挂载时取后挂的，即
// 可见的那个）。p 不必存在。
func MountFor(mounts []Mount, p string) (Mount, bool) {
	p = path.Clean("/" + p)
	best := -1
	for i, m := range mounts {
		if !pathWithin(p, m.MountPoint) {
			continue
		}
		if best < 0 || len(m.MountPoint) >= len(mounts[best].MountPoint) {
			best = i
		}
	}
	if best < 0 {
		return Mount{}, false
	}
	return mounts[best], true
}

// IsMountPoint 报告 p 本身是否是挂载点。
func IsMountPoint(mounts []Mount, p string) bool {
	p = path.Clean("/" + p)
	for _, m := range mounts {
		if m.MountPoint == p {
			return true
		}
	}
	return false
}

func pathWithin(p, dir string) bool {
	return dir == "/" || p == dir || strings.HasPrefix(p, dir+"/")
}

// CgroupFromMounts 按 /sys/fs/cgroup 的挂载判断 cgroup 形态：本身是 cgroup2 即统一层级；是 tmpfs 而
// /sys/fs/cgroup/unified 是 cgroup2 即混合模式；下面挂着 cgroup（v1）即 v1。
func CgroupFromMounts(mounts []Mount) string {
	m, ok := MountFor(mounts, "/sys/fs/cgroup")
	switch {
	case ok && m.MountPoint == "/sys/fs/cgroup" && m.FSType == "cgroup2":
		return CgroupV2
	case !ok || m.MountPoint != "/sys/fs/cgroup":
		return CgroupUnknown
	}
	hybrid, v1 := false, false
	for _, sub := range mounts {
		if !strings.HasPrefix(sub.MountPoint, "/sys/fs/cgroup/") {
			continue
		}
		switch sub.FSType {
		case "cgroup2":
			hybrid = true
		case "cgroup":
			v1 = true
		}
	}
	switch {
	case hybrid && v1:
		return CgroupHybrid
	case v1:
		return CgroupV1
	}
	return CgroupUnknown
}

// Interface 是 /sys/class/net 下的一个网络接口。
type Interface struct {
	// Name 是接口名。
	Name string `json:"name"`
	// MAC 是小写的硬件地址，没有时为空。
	MAC string `json:"mac,omitempty"`
	// MTU 是当前 MTU，读不到时为 0。
	MTU int `json:"mtu,omitempty"`
	// Virtual 为真时没有底层设备（/sys/class/net/<名>/device 不存在）：lo、veth、网桥、隧道等。
	Virtual bool `json:"virtual"`
}

// SystemInfo 是只读取得的主机事实。
type SystemInfo struct {
	// KernelVersion 是内核版本，取自 /proc/sys/kernel/osrelease（与 uname -r 相同）。
	KernelVersion string
	// CgroupVersion 是 cgroup 的挂载形态：v2、v1、混合或未知。
	CgroupVersion string
	// OS 是 /etc/os-release；读不到时 ID 为空。
	OS OSRelease
	// Hostname 是 /proc/sys/kernel/hostname。
	Hostname string
	// MachineID 是 /etc/machine-id（空或 uninitialized 时为空）。
	MachineID string
	// ProductUUID 是 /sys/class/dmi/id/product_uuid（小写）；只有 root 能读，读不到时为空。
	ProductUUID string
	// CPUs 是在线的 CPU 数（/sys/devices/system/cpu/online）；读不到时为 0。
	CPUs int
	// MemoryBytes 是 /proc/meminfo 的 MemTotal；读不到时为 0。
	MemoryBytes int64
	// Interfaces 是 /sys/class/net 下的接口，按名字排序。
	Interfaces []Interface
	// DefaultRoute 报告 IPv4 路由表里是否有默认路由（/proc/net/route）。
	DefaultRoute bool
	// SSHHostKeys 是 SSH 主机公钥的指纹（SHA256:<base64>，与 ssh-keygen -l 相同），排序；hub 侧的 I-04 比对
	// 它们（RFC 0004 §6.2）。接口的 IP 地址不在这里：/sys 里没有，主机 agent 另用 ip -j addr 取。
	SSHHostKeys []string
}

// ProbeSystem 从以根目录为起点的文件系统里读取主机事实，只读。fsys 通常是 os.DirFS("/")；测试里可以换成
// fstest.MapFS。
//
// 只有内核版本读不到时报错（那时 /proc 没有挂上，别的事实也不可信）；其余各项尽力读，读不到的留零值。
// cgroup 的判断先看 /proc/self/mountinfo（与预检 K-01 同一读法）；没有 mountinfo 时退回看控制文件：
// /sys/fs/cgroup/cgroup.controllers 存在即 v2 统一层级，/sys/fs/cgroup/unified/cgroup.controllers 存在
// 即混合模式，/sys/fs/cgroup 是目录即 v1。
func ProbeSystem(fsys fs.FS) (SystemInfo, error) {
	raw, err := fs.ReadFile(fsys, "proc/sys/kernel/osrelease")
	if err != nil {
		return SystemInfo{}, fmt.Errorf("read kernel version: %w", err)
	}
	info := SystemInfo{KernelVersion: strings.TrimSpace(string(raw)), CgroupVersion: CgroupUnknown}

	if mounts, err := ReadMountInfo(fsys); err == nil {
		info.CgroupVersion = CgroupFromMounts(mounts)
	} else {
		switch {
		case exists(fsys, "sys/fs/cgroup/cgroup.controllers"):
			info.CgroupVersion = CgroupV2
		case exists(fsys, "sys/fs/cgroup/unified/cgroup.controllers"):
			info.CgroupVersion = CgroupHybrid
		case isDir(fsys, "sys/fs/cgroup"):
			info.CgroupVersion = CgroupV1
		}
	}
	if o, err := ReadOSRelease(fsys); err == nil {
		info.OS = o
	}
	info.Hostname = readTrimmed(fsys, "proc/sys/kernel/hostname")
	info.MachineID = MachineID(fsys)
	info.ProductUUID = strings.ToLower(readTrimmed(fsys, "sys/class/dmi/id/product_uuid"))
	if n, err := OnlineCPUs(fsys); err == nil {
		info.CPUs = n
	}
	if m, err := ReadMemInfo(fsys); err == nil {
		info.MemoryBytes = m["MemTotal"]
	}
	info.Interfaces, _ = ReadInterfaces(fsys)
	info.DefaultRoute, _ = HasDefaultRoute(fsys)
	info.SSHHostKeys = SSHHostKeyFingerprints(fsys)
	return info, nil
}

// SSHHostKeyFingerprints 读 /etc/ssh/ssh_host_*_key.pub，返回各公钥的 SHA256 指纹（OpenSSH 的写法：
// “SHA256:” 加公钥数据的 SHA-256 的无填充 base64），排序、去重。读不了或格式不对的文件跳过。
func SSHHostKeyFingerprints(fsys fs.FS) []string {
	names, err := fs.Glob(fsys, "etc/ssh/ssh_host_*_key.pub")
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, n := range names {
		data, err := ReadFileLimit(fsys, n, 64<<10)
		if err != nil {
			continue
		}
		f := strings.Fields(string(data))
		if len(f) < 2 {
			continue
		}
		blob, err := base64.StdEncoding.DecodeString(f[1])
		if err != nil || len(blob) == 0 {
			continue
		}
		sum := sha256.Sum256(blob)
		seen["SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:])] = true
	}
	if len(seen) == 0 {
		return nil
	}
	return sortedKeys(seen)
}

// MachineID 返回 /etc/machine-id 的值；文件不存在、为空或是 systemd 首次启动前的 “uninitialized” 时返回空。
func MachineID(fsys fs.FS) string {
	v := readTrimmed(fsys, "etc/machine-id")
	if v == "uninitialized" {
		return ""
	}
	return v
}

// OnlineCPUs 解析 /sys/devices/system/cpu/online（如 0-3,6）得到在线 CPU 数。
func OnlineCPUs(fsys fs.FS) (int, error) {
	data, err := ReadFileLimit(fsys, "sys/devices/system/cpu/online", 4096)
	if err != nil {
		return 0, err
	}
	return ParseCPUList(strings.TrimSpace(string(data)))
}

// ParseCPUList 解析内核的 CPU 列表写法（0-3,6,8-9）并返回 CPU 个数。
func ParseCPUList(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty cpu list")
	}
	n := 0
	for part := range strings.SplitSeq(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(lo)
		if err != nil || a < 0 {
			return 0, fmt.Errorf("bad cpu list %q", s)
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil || b < a {
				return 0, fmt.Errorf("bad cpu list %q", s)
			}
		}
		n += b - a + 1
		if n > 1<<20 {
			return 0, fmt.Errorf("bad cpu list %q", s)
		}
	}
	return n, nil
}

// ReadMemInfo 解析 /proc/meminfo，返回各项的字节数（kB 已换算）。
func ReadMemInfo(fsys fs.FS) (map[string]int64, error) {
	data, err := ReadFileLimit(fsys, "proc/meminfo", 1<<20)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for line := range strings.SplitSeq(string(data), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil || v < 0 {
			continue
		}
		if len(f) > 1 && f[1] == "kB" {
			if v > (1<<62)/1024 {
				continue
			}
			v *= 1024
		}
		out[strings.TrimSpace(key)] = v
	}
	if _, ok := out["MemTotal"]; !ok {
		return nil, errors.New("meminfo: no MemTotal")
	}
	return out, nil
}

// ReadInterfaces 列出 /sys/class/net 下的接口。
func ReadInterfaces(fsys fs.FS) ([]Interface, error) {
	entries, err := fs.ReadDir(fsys, "sys/class/net")
	if err != nil {
		return nil, err
	}
	var out []Interface
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "bonding_masters" {
			continue
		}
		dir := "sys/class/net/" + name
		it := Interface{Name: name, MAC: strings.ToLower(readTrimmed(fsys, dir+"/address"))}
		if it.MAC == "00:00:00:00:00:00" {
			it.MAC = ""
		}
		if mtu, err := strconv.Atoi(readTrimmed(fsys, dir+"/mtu")); err == nil {
			it.MTU = mtu
		}
		it.Virtual = !exists(fsys, dir+"/device")
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b Interface) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// HasDefaultRoute 报告 /proc/net/route 里是否有目的与掩码都是 0 的路由。
func HasDefaultRoute(fsys fs.FS) (bool, error) {
	data, err := ReadFileLimit(fsys, "proc/net/route", 4<<20)
	if err != nil {
		return false, err
	}
	for i, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 8 {
			continue
		}
		if f[1] == "00000000" && f[7] == "00000000" {
			return true, nil
		}
	}
	return false, nil
}

// 列 systemd 单元文件的目录（systemd.unit(5) 的系统单元搜索路径里持久的部分；/run 下是运行期生成的，
// 不算持久化迹象）。
var unitDirs = []string{"etc/systemd/system", "usr/local/lib/systemd/system", "usr/lib/systemd/system", "lib/systemd/system"}

var unitSuffixes = []string{".service", ".socket", ".device", ".mount", ".automount", ".swap", ".target", ".path", ".timer", ".slice", ".scope"}

// UnitFiles 列出持久的 systemd 单元名（排序、去重），只看各目录的第一层（*.wants 之类的子目录不展开）。
// 入网时的系统基线（RFC 0004 §5.8）与预检 S-06 用同一个函数，两次列出的范围才一致。
func UnitFiles(fsys fs.FS) ([]string, error) {
	seen := map[string]bool{}
	var firstErr error
	found := false
	for _, dir := range unitDirs {
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		found = true
		for _, e := range entries {
			n := e.Name()
			if e.IsDir() && !slices.ContainsFunc(unitSuffixes, func(s string) bool { return strings.HasSuffix(n, s) }) {
				continue
			}
			for _, s := range unitSuffixes {
				if strings.HasSuffix(n, s) && len(n) > len(s) {
					seen[n] = true
					break
				}
			}
		}
	}
	if !found {
		if firstErr == nil {
			firstErr = fs.ErrNotExist
		}
		return nil, fmt.Errorf("list unit files: %w", firstErr)
	}
	return sortedKeys(seen), nil
}

// LoadedModules 列出 /proc/modules 里已加载的内核模块名（排序）。编入内核的模块不在这里。
func LoadedModules(fsys fs.FS) ([]string, error) {
	data, err := ReadFileLimit(fsys, "proc/modules", 4<<20)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			seen[f[0]] = true
		}
	}
	return sortedKeys(seen), nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func exists(fsys fs.FS, name string) bool {
	_, err := fs.Stat(fsys, name)
	return err == nil
}

func isDir(fsys fs.FS, name string) bool {
	st, err := fs.Stat(fsys, name)
	return err == nil && st.IsDir()
}

func readTrimmed(fsys fs.FS, name string) string {
	data, err := ReadFileLimit(fsys, name, 4096)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// ReadFileLimit 读一个文件，超过 limit 字节时报错：/proc 与 /etc 下的文件来自主机，不能假定大小有界。
func ReadFileLimit(fsys fs.FS, name string, limit int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var buf bytes.Buffer
	n, err := buf.ReadFrom(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, fmt.Errorf("%s: larger than %d bytes", name, limit)
	}
	return buf.Bytes(), nil
}
