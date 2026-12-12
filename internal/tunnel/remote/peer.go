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

// peering（RFC 0002 §9.3，决定 B-2）由包装层实现，不用库的 Server.AddPeer：库的 peer 拨号写死了一个
// InsecureSkipVerify 的 websocket.Dialer，不能带客户端证书、不能校验对方，而且库的 peer 会话同样装着有竞争
// 的 ping、pong 处理函数。
//
// 链路：每个副本向每个 peer 主动建一条 wss://<peer 地址>/peer/v1/link（双向 TLS，两端都出示 matr:gateway
// 隧道证书，并核对对方链到网关中间 CA、URI 主体备用名恰为 matr:gateway，决定 K-75），两端都用
// NewClientSessionWithDialer 包成会话并换掉处理函数。
//
//   - 主动方经自己建的链路拨号：协议写成 "<集群 ID>::tcp"（与库的 peer 写法相同），被动方的拨号函数只拨
//     本副本上的会话，不再转给第三个副本。
//   - 会话登记：主动方经链路拨一个特殊地址 matr-registry，被动方先送出本副本全部会话（"+ <ID>"），之后
//     逐条送出增减（"- <ID>"）。链路断开时清掉这个 peer 的登记。
//
// peer 端点是只在 Pod 网络上监听的独立端口（--peer-bind-address，chart 默认关；NetworkPolicy 只放行网关
// 自己的 Pod），公共端口上没有任何 peer 认证，所以也不需要 remotedialer 的共享令牌。v0.3.0 单副本
// （决定 R-4、G10），这部分随包装层维护、单元测试覆盖，默认不启用。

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
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rancher/remotedialer"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/inner"
)

// PeerLinkPath 是 peer 端口上链路的路径。
const PeerLinkPath = "/peer/v1/link"

const (
	registryProto = "matr-registry"
	// registryBuffer 是一个订阅方积压的登记事件上限；跟不上时断开它，它重连后重新拿到全量。
	registryBuffer = 4096
	// maxRegistryLine 是登记行的长度上限（"+ " 加 63 个字符的集群 ID 加换行，留出余量）。
	maxRegistryLine = 128
	peerDialTimeout = 5 * time.Second
	peerMinBackoff  = 500 * time.Millisecond
	peerMaxBackoff  = 5 * time.Second
	// peerResetAfter：链路保持这么久之后退避归零。
	peerResetAfter = 30 * time.Second
)

// clusterIDRE 是集群 ID 的字符集（与 internal/pki 的身份格式相同）：小写字母、数字与连字符，1–63 个字符。
var clusterIDRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// PeerOptions 是副本之间 peer 链路的参数。Certificate 与 Trust 都给出时才启用 peering。
type PeerOptions struct {
	// Certificate 返回本副本的隧道证书（matr-gateway-certs/matr-gateway-tunnel-tls，热加载）。它带客户端认证
	// 与服务端认证，peer 链路两端都出示它（决定 K-75）。
	Certificate inner.CertificateSource
	// Trust 返回平台根与网关中间 CA（matr-pki-public）。
	Trust inner.TrustSource
	// Clock 为空时用 time.Now。
	Clock func() time.Time
}

func (o PeerOptions) enabled() bool { return o.Certificate != nil && o.Trust != nil }

func (o PeerOptions) now() time.Time {
	if o.Clock != nil {
		return o.Clock()
	}
	return time.Now()
}

// verify 核对 peer 出示的证书：经网关中间 CA 链到平台根，用途含 usage，URI 主体备用名恰为 matr:gateway。
func (o PeerOptions) verify(certs []*x509.Certificate, usage x509.ExtKeyUsage) error {
	if o.Trust == nil {
		return errors.New("tunnel: peering is not configured")
	}
	t, err := o.Trust()
	if err != nil {
		return fmt.Errorf("tunnel: load peer trust material: %w", err)
	}
	return inner.VerifyPeer(certs, t, o.now(), usage, inner.GatewayURI)
}

func (o PeerOptions) certificate() (*tls.Certificate, error) {
	if o.Certificate == nil {
		return nil, errors.New("tunnel: peering is not configured")
	}
	c, err := o.Certificate()
	if err != nil {
		return nil, err
	}
	if c == nil || len(c.Certificate) == 0 {
		return nil, errors.New("tunnel: gateway tunnel certificate is not available yet")
	}
	return c, nil
}

