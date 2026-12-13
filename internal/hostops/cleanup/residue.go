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
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/hostops/kubeadm"
)

// 残留扫描是原型 host/hostcheck.sh 里“清理”与 “Cilium” 两节的结构化移植（lifecycle §17）：清理之后
// 逐项核对计划里要删的东西都不在了。分两步：collect 在主机上读出一份 Snapshot（只读：接口、命名空间、
// 规则、链、挂载、路径……），Judge 按计划判定哪些算残留。Judge 不读主机，所以同一套判定也能用在
// 别处取得的观察上（测试用补测 S1 的 hostcheck 记录）。

// Finding 是一项残留。
type Finding struct {
	// Check 是哪一类：kubelet、cri-container、cri-sandbox、netns、tc-filter、xdp-program、link、mount、
	// ip-rule、route-table、vip、iptables-chain、path、tree、pod-log、local-volume、image、content、
	// probe（某项读不出，核对不了也算残留）。
	Check string `json:"check"`
	// Name 是残留的东西。
	Name string `json:"name"`
}

// String 返回 “check name”。
func (f Finding) String() string { return f.Check + " " + f.Name }

// Snapshot 是残留扫描在主机上读到的东西。各项只记读到的事实，判定在 Judge 里。
type Snapshot struct {
	// KubeletState 是 systemctl is-active kubelet 的输出（active、inactive……）。
	KubeletState string `json:"kubeletState,omitempty"`
	// Containers、Sandboxes 是 CRI 里的容器与 Pod 沙箱 ID（任何状态）。
	Containers []string `json:"containers,omitempty"`
	Sandboxes  []string `json:"sandboxes,omitempty"`
	// NetNamespaces 是网络命名空间名。
	NetNamespaces []string `json:"netNamespaces,omitempty"`
	// TCFilters 是 BPF 类型的 tc 过滤器。
	TCFilters []TCFilter `json:"tcFilters,omitempty"`
	// Links 是接口（含挂着的 XDP 程序）。
	Links []Link `json:"links,omitempty"`
	// Mounts 是仍挂着的登记挂载点（真实路径；collect 已经按计划筛过，与 Paths 相同）。
	Mounts []string `json:"mounts,omitempty"`
	// Rules 是策略路由规则。
	Rules []Rule `json:"rules,omitempty"`
	// Routes 是登记的路由表里的路由条数（两个地址族合计）。
	Routes map[uint32]int `json:"routes,omitempty"`
	// Addresses 是接口上的 IPv4 地址。
	Addresses []Address `json:"addresses,omitempty"`
	// Chains 是各后端各表里的用户链。
	Chains []IPTablesChain `json:"chains,omitempty"`
	// Paths 是计划里要删而仍在的路径（collect 已经按计划筛过）。
	Paths []PathResidue `json:"paths,omitempty"`
	// Images 是 containerd 的 k8s.io 名字空间里的镜像名（只在回收时读）。
	Images []string `json:"images,omitempty"`
	// Content 是 containerd 的 k8s.io 名字空间里的内容（blob 的 digest；只在回收时读）。
	Content []string `json:"content,omitempty"`
	// ProbeErrors 是读不出的项。
	ProbeErrors []string `json:"probeErrors,omitempty"`
}

// PathResidue 是一个仍在的路径。
type PathResidue struct {
	// Check 是 path（登记的文件或目录仍在）、tree（kubeadm 的目录树里还有东西）、pod-log（kubelet 的
	// Pod 日志目录里还有东西，或者还有 kubelet 建的容器日志链接）或 local-volume（回收后本地卷里还有
	// 东西）。
	Check string `json:"check"`
	// Path 是真实路径；tree、pod-log 与 local-volume 是剩下的那一项。
	Path string `json:"path"`
}

// maxFindingsPerCheck 是每一类最多列出的项数：一台节点可能剩下几百个 lxc 接口，摘要要短。
const maxFindingsPerCheck = 16

