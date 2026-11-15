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

// Package difftest 是“复刻”的差分测试（RFC 0001 §5.4 第 5 点、§16 验证 5 第 3 点）。
//
// 每组是（允许清单, 用户 RBAC, 请求）：
//   - 允许清单：一个 mcp 身份（diff-mcp-<k>）的 impersonate-on 规则，随机生成，含子资源、按资源名、
//     命名空间内的 Role，另有一部分经授权 webhook 按选择器放行；
//   - 用户 RBAC：随机的 Role/ClusterRole 与绑定，含按资源名、子资源、聚合角色、绑定到组，
//     另有一部分经授权 webhook 按选择器放行；
//   - 请求：随机的（动词, 组, 资源, 子资源, 命名空间, 名字, 标签选择器, 字段选择器）。
//
// 真实结果：以 diff-mcp-<k> 的令牌模拟该用户，向 apiserver 发出这条请求（写请求带 dryRun=All），
// 返回授权类 403 即拒绝，其余即允许。复刻结果：以缓存身份 diff-cache 发两次 SubjectAccessReview，
// 一次主体是用户（组加上 system:authenticated，附加信息同真实请求），一次主体是 diff-mcp-<k>、
// 动词是 impersonate-on:user-info:<原动词>，两者都允许才算允许。属性由 apiserver 的 RequestInfoFactory
// 从同一个 URL 解析得出，与 agent 一侧的做法相同。两者逐组比较，要求 100% 一致。
package difftest

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	authzv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/kubernetes"

	"spike.local/impersonation/pkg/common"
	"spike.local/impersonation/pkg/headers"
	"spike.local/impersonation/pkg/probe"
	"spike.local/impersonation/pkg/tokens"
)

const (
	label     = "v05-difftest"
	saNS      = "matr-diff"
	userPfx   = "matr:user:diff-"
	groupPfx  = "matr:diff:"
	cacheSA   = "diff-cache"
	whoRole   = "v05-diff-who"
	publicCR  = "v05-diff-public"
	selKey    = "app"
	selVal    = "foo"
	fieldKey  = "spec.nodeName"
	fieldVal  = "node-1"
	extChan   = "mcp"
	maxDetail = 50
)

var testNamespaces = []string{"diff-a", "diff-b", "diff-c"}

var allVerbs = []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"}

type res struct {
	group, version, resource, sub string
	namespaced                    bool
	verbs                         []string
}

var pool = []res{
	{"", "v1", "pods", "", true, allVerbs},
	{"", "v1", "pods", "log", true, []string{"get"}},
	{"", "v1", "pods", "exec", true, []string{"get", "create"}},
	{"", "v1", "pods", "status", true, []string{"get", "update", "patch"}},
	{"", "v1", "configmaps", "", true, allVerbs},
	{"", "v1", "secrets", "", true, allVerbs},
	{"", "v1", "services", "", true, allVerbs},
	{"", "v1", "events", "", true, allVerbs},
	{"", "v1", "serviceaccounts", "token", true, []string{"create"}},
	{"", "v1", "namespaces", "", false, []string{"get", "list", "watch", "create", "update", "patch", "delete"}},
	{"", "v1", "nodes", "", false, []string{"get", "list", "watch", "patch"}},
	{"apps", "v1", "deployments", "", true, allVerbs},
	{"apps", "v1", "deployments", "scale", true, []string{"get", "update", "patch"}},
	{"apps", "v1", "deployments", "status", true, []string{"get", "update", "patch"}},
	{"rbac.authorization.k8s.io", "v1", "roles", "", true, allVerbs},
	{"batch", "v1", "jobs", "", true, allVerbs},
}

var names = []string{"obj-1", "obj-2", "public"}

// selector 规则：允许 who 在 ns（空为任意）上对 resource 做 verbs，条件是请求带某个选择器要求。
type selRule struct {
	User      string   `json:"user"`
	Verbs     []string `json:"verbs"`
	Resource  string   `json:"resource"`
	Namespace string   `json:"namespace"`
	Field     bool     `json:"field"` // true：字段选择器 spec.nodeName=node-1；false：标签选择器 app=foo
}

