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
//
// 撤销按 User、SessionID、Credential + CredentialID、GroupsHash 匹配（决定 K-11），这几项为空的登记项
// 永远匹配不上，连接会在撤销之后照样活到最长寿命。所以 Admit 要求它们齐全（见 validate），缺了就拒绝，
// 而不是登记一条关不掉的连接。
type Entry struct {
	// ID 是这条连接的断言 jti（集群代理）或其他唯一标识；RequestID 是入口请求 ID（为空时 Admit 从
	// 上下文取）。
	ID, RequestID string
	// Cluster 是集群 ID；hub 代理的 watch 用 ClusterHub，MCP 的流用 ClusterMCP。每集群上限按它计。
	Cluster assertion.ClusterID
	// ClusterName 是集群名，只用于日志。
	ClusterName string
	// User 是平台主体名（matr:user:<名>），UserUID 是它的 UID。用户被禁用、删除或 UID 变化时按它们关闭。
	// 两者必填。
	User, UserUID string
	// SessionID 是凭据所属的浏览器会话 ID（个人访问令牌为空）；登出时按它关闭。会话凭据必填，且等于
	// CredentialID。
	SessionID string
	// Credential 是凭据类别，CredentialID 是凭据的标识（会话 ID 或个人访问令牌的标识）。撤销一份凭据
	// （删除 PAT 等）时按 CredentialID 关闭经它建立的连接（决定 K-11）。两者必填。
	Credential   assertion.CredentialKind
	CredentialID string
	// GroupsHash 是登记时的组集合哈希（GroupsHash）；组变化时重算比较，不等即关闭。必填。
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
// GroupsHash 取 GroupsHash(groups)。其余字段（ID、Cluster、Kind、寿命）由调用方填。验证器没有给出
// CredentialID（或会话凭据的 SessionID）时，Admit 以 ErrInvalidEntry 拒绝：那样的连接撤销凭据时关不掉。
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
	// 上限（RFC 0002 §9.6）。0 取 DefaultMaxPerCluster，负数是编程错误（NewRegistry panic）。没有“不限”：
	// 上限保护的是隧道与 agent，零值的 Options 也得守住它，不能靠每个调用方记得传参数。组装时取
	// --max-long-connections-per-cluster（参数校验 ≥ 1）。
	MaxPerCluster int
	// Revalidate 在登记项进表之后、Admit 返回之前再核对一次撤销状态，必填（为空时 NewRegistry panic）。
	//
	// 为什么要它：请求先认证，再解析集群、分类，最后 Admit。登出、禁用用户、删 PAT、组变化若落在这段
	// 时间里，触发方调 CloseWhere 时表里还没有这条连接，什么也关不到；请求随后照常登记，拿到一个能活
	// MaxAge（exec 默认 4 小时，至多 24 小时）的上下文——撤销被绕过（RFC 0001 §6.9）。Admit 的做法是先
	// 进表（从此 CloseWhere 扫得到它），再在锁外调 Revalidate 读撤销状态；配合 CloseWhere 的约定（触发方
	// 先更新自己的事实来源，再调 CloseWhere），与触发并发的 Admit 要么在 Revalidate 里看到撤销，要么在
	// CloseWhere 扫表时已经在表里，两条路必占其一。
	//
	// 它读的必须是触发方更新的同一个来源：会话撤销表（authserver.Local 在写撤销表之后才调 OnRevoke 的
	// 回调）、User 缓存（禁用、删除、UID 变化）、PAT 存储（按 Credential、CredentialID）、组展开索引
	// （GroupsHash(expand.Index.Full(e.User)) 与 e.GroupsHash 比较）。撤销了就返回对应的取消原因
	// （ErrSessionRevoked、ErrUserDisabled、ErrGroupsChanged）；状态读不到时返回别的错误，Admit 一样拒绝
	// （失败即关闭）。来源本身要并发安全（锁或原子操作，informer 的缓存即是），上面“两条路必占其一”靠的
	// 就是这两处同步的先后。ctx 是 Admit 的 parent，e 是登记项的副本。它在锁外调用，可以读缓存，但应当
	// 很快：每个长连接请求都要等它。
	Revalidate func(ctx context.Context, e *Entry) error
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
	now        func() time.Time
	max        int
	revalidate func(context.Context, *Entry) error
	log        logr.Logger
	metrics    *metricSet

	mu         sync.Mutex
	entries    map[*connState]*Entry
	perCluster map[assertion.ClusterID]int
	closed     bool
}

