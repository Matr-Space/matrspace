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

package longconn

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/gorilla/websocket"

	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/proxyhdr"
	"matrspace.com/matrspace/internal/requestinfo"
	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/tunneltest"
)

// 这一组用例搭一个最小的“网关”：按 requestinfo 分类、登记、升级请求包 WrapResponseWriter、流挂
// WithStreamContext，经 httputil.ReverseProxy 转给后端——与集群代理（v0.3.0 计划 P2.2）的用法相同，
// 只是没有断言与集群解析。客户端用 gorilla/websocket（kubectl 的 WebSocket 执行器也用它）或直接收发
// 原始字节。

const (
	execTTYPath = "/api/v1/namespaces/a/pods/web-0/exec?command=sh&stdin=true&stdout=true&tty=true"
	execPath    = "/api/v1/namespaces/a/pods/web-0/exec?command=sh&stdin=true&stdout=true"
)

type gatewayOpts struct {
	backend   *url.URL
	transport http.RoundTripper
	entry     func(r *http.Request) Entry
	log       logr.Logger // 非零时包一层 filters.WithAudit
}

func newGateway(t *testing.T, reg *Registry, o gatewayOpts) *httptest.Server {
	t.Helper()
	h := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cls, err := requestinfo.Classify(r.Method, r.URL.RequestURI(), r.Header)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		e := o.entry(r)
		ctx, release, err := reg.Admit(r.Context(), e)
		if err != nil {
			http.Error(w, err.Error(), http.StatusTooManyRequests)
			return
		}
		defer release()
		rp := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(o.backend)
				pr.Out.Header = proxyhdr.Outbound(pr.In.Header, cls.Protocol)
			},
			Transport:     o.transport,
			FlushInterval: -1,
			ErrorLog:      log.New(io.Discard, "", 0),
			ModifyResponse: func(resp *http.Response) error {
				if s, ok := StreamContextFrom(resp.Request.Context()); ok {
					resp.Body = DeadlineBody(s, resp.Body)
				}
				return nil
			},
		}
		switch cls.Kind {
		case requestinfo.Upgrade:
			rp.ServeHTTP(WrapResponseWriter(ctx, w, cls.Protocol), r.WithContext(ctx))
		case requestinfo.Stream:
			rp.ServeHTTP(w, r.WithContext(WithStreamContext(r.Context(), ctx)))
		default:
			rp.ServeHTTP(w, r)
		}
	}))
	if o.log.GetSink() != nil {
		h = filters.WithAudit(h, o.log)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func fixedEntry(e Entry) func(*http.Request) Entry { return func(*http.Request) Entry { return e } }

// sessionEntry 按请求头 X-Test-Session 取会话 ID，便于在同一个网关上建属于不同会话的连接。
func sessionEntry(base Entry) func(*http.Request) Entry {
	return func(r *http.Request) Entry {
		e := base
		e.SessionID = r.Header.Get("X-Test-Session")
		e.CredentialID = e.SessionID
		return e
	}
}

func upgradeEntry(maxAge, idle time.Duration) Entry {
	e := execEntry("c1", "jti")
	e.MaxAge, e.IdleTimeout = maxAge, idle
	return e
}

// echoBackend 是 gorilla/websocket 的回显服务端（自动回 pong）。
func echoBackend() http.Handler {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			mt, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(mt, msg); err != nil {
				return
			}
		}
	})
}

func serve(t *testing.T, h http.Handler) *url.URL {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return u
}