type webhook struct {
	mu    sync.Mutex
	rules []selRule
	calls int
}

func (wh *webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var sar authzv1.SubjectAccessReview
	b, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(b, &sar); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	wh.mu.Lock()
	wh.calls++
	rules := wh.rules
	wh.mu.Unlock()
	allowed := false
	if ra := sar.Spec.ResourceAttributes; ra != nil {
		for _, rl := range rules {
			if rl.User != sar.Spec.User || ra.Group != "" || ra.Resource != rl.Resource || ra.Subresource != "" {
				continue
			}
			if rl.Namespace != "" && rl.Namespace != ra.Namespace {
				continue
			}
			if !sets.New(rl.Verbs...).Has(ra.Verb) {
				continue
			}
			if rl.Field {
				if ra.FieldSelector != nil {
					for _, q := range ra.FieldSelector.Requirements {
						if q.Key == fieldKey && q.Operator == metav1.FieldSelectorOpIn && len(q.Values) == 1 && q.Values[0] == fieldVal {
							allowed = true
						}
					}
				}
			} else if ra.LabelSelector != nil {
				for _, q := range ra.LabelSelector.Requirements {
					if q.Key == selKey && q.Operator == metav1.LabelSelectorOpIn && len(q.Values) == 1 && q.Values[0] == selVal {
						allowed = true
					}
				}
			}
		}
	}
	sar.Status = authzv1.SubjectAccessReviewStatus{Allowed: allowed}
	if allowed {
		sar.Status.Reason = "v05 selector webhook"
	}
	common.ServeJSON(w, sar)
}

// Case 是一组。
type Case struct {
	N         int    `json:"n"`
	MCP       int    `json:"mcp"`
	User      int    `json:"user"`
	Method    string `json:"method"`
	Path      string `json:"path"`
	Verb      string `json:"verb"`
	Real      bool   `json:"real"`
	RealCode  int    `json:"realCode"`
	RealMsg   string `json:"realMsg,omitempty"`
	UserSAR   bool   `json:"userSAR"`
	MCPSAR    bool   `json:"mcpSAR"`
	UserNoAu  bool   `json:"userSARWithoutSystemAuthenticated"`
	Replica   bool   `json:"replica"`
	Match     bool   `json:"match"`
	Category  string `json:"category"`
	Selector  string `json:"selector,omitempty"`
	Bias      string `json:"bias"`
	HasName   bool   `json:"hasName"`
	SubRes    string `json:"subresource,omitempty"`
	Admission bool   `json:"admission403,omitempty"`
}

type gen struct {
	r        *rand.Rand
	userRule map[int][]ruleAt
	ceilRule map[int][]ruleAt
	wh       []selRule
	mcpSel   int // 带按选择器规则的允许清单数
	userSel  int // 带按选择器规则的用户数
}

type ruleAt struct {
	rule rbacv1.PolicyRule
	ns   string // 空为集群范围
}

func pick[T any](r *rand.Rand, xs []T) T { return xs[r.Intn(len(xs))] }

func subset(r *rand.Rand, xs []string, min int) []string {
	out := []string{}
	for _, x := range xs {
		if r.Intn(2) == 0 {
			out = append(out, x)
		}
	}
	for len(out) < min {
		out = append(out, pick(r, xs))
	}
	return sets.List(sets.New(out...))
}

func resName(p res) string {
	if p.sub != "" {
		return p.resource + "/" + p.sub
	}
	return p.resource
}

// randomRule 生成一条规则。impersonateOn 为真时动词改写成 impersonate-on:user-info:<动词>，且不出现通配。
func (g *gen) randomRule(impersonateOn bool) rbacv1.PolicyRule {
	r := g.r
	base := pick(r, pool)
	groupRes := []string{}
	for _, p := range pool {
		if p.group == base.group {
			groupRes = append(groupRes, resName(p))
		}
	}
	resources := subset(r, groupRes, 1)
	if !impersonateOn && r.Intn(12) == 0 {
		resources = []string{"*"}
	}
	if r.Intn(10) == 0 {
		resources = []string{"*/" + pick(r, []string{"log", "status", "exec", "scale"})}
		if impersonateOn {
			resources = []string{"pods/" + pick(r, []string{"log", "status", "exec"})}
		}
	}
	verbs := subset(r, allVerbs, 1)
	if !impersonateOn && r.Intn(10) == 0 {
		verbs = []string{"*"}
	}
	if impersonateOn {
		for i, v := range verbs {
			verbs[i] = "impersonate-on:user-info:" + v
		}
	}
	rule := rbacv1.PolicyRule{APIGroups: []string{base.group}, Resources: resources, Verbs: verbs}
	if r.Intn(4) == 0 {
		rule.ResourceNames = subset(r, names, 1)
	}
	return rule
}

