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

// 读上限（maxTunnelMessage）的用例（复核意见：网关一侧的 WebSocket 没有读上限，库把一条消息整条读进内存）。
//
//   - TestOversizedMessageEndsSession：持有效 agent 证书的原始 WebSocket 送一条超大的消息——分片的
//     SyncConnections（库用 io.ReadAll 读）、送进打开的流的分片 Data（整条拷进接收缓冲）、单帧的 Data（帧头
//     就越线）。会话结束（matr_tunnel_sessions_closed_total{reason="ended"}），网关为它分配的内存有界。
//   - TestConnectorReadLimit：agent 一侧同样设读上限，hub 送来超大消息时结束会话、退避重连。
//   - TestLargeWriteIsChunked：调用方一次写几 MiB 时 trackedConn 切成小段，不会让对端的读上限把会话断掉。
//   - TestAgentHandlerRejectsMalformedID：认证给出的集群 ID 不合字符集时 401，不进会话登记的行协议。

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"matrspace.com/matrspace/internal/tunnel"
)

// remotedialer 的消息类型（message.go）。
const (
	rdData            = 1
	rdConnect         = 2
	rdSyncConnections = 8
)

// rdHeader 编码 remotedialer 的消息头：消息 ID、流 ID、类型，Data 与 Connect 另有一个已废弃的超时字段。
func rdHeader(connID, typ int64) []byte {
	b := binary.AppendVarint(nil, 1)
	b = binary.AppendVarint(b, connID)
	b = binary.AppendVarint(b, typ)
	if typ == rdData || typ == rdConnect {
		b = binary.AppendVarint(b, 15000)
	}
	return b
}

// rdReadConnect 读下一条消息，期望是 Connect，返回它的流 ID。
func rdReadConnect(t *testing.T, ws *websocket.Conn) int64 {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, r, err := ws.NextReader()
	if err != nil {
		t.Fatal(err)
	}
	br := bytes.NewReader(mustReadAll(t, r))
	var v [3]int64
	for i := range v {
		if v[i], err = binary.ReadVarint(br); err != nil {
			t.Fatal(err)
		}
	}
	if v[2] != rdConnect {
		t.Fatalf("消息类型 %d，期望 Connect", v[2])
	}
	return v[1]
}

func mustReadAll(t *testing.T, r io.Reader) []byte {
	t.Helper()
	b, err := io.ReadAll(io.LimitReader(r, 1<<16))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sendOversized 用 ws 送一条 size 字节的消息体（头为 header）；网关中途关掉连接时写出错，忽略。
func sendOversized(ws *websocket.Conn, header []byte, size int) {
	w, err := ws.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return
	}
	if _, err := w.Write(header); err != nil {
		return
	}
	chunk := make([]byte, 64<<10)
	for sent := 0; sent < size; sent += len(chunk) {
		if _, err := w.Write(chunk); err != nil {
			return
		}
	}
	_ = w.Close()
}

func totalAlloc() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.TotalAlloc
}

func TestOversizedMessageEndsSession(t *testing.T) {
	const size = 32 << 20
	for _, tc := range []struct {
		name string
		typ  int64
		// stream 为真时先经网关拨一条流，Data 送进这条流（否则库不读消息体）。
		stream bool
		// frame 是客户端的写缓冲：为 0 时用 gorilla 的默认值，消息被切成许多 4 KiB 的帧，读上限在读消息体的
		// 中途越线；够大时整条消息是一帧，帧头就越线。
		frame int
	}{
		{name: "SyncConnections 分片", typ: rdSyncConnections},
		{name: "Data 分片", typ: rdData, stream: true},
		{name: "Data 单帧", typ: rdData, stream: true, frame: 8 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			id := clusterID(1)
			cert := f.pki.agentCert(t, id)
			d := websocket.Dialer{
				TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots, NextProtos: []string{"http/1.1"}},
				WriteBufferSize: tc.frame,
			}
			ws, _, _, err := wsDial(&d, f.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
			ended := counter(f.srv.m.closed.WithLabelValues(closeEnded))

			var connID int64
			if tc.stream {
				dialed := make(chan net.Conn, 1)
				go func() {
					c, _ := f.srv.Dial(context.Background(), id)
					dialed <- c
				}()
				connID = rdReadConnect(t, ws)
				if c := <-dialed; c != nil {
					defer func() { _ = c.Close() }()
				}
			}

			runtime.GC()
			before := totalAlloc()
			sendOversized(ws, rdHeader(connID, tc.typ), size)
			waitFor(t, "网关结束会话", func() bool { return !f.srv.Connected(id) })
			waitFor(t, "closed{ended}", func() bool { return counter(f.srv.m.closed.WithLabelValues(closeEnded)) == ended+1 })
			grew := totalAlloc() - before
			t.Logf("送出 %d MiB 的消息期间进程共分配 %.1f MiB", size>>20, float64(grew)/(1<<20))
			// 没有读上限时库为这条消息至少分配 size（io.ReadAll 与 bytes.Buffer 按倍数扩容，实际约 2×size）。
			if grew >= size/2 {
				t.Fatalf("分配了 %d 字节，读上限没有起作用", grew)
			}
		})
	}
}

