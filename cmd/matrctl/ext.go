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

import "github.com/spf13/cobra"

func init() { register(newExtCommand) }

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
