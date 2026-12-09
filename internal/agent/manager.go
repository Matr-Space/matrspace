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

package agent

import (
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sync"
	"sync/atomic"

	"github.com/go-logr/logr"
	"k8s.io/client-go/rest"

	"matrspace.com/matrspace/internal/agent/endpoint"
	"matrspace.com/matrspace/internal/agent/impersonation"
	"matrspace.com/matrspace/internal/agent/pull"
	"matrspace.com/matrspace/internal/agent/query"
	"matrspace.com/matrspace/internal/agent/tenantsync"
	"matrspace.com/matrspace/internal/health"
	"matrspace.com/matrspace/internal/tunnel"
)

// Module 是 agent 的一个子模块。Manager 并发启动全部子模块；任何一个返回错误，Manager 取消其余
// 子模块并返回该错误。Start 应一直运行到 ctx 取消。
type Module interface {
	Name() string
	Start(ctx context.Context) error
}

// HTTPModule 是还在 agent 端点上提供一组路径的子模块：impersonation 代理（/k8s/...）与查询下推
// （/query/...），见 internal/agent/endpoint。
type HTTPModule interface {
	Module
	Handler() http.Handler
}

// Dependencies 是 Manager 的组成部分。为空的字段用空实现。
type Dependencies struct {
	// Impersonation 是 impersonation 代理，处理 agent 端点上的 /k8s/...；为 nil 时用 impersonation.Noop。
	Impersonation impersonation.Module
	// Query 是查询下推，处理 agent 端点上的 /query/...；为 nil 时用 query.Noop。
	Query query.Module
	// Modules 是其余子模块；为 nil 时用拉取与租户同步的空实现。
	Modules []Module
	// Connector 是隧道的 agent 一侧：Manager 把 agent 端点交给它。为 nil 时不建隧道。
	//
	// TODO(RFC 0002 §9.2 (a)、§9.3)：拨向 hub 的实现按决定 B-1 取 (a)，随实现补上（移进来之前先按决定 C-3
	// 把 Go 升到 1.27.3 以上）；单集群模式用 internal/tunnel/local（RFC 0002 §13.1）。
	Connector tunnel.Connector
	// RESTConfig 是访问本集群 apiserver 的配置：impersonation 代理转发、查询缓存、应用器都要用它。
	//
	// TODO(RFC 0002 §7.1)：各身份（matr-agent-cache、两个 impersonator、两个应用器等）经 TokenRequest
	// 取令牌、用互不相干的客户端配置，随各模块实现。
	RESTConfig *rest.Config
}

// DefaultModules 返回除 impersonation 与查询之外的子模块的空实现：拉取、租户同步。
func DefaultModules() []Module {
	return []Module{pull.Noop{}, tenantsync.Noop{}}
}

// 权限档位（RFC 0002 §7.2）：由成员集群管理员在安装 agent 时选定（charts/matr-agent 的 privilegeProfile）。
const (
	// PrivilegeProfileFull 是完整档，默认值。
	PrivilegeProfileFull = "Full"
	// PrivilegeProfileRestricted 是受限档，只对纳管集群提供。
	PrivilegeProfileRestricted = "Restricted"
)