// PeerServerTLSConfig 返回 peer 端口监听的 TLS 配置：出示本副本的隧道证书，要求对方出示 matr:gateway 证书
// 并在握手里核对（PeerHandler 另核对一遍，不依赖监听配得对不对）。
func PeerServerTLSConfig(o PeerOptions) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{"http/1.1"},
		ClientAuth: tls.RequireAnyClientCert,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return o.certificate()
		},
		VerifyConnection: func(cs tls.ConnectionState) error {
			return o.verify(cs.PeerCertificates, x509.ExtKeyUsageClientAuth)
		},
	}
}

func (o PeerOptions) clientTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{"http/1.1"},
		// 网关隧道证书只带 URI 主体备用名，Go 的主机名校验不认它：关掉内建校验，在 VerifyConnection 里核对。
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			return o.verify(cs.PeerCertificates, x509.ExtKeyUsageServerAuth)
		},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return o.certificate()
		},
	}
}

type regEvent struct {
	op byte // '+' 或 '-'
	id tunnel.ClusterID
}

// parseRegistryLine 解析一行会话登记（不含换行）："+ <集群 ID>" 或 "- <集群 ID>"。
func parseRegistryLine(line string) (regEvent, error) {
	if len(line) < 3 || line[1] != ' ' || (line[0] != '+' && line[0] != '-') {
		return regEvent{}, fmt.Errorf("bad registry line %q", line)
	}
	id := line[2:]
	if !clusterIDRE.MatchString(id) {
		return regEvent{}, fmt.Errorf("bad cluster ID in registry line %q", line)
	}
	return regEvent{op: line[0], id: tunnel.ClusterID(id)}, nil
}

// publishLocked 把本副本的会话增减送给全部订阅方。订阅方跟不上时断开它（它会重新订阅并拿到全量）。
// 调用方持有 s.mu。
func (s *Server) publishLocked(ev regEvent) {
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
			delete(s.subs, ch)
			close(ch)
			s.m.registryDrops.Inc()
		}
	}
}

// subscribe 返回一条字节流：先是本副本的全部会话，然后是增减。
func (s *Server) subscribe() net.Conn {
	a, b := net.Pipe()
	ch := make(chan regEvent, registryBuffer)
	s.mu.Lock()
	snap := make([]tunnel.ClusterID, 0, len(s.local))
	for id, ls := range s.local {
		if ls.ws != nil {
			snap = append(snap, id)
		}
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()

	go func() {
		defer func() { _ = a.Close() }()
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
			_, _ = fmt.Fprintf(bw, "+ %s\n", id)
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
				_, _ = fmt.Fprintf(bw, "%c %s\n", ev.op, ev.id)
				if len(ch) == 0 && bw.Flush() != nil {
					return
				}
			case <-closed:
				return
			}
		}
	}()
	return b
}

// peerAuth 是被动方链路会话的连接授权：只放行拨到本副本会话的伪地址，与会话登记的订阅。
func peerAuth(proto, address string) bool {
	if proto == registryProto {
		return address == registryProto
	}
	id, p, ok := strings.Cut(proto, "::")
	return ok && p == "tcp" && clusterIDRE.MatchString(id) && address == PseudoAddr
}

// peerDial 是被动方链路会话的拨号函数：只拨本副本上的会话。
func (s *Server) peerDial(ctx context.Context, proto, address string) (net.Conn, error) {
	if proto == registryProto {
		return s.subscribe(), nil
	}
	id, _, _ := strings.Cut(proto, "::")
	c, ok, err := s.dialLocal(ctx, tunnel.ClusterID(id), address)
	if !ok {
		return nil, fmt.Errorf("%w: %s on %s", tunnel.ErrNoSession, id, s.o.ReplicaID)
	}
	if err == nil {
		s.m.peerServed.Inc()
	}
	return c, err
}

