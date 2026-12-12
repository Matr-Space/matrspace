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
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/hostops/preflight"
)

// 平台自己的配置文件（lifecycle §9.5）。
const (
	modulesLoadPath = "/etc/modules-load.d/90-matrspace.conf"
	sysctlPath      = "/etc/sysctl.d/90-matrspace.conf"
	nmConfigPath    = "/etc/NetworkManager/conf.d/90-matrspace.conf"
	fstabPath       = "/etc/fstab"
	hostsPath       = "/etc/hosts"
	hostnamePath    = "/etc/hostname"
	machineIDPath   = "/etc/machine-id"
	selinuxConfig   = "/etc/selinux/config"
)

// swapComment 是 C-01 注释掉 fstab 交换区行时加的前缀：能认出是平台注释的，要恢复时去掉它即可。
const swapComment = "# matrspace C-01: "

var (
	moduleRE    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	sysctlKeyRE = regexp.MustCompile(`^[a-z0-9_][a-z0-9_.-]{0,127}$`)
	sysctlValRE = regexp.MustCompile(`^[ -~]{1,256}$`)
	nmSpecRE    = regexp.MustCompile(`^[A-Za-z0-9_.:*?-]{1,64}$`)
	swapUnitRE  = regexp.MustCompile(`^[A-Za-z0-9:_.\\@-]{1,250}\.swap$`)
)

func fixModules(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	a, err := preflight.AnalyzeKernel(pe)
	if err != nil {
		return nil, err
	}
	var persist, load []string
	for _, o := range a.Options {
		m := o.Option.Module
		if m == "" || (o.State != preflight.OptionLoaded && o.State != preflight.OptionLoadable) {
			continue
		}
		if !moduleRE.MatchString(m) {
			return nil, fmt.Errorf("invalid module name %q", m)
		}
		if !slices.Contains(persist, m) {
			persist = append(persist, m)
		}
		if o.State == preflight.OptionLoadable && !slices.Contains(load, m) {
			load = append(load, m)
		}
	}
	slices.Sort(persist)
	content := "# Managed by MatrSpace (preflight fix K-04): kernel modules the platform and its CNI need at boot.\n" +
		strings.Join(persist, "\n") + "\n"
	var changes []string
	if err := e.register(KindModulesLoad, modulesLoadPath, CategoryPreflightFix, digestOf([]byte(content))); err != nil {
		return nil, err
	}
	wrote, err := writeFile(pe.Root, modulesLoadPath, []byte(content), 0o644)
	if err != nil {
		return nil, err
	}
	if wrote {
		changes = append(changes, "write "+modulesLoadPath)
	}
	for _, m := range load {
		if _, err := run(ctx, pe, "modprobe", m); err != nil {
			return changes, err
		}
		changes = append(changes, "modprobe "+m)
	}
	return changes, nil
}

