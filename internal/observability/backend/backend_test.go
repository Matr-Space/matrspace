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

package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var testSecret = types.NamespacedName{Namespace: "matr-ext-observability", Name: "observability-backend-auth"}

// fakeSecrets 是只认一个 Secret 的 client.Reader，记录 Get 的次数。
type fakeSecrets struct {
	mu     sync.Mutex
	data   map[string][]byte // nil 表示 Secret 不存在
	err    error             // 不为空时 Get 返回它
	gets   int
	lastNN types.NamespacedName
}

func (f *fakeSecrets) Get(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	f.lastNN = key
	if f.err != nil {
		return f.err
	}
	if f.data == nil || key != testSecret {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, key.Name)
	}
	s, ok := obj.(*corev1.Secret)
	if !ok {
		return errors.New("unexpected object type")
	}
	s.Data = map[string][]byte{}
	for k, v := range f.data {
		s.Data[k] = v
	}
	return nil
}

func (f *fakeSecrets) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return errors.New("list is not allowed: the gateway may only get the auth secret")
}

func (f *fakeSecrets) set(data map[string][]byte, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data, f.err = data, err
}

func (f *fakeSecrets) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func validSecret() map[string][]byte {
	return map[string][]byte{UsernameKey: []byte("matr-gateway"), PasswordKey: []byte("s3cr3t-Pa55")}
}

// fakeClock 是可以拨动的时钟。
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// recorded 是后端替身收到的一个请求。
type recorded struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Form   url.Values
	Body   []byte
}

// fakeBackend 是 httptest 上的后端替身：记录每个请求，按 handle 回应。
type fakeBackend struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	reqs   []recorded
	handle func(w http.ResponseWriter, r *http.Request)
}

func newFakeBackend(t *testing.T) *fakeBackend {
	t.Helper()
	fb := &fakeBackend{t: t}
	fb.handle = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == WritePath {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	}
	fb.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body}
		if r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
			rec.Form, _ = url.ParseQuery(string(body))
		}
		fb.mu.Lock()
		fb.reqs = append(fb.reqs, rec)
		h := fb.handle
		fb.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(fb.srv.Close)
	return fb
}

func (fb *fakeBackend) setHandler(h func(w http.ResponseWriter, r *http.Request)) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.handle = h
}

func (fb *fakeBackend) requests() []recorded {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return slices.Clone(fb.reqs)
}

