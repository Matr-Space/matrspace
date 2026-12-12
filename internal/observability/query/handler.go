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
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/observability/catalog"
	"matrspace.com/matrspace/internal/requestid"
)

// Prefix 是访问代理的挂载点（网关路由表里的 /ext/-/observability/，RFC 0001 §4.1）。处理器拿到的是
// 完整路径，自己去掉这个前缀。
const Prefix = "/ext/-/observability/"

// 选项的默认值（obs §4.5、§4.7；网关的 --observability-query-* 与 --observability-retention）。
const (
	DefaultTimeout     = 30 * time.Second
	DefaultConcurrency = 8
	DefaultQueueWait   = 2 * time.Second
	DefaultUserQPS     = 5
	DefaultUserBurst   = 20
	// DefaultRetention 要与后端 chart 的 -retentionPeriod 一致（决定 OB-11）。
	DefaultRetention = 15 * 24 * time.Hour
)

// Options 是处理器的选项。零值取默认值。
type Options struct {
	// Timeout 是一次后端查询的时限。
	Timeout time.Duration
	// Concurrency 是同时进行的后端查询数上限。
	Concurrency int
	// QueueWait 是等并发位置的最长时间，等不到回 429。
	QueueWait time.Duration
	// UserQPS、UserBurst 是每个用户的令牌桶（access 与 query/{id} 共用）。UserQPS 必须是有限的数：
	// NaN 与 +Inf 都会让 rate.Limiter 放行一切（rate.Inf 就是“不限”），而按用户的限流挡在 hub 的
	// 访问检查前面，不能由一个写错的参数关掉；要放宽就给一个大的有限值。
	UserQPS   float64
	UserBurst int
	// Retention 是后端的数据保留期：早于它的时间参数直接拒绝。
	Retention time.Duration
	// Now 是时钟，测试注入；为空时用 time.Now。
	Now func() time.Time
}

func (o Options) withDefaults() (Options, error) {
	if o.Timeout < 0 || o.Concurrency < 0 || o.QueueWait < 0 || o.UserQPS < 0 || o.UserBurst < 0 || o.Retention < 0 {
		return o, errors.New("observability query: options must not be negative")
	}
	if math.IsNaN(o.UserQPS) || math.IsInf(o.UserQPS, 0) {
		// NaN < 0 为假，上面的检查拦不住它。
		return o, fmt.Errorf("observability query: user QPS %v is not a finite number", o.UserQPS)
	}
	if o.Timeout == 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Concurrency == 0 {
		o.Concurrency = DefaultConcurrency
	}
	if o.QueueWait == 0 {
		o.QueueWait = DefaultQueueWait
	}
	if o.UserQPS == 0 {
		o.UserQPS = DefaultUserQPS
	}
	if o.UserBurst == 0 {
		o.UserBurst = DefaultUserBurst
	}
	if o.Retention == 0 {
		o.Retention = DefaultRetention
	}
	if o.Retention < time.Hour {
		return o, fmt.Errorf("observability query: retention %s is shorter than one hour", o.Retention)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o, nil
}

// Handler 是 /ext/-/observability/ 的处理器。
type Handler struct {
	opts     Options
	authz    Authorizer
	clusters ClusterResolver
	scope    CredentialScope
	backend  Backend
	log      logr.Logger

	users       *userLimiters
	sem         *semaphore
	catalogJSON []byte
}

// NewHandler 构造处理器。四个依赖都不能为空：缺了任何一个就没有处理器，路由保持 501（决定 OB-13：
// 后端没有配置时 Handlers.Observability 为 nil）。
func NewHandler(o Options, a Authorizer, r ClusterResolver, s CredentialScope, b Backend, log logr.Logger) (*Handler, error) {
	if a == nil || r == nil || s == nil || b == nil {
		return nil, errors.New("observability query: authorizer, cluster resolver, credential scope and backend are required")
	}
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	cat, err := json.Marshal(newCatalog())
	if err != nil {
		return nil, fmt.Errorf("observability query: encode catalog: %w", err)
	}
	return &Handler{
		opts: o, authz: a, clusters: r, scope: s, backend: b, log: log,
		users:       newUserLimiters(o.UserQPS, o.UserBurst, maxTrackedUsers),
		sem:         newSemaphore(o.Concurrency, o.QueueWait),
		catalogJSON: append(cat, '\n'),
	}, nil
}

type routeKind int

const (
	routeNone routeKind = iota
	routeCatalog
	routeAccess
	routeQuery
)

// route 按完整路径找路由。路径里有任何百分号编码（RawPath 非空）一律不认：合法的路径只由小写字母、
// 数字、点、横线与斜杠组成，不需要编码；编码过的点与斜杠只可能是路径混淆。形状不对的查询 ID 也在这里
// 挡掉（404）；形状对而目录里没有的，在访问检查之后才回 404。
func route(u *url.URL) (routeKind, string) {
	if u.RawPath != "" {
		return routeNone, ""
	}
	rest, ok := strings.CutPrefix(u.Path, Prefix)
	if !ok {
		return routeNone, ""
	}
	switch rest {
	case "query":
		return routeCatalog, ""
	case "access":
		return routeAccess, ""
	}
	if id, ok := strings.CutPrefix(rest, "query/"); ok && catalog.ValidID(id) {
		return routeQuery, id
	}
	return routeNone, ""
}

// ServeHTTP 实现 http.Handler。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	secureHeaders(w.Header())
	rt, queryID := route(r.URL)
	if rt == routeNone {
		writeStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "the server could not find the requested resource")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeStatus(w, http.StatusMethodNotAllowed, metav1.StatusReasonMethodNotAllowed, "only GET is supported")
		return
	}
	id, ok := identity.From(r.Context())
	if !ok {
		writeStatus(w, http.StatusUnauthorized, metav1.StatusReasonUnauthorized, "Unauthorized")
		return
	}
	x := &exchange{h: h, w: w, r: r, id: id, started: h.opts.Now()}
	switch rt {
	case routeCatalog:
		x.route = "catalog"
	case routeAccess:
		x.route = "access"
	default:
		x.route, x.query = "query", queryID
	}
	if rt != routeCatalog {
		defer x.audit()
	}
	if reason := credentialRejected(id); reason != "" {
		x.fail(http.StatusForbidden, metav1.StatusReasonForbidden, "credential", reason)
		return
	}
	switch rt {
	case routeCatalog:
		h.serveCatalog(x)
	case routeAccess:
		h.serveAccess(x)
	default:
		h.serveQuery(x)
	}
}

