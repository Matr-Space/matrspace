# 调研 01：集群生命周期（Cluster API、已有主机、原地更新）

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核结论：原结论主干成立——CAPI + CABPK/KCP + 自研「已有主机」infra provider 符合 v1beta2 契约，BYOH 停滞（最后发布 2023-11-01），InPlaceUpdates 在 v1.14.4 与 v1.15.0-beta.0 中都仍是 Alpha、默认关闭且无回滚，未发现面向 kubeadm 的现成扩展（CAPI 自带的测试扩展只伪造更新），v1beta1 在 v1.16（2027-04）停止 serve。主要修正：v1.15（beta.0 于 2026-11-03 发布，正式版计划 2026-12-08）新增 affectsAvailability / allowedOperations，改变了「原地更新必须先有缓冲机」的前提；v1.14.1 起已支持 K8s v1.37；原地实现不止 k0s 与 RKE2（Canonical CK8s 有自有机制），SUSE 的 RKE2 扩展文档只存在于未发布的 v0.28-dev；Oracle CNE、Sidero 停更理由、BYOH issue 数三处表述有误或无法核实。复核方式说明：WebSearch 只成功 2 次即触及会话共享的搜索额度上限、WebFetch 持续报错，其余全部改为直接抓取约 50 个一手页面（GitHub 发布源、带 tag 的源码与文档、官方与厂商博客）完成，未达到 8 次搜索的要求。

## 论断核对

### 1. 【原始1】Cluster API 已支持原地更新扩展机制，可用于不替换机器的升级

**结论：成立**

查到：v1.12 引入 CanUpdateMachine / CanUpdateMachineSet / UpdateMachine，v1.14.4 与 v1.15.0-beta.0（2026-11-03）的 feature.go 中 InPlaceUpdates 与 RuntimeSDK 均为 Alpha、默认关闭，官方文档写明实验特性不受兼容性与弃用承诺约束。新增：v1.15.0-beta.0 给 hook 响应加了 affectsAvailability、allowedOperations 与 RetryAfterSeconds（#14200/#14195/#14367/#14378/#14350），v1.15.0 计划 2026-12-08 发布。维护者在 2026-01-27 的博客中称原地更新最适合不需要 drain 或重启 Pod 的变更，工作负载必然受扰时直接滚动替换。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/feature/feature.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.15.0-beta.0/feature/feature.go>
  - <https://github.com/kubernetes-sigs/cluster-api/releases/tag/v1.15.0-beta.0>
  - <https://kubernetes.io/blog/2026/01/27/cluster-api-v1-12-release/>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/experimental-features/experimental-features.md>

### 2. 【隐含】存在可直接用于 kubeadm 集群做 K8s 版本原地升级的现成扩展

**结论：不成立**

查到：CAPI 仓库自带的 in-place 测试扩展在源码中注明只是伪造更新、不真正应用变更，提案测试计划只承诺 CI 用的 CAPD Kubeadm Updater，官方 provider 列表（main）的 Runtime Extensions 一节只登记 Nutanix CAREN 与 k0smotron。已有实现都绑定发行版：k0smotron v2.1.0（2026-08-06，仅 k0s 版本，experimental）、CAPRKE2 v0.25.0（2026-05-28）起的 in-place 契约、Canonical CK8s 的注解驱动机制；Microsoft cluster-api-inplace-updater 最后提交 2024-06-06、无发布、README 仍是脚手架模板。推断：kubeadm 扩展与主机侧执行器须自研；受搜索额度限制未对第三方仓库做穷尽检索，结论是「上游不提供、官方列表无登记」。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/test/extension/handlers/inplaceupdate/handlers.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/proposals/20240807-in-place-updates.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/book/src/reference/providers.md>
  - <https://blog.k0sproject.io/posts/k0smotron-v2.1.0-worker-inplace-upgrades/>
  - <https://github.com/rancher/cluster-api-provider-rke2/releases/tag/v0.25.0>
  - <https://github.com/canonical/cluster-api-k8s/blob/main/docs/proposals/001-in-place-upgrades.md>
  - <https://github.com/microsoft/cluster-api-inplace-updater>

