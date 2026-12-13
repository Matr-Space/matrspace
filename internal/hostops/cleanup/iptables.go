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
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// iptables 的清理只删登记的链（Cilium 的 CILIUM_*）与 kubelet 的两条链，以及别的链里跳到它们的规则，
// 从不清空整张表（RFC 0004 §11.2 白名单；原型的清理第 3、4 版对 filter/nat/mangle/raw 做 -F、-X，会连带
// 删掉管理员与 firewalld 的规则）。做法：iptables-save 读出当前的规则，算出要删的规则与链，交给
// iptables-restore --noflush 一次提交（每张表原子地生效）：
//
//	*nat
//	-D POSTROUTING -m comment --comment "cilium-feeder: CILIUM_POST_nat" -j CILIUM_POST_nat
//	-F CILIUM_POST_nat
//	-X CILIUM_POST_nat
//	COMMIT
//
// -D 的规则写法原样取自 iptables-save 的 -A 行，引号与转义由 iptables-restore 自己解析；-F 与 -X 总带
// 链名，只作用于要删的链。

// iptablesBackend 是一种 iptables 命令：地址族（iptables、ip6tables）× 后端（系统默认的，多半是 nft；
// legacy）。
type iptablesBackend struct {
	// Name 是命令名（iptables、ip6tables、iptables-legacy、ip6tables-legacy）。
	Name string
	// procNames 是 legacy 后端的表名文件：文件不存在或为空时说明内核里没有 legacy 的表，不运行
	// iptables-legacy-save（运行它可能把 ip_tables 模块加载进来）。
	procNames string
}

func (b iptablesBackend) save() string    { return b.Name + "-save" }
func (b iptablesBackend) restore() string { return b.Name + "-restore" }

// iptablesBackends 是要查的四种命令（lifecycle §9.7.6：iptables-nft 与 -legacy 都在时两边都清；kubelet
// 的链在 ip6tables 里也有）。系统默认的 iptables 就是 legacy 时，legacy 一遍查到的是同一份规则，已经删
// 掉，什么也不做。
var iptablesBackends = []iptablesBackend{
	{Name: "iptables"},
	{Name: "ip6tables"},
	{Name: "iptables-legacy", procNames: "/proc/net/ip_tables_names"},
	{Name: "ip6tables-legacy", procNames: "/proc/net/ip6_tables_names"},
}

// IPTablesChain 是某个后端、某张表里的一条链。
type IPTablesChain struct {
	Backend string `json:"backend"`
	Table   string `json:"table"`
	Name    string `json:"name"`
}

// String 返回 iptables-legacy/nat/CILIUM_POST_nat 这样的写法。
func (c IPTablesChain) String() string { return c.Backend + "/" + c.Table + "/" + c.Name }

// iptTable 是 iptables-save 输出里的一张表。
type iptTable struct {
	Name   string
	Chains []iptChain
	Rules  []iptRule
}

type iptChain struct {
	Name string
	// Builtin 表示内置链（策略不是 “-”）：内置链删不掉，也从不是清理的对象。
	Builtin bool
}

type iptRule struct {
	// Chain 是规则所在的链。
	Chain string
	// Spec 是 -A 之后的整段（含链名），原样用于 -D。
	Spec string
	// Target 是 -j/-g 的目标，没有时为空。
	Target string
}

var (
	errIPTablesSave = errors.New("unexpected iptables-save output")
	tableNameRE     = regexp.MustCompile(`^[a-z]{1,32}$`)
	saveChainNameRE = regexp.MustCompile(`^[^\s"'*]{1,64}$`)
)

