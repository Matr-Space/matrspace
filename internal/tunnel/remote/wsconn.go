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

package remote

// 包装层对 remotedialer v0.6.2 第三处竞争（wsconn.go 的 ping、pong 处理函数在读协程里调
// websocket.Conn.SetWriteDeadline，不持 wsWrapper 的锁）的规避（验证 3 第二版，复核意见 r03-1）：
//
//   - 不用库的 Server.ServeHTTP 与 ConnectToProxy*：两端自己建 *websocket.Conn（网关用 Upgrader，
//     agent 用 Dialer），用导出的 remotedialer.NewClientSessionWithDialer 包成会话。
//   - 在 Serve 之前用 installHandlers 换掉库在 newWSConn 里装的两个处理函数。新的处理函数只调
//     SetReadDeadline（读方法，处理函数本来就在读协程里）与 WriteControl（gorilla 的文档写明它可以与
//     其他所有方法并发调用），全程不碰 gorilla 的 writeDeadline 字段。
//   - 库的处理函数顺带推后 gorilla 的写超时（最后一次 ping/pong 之后 60 秒）。换掉之后改由
//     writeTimeoutConn 在网络连接一层给每次写一个超时：gorilla 每次写之前都会以它的 writeDeadline
//     （从此一直是零值）调底层连接的 SetWriteDeadline，零值在这里换成“现在加写超时”。
//     写超时或写错误时关闭连接，让会话尽快结束、agent 重连（RFC 0002 §9.7）。

import (
	"errors"
	"net"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"
)

// maxTunnelMessage 是隧道 WebSocket（agent 会话两端、peer 链路两端）上单条消息的上限（gorilla 的
// SetReadLimit；默认为 0，即不限）。remotedialer 把一条消息整条读进内存：SyncConnections 用 io.ReadAll 读消息体、
// 不需要打开的流，Data 整条拷进流的接收缓冲。没有上限时，持有有效证书的 agent（比如失陷的成员集群，RFC 0002
// §7.4）一帧就能让网关分配任意多的内存。合法的消息都远小于它：Data 每条至多 maxWriteChunk（本包的 trackedConn
// 切分；库的 pipe 用 io.Copy 的 32 KiB 缓冲）加几十字节的头，Connect、Error、AddClient 的内容库已截断，
// SyncConnections 每条活着的流约 10 字节。超过上限时 gorilla 发 1009 关闭帧、读出错，会话随之结束。
const maxTunnelMessage = 1 << 20

// maxWriteChunk 是 trackedConn 一次交给库的最大字节数：库把一次 Write 整个做成一条 Data 消息，调用方一次写
// 几 MiB 时不能让消息越过对端的 maxTunnelMessage。
const maxWriteChunk = 32 << 10

// DefaultWriteTimeout 是隧道连接上每次写的超时：取库的 PingWaitDuration（60 秒），与库原来的写超时同量级
// （RFC 0002 §9.7）。
const DefaultWriteTimeout = remotedialer.PingWaitDuration

// writeTimeout 是当前的写超时。只有测试改它（缩短“网络冻结”用例的时长）。
var writeTimeout atomic.Int64

func init() { writeTimeout.Store(int64(DefaultWriteTimeout)) }

func currentWriteTimeout() time.Duration { return time.Duration(writeTimeout.Load()) }

// keepLibraryHandlers 为 true 时保留库的 ping、pong 处理函数。只用于对照实验：证明 pingpong 回归用例
// 抓得到这处竞争（测试里设 MATR_TUNNEL_LIBRARY_HANDLERS=1）。产品代码从不设它。
var keepLibraryHandlers = false

// installHandlers 换掉 ws 上库装的 ping、pong 处理函数，beat 在每次收到 ping 或 pong 时调用（会话的心跳，
// 判定旧会话是否已死，RFC 0002 §9.3）。必须在 Session.Serve 开始读之前调用（SetPingHandler、
// SetPongHandler 是读方法）。
func installHandlers(ws *websocket.Conn, beat func()) {
	if keepLibraryHandlers {
		return
	}
	ws.SetPingHandler(func(string) error {
		if beat != nil {
			beat()
		}
		// 不经 wsWrapper 的锁：WriteControl 自带按截止时间获取 gorilla 写锁的逻辑。
		if err := ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(remotedialer.PingWaitDuration)); err != nil {
			return err
		}
		return ws.SetReadDeadline(time.Now().Add(remotedialer.PingWaitDuration))
	})
	ws.SetPongHandler(func(string) error {
		if beat != nil {
			beat()
		}
		return ws.SetReadDeadline(time.Now().Add(remotedialer.PingWaitDuration))
	})
}

// writeTimeoutConn 见文件注释。on 为 false 时原样转发：公共端口上的其他 HTTP 连接不受影响。
type writeTimeoutConn struct {
	net.Conn
	on        atomic.Bool
	onTimeout atomic.Pointer[func()]
}

func (c *writeTimeoutConn) SetWriteDeadline(t time.Time) error {
	if t.IsZero() && c.on.Load() {
		t = time.Now().Add(currentWriteTimeout())
	}
	return c.Conn.SetWriteDeadline(t)
}

func (c *writeTimeoutConn) SetDeadline(t time.Time) error {
	if t.IsZero() && c.on.Load() {
		if err := c.SetReadDeadline(t); err != nil {
			return err
		}
		return c.SetWriteDeadline(t)
	}
	return c.Conn.SetDeadline(t)
}

func (c *writeTimeoutConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if err != nil && c.on.Load() {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			if f := c.onTimeout.Load(); f != nil {
				(*f)()
			}
		}
		_ = c.Close() // gorilla 把写错误当作致命错误；关掉连接让读协程也返回
	}
	return n, err
}

// NetConn 返回下层连接，供 enableWriteTimeout 之类沿链向下找。
func (c *writeTimeoutConn) NetConn() net.Conn { return c.Conn }

func (c *writeTimeoutConn) enable(onTimeout func()) {
	if onTimeout != nil {
		c.onTimeout.Store(&onTimeout)
	}
	c.on.Store(true)
}

// newWriteTimeoutConn 返回已开启写超时的连接（agent 一侧、peer 链路的拨号方）。
func newWriteTimeoutConn(c net.Conn, onTimeout func()) net.Conn {
	w := &writeTimeoutConn{Conn: c}
	w.enable(onTimeout)
	return w
}

// WrapListener 让监听返回 writeTimeoutConn（默认不开启）。网关的公共监听与 peer 监听都要包这一层（多集群
// 规格 MC-06）：隧道处理器在升级之后对本连接开启写超时，同一监听上的其他请求不受影响。
func WrapListener(ln net.Listener) net.Listener { return &wtListener{ln} }

type wtListener struct{ net.Listener }

func (l *wtListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &writeTimeoutConn{Conn: c}, nil
}

// enableWriteTimeout 从升级后的连接（通常是 *tls.Conn）沿 NetConn 向下找到 writeTimeoutConn 并开启写超时。
// 找不到时返回 false（监听没有经过 WrapListener）。
func enableWriteTimeout(c net.Conn, onTimeout func()) bool {
	for c != nil {
		switch x := c.(type) {
		case *writeTimeoutConn:
			x.enable(onTimeout)
			return true
		case interface{ NetConn() net.Conn }:
			c = x.NetConn()
		default:
			return false
		}
	}
	return false
}
