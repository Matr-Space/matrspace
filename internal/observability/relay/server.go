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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	// 服务器的超时。读请求体最多一分钟；处理时间是读完请求体、一次 TokenReview、一次转发之和，
	// 写响应的上限按它留足。
	readHeaderTimeout = 10 * time.Second
	readTimeout       = time.Minute
	forwardTimeout    = 30 * time.Second
	writeTimeout      = readTimeout + reviewTimeout + forwardTimeout + 20*time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 10 * time.Second
	// maxHeaderBytes 容得下 MaxTokenBytes 的令牌与远程写入的几个头。
	maxHeaderBytes = 32 << 10

	// 回给 vmagent 的 Retry-After 默认值。
	retryAfterUnavailable = 10 * time.Second // 与写入代理的 503 一致（规格 X2 §4.2）
	retryAfterBusy        = 2 * time.Second  // 本中继的转发名额满了，或认证的复核排不上
	retryAfterThrottled   = 5 * time.Second  // 上游回 429 而没有给 Retry-After，与写入代理的限流一致

	// logEvery 是同一类告警日志的最短间隔：hub 断开或有人拿伪造令牌刷中继时，vmagent 与对方都会反复
	// 请求，日志不随之刷屏，期间省掉的条数记在下一条的 suppressed 里。
	logEvery = 30 * time.Second
)

// ReasonNoBearer 是请求没有（或不止一个、或不是 Bearer 方案的）Authorization 头时的拒绝原因。
const ReasonNoBearer = "no-bearer-token"

// Server 是中继：plain HTTP，只收 POST WritePath。它满足 controller-runtime 的 manager.Runnable 与
// LeaderElectionRunnable（不需要选主），也可以经 Handler 挂到别的服务器上。
type Server struct {
	opts  Options
	auth  Authenticator
	fwd   Forwarder
	log   logr.Logger
	ready func() error
	reg   prometheus.Registerer

	m     *metricSet
	slots chan struct{}

	deniedLog   logLimiter
	upstreamLog logLimiter
}

// ServerOption 是 NewServer 的可选项。
type ServerOption func(*Server)

// WithReadiness 设就绪检查：返回错误时，通过认证的请求回 503（vmagent 留着数据稍后重试）。成员集群上是
// agent 的身份是否就绪（入网完成、机器证书可用）；hub 上不用。检查在认证之后：没通过认证的请求总是 401，
// 不从中继探到 agent 的状态。
func WithReadiness(ready func() error) ServerOption {
	return func(s *Server) { s.ready = ready }
}

// WithRegisterer 设指标的注册处；不设时用 controller-runtime 的 metrics.Registry。
func WithRegisterer(reg prometheus.Registerer) ServerOption {
	return func(s *Server) { s.reg = reg }
}

// NewServer 返回中继。o 的 MaxBodyBytes、MaxInFlight 为 0 时取默认值；配置与依赖的检查在 Start（或
// Serve）里做，有误时不起服务、返回错误。log 用于启动、关闭与（限频的）拒绝和上游故障；每个请求一行的
// 日志在 V(1)。
func NewServer(o Options, a Authenticator, f Forwarder, log logr.Logger, opts ...ServerOption) *Server {
	if o.MaxBodyBytes == 0 {
		o.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if o.MaxInFlight == 0 {
		o.MaxInFlight = DefaultMaxInFlight
	}
	s := &Server{opts: o, auth: a, fwd: f, log: log}
	for _, opt := range opts {
		opt(s)
	}
	s.m = metricsFor(s.reg)
	// 负数的 MaxInFlight 由 Start 拒绝；只经 Handler 使用时按 1 个名额处理。
	s.slots = make(chan struct{}, max(o.MaxInFlight, 1))
	s.deniedLog.every, s.upstreamLog.every = logEvery, logEvery
	return s
}

// NeedLeaderElection 返回 false：Service 选中 agent 的每个 Pod，中继在每个 Pod 上都要听着，不论谁持有 Lease。
func (*Server) NeedLeaderElection() bool { return false }

// Handler 返回中继的 http.Handler。
func (s *Server) Handler() http.Handler { return s }

// Start 在 Options.BindAddress 上监听并提供服务，直到 ctx 取消；取消后优雅关闭。不起中继（地址为空或
// "0"）时直接等 ctx 取消。配置或依赖有误、端口被占时返回错误。
func (s *Server) Start(ctx context.Context) error {
	if !s.opts.Enabled() {
		<-ctx.Done()
		return nil
	}
	if err := s.opts.Validate(); err != nil {
		return err
	}
	if err := s.check(); err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.opts.BindAddress)
	if err != nil {
		return fmt.Errorf("metrics relay: listen on %s: %w", s.opts.BindAddress, err)
	}
	return s.Serve(ctx, ln)
}

