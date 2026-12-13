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

package iam

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
	"matrspace.com/matrspace/internal/controllers"
)

// IdentityGCControllerName 是身份状态回收器在登记表里的名字，也用于日志。
const IdentityGCControllerName = "iam-identitygc"

const (
	// IdentityGCInterval 是回收的间隔（MCP 规格 10.4；授权码回收间隔的初值，RFC 0001 §8.2）。已用与过期的
	// 授权码至多多留一个间隔，“同时存活的授权码约为每秒登录数 ×（60 秒 + 回收间隔）”按它算（§8.1）。
	IdentityGCInterval = 10 * time.Second

	// gcQPS、gcBurst 是回收删除用的客户端限速。控制器共用的客户端是 controller-runtime 的默认 20/30：设计
	// 负载每秒 20 次登录时，授权码与 PKCE 重用记录每秒各到期约 20 个，共用的限速跟不上，授权码就会越积
	// 越多，提早碰到“配额之前的限流线”（§8.1），登录随之失败。删除很便宜，apiserver 另有 APF 保护自己。
	gcQPS   = 100
	gcBurst = 200

	// heartbeatReadyCheck 是心跳就绪检查的名字（/readyz/revocation-heartbeat）。
	heartbeatReadyCheck = "revocation-heartbeat"
)

// RevocationRetentionGrace 是撤销条目在 spec.expiresAt（被撤销凭据的自然到期）之后还要留着的时长，与
// revocation.RetentionGrace 相同（验证方对 exp 的宽限 1 分钟加节点间的时钟偏差 1 分钟；测试钉住两者相等，
// 这里不引用那个包，免得 controller-manager 链入网关的代码）。
//
// 回收在 controller-manager 的时钟上判断到期，凭据却在网关的时钟上、按 exp 加验证方的宽限判断：时钟快
// 几秒就提前删掉条目的话，登出的会话在网关认它过期之前失去撤销条目，被盗的 cookie 又能用到自然到期；
// 一次性标记被提前删掉，凭据还能重放一次。授权码、PKCE 重用记录与授权记录不加：它们被提前删掉只会让
// 对应的请求失败（找不到状态即拒绝），方向是关闭。
const RevocationRetentionGrace = 2 * time.Minute

// 回收只删不建（心跳除外）：四类身份状态的 list、watch 与 delete，加上心跳对象的 create 与 patch。都只在
// matr-identity 里用到（缓存只含这一个命名空间，心跳也只写那里）。
//
// 与 MCP 规格 14.4 的出入：规格给 controller-manager 的是 matr-identity 里的 Role，下面两行标记生成的却是
// 集群范围的规则（matr:controller-manager 这个 ClusterRole）。原因是生成链只认 ClusterRole：Makefile 把
// config/rbac/controller-manager/role.yaml 从第一个 rules: 起整段抄进 chart，带 namespace= 的标记会在
// role.yaml 里多出一份 Role 文档、把 chart 抄坏。先去掉标记则 controller-manager 写不了心跳，就绪检查
// revocation-heartbeat 失败，整个组件不就绪。多出来的只是别的命名空间里这四类对象的权限（那里不该有这些
// 对象，网关与索引也只认 matr-identity 里的）；matr-identity 里该有的删除权限本来就要给。收窄是后续：
// chart 集成项在 controller-manager-rbac.yaml 加 matr-identity 的 Role 与 RoleBinding（或让 make generate
// 支持 namespace= 标记），之后把这两行改成 namespace=matr-identity 或删掉。
//
// +kubebuilder:rbac:groups=iam.matrspace.com,resources=oauthauthorizationcodes;oauthpkcechallenges;oauthgrants,verbs=list;watch;delete
// +kubebuilder:rbac:groups=iam.matrspace.com,resources=revocations,verbs=list;watch;delete;create;patch

func init() {
	controllers.Register(IdentityGCControllerName, setupIdentityGC)
}

