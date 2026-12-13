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

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rancher/remotedialer"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/inner"
)

// 重连退避（RFC 0002 §9.7）：1 秒起、上限 60 秒、抖动 50%；连接保持 30 秒以上后退避归零。
const (
	DefaultMinBackoff = time.Second
	DefaultMaxBackoff = 60 * time.Second
	DefaultResetAfter = 30 * time.Second

	connectorHandshakeTimeout = 10 * time.Second
	connectorDialTimeout      = 5 * time.Second
	connectorTCPKeepAlive     = 5 * time.Second
)

// ErrAlreadyServing 表示连接器已有一个 Serve 在运行：一个 agent 只有一个会话。
var ErrAlreadyServing = errors.New("tunnel: connector is already serving")

// ConnectorOptions 是 agent 一侧隧道的参数。
type ConnectorOptions struct {
	// URL 是 wss://<hub 入口>/agent/v1/tunnel。必填。
	URL string
	// TLS 是外层 TLS（agent 的 hubclient 给出：钉住的入口锚、GetClientCertificate 取当前 agent 证书、
	// Time 为 hub 时钟，多集群规格 MC-10）。必填。每次连接都克隆，并把 ALPN 改成只有 http/1.1：WebSocket
	// 升级只能走 HTTP/1.1，而网关的监听同时通告 h2。
	TLS *tls.Config
	// InnerTLS 是内层 TLS 的服务端配置（inner.ServerConfig）。必填，且要有证书来源（Certificates、
	// GetCertificate 或 GetConfigForClient）：没有时内层服务起不来，网关的每次拨号都要等到库的 1 分钟截止。
	InnerTLS *tls.Config
	// Proxy 是连到 hub 用的 HTTP 代理；为空时直连。
	Proxy func(*http.Request) (*url.URL, error)
	// MinBackoff、MaxBackoff、ResetAfter 为 0 时取 1 秒、60 秒、30 秒。
	MinBackoff time.Duration
	MaxBackoff time.Duration
	ResetAfter time.Duration
	// OnError 在每次连接失败或会话断开时调用（ctx 取消引起的除外），可以为空。连接被网关拒绝时 err 是
	// *HandshakeError。
	OnError func(error)
	// Clock 是 hub 时钟（agent 的 hubclient 给出，多集群规格 MC-10），用于 ConnectedSince 与 OnConnect 的
	// 时间：ClusterReport.status.tunnel.connectedSince 要与 hub 一侧的时间可比。为空时用 time.Now。会话保持
	// 多久（退避归零的判定）仍用本机的单调时钟。
	Clock func() time.Time
	// OnConnect 在每次会话建立之后、开始处理会话上的消息之前调用（同一个协程），since 即 ConnectedSince。
	// agent 据此在接受隧道请求之前刷新公钥集与信任包（RFC 0002 §9.7：此前隧道请求返回 503 加
	// Retry-After）——在这里置位的门在第一个隧道请求到达之前已经生效。它运行期间会话不收发消息（包括
	// ping），必须很快返回：要做的事放到别的协程里。可以为空。
	OnConnect func(since time.Time)
	// Metrics 是注册指标的地方；为空时不注册。
	Metrics prometheus.Registerer
	Log     logr.Logger
}

// HandshakeError 是网关拒绝隧道连接时的状态码与原因（409 DuplicateSession、403 IdentityRemoved 等，多集群
// 规格 §6“机器端点拒绝”）。
type HandshakeError struct {
	StatusCode int
	// Reason 取自响应体 {"reason": …}；没有时为空。
	Reason string
	Err    error
}

func (e *HandshakeError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("tunnel handshake rejected: %d %s", e.StatusCode, e.Reason)
	}
	return fmt.Sprintf("tunnel handshake rejected: %d", e.StatusCode)
}

func (e *HandshakeError) Unwrap() error { return e.Err }

// Connector 是隧道的 agent 一侧，实现 tunnel.Connector（RFC 0002 §9.2 (a)，决定 B-1；多集群规格 MC-07）：
//
//   - 自己拨 WebSocket（底层连接带写超时，wsconn.go），用 NewClientSessionWithDialer 包成会话，换掉 ping、
//     pong 处理函数，再在同一个协程里依次 Serve、Close。上游 #269（Session.pingCancel 在 startPings 与
//     Close 之间的竞争）只在 ConnectToProxy* 经 ctx.Done() 返回、Serve 协程还在运行时出现；这里 Close 总在
//     Serve 返回之后，窗口不存在。要断开时关闭底层 TCP 连接，让 Serve 返回。
//   - 会话的连接授权只放行 tcp PseudoAddr；本地拨号不监听网络端口，把一端 net.Pipe 交给内层 TLS 服务
//     （inner.NewServer），网关的请求因此在 agent 进程里终结内层 TLS。
//   - 断开后按 1 秒起、上限 60 秒、抖动 50% 的退避重连，连接保持 30 秒以上后退避归零（RFC 0002 §9.7）。
type Connector struct {
	o ConnectorOptions
	m *connectorMetrics

	serving   atomic.Bool
	connected atomic.Bool
	since     atomic.Int64 // 当前会话建立的时间（hub 时钟，Unix 纳秒）；没有会话时为 0
	connects  atomic.Int64

	mu  sync.Mutex
	cur net.Conn // 当前会话的底层 TCP 连接

	// testLocalDial 只用于测试：替换放行伪地址之后的本地拨号（接到回显服务，测数据通路与写超时）。
	testLocalDial func(ctx context.Context, network, address string) (net.Conn, error)
}

