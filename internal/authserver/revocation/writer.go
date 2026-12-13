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
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
)

const (
	// DefaultQuota 是撤销条目的配额（RFC 0001 §8.1 容量预算表、MCP 规格 6.6：10,000）。
	DefaultQuota = 10000
	// DefaultSoftLimit 是升级的软线：条目数达到它时，带了用户 UID 的单点撤销改写 User 条目（配额的 90%，
	// 与授权码、PKCE 重用记录“配额之前的限流线”取同一比例，RFC 0001 §8.1）。到了硬上限再升级已经来不及：
	// 配额满了，User 条目本身也是一个新对象，同样写不进。
	DefaultSoftLimit = DefaultQuota * 9 / 10
	// DefaultUserTTL 是升级与合并时 User 条目的到期：被撤销的凭据里最长的自然到期，即刷新令牌族的绝对
	// 到期 30 天（MCP 规格 9.5）；浏览器会话 12 小时、访问令牌 10 分钟都在它之内。
	DefaultUserTTL = 30 * 24 * time.Hour
	// compactBatch 是一次合并最多删的条目数：合并在撤销请求里同步做，不能无限拖长请求；没删完的随下一次
	// 升级继续。
	compactBatch = 200

	// MaxVerifierLeeway 是查撤销列表的验证方对凭据 exp 至多容忍的宽限（访问令牌、重新认证凭据等；
	// internal/assertion/jws 的 ClockSkew 是 10 秒）。超过它的宽限会让撤销条目先于凭据被回收。
	MaxVerifierLeeway = time.Minute
	// MaxClockSkew 是容忍的节点间时钟偏差：网关各副本、controller-manager 与 hub apiserver 的时钟。
	MaxClockSkew = time.Minute
	// RetentionGrace 是撤销条目在 spec.expiresAt（被撤销凭据的自然到期）之后还要留着的时长：取验证方的宽限
	// 加时钟偏差。spec.expiresAt 本身仍是凭据的自然到期（CRD 字段的含义），宽限由两处各自加上：
	//   - 回收控制器在 controller-manager 的时钟上删条目，要 spec.expiresAt 加它也过了才删
	//     （internal/controllers/iam 的 RevocationRetentionGrace，测试钉住两者相等；controller-manager 不引用
	//     本包，免得链入网关的代码）；
	//   - 写入方在网关的时钟上，凭据的 exp 加它也过了才不写（任何验证方都不会再接受它）。
	//
	// 凭据却在别的节点的时钟上、按 exp（加验证方的宽限）判断是否过期，几处时钟不必一致。没有这段余量，
	// controller-manager 的时钟快几秒，登出的会话在网关认它过期之前就失去撤销条目，被盗的 cookie 又能用到
	// 自然到期；一次性标记被提前删掉，凭据还能重放一次。回收按 spec.expiresAt 统一加宽限，不写入方的条目
	// （例如本地管理员经 matrctl 写的）也一样受保护。
	RetentionGrace = MaxVerifierLeeway + MaxClockSkew
	// fullRetry 是条目数用不上时“列表已满”的退避：这么久之后重新放行签发，下一次写不进时再置上。条目数
	// 用得上时按它判断（见 Full），不用退避。
	fullRetry = time.Minute
	// userEntryAttempts 是写 User 条目最多试几个名字（同一秒的名字已被不覆盖这次撤销的条目占了时，顺延到
	// 下一秒）。
	userEntryAttempts = 3
)

var (
	// ErrListFull 表示撤销列表写不进了：配额已满且无法升级（没有用户 UID，或 User 条目也写不进）。
	// 写入方此时拒绝新的令牌签发（RFC 0001 §8.3 到达上限的兜底；v0.3.0 不自动轮换 session、oidc 密钥，
	// MCP 规格 10.1）。
	ErrListFull = errors.New("revocation list is full")
	// ErrAlreadyUsed 表示一次性凭据已被使用过（MarkUsed 撞上已有的标记）：重放，调用方拒绝。
	ErrAlreadyUsed = errors.New("one-time credential has already been used")
	// ErrExpired 表示一次性凭据已过期（MarkUsed 不为它写标记），调用方拒绝。
	ErrExpired = errors.New("one-time credential has expired")
)

// Entry 的写入形式见 Request。

