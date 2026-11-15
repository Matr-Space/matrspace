// Package rdtunnel 是实现 (a)：在网关里内嵌 rancher/remotedialer（RFC 0002 §9.2）。
//
// 第二版（复核意见 r03-1 之后）只用库的会话层：两端自己建 WebSocket，用导出的
// remotedialer.NewClientSessionWithDialer 包成会话，Serve 之前换掉库的 ping、pong 处理函数
// （见 wsconn.go）。库的 Server（升级、会话表、peering）与 ConnectToProxy* 都不再使用。
//
// 网关一侧：
//   - /agent/v1/tunnel 与拉取共用网关的同一个 TLS 监听；监听只索取客户端证书（RequestClientCert），
//     判定在本包的处理器里做：证书链到 agent 中间 CA，集群 ID 取自证书（总体设计 4.4）。
//   - 同一个集群 ID 已有会话（本副本或 peer 上，查会话登记表）时一律拒绝新连接（RFC 0002 §9.3）。
//   - 会话表与会话登记表由本包维护（RFC 0002 §9.1）；peering 由本包实现（peer.go）：副本之间用
//     matr:gateway 证书做双向 TLS 的 WebSocket，链路上同样跑 remotedialer 的会话，经它转发字节流，
//     并订阅对方的会话登记。公共端口上没有任何 peer 认证。
package rdtunnel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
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

const keyConn ctxKey = iota

// WithConn 供 http.Server.ConnContext 使用：把底层连接放进请求上下文，以便网关主动关闭会话
// （重新均衡与故障注入）并开启写超时（wsconn.go）。
func WithConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, keyConn, c)
}

// Stats 是网关一侧的计数。
type Stats struct {
	Accepted      atomic.Int64
	RejectedAuth  atomic.Int64
	RejectedDup   atomic.Int64
	UpgradeFailed atomic.Int64
	Ended         atomic.Int64
	DialOK        atomic.Int64
	DialViaPeer   atomic.Int64
	DialNoSession atomic.Int64
	DialFailed    atomic.Int64
	PeerServed    atomic.Int64 // 替 peer 拨到本副本会话的次数
	PeerLinksIn   atomic.Int64
	RegistryDrops atomic.Int64 // 订阅方跟不上、被断开的次数
	NoWriteTO     atomic.Int64 // 没能开启写超时的连接（监听没有经过 WrapListener）
}

type localSession struct {
	conn  net.Conn
	ws    *websocket.Conn
	sess  *remotedialer.Session // 升级完成前为 nil：此时只占位，用来拒绝并发的重复登记
	since time.Time
}

// Server 实现 tunnel.Tunnel。
type Server struct {
	ReplicaID string
	agentCAs  *x509.CertPool
	Stats     Stats
	peers     *peerSet

	mu       sync.Mutex
	local    map[tunnel.ClusterID]*localSession
	watchers map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}
	subs     map[chan regEvent]struct{}
}

var _ tunnel.Tunnel = (*Server)(nil)

// NewServer 返回副本 replicaID 的隧道服务端。peerCert 是本副本的 matr:gateway 证书，gatewayCAs
// 用来校验 peer；peering 只在调用 AddPeer 之后才有。
func NewServer(replicaID string, agentCAs *x509.CertPool, peerCert tls.Certificate, gatewayCAs *x509.CertPool) *Server {
	s := &Server{
		ReplicaID: replicaID,
		agentCAs:  agentCAs,
		local:     map[tunnel.ClusterID]*localSession{},
		watchers:  map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}{},
		subs:      map[chan regEvent]struct{}{},
	}
	s.peers = newPeerSet(s, peerCert, gatewayCAs)
	return s
}

// denyConnect：网关一侧的会话不接受 agent 发起的拨号。
func denyConnect(string, string) bool { return false }

func upgrader() *websocket.Upgrader {
	return &websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(*http.Request) bool { return true }}
}

