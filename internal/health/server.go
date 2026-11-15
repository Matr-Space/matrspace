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

// Package health 是不经 controller-runtime Manager 的进程（matr-apiserver、matr-agent、
// matr-hostagent）共用的健康检查与指标服务器。matr-controller-manager 与主机 provider
// 用 Manager 自带的同名端点，路径与本包一致。
//
// 端口约定（与 charts/ 一致）：健康检查 8081（/healthz、/readyz），指标 8080（/metrics，明文、不认证）；
// matr-apiserver 的业务端口另为 8443。地址写 "0" 表示不监听。两个地址相同时共用一个监听。
// 本包的指标端点不做认证，所以 matr-agent 的 chart 默认只让它监听回环地址；matr-controller-manager 与主机
// provider 的指标走 Manager 的 HTTPS 端点（8443，带认证与授权），不用本包。
//
// 检查函数的签名与 controller-runtime 的 healthz.Checker 相同，/healthz/<名> 与 /readyz/<名>
// 可单独访问某一项，?verbose 输出逐项结果。
package health

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

const (
	// DefaultHealthAddr 是健康检查的默认监听地址。
	DefaultHealthAddr = ":8081"
	// DefaultMetricsAddr 是指标的默认监听地址。
	DefaultMetricsAddr = ":8080"
	// Disabled 作为地址时表示不监听。
	Disabled = "0"

	// HealthzPath 是存活检查的路径。
	HealthzPath = "/healthz"
	// ReadyzPath 是就绪检查的路径。
	ReadyzPath = "/readyz"
	// MetricsPath 是指标的路径。
	MetricsPath = "/metrics"

	defaultShutdownTimeout = 10 * time.Second
	readHeaderTimeout      = 10 * time.Second
)

// Checker 是一项检查：返回 nil 表示通过。与 controller-runtime 的 healthz.Checker 相同。
type Checker = healthz.Checker

// Ping 总是通过，用作默认的存活检查。
var Ping Checker = healthz.Ping

// Options 是服务器的配置。
type Options struct {
	// HealthAddr 是 /healthz 与 /readyz 的监听地址；为空时取 DefaultHealthAddr，"0" 表示不监听。
	HealthAddr string
	// MetricsAddr 是 /metrics 的监听地址；为空时取 DefaultMetricsAddr，"0" 表示不监听。
	MetricsAddr string
	// Gatherer 是 /metrics 输出的指标来源；为空时用 controller-runtime 的 metrics.Registry，
	// 与 client-go、workqueue 的指标在同一处。
	Gatherer prometheus.Gatherer
	// ShutdownTimeout 是 ctx 取消后等待进行中请求结束的上限；为 0 时取 10 秒。
	ShutdownTimeout time.Duration
	// Logger 用于启动与关闭的日志；为空时不输出。
	Logger logr.Logger
}

// Server 提供 /healthz、/readyz 与 /metrics。检查可以在 Start 之前或之后添加。
type Server struct {
	opts Options

	mu      sync.RWMutex
	healthz map[string]Checker
	readyz  map[string]Checker
}

// New 返回一个服务器，默认带一项名为 ping 的存活检查。
func New(opts Options) *Server {
	if opts.HealthAddr == "" {
		opts.HealthAddr = DefaultHealthAddr
	}
	if opts.MetricsAddr == "" {
		opts.MetricsAddr = DefaultMetricsAddr
	}
	if opts.Gatherer == nil {
		opts.Gatherer = metrics.Registry
	}
	if opts.ShutdownTimeout == 0 {
		opts.ShutdownTimeout = defaultShutdownTimeout
	}
	return &Server{
		opts:    opts,
		healthz: map[string]Checker{"ping": Ping},
		readyz:  map[string]Checker{},
	}
}

// AddHealthzCheck 添加一项存活检查。名字不能为空，也不能重复。
func (s *Server) AddHealthzCheck(name string, check Checker) error {
	return s.add(s.healthz, name, check)
}

// AddReadyzCheck 添加一项就绪检查。名字不能为空，也不能重复。
func (s *Server) AddReadyzCheck(name string, check Checker) error {
	return s.add(s.readyz, name, check)
}

func (s *Server) add(m map[string]Checker, name string, check Checker) error {
	if name == "" || check == nil {
		return errors.New("health: check name and function are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := m[name]; ok {
		return fmt.Errorf("health: check %q already registered", name)
	}
	m[name] = check
	return nil
}

// HealthHandler 返回挂好 /healthz 与 /readyz 的处理器。
func (s *Server) HealthHandler() http.Handler {
	mux := http.NewServeMux()
	s.mountHealth(mux)
	return mux
}

// MetricsHandler 返回 /metrics 的处理器。
func (s *Server) MetricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(MetricsPath, promhttp.HandlerFor(s.opts.Gatherer, promhttp.HandlerOpts{}))
	return mux
}

func (s *Server) mountHealth(mux *http.ServeMux) {
	for path, m := range map[string]map[string]Checker{HealthzPath: s.healthz, ReadyzPath: s.readyz} {
		h := http.StripPrefix(path, s.snapshotHandler(m))
		mux.Handle(path, h)
		mux.Handle(path+"/", h)
	}
}

// snapshotHandler 每次请求时复制一份检查表交给 healthz.Handler，所以 Start 之后再添加检查也是安全的。
func (s *Server) snapshotHandler(m map[string]Checker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		checks := make(map[string]Checker, len(m))
		for k, v := range m {
			checks[k] = v
		}
		s.mu.RUnlock()
		(&healthz.Handler{Checks: checks}).ServeHTTP(w, r)
	})
}

// Start 按配置监听并提供服务，直到 ctx 取消；取消后优雅关闭。它满足 controller-runtime 的
// manager.Runnable。两个地址都是 "0" 时直接等待 ctx 取消。
func (s *Server) Start(ctx context.Context) error {
	type endpoint struct {
		addr    string
		handler http.Handler
	}
	var endpoints []endpoint
	switch {
	case s.opts.HealthAddr != Disabled && s.opts.HealthAddr == s.opts.MetricsAddr:
		mux := http.NewServeMux()
		s.mountHealth(mux)
		mux.Handle(MetricsPath, promhttp.HandlerFor(s.opts.Gatherer, promhttp.HandlerOpts{}))
		endpoints = append(endpoints, endpoint{s.opts.HealthAddr, mux})
	default:
		if s.opts.HealthAddr != Disabled {
			endpoints = append(endpoints, endpoint{s.opts.HealthAddr, s.HealthHandler()})
		}
		if s.opts.MetricsAddr != Disabled {
			endpoints = append(endpoints, endpoint{s.opts.MetricsAddr, s.MetricsHandler()})
		}
	}

	servers := make([]*http.Server, 0, len(endpoints))
	errCh := make(chan error, len(endpoints))
	for _, ep := range endpoints {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ep.addr)
		if err != nil {
			for _, srv := range servers {
				_ = srv.Close()
			}
			return fmt.Errorf("health: listen on %s: %w", ep.addr, err)
		}
		srv := &http.Server{Handler: ep.handler, ReadHeaderTimeout: readHeaderTimeout}
		servers = append(servers, srv)
		s.opts.Logger.Info("serving health and metrics endpoints", "address", ln.Addr().String())
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errCh:
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.opts.ShutdownTimeout)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(shutdownCtx); err != nil && serveErr == nil {
			serveErr = err
		}
	}
	return serveErr
}