// Judge 按计划判定 Snapshot 里哪些是残留。空结果表示清理干净。
func Judge(p *Plan, s *Snapshot) []Finding {
	var out []Finding
	add := func(check string, names []string) {
		for i, n := range names {
			if i == maxFindingsPerCheck {
				out = append(out, Finding{Check: check, Name: fmt.Sprintf("and %d more", len(names)-i)})
				break
			}
			out = append(out, Finding{Check: check, Name: n})
		}
	}
	add("probe", s.ProbeErrors)
	switch s.KubeletState {
	case "active", "activating", "reloading", "deactivating", "refreshing":
		add("kubelet", []string{s.KubeletState})
	}
	add("cri-container", s.Containers)
	add("cri-sandbox", s.Sandboxes)
	add("netns", filterNames(s.NetNamespaces, p.NetNamespaces))

	var names []string
	for _, f := range s.TCFilters {
		if f.Matches(p.TCFilters) {
			names = append(names, f.Dev+" "+f.Direction+" "+filterName(f))
		}
	}
	add("tc-filter", names)

	names = nil
	var xdp []string
	for _, l := range s.Links {
		if matchAny(p.Links, l.Name) {
			names = append(names, l.Name)
		}
		for _, x := range l.XDP {
			if matchAny(p.XDPPrograms, x.Name) {
				xdp = append(xdp, l.Name+" "+x.Name)
			}
		}
	}
	add("xdp-program", xdp)
	add("link", names)

	add("mount", s.Mounts)

	names = nil
	for _, r := range s.Rules {
		if slices.Contains(p.IPRulePrefs, r.Priority) {
			names = append(names, fmt.Sprintf("%s pref %d table %s", r.Family, r.Priority, r.Table))
		}
	}
	add("ip-rule", names)

	names = nil
	for _, t := range p.RouteTables {
		if n := s.Routes[t]; n > 0 {
			names = append(names, fmt.Sprintf("table %d: %d routes", t, n))
		}
	}
	add("route-table", names)

	names = nil
	for _, a := range s.Addresses {
		if a.Prefix.Bits() == 32 && slices.Contains(p.VIPs, a.Prefix.Addr()) {
			names = append(names, a.Prefix.String()+" dev "+a.Link)
		}
	}
	add("vip", names)

	names = nil
	for _, c := range s.Chains {
		if matchAny(p.IPTablesChains, c.Name) {
			names = append(names, c.String())
		}
	}
	add("iptables-chain", names)

	byCheck := map[string][]string{}
	for _, pr := range s.Paths {
		byCheck[pr.Check] = append(byCheck[pr.Check], pr.Path)
	}
	for _, c := range []string{"path", "tree", "pod-log", "local-volume"} {
		add(c, byCheck[c])
	}

	if p.Semantics == Reclaim {
		// 回收删 k8s.io 名字空间里的全部镜像，再同步做垃圾回收（runner.images；RFC 0004 §11.2，S16）：剩下的
		// 每一个镜像都是残留，不只是登记过的那些；剩下的内容说明回收没有做完，镜像层还在磁盘上。
		add("image", s.Images)
		add("content", s.Content)
	}
	return out
}

// filterNames 返回 names 里匹配任一模式的（模式为空时什么也不返回）。
func filterNames(names, patterns []string) []string {
	var out []string
	for _, n := range names {
		if matchAny(patterns, n) {
			out = append(out, n)
		}
	}
	return out
}

