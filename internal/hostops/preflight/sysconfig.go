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
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
)

func checkSwap(_ context.Context, e *Env) Result {
	const id = "C-01"
	swaps, err := ActiveSwaps(e.fsys())
	if err != nil {
		return failed(id, err)
	}
	if len(swaps) > 0 {
		return fixable(id, "swap-on", "swap is on (%s); kubelet does not start with swap by default", list(swaps, 4))
	}
	return pass(id, "swap-off", "no active swap")
}

// ActiveSwaps 返回 /proc/swaps 里的交换区（第一行是表头）。
func ActiveSwaps(fsys fs.FS) ([]string, error) {
	data, err := hostops.ReadFileLimit(fsys, "proc/swaps", 1<<20)
	if err != nil {
		return nil, fmt.Errorf("read /proc/swaps: %w", err)
	}
	var out []string
	for i, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); i > 0 && len(f) > 0 {
			out = append(out, f[0])
		}
	}
	return out, nil
}

// SELinuxState 是 EL 主机的 SELinux 状态（C-02）。
type SELinuxState struct {
	// Enabled 为真时 SELinux 开着（enforcing 或 permissive）。
	Enabled bool
	// Enforcing 为真时是 enforcing。
	Enforcing bool
	// ContainerSELinux 为真时 container-selinux 已装。
	ContainerSELinux bool
}

// ReadSELinux 读 /sys/fs/selinux/enforce（没有即 disabled），并用 rpm -q 查 container-selinux。
func ReadSELinux(ctx context.Context, e *Env) (SELinuxState, error) {
	return memoize(e, "selinux", func() (SELinuxState, error) {
		var st SELinuxState
		data, err := hostops.ReadFileLimit(e.fsys(), "sys/fs/selinux/enforce", 16)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return st, nil
		case err != nil:
			return st, fmt.Errorf("read SELinux mode: %w", err)
		}
		st.Enabled = true
		st.Enforcing = strings.TrimSpace(string(data)) == "1"
		out, err := e.output(ctx, "rpm", "-q", "container-selinux")
		switch {
		case err == nil:
			st.ContainerSELinux = true
		case strings.Contains(out, "is not installed"):
		default:
			return st, fmt.Errorf("rpm -q container-selinux: %w: %s", err, firstLine(out))
		}
		return st, nil
	})
}

func checkSELinux(ctx context.Context, e *Env) Result {
	const id = "C-02"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	if !o.IsEL() {
		return skipped(id, "not-el", "SELinux is checked on EL only (this is %s)", o)
	}
	st, err := ReadSELinux(ctx, e)
	if err != nil {
		return failed(id, err)
	}
	switch {
	case !st.Enabled:
		return warn(id, "selinux-disabled", "SELinux is disabled")
	case !st.ContainerSELinux:
		return fixable(id, "container-selinux-missing", "SELinux is %s but container-selinux is not installed", modeName(st.Enforcing))
	}
	return pass(id, "selinux-"+modeName(st.Enforcing), "SELinux is %s with container-selinux", modeName(st.Enforcing))
}

func modeName(enforcing bool) string {
	if enforcing {
		return "enforcing"
	}
	return "permissive"
}

// PortRange 是一段端口（From = To 时是单个端口）。
type PortRange struct {
	From, To int
	// Protocol 是 tcp 或 udp。
	Protocol string
}

// String 返回 6443/tcp 或 2379-2380/tcp（firewalld 的写法）。
func (r PortRange) String() string {
	if r.From == r.To {
		return fmt.Sprintf("%d/%s", r.From, r.Protocol)
	}
	return fmt.Sprintf("%d-%d/%s", r.From, r.To, r.Protocol)
}

// contains 报告 r 是否完全覆盖 o。
func (r PortRange) contains(o PortRange) bool {
	return r.Protocol == o.Protocol && r.From <= o.From && o.To <= r.To
}

