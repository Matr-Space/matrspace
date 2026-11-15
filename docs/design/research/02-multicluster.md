# 调研 02：多集群（隧道、清单 API、下发、OCM / Karmada）

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核结论：原报告 12 条 verdict 全部维持，版本号、日期与项目状态（Karmada 2026-09-03 毕业、OCM 2026-11-04 孵化、ANP v0.37.1、cluster-inventory-api v0.2.0 等）经一手页面逐项核实无误；需要修正的是五处事实：Work API 其实已有 KEP-6456（provisional/alpha，结论不变）、ClusterProfile v1alpha1 已被上游标为 Deprecated 而 v1alpha2 才是 Current、ANP 作库导入不是"不可行"而是上游不支持且先例都落到 fork 或旧版、GA 的 GKE MCS 实现用的是 net.gke.io/v1 而非上游 API 组、OCM gRPC 模式下 add-on 仍须直连 hub kube-apiserver。补充的重要遗漏：OCM cluster-proxy 已有在成员集群侧做"hub token / 外部 OIDC 校验 + impersonation"的 service-proxy，与本设计的网关 impersonation 直接对应，据此新增一条"把 impersonation 执行点下沉到 agent"的建议，并把原"写 v1alpha1"的建议改为直接写 v1alpha2。方法说明：WebFetch 全程报 Socket is closed，一手页面改用 curl 直读（GitHub API 本次可用，已取到 star 数）；完成 8 次 WebSearch 后本轮搜索额度耗尽，ClusterProfile beta 计划、remotedialer 社区故障、其他平台隧道实现对比等角度未能追加搜索。

## 论断核对

### 1. apiserver-network-proxy（konnectivity）可以作为库嵌入自研网关与 agent，实现 agent 主动出站连接 hub 的反向隧道

**结论：不成立**

