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

package inventory

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 网络规则标识（KindNetRule）的写法：“<类别>:<值>”，类别是下面几种之一。清理按类别逐条删，从不
// 整表清空（RFC 0004 §11.2：网络规则按表名或链名删除；lifecycle §9.7.6）。标识里因此没有“表”这一段
// 可以写成通配：iptables 的链在哪张表里由清理去找，登记的只是链名或链名前缀；值里的模式只能是
// 末尾一个 *（前缀匹配），* 之前至少 minLiteralPrefix 个字符。
//
// 名字自由的写法（例如 iptables:filter:*）不接受：标识里任何一段写成通配，清理就会删掉整张表里
// 的链（复核发现 iptables:filter:*、nft:* 曾能登记）。
const (
	// RuleIPTablesChain 是 iptables（nft 与 legacy 两种后端都算）的链名或前缀模式，如 CILIUM_*：
	// 删这些链与跳到它们的规则。内置链（INPUT、FORWARD 等）不能登记，模式也不能匹配到它们。
	RuleIPTablesChain = "iptables-chain"
	// RuleIPRulePref 是策略路由规则的优先级（ip rule del pref N），1–32765：0、32766、32767 是内核
	// 自带的 local、main、default 三条。
	RuleIPRulePref = "ip-rule-pref"
	// RuleRouteTable 是路由表号（ip route flush table N）：不能是 0 与 253–255（default、main、local）。
	RuleRouteTable = "route-table"
	// RuleTCFilter 是 tc 过滤器（BPF 程序）的名字或前缀模式：只删名字匹配的过滤器。
	RuleTCFilter = "tc-filter"
	// RuleXDPProgram 是 XDP 程序的名字或前缀模式：只卸下名字匹配的程序，不动别人的 XDP。
	RuleXDPProgram = "xdp-program"
)

// RuleClasses 是网络规则标识的全部类别。
var RuleClasses = []string{RuleIPTablesChain, RuleIPRulePref, RuleRouteTable, RuleTCFilter, RuleXDPProgram}

var (
	// iptables 的链名：内核限 28 个字符（XT_EXTENSION_MAXNAMELEN − 1），可带末尾一个 *。
	chainRE = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,28}\*?$`)
	// BPF 程序名，可带末尾一个 *。
	progNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}\*?$`)
	// 防火墙规则标识的字符。
	ruleNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/=@+-]{2,127}$`)
	// nft 的表名。
	nftTableRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
)

// builtinChains 是 iptables 各表的内置链：删不掉，只能清空，所以任何登记都不能指向它们。
var builtinChains = []string{"INPUT", "OUTPUT", "FORWARD", "PREROUTING", "POSTROUTING"}

// nftFamilies 是 nft 的地址族。
var nftFamilies = []string{"ip", "ip6", "inet", "arp", "bridge", "netdev"}

// protectedNFTTables 是别人的 nft 表：iptables-nft 与 ebtables-nft 的表、firewalld 自己的表。删了
// 它们等于清空主机的整套规则。
var protectedNFTTables = []string{"filter", "nat", "mangle", "raw", "security", "broute", "firewalld"}

// validateNetRule 核对网络规则标识（见 RuleIPTablesChain 等）。
func validateNetRule(s string) error {
	class, val, ok := strings.Cut(s, ":")
	if !ok || val == "" {
		return fmt.Errorf("not <class>:<value> (class one of %s)", strings.Join(RuleClasses, ", "))
	}
	switch class {
	case RuleIPTablesChain:
		if !chainRE.MatchString(val) {
			return errors.New("not an iptables chain name or prefix pattern (at most 28 characters, optional trailing *)")
		}
		if err := checkPattern(val); err != nil {
			return err
		}
		for _, b := range builtinChains {
			if nameMatches(val, b) {
				return fmt.Errorf("covers the built-in chain %s", b)
			}
		}
	case RuleIPRulePref:
		n, err := decimal(val, 32765)
		if err != nil || n < 1 {
			return errors.New("ip rule preference must be 1-32765 (0, 32766 and 32767 are the kernel's local, main and default rules)")
		}
	case RuleRouteTable:
		n, err := decimal(val, math.MaxUint32)
		if err != nil || n < 1 || (n >= 253 && n <= 255) {
			return errors.New("route table must be 1-4294967295 and not 253-255 (default, main, local)")
		}
	case RuleTCFilter, RuleXDPProgram:
		if !progNameRE.MatchString(val) {
			return errors.New("not a BPF program name or prefix pattern (optional trailing *)")
		}
		if err := checkPattern(val); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown rule class %q (want one of %s)", class, strings.Join(RuleClasses, ", "))
	}
	return nil
}

// validateFirewallRule 核对防火墙规则标识：“<后端>:<…>”，后端是 firewalld、ufw、nft，指名预检修复
// （C-03，lifecycle §9.5）加上的那一条，例如 firewalld:service:matrspace、
// firewalld:zone:public:service:matrspace、ufw:allow:6443/tcp、nft:inet:matrspace。
//
// 平台加的规则名字都是确定的，所以不接受模式；每一段都不能为空；nft 只能指名一张表
// （nft:<族>:<表>），且不能是 iptables-nft、firewalld 自己的表。
func validateFirewallRule(s string) error {
	if strings.ContainsAny(s, "*?") {
		return errors.New("firewall rules name exactly what was added; patterns are not allowed")
	}
	if !ruleNameRE.MatchString(s) {
		return errors.New("not a rule identifier")
	}
	backend, rest, _ := strings.Cut(s, ":")
	parts := strings.Split(rest, ":")
	if rest == "" || slices.Contains(parts, "") {
		return errors.New("not <backend>:<component>[:…] with non-empty components")
	}
	switch backend {
	case "firewalld", "ufw":
	case "nft":
		if len(parts) != 2 || !slices.Contains(nftFamilies, parts[0]) || !nftTableRE.MatchString(parts[1]) {
			return fmt.Errorf("nft rules name a table: nft:<family>:<table>, family one of %s", strings.Join(nftFamilies, ", "))
		}
		if slices.Contains(protectedNFTTables, parts[1]) {
			return fmt.Errorf("the nft table %q belongs to iptables-nft or firewalld", parts[1])
		}
	default:
		return fmt.Errorf("unknown firewall backend %q (want firewalld, ufw or nft)", backend)
	}
	return nil
}

// nameMatches 表示名字或前缀模式 pattern（只允许末尾一个 *）匹配 name。
func nameMatches(pattern, name string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(name, prefix)
	}
	return pattern == name
}

// decimal 解析规范写法的十进制整数（没有正号、前导零），不超过 max。
func decimal(s string, max uint64) (uint64, error) {
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, err
	}
	if strconv.FormatUint(n, 10) != s || n > max {
		return 0, fmt.Errorf("%q is not a canonical decimal number <= %d", s, max)
	}
	return n, nil
}
