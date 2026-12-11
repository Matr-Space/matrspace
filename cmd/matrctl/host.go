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

func init() { register(newHostCommand) }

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
