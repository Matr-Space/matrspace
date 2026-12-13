# observability-cluster（可观测扩展的成员集群侧）

每个集群一个 vmagent v1.158.0，作为将来的一方扩展 `observability` 的成员集群侧：发布 `observability-cluster`；普通成员集群上装在 `matr-ext-observability`，hub 这个集群上装在 `matr-ext-observability-cluster`（RFC 0003 §5.12、§12.3；决定 OB-1、OB-7）。它抓取 kubelet 与平台命名空间里带注解的 Pod，经指标中继写到 hub（决定 OB-2、OB-3、OB-8）。设计见 [`docs/plans/v0.3.0/observability.md`](../../docs/plans/v0.3.0/observability.md) §5.2、§6。

hub 侧的后端是另一个 chart：[`../observability`](../observability/README.md)。

## 安装

- **成员集群**：由内置的组件 Bundle 下发（X3；计划 §12.2.2 的 `observability` 集群侧行，`defaultEnabled: true`），agent 以 Helm 4 SDK 安装，注入平台取值 `matrspace.*`。X3 未就绪时成员集群管理员按文档 `helm install`（决定 OB-12）。
- **hub 这个集群**：集群侧行 `bootstrap: true`，由 `matrctl hub extension install` 装进 `matr-ext-observability-cluster`（XK-5）。
- **本地 kind 开发**：`make deploy-observability-dev`（[`mk/observability.mk`](../../mk/observability.mk)）。

默认取值按设计渲染失败：没有平台注入的 `matrspace.imageRegistry`。平台注入了 `matrspace.cluster.type` 时，它必须与命名空间一致（`Hub` 当且仅当命名空间以 `-cluster` 结尾），否则渲染失败。

## 写入路径

| 安装在 | 中继（`relay.url` 为空时的默认值） | 中继怎样认证 vmagent | 中继之后 |
|---|---|---|---|
| 成员集群（`matr-ext-observability`） | `http://matr-agent-metrics.matr-system.svc:9440/api/v1/write`（`matr-agent` 里） | 对投射令牌做 TokenReview：受众 `matrspace.com/metrics-relay`、ServiceAccount 固定为 `observability-cluster-vmagent`、令牌绑定 Pod | 经连接 (2) 以本集群的 agent 证书写 `POST /agent/v1/metrics/write` |
| hub 这个集群（`matr-ext-observability-cluster`） | `http://matr-metrics-relay.matr-platform.svc:9440/api/v1/write`（网关的 hub 内部端口） | 同上 | 网关的写入代理 |

vmagent 不直连后端，也不自报集群身份：写入代理删掉客户端带来的保留标签，按写入凭据盖上 `cluster_id`（决定 OB-2、OB-9）。`-remoteWrite.forcePromProto=true`：写入代理只收 Prometheus remote-write 1.0。连不上中继时 vmagent 在 `/tmp` 的 emptyDir 里缓冲（`remoteWrite.maxDiskUsagePerURL`），恢复后补写。

## 抓取范围（决定 OB-8）

| 任务 | 目标 | 留下的序列 |
|---|---|---|
| `kubelet-resource` | 每个节点 kubelet 的 `/metrics/resource` | 全部 |
| `kubelet-cadvisor` | 每个节点 kubelet 的 `/metrics/cadvisor` | 只有 `machine_cpu_cores`、`machine_memory_bytes` |
| `platform-pods` | `platformNamespacesRegex`（默认 `^(kube-system\|matr-.*)$`）里、Running、带注解 `observability.matrspace.com/scrape: "true"` 与 `observability.matrspace.com/port: "<端口>"`、且有容器声明了这个 TCP 端口的 Pod | 全部；`honor_labels: false`，Pod 自报的 `namespace`、`pod`、`node` 被改名为 `exported_*` |

租户命名空间里的 Pod 一律不抓：`platformNamespacesRegex` 必须形如 `^(kube-…|matr-…)$`，每个分支以字面的 `kube-` 或 `matr-` 开头（环境命名空间只排除这两个前缀），否则渲染失败。注解的端口必须是 Pod 里某个容器声明的 TCP `containerPort`（dcgm-exporter 声明了 9400）：服务发现按“容器 × 端口”各出一个目标，只留端口与注解相同的那一个，否则同一个 Pod 会出多个相同的目标，vmagent 反复记错误日志；没声明这个端口的 Pod 不抓。不装 node-exporter 与 kube-state-metrics。kubelet 的服务端证书默认不校验（kubeadm 默认自签）；kubelet 证书由集群 CA 签发时设 `kubelet.caFile=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt`。

GPU 扩展的 dcgm-exporter 在 `matr-ext-gpu` 里带这两个注解（计划 §12.2.6 第 3 条），它的 NetworkPolicy 按 vmagent 的 Pod 标签 `app.kubernetes.io/instance: observability-cluster` 放行抓取（gpu AM-6、GX-15）：**这个标签不能改**，gpu 的 chart 测试 C-7 渲染本 chart 核对。

## 对象

| 对象 | 说明 |
|---|---|
| Deployment `observability-cluster-vmagent` | 1 个副本，`Recreate`；restricted 安全上下文、只读根文件系统；Pod 标签 `app.kubernetes.io/{name: vmagent, instance: observability-cluster}` |
| ServiceAccount `observability-cluster-vmagent` | 中继只放行这个名字 |
| ClusterRole 与 ClusterRoleBinding `observability-cluster:vmagent` | `nodes` get/list/watch、`nodes/metrics` get、`pods` list/watch；没有 `nodes/proxy`，没有 Secret。名字不带 `matr:` 前缀（计划 §12.2.3） |
| ConfigMap `observability-cluster-vmagent-config` | 抓取配置；vmagent 每 30 秒重读（`-promscrape.configCheckInterval`），改了不重启 |
| Secret `observability-cluster-vmagent-auth` | vmagent 自己 8429 端口的基本认证口令，每次渲染随机生成（XK-6：不用 `lookup`）；没有客户端用它 |
| NetworkPolicy `observability-cluster-default-deny` | 命名空间内入站全部拒绝；出站不限（kubelet、apiserver、中继） |

## 主要取值

完整的取值与注释见 [values.yaml](values.yaml)。

| 取值 | 默认 | 说明 |
|---|---|---|
| `matrspace.imageRegistry` | 无（平台注入） | 镜像渲染为 `<它>/docker.io/victoriametrics/vmagent@sha256:…`；空串只给开发安装 |
| `matrspace.imagePullSecrets` | 无（平台注入） | `[{name: matr-registry-pull}]` |
| `matrspace.cluster.type` | 无（平台注入） | 与命名空间一致性的核对 |
| `relay.url` | 空（按命名空间取默认） | 自定义时必须以 `/api/v1/write` 结尾 |
| `relay.audience` / `tokenExpirationSeconds` | `matrspace.com/metrics-relay` / 3600 | 与中继的 `--metrics-relay-audience` 一致 |
| `scrapeInterval` | `30s` | |
| `platformNamespacesRegex` | `^(kube-system\|matr-.*)$` | 抓取范围的边界 |
| `kubelet.caFile` | 空 | 为空时不校验 kubelet 证书 |
| `remoteWrite.*` | `10s`、`2MiB`、`512MB` | 单块须小于中继的 4 MiB 上限 |

## 待补

- 中继本身：网关一侧 X2.5，agent 一侧与 Service `matr-agent-metrics` X2.8。
- 组件行与镜像行：X2.6、X2.11。
- 内核的许可头检查只核对内核与 agent 两个 chart 的 `LICENSE` 副本；本 chart 的副本由 `hack/verify-observability-charts.sh` 核对。