### 3. 【隐含】原地更新可覆盖所有集群形态（含单节点/单控制面），失败可自动回滚

**结论：不成立**

查到（v1.14.4 与 v1.15.0-beta.0 提案 Non-Goals）：不提供回滚，只支持一个 update extension，单节点集群免重装的原地更新是 future goal；worker 的 OnDelete 策略不做原地更新。v1.14 中原地更新的 Machine 一律视为不可用，KCP maxSurge=1 时须先建新 Machine，而 KCP 准入 webhook 规定 maxSurge=0（scale-in）要求副本数至少 3（源码已核对，原文标为推断）。更正：v1.15.0-beta.0 起扩展可声明 affectsAvailability=false，此时即使 KCP maxSurge=1 或 MD maxUnavailable=0 也立即原地更新、不建缓冲机，但 issue 明确提醒对控制面要格外谨慎。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/proposals/20240807-in-place-updates.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.15.0-beta.0/docs/proposals/20240807-in-place-updates.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/experimental-features/runtime-sdk/implement-in-place-update-hooks.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/controlplane/kubeadm/webhooks/admission/kubeadmcontrolplane.go>
  - <https://github.com/kubernetes-sigs/cluster-api/issues/14160>

### 4. 【原始2】面向已有主机/SSH 的 CAPI infrastructure provider 生态不足（如 BYOH 基本停滞），需要自研

**结论：成立**

查到：BYOH 仓库未归档、Apache-2.0，最后发布 v0.5.0（2023-11-01），main 最后提交 2024-02-22，README 无弃用声明，仍列在 CAPI 官方 provider 列表与 clusterctl 内置列表中。CAPKK 代码仍在 KubeKey 仓库（api/capkk/infrastructure/v1beta1、builtin/capkk），go.mod 依赖 cluster-api v1.9.2（v1.9 自 2025-12-18 起 EOL）。推断：对 kubeadm + 离线 + 原地升级这一组合，自研成立，但并非无可借鉴（见下一条）。

来源：
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost/releases>
  - <https://cluster-api.sigs.k8s.io/reference/providers>
  - <https://github.com/kubesphere/kubekey/blob/main/go.mod>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/release-1.14/docs/book/src/reference/versions.md>

### 5. 【隐含】目前没有活跃维护的 SSH 类 CAPI infra provider

**结论：已过时**

查到：k0smotron v2.3.1（2026-10-29，Apache-2.0）提供 RemoteMachine / PooledRemoteMachine，2026-11-13 仍有 RemoteMachine 相关提交；文档称可配任意 bootstrap provider 但团队主要只测 k0s，非 k0s 引导的清理要靠 customCleanUpCommands。源码显示其 SSH provisioner 只执行引导数据中的文件与命令两部分，main 仍依赖 cluster-api v1.13.6，RemoteMachine 自身 API 版本为 v1beta1。补充：2026 年新出现 Kairos Fleet provider（v0.1.3，2026-09-17），按组认领预登记节点，但仅限 Kairos OS + k3s/k0s、不支持 HA 控制面，不是 kubeadm 已有主机方案。

来源：
  - <https://github.com/k0sproject/k0smotron/blob/main/docs/capi-remote.md>
  - <https://github.com/k0sproject/k0smotron/releases>
  - <https://github.com/k0sproject/k0smotron/blob/main/internal/controller/infrastructure/ssh_provisioner.go>
  - <https://github.com/k0sproject/k0smotron/blob/main/go.mod>
  - <https://github.com/kairos-io/cluster-api-provider-kairos-fleet>

### 6. 【原始3】kubeadm bootstrap provider + KubeadmControlPlane 可以和自定义 infrastructure provider 组合使用

**结论：成立**

