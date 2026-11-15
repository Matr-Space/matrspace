# 06：kubernetes-mcp-server 作为库复用（原型）

总体设计 11.1 第 6 项的原型。结论与证据见 `docs/validations/06-mcp-server-lib.md`。

自成一个 Go module（`matrspace.com/matrspace/spikes/06-mcp-server-lib`），不进根 `go.work`；它 require 根 module 并 replace 到 `../..`，所以依赖解析与“把上游库加进根 go.mod”时相同。

| 目录 | 内容 |
|---|---|
| `adapter/` | 共用部分：实现上游 `pkg/kubernetes.Provider` 的 `Provider`（身份只取自 `internal/gateway/identity`）、成员路径的断言（原型用 HMAC）、`writeGate`、`Confirmer`（MRTR 确认）、接法 A 的 HTTP 垫片 `Shim` 与请求体规范化（`canonical.go`）、接法 B 的 `NewOwnHandler` |
| `whole/` | 接法 A（上游服务端）的组装：上游 `pkg/mcp.Server` + `Provider` + `Shim` |
| `agentstub/` | 成员集群 agent `/k8s` 端点的替身：校验断言后以 agent 自己的凭据加 `Impersonate-*` 转发 |
| `e2e/` | 在两套 envtest 控制面（hub、member-1）上跑三问的用例 |
| `hack/run-e2e.sh` | 跑单元测试与 e2e，证据写进 `results/` |
| `hack/deps.sh` | 依赖与二进制大小的测量（`hack/size/` 下三个只用于链接的 main） |
| `results/` | 最近一次运行的证据。`review-repro-before-fix.txt`（复核的探针）与 `regression-on-first-version.txt`（`e2e/q3_review_test.go` 的两个用例）是在第 1 版代码 67491ca 上跑出的结果，不由脚本重写 |

运行（需要 envtest 资产，见根目录 `make envtest`）：

```sh
KUBEBUILDER_ASSETS=<envtest 资产目录> hack/run-e2e.sh
hack/deps.sh > results/deps.txt
```
