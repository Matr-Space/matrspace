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

package adapter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/containers/kubernetes-mcp-server/pkg/config"
	"github.com/containers/kubernetes-mcp-server/pkg/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/tunnel"
)

// ErrNoIdentity 表示上下文里没有已认证的 mcp 通道身份。上游 Manager.Derived 在没有令牌时回落到
// kubeconfig 自身凭据（require_oauth 默认 false），本 Provider 一律拒绝。
var ErrNoIdentity = errors.New("matr-mcp: no authenticated mcp identity in request context")

// ErrCallMismatch 表示上游要取客户端的目标集群与适配层看到的调用不一致。
var ErrCallMismatch = errors.New("matr-mcp: target cluster differs from the call the adapter checked")

// Target 是一个可供 MCP 工具选择的目标集群。
type Target struct {
	// Name 是工具参数 cluster 的取值。
	Name string
	// ClusterID 是平台分配的不可变集群 ID，断言受众取它。
	ClusterID assertion.ClusterID

	// Hub 非空时走 hub 路径：以 mcp impersonator 自己的凭据访问 hub 的 kube-apiserver，
	// 被模拟的身份经 Impersonate-* 头注入。不得含 Impersonate 配置。
	Hub *rest.Config

	// Dialer 非空时走成员路径：经隧道拨到该集群的 agent 端点 /k8s，每个下游请求带一枚断言。
	Dialer tunnel.Dialer
	// Signer 签发成员路径的断言。
	Signer *Signer

	memberTransport *http.Transport
}

// Stats 是 Provider 的计数，供测试核对。
type Stats struct {
	Derived      atomic.Int64
	NoIdentity   atomic.Int64
	CallMismatch atomic.Int64
}

// Provider 实现上游 pkg/kubernetes.Provider。身份只取自 identity.From(ctx)。
type Provider struct {
	targets       map[string]*Target
	names         []string
	defaultTarget string
	cfg           atomic.Pointer[config.Config]
	clientCmd     clientcmd.ClientConfig
	Gate          GateStats
	Stats         Stats

	// UnsafeNoWriteGate 去掉 writeGate，只供对照实验（观察上游确认规则自己的行为），不得用于别处。
	UnsafeNoWriteGate bool
}

var _ kubernetes.Provider = (*Provider)(nil)

// NewProvider 建一个 Provider。第一个目标是默认目标。
func NewProvider(cfg *config.Config, targets ...*Target) (*Provider, error) {
	if len(targets) == 0 {
		return nil, errors.New("no targets")
	}
	p := &Provider{targets: map[string]*Target{}, defaultTarget: targets[0].Name}
	for _, t := range targets {
		if (t.Hub == nil) == (t.Dialer == nil) {
			return nil, fmt.Errorf("target %s: exactly one of Hub or Dialer must be set", t.Name)
		}
		if t.Hub != nil && (t.Hub.Impersonate.UserName != "" || len(t.Hub.Impersonate.Groups) > 0) {
			return nil, fmt.Errorf("target %s: base config must not impersonate", t.Name)
		}
		if t.Dialer != nil {
			if t.Signer == nil {
				return nil, fmt.Errorf("target %s: member path needs a Signer", t.Name)
			}
			d, id := t.Dialer, t.ClusterID
			// 一个目标共用一个 Transport：client-go 对 rest.Config.Dial 每次新建 DialHolder，
			// 按请求建客户端时会让 TLS 缓存不断增长，所以成员路径直接给 Transport。
			t.memberTransport = &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return d.Dial(ctx, id)
				},
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     30 * time.Second,
			}
		}
		p.targets[t.Name] = t
		p.names = append(p.names, t.Name)
	}
	p.cfg.Store(cfg)
	// NamespaceOrDefault 读 kubeconfig 的命名空间；这里只给一个占位上下文，命名空间取 default。
	p.clientCmd = clientcmd.NewDefaultClientConfig(clientcmdapi.Config{
		Clusters:       map[string]*clientcmdapi.Cluster{"spike": {Server: "https://unused.invalid"}},
		Contexts:       map[string]*clientcmdapi.Context{"spike": {Cluster: "spike", Namespace: "default"}},
		CurrentContext: "spike",
	}, nil)
	return p, nil
}

// IsMultiTarget 实现 api.TargetProvider。
func (p *Provider) IsMultiTarget() bool { return len(p.names) > 1 }

// GetTargets 实现 api.TargetProvider。需要已认证的身份；原型不按用户裁剪。
func (p *Provider) GetTargets(ctx context.Context) ([]string, error) {
	if _, ok := identity.From(ctx); !ok {
		return nil, ErrNoIdentity
	}
	return slices.Clone(p.names), nil
}

// GetDefaultTarget 实现 api.TargetProvider。
func (p *Provider) GetDefaultTarget() string { return p.defaultTarget }

// GetTargetParameterName 实现 api.TargetProvider。
func (p *Provider) GetTargetParameterName() string { return "cluster" }

