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

package inner

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
)

// 连接池的默认值。
const (
	// DefaultHandshakeTimeout 是内层 TLS 握手的上限（含经隧道拨号之后的往返）。
	DefaultHandshakeTimeout = 10 * time.Second
	// upgradeResponseHeaderTimeout 是升级请求等 101 的上限，与单集群模式的本地实现相同（长连接规格 §3.4）。
	upgradeResponseHeaderTimeout = 30 * time.Second
	// maxIdleConnsPerCluster 是每个集群保留的空闲连接数（多集群规格 MC-07）。HTTP/2 下一条连接承载多个
	// 流，这个数只在流数超过 agent 的 MaxConcurrentStreams、客户端另开连接时起作用。
	maxIdleConnsPerCluster = 4
	idleConnTimeout        = 90 * time.Second
	// h2 连接空闲 30 秒发一次 PING、15 秒没有回应就关闭：会话还在、内层连接却卡住时（比如 agent 一侧的
	// 服务停了），尽快换一条，不必等到请求超时。
	h2SendPingTimeout = 30 * time.Second
	h2PingTimeout     = 15 * time.Second
)

// ErrPoolClosed 表示连接池已经关闭。
var ErrPoolClosed = errors.New("inner: pool is closed")

// ErrLocalCredentials 表示网关自己的隧道客户端证书或信任材料取不到（Secret、ConfigMap 在网关启动时还没加载，
// 或轮换途中出错），还没有拨号。它与 tunnel.ErrDialFailed 一起包进错误：调用方照旧按 ErrDialFailed 归类，探测
// （Prober）据它不把网关自己的问题算到 agent 头上。
var ErrLocalCredentials = errors.New("inner: gateway tunnel credentials are not available")

// PoolOptions 是网关一侧连接池的参数。
type PoolOptions struct {
	// Dialer 经隧道按集群 ID 拨到 agent 端点（远端隧道的 remote.Server）。必填。
	Dialer tunnel.Dialer
	// Sessions 是会话登记表：某个集群的会话断开时丢弃它的连接。可以为空（只靠读写出错发现）。
	Sessions tunnel.SessionRegistry
	// Certificate 返回网关的隧道客户端证书（matr-gateway-certs/matr-gateway-tunnel-tls，热加载）。必填。
	Certificate CertificateSource
	// Trust 返回平台根与 agent 中间 CA（matr-pki-public）。必填。
	Trust TrustSource
	// Clock 是核对 agent 证书有效期用的时间；为空时用 time.Now（网关即 hub，本机时钟就是 hub 时钟）。
	Clock func() time.Time
	// HandshakeTimeout 是内层 TLS 握手的上限；为 0 时取 DefaultHandshakeTimeout。
	HandshakeTimeout time.Duration
}

// Pool 是网关一侧的内层 TLS 连接池：每个集群 ID 一个独立的 http.Transport，连接从不跨集群复用。
type Pool struct {
	o PoolOptions

	mu     sync.Mutex
	closed bool
	ts     map[tunnel.ClusterID]*poolEntry
}

type poolEntry struct {
	t      *http.Transport
	cancel context.CancelFunc // 停止对该集群会话事件的订阅
}

// NewPool 返回连接池。
func NewPool(o PoolOptions) (*Pool, error) {
	switch {
	case o.Dialer == nil:
		return nil, errors.New("inner: pool needs a tunnel dialer")
	case o.Certificate == nil:
		return nil, errors.New("inner: pool needs the gateway tunnel certificate")
	case o.Trust == nil:
		return nil, errors.New("inner: pool needs the platform trust material")
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.HandshakeTimeout <= 0 {
		o.HandshakeTimeout = DefaultHandshakeTimeout
	}
	return &Pool{o: o, ts: map[tunnel.ClusterID]*poolEntry{}}, nil
}

// Transport 返回集群 id 的普通请求传输层：内层 TLS 上按集群复用的 HTTP/2。请求的 URL 必须是
// https://<id>.agent.matrspace.invalid/...（见 AgentTransport.BaseURL），否则拒绝，不会落到别的集群。
func (p *Pool) Transport(id tunnel.ClusterID) http.RoundTripper {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errRoundTripper{ErrPoolClosed}
	}
	e := p.ts[id]
	if e == nil {
		e = &poolEntry{t: p.newPooledTransport(id)}
		if p.o.Sessions != nil {
			ctx, cancel := context.WithCancel(context.Background())
			e.cancel = cancel
			go p.watch(p.o.Sessions.Watch(ctx, id), id, e)
		}
		p.ts[id] = e
	}
	return &hostGuard{host: AgentHost(id), rt: e.t}
}