func fixSysctls(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	want := pe.Sysctls()
	keys := make([]string, 0, len(want))
	for k, v := range want {
		if !sysctlKeyRE.MatchString(k) || !sysctlValRE.MatchString(v) {
			return nil, fmt.Errorf("invalid sysctl %q = %q", k, v)
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.WriteString("# Managed by MatrSpace (preflight fix K-05): sysctls the platform and its CNI need.\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "%s = %s\n", k, want[k])
	}
	content := []byte(b.String())
	if err := e.register(KindSysctl, sysctlPath, CategoryPreflightFix, digestOf(content)); err != nil {
		return nil, err
	}
	var changes []string
	wrote, err := writeFile(pe.Root, sysctlPath, content, 0o644)
	if err != nil {
		return nil, err
	}
	if wrote {
		changes = append(changes, "write "+sysctlPath)
	}
	if _, err := run(ctx, pe, "sysctl", "--system"); err != nil {
		return changes, err
	}
	return append(changes, "sysctl --system"), nil
}

// commentSwapLines 注释掉 fstab 里类型为 swap 的行（已注释的不动），返回新内容与改了几行。
func commentSwapLines(data []byte) ([]byte, int) {
	if data == nil {
		return nil, 0
	}
	lines := strings.Split(string(data), "\n")
	n := 0
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if f := strings.Fields(t); len(f) >= 3 && f[2] == "swap" {
			lines[i] = swapComment + l
			n++
		}
	}
	return []byte(strings.Join(lines, "\n")), n
}

func fixSwap(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	var changes []string
	fstab, err := readHostFile(pe, fstabPath)
	if err != nil {
		return nil, err
	}
	if updated, n := commentSwapLines(fstab); n > 0 {
		if err := e.register(KindFile, fstabPath, CategoryPreflightFix, ""); err != nil {
			return nil, err
		}
		if _, err := writeFile(pe.Root, fstabPath, updated, 0o644); err != nil {
			return nil, err
		}
		changes = append(changes, fmt.Sprintf("comment out %d swap lines in %s", n, fstabPath))
	}
	// 交换区还可能来自 systemd 单元（zram 生成器、GPT 自动挂载）：屏蔽它们，重启后不再打开。
	out, err := run(ctx, pe, "systemctl", "list-units", "--type=swap", "--all", "--plain", "--no-legend", "--no-pager")
	if err != nil {
		return changes, err
	}
	for l := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 || !swapUnitRE.MatchString(f[0]) {
			continue
		}
		if err := e.register(KindSystemdUnit, f[0], CategoryPreflightFix, ""); err != nil {
			return changes, err
		}
		if _, err := run(ctx, pe, "systemctl", "mask", f[0]); err != nil {
			return changes, err
		}
		changes = append(changes, "mask "+f[0])
	}
	if _, err := run(ctx, pe, "swapoff", "-a"); err != nil {
		return changes, err
	}
	return append(changes, "swapoff -a"), nil
}

func needSELinuxPermissive(ctx context.Context, _ *Env, pe *preflight.Env) (bool, error) {
	o, err := osRelease(pe)
	if err != nil || !o.IsEL() {
		return false, err
	}
	st, err := preflight.ReadSELinux(ctx, pe)
	if err != nil {
		return false, err
	}
	cfg, err := readHostFile(pe, selinuxConfig)
	if err != nil {
		return false, err
	}
	return st.Enforcing || selinuxConfigMode(cfg) == "enforcing", nil
}

func selinuxConfigMode(cfg []byte) string {
	for l := range strings.SplitSeq(string(cfg), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "SELINUX="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func fixSELinuxPermissive(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	var changes []string
	cfg, err := readHostFile(pe, selinuxConfig)
	if err != nil {
		return nil, err
	}
	if selinuxConfigMode(cfg) == "enforcing" {
		lines := strings.Split(string(cfg), "\n")
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "SELINUX=") {
				lines[i] = "SELINUX=permissive"
			}
		}
		if err := e.register(KindFile, selinuxConfig, CategoryPreflightFix, ""); err != nil {
			return nil, err
		}
		if _, err := writeFile(pe.Root, selinuxConfig, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			return nil, err
		}
		changes = append(changes, "SELINUX=permissive in "+selinuxConfig)
	}
	if st, err := preflight.ReadSELinux(ctx, pe); err == nil && st.Enforcing {
		if _, err := run(ctx, pe, "setenforce", "0"); err != nil {
			return changes, err
		}
		changes = append(changes, "setenforce 0")
	}
	return changes, nil
}

func verifySELinuxPermissive(ctx context.Context, e *Env, pe *preflight.Env) error {
	need, err := needSELinuxPermissive(ctx, e, pe)
	if err != nil {
		return err
	}
	if need {
		return errors.New("SELinux is still enforcing")
	}
	return nil
}

func needFirewallDisable(ctx context.Context, _ *Env, pe *preflight.Env) (bool, error) {
	st, err := preflight.InspectFirewall(ctx, pe)
	if err != nil {
		return false, err
	}
	return st.Kind == preflight.FirewallFirewalld || st.Kind == preflight.FirewallUFW, nil
}