// Request 是一次撤销。
type Request struct {
	// Type 是条目类型。
	Type iamv1alpha1.RevocationType
	// Subject 是会话 ID、用户 UID（User）、族 ID 或 jti；至多 253 个字符（CRD）。
	Subject string
	// UserUID 是凭据所属用户的 UID。Session、Grant、Token 条目带上它时，对象打上用户标签，接近上限时可以
	// 升级为该用户的 User 条目并合并；User 条目的 UID 就是 Subject，不用另给。
	UserUID string
	// NotBefore 只用于 User，必填：早于它签发的凭据一律无效。写入时向上取整到整秒（决定 K-104）。
	NotBefore time.Time
	// ExpiresAt 是被撤销对象的自然到期，写成条目的 spec.expiresAt（向上取整到整秒）；控制器在它加
	// RetentionGrace 之后回收。加上 RetentionGrace 也已经过了的不写（任何验证方都不会再接受被撤销的凭据）。
	ExpiresAt time.Time
	// Reason 是原因，见 iamv1alpha1.RevocationReason*；至多 64 个字符。
	Reason string
}

// Writer 写撤销条目，实现 authserver.RevocationWriter。只在网关里用：撤销条目只有网关自己的身份能
// 新建（RFC 0001 §9.1、§14）。
type Writer struct {
	// Client 直接写 apiserver：撤销与一次性标记都不经缓存（RFC 0001 §8.3）。升级时也用它读同名的 User
	// 条目、列该用户的条目来合并。
	Client client.Client
	// Namespace 是身份状态的命名空间；为空时取 matr-identity。
	Namespace string
	// Count 返回当前的条目数（通常是 Index.Len）。为空时只在撞上配额时升级，“列表已满”也只能按退避重试
	// （见 Full）；接线时应当给。
	Count func() int
	// SoftLimit 是升级的软线；为 0 时取 DefaultSoftLimit。
	SoftLimit int
	// UserTTL 是升级时 User 条目的到期时长；为 0 时取 DefaultUserTTL。
	UserTTL time.Duration
	// Now 供测试替换时钟。
	Now func() time.Time
	// Log 记录升级、合并与“列表已满”。
	Log logr.Logger
	// Registerer 是指标的注册处；为空时用 controller-runtime 的 metrics.Registry。
	Registerer prometheus.Registerer

	// fullMu 保护“列表已满”的状态：full 是否已满；fullGen 每次写不进加一，Full 据此判断它看到的状态
	// 有没有被更新的失败覆盖；fullSince 是最近一次写不进的时刻；fullCount 是那时 Count 的值。
	fullMu    sync.Mutex
	full      bool
	fullGen   uint64
	fullSince time.Time
	fullCount int
}

var _ authserver.RevocationWriter = (*Writer)(nil)

func (w *Writer) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Writer) namespace() string {
	if w.Namespace != "" {
		return w.Namespace
	}
	return iamv1alpha1.IdentityNamespace
}

func (w *Writer) softLimit() int {
	if w.SoftLimit > 0 {
		return w.SoftLimit
	}
	return DefaultSoftLimit
}

func (w *Writer) userTTL() time.Duration {
	if w.UserTTL > 0 {
		return w.UserTTL
	}
	return DefaultUserTTL
}

// Revoke 实现 authserver.RevocationWriter：不知道用户 UID 的写法（User 条目除外，它的 subject 就是 UID）。
// 能给出 UID 的调用方用 RevokeRequest，接近上限时才能升级。
func (w *Writer) Revoke(ctx context.Context, kind authserver.RevocationKind, subject string, notBefore, expiresAt time.Time, reason string) error {
	return w.RevokeRequest(ctx, Request{
		Type: iamv1alpha1.RevocationType(kind), Subject: subject,
		NotBefore: notBefore, ExpiresAt: expiresAt, Reason: reason,
	})
}

