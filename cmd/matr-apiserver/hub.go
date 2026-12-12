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

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/scheme"
	"matrspace.com/matrspace/internal/tokens"
)

// 本文件只放网关进程的共用部分：hubDeps、共用缓存与启动顺序。各子系统的接线各在一个 wire_*.go 里，
// 文件之间只经 hubDeps 交换东西；后续各项只改自己那一个 wire_*.go（v0.3.0 计划 K55）。

// singleClusterOptions 是 main.go 在 gateway.Options 之外交给 hubDeps 的参数：单集群模式的参数（RFC 0002
// §13.1：hub 自己注册为 Hub 类型的平台 Cluster，agent 的 impersonation 代理跑在网关进程里，经本地隧道
// 接到集群代理），外加各块接线自己的参数 wire。
type singleClusterOptions struct {
	hubClusterName     string
	platformNamespace  string
	agentNamespace     string
	hubImpersonator    string
	memberImpersonator string

	// wire 是各块接线自己的参数，随本类型一起绑定（见 wireOptions）。
	wire wireOptions
}

func (o *singleClusterOptions) bindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.hubClusterName, "hub-cluster-name", clusterv1alpha1.HubClusterName,
		"hub 自身的平台 Cluster 的名字（单集群模式，RFC 0002 §13.3）")
	fs.StringVar(&o.platformNamespace, "platform-namespace", "matr-platform", "内核所在的命名空间，hub 侧 impersonator 在这里")
	fs.StringVar(&o.agentNamespace, "agent-namespace", "matr-system", "成员角色的身份所在的命名空间（RFC 0002 §13.2）")
	fs.StringVar(&o.hubImpersonator, "hub-impersonator", "matr-hub-impersonator-console", "hub 侧 console 通道 impersonator 的 ServiceAccount")
	fs.StringVar(&o.memberImpersonator, "member-impersonator", "matr-impersonator-console", "成员侧 console 通道 impersonator 的 ServiceAccount")
	o.wire.bindFlags(fs)
}

// wireOptions 是各块接线自己的命令行参数，一块一个字段；字段的类型、bindFlags 与 validate 写在那块的
// wire_*.go 里。main.go 只绑定 singleClusterOptions，hubDeps.opts 原样带着它，所以接线要加参数时只改
// 自己的 wire_*.go，不改 main.go 与本文件（v0.3.0 计划 XK12：之后的各项都不改 hub.go）。
//
// 绑定在解析命令行之前，而 wiringList 在解析之后（newHubDeps 里）才调用，所以参数不能挂在 wiring 上。
// validate 在 newHubDeps 的开头调用：参数不对时网关不起来，不必等缓存同步。
//
// 只有接线自己用的参数放这里；几块共用、或属于监听与过滤器链的参数仍放 gateway.Options。
//
// 零值的约定：每块参数的零值必须能通过 validate，并且表示“关闭”——那块接线在零值下不缓存、不包过滤器、
// mount 不填任何东西、不起后台任务。hub_test.go 的 testSingleCluster 与 newTestHub 不绑定参数，wire
// 就是零值：TestHubOnEnvtest 经 newHubDeps（会调用 validate），TestHubWiresTheSameHandlers 挂上全部
// 接线，都用它；那两个测试不归接线的各项改，所以“零值 = 关闭”是各块参数的契约，不是默认值的巧合。
// 开关参数（X2.5 的可观测、X1-4b 的 --host-plane）本来就默认关闭，照此写不多花什么。命令行默认值
// 可以与零值不同（例如超时），但默认值同样要通过 validate：不带参数启动的网关必须起得来
// （TestWireOptionsZeroAndDefaults 核对两者）。
type wireOptions struct {
	observability observabilityOptions // wire_observability.go
	host          hostOptions          // wire_host.go
}

// wireFlagHook 是一块接线的参数。
type wireFlagHook interface {
	bindFlags(fs *flag.FlagSet)
	validate() error
}

// wireHookList 按字段顺序列出 o 里各块的参数（TestWireOptionsHooks 核对每个字段都在、顺序一致）。
// 写成变量是为了测试：换成假的钩子，才能核对 singleClusterOptions.bindFlags 与 newHubDeps 确实经过
// 这里；真实的两块暂时没有参数、validate 恒为 nil，调用点被删掉也看不出来，而之后加参数的 X2.5、
// X1-4b 改不了本文件。
var wireHookList = func(o *wireOptions) []wireFlagHook {
	return []wireFlagHook{&o.observability, &o.host}
}