// NewRegistry 返回一个空的登记表。以下都是编程错误，panic：MaxPerCluster 为负、Revalidate 为空、指标注册
// 失败（与已注册的同名指标定义不同）。它们只会在启动组装时出现，宁可起不来，也不要带着一个关不掉撤销
// 窗口或不设上限的登记表跑。
func NewRegistry(o Options) *Registry {
	if o.MaxPerCluster < 0 {
		panic(fmt.Sprintf("longconn: negative MaxPerCluster %d", o.MaxPerCluster))
	}
	if o.Revalidate == nil {
		panic("longconn: Options.Revalidate is required")
	}
	maxPer := o.MaxPerCluster
	if maxPer == 0 {
		maxPer = DefaultMaxPerCluster
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &Registry{
		now:        now,
		max:        maxPer,
		revalidate: o.Revalidate,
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
// 顺序：校验 → 进表（占每集群名额；从此 CloseWhere、Snapshot 都看得到它）→ 锁外调 Options.Revalidate →
// 确认这期间没有被 CloseWhere、CloseAll 取消 → 写开始日志、记指标。进表之后的任何一步失败都先注销再
// 返回错误，不留下占名额的登记项。
//
// release 在请求结束时调用（defer），可以调多次：注销、取消上下文、记指标、写结束日志与入口审计行的
// closeReason。
//
// 错误：
//   - e 不合法（ErrInvalidEntry：种类不认识、集群为空、MaxAge 越界、IdleTimeout 为负、撤销用的主体与
//     凭据字段缺失）——调用方的编程错误，按 500 处理；
//   - ErrTooManyConnections：该集群已到上限（429，Retry-After: 5）；
//   - ErrShutdown：CloseAll 之后，或登记期间网关开始退出（503）；
//   - ErrSessionRevoked、ErrUserDisabled、ErrGroupsChanged：Revalidate 发现撤销，或登记期间被 CloseWhere
//     关闭——凭据或主体在认证之后被撤销了（401；组变化时客户端重试即可拿到新的组）；
//   - Revalidate 返回的其他错误原样返回（例如包着 identity.ErrUnavailable 的，按 503）；
//   - 登记期间 parent 结束：返回 context.Cause(parent)。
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
	case r.perCluster[e.Cluster] >= r.max:
		reject = ErrTooManyConnections
	default:
		e.Started = r.now()
		stored := e
		r.entries[st] = &stored
		r.perCluster[e.Cluster]++
	}
	r.mu.Unlock()
	if reject == nil {
		// 进表之后再核对撤销状态（为什么必须是这个顺序见 Options.Revalidate）。
		reject = r.recheck(parent, e)
		if reject == nil && dctx.Err() != nil {
			// Revalidate 读状态时撤销还没落地，但触发方随后的 CloseWhere（或 CloseAll、parent 结束）已经
			// 取消了这条登记项：照样拒绝，不把一个已经结束的上下文当成登记成功交出去。
			reject = context.Cause(dctx)
		}
		if reject != nil {
			r.unregister(st, e.Cluster)
		}
	}
	if reject != nil {
		stop()
		cancel(reject)
		r.metrics.rejected.WithLabelValues(rejectReason(reject)).Inc()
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
			r.unregister(st, e.Cluster)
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

// recheck 以登记项的副本调 Revalidate。Revalidate panic 时先注销这条登记项、取消它的上下文，再让 panic
// 继续往上走（net/http 会按请求恢复它）：否则这条没有主人的登记项会一直占着该集群的一个名额。
func (r *Registry) recheck(parent context.Context, e Entry) error {
	completed := false
	defer func() {
		if !completed {
			r.unregister(e.st, e.Cluster)
			e.st.cancel(errRevalidatePanicked)
		}
	}()
	c := e
	c.st = nil
	err := r.revalidate(parent, &c)
	completed = true
	return err
}

// errRevalidatePanicked 只用作 Revalidate panic 时登记上下文的取消原因；那个上下文不会交给任何人。
var errRevalidatePanicked = errors.New("longconn: revalidate panicked")

// unregister 把登记项移出表，归还它占的每集群名额。
func (r *Registry) unregister(st *connState, cluster assertion.ClusterID) {
	r.mu.Lock()
	delete(r.entries, st)
	if r.perCluster[cluster]--; r.perCluster[cluster] <= 0 {
		delete(r.perCluster, cluster)
	}
	r.mu.Unlock()
}

// ErrInvalidEntry 表示交给 Admit 的登记项不合法。这是调用方的编程错误（按 500 处理），具体原因在包着它
// 的错误文本里。
var ErrInvalidEntry = errors.New("longconn: invalid entry")

func validate(e *Entry) error {
	switch {
	case !e.Kind.valid():
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidEntry, e.Kind)
	case e.Cluster == "":
		return fmt.Errorf("%w: cluster is required", ErrInvalidEntry)
	case e.MaxAge <= 0 || e.MaxAge > assertion.MaxConnectionAgeLimit:
		return fmt.Errorf("%w: max age %s out of range (0, %s]", ErrInvalidEntry, e.MaxAge, assertion.MaxConnectionAgeLimit)
	case e.IdleTimeout < 0:
		return fmt.Errorf("%w: negative idle timeout %s", ErrInvalidEntry, e.IdleTimeout)
	// 以下是撤销匹配用的字段（决定 K-11）。缺一项，对应的那类撤销就永远匹配不上这条连接，它会在撤销
	// 之后照样活到最长寿命，而且没有任何报错——所以在这里拒绝。
	case e.User == "" || e.UserUID == "":
		return fmt.Errorf("%w: user and user UID are required", ErrInvalidEntry)
	case e.Credential == "" || e.CredentialID == "":
		return fmt.Errorf("%w: credential kind and credential ID are required", ErrInvalidEntry)
	case e.Credential == assertion.CredentialSession && e.SessionID != e.CredentialID:
		// 会话凭据的标识就是会话 ID（identity.Identity.CredentialID）；两者不等说明调用方填错了，登出时
		// 按 SessionID 关闭会漏掉它。CredentialID 已确认非空，相等即 SessionID 也非空。
		return fmt.Errorf("%w: session credential must carry its session ID as credential ID", ErrInvalidEntry)
	case e.GroupsHash == "":
		return fmt.Errorf("%w: groups hash is required", ErrInvalidEntry)
	}
	return nil
}

// CloseWhere 以 cause 取消所有 match 为真的连接，返回这次调用新取消的条数（已被别的原因取消的不计）。
// match 拿到的是登记项的副本，改它不影响登记表；match 在登记表的锁内调用，不能回调登记表。表里也有
// 正在 Admit 中（Revalidate 尚未返回）的登记项，它们被取消时 Admit 返回 cause。
//
// 调用约定（撤销不能被认证与 Admit 之间的窗口绕过，见 Options.Revalidate）：触发方必须先更新自己的
// 事实来源——会话撤销表、User 缓存、PAT 存储、组展开索引——再调 CloseWhere，并且 Revalidate 读的是
// 同一个来源。撤销类的触发优先用 CloseSession、CloseCredential、CloseUser、CloseGroupsChanged：
// 它们拒绝空键，手写的谓词 e.SessionID == sid 在 sid 为空时会关掉全部个人访问令牌的连接。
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

// CloseSession 以 ErrSessionRevoked 关闭属于浏览器会话 sid 的连接（登出、强制下线），返回新取消的条数。
// sid 为空时什么也不关，记一条错误日志并返回 0。调用约定同 CloseWhere。
func (r *Registry) CloseSession(sid string) int {
	if sid == "" {
		return r.emptyKey("CloseSession")
	}
	return r.CloseWhere(ErrSessionRevoked, func(e *Entry) bool { return e.SessionID == sid })
}

// CloseCredential 以 ErrSessionRevoked 关闭经凭据（kind, id）建立的连接（删除个人访问令牌等，决定
// K-11），返回新取消的条数。kind 或 id 为空时什么也不关，记一条错误日志并返回 0。调用约定同 CloseWhere。
func (r *Registry) CloseCredential(kind assertion.CredentialKind, id string) int {
	if kind == "" || id == "" {
		return r.emptyKey("CloseCredential")
	}
	return r.CloseWhere(ErrSessionRevoked, func(e *Entry) bool { return e.Credential == kind && e.CredentialID == id })
}

// CloseUser 以 ErrUserDisabled 关闭主体 user（matr:user:<名>）的全部连接（User 被禁用、删除或 UID 变了），
// 返回新取消的条数。user 为空时什么也不关，记一条错误日志并返回 0。调用约定同 CloseWhere。
func (r *Registry) CloseUser(user string) int {
	if user == "" {
		return r.emptyKey("CloseUser")
	}
	return r.CloseWhere(ErrUserDisabled, func(e *Entry) bool { return e.User == user })
}

// CloseGroupsChanged 以 ErrGroupsChanged 关闭主体 user 下组集合哈希不等于 hash 的连接，返回新取消的条数。
// hash 是按当前的组（与 ForIdentity 同一来源）重算的 GroupsHash。user 或 hash 为空时什么也不关，记一条
// 错误日志并返回 0（空 hash 会让该用户的全部连接都“不等”）。调用约定同 CloseWhere。
func (r *Registry) CloseGroupsChanged(user, hash string) int {
	if user == "" || hash == "" {
		return r.emptyKey("CloseGroupsChanged")
	}
	return r.CloseWhere(ErrGroupsChanged, func(e *Entry) bool { return e.User == user && e.GroupsHash != hash })
}

// errEmptyRevocationKey 是撤销键为空时错误日志里的错误。
var errEmptyRevocationKey = errors.New("longconn: empty revocation key, nothing closed")

// emptyKey 记下一次空键的撤销调用（触发方的编程错误）并返回 0。不 panic：触发跑在 informer 或登出的
// 回调里，为它拖垮网关不值得；也不放宽成“全部关闭”，那会让一个空键断掉所有人的连接。
func (r *Registry) emptyKey(op string) int {
	r.log.Error(errEmptyRevocationKey, "longconn revocation ignored", "op", op)
	return 0
}

// CloseAll 以 cause 取消全部连接（含正在 Admit 中的，它们的 Admit 返回 cause），并让之后的 Admit 一律
// 返回 ErrShutdown。用于进程退出：先 CloseAll，再关监听（http.Server.Shutdown 不跟踪已劫持的连接）。
// 返回新取消的条数。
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

// Snapshot 返回当前全部登记项的副本，按 Started、ID 排序，含正在 Admit 中的（组变化的触发按快照枚举
// 用户，正在登记的也要算上）。副本不能用来取消连接（Cancel 对它无效）。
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
