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
	"matrspace.com/matrspace/internal/hostops/preflight"
	"matrspace.com/matrspace/internal/logging"
	matrversion "matrspace.com/matrspace/internal/version"
)

const binaryName = "matr-hostagent"

const usage = `用法：matr-hostagent [参数] [子命令]

子命令：
  run         作为 systemd 服务运行（默认）
  preflight   运行本机的只读预检并打印结果（preflight -h 看参数；有拒绝项时退出码为 1）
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
		return runPreflight(ctx, fs.Args()[1:], stdout, stderr)
	case "", "run":
		return serve(ctx, logOpts, *healthAddr, *metricsAddr)
	default:
		_, _ = fmt.Fprintf(stderr, "未知的子命令 %q\n\n", sub)
		fs.Usage()
		return 2
	}
}

// preflightEnv 返回独立运行预检时的输入；测试换成夹具。
var preflightEnv = func() *preflight.Env { return &preflight.Env{} }

// runPreflight 以给定档位运行 RFC 0004 §6.2 的主机本地预检（lifecycle §9.4）并打印结果；有阻断项（Reject，
// 或没能完成的检查）时退出码为 1。不是 Linux 时每项都是 Skipped，退出码为 0。
//
// TODO(X1-3b)：独立运行时没有 hub 配置、安装清单、系统基线与 CNI 适配层的要求，依赖它们的检查是 Skipped
// 或只按平台自己的要求判定；由 HostTask 驱动的 Preflight 操作在 agent 里填好 Env.Params、Env.Hub
// （CNI 取 hostops/cni 的 Cilium 适配器），结果经 /host/v1/ 写进 Host.status.preflight（RFC 0002 §11.5）。
func runPreflight(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	pf := flag.NewFlagSet(binaryName+" preflight", flag.ContinueOnError)
	pf.SetOutput(stderr)
	profile := pf.String("profile", string(preflight.ProfileInstall), fmt.Sprintf("档位：%v", preflight.Profiles()))
	output := pf.String("o", "text", "输出格式：text 或 json")
	if err := pf.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	p, err := preflight.ParseProfile(*profile)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	if *output != "text" && *output != "json" {
		_, _ = fmt.Fprintf(stderr, "未知的输出格式 %q（text 或 json）\n", *output)
		return 2
	}
	results, err := preflight.Run(ctx, preflightEnv(), p)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if *output == "json" {
		err = preflight.PrintJSON(stdout, results)
	} else {
		err = preflight.Print(stdout, results)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if preflight.Blocked(results) {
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