// ParseIPTablesSave 解析 iptables-save 的输出（各表以 *<表> 开头、COMMIT 结束；:<链> <策略> [包:字节]
// 声明链；-A <链> … 是规则；# 开头的是注释，iptables-nft-save 用它提示还有 legacy 的表）。不认识的行、
// 没有声明的链、没有 COMMIT 的表都报错：解析错了的规则表上算出来的删除是错的。
func ParseIPTablesSave(data []byte) ([]iptTable, error) {
	var out []iptTable
	var cur *iptTable
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	n := 0
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: line %d: %s", errIPTablesSave, n, fmt.Sprintf(format, a...))
	}
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), "\r")
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "*"):
			if cur != nil {
				return nil, bad("table %s starts before %s is committed", line[1:], cur.Name)
			}
			if !tableNameRE.MatchString(line[1:]) {
				return nil, bad("table name %q", truncate(line[1:], 40))
			}
			out = append(out, iptTable{Name: line[1:]})
			cur = &out[len(out)-1]
		case line == "COMMIT":
			if cur == nil {
				return nil, bad("COMMIT outside a table")
			}
			cur = nil
		case strings.HasPrefix(line, ":"):
			if cur == nil {
				return nil, bad("chain declaration outside a table")
			}
			f := strings.Fields(line[1:])
			if len(f) < 2 || !saveChainNameRE.MatchString(f[0]) {
				return nil, bad("chain declaration %q", truncate(line, 80))
			}
			cur.Chains = append(cur.Chains, iptChain{Name: f[0], Builtin: f[1] != "-"})
		case strings.HasPrefix(line, "-A "):
			if cur == nil {
				return nil, bad("rule outside a table")
			}
			spec := line[len("-A "):]
			toks, err := tokenizeRule(spec)
			if err != nil {
				return nil, bad("%v", err)
			}
			if len(toks) == 0 || !slices.ContainsFunc(cur.Chains, func(c iptChain) bool { return c.Name == toks[0] }) {
				return nil, bad("rule in an undeclared chain: %q", truncate(line, 80))
			}
			cur.Rules = append(cur.Rules, iptRule{Chain: toks[0], Spec: spec, Target: ruleTarget(toks[1:])})
		default:
			return nil, bad("%q", truncate(line, 80))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", errIPTablesSave, err)
	}
	if cur != nil {
		return nil, fmt.Errorf("%w: table %s is not committed", errIPTablesSave, cur.Name)
	}
	return out, nil
}

// tokenizeRule 按 iptables-save 的写法切分一条规则：空白分隔，双引号括起的一段（注释）是一个词，
// 引号里的 \" 与 \\ 是转义。
func tokenizeRule(s string) ([]string, error) {
	var toks []string
	var cur strings.Builder
	inQuote, has := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inQuote && c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == '"':
			inQuote, has = !inQuote, true
		case !inQuote && (c == ' ' || c == '\t'):
			if has {
				toks = append(toks, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteByte(c)
			has = true
		}
	}
	if inQuote {
		return nil, errors.New("unterminated quote in a rule")
	}
	if has {
		toks = append(toks, cur.String())
	}
	return toks, nil
}

// ruleTarget 返回规则的 -j/-g 目标。
func ruleTarget(toks []string) string {
	for i := 0; i+1 < len(toks); i++ {
		switch toks[i] {
		case "-j", "--jump", "-g", "--goto":
			return toks[i+1]
		}
	}
	return ""
}

// chainDeletion 返回在表 t 里删掉匹配 patterns 的用户链所需的 iptables-restore --noflush 输入，以及
// 这些链的名字；没有要删的链时返回空串。内置链从不匹配。
func chainDeletion(t iptTable, patterns []string) (string, []string) {
	var targets []string
	for _, c := range t.Chains {
		if !c.Builtin && matchAny(patterns, c.Name) {
			targets = append(targets, c.Name)
		}
	}
	if len(targets) == 0 {
		return "", nil
	}
	var b strings.Builder
	b.WriteString("*" + t.Name + "\n")
	for _, r := range t.Rules {
		if !slices.Contains(targets, r.Chain) && slices.Contains(targets, r.Target) {
			b.WriteString("-D " + r.Spec + "\n")
		}
	}
	for _, c := range targets {
		b.WriteString("-F " + c + "\n")
	}
	for _, c := range targets {
		b.WriteString("-X " + c + "\n")
	}
	b.WriteString("COMMIT\n")
	return b.String(), targets
}
