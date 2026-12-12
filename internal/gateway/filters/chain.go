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
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
	"matrspace.com/matrspace/internal/requestinfo"
)

// v0.3.0-alpha.1 的过滤器链（RFC 0001 §4.2 的子集，决定 R-2）：
//
//	第 1 步 崩溃恢复与请求 ID     WithRequestID、WithRecovery
//	第 2 步 硬约束 1 的身份头检查  RejectIdentityHeaders
//	第 7 步 认证（按端点挂载）    identity.WithAuthentication，cookie 鉴权另加 WithCSRF（含升级请求的
//	                              Origin 校验，RFC 0001 §5.5 第 5 点）
//	第 8 步 审计                  WithAudit（升级请求记 101；长连接经 Annotate 补 longConn 等字段）
//
// TODO(RFC 0001 §4.2)：路径归一化、请求信息解析、超时、限流、凭据类别规则，复用 k8s.io/apiserver 的过滤
// 器（RFC 0001 §4.3），随网关的完整实现补上。

// WithRequestID 为每个入口请求生成请求 ID（外部传入的 Audit-ID 一律不采信），写进上下文与响应头
// X-Request-Id。
func WithRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := requestid.New()
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(requestid.With(r.Context(), id)))
	})
}

// WithRecovery 把处理器里的 panic 变成 500，并记录堆栈。
func WithRecovery(next http.Handler, log logr.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				log.Error(fmt.Errorf("panic: %v", v), "handler panicked", "path", r.URL.Path,
					"requestID", requestid.From(r.Context()), "stack", string(debug.Stack()))
				WriteStatus(w, http.StatusInternalServerError, "InternalError", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// RejectIdentityHeaders 是硬约束 1（RFC 0001 §5.1）：带外部 Impersonate-* 或 X-Remote-* 头的请求一律
// 拒绝；其余平台内部用的头（断言头、Audit-ID、重新认证头）不采信，直接删掉。
func RejectIdentityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k := range r.Header {
			lk := strings.ToLower(k)
			for _, p := range InboundIdentityHeaderPrefixes {
				if strings.HasPrefix(lk, strings.ToLower(p)) {
					WriteStatus(w, http.StatusBadRequest, "BadRequest", "identity headers are not accepted: "+k)
					return
				}
			}
			for _, h := range InboundIdentityHeaders {
				if strings.EqualFold(k, h) {
					if strings.HasPrefix(lk, "impersonate-") || strings.HasPrefix(lk, "x-remote-") {
						WriteStatus(w, http.StatusBadRequest, "BadRequest", "identity headers are not accepted: "+k)
						return
					}
					r.Header.Del(k)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// CSRF 的 cookie 与请求头（RFC 0001 §6.2，决定 H-7；与 internal/authserver 一致）。
const (
	csrfCookieName    = "__Host-matr-csrf"
	csrfHeaderName    = "X-CSRF-Token"
	sessionCookieName = "__Host-matr-session"
)

// WithCSRF 对 cookie 鉴权的请求做两项检查，不带会话 cookie 的请求（令牌鉴权）都不受影响：
//
//   - 升级请求（requestinfo.IsUpgrade：exec、attach、端口转发的 WebSocket GET 与 SPDY POST）必须带 Origin，
//     且是允许的源（allowedOrigin）或与请求同源，否则 403（RFC 0001 §5.5 第 5 点；总体设计 4.8）。
//     WebSocket 不受 CORS 约束，浏览器对跨站页面发起的 WebSocket 照样带上 cookie，CSRF 令牌又没有办法
//     放进 WebSocket 握手，所以 Origin 是这里唯一的防线：缺了就拒，而不是像普通请求那样缺了就放过。
//     同源的判定比普通请求多核对 scheme（TLS 上只认 https 的源）：否则能在同主机的明文页面里注入脚本的
//     网络攻击者就能打开终端。SPDY 的 POST 另外照常做下面的 CSRF 核对。
//   - 非安全方法做双重提交核对与 Origin 校验（RFC 0001 §6.2）。
//
// allowedOrigin 为空时只接受与 Host 相同的源。
func WithCSRF(next http.Handler, allowedOrigin func(string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, cerr := r.Cookie(sessionCookieName)
		hasSession := cerr == nil
		if hasSession && requestinfo.IsUpgrade(r.Header) && !upgradeOriginOK(r, allowedOrigin) {
			WriteStatus(w, http.StatusForbidden, "Forbidden", "cross-origin upgrade rejected")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !hasSession {
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(csrfCookieName)
		h := r.Header.Get(csrfHeaderName)
		if err != nil || c.Value == "" || h == "" || subtle.ConstantTimeCompare([]byte(h), []byte(c.Value)) != 1 {
			WriteStatus(w, http.StatusForbidden, "Forbidden", "missing or invalid CSRF token")
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			ok := err == nil && (u.Host == r.Host || allowedOrigin != nil && allowedOrigin(o))
			if !ok {
				WriteStatus(w, http.StatusForbidden, "Forbidden", "cross-origin request rejected")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// upgradeOriginOK 判断 cookie 鉴权的升级请求的 Origin：必须有；在允许列表里，或与请求同源（主机相同，
// scheme 与连接一致：TLS 上是 https，明文上是 http）。Origin: null（沙箱 iframe、file:// 等不透明源）
// 解析不出主机，一律不同源。
func upgradeOriginOK(r *http.Request, allowedOrigin func(string) bool) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	if allowedOrigin != nil && allowedOrigin(o) {
		return true
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(u.Scheme, scheme) && strings.EqualFold(u.Host, r.Host)
}

// OriginMatcher 返回判断 Origin 是否在允许列表里的函数。
func OriginMatcher(allowed []string) func(string) bool {
	return func(o string) bool {
		return slices.Contains(allowed, strings.ToLower(strings.TrimRight(o, "/")))
	}
}

// WithAudit 是网关审计（RFC 0001 §4.2 第 8 步）的最小形态：每个请求一条结构化日志，写到 logr（标准
// 输出）。审计事件按请求 ID 与成员集群的审计（auditID = jti）关联。
//
// TODO(总体设计 4.1；RFC 0001 §4.3)：复用 k8s.io/apiserver 的审计策略与后端，落到持久存储，随网关的
// 完整实现补上。
func WithAudit(next http.Handler, log logr.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		slot := &auditSlot{}
		r = r.WithContext(context.WithValue(r.Context(), auditSlotKey{}, slot))
		next.ServeHTTP(sw, r)
		kv := []any{
			"requestID", requestid.From(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.code,
			"latencyMs", time.Since(start).Milliseconds(),
			"remote", remoteHost(r.RemoteAddr),
		}
		kv = slot.appendTo(kv)
		log.Info("audit", kv...)
	})
}

type auditSlotKey struct{}

// auditSlot 是入口审计行在请求处理期间收集的字段：认证得到的主体，与 Annotate 追加的键值对。
// 长连接的结束（Annotate 的 closeReason）可能在别的协程里发生，所以加锁。
type auditSlot struct {
	mu    sync.Mutex
	id    *identity.Identity
	extra []any // 键值对，键唯一
}

func (s *auditSlot) appendTo(kv []any) []any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id := s.id; id != nil {
		kv = append(kv, "user", id.Name(), "channel", string(id.Channel()), "credential", string(id.Credential()))
	}
	return append(kv, s.extra...)
}

// auditReservedKeys 是 WithAudit 自己写的键，Annotate 不能改写。
var auditReservedKeys = map[string]bool{
	"requestID": true, "method": true, "path": true, "status": true, "latencyMs": true, "remote": true,
	"user": true, "channel": true, "credential": true,
}

// Annotate 往本请求的入口审计行（WithAudit）追加字段，kv 是交替的键（string）与值。同一个键再写时
// 替换旧值；WithAudit 自己的键（requestID、method、path、status、latencyMs、remote、user、channel、
// credential）与非字符串的键被忽略，多出的一个键没有值时也被忽略。ctx 不在 WithAudit 之内时什么也不做。
//
// 用处：长连接（internal/gateway/longconn）补 longConn、cluster、jti 与 closeReason，入口审计行因此
// 能与 longconn start / end 日志、成员集群的审计（auditID = jti）对上。
func Annotate(ctx context.Context, kv ...any) {
	slot, ok := ctx.Value(auditSlotKey{}).(*auditSlot)
	if !ok || slot == nil {
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	for i := 0; i+1 < len(kv); i += 2 {
		k, ok := kv[i].(string)
		if !ok || k == "" || auditReservedKeys[k] {
			continue
		}
		replaced := false
		for j := 0; j+1 < len(slot.extra); j += 2 {
			if slot.extra[j] == k {
				slot.extra[j+1] = kv[i+1]
				replaced = true
				break
			}
		}
		if !replaced {
			slot.extra = append(slot.extra, k, kv[i+1])
		}
	}
}

// TrackIdentity 挂在认证过滤器之后：把认证得到的主体交给外层的审计过滤器记录。
func TrackIdentity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slot, ok := r.Context().Value(auditSlotKey{}).(*auditSlot); ok {
			if id, ok := identity.From(r.Context()); ok {
				slot.mu.Lock()
				slot.id = id
				slot.mu.Unlock()
			}
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code        int
	wroteHeader bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wroteHeader {
		s.code = code
		s.wroteHeader = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	s.wroteHeader = true
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack 劫持下层连接。成功时记状态码 101：劫持只用于协议升级（ReverseProxy 收到后端的 101 之后才劫持，
// 响应头它自己写到劫持的连接上，不经 WriteHeader），不记的话入口审计行是默认的 200（长连接规格 W7）。
func (s *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, brw, err := http.NewResponseController(s.ResponseWriter).Hijack()
	if err == nil && !s.wroteHeader {
		s.code = http.StatusSwitchingProtocols
		s.wroteHeader = true
	}
	return c, brw, err
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func remoteHost(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// WriteStatus 写一个 Kubernetes Status 形式的错误。
func WriteStatus(w http.ResponseWriter, code int, reason, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message,
		Reason: metav1.StatusReason(reason), Code: int32(code),
	})
}
