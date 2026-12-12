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
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"

	"matrspace.com/matrspace/internal/tunnel"
)

// connSet 是经一条 remotedialer 会话（agent 的会话，或到 peer 的链路）拨出的连接。会话结束时先置位 lost，
// 再逐条关闭：被关闭唤醒的读写都看得到置位，错误一律报 tunnel.ErrSessionLost（RFC 0002 §9.1 的契约，
// 与本地实现 internal/tunnel/local 相同）。
//
// 置位与登记在同一把锁里，所以会话结束之后不会再有连接登记进来：拨号途中会话结束的，拨号方自己关掉连接
// 并报 ErrSessionLost。
type connSet struct {
	lostFlag atomic.Bool

	mu    sync.Mutex
	conns map[*trackedConn]struct{} // 会话结束后为 nil
}

func newConnSet() *connSet { return &connSet{conns: map[*trackedConn]struct{}{}} }

func (s *connSet) lost() bool { return s.lostFlag.Load() }

// add 登记 c；会话已经结束时返回 false。
func (s *connSet) add(c *trackedConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns == nil {
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *connSet) remove(c *trackedConn) {
	s.mu.Lock()
	if s.conns != nil {
		delete(s.conns, c)
	}
	s.mu.Unlock()
}

// markLost 置位并取走全部连接，此后 add 一律失败。可以重复调用。
func (s *connSet) markLost() []*trackedConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lostFlag.Store(true)
	out := make([]*trackedConn, 0, len(s.conns))
	for c := range s.conns {
		out = append(out, c)
	}
	s.conns = nil
	return out
}

// sever 置位并关闭全部连接。
func (s *connSet) sever() {
	for _, c := range s.markLost() {
		_ = c.Conn.Close()
	}
}

// sessionLostText 是 tunnel.ErrSessionLost 的文本。经 peer 链路拨出的连接，持有会话的副本在 agent 会话断开
// 时把读写错误（已归为 ErrSessionLost）的文本经 remotedialer 的 Error 消息送回来；本副本据此把它也归为
// ErrSessionLost（两端都是本包，文本是约定好的）。
var sessionLostText = tunnel.ErrSessionLost.Error()

// trackedConn 是 Server.Dial 返回的连接：在它所属的会话（或 peer 链路）结束之后，读写错误一律包成
// tunnel.ErrSessionLost；连接自己正常关闭时错误照旧。
type trackedConn struct {
	net.Conn
	set *connSet
	id  tunnel.ClusterID
	// viaPeer 为真时，另把对端副本送回的“会话断开”错误文本也归为 ErrSessionLost。
	viaPeer bool
	once    sync.Once
}

func (c *trackedConn) wrap(err error) error {
	if err == nil {
		return nil
	}
	if c.set.lost() || (c.viaPeer && strings.Contains(err.Error(), sessionLostText)) {
		// 只带下层错误的文本、不放进错误链：会话断开时下层常报 io.EOF，按 errors.Is(err, io.EOF) 判断“正常
		// 结束”的调用方不能把它当成流读完了。
		return fmt.Errorf("%w: %s: %s", tunnel.ErrSessionLost, c.id, err.Error())
	}
	return err
}

func (c *trackedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	return n, c.wrap(err)
}

// Write 按 maxWriteChunk 切分：每段是一条 Data 消息，不会越过对端的读上限（maxTunnelMessage）。
func (c *trackedConn) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		k := min(len(b), maxWriteChunk)
		m, err := c.Conn.Write(b[:k])
		n += m
		if err != nil {
			return n, c.wrap(err)
		}
		b = b[k:]
	}
	return n, nil
}

// Close 关闭连接并从会话的连接表里移除；另一端读到 EOF。
func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { c.set.remove(c) })
	return err
}
