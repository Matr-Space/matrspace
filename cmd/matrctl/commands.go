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
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	matrversion "matrspace.com/matrspace/internal/version"
)

// errNotImplemented 表示命令尚未实现；run 据此以 exitNotImplemented 退出。
var errNotImplemented = errors.New("not implemented")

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

	root.AddCommand(
		newVersionCommand(),
		newHubCommand(),
		placeholder("backup", "做一份 hub 的备份集",
			"在 hub 主机上做一份备份集（etcd 快照、PKI 归档的引用、内置仓库的元数据），加密后外送到备份位置；定时任务在首装时配置。",
			"总体设计 4.6“备份集”；RFC 0004 §17.2 第 10 步、§17.3"),
		placeholder("restore", "从备份集恢复 hub",
			"在 hub 主机上从备份集恢复：先从 PKI 归档导入快照之后的中间 CA 与信任包，再在控制器启动之前写入恢复围栏（新的 hub 纪元、暂停 Cluster API Cluster、作废未用完的入网凭据）。",
			"总体设计 4.6；RFC 0002 §12.1（matrctl restore 的步骤）；RFC 0004 §17.5"),
		newPKICommand(),
		newRecoveryCommand(),
		placeholder("login", "登录 hub，写 kubeconfig 与 exec 凭据插件",
			"以公开客户端走授权码加 PKCE（无浏览器时用设备授权），写 kubeconfig 与 exec 凭据插件；--fresh 取得认证时间新鲜的令牌。",
			"总体设计 4.1、4.2；RFC 0001 §6.3、§6.10"),
		placeholder("credential", "exec 凭据插件：以平台服务账号换取访问令牌",
			"供 ClusterProfile 的消费方使用的 exec 凭据插件：以平台服务账号经 client credentials 换取受众为平台 API 的访问令牌，交给消费方的客户端。随离线包提供，也打成镜像。",
			"RFC 0002 §8.4；RFC 0001 §6.3"),
		group("cluster", "成员集群的入网与恢复", "成员集群的入网与恢复。设计依据：总体设计 4.4“注册流程”；RFC 0002 §4.2、§4.6。",
			placeholder("join", "渲染 agent 的安装清单与 join token",
				"渲染 agent 的安装清单（钉住的入口信任锚与一次性 join token）。",
				"总体设计 4.4“注册流程”；RFC 0002 §4.2"),
			placeholder("recover", "证书在断连期间过期后的恢复",
				"agent 证书在断连期间过期后，用恢复令牌重新入网。",
				"RFC 0002 §4.6"),
		),
		newHostCommand(),
		newUserCommand(),
		newEtcdCommand(),
		newExtCommand(),
		placeholder("support-bundle", "采集支持包",
			"从 hub 与成员集群采集版本、配置、事件、日志、资源状态与证书到期时间，默认脱敏，可离线导出。",
			"总体设计 10.3“支持包”；RFC 0002 §14"),
		placeholder("mirror", "离线制品镜像",
			"把全部制品（镜像、chart、扩展包、主机二进制包、离线软件源包等）一条命令镜像到用户自己的仓库，或导出为离线包。",
			"总体设计 1.2、4.10、11.3 F 线；RFC 0003 §14.1（与 matrctl ext mirror 共用复制代码）"),
	)
	return root
}

// newHubCommand 是 hub 自身的生命周期：在 hub 主机本地执行，不依赖 hub API 可用（总体设计 3.2、4.6）。
func newHubCommand() *cobra.Command {
	return group("hub", "hub 的引导安装、扩容、换节点与升级",
		"hub 自身的生命周期，在 hub 主机本地执行，不依赖 hub API 可用。设计依据：总体设计 3.2、4.6；RFC 0004 §17。",
		placeholder("install", "在首台主机上引导 hub",
			"用离线包与 kubeadm 引导 hub：验包、预检、PKI、内置仓库、kubeadm init、CNI 与 cert-manager、内核 chart、集群生命周期系统扩展、信任根与目录、证书续期定时器、备份定时任务。",
			"总体设计 4.6“引导”；RFC 0004 §17.2"),
		placeholder("prepare", "为用 Helm 装在已有集群上的 hub 预置系统扩展与信任根",
			"验离线包、把平台制品导入 hub 使用的仓库、预置 TrustRoot 与 Catalog matrspace；带 --with-lifecycle 时安装 cluster-lifecycle。",
			"RFC 0004 §17.2“用 Helm 装在已有集群上的 hub”"),
		placeholder("join-command", "生成加入 hub 控制面的一次性材料",
			"在一台现有 hub 控制面上生成一次性的加入材料（kubeadm 的 token 与证书密钥，带有效期）。",
			"RFC 0004 §17.3"),
		placeholder("join", "把新主机加入 hub 控制面",
			"验包、预检、导入制品、kubeadm join --control-plane；仓库长期形态选 (a) 时同时启动本机的仓库实例。",
			"RFC 0004 §17.3"),
		placeholder("leave", "让本机退出 hub 控制面",
			"旧节点健康时先加后减：摘除 etcd 成员、kubeadm reset、白名单清理。",
			"RFC 0004 §17.3"),
		placeholder("remove-node", "从存活节点上摘除已坏的 hub 节点",
			"旧节点已坏时先减后加：摘除它的 etcd 成员与 Node 对象。",
			"RFC 0004 §17.3"),
		placeholder("upgrade", "升级 hub 的 Kubernetes 与内核",
			"三节点 hub 按 kubeadm 的标准高可用升级流程就地进行，不做重置重入；前后各做一次备份集。",
			"总体设计 4.6；RFC 0004 §17.4"),
		placeholder("certs", "续期 hub 控制面的证书",
			"续期本机的 kubeadm 证书；首装时装一个每天运行 renew --if-expiring-within 30d 的定时器。",
			"RFC 0004 §15.2"),
	)
}

