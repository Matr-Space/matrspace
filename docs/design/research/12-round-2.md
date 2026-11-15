# 调研 12：第二轮上游事实核实（评审补充项与阶段一相关的未调研领域）

> 2026-11-14 生成。由一个 agent 按[总体设计](../00-overall-design.md)第 14 节第 4 项的清单逐条核对，没有另设复核 agent。
> 只采信一手来源：官方文档、带 tag 的源码、发布说明、提案、厂商文档。每条的核实日期都是 2026-11-14。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以总体设计为准。本文不改动总体设计，也不改动 01–11 号文件。

## 摘要

共 29 条：成立 17，不成立 5，无法核实 7。

- **第一组（评审补充、待核对的上游事实）20 条：成立 13，不成立 2，无法核实 5。** 正文七处“（评审补充，待核对）”全部成立，可以去掉标记；其中三处要补充细节（Cluster API 在 hub 上还保存每台 Machine 的引导数据 Secret，控制面的那份含 CA 私钥；拓扑版本校验可用注解跳过，且不用 ClusterClass 时 KubeadmControlPlane 的准入并不拦调低版本；Table 响应在不带选择器时附带剩余条数）。
- **会改设计的四个发现：**
  1. Envoy Gateway 在 Gateway API Inference Extension 的一致性报告目录里没有条目，“任一通过一致性测试的流量网关”目前不包括默认选型（第 17 条）。
  2. TopoLVM 默认在 Node 对象被删除时删掉该节点上的 PVC 与逻辑卷，与“同机重置重入”直接冲突，须加 `--skip-node-finalize` 才可能入选（第 24 条）。
  3. openEuler 24.03 LTS 的 systemd 以 cgroup v1 为默认层级；银河麒麟 V10 SP3 内核为 4.19.90，统信 V20 为 4.19 / 5.10，华为云欧拉 2.0 为 5.10。四者都不满足 7.1 的宿主要求（第 26、27 条）。
  4. Gateway API v1.7.0 已于 2026-10-29 发布，kgateway v2.5.2 已依赖它；7.5 的“v1.6.x”基线在冻结日要重算（第 20 条）。
- **仍无法核实的 7 条：** Cluster API v1.15 正式版尚未发布；HAMi 没有公布兼容矩阵；Kubeflow Trainer 与 Kueue 不兼容的根因；hami-dra 与 nvidia-dra 能否并存；Agent Router 是否测过 Envoy Gateway v1.10；local-path 与 OpenEBS LocalPV 在同名重入后的表现（上游没有文档，只能实测）；银河麒麟 V11、统信 V25、BC-Linux 等是否满足宿主要求。

方法说明：WebSearch 共用 6 次，全部用于找国产操作系统的厂商文档入口；其余都是用 curl 直接读 GitHub 上带 tag 的源码与文档、kubernetes.io 的文档源文件、NVIDIA 与麒麟、统信的厂商文档。docs.redhat.com 与华为云文档站拒绝 curl，改用浏览器读取。第三组（其余未调研领域）只做了一条和几项顺手可查的版本核对，没做的列在文末。

## 与总体设计标记的对应

总体设计里每个“（评审补充，待核对）”对应的条目：

| 总体设计位置 | 原文要点 | 本文条目 | 结论 |
|---|---|---|---|
| 4.5 控制面端点与高可用 | kubeadm 不支持把初始化时没设端点的单控制面集群事后转成高可用 | 7 | 成立 |
| 4.5 回滚 | 使用 ClusterClass 时准入校验不允许调低拓扑版本 | 5 | 成立 |
| 4.5 etcd 备份与恢复 | 恢复不是 Cluster API 的现成能力 | 2 | 成立 |
| 4.5 节点故障处置 | MachineHealthCheck 的默认修复是删掉不健康的 Machine 再建一台 | 3 | 成立 |
| 4.6 引导 | 同 4.5 的 kubeadm 限制 | 7 | 成立 |
| 4.6 hub 上保存的凭据 | 自建集群的 Cluster API Secret 含集群 CA 私钥与管理员 kubeconfig | 1 | 成立 |
| 4.8 控制台 | Table 响应只有 limit / continue 分页与 label / field selector | 8 | 成立 |

第 14 节第 4 项“评审补充、待核对”清单里标为“未核实”“待核实”的其余各项：CAPKK → 6；v1.15 复核 → 4；Kueue → 9；HAMi 调度组件与 Volcano → 10、11；HAMi 兼容矩阵 → 12；Trainer 与 Kueue → 13；nvidia-dra → 14；hami-dra 并存 → 15；KServe → 16；Envoy Gateway 一致性 → 17；Agent Router → 18；Istio 与 kgateway → 19、20。

## 论断核对

### 第一组：评审补充、待核对的上游事实

#### 1. 【4.6】自建集群在 hub 上的 Cluster API Secret 含集群 CA 私钥与管理员 kubeconfig

**结论：成立**

查到（v1.14.4 源码与文档）：按集群名加后缀命名的 Secret 共六种，`util/secret/consts.go` 里逐一列出。

| Secret 名 | 内容 | 来源 |
|---|---|---|
| `<集群名>-ca` | 集群 CA 证书与私钥 | KubeadmControlPlane 生成，或用户预置 |
| `<集群名>-etcd` | etcd CA 证书与私钥 | 同上 |
| `<集群名>-proxy` | front-proxy CA 证书与私钥 | 同上 |
| `<集群名>-sa` | ServiceAccount 签名密钥对 | 同上 |
| `<集群名>-kubeconfig` | 管理员 kubeconfig。客户端证书的 CN 为 `kubernetes-admin`、组为 `system:masters` | KubeadmControlPlane 生成并轮换 |
| `<集群名>-apiserver-etcd-client` | apiserver 访问外置 etcd 的客户端证书与私钥 | 只在外置 etcd 时由用户提供 |

- 管理员 kubeconfig 的客户端证书有效期一年，剩余不足 6 个月时在调谐中自动重新生成。
- **清单之外还有一类**：每台 Machine 一个引导数据 Secret（类型 `cluster.x-k8s.io/secret`，键 `value`）。控制面机器的引导数据由 `NewCertificatesForInitialControlPlane` / `NewControlPlaneJoinCerts` 得到的证书集合转成文件写入，`AsFiles()` 同时写出证书与私钥。所以每个控制面 Machine 的引导数据 Secret 里都有四份 CA / 密钥对的私钥。worker 的只有 CA 证书。
- 文档提示 CA 轮换“并不简单”，建议用长期 CA 或离线根 CA 加短期中间 CA。
- 未核对：KubeadmControlPlane 用这些 Secret 访问 etcd 的具体方式（本轮没有逐行读控制器代码）。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/secret/consts.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/secret/certificates.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/kubeconfig/kubeconfig.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/bootstrap/kubeadm/reconcilers/kubeadmconfig/kubeadmconfig_controller.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/certs/using-custom-certificates.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/control-plane/kubeadm-control-plane.md>

#### 2. 【4.5】自建集群的 etcd 快照恢复不是 Cluster API（含 KubeadmControlPlane）的现成能力

**结论：成立**

查到：KubeadmControlPlane 提案（v1.14.4 tag）的 Non-Goals 明确列出两条：不处理灾难恢复，例如用 etcd 数据的文件系统或卷快照把控制面从 0 副本恢复；不支持回滚，因为 Kubernetes 的数据存储没有回滚保证，使用者应在做有破坏性的操作前自行备份。v1.14.4 的文档目录里与 etcd 有关的只有外置 etcd 的用法和一份 etcd 数据盘提案，没有备份或恢复的任务文档。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/proposals/20191017-kubeadm-based-control-plane.md>
  - <https://github.com/kubernetes-sigs/cluster-api/tree/v1.14.4/docs/book/src/tasks>

#### 3. 【4.5】MachineHealthCheck 的默认修复是删掉不健康的 Machine、再建一台新的

**结论：成立**

查到（v1.14.4 文档）：原文是“默认情况下，修复一台 Machine 应当触发创建一台新 Machine 来替换出故障的那台，但 provider 可以接入更复杂的外部修复方案”。只有 MachineSet 或 KubeadmControlPlane 拥有的 Machine 才会被修复。与设计有关的细节：

- **Node 对象被删除会立刻触发修复**：文档写明，Machine 对应的 Node 从集群里被移除时，MachineHealthCheck 立即判它不健康并修复。
- **短路默认是关的**：`remediation.triggerIf.unhealthyLessThanOrEqualTo` 默认 100%，即不论集群状态都会修复。
- **控制面修复有前置规则**：集群尚未初始化，或至少有两台控制面；上一次修复已完成；没有带删除时间戳的机器；修复不得破坏 etcd 多数派。KubeadmControlPlane 另有 `maxRetry`、`retryPeriodSeconds`、`minHealthyPeriodSeconds`。
- **跳过修复的开关**：Machine 上的 `cluster.x-k8s.io/skip-remediation` 或 `cluster.x-k8s.io/paused` 注解、MachineHealthCheck 上的 paused 注解、Cluster 的 `spec.paused`。
- 已知限制：etcd leader 所在节点的 kubelet 不工作时修复无法进行（上游 issue #8465 仍在讨论）。
- “语义来自云环境”是评审者的解读，上游文档没有这句话。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/automated-machine-management/healthchecking.md>

#### 4. 【4.5】Cluster API v1.15 正式版的原地更新 hook 响应字段与 beta 一致

**结论：无法核实**（正式版尚未发布）

查到：2026-11-14 最新的标签仍是 v1.15.0-beta.0（2026-11-03）。发布计划为 beta.1 在 11-17（仅在必要时）、rc.0 在 11-24、rc.1 在 12-01、正式版在 2026-12-08。beta.0 的 `inplaceupdate_types.go` 里，`CanUpdateMachineResponse` 与 `CanUpdateMachineSetResponse` 都有 `affectsAvailability`（`*bool`）与 `allowedOperations`（`*[]MachineUpdateOperation`），并内嵌带 `RetryAfterSeconds` 的 `CommonRetryResponse`；hook API 仍在 `v1alpha1`。须在 12-08 之后再核一次。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.15.0-beta.0/api/runtime/hooks/v1alpha1/inplaceupdate_types.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/release/releases/release-1.15.md>
  - <https://github.com/kubernetes-sigs/cluster-api/releases>

