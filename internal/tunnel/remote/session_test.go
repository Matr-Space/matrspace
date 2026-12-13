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

// 会话表的语义（RFC 0002 §9.1、§9.3、§9.7）：会话断开时已拨出的连接报 ErrSessionLost、Watch 事件、旧会话
// 60 秒无心跳让位、CloseSession、Shutdown、探测失败关闭会话；以及连接器的参数与退避。

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/internal/tunnel/inner"
)

// TestSessionLost：会话断开（网关关闭或 agent 一侧断开）时，已拨出的连接读写报 tunnel.ErrSessionLost，Connected
// 立即为假、Dial 报 ErrNoSession，Watch 收到断开事件；流自己正常结束时报 io.EOF，不算会话断开。
func TestSessionLost(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	watchCtx, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	events := f.srv.Watch(watchCtx, id)

	echo := echoListener(t)
	// 退避拉长到 1 秒：断开之后、重连之前的窗口足够核对 Connected 与 ErrNoSession。
	c := f.connector(t, id, func(o *ConnectorOptions) { o.MinBackoff, o.MaxBackoff = time.Second, time.Second })
	localTo(c, echo)
	run(t, c, http.NotFoundHandler())
	expectEvent(t, events, tunnel.SessionConnected)

	// 1. 网关关闭会话（吊销、删除等）。
	conn, err := f.srv.Dial(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	readErr := make(chan error, 1)
	go func() { _, err := conn.Read(make([]byte, 8)); readErr <- err }()
	if !f.srv.CloseSession(id) {
		t.Fatal("CloseSession 没有找到会话")
	}
	if f.srv.Connected(id) {
		t.Fatal("CloseSession 返回后仍报告有会话")
	}
	if _, err := f.srv.Dial(context.Background(), id); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("CloseSession 之后拨号：%v，期望 ErrNoSession", err)
	}
	expectEvent(t, events, tunnel.SessionDisconnected)
	select {
	case err := <-readErr:
		if !errors.Is(err, tunnel.ErrSessionLost) {
			t.Fatalf("阻塞中的读：%v，期望 ErrSessionLost", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("会话关闭后阻塞中的读没有返回")
	}
	if _, err := conn.Write([]byte("x")); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("会话关闭后写：%v，期望 ErrSessionLost", err)
	}
	_ = conn.Close()
	if f.srv.CloseSession(id) {
		t.Fatal("没有会话时 CloseSession 应返回 false")
	}

	// 2. agent 一侧断开（网络断开）。
	expectEvent(t, events, tunnel.SessionConnected)
	conn, err = f.srv.Dial(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	c.Disconnect()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Read(make([]byte, 8)); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("agent 断开后读：%v，期望 ErrSessionLost", err)
	}
	_ = conn.Close()
	expectEvent(t, events, tunnel.SessionDisconnected)

	if got := counter(f.srv.m.closed.WithLabelValues(closeRequest)); got != 1 {
		t.Fatalf("closed{closed} = %d", got)
	}
	if got := counter(f.srv.m.closed.WithLabelValues(closeEnded)); got != 1 {
		t.Fatalf("closed{ended} = %d", got)
	}

	// 3. 流自己正常结束（agent 一侧的目标关闭连接）：io.EOF，不是 ErrSessionLost。
	expectEvent(t, events, tunnel.SessionConnected)
	closer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closer.Close() }()
	go func() {
		for {
			c, err := closer.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("bye"))
			_ = c.Close()
		}
	}()
	localTo(c, closer)
	conn, err = f.srv.Dial(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != "bye" {
		t.Fatalf("正常结束的流：%q %v，期望读完 bye 后 EOF", got, err)
	}
	if !f.srv.Connected(id) {
		t.Fatal("一条流结束不应影响会话")
	}
}

