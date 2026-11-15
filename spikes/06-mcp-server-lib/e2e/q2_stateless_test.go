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
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func rawPost(t *testing.T, url, token, proto, method, name, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if proto != "" {
		req.Header.Set("Mcp-Protocol-Version", proto)
	}
	if method != "" {
		req.Header.Set("Mcp-Method", method)
	}
	if name != "" {
		req.Header.Set("Mcp-Name", name)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, string(b)
}

// TestQ2StatelessWire：线上的无状态特征——没有 Mcp-Session-Id，GET 为 405，server/discover 可用，
// 不经握手直接 tools/call。
func TestQ2StatelessWire(t *testing.T) {
	const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	discover := `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + meta + `}}`
	callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"pods_list_in_namespace","arguments":{"namespace":"team-a","cluster":"member-1"},` + meta + `}}`
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		resp, body := rawPost(t, ep.url, "tok-alice", "2026-07-28", "server/discover", "", discover)
		if resp.StatusCode != 200 || resp.Header.Get("Mcp-Session-Id") != "" || !strings.Contains(body, `"result"`) {
			t.Fatalf("%s discover: %d sid=%q %s", ep.name, resp.StatusCode, resp.Header.Get("Mcp-Session-Id"), short(body, 300))
		}
		evidence(t, "q2-stateless.txt", "接法%s server/discover：HTTP %d，Content-Type=%s，Mcp-Session-Id=%q，响应 %s", ep.name, resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Mcp-Session-Id"), short(body, 220))
		resp, body = rawPost(t, ep.url, "tok-alice", "2026-07-28", "tools/call", "pods_list_in_namespace", callBody)
		if resp.StatusCode != 200 || resp.Header.Get("Mcp-Session-Id") != "" || !strings.Contains(body, "a-pod-1") {
			t.Fatalf("%s raw call: %d %s", ep.name, resp.StatusCode, short(body, 300))
		}
		evidence(t, "q2-stateless.txt", "接法%s 不经握手直接 tools/call（2026-07-28，_meta 带协议版本与能力）：HTTP %d，Mcp-Session-Id=%q，含 a-pod-1=%v，含 resultType=%v", ep.name, resp.StatusCode, resp.Header.Get("Mcp-Session-Id"), strings.Contains(body, "a-pod-1"), strings.Contains(body, `"resultType":"complete"`))
		resp, body = rawPost(t, ep.url, "tok-alice", "2026-07-28", "", "", callBody)
		evidence(t, "q2-stateless.txt", "接法%s 同一请求不带 Mcp-Method/Mcp-Name 头：HTTP %d %s", ep.name, resp.StatusCode, short(body, 160))
		req, _ := http.NewRequest(http.MethodGet, ep.url, nil)
		req.Header.Set("Authorization", "Bearer tok-alice")
		req.Header.Set("Accept", "text/event-stream")
		gr, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = gr.Body.Close()
		if gr.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s GET: %d", ep.name, gr.StatusCode)
		}
		evidence(t, "q2-stateless.txt", "接法%s GET（独立 SSE 流）：HTTP %d", ep.name, gr.StatusCode)
	}
}

// sweepArgs 是 core 读工具的最少参数。由 dave（view + 节点读 + nodes/proxy 的 get）调用。
var sweepArgs = map[string]map[string]any{
	"api_resources_list":     {"kind": "Pod"},
	"events_list":            {"namespace": "team-a"},
	"namespaces_list":        {},
	"nodes_log":              {"name": "n1", "query": "kubelet"},
	"nodes_stats_summary":    {"name": "n1"},
	"nodes_top":              {},
	"pods_get":               {"namespace": "team-a", "name": "a-pod-1"},
	"pods_list":              {},
	"pods_list_in_namespace": {"namespace": "team-a"},
	"pods_log":               {"namespace": "team-a", "name": "a-pod-1"},
	"pods_top":               {"namespace": "team-a"},
	"projects_list":          {},
	"resources_get":          {"apiVersion": "v1", "kind": "Pod", "namespace": "team-a", "name": "a-pod-1"},
	"resources_list":         {"apiVersion": "v1", "kind": "ConfigMap", "namespace": "team-a"},
}

// sessionWords 是“工具依赖会话或服务端发起的请求”时会出现的字样。
var sessionWords = []string{"session", "elicitation", "cannot be sent", "Mcp-Session-Id", "initialize"}

