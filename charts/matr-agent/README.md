# matr-agent（成员集群 agent 的 chart）

由成员集群管理员在每个成员集群上安装 `matr-agent`：拉取并应用期望状态、租户同步、本地查询、身份断言校验与 impersonation、状态上报、隧道客户端（总体设计 3.2）。agent 只出站连接 hub（总体设计 3.3 的连接 (2) 与 (3)）。

脚手架阶段：模板齐全、能通过 `helm lint` 与 `helm template`，RBAC 只是占位，二进制只响应健康检查。

## 安装

```sh
helm install matr-agent charts/matr-agent \
  --namespace matr-system --create-namespace \
  --set global.imageRegistry=<该集群可达的仓库地址> \
  --set hub.address=https://<hub 的对外入口地址> \
  --set enrollment.tokenSecretName=<存放 join token 的 Secret>
```

本地 kind 开发用 `make dev`（或 `make deploy-dev`），它另传 `hub.address` 与 `--set-file hub.caBundle=hack/.pki/ca.crt`。

- agent 与它的全部身份都在命名空间 `matr-system` 里（RFC 0002 §7.1）。装在别的命名空间时 NOTES 会给出警告。
- 对象名与 ServiceAccount 名是固定的（`matr-agent`），一个集群只装一份。
- 单集群模式下 agent 的逻辑编入 hub 侧进程运行，不装本 chart（总体设计 3.2）；hub 注册为 `Hub` 类型的 Cluster 时的部署形态见 RFC 0002 §13。

## 端口

二进制的默认端口与本 chart 一致；chart 也会把端口经命令行参数显式传给二进制。

| 端口 | 用途 | 命令行参数 |
|---|---|---|
| 8081 | 健康检查（HTTP）：`/healthz`（存活）、`/readyz`（就绪） | `--health-probe-bind-address` |
| 8080 | 指标（HTTP，不认证）：`/metrics`。默认只在 Pod 的回环地址上监听（`metrics.bindHost: 127.0.0.1`），Service `matr-agent-metrics` 默认不建：RFC 0002 §7.1 没给 `matr-agent` 创建 TokenReview 与 SubjectAccessReview 的权限，做不了带认证的指标端点 | `--metrics-bind-address` |

其余参数：`--leader-elect`（取 `leaderElection`）、`--privilege-profile`（取 `privilegeProfile`）；只在设了取值时才传 `--hub-address`、`--hub-ca-file`（`hub.caBundle` 写进 ConfigMap `matr-agent-hub-ca`，挂载在 `/etc/matrspace/hub-ca/ca.crt`）与 `--enrollment-token-file`（join token 挂载在 `/etc/matrspace/enrollment/token`，`0440`）。参数一律经 `quote` 输出；`/tmp` 的 emptyDir 上限 `tmpSizeLimit`（默认 64Mi）。

## 主要取值

完整的取值与注释见 [values.yaml](values.yaml)，取值的类型由 [values.schema.json](values.schema.json) 校验。

| 取值 | 默认 | 说明 |
|---|---|---|
| `global.imageRegistry` | 空（必填） | 镜像仓库地址；为空时渲染失败。纳管集群填用户在 Cluster 上声明的仓库，自建集群填 hub 的内置仓库（总体设计 3.3、4.10）。本地 kind 开发用 `ci/kind-member-values.yaml` 的 `localhost:5001` |
| `image.repository` / `tag` / `digest` | `matr-agent` / 空（取 `appVersion`）/ 空 | 设了 `digest` 就按 digest 引用 |
| `hub.address` | 空 | hub 的对外入口地址（首装 hub 时固定，总体设计 4.6），只接受 https |
| `hub.caBundle` | 空 | hub 入口证书的 CA 包（PEM），只用于开发，信任 `hack/devpki` 签发的网关证书。TODO(RFC 0002 §4.2、§4.3)：入网钉住信任锚之后删除 |
| `metrics.bindHost` / `metrics.service.enabled` | `127.0.0.1` / `false` | 指标的监听主机与 Service；打开 Service 时 `bindHost` 必须为空 |
| `enrollment.tokenSecretName` | 空 | 存放一次性 join token 的 Secret，键为 `token`（总体设计 4.4） |
| `privilegeProfile` | `Full` | 权限档位：`Full` 或 `Restricted`（只对纳管集群提供），RFC 0002 §7.2。hub 一侧另有 `Cluster.spec.agent.privilegeProfile`，两者不一致时 hub 暂停系统类下发 |
| `leaderElection` | `true` | 选主 |
| `rbac.create` | `true` | 是否创建 agent 进程的 RBAC 占位 |

本地 kind 开发时的一组取值见 [ci/kind-member-values.yaml](ci/kind-member-values.yaml)。

## CRD

本 chart 不安装 CRD，没有 `crds/` 目录。成员集群一侧需要的内容（RBAC 编译产物、租户内容、扩展与组件）由 agent 从 hub 拉取后应用（总体设计 4.4）；平台 CRD 的生命周期见内核 chart 的说明（[../matrspace/README.md](../matrspace/README.md)，总体设计 4.6）。

## 待补

- RFC 0002 §7.1 身份表里其余随 chart 安装的身份：`matr-agent-cache`、`matr-impersonator-console`、`matr-impersonator-mcp`、`matr-applier-system`、`matr-applier-tenant`（含租户上限 ClusterRole `matr:agent:tenant-ceiling`）、`matr-installer`、`matr-agent-collector`。
- `matr-agent` 自己的其余权限（取令牌、状态 Secret 与本地开关、About API 的 ClusterProperty），见 `templates/rbac.yaml` 的 TODO。
- 受限档随 chart 安装的准入策略、护栏与预先创建的两个 impersonator ClusterRole（RFC 0002 §7.2；RFC 0001 §12.1）。
- 安装时写入 `matr-trust` 的信任根（RFC 0002 §7.3）与入网流程（RFC 0002 §4.2）。
- 隧道客户端：按决定 B-1 取 (a)，内嵌 remotedialer，在 agent 进程内，成员集群不多出进程（RFC 0002 §9.2）；隧道代码移进来之前先按决定 C-3 把 Go 升到 1.27.3 以上。
- 指标端点改为带认证与授权的 HTTPS：RFC 0002 §7.1 已给 `matr-agent` 补上 TokenReview 与 SubjectAccessReview 的权限（决定 H-5），chart 的 RBAC 随 agent 实现补上。

设计依据：总体设计 3.2、3.3、4.4、7.1；RFC 0002 §4.2、§7.1、§7.2、§9、§13。
