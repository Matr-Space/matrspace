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

func init() { register(newEtcdCommand) }

// newEtcdCommand 是自建集群 etcd 恢复中在管理员本机执行的一步（RFC 0004 §13.3）。
func newEtcdCommand() *cobra.Command {
	return group("etcd", "自建集群 etcd 恢复的本地步骤",
		"自建集群 etcd 恢复中在管理员本机执行的步骤；备份私钥不离开管理员的机器。设计依据：总体设计 4.5；RFC 0004 §13.3。",
		placeholder("unwrap", "把快照的数据密钥包封给各控制面主机的一次性公钥",
			"在持有备份私钥的机器上按 --restore <名> 处理一个 EtcdRestore：用私钥解开快照元数据里包封的数据密钥，再分别包封给 status.recipients[] 里的一次性公钥，写进 spec.wrappedKeys[]。这次写入要求重新认证，用 matrctl login --fresh 取得的令牌。",
			"RFC 0004 §13.3 第 3 步"),
	)
}
