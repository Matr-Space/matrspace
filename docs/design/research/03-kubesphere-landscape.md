# 调研 03：KubeSphere 现状与同类平台格局

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核方式受限：本轮 WebSearch 配额已耗尽（0 次搜索成功）、WebFetch 报 socket 错误，所有结论均改为用 curl 直接抓取 GitHub、官方文档、CNCF 与 kubernetes.io 的一手页面逐条重核，没有做搜索引擎检索，所以"是否存在未被提及的新竞品"覆盖不足。站得住的：KubeSphere 开源发行仍中断（GitHub 停在 v4.1.3、LICENSE 带附加条款、console 仓库 404）、Dashboard 归档与 Headlamp 入 SIG UI、Rancher 2.13–2.15 的 CAPI 路线，以及绝大多数版本号、日期、许可证。主要改动：KubeSphere 产品已到 v4.3.0（含基于 HolmesGPT 的 Copilot），社区版文档写明 128 vCPU 且仅 1 个集群、许可证有有效期；Rancher AI 助手 Liz 的仓库是 Apache-2.0 且支持社区版 Rancher，Rancher 的 Gateway API 只是自身安装的暴露方式；"SSH 已有主机 CAPI provider 是空位"不成立（CAPKK、k0smotron RemoteMachine 已存在，CAPI v1.12 已有原地更新扩展）。

## 论断核对

### 1. KubeSphere 开源版于 2025 年 8 月暂停下载与免费技术支持

**结论：成立**

事实成立，日期为 2025-07-31：issue #6550 当日发布并落款，称自发布之日起暂停开源版下载链接并停止免费技术支持。同帖用户报告"镜像拉不到，生产 ks 瘫痪 12h""应该提前发时间表"。V2EX 帖内有用户称 Docker Hub 镜像随后被恢复（用户说法，未见官方声明）。

来源：
  - <https://github.com/kubesphere/kubesphere/issues/6550>
  - <https://v2ex.com/t/1149037>

### 2. KubeSphere v4 采用 LuBan 可插拔架构（内核 + 扩展）

**结论：成立**

官方公告写明 2024-10-10 发布 KubeSphere v4（开源版）与 LuBan 架构，原文为"provides a pluggable microkernel for extensions"，功能组件以扩展形式接入。v4.3.0 社区版文档仍表述为"微内核+扩展组件的架构"。

来源：
  - <https://kubesphere.io/news/kubesphere-v4-ga-announcement/>
  - <https://docs.kubesphere.com.cn/v4.3.0/01-intro/04-editions/01-community/>

### 3. Headlamp 已进入 kubernetes-sigs，Kubernetes Dashboard 不再是可依赖的官方 UI 基线

**结论：成立**

kubernetes-sigs/headlamp 为 Apache-2.0，最新 0.46.0（2026-10-15）；Kubernetes 官方博客 2026-01-22 写明 Headlamp 已正式成为 SIG UI 的一部分。kubernetes/dashboard 于 2026-01-21 归档并迁至 kubernetes-retired，README 称因缺少维护者不再维护并建议改用 Headlamp，最后一个 chart 为 7.14.0（2025-10-30）。

来源：
  - <https://github.com/kubernetes-sigs/headlamp/releases>
  - <https://kubernetes.io/blog/2026/01/22/headlamp-in-2025-project-highlights/>
  - <https://github.com/kubernetes-retired/dashboard>
  - <https://kubernetes.io/blog/2026/06/01/dashboard-to-headlamp/>

### 4. （设计隐含）KubeSphere 截至 2026-11 未恢复开源发行，许可证仍带附加条款

**结论：成立**

事实：GitHub 最新 release 仍是 v4.1.3（2025-03-24），分支最高 release-4.1，仓库未归档；master 在 2025-06-13 至 2026-03-01 之间只有 1 个提交，之后到 2026-07-15 全是 agent skills。产品本身已到 v4.3.0（官方文档站的最新版本，页面更新时间 2026-10-29，正式发布日未查到），只以需许可证的社区版/企业版分发。LICENSE 为 Apache 2.0 加附加条款（商用分发、SaaS、去 logo 须授权；贡献者须同意维护者有权修改许可证）。

