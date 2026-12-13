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
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/authserver/loginlimit"
	"matrspace.com/matrspace/internal/authserver/revocation"
	"matrspace.com/matrspace/internal/cachefresh"
	"matrspace.com/matrspace/internal/gateway/identity"
)

//go:embed page.html
var pageHTML string

var pageTemplate = template.Must(template.New("authorigin").Parse(pageHTML))

// Directory 是登录要读的用户与口令哈希，*authserver.Directory 满足它（从网关的缓存读）。
type Directory interface {
	User(ctx context.Context, name string) (*iamv1alpha1.User, error)
	PasswordHash(ctx context.Context, name string) (string, error)
}

var _ Directory = (*authserver.Directory)(nil)

// RevocationChecker 查撤销列表，*revocation.Index 满足它。
type RevocationChecker interface {
	IsRevoked(c revocation.Claims) (bool, error)
}

var _ RevocationChecker = (*revocation.Index)(nil)

// Revoker 写撤销条目，*revocation.Writer 满足它。用带用户 UID 的写法（不是 authserver.RevocationWriter
// 的 Revoke）：条目打上用户标签，接近上限时能升级为该用户的 User 条目、能被合并，长连接也能按用户找到
// 要断开的连接（revocation.Entry.UserHash）。
type Revoker interface {
	RevokeRequest(ctx context.Context, req revocation.Request) error
}

var _ Revoker = (*revocation.Writer)(nil)

// Config 是认证源的配置。
type Config struct {
	// Origin 是认证源（--auth-url），https://<主机>[:端口]。表单提交的 Origin 必须等于它。
	Origin string
	// Directory 读用户与口令哈希。
	Directory Directory
	// SessionKeys 是 session 用途的密钥环（authserver.Keyring.Session）。
	SessionKeys authserver.SymmetricRing
	// Revocations 查撤销列表：每次用会话都核对，落后时 503。
	Revocations RevocationChecker
	// Revoker 写撤销条目：登出写 Session 条目（带用户 UID）。
	Revoker Revoker
	// Authorize 处理 GET/POST /oauth/authorize（同意页，v0.3.0 计划 P2.9）；为空时 501。
	Authorize http.Handler
	// Reauth 处理 GET/POST /oauth/reauth（RFC 0001 §6.10，v0.3.0 计划 P3.4）；为空时 501。
	Reauth http.Handler
	// Version 显示在页面上。
	Version string
	// Limiter 是登录（与重新认证页）的失败限速与口令核对的并发上限（RFC 0001 §4.2 第 6 步）。为空时用
	// loginlimit.Default()：与主入口的 /login（authserver.Local）共用同一份计数与同一组槽位，同一个用户名在
	// 两处合计每 5 分钟至多失败 10 次。
	Limiter *loginlimit.Limiter
	// Log 记录登录、登出与错误。
	Log logr.Logger
	// Now 供测试替换时钟。
	Now func() time.Time
}

// Server 是认证源上的登录、登出与会话。用 New 构造。
type Server struct {
	cfg     Config
	origin  string
	codec   cookieCodec
	limiter *loginlimit.Limiter
}

// 会话相关的错误。
var (
	// ErrNoSession 表示请求没有有效的认证源会话：没有 cookie、解不开、过期、已撤销，或用户已不存在、已禁用、
	// UID 对不上。调用方转去登录（RedirectToLogin）。
	ErrNoSession = errors.New("no valid auth origin session")
	// ErrThrottled 表示登录失败次数过多，暂时拒绝（429）。与 loginlimit.ErrThrottled 是同一个值。
	ErrThrottled = loginlimit.ErrThrottled
	// ErrBusy 表示全进程同时在核对的口令已到上限，暂时拒绝（503 加 Retry-After，loginlimit.SetBusyRetryAfter）；
	// 不计为失败。与 loginlimit.ErrBusy 是同一个值。
	ErrBusy = loginlimit.ErrBusy
	// ErrBadCredentials 表示用户名或口令不对（不区分哪一个，也不区分用户是否存在）。
	ErrBadCredentials = errors.New("invalid username or password")
)

