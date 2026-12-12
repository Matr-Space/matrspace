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

package longconn

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
	"matrspace.com/matrspace/internal/requestinfo"
)

// Kind 是长连接的种类，也是指标的 kind 标签。只接受下面几个值（Admit 校验），标签因此是低基数的。
type Kind string

// 长连接的种类。
const (
	KindExec        Kind = "exec"
	KindAttach      Kind = "attach"
	KindPortForward Kind = "portforward"
	KindWatch       Kind = "watch"
	KindLog         Kind = "log"
	// KindMCPStream 是 MCP 的 subscriptions/listen 流（决定 K-11）：Cluster 取 ClusterMCP，撤销凭据时
	// 与经它建立的其余长连接一起关闭。
	KindMCPStream Kind = "mcp-stream"
)

func (k Kind) valid() bool {
	switch k {
	case KindExec, KindAttach, KindPortForward, KindWatch, KindLog, KindMCPStream:
		return true
	}
	return false
}

// 不经隧道的长连接用的伪集群 ID。真实集群的 ID 是 UUIDv4（alpha 的 hub 保留 host），不会与它们相撞。
const (
	// ClusterHub 是 hub 代理（/apis）上的 watch（长连接规格 W9）。
	ClusterHub assertion.ClusterID = "hub"
	// ClusterMCP 是 MCP 端点上的 subscriptions/listen 流（决定 K-11）。
	ClusterMCP assertion.ClusterID = "mcp"
)

// 长连接寿命与数量的默认值（RFC 0001 §6.9；RFC 0002 §9.6；长连接规格 W9 的参数表）。网关参数
// （v0.3.0 计划 P2.2 的 gateway.LongConnOptions）以它们为默认值。
const (
	DefaultExecMaxAge    = 4 * time.Hour
	DefaultStreamMaxAge  = 60 * time.Minute
	DefaultTerminalIdle  = 15 * time.Minute
	DefaultMaxPerCluster = 128
)

// Limits 是按连接类别取的寿命参数。
type Limits struct {
	// ExecMaxAge 是 exec、attach、端口转发的最长寿命。
	ExecMaxAge time.Duration
	// StreamMaxAge 是 watch 与跟随的日志的最长寿命。
	StreamMaxAge time.Duration
	// TerminalIdle 是 tty 为真的 exec、attach 的空闲上限（决定 K-84）。
	TerminalIdle time.Duration
}

// DefaultLimits 返回默认的寿命参数。
func DefaultLimits() Limits {
	return Limits{ExecMaxAge: DefaultExecMaxAge, StreamMaxAge: DefaultStreamMaxAge, TerminalIdle: DefaultTerminalIdle}
}

// For 按请求分类给出要登记的最长寿命与空闲上限（长连接规格 W4 第 5 步）：Upgrade 取 ExecMaxAge，
// 其中 exec、attach 且 tty 为真时另取 TerminalIdle（端口转发与非 tty 会话不按空闲断开）；Stream 取
// StreamMaxAge，不按空闲断开；Normal 返回 (0, 0)，表示不登记。
func (l Limits) For(c requestinfo.Classification) (maxAge, idle time.Duration) {
	switch c.Kind {
	case requestinfo.Upgrade:
		if c.TTY && (c.Subresource == requestinfo.SubresourceExec || c.Subresource == requestinfo.SubresourceAttach) {
			idle = l.TerminalIdle
		}
		return l.ExecMaxAge, idle
	case requestinfo.Stream:
		return l.StreamMaxAge, 0
	}
	return 0, 0
}

// KindOf 把请求分类映射为登记用的种类；Normal 与不认识的分类返回 false。
func KindOf(c requestinfo.Classification) (Kind, bool) {
	switch c.Kind {
	case requestinfo.Upgrade:
		switch c.Subresource {
		case requestinfo.SubresourceExec:
			return KindExec, true
		case requestinfo.SubresourceAttach:
			return KindAttach, true
		case requestinfo.SubresourcePortForward:
			return KindPortForward, true
		}
	case requestinfo.Stream:
		if c.Subresource == requestinfo.SubresourceLog {
			return KindLog, true
		}
		return KindWatch, true
	}
	return "", false
}