来源：
  - <https://github.com/kubesphere/kubesphere/releases>
  - <https://github.com/kubesphere/kubesphere/commits/master/>
  - <https://github.com/kubesphere/kubesphere/branches/all>
  - <https://docs.kubesphere.com.cn/>
  - <https://raw.githubusercontent.com/kubesphere/kubesphere/master/LICENSE>

### 5. （设计隐含）KubeSphere 前端 console 与 v4.2 之后的源码仍可公开获取、可作参考或 fork 基础

**结论：不成立**

事实：github.com/kubesphere/console 与 kubesphere/ks-installer 返回 404，issue #6570 标题为"ks-console库都删了啊"；2025-08-06 公开信（#6567）称核心价值在后端"而非特定前端实现"。社区组织 openksc 留有 console、ks-installer 等仓库的备份（停在 2025-08 初，受原许可证约束）。推断：v4.2.x/v4.3.0 的 ks-core 与 console 源码未公开（master 无对应提交、无 tag）。

来源：
  - <https://github.com/kubesphere/console>
  - <https://github.com/kubesphere/kubesphere/issues/6570>
  - <https://github.com/kubesphere/kubesphere/issues/6567>
  - <https://github.com/orgs/openksc/repositories?sort=pushed>

### 6. （设计隐含）KubeSphere 社区版是免费且无限制的替代，用户没有迁移动力

**结论：不成立**

社区版 2025-10-09 发布（v4.2.0），须用集群 ID 申请许可证、邮件收取后激活，许可证有有效期、到期需重新申请；公告称单集群上限 128 vCPU，超出进入只读。v4.2.0/v4.2.1/v4.3.0 文档的资源配额写明"最高可支持 128 vCPU 的集群规模，且仅支持 1 个集群"，与公告里列出的"多集群管理"不一致。issue 区有"激活失败""每次操作都要重复输入许可证"等未关闭报告（#6586、#6601、#6606）。

来源：
  - <https://kubesphere.io/news/kubesphere-community-edition-ga-announcement/>
  - <https://docs.kubesphere.com.cn/v4.3.0/01-intro/04-editions/01-community/>
  - <https://docs.kubesphere.com.cn/v4.3.0/03-installation-and-upgrade/02-install-kubesphere/03-activate-ks/>
  - <https://github.com/kubesphere/kubesphere/issues/6586>
  - <https://github.com/kubesphere/kubesphere/issues/6601>

### 7. （问题 1）尚无活跃的 KubeSphere 社区 fork 或继任项目

**结论：成立**

事实："重新组建开源团队"投票 issue #6562（2025-08-01 开帖）首帖 55 个赞同，现已锁定；openksc 只备份了代码、部分镜像和 v4.1.3 文档，仓库更新停在 2025-08-04，并声明受 KubeSphere 许可证与注册商标限制无法公开分发重编译版本。本轮无法做搜索引擎检索，"没有其他 fork"只代表在已核对页面内未见。

来源：
  - <https://github.com/kubesphere/kubesphere/issues/6562>
  - <https://github.com/openksc>

### 8. （设计隐含）以 Cluster API 做生命周期、以 Gateway API 为中心是相对 Rancher 的差异化

**结论：已过时**

CAPI 部分已过时：Rancher v2.13.0（2025-11-25）起以 Turtles 作为默认 CAPI 控制器，v2.14.0（2026-03-26）升到 CAPI v1beta2 并移除内嵌 CAPI，v2.15.0（2026-07-30）把 v2prov 的原生 CAPI infrastructure provider 升为 GA（CAPI v1.13.2）。Gateway API 部分原结论说过头了：v2.14.0 只是"安装 Rancher Helm chart 时可从 ingress 切到 Gateway API"，是 Rancher 自身的暴露方式，不是下游集群的流量管理。KubeSphere v4.2.1 起文档已有"Gateway API 网关/应用路由"管理，所以 Gateway API 相对 KubeSphere 也不是差异点。

