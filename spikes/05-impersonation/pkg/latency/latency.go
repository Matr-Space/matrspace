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

// Package latency 测 impersonation 带来的延迟（RFC 0001 §16 验证 5 第 4 点与组数、组限名的判定标准）。
//
// 客户端测端到端延迟：同一条请求（读一个 ConfigMap），按配置与场景交错发出，单连接、顺序执行。
//   - 配置：open（组不限名）、l1000 / l5000（组按 resourceNames 限名，清单 1,000 / 5,000 项，每片 100 项）、
//     direct（不做 impersonation，基线）。
//   - 场景：cold（每个请求换一个用户名，两层缓存都不命中）、inner（同一用户、每次不同的对象名，
//     只命中“可模拟谁”的内层缓存）、outer（同一用户、同一请求，整体命中）、reqid（候选 B：同一用户，
//     每次附加信息里带不同的请求 ID）。
//
// 另从 apiserver 的指标读 impersonation 的授权检查次数与过滤器耗时的均值，用来核对检查次数。
package latency

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"spike.local/impersonation/pkg/assertion"
	"spike.local/impersonation/pkg/common"
	"spike.local/impersonation/pkg/headers"
	"spike.local/impersonation/pkg/probe"
	"spike.local/impersonation/pkg/tokens"
)

const (
	label    = "v05-scale"
	saNS     = "matr-scale"
	targetNS = "v05-scale-target"
	member   = "matr:scale:member"
	shard    = 100
)

// GroupName 是第 i 个平台组的名字，长度与真实的项目角色组相近（约 40 个字符）。
func GroupName(i int) string { return fmt.Sprintf("matr:project:ws-%03d:proj-%04d:developer", i/50, i) }

func meta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Labels: map[string]string{label: "true"}}
}

func ignore(err error) error {
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

var rr = rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole"}

func roleRef(n string) rbacv1.RoleRef { r := rr; r.Name = n; return r }

func saSubject(n string) rbacv1.Subject {
	return rbacv1.Subject{Kind: "ServiceAccount", Name: n, Namespace: saNS}
}

// whoRules：用户、UID 不限；通道等附加信息按值限定；请求 ID 不限值（只有候选 B 用到）。groups 为 nil 时组不限名。
func whoRules(groups []string, extension string) []rbacv1.PolicyRule {
	rules := []rbacv1.PolicyRule{
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"users", "uids"}, Verbs: []string{"impersonate:user-info"}},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"userextras/" + headers.KeyChannel}, Verbs: []string{"impersonate:user-info"}, ResourceNames: []string{"console", "mcp"}},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"userextras/" + headers.KeyCredential}, Verbs: []string{"impersonate:user-info"}, ResourceNames: []string{"session", "oidc", "pat", "extension"}},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"userextras/" + headers.KeyPath}, Verbs: []string{"impersonate:user-info"}, ResourceNames: []string{"member"}},
		{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"userextras/" + headers.KeyRequestID}, Verbs: []string{"impersonate:user-info"}},
		{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"impersonate-on:user-info:get"}},
	}
	if extension != "" {
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"userextras/" + headers.KeyExtension}, Verbs: []string{"impersonate:user-info"}, ResourceNames: []string{extension}})
	}
	if groups == nil {
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"groups"}, Verbs: []string{"impersonate:user-info"}})
	}
	return rules
}

type creator struct {
	ctx context.Context
	cs  kubernetes.Interface
	n   int
}

func (c *creator) do(obj any) error {
	var err error
	rb := c.cs.RbacV1()
	switch o := obj.(type) {
	case *rbacv1.ClusterRole:
		_, err = rb.ClusterRoles().Create(c.ctx, o, metav1.CreateOptions{})
	case *rbacv1.ClusterRoleBinding:
		_, err = rb.ClusterRoleBindings().Create(c.ctx, o, metav1.CreateOptions{})
	case *rbacv1.RoleBinding:
		_, err = rb.RoleBindings(o.Namespace).Create(c.ctx, o, metav1.CreateOptions{})
	case *corev1.ServiceAccount:
		_, err = c.cs.CoreV1().ServiceAccounts(o.Namespace).Create(c.ctx, o, metav1.CreateOptions{})
	case *corev1.Namespace:
		_, err = c.cs.CoreV1().Namespaces().Create(c.ctx, o, metav1.CreateOptions{})
	case *corev1.ConfigMap:
		_, err = c.cs.CoreV1().ConfigMaps(o.Namespace).Create(c.ctx, o, metav1.CreateOptions{})
	}
	c.n++
	return ignore(err)
}

