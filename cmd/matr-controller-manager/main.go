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

	"matrspace.com/matrspace/internal/controllers"
	// 各控制器包在 init() 里登记到 controllers 的登记表。
	_ "matrspace.com/matrspace/internal/controllers/all"
	"matrspace.com/matrspace/internal/logging"
	matrversion "matrspace.com/matrspace/internal/version"
)

const binaryName = "matr-controller-manager"

// main 只做信号处理：SetupSignalHandler 在一个进程里只能调用一次，run 接收 ctx，测试里可以反复调用。
func main() {
	os.Exit(run(ctrl.SetupSignalHandler(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(binaryName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "打印版本并退出")
	opts := controllers.DefaultOptions()
	opts.BindFlags(fs)
	logOpts := logging.NewOptions()
	logOpts.BindFlags(fs)
	// --kubeconfig：集群外运行时指定 kubeconfig，ctrl.GetConfig 读取它。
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

	log := logging.Setup(logOpts).WithName(binaryName)
	log.Info("starting", "version", matrversion.Get().GitVersion,
		"metricsBindAddress", opts.MetricsBindAddress,
		"healthProbeBindAddress", opts.HealthProbeBindAddress,
		"leaderElection", opts.LeaderElection)

	cfg, err := ctrl.GetConfig()
	if err != nil {
		log.Error(err, "unable to load kubeconfig")
		return 1
	}
	mgr, err := controllers.NewManager(cfg, opts)
	if err != nil {
		log.Error(err, "unable to create manager")
		return 1
	}
	if err := mgr.Start(ctx); err != nil {
		log.Error(err, "manager exited with error")
		return 1
	}
	return 0
}