// TestQ2ToolsetsUnderStateless：core 工具集在 Stateless 下逐个可列出、可调用；新旧协议客户端都可读；
// 相邻请求落在不同副本上仍然成功。
func TestQ2ToolsetsUnderStateless(t *testing.T) {
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"B", endpointB}} {
		for _, proto := range []string{"", "2025-11-25"} {
			label := proto
			if label == "" {
				label = "2026-07-28"
			}
			t.Run(ep.name+"/"+label, func(t *testing.T) {
				h := &hitsA
				if ep.name == "B" {
					h = &hitsB
				}
				h0, h1 := h[0].Load(), h[1].Load()
				cs := connect(t, ep.url, clientOpts{token: "tok-dave", proto: proto})
				defer cs.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				got := cs.InitializeResult().ProtocolVersion
				lt, err := cs.ListTools(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, tl := range lt.Tools {
					names = append(names, tl.Name)
				}
				slices.Sort(names)
				var ok, toolErr []string
				for _, n := range names {
					args, isRead := sweepArgs[n]
					if !isRead {
						continue
					}
					a := map[string]any{"cluster": "member-1"}
					for k, v := range args {
						a[k] = v
					}
					res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: n, Arguments: a})
					if err != nil {
						t.Fatalf("%s: protocol error %v", n, err)
					}
					out := text(res)
					for _, w := range sessionWords {
						if strings.Contains(out, w) {
							t.Errorf("%s mentions %q: %s", n, w, short(out, 200))
						}
					}
					if res.IsError {
						toolErr = append(toolErr, n+"="+short(out, 110))
					} else {
						ok = append(ok, n)
					}
					if n == "pods_log" {
						evidence(t, "q2-stateless.txt", "接法%s %s pods_log 的返回（envtest 没有 kubelet，Pod 未调度）：isError=%v %q", ep.name, label, res.IsError, short(out, 120))
					}
				}
				d0, d1 := h[0].Load()-h0, h[1].Load()-h1
				evidence(t, "q2-stateless.txt", "接法%s 客户端请求 %s → 协商到 %s；tools/list %d 个（scope=read，已裁剪写工具）：%s", ep.name, label, got, len(names), strings.Join(names, ","))
				evidence(t, "q2-stateless.txt", "接法%s %s 读工具调用成功 %d 个：%s", ep.name, label, len(ok), strings.Join(ok, ","))
				evidence(t, "q2-stateless.txt", "接法%s %s 读工具返回工具错误 %d 个：%s", ep.name, label, len(toolErr), strings.Join(toolErr, " | "))
				evidence(t, "q2-stateless.txt", "接法%s %s 两个副本各收到 HTTP 请求 %d / %d", ep.name, label, d0, d1)
				if d0 == 0 || d1 == 0 {
					t.Fatalf("both replicas should serve: %d %d", d0, d1)
				}
			})
		}
	}
	evidence(t, "q2-stateless.txt", "以上用例中客户端看到 Mcp-Session-Id 的响应数：%d", sessionIDsSeen.Load())
	if sessionIDsSeen.Load() != 0 {
		t.Fatalf("session ids seen: %d", sessionIDsSeen.Load())
	}
}

// TestQ2ToolsListPerRequest：tools/list 能否按本次请求的身份裁剪。A 经 Shim 改写响应，B 在 SDK 的
// 接收中间件里裁剪，A0 没有 Shim 的裁剪。
func TestQ2ToolsListPerRequest(t *testing.T) {
	count := func(url, tok string) (int, []string) {
		cs := connect(t, url, clientOpts{token: tok})
		defer cs.Close()
		lt, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var rw []string
		for _, tl := range lt.Tools {
			if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
				rw = append(rw, tl.Name)
			}
		}
		slices.Sort(rw)
		return len(lt.Tools), rw
	}
	const listBody = `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	for _, ep := range []struct{ name, url string }{{"A", endpointA}, {"A0", endpointA0}, {"B", endpointB}} {
		w, ww := count(ep.url, "tok-alice")
		r, rw := count(ep.url, "tok-alice-ro")
		_, raw := rawPost(t, ep.url, "tok-alice-ro", "2026-07-28", "tools/list", "", listBody)
		scope := "?"
		for _, v := range []string{"private", "public"} {
			if strings.Contains(raw, `"cacheScope":"`+v+`"`) {
				scope = v
			}
		}
		evidence(t, "q2-stateless.txt", "tools/list 按请求裁剪 接法%s：scope=write %d 个（写工具 %v）；scope=read %d 个（写工具 %v）；响应的 cacheScope=%s", ep.name, w, ww, r, rw, scope)
		if ep.name != "A0" && scope != "private" {
			t.Errorf("%s: cacheScope %s", ep.name, scope)
		}
		if ep.name != "A0" && (len(rw) != 0 || len(ww) == 0) {
			t.Fatalf("%s filtering failed", ep.name)
		}
	}
}
