// Package rdtunnel 是实现 (a)：在网关里内嵌 rancher/remotedialer（RFC 0002 §9.2）。
//
// 网关一侧：
//   - /agent/v1/tunnel 与拉取共用网关的同一个 TLS 监听；监听只索取客户端证书（RequestClientCert），
//     判定在本包的处理器里做：证书链到 agent 中间 CA，集群 ID 取自证书（总体设计 4.4）。
//   - 同一个集群 ID 已有活着的会话（本副本或 peer 上）时一律拒绝新连接（RFC 0002 §9.3）。
//   - 公共端口上删掉 remotedialer 的 peer 认证头，agent 不能冒充 peer。
//   - 多副本用 remotedialer 的 peering；peer 之间的双向 TLS 由本地转发补上（见 peer.go）。
package rdtunnel

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rancher/remotedialer"
	"github.com/sirupsen/logrus"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

// PseudoAddr 是 agent 唯一放行的拨号地址：隧道不能被用来访问成员集群网络里的其他地址（RFC 0002 §9.2）。
const PseudoAddr = "agent.invalid:443"

// PseudoAddrPlain 只用于“内层 TLS 的开销”这一对照测量：agent 把它接到不加 TLS 的 h2c 端点。
const PseudoAddrPlain = "agent-plain.invalid:80"

type ctxKey int

const (
	keyCluster ctxKey = iota
	keyConn
)

// WithConn 供 http.Server.ConnContext 使用：把底层连接放进请求上下文，以便网关主动关闭会话
// （重新均衡与故障注入）。
func WithConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, keyConn, c)
}

// Stats 是网关一侧的计数。
type Stats struct {
	Accepted       atomic.Int64
	RejectedAuth   atomic.Int64
	RejectedDup    atomic.Int64
	RejectedPeerHd atomic.Int64
	Ended          atomic.Int64
	DialOK         atomic.Int64
	DialNoSession  atomic.Int64
	DialFailed     atomic.Int64
}

type localSession struct {
	conn  net.Conn
	since time.Time
}

// Server 实现 tunnel.Tunnel。
type Server struct {
	ReplicaID string
	rd        *remotedialer.Server
	agentCAs  *x509.CertPool
	Stats     Stats

	mu       sync.Mutex
	local    map[tunnel.ClusterID]*localSession
	watchers map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}
}

var _ tunnel.Tunnel = (*Server)(nil)

// NewServer 返回副本 replicaID 的隧道服务端。peerToken 为空时不启用 peering。
func NewServer(replicaID, peerToken string, agentCAs *x509.CertPool) *Server {
	s := &Server{
		ReplicaID: replicaID,
		agentCAs:  agentCAs,
		local:     map[tunnel.ClusterID]*localSession{},
		watchers:  map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}{},
	}
	s.rd = remotedialer.New(func(req *http.Request) (string, bool, error) {
		id, ok := req.Context().Value(keyCluster).(tunnel.ClusterID)
		return string(id), ok, nil
	}, remotedialer.DefaultErrorWriter)
	s.rd.PeerID = replicaID
	s.rd.PeerToken = peerToken
	return s
}

// AgentHandler 处理公共端口上的 /agent/v1/tunnel。
func (s *Server) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// 公共端口不接受 peer 认证：否则持有 peer 令牌的人可以从入口登记任意会话键。
		if req.Header.Get(remotedialer.ID) != "" || req.Header.Get(remotedialer.Token) != "" {
			s.Stats.RejectedPeerHd.Add(1)
			req.Header.Del(remotedialer.ID)
			req.Header.Del(remotedialer.Token)
		}
		if req.TLS == nil {
			s.Stats.RejectedAuth.Add(1)
			http.Error(w, "tls required", http.StatusForbidden)
			return
		}
		raw, err := pki.AgentIDFromChain(req.TLS.PeerCertificates, s.agentCAs, time.Now())
		if err != nil {
			s.Stats.RejectedAuth.Add(1)
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		id := tunnel.ClusterID(raw)
		conn, _ := req.Context().Value(keyConn).(net.Conn)

		s.mu.Lock()
		_, dupLocal := s.local[id]
		dupPeer := !dupLocal && s.rd.HasSession(raw)
		if dupLocal || dupPeer {
			s.mu.Unlock()
			s.Stats.RejectedDup.Add(1)
			where := "local"
			if dupPeer {
				where = "peer"
			}
			logrus.Warnf("rdtunnel: duplicate session for %s rejected (existing on %s); possible copied key", id, where)
			http.Error(w, "duplicate session", http.StatusConflict)
			return
		}
		s.local[id] = &localSession{conn: conn, since: time.Now()}
		s.notifyLocked(id, tunnel.SessionConnected)
		s.mu.Unlock()
		s.Stats.Accepted.Add(1)

		defer func() {
			s.mu.Lock()
			delete(s.local, id)
			s.notifyLocked(id, tunnel.SessionDisconnected)
			s.mu.Unlock()
			s.Stats.Ended.Add(1)
		}()
		// 会话键只来自证书：把它放进上下文，交给 remotedialer 的认证回调。
		s.rd.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), keyCluster, id)))
	})
}