// Options 是 matr-agent 的配置。
//
// 命令行参数与 charts/matr-agent 的 Deployment 约定一致：chart 传入的每个参数这里都要接受，
// 否则进程启动即退出。
type Options struct {
	// HealthAddr 是 /healthz 与 /readyz 的监听地址，默认 :8081；"0" 表示不监听。
	HealthAddr string
	// MetricsAddr 是 /metrics 的监听地址，默认 :8080；"0" 表示不监听。
	MetricsAddr string
	// LeaderElection 为真时在成员集群里用 Lease 选主，只有持有者续期、应用与建立隧道。
	//
	// TODO(RFC 0002 §6.8)：选主随拉取与应用实现补上；脚手架阶段只接受这个参数，不选主。
	LeaderElection bool
	// PrivilegeProfile 是安装时选定的权限档位：Full 或 Restricted。agent 只把它随入网请求上报，
	// 下发什么内容以 hub 上的 Cluster.spec.agent.privilegeProfile 为准（RFC 0002 §7.2）。
	PrivilegeProfile string
	// HubAddress 是 hub 的对外入口地址（https URL）；为空表示尚未配置。
	//
	// TODO(RFC 0002 §4.2、§4.3)：入网时还要钉住的入口信任锚指纹，随注册流程实现补上。
	HubAddress string
	// HubCAFile 是 hub 入口证书的 CA 包（PEM），只供开发环境信任 hack/devpki 签发的网关证书；为空时
	// 用系统的信任库。
	//
	// TODO(RFC 0002 §4.2、§4.3)：入网时钉住入口信任锚之后删除这个临时参数（charts/matr-agent 的
	// hub.caBundle 同步删除）。
	HubCAFile string
	// EnrollmentTokenFile 是一次性 join token 的文件路径；为空表示不入网。
	//
	// TODO(RFC 0002 §4.2)：读取 join token、提交 Enrollment，入网成功后删除本地的 join token Secret。
	EnrollmentTokenFile string
}

// DefaultOptions 返回默认配置。
func DefaultOptions() Options {
	return Options{
		HealthAddr:       health.DefaultHealthAddr,
		MetricsAddr:      health.DefaultMetricsAddr,
		PrivilegeProfile: PrivilegeProfileFull,
	}
}

// BindFlags 把配置绑定到命令行参数。
func (o *Options) BindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.HealthAddr, "health-probe-bind-address", o.HealthAddr, `/healthz 与 /readyz 的监听地址；"0" 表示不监听`)
	fs.StringVar(&o.MetricsAddr, "metrics-bind-address", o.MetricsAddr, `指标的监听地址；"0" 表示不监听`)
	fs.BoolVar(&o.LeaderElection, "leader-elect", o.LeaderElection, "在成员集群里用 Lease 选主（脚手架阶段尚未实现）")
	fs.StringVar(&o.PrivilegeProfile, "privilege-profile", o.PrivilegeProfile, "权限档位：Full 或 Restricted（RFC 0002 §7.2）")
	fs.StringVar(&o.HubAddress, "hub-address", o.HubAddress, "hub 的对外入口地址，形如 https://hub.example.internal")
	fs.StringVar(&o.HubCAFile, "hub-ca-file", o.HubCAFile, "hub 入口证书的 CA 包（PEM），只用于开发；入网钉住信任锚之后删除")
	fs.StringVar(&o.EnrollmentTokenFile, "enrollment-token-file", o.EnrollmentTokenFile, "一次性 join token 的文件路径")
}

// Validate 检查配置。
func (o Options) Validate() error {
	switch o.PrivilegeProfile {
	case PrivilegeProfileFull, PrivilegeProfileRestricted:
	default:
		return fmt.Errorf("--privilege-profile must be %s or %s, got %q",
			PrivilegeProfileFull, PrivilegeProfileRestricted, o.PrivilegeProfile)
	}
	if o.HubAddress != "" {
		u, err := url.Parse(o.HubAddress)
		if err != nil {
			return fmt.Errorf("--hub-address: %w", err)
		}
		if u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("--hub-address must be an https URL with a host, got %q", o.HubAddress)
		}
	}
	if o.HubCAFile != "" && o.HubAddress == "" {
		return errors.New("--hub-ca-file requires --hub-address")
	}
	return nil
}

// loadHubCA 读 --hub-ca-file；为空时返回 nil（用系统的信任库）。
func loadHubCA(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("--hub-ca-file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("--hub-ca-file: no PEM certificate in %s", path)
	}
	return pool, nil
}

