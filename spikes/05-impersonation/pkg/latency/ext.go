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

package latency

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"spike.local/impersonation/pkg/assertion"
	"spike.local/impersonation/pkg/common"
	"spike.local/impersonation/pkg/pki"
)

type ecdsaPriv = ecdsa.PrivateKey

func ecdsaKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), crand.Reader) }

// ExtAgentSA 是 extscale 里 agent 取令牌用的身份。
const ExtAgentSA = "ext-agent"

// ExtIdentities 返回共用的两个身份加 n 个扩展各一对。
func ExtIdentities(n int) map[string]string {
	m := map[string]string{"console": "imp-console", "mcp": "imp-mcp"}
	for e := 0; e < n; e++ {
		for _, ch := range []string{"console", "mcp"} {
			m[fmt.Sprintf("ext:ext%02d:%s", e, ch)] = fmt.Sprintf("imp-ext%02d-%s", e, ch)
		}
	}
	return m
}

// ExtSetup 建 RFC 0003 §8.7 规模测量的身份：共用两个，加 n 个扩展各一对；组清单 listN 项分片共用。
func ExtSetup(ctx context.Context, cs kubernetes.Interface, n, listN int) error {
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
		Subjects: []rbacv1.Subject{{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: member}}}
	tb.Namespace = targetNS
	if err := c.do(tb); err != nil {
		return err
	}
	// listN <= 0：组不限名（与 RFC 0001 §16 的组限名结论对应的配置）。
	var shards []string
	if listN > 0 {
		var err error
		if shards, err = groupShards(c, fmt.Sprintf("v05-ext-groups-l%d", listN), listN); err != nil {
			return err
		}
	}
	ids := ExtIdentities(n)
	names := []string{}
	for key, sa := range ids {
		ext := ""
		if strings.HasPrefix(key, "ext:") {
			ext = strings.Split(key, ":")[1]
		}
		if err := impersonator(c, sa, shards, ext); err != nil {
			return err
		}
		names = append(names, sa)
	}
	// agent 只能为这些身份取令牌（resourceNames 逐个列出）。
	sa := &corev1.ServiceAccount{ObjectMeta: meta(ExtAgentSA)}
	sa.Namespace = saNS
	if err := c.do(sa); err != nil {
		return err
	}
	role := &rbacv1.ClusterRole{ObjectMeta: meta("v05-ext-agent-token-" + fmt.Sprint(n)), Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"serviceaccounts/token"}, Verbs: []string{"create"}, ResourceNames: names}}}
	if err := c.do(role); err != nil {
		return err
	}
	b := &rbacv1.RoleBinding{ObjectMeta: meta("v05-ext-agent-token-" + fmt.Sprint(n)), RoleRef: roleRef(role.Name), Subjects: []rbacv1.Subject{saSubject(ExtAgentSA)}}
	b.Namespace = saNS
	return c.do(b)
}

// ExtCleanExtensions 只删除扩展身份（回到基线）。
func ExtCleanExtensions(ctx context.Context, cs kubernetes.Interface) error {
	crbs, err := cs.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{LabelSelector: label + "=true"})
	if err != nil {
		return err
	}
	for _, b := range crbs.Items {
		if strings.Contains(b.Name, "imp-ext") {
			_ = cs.RbacV1().ClusterRoleBindings().Delete(ctx, b.Name, metav1.DeleteOptions{})
		}
	}
	crs, _ := cs.RbacV1().ClusterRoles().List(ctx, metav1.ListOptions{LabelSelector: label + "=true"})
	for _, r := range crs.Items {
		if strings.Contains(r.Name, "imp-ext") {
			_ = cs.RbacV1().ClusterRoles().Delete(ctx, r.Name, metav1.DeleteOptions{})
		}
	}
	return nil
}