#### 5. 【4.5】使用 ClusterClass 时，上游的准入校验不允许调低拓扑版本

**结论：成立**

查到（v1.14.4 `core/webhooks/admission/cluster.go`）：`validateTopologyVersionUpdate` 的注释是“版本只能升高”，调低时返回 `version cannot be decreased from "X" to "Y"`。两点补充：

- **可用注解跳过**：Cluster 上有 `unsafe.topology.cluster.x-k8s.io/disable-update-version-check` 注解时，整段版本校验被跳过，只留一条告警。
- **不用 ClusterClass 时没有这道拦截**：KubeadmControlPlane 的准入（`validateVersion`）只拦“跨两个及以上次版本的升级”，没有对调低版本的判断。所以直接管理 KubeadmControlPlane 时，调低 `spec.version` 在准入层面不会被拒。控制器对降级滚动的实际表现没有查到上游文档或测试，属未验证（第 2 条的 Non-Goals 已写明不支持回滚）。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/core/webhooks/admission/cluster.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/api/core/v1beta2/common_types.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/controlplane/kubeadm/webhooks/admission/kubeadmcontrolplane.go>

#### 6. 【4.5】KubeKey 内置的 CAPKK 仍停在 v1beta1 契约，不支持 v1beta2

**结论：成立**（原为推断，现已查实）

查到（KubeKey v4.0.10，2026-11-13）：`api/capkk/infrastructure` 下只有 `v1beta1` 一个版本目录；`config/capkk/crds` 里 KKMachine 的 CRD 只带 `cluster.x-k8s.io/v1beta1: v1beta1` 这一个契约标签，唯一的版本 `v1beta1` 同时是 served 与 storage；`go.mod` 依赖 `sigs.k8s.io/cluster-api v1.9.2`。v1beta2 契约是 Cluster API v1.11 才引入的（调研 01 第 8 条）。

来源：
  - <https://github.com/kubesphere/kubekey/tree/v4.0.10/api/capkk/infrastructure>
  - <https://github.com/kubesphere/kubekey/blob/v4.0.10/config/capkk/crds/infrastructure.cluster.x-k8s.io_kkmachines.yaml>
  - <https://github.com/kubesphere/kubekey/blob/v4.0.10/go.mod>

#### 7. 【4.5、4.6】kubeadm 不支持把初始化时没设 controlPlaneEndpoint 的单控制面集群事后转成高可用

**结论：成立**

查到：kubeadm 建集群文档的原文是 “Turning a single control plane cluster created without `--control-plane-endpoint` into a highly available cluster is not supported by kubeadm.” 同一节建议：打算日后升级为高可用的单控制面集群，应在 `kubeadm init` 时指定 `--control-plane-endpoint`，取值可以是 DNS 名或负载均衡的 IP；文档给的做法是先让一个自定义 DNS 名指向本节点，日后再改指负载均衡地址。

这一条调研 10 没有收录，本条即为补充记录（10 号文件未改动）。

来源：
  - <https://github.com/kubernetes/website/blob/main/content/en/docs/setup/production-environment/tools/kubeadm/create-cluster-kubeadm.md>
  - <https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/create-cluster-kubeadm/#considerations-about-apiserver-advertise-address-and-controlplaneendpoint>

#### 8. 【4.8】apiserver 的 Table 响应只有原生的 limit / continue 分页与 label / field selector，没有任意列排序、总数与模糊搜索

**结论：成立**

查到（Kubernetes API 概念文档）：

- Table 是内容协商的结果，请求头为 `Accept: application/json;as=Table;g=meta.k8s.io;v=v1`，作用在普通的 list / get 上；没有自定义列定义的资源返回只含 `name` 与 `creationTimestamp` 的默认表。聚合 API 可以不支持 Table，此时返回 406，客户端应同时声明可接受普通 JSON。
- 分页只有 `limit` 与 `continue`；continue 令牌会过期。文档没有定义任何排序参数。
- **总数**：响应的 `remainingItemCount` 是“本次响应之后还剩多少条”，文档说它用于估算集合大小；请求带了 label 或 field selector 时不返回这个字段。所以“无筛选时可估算总数，有筛选时拿不到”。
- **筛选**：field selector 只支持 `=`、`==`、`!=`，可用字段因资源而异（所有资源都支持 `metadata.name` 与 `metadata.namespace`）；CRD 须在 `spec.versions[*].selectableFields` 里声明才可按字段筛选。没有模糊匹配。

来源：
  - <https://github.com/kubernetes/website/blob/main/content/en/docs/reference/using-api/api-concepts.md>
  - <https://kubernetes.io/docs/reference/using-api/api-concepts/#table-fetches>
  - <https://github.com/kubernetes/website/blob/main/content/en/docs/concepts/overview/working-with-objects/field-selectors.md>

#### 9. 【4.3】Kueue 默认不接管没有队列标签的负载，这类负载会直接运行

**结论：成立**

查到（Kueue v0.20.6，2026-11-12）：

- 配置项 `manageJobsWithoutQueueName` 默认 `false`。文档原文：没有 `kueue.x-k8s.io/queue-name` 标签的 Job 不被管理，创建时若未挂起就立刻启动。
- 设为 `true` 后，命中 `managedJobsNamespaceSelector` 的命名空间里，没带队列标签的负载会被挂起，直到补上标签。该选择器的默认值只排除 `kube-system` 与 `kueue-system`。
- **默认队列**：LocalQueueDefaulting 自 v0.17 起为 stable。命名空间里存在名为 `default` 的 LocalQueue 时，没带标签的负载会被自动打上 `kueue.x-k8s.io/queue-name: default`。
- v0.20.6 的默认配置已启用 `pod`、`deployment`、`statefulset`、LeaderWorkerSet、TrainJob 等集成；Kueue 的 webhook 因此会处理所有新建的 Pod，文档建议生产环境用 `managedJobsNamespaceSelector` 限定范围。

来源：
  - <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/site/content/en/docs/reference/kueue-config.v1beta2.md>
  - <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/site/content/en/docs/tasks/manage/enforce_job_management/manage_jobs_without_queue_name.md>
  - <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/site/content/en/docs/tasks/manage/enforce_job_management/setup_default_local_queue.md>
  - <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/config/components/manager/controller_manager_config.yaml>
  - <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/site/content/en/docs/tasks/run/plain_pods.md>

#### 10. 【4.9】HAMi 传统模式与“保留 kube-scheduler”不冲突

**结论：成立**（但集群里会多出第二个 kube-scheduler 实例）

查到（HAMi v2.11.0，2026-11-04）：

- FAQ 原文：HAMi 作为 scheduler extender 与 kube-scheduler 并存，不替换它；MutatingWebhook 只给申请 HAMi 资源的 Pod 设 `schedulerName: hami-scheduler`，其余 Pod 仍走默认调度器。
- chart 的默认值 `scheduler.kubeScheduler.enabled: true`：`hami-scheduler` 的 Pod 里自带一个 kube-scheduler 容器，镜像是 `registry.k8s.io/kube-scheduler`，标签留空时取集群的 Kubernetes 版本，且不会自动按 digest 固定。
- 所以准确的说法是：默认调度器不变；GPU Pod 由 HAMi 自带的第二个 kube-scheduler 实例加 extender 调度。
- 推断：Kueue 的准入发生在调度之前，与由哪个调度器调度无关，两者在机制上不冲突；HAMi 文档没有 Kueue 联用的说明，1.0 的 `hami` + Kueue 组合仍须联测。

来源：
  - <https://github.com/Project-HAMi/website/blob/master/docs/faq/faq.md>
  - <https://github.com/Project-HAMi/HAMi/blob/v2.11.0/charts/hami/values.yaml>

#### 11. 【4.9】HAMi 与 Volcano 组合时要换用 Volcano 一侧的 vGPU 集成

**结论：成立**

查到：HAMi 文档写明，用 volcano-vgpu 时“不需要安装 HAMi”，只装 `volcano-vgpu-device-plugin`（在 HAMi 项目下，基于 NVIDIA device plugin 与 HAMi-core），并在 Volcano 调度器配置里打开 `deviceshare.VGPUEnable`；要求 Volcano 高于 v1.9。资源名随之改变：该插件上报 `volcano.sh/vgpu-number`、`volcano.sh/vgpu-memory`、`volcano.sh/vgpu-cores`，不是 HAMi 的 `nvidia.com/gpu`、`nvidia.com/gpumem`、`nvidia.com/gpucores`。FAQ 称 HAMi 的设备插件与 Volcano vGPU 设备插件“理论上可以并存，但应只用一个”。

推断：从 `hami` 模式换到 Volcano 组合不是换调度器那么简单，设备插件与工作负载里的资源名都要换。

来源：
  - <https://github.com/Project-HAMi/website/blob/master/docs/installation/how-to-use-volcano-vgpu.md>
  - <https://github.com/Project-HAMi/website/blob/master/docs/faq/faq.md>

#### 12. 【4.9、7.5】HAMi v2.11 与 Kubernetes 1.37、containerd 2.x、GPU Operator 26.7 兼容

**结论：无法核实**（上游没有公布兼容矩阵）

查到：

- HAMi 一侧只有下限：安装前提写“Kubernetes 1.23 或更高”，chart 的 `kubeVersion` 为 `>= 1.23.0-0`。v2.11.0 的 `go.mod` 依赖 `k8s.io/api v0.37.2`（说明按 1.37 的客户端库编译，不等于测过）。发布说明里没有 containerd 版本或 GPU Operator 版本的兼容声明。
- HAMi 文档里与 GPU Operator 配合的示例用的是 **v26.3.3**，没有 26.7 的示例。要求关掉 Operator 的设备插件（`devicePlugin.enabled=false`），示例同时设 `cdi.enabled=false` 以配合 HAMi 默认的 `envvar` 注入方式。
- **25.10 及以上的已知故障原因已写进排障文档**：GPU Operator 自 25.10 起默认启用 CDI，且不再把 `nvidia` 运行时设为默认运行时，靠 `NVIDIA_VISIBLE_DEVICES` 取设备的管理容器（含 HAMi 设备插件）必须显式用 `runtimeClassName: nvidia`。处置是设 `devices.nvidia.runtimeClassName=nvidia`，或改用 HAMi 的 `cdi-annotations` 模式。
- NVIDIA 一侧：GPU Operator 26.7.x 是当前唯一“Supported”的版本线，26.3.x 已标为 Deprecated；26.7 验证过 Kubernetes 1.33–1.37 与 containerd 2.0–2.3。
- 所以 HAMi 文档示例停在 NVIDIA 已弃用的版本线上，目标组合仍须按总体设计的安排实测。

