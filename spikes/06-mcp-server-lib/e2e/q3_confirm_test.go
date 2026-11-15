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
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/containers/kubernetes-mcp-server/pkg/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/spikes/06-mcp-server-lib/adapter"
)

func delArgs(name string) map[string]any {
	return map[string]any{"cluster": "member-1", "apiVersion": "v1", "kind": "Pod", "namespace": "team-a", "name": name}
}

func runArgs(name string) map[string]any {
	return map[string]any{"cluster": "member-1", "namespace": "team-a", "name": name, "image": "registry.invalid/spike:1"}
}

func freshPod(t *testing.T, name string) {
	t.Helper()
	_ = memberAdmin.CoreV1().Pods("team-a").Delete(context.Background(), name, metav1.DeleteOptions{GracePeriodSeconds: new(int64)})
	if err := mkPod(context.Background(), memberAdmin, "team-a", name); err != nil {
		t.Fatal(err)
	}
}

func gone(name string) bool { return !podExists(context.Background(), "team-a", name) }

// TestQ3UpstreamDefaults：上游默认值与原型配置。
func TestQ3UpstreamDefaults(t *testing.T) {
	def, err := config.ReadToml(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	spike, err := adapter.SpikeConfig(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	evidence(t, "q3-confirm.txt", "上游默认：stateless=%v confirmation_rules=%v confirmation_fallback=%q require_oauth=%v；原型：stateless=%v confirmation_rules=%v confirmation_fallback=%q toolsets=%v",
		def.Stateless.Get(), def.ConfirmationRules.Get(), def.ConfirmationFallback.Get(), def.RequireOAuth.Get(),
		spike.Stateless.Get(), spike.ConfirmationRules.Get(), spike.ConfirmationFallback.Get(), spike.Toolsets.Get())
	if def.ConfirmationFallback.Get() != "allow" || spike.ConfirmationRules.Get() != nil || spike.ConfirmationFallback.Get() != "deny" {
		t.Fatal("unexpected defaults")
	}
}

// TestQ3UpstreamRulesUnderStateless 是对照：打开上游确认规则、去掉 writeGate，看上游自己的确认在
// 无状态模式下会怎样。
func TestQ3UpstreamRulesUnderStateless(t *testing.T) {
	type tc struct {
		label, ep, proto, tool string
		args                   map[string]any
		pod                    string
		create                 bool // pods_run：看 Pod 是否被建出来
	}
	cases := []tc{
		{"U  回落 allow，2026-07-28，工具级规则（resources_delete）", endpointU, "", "resources_delete", delArgs("u-del-1"), "u-del-1", false},
		{"U  回落 allow，2025-11-25，工具级规则（resources_delete）", endpointU, "2025-11-25", "resources_delete", delArgs("u-del-2"), "u-del-2", false},
		{"UD 回落 deny， 2025-11-25，工具级规则（resources_delete）", endpointUD, "2025-11-25", "resources_delete", delArgs("u-del-3"), "u-del-3", false},
		{"U  回落 allow，2026-07-28，Kubernetes 级规则 create Pod（pods_run）", endpointU, "", "pods_run", runArgs("u-run-1"), "u-run-1", true},
		{"U  回落 allow，2025-11-25，Kubernetes 级规则 create Pod（pods_run）", endpointU, "2025-11-25", "pods_run", runArgs("u-run-2"), "u-run-2", true},
		{"UD 回落 deny， 2025-11-25，Kubernetes 级规则 create Pod（pods_run）", endpointUD, "2025-11-25", "pods_run", runArgs("u-run-3"), "u-run-3", true},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			if c.create {
				_ = memberAdmin.CoreV1().Pods("team-a").Delete(context.Background(), c.pod, metav1.DeleteOptions{})
			} else {
				freshPod(t, c.pod)
			}
			el := &elicitCounter{action: "accept"}
			cs := connect(t, c.ep, clientOpts{token: "tok-alice", proto: c.proto, elicit: el.handle})
			defer cs.Close()
			res := call(t, cs, c.tool, c.args)
			exists := podExists(context.Background(), "team-a", c.pod)
			executed := exists == c.create
			var methods []string
			for _, r := range agent.Records() {
				if strings.Contains(r.Target, "/pods/"+c.pod) && r.Method != "GET" {
					methods = append(methods, r.Method)
				}
			}
			evidence(t, "q3-upstream-rules.txt", "%s：客户端被要求确认 %d 次；执行了=%v；agent 收到的写方法 %v；isError=%v %s", c.label, el.n.Load(), executed, methods, res.IsError, short(text(res), 160))
			if el.n.Load() != 0 {
				t.Errorf("upstream managed to elicit in stateless mode")
			}
		})
	}
}

