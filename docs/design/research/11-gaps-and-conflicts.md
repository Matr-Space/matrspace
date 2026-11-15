# 调研 11：查漏与跨主题冲突

> 2026-11-14 生成。十个主题完成后，由一个 agent 检查没有被覆盖的领域，以及各主题建议之间的矛盾。

## 缺口

### 1. 存储与备份（默认 CSI、对象存储、Velero）

**为什么重要**：VictoriaMetrics/VictoriaLogs、内置仓库、Harbor、模型制品和备份都需要 PV 或 S3，而离线裸机既没有云盘也没有云对象存储，十个主题都没有给出默认存储与备份方案。此前常见的“内置一个 MinIO”做法也已不可用。

事实：MinIO 仓库 2026-04-25 归档且 README 写明不再维护；在维的替代有 SeaweedFS 4.53（2026-11-08，Apache-2.0）、RustFS 1.0.5（2026-11-10，Apache-2.0）、Garage v2.5.0（2026-10-24，AGPL-3.0）、Rook v1.21.2（2026-11-05，CNCF 毕业，Ceph 为 LGPL）；块存储侧 Longhorn v1.13.0（2026-09-29）/v1.12.2（2026-11-09，CNCF 孵化）要求节点预装 open-iscsi（V1 引擎）、NFSv4 客户端（RWX）、cryptsetup 等，OpenEBS v4.6.2（2026-10-07，Sandbox）、local-path-provisioner v0.0.37、TopoLVM v0.42.1 提供本地卷；Velero 已迁到 velero-io/velero 并于 2026-03-11 进入 CNCF Sandbox，v1.18.4（2026-09-28）、v1.19.0-rc.1（2026-11-06，Restic 路径彻底移除，测试于 K8s 1.36.5/1.37.1），备份位置需要对象存储。推断：平台自身组件用本地卷即可起步，但复制存储的宿主机依赖和对象存储实现都必须进入离线制品与预检，且“同机重置重入”式升级的清理步骤若不排除数据盘和 /var/lib/longhorn 等目录会直接丢数据。建议：设计新增“存储 profile”一节——默认本地卷（local-path 或 OpenEBS LocalPV/TopoLVM）、Longhorn 为可选复制存储、对象存储抽象为“S3 端点”并对 SeaweedFS 与 RustFS 做 PoC 后内置其一（不打包 MinIO 与 AGPL 的 Garage）、Velero（≥1.19，仅 kopia）作为成员集群备份扩展。

来源：
  - <https://github.com/minio/minio>
  - <https://github.com/seaweedfs/seaweedfs/releases>
  - <https://github.com/rustfs/rustfs/releases>
  - <https://github.com/deuxfleurs-org/garage/releases>
  - <https://github.com/rook/rook/releases>
  - <https://github.com/longhorn/longhorn/releases>
  - <https://longhorn.io/docs/1.12.2/deploy/install/>
  - <https://github.com/openebs/openebs/releases>
  - <https://www.cncf.io/projects/velero/>
  - <https://github.com/velero-io/velero/blob/main/changelogs/CHANGELOG-1.19.md>
  - <https://velero.io/docs/v1.18/supported-providers/>

### 2. hub 自身的引导、高可用、灾备与 CRD 版本管理

**为什么重要**：“状态全部存 CRD”意味着 hub 的 etcd 就是全平台唯一数据库：CRD schema 演进等同数据库迁移，etcd 配额等同容量上限，丢失 etcd 等于失去对所有集群的生命周期控制与全部凭据。设计也没有说明离线环境下第一个 hub 怎么产生、之后由谁升级。