来源：
  - <https://github.com/Project-HAMi/website/blob/master/docs/installation/prerequisites.md>
  - <https://github.com/Project-HAMi/website/blob/master/docs/troubleshooting/troubleshooting.md>
  - <https://github.com/Project-HAMi/HAMi/releases/tag/v2.11.0>
  - <https://github.com/Project-HAMi/HAMi/blob/v2.11.0/go.mod>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/platform-support.html>

#### 13. 【4.9】Kubeflow Trainer 与 Kueue 不兼容的记录可以对应到确定的上游版本

**结论：无法核实**（只查到 Kueue 一侧的版本对应，根因与 Trainer 版本未查到）

查到：

- OpenShift AI 3.4 发布说明的已知问题 RHOAIENG-87965：Kubeflow Trainer 与 Red Hat build of Kueue 1.4 及以上不兼容，Trainer 本身仍可用，但与 Kueue 的集成失效；规避办法是停在 1.3。说明里没有写原因，也没有写上游版本。
- 下游 operator 仓库（openshift/kueue-operator）的分支给出了对应关系：`release-1.3` 的 `go.mod` 依赖上游 Kueue v0.15.0（JobSet v0.10.1），`release-1.4` 依赖 Kueue v0.18.1（JobSet v0.12.0），其 README 的版本表也写 1.4.x 对应 Kueue 0.18.z。
- 上游 Kueue 各版本编译时依赖的 Trainer：v0.15.0 用 trainer v2.1.0，v0.18.1 用 v2.2.1 的预发布提交，v0.20.6 用 2026-09-10 的主干提交（介于 v2.3.0 与 v2.4.0 之间）并依赖 JobSet v0.12.0；而 Trainer v2.4.0 依赖 JobSet v0.13.0。
- 推断：不兼容出现在上游 Kueue 0.15 到 0.18 之间、TrainJob 集成所依赖的 Trainer API 换代的区间。OpenShift AI 3.4 捆绑的 Trainer 对应哪个上游版本没有查。

来源：
  - <https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.4/html-single/release_notes/index>
  - <https://github.com/openshift/kueue-operator/blob/release-1.4/README.md>
  - <https://github.com/openshift/kueue-operator/blob/release-1.4/go.mod>
  - <https://github.com/openshift/kueue-operator/blob/release-1.3/go.mod>
  - <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/go.mod>
  - <https://github.com/kubeflow/trainer/blob/v2.4.0/go.mod>

#### 14. 【4.9】nvidia-dra 对整卡与已有 MIG 设备，上游已正式支持

**结论：成立**（限经 GPU Operator 的 GPUCluster 托管；驱动仓库 README 的说法仍与之矛盾）

查到：

- NVIDIA GPU Operator 文档的“DRA 驱动能力成熟度”表：ComputeDomains 为 Generally Available；**整卡与已有 MIG 设备的分配为 Generally Available，且始终启用**；ConsumableShares、DynamicMIG、MPSSupport、TimeSlicingSettings 等为 Alpha、默认关闭。表下注明以 DRA 驱动 v0.5.1 的特性门定义为准。前提是 Kubernetes v1.34.2 及以上、驱动 580 及以上、运行时已配好 CDI、集群里没有 ClusterPolicy。
- 驱动仓库的 README（v0.5.1 tag 与 main）仍写 GPU 分配功能“尚未正式支持”，Helm chart 默认关闭 GPU kubelet 插件；独立安装须加 `gpuResourcesEnabledOverride=true`。
- 两处说法在 2026-11-14 仍不一致。调研 07 第 6 条已记录这一矛盾，本轮结果相同。总体设计“承诺前在目标版本上实测”的安排不变。

来源：
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/dra-intro-install.html>
  - <https://github.com/kubernetes-sigs/dra-driver-nvidia-gpu/blob/v0.5.1/README.md>
  - <https://github.com/kubernetes-sigs/dra-driver-nvidia-gpu/blob/v0.5.1/site/content/docs/install.md>

#### 15. 【4.9】hami-dra 与 nvidia-dra 不能并存（总体设计里是推断）

**结论：无法核实**（上游没有并存或互斥的说明）

查到：HAMi-DRA（chart `hami-dra-0.2.4`，2026-11-12）自带一个面向 NVIDIA 设备的 DRA kubelet 插件 DaemonSet（镜像 `projecthami/k8s-dra-driver:v0.1.1`，默认调度到带 `gpu=on` 标签的节点），驱动名与 DeviceClass 都是 `hami-core-gpu.project-hami.io`；NVIDIA 驱动的是 `gpu.nvidia.com`。两者名字不同，注册上不会撞名。HAMi-DRA 的 README 与 HAMi 网站的安装文档都没有提到与 NVIDIA DRA 驱动同装的情形。

推断：两个驱动会各自为同一批物理 GPU 发布 ResourceSlice，互不知道对方的分配，同节点并存有重复分配的风险。总体设计“先按互斥处理”的做法可以保留。

来源：
  - <https://github.com/Project-HAMi/HAMi-DRA/blob/main/README.md>
  - <https://github.com/Project-HAMi/HAMi-DRA/blob/main/charts/hami-dra/values.yaml>
  - <https://github.com/Project-HAMi/HAMi-DRA/blob/main/charts/hami-dra/templates/hami-dra-driver/deviceclass.yaml>
  - <https://github.com/kubernetes-sigs/dra-driver-nvidia-gpu/blob/v0.5.1/deployments/helm/dra-driver-nvidia-gpu/templates/deviceclass-gpu.yaml>

#### 16. 【4.9】KServe InferenceService 已过 alpha，且有不依赖 Knative 与 Istio 的部署方式

**结论：成立**

查到（KServe v0.21.0，2026-10-12）：

- **稳定级别**：`pkg/apis/serving` 下有 `v1alpha1`、`v1alpha2`、`v1beta1` 三个版本目录，InferenceService 在 `serving.kserve.io/v1beta1`。它是 beta 版本的 API，不是 v1；没有查到 KServe 对 v1beta1 的书面兼容性承诺（未做穷尽查找）。
- **Standard 模式**（原 RawDeployment）的必需依赖只有两项：cert-manager（依赖页写 v1.17.0 及以上，部署指南写最低 1.15.0；也可以改用自签证书脚本）和一个网络控制器（推荐 Gateway API，Ingress 仍支持）。要求 Kubernetes 1.32 及以上。KEDA 可选。HTTP 请求的缩容到零在 Standard 模式下不支持。文档称 Standard 模式是生成式推理的推荐方式。
- **Knative 模式**才需要 Knative Serving 与 Istio。
- **版本偏差**：v0.21.0 的 `kserve-deps.env` 固定的依赖是 Envoy Gateway v1.8.1、Envoy AI Gateway v1.1.0、Gateway API v1.5.1、GIE v1.5.0、LWS v0.8.0、llm-d router v0.10.0、KEDA 2.20.2。这些低于 7.5 的基线（Gateway API v1.6.x、Envoy Gateway v1.10）。部署指南正文还写“KServe 实现的是 Gateway API 1.2.1”。
- 未核对：vLLM 运行时所需的镜像清单（离线制品要收哪些镜像）。

来源：
  - <https://github.com/kserve/kserve/tree/v0.21.0/pkg/apis/serving>
  - <https://github.com/kserve/website/blob/main/docs/install/dependencies.md>
  - <https://github.com/kserve/website/blob/main/docs/admin-guide/kubernetes-deployment.md>
  - <https://github.com/kserve/kserve/blob/v0.21.0/kserve-deps.env>

#### 17. 【4.9】Envoy Gateway 通过了 Gateway API Inference Extension 的一致性测试

**结论：不成立**（上游报告目录里没有 Envoy Gateway）

查到（GIE v1.6.2 tag 与 main 的 `conformance/reports`）：

- 没有 Envoy Gateway 的目录。与 Envoy 有关的只有一份 Envoy AI Gateway（现名 Agent Router）的报告，针对 GIE **v0.5.1**，实现版本写的是 “latest”，日期 2025-08-15；v1.x 各版本下没有它的报告。
- main 分支（2026-11-14）各版本下有报告的实现：v1.6.0 有 agentgateway 与 NGINX Gateway Fabric（2.7.0、2.8.0）；v1.5.0 有 Istio 1.30.1、NGINX Gateway Fabric 2.6.0、阿里云 ACK Gateway；v1.4.0 有 agentgateway、Higress 2.2.4、NGINX Gateway Fabric 2.5.0；kgateway 的最新报告停在 v1.0.2。v1.6.2 tag 的目录止于 v1.5.0，其余是之后补交的。
- GIE 文档的“网关实现”页（v1.6.2）列为一致的实现是 Istio、Agentgateway、NGINX Gateway Fabric。
- 没有核对 Envoy Gateway 自身是否实现了 InferencePool：只看了 v1.10.0 源码树的路径名，里面没有带 inference 字样的文档或目录，未读代码。

来源：
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/tree/v1.6.2/conformance/reports>
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/tree/main/conformance/reports>
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/blob/v1.6.2/conformance/reports/v0.5.1/gateway/envoy-ai-gateway/aigw-latest-report.yaml>
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/blob/v1.6.2/site-src/implementations/gateways.md>

#### 18. 【7.5】Agent Router v1.2.x 支持 Envoy Gateway v1.10

**结论：无法核实**

