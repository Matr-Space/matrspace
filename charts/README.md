# charts

| chart | 装在哪里 | 内容 |
|---|---|---|
| [matrspace](matrspace/) | hub | 内核：`matr-apiserver` 与 `matr-controller-manager` 两个 Deployment（含控制台静态资源）。在已有集群上由用户安装；`matrctl` 引导 hub 时也用它安装内核 |
| [matr-agent](matr-agent/) | 每个成员集群的 `matr-system` | 成员集群 agent `matr-agent` |

- 每个 chart 一个子目录（含 `Chart.yaml`，`apiVersion: v2`，Helm 4 可用）；`make helm-lint` 对每个 chart 子目录执行 `helm lint`，`hack/verify-charts.sh` 另用 `ci/*.yaml` 的各组取值执行 `helm lint --strict` 与 `helm template`。
- CRD 不放在任何 chart 的 `crds/` 目录里：CRD 由平台控制器安装和升级（总体设计 4.6），原因见 [matrspace/README.md](matrspace/README.md)。
- 用 Helm 装在已有集群上时，内核依赖（内置仓库、cert-manager）由用户自备（总体设计 3.2 交付形态表），两个 chart 都不安装它们。
- 镜像仓库地址经 `global.imageRegistry` 配置，默认为空且必填：为空时渲染失败，既不向公共仓库拉取未发布的镜像名，也不在漏改时去拉节点本机 localhost 上的镜像（这类仓库默认允许明文，能被节点上任何监听 loopback 的进程顶替）。`localhost:5001` 只出现在 `ci/kind-*-values.yaml` 里，供本地 kind 开发（镜像经 `make kind-load` 预载）。
- 默认取值按设计渲染失败（镜像仓库地址；内核 chart 另需网关证书），`hack/verify-charts.sh` 断言这一点，并用 `ci/minimal-values.yaml` 等各组取值检查模板。
- 两个 chart 以 OCI chart 发布，目录里各带一份与根目录相同的 `LICENSE`（`helm package` 只打包本目录）；模板带 `{{- /* */ -}}` 形式的许可头，不进渲染结果。
- 发布形态是 OCI chart，随版本元组一起签名并附 SBOM（总体设计 10.2、10.4、4.10）。

设计依据：总体设计 3.2（交付形态）、4.6（hub 自身：引导、CRD 生命周期）、10.1。