func (fb *fakeBackend) url(t *testing.T) *url.URL {
	t.Helper()
	u, err := url.Parse(fb.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// recordingTransport 记录客户端发出的每个请求的方法与路径（RFC 0001 硬约束 5 的“只有三个路径”）。
type recordingTransport struct {
	mu   sync.Mutex
	next http.RoundTripper
	seen []string
}

func (rt *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	rt.seen = append(rt.seen, r.Method+" "+r.URL.Path)
	rt.mu.Unlock()
	return rt.next.RoundTrip(r)
}

type harness struct {
	c       *Client
	fb      *fakeBackend
	secrets *fakeSecrets
	clock   *fakeClock
	rt      *recordingTransport
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	fb := newFakeBackend(t)
	secrets := &fakeSecrets{data: validSecret()}
	clock := &fakeClock{t: time.Unix(1765353600, 0)}
	c, err := New(Options{URL: fb.url(t), AuthSecret: testSecret, Now: clock.Now}, secrets, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	rt := &recordingTransport{next: c.hc.Transport}
	c.hc.Transport = rt
	return &harness{c: c, fb: fb, secrets: secrets, clock: clock, rt: rt}
}

func wantBasic(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func TestNewValidatesOptions(t *testing.T) {
	mustURL := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	reader := &fakeSecrets{}
	cases := []struct {
		name    string
		o       Options
		r       client.Reader
		wantErr string
	}{
		{"http", Options{URL: mustURL("http://vm.matr-ext-observability.svc:8428"), AuthSecret: testSecret}, reader, ""},
		{"https with trailing slash", Options{URL: mustURL("https://vm.example:8428/"), AuthSecret: testSecret}, reader, ""},
		{"nil URL", Options{AuthSecret: testSecret}, reader, "URL is required"},
		{"scheme", Options{URL: mustURL("ftp://vm:8428"), AuthSecret: testSecret}, reader, "scheme"},
		{"relative", Options{URL: mustURL("vm:8428"), AuthSecret: testSecret}, reader, "scheme"},
		{"no host", Options{URL: mustURL("http:///api"), AuthSecret: testSecret}, reader, "absolute"},
		{"user info", Options{URL: mustURL("http://admin:pw@vm:8428"), AuthSecret: testSecret}, reader, "user info"},
		{"path", Options{URL: mustURL("http://vm:8428/select/0/prometheus"), AuthSecret: testSecret}, reader, "path"},
		{"escaped path", Options{URL: mustURL("http://vm:8428/%2e%2e"), AuthSecret: testSecret}, reader, "path"},
		{"query", Options{URL: mustURL("http://vm:8428?extra_label=x"), AuthSecret: testSecret}, reader, "query"},
		{"empty query", Options{URL: mustURL("http://vm:8428?"), AuthSecret: testSecret}, reader, "query"},
		{"fragment", Options{URL: mustURL("http://vm:8428#x"), AuthSecret: testSecret}, reader, "fragment"},
		{"secret without namespace", Options{URL: mustURL("http://vm:8428"), AuthSecret: types.NamespacedName{Name: "x"}}, reader, "auth secret"},
		{"secret without name", Options{URL: mustURL("http://vm:8428"), AuthSecret: types.NamespacedName{Namespace: "x"}}, reader, "auth secret"},
		{"nil reader", Options{URL: mustURL("http://vm:8428"), AuthSecret: testSecret}, nil, "secret reader"},
		{"negative timeout", Options{URL: mustURL("http://vm:8428"), AuthSecret: testSecret, QueryTimeout: -time.Second}, reader, "negative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.o, tc.r, logr.Discard())
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				for _, u := range []string{c.writeURL, c.queryURL, c.queryRangeURL} {
					if strings.Contains(strings.TrimPrefix(u, tc.o.URL.Scheme+"://"), "//") {
						t.Fatalf("endpoint %q has a double slash", u)
					}
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("New error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

func TestHTTPClientHardening(t *testing.T) {
	h := newHarness(t)
	tr, ok := h.rt.next.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T", h.rt.next)
	}
	if tr.Proxy != nil {
		t.Error("the backend transport must not read proxy settings from the environment")
	}
	if tr.MaxIdleConnsPerHost != 16 {
		t.Errorf("MaxIdleConnsPerHost = %d, want 16", tr.MaxIdleConnsPerHost)
	}
	if !tr.DisableCompression {
		t.Error("compression must be disabled so the response cap counts decoded bytes")
	}

	// 重定向不跟随：后端回 302 到别的路径时，客户端只发出一个请求，结果按后端出错处理。
	h.fb.setHandler(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/v1/admin/tsdb/delete_series", http.StatusFound)
	})
	_, err := h.c.Query(context.Background(), "up", time.Time{}, "c-1")
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusFound {
		t.Fatalf("Query error = %v, want a StatusError with 302", err)
	}
	code, err := h.c.Write(context.Background(), []byte("x"))
	if code != http.StatusFound || !errors.As(err, &se) {
		t.Fatalf("Write = %d, %v; want 302 and a StatusError", code, err)
	}
	if n := len(h.fb.requests()); n != 2 {
		t.Fatalf("backend got %d requests, want 2 (redirects must not be followed)", n)
	}
}

// TestOnlyThreePaths：客户端发出的请求只有三个固定路径，方法都是 POST（规格 X2 §4.1）。
func TestOnlyThreePaths(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	start := time.Unix(1765353600, 0)
	if _, err := h.c.Write(ctx, []byte("payload")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := h.c.Query(ctx, `sum(up{cluster_id="c-1"})`, start, "c-1"); err != nil {
		t.Fatalf("Query: %v", err)
	}
	h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	})
	if _, err := h.c.QueryRange(ctx, `sum(up{cluster_id="c-1"})`, start, start.Add(time.Hour), 30*time.Second, "c-1"); err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	want := []string{"POST " + WritePath, "POST " + QueryPath, "POST " + QueryRangePath}
	if !slices.Equal(h.rt.seen, want) {
		t.Fatalf("requests = %v, want %v", h.rt.seen, want)
	}
	for _, r := range h.fb.requests() {
		if r.Query != "" {
			t.Errorf("%s carries a URL query %q; parameters must be in the form body", r.Path, r.Query)
		}
	}
}

func TestWriteRequestShape(t *testing.T) {
	h := newHarness(t)
	body := []byte{0x00, 0x01, 0xff, 'x'}
	code, err := h.c.Write(context.Background(), body)
	if err != nil || code != http.StatusNoContent {
		t.Fatalf("Write = %d, %v", code, err)
	}
	reqs := h.fb.requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests", len(reqs))
	}
	r := reqs[0]
	if string(r.Body) != string(body) {
		t.Errorf("body = %x, want %x", r.Body, body)
	}
	want := map[string]string{
		"Content-Type":                      "application/x-protobuf",
		"Content-Encoding":                  "snappy",
		"X-Prometheus-Remote-Write-Version": "0.1.0",
		"Authorization":                     wantBasic("matr-gateway", "s3cr3t-Pa55"),
		"Content-Length":                    "4",
	}
	for k, v := range want {
		if got := r.Header.Values(k); len(got) != 1 || got[0] != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
	for k := range r.Header {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected header %s: %q (only the remote-write headers and Authorization are sent)", k, r.Header.Values(k))
		}
	}
}

func TestWriteStatusMapping(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantCode int
		wantErr  bool
	}{
		{"204", http.StatusNoContent, "", 204, false},
		{"200", http.StatusOK, "", 200, false},
		{"400", http.StatusBadRequest, "cannot parse WriteRequest\x1b[31m", 400, true},
		{"401", http.StatusUnauthorized, "Unauthorized", 401, true},
		{"429", http.StatusTooManyRequests, "", 429, true},
		{"503", http.StatusServiceUnavailable, strings.Repeat("x", 10<<10), 503, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			code, err := h.c.Write(context.Background(), []byte("x"))
			if code != tc.wantCode || (err != nil) != tc.wantErr {
				t.Fatalf("Write = %d, %v; want %d, error %v", code, err, tc.wantCode, tc.wantErr)
			}
			if err == nil {
				return
			}
			var se *StatusError
			if !errors.As(err, &se) || se.Code != tc.status {
				t.Fatalf("error = %#v, want StatusError %d", err, tc.status)
			}
			if len(se.Message) > maxErrorBytes {
				t.Errorf("message is %d bytes, want at most %d", len(se.Message), maxErrorBytes)
			}
			if strings.ContainsRune(se.Message, 0x1b) {
				t.Errorf("message keeps control characters: %q", se.Message)
			}
		})
	}
}

func TestWriteUnreachable(t *testing.T) {
	h := newHarness(t)
	h.fb.srv.Close()
	code, err := h.c.Write(context.Background(), []byte("x"))
	if code != 0 || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Write = %d, %v; want 0 and ErrUnavailable", code, err)
	}
}

func TestWriteTimeout(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.fb.setHandler(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	h.c.writeTimeout = 50 * time.Millisecond
	code, err := h.c.Write(context.Background(), []byte("x"))
	if code != 0 || !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Write = %d, %v; want ErrUnavailable wrapping context.DeadlineExceeded", code, err)
	}
}

// TestSecretUnusable：Secret 不在或内容不合法时每次调用都返回 ErrUnavailable，后端收不到任何请求。
func TestSecretUnusable(t *testing.T) {
	cases := []struct {
		name string
		data map[string][]byte
	}{
		{"missing", nil},
		{"no username", map[string][]byte{PasswordKey: []byte("p")}},
		{"empty password", map[string][]byte{UsernameKey: []byte("u"), PasswordKey: {}}},
		{"trailing newline", map[string][]byte{UsernameKey: []byte("u"), PasswordKey: []byte("p\n")}},
		{"colon in username", map[string][]byte{UsernameKey: []byte("u:x"), PasswordKey: []byte("p")}},
		{"invalid UTF-8", map[string][]byte{UsernameKey: []byte("u"), PasswordKey: {0xff, 0xfe}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.secrets.set(tc.data, nil)
			ctx := context.Background()
			if code, err := h.c.Write(ctx, []byte("x")); code != 0 || !errors.Is(err, ErrUnavailable) {
				t.Errorf("Write = %d, %v; want ErrUnavailable", code, err)
			}
			if _, err := h.c.Query(ctx, "up", time.Time{}, "c-1"); !errors.Is(err, ErrUnavailable) {
				t.Errorf("Query error = %v, want ErrUnavailable", err)
			}
			if _, err := h.c.QueryRange(ctx, "up", time.Unix(0, 0), time.Unix(60, 0), time.Second, "c-1"); !errors.Is(err, ErrUnavailable) {
				t.Errorf("QueryRange error = %v, want ErrUnavailable", err)
			}
			if n := len(h.fb.requests()); n != 0 {
				t.Errorf("backend got %d requests without credentials", n)
			}
			// 失败之后 10 秒内不重读（不为每个请求去敲 apiserver），10 秒后重读。
			if n := h.secrets.count(); n != 1 {
				t.Errorf("secret read %d times, want 1", n)
			}
			h.secrets.set(validSecret(), nil)
			h.clock.Advance(credentialRetry)
			if code, err := h.c.Write(ctx, []byte("x")); err != nil || code != http.StatusNoContent {
				t.Errorf("after the secret appears: Write = %d, %v", code, err)
			}
			if n := h.secrets.count(); n != 2 {
				t.Errorf("secret read %d times, want 2", n)
			}
		})
	}
}

func TestSecretGetUsesConfiguredName(t *testing.T) {
	h := newHarness(t)
	if _, err := h.c.Write(context.Background(), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if h.secrets.lastNN != testSecret {
		t.Fatalf("read secret %v, want %v", h.secrets.lastNN, testSecret)
	}
}

// TestCredentialRefresh：每 60 秒重读；Secret 被删即撤销；读 apiserver 暂时失败时沿用手里的凭据。
func TestCredentialRefresh(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	write := func() (int, error) { return h.c.Write(ctx, []byte("x")) }

	if _, err := write(); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(59 * time.Second)
	if _, err := write(); err != nil {
		t.Fatal(err)
	}
	if n := h.secrets.count(); n != 1 {
		t.Fatalf("secret read %d times within 60s, want 1", n)
	}

	// 轮换：60 秒后读到新密码。
	h.secrets.set(map[string][]byte{UsernameKey: []byte("matr-gateway"), PasswordKey: []byte("rotated")}, nil)
	h.clock.Advance(time.Second)
	if _, err := write(); err != nil {
		t.Fatal(err)
	}
	reqs := h.fb.requests()
	if got := reqs[len(reqs)-1].Header.Get("Authorization"); got != wantBasic("matr-gateway", "rotated") {
		t.Fatalf("Authorization after rotation = %q", got)
	}

	// 暂时读不到：沿用已有凭据，10 秒后再读。
	h.secrets.set(validSecret(), apierrors.NewServiceUnavailable("apiserver restarting"))
	h.clock.Advance(credentialRefresh)
	if code, err := write(); err != nil || code != http.StatusNoContent {
		t.Fatalf("with a transient secret error: Write = %d, %v; want the cached credentials", code, err)
	}
	before := h.secrets.count()
	h.clock.Advance(credentialRetry - time.Second)
	if _, err := write(); err != nil {
		t.Fatal(err)
	}
	if h.secrets.count() != before {
		t.Fatal("re-read the secret before the retry interval")
	}

	// 删除 Secret 即撤销：下一次重读之后不再有凭据。
	h.secrets.set(nil, nil)
	h.clock.Advance(time.Second)
	if code, err := write(); code != 0 || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("after the secret is deleted: Write = %d, %v; want ErrUnavailable", code, err)
	}
}

// TestUnauthorizedForcesReload：后端回 401 时下一次调用重读 Secret，至多每 10 秒一次。
func TestUnauthorizedForcesReload(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })

	for i := range 5 {
		if code, _ := h.c.Write(ctx, []byte("x")); code != http.StatusUnauthorized {
			t.Fatalf("write %d: code %d", i, code)
		}
		h.clock.Advance(time.Second)
	}
	// 第一次调用读一次；第一个 401 强制重读一次；之后 10 秒内的 401 不再强制。
	if n := h.secrets.count(); n != 2 {
		t.Fatalf("secret read %d times in 5s of 401s, want 2", n)
	}
	h.clock.Advance(credentialRetry)
	if _, err := h.c.Query(ctx, "up", time.Time{}, "c-1"); err == nil {
		t.Fatal("Query succeeded against a 401 backend")
	}
	if _, err := h.c.Query(ctx, "up", time.Time{}, "c-1"); err == nil {
		t.Fatal("Query succeeded against a 401 backend")
	}
	if n := h.secrets.count(); n != 3 {
		t.Fatalf("secret read %d times, want 3 (a query 401 also forces a reload once per 10s)", n)
	}
}

// TestConcurrentCallsShareOneRead：并发的首次调用只读一次 Secret。
func TestConcurrentCallsShareOneRead(t *testing.T) {
	h := newHarness(t)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if _, err := h.c.Write(context.Background(), []byte("x")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := h.secrets.count(); n != 1 {
		t.Fatalf("secret read %d times, want 1", n)
	}
}

// TestCancelledCallerDoesNotPoisonCredentials：取消了的调用方不会让读 Secret 失败、拖累别的调用方。
func TestCancelledCallerDoesNotPoisonCredentials(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = h.c.Write(ctx, []byte("x"))
	if code, err := h.c.Write(context.Background(), []byte("x")); err != nil || code != http.StatusNoContent {
		t.Fatalf("Write after a cancelled caller = %d, %v", code, err)
	}
	if n := h.secrets.count(); n != 1 {
		t.Fatalf("secret read %d times, want 1", n)
	}
}
