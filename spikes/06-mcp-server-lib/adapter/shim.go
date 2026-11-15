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

package adapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"matrspace.com/matrspace/internal/gateway/identity"
)

const maxShimBody = 4 << 20

// Shim 是接法 A 的适配层挂点。上游 pkg/mcp.Server 不暴露 SDK 的 Server，适配层加不了接收中间件，
// 也包不住上游的工具 handler，所以只能在 HTTP 层、进入 SDK 之前处理 JSON-RPC：
//
//   - 每个 POST 先经 canonicalMessage：严格解析（重复键、只差大小写的键、批量、尾随数据都拒绝），
//     再重新编码成规范字节；交给上游的只有这份字节（canonical.go）。
//   - tools/call：取工具名与目标集群写进上下文（供 mcp-tool 附加信息，并让 Provider 核对上游要取的
//     目标）；对写工具调用 Confirmer.Decide。需要确认或被拒绝时由 Shim 自己写 JSON-RPC 响应；
//     确认通过时把确认标记放进请求上下文再交给上游。这依赖无状态模式：工具 handler 的上下文来自
//     这一次 HTTP 请求。
//   - tools/list：缓冲上游的响应，按本次请求的权限范围删掉写工具，cacheScope 改为 private，再写回
//     （FilterToolsList）。改写不了时整个响应作废，不原样放行。
type Shim struct {
	Next http.Handler
	// Confirmer 为 nil 时不做确认：写调用原样交给上游，由 writeGate 拒绝（接法 A0）。
	Confirmer *Confirmer
	// ReadOnly 是工具名到上游注解 readOnlyHint 的映射；不在表里或为 false 的都按写工具处理。
	ReadOnly        map[string]bool
	FilterToolsList bool
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (s *Shim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Body == nil {
		s.Next.ServeHTTP(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxShimBody+1))
	_ = r.Body.Close()
	if err != nil || len(body) > maxShimBody {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	canon, err := canonicalMessage(body)
	if err != nil {
		writeRPCError(w, http.StatusBadRequest, nil, -32600, err.Error())
		return
	}
	var msg rpcMsg
	if err := sdkUnmarshal(canon, &msg); err != nil {
		writeRPCError(w, http.StatusBadRequest, nil, -32600, "matr-mcp: invalid JSON-RPC envelope: "+err.Error())
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(canon))
	r.ContentLength = int64(len(canon))
	r.Header.Set("Content-Length", strconv.Itoa(len(canon)))
	switch msg.Method {
	case "tools/call":
		s.toolsCall(w, r, msg)
	case "tools/list":
		if !s.FilterToolsList {
			s.Next.ServeHTTP(w, r)
			return
		}
		s.toolsList(w, r)
	default:
		s.Next.ServeHTTP(w, r)
	}
}

func (s *Shim) toolsCall(w http.ResponseWriter, r *http.Request, msg rpcMsg) {
	var p struct {
		Name           string               `json:"name"`
		Arguments      json.RawMessage      `json:"arguments"`
		InputResponses mcp.InputResponseMap `json:"inputResponses"`
		RequestState   string               `json:"requestState"`
		Meta           map[string]any       `json:"_meta"`
	}
	if err := sdkUnmarshal(msg.Params, &p); err != nil {
		writeRPCError(w, http.StatusOK, msg.ID, -32602, "matr-mcp: invalid tools/call params: "+err.Error())
		return
	}
	// 与上游 GoSdkToolCallParamsToToolCallRequest 相同的取法：参数解成 map，cluster 不是字符串时用默认目标。
	var am map[string]any
	_ = json.Unmarshal(p.Arguments, &am)
	target, _ := am["cluster"].(string)
	ctx := WithCallInfo(r.Context(), CallInfo{Tool: p.Name, Target: target, Bound: true})
	if s.ReadOnly[p.Name] || s.Confirmer == nil {
		s.Next.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	id, ok := identity.From(ctx)
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	proto := protocolOf(r, p.Meta)
	cctx, res := s.Confirmer.Decide(ctx, id, Call{
		Tool:           p.Name,
		Arguments:      p.Arguments,
		Protocol:       proto,
		Capabilities:   capabilitiesOf(p.Meta),
		RequestState:   p.RequestState,
		InputResponses: p.InputResponses,
	})
	if res != nil {
		writeRPCResult(w, msg.ID, res, proto >= NewProtocol)
		return
	}
	s.Next.ServeHTTP(w, r.WithContext(cctx))
}

func writeRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(out)
}

// protocolOf 取本次请求的协议版本：2026-07-28 起在 _meta 里，旧协议在 Mcp-Protocol-Version 头里。
func protocolOf(r *http.Request, meta map[string]any) string {
	if v, ok := meta["io.modelcontextprotocol/protocolVersion"].(string); ok && v != "" {
		return v
	}
	if v := r.Header.Get("Mcp-Protocol-Version"); v != "" {
		return v
	}
	return "2025-03-26"
}

func capabilitiesOf(meta map[string]any) *mcp.ClientCapabilities {
	raw, ok := meta["io.modelcontextprotocol/clientCapabilities"]
	if !ok {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var caps mcp.ClientCapabilities
	if sdkUnmarshal(b, &caps) != nil {
		return nil
	}
	return &caps
}

// writeRPCResult 写一条 JSON-RPC 响应。SDK 会给 2026-07-28 的结果加 resultType；Shim 绕过了 SDK，
// 所以在这里补上。
func writeRPCResult(w http.ResponseWriter, id json.RawMessage, res *mcp.CallToolResult, newProto bool) {
	b, err := json.Marshal(res)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if newProto {
		if res.InputRequests != nil {
			m["resultType"] = "input_required"
		} else {
			m["resultType"] = "complete"
		}
	}
	out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": m})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// toolsList 缓冲上游的 tools/list 响应并按权限范围裁剪。上游在无状态模式下对单个请求回一条
// SSE 事件（text/event-stream）；也处理 application/json。带结果却改写不了时返回 502，不放行原文。
func (s *Shim) toolsList(w http.ResponseWriter, r *http.Request) {
	rec := &bufferedWriter{header: http.Header{}, status: http.StatusOK}
	s.Next.ServeHTTP(rec, r)
	id, ok := identity.From(r.Context())
	keepWrite := ok && slices.Contains(id.Extra()[ExtraScope], "write")
	body := rec.buf.Bytes()
	ct := rec.header.Get("Content-Type")
	var err error
	switch {
	case strings.HasPrefix(ct, "text/event-stream"):
		body, err = s.rewriteSSE(body, keepWrite)
	case strings.HasPrefix(ct, "application/json"):
		body, err = s.rewriteJSON(body, keepWrite)
	}
	if err != nil {
		http.Error(w, "matr-mcp: cannot filter tools/list: "+err.Error(), http.StatusBadGateway)
		return
	}
	for k, v := range rec.header {
		if k != "Content-Length" {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(rec.status)
	_, _ = w.Write(body)
}

func (s *Shim) rewriteSSE(body []byte, keepWrite bool) ([]byte, error) {
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 64<<10), maxShimBody)
	for sc.Scan() {
		line := sc.Text()
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			b, err := s.rewriteJSON([]byte(data), keepWrite)
			if err != nil {
				return nil, err
			}
			line = "data: " + string(b)
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// rewriteJSON 改写一条 tools/list 响应：结果随令牌而变，cacheScope 一律改为 private（上游用 SDK 的
// 默认值 public，且不能配置）；令牌没有写范围时删掉写工具。没有 result 的（错误响应）原样返回。
func (s *Shim) rewriteJSON(b []byte, keepWrite bool) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m["result"] == nil {
		return b, nil
	}
	var res map[string]json.RawMessage
	if err := json.Unmarshal(m["result"], &res); err != nil {
		return nil, err
	}
	if res["tools"] == nil {
		return nil, errors.New("result has no tools")
	}
	if _, ok := res["cacheScope"]; ok { // 只有 2026-07-28 的结果带这个字段
		res["cacheScope"] = json.RawMessage(`"private"`)
	}
	if !keepWrite {
		var tools []json.RawMessage
		if err := json.Unmarshal(res["tools"], &tools); err != nil {
			return nil, err
		}
		kept := tools[:0]
		for _, t := range tools {
			var named struct {
				Name string `json:"name"`
			}
			if sdkUnmarshal(t, &named) == nil && s.ReadOnly[named.Name] {
				kept = append(kept, t)
			}
		}
		res["tools"], _ = json.Marshal(kept)
	}
	m["result"], _ = json.Marshal(res)
	return json.Marshal(m)
}

type bufferedWriter struct {
	header http.Header
	status int
	buf    bytes.Buffer
	wrote  bool
}

func (b *bufferedWriter) Header() http.Header { return b.header }
func (b *bufferedWriter) WriteHeader(code int) {
	if !b.wrote {
		b.status, b.wrote = code, true
	}
}
func (b *bufferedWriter) Write(p []byte) (int, error) {
	b.wrote = true
	return b.buf.Write(p)
}
func (b *bufferedWriter) Flush() {}