来源：
  - <https://github.com/rancher/rancher/releases/tag/v2.13.0>
  - <https://github.com/rancher/rancher/releases/tag/v2.14.0>
  - <https://github.com/rancher/rancher/releases/tag/v2.15.0>
  - <https://docs.kubesphere.com.cn/v4.2.1/>

### 9. （设计隐含）内建 AI 助手 + MCP 是竞品空白，且开源 AI 助手可作差异点

**结论：已过时**

Rancher AI 助手 Liz 是 Supervisor+多 Agent+MCP 架构，带 RBAC、只读模式、用户确认与离线安装；其 agent/mcp/ui 三个仓库在 GitHub 以 Apache-2.0 公开，quick start 前置条件写的是"Rancher Prime/Community Manager 2.13 or above"，并非 Prime 独占。KubeSphere 2025-05 已发布 ks-mcp-server（Apache-2.0），v4.3.0 新增基于 HolmesGPT 的 Copilot v1.0.0（社区版功能清单未列出）。Kite、k8m、Kuboard v4、Headlamp（官方博客 2025-08-07 的 AI Assistant）也都已内建 AI 或 MCP。

来源：
  - <https://documentation.suse.com/cloudnative/rancher-ai/latest/en/quick-start.html>
  - <https://github.com/rancher/rancher-ai-agent>
  - <https://github.com/rancher/rancher-ai-mcp>
  - <https://kubesphere.cloud/docs/kse/release-notes/v4.3.0/>
  - <https://github.com/kubesphere/ks-mcp-server>
  - <https://kubernetes.io/blog/2025/08/07/introducing-headlamp-ai-assistant/>

### 10. （设计隐含）"功能全部 Apache-2.0、无附加条款"在同类平台中是稀缺定位

**结论：成立**

在国内全栈平台范围内成立：KubeSphere 与 Rainbond 是 Apache-2.0 加附加条款，Sealos 是 Sealos Sustainable Use License v1.0（禁止向第三方提供任何形式的云服务），KubePi 是 GPLv3 加附加条款，Kuboard 本体免费但非开源。放到全球则不稀缺：Rancher、Devtron、KKP CE、Cozystack、k0rdent、Kite 都是无附加条款的 Apache-2.0。Portainer 官方博客（2026-09-11）确认 CE 留在 2.x 代码线、3.x 不出 CE 构建，只通过"3 Nodes Free"免费许可提供。

来源：
  - <https://raw.githubusercontent.com/goodrain/rainbond/main/LICENSE>
  - <https://raw.githubusercontent.com/labring/sealos/main/LICENSE.md>
  - <https://raw.githubusercontent.com/1Panel-dev/KubePi/master/LICENSE>
  - <https://www.portainer.io/blog/portainer-3-0-is-coming>
  - <https://github.com/rancher/rancher>
  - <https://raw.githubusercontent.com/kubermatic/kubermatic/main/README.md>

### 11. （设计隐含）首发支持矩阵仅 x86_64 + Ubuntu/Rocky/Alma/Debian 足以覆盖国内裸机离线场景

**结论：无法核实**

没有找到量化的用户数据，无法证实或证伪。旁证（事实）：Kubean README 写明支持 AMD、ARM 及"Kunpeng with Kylin"，KubeClipper README 写明 x86/64 与 arm64，Rancher v2.12.0 起正式支持 ARM64，KubeSphere 2025 年回顾把"一云多芯"政务云列为案例。推断：国内政企场景对 ARM64 与国产 OS 有实际需求。

来源：
  - <https://raw.githubusercontent.com/kubean-io/kubean/main/README.md>
  - <https://raw.githubusercontent.com/kubeclipper/kubeclipper/master/README.md>
  - <https://github.com/rancher/rancher/releases/tag/v2.12.0>
  - <https://kubesphere.io/news/kubesphere-2025-year-in-review/>

### 12. （原建议的前提）"SSH 已有主机 + 原地升级"的 CAPI provider 是竞品空位

**结论：不成立**

