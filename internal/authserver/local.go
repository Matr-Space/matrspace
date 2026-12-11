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

package authserver

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

//go:embed login.html
var loginHTML string

var loginTemplate = template.Must(template.New("login").Parse(loginHTML))

// Local 是 v0.3.0-alpha.1 的授权服务器子集（决定 R-2）：本地用户的口令登录、浏览器会话、登出与
// userinfo。OIDC / OAuth 2.1、上游身份源、个人访问令牌、MCP 令牌随授权服务器的完整实现补上
// （RFC 0001 §6、§8；验证 4 选定 authelia.com/provider/oauth2，决定 C-1）。
//
// 与设计的出入（已知，记在发行说明）：登录页与控制台同源，没有独立的认证源（决定 H-2 要求另一个
// 主机名）；撤销只在进程内存里（RFC 0001 §8.3 的撤销列表随授权服务器补上），网关重启后已登出的
// cookie 在空闲期内仍可用。
type Local struct {
	Directory *Directory
	Codec     *SessionCodec
	// Version 显示在登录页上。
	Version string
	// OriginAllowed 判断浏览器带来的 Origin 是否是 hub 自己的源（RFC 0001 §6.2）。为空时只接受与
	// Host 相同的源。
	OriginAllowed func(origin string) bool
	Log           logr.Logger
	// Now 供测试替换时钟。
	Now func() time.Time

	limiter failureLimiter
	revoked sync.Map // 会话 ID -> 绝对到期

	hooksMu  sync.Mutex
	onRevoke []func(sessionID, userName string)
}

const (
	// MethodPassword 是口令登录的认证方式。
	MethodPassword = "pwd"
	// ProviderLocal 是本地用户的身份源。
	ProviderLocal = "local"
)

func (l *Local) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Handler 处理 /login、/logout 与 /oauth/userinfo；网关交到这里的其余路径（/oauth/direct/... 等，见
// Endpoints）返回 501。
func (l *Local) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/login", l.serveLogin)
	mux.HandleFunc("/logout", l.serveLogout)
	mux.HandleFunc("/oauth/userinfo", l.serveUserInfo)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeStatus(w, http.StatusNotImplemented, "NotImplemented",
			"not implemented in v0.3.0-alpha.1: "+r.URL.Path+" (RFC 0001 §6, §8)")
	})
	return mux
}

type loginPage struct {
	Version, Then, Username, Error string
}

func securityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

// SafeThen 只接受控制台里的相对路径，挡住开放重定向。
func SafeThen(then string) string {
	const fallback = "/console/"
	if then == "" || !strings.HasPrefix(then, "/console/") && then != "/console" ||
		strings.Contains(then, "//") || strings.ContainsAny(then, "\\\r\n\t") {
		return fallback
	}
	u, err := url.Parse(then)
	if err != nil || u.IsAbs() || u.Host != "" {
		return fallback
	}
	return then
}

func (l *Local) renderLogin(w http.ResponseWriter, status int, p loginPage) {
	securityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	p.Version = l.Version
	if err := loginTemplate.Execute(w, p); err != nil {
		l.Log.Error(err, "render login page")
	}
}

func (l *Local) serveLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// 已登录时直接回控制台。
		if s, err := l.sessionFrom(r); err == nil && s != nil {
			http.Redirect(w, r, SafeThen(r.URL.Query().Get("then")), http.StatusSeeOther)
			return
		}
		l.renderLogin(w, http.StatusOK, loginPage{Then: SafeThen(r.URL.Query().Get("then"))})
	case http.MethodPost:
		l.handleLogin(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "method not allowed")
	}
}