// newPKICommand 是平台 PKI 的换发与导入（RFC 0002 §4.3、§4.7）。
func newPKICommand() *cobra.Command {
	return group("pki", "平台 PKI：中间 CA 的换发与导入、根 CA 的更换",
		"平台 PKI 的换发与导入；每一步执行后立即写入 hub 之外的 PKI 归档。设计依据：总体设计 4.6；RFC 0002 §4.3、§4.7。",
		placeholder("rotate", "换发一个中间 CA",
			"在 hub 主机上用根 CA 签出新的中间 CA（服务端、agent、主机、网关、扩展服务五个之一），写进对应的 Secret 与 PKI 归档；新旧并存按 RFC 的时点。",
			"RFC 0002 §4.7"),
		placeholder("import", "为用 Helm 装的 hub 导入中间 CA",
			"没有 matrctl 引导的 hub 主机时，根 CA 由用户自备并离线保管，五个中间 CA 由用户导入。",
			"RFC 0002 §4.3"),
		newIngressCertCommand(),
		group("root", "平台根 CA 的计划内更换",
			"没有泄漏时的根 CA 计划内更换，分准备、切换、收尾三个阶段，每一阶段执行完立即写入 PKI 归档。设计依据：RFC 0002 §4.7“根 CA 的更换”。",
			placeholder("rotate", "按阶段更换平台根 CA",
				"--stage prepare 生成新根并用它签出五个新的中间 CA，信任包里新旧根并列；--stage switch 在进入条件满足后改由新的中间 CA 签发，条件不满足时拒绝执行；--stage finish 让信任包只含新根与新的中间 CA，旧根的私钥归档后从 hub 删除。",
				"RFC 0002 §4.7“根 CA 的更换”"),
		),
	)
}

// newHostCommand 是自建集群所用主机的入网（RFC 0004 §5.4）。
func newHostCommand() *cobra.Command {
	return group("host", "主机入网：SSH 引导的凭据与脚本入网的命令",
		"自建集群所用主机的入网。设计依据：总体设计 4.5；RFC 0004 §5.4。",
		placeholder("ssh-credential", "为 SSH 引导写入主机的凭据 Secret",
			"用 hub 的管理员 kubeconfig 在 matr-host-bootstrap 里写入凭据 Secret（私钥，或密码；需要 sudo 时另含 sudo 密码），带标签声明它是否“平台入网专用”。不经网关，控制台也不代写。",
			"RFC 0004 §5.4“SSH 引导”第 1 步"),
		placeholder("enroll-command", "生成脚本入网的一行命令",
			"按 --pool <池> [--hostname <名>] 生成一行命令：含一次性入网凭据、hub 入口地址与入口信任锚的公钥指纹（用户自带入口证书时另含平台根 CA 的公钥指纹），以及 hub 已验签的版本清单与主机 agent 安装器的 digest。",
			"RFC 0004 §5.4“脚本入网”；RFC 0002 §11.2"),
	)
}

// newEtcdCommand 是自建集群 etcd 恢复中在管理员本机执行的一步（RFC 0004 §13.3）。
func newEtcdCommand() *cobra.Command {
	return group("etcd", "自建集群 etcd 恢复的本地步骤",
		"自建集群 etcd 恢复中在管理员本机执行的步骤；备份私钥不离开管理员的机器。设计依据：总体设计 4.5；RFC 0004 §13.3。",
		placeholder("unwrap", "把快照的数据密钥包封给各控制面主机的一次性公钥",
			"在持有备份私钥的机器上按 --restore <名> 处理一个 EtcdRestore：用私钥解开快照元数据里包封的数据密钥，再分别包封给 status.recipients[] 里的一次性公钥，写进 spec.wrappedKeys[]。这次写入要求重新认证，用 matrctl login --fresh 取得的令牌。",
			"RFC 0004 §13.3 第 3 步"),
	)
}