事实：上游 README 原文为 "components are intended to run as standalone binaries and should not be imported as a library"，只有 konnectivity-client 模块供导入；最新 v0.37.1（2026-11-13），自 0.28 起小版本号对齐 Kubernetes（go.mod 依赖 k8s.io/* v0.37.1）。事实：技术上可以导入且有先例，但 OpenYurt raven 的 go.mod 把它 replace 到自家 fork v0.34.0，KubeEdge 钉在 v0.0.37，Karmada 文档用基于 v0.0.24 的个人 fork。推断：反向隧道能力本身属实，错的是"可作为受支持的库嵌入"，嵌入的实际代价是长期维护 fork 并被 K8s 版本节奏绑定。

来源：
  - <https://raw.githubusercontent.com/kubernetes-sigs/apiserver-network-proxy/master/README.md>
  - <https://github.com/kubernetes-sigs/apiserver-network-proxy/releases/tag/v0.37.1>
  - <https://raw.githubusercontent.com/openyurtio/raven/main/go.mod>
  - <https://raw.githubusercontent.com/kubeedge/kubeedge/master/go.mod>
  - <https://pkg.go.dev/sigs.k8s.io/apiserver-network-proxy/pkg/server?tab=importedby>

### 2. SIG-Multicluster 的 ClusterProfile API 是集群清单的标准方向

**结论：成立**

事实：SIG 实现页列出发布方 OCM、GKE Fleet（Preview）、KubeFleet，消费方 Headlamp、Knative Operator、Kueue MultiKueue、multicluster-runtime、Sveltos（均 Alpha）与 Argo CD；KEP-4322 仍是 status: provisional / stage: alpha / latest-milestone v1.34。事实：cluster-inventory-api v0.2.0（2026-10-14）新增 v1alpha2 并列为 Current，v1alpha1 列为 Deprecated 但仍被服务且仍是存储版本，两个版本读写同一份对象、无转换 webhook；v1alpha2 删除 status.credentialProviders，改用 accessProviders。事实：上游计划在引入下一个版本（v1alpha3 或 v1beta1）时停止服务 v1alpha1，版本与日期未定。

来源：
  - <https://multicluster.sigs.k8s.io/implementations/cluster-inventory-api-implementations/>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-multicluster/4322-cluster-inventory/kep.yaml>
  - <https://github.com/kubernetes-sigs/cluster-inventory-api/releases/tag/v0.2.0>
  - <https://github.com/kubernetes-sigs/cluster-inventory-api/blob/main/docs/api-versions.md>

### 3. Open Cluster Management 是 CNCF 项目，提供 registration、ManifestWork、Placement、addon-framework、cluster-proxy

**结论：成立**

事实：CNCF 项目页写明 2021-11-09 接受、2026-11-04 升为 Incubating；CNCF 博客（2026-11-10）列出 registration、ManifestWork、Placement、Add-on framework 等主组件，最新 v1.4.0（2026-10-07）。事实：cluster-proxy 是独立 addon 仓库（v0.13.0，2026-10-07），隧道由它自动安装的 ANP 提供。事实：它另有可选的 user-server（hub 侧）与 service-proxy（成员集群侧），后者按"成员集群 TokenReview → hub TokenReview → 外部 OIDC ID token"顺序认证，并用自身 ServiceAccount impersonate 对应用户与组。

来源：
  - <https://www.cncf.io/projects/open-cluster-management/>
  - <https://www.cncf.io/blog/2026/11/10/open-cluster-management-ocm-becomes-a-cncf-incubating-project/>
  - <https://raw.githubusercontent.com/open-cluster-management-io/cluster-proxy/main/README.md>
  - <https://raw.githubusercontent.com/open-cluster-management-io/cluster-proxy/main/pkg/serviceproxy/readme.md>

### 4. Karmada 是 CNCF 孵化项目

**结论：已过时**

事实：CNCF 项目页写明 Karmada 2021-09-14 接受、2023-12-12 升孵化、2026-09-03 升为 Graduated；CNCF 毕业公告电头日期为 2026-09-08（URL 路径为 2026/09/07）。最新稳定版 v1.19.1（2026-10-31），v1.20.0-beta.0 同日发布。

来源：
  - <https://www.cncf.io/projects/karmada/>
  - <https://www.cncf.io/announcements/2026/09/07/cloud-native-computing-foundation-announces-karmada-graduation/>
  - <https://github.com/karmada-io/karmada/releases/tag/v1.19.1>

### 5. KubeFed 已归档

**结论：成立**

事实：仓库位于 kubernetes-retired/kubefed，页面标注 "This repository was archived by the owner on Apr 25, 2023. It is now read-only"，GitHub API 返回 archived=true、最后推送 2023-03-24。SIG 站点保留 2022-11-16 的归档公告。

来源：
  - <https://github.com/kubernetes-retired/kubefed>
  - <https://multicluster.sigs.k8s.io/blog/2022/2022-11-16_archiving-kubefed-on-jan-3-2023/>

### 6. （设计隐含）ANP 能在一个 hub 上按目标集群选择隧道，并支持 hub 多副本

**结论：成立**

事实：server 有 --proxy-strategies（default/destHost/defaultRoute）、--server-count 与 lease controller，agent 有 --agent-identifiers、--count-server-leases；cluster-proxy README 的用法是把 cfg.Host 设为集群名并把 cfg.Dial 换成隧道的 DialContext。事实：server 侧 token 认证参数（agent-namespace / agent-service-account / authentication-audience）与一个 kubeconfig 配套使用，即拿该 kubeconfig 指向的集群校验 agent token。推断：跨集群场景要自己做 mTLS 证书签发与轮换，且每个 agent 需连满所有 server 副本（v0.37.0 发布说明也按"连上每个 server"描述）。

来源：
  - <https://raw.githubusercontent.com/kubernetes-sigs/apiserver-network-proxy/master/cmd/server/app/options/options.go>
  - <https://raw.githubusercontent.com/kubernetes-sigs/apiserver-network-proxy/master/cmd/agent/app/options/options.go>
  - <https://raw.githubusercontent.com/open-cluster-management-io/cluster-proxy/main/README.md>
  - <https://github.com/kubernetes-sigs/apiserver-network-proxy/releases/tag/v0.37.0>

### 7. （设计隐含）rancher/remotedialer 可作为库嵌入实现反向隧道

**结论：成立**

事实：README 把它描述为让 server 端 net.Dial 实际连到 NAT/防火墙后 client 的库，基于 WebSocket，带背压和多副本 peering（peer 之间用共享 token 认证）；Apache-2.0，最新 v0.6.2（2026-11-06），直接依赖仅 5 个（gorilla/websocket、logrus、prometheus client 等）。事实：Server.Dialer(clientKey) 返回 func(ctx, network, address) (net.Conn, error)，Clusternet 的 go.mod 直接依赖 remotedialer v0.3.0。事实：仓库仍有未关闭的并发问题，如 #269（v0.6.1 数据竞争，2026-08）、#254（数据竞争，2026-07）、#88（client ID 同步时 server 误关连接，2024-12）。

来源：
  - <https://raw.githubusercontent.com/rancher/remotedialer/main/README.md>
  - <https://github.com/rancher/remotedialer/releases/tag/v0.6.2>
  - <https://raw.githubusercontent.com/rancher/remotedialer/main/go.mod>
  - <https://raw.githubusercontent.com/clusternet/clusternet/main/go.mod>
  - <https://github.com/rancher/remotedialer/issues/269>
  - <https://github.com/rancher/remotedialer/issues/254>

### 8. （设计隐含）SIG-Multicluster 的 MCS API 与 About API 已足够成熟可直接采用

**结论：成立**

事实：mcs-api v0.5.0（2026-05-05）引入 v1beta1 且仍提供 v1alpha1，最新 v0.5.2（2026-07-13），KEP-1645 stage 为 beta；About API 的 ClusterProperty 为 about.k8s.io/v1beta1（KEP-2149 beta，里程碑 v1.28），仓库无 release tag。事实：实现页列出 Google Cloud MCS（GA）、Cilium Cluster Mesh（Stable）、Submariner、AWS Cloud Map 与 Antrea（Alpha），但 GKE 文档里的 ServiceExport 是 net.gke.io/v1 自有 API 组，Cilium 1.20.4 文档才使用 multicluster.x-k8s.io/v1beta1。推断：API 已到 beta 可以采用，但 MCS 是数据面服务发现 API，要由网络层实现承载，管理平台只做对接。

来源：
  - <https://github.com/kubernetes-sigs/mcs-api/releases/tag/v0.5.0>
  - <https://multicluster.sigs.k8s.io/implementations/mcs-implementations/>
  - <https://multicluster.sigs.k8s.io/concepts/about-api/>
  - <https://cloud.google.com/kubernetes-engine/docs/how-to/multi-cluster-services>
  - <https://docs.cilium.io/en/stable/network/clustermesh/mcsapi/>

### 9. （设计隐含）SIG-Multicluster 的 Work API 是可直接对齐的标准下发 API

**结论：不成立**

事实：SIG 文档中 Work 仍是 multicluster.x-k8s.io/v1alpha1，仓库只有参考实现且没有任何 release，文档把"更完善的实现"指向 OCM ManifestWork、Karmada Work、Azure Work 三套各自的 API。事实：kubernetes/enhancements 中已有 KEP-6456 Work API（status: provisional、stage: alpha、latest-milestone v1.36，作者 @qiujian16、@mikeshng、@ryanzhang-oss），work-api 仓库 2026-08 至 11 月仍有提交。推断：SIG 正把 Work 纳入正式 KEP 流程，但目前不存在可对齐的 beta 级统一标准。

来源：
  - <https://multicluster.sigs.k8s.io/concepts/work-api/>
  - <https://github.com/kubernetes-sigs/work-api>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-multicluster/6456-work-api/kep.yaml>
  - <https://github.com/kubernetes/enhancements/tree/master/keps/sig-multicluster/6456-work-api>

### 10. （设计隐含）controller-runtime 生态已有可用的多集群控制器库

**结论：成立**

事实：kubernetes-sigs/multicluster-runtime 最新 v0.25.2（2026-10-08），go.mod 依赖 controller-runtime v0.25.2 与 client-go v0.37.0，README 写明跟随 controller-runtime 发布且 "no fork, no go mod replace"。事实：仓库内 provider 有 kind、file、cluster-api、cluster-inventory-api，仓库外有 kcp 和 Gardener 的 provider，README 要求"生产级" provider 放在各自项目仓库。仍是 0.x，README 自述可能成为 controller-runtime 原生功能的试验田并最终变得多余。

来源：
  - <https://raw.githubusercontent.com/kubernetes-sigs/multicluster-runtime/main/README.md>
  - <https://github.com/kubernetes-sigs/multicluster-runtime/releases/tag/v0.25.2>
  - <https://raw.githubusercontent.com/kubernetes-sigs/multicluster-runtime/main/go.mod>

### 11. （设计隐含）kcp 是多集群工作负载管理的备选内核

**结论：不成立**

事实：kcp README 写明 2023 年 5 月重构时移除了 syncer 与 transparent multi cluster（TMC）代码，现定位为多租户 workspace 控制面与 API 提供平台；CNCF 项目页显示仍为 Sandbox（2023-09-19 接受），最新 v0.33.6（2026-11-04）。推断：kcp 不解决"把工作负载下发到成员集群"的问题，与 hub 内核不是同一层。

来源：
  - <https://raw.githubusercontent.com/kcp-dev/kcp/main/README.md>
  - <https://www.cncf.io/projects/kcp/>
  - <https://github.com/kcp-dev/kcp/releases/tag/v0.33.6>

### 12. （设计隐含）Sveltos 的 pull 模式可作为免费的开源内核能力复用

**结论：不成立**

事实：Sveltos 官方文档把 Pull Mode 标为 "Enterprise Feature"，免费仅限两个被管集群，更多需联系购买许可；addon-controller 仓库为 Apache-2.0，最新 v1.17.0（2026-10-31）。事实：cncf.io/projects 下没有 Sveltos 项目页（404），cncf/sandbox 仓库检索 sveltos 无任何申请记录。推断：它不是 CNCF 托管项目。

来源：
  - <https://projectsveltos.io/main/register/register_cluster_pull_mode/>
  - <https://github.com/projectsveltos/addon-controller/releases/tag/v1.17.0>
  - <https://github.com/cncf/sandbox/issues?q=sveltos>

## 生态现状

- **Open Cluster Management (OCM)** — CNCF Incubating（2026-11-04）；v1.4.0（2026-10-07）。小版本节奏：v1.0.0 2025-06-16、v1.1.0 2025-10-22、v1.2.0 2026-01-30、v1.3.0 2026-05-09，间隔约 3-5 个月。CNCF 博客称 27 名维护者来自 8 家组织、537 名贡献者来自 84 家组织。
  - 与本设计的关系：与本设计 hub 内核重合度最高：双向确认注册 + mTLS 证书轮换、每集群独立命名空间、agent 拉取 ManifestWork（hub 不存成员集群凭据）、Placement、addon 框架。默认模式下 klusterlet 直连 hub kube-apiserver；gRPC 连接模式 CNCF 博客记为 1.1 引入、官方文档要求 v1.2.0+，且文档写明 add-on 目前不能走 gRPC、仍须直连 hub kube-apiserver。v1.4.0 的"由 OCM PlacementDecision 生成 SIG PlacementDecision"在 feature gate 之后。
  - <https://www.cncf.io/blog/2026/11/10/open-cluster-management-ocm-becomes-a-cncf-incubating-project/>
  - <https://github.com/open-cluster-management-io/ocm/releases/tag/v1.4.0>
  - <https://open-cluster-management.io/docs/getting-started/installation/register-cluster-via-grpc/>
- **Karmada** — CNCF Graduated（2026-09-03）；v1.19.1（2026-10-31），v1.20.0-beta.0 已出，同时维护 1.17/1.18/1.19 三条补丁线。
  - 与本设计的关系：定位是联邦调度与跨集群工作负载编排，不是集群生命周期平台内核。其文档说明 pull 模式成员集群若要被 karmada-aggregated-apiserver 访问须另行打通网络，ANP 是给出的方法之一，示例仍基于一个 v0.0.24 的个人 fork。推断：隧道不是它的强项。
  - <https://www.cncf.io/projects/karmada/>
  - <https://karmada.io/docs/userguide/clustermanager/working-with-anp/>
  - <https://github.com/karmada-io/karmada/releases/tag/v1.19.1>
- **Clusternet** — CNCF Sandbox（2023-03-07 接受）；v1.0.0 于 2026-06-28 发布，上一个版本 v0.18.1 是 2025-08-13。主干 go.mod 仍是 Go 1.23 / k8s.io/apiserver 0.32.4。
  - 与本设计的关系：是"自研 agent + remotedialer WebSocket 隧道"路线的现成样本，但它 replace 了一份 fork 的 k8s.io/apiserver 和 apimachinery。推断：发布间隔长、依赖偏旧，活跃度明显低于 OCM 和 Karmada，不宜作为依赖。
  - <https://www.cncf.io/projects/clusternet/>
  - <https://github.com/clusternet/clusternet/releases/tag/v1.0.0>
  - <https://raw.githubusercontent.com/clusternet/clusternet/main/go.mod>
- **Project Sveltos** — v1.17.0（2026-10-31），近三个月每月一个小版本，活跃。Apache-2.0，但 Pull Mode 是企业功能（免费限 2 个集群）。未找到 CNCF 项目页或 sandbox 申请记录，推断不是 CNCF 托管项目。
  - 与本设计的关系：k0rdent 选它做默认状态管理（KSM），是 ClusterProfile 的 Alpha 消费方。对"功能全部开源"的定位而言，依赖它的 pull 模式有许可风险。
  - <https://projectsveltos.io/main/register/register_cluster_pull_mode/>
  - <https://www.cncf.io/blog/2025/02/24/introducing-k0rdent-design-deploy-and-manage-kubernetes-based-idps/>
  - <https://github.com/projectsveltos/addon-controller/releases/tag/v1.17.0>
- **Rancher Fleet** — 非 CNCF 项目（SUSE/Rancher）；最新稳定版 v0.16.3（2026-10-23），v0.17.0-rc.4 于 2026-11-13 发布，0.13 至 0.16 四条线同日都有补丁 rc。
  - 与本设计的关系：两段式 pull：agent 只向 controller 发起连接，manager 不主动连下游，agent 不要求常在线。证明"下发与状态回报"完全不需要隧道。
  - <https://github.com/rancher/fleet/releases/tag/v0.16.3>
  - <https://raw.githubusercontent.com/rancher/fleet-docs/main/docs/architecture.md>
- **KubeFleet** — CNCF Sandbox（2025-01-21 接受）；v0.3.2（2026-10-21）。
  - 与本设计的关系：自 v0.0.1（2025-04-30）起由 hub agent 为每个 MemberCluster 生成 ClusterProfile，v0.1.1（2025-12）起扩充状态并填 accessProviders。是"自有 hub/member agent + 对外投影 ClusterProfile"做法的参照。
  - <https://www.cncf.io/projects/kubefleet/>
  - <https://multicluster.sigs.k8s.io/implementations/cluster-inventory-api-implementations/>
  - <https://github.com/kubefleet-dev/kubefleet/releases/tag/v0.3.2>
- **SIG-Multicluster API 成熟度** — ClusterProfile 与 PlacementDecision：v0.2.0（2026-10-14）起 v1alpha2 为 Current、v1alpha1 为 Deprecated 但仍是存储版本，KEP-4322 与 KEP-5313 均 provisional/alpha。MCS：v1beta1（v0.5.0，2026-05-05）；About：v1beta1，无 release tag。Work：v1alpha1 参考实现、无 release，KEP-6456 provisional/alpha（latest-milestone v1.36）。
  - 与本设计的关系：About 可直接采用；MCS 已 beta 但属数据面、由网络层实现；ClusterProfile 可采用但要按 alpha 对待并直接用 v1alpha2；Work 无统一标准。凭据获取走并入 KEP-4322 的 exec 插件机制（原 KEP-5339，状态 replaced）。
  - <https://github.com/kubernetes-sigs/cluster-inventory-api/blob/main/docs/api-versions.md>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-multicluster/5339-clusterprofile-plugin-credentials/kep.yaml>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-multicluster/6456-work-api/kep.yaml>
  - <https://multicluster.sigs.k8s.io/concepts/work-api/>
- **反向隧道选项：ANP / remotedialer / OCM cluster-proxy** — ANP v0.37.1（2026-11-13，独立二进制 + konnectivity-client，gRPC 或 HTTP-CONNECT）；remotedialer v0.6.2（2026-11-06，Go 库，WebSocket，支持 peering）；cluster-proxy v0.13.0（2026-10-07，ANP 的 OCM addon 封装，另含可选 user-server + service-proxy）。
  - 与本设计的关系：已知的坑：ANP v0.37.0（2026-11-02）修了"HTTP CONNECT 连接重复关闭导致整个 server 崩溃、所有隧道断开"和大响应尾部被截断；cluster-proxy v0.13.0 修了隧道抖动压垮 proxy-server，其 README 的基准显示经隧道带宽约减半（读 902→461 Mbps）。remotedialer 仓库有未关闭的数据竞争（#269、#254）和误关连接（#88）issue，SUSE 论坛有 websocket close 1006 断连报告。把 ANP 当库导入的先例（OpenYurt、KubeEdge）都停在 fork 或旧版本。
  - <https://github.com/kubernetes-sigs/apiserver-network-proxy/releases/tag/v0.37.0>
  - <https://github.com/open-cluster-management-io/cluster-proxy/releases/tag/v0.13.0>
  - <https://raw.githubusercontent.com/open-cluster-management-io/cluster-proxy/main/README.md>
  - <https://github.com/rancher/remotedialer/issues/269>
  - <https://forums.suse.com/t/imported-rke2-downstream-cluster-connects-to-rancher-then-disconnects-with-websocket-close-1006-unexpected-eof/46294>
  - <https://raw.githubusercontent.com/openyurtio/raven/main/go.mod>
- **multicluster-runtime 与 kcp** — multicluster-runtime v0.25.2（2026-10-08），依赖 controller-runtime v0.25.2（2026-10-01 发布）；kcp v0.33.6（2026-11-04），CNCF Sandbox。
  - 与本设计的关系：multicluster-runtime 直接影响 hub 控制器写法：用 provider 动态发现集群并启停 reconcile，已有 cluster-inventory-api 和 cluster-api provider。kcp 已移除工作负载同步，不影响 hub 内核选型，只在将来要做多租户控制面时相关。
  - <https://raw.githubusercontent.com/kubernetes-sigs/multicluster-runtime/main/README.md>
  - <https://raw.githubusercontent.com/kubernetes-sigs/multicluster-runtime/main/go.mod>
  - <https://raw.githubusercontent.com/kcp-dev/kcp/main/README.md>
- **近两年新平台的实际选择** — k0rdent（CNCF 博客 2025-02-24）：Cluster API + Sveltos，未用 OCM；KubeFleet：自有 agent；KubeStellar（CNCF Sandbox，v0.30.2，2026-11-13）：以 OCM Cluster Manager + OCM Agent + ManifestWork 作传输层；argocd-agent 与 Kueue MultiKueue：通过 OCM addon 或 ClusterProfile 接入；Rancher、Clusternet：自研 agent + remotedialer。
  - 与本设计的关系：事实上两条路线并存，共同点是都对外投影或消费 ClusterProfile。各家选择的理由多为厂商自述，没有查到独立对比。
  - <https://www.cncf.io/blog/2025/02/24/introducing-k0rdent-design-deploy-and-manage-kubernetes-based-idps/>
  - <https://github.com/kubestellar/docs/blob/main/docs/content/kubestellar/architecture.md>
  - <https://multicluster.sigs.k8s.io/implementations/cluster-inventory-api-implementations/>
  - <https://www.cncf.io/blog/2026/11/10/open-cluster-management-ocm-becomes-a-cncf-incubating-project/>

## 建议

1. **（把握：中）** 把设计中"基于 apiserver-network-proxy"写明为二选一，并明确排除"vendoring ANP 的 server/agent 包"：(a) 网关和薄 agent 内嵌 rancher/remotedialer（WebSocket 走 443）；(b) 以独立二进制/sidecar 部署 ANP proxy-server 与 proxy-agent，网关只导入 konnectivity-client。
   - 理由：事实：ANP 上游写明不应作为库导入且版本号绑定 K8s 小版本，导入它的先例（OpenYurt、KubeEdge、Karmada 文档）都停在 fork 或旧版本。推断：单二进制薄 agent 加离线装机场景下 (a) 制品更少，但 remotedialer 是单一厂商仓库且有未关闭的数据竞争 issue，选它要自带并发与断连压测；(b) 与 K8s egress-selector 同源，OCM cluster-proxy 在用。
2. **（把握：高）** 在网关里定义隧道抽象接口（按集群名返回 DialContext），并写明 hub 多副本时的路由模型（remotedialer peering，或 ANP 的 server-count/lease 让 agent 连满所有副本）。同时把"pull 下发"和"反向隧道"拆成两条独立通道：RBAC 编译结果、扩展安装、状态回报全部走 agent 主动拉取，隧道只服务交互式流量（kubectl 代理、logs/exec、MCP 工具调用），隧道断开时平台其余功能必须照常。
   - 理由：事实：remotedialer 的 Server.Dialer 与 konnectivity-client 的 DialContext 都能直接填进 rest.Config.Dial，但两者 HA 模型不同，先定接口可在 PoC 后换实现而不动 impersonation 转发和 MCP 端点。事实：Fleet 与 OCM ManifestWork 都靠 agent 拉取完成下发且 hub 不存成员集群凭据；ANP v0.37.0 与 cluster-proxy v0.13.0 的修复说明隧道是最容易出稳定性问题的部分，不应成为下发的单点。
3. **（把握：中）** 把 impersonation 的执行点从 hub 网关下沉到成员集群 agent：网关完成 OIDC 认证后，把用户身份（原 ID token 或网关签发的短期断言）经隧道交给 agent，由 agent 校验后用本集群 ServiceAccount impersonate 用户与组，hub 侧不保存任何成员集群的 impersonate 凭据。MCP 工具调用走同一条路径。
   - 理由：事实：OCM cluster-proxy 的 service-proxy 已按此模型实现（hub TokenReview 或外部 OIDC 校验通过后，用 service-proxy 的 ServiceAccount impersonate），其文档写明 hub 与成员集群无需共用身份提供方。推断：若由 hub 网关直接 impersonate，hub 必须持有每个集群的高权限凭据，hub 失陷即全量失陷，也与 pull 模型"hub 不存成员集群凭据"的前提不一致。
4. **（把握：高）** 内部用自有 Cluster CRD 做真相源，另写一个控制器把它投影成 ClusterProfile：直接用 v1alpha2 类型读写（不要再以 v1alpha1 为主），只填 status.accessProviders（server 必须是带 host 的绝对 URL，可指向平台网关的按集群代理地址），不使用 credentialProviders。同时提供指向平台网关的 exec 凭据插件。
   - 理由：事实：KEP-4322 仍是 provisional/alpha；v0.2.0 把 v1alpha2 列为 Current、v1alpha1 列为 Deprecated 并计划在下一个版本出现时停止服务，上游 pkg/access 库也已改为只接受 v1alpha2 对象，两版本读写同一份存储对象所以老消费方仍能读到。事实：OCM、KubeFleet 都是"自有清单 + 投影"的做法，这样 Headlamp、Kueue、Argo CD 等消费方可直接接入。
5. **（把握：中）** 在设计文档里增加一节显式决策"自研薄 agent 还是以 OCM 为内核"，并做一次限时验证：用 OCM 的 registration + ManifestWork + addon-framework 承载平台自有 CRD，评估 agent 体积、离线安装，以及成员集群是否必须直连 hub kube-apiserver。若不采用，至少照搬其注册安全模型（双向确认、每集群独立命名空间、证书轮换）。
   - 理由：推断：7 人团队自研注册、下发加状态回报、addon 生命周期，正好是 OCM 已到孵化级并持续发布的部分。事实：OCM 默认要求成员集群直连 hub kube-apiserver，gRPC 模式（文档要求 v1.2.0+）下 add-on 仍不能走 gRPC；近两年新平台两种路线都有（k0rdent 用 Sveltos 不用 OCM，KubeStellar、argocd-agent、MultiKueue 接 OCM），所以要用验证而不是偏好来定。
6. **（把握：高）** 删除"对齐 Work API"的表述，改为"跟踪 KEP-6456"：下发 API 要么直接采用 OCM ManifestWork，要么自定义并声明不兼容。About API ClusterProperty v1beta1 列为直接采用（agent 写入 cluster.clusterset.k8s.io 集群 ID）；MCS API v1beta1 不进内核，只作为流量扩展去对接已实现它的网络层（如 Cilium 1.20+）。
   - 理由：事实：Work API 仍是 v1alpha1 参考实现、无 release，KEP-6456 为 provisional/alpha，SIG 文档自己指向三套不同的厂商 API。事实：MCS v1beta1 于 2026-05 才引入，GA 的 GKE 实现用的是 net.gke.io/v1 自有 API 组，Cilium 1.20.4 文档才用上游 v1beta1；About API 只有一个 CRD，KEP-2149 自 v1.28 起为 beta。
7. **（把握：中）** hub 控制器基于 multicluster-runtime（锁定与 controller-runtime 相同的小版本，当前为 v0.25.x）编写，自写一个从自有 Cluster CRD 加隧道 Dialer 构造 cluster 的 provider；kcp 不进入内核设计。
   - 理由：事实：该库不 fork controller-runtime，已有 cluster-inventory-api 和 cluster-api provider 可参考，README 要求生产级 provider 放在各自项目仓库。它仍是 0.x 且自述可能最终被 controller-runtime 原生功能取代，所以要锁版本并把 provider 隔离在一个包里。
8. **（把握：高）** 更新设计文档和对外材料里的项目状态：Karmada 写"CNCF 毕业（2026-09）"，OCM 写"CNCF 孵化（2026-11）"；并注明 Sveltos 的 pull 模式是企业功能，不把它列为可复用的开源组件。
   - 理由：事实：两处状态都在最近三个月内变化，CNCF 项目页有明确日期（2026-09-03、2026-11-04）。事实：Sveltos 文档把 Pull Mode 标为 Enterprise Feature、免费限两个集群，与"功能全部开源"的商业模式直接冲突。

## 未决问题

- remotedialer 的 peering 在"状态全部存 CRD、无外部数据库"的 hub 上如何做副本发现与共享 token 分发，需要 PoC；README 只说明 peer 间用共享 token 认证，未给出部署指导。
- ANP 或 remotedialer 在数百集群、每集群多条长连接 watch 下的内存与吞吐，没有查到 2026 年的独立压测数据，只有 cluster-proxy README 的带宽基准（经隧道约减半）和 v0.13.0 的饱和问题修复。
- ClusterProfile 何时进入 beta 没有公开时间表：KEP-4322 的 latest-milestone 仍停在 v1.34，v1alpha1 停止服务的版本与日期上游也写明未定；本轮搜索额度耗尽，未能再搜 SIG 会议纪要。
- pull 通道是让 agent 直连 hub kube-apiserver 还是经平台网关终结，设计未写明；OCM 为减少 hub apiserver 暴露新增了 gRPC server，但 add-on 尚不支持，文档只说"可能在未来版本解决"。
- OCM klusterlet 在离线裸机场景下的镜像数量与资源占用未核实。
- KEP-6456 是否会让 OCM ManifestWork、KubeFleet Work 等向统一的 Work API 收敛、何时到 beta，未查到时间表。
- 活跃度数据只取到 star 数（2026-11-14：Karmada 5765、kcp 2854、Fleet 1741、Clusternet 1461、OCM 1133、Sveltos addon-controller 596、ANP 460、remotedialer 328、multicluster-runtime 318、KubeFleet 165），贡献者数与 issue 响应速度仍未取到。
- 其他平台的隧道实现（KubeSphere、vCluster Platform、Gardener 等）以及 remotedialer 的更多社区故障报告，因搜索额度耗尽未能核查，本报告对 remotedialer 稳定性的判断只基于其仓库 issue 和一条论坛帖。
