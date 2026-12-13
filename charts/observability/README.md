# observability（可观测扩展的 hub 侧）

VictoriaMetrics 单节点社区版 v1.158.0，作为将来的一方扩展 `observability` 的 hub 侧：发布 `observability`，命名空间 `matr-ext-observability`（RFC 0003 §5.12、§12.3；决定 OB-1、OB-7）。指标只经网关读写（出口第 7 条）：写入经网关的写入代理（盖上 `cluster_id`），读取经 `/ext/-/observability/query/{id}`（固定查询，hub 上的访问检查）。设计见 [`docs/plans/v0.3.0/observability.md`](../../docs/plans/v0.3.0/observability.md) §5.1、§6 与决定记录 `decisions-2026-12-11-v0.3-x.md` 的 OB-1–OB-13、XK-1、XK-6、XK-10。

成员集群一侧（vmagent）是另一个 chart：[`../observability-cluster`](../observability-cluster/README.md)。

## 安装

正式安装不用 Helm 命令行：`matrctl hub extension install` 按签名的版本清单里 `bootstrap: true` 的行，以 Helm 4 SDK 安装（计划 §12.2.1，XK-4），顺序是建命名空间 → 可观测扩展的引导钩子 → 安装本 chart（XK-29）。它注入平台取值 `matrspace.*`，并跳过 values schema 的校验（组件 chart 契约第 9 条），所以模板自己校验会影响安全与正确性的取值。

本地 kind 开发用 `make deploy-observability-dev`（[`mk/observability.mk`](../../mk/observability.mk)）：它先建命名空间与两个 Secret，再以 `ci/kind-dev-values.yaml` 安装，存储用 emptyDir。

默认取值按设计渲染失败：

- 没有平台注入的 `matrspace.imageRegistry`；
- `storage.mode` 为 `localPV` 时没有 `storage.localPV.node`。

## 安装前提（由引导钩子与安装胶水准备，本 chart 不建）

| 前提 | 说明 |
|---|---|
| 命名空间 `matr-ext-observability` | 由安装引擎建：PSA `restricted`，标签 `extension.matrspace.com/name: observability`（XK-10）。本 chart 没有 `Namespace` 对象 |
| Secret `observability-backend-auth` | 键 `username` 与 `password`，网关（`internal/observability/backend`）从这里读。**`username` 必须是 `matr-gateway`**：后端的 `-httpAuth.username` 写死为它（obs §5.1），不取自 Secret——VictoriaMetrics 在用户名为空时关掉整个基本认证，取自 Secret 时一个空值就会让后端对所有路径敞开；写死之后写错只会让网关得到 401。**`password` 必须非空**（随机，不含控制字符）：口令为空时“用户名加空口令”就能通过。不用 `lookup` 跨升级保持随机口令（XK-6），由可观测扩展的引导钩子在不存在时建，上面两条由它保证（X2.11） |
| Secret `observability-admin-keys` | 键 `delete`、`snapshot`、`forceMerge`、`resetCache`，值随机、没人持有：四个会改数据或状态的管理端点因此对网关的凭据也是关的 |
| 本地 PV 的数据目录 | `localPV` 模式：节点 `storage.localPV.node` 上的 `storage.localPV.path`，归 `65534:65534`、权限 `0700`（`lib/observability.sh`） |
| CNI 执行 NetworkPolicy | 自举的 hub 上是 Cilium；在已有集群上用 Helm 装的 hub，这是安装前提（决定 OB-6） |

缺了任何一个 Secret 或其中的键，Pod 起不来：后端不会以缺认证的状态运行。

## 对象

| 对象 | 说明 |
|---|---|
| StatefulSet `observability-victoria-metrics` | 1 个副本；`-httpAuth.username=matr-gateway`（写死）与 `-httpAuth.password`（`file://`，后端会重读）、四个 `*AuthKey`（`file://`）、`-retentionPeriod`、`-search.*`、`-maxInsertRequestSize`、`-maxLabelsPerTimeseries=40`（与写入代理相同，写死）、序列基数的上限 `-storage.maxHourlySeries` 与 `-storage.maxDailySeries`、`-denyQueryTracing`、`-loggerFormat=json`；restricted 安全上下文、只读根文件系统、不挂 ServiceAccount 令牌 |
| Service `observability-victoria-metrics` | **ClusterIP，写死，没有取值可改**，端口 8428 |
| ServiceAccount `observability-victoria-metrics` | `automountServiceAccountToken: false` |
| Role 与 RoleBinding `observability:gateway-backend-auth` | 网关的 ServiceAccount 对凭据 Secret 的 `get`，`resourceNames` 只列它（计划 §12.2.3） |
| NetworkPolicy `observability-default-deny` | 命名空间内全部 Pod 入站、出站都拒绝 |
| NetworkPolicy `observability-backend-from-gateway` | 唯一的放行：`gateway.namespace` 里带 `gateway.podLabels` 的 Pod → 8428/TCP |
| PersistentVolume 与 PVC `observability-victoria-metrics` | `localPV`：本地 PV，`nodeAffinity` 钉在数据目录所在节点，`claimRef` 预先绑定本 chart 的 PVC（别的 PVC 绑不上这块盘），回收策略 `Retain`；`storageClass`：只有 PVC；`emptyDir`：都没有 |

