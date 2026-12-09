# config

kustomize 清单，按 kubebuilder 的目录约定手工搭建（不使用 kubebuilder 本身）。

- `crd/bases/`：由 `make generate` 用 controller-gen 从 `api/...` 生成的内核 CRD（内核六组，含 ops 组的 UpgradePlan、NodeMaintenance、EtcdBackupPolicy、EtcdRestore，RFC 0004 §21），不要手工修改；`make verify` 会检查生成结果与仓库内的一致。已有主机 provider 的 `infrastructure.cluster.x-k8s.io` CRD 归集群生命周期系统扩展，生成到 `providers/host/config/crd/bases/`，不在这里：只纳管的用户可以不装（总体设计 3.2），阶段一由 `matrctl` 单独安装（RFC 0004 §17.2 第 7 步）。
- `samples/`：每个 API 组一两个示例对象，文件名为 `<组>_<版本>_<资源>.yaml`（组取第一段，`infrastructure` 指 `infrastructure.cluster.x-k8s.io`），`spec` 只留空骨架，要补的字段写在各文件开头的 TODO 里，指向定字段的 RFC 章节。`kustomization.yaml` 列出全部示例。
- `rbac/controller-manager/`、`rbac/host-provider/`：由 `make generate` 用 controller-gen 从 `internal/controllers/...` 与 `providers/host/controllers/...` 上的 `+kubebuilder:rbac` 标记生成的 ClusterRole，不要手工修改，`make verify` 同样检查。`make generate` 把 controller-manager 的 `rules` 复制到 `charts/matrspace/files/controller-manager-rules.yaml`，内核 chart 直接使用它，不手写、不用通配。主机 provider 属于集群生命周期系统扩展（RFC 0004 §17.7），部署清单待该扩展的工作线添加。
- 其余子目录在需要时由对应的工作线添加。

开发期在 kind 的 hub 上试用示例（CRD 由平台控制器安装之前先手工装，总体设计 4.6）。先装内核的 CRD；只在需要自建集群时，再装集群生命周期系统扩展的 CRD（RFC 0004 §17.2 第 7 步）：

```sh
make install-crds            # kubectl apply --server-side -f config/crd/bases/
make install-provider-crds   # 只在需要自建集群时：providers/host/config/crd/bases/
bin/kustomize build config/samples | kubectl apply -f -
```

`config/samples` 里 `infrastructure_*` 的两个示例要先装第二步的 CRD。

带命名空间的示例（`Project`、`BundleDeployment`、`UpgradePlan`）写了按设计约定的命名空间（`matr-ws-<企业空间>`、`matr-cluster-<集群名>`、`matr-capi-<集群名>`），要先建好这些命名空间；平时它们由控制器创建。示例里的资源名、范围与命名空间以总体设计第 6 节与四份 RFC 定稿的资源名表为准；字段随实现写定，以 RFC 定稿文本为准。

设计依据：总体设计第 6 节（领域模型与约定：spec/status、conditions、`v1alpha1`）、4.6（CRD 生命周期与存储版本迁移）、10.1；RFC 0001 §14、RFC 0002 §15、RFC 0003 §15、RFC 0004 §21。总体设计 10.1 的仓库结构没有列出本目录，它是 controller-gen 与 kustomize 的惯例落点。
