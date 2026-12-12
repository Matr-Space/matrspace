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

package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
)

const goodToken = "good.token.sig"

// authFunc 让函数满足 Authenticator。
type authFunc func(ctx context.Context, bearer string) error

func (f authFunc) Authenticate(ctx context.Context, bearer string) error { return f(ctx, bearer) }

// onlyGoodToken 只放行 goodToken，其余按拒绝。
var onlyGoodToken = authFunc(func(_ context.Context, bearer string) error {
	if bearer == goodToken {
		return nil
	}
	return denied(ReasonUnauthenticated)
})

// recordingForwarder 记下每次转发，按 respond 回答。
type recordingForwarder struct {
	respond func() (int, time.Duration, error)

	mu     sync.Mutex
	calls  int
	header http.Header
	body   []byte
}

func (f *recordingForwarder) Forward(_ context.Context, h http.Header, body io.Reader) (int, time.Duration, error) {
	b, err := io.ReadAll(body)
	if err != nil {
		return 0, 0, err
	}
	f.mu.Lock()
	f.calls++
	f.header, f.body = h.Clone(), b
	f.mu.Unlock()
	if f.respond == nil {
		return http.StatusNoContent, 0, nil
	}
	return f.respond()
}

func (f *recordingForwarder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func newTestServer(t *testing.T, a Authenticator, f Forwarder, opts ...ServerOption) (*Server, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	o := DefaultMemberOptions()
	o.MaxBodyBytes = 1 << 10
	return NewServer(o, a, f, logr.Discard(), append([]ServerOption{WithRegisterer(reg)}, opts...)...), reg
}

func writeRequest(token string, body []byte) *http.Request {
	r := httptest.NewRequest(http.MethodPost, WritePath, bytes.NewReader(body))
	for k, v := range remoteWriteHeaders {
		r.Header[k] = slices.Clone(v)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func serve(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

// TestServerRequestChecks 覆盖转发之前的每一道检查与它们的顺序。
func TestServerRequestChecks(t *testing.T) {
	notReady := WithReadiness(func() error { return errors.New("agent identity not ready") })
	cases := []struct {
		name    string
		req     func() *http.Request
		auth    Authenticator
		opts    []ServerOption
		code    int
		headers map[string]string // 期望的响应头
		forward bool
	}{
		{
			name: "转发", req: func() *http.Request { return writeRequest(goodToken, []byte("data")) },
			code: http.StatusNoContent, forward: true,
		},
		{
			name: "别的路径", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.URL.Path = "/api/v1/query"
				return r
			},
			code: http.StatusNotFound,
		},
		{
			name: "路径多一个斜杠", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.URL.Path = WritePath + "/"
				return r
			},
			code: http.StatusNotFound,
		},
		{
			name: "编码过的路径", req: func() *http.Request {
				return httptest.NewRequest(http.MethodPost, "/api%2Fv1/write", nil)
			},
			code: http.StatusNotFound,
		},
		{
			name: "GET", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.Method = http.MethodGet
				return r
			},
			code: http.StatusMethodNotAllowed, headers: map[string]string{"Allow": "POST"},
		},
		{
			name: "PUT", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.Method = http.MethodPut
				return r
			},
			code: http.StatusMethodNotAllowed,
		},
		{
			name: "没有令牌", req: func() *http.Request { return writeRequest("", []byte("data")) },
			code: http.StatusUnauthorized, headers: map[string]string{"WWW-Authenticate": `Bearer realm="matrspace-metrics-relay"`},
		},
		{
			name: "Basic 认证", req: func() *http.Request {
				r := writeRequest("", nil)
				r.SetBasicAuth("vmagent", "password")
				return r
			},
			code: http.StatusUnauthorized,
		},
		{
			name: "两个 Authorization 头", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.Header.Add("Authorization", "Bearer "+goodToken)
				return r
			},
			code: http.StatusUnauthorized,
		},
		{
			name: "令牌不对", req: func() *http.Request { return writeRequest("forged.token.sig", []byte("data")) },
			code: http.StatusUnauthorized,
		},
		{
			name: "令牌不对且未就绪：仍是 401，未就绪只告诉通过认证的调用方",
			req:  func() *http.Request { return writeRequest("forged.token.sig", []byte("data")) },
			opts: []ServerOption{notReady}, code: http.StatusUnauthorized,
		},
		{
			name: "复核不可用", req: func() *http.Request { return writeRequest(goodToken, nil) },
			auth: authFunc(func(context.Context, string) error {
				return fmt.Errorf("%w: connection refused", ErrUnavailable)
			}),
			code: http.StatusServiceUnavailable, headers: map[string]string{"Retry-After": "10"},
		},
		{
			name: "认证器返回不认识的错误：按不可用处理", req: func() *http.Request { return writeRequest(goodToken, nil) },
			auth: authFunc(func(context.Context, string) error { return errors.New("boom") }),
			code: http.StatusServiceUnavailable,
		},
		{
			name: "复核排不上（名额满或超出限速）", req: func() *http.Request { return writeRequest(goodToken, nil) },
			auth: authFunc(func(context.Context, string) error { return ErrBusy }),
			code: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "2"},
		},
		{
			name: "未就绪", req: func() *http.Request { return writeRequest(goodToken, []byte("data")) },
			opts: []ServerOption{notReady},
			code: http.StatusServiceUnavailable, headers: map[string]string{"Retry-After": "10"},
		},
		{
			name: "就绪", req: func() *http.Request { return writeRequest(goodToken, []byte("data")) },
			opts: []ServerOption{WithReadiness(func() error { return nil })},
			code: http.StatusNoContent, forward: true,
		},
		{
			name: "Content-Length 超限", req: func() *http.Request { return writeRequest(goodToken, make([]byte, 1<<10+1)) },
			code: http.StatusRequestEntityTooLarge,
		},
		{
			name: "分块传输、实际超限", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.Body = io.NopCloser(bytes.NewReader(make([]byte, 1<<10+1)))
				r.ContentLength = -1
				return r
			},
			code: http.StatusRequestEntityTooLarge,
		},
		{
			name: "恰好等于上限", req: func() *http.Request { return writeRequest(goodToken, make([]byte, 1<<10)) },
			code: http.StatusNoContent, forward: true,
		},
		{
			name: "读请求体失败", req: func() *http.Request {
				r := writeRequest(goodToken, nil)
				r.Body = io.NopCloser(io.MultiReader(strings.NewReader("part"), errReader{}))
				r.ContentLength = -1
				return r
			},
			code: http.StatusServiceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := tc.auth
			if a == nil {
				a = onlyGoodToken
			}
			fwd := &recordingForwarder{}
			s, _ := newTestServer(t, a, fwd, tc.opts...)
			w := serve(s, tc.req())
			if w.Code != tc.code {
				t.Fatalf("状态码 = %d，期望 %d（%s）", w.Code, tc.code, w.Body.String())
			}
			for k, v := range tc.headers {
				if got := w.Header().Get(k); got != v {
					t.Errorf("%s = %q，期望 %q", k, got, v)
				}
			}
			if forwarded := fwd.count() > 0; forwarded != tc.forward {
				t.Fatalf("转发 = %v，期望 %v", forwarded, tc.forward)
			}
			if tc.code != http.StatusNoContent {
				if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
					t.Errorf("错误回答的 Content-Type = %q", ct)
				}
				if w.Header().Get("X-Content-Type-Options") != "nosniff" {
					t.Error("错误回答缺 X-Content-Type-Options: nosniff")
				}
			} else if w.Body.Len() != 0 {
				t.Errorf("204 带了响应体 %q", w.Body.String())
			}
		})
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// TestServerForwardsOnlyAllowedHeaders：转发的是原样的请求体与白名单里的头；Authorization 不转发。
func TestServerForwardsOnlyAllowedHeaders(t *testing.T) {
	fwd := &recordingForwarder{}
	s, _ := newTestServer(t, onlyGoodToken, fwd)
	body := []byte("\x00\x01snappy\xff")
	r := writeRequest(goodToken, body)
	for k, v := range hostileHeaders {
		if k != "Authorization" {
			r.Header[k] = slices.Clone(v)
		}
	}
	if w := serve(s, r); w.Code != http.StatusNoContent {
		t.Fatalf("状态码 = %d", w.Code)
	}
	if !bytes.Equal(fwd.body, body) {
		t.Fatalf("请求体 = %q", fwd.body)
	}
	want := http.Header{}
	for k, v := range remoteWriteHeaders {
		want[k] = v
	}
	if len(fwd.header) != len(want) {
		t.Fatalf("转发的头 = %v，期望只有 %v", fwd.header, want)
	}
	for k, v := range want {
		if !slices.Equal(fwd.header.Values(k), v) {
			t.Errorf("%s = %q，期望 %q", k, fwd.header.Values(k), v)
		}
	}
}

