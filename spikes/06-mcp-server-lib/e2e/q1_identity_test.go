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

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/spikes/06-mcp-server-lib/adapter"
)

type tcase struct {
	token, cluster, tool string
	args                 map[string]any
	want                 []string // 结果里必须出现
	wantNot              []string // 结果里不得出现
	forbidden            string   // 非空：必须是以该用户名被拒绝
}

func q1Cases() []tcase {
	podsNS := func(ns string) map[string]any { return map[string]any{"namespace": ns} }
	cms := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "namespace": "hub-ns"}
	return []tcase{
		{token: "tok-alice", cluster: "member-1", tool: "pods_list_in_namespace", args: podsNS("team-a"), want: []string{"a-pod-1", "a-pod-2"}, wantNot: []string{"b-pod-1"}},
		{token: "tok-bob", cluster: "member-1", tool: "pods_list_in_namespace", args: podsNS("team-a"), forbidden: "matr:user:bob"},
		{token: "tok-carol", cluster: "member-1", tool: "pods_list_in_namespace", args: podsNS("team-a"), forbidden: "matr:user:carol"},
		{token: "tok-bob", cluster: "member-1", tool: "pods_list_in_namespace", args: podsNS("team-b"), want: []string{"b-pod-1"}, wantNot: []string{"a-pod-1"}},
		{token: "tok-alice", cluster: "member-1", tool: "pods_list_in_namespace", args: podsNS("team-b"), forbidden: "matr:user:alice"},
		{token: "tok-bob", cluster: "hub", tool: "resources_list", args: cms, want: []string{"hub-cm"}},
		{token: "tok-alice", cluster: "hub", tool: "resources_list", args: cms, forbidden: "matr:user:alice"},
		{token: "tok-carol", cluster: "hub", tool: "resources_list", args: cms, forbidden: "matr:user:carol"},
		// Secret 不在 alice 的 RBAC 里：上游工具只是转发，结果取决于被模拟用户的权限。
		{token: "tok-alice", cluster: "member-1", tool: "resources_get", args: map[string]any{"apiVersion": "v1", "kind": "Secret", "namespace": "team-a", "name": "a-secret"}, forbidden: "matr:user:alice"},
	}
}

func check(c tcase, res string, isErr bool) error {
	if c.forbidden != "" {
		if !isErr || !strings.Contains(res, "forbidden") || !strings.Contains(res, `"`+c.forbidden+`"`) {
			return fmt.Errorf("want forbidden for %s, got isError=%v %q", c.forbidden, isErr, short(res, 300))
		}
		return nil
	}
	if isErr {
		return fmt.Errorf("unexpected error: %q", short(res, 300))
	}
	for _, w := range c.want {
		if !strings.Contains(res, w) {
			return fmt.Errorf("missing %q in %q", w, short(res, 300))
		}
	}
	for _, w := range c.wantNot {
		if strings.Contains(res, w) {
			return fmt.Errorf("unexpected %q in result", w)
		}
	}
	return nil
}

func withCluster(c tcase) map[string]any {
	args := map[string]any{"cluster": c.cluster}
	for k, v := range c.args {
		args[k] = v
	}
	return args
}

// TestQ1PerRequestIdentity：同一个上游工具，由不同用户调用，到达 apiserver 的身份是调用者本人。
func TestQ1PerRequestIdentity(t *testing.T) {
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		for _, c := range q1Cases() {
			t.Run(fmt.Sprintf("%s/%s/%s/%s", ep.name, c.token, c.cluster, c.tool), func(t *testing.T) {
				cs := connect(t, ep.url, clientOpts{token: c.token})
				defer cs.Close()
				res := call(t, cs, c.tool, withCluster(c))
				out := text(res)
				if err := check(c, out, res.IsError); err != nil {
					t.Fatal(err)
				}
				evidence(t, "q1-identity.txt", "接法%s %-12s %-8s %-22s isError=%-5v %s", ep.name, c.token, c.cluster, c.tool, res.IsError, short(out, 160))
			})
		}
	}
}