func wsDial(t *testing.T, gw *httptest.Server, path string, h http.Header) *websocket.Conn {
	t.Helper()
	c, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(gw.URL, "http")+path, h)
	if err != nil {
		t.Fatalf("WebSocket 握手失败：%v %v", err, resp)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// wsReader 在后台读消息：读到的数据消息进 msgs，结束时的错误进 err。
type wsReader struct {
	msgs chan []byte
	err  chan error
}

func readLoop(c *websocket.Conn) *wsReader {
	r := &wsReader{msgs: make(chan []byte, 64), err: make(chan error, 1)}
	go func() {
		for {
			_, m, err := c.ReadMessage()
			if err != nil {
				r.err <- err
				return
			}
			r.msgs <- m
		}
	}()
	return r
}

func (r *wsReader) echo(t *testing.T, c *websocket.Conn, msg string) {
	t.Helper()
	if err := c.WriteMessage(websocket.BinaryMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-r.msgs:
		if string(m) != msg {
			t.Fatalf("回显 %q，期望 %q", m, msg)
		}
	case err := <-r.err:
		t.Fatalf("连接意外结束：%v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("等不到回显")
	}
}

// expectClose 等连接结束，要求客户端收到关闭码 code 与原因文本 text。
func (r *wsReader) expectClose(t *testing.T, code int, text string) {
	t.Helper()
	select {
	case err := <-r.err:
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != code || ce.Text != text {
			t.Fatalf("连接结束于 %v，期望关闭码 %d %q", err, code, text)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("等不到关闭码 %d", code)
	}
}

func (r *wsReader) expectOpen(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case err := <-r.err:
		t.Fatalf("连接不应结束：%v", err)
	case <-time.After(d):
	}
}

func TestUpgradeMaxAge(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(300*time.Millisecond, 0))})
	start := time.Now()
	c := wsDial(t, gw, execPath, nil)
	r := readLoop(c)
	r.echo(t, c, "\x00ls\n")
	r.expectClose(t, 4001, "max connection age reached")
	if el := time.Since(start); el < 300*time.Millisecond {
		t.Fatalf("提前断开：%v", el)
	}
}

// 空闲只算客户端方向的数据帧（决定 K-84）：数据帧重置计时；ping 不重置，kubectl 的 ping 心跳不能让
// 会话永不空闲。
func TestUpgradeIdle(t *testing.T) {
	const idle = 300 * time.Millisecond
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(time.Minute, idle))})
	c := wsDial(t, gw, execTTYPath, nil)
	r := readLoop(c)

	// 每 50ms 一个数据帧，持续 3 个空闲周期以上：不断开。lastData 取最后一个数据帧发出之前的时刻，
	// 网关记活动只会更晚。
	var lastData time.Time
	for range 15 {
		lastData = time.Now()
		r.echo(t, c, "\x00k")
		time.Sleep(50 * time.Millisecond)
	}
	// 之后只发 ping：照样按空闲断开。
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tk := time.NewTicker(50 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				_ = c.WriteControl(websocket.PingMessage, []byte("hb"), time.Now().Add(time.Second))
			}
		}
	}()
	r.expectClose(t, 4002, "idle timeout")
	if el := time.Since(lastData); el < idle {
		t.Fatalf("最后一个数据帧之后 %v 就断开，空闲上限 %v", el, idle)
	}
}

// IdleTimeout 为 0（端口转发、非 tty 会话）时不按空闲断开，只有最长寿命。
func TestUpgradeNoIdleWhenZero(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(600*time.Millisecond, 0))})
	c := wsDial(t, gw, execPath, nil)
	r := readLoop(c)
	r.expectClose(t, 4001, "max connection age reached")
}

func TestUpgradeSessionRevoked(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: sessionEntry(upgradeEntry(time.Minute, 0))})
	c1 := wsDial(t, gw, execPath, http.Header{"X-Test-Session": {"s1"}})
	c2 := wsDial(t, gw, execPath, http.Header{"X-Test-Session": {"s2"}})
	r1, r2 := readLoop(c1), readLoop(c2)
	r1.echo(t, c1, "a")
	r2.echo(t, c2, "b")
	if n := reg.CloseWhere(ErrSessionRevoked, func(e *Entry) bool { return e.SessionID == "s1" }); n != 1 {
		t.Fatalf("关了 %d 条", n)
	}
	r1.expectClose(t, 4003, "session revoked")
	r2.echo(t, c2, "still here")
}

func TestUpgradeUserDisabledAndGroupsChanged(t *testing.T) {
	for _, tc := range []struct {
		cause error
		text  string
	}{{ErrUserDisabled, "user disabled"}, {ErrGroupsChanged, "group membership changed"}} {
		t.Run(tc.text, func(t *testing.T) {
			reg, _ := testRegistry(t, Options{})
			gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(time.Minute, 0))})
			c := wsDial(t, gw, execPath, nil)
			r := readLoop(c)
			r.echo(t, c, "x")
			reg.CloseWhere(tc.cause, func(e *Entry) bool { return e.User == "matr:user:alice" })
			r.expectClose(t, 4003, tc.text)
		})
	}
}