事实：StorageVersionMigration 到 K8s v1.37 才 GA 并默认启用（1.35–1.36 为 Beta、默认关闭），Helm（文档版本 4.3.1）仍不支持升级或删除 CRD，etcd 默认单请求上限 1.5 MiB、默认配额 2 GiB、建议上限 8 GiB；CAPI 文档写明 clusterctl move 只为 bootstrap/pivot 场景设计、不是备份恢复方案且 status 永不恢复，pivot 需要临时引导集群且目标集群至少有一个可调度 worker，provider 依赖 cert-manager（clusterctl v1.14.4 默认装 v1.21.3），Velero 恢复时默认也丢弃 status；CAPI 自带 crdmigrator（迁移存储版本并清理 managedFields），cluster-api-operator v0.30.0（2026-10-20）以声明式 API 管理 provider 并面向离线环境。推断：hub 若以 1.36 为基线就不能依赖内置的存储版本迁移，hub 灾备只能以“etcd 快照整体恢复”为主路径，凡不能由 spec 与外部状态重建的信息都不能放在 status。建议：设计新增三节——CRD 生命周期（CRD 由平台控制器而非 Helm crds/ 安装升级，自带存储版本迁移器，每次发版做 N-1→N 升级测试）、容量边界（审计/会话/工具调用记录不进 etcd，每类 CRD 设对象数与大小预算并压测）、hub 引导与灾备（安装器直接用 kubeadm 在首台主机起 hub 再自托管扩到 3 控制面而不依赖 kind，cert-manager 列为内核依赖，etcd 快照加密外存并在 e2e 中演练“空 hub 恢复后重新接管全部集群”）。

来源：
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-api-machinery/4192-svm-in-tree/kep.yaml>
  - <https://github.com/kubernetes/kubernetes/blob/master/CHANGELOG/CHANGELOG-1.37.md>
  - <https://helm.sh/docs/chart_best_practices/custom_resource_definitions/>
  - <https://etcd.io/docs/v3.6/dev-guide/limit/>
  - <https://cluster-api.sigs.k8s.io/clusterctl/commands/move>
  - <https://cluster-api.sigs.k8s.io/clusterctl/commands/init>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/controllers/crdmigrator/crd_migrator.go>
  - <https://github.com/kubernetes-sigs/cluster-api-operator/releases>
  - <https://velero.io/docs/v1.18/restore-reference/>

### 3. GitOps / 应用交付引擎

**为什么重要**：设计定义了扩展分发（OCI + Helm）和 pull agent，却没有说明用户工作负载的持续交付用什么引擎、是否与平台自身的下发通道共用。这决定 agent 里要不要内嵌 Helm/Kustomize 能力，以及会不会引入 Redis 等额外状态组件或 AGPL 依赖。

事实：Flux v2.10.0（2026-10-26，CNCF 毕业）自 v2.8.0（2026-02-24）起支持 Helm v4，v2.10 只兼容 K8s 1.35–1.37（上游只支持最近三个小版本），常与之搭配的 Flux Operator v0.62.1 是 AGPL-3.0；Argo CD v3.6.1（2026-11-04）的安装清单自带 argocd-redis，其 pull 模式组件 argocd-agent v0.11.0（2026-11-11）仍在 argoproj-labs、版本号 0.x；CAAPH main 仍基于 Helm 3 SDK（v3.21.0）与 CAPI v1.14.3，最新发布 v0.6.4（2026-04-27）。推断：Flux 在各成员集群内运行、天然是 pull 且不需要数据库，与“无外部数据库 + 出站 agent”更契合，但其 K8s 版本下限会限制对存量老集群的支持；Argo CD 的中心推送模型与出站隧道假设冲突，其 pull 方案尚不成熟。建议：内核的平台下发（扩展、RBAC 编译产物）不绑定任何 GitOps 引擎，继续用自研 agent 拉取 OCI + Helm 4 SDK；面向用户的 GitOps 做成官方扩展，默认采用上游 flux2 清单（不捆绑 AGPL 的 Flux Operator），Argo CD 仅作可选扩展，并且不采用 CAAPH。

