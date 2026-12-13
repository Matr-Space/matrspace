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
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"strconv"
)

// 本文件解析 iproute2 的 JSON 输出（ip -j、tc -j；Ubuntu 24.04、Rocky 9、Debian 13 的 iproute2 都是 6.x）。
// 只取用到的字段，别的字段忽略；字段的类型不对时报错，不猜。空输出（没有任何对象时有的子命令什么也不
// 打印）按空列表处理。

// Link 是一个网络接口。
type Link struct {
	Name string `json:"name"`
	// XDP 是挂在接口上的 XDP 程序。
	XDP []XDPAttachment `json:"xdp,omitempty"`
}

// XDPAttachment 是一个挂着的 XDP 程序。
type XDPAttachment struct {
	// Mode 是内核的 XDP_ATTACHED_*：1 驱动、2 通用（skb）、3 硬件卸载。
	Mode int `json:"mode"`
	// Name 是程序名（内核截到 15 个字符）；读不到时为空，这时不卸（判断不了是谁的）。
	Name string `json:"name,omitempty"`
}

// XDP 挂载方式（include/uapi/linux/if_link.h 的 XDP_ATTACHED_*）。
const (
	xdpAttachedDrv   = 1
	xdpAttachedSKB   = 2
	xdpAttachedHW    = 3
	xdpAttachedMulti = 4
)

// xdpOffKeyword 返回卸下某种方式的 XDP 程序时 ip link set 用的词。
func xdpOffKeyword(mode int) (string, bool) {
	switch mode {
	case xdpAttachedDrv:
		return "xdpdrv", true
	case xdpAttachedSKB:
		return "xdpgeneric", true
	case xdpAttachedHW:
		return "xdpoffload", true
	}
	return "", false
}

type jsonBPFProg struct {
	Name string `json:"name"`
}

type jsonXDP struct {
	Mode     int          `json:"mode"`
	Prog     *jsonBPFProg `json:"prog"`
	Attached []struct {
		Mode int          `json:"mode"`
		Prog *jsonBPFProg `json:"prog"`
	} `json:"attached"`
}

// decodeArray 解析一个 JSON 数组；空输出是空数组。
func decodeArray(data []byte, v any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("unexpected JSON: %w", err)
	}
	return nil
}

// ParseLinks 解析 ip -j link show：接口名与挂着的 XDP 程序（iproute2 iplink_xdp.c 的 xdp_dump_json：
// 单一方式时是 xdp.mode 与 xdp.prog，多种方式同时挂时 mode 为 4，各方式在 xdp.attached 里）。
func ParseLinks(data []byte) ([]Link, error) {
	var raw []struct {
		IfName string   `json:"ifname"`
		XDP    *jsonXDP `json:"xdp"`
	}
	if err := decodeArray(data, &raw); err != nil {
		return nil, err
	}
	out := make([]Link, 0, len(raw))
	for _, r := range raw {
		if r.IfName == "" {
			return nil, fmt.Errorf("unexpected JSON: an interface without ifname")
		}
		l := Link{Name: r.IfName}
		if x := r.XDP; x != nil {
			if x.Mode == xdpAttachedMulti || len(x.Attached) > 0 {
				for _, a := range x.Attached {
					l.XDP = append(l.XDP, XDPAttachment{Mode: a.Mode, Name: progName(a.Prog)})
				}
			} else if x.Mode != 0 {
				l.XDP = append(l.XDP, XDPAttachment{Mode: x.Mode, Name: progName(x.Prog)})
			}
		}
		out = append(out, l)
	}
	return out, nil
}

func progName(p *jsonBPFProg) string {
	if p == nil {
		return ""
	}
	return p.Name
}

// ParseNetNamespaces 解析 ip -j netns list。
func ParseNetNamespaces(data []byte) ([]string, error) {
	var raw []struct {
		Name string `json:"name"`
	}
	if err := decodeArray(data, &raw); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if r.Name == "" {
			return nil, fmt.Errorf("unexpected JSON: a network namespace without a name")
		}
		out = append(out, r.Name)
	}
	return out, nil
}

// Rule 是一条策略路由规则。
type Rule struct {
	Family   string `json:"family"`
	Priority int    `json:"priority"`
	// Table 是表名或表号（local、main、2004）。
	Table string `json:"table,omitempty"`
}

// ParseRules 解析 ip -j rule show（family 由调用方给出：-4 或 -6）。
func ParseRules(data []byte, family string) ([]Rule, error) {
	var raw []struct {
		Priority *int   `json:"priority"`
		Table    string `json:"table"`
	}
	if err := decodeArray(data, &raw); err != nil {
		return nil, err
	}
	out := make([]Rule, 0, len(raw))
	for _, r := range raw {
		if r.Priority == nil {
			return nil, fmt.Errorf("unexpected JSON: a rule without priority")
		}
		out = append(out, Rule{Family: family, Priority: *r.Priority, Table: r.Table})
	}
	return out, nil
}

// ParseRouteCount 解析 ip -j route show table N，返回路由条数。
func ParseRouteCount(data []byte) (int, error) {
	var raw []json.RawMessage
	if err := decodeArray(data, &raw); err != nil {
		return 0, err
	}
	return len(raw), nil
}