func fixFirewallDisable(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	st, err := preflight.InspectFirewall(ctx, pe)
	if err != nil {
		return nil, err
	}
	switch st.Kind {
	case preflight.FirewallFirewalld:
		if err := e.register(KindSystemdUnit, "firewalld.service", CategoryPreflightFix, ""); err != nil {
			return nil, err
		}
		if _, err := run(ctx, pe, "systemctl", "disable", "--now", "firewalld.service"); err != nil {
			return nil, err
		}
		return []string{"disable firewalld.service"}, nil
	case preflight.FirewallUFW:
		if err := e.register(KindFirewallRule, "ufw:state:disabled", CategoryPreflightFix, ""); err != nil {
			return nil, err
		}
		if _, err := run(ctx, pe, "ufw", "disable"); err != nil {
			return nil, err
		}
		return []string{"ufw disable"}, nil
	}
	return nil, nil
}

func verifyFirewallDisabled(ctx context.Context, e *Env, pe *preflight.Env) error {
	need, err := needFirewallDisable(ctx, e, pe)
	if err != nil {
		return err
	}
	if need {
		return errors.New("the firewall is still active")
	}
	return nil
}

// ufwSpec 把端口段写成 ufw 的形式（30000:32767/tcp）。
func ufwSpec(r preflight.PortRange) string {
	if r.From == r.To {
		return fmt.Sprintf("%d/%s", r.From, r.Protocol)
	}
	return fmt.Sprintf("%d:%d/%s", r.From, r.To, r.Protocol)
}

func fixFirewall(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	st, err := preflight.InspectFirewall(ctx, pe)
	if err != nil {
		return nil, err
	}
	var changes []string
	switch st.Kind {
	case preflight.FirewallFirewalld:
		// 平台专用的服务 matrspace 带全部端口，加进节点网卡所在的区（RFC 0004 §6.2 C-03“写入平台专用的区或表”）。
		if err := e.register(KindFirewallRule, "firewalld:service:matrspace", CategoryPreflightFix, ""); err != nil {
			return nil, err
		}
		if _, err := pe.Exec.Run(ctx, "firewall-cmd", "--permanent", "--info-service=matrspace"); err != nil {
			if _, err := run(ctx, pe, "firewall-cmd", "--permanent", "--new-service=matrspace"); err != nil {
				return nil, err
			}
			changes = append(changes, "firewalld service matrspace")
		}
		for _, r := range pe.ClusterPorts(true) {
			if _, err := run(ctx, pe, "firewall-cmd", "--permanent", "--service=matrspace", "--add-port="+r.String()); err != nil {
				return changes, err
			}
		}
		if err := e.register(KindFirewallRule, "firewalld:zone:"+st.Zone+":service:matrspace", CategoryPreflightFix, ""); err != nil {
			return changes, err
		}
		if _, err := run(ctx, pe, "firewall-cmd", "--permanent", "--zone="+st.Zone, "--add-service=matrspace"); err != nil {
			return changes, err
		}
		if _, err := run(ctx, pe, "firewall-cmd", "--reload"); err != nil {
			return changes, err
		}
		return append(changes, "allow "+portsString(pe.ClusterPorts(true))+" in zone "+st.Zone), nil
	case preflight.FirewallUFW:
		for _, r := range st.Missing {
			spec := ufwSpec(r)
			if err := e.register(KindFirewallRule, "ufw:allow:"+spec, CategoryPreflightFix, ""); err != nil {
				return changes, err
			}
			if _, err := run(ctx, pe, "ufw", "allow", spec, "comment", "matrspace"); err != nil {
				return changes, err
			}
			changes = append(changes, "ufw allow "+spec)
		}
		return changes, nil
	case preflight.FirewallOther:
		return nil, fmt.Errorf("input chains %s drop by default; the platform does not edit them (open the ports, or authorize %s)",
			strings.Join(st.DropChains, ", "), FixC03Disable)
	}
	return nil, nil
}

func portsString(rs []preflight.PortRange) string {
	var s []string
	for _, r := range rs {
		s = append(s, r.String())
	}
	return strings.Join(s, " ")
}

