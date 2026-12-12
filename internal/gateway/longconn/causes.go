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

package longconn

import (
	"context"
	"errors"
)

// Cause 是长连接被网关关闭的原因：登记上下文的取消原因（context.Cause）就是它。每个原因对应一个
// WebSocket 关闭码与关闭原因文本（长连接规格 §5），升级连接断开前在帧边界上补的关闭帧用它们。
//
// 只有本包定义的几个值；用 errors.Is 比较，用 CloseCodeOf 取关闭码。
type Cause struct {
	code  uint16
	text  string
	label string
}

// Error 返回原因文本，带包名前缀。
func (c *Cause) Error() string { return "longconn: " + c.text }

// CloseCode 返回 WebSocket 关闭码。
func (c *Cause) CloseCode() uint16 { return c.code }

// CloseText 返回关闭帧里的原因文本（UTF-8，不超过 123 字节，RFC 6455 §5.5）。
func (c *Cause) CloseText() string { return c.text }

// 关闭原因（长连接规格 W3 的表；RFC 0001 §6.9）。4000–4999 是 RFC 6455 §7.4.2 留给应用私用的关闭码；
// 1001（Going Away）是标准码。4003 一码三因：对客户端都是“凭据或权限已失效，需要重新认证”，原因文本
// 与指标的 reason 标签仍各不相同，便于排查。
var (
	// ErrMaxConnectionAge：最长寿命到（exec 等默认 4 小时，watch 与跟随的日志 60 分钟）。
	ErrMaxConnectionAge error = &Cause{code: 4001, text: "max connection age reached", label: "max_age"}
	// ErrIdleTimeout：tty 会话的客户端方向连续空闲（默认 15 分钟，决定 K-84）。
	ErrIdleTimeout error = &Cause{code: 4002, text: "idle timeout", label: "idle"}
	// ErrSessionRevoked：凭据被撤销——登出、强制下线、删除个人访问令牌（决定 K-11）。
	ErrSessionRevoked error = &Cause{code: 4003, text: "session revoked", label: "session_revoked"}
	// ErrUserDisabled：User 被禁用、删除，或 UID 变了（同名重建）。
	ErrUserDisabled error = &Cause{code: 4003, text: "user disabled", label: "user_disabled"}
	// ErrGroupsChanged：用户的组集合哈希变了（角色绑定变化，决定 K-11）。
	ErrGroupsChanged error = &Cause{code: 4003, text: "group membership changed", label: "groups_changed"}
	// ErrTunnelLost：到 agent 的隧道会话断开（隧道连接的读写返回 tunnel.ErrSessionLost，RFC 0002 §9.7）。
	ErrTunnelLost error = &Cause{code: 4004, text: "cluster disconnected", label: "tunnel_lost"}
	// ErrShutdown：网关进程退出。CloseAll 之后 Admit 也返回它（调用方按 503 处理）。
	ErrShutdown error = &Cause{code: 1001, text: "server shutting down", label: "shutdown"}
)

// ErrTooManyConnections 表示该集群的长连接已到上限（RFC 0002 §9.6）。它不是取消原因，只在 Admit 时
// 返回；调用方回 429 并带 Retry-After: 5。
var ErrTooManyConnections = errors.New("longconn: too many long connections for this cluster")

// CloseCodeOf 报告 err（可以是包了一层的）是否是本包的取消原因，是则返回关闭码与原因文本。
func CloseCodeOf(err error) (code uint16, text string, ok bool) {
	var c *Cause
	if !errors.As(err, &c) || c == nil {
		return 0, "", false
	}
	return c.code, c.text, true
}

// 指标与审计里的结束原因：不是本包的原因时，按上下文的状态归为这两类。
const (
	// reasonCompleted：连接在任何取消之前自己结束（客户端或后端正常关闭、响应体读完）。
	reasonCompleted = "completed"
	// reasonCanceled：上层上下文被取消（请求结束、客户端离开），不是本包的原因。
	reasonCanceled = "canceled"
)

// reasonOf 返回上下文结束原因的标签（低基数，用作指标的 reason 标签与审计的 closeReason）。
func reasonOf(ctx context.Context) string {
	if ctx.Err() == nil {
		return reasonCompleted
	}
	var c *Cause
	if errors.As(context.Cause(ctx), &c) && c != nil {
		return c.label
	}
	return reasonCanceled
}

// closeFrame 编码一个服务端到客户端的关闭帧（RFC 6455 §5.5.1）：FIN + opcode 0x8，不掩码，载荷是
// 两字节的关闭码（网络字节序）加原因文本。原因文本由本包定义，都不超过 123 字节。
func closeFrame(code uint16, text string) []byte {
	b := make([]byte, 0, 4+len(text))
	b = append(b, 0x88, byte(2+len(text)), byte(code>>8), byte(code))
	return append(b, text...)
}