func (l *Local) originOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		// 不带 Origin 的表单提交：SameSite=Lax 的 cookie 本来就不会跨站发出；登录本身不依赖已有
		// cookie，这里按 Sec-Fetch-Site 再拦一次跨站。
		site := r.Header.Get("Sec-Fetch-Site")
		return site == "" || site == "same-origin" || site == "none"
	}
	if l.OriginAllowed != nil && l.OriginAllowed(origin) {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

func (l *Local) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !l.originOK(r) {
		writeStatus(w, http.StatusForbidden, "Forbidden", "cross-origin login rejected")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeStatus(w, http.StatusBadRequest, "BadRequest", "invalid form")
		return
	}
	then := SafeThen(r.PostForm.Get("then"))
	name := strings.TrimSpace(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	ip := clientIP(r)
	page := loginPage{Then: then, Username: name}

	if !l.limiter.allow(ip, name, l.now()) {
		l.Log.Info("login throttled", "user", name, "remote", ip)
		page.Error = "尝试次数过多，请稍后再试 · Too many attempts, try again later"
		l.renderLogin(w, http.StatusTooManyRequests, page)
		return
	}
	u, err := l.authenticatePassword(r.Context(), name, password)
	if err != nil {
		l.limiter.fail(ip, name, l.now())
		l.Log.Info("login failed", "user", name, "remote", ip, "reason", err.Error())
		page.Error = "用户名或密码不正确 · Invalid username or password"
		l.renderLogin(w, http.StatusUnauthorized, page)
		return
	}
	l.limiter.reset(ip, name)
	now := l.now()
	s := NewSession(u.name, u.uid, MethodPassword, ProviderLocal, now)
	value, err := l.Codec.Encode(s)
	if err != nil {
		l.Log.Error(err, "encode session")
		writeStatus(w, http.StatusInternalServerError, "InternalError", "internal error")
		return
	}
	exp := time.Unix(s.Expiry, 0)
	SetSessionCookie(w, value, exp)
	SetCSRFCookie(w, randomToken(24), exp)
	l.Log.Info("login succeeded", "user", u.name, "remote", ip, "session", s.ID)
	securityHeaders(w)
	http.Redirect(w, r, then, http.StatusSeeOther)
}

type authedUser struct{ name, uid string }

var errBadCredentials = errors.New("bad credentials")

func (l *Local) authenticatePassword(ctx context.Context, name, password string) (*authedUser, error) {
	if name == "" || password == "" || len(name) > 253 {
		return nil, errBadCredentials
	}
	hash, err := l.Directory.PasswordHash(ctx, name)
	if err != nil {
		// 用户不存在时也算一次哈希，响应时间不泄露用户是否存在。
		_, _ = VerifyPassword(dummyHash(), password)
		return nil, errBadCredentials
	}
	ok, err := VerifyPassword(hash, password)
	if err != nil || !ok {
		return nil, errBadCredentials
	}
	u, err := l.Directory.User(ctx, name)
	if err != nil || u.Spec.Disabled || u.DeletionTimestamp != nil {
		return nil, errBadCredentials
	}
	return &authedUser{name: u.Name, uid: string(u.UID)}, nil
}

// dummyHash 是一份固定口令的哈希，只用来在用户不存在时消耗同样的时间。
var dummyHash = sync.OnceValue(func() string {
	h, err := HashPassword("matrspace-dummy-password")
	if err != nil {
		panic(err)
	}
	return h
})

func (l *Local) sessionFrom(r *http.Request) (*Session, error) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil {
		return nil, ErrInvalidSession
	}
	s, err := l.Codec.Decode(c.Value, l.now())
	if err != nil {
		return nil, err
	}
	if _, revoked := l.revoked.Load(s.ID); revoked {
		return nil, ErrInvalidSession
	}
	return s, nil
}

// CheckCSRF 核对双重提交：请求头 X-CSRF-Token 与 cookie __Host-matr-csrf 相等且非空。
func CheckCSRF(r *http.Request) bool {
	c, err := r.Cookie(CSRFCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	h := r.Header.Get(CSRFHeaderName)
	return h != "" && subtle.ConstantTimeCompare([]byte(h), []byte(c.Value)) == 1
}

// OnRevoke 登记会话撤销的回调：登出时在写进撤销表之后同步调用，参数是会话 ID 与平台主体名
// （matr:user:<名>，同 identity.Identity.Name）。长连接的登记表用它断开该会话的连接（RFC 0001 §6.9；
// 长连接规格 W6）。回调要快、不能阻塞，也不能再调 OnRevoke。
//
// TODO(RFC 0001 §8.3)：撤销列表（v0.3.0 计划 P1.7）落地后，在它的 informer 回调里调同一组回调，
// 别的副本与强制下线也就一并覆盖。
func (l *Local) OnRevoke(fn func(sessionID, userName string)) {
	if fn == nil {
		return
	}
	l.hooksMu.Lock()
	defer l.hooksMu.Unlock()
	l.onRevoke = append(l.onRevoke, fn)
}

// revoke 把会话记进撤销表，再通知登记的回调。
func (l *Local) revoke(s *Session) {
	l.revoked.Store(s.ID, s.Expiry)
	l.hooksMu.Lock()
	hooks := slices.Clone(l.onRevoke)
	l.hooksMu.Unlock()
	for _, fn := range hooks {
		fn(s.ID, UserName(s.UserName))
	}
}

func (l *Local) serveLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "use POST")
		return
	}
	if !CheckCSRF(r) || !l.originOK(r) {
		writeStatus(w, http.StatusForbidden, "Forbidden", "missing or invalid CSRF token")
		return
	}
	if s, err := l.sessionFrom(r); err == nil {
		l.revoke(s)
		l.Log.Info("logout", "user", s.UserName, "session", s.ID)
	}
	l.gcRevoked()
	ClearCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func (l *Local) gcRevoked() {
	now := l.now().Unix()
	l.revoked.Range(func(k, v any) bool {
		if exp, ok := v.(int64); ok && exp <= now {
			l.revoked.Delete(k)
		}
		return true
	})
}

// UserInfo 是 /oauth/userinfo 的响应（OIDC 标准声明加平台的组与全局角色）。
type UserInfo struct {
	Subject           string   `json:"sub"`
	Name              string   `json:"name"`
	PreferredUsername string   `json:"preferred_username"`
	DisplayName       string   `json:"displayName,omitempty"`
	Email             string   `json:"email,omitempty"`
	Groups            []string `json:"groups"`
	GlobalRoles       []string `json:"globalRoles"`
	AuthTime          int64    `json:"auth_time"`
	SessionExpiry     int64    `json:"session_exp"`
}

