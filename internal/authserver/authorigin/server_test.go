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

package authorigin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/authserver/loginlimit"
	"matrspace.com/matrspace/internal/authserver/revocation"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/scheme"
)

const (
	authOrigin = "https://auth.example.internal:30443"
	authHost   = "auth.example.internal:30443"
	username   = "alice"
	password   = "correct-horse-battery"
	aliceUID   = "uid-alice"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

// fakeRevoker 记下写撤销的请求，并把条目喂给索引（相当于 informer 收到了这条撤销）。
type fakeRevoker struct {
	mu    sync.Mutex
	calls []revocation.Request
	err   error
	feed  func(*iamv1alpha1.Revocation)
}

func (f *fakeRevoker) RevokeRequest(_ context.Context, req revocation.Request) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, req)
	if f.feed != nil {
		obj := &iamv1alpha1.Revocation{
			ObjectMeta: metav1.ObjectMeta{Name: iamv1alpha1.RevocationName(req.Type, req.Subject), Namespace: iamv1alpha1.IdentityNamespace},
			Spec:       iamv1alpha1.RevocationSpec{Type: req.Type, Subject: req.Subject, ExpiresAt: metav1.NewTime(req.ExpiresAt), Reason: req.Reason},
		}
		if req.UserUID != "" {
			obj.Labels = map[string]string{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue(req.UserUID)}
		}
		f.feed(obj)
	}
	return nil
}

type harness struct {
	srv     *Server
	handler http.Handler
	clock   *clock
	index   *revocation.Index
	feed    toolscache.ResourceEventHandlerDetailedFuncs
	revoker *fakeRevoker
	client  client.Client
}

// harnessOptions 是 newHarnessWith 的可选项。
type harnessOptions struct {
	// limiter 为空时每个 harness 新建一个：进程共用的 loginlimit.Default() 会让各用例的失败计数互相影响。
	limiter *loginlimit.Limiter
	// wrapReader 包住 Directory 读的缓存（计数、阻塞口令的读取）。
	wrapReader func(client.Reader) client.Reader
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, harnessOptions{})
}

func newHarnessWith(t *testing.T, o harnessOptions) *harness {
	t.Helper()
	hash, err := authserver.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(
		&iamv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: username, UID: aliceUID}},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: iamv1alpha1.IdentityNamespace, Name: iamv1alpha1.LocalPasswordSecretName(username),
				Labels: map[string]string{iamv1alpha1.LabelLocalUser: username}},
			Data: map[string][]byte{iamv1alpha1.LocalPasswordKey: []byte(hash)},
		},
	).Build()
	clk := &clock{t: time.Unix(1_797_000_000, 0)}
	ix := revocation.NewIndex(revocation.IndexOptions{Now: clk.Now, Registerer: prometheus.NewRegistry()})
	feed := ix.Handler().(toolscache.ResourceEventHandlerDetailedFuncs)
	ix.Freshness().MarkSynced()
	feed.AddFunc(&iamv1alpha1.Revocation{
		ObjectMeta: metav1.ObjectMeta{Name: heartbeat.Name, Namespace: iamv1alpha1.IdentityNamespace},
		Spec:       iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationToken, Subject: heartbeat.Name},
	}, false)
	rv := &fakeRevoker{feed: func(r *iamv1alpha1.Revocation) { feed.AddFunc(r, false) }}
	var reader client.Reader = c
	if o.wrapReader != nil {
		reader = o.wrapReader(c)
	}
	if o.limiter == nil {
		o.limiter = loginlimit.New(loginlimit.Options{})
	}
	srv, err := New(Config{
		Origin: authOrigin, Directory: &authserver.Directory{Reader: reader}, SessionKeys: testRing(),
		Revocations: ix, Revoker: rv, Version: "v0.3.0-test", Log: logr.Discard(), Now: clk.Now, Limiter: o.limiter,
		Authorize: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 授权端点（P2.9）的用法：有会话就放行，没有就转去登录，落后就 503。
			sess, err := srvFromCtx(r).Session(w, r)
			switch {
			case errors.Is(err, identity.ErrUnavailable):
				w.WriteHeader(http.StatusServiceUnavailable)
			case err != nil:
				srvFromCtx(r).RedirectToLogin(w, r)
			default:
				w.Header().Set("X-User", sess.UserName)
				w.WriteHeader(http.StatusOK)
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{srv: srv, clock: clk, index: ix, feed: feed, revoker: rv, client: c}
	inner := Split(srv.Handler(), http.NotFoundHandler(), authHost)
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), srvKey{}, srv)))
	})
	return h
}