// setupIdentityGC 注册回收器与撤销列表的心跳（MCP 规格 10.3、10.4）。两者都只在选主的持有者上运行。
//
// 回收器用自己的缓存与客户端：缓存只含 matr-identity、去掉 managedFields 与授权码的 spec.request（每条至多
// 16 KiB，回收用不到），不让 Manager 的共用缓存在全部命名空间里存这四类对象；客户端见 gcQPS。
func setupIdentityGC(mgr ctrl.Manager, _ controllers.Options) error {
	cfg := rest.CopyConfig(mgr.GetConfig())
	cfg.QPS, cfg.Burst = gcQPS, gcBurst
	c, err := client.New(cfg, client.Options{Scheme: mgr.GetScheme(), Mapper: mgr.GetRESTMapper()})
	if err != nil {
		return fmt.Errorf("identity gc client: %w", err)
	}
	cc, err := cache.New(cfg, cache.Options{
		Scheme:            mgr.GetScheme(),
		Mapper:            mgr.GetRESTMapper(),
		DefaultNamespaces: map[string]cache.Config{iamv1alpha1.IdentityNamespace: {}},
		DefaultTransform:  cache.TransformStripManagedFields(),
		ByObject: map[client.Object]cache.ByObject{
			&iamv1alpha1.OAuthAuthorizationCode{}: {Transform: stripAuthorizationCodeRequest},
		},
	})
	if err != nil {
		return fmt.Errorf("identity gc cache: %w", err)
	}
	gc := &IdentityGC{Reader: cc, Deleter: c, Log: mgr.GetLogger().WithName(IdentityGCControllerName)}
	if err := gc.registerInformers(context.Background(), cc); err != nil {
		return err
	}
	gc.synced = cc.WaitForCacheSync
	hb := &heartbeat.Writer{Client: mgr.GetClient(), Log: mgr.GetLogger().WithName("revocation-heartbeat")}
	// 缓存没有 NeedLeaderElection，按 controller-runtime 的规则与回收器、心跳一样只在持有者上启动。
	if err := mgr.Add(cc); err != nil {
		return fmt.Errorf("add identity gc cache: %w", err)
	}
	if err := mgr.Add(gc); err != nil {
		return fmt.Errorf("add identity gc: %w", err)
	}
	if err := mgr.Add(hb); err != nil {
		return fmt.Errorf("add revocation heartbeat: %w", err)
	}
	return mgr.AddReadyzCheck(heartbeatReadyCheck, hb.ReadyCheck)
}

// stripAuthorizationCodeRequest 去掉授权码的 spec.request 与 managedFields：回收只看到期时间。
func stripAuthorizationCodeRequest(obj any) (any, error) {
	if code, ok := obj.(*iamv1alpha1.OAuthAuthorizationCode); ok {
		code.Spec.Request = ""
		code.ManagedFields = nil
	}
	return obj, nil
}

// IdentityGC 定期回收 matr-identity 里到期的身份状态（MCP 规格 10.4；RFC 0001 §8.1–§8.3）：
//
//   - 授权码：spec.expiresAt 已过，无论是否已用（已用的码留到到期，之后的重放才能按标签撤销族，H-6）；
//   - PKCE 重用记录：spec.expiresAt 已过；
//   - 授权记录（刷新令牌族的状态）：空闲到期或绝对到期已过；
//   - 撤销条目：spec.expiresAt 加 RevocationRetentionGrace 已过，心跳对象除外（它的 spec.expiresAt 创建五
//     分钟后就过了，靠注解跳动）。
//
// 只删不建。删除带 UID 与 resourceVersion 的前置条件：缓存里的对象可能已经被改过（授权记录轮换时顺延了
// 空闲到期），冲突就跳过，下一轮按新的内容再判。它满足 manager.Runnable 与 LeaderElectionRunnable。
type IdentityGC struct {
	// Reader 列出对象，通常是只含 matr-identity 的缓存。
	Reader client.Reader
	// Deleter 删除对象，直接写 apiserver。
	Deleter client.Writer
	// Namespace 是身份状态的命名空间；为空时取 matr-identity。
	Namespace string
	// Interval 是回收间隔；为 0 时取 IdentityGCInterval。
	Interval time.Duration
	// Now 供测试替换时钟。
	Now func() time.Time
	// Log 记录回收的结果与错误。
	Log logr.Logger
	// Registerer 是指标的注册处；为空时用 controller-runtime 的 metrics.Registry。
	Registerer prometheus.Registerer

	// synced 等缓存同步；为空时不等（Reader 不是缓存）。
	synced func(ctx context.Context) bool
}

