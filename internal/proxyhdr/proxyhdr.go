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

// Package proxyhdr 按白名单构造代理的出站请求头（RFC 0001 §5.1 第 3 点、附录 A 第 14 条；决定 K-8）：
// 从空白开始，只抄白名单里的入站请求头，而不是复制入站头再删几项——复制再删的做法会把 Origin、
// Sec-WebSocket-Extensions、X-Forwarded-* 与任意自定义头透传到 apiserver。
//
// 用处：/apis 的 hub 代理、MCP 的 hub 传输层、集群代理、agent 的 impersonation 代理与 M1 的机器 hub
// 代理都用 Outbound。用法是在 httputil.ReverseProxy 的 Rewrite 里整体替换出站头：
//
//	pr.Out.Header = proxyhdr.Outbound(pr.In.Header, cls.Protocol)
//
// ReverseProxy 在调 Rewrite 之前已删逐跳头、补回升级用的 Connection 与 Upgrade、删 X-Forwarded-*；
// 整体替换之后升级头由 Outbound 重新写。
//
// 身份类请求头与断言头不在这里写：前者只在 hub 代理与 agent 的 impersonation 包写，后者只在集群代理
// 写。本包是网关与 agent 共用的（.golangci.yml 的 depguard），不引用任何一侧的包。
package proxyhdr

import (
	"net/http"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/requestinfo"
)

// 白名单。只读：Outbound 与“出站头集合等于白名单”的测试（RFC 0001 §5.1）都以它们为准。
var (
	// Common 对所有请求转发。Content-Type 必须原样转发：它是断言请求绑定 rth 的一项（RFC 0001 §6.6）。
	Common = []string{"Accept", "Accept-Encoding", "Content-Type", "User-Agent"}
	// WebSocket 只对 WebSocket 升级转发。不转发 Sec-WebSocket-Extensions：不协商压缩，帧扫描器只看
	// 帧头，但不压缩便于排错。Sec-WebSocket-Protocol 去掉携带令牌的子协议（见 BearerProtocolPrefix）。
	WebSocket = []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol"}
	// SPDY 只对 SPDY 升级转发；可重复，全部值照抄。
	SPDY = []string{"X-Stream-Protocol-Version"}
)

// BearerProtocolPrefix 开头的 WebSocket 子协议是持有者令牌：kube-apiserver 的认证链里与 Authorization
// 并列有 k8s.io/apiserver 的 request/websocket 认证器，从子协议里取 base64url 编码的令牌。代理自己的
// 凭据（hub 与 agent 的 impersonation 令牌）一旦失效（轮换、过期），apiserver 就会落到客户端放进子协议
// 的令牌上，客户端的凭据因此到达 hub 与成员集群的认证器（包括成员集群管理员配的 webhook 令牌认证），
// 还能顶替代理的身份。RFC 0001 §5.1 第 3 点按白名单构造请求头，正是为了不转发任何客户端凭据，所以
// Outbound 逐项去掉这类子协议。前缀不区分大小写地比较（apiserver 区分大小写，这里多去几项无害）。
const BearerProtocolPrefix = "base64url.bearer.authorization.k8s.io."

// Outbound 从空白开始构造出站请求头：抄 Common；upgrade 为 WebSocket 或 SPDY 时另抄该协议的白名单，
// 并写 Connection: Upgrade 与 Upgrade（入站的值与 upgrade 不区分大小写相同时保留原值，否则写
// upgrade）。upgrade 为空或不认识时不写任何升级头。每个头的全部值照抄，只有 Sec-WebSocket-Protocol
// 例外：含令牌子协议的那一行按逗号拆开、去掉这些项后重写（没有剩下的就不写这一行），其余行照抄。
// 入站请求头不被修改。
//
// 不转发（不在白名单里的都不转发，这里列出常见的）：Cookie、Authorization、Origin、Referer、
// X-CSRF-Token、Sec-WebSocket-Extensions、Sec-WebSocket-Protocol 里以 BearerProtocolPrefix 开头的项、
// Forwarded 与 X-Forwarded-*（网关自己写）、Te、Trailer、Proxy-*、Matr-*、Audit-ID、身份类请求头。
func Outbound(in http.Header, upgrade requestinfo.Protocol) http.Header {
	out := make(http.Header, len(Common)+len(WebSocket)+2)
	copyHeaders(out, in, Common)
	switch upgrade {
	case requestinfo.WebSocket:
		copyHeaders(out, in, WebSocket)
		dropBearerProtocols(out)
	case requestinfo.SPDY:
		copyHeaders(out, in, SPDY)
	default:
		return out
	}
	out.Set("Connection", "Upgrade")
	if v := in.Get("Upgrade"); strings.EqualFold(v, string(upgrade)) {
		out.Set("Upgrade", v)
	} else {
		out.Set("Upgrade", string(upgrade))
	}
	return out
}

// ForwardedFor 只给 agent 用：把网关写的 X-Forwarded-For 原样抄到出站头（agent 端点只经隧道可达，
// 且请求已过断言校验）。入站没有时出站也没有。网关自己按 RemoteAddr 写，不采信入站的值。
func ForwardedFor(in, out http.Header) {
	const key = "X-Forwarded-For"
	if v := in.Values(key); len(v) > 0 {
		out[key] = slices.Clone(v)
		return
	}
	out.Del(key)
}

// dropBearerProtocols 在 out（已是入站值的副本）里去掉以 BearerProtocolPrefix 开头的子协议。一行里有
// 这样的项时拆开重写，剩下的项以“, ”连接；没有时整行照抄，不改写正常客户端的请求头。
func dropBearerProtocols(out http.Header) {
	const key = "Sec-Websocket-Protocol"
	lines := out[key]
	if len(lines) == 0 {
		return
	}
	kept := lines[:0]
	for _, line := range lines {
		var rest []string
		dropped := false
		for p := range strings.SplitSeq(line, ",") {
			p = strings.TrimSpace(p)
			if isBearerProtocol(p) {
				dropped = true
				continue
			}
			if p != "" {
				rest = append(rest, p)
			}
		}
		switch {
		case !dropped:
			kept = append(kept, line)
		case len(rest) > 0:
			kept = append(kept, strings.Join(rest, ", "))
		}
	}
	if len(kept) == 0 {
		delete(out, key)
		return
	}
	out[key] = kept
}

func isBearerProtocol(p string) bool {
	return len(p) >= len(BearerProtocolPrefix) && strings.EqualFold(p[:len(BearerProtocolPrefix)], BearerProtocolPrefix)
}

func copyHeaders(out, in http.Header, names []string) {
	for _, name := range names {
		if v := in.Values(name); len(v) > 0 {
			out[http.CanonicalHeaderKey(name)] = slices.Clone(v)
		}
	}
}
