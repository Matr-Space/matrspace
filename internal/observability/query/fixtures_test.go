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

package query

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// 测试里的主体与集群。
const (
	admin   = "matr:user:admin"   // 平台管理员：所有集群都有权（含不存在的）
	alice   = "matr:user:alice"   // prod-1 的集群管理员
	mallory = "matr:user:mallory" // 哪里都没有权限

	prod1ID = "0b6f2c1e-8a2b-4d39-9a51-7f3c2d1e0a9b"
	prod2ID = "6f1d0c3b-2e4a-4b5c-8d6e-9f0a1b2c3d4e"
)

// testNow 是测试的时钟起点（整秒）。
var testNow = time.Unix(1765357200, 0)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeAuthz 按（用户, 集群名）给出判定，并记下调用次数。集群不存在时照样判定，与真实的 SAR 一样。
type fakeAuthz struct {
	mu      sync.Mutex
	allowed map[string]map[string]bool
	all     map[string]bool // 对任何集群名都有权的用户
	err     error
	calls   int
}

func (f *fakeAuthz) Allowed(_ context.Context, id *identity.Identity, cluster string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return false, f.err
	}
	return f.all[id.Name()] || f.allowed[id.Name()][cluster], nil
}

func (f *fakeAuthz) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type resolveResult struct {
	c   Cluster
	err error
}

// fakeResolver 按名字给出集群；seq 里有排好的结果时按次序取（模拟请求期间的删除重建）。
type fakeResolver struct {
	mu       sync.Mutex
	clusters map[string]resolveResult
	seq      map[string][]resolveResult
	calls    int
}

func (f *fakeResolver) Resolve(_ context.Context, name string) (Cluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if s := f.seq[name]; len(s) > 0 {
		f.seq[name] = s[1:]
		return s[0].c, s[0].err
	}
	if r, ok := f.clusters[name]; ok {
		return r.c, r.err
	}
	return Cluster{}, ErrClusterNotFound
}

type fakeScope struct {
	deny map[string]bool // 键：用户名 + "/" + 集群名
}

func (f *fakeScope) AllowsCluster(id *identity.Identity, cluster string) bool {
	return !f.deny[id.Name()+"/"+cluster]
}

type backendCall struct {
	kind            string
	expr, clusterID string
	start, end, at  time.Time
	step            time.Duration
}

// fakeBackend 记下每次调用；默认对区间查询给一条 matrix 序列、对即时查询给一条 vector 序列。
type fakeBackend struct {
	mu       sync.Mutex
	calls    []backendCall
	result   *Result
	err      error
	entered  chan struct{} // 非空时每次调用进入后发一个信号
	block    chan struct{} // 非空时等它关闭或上下文结束
	ignoreDL bool          // 为真时不理会截止时间
	panics   any           // 非空时每次调用以它 panic
}

func (f *fakeBackend) record(c backendCall) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

func (f *fakeBackend) wait(ctx context.Context) error {
	if f.entered != nil {
		f.entered <- struct{}{}
	}
	if f.panics != nil {
		panic(f.panics)
	}
	if f.block == nil {
		return nil
	}
	if f.ignoreDL {
		<-f.block
		return nil
	}
	select {
	case <-f.block:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeBackend) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration, clusterID string) (*Result, error) {
	f.record(backendCall{kind: "range", expr: expr, clusterID: clusterID, start: start, end: end, step: step})
	if err := f.wait(ctx); err != nil {
		return nil, err
	}
	if f.err != nil || f.result != nil {
		return f.result, f.err
	}
	return &Result{Type: ResultMatrix, Series: []Series{{
		Metric: map[string]string{"__name__": "x", "cluster_id": clusterID, "node": "n1", "instance": "10.0.0.1:10250"},
		Points: []Point{{TimestampMillis: start.UnixMilli(), Value: "0.531"}, {TimestampMillis: start.Add(step).UnixMilli(), Value: "0.498"}},
	}}}, nil
}

func (f *fakeBackend) Query(ctx context.Context, expr string, at time.Time, clusterID string) (*Result, error) {
	f.record(backendCall{kind: "instant", expr: expr, clusterID: clusterID, at: at})
	if err := f.wait(ctx); err != nil {
		return nil, err
	}
	if f.err != nil || f.result != nil {
		return f.result, f.err
	}
	return &Result{Type: ResultVector, Series: []Series{{
		Metric: map[string]string{"cluster_id": clusterID, "namespace": "kube-system", "job": "kubelet-resource"},
		Points: []Point{{TimestampMillis: at.UnixMilli(), Value: "4"}},
	}}}, nil
}