// Serve 在 ln 上提供服务，直到 ctx 取消；取消后优雅关闭，ln 随之关闭。不看 Options.BindAddress。
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if err := s.check(); err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	s.log.Info("serving metrics relay", "address", ln.Addr().String(), "path", WritePath,
		"allowedServiceAccount", s.opts.AllowedSA, "audience", s.opts.Audience)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errCh:
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		} else {
			serveErr = fmt.Errorf("metrics relay: serve: %w", serveErr)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		if serveErr == nil {
			serveErr = fmt.Errorf("metrics relay: shutdown: %w", err)
		}
	}
	s.log.Info("metrics relay stopped")
	return serveErr
}

// check 检查监听地址以外的配置与依赖（Serve 用别人给的监听；地址由 Start 另查）。
func (s *Server) check() error {
	var errs []error
	if err := s.opts.validateAccess(); err != nil {
		errs = append(errs, err)
	}
	if s.auth == nil {
		errs = append(errs, errors.New("metrics relay: no authenticator"))
	}
	if s.fwd == nil {
		errs = append(errs, errors.New("metrics relay: no forwarder"))
	}
	return errors.Join(errs...)
}

// outcome 是一个请求的处理结果。
type outcome struct {
	code       int
	retryAfter time.Duration
	msg        string
	// bytes 是交给上游的请求体字节数；没有转发时为 0。
	bytes int
	// upstream 是上游状态码的指标标签；没有转发时为空。
	upstream string
}

// ServeHTTP 实现 http.Handler。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	o := s.handle(w, r)
	respond(w, o)
	s.m.requests.WithLabelValues(strconv.Itoa(o.code)).Inc()
	if v := s.log.V(1); v.Enabled() {
		v.Info("metrics relay request", "code", o.code, "bytes", o.bytes, "upstream", o.upstream,
			"duration", time.Since(start), "remote", r.RemoteAddr)
	}
}

// handle 依次检查：路径（404）、方法（405）、Bearer 令牌与认证（401；复核不可用 503、排不上 429）、转发
// 名额（429）、就绪（503）、请求体大小（413），然后转发并换算上游的状态码。认证在读请求体之前：没通过
// 认证的请求不占转发名额，也不让中继读它的请求体。
func (s *Server) handle(w http.ResponseWriter, r *http.Request) outcome {
	// 只认这一个路径的规范写法：编码过的（%2F 之类）一律 404。
	if r.URL.Path != WritePath || r.URL.RawPath != "" {
		return outcome{code: http.StatusNotFound, msg: "not found"}
	}
	if r.Method != http.MethodPost {
		return outcome{code: http.StatusMethodNotAllowed, msg: "only POST is allowed"}
	}
	if s.auth == nil || s.fwd == nil {
		return outcome{code: http.StatusServiceUnavailable, retryAfter: retryAfterUnavailable, msg: "metrics relay is not configured"}
	}

	token, ok := bearerToken(r.Header)
	if !ok {
		s.m.auth.WithLabelValues(authDenied).Inc()
		s.logDenied(r, ReasonNoBearer)
		return outcome{code: http.StatusUnauthorized, msg: "unauthorized"}
	}
	if err := s.auth.Authenticate(r.Context(), token); err != nil {
		switch {
		case errors.Is(err, ErrUnauthenticated):
			s.m.auth.WithLabelValues(authDenied).Inc()
			s.logDenied(r, DenialReason(err))
			return outcome{code: http.StatusUnauthorized, msg: "unauthorized"}
		case errors.Is(err, ErrBusy):
			s.m.auth.WithLabelValues(authBusy).Inc()
			return outcome{code: http.StatusTooManyRequests, retryAfter: retryAfterBusy, msg: "too many requests"}
		default:
			s.m.auth.WithLabelValues(authUnavailable).Inc()
			s.logUpstream("metrics relay cannot authenticate requests", err)
			return outcome{code: http.StatusServiceUnavailable, retryAfter: retryAfterUnavailable, msg: "authentication unavailable"}
		}
	}
	s.m.auth.WithLabelValues(authAllowed).Inc()

	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return outcome{code: http.StatusTooManyRequests, retryAfter: retryAfterBusy, msg: "too many writes in flight"}
	}
	s.m.inFlight.Inc()
	defer s.m.inFlight.Dec()

	if s.ready != nil {
		if err := s.ready(); err != nil {
			s.logUpstream("metrics relay is not ready", err)
			return outcome{code: http.StatusServiceUnavailable, retryAfter: retryAfterUnavailable, msg: "not ready"}
		}
	}

	if r.ContentLength > s.opts.MaxBodyBytes {
		return outcome{code: http.StatusRequestEntityTooLarge, msg: "request body too large"}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.opts.MaxBodyBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return outcome{code: http.StatusRequestEntityTooLarge, msg: "request body too large"}
		}
		// 读请求体失败多半是连接断了或超时；万一对方还看得到回答，503 让它重发而不是丢掉这批数据。
		return outcome{code: http.StatusServiceUnavailable, retryAfter: retryAfterUnavailable, msg: "reading request body failed"}
	}

	ctx, cancel := context.WithTimeout(r.Context(), forwardTimeout)
	defer cancel()
	code, retryAfter, err := s.fwd.Forward(ctx, filterHeaders(r.Header), bytes.NewReader(body))
	if err != nil {
		s.m.upstream.WithLabelValues(upstreamError).Inc()
		s.logUpstream("metrics relay cannot reach upstream", err)
		return outcome{code: http.StatusServiceUnavailable, retryAfter: retryAfterUnavailable, msg: "upstream unavailable", upstream: upstreamError}
	}
	label := upstreamLabel(code)
	s.m.upstream.WithLabelValues(label).Inc()
	s.m.bytes.Add(float64(len(body)))
	if label == upstreamOther {
		s.logUpstream("metrics relay got an unexpected upstream status", fmt.Errorf("upstream status %d", code))
	}
	status, retry := mapUpstream(code, retryAfter)
	return outcome{code: status, retryAfter: retry, msg: http.StatusText(status), bytes: len(body), upstream: label}
}