查到：v1beta2 InfraMachine 契约的必选项是资源定义、providerID、initialization completed 等，与 bootstrap/control-plane provider 解耦；「support for in-place changes」是可选规则，要求 InfraMachine 控制器忽略原地变更或与 Update Extension 协同。v1.14 起 CABPK 会写入控制面版本文件，供 worker 获取匹配的 kubeadm 二进制（#13433）。推断：已有主机 provider 需自行在主机上备好对应版本的 kubeadm/kubelet 并执行 CABPK 生成的引导数据（BYOH 靠主机 agent、RemoteMachine 靠 SSH），这是主要工作量。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/developer/providers/contracts/infra-machine.md>
  - <https://github.com/kubernetes-sigs/cluster-api/releases/tag/v1.14.0>
  - <https://github.com/k0sproject/k0smotron/blob/main/docs/capi-remote.md>

### 7. 【隐含】Cluster API 当前稳定版与 API 版本可作为设计基线

**结论：成立**

查到：最新稳定版 v1.14.4（2026-11-03），v1.14.0 发布于 2026-08-11，v1.15.0-beta.0 于 2026-11-03 发布、v1.15.0 计划 2026-12-08；API 版本 v1beta2。更正支持矩阵：v1.14.0 发布时为管理集群 v1.33–v1.36、工作集群 v1.31–v1.36，自 v1.14.1 起两者上限都扩到 v1.37。每个 minor 约 12 个月支持（8 个月标准 + 4 个月维护），v1.12 现处维护期并将在 v1.15.0 发布时 EOL，v1.14 在 v1.16.0 发布时进入维护期。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/releases>
  - <https://github.com/kubernetes-sigs/cluster-api/releases/tag/v1.14.0>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/release-1.14/docs/book/src/reference/versions.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/book/src/reference/versions.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/release/releases/release-1.15.md>

### 8. 【隐含】新 provider 可以沿用 v1beta1 契约

**结论：已过时**

查到：v1beta1 自 v1.11 起弃用，版本页与 issue #11920 写明 v1.16（2027-04）停止 serve、v1.19（2028-04）彻底移除，v1beta1 契约兼容同在 v1.16 视为 EOL。v1.14.0 发布说明要求 provider 尽快实现 v1beta2 契约。v1.14 新增独立 API module（sigs.k8s.io/cluster-api/api，#13762），CAAPH 与 CAPRKE2 的 go.mod 已在引用。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/book/src/reference/versions.md>
  - <https://github.com/kubernetes-sigs/cluster-api/issues/11920>
  - <https://github.com/kubernetes-sigs/cluster-api/releases/tag/v1.14.0>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/blob/main/go.mod>
  - <https://github.com/rancher/cluster-api-provider-rke2/blob/main/go.mod>

### 9. 【隐含】KubeKey 仍在维护且许可为 Apache-2.0

**结论：成立**

查到：KubeKey v4.0.10 发布于 2026-11-13，main 当日有提交，LICENSE 为 Apache-2.0；README 自述为参考 Ansible 流程设计的任务流执行工具，提供离线制品导出与 kk upgrade cluster，组件文档的版本表覆盖 K8s 1.23–1.37。The Register 2025-08-01 报道 KubeSphere 停止开源版下载，官方于 2025-10-09 发布免费 Community Edition。推断：单一厂商治理是复用其代码时的风险点。

来源：
  - <https://github.com/kubesphere/kubekey/releases>
  - <https://github.com/kubesphere/kubekey/blob/main/LICENSE>
  - <https://github.com/kubesphere/kubekey/blob/main/README.md>
  - <https://github.com/kubesphere/kubekey/blob/main/docs/en/installation/components.md>
  - <https://www.theregister.com/2025/08/01/kubesphere_open_source_edition/>
  - <https://kubesphere.io/news/kubesphere-community-edition-ga-announcement/>

### 10. 【隐含】Talos 路线的 CAPI provider 有厂商持续投入，可作为等价替代

**结论：已过时**