// RevokeRequest 写一条撤销。单点条目的同一主体已撤销（AlreadyExists）按成功处理；User 条目撞上同名的
// 已有条目时见 writeUser。条目数达到软线、或撞上配额时，带了 UserUID 的单点撤销改写该用户的 User 条目
// （撤得比要求的多，但立即生效），再合并该用户已被它覆盖的条目；写不进时返回包着 ErrListFull 的错误。
func (w *Writer) RevokeRequest(ctx context.Context, req Request) error {
	if err := validate(req); err != nil {
		return err
	}
	now := w.now()
	if !ceilSecond(req.ExpiresAt).Add(RetentionGrace).After(now) {
		// 被撤销的凭据早已自然到期，连同验证方的宽限与时钟偏差也过了，任何验证方都会因 exp 拒绝它；不占配额。
		return nil
	}
	single := req.Type != iamv1alpha1.RevocationUser
	escalatable := single && req.UserUID != "" && req.Reason != iamv1alpha1.RevocationReasonOneTimeUsed
	if escalatable && w.Count != nil && w.Count() >= w.softLimit() {
		return w.escalate(ctx, req, "soft limit reached")
	}
	var err error
	if single {
		err = w.create(ctx, w.object(req))
	} else {
		_, err = w.writeUser(ctx, req, req.ExpiresAt)
	}
	switch {
	case err == nil:
		w.clearFull()
		return nil
	case quotaExceeded(err) && escalatable:
		return w.escalate(ctx, req, "quota exceeded")
	case quotaExceeded(err):
		w.markFull()
		w.Log.Error(err, "revocation list is full and the revocation cannot be escalated; refusing new token issuance",
			"type", req.Type, "reason", req.Reason)
		return fmt.Errorf("%w: %w", ErrListFull, err)
	}
	return err
}

// MarkUsed 标记一次性凭据已使用（RFC 0001 §6.10、§8.3）：以 id 的哈希为名直接创建 Token 条目，不经缓存，
// 创建成功才算第一次使用。已存在返回 ErrAlreadyUsed（重放）；已过期返回 ErrExpired（不占配额；这里不加
// 宽限：调用方本来就该拒绝过期的凭据）；配额满返回包着 ErrListFull 的错误——标记写不进时凭据不能放行，
// 不升级（升级成 User 条目会把这次请求本身也撤掉）。标记与别的条目一样在 spec.expiresAt 加 RetentionGrace
// 之后才被回收，别的副本在宽限内仍接受这枚凭据时标记还在。
func (w *Writer) MarkUsed(ctx context.Context, id string, expiresAt time.Time) error {
	req := Request{Type: iamv1alpha1.RevocationToken, Subject: id, ExpiresAt: expiresAt, Reason: iamv1alpha1.RevocationReasonOneTimeUsed}
	if err := validate(req); err != nil {
		return err
	}
	if !expiresAt.After(w.now()) {
		// 凭据已过期：验证时本来就该拒绝，这里也不放行。
		return ErrExpired
	}
	err := w.Client.Create(ctx, w.object(req))
	switch {
	case err == nil:
		w.clearFull()
		return nil
	case apierrors.IsAlreadyExists(err):
		return ErrAlreadyUsed
	case quotaExceeded(err):
		w.markFull()
		w.Log.Error(err, "revocation list is full; one-time credential rejected")
		return fmt.Errorf("%w: %w", ErrListFull, err)
	}
	return fmt.Errorf("mark one-time credential used: %w", err)
}

// Full 报告撤销列表是否已满：最近一次写入因配额失败且无法升级，而之后既没有写入成功，也还看不出列表
// 腾出了地方。
//
// 这个状态会自己恢复，不必等一次无关的撤销写成功（安静的系统里可能很久都没有，签发就一直被拒）：
//   - 有 Count、且写不进时它给出了条目数时，条目数比那时少了至少 1%（至少一条）即恢复：回收控制器删掉了
//     到期的条目，配额里有了空位。留 1% 的回差，免得每删一条就在“满”与“不满”之间来回跳；
//   - 没有 Count，或写不进时它给的是 0（索引还没同步）时，最近一次写不进之后过了 fullRetry 即恢复，由
//     下一次写入重新探测。
//
// 恢复之后若列表其实仍满（例如运维把配额改小了），下一次写不进时再置上。
func (w *Writer) Full() bool {
	w.fullMu.Lock()
	full, gen, since, at := w.full, w.fullGen, w.fullSince, w.fullCount
	w.fullMu.Unlock()
	if !full {
		return false
	}
	var room bool
	n := -1
	if w.Count != nil && at > 0 {
		// 在锁外调 Count：它要拿索引的锁。
		n = w.Count()
		room = n <= at-fullHysteresis(at)
	} else {
		room = !w.now().Before(since.Add(fullRetry))
	}
	if !room {
		return true
	}
	w.fullMu.Lock()
	defer w.fullMu.Unlock()
	if w.full && w.fullGen == gen {
		// 期间没有新的写不进（否则以新的那次为准）。
		w.setFullLocked(false)
		w.Log.Info("revocation list has room again; new tokens are issued again", "count", n, "countWhenFull", at)
	}
	return w.full
}

