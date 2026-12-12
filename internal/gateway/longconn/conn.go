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
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"matrspace.com/matrspace/internal/requestinfo"
	"matrspace.com/matrspace/internal/tunnel"
)

const (
	// closeFrameTimeout 是补关闭帧的写截止：客户端不读时不能让关闭卡住。
	closeFrameTimeout = time.Second
	// maxIdleTick、minIdleTick 是空闲检查的间隔上下限：间隔取 IdleTimeout/4，夹在两者之间。
	maxIdleTick = 30 * time.Second
	minIdleTick = 10 * time.Millisecond
)

// WrapResponseWriter 包住升级请求（exec、attach、端口转发）的 ResponseWriter，交给 httputil.ReverseProxy。
// ctx 必须是 Admit 返回的登记上下文（也是出站请求的上下文）；不是时原样返回 w。
//
// 返回的 ResponseWriter 实现 Header、Write、WriteHeader、Flush、Hijack 与 Unwrap。后端返回 101 时
// ReverseProxy 劫持客户端连接，拿到的是包装过的连接（clientConn）：
//
//   - 读（客户端到后端）：WebSocket 时喂给客户端方向的帧扫描器，读到数据帧的载荷才算活动（ping、pong、
//     关闭帧不算，kubectl 每 5 秒一个 ping 的心跳因此不会让会话永不空闲；决定 K-84）；SPDY、其他协议或
//     扫描器损坏时任何字节都算活动。服务端在劫持前已读进缓冲的客户端字节先交出去（ReverseProxy 只读连接、
//     不读劫持返回的缓冲，否则这些字节会丢）。
//   - 写（后端到客户端）：持锁写，写出的字节喂给服务端方向的帧扫描器，只用来知道是否停在帧边界、后端是否
//     已发过关闭帧。
//   - 关闭：登记上下文的取消原因是本包的原因、协议是 WebSocket、101 的响应头已写出、服务端方向停在帧
//     边界、后端没发过关闭帧时，先在 1 秒写截止内补一个关闭帧（4001–4004、1001），再关下层连接。其余
//     情形直接关（补在帧中间或关闭帧之后会破坏 WebSocket 流，RFC 6455 §5.5.1）。
//   - 空闲：Entry.IdleTimeout > 0 时从劫持起计时，客户端方向连续 IdleTimeout 没有活动即以 ErrIdleTimeout
//     取消登记上下文；ReverseProxy 随之关后端连接、关客户端连接，关闭时补 4002。
//
// 劫持返回的 bufio.ReadWriter：读的一侧经包装的连接；写的一侧只用来写 101 的响应头（ReverseProxy 就是
// 这样用的），它直接写下层连接、不经帧扫描器。帧必须经连接本身写。
func WrapResponseWriter(ctx context.Context, w http.ResponseWriter, proto requestinfo.Protocol) http.ResponseWriter {
	e, ok := ctx.Value(entryKey{}).(*Entry)
	if !ok || e == nil || e.st == nil {
		return w
	}
	return &responseWriter{ResponseWriter: w, ctx: ctx, st: e.st, idle: e.IdleTimeout, ws: proto == requestinfo.WebSocket}
}

type responseWriter struct {
	http.ResponseWriter
	ctx  context.Context
	st   *connState
	idle time.Duration
	ws   bool
}

// Flush 把缓冲的响应写给客户端（ReverseProxy 的 FlushInterval）。
func (w *responseWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack 劫持下层连接并包成 clientConn，从此开始空闲计时。
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	c := &clientConn{Conn: conn, ctx: w.ctx, st: w.st, ws: w.ws, idle: w.idle, done: make(chan struct{})}
	if brw != nil && brw.Reader != nil {
		if n := brw.Reader.Buffered(); n > 0 {
			p, _ := brw.Reader.Peek(n)
			c.pending = bytes.Clone(p)
			_, _ = brw.Reader.Discard(n)
		}
	}
	c.startIdle()
	return c, bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(headWriter{c})), nil
}

// Unwrap 让 http.ResponseController 找到下层的其余能力（写截止等）。
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// clientConn 是劫持后的客户端连接。只嵌入 net.Conn 接口：不能暴露下层具体类型的 ReadFrom、WriteTo，
// 否则 io.Copy 会绕过这里的 Read、Write。
type clientConn struct {
	net.Conn
	ctx  context.Context
	st   *connState
	ws   bool
	idle time.Duration
	done chan struct{}

	rmu     sync.Mutex
	pending []byte       // 劫持前已缓冲的客户端字节
	in      frameScanner // 客户端到服务端（掩码帧）

	wmu         sync.Mutex
	out         frameScanner // 服务端到客户端（不掩码）
	headSent    bool         // 101 的响应头已写出
	writeClosed bool

	last      atomic.Int64 // 最后一次客户端方向活动的时间（st.now 的 UnixNano）
	closeOnce sync.Once
	closeErr  error
}