查到（Agent Router v1.2.1，2026-11-06）：兼容矩阵里 v1.2.x 一行写的是 Envoy Gateway “v1.9.2+（Envoy Proxy v1.39.x）”、Kubernetes v1.32+、Gateway API v1.6.1、GIE v1.6.2。矩阵下注明“兼容”指这些具体组合经过测试，其他版本可能可用但不受官方支持。`go.mod` 固定在 `envoyproxy/gateway v1.9.2`。Envoy Gateway v1.10.0 与 Agent Router v1.2.1 同在 2026-11-06 发布，矩阵没有单列 v1.10，也没有说明“v1.9.2+”是否包含它。

来源：
  - <https://github.com/envoyproxy/ai-gateway/blob/v1.2.1/site/docs/compatibility.md>
  - <https://github.com/envoyproxy/ai-gateway/blob/v1.2.1/go.mod>
  - <https://github.com/envoyproxy/gateway/releases/tag/v1.10.0>

#### 19. 【7.5】Istio 1.32 对齐 Gateway API v1.6.x

**结论：成立**

查到：Istio 1.32.0（2026-11-09）的 `go.mod` 依赖 `sigs.k8s.io/gateway-api v1.6.1` 与 `gateway-api-inference-extension v1.5.0`。这是依赖版本，没有另查 Istio 文档里的支持声明。作为对照，Envoy Gateway v1.10.0 的 `go.mod` 同样是 v1.6.1。

来源：
  - <https://github.com/istio/istio/blob/1.32.0/go.mod>
  - <https://github.com/envoyproxy/gateway/blob/v1.10.0/go.mod>

#### 20. 【7.5】kgateway 2.5 对齐 Gateway API v1.6.x

**结论：不成立**

查到：kgateway v2.5.2（2026-11-13）的 `go.mod` 依赖 `sigs.k8s.io/gateway-api v1.7.0`。**Gateway API v1.7.0 已于 2026-10-29 发布**，总体设计 7.5 写的基线“v1.6.x”在 2026-11-14 已不是最新的次版本。本轮没有核对 v1.7.0 的 Standard channel 改了什么，也没有核对 kgateway 文档里的支持声明。

来源：
  - <https://github.com/kgateway-dev/kgateway/blob/v2.5.2/go.mod>
  - <https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.7.0>

### 第二组：与阶段一有关的未调研领域

#### 21. 【4.6】KMS v2 可作为 hub 凭据静态加密的机制

**结论：成立**（机制成熟；用哪个 KMS 插件没有现成答案）

查到（Kubernetes 文档）：

- KMS v2 自 v1.29 起 stable；KMS v1 自 v1.28 弃用、v1.29 起默认关闭。
- 静态加密由 apiserver 的 `EncryptionConfiguration` 配置，默认的 `identity` 不加密。各 provider 的比较表：`aescbc` 标为弱、不建议使用；`aesgcm` 只在有自动轮换时才建议；`secretbox` 与两者一样，**密钥材料放在控制面主机上的配置文件里**（“Key material accessible from control plane host”）；`kms v2` 标为最强，采用信封加密，每个 apiserver 一个数据密钥，数据密钥由 KMS 里的主密钥加密。
- KMS 插件是 apiserver 通过 UNIX 域套接字访问的 gRPC 服务，部署在控制面主机上。文档对插件的指引是“向你的云厂商查询”，没有给出面向离线裸机的现成插件。
- 加密范围可以包含 CRD 定义的资源（要求 v1.26 及以上）。
- etcd 自己不加密落盘数据（etcd 文档的常见问题原文：“No”，建议由客户端加密或用 dm-crypt 一类的底层手段）。所以 etcd 快照里，没有列进加密配置的资源是明文。

推断：对总体设计的含义有三条。(1) 凭据清单里的东西不全是 Secret，签名密钥与令牌类对象若落在 CRD 里，要把这些 CRD 也列进加密配置。(2) 用本地密钥的 provider 时，密钥与 etcd 数据在同一台主机上，只能防“只拿到快照”的情形。(3) 用 KMS v2 就要回答主密钥放在哪里：离线裸机没有云 KMS，需要选一个第三方插件或自己实现，候选没有调研。

来源：
  - <https://github.com/kubernetes/website/blob/main/content/en/docs/tasks/administer-cluster/kms-provider.md>
  - <https://github.com/kubernetes/website/blob/main/content/en/docs/tasks/administer-cluster/encrypt-data.md>
  - <https://github.com/etcd-io/website/blob/main/content/en/docs/v3.6/op-guide/security.md>

#### 22. 【4.10】zot 能满足内置仓库的访问控制要求（TLS、认证、节点只读凭据、用户内容与平台制品写隔离）

**结论：成立**（按文档；未实测）

查到（zot v2.1.23，2026-11-02，文档站源文件）：

- **TLS**：支持 TLS 与双向 TLS；配置 `cacert` 即启用 mTLS，可从客户端证书的 CN 或 SAN 提取身份。
- **认证**：htpasswd、LDAP、OpenID / OAuth2、API key、bearer（含 OIDC 工作负载身份，例如 Kubernetes ServiceAccount 令牌），可以组合使用。kubelet 可经 `imagePullSecret` 走 token 服务流程。
- **授权**：`accessControl.repositories` 按仓库路径（支持 `*` 与 `**` 通配）配置策略，动作有 `read`、`create`、`update`、`delete`，可授予用户或组；另有 `defaultPolicy`（已认证但未命中的用户）、`anonymousPolicy`（未认证）与全局的 `adminPolicy`。一个路径命中多条时取最长（最具体）的那条。
- 对应到设计的两项要求：**节点只读凭据** = 只授 `read` 的用户或组；**写隔离** = 平台制品与用户内容放在不同路径前缀下，各配各的策略。自 v2.1.23 起路径模式支持 `${username}`。
- 两个要注意的点：传统 bearer 令牌的权限写在令牌的 `access` 声明里，**绕过 `accessControl`**，要做路径级隔离就不能用这种模式；`adminPolicy` 覆盖所有策略，管理员身份对全部仓库有权。
- 未核实：引导期以 systemd 运行时这些配置的实际表现；策略热更新。

来源：
  - <https://github.com/project-zot/project-zot.github.io/blob/main/docs/articles/authn-authz.md>
  - <https://github.com/project-zot/zot/releases/tag/v2.1.23>

#### 23. 【4.10、7.5】zot 能存取 cosign v3 bundle，内置校验能识别它

**结论：成立**（按文档与源码；同步与无密钥校验未核实）

查到：

- 文档有专门一节“Cosign v3 Sigstore bundles”：zot 识别 cosign v3 产生的 Sigstore bundle，制品类型 `application/vnd.dev.sigstore.bundle.v0.3+json`，经 **OCI referrers API** 发现，与旧式 cosign 签名一起进入签名校验与搜索元数据；校验用上传的 cosign 公钥，不需要额外配置。
- 版本：v2.1.17（2026-05-18）加入 cosign bundle 支持；v2.1.21（2026-09-06）的发布说明有 “add recognization of sigstore v3 bundles”（#4307）；v2.1.22 起 cosign 的 attestation 按 referrer 处理、不算签名。所以内置仓库的版本下限应是 v2.1.21，建议 v2.1.22 及以上。
- 源码（v2.1.23 `pkg/extensions/imagetrust/cosign.go`）：`verifyCosignBundleSignature` 用 sigstore-go 解析 bundle，按上传的公钥逐个验证。只看到基于公钥的路径，没有看到按证书身份（无密钥签名）的校验。
- 同步：镜像文档称 sync 会同步“OCI 镜像及相应的制品”，源码有 `pkg/extensions/sync/referrers.go`；另有 `onlySigned` 与 `syncLegacyCosignTags` 两个开关。同步是否完整带走 v3 bundle 与子制品没有逐行核对。
- 这一条不替代 11.1 第 10 项的实测，但把它的预期从“未知”变成了“上游声称支持”。

来源：
  - <https://github.com/project-zot/project-zot.github.io/blob/main/docs/articles/verifying-signatures.md>
  - <https://github.com/project-zot/zot/blob/v2.1.23/pkg/extensions/imagetrust/cosign.go>
  - <https://github.com/project-zot/zot/releases/tag/v2.1.21>
  - <https://github.com/project-zot/project-zot.github.io/blob/main/docs/articles/mirroring.md>

#### 24. 【4.5】TopoLVM 在 Node 对象被删除、同名重入后，原有卷仍可挂载

**结论：不成立**（默认配置下卷会被删掉）

查到（TopoLVM v0.42.1，2026-11-05）：

- `topolvm-controller` 文档：“控制器会清理与正在删除的 Node 关联的全部 PVC 与 LogicalVolume”，为此给 Node 加 `topolvm.io/node` finalizer。
- 节点维护文档把这当作“节点退役”的标准流程：`kubectl drain` → `kubectl delete node` → TopoLVM 删除该节点上的 PVC → StatefulSet 控制器把 Pod 与 PVC 重建到别的节点。重启节点则只 drain 不删 Node。
- 可以关掉：`--skip-node-finalize`（默认 `false`）。关掉后，文档说被删节点的 PVC 与 LogicalVolume 资源“须由集群管理员手工删除”；没有说同名节点重新加入后这些资源能否继续使用。

推断：Cluster API 删除 Machine 时会删除 Node 对象，所以默认配置的 TopoLVM 与“同机重置重入”不相容，每次升级都会删掉该节点的本地卷数据。入选的前提是 `--skip-node-finalize`，并实测重入后 LogicalVolume 与 PV 仍能对上。

来源：
  - <https://github.com/topolvm/topolvm/blob/v0.42.1/docs/topolvm-controller.md>
  - <https://github.com/topolvm/topolvm/blob/v0.42.1/docs/node-maintenance.md>
  - <https://github.com/topolvm/topolvm/blob/v0.42.1/docs/design.md>

#### 25. 【4.5】local-path-provisioner 与 OpenEBS LocalPV 在 Node 对象被删除、同名重入后，原有卷仍可挂载

**结论：无法核实**（上游没有描述这一情形，须实测）

查到的只是机制，不是结论：

