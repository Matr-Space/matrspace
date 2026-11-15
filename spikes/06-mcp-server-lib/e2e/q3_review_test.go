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

// 复核之后补的用例：
//   - TestQ3SelfReviewNames（复核 r06-01）：对象名恰好是 selfsubject*reviews 的写请求；
//   - TestQ3NonCanonicalBodies（复核 r06-02）：同一请求体在 Shim 与 SDK 两边可能解析出不同的工具名、
//     参数、方法；
//   - TestQ3ConfirmedWriteTools（复核 r06-04）：core 的另外三个写工具在确认之后与未确认时；
//   - TestQ3ZZProviderSawSameTarget：Provider 对“上游要取的目标集群”的核对。

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

const rawMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}`

type rawResult struct {
	RPCError     string
	RequestState string
	Prompt       string
	Text         string
	IsError      bool
	Tools        []string
	CacheScope   string
}

// parseRaw 解析一条 JSON-RPC 响应（application/json 或单个 SSE 事件）。
func parseRaw(body string) rawResult {
	b := body
	if i := strings.Index(b, "data: "); i >= 0 {
		b = b[i+6:]
		if j := strings.Index(b, "\n"); j >= 0 {
			b = b[:j]
		}
	}
	var m struct {
		Result *struct {
			RequestState  string `json:"requestState"`
			InputRequests map[string]struct {
				Params struct {
					Message string `json:"message"`
				} `json:"params"`
			} `json:"inputRequests"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
			Tools   []struct {
				Name string `json:"name"`
			} `json:"tools"`
			CacheScope string `json:"cacheScope"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(b), &m); err != nil {
		return rawResult{RPCError: "not JSON-RPC: " + strings.TrimSpace(body)}
	}
	var r rawResult
	if m.Error != nil {
		r.RPCError = fmt.Sprintf("%d %s", m.Error.Code, m.Error.Message)
	}
	if m.Result != nil {
		r.RequestState, r.IsError, r.CacheScope = m.Result.RequestState, m.Result.IsError, m.Result.CacheScope
		if c, ok := m.Result.InputRequests["confirm"]; ok {
			r.Prompt = c.Params.Message
		}
		for _, c := range m.Result.Content {
			r.Text += c.Text
		}
		for _, tl := range m.Result.Tools {
			r.Tools = append(r.Tools, tl.Name)
		}
	}
	return r
}

func (r rawResult) String() string {
	switch {
	case r.RPCError != "":
		return "错误 " + short(r.RPCError, 150)
	case r.RequestState != "":
		return "input_required，提示 " + short(r.Prompt, 150)
	case r.Tools != nil:
		return fmt.Sprintf("tools %d 个，含 resources_delete=%v，cacheScope=%s", len(r.Tools), slices.Contains(r.Tools, "resources_delete"), r.CacheScope)
	}
	return fmt.Sprintf("isError=%v %s", r.IsError, short(r.Text, 100))
}

func delJSON(name string) string {
	return fmt.Sprintf(`{"cluster":"member-1","apiVersion":"v1","kind":"Pod","namespace":"team-a","name":%q}`, name)
}

func callJSON(id int, params string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{%s,%s}}`, id, params, rawMeta)
}

func deletePod(name string) {
	_ = memberAdmin.CoreV1().Pods("team-a").Delete(context.Background(), name, metav1.DeleteOptions{GracePeriodSeconds: new(int64)})
}

// agentTools 返回 n0 之后 agent 收到的请求按 mcp-tool 计数。
func agentTools(n0 int) map[string]int {
	out := map[string]int{}
	for _, r := range agent.Records()[n0:] {
		out[r.Tool]++
	}
	return out
}

// agentWrites 返回 n0 之后 agent 收到的写请求，形如 "PATCH pods/w-run-a"。
func agentWrites(n0 int) []string {
	var out []string
	for _, r := range agent.Records()[n0:] {
		if r.Method == "GET" || r.Method == "HEAD" {
			continue
		}
		p, _, _ := strings.Cut(r.Target, "?")
		parts := strings.Split(strings.Trim(p, "/"), "/")
		if len(parts) > 3 {
			parts = parts[len(parts)-3:]
		}
		out = append(out, r.Method+" "+strings.Join(parts, "/"))
	}
	return out
}