// IssuanceAllowed 在撤销列表已满时返回包着 ErrListFull 的错误：令牌端点据此拒绝签发新的令牌
// （`temporarily_unavailable`），否则新签的令牌将来撤销不了（RFC 0001 §8.3 兜底的方向是失效而不是放行）。
// 列表腾出地方后自动恢复，见 Full。
func (w *Writer) IssuanceAllowed() error {
	if w.Full() {
		return fmt.Errorf("%w: new tokens are not issued until revocations can be written again", ErrListFull)
	}
	return nil
}

// fullHysteresis 是“列表已满”恢复所需的回差：写不进时条目数的 1%，至少一条。
func fullHysteresis(n int) int { return max(1, n/100) }

// markFull 记一次写不进：置上“列表已满”，记下时刻与当时的条目数（没有 Count 时记 0）。
func (w *Writer) markFull() {
	n := 0
	if w.Count != nil {
		n = w.Count()
	}
	now := w.now()
	w.fullMu.Lock()
	defer w.fullMu.Unlock()
	w.fullGen++
	w.fullSince, w.fullCount = now, n
	w.setFullLocked(true)
}

// clearFull 在一次写入成功后清除“列表已满”。
func (w *Writer) clearFull() {
	w.fullMu.Lock()
	defer w.fullMu.Unlock()
	w.setFullLocked(false)
}

// setFullLocked 改状态并同步指标；调用方持有 fullMu（指标与状态一起改，不会被并发的另一次改动交错）。
func (w *Writer) setFullLocked(v bool) {
	if w.full == v {
		return
	}
	w.full = v
	g := writerMetricsFor(w.Registerer).full
	if v {
		g.Set(1)
	} else {
		g.Set(0)
	}
}

// escalate 把一次单点撤销改写成该用户的 User 条目：notBefore 取现在（向上取整到整秒），到期取 UserTTL
// 与 req 的到期中较晚的一个；同名条目已存在时见 writeUser（只要到期不早于 req 的就沿用）。成功后合并该
// 用户已被实际起作用的那条 User 条目覆盖的条目。
func (w *Writer) escalate(ctx context.Context, req Request, why string) error {
	now := w.now()
	user, err := w.writeUser(ctx, Request{
		Type: iamv1alpha1.RevocationUser, Subject: req.UserUID,
		NotBefore: now, ExpiresAt: maxTime(now.Add(w.userTTL()), req.ExpiresAt), Reason: req.Reason,
	}, req.ExpiresAt)
	if err != nil {
		if quotaExceeded(err) {
			w.markFull()
			w.Log.Error(err, "revocation list is full; the User revocation cannot be written either, refusing new token issuance",
				"type", req.Type, "reason", req.Reason)
			return fmt.Errorf("%w: %w", ErrListFull, err)
		}
		return fmt.Errorf("escalate %s revocation to a User revocation: %w", req.Type, err)
	}
	w.clearFull()
	writerMetricsFor(w.Registerer).escalations.Inc()
	w.Log.Info("revocation escalated to a User revocation", "why", why, "type", req.Type, "reason", req.Reason,
		"userHash", iamv1alpha1.OAuthLabelValue(req.UserUID), "name", user.Name)
	w.compact(ctx, req.UserUID, user)
	return nil
}

