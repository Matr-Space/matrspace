// Package anptunnel 是实现 (b)：apiserver-network-proxy 以独立进程部署，网关只导入
// konnectivity-client（RFC 0002 §9.2）。本包有两部分：
//
//   - Dialer：网关按目标主机（集群 ID）经 proxy-server 拨号。proxy-server 以 --proxy-strategies=destHost
//     运行（不带 default，否则找不到目标时会随机选一个 agent）。
//   - Forwarder：(b1) 网关转发。网关在共用的 HTTPS 端口上接住 agent 的 gRPC 流，终结外层 mTLS、
//     校验证书，把 agent 自报的 agentID 与 agentIdentifiers 改写为证书里的集群 ID，再转给 proxy-server
//     的 agent 端口（RFC 0002 §9.4）。
package anptunnel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials"
	"sigs.k8s.io/apiserver-network-proxy/konnectivity-client/pkg/client"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

// ConnectPath 是 agent 的 gRPC 方法（上游 proto/agent/agent_grpc.pb.go：proto 没有 package，路径不带前缀）。
const ConnectPath = "/AgentService/Connect"

// DialerStats 是网关一侧的拨号计数。
type DialerStats struct {
	DialOK        atomic.Int64
	DialNoSession atomic.Int64
	DialFailed    atomic.Int64
}

// Dialer 实现 tunnel.Dialer。每个 proxy-server 一条可复用的 gRPC 隧道（每次拨号一条 Proxy 流）。
type Dialer struct {
	Port    string // agent 端点在成员侧回环上的端口
	tunnels []client.ReusableTunnel
	Stats   DialerStats
	reg     *Forwarder // 可为 nil
}

// NewDialer 连接到每个 proxy-server 的 frontend 端口（mTLS）。
func NewDialer(ctx context.Context, servers []string, port string, cert tls.Certificate, roots *x509.CertPool, reg *Forwarder) (*Dialer, error) {
	d := &Dialer{Port: port, reg: reg}
	for _, s := range servers {
		creds := credentials.NewTLS(&tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      roots,
			ServerName:   "proxy-server.v03.test",
			MinVersion:   tls.VersionTLS12,
		})
		// gRPC 默认的重连退避上限是 120 秒；proxy-server 副本重启后要尽快重新可用，改为 5 秒。
		t, err := client.CreateGRPCTunnel(ctx, s, grpc.WithTransportCredentials(creds),
			grpc.WithConnectParams(grpc.ConnectParams{
				Backoff:           backoff.Config{BaseDelay: 500 * time.Millisecond, Multiplier: 1.6, Jitter: 0.2, MaxDelay: 5 * time.Second},
				MinConnectTimeout: 5 * time.Second,
			}))
		if err != nil {
			return nil, fmt.Errorf("tunnel to %s: %w", s, err)
		}
		d.tunnels = append(d.tunnels, t)
	}
	return d, nil
}

var _ tunnel.Dialer = (*Dialer)(nil)

// PlainPort 是成员侧不加内层 TLS 的对照端点的端口（只用于开销对照）。
const PlainPort = "20351"

// DialPlain 拨到不加内层 TLS 的对照端点。
func (d *Dialer) DialPlain(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	return d.dial(ctx, id, PlainPort)
}

// Dial 实现 tunnel.Dialer。
func (d *Dialer) Dial(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	return d.dial(ctx, id, d.Port)
}

// dial 按随机顺序依次试每个 proxy-server：agent 连满所有副本时任一个都能拨通；某个副本还没有这个
// agent（"No agent available"）时换下一个。
func (d *Dialer) dial(ctx context.Context, id tunnel.ClusterID, port string) (net.Conn, error) {
	order := rand.Perm(len(d.tunnels))
	var last error
	noAgent := 0
	for _, i := range order {
		c, err := d.tunnels[i].DialContext(ctx, "tcp", net.JoinHostPort(string(id), port))
		if err == nil {
			d.Stats.DialOK.Add(1)
			return c, nil
		}
		last = err
		// konnectivity-client 不提供“会话是否存在”的查询；没有 agent 只能从错误文本认出
		// （proxy-server 的 ErrNotFound："No agent available"）。
		if strings.Contains(err.Error(), "No agent available") {
			noAgent++
			continue
		}
		if ctx.Err() != nil {
			break
		}
	}
	if noAgent == len(d.tunnels) {
		d.Stats.DialNoSession.Add(1)
		return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
	}
	d.Stats.DialFailed.Add(1)
	return nil, fmt.Errorf("%w: %s: %v", tunnel.ErrDialFailed, id, last)
}

// Connected 只能从本副本转发的流推断（原型）。
func (d *Dialer) Connected(id tunnel.ClusterID) bool {
	if d.reg == nil {
		return false
	}
	return d.reg.Streams(id) > 0
}

// Watch 原型不实现。
func (d *Dialer) Watch(ctx context.Context, _ tunnel.ClusterID) <-chan tunnel.SessionEvent {
	ch := make(chan tunnel.SessionEvent)
	go func() { <-ctx.Done(); close(ch) }()
	return ch
}