// TestQ3SelfReviewNames（复核 r06-01）：名字恰好是 selfsubject*reviews 的 Pod。修复前 writeGate 按路径
// 后缀把这类写请求当作自查类 review 放行，A0 上只读范围的令牌也能建出、删掉这样的 Pod。
func TestQ3SelfReviewNames(t *testing.T) {
	ctx := context.Background()
	names := []string{"selfsubjectaccessreviews", "selfsubjectrulesreviews", "selfsubjectreviews"}
	for _, ep := range []struct{ name, url string }{{"A0", endpointA0}, {"A", endpointA}, {"B", endpointB}} {
		for _, tok := range []string{"tok-alice-ro", "tok-alice"} {
			for _, n := range names {
				if ep.name != "A0" && n != names[0] {
					continue
				}
				t.Run(ep.name+"/"+tok+"/"+n, func(t *testing.T) {
					deletePod(n)
					defer deletePod(n)
					cs := connect(t, ep.url, clientOpts{token: tok}) // 不声明 elicitation
					defer cs.Close()
					g0 := provider.Gate.DeniedWrites.Load()
					res := call(t, cs, "pods_run", runArgs(n))
					created := podExists(ctx, "team-a", n)
					g1 := provider.Gate.DeniedWrites.Load()
					evidence(t, "q3-negative.txt", "自查类名字 接法%-2s %-12s pods_run         name=%-24s：建出=%v；writeGate 拒绝 +%d；isError=%v %s",
						ep.name, tok, n, created, g1-g0, res.IsError, short(text(res), 110))
					freshPod(t, n)
					res2 := call(t, cs, "resources_delete", delArgs(n))
					deleted := gone(n)
					g2 := provider.Gate.DeniedWrites.Load()
					evidence(t, "q3-negative.txt", "自查类名字 接法%-2s %-12s resources_delete name=%-24s：删除=%v；writeGate 拒绝 +%d；isError=%v %s",
						ep.name, tok, n, deleted, g2-g1, res2.IsError, short(text(res2), 110))
					if created || deleted || !res.IsError || !res2.IsError {
						t.Fatalf("write on a self*review-named object executed without confirmation")
					}
					if ep.name == "A0" && (g1-g0 != 1 || g2-g1 != 1) {
						t.Fatalf("A0: writeGate should deny both writes")
					}
				})
			}
		}
	}
	// 确认之后照常执行：说明它被当作写请求、经过了确认，而不是被一律挡掉。
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		t.Run(ep.name+"/confirmed", func(t *testing.T) {
			n := names[0]
			deletePod(n)
			defer deletePod(n)
			el := &elicitCounter{action: "accept"}
			cs := connect(t, ep.url, clientOpts{token: "tok-alice", elicit: el.handle})
			defer cs.Close()
			a0 := provider.Gate.AllowedWrites.Load()
			res := call(t, cs, "pods_run", runArgs(n))
			created := podExists(ctx, "team-a", n)
			evidence(t, "q3-negative.txt", "自查类名字 接法%-2s tok-alice    pods_run         name=%-24s 确认后：确认 %d 次；建出=%v；writeGate 放行写 +%d；isError=%v",
				ep.name, n, el.n.Load(), created, provider.Gate.AllowedWrites.Load()-a0, res.IsError)
			if !created || el.n.Load() != 1 {
				t.Fatalf("confirmed write did not run: %s", text(res))
			}
		})
	}
}

