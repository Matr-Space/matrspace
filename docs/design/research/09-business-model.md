# 调研 09：开源治理与商业模式

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核方式：本轮 WebSearch 配额已用尽、WebFetch 报错，规则要求的 8 次搜索未能执行，改为直接打开约 45 个一手页面（SUSE/Kubernetes/CNCF/欧盟委员会/财政部通知转载/中国信息安全测评中心/GitHub 仓库与许可证）逐条核对；原结论主干全部查实（Rancher Prime 同源代码且每个 minor 第 4 个补丁起制品仅 Prime、Canonical 12 年、KubeSphere 2025-07-31 断供、Docker 2025-12-17 免费加固镜像、Sidero 与 Mirantis 被收购、CRA 2026-09-11 通报义务、Certified Kubernetes 条款）。必须改的四处：(1)"DCO 不收 CLA 即不可反悔"在 Apache-2.0 下不成立（第 4 条允许对衍生作品整体另设许可），约束力只能来自名称/商标、仓库与制品渠道的归属和公开承诺；(2) 信创缺口首先是操作系统（测评名录内服务器 OS 无一在现有矩阵里），x86_64 可覆盖海光、兆芯，且强制范围限于党政机关及其直属事业单位；(3) Rainbond 企业版是 open-core（信创支持本身是企业版项），原"无功能开关"说法错误；(4) MinIO 并非始终 AGPLv3、上游补丁窗口是 12+2 个月、"太小不敢买"只有 Sidero 一家原话、Canonical 营收数字无法核实已删。新增：CNCF 认证对非会员可能收费，AI 认证一年一续且离线配置需单独认证；CRA 下 steward 通报义务起于 2027-12-11；上游 WG LTS 已归档；上游 Kubernetes v1.37.1 无 loong64 制品。

## 论断核对

### 1. 功能全部开源、靠订阅盈利，有可直接对标且仍在运转的先例（SUSE Rancher Prime）

**结论：成立**

事实（SUSE 文档 v2.15 版，2026-11-14 打开）：原文称 Prime 与 Rancher 项目使用同一套开源代码，Prime 增加 SUSE 管理的可信仓库（签名、SBOM、来源数据）、更长支持周期和 SLA。事实：v2.12/v2.13/v2.14 发布表一致显示 x.y.0 只发 Community、x.y.1–x.y.3 两边都发、x.y.4 起 Community 为 N/A（v2.12.4–15、v2.13.4–11、v2.14.4–7），当前 v2.15.3 两边同发，v2.12.15 的 GitHub release 于 2026-10-29 公开。推断：付费墙是每个 minor 第 4 个补丁起的制品与生命周期而非功能，社区用户约每 4 个月须升 minor 才能持续拿到补丁制品。

来源：
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/about-rancher/prime.html>
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.12/en/release-notes.html>
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.13/en/release-notes.html>
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.14/en/release-notes.html>
  - <https://github.com/rancher/rancher/releases/tag/v2.12.15>

### 2. LTS 可以作为付费项，但需要超出上游补丁窗口的自维护能力

**结论：成立**

事实：上游只维护最近三个 minor（1.37/1.36/1.35，最新 1.37.1 发布于 2026-09-15），每个 minor 为 12 个月标准期加 2 个月维护期（约 14 个月），1.34 已于 2026-10-27 EOL；上游 WG LTS 已移入 kubernetes/community 的 archive 目录，上游不提供 LTS。事实：Rancher Prime 为 6 个月完整支持 + 12 个月维护，奇数 minor 为 LTS 至多 2 年，LTS Core 让 K3s/RKE2 至多 5 年（2024-08-26 公告）；Canonical 自 1.32 起每两年一个 LTS、凭 Ubuntu Pro 至少 12 年 CVE 修复（2025-02-11）。推断：超出上游窗口的 CVE 回移是规模化厂商的业务，7 人团队难以兑现。

来源：
  - <https://kubernetes.io/releases/>
  - <https://kubernetes.io/releases/patch-releases/>
  - <https://github.com/kubernetes/community/blob/master/archive/wg-lts/README.md>
  - <https://www.suse.com/c/announcing-rancher-prime-3-1-empowering-platform-engineering-for-up-to-5-years-with-lts-core>
  - <https://canonical.com/blog/12-year-lts-for-kubernetes>

