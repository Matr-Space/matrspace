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
	"runtime"

	ctrl "sigs.k8s.io/controller-runtime"

	"matrspace.com/matrspace/internal/health"
	"matrspace.com/matrspace/internal/hostops"
	"matrspace.com/matrspace/internal/logging"
	matrversion "matrspace.com/matrspace/internal/version"
)

const binaryName = "matr-hostagent"

const usage = `用法：matr-hostagent [参数] [子命令]

子命令：
  run         作为 systemd 服务运行（默认）
  preflight   运行本机的只读预检并打印结果
  version     打印版本

参数：
`

// main 只做信号处理：SetupSignalHandler 在一个进程里只能调用一次，run 接收 ctx，测试里可以反复调用。
func main() {
	os.Exit(run(ctrl.SetupSignalHandler(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(binaryName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	showVersion := fs.Bool("version", false, "打印版本并退出")
	healthAddr := fs.String("health-probe-bind-address", health.DefaultHealthAddr, `/healthz 与 /readyz 的监听地址；"0" 表示不监听`)
	metricsAddr := fs.String("metrics-bind-address", health.DefaultMetricsAddr, `指标的监听地址；"0" 表示不监听`)
	logOpts := logging.NewOptions()
	logOpts.BindFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	sub := fs.Arg(0)
	if *showVersion || sub == "version" {
		_, _ = fmt.Fprintln(stdout, matrversion.Print(binaryName))
		return 0
	}

	switch sub {
	case "preflight":
		return preflight(ctx, stdout, stderr)
	case "", "run":
		return serve(ctx, logOpts, *healthAddr, *metricsAddr)
	default:
		_, _ = fmt.Fprintf(stderr, "未知的子命令 %q\n\n", sub)
		fs.Usage()
		return 2
	}
}

// preflight 运行只读预检。在 Linux 之外的系统上给出不支持的提示，退出码为 0。
//
// TODO(RFC 0004 §6.2)：完整的检查目录按 RFC 0004 定稿的判定表补上；由 HostTask 驱动的预检结果经
// /host/v1/ 上报（RFC 0002 §11.5）。
func preflight(ctx context.Context, stdout, stderr io.Writer) int {
	results := hostops.Preflight{Checks: []hostops.Check{hostops.SystemInfoCheck{}}}.Run(ctx)
	if err := hostops.Print(stdout, results); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if hostops.Blocked(results) {
		return 1
	}
	return 0
}

// serve 作为服务运行：脚手架阶段只提供健康检查与指标。
//
// TODO(RFC 0002 §11.2、§11.3)：以主机入网令牌入网，取得并续期主机证书。
// TODO(RFC 0002 §11.5；RFC 0004 §5.5)：出站连接 hub 的 /host/v1/，只领取本主机的 HostTask 并上报结果。
// TODO(RFC 0004 §5.8)：主机本地状态文件、本地审计与安装清单。
func serve(ctx context.Context, logOpts *logging.Options, healthAddr, metricsAddr string) int {
	log := logging.Setup(logOpts).WithName(binaryName)
	log.Info("starting", "version", matrversion.Get().GitVersion,
		"healthProbeBindAddress", healthAddr, "metricsBindAddress", metricsAddr)
	if runtime.GOOS != "linux" {
		log.Info("matr-hostagent is meant to run on Linux hosts of self-built clusters; running in development mode",
			"os", runtime.GOOS)
	}

	srv := health.New(health.Options{HealthAddr: healthAddr, MetricsAddr: metricsAddr, Logger: log})
	if err := srv.Start(ctx); err != nil {
		log.Error(err, "hostagent exited with error")
		return 1
	}
	return 0
}