// TestConnectorReadLimit：hub 送来超大消息时 agent 结束会话（错误是 websocket.ErrReadLimit），随后重连。
func TestConnectorReadLimit(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	var upgrades atomic.Int64
	up := newUpgrader()
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()
		upgrades.Add(1)
		sendOversized(ws, rdHeader(0, rdSyncConnections), 4<<20)
		// 等 agent 关掉连接
		_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			if _, _, err := ws.NextReader(); err != nil {
				return
			}
		}
	}))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{*f.pki.entry}, ClientAuth: tls.RequestClientCert}
	hub.StartTLS()
	defer hub.Close()

	errs := make(chan error, 16)
	c := f.connector(t, id, func(o *ConnectorOptions) {
		o.URL = "wss://" + hub.Listener.Addr().String() + "/agent/v1/tunnel"
		o.OnError = func(err error) {
			select {
			case errs <- err:
			default:
			}
		}
	})
	run(t, c, http.NotFoundHandler())
	select {
	case err := <-errs:
		if !errors.Is(err, websocket.ErrReadLimit) {
			t.Fatalf("会话结束的原因 %v，期望 websocket.ErrReadLimit", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("agent 没有因超大消息结束会话")
	}
	waitFor(t, "agent 重连", func() bool { return upgrades.Load() >= 2 })
}

// TestLargeWriteIsChunked：一次 Write 4 MiB（本副本与经 peer 链路），回显完整读回，会话不断。
func TestLargeWriteIsChunked(t *testing.T) {
	for _, viaPeer := range []bool{false, true} {
		t.Run(map[bool]string{false: "本副本", true: "peer"}[viaPeer], func(t *testing.T) {
			var f *fixture
			var dialer *Server
			if viaPeer {
				pp := newPeerPair(t)
				f, dialer = pp.a, pp.b
			} else {
				f = newFixture(t)
				dialer = f.srv
			}
			id := clusterID(1)
			a := f.connector(t, id)
			localTo(a, echoListener(t))
			run(t, a, http.NotFoundHandler())
			waitFor(t, "会话", func() bool { return a.Connected() && dialer.Connected(id) })
			connects := a.connects.Load()

			c, err := dialer.Dial(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			const n = 4 << 20
			out := make([]byte, n)
			fillPattern(out, 0)
			werr := make(chan error, 1)
			go func() {
				k, err := c.Write(out)
				if err == nil && k != n {
					err = io.ErrShortWrite
				}
				werr <- err
			}()
			in := make([]byte, n)
			_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
			if _, err := io.ReadFull(c, in); err != nil {
				t.Fatalf("读回：%v", err)
			}
			if err := <-werr; err != nil {
				t.Fatalf("写：%v", err)
			}
			if !bytes.Equal(in, out) {
				t.Fatal("回显的内容不对")
			}
			if a.connects.Load() != connects || !a.Connected() {
				t.Fatal("一次大写之后会话断开了")
			}
		})
	}
}

// TestAgentHandlerRejectsMalformedID：认证给出的 ID 不合集群 ID 的字符集（会照原样写进 peer 链路上按行分隔的
// 会话登记）时 401，记 rejected{unauthenticated}，不建会话。
func TestAgentHandlerRejectsMalformedID(t *testing.T) {
	for _, bad := range []tunnel.ClusterID{"", "cl-0001\n+ cl-0002", "CL-0001", "cl_0001", "-cl", tunnel.ClusterID(bytes.Repeat([]byte("a"), 64))} {
		f := newFixture(t, func(o *Options) {
			o.Authenticate = func(*http.Request) (tunnel.ClusterID, error) { return bad, nil }
		})
		cert := f.pki.agentCert(t, clusterID(1))
		d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots}}
		_, status, _, err := wsDial(&d, f.url, nil)
		if err == nil || status != http.StatusUnauthorized {
			t.Fatalf("ID %q：err=%v status=%d，期望 401", bad, err, status)
		}
		if got := counter(f.srv.m.rejected.WithLabelValues(rejectUnauthenticated)); got != 1 {
			t.Fatalf("ID %q：rejected{unauthenticated} = %d", bad, got)
		}
		if len(f.srv.LocalSessions()) != 0 {
			t.Fatalf("ID %q 建了会话", bad)
		}
	}
}