### 3. KubeSphere 仍是持续供给的开源对标产品

**结论：已过时**

事实：青云 2025-07-31 在 issue #6550 公告即日暂停开源版下载链接并停止免费技术支持，同时称核心代码仍按“Apache License 2.0 with additional conditions”迭代；GitHub 最新版本 tag 为 v4.1.3（2025-03-25），master 分支到 2026-07-15 仍有提交。事实：2025-10-09 发布的 Community Edition 需凭 Cluster ID 申请 license，单集群超过 128 vCPU 进入只读模式。事实：LICENSE 附加条件规定 4.x 起第三方商用、SaaS、去除标识需授权，并要求贡献者同意维护者有权修改许可。

来源：
  - <https://github.com/kubesphere/kubesphere/issues/6550>
  - <https://github.com/kubesphere/kubesphere/blob/master/LICENSE>
  - <https://kubesphere.io/news/kubesphere-community-edition-ga-announcement/>
  - <https://github.com/kubesphere/kubesphere/releases>

### 4. 采用 Apache-2.0 许可即足以让用户相信项目不会收紧

**结论：不成立**

事实：KubeSphere 在 Apache-2.0 上叠加了附加条件；Apache-2.0 第 4 条本身允许对衍生作品整体另设许可条款，CNCF 与 Synadia 2025-05-01 的联合声明也写明 Synadia 今后可以用新名称把 NATS 代码分叉为专有产品。事实：Elastic 2024-08-29 宣布加回 AGPL，Redis 2025-05-01 起提供 AGPLv3；MinIO 在 2021 年由 Apache-2.0 改为 AGPLv3（2021-03 的 tag 为 Apache-2.0、2021-06 的 tag 为 AGPLv3），仓库 2026-04-25 归档且 README 标注不再维护。推断：宽松许可下有没有 CLA 都挡不住厂商把后续版本改成别的许可，用户能依赖的是已发布版本永久可用，以及名称/商标、仓库和制品渠道由谁控制。

来源：
  - <https://github.com/kubesphere/kubesphere/blob/master/LICENSE>
  - <https://www.apache.org/licenses/LICENSE-2.0.txt>
  - <https://www.cncf.io/announcements/2025/05/01/cncf-and-synadia-align-on-securing-the-future-of-the-nats-io-project/>
  - <https://www.elastic.co/blog/elasticsearch-is-open-source-again>
  - <https://redis.io/blog/agplv3/>
  - <https://github.com/minio/minio>

### 5. 只要源码保持开源，收紧预编译制品的分发不会引发信任危机

**结论：不成立**

事实：Bitnami 自 2025-08-28 起不再向公共目录发布新镜像和 chart，公共目录删除推迟到 2025-09-29；Puppet 官方博客宣布 2025 年初起新的二进制和软件包只发到私有加固仓库（源码仍为 Apache-2.0），社区于 2025-01-21 发布分叉 OpenVox；KubeSphere 停掉的也是下载链接而非源码。事实：Rancher 只对每个 minor 第 4 个补丁起限制社区制品，最新 minor 的社区制品照常发布。推断：可被接受的边界是旧分支制品收费、最新版制品持续公开。

来源：
  - <https://github.com/bitnami/containers/issues/83267>
  - <https://www.puppet.com/blog/open-source-puppet-updates-2025>
  - <https://voxpupuli.org/blog/2025/01/21/openvox-release/>
  - <https://github.com/kubesphere/kubesphere/issues/6550>
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.14/en/release-notes.html>

### 6. 加固镜像可以作为认证发行版的主要付费差异点

**结论：已过时**

事实：Docker 于 2025-12-17 把 Docker Hardened Images 以 Apache 2.0 免费开放，收费项为 7 天内持续补丁、FIPS/FedRAMP 等合规镜像、定制构建和 EOL 之后的补丁。事实：Rancher Prime 的对应卖点表述为 SUSE 管理的可信仓库、签名、SBOM 和来源数据。推断：基础加固镜像已商品化，可收费的是补丁时效承诺、合规变体和超期补丁。

来源：
  - <https://www.docker.com/blog/docker-hardened-images-for-every-developer/>
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/about-rancher/prime.html>