查到：Sidero Labs 2026-08-19 发文确认不再开发新功能、新合同不再覆盖 CABPT/CACPPT，移交社区并推动迁往 kubernetes-sigs（明确不承诺日期），CABPT 的 README 已加「不再积极开发」提示。更正：博客给出的「为何现在」是团队小、投入与使用量及收入不成比例，「替换式模型与 Talos 原地管理不匹配」是其 2023 年不让 Omni 采用 CAPI 的理由；公告后仍有发布（CABPT v0.6.13 于 2026-09-18，CACPPT v0.6.0-alpha.0 于 2026-10-29）。Sidero Metal 的 README 也写明不再积极开发（已核对一手页面，最新 v0.6.15 于 2026-09-22）。

来源：
  - <https://www.siderolabs.com/blog/talos-linux-capi-community-maintenance>
  - <https://github.com/siderolabs/cluster-api-bootstrap-provider-talos/blob/main/README.md>
  - <https://github.com/siderolabs/cluster-api-bootstrap-provider-talos/releases>
  - <https://github.com/siderolabs/cluster-api-control-plane-provider-talos/releases>
  - <https://github.com/siderolabs/sidero/blob/main/README.md>

### 11. 【隐含】Metal3 / Tinkerbell 可以覆盖「保留现有操作系统的已有主机」场景

**结论：不成立**

查到：CNCF 2025-08-27 博客确认 Metal3 成为 Incubating，并描述其流程为登记裸机、置备操作系统镜像（基于 Ironic），CAPM3 最新 v1.14.2（2026-10-16）；Tinkerbell CAPT 最新 v0.7.0（2026-04-27），2026-11-09 仍有提交。两者是重装系统的裸机置备方案，不是 SSH 接管已装好 OS 的主机。Metal3 依赖 Redfish/IPMI、Tinkerbell 走网络引导属通用知识，本次未逐项核对一手文档。

来源：
  - <https://www.cncf.io/blog/2025/08/27/metal3-io-becomes-a-cncf-incubating-project/>
  - <https://github.com/metal3-io/cluster-api-provider-metal3/releases>
  - <https://github.com/tinkerbell/cluster-api-provider-tinkerbell/releases>

### 12. 【隐含】CAPI 生态有可用的 addon 管理方案（ClusterResourceSet / CAAPH）

**结论：成立**

查到：ClusterResourceSet 文档标注 GA（addons.cluster.x-k8s.io/v1beta2），定位为基础方案、高级用例须用 addon provider，且删除 CRS 不会删除目标集群里已下发的资源。CAAPH 最新 v0.6.4（2026-04-27），API 目录只有 v1alpha1，metadata.yaml 显示 v0.5 起为 v1beta2 契约，main 依赖 cluster-api v1.14.3，2026-11-09 仍有依赖更新提交。

来源：
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/cluster-resource-set.md>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/releases>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/blob/main/metadata.yaml>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/blob/main/go.mod>

## 生态现状

- **Cluster API core** — v1.14.4（2026-11-03）为最新稳定版；v1.15.0-beta.0 同日发布，v1.15.0 计划 2026-12-08；API v1beta2，每 4 个月一个 minor，每个 minor 支持约 12 个月。
  - 与本设计的关系：设计基线。v1.14 的亮点是独立 API module、升级计划可观测、KCP 容错；原地更新的 affectsAvailability / allowedOperations 要到 v1.15 才有。
  - <https://github.com/kubernetes-sigs/cluster-api/releases>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/book/src/reference/versions.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/release/releases/release-1.15.md>
