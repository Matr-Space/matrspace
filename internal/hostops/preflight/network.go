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
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/hostops"
)

func checkDefaultRoute(_ context.Context, e *Env) Result {
	const id = "N-01"
	ok, err := hostops.HasDefaultRoute(e.fsys())
	if err != nil {
		return failed(id, err)
	}
	if ok {
		return pass(id, "default-route", "an IPv4 default route exists")
	}
	return pass(id, "no-default-route", "no IPv4 default route (recorded only; N-02 must still select an address)")
}

// Addr 是接口上的一个 IPv4 地址（ip -j addr 的 addr_info）。
type Addr struct {
	Interface string
	Prefix    netip.Prefix
	// Dynamic 为真时地址来自 DHCP（有租期）。
	Dynamic bool
}

type ipAddrJSON struct {
	IfName   string `json:"ifname"`
	AddrInfo []struct {
		Family    string `json:"family"`
		Local     string `json:"local"`
		PrefixLen int    `json:"prefixlen"`
		Dynamic   bool   `json:"dynamic"`
	} `json:"addr_info"`
}

// ParseIPAddrJSON 解析 ip -j -4 addr show 的输出。
func ParseIPAddrJSON(data []byte) ([]Addr, error) {
	var links []ipAddrJSON
	if err := json.Unmarshal(data, &links); err != nil {
		return nil, fmt.Errorf("parse ip -j addr: %w", err)
	}
	var out []Addr
	for _, l := range links {
		for _, a := range l.AddrInfo {
			if a.Family != "inet" {
				continue
			}
			ip, err := netip.ParseAddr(a.Local)
			if err != nil || !ip.Is4() || a.PrefixLen < 0 || a.PrefixLen > 32 {
				return nil, fmt.Errorf("parse ip -j addr: bad address %q/%d", a.Local, a.PrefixLen)
			}
			out = append(out, Addr{Interface: l.IfName, Prefix: netip.PrefixFrom(ip, a.PrefixLen), Dynamic: a.Dynamic})
		}
	}
	return out, nil
}

// ParseIPRouteGetJSON 解析 ip -j -4 route get <地址> 的输出，返回出接口与源地址。
func ParseIPRouteGetJSON(data []byte) (dev string, src netip.Addr, err error) {
	var routes []struct {
		Dev     string `json:"dev"`
		PrefSrc string `json:"prefsrc"`
	}
	if err := json.Unmarshal(data, &routes); err != nil {
		return "", netip.Addr{}, fmt.Errorf("parse ip -j route get: %w", err)
	}
	if len(routes) == 0 || routes[0].PrefSrc == "" {
		return "", netip.Addr{}, errors.New("no route with a source address")
	}
	src, err = netip.ParseAddr(routes[0].PrefSrc)
	if err != nil {
		return "", netip.Addr{}, fmt.Errorf("parse ip -j route get: %w", err)
	}
	return routes[0].Dev, src, nil
}

// NodeAddr 是 N-02 选出的节点地址。
type NodeAddr struct {
	Addr
	// Selected 为真时是按到 hub 的路由自动选出的（Host.spec.network.nodeIP 没填），需要管理员确认后写进 spec。
	Selected bool
}

// errNoHubAddress 表示既没有 nodeIP，也没有 hub 地址可以选路由。
var errNoHubAddress = errors.New("no nodeIP and no hub address to select one")

// errNodeIPAbsent 表示 nodeIP 不在任何接口上，或到 hub 的路由选不出地址。
var errNodeIPAbsent = errors.New("node IP not found")