type srvKey struct{}

func srvFromCtx(r *http.Request) *Server { return r.Context().Value(srvKey{}).(*Server) }

// do 发一个认证源上的请求（来源 192.0.2.10）。
func (h *harness) do(t *testing.T, method, target string, form url.Values, cookies []*http.Cookie, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return h.doFrom(t, "192.0.2.10:51000", method, target, form, cookies, hdr)
}

// doFrom 从对端地址 remote 发一个认证源上的请求。
func (h *harness) doFrom(t *testing.T, remote, method, target string, form url.Values, cookies []*http.Cookie, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, "https://"+authHost+target, body)
	req.Host = authHost
	req.RemoteAddr = remote
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

// beat 相当于 informer 收到一次心跳（注解变了），撤销列表重新新鲜。
func (h *harness) beat() {
	old := &iamv1alpha1.Revocation{ObjectMeta: metav1.ObjectMeta{Name: heartbeat.Name, Namespace: iamv1alpha1.IdentityNamespace}}
	nu := old.DeepCopy()
	nu.Annotations = map[string]string{heartbeat.AnnotationBeat: strconv.FormatInt(h.clock.Now().UnixNano(), 10)}
	h.feed.UpdateFunc(old, nu)
}

func cookieNamed(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

var sameOrigin = map[string]string{"Origin": authOrigin}

// login 登录并返回认证源的两个 cookie。
func (h *harness) login(t *testing.T, then string) (*httptest.ResponseRecorder, []*http.Cookie) {
	t.Helper()
	rec := h.do(t, http.MethodPost, LoginPath, url.Values{"username": {username}, "password": {password}, "then": {then}}, nil, sameOrigin)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("登录 = %d：%s", rec.Code, rec.Body.String())
	}
	return rec, rec.Result().Cookies()
}