- **CAPI in-place updates（InPlaceUpdates feature gate）** — v1.12 引入；v1.14.4 与 v1.15.0-beta.0 均为 Alpha、默认关闭，依赖同为 Alpha 的 RuntimeSDK（hook API 为 hooks.runtime.cluster.x-k8s.io/v1alpha1）。只允许一个 extension、无回滚，单节点免重装为 future goal；毕业标准只写「社区采用与 API 稳定」，无时间表。
  - 与本设计的关系：设计中「原地升级」唯一的上游承载机制，但只是编排协议：仓库内的测试扩展只伪造更新，真正执行 kubeadm upgrade 的扩展和主机 agent 要自研。提案示例中的 kcp-version-update 扩展正是通过主机 agent 升级软件包并执行 kubeadm upgrade。
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.15.0-beta.0/feature/feature.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.15.0-beta.0/docs/proposals/20240807-in-place-updates.md>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/test/extension/handlers/inplaceupdate/handlers.go>
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.15.0-beta.0/api/runtime/hooks/v1alpha1/inplaceupdate_types.go>
- **BYOH（vmware-tanzu/cluster-api-provider-bringyourownhost）** — 未归档但停滞：最后发布 v0.5.0（2023-11-01），main 最后提交 2024-02-22，Apache-2.0；README 无弃用声明。
  - 与本设计的关系：主机 agent + kubeadm 的先例，可借鉴 installer 契约与主机登记模型，不能作为依赖。NVIDIA Base Command Manager 文档写明其 CAPI provider 是 BYOH 的衍生品，说明需求真实存在。
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost/releases>
  - <https://docs.nvidia.com/base-command-manager/product-manuals/11/containerization/kubeclusterapi.md>
- **k0smotron RemoteMachine（SSH）与 Kairos Fleet 等主机池类 provider** — k0smotron v2.3.1（2026-10-29），并行维护 v1.10.x（v1.10.11，2026-11-04）；RemoteMachine + PooledRemoteMachine 主机池，支持 useSudo 与自定义清理命令，main 依赖 cluster-api v1.13.6。Kairos Fleet provider v0.1.3（2026-09-17，Apache-2.0）是 2026 年新出现的预登记节点池 provider，仅限 Kairos OS。
  - 与本设计的关系：k0smotron 是已查到的唯一活跃 SSH 类 CAPI infra provider，官方称可配任意 bootstrap provider 但主要测 k0s，是自研前必须评估的对象。Kairos Fleet 的「节点回连 + 按组认领/释放」可作 agent 出站模型的参考，但不适用于 Ubuntu/Rocky 等通用 OS。
  - <https://github.com/k0sproject/k0smotron/releases>
  - <https://github.com/k0sproject/k0smotron/blob/main/docs/capi-remote.md>
  - <https://github.com/k0sproject/k0smotron/blob/main/go.mod>
  - <https://github.com/kairos-io/cluster-api-provider-kairos-fleet>
- **KubeKey 与 CAPKK** — KubeKey v4.0.10（2026-11-13），Apache-2.0，非常活跃；CAPKK 代码仍在仓库（api/capkk/infrastructure/v1beta1）但依赖 cluster-api v1.9.2，README 的文档导航不再介绍 CAPI 用法。
  - 与本设计的关系：离线制品导出、OS 依赖包、kk upgrade cluster 的升级流程值得参考；CAPKK 不宜作为依赖（推断：它停留在 v1beta1 契约）。
  - <https://github.com/kubesphere/kubekey/releases>
  - <https://github.com/kubesphere/kubekey/blob/main/README.md>
  - <https://github.com/kubesphere/kubekey/blob/main/go.mod>
  - <https://github.com/kubesphere/kubekey/blob/main/docs/en/installation/upgrade-cluster.md>
- **Metal3 / Tinkerbell** — Metal3 为 CNCF Incubating（2025-08-27 公告），CAPM3 v1.14.2（2026-10-16）；Tinkerbell CAPT v0.7.0（2026-04-27），2026-11-09 仍有提交。
  - 与本设计的关系：解决的是从裸金属置备操作系统镜像的问题，与首发的「已有主机」场景互补而非替代；可作为后续的裸机置备扩展对接。
  - <https://www.cncf.io/blog/2025/08/27/metal3-io-becomes-a-cncf-incubating-project/>
  - <https://github.com/metal3-io/cluster-api-provider-metal3/releases>
  - <https://github.com/tinkerbell/cluster-api-provider-tinkerbell/releases>