func (g *gen) userRules(i int) []ruleAt {
	n := 1 + g.r.Intn(4)
	out := []ruleAt{}
	for j := 0; j < n; j++ {
		ns := ""
		if g.r.Intn(3) > 0 {
			ns = pick(g.r, testNamespaces)
		}
		out = append(out, ruleAt{rule: g.randomRule(false), ns: ns})
	}
	return out
}

func (g *gen) ceilRules(k int) []ruleAt {
	n := 2 + g.r.Intn(5)
	out := []ruleAt{}
	for j := 0; j < n; j++ {
		ns := ""
		if g.r.Intn(4) == 0 {
			ns = pick(g.r, testNamespaces)
		}
		out = append(out, ruleAt{rule: g.randomRule(true), ns: ns})
	}
	return out
}

// request 由规则（可为空）生成一个请求。
func (g *gen) request(from *ruleAt) (method, path string, sel string) {
	r := g.r
	var p res
	verb := ""
	ns := pick(r, testNamespaces)
	name := pick(r, names)
	if from != nil {
		// 从规则里取一个具体的（资源, 动词, 命名空间, 名字）。
		rule := from.rule
		cands := []res{}
		for _, q := range pool {
			if q.group != rule.APIGroups[0] {
				continue
			}
			for _, rr := range rule.Resources {
				if rr == "*" || rr == resName(q) || (strings.HasPrefix(rr, "*/") && q.sub == rr[2:]) {
					cands = append(cands, q)
				}
			}
		}
		if len(cands) > 0 {
			p = pick(r, cands)
			vs := []string{}
			for _, v := range rule.Verbs {
				v = strings.TrimPrefix(v, "impersonate-on:user-info:")
				if v == "*" {
					vs = append(vs, p.verbs...)
				} else if sets.New(p.verbs...).Has(v) {
					vs = append(vs, v)
				}
			}
			if len(vs) > 0 {
				verb = pick(r, vs)
			}
			if from.ns != "" {
				ns = from.ns
			}
			if len(rule.ResourceNames) > 0 {
				name = pick(r, rule.ResourceNames)
			}
		}
	}
	if verb == "" {
		p = pick(r, pool)
		verb = pick(r, p.verbs)
	}
	prefix := "/api/" + p.version
	if p.group != "" {
		prefix = "/apis/" + p.group + "/" + p.version
	}
	if p.namespaced {
		prefix += "/namespaces/" + ns
	}
	q := url.Values{}
	coll := prefix + "/" + p.resource
	item := coll + "/" + name
	if p.sub != "" {
		item += "/" + p.sub
	}
	switch verb {
	case "get":
		method, path = http.MethodGet, item
	case "list", "watch":
		method, path = http.MethodGet, coll
		if verb == "watch" {
			q.Set("watch", "true")
			q.Set("timeoutSeconds", "1")
		}
		switch r.Intn(5) {
		case 0:
			q.Set("fieldSelector", "metadata.name="+name)
		case 1:
			q.Set("labelSelector", selKey+"="+selVal)
		case 2:
			if p.resource == "pods" {
				q.Set("fieldSelector", fieldKey+"="+fieldVal)
			} else {
				q.Set("labelSelector", "tier=web")
			}
		}
	case "create":
		method, path = http.MethodPost, coll
		if p.sub != "" {
			path = item
		}
		q.Set("dryRun", "All")
	case "update":
		method, path = http.MethodPut, item
		q.Set("dryRun", "All")
	case "patch":
		method, path = http.MethodPatch, item
		q.Set("dryRun", "All")
	case "delete":
		method, path = http.MethodDelete, item
		q.Set("dryRun", "All")
	case "deletecollection":
		method, path = http.MethodDelete, coll
		q.Set("dryRun", "All")
		if r.Intn(2) == 0 {
			q.Set("labelSelector", selKey+"="+selVal)
		}
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
		sel = q.Get("labelSelector") + q.Get("fieldSelector")
	}
	return method, path, sel
}

