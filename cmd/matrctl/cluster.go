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

func init() { register(newClusterCommand) }

// newClusterCommand 是成员集群的入网与恢复（总体设计 4.4；RFC 0002 §4.2、§4.6）。
func newClusterCommand() *cobra.Command {
	return group("cluster", "成员集群的入网与恢复", "成员集群的入网与恢复。设计依据：总体设计 4.4“注册流程”；RFC 0002 §4.2、§4.6。",
		placeholder("join", "渲染 agent 的安装清单与 join token",
			"渲染 agent 的安装清单（钉住的入口信任锚与一次性 join token）。",
			"总体设计 4.4“注册流程”；RFC 0002 §4.2"),
		placeholder("recover", "证书在断连期间过期后的恢复",
			"agent 证书在断连期间过期后，用恢复令牌重新入网。",
			"RFC 0002 §4.6"),
	)
}