func (f *fakeBackend) Calls() []backendCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]backendCall(nil), f.calls...)
}

// env 是一个装好假依赖的处理器。
type env struct {
	t        *testing.T
	clock    *fakeClock
	authz    *fakeAuthz
	resolver *fakeResolver
	scope    *fakeScope
	backend  *fakeBackend
	handler  *Handler
	console  http.Handler // 经认证过滤器（console 通道）
	logs     *logSink
}

type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *logSink) add(prefix, args string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, prefix+" "+args)
}

func (s *logSink) Lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

func newEnv(t *testing.T, mutate ...func(*Options)) *env {
	t.Helper()
	e := &env{
		t:     t,
		clock: &fakeClock{now: testNow},
		authz: &fakeAuthz{
			all:     map[string]bool{admin: true},
			allowed: map[string]map[string]bool{alice: {"prod-1": true}},
		},
		resolver: &fakeResolver{
			clusters: map[string]resolveResult{
				"prod-1":   {c: Cluster{Name: "prod-1", ID: prod1ID}},
				"prod-2":   {c: Cluster{Name: "prod-2", ID: prod2ID}},
				"conflict": {err: ErrClusterIDConflict},
				"pending":  {err: ErrClusterNotReady},
				"broken":   {err: errors.New("cluster cache is not synced")},
				"no-id":    {c: Cluster{Name: "no-id"}},
				"bad-id":   {c: Cluster{Name: "bad-id", ID: `x"}`}},
			},
			seq: map[string][]resolveResult{},
		},
		scope:   &fakeScope{deny: map[string]bool{}},
		backend: &fakeBackend{},
		logs:    &logSink{},
	}
	o := Options{Now: e.clock.Now}
	for _, m := range mutate {
		m(&o)
	}
	log := funcr.New(e.logs.add, funcr.Options{})
	h, err := NewHandler(o, e.authz, e.resolver, e.scope, e.backend, log)
	if err != nil {
		t.Fatalf("NewHandler：%v", err)
	}
	e.handler = h
	e.console = withAuth(h, assertion.ChannelConsole)
	return e
}

// withAuth 用测试请求头里的用户与凭据类别构造 Identity（Identity 只能经认证过滤器构造）。
func withAuth(h http.Handler, ch assertion.Channel) http.Handler {
	return identity.WithAuthentication(h, identity.AuthenticatorFunc(func(r *http.Request) (*identity.Result, bool, error) {
		name := r.Header.Get("X-Test-User")
		if name == "" {
			return nil, false, nil
		}
		cred := assertion.CredentialKind(r.Header.Get("X-Test-Credential"))
		if cred == "" {
			cred = assertion.CredentialSession
		}
		return &identity.Result{User: &user.DefaultInfo{Name: name, UID: "uid-" + name}, Credential: cred}, true, nil
	}), ch)
}

// do 以 who 的身份（会话）发一个 GET。
func (e *env) do(who, target string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.doWith(e.console, http.MethodGet, who, "", target)
}

func (e *env) doWith(h http.Handler, method, who string, cred assertion.CredentialKind, target string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if who != "" {
		req.Header.Set("X-Test-User", who)
	}
	if cred != "" {
		req.Header.Set("X-Test-Credential", string(cred))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// status 解码 Kubernetes Status 形式的错误响应。
func status(t *testing.T, rec *httptest.ResponseRecorder) metav1.Status {
	t.Helper()
	var s metav1.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("错误响应不是 Status：%v；%s", err, rec.Body.String())
	}
	if s.Kind != "Status" || int(s.Code) != rec.Code {
		t.Fatalf("Status 内容不对：%+v（HTTP %d）", s, rec.Code)
	}
	return s
}

// checkSecureHeaders 核对每个响应都带的头（硬约束 5）。
func checkSecureHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	want := map[string]string{
		"Content-Type":            "application/json",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "sandbox; default-src 'none'",
		"Cache-Control":           "no-store",
	}
	for k, v := range want {
		if got := rec.Header().Values(k); len(got) != 1 || got[0] != v {
			t.Errorf("响应头 %s = %q，期望恰好一个 %q", k, got, v)
		}
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("响应不得带 Set-Cookie")
	}
}

func queryPath(id, rawQuery string) string {
	p := Prefix + "query/" + id
	if rawQuery != "" {
		p += "?" + rawQuery
	}
	return p
}

func mustDecode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(strings.NewReader(rec.Body.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("解码响应失败：%v；%s", err, rec.Body.String())
	}
	return v
}