func (l *Local) serveUserInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "use GET")
		return
	}
	s, err := l.sessionFrom(r)
	if err != nil {
		writeStatus(w, http.StatusUnauthorized, "Unauthorized", "not logged in")
		return
	}
	u, err := l.Directory.User(r.Context(), s.UserName)
	if err != nil || u.Spec.Disabled || string(u.UID) != s.UserUID {
		writeStatus(w, http.StatusUnauthorized, "Unauthorized", "not logged in")
		return
	}
	roles, err := l.Directory.GlobalRoles(r.Context(), s.UserName)
	if err != nil {
		writeStatus(w, http.StatusServiceUnavailable, "ServiceUnavailable", "role cache unavailable")
		return
	}
	groups, _ := l.Directory.Groups(r.Context(), s.UserName)
	l.renew(w, s)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(UserInfo{
		Subject: UserName(s.UserName), Name: s.UserName, PreferredUsername: s.UserName,
		DisplayName: u.Spec.DisplayName, Email: u.Spec.Email,
		Groups: groups, GlobalRoles: append([]string{}, roles...),
		AuthTime: s.AuthTime, SessionExpiry: s.Expiry,
	})
}

// renew 在空闲期过半时换发 cookie（滑动续期，绝对到期不变）。
func (l *Local) renew(w http.ResponseWriter, s *Session) {
	now := l.now()
	if !s.NeedsRenewal(now) {
		return
	}
	n := s.Renewed(now)
	if v, err := l.Codec.Encode(n); err == nil {
		SetSessionCookie(w, v, time.Unix(n.Expiry, 0))
	}
}

// validSession 返回有效会话：cookie 能解密、未过期、未撤销，用户存在、未禁用且 UID 一致。
func (l *Local) validSession(r *http.Request) (*Session, bool) {
	s, err := l.sessionFrom(r)
	if err != nil {
		return nil, false
	}
	u, uerr := l.Directory.User(r.Context(), s.UserName)
	ok := uerr == nil && !u.Spec.Disabled && u.DeletionTimestamp == nil && string(u.UID) == s.UserUID
	return s, ok
}

// RenewSession 供网关在代理路径上做滑动续期：有有效会话且需要续期时写新 cookie。
func (l *Local) RenewSession(w http.ResponseWriter, r *http.Request) {
	if s, err := l.sessionFrom(r); err == nil {
		l.renew(w, s)
	}
}

// Authenticator 返回会话 cookie 的验证器（RFC 0001 §3.2 的 session 类别）。没有会话 cookie 时
// ok 为 false。
func (l *Local) Authenticator() identity.Authenticator {
	return identity.AuthenticatorFunc(func(r *http.Request) (*identity.Result, bool, error) {
		// 没有会话 cookie、cookie 无效或用户已禁用：都是“不认得这份凭据”，不是认证出错。
		s, ok := l.validSession(r)
		if !ok {
			return nil, false, nil
		}
		groups, err := l.Directory.Groups(r.Context(), s.UserName)
		if err != nil {
			return nil, false, err
		}
		return &identity.Result{
			User: &user.DefaultInfo{
				Name:   UserName(s.UserName),
				UID:    s.UserUID,
				Groups: groups,
			},
			Credential:   assertion.CredentialSession,
			AuthTime:     time.Unix(s.AuthTime, 0),
			SessionID:    s.ID,
			CredentialID: s.ID,
		}, true, nil
	})
}

// failureLimiter 限制登录失败的频率（RFC 0001 §4.2 第 6 步“认证失败限速”的最小形态）：同一来源地址
// 或同一用户名在 5 分钟内失败 10 次后，拒绝到窗口过去。只在进程内存里。
type failureLimiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

const (
	failureWindow = 5 * time.Minute
	failureLimit  = 10
)

func (f *failureLimiter) keys(ip, name string) []string {
	return []string{"ip:" + ip, "user:" + strings.ToLower(name)}
}

func (f *failureLimiter) allow(ip, name string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys(ip, name) {
		if len(f.recent(k, now)) >= failureLimit {
			return false
		}
	}
	return true
}

func (f *failureLimiter) recent(k string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range f.m[k] {
		if now.Sub(t) < failureWindow {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(f.m, k)
	} else {
		f.m[k] = keep
	}
	return keep
}

func (f *failureLimiter) fail(ip, name string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string][]time.Time{}
	}
	if len(f.m) > 10000 {
		for k := range f.m {
			f.recent(k, now)
		}
	}
	for _, k := range f.keys(ip, name) {
		f.m[k] = append(f.recent(k, now), now)
	}
}

func (f *failureLimiter) reset(_, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.m, "user:"+strings.ToLower(name))
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// writeStatus 写一个 Kubernetes Status 形式的错误，kubectl 与控制台都能解析。
func writeStatus(w http.ResponseWriter, code int, reason, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message,
		Reason: metav1.StatusReason(reason), Code: int32(code),
	})
}