### 7. 捐给基金会是可逆的，或捐赠后仍可保留商标控制

**结论：不成立**

事实：CNCF 章程要求项目把商标和标识资产的所有权转让给 Linux Foundation，入站贡献须带 DCO 并采用 Apache-2.0，是否另用 CLA 由项目自选。事实：CNCF 2025-05-01 博文称 Synadia 曾通知要把 NATS“撤出”基金会并改用 BUSL，同日双方达成协议，Synadia 把两项 NATS 商标注册转让给 Linux Foundation，域名和仓库继续由 CNCF 持有。事实：k0s 于 2025-01-19 进入 Sandbox，Longhorn 2019-10-11 被接纳、2021-11-04 起为 Incubating。

来源：
  - <https://github.com/cncf/foundation/blob/main/charter.md>
  - <https://www.cncf.io/blog/2025/05/01/protecting-nats-and-the-integrity-of-open-source-cncfs-commitment-to-the-community/>
  - <https://www.cncf.io/announcements/2025/05/01/cncf-and-synadia-align-on-securing-the-future-of-the-nats-io-project/>
  - <https://www.cncf.io/projects/k0s/>
  - <https://www.cncf.io/projects/longhorn/>

### 8. 小型独立团队可以靠纯开源 Kubernetes 平台加支持订阅长期独立经营

**结论：无法核实**

事实：未找到小团队纯支持模式的公开收入数据。事实：Sidero Labs 2026-09-14 宣布被 Yardi 收购，公告原话提到企业以“too small and risky”为由不敢采用，承诺只明确针对 Talos Linux（MPL-2.0、仓库不变），其管理面 Omni 为 BSL 1.1（仅非生产使用免费，2030-10-23 转 MPL-2.0）；Mirantis 2026-05-05 发文确认与 IREN 签署收购协议，IREN 于 2026-08-04 公告交割完成。推断：同类厂商的收入多来自源码可见的管理面、企业版或并购退出而非纯支持，且“太小不敢买”只有 Sidero 一家的一手表述。

来源：
  - <https://www.siderolabs.com/blog/sidero-labs-joins-yardi>
  - <https://github.com/siderolabs/omni/blob/main/LICENSE>
  - <https://www.mirantis.com/blog/on-the-acquisition/>
  - <https://iren.com/investors/news>

### 9. x86_64 + Ubuntu LTS/Rocky/Alma/Debian 的支持矩阵足以覆盖国内政企离线装机首发场景

**结论：不成立**

事实：财库〔2023〕33号（2023-12-16）要求乡镇以上党政机关及其直属、为机关提供支持保障的事业单位采购通用服务器时，把 CPU、操作系统符合安全可靠测评列为实质性要求，其他单位可不提此要求。事实：中国信息安全测评中心 2023-12-26 至 2026-09-20 共 9 期公告里的服务器操作系统为银河麒麟、统信、方德、华为云欧拉、阿里云、腾讯云、新支点、凝思、麒麟信安、天翼云、BC-Linux，没有 Ubuntu/Rocky/Alma/Debian；2026 年第 3 号的 CPU 含龙芯 3A6000(C)/3C3000、鲲鹏 950（Ⅲ级）和 x86 的海光 C86-4G/H、兆芯 KH-50000（Ⅱ级），结果有效期三年。推断：在党政这一段，现有矩阵的操作系统覆盖为零，这是第一缺口，其次才是 arm64 和 LoongArch；原结论引用的两份招标文件本次未打开，相关表述已删去。

来源：
  - <https://bidding.swjtu.edu.cn/info/1022/15157.htm>
  - <https://www.itsec.gov.cn/aqkkcp/cpgg/>
  - <https://www.itsec.gov.cn/aqkkcp/cpgg/202609/t20260920_275291.html>
  - <https://www.itsec.gov.cn/aqkkcp/cpgg/202405/t20240520_172866.html>
  - <https://www.rainbond.com/docs/how-to-guides/localization-guide/intro>

### 10. 产品内遥测是获取装机量与版本分布的可靠手段

**结论：已过时**

