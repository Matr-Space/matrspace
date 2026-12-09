//go:build e2e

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

package e2e

import (
	"strings"
	"testing"
)

// 脚手架阶段的冒烟测试：只检查 kind 环境本身，不涉及任何平台组件。
//
// TODO(总体设计 11.5、第 14 节第 7 项)：两条垂直切片的端到端用例。
//   - 切片一在这套 kind 环境里跑：登录 → 网关认证 → 断言 → agent 侧 impersonation → 列出 Pod → 控制台展示
//     （总体设计 3.4 的请求路径）。按已定的选型写：隧道取 (a)（RFC 0002 §9.2，决定 B-1），授权服务器库
//     用 authelia.com/provider/oauth2（RFC 0001 §8，决定 C-1），impersonation 走受限 impersonation（RFC 0001
//     §9，已验证 5）。
//     控制台一段由 Playwright 覆盖（总体设计 10.2 的测试分层）。
//   - 切片二是在一台断网主机上用离线制品装出单节点集群，属于装机矩阵 e2e，在一级系统的虚拟机上跑，不在 kind 里
//     （总体设计 10.2；RFC 0004）。
// TODO(总体设计 10.2)：安全回归的专项用例（五条硬约束、断言受众、租户越权、agent 冒充、可观测隔离）在对应能力交付的阶段加入。

// TestClustersReachable 检查三个集群的 kube-apiserver 都可达且就绪。
func TestClustersReachable(t *testing.T) {
	for _, c := range clusters {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, err := kubectl(t, c, "get", "--raw", "/readyz")
			if err != nil {
				t.Fatalf("集群 %s 不可达：%v", c.name, err)
			}
			if got := strings.TrimSpace(out); got != "ok" {
				t.Fatalf("集群 %s 的 /readyz 返回 %q，期望 ok", c.name, got)
			}
		})
	}
}

// TestNamespacesExist 检查各集群上应有的命名空间都存在且处于 Active。
func TestNamespacesExist(t *testing.T) {
	for _, c := range clusters {
		for _, ns := range c.namespaces {
			t.Run(c.name+"/"+ns, func(t *testing.T) {
				t.Parallel()
				out, err := kubectl(t, c, "get", "namespace", ns, "-o", "jsonpath={.status.phase}")
				if err != nil {
					t.Fatalf("集群 %s 上读取命名空间 %s 失败：%v", c.name, ns, err)
				}
				if got := strings.TrimSpace(out); got != "Active" {
					t.Fatalf("集群 %s 上命名空间 %s 的状态是 %q，期望 Active", c.name, ns, got)
				}
			})
		}
	}
}