// TestSessionLostDuringPooledStream：经连接池的 HTTP/2 复用连接跟随 /watch 时会话断开（网关关闭会话、agent 一侧
// 断开各一次），响应体的读报 tunnel.ErrSessionLost，而不是 io.EOF：调用方据此把它当作中断（网关返回 503、客户端
// 重新 watch），而不是 watch 正常结束（RFC 0002 §9.1、§9.7）。升级之后的 HTTP/1.1 流见 inner 包的
// TestSessionLostDuringUpgradedStream。
func TestSessionLostDuringPooledStream(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	c := f.connector(t, id)
	run(t, c, agentHandler(id))
	for name, drop := range map[string]func() bool{
		"网关关闭会话":   func() bool { return f.srv.CloseSession(id) },
		"agent 断开": c.Disconnect,
	} {
		waitFor(t, "会话", func() bool { return f.srv.Connected(id) && c.Connected() })
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		resp, err := get(ctx, f.pool.Transport(id), id, "/watch?interval=20ms")
		if err != nil {
			cancel()
			t.Fatalf("%s：%v", name, err)
		}
		if resp.ProtoMajor != 2 {
			t.Fatalf("%s：协议 %s，期望 HTTP/2（连接池的复用连接）", name, resp.Proto)
		}
		br := bufio.NewReader(resp.Body)
		if _, err := br.ReadString('\n'); err != nil {
			t.Fatalf("%s：第一条事件：%v", name, err)
		}
		if !drop() {
			t.Fatalf("%s：没有关掉会话", name)
		}
		for err == nil {
			_, err = br.ReadString('\n')
		}
		_ = resp.Body.Close()
		cancel()
		if !errors.Is(err, tunnel.ErrSessionLost) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s：会话断开后读响应体：%v，期望 ErrSessionLost", name, err)
		}
	}
}

// TestStaleSessionReplaced：同一身份已有会话时拒绝新连接；旧会话超过 StaleAfter 没有心跳则视为已死，关闭它、
// 接受新的（RFC 0002 §9.3）。
func TestStaleSessionReplaced(t *testing.T) {
	const stale = 300 * time.Millisecond
	f := newFixture(t, func(o *Options) { o.StaleAfter = stale })
	id := clusterID(1)
	cert := f.pki.agentCert(t, id)
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*cert}, RootCAs: f.pki.roots}}
	// 一个只升级、不跑会话的连接：它从不回 pong、不发 ping，相当于半死的旧会话。
	zombie, _, _, err := wsDial(&d, f.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zombie.Close() }()
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
	if _, status, _, err := wsDial(&d, f.url, nil); err == nil || status != http.StatusConflict {
		t.Fatalf("心跳尚未超时时的新连接：err=%v status=%d，期望 409", err, status)
	}

	time.Sleep(stale + 100*time.Millisecond)
	c := f.connector(t, id)
	run(t, c, agentHandler(id))
	waitFor(t, "新会话", func() bool { return c.Connected() })
	if got, err := f.healthz(t, id); err != nil || got != string(id) {
		t.Fatalf("新会话不可用：%q %v", got, err)
	}
	_ = zombie.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, _, err := zombie.NextReader(); err == nil {
		t.Fatal("旧会话的连接没有被关闭")
	}
	if got := counter(f.srv.m.closed.WithLabelValues(closeStale)); got != 1 {
		t.Fatalf("closed{stale} = %d", got)
	}

	// 活着的会话（连接器两端每 5 秒互发 ping）不会被当作已死：心跳刷新之后，新连接照样被拒绝。
	f2 := newFixture(t, func(o *Options) { o.StaleAfter = 6 * time.Second })
	c2 := f2.connector(t, id)
	run(t, c2, agentHandler(id))
	waitFor(t, "会话", func() bool { return f2.srv.Connected(id) })
	f2.srv.mu.Lock()
	ls := f2.srv.local[id]
	f2.srv.mu.Unlock()
	first := ls.lastBeat.Load()
	waitFor(t, "心跳", func() bool { return ls.lastBeat.Load() != first })
}