// FreshTransport 返回集群 id 的升级请求传输层：每个请求新拨一条隧道流、单独做内层 TLS 握手，ALPN 只给
// http/1.1，不复用连接；101 之后连接归调用方（决定 K-83；长连接规格 §3.4）。
func (p *Pool) FreshTransport(id tunnel.ClusterID) http.RoundTripper {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return errRoundTripper{ErrPoolClosed}
	}
	return &hostGuard{host: AgentHost(id), rt: &http.Transport{
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return p.dialTLS(ctx, id, []string{"http/1.1"})
		},
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
		// 非空的空映射：不论协商结果如何都不切到 HTTP/2。
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
		ResponseHeaderTimeout: upgradeResponseHeaderTimeout,
		DisableCompression:    true,
	}}
}

// Forget 丢弃集群 id 的连接（会话断开时，RFC 0002 §9.1）。进行中的请求不受影响：它们的连接属于已断开
// 的会话，读写随之出错。
func (p *Pool) Forget(id tunnel.ClusterID) {
	p.mu.Lock()
	e := p.ts[id]
	delete(p.ts, id)
	p.mu.Unlock()
	e.release()
}

// Close 关闭连接池：丢弃全部空闲连接、停止订阅会话事件；此后返回的传输层一律报 ErrPoolClosed。
func (p *Pool) Close() {
	p.mu.Lock()
	p.closed = true
	ts := p.ts
	p.ts = map[tunnel.ClusterID]*poolEntry{}
	p.mu.Unlock()
	for _, e := range ts {
		e.release()
	}
}

func (e *poolEntry) release() {
	if e == nil {
		return
	}
	if e.cancel != nil {
		e.cancel()
	}
	e.t.CloseIdleConnections()
}

// watch 在该集群的会话断开时丢弃 e。e 已被换掉（之前已经 Forget 过）时不动新的那个。
func (p *Pool) watch(events <-chan tunnel.SessionEvent, id tunnel.ClusterID, e *poolEntry) {
	for ev := range events {
		if ev.Type != tunnel.SessionDisconnected {
			continue
		}
		p.mu.Lock()
		current := p.ts[id] == e
		if current {
			delete(p.ts, id)
		}
		p.mu.Unlock()
		if current {
			e.release()
		}
	}
}

func (p *Pool) newPooledTransport(id tunnel.ClusterID) *http.Transport {
	return &http.Transport{
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return p.dialTLS(ctx, id, []string{"h2"})
		},
		ForceAttemptHTTP2:   true,
		MaxIdleConnsPerHost: maxIdleConnsPerCluster,
		IdleConnTimeout:     idleConnTimeout,
		// watch 与跟随日志在响应头之后长时间没有数据，不设 ResponseHeaderTimeout 之外的超时。
		DisableCompression: true,
		HTTP2: &http.HTTP2Config{
			SendPingTimeout: h2SendPingTimeout,
			PingTimeout:     h2PingTimeout,
		},
	}
}