// Manager 是 matr-agent 的进程骨架：健康与指标服务器、各子模块，以及把 agent 端点
// （endpoint.New(impersonation, query)）交给隧道 Connector 的那一段。
//
// TODO(RFC 0002 §6.8)：agent 单实例，用成员集群内的 Lease 选主，只有持有者续期、应用与建立隧道。
// TODO(RFC 0002 §4.2、§4.4)：入网（CSR）、证书续期与断连期间过期后的恢复。
// TODO(RFC 0002 §9.2 (a)、§9.3)：隧道客户端，按决定 B-1 取 (a)；移进来之前先按决定 C-3 把 Go 升到 1.27.3 以上。
// TODO(RFC 0002 §6.10)：心跳 Lease 与 ClusterReport 的状态上报。
// TODO(RFC 0002 §14)：支持包的采集与上传（走连接 (2)，不经隧道）。
type Manager struct {
	opts      Options
	log       logr.Logger
	modules   []Module
	endpoint  http.Handler
	connector tunnel.Connector
	restCfg   *rest.Config
	hubCAs    *x509.CertPool
	health    *health.Server
	started   atomic.Bool
}

// NewManager 返回一个 Manager。
func NewManager(opts Options, log logr.Logger, deps Dependencies) (*Manager, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	hubCAs, err := loadHubCA(opts.HubCAFile)
	if err != nil {
		return nil, err
	}
	imp, q := deps.Impersonation, deps.Query
	if imp == nil {
		imp = impersonation.Noop{}
	}
	if q == nil {
		q = query.Noop{}
	}
	others := deps.Modules
	if others == nil {
		others = DefaultModules()
	}
	modules := append(append(make([]Module, 0, len(others)+2), others...), imp, q)
	seen := map[string]bool{}
	for _, m := range modules {
		if seen[m.Name()] {
			return nil, fmt.Errorf("agent: duplicate module %q", m.Name())
		}
		seen[m.Name()] = true
	}

	m := &Manager{
		opts:      opts,
		log:       log,
		modules:   modules,
		endpoint:  endpoint.New(imp.Handler(), q.Handler()),
		connector: deps.Connector,
		restCfg:   deps.RESTConfig,
		hubCAs:    hubCAs,
		health:    health.New(health.Options{HealthAddr: opts.HealthAddr, MetricsAddr: opts.MetricsAddr, Logger: log}),
	}
	if err := m.health.AddReadyzCheck("modules", func(*http.Request) error {
		if !m.started.Load() {
			return errors.New("modules not started")
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return m, nil
}

// Health 返回健康检查服务器，供子模块添加自己的检查。
func (m *Manager) Health() *health.Server { return m.health }

// Endpoint 返回 agent 端点的处理器（/k8s、/query、/healthz，RFC 0002 §9.5）。单集群模式下
// hub 侧进程把它接到本地隧道（RFC 0002 §13.1）。
func (m *Manager) Endpoint() http.Handler { return m.endpoint }

// RESTConfig 返回访问本集群 apiserver 的配置，供子模块使用；测试里可以为 nil。
func (m *Manager) RESTConfig() *rest.Config { return m.restCfg }

// HubCAs 返回 hub 入口证书的信任集合（--hub-ca-file）；nil 表示用系统的信任库。
//
// TODO(RFC 0002 §4.2、§6.1)：拉取客户端与隧道客户端经它连 hub，随各自的实现接上。
func (m *Manager) HubCAs() *x509.CertPool { return m.hubCAs }

// Start 启动健康服务器与全部子模块，直到 ctx 取消或任一子模块返回错误。
func (m *Manager) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	runnables := make([]Module, 0, len(m.modules)+2)
	runnables = append(runnables, namedRunnable{name: "health", start: m.health.Start})
	runnables = append(runnables, m.modules...)
	if m.connector != nil {
		runnables = append(runnables, namedRunnable{name: "tunnel", start: func(ctx context.Context) error {
			return m.connector.Serve(ctx, m.endpoint)
		}})
	} else {
		m.log.Info("no tunnel connector configured; the agent endpoint is not reachable from the hub")
	}

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for _, r := range runnables {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.log.Info("starting module", "module", r.Name())
			if err := r.Start(ctx); err != nil {
				errOnce.Do(func() {
					firstErr = fmt.Errorf("module %s: %w", r.Name(), err)
					cancel()
				})
			}
		}()
	}
	m.started.Store(true)

	wg.Wait()
	m.started.Store(false)
	return firstErr
}

type namedRunnable struct {
	name  string
	start func(context.Context) error
}

func (n namedRunnable) Name() string                    { return n.name }
func (n namedRunnable) Start(ctx context.Context) error { return n.start(ctx) }