- **local-path-provisioner v0.0.37**（2026-08-05）：PV 默认用 `kubernetes.io/hostname` 标签做节点亲和；README 提到主机名不稳定的环境可用 StorageClass 参数 `nodeAffinityKey` 换成别的标签。数据目录在宿主机上（示例为 `/opt/local-path-provisioner`），子目录默认按 PV 名、命名空间与 PVC 名命名。README 没有任何针对 Node 被删除的处理说明。
- **OpenEBS LocalPV Hostpath**（dynamic-localpv-provisioner v4.6.0）：同样默认用 `kubernetes.io/hostname` 标识节点，可用 `NodeAffinityLabels` 换成自定义标签。
- **OpenEBS LocalPV-LVM v1.10.1**：默认拓扑键是 `openebs.io/nodename`。节点代理为每个节点创建的 LVMNode 资源带有指向 Node 对象的 ownerReference（按 Node 的 UID），Node 被删除后它会被垃圾回收，重入后由节点代理重建。
- 推断：前两个按主机名标签做亲和，同名重入后标签值不变，卷目录只要被“重入”的清理语义保留下来，理论上能继续挂载；LocalPV-LVM 多一层按 Node UID 绑定的资源，风险更高。三者都要按 4.5 不变量第 4 条实测。

来源：
  - <https://github.com/rancher/local-path-provisioner/blob/master/README.md>
  - <https://github.com/openebs/dynamic-localpv-provisioner/blob/v4.6.0/docs/tutorials/hostpath/nodeaffinitylabels.md>
  - <https://github.com/openebs/lvm-localpv/blob/v1.10.1/pkg/mgmt/lvmnode/start.go>
  - <https://github.com/openebs/lvm-localpv/blob/v1.10.1/docs/faq.md>

#### 26. 【7.4】银河麒麟 V10 SP3、统信 V20、华为云欧拉 2.0 满足“cgroup v2 + 内核 ≥ 5.13”

**结论：不成立**（内核版本不够，与 cgroup 无关）

查到：

- 麒麟软件的《银河麒麟高级服务器操作系统 V10 SP3 2403 版本发布说明》（2024-03）技术参数表：内核版本 **4.19.90**，glibc 2.28，GCC 7.3.0。
- 统信的《统信服务器操作系统 V20 白皮书（2024 年版）》指标表：核心版本 **Linux Kernel 4.19 LTS / 5.10 LTS**。统信官网 2025-03-17 的文章称，上榜安全可靠测评的统信服务器操作系统 V20 是 4.19 内核。
- 华为云欧拉（Huawei Cloud EulerOS）产品功能页（2026-02-12 更新）：HCE 2.0 使用 **Linux 内核 5.10**。
- 三者的内核都低于 5.13。这些文件都没有写默认的 cgroup 层级。

来源：
  - <https://www.kylinos.cn/upload/1/kycms/20250617/1934912227485257728.pdf>
  - <https://uniontech.com/uploads/files/2024/0605/JVVUElD2AJOSZrrCSNllpHjozZGWksaJ5a64zXFj.pdf>
  - <https://www.uniontech.com/m/news-info/2435.html>
  - <https://support.huaweicloud.com/intl/en-us/productdesc-hce/hce_01_0004.html>

#### 27. 【7.4】openEuler 24.03 LTS 默认使用 cgroup v2

**结论：不成立**（默认是 cgroup v1）

查到：

- openEuler 的 systemd 软件包源码（src-openeuler/systemd，`openEuler-24.03-LTS` 分支，systemd 255）的构建参数是 `-Ddefault-hierarchy=legacy`，即默认挂 cgroup v1；22.03 LTS SP4 分支相同。（24.03 LTS SP2 分支取回的文件与 24.03 LTS 的逐字节相同，未进一步确认是否取到了正确的分支。）
- 官方的 iSulad 文档给出的切换方法是在内核启动参数里加 `cgroup_no_v1=all` 并重启，之后用 `mount | grep cgroup` 确认。
- 内核为 6.6（24.03 LTS 技术白皮书），白皮书把 cgroup v2 列为内核特性，但没有说它是默认。

推断：欧拉系主机要满足 7.1 的宿主要求，须改内核启动参数并重启。按 1.7 与 7.2 的口径，这属于改动宿主机，预检应当拒绝并给出指引，而不是替用户改。名录内的欧拉系衍生版是否沿用这个默认值，要逐个查（见下一条）。

来源：
  - <https://gitee.com/src-openeuler/systemd/blob/openEuler-24.03-LTS/systemd.spec>
  - <https://docs.openeuler.org/en/docs/24.03_LTS/docs/Container/iSulad_support_for_cgroup_v2.html>
  - <https://www.openeuler.org/whitepaper/en/openEuler%2024.03%20LTS%20Technical%20White%20Paper.pdf>

#### 28. 【7.4】银河麒麟 V11、统信 V25、BC-Linux 满足“cgroup v2 + 内核 ≥ 5.13”

**结论：无法核实**

查到：

- **银河麒麟高级服务器操作系统 V11**：版本发布说明与产品白皮书（2025-07）写内核 6.6.0、glibc 2.38、GCC 12.3.1。内核达标；两份文件都没有提默认的 cgroup 层级。
- **统信服务器操作系统 V25**：统信官网文章称研发重心已转向 6.6 内核的产品；服务器版 V25 的下载页是脚本渲染的，没有读到内容，内核版本未从一手页面确认。
- **华为云欧拉 2.0 之后的版本**：功能页的写法是“HCE 2.0 使用 5.10 内核”，是否有更高内核的版本没有查。
- **BC-Linux**：没有查。
- 安全可靠测评名录里各系统上榜的具体版本，本轮没有对照公告原文。

来源：
  - <https://www.kylinos.cn/issueNote/serverNote/2066705970141257729.html>
  - <https://www.kylinos.cn/upload/1/kycms/20250825/1959820090700005376.pdf>
  - <https://www.uniontech.com/m/news-info/2435.html>

### 第三组：其余（只做了一条）

#### 29. 【第 5 节】VictoriaMetrics 社区版不提供降采样与备份管理器

**结论：成立**

查到：VictoriaMetrics 的企业版功能页把降采样与“备份自动化”（vmbackupmanager）列为企业版功能。`vmbackup` 的文档写“如果运行的是企业版，还可以用建立在 vmbackup 之上的 vmbackupmanager”，即 `vmbackup` / `vmrestore` 本身在社区版可用。降采样的替代做法（例如流式聚合或记录规则）没有调研。

来源：
  - <https://github.com/VictoriaMetrics/VictoriaMetrics/blob/master/docs/victoriametrics/enterprise.md>
  - <https://github.com/VictoriaMetrics/VictoriaMetrics/blob/master/docs/victoriametrics/vmbackup.md>

## 建议

1. **（把握：高）** 4.6 的凭据清单补一行“每台 Machine 的引导数据 Secret”，并在已有主机 provider 的 RFC 里写明它的生命周期：机器引导完成后能否删除或清空，谁来做。
   - 理由：控制面机器的这份 Secret 含四份 CA / 密钥对的私钥（第 1 条），数量随机器数增长，是清单里目前没有的一类。上游是否在引导后清理它，本轮没有核对。
2. **（把握：高）** 把“Node 对象被删除会立即触发 MachineHealthCheck 修复”写进 4.5 的节点故障处置与单控制面就地升级的设计约束：凡是会让 Node 对象短暂消失而 Machine 仍在的流程，先给 Machine 打 `cluster.x-k8s.io/skip-remediation` 或暂停。开启自动修复的池要显式设 `unhealthyLessThanOrEqualTo`。
   - 理由：第 3 条。短路默认是 100%，等于没有上限；总体设计要的“不健康数量上限”不是默认行为。
3. **（把握：高）** 存储候选里，TopoLVM 只有在加 `--skip-node-finalize` 并通过重入测试后才可保留；默认模板在测试通过前只用按主机名亲和的 local-path 或 OpenEBS LocalPV Hostpath。
   - 理由：第 24、25 条。TopoLVM 的默认行为是确定的数据丢失；另两个只是“没有文档”，机制上没有看到会主动删卷的逻辑（后半句是推断）。
4. **（把握：中）** 1.0 之后的推理目标形态里，“默认流量网关”不要预设为 Envoy Gateway。在原型里从有当前版本一致性报告的实现（Istio、NGINX Gateway Fabric、agentgateway）中选，或向 Envoy Gateway / Agent Router 上游确认计划。
   - 理由：第 17 条。GIE v1.x 下没有 Envoy Gateway 与 Agent Router 的报告。
5. **（把握：中）** GPU 项目的命名空间由平台统一处理“不经队列提交”的负载：要么在平台管理的命名空间上启用 `manageJobsWithoutQueueName` 加 `managedJobsNamespaceSelector`，要么给每个环境命名空间建名为 `default` 的 LocalQueue。ResourceQuota 兜底照旧保留。
   - 理由：第 9 条。Kueue 默认放行没带标签的负载，只靠 ResourceQuota 时这类负载不排队、不计入队列配额。选哪种是产品决定：前者会挂起漏打标签的负载，后者让它们自动进默认队列。
6. **（把握：中）** `gpu` 离线包的清单里写明 HAMi 需要与集群同版本的 `kube-scheduler` 镜像，并在 chart 值里按 digest 固定；`hami` 模式默认设 `devices.nvidia.runtimeClassName=nvidia`（或采用 CDI 模式），作为版本元组联测的起点配置。
   - 理由：第 10、12 条。HAMi 的 chart 默认从 `registry.k8s.io` 拉 kube-scheduler 且不固定 digest；GPU Operator 25.10 以后的故障原因上游已有明确处置。起点配置是否足够仍要实测。
7. **（把握：中）** hub 静态加密的方案在 RFC 里分两步写：阶段一出口前至少做到“加密配置覆盖 Secret 与保存凭据的 CRD，密钥与快照分开存放”；主密钥的归宿（KMS v2 插件的选型或自研）单列一项调研。
   - 理由：第 21 条。机制本身成熟，缺的是离线裸机可用的 KMS 插件，这不是读文档能定的。
8. **（把握：高）** 7.4 改写为：名录内的系统按版本分三类——内核不达标（麒麟 V10 SP3、统信 V20、华为云欧拉 2.0）只能纳管；内核达标但默认 cgroup v1（openEuler 24.03 系）须用户先切换；内核达标、cgroup 默认值待查（麒麟 V11），其余（统信 V25、BC-Linux 等）待查。
   - 理由：第 26–28 条。“国产操作系统里先做欧拉系”的前提（满足 7.1）在默认安装下不成立。