// PeerHandler 处理 peer 端口上的链路（PeerServerTLSConfig 的监听）。不是 matr:gateway 证书一律 403；
// peer 端口上只有 PeerLinkPath 一个路径。
func (s *Server) PeerHandler() http.Handler {
	up := newUpgrader()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.TLS == nil || s.o.Peer.verify(req.TLS.PeerCertificates, x509.ExtKeyUsageClientAuth) != nil {
			http.Error(w, "peer link requires a matr:gateway certificate", http.StatusForbidden)
			return
		}
		if req.URL.Path != PeerLinkPath {
			http.NotFound(w, req)
			return
		}
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			http.Error(w, "gateway replica is shutting down", http.StatusServiceUnavailable)
			return
		}
		s.handled.Add(1)
		s.mu.Unlock()
		defer s.handled.Done()

		ws, err := up.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		ws.SetReadLimit(maxTunnelMessage)
		if !enableWriteTimeout(ws.NetConn(), s.m.writeTimeouts.Inc) {
			s.m.noWriteTimeout.Inc()
		}
		sess := remotedialer.NewClientSessionWithDialer(peerAuth, ws, s.peerDial)
		installHandlers(ws, nil)
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			_ = ws.Close()
			return
		}
		s.incoming[ws] = struct{}{}
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.incoming, ws)
			s.mu.Unlock()
			_ = ws.Close()
			sess.Close() // 与 Serve 在同一个协程里（上游 #269）
		}()
		_, _ = sess.Serve(req.Context())
	})
}

// peerSet 是本副本主动建的链路与从它们得到的会话登记。
type peerSet struct {
	s *Server
	o PeerOptions

	mu    sync.Mutex
	links map[string]*peerLink
	// holders 按链路对象（不是 peer ID）记谁登记了哪个集群：AddPeer 换地址时新旧两条链路短暂并存，旧链路
	// 退出时只清掉它自己的登记。
	holders map[tunnel.ClusterID]map[*peerLink]struct{}
}

type peerLink struct {
	id, addr string
	cancel   context.CancelFunc
	done     chan struct{}
	// 以下由 peerSet.mu 保护。
	cur      *linkConn // 链路可用（登记已订阅）时非空
	clusters map[tunnel.ClusterID]struct{}
}

// linkConn 是链路的一次连接：remotedialer 会话与经它拨出的连接。
type linkConn struct {
	sess  *remotedialer.Session
	conns *connSet
}

func newPeerSet(s *Server, o PeerOptions) *peerSet {
	return &peerSet{s: s, o: o, links: map[string]*peerLink{}, holders: map[tunnel.ClusterID]map[*peerLink]struct{}{}}
}

// AddPeer 登记 peer id（addr 是它的 peer 端口，host:port）并开始维持到它的链路，直到 RemovePeer、Shutdown
// 或 ctx 取消。已有同名 peer 时换成新地址。
func (s *Server) AddPeer(ctx context.Context, id, addr string) error {
	if !s.o.Peer.enabled() {
		return errors.New("tunnel: peering is not configured")
	}
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		return ErrShuttingDown
	}
	ps := s.peers
	ctx, cancel := context.WithCancel(ctx)
	l := &peerLink{id: id, addr: addr, cancel: cancel, done: make(chan struct{}), clusters: map[tunnel.ClusterID]struct{}{}}
	ps.mu.Lock()
	old := ps.links[id]
	ps.links[id] = l
	ps.mu.Unlock()
	if old != nil {
		old.cancel()
	}
	go func() {
		defer close(l.done)
		ps.run(ctx, l)
	}()
	return nil
}

// RemovePeer 撤销 peer id，等它的链路结束。
func (s *Server) RemovePeer(id string) {
	ps := s.peers
	ps.mu.Lock()
	l := ps.links[id]
	delete(ps.links, id)
	ps.mu.Unlock()
	if l != nil {
		l.cancel()
		<-l.done
	}
}

// SetPeers 让 peer 集合等于 desired（peer ID → host:port）：多出的撤销，缺的与地址变了的新建。网关按无头
// Service matr-apiserver-peers 的 EndpointSlice 调它（PeersFromEndpointSlices）。
func (s *Server) SetPeers(ctx context.Context, desired map[string]string) error {
	ps := s.peers
	ps.mu.Lock()
	var stale []string
	for id, l := range ps.links {
		if addr, ok := desired[id]; !ok || addr != l.addr {
			stale = append(stale, id)
		}
	}
	var add []string
	for id, addr := range desired {
		if l := ps.links[id]; l == nil || l.addr != addr {
			add = append(add, id)
		}
	}
	ps.mu.Unlock()
	for _, id := range stale {
		s.RemovePeer(id)
	}
	for _, id := range add {
		if err := s.AddPeer(ctx, id, desired[id]); err != nil {
			return err
		}
	}
	return nil
}

