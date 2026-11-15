package rdtunnel

// peering（RFC 0002 §9.3）由包装层实现，不用库的 Server.AddPeer。原因：库的 peer 拨号写死了一个
// InsecureSkipVerify 的 websocket.Dialer，而且库的 peer 会话同样装着有竞争的 ping、pong 处理函数。
//
// 链路：每个副本向每个 peer 主动建一条 wss://<peer 地址>/peer/v1/link（双向 TLS，matr:gateway 证书，
// 校验对方链到网关 CA），两端都用 NewClientSessionWithDialer 包成会话并换掉处理函数。
//   - 主动方经自己建的链路拨号：协议写成 "<集群 ID>::tcp"（与库的 peer 写法相同），被动方的拨号函数
//     只拨本副本上的会话，不再转给第三个副本。
//   - 会话登记：主动方经链路拨一个特殊地址 registry，被动方先送出本副本全部会话（"+ <ID>"），之后
//     逐条送出增减。链路断开时清掉这个 peer 的登记。
//
// peer 端点只在 Pod 网络上监听（原型里是回环上的独立端口），公共端口上没有 peer 认证，所以也不需要
// remotedialer 的共享令牌。

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"
	"github.com/sirupsen/logrus"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

const registryProto = "matr-registry"

// PeerLinkPath 是 peer 端口上链路的路径。
const PeerLinkPath = "/peer/v1/link"

type regEvent struct {
	op byte // '+' 或 '-'
	id tunnel.ClusterID
}

// publishLocked 把本副本的会话增减送给全部订阅方。订阅方跟不上时断开它（它会重新订阅并拿到全量）。
func (s *Server) publishLocked(ev regEvent) {
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
			delete(s.subs, ch)
			close(ch)
			s.Stats.RegistryDrops.Add(1)
		}
	}
}

// subscribe 返回一条字节流：先是本副本的全部会话，然后是增减。
func (s *Server) subscribe() (net.Conn, error) {
	a, b := net.Pipe()
	ch := make(chan regEvent, 4096)
	s.mu.Lock()
	snap := make([]tunnel.ClusterID, 0, len(s.local))
	for id, ls := range s.local {
		if ls.sess != nil {
			snap = append(snap, id)
		}
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()

	go func() {
		defer a.Close()
		defer func() {
			s.mu.Lock()
			if _, ok := s.subs[ch]; ok {
				delete(s.subs, ch)
				close(ch)
			}
			s.mu.Unlock()
		}()
		closed := make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, a); close(closed) }()
		bw := bufio.NewWriter(a)
		for _, id := range snap {
			fmt.Fprintf(bw, "+ %s\n", id)
		}
		if bw.Flush() != nil {
			return
		}
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					return
				}
				fmt.Fprintf(bw, "%c %s\n", ev.op, ev.id)
				if len(ch) == 0 && bw.Flush() != nil {
					return
				}
			case <-closed:
				return
			}
		}
	}()
	return b, nil
}

// peerAuth 是被动方链路会话的连接授权：只放行拨到本副本会话的伪地址，与会话登记的订阅。
func peerAuth(proto, address string) bool {
	if proto == registryProto {
		return address == registryProto
	}
	_, p, ok := strings.Cut(proto, "::")
	return ok && p == "tcp" && (address == PseudoAddr || address == PseudoAddrPlain)
}

// peerDial 是被动方链路会话的拨号函数。
func (s *Server) peerDial(ctx context.Context, proto, address string) (net.Conn, error) {
	if proto == registryProto {
		return s.subscribe()
	}
	id, _, _ := strings.Cut(proto, "::")
	sess := s.localSess(tunnel.ClusterID(id))
	if sess == nil {
		return nil, fmt.Errorf("%w: %s on %s", tunnel.ErrNoSession, id, s.ReplicaID)
	}
	s.Stats.PeerServed.Add(1)
	return sess.Dial(ctx, "tcp", address)
}

// PeerHandler 处理 peer 端口（只在 Pod 网络上监听、要求 matr:gateway 客户端证书）上的链路。
func (s *Server) PeerHandler() http.Handler {
	up := upgrader()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.TLS == nil || len(req.TLS.VerifiedChains) == 0 ||
			req.TLS.VerifiedChains[0][0].Subject.CommonName != pki.GatewayCN {
			http.Error(w, "peer requires matr:gateway certificate", http.StatusForbidden)
			return
		}
		if req.URL.Path != PeerLinkPath {
			http.NotFound(w, req)
			return
		}
		conn, _ := req.Context().Value(keyConn).(net.Conn)
		if !enableWriteTimeout(conn) {
			s.Stats.NoWriteTO.Add(1)
		}
		ws, err := up.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		sess := remotedialer.NewClientSessionWithDialer(peerAuth, ws, s.peerDial)
		installHandlers(ws)
		s.Stats.PeerLinksIn.Add(1)
		_ = serveSession(req.Context(), sess, ws)
	})
}

// peerSet 是本副本主动建的链路与从它们得到的会话登记。
type peerSet struct {
	s       *Server
	tlsConf *tls.Config

	mu      sync.Mutex
	links   map[string]*peerLink
	holders map[tunnel.ClusterID]map[string]struct{}
}

type peerLink struct {
	id, addr string
	cancel   context.CancelFunc
	sess     *remotedialer.Session // 链路可用（登记已订阅）时非 nil；由 peerSet.mu 保护
	clusters map[tunnel.ClusterID]struct{}
}