来源：
  - <https://github.com/fluxcd/flux2/releases/tag/v2.10.0>
  - <https://github.com/fluxcd/flux2/releases/tag/v2.8.0>
  - <https://github.com/controlplaneio-fluxcd/flux-operator/blob/main/LICENSE>
  - <https://github.com/argoproj/argo-cd/releases>
  - <https://github.com/argoproj/argo-cd/blob/v3.6.1/manifests/install.yaml>
  - <https://github.com/argoproj-labs/argocd-agent/releases>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/blob/main/go.mod>
  - <https://www.cncf.io/projects/flux/>

### 4. 策略引擎

**为什么重要**：设计只提到用 VAP 做护栏，但 Pod 安全基线、成员集群的镜像验签准入、租户默认 NetworkPolicy/配额这类“生成型”策略超出 VAP/MAP 的能力，需要策略引擎而未选型。选型还直接决定扩展包里的策略资源该用哪套 API 写。

事实：Kyverno 于 2026-03-16 从 CNCF 毕业；v1.17（2026-02-02）把基于 CEL 的 ValidatingPolicy/MutatingPolicy/GeneratingPolicy/ImageValidatingPolicy/DeletingPolicy 升为 v1 并加入 cosign v3 支持，v1.19（2026-08-20）宣布旧的 ClusterPolicy/Policy/CleanupPolicy 在 v1.20 移除，v1.20.0（2026-11-12）已开始阻止创建和修改旧策略 API（带迁移宽限开关）；Gatekeeper 最新为 v3.23.1（2026-08-27）。推断：现在才立项的平台若照搬网上大量存在的 ClusterPolicy 写法会立刻踩到弃用，而 Kyverno 的 CEL 类型与原生 VAP/MAP 同源，迁移成本最低。建议：内核护栏只用原生 VAP/MAP（零外部依赖），策略引擎作为官方扩展选 Kyverno ≥1.20 且只写 policies.kyverno.io/v1 类型，成员集群镜像验签用 ImageValidatingPolicy 并与扩展框架的 cosign 校验共用同一份信任根配置。

来源：
  - <https://www.cncf.io/projects/kyverno/>
  - <https://kyverno.io/blog/2026/02/02/announcing-kyverno-release-1.17>
  - <https://kyverno.io/blog/2026/08/20/announcing-kyverno-release-1.19>
  - <https://github.com/kyverno/kyverno/releases/tag/v1.20.0>
  - <https://github.com/open-policy-agent/gatekeeper/releases>

### 5. 镜像仓库

**为什么重要**：离线装机、扩展分发、模型制品和 cosign 验签全部经过仓库，且 extension-frontend 把“cosign v3 bundle 在 Harbor/zot/distribution 上如何存取”留作未决问题。仓库选型还会把 PostgreSQL/Redis 这类依赖带进来。

事实：Harbor v2.15.0（2026-03-20）加入 Cosign v3 bundle 签名格式支持，v2.16.0（2026-11-10）提供 amd64+arm64 多架构并可代理上游的 referrers API，但 Harbor 高可用部署文档要求用户自备高可用 PostgreSQL、Redis 及 PVC 或对象存储；zot v2.1.23（2026-11-02，CNCF Sandbox）是单二进制、内置 cosign/notation 校验与同步；CNCF distribution v3.1.2（2026-09-24）的路由表（v3.1.2 与 main 的 routes.go）没有 referrers 端点。推断：在 distribution 系仓库上签名只能走 sha256-<digest> 回退标签，镜像同步若只按 tag 白名单或只走 Referrers API 就会漏掉签名；zot 上 v3 bundle 的实际存储路径本次未实测。建议：设计写明内置仓库为 zot（引导期 systemd 服务，集群起来后转为集群内部署），Harbor ≥2.15 只作企业仓库扩展并注明其数据库依赖；验签实现必须同时支持 Referrers API 与 tag 回退，离线镜像同步工具的验收标准加一条“签名、SBOM、referrers 随镜像一并到达目标仓库”。

