package rdtunnel

// 包装层对 remotedialer v0.6.2 第三处竞争（wsconn.go 的 ping、pong 处理函数在读协程里调
// websocket.Conn.SetWriteDeadline，不持 wsWrapper 的锁）的规避。复核意见 r03-1 指出的做法：
//
//   - 不用库的 Server.ServeHTTP 与 ConnectToProxy*：两端自己建 *websocket.Conn（网关用 Upgrader，
//     agent 用 Dialer），用导出的 remotedialer.NewClientSessionWithDialer 包成会话。
//   - 在 Serve 之前用 installHandlers 换掉库在 newWSConn 里装的两个处理函数。新的处理函数只调
//     SetReadDeadline（读方法，处理函数本来就在读协程里）与 WriteControl（gorilla 的文档写明它可以与
//     其他所有方法并发调用），全程不碰 gorilla 的 writeDeadline 字段。
//   - 库的处理函数顺带推后 gorilla 的写超时（最后一次 ping/pong 之后 60 秒）。换掉之后改由
//     writeTimeoutConn 在网络连接一层给每次写一个超时：gorilla 每次写之前都会以它的 writeDeadline
//     （从此一直是零值）调底层连接的 SetWriteDeadline，零值在这里换成“现在加写超时”。
//     写超时或写错误时关闭连接，让会话尽快结束、agent 重连。

import (
	"errors"
	"net"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"
)

// writeTimeout 是隧道连接上每次写的超时，默认取库的 PingWaitDuration（60 秒），与库原来的写超时同量级。
var writeTimeout atomic.Int64

func init() { writeTimeout.Store(int64(remotedialer.PingWaitDuration)) }

// WriteTimeout 返回当前的写超时。
func WriteTimeout() time.Duration { return time.Duration(writeTimeout.Load()) }

// SetWriteTimeout 改写写超时（测试用）。
func SetWriteTimeout(d time.Duration) { writeTimeout.Store(int64(d)) }

// libraryHandlers 为 true 时保留库的处理函数（只用于对照：证明回归用例能抓到这处竞争）。
var libraryHandlers = false

// installHandlers 换掉 ws 上库装的 ping、pong 处理函数。必须在 Session.Serve 开始读之前调用
// （SetPingHandler、SetPongHandler 是读方法）。
func installHandlers(ws *websocket.Conn) {
	if libraryHandlers {
		return
	}
	ws.SetPingHandler(func(string) error {
		// 不经 wsWrapper 的锁：WriteControl 自带按截止时间获取 gorilla 写锁的逻辑。
		if err := ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(remotedialer.PingWaitDuration)); err != nil {
			return err
		}
		return ws.SetReadDeadline(time.Now().Add(remotedialer.PingWaitDuration))
	})
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(remotedialer.PingWaitDuration))
	})
}

// writeTimeoutConn 见文件注释。on 为 false 时原样转发（公共端口上的其他 HTTP 连接不受影响）。
type writeTimeoutConn struct {
	net.Conn
	on atomic.Bool
}

func (c *writeTimeoutConn) SetWriteDeadline(t time.Time) error {
	if t.IsZero() && c.on.Load() {
		t = time.Now().Add(WriteTimeout())
	}
	return c.Conn.SetWriteDeadline(t)
}

func (c *writeTimeoutConn) SetDeadline(t time.Time) error {
	if t.IsZero() && c.on.Load() {
		if err := c.Conn.SetReadDeadline(t); err != nil {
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
			writeTimeouts.Add(1)
		}
		_ = c.Conn.Close() // gorilla 把写错误当作致命错误；关掉连接让读协程也返回
	}
	return n, err
}

var writeTimeouts atomic.Int64

// WriteTimeouts 返回进程内隧道连接上发生的写超时次数。
func WriteTimeouts() int64 { return writeTimeouts.Load() }

// newWriteTimeoutConn 返回已开启写超时的连接（agent 一侧、peer 链路的拨号方）。
func newWriteTimeoutConn(c net.Conn) net.Conn {
	w := &writeTimeoutConn{Conn: c}
	w.on.Store(true)
	return w
}

// WrapListener 让监听返回 writeTimeoutConn（默认不开启）。隧道处理器在升级前对本连接调用
// enableWriteTimeout。
func WrapListener(ln net.Listener) net.Listener { return &wtListener{ln} }

type wtListener struct{ net.Listener }

func (l *wtListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &writeTimeoutConn{Conn: c}, nil
}

// enableWriteTimeout 从 ConnContext 放进上下文的连接（通常是 *tls.Conn）向下找到 writeTimeoutConn
// 并开启写超时。找不到时返回 false（监听没有经过 WrapListener）。
func enableWriteTimeout(c net.Conn) bool {
	for c != nil {
		switch x := c.(type) {
		case *writeTimeoutConn:
			x.on.Store(true)
			return true
		case interface{ NetConn() net.Conn }:
			c = x.NetConn()
		default:
			return false
		}
	}
	return false
}