func fixNetworkManager(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	if pe.Params.CNI == nil || len(pe.Params.CNI.NMUnmanaged) == 0 {
		return nil, errors.New("no CNI interface patterns given")
	}
	for _, p := range pe.Params.CNI.NMUnmanaged {
		if !nmSpecRE.MatchString(p) {
			return nil, fmt.Errorf("invalid NetworkManager device spec %q", p)
		}
	}
	// “+=” 追加，不覆盖管理员自己列的不受管设备（NetworkManager.conf(5)）。
	content := []byte("# Managed by MatrSpace (preflight fix C-04): interfaces the CNI creates.\n[keyfile]\nunmanaged-devices+=" +
		strings.Join(pe.Params.CNI.NMUnmanaged, ";") + "\n")
	if err := e.register(KindNMConfig, nmConfigPath, CategoryPreflightFix, digestOf(content)); err != nil {
		return nil, err
	}
	var changes []string
	wrote, err := writeFile(pe.Root, nmConfigPath, content, 0o644)
	if err != nil {
		return nil, err
	}
	if wrote {
		changes = append(changes, "write "+nmConfigPath)
	}
	if _, err := run(ctx, pe, "systemctl", "reload", "NetworkManager.service"); err != nil {
		return changes, err
	}
	return append(changes, "reload NetworkManager"), nil
}

// hostsBlock 由受管 hosts 条目生成受管段的行；地址与名字逐个校验，挡住写进 /etc/hosts 的注入。
func hostsBlock(entries []preflight.HostsEntry) ([]string, error) {
	var out []string
	for _, he := range entries {
		ip, err := netip.ParseAddr(he.IP)
		if err != nil || ip.Zone() != "" {
			return nil, fmt.Errorf("hosts entry address %q is not an IP", he.IP)
		}
		if len(he.Names) == 0 {
			return nil, fmt.Errorf("hosts entry %s has no names", ip)
		}
		for _, n := range he.Names {
			if !preflight.ValidDNSName(n) {
				return nil, fmt.Errorf("hosts entry name %q is not a DNS name", n)
			}
		}
		out = append(out, ip.String()+" "+strings.Join(he.Names, " "))
	}
	return out, nil
}

func fixHosts(_ context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	block, err := hostsBlock(pe.Params.HostsEntries)
	if err != nil {
		return nil, err
	}
	if len(block) == 0 {
		return nil, errors.New("no hosts entries given")
	}
	cur, err := readHostFile(pe, hostsPath)
	if err != nil {
		return nil, err
	}
	updated, err := replaceBlock(cur, block)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", hostsPath, err)
	}
	if err := e.register(KindHostsBlock, hostsPath, CategoryPreflightFix, ""); err != nil {
		return nil, err
	}
	wrote, err := writeFile(pe.Root, hostsPath, updated, 0o644)
	if err != nil || !wrote {
		return nil, err
	}
	return []string{fmt.Sprintf("managed block with %d entries in %s", len(block), hostsPath)}, nil
}

// verifyHosts 读回受管段：名字解析由下一次预检确认（解析器对 /etc/hosts 有几秒的缓存）。
func verifyHosts(_ context.Context, _ *Env, pe *preflight.Env) error {
	want, err := hostsBlock(pe.Params.HostsEntries)
	if err != nil {
		return err
	}
	cur, err := readHostFile(pe, hostsPath)
	if err != nil {
		return err
	}
	if got := managedBlock(cur); !slices.Equal(got, want) {
		return fmt.Errorf("%s managed block is %q, want %q", hostsPath, got, want)
	}
	return nil
}

func fixHostname(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	want := pe.Params.Hostname
	if !preflight.ValidHostname(want) {
		return nil, fmt.Errorf("spec.hostname %q is not a lowercase DNS-1123 label", want)
	}
	if err := e.register(KindFile, hostnamePath, CategoryPreflightFix, ""); err != nil {
		return nil, err
	}
	if _, err := run(ctx, pe, "hostnamectl", "set-hostname", want); err != nil {
		return nil, err
	}
	return []string{"hostname " + want}, nil
}

func fixMachineID(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	if err := e.register(KindFile, machineIDPath, CategoryPreflightFix, ""); err != nil {
		return nil, err
	}
	// systemd-machine-id-setup 只初始化空的或不存在的 machine-id；首次启动前的 “uninitialized” 先清空。
	if cur, err := readHostFile(pe, machineIDPath); err != nil {
		return nil, err
	} else if len(cur) > 0 {
		if _, err := writeFile(pe.Root, machineIDPath, nil, 0o444); err != nil {
			return nil, err
		}
	}
	if _, err := run(ctx, pe, "systemd-machine-id-setup"); err != nil {
		return nil, err
	}
	return []string{"systemd-machine-id-setup"}, nil
}

