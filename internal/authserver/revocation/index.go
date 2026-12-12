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

package revocation

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	toolscache "k8s.io/client-go/tools/cache"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
	"matrspace.com/matrspace/internal/cachefresh"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// ErrRevoked 表示凭据已被撤销。Check 在命中撤销时返回它（验证器以 401 拒绝，不是 503）。
var ErrRevoked = errors.New("credential has been revoked")

// Claims 是一份凭据里与撤销有关的标识（MCP 规格 10.2）。空的字段不查。
type Claims struct {
	// UserUID 是用户的 metadata.uid（令牌的 uid、会话的 UserUID），查 User 条目。
	UserUID string
	// IssuedAt 是签发时刻：访问令牌的 iat、刷新令牌族的创建时刻；浏览器会话取认证时间（续期会改签发时间，
	// 不改认证时间，User 条目要撤的是那次登录）。早于该用户 User 条目的 notBefore 即撤销；带了 UserUID 而
	// IssuedAt 为零时，只要有 User 条目就按撤销处理（不知道何时签发，失败方向是撤销）。
	IssuedAt time.Time
	// SessionID 是会话 ID（sid），查 Session 条目。
	SessionID string
	// GrantID 是授权记录标识（族 ID，gid），查 Grant 条目。
	GrantID string
	// TokenID 是令牌的 jti，查 Token 条目（含一次性凭据的“已使用”标记）。
	TokenID string
}

// Entry 是索引里的一条撤销，交给 OnRevoke 的回调。
type Entry struct {
	// Name 是对象名。
	Name string
	Type iamv1alpha1.RevocationType
	// Subject 是会话 ID、用户 UID、族 ID 或 jti。
	Subject string
	// NotBefore 只对 User 有意义。
	NotBefore time.Time
	ExpiresAt time.Time
	Reason    string
	// UserHash 是对象上 iam.matrspace.com/user 标签的值（sha256(uid) 的前 16 位十六进制），写入方知道
	// 用户时才有：断开长连接时用它找到该用户的连接。
	UserHash string
}

// Informer 是 Index 需要的 informer 接口：controller-runtime 缓存的 cache.Informer 与 client-go 的
// SharedInformer 都满足。
type Informer interface {
	AddEventHandler(handler toolscache.ResourceEventHandler) (toolscache.ResourceEventHandlerRegistration, error)
}

// IndexOptions 是 NewIndex 的可选项。
type IndexOptions struct {
	// Namespace 是身份状态的命名空间；别的命名空间里的 Revocation 一律忽略（只有这一个命名空间里的条目
	// 受配额与准入保护，RFC 0001 §8.1）。为空时取 matr-identity。
	Namespace string
	// Now 供测试替换时钟。
	Now func() time.Time
	// Registerer 是新鲜度指标的注册处；为空时用 controller-runtime 的 metrics.Registry。
	Registerer prometheus.Registerer
	// Log 记录新鲜度的转变与解析不了的对象。
	Log logr.Logger
}

// userEntry 是一条 User 条目在索引里的样子。
type userEntry struct {
	uid       string
	notBefore time.Time
}

// Index 是撤销列表的内存索引（MCP 规格 10.2）。事件由 informer 的处理协程写，查询由请求协程读。
type Index struct {
	ns    string
	now   func() time.Time
	log   logr.Logger
	fresh *cachefresh.Tracker

	mu sync.RWMutex
	// subjects 是（类型, 主体）→ 对象名的集合（正常时恰好一个）。
	subjects map[subjectKey]map[string]struct{}
	// users 是用户 UID → 对象名 → notBefore（同一用户可以有多条，决定 K-104）。
	users map[string]map[string]time.Time
	// byName 记各对象索引成了什么，更新与删除时据此撤掉旧的索引项。
	byName map[string]indexed
	// beat 是心跳对象最近一次的注解值；只有它变了才算一次心跳。
	beat string

	hooksMu sync.Mutex
	hooks   []func(Entry)
}

type subjectKey struct {
	typ     iamv1alpha1.RevocationType
	subject string
}

type indexed struct {
	key  subjectKey
	user *userEntry
}

// farFuture 是没有 notBefore 的 User 条目的取值：CRD 不接受这样的条目（决定 K-104），万一读到，按
// “该用户此前此后签发的一律撤销”处理，失败方向是撤销。
var farFuture = time.Unix(1<<62, 0)