// Swept 是一轮回收各类删掉的个数。
type Swept struct {
	AuthorizationCodes, PKCEChallenges, Grants, Revocations int
}

// 四类对象在指标标签里的名字（资源名，与 ResourceQuota 的 count/<资源> 一致）。
const (
	gcKindCodes       = "oauthauthorizationcodes"
	gcKindPKCE        = "oauthpkcechallenges"
	gcKindGrants      = "oauthgrants"
	gcKindRevocations = "revocations"
)

func (g *IdentityGC) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *IdentityGC) namespace() string {
	if g.Namespace != "" {
		return g.Namespace
	}
	return iamv1alpha1.IdentityNamespace
}

// registerInformers 在缓存启动之前登记四类对象的 informer，WaitForCacheSync 才会等它们。
func (g *IdentityGC) registerInformers(ctx context.Context, cc cache.Cache) error {
	for _, obj := range []client.Object{
		&iamv1alpha1.OAuthAuthorizationCode{}, &iamv1alpha1.OAuthPKCEChallenge{},
		&iamv1alpha1.OAuthGrant{}, &iamv1alpha1.Revocation{},
	} {
		if _, err := cc.GetInformer(ctx, obj); err != nil {
			return fmt.Errorf("identity gc informer for %T: %w", obj, err)
		}
	}
	return nil
}

// NeedLeaderElection 返回 true：只在选主的持有者上回收。
func (g *IdentityGC) NeedLeaderElection() bool { return true }

