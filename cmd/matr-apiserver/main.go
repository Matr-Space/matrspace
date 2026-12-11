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
	"io"
	"net/http"
	"os"

	"golang.org/x/sync/errgroup"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/gateway/console"
	"matrspace.com/matrspace/internal/health"
	"matrspace.com/matrspace/internal/logging"
	matrversion "matrspace.com/matrspace/internal/version"
)

const binaryName = "matr-apiserver"

// main 只做信号处理：SetupSignalHandler 在一个进程里只能调用一次，run 接收 ctx，测试里可以反复调用。
func main() {
	os.Exit(run(ctrl.SetupSignalHandler(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(binaryName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "打印版本并退出")
	gwOpts := gateway.DefaultOptions()
	gwOpts.BindFlags(fs)
	healthAddr := fs.String("health-probe-bind-address", health.DefaultHealthAddr, `/healthz 与 /readyz 的监听地址；"0" 表示不监听`)
	// 与 charts/ 的端口约定一致：matr-apiserver 只有 8443（业务）与 8081（健康），指标默认不监听。
	metricsAddr := fs.String("metrics-bind-address", health.Disabled, `指标的监听地址，例如 :8080；"0" 表示不监听`)
	logOpts := logging.NewOptions()
	logOpts.BindFlags(fs)
	sc := singleClusterOptions{}
	sc.bindFlags(fs)
	// --kubeconfig：集群外运行时指定 hub 的 kubeconfig；集群内运行时用 in-cluster 配置（ctrl.GetConfig）。
	config.RegisterFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *showVersion {
		_, _ = fmt.Fprintln(stdout, matrversion.Print(binaryName))
		return 0
	}
	if err := gwOpts.Validate(); err != nil {
		_, _ = fmt.Fprintln(stderr, "错误：", err)
		return 2
	}

	log := logging.Setup(logOpts).WithName(binaryName)
	log.Info("starting", "version", matrversion.Get().GitVersion, "bindAddress", gwOpts.BindAddress,
		"healthProbeBindAddress", *healthAddr, "metricsBindAddress", *metricsAddr,
		"externalURL", gwOpts.ExternalURL, "consoleAssetsDir", gwOpts.ConsoleAssetsDir)

	// hub 的配置：集群解析（ClusterResolver）、hub 代理、组展开与撤销列表的缓存都要用它。
	// TODO(RFC 0001 §4.2、§9.1)：网关进程自己的身份 matr-apiserver 只用于缓存与 TokenRequest，
	// hub 代理改用两个 impersonator 的令牌（RFC 0001 §9.1、§9.2）。
	cfg, err := ctrl.GetConfig()
	if err != nil {
		log.Error(err, "unable to load kubeconfig")
		return 1
	}
	log.Info("hub apiserver", "host", cfg.Host)

	var consoleHandler http.Handler
	if gwOpts.ConsoleAssetsDir != "" {
		consoleHandler, err = console.New(gwOpts.ConsoleAssetsDir)
		if err != nil {
			log.Error(err, "unable to serve console assets")
			return 1
		}
	} else {
		log.Info("--console-assets-dir is empty; the console is not served")
	}

	probes := health.New(health.Options{HealthAddr: *healthAddr, MetricsAddr: *metricsAddr, Logger: log})
	hub, err := newHubDeps(cfg, gwOpts, sc, log)
	if err != nil {
		log.Error(err, "unable to set up the gateway")
		return 1
	}
	_ = probes.AddReadyzCheck("hub-cache", hub.ready)

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return probes.Start(gctx) })
	g.Go(func() error { return hub.cache.Start(gctx) })
	g.Go(func() error {
		if err := hub.init(gctx); err != nil {
			return err
		}
		handlers, err := hub.handlers(consoleHandler)
		if err != nil {
			return err
		}
		srv, err := gateway.NewServer(gwOpts, hub.chain(gateway.NewRouter(handlers)), log)
		if err != nil {
			return err
		}
		for _, run := range hub.runners() {
			g.Go(func() error { return run(gctx) })
		}
		return srv.Start(gctx)
	})
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		log.Error(err, "apiserver exited with error")
		return 1
	}
	return 0
}
