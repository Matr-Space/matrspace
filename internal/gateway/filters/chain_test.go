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

package filters

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
)

const (
	testHost   = "hub.example.internal"
	devOrigin  = "https://localhost:3000"
	execTarget = "/clusters/host/api/v1/namespaces/a/pods/web-0/exec?command=sh&tty=true"
)

// RFC 0001 §5.5 第 5 点：cookie 鉴权的升级请求必须带 Origin，且是控制台源（允许的源或同源）。
func TestWithCSRFUpgradeOrigin(t *testing.T) {
	allowed := OriginMatcher([]string{"https://" + testHost, devOrigin})
	ws := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket"}
	spdy := map[string]string{"Connection": "keep-alive, Upgrade", "Upgrade": "SPDY/3.1"}
	cases := []struct {
		name    string
		method  string
		headers map[string]string
		origin  string
		cookie  bool
		csrf    bool
		tls     bool
		allowed func(string) bool
		want    int
	}{
		{"cookie + WebSocket + 无 Origin", "GET", ws, "", true, false, true, allowed, 403},
		{"cookie + WebSocket + 他源", "GET", ws, "https://evil.example", true, false, true, allowed, 403},
		{"cookie + WebSocket + 同主机的明文源（TLS 上）", "GET", ws, "http://" + testHost, true, false, true, nil, 403},
		{"cookie + WebSocket + Origin: null", "GET", ws, "null", true, false, true, allowed, 403},
		{"cookie + WebSocket + 带路径的 Origin", "GET", ws, "https://" + testHost + "/x", true, false, true, nil, 403},
		{"cookie + WebSocket + 子域", "GET", ws, "https://a." + testHost, true, false, true, allowed, 403},
		{"cookie + WebSocket + 同源（TLS）", "GET", ws, "https://" + testHost, true, false, true, nil, 200},
		{"cookie + WebSocket + 同源，主机大小写不同", "GET", ws, "https://HUB.example.internal", true, false, true, nil, 200},
		{"cookie + WebSocket + 同源（明文）", "GET", ws, "http://" + testHost, true, false, false, nil, 200},
		{"cookie + WebSocket + 允许的源", "GET", ws, "https://" + testHost, true, false, true, allowed, 200},
		{"cookie + WebSocket + 允许的开发源", "GET", ws, devOrigin, true, false, true, allowed, 200},
		{"cookie + WebSocket 的 HEAD + 无 Origin", "HEAD", ws, "", true, false, true, allowed, 403},
		// 令牌鉴权（没有会话 cookie）的升级不查 Origin（决定 K-20）：kubectl 不发 Origin。
		{"无 cookie + WebSocket + 无 Origin", "GET", ws, "", false, false, true, allowed, 200},
		{"无 cookie + WebSocket + 他源", "GET", ws, "https://evil.example", false, false, true, allowed, 200},
		// Connection 里没有 upgrade 令牌不算升级（与 ReverseProxy 的判定相同，它会按普通请求转发）。
		{"cookie + 只有 Upgrade 头", "GET", map[string]string{"Upgrade": "websocket"}, "", true, false, true, allowed, 200},
		{"cookie + 普通 GET + 无 Origin", "GET", nil, "", true, false, true, allowed, 200},
		// SPDY 的 POST：Origin 与 CSRF 都要。
		{"cookie + SPDY POST + CSRF + 无 Origin", "POST", spdy, "", true, true, true, allowed, 403},
		{"cookie + SPDY POST + 同源 + 无 CSRF", "POST", spdy, "https://" + testHost, true, false, true, allowed, 403},
		{"cookie + SPDY POST + 同源 + CSRF", "POST", spdy, "https://" + testHost, true, true, true, allowed, 200},
		{"无 cookie + SPDY POST", "POST", spdy, "", false, false, true, allowed, 200},
		// 原有的非安全方法规则不变。
		{"cookie + POST + 无 CSRF", "POST", nil, "https://" + testHost, true, false, true, allowed, 403},
		{"cookie + POST + CSRF + 无 Origin", "POST", nil, "", true, true, true, allowed, 200},
		{"cookie + POST + CSRF + 他源", "POST", nil, "https://evil.example", true, true, true, allowed, 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := WithCSRF(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			}), tc.allowed)
			r := httptest.NewRequest(tc.method, execTarget, nil)
			r.Host = testHost
			if !tc.tls {
				r.TLS = nil
			} else if r.TLS == nil {
				r.TLS = &tls.ConnectionState{}
			}
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.cookie {
				r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "sess"})
			}
			if tc.csrf {
				r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "tok"})
				r.Header.Set(csrfHeaderName, "tok")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want || called != (tc.want == http.StatusOK) {
				t.Fatalf("状态 %d（处理器调用 %v），期望 %d：%s", w.Code, called, tc.want, w.Body)
			}
			if tc.want == http.StatusForbidden && tc.headers != nil && tc.method != "POST" &&
				!strings.Contains(w.Body.String(), "cross-origin upgrade rejected") {
				t.Fatalf("拒绝原因：%s", w.Body)
			}
		})
	}
}

