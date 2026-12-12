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
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rancher/remotedialer"

	"matrspace.com/matrspace/internal/tunnel"
)

// PseudoAddr 是 agent 唯一放行的拨号地址：网关经会话只拨它，agent 的连接授权回调只放行它，隧道因此不能被
// 用来访问成员集群网络里的其他地址（RFC 0002 §9.2；多集群规格 §6“隧道”）。
const PseudoAddr = "agent.invalid:443"

// DefaultStaleAfter 是判定旧会话已死的心跳间隔：remotedialer 的等待上限（60 秒，RFC 0002 §9.3）。
const DefaultStaleAfter = remotedialer.PingWaitDuration

const (
	upgradeHandshakeTimeout = 5 * time.Second
	watchBuffer             = 16
)

// ReasonDuplicateSession 是重复会话被拒绝时 409 响应体里的原因（多集群规格 MC-07）。
const ReasonDuplicateSession = "DuplicateSession"

// ErrShuttingDown 表示本副本正在退出，不再接受新会话。
var ErrShuttingDown = errors.New("tunnel: gateway replica is shutting down")

// Authenticator 返回发起隧道请求的 agent 的集群 ID。网关的机器面认证中间件（多集群规格 MC-06）已经核对过
// 客户端证书链、身份与吊销，并把身份放进请求上下文；这里只从上下文取，不重复验链。会话的集群身份只来自
// 这张客户端证书，不看 agent 自报的任何标识（总体设计 4.4）。
type Authenticator func(r *http.Request) (tunnel.ClusterID, error)

// Options 是网关一侧隧道服务端的参数。
type Options struct {
	// ReplicaID 是本副本的名字（Pod 名），用于日志与 peer 链路。
	ReplicaID string
	// Authenticate 取 agent 的集群 ID。必填。
	Authenticate Authenticator
	// StaleAfter 是旧会话多久没有心跳（ping 或 pong）就视为已死、让位给同一身份的新连接；为 0 时取 60 秒。
	StaleAfter time.Duration
	// Peer 是副本之间 peer 链路的参数；为空（没有证书）时不启用 peering（v0.3.0 默认单副本，决定 G10）。
	Peer PeerOptions
	// Metrics 是注册指标的地方；为空时不注册。
	Metrics prometheus.Registerer
	Log     logr.Logger
}

// Server 是网关一侧的隧道服务端，实现 tunnel.Tunnel（RFC 0002 §9.1–§9.3，决定 B-1、B-2）：
//
//   - AgentHandler 处理公共端口上的 /agent/v1/tunnel：升级 WebSocket，用 NewClientSessionWithDialer 包成
//     remotedialer 会话，换掉库的 ping、pong 处理函数（wsconn.go）；网关一侧的会话拒绝 agent 发起的拨号；
//   - 同一集群 ID 已有活着的会话（本副本或 peer 上）时拒绝新连接（409 DuplicateSession）；旧会话超过
//     StaleAfter 没有心跳则视为已死，关掉它、接受新的（RFC 0002 §9.3）；
//   - Dial 只拨 PseudoAddr；返回的连接在会话断开后读写报 tunnel.ErrSessionLost；本副本没有该会话时经
//     peer 链路拨到持有它的副本（peer.go）。
type Server struct {
	o       Options
	m       *serverMetrics
	peers   *peerSet
	clock   func() time.Time
	handled sync.WaitGroup // 在途的 AgentHandler 与 PeerHandler

	warnNoWriteTimeout sync.Once

	// testAfterUpgrade 只用于测试：在升级完成、登记会话之前调用（制造“升级途中 peer 登记了同一集群”的时序）。
	testAfterUpgrade atomic.Pointer[func(tunnel.ClusterID)]

	mu       sync.Mutex
	closing  bool
	local    map[tunnel.ClusterID]*localSession
	subs     map[chan regEvent]struct{}   // 订阅本副本会话登记的 peer（peer.go）
	incoming map[*websocket.Conn]struct{} // 别的副本连进来的 peer 链路
	wmu      sync.Mutex                   // 只保护 watchers；持有它时不取任何别的锁
	watchers map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}
}