// 授权请求的完整往返：未登录的授权请求转去登录页（授权请求的参数随 then 保留，回调地址没转义也一样）；
// 登录成功只种认证源的两个 cookie（__Host- 前缀、Secure、HttpOnly、SameSite=Lax、Path=/），303 回到同一个
// 授权请求；之后的授权请求认得这次会话。
func TestAuthorizeLoginRoundTrip(t *testing.T) {
	h := newHarness(t)
	authorize := "/oauth/authorize?response_type=code&client_id=claude-code&redirect_uri=http://127.0.0.1:41234/callback&state=xyz"
	rec := h.do(t, http.MethodGet, authorize, nil, nil, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("未登录的授权请求 = %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Path != LoginPath {
		t.Fatalf("应转去登录页，得到 %q", rec.Header().Get("Location"))
	}
	then := loc.Query().Get("then")
	if SafeAuthThen(then) != then {
		t.Fatalf("then = %q 应能通过 SafeAuthThen", then)
	}

	page := h.do(t, http.MethodGet, loc.String(), nil, nil, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `name="then"`) ||
		!strings.Contains(page.Body.String(), "redirect_uri=http%3A%2F%2F127.0.0.1%3A41234%2Fcallback") {
		t.Fatalf("登录页 = %d：%s", page.Code, page.Body.String())
	}
	if page.Header().Get("Content-Security-Policy") == "" || page.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("登录页缺安全头：%v", page.Header())
	}

	rec, cookies := h.login(t, then)
	if got := rec.Header().Get("Location"); got != then {
		t.Fatalf("登录后应回到授权请求 %q，得到 %q", then, got)
	}
	if len(cookies) != 2 {
		t.Fatalf("登录只种认证源的两个 cookie，得到 %v", cookies)
	}
	for _, name := range []string{CookieName, CSRFCookieName} {
		c := cookieNamed(cookies, name)
		if c == nil || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
			t.Fatalf("cookie %s 的属性不对：%+v", name, c)
		}
	}
	ok := h.do(t, http.MethodGet, then, nil, cookies, nil)
	if ok.Code != http.StatusOK || ok.Header().Get("X-User") != username {
		t.Fatalf("登录后的授权请求 = %d %q", ok.Code, ok.Header().Get("X-User"))
	}
	u, _ := url.Parse(then)
	if u.Query().Get("redirect_uri") != "http://127.0.0.1:41234/callback" {
		t.Fatalf("登录前后授权请求的参数变了：%v", u.Query())
	}

	// 已登录时打开登录页：then 合法就直接回去，否则显示已登录与登出按钮（带 CSRF 令牌）。
	if rec := h.do(t, http.MethodGet, LoginPath+"?then="+url.QueryEscape(then), nil, cookies, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != then {
		t.Fatalf("已登录时 GET /login?then= = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	signed := h.do(t, http.MethodGet, LoginPath+"?then=/console/", nil, cookies, nil)
	if signed.Code != http.StatusOK || !strings.Contains(signed.Body.String(), "Signed in as alice") ||
		!strings.Contains(signed.Body.String(), cookieNamed(cookies, CSRFCookieName).Value) {
		t.Fatalf("已登录页 = %d：%s", signed.Code, signed.Body.String())
	}
}

// 登录的拒绝路径：跨站提交 403；口令不对 401（用户不存在同样 401）；同一用户名 5 分钟内失败 10 次后 429，
// 窗口过去后恢复；不合法的 then 登录后留在登录页，不跳到别处；主入口的会话 cookie 在认证源不算登录。
func TestLoginRejections(t *testing.T) {
	h := newHarness(t)
	form := func(user, pw string) url.Values {
		return url.Values{"username": {user}, "password": {pw}, "then": {"https://evil.example/"}}
	}
	if rec := h.do(t, http.MethodPost, LoginPath, form(username, password), nil, map[string]string{"Origin": "https://hub.example.internal:30443"}); rec.Code != http.StatusForbidden {
		t.Fatalf("主入口源上提交的登录应 403，得到 %d", rec.Code)
	}
	if rec := h.do(t, http.MethodPost, LoginPath, form(username, password), nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
		t.Fatalf("跨站提交的登录应 403，得到 %d", rec.Code)
	}
	if rec := h.do(t, http.MethodPost, LoginPath, form("nobody", password), nil, sameOrigin); rec.Code != http.StatusUnauthorized {
		t.Fatalf("不存在的用户应 401，得到 %d", rec.Code)
	}
	for i := 0; i < loginlimit.DefaultLimit-1; i++ {
		if rec := h.do(t, http.MethodPost, LoginPath, form(username, "wrong-password-x"), nil, sameOrigin); rec.Code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次错误口令应 401，得到 %d", i+1, rec.Code)
		}
	}
	if rec := h.do(t, http.MethodPost, LoginPath, form(username, password), nil, sameOrigin); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("失败 10 次后应 429（口令对也一样），得到 %d", rec.Code)
	}
	h.clock.Advance(loginlimit.DefaultWindow)
	rec := h.do(t, http.MethodPost, LoginPath, form(username, password), nil, sameOrigin)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != LoginPath {
		t.Fatalf("窗口过去后登录成功，不合法的 then 留在登录页：%d %q", rec.Code, rec.Header().Get("Location"))
	}

	mainCodec, _ := authserver.NewSessionCodec("session-aaaaaaaaaaaa", testRing().keys["session-aaaaaaaaaaaa"])
	v, _ := mainCodec.Encode(authserver.NewSession(username, aliceUID, authserver.MethodPassword, authserver.ProviderLocal, h.clock.Now()))
	page := h.do(t, http.MethodGet, LoginPath, nil, []*http.Cookie{{Name: authserver.SessionCookieName, Value: v}, {Name: CookieName, Value: v}}, nil)
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), "Signed in") {
		t.Fatalf("主入口的会话 cookie 不应在认证源算登录：%d", page.Code)
	}

	if rec := h.do(t, http.MethodPut, LoginPath, nil, nil, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT /login = %d", rec.Code)
	}
}