// dialTLS 经隧道拨到集群 id 并做内层 TLS 握手。错误分类（RFC 0002 §9.1）：没有会话、会话中途断开由拨号器
// 给出（tunnel.ErrNoSession、tunnel.ErrSessionLost）；握手失败（含对端证书不是 matr:agent:<id>）归为
// tunnel.ErrDialFailed；网关自己的证书或信任材料取不到时同样归为 tunnel.ErrDialFailed，另带
// ErrLocalCredentials（此时没有拨号）；调用方取消时返回包装了 ctx.Err() 的错误。
//
// 握手途中连接被对端关掉时重拨一次。remotedialer 两端的会话每 60 秒互送一次“活着的流”清单，收到的一方
// 关掉清单里没有的流；网关刚拨出、agent 还没收到 Connect 的那条流，会被 agent 在此之前发出的清单误关
// （窗口约一个往返，上游的行为）。这时还没有发出任何请求，重拨是安全的。证书核对失败、超时、会话断开与
// 调用方取消不重拨。
func (p *Pool) dialTLS(ctx context.Context, id tunnel.ClusterID, protos []string) (net.Conn, error) {
	// 先取本端证书与信任材料，取不到就不占用隧道流。
	cert, err := certificate(p.o.Certificate)
	if err != nil {
		return nil, fmt.Errorf("%w: %w: cluster %s: %w", tunnel.ErrDialFailed, ErrLocalCredentials, id, err)
	}
	tr, err := trust(p.o.Trust)
	if err != nil {
		return nil, fmt.Errorf("%w: %w: cluster %s: %w", tunnel.ErrDialFailed, ErrLocalCredentials, id, err)
	}
	c, retry, err := p.dialTLSOnce(ctx, id, protos, cert, tr)
	if retry {
		c, _, err = p.dialTLSOnce(ctx, id, protos, cert, tr)
	}
	return c, err
}

// peerRejected 标记 VerifyConnection 的拒绝：对端证书不对，重拨也一样。
type peerRejected struct{ err error }

func (e *peerRejected) Error() string { return e.err.Error() }
func (e *peerRejected) Unwrap() error { return e.err }

func (p *Pool) dialTLSOnce(ctx context.Context, id tunnel.ClusterID, protos []string, cert *tls.Certificate, tr Trust) (net.Conn, bool, error) {
	raw, err := p.o.Dialer.Dial(ctx, id)
	if err != nil {
		return nil, false, err
	}
	want := AgentURI(id)
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: AgentHost(id),
		NextProtos: protos,
		// Go 的主机名校验不认 URI 主体备用名：关掉内建校验，改由 VerifyConnection 核对链与身份。
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if err := VerifyPeer(cs.PeerCertificates, tr, p.o.Clock(), x509.ExtKeyUsageServerAuth, want); err != nil {
				return &peerRejected{err}
			}
			return nil
		},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return cert, nil },
	}
	tc := tls.Client(raw, cfg)
	hctx, cancel := context.WithTimeout(ctx, p.o.HandshakeTimeout)
	defer cancel()
	err = tc.HandshakeContext(hctx)
	if err == nil {
		return tc, false, nil
	}
	_ = tc.Close()
	var rejected *peerRejected
	switch {
	case ctx.Err() != nil:
		return nil, false, fmt.Errorf("inner tls handshake with cluster %s: %w", id, ctx.Err())
	case errors.Is(err, tunnel.ErrSessionLost):
		return nil, false, fmt.Errorf("inner tls handshake with cluster %s: %w", id, err)
	default:
		retry := hctx.Err() == nil && !errors.As(err, &rejected)
		// 只带下层错误的文本、不放进错误链：握手超时等下层错误不应让调用方按 context.DeadlineExceeded
		// 之类分类，分类只看 ErrDialFailed。
		return nil, retry, fmt.Errorf("%w: inner tls handshake with cluster %s: %s", tunnel.ErrDialFailed, id, err.Error())
	}
}

// ErrWrongAgentHost 表示请求的 URL 不是这个传输层所属集群的 agent 端点。
var ErrWrongAgentHost = errors.New("inner: request does not target this cluster's agent endpoint")

// hostGuard 只放行目标是本集群 agent 端点的请求。传输层按集群 ID 拨号，与 URL 无关；URL 指向别的集群
// 说明调用方把集群弄混了（硬约束 3），宁可失败也不发出去。
type hostGuard struct {
	host string
	rt   http.RoundTripper
}

func (g *hostGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" || req.URL.Host != g.host {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		u := ""
		if req.URL != nil {
			u = req.URL.Scheme + "://" + req.URL.Host
		}
		return nil, fmt.Errorf("%w: got %q, want https://%s", ErrWrongAgentHost, u, g.host)
	}
	return g.rt.RoundTrip(req)
}

// CloseIdleConnections 转给下层传输层（http.Client 关闭空闲连接时调用）。
func (g *hostGuard) CloseIdleConnections() {
	if c, ok := g.rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

type errRoundTripper struct{ err error }

func (e errRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return nil, e.err
}
