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

// 只用上游库与标准库复现 remotedialer 的三处数据竞争（总体设计 4.4 引用的 #269、#254，以及验证 3 发现的
// ping/pong 处理函数写超时竞争），移植自验证 3 原型的 rdrepro。用来核对换版本时它们是否还在。v0.6.2 上的
// 预期（验证 3 报告第 5.3 节）：#269 与第三处在 -race 下报出竞争；#254 已修（connection.err 加了 errMu），
// 它的复现用例通过。所以默认跳过，不进 CI 的通过条件。设 MATR_TUNNEL_UPSTREAM_REPRO=1 并加 -race 运行：
//
//	MATR_TUNNEL_UPSTREAM_REPRO=1 go test -race -run TestUpstream ./internal/tunnel/remote/
//
// 本包的产品代码不用 remotedialer.Server 与 ConnectToProxy*；规避这三处的回归用例在 race_test.go 与
// pingpong_test.go。

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rancher/remotedialer"
)

func skipUnlessUpstreamRepro(t *testing.T) {
	t.Helper()
	if os.Getenv("MATR_TUNNEL_UPSTREAM_REPRO") != "1" {
		t.Skip("设 MATR_TUNNEL_UPSTREAM_REPRO=1 才运行上游问题的复现")
	}
}

func upstreamServer(t *testing.T) (*remotedialer.Server, *httptest.Server, string) {
	t.Helper()
	srv := remotedialer.New(func(*http.Request) (string, bool, error) { return "c1", true, nil },
		remotedialer.DefaultErrorWriter)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, ts, "ws" + strings.TrimPrefix(ts.URL, "http")
}

// TestUpstreamIssue269PingCancel：连接建立后很快取消传给 ConnectToProxy 的上下文。ConnectToProxyWithDialer
// 经 ctx.Done() 分支返回时，延迟的 session.Close() 读 pingCancel，与 Serve 协程里 startPings 的写之间没有
// 先后关系。
func TestUpstreamIssue269PingCancel(t *testing.T) {
	skipUnlessUpstreamRepro(t)
	_, _, u := upstreamServer(t)
	deny := func(string, string) bool { return false }
	for i := 0; i < 40; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(time.Millisecond)
			cancel()
		}()
		_ = remotedialer.ConnectToProxy(ctx, u, nil, deny, nil, nil)
		cancel()
	}
}

// TestUpstreamIssue254ConnErr：会话被拆掉时，经它拨出的连接仍在并发写。服务端会话在底层 TCP 连接被关闭后由
// Session.Close 逐个关闭连接（doTunnelClose 写 connection.err），与 connection.Write 读 err 并发。
func TestUpstreamIssue254ConnErr(t *testing.T) {
	skipUnlessUpstreamRepro(t)
	sink := sinkListener(t)
	srv := remotedialer.New(func(*http.Request) (string, bool, error) { return "c1", true, nil },
		remotedialer.DefaultErrorWriter)
	var mu sync.Mutex
	var conns []net.Conn
	ts := httptest.NewUnstartedServer(srv)
	ts.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s == http.StateHijacked || s == http.StateActive {
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}
	ts.Start()
	defer ts.Close()
	u := "ws" + strings.TrimPrefix(ts.URL, "http")
	allow := func(string, string) bool { return true }

	for round := 0; round < 20; round++ {
		ctx, cancel := context.WithCancel(context.Background())
		connected := make(chan struct{})
		var once sync.Once
		clientDone := make(chan struct{})
		go func() {
			defer close(clientDone)
			_ = remotedialer.ConnectToProxy(ctx, u, nil, allow, nil, func(context.Context, *remotedialer.Session) error {
				once.Do(func() { close(connected) })
				return nil
			})
		}()
		select {
		case <-connected:
		case <-time.After(5 * time.Second):
			t.Fatal("客户端没有连上")
		}
		for !srv.HasSession("c1") {
			time.Sleep(time.Millisecond)
		}
		var wg sync.WaitGroup
		for k := 0; k < 8; k++ {
			c, err := srv.Dialer("c1")(ctx, "tcp", sink.Addr().String())
			if err != nil {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 4096)
				for {
					if _, err := c.Write(buf); err != nil {
						return
					}
				}
			}()
		}
		time.Sleep(5 * time.Millisecond)
		// 从服务端拆会话：关闭底层 TCP 连接。
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		conns = nil
		mu.Unlock()
		wg.Wait()
		// 等客户端经结果通道返回后再取消，避免走 #269 的那条路径。
		select {
		case <-clientDone:
		case <-time.After(10 * time.Second):
			t.Fatal("客户端没有发现会话已关闭")
		}
		cancel()
		for srv.HasSession("c1") {
			time.Sleep(time.Millisecond)
		}
	}
}

// TestUpstreamPingPongWriteDeadline：验证 3 发现、上游没有登记的第三处竞争。wsWrapper.setupDeadline 装的 ping
// 与 pong 处理函数在读协程里调用 websocket.Conn.SetWriteDeadline，不持有 wsWrapper 的锁；同时写协程在锁内
// WriteMessage，读 writeDeadline。gorilla/websocket 把 SetWriteDeadline 列为写方法，不能与 WriteMessage 并发。
// 客户端每 5 秒发一次 ping（常量 PingWriteInterval，不可配置），所以两个方向持续有数据写时，十几秒内就会撞上。
func TestUpstreamPingPongWriteDeadline(t *testing.T) {
	skipUnlessUpstreamRepro(t)
	echo := echoListener(t)
	srv, ts, u := upstreamServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		_ = remotedialer.ConnectToProxy(ctx, u, nil, func(string, string) bool { return true }, nil, nil)
	}()
	for !srv.HasSession("c1") {
		time.Sleep(time.Millisecond)
	}
	stop := time.Now().Add(12 * time.Second)
	var wg sync.WaitGroup
	for k := 0; k < 4; k++ {
		c, err := srv.Dialer("c1")(ctx, "tcp", echo.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			buf := make([]byte, 1024)
			for time.Now().Before(stop) {
				if _, err := c.Write(buf); err != nil {
					return
				}
			}
			_ = c.Close()
		}()
		go func() { defer wg.Done(); _, _ = io.Copy(io.Discard, c) }()
	}
	wg.Wait()
	// 客户端从服务端关闭后经结果通道返回，再取消（不走 #269 的路径）。
	ts.CloseClientConnections()
	select {
	case <-clientDone:
	case <-time.After(10 * time.Second):
	}
	cancel()
}