// New 检查配置并返回 Server。撤销列表与写入方都是必需的：认证源的会话撤销不了、或登出不写撤销条目，
// 被盗的 cookie 就一直有效到自然到期。
func New(cfg Config) (*Server, error) {
	origin := NormalizeOrigin(cfg.Origin)
	switch {
	case origin == "":
		return nil, fmt.Errorf("auth origin %q must be an https origin without path", cfg.Origin)
	case cfg.Directory == nil:
		return nil, errors.New("auth origin: Directory is required")
	case cfg.SessionKeys == nil:
		return nil, errors.New("auth origin: SessionKeys is required")
	case cfg.Revocations == nil:
		return nil, errors.New("auth origin: Revocations is required")
	case cfg.Revoker == nil:
		return nil, errors.New("auth origin: Revoker is required")
	}
	limiter := cfg.Limiter
	if limiter == nil {
		limiter = loginlimit.Default()
	}
	return &Server{cfg: cfg, origin: origin, codec: cookieCodec{ring: cfg.SessionKeys}, limiter: limiter}, nil
}

// Origin 返回规范化的认证源。
func (s *Server) Origin() string { return s.origin }

func (s *Server) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

// Handler 处理认证源上的四个路径；别的路径 404（Split 已先挡过一次）。
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SecurityHeaders(w)
		switch r.URL.Path {
		case LoginPath:
			s.serveLogin(w, r)
		case LogoutPath:
			s.serveLogout(w, r)
		case AuthorizePath:
			s.delegate(w, r, s.cfg.Authorize, "RFC 0001 §6.4; v0.3.0 plan P2.9")
		case ReauthPath:
			s.delegate(w, r, s.cfg.Reauth, "RFC 0001 §6.10; v0.3.0 plan P3.4")
		default:
			notFound(w)
		}
	})
}

func (s *Server) delegate(w http.ResponseWriter, r *http.Request, h http.Handler, ref string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		plain(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h == nil {
		plain(w, http.StatusNotImplemented, "not implemented: "+r.URL.Path+" ("+ref+")")
		return
	}
	h.ServeHTTP(w, r)
}

// Session 返回请求的认证源会话：cookie 解得开、没过期，用户存在、未禁用、UID 一致，会话没有被撤销
// （Session 条目，或该用户 User 条目的 notBefore 晚于这次登录的认证时间）。没有有效会话时返回
// ErrNoSession；撤销列表落后或读用户出错时返回包着 identity.ErrUnavailable 的错误（503，不当作未登录：
// 让用户重新登录也无济于事）。w 不为空时按需滑动续期（空闲期过半时换发 cookie，绝对到期不变）。
func (s *Server) Session(w http.ResponseWriter, r *http.Request) (*authserver.Session, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil, ErrNoSession
	}
	sess, err := s.codec.decode(c.Value, s.now())
	if err != nil {
		return nil, ErrNoSession
	}
	u, err := s.cfg.Directory.User(r.Context(), sess.UserName)
	switch {
	case errors.Is(err, authserver.ErrUnknownUser):
		return nil, ErrNoSession
	case err != nil:
		return nil, fmt.Errorf("%w: read user: %w", identity.ErrUnavailable, err)
	case u.Spec.Disabled || u.DeletionTimestamp != nil || string(u.UID) != sess.UserUID:
		return nil, ErrNoSession
	}
	revoked, err := s.cfg.Revocations.IsRevoked(revocation.Claims{
		SessionID: sess.ID, UserUID: sess.UserUID, IssuedAt: time.Unix(sess.AuthTime, 0),
	})
	switch {
	case revoked:
		return nil, ErrNoSession
	case err != nil:
		return nil, err
	}
	if w != nil && sess.NeedsRenewal(s.now()) {
		n := sess.Renewed(s.now())
		if v, err := s.codec.encode(n); err == nil {
			setSessionCookie(w, v, time.Unix(n.Expiry, 0))
		}
	}
	return sess, nil
}