// TestCloseSessionDuringUpgrade：升级完成之前被要求关闭的占位不会登记成会话；按建立时间关闭只关那一个。
func TestCloseSessionDuringUpgrade(t *testing.T) {
	f := newFixture(t)
	s := f.srv
	id := clusterID(1)
	ls, _, _, err := s.claim(id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Connected(id) || len(s.LocalSessions()) != 0 {
		t.Fatal("占位不应算作会话")
	}
	if _, _, where, err := s.claim(id); err == nil || where != "local" {
		t.Fatalf("占位期间的重复登记：%q %v", where, err)
	}
	if s.CloseSessionStartedAt(id, ls.since.Add(time.Second)) {
		t.Fatal("建立时间不符时不应关闭")
	}
	if !s.CloseSession(id) {
		t.Fatal("CloseSession 应找到占位")
	}
	if ok, _ := s.establish(ls, nil, nil); ok {
		t.Fatal("被要求关闭的占位不应登记成会话")
	}
	s.mu.Lock()
	s.dropLocked(ls)
	s.mu.Unlock()
	s.handled.Done()
	if _, _, _, err := s.claim(id); err != nil {
		t.Fatalf("占位释放后应能重新登记：%v", err)
	}
	s.handled.Done()
}

// TestShutdown：退出时关闭本副本的全部会话、不再接受新会话（503），agent 退避重连到别的副本。
func TestShutdown(t *testing.T) {
	f := newFixture(t)
	var conns []*Connector
	for i := 1; i <= 3; i++ {
		c := f.connector(t, clusterID(i))
		run(t, c, agentHandler(clusterID(i)))
		conns = append(conns, c)
	}
	waitFor(t, "三个会话", func() bool { return len(f.srv.LocalSessions()) == 3 })
	var mu sync.Mutex
	var rejected []error
	late := f.connector(t, clusterID(4), func(o *ConnectorOptions) {
		o.OnError = func(err error) { mu.Lock(); rejected = append(rejected, err); mu.Unlock() }
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := f.srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(f.srv.LocalSessions()); n != 0 {
		t.Fatalf("Shutdown 之后还有 %d 个会话", n)
	}
	if got := counter(f.srv.m.closed.WithLabelValues(closeShutdown)); got != 3 {
		t.Fatalf("closed{shutdown} = %d", got)
	}
	run(t, late, agentHandler(clusterID(4)))
	waitFor(t, "退出中的副本拒绝新会话", func() bool {
		mu.Lock()
		defer mu.Unlock()
		var he *HandshakeError
		return len(rejected) > 0 && errors.As(rejected[0], &he) && he.StatusCode == http.StatusServiceUnavailable
	})
	if err := f.srv.AddPeer(context.Background(), "gw-b", "127.0.0.1:1"); err == nil {
		t.Fatal("没有配置 peering 时 AddPeer 应报错")
	}
	for _, c := range conns {
		if c.Connected() {
			t.Fatal("Shutdown 之后 agent 仍报告已连接")
		}
	}
}

// TestProberClosesUnhealthySession：网关经内层 TLS 探测本副本的会话，连续失败达到上限时关闭它，agent 重连
// （RFC 0002 §9.7；inner.Prober 与 Server 的接线）。
func TestProberClosesUnhealthySession(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	unhealthy := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unhealthy", http.StatusServiceUnavailable)
	})
	c := f.connector(t, id)
	run(t, c, unhealthy)
	waitFor(t, "会话", func() bool { return c.Connected() && f.srv.Connected(id) })
	connects := c.connects.Load()
	old := f.srv.LocalSessions()[id]
	pr := inner.NewProber(f.pool, f.srv, inner.ProberOptions{MaxFailures: 2, Timeout: 5 * time.Second})
	if closed := pr.ProbeOnce(context.Background()); len(closed) != 0 {
		t.Fatalf("第一次失败就关闭了 %v", closed)
	}
	if closed := pr.ProbeOnce(context.Background()); len(closed) != 1 || closed[0] != id {
		t.Fatalf("第二次失败后关闭 %v，期望 [%s]", closed, id)
	}
	// 关闭是同步的：返回之后不再有这个会话（agent 可能已经重连，那是建立时间不同的新会话）。
	if since, ok := f.srv.LocalSessions()[id]; ok && since.Equal(old) {
		t.Fatal("探测关闭之后旧会话仍在")
	}
	waitFor(t, "closed{probe_failed}", func() bool { return counter(f.srv.m.closed.WithLabelValues(closeProbe)) == 1 })
	waitFor(t, "agent 重连", func() bool { return c.connects.Load() > connects && f.srv.Connected(id) })
}

// TestProbeTrackerThroughTunnel：agent 记下经隧道收到的 /healthz 探测（决定 K-72）。
func TestProbeTrackerThroughTunnel(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	tracker := inner.NewProbeTracker(nil)
	c := f.connector(t, id)
	run(t, c, tracker.Wrap(agentHandler(id)))
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
	if !tracker.Last().IsZero() {
		t.Fatal("还没有探测")
	}
	pr := inner.NewProber(f.pool, f.srv, inner.ProberOptions{})
	pr.ProbeOnce(context.Background())
	if time.Since(tracker.Last()) > 10*time.Second {
		t.Fatalf("Last = %v", tracker.Last())
	}
}

// TestListenerNotWrapped：监听没有包 WrapListener 时会话照常可用，但记指标、打一次日志（写没有超时）。
func TestListenerNotWrapped(t *testing.T) {
	f := newFixtureWithPKI(t, newTestPKI(t), false)
	id := clusterID(1)
	run(t, f.connector(t, id), agentHandler(id))
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
	if got, err := f.healthz(t, id); err != nil || got != string(id) {
		t.Fatalf("%q %v", got, err)
	}
	if got := counter(f.srv.m.noWriteTimeout); got != 1 {
		t.Fatalf("write_timeout_unavailable = %d", got)
	}
}

// TestConnectorOuterALPN：hubclient 给的外层 TLS 配置带着 h2 时（与 net/http 共用的配置常见如此），连接器只
// 通告 http/1.1，WebSocket 升级照常成功；调用方的配置不被改写。
func TestConnectorOuterALPN(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	var outer *tls.Config
	c := f.connector(t, id, func(o *ConnectorOptions) {
		o.TLS.NextProtos = []string{"h2", "http/1.1"}
		outer = o.TLS
	})
	run(t, c, agentHandler(id))
	waitFor(t, "会话", func() bool { return f.srv.Connected(id) })
	if strings.Join(outer.NextProtos, ",") != "h2,http/1.1" {
		t.Fatalf("调用方的配置被改写：%v", outer.NextProtos)
	}
}

// TestConnectorOptionsAndServeOnce：参数检查（含内层 TLS 没有证书来源）与默认值；同一个连接器只能有一个 Serve。
func TestConnectorOptionsAndServeOnce(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	getCert := func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, errors.New("unused") }
	base := func() ConnectorOptions {
		return ConnectorOptions{URL: f.url, TLS: &tls.Config{}, InnerTLS: &tls.Config{GetCertificate: getCert}}
	}
	for name, mutate := range map[string]func(*ConnectorOptions){
		"明文 URL":        func(o *ConnectorOptions) { o.URL = "ws://hub.example/agent/v1/tunnel" },
		"https":         func(o *ConnectorOptions) { o.URL = "https://hub.example/agent/v1/tunnel" },
		"没有主机":          func(o *ConnectorOptions) { o.URL = "wss:///agent/v1/tunnel" },
		"URL 写错":        func(o *ConnectorOptions) { o.URL = "wss://hub example/%zz" },
		"没有外层 TLS":      func(o *ConnectorOptions) { o.TLS = nil },
		"没有内层 TLS":      func(o *ConnectorOptions) { o.InnerTLS = nil },
		"内层 TLS 没有证书来源": func(o *ConnectorOptions) { o.InnerTLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert} },
	} {
		o := base()
		mutate(&o)
		if _, err := NewConnector(o); err == nil {
			t.Fatalf("%s：NewConnector 应报错", name)
		}
	}
	for name, cfg := range map[string]*tls.Config{
		"Certificates":       {Certificates: []tls.Certificate{*f.pki.agentCert(t, id)}},
		"GetConfigForClient": {GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { return nil, nil }},
	} {
		o := base()
		o.InnerTLS = cfg
		if _, err := NewConnector(o); err != nil {
			t.Fatalf("内层 TLS 只有 %s：%v", name, err)
		}
	}
	c, err := NewConnector(base())
	if err != nil {
		t.Fatal(err)
	}
	if c.o.MinBackoff != DefaultMinBackoff || c.o.MaxBackoff != DefaultMaxBackoff || c.o.ResetAfter != DefaultResetAfter || c.o.Clock == nil {
		t.Fatalf("默认值 %+v", c.o)
	}
	if !c.ConnectedSince().IsZero() {
		t.Fatalf("还没有会话时 ConnectedSince = %s", c.ConnectedSince())
	}

	c = f.connector(t, id)
	run(t, c, agentHandler(id))
	waitFor(t, "会话", func() bool { return c.Connected() })
	if err := c.Serve(context.Background(), agentHandler(id)); !errors.Is(err, ErrAlreadyServing) {
		t.Fatalf("第二个 Serve：%v", err)
	}
	if _, err := NewServer(Options{}); err == nil {
		t.Fatal("没有 Authenticator 时 NewServer 应报错")
	}
}