// PeerStatus 返回每个 peer 链路登记的会话数；链路不可用时为 -1。
func (s *Server) PeerStatus() map[string]int {
	ps := s.peers
	ps.mu.Lock()
	defer ps.mu.Unlock()
	out := make(map[string]int, len(ps.links))
	for id, l := range ps.links {
		if l.cur == nil {
			out[id] = -1
		} else {
			out[id] = len(l.clusters)
		}
	}
	return out
}

func (ps *peerSet) removeAll() {
	ps.mu.Lock()
	links := ps.links
	ps.links = map[string]*peerLink{}
	ps.mu.Unlock()
	for _, l := range links {
		l.cancel()
	}
	for _, l := range links {
		<-l.done
	}
}

func (ps *peerSet) upLinks() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	n := 0
	for _, l := range ps.links {
		if l.cur != nil {
			n++
		}
	}
	return n
}

// holder 返回登记了 id 的一个 peer；没有时为空。
func (ps *peerSet) holder(id tunnel.ClusterID) string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for l := range ps.holders[id] {
		return l.id
	}
	return ""
}

// linkFor 返回经它能拨到集群 id 的链路连接：优先仍在 peer 集合里的链路。
func (ps *peerSet) linkFor(id tunnel.ClusterID) *linkConn {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	var fallback *linkConn
	for l := range ps.holders[id] {
		if l.cur == nil {
			continue
		}
		if ps.links[l.id] == l {
			return l.cur
		}
		fallback = l.cur
	}
	return fallback
}

// setLocked 记下 peer l 上 id 的增减；id 是否“在某个 peer 上”因此变化时通知 Watch。
func (ps *peerSet) setLocked(l *peerLink, id tunnel.ClusterID, on bool) {
	before := len(ps.holders[id]) > 0
	if on {
		l.clusters[id] = struct{}{}
		if ps.holders[id] == nil {
			ps.holders[id] = map[*peerLink]struct{}{}
		}
		ps.holders[id][l] = struct{}{}
	} else {
		delete(l.clusters, id)
		if h := ps.holders[id]; h != nil {
			delete(h, l)
			if len(h) == 0 {
				delete(ps.holders, id)
			}
		}
	}
	switch after := len(ps.holders[id]) > 0; {
	case after && !before:
		ps.s.notify(id, tunnel.SessionConnected)
	case !after && before:
		ps.s.notify(id, tunnel.SessionDisconnected)
	}
}

// yieldsTo 报告同一集群在本副本与 peer 上各有一个会话时，本副本是否让位（关掉自己的）。两边按同一条规则
// 判定、结论相反：副本名大的一方让位。会话的建立时间是各副本自己的时钟，登记里也不带，不能用来比较。
func (s *Server) yieldsTo(peer string) bool { return s.o.ReplicaID > peer }

// peerClaims 在 peer 登记了集群 id 之后调用。本副本也有 id 的已建立会话时，说明两个副本在登记经链路互通之前
// 各自接受了同一个集群（决定 B-2 要补测的时间窗；同一身份两条会话，疑似私钥被复制，RFC 0002 §9.3）：两边都
// 记日志，按 yieldsTo 让位的一方关掉自己的会话（closed{reason="duplicate"}）。被关掉的 agent 退避重连时，另一个
// 副本的会话还在，它在任何副本上都收到 409 DuplicateSession。
func (s *Server) peerClaims(id tunnel.ClusterID, peer string) {
	s.mu.Lock()
	ls := s.local[id]
	if ls == nil || ls.ws == nil {
		// 没有会话，或还在升级：登记时（establish）再看 peer。
		s.mu.Unlock()
		return
	}
	since := ls.since
	s.mu.Unlock()
	yield := s.yieldsTo(peer)
	s.o.Log.Info("Two gateway replicas hold a tunnel session for the same cluster; the agent private key may have been copied",
		"cluster", id, "peer", peer, "closingLocalSession", yield)
	if yield {
		s.closeSession(id, &since, closeDuplicate)
	}
}

// clear 清掉链路 l 的登记，并让经它拨出的连接此后报 ErrSessionLost。
func (ps *peerSet) clear(l *peerLink, lc *linkConn) {
	ps.mu.Lock()
	for id := range l.clusters {
		ps.setLocked(l, id, false)
	}
	if l.cur == lc {
		l.cur = nil
	}
	ps.mu.Unlock()
	lc.conns.markLost()
}