// credentialRejected 是第 1 步：只收 console 通道的会话、oidc 访问令牌与个人访问令牌。MCP 令牌在 /ext
// 上本来就认证不过（RFC 0001 §3.2），扩展身份凭据在 /ext 无效（§6.1）；这里按白名单再拒一次，
// 平台服务账号与助手委托令牌在阶段一也不收（v0.3 不签发它们）。
func credentialRejected(id *identity.Identity) string {
	if id.Channel() != assertion.ChannelConsole {
		return "the observability API accepts console credentials only"
	}
	switch id.Credential() {
	case assertion.CredentialSession, assertion.CredentialOIDC, assertion.CredentialPAT:
		return ""
	}
	return fmt.Sprintf("credentials of kind %q cannot read metrics", id.Credential())
}

func (h *Handler) serveCatalog(x *exchange) {
	if _, err := parseParams(x.r.URL.RawQuery, nil); err != nil {
		x.fail(http.StatusBadRequest, metav1.StatusReasonBadRequest, "params", err.Error())
		return
	}
	x.w.WriteHeader(http.StatusOK)
	_, _ = x.w.Write(h.catalogJSON)
}

// serveAccess 是 access 路由：与 query/{id} 走同样的第 1 至 6 步，但无权时回 200 与 allowed:false
// （控制台据此决定显不显示监控页），只有有权的调用者才会得到 404、409 或 503（obs §4.5 末段）。
func (h *Handler) serveAccess(x *exchange) {
	p, err := parseParams(x.r.URL.RawQuery, accessParams)
	if err != nil {
		x.fail(http.StatusBadRequest, metav1.StatusReasonBadRequest, "params", err.Error())
		return
	}
	name, err := clusterName(p)
	if err != nil {
		x.fail(http.StatusBadRequest, metav1.StatusReasonBadRequest, "params", err.Error())
		return
	}
	x.cluster = name
	if !h.allowUser(x) {
		return
	}
	v := h.authorize(x.r.Context(), x.id, name)
	switch {
	case v.denied != "":
		x.decision = "deny:" + v.denied
		x.reply(AccessReview{APIVersion: APIVersion, Kind: KindAccessReview, Cluster: name, Allowed: false})
	case v.fail != nil:
		x.failWith(v.fail)
	default:
		x.clusterID = v.cluster.ID
		x.decision = "allow"
		x.reply(AccessReview{APIVersion: APIVersion, Kind: KindAccessReview, Cluster: name, Allowed: true})
	}
}