// SelectNodeAddr 按 N-02 选节点地址：Host.spec.network.nodeIP 必须在某个接口上（声明了接口时还须在那个
// 接口上）；没填 nodeIP 而声明了接口时，取那个接口上唯一的 IPv4 地址；都没填时取到 hub 入口的路由的源地址。
// 选不出唯一的地址都算“选不出”。
func SelectNodeAddr(ctx context.Context, e *Env) (NodeAddr, error) {
	return memoize(e, "node-addr", func() (NodeAddr, error) {
		out, err := e.runner().Run(ctx, "ip", "-j", "-4", "addr", "show")
		if err != nil {
			return NodeAddr{}, fmt.Errorf("ip -j -4 addr show: %w", err)
		}
		addrs, err := ParseIPAddrJSON(out)
		if err != nil {
			return NodeAddr{}, err
		}
		find := func(ip netip.Addr) (Addr, bool) {
			i := slices.IndexFunc(addrs, func(a Addr) bool { return a.Prefix.Addr() == ip })
			if i < 0 {
				return Addr{}, false
			}
			return addrs[i], true
		}
		if s := e.Params.NodeIP; s != "" {
			ip, err := netip.ParseAddr(s)
			if err != nil || !ip.Is4() {
				return NodeAddr{}, fmt.Errorf("nodeIP %q is not an IPv4 address", s)
			}
			a, ok := find(ip)
			if !ok {
				return NodeAddr{}, fmt.Errorf("%w: nodeIP %s is not on any interface", errNodeIPAbsent, ip)
			}
			if e.Params.Interface != "" && a.Interface != e.Params.Interface {
				return NodeAddr{}, fmt.Errorf("%w: nodeIP %s is on %s, not on the declared interface %s", errNodeIPAbsent, ip, a.Interface, e.Params.Interface)
			}
			return NodeAddr{Addr: a}, nil
		}
		if iface := e.Params.Interface; iface != "" {
			var on []Addr
			for _, a := range addrs {
				if a.Interface == iface && !a.Prefix.Addr().IsLoopback() {
					on = append(on, a)
				}
			}
			switch len(on) {
			case 1:
				return NodeAddr{Addr: on[0], Selected: true}, nil
			case 0:
				return NodeAddr{}, fmt.Errorf("%w: interface %s has no IPv4 address", errNodeIPAbsent, iface)
			default:
				return NodeAddr{}, fmt.Errorf("%w: interface %s has %d IPv4 addresses; declare nodeIP", errNodeIPAbsent, iface, len(on))
			}
		}
		hub := e.Params.HubDialAddress
		if hub == "" {
			return NodeAddr{}, errNoHubAddress
		}
		host, _, err := net.SplitHostPort(hub)
		if err != nil {
			host = hub
		}
		dst, err := netip.ParseAddr(host)
		if err != nil {
			ips, lerr := e.network().LookupHost(ctx, host)
			if lerr != nil {
				return NodeAddr{}, fmt.Errorf("%w: resolve hub %s: %w", errNodeIPAbsent, host, lerr)
			}
			for _, s := range ips {
				if a, err := netip.ParseAddr(s); err == nil && a.Is4() {
					dst = a
					break
				}
			}
			if !dst.IsValid() {
				return NodeAddr{}, fmt.Errorf("%w: hub %s has no IPv4 address", errNodeIPAbsent, host)
			}
		}
		rout, err := e.runner().Run(ctx, "ip", "-j", "-4", "route", "get", dst.String())
		if err != nil {
			return NodeAddr{}, fmt.Errorf("%w: no route to the hub %s: %w", errNodeIPAbsent, dst, err)
		}
		_, src, err := ParseIPRouteGetJSON(rout)
		if err != nil {
			return NodeAddr{}, fmt.Errorf("%w: route to the hub %s: %w", errNodeIPAbsent, dst, err)
		}
		a, ok := find(src)
		if !ok {
			return NodeAddr{}, fmt.Errorf("%w: route source %s is not on any interface", errNodeIPAbsent, src)
		}
		return NodeAddr{Addr: a, Selected: true}, nil
	})
}

func checkNodeIP(ctx context.Context, e *Env) Result {
	const id = "N-02"
	a, err := SelectNodeAddr(ctx, e)
	switch {
	case errors.Is(err, errNoHubAddress):
		return skipped(id, "no-hub-address", "no nodeIP declared and no hub address given")
	case errors.Is(err, errNodeIPAbsent):
		return reject(id, "no-node-ip", "%v", err)
	case err != nil:
		return failed(id, err)
	}
	how := "declared"
	switch {
	case a.Selected && e.Params.Interface != "":
		how = "the only address on the declared interface; confirm it in Host.spec.network"
	case a.Selected:
		how = "selected by the route to the hub; confirm it in Host.spec.network"
	}
	if a.Dynamic {
		return warn(id, "dhcp-address", "node IP %s on %s (%s) is a DHCP lease; make sure the lease is reserved", a.Prefix.Addr(), a.Interface, how)
	}
	return pass(id, "node-ip", "node IP %s on %s (%s)", a.Prefix.Addr(), a.Interface, how)
}