func TestUpgradeShutdown(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(time.Minute, 0))})
	c := wsDial(t, gw, execPath, nil)
	r := readLoop(c)
	r.echo(t, c, "x")
	reg.CloseAll(ErrShutdown)
	r.expectClose(t, websocket.CloseGoingAway, "server shutting down")
}

// 隧道会话断开：TunnelConn 在读写返回 tunnel.ErrSessionLost 时以 ErrTunnelLost 取消，客户端收到 4004。
func TestUpgradeTunnelLost(t *testing.T) {
	tun := tunneltest.New()
	if err := tun.ConnectHTTP("c1", echoBackend()); err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := tun.Dial(ctx, "c1")
			if err != nil {
				return nil, err
			}
			return TunnelConn(ctx, c), nil
		},
		DisableKeepAlives: true,
	}
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{
		backend: &url.URL{Scheme: "http", Host: "c1.agent.matrspace.invalid"}, transport: tr,
		entry: fixedEntry(upgradeEntry(time.Minute, 0)),
	})
	c := wsDial(t, gw, execPath, nil)
	r := readLoop(c)
	r.echo(t, c, "x")
	tun.Disconnect("c1")
	r.expectClose(t, 4004, "cluster disconnected")
}

func TestTunnelConnUnit(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	ctx, release, err := reg.Admit(context.Background(), upgradeEntry(time.Minute, 0))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	lost := &errConn{err: fmt.Errorf("read: %w", tunnel.ErrSessionLost)}
	c := TunnelConn(ctx, lost)
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("错误应原样返回：%v", err)
	}
	// 取消发生在 Read 返回之前。
	if !errors.Is(context.Cause(ctx), ErrTunnelLost) {
		t.Fatalf("取消原因 = %v", context.Cause(ctx))
	}

	ctx2, release2, _ := reg.Admit(context.Background(), upgradeEntry(time.Minute, 0))
	defer release2()
	other := TunnelConn(ctx2, &errConn{err: io.EOF})
	_, _ = other.Write([]byte("x"))
	_, _ = other.Read(make([]byte, 1))
	if ctx2.Err() != nil {
		t.Fatal("别的错误不应取消")
	}
	plain := &errConn{}
	if TunnelConn(context.Background(), plain) != net.Conn(plain) {
		t.Fatal("没有登记项时应原样返回")
	}
}

func TestWrapResponseWriterWithoutEntry(t *testing.T) {
	w := httptest.NewRecorder()
	if got := WrapResponseWriter(context.Background(), w, requestinfo.WebSocket); got != http.ResponseWriter(w) {
		t.Fatal("没有登记项时应原样返回")
	}
}

type errConn struct {
	net.Conn
	err error
}

func (c *errConn) Read([]byte) (int, error)  { return 0, c.err }
func (c *errConn) Write([]byte) (int, error) { return 0, c.err }

// rawBackend 回 101（Upgrade 头取 upgrade）后把劫持的连接交给 fn；fn 返回后关闭连接。
func rawBackend(t *testing.T, upgrade string, fn func(c net.Conn, br *bufio.Reader)) *url.URL {
	t.Helper()
	return serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", upgrade)
		if err := brw.Flush(); err != nil {
			return
		}
		fn(c, brw.Reader)
	}))
}

// rawDial 发一个升级请求（extra 紧跟在请求之后、同一次写出），读完 101 的响应头，返回连接与缓冲读。
func rawDial(t *testing.T, gw *httptest.Server, method, path, upgrade string, extra []byte) (net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", gw.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	req := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: gw\r\nConnection: Upgrade\r\nUpgrade: %s\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nContent-Length: 0\r\n\r\n", method, path, upgrade)
	if _, err := c.Write(append([]byte(req), extra...)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 101") {
		t.Fatalf("状态行 %q %v", status, err)
	}
	for {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if l == "\r\n" {
			return c, br
		}
	}
}