// TestServerUpstreamMapping：上游状态码的换算（规格 X2 §4.3）。
func TestServerUpstreamMapping(t *testing.T) {
	cases := []struct {
		upstream   int
		retryAfter time.Duration
		err        error
		code       int
		wantRA     string
	}{
		{upstream: 204, code: 204},
		{upstream: 400, code: 400},
		{upstream: 413, code: 413},
		{upstream: 415, code: 415},
		{upstream: 429, code: 429, wantRA: "5"},
		{upstream: 429, retryAfter: 12 * time.Second, code: 429, wantRA: "12"},
		{upstream: 429, retryAfter: 1500 * time.Millisecond, code: 429, wantRA: "2"},
		{upstream: 503, code: 503, wantRA: "10"},
		{upstream: 503, retryAfter: 30 * time.Second, code: 503, wantRA: "30"},
		{upstream: 503, retryAfter: time.Hour, code: 503, wantRA: "300"},
		// 只有 204 算写成：别的 2xx 也是 503，数据留在 vmagent 那里重发。
		{upstream: 200, code: 503, wantRA: "10"},
		{upstream: 201, code: 503, wantRA: "10"},
		{upstream: 202, code: 503, wantRA: "10"},
		{upstream: 301, code: 503, wantRA: "10"},
		{upstream: 307, code: 503, wantRA: "10"},
		// 上游的凭据问题不告诉 vmagent（它没法处理），一律 503。
		{upstream: 401, code: 503, wantRA: "10"},
		{upstream: 403, code: 503, wantRA: "10"},
		{upstream: 404, code: 503, wantRA: "10"},
		{upstream: 405, code: 503, wantRA: "10"},
		{upstream: 409, code: 503, wantRA: "10"},
		{upstream: 500, code: 503, wantRA: "10"},
		{upstream: 502, code: 503, wantRA: "10"},
		{upstream: 504, code: 503, wantRA: "10"},
		{upstream: 500, retryAfter: time.Minute, code: 503, wantRA: "10"},
		{upstream: 0, code: 503, wantRA: "10"},
		{err: errors.New("dial tcp: connection refused"), code: 503, wantRA: "10"},
		{err: context.DeadlineExceeded, code: 503, wantRA: "10"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%d_%v_%v", tc.upstream, tc.retryAfter, tc.err), func(t *testing.T) {
			fwd := &recordingForwarder{respond: func() (int, time.Duration, error) { return tc.upstream, tc.retryAfter, tc.err }}
			s, _ := newTestServer(t, onlyGoodToken, fwd)
			w := serve(s, writeRequest(goodToken, []byte("data")))
			if w.Code != tc.code {
				t.Fatalf("状态码 = %d，期望 %d", w.Code, tc.code)
			}
			if got := w.Header().Get("Retry-After"); got != tc.wantRA {
				t.Fatalf("Retry-After = %q，期望 %q", got, tc.wantRA)
			}
		})
	}
}