// collect 在主机上读出 Snapshot。读不出的项记进 ProbeErrors（判为残留：核对不了就不能说清理干净了）；
// 程序没有安装时那一类不可能有残留（没有 crictl 就没有 CRI 容器，没有 iptables-legacy 就没有 legacy 的
// 链），不算。
func (r *runner) collect(ctx context.Context) *Snapshot {
	s := &Snapshot{Routes: map[uint32]int{}}
	probeErr := func(err error) {
		s.ProbeErrors = append(s.ProbeErrors, err.Error())
	}

	// kubelet：is-active 对不在运行的单元以非零退出，输出照样有效。
	out, err := r.exec(ctx, 0, nil, "systemctl", "is-active", kubeletUnit)
	if notFound(err) {
		probeErr(err)
	} else {
		s.KubeletState = strings.TrimSpace(string(out.Stdout))
		if s.KubeletState == "" && err != nil {
			probeErr(err)
		}
	}

	for _, q := range []struct {
		args []string
		dst  *[]string
	}{
		{crictlArgs("ps", "--all", "--quiet"), &s.Containers},
		{crictlArgs("pods", "--quiet"), &s.Sandboxes},
	} {
		out, err := r.retry(ctx, func() (Output, error) { return r.exec(ctx, 0, nil, kubeadm.CrictlBinary, q.args...) })
		switch {
		case notFound(err):
		case err != nil:
			probeErr(err)
		default:
			*q.dst = strings.Fields(string(out.Stdout))
		}
	}

	if out, err := r.exec(ctx, 0, nil, "ip", "-json", "netns", "list"); err != nil {
		probeErr(err)
	} else if ns, err := ParseNetNamespaces(out.Stdout); err != nil {
		probeErr(fmt.Errorf("ip netns list: %w", err))
	} else {
		s.NetNamespaces = ns
	}

	if len(r.plan.TCFilters) > 0 {
		fs, err := r.listTCFilters(ctx)
		if err != nil {
			probeErr(err)
		}
		s.TCFilters = fs
	}

	if links, err := r.listLinks(ctx); err != nil {
		probeErr(err)
	} else {
		s.Links = links
	}

	if len(r.plan.Mounts) > 0 {
		if table, err := r.env.Mounter.Mounts(); err != nil {
			probeErr(err)
		} else {
			for _, pattern := range r.plan.Mounts {
				rp, err := r.fs.real(pattern)
				if err != nil {
					probeErr(err)
					continue
				}
				for _, m := range table {
					if mountMatches(rp, m.Point) && !slices.Contains(s.Mounts, m.Point) {
						s.Mounts = append(s.Mounts, m.Point)
					}
				}
			}
		}
	}

	for _, fam := range families {
		if len(r.plan.IPRulePrefs) > 0 {
			rules, err := r.listRules(ctx, fam)
			switch {
			case err != nil && fam == "-6":
			case err != nil:
				probeErr(err)
			default:
				s.Rules = append(s.Rules, rules...)
			}
		}
		for _, t := range r.plan.RouteTables {
			n, err := r.routeCount(ctx, fam, t)
			switch {
			case err != nil && fam == "-6":
			case err != nil:
				probeErr(err)
			default:
				s.Routes[t] += n
			}
		}
	}

	if len(r.plan.VIPs) > 0 {
		if addrs, err := r.listAddresses(ctx); err != nil {
			probeErr(err)
		} else {
			s.Addresses = addrs
		}
	}

	for _, b := range iptablesBackends {
		if b.procNames != "" && !r.legacyTablesPresent(b.procNames) {
			continue
		}
		out, err := r.exec(ctx, 0, nil, b.save())
		if notFound(err) {
			continue
		}
		if err != nil {
			probeErr(err)
			continue
		}
		tables, err := ParseIPTablesSave(out.Stdout)
		if err != nil {
			probeErr(fmt.Errorf("%s: %w", b.save(), err))
			continue
		}
		for _, t := range tables {
			for _, c := range t.Chains {
				if !c.Builtin {
					s.Chains = append(s.Chains, IPTablesChain{Backend: b.Name, Table: t.Name, Name: c.Name})
				}
			}
		}
	}

	r.collectPaths(s, probeErr)

	// 回收时核对 k8s.io 名字空间里不再有镜像与内容（不论安装清单里登记了没有）。containerd 刚重启，
	// 可能还不接受请求，所以同 CRI 的查询一样重试。ctr 不在而 containerd 在时核对不了，算残留。
	if r.plan.Semantics == Reclaim {
		for _, q := range []struct {
			args []string
			dst  *[]string
		}{
			{ctrArgs("images", "list", "--quiet"), &s.Images},
			{ctrArgs("content", "list", "--quiet"), &s.Content},
		} {
			out, err := r.retry(ctx, func() (Output, error) { return r.exec(ctx, 0, nil, ctrBinary, q.args...) })
			switch {
			case notFound(err):
				if installed, ierr := r.containerdInstalled(); ierr != nil {
					probeErr(ierr)
				} else if installed {
					probeErr(fmt.Errorf("%s is installed but %s is not: %w", containerdBinary, ctrBinary, err))
				}
			case err != nil:
				probeErr(err)
			default:
				*q.dst = outputLines(out.Stdout)
			}
		}
	}
	return s
}

// retry 运行 fn 至多 probeAttempts 次（程序不存在时不重试），间隔 ProbeRetryInterval。
func (r *runner) retry(ctx context.Context, fn func() (Output, error)) (Output, error) {
	var out Output
	var err error
	for i := range probeAttempts {
		if i > 0 {
			select {
			case <-ctx.Done():
				return out, err
			case <-time.After(r.env.ProbeRetryInterval):
			}
		}
		if out, err = fn(); err == nil || notFound(err) {
			return out, err
		}
	}
	return out, err
}