事实：Rancher v2.11 发布说明写明 v2.11.0 移除了数据收集功能和安装时的遥测退出选项，部分改由 Prime 的 SCC 注册流程承担，最重要的部署量指标仍通过 system-charts 仓库分析统计，并称今后遥测将在 SUSE 层面统一收集。推断：对标厂商放弃的是旧的产品内遥测而不是统计本身；离线和政企环境下产品内遥测拿不到数据，仓库拉取统计和订阅注册更现实。

来源：
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.11/en/release-notes/v2.11.12.html>

### 11. CVE 响应流程只是工程最佳实践，不是合规义务

**结论：已过时**

事实（欧盟委员会页面，2026-09 至 10 月更新）：CRA 于 2024-12-10 生效，制造商对被积极利用漏洞和严重事件的通报义务自 2026-09-11 起适用，主要义务自 2027-12-11 起适用，open-source steward 的通报义务同样从 2027-12-11 起算，委员会已于 2026-07-27 发布实施指南。事实：在商业活动中投放市场的开源软件适用制造商义务，“未被制造商货币化”的开源软件不算商业活动。推断：销售订阅和认证发行版属于货币化，对欧销售时大概率被认定为制造商，需法律意见确认；不对欧销售则不触发。

来源：
  - <https://digital-strategy.ec.europa.eu/en/policies/cyber-resilience-act>
  - <https://digital-strategy.ec.europa.eu/en/policies/cra-reporting>
  - <https://digital-strategy.ec.europa.eu/en/policies/cra-open-source>

### 12. CNCF 认证可作为"认证发行版"的卖点，且维护成本可控

**结论：成立**

事实：Certified Kubernetes 条款允许对当前及前两个 minor 自测认证，标识使用期到该版本发布后 12 个月或下一 minor 发布后 9 个月（取较晚者），持续认证后续版本可继续使用旧版本标识；CNCF 会员和非营利组织免费，其他参与者需向 CNCF 询问费用。事实：Kubernetes AI Conformance 以基础一致性为前提，覆盖 1.35–1.37，证书有效期一年，按产品和配置（如云上与离线）分别认证，非会员同样可能收费；Gateway API 在 1.35–1.37 清单中均为 MUST，DRA 在 1.35 为 MUST、1.36 起改为各项中的推荐机制，v1.37 起建议提交自动化测试结果。事实（CNCF 2026-03-24 公告）：获 AI 认证的平台从 18 个增至 31 个；推断：“成本可控”的前提是加入 CNCF 或确认免费，并把离线配置的单独认证计入工作量。

来源：
  - <https://github.com/cncf/k8s-conformance/blob/master/terms-conditions/Certified_Kubernetes_Terms.md>
  - <https://github.com/cncf/k8s-ai-conformance>
  - <https://github.com/cncf/k8s-ai-conformance/blob/main/terms-conditions/Certified_AI_Platform.md>
  - <https://github.com/cncf/k8s-ai-conformance/blob/main/docs/AIConformance-1.37.yaml>
  - <https://www.cncf.io/announcements/2026/03/24/cncf-nearly-doubles-certified-kubernetes-ai-platforms/>

## 生态现状

- **SUSE Rancher Prime** — 在运转：当前 v2.15.3（2026-10-29 前后）社区与 Prime 同发；x.y.0 只发社区，x.y.4 起制品只发 Prime，但源码 tag 和 GitHub release 仍公开。生命周期为 6 个月完整支持 + 12 个月维护，奇数 minor 为 LTS 至多 2 年，LTS Core 让 K3s/RKE2 至多 5 年；v2.11.0 起移除旧的产品内遥测，改用 SCC 注册和仓库拉取分析。
  - 与本设计的关系：最接近本设计的模板：功能不设墙，卖旧分支补丁制品、可信仓库、SLA。提示设计需要社区与订阅两条制品渠道、明确的分支寿命表，以及写明社区通道每个 minor 只有约 3 个补丁的窗口。
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/about-rancher/prime.html>
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/release-notes.html>
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.13/en/release-notes.html>
  - <https://www.suse.com/c/announcing-rancher-prime-3-1-empowering-platform-engineering-for-up-to-5-years-with-lts-core>
  - <https://documentation.suse.com/cloudnative/rancher-manager/v2.11/en/release-notes/v2.11.12.html>