// ClusterPorts 返回 RFC 0004 §6.2 N-06 的端口清单：控制面档位另加 6443、2379–2380、10257、10259；
// 所有节点 10250 与 NodePort 段 30000–32767；加 CNI 适配层的端口。interNodeOnly 为真时只留节点之间要通的
// （C-03 的防火墙放行），CNI 只在本机用的端口不放行。
func (e *Env) ClusterPorts(interNodeOnly bool) []PortRange {
	var out []PortRange
	if e.controlPlane() {
		out = append(out, PortRange{6443, 6443, "tcp"}, PortRange{2379, 2380, "tcp"}, PortRange{10257, 10257, "tcp"}, PortRange{10259, 10259, "tcp"})
	}
	out = append(out, PortRange{10250, 10250, "tcp"}, PortRange{30000, 32767, "tcp"})
	if c := e.Params.CNI; c != nil {
		for _, p := range c.Ports {
			if interNodeOnly && !p.InterNode {
				continue
			}
			r := PortRange{p.Number, p.Number, p.Protocol}
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

// FirewallKind 是主机上在用的防火墙前端。
type FirewallKind string

// 防火墙前端的取值。
const (
	FirewallNone      FirewallKind = "none"
	FirewallFirewalld FirewallKind = "firewalld"
	FirewallUFW       FirewallKind = "ufw"
	// FirewallOther 是只用 nftables 或 iptables 规则、输入链默认丢弃的主机。
	FirewallOther FirewallKind = "other"
)

// FirewallState 是 C-03 看到的防火墙状态。
type FirewallState struct {
	Kind FirewallKind
	// Zone 是 firewalld 的区（节点网卡所在的区，或默认区）。
	Zone string
	// Missing 是没有放行的端口段（firewalld、ufw）。
	Missing []PortRange
	// DropChains 是输入链默认丢弃的链（FirewallOther），如 inet filter/input。
	DropChains []string
}

// InspectFirewall 判断在用的防火墙与缺的放行（C-03 与它的修复共用）。
func InspectFirewall(ctx context.Context, e *Env) (FirewallState, error) {
	return memoize(e, "firewall", func() (FirewallState, error) { return inspectFirewall(ctx, e) })
}

func inspectFirewall(ctx context.Context, e *Env) (FirewallState, error) {
	required := e.ClusterPorts(true)
	if on, err := e.unitActive(ctx, "firewalld.service"); err != nil {
		return FirewallState{}, err
	} else if on {
		zone, err := firewalldZone(ctx, e)
		if err != nil {
			return FirewallState{}, err
		}
		covered, err := firewalldOpen(ctx, e, zone)
		if err != nil {
			return FirewallState{}, err
		}
		return FirewallState{Kind: FirewallFirewalld, Zone: zone, Missing: uncovered(required, covered)}, nil
	}
	if out, err := e.output(ctx, "ufw", "status"); err == nil && strings.HasPrefix(out, "Status: active") {
		return FirewallState{Kind: FirewallUFW, Missing: uncovered(required, ParseUFWStatus(out))}, nil
	}
	chains, err := dropInputChains(ctx, e)
	if err != nil {
		return FirewallState{}, err
	}
	if len(chains) > 0 {
		return FirewallState{Kind: FirewallOther, DropChains: chains}, nil
	}
	return FirewallState{Kind: FirewallNone}, nil
}

func uncovered(required, covered []PortRange) []PortRange {
	var out []PortRange
	for _, r := range required {
		if !slices.ContainsFunc(covered, func(c PortRange) bool { return c.contains(r) }) {
			out = append(out, r)
		}
	}
	return out
}

var zoneRE = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// firewalldZone 返回节点网卡所在的区；没指定网卡或网卡不在任何区时取默认区。
func firewalldZone(ctx context.Context, e *Env) (string, error) {
	if iface := e.Params.Interface; iface != "" && validIfName(iface) {
		if out, err := e.output(ctx, "firewall-cmd", "--get-zone-of-interface="+iface); err == nil && zoneRE.MatchString(out) {
			return out, nil
		}
	}
	out, err := e.output(ctx, "firewall-cmd", "--get-default-zone")
	if err != nil {
		return "", fmt.Errorf("firewall-cmd --get-default-zone: %w: %s", err, firstLine(out))
	}
	if !zoneRE.MatchString(out) {
		return "", fmt.Errorf("firewall-cmd --get-default-zone: unexpected output %q", firstLine(out))
	}
	return out, nil
}

// firewalldOpen 列出区里放行的端口：直接放行的端口，加区里各服务的端口（含平台的 matrspace 服务与
// firewalld 自带的 kubelet、etcd-client 一类服务）。
func firewalldOpen(ctx context.Context, e *Env, zone string) ([]PortRange, error) {
	out, err := e.output(ctx, "firewall-cmd", "--zone="+zone, "--list-ports")
	if err != nil {
		return nil, fmt.Errorf("firewall-cmd --list-ports: %w: %s", err, firstLine(out))
	}
	covered := parsePortList(strings.Fields(out))
	svcs, err := e.output(ctx, "firewall-cmd", "--zone="+zone, "--list-services")
	if err != nil {
		return nil, fmt.Errorf("firewall-cmd --list-services: %w: %s", err, firstLine(svcs))
	}
	for i, s := range strings.Fields(svcs) {
		if i >= 64 || !zoneRE.MatchString(s) {
			break
		}
		info, err := e.output(ctx, "firewall-cmd", "--info-service="+s)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(info, "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ports:"); ok {
				covered = append(covered, parsePortList(strings.Fields(rest))...)
			}
		}
	}
	return covered, nil
}

// parsePortList 解析 6443/tcp、2379-2380/tcp、30000:32767/tcp 一类写法；不认的跳过。没写协议的
// （ufw 的 6443）两种协议都算。
func parsePortList(items []string) []PortRange {
	var out []PortRange
	for _, it := range items {
		spec, proto, hasProto := strings.Cut(it, "/")
		protos := []string{proto}
		if !hasProto {
			protos = []string{"tcp", "udp"}
		} else if proto != "tcp" && proto != "udp" {
			continue
		}
		lo, hi, isRange := strings.Cut(strings.ReplaceAll(spec, ":", "-"), "-")
		from, err1 := strconv.Atoi(lo)
		to := from
		var err2 error
		if isRange {
			to, err2 = strconv.Atoi(hi)
		}
		if err1 != nil || err2 != nil || from < 1 || to > 65535 || from > to {
			continue
		}
		for _, p := range protos {
			out = append(out, PortRange{from, to, p})
		}
	}
	return out
}

// ParseUFWStatus 从 ufw status 的输出里取 ALLOW 的端口规则（不分来源；应用配置名如 OpenSSH 不认）。
func ParseUFWStatus(out string) []PortRange {
	var items []string
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		action := f[1]
		if f[1] == "(v6)" && len(f) > 2 {
			action = f[2]
		}
		if action == "ALLOW" {
			items = append(items, f[0])
		}
	}
	return parsePortList(items)
}

// dropInputChains 找输入钩子上默认丢弃的链：先看 nft list chains，没有 nft 时看 iptables -S INPUT。
func dropInputChains(ctx context.Context, e *Env) ([]string, error) {
	if e.onPath("nft") {
		out, err := e.output(ctx, "nft", "list", "chains")
		if err != nil {
			return nil, fmt.Errorf("nft list chains: %w: %s", err, firstLine(out))
		}
		return ParseNFTDropInput(out), nil
	}
	if e.onPath("iptables") {
		out, err := e.output(ctx, "iptables", "-S", "INPUT")
		if err != nil {
			return nil, fmt.Errorf("iptables -S INPUT: %w: %s", err, firstLine(out))
		}
		if slices.Contains(strings.Split(out, "\n"), "-P INPUT DROP") {
			return []string{"iptables filter/INPUT"}, nil
		}
	}
	return nil, nil
}

// ParseNFTDropInput 从 nft list chains 的输出里找 hook input 且 policy drop 的基链，写成 “inet filter/input”。
func ParseNFTDropInput(out string) []string {
	var res []string
	table, chain := "", ""
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) >= 3 && f[0] == "table":
			table = f[1] + " " + f[2]
		case len(f) >= 2 && f[0] == "chain":
			chain = f[1]
		case strings.Contains(line, "hook input") && strings.Contains(line, "policy drop"):
			res = append(res, table+"/"+chain)
		}
	}
	return res
}

