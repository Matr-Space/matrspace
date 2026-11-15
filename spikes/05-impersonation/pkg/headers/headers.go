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

// Package headers 由断言构造发给 kube-apiserver 的 impersonation 请求头（RFC 0001 §3.3、§9.2、§9.4）。
package headers

import (
	"fmt"
	"net/http"
	"strings"

	"spike.local/impersonation/pkg/assertion"
)

// 附加信息的键（RFC 0001 §3.3）。
const (
	KeyChannel    = "matrspace.com/channel"
	KeyCredential = "matrspace.com/credential"
	KeyScope      = "matrspace.com/scope"
	KeyPath       = "matrspace.com/path"
	KeyMCPClient  = "matrspace.com/mcp-client"
	KeyMCPTool    = "matrspace.com/mcp-tool"
	KeyExtension  = "matrspace.com/extension"
	KeyApproval   = "matrspace.com/approval"
	KeyReauth     = "matrspace.com/reauth"
	// KeyRequestID 只在候选 B（请求 ID 放进附加信息）的对照里使用。
	KeyRequestID = "matrspace.com/request-id"
	// KeyUser 只在回退档 (a2) 与 hub 回退 (h1) 下使用：被模拟的用户名是占位名，真实用户放在这里。
	KeyUser = "matrspace.com/user"
)

// Placeholder 是 (a2)/(h1)/(u2) 形态的固定占位用户名。
const Placeholder = "matr:proxy"

// Mode 是构造方式。
type Mode string

const (
	// Constrained 是主路径：真实用户名。规则用受限动词。
	Constrained Mode = "constrained"
	// A1 是回退档 (a1)：旧 impersonate，用户名不限名，构造与主路径相同。
	A1 Mode = "a1"
	// A2 是回退档 (a2) 与 hub 回退 (h1)：用户名为占位名，真实用户进附加信息与 Impersonate-Uid。
	A2 Mode = "a2"
)

// Options 是一次构造的上下文。
type Options struct {
	Mode Mode
	Path string // hub 或 member
	// Reauth 只在 hub 侧 console 通道、且断言带重新认证标记时为真。
	Reauth bool
}

// EscapeExtraKey 与 client-go 的 headerKeyEscape 相同：请求头名里不合法的字节与 % 做百分号编码。
// 带域名前缀的键里有 “/”，不编码就不是合法的请求头名（Go 的 HTTP 客户端直接拒绝发出）。
func EscapeExtraKey(key string) string {
	var b strings.Builder
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c == '%' || !legal(c) {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func legal(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$&'*+-.^_`|~", c) >= 0
}

// Extras 由断言算出附加信息。
func Extras(c *assertion.Claims, o Options) map[string][]string {
	e := map[string][]string{
		KeyChannel:    {c.Chan},
		KeyCredential: {c.Cred},
		KeyPath:       {o.Path},
	}
	if c.Scope != "" {
		e[KeyScope] = []string{c.Scope}
	}
	if c.MCP != nil {
		if c.MCP.Client != "" {
			e[KeyMCPClient] = []string{c.MCP.Client}
		}
		if c.MCP.Tool != "" {
			e[KeyMCPTool] = []string{c.MCP.Tool}
		}
	}
	if c.Ext != "" {
		e[KeyExtension] = []string{c.Ext}
	}
	if c.Apr != "" {
		e[KeyApproval] = []string{c.Apr}
	}
	if o.Reauth {
		e[KeyReauth] = []string{"true"}
	}
	if c.ReqIDInExtra {
		e[KeyRequestID] = []string{c.JTI}
	}
	if o.Mode == A2 {
		e[KeyUser] = []string{c.Sub}
	}
	return e
}

// Apply 删掉 h 里所有 impersonation 头，再按断言写入。
func Apply(h http.Header, c *assertion.Claims, o Options) {
	Strip(h)
	user := c.Sub
	if o.Mode == A2 {
		user = Placeholder
	}
	h.Set("Impersonate-User", user)
	if c.UID != "" {
		h.Set("Impersonate-Uid", c.UID)
	}
	for _, g := range c.Groups {
		h.Add("Impersonate-Group", g)
	}
	for k, vs := range Extras(c, o) {
		for _, v := range vs {
			h.Add("Impersonate-Extra-"+EscapeExtraKey(k), v)
		}
	}
}

// Strip 删掉全部 impersonation 头（RFC 0001 §5.1）。
func Strip(h http.Header) {
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "impersonate-") {
			delete(h, k)
		}
	}
}

// HasImpersonation 判断是否带了任何 impersonation 头。
func HasImpersonation(h http.Header) bool {
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "impersonate-") {
			return true
		}
	}
	return false
}