// auditLog 收集 WithAudit 的审计行。
type auditLog struct {
	mu    sync.Mutex
	lines []map[string]any
}

func newAuditLog() (*auditLog, logr.Logger) {
	a := &auditLog{}
	return a, funcr.NewJSON(func(obj string) {
		var m map[string]any
		_ = json.Unmarshal([]byte(obj), &m)
		a.mu.Lock()
		a.lines = append(a.lines, m)
		a.mu.Unlock()
	}, funcr.Options{})
}

func (a *auditLog) wait(t *testing.T) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.mu.Lock()
		if len(a.lines) > 0 {
			l := a.lines[0]
			a.mu.Unlock()
			return l
		}
		a.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("等不到审计行")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 劫持（协议升级）的入口审计行记 101，而不是默认的 200（长连接规格 W7）。
func TestAuditRecords101OnHijack(t *testing.T) {
	audit, log := newAuditLog()
	h := WithAudit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_ = brw.Flush()
	}), log)
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET /x HTTP/1.1\r\nHost: h\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	status, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 101") {
		t.Fatalf("状态行 %q %v", status, err)
	}
	if got := audit.wait(t)["status"]; got != float64(101) {
		t.Fatalf("审计行 status = %v，期望 101", got)
	}
}

// 不支持劫持的 ResponseWriter：返回包着 http.ErrNotSupported 的错误，状态码不变。
func TestStatusWriterHijackUnsupported(t *testing.T) {
	sw := &statusWriter{ResponseWriter: httptest.NewRecorder(), code: http.StatusOK}
	if _, _, err := sw.Hijack(); err == nil {
		t.Fatal("httptest.ResponseRecorder 不支持劫持")
	}
	if sw.code != http.StatusOK || sw.wroteHeader {
		t.Fatalf("劫持失败时不应改状态码：%d", sw.code)
	}
}

func TestAnnotate(t *testing.T) {
	audit, log := newAuditLog()
	h := WithAudit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Annotate(r.Context(), "longConn", "exec", "cluster", "c1")
		Annotate(r.Context(), "closeReason", "idle", "cluster", "c2") // 同键替换
		Annotate(r.Context(), "status", 999, "path", "/forged")       // 保留键被忽略
		Annotate(r.Context(), 42, "non-string key", "dangling")       // 非字符串的键与落单的键被忽略
		w.WriteHeader(http.StatusTeapot)
	}), log)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/clusters/c/x", nil))
	l := audit.wait(t)
	for k, v := range map[string]any{"longConn": "exec", "cluster": "c2", "closeReason": "idle",
		"status": float64(http.StatusTeapot), "path": "/clusters/c/x"} {
		if l[k] != v {
			t.Errorf("%s = %v，期望 %v", k, l[k], v)
		}
	}
	if _, ok := l["dangling"]; ok {
		t.Error("落单的键不应写入")
	}
	// 不在 WithAudit 之内：什么也不做。
	Annotate(context.Background(), "k", "v")
}
