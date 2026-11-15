// Package rdrepro 只用上游库与标准库复现 remotedialer 的两个数据竞争问题（总体设计 4.4 引用的 #269、#254），
// 用来核对所选版本上它们是否还在。默认跳过：设 V03_UPSTREAM_REPRO=1 并加 -race 运行，
// 见 scripts/upstream-races.sh（对 v0.6.1 与 v0.6.2 各跑一次）。
package rdrepro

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

func skipUnlessRepro(t *testing.T) {
	if os.Getenv("V03_UPSTREAM_REPRO") != "1" {
		t.Skip("set V03_UPSTREAM_REPRO=1 to run upstream reproductions")
	}
}

// TestIssue269PingCancel：连接建立后很快取消传给 ConnectToProxy 的上下文。
// ConnectToProxyWithDialer 经 ctx.Done() 分支返回时，延迟的 session.Close() 读 pingCancel，
// 与 Serve 协程里 startPings 的写之间没有先后关系。
func TestIssue269PingCancel(t *testing.T) {
	skipUnlessRepro(t)
	srv := remotedialer.New(func(*http.Request) (string, bool, error) { return "c1", true, nil },
		remotedialer.DefaultErrorWriter)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	u := "ws" + strings.TrimPrefix(ts.URL, "http")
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

// TestIssue254ConnErr：会话被拆掉时，经它拨出的连接仍在并发写。服务端会话在底层 TCP 连接被关闭后
// 由 Session.Close 逐个关闭连接（doTunnelClose 写 connection.err），与 connection.Write 读 err 并发。
func TestIssue254ConnErr(t *testing.T) {
	skipUnlessRepro(t)
	// agent 一侧的本地目标：读掉一切。
	sink, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	go func() {
		for {
			c, err := sink.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); c.Close() }()
		}
	}()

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
			t.Fatal("client did not connect")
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
			t.Fatal("client did not notice the closed session")
		}
		cancel()
		for srv.HasSession("c1") {
			time.Sleep(time.Millisecond)
		}
	}
}

// TestPingPongWriteDeadline：本验证中发现、上游没有登记的第三处竞争。wsWrapper.setupDeadline 装的
// ping 与 pong 处理函数在读协程里调用 websocket.Conn.SetWriteDeadline，不持有 wsWrapper 的锁；
// 同时写协程在锁内 WriteMessage，读 writeDeadline。gorilla/websocket 把 SetWriteDeadline 列为写方法，
// 不能与 WriteMessage 并发。客户端每 5 秒发一次 ping（常量 PingWriteInterval，不可配置），所以
// 两个方向持续有数据写时，十几秒内就会撞上。
func TestPingPongWriteDeadline(t *testing.T) {
	skipUnlessRepro(t)
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }() // 回写：客户端一侧也持续写
		}
	}()
	srv := remotedialer.New(func(*http.Request) (string, bool, error) { return "c1", true, nil },
		remotedialer.DefaultErrorWriter)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	u := "ws" + strings.TrimPrefix(ts.URL, "http")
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
			c.Close()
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
