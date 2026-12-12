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
	"sync/atomic"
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
	// ExpiresAt 是被撤销对象的自然到期；条目到期由控制器回收。已经过了的不写（被撤销的凭据本来就失效了）。
	ExpiresAt time.Time
	// Reason 是原因，见 iamv1alpha1.RevocationReason*；至多 64 个字符。
	Reason string
}

// Writer 写撤销条目，实现 authserver.RevocationWriter。只在网关里用：撤销条目只有网关自己的身份能
// 新建（RFC 0001 §9.1、§14）。
type Writer struct {
	// Client 直接写 apiserver：撤销与一次性标记都不经缓存（RFC 0001 §8.3）。
	Client client.Client
	// Namespace 是身份状态的命名空间；为空时取 matr-identity。
	Namespace string
	// Count 返回当前的条目数（通常是 Index.Len）；为空时只在撞上配额时升级。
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

	full atomic.Bool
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

// RevokeRequest 写一条撤销。同一主体已撤销（AlreadyExists）按成功处理。条目数达到软线、或撞上配额时，
// 带了 UserUID 的单点撤销改写该用户的 User 条目（撤得比要求的多，但立即生效），再合并该用户的单点条目；
// 写不进时返回包着 ErrListFull 的错误。
func (w *Writer) RevokeRequest(ctx context.Context, req Request) error {
	if err := validate(req); err != nil {
		return err
	}
	now := w.now()
	if !req.ExpiresAt.After(now) {
		// 被撤销的凭据已经自然到期，验证时本来就会因 exp 被拒；不占配额。
		return nil
	}
	single := req.Type != iamv1alpha1.RevocationUser
	escalatable := single && req.UserUID != "" && req.Reason != iamv1alpha1.RevocationReasonOneTimeUsed
	if escalatable && w.Count != nil && w.Count() >= w.softLimit() {
		return w.escalate(ctx, req, "soft limit reached")
	}
	err := w.create(ctx, w.object(req))
	switch {
	case err == nil:
		w.setFull(false)
		return nil
	case quotaExceeded(err) && escalatable:
		return w.escalate(ctx, req, "quota exceeded")
	case quotaExceeded(err):
		w.setFull(true)
		w.Log.Error(err, "revocation list is full and the revocation cannot be escalated; refusing new token issuance",
			"type", req.Type, "reason", req.Reason)
		return fmt.Errorf("%w: %w", ErrListFull, err)
	}
	return err
}

// MarkUsed 标记一次性凭据已使用（RFC 0001 §6.10、§8.3）：以 id 的哈希为名直接创建 Token 条目，不经缓存，
// 创建成功才算第一次使用。已存在返回 ErrAlreadyUsed（重放）；已过期返回 ErrExpired（不占配额）；配额满
// 返回包着 ErrListFull 的错误——标记写不进时凭据不能放行，不升级（升级成 User 条目会把这次请求本身也撤掉）。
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
		w.setFull(false)
		return nil
	case apierrors.IsAlreadyExists(err):
		return ErrAlreadyUsed
	case quotaExceeded(err):
		w.setFull(true)
		w.Log.Error(err, "revocation list is full; one-time credential rejected")
		return fmt.Errorf("%w: %w", ErrListFull, err)
	}
	return fmt.Errorf("mark one-time credential used: %w", err)
}

// Full 报告撤销列表是否已满（最近一次写入因配额失败且无法升级）。之后任何一次写入成功即清除。
func (w *Writer) Full() bool { return w.full.Load() }

// IssuanceAllowed 在撤销列表已满时返回包着 ErrListFull 的错误：令牌端点据此拒绝签发新的令牌
// （`temporarily_unavailable`），否则新签的令牌将来撤销不了（RFC 0001 §8.3 兜底的方向是失效而不是放行）。
func (w *Writer) IssuanceAllowed() error {
	if w.full.Load() {
		return fmt.Errorf("%w: new tokens are not issued until revocations can be written again", ErrListFull)
	}
	return nil
}

func (w *Writer) setFull(v bool) {
	if w.full.Swap(v) != v {
		g := writerMetricsFor(w.Registerer).full
		if v {
			g.Set(1)
		} else {
			g.Set(0)
		}
	}
}

// escalate 把一次单点撤销改写成该用户的 User 条目（notBefore = 现在，到期 UserTTL），成功后合并该用户的
// 单点条目。
func (w *Writer) escalate(ctx context.Context, req Request, why string) error {
	now := w.now()
	user := Request{
		Type: iamv1alpha1.RevocationUser, Subject: req.UserUID,
		NotBefore: now, ExpiresAt: maxTime(now.Add(w.userTTL()), req.ExpiresAt), Reason: req.Reason,
	}
	err := w.create(ctx, w.object(user))
	if err != nil {
		if quotaExceeded(err) {
			w.setFull(true)
			w.Log.Error(err, "revocation list is full; the User revocation cannot be written either, refusing new token issuance",
				"type", req.Type, "reason", req.Reason)
			return fmt.Errorf("%w: %w", ErrListFull, err)
		}
		return fmt.Errorf("escalate %s revocation to a User revocation: %w", req.Type, err)
	}
	w.setFull(false)
	writerMetricsFor(w.Registerer).escalations.Inc()
	w.Log.Info("revocation escalated to a User revocation", "why", why, "type", req.Type, "reason", req.Reason,
		"userHash", iamv1alpha1.OAuthLabelValue(req.UserUID))
	w.compact(ctx, req.UserUID)
	return nil
}

// compact 删除该用户的单点条目（Session、Grant、Token），刚写的 User 条目已经覆盖了它们：它们撤的凭据都
// 签发于各自被撤销之前，早于 User 条目的 notBefore。一次性标记不删：删了等于允许重放，而一次性凭据不一定
// 按 User 条目核对。只尽力而为，失败只记日志（不合并只是多占配额，不会少撤）。
func (w *Writer) compact(ctx context.Context, uid string) {
	var list iamv1alpha1.RevocationList
	if err := w.Client.List(ctx, &list, client.InNamespace(w.namespace()),
		client.MatchingLabels{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue(uid)}); err != nil {
		w.Log.Error(err, "list revocations to compact", "userHash", iamv1alpha1.OAuthLabelValue(uid))
		return
	}
	deleted := 0
	for i := range list.Items {
		r := &list.Items[i]
		if r.Name == heartbeat.Name || r.Spec.Type == iamv1alpha1.RevocationUser ||
			r.Spec.Reason == iamv1alpha1.RevocationReasonOneTimeUsed {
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
}

// create 新建对象；AlreadyExists 按成功处理（同一主体重复撤销，或同一秒里重复的 User 撤销）。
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
