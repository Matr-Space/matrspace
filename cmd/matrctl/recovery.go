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

func init() { register(newRecoveryCommand) }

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