- **Red Hat（OpenShift / OKD、RHEL）** — Red Hat 官网称 OKD 是 OpenShift 的上游社区项目；2023-06 的官方博客宣布 CentOS Stream 成为 RHEL 相关公开源码的唯一仓库，客户和合作伙伴经 Customer Portal 获取源码。
  - 与本设计的关系：成功但依赖规模和独立的企业构建线。推断：小团队无法复制其认证生态，只能借鉴社区版与订阅版分线发布的做法，并把收紧源码或制品渠道视为有信任成本的动作。
  - <https://www.redhat.com/en/topics/containers/red-hat-openshift-okd>
  - <https://www.redhat.com/en/blog/furthering-evolution-centos-stream>
- **Canonical（Ubuntu Pro / Canonical Kubernetes）** — 2025-02-11 宣布自 Kubernetes 1.32 起每两年一个 LTS，凭 Ubuntu Pro 订阅提供至少 12 年 CVE 安全修复。原结论引用的营收、盈利和员工数来自二手报道，该页面本次无法打开核对，已删去。
  - 与本设计的关系：它卖的就是长期补丁能力本身，盈利情况本次未核实。对 7 人团队是底层 OS/K8s LTS 的合作对象，而不是可模仿对象。
  - <https://canonical.com/blog/12-year-lts-for-kubernetes>
- **Mirantis（k0s / k0rdent / Lens）** — k0s 于 2025-01-19 进入 CNCF Sandbox，k0rdent 开源并另售 Mirantis k0rdent Enterprise；2026-05-05 发文确认被 IREN 收购并承诺 k0rdent 继续开源、k0s 继续维护，IREN 于 2026-08-04 公告交割完成。lensapp/lens 仓库 README 写明 Lens Desktop 的开源版已退役不再维护（master 最后提交 2023-08-09），社区分叉 Freelens（MIT）仍在维护。
  - 与本设计的关系：正反混合：底层发行版捐给基金会换取中立性，上层用另一个品牌卖企业版。Lens 开源版退役是一手可查的信任负资产。
  - <https://www.cncf.io/projects/k0s/>
  - <https://www.mirantis.com/blog/on-the-acquisition/>
  - <https://iren.com/investors/news>
  - <https://github.com/lensapp/lens>
  - <https://github.com/freelensapp/freelens>
- **Sidero Labs（Talos / Omni）** — Talos 为 MPL-2.0，管理面 Omni 为 BSL 1.1（仅非生产使用免费，2030-10-23 转 MPL-2.0）；2026-09-14 宣布被 Yardi 收购，公告承诺 Talos Linux 仓库与许可不变，未提 Omni 的许可。
  - 与本设计的关系：小团队靠“开源 OS + 源码可见的管理面”变现而非纯支持，且公告承认“太小不敢买”是销售障碍。本设计若坚持管理面全开源，就要用别的连续性保证回应同一质疑。
  - <https://www.siderolabs.com/blog/sidero-labs-joins-yardi>
  - <https://github.com/siderolabs/omni/blob/main/LICENSE>
  - <https://github.com/siderolabs/talos/blob/main/LICENSE>
- **Longhorn / Harvester（SUSE）** — Longhorn 2019-10-11 进入 CNCF，2021-11-04 起为 Incubating；Harvester 自 v1.5 起区分 Community 与 Prime 发布，Harvester v1.8.0 Community 发布于 2026-04-28，SUSE Virtualization v1.8.2 Prime 发布于 2026-08-10。
  - 与本设计的关系：同一厂商下“组件捐基金会、整合发行版留公司”并存，且社区项目名（Harvester、Longhorn）与商业品牌（SUSE Virtualization、SUSE Storage）分开。可作为本项目“项目名与商业品牌分离、组件先捐”的参照。
  - <https://www.cncf.io/projects/longhorn/>
  - <https://www.suse.com/suse-harvester/support-matrix/all-supported-versions/harvester-v1-8-x/>