事实：KubeKey 主干含 CAPKK（api/capkk/infrastructure/v1beta1，KKCluster 以 SSH 清单管理主机，Apache-2.0），k0smotron 提供基于 SSH 的 Remote Machine infrastructure provider，vmware-tanzu 的 BYOH 仍在但最后发布是 v0.5.0（2023-11-01）。Cluster API v1.12.0（2025-12-09）已加入 KCP 与 MachineDeployment 的 in-place updates（基于 update extension）和 chained upgrades，当前稳定版 v1.14.4（2026-11-03）。推断：CAPKK 的 CAPI 部分自 2025-05 起只有依赖升级、仍声明 v1beta1 契约，k0smotron 绑定 k0s，所以"kubeadm + 离线制品 + 上游原地更新扩展"的组合仍少见，但不是空白。

来源：
  - <https://github.com/kubesphere/kubekey/tree/main/api>
  - <https://raw.githubusercontent.com/kubesphere/kubekey/main/api/capkk/infrastructure/v1beta1/kkcluster_types.go>
  - <https://raw.githubusercontent.com/k0sproject/k0smotron/main/README.md>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost>
  - <https://github.com/kubernetes-sigs/cluster-api/releases/tag/v1.12.0>

## 生态现状

- **KubeSphere（青云）** — 开源发行未恢复：GitHub 停在 v4.1.3（2025-03-24）；社区版 v4.2.0（2025-10-09）、v4.2.1（2026-01-12）、v4.3.0（文档更新于 2026-10-29）需许可证激活，文档写明 128 vCPU 且仅 1 个集群。v4.3.0 新增基于 HolmesGPT 的 Copilot v1.0.0 与许可证增量导入，v4.2.1 起有 Gateway API 网关管理；官方称 2026 年核心每年一版、扩展每季一版。KubeKey 仍是 Apache-2.0 且活跃（v4.0.10，2026-11-13），主干带 CAPKK。
  - 与本设计的关系：直接对标对象；它留下的空位是"可自由分发、无激活、多集群不设限的全功能发行版 + 可信治理"，而不是某个功能。KubeKey 建的存量 kubeadm 集群是最现实的迁移来源，官方只提供"开源版升级到社区版"这一条带许可证的路径。
  - <https://github.com/kubesphere/kubesphere/releases>
  - <https://docs.kubesphere.com.cn/v4.3.0/01-intro/04-editions/01-community/>
  - <https://kubesphere.cloud/docs/kse/release-notes/v4.3.0/>
  - <https://kubesphere.io/news/kubesphere-2025-year-in-review/>
  - <https://github.com/kubesphere/kubekey/releases>
- **Rancher（SUSE）** — Apache-2.0，节奏稳定：v2.12.0（2025-07-31，RKE1 EOL、ARM64 正式支持、可作 OIDC provider）、v2.13.0（2025-11-25，Turtles 默认）、v2.14.0（2026-03-26，CAPI v1beta2、Rancher 自身可用 Gateway API 暴露）、v2.15.0（2026-07-30，CAPI provider GA、K8s 1.36），最新 v2.15.3（2026-10-29）。AI 助手 Liz 的 agent/mcp/ui 仓库为 Apache-2.0，文档 latest 为 1.1.0，前置条件是 Rancher Prime 或 Community 2.13+。
  - 与本设计的关系：最强的开源对手，CAPI 与 AI+MCP 方向都已覆盖且代码开源，Turtles 也能接 kubeadm 类 provider；它没做的是"SSH 已有主机 + kubeadm + 离线原地升级"的一体化流程和以 Gateway API 为中心的下游流量管理。V2EX 讨论里最常见的替代建议是"换 Rancher / K3s+Rancher"。
  - <https://github.com/rancher/rancher/releases/tag/v2.12.0>
  - <https://github.com/rancher/rancher/releases/tag/v2.14.0>
  - <https://github.com/rancher/rancher/releases/tag/v2.15.0>
  - <https://github.com/rancher/rancher-ai-agent>
  - <https://documentation.suse.com/cloudnative/rancher-ai/latest/en/quick-start.html>
  - <https://v2ex.com/t/1149037>