没有 Ingress、Route、NodePort、LoadBalancer，没有主机网络与主机端口；hub 自己的 vmagent 也经网关的指标中继写入（决定 OB-3），不直连后端。

## 主要取值

完整的取值与注释见 [values.yaml](values.yaml)。

| 取值 | 默认 | 说明 |
|---|---|---|
| `matrspace.imageRegistry` | 无（平台注入） | `<仓库>/<前缀>/images`；镜像渲染为 `<它>/docker.io/victoriametrics/victoria-metrics@sha256:…`，与阶段二 post-renderer 的改写结果逐字相同。空串只给开发安装 |
| `matrspace.imagePullSecrets` | 无（平台注入） | 平台给 `[{name: matr-registry-pull}]`（XK-9） |
| `image.digest` | linux/amd64 平台清单的 digest | 发版时由发版工具按 `images.lock` 重写（`valuesPath: image.digest`） |
| `retentionPeriod` | `15d` | 与网关的 `--observability-retention` 一致（决定 OB-11） |
| `storage.mode` | `localPV` | `localPV`、`storageClass` 或 `emptyDir` |
| `storage.localPV.node` / `path` | 空（必填）/ `/var/lib/matrspace/observability` | 安装时传 `--set observability.storage.localPV.node=$(hostname)`。`path` 只接受后端专用的目录：`/var/lib/matrspace/observability`（或其下级），或 `/data/<…>`、`/mnt/<…>`——本地 PV 等同 hostPath，kubelet 还按 fsGroup 递归改组，系统目录会被改权限 |
| `auth.existingSecret` / `adminKeysSecret` | `observability-backend-auth` / `observability-admin-keys` | 见“安装前提” |
| `gateway.namespace` / `podLabels` / `serviceAccount` | `matr-platform` / `{app.kubernetes.io/name: matr-apiserver}` / `matr-apiserver` | 唯一的客户端；`podLabels` 不能为空 |
| `search.*` | `30s`、8、100000、600 | 后端的查询上限 |
| `cardinality.maxHourlySeries` / `maxDailySeries` | 200000 / 300000 | 后端最近一小时、最近一天里能写进来的不同序列数，所有集群合计的兜底（S15），不能关掉，每天的不小于每小时的。默认值按 1Gi 内存与 20Gi 卷估，未压测：`maxDailySeries` × 1 KiB（网关给每条序列标签部分定的上限）× 约 3（索引里写的遍数）× 保留天数不超过 `storage.size` 的三分之二（约 12.9 GiB），调大 `maxDailySeries` 或 `retentionPeriod` 时按这个式子调大卷；调大内存时 `maxHourlySeries` 按比例调大；网关的 `--observability-write-max-tracked-series`（默认 1000000）不小于两者之和。网关的写入代理另按集群限（每集群每小时、每天默认 50000、75000 条，各是这里的四分之一）并只留固定查询所用的指标；按集群的预算记在每个网关副本里，内核的 `apiserver.replicas` 为 N 时一个集群能写 N 倍，多副本时网关的这几个标志要按副本数除 |

## 待补

- 引导钩子（建两个 Secret）、镜像行、离线包、安装胶水与冒烟脚本：X2.11、XI.5。
- 网关一侧的读写代理、内核 chart 的中继 Service 与取值：X2.5、XC.5。
- 内核的许可头检查（`hack/verify-boilerplate.sh`）只核对内核与 agent 两个 chart 的 `LICENSE` 副本；本 chart 的副本由 `hack/verify-observability-charts.sh` 核对。
- 不在 v0.3：多副本、降采样、备份（社区版）；网关所在命名空间自己的 NetworkPolicy（不是出口第 7 条所需，后端命名空间的策略就是边界）。