var _ tunnel.Connector = (*Connector)(nil)

// NewConnector 返回连接器。
func NewConnector(o ConnectorOptions) (*Connector, error) {
	u, err := url.Parse(o.URL)
	switch {
	case err != nil:
		return nil, fmt.Errorf("tunnel: invalid hub tunnel URL: %w", err)
	case u.Scheme != "wss" || u.Host == "":
		return nil, fmt.Errorf("tunnel: hub tunnel URL must be wss://<host>/..., got %q", o.URL)
	case o.TLS == nil:
		return nil, errors.New("tunnel: connector needs the outer TLS configuration")
	case o.InnerTLS == nil:
		return nil, errors.New("tunnel: connector needs the inner TLS server configuration")
	case len(o.InnerTLS.Certificates) == 0 && o.InnerTLS.GetCertificate == nil && o.InnerTLS.GetConfigForClient == nil:
		return nil, errors.New("tunnel: inner TLS server configuration has no certificate source")
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.MinBackoff <= 0 {
		o.MinBackoff = DefaultMinBackoff
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = DefaultMaxBackoff
	}
	if o.ResetAfter <= 0 {
		o.ResetAfter = DefaultResetAfter
	}
	c := &Connector{o: o}
	c.m = newConnectorMetrics(o.Metrics, func() float64 {
		if c.connected.Load() {
			return 1
		}
		return 0
	})
	return c, nil
}

// Connected 报告当前是否有会话。
func (c *Connector) Connected() bool { return c.connected.Load() }

// ConnectedSince 返回当前会话建立的时间（hub 时钟，ClusterReport.status.tunnel.connectedSince）；没有会话时
// 为零值。重连之后它会变：agent 据此知道会话换过了。
func (c *Connector) ConnectedSince() time.Time {
	ns := c.since.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// Disconnect 关闭当前会话的底层连接（故障注入、模拟网络断开）；之后照常退避重连。返回是否有连接被关闭。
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

// authorize 是 agent 一侧会话的连接授权：只放行 tcp PseudoAddr。remotedialer 收到不被授权的拨号时结束
// 整个会话（RFC 0002 §9.2；RFC 0002 §16“隧道的连接授权”）。
func authorize(proto, address string) bool { return proto == "tcp" && address == PseudoAddr }

// Serve 实现 tunnel.Connector：建立并维持到 hub 的会话，经它拨入的流由 h 在内层 TLS 之上处理，直到 ctx
// 取消（此时返回 nil）。会话断开、连接被拒都按退避重连。内层服务停了（ServeTLS 返回，例如 InnerTLS 配置
// 有误）时关掉会话、返回它的错误：继续占着会话，网关的每次拨号都要在 PipeListener.Push 里等到库的 1 分钟
// 拨号截止。
func (c *Connector) Serve(parent context.Context, h http.Handler) error {
	if !c.serving.CompareAndSwap(false, true) {
		return ErrAlreadyServing
	}
	defer c.serving.Store(false)
	quietLibrary()

	// ctx 在 parent 取消或内层服务停了时取消；下面的会话、退避都只看它。
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ln := inner.NewPipeListener()
	srv := inner.NewServer(h, c.o.InnerTLS, c.o.Log)
	srvDone := make(chan struct{})
	var srvErr error // 在 close(srvDone) 之前写，收到 srvDone 之后读
	go func() {
		defer close(srvDone)
		srvErr = srv.ServeTLS(ln, "", "")
		cancel()
	}()
	defer func() {
		_ = srv.Close()
		_ = ln.Close()
		<-srvDone
	}()
	// exit 是 ctx 取消之后 Serve 的返回值：parent 取消是正常退出；否则是内层服务停了。
	exit := func() error {
		select {
		case <-parent.Done():
			return nil
		default:
		}
		<-srvDone
		c.o.Log.Error(srvErr, "Inner TLS server for tunnel requests stopped; closing the tunnel session")
		return fmt.Errorf("tunnel: inner TLS server stopped: %w", srvErr)
	}

	// 本地拨号：不监听网络端口，返回进程内的连接；只放行固定伪地址（授权回调之外再挡一次）。
	localDial := func(dctx context.Context, network, address string) (net.Conn, error) {
		if !authorize(network, address) {
			return nil, fmt.Errorf("tunnel: refused to dial %s %s", network, address)
		}
		if c.testLocalDial != nil {
			return c.testLocalDial(dctx, network, address)
		}
		a, b := net.Pipe()
		if err := ln.Push(dctx, b); err != nil {
			_ = a.Close()
			_ = b.Close()
			return nil, err
		}
		return a, nil
	}

	// ctx 取消时关闭底层连接，让 Serve 返回（agent 退出时主动关闭会话，RFC 0002 §9.3）。
	stop := context.AfterFunc(ctx, func() { c.Disconnect() })
	defer stop()

	attempt := 0
	for {
		if ctx.Err() != nil {
			return exit()
		}
		held, err := c.connectOnce(ctx, localDial)
		if ctx.Err() != nil {
			return exit()
		}
		if c.o.OnError != nil && err != nil {
			c.o.OnError(err)
		}
		if held >= c.o.ResetAfter {
			attempt = 0
		}
		var d time.Duration
		d, attempt = backoff(attempt, c.o.MinBackoff, c.o.MaxBackoff)
		d = jitter(d)
		c.o.Log.Info("Tunnel session to hub is down; reconnecting", "after", d.Round(time.Millisecond),
			"heldFor", held.Round(time.Second), "reason", fmt.Sprint(err))
		select {
		case <-ctx.Done():
			return exit()
		case <-time.After(d):
		}
	}
}

// backoff 返回第 attempt 次（从 0 起）重连之前的等待（抖动之前）与下一次的 attempt：min、2min、4min……
// 到 max 为止。
func backoff(attempt int, minDelay, maxDelay time.Duration) (time.Duration, int) {
	d := minDelay << attempt
	if d > maxDelay || d <= 0 || attempt >= 62 {
		return maxDelay, attempt
	}
	return d, attempt + 1
}

// jitter 返回 [d/2, d) 里的随机值（抖动 50%）：一批 agent 同时断开时（副本退出）不会同时重连。
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.5 + rand.Float64()*0.5))
}

