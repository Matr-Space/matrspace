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
	"context"
	"errors"
	"io"
	"net"
	"net/http"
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