- **Kubernetes Dashboard 与 Headlamp** — Dashboard 于 2026-01-21 归档；Headlamp 归入 SIG UI（kubernetes-sigs），0.46.0（2026-10-15）。Kubernetes 官方博客已发 Headlamp AI Assistant（2025-08-07）以及 2026 年的 Knative、Volcano、Cluster API（均 06-25）、Kubeflow（07-13）、Kueue（10-14）等插件文章，Karpenter 与 KEDA 插件出自 2025 年导师计划。
  - 与本设计的关系：Headlamp 已是事实上的上游可扩展 UI，插件模型与本设计的前端扩展框架直接重叠；AI 算力套件涉及的 Kueue、Kubeflow、Volcano 已有现成插件。
  - <https://github.com/kubernetes-retired/dashboard>
  - <https://github.com/kubernetes-sigs/headlamp/releases>
  - <https://kubernetes.io/blog/2026/06/25/headlamp-cluster-api-plugin/>
  - <https://kubernetes.io/blog/2026/10/14/tracing-kueue-admission-with-headlamp/>
  - <https://kubernetes.io/blog/2025/08/07/introducing-headlamp-ai-assistant/>
- **国内轻量看板：Kuboard、KubePi、Kite、k8m** — Kuboard v4 文档仓库仍在更新（v4 分支 2026-11-12，含内置 MCP Server、写操作强制人工审批），本体免费非开源；KubePi 沉寂近两年后发布 v2.0.0（2026-07-03），最新 v2.0.3（2026-08-18），许可证为 GPLv3 加附加条款。Kite（kite-org/kite，约 3.2k star，Apache-2.0，v0.17.0，2026-11-10）与 k8m（MIT，v0.27.0，2026-11-07，"谁用大模型就用谁的权限执行 MCP"）更新频繁；KubeOperator 已于 2024-07-09 归档。
  - 与本设计的关系：它们已经把"多集群看板 + 按集群授权 + AI/MCP"做成轻量部署，这一层没有门槛。Kite 现已有 OAuth/LDAP/passkey、按集群 RBAC 和审计日志，V2EX 上"公司内部权限管理差强人意"只是 2025-08 的单个用户反馈。
  - <https://github.com/eip-work/kuboard-press>
  - <https://github.com/1Panel-dev/KubePi/releases>
  - <https://raw.githubusercontent.com/1Panel-dev/KubePi/master/LICENSE>
  - <https://raw.githubusercontent.com/kite-org/kite/main/README.md>
  - <https://raw.githubusercontent.com/weibaohui/k8m/main/README.md>
- **国内平台：Rainbond、Sealos、KubeGems** — Rainbond 活跃（v6.10.3，2026-11-06），Apache-2.0 加多租户 SaaS 与 logo 限制；Sealos 自述为"AI-native Cloud Operating System"，许可证是 Sustainable Use License，GitHub 最新发布仍是 v5.1.2-rc6（2026-08-16）。KubeGems 最后正式版 v1.24.10（2025-11-15），2025-12-29 后无提交。
  - 与本设计的关系：国内同类要么带附加条款、要么已停滞，纯 Apache-2.0 定位有辨识度，但要正面回答青云公开信给出的收紧理由（友商去标转售、社区对核心代码贡献不足 1%）。
  - <https://github.com/goodrain/rainbond/releases>
  - <https://raw.githubusercontent.com/labring/sealos/main/LICENSE.md>
  - <https://github.com/labring/sealos/releases>
  - <https://github.com/kubegems/kubegems>
  - <https://github.com/kubesphere/kubesphere/issues/6567>
- **海外平台：OKD、Kubermatic KKP、Devtron、Portainer** — OKD 已进入 5.x（5.0.0-okd-scos.0 于 2026-09-17，最新 5.0.0-okd-scos.7 于 2026-11-14，官网标注当前 5.0、工程候选 5.1）；KKP v2.31.3（2026-10-22），CE 为 Apache-2.0、EE 订阅；Devtron v2.2.1（2026-11-04），Apache-2.0。Portainer 2.45.3 LTS（2026-10-22），官方博客确认 CE 留在 2.x、3.x 以 Kubernetes 优先且不出 CE 构建，2026-11-06 补充说明"Kubernetes-first 而非 Kubernetes-only"。
  - 与本设计的关系：OKD 走自带 OS 的全栈路线，与"已有主机 + 主流发行版"互补；KKP 是 open-core 的参照。Portainer 再次说明"免费版被冻结"是现实风险，可作为全开源承诺的反例。
  - <https://okd.io/>
  - <https://github.com/okd-project/okd/releases>
  - <https://github.com/kubermatic/kubermatic/releases>
  - <https://github.com/devtron-labs/devtron/releases>
  - <https://www.portainer.io/blog/portainer-3-0-is-coming>