- **Kubespray / Kubean / KubeOne** — Kubespray v2.32.0（2026-09-22），默认 K8s 1.36、要求 ansible-core 2.19；Kubean v0.40.1（2026-11-05），CNCF Sandbox，Apache-2.0，以 CRD + Job 运行 Kubespray 并随版本发布离线包。补充 KubeOne v1.15.0（2026-11-13），Apache-2.0，Go 实现的 kubeadm 安装与升级工具。
  - 与本设计的关系：替代路线：成熟、发行版矩阵广；Kubespray/Kubean 的代价是 Ansible/Python 运行时、Job 式一次性执行而非持续调谐，且不产出 CAPI Machine 对象（均为推断）。KubeOne 可作为 Go + kubeadm 升级编排的参考实现，其离线能力与 OS 矩阵本次未核对。
  - <https://github.com/kubernetes-sigs/kubespray/releases/tag/v2.32.0>
  - <https://github.com/kubean-io/kubean/blob/main/README.md>
  - <https://github.com/kubean-io/kubean/releases>
  - <https://github.com/kubermatic/kubeone/releases>
  - <https://github.com/kubermatic/kubeone/blob/main/pkg/tasks/tasks.go>
- **k0s / RKE2 / Canonical K8s 发行版路线** — CAPRKE2 v0.27.2（2026-11-11），v0.25.0（2026-05-28）起支持 CAPI in-place 契约；SUSE 的操作文档只存在于未发布的 v0.28-dev（tech preview、仅控制面 K8s 版本、不支持 air-gap、需至少 3 个控制面），v0.27/v0.26 同路径为 404。k0smotron 控制面原地升级早已由 autopilot 独立实现，v2.1.0（2026-08-06）才经 CAPI hook 覆盖 worker；Canonical CK8s provider（v0.6.3，2026-10-02）用 Machine 注解触发原地升级。
  - 与本设计的关系：这些实现都依赖发行版自带的单体升级机制（换二进制或刷新 snap），没有一个面向 kubeadm。走这条路可以拿到现成的原地升级，代价是偏离 kubeadm 并绑定各自厂商的发行节奏。
  - <https://github.com/rancher/cluster-api-provider-rke2/releases>
  - <https://github.com/rancher/cluster-api-provider-rke2/releases/tag/v0.25.0>
  - <https://documentation.suse.com/cloudnative/cluster-api/v0.28/en/operator/in-place-updates.html>
  - <https://blog.k0sproject.io/posts/k0smotron-v2.1.0-worker-inplace-upgrades/>
  - <https://documentation.ubuntu.com/canonical-kubernetes/latest/capi/howto/in-place-upgrades/>
  - <https://github.com/canonical/cluster-api-k8s/releases>
- **Talos CAPI providers** — Sidero 于 2026-08-19 宣布停止新功能开发与新商业支持，移交社区并推动迁往 kubernetes-sigs（无日期）；CABPT 最新稳定版 v0.6.13（2026-09-18），CACPPT v0.6.0-alpha.0（2026-10-29）。
  - 与本设计的关系：Talos 需要替换操作系统，与 Ubuntu/Rocky/Alma/Debian 支持矩阵冲突，且原厂已停止投入，不适合作为首发方案。
  - <https://www.siderolabs.com/blog/talos-linux-capi-community-maintenance>
  - <https://github.com/siderolabs/cluster-api-bootstrap-provider-talos/releases>
  - <https://github.com/siderolabs/cluster-api-control-plane-provider-talos/releases>
- **ClusterResourceSet 与 CAAPH** — CRS 已 GA，strategy 支持 ApplyOnce / Reconcile 且不可变更；CAAPH v0.6.4（2026-04-27），API v1alpha1，v1beta2 契约，2026-04 之后无新发布但 2026-11-09 仍有依赖更新提交。
  - 与本设计的关系：CRS 适合装机时投放 CNI 等最小清单；CAAPH 可做 Helm 类 addon，但 API 未稳定，且与平台自身的 OCI 扩展框架职责重叠（后半句为推断）。
  - <https://github.com/kubernetes-sigs/cluster-api/blob/v1.14.4/docs/book/src/tasks/cluster-resource-set.md>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/releases>
  - <https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm/blob/main/metadata.yaml>

