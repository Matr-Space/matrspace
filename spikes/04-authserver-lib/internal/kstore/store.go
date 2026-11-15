package kstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// 存储层的错误。适配层把它们映射成各自库要求的错误。
var (
	ErrNotFound = errors.New("kstore: not found")
	// ErrConflict 表示比较并交换失败：另一个请求（可能在别的副本上）先改了这个对象。
	ErrConflict = errors.New("kstore: conflict")
	// ErrQuota 表示 ResourceQuota 的对象数上限已满。
	ErrQuota = errors.New("kstore: object count quota exceeded")
)

// RefreshClass 是出示的刷新令牌按 RFC 0001 §8.2 判定表的分类。
type RefreshClass int

const (
	RefreshUnknown  RefreshClass = iota // 族存在，哪一代都不匹配：只拒绝，不删族
	RefreshCurrent                      // 当前一代：正常轮换
	RefreshGrace                        // 上一代，且距当前一代的轮换不到宽限期：只拒绝，不撤销
	RefreshReplayed                     // 更早的某一代：判为重放，删除整族
)

func (c RefreshClass) String() string {
	return [...]string{"unknown", "current", "grace", "replayed"}[c]
}

// Stats 记录写入次数，供负载测试核对写入量。
type Stats struct {
	Creates, Updates, Deletes, Gets, Lists atomic.Int64
}

// Store 是 CRD 落点。所有读都直读 apiserver（RFC 0001 §8.2 的读取路径），除非显式换成 Reader。
type Store struct {
	c      client.Client
	reader client.Reader
	NS     string
	// RefreshGrace 是判定表里“上一代”的宽限期，RFC 0001 §8.2 取 10 秒。
	RefreshGrace time.Duration
	Stats        *Stats
}

// NewScheme 返回带本包类型的 scheme。
func NewScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = AddToScheme(s)
	return s
}

// New 用给定的 rest 配置建一个不带缓存的客户端。每个副本各建一个，模拟各自独立的进程与连接。
func New(cfg *rest.Config, ns string) (*Store, error) {
	cfg = rest.CopyConfig(cfg)
	// client-go 默认 QPS 5、Burst 10，会把负载测试限流在客户端；网关实际部署要显式设置。
	cfg.QPS, cfg.Burst = 2000, 4000
	c, err := client.New(cfg, client.Options{Scheme: NewScheme()})
	if err != nil {
		return nil, err
	}
	return &Store{c: c, reader: c, NS: ns, RefreshGrace: 10 * time.Second, Stats: &Stats{}}, nil
}

// WithReader 返回一个把读改走给定 Reader 的副本（用于“读缓存会出错”的对照实验）。
func (s *Store) WithReader(r client.Reader) *Store {
	cp := *s
	cp.reader = r
	return &cp
}

// Client 返回底层客户端。
func (s *Store) Client() client.Client { return s.c }

// Hash 返回十六进制 SHA-256。
func Hash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

// RandomID 返回 n 字节随机数的十六进制串。
func RandomID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// CodeName 是授权码对象的名字。
func CodeName(codeHash string) string { return "c-" + codeHash }

// GrantName 是授权记录对象的名字。族 ID 就是它去掉前缀。
func GrantName(familyID string) string { return "g-" + familyID }

// LabelValue 把任意串压成合法的标签值。
func LabelValue(v string) string { return Hash(v)[:32] }

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	case apierrors.IsConflict(err), apierrors.IsAlreadyExists(err):
		return fmt.Errorf("%w: %v", ErrConflict, err)
	case apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota"):
		return fmt.Errorf("%w: %v", ErrQuota, err)
	default:
		return err
	}
}

// ---- 授权码 ----

// CreateCode 创建授权码对象。
func (s *Store) CreateCode(ctx context.Context, codeHash string, spec CodeSpec, labels map[string]string) error {
	obj := &OAuthAuthorizationCode{
		ObjectMeta: metav1.ObjectMeta{Name: CodeName(codeHash), Namespace: s.NS, Labels: labels},
		Spec:       spec,
	}
	s.Stats.Creates.Add(1)
	return mapErr(s.c.Create(ctx, obj))
}

// GetCode 读授权码对象。
func (s *Store) GetCode(ctx context.Context, codeHash string) (*OAuthAuthorizationCode, error) {
	obj := &OAuthAuthorizationCode{}
	s.Stats.Gets.Add(1)
	if err := s.reader.Get(ctx, client.ObjectKey{Namespace: s.NS, Name: CodeName(codeHash)}, obj); err != nil {
		return nil, mapErr(err)
	}
	return obj, nil
}