func (o *wireOptions) hooks() []wireFlagHook { return wireHookList(o) }

func (o *wireOptions) bindFlags(fs *flag.FlagSet) {
	for _, hk := range o.hooks() {
		hk.bindFlags(fs)
	}
}

func (o *wireOptions) validate() error {
	var errs []error
	for _, hk := range o.hooks() {
		errs = append(errs, hk.validate())
	}
	return errors.Join(errs...)
}

// hubDeps 是各块接线共用的依赖。
type hubDeps struct {
	opts   singleClusterOptions
	gw     gateway.Options
	cfg    *rest.Config
	log    logr.Logger
	direct client.Client
	cache  cache.Cache
	cs     kubernetes.Interface
	tokens *tokens.Source

	// wirings 是各块接线，顺序见 wiringList。
	wirings []wiring
	// cached 是各块要预热的对象类型（去重后），init 等它们同步。
	cached []client.Object

	synced  atomic.Bool
	keyring *authserver.Keyring

	// 以下由排在前面的接线在 mount 时填上，供后面的接线使用。
	local  *authserver.Local               // wire_authn.go
	authed func(http.Handler) http.Handler // wire_authn.go：浏览器会话的认证链
	tunnel lazyDialer                      // wire_agent_local.go：本地隧道，就绪前拨号返回 ErrNoSession

	// 下面三个由 wire_machine.go 在它的 mount 里读、交给机器端点与 /registration/v1/（v0.3.0 计划 XK12、
	// XK13、XK37）。在 machineWiring() 构造时读不到：那时各块都还没有 mount。为空表示那一项没有开启。
	//
	// 反方向的依赖也走这三个字段，不另加字段（本文件在 X0.1 之后没有人改）：主机面要在吊销后 10 秒内
	// 经 P2.1 的 ConnTracker.CloseIdentity("host", id) 断开主机的连接（lifecycle §7.3），机器端点要
	// 主机面的认证器（XK13：一类身份一个 Authenticator）；而 host 排在 machine 之前 mount，machine 建的
	// 东西经 hubDeps 到不了 wire_host.go，http.Handler 本身也带不出认证器。约定：hostPlane 放的处理器
	// 另外实现 P2.1 定义的接口（例如 interface{ Authenticator() machine.Authenticator } 与
	// interface{ BindConns(*machine.ConnTracker) }），wire_machine.go 建好 ConnTracker 之后、构造
	// machine.Options 之前对 h.hostPlane 做类型断言，取出认证器、交出连接表；hostPlane 不为空却没有
	// 实现时 mount 报错、网关不起来，不能悄悄地不认证或不断连。P2.1 也可以直接把 machine.Options.Host
	// 定义成带这些方法的接口，断言照旧在 wire_machine.go 里。两种都只改 wire_machine.go 与
	// wire_host.go；接口的名字与方法由 P2.1 定，经 X0.0 记入计划 §12.2.4。metricsWrite、hostPools
	// 要反向的东西时照此办理。
	metricsWrite http.Handler // wire_observability.go：POST /agent/v1/metrics/write → machine.Options.MetricsWrite
	hostPlane    http.Handler // wire_host.go：/host/v1/... → machine.Options.Host
	// hostPools 是 XK12 之外加的（主机池令牌的处理器在 X1 的包里，要经这里才到得了 wire_machine.go）。
	// 计划 §12.2.4 还没有写谁填它、谁读它，见 wire_host.go 的注释。
	hostPools http.Handler // wire_host.go：/registration/v1/hostpools/... → registration.Handlers.HostPools
}

// wiring 是一块接线（一个 wire_*.go）。各部分都可以为空。
type wiring struct {
	// name 出现在错误信息里。
	name string
	// cache 是这块要网关缓存、并在开业务端口之前同步好的对象。
	cache []cacheSpec
	// mount 把这块的处理器填进 Handlers（各块只填自己的字段）；在缓存同步、密钥载入之后按顺序调用。
	mount func(hs *gateway.Handlers) error
	// wrap 包在路由外面、身份类请求头检查之内（RFC 0001 §4.2）。
	wrap func(next http.Handler) http.Handler
	// run 是随业务端口一起运行的后台任务：ctx 取消时返回；返回错误则网关退出。
	run []func(ctx context.Context) error
}