// TestConnectorConnectedSinceAndOnConnect：ConnectedSince 取 hub 时钟（ClusterReport.status.tunnel.connectedSince），
// 断开时为零、重连之后是新会话的时间；OnConnect 在会话开始处理消息之前调用——它返回之前网关拨不进来，agent 在
// 这里置位的门（RFC 0002 §9.7：先刷新信任包再接受隧道请求）在第一个隧道请求到达之前已经生效。
func TestConnectorConnectedSinceAndOnConnect(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	var mu sync.Mutex
	hubNow := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	type connectEvent struct {
		since, reported time.Time
		connected       bool
	}
	connects := make(chan connectEvent, 4)
	release := make(chan struct{})
	var c *Connector
	c = f.connector(t, id, func(o *ConnectorOptions) {
		o.Clock = func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return hubNow
		}
		o.OnConnect = func(since time.Time) {
			connects <- connectEvent{since, c.ConnectedSince(), c.Connected()}
			<-release
		}
	})
	served := 0
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		served++
		mu.Unlock()
		agentHandler(id).ServeHTTP(w, r)
	})
	run(t, c, h)

	expect := func(want time.Time) {
		t.Helper()
		select {
		case ev := <-connects:
			if !ev.since.Equal(want) || !ev.reported.Equal(want) || !ev.connected {
				t.Fatalf("OnConnect 收到 %+v，期望 since=%s、ConnectedSince 相同、Connected 为真", ev, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("没有调用 OnConnect")
		}
	}
	expect(hubNow)
	waitFor(t, "网关看到会话", func() bool { return f.srv.Connected(id) })
	// OnConnect 还没返回：会话不处理消息，网关的请求到不了处理器。
	got := make(chan error, 1)
	go func() {
		_, err := f.healthz(t, id)
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("OnConnect 返回之前请求就结束了：%v", err)
	case <-time.After(300 * time.Millisecond):
	}
	mu.Lock()
	n := served
	mu.Unlock()
	if n != 0 {
		t.Fatalf("OnConnect 返回之前处理了 %d 个请求", n)
	}
	close(release)
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("OnConnect 返回之后的请求：%v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OnConnect 返回之后请求仍未完成")
	}
	if !c.ConnectedSince().Equal(hubNow) {
		t.Fatalf("ConnectedSince = %s，期望 %s（hub 时钟）", c.ConnectedSince(), hubNow)
	}

	// 断开：ConnectedSince 归零；重连之后是新会话的时间。
	mu.Lock()
	first := hubNow
	hubNow = hubNow.Add(time.Hour)
	mu.Unlock()
	if !c.Disconnect() {
		t.Fatal("Disconnect 没有关掉连接")
	}
	waitFor(t, "断开", func() bool { return !c.ConnectedSince().Equal(first) })
	expect(first.Add(time.Hour))
	waitFor(t, "重连", func() bool { return c.Connected() && f.srv.Connected(id) })
	if !c.ConnectedSince().Equal(first.Add(time.Hour)) {
		t.Fatalf("重连之后 ConnectedSince = %s", c.ConnectedSince())
	}
}