// NewIndex 返回一个空的索引。新鲜度用心跳：首次同步完成且 heartbeat.MaxAge 内见到过心跳才算新鲜。
func NewIndex(o IndexOptions) *Index {
	ns := o.Namespace
	if ns == "" {
		ns = iamv1alpha1.IdentityNamespace
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &Index{
		ns:  ns,
		now: now,
		log: o.Log,
		fresh: cachefresh.New(cachefresh.KindRevocation, cachefresh.Options{
			Policy:     cachefresh.Policy{Heartbeat: true, MaxStaleness: heartbeat.MaxAge},
			Now:        now,
			Registerer: o.Registerer,
			Log:        o.Log,
		}),
		subjects: map[subjectKey]map[string]struct{}{},
		users:    map[string]map[string]time.Time{},
		byName:   map[string]indexed{},
	}
}

// Attach 在 informer 上登记索引的事件处理器。首次同步以这个处理器收齐初始列表为准（登记的 HasSynced），
// 不以 informer 自己的为准：索引是由事件建起来的。
func (ix *Index) Attach(inf Informer) error {
	reg, err := inf.AddEventHandler(ix.Handler())
	if err != nil {
		return fmt.Errorf("revocation index: add event handler: %w", err)
	}
	ix.fresh.AddSynced(reg.HasSynced)
	return nil
}

// Handler 返回索引的事件处理器（Attach 用它；自己管理 informer 时也可以直接登记，这时要另外调
// Freshness().AddSynced 或 MarkSynced）。
func (ix *Index) Handler() toolscache.ResourceEventHandler {
	return toolscache.ResourceEventHandlerDetailedFuncs{
		AddFunc:    ix.onAdd,
		UpdateFunc: ix.onUpdate,
		DeleteFunc: ix.onDelete,
	}
}

// Freshness 返回撤销列表的新鲜度 Tracker（指标、Run）。
func (ix *Index) Freshness() *cachefresh.Tracker { return ix.fresh }

// OnRevoke 登记新撤销的回调：informer 看到一条新条目时（不含首次同步时已有的条目）在处理协程里同步
// 调用，所以要快、不能阻塞。长连接登记表用它断开被撤销的会话与用户的连接（RFC 0001 §6.9；长连接规格 W6），
// 别的副本写的撤销与强制下线也就一并覆盖（authserver.Local.OnRevoke 的 TODO）。
func (ix *Index) OnRevoke(fn func(Entry)) {
	if fn == nil {
		return
	}
	ix.hooksMu.Lock()
	defer ix.hooksMu.Unlock()
	ix.hooks = append(ix.hooks, fn)
}

// Len 返回索引里的撤销条目数（不含心跳对象）。写入方的软线据此判断（Writer.Count）。
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.byName)
}

// IsRevoked 判断凭据是否已被撤销：会话、族、令牌任一命中，或签发早于该用户 User 条目的 notBefore。
// 命中时返回 (true, nil)，不看新鲜度（撤销了就是撤销了）；没命中而撤销列表不新鲜时返回
// (false, err)，err 包着 identity.ErrUnavailable 与 cachefresh 的 *StaleError，调用方必须拒绝。
func (ix *Index) IsRevoked(c Claims) (bool, error) {
	if ix.lookup(c) {
		return true, nil
	}
	if err := ix.fresh.Check(); err != nil {
		return false, fmt.Errorf("%w: %w", identity.ErrUnavailable, err)
	}
	return false, nil
}

// Check 是 IsRevoked 的另一种写法：已撤销时返回 ErrRevoked，不新鲜时返回包着 identity.ErrUnavailable
// 的错误，都不是时返回 nil。
func (ix *Index) Check(c Claims) error {
	revoked, err := ix.IsRevoked(c)
	switch {
	case err != nil:
		return err
	case revoked:
		return ErrRevoked
	}
	return nil
}

// UserNotBefore 返回该用户 User 条目里最晚的 notBefore；没有 User 条目时 ok 为 false。令牌端点刷新时
// 用它核对“族的创建时间不早于它”（MCP 规格 9.5）。不看新鲜度：调用方另调 Freshness().Check。
func (ix *Index) UserNotBefore(uid string) (time.Time, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.userNotBeforeLocked(uid)
}

func (ix *Index) userNotBeforeLocked(uid string) (time.Time, bool) {
	var latest time.Time
	for _, nb := range ix.users[uid] {
		if nb.After(latest) {
			latest = nb
		}
	}
	return latest, !latest.IsZero()
}

func (ix *Index) lookup(c Claims) bool {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, k := range []subjectKey{
		{iamv1alpha1.RevocationSession, c.SessionID},
		{iamv1alpha1.RevocationGrant, c.GrantID},
		{iamv1alpha1.RevocationToken, c.TokenID},
	} {
		if k.subject != "" && len(ix.subjects[k]) > 0 {
			return true
		}
	}
	if c.UserUID == "" {
		return false
	}
	nb, ok := ix.userNotBeforeLocked(c.UserUID)
	return ok && (c.IssuedAt.IsZero() || c.IssuedAt.Before(nb))
}