// Entry 是一条长连接的登记项。调用方填主体、凭据、集群与寿命；Started 由 Admit 填。
type Entry struct {
	// ID 是这条连接的断言 jti（集群代理）或其他唯一标识；RequestID 是入口请求 ID（为空时 Admit 从
	// 上下文取）。
	ID, RequestID string
	// Cluster 是集群 ID；hub 代理的 watch 用 ClusterHub，MCP 的流用 ClusterMCP。每集群上限按它计。
	Cluster assertion.ClusterID
	// ClusterName 是集群名，只用于日志。
	ClusterName string
	// User 是平台主体名（matr:user:<名>），UserUID 是它的 UID。用户被禁用、删除或 UID 变化时按它们关闭。
	User, UserUID string
	// SessionID 是凭据所属的浏览器会话 ID（个人访问令牌为空）；登出时按它关闭。
	SessionID string
	// Credential 是凭据类别，CredentialID 是凭据的标识（会话 ID 或个人访问令牌的标识）。撤销一份凭据
	// （删除 PAT 等）时按 CredentialID 关闭经它建立的连接（决定 K-11）。
	Credential   assertion.CredentialKind
	CredentialID string
	// GroupsHash 是登记时的组集合哈希（GroupsHash）；组变化时重算比较，不等即关闭。
	GroupsHash string
	// Kind 是种类，必须是本包定义的值之一。
	Kind Kind
	// MaxAge 是最长寿命，必须在 (0, assertion.MaxConnectionAgeLimit] 之内。IdleTimeout 是客户端方向的
	// 空闲上限，0 表示不按空闲断开（只对升级连接生效，见 WrapResponseWriter）。
	MaxAge, IdleTimeout time.Duration
	// Started 是登记时间（Options.Now），由 Admit 填写，调用方填的值被覆盖。
	Started time.Time

	// st 是这条连接的运行时状态（取消函数、字节计数），登记表与劫持包装共用。快照里为 nil。
	st *connState
}

// connState 是一条已登记连接的运行时状态。
type connState struct {
	ctx      context.Context // 登记上下文（含最长寿命的计时器）
	cancel   context.CancelCauseFunc
	now      func() time.Time // Options.Now，空闲判定用
	fired    atomic.Bool      // 已被 fire 取消过
	bytesIn  atomic.Int64     // 客户端到网关
	bytesOut atomic.Int64     // 网关到客户端
}

// fire 以 cause 取消登记上下文，报告是不是这一次让它结束的。上下文已经结束（被别的原因取消、到期、
// 上层取消）时什么也不做；同一时刻的两次 fire 只有一次返回 true。
func (st *connState) fire(cause error) bool {
	if st.ctx.Err() != nil {
		return false
	}
	won := st.fired.CompareAndSwap(false, true)
	st.cancel(cause)
	return won
}

// Cancel 以 cause 取消这条连接的登记上下文：Admit 返回的上下文随之结束（取消原因先到先得）。对 EntryFrom
// 得到的项有效；对快照里的项与零值什么也不做。cause 应是本包的取消原因之一。
func (e *Entry) Cancel(cause error) {
	if e != nil && e.st != nil {
		e.st.fire(cause)
	}
}

// ForIdentity 返回填好主体与凭据字段的 Entry：User、UserUID、SessionID、Credential、CredentialID，
// GroupsHash 取 GroupsHash(groups)。其余字段（ID、Cluster、Kind、寿命）由调用方填。
//
// groups 必须与组变化触发器重算时用的是同一个来源（决定 K-11：expand.Index.Full(user)），否则登记的
// 哈希与重算的哈希天然不等，连接会被误关。组展开接上之前（v0.3.0 计划 P2.8）两边都用 id.Groups()。
func ForIdentity(id *identity.Identity, groups []string) Entry {
	return Entry{
		User:         id.Name(),
		UserUID:      id.UID(),
		SessionID:    id.SessionID(),
		Credential:   id.Credential(),
		CredentialID: id.CredentialID(),
		GroupsHash:   GroupsHash(groups),
	}
}