// serveSession 在调用方的协程里依次 Serve、Close：Close 读的 pingCancel 由 Serve 开头的 startPings
// 写，二者在同一个协程里，有先后关系（上游 #269 的窗口不存在）。
func serveSession(ctx context.Context, sess *remotedialer.Session, ws *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, err := sess.Serve(ctx)
	sess.Close()
	_ = ws.Close()
	return err
}

// AgentHandler 处理公共端口上的 /agent/v1/tunnel。
func (s *Server) AgentHandler() http.Handler {
	up := upgrader()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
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
		holder := ""
		if !dupLocal {
			holder = s.peers.holder(id)
		}
		if dupLocal || holder != "" {
			s.mu.Unlock()
			s.Stats.RejectedDup.Add(1)
			where := "local"
			if holder != "" {
				where = "peer " + holder
			}
			logrus.Warnf("rdtunnel: duplicate session for %s rejected (existing on %s); possible copied key", id, where)
			http.Error(w, "duplicate session", http.StatusConflict)
			return
		}
		ls := &localSession{conn: conn, since: time.Now()}
		s.local[id] = ls // 占位
		s.mu.Unlock()

		defer func() {
			s.mu.Lock()
			if s.local[id] == ls {
				delete(s.local, id)
			}
			if ls.sess != nil {
				s.notifyLocked(id, tunnel.SessionDisconnected)
				s.publishLocked(regEvent{op: '-', id: id})
			}
			s.mu.Unlock()
			if ls.sess != nil {
				s.Stats.Ended.Add(1)
			}
		}()

		if !enableWriteTimeout(conn) {
			s.Stats.NoWriteTO.Add(1)
		}
		ws, err := up.Upgrade(w, req, nil)
		if err != nil {
			s.Stats.UpgradeFailed.Add(1)
			return
		}
		sess := remotedialer.NewClientSessionWithDialer(denyConnect, ws, nil)
		installHandlers(ws)

		s.mu.Lock()
		ls.ws, ls.sess = ws, sess
		s.notifyLocked(id, tunnel.SessionConnected)
		s.publishLocked(regEvent{op: '+', id: id})
		s.mu.Unlock()
		s.Stats.Accepted.Add(1)

		_ = serveSession(req.Context(), sess, ws)
	})
}

// LocalCount 返回本副本上的会话数（含正在升级的占位）。
func (s *Server) LocalCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.local)
}

// LocalIDs 返回本副本上已建立的会话与建立时间。
func (s *Server) LocalIDs() map[tunnel.ClusterID]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[tunnel.ClusterID]time.Time, len(s.local))
	for id, ls := range s.local {
		if ls.sess != nil {
			out[id] = ls.since
		}
	}
	return out
}

// CloseSession 主动关闭本副本上集群 id 的会话（重新均衡、故障注入）。返回是否关闭了。
func (s *Server) CloseSession(id tunnel.ClusterID) bool {
	s.mu.Lock()
	ls := s.local[id]
	var c io.Closer
	if ls != nil {
		switch {
		case ls.conn != nil:
			c = ls.conn
		case ls.ws != nil:
			c = ls.ws
		}
	}
	s.mu.Unlock()
	if c == nil {
		return false
	}
	_ = c.Close()
	return true
}

func (s *Server) localSess(id tunnel.ClusterID) *remotedialer.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ls := s.local[id]; ls != nil {
		return ls.sess
	}
	return nil
}

// Connected 实现 tunnel.SessionRegistry：本副本或 peer 上有会话。
func (s *Server) Connected(id tunnel.ClusterID) bool {
	return s.localSess(id) != nil || s.peers.holder(id) != ""
}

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
	var c net.Conn
	var err error
	if sess := s.localSess(id); sess != nil {
		c, err = sess.Dial(ctx, "tcp", addr)
	} else if link, peer := s.peers.linkFor(id); link != nil {
		s.Stats.DialViaPeer.Add(1)
		c, err = link.Dial(ctx, string(id)+"::tcp", addr)
		if err != nil {
			err = fmt.Errorf("via peer %s: %w", peer, err)
		}
	} else {
		s.Stats.DialNoSession.Add(1)
		return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
	}
	if err != nil {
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
	if !c.s.Connected(c.id) {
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