- **DaoCloud 开源组件** — 均为 Apache-2.0 且活跃：Kubean v0.40.1（2026-11-05，CNCF Sandbox，基于 kubespray，离线包随版本发布，支持 ARM 与鲲鹏+麒麟）、Clusterpedia v0.9.2（2026-10-28，Sandbox）、HwameiStor v1.1.2（2026-11-01，Sandbox）。HAMi 于 2026-07-02 升为 CNCF Incubating，最新 v2.11.0（2026-11-04）。
  - 与本设计的关系：这些组件可直接复用或对标：Kubean 是离线装机的直接参照，Clusterpedia 可解决 CRD 存储下的跨集群检索，HAMi 晋级降低了 AI 套件的选型风险。"DaoCloud 只开源组件、不开源整合平台"是推断。
  - <https://github.com/kubean-io/kubean/releases>
  - <https://www.cncf.io/projects/kubean/>
  - <https://github.com/clusterpedia-io/clusterpedia/releases>
  - <https://www.cncf.io/projects/hami/>
- **已有主机类 CAPI provider 与上游原地升级能力** — CAPKK（KubeKey 主干 api/capkk，v1beta1 契约，SSH 清单主机，Apache-2.0；CAPI 相关代码自 2025-05 起只有依赖升级）、k0smotron Remote Machine provider（SSH，绑定 k0s）、BYOH（最后发布 v0.5.0，2023-11-01）。Cluster API v1.12.0（2025-12-09）加入 in-place updates 与 chained upgrades，当前 v1.14.4（2026-11-03），v1.15.0-beta.0 已出。
  - 与本设计的关系：自研"已有主机"provider 并非无人区，原地升级也已有上游扩展点；设计应对齐上游 update extension，并说明相对 CAPKK、k0smotron 的取舍。差异点收窄为"kubeadm + 离线制品 + 接管存量集群"的完整度。
  - <https://github.com/kubesphere/kubekey/tree/main/api>
  - <https://raw.githubusercontent.com/k0sproject/k0smotron/main/README.md>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost>
  - <https://github.com/kubernetes-sigs/cluster-api/releases/tag/v1.12.0>
  - <https://github.com/kubernetes-sigs/cluster-api/releases>
- **新出现或复活的开源项目及其架构选择** — 事实：Kite（Go 后端 + React，自带 sqlite 或外置数据库，kubeconfig 接入，桌面版 Beta）、k8m（内嵌 AI/MCP）、复活的 KubeClipper（v1.5.0 于 2026-03-04，最新 v1.7.0 于 2026-09-08，kubeadm + agent、离线、x86/arm64）、Cozystack（v1.7.1，2026-11-13，CNCF Sandbox，裸机上以 REST API 提供托管 K8s/VM/DBaaS）、k0rdent KCM（v1.13.0，2026-11-13，Apache-2.0，基于 CAPI 的多集群管理）。在已核对页面内没有看到治理中立、同时覆盖"生命周期 + 多租户 + 扩展框架"的全栈新项目。
  - 与本设计的关系：轻量项目几乎都走"数据库 + 单体后端 + kubeconfig 直连"，平台型新项目（k0rdent、Cozystack）走 CAPI/Operator。推断：CRD 存储 + agent 反向隧道 + 扩展框架的组合竞争者少，但必须证明安装与资源占用不比轻量方案差太多。
  - <https://raw.githubusercontent.com/kite-org/kite/main/README.md>
  - <https://github.com/kubeclipper/kubeclipper/releases>
  - <https://github.com/cozystack/cozystack>
  - <https://www.cncf.io/projects/cozystack/>
  - <https://github.com/k0rdent/kcm>