func (h *Handler) serveQuery(x *exchange) {
	ctx := x.r.Context()
	p, err := parseParams(x.r.URL.RawQuery, queryParams)
	if err != nil {
		x.fail(http.StatusBadRequest, metav1.StatusReasonBadRequest, "params", err.Error())
		return
	}
	name, err := clusterName(p)
	if err != nil {
		x.fail(http.StatusBadRequest, metav1.StatusReasonBadRequest, "params", err.Error())
		return
	}
	x.cluster = name
	if !h.allowUser(x) {
		return
	}

	v := h.authorize(ctx, x.id, name)
	switch {
	case v.denied != "":
		x.fail(http.StatusForbidden, metav1.StatusReasonForbidden, "deny:"+v.denied,
			fmt.Sprintf("not allowed to read metrics of cluster %q", name))
		return
	case v.fail != nil:
		x.failWith(v.fail)
		return
	}
	x.clusterID = v.cluster.ID

	q, ok := catalog.Get(x.query)
	if !ok {
		x.fail(http.StatusNotFound, metav1.StatusReasonNotFound, "unknown-query", fmt.Sprintf("query %q does not exist", x.query))
		return
	}
	var win window
	now := time.Unix(h.opts.Now().Unix(), 0)
	if q.Kind == catalog.KindRange {
		if err = onlyParams(p, rangeParams, q.Kind); err == nil {
			win, err = rangeWindow(q, p, now, h.opts.Retention)
		}
	} else {
		if err = onlyParams(p, instantParams, q.Kind); err == nil {
			win, err = instantWindow(p, now, h.opts.Retention)
		}
	}
	if err != nil {
		x.fail(http.StatusBadRequest, metav1.StatusReasonBadRequest, "params", err.Error())
		return
	}
	x.win, x.kind = win, q.Kind

	expr, err := q.Render(v.cluster.ID)
	if err != nil {
		// 解析器给出的 ID 不是 DNS 标签：适配器的缺陷，不能拿它拼表达式。
		h.log.Error(err, "cluster resolver returned an unusable cluster ID", "cluster", name)
		x.fail(http.StatusInternalServerError, metav1.StatusReasonInternalError, "bad-cluster-id", "internal error")
		return
	}
	if !h.sem.acquire(ctx) {
		x.w.Header().Set("Retry-After", "1")
		x.fail(http.StatusTooManyRequests, metav1.StatusReasonTooManyRequests, "concurrency", "too many concurrent metrics queries")
		return
	}
	// 位置用 defer 还：后端实现 panic 时 net/http 与网关的崩溃恢复会接住它，进程照常运行，位置要是
	// 不还，每 panic 一次就永久少一个，Concurrency 次之后所有查询都回 429。
	res, err := func() (*Result, error) {
		defer h.sem.release()
		return h.run(ctx, q, win, expr, v.cluster.ID)
	}()
	if err != nil {
		x.backendFailed(err)
		return
	}

	// 后端返回之后再解析一次：结果只在集群名仍指向这个 ID 时交出去，否则可能把删除前的旧集群的
	// 数据交给重建后的新集群的管理员（硬约束 3；决定 OB-9）。
	if c, rerr := h.clusters.Resolve(ctx, name); rerr != nil || c.ID != v.cluster.ID {
		x.fail(http.StatusConflict, metav1.StatusReasonConflict, "cluster-changed",
			fmt.Sprintf("cluster %q changed during the request; retry", name))
		return
	}

	series, resultType, truncated, warnings, err := convert(q, win, res)
	if err != nil {
		// convert 的错误都包着 ErrBadResponse，与后端客户端报告的解析失败同样回 502。
		x.backendFailed(err)
		return
	}
	if len(res.Warnings) > 0 {
		h.log.Info("observability query: backend warnings", "query", q.ID, "cluster", name, "warnings", res.Warnings)
	}
	out := QueryResult{
		APIVersion: APIVersion, Kind: KindQueryResult, Query: q.ID, Cluster: name, Unit: string(q.Unit),
		ResultType: resultType, Series: series, Truncated: truncated, Warnings: warnings,
	}
	if q.Kind == catalog.KindRange {
		start, end, step := win.start.Unix(), win.end.Unix(), int64(win.step/time.Second)
		out.Start, out.End, out.Step = &start, &end, &step
	} else {
		at := win.at.Unix()
		out.Time = &at
	}
	x.decision = "allow"
	x.reply(out)
}