func readN(t *testing.T, br *bufio.Reader, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := io.ReadFull(br, b); err != nil {
		t.Fatalf("读 %d 字节：%v", n, err)
	}
	return b
}

// readRest 读到连接结束，返回剩下的字节。
func readRest(t *testing.T, br *bufio.Reader) []byte {
	t.Helper()
	b, err := io.ReadAll(br)
	if err != nil && !errors.Is(err, net.ErrClosed) && !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("读到结束：%v", err)
	}
	return b
}

// 补关闭帧只在服务端方向的帧边界上：后端在一个帧中间停住时，取消不补关闭帧（否则关闭帧成了上一帧的
// 载荷）；帧完整时补。
func TestCloseFrameOnlyAtBoundary(t *testing.T) {
	full := wsFrame(true, opBinary, false, []byte("\x01hello"), lenMinimal)
	partial := wsFrame(true, opBinary, false, bytes.Repeat([]byte("z"), 100), lenMinimal)[:12]
	for _, tc := range []struct {
		name string
		sent []byte
		want []byte // 取消之后客户端再收到的字节
	}{
		{"帧完整时补 4003", full, closeFrame(4003, "session revoked")},
		{"帧中间不补", partial, nil},
		{"后端已发关闭帧时不补", wsFrame(true, opClose, false, []byte{0x03, 0xe8}, lenMinimal), nil},
		{"服务端方向损坏时不补", []byte{0x83, 0x00}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hold := make(chan struct{})
			defer close(hold)
			backend := rawBackend(t, "websocket", func(c net.Conn, _ *bufio.Reader) {
				_, _ = c.Write(tc.sent)
				<-hold
			})
			reg, _ := testRegistry(t, Options{})
			gw := newGateway(t, reg, gatewayOpts{backend: backend, entry: fixedEntry(upgradeEntry(time.Minute, 0))})
			_, br := rawDial(t, gw, http.MethodGet, execPath, "websocket", nil)
			if got := readN(t, br, len(tc.sent)); !bytes.Equal(got, tc.sent) {
				t.Fatalf("转发的字节 %x，期望 %x", got, tc.sent)
			}
			reg.CloseWhere(ErrSessionRevoked, func(*Entry) bool { return true })
			if rest := readRest(t, br); !bytes.Equal(rest, tc.want) {
				t.Fatalf("取消之后收到 %x，期望 %x", rest, tc.want)
			}
		})
	}
}

