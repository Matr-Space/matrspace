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
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type clientOpts struct {
	token string
	// tokenRef 非空时每个请求取它当前的值（有状态对照用：同一会话里换令牌）。
	tokenRef *atomic.Value
	proto    string            // 空为 SDK 默认（2026-07-28）
	headers  map[string]string // 额外的 HTTP 头
	// elicit 非空时客户端声明 elicitation 能力，并用它应答。
	elicit func(*mcp.ElicitRequest) (*mcp.ElicitResult, error)
	noMRTR bool
}

// headerRT 给每个出站请求加头，并记下响应里的 Mcp-Session-Id。
type headerRT struct {
	o           clientOpts
	sessionSeen *atomic.Int64
}

func (h headerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	tok := h.o.token
	if h.o.tokenRef != nil {
		tok, _ = h.o.tokenRef.Load().(string)
	}
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	for k, v := range h.o.headers {
		r.Header.Set(k, v)
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && resp.Header.Get("Mcp-Session-Id") != "" && h.sessionSeen != nil {
		h.sessionSeen.Add(1)
	}
	return resp, err
}

var sessionIDsSeen atomic.Int64

func connect(t testing.TB, endpoint string, o clientOpts) *mcp.ClientSession {
	t.Helper()
	return connectCounting(t, endpoint, o, &sessionIDsSeen)
}

// connectCounting 同 connect，Mcp-Session-Id 计入 seen（有状态对照用单独的计数）。
func connectCounting(t testing.TB, endpoint string, o clientOpts, seen *atomic.Int64) *mcp.ClientSession {
	t.Helper()
	opts := &mcp.ClientOptions{}
	if o.elicit != nil {
		f := o.elicit
		opts.ElicitationHandler = func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) { return f(req) }
	}
	if o.noMRTR {
		opts.MultiRoundTrip = &mcp.MultiRoundTripOptions{Disabled: true}
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "spike-client", Version: "0.0.0"}, opts)
	tr := &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           &http.Client{Transport: headerRT{o: o, sessionSeen: seen}, Timeout: 60 * time.Second},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	var so *mcp.ClientSessionOptions
	if o.proto != "" {
		so = &mcp.ClientSessionOptions{ProtocolVersion: o.proto}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cs, err := c.Connect(ctx, tr, so)
	if err != nil {
		t.Fatalf("connect %s: %v", endpoint, err)
	}
	return cs
}

func call(t testing.TB, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := callErr(cs, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

func callErr(cs *mcp.ClientSession, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return cs.CallTool(ctx, p)
}

// elicitCounter 记录客户端被要求确认的次数，并按 action 应答。
type elicitCounter struct {
	n      atomic.Int64
	action string
	last   atomic.Value
}

func (e *elicitCounter) handle(req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	e.n.Add(1)
	e.last.Store(req.Params.Message)
	return &mcp.ElicitResult{Action: e.action}, nil
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// evidence 把关键输出写进 SPIKE_RESULTS_DIR，报告引用。
var evidenceMu sync.Mutex

func evidence(t testing.TB, file, format string, args ...any) {
	t.Helper()
	line := fmt.Sprintf(format, args...)
	t.Log(line)
	if resultsDir == "" {
		return
	}
	evidenceMu.Lock()
	defer evidenceMu.Unlock()
	f, err := os.OpenFile(filepath.Join(resultsDir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Errorf("evidence: %v", err)
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

func short(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
