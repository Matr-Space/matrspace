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
	"os"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"matrspace.com/matrspace/internal/agent"
	"matrspace.com/matrspace/internal/logging"
	matrversion "matrspace.com/matrspace/internal/version"
)

const binaryName = "matr-agent"

// main 只做信号处理：SetupSignalHandler 在一个进程里只能调用一次，run 接收 ctx，测试里可以反复调用。
func main() {
	os.Exit(run(ctrl.SetupSignalHandler(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(binaryName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "打印版本并退出")
	opts := agent.DefaultOptions()
	opts.BindFlags(fs)
	logOpts := logging.NewOptions()
	logOpts.BindFlags(fs)
	// --kubeconfig：集群外运行时指定 kubeconfig；集群内运行时用 in-cluster 配置（ctrl.GetConfig）。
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
	if err := opts.Validate(); err != nil {
		_, _ = fmt.Fprintln(stderr, "错误：", err)
		return 2
	}

	log := logging.Setup(logOpts).WithName(binaryName)
	log.Info("starting", "version", matrversion.Get().GitVersion,
		"healthProbeBindAddress", opts.HealthAddr, "metricsBindAddress", opts.MetricsAddr,
		"privilegeProfile", opts.PrivilegeProfile, "hubAddress", opts.HubAddress,
		"leaderElection", opts.LeaderElection, "enrollmentTokenFileSet", opts.EnrollmentTokenFile != "",
		"hubCAFileSet", opts.HubCAFile != "")
	if opts.LeaderElection {
		// TODO(RFC 0002 §6.8)：选主随拉取与应用实现补上。
		log.Info("leader election is not implemented yet; running as the only instance")
	}

	// 本集群 apiserver 的配置：impersonation 代理转发、查询缓存、应用器都要用（RFC 0002 §7.1）。
	cfg, err := ctrl.GetConfig()
	if err != nil {
		log.Error(err, "unable to load kubeconfig")
		return 1
	}
	// TODO(RFC 0002 §9.2 (a)、§9.3)：隧道的 Connector 按决定 B-1 取 (a)（内嵌 remotedialer v0.6.2，只用会话层），
	// 随实现补上；隧道代码移进来之前先按决定 C-3 把 Go 升到 1.27.3 以上。在那之前不建隧道。
	mgr, err := agent.NewManager(opts, log, agent.Dependencies{RESTConfig: cfg})
	if err != nil {
		log.Error(err, "unable to create agent manager")
		return 1
	}
	if err := mgr.Start(ctx); err != nil {
		log.Error(err, "agent exited with error")
		return 1
	}
	return 0
}