// writeUser 写 User 条目 user，返回实际起作用的那个对象；need 是它至少要撤到的时刻（被撤销凭据里最晚的
// 自然到期）。
//
// 名字由用户与 notBefore 的整秒算出，同一秒里该用户已有一条 User 条目（例如管理员刚强制下线，同时又有
// 一次升级）时 Create 撞上 AlreadyExists。这时读出已有的那条：notBefore 不早于要写的、到期不早于 need，
// 就用它；否则（到期更短、读不到或不是预期的内容）改用下一秒的名字再写——notBefore 晚一秒，多撤这一秒
// 里签发的凭据，仍然覆盖要撤的。不能把已有的那条当成功：它比 need 先到期，到期后要撤的凭据就又有效了。
// 配额满的错误原样返回（quotaExceeded 认得）。
func (w *Writer) writeUser(ctx context.Context, user Request, need time.Time) (*iamv1alpha1.Revocation, error) {
	need = ceilSecond(need)
	var taken []string
	for range userEntryAttempts {
		obj := w.object(user)
		err := w.Client.Create(ctx, obj)
		switch {
		case err == nil:
			return obj, nil
		case quotaExceeded(err):
			return nil, err
		case !apierrors.IsAlreadyExists(err):
			return nil, fmt.Errorf("create revocation %s: %w", obj.Name, err)
		}
		var existing iamv1alpha1.Revocation
		if err := w.Client.Get(ctx, client.ObjectKeyFromObject(obj), &existing); err == nil &&
			existing.Spec.Type == iamv1alpha1.RevocationUser && existing.Spec.Subject == user.Subject &&
			existing.Spec.NotBefore != nil && !existing.Spec.NotBefore.Time.Before(obj.Spec.NotBefore.Time) &&
			!existing.Spec.ExpiresAt.Time.Before(need) {
			return &existing, nil
		}
		taken = append(taken, obj.Name)
		user.NotBefore = obj.Spec.NotBefore.Time.Add(time.Second)
	}
	return nil, fmt.Errorf("User revocation names %v are taken by entries that do not cover this revocation", taken)
}

// compact 删除该用户已被 User 条目 user 覆盖的条目（单点的 Session、Grant、Token，以及更早、更短的
// User 条目），见 coveredBy。一次性标记不删：删了等于允许重放，而一次性凭据不一定按 User 条目核对。
// 只尽力而为，失败只记日志（不合并只是多占配额，不会少撤）。
func (w *Writer) compact(ctx context.Context, uid string, user *iamv1alpha1.Revocation) {
	var list iamv1alpha1.RevocationList
	if err := w.Client.List(ctx, &list, client.InNamespace(w.namespace()),
		client.MatchingLabels{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue(uid)}); err != nil {
		w.Log.Error(err, "list revocations to compact", "userHash", iamv1alpha1.OAuthLabelValue(uid))
		return
	}
	deleted, kept := 0, 0
	for i := range list.Items {
		r := &list.Items[i]
		if r.Name == heartbeat.Name || r.Name == user.Name || r.Spec.Reason == iamv1alpha1.RevocationReasonOneTimeUsed {
			continue
		}
		if !coveredBy(r, user) {
			kept++
			continue
		}
		if deleted == compactBatch {
			w.Log.Info("revocation compaction left entries for a later escalation", "userHash", iamv1alpha1.OAuthLabelValue(uid))
			break
		}
		uidPre, rv := r.UID, r.ResourceVersion
		err := w.Client.Delete(ctx, r, client.Preconditions{UID: &uidPre, ResourceVersion: &rv})
		if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			w.Log.Error(err, "delete revocation while compacting", "name", r.Name)
			continue
		}
		deleted++
	}
	if deleted > 0 {
		writerMetricsFor(w.Registerer).compacted.Add(float64(deleted))
	}
	if kept > 0 {
		w.Log.V(1).Info("revocation compaction kept entries the User revocation does not cover",
			"userHash", iamv1alpha1.OAuthLabelValue(uid), "kept", kept)
	}
}

// coveredBy 判断条目 r 撤掉的凭据是否在 r 的整个有效期里都被 User 条目 u 撤掉，从而可以删 r。两条都要：
//
//   - u 不比 r 先到期：否则 u 到期之后、r 本该还在的那段时间里，r 撤的凭据又有效了（例如同一秒里管理员写
//     的 12 小时的 User 条目，覆盖不了 30 天的刷新令牌族）；
//   - r 撤的凭据都签发于 u 的 notBefore 之前。单点条目不记凭据的签发时刻，但凭据一定签发于它被撤销、即 r
//     被创建之前；creationTimestamp 只存到秒（向下截断），所以要 creationTimestamp + 1 秒 ≤ notBefore。
//     creationTimestamp 是 hub apiserver 的时钟，notBefore 是网关的时钟，再留 MaxClockSkew。不满足的（例如
//     升级之后、合并列出之前才写的、撤的是 notBefore 之后签发的凭据的条目）不删，删了等于取消撤销。
//     creationTimestamp 为零（不该发生）时不删。更早的 User 条目直接比 notBefore。
func coveredBy(r, u *iamv1alpha1.Revocation) bool {
	if u.Spec.Type != iamv1alpha1.RevocationUser || u.Spec.NotBefore == nil || r.Spec.ExpiresAt.Time.After(u.Spec.ExpiresAt.Time) {
		return false
	}
	nb := u.Spec.NotBefore.Time
	switch r.Spec.Type {
	case iamv1alpha1.RevocationUser:
		return r.Spec.Subject == u.Spec.Subject && r.Spec.NotBefore != nil && !r.Spec.NotBefore.Time.After(nb)
	case iamv1alpha1.RevocationSession, iamv1alpha1.RevocationGrant, iamv1alpha1.RevocationToken:
		return !r.CreationTimestamp.IsZero() && !r.CreationTimestamp.Add(time.Second+MaxClockSkew).After(nb)
	}
	return false
}