// ExtMain 是 extscale 子命令：作为“网关”向 agent 的内层端点施加负载（不经隧道），读 agent 自己记录的延迟。
// 测量点按 RFC 0003 §8.7：从 agent 收到请求到成员 apiserver 返回。
func ExtMain(ctx context.Context, fs *flag.FlagSet, args []string) error {
	kc := fs.String("kubeconfig", "", "管理员 kubeconfig（只在 -setup/-drop-ext 时用）")
	setup := fs.Bool("setup", false, "建身份")
	dropExt := fs.Bool("drop-ext", false, "删掉扩展身份")
	nExt := fs.Int("extensions", 20, "")
	listN := fs.Int("list", 1000, "组清单项数")
	agentAddr := fs.String("agent", "127.0.0.1:20512", "agent 内层端点")
	certDir := fs.String("pki", "pki", "")
	clusterID := fs.String("cluster-id", "", "")
	qps := fs.Int("qps", 50, "")
	dur := fs.Duration("duration", 5*time.Minute, "")
	groupsN := fs.Int("groups", 64, "")
	users := fs.Int("users", 500, "")
	callbackShare := fs.Float64("callback-share", 0.5, "回调请求占比；0 为基线（只有共用身份）")
	out := fs.String("out", "extscale-result.json", "")
	reset := fs.Bool("reset", true, "开始前清空 agent 的延迟样本")
	openGroups := fs.Bool("open-groups", false, "-setup 时组不限名（-list 仍用来生成用户的组名）")
	seed := fs.Int64("seed", 3, "")
	_ = fs.Parse(args)
	if *setup || *dropExt {
		rc, err := common.LoadConfig(*kc)
		if err != nil {
			return err
		}
		cs := common.Clientset(rc)
		if *dropExt {
			return ExtCleanExtensions(ctx, cs)
		}
		if *openGroups {
			return ExtSetup(ctx, cs, *nExt, 0)
		}
		return ExtSetup(ctx, cs, *nExt, *listN)
	}
	key, err := pki.LoadSigningKey(*certDir + "/assertion.key")
	if err != nil {
		return err
	}
	tc, err := pki.LoadPair(*certDir, "tunnel-client")
	if err != nil {
		return err
	}
	pool, err := pki.LoadPool(*certDir + "/ca.crt")
	if err != nil {
		return err
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{tc}, RootCAs: pool, ServerName: pki.AgentDNS(*clusterID)},
		ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 64}
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	base := "https://" + *agentAddr
	// 先清空 agent 的样本（-reset=false 时保留，用于多轮交错累计）。
	if *reset {
		if resp, err := client.Get(base + "/debug/stats?reset=1"); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		} else {
			return err
		}
	}
	r := rand.New(rand.NewSource(*seed))
	groupSets := make([][]string, *users)
	for u := range groupSets {
		g := []string{member}
		for _, i := range r.Perm(*listN)[:*groupsN-1] {
			g = append(g, GroupName(i))
		}
		groupSets[u] = g
	}
	var sent, failed atomic.Int64
	var mu sync.Mutex
	interval := time.Second / time.Duration(*qps)
	tk := time.NewTicker(interval)
	defer tk.Stop()
	deadline := time.Now().Add(*dur)
	var wg sync.WaitGroup
	target := "/api/v1/namespaces/" + targetNS + "/configmaps/cm-1"
	seq := 0
	for time.Now().Before(deadline) && ctx.Err() == nil {
		<-tk.C
		mu.Lock()
		seq++
		n := seq
		u := r.Intn(*users)
		ch := "console"
		if r.Intn(2) == 0 {
			ch = "mcp"
		}
		ext := ""
		if r.Float64() < *callbackShare {
			ext = fmt.Sprintf("ext%02d", r.Intn(*nExt))
		}
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := time.Now().Unix()
			cred := "session"
			if ch == "mcp" {
				cred = "oidc"
			}
			if ext != "" {
				cred = "extension"
			}
			rid := fmt.Sprintf("req-EXT%08d", n)
			c := &assertion.Claims{Ver: 1, Iss: "https://hub.v05.invalid", Aud: "matr:cluster:" + *clusterID, Sub: fmt.Sprintf("matr:user:ext-%d", u),
				Groups: groupSets[u], Chan: ch, Cred: cred, JTI: rid + ".1", RID: rid, RTH: assertion.Binding(http.MethodGet, "", target, nil), Iat: now, Exp: now + 30, Ext: ext}
			sig, err := assertion.Sign(key, "assertion-v05", c)
			if err != nil {
				failed.Add(1)
				return
			}
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/k8s"+target, nil)
			req.Header.Set(assertion.HeaderName, sig)
			req.Header.Set("Audit-ID", c.JTI)
			resp, err := client.Do(req)
			sent.Add(1)
			if err != nil {
				failed.Add(1)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 {
				if failed.Add(1) < 3 {
					fmt.Println("状态", resp.StatusCode, ext, ch)
				}
			}
		}()
	}
	wg.Wait()
	resp, err := client.Get(base + "/debug/stats")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var st map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return err
	}
	// 汇总：共用身份（console、mcp）与回调身份（ext:*）各一组。
	res := map[string]any{"sent": sent.Load(), "failed": failed.Load(), "agent": st}
	b, _ := json.MarshalIndent(res, "", " ")
	fmt.Println(string(b))
	return os.WriteFile(*out, b, 0o644)
}
