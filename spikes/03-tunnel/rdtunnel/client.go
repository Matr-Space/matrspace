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
// 包装层对上游 issue #269（Session.pingCancel 在 startPings 与 Close 之间的数据竞争）的规避：
// 传给 ConnectToProxyWithDialer 的上下文在连接期间从不取消。要断开时关闭底层 TCP 连接，
// 让 Serve 先返回、经结果通道排序，再执行延迟的 Close。见 race_test.go 的回归用例。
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

	// ctx 取消时关闭底层连接，而不是取消传给 remotedialer 的上下文（见类型注释）。
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			c.Disconnect()
		case <-stop:
		}
	}()
	defer close(stop)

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
				// ctx 在拨号期间被取消时，上面的监视协程看到的 cur 还是 nil、什么也没关；这里补关，
				// 否则会话建立后没有人关闭它，Serve 不返回。
				if ctx.Err() != nil {
					_ = n.Close()
					return nil, ctx.Err()
				}
				return n, nil
			},
		}
		c.connectedAt.Store(0)
		onConnect := func(context.Context, *remotedialer.Session) error {
			c.connectedAt.Store(time.Now().UnixNano())
			c.connected.Store(true)
			c.Connects.Add(1)
			return nil
		}
		// 拨号由 NetDialContext 的超时与 HandshakeTimeout 约束。传入的上下文同时用于服务会话，
		// 所以用不会被取消的 Background（见类型注释）。
		_ = remotedialer.ConnectToProxyWithDialer(context.Background(), c.URL, nil, authorize, dialer, localDialer, onConnect)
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