func checkFirewall(ctx context.Context, e *Env) Result {
	const id = "C-03"
	st, err := InspectFirewall(ctx, e)
	if err != nil {
		return failed(id, err)
	}
	ports := e.ClusterPorts(true)
	switch st.Kind {
	case FirewallFirewalld, FirewallUFW:
		if len(st.Missing) == 0 {
			return pass(id, string(st.Kind)+"-open", "%s allows %s", st.Kind, portList(ports))
		}
		where := string(st.Kind)
		if st.Zone != "" {
			where += " zone " + st.Zone
		}
		return fixable(id, "ports-blocked", "%s does not allow %s", where, portList(st.Missing))
	case FirewallOther:
		// 平台不往别人的表里加规则；另建一张表也放不行：nftables 里任一基链的 drop 都是终结的，别的表里的
		// accept 改变不了它。所以这里只能告警，节点间是否真通由 N-07 在认领时实测。
		return warn(id, "input-policy-drop", "input chains %s drop by default; make sure they accept %s (not fixable by the platform)",
			strings.Join(st.DropChains, ", "), portList(ports))
	}
	return pass(id, "no-firewall", "no active firewall filters input")
}

func portList(rs []PortRange) string {
	var s []string
	for _, r := range rs {
		s = append(s, r.String())
	}
	return list(s, 8)
}