// RedirectToLogin 把未登录的授权请求转去登录页，登录后回到同一个授权请求（查询串重新编码，见
// SafeAuthThen）。不是授权请求、或查询串太长时，登录后留在登录页。
func (s *Server) RedirectToLogin(w http.ResponseWriter, r *http.Request) {
	target := LoginPath
	if r.URL.Path == AuthorizePath {
		if then := authorizeThen(r.URL.Query()); then != "" {
			target += "?then=" + url.QueryEscape(then)
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// CSRFToken 返回双重提交的令牌（同意页写进隐藏字段 CSRFField），cookie 里没有时生成并写入。
func (s *Server) CSRFToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(CSRFCookieName); err == nil && validCSRFToken(c.Value) {
		return c.Value
	}
	tok := newCSRFToken()
	setCSRFCookie(w, tok, s.now().Add(authserver.SessionAbsoluteTimeout))
	return tok
}

// CheckCSRF 核对双重提交：表单字段 CSRFField（或请求头 X-CSRF-Token）与 cookie __Host-matr-authn-csrf
// 相等且非空。调用方要先 ParseForm（带大小上限）。
func (s *Server) CheckCSRF(r *http.Request) bool {
	c, err := r.Cookie(CSRFCookieName)
	if err != nil || !validCSRFToken(c.Value) {
		return false
	}
	got := r.PostForm.Get(CSRFField)
	if got == "" {
		got = r.Header.Get(authserver.CSRFHeaderName)
	}
	return equalToken(got, c.Value)
}

// SameOrigin 判断改状态的请求是否来自认证源自己的页面：Origin 等于认证源；不带 Origin（或为 null）时
// 按 Sec-Fetch-Site 再拦一次跨站（与主入口登录页的做法相同）。
func (s *Server) SameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		site := r.Header.Get("Sec-Fetch-Site")
		return site == "" || site == "same-origin" || site == "none"
	}
	return NormalizeOrigin(origin) == s.origin
}

// VerifyPassword 按本地用户核对口令，带失败限速：成功返回用户名与 UID；失败次数过多返回 ErrThrottled（429）；
// 全进程同时在核对的口令已满时返回 ErrBusy（503 加 Retry-After，不计为失败）；用户不存在、口令不对、用户已
// 禁用一律返回 ErrBadCredentials（响应时间也不区分用户是否存在）。重新认证页（v0.3.0 计划 P3.4）用同一个
// 计数器。
//
// 检查失败计数与为这次核对占位是一步（Checkpoint 1 审计 S8）：原先先查、再花约 100 毫秒算哈希、算完才记失败，
// 同时到达的请求都看到“不足 10 次”，一阵并发就能对一个账号试任意多个口令。
func (s *Server) VerifyPassword(ctx context.Context, r *http.Request, username, password string) (name, uid string, err error) {
	attempt, err := s.limiter.Begin(loginlimit.ClientIP(r), username, s.now())
	if err != nil {
		return "", "", err
	}
	defer attempt.Close()
	name, uid, err = s.checkPassword(ctx, username, password)
	if err != nil {
		attempt.Fail(s.now())
		return "", "", err
	}
	attempt.Succeed()
	return name, uid, nil
}

func (s *Server) checkPassword(ctx context.Context, username, password string) (string, string, error) {
	if username == "" || password == "" || len(username) > 253 || len(password) > authserver.MaxPasswordLength {
		return "", "", ErrBadCredentials
	}
	hash, err := s.cfg.Directory.PasswordHash(ctx, username)
	if err != nil {
		// 用户不存在时也算一次哈希，响应时间不泄露用户是否存在。
		_, _ = authserver.VerifyPassword(dummyHash(), password)
		return "", "", ErrBadCredentials
	}
	if ok, err := authserver.VerifyPassword(hash, password); err != nil || !ok {
		return "", "", ErrBadCredentials
	}
	u, err := s.cfg.Directory.User(ctx, username)
	if err != nil || u.Spec.Disabled || u.DeletionTimestamp != nil {
		return "", "", ErrBadCredentials
	}
	return u.Name, string(u.UID), nil
}

// dummyHash 是一份固定口令的哈希，只用来在用户不存在时消耗同样的时间。
var dummyHash = sync.OnceValue(func() string {
	h, err := authserver.HashPassword("matrspace-auth-origin-dummy")
	if err != nil {
		panic(err)
	}
	return h
})

type page struct {
	Version, Then, Username, Error, CSRF string
	SignedIn, Unavailable                bool
}

func (s *Server) render(w http.ResponseWriter, status int, p page) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if p.Unavailable {
		w.Header().Set("Retry-After", fmt.Sprint(int(cachefresh.RetryAfter/time.Second)))
	}
	w.WriteHeader(status)
	p.Version = s.cfg.Version
	if err := pageTemplate.Execute(w, p); err != nil {
		s.cfg.Log.Error(err, "render auth origin page")
	}
}