// create 新建单点条目；AlreadyExists 按成功处理（同一主体重复撤销：名字由类型与主体算出，内容相同）。
func (w *Writer) create(ctx context.Context, obj *iamv1alpha1.Revocation) error {
	err := w.Client.Create(ctx, obj)
	if err == nil || apierrors.IsAlreadyExists(err) {
		return nil
	}
	if quotaExceeded(err) {
		return err
	}
	return fmt.Errorf("create revocation %s: %w", obj.Name, err)
}

// object 是 req 对应的对象：名字由内容算出，spec.expiresAt 是凭据的自然到期（向上取整到整秒），
// 带了用户 UID（User 条目的 subject）时打用户标签。
func (w *Writer) object(req Request) *iamv1alpha1.Revocation {
	obj := &iamv1alpha1.Revocation{
		ObjectMeta: metav1.ObjectMeta{Namespace: w.namespace()},
		Spec: iamv1alpha1.RevocationSpec{
			Type: req.Type, Subject: req.Subject,
			ExpiresAt: metav1.NewTime(ceilSecond(req.ExpiresAt)),
			Reason:    req.Reason,
		},
	}
	uid := req.UserUID
	if req.Type == iamv1alpha1.RevocationUser {
		nb := ceilSecond(req.NotBefore)
		obj.Name = iamv1alpha1.UserRevocationName(req.Subject, nb)
		obj.Spec.NotBefore = &metav1.Time{Time: nb}
		uid = req.Subject
	} else {
		obj.Name = iamv1alpha1.RevocationName(req.Type, req.Subject)
	}
	if uid != "" {
		obj.Labels = map[string]string{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue(uid)}
	}
	return obj
}

// validate 在写之前挡住 CRD 也会拒绝的输入，错误信息说清是哪一项。
func validate(req Request) error {
	switch req.Type {
	case iamv1alpha1.RevocationSession, iamv1alpha1.RevocationGrant, iamv1alpha1.RevocationToken:
		if !req.NotBefore.IsZero() {
			return fmt.Errorf("revocation: notBefore is only allowed for type User, got type %s", req.Type)
		}
	case iamv1alpha1.RevocationUser:
		if req.NotBefore.IsZero() {
			return errors.New("revocation: notBefore is required for type User")
		}
		if req.UserUID != "" && req.UserUID != req.Subject {
			return errors.New("revocation: the subject of a User revocation is the user UID")
		}
	default:
		return fmt.Errorf("revocation: unknown type %q", req.Type)
	}
	switch {
	case req.Subject == "":
		return errors.New("revocation: subject is required")
	case len(req.Subject) > 253:
		return fmt.Errorf("revocation: subject is %d bytes, at most 253", len(req.Subject))
	case len(req.Reason) > 64:
		return fmt.Errorf("revocation: reason is %d bytes, at most 64", len(req.Reason))
	case req.ExpiresAt.IsZero():
		return errors.New("revocation: expiresAt is required")
	}
	return nil
}

// quotaExceeded 判断是不是对象数配额满了（kube-apiserver 的 ResourceQuota 准入：403，消息里带
// “exceeded quota”）。配额状态未知（“status unknown for quota”，kube-controller-manager 的配额控制器没跑）
// 不算：那不是列表满了，升级也无济于事。
func quotaExceeded(err error) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota")
}

// ceilSecond 把时刻向上取整到整秒：metav1.Time 只存到秒，向下截断会让同一秒里早于撤销签发的凭据漏网
// （决定 K-104）。
func ceilSecond(t time.Time) time.Time {
	s := t.Truncate(time.Second)
	if s.Before(t) {
		s = s.Add(time.Second)
	}
	return s
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