## 建议

1. **（把握：高）** 把设计中的「原地升级」从「CAPI 已有能力」改写为独立自研组件：kubeadm Update Extension（Runtime Extension webhook）加主机侧执行器，首版只声明 K8s patch/minor 版本、kubelet 配置、证书/凭据三类变更，其余一律回落到替换式 rollout。hook 响应按 v1.15 的字段设计：affectsAvailability 只对确实不扰动工作负载的变更置 false，并用 allowedOperations 在不允许重置主机的集群上显式阻断 Replace 回落。
   - 理由：InPlaceUpdates 在 v1.14.4 与 v1.15.0-beta.0 均为 Alpha，CAPI 自带的只是伪造更新的测试扩展，已有实现都绑定 k0s/RKE2/CK8s；按字段声明能力正是 CanUpdateMachine 的协议语义。allowedOperations 的用法是推断，且这些字段属 Alpha hook API，正式版前仍可能变化。
2. **（把握：高）** 为已有主机定义不依赖 Alpha 特性的默认升级路径：先删后建的同机重置重入（drain、kubeadm reset、清理后重新认领同一主机并 join），控制面在 3 副本及以上时默认 maxSurge=0，worker 默认 maxSurge=0 且 maxUnavailable>=1；原地更新作为显式开启的实验选项。
   - 理由：原地更新无回滚且属 Alpha；默认情况下 KCP maxSurge=1 必须先创建新 Machine，没有空闲主机的池会卡住，而 KCP webhook 只在副本数不少于 3 时才允许 maxSurge=0。v1.15 的 affectsAvailability=false 可免去缓冲机，但不适用于会重启控制面组件的 K8s 版本升级（后半句为推断）。
3. **（把握：中）** 在支持矩阵里写明单控制面（含单节点）集群的升级前提：要么准备一台备用主机走 maxSurge=1，要么走单独的停机升级流程（平台在 CAPI rollout 之外编排 kubeadm upgrade，或在 v1.15+ 下显式接受停机的原地更新），不承诺无中断。
   - 理由：KCP 不允许 1 副本使用 maxSurge=0，提案（含 v1.15.0-beta.0 版本）仍把单节点免重装的原地更新列为 future goal；离线裸机首发场景里小规模集群很常见（后半句为推断）。
4. **（把握：中）** 自研前安排一次限时验证：用 k0smotron RemoteMachine + CABPK/KCP 在目标 OS 矩阵上跑通装机、扩缩、清理和先删后建升级，据此在「上游贡献/复用」和「自研」之间做决定；自研时沿用 PooledRemoteMachine 式主机池与认领模型。验证清单要包含 CABPK cloud-config 中文件与命令以外的段落是否被执行，以及它尚未跟进 CAPI v1.14 带来的影响。
   - 理由：RemoteMachine 是已查到的唯一活跃 SSH 类 provider，官方声称兼容任意 bootstrap provider 但主要只测 k0s；源码显示其 SSH provisioner 只处理引导数据里的文件与命令，main 依赖 cluster-api v1.13.6。它能否承载 kubeadm 需要实测才能下结论（推断）。
5. **（把握：中）** 把 SSH 限定为首次引导通道：SSH 只用于安装主机 agent，之后的升级、原地更新与清理走 agent 出站连接，与平台已有的 pull 模式薄 agent 合并设计；SSH 凭据用完即可轮换或撤销。
   - 理由：原地更新提案的示例扩展就是通过主机 agent 升级软件包并执行 kubeadm upgrade，其安全模型一节也把「SSH 访问主机」列为需各扩展自行界定的高权限。长期由 hub 持有全部主机的 SSH 私钥并要求入站可达，与出站反向隧道的整体架构相悖（推断）。