// Address 是接口上的一个地址。
type Address struct {
	Link   string       `json:"link"`
	Prefix netip.Prefix `json:"prefix"`
}

// ParseAddresses 解析 ip -j addr show。
func ParseAddresses(data []byte) ([]Address, error) {
	var raw []struct {
		IfName   string `json:"ifname"`
		AddrInfo []struct {
			Local     string `json:"local"`
			PrefixLen int    `json:"prefixlen"`
		} `json:"addr_info"`
	}
	if err := decodeArray(data, &raw); err != nil {
		return nil, err
	}
	var out []Address
	for _, r := range raw {
		for _, a := range r.AddrInfo {
			ip, err := netip.ParseAddr(a.Local)
			if err != nil {
				return nil, fmt.Errorf("unexpected JSON: address %q on %s: %w", a.Local, r.IfName, err)
			}
			// PrefixFrom 保留主机位：这里要的是地址本身加前缀长度。
			pfx := netip.PrefixFrom(ip, a.PrefixLen)
			if !pfx.IsValid() {
				return nil, fmt.Errorf("unexpected JSON: prefix length %d for %s on %s", a.PrefixLen, a.Local, r.IfName)
			}
			out = append(out, Address{Link: r.IfName, Prefix: pfx})
		}
	}
	return out, nil
}

// ParseClsactDevices 解析 tc -j qdisc show，返回挂着 clsact 或 ingress 排队规则的接口（tc 过滤器只能挂在
// 它们上面）以及每个接口可查的方向。
func ParseClsactDevices(data []byte) (map[string][]string, error) {
	var raw []struct {
		Kind string `json:"kind"`
		Dev  string `json:"dev"`
	}
	if err := decodeArray(data, &raw); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range raw {
		switch r.Kind {
		case "clsact":
			out[r.Dev] = []string{"ingress", "egress"}
		case "ingress":
			if _, ok := out[r.Dev]; !ok {
				out[r.Dev] = []string{"ingress"}
			}
		}
	}
	return out, nil
}

// TCFilter 是一个 BPF 类型的 tc 过滤器。
type TCFilter struct {
	Dev       string `json:"dev"`
	Direction string `json:"direction"`
	Protocol  string `json:"protocol"`
	Pref      int    `json:"pref"`
	Chain     int    `json:"chain,omitempty"`
	Handle    string `json:"handle"`
	// BPFName 是加载时给的名字（TCA_BPF_NAME，Cilium 写的是 cil_from_netdev-eth0 这样的段名），ProgName
	// 是内核里的程序名。按名字匹配时两者任一匹配即可。
	BPFName  string `json:"bpfName,omitempty"`
	ProgName string `json:"progName,omitempty"`
}

// Matches 表示过滤器的名字匹配某个模式。
func (f TCFilter) Matches(patterns []string) bool {
	return matchAny(patterns, f.BPFName) || matchAny(patterns, f.ProgName)
}

// ParseTCFilters 解析 tc -j filter show dev D <方向>（tc/f_bpf.c 的 bpf_print_opt：options 里的 handle、
// bpf_name 与 prog.name）。只取 kind 为 bpf 且带 handle 的项：不带 options 的是同一优先级的链头。
func ParseTCFilters(data []byte, dev, direction string) ([]TCFilter, error) {
	var raw []struct {
		Protocol string `json:"protocol"`
		Pref     int    `json:"pref"`
		Kind     string `json:"kind"`
		Chain    int    `json:"chain"`
		Options  *struct {
			Handle  string       `json:"handle"`
			BPFName string       `json:"bpf_name"`
			Prog    *jsonBPFProg `json:"prog"`
		} `json:"options"`
	}
	if err := decodeArray(data, &raw); err != nil {
		return nil, err
	}
	var out []TCFilter
	for _, r := range raw {
		if r.Kind != "bpf" || r.Options == nil || r.Options.Handle == "" {
			continue
		}
		if !protocolRE.MatchString(r.Protocol) || r.Pref <= 0 || !handleRE(r.Options.Handle) {
			return nil, fmt.Errorf("unexpected JSON: bpf filter on %s %s without protocol, pref or a valid handle", dev, direction)
		}
		out = append(out, TCFilter{
			Dev: dev, Direction: direction, Protocol: r.Protocol, Pref: r.Pref, Chain: r.Chain,
			Handle: r.Options.Handle, BPFName: r.Options.BPFName, ProgName: progName(r.Options.Prog),
		})
	}
	return out, nil
}

// protocolRE 核对 tc 打印的协议名（all、ip、802.1Q……）：它会作为参数原样交给 tc filter del。
var protocolRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.]{0,15}$`)

// handleRE 核对 tc 的过滤器句柄（0x1 这样的十六进制）：它会作为参数原样交给 tc filter del。
func handleRE(h string) bool {
	if len(h) < 3 || len(h) > 10 || h[:2] != "0x" {
		return false
	}
	_, err := strconv.ParseUint(h[2:], 16, 32)
	return err == nil
}

// matchName 表示名字匹配模式（登记的写法：* 匹配任意串，? 匹配一个字符；名字里没有 /）。
func matchName(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}

func matchAny(patterns []string, name string) bool {
	if name == "" {
		return false
	}
	for _, p := range patterns {
		if matchName(p, name) {
			return true
		}
	}
	return false
}