- **KubeSphere（青云）** — 失败案例：2025-07-31 停开源版下载与免费支持，版本 tag 停在 v4.1.3（2025-03-25），master 仍有提交；2025-10-09 改推需 license、单集群 128 vCPU 上限的 Community Edition。许可为 Apache-2.0 加附加条件（第三方商用需授权、维护者可改许可）。
  - 与本设计的关系：公告自述理由是把资源集中到商业版，没有预告和过渡期，issue 下第一条用户评论即批评“突然一刀切”。它让国内用户对公司主导的开源平台默认不信任；“留下市场空位”是推断，原结论引用的二手评论本次未复核，已删去。
  - <https://github.com/kubesphere/kubesphere/issues/6550>
  - <https://kubesphere.io/news/kubesphere-community-edition-ga-announcement/>
  - <https://github.com/kubesphere/kubesphere/blob/master/LICENSE>
  - <https://github.com/kubesphere/kubesphere/releases>
- **2021–2026 许可与供给变更事件** — MinIO 2021 年由 Apache-2.0 改为 AGPLv3，2026-04-25 仓库归档；Elastic 2024-08-29 加回 AGPL；OpenVox 2025-01-21 分叉 Puppet；NATS 2025-04 至 05 撤出 CNCF 未遂；Redis 2025-05-01 提供 AGPLv3；Bitnami 2025-08 至 09 收紧镜像目录；Docker 2025-12-17 免费开放加固镜像。
  - 与本设计的关系：教训：反弹多由无预告切断制品或功能触发，而不是许可证名称。推断：收紧后再回头挽不回已成立的分叉，所以弃用必须有公开时间表和过渡期。
  - <https://www.elastic.co/blog/elasticsearch-is-open-source-again>
  - <https://voxpupuli.org/blog/2025/01/21/openvox-release/>
  - <https://www.puppet.com/blog/open-source-puppet-updates-2025>
  - <https://redis.io/blog/agplv3/>
  - <https://github.com/bitnami/containers/issues/83267>
  - <https://www.docker.com/blog/docker-hardened-images-for-every-developer/>
  - <https://github.com/minio/minio>
- **国内政企采购与信创** — 财库〔2023〕33号只对党政机关及其直属事业单位强制要求服务器的 CPU、操作系统符合安全可靠测评；测评中心 2026 年已发到第 3 号（2026-09-20），类别含 CPU、AI 训练推理芯片、操作系统、数据库，结果有效期三年（2023-12-26 首批将于 2026-12 到期）。容器平台本身不在名录内；原结论关于标书★条款和评分项的说法未打开原文，已删去。
  - 与本设计的关系：平台必须能装在名录内的 CPU 和操作系统上。竞品 Rainbond 是 open-core：其企业版对比表把“国产化信创（支持国产 CPU 和操作系统）”、SLA、监控/告警/日志中心、GPU 高级管理、安全中心等列为社区版不含项（按表格解读）。推断：全开源并在开源版里支持信创是差异点，但也等于免费给出对手收费的部分。
  - <https://bidding.swjtu.edu.cn/info/1022/15157.htm>
  - <https://www.itsec.gov.cn/aqkkcp/cpgg/>
  - <https://www.itsec.gov.cn/aqkkcp/cpgg/202609/t20260920_275291.html>
  - <https://www.rainbond.com/enterprise_server>
  - <https://www.rainbond.com/docs/how-to-guides/localization-guide/intro>
- **认证与合规框架（CNCF 一致性、AI Conformance、EU CRA）** — Certified Kubernetes 覆盖当前及前两个 minor，CNCF 会员免费、非会员需询价；AI Conformance 覆盖 1.35–1.37，一年一续，按配置分别认证，v1.37 起建议附自动化测试结果。CRA 制造商通报义务 2026-09-11 起适用，主要义务与 steward 通报义务 2027-12-11 起适用（欧盟委员会页面）。
  - 与本设计的关系：这是“认证发行版”可出售的资质：基础一致性是 AI 认证的前提，旧版本标识要靠持续认证新版本保留。CRA 把漏洞处理和通报变成对欧销售的前置条件。
  - <https://github.com/cncf/k8s-conformance/blob/master/terms-conditions/Certified_Kubernetes_Terms.md>
  - <https://github.com/cncf/k8s-ai-conformance>
  - <https://github.com/cncf/k8s-ai-conformance/blob/main/terms-conditions/Certified_AI_Platform.md>
  - <https://digital-strategy.ec.europa.eu/en/policies/cyber-resilience-act>
  - <https://digital-strategy.ec.europa.eu/en/policies/cra-reporting>

## 建议