// 会话每次使用都核对：会话被撤销（Session 条目，例如别处登出）、该用户此后有 User 条目（强制下线、改口令）、
// 用户被禁用都算未登录；撤销列表落后时 503，不放行也不当作未登录。
func TestSessionChecks(t *testing.T) {
	h := newHarness(t)
	_, cookies := h.login(t, "")
	authorize := "/oauth/authorize?client_id=x"
	if rec := h.do(t, http.MethodGet, authorize, nil, cookies, nil); rec.Code != http.StatusOK {
		t.Fatalf("登录后 = %d", rec.Code)
	}

	// 撤销列表落后（心跳停了 60 秒以上）：503。
	h.clock.Advance(heartbeat.MaxAge + time.Second)
	if rec := h.do(t, http.MethodGet, authorize, nil, cookies, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("撤销列表落后时授权端点应 503，得到 %d", rec.Code)
	}
	page := h.do(t, http.MethodGet, LoginPath, nil, cookies, nil)
	if page.Code != http.StatusServiceUnavailable || page.Header().Get("Retry-After") != "5" {
		t.Fatalf("撤销列表落后时登录页应 503 + Retry-After: 5，得到 %d %q", page.Code, page.Header().Get("Retry-After"))
	}
	// 心跳恢复。
	h.beat()
	if rec := h.do(t, http.MethodGet, authorize, nil, cookies, nil); rec.Code != http.StatusOK {
		t.Fatalf("心跳恢复后 = %d", rec.Code)
	}

	// 用户此后被强制下线：User 条目的 notBefore 晚于这次登录。
	nb := h.clock.Now()
	h.feed.AddFunc(&iamv1alpha1.Revocation{
		ObjectMeta: metav1.ObjectMeta{Name: iamv1alpha1.UserRevocationName(aliceUID, nb), Namespace: iamv1alpha1.IdentityNamespace},
		Spec: iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationUser, Subject: aliceUID,
			NotBefore: &metav1.Time{Time: nb}, ExpiresAt: metav1.NewTime(nb.Add(time.Hour))},
	}, false)
	rec := h.do(t, http.MethodGet, authorize, nil, cookies, nil)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), LoginPath) {
		t.Fatalf("强制下线之后应转去登录，得到 %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// 重新登录（晚于 notBefore）之后照常。
	h.clock.Advance(time.Second)
	_, cookies = h.login(t, "")
	if rec := h.do(t, http.MethodGet, authorize, nil, cookies, nil); rec.Code != http.StatusOK {
		t.Fatalf("重新登录后 = %d", rec.Code)
	}

	// 用户被禁用。
	var u iamv1alpha1.User
	if err := h.client.Get(t.Context(), client.ObjectKey{Name: username}, &u); err != nil {
		t.Fatal(err)
	}
	u.Spec.Disabled = true
	if err := h.client.Update(t.Context(), &u); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(t, http.MethodGet, authorize, nil, cookies, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("用户禁用后应转去登录，得到 %d", rec.Code)
	}
}

// 滑动续期：空闲期过半之后再用，换发 cookie，空闲到期顺延，绝对到期不变。
func TestSessionRenewal(t *testing.T) {
	h := newHarness(t)
	_, cookies := h.login(t, "")
	h.clock.Advance(authserver.SessionIdleTimeout/2 + time.Minute)
	h.beat()
	rec := h.do(t, http.MethodGet, "/oauth/authorize", nil, cookies, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("续期前 = %d", rec.Code)
	}
	renewed := cookieNamed(rec.Result().Cookies(), CookieName)
	if renewed == nil {
		t.Fatal("空闲期过半后应换发 cookie")
	}
	h.clock.Advance(authserver.SessionIdleTimeout/2 + time.Minute)
	h.beat()
	if rec := h.do(t, http.MethodGet, "/oauth/authorize", nil, cookies, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("旧 cookie 空闲到期后应转去登录，得到 %d", rec.Code)
	}
	if rec := h.do(t, http.MethodGet, "/oauth/authorize", nil, []*http.Cookie{renewed}, nil); rec.Code != http.StatusOK {
		t.Fatalf("换发的 cookie 应仍有效，得到 %d", rec.Code)
	}
}

// 登出（MCP 规格第 8 节）：要 Origin 等于认证源与双重提交；写 Session 撤销条目（到期取会话的绝对到期，
// 带用户 UID）后清 cookie；之后同一个 cookie 不再算登录。撤销写不进时 503 且不清 cookie。
func TestLogout(t *testing.T) {
	h := newHarness(t)
	_, cookies := h.login(t, "")
	csrf := cookieNamed(cookies, CSRFCookieName).Value

	if rec := h.do(t, http.MethodGet, LogoutPath, nil, cookies, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /logout = %d", rec.Code)
	}
	if rec := h.do(t, http.MethodPost, LogoutPath, url.Values{CSRFField: {"wrong"}}, cookies, sameOrigin); rec.Code != http.StatusForbidden {
		t.Fatalf("CSRF 令牌不对应 403，得到 %d", rec.Code)
	}
	if rec := h.do(t, http.MethodPost, LogoutPath, url.Values{CSRFField: {csrf}}, cookies, map[string]string{"Origin": "https://evil.example"}); rec.Code != http.StatusForbidden {
		t.Fatalf("跨源登出应 403，得到 %d", rec.Code)
	}

	h.revoker.err = errors.New("apiserver unavailable")
	rec := h.do(t, http.MethodPost, LogoutPath, url.Values{CSRFField: {csrf}}, cookies, sameOrigin)
	if rec.Code != http.StatusServiceUnavailable || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("撤销写不进时应 503 且不清 cookie，得到 %d %v", rec.Code, rec.Result().Cookies())
	}
	h.revoker.err = nil

	// 请求头形式的双重提交也接受。
	rec = h.do(t, http.MethodPost, LogoutPath, nil, cookies, map[string]string{"Origin": authOrigin, authserver.CSRFHeaderName: csrf})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != LoginPath {
		t.Fatalf("登出 = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge >= 0 {
			t.Fatalf("登出应清掉 cookie %s", c.Name)
		}
	}
	if len(h.revoker.calls) != 1 {
		t.Fatalf("应写一条撤销，得到 %+v", h.revoker.calls)
	}
	call := h.revoker.calls[0]
	sess, _ := h.srv.codec.decode(cookieNamed(cookies, CookieName).Value, h.clock.Now())
	// 带上会话的用户 UID：条目打用户标签，接近上限时能升级、能合并，长连接按用户断开。
	if call.Type != iamv1alpha1.RevocationSession || call.Subject != sess.ID || call.UserUID != aliceUID || sess.UserUID != aliceUID ||
		!call.ExpiresAt.Equal(time.Unix(sess.Expiry, 0)) || !call.NotBefore.IsZero() || call.Reason != iamv1alpha1.RevocationReasonLogout {
		t.Fatalf("撤销条目 = %+v", call)
	}
	if rec := h.do(t, http.MethodGet, "/oauth/authorize", nil, cookies, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("登出后同一个 cookie 不应再算登录，得到 %d", rec.Code)
	}

	// 没有会话时登出只清 cookie。
	rec = h.do(t, http.MethodPost, LogoutPath, url.Values{CSRFField: {csrf}}, []*http.Cookie{cookieNamed(cookies, CSRFCookieName)}, sameOrigin)
	if rec.Code != http.StatusSeeOther || len(h.revoker.calls) != 1 {
		t.Fatalf("没有会话时登出 = %d，撤销 %d 条", rec.Code, len(h.revoker.calls))
	}
}

