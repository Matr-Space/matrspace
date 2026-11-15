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

package tunneltest

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
)

func echo(c net.Conn) {
	defer func() { _ = c.Close() }()
	_, _ = io.Copy(c, c)
}

func TestDialWithoutSession(t *testing.T) {
	m := New()
	if _, err := m.Dial(context.Background(), "c-1"); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("没有会话时应返回 ErrNoSession，得到 %v", err)
	}
	if m.Connected("c-1") {
		t.Fatal("没有会话时 Connected 应为 false")
	}
}

func TestDialEcho(t *testing.T) {
	m := New()
	if err := m.Connect("c-1", echo); err != nil {
		t.Fatal(err)
	}
	if err := m.Connect("c-1", echo); err == nil {
		t.Fatal("同一个集群重复登记会话应当报错")
	}

	c, err := m.Dial(context.Background(), "c-1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("回显不对：%q，%v", buf, err)
	}
}

func TestDisconnectLosesConnections(t *testing.T) {
	m := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := m.Watch(ctx, "c-1")

	if err := m.Connect("c-1", func(c net.Conn) { _, _ = io.Copy(io.Discard, c) }); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, events, tunnel.SessionConnected)

	c, err := m.Dial(context.Background(), "c-1")
	if err != nil {
		t.Fatal(err)
	}
	readErr := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		readErr <- err
	}()

	m.Disconnect("c-1")
	expectEvent(t, events, tunnel.SessionDisconnected)

	select {
	case err := <-readErr:
		if !errors.Is(err, tunnel.ErrSessionLost) {
			t.Fatalf("会话断开后读应返回 ErrSessionLost，得到 %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("会话断开后读没有返回")
	}
	if m.Connected("c-1") {
		t.Fatal("断开后 Connected 应为 false")
	}
	if _, err := m.Dial(context.Background(), "c-1"); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("断开后 Dial 应返回 ErrNoSession，得到 %v", err)
	}
}

func TestConnectHTTP(t *testing.T) {
	m := New()
	if err := m.ConnectHTTP("c-1", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})); err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect("c-1")

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return m.Dial(ctx, "c-1")
		},
	}}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://agent/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("经内存隧道的 HTTP 请求结果不对：%d %q", resp.StatusCode, body)
	}
}

func expectEvent(t *testing.T, ch <-chan tunnel.SessionEvent, want tunnel.SessionEventType) {
	t.Helper()
	select {
	case ev := <-ch:
		if ev.Type != want {
			t.Fatalf("期望事件 %s，得到 %s", want, ev.Type)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("没有收到 %s 事件", want)
	}
}
