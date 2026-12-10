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
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/agent/endpoint"
	"matrspace.com/matrspace/internal/agent/impersonation"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/gateway/clusterproxy"
	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/gateway/hubproxy"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/scheme"
	"matrspace.com/matrspace/internal/tokens"
	"matrspace.com/matrspace/internal/tunnel"
	localtunnel "matrspace.com/matrspace/internal/tunnel/local"
	matrversion "matrspace.com/matrspace/internal/version"
)

// singleClusterOptions 是单集群模式的参数（RFC 0002 §13.1）：hub 自己注册为 Hub 类型的平台 Cluster，
// agent 的 impersonation 代理跑在网关进程里，经本地隧道接到集群代理。
type singleClusterOptions struct {
	hubClusterName     string
	platformNamespace  string
	agentNamespace     string
	hubImpersonator    string
	memberImpersonator string
}

func (o *singleClusterOptions) bindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.hubClusterName, "hub-cluster-name", clusterv1alpha1.HubClusterName,
		"hub 自身的平台 Cluster 的名字（单集群模式，RFC 0002 §13.3）")
	fs.StringVar(&o.platformNamespace, "platform-namespace", "matr-platform", "内核所在的命名空间，hub 侧 impersonator 在这里")
	fs.StringVar(&o.agentNamespace, "agent-namespace", "matr-system", "成员角色的身份所在的命名空间（RFC 0002 §13.2）")
	fs.StringVar(&o.hubImpersonator, "hub-impersonator", "matr-hub-impersonator-console", "hub 侧 console 通道 impersonator 的 ServiceAccount")
	fs.StringVar(&o.memberImpersonator, "member-impersonator", "matr-impersonator-console", "成员侧 console 通道 impersonator 的 ServiceAccount")
}

type hubRuntime struct {
	opts   singleClusterOptions
	cfg    *rest.Config
	log    logr.Logger
	direct client.Client
	cache  cache.Cache
	cs     kubernetes.Interface
	tokens *tokens.Source

	synced  atomic.Bool
	keyring *authserver.Keyring
	local   *authserver.Local
	tunnel  lazyDialer
}