// cacheSpec 是一种要缓存的对象。by 为空时缓存全部命名空间；不为空时只缓存其中列出的命名空间
// （网关的 RBAC 只给到这些命名空间）。
type cacheSpec struct {
	obj client.Object
	by  *cache.ByObject
}

// wiringList 是网关的全部接线，顺序就是挂载顺序：认证在前，其余处理器都包在它给的认证链里；可观测与
// 主机面在机器端点之前，它们填的 hubDeps 字段由 wire_machine.go 在 mount 时取用（v0.3.0 计划 XK12）。
func (h *hubDeps) wiringList() []wiring {
	return []wiring{
		h.authnWiring(),         // wire_authn.go
		h.oauthWiring(),         // wire_oauth.go
		h.reauthWiring(),        // wire_reauth.go
		h.longConnWiring(),      // wire_longconn.go
		h.hubProxyWiring(),      // wire_hubproxy.go
		h.clusterProxyWiring(),  // wire_clusterproxy.go
		h.agentLocalWiring(),    // wire_agent_local.go
		h.observabilityWiring(), // wire_observability.go
		h.hostWiring(),          // wire_host.go
		h.machineWiring(),       // wire_machine.go
		h.mcpWiring(),           // wire_mcp.go
		h.queryWiring(),         // wire_query.go
	}
}