// TestConnectorServeStopsWhenInnerServerFails：内层服务起不来（ServeTLS 立即出错）时 Serve 关掉会话、返回该
// 错误，而不是占着会话让网关的每次拨号等到库的 1 分钟截止。NewConnector 已拒绝没有证书来源的配置，这里绕过它。
func TestConnectorServeStopsWhenInnerServerFails(t *testing.T) {
	f := newFixture(t)
	id := clusterID(2)
	c := f.connector(t, id)
	c.o.InnerTLS = &tls.Config{}
	done := make(chan error, 1)
	go func() { done <- c.Serve(context.Background(), agentHandler(id)) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "inner TLS server stopped") {
			t.Fatalf("Serve 返回 %v，期望内层服务停了的错误", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("内层服务起不来时 Serve 没有返回")
	}
	if c.Connected() || !c.ConnectedSince().IsZero() {
		t.Fatal("Serve 返回之后连接器仍报告有会话")
	}
	waitFor(t, "网关一侧会话结束", func() bool { return !f.srv.Connected(id) })
}

// TestBackoff：1 秒起翻倍、上限 60 秒；抖动落在 [d/2, d)（RFC 0002 §9.7）。
func TestBackoff(t *testing.T) {
	attempt := 0
	var got []time.Duration
	for i := 0; i < 9; i++ {
		var d time.Duration
		d, attempt = backoff(attempt, time.Second, time.Minute)
		got = append(got, d)
	}
	want := []int{1, 2, 4, 8, 16, 32, 60, 60, 60}
	for i := range want {
		if got[i] != time.Duration(want[i])*time.Second {
			t.Fatalf("第 %d 次退避 = %s，期望 %ds（全部 %v）", i, got[i], want[i], got)
		}
	}
	if d, _ := backoff(80, time.Second, time.Minute); d != time.Minute {
		t.Fatalf("移位溢出时 = %s", d)
	}
	for i := 0; i < 1000; i++ {
		if j := jitter(time.Second); j < 500*time.Millisecond || j >= time.Second {
			t.Fatalf("抖动 %s 超出 [0.5s, 1s)", j)
		}
	}
}

func TestHandshakeError(t *testing.T) {
	var he *HandshakeError
	forbidden := &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(bytes.NewBufferString(`{"reason":"IdentityRemoved"}`))}
	defer func() { _ = forbidden.Body.Close() }()
	err := handshakeError(forbidden, websocket.ErrBadHandshake)
	if !errors.As(err, &he) || he.StatusCode != http.StatusForbidden || he.Reason != "IdentityRemoved" || !errors.Is(err, websocket.ErrBadHandshake) {
		t.Fatalf("%#v", err)
	}
	if !strings.Contains(err.Error(), "403 IdentityRemoved") {
		t.Fatalf("Error() = %q", err.Error())
	}
	unauthorized := &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(bytes.NewBufferString("unauthorized\n"))}
	defer func() { _ = unauthorized.Body.Close() }()
	err = handshakeError(unauthorized, websocket.ErrBadHandshake)
	if !errors.As(err, &he) || he.StatusCode != http.StatusUnauthorized || he.Reason != "" || err.Error() != "tunnel handshake rejected: 401" {
		t.Fatalf("%#v", err)
	}
	other := errors.New("dial tcp: connection refused")
	if got := handshakeError(nil, other); !errors.Is(got, other) || errors.As(got, &he) {
		t.Fatalf("非握手错误应原样返回：%v", got)
	}
}