// GetDerivedKubernetes 是三问 ① 的落点：上游在每次 tools/call 时以该调用的 ctx 调用它。
func (p *Provider) GetDerivedKubernetes(ctx context.Context, target string) (*kubernetes.Kubernetes, error) {
	id, ok := identity.From(ctx)
	if !ok || id.Channel() != assertion.ChannelMCP || id.Name() == "" {
		p.Stats.NoIdentity.Add(1)
		return nil, ErrNoIdentity
	}
	if target == "" {
		target = p.defaultTarget
	}
	t, ok := p.targets[target]
	if !ok {
		return nil, fmt.Errorf("%w: %s", kubernetes.ErrUnknownTarget, target)
	}
	tool := ""
	if ci, ok := callInfoFrom(ctx); ok {
		tool = ci.Tool
		// 适配层记下了它确认或放行的那次调用的目标集群；上游据它自己解析到的参数取客户端。两者必须
		// 一致。这是 Provider 唯一能核对“上游实际执行的调用”的地方：工具名与其余参数它看不到。
		if want := cmp.Or(ci.Target, p.defaultTarget); ci.Bound && want != target {
			p.Stats.CallMismatch.Add(1)
			return nil, fmt.Errorf("%w: adapter saw %q, upstream asked for %q", ErrCallMismatch, want, target)
		}
	}
	var rc *rest.Config
	if t.Hub != nil {
		rc = rest.CopyConfig(t.Hub)
		rc.Impersonate = rest.ImpersonationConfig{
			UserName: id.Name(),
			UID:      id.UID(),
			Groups:   id.Groups(),
			Extra:    extraFor(id, tool, "hub"),
		}
	} else {
		rc = &rest.Config{
			// 隧道内层 TLS（RFC 0002 §9.5）不在本项范围内，原型在隧道上直接走 HTTP。
			Host:      "http://" + string(t.ClusterID) + ".tunnel.invalid/k8s",
			Transport: t.memberTransport,
			Timeout:   30 * time.Second,
		}
		base := assertion.Claims{
			Version:    assertion.Version,
			Issuer:     t.Signer.Issuer,
			Audience:   assertion.Audience(t.ClusterID),
			Subject:    id.Name(),
			UID:        id.UID(),
			Groups:     id.Groups(),
			Channel:    id.Channel(),
			Credential: id.Credential(),
			Scope:      first(id.Extra()[ExtraScope]),
			MCP:        &assertion.MCPClaims{Client: first(id.Extra()[ExtraMCPClient]), Tool: tool},
			RequestID:  "r-" + nonce(),
		}
		signer := t.Signer
		rc.Wrap(func(rt http.RoundTripper) http.RoundTripper {
			return &assertionRoundTripper{next: rt, signer: signer, base: base}
		})
	}
	// writeGate 在断言之后注册，位于它的外层，所以先于签发断言执行。上游 NewKubernetes 随后
	// 追加的访问控制等包装又在 writeGate 的外层；client-go 的 impersonation 包装在最外层。
	if !p.UnsafeNoWriteGate {
		stats := &p.Gate
		prefix, err := hostPathPrefix(rc.Host)
		if err != nil {
			return nil, err
		}
		rc.Wrap(func(rt http.RoundTripper) http.RoundTripper {
			return &writeGate{next: rt, stats: stats, prefix: prefix}
		})
	}
	k, err := kubernetes.NewKubernetes(ctx, p.cfg.Load(), p.clientCmd, rc)
	if err != nil {
		return nil, err
	}
	p.Stats.Derived.Add(1)
	return k, nil
}

// WatchTargets 实现上游接口。原型的目标是静态的。
func (p *Provider) WatchTargets(context.Context, kubernetes.McpReloader) {}

// ReloadConfig 实现上游接口。
func (p *Provider) ReloadConfig(_ context.Context, cfg *config.Config) error {
	if cfg == nil {
		return errors.New("config cannot be nil")
	}
	p.cfg.Store(cfg)
	return nil
}

// PublishKubernetesConfig 实现上游接口。客户端按请求新建，不需要推给旧客户端。
func (p *Provider) PublishKubernetesConfig(cfg *config.Config) {
	if cfg != nil {
		p.cfg.Store(cfg)
	}
}

// Close 实现上游接口。
func (p *Provider) Close() {
	for _, t := range p.targets {
		if t.memberTransport != nil {
			t.memberTransport.CloseIdleConnections()
		}
	}
}

func extraFor(id *identity.Identity, tool, path string) map[string][]string {
	src := id.Extra()
	extra := map[string][]string{
		ExtraChannel:    {string(id.Channel())},
		ExtraCredential: {string(id.Credential())},
		ExtraPath:       {path},
	}
	for _, k := range []string{ExtraScope, ExtraMCPClient} {
		if v := src[k]; len(v) > 0 {
			extra[k] = slices.Clone(v)
		}
	}
	if tool != "" {
		extra[ExtraMCPTool] = []string{tool}
	}
	return extra
}

// hostPathPrefix 取 rest.Config.Host 的路径部分（成员路径为 /k8s），writeGate 按它去掉前缀后再解析。
func hostPathPrefix(host string) (string, error) {
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}
	u, err := url.Parse(host)
	if err != nil {
		return "", fmt.Errorf("parse host %q: %w", host, err)
	}
	return strings.TrimSuffix(u.Path, "/"), nil
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}