// ForwarderStats 是 (b1) 转发的计数。
type ForwarderStats struct {
	Accepted     atomic.Int64
	RejectedAuth atomic.Int64
	Rewritten    atomic.Int64 // 自报的标识与证书不一致、被改写的流
	Ended        atomic.Int64
}

// Forwarder 是 (b1)：共用端口上的 gRPC 转发与标识改写。
type Forwarder struct {
	agentCAs  *x509.CertPool
	upstreams []string // proxy-server 的 agent 端口
	proxy     *httputil.ReverseProxy
	Stats     ForwarderStats
	// NoRewrite 为 true 时不改写（只用于演示不改写时的串集群）。
	NoRewrite bool

	mu      sync.Mutex
	streams map[tunnel.ClusterID]int
	conns   map[tunnel.ClusterID]map[net.Conn]struct{}
}

type ctxKey int

const keyConn ctxKey = 0

// WithConn 供 http.Server.ConnContext 使用。
func WithConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, keyConn, c)
}

// NewForwarder 返回转发；cert 是网关连 proxy-server agent 端口时出示的证书。
func NewForwarder(agentCAs *x509.CertPool, upstreams []string, cert tls.Certificate, roots *x509.CertPool) *Forwarder {
	f := &Forwarder{
		agentCAs:  agentCAs,
		upstreams: upstreams,
		streams:   map[tunnel.ClusterID]int{},
		conns:     map[tunnel.ClusterID]map[net.Conn]struct{}{},
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      roots,
			ServerName:   "proxy-server.v03.test",
			NextProtos:   []string{"h2"},
			MinVersion:   tls.VersionTLS12,
		},
		ForceAttemptHTTP2: true,
		DialContext:       (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
	}
	f.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			up := pr.In.Context().Value(upstreamKey{}).(string)
			pr.SetURL(&url.URL{Scheme: "https", Host: up})
			pr.Out.Host = up
		},
		Transport:     tr,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Grpc-Status", "14")
			w.Header().Set("Grpc-Message", url.PathEscape("forwarder: "+err.Error()))
			w.WriteHeader(http.StatusOK)
		},
	}
	return f
}

type upstreamKey struct{}

// IsAgentStream 报告请求是否是 agent 的 Connect 流。
func IsAgentStream(r *http.Request) bool {
	return r.ProtoMajor == 2 && r.URL.Path == ConnectPath &&
		strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc")
}

func (f *Forwarder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		f.Stats.RejectedAuth.Add(1)
		http.Error(w, "tls required", http.StatusForbidden)
		return
	}
	raw, err := pki.AgentIDFromChain(r.TLS.PeerCertificates, f.agentCAs, time.Now())
	if err != nil {
		f.Stats.RejectedAuth.Add(1)
		http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
		return
	}
	id := tunnel.ClusterID(raw)
	if !f.NoRewrite {
		want := "host=" + raw
		if r.Header.Get("agentID") != raw || r.Header.Get("agentIdentifiers") != want {
			f.Stats.Rewritten.Add(1)
		}
		// 标识只取自证书：覆盖 agent 自报的值（gRPC 元数据即 HTTP/2 头，键名小写）。
		r.Header.Set("agentID", raw)
		r.Header.Set("agentIdentifiers", want)
	}
	conn, _ := r.Context().Value(keyConn).(net.Conn)
	f.track(id, conn, +1)
	defer f.track(id, conn, -1)
	f.Stats.Accepted.Add(1)
	defer f.Stats.Ended.Add(1)
	up := f.upstreams[rand.IntN(len(f.upstreams))]
	f.proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), upstreamKey{}, up)))
}

func (f *Forwarder) track(id tunnel.ClusterID, c net.Conn, delta int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streams[id] += delta
	if f.streams[id] <= 0 {
		delete(f.streams, id)
	}
	if c == nil {
		return
	}
	if delta > 0 {
		if f.conns[id] == nil {
			f.conns[id] = map[net.Conn]struct{}{}
		}
		f.conns[id][c] = struct{}{}
	} else if f.streams[id] == 0 {
		delete(f.conns, id)
	}
}

// Streams 返回本副本上集群 id 正在转发的流数。
func (f *Forwarder) Streams(id tunnel.ClusterID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streams[id]
}

// Count 返回本副本上有流的集群数与流的总数。
func (f *Forwarder) Count() (clusters, streams int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.streams {
		streams += n
	}
	return len(f.streams), streams
}

// IDs 返回本副本上有流的集群。
func (f *Forwarder) IDs() []tunnel.ClusterID {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]tunnel.ClusterID, 0, len(f.streams))
	for id := range f.streams {
		out = append(out, id)
	}
	return out
}

// CloseSession 关闭本副本上集群 id 的全部外层连接（故障注入）。
func (f *Forwarder) CloseSession(id tunnel.ClusterID) bool {
	f.mu.Lock()
	var cs []net.Conn
	for c := range f.conns[id] {
		cs = append(cs, c)
	}
	f.mu.Unlock()
	for _, c := range cs {
		_ = c.Close()
	}
	return len(cs) > 0
}

// ErrNotAgentStream 表示请求不是 agent 流。
var ErrNotAgentStream = errors.New("not an agent stream")
