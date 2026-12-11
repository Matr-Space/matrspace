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
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/agent/endpoint"
	"matrspace.com/matrspace/internal/agent/impersonation"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/gateway/hubproxy"
	"matrspace.com/matrspace/internal/tokens"
	"matrspace.com/matrspace/internal/tunnel"
	localtunnel "matrspace.com/matrspace/internal/tunnel/local"
)

// agentLocalWiring 是单集群模式下网关进程里的 agent（RFC 0002 §13.1）：等 hub 的平台 Cluster 有了集群
// ID，起 agent 的 impersonation 代理，接到本地隧道 h.tunnel 上，集群代理经它访问 hub 自己。
//
// v0.3.0 计划 P2.4 在这里改用新的 impersonation.Proxy（升级用的 HTTP/1.1 上游、mcp 通道、JWKS 公钥集、
// 组过滤），并让 hub 也跑状态上报与 impersonation 探测。
func (h *hubDeps) agentLocalWiring() wiring {
	return wiring{
		name:  "agent-local",
		cache: []cacheSpec{{obj: &clusterv1alpha1.Cluster{}}},
		run:   []func(context.Context) error{h.serveLocalAgent},
	}
}

// serveLocalAgent 等集群控制器给 hub 的平台 Cluster 分配好集群 ID，再在进程内起 agent 端点并接到本地
// 隧道（RFC 0002 §13.1）。
func (h *hubDeps) serveLocalAgent(ctx context.Context) error {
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
	// 单集群模式的公钥集直接取自进程内的密钥环，与签发方是同一个 assertion 环（RFC 0001 §7.3：网关
	// 直接读 Secret）；签发方即本网关的对外入口地址。
	keys, err := jws.NewStaticKeys(h.keyring.Assertion.PublicKeys())
	if err != nil {
		return fmt.Errorf("assertion keys: %w", err)
	}
	cid := assertion.ClusterID(hubCluster.Spec.ClusterID)
	proxy := &impersonation.Proxy{
		ClusterID: cid,
		IsHub:     true,
		Verifier:  &jws.Verifier{Keys: keys, Issuer: h.gw.ExternalURL},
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