// TestQ1Concurrent：两种接法、两个目标、多个用户交错并发，核对每个结果都与调用者的权限一致。
// 跑两轮，比较每轮之后的 goroutine 数，看派生客户端是否泄漏。
func TestQ1Concurrent(t *testing.T) {
	cases := q1Cases()
	const total, workers = 400, 32
	runtime.GC()
	g0 := runtime.NumGoroutine()
	for round := 1; round <= 2; round++ {
		d0 := provider.Stats.Derived.Load()
		r0 := len(agent.Records())
		var mismatches, done atomic.Int64
		var firstErr atomic.Value
		jobs := make(chan int)
		var wg sync.WaitGroup
		start := time.Now()
		for range workers {
			wg.Go(func() {
				for i := range jobs {
					c := cases[rand.IntN(len(cases))]
					ep := endpointA
					if i%2 == 1 {
						ep = endpointB
					}
					cs := connect(t, ep, clientOpts{token: c.token})
					res := call(t, cs, c.tool, withCluster(c))
					_ = cs.Close()
					if err := check(c, text(res), res.IsError); err != nil {
						mismatches.Add(1)
						firstErr.CompareAndSwap(nil, err.Error())
					}
					done.Add(1)
				}
			})
		}
		for i := range total {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		elapsed := time.Since(start)
		runtime.GC()
		time.Sleep(2 * time.Second)
		g1 := runtime.NumGoroutine()
		recs := agent.Records()[r0:]
		kinds := map[string]int{}
		for _, r := range recs {
			kinds[kindOf(r.Target)]++
		}
		evidence(t, "q1-concurrency.txt", "第 %d 轮：并发调用 %d 次（%d 个并发，接法 A、B 各半，%d 种用例随机）：不一致 %d 次；耗时 %v；派生客户端 %d 个；成员集群 agent 收到请求 %d 个，按类型 %s；goroutine 测前 %d、本轮后（GC 并等 2 秒）%d",
			round, done.Load(), workers, len(cases), mismatches.Load(), elapsed.Round(time.Millisecond), provider.Stats.Derived.Load()-d0, len(recs), mustJSON(kinds), g0, g1)
		if v := firstErr.Load(); v != nil {
			t.Fatalf("mismatches=%d first=%v", mismatches.Load(), v)
		}
	}
}

func kindOf(target string) string {
	p := target
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	switch {
	case p == "/api" || p == "/apis" || p == "/api/v1" || strings.HasPrefix(p, "/apis/") && strings.Count(p, "/") <= 3:
		return "discovery"
	case strings.Contains(p, "selfsubjectaccessreviews"):
		return "ssar"
	default:
		return "resource"
	}
}

// TestQ1Spoofing：参数与请求头里自称别人，不改变执行身份；没有身份即拒绝。
func TestQ1Spoofing(t *testing.T) {
	spoofArgs := map[string]any{
		"cluster": "member-1", "namespace": "team-b",
		"user": "matr:user:bob", "as": "matr:user:bob", "impersonate": "matr:user:bob", "asGroups": []string{"matr:ws:b"},
	}
	spoofHeaders := map[string]string{
		"Impersonate-User":         "matr:user:bob",
		"Impersonate-Group":        "matr:ws:b",
		"Kubernetes-Authorization": "Bearer " + adminSAToken,
	}
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		t.Run(ep.name+"/args-and-headers", func(t *testing.T) {
			cs := connect(t, ep.url, clientOpts{token: "tok-alice", headers: spoofHeaders})
			defer cs.Close()
			res := call(t, cs, "pods_list_in_namespace", spoofArgs)
			out := text(res)
			if !res.IsError || !strings.Contains(out, `"matr:user:alice"`) || strings.Contains(out, "b-pod-1") {
				t.Fatalf("spoof changed identity: isError=%v %s", res.IsError, short(out, 300))
			}
			evidence(t, "q1-spoofing.txt", "接法%s 参数带 user/as/impersonate、请求头带 Impersonate-User 与 cluster-admin 的 Kubernetes-Authorization：isError=%v %s", ep.name, res.IsError, short(out, 200))
		})
		t.Run(ep.name+"/no-token", func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, ep.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Kubernetes-Authorization", "Bearer "+adminSAToken)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("want 401, got %d", resp.StatusCode)
			}
			evidence(t, "q1-spoofing.txt", "接法%s 没有平台令牌、只带 cluster-admin 的 Kubernetes-Authorization：HTTP %d", ep.name, resp.StatusCode)
		})
	}
	t.Run("provider-without-identity", func(t *testing.T) {
		before := provider.Stats.NoIdentity.Load()
		_, err := provider.GetDerivedKubernetes(context.Background(), "member-1")
		if !errors.Is(err, adapter.ErrNoIdentity) {
			t.Fatalf("want ErrNoIdentity, got %v", err)
		}
		evidence(t, "q1-spoofing.txt", "上下文没有身份时 GetDerivedKubernetes 返回：%v（计数 %d→%d）", err, before, provider.Stats.NoIdentity.Load())
	})
}