func (ix *Index) revocationFrom(obj any) (*iamv1alpha1.Revocation, bool) {
	if d, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	r, ok := obj.(*iamv1alpha1.Revocation)
	if !ok {
		ix.log.Info("ignoring unexpected object in the revocation informer", "type", fmt.Sprintf("%T", obj))
		return nil, false
	}
	return r, r.Namespace == ix.ns
}

func (ix *Index) onAdd(obj any, isInInitialList bool) {
	r, ok := ix.revocationFrom(obj)
	if !ok {
		return
	}
	ix.fresh.ObserveEvent()
	if r.Name == heartbeat.Name {
		ix.mu.Lock()
		ix.beat = r.Annotations[heartbeat.AnnotationBeat]
		ix.mu.Unlock()
		// 首次同步时列出来的心跳对象不是一次“心跳事件”：网关重启时 controller-manager 可能早已停了。按注解
		// 里的时刻算（晚于现在的按现在算），注解没有或坏了就不算，等下一次真正的变化（至多 15 秒）。之后新建
		// 的心跳对象（首次安装、被删后重建）是 controller-manager 刚写的，按看到的时刻算。
		if !isInInitialList {
			ix.fresh.ObserveHeartbeat(ix.now())
		} else if at, ok := heartbeat.BeatTime(r); ok {
			ix.fresh.ObserveHeartbeat(at)
		}
		return
	}
	e := ix.put(r)
	if !isInInitialList {
		ix.notify(e)
	}
}

func (ix *Index) onUpdate(oldObj, newObj any) {
	r, ok := ix.revocationFrom(newObj)
	if !ok {
		return
	}
	ix.fresh.ObserveEvent()
	if r.Name == heartbeat.Name {
		// 只认注解的变化：resync 与重新 list 也会送来 Update（新旧相同），别的字段（标签等）被人改了也不是
		// controller-manager 在写心跳。看到变化的本地时刻就是心跳的时刻（MCP 规格 10.3），不依赖两边的时钟一致。
		v := r.Annotations[heartbeat.AnnotationBeat]
		ix.mu.Lock()
		changed := v != "" && v != ix.beat
		ix.beat = v
		ix.mu.Unlock()
		if changed {
			ix.fresh.ObserveHeartbeat(ix.now())
		}
		return
	}
	// spec 不可变，正常的 Update 只是元数据的变化；照样按新对象重建这一条的索引项。
	ix.put(r)
}

func (ix *Index) onDelete(obj any) {
	r, ok := ix.revocationFrom(obj)
	if !ok {
		return
	}
	ix.fresh.ObserveEvent()
	if r.Name == heartbeat.Name {
		// 心跳对象被删：不再有心跳，60 秒后按落后处理，直到 controller-manager 重建它。
		return
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.removeLocked(r.Name)
}

// put 把一个对象放进索引（先撤掉同名对象旧的索引项），返回它的 Entry。
func (ix *Index) put(r *iamv1alpha1.Revocation) Entry {
	e := Entry{
		Name: r.Name, Type: r.Spec.Type, Subject: r.Spec.Subject,
		ExpiresAt: r.Spec.ExpiresAt.Time, Reason: r.Spec.Reason,
		UserHash: r.Labels[iamv1alpha1.LabelOAuthUser],
	}
	in := indexed{key: subjectKey{r.Spec.Type, r.Spec.Subject}}
	if r.Spec.Type == iamv1alpha1.RevocationUser {
		nb := farFuture
		if r.Spec.NotBefore != nil {
			nb = r.Spec.NotBefore.Time
		}
		e.NotBefore = nb
		in = indexed{user: &userEntry{uid: r.Spec.Subject, notBefore: nb}}
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.removeLocked(r.Name)
	ix.byName[r.Name] = in
	if in.user != nil {
		m := ix.users[in.user.uid]
		if m == nil {
			m = map[string]time.Time{}
			ix.users[in.user.uid] = m
		}
		m[r.Name] = in.user.notBefore
		return e
	}
	m := ix.subjects[in.key]
	if m == nil {
		m = map[string]struct{}{}
		ix.subjects[in.key] = m
	}
	m[r.Name] = struct{}{}
	return e
}

func (ix *Index) removeLocked(name string) {
	in, ok := ix.byName[name]
	if !ok {
		return
	}
	delete(ix.byName, name)
	if in.user != nil {
		if m := ix.users[in.user.uid]; m != nil {
			delete(m, name)
			if len(m) == 0 {
				delete(ix.users, in.user.uid)
			}
		}
		return
	}
	if m := ix.subjects[in.key]; m != nil {
		delete(m, name)
		if len(m) == 0 {
			delete(ix.subjects, in.key)
		}
	}
}

func (ix *Index) notify(e Entry) {
	ix.hooksMu.Lock()
	hooks := slices.Clone(ix.hooks)
	ix.hooksMu.Unlock()
	for _, fn := range hooks {
		fn(e)
	}
}