// NMKeyfileUnmanaged 计算 NetworkManager 生效的 [keyfile] unmanaged-devices：先读 NetworkManager.conf，
// 再按文件名顺序读 conf.d 下的片段（/usr/lib、/run、/etc 三处同名时 /etc 优先）；“=” 覆盖，“+=” 追加，
// “-=” 去掉（NetworkManager.conf(5)）。
func NMKeyfileUnmanaged(fsys fs.FS) ([]string, error) {
	files := []string{"etc/NetworkManager/NetworkManager.conf"}
	byName := map[string]string{}
	for _, dir := range []string{"usr/lib/NetworkManager/conf.d", "run/NetworkManager/conf.d", "etc/NetworkManager/conf.d"} {
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			continue
		}
		for _, en := range entries {
			if !en.IsDir() && strings.HasSuffix(en.Name(), ".conf") {
				byName[en.Name()] = dir + "/" + en.Name()
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(byName)) {
		files = append(files, byName[n])
	}
	var cur []string
	for _, f := range files {
		data, err := hostops.ReadFileLimit(fsys, f, 1<<20)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		section := ""
		for line := range strings.SplitSeq(string(data), "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
				continue
			}
			if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
				section = strings.TrimSpace(t[1 : len(t)-1])
				continue
			}
			if section != "keyfile" {
				continue
			}
			k, v, ok := strings.Cut(t, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			items := splitNMList(v)
			switch k {
			case "unmanaged-devices":
				cur = items
			case "unmanaged-devices+":
				for _, it := range items {
					if !slices.Contains(cur, it) {
						cur = append(cur, it)
					}
				}
			case "unmanaged-devices-":
				cur = slices.DeleteFunc(cur, func(s string) bool { return slices.Contains(items, s) })
			}
		}
	}
	return cur, nil
}

