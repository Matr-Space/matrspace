// Package inner 是隧道之上的内层 TLS（RFC 0002 §9.5）：网关以 matr:gateway 证书作客户端，
// agent 以自己的 agent 证书作服务端；网关核对服务端证书的 SAN 等于目标集群 ID。
// 内层用 HTTP/2，网关按集群复用连接。两种隧道实现共用这一层，所以开销对比只差在隧道本身。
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
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

// Pool 为每个集群保留一个独立的 http.Transport：连接从不跨集群复用。
type Pool struct {
	dialer     tunnel.Dialer
	clientCert tls.Certificate
	agentCAs   *x509.CertPool
	// Plain 为 true 时不加内层 TLS（只用于“内层 TLS 的开销”这一对照测量）。
	Plain bool

	mu sync.Mutex
	ts map[tunnel.ClusterID]*http.Transport
}

func NewPool(d tunnel.Dialer, clientCert tls.Certificate, agentCAs *x509.CertPool) *Pool {
	return &Pool{dialer: d, clientCert: clientCert, agentCAs: agentCAs, ts: map[tunnel.ClusterID]*http.Transport{}}
}

// Transport 返回集群 id 专用的 RoundTripper。
func (p *Pool) Transport(id tunnel.ClusterID) *http.Transport {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t, ok := p.ts[id]; ok {
		return t
	}
	t := &http.Transport{
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	if p.Plain {
		// 不加内层 TLS：h2c 直接跑在隧道字节流上。
		var protos http.Protocols
		protos.SetUnencryptedHTTP2(true)
		t.Protocols = &protos
		t.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return p.dialer.Dial(ctx, id)
		}
	} else {
		t.DialTLSContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			raw, err := p.dialer.Dial(ctx, id)
			if err != nil {
				return nil, err
			}
			tc := tls.Client(raw, p.tlsConfig(id))
			hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := tc.HandshakeContext(hctx); err != nil {
				_ = raw.Close()
				return nil, fmt.Errorf("%w: inner tls: %v", tunnel.ErrDialFailed, err)
			}
			return tc, nil
		}
	}
	p.ts[id] = t
	return t
}

// FreshTransport 返回一个不复用连接、只走 HTTP/1.1 的 RoundTripper：每个请求新拨一条隧道连接并握手
// 内层 TLS。用来模拟 exec、端口转发这类要独占一条连接的交互流（HTTP/1.1 升级不能复用 HTTP/2 连接）。
func (p *Pool) FreshTransport(id tunnel.ClusterID) *http.Transport {
	t := &http.Transport{DisableKeepAlives: true}
	t.DialTLSContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		raw, err := p.dialer.Dial(ctx, id)
		if err != nil {
			return nil, err
		}
		cfg := p.tlsConfig(id)
		cfg.NextProtos = []string{"http/1.1"}
		tc := tls.Client(raw, cfg)
		hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := tc.HandshakeContext(hctx); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("%w: inner tls: %v", tunnel.ErrDialFailed, err)
		}
		return tc, nil
	}
	return t
}

// Forget 在集群会话断开时丢弃它的连接（RFC 0002 §9.1：收到会话断开的通知时丢弃该集群的连接）。
func (p *Pool) Forget(id tunnel.ClusterID) {
	p.mu.Lock()
	t := p.ts[id]
	delete(p.ts, id)
	p.mu.Unlock()
	if t != nil {
		t.CloseIdleConnections()
	}
}

func (p *Pool) tlsConfig(id tunnel.ClusterID) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{p.clientCert},
		RootCAs:      p.agentCAs,
		ServerName:   string(id), // 主体备用名必须等于目标集群 ID
		NextProtos:   []string{"h2"},
		MinVersion:   tls.VersionTLS13,
	}
}

// ServerConfig 是 agent 一侧内层 TLS 的配置：只接受网关 CA 签发、CN 为 matr:gateway 的客户端证书。
func ServerConfig(agentCert tls.Certificate, gatewayCAs *x509.CertPool) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{agentCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    gatewayCAs,
		NextProtos:   []string{"h2", "http/1.1"},
		MinVersion:   tls.VersionTLS13,
		VerifyPeerCertificate: func(_ [][]byte, chains [][]*x509.Certificate) error {
			if len(chains) == 0 || chains[0][0].Subject.CommonName != pki.GatewayCN {
				return errors.New("inner: client is not matr:gateway")
			}
			return nil
		},
	}
}

// NewServer 返回 agent 端点的 HTTP 服务（内层 TLS 加 HTTP/2；plain 时为 h2c）。
func NewServer(h http.Handler, plain bool) *http.Server {
	s := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	var protos http.Protocols
	if plain {
		protos.SetUnencryptedHTTP2(true)
	} else {
		protos.SetHTTP2(true)
		protos.SetHTTP1(true) // 独占连接的交互流（FreshTransport）
	}
	s.Protocols = &protos
	s.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: 1000}
	return s
}

// PipeListener 是进程内的 net.Listener：Push 把一条连接交给 Accept。
type PipeListener struct {
	ch     chan net.Conn
	once   sync.Once
	closed chan struct{}
}

func NewPipeListener() *PipeListener {
	return &PipeListener{ch: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *PipeListener) Push(ctx context.Context, c net.Conn) error {
	select {
	case l.ch <- c:
		return nil
	case <-l.closed:
		return net.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *PipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *PipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *PipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }
