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

package local

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/agent/endpoint"
	"matrspace.com/matrspace/internal/tunnel"
)

// client 返回一个所有请求都经 t 拨到集群 id 的 HTTP 客户端，模拟网关的集群代理。
func client(t *Tunnel, id tunnel.ClusterID) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return t.Dial(ctx, id) },
	}}
}

func get(t *testing.T, c *http.Client, path string) (int, string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://agent"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

func TestServeAndDialAgentEndpoint(t *testing.T) {
	tun := New("c-hub")
	if tun.Connected("c-hub") {
		t.Fatal("Serve 之前不应有会话")
	}
	if _, err := tun.Dial(context.Background(), "c-hub"); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("没有会话时应返回 ErrNoSession，得到 %v", err)
	}

	watchCtx, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	events := tun.Watch(watchCtx, "c-hub")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- tun.Serve(ctx, endpoint.New(nil, nil)) }()
	waitEvent(t, events, tunnel.SessionConnected)

	if err := tun.Serve(context.Background(), endpoint.New(nil, nil)); !errors.Is(err, ErrAlreadyServing) {
		t.Fatalf("重复登记应被拒绝，得到 %v", err)
	}

	// 网关经本地隧道访问 agent 端点：/healthz 通，/k8s 在没有 impersonation 模块时为 501。
	c := client(tun, "c-hub")
	if code, body, err := get(t, c, endpoint.HealthzPath); err != nil || code != http.StatusOK || body != "ok" {
		t.Fatalf("/healthz = %d %q %v", code, body, err)
	}
	if code, _, err := get(t, c, "/k8s/api/v1/namespaces"); err != nil || code != http.StatusNotImplemented {
		t.Fatalf("/k8s = %d %v，期望 501", code, err)
	}

	// 别的集群 ID 拨不通（硬约束 3：拨号按不可变 ID）。
	if _, err := tun.Dial(context.Background(), "c-other"); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("别的集群应返回 ErrNoSession，得到 %v", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve 返回错误：%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 Serve 没有返回")
	}
	waitEvent(t, events, tunnel.SessionDisconnected)
	if tun.Connected("c-hub") {
		t.Fatal("Serve 返回后会话应已注销")
	}
}

func waitEvent(t *testing.T, ch <-chan tunnel.SessionEvent, want tunnel.SessionEventType) {
	t.Helper()
	select {
	case ev := <-ch:
		if ev.Type != want || ev.Cluster != "c-hub" {
			t.Fatalf("事件 = %+v，期望 %s", ev, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("没有在 5 秒内收到 %s", want)
	}
}

// hijacker 模拟 agent 一侧的升级：劫持连接、回 101，之后回显，直到连接出错；每条连接结束时往 done 送一次
// （满了就丢）。
func hijacker(done chan<- error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var err error
		defer func() {
			select {
			case done <- err:
			default:
			}
		}()
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		if err = brw.Flush(); err != nil {
			return
		}
		_, err = io.Copy(conn, brw)
	})
}

// serve 在后台运行 tun.Serve，等会话登记后返回取消函数与 Serve 的结果通道。
func serve(t *testing.T, tun *Tunnel, h http.Handler) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- tun.Serve(ctx, h) }()
	deadline := time.Now().Add(5 * time.Second)
	for !tun.Connected(tun.id) {
		if time.Now().After(deadline) {
			t.Fatal("会话没有登记")
		}
		time.Sleep(time.Millisecond)
	}
	return cancel, done
}

func waitServe(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve 返回错误：%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 Serve 没有返回")
	}
}

// upgrade 经 conn 发一个升级请求并读到 101，返回带缓冲的读端。
func upgrade(conn net.Conn) (*bufio.Reader, error) {
	if _, err := io.WriteString(conn, "GET /k8s/api/v1/namespaces/a/pods/web-0/exec HTTP/1.1\r\nHost: agent\r\n"+
		"Connection: Upgrade\r\nUpgrade: websocket\r\n\r\n"); err != nil {
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close() // 101 没有响应体，之后的字节留在 br 里
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return nil, errors.New(resp.Status)
	}
	return br, nil
}

func connCount(tun *Tunnel) int {
	tun.mu.Lock()
	defer tun.mu.Unlock()
	if tun.sess == nil {
		return 0
	}
	return len(tun.sess.conns)
}

// TestSessionLostOnHijackedConnection：长连接已被 agent 一侧劫持，会话结束时网关一侧正在阻塞的读、之后的
// 读与写都返回 ErrSessionLost（RFC 0002 §9.1、§9.7；长连接 W8），agent 一侧被劫持的那一端也被关闭。
func TestSessionLostOnHijackedConnection(t *testing.T) {
	tun := New("c-hub")
	agentDone := make(chan error, 1)
	cancel, done := serve(t, tun, hijacker(agentDone))
	defer cancel()

	conn, err := tun.Dial(context.Background(), "c-hub")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	br, err := upgrade(conn)
	if err != nil {
		t.Fatalf("升级失败：%v", err)
	}
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("回显 = %q, %v", buf, err)
	}
	if n := connCount(tun); n != 1 {
		t.Fatalf("会话里登记了 %d 条连接，期望 1", n)
	}

	blocked := make(chan error, 1)
	go func() {
		_, err := br.Read(make([]byte, 1))
		blocked <- err
	}()
	cancel()
	waitServe(t, done)

	select {
	case err := <-blocked:
		if !errors.Is(err, tunnel.ErrSessionLost) {
			t.Fatalf("阻塞中的读返回 %v，期望 ErrSessionLost", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("会话结束后阻塞中的读没有返回")
	}
	if _, err := conn.Read(buf); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("之后的读返回 %v，期望 ErrSessionLost", err)
	}
	if _, err := conn.Write([]byte("x")); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("之后的写返回 %v，期望 ErrSessionLost", err)
	}
	select {
	case err := <-agentDone:
		t.Logf("agent 一侧的回显结束：%v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("agent 一侧被劫持的连接没有关闭")
	}
	if _, err := tun.Dial(context.Background(), "c-hub"); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("会话结束后拨号返回 %v，期望 ErrNoSession", err)
	}
}

// TestNormalCloseIsNotSessionLost：连接自己正常结束（agent 一侧关闭，或网关一侧 Close）不算会话断开，
// 并且从会话的连接表里移除。
func TestNormalCloseIsNotSessionLost(t *testing.T) {
	tun := New("c-hub")
	cancel, done := serve(t, tun, endpoint.New(nil, nil))
	defer func() {
		cancel()
		waitServe(t, done)
	}()

	conn, err := tun.Dial(context.Background(), "c-hub")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET "+endpoint.HealthzPath+" HTTP/1.1\r\nHost: agent\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz = %d", resp.StatusCode)
	}
	// agent 一侧按 Connection: close 关闭连接：读到 EOF。
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("agent 关闭后读返回 %v，期望 EOF", err)
	}
	if n := connCount(tun); n != 1 {
		t.Fatalf("网关一侧关闭之前应仍登记着，得到 %d", n)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("自己关闭后读返回 %v，不应是 ErrSessionLost", err)
	}
	if n := connCount(tun); n != 0 {
		t.Fatalf("关闭后会话里还登记着 %d 条连接", n)
	}
}

// TestDialRacesSessionEnd 在会话结束的同时并发拨号与读写（go test -race）：拨号要么成功、要么返回
// ErrNoSession 或 ErrSessionLost；拨号成功的连接，会话结束后的读写一律返回 ErrSessionLost，没有连接漏掉。
func TestDialRacesSessionEnd(t *testing.T) {
	tun := New("c-hub")
	agentDone := make(chan error, 1)
	cancel, done := serve(t, tun, hijacker(agentDone))
	defer cancel()

	const workers = 32
	var (
		ready sync.WaitGroup
		wg    sync.WaitGroup
		mu    sync.Mutex
		bad   []error
	)
	fail := func(err error) {
		mu.Lock()
		bad = append(bad, err)
		mu.Unlock()
	}
	ready.Add(workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			first := true
			for {
				conn, err := tun.Dial(context.Background(), "c-hub")
				if err != nil {
					if !errors.Is(err, tunnel.ErrNoSession) && !errors.Is(err, tunnel.ErrSessionLost) {
						fail(err)
					}
					if first {
						ready.Done()
					}
					return
				}
				br, err := upgrade(conn)
				if first {
					ready.Done()
					first = false
				}
				if err == nil {
					_, err = br.Read(make([]byte, 1)) // agent 只回显，这里一直阻塞到会话结束
				}
				if !errors.Is(err, tunnel.ErrSessionLost) {
					fail(err)
				}
				_ = conn.Close()
			}
		}()
	}
	// 另一组不停地拨号、升级、关闭，让拨号与会话结束真正交错。
	stop := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				conn, err := tun.Dial(context.Background(), "c-hub")
				if err != nil {
					if !errors.Is(err, tunnel.ErrNoSession) && !errors.Is(err, tunnel.ErrSessionLost) {
						fail(err)
					}
					continue
				}
				if _, err := upgrade(conn); err != nil && !errors.Is(err, tunnel.ErrSessionLost) {
					fail(err)
				}
				_ = conn.Close()
			}
		}()
	}
	ready.Wait()
	time.Sleep(10 * time.Millisecond)
	cancel()
	waitServe(t, done)
	close(stop)
	wg.Wait()
	for _, err := range bad {
		t.Errorf("意外的错误：%v", err)
	}
	if n := connCount(tun); n != 0 {
		t.Fatalf("会话结束后还登记着 %d 条连接", n)
	}
}