// 接上真的写入方（revocation.Writer）：登出写的 Session 条目打上该用户的标签，接近上限时能升级为 User
// 条目、能被合并；索引收到它时 OnRevoke 拿到 UserHash，长连接能按用户找到要断开的连接。
func TestLogoutWritesUserLabelledRevocation(t *testing.T) {
	h := newHarness(t)
	_, cookies := h.login(t, "")
	h.srv.cfg.Revoker = &revocation.Writer{Client: h.client, Now: h.clock.Now, Registerer: prometheus.NewRegistry()}
	var hooked []revocation.Entry
	h.index.OnRevoke(func(e revocation.Entry) { hooked = append(hooked, e) })

	rec := h.do(t, http.MethodPost, LogoutPath, url.Values{CSRFField: {cookieNamed(cookies, CSRFCookieName).Value}}, cookies, sameOrigin)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("登出 = %d：%s", rec.Code, rec.Body.String())
	}
	sess, err := h.srv.codec.decode(cookieNamed(cookies, CookieName).Value, h.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	var got iamv1alpha1.Revocation
	key := client.ObjectKey{Namespace: iamv1alpha1.IdentityNamespace, Name: iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, sess.ID)}
	if err := h.client.Get(t.Context(), key, &got); err != nil {
		t.Fatalf("应写出 Session 条目：%v", err)
	}
	if got.Labels[iamv1alpha1.LabelOAuthUser] != iamv1alpha1.OAuthLabelValue(aliceUID) {
		t.Fatalf("Session 条目应打用户标签，得到 %v", got.Labels)
	}
	h.feed.AddFunc(&got, false)
	if len(hooked) != 1 || hooked[0].UserHash != iamv1alpha1.OAuthLabelValue(aliceUID) {
		t.Fatalf("OnRevoke 应拿到 UserHash，得到 %+v", hooked)
	}
}