// groupShards 建组清单分片 ClusterRole（每片 100 项），返回分片名。
func groupShards(c *creator, prefix string, n int) ([]string, error) {
	var names []string
	for s := 0; s*shard < n; s++ {
		name := fmt.Sprintf("%s-%d", prefix, s)
		rn := []string{}
		for i := s * shard; i < (s+1)*shard && i < n; i++ {
			rn = append(rn, GroupName(i))
		}
		rn = append(rn, member)
		if err := c.do(&rbacv1.ClusterRole{ObjectMeta: meta(name), Rules: []rbacv1.PolicyRule{{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"groups"}, Verbs: []string{"impersonate:user-info"}, ResourceNames: rn}}}); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

// impersonator 建一个 impersonator 身份及其规则；shards 为 nil 时组不限名。
func impersonator(c *creator, name string, shards []string, extension string) error {
	sa := &corev1.ServiceAccount{ObjectMeta: meta(name)}
	sa.Namespace = saNS
	if err := c.do(sa); err != nil {
		return err
	}
	var groups []string
	if shards != nil {
		groups = []string{}
	}
	if err := c.do(&rbacv1.ClusterRole{ObjectMeta: meta("v05-scale-who-" + name), Rules: whoRules(groups, extension)}); err != nil {
		return err
	}
	if err := c.do(&rbacv1.ClusterRoleBinding{ObjectMeta: meta("v05-scale-who-" + name), RoleRef: roleRef("v05-scale-who-" + name), Subjects: []rbacv1.Subject{saSubject(name)}}); err != nil {
		return err
	}
	for _, s := range shards {
		if err := c.do(&rbacv1.ClusterRoleBinding{ObjectMeta: meta(s + "-" + name), RoleRef: roleRef(s), Subjects: []rbacv1.Subject{saSubject(name)}}); err != nil {
			return err
		}
	}
	return nil
}

// Setup 建规模测量用的对象：命名空间与 RoleBinding（预算 20,000）、目标对象、各配置的 impersonator。
func Setup(ctx context.Context, cs kubernetes.Interface, nsCount, rbTotal int, lists []int) error {
	c := &creator{ctx: ctx, cs: cs}
	for _, ns := range []string{saNS, targetNS} {
		if err := c.do(&corev1.Namespace{ObjectMeta: meta(ns)}); err != nil {
			return err
		}
	}
	cm := &corev1.ConfigMap{ObjectMeta: meta("cm-1")}
	cm.Namespace = targetNS
	if err := c.do(cm); err != nil {
		return err
	}
	if err := c.do(&rbacv1.ClusterRole{ObjectMeta: meta("v05-scale-read"), Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"get"}}}}); err != nil {
		return err
	}
	tb := &rbacv1.RoleBinding{ObjectMeta: meta("v05-scale-member"), RoleRef: roleRef("v05-scale-read"),
		Subjects: []rbacv1.Subject{{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: member}, saSubject("direct")}}
	tb.Namespace = targetNS
	if err := c.do(tb); err != nil {
		return err
	}
	sa := &corev1.ServiceAccount{ObjectMeta: meta("direct")}
	sa.Namespace = saNS
	if err := c.do(sa); err != nil {
		return err
	}
	if err := impersonator(c, "imp-open", nil, ""); err != nil {
		return err
	}
	for _, n := range lists {
		shards, err := groupShards(c, fmt.Sprintf("v05-scale-groups-l%d", n), n)
		if err != nil {
			return err
		}
		if err := impersonator(c, fmt.Sprintf("imp-l%d", n), shards, ""); err != nil {
			return err
		}
	}
	// RoleBinding 预算：分布在 nsCount 个命名空间里，绑定到随机的平台组。
	perNS := rbTotal / nsCount
	r := rand.New(rand.NewSource(1))
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	sem := make(chan struct{}, 16)
	for i := 0; i < nsCount; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, seed int64) {
			defer wg.Done()
			defer func() { <-sem }()
			lr := rand.New(rand.NewSource(seed))
			cc := &creator{ctx: ctx, cs: cs}
			ns := fmt.Sprintf("v05-scale-%04d", i)
			if err := cc.do(&corev1.Namespace{ObjectMeta: meta(ns)}); err != nil {
				errs <- err
				return
			}
			for j := 0; j < perNS; j++ {
				b := &rbacv1.RoleBinding{ObjectMeta: meta(fmt.Sprintf("rb-%d", j)), RoleRef: roleRef("v05-scale-read"),
					Subjects: []rbacv1.Subject{{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: GroupName(lr.Intn(5000))}}}
				b.Namespace = ns
				if err := cc.do(b); err != nil {
					errs <- err
					return
				}
			}
		}(i, r.Int63())
		if i%200 == 0 {
			fmt.Printf("命名空间 %d/%d\n", i, nsCount)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		return e
	}
	return nil
}