// SPDY：不补关闭帧（不是 WebSocket）；空闲按字节计，任何字节都算活动（决定 K-84）。
func TestSPDYIdleByBytesNoCloseFrame(t *testing.T) {
	const idle = 300 * time.Millisecond
	got := make(chan int, 1)
	backend := rawBackend(t, "SPDY/3.1", func(c net.Conn, br *bufio.Reader) {
		_, _ = c.Write([]byte("spdy-frames"))
		n, _ := io.Copy(io.Discard, br)
		got <- int(n)
	})
	sink, logger := newLogSink()
	reg, _ := testRegistry(t, Options{Log: logger})
	gw := newGateway(t, reg, gatewayOpts{backend: backend, entry: fixedEntry(upgradeEntry(time.Minute, idle))})
	c, br := rawDial(t, gw, http.MethodPost, execTTYPath, "SPDY/3.1", nil)
	if b := readN(t, br, 11); string(b) != "spdy-frames" {
		t.Fatalf("收到 %q", b)
	}
	for range 12 {
		if _, err := c.Write([]byte{0}); err != nil {
			t.Fatalf("空闲上限之内的字节流不应断开：%v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rest := readRest(t, br); len(rest) != 0 {
		t.Fatalf("SPDY 连接不应补任何字节：%x", rest)
	}
	end := sink.waitFor(t, "longconn end", 1)[0]
	if end["closeReason"] != "idle" {
		t.Fatalf("closeReason = %v", end["closeReason"])
	}
	if n := <-got; n != 12 {
		t.Fatalf("后端收到 %d 字节，期望 12", n)
	}
	if got := closedValue(reg, KindExec, "idle"); got != 1 {
		t.Fatalf("closed{exec,idle} = %v", got)
	}
}

// 客户端方向的扫描器损坏后退化为按字节计活动；服务端方向仍在边界上，空闲断开时照常补 4002。
func TestBrokenClientScannerCountsBytes(t *testing.T) {
	const idle = 300 * time.Millisecond
	backend := rawBackend(t, "websocket", func(_ net.Conn, br *bufio.Reader) { _, _ = io.Copy(io.Discard, br) })
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: backend, entry: fixedEntry(upgradeEntry(time.Minute, idle))})
	c, br := rawDial(t, gw, http.MethodGet, execTTYPath, "websocket", nil)
	if _, err := c.Write([]byte{0x83, 0x80, 1, 2, 3, 4}); err != nil { // 保留 opcode 0x3
		t.Fatal(err)
	}
	// 12 × 50ms 的字节流是空闲上限的两倍：期间断开说明损坏之后的字节没有算活动。lastByte 取最后一个
	// 字节发出之前的时刻，网关记活动只会更晚。
	var lastByte time.Time
	for range 12 {
		lastByte = time.Now()
		if _, err := c.Write([]byte{0}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rest := readRest(t, br); !bytes.Equal(rest, closeFrame(4002, "idle timeout")) {
		t.Fatalf("收到 %x", rest)
	}
	if el := time.Since(lastByte); el < idle {
		t.Fatalf("最后一个字节之后 %v 就断开，空闲上限 %v", el, idle)
	}
}

// 客户端在请求之后紧跟着发来的帧（进了服务端的读缓冲）也转给后端：ReverseProxy 只读劫持的连接，
// 包装从缓冲里先交出这些字节。
func TestPipelinedClientBytes(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(time.Minute, 0))})
	frame := wsFrame(true, opText, true, []byte("hi"), lenMinimal)
	_, br := rawDial(t, gw, http.MethodGet, execPath, "websocket", frame)
	if got := readN(t, br, 4); !bytes.Equal(got, wsFrame(true, opText, false, []byte("hi"), lenMinimal)) {
		t.Fatalf("回显 %x", got)
	}
}

// 入口审计行记 101 与长连接字段；结束日志带字节数。
func TestUpgradeAuditAndBytes(t *testing.T) {
	sink, logger := newLogSink()
	reg, _ := testRegistry(t, Options{Log: logger})
	gw := newGateway(t, reg, gatewayOpts{
		backend: serve(t, echoBackend()), entry: fixedEntry(upgradeEntry(time.Minute, 0)), log: logger,
	})
	c := wsDial(t, gw, execPath, nil)
	r := readLoop(c)
	r.echo(t, c, "0123456789")
	reg.CloseWhere(ErrGroupsChanged, func(*Entry) bool { return true })
	r.expectClose(t, 4003, "group membership changed")

	audit := sink.waitFor(t, "audit", 1)[0]
	for k, v := range map[string]any{"status": float64(101), "longConn": "exec", "cluster": "c1", "jti": "jti", "closeReason": "groups_changed"} {
		if audit[k] != v {
			t.Errorf("审计行 %s = %v，期望 %v", k, audit[k], v)
		}
	}
	end := sink.waitFor(t, "longconn end", 1)[0]
	// 客户端发 10 字节载荷的掩码帧（2 + 4 + 10），收到 2 + 10 的回显与关闭帧。
	if in, _ := end["bytesIn"].(float64); in < 16 {
		t.Errorf("bytesIn = %v", end["bytesIn"])
	}
	if out, _ := end["bytesOut"].(float64); out < 12+float64(len(closeFrame(4003, "group membership changed"))) {
		t.Errorf("bytesOut = %v", end["bytesOut"])
	}
	if got := gaugeValue(reg, KindExec); got != 0 {
		t.Errorf("结束之后在用数 = %v", got)
	}
}

// 后端拒绝升级（非 101）时照常转发响应，不劫持、不补任何东西。
func TestUpgradeRejectedByBackend(t *testing.T) {
	backend := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	reg, _ := testRegistry(t, Options{})
	gw := newGateway(t, reg, gatewayOpts{backend: backend, entry: fixedEntry(upgradeEntry(time.Minute, time.Minute))})
	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(gw.URL, "http")+execTTYPath, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("期望 403：%v %v", err, resp)
	}
	_ = resp.Body.Close()
}