func newHubRuntime(cfg *rest.Config, opts singleClusterOptions, log logr.Logger) (*hubRuntime, error) {
	s, err := scheme.New()
	if err != nil {
		return nil, err
	}
	direct, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		return nil, fmt.Errorf("hub client: %w", err)
	}
	c, err := cache.New(cfg, cache.Options{
		Scheme: s,
		ByObject: map[client.Object]cache.ByObject{
			// 口令哈希只缓存 matr-identity 里的 Secret（网关只在这个命名空间有 Secret 的读权限）。
			&corev1.Secret{}: {Namespaces: map[string]cache.Config{iamv1alpha1.IdentityNamespace: {}}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("hub cache: %w", err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &hubRuntime{
		opts: opts, cfg: cfg, log: log, direct: direct, cache: c, cs: cs,
		// 令牌不带绑定对象：kube-apiserver 只允许把令牌绑定到以同一个 ServiceAccount 运行、且在同一命名空间
		// 的 Pod 上（TokenRequest 返回 “cannot bind token for serviceaccount ... to pod running with different
		// serviceaccount name”），而 impersonator 的令牌由网关 Pod 代取。RFC 0001 §9.1 “一律带绑定对象（发起
		// 请求的 Pod）”的做法因此不成立，v0.3.0-alpha.1 只用最短有效期 600 秒（决定 R-5，跟进项交 A 线）。
		tokens: &tokens.Source{Client: cs},
	}, nil
}

func (h *hubRuntime) ready(_ *http.Request) error {
	if !h.synced.Load() {
		return errors.New("caches not synced or keys not loaded")
	}
	return nil
}

// init 等缓存同步、读取（或首次生成）密钥。都完成之前不开业务端口。
func (h *hubRuntime) init(ctx context.Context) error {
	for _, obj := range []client.Object{&iamv1alpha1.User{}, &iamv1alpha1.GlobalRoleBinding{}, &clusterv1alpha1.Cluster{}, &corev1.Secret{}} {
		if _, err := h.cache.GetInformer(ctx, obj); err != nil {
			return fmt.Errorf("informer for %T: %w", obj, err)
		}
	}
	if !h.cache.WaitForCacheSync(ctx) {
		return errors.New("cache did not sync")
	}
	var err error
	for {
		h.keyring, err = authserver.LoadOrCreateKeyring(ctx, h.direct)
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
	h.log.Info("gateway initialized", "sessionKey", h.keyring.SessionKeyID, "assertionKey", h.keyring.AssertionKeyID)
	return nil
}

func (h *hubRuntime) handlers(gw gateway.Options, consoleHandler http.Handler) gateway.Handlers {
	codec, err := authserver.NewSessionCodec(h.keyring.SessionKeyID, h.keyring.SessionKey)
	if err != nil {
		panic(err)
	}
	allowed := filters.OriginMatcher(gw.AllowedOrigins())
	h.local = &authserver.Local{
		Directory:     &authserver.Directory{Reader: h.cache},
		Codec:         codec,
		Version:       matrversion.Get().GitVersion,
		OriginAllowed: allowed,
		Log:           h.log.WithName("authserver"),
	}
	hubProxy, err := hubproxy.New(hubproxy.Options{
		HubConfig:    h.cfg,
		Tokens:       h.tokens,
		Impersonator: tokens.Identity{Namespace: h.opts.platformNamespace, Name: h.opts.hubImpersonator},
		Log:          h.log.WithName("hubproxy"),
	})
	if err != nil {
		panic(err)
	}
	clusters := clusterproxy.New(clusterproxy.Options{
		Clusters: h.cache,
		Assertions: &authserver.ClusterAssertions{
			Issuer: gw.ExternalURL,
			Signer: &jws.Issuer{KeyID: h.keyring.AssertionKeyID, Key: h.keyring.AssertionKey},
		},
		Dialer: &h.tunnel,
		Log:    h.log.WithName("clusterproxy"),
	})
	authed := func(next http.Handler) http.Handler {
		withRenewal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.local.RenewSession(w, r)
			next.ServeHTTP(w, r)
		})
		return filters.WithCSRF(
			identity.WithAuthentication(filters.TrackIdentity(withRenewal), h.local.Authenticator(), assertion.ChannelConsole),
			allowed)
	}
	return gateway.Handlers{
		APIs:       authed(hubProxy),
		Clusters:   authed(clusters),
		AuthServer: h.local.Handler(),
		Console:    consoleHandler,
	}
}

func (h *hubRuntime) chain(router http.Handler) http.Handler {
	audit := h.log.WithName("audit")
	return filters.WithRequestID(filters.WithRecovery(filters.WithAudit(filters.RejectIdentityHeaders(router), audit), h.log))
}

// serveLocalAgent 等集群控制器给 hub 的平台 Cluster 分配好集群 ID，再在进程内起 agent 端点并接到本地
// 隧道（RFC 0002 §13.1）。
func (h *hubRuntime) serveLocalAgent(ctx context.Context) error {
	var hubCluster clusterv1alpha1.Cluster
	for {
		err := h.cache.Get(ctx, client.ObjectKey{Name: h.opts.hubClusterName}, &hubCluster)
		if err == nil && hubCluster.Spec.ClusterID != "" {
			break
		}
		h.log.V(1).Info("waiting for the hub cluster to be registered", "cluster", h.opts.hubClusterName)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
	if hubCluster.Spec.Type != clusterv1alpha1.ClusterTypeHub {
		return fmt.Errorf("cluster %q is %s, not Hub", hubCluster.Name, hubCluster.Spec.Type)
	}
	apiURL, err := url.Parse(h.cfg.Host)
	if err != nil {
		return err
	}
	if apiURL.Scheme == "" {
		apiURL.Scheme = "https"
	}
	base, err := hubproxy.AnonymousTransport(h.cfg)
	if err != nil {
		return err
	}
	pub, ok := h.keyring.AssertionKey.Public().(ed25519.PublicKey)
	if !ok {
		return errors.New("assertion key is not ed25519")
	}
	cid := assertion.ClusterID(hubCluster.Spec.ClusterID)
	proxy := &impersonation.Proxy{
		ClusterID: cid,
		IsHub:     true,
		Verifier:  &jws.Verifier{Keys: jws.StaticKeys{h.keyring.AssertionKeyID: pub}},
		APIServer: apiURL,
		Transports: map[assertion.Channel]http.RoundTripper{
			assertion.ChannelConsole: h.tokens.Transport(base,
				tokens.Identity{Namespace: h.opts.agentNamespace, Name: h.opts.memberImpersonator}),
		},
		Log: h.log.WithName("agent"),
	}
	t := localtunnel.New(cid)
	h.tunnel.set(cid, t)
	h.log.Info("single-cluster mode: local agent endpoint is serving", "cluster", hubCluster.Name, "clusterID", cid)
	return t.Serve(ctx, endpoint.New(proxy.Handler(), nil))
}

// lazyDialer 在本地隧道就绪之前对一切拨号返回 ErrNoSession。
type lazyDialer struct {
	mu sync.RWMutex
	id assertion.ClusterID
	t  *localtunnel.Tunnel
}

func (l *lazyDialer) set(id assertion.ClusterID, t *localtunnel.Tunnel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.id, l.t = id, t
}

func (l *lazyDialer) Dial(ctx context.Context, id assertion.ClusterID) (net.Conn, error) {
	l.mu.RLock()
	t := l.t
	l.mu.RUnlock()
	if t == nil {
		return nil, fmt.Errorf("%w: %s", tunnel.ErrNoSession, id)
	}
	return t.Dial(ctx, id)
}