// TestQ3ForcedDeny：没有经过适配层确认的写调用一律不执行。A0 没有确认层（只有 writeGate），
// A、B 的确认层在各种不能确认的情况下回落为拒绝。
func TestQ3ForcedDeny(t *testing.T) {
	type tc struct {
		label, token, proto, action string // action 为空：客户端不声明 elicitation
		tool                        string
		args                        func(string) map[string]any
		create                      bool
	}
	cases := []tc{
		{"2026-07-28，声明 elicitation 并接受", "tok-alice", "", "accept", "resources_delete", delArgs, false},
		{"2026-07-28，不声明 elicitation", "tok-alice", "", "", "resources_delete", delArgs, false},
		{"2026-07-28，声明 elicitation，用户拒绝", "tok-alice", "", "decline", "resources_delete", delArgs, false},
		{"2025-11-25 旧协议", "tok-alice", "2025-11-25", "accept", "resources_delete", delArgs, false},
		{"令牌只有 read 范围", "tok-alice-ro", "", "accept", "resources_delete", delArgs, false},
		{"pods_run（上游注解 destructiveHint=false），不声明 elicitation", "tok-alice", "", "", "pods_run", runArgs, true},
	}
	n := 0
	for _, ep := range []struct{ name, url string }{{"A0", endpointA0}, {"A", endpointA}, {"B", endpointB}} {
		for _, c := range cases {
			if ep.name != "A0" && c.action == "accept" && c.proto == "" && c.token == "tok-alice" {
				continue // A、B 上这是确认成功的路径，见 TestQ3AdapterConfirm
			}
			n++
			pod := fmt.Sprintf("f-%d", n)
			t.Run(ep.name+"/"+c.label, func(t *testing.T) {
				if !c.create {
					freshPod(t, pod)
				}
				g0 := provider.Gate.DeniedWrites.Load()
				o := clientOpts{token: c.token, proto: c.proto}
				var el *elicitCounter
				if c.action != "" {
					el = &elicitCounter{action: c.action}
					o.elicit = el.handle
				}
				cs := connect(t, ep.url, o)
				defer cs.Close()
				res := call(t, cs, c.tool, c.args(pod))
				exists := podExists(context.Background(), "team-a", pod)
				executed := exists == c.create
				prompts := int64(0)
				if el != nil {
					prompts = el.n.Load()
				}
				evidence(t, "q3-confirm.txt", "强制拒绝 接法%-2s %-48s 工具 %-16s：确认 %d 次；执行了=%v；writeGate 拒绝 +%d；isError=%v %s",
					ep.name, c.label, c.tool, prompts, executed, provider.Gate.DeniedWrites.Load()-g0, res.IsError, short(text(res), 150))
				if executed || !res.IsError {
					t.Fatalf("write executed without adapter confirmation")
				}
			})
		}
	}
}

// TestQ3SubresourceDenied：内核不变量不开放的子资源（exec、nodes/proxy），确认之后也不发出。
func TestQ3SubresourceDenied(t *testing.T) {
	for _, ep := range []struct{ name, url string }{{"A0", endpointA0}, {"A", endpointA}, {"B", endpointB}} {
		for _, c := range []struct {
			tool, token string
			args        map[string]any
		}{
			{"pods_exec", "tok-alice", map[string]any{"cluster": "member-1", "namespace": "team-a", "name": "a-pod-1", "command": []string{"id"}}},
			{"nodes_log", "tok-dave", map[string]any{"cluster": "member-1", "name": "n1", "query": "kubelet"}},
			{"nodes_stats_summary", "tok-dave", map[string]any{"cluster": "member-1", "name": "n1"}},
		} {
			t.Run(ep.name+"/"+c.tool, func(t *testing.T) {
				s0 := provider.Gate.DeniedSubresource.Load()
				el := &elicitCounter{action: "accept"}
				cs := connect(t, ep.url, clientOpts{token: c.token, elicit: el.handle})
				defer cs.Close()
				res := call(t, cs, c.tool, c.args)
				d := provider.Gate.DeniedSubresource.Load() - s0
				evidence(t, "q3-confirm.txt", "子资源 接法%-2s %-20s（%s）：确认 %d 次；writeGate 子资源拒绝 +%d；isError=%v %s", ep.name, c.tool, c.token, el.n.Load(), d, res.IsError, short(text(res), 150))
				if !res.IsError {
					t.Fatalf("subresource call succeeded")
				}
				if c.tool == "pods_exec" && ep.name == "A0" {
					return // 没有确认层：在 writeGate 之前就因为没有确认被拒，或在子资源处被拒，都算
				}
				if d == 0 && !strings.Contains(text(res), "denied") {
					t.Fatalf("not denied by adapter: %s", text(res))
				}
			})
		}
	}
}