// run 调用后端，带上查询的时限。
func (h *Handler) run(ctx context.Context, q catalog.FixedQuery, w window, expr string, id assertion.ClusterID) (*Result, error) {
	ctx, cancel := context.WithTimeout(ctx, h.opts.Timeout)
	defer cancel()
	var (
		res *Result
		err error
	)
	if q.Kind == catalog.KindRange {
		res, err = h.backend.QueryRange(ctx, expr, w.start, w.end, w.step, string(id))
	} else {
		res, err = h.backend.Query(ctx, expr, w.at, string(id))
	}
	if err == nil && ctx.Err() != nil {
		// 后端忽略了截止时间；时限已过的结果不用。
		err = ctx.Err()
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	return res, err
}

// allowUser 是按用户的限流（见 doc.go 第 3 步）。用户 UID 为空时按用户名（平台用户都有 UID，这只是兜底）。
func (h *Handler) allowUser(x *exchange) bool {
	key := "uid:" + x.id.UID()
	if x.id.UID() == "" {
		key = "name:" + x.id.Name()
	}
	if h.users.allow(key, h.opts.Now()) {
		return true
	}
	x.w.Header().Set("Retry-After", "1")
	x.fail(http.StatusTooManyRequests, metav1.StatusReasonTooManyRequests, "rate-limit", "too many metrics requests; slow down")
	return false
}

// verdict 是第 2 至 6 步的结果：denied 非空表示无权（不透露集群是否存在），fail 非空表示有权但要回一个
// 错误，两者都空时 cluster 是可用的集群。
type verdict struct {
	cluster Cluster
	denied  string
	fail    *failure
}

type failure struct {
	code       int
	reason     metav1.StatusReason
	decision   string
	message    string
	retryAfter string
}

// authorize 是 obs §4.5 的第 2 至 6 步。
func (h *Handler) authorize(ctx context.Context, id *identity.Identity, name string) verdict {
	// 第 2 步：先解析，结果留着；无论集群在不在，下面的访问检查都照做。
	c, rerr := h.clusters.Resolve(ctx, name)

	// 第 3 步：个人访问令牌的范围。
	if !h.scope.AllowsCluster(id, name) {
		return verdict{denied: "credential-scope"}
	}
	// 第 4 步：hub 上的访问检查。出错按失败即关处理：不放行，也不回 403（那会让调用者以为自己无权）。
	ok, err := h.authz.Allowed(ctx, id, name)
	if err != nil {
		h.log.Error(err, "observability query: access check failed", "cluster", name, "user", id.Name())
		return verdict{fail: &failure{http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable,
			"authz-error", "the access check is temporarily unavailable", "5"}}
	}
	if !ok {
		return verdict{denied: "rbac"}
	}

	// 第 5 步：有权之后才说集群的状态。
	switch {
	case rerr == nil && c.ID == "":
		h.log.Error(errors.New("empty cluster ID"), "observability query: cluster resolver returned no ID", "cluster", name)
		return verdict{fail: notReady(name)}
	case rerr == nil:
	case errors.Is(rerr, ErrClusterNotFound):
		return verdict{fail: &failure{http.StatusNotFound, metav1.StatusReasonNotFound, "cluster-not-found",
			fmt.Sprintf("cluster %q not found", name), ""}}
	case errors.Is(rerr, ErrClusterIDConflict):
		return verdict{fail: &failure{http.StatusConflict, metav1.StatusReasonConflict, "cluster-id-conflict",
			fmt.Sprintf("cluster %q shares its cluster ID with another cluster", name), ""}}
	case errors.Is(rerr, ErrClusterNotReady):
		return verdict{fail: notReady(name)}
	default:
		h.log.Error(rerr, "observability query: cluster resolution failed", "cluster", name)
		return verdict{fail: &failure{http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable,
			"cluster-resolution-error", "cluster resolution is temporarily unavailable", "5"}}
	}

	// 第 6 步：访问检查可能花了一个往返，期间集群可能被删除重建（同名、新 ID）。
	if again, err := h.clusters.Resolve(ctx, name); err != nil || again.ID != c.ID {
		return verdict{fail: &failure{http.StatusConflict, metav1.StatusReasonConflict, "cluster-changed",
			fmt.Sprintf("cluster %q changed during the request; retry", name), ""}}
	}
	return verdict{cluster: c}
}

func notReady(name string) *failure {
	return &failure{http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, "cluster-not-ready",
		fmt.Sprintf("cluster %q is not ready (no cluster ID yet, or being deleted)", name), "5"}
}

// exchange 是一次请求的处理状态，供写响应与审计日志共用。
type exchange struct {
	h  *Handler
	w  http.ResponseWriter
	r  *http.Request
	id *identity.Identity

	route     string
	query     string
	cluster   string
	clusterID assertion.ClusterID
	kind      catalog.Kind
	win       window
	decision  string
	code      int
	started   time.Time
}

func (x *exchange) fail(code int, reason metav1.StatusReason, decision, message string) {
	x.code, x.decision = code, decision
	writeStatus(x.w, code, reason, message)
}

func (x *exchange) failWith(f *failure) {
	if f.retryAfter != "" {
		x.w.Header().Set("Retry-After", f.retryAfter)
	}
	x.fail(f.code, f.reason, f.decision, f.message)
}

// reasonBadGateway 是 502 的 Status reason（metav1 没有对应的常量）。
const reasonBadGateway metav1.StatusReason = "BadGateway"

// backendFailed 按 Backend 的错误约定把后端的错误映射成 504、502 或 503（决定 OB-13；RFC 0001 §5.5
// 第 3 点）。错误原文只进日志，不进响应。超时先判：时限已过时后端给的任何错误都按超时报告。
func (x *exchange) backendFailed(err error) {
	x.h.log.Error(err, "observability query: backend query failed", "query", x.query, "cluster", x.cluster)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		x.fail(http.StatusGatewayTimeout, metav1.StatusReasonTimeout, "backend-timeout", "the metrics backend did not answer in time")
		return
	case errors.Is(err, ErrBadResponse):
		// 不带 Retry-After：同样的查询多半得到同样的响应，不该叫客户端重试。
		x.fail(http.StatusBadGateway, reasonBadGateway, "bad-response", "the metrics backend returned an unusable result")
		return
	}
	x.w.Header().Set("Retry-After", "10")
	x.fail(http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, "backend-unavailable", "the metrics backend is unavailable")
}