var _ tunnel.Tunnel = (*Server)(nil)

// localSession 是本副本上一个集群的会话。升级完成前 ws 与 sess 为 nil：此时只占位，用来拒绝并发的重复
// 登记。
type localSession struct {
	id       tunnel.ClusterID
	since    time.Time
	conns    *connSet
	lastBeat atomic.Int64 // 最后一次收到 ping 或 pong 的时刻（Unix 纳秒）

	// 以下由 Server.mu 保护。
	ws          *websocket.Conn
	sess        *remotedialer.Session
	doomed      bool   // 升级完成之前就被要求关闭
	closeReason string // 由服务端关闭时的原因（指标）
}

func (ls *localSession) beat() { ls.lastBeat.Store(time.Now().UnixNano()) }

// NewServer 返回隧道服务端。
func NewServer(o Options) (*Server, error) {
	if o.Authenticate == nil {
		return nil, errors.New("tunnel: remote server needs an authenticator")
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = DefaultStaleAfter
	}
	quietLibrary()
	s := &Server{
		o:        o,
		clock:    time.Now,
		local:    map[tunnel.ClusterID]*localSession{},
		subs:     map[chan regEvent]struct{}{},
		incoming: map[*websocket.Conn]struct{}{},
		watchers: map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}{},
	}
	s.peers = newPeerSet(s, o.Peer)
	s.m = newServerMetrics(o.Metrics,
		func() float64 { return float64(len(s.LocalSessions())) },
		func() float64 { return float64(s.peers.upLinks()) })
	return s, nil
}

// denyConnect 是网关一侧会话的连接授权：不接受 agent 发起的拨号。remotedialer 收到不被授权的拨号时结束
// 整个会话，所以一个试图经隧道访问 hub 网络的 agent 会被断开。
func denyConnect(string, string) bool { return false }

func newUpgrader() *websocket.Upgrader {
	return &websocket.Upgrader{
		HandshakeTimeout: upgradeHandshakeTimeout,
		// agent 从不发 Origin，浏览器发起的 WebSocket 一定带。拒绝带 Origin 的请求：装了 agent 证书的
		// 浏览器不能被跨站页面借去建隧道。
		CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" },
	}
}

// writeReason 写 {"reason": …} 形式的拒绝（多集群规格 §6“机器端点拒绝”）。
func writeReason(w http.ResponseWriter, status int, reason, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Reason  string `json:"reason"`
		Message string `json:"message,omitempty"`
	}{reason, message})
}

