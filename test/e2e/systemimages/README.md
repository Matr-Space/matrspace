# test/e2e/systemimages

出口第 8 条（hub 宕机时系统 Pod 重启、重新调度都不必拉取镜像）的审计与 kind 上的导入试验（实现规格 supplychain §14.3、§20 风险 5；lc §11.2）。

## 文件

| 文件 | 构建约束 | 用途 |
|---|---|---|
| `audit.go` | 无 | 审计规则 `Audit`、hub 与成员集群的规则表、镜像表 `LoadImages`、`crictl images -o json` 的解析 |
| `audit_test.go` | 无 | 规则的单元测试，随 `go test ./...` 运行 |
| `kind_e2e_test.go` | `e2e` | `TestSystemImagesAudit`：审计一个集群；`TestImportImagesOnKindNode`：在 kind 节点上跑 `hostops.ImportImages` |

## 规则

对系统命名空间里每个 Pod 的每个容器（含 init 容器，不含临时容器）：

| 发现 | 含义 |
|---|---|
| `PullPolicyAlways` | 拉取策略是 Always（含按 API 缺省推出的 Always） |
| `NotInManifest` | 镜像对不到版本清单：按 digest 引用时比 `<仓库>@<digest>`，否则比 `<仓库>:<标签>`；经 hub 仓库的 `<前缀>/images/<规范仓库>` 先映射回规范名 |
| `RoleNotAllowed` | 镜像的角色不是这个命名空间允许的（如 member-system 专用的 kube-vip 出现在 hub 的 kube-system） |
| `RunningDigestMismatch` | 容器状态里正在运行的清单 digest 与版本清单不同 |
| `NotOnNode`、`NotPinned` | 要求钉住的命名空间：所在节点的 CRI 视图按 Pod 写的引用解析不到这个镜像，或没有钉住 |
| `DigestRequired`、`NotFromRegistry` | 系统扩展命名空间（`matr-ext-cluster-lifecycle`）：必须按 digest、经 hub 仓库引用；没给仓库前缀时那里的每个容器都记 `NotFromRegistry`（无从核对来源） |
| `NamespaceMissing`、`NamespaceEmpty` | 非可选的系统命名空间不存在或没有 Pod：多半是连错了集群，空结果不能当作通过 |
| `InvalidImageEntry` | 传给 `Audit` 的镜像表里有不合法（名字不是规范的 `<仓库>:<标签>`、digest 或角色不对）或重复的一项；它不参与比对。`LoadImages` 读出的镜像表不会有这一条 |

| 集群 | 命名空间 | 允许的角色 | 钉住 |
|---|---|---|---|
| hub | `kube-system`、`matr-platform` | hub-system | 要求 |
| hub | `matr-system`（可选） | hub-system、member-system | 要求 |
| hub | `matr-ext-cluster-lifecycle`（可选） | hub-extension:cluster-lifecycle | 不要求；按 digest、经 hub 仓库 |
| 成员 | `kube-system`、`matr-system` | member-system | 要求 |

## 运行

```sh
make kind-up
# 导入试验：在 matr-hub 的第一个节点上导入一个现场造的单层镜像两次，核对两个名字都钉住、CRI 按 digest 名解析得到
go test -tags e2e ./test/e2e/systemimages/... -run TestImportImagesOnKindNode -count=1 -v
# 审计：需要镜像表（版本清单导出，JSON 数组，元素 {"ref","digest","roles"}）
MATR_E2E_SYSTEM_IMAGES=<镜像表> MATR_E2E_REGISTRY_PREFIX=<地址>/matrspace \
  go test -tags e2e ./test/e2e/systemimages/... -run TestSystemImagesAudit -count=1 -v
```

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `MATR_E2E_KUBECONFIG_DIR` | `hack/.kube` | 同 `test/e2e` |
| `KUBECTL` | PATH 里的 `kubectl` | 同 `test/e2e` |
| `MATR_E2E_CONTAINER_CLI` | `docker` | 进入 kind 节点用的命令 |
| `MATR_E2E_SYSTEMIMAGES_CLUSTER` | `matr-hub` | 审计或做导入试验的集群 |
| `MATR_E2E_SYSTEMIMAGES_PROFILE` | `hub` | 审计规则：`hub` 或 `member` |
| `MATR_E2E_SYSTEM_IMAGES` | 无 | 镜像表；未设置时审计用例跳过 |
| `MATR_E2E_REGISTRY_PREFIX` | 无 | hub 仓库的 `<地址>/<前缀>`，审计系统扩展命名空间的来源用；`hub` 规则下 `matr-ext-cluster-lifecycle` 有 Pod 而它没设置时，审计用例直接失败 |

## 没做的

- 镜像表的导出：由验过签的版本清单生成，属于 `matrctl`（P2.11）或 P4.3 的 kind 安装路径；这里只读它。kind 默认的系统镜像来自 kind 的节点镜像，不在任何版本清单里，所以没有镜像表时审计跳过而不是失败。
- Pod 在仓库不可达时不拉取就能启动（lc §13.3 的 K0，`TestImportedDigestRefResolves`）：由 X1-3b 在 `test/lifecycle/kind/k0` 做，可以复用这里的 `pushProbeImage` 与 `nodeExec` 的做法。
- kind 节点镜像里的 containerd 不一定是发布元组的 2.3.8；对 2.3.8 的确认在实验室（P1.8 检查点的可选项）。
