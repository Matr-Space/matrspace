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

package gateway

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
)

// 五条硬约束的回归测试占位（总体设计 4.1、10.2；RFC 0001 §5、§15）。各条的用例在对应能力交付时
// 补上，并随 CI 运行；端到端部分从 RFC 0001 §5.6 的“对抗性客户端”测试库出发。硬约束 1 的占位在
// internal/gateway/filters。

func TestHardConstraint2IdentityOnlyFromAuthenticatedContext(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.2)：没有已认证身份的上下文调用签发函数必然失败；属性测试断言断言里的主体恒等于" +
		"认证得到的主体；参数里塞入 user、as、impersonate 对执行身份没有影响，待断言签发与 hub 代理实现")
}

func TestHardConstraint3SameClusterForAuthzAndExecution(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.3)：拨号器对集群 A 返回集群 B 的会话时被 B 的 agent 以受众不符拒绝（可用 " +
		"internal/tunnel/tunneltest 注入）；路径混淆；同名重建后旧 ID 的断言被拒绝，待集群代理实现")
}

func TestHardConstraint4QueryAccessMatchesClusters(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.4)：/query 与 /clusters 的差分测试，判定点在 agent（见 internal/agent/query），" +
		"网关一侧覆盖身份与集群的传递，待查询路径实现")
}

func TestHardConstraint5NoExecutableContentOnSameOrigin(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.5)：会话 cookie 访问 pods、services、nodes 的 proxy 子资源得到 403；令牌访问时" +
		"响应带强制的 nosniff 与 sandbox CSP，HTML 按附件下发；恶意 agent 与恶意扩展后端的用例，待集群代理与扩展代理实现")
}

// 硬约束 3 的上下文传递是脚手架里已经有的部分，这里直接测。
func TestResolvedClusterContext(t *testing.T) {
	if _, ok := ResolvedClusterFrom(context.Background()); ok {
		t.Fatal("没有经过解析的上下文里不应有集群")
	}
	if _, ok := ResolvedClusterFrom(WithResolvedCluster(context.Background(), ResolvedCluster{Name: "prod-1"})); ok {
		t.Fatal("没有不可变 ID 的解析结果不应被采信")
	}
	ctx := WithResolvedCluster(context.Background(), ResolvedCluster{Name: "prod-1", ID: "c-123"})
	got, ok := ResolvedClusterFrom(ctx)
	if !ok || got.ID != "c-123" || got.Name != "prod-1" {
		t.Fatalf("取回的集群不对：%+v，%v", got, ok)
	}
}

// TestOutboundRequestLineMatchesVectors 是 rth 在网关一侧的黄金向量用例（与 agent 一侧共用
// internal/assertion/assertiontest）：网关按向量构造的出站请求，写在请求行上的目标逐字等于向量的
// RequestURI，去掉端点前缀后的摘要等于向量的 rth（RFC 0001 §6.6）。
func TestOutboundRequestLineMatchesVectors(t *testing.T) {
	for _, v := range assertiontest.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(context.Background(), v.Method, "http://agent"+v.RequestURI, bytes.NewReader(v.Body))
			if err != nil {
				t.Fatal(err)
			}
			var wire bytes.Buffer
			if err := req.Write(&wire); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(&wire).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.Fields(line)
			if len(parts) != 3 || parts[1] != v.RequestURI {
				t.Fatalf("请求行 %q 的目标应逐字等于 %q", line, v.RequestURI)
			}
			target, err := assertion.Target(parts[1])
			if err != nil {
				t.Fatal(err)
			}
			b := v.Binding()
			b.Target = target
			if got := b.Hash(); got != v.WantHash {
				t.Fatalf("rth = %s，期望 %s", got, v.WantHash)
			}
		})
	}
}