// connectOnce 建一个会话并服务到它断开，返回会话保持的时长（没建成时为 0）与原因。
func (c *Connector) connectOnce(ctx context.Context, localDial remotedialer.Dialer) (time.Duration, error) {
	cfg := c.o.TLS.Clone()
	cfg.NextProtos = []string{"http/1.1"}
	d := &websocket.Dialer{
		TLSClientConfig:  cfg,
		HandshakeTimeout: connectorHandshakeTimeout,
		Proxy:            c.o.Proxy,
		NetDialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			n, err := (&net.Dialer{Timeout: connectorDialTimeout, KeepAlive: connectorTCPKeepAlive}).DialContext(dctx, network, addr)
			if err != nil {
				return nil, err
			}
			c.setCur(n)
			// ctx 在拨号期间被取消时，AfterFunc 看到的 cur 还是 nil、什么也没关；这里补关。
			if ctx.Err() != nil {
				_ = n.Close()
				return nil, ctx.Err()
			}
			return newWriteTimeoutConn(n, c.m.writeTimeouts.Inc), nil
		},
	}
	ws, resp, err := d.DialContext(ctx, c.o.URL, nil)
	if err != nil {
		c.setCur(nil)
		c.m.attempts.WithLabelValues("error").Inc()
		return 0, handshakeError(resp, err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	// 读上限同网关一侧（maxTunnelMessage）：hub 不应发出更大的消息，超过时结束会话、退避重连。
	ws.SetReadLimit(maxTunnelMessage)
	sess := remotedialer.NewClientSessionWithDialer(authorize, ws, localDial)
	installHandlers(ws, nil)
	start := time.Now()
	since := c.o.Clock()
	c.since.Store(since.UnixNano())
	c.connects.Add(1)
	c.connected.Store(true)
	c.m.attempts.WithLabelValues("ok").Inc()
	c.o.Log.Info("Tunnel session to hub established")
	if c.o.OnConnect != nil {
		c.o.OnConnect(since)
	}

	_, err = sess.Serve(ctx)
	c.connected.Store(false)
	c.since.Store(0)
	// 先关底层连接，再在同一个协程里关会话（上游 #269；Session.Close 不会在半死的连接上逐条等写超时）。
	_ = ws.Close()
	sess.Close()
	c.setCur(nil)
	return time.Since(start), err
}

// handshakeError 把网关的拒绝（状态码与 {"reason": …}）包成 *HandshakeError；其余错误原样返回。
func handshakeError(resp *http.Response, err error) error {
	if resp == nil || !errors.Is(err, websocket.ErrBadHandshake) {
		return err
	}
	he := &HandshakeError{StatusCode: resp.StatusCode, Err: err}
	if resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			Reason string `json:"reason"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<10)).Decode(&body) == nil {
			he.Reason = body.Reason
		}
	}
	return he
}
