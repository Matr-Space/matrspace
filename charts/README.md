# charts

| chart | 装在哪里 | 内容 |
|---|---|---|
| [matrspace](matrspace/) | hub | 内核：`matr-apiserver` 与 `matr-controller-manager` 两个 Deployment（含控制台静态资源）。在已有集群上由用户安装；`matrctl` 引导 hub 时也用它安装内核 |
| [matr-agent](matr-agent/) | 每个成员集群的 `matr-system` | 成员集群 agent `matr-agent` |
| [observability](observability/) | hub 的 `matr-ext-observability` | 可观测扩展的 hub 侧：VictoriaMetrics 单节点社区版，指标只经网关的写入代理与固定查询读写（决定 OB-1、OB-7） |
| [observability-cluster](observability-cluster/) | 成员集群的 `matr-ext-observability`；hub 这个集群上是 `matr-ext-observability-cluster` | 可观测扩展的成员集群侧：vmagent，抓取 kubelet 与平台命名空间里带注解的 Pod，经指标中继写到 hub（决定 OB-2、OB-3、OB-8） |

可观测扩展的两个是组件 chart（组件规格 §5.4 的契约），正式安装不用 Helm 命令行，由 `matrctl hub extension install` 与组件安装引擎以 Helm 4 SDK 完成：引擎建命名空间、注入平台取值 `matrspace.*`、跳过 values schema 的校验，所以这两个 chart 的模板自己校验会影响安全与正确性的取值。本地 kind 开发用 `make deploy-observability-dev` 与 `make undeploy-observability-dev`（[`mk/observability.mk`](../mk/observability.mk)），各自的安装前提见 chart 的 README。

- 每个 chart 一个子目录（含 `Chart.yaml`，`apiVersion: v2`，Helm 4 可用）；`make helm-lint` 对每个 chart 子目录执行 `helm lint`，`hack/verify-charts.sh` 另用 `ci/*.yaml` 的各组取值执行 `helm lint --strict` 与 `helm template`。
- 可观测扩展的两个 chart 另有专项检查 `hack/verify-observability-charts.sh`（`make verify-observability-charts`，挂在 `make verify-charts` 上，随 CI 的 `ci-helm` 跑）：渲染结果里没有绕过网关的入口（Service 只有显式的 ClusterIP，NetworkPolicy 默认拒绝，hub 侧唯一的放行是网关到后端），组件 chart 契约逐个对象成立，错误的取值被模板自己拒绝。
- CRD 不放在任何 chart 的 `crds/` 目录里：CRD 由平台控制器安装和升级（总体设计 4.6），原因见 [matrspace/README.md](matrspace/README.md)。
- 用 Helm 装在已有集群上时，内核依赖（内置仓库、cert-manager）由用户自备（总体设计 3.2 交付形态表），内核与 agent 两个 chart 都不安装它们。
- 内核与 agent 两个 chart 的镜像仓库地址经 `global.imageRegistry` 配置，默认为空且必填：为空时渲染失败，既不向公共仓库拉取未发布的镜像名，也不在漏改时去拉节点本机 localhost 上的镜像（这类仓库默认允许明文，能被节点上任何监听 loopback 的进程顶替）。`localhost:5001` 只出现在 `ci/kind-*-values.yaml` 里，供本地 kind 开发（镜像经 `make kind-load` 预载）。
- 组件 chart 的镜像仓库地址是平台注入的 `matrspace.imageRegistry`（镜像渲染为 `<它>/<规范主机>/<路径>@sha256:<digest>`），`values.yaml` 里没有它；空串只给开发安装（`ci/kind-dev-values.yaml`）。
- 默认取值按设计渲染失败（镜像仓库地址；内核 chart 另需网关证书），`hack/verify-charts.sh` 断言这一点，并用 `ci/minimal-values.yaml` 等各组取值检查模板。
- 每个 chart 的目录里各带一份与根目录相同的 `LICENSE`（`helm package` 只打包本目录；`make verify-boilerplate` 核对四份副本）；模板带 `{{- /* */ -}}` 形式的许可头，不进渲染结果。
- 内核与 agent 两个 chart 的发布形态是 OCI chart，随版本元组一起签名并附 SBOM（总体设计 10.2、10.4、4.10）；组件 chart 由签名的版本清单里的行引用，按清单安装。

设计依据：总体设计 3.2（交付形态）、4.6（hub 自身：引导、CRD 生命周期）、10.1。