// newRecoveryCommand 是 hub 从较旧的快照恢复之后的核对与放行（RFC 0002 §12；RFC 0004 §17.5）。
func newRecoveryCommand() *cobra.Command {
	return group("recovery", "hub 从较旧的快照恢复之后的围栏、审计重放与核对",
		"hub 从较旧的快照恢复之后的围栏、审计重放与核对。设计依据：总体设计 4.6 灾备 (b)；RFC 0002 §12；RFC 0004 §17.5。",
		placeholder("fence", "为用 Helm 装的 hub 写入恢复围栏",
			"用户自己恢复 etcd 之后、恢复副本数之前执行：写入新的 hub 纪元、暂停 Cluster API Cluster、作废未用完的入网凭据。",
			"RFC 0002 §12.1"),
		placeholder("replay", "逐条核对快照之后的变更",
			"读取保存在 hub 之外的审计流，列出快照之后的变更，由管理员逐条确认后重做或保留现状。",
			"RFC 0002 §12.1、§12.4"),
		placeholder("lifecycle-report", "输出一个自建集群的生命周期差异报告",
			"比对 hub 上的 Machine 与主机对象、主机 agent 与 agent 报告的实际状态，供放行前修正。",
			"RFC 0004 §17.5；RFC 0002 §12.6"),
	)
}

func newVersionCommand() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "打印版本",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch output {
			case "":
				_, err := fmt.Fprintln(cmd.OutOrStdout(), matrversion.Print(binaryName))
				return err
			case "json":
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(matrversion.Get())
			default:
				return fmt.Errorf("不支持的输出格式 %q，可选：json", output)
			}
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "输出格式：留空为一行文本，json 为 JSON")
	return cmd
}

// newExtCommand 是扩展的开发、发布与运维（RFC 0003 §14.1 的子命令表）。
func newExtCommand() *cobra.Command {
	return group("ext", "扩展：脚手架、构建、发布、镜像与清除",
		"扩展的开发、发布与运维。设计依据：总体设计 4.7“开发体验”；RFC 0003 §14.1。",
		placeholder("init", "生成扩展骨架",
			"生成 extension.yaml、charts/hub、charts/agent、ui/、resources/ 与 CI 样例。阶段二交付（A 线）。",
			"总体设计 4.7“开发体验”、11.3；RFC 0003 §14.1"),
		placeholder("dev", "本机运行控制台外壳与热更新",
			"本机运行控制台外壳，用 matrctl login 得到的令牌把 API 请求代理到远端 hub。1.0 之后交付。",
			"总体设计 4.7“开发体验”、11.3；RFC 0003 §14.1、§14.2"),
		placeholder("build", "校验元数据并构建扩展包",
			"严格校验元数据；把上游 chart 的 CRD 移到声明式资源；把镜像标签解析成 digest；用样例 values 渲染并跑与控制器相同的核对；构建 ui；输出本地 OCI layout 与权限摘要。阶段二交付（A 线，随 init）。",
			"RFC 0003 §14.1、§7.3"),
		placeholder("permissions", "打印规范化的权限申明与摘要",
			"打印规范化的权限申明与摘要（ps1:sha256:…），供 GitOps 写 approvedPermissions；与控制器共用同一个 Go 包；可选打印按成员集群侧申明编译出的安装身份 RBAC 对象。阶段二交付（A 线）。",
			"RFC 0003 §14.1、§7.2"),
		placeholder("publish", "推送并签名扩展包",
			"推送 OCI layout，用私钥或 KMS 对顶层 digest 签名。阶段二交付（A 线）。",
			"总体设计 4.7“开发体验”；RFC 0003 §4.1、§14.1"),
		placeholder("verify", "离线验签扩展包",
			"用给定的信任根离线验签，并打印子制品清单。阶段二交付（A 线）。",
			"RFC 0003 §14.1"),
		placeholder("mirror", "在仓库之间镜像扩展",
			"在仓库之间或仓库与 OCI layout 文件之间复制扩展：index、全部子项、全部 referrer，目标仓库不支持 Referrers API 时同时写回退标签；与顶层 matrctl mirror 共用复制代码。最小形态阶段一交付（F 线），按目录索引批量镜像、断点续传与镜像后自动验签阶段二交付（F 线）。",
			"RFC 0003 §14.1、§4.6；总体设计 11.3 F 线"),
		group("trust", "扩展的信任根",
			"扩展的信任根。设计依据：RFC 0003 §4.5、§14.1。",
			placeholder("import", "导入第三方信任根",
				"导入第三方信任根（也可以直接提交 TrustRoot 的 YAML），需要平台管理员。阶段二交付（A 线）。",
				"RFC 0003 §4.5、§14.1"),
		),
		placeholder("purge", "清除已卸载扩展留下的命名空间与数据",
			"显式清除已卸载扩展留下的命名空间 matr-ext-<名> 与其中的数据；卸载默认保留它们。阶段二交付（A 线）。",
			"RFC 0003 §5.8 第 6 条、§14.1"),
	)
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