// TestServerInFlightLimit：转发名额满时回 429，不排队、不读请求体；名额空出来后照常转发。
func TestServerInFlightLimit(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	fwd := FuncForwarder(func(context.Context, http.Header, io.Reader) (int, time.Duration, error) {
		if calls.Add(1) <= 2 {
			entered <- struct{}{}
			<-release
		}
		return http.StatusNoContent, 0, nil
	})
	reg := prometheus.NewRegistry()
	o := DefaultMemberOptions()
	o.MaxInFlight = 2
	s := NewServer(o, onlyGoodToken, fwd, logr.Discard(), WithRegisterer(reg))

	codes := make(chan int, 2)
	for range 2 {
		go func() { codes <- serve(s, writeRequest(goodToken, []byte("data"))).Code }()
	}
	<-entered
	<-entered
	if got := metricValues(t, reg)[metricInFlight]; got != 2 {
		t.Errorf("in_flight = %v，期望 2", got)
	}
	read := false
	r := writeRequest(goodToken, nil)
	r.Body = io.NopCloser(readFunc(func([]byte) (int, error) { read = true; return 0, io.EOF }))
	w := serve(s, r)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" {
		t.Fatalf("名额满：%d Retry-After=%q", w.Code, w.Header().Get("Retry-After"))
	}
	if read {
		t.Error("名额满时不应读请求体")
	}
	close(release)
	for range 2 {
		if c := <-codes; c != http.StatusNoContent {
			t.Fatalf("先到的请求 = %d", c)
		}
	}
	if c := serve(s, writeRequest(goodToken, []byte("data"))).Code; c != http.StatusNoContent {
		t.Fatalf("名额空出后 = %d", c)
	}
	if got := metricValues(t, reg)[metricInFlight]; got != 0 {
		t.Errorf("in_flight = %v，期望 0", got)
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// TestServerUnauthenticatedDoesNotUseSlots：没通过认证的请求不占转发名额，转发名额满时照样得 401。这里的
// 认证器是替身，只核对转发名额这一层；伪造令牌对复核名额、限速与缓存的影响见 authn_test.go 的
// TestFloodDoesNotStarvePassedToken、TestNewTokenReviewRate、TestServiceAccountLane。
func TestServerUnauthenticatedDoesNotUseSlots(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	fwd := FuncForwarder(func(context.Context, http.Header, io.Reader) (int, time.Duration, error) {
		entered <- struct{}{}
		<-release
		return http.StatusNoContent, 0, nil
	})
	o := DefaultMemberOptions()
	o.MaxInFlight = 1
	s := NewServer(o, onlyGoodToken, fwd, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
	done := make(chan int, 1)
	go func() { done <- serve(s, writeRequest(goodToken, []byte("data"))).Code }()
	<-entered
	for range 10 {
		if c := serve(s, writeRequest("forged.token.sig", []byte("data"))).Code; c != http.StatusUnauthorized {
			t.Fatalf("名额满时伪造令牌应得 401（认证在名额之前），得到 %d", c)
		}
	}
	close(release)
	if c := <-done; c != http.StatusNoContent {
		t.Fatal(c)
	}
}

func TestServerMetrics(t *testing.T) {
	fwd := &recordingForwarder{}
	s, reg := newTestServer(t, onlyGoodToken, fwd)
	serve(s, writeRequest(goodToken, []byte("12345")))
	serve(s, writeRequest(goodToken, []byte("123")))
	serve(s, writeRequest("forged.token.sig", nil))
	serve(s, writeRequest("", nil))
	fwd.respond = func() (int, time.Duration, error) { return http.StatusForbidden, 0, nil }
	serve(s, writeRequest(goodToken, []byte("1")))
	fwd.respond = func() (int, time.Duration, error) { return 0, 0, errors.New("down") }
	serve(s, writeRequest(goodToken, []byte("1")))

	expect := map[string]float64{
		metricRequests + `{code="204"}`:       2,
		metricRequests + `{code="401"}`:       2,
		metricRequests + `{code="503"}`:       2,
		metricAuth + `{result="allowed"}`:     4,
		metricAuth + `{result="denied"}`:      2,
		metricUpstream + `{code="204"}`:       2,
		metricUpstream + `{code="other"}`:     1,
		metricUpstream + `{code="error"}`:     1,
		metricBytes:                           9, // 5 + 3 + 1；没拿到回答的那次不算
		metricInFlight:                        0,
		metricAuth + `{result="busy"}`:        0,
		metricAuth + `{result="unavailable"}`: 0,
	}
	got := metricValues(t, reg)
	for k, v := range expect {
		if got[k] != v {
			t.Errorf("%s = %v，期望 %v", k, got[k], v)
		}
	}
	// 只有这些序列：标签都是固定的取值，不带令牌、ServiceAccount 或地址。
	for k := range got {
		if _, ok := expect[k]; !ok {
			t.Errorf("意外的序列 %s", k)
		}
	}
}

// metricValues 把 reg 里的计数器与仪表读成“名字{标签="值"}”到值的映射。
func metricValues(t *testing.T, reg *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, mf := range families {
		for _, m := range mf.GetMetric() {
			key := mf.GetName()
			for _, l := range m.GetLabel() {
				key += fmt.Sprintf("{%s=%q}", l.GetName(), l.GetValue())
			}
			switch {
			case m.GetCounter() != nil:
				got[key] = m.GetCounter().GetValue()
			case m.GetGauge() != nil:
				got[key] = m.GetGauge().GetValue()
			}
		}
	}
	return got
}

// TestMetricsSharedPerRegistry：同一注册处上建多个 Server 不会重复注册而 panic。
func TestMetricsSharedPerRegistry(t *testing.T) {
	reg := prometheus.NewRegistry()
	a := NewServer(DefaultHubOptions(), onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(reg))
	b := NewServer(DefaultHubOptions(), onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(reg))
	if a.m != b.m {
		t.Fatal("同一注册处应共用一套指标")
	}
	// 不设注册处时用 controller-runtime 的 metrics.Registry。
	_ = NewServer(DefaultHubOptions(), onlyGoodToken, &recordingForwarder{}, logr.Discard())
}

func TestServerNilDependencies(t *testing.T) {
	for _, s := range []*Server{
		NewServer(DefaultMemberOptions(), nil, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry())),
		NewServer(DefaultMemberOptions(), onlyGoodToken, nil, logr.Discard(), WithRegisterer(prometheus.NewRegistry())),
	} {
		if c := serve(s, writeRequest(goodToken, nil)).Code; c != http.StatusServiceUnavailable {
			t.Errorf("缺依赖时应 503，得到 %d", c)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := s.Start(ctx); err == nil {
			t.Error("缺依赖时 Start 应报错")
		}
	}
}

func TestBearerToken(t *testing.T) {
	cases := []struct {
		values []string
		token  string
		ok     bool
	}{
		{[]string{"Bearer abc"}, "abc", true},
		{[]string{"bearer abc"}, "abc", true},
		{[]string{"BEARER abc"}, "abc", true},
		{[]string{"Bearer   abc"}, "abc", true},
		{nil, "", false},
		{[]string{""}, "", false},
		{[]string{"Bearer"}, "", false},
		{[]string{"Bearer "}, "", false},
		{[]string{"Bearer abc def"}, "", false},
		{[]string{"Bearer abc\t"}, "", false},
		{[]string{"Basic dm1hZ2VudDpwdw=="}, "", false},
		{[]string{"Token abc"}, "", false},
		{[]string{"Bearerabc"}, "", false},
		{[]string{"Bearer\tabc"}, "", false},
		{[]string{"Bearer abc", "Bearer abc"}, "", false},
	}
	for _, tc := range cases {
		h := http.Header{}
		if tc.values != nil {
			h["Authorization"] = tc.values
		}
		token, ok := bearerToken(h)
		if token != tc.token || ok != tc.ok {
			t.Errorf("%q：得到 %q %v，期望 %q %v", tc.values, token, ok, tc.token, tc.ok)
		}
	}
}

func TestLogLimiter(t *testing.T) {
	l := logLimiter{every: 30 * time.Second}
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	if ok, n := l.allow(now); !ok || n != 0 {
		t.Fatalf("第一条：%v %d", ok, n)
	}
	for i := range 5 {
		if ok, _ := l.allow(now.Add(time.Duration(i+1) * time.Second)); ok {
			t.Fatal("间隔内不应再记")
		}
	}
	if ok, n := l.allow(now.Add(30 * time.Second)); !ok || n != 5 {
		t.Fatalf("间隔之后：%v，省掉 %d 条，期望 5", ok, n)
	}
}

// TestServeAndShutdown 在真实的监听上跑一遍：转发、ctx 取消后优雅关闭、监听随之关闭。
func TestServeAndShutdown(t *testing.T) {
	fwd := &recordingForwarder{}
	s, _ := newTestServer(t, onlyGoodToken, fwd)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()

	url := "http://" + ln.Addr().String() + WritePath
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader("data"))
	req.Header.Set("Authorization", "Bearer "+goodToken)
	req.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || fwd.count() != 1 {
		t.Fatalf("状态码 %d，转发 %d 次", resp.StatusCode, fwd.count())
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve 返回 %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("ctx 取消后 Serve 没有返回")
	}
	if c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		_ = c.Close()
		t.Fatal("关闭后仍在监听")
	}
}