// reply 写 200 与 JSON。先编码再写头，编码失败时还能回 500。
func (x *exchange) reply(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		x.h.log.Error(err, "observability query: encode response")
		x.fail(http.StatusInternalServerError, metav1.StatusReasonInternalError, "encode-error", "internal error")
		return
	}
	x.code = http.StatusOK
	x.w.WriteHeader(http.StatusOK)
	_, _ = x.w.Write(append(b, '\n'))
}

// audit 写一行结构化日志 observability.query（obs §4.5 第 12 步）。外层的审计过滤器另记每个请求；这一行
// 补上判定与查询的细节。
func (x *exchange) audit() {
	kv := []any{
		"requestID", requestid.From(x.r.Context()),
		"route", x.route,
		"user", x.id.Name(),
		"credential", string(x.id.Credential()),
		"channel", string(x.id.Channel()),
		"cluster", x.cluster,
		"clusterID", string(x.clusterID),
		"decision", x.decision,
		"code", x.code,
		"latencyMs", x.h.opts.Now().Sub(x.started).Milliseconds(),
	}
	if x.query != "" {
		kv = append(kv, "query", x.query)
	}
	switch x.kind {
	case catalog.KindRange:
		kv = append(kv, "start", x.win.start.Unix(), "end", x.win.end.Unix(), "step", int64(x.win.step/time.Second))
	case catalog.KindInstant:
		kv = append(kv, "time", x.win.at.Unix())
	}
	x.h.log.Info("observability.query", kv...)
}

// secureHeaders 写每个响应（含错误）都带的头（硬约束 5；RFC 0001 §5.5 第 2 点：覆盖写入，不是追加）。
// 响应里没有 Set-Cookie：本包从不设置 cookie，也从不复制后端的响应头。
func secureHeaders(h http.Header) {
	h.Set("Content-Type", "application/json")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "no-store")
}

func writeStatus(w http.ResponseWriter, code int, reason metav1.StatusReason, message string) {
	filters.WriteStatus(w, code, string(reason), message)
}
