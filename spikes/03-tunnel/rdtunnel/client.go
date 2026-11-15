package rdtunnel

import (
	"context"
	"crypto/tls"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/inner"
)

// Connector 是 agent 一侧（实现 tunnel.Connector）。
//
// 第二版不用 ConnectToProxyWithDialer：自己拨 WebSocket（底层连接带写超时，见 wsconn.go），用
// NewClientSessionWithDialer 包成会话，换掉 ping、pong 处理函数，再在同一个协程里依次 Serve、Close。
// 上游 #269（Session.pingCancel 在 startPings 与 Close 之间的竞争）只在 ConnectToProxy* 经
// ctx.Done() 返回、Serve 协程还在运行时出现；这里 Close 总在 Serve 返回之后，窗口不存在。
// 要断开时关闭底层 TCP 连接，让 Serve 返回。回归用例见 race_test.go。
type Connector struct {
	ID        string
	URL       string      // wss://<入口>/agent/v1/tunnel
	OuterTLS  *tls.Config // agent 证书 + 入口信任锚
	InnerTLS  *tls.Config // agent 证书作服务端证书，只接受 matr:gateway
	MinDelay  time.Duration
	MaxDelay  time.Duration
	ResetHeld time.Duration

	Connects    atomic.Int64
	Failures    atomic.Int64
	connected   atomic.Bool
	connectedAt atomic.Int64

	// testLocalDial 只用于测试：替换放行伪地址之后的本地拨号。
	testLocalDial func(ctx context.Context, network, address string) (net.Conn, error)

	mu  sync.Mutex
	cur net.Conn
}

var _ tunnel.Connector = (*Connector)(nil)

// Connected 报告当前是否有会话。
func (c *Connector) Connected() bool { return c.connected.Load() }

// Disconnect 关闭当前会话的底层连接（故障注入：模拟网络断开）。
func (c *Connector) Disconnect() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur == nil {
		return false
	}
	_ = c.cur.Close()
	return true
}

func (c *Connector) setCur(n net.Conn) {
	c.mu.Lock()
	c.cur = n
	c.mu.Unlock()
}

// Serve 实现 tunnel.Connector。
func (c *Connector) Serve(ctx context.Context, h http.Handler) error {
	if c.MinDelay == 0 {
		c.MinDelay = time.Second
	}
	if c.MaxDelay == 0 {
		c.MaxDelay = 60 * time.Second
	}
	if c.ResetHeld == 0 {
		c.ResetHeld = 30 * time.Second
	}
	ln := inner.NewPipeListener()
	srv := inner.NewServer(h, false)
	srv.TLSConfig = c.InnerTLS
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	defer func() { _ = srv.Close(); _ = ln.Close() }()
	plainLn := inner.NewPipeListener()
	plainSrv := inner.NewServer(h, true)
	go func() { _ = plainSrv.Serve(plainLn) }()
	defer func() { _ = plainSrv.Close(); _ = plainLn.Close() }()

	// 本地拨号：不监听网络端口，返回进程内的连接；只放行固定伪地址。
	localDialer := func(dctx context.Context, network, address string) (net.Conn, error) {
		target := ln
		switch {
		case network == "tcp" && address == PseudoAddr:
		case network == "tcp" && address == PseudoAddrPlain:
			target = plainLn
		default:
			return nil, fmt.Errorf("refused %s %s", network, address)
		}
		if c.testLocalDial != nil {
			return c.testLocalDial(dctx, network, address)
		}
		a, b := net.Pipe()
		if err := target.Push(dctx, b); err != nil {
			_ = a.Close()
			_ = b.Close()
			return nil, err
		}
		return a, nil
	}
	authorize := func(proto, address string) bool {
		return proto == "tcp" && (address == PseudoAddr || address == PseudoAddrPlain)
	}

	// ctx 取消时关闭底层连接，让 Serve 返回。
	stop := context.AfterFunc(ctx, func() { c.Disconnect() })
	defer stop()

	attempt := 0
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dialer := &websocket.Dialer{
			TLSClientConfig:  c.OuterTLS,
			HandshakeTimeout: 10 * time.Second,
			NetDialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
				n, err := (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 5 * time.Second}).DialContext(dctx, network, addr)
				if err != nil {
					return nil, err
				}
				c.setCur(n)
				// ctx 在拨号期间被取消时，AfterFunc 看到的 cur 还是 nil、什么也没关；这里补关。
				if ctx.Err() != nil {
					_ = n.Close()
					return nil, ctx.Err()
				}
				return newWriteTimeoutConn(n), nil
			},
		}
		c.connectedAt.Store(0)
		ws, _, err := dialer.DialContext(ctx, c.URL, nil)
		if err == nil {
			sess := remotedialer.NewClientSessionWithDialer(authorize, ws, localDialer)
			installHandlers(ws)
			c.connectedAt.Store(time.Now().UnixNano())
			c.Connects.Add(1)
			c.connected.Store(true)
			_ = serveSession(ctx, sess, ws)
		}
		c.connected.Store(false)
		c.setCur(nil)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.Failures.Add(1)
		held := time.Duration(0)
		if ns := c.connectedAt.Load(); ns != 0 {
			held = time.Since(time.Unix(0, ns))
		}
		if held >= c.ResetHeld {
			attempt = 0
		}
		d := c.MinDelay << attempt
		if d > c.MaxDelay || d <= 0 {
			d = c.MaxDelay
		} else {
			attempt++
		}
		d = time.Duration(float64(d) * (0.5 + rand.Float64()*0.5))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
}