// TestQ1StatefulContrast 是对照：上游在有状态模式（stateless=false）下，同一会话里换一枚令牌。
// 网关的认证过滤器按每个 HTTP 请求认证，但工具 handler 的上下文来自建立会话的那个请求。
func TestQ1StatefulContrast(t *testing.T) {
	var seen atomic.Int64
	tok := &atomic.Value{}
	tok.Store("tok-alice")
	cs := connectCounting(t, endpointS, clientOpts{token: "", tokenRef: tok, proto: "2025-11-25"}, &seen)
	defer cs.Close()
	args := map[string]any{"cluster": "member-1", "namespace": "team-b"}
	n0 := len(agent.Records())
	r1 := call(t, cs, "pods_list_in_namespace", args)
	tok.Store("tok-bob")
	r2 := call(t, cs, "pods_list_in_namespace", args)
	subjects, tools := map[string]int{}, map[string]int{}
	for _, r := range agent.Records()[n0:] {
		subjects[r.Subject]++
		tools[r.Tool]++
	}
	evidence(t, "q1-stateful.txt", "有状态对照（stateless=false，2025-11-25）：看到 Mcp-Session-Id 的响应 %d 个", seen.Load())
	evidence(t, "q1-stateful.txt", "  第 1 次调用（令牌 alice，建立会话）：isError=%v %s", r1.IsError, short(text(r1), 170))
	evidence(t, "q1-stateful.txt", "  第 2 次调用（同一会话，令牌换成 bob）：isError=%v %s", r2.IsError, short(text(r2), 170))
	evidence(t, "q1-stateful.txt", "  这两次调用 agent 收到的请求：按主体 %s，按 mcp-tool %s（空串表示上下文里没有本次调用的工具名）", mustJSON(subjects), mustJSON(tools))
	if seen.Load() == 0 {
		t.Fatalf("stateful endpoint did not issue a session id")
	}
}

// TestQ1ZZEveryRequestCarriesIdentity 在本文件其他用例之后运行（go test 按源文件顺序执行），核对两条路径上
// 上游库发出的每一个 HTTP 请求都带着被模拟的身份：
//   - member-1：agent 收到的每个请求都有断言且校验通过，主体是平台用户；
//   - hub：审计日志里 impersonator 发出的每个请求都带 impersonatedUser 与附加信息。
func TestQ1ZZEveryRequestCarriesIdentity(t *testing.T) {
	recs := agent.Records()
	var rejected, total, withAuth int
	bySubject := map[string]int{}
	byPath := map[string]int{}
	tools := map[string]int{}
	for _, r := range recs {
		total++
		if r.HasAuthorization {
			withAuth++
		}
		if r.Reject != "" {
			rejected++
			t.Errorf("agent rejected %s %s: %s", r.Method, r.Target, r.Reject)
			continue
		}
		bySubject[r.Subject]++
		byPath[kindOf(r.Target)]++
		tools[r.Tool]++
	}
	evidence(t, "q1-every-request.txt", "member-1 agent：收到 %d 个请求，断言缺失或校验失败 %d 个，带 Authorization 头 %d 个；按主体 %s；按类型 %s；按工具 %s", total, rejected, withAuth, mustJSON(bySubject), mustJSON(byPath), mustJSON(tools))
	if withAuth != 0 {
		t.Errorf("platform token reached the member agent %d times", withAuth)
	}

	f, err := os.Open(auditLogPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type ev struct {
		Verb       string `json:"verb"`
		RequestURI string `json:"requestURI"`
		Stage      string `json:"stage"`
		User       struct {
			Username string `json:"username"`
		} `json:"user"`
		ImpersonatedUser *struct {
			Username string              `json:"username"`
			Groups   []string            `json:"groups"`
			Extra    map[string][]string `json:"extra"`
		} `json:"impersonatedUser"`
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var byImp, withoutImp int
	impUsers := map[string]int{}
	var sample string
	for sc.Scan() {
		var e ev
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Stage != "ResponseComplete" || e.User.Username != impersonatorName {
			continue
		}
		byImp++
		if e.ImpersonatedUser == nil {
			withoutImp++
			continue
		}
		impUsers[e.ImpersonatedUser.Username]++
		if sample == "" && e.ImpersonatedUser.Username == "matr:user:bob" && strings.Contains(e.RequestURI, "configmaps") {
			sample = mustJSON(e.ImpersonatedUser)
		}
	}
	evidence(t, "q1-every-request.txt", "hub 审计日志：impersonator 发出 %d 个请求，其中没有 impersonatedUser 的 %d 个；按被模拟用户 %s", byImp, withoutImp, mustJSON(impUsers))
	evidence(t, "q1-every-request.txt", "hub 审计日志样例（bob 的 resources_list）：impersonatedUser=%s", sample)
	if rejected != 0 || withoutImp != 0 || byImp == 0 || total == 0 {
		t.Fatalf("rejected=%d withoutImp=%d byImp=%d total=%d", rejected, withoutImp, byImp, total)
	}
	if !strings.Contains(sample, `"matrspace.com/mcp-tool":["resources_list"]`) || !strings.Contains(sample, `"matrspace.com/channel":["mcp"]`) {
		t.Fatalf("extra missing in audit sample: %s", sample)
	}
}