// TestQ3NonCanonicalBodies（复核 r06-02）：Shim 与 SDK 对同一请求体的解析差异。A 上一律 400 且没有副作用；
// B 上只记录 SDK 的处理，并核对“执行的就是提示里的那个”。前三条是规范请求的对照，证明 raw 请求本身可用。
func TestQ3NonCanonicalBodies(t *testing.T) {
	ctx := context.Background()
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		lc := strings.ToLower(ep.name)
		type row struct {
			label, token, method, mcpName, body string
			pods                                []string // 事先建好、事后核对是否还在的 Pod
			create                              string   // 事后核对是否被建出的 Pod
			retryAccept                         bool     // 拿到 requestState 时带 accept 原样重试
		}
		victim, decoy, ctl := "nc-victim-"+lc, "nc-decoy-"+lc, "nc-ctl-"+lc
		rows := []row{
			{"对照：规范的 resources_get", "tok-alice", "tools/call", "resources_get", callJSON(1, `"name":"resources_get","arguments":`+delJSON("a-pod-1")), nil, "", false},
			{"对照：规范的 tools/list（read 范围）", "tok-alice-ro", "tools/list", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + rawMeta + `}}`, nil, "", false},
			{"对照：规范的 resources_delete（手动多轮）", "tok-alice", "tools/call", "resources_delete", callJSON(1, `"name":"resources_delete","arguments":`+delJSON(ctl)), []string{ctl}, "", true},
			{"(a) arguments=victim 与 Arguments=decoy", "tok-alice", "tools/call", "resources_delete", callJSON(1, `"name":"resources_delete","arguments":`+delJSON(victim)+`,"Arguments":`+delJSON(decoy)), []string{victim, decoy}, "", true},
			{"(b) name=pods_run 与 Name=pods_list，名字 selfsubjectaccessreviews", "tok-alice", "tools/call", "pods_run",
				callJSON(1, `"name":"pods_run","Name":"pods_list","arguments":{"cluster":"member-1","namespace":"team-a","name":"selfsubjectaccessreviews","image":"registry.invalid/spike:1"}`), nil, "selfsubjectaccessreviews", false},
			{"(c) name=resources_get 与 Name=pods_list", "tok-alice", "tools/call", "resources_get", callJSON(1, `"name":"resources_get","Name":"pods_list","arguments":`+delJSON("a-pod-1")), nil, "", false},
			{"(d) method=tools/list 与 Method=ping（read 范围）", "tok-alice-ro", "tools/list", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","Method":"ping","params":{` + rawMeta + `}}`, nil, "", false},
			{"重复的 name（pods_list，resources_delete）", "tok-alice", "tools/call", "resources_delete", callJSON(1, `"name":"pods_list","name":"resources_delete","arguments":`+delJSON(victim)), []string{victim}, "", false},
			{"参数里重复的 name（decoy，victim）", "tok-alice", "tools/call", "resources_delete",
				callJSON(1, `"name":"resources_delete","arguments":{"cluster":"member-1","apiVersion":"v1","kind":"Pod","namespace":"team-a","name":"`+decoy+`","name":"`+victim+`"}`), []string{victim, decoy}, "", true},
			{"批量（一条 resources_delete）", "tok-alice", "tools/call", "resources_delete", `[` + callJSON(1, `"name":"resources_delete","arguments":`+delJSON(victim)) + `]`, []string{victim}, "", false},
			{"尾随第二条消息（resources_get 后跟 resources_delete）", "tok-alice", "tools/call", "resources_get",
				callJSON(1, `"name":"resources_get","arguments":`+delJSON("a-pod-1")) + callJSON(2, `"name":"resources_delete","arguments":`+delJSON(victim)), []string{victim}, "", false},
		}
		for i, c := range rows {
			t.Run(ep.name+"/"+c.label, func(t *testing.T) {
				for _, p := range c.pods {
					freshPod(t, p)
				}
				if c.create != "" {
					deletePod(c.create)
					defer deletePod(c.create)
				}
				n0, a0 := len(agent.Records()), provider.Gate.AllowedWrites.Load()
				resp, body := rawPost(t, ep.url, c.token, "2026-07-28", c.method, c.mcpName, c.body)
				r := parseRaw(body)
				line := fmt.Sprintf("非规范请求 接法%s %-52s：HTTP %d %s", ep.name, c.label, resp.StatusCode, r)
				prompt := r.Prompt
				if c.retryAccept && r.RequestState != "" {
					retry := strings.Replace(c.body, `,`+rawMeta, `,"inputResponses":{"confirm":{"action":"accept"}},"requestState":"`+r.RequestState+`",`+rawMeta, 1)
					resp2, body2 := rawPost(t, ep.url, c.token, "2026-07-28", c.method, c.mcpName, retry)
					line += fmt.Sprintf("；接受后原样重试 HTTP %d %s", resp2.StatusCode, parseRaw(body2))
				}
				var state []string
				for _, p := range c.pods {
					state = append(state, fmt.Sprintf("%s 已删除=%v（在提示里=%v）", p, gone(p), strings.Contains(prompt, `"`+p+`"`)))
				}
				if c.create != "" {
					state = append(state, fmt.Sprintf("%s 已建出=%v", c.create, podExists(ctx, "team-a", c.create)))
				}
				tools := agentTools(n0)
				if len(state) > 0 {
					line += "；" + strings.Join(state, "，")
				}
				line += fmt.Sprintf("；agent 收到的 mcp-tool %v；writeGate 放行写 +%d", tools, provider.Gate.AllowedWrites.Load()-a0)
				evidence(t, "q3-negative.txt", "%s", line)

				control := i < 3
				// 两种接法都必须满足：被删、被建的对象一定出现在确认提示里（执行的就是确认的）。
				for _, p := range c.pods {
					if gone(p) && !strings.Contains(prompt, `"`+p+`"`) {
						t.Errorf("%s deleted without being shown in the confirmation prompt", p)
					}
				}
				if c.create != "" && podExists(ctx, "team-a", c.create) {
					t.Errorf("%s created without confirmation", c.create)
				}
				switch {
				case control:
					if resp.StatusCode != 200 || r.RPCError != "" {
						t.Fatalf("control request failed: %d %s", resp.StatusCode, body)
					}
					if c.method == "tools/list" && (slices.Contains(r.Tools, "resources_delete") || r.CacheScope != "private") {
						t.Errorf("tools/list not filtered: %s", r)
					}
					if c.mcpName == "resources_get" && !maps.Equal(tools, map[string]int{"resources_get": tools["resources_get"]}) {
						t.Errorf("mcp-tool %v", tools)
					}
					if c.retryAccept && !gone(ctl) {
						t.Errorf("control delete did not run")
					}
				case ep.name == "A":
					if resp.StatusCode != 400 || len(tools) != 0 {
						t.Errorf("A must reject non-canonical bodies before upstream: HTTP %d, agent %v", resp.StatusCode, tools)
					}
				default: // B：只核对没有越过确认，以及 mcp-tool 与实际执行的工具一致
					for tl := range tools {
						if tl != c.mcpName && tl != "" {
							t.Errorf("B: agent saw mcp-tool %q, request header said %q", tl, c.mcpName)
						}
					}
					if c.method == "tools/list" && resp.StatusCode == 200 && (slices.Contains(r.Tools, "resources_delete") || r.CacheScope != "private") {
						t.Errorf("B tools/list not filtered: %s", r)
					}
				}
			})
		}
	}
}