// MarkCodeUsed 以 obj 的 resourceVersion 为前置条件把授权码标为已用。
// 并发兑换同一个码时，etcd 保证只有一个更新成功；其余得到 ErrConflict。
func (s *Store) MarkCodeUsed(ctx context.Context, obj *OAuthAuthorizationCode) error {
	if obj.Spec.Used {
		return ErrConflict
	}
	cp := obj.DeepCopyObject().(*OAuthAuthorizationCode)
	now := metav1.NewTime(time.Now())
	cp.Spec.Used, cp.Spec.UsedAt = true, &now
	s.Stats.Updates.Add(1)
	if err := mapErr(s.c.Update(ctx, cp)); err != nil {
		return err
	}
	*obj = *cp
	return nil
}

// ---- 授权记录 ----

// NewGrant 构造一条授权记录（不写入）。
func (s *Store) NewGrant(familyID string, spec GrantSpec) *OAuthGrant {
	labels := map[string]string{
		LabelUser:   LabelValue(spec.Subject),
		LabelClient: LabelValue(spec.ClientID),
	}
	if spec.CodeHash != "" {
		labels[LabelCodeHash] = spec.CodeHash[:32]
	}
	return &OAuthGrant{
		ObjectMeta: metav1.ObjectMeta{Name: GrantName(familyID), Namespace: s.NS, Labels: labels},
		Spec:       spec,
	}
}

// CreateGrant 创建授权记录。
func (s *Store) CreateGrant(ctx context.Context, g *OAuthGrant) error {
	s.Stats.Creates.Add(1)
	return mapErr(s.c.Create(ctx, g))
}

// GetGrant 读授权记录。
func (s *Store) GetGrant(ctx context.Context, familyID string) (*OAuthGrant, error) {
	obj := &OAuthGrant{}
	s.Stats.Gets.Add(1)
	if err := s.reader.Get(ctx, client.ObjectKey{Namespace: s.NS, Name: GrantName(familyID)}, obj); err != nil {
		return nil, mapErr(err)
	}
	return obj, nil
}

// UpdateGrant 以 resourceVersion 为前置条件更新授权记录（比较并交换）。
func (s *Store) UpdateGrant(ctx context.Context, g *OAuthGrant) error {
	s.Stats.Updates.Add(1)
	return mapErr(s.c.Update(ctx, g))
}

