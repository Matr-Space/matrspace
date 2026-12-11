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

func init() { register(newHubCommand) }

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