来源：
  - <https://github.com/goharbor/harbor/releases/tag/v2.15.0>
  - <https://github.com/goharbor/harbor/releases/tag/v2.16.0>
  - <https://goharbor.io/docs/2.14.0/install-config/harbor-ha-helm/>
  - <https://github.com/project-zot/zot/releases>
  - <https://zotregistry.dev/v2.1.23/general/concepts/>
  - <https://www.cncf.io/projects/zot/>
  - <https://github.com/distribution/distribution/blob/v3.1.2/registry/api/v2/routes.go>

### 6. 许可证兼容与再分发

**为什么重要**：“功能全部 Apache-2.0”只约束自有代码，而离线发行版会把大量第三方镜像一起打包分发，其中有非开源条款和 AGPL 组件。business-model 又建议把部分组件放到中立基金会，届时依赖许可要过基金会的允许清单。

事实：GPU Operator 文档写明只有 Helm chart 是 Apache-2.0，operator、container toolkit、device plugin 等镜像适用“Product-Specific Terms for NVIDIA AI Products”，驱动镜像适用“License for Customer Use of NVIDIA Software”——后者现行条款 1.1.d 允许面向开源内核的再分发，条件是二进制不改动并向每个接收者提供该协议，AI 产品条款允许“作为 Customer Product 的一部分”再许可分发并附带声明与使用报告义务；CNCF 允许清单自动放行的非 Apache 许可只有 BSD/MIT/ISC 等，不含 MPL-2.0、LGPL、GPL、AGPL（须逐项申请例外）；Grafana、Garage、Flux Operator 为 AGPL-3.0，Ceph 为 LGPL，Perses（CNCF Sandbox，0.55.1，2026-11-02）为 Apache-2.0。推断：把 NVIDIA 镜像放进离线包大概率可行但带附加义务，是否满足“Customer Product”等条件需要法务确认；捆绑 AGPL 组件虽不影响自有代码的许可，却会让政企客户的合规审查和日后的基金会捐赠变复杂。建议：设计加“第三方许可策略”——自有代码的 Go/JS 依赖限定在 CNCF 允许清单并在 CI 中用许可证扫描卡住，默认发行版不含 AGPL 组件（看板用 Perses 或自研而不捆绑 Grafana），NVIDIA 镜像拆成独立的可选离线包、随包附协议并在安装时由用户确认接受，每个发行包附逐镜像的许可证清单。

来源：
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/index.html>
  - <https://www.nvidia.com/en-us/drivers/nvidia-license/>
  - <https://www.nvidia.com/en-us/agreements/enterprise-software/product-specific-terms-for-ai-products/>
  - <https://github.com/cncf/foundation/blob/main/policies-guidance/allowed-third-party-license-policy.md>
  - <https://github.com/grafana/grafana/blob/main/LICENSE>
  - <https://github.com/perses/perses/releases>
  - <https://www.cncf.io/projects/perses/>

### 7. 方法说明与未核实的其余缺口（非调研项）

**为什么重要**：本轮 WebSearch 的 4 次尝试全部返回“会话共享搜索额度已用尽”（0 次成功），WebFetch 2 次均报 Socket is closed，“至少 8 次搜索”的要求未能满足。以上六项都是用 curl 直接打开约 60 个已知的一手页面（GitHub releases/源码/README、官方文档、CNCF 项目页、KEP、厂商协议）核实的，没有用搜索引擎或第三方代理绕行。

事实：未做任何开放式检索，所以“是否存在没想到的替代项目或更新公告”这类只能靠搜索发现的遗漏覆盖不足，另有几点未能核实——银河麒麟 V10 SP3/统信 V20 的内核与 cgroup 版本（厂商页面无法读取）、zot 上 cosign v3 bundle 的存储路径、RustFS 与 SeaweedFS 作为 Velero/VictoriaMetrics 备份后端的兼容性、Agent Router 是否支持 Envoy Gateway v1.10。推断：还有四个设计依赖但本次没有调研的领域值得补查——hub 上凭据的静态加密（KMS v2、密钥轮换）与外部密钥管理、扩展后端控制器的权限申明与最小 RBAC 模型、虚拟化（KubeVirt）是否进路线图、应用商店与 DevOps 流水线是否属于首发范围。建议：这些点在后续轮次补一轮搜索后再定稿，当前结论按“已核实的一手事实 + 明示的推断”使用。