// PeerHandler 处理 peer 端口（只在 Pod 网络上监听、要求 matr:gateway 客户端证书）上的 peer 连接。
func (s *Server) PeerHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.TLS == nil || len(req.TLS.VerifiedChains) == 0 ||
			req.TLS.VerifiedChains[0][0].Subject.CommonName != pki.GatewayCN {
			http.Error(w, "peer requires matr:gateway certificate", http.StatusForbidden)
			return
		}
		s.rd.ServeHTTP(w, req) // 不放 keyCluster：非 peer 请求在 remotedialer 的认证里被拒绝
	})
}

// AddPeer 登记一个 peer。url 指向本地转发（peer.go），由转发建立双向 TLS。
func (s *Server) AddPeer(url, id, token string) { s.rd.AddPeer(url, id, token) }

// RemovePeer 撤销一个 peer。
func (s *Server) RemovePeer(id string) { s.rd.RemovePeer(id) }

// LocalCount 返回本副本上的会话数。
func (s *Server) LocalCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.local)
}

// LocalIDs 返回本副本上的会话与建立时间。
func (s *Server) LocalIDs() map[tunnel.ClusterID]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[tunnel.ClusterID]time.Time, len(s.local))
	for id, ls := range s.local {
		out[id] = ls.since
	}
	return out
}

// CloseSession 主动关闭本副本上集群 id 的会话（重新均衡、故障注入）。返回是否关闭了。
func (s *Server) CloseSession(id tunnel.ClusterID) bool {
	s.mu.Lock()
	ls := s.local[id]
	s.mu.Unlock()
	if ls == nil || ls.conn == nil {
		return false
	}
	_ = ls.conn.Close()
	return true
}

// Connected 实现 tunnel.SessionRegistry：本副本或 peer 上有会话。
func (s *Server) Connected(id tunnel.ClusterID) bool { return s.rd.HasSession(string(id)) }

// Watch 实现 tunnel.SessionRegistry。原型只通知本副本上的会话事件。
func (s *Server) Watch(ctx context.Context, id tunnel.ClusterID) <-chan tunnel.SessionEvent {
	ch := make(chan tunnel.SessionEvent, 16)
	s.mu.Lock()
	if s.watchers[id] == nil {
		s.watchers[id] = map[chan tunnel.SessionEvent]struct{}{}
	}
	s.watchers[id][ch] = struct{}{}
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		delete(s.watchers[id], ch)
		s.mu.Unlock()
		close(ch)
	}()
	return ch
}

func (s *Server) notifyLocked(id tunnel.ClusterID, t tunnel.SessionEventType) {
	for ch := range s.watchers[id] {
		select {
		case ch <- tunnel.SessionEvent{Cluster: id, Type: t}:
		default:
		}
	}
}

// Dial 实现 tunnel.Dialer。
func (s *Server) Dial(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	return s.dial(ctx, id, PseudoAddr)
}

// DialPlain 拨到 agent 不加内层 TLS 的对照端点（只用于开销对照）。
func (s *Server) DialPlain(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	return s.dial(ctx, id, PseudoAddrPlain)
}

func (s *Server) dial(ctx context.Context, id tunnel.ClusterID, addr string) (net.Conn, error) {
	if !s.rd.HasSession(string(id)) {
		s.Stats.DialNoSession.Add(1)
		return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
	}
	c, err := s.rd.Dialer(string(id))(ctx, "tcp", addr)
	if err != nil {
		if strings.Contains(err.Error(), "failed to find Session") {
			s.Stats.DialNoSession.Add(1)
			return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
		}
		s.Stats.DialFailed.Add(1)
		return nil, fmt.Errorf("%w: %s: %v", tunnel.ErrDialFailed, id, err)
	}
	s.Stats.DialOK.Add(1)
	return &trackedConn{Conn: c, s: s, id: id}, nil
}

// trackedConn 在会话已经不在时把读写错误归为 ErrSessionLost（RFC 0002 §9.1）。
type trackedConn struct {
	net.Conn
	s  *Server
	id tunnel.ClusterID
}

func (c *trackedConn) wrap(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return err
	}
	if !c.s.rd.HasSession(string(c.id)) {
		return fmt.Errorf("%w: %v", tunnel.ErrSessionLost, err)
	}
	return err
}

func (c *trackedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	return n, c.wrap(err)
}

func (c *trackedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	return n, c.wrap(err)
}