func (c *clientConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	var n int
	var err error
	if len(c.pending) > 0 {
		n = copy(p, c.pending)
		c.pending = c.pending[n:]
	} else {
		n, err = c.Conn.Read(p)
	}
	if n > 0 {
		c.st.bytesIn.Add(int64(n))
		active := true
		if c.ws && !c.in.Broken() {
			active = c.in.Feed(p[:n]) > 0 || c.in.Broken()
		}
		if active {
			c.touch()
		}
	}
	return n, err
}

func (c *clientConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.writeClosed {
		return 0, net.ErrClosed
	}
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.st.bytesOut.Add(int64(n))
		if c.ws {
			c.out.Feed(p[:n])
		}
	}
	return n, err
}

// writeHead 写 101 的响应头：直接写下层，不喂帧扫描器。
func (c *clientConn) writeHead(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.writeClosed {
		return 0, net.ErrClosed
	}
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.headSent = true
	}
	return n, err
}

// CloseWrite 委托给下层（ReverseProxy 在后端 EOF 时调用，把半关闭传给客户端）。之后不再写，也不补关闭帧。
// 下层不支持半关闭时返回 errors.ErrUnsupported，ReverseProxy 随即结束、整条关闭——与下层连接本身
// 不实现 CloseWrite 时 ReverseProxy 的做法相同。
func (c *clientConn) CloseWrite() error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.writeClosed = true
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return errors.ErrUnsupported
}

// Close 视情况补一个关闭帧，再关下层连接。可以调多次。
func (c *clientConn) Close() error {
	c.closeOnce.Do(func() {
		close(c.done)
		// 先设写截止再取写锁：正卡在 Write 里的协程（客户端不读）因此返回、放开写锁。那次写只写了一部分，
		// 服务端方向就不在帧边界上，下面不会补关闭帧。
		_ = c.Conn.SetWriteDeadline(time.Now().Add(closeFrameTimeout))
		c.wmu.Lock()
		if code, text, ok := c.injectable(); ok {
			_ = c.Conn.SetWriteDeadline(time.Now().Add(closeFrameTimeout))
			n, _ := c.Conn.Write(closeFrame(code, text))
			c.st.bytesOut.Add(int64(n))
		}
		c.writeClosed = true
		c.wmu.Unlock()
		c.closeErr = c.Conn.Close()
	})
	return c.closeErr
}

// injectable 报告关闭前要不要补关闭帧、补哪个。调用方持写锁。
func (c *clientConn) injectable() (uint16, string, bool) {
	if !c.ws || !c.headSent || c.writeClosed || !c.out.AtBoundary() || c.out.CloseSeen() {
		return 0, "", false
	}
	return CloseCodeOf(context.Cause(c.ctx))
}

func (c *clientConn) touch() { c.last.Store(c.st.now().UnixNano()) }

// startIdle 在 idle > 0 时起空闲检查：每 idle/4（夹在 [10ms, 30s]）看一次，客户端方向连续 idle 没有
// 活动即以 ErrIdleTimeout 取消登记上下文。连接关闭或上下文结束时停止。
func (c *clientConn) startIdle() {
	if c.idle <= 0 {
		return
	}
	c.touch()
	interval := min(max(c.idle/4, minIdleTick), maxIdleTick)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-c.done:
				return
			case <-c.ctx.Done():
				return
			case <-t.C:
				if c.st.now().Sub(time.Unix(0, c.last.Load())) >= c.idle {
					c.st.fire(ErrIdleTimeout)
					return
				}
			}
		}
	}()
}

// headWriter 是劫持返回的 bufio.Writer 的下层：写 101 的响应头。
type headWriter struct{ c *clientConn }

func (h headWriter) Write(p []byte) (int, error) { return h.c.writeHead(p) }

var _ io.Writer = headWriter{}

// TunnelConn 包住经隧道拨到 agent 的连接，供升级传输层的 DialContext 用（长连接规格 W4 第 9 步）：读写
// 返回 tunnel.ErrSessionLost 时，先以 ErrTunnelLost 取消 ctx 里登记的连接，再把错误原样返回。这样
// ReverseProxy 随后关客户端连接时，关闭帧带的是 4004（集群断开），而不是别的原因。
//
// ctx 是拨号的上下文：http.Transport 拨号时用的上下文保留出站请求上下文的值（它只去掉取消），升级请求的
// 出站上下文就是登记上下文，所以 EntryFrom 在这里取得到。ctx 里没有登记项时原样返回 c。
func TunnelConn(ctx context.Context, c net.Conn) net.Conn {
	e, ok := ctx.Value(entryKey{}).(*Entry)
	if !ok || e == nil || e.st == nil {
		return c
	}
	return &tunnelConn{Conn: c, st: e.st}
}

type tunnelConn struct {
	net.Conn
	st *connState
}

func (c *tunnelConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.check(err)
	return n, err
}

func (c *tunnelConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.check(err)
	return n, err
}

func (c *tunnelConn) check(err error) {
	if err != nil && errors.Is(err, tunnel.ErrSessionLost) {
		c.st.fire(ErrTunnelLost)
	}
}
