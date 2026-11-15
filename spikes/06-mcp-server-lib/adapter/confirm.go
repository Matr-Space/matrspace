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
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"matrspace.com/matrspace/internal/gateway/identity"
)

// 适配层确认的拒绝原因，写进工具结果，测试按前缀核对。
const (
	DenyScope          = "denied: token scope does not include write"
	DenyLegacyProtocol = "denied: client negotiated a protocol before 2026-07-28; writes are read-only on this endpoint"
	DenyNoElicitation  = "denied: client does not declare elicitation; writes need in-protocol confirmation"
	DenyBadState       = "denied: requestState invalid or not bound to this call"
	DenyDeclined       = "denied: user did not accept"
	DenyBadArguments   = "denied: arguments are not canonical JSON (duplicate keys or keys differing only in case)"
)

// NewProtocol 是支持多轮往返（MRTR，SEP-2322）的最低协议版本。
const NewProtocol = "2026-07-28"

// ConfirmStats 是 Confirmer 的计数。
type ConfirmStats struct {
	InputRequired atomic.Int64
	Accepted      atomic.Int64
	Denied        atomic.Int64
}

// Confirmer 实现适配层的协议内确认：用 2026-07-28 的多轮往返（MRTR，SEP-2322）。第一次调用
// 返回 input_required 与一个签名的 requestState；客户端完成确认后带着 inputResponses 与原样的
// requestState 重试。requestState 绑定主体、客户端、工具、参数摘要与到期时间，任一网关副本都能
// 校验（不需要服务端状态）。这正是 RFC 0001 §12.4 的句柄可以放的字段。
//
// 回落固定为拒绝：令牌没有写范围、协商到旧协议、没有声明 elicitation、状态不符、用户没有接受，
// 都拒绝。接法 B 在工具 handler 里调用 Gate；接法 A 在 HTTP 层的 ConfirmShim 里调用 Decide。
type Confirmer struct {
	Key   []byte
	TTL   time.Duration
	Stats ConfirmStats
}

type confirmState struct {
	Sub    string `json:"sub"`
	Client string `json:"client"`
	Tool   string `json:"tool"`
	Digest string `json:"digest"`
	Exp    int64  `json:"exp"`
	Nonce  string `json:"nonce"`
}

// Call 是 Decide 的输入：一次写工具调用里与确认有关的全部内容。
type Call struct {
	Tool      string
	Arguments json.RawMessage
	// Protocol 是本次请求的协议版本（2026-07-28 起取自请求的 _meta，旧协议取自会话）。
	Protocol string
	// Capabilities 是本次请求声明的客户端能力。
	Capabilities   *mcp.ClientCapabilities
	RequestState   string
	InputResponses mcp.InputResponseMap
}

// Gate 是接法 B 的入口：决定一次写调用是否执行。返回非空 ctx 表示执行（ctx 带确认标记）；
// 否则返回要回给客户端的结果。
func (c *Confirmer) Gate(ctx context.Context, req *mcp.CallToolRequest, id *identity.Identity, tool string) (context.Context, *mcp.CallToolResult) {
	p := req.Params
	return c.Decide(ctx, id, Call{
		Tool:           tool,
		Arguments:      p.Arguments,
		Protocol:       req.ProtocolVersion(),
		Capabilities:   req.ClientCapabilities(),
		RequestState:   p.RequestState,
		InputResponses: p.InputResponses,
	})
}

// Decide 是两种接法共用的判定。
func (c *Confirmer) Decide(ctx context.Context, id *identity.Identity, call Call) (context.Context, *mcp.CallToolResult) {
	if !slices.Contains(id.Extra()[ExtraScope], "write") {
		return nil, c.deny(DenyScope)
	}
	digest, canon, err := argsDigest(call.Tool, call.Arguments)
	if err != nil {
		return nil, c.deny(DenyBadArguments)
	}
	client := first(id.Extra()[ExtraMCPClient])
	if len(call.InputResponses) > 0 || call.RequestState != "" {
		st, err := c.open(call.RequestState)
		if err != nil || st.Sub != id.Name() || st.Client != client || st.Tool != call.Tool || st.Digest != digest || time.Now().Unix() > st.Exp {
			return nil, c.deny(DenyBadState)
		}
		r, ok := call.InputResponses["confirm"].(*mcp.ElicitResult)
		if !ok || r.Action != "accept" {
			return nil, c.deny(DenyDeclined)
		}
		c.Stats.Accepted.Add(1)
		return withConfirmed(ctx, confirmation{Tool: call.Tool, Digest: digest}), nil
	}
	if call.Protocol < NewProtocol {
		return nil, c.deny(DenyLegacyProtocol)
	}
	if call.Capabilities == nil || call.Capabilities.Elicitation == nil {
		return nil, c.deny(DenyNoElicitation)
	}
	state, err := c.seal(confirmState{Sub: id.Name(), Client: client, Tool: call.Tool, Digest: digest, Exp: time.Now().Add(c.TTL).Unix(), Nonce: nonce()})
	if err != nil {
		return nil, c.deny(DenyBadState)
	}
	c.Stats.InputRequired.Add(1)
	return nil, &mcp.CallToolResult{
		InputRequests: mcp.InputRequestMap{
			"confirm": &mcp.ElicitParams{
				Mode: "form",
				// 提示用规范化后的参数：与签进 requestState 的摘要、与交给上游的（接法 A）是同一份内容。
				Message:         fmt.Sprintf("Run %s with arguments %s ?", call.Tool, canon),
				RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
		RequestState: state,
	}
}

func (c *Confirmer) deny(msg string) *mcp.CallToolResult {
	c.Stats.Denied.Add(1)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func (c *Confirmer) seal(st confirmState) (string, error) {
	payload, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, c.Key)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (c *Confirmer) open(s string) (*confirmState, error) {
	p64, s64, ok := strings.Cut(s, ".")
	if !ok {
		return nil, errors.New("malformed state")
	}
	payload, err := base64.RawURLEncoding.DecodeString(p64)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(s64)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, c.Key)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, errors.New("bad state signature")
	}
	var st confirmState
	if err := json.Unmarshal(payload, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// argsDigest 对参数做规范化（严格解析后重新编码，键按字典序，数字保留字面量）再取摘要，同时返回
// 规范化的参数。重复键或参数名只差大小写的，不予确认。
func argsDigest(tool string, raw json.RawMessage) (string, []byte, error) {
	canon, err := canonicalArguments(raw)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(append([]byte(tool+"\n"), canon...))
	return hex.EncodeToString(sum[:]), canon, nil
}

func nonce() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