1. **（把握：高）** 1.0 前发布书面的治理与制品承诺：最新 minor 的镜像、chart、离线包持续公开，任何渠道下线至少提前 6 个月公告，贡献采用 DCO。同时从第一天起把开源项目名与商业发行版品牌分开注册，使项目名、域名、代码仓库和公共制品仓库将来可以整体移交中立方而不损失商业品牌。不要把“不收 CLA”作为不可反悔的保证对外宣传。
   - 理由：KubeSphere 的许可附加条款和无预告断供是国内用户的参照系。Apache-2.0 第 4 条允许对衍生作品整体另设许可，NATS 的结局也是“厂商可改名分叉为专有，但名称、域名、仓库留在基金会”，所以约束力来自名称与渠道的归属，而不是 CLA 的有无。推断：SUSE（Harvester 对 SUSE Virtualization）和 Mirantis（k0s 对 k0rdent Enterprise）都把项目名与商业品牌分开，这件事越早做成本越低。
2. **（把握：高）** 把商业边界写成“旧分支补丁制品 + 带签名、SBOM、来源证明的订阅仓库 + SLA + 兼容性认证”，并据此设计社区与订阅两条发布通道（同一源码、同一可复现构建流水线，订阅版本的源码 tag 照常公开）。在发布策略里写明社区通道每个 minor 的补丁窗口（例如到下一 minor 发布为止）。不要把加固镜像列为主要卖点。
   - 理由：Rancher Prime 实际运行的就是这条边界：x.y.4 起制品仅 Prime，tag 仍公开。Docker 2025-12-17 已免费开放加固镜像，收费项只剩 7 天内补丁、合规变体和超期补丁。推断：tag 公开意味着第三方可以自行重建旧分支制品，护城河是签名仓库、SLA 和认证，而不是保密。
3. **（把握：中）** 把 LTS 承诺收敛为：平台自身每年一条 LTS 分支、支持约 18 个月，并在其寿命内持续加入新的 Kubernetes minor；Kubernetes 只跟随上游在维的三个 minor，提供经测试的逐版本升级路径。更长的 K8s/OS 补丁周期通过与有 LTS 能力的发行版厂商合作获得，并写进兼容矩阵。
   - 理由：上游每个 minor 是 12 个月标准期加 2 个月维护期，WG LTS 已归档，上游没有 LTS。提供 2–12 年承诺的是 SUSE、Canonical 这类规模的厂商。推断：7 人团队承诺做不到的 LTS 会直接损害订阅信誉；18 个月这个数字是参照 Rancher 6+12 的推断，不是查到的事实。
4. **（把握：高）** 若首发市场包含国内党政机关及其直属事业单位，支持矩阵按此顺序扩展：先加测评名录内的服务器操作系统（银河麒麟 V10 SP3/V11、统信 V20，以及一种欧拉系如华为云欧拉或 BC-Linux），再加 arm64。已有主机 provider 的离线制品按“架构 × 操作系统 × 内核版本”生成，CI 做对应的装机测试。LoongArch 列为观察项并单独估算自建制品的成本。
   - 理由：财库〔2023〕33号把 CPU、操作系统符合安全可靠测评列为这类单位采购服务器的实质性要求，而名录内的服务器操作系统没有一个在现有矩阵里（内核跨 4.19/5.10/6.6）。x86_64 已能覆盖海光、兆芯，所以操作系统是第一缺口，arm64（鲲鹏等）是第二缺口，后者的市场份额判断是推断。上游 Kubernetes v1.37.1 在 dl.k8s.io 上没有 linux/loong64 的 kubelet（请求返回 404），LoongArch 需要自建全套制品。
5. **（把握：高）** 在内核加入可支持性最小集：CRD 驱动的 support bundle（hub 与成员集群采集、默认脱敏、可离线导出和离线分析）、升级前预检与机器可读的兼容矩阵、离线制品包的 cosign 校验与 SBOM、各组件版本清单 API。
   - 理由：事实：rancher/support-bundle-kit 的 README 描述的就是“manager 收集集群包 + 每节点 DaemonSet agent 回传节点包 + simulator 离线加载分析”的内建做法，供 Harvester 和 Longhorn 使用。推断：卖支持的毛利取决于远程诊断效率，离线客户无法在线排障，1.0 之后再补会缺少旧版本的诊断基线。