// Clean 删除本测量建的对象。
func Clean(ctx context.Context, cs kubernetes.Interface) error {
	sel := metav1.ListOptions{LabelSelector: label + "=true"}
	_ = cs.RbacV1().ClusterRoleBindings().DeleteCollection(ctx, metav1.DeleteOptions{}, sel)
	_ = cs.RbacV1().ClusterRoles().DeleteCollection(ctx, metav1.DeleteOptions{}, sel)
	nss, err := cs.CoreV1().Namespaces().List(ctx, sel)
	if err != nil {
		return err
	}
	for _, ns := range nss.Items {
		_ = cs.CoreV1().Namespaces().Delete(ctx, ns.Name, metav1.DeleteOptions{})
	}
	return nil
}

type metricSnap struct {
	authzChecks float64
	durSum      float64
	durCount    float64
	// buckets：impersonation 过滤器耗时直方图（apiserver_impersonation_attempts_duration_seconds），le → 累计次数。
	buckets map[float64]float64
}

func (m *metricSnap) addBuckets(after, before metricSnap) {
	if m.buckets == nil {
		m.buckets = map[float64]float64{}
	}
	for le, v := range after.buckets {
		m.buckets[le] += v - before.buckets[le]
	}
}

// filterP99 由直方图的增量估计过滤器耗时的 P99：取累计次数达到 99% 的最小上界（毫秒）。
func (m metricSnap) filterP99() float64 {
	if m.durCount == 0 {
		return 0
	}
	les := make([]float64, 0, len(m.buckets))
	for le := range m.buckets {
		les = append(les, le)
	}
	sort.Float64s(les)
	for _, le := range les {
		if m.buckets[le] >= 0.99*m.durCount {
			return le * 1000
		}
	}
	return -1
}

func scrape(ctx context.Context, up *common.Upstream, adminTok string, cs kubernetes.Interface) (metricSnap, error) {
	var m metricSnap
	b, err := cs.CoreV1().RESTClient().Get().AbsPath("/metrics").DoRaw(ctx)
	if err != nil {
		return m, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		v, _ := strconv.ParseFloat(f[1], 64)
		switch {
		case strings.HasPrefix(f[0], "apiserver_impersonation_authorization_attempts_total"):
			m.authzChecks += v
		case strings.HasPrefix(f[0], "apiserver_impersonation_attempts_duration_seconds_sum"):
			m.durSum += v
		case strings.HasPrefix(f[0], "apiserver_impersonation_attempts_duration_seconds_count"):
			m.durCount += v
		case strings.HasPrefix(f[0], "apiserver_impersonation_attempts_duration_seconds_bucket"):
			i := strings.Index(f[0], `le="`)
			if i < 0 {
				continue
			}
			leS := f[0][i+4:]
			leS = leS[:strings.IndexByte(leS, '"')]
			le, err := strconv.ParseFloat(leS, 64) // "+Inf" 也能解析
			if err != nil {
				continue
			}
			if m.buckets == nil {
				m.buckets = map[float64]float64{}
			}
			m.buckets[le] += v
		}
	}
	return m, nil
}

// Row 是一行结果。
type Row struct {
	Config        string       `json:"config"`
	Groups        int          `json:"groups"`
	Scenario      string       `json:"scenario"`
	Stats         common.Stats `json:"stats"`
	P99Increment  float64      `json:"p99IncrementVsDirectMs"`
	P99VsOpen     float64      `json:"p99IncrementVsOpenMs,omitempty"`
	ChecksPerReq  float64      `json:"impersonationChecksPerRequest"`
	FilterMeanMs  float64      `json:"impersonationFilterMeanMs"`
	FilterP99Ms   float64      `json:"impersonationFilterP99UpperBoundMs"`
	AssertionSize int          `json:"assertionBytes"`
	Errors        int          `json:"errors"`
}