func newHubDeps(cfg *rest.Config, gw gateway.Options, opts singleClusterOptions, log logr.Logger) (*hubDeps, error) {
	if err := opts.wire.validate(); err != nil {
		return nil, fmt.Errorf("invalid flags: %w", err)
	}
	s, err := scheme.New()
	if err != nil {
		return nil, err
	}
	direct, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		return nil, fmt.Errorf("hub client: %w", err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	h := &hubDeps{
		opts: opts, gw: gw, cfg: cfg, log: log, direct: direct, cs: cs,
		// 令牌不带绑定对象：kube-apiserver 只允许把令牌绑定到以同一个 ServiceAccount 运行、且在同一命名空间
		// 的 Pod 上（TokenRequest 返回 “cannot bind token for serviceaccount ... to pod running with different
		// serviceaccount name”），而 impersonator 的令牌由网关 Pod 代取。RFC 0001 §9.1 “一律带绑定对象（发起
		// 请求的 Pod）”的做法因此不成立，v0.3.0-alpha.1 只用最短有效期 600 秒（决定 R-5，跟进项交 A 线）。
		tokens: &tokens.Source{Client: cs},
	}
	h.wirings = h.wiringList()
	byObject, cached, err := mergeCacheSpecs(h.wirings)
	if err != nil {
		return nil, err
	}
	c, err := cache.New(cfg, cache.Options{Scheme: s, ByObject: byObject})
	if err != nil {
		return nil, fmt.Errorf("hub cache: %w", err)
	}
	h.cache, h.cached = c, cached
	return h, nil
}

// mergeCacheSpecs 合并各块接线要缓存的对象。同一类对象可以由几块共同要：都不限命名空间时照旧缓存
// 全部；都只列命名空间时取并集，同一命名空间两块都要、且设置（选择器等）完全相同时算一项（例如按
// v0.3.0 计划，machine 的 P2.1 与 authn 的 P2.8 都要缓存 matr-platform 里的 ConfigMap matr-pki-public，
// 各写各的 wire_*.go 即可）。一块限、一块不限，同一命名空间的设置不同，或在命名空间之外带了设置
// （选择器、变换等），合并会悄悄放宽或改变别人的缓存范围，所以报错，由两块接线商定后写成一份。
func mergeCacheSpecs(ws []wiring) (map[client.Object]cache.ByObject, []client.Object, error) {
	first := map[reflect.Type]client.Object{}
	byObject := map[client.Object]cache.ByObject{}
	var objs []client.Object
	for _, w := range ws {
		for _, s := range w.cache {
			obj, seen := first[reflect.TypeOf(s.obj)]
			if !seen {
				first[reflect.TypeOf(s.obj)] = s.obj
				objs = append(objs, s.obj)
				if s.by != nil {
					b := *s.by
					b.Namespaces = maps.Clone(b.Namespaces) // 合并时就地改，不碰调用方的 map
					byObject[s.obj] = b
				}
				continue
			}
			cur, restricted := byObject[obj]
			switch {
			case s.by == nil && !restricted:
				// 两块都缓存全部命名空间。
			case s.by == nil || !restricted:
				return nil, nil, fmt.Errorf("wire %s: %T is cached both cluster-wide and per namespace", w.name, s.obj)
			default:
				merged, err := mergeNamespaces(cur, *s.by)
				if err != nil {
					return nil, nil, fmt.Errorf("wire %s: %T: %w", w.name, s.obj, err)
				}
				byObject[obj] = merged
			}
		}
	}
	return byObject, objs, nil
}

// mergeNamespaces 把 b 的命名空间并进 a（a 的 map 归调用方所有，就地改）。两边都有的命名空间，
// 设置必须完全相同（变换函数只有都为空才算相同）。
func mergeNamespaces(a, b cache.ByObject) (cache.ByObject, error) {
	if !onlyNamespaces(a) || !onlyNamespaces(b) {
		return cache.ByObject{}, errors.New("only namespace lists can be merged")
	}
	for ns, c := range b.Namespaces {
		if cur, dup := a.Namespaces[ns]; dup {
			if !reflect.DeepEqual(cur, c) {
				return cache.ByObject{}, fmt.Errorf("namespace %q is configured twice with different settings", ns)
			}
			continue
		}
		a.Namespaces[ns] = c
	}
	return a, nil
}

func onlyNamespaces(b cache.ByObject) bool {
	ns := b.Namespaces
	b.Namespaces = nil
	return len(ns) > 0 && reflect.ValueOf(b).IsZero()
}

func (h *hubDeps) ready(_ *http.Request) error {
	if !h.synced.Load() {
		return errors.New("caches not synced or keys not loaded")
	}
	return nil
}

// init 等缓存同步、读取（或首次生成）密钥。都完成之前不开业务端口。
func (h *hubDeps) init(ctx context.Context) error {
	for _, obj := range h.cached {
		if _, err := h.cache.GetInformer(ctx, obj); err != nil {
			return fmt.Errorf("informer for %T: %w", obj, err)
		}
	}
	if !h.cache.WaitForCacheSync(ctx) {
		return errors.New("cache did not sync")
	}
	var err error
	for {
		h.keyring, err = authserver.LoadOrCreateKeyring(ctx, h.direct, h.log.WithName("keys"))
		if err == nil {
			break
		}
		h.log.Error(err, "load signing keys; retrying")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	h.synced.Store(true)
	h.log.Info("gateway initialized", "keys", h.keyring.KeyIDs())
	return nil
}

// handlers 按 wiringList 的顺序让各块接线填 Handlers。console 是控制台的静态资源（可以为 nil）。
func (h *hubDeps) handlers(console http.Handler) (gateway.Handlers, error) {
	hs := gateway.Handlers{Console: console}
	for _, w := range h.wirings {
		if w.mount == nil {
			continue
		}
		if err := w.mount(&hs); err != nil {
			return gateway.Handlers{}, fmt.Errorf("wire %s: %w", w.name, err)
		}
	}
	return hs, nil
}

// chain 是路由外面的过滤器链（RFC 0001 §4.2 的子集）。各块接线的 wrap 按 wiringList 的顺序由外到内
// 包在路由外面。
func (h *hubDeps) chain(router http.Handler) http.Handler {
	for i := len(h.wirings) - 1; i >= 0; i-- {
		if wrap := h.wirings[i].wrap; wrap != nil {
			router = wrap(router)
		}
	}
	audit := h.log.WithName("audit")
	return filters.WithRequestID(filters.WithRecovery(filters.WithAudit(filters.RejectIdentityHeaders(router), audit), h.log))
}

// runners 是各块接线的后台任务，在业务端口建好之后启动。
func (h *hubDeps) runners() []func(ctx context.Context) error {
	var out []func(ctx context.Context) error
	for _, w := range h.wirings {
		out = append(out, w.run...)
	}
	return out
}