func splitNMList(v string) []string {
	var out []string
	for it := range strings.SplitSeq(v, ";") {
		if t := strings.TrimSpace(it); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// NMMissingUnmanaged 返回 CNI 要求而 NetworkManager 生效配置里没有的不受管接口规格。
func NMMissingUnmanaged(e *Env) ([]string, error) {
	if e.Params.CNI == nil {
		return nil, nil
	}
	have, err := NMKeyfileUnmanaged(e.fsys())
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, w := range e.Params.CNI.NMUnmanaged {
		if !slices.Contains(have, w) {
			missing = append(missing, w)
		}
	}
	return missing, nil
}

func checkNetworkManager(ctx context.Context, e *Env) Result {
	const id = "C-04"
	on, err := e.unitActive(ctx, "NetworkManager.service")
	if err != nil {
		return failed(id, err)
	}
	if !on {
		return pass(id, "networkmanager-inactive", "NetworkManager is not running")
	}
	if e.Params.CNI == nil || len(e.Params.CNI.NMUnmanaged) == 0 {
		return skipped(id, "no-cni-patterns", "no CNI interface patterns given")
	}
	missing, err := NMMissingUnmanaged(e)
	if err != nil {
		return failed(id, err)
	}
	if len(missing) > 0 {
		return fixable(id, "cni-interfaces-managed", "NetworkManager would manage %s", strings.Join(missing, ";"))
	}
	return pass(id, "cni-interfaces-unmanaged", "NetworkManager leaves %s alone", strings.Join(e.Params.CNI.NMUnmanaged, ";"))
}

var proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "all_proxy"}

// systemEnvironment 读 /etc/environment 与 systemd 的 DefaultEnvironment（system.conf 与 system.conf.d），
// 后读的覆盖先读的。
func systemEnvironment(fsys fs.FS) (map[string]string, error) {
	env := map[string]string{}
	data, err := hostops.ReadFileLimit(fsys, "etc/environment", 1<<20)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if k, v, ok := strings.Cut(t, "="); ok {
			env[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	files := []string{"etc/systemd/system.conf"}
	for _, dir := range []string{"usr/lib/systemd/system.conf.d", "etc/systemd/system.conf.d"} {
		if entries, err := fs.ReadDir(fsys, dir); err == nil {
			for _, en := range entries {
				if strings.HasSuffix(en.Name(), ".conf") {
					files = append(files, dir+"/"+en.Name())
				}
			}
		}
	}
	for _, f := range files {
		data, err := hostops.ReadFileLimit(fsys, f, 1<<20)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			v, ok := strings.CutPrefix(strings.TrimSpace(line), "DefaultEnvironment=")
			if !ok {
				continue
			}
			for _, kv := range splitQuoted(v) {
				if k, val, ok := strings.Cut(kv, "="); ok {
					env[k] = val
				}
			}
		}
	}
	return env, nil
}

// splitQuoted 按空白切分 systemd 的赋值列表，双引号括起的部分不切。
func splitQuoted(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case (r == ' ' || r == '\t') && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// noProxyCovers 报告 NO_PROXY 的各项是否覆盖 target（主机名、IP 或 CIDR）：* 覆盖一切；名字项覆盖自身与
// 子域（.example.com 只覆盖子域）；IP 项覆盖同一 IP；CIDR 项覆盖其中的 IP 与更小的网段。
func noProxyCovers(entries []string, target string) bool {
	tPrefix, tIsPrefix := parsePrefixOrAddr(target)
	for _, raw := range entries {
		ent := strings.ToLower(strings.TrimSpace(raw))
		if ent == "" {
			continue
		}
		if ent == "*" {
			return true
		}
		if p, ok := parsePrefixOrAddr(ent); ok {
			if tIsPrefix && p.Bits() <= tPrefix.Bits() && p.Contains(tPrefix.Addr()) {
				return true
			}
			continue
		}
		if tIsPrefix {
			continue
		}
		host := strings.ToLower(target)
		if h, _, ok := strings.Cut(ent, ":"); ok {
			ent = h
		}
		switch {
		case strings.HasPrefix(ent, "."):
			if strings.HasSuffix(host, ent) {
				return true
			}
		case host == ent || strings.HasSuffix(host, "."+ent):
			return true
		}
	}
	return false
}

func parsePrefixOrAddr(s string) (netip.Prefix, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

func checkProxy(_ context.Context, e *Env) Result {
	const id = "C-05"
	env, err := systemEnvironment(e.fsys())
	if err != nil {
		return failed(id, err)
	}
	var set []string
	for _, k := range proxyVars {
		if env[k] != "" {
			set = append(set, k)
		}
	}
	if len(set) == 0 {
		return pass(id, "no-proxy", "no system-wide proxy is set")
	}
	noProxy := env["NO_PROXY"] + "," + env["no_proxy"]
	entries := strings.Split(noProxy, ",")
	if len(e.Params.NoProxyTargets) == 0 {
		return warn(id, "proxy-set", "%s set system-wide; cannot verify NO_PROXY coverage (no targets given)", strings.Join(set, ", "))
	}
	var uncoveredTargets []string
	for _, t := range e.Params.NoProxyTargets {
		if !noProxyCovers(entries, t) {
			uncoveredTargets = append(uncoveredTargets, t)
		}
	}
	if len(uncoveredTargets) > 0 {
		return warn(id, "no-proxy-incomplete", "%s set system-wide and NO_PROXY does not cover %s", strings.Join(set, ", "), list(uncoveredTargets, 4))
	}
	return pass(id, "no-proxy-covers", "%s set; NO_PROXY covers the hub, registry and cluster ranges", strings.Join(set, ", "))
}