// 没有接上的授权端点与重新认证回 501；只接受 GET 与 POST。CSRFToken 在没有 cookie 时生成并写入。
func TestDelegatesAndCSRFToken(t *testing.T) {
	h := newHarness(t)
	srv, err := New(Config{Origin: authOrigin, Directory: h.srv.cfg.Directory, SessionKeys: testRing(), Revocations: h.index, Revoker: h.revoker})
	if err != nil {
		t.Fatal(err)
	}
	split := Split(srv.Handler(), http.NotFoundHandler(), authHost)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, AuthorizePath, http.StatusNotImplemented},
		{http.MethodPost, ReauthPath, http.StatusNotImplemented},
		{http.MethodDelete, AuthorizePath, http.StatusMethodNotAllowed},
	} {
		req := httptest.NewRequest(tc.method, "https://"+authHost+tc.path, nil)
		req.Host = authHost
		rec := httptest.NewRecorder()
		split.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s = %d，期望 %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}

	rec := httptest.NewRecorder()
	tok := srv.CSRFToken(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize", nil))
	c := cookieNamed(rec.Result().Cookies(), CSRFCookieName)
	if c == nil || c.Value != tok || !validCSRFToken(tok) {
		t.Fatalf("CSRFToken 应生成并写入 cookie：%q %+v", tok, c)
	}
	req := httptest.NewRequest(http.MethodGet, "/oauth/authorize", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	if again := srv.CSRFToken(rec, req); again != tok || len(rec.Result().Cookies()) != 0 {
		t.Fatal("已有令牌时应原样返回、不重写 cookie")
	}
	post := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(url.Values{CSRFField: {tok}}.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(c)
	if err := post.ParseForm(); err != nil {
		t.Fatal(err)
	}
	if !srv.CheckCSRF(post) {
		t.Fatal("令牌一致时 CheckCSRF 应通过")
	}
	post.PostForm.Set(CSRFField, newCSRFToken())
	if srv.CheckCSRF(post) {
		t.Fatal("令牌不一致时 CheckCSRF 应失败")
	}
}

func TestNewValidates(t *testing.T) {
	h := newHarness(t)
	good := Config{Origin: authOrigin, Directory: h.srv.cfg.Directory, SessionKeys: testRing(), Revocations: h.index, Revoker: h.revoker}
	for name, mutate := range map[string]func(*Config){
		"http":    func(c *Config) { c.Origin = "http://auth.example.internal" },
		"带路径":     func(c *Config) { c.Origin = authOrigin + "/x" },
		"没有目录":    func(c *Config) { c.Directory = nil },
		"没有密钥":    func(c *Config) { c.SessionKeys = nil },
		"没有撤销列表":  func(c *Config) { c.Revocations = nil },
		"没有撤销写入方": func(c *Config) { c.Revoker = nil },
	} {
		cfg := good
		mutate(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s：New 应报错", name)
		}
	}
	srv, err := New(good)
	if err != nil || srv.Origin() != authOrigin {
		t.Fatalf("New(good) = %v, %v", srv, err)
	}
}
