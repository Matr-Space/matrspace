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
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
)

// v0.3.0-alpha.1 的过滤器链（RFC 0001 §4.2 的子集，决定 R-2）：
//
//	第 1 步 崩溃恢复与请求 ID     WithRequestID、WithRecovery
//	第 2 步 硬约束 1 的身份头检查  RejectIdentityHeaders
//	第 7 步 认证（按端点挂载）    identity.WithAuthentication，cookie 鉴权另加 WithCSRF
//	第 8 步 审计                  WithAudit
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

// WithCSRF 对 cookie 鉴权的非安全方法做双重提交核对与 Origin 校验（RFC 0001 §6.2）。不带会话 cookie
// 的请求（令牌鉴权）不受影响。allowedOrigin 为空时只接受与 Host 相同的源。
func WithCSRF(next http.Handler, allowedOrigin func(string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if _, err := r.Cookie(sessionCookieName); err != nil {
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
		if id := slot.id; id != nil {
			kv = append(kv, "user", id.Name(), "channel", string(id.Channel()), "credential", string(id.Credential()))
		}
		log.Info("audit", kv...)
	})
}

type auditSlotKey struct{}

type auditSlot struct{ id *identity.Identity }

// TrackIdentity 挂在认证过滤器之后：把认证得到的主体交给外层的审计过滤器记录。
func TrackIdentity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slot, ok := r.Context().Value(auditSlotKey{}).(*auditSlot); ok {
			if id, ok := identity.From(r.Context()); ok {
				slot.id = id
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

func (s *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := s.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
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