- **用户（尤其国内）对替代品最关心的需求** — 从 issue #6550/#6562、V2EX、两篇博客的原帖表述归纳（排序为推断）：一是已发行的镜像、文档、安装包不能被单方下线，要能自建镜像仓和离线包；二是变更要有预告和过渡期，治理不能是"企业控制产品"式的；三是不要许可证激活和规模上限。四是安装器比界面更重要（"kubekey 才重要，管理界面并不 care"），五是公司内部使用需要足够的权限管理，六是存量集群能维持或平滑迁移。
  - 与本设计的关系：这些需求多数是治理与交付属性而非功能点，设计目前只在商业模式一句话里覆盖，需要升格为架构与章程层面的承诺。
  - <https://github.com/kubesphere/kubesphere/issues/6550>
  - <https://github.com/kubesphere/kubesphere/issues/6562>
  - <https://v2ex.com/t/1149037>
  - <https://jimmysong.io/zh/blog/kubesphere-opensource-exit/>
  - <https://blog.vonng.com/en/cloud/kubesphere-rugpull/>

## 建议

1. **（把握：高）** 把"供应链不可撤回"写成一等设计目标与验收标准：所有制品（镜像、Chart、离线包、文档）以 OCI 形式多源发布，可一条命令整体镜像到用户自有仓库并离线校验签名，平台运行时不依赖任何项目方在线服务，文档随版本打包离线可读。
   - 理由：issue #6550 下有用户报告"集群轮转新节点，镜像拉不到，生产 ks 瘫痪 12h"，V2EX 与两篇博客都把镜像和文档被下线列为最不能接受的一点。设计已有 OCI + cosign，但没有把"可完整自托管、可离线校验"列为验收项。
2. **（把握：高）** 在设计与章程中写明"无许可证激活、无许可证有效期、无节点/vCPU/集群数上限、无功能开关"，并补一节治理承诺：商标政策、许可证变更须走公开流程并有过渡期、采用 DCO 而非允许单方改许可的贡献者条款，评估尽早进入中立基金会。
   - 理由：KubeSphere 的 LICENSE 要求贡献者同意"维护者有权修改开源许可证"；社区版需激活、许可证会到期、文档限定 128 vCPU 且仅 1 个集群；openksc 因许可证与注册商标无法分发重编译版本。"进入基金会"是据此做的推断，本轮核对的页面里没有找到用户原话。
3. **（把握：高）** 重写竞品差异化章节：不再把 Cluster API、AI 助手、MCP、"AI 能力开源"列为卖点；Gateway API 改述为"下游集群流量管理以 Gateway API 为中心"（Rancher 只用它暴露自身，KubeSphere 4.2.1 起已有）。主打点收敛为 kubeadm + 已有主机 + 离线制品 + 接管存量集群的完整度、平台角色编译为原生 RBAC 的多租户模型，以及无激活的纯 Apache-2.0 加治理承诺。
   - 理由：Rancher 2.13–2.15 已默认 Turtles、CAPI provider GA；Liz 的三个仓库是 Apache-2.0 且支持社区版 Rancher 2.13+，KubeSphere 4.3.0 也有 Copilot。已有主机类 provider 亦有 CAPKK 与 k0smotron 先例，差异只能落在组合完整度和治理上。
4. **（把握：中）** "已有主机"provider 的原地升级基于 Cluster API v1.12+ 的 in-place update extension 实现，立项前先评估 CAPKK 与 k0smotron Remote Machine 能否复用或需要对标说明。同时增加 adopt 模式和 KubeSphere 迁移工具：免重装接管 KubeKey/kubeadm 存量集群，把 Workspace/Project/角色映射为本平台租户与原生 RBAC。
   - 理由：上游已有原地更新与跨多个小版本的 chained upgrade 扩展点，自造一套会偏离"对齐上游"的原则。存量用户的集群本质是 KubeKey 装的 kubeadm 集群，而官方唯一的升级路径通向需许可证、仅 1 个集群的社区版；"大量用户停在 4.1.x/3.x"来自帖子观感，没有量化数据。