// passThrough 报告上游的状态码是否原样告诉 vmagent（规格 X2 §4.3）。
func passThrough(code int) bool {
	switch code {
	case http.StatusNoContent, http.StatusBadRequest, http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return true
	}
	return false
}

// mapUpstream 把上游的状态码换成回给 vmagent 的状态码与 Retry-After：透传表里的照写，其余一律 503。
// 429 与 503 带上游给的 Retry-After（不超过 maxRetryAfter），没有时用默认值。
func mapUpstream(code int, retryAfter time.Duration) (int, time.Duration) {
	retryAfter = min(retryAfter, maxRetryAfter)
	switch code {
	case http.StatusNoContent, http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		return code, 0
	case http.StatusTooManyRequests:
		if retryAfter <= 0 {
			retryAfter = retryAfterThrottled
		}
		return code, retryAfter
	case http.StatusServiceUnavailable:
		if retryAfter <= 0 {
			retryAfter = retryAfterUnavailable
		}
		return code, retryAfter
	default:
		return http.StatusServiceUnavailable, retryAfterUnavailable
	}
}

// respond 写回答。错误的回答是一行纯文本，不带上游的任何内容。
func respond(w http.ResponseWriter, o outcome) {
	h := w.Header()
	switch o.code {
	case http.StatusMethodNotAllowed:
		h.Set("Allow", http.MethodPost)
	case http.StatusUnauthorized:
		h.Set("WWW-Authenticate", `Bearer realm="matrspace-metrics-relay"`)
	}
	if o.retryAfter > 0 {
		h.Set("Retry-After", strconv.FormatInt(int64((o.retryAfter+time.Second-1)/time.Second), 10))
	}
	if o.code == http.StatusNoContent {
		w.WriteHeader(o.code)
		return
	}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(o.code)
	_, _ = io.WriteString(w, o.msg+"\n")
}

// bearerToken 取 Authorization 头里的 Bearer 令牌（RFC 6750 §2.1，方案名不分大小写）。没有、不止一个、
// 不是 Bearer 方案、令牌为空或带空白时返回 false。
func bearerToken(h http.Header) (string, bool) {
	vals := h.Values("Authorization")
	if len(vals) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(vals[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimLeft(token, " ")
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

// logDenied 记一次拒绝（限频）。不记令牌。
func (s *Server) logDenied(r *http.Request, reason string) {
	if ok, suppressed := s.deniedLog.allow(time.Now()); ok {
		s.log.Info("metrics relay rejected a request", "reason", reason, "remote", r.RemoteAddr, "suppressed", suppressed)
	}
}

// logUpstream 记一次中继自己处理不了的故障（复核不可用、未就绪、上游不可达或回了认不出的状态码），限频。
func (s *Server) logUpstream(msg string, err error) {
	if ok, suppressed := s.upstreamLog.allow(time.Now()); ok {
		s.log.Info(msg, "error", err.Error(), "suppressed", suppressed)
	}
}

// logLimiter 让同一类日志每 every 最多一条，并数出期间省掉了几条。
type logLimiter struct {
	every time.Duration

	mu         sync.Mutex
	next       time.Time
	suppressed int
}

func (l *logLimiter) allow(now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.next) {
		l.suppressed++
		return false, 0
	}
	l.next = now.Add(l.every)
	n := l.suppressed
	l.suppressed = 0
	return true, n
}