## 未决问题

- Cluster API v1.15.0 正式版（计划 2026-12-08）发布后，复核原地更新 hook 的响应字段（第 4 条）。
- 不使用 ClusterClass、直接调低 KubeadmControlPlane 的 `spec.version` 时，控制器的实际行为（第 5 条）；“按旧版本重入”仍由 11.1 第 1 项回答。
- 引导数据 Secret 在机器引导完成后是否被上游清理（第 1 条）。
- HAMi v2.11 在阶段一目标版本元组上的实测（第 12 条）；HAMi 与 Kueue 联用没有上游文档（第 10 条）。
- Kubeflow Trainer 与 Kueue 不兼容的上游根因，以及 Kueue v0.20.x、Trainer v2.4.0、JobSet v0.13.0 这一组合能否联用（第 13 条）。
- Agent Router 的“v1.9.2+”是否包含 Envoy Gateway v1.10（第 18 条）。
- Gateway API v1.7.0 相对 v1.6 在 Standard channel 的变化，以及各实现的跟进情况（第 20 条）。
- 离线裸机可用的 KMS v2 插件候选（第 21 条）。
- zot 的同步是否完整带走 cosign v3 bundle 与子制品；内置校验是否支持按证书身份校验（第 23 条）。
- 银河麒麟 V11 的默认 cgroup 层级；统信 V25、BC-Linux、华为云欧拉 2.0 之后版本的内核与 cgroup；名录里各系统上榜的具体版本（第 28 条）。

## 没有做的项

以下是第 14 节第 4 项“未调研的领域”里本轮没有核对的。括号里是顺手取到的版本信息，仅供下一轮起步，不是调研结论。

- 安全与身份：签名密钥的轮换；工具结果里的不可信文本诱导 AI Agent 的防护做法。
- 扩展：扩展后端的最小权限模型（权限申明的格式与强制方式）。
- 集群生命周期：ClusterClass 与已有主机 provider、原地更新扩展的配合。MachineHealthCheck 在已有主机上的补救语义只核对了上游默认行为（第 3 条），没有查外部修复模板一类的替代机制。
- 租户：软隔离复用 Capsule 还是自研（Capsule 最新为 v0.15.2，2026-10-26）。
- 操作系统：BC-Linux 完全没查；其余见第 28 条。
- 可观测：VictoriaMetrics 社区版降采样的替代做法；Perses 看板格式的稳定性（最新为 0.55.1，2026-11-02，仍是 0.x）。
- 供应链与许可：离线软件源中发行版软件包的再分发条件。
- 市场与商业：竞品开放式检索；1.3 中 KubeSphere 历史描述的核实；同类厂商订阅的计价口径与次版本节奏。
- 控制台：TanStack 系列、Monaco、xterm.js 的选型（npm 上的最新版本：`@tanstack/react-query` 5.107.1、`@tanstack/react-table` 9.3.1、`@tanstack/react-router` 1.170.46、`monaco-editor` 0.57.0、`@xterm/xterm` 6.0.0，许可证均为 MIT）。
- 范围：渐进发布（Argo Rollouts v1.10.2，2026-11-04；Flagger v1.45.0，2026-09-01）、扫描与基线工具（Trivy v0.76.2；kube-bench v0.16.0）、虚拟化（KubeVirt v1.10.0-rc.1 已出，稳定版号未查）、DevOps 是否进路线图。

## 总体设计需要修改的地方

按章节顺序。“去掉标记”指去掉“（评审补充，待核对）”或“未核实”“待核实”的字样，并把依据指向本文的条目。

| # | 章节 | 现在的写法 | 建议的改法 | 依据 |
|---|---|---|---|---|
| 1 | 4.3 GPU 配额 | “Kueue 对这类负载的默认行为需核实后写明” | 写明：Kueue 默认不管理没带队列标签的负载，它们直接运行、不计入队列配额。再写平台的处理方式（建议 5 的两种做法选一），ResourceQuota 仍作硬上限 | 第 9 条 |
| 2 | 4.5 控制面端点与高可用 | kubeadm 限制标为待核对 | 去掉标记 | 第 7 条 |
| 3 | 4.5 升级，“原地更新的边界” | “v1.15 正式版发布后复核” | 保留。可补一句：v1.15.0-beta.0 里 `affectsAvailability` 与 `allowedOperations` 已在两个 CanUpdate 响应中 | 第 4 条 |
| 4 | 4.5 已有主机 provider | CAPKK “据此推断仍停在 v1beta1 契约（对 v1beta2 的支持未核实）” | 改为已查实：CRD 只带 v1beta1 契约标签，API 只有 v1beta1 | 第 6 条 |
| 5 | 4.5 重入的不变量第 4 条；第 5 节“存储”行 | “候选驱动对 Node 删除的反应调研未覆盖，须实测”；候选含 TopoLVM | 写明 TopoLVM 默认在 Node 被删除时删除该节点的 PVC 与逻辑卷，须加 `--skip-node-finalize` 并通过重入测试才可入选；local-path 与 OpenEBS LocalPV 上游无文档，仍须实测 | 第 24、25 条 |
| 6 | 4.5 回滚 | ClusterClass 校验标为待核对 | 去掉标记。补两点：该校验可用 `unsafe.topology.cluster.x-k8s.io/disable-update-version-check` 注解跳过；不用 ClusterClass 时 KubeadmControlPlane 的准入不拦调低版本，但控制器行为未验证，仍并入 11.1 第 1 项 | 第 5 条 |
| 7 | 4.5 etcd 备份与恢复 | “不是 Cluster API 的现成能力（评审补充，待核对）” | 去掉标记，注明依据是 KubeadmControlPlane 提案的 Non-Goals | 第 2 条 |
| 8 | 4.5 节点故障处置 | MachineHealthCheck 默认修复标为待核对；“语义来自云环境” | 去掉标记。“语义来自云环境”是解读，不是上游原文，建议改成“默认做法是新建一台替换”。补三点：Node 对象被删除会立即触发修复；短路默认关闭（100%），“设不健康数量上限”须显式配置；控制面修复要求至少两台控制面并保持 etcd 多数派 | 第 3 条 |
| 9 | 4.6 引导 | kubeadm 限制标为待核对 | 去掉标记 | 第 7 条 |
| 10 | 4.6 hub 上保存的凭据 | “按上游通用机制含集群 CA 私钥与管理员 kubeconfig（评审补充，待核对）。具体清单定稿前对照 KubeadmControlPlane 文档核对” | 去掉标记，换成具体清单：`-ca`、`-etcd`、`-proxy`、`-sa`、`-kubeconfig`，外置 etcd 时另有 `-apiserver-etcd-client`。**表里新增一行**：每台 Machine 的引导数据 Secret（控制面的含 CA 私钥） | 第 1 条 |
| 11 | 4.6 凭据静态加密 | “机制待调研（含 KMS v2）” | 改为：机制已核对（KMS v2 自 1.29 stable；本地密钥 provider 的密钥在控制面主机上；etcd 自身不加密）。待定的是加密范围（须含保存凭据的 CRD）与 KMS 插件选型 | 第 21 条 |
| 12 | 4.8 控制台 | Table 响应标为待核对；“不提供……总数” | 去掉标记。“总数”一处改得更准：不带选择器时响应附带剩余条数，可估算总数；带选择器时没有 | 第 8 条 |
| 13 | 4.9 C `nvidia-dra` 行 | “驱动仓库 README 与发布说明说法不一致” | 保留“承诺前实测”。把不一致的两端写清：NVIDIA GPU Operator 文档把整卡与已有 MIG 分配标为 GA；驱动仓库 README 仍称未正式支持 | 第 14 条 |
| 14 | 4.9 C 四选一的依据 | “`hami-dra` 与 `nvidia-dra` 不能并存是推断” | 保持为推断。可补事实：两者驱动名不同，上游没有并存说明 | 第 15 条 |
| 15 | 4.9 C 默认模式；7.5 “GPU Operator / HAMi”行 | “兼容矩阵调研没有查到” | 改为“上游没有公布兼容矩阵”。补充已查到的事实：HAMi 只声明 Kubernetes ≥ 1.23；文档示例用 GPU Operator v26.3.3（NVIDIA 已标为 Deprecated）；25.10 以上的故障原因是 CDI 默认启用且 `nvidia` 不再是默认运行时，处置为 `devices.nvidia.runtimeClassName=nvidia` 或 CDI 模式；GPU Operator 26.7 验证过 Kubernetes 1.33–1.37 与 containerd 2.0–2.3。实测要求不变 | 第 12 条 |
| 16 | 4.9 C 队列与配额 | “HAMi 传统模式的调度组件与‘保留 kube-scheduler’的关系、与 Volcano 组合时是否要换用 Volcano 一侧的 vGPU 集成，在版本元组联测前核实” | 改为已核实：默认调度器保留；GPU Pod 由 HAMi 自带的第二个 kube-scheduler 实例加 extender 调度（webhook 改写 `schedulerName`）。与 Volcano 组合时改用 `volcano-vgpu-device-plugin`，不装 HAMi，资源名变为 `volcano.sh/vgpu-*`。4.10 的 `gpu` 包清单相应补上 kube-scheduler 镜像 | 第 10、11 条 |
| 17 | 4.9 C 训练 | “对应的上游版本未核实” | 改为：Red Hat build of Kueue 1.4 对应上游 Kueue 0.18.z，1.3 对应 0.15；不兼容的根因与 Trainer 的对应版本未查到 | 第 13 条 |
| 18 | 4.9 C 推理 1.0 预览；第 5 节“AI 算力”行；11.3 E 线 | “稳定级别与离线依赖待核实” | 改为：InferenceService 是 `serving.kserve.io/v1beta1`；Standard 模式只依赖 cert-manager 与一个网络控制器（Gateway API 或 Ingress）。补一条联测项：KServe v0.21.0 固定的依赖（Gateway API v1.5.1、Envoy Gateway v1.8.1、GIE v1.5.0、LWS v0.8.0）低于 7.5 的基线 | 第 16 条 |
| 19 | 4.9 C 推理目标形态，“流量网关” | “Envoy Gateway 是否通过 GIE 一致性测试未核实” | 改为：GIE 的一致性报告里没有 Envoy Gateway；Agent Router 的报告只到 GIE v0.5.1。GIE v1.5 / v1.6 下有报告的是 Istio、NGINX Gateway Fabric、agentgateway、阿里云 ACK Gateway | 第 17 条 |
| 20 | 4.10 内置仓库；第 12 节“离线制品或内置仓库被篡改”行 | “zot 能否满足未核实”；v3 bundle “都未实测” | 改为：按文档可以满足（TLS / mTLS、多种认证、按仓库路径的读写策略）；不要用传统 bearer 令牌模式（它绕过 `accessControl`）。v3 bundle 自 v2.1.21 起被识别，内置仓库的最低版本据此设定；同步与按证书身份校验仍由 11.1 第 10 项实测 | 第 22、23 条 |
| 21 | 第 5 节 可观测的降采样、备份管理器两行 | “替代做法未调研”“能力边界未调研” | 备份一行改为：`vmbackup` / `vmrestore` 在社区版可用，vmbackupmanager 属企业版。降采样的替代做法仍未调研 | 第 29 条 |
| 22 | 7.4 | openEuler 24.03 “默认 cgroup 层级未核实”；麒麟 V10 SP3 与统信 V20 “本轮未能核实” | 改为：openEuler 24.03 LTS 默认 cgroup v1，须改内核启动参数并重启才满足门槛；麒麟 V10 SP3 内核 4.19.90、统信 V20 内核 4.19 / 5.10、华为云欧拉 2.0 内核 5.10，都不满足内核下限，只能纳管；麒麟 V11 内核 6.6.0，cgroup 默认层级未查到。“先做欧拉系”的前提要相应改写 | 第 26–28 条 |
| 23 | 7.5 “Gateway API”行 | “Istio 1.32 与 kgateway 2.5 未核实” | 改为：Istio 1.32.0 依赖 v1.6.1；kgateway v2.5.2 依赖 v1.7.0。并注明 Gateway API v1.7.0 已于 2026-10-29 发布，基线在冻结日重算 | 第 19、20 条 |
| 24 | 7.5 “Envoy Gateway”行 | Agent Router “是否支持 v1.10 未核实” | 保留未核实，把依据写准：兼容矩阵写“v1.9.2+”，没有单列 v1.10，`go.mod` 固定在 v1.9.2 | 第 18 条 |
| 25 | 第 14 节第 4 项 | 两组清单 | 第二组除 v1.15 复核外都已有结论，可改为指向本文；第一组里“hub 凭据的静态加密”“zot 访问控制”“本地卷驱动”“操作系统”四项改为“已部分核对，余下见调研 12 的未决问题” | 全文 |