// Main 是 difftest 子命令。
func Main(ctx context.Context, fs *flag.FlagSet, args []string) error {
	kc := fs.String("kubeconfig", "", "管理员 kubeconfig（建对象用）")
	nCases := fs.Int("cases", 1200, "组数")
	nMCP := fs.Int("mcp", 12, "允许清单（mcp 身份）个数")
	nUsers := fs.Int("users", 150, "用户数")
	seed := fs.Int64("seed", 20261115, "随机种子")
	whListen := fs.String("webhook-listen", "", "授权 webhook 监听地址；为空时不生成按选择器的规则")
	out := fs.String("out", "difftest-result.json", "结果文件")
	cleanup := fs.Bool("cleanup", false, "只删除本测试建的对象")
	keep := fs.Bool("keep", false, "结束后保留对象")
	readsOnly := fs.Bool("reads-only", false, "只生成 get、list、watch（/query 的请求域）")
	connectCreate := fs.Bool("connect-create", false, "复刻时对 GET 的 exec/attach/portforward 另查用户的 create")
	_ = fs.Parse(args)
	rc, err := common.LoadConfig(*kc)
	if err != nil {
		return err
	}
	cs := common.Clientset(rc)
	if *cleanup {
		return clean(ctx, cs)
	}
	g := &gen{r: rand.New(rand.NewSource(*seed)), userRule: map[int][]ruleAt{}, ceilRule: map[int][]ruleAt{}}
	wh := &webhook{}
	if *whListen != "" {
		ln, err := net.Listen("tcp", *whListen)
		if err != nil {
			return err
		}
		srv := &http.Server{Handler: wh, ReadHeaderTimeout: 5 * time.Second}
		go func() { _ = srv.Serve(ln) }()
		defer srv.Close()
	}
	fmt.Println("建对象 ...")
	if err := setup(ctx, cs, g, *nMCP, *nUsers, *whListen != ""); err != nil {
		return err
	}
	wh.mu.Lock()
	wh.rules = g.wh
	wh.mu.Unlock()
	if !*keep {
		defer func() { _ = clean(context.Background(), cs) }()
	}
	// 等聚合角色与 RBAC 缓存跟上。
	time.Sleep(15 * time.Second)

	ts := &tokens.Source{Client: cs, Namespace: saNS, Expiration: 3600 * time.Second, RenewAhead: time.Minute}
	cacheTok, err := ts.Token(ctx, cacheSA)
	if err != nil {
		return err
	}
	cacheCS := kubernetes.NewForConfigOrDie(common.WithToken(rc, cacheTok))
	up, err := common.NewUpstream(rc)
	if err != nil {
		return err
	}
	rif := &request.RequestInfoFactory{APIPrefixes: sets.NewString("api", "apis"), GrouplessAPIPrefixes: sets.NewString("api")}

	var cases []Case
	stats := map[string]int{}
	for n := 0; n < *nCases; n++ {
		k := g.r.Intn(*nMCP)
		u := g.r.Intn(*nUsers)
		var from *ruleAt
		bias := "random"
		switch g.r.Intn(3) {
		case 0:
			rr := g.userRule[u]
			from, bias = &rr[g.r.Intn(len(rr))], "user"
		case 1:
			rr := g.ceilRule[k]
			from, bias = &rr[g.r.Intn(len(rr))], "ceiling"
		}
		method, path, sel := g.request(from)
		// -reads-only：只取 /query 的请求域（get、list、watch），换着生成直到落在其中。
		for tries := 0; *readsOnly && tries < 100; tries++ {
			if method == http.MethodGet && !strings.Contains(path, "/exec") {
				break
			}
			if tries == 10 { // 这条规则里没有读动词：改为随机请求
				from, bias = nil, "random"
			}
			method, path, sel = g.request(from)
		}
		c := Case{N: n, MCP: k, User: u, Method: method, Path: path, Selector: sel, Bias: bias}
		mcpTok, err := ts.Token(ctx, fmt.Sprintf("diff-mcp-%d", k))
		if err != nil {
			return err
		}
		uname := fmt.Sprintf("%s%d", userPfx, u)
		ugroups := userGroups(u)
		extra := map[string][]string{headers.KeyChannel: {extChan}}
		var body []byte
		if method == http.MethodPost || method == http.MethodPut {
			body = []byte(`{"metadata":{"name":"obj-1"}}`)
		}
		if method == http.MethodPatch {
			body = []byte(`{}`)
		}
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		rr, err := probe.Do(rctx, up, mcpTok, &probe.Imp{User: uname, UID: "uid-" + uname, Groups: ugroups, Extra: extra}, method, path, body, "")
		cancel()
		if err != nil {
			return fmt.Errorf("第 %d 组：%w", n, err)
		}
		c.RealCode = rr.Code
		// 严格判定：任何 403 都算拒绝。消息里没有“cannot ”的 403 单独计数（处理器里的二次授权或准入）。
		authz403 := rr.Code == 403 && strings.Contains(rr.Message, "cannot ")
		c.Admission = rr.Code == 403 && !authz403
		c.Real = rr.Code != 403
		if rr.Code == 403 {
			c.RealMsg = rr.Message
		}
		// 复刻：用同一个 URL 解析出属性。
		hr, _ := http.NewRequest(method, path, nil)
		info, err := rif.NewRequestInfo(hr)
		if err != nil {
			return err
		}
		c.Verb, c.HasName, c.SubRes = info.Verb, info.Name != "", info.Subresource
		ra := &authzv1.ResourceAttributes{Namespace: info.Namespace, Verb: info.Verb, Group: info.APIGroup, Version: info.APIVersion,
			Resource: info.Resource, Subresource: info.Subresource, Name: info.Name}
		if info.FieldSelector != "" {
			ra.FieldSelector = &authzv1.FieldSelectorAttributes{RawSelector: info.FieldSelector}
		}
		if info.LabelSelector != "" {
			ra.LabelSelector = &authzv1.LabelSelectorAttributes{RawSelector: info.LabelSelector}
		}
		sar := func(user, uid string, groups []string, ex map[string][]string, verb string) (bool, error) {
			a := *ra
			a.Verb = verb
			exv := map[string]authzv1.ExtraValue{}
			for k, v := range ex {
				exv[k] = v
			}
			s, err := cacheCS.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authzv1.SubjectAccessReview{Spec: authzv1.SubjectAccessReviewSpec{
				ResourceAttributes: &a, User: user, UID: uid, Groups: groups, Extra: exv}}, metav1.CreateOptions{})
			if err != nil {
				return false, err
			}
			return s.Status.Allowed, nil
		}
		withAuth := append(append([]string{}, ugroups...), "system:authenticated")
		if c.UserSAR, err = sar(uname, "uid-"+uname, withAuth, extra, info.Verb); err != nil {
			return err
		}
		if c.UserNoAu, err = sar(uname, "uid-"+uname, ugroups, extra, info.Verb); err != nil {
			return err
		}
		saUser := "system:serviceaccount:" + saNS + ":" + fmt.Sprintf("diff-mcp-%d", k)
		if c.MCPSAR, err = sar(saUser, "", []string{"system:serviceaccounts", "system:serviceaccounts:" + saNS, "system:authenticated"}, nil, "impersonate-on:user-info:"+info.Verb); err != nil {
			return err
		}
		c.Replica = c.UserSAR && c.MCPSAR
		// -connect-create：kube-apiserver 对 GET 方式的 exec、attach、portforward 在处理器里另查用户的 create
		// （实测：只有 get 的用户得到消息为空的 403）。复刻时补上这一次检查。
		if *connectCreate && c.Replica && info.Verb == "get" && (info.Subresource == "exec" || info.Subresource == "attach" || info.Subresource == "portforward") {
			ok, err := sar(uname, "uid-"+uname, withAuth, extra, "create")
			if err != nil {
				return err
			}
			c.Replica = ok
		}
		c.Match = c.Replica == c.Real
		switch {
		case c.Real && c.Replica:
			c.Category = "both-allow"
		case !c.Real && !c.Replica:
			c.Category = "both-deny"
		case c.Real:
			c.Category = "real-allow-replica-deny"
		default:
			c.Category = "real-deny-replica-allow"
		}
		stats[c.Category]++
		if c.Admission {
			stats["admission-403"]++
		}
		if c.UserNoAu != c.UserSAR {
			stats["system:authenticated-matters"]++
		}
		if sel != "" {
			stats["with-selector"]++
		}
		if c.HasName && (info.Verb == "list" || info.Verb == "watch") {
			stats["list-watch-by-name"]++
		}
		if c.SubRes != "" {
			stats["with-subresource"]++
		}
		if c.MCPSAR && !c.UserSAR {
			stats["ceiling-allow-user-deny"]++
		}
		if !c.MCPSAR && c.UserSAR {
			stats["user-allow-ceiling-deny"]++
		}
		cases = append(cases, c)
		if (n+1)%200 == 0 {
			fmt.Printf("已跑 %d 组\n", n+1)
		}
	}
	mismatch := []Case{}
	for _, c := range cases {
		if !c.Match {
			mismatch = append(mismatch, c)
		}
	}
	stats["total"] = len(cases)
	stats["mismatch"] = len(mismatch)
	wh.mu.Lock()
	stats["webhook-calls"] = wh.calls
	wh.mu.Unlock()
	keys := []string{}
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("%-32s %d\n", k, stats[k])
	}
	if len(mismatch) > maxDetail {
		fmt.Printf("不一致 %d 组，只列前 %d 组\n", len(mismatch), maxDetail)
	}
	for i, c := range mismatch {
		if i >= maxDetail {
			break
		}
		b, _ := json.Marshal(c)
		fmt.Println(string(b))
	}
	// 记下本轮的参数，结果文件自己说明覆盖面（复核意见 r05-4）。
	params := map[string]any{"cases": *nCases, "mcpAllowlists": *nMCP, "users": *nUsers, "readsOnly": *readsOnly,
		"connectCreate": *connectCreate, "webhook": *whListen != "", "mcpAllowlistsWithSelectorRule": g.mcpSel, "usersWithSelectorRule": g.userSel}
	fmt.Printf("参数 %v\n", params)
	b, _ := json.MarshalIndent(map[string]any{"seed": *seed, "params": params, "stats": stats, "mismatch": mismatch, "cases": cases}, "", " ")
	return os.WriteFile(*out, b, 0o644)
}

