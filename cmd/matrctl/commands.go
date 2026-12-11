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
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	matrversion "matrspace.com/matrspace/internal/version"
)

// 本文件只放根命令、登记表与还没有自己文件的顶层占位命令。每个顶层命令（或命令组）在自己的文件里
// 用 register 登记，文件之间互不引用：新增或实现一个命令只改它自己的文件（v0.3.0 计划 K56）。

// errNotImplemented 表示命令尚未实现；run 据此以 exitNotImplemented 退出。
var errNotImplemented = errors.New("not implemented")

// registered 是各命令文件在 init() 里登记的顶层命令。
var registered []func() *cobra.Command

// register 登记一个顶层命令（或命令组）的构造函数，只在 init() 里调用。
//
// 登记的是构造函数而不是 *cobra.Command：每次 run 都要新建整棵命令树，因为 cobra 的命令会留住上一次
// 解析的参数值（包括 --help），同一棵树执行两次结果会串（测试里 run 会被反复调用）。
func register(newCommand func() *cobra.Command) {
	registered = append(registered, newCommand)
}

// newRootCommand 构造 matrctl 的命令树。stdout 与 stderr 由调用方给出，便于测试。
func newRootCommand(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   binaryName,
		Short: "MatrSpace 的命令行工具",
		Long: `matrctl 是 MatrSpace 的命令行工具：hub 的引导安装、备份与恢复、扩容与换节点、升级
（在 hub 主机本地执行，不依赖 hub API 可用）；平台 PKI 的换发、恢复之后的核对；主机入网、自建集群
etcd 恢复的本地包封；离线包与镜像同步、登录（exec 凭据插件）、支持包、扩展的脚手架与发布。设计依据：
总体设计 3.2、4.6、10.3。

子命令按对象分组：hub、cluster、host、pki、recovery、etcd、ext；跨对象的单一动作在顶层：login、
credential、backup、restore、mirror、support-bundle（总体设计 3.2；RFC 0003 §14.1、RFC 0004 §17；
决定 H-5）。

脚手架阶段除 version 外的命令都还没有实现，运行时打印“尚未实现”与设计章节，并以退出码 3 退出。`,
		Version:       matrversion.Get().String(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetVersionTemplate(binaryName + " {{.Version}}\n")

	seen := map[string]bool{}
	for _, newCommand := range registered {
		cmd := newCommand()
		// 两个文件登记了同名命令是编程错误：cobra 会照单全收，只有第一个能被执行到。
		if seen[cmd.Name()] {
			panic(fmt.Sprintf("%s: command %q is registered twice", binaryName, cmd.Name()))
		}
		seen[cmd.Name()] = true
		root.AddCommand(cmd)
	}
	return root
}

// topLevelPlaceholders 是还没有实现、也还没有自己文件的顶层命令。实现其中一个时，把它从这张表里删掉，
// 在自己的文件里用 register 登记。
var topLevelPlaceholders = []struct{ use, short, long, ref string }{
	{"backup", "做一份 hub 的备份集",
		"在 hub 主机上做一份备份集（etcd 快照、PKI 归档的引用、内置仓库的元数据），加密后外送到备份位置；定时任务在首装时配置。",
		"总体设计 4.6“备份集”；RFC 0004 §17.2 第 10 步、§17.3"},
	{"restore", "从备份集恢复 hub",
		"在 hub 主机上从备份集恢复：先从 PKI 归档导入快照之后的中间 CA 与信任包，再在控制器启动之前写入恢复围栏（新的 hub 纪元、暂停 Cluster API Cluster、作废未用完的入网凭据）。",
		"总体设计 4.6；RFC 0002 §12.1（matrctl restore 的步骤）；RFC 0004 §17.5"},
	{"login", "登录 hub，写 kubeconfig 与 exec 凭据插件",
		"以公开客户端走授权码加 PKCE（无浏览器时用设备授权），写 kubeconfig 与 exec 凭据插件；--fresh 取得认证时间新鲜的令牌。",
		"总体设计 4.1、4.2；RFC 0001 §6.3、§6.10"},
	{"credential", "exec 凭据插件：以平台服务账号换取访问令牌",
		"供 ClusterProfile 的消费方使用的 exec 凭据插件：以平台服务账号经 client credentials 换取受众为平台 API 的访问令牌，交给消费方的客户端。随离线包提供，也打成镜像。",
		"RFC 0002 §8.4；RFC 0001 §6.3"},
	{"support-bundle", "采集支持包",
		"从 hub 与成员集群采集版本、配置、事件、日志、资源状态与证书到期时间，默认脱敏，可离线导出。",
		"总体设计 10.3“支持包”；RFC 0002 §14"},
	{"mirror", "离线制品镜像",
		"把全部制品（镜像、chart、扩展包、主机二进制包、离线软件源包等）一条命令镜像到用户自己的仓库，或导出为离线包。",
		"总体设计 1.2、4.10、11.3 F 线；RFC 0003 §14.1（与 matrctl ext mirror 共用复制代码）"},
}

func init() {
	for _, p := range topLevelPlaceholders {
		register(func() *cobra.Command { return placeholder(p.use, p.short, p.long, p.ref) })
	}
}

// group 返回一个只有子命令的命令组：不带子命令运行时打印帮助。
func group(use, short, long string, subs ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(subs...)
	return cmd
}

// placeholder 返回一个尚未实现的命令：运行时打印“尚未实现”与设计章节，返回 errNotImplemented。
func placeholder(use, short, long, ref string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short + "（尚未实现）",
		Long:  long + "\n\n尚未实现。设计依据：" + ref + "。",
		// 占位命令接受任意参数与未知参数，免得在“尚未实现”之前先报参数错误；--help 照常可用。
		Args:               cobra.ArbitraryArgs,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s：尚未实现。设计依据：%s。\n", cmd.CommandPath(), ref)
			return errNotImplemented
		},
	}
}