// collectPaths 记下计划里要删而仍在的路径：登记的文件与目录、kubeadm 目录树里除保留的子树之外剩下的
// 项、回收时本地卷里剩下的项。目录树里的挂载点（没卸掉的）本身算剩下的一项，不往里看。
func (r *runner) collectPaths(s *Snapshot, probeErr func(error)) {
	targets := slices.Concat(r.plan.BPF, r.plan.CNIFiles, r.plan.NodeFiles)
	if r.plan.Semantics == Reclaim {
		targets = append(targets, r.plan.StagedArtifacts...)
	}
	for _, t := range targets {
		paths, err := r.fs.expand(t.Path)
		if err != nil {
			probeErr(err)
			continue
		}
		for _, rp := range paths {
			fi, err := r.fs.lstat(rp)
			switch {
			case err != nil:
				probeErr(err)
			case fi != nil:
				s.Paths = append(s.Paths, PathResidue{Check: "path", Path: rp})
			}
		}
	}
	var points []string
	table, err := r.env.Mounter.Mounts()
	if err != nil {
		probeErr(err)
	}
	for _, m := range table {
		points = append(points, m.Point)
	}
	for _, t := range r.plan.Trees {
		rp, err := r.fs.real(t.Path)
		if err != nil {
			probeErr(err)
			continue
		}
		left, err := r.leftovers(rp, r.treeSkip, points)
		if err != nil {
			probeErr(err)
		}
		for _, p := range left {
			s.Paths = append(s.Paths, PathResidue{Check: "tree", Path: p})
		}
	}
	r.collectPodLogs(s, probeErr, points)
	if r.plan.Semantics == Reclaim {
		for _, lv := range r.plan.LocalVolumes {
			rp, err := r.fs.real(lv)
			if err != nil {
				probeErr(err)
				continue
			}
			skip := slices.DeleteFunc(slices.Clone(r.keep), func(k string) bool { return k == rp })
			left, err := r.leftovers(rp, skip, points)
			if err != nil {
				probeErr(err)
			}
			for _, p := range left {
				s.Paths = append(s.Paths, PathResidue{Check: "local-volume", Path: p})
			}
		}
	}
}

// collectPodLogs 记下 kubelet 的 Pod 日志里剩下的（S17）：/var/log/pods 里的每一项（挂载点本身算一项），
// 它不是目录时它本身（符号链接不跟随：日志可能就在链接指向的地方），以及 /var/log/containers 里剩下的
// kubelet 链接。
//
// 解析后的 /var/log/pods 落在保留的位置里时（PodLogs 一步拒绝删，见 podLogs），它本身记为一项：
// leftovers 对在 skip 子树里的目录返回空，不核对就会在日志原样留着时报干净。/var/log/containers 的同一
// 情况由 containerLogLinks 报错，记为核对不了。
func (r *runner) collectPodLogs(s *Snapshot, probeErr func(error), points []string) {
	rp, err := r.fs.real(r.plan.PodLogDir)
	if err != nil {
		probeErr(err)
	} else if fi, err := r.fs.lstat(rp); err != nil {
		probeErr(err)
	} else if fi != nil && (r.kept(rp) || fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir()) {
		s.Paths = append(s.Paths, PathResidue{Check: "pod-log", Path: rp})
	} else {
		left, err := r.leftovers(rp, r.keep, points)
		if err != nil {
			probeErr(err)
		}
		for _, p := range left {
			s.Paths = append(s.Paths, PathResidue{Check: "pod-log", Path: p})
		}
	}
	links, err := r.containerLogLinks()
	if err != nil {
		probeErr(err)
	}
	for _, l := range links {
		s.Paths = append(s.Paths, PathResidue{Check: "pod-log", Path: l})
	}
}

// leftovers 返回目录 rp 里除 skip 子树之外剩下的项：挂载点（mounts 里的）本身算一项、不往里看；
// 含有 skip 子树或挂载点的目录往下找；别的项本身就是残留。rp 不存在或不是目录时没有残留（不是目录的
// 树根由 path 一类报告）。
func (r *runner) leftovers(rp string, skip, mounts []string) ([]string, error) {
	rm := remover{fs: r.fs, skip: skip}
	fi, err := r.fs.lstat(rp)
	if err != nil || fi == nil || !fi.IsDir() || rm.skipped(rp) {
		return nil, err
	}
	names, err := r.fs.entries(rp)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		p := filepath.Join(rp, n)
		switch {
		case rm.skipped(p):
		case slices.Contains(mounts, p):
			out = append(out, p)
		case rm.hasSkipBelow(p) || slices.ContainsFunc(mounts, func(m string) bool { return strictlyUnder(m, p) }):
			sub, err := r.leftovers(p, skip, mounts)
			if err != nil {
				return out, err
			}
			out = append(out, sub...)
		default:
			out = append(out, p)
		}
	}
	return out, nil
}