## 独立复核与勘误（2026-11-14）

本文写成后，另由六个复核员重新打开一手来源逐项复核，范围是本文的 29 条与 RFC 0001 附录 A 的 7 行，共 40 项。33 项复核无异议；7 项结论的方向成立，但有细节要更正；没有与原结论相反的。

更正如下。上文与这里不一致的地方，以这里为准；总体设计里写“复核更正”“复核补查”的，依据是这一节。

### 第 1 条

结论与六种 Secret 的表、kubeconfig 的 CN/组、有效期与轮换、控制面引导数据含四份私钥，均属实。有一处细节不对：“worker 的只有 CA 证书”。worker 的引导数据经 cloudinit.NewNode 渲染，根本不写入证书文件；NewCertificatesForWorker 取到的集群 CA 只在 reconcileDiscovery 里用来算 CACertHashes。默认（token 发现）下，worker 的引导数据 Secret 里是 CA 证书的哈希、API 端点和一个 bootstrap token（默认 TTL 15 分钟，DefaultTokenTTL），并没有 CA 证书本身；只有用 file 发现方式时才把 CA 证书（CertificateAuthorityData）嵌进 kubeconfig。两种情况都没有私钥，但 bootstrap token 本身是加入集群的凭据，应记入 hub 上保存的凭据清单。另外两点补充：引导数据 Secret 的键除 value 外还有 format；“四份私钥”只对内置（stacked）etcd 成立，外置 etcd 时 etcd CA 只有证书、没有私钥，另外多出用户提供的 apiserver-etcd-client 证书与私钥。

来源：
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/secret/consts.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/secret/certificates.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/kubeconfig/kubeconfig.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/util/certs/consts.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/bootstrap/kubeadm/reconcilers/kubeadmconfig/kubeadmconfig_controller.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/bootstrap/kubeadm/reconcilers/kubeadmconfig/token.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/bootstrap/kubeadm/pkg/cloudinit/node.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/bootstrap/kubeadm/pkg/cloudinit/controlplane_init.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/bootstrap/kubeadm/pkg/cloudinit/controlplane_join.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/controlplane/kubeadm/reconcilers/kubeadmcontrolplane/helpers.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/controlplane/kubeadm/reconcilers/kubeadmcontrolplane/kubeadmcontrolplane_controller.go>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/certs/using-custom-certificates.md>
- <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/control-plane/kubeadm-control-plane.md>

### 第 10 条

“HAMi 文档没有 Kueue 联用的说明”不对。HAMi 网站有《How to use kueue on HAMi》（docs/userguide/kueue/how-to-use-kueue.md，v2.8.0 至 v2.11.0 的版本化文档均收录），Kueue v0.20.6 文档也有《Using HAMi》（tasks/run/using_hami.md）。两边给的做法相同：用 Kueue 的 resources.transformations 把 nvidia.com/gpucores、nvidia.com/gpumem 乘以 nvidia.com/gpu 换算成 nvidia.com/total-gpucores、nvidia.com/total-gpumem 做配额，负载带 kueue.x-k8s.io/queue-name 标签。所以“两者机制上不冲突”不只是推断，上游双方都有联用文档。仍需注意：HAMi 这页的安装示例用的是 Kueue v0.15.0，示例负载是 Deployment，没有针对 Kueue v0.20 与 HAMi v2.11 组合的测试声明，目标版本的联测仍有必要。其余内容（不替换 kube-scheduler、默认多一个 kube-scheduler 容器、镜像标签取集群版本且不按 digest 固定）成立。

来源：
- <https://github.com/Project-HAMi/HAMi/releases.atom>
- <https://raw.githubusercontent.com/Project-HAMi/website/master/docs/faq/faq.md>
- <https://raw.githubusercontent.com/Project-HAMi/HAMi/v2.11.0/charts/hami/values.yaml>
- <https://raw.githubusercontent.com/Project-HAMi/HAMi/v2.11.0/charts/hami/templates/scheduler/deployment.yaml>
- <https://raw.githubusercontent.com/Project-HAMi/HAMi/v2.11.0/pkg/scheduler/webhook.go>
- <https://raw.githubusercontent.com/Project-HAMi/website/master/docs/userguide/kueue/how-to-use-kueue.md>
- <https://raw.githubusercontent.com/Project-HAMi/website/master/docs/userguide/kueue/examples/default-use.md>
- <https://raw.githubusercontent.com/kubernetes-sigs/kueue/v0.20.6/site/content/en/docs/tasks/run/using_hami.md>
- <https://api.github.com/repos/Project-HAMi/website/git/trees/master?recursive=1>

### 第 13 条

原文列出的事实都对，但“无法核实”可以改为基本查清：(a) 版本对应是确定的——OpenShift AI 3.4 捆绑的 Trainer 对应上游 v2.1.x 一线（下游 rhoai-3.4 分支 chart 版本 2.1.0、JobSet v0.10.1、TrainJob API 只有 podTemplateOverrides）；RHBoK 1.3 = Kueue v0.15.0（按 Trainer v2.1.0 编译），RHBoK 1.4 = Kueue v0.18.z（按 Trainer v2.2.x 编译）。(b) 上游的分界点比“0.15 到 0.18 之间”更精确：Trainer v2.2.0（2026-03-20）以破坏性变更把 TrainJob 的 PodTemplateOverrides 换成 RuntimePatches；Kueue 从 v0.17.0 起改为支持 Trainer v2.2（#10127），其 TrainJob 集成只写 runtimePatches，v0.16.x 及以前写 podTemplateOverrides。所以不兼容的组合是“Trainer ≤ v2.1.x 配 Kueue ≥ v0.17.0”。(c) 仍属推断的只有一点：Red Hat 的已知问题条目本身没有写原因，把 RHOAIENG-87965 归因于这次 API 换代是根据源码对出来的，不是 Red Hat 的书面说明。

来源：
- <https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.4/html-single/release_notes/index>
- <https://github.com/openshift/kueue-operator/blob/release-1.3/go.mod>
- <https://github.com/openshift/kueue-operator/blob/release-1.4/go.mod>
- <https://github.com/openshift/kueue-operator/blob/release-1.4/README.md>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.15.0/go.mod>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.16.0/go.mod>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.17.0/go.mod>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.18.1/go.mod>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/go.mod>
- <https://github.com/kubernetes-sigs/kueue/blob/main/CHANGELOG/CHANGELOG-0.17.md>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.17.0/pkg/controller/jobs/trainjob/trainjob_controller.go>
- <https://github.com/kubernetes-sigs/kueue/blob/v0.16.0/pkg/controller/jobs/trainjob/trainjob_controller.go>
- <https://github.com/kubeflow/trainer/releases/tag/v2.2.0>
- <https://github.com/kubeflow/trainer/blob/v2.1.0/pkg/apis/trainer/v1alpha1/trainjob_types.go>
- <https://github.com/kubeflow/trainer/blob/v2.2.0/pkg/apis/trainer/v1alpha1/trainjob_types.go>
- <https://github.com/kubeflow/trainer/blob/v2.4.0/go.mod>
- <https://github.com/red-hat-data-services/trainer/blob/rhoai-3.4/charts/kubeflow-trainer/Chart.yaml>
- <https://github.com/red-hat-data-services/trainer/blob/rhoai-3.4/pkg/apis/trainer/v1alpha1/trainjob_types.go>
- <https://github.com/red-hat-data-services/trainer/blob/rhoai-3.4/go.mod>

### 第 24 条