func newPeerSet(s *Server, cert tls.Certificate, gwCAs *x509.CertPool) *peerSet {
	return &peerSet{
		s: s,
		tlsConf: &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      gwCAs,
			ServerName:   "gateway.v03.test",
			MinVersion:   tls.VersionTLS13,
		},
		links:   map[string]*peerLink{},
		holders: map[tunnel.ClusterID]map[string]struct{}{},
	}
}

// AddPeer 登记 peer id（addr 是它的 peer 端口）并开始维持到它的链路。
func (s *Server) AddPeer(ctx context.Context, id, addr string) {
	ps := s.peers
	ctx, cancel := context.WithCancel(ctx)
	l := &peerLink{id: id, addr: addr, cancel: cancel, clusters: map[tunnel.ClusterID]struct{}{}}
	ps.mu.Lock()
	if old := ps.links[id]; old != nil {
		old.cancel()
	}
	ps.links[id] = l
	ps.mu.Unlock()
	go ps.run(ctx, l)
}

// RemovePeer 撤销 peer id。
func (s *Server) RemovePeer(id string) {
	ps := s.peers
	ps.mu.Lock()
	l := ps.links[id]
	delete(ps.links, id)
	ps.mu.Unlock()
	if l != nil {
		l.cancel()
	}
}

// PeerStatus 返回每个 peer 链路是否可用与它登记的会话数。
func (s *Server) PeerStatus() map[string]int {
	ps := s.peers
	ps.mu.Lock()
	defer ps.mu.Unlock()
	out := map[string]int{}
	for id, l := range ps.links {
		if l.sess == nil {
			out[id] = -1
		} else {
			out[id] = len(l.clusters)
		}
	}
	return out
}

func (ps *peerSet) holder(id tunnel.ClusterID) string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for p := range ps.holders[id] {
		return p
	}
	return ""
}

func (ps *peerSet) linkFor(id tunnel.ClusterID) (*remotedialer.Session, string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for p := range ps.holders[id] {
		if l := ps.links[p]; l != nil && l.sess != nil {
			return l.sess, p
		}
	}
	return nil, ""
}

func (ps *peerSet) setLocked(l *peerLink, id tunnel.ClusterID, on bool) {
	if on {
		l.clusters[id] = struct{}{}
		if ps.holders[id] == nil {
			ps.holders[id] = map[string]struct{}{}
		}
		ps.holders[id][l.id] = struct{}{}
		return
	}
	delete(l.clusters, id)
	if h := ps.holders[id]; h != nil {
		delete(h, l.id)
		if len(h) == 0 {
			delete(ps.holders, id)
		}
	}
}

func (ps *peerSet) clear(l *peerLink) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for id := range l.clusters {
		ps.setLocked(l, id, false)
	}
	l.sess = nil
}

func (ps *peerSet) run(ctx context.Context, l *peerLink) {
	delay := 500 * time.Millisecond
	for ctx.Err() == nil {
		up, err := ps.connectOnce(ctx, l)
		if ctx.Err() != nil {
			return
		}
		if up >= 30*time.Second {
			delay = 500 * time.Millisecond
		}
		logrus.Warnf("rdtunnel: peer link %s -> %s ended after %s: %v", ps.s.ReplicaID, l.id, up.Round(time.Millisecond), err)
		d := time.Duration(float64(delay) * (0.5 + rand.Float64()*0.5))
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
		if delay < 5*time.Second {
			delay *= 2
		}
	}
}

// connectOnce 建一条链路并读它的会话登记，直到链路断开。返回链路可用的时长。
func (ps *peerSet) connectOnce(ctx context.Context, l *peerLink) (time.Duration, error) {
	d := websocket.Dialer{
		TLSClientConfig:  ps.tlsConf.Clone(),
		HandshakeTimeout: 10 * time.Second,
		NetDialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			n, err := (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 5 * time.Second}).DialContext(dctx, network, addr)
			if err != nil {
				return nil, err
			}
			return newWriteTimeoutConn(n), nil
		},
	}
	ws, _, err := d.DialContext(ctx, "wss://"+l.addr+PeerLinkPath, nil)
	if err != nil {
		return 0, err
	}
	sess := remotedialer.NewClientSessionWithDialer(denyConnect, ws, nil)
	installHandlers(ws)
	serveDone := make(chan error, 1)
	go func() { serveDone <- serveSession(ctx, sess, ws) }()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()

	rc, err := sess.Dial(ctx, registryProto, registryProto)
	if err != nil {
		_ = ws.Close()
		<-serveDone
		return 0, fmt.Errorf("registry: %w", err)
	}
	t0 := time.Now()
	ps.mu.Lock()
	if ps.links[l.id] == l {
		l.sess = sess
	}
	ps.mu.Unlock()

	br := bufio.NewReader(rc)
	for {
		line, rerr := br.ReadString('\n')
		if rerr != nil {
			err = rerr
			break
		}
		op, id, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || (op != "+" && op != "-") {
			err = errors.New("bad registry line: " + line)
			break
		}
		ps.mu.Lock()
		ps.setLocked(l, tunnel.ClusterID(id), op == "+")
		ps.mu.Unlock()
	}
	up := time.Since(t0)
	ps.clear(l)
	_ = rc.Close()
	_ = ws.Close()
	if serr := <-serveDone; serr != nil && err == io.EOF {
		err = serr
	}
	return up, err
}