5. **（把握：中）** 把企业级多租户与权限（Workspace 级租户、SSO/LDAP、审计、按集群与命名空间授权）定为 MVP 必交付项，并给内核资源占用与安装步骤设量化目标，明确对标轻量看板的体验下限。
   - 理由：Kite、k8m、KubePi 2.x、Kuboard v4 已把"多集群看板 + 按集群授权 + AI/MCP"做成轻量部署，Kite 已有 OAuth/LDAP/审计。平台必须在租户模型深度上明显胜出；"轻量看板权限不足"目前只有 V2EX 上 2025-08 的单条反馈支撑。
6. **（把握：中）** 前端扩展层在自建 Module Federation 之前先做一次 Headlamp 评估：至少提供 Headlamp 插件兼容层，或把通用资源浏览委托给 Headlamp，自建设计系统只覆盖平台特有页面。
   - 理由：Headlamp 已归入 SIG UI，官方博客 2026 年已发 Cluster API、Kueue、Kubeflow、Knative、Volcano 等插件，与本设计的生命周期和 AI 算力套件高度重叠。7 人团队同时自建设计系统、扩展框架和全部资源页面风险偏高（这一点是推断）。
7. **（把握：高）** MCP 端点与 AI 助手默认只读，写操作必须经用户确认并留审计，支持接入本地模型以满足离线环境；这些作为协议层约束写进设计，而不是 UI 约定。
   - 理由：Rancher Liz 文档列有 RBAC 控制、Read Only 模式、用户确认和离线安装；Kite 要求写操作确认并遵循当前用户 RBAC，Kuboard MCP 对写操作强制人工审批，k8m 以调用者权限执行 MCP，这已是同类的安全基线。设计的 impersonate 执行方向正确，但缺少只读默认与确认机制的明确表述，且首发场景本身是离线环境。
8. **（把握：中）** 支持矩阵不要在架构上写死 x86_64：制品流水线从第一天起产出多架构，OS 适配层做成可插拔，并把 ARM64 与 openEuler/麒麟/UOS 列入有时间表的路线图。
   - 理由：Kubean 明确支持鲲鹏+麒麟，KubeClipper 与 Rancher 2.12 支持 ARM64，KubeSphere 把"一云多芯"当案例。没有量化需求数据，所以先保证架构不设限，再按用户反馈排期。

## 未决问题

- 本轮 WebSearch 配额耗尽、WebFetch 不可用，未做任何搜索引擎检索；"没有其他 KubeSphere fork 或全栈新竞品"只在直接抓取的页面范围内成立，需要补一轮搜索确认。
- KubeSphere v4.3.0 的正式发布日期未查到（文档站页面更新时间为 2026-10-29），v4.2.x/v4.3.0 的 ks-core 源码是否在别处公开仍属推断。
- KubeSphere 社区版到底能否多集群：公告（2025-10-09）列有"多集群管理"，而 v4.2.0–v4.3.0 文档写"仅支持 1 个集群"，两份官方材料不一致。
- CAPKK 的实际成熟度不明：它只声明 v1beta1 契约，CAPI 相关代码自 2025-05 起仅有依赖升级，是否兼容 CAPI v1beta2、是否支持原地升级没有核实。
- V2EX 上有用户称 Docker Hub 上的 KubeSphere 镜像在下线后又被恢复，当前旧版本镜像的可获得性没有核实。
- Liz 虽然代码为 Apache-2.0 且文档写支持 Community 版 Rancher，但其 Helm chart 与镜像的公开分发渠道、对社区版用户是否有功能或支持差别没有核实。
- Kuboard v4 的许可条款细节没有核实，目前只有文档仓库的描述可依据。
- 国内目标用户中 ARM64 与国产 OS 的实际占比没有量化数据，需要通过用户访谈或早期用户登记确认优先级。
- 迁移工具读取 KubeSphere CRD 并映射租户模型是否触及其许可证或商标限制，需要法务确认。
- 青云以"友商去标转售"和"社区贡献不足 1%"作为收紧理由；纯 Apache-2.0 加订阅的模式如何应对同样的问题（商标政策、认证发行版）尚无答案。