func checkHubReachable(ctx context.Context, e *Env) Result {
	const id = "N-03"
	if e.Hub == nil {
		return skipped(id, "no-hub-probe", "no hub connection configured")
	}
	if err := e.Hub.DialHub(ctx); err != nil {
		return reject(id, "hub-unreachable", "%v", err)
	}
	return pass(id, "hub-reachable", "hub ingress verified with the pinned anchor")
}

// dnsName 是 DNS-1123 子域名（小写，标签至多 63 个字符，总长至多 253）。
var dnsName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?(\.[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*$`)

// ValidDNSName 报告 s 是否是 DNS-1123 子域名。
func ValidDNSName(s string) bool { return len(s) <= 253 && dnsName.MatchString(s) }

// dnsLabel 是 DNS-1123 标签。
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// ValidHostname 报告 s 是否是合法的主机名：小写 DNS-1123 标签（N-05；节点名）。
func ValidHostname(s string) bool { return dnsLabel.MatchString(s) }

// NameStatus 是 N-04 对一个名字的判定。
type NameStatus struct {
	Name string
	// Want 是受管 hosts 条目里给的地址，没有时为空。
	Want string
	// Got 是解析到的地址。
	Got []string
	// Err 是解析错误。
	Err error
}

// OK 报告名字是否解析正确：能解析，且有期望地址时包含它。
func (s NameStatus) OK() bool {
	return s.Err == nil && (s.Want == "" || slices.Contains(s.Got, s.Want))
}

// ResolveNames 按 N-04 解析 Params.Names（是 IP 的跳过）。
func ResolveNames(ctx context.Context, e *Env) ([]NameStatus, error) {
	var out []NameStatus
	for _, n := range e.Params.Names {
		if _, err := netip.ParseAddr(n); err == nil {
			continue
		}
		if !ValidDNSName(n) {
			return nil, fmt.Errorf("invalid name %q", n)
		}
		st := NameStatus{Name: n}
		for _, he := range e.Params.HostsEntries {
			if slices.Contains(he.Names, n) {
				st.Want = he.IP
				break
			}
		}
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		st.Got, st.Err = e.network().LookupHost(lctx, n)
		cancel()
		out = append(out, st)
	}
	return out, nil
}

func checkNameResolution(ctx context.Context, e *Env) Result {
	const id = "N-04"
	if len(e.Params.Names) == 0 {
		return skipped(id, "no-names", "no registry or endpoint names given")
	}
	sts, err := ResolveNames(ctx, e)
	if err != nil {
		return failed(id, err)
	}
	var bad, fix []string
	for _, s := range sts {
		if s.OK() {
			continue
		}
		desc := s.Name
		if s.Err != nil {
			desc += " (does not resolve)"
		} else {
			desc += " (resolves to " + list(s.Got, 3) + ", want " + s.Want + ")"
		}
		if s.Want != "" {
			fix = append(fix, desc)
		} else {
			bad = append(bad, desc)
		}
	}
	switch {
	case len(bad) > 0:
		return reject(id, "name-unresolvable", "%s; with no DNS, use IPs or give hosts entries", list(append(bad, fix...), 4))
	case len(fix) > 0:
		return fixable(id, "name-wrong", "%s; fixable with the managed hosts block", list(fix, 4))
	}
	if len(sts) == 0 {
		return pass(id, "ips-only", "all endpoints are IP addresses")
	}
	return pass(id, "names-resolve", "%d names resolve", len(sts))
}

func checkHostname(_ context.Context, e *Env) Result {
	const id = "N-05"
	data, err := hostops.ReadFileLimit(e.fsys(), "proc/sys/kernel/hostname", 256)
	if err != nil {
		return failed(id, fmt.Errorf("read hostname: %w", err))
	}
	cur := strings.TrimSpace(string(data))
	want := e.Params.Hostname
	switch {
	case want != "" && !ValidHostname(want):
		return failed(id, fmt.Errorf("spec.hostname %q is not a lowercase DNS-1123 label", want))
	case want != "" && cur != want:
		return fixable(id, "hostname-mismatch", "hostname is %q, spec.hostname is %q", cur, want)
	case want == "" && !ValidHostname(cur):
		return reject(id, "hostname-invalid", "hostname %q is not a lowercase DNS-1123 label", cur)
	}
	return pass(id, "hostname-ok", "hostname %q", cur)
}

func checkPorts(_ context.Context, e *Env) Result {
	const id = "N-06"
	var ports []Port
	for _, r := range e.ClusterPorts(false) {
		ports = append(ports, portRange(r.From, r.To, r.Protocol)...)
	}
	used, err := e.portsInUse(ports)
	if err != nil {
		return failed(id, err)
	}
	if len(used) > 0 {
		return reject(id, "ports-in-use", "%s", list(used, 4))
	}
	return pass(id, "ports-free", "%s are free", portList(e.ClusterPorts(false)))
}

// peerProbeTimeout 是 N-07 每次连接的上限。
const peerProbeTimeout = 3 * time.Second

func checkPeers(ctx context.Context, e *Env) Result {
	const id = "N-07"
	if len(e.Params.PeerProbe) == 0 {
		return skipped(id, "no-peers", "no peer probe requested")
	}
	var fatal, soft []string
	for _, t := range e.Params.PeerProbe {
		ip, err := netip.ParseAddr(t.Address)
		if err != nil {
			return failed(id, fmt.Errorf("peer address %q: %w", t.Address, err))
		}
		for _, p := range t.TCPPorts {
			if p < 1 || p > 65535 {
				return failed(id, fmt.Errorf("peer port %d out of range", p))
			}
			addr := netip.AddrPortFrom(ip, uint16(p)).String()
			if err := e.network().DialTCP(ctx, addr, peerProbeTimeout); err != nil {
				if e.controlPlane() && (p == 2379 || p == 2380) {
					fatal = append(fatal, addr)
				} else {
					soft = append(soft, addr)
				}
			}
		}
	}
	switch {
	case len(fatal) > 0:
		return reject(id, "etcd-peer-unreachable", "cannot reach %s", list(append(fatal, soft...), 4))
	case len(soft) > 0:
		return warn(id, "peer-unreachable", "cannot reach %s", list(soft, 4))
	}
	return pass(id, "peers-reachable", "all peer ports reachable")
}

// ARP 探测的次数与每次等待（N-09）。
const (
	arpTries = 3
	arpWait  = time.Second
)

func checkVIP(ctx context.Context, e *Env) Result {
	const id = "N-09"
	if e.Params.VIPProbe == "" {
		return skipped(id, "no-vip", "no VIP probe requested")
	}
	vip, err := netip.ParseAddr(e.Params.VIPProbe)
	if err != nil || !vip.Is4() {
		return failed(id, fmt.Errorf("VIP %q is not an IPv4 address", e.Params.VIPProbe))
	}
	node, err := SelectNodeAddr(ctx, e)
	if err != nil {
		return failed(id, fmt.Errorf("node address: %w", err))
	}
	switch {
	case vip == node.Prefix.Addr():
		return reject(id, "vip-is-node-ip", "VIP %s is this host's node IP", vip)
	case !node.Prefix.Masked().Contains(vip):
		return reject(id, "vip-other-subnet", "VIP %s is not in the node subnet %s of %s", vip, node.Prefix.Masked(), node.Interface)
	}
	mac, answered, err := e.network().ARPProbe(ctx, node.Interface, node.Prefix.Addr(), vip, arpTries, arpWait)
	if err != nil {
		return failed(id, fmt.Errorf("ARP probe for %s on %s: %w", vip, node.Interface, err))
	}
	if answered {
		return reject(id, "vip-in-use", "VIP %s is answered by %s on %s", vip, mac, node.Interface)
	}
	return pass(id, "vip-free", "VIP %s is unanswered on %s (%d ARP tries)", vip, node.Interface, arpTries)
}

func checkRegistryReachable(ctx context.Context, e *Env) Result {
	const id = "N-11"
	if e.Hub == nil {
		return skipped(id, "no-hub-probe", "no registry connection configured")
	}
	if err := e.Hub.ProbeRegistry(ctx); err != nil {
		return reject(id, "registry-unreachable", "%v", err)
	}
	return pass(id, "registry-reachable", "registry verified with the platform root")
}

var ifNameRE = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,15}$`)

func validIfName(s string) bool { return ifNameRE.MatchString(s) }