## 跨主题冲突

### 1. 涉及：cluster-lifecycle、baremetal-offline、kubesphere-landscape

**冲突**：cluster-lifecycle 要求默认升级路径不依赖 Alpha 的 InPlaceUpdates（同机 drain→reset→重新认领→join，原地更新仅作实验选项），baremetal-offline 却把“原地升级经 InPlaceUpdates hook 落到 agent、hook 不可用时禁止回落到替换”写成主路径，kubesphere-landscape 还把原地升级列为主打差异点。另外 cluster-lifecycle 说不依赖 CAPKK，而另两个主题要求先评估 CAPKK 复用。

**建议的处理**：采用 cluster-lifecycle 的分层：GA 路径是“同机重置重入”（保留操作系统，清理时显式排除数据盘与本地卷目录），原地更新是按集群显式开启的实验特性，baremetal-offline 的“禁止回落”只在开启它的集群上通过 v1.15 的 allowedOperations 生效。对外卖点改述为“已有主机免重装系统升级”，不承诺 CAPI 原地更新。复用评估只做一次限时 spike，以 k0smotron RemoteMachine 为主要候选，CAPKK 因只声明 v1beta1 契约（CAPI v1.16、2027-04 停止 serve）仅作参考。

### 2. 涉及：multicluster、cluster-lifecycle、baremetal-offline

**冲突**：multicluster 主张“隧道只承载交互式流量、断开时平台其余功能照常、一切下发走 pull”，但 Cluster API 是 hub 主动连成员的推模型：KCP 提案写明控制器通过 port-forward 访问成员集群的 etcd 成员（https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/proposals/20191017-kubeadm-based-control-plane.md），ClusterResourceSet 与 CAAPH 也是从 hub 推送。baremetal-offline 进一步建议由 agent 反向隧道提供 controlPlaneEndpoint，这会让隧道变成集群生命周期的硬依赖，与“隧道非关键路径”直接矛盾。

**建议的处理**：按集群类型拆开连通性假设并写进设计：平台自建集群要求 hub 能直连其控制面端点（装机期本来就需要 hub→主机的 SSH），CAPI 流量不经 agent 隧道；纳管集群只要求出站，隧道仅服务交互流量。如果确有“自建集群也只允许出站”的客户场景，就把隧道明确升级为高可用的关键组件并为 CAPI 访问成员集群提供经隧道的拨号器，二者不要含糊并存。addon 下发不使用 CRS/CAAPH 的推送，CNI 由 provider 引导步骤安装，其余一律走 agent 拉取。

### 3. 涉及：baremetal-offline、observability-traffic、business-model、ai-compute、kubesphere-landscape

**冲突**：baremetal-offline 把 cgroup v2、内核 ≥5.13 定为硬门槛并排除 EL8，observability-traffic 却保留“EL8 固定 iptables”的选项，ai-compute 的 GPU 验证矩阵只有 Ubuntu/RHEL/Rocky（含 Rocky 8.10），business-model 又要求优先加入银河麒麟 V10 SP3、统信 V20 等名录内系统。几条建议叠在一起，没有一个矩阵能同时满足。

**建议的处理**：以技术下限为准：自建集群一律要求 cgroup v2 + 内核 ≥5.13 + K8s ≥1.36，EL8 移出，kube-proxy 统一 nftables，支持矩阵拆成“通用节点 / GPU 节点 / 信创节点”三张表分别分级。信创优先选满足门槛的版本（openEuler 24.03 系为内核 6.6，见 https://www.openeuler.org/en/download/）；麒麟 V10 SP3 与统信 V20 的内核和 cgroup 版本本次未能在一手页面核实（训练知识为 4.19 系，属推断），不达标时只能列为“仅纳管”，不能承诺自建。信创适配在拿到明确客户前只保证制品流水线多架构，不进首发承诺。