// Start 等缓存同步后每隔 Interval 回收一轮，直到 ctx 取消。一轮里的错误只记日志，下一轮重试。
func (g *IdentityGC) Start(ctx context.Context) error {
	if g.synced != nil && !g.synced(ctx) {
		if ctx.Err() != nil {
			return nil
		}
		return errors.New("identity gc: cache did not sync")
	}
	every := g.Interval
	if every <= 0 {
		every = IdentityGCInterval
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		swept, err := g.Sweep(ctx)
		if err != nil && ctx.Err() == nil {
			g.Log.Error(err, "identity state garbage collection incomplete; retrying next round")
		}
		if swept != (Swept{}) {
			g.Log.V(1).Info("identity state collected", "authorizationCodes", swept.AuthorizationCodes,
				"pkceChallenges", swept.PKCEChallenges, "grants", swept.Grants, "revocations", swept.Revocations)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Sweep 回收一轮，返回各类删掉的个数与遇到的错误（几类各自进行，一类出错不影响别的）。
func (g *IdentityGC) Sweep(ctx context.Context) (Swept, error) {
	now := g.now()
	inNS := client.InNamespace(g.namespace())
	var s Swept
	var errs []error

	var codes iamv1alpha1.OAuthAuthorizationCodeList
	if err := g.Reader.List(ctx, &codes, inNS); err != nil {
		errs = append(errs, fmt.Errorf("list authorization codes: %w", err))
	} else {
		for i := range codes.Items {
			if o := &codes.Items[i]; o.Spec.ExpiresAt.Time.Before(now) {
				s.AuthorizationCodes += g.delete(ctx, gcKindCodes, o, &errs)
			}
		}
	}

	var pkce iamv1alpha1.OAuthPKCEChallengeList
	if err := g.Reader.List(ctx, &pkce, inNS); err != nil {
		errs = append(errs, fmt.Errorf("list PKCE challenges: %w", err))
	} else {
		for i := range pkce.Items {
			if o := &pkce.Items[i]; o.Spec.ExpiresAt.Time.Before(now) {
				s.PKCEChallenges += g.delete(ctx, gcKindPKCE, o, &errs)
			}
		}
	}

	var grants iamv1alpha1.OAuthGrantList
	if err := g.Reader.List(ctx, &grants, inNS); err != nil {
		errs = append(errs, fmt.Errorf("list grants: %w", err))
	} else {
		for i := range grants.Items {
			o := &grants.Items[i]
			if o.Spec.IdleExpiresAt.Time.Before(now) || o.Spec.AbsoluteExpiresAt.Time.Before(now) {
				s.Grants += g.delete(ctx, gcKindGrants, o, &errs)
			}
		}
	}

	var revocations iamv1alpha1.RevocationList
	if err := g.Reader.List(ctx, &revocations, inNS); err != nil {
		errs = append(errs, fmt.Errorf("list revocations: %w", err))
	} else {
		for i := range revocations.Items {
			o := &revocations.Items[i]
			if o.Name != heartbeat.Name && o.Spec.ExpiresAt.Time.Add(RevocationRetentionGrace).Before(now) {
				s.Revocations += g.delete(ctx, gcKindRevocations, o, &errs)
			}
		}
	}
	return s, errors.Join(errs...)
}

// delete 带前置条件删除一个对象，删掉返回 1。对象已不在（别人删了）或已被改过（冲突）都不算错误，也不
// 计数：后者下一轮按新内容再判。
func (g *IdentityGC) delete(ctx context.Context, kind string, obj client.Object, errs *[]error) int {
	uid, rv := obj.GetUID(), obj.GetResourceVersion()
	err := g.Deleter.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &rv})
	switch {
	case err == nil:
		gcMetricsFor(g.Registerer).deleted.WithLabelValues(kind).Inc()
		return 1
	case apierrors.IsNotFound(err), apierrors.IsConflict(err):
		return 0
	}
	gcMetricsFor(g.Registerer).errors.WithLabelValues(kind).Inc()
	*errs = append(*errs, fmt.Errorf("delete %s %s/%s: %w", kind, obj.GetNamespace(), obj.GetName(), err))
	return 0
}

type gcMetrics struct {
	deleted *prometheus.CounterVec
	errors  *prometheus.CounterVec
}

var (
	gcMetricsMu    sync.Mutex
	gcMetricsCache = map[prometheus.Registerer]*gcMetrics{}
)

// gcMetricsFor 返回注册在 reg 上的回收指标（标签只有 kind，四个固定值）；reg 为空时用
// controller-runtime 的 metrics.Registry（Manager 的 /metrics）。
func gcMetricsFor(reg prometheus.Registerer) *gcMetrics {
	if reg == nil {
		reg = metrics.Registry
	}
	gcMetricsMu.Lock()
	defer gcMetricsMu.Unlock()
	if m, ok := gcMetricsCache[reg]; ok {
		return m
	}
	m := &gcMetrics{
		deleted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "matr_identity_gc_deleted_total",
			Help: "Total number of expired identity state objects (authorization codes, PKCE challenges, grants, revocations) deleted by the controller-manager.",
		}, []string{"kind"}),
		errors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "matr_identity_gc_errors_total",
			Help: "Total number of failed deletions of expired identity state objects.",
		}, []string{"kind"}),
	}
	for _, c := range []**prometheus.CounterVec{&m.deleted, &m.errors} {
		if err := reg.Register(*c); err != nil {
			// 同名同定义的指标已注册（例如测试里重复构造）：沿用已有的那个。
			var are prometheus.AlreadyRegisteredError
			if !errors.As(err, &are) {
				panic(err)
			}
			existing, ok := are.ExistingCollector.(*prometheus.CounterVec)
			if !ok {
				panic(err)
			}
			*c = existing
		}
	}
	gcMetricsCache[reg] = m
	return m
}