// Main 是 latency 子命令。
func Main(ctx context.Context, fs *flag.FlagSet, args []string) error {
	kc := fs.String("kubeconfig", "", "管理员 kubeconfig")
	doSetup := fs.Bool("setup", false, "先建对象")
	clean := fs.Bool("cleanup", false, "只删除对象")
	nsCount := fs.Int("namespaces", 2000, "")
	rbTotal := fs.Int("rolebindings", 20000, "")
	listsF := fs.String("lists", "1000,5000", "组清单的项数")
	groupsF := fs.String("groups", "16,64,100,256", "每请求的组数")
	samples := fs.Int("samples", 400, "每格样本数（分 rounds 轮交错）")
	rounds := fs.Int("rounds", 8, "")
	scenariosF := fs.String("scenarios", "cold,inner,outer,reqid", "")
	out := fs.String("out", "latency-result.json", "")
	_ = fs.Parse(args)
	rc, err := common.LoadConfig(*kc)
	if err != nil {
		return err
	}
	cs := common.Clientset(rc)
	if *clean {
		return Clean(ctx, cs)
	}
	lists := ints(*listsF)
	if *doSetup {
		start := time.Now()
		if err := Setup(ctx, cs, *nsCount, *rbTotal, lists); err != nil {
			return err
		}
		fmt.Printf("建对象用时 %v\n", time.Since(start))
		time.Sleep(10 * time.Second)
	}
	up, err := common.NewUpstream(rc)
	if err != nil {
		return err
	}
	ts := &tokens.Source{Client: cs, Namespace: saNS, Expiration: 3600 * time.Second, RenewAhead: time.Minute}
	configs := []string{"direct", "imp-open"}
	for _, n := range lists {
		configs = append(configs, fmt.Sprintf("imp-l%d", n))
	}
	toks := map[string]string{}
	for _, c := range configs {
		if toks[c], err = ts.Token(ctx, c); err != nil {
			return err
		}
	}
	groupCounts := ints(*groupsF)
	scenarios := strings.Split(*scenariosF, ",")
	type cell struct {
		cfg, sc string
		g       int
	}
	samplesBy := map[cell][]time.Duration{}
	errsBy := map[cell]int{}
	checks := map[cell]metricSnap{}
	userSeq := 0
	r := rand.New(rand.NewSource(7))
	per := *samples / *rounds
	for round := 0; round < *rounds; round++ {
		fmt.Printf("第 %d/%d 轮\n", round+1, *rounds)
		var cells []cell
		for _, g := range groupCounts {
			for _, cfg := range configs {
				if cfg == "direct" {
					cells = append(cells, cell{cfg, "direct", g})
					continue
				}
				for _, sc := range scenarios {
					cells = append(cells, cell{cfg, sc, g})
				}
			}
		}
		r.Shuffle(len(cells), func(i, j int) { cells[i], cells[j] = cells[j], cells[i] })
		for _, ce := range cells {
			listN := 5000
			if strings.HasPrefix(ce.cfg, "imp-l") {
				listN, _ = strconv.Atoi(strings.TrimPrefix(ce.cfg, "imp-l"))
			}
			groups := []string{member}
			for _, i := range r.Perm(listN)[:ce.g-1] {
				groups = append(groups, GroupName(i))
			}
			fixedUser := fmt.Sprintf("matr:user:scale-fixed-%d-%d", round, userSeq)
			userSeq++
			before, _ := scrape(ctx, up, "", cs)
			// 预热：outer 与 inner 场景先发一次，让缓存进入命中状态。
			for i := 0; i < per+1; i++ {
				var imp *probe.Imp
				path := "/api/v1/namespaces/" + targetNS + "/configmaps/cm-1"
				extra := map[string][]string{headers.KeyChannel: {"console"}, headers.KeyCredential: {"session"}, headers.KeyPath: {"member"}}
				switch ce.sc {
				case "direct":
				case "cold":
					userSeq++
					imp = &probe.Imp{User: fmt.Sprintf("matr:user:scale-%d", userSeq), Groups: groups, Extra: extra}
				case "inner":
					imp = &probe.Imp{User: fixedUser, Groups: groups, Extra: extra}
					path = fmt.Sprintf("/api/v1/namespaces/%s/configmaps/cm-x%d", targetNS, userSeq)
					userSeq++
				case "outer":
					imp = &probe.Imp{User: fixedUser, Groups: groups, Extra: extra}
				case "reqid":
					extra[headers.KeyRequestID] = []string{fmt.Sprintf("req-%d.1", userSeq)}
					userSeq++
					imp = &probe.Imp{User: fixedUser, Groups: groups, Extra: extra}
				}
				res, err := probe.Do(ctx, up, toks[ce.cfg], imp, http.MethodGet, path, nil, "")
				if err != nil || (res.Code != 200 && res.Code != 404) {
					errsBy[ce]++
					if errsBy[ce] < 3 && res != nil {
						fmt.Println(ce, res.Code, res.Message)
					}
					continue
				}
				if i == 0 {
					continue // 预热
				}
				samplesBy[ce] = append(samplesBy[ce], res.Duration)
			}
			after, _ := scrape(ctx, up, "", cs)
			s := checks[ce]
			s.authzChecks += after.authzChecks - before.authzChecks
			s.durSum += after.durSum - before.durSum
			s.durCount += after.durCount - before.durCount
			s.addBuckets(after, before)
			checks[ce] = s
		}
	}
	var rows []Row
	key, _ := ecdsaKey()
	for _, g := range groupCounts {
		direct := common.Summarize(samplesBy[cell{"direct", "direct", g}])
		openBy := map[string]common.Stats{}
		for _, sc := range scenarios {
			openBy[sc] = common.Summarize(samplesBy[cell{"imp-open", sc, g}])
		}
		for ce, ds := range samplesBy {
			if ce.g != g {
				continue
			}
			st := common.Summarize(ds)
			row := Row{Config: ce.cfg, Groups: g, Scenario: ce.sc, Stats: st, P99Increment: st.P99 - direct.P99, Errors: errsBy[ce]}
			if strings.HasPrefix(ce.cfg, "imp-l") {
				row.P99VsOpen = st.P99 - openBy[ce.sc].P99
			}
			if m := checks[ce]; m.durCount > 0 {
				row.ChecksPerReq = m.authzChecks / m.durCount
				row.FilterMeanMs = m.durSum / m.durCount * 1000
				row.FilterP99Ms = m.filterP99()
			}
			row.AssertionSize = assertionSize(key, g)
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Groups != rows[j].Groups {
			return rows[i].Groups < rows[j].Groups
		}
		if rows[i].Scenario != rows[j].Scenario {
			return rows[i].Scenario < rows[j].Scenario
		}
		return rows[i].Config < rows[j].Config
	})
	fmt.Printf("%-6s %-8s %-10s %6s %8s %8s %8s %10s %10s %8s %8s %8s %6s\n", "groups", "scenario", "config", "n", "p50", "p90", "p99", "Δp99/dir", "Δp99/open", "checks", "filter", "fP99≤", "jwtB")
	for _, rw := range rows {
		fmt.Printf("%-6d %-8s %-10s %6d %8.2f %8.2f %8.2f %10.2f %10.2f %8.1f %8.2f %8.0f %6d\n", rw.Groups, rw.Scenario, rw.Config, rw.Stats.Count, rw.Stats.P50, rw.Stats.P90, rw.Stats.P99,
			rw.P99Increment, rw.P99VsOpen, rw.ChecksPerReq, rw.FilterMeanMs, rw.FilterP99Ms, rw.AssertionSize)
	}
	b, _ := json.MarshalIndent(rows, "", " ")
	return os.WriteFile(*out, b, 0o644)
}

func ints(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// assertionSize 是带 g 个组（名字长度同 GroupName）的断言的字节数。
func assertionSize(key any, g int) int {
	groups := []string{"matr:authenticated"}
	for i := 1; i < g; i++ {
		groups = append(groups, GroupName(i))
	}
	c := &assertion.Claims{Ver: 1, Iss: "https://hub.example.internal", Aud: "matr:cluster:0d6b1c5e-2f0a-4c7e-9a51-6d1f0b7c3e42", Sub: "matr:user:jane",
		UID: "5f0c2f1e-8a3b-4d2e-b1c9-0a7e6d5c4b3a", Groups: groups, Chan: "mcp", Cred: "oidc", Scope: "read", JTI: "req-01JCM9W4T7Q2X8K3AB.1", RID: "req-01JCM9W4T7Q2X8K3AB",
		RTH: "sha256:" + strings.Repeat("a", 64), Iat: 1794650000, Exp: 1794650030, MCP: &assertion.MCP{Client: "example-client", Tool: "matr.pods.list"}}
	s, err := assertion.Sign(key.(*ecdsaPriv), "assertion-2026-11", c)
	if err != nil {
		return -1
	}
	return len(s)
}
