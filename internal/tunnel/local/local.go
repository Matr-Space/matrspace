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

// Package local 是隧道的本地实现（RFC 0002 §9.1 列出的第三种实现）：单集群模式下 hub 自己这个
// 集群不建隧道，网关的拨号直接接到同一进程里的 agent 端点（RFC 0002 §13.1）。
//
// 一个 Tunnel 只对应一个集群 ID。它同时满足网关侧的 tunnel.Dialer、tunnel.SessionRegistry 与 agent
// 侧的 tunnel.Connector：agent 一侧调用 Serve 把 internal/agent/endpoint 的处理器挂上，网关一侧按集
// 群 ID 拨号，拿到的连接由进程内的 http.Server 处理。所以在远端隧道（RFC 0002 §9.2 (a)，决定 B-1）
// 实现之前，切片也能在一个进程里端到端地跑网关到 agent 的路径。
//
// 它不做 mTLS、内层 TLS 与会话身份校验：两端在同一个进程里（RFC 0002 §13.1，决定 H-7）。断言照常签
// 发与校验。内层 TLS 在远端隧道里还承担“网关核对 agent 证书的主体备用名等于目标集群 ID”这一层
// （RFC 0002 §9.5）；本地实现里由“一个 Tunnel 只对应 hub 这一个集群 ID”加上断言受众的核对替代。
//
// TODO(RFC 0002 §13.1)：在 cmd/matr-apiserver 里按部署形态组装（本地 Tunnel 加 agent 端点）。
package local

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
)

const (
	watchBuffer       = 16
	readHeaderTimeout = 10 * time.Second
)

// ErrAlreadyServing 表示已有一个 Serve 在运行：一个集群只有一个会话（拒绝重复登记，总体设计 4.4）。
var ErrAlreadyServing = errors.New("local tunnel: already serving")

// Tunnel 是单个集群的进程内隧道。零值不可用，用 New 构造。
type Tunnel struct {
	id tunnel.ClusterID

	mu       sync.Mutex
	ln       *listener
	watchers map[chan tunnel.SessionEvent]struct{}
}

var (
	_ tunnel.Tunnel    = (*Tunnel)(nil)
	_ tunnel.Connector = (*Tunnel)(nil)
)

// New 返回集群 id 的本地隧道，此时还没有会话。
func New(id tunnel.ClusterID) *Tunnel {
	return &Tunnel{id: id, watchers: map[chan tunnel.SessionEvent]struct{}{}}
}

// Serve 实现 tunnel.Connector：登记会话，经它拨入的连接由 h 按 HTTP/1.1 处理，直到 ctx 取消。
// 返回后会话注销，已建立的连接被关闭。
func (t *Tunnel) Serve(ctx context.Context, h http.Handler) error {
	ln := newListener()
	t.mu.Lock()
	if t.ln != nil {
		t.mu.Unlock()
		return ErrAlreadyServing
	}
	t.ln = ln
	t.notifyLocked(tunnel.SessionConnected)
	t.mu.Unlock()

	srv := &http.Server{Handler: h, ReadHeaderTimeout: readHeaderTimeout}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()

	var err error
	select {
	case <-ctx.Done():
	case err = <-errCh:
	}

	t.mu.Lock()
	t.ln = nil
	t.notifyLocked(tunnel.SessionDisconnected)
	t.mu.Unlock()
	_ = ln.Close()
	_ = srv.Close()
	if err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("local tunnel: %w", err)
	}
	return nil
}

// Dial 实现 tunnel.Dialer。不是本隧道的集群、或还没有会话时，返回包装了 tunnel.ErrNoSession 的错误。
func (t *Tunnel) Dial(ctx context.Context, id tunnel.ClusterID) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.mu.Lock()
	ln := t.ln
	t.mu.Unlock()
	if id != t.id || ln == nil {
		return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
	}
	client, server := net.Pipe()
	if !ln.push(ctx, server) {
		_ = client.Close()
		_ = server.Close()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s", tunnel.ErrSessionLost, id)
	}
	return client, nil
}

// Connected 实现 tunnel.SessionRegistry。
func (t *Tunnel) Connected(id tunnel.ClusterID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return id == t.id && t.ln != nil
}

// Watch 实现 tunnel.SessionRegistry。不是本隧道的集群时，通道在 ctx 取消前不会收到事件。
// 通道有缓冲，读得太慢时多出的事件被丢弃。
func (t *Tunnel) Watch(ctx context.Context, id tunnel.ClusterID) <-chan tunnel.SessionEvent {
	ch := make(chan tunnel.SessionEvent, watchBuffer)
	if id == t.id {
		t.mu.Lock()
		t.watchers[ch] = struct{}{}
		t.mu.Unlock()
	}
	go func() {
		<-ctx.Done()
		t.mu.Lock()
		delete(t.watchers, ch)
		t.mu.Unlock()
		close(ch)
	}()
	return ch
}

func (t *Tunnel) notifyLocked(typ tunnel.SessionEventType) {
	for ch := range t.watchers {
		select {
		case ch <- tunnel.SessionEvent{Cluster: t.id, Type: typ}:
		default:
		}
	}
}

// listener 把 Dial 拨入的连接交给 http.Server。
type listener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newListener() *listener {
	return &listener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *listener) push(ctx context.Context, c net.Conn) bool {
	select {
	case l.conns <- c:
		return true
	case <-l.closed:
		return false
	case <-ctx.Done():
		return false
	}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *listener) Addr() net.Addr { return addr{} }

type addr struct{}

func (addr) Network() string { return "pipe" }
func (addr) String() string  { return "local-tunnel" }