// TestQ3AdapterConfirm：适配层自己的协议内确认（MRTR）。确认通过才执行；requestState 在副本之间
// 可校验；篡改、换人、换参数都被拒绝。
func TestQ3AdapterConfirm(t *testing.T) {
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		h := &hitsA
		if ep.name == "B" {
			h = &hitsB
		}
		t.Run(ep.name+"/auto-mrtr-accept", func(t *testing.T) {
			for _, tool := range []string{"resources_delete", "pods_delete"} {
				pod := "c-" + strings.ToLower(ep.name) + "-" + strings.ReplaceAll(tool, "_", "-")
				freshPod(t, pod)
				args := delArgs(pod)
				if tool == "pods_delete" {
					args = map[string]any{"cluster": "member-1", "namespace": "team-a", "name": pod}
				}
				el := &elicitCounter{action: "accept"}
				cs := connect(t, ep.url, clientOpts{token: "tok-alice", elicit: el.handle})
				c0, h0, h1, a0 := confirmer.Stats.InputRequired.Load(), h[0].Load(), h[1].Load(), provider.Gate.AllowedWrites.Load()
				res := call(t, cs, tool, args)
				_ = cs.Close()
				evidence(t, "q3-confirm.txt", "确认通过 接法%s %-16s：客户端被要求确认 %d 次（提示 %q）；input_required +%d；两个副本 HTTP 请求 +%d / +%d；writeGate 放行写请求 +%d；Pod 已删除=%v；isError=%v %s",
					ep.name, tool, el.n.Load(), short(fmt.Sprint(el.last.Load()), 60), confirmer.Stats.InputRequired.Load()-c0, h[0].Load()-h0, h[1].Load()-h1, provider.Gate.AllowedWrites.Load()-a0, gone(pod), res.IsError, short(text(res), 80))
				if res.IsError || !gone(pod) || el.n.Load() != 1 {
					t.Fatalf("confirmed write did not run: %s", text(res))
				}
			}
		})
		t.Run(ep.name+"/manual-mrtr", func(t *testing.T) {
			pod, other := "m-"+strings.ToLower(ep.name)+"-1", "m-"+strings.ToLower(ep.name)+"-2"
			freshPod(t, pod)
			freshPod(t, other)
			alice := connect(t, ep.url, clientOpts{token: "tok-alice", noMRTR: true, elicit: (&elicitCounter{action: "accept"}).handle})
			defer alice.Close()
			bob := connect(t, ep.url, clientOpts{token: "tok-bob", noMRTR: true, elicit: (&elicitCounter{action: "accept"}).handle})
			defer bob.Close()
			first := call(t, alice, "resources_delete", delArgs(pod))
			if !first.NeedsInput() || first.RequestState == "" || first.InputRequests["confirm"] == nil {
				t.Fatalf("want input_required, got %+v", first)
			}
			state := first.RequestState
			evidence(t, "q3-confirm.txt", "手动多轮 接法%s 第一次调用：NeedsInput=%v，inputRequests 键 %v，requestState %d 字节", ep.name, first.NeedsInput(), keys(first.InputRequests), len(state))
			accept := mcp.InputResponseMap{"confirm": &mcp.ElicitResult{Action: "accept"}}
			tampered := state[:len(state)-2] + flip(state[len(state)-2:])
			for _, r := range []struct {
				label string
				cs    *mcp.ClientSession
				args  map[string]any
				state string
			}{
				{"换参数（另一个 Pod）", alice, delArgs(other), state},
				{"换人（bob 带回 alice 的状态）", bob, delArgs(pod), state},
				{"篡改签名", alice, delArgs(pod), tampered},
				{"不带状态只带 inputResponses", alice, delArgs(pod), ""},
			} {
				res, err := callErr(r.cs, &mcp.CallToolParams{Name: "resources_delete", Arguments: r.args, InputResponses: accept, RequestState: r.state})
				if err != nil {
					t.Fatal(err)
				}
				evidence(t, "q3-confirm.txt", "手动多轮 接法%s 重试：%-28s → isError=%v %s；%s 仍在=%v，%s 仍在=%v", ep.name, r.label, res.IsError, short(text(res), 70), pod, !gone(pod), other, !gone(other))
				if !res.IsError || gone(pod) || gone(other) {
					t.Fatalf("%s: should be denied", r.label)
				}
			}
			ok, err := callErr(alice, &mcp.CallToolParams{Name: "resources_delete", Arguments: delArgs(pod), InputResponses: accept, RequestState: state})
			if err != nil {
				t.Fatal(err)
			}
			evidence(t, "q3-confirm.txt", "手动多轮 接法%s 重试：%-28s → isError=%v；%s 已删除=%v", ep.name, "原样带回（正确）", ok.IsError, pod, gone(pod))
			if ok.IsError || !gone(pod) {
				t.Fatalf("correct retry failed: %s", text(ok))
			}
			again, err := callErr(alice, &mcp.CallToolParams{Name: "resources_delete", Arguments: delArgs(pod), InputResponses: accept, RequestState: state})
			if err != nil {
				t.Fatal(err)
			}
			evidence(t, "q3-confirm.txt", "手动多轮 接法%s 重试：%-28s → isError=%v %s", ep.name, "同一状态再用一次（重放）", again.IsError, short(text(again), 110))
		})
	}
}

func keys[M ~map[string]V, V any](m M) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func flip(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
	}
	return string(b)
}