// validTimeServer 报告时间源的写法是否合法：IP 或 DNS 名字（在 chrony 配置里单独成一个词）。
func validTimeServer(s string) bool {
	if _, err := netip.ParseAddr(s); err == nil {
		return true
	}
	return preflight.ValidDNSName(s)
}

// chronyFiles 返回 chrony 的主配置与服务名（Debian 系与 EL 系不同）。
func chronyFiles(format string) (conf, unit string) {
	if format == FormatDeb {
		return "/etc/chrony/chrony.conf", "chrony.service"
	}
	return "/etc/chrony.conf", "chronyd.service"
}

// chronyBlock 是 T-01 写进 chrony 主配置末尾的受管段（RFC 0004 §6.3）：站点的时间源；只在第一次更新时
// 允许跳变（makestep 1.0 1）；此后单次超过 60 秒的偏差一律不采纳、只告警，chronyd 也不退出（maxchange
// 60 1 -1）。写在末尾是因为 chrony 对同一指令取后出现的值，发行版主配置里的 makestep 在 confdir 之后。
func chronyBlock(servers []string) []string {
	out := []string{"# preflight fix T-01: site time servers (RFC 0004 §6.3)"}
	for _, s := range servers {
		out = append(out, "server "+s+" iburst")
	}
	return append(out, "makestep 1.0 1", "maxchange 60 1 -1")
}

func fixTimeSync(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	if pe.Params.TimeSource != preflight.TimeSourceSite {
		return nil, fmt.Errorf("T-01 is fixable only with time source %s", preflight.TimeSourceSite)
	}
	if len(e.TimeServers) == 0 || len(e.TimeServers) > 4 {
		return nil, fmt.Errorf("need 1 to 4 site time servers, got %d", len(e.TimeServers))
	}
	for _, s := range e.TimeServers {
		if !validTimeServer(s) {
			return nil, fmt.Errorf("time server %q is not an IP or DNS name", s)
		}
	}
	o, err := osRelease(pe)
	if err != nil {
		return nil, err
	}
	format := PackageFormat(o)
	if format == "" {
		return nil, fmt.Errorf("no package format for %s", o)
	}
	got, err := installPackages(ctx, e, pe, format, PackagesForFix(format, FixT01))
	changes := prefix("package ", got)
	if err != nil {
		return changes, err
	}
	conf, unit := chronyFiles(format)
	cur, err := readHostFile(pe, conf)
	if err != nil {
		return changes, err
	}
	if cur == nil {
		return changes, fmt.Errorf("%s does not exist", conf)
	}
	updated, err := replaceBlock(cur, chronyBlock(e.TimeServers))
	if err != nil {
		return changes, fmt.Errorf("%s: %w", conf, err)
	}
	if err := e.register(KindFile, conf, CategoryPreflightFix, ""); err != nil {
		return changes, err
	}
	if wrote, err := writeFile(pe.Root, conf, updated, 0o644); err != nil {
		return changes, err
	} else if wrote {
		changes = append(changes, "time servers in "+conf)
	}
	for _, args := range [][]string{{"enable", unit}, {"restart", unit}} {
		if _, err := run(ctx, pe, "systemctl", args...); err != nil {
			return changes, err
		}
	}
	return append(changes, "restart "+unit), nil
}

func verifyTimeSync(ctx context.Context, e *Env, pe *preflight.Env) error {
	o, err := osRelease(pe)
	if err != nil {
		return err
	}
	conf, unit := chronyFiles(PackageFormat(o))
	cur, err := readHostFile(pe, conf)
	if err != nil {
		return err
	}
	if got := managedBlock(cur); !slices.Equal(got, chronyBlock(e.TimeServers)) {
		return fmt.Errorf("%s does not carry the site time servers", conf)
	}
	out, _ := pe.Exec.Run(ctx, "systemctl", "is-active", unit)
	if strings.TrimSpace(string(out)) != "active" {
		return fmt.Errorf("%s is not running", unit)
	}
	return nil
}