// AgentHandler 处理公共端口上的 GET /agent/v1/tunnel（多集群规格 MC-06 的机器端点表）。
func (s *Server) AgentHandler() http.Handler {
	up := newUpgrader()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !websocket.IsWebSocketUpgrade(req) {
			http.Error(w, "websocket upgrade required", http.StatusBadRequest)
			return
		}
		id, err := s.o.Authenticate(req)
		// 集群 ID 还要照原样写进 peer 链路上按行分隔的会话登记（"+ <ID>\n"），所以字符集在这里再核对一遍，
		// 不依赖认证中间件给出的值一定合规。
		if err != nil || !clusterIDRE.MatchString(string(id)) {
			s.m.rejected.WithLabelValues(rejectUnauthenticated).Inc()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ls, stale, where, err := s.claim(id)
		switch {
		case errors.Is(err, ErrShuttingDown):
			s.m.rejected.WithLabelValues(rejectShuttingDown).Inc()
			w.Header().Set("Retry-After", "1")
			http.Error(w, "gateway replica is shutting down", http.StatusServiceUnavailable)
			return
		case err != nil:
			s.m.rejected.WithLabelValues(rejectDuplicate).Inc()
			s.o.Log.Info("Rejected a duplicate tunnel session; the agent private key may have been copied",
				"cluster", id, "existingOn", where, "remoteAddr", req.RemoteAddr)
			writeReason(w, http.StatusConflict, ReasonDuplicateSession,
				"another live tunnel session holds this cluster identity")
			return
		}
		defer s.handled.Done()
		if stale != nil {
			s.o.Log.Info("Replaced a tunnel session that had no heartbeat", "cluster", id,
				"staleAfter", s.o.StaleAfter, "remoteAddr", req.RemoteAddr)
			_ = stale.Close()
		}

		var (
			ws   *websocket.Conn
			sess *remotedialer.Session
		)
		established := false
		defer func() {
			s.mu.Lock()
			s.dropLocked(ls)
			reason := ls.closeReason
			s.mu.Unlock()
			// 先关底层连接，再关会话：Session.Close 给每条流发 Error 消息，连接已关时立即失败，
			// 不会在一条半死的连接上每条流等 5 秒。Session.Close 与 Serve 在同一个协程里（上游 #269）。
			if ws != nil {
				_ = ws.Close()
			}
			if sess != nil {
				sess.Close()
			}
			ls.conns.sever()
			if established {
				if reason == "" {
					reason = closeEnded
				}
				s.m.closed.WithLabelValues(reason).Inc()
				s.o.Log.Info("Tunnel session ended", "cluster", id, "reason", reason,
					"duration", time.Since(ls.since).Round(time.Second))
			}
		}()

		ws, err = up.Upgrade(w, req, nil)
		if err != nil {
			s.m.rejected.WithLabelValues(rejectUpgrade).Inc()
			return // Upgrade 已经写了错误响应
		}
		ws.SetReadLimit(maxTunnelMessage)
		if !enableWriteTimeout(ws.NetConn(), s.m.writeTimeouts.Inc) {
			s.m.noWriteTimeout.Inc()
			s.warnNoWriteTimeout.Do(func() {
				s.o.Log.Info("Tunnel listener is not wrapped by remote.WrapListener; tunnel writes have no timeout")
			})
		}
		sess = remotedialer.NewClientSessionWithDialer(denyConnect, ws, nil)
		installHandlers(ws, ls.beat)
		if hook := s.testAfterUpgrade.Load(); hook != nil {
			(*hook)(id)
		}
		if ok, peer := s.establish(ls, ws, sess); !ok {
			if peer != "" {
				s.m.rejected.WithLabelValues(rejectDuplicate).Inc()
				s.o.Log.Info("Rejected a duplicate tunnel session registered on a peer during the upgrade; the agent private key may have been copied",
					"cluster", id, "existingOn", "peer "+peer, "remoteAddr", req.RemoteAddr)
			}
			return
		}
		established = true
		s.m.accepted.Inc()
		s.o.Log.Info("Tunnel session established", "cluster", id, "remoteAddr", req.RemoteAddr)
		_, _ = sess.Serve(req.Context())
	})
}

// claim 为 id 占位。已有活着的会话时返回错误（where 说明在哪）；旧会话已死时把它摘掉，交给调用方关闭。
// 成功时 s.handled 加一，调用方结束时减一。
func (s *Server) claim(id tunnel.ClusterID) (ls *localSession, stale *websocket.Conn, where string, err error) {
	now := s.clock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, nil, "", ErrShuttingDown
	}
	if old := s.local[id]; old != nil {
		if old.ws == nil || now.Sub(time.Unix(0, old.lastBeat.Load())) <= s.o.StaleAfter {
			return nil, nil, "local", errors.New("duplicate session")
		}
		old.closeReason = closeStale
		stale = old.ws
		s.dropLocked(old)
	} else if holder := s.peers.holder(id); holder != "" {
		return nil, nil, "peer " + holder, errors.New("duplicate session")
	}
	ls = &localSession{id: id, since: now, conns: newConnSet()}
	ls.lastBeat.Store(now.UnixNano())
	s.local[id] = ls
	s.handled.Add(1)
	return ls, stale, "", nil
}

// establish 在升级完成后登记会话；占位已被摘掉或被要求关闭时返回 false。升级途中某个 peer 登记了同一集群、
// 而按副本名本副本应当让位时（yieldsTo）也返回 false，peer 为那个 peer；不让位时照常登记，由对方在收到本副本的
// 登记后关掉它的会话（peerClaims）。
func (s *Server) establish(ls *localSession, ws *websocket.Conn, sess *remotedialer.Session) (ok bool, peer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.local[ls.id] != ls || ls.doomed {
		return false, ""
	}
	if holder := s.peers.holder(ls.id); holder != "" && s.yieldsTo(holder) {
		s.dropLocked(ls)
		return false, holder
	}
	ls.ws, ls.sess = ws, sess
	s.notify(ls.id, tunnel.SessionConnected)
	s.publishLocked(regEvent{op: '+', id: ls.id})
	return true, ""
}