### 4. 涉及：kubesphere-landscape、baremetal-offline、identity-tenancy、ai-ops-mcp、cluster-lifecycle

**冲突**：kubesphere-landscape 把“免重装接管 KubeKey/kubeadm 存量集群 + KubeSphere 迁移工具”列为主打，而 baremetal-offline 把首发 K8s 定为 1.36 起，identity-tenancy 与 ai-ops-mcp 的受限 impersonation 也以 1.36 为前提，cluster-lifecycle 则只说“只纳管（导入）”。存量 KubeSphere 集群普遍是更老的 K8s、ipvs、containerd 1.x 甚至 cgroup v1，两组建议的适用对象不重合。

**建议的处理**：明确两档能力并分别定版本下限：自建集群（≥1.36，全功能，含生命周期）与纳管集群（只做访问代理、RBAC 编译、观测与扩展下发，不接管生命周期）。纳管档的下限单独定义（建议为上游在维的三个小版本），低于 1.36 时回退到带 resourceNames 的旧 impersonate 并默认关闭 MCP 写操作。“接管”的对外表述改为“纳管 + 新建集群后迁移工作负载”——未查到 CAPI 支持把非 CAPI 创建的 kubeadm 集群纳入 KCP 的官方文档（推断），迁移工具只做租户与角色映射。

### 5. 涉及：identity-tenancy、multicluster、ai-ops-mcp、extension-frontend

**冲突**：身份转发出现三套并行方案：multicluster 与 identity-tenancy 建议把 impersonation 下沉到成员 agent，ai-ops-mcp 的建议仍以网关侧不同 impersonator 身份为前提，identity-tenancy 另提“直连模式”（成员 apiserver 用 structured authn 直接信任 hub），extension-frontend 则要求浏览器只持会话 cookie。同时 identity-tenancy 的“捆绑 Dex”选项满足不了 MCP 授权面的要求（其摘要称 Dex 的 discovery 里没有注册端点，resource 参数支持未核实）。

**建议的处理**：定一条主路径：所有经平台代理的流量（控制台与 MCP）都在 agent 侧 impersonate，agent 内按来源使用 console 与 mcp 两个 ServiceAccount，由 hub 签发受众绑定到目标集群且带通道声明的短期断言；直连模式只给自建集群的 kubectl，并与代理路径使用完全相同的用户名/组前缀映射，保证编译出的 RBAC 在两条路径上等价。内置 OIDC 的三选一收敛为“网关内嵌授权服务器”（对 authelia.com/provider/oauth2 与 zitadel/oidc 做 PoC），Dex 只作为上游身份联邦的可选连接器，由网关统一签发会话、MCP 访问令牌和集群断言三类凭据。

### 6. 涉及：identity-tenancy、ai-ops-mcp、observability-traffic、extension-frontend

**冲突**：“平台状态全部存 CRD、内核不依赖外部数据库”与多个主题引入的状态相冲突：identity-tenancy 让审计写入 VictoriaLogs 且会话/刷新令牌存 CRD，ai-ops-mcp 让 MCP 跨调用状态存 CRD，而 observability-traffic 把 VictoriaLogs 定义为可换、可不装的后端。结果是审计这一内核必备能力依赖可选组件，同时高频写入对象被放进默认配额只有 2 GiB 的 etcd。

**建议的处理**：把原则改写为“期望状态与配置存 CRD，流水型数据不进 etcd”。内核审计默认输出到本地文件/stdout 并提供 OTLP 与 webhook 两种 sink，VictoriaLogs 只是推荐落地而非依赖；浏览器会话用服务端签名的无状态令牌加一张小的撤销列表 CRD，MCP 跨调用句柄设 TTL 与数量上限。凡需要数据库的组件（kagent、Harbor）只能以扩展形态存在，并在扩展清单里显式声明其外部状态依赖。