6. **（把握：高）** provider 从第一天起只实现 v1beta2 契约并引用独立 API module（sigs.k8s.io/cluster-api/api）；开发期以 v1.14.x 为基线，首个对外版本对齐 v1.15.x（计划 2026-12-08 发布）。在 LTS 方案里写明 CAPI 每个 minor 仅约 12 个月支持，平台 LTS 需自行承担 CAPI 的回补，或规定每 4–8 个月跨一个 minor 的升级节奏。
   - 理由：v1beta1 在 v1.16（2027-04）停止 serve、契约兼容同时 EOL，v1.19（2028-04）彻底移除；v1.14 在 v1.16.0 发布时即进入维护期，而原地更新的新 hook 字段只在 v1.15 才有。「首发对齐 v1.15」是基于这些日期的推断，上游支持周期短于商业 LTS 通常承诺的年限。
7. **（把握：中）** 不把 Kubespray/Kubean 或 KubeKey 作为主路径封装，也不依赖 CAPKK；复用它们的离线制品思路（Kubean 随版本发布的离线包、KubeKey 的制品导出），kubeadm 升级编排可参考 KubeOne 的 Go 实现，并提供对这些工具所建集群的只纳管（导入）能力。保持 infra provider 与 bootstrap 无关，为日后增加 k0s/RKE2 发行版选项留口，Talos 不列入首发。
   - 理由：Ansible Job 式执行与 Go 微内核加 CRD 调谐模型不一致（推断），CAPKK 停在已 EOL 的 cluster-api v1.9.2。k0s/RKE2 已有原地更新实现，而 Talos 的 CAPI provider 已被原厂停止投入且需要替换 OS，与支持矩阵冲突。
8. **（把握：中）** addon 分层写进设计：装机期最小清单（CNI 等）用 ClusterResourceSet 或 provider 内置步骤，其余组件走平台自身的 OCI 扩展框架；若采用 CAAPH，需封装在平台 API 之后并自带离线 OCI 仓库。
   - 理由：CRS 官方定位为基础方案且删除时不清理目标集群资源；CAAPH 仍是 v1alpha1、2026-04 后无新发布，直接暴露给用户会把 API 不稳定性传导出去（后半句为推断）。

## 未决问题

- 复核方法的缺口：WebSearch 只成功 2 次即触及会话共享的搜索额度上限，其余核实都是直接打开已知的一手页面；因此「是否存在未登记的第三方 kubeadm 原地升级扩展或新的 kubeadm 已有主机 provider」只做了上游列表级排查，结论是「未发现」而非「不存在」，建议补一轮搜索。
- InPlaceUpdates 何时升 Beta、何时放开多 extension 限制：v1.15.0-beta.0 仍为 Alpha，提案的毕业标准只写社区采用与 API 稳定，没有时间表；v1.15.0 正式版说明尚未发布（计划 2026-12-08）。
- v1.15 的 affectsAvailability / allowedOperations / RetryAfterSeconds 属 Alpha hook API，正式版前字段是否还会变动未知；用 allowedOperations 阻断已有主机被 Replace 的做法没有查到上游示例。
- k0smotron RemoteMachine 与 CABPK/KCP 组合的实际可用性（cloud-config 解析覆盖度、清理、控制面端点处理）：只有官方的兼容性声明和源码线索，没有查到第三方生产案例。
- BYOH 是否有正式的弃用或迁移结论：仓库未归档、README 无声明；搜索结果里有一条「Migration Request for BringYourOwnHost provider」邮件列表帖子，但未打开核对内容与结果。
- Talos CAPI providers 迁往 kubernetes-sigs 的完成时间与新维护者：Sidero 明确不承诺日期。
- Kubespray / Kubean 的离线能力细节与完整 OS 矩阵、KubeOne 的离线支持与 SSH 执行方式：本次只核对了版本、许可与发布说明要点。
- 自研原地升级在离线环境下如何分发 kubeadm/kubelet/containerd 制品并校验（cosign）：SUSE 文档明确其扩展尚不支持 air-gap，k0smotron 的离线行为未核对，需要自行设计。