func userGroups(u int) []string {
	return []string{fmt.Sprintf("%sg%d", groupPfx, u%20), fmt.Sprintf("%steam-%d", groupPfx, u%7)}
}

func meta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Labels: map[string]string{label: "true"}}
}

func ignoreExists(err error) error {
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

func setup(ctx context.Context, cs kubernetes.Interface, g *gen, nMCP, nUsers int, withWebhook bool) error {
	for _, ns := range append([]string{saNS}, testNamespaces...) {
		if _, err := cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: meta(ns)}, metav1.CreateOptions{}); ignoreExists(err) != nil {
			return err
		}
		// 真实集群里 default ServiceAccount 由控制器建；envtest 没有控制器，ServiceAccount 准入插件会让
		// 建 Pod 的请求因找不到它而 403（与授权无关的伪差异）。这里补建，kind 上已存在时忽略。
		d := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: ns}}
		if _, err := cs.CoreV1().ServiceAccounts(ns).Create(ctx, d, metav1.CreateOptions{}); ignoreExists(err) != nil {
			return err
		}
	}
	rb := cs.RbacV1()
	create := func(obj any) error {
		var err error
		switch o := obj.(type) {
		case *rbacv1.ClusterRole:
			_, err = rb.ClusterRoles().Create(ctx, o, metav1.CreateOptions{})
		case *rbacv1.ClusterRoleBinding:
			_, err = rb.ClusterRoleBindings().Create(ctx, o, metav1.CreateOptions{})
		case *rbacv1.Role:
			_, err = rb.Roles(o.Namespace).Create(ctx, o, metav1.CreateOptions{})
		case *rbacv1.RoleBinding:
			_, err = rb.RoleBindings(o.Namespace).Create(ctx, o, metav1.CreateOptions{})
		case *corev1.ServiceAccount:
			_, err = cs.CoreV1().ServiceAccounts(o.Namespace).Create(ctx, o, metav1.CreateOptions{})
		}
		return ignoreExists(err)
	}
	// 缓存身份：只能创建 SubjectAccessReview。
	sa := &corev1.ServiceAccount{ObjectMeta: meta(cacheSA)}
	sa.Namespace = saNS
	if err := create(sa); err != nil {
		return err
	}
	if err := create(&rbacv1.ClusterRole{ObjectMeta: meta("v05-diff-cache"), Rules: []rbacv1.PolicyRule{{APIGroups: []string{"authorization.k8s.io"}, Resources: []string{"subjectaccessreviews"}, Verbs: []string{"create"}}}}); err != nil {
		return err
	}
	if err := create(&rbacv1.ClusterRoleBinding{ObjectMeta: meta("v05-diff-cache"), RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "v05-diff-cache"},
		Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: cacheSA, Namespace: saNS}}}); err != nil {
		return err
	}
	// “可模拟谁”：不限名（这里只测“模拟时可做什么”的复刻）。
	if err := create(&rbacv1.ClusterRole{ObjectMeta: meta(whoRole), Rules: []rbacv1.PolicyRule{{APIGroups: []string{"authentication.k8s.io"},
		Resources: []string{"users", "groups", "uids", "userextras/" + headers.KeyChannel}, Verbs: []string{"impersonate:user-info"}}}}); err != nil {
		return err
	}
	whoSubjects := []rbacv1.Subject{}
	for k := 0; k < nMCP; k++ {
		name := fmt.Sprintf("diff-mcp-%d", k)
		s := &corev1.ServiceAccount{ObjectMeta: meta(name)}
		s.Namespace = saNS
		if err := create(s); err != nil {
			return err
		}
		whoSubjects = append(whoSubjects, rbacv1.Subject{Kind: "ServiceAccount", Name: name, Namespace: saNS})
		rules := g.ceilRules(k)
		g.ceilRule[k] = rules
		if err := bindRules(create, fmt.Sprintf("v05-diff-ceil-%d", k), rules, rbacv1.Subject{Kind: "ServiceAccount", Name: name, Namespace: saNS}); err != nil {
			return err
		}
		if withWebhook && g.r.Intn(3) == 0 {
			sr := selRule{User: "system:serviceaccount:" + saNS + ":" + name, Resource: "pods", Field: g.r.Intn(2) == 0,
				Verbs: []string{"impersonate-on:user-info:list", "impersonate-on:user-info:watch"}}
			g.wh = append(g.wh, sr)
			g.ceilRule[k] = append(g.ceilRule[k], ruleAt{rule: rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: sr.Verbs}})
			g.mcpSel++
		}
	}
	if err := create(&rbacv1.ClusterRoleBinding{ObjectMeta: meta(whoRole), RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: whoRole}, Subjects: whoSubjects}); err != nil {
		return err
	}
	// 隐含的 system:authenticated 组：任何已认证用户都能读名为 public 的 ConfigMap。
	if err := create(&rbacv1.ClusterRole{ObjectMeta: meta(publicCR), Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"get"}, ResourceNames: []string{"public"}}}}); err != nil {
		return err
	}
	if err := create(&rbacv1.ClusterRoleBinding{ObjectMeta: meta(publicCR), RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: publicCR},
		Subjects: []rbacv1.Subject{{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: "system:authenticated"}}}); err != nil {
		return err
	}
	// 聚合角色：5 个，各由两份带标签的 ClusterRole 组成。
	for a := 0; a < 5; a++ {
		agg := fmt.Sprintf("v05-diff-agg-%d", a)
		cr := &rbacv1.ClusterRole{ObjectMeta: meta(agg), AggregationRule: &rbacv1.AggregationRule{ClusterRoleSelectors: []metav1.LabelSelector{{MatchLabels: map[string]string{"v05-diff-agg": agg}}}}}
		if err := create(cr); err != nil {
			return err
		}
		for p := 0; p < 2; p++ {
			part := &rbacv1.ClusterRole{ObjectMeta: meta(fmt.Sprintf("%s-part-%d", agg, p)), Rules: []rbacv1.PolicyRule{g.randomRule(false)}}
			part.Labels["v05-diff-agg"] = agg
			if err := create(part); err != nil {
				return err
			}
		}
	}
	for u := 0; u < nUsers; u++ {
		uname := fmt.Sprintf("%s%d", userPfx, u)
		subj := rbacv1.Subject{Kind: "User", APIGroup: "rbac.authorization.k8s.io", Name: uname}
		if g.r.Intn(4) == 0 {
			subj = rbacv1.Subject{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: userGroups(u)[g.r.Intn(2)]}
		}
		rules := g.userRules(u)
		g.userRule[u] = rules
		if err := bindRules(create, fmt.Sprintf("v05-diff-user-%d", u), rules, subj); err != nil {
			return err
		}
		if g.r.Intn(10) == 0 {
			agg := fmt.Sprintf("v05-diff-agg-%d", g.r.Intn(5))
			if err := create(&rbacv1.ClusterRoleBinding{ObjectMeta: meta(fmt.Sprintf("v05-diff-user-%d-agg", u)), RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: agg},
				Subjects: []rbacv1.Subject{{Kind: "User", APIGroup: "rbac.authorization.k8s.io", Name: uname}}}); err != nil {
				return err
			}
		}
		if withWebhook && g.r.Intn(5) == 0 {
			sr := selRule{User: uname, Resource: "pods", Namespace: pick(g.r, testNamespaces), Field: g.r.Intn(2) == 0, Verbs: []string{"list", "watch", "deletecollection"}}
			g.wh = append(g.wh, sr)
			g.userRule[u] = append(g.userRule[u], ruleAt{rule: rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: sr.Verbs}, ns: sr.Namespace})
			g.userSel++
		}
	}
	return nil
}