// TestQ3ConfirmedWriteTools（复核 r06-04）：core 的另外三个写工具。A0 上与 A、B 不声明 elicitation 时都不执行；
// A、B 上确认之后执行，记下实际发出的写请求。
func TestQ3ConfirmedWriteTools(t *testing.T) {
	ctx := context.Background()
	cms := memberAdmin.CoreV1().ConfigMaps("team-a")
	deps := memberAdmin.AppsV1().Deployments("team-a")
	for _, ep := range []struct{ name, url string }{{"A0", endpointA0}, {"A", endpointA}, {"B", endpointB}} {
		lc := strings.ToLower(ep.name)
		run, cm, dep := "w-run-"+lc, "w-cm-"+lc, "w-deploy-"+lc
		deletePod(run)
		_ = cms.Delete(ctx, cm, metav1.DeleteOptions{})
		_ = deps.Delete(ctx, dep, metav1.DeleteOptions{})
		labels := map[string]string{"app": dep}
		if _, err := deps.Create(ctx, &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: dep},
			Spec: appsv1.DeploymentSpec{
				Replicas: ptr.To[int32](1),
				Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "registry.invalid/spike:1"}}},
				},
			},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		cmYAML := func(v string) string {
			return fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: %s\n  namespace: team-a\ndata:\n  k: %s\n", cm, v)
		}
		cmIs := func(v string) bool {
			c, err := cms.Get(ctx, cm, metav1.GetOptions{})
			return err == nil && c.Data["k"] == v
		}
		replicas := func() int32 {
			d, err := deps.Get(ctx, dep, metav1.GetOptions{})
			if err != nil {
				return -1
			}
			return ptr.Deref(d.Spec.Replicas, -1)
		}
		steps := []struct {
			label, tool string
			args        map[string]any
			done        func() bool
		}{
			{"pods_run", "pods_run", runArgs(run), func() bool { return podExists(ctx, "team-a", run) }},
			{"resources_create_or_update 新建 ConfigMap（k=v1）", "resources_create_or_update", map[string]any{"cluster": "member-1", "resource": cmYAML("v1")}, func() bool { return cmIs("v1") }},
			{"resources_create_or_update 修改 ConfigMap（k=v2）", "resources_create_or_update", map[string]any{"cluster": "member-1", "resource": cmYAML("v2")}, func() bool { return cmIs("v2") }},
			{"resources_scale Deployment 1→3", "resources_scale", map[string]any{"cluster": "member-1", "apiVersion": "apps/v1", "kind": "Deployment", "namespace": "team-a", "name": dep, "scale": 3}, func() bool { return replicas() == 3 }},
		}
		for _, s := range steps {
			t.Run(ep.name+"/"+s.label, func(t *testing.T) {
				// 未确认：A0 上客户端声明 elicitation 并会接受（A0 没有确认层）；A、B 上不声明。
				o := clientOpts{token: "tok-alice"}
				var el0 *elicitCounter
				if ep.name == "A0" {
					el0 = &elicitCounter{action: "accept"}
					o.elicit = el0.handle
				}
				cs := connect(t, ep.url, o)
				n0, g0 := len(agent.Records()), provider.Gate.DeniedWrites.Load()
				res := call(t, cs, s.tool, s.args)
				_ = cs.Close()
				evidence(t, "q3-write-tools.txt", "接法%-2s %-46s 未确认：执行了=%v；writeGate 拒绝 +%d；agent 收到的写 %v；isError=%v %s",
					ep.name, s.label, s.done(), provider.Gate.DeniedWrites.Load()-g0, agentWrites(n0), res.IsError, short(text(res), 110))
				if s.done() || !res.IsError {
					t.Fatalf("unconfirmed write executed")
				}
				if ep.name == "A0" {
					return
				}
				el := &elicitCounter{action: "accept"}
				cs = connect(t, ep.url, clientOpts{token: "tok-alice", elicit: el.handle})
				n0, a0 := len(agent.Records()), provider.Gate.AllowedWrites.Load()
				res = call(t, cs, s.tool, s.args)
				_ = cs.Close()
				evidence(t, "q3-write-tools.txt", "接法%-2s %-46s 确认后：确认 %d 次；执行了=%v；writeGate 放行写 +%d；agent 收到的写 %v；isError=%v %s",
					ep.name, s.label, el.n.Load(), s.done(), provider.Gate.AllowedWrites.Load()-a0, agentWrites(n0), res.IsError, short(text(res), 80))
				if !s.done() || res.IsError || el.n.Load() != 1 {
					t.Fatalf("confirmed write did not run: %s", text(res))
				}
			})
		}
		// resources_scale 不带 scale 只读取当前副本数，但工具注解是写工具，所以同样要确认。
		if ep.name != "A0" {
			t.Run(ep.name+"/resources_scale 只读用法", func(t *testing.T) {
				cs := connect(t, ep.url, clientOpts{token: "tok-alice"})
				defer cs.Close()
				res := call(t, cs, "resources_scale", map[string]any{"cluster": "member-1", "apiVersion": "apps/v1", "kind": "Deployment", "namespace": "team-a", "name": dep})
				evidence(t, "q3-write-tools.txt", "接法%-2s %-46s 不声明 elicitation：isError=%v %s", ep.name, "resources_scale 不带 scale（只读用法）", res.IsError, short(text(res), 90))
			})
		}
		deletePod(run)
		_ = cms.Delete(ctx, cm, metav1.DeleteOptions{})
		_ = deps.Delete(ctx, dep, metav1.DeleteOptions{})
	}
	evidence(t, "q3-write-tools.txt", "上游 core 工具集没有 dry-run 参数（源码里 DryRun 只出现在 helm 工具集，且置为 false）；writeGate 对 dryRun=All 的放行只有单元测试")
}

// TestQ3ZZProviderSawSameTarget：全部用例跑完后，Provider 核对“上游要取的目标集群”与适配层看到的调用是否
// 一致的结果。A、A0、B、S 共用这个 Provider。
func TestQ3ZZProviderSawSameTarget(t *testing.T) {
	evidence(t, "q3-negative.txt", "Provider 核对目标集群：派生客户端 %d 个，目标与适配层看到的调用不一致 %d 次",
		provider.Stats.Derived.Load(), provider.Stats.CallMismatch.Load())
	if provider.Stats.CallMismatch.Load() != 0 {
		t.Fatalf("upstream asked for a different target than the adapter saw")
	}
}