// dropLocked 把仍在登记表里的 ls 摘掉：此后 Dial 不再用它、新拨的连接登记不进来（ErrSessionLost），已建立的
// 会话发出断开事件。关闭连接由调用方在锁外做。
func (s *Server) dropLocked(ls *localSession) {
	if s.local[ls.id] != ls {
		return
	}
	delete(s.local, ls.id)
	ls.conns.markLost()
	if ls.ws != nil {
		s.notify(ls.id, tunnel.SessionDisconnected)
		s.publishLocked(regEvent{op: '-', id: ls.id})
	}
}

// LocalSessions 返回本副本上已建立的会话与建立时间（实现 inner.LocalSessions）。
func (s *Server) LocalSessions() map[tunnel.ClusterID]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[tunnel.ClusterID]time.Time, len(s.local))
	for id, ls := range s.local {
		if ls.ws != nil {
			out[id] = ls.since
		}
	}
	return out
}

// CloseSession 关闭本副本上集群 id 的会话，返回是否有会话被关闭。网关在集群的证书被吊销、进入删除或出现
// ClusterIDConflict 时调用（多集群规格 MC-06“连接跟踪”）。返回之后 Dial 不再经这个会话，已拨出的连接
// 读写报 ErrSessionLost；agent 照常退避重连，由认证决定是否再接受。
func (s *Server) CloseSession(id tunnel.ClusterID) bool {
	return s.closeSession(id, nil, closeRequest)
}

// CloseSessionStartedAt 关闭集群 id 的会话，仅当它的建立时间仍是 since（实现 inner.LocalSessions，供探测用：
// 不会误关 agent 重连之后的新会话）。
func (s *Server) CloseSessionStartedAt(id tunnel.ClusterID, since time.Time) bool {
	return s.closeSession(id, &since, closeProbe)
}

func (s *Server) closeSession(id tunnel.ClusterID, since *time.Time, reason string) bool {
	s.mu.Lock()
	ls := s.local[id]
	if ls == nil || (since != nil && !ls.since.Equal(*since)) {
		s.mu.Unlock()
		return false
	}
	if ls.ws == nil {
		// 还在升级：让它升级完成后直接结束。
		ls.doomed = true
		s.mu.Unlock()
		return true
	}
	ls.closeReason = reason
	ws := ls.ws
	s.dropLocked(ls)
	s.mu.Unlock()
	_ = ws.Close() // 会话的协程随之结束，在那里关闭会话与已拨出的连接
	return true
}

// Shutdown 关闭本副本上的全部会话与 peer 链路，不再接受新会话（滚动升级时 agent 带抖动退避重连到其他副本，
// RFC 0002 §9.3），并等它们的处理器结束，至多到 ctx 取消。
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	var wss []*websocket.Conn
	for _, ls := range s.local {
		if ls.ws == nil {
			ls.doomed = true
			continue
		}
		ls.closeReason = closeShutdown
		wss = append(wss, ls.ws)
		s.dropLocked(ls)
	}
	for ws := range s.incoming {
		wss = append(wss, ws)
	}
	s.mu.Unlock()
	s.peers.removeAll()
	for _, ws := range wss {
		_ = ws.Close()
	}
	done := make(chan struct{})
	go func() { s.handled.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Connected 实现 tunnel.SessionRegistry：本副本或某个 peer 上有该集群的会话。
func (s *Server) Connected(id tunnel.ClusterID) bool {
	s.mu.Lock()
	ls := s.local[id]
	local := ls != nil && ls.ws != nil
	s.mu.Unlock()
	return local || s.peers.holder(id) != ""
}

// Watch 实现 tunnel.SessionRegistry：本副本或 peer 上该集群的会话建立或断开时通知。通道有缓冲，读得太慢
// 时多出的事件被丢弃；ctx 取消后通道关闭。
func (s *Server) Watch(ctx context.Context, id tunnel.ClusterID) <-chan tunnel.SessionEvent {
	ch := make(chan tunnel.SessionEvent, watchBuffer)
	s.wmu.Lock()
	if s.watchers[id] == nil {
		s.watchers[id] = map[chan tunnel.SessionEvent]struct{}{}
	}
	s.watchers[id][ch] = struct{}{}
	s.wmu.Unlock()
	go func() {
		<-ctx.Done()
		s.wmu.Lock()
		delete(s.watchers[id], ch)
		if len(s.watchers[id]) == 0 {
			delete(s.watchers, id)
		}
		close(ch)
		s.wmu.Unlock()
	}()
	return ch
}

// notify 通知订阅了 id 的 Watch。可以在持有 s.mu 或 peerSet.mu 时调用（wmu 是最内层的锁）。
func (s *Server) notify(id tunnel.ClusterID, t tunnel.SessionEventType) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for ch := range s.watchers[id] {
		select {
		case ch <- tunnel.SessionEvent{Cluster: id, Type: t}:
		default:
		}
	}
}