func (ps *peerSet) run(ctx context.Context, l *peerLink) {
	delay := peerMinBackoff
	for ctx.Err() == nil {
		up, err := ps.connectOnce(ctx, l)
		if ctx.Err() != nil {
			return
		}
		if up >= peerResetAfter {
			delay = peerMinBackoff
		}
		ps.s.o.Log.Info("Peer link ended", "from", ps.s.o.ReplicaID, "to", l.id, "after", up.Round(time.Millisecond), "reason", fmt.Sprint(err))
		d := time.Duration(float64(delay) * (0.5 + rand.Float64()*0.5))
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
		if delay < peerMaxBackoff {
			delay *= 2
		}
	}
}

// dialPeer 经 peer 链路拨到持有集群 id 会话的副本；没有这样的链路时 ok 为 false。
func (s *Server) dialPeer(ctx context.Context, id tunnel.ClusterID, addr string) (net.Conn, bool, error) {
	lc := s.peers.linkFor(id)
	if lc == nil {
		return nil, false, nil
	}
	c, err := s.dialVia(ctx, lc.sess, lc.conns, id, string(id)+"::tcp", addr, true)
	s.m.dials.WithLabelValues("peer", dialResult(err)).Inc()
	return c, true, err
}

// connectOnce 建一条链路并读它的会话登记，直到链路断开。返回链路可用的时长。
func (ps *peerSet) connectOnce(ctx context.Context, l *peerLink) (time.Duration, error) {
	d := websocket.Dialer{
		TLSClientConfig:  ps.o.clientTLSConfig(),
		HandshakeTimeout: 10 * time.Second,
		NetDialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			n, err := (&net.Dialer{Timeout: peerDialTimeout, KeepAlive: peerDialTimeout}).DialContext(dctx, network, addr)
			if err != nil {
				return nil, err
			}
			return newWriteTimeoutConn(n, ps.s.m.writeTimeouts.Inc), nil
		},
	}
	ws, resp, err := d.DialContext(ctx, "wss://"+l.addr+PeerLinkPath, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return 0, err
	}
	ws.SetReadLimit(maxTunnelMessage)
	sess := remotedialer.NewClientSessionWithDialer(denyConnect, ws, nil)
	installHandlers(ws, nil)
	lc := &linkConn{sess: sess, conns: newConnSet()}
	serveDone := make(chan error, 1)
	go func() {
		_, serr := sess.Serve(ctx)
		// 先置位再关会话：Session.Close 以“tunnel disconnect”关闭每条流，被唤醒的读写要已经看得到置位，
		// 错误才归为 ErrSessionLost（与 AgentHandler 先 dropLocked 再关会话同理）。
		lc.conns.markLost()
		_ = ws.Close()
		sess.Close() // 与 Serve 在同一个协程里（上游 #269）
		serveDone <- serr
	}()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()

	rc, err := sess.Dial(ctx, registryProto, registryProto)
	if err != nil {
		_ = ws.Close()
		serr := <-serveDone
		lc.conns.sever()
		return 0, errors.Join(fmt.Errorf("subscribe to peer registry: %w", err), serr)
	}
	t0 := time.Now()
	ps.mu.Lock()
	if ps.links[l.id] == l {
		l.cur = lc
	}
	ps.mu.Unlock()

	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, maxRegistryLine), maxRegistryLine)
	for sc.Scan() {
		ev, perr := parseRegistryLine(sc.Text())
		if perr != nil {
			err = perr
			break
		}
		ps.mu.Lock()
		current := l.cur == lc
		if current {
			ps.setLocked(l, ev.id, ev.op == '+')
		}
		ps.mu.Unlock()
		if current && ev.op == '+' {
			// 锁的顺序是 s.mu 先于 ps.mu，所以放开 ps.mu 之后再看本副本有没有同一集群的会话。
			ps.s.peerClaims(ev.id, l.id)
		}
	}
	if err == nil {
		err = sc.Err()
	}
	if err == nil {
		err = io.EOF
	}
	up := time.Since(t0)
	ps.clear(l, lc)
	_ = rc.Close()
	_ = ws.Close()
	if serr := <-serveDone; serr != nil && errors.Is(err, io.EOF) {
		err = serr
	}
	lc.conns.sever()
	return up, err
}