func (s *Server) serveLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		then := SafeAuthThen(r.URL.Query().Get("then"))
		sess, err := s.Session(w, r)
		switch {
		case err == nil && then != "":
			http.Redirect(w, r, then, http.StatusSeeOther)
		case err == nil:
			s.render(w, http.StatusOK, page{SignedIn: true, Username: sess.UserName, CSRF: s.CSRFToken(w, r)})
		case errors.Is(err, identity.ErrUnavailable):
			s.cfg.Log.Error(err, "auth origin session check unavailable")
			s.render(w, http.StatusServiceUnavailable, page{Unavailable: true})
		default:
			s.render(w, http.StatusOK, page{Then: then})
		}
	case http.MethodPost:
		s.handleLogin(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		plain(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.SameOrigin(r) {
		plain(w, http.StatusForbidden, "cross-origin sign-in rejected")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		plain(w, http.StatusBadRequest, "invalid form")
		return
	}
	then := SafeAuthThen(r.PostForm.Get("then"))
	username := strings.TrimSpace(r.PostForm.Get("username"))
	p := page{Then: then, Username: username}
	name, uid, err := s.VerifyPassword(r.Context(), r, username, r.PostForm.Get("password"))
	switch {
	case errors.Is(err, ErrThrottled):
		s.cfg.Log.Info("auth origin sign-in throttled", "user", username, "remote", loginlimit.ClientIP(r))
		p.Error = "尝试次数过多，请稍后再试 · Too many attempts, try again later"
		s.render(w, http.StatusTooManyRequests, p)
		return
	case errors.Is(err, ErrBusy):
		// 立即回 503，不排队：网关的同一个监听还承载主入口、/clusters 与 agent 隧道。
		s.cfg.Log.Info("auth origin sign-in rejected: too many password checks in progress", "user", username, "remote", loginlimit.ClientIP(r))
		p.Error = "登录请求过多，请稍后再试 · Too many sign-in attempts in progress, try again shortly"
		loginlimit.SetBusyRetryAfter(w.Header())
		s.render(w, http.StatusServiceUnavailable, p)
		return
	case err != nil:
		s.cfg.Log.Info("auth origin sign-in failed", "user", username, "remote", loginlimit.ClientIP(r))
		p.Error = "用户名或密码不正确 · Invalid username or password"
		s.render(w, http.StatusUnauthorized, p)
		return
	}
	sess := authserver.NewSession(name, uid, authserver.MethodPassword, authserver.ProviderLocal, s.now())
	value, err := s.codec.encode(sess)
	if err != nil {
		s.cfg.Log.Error(err, "encode auth origin session")
		plain(w, http.StatusInternalServerError, "internal error")
		return
	}
	exp := time.Unix(sess.Expiry, 0)
	setSessionCookie(w, value, exp)
	setCSRFCookie(w, newCSRFToken(), exp)
	s.cfg.Log.Info("auth origin sign-in succeeded", "user", name, "remote", loginlimit.ClientIP(r), "session", sess.ID)
	if then == "" {
		then = LoginPath
	}
	http.Redirect(w, r, then, http.StatusSeeOther)
}

// serveLogout 是 POST /logout（MCP 规格第 8 节）：核对 Origin 与双重提交，写 Session 撤销条目（带会话的
// 用户 UID），清认证源的 cookie。撤销写不进时返回 503 且不清 cookie：清了 cookie 用户就无从重试，而服务端仍认这个会话。
func (s *Server) serveLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		plain(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		plain(w, http.StatusBadRequest, "invalid form")
		return
	}
	if !s.SameOrigin(r) || !s.CheckCSRF(r) {
		plain(w, http.StatusForbidden, "missing or invalid CSRF token")
		return
	}
	if c, err := r.Cookie(CookieName); err == nil {
		if sess, err := s.codec.decode(c.Value, s.now()); err == nil {
			err := s.cfg.Revoker.RevokeRequest(r.Context(), revocation.Request{
				Type: iamv1alpha1.RevocationSession, Subject: sess.ID, UserUID: sess.UserUID,
				ExpiresAt: time.Unix(sess.Expiry, 0), Reason: iamv1alpha1.RevocationReasonLogout,
			})
			if err != nil {
				s.cfg.Log.Error(err, "auth origin sign-out: write session revocation", "user", sess.UserName, "session", sess.ID)
				w.Header().Set("Retry-After", fmt.Sprint(int(cachefresh.RetryAfter/time.Second)))
				plain(w, http.StatusServiceUnavailable, "sign-out could not be recorded, retry later")
				return
			}
			s.cfg.Log.Info("auth origin sign-out", "user", sess.UserName, "session", sess.ID)
		}
	}
	clearCookies(w)
	http.Redirect(w, r, LoginPath, http.StatusSeeOther)
}

func plain(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n")
}
