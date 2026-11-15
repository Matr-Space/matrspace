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

// Package tunneltest 提供只用于测试的内存隧道：会话是一个接受连接的回调，Dial 用 net.Pipe
// 连到它。它满足 tunnel.Tunnel，供网关、MCP 端点等依赖拨号接口的代码写单元测试，例如
// RFC 0001 §5.3 的“拨号器对集群 A 返回集群 B 的会话”这类故障注入。
//
// 不要在产品代码里使用本包：它没有 mTLS、没有会话身份校验，也不跨进程。
package tunneltest

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
)

const watchBuffer = 16

// InMemory 是内存隧道。零值不可用，用 New 构造。
type InMemory struct {
	mu       sync.Mutex
	sessions map[tunnel.ClusterID]*session
	watchers map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}
}

var _ tunnel.Tunnel = (*InMemory)(nil)

type session struct {
	accept  func(net.Conn)
	conns   map[*conn]struct{}
	cleanup func()
}

// New 返回一个没有任何会话的内存隧道。
func New() *InMemory {
	return &InMemory{
		sessions: map[tunnel.ClusterID]*session{},
		watchers: map[tunnel.ClusterID]map[chan tunnel.SessionEvent]struct{}{},
	}
}

// Connect 为集群登记一个会话：之后对它的 Dial 把连接的另一端交给 accept（在新协程里）。
// 该集群已有会话时返回错误，对应“拒绝重复登记”（总体设计 4.4；RFC 0002 §9.3）。
func (m *InMemory) Connect(id tunnel.ClusterID, accept func(net.Conn)) error {
	return m.connect(id, accept, nil)
}

// ConnectHTTP 为集群登记一个会话，经它拨入的连接由 h 按 HTTP/1.1 处理。用于模拟 agent 端点
// （RFC 0002 §9.5 的 /k8s、/query、/healthz）。
func (m *InMemory) ConnectHTTP(id tunnel.ClusterID, h http.Handler) error {
	ln := newPipeListener()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return m.connect(id, ln.push, func() { _ = srv.Close() })
}

func (m *InMemory) connect(id tunnel.ClusterID, accept func(net.Conn), cleanup func()) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[id]; ok {
		if cleanup != nil {
			cleanup()
		}
		return fmt.Errorf("tunneltest: cluster %q already has a session", id)
	}
	m.sessions[id] = &session{accept: accept, conns: map[*conn]struct{}{}, cleanup: cleanup}
	m.notifyLocked(id, tunnel.SessionConnected)
	return nil
}

// Disconnect 断开集群的会话：已返回的连接被关闭，之后的读写返回 tunnel.ErrSessionLost。
// 没有会话时什么也不做。
func (m *InMemory) Disconnect(id tunnel.ClusterID) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	var conns []*conn
	if ok {
		delete(m.sessions, id)
		m.notifyLocked(id, tunnel.SessionDisconnected)
		// 在锁内复制一份：连接关闭时会回调 release，在锁内把自己从 s.conns 里摘掉。
		conns = slices.Collect(maps.Keys(s.conns))
	}
	m.mu.Unlock()
	if !ok {
		return
	}
	for _, c := range conns {
		c.lose()
	}
	if s.cleanup != nil {
		s.cleanup()
	}
}

// Dial 实现 tunnel.Dialer。没有会话时返回包装了 tunnel.ErrNoSession 的错误。
func (m *InMemory) Dial(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	s, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
	}
	client, server := net.Pipe()
	c := &conn{Conn: client, peer: server}
	s.conns[c] = struct{}{}
	c.release = func() {
		m.mu.Lock()
		delete(s.conns, c)
		m.mu.Unlock()
	}
	accept := s.accept
	m.mu.Unlock()

	go accept(server)
	return c, nil
}

// Connected 实现 tunnel.SessionRegistry。
func (m *InMemory) Connected(id tunnel.ClusterID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.sessions[id]
	return ok
}

// Watch 实现 tunnel.SessionRegistry。通道有缓冲，读得太慢时多出的事件被丢弃。
func (m *InMemory) Watch(ctx context.Context, id tunnel.ClusterID) <-chan tunnel.SessionEvent {
	ch := make(chan tunnel.SessionEvent, watchBuffer)
	m.mu.Lock()
	if m.watchers[id] == nil {
		m.watchers[id] = map[chan tunnel.SessionEvent]struct{}{}
	}
	m.watchers[id][ch] = struct{}{}
	m.mu.Unlock()

	go func() {
		<-ctx.Done()
		m.mu.Lock()
		delete(m.watchers[id], ch)
		m.mu.Unlock()
		close(ch)
	}()
	return ch
}

func (m *InMemory) notifyLocked(id tunnel.ClusterID, t tunnel.SessionEventType) {
	for ch := range m.watchers[id] {
		select {
		case ch <- tunnel.SessionEvent{Cluster: id, Type: t}:
		default:
		}
	}
}

// conn 是 Dial 返回的连接。会话断开后读写返回 tunnel.ErrSessionLost。
type conn struct {
	net.Conn
	peer    net.Conn
	lost    atomic.Bool
	once    sync.Once
	release func()
}

func (c *conn) lose() {
	c.lost.Store(true)
	_ = c.Conn.Close()
	_ = c.peer.Close()
}

func (c *conn) translate(err error) error {
	if err != nil && c.lost.Load() {
		return tunnel.ErrSessionLost
	}
	return err
}

func (c *conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	return n, c.translate(err)
}

func (c *conn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	return n, c.translate(err)
}

// Close 关闭本端与对端，并把连接从会话里摘掉。
func (c *conn) Close() error {
	err := c.Conn.Close()
	_ = c.peer.Close()
	c.once.Do(func() {
		if c.release != nil {
			c.release()
		}
	})
	return err
}

// pipeListener 把 Dial 拨入的连接交给 http.Server。
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) push(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.closed:
		_ = c.Close()
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "tunneltest" }