### 7. 涉及：extension-frontend、kubesphere-landscape

**冲突**：extension-frontend 建议自建 Module Federation 2.0 + React 19 单例 + 自有设计系统，并把宿主共享模块当作版本化的插件 API；kubesphere-landscape 则建议先评估 Headlamp、至少提供 Headlamp 插件兼容层。Headlamp main 分支的前端依赖是 React ^18.3.1、@mui/material ^5、react-router ^5.3（https://github.com/kubernetes-sigs/headlamp/blob/main/frontend/package.json），与前者的单例清单互不兼容。

**建议的处理**：不做 Headlamp 插件兼容层：它等于把 MUI 5、React 18、react-router 5 变成第二套需要长期维护的共享 API，与“共享模块即版本化 API”的约束相悖。通用资源浏览用 apiserver 的 Table 响应加自有组件实现，Headlamp 至多作为独立部署的可选扩展，通过链接跳转并复用平台的 OIDC 登录。对 Headlamp 的评估结论应限于借鉴其插件开发体验，而不是运行时兼容。

### 8. 涉及：business-model、cluster-lifecycle、observability-traffic、ai-compute

**冲突**：business-model 承诺平台 LTS 分支约 18 个月，但 cluster-lifecycle 指出 CAPI 每个 minor 只有约 12 个月支持，observability-traffic 指出 Envoy Gateway 每个 minor 只有 6 个月、VictoriaMetrics/VictoriaLogs 的 LTS 线仅企业版提供。版本元组也不一致：Envoy Gateway 已到 v1.10.0（2026-11-06），而 ai-compute 依赖的 Agent Router v1.2.1 基于 Envoy Gateway v1.9.2 + Gateway API v1.6.1 + GIE v1.6.2（https://github.com/theagentrouter/agent-router/releases/tag/v1.2.1），是否支持 v1.10 未核实。

**建议的处理**：把 LTS 定义为“平台 API 与升级路径稳定”，而不是冻结组件版本：LTS 分支内允许按上游节奏升级 CAPI、Envoy Gateway、Cilium、Victoria 系的 minor，只对自研代码承诺 backport。发布单元改为经过联测的“组件版本元组”（K8s × CAPI × CNI × Envoy Gateway × Gateway API CRD × GIE × Agent Router × KServe），启用 AI 套件时网关 minor 以 Agent Router 的支持范围为准。订阅定价与人力按“每个 LTS 周期内至少跟两到三次上游 minor 升级”估算。

### 9. 涉及：kubesphere-landscape、ai-compute、ai-ops-mcp、business-model、cluster-lifecycle、observability-traffic

**冲突**：各主题分别把多租户/SSO/审计、存量接管与迁移工具、自研 provider 与 kubeadm 更新扩展、可观测查询代理、MCP 授权面与审批、GPU 算力 MVP 与 AI Conformance、信创 OS 与 arm64、support bundle 与 CNCF 认证标为 high 或 MVP 必交付，合计明显超出 7 人团队的首发能力。同时设计要求“AI 助手与算力套件并重”，而 kubesphere-landscape 的结论是 AI 助手与 MCP 已不是差异点，ai-compute 自己也建议分阶段。

**建议的处理**：按差异化收敛首发范围为三项：已有主机离线装机与升级、多集群纳管加“角色编译为原生 RBAC”的多租户、扩展框架与不可撤回的离线供应链，其余一律降级。MCP 端点以只读方式随内核首发，AI 助手与算力套件作为首发后的官方扩展（算力先做 GPU Operator + HAMi + Kueue 最小集），把设计里的“两者并重”改为“内核提供协议与扩展点，套件分阶段”。信创与 arm64 首发只保证制品流水线多架构，Kubernetes 一致性认证排在 AI Conformance 之前。