// DeleteGrant 删除授权记录；不存在时不报错。
func (s *Store) DeleteGrant(ctx context.Context, familyID string) error {
	s.Stats.Deletes.Add(1)
	err := s.c.Delete(ctx, &OAuthGrant{ObjectMeta: metav1.ObjectMeta{Name: GrantName(familyID), Namespace: s.NS}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return mapErr(err)
}

// GrantsByCode 按授权码哈希的标签找授权记录（直读）。
func (s *Store) GrantsByCode(ctx context.Context, codeHash string) ([]OAuthGrant, error) {
	list := &OAuthGrantList{}
	s.Stats.Lists.Add(1)
	if err := s.c.List(ctx, list, client.InNamespace(s.NS), client.MatchingLabels{LabelCodeHash: codeHash[:32]}); err != nil {
		return nil, mapErr(err)
	}
	return list.Items, nil
}

// EnforcePerUserClient 执行“每个（用户, 客户端）至多 max 条”的软上限：超出时删最久未用的（RFC 0001 §8.1）。
func (s *Store) EnforcePerUserClient(ctx context.Context, subject, clientID string, max int) (int, error) {
	list := &OAuthGrantList{}
	s.Stats.Lists.Add(1)
	if err := s.c.List(ctx, list, client.InNamespace(s.NS), client.MatchingLabels{
		LabelUser: LabelValue(subject), LabelClient: LabelValue(clientID),
	}); err != nil {
		return 0, mapErr(err)
	}
	if len(list.Items) <= max {
		return 0, nil
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return lastUsed(&items[i]).Before(lastUsed(&items[j])) })
	n := 0
	for i := 0; i < len(items)-max; i++ {
		if err := s.DeleteGrant(ctx, strings.TrimPrefix(items[i].Name, "g-")); err == nil {
			n++
		}
	}
	return n, nil
}

func lastUsed(g *OAuthGrant) time.Time {
	if len(g.Spec.Generations) > 0 {
		return g.Spec.Generations[0].RotatedAt.Time
	}
	return g.CreationTimestamp.Time
}

// Classify 按 RFC 0001 §8.2 的判定表给出示的刷新令牌随机串分类。
func (s *Store) Classify(g *OAuthGrant, secretHash string, now time.Time) RefreshClass {
	gens := g.Spec.Generations
	for i, gen := range gens {
		if gen.Hash != secretHash {
			continue
		}
		switch {
		case i == 0:
			return RefreshCurrent
		case i == 1 && now.Sub(gens[0].RotatedAt.Time) < s.RefreshGrace:
			return RefreshGrace
		default:
			return RefreshReplayed
		}
	}
	return RefreshUnknown
}

// Rotate 在内存里把新的一代推到最前，保留 3 代，并顺延空闲到期。
func Rotate(g *OAuthGrant, newHash string, now time.Time, idle time.Duration) {
	gens := append([]Generation{{Hash: newHash, RotatedAt: metav1.NewTime(now)}}, g.Spec.Generations...)
	if len(gens) > 3 {
		gens = gens[:3]
	}
	g.Spec.Generations = gens
	g.Spec.Generation++
	idleExp := now.Add(idle)
	if idleExp.After(g.Spec.AbsoluteExpiresAt.Time) {
		idleExp = g.Spec.AbsoluteExpiresAt.Time
	}
	g.Spec.IdleExpiresAt = metav1.NewTime(idleExp)
}

// ---- 撤销列表 ----

// RevocationName 是撤销条目的对象名。
func RevocationName(typ, subject string) string {
	return "r-" + strings.ToLower(typ) + "-" + Hash(subject)[:40]
}

// Revoke 写一条撤销条目；已存在视为成功。
func (s *Store) Revoke(ctx context.Context, typ, subject string, exp time.Time, reason string) error {
	obj := &Revocation{
		ObjectMeta: metav1.ObjectMeta{Name: RevocationName(typ, subject), Namespace: s.NS},
		Spec:       RevocationSpec{Type: typ, Subject: subject, ExpiresAt: metav1.NewTime(exp), Reason: reason},
	}
	s.Stats.Creates.Add(1)
	err := s.c.Create(ctx, obj)
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return mapErr(err)
}

// IsRevoked 直读撤销条目是否存在。生产实现用 informer 的内存索引（RFC 0001 §8.3），原型直读以免引入缓存变量。
func (s *Store) IsRevoked(ctx context.Context, typ, subject string) (bool, error) {
	obj := &Revocation{}
	s.Stats.Gets.Add(1)
	err := s.reader.Get(ctx, client.ObjectKey{Namespace: s.NS, Name: RevocationName(typ, subject)}, obj)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// RevokeGrant 撤销一条授权：先写 Grant 撤销条目（保留到它签发的访问令牌全部过期），再删授权记录。
// 先写条目再删记录：与正在创建这条记录的请求交错时，晚到的创建在 CreateGrantChecked 里看到条目后自行删除。
func (s *Store) RevokeGrant(ctx context.Context, familyID string, reason string) error {
	if err := s.Revoke(ctx, "Grant", familyID, time.Now().Add(15*time.Minute), reason); err != nil {
		return err
	}
	return s.DeleteGrant(ctx, familyID)
}

// CreateGrantChecked 创建授权记录，之后核对是否已有针对它的 Grant 撤销条目；有则删掉刚建的记录。
// 这时请求照常返回：签出的访问令牌带 gid，已被撤销条目作废；刷新令牌的族已删除。效果等同“签发后立即撤销”，
// 与撤销晚于签发到达时一致。返回值 revoked 表示发生了这种情况。
func (s *Store) CreateGrantChecked(ctx context.Context, g *OAuthGrant) (revoked bool, err error) {
	if err := s.CreateGrant(ctx, g); err != nil {
		return false, err
	}
	familyID := strings.TrimPrefix(g.Name, "g-")
	revoked, err = s.IsRevoked(ctx, "Grant", familyID)
	if err != nil {
		return false, err
	}
	if revoked {
		_ = s.DeleteGrant(ctx, familyID)
	}
	return revoked, nil
}

// ---- TTL 回收 ----

// GC 删除到期的授权码、授权记录与撤销条目，返回各删了多少。生产实现是控制器，原型按调用执行一次。
func (s *Store) GC(ctx context.Context, now time.Time) (codes, grants, revs int, err error) {
	cl := &OAuthAuthorizationCodeList{}
	if err = s.c.List(ctx, cl, client.InNamespace(s.NS)); err != nil {
		return
	}
	for i := range cl.Items {
		if cl.Items[i].Spec.ExpiresAt.Time.Before(now) {
			if e := s.c.Delete(ctx, &cl.Items[i]); e == nil {
				codes++
			}
		}
	}
	gl := &OAuthGrantList{}
	if err = s.c.List(ctx, gl, client.InNamespace(s.NS)); err != nil {
		return
	}
	for i := range gl.Items {
		sp := gl.Items[i].Spec
		if sp.IdleExpiresAt.Time.Before(now) || sp.AbsoluteExpiresAt.Time.Before(now) {
			if e := s.c.Delete(ctx, &gl.Items[i]); e == nil {
				grants++
			}
		}
	}
	rl := &RevocationList{}
	if err = s.c.List(ctx, rl, client.InNamespace(s.NS)); err != nil {
		return
	}
	for i := range rl.Items {
		if rl.Items[i].Spec.ExpiresAt.Time.Before(now) {
			if e := s.c.Delete(ctx, &rl.Items[i]); e == nil {
				revs++
			}
		}
	}
	return
}