结论方向对，但“卷会被删掉”“每次升级都会删掉该节点的本地卷数据”以及摘要里的“删掉该节点上的 PVC 与逻辑卷”说得过满。源码显示默认行为删的是 Kubernetes 对象，不是盘上的数据：node_controller.go 的 doFinalize 先删除 selected-node 注解等于该节点、且 StorageClass 属于 TopoLVM 的 PVC，再对该节点的每个 LogicalVolume 自定义资源先打上 pendingdeletion 注解并摘掉它的 finalizer，然后删除该资源；logicalvolume_controller.go 里 topolvm-node 见到 pendingdeletion 注解就直接返回（日志为“skipping finalizer for logical volume due to its pending deletion”），不会调用 RemoveLV。也就是说这条路径不会去删宿主机上的 LVM 逻辑卷，它们会作为孤儿留在卷组里（仍占空间，新建的 PVC 会得到按新 UID 命名的新卷，不会复用旧卷）；只有 PVC → PV 回收这条 CSI 删除路径抢在摘 finalizer 之前且该节点的 topolvm-node 还在运行时，才可能真的删掉盘上的卷，属于竞态而非设计行为。准确的说法应是：默认配置下 Node 被删会丢掉 PVC 与 LogicalVolume 资源，卷对 Kubernetes 而言不可再用，盘上数据不被 TopoLVM 主动清除、成为孤儿卷；若重置流程不清盘，还要考虑孤儿卷占满卷组。另一处小出入：topolvm.io/node finalizer 是 topolvm-node 加到 Node 上的（docs/topolvm-node.md 与 design.md），由 topolvm-controller 处理，不是 controller 自己加的。--skip-node-finalize 加实测的建议仍然成立。

来源：
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/docs/topolvm-controller.md>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/docs/node-maintenance.md>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/docs/design.md>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/docs/topolvm-node.md>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/internal/controller/node_controller.go>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/internal/controller/logicalvolume_controller.go>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/cmd/topolvm-controller/app/root.go>
- <https://raw.githubusercontent.com/topolvm/topolvm/v0.42.1/charts/topolvm/values.yaml>
- <https://github.com/topolvm/topolvm/releases/tag/v0.42.1>
- <https://raw.githubusercontent.com/kubernetes-sigs/cluster-api/v1.14.4/docs/book/src/tasks/automated-machine-management/machine_deletions.md>

### 第 25 条

核心结论（上游没有给出保证，须实测）成立，但“上游没有描述这一情形”说得过满，机制清单也漏了几条与这个情形直接相关的上游事实：
1. OpenEBS 官网文档 hostpath-storageclass-parameters.md 写了 NodeAffinityLabels “is useful when the hostname of a node can change, for example when a node is removed and added back with its disks intact”。上游提到了“节点移除后带盘加回”，并说明卷与节点只靠标签关联；这支持“主机名不变则仍能匹配”的推断，但仍不是对同名重入的明确保证。
2. local-path-provisioner v0.0.37 的 provisioner.go 在删除卷时有 Node 不存在的分支：按 PV 注解 local.path.provisioner/selected-node 查不到 Node 就记日志 “Node ... does not exist, skipping cleanup” 并直接返回成功，PV 被删而宿主机目录留下。README 没写，但代码有这条路径。
3. lvm-localpv v1.10.1 的 pkg/driver/controller.go 的 deleteVolume：Node 对象不存在时，控制器直接摘掉 LVMVolume 的 finalizer（PR #413，2025-12-12 合入），磁盘上的 LV 不会被清理。
4. lvm-localpv 的 LVMVolume 没有指向 Node 的 ownerReference：提议加上它的 PR #436 于 2026-09-18 未合并关闭，其描述写明现状是 Node 删除后卷对象会留着。所以按 Node UID 绑定的只有 LVMNode（重入后重建），“LocalPV-LVM 风险更高”只是推断，没有上游依据。
5. local-path-provisioner issue #150 里维护者明确说该项目没有监听 Node 删除的控制器（该 issue 2024-08 被 stale 机器人关闭）。
对实测的含义：Node 对象缺席期间若有 PVC 被删，local-path 和 LocalPV-LVM 都会在宿主机上留下没有任何集群对象对应的目录或 LV，重入后不会自动清理。

来源：
- <https://github.com/rancher/local-path-provisioner/releases.atom>
- <https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.37/README.md>
- <https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.37/provisioner.go>
- <https://github.com/rancher/local-path-provisioner/issues/150>
- <https://raw.githubusercontent.com/openebs/dynamic-localpv-provisioner/v4.6.0/docs/tutorials/hostpath/nodeaffinitylabels.md>
- <https://raw.githubusercontent.com/openebs/website/main/docs/main/user-guides/local-storage-user-guide/local-pv-hostpath/configuration/hostpath-storageclass-parameters.md>
- <https://raw.githubusercontent.com/openebs/website/main/docs/main/faqs/faqs.md>
- <https://raw.githubusercontent.com/openebs/lvm-localpv/v1.10.1/pkg/mgmt/lvmnode/start.go>
- <https://raw.githubusercontent.com/openebs/lvm-localpv/v1.10.1/pkg/mgmt/lvmnode/lvmnode.go>
- <https://raw.githubusercontent.com/openebs/lvm-localpv/v1.10.1/pkg/driver/controller.go>
- <https://raw.githubusercontent.com/openebs/lvm-localpv/v1.10.1/docs/faq.md>
- <https://github.com/openebs/lvm-localpv/pull/413>
- <https://github.com/openebs/lvm-localpv/pull/436>

### 第 28 条

“无法核实”只对 cgroup 一半成立，内核一半能从一手来源查实，而且原文标为“未确认 / 没有查”的三项都有结论：
1. 统信服务器操作系统 V25：下载页写“统信服务器操作系统V25（2510）该版本搭载Linux 6.6 LTS内核”；2510 发行注记的主要包版本为 kernel 6.6.0、gcc 12.3.1、glibc 2.38、systemd 255，并写明内核以 openEuler 等国内社区仓库为上游。原文引用的那篇官网文章本身也写了服务器版 V25 基于 Linux 6.6 LTS 内核。
2. 华为云欧拉已有 3.0：中文站产品功能页写“HCE 3.0内核是Linux kernel 6.6”，版本区别页列出 HCE 3.0 为内核 6.6、systemd 255、glibc 2.38、gcc 12.3；官方源 hce/3.0 的包是 kernel-6.6.0-72.0.0.76 与 systemd-255-34。国际站英文页的镜像列表仍只有 2.0 和 1.1。
3. BC-Linux：只有 V25 达标（v25.0.2 为 kernel-6.6.0-145.154.21.1.bc25、systemd-255-59.bc25）。其余都不够：for Euler 22.10 U2 是 5.10.0-153，21.10 U5 是 5.10.0-200，21.10 是 4.19.90，8.8 是 4.18.0 / 4.19.0。
4. 银河麒麟 V11 内核 6.6.0，与原文一致。
结论应改为：银河麒麟 V11、统信 V25、华为云欧拉 3.0、BC-Linux V25 都满足“内核 ≥ 5.13”；“默认 cgroup v2”仍无法从文档核实。这四个系统的 kernel 6.6.0 / systemd 255 / glibc 2.38 / gcc 12.3 组合与 openEuler 24.03 LTS 相同（统信与华为云明说以 openEuler 为上游，麒麟与 BC-Linux 是按版本号推断），而 openEuler 上游的 systemd 默认是 cgroup v1（第 27 条），所以不能假定它们默认 cgroup v2，须在实机上用 stat -fc %T /sys/fs/cgroup 或 systemd --version 确认。

来源：
- <https://www.kylinos.cn/issueNote/serverNote/2066705970141257729.html>
- <https://www.kylinos.cn/upload/1/kycms/20250825/1959820090700005376.pdf>
- <https://www.uniontech.com/m/news-info/2435.html>
- <https://www.chinauos.com/resource/download-server>
- <https://ecology.chinauos.com/adaptidentification/notes/>
- <https://support.huaweicloud.com/productdesc-hce/hce_01_0001.html>
- <https://support.huaweicloud.com/productdesc-hce/hce_01_0004.html>
- <https://support.huaweicloud.com/productdesc-hce/hce_01_01011.html>
- <https://repo.huaweicloud.com/hce/3.0/os/x86_64/Packages/>
- <https://mirrors.cmecloud.cn/bclinux/>
- <https://mirrors.cmecloud.cn/bclinux/v25/v25.0.2/everything/x86_64/Packages/>
- <https://mirrors.cmecloud.cn/bclinux/oe22.10U2/OS/x86_64/Packages/>
- <https://mirrors.cmecloud.cn/bclinux/v21.10U5/everything/x86_64/Packages/>
- <https://mirrors.cmecloud.cn/bclinux/el8.8/BaseOS/x86_64/os/Packages/>

### RFC 0001 附录 A 第 2 行

KEP 的文字核对无误，但“对每个组、每个附加信息键值各做一次授权检查”作为 apiserver 行为说得过满。release-1.36 的 mode.go 里 `manyAuthorizationChecksInLoop = 4`：受限模式下被模拟的组数 ≥4 时，先做一次名字为 `*` 的检查（即“可模拟全部组”），通过就不再逐个检查；不通过才逐组检查，共 N+1 次。附加信息同理（键数或值总数 ≥4 时先查 subresource `*`、name `*`）。因此“开销随组数线性增长”（§ 组数上限处的推论）只在模拟者没有被授予全部组时成立；若规则不带 resourceNames，≥4 个组只需 1 次检查。另外 cache.go 注释说明，相对旧 impersonation，受限模式净增的是 1 次检查（impersonate-on 那次）；KEP 说的“两次”是相对不做 impersonation 而言。

来源：
- <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-auth/5284-constrained-impersonation/README.md>
- <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-auth/5284-constrained-impersonation/kep.yaml>
- <https://raw.githubusercontent.com/kubernetes/kubernetes/release-1.36/staging/src/k8s.io/apiserver/pkg/endpoints/filters/impersonation/mode.go>
- <https://raw.githubusercontent.com/kubernetes/kubernetes/release-1.36/staging/src/k8s.io/apiserver/pkg/endpoints/filters/impersonation/cache.go>