// Dial 实现 tunnel.Dialer：经本副本的会话，或经 peer 链路经持有会话的副本，拨到集群 id 的 agent 端点。
// 错误分三类（RFC 0002 §9.1）：哪里都没有会话 → tunnel.ErrNoSession；会话在、拨号失败 →
// tunnel.ErrDialFailed；拨号途中会话断开 → tunnel.ErrSessionLost。
func (s *Server) Dial(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	return s.dial(ctx, id, PseudoAddr)
}

// dial 拨 addr。产品代码只拨 PseudoAddr；测试用它核对 agent 的连接授权回调。
func (s *Server) dial(ctx context.Context, id tunnel.ClusterID, addr string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c, ok, err := s.dialLocal(ctx, id, addr); ok {
		return c, err
	}
	if c, ok, err := s.dialPeer(ctx, id, addr); ok {
		return c, err
	}
	s.m.dials.WithLabelValues("none", dialNoSession).Inc()
	return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
}

// dialLocal 经本副本上的会话拨号；本副本没有该会话时 ok 为 false。
func (s *Server) dialLocal(ctx context.Context, id tunnel.ClusterID, addr string) (net.Conn, bool, error) {
	s.mu.Lock()
	ls := s.local[id]
	var sess *remotedialer.Session
	if ls != nil {
		sess = ls.sess
	}
	s.mu.Unlock()
	if sess == nil {
		return nil, false, nil
	}
	c, err := s.dialVia(ctx, sess, ls.conns, id, "tcp", addr, false)
	s.m.dials.WithLabelValues("local", dialResult(err)).Inc()
	return c, true, err
}

// dialVia 经 sess 拨号并把连接登记进 set。
func (s *Server) dialVia(ctx context.Context, sess *remotedialer.Session, set *connSet, id tunnel.ClusterID, proto, addr string, viaPeer bool) (net.Conn, error) {
	raw, err := sess.Dial(ctx, proto, addr)
	if err != nil {
		// 下层错误只带文本、不放进错误链：分类只看哨兵错误（RFC 0002 §9.1 的三类）。
		switch {
		case set.lost():
			return nil, fmt.Errorf("%w: %s: %s", tunnel.ErrSessionLost, id, err.Error())
		case ctx.Err() != nil:
			return nil, ctx.Err()
		default:
			return nil, fmt.Errorf("%w: %s: %s", tunnel.ErrDialFailed, id, err.Error())
		}
	}
	tc := &trackedConn{Conn: raw, set: set, id: id, viaPeer: viaPeer}
	if !set.add(tc) {
		_ = raw.Close()
		return nil, fmt.Errorf("%w: %s", tunnel.ErrSessionLost, id)
	}
	return tc, nil
}

func dialResult(err error) string {
	switch {
	case err == nil:
		return dialOK
	case errors.Is(err, tunnel.ErrSessionLost):
		return dialSessionLost
	case errors.Is(err, tunnel.ErrNoSession):
		return dialNoSession
	default:
		return dialFailed
	}
}