6. **（把握：中）** 建立并公开安全响应流程：SECURITY.md 与私有报告通道、每个发布附 SBOM、以机器可读格式（CSAF/VEX 或 OSV）发布通告、定义分级补丁时限。决定对欧销售前，先按 CRA 制造商义务准备被利用漏洞和严重事件的通报流程，并取得“订阅销售方是制造商还是 steward”的法律意见。
   - 理由：CVE 响应是订阅的核心交付物；欧盟委员会页面确认制造商通报义务已于 2026-09-11 起适用，主要义务 2027-12-11 起适用。推断：捆绑的 GPU Operator、KServe 等上游组件多，没有 SBOM 就无法回答客户“是否受影响”。
7. **（把握：中）** 把认证做进发布流水线：每个 Kubernetes minor 自动跑 CNCF 一致性测试并提交认证，AI 算力套件对齐 AI Conformance 清单（Gateway API 为 MUST），离线配置单独提交。预算里列入 CNCF 会员费或非会员认证费，并安排 AI 认证每年续期。国内的软件著作权和国产 CPU/OS 互认证证书先抽样核实目标行业标书后再决定投入。
   - 理由：基础一致性是 AI 认证的前提，标识有时限，需随版本续认证；两项认证都只对 CNCF 会员明确免费，AI 认证有效期一年且按配置分别认证。国内标书把证书列为评分项的说法本次没有一手来源，不能作为已确认的前提。
8. **（把握：中）** 基金会与遥测：1.0 前不整体捐赠平台，但按第一条把项目名与商业品牌分开，使日后捐赠项目名不影响“认证发行版”的品牌；已有主机 CAPI provider 等可独立复用的组件优先放到中立组织。遥测只做默认关闭的匿名版本心跳，装机量用仓库拉取统计和订阅注册，且不引入任何 license key 或规模上限开关。
   - 理由：CNCF 章程要求移交项目商标，NATS 事件表明移交后实际不可撤回，厂商若想做专有分叉只能改名。Rancher v2.11.0 移除了旧的产品内遥测并改用注册和仓库分析，KubeSphere Community Edition 的 128 vCPU 只读开关是应避免的反例。推断：公司同时持有全部代码版权之外的商标和制品渠道时，承诺只有声誉约束，所以捐赠时机仍需结合融资和法律意见决定。

## 未决问题

- 本次复核的限制：WebSearch 配额已用尽、WebFetch 报错，未做任何关键词搜索，只直接打开了一手页面；因此“是否存在未被原结论提到的反例或新事件”没有独立检索过，建议后续补一轮搜索。
- 国内标书中软件著作权、原厂授权函、互认证证书是实质性条款还是评分项：原结论引用的两份招标文件（.doc/.docx 附件）本次未下载打开，仍无一手证据，需按目标行业抽样核实。
- 非党政单位（国企、金融、电信、高校）的信创要求依据哪些文件、强制到什么程度：财库〔2023〕33号只覆盖党政机关及其直属事业单位，其余行业的要求本次未查到一手来源。
- 纯支持订阅在 7–15 人规模下的收入可行性没有公开数据；Sidero、Mirantis 的收入结构未披露，Canonical 的营收与盈利数字本次也未能核实。
- Rancher Prime 的计价口径（按节点还是按 vCPU/核）未核实，定价暂无可靠对标。
- 在 CRA 下，只销售支持订阅和认证构建的开源厂商属于制造商还是 open-source steward，需要法律意见；条例原文（EUR-Lex）本次无法打开，只核对了欧盟委员会的说明页面。
- LoongArch 适配成本：已确认上游 Kubernetes v1.37.1 没有 loong64 的 kubelet 制品，但 containerd、etcd、CNI、GPU 相关组件的 loong64 支持情况未查。
- 商标与项目名由公司持有还是交给中立方、何时移交，以及不设 CLA 对未来捐赠或调整许可的影响，需要法律确认。
- 青云收缩开源的财务原因，以及 KubeSphere 是否还会发布开源版本 tag，未查到一手说明。
- 测评名录内各操作系统的实际装机份额未查到一手数据，“先适配哪两三种”的排序是推断。