// GroupsHash 返回组集合的哈希：排序去重之后逐项以“长度 + 内容”编码，取 SHA-256 的前 16 个十六进制字符
// （64 位）。只用于判断“组集合变了没有”，登记与重算两侧调同一个函数，编码是本包的内部约定。
//
// 规格原写“以 \n 连接”，那样 ["a\nb"] 与 ["a", "b"] 得出同一个哈希；组名虽然由平台按命名规则生成，
// 长度前缀不花任何代价就排除了这种歧义。
func GroupsHash(groups []string) string {
	gs := slices.Clone(groups)
	slices.Sort(gs)
	gs = slices.Compact(gs)
	h := sha256.New()
	var n [binary.MaxVarintLen64]byte
	for _, g := range gs {
		h.Write(n[:binary.PutUvarint(n[:], uint64(len(g)))])
		h.Write([]byte(g))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Options 是登记表的配置。
type Options struct {
	// MaxPerCluster 是每个集群（按 Entry.Cluster 计，含伪集群 ClusterHub、ClusterMCP）同时登记的长连接
	// 上限；≤ 0 表示不限。组装时取 --max-long-connections-per-cluster（默认 DefaultMaxPerCluster）。
	MaxPerCluster int
	// Now 返回当前时间，用于 Started 与空闲判定；为空时取 time.Now。最长寿命用上下文的计时器（真实时钟），
	// 不经它。
	Now func() time.Time
	// Log 写每条长连接的开始与结束（审计的一部分，与入口审计行按 requestID 关联）。零值不输出。
	Log logr.Logger
	// Registerer 是指标的注册处；为空时用 controller-runtime 的 metrics.Registry（internal/health 的
	// /metrics 从那里输出）。同一注册处上的多个登记表共用同一组指标。
	Registerer prometheus.Registerer
}

// Registry 是长连接登记表（RFC 0001 §6.9）。并发安全。用 NewRegistry 构造。
type Registry struct {
	now     func() time.Time
	max     int
	log     logr.Logger
	metrics *metricSet

	mu         sync.Mutex
	entries    map[*connState]*Entry
	perCluster map[assertion.ClusterID]int
	closed     bool
}

// NewRegistry 返回一个空的登记表。指标注册失败（与已注册的同名指标定义不同）时 panic：那是编程错误。
func NewRegistry(o Options) *Registry {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &Registry{
		now:        now,
		max:        o.MaxPerCluster,
		log:        o.Log,
		metrics:    metricsFor(o.Registerer),
		entries:    map[*connState]*Entry{},
		perCluster: map[assertion.ClusterID]int{},
	}
}

type entryKey struct{}

// Admit 登记一条长连接，返回它的登记上下文与 release。
//
// 登记上下文由 parent 派生：先 context.WithCancelCause，再套一个 MaxAge 后以 ErrMaxConnectionAge 取消的
// 计时器；CloseWhere、CloseAll、空闲计时与 TunnelConn 以各自的原因取消它，原因先到先得。调用方把它用作
// 出站请求的上下文（升级请求：ReverseProxy 在它结束时关后端连接），或经 WithStreamContext 挂上去、在
// ModifyResponse 里用 DeadlineBody 包响应体（流）。
//
// release 在请求结束时调用（defer），可以调多次：注销、取消上下文、记指标、写结束日志与入口审计行的
// closeReason。
//
// 错误：e 不合法（种类不认识、集群为空、MaxAge 越界、IdleTimeout 为负）时返回描述错误；该集群已到
// 上限时返回 ErrTooManyConnections（429）；CloseAll 之后返回 ErrShutdown（503）。
func (r *Registry) Admit(parent context.Context, e Entry) (ctx context.Context, release func(), err error) {
	if err := validate(&e); err != nil {
		return nil, nil, err
	}
	if e.RequestID == "" {
		e.RequestID = requestid.From(parent)
	}
	// 先建好上下文再登记：登记之后 CloseWhere 随时可能取消它。
	cctx, cancel := context.WithCancelCause(parent)
	dctx, stop := context.WithTimeoutCause(cctx, e.MaxAge, ErrMaxConnectionAge)
	st := &connState{ctx: dctx, cancel: cancel, now: r.now}
	e.st = st

	r.mu.Lock()
	var reject error
	switch {
	case r.closed:
		reject = ErrShutdown
	case r.max > 0 && r.perCluster[e.Cluster] >= r.max:
		reject = ErrTooManyConnections
	default:
		e.Started = r.now()
		stored := e
		r.entries[st] = &stored
		r.perCluster[e.Cluster]++
	}
	r.mu.Unlock()
	if reject != nil {
		stop()
		cancel(reject)
		label := rejectLimit
		if errors.Is(reject, ErrShutdown) {
			label = rejectShutdown
		}
		r.metrics.rejected.WithLabelValues(label).Inc()
		return nil, nil, reject
	}

	// 上下文里放一份副本：调用方改它不影响登记表，Cancel 经共用的 st 生效。
	view := e
	ctx = context.WithValue(dctx, entryKey{}, &view)

	r.metrics.active.WithLabelValues(string(e.Kind)).Inc()
	r.log.Info("longconn start", "requestID", e.RequestID, "jti", e.ID, "user", e.User,
		"cluster", string(e.Cluster), "clusterName", e.ClusterName, "kind", string(e.Kind),
		"credential", string(e.Credential), "maxAge", e.MaxAge.String(), "idle", e.IdleTimeout.String())
	filters.Annotate(parent, "longConn", string(e.Kind), "cluster", string(e.Cluster), "jti", e.ID)

	var once sync.Once
	release = func() {
		once.Do(func() {
			reason := reasonOf(ctx)
			cancel(context.Canceled)
			stop()
			r.mu.Lock()
			delete(r.entries, st)
			if r.perCluster[e.Cluster]--; r.perCluster[e.Cluster] <= 0 {
				delete(r.perCluster, e.Cluster)
			}
			r.mu.Unlock()
			r.metrics.active.WithLabelValues(string(e.Kind)).Dec()
			r.metrics.closed.WithLabelValues(string(e.Kind), reason).Inc()
			r.log.Info("longconn end", "requestID", e.RequestID, "jti", e.ID, "user", e.User,
				"cluster", string(e.Cluster), "kind", string(e.Kind), "duration", r.now().Sub(e.Started).String(),
				"closeReason", reason, "bytesIn", st.bytesIn.Load(), "bytesOut", st.bytesOut.Load())
			filters.Annotate(parent, "closeReason", reason)
		})
	}
	return ctx, release, nil
}

func validate(e *Entry) error {
	switch {
	case !e.Kind.valid():
		return fmt.Errorf("longconn: unknown kind %q", e.Kind)
	case e.Cluster == "":
		return errors.New("longconn: cluster is required")
	case e.MaxAge <= 0 || e.MaxAge > assertion.MaxConnectionAgeLimit:
		return fmt.Errorf("longconn: max age %s out of range (0, %s]", e.MaxAge, assertion.MaxConnectionAgeLimit)
	case e.IdleTimeout < 0:
		return fmt.Errorf("longconn: negative idle timeout %s", e.IdleTimeout)
	}
	return nil
}

// CloseWhere 以 cause 取消所有 match 为真的连接，返回这次调用新取消的条数（已被别的原因取消的不计）。
// match 拿到的是登记项的副本，改它不影响登记表；match 在登记表的锁内调用，不能回调登记表。
func (r *Registry) CloseWhere(cause error, match func(*Entry) bool) int {
	r.mu.Lock()
	var hit []*connState
	for st, e := range r.entries {
		c := *e
		c.st = nil
		if match(&c) {
			hit = append(hit, st)
		}
	}
	r.mu.Unlock()
	return cancelAll(hit, cause)
}

// CloseAll 以 cause 取消全部连接，并让之后的 Admit 一律返回 ErrShutdown。用于进程退出：先 CloseAll，
// 再关监听（http.Server.Shutdown 不跟踪已劫持的连接）。返回新取消的条数。
func (r *Registry) CloseAll(cause error) int {
	r.mu.Lock()
	r.closed = true
	hit := make([]*connState, 0, len(r.entries))
	for st := range r.entries {
		hit = append(hit, st)
	}
	r.mu.Unlock()
	return cancelAll(hit, cause)
}

// cancelAll 在锁外取消，返回这一次新取消的条数。取消函数本身是并发安全的，原因先到先得由 context 保证。
func cancelAll(sts []*connState, cause error) int {
	n := 0
	for _, st := range sts {
		if st.fire(cause) {
			n++
		}
	}
	return n
}

// Snapshot 返回当前全部登记项的副本，按 Started、ID 排序。副本不能用来取消连接（Cancel 对它无效）。
func (r *Registry) Snapshot() []Entry {
	r.mu.Lock()
	out := make([]Entry, 0, len(r.entries))
	for _, e := range r.entries {
		c := *e
		c.st = nil
		out = append(out, c)
	}
	r.mu.Unlock()
	slices.SortFunc(out, func(a, b Entry) int {
		return cmp.Or(a.Started.Compare(b.Started), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// EntryFrom 取出登记上下文（Admit 返回的上下文及其派生）里的登记项。返回的是副本，改它不影响登记表；
// 它的 Cancel 对这条连接有效。
func EntryFrom(ctx context.Context) (*Entry, bool) {
	e, ok := ctx.Value(entryKey{}).(*Entry)
	if !ok || e == nil {
		return nil, false
	}
	c := *e
	return &c, true
}