// bindRules：集群范围的规则进一个 ClusterRole（ClusterRoleBinding），命名空间内的规则按命名空间各建 Role 与 RoleBinding。
// 另有一半概率把集群范围的 ClusterRole 改用 RoleBinding 在某个命名空间里授予。
func bindRules(create func(any) error, name string, rules []ruleAt, subj rbacv1.Subject) error {
	cluster := []rbacv1.PolicyRule{}
	byNS := map[string][]rbacv1.PolicyRule{}
	for _, r := range rules {
		if r.ns == "" {
			cluster = append(cluster, r.rule)
		} else {
			byNS[r.ns] = append(byNS[r.ns], r.rule)
		}
	}
	if len(cluster) > 0 {
		if err := create(&rbacv1.ClusterRole{ObjectMeta: meta(name), Rules: cluster}); err != nil {
			return err
		}
		if err := create(&rbacv1.ClusterRoleBinding{ObjectMeta: meta(name), RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: name}, Subjects: []rbacv1.Subject{subj}}); err != nil {
			return err
		}
	}
	for ns, rs := range byNS {
		role := &rbacv1.Role{ObjectMeta: meta(name), Rules: rs}
		role.Namespace = ns
		if err := create(role); err != nil {
			return err
		}
		b := &rbacv1.RoleBinding{ObjectMeta: meta(name), RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: name}, Subjects: []rbacv1.Subject{subj}}
		b.Namespace = ns
		if err := create(b); err != nil {
			return err
		}
	}
	return nil
}

func clean(ctx context.Context, cs kubernetes.Interface) error {
	sel := metav1.ListOptions{LabelSelector: label + "=true"}
	rb := cs.RbacV1()
	_ = rb.ClusterRoleBindings().DeleteCollection(ctx, metav1.DeleteOptions{}, sel)
	_ = rb.ClusterRoles().DeleteCollection(ctx, metav1.DeleteOptions{}, sel)
	for _, ns := range append([]string{saNS}, testNamespaces...) {
		_ = cs.CoreV1().Namespaces().Delete(ctx, ns, metav1.DeleteOptions{})
	}
	return nil
}