func TestWatchClosesOnCancel(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch := f.srv.Watch(ctx, clusterID(1))
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("取消后收到了事件")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后通道没有关闭")
	}
	f.srv.wmu.Lock()
	n := len(f.srv.watchers)
	f.srv.wmu.Unlock()
	if n != 0 {
		t.Fatalf("取消后仍有 %d 个订阅", n)
	}
}

// TestMetricsRegistration：指标注册到给定的 Registerer；同一个 Registerer 上第二个服务端不会 panic。
func TestMetricsRegistration(t *testing.T) {
	p := newTestPKI(t)
	reg := prometheus.NewRegistry()
	for i := 0; i < 2; i++ {
		if _, err := NewServer(Options{Authenticate: p.authenticate, Metrics: reg}); err != nil {
			t.Fatal(err)
		}
		if _, err := NewConnector(ConnectorOptions{URL: "wss://hub/agent/v1/tunnel", TLS: &tls.Config{}, InnerTLS: inner.ServerConfig(inner.ServerOptions{}), Metrics: reg}); err != nil {
			t.Fatal(err)
		}
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	for _, want := range []string{"matr_tunnel_sessions", "matr_tunnel_peer_links", "matr_agent_tunnel_connected"} {
		if !names[want] {
			t.Fatalf("没有注册 %s（已注册 %v）", want, names)
		}
	}
}