func TestStart(t *testing.T) {
	t.Run("不起中继时等 ctx 取消", func(t *testing.T) {
		for _, addr := range []string{"", Disabled} {
			o := DefaultMemberOptions()
			o.BindAddress = addr
			o.AllowedSA = "" // 不起中继时不检查其余各项
			s := NewServer(o, nil, nil, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			err := s.Start(ctx)
			cancel()
			if err != nil {
				t.Fatalf("%q：%v", addr, err)
			}
		}
	})
	t.Run("配置有误时不监听", func(t *testing.T) {
		o := DefaultMemberOptions()
		o.BindAddress = "127.0.0.1:0"
		o.Audience = ""
		s := NewServer(o, onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
		if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "audience") {
			t.Fatalf("期望受众的错误，得到 %v", err)
		}
		o = DefaultMemberOptions()
		o.BindAddress = "127.0.0.1:http"
		s = NewServer(o, onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
		if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "invalid port") {
			t.Fatalf("期望端口的错误，得到 %v", err)
		}
	})
	t.Run("端口被占", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		o := DefaultMemberOptions()
		o.BindAddress = ln.Addr().String()
		s := NewServer(o, onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
		if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "listen") {
			t.Fatalf("期望监听失败，得到 %v", err)
		}
	})
	t.Run("监听并服务", func(t *testing.T) {
		// 先占一个空闲端口再放开，拿到一个具体的地址交给 Start。
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := probe.Addr().String()
		_ = probe.Close()
		o := DefaultMemberOptions()
		o.BindAddress = addr
		s := NewServer(o, onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Start(ctx) }()
		deadline := time.Now().Add(5 * time.Second)
		var code int
		for time.Now().Before(deadline) {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+WritePath, nil)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				code = resp.StatusCode
				_ = resp.Body.Close()
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s = %d，期望 405", WritePath, code)
		}
	})
}

func TestNeedLeaderElection(t *testing.T) {
	s := NewServer(DefaultMemberOptions(), onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
	if s.NeedLeaderElection() {
		t.Fatal("中继不需要选主")
	}
	if s.Handler() != http.Handler(s) {
		t.Fatal("Handler 应返回 Server 自己")
	}
	// 为 0 的上限取默认值。
	zero := NewServer(Options{}, onlyGoodToken, &recordingForwarder{}, logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
	if zero.opts.MaxBodyBytes != DefaultMaxBodyBytes || zero.opts.MaxInFlight != DefaultMaxInFlight || cap(zero.slots) != DefaultMaxInFlight {
		t.Fatalf("默认上限：%+v，名额 %d", zero.opts, cap(zero.slots))
	}
}
