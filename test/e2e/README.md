# test/e2e

kind 多集群端到端测试：一个 hub 加两个成员集群（总体设计 10.2 的测试分层：单元 → envtest → kind 多集群 e2e → Playwright）。kind 只用于开发与测试，产品的任何路径都不依赖它。

## 文件

| 文件 | 用途 |
|---|---|
| `kind/hub.yaml`、`kind/member-1.yaml`、`kind/member-2.yaml` | 三个集群的 kind 配置，由 `hack/kind-up.sh` 以集群名 `matr-hub`、`matr-member-1`、`matr-member-2` 创建。三个集群的 Pod 与 Service 网段互不重叠；hub 把网关的节点端口 30443 映射到宿主机的 `127.0.0.1:30443` |
| `doc.go` | 包说明，不带构建约束，所以默认的 `go test ./...` 只看到一个没有测试的包 |
| `e2e_test.go`、`smoke_test.go` | 带构建约束 `e2e`：集群清单与 kubectl 辅助函数；冒烟测试只检查三个集群可达、预期的命名空间存在 |

## 运行

```sh
make kind-up          # 需要 Docker 守护进程在运行；拉起三个集群并写 hack/.kube/*.kubeconfig
make test-e2e         # go test -tags e2e ./test/e2e/... -count=1 -v，带上 Makefile 里的 GOPRIVATE 等环境变量
make kind-down        # 删除三个集群与 kubeconfig
```

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `MATR_E2E_KUBECONFIG_DIR` | `hack/.kube` | 三个集群的 kubeconfig 所在目录，文件名为 `<集群名>.kubeconfig` |
| `KUBECTL` | PATH 里的 `kubectl` | 测试用 kubectl 访问集群，脚手架阶段不引入 client-go |

预期的命名空间：hub 上的 `matr-platform`（RFC 0001 §14 的平台命名空间；内核在 hub 上的命名空间待定，本地开发暂装在这里），成员集群上的 `matr-system`（agent 所在，RFC 0002 §7.1），以及各集群的 `kube-system`。前两个由 `hack/kind-up.sh` 创建。

## 待补

- 两条垂直切片的用例（总体设计 11.5）：切片一“登录 → 网关认证 → 断言 → agent 侧 impersonation → 列出 Pod → 控制台展示”在这套 kind 环境里跑；切片二“在断网主机上用离线制品装出单节点集群”属于装机矩阵 e2e，在一级系统的虚拟机上跑，不在 kind 里（总体设计 10.2）。
- 安全回归的专项用例（总体设计 10.2），在所测能力交付的阶段加入。
- CI 里的 kind e2e job（`.github/workflows/ci.yaml` 末尾的 TODO）。
