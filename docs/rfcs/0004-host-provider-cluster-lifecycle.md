# RFC 0004：已有主机 provider 与集群生命周期

| | |
|---|---|
| 状态 | 定稿（2026-12-06，负责人授权编排者代评审，决定 H-11；[评审记录](../validations/review-2026-12-06.md)）。定稿前的处理：初稿，待团队评审。2026-11-15 按总体设计 11.1 九项限时验证的结论回填（规则见 §23）。2026-11-16 按 2026-11-15 的决定写入（见 §23“决定（2026-11-15）”）。2026-12-02 写入补测结论与 2026-11-18 的决定（见 §23“补测结果与决定（2026-11-18）”）。补记（2026-12-06）：决定 S-5 的补跑结果（§10“S-5 补跑的结果”、§23）。2026-12-06 写入决定 T-1、T-2、T-4、T-5、T-6（[决定记录](../validations/decisions-2026-12-06.md)；见 §23“决定（2026-12-06）”）。按决定 H-12（依据负责人 2026-12-07 的答复）补记了附录 A：Cilium 的许可证不另求法务意见；见[评审记录](../validations/review-2026-12-06.md) |
| 日期 | 2026-11-14 |
| 对应 | [总体设计 v0.2 修订 7](../design/00-overall-design.md) 第 14 节第 2 项的第四份 RFC |
| 负责 | C 线。会签：§5 与 §17.5 由 B 线（主机 agent 的协议与 hub 恢复），§10、§16 与 §22.2 由 F 线（装机矩阵），§19 由 E 线。2026-12-06 按负责人授权由编排者代各线签署，不是各线本人会签（决定 H-10；[评审记录](../validations/review-2026-12-06.md)） |
| 作为输入的验证 | 总体设计 11.1 第 1 项。**2026-11-15 已做**，报告见 [docs/validations/01-host-provider.md](../validations/01-host-provider.md)。总体设计 11.5 原定本文在它出结论后起草；本稿提前写出，凡依赖它的章节原先只给候选、事先定下的判定标准与工作假设，标【待验证 1】。现已按结论改写：原标【待验证 1】的章节，有定论的改标【已验证 1】，没有定论的改标“验证 1 后待定”；§10、§16 原标【建议】，结论或结果写在节首，§10 的标题另注复核标准的状态，§16 的标题不变（§23 汇总表；§25 第 41 条）。2026-11-16 至 11-18 按决定 A-3、A-1、A-4 做了补测，报告见[补测 S1](../validations/s1-host-provider-supplement.md)；结论与补测后的决定 S-1、S-3、S-5（[决定记录 2026-11-18](../validations/decisions-2026-11-18.md)）已写入 §9.5、§10 与 §23 |
| 事实依据 | [调研 01](../design/research/01-cluster-lifecycle.md)、[调研 05](../design/research/05-observability-traffic.md)、[调研 07](../design/research/07-ai-compute.md)、[调研 10](../design/research/10-baremetal-offline.md)、[调研 11](../design/research/11-gaps-and-conflicts.md)、[调研 12](../design/research/12-round-2.md)（含文末勘误）；本文新核对的上游事实列在附录 A（第 1–26 条 2026-11-14 核对，第 27–31 条 2026-12-06 核对，会过时） |

**怎样读这份文档**

- 引用总体设计的章节写“总体设计 4.5”；引用本文写“§11.3”；引用第一份 RFC 写“RFC 0001 §6.7”。总体设计 11.1 的限时验证简写为“验证 1”等。2026-12-06 的评审决定简写为“决定 H-n”（[评审记录](../validations/review-2026-12-06.md)）。
- 术语沿用总体设计文首的术语表。“主机池”指 HostPool（一组已登记的主机）；“节点池”指 KubeadmControlPlane 或一个 MachineDeployment（一组 Machine）。两者不是一回事。
- 小节标题后的标记：

| 标记 | 含义 |
|---|---|
| 【细化】 | 方向已由总体设计或 13.1 定下，本文只补细节 |
| 【建议】 | 本文提出的方案，评审通过后生效；2026-12-06 的评审结果见下一行 |
| 【建议】【细化】 | 2026-12-06 起，凡没有另注的，已按决定 H-1 采纳为定稿内容；不采纳或改了的，在该节首段末或改动处注明“决定 H-n” |
| 【待验证 1】 | 结论取决于验证 1。本文给候选、判定标准与工作假设 |
| 【已验证 1】 | 验证 1 已按事先定下的标准给出结论，本节已按结论改写；原候选与判定标准保留在本节与 §23，供追溯 |
| 【验证 1 后待定】 | 验证 1 已做，但这一处没有定论（无法判定，或交评审、由某工作线决定）；工作假设暂不变，见 §23“验证后待定的事” |
| 【已定（决定 X-n）】 | 验证后留给人定的事，负责人已按决定单决定（[决定记录](../validations/decisions-2026-11-15.md)），本节已按决定改写；原候选、判定标准与验证结果保留。决定 T-n 见 [2026-12-06 的决定记录](../validations/decisions-2026-12-06.md)（负责人授权编排者按推荐定稿）；决定 H-n 见 2026-12-06 的[评审记录](../validations/review-2026-12-06.md)（负责人授权编排者代评审） |
| 【做法已定（决定 X-n），补测中】 | 做法已定，补测或原型还没做完；判定标准已在补测前写进本文，结论出来前工作假设不变 |
| 【已定（决定 X-n；补测 Sm）】 | 做法已定的事已按补测前写定的标准补测，结论写入本节（补测报告 Sm；补测之后留给人定的事见[决定记录 2026-11-18](../validations/decisions-2026-11-18.md) 的决定 S-n）；补测前写定的判定标准原样保留 |
| 【做法已定（决定 X-n），待补测】 | 2026-11-29 的目标没有赶上，补测或补跑还没做完，期限按决定 G-3；结论出来前工作假设不变 |
| 【待原型】 | 总体设计写明由阶段二原型回答（4.5 的 etcd 恢复），本文给候选与要回答的问题 |
| 【待评估】 | 总体设计写明在某个时点前评估（4.6 的“hub 是否由 Cluster API 管理”） |

- 数值（阈值、超时、保留份数）都是初值，标“初值”；要实测才能定的写“待实测”。
- 13.1 的三十一项本文不改动。发现的矛盾与缺口记在 §25，不直接改总体设计。§25 各条已于 2026-12-06 逐条定，采纳的已写入总体设计修订 7（决定 H-3）。
- 定稿之后的修改（决定 H-11）：纠错与澄清直接改，在文首状态格记日期；改契约或改设计取舍的，先写决定再改（同总体设计 10.2 的 RFC 流程）。仍标待验证、待原型、待评估、“待补测”或“随实现写定”的地方不挡定稿：结论出来之前按本文的工作假设实现，结论按 §23 的回填规则写回；随实现写定的细节写进代码与 API 参考，不改本文已定的契约（决定 H-8）。

## 摘要

本文回答总体设计里写明归“已有主机 provider 与集群生命周期”RFC 的问题，加上 RFC 0001、RFC 0002、RFC 0003 留给本文的部分，去重后 49 个（清单见 §2）。主要结论：

1. **自研还是复用**按验证 1 的事先标准判定为自研（S2 成立，把握高）；本文在总体设计的三条标准之外追加三条，并建议在矩阵运行之前加一个不超过 2 天的“第 0 步”，读上游源码判定 S4。追加的三条只作记录，第 0 步已做；两者作为验证 1 的补记写进 11.1 第 1 项，不改事先写定的标准（决定 H-3）。正文按“自研，沿用主机池与认领模型”展开（§3）。
2. **资源**。provider 在 `infrastructure.cluster.x-k8s.io` 组里定义十种资源：集群级的 `Host`、`HostPool`、`HostAction`，带命名空间的 `HostCluster`、`HostMachine` 及两种模板、`HostRemediation` 及其模板、`HostTask`。凡不能由外部状态重建的信息（认领、预留、待回收、上次服务的集群、身份指纹）都放在 spec，由控制器写；人的动作经 `HostAction` 表达。provider 不认识引导格式，kubeadm 的专有处理都在主机 agent 的引导适配器里（§4、§5.6）。
3. **主机 agent 与 hub 的契约按 RFC 0002 §11**：每台主机一个与 `Host` 同名的 `HostTask`，一次放一个带序号的类型化操作；引导数据按认领单独授权。十四种操作里没有执行任意命令的类型。CABPK 适配器只接受 `write_files` 与一条固定形式的 `runcmd`，不执行 `runcmd`，由主机 agent 自己调用 kubeadm。操作以（任务对象 UID, hub 纪元, 序号）标识。安全判定所用的状态（绑定、已完成的操作、hub 纪元、最高平台版本）放在不截断的状态文件里，本地审计只作记录（§5）。
4. **预检**给出主机级 47 项的判定表（另有 GPU 节点 6 项、升级前的集群级 13 项），处置分“拒绝 / 告警 / 经授权修复”三种；时间以“与 hub 的偏差”为准，hub 可选作时间源，默认不开启；没有 DNS 的站点要求端点用 IP（§6）。
5. **重入**。新 Machine 只认领本节点池（按 UID）预留下来的原主机；节点名取主机名、providerID 取主机 ID，所以同机同名。主机要被另一个集群认领，默认先重新入网（§4.4）。门禁用 Cluster API 的 readinessGates 与 pre-drain 钩子实现，排空不设上游超时、由平台计时告警（§11）。
6. **升级**经 `UpgradePlan`：创建时不得带批准，批准只能经浏览器会话加重新认证写入，并绑定对象 UID、spec 与计划内容；直接改版本字段的请求被 hub 准入拒绝，只有平台管理员带重新认证的单次请求例外。“禁止回落”在计划阶段判定并阻断，不靠删除之后再扣住（§12）。
7. **etcd** 的补丁版本在装机时随版本元组钉住（按验证 1 取 §8.2 的 A）；快照按 RFC 0002 新增的一类上传经主机任务连接上传，由 hub 写入内置仓库的独立路径，控制面主机不持有仓库写凭据；每份快照一个数据密钥，用成员集群的备份公钥包封，私钥不进 hub，恢复时由管理员在本地重新包封给目标主机（§8、§13）。
8. **默认 CNI 改选 Cilium**（1.20，替代 kube-proxy，不装 kube-proxy；补测 S1 第 1 节与决定 S-1，把握中）。验证 1 按 §10 的复核标准触发了重新评估 Cilium；补测里 Cilium 一组通过，Calico 加启动污点门禁一组不通过（看到结果之后定的读法，决定 S-1）。随之自建集群的默认 Kubernetes 版本按总体设计 7.1 的规则落到 1.36（2027-06-28 结束支持，早于 1.0），离线包、CNI 适配层、清理白名单与装机矩阵跟着改，阶段一按 Calico 做的部分返工。原建议 Calico（nftables 数据面，配 kube-proxy 的 nftables 模式；理由是它的测试范围覆盖最新的 Kubernetes 次版本，默认版本可取 1.37，并另设“上一个次版本”一档作升级起点），补测后被上面的结论取代。自建集群不设可选一档；“上一个次版本”一档保留，改为默认的前一个次版本（现在 1.35），首发时只作 e2e 的起点，不开放新建生产集群（决定 H-2，§10）。所选 CNI 在 Rocky 9、Debian 13 上的完整一轮已按决定 S-5 补跑，两种系统都没有出现（补记（2026-12-06）：各一次计数运行，§10 复核标准第 1、2 条没有出现，连通最长中断 Rocky 9 为 2 s、Debian 13 为 4 s，整轮重跑 0 次）；节点本地代理按同一批补测定为不提供（决定 S-3，§9.5）；1.0 的集群模板只带 Cilium，Calico 不进（决定 T-4（2026-12-06））（§10、§23）。
9. **节点故障**用 MachineHealthCheck 的外部修复（`HostRemediation`）：可达时先自动做一次不破坏状态的修复，破坏性处置默认要人确认；不可达时不删 Machine。外部修复下上游对控制面修复的前置检查不运行，由 provider 自己执行（§14）。
10. **hub** 的三节点升级用 kubeadm 的标准就地流程，不做重置重入；kubeadm 证书由 `matrctl` 安装的定时任务自动续期。是否让 hub 由 Cluster API 管理，给出四条评估标准，工作假设是维持现状。hub 从旧快照恢复后，纪元取自 RFC 0002 的 `HubEpoch`，放行按 RFC 0002 定的来源，恢复前作出的人工决定全部作废（§17）。
11. **系统扩展**。集群生命周期是一个系统扩展 `cluster-lifecycle`，含 Cluster API core、kubeadm 的两个 provider、本 provider 与默认不启用的原地更新组件，只有 hub 侧。阶段一由引导流程按 RFC 0003 §12.3 的约束安装；有自建集群、未报废的主机或未终结的运维对象时拒绝卸载（§17.7）。

只有候选的部分汇总在 §23；留给评审的问题在 §24，各条的答复注在条末（决定 H-2）。

---

## 1. 范围

### 1.1 在范围内

已有主机 provider 的资源模型与 Cluster API v1beta2 契约；主机身份与入网里归本文的部分；主机预检；离线制品在主机侧的分发与校验；运行时基线与 etcd 版本策略；控制面端点与高可用；默认 CNI；同机重置重入与升级（含单控制面、原地更新扩展、回滚）；etcd 备份与恢复；节点故障处置；证书轮换；hub 自身的生命周期编排；集群生命周期系统扩展的组成、引导安装、实例清单与权限例外；ClusterClass 与集群模板（含组件清单的条目）；存储驱动与 GPU 节点在生命周期一侧的要求；纳管与迁移的前置条件；装机矩阵 e2e。

### 1.2 与另外三份 RFC 的分工

按总体设计 4.5“主机身份与入网”表后的划分、11.5 的 RFC 表与第 14 节第 2 项写。初稿时另外两份 RFC 尚未写出；本稿已对照 RFC 0002（agent、隧道与下发）与 RFC 0003（扩展契约）的现行文本改写交界，并按四份 RFC 的交叉核对结果修改；交叉核对后剩下的分歧经仲裁裁定，涉及本文的各条及处理结果见附录 E。表中“已对齐”指按对方的现行文本写。

| 事项 | 归属 | 本文与它的交界 |
|---|---|---|
| 主机 agent 的入网凭据、入网后的证书（有效期、轮换、过期后的恢复）、取数范围的鉴权与拉取协议、hub 侧主机任务端点、平台根 CA 与入口信任锚 | RFC 0002 §4.3、§4.7、§11 | 已对齐 RFC 0002 §11.1 的四条契约（§5.1）：每台主机一个与 `Host` 同名的 `HostTask`，操作以（任务对象 UID, hub 纪元, 序号）标识（§5.5）；`Host` 上的主机 ID 与 `certificatesNotBefore`，恢复窗口是 `matr-hosts` 里的 `RecoveryWindow` 类 Enrollment（§4.3）；provider 遵守暂停与恢复围栏（§4.2、§17.5）；按认领授予引导数据的 Role 带固定标签与到期注解（§5.1）。主机 ID 由注册控制器在批准入网时分配，主机池的入网批准策略字段在 `HostPool` 上（§4.3、§4.4）。入网命令钉入口信任锚的公钥指纹，认证配置与节点镜像源里的 CA 取自信任包，随根 CA 更换由本文下发（§5.4、§15.3） |
| hub 从较旧备份集恢复后的四种情况 (a)–(d)；恢复流程的先后与审计重放 | RFC 0002 §12 | 已对齐：纪元取自 `HubEpoch`（RFC 0002 §12.1）；逐集群、逐主机池的放行按 RFC 0002 定的唯一来源 `Recovery`，经 `/host/v1/info` 送到主机 agent（RFC 0002 §11.5、§12.6；本文 §17.5、§24 第 14 条）。本文给出 provider 与主机 agent 一侧的规则、差异报告的格式与修正动作、快照之后入网的主机怎样重建主机对象，以及 provider 一侧要列入 RFC 0002 §12.4 重放清单的操作（§17.5）。快照之后新建的自建集群能否重建 Cluster API 对象，本文建议 1.0 不承诺，与 RFC 0002 §12.5 的“1.0 内只提供候选一”一致，两边已一并确认（决定 H-2；§20、§25 第 33 条） |
| 自建集群建成后 `matr-agent` 的安装与注册 | RFC 0002 §4.2 | 已对齐：provider 在 CNI 与控制面 VIP 就绪后在 `HostCluster` 上置 `CNIReady`，平台的集群控制器据此经连接 (1) 安装 agent（§4.6） |
| 集群 ID 的来源与接管 | RFC 0002 §4.1 | 已对齐：集群 ID 是平台 Cluster 的 `spec.clusterID`，接管时可以沿用；本文凡判断“是不是同一个集群”的地方都比 Cluster API Cluster 的 `metadata.uid`（§4.3） |
| Cluster API 对象的命名空间布局；平台 Cluster 与 Cluster API Cluster 的同名约束；“解除生命周期管理、转为纳管” | 本文（RFC 0002 §8.3 按本文 §4.1、§4.6 写） | 每个 `matr-capi-<集群名>` 只放一个名为 `<集群名>` 的 Cluster API Cluster；同名冲突由平台的集群控制器拒绝注册，不靠内核的原生准入；不提供“转为纳管”（§4.1、§4.6） |
| 排空节点的承载对象与执行 | 本文（只用于自建集群） | 本文定义 `NodeMaintenance`，由生命周期控制器在人批准之后以自己的身份执行（§14.3）；它与 `UpgradePlan` 同类，RFC 0001 §5.2 第 3 点已确认它不属于排除的“代用户异步执行”。纳管集群 1.0 不提供经平台的排空，维持 RFC 0001 §12.3 成员集群表的“拒绝” |
| 主机 agent 身份的名字格式、高危操作的重新认证清单、mcp 通道对各资源组的开放范围、hub 上的 RBAC 编译与组裁剪 | RFC 0001 | 本文新增的资源按 RFC 0001 §12.3 的格式给出提议与理由（§21），条目以 RFC 0001 §6.10、§12.3 定稿为准；确认 `UpgradePlan` 满足 RFC 0001 §12.3 的五条放宽条件（§12.2；RFC 0001 §17 第 13 条定 1.0 内不放宽，决定 H-2）；本文提议增补的重新认证条目已并入 RFC 0001 §6.10 的清单（§24 第 8 条）；`HostRemediation` 决定的例外已写进 RFC 0001 §12.3，已定接受（决定 H-2；§24 第 11 条，RFC 0001 §17 第 19 条）；`/apis` 白名单里 Cluster API 一侧的资源清单与集群管理员在 `matr-capi-<集群名>` 里的规则由本文给出（§21、§24 第 7 条），编译与组裁剪扩到这个命名空间归 RFC 0001，已写进 RFC 0001 §10.3、§10.4 |
| 直连模式的认证配置 | 内容归 RFC 0001 §6.7（其中的 CA 按 RFC 0002 §4.3 为入口信任锚），下发归本文 | §15.3 |
| 集群生命周期系统扩展的组成、安装、卸载与权限例外；CNI、控制面 VIP 之外的集群模板组件；第三方扩展能申请的权限 | 包格式、接管约束、卸载规则与例外机制归 RFC 0003；系统扩展由哪些组件构成、哪些对象算实例、需要哪些例外、引导流程怎样装，归本文 | 本文回答 RFC 0003 §12.1–§12.3 留下的部分：拆成一个扩展 `cluster-lifecycle`、实例清单、阶段一按 §12.3 的约束安装、hub 侧的权限例外清单（§17.2、§17.7）；`ops.matrspace.com` 的四个 CRD 由内核安装（§21）；扩展的 Kubernetes 版本范围按 RFC 0003 §3.4 的 `host.kubernetes.cluster` 判定（§6.5 U-12）；存储驱动的健康检查声明是 `ClusterTemplate` 组件清单条目的字段（§16、§18）；runtime 组归 `cluster-lifecycle`，RFC 0003 §7.2 已把对这个组的写列为只给系统扩展（§24 第 13 条） |

### 1.3 不在范围内的其他事项

| 事项 | 归属 |
|---|---|
| hub 上凭据的静态加密方案 | 总体设计 11.5 的限期决定（阶段一出口前）。本文新增的凭据补进它的输入清单（§25 第 31 条） |
| hub 内置仓库的长期形态 | 总体设计 11.5 的限期决定（阶段一内）。§13.1 的备份落点依赖它 |
| 合规基线检查的工具 | 未调研，阶段三（总体设计 4.5） |
| 私有云与虚拟化的上游 provider、托管控制面 | 1.0 之后 |

---

## 2. 待答问题清单

下表由全文搜索得到：总体设计里有 24 行提到“已有主机 provider 与集群生命周期”，加上写明“由 11.1 第 1 项回答、结论写进该 RFC”的各处、11.5 的 RFC 表与第 14 节第 2 项的范围说明、RFC 0001 留给本文的三处（RFC 0001 §1、§12.3、§17 第 8 条），RFC 0002 留给本文的五处（RFC 0002 §4.2、§8.3、§11.1、§12.3、§12.5），以及 RFC 0003 留给本文的两处（RFC 0003 §12.1 与 §12.3 合为一问，§12.2 一问），去重后 49 个问题。“状态”一列：**已答**指本文给出方案；**候选**指结论取决于验证、原型或评估；**建议**指本文的答复要改动 11.1 的安排、原待评审（只有 Q14 用过这一状态，2026-12-06 已定，决定 H-2）。

| # | 问题 | 出处 | 本文 | 状态 |
|---|---|---|---|---|
| Q1 | provider 复用上游还是自研；判定标准与两种结论下的走向 | 4.5、11.1 第 1 项 | §3 | 已答（已验证 1：自研） |
| Q2 | provider 资源的名称与模型，与 v1beta2 契约的对应 | 第 6 节、11.5、14 第 2 项 | §4、§21 | 已答 |
| Q3 | 主机对象与主机池 | 4.5、4.6 | §4.3、§4.4、§5.2 | 已答 |
| Q4 | 控制面资格 | 4.5、4.6 | §5.3 | 已答 |
| Q5 | SSH 引导：主机密钥校验、凭据保存与撤销 | 4.5、4.6 | §5.4 | 已答 |
| Q6 | 主机 agent 可执行操作的类型清单 | 4.5、4.6 | §5.5 | 已答 |
| Q7 | 主机本地审计 | 4.5、4.6 | §5.8 | 已答 |
| Q8 | 每台 Machine 的引导数据 Secret 在引导完成后的生命周期 | 4.6、调研 12 建议 1 | §5.7 | 已答（上游是否清理：未核实，§23 V1） |
| Q9 | 预检的完整判定表（11.4 阶段一第 1 条的验收依据） | 4.5、11.4 | §6.2 | 已答（阈值为初值） |
| Q10 | 是否由 hub 充当时间源 | 4.5 | §6.3 | 已答 |
| Q11 | 没有 DNS 时主机名解析与集群内 DNS 的上游转发 | 4.5 | §6.4 | 已答 |
| Q12 | 主机二进制与离线软件源的分发方案 | 4.5、4.10 | §7 | 已答 |
| Q13 | etcd 补丁版本装机时指定还是升级前补升 | 4.5、11.1 第 1 项 | §8.2 | 已答（已验证 1：取 A） |
| Q14 | 控制面端点怎样取值 | 4.5、11.1 第 1 项 | §9.1 | 已答（已定，决定 H-2：取值由 §9.1 回答，三种入口的端到端行为作为装机矩阵的断言，§22.2；验证 1 已回答这一问，维持 VIP 或域名；11.1 第 1 项里验证前写定的问题照留，§25 第 21 条） |
| Q15 | 节点侧能否、何时改指本地代理 | 4.5、11.1 第 1 项 | §9.5 | 已答（已定，决定 A-1；补测 S1 第 2、3 节与决定 S-3：任一条不满足，维持 P1，节点本地代理不提供；这一结局以 §10 取“G 不通过”为前提。验证 1 时为无法判定，§23） |
| Q16 | kube-vip 静态 Pod 的 `super-admin.conf` 引导切换 | 4.5 | §9.3 | 已答 |
| Q17 | 默认 CNI | 4.5、第 8 节决策 21 | §10 | 已答（已定，决定 A-3；补测 S1 第 1 节与决定 S-1：改选 Cilium（1.20，替代 kube-proxy），把握中；G 组取“不通过”是看到结果之后定的读法（决定 S-1）。验证 1 按 §10 复核标准第 3 条触发了重新评估，原建议 Calico。所选 CNI 在 Rocky 9、Debian 13 上按决定 S-5 补跑，两种系统都没有出现（补记（2026-12-06））；1.0 的集群模板只带 Cilium，Calico 不进（决定 T-4（2026-12-06）），见 §10、§23 待定第 3、4 条） |
| Q18 | 七条重入不变量的机制 | 4.5 | §11.3 | 已答 |
| Q19 | 节点属性在哪里声明；手工打在 Node 上的是否保留 | 4.5 不变量第 2 条 | §11.4 | 已答 |
| Q20 | 存储驱动的健康检查声明放在哪里 | 4.5 不变量第 5 条 | §11.3、§16、§18 | 已答（放在 `ClusterTemplate` 组件清单的存储驱动条目上，字段已定，§18） |
| Q21 | UpgradePlan 的字段；“未经批准的计划不会被执行” | RFC 0001 §12.3、第 6 节 | §12.2 | 已答（逐条满足 RFC 0001 §12.3 的放宽条件，作为以后放宽的依据；1.0 内不放宽，RFC 0001 §17 第 13 条，决定 H-2） |
| Q22 | 原地更新是否提供“禁止回落” | 4.5 | §12.5 | 已答 |
| Q23 | 成员集群的单控制面就地升级是否与 hub 同等支持、与 KubeadmControlPlane 怎样配合 | 4.5、7.1、第 8 节决策 6、11.1 第 1 项 | §12.4 | 已答（已验证 1：A 原样不成立，支持矩阵维持现状；改过的 A 已定（决定 A-2）：作为阶段二候选 A′，转正前支持矩阵不变，§12.4、§23） |
| Q24 | “按旧版本重入”在 Cluster API 里怎样表达（回滚） | 4.5、11.1 第 1 项 | §12.6 | 已答（已验证 1：取 R-a） |
| Q25 | etcd 备份以 hub 为目标时落在哪块盘 | 4.5 | §13.1 | 已答 |
| Q26 | etcd 备份的保留策略与加密密钥归属 | 4.5 | §13.2 | 已答 |
| Q27 | etcd 恢复的编排：谁编排、是否暂停 KubeadmControlPlane、其余控制面怎样重新加入、hub 上的 Machine 怎样对齐 | 4.5 | §13.3 | 候选（阶段二原型） |
| Q28 | 节点故障处置的默认值；MachineHealthCheck 怎样配置 | 4.5 | §14.1、§14.2 | 已答 |
| Q29 | 排空节点这类多步操作的声明式承载对象 | RFC 0001 §13、§17 第 8 条 | §14.3 | 已答（只用于自建集群；纳管集群 1.0 不提供经平台的排空） |
| Q30 | 成员集群的证书轮换怎样编排 | 4.5、4.6 | §15.1 | 已答 |
| Q31 | hub 的 kubeadm 证书续期是定时自动执行还是告警后由管理员执行 | 4.6 | §15.2 | 已答 |
| Q32 | 直连模式的认证配置怎样下发到控制面节点 | 4.2、RFC 0001 §1、§6.7 | §15.3 | 已答（自动重新加载与空配置已按上游文档与源码确认，附录 A 第 20、21 条） |
| Q33 | 自建集群默认审计策略怎样下发 | 4.2 | §15.3 | 已答 |
| Q34 | 平台 Cluster 与 Cluster API Cluster 的删除先后与连带清理 | 4.4 | §4.6 | 已答 |
| Q35 | hub 的首装、扩到三控制面、换节点、Kubernetes 升级的编排；与成员集群共用执行库的边界 | 4.6、10.1 | §17.1–§17.4 | 已答 |
| Q36 | 三节点 hub 逐台升级的方式 | 4.6、第 8 节决策 6 | §17.4 | 已答 |
| Q37 | hub 从较旧备份集恢复后，provider 与主机 agent 怎样不按过期状态调谐 | 4.6 灾备 (b) | §17.5 | 已答（与 RFC 0002 §12 对齐） |
| Q38 | 是否改为让 hub 由 Cluster API 管理：评估标准 | 4.6、11.5 | §17.6 | 候选（阶段一结束前评估） |
| Q39 | ClusterClass 的适用性；集群模板 | 4.5、第 14 节第 4 项 | §18 | 候选（工作假设） |
| Q40 | GPU 节点的预检与驱动 | 4.5、7.3、11.3 | §19 | 已答（检查项清单由 E 线提供） |
| Q41 | 纳管与迁移的前置条件（生命周期一侧） | 4.5 | §20 | 已答（快照之后新建的集群能否重建生命周期对象：1.0 不承诺，作为阶段二之后的研究项，与 RFC 0002 §12.5 一致；已定，决定 H-2） |
| Q42 | 装机矩阵 e2e 的四条路径怎样落地 | 10.2、11.4 | §22.2 | 已答 |
| Q43 | RFC 0002 §11.1 的四条契约：任务对象与操作的标识、主机对象上的字段与恢复窗口、遵守暂停与围栏、引导数据授权的标签与到期 | RFC 0002 §11.1 | §4.2、§4.3、§5.1、§5.5 | 已答 |
| Q44 | CNI 就绪的时点由 provider 以条件报告 | RFC 0002 §4.2 | §4.6 | 已答 |
| Q45 | 同名 Cluster API Cluster 的处理；是否提供“解除生命周期管理、转为纳管” | RFC 0002 §8.3 | §4.1、§4.6 | 已答 |
| Q46 | 恢复后差异报告的格式与修正工具 | RFC 0002 §12.3 | §17.5 | 已答 |
| Q47 | 快照之后入网的主机怎样重建主机对象 | RFC 0002 §12.5 | §17.5 | 已答 |
| Q48 | 集群生命周期系统扩展拆成几个扩展、各含哪些组件与 API 组；hub 引导流程怎样按扩展名安装；hub 侧需要哪些权限例外；用 Helm 装在已有集群上的 hub 怎样装它、怎样预置信任根 | 3.2、RFC 0003 §12.1、§12.3、§19 第二张表第 13、27 条 | §17.2、§17.7 | 已答（例外清单的完整内容待试跑，§23） |
| Q49 | 哪些对象算系统扩展的实例、阻止卸载；控制器怎样据此维护删除保护标签 | 3.2、RFC 0003 §12.2、§19 第二张表第 27 条 | §17.7 | 已答 |

总体设计第 6 节原写的“已有主机 provider 的 Host、HostPool、HostMachine 等（名称待本 RFC）”由 Q2 覆盖，汇总在 §21；十种资源名已写进总体设计第 6 节（修订 7，§25 第 36 条，决定 H-3）。总体设计 11.1 第 1 项“要回答的问题”五条分别对应 Q1、Q13、Q14/Q15、Q23 与 §23 的对比记录（V9）。

---

## 3. 复用上游还是自研【已验证 1】（Q1）

**验证 1 的结论**（2026-11-15，[报告](../validations/01-host-provider.md) 第 6.1、6.2、7 节）：自研，只沿用主机池与认领模型，把握高（依据 S2）。依据总体设计的三条：S2 成立（RemoteMachine 静默丢弃文件与命令以外的段落，三种系统的控制面与工作节点上都看到，与源码一致），S1、S3 不成立（S3 的“可外挂改造”依赖 k0smotron v2.3.1 吞掉清理失败的行为）。本文追加的 S4（只作记录，不参与判定）在效果上成立，但依据是 Job 路径要改上游代码才能作正式路径，不是“只能走 SSH”，这一依据较弱；按 §3.1 的建议把 S2 降为记录项时，结论改由 S4 支撑（报告第 7 节）。这一建议没有采纳：11.1 第 1 项的事先标准不改，验证 1 的结论仍以 S2 为依据（§25 第 40 条，决定 H-3）。

### 3.1 事先定下的判定标准

总体设计 11.1 第 1 项写定的三条，出现任一条即自研，只沿用主机池与认领模型：

| # | 标准 | 出处 |
|---|---|---|
| S1 | 需要 fork 才能满足 v1beta2 契约 | 总体设计 |
| S2 | CABPK 引导数据中文件与命令以外的段落不被执行 | 总体设计 |
| S3 | 清理必须长期保留 SSH 凭据，不能改造为“SSH 仅引导 + 主机 agent 出站执行” | 总体设计 |

本文追加三条（原建议在验证开始前由 C 线确认后并入 11.1 第 1 项。2026-12-06 按负责人授权由编排者代 C 线按现行文本确认（决定 H-10）；三条只作记录，作为验证 1 的补记写进 11.1 第 1 项，不改事先写定的标准，§25 第 40 条）：

| # | 标准 | 为什么 |
|---|---|---|
| S4 | 装机本身（含每次重入时的引导）必须经 SSH 执行 | 默认升级路径是同机重置重入，每次升级每台主机都要重新执行引导数据。装机必须经 SSH，等于 hub 长期持有全部主机的 SSH 凭据，与 S3 同一个问题，只是发生在装机而不是清理 |
| S5 | 不 fork 就实现不了“释放的主机只能被同一节点池的新 Machine 认领”（§4.4 的预留规则） | 不变量第 1 条的前提 |
| S6 | 不 fork 就区分不了“重入”与“回收”两种清理语义 | 不变量第 3 条的前提 |

**“fork”的定义**（S1、S5、S6 共用）：修改上游代码，或以补丁形式维护上游代码。只经上游公开的 API 与 CRD 交互的独立控制器（§3.2 复用一栏里的 `Host`、`HostPool`、`HostTask` 与主机 agent）算“外挂”，不算 fork。

**S2 与 §5.6 的关系**。§5.6 本身就拒绝 `users`、`ntp`、`diskSetup`、`mounts`，默认拒绝三种命令段落，本文的 provider 执行的段落比 RemoteMachine 还少。采纳 §5.6 之后，S2 成立不再构成自研的理由，只作记录项。本文建议 11.1 第 1 项照此修改。已定（决定 H-3，§25 第 40 条）：11.1 第 1 项的事先标准不改，验证 1 按总体设计计入 S2；S2 作记录项只用于以后重新评估复用时写定的新标准。

另记录两项，不作为判定标准：k0smotron main 依赖 cluster-api v1.13.6 对 v1.14、v1.15 的影响（总体设计）；RemoteMachine 自身 API 的版本。RemoteMachine 自身的 API 自 k0smotron v2.0 起有 v1beta2，v2.3.1 的契约为 v1beta2、CRD 存储版本为 v1beta2，调研 01 第 5 条写的“只有 v1beta1”已过时（验证 1 实测）。v1beta2 契约要求的是 CRD 上的契约标签而不是 provider 自身 API 的版本（附录 A 第 1 条），所以 API 版本本身不构成 S1。

**S4 可以先读源码判定**。调研 01 第 5 条记录 RemoteMachine 的 SSH provisioner 只执行引导数据中的文件与命令两部分，第 6 条记录“RemoteMachine 靠 SSH”。按这两条，S4 很可能成立（推断；验证 1 读源码并运行确认在效果上成立，但依据是 Job 路径要改上游代码，见 §3 开头的结论段）。S4 是 RemoteMachine 的设计属性，读带 tag 的源码就能判定，用不着矩阵运行。所以本文建议在验证 1 的矩阵运行之前加一个“第 0 步”：

| 项 | 内容 |
|---|---|
| 谁做、多久 | C 线，不超过 2 天 |
| 读什么 | k0smotron v2.3.1（调研 01 记录的最新版本）带 tag 的源码 |
| 判定标准（事先写定） | RemoteMachine 除 SSH（含经 Job 执行 SSH）外没有别的装机路径，即 S4 成立；provisioner 不处理 cloud-config 中 `write_files`、`runcmd` 以外的键，即 S2 成立（按上文只作记录）。注（验证 1 读源码）：Job 路径的 `sshCommand`、`scpCommand` 可配置，“经 Job 执行 SSH”只是默认值；S4 在效果上成立的依据是 Job 路径不等引导完成、不清理，要改上游代码（报告第 5.5 节第 5 条、第 6.2 节） |
| S4 成立 | 按 11.1 第 1 项的规则定为自研并记录依据；取消 RemoteMachine 的矩阵运行，验证 1 的时间全部用于 §8.2、§9.5、§12.4、§12.6、§10 与 §23 追加的验证点 |
| S4 不成立 | 照原计划做 RemoteMachine 的矩阵运行，按 S1–S6 判定 |

这不违背 11.1“判定标准在验证开始前写定，结论按标准给出，不按偏好”：标准在动手前写定，第 0 步是按标准取证，只是取证的手段是读源码而不是运行。这一改动影响 11.1 第 1 项“做什么”的第一句，列为设计取舍（§25 第 40 条）。已定（决定 H-3）：“做什么”不改，第 0 步作为验证 1 的补记写进 11.1 第 1 项。第 0 步做完之前，“结论是自研”只是工作假设（验证 1：第 0 步已做，结论与运行一致）。

### 3.2 两种结论下的走向

| | 自研（按验证 1 取这一项） | 复用或贡献上游（验证 1 未采用） |
|---|---|---|
| provider | 按 §4 的十种资源实现，C 线全部承担 | 以 RemoteMachine / PooledRemoteMachine 为 InfraMachine，本文的 `Host`、`HostPool`、`HostTask` 与主机 agent 作为外挂（§3.1 的定义：外挂不算 fork）；要把“主机 agent 执行引导数据”贡献进上游，或在上游接受前维护补丁 |
| 依赖 | Cluster API 与 CABPK | 另跟随 k0smotron 的发布及其 cluster-api 依赖版本（总体设计 11.1） |
| 不变的部分 | 主机池与认领模型；主机 agent 与 `HostTask`；预检；离线制品；升级、备份、故障处置的编排；阶段一出口 | 同左 |
| 本文要改写的章节 | 无 | §4.2、§4.5、§5.6 |

### 3.3 正文的展开前提

按验证 1 的结论，正文按“自研，沿用主机池与认领模型”展开。验证 1 的其余问题（etcd、单控制面、回滚、本地卷）不依赖 provider 是谁写的：其中只涉及 KubeadmControlPlane 行为的部分可以先在 Cluster API 自带的 Docker provider 上回答，涉及主机的部分用本文 provider 的最小原型在虚拟机上回答（§23）。（验证 1 实际在一级系统的虚拟机上用 k0smotron RemoteMachine 的原型回答了这些问题，报告第 7 节写明这些结论不依赖 provider。）

---

## 4. 资源模型

### 4.1 总览【建议】（Q2、Q3、Q45）

API 组按 13.1 第 15 项用 `infrastructure.cluster.x-k8s.io`，provider 自身的 API 版本为 `v1alpha1`（总体设计第 6 节的约定），CRD 带契约标签 `cluster.x-k8s.io/v1beta2: v1alpha1`（附录 A 第 1 条）。

| 资源 | 范围 | 命名空间 | 用途 | 谁写 spec |
|---|---|---|---|---|
| `Host` | 集群级 | — | 一台已登记的主机 | 平台管理员写 §4.3 表中标为管理员的字段；provider 控制器只写 `hostID`、`identity`、`claim`、`reservation`、`reclaim`、`lastCluster` |
| `HostPool` | 集群级 | — | 一组主机及其入网、认领、复用、回收、修复策略 | 平台管理员 |
| `HostAction` | 集群级 | — | 人对一台主机的一次动作：解除预留、确认回收、确认报废，以及恢复后的修正（§4.3） | 平台管理员创建；控制器写 status |
| `HostCluster` | 带命名空间 | `matr-capi-<集群名>` | InfraCluster：控制面端点与入口方式、集群级的节点配置、各节点池的策略 | 按字段分：端点、入口方式、时间、DNS、节点配置只有平台管理员能写；`nodePools[]` 的排空告警时限与门禁项另允许该集群的集群管理员写（§4.5） |
| `HostClusterTemplate` | 带命名空间 | 模板所在命名空间 | ClusterClass 用（§18） | 平台管理员 |
| `HostMachine` | 带命名空间 | `matr-capi-<集群名>` | InfraMachine：一台 Machine 对应的主机 | Cluster API 从模板克隆；provider 写 `providerID`、`hostRef` |
| `HostMachineTemplate` | 带命名空间 | `matr-capi-<集群名>` | InfraMachineTemplate：节点池的主机选择条件；创建后不可变（§4.5） | 平台管理员 |
| `HostRemediationTemplate` | 带命名空间 | `matr-capi-<集群名>` | MachineHealthCheck 外部修复的模板（§14） | 平台控制器 |
| `HostRemediation` | 带命名空间 | `matr-capi-<集群名>` | 一次修复，由 MachineHealthCheck 按模板创建，与 Machine 同名 | MachineHealthCheck；人只写 `decision` 字段 |
| `HostTask` | 带命名空间 | `matr-hosts` | 每台主机一个，与 `Host` 同名，放当前这一个类型化的操作，带（hub 纪元, 序号）（§5.5，RFC 0002 §11.1 契约 1） | 只有 provider 控制器写 spec；主机 agent 只写 status |

命名空间：

- `matr-capi-<集群名>`：一个自建集群的 Cluster API 对象与 Secret。这就是总体设计 4.3、4.6 所说的“独立命名空间”，agent 凭证可读的 `matr-cluster-<集群名>` 不包含它（§25 第 11 条）。这个命名空间由平台管理员在建集群之前用本地 `matrctl` 与 hub 的管理员 kubeconfig 创建，不经网关；集群删除后由平台的集群控制器删除（§4.6；§24 第 15 条，决定 H-2）。每个这样的命名空间只放一个 Cluster API Cluster，名字必须等于 `<集群名>`。这一条只看本对象与所在命名空间的名字，由 hub 的原生准入策略检查；名字在命名空间内唯一，所以 Cluster API Cluster 的名字在全平台唯一，与平台 Cluster 一一对应（RFC 0002 §8.3 的同名约束）。要看别的对象的那几条（同名的平台 Cluster 已存在、残留物未清完）原生准入做不到，见 §4.6 第 1 步。网关身份在这些命名空间里没有 Secret 的任何权限（RFC 0001 §4.1）。集群级角色的 hub 规则怎样编译进这个命名空间、网关怎样按它裁剪组，归 RFC 0001（RFC 0001 §10.3、§10.4；角色内容见 §24 第 7 条）。
- `matr-hosts`：`HostTask`、主机的 hub 身份（RFC 0002 §11.4），以及主机的心跳 Lease。Lease 与 `HostTask` 同名（即与 `Host` 同名），由注册控制器在批准入网、创建主机身份时预先创建，随主机身份删除（RFC 0002 §11.4）；provider 只读它（get、list、watch），据此写 `Host` 的 `AgentConnected` 条件（§4.3）。主机 agent 只做 get、list、watch 与 update，持有者必须等于本主机的主机 ID，做法与 agent 的 Lease 相同（RFC 0002 §5.4、§11.4、§11.5）。这个命名空间只允许注册控制器创建 ServiceAccount 与 Secret（RFC 0002 §5.3），所以不放任何管理员写入的凭据。
- `matr-host-bootstrap`：以 SSH 入网的主机的引导期凭据 Secret（§5.4）。只有平台管理员能写；只有 provider 的 SSH 引导组件能读、能删；网关身份在这里没有任何权限。把它与 `matr-hosts` 分开，是因为网关在 `matr-hosts` 里能为主机身份签令牌（RFC 0002 §5.3），长期凭据不该与它同处。

`Host`、`HostPool`、`HostAction` 是集群级资源：对本主机 `Host` 的授权要用 ClusterRole 加 ClusterRoleBinding（按 `resourceNames`），入网令牌的端点路径里也没有命名空间段。这两处 RFC 0002 §11.2、§11.4 已据此改写；每台主机因此多一对集群级的 RBAC 对象，计入 RFC 0002 §11.4 的对象数估算。

`Host` 与 `HostPool` 取集群级，理由：主机是平台资产，在不同集群之间回收与再认领；Cluster API 契约只要求它直接交互的资源（InfraCluster、InfraMachine 及其模板）带命名空间（附录 A 第 1、2 条），`Host` 不在其列。回收与再认领会跨过信任边界，规则见 §4.4 的“跨集群复用”。

**为什么 spec 里有控制器写的字段**。总体设计 4.6 要求不能由 spec 与外部状态重建的信息不放进 status（备份工具恢复时会丢弃 status）。认领关系、预留、待回收、上次服务的集群、身份指纹都属于这一类，所以放在 spec，由 hub 准入策略限定只有 provider 的控制器身份能写这些字段，管理员与主机 agent 都不能。管理员要改变它们，只能创建 `HostAction`，由控制器核对后执行（§4.3）。主机 agent 只写 `Host` 与 `HostTask` 的 status（RFC 0002 §11.4）。

**保留的标签前缀**。`access.lifecycle.matrspace.com/` 前缀的标签表达“平台管理员授权给这个集群的东西”（§4.4 的 `allowedClusters`、§5.6 的 `custom-bootstrap`）。hub 准入只允许平台管理员组在平台 Cluster 上增、改、删这个前缀；平台的集群控制器把它同步到对应的 Cluster API Cluster 与命名空间 `matr-capi-<集群名>` 上，这两处只允许该控制器的身份写这个前缀。provider 只读 Cluster API Cluster 上的标签，不读平台 Cluster（§25 第 14 条）。

### 4.2 与 Cluster API v1beta2 契约的对应【细化】（Q43）

依据 v1.14.4 的契约文档（附录 A 第 1、2 条）。

| 契约规则 | 必选 | 本 provider 的做法 |
|---|---|---|
| 资源带命名空间、TypeMeta / ObjectMeta、API 组与契约标签 | 是 | `HostCluster`、`HostMachine` 及模板带命名空间；CRD 标签 `cluster.x-k8s.io/v1beta2: v1alpha1`。组用文档所说 SIGS 下的 provider 通常使用的 `infrastructure.cluster.x-k8s.io`；契约要求核心控制器对 provider 资源有完整读写权限，实现时核对默认 RBAC 是否已覆盖，没有覆盖就按契约用带 `cluster.x-k8s.io/aggregate-to-manager` 标签的 ClusterRole 授予（附录 A 第 1 条） |
| InfraMachine：`spec.providerID` | 是 | `matr-host://<主机 ID>`。主机 agent 在引导时把同一个值作为 kubelet 的 `--provider-id`（§5.6）。主机 ID 在重入前后不变，所以新旧 Machine 的 providerID 相同；§11.1 保证二者不同时存在 |
| InfraMachine：`status.initialization.provisioned` | 是 | `Bootstrap` 成功（kubeadm 已完成 init 或 join）后，与 `spec.providerID` 一起写入 |
| InfraMachine：`status.addresses` | 否 | 填节点 IP（§6.2 的 N-02） |
| InfraMachine：failure domain | 否 | 1.0 不做。日后用 `Host` 的机架或机房标签映射 |
| InfraMachine：原地变更 | 否 | `HostMachine` 的 spec 全部视为“只能经 rollout 改变”；原地更新只经 §12.5 的扩展 |
| InfraMachineTemplate；SSA dry run | 是；ClusterClass 必选 | 实现。SSA dry run 从第一天起支持，费用低，给 §18 留门 |
| InfraCluster：`spec.controlPlaneEndpoint` | 端点由 provider 提供时必选 | 由平台管理员在 `HostCluster` 上填写，provider 校验后原样作为端点（§9.1） |
| InfraCluster：`status.initialization.provisioned` | 是 | 端点与入口方式的创建前检查（§9.1）通过后置为 `true` |
| InfraClusterTemplate | ClusterClass 必选 | 实现 |
| pausing | 否 | 实现，按持有者分两类（下文）。这也是 RFC 0002 §11.1 契约 3 的前一半 |
| 终态失败 | 否 | v1beta2 起不再特殊处理（附录 A 第 1 条）。用 condition 表达，`reason` 写进文档 |

**暂停分两类**（这一段是【建议】）。§12.4 A、§12.6 R-b 与 §13.3 R1 都要先暂停 Cluster，再让主机 agent 执行操作；恢复围栏（§17.5）又依赖“暂停即不派发”。两者用的是同一个 `spec.paused`，所以按暂停的持有者区分：

| 类 | 怎样识别 | provider 的行为 |
|---|---|---|
| 契约意义上的暂停 | Cluster 的 `spec.paused` 或对象上的 `cluster.x-k8s.io/paused` 注解生效，且不属于下一类 | `HostCluster` 与 `HostMachine` 的调谐器停止；认领、回收、修复全部停止；不向任何主机写操作；按契约文档置 `Paused` condition（RFC 0002 附录 A 第 7 条） |
| 运维操作持有的暂停 | `UpgradePlan` 或 `EtcdRestore` 控制器暂停 Cluster 时，同时在 Cluster 上写注解 `lifecycle.matrspace.com/paused-by: <kind>/<命名空间>/<名>/<uid>`，并记下暂停前 `spec.paused` 的值。这个注解只允许这两个控制器的身份写（hub 准入） | 调谐器照样停止。三个条件同时满足时，provider 只为该操作当前步骤声明的那几种操作写 `HostTask`：暂停由这个操作持有；该操作已批准且处于 `Running`；hub 不处于该集群未放行的恢复纪元（§17.5）。写出的操作在 `spec.origin` 里引用这个操作，主机 agent 把它写进本地审计 |

- 人工设的暂停、恢复围栏设的暂停，都属第一类，一律不写操作。
- 只有持有者能解除自己的暂停，解除时恢复记下的原值。持有者对象被删除而注解仍在时，provider 告警，不自行解除。

### 4.3 Host【建议】（Q3、Q43）

字段（示例见附录 B.1）：

| 字段 | 谁写 | 内容 |
|---|---|---|
| `spec.hostID` | 注册控制器批准入网时分配（RFC 0002 §11.2），provider 据 Enrollment 写入；之后不可变 | UUID。主机 agent 的身份 `matr:host:<主机 ID>`（RFC 0001 §3.1）、providerID、审计都用它 |
| `spec.hostname` | 管理员（脚本入网时由 provider 按 Enrollment 预填） | 期望的主机名，也是节点名。预检核对与实际一致 |
| `spec.pool` | 管理员；主机被认领、预留或待回收期间不能改（准入） | 所属 `HostPool` 的名字，一台主机只属于一个池 |
| `spec.roles.controlPlane` | 平台管理员 | `enabled` 与 `identityDigest`：控制面资格绑定到入网后的身份指纹（§5.3） |
| `spec.network` | 管理员，可空 | 节点 IP 与网卡；空时按 §6.2 的 N-02 选取并要求管理员确认 |
| `spec.storage` | 管理员；主机被认领、预留或待回收期间不能改（准入） | 声明的数据目录、设备与卷组：本地卷、containerd 与 kubelet 数据目录、etcd 目录。§11.2 的清理语义按它区分保留与清除；路径规则见 §6.2 D-04 |
| `spec.nodeAttributes` | 管理员 | 这台主机特有的节点标签与污点（§11.4） |
| `spec.bootstrap` | 管理员 | 入网方式：`SSH` 或 `Script`，及 SSH 参数（§5.4） |
| `spec.preflight` | 管理员 | 授权主机 agent 执行的修复项；矩阵外系统的放行开关（§6.1） |
| `spec.disposition` | 管理员写 `Active`、`Cordoned`、`Quarantined`；`Retired` 只由 provider 在执行确认报废时写 | 处置状态（§5.2） |
| `spec.certificatesNotBefore` | 平台管理员 | 早于这个时间签发的主机证书一律不认（RFC 0002 §11.3 的吊销） |
| `spec.identity` | 只有 provider 控制器：入网获批时按 Enrollment 写一次，重新入网时清空重写 | 身份指纹：machine-id、product_uuid、节点网卡 MAC、SSH 主机密钥指纹。之后的上报与它不一致即隔离（§5.2） |
| `spec.claim` | 只有 provider 控制器 | 认领者：`HostMachine`、Machine 的 UID、所属集群的 ID 与 Cluster API Cluster 的 UID、节点池的种类、名字与 UID |
| `spec.reservation` | 只有 provider 控制器 | 预留给哪个节点池：集群 ID 与 UID、节点池的种类、名字与 UID；`since`（开始预留的时间）与 `releaseAfter`（到期时间，§4.4） |
| `spec.reclaim` | 只有 provider 控制器 | 待回收：原因（`ReservationExpired`、`PoolDeleted`、`Released`、`MachineForceRemoved`）、开始时间、适用的 `reclaimPolicy`；清理成功后清空 |
| `spec.lastCluster` | 只有 provider 控制器 | 最近一次服务过的集群的 ID 与 UID。认领时写入，重新入网时清空；跨集群复用的判定用它（§4.4） |
| `status` | 主机 agent 与 provider | 阶段、硬件与系统事实、预检结果、主机 agent 版本、证书到期时间、与 hub 的时钟偏差、conditions |

- `Host` 上没有恢复窗口字段。证书过期后受限续期的窗口，是平台管理员在 `matr-hosts` 里为这台主机创建的 `RecoveryWindow` 类 Enrollment（RFC 0002 §11.3）：它是单独的请求对象，用 GitOps 管理 `Host` 时不会被写回（RFC 0002 §8.1）。
- 表中的“集群 ID”是平台 Cluster 的 `spec.clusterID`（RFC 0002 §4.1），provider 从 Cluster API Cluster 上的 `cluster.matrspace.com/id` 标签读取（§4.6 第 1 步）；“UID”一律指 Cluster API Cluster 的 `metadata.uid`。接管可以沿用原来的集群 ID（RFC 0002 §4.1），所以凡判断“是不是同一个集群”的地方（认领、预留、跨集群复用）都比 UID，不比 ID；集群 ID 只用于审计、报告与前置条件里的展示与核对。

**阶段**。`status.phase` 只表示生命周期，可以由 spec 与主机 agent 的重新上报重建：

| 阶段 | 由什么推出 |
|---|---|
| `Enrolling` | 有 `Host`，还没有 `hostID` 或 `identity` |
| `Available` | 已入网，没有 `claim`、`reservation`、`reclaim` |
| `Provisioning` | 有 `claim`，`HostMachine` 还没有置 `provisioned` |
| `Provisioned` | 有 `claim`，`HostMachine` 已置 `provisioned` |
| `Releasing` | 有 `claim`，`HostMachine` 在删除中或已删除，旧 Machine 还没有完全消失（§11.1 第 6–8 步） |
| `Reserved` | 有 `reservation` |
| `PendingReclaim` | 有 `reclaim`，原因不是 `MachineForceRemoved`，按 `reclaimPolicy` 等待 |
| `PendingDecision` | 有 `reclaim`，原因是 `MachineForceRemoved`：Machine 在主机不可达时被移除，等人选择回收或报废（§14.2） |
| `Reclaiming` | `Reset(Reclaim)` 执行中 |
| `Retired` | `disposition=Retired` |

可达性不放进阶段，用 condition 表达。全部 condition：

| condition | 为假时的 reason | 来源 |
|---|---|---|
| `AgentConnected` | `LeaseExpired`（15 分钟没有续约，RFC 0002 §11.5）、`IdentityRevoked` | 主机的心跳 Lease |
| `IdentityVerified` | `FingerprintMismatch`：上报的指纹与 `spec.identity` 不一致，即“隔离候选”（§5.2） | 主机 agent 的上报 |
| `PreflightPassed` | `Rejected`（带检查编号） | 最近一次 `Preflight` |
| `ReuseAllowed` | `ReenrollRequired`：上次服务的集群与要认领的集群不同（§4.4） | `spec.lastCluster` 与池的策略 |
| `ClockInSync` | `SkewExceeded` | 与 hub 的偏差（§6.3） |

**转移表**：

| 起点 | 事件 | 守卫条件 | 终点 | 写入者 |
|---|---|---|---|---|
| `Enrolling` | Enrollment 获批 | 指纹不与其他 `Host` 冲突（§5.2） | `Available` | provider（写 `hostID`、`identity`） |
| `Available` | `HostMachine` 认领 | §4.4 认领规则 1–5 | `Provisioning` | provider（写 `claim`、`lastCluster`） |
| `Provisioning` | `Bootstrap` 成功 | — | `Provisioned` | provider（置 `HostMachine` 的 `provisioned`） |
| `Provisioning`、`Provisioned` | `HostMachine` 删除 | 主机可达 | `Releasing` | Cluster API 删除；provider 下发 `Reset(Reentry)` |
| `Releasing` | `Reset(Reentry)` 成功，旧 Machine 完全消失 | — | `Reserved` | provider（清 `claim`，写 `reservation`） |
| `Provisioned` | Machine 在主机不可达时被移除（§14.2） | 人确认报废；或池开启了自动修复 | `Retired`；或 `PendingDecision` | provider（清 `claim`，写 `disposition` 或 `reclaim`） |
| `Reserved` | 原节点池的新 Machine 认领 | 节点池 UID 相同 | `Provisioning` | provider |
| `Reserved` | 到期、原节点池删除后等满 30 分钟，或 `HostAction: ReleaseReservation` | §4.4 | `PendingReclaim` | provider（清 `reservation`，写 `reclaim`） |
| `PendingReclaim` | `reclaimPolicy=AutoWipe`，或 `HostAction: ConfirmReclaim` | 主机可达；§11.2 的路径校验通过 | `Reclaiming` | provider |
| `PendingDecision` | `HostAction: ConfirmReclaim` | 同上 | `Reclaiming` | provider |
| `Reclaiming` | `Reset(Reclaim)` 成功 | — | `Available` | provider（清 `reclaim`） |
| 没有 `claim` 的阶段 | `HostAction: ConfirmRetire` | — | `Retired` | provider（写 `disposition`；主机可达时下发 `Retire`） |
| `Retired` | 重新入网 | 管理员签发新的入网凭据 | `Enrolling` | provider（清空 `identity`、`lastCluster`，撤销控制面资格） |

**人的动作经 `HostAction`**（示例见附录 B.7）。控制器写的字段不让人直接改，人的意图写成单独的请求对象：

| 字段 | 内容 |
|---|---|
| `spec.hostRef` | 目标 `Host` 的名字与 UID |
| `spec.action` | `ReleaseReservation`、`ConfirmReclaim`、`ConfirmRetire`，以及只在恢复后可用的 `ReleaseClaim`（§17.5） |
| `spec.observedGeneration` | 发起者看到的 `Host` 的 `metadata.generation`；与执行时不同即拒绝，防止对着过期的页面确认 |
| `spec.epoch` | 发起时的 hub 纪元，结构为（`sequence`, `id`），取自 `HubEpoch/current`（RFC 0002 §12.1）；两个字段与执行时有一个不同即作废（§17.5） |
| `status` | `Executed` 或 `Rejected` 及原因、执行时间。执行后 7 天删除（初值） |

这样，重新认证清单、mcp 通道的“仅经审批”和审计都可以按“创建 `HostAction` 且 `action` 为某值”匹配（§24 第 8 条）。本文所有带纪元的人工决定（`HostAction`、`UpgradePlan` 的批准、`HostRemediation` 的决定、`EtcdRestore` 的批准）都用同一个（`sequence`, `id`）结构，判“相同”时两个字段都比（RFC 0002 §12.1）。

### 4.4 HostPool 与认领规则【建议】（Q3）

`HostPool` 的字段（示例见附录 B.2；决定 H-6：本节末尾新增“清理与回池的三条不变量”）：

| 字段 | 内容 | 默认 |
|---|---|---|
| `spec.allowedClusters` | 选择器，对 Cluster API Cluster 上 `access.lifecycle.matrspace.com/` 前缀的标签求值（§4.1），限定哪些集群能从本池认领。选择器里出现其他前缀的键，准入拒绝。不对 agent 上报的画像求值（总体设计 4.4） | 空，即不允许任何集群 |
| `spec.enrollment.approval` | 脚本入网的批准策略：`Manual` 或 `Automatic`（RFC 0002 §11.2）；SSH 入网按 RFC 0002 的规则核对主机密钥后自动批准 | `Manual` |
| `spec.reuseAcrossClusters` | 主机从集群 A 释放后被集群 B 认领时怎样处理：`Reenroll`（先重新入网）、`Direct`（直接认领） | `Reenroll` |
| `spec.reclaimPolicy` | 下线回池时怎样处理数据：`ConfirmWipe`（经人确认后清除再回池）、`AutoWipe`、`Retain`（不清除，停在待回收） | `ConfirmWipe` |
| `spec.remediation.auto` | 本池是否开启自动修复（§14.2） | `false` |
| `spec.remediation.maxConcurrent` | 本池同时进行的破坏性修复数 | 1 |
| `spec.bootstrap.allowCustomCommands` | 主机一侧是否接受引导数据里的用户命令与用户文件（§5.6） | `false` |
| `spec.network.vipRanges` | 本池主机所在二层上，允许用作控制面 VIP 的地址段（§9.1） | 空，即本池的集群不能用 kube-vip |
| `spec.network.bgp` | 允许的 BGP 对等体与可宣告的前缀（§9.2） | 空 |
| `spec.preflight.allowOutOfMatrix` | 矩阵外系统是否降为尽力支持（总体设计 7.2） | `false` |

**认领规则**。`HostMachine` 创建后，provider 按下面的顺序选主机，任何一步都在 `Host` 的 spec 上用乐观并发写 `claim`，冲突即重选：

1. 有预留给本节点池的主机：只能选它们。预留按节点池对象的 UID 匹配，同名重建的节点池或集群不继承预留。预留的主机还在清理时等待，不改选别的主机（不变量第 1 条：“池里有空闲主机时也如此”）。
2. 没有预留：从 `HostMachineTemplate` 指定的池里选 `disposition=Active`、阶段为 `Available`、`PreflightPassed` 为真、标签匹配模板选择器的主机。
3. 控制面 Machine（带 `cluster.x-k8s.io/control-plane` 标签）只能选控制面资格有效的主机（§5.3）。这一条写在认领逻辑里，不靠模板的选择器，模板写错也绕不过去。
4. 池的 `allowedClusters` 不包含本集群：不认领，`HostMachine` 报告原因。
5. 主机的 `lastCluster` 不是本集群（按 UID 比较），而池的 `reuseAcrossClusters` 为 `Reenroll`：不认领，主机的 `ReuseAllowed` 为假。

**跨集群复用**。主机在集群之间回收再认领，回收不重装系统、不换主机身份，只按白名单清理（§11.2）。而集群管理员绑定的是成员集群里的 cluster-admin（RFC 0001），可以起特权 Pod，在节点上取得 root；植入在白名单外的 systemd 单元或被替换的二进制，回收时不会被清掉。所以：

- 默认 `Reenroll`：主机要被另一个集群认领，先重新入网（新的身份密钥，清空 `identity` 与 `lastCluster`，撤销控制面资格，§5.3）。文档要求重新入网前重装操作系统；平台核实不了重装，重新入网的作用是让跨集群复用必须经过平台管理员的显式动作。
- `Direct`：平台管理员声明这个池里的全部集群属于同一个信任域，一个集群的集群管理员在节点上取得的 root 会随主机带到池内的下一个集群。选 `Direct` 时由平台管理员承担这一点，文档写明。
- 有控制面资格的主机跨集群时，不论池的策略，都撤销资格，重新入网后由管理员按 §5.3 重新授予：它在新集群里会拿到集群 CA 与 etcd CA 的私钥。
- 为什么按集群而不按企业空间划界：一个集群可以被授权给多个企业空间（总体设计 4.3），能在节点上取得 root 的是集群一级的角色，不是企业空间的成员。
- 回收对数据的处理（块级清除）见 §11.2；预检对持久化迹象的检查见 §6.2 S-06。

**预留**。Machine 被删除时（重入、缩容、修复都一样），provider 把主机预留给原节点池（KubeadmControlPlane 或 MachineDeployment，记 UID），并保留数据。例外：人确认报废的主机（§14.2）直接进入 `Retired`；主机不可达时被自动移除的 Machine（§14.2）让主机进入 `PendingDecision`。预留在下列情况解除：

- 被原节点池的新 Machine 认领（重入的正常路径）。
- provider 观察到原节点池的 Machine 数已满足期望副本数且没有进行中的 rollout，从那时起再过 30 分钟（初值），到期时间写进 `spec.reservation.releaseAfter`：主机转入待回收，按池的 `reclaimPolicy` 处理（缩容的路径）。
- 原节点池被删除（按 UID 判定）：同样再等 30 分钟（初值）才转入待回收，不立即回收。
- 管理员以 `HostAction: ReleaseReservation` 显式解除（例如 §11.3 第 7 条要换一台主机时）。

这样，无论删除的原因是什么，数据都先保留；只有“确实不再回到原节点池”时才走回收，而回收默认要人确认。

**清理与回池的三条不变量**（报告第 8.1 节对 RemoteMachine 的观察；§23 待评审第 1 条；决定 H-6）。写成反例式的不变量，§22.4 控制器层各有一个反例用例：

1. 主机只在主机 agent 回报 `Reset` 成功之后才离开 `Releasing` 或 `Reclaiming`。`Reset` 失败或报 `Interrupted` 时，主机停在原阶段并告警，不转为 `Reserved`，也不回到 `Available`（§4.3 转移表）；主机不可达时同样停在原阶段并告警，处置按 §14.2 由人决定，不回到可认领。
2. 同一次删除只执行一次清理：provider 按 `HostTask` 上已有操作的 `origin` 与 `status.completed` 判断这次删除的 `Reset` 是否已经下发或已完成，重启与重复调谐时不重写；同一操作被重放时，主机 agent 按（任务对象 UID, 纪元, 序号）只执行一次（§5.5、§11.1）。
3. 没有 `hostRef`、也没有任何 `Host.spec.claim` 指向它的 `HostMachine` 删除时不下发任何操作，终结器直接移除；有主机的 claim 指向它而 `hostRef` 还没写上（认领写到一半）时，先清除这条 claim 再移除终结器，这台主机没有执行过引导，不需要清理。

在 RemoteMachine 上，“清理不需要 SSH 凭据”与“清理成功才放回池”不改上游代码就不能同时满足；本 provider 由主机 agent 出站执行清理，两条同时成立。

### 4.5 HostCluster、HostMachine 与模板【建议】

**HostCluster** 汇集一个集群在生命周期上的设置（示例见附录 B.3）。字段按写入者分，由 hub 准入策略逐字段比较新旧对象实施：

| 字段 | 内容 | 谁能写 |
|---|---|---|
| `spec.controlPlaneEndpoint` | 主机与端口（§9.1）；创建后不可改 | 平台管理员 |
| `spec.endpointMode` | `ExternalLB`、`KubeVIPARP`、`KubeVIPBGP`，及 kube-vip 的参数与 BGP 对等配置（§9.2） | 平台管理员 |
| `spec.time` | 时间源：`Site`（站点 NTP，列出地址）、`Hub`、`None`（§6.3） | 平台管理员 |
| `spec.dns` | 集群内 DNS 的上游与静态解析条目（§6.4） | 平台管理员 |
| `spec.nodeConfig` | 控制面节点上的平台配置文件：审计策略档位、直连认证配置开关（§15.3）；节点的镜像源配置由 provider 生成，不由用户填写 | 平台管理员。被审计的一方不能调低审计 |
| `spec.nodePools[]` | 按节点池名（`control-plane` 或 MachineDeployment 名）的策略：排空告警时限、门禁里要求的存储驱动检查、是否禁止回落（§11.3、§12.5） | 平台管理员；该集群的集群管理员可改排空告警时限与门禁项，不能改“禁止回落” |

`HostCluster` 的 spec 中可改的部分，改动不触发 Machine 的 rollout；需要落到主机上的改动由 provider 下发 `HostTask`（§15.3）。

**HostMachineTemplate** 的 `spec.template.spec` 只有主机选择条件：池名与标签选择器。不带任何按主机的数据，所以同一个模板可以给整个节点池用。

**模板不可变**。上游文档写明基础设施机器模板应当不可变；MachineDeployment 引用的引导模板被原地修改时，不触发已有 Machine 的 rollout，只影响之后新建的 Machine（附录 A 第 19 条）。在重入模型下，原地改模板的后果是：改动会在下一次升级时随逐台重入落到各节点上，没有经过审阅。所以 hub 准入策略使 `HostMachineTemplate.spec` 与 `KubeadmConfigTemplate.spec` 不可变；改动走“新建模板 + 改引用”，改引用会触发节点池的 rollout，只有平台管理员能做（§24 第 7 条）。用 ClusterClass 时，拓扑控制器对模板的写入与这条准入是否冲突，随 §18 的判定一并核对。

**HostMachine** 的 spec 是模板内容加两个 provider 写的字段：`providerID` 与 `hostRef`（认领结果）。status 有 `initialization.provisioned`、`addresses` 与 conditions（`HostClaimed`、`BootstrapSucceeded`、`EndpointReachable` 等）。

### 4.6 集群的创建与删除【建议】（Q34、Q44、Q45）

**创建**（总体设计 4.4 的“集群清单”表细化；决定 H-2：第 1 步之前，命名空间 `matr-capi-<集群名>` 由平台管理员用本地 `matrctl` 创建，§24 第 15 条，其余按原文采纳）：

1. 平台管理员先用本地 `matrctl` 与 hub 的管理员 kubeconfig 创建命名空间 `matr-capi-<集群名>`（§4.1；§24 第 15 条，决定 H-2）：`matrctl` 创建前先查同名的平台 Cluster 与残留物（即下面第一点的两种冲突），有则停；控制台向导提交时命名空间不存在，就给出这条命令。然后用户创建 Cluster API 的 Cluster（及 `HostCluster`、KubeadmControlPlane、MachineDeployment、模板），放在 `matr-capi-<集群名>`，Cluster API Cluster 的名字等于 `<集群名>`（hub 的原生准入策略检查，§4.1）。平台的集群控制器随后登记它：
   - 同名的平台 Cluster 已经存在（且不引用这个 Cluster API Cluster 的 UID），或 RFC 0001 §10.2 所说同名的残留物还没有清完时，**集群控制器拒绝注册**：不创建平台 Cluster，不做接管，在 Cluster API Cluster 上写注解 `cluster.matrspace.com/registration-conflict`（值为原因）并发事件告警。执行者是控制器而不是准入：这两条要看别的对象，内核只用原生准入策略，看不到别的对象（RFC 0001 §10.5）。不另设系统扩展的验证 webhook：它要读平台 Cluster，需要内核组的读权限例外，webhook 不可用时仍要靠控制器兜底。
   - 否则创建同名的平台 Cluster，引用前者，分配不可变 ID（RFC 0002 §4.1），并把集群 ID 写进 Cluster API Cluster 的标签 `cluster.matrspace.com/id`（这个前缀只由控制器写，RFC 0002 §6.6）。
   - provider 只认这个标签：`HostCluster` 的创建前检查（§9.1）要求 Cluster API Cluster 带 `cluster.matrspace.com/id` 且不带冲突注解；不满足时不置 `provisioned`，`HostCluster` 的 `Registered` 为假并写明原因，不认领任何主机。所以未注册的 Cluster API Cluster 不会装机，冲突只表现为“创建成功、随后看到冲突条件”，与 RFC 0001 §10.5 第 1 条的情形相同；控制台在提交前先查一次同名对象，减少这种情况。
2. `HostCluster` 的创建前检查（§9.1）通过后置 `provisioned`；Cluster API 开始创建控制面 Machine。
3. 首台控制面起来后，provider 从 hub 探测端点（§9.1）；通过后才让其余 `HostMachine` 认领主机。
4. provider 经连接 (1) 安装 CNI 与控制面 VIP（若由 provider 提供，§9.2），就绪后在 `HostCluster` 上置 `CNIReady`。平台的集群控制器据此经连接 (1) 安装 `matr-agent`（镜像已由主机 agent 落盘导入，总体设计 4.10），agent 用一次性 join token 注册（RFC 0002 §4.2）。
5. 其余集群模板组件经 agent 拉取（阶段一是固定的内置 Bundle，总体设计 3.2）。

**删除**。入口只有一个：删除 Cluster API 的 Cluster。

| 步骤 | 谁做 | 做什么 |
|---|---|---|
| 1 | hub 准入 | 删除 Cluster API 的 Cluster 属于 RFC 0001 §6.10 的重新认证清单；mcp 通道只能经审批（RFC 0001 §12.3）。直接删除自建集群的平台 Cluster 被拒绝，提示先删 Cluster API 的 Cluster：原生准入只看本对象，所以写成“`spec.type: SelfBuilt` 的平台 Cluster 只允许平台的集群控制器删除”，不去读 Cluster API Cluster 是否在删除中 |
| 2 | 平台的集群控制器 | 按 RFC 0002 §8.3 删除平台 Cluster：停止下发、关闭隧道、删除 `matr-cluster-<集群名>`，不等 agent 清理。provider 只读 Cluster API 对象，不受影响 |
| 3 | Cluster API | 删除 MachineDeployment、KubeadmControlPlane、Machine。整个集群删除时 Cluster API 不排空节点（附录 A 第 6 条）。每个 `HostMachine` 的删除让主机进入预留；原节点池随即被删（按 UID 判定），主机按 §4.4 再等 30 分钟（初值）才转入待回收，按池的 `reclaimPolicy` 处理；默认保留数据、等人确认 |
| 4 | Cluster API | `HostCluster` 删除；provider 收回 kube-vip 等由它提供的入口配置 |
| 5 | 平台的集群控制器 | Cluster API 的 Cluster 不存在后，删除 `matr-capi-<集群名>` |
| 6 | 备份控制器 | 该集群的 etcd 快照不随集群删除，按保留策略再保留 30 天（初值），之后删除；期间可以手工导出 |

**不提供“解除生命周期管理、转为纳管”**（回答 RFC 0002 §8.3）。要在 hub 上删掉 Cluster API 对象而保留集群，需要绕开 Cluster API 的删除流程（例如手工去掉终结器），后果没有上游保证；1.0 不做。需要时用户把集群作为纳管集群重新登记。

---

## 5. 主机身份与入网

### 5.1 与 RFC 0002 的分工【细化】（Q43）

按总体设计 4.5 表后的划分，已对齐 RFC 0002 §11.1：

| 方面 | 本文 | RFC 0002 |
|---|---|---|
| 主机对象、主机池、控制面资格 | §4.3、§4.4、§5.3 | 批准入网时分配主机 ID（§11.2） |
| 入网凭据 | 入网凭据绑定到哪个 `HostPool`；池的批准策略字段；入网获批后 provider 写入 `spec.identity` | 格式、签发、校验与入网流程（§11.2） |
| 入网后的证书与轮换 | `Host` 上的 `certificatesNotBefore` | 主机中间 CA、有效期、轮换、过期后的恢复；恢复窗口是 `matr-hosts` 里的 `RecoveryWindow` 类 Enrollment（§11.3） |
| 取数范围 | 定义“属于本主机”：`HostTask` 与 `Host` 同名、`spec.hostID` 等于证书里的主机 ID；引导数据只在 §5.6 的条件下属于本主机；按这些条件创建与删除授权 | 按主机的 hub ServiceAccount 与 RBAC 的鉴权规则；引导数据授权的标签、到期与独立回收；拉取协议（§11.4、§11.5） |
| 操作的类型清单、SSH 引导、主机本地审计 | §5.4、§5.5、§5.8 | 执行语义的公共部分：操作以（任务对象 UID, hub 纪元, 序号）标识、一次一个操作、纪元变化后的限制与放行后的基线（§11.5、§12.3） |

**RFC 0002 §11.1 的四条契约，本文确认**：

1. 每台主机一个与 `Host` 同名的 `HostTask`，放在 `matr-hosts`，里面放当前这一个操作；主机 agent 只读这一个对象。操作以（任务对象 UID, hub 纪元, 序号）标识，spec 里带（纪元, 序号）（§5.5）。
2. `Host` 上有两个字段供 RFC 0002 使用：`spec.hostID` 与 `spec.certificatesNotBefore`（§4.3）。恢复窗口不放在 `Host` 上，而是 `matr-hosts` 里一个主体为该主机的 `RecoveryWindow` 类 Enrollment（RFC 0002 §11.3）。
3. provider 遵守 Cluster API 的暂停（§4.2）；hub 纪元变化后、主机被放行之前，provider 只向它写只读的 `Preflight` 与 `CollectDiagnostics`。这比 RFC 0002 要求的“不下发销毁性的主机操作”更严（§17.5）。
4. 按认领授予引导数据的 Role 与 RoleBinding 带标签 `cluster.matrspace.com/bootstrap-grant` 与到期时刻的注解（创建时刻加 1 小时）；恢复围栏删除全部这类 Role 与 RoleBinding，放行后由 provider 重建（RFC 0002 §11.4、§12.1；本文 §17.5）。

**取数鉴权采用 RFC 0002 §11.4 的模型**：主机 agent 的 hub 身份是 `matr-hosts` 里的 ServiceAccount `host-<主机 ID>`，能读写什么全部由 hub 的 RBAC 决定。引导数据按认领单独授权：provider 在 §5.6 的取用条件全部满足时，在 `matr-capi-<集群名>` 里创建一对 Role 与 RoleBinding（`resourceNames` 只列这台 Machine 的引导数据 Secret，主体是这台主机的身份）；`provisioned` 置真、认领解除或 1 小时（初值）后两者一并删除（决定 H-4）。这类 Role 与 RoleBinding 带 `cluster.matrspace.com/bootstrap-grant` 标签与到期时刻的注解，过期的由注册控制器独立回收，不依赖 provider：provider 停摆时授权照样到期（RFC 0002 §11.4）。hub 纪元未对该集群放行时，网关在 `/host/v1/hub/` 上拒绝对 Secret 的 get，不论 RBAC 是否允许（同上）。

- 本稿初稿曾建议“由 hub 侧主机端点代主机 agent 读取，按主机 ID 过滤”。那样端点的身份要常驻持有全部 `matr-capi-*` 命名空间里 Secret 的读权限，网关失守或过滤代码有一处缺陷，全部自建集群的控制面 CA 私钥就会泄露。这一建议已删去。
- 网关身份在 `matr-capi-*` 里没有 Secret 的 get、list、watch（RFC 0001 §4.1）。网关能为主机身份换取令牌（RFC 0002 §5.3），所以网关失守时额外暴露的，只是当前处于授权窗口内的那几份引导数据（§5.9）。
- 按防提权规则，provider 要创建这个 Role，自己就要持有这些命名空间里 Secret 的 get（RFC 0002 附录 A 第 8 条）。

### 5.2 主机的身份与处置状态【建议】（Q3）

- **身份指纹**。入网获批时，provider 按 Enrollment 里上报的事实，把 machine-id、product_uuid、节点网卡 MAC 与 SSH 主机密钥指纹写进 `spec.identity`，只写一次。之后主机 agent 每次重连都上报这几项；任何一项与 spec 不一致，`IdentityVerified` 置假（隔离候选），provider 不再派发任务、撤销控制面资格（§5.3）、告警，等管理员处理。这一字段只用于变化检测，本身不授予能力；控制面资格要由管理员对照它另行授予。总体设计 4.5“主机自报的信息只进 status”针对的是授权判断，这一例外的边界写在 §25 第 16 条。
- **处置状态** `spec.disposition`：

| 取值 | 含义 | 怎样进入 | 怎样离开 |
|---|---|---|---|
| `Active` | 正常 | 入网完成 | — |
| `Cordoned` | 不接受新认领，现有认领照常 | 管理员 | 管理员改回 `Active` |
| `Quarantined` | 不派发任何任务（只读的预检除外），不可认领 | 管理员，通常在身份指纹不一致之后 | 管理员确认后改回 `Active`，或重新入网 |
| `Retired` | 报废，即身份退役。不可认领；不清除数据 | provider 执行确认报废（`HostAction: ConfirmRetire`，或 `HostRemediation` 的 `Retire` 决定）时写入，管理员不能直接写 | 只能重新入网（重新签发入网凭据，清空 `spec.identity`） |

- **报废与数据清除分开**。报废只做身份退役：主机 agent 在线时执行 `Retire`（卸载主机 agent、销毁身份私钥），hub 上的主机身份随之删除（RFC 0002 §11.3）。报废不清除数据；要在报废前清除，先走回收（`HostAction: ConfirmReclaim`）再报废。
- **待决定或已报废的主机重新上线**。`PendingDecision` 的主机重新连上 hub 时，provider 下发 `Reset(Reentry)`：它的 Machine 已被移除、替代的节点可能已经加入，kubelet 若照常启动，会用仍然有效的证书重新登记 Node（推断）。`Reset(Reentry)` 不清除数据，之后主机仍停在 `PendingDecision`，等人选择。`Retired` 的主机在 hub 上已经没有身份。hub 拒绝主机 agent 的连接时，按 RFC 0002 §5.2 的拒绝原因表答复（agent 与主机 agent 共用：一律 HTTP 403，响应体为 `{"reason": "<原因>"}`），主机 agent 按原因分别处理；三种情况与 `PendingDecision` 一样，都不自动执行 `Reset(Reclaim)`：
  - `IdentityRemoved`：hub 上没有这个身份，且不满足 RFC 0002 §12.5 建 `Adoption` 记录的条件，例如主机已报废或 `Host` 已删除，即 RFC 0002 §12.5 所说的“已吊销”。停止并禁用 kubelet 与 containerd，不删数据，在本地审计里记录。
  - `CertificateRevoked`：身份还在，但证书的生效时间早于 `Host.spec.certificatesNotBefore`。不动 kubelet 与 containerd，在本地状态里报告，等待恢复（RFC 0002 §11.3）或重新入网。
  - `IdentityUnknown`：hub 不认识证书里的主机 ID，且满足 RFC 0002 §12.5 建 `Adoption` 记录的条件（例如 hub 从较旧的备份集恢复，§17.5 差异报告的“快照之后入网的主机”一行）。保持现状，按 RFC 0002 §12.5 退避重试。
- **克隆主机**。同一个 product_uuid 或 machine-id 已被另一台 `Host` 使用时，入网失败（§6.2 的 I-01、I-02）；指纹与一台 `Retired` 主机相同时也拒绝，等管理员确认是同一台机器重新入网。

### 5.3 控制面资格【建议】（Q4）

- `spec.roles.controlPlane` 有两个字段：`enabled` 与 `identityDigest`。`identityDigest` 是 `spec.identity` 的摘要，由平台管理员核对入网后的指纹（与带外记录的机器信息比对）后写入。准入规则：`spec.identity` 为空时拒绝设置 `enabled`；`identityDigest` 与当前 `spec.identity` 的摘要不同时，资格无效。只有平台管理员能改这两个字段，主机 agent 与集群管理员都不能。
- 下列情况由 provider 撤销资格（清除 `enabled`）并告警：身份指纹不一致；重新入网，包括主机被另一个集群认领前的重新入网（§4.4）。
- 这样资格绑定的是真正完成入网的那台机器，不是管理员事先写在 `Host` 上的期望：管理员在入网前就想好给资格、入网凭据又被别人先用掉，资格也不会被继承。
- 认领规则第 3 条（§4.4）保证只有资格有效的主机会被控制面 Machine 认领。
- 控制面的引导数据含集群 CA 与 etcd CA 的私钥（总体设计 4.6），只有同时满足下面三条才授权给主机 agent：资格有效；`spec.claim` 指向这台控制面 Machine；当前操作是这台 Machine 的 `Bootstrap`（§5.6）。
- 主机被控制面 Machine 认领期间，准入拒绝管理员撤销资格；要撤销，先让这台 Machine 下线。身份指纹不一致时 provider 照样撤销，这台 Machine 交人处理。
- 控制面主机建议用 SSH 入网（主机密钥指纹事先核对，RFC 0002 §11.2 据此自动批准），或在 `Manual` 的池里脚本入网。`Automatic` 的池里入网的主机，授予资格前必须核对 `identityDigest`；界面在授予时并列显示指纹与入网的来源地址。

### 5.4 入网：SSH 引导与脚本【建议】（Q5）

**SSH 引导**（`spec.bootstrap.method: SSH`）：

| 步骤 | 做什么 |
|---|---|
| 1 | 平台管理员创建 `Host`，填 SSH 地址、端口、用户、**主机密钥指纹（必填）**，并在 `matr-host-bootstrap` 里放凭据 Secret（私钥，或密码；需要 sudo 时另含 sudo 密码）。凭据 Secret 带标签声明它是否“平台入网专用”（例如为这批主机临时放进 `authorized_keys` 的一把公钥）。这个命名空间只有平台管理员能写，只有 provider 的 SSH 引导组件能读、能删（§4.1）。hub 的核心资源不经 `/apis` 暴露（RFC 0001 §4.1），网关在这里也没有任何权限，所以凭据由平台管理员用 hub 的管理员 kubeconfig 写入（`matrctl host ssh-credential` 封装这一步），控制台不经网关代写 |
| 2 | provider 连接主机，按 spec 里的指纹校验主机密钥，不一致即停。不提供默认的“首次连接即信任”；管理员可以设 `acceptOnFirstUse: true`，此时 provider 只读出指纹写进 status，停在等待，管理员核对后把它写进 spec 才继续 |
| 3 | 上传离线包里的主机 agent 安装器（按 hub 导入时已验签的版本清单里的 digest 校验，§7.3），以只读方式运行预检，结果写回 `Host` |
| 4 | 预检没有“拒绝”项时安装主机 agent，并交给它向注册控制器申请的一次性入网凭据（RFC 0002 §11.2：SSH 入网 15 分钟有效，hub 上不留明文），以及入口信任锚的公钥指纹；入口信任锚不是平台根 CA 时另给平台根 CA 的公钥指纹（RFC 0002 §4.3）。指纹取自当前的信任包 |
| 5 | 主机 agent 出站连上 hub、入网获批后，provider 删除凭据 Secret，在 status 记录删除时间；凭据是“平台入网专用”的公钥时，安装器同时把它从 `authorized_keys` 删掉（这类凭据的 `removeAuthorizedKey` 默认 `true`） |

**“撤销”的含义**。总体设计 4.5 要求入网成功后 SSH 凭据默认自动撤销。平台能做到的分两种：

| 凭据 | 平台做什么 | 结果 |
|---|---|---|
| 平台入网专用的公钥 | 删除 hub 上的 Secret，并从主机的 `authorized_keys` 删掉公钥 | 凭据失效 |
| 密码，或不是专用的密钥 | 删除 hub 上的 Secret；凭据本身平台撤销不了 | status 标“需人工轮换”并告警，直到管理员确认已轮换 |

- 删除后的 Secret 仍留在 hub 的 etcd 快照与备份集里，直到滚出保留期（总体设计 4.6），所以“撤销”不等于 hub 上不再有它的副本（§25 第 31 条）。
- 同一个凭据 Secret 被多个 `Host` 引用时，在这些 `Host` 的 status 告警：一台入网后删除 Secret，其余的就失去凭据，共用也扩大了泄露面。
- 入网超时：SSH 入网令牌只有 15 分钟（RFC 0002 §11.2）。一张令牌过期而主机仍未入网时，provider 向注册控制器重新申请一张，经 SSH 交给主机，同一时刻至多一张有效；从第一张算起累计 2 小时（初值）仍未入网，provider 删除凭据 Secret 并报告失败。
- 支持包不采集 `matr-host-bootstrap`（总体设计 10.3；RFC 0002 §14 不采集任何 Secret）。
- SSH 只用于这一次。之后的预检、装机、升级、清理全部经主机 agent（总体设计 4.5）。
- 上面第 2 步的主机密钥校验只能在自研的 provider 里实现：k0smotron v2.3.1 的 RemoteMachine 不校验主机密钥，API 里也没有这个字段（验证 1，报告第 8.1 节；§23 待评审第 2 条，决定 H-6）。

**脚本入网**（`Script`）：

- `matrctl host enroll-command --pool <池> [--hostname <名>]` 生成一行命令，含一次性入网凭据、hub 入口地址与入口信任锚的公钥（SubjectPublicKeyInfo）指纹；入口信任锚不是平台根 CA 时（用户自带入口证书），另含平台根 CA 的公钥指纹（RFC 0002 §4.3、§11.2）。另含两个 digest：hub 导入离线包时已验签的版本清单的 digest，以及其中主机 agent 安装器的 digest。命令先用系统自带的校验工具核对安装器的 digest，一致才执行；安装器再核对离线包里的版本清单与命令给出的 digest 相同，并用内置的项目根公钥验签（总体设计 4.10），然后预检、安装、入网。这样校验所用的锚点不取自被校验的包：digest 来自 hub，hub 导入时用 `matrctl` 内置的根公钥验过。
- 文档要求用户按命令里给出的 digest 核对安装器，或在已经可信的 `matrctl` 里执行同样的步骤。
- 入网请求在 hub 上形成 `Enrollment`，按池的 `spec.enrollment.approval` 批准，默认 `Manual`。批准时注册控制器分配主机 ID，provider 据 Enrollment 创建 `Host`（RFC 0002 §11.2）。
- 脚本入网在阶段一的裁剪顺序里排第 2（总体设计 11.6），被裁时只保留 SSH。

### 5.5 主机 agent 可执行的操作【建议】（Q6、Q43）

**任务对象**（RFC 0002 §11.1 契约 1 与 §11.5，示例见附录 B.4）。每台主机一个 `HostTask`，名字与 `Host` 相同，放在 `matr-hosts`；spec 里一次只放一个操作：

| 字段 | 内容 |
|---|---|
| `spec.hostID` | 必须等于 `Host.spec.hostID` |
| `spec.epoch` | 写这个操作时的 hub 纪元，结构为（`sequence`, `id`），取自 `HubEpoch/current`（RFC 0002 §12.1） |
| `spec.sequence` | 同一纪元内单调递增的序号，provider 每写一个新操作加一，且必须大于 status 里报告的已完成序号（RFC 0002 §11.5） |
| `spec.operation` | 类型化的联合体：`type` 加该类型的参数，只有一个成员 |
| `spec.preconditions` | 与集群绑定的操作必填：集群 ID、Machine UID、节点名（下文） |
| `spec.origin` | 发起者：`UpgradePlan`、`HostRemediation`、`EtcdRestore`、`NodeMaintenance`、`HostAction` 等对象的种类、名字与 UID |
| `spec.deadline` | 截止时间（hub 时间） |
| `status` | 主机 agent 写：`completed`，即已完成的（任务对象 UID, 纪元, 序号）；当前操作的阶段、步骤、至多 10 条有界的消息、已核对的制品 digest（RFC 0002 §11.5）；结果摘要不超过 4 KiB |

- `HostTask` 的 spec 只能由 provider 的控制器写（hub 准入策略），用户与 mcp 通道都不能写；人经由更上层的对象（`UpgradePlan`、`HostRemediation` 的决定、`NodeMaintenance`、`EtcdRestore`、`HostAction`）表达意图。
- 同一时刻每台主机至多一个操作在执行；provider 在上一个操作结束后才写下一个（RFC 0002 §11.5）。任务历史只留在主机本地审计里，经支持包取用。对象数因此每台主机一个，计入总体设计 4.6 的对象数预算。
- 不并行（§24 第 12 条，决定 H-2）：长时间的 `StageArtifacts` 期间不并行做 `Preflight`。日后要并行，与 B 线一起改 RFC 0002 §11.5 的契约，不两边各写一套。

**类型清单**。没有“执行命令”或“执行脚本”的类型；参数是带 schema 的结构，主机 agent 拒绝不认识的类型与字段。“与集群绑定”指操作针对主机当前所属的集群，必须带前置条件；“中断后的处理”指操作开始后主机 agent 或主机崩溃，重启后怎样做。

| 类型 | 做什么 | 破坏性 | 与集群绑定 | 中断后的处理 | 典型发起者 |
|---|---|---|---|---|---|
| `Preflight` | 按档位（装机、升级、GPU）运行预检，只读；可带 `peerProbe` 参数做节点间连通探测（§6.2 N-07） | 否 | 否 | 从头重跑 | 入网、认领前、`UpgradePlan` |
| `Remediate` | 执行一项已授权的预检修复（关 swap、加载内核模块、写 sysctl、安装离线软件源里的包、配置时间同步、放行防火墙端口） | 低 | 否 | 从头重跑（每项修复幂等） | 预检之后，限 `spec.preflight.allowedFixes` 列出的项 |
| `StageArtifacts` | 按版本清单与制品名取主机二进制与系统镜像，校验后落盘并导入 containerd（§7） | 否 | 否 | 从头重跑 | 装机、升级的排空之前 |
| `Bootstrap` | 经引导适配器执行绑定到本主机 Machine 的引导数据，参数另带该 Machine 的 `spec.version`（§5.6，决定 H-6） | 中 | 是 | 报 `Interrupted`，不续做；之后按节点故障处置：MachineHealthCheck 在 `nodeStartupTimeoutSeconds` 后判它不健康，由人选择同机重入（§14） | `HostMachine` 认领之后 |
| `ApplyNodeConfig` | 写入平台管理的节点配置：镜像源与 CA、只读凭据、审计策略、直连认证配置、kube-vip 清单、节点本地代理（§9.5 已定为不提供，这一项不写） | 低 | 是 | 从头重跑（写入幂等） | 装机、配置变更（§15.3） |
| `Reset` | `kubeadm reset` 加白名单清理，参数为语义：`Reentry` 或 `Reclaim`（§11.2） | 高 | 是 | `Reentry`：重新核对前置条件与纪元后续做（幂等）；`Reclaim`：报 `Interrupted`，停下等人 | Machine 删除、回收 |
| `RestartService` | 重启 kubelet 或 containerd | 低 | 是 | 重新核对后续做 | 节点故障处置（§14.2） |
| `RenewCertificates` | `kubeadm certs renew` 并逐个重启静态 Pod | 中 | 是 | 报 `Interrupted`，等人 | 证书轮换（§15.1） |
| `KubeadmUpgrade` | `kubeadm upgrade apply` 或 `upgrade node`，再换 kubelet 并重启 | 高 | 是 | 报 `Interrupted`，`UpgradePlan` 置 `Halted`，列出本机现状（各组件版本、静态 Pod 清单、etcd 成员状态） | 单控制面就地升级（§12.4）、原地更新扩展（§12.5） |
| `EtcdSnapshot` | 对本机 etcd 成员做快照，加密、签名后上传（§13） | 否 | 是 | 从头重跑（新的一份） | 定时、升级前 |
| `EtcdRestore` | 两个阶段：`Prepare` 生成一次性密钥对并上报公钥；`Restore` 停本机的 apiserver 与 etcd，从快照恢复数据目录，再启动（§13.3） | 高 | 是 | `Prepare` 从头重跑；`Restore` 报 `Interrupted`，停下等人 | `EtcdRestore` 对象，经人批准 |
| `CollectDiagnostics` | 采集本机的诊断信息给支持包（总体设计 10.3），不含 §5.4 的凭据与主机上的私钥 | 否 | 否 | 从头重跑 | `SupportBundle` |
| `UpgradeHostAgent` | 按版本清单与制品名取新版本的主机 agent，校验后替换并重启；新版本 5 分钟内（初值）没有重新连上就回退到旧二进制（§7.3） | 低 | 否 | 按本机记录的上一个版本回退 | 平台升级 |
| `Retire` | 身份退役：卸载主机 agent 并销毁本机的身份私钥；不清除数据（§5.2） | 高 | 否 | 重新核对后续做 | 确认报废 |

**执行规则**：

- **操作的标识与只执行一次**（RFC 0002 §11.5）。主机 agent 在状态文件里记下已完成的（任务对象 UID, 纪元, 序号）（§5.8），并写进 `status.completed`。只执行同时满足下列条件的操作：任务对象的 UID 与本地记录相同；`spec.epoch` 的两个字段都与本地记录的纪元相同；序号大于本地记录的已完成序号。入网获批后第一次读到任务对象时，以（它的 UID, 当前纪元, 0）为基线。
  - 纪元不同：不执行，上报 `EpochChanged`，按下面“恢复纪元”一条办。
  - 任务对象 UID 不同：不执行，上报并告警。任务对象只由 provider 写，UID 变化意味着它被删后重建（例如恢复后重建的主机对象，§17.5）；新的 UID 只在放行时随基线一起接受，或经重新入网。
  - 纪元与 UID 相同、序号不大于本地记录：不执行，上报 `SequenceRegressed`。
- **开始与中断**。开始一个操作前，主机 agent 先在状态文件里写一条“进行中”记录（任务对象 UID、纪元、序号、类型、前置条件）；重启后发现有进行中的记录，按上表“中断后的处理”办。
- **前置条件**。与集群绑定的操作带“集群 ID + Machine UID + 节点名”，主机 agent 用状态文件里的当前绑定核对，不一致即拒绝并回报 `Stale`。这一条是 §17.5 的主机一侧防线。
- **绑定的状态机**。只有 `Bootstrap` 成功才建立绑定，前提是主机当前没有绑定；只有 `Reset` 成功才解除绑定。其余操作都不改变绑定。
- **截止时间**。按 hub 时间判断：主机 agent 用“本机时间 + 经认证通道测得的与 hub 的偏差”（RFC 0002 §11.5 的时钟测量）换算，过期未开始的不再执行；provider 也把过期未开始的操作从 `HostTask` 上撤下。
- **恢复纪元**。主机 agent 把最后见到的 hub 纪元（`sequence`, `id`）记在状态文件里，两个字段有一个不同即视为纪元变化（RFC 0002 §12.1）。纪元变化后、本主机被放行之前，只执行只读的 `Preflight` 与 `CollectDiagnostics`；其余操作，包括不与集群绑定的 `Retire`、`Remediate`、`StageArtifacts` 与 `UpgradeHostAgent`，一律等放行。`Retire` 会销毁身份私钥，`Remediate` 会改主机配置，恢复出的 hub 可能已不知道主机的实际情况，所以也不例外。放行经 `/host/v1/info` 送到主机 agent；没被任何集群认领的主机由平台管理员按主机池放行（RFC 0002 §11.5、§12.6；§24 第 14 条）。
- **放行后的基线**。放行时，主机 agent 把本地记录重置为（当前任务对象 UID, 新纪元, 0），之后按新纪元的序号执行。恢复后 provider 写出的序号会回到快照时的值，按新纪元重置基线，这些序号才不会被一直拒绝（RFC 0002 §11.5）。
- **本地记录丢失**。按 §5.8：状态文件缺失或损坏时只接受 `Preflight` 与 `CollectDiagnostics`。这比 RFC 0002 §11.5 的“只执行 status 里没有完成记录的操作”更严：没有本地绑定，前置条件无从核对。
- **制品的来源**。`StageArtifacts` 与 `UpgradeHostAgent` 的参数只写版本清单（按 digest）与制品名；制品的 digest 由主机 agent 从已验签的清单里解析，不接受操作里直接给出的制品 digest（§7.3）。
- **`Stale` 与失败**。provider 收到 `Stale` 后不自动重试：置 condition、告警，把发起它的 `UpgradePlan` 置 `Halted`，或把 `HostRemediation` 交人处理。`Failed` 与 `Interrupted` 同样不自动重试，表中写明可以续做的除外。

### 5.6 引导数据的执行【建议】

总体设计 4.5 规定“引导阶段只执行绑定到本主机 Machine 的那份引导数据”。（决定 H-6：`Bootstrap` 操作另带 Machine 的 `spec.version`，见“取用条件”。）

**分层**。`Bootstrap` 操作与 provider 的控制器不认识任何引导格式：provider 只核对取用条件、按认领授权；主机 agent 按引导数据 Secret 的 `format` 把内容交给本机的引导适配器。“CABPK 适配器”（`cloud-config`）是第一个、也是 1.0 唯一的实现，本节的解析契约、kubeadm 配置的约束、确定性补全与对应的 hub 准入策略都归它。这样 provider 本身与引导方式无关（总体设计 4.5），日后接别的 bootstrap provider 只增加适配器（§25 第 14 条）。

**取用条件**：`Bootstrap` 操作前置条件里的 Machine 等于 `Host.spec.claim` 里的 Machine；该 Machine 的 `HostMachine` 还没有置 `provisioned`；控制面 Machine 另需 §5.3 的三条。条件满足时 provider 按 §5.1 创建只列这一份 Secret 的 Role 与 RoleBinding，主机 agent 按 `Bootstrap` 操作里给出的名字（即该 Machine 的 `spec.bootstrap.dataSecretName`）直接 get 这份 Secret（RFC 0002 §11.5）。provider 不复制引导数据。`Bootstrap` 操作另带该 Machine 的 `spec.version`：join 的引导数据里没有 Kubernetes 版本，主机 agent 按它选用已落盘的主机二进制，不从引导数据里推断（验证 1，报告第 8.1 节、第 11.7 节第 6 条；§23 待评审第 3 条，决定 H-6）。`provisioned` 置真之后 Role 与 RoleBinding 一并删除，同一份引导数据不再能取到（§5.1，决定 H-4）。

**CABPK 输出的形状**（v1.14.4 源码，附录 A 第 16 条）。主机拿到的不是 KubeadmConfigSpec 的各个字段，而是 CABPK 渲染好的一份 cloud-config：kubeadm 配置、证书与用户的 `files` 都在 `write_files` 里；用户的前后命令与 kubeadm 命令在同一个 `runcmd` 里；`bootCommands` 渲染为 `bootcmd`；`ntp`、`users`、`diskSetup`、`mounts` 是另外的顶层键。所以“段落”在主机一侧只能按下面的解析契约重建。验证 1 核对了 v1.14.4 的实际输出：控制面与工作节点的顶层键都是 `write_files`、`bootcmd`、`runcmd`、`ntp`、`users`、`disk_setup`、`fs_setup`、`mounts`，与附录 A 第 16 条一致；RemoteMachine 只解析 `write_files` 与 `runcmd`，其余六个静默丢弃，不报错。所以解析契约第 2 条对这六个键取“出现即拒绝”（`bootcmd` 只在池开启 `allowCustomCommands` 时接受），不静默忽略（报告第 5.2、8.1 节；§23 待评审第 3 条，决定 H-6）。

**解析契约**（CABPK 适配器）：

1. `format` 只接受 `cloud-config`；`ignition` 拒绝。
2. 顶层键只接受 `write_files` 与 `runcmd`；`bootcmd` 只在池开启 `allowCustomCommands` 时接受。出现别的键（`ntp`、`users`、`disk_setup`、`fs_setup`、`mounts` 等）即拒绝：时间同步走 §6.3，磁盘与挂载由用户在入池前准备。
3. `write_files` 按精确路径清单接受，路径取自 v1.14.4 源码：

   | 路径 | 内容 | 出现在 |
   |---|---|---|
   | `/run/kubeadm/kubeadm.yaml` | ClusterConfiguration 与 InitConfiguration | 首台控制面 |
   | `/run/kubeadm/kubeadm-join-config.yaml` | JoinConfiguration | 工作节点、其余控制面 |
   | `/run/cluster-api/placeholder` | 占位文件 | 全部 |
   | `/etc/kubernetes/pki/ca.crt`、`ca.key` | 集群 CA | 控制面 |
   | `/etc/kubernetes/pki/etcd/ca.crt`、`etcd/ca.key` | etcd CA | 控制面（内置 etcd） |
   | `/etc/kubernetes/pki/front-proxy-ca.crt`、`front-proxy-ca.key` | front-proxy CA | 控制面 |
   | `/etc/kubernetes/pki/sa.pub`、`sa.key` | ServiceAccount 签名密钥 | 控制面 |

   外置 etcd 的证书路径由用户配置，1.0 不支持外置 etcd，出现即拒绝。调研 01 第 6 条所说 v1.14 起的“控制面版本”，在 v1.14.4 源码里是 `files` 中模板类内容可用的变量 `.controlPlane.version`，不是 CABPK 固定写入的文件（附录 A 第 17 条），清单不含它。用户自带的 `files` 默认拒绝；池开启 `allowCustomCommands` 时接受，但下列前缀任何时候都拒绝：`/etc/kubernetes/manifests/`（写进去就是以 root 运行的静态 Pod）、`/etc/kubernetes/matrspace/`（平台配置目录，§15.3），以及安装清单登记为平台管理的任何路径。
4. 未开启 `allowCustomCommands` 时，`runcmd` 必须恰好一条，且匹配固定形式：`kubeadm init --config /run/kubeadm/kubeadm.yaml [冗长级别] && echo success > /run/cluster-api/bootstrap-success.complete`，或 `kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml [冗长级别]` 加同一个哨兵命令。
5. **主机 agent 不执行 `runcmd`**。它从 `write_files` 取出 kubeadm 配置，做完确定性补全（下文），由 hostops 自己调用 `kubeadm init|join --config`，成功后写哨兵文件。这也是 §9.3 能在 `kubeadm init` 前后各写一次 kube-vip 清单的前提。
6. 开启 `allowCustomCommands` 时，执行顺序与 CABPK 的原意相同：`bootcmd`、前命令、kubeadm、后命令；每条命令在本地审计里逐条记录。
7. 不做模板渲染，cloud-config 头部的模板声明被忽略。

**kubeadm 配置的约束**（主机 agent 与 hub 准入同样检查）：

| 字段 | 规则 |
|---|---|
| `clusterConfiguration.imageRepository` | 必须等于 hub 仓库里平台制品的路径 |
| `clusterConfiguration.apiServer.extraArgs` | 允许清单。审计（`audit-*`）与认证配置（`authentication-config`）参数只能取平台的固定值（§15.3）；拒绝 `authorization-mode`、`anonymous-auth`、准入插件类参数与 `oidc-*` |
| 各组件的 `extraVolumes` | `hostPath` 只允许平台清单里的路径（平台配置目录、审计日志目录） |
| `etcd.local.imageTag` | 为空，或等于版本元组指定的值（§8.2） |

**hub 一侧的准入策略**对 `KubeadmControlPlane`、`KubeadmConfigTemplate`、`KubeadmConfig` 生效，规则同上：拒绝 `format: ignition`、`users`、`ntp`、`diskSetup`、`mounts`；拒绝前后命令、`bootCommands` 与用户 `files`，除非命名空间 `matr-capi-<集群名>` 带平台管理员授权的 `access.lifecycle.matrspace.com/custom-bootstrap` 标签（§4.1）；`files[].path` 落在上面的禁止前缀下一律拒绝；`clusterConfiguration` 按上表。用户在写入时就能看到拒绝原因，而不是等到主机上执行失败。打开用户命令要 hub（命名空间标签）与主机（池的 `allowCustomCommands`）两处同时放行。主机一侧的检查仍然保留：hub 失守时准入策略可以被改掉。这也回答 RFC 0001 §17 第 16 条：这些字段默认谁都不能设，不区分是否由 ClusterTemplate 带入。

**确定性补全**。总体设计 10.2 要求装机矩阵在“无默认路由”的环境里运行，kubeadm 这时无法自动选出节点地址。所以适配器在调用 kubeadm 之前，对配置补全下列字段；只补模板留空的字段，模板显式填了不同的值即拒绝：

| 字段 | 取值 |
|---|---|
| 节点名（`nodeRegistration.name`） | `Host.spec.hostname` |
| kubelet 的 `node-ip` | §6.2 N-02 选定的节点 IP |
| kubelet 的 `provider-id` | `matr-host://<主机 ID>` |
| 控制面的 `localAPIEndpoint.advertiseAddress` | 同节点 IP |
| kubelet 的节点标签与注册污点 | `Host.spec.nodeAttributes` 中允许 kubelet 自设的部分（§11.4） |

这些补全按固定规则进行，不是任意改写，规则写进主机 agent 的代码。适配器对 CABPK v1.14.x 的三种实际输出（首台控制面 init、工作节点 join、控制面 join）各有一份金样单元测试；Cluster API 升级次版本时重新生成金样并比对。补全在无默认路由的环境里是否够用，由 §23 V2 实测（验证 1 没做，见 §23 V2）。

### 5.7 每台 Machine 的引导数据 Secret【建议】（Q8）

- 按 v1.14.4 源码，这个 Secret 与 KubeadmConfig 同名，控制者引用指向 KubeadmConfig，键为 `value` 与 `format`；生成之后，CABPK 只在节点尚未加入时刷新 bootstrap token，不再重新生成。读过的几个分支里没有看到引导完成后删除它的代码路径（附录 A 第 10 条），所以“上游是否清理”仍按未核实处理，列入验证 1（§23 V1；验证 1 没做）。它随 Machine 删除时的 KubeadmConfig 一起删除（附录 A 第 6 条）。
- 本文不修改、不清空这个 Secret。原因：它属于 CABPK，改动它的后果没有上游保证；内置 etcd 时控制面那份里的私钥与 `<集群名>-ca`、`-etcd`、`-proxy`、`-sa` 四个 Secret 是同一批密钥（总体设计 4.6），hub 失守时的损失上限并不因它而扩大。
- 它多出来的风险在“谁能读到”，由 §5.1 的按认领授权控制：只授权给认领了这台 Machine 的主机，只在 `provisioned` 之前、至多 1 小时（初值）。

### 5.8 主机本地状态、审计与安装清单【建议】（Q7）

**状态文件**（`/var/lib/matr-hostagent/state.json`）。安全判定所用的状态不放在会截断的审计里，单独放在一个小文件中：每次写入先写临时文件、落盘同步、再原子改名，从不截断。内容：

| 项 | 用途 |
|---|---|
| 当前绑定：集群 ID、Machine UID、节点名 | 前置条件的核对（§5.5） |
| 已完成的（任务对象 UID, 纪元, 序号）；进行中的操作（任务对象 UID、纪元、序号、类型、前置条件） | 只执行一次；中断后的处理（§5.5） |
| 最后见到的 hub 纪元（`sequence`, `id`）；本主机是否已在这个纪元下被放行 | 恢复纪元的核对与放行后的基线（§5.5、§17.5） |
| 接受过的最高平台版本、上一个版本 | 防降级与回退（§7.3） |
| 入网时记录的系统基线（systemd 单元、内核模块的清单摘要） | §6.2 S-06 |

文件缺失或损坏时按失败关闭处理：只接受 `Preflight` 与 `CollectDiagnostics`，上报并告警，等管理员处理（通常是重新入网）。

**本地审计**。主机 agent 在 `/var/lib/matr-hostagent/journal/` 下写追加式日志，每条记录一个事件：

| 事件 | 记录什么 |
|---|---|
| 操作收到、开始、结束 | 序号、类型、参数的 SHA-256、前置条件与核对结果、发起者（取自 `spec.origin`）、开始与结束时间、结果摘要 |
| 文件与规则的变更 | 操作写入或删除的文件路径与 digest、网络规则的表名或链名 |
| 绑定变化 | 认领与释放（集群 ID、Machine UID、节点名） |
| 身份与连接 | 入网、证书轮换、hub 地址与信任锚指纹变化、信任包版本变化、hub 纪元变化与放行、与 hub 的时钟偏差超限、hub 拒绝连接的原因（RFC 0002 §5.2 的三种原因，§5.2） |
| 本地拒绝 | 拒绝的操作及原因（未知类型、前置条件不符、纪元或任务对象 UID 不符、序号倒退、解析契约之外的引导数据、低于已接受版本的清单等） |

- 每条记录带序号与前一条记录的哈希，形成链。审计只作记录，不作判定依据；判定用的状态在状态文件里。
- **检查点**。主机 agent 随心跳上报最新一条记录的（序号, 哈希）；hub 把它们写进 hub 之外的审计输出（RFC 0002 §12.4 建议的“至少一个 hub 之外的审计输出”），破坏性操作的回执也同时写进 hub 审计。支持包采集时重算整条链，与检查点比对。本机 root 可以删除日志，也可以从改动点往后重算整条链，但重算出的链与此前上报过的检查点对不上。
- 大小上限 256 MiB（初值），超出时丢弃最旧的记录，并写一条“已截断”记录说明截断点。截断不影响任何判定。
- 同时写 journald，便于用户自己的日志采集。
- 支持包的 `CollectDiagnostics` 采集它。主机报废时日志保留在主机上，不随 `Retire` 删除。

**安装清单**（`/var/lib/matr-hostagent/manifest.json`）。主机 agent 放到主机上的每一样东西都登记在这里：文件与目录、systemd 单元、sysctl 与内核模块的配置片段、网络规则的表名或链名、CNI 接口的名字模式、经离线软件源安装的包、预检修复的改动；每项标明类别（§11.2 的那张表）和来源操作。§11.2 的白名单清理只按它操作。

### 5.9 挡得住什么、挡不住什么

| 情形 | 结果 |
|---|---|
| 冒名入网的主机 | 拿不到控制面的引导数据：入网凭据按主机签发且绑定到池（RFC 0002 §11.2）；控制面资格绑定到管理员核对过的身份指纹（§5.3），事先想好的资格不会被先入网者继承；引导数据只授权给认领者 |
| 被克隆的虚拟机 | 入网时被 product_uuid 或 machine-id 冲突拦下；已入网后被克隆的，原主机与克隆体同时在线时指纹冲突 |
| 在上一个集群里被人取得 root 的主机 | 挡不住持久化：集群管理员可以起特权 Pod，在白名单外植入的东西回收时不会被清掉。所以默认不跨集群直接复用（§4.4），预检报告持久化迹象（§6.2 S-06）；池选 `Direct` 时这一风险由平台管理员承担 |
| 有权写 KubeadmConfigSpec 的用户 | 用户命令、用户文件、静态 Pod 目录与平台配置目录、组件参数都受 §5.6 的规则约束，hub 与主机两侧各查一次。这挡的是“经引导配置取得 root”这条路，挡不住已经有 cluster-admin 的人起特权 Pod |
| 网关失守 | 网关读不到 `matr-capi-*` 里的 Secret，在 `matr-host-bootstrap` 里没有任何权限；它能为主机身份换令牌，所以额外暴露的只是当前处于授权窗口内的那几份引导数据（§5.1） |
| hub 上的准入策略被改掉 | 主机一侧仍拒绝解析契约之外的引导数据与 kubeadm 配置、未知的操作类型、前置条件不符的操作、低于已接受版本的清单 |
| hub 失守 | 挡不住。攻击者可以直接用 `<集群名>-kubeconfig` 创建特权 Pod，在主机上取得 root；主机一侧对 kubeadm 配置的检查挡住的是经引导配置这一条，挡不住这一条。所以总体设计 4.2 攻击路径表里“主机 agent 任务”一行的损失上限，实际与“Cluster API 凭据”一行相同，是整个集群（§25 第 1 条）。类型化的操作挡住的是“任意命令通道”这一条额外路径，以及代码缺陷造成的误执行 |

---

## 6. 主机预检

### 6.1 规则【细化】

- 处置分三种：**拒绝**（不能装、不能升级）、**告警**（可以继续，结果进 `Host` 的 status 与支持包）、**可修复**（列出修复动作，由管理员在 `spec.preflight.allowedFixes` 里逐项授权后，主机 agent 以 `Remediate` 任务执行）。预检本身只读（总体设计 4.5）。
- 修复动作登记进安装清单（§5.8），标为“预检修复”类；回收与报废时都保留（§11.2）。
- 档位：`Install`（入池与认领前）、`Upgrade`（升级前，§6.5）、`GPU`（GPU 节点，§19）、`ControlPlane`（控制面资格的主机，附加更严的阈值）。
- 每项检查有稳定的编号；11.4 阶段一第 1 条的“被预检拦下并给出原因”按编号验收（§22.2）。
- hub 主机由 `matrctl` 用同一套检查（执行库共用，§17.1），档位为 `Hub`，等同 `ControlPlane`。

### 6.2 判定表【建议】（Q9）

“通过标准”里的数值都是初值。

**内核与 CPU**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| K-01 | cgroup 层级 | `/sys/fs/cgroup` 为 cgroup v2 统一层级 | 拒绝。给出改内核启动参数并重启的指引，不自动修复 |
| K-02 | 内核版本 | ≥ 5.10：取版本元组里各组件官方要求的内核下限的最高者，所选 CNI 的一项由 CNI 适配层（§10）给出。现在已核对的组件里最高的是 Cilium 1.20.4 的 5.10（Kubernetes 对 cgroup v2 要求 5.8，containerd 2.3 写最低 4.x，都低于它；附录 A 第 30、31 条）；其余组件没有逐项核对，随版本元组发布时补核。只比内核版本号，不认 Cilium 文档里“等价内核”的说法（如 RHEL 8.10 的 4.18；EL8 属总体设计 7.2 的“不支持”，由 O-01 拒绝）。所选 CNI 或它的版本变了，按新的适配层重取（决定 T-2（2026-12-06）；总体设计 7.1）。原写“≥ 5.13（总体设计 7.1）”，依据是总体设计 7.1 注明的 kube-proxy nftables 模式；不装 kube-proxy（§8.1）之后不再适用 | 拒绝 |
| K-03 | x86-64 微架构级别 | EL10 要求 x86-64-v3；AlmaLinux 10 的 x86_64_v2 构建不承诺（总体设计 7.2） | 拒绝 |
| K-04 | 内核模块 | 所选 CNI 需要的内核配置项已编入或作为模块可加载（不装 kube-proxy，§8.1）。清单随 CNI 适配层（§10），Cilium 1.20.4 是五组：系统要求里的 Base（含 `CONFIG_DEBUG_INFO_BTF`）、iptables 伪装、隧道与路由、L7 与 FQDN 策略四组；另加 kube-proxy 替代文档限制一节列的 `CONFIG_INET_DIAG`、`CONFIG_INET_UDP_DIAG`、`CONFIG_INET_DIAG_DESTROY`（socket-LB 终止连向已删后端的连接要用）（附录 A 第 30 条；决定 T-2（2026-12-06））。原写“所选 CNI 需要的模块可加载或已编入（……清单随 CNI 适配层，§10，待核对）”；更早写“所选 CNI 与 kube-proxy 模式需要的模块” | socket-LB 一组缺项：告警（Cilium 照常运行，只是不终止这类连接）。其余：模块可加载而没有加载时可修复（加载并写入开机加载配置）；内核里没有该项（没有编入，也没有模块）时拒绝，EL10 给出“从系统安装介质安装 kernel-modules-extra”的指引（总体设计 7.2） |
| K-05 | sysctl | `net.ipv4.ip_forward=1`，以及 CNI 适配层列出的项 | 可修复 |
| K-06 | 与运行内核严格绑定的包 | 已装且版本与运行内核一致 | 拒绝，给出指引（总体设计 7.2） |

**操作系统**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| O-01 | 支持矩阵 | 一级、二级系统（总体设计 7.2） | 尽力支持：告警；不支持：拒绝；矩阵外：拒绝，池的 `allowOutOfMatrix` 打开时降为告警并在支持包里标记（开关不放宽 K-01、K-02） |
| O-02 | EL 小版本 | 受测的最新小版本或前一个 | 告警放行（总体设计 7.2） |
| O-03 | 离线软件源 | 主机缺依赖时，hub 仓库里有对应（发行版, 小版本, 架构）的 `osrepo` 包 | 拒绝，提示用 `matrctl` 导入对应的软件源包 |
| O-04 | 包管理器的签名校验 | 能对离线软件源强制开启包签名校验（总体设计 4.10） | 拒绝 |
| O-05 | systemd | 存在且为 PID 1 | 拒绝 |

**宿主软件**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| S-01 | 必需的宿主二进制 | 清单随版本元组发布，按各组件的官方要求合成，不是封闭的列举（决定 T-2（2026-12-06））：kubeadm 的预检要求 PATH 里有 losetup、mount、cp（1.36、1.37 相同）；时间同步服务（T-03）；所选 CNI 的一份由 CNI 适配层（§10）列出，Cilium 1.20.4 以容器镜像运行时不要求宿主上的用户态工具（附录 A 第 30、31 条）。containerd、runc 与 CNI 插件对宿主工具的要求只核对了端口转发一项（附录 A 第 31 条），其余随版本元组发布时补齐。nft、conntrack、socat 不列为必需项：nft 只随 kube-proxy 的 nftables 模式与 Calico nftables 数据面而来（附录 A 第 14、31 条），两者都不在现行做法里（§8.1、§10）；kubelet 不用 nft，主机上没有 iptables 时只记一条信息；conntrack 原是 kube-proxy 的依赖，kubeadm 对 1.32 起的版本不再检查；containerd 2.3 的端口转发不调用 socat（附录 A 第 31 条）。平台自己的动作要用宿主工具的（C-03 在只用 nftables 规则的主机上写平台的表、§11.2 删 `CILIUM_` 链），由实现写进本清单并注明用途。原写“conntrack、socat、nft、时间同步服务等，清单随版本元组发布”；更早另写“Calico nftables 数据面要求 nft ≥ 1.0.1（附录 A 第 14 条）”，补测 S1 第 1 节改选 Cilium（看到结果之后定的读法，决定 S-1）之后不再适用（这条版本要求只对 Calico nftables 数据面成立） | 可修复（从离线软件源安装） |
| S-02 | glibc 与 kubelet | 落盘的 kubelet 能在本机执行（kubelet 动态链接 glibc，调研 10） | 拒绝 |
| S-03 | 旧集群残留 | 没有运行中的 kubelet；`/etc/kubernetes`、`/var/lib/kubelet`、`/var/lib/etcd` 不存在或为空；6443、10250、2379 未被占用 | 拒绝。这些不是平台放上去的，不在白名单内，平台不清理（§20） |
| S-04 | 其他容器运行时 | 没有占用 containerd 路径或 CRI 套接字的其他运行时 | 占用：拒绝；存在但不冲突：告警 |
| S-05 | 平台自己的残留 | 安装清单与主机实际一致 | 不一致：告警，按 §11.2 的白名单清理后重查 |
| S-06 | 持久化迹象 | 与入网时记录的系统基线（§5.8）相比，没有安装清单之外新增的 systemd 单元与内核模块；`/etc/kubernetes/manifests/` 下没有非平台写入的文件 | 告警，列出差异（§4.4 跨集群复用的风险） |

**系统配置**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| C-01 | swap | 关闭（kubelet 默认在检测到 swap 时不启动，附录 A 第 12 条） | 可修复（关闭并注释掉 fstab 条目） |
| C-02 | SELinux（EL） | `enforcing` 或 `permissive`，且已装 container-selinux | 缺包：可修复；`disabled`：告警 |
| C-03 | 防火墙 | firewalld、ufw 或 nftables 规则放行 §6.2 N-06 的端口清单 | 可修复（写入平台专用的区或表，登记进安装清单）。不默认停用防火墙 |
| C-04 | NetworkManager | 不接管 CNI 创建的接口 | 可修复（写入“不受管接口”配置片段，名字模式随 CNI 适配层） |
| C-05 | 代理环境变量 | 系统级 `HTTP_PROXY` 等未设置，或 `NO_PROXY` 覆盖 hub 入口、仓库与集群网段 | 告警 |

**网络**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| N-01 | 默认路由 | 不要求存在 | 不存在时只记录；N-02 必须能选出地址 |
| N-02 | 节点 IP | `Host.spec.network` 已填，或能按“到 hub 入口的路由的源地址”唯一选出；地址静态或 DHCP 保留 | 选不出：拒绝；自动选出：要求管理员确认后写进 spec；DHCP 非保留：告警 |
| N-03 | hub 入口可达 | TCP 可连；入口证书以入口信任锚为唯一信任锚通过完整的路径与主机名校验，入口信任锚是平台根 CA 时，叶子证书另须由信任包列出的服务端中间 CA 签发（RFC 0002 §4.2 第 5 步、§4.3） | 拒绝 |
| N-04 | 名字解析 | hub 入口、仓库、控制面端点若是名字，都能解析且结果正确 | 可修复（写入受管的 hosts 条目，§6.4）；不能修复时拒绝 |
| N-05 | 主机名 | 合法的 DNS-1123 标签、小写、与 `spec.hostname` 一致，全平台唯一 | 不一致：可修复（入池前改主机名）；重复：拒绝 |
| N-06 | 本机端口 | 6443、2379–2380、10250、10257、10259（控制面）、30000–32767 与 CNI 适配层列出的端口未被占用。原写另有 10256（“不装 kube-proxy 时是否仍适用，待核对”），删去：这是 kube-proxy 用的端口，本文不装 kube-proxy（§8.1）；Cilium 1.20.4 替代 kube-proxy 时的同类健康检查服务默认不开（`kubeProxyReplacementHealthzBindAddr` 默认为空，文档举例才设在 10256），§10 的安装配置只设 prereg-A-3 2.1 列的几项，不含它，产品配置也不打开它（附录 A 第 30、31 条；决定 T-2（2026-12-06）） | 拒绝 |
| N-07 | 节点间连通 | 同一集群的主机之间按端口清单互通。认领后、引导前，provider 成对下发带 `peerProbe` 参数的 `Preflight`：一方按端口清单临时监听，另一方去连；控制面之间的 2379–2380，对已运行 etcd 的对端直接连接 | 告警；控制面之间 2379–2380 不通：拒绝 |
| N-08 | 地址段冲突 | Pod 与 Service 网段不与主机网段、hub 入口、仓库地址重叠（集群级） | 拒绝 |
| N-09 | VIP | `KubeVIPARP` 时 VIP 未被占用（ARP 探测）、与控制面主机同网段、落在控制面所用池的 `spec.network.vipRanges` 内，且不与已知地址重复（§9.1） | 拒绝（总体设计 4.5） |
| N-10 | MTU | 同一集群各主机节点网卡 MTU 一致 | 告警 |
| N-11 | 内置仓库可达 | TCP 可连；仓库证书经服务端中间 CA 链到平台根 CA，通过路径与主机名校验（RFC 0002 §4.3：内置仓库证书由服务端中间 CA 签发，与入口信任锚无关）。编号排在最后是为了不改动已有编号；它与 N-03 原是同一项，按两种信任锚分开 | 拒绝 |

**主机标识**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| I-01 | machine-id | 非空，全平台唯一 | 可修复（重新生成，入池前进行）|
| I-02 | product_uuid | 全平台唯一（kubeadm 要求，附录 A 第 12 条） | 拒绝。由虚拟化平台修正，平台不改 |
| I-03 | 节点网卡 MAC | 全平台唯一 | 拒绝 |
| I-04 | SSH 主机密钥 | 全平台唯一 | 告警（克隆的迹象，安全风险） |
| I-05 | 与已退役主机相同 | 指纹不与 `Retired` 主机相同 | 拒绝，等管理员确认（§5.2） |

**时间**（§6.3）

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| T-01 | 与 hub 的偏差 | < 0.5 s | 0.5–5 s：告警；≥ 5 s：拒绝，可修复（配置时间同步源） |
| T-02 | 控制面主机之间 | 同一集群的控制面主机与 hub 的偏差之差 < 0.5 s | 拒绝（etcd 成员之间） |
| T-03 | 时间同步服务 | 运行中且已同步 | 告警 |

**磁盘与分区**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| D-01 | 可用空间 | containerd 数据目录 ≥ 50 GiB；kubelet 数据目录 ≥ 20 GiB；控制面的 etcd 目录 ≥ 20 GiB；主机 agent 缓存目录 ≥ 10 GiB | 低于下限：拒绝；低于两倍：告警 |
| D-02 | 挂载选项 | 上述目录所在文件系统可写、不是 `noexec` | 拒绝 |
| D-03 | overlay 下层 | containerd 数据目录所在文件系统能作 overlayfs 的下层（具体条件，如 xfs 的 ftype，未核实，验证 1 实测后写定，§23 V6；验证 1 没做） | 拒绝 |
| D-04 | 声明的数据盘 | `spec.storage` 声明的目录、设备与卷组存在。本地卷目录必须是挂载点、独立的卷组或整块设备，或位于池声明的数据前缀下；containerd、kubelet、etcd 的数据目录只接受标准路径或挂载点；任何路径本身都不能是 `/`、`/etc`、`/usr`、`/var`、`/boot`、`/home` 这类系统目录 | 拒绝。回收前主机 agent 再校验一次（§11.2） |
| D-05 | etcd 盘的写延迟 | 控制面主机上 fsync 的 P99 < 10 ms（初值，主机 agent 自带的短测） | 告警 |

**资源**

| 编号 | 检查 | 通过标准 | 不通过时 |
|---|---|---|---|
| R-01 | CPU 与内存 | 每台 ≥ 2 GiB 内存，控制面另需 ≥ 2 CPU（kubeadm 的最低要求，附录 A 第 12 条）；平台推荐值由 C 线按阶段一装机矩阵的实测（平台在节点上的组件占用）写进安装文档，随版本元组发布，不晚于阶段一出口；给出之前“低于推荐”一档不告警（决定 H-8） | 低于最低：拒绝；低于推荐：告警 |

**验证 1 补的两项**（报告第 8.1 节；§23 待评审第 6 条，决定 H-6）：

- Rocky 9 的 `sudo` 默认路径不含 `/usr/local/bin`。主机 agent 用绝对路径调用落盘的二进制，所以这一条只影响经 SSH 执行的命令（§5.4）。
- kubeadm 的 `SystemVerification` 对 Rocky 9 的 5.14 内核报告警：它接受 5.4、5.10、5.15 与 6.x 的内核，其余只告警（附录 A 第 31 条）。内核是否可用按 K-02 判；kubeadm 的这条告警在判定表里归“告警”，不拦装机。

GPU 节点的附加检查见 §19。

### 6.3 时间与时间源【建议】（Q10）

- **测量**。主机 agent 经 `GET /host/v1/time` 测量与 hub 的偏差（RFC 0002 §11.5），写进 `Host` 的 status；`matr-agent` 同样上报（总体设计 4.5）。阈值用 §6.2 的 T-01、T-02。
- **运行期间超限**。T-01 超限只告警。同一集群的控制面主机之间超过 T-02 时，provider 暂停向该集群写破坏性操作，按失败关闭处理，直到恢复，并告警。
- **hub 是否充当时间源：可以，默认不开启。**

| 候选 | 做法 | 得失 |
|---|---|---|
| 不提供 | 只测量与告警，时间源由站点自备 | 平台不碰主机的时间配置；离线机房常没有 NTP 源（总体设计 4.5），用户要自己解决 |
| hub 作为可选时间源（建议） | `matrctl` 首装时可开启：hub 控制面主机上的时间同步服务对成员主机网段提供服务。集群的 `HostCluster.spec.time.source: Hub` 时，T-01 的修复动作是把主机的时间同步指向 hub 入口 | 解决没有时间源的站点；集群之间、集群与 hub 之间对齐，这正是证书与断言校验需要的“相对一致”。代价：hub 多一个对外的 UDP 端口，已写进总体设计 3.3 的连接表（修订 7，决定 H-3；§25 第 10 条）；hub 主机自身的时钟错了，全体一起错（下文的防范） |
| hub 作为默认时间源 | 同上，默认开启 | 改动主机配置成为默认行为，与“预检默认只报告，不改主机”相悖 |

- 站点有 NTP 时用 `Site`，hub 主机与成员主机都指向站点的源。
- **防止全体一起错**（平台配置了时间同步时适用）：
  - hub 一侧：本机时间低于下限时，时间服务拒绝对外提供时间并告警。下限取当前平台版本的发布时间与本机持久化的“最后见到的时间”中较晚的一个；hub 各控制面主机之间的偏差超过 T-02 时同样处理。这挡的是“断电后硬件时钟回到多年前、全部证书变为尚未生效”一类的故障。
  - 主机一侧：首次同步之后，单次跳变超过 60 s（初值）一律拒绝，只做渐调，并告警。时间同步服务用哪个参数实现这一点，在验证 1 里核对（§23 V7；验证 1 没做）。
  - 操作的截止时间按 hub 时间判断（§5.5），主机时钟偏慢也不会执行已经过期的操作。

### 6.4 没有 DNS 的站点【建议】（Q11）

总体设计 4.5 规定平台不要求站点有上游 DNS。

| 问题 | 做法 |
|---|---|
| 节点之间 | 不依赖主机名解析：节点 IP 显式设置（§5.6），apiserver 访问 kubelet 用节点地址。具体参数在验证 1 里核对后写进实现文档（验证 1 没有覆盖，见 §23） |
| hub 入口、仓库、控制面端点 | 站点没有 DNS 时，三者在首装与建集群时只接受 IP；已经填了名字的，用 N-04 的修复写入受管的 hosts 条目（登记进安装清单，重入时保留，回收时删除）。hub 侧的 Cluster API 控制器也要能解析控制面端点，所以“没有 DNS 时控制面端点必须是 IP”写成 `HostCluster` 的校验规则 |
| 集群内 DNS 的上游 | `HostCluster.spec.dns.upstreams` 填站点 DNS 时转发给它；为空时 CoreDNS 不向外转发，集群外的名字直接返回不存在，避免查询挂起超时；hub 入口与仓库的名字以静态条目提供给集群内的 Pod。CoreDNS 的配置由 provider 写入，KubeadmControlPlane 对 CoreDNS 的调谐与这些修改怎样共存，在验证 1 里核对（§23 V5，验证 1 没做；KubeadmControlPlane 只支持 CoreDNS，且提供跳过 CoreDNS 调谐的注解，附录 A 第 8 条） |
| 宿主的 resolv.conf | 预检检查它是否指向可用的服务器或为空；指向本机存根解析器时，检查集群内 DNS 不会形成转发环（具体判定在验证 1 实测后写定；验证 1 没有覆盖，见 §23） |

### 6.5 集群级检查与升级前检查【建议】

`UpgradePlan` 生成计划时执行（§12.1），结果写进计划，任何“阻断”项使计划不能被批准：

| 编号 | 检查 | 不满足时 |
|---|---|---|
| U-01 | 只跨一个次版本 | 阻断 |
| U-02 | 目标版本元组的制品都已导入 hub 仓库 | 阻断 |
| U-03 | etcd 版本前置条件（§12.3） | 计划插入只改 etcd 的控制面滚动；插入后仍不满足则阻断（§8.2 第 3 条不成立时，起点为 3.6.8 的直接阻断） |
| U-04 | 每台主机的 `Upgrade` 档预检 | 有拒绝项的主机所在节点池阻断 |
| U-05 | 会阻塞排空的 PodDisruptionBudget | 列出，告警（不阻断，排空时会停下等人，§11.3 第 5 条） |
| U-06 | 挂本地卷的 Pod | 按节点列出，作为“这些负载在所在节点升级期间不可用”的预告（不变量第 6 条） |
| U-07 | 所用存储驱动都在通过重入测试的清单内（§16） | 阻断 |
| U-08 | etcd 健康、成员数等于控制面副本数、没有 learner 滞留 | 阻断 |
| U-09 | 节点池没有进行中的 rollout，Cluster 没有暂停，没有进行中的修复 | 阻断 |
| U-10 | 主机 agent 版本支持目标版本需要的操作类型 | 先插入 `UpgradeHostAgent` |
| U-11 | 证书在升级窗口内不会到期 | 告警，并在计划中先插入证书续期 |
| U-12 | 集群上已下发的扩展组件与集群模板组件，其声明的 Kubernetes 版本范围不含目标版本（依据是扩展的 `host.kubernetes.cluster`，RFC 0003 §3.4） | 阻断。扩展控制器不响应时同样阻断，由平台管理员带重新认证显式放行 |
| U-13 | 带 `forbidReplace` 的节点池，这次变更不能原地完成（§12.5） | 阻断 |
| U-14 | 目标元组里所选 CNI 换次版本时，新的 CNI 版本的测试范围同时含起点与目标 Kubernetes 版本（§10“对版本基线的影响”、§12.1，决定 H-2） | 阻断 |

总体设计 10.3 的“列出与目标内核版本不兼容的扩展”只用于平台自身升级（hub 随平台版本升级时，§17.4 第 1 步），与 U-12 的 Kubernetes 版本检查是两件事（§25 第 39 条）。

---

## 7. 离线制品在主机侧的分发与校验（Q12）

### 7.1 包的清单与命名【细化】

总体设计 4.10 的四类包与命名规则不变（`matrspace-<类别>[-<变体>]-<平台版本>-<架构>`）。本文确认基础包里与生命周期有关的内容：

| 包内目录 | 内容 | 按什么区分 |
|---|---|---|
| `host/binaries/` | kubeadm、kubelet、kubectl、静态链接的 containerd、runc、CNI 插件、crictl、etcdctl、etcdutl | 每个受支持的 Kubernetes 次版本一份：默认与上一个次版本（总体设计 7.1、§10）。补测 S1 与决定 S-1（看到结果之后定的读法，决定 S-1）之后默认是 1.36，“上一个次版本”一档的原前提不再成立。已定（决定 H-2）：自建集群不设可选一档，1.37 不随包；“上一个次版本”一档保留，是默认的前一个次版本，现在是 1.35。所以现在随包的是 1.36 与 1.35 两份（§10“对版本基线的影响”） |
| `host/images/` | 系统镜像的 OCI layout：控制面、etcd、CoreDNS、kube-proxy、pause、CNI、kube-vip、`matr-agent`。CNI 一项按 §10 改选后是 Cilium 1.20.4 的三个镜像（`cilium`、`operator-generic`、`cilium-envoy`，linux/amd64 合计 354.1 MiB），替换原按 Calico v3.33.0 计的三个（合计 241.4 MiB）（补测 S1 第 1.5 节；看到结果之后定的读法，决定 S-1）。所选 CNI 替代 kube-proxy（§8.1）。1.0 的集群模板只带 Cilium（决定 T-4（2026-12-06），§10），Calico 的镜像不随包，各模板都不装 kube-proxy。kube-proxy 的镜像照旧随包，只为满足 kubeadm 的预检，不用它装 kube-proxy；要等离线 e2e 实测所选 CNI 集群的跨次版本升级，确认预检不再要它，再去掉（决定 T-1（2026-12-06）的后果）。原因：KubeadmControlPlane 按新版本滚动时先改写 kubeadm-config，不保留 `proxy.disabled`（附录 A 第 28 条，读源码的推断）；`proxy.disabled` 不为真时，kubeadm 的预检按含 kube-proxy 的镜像清单拉取，本地没有才拉（附录 A 第 27 条）。镜像不随包时：所选 CNI 集群第一次经 C 或同机重置重入跨次版本升级，新控制面 `kubeadm join` 的预检会向外拉取，离线下失败；§12.4 的 A′ 走 `kubeadm upgrade apply`，不经 rollout，只有 kubeadm-config 之前被 rollout 改写过（例如经 C 升过一次，§12.4 转正条件 ② (4)），`upgrade apply` 的预检才会这样；hub（§17.4，与 A′ 共用 `kubeadm upgrade` 执行器）不由 Cluster API 管理，kubeadm-config 不会被这样改写。以上都是推断，没有实测；补测里所选 CNI 的各组没有做跨次版本升级。实测要覆盖同机重置重入与 §12.4 的 C（§22.2 的“升级”路径与阶段二加入的单控制面升级，都在阶段二）。阶段一 e2e 的装机与扩缩不改版本，kubeadm-config 不会被改写，`proxy.disabled` 还在（附录 A 第 28 条），测不到这一点。实测的跟踪见 [RFC 索引](README.md)“尚未对齐的细节”第 17 条。原写“kube-proxy 的镜像是否仍随包，随实现写定” | 同上 |
| `host/agent/` | 主机 agent 的二进制与入网脚本 | 架构 |
| 版本清单 | 上述每一项的 digest，已签名 | — |

`osrepo` 与 `gpu` 包的内容见总体设计 4.10 与 §19。

### 7.2 仓库里的路径与制品类型【建议】

`matrctl` 导入离线包后，主机侧制品在内置仓库里放在平台制品的路径前缀下（与用户内容写隔离，总体设计 4.10）。制品类型是平台自有的 artifactType：

| 制品 | 仓库路径（示意） | artifactType（示意） |
|---|---|---|
| 主机二进制 | `matrspace/host/binaries:<Kubernetes 版本>-<架构>` | `application/vnd.matrspace.host.binaries.v1+tar` |
| 系统镜像包 | `matrspace/host/images:<平台版本>-<Kubernetes 版本>-<架构>` | `application/vnd.matrspace.host.images.v1+oci-layout` |
| 离线软件源 | `matrspace/host/osrepo:<发行版><小版本>-<平台版本>-<架构>` | `application/vnd.matrspace.host.osrepo.v1+tar` |
| 主机 agent | `matrspace/host/agent:<平台版本>-<架构>` | `application/vnd.matrspace.host.agent.v1+tar` |

具体名字随离线包流水线定（F 线），定下后写进 4.10。

### 7.3 主机 agent 的取用、校验与缓存【建议】

总体设计 4.10 写的是主机侧制品“与镜像同仓库、同样签名”，“按 digest 拉取，验签通过后才安装”。本文的做法：制品照样随版本签名（镜像到别的仓库、用别的工具校验时用得上），主机 agent 只验版本清单的签名，再逐个核对制品的 digest，不对每个制品单独验签。两者等价的前提有三条：清单由项目根公钥签名，根公钥不取自被校验的包（总体设计 4.10 的信任锚）；每个制品按清单里的 digest 寻址，digest 不一致即拒绝；清单有防降级（下面第 3 步）。所以 4.10 的“验签通过后才安装”在主机一侧落实为“版本清单验签通过、digest 一致后才安装”，11.4 阶段一第 5 条的“断网验签”对主机侧制品按清单验签计（§25 第 35 条）。

1. 主机 agent 内置项目根公钥，先取版本清单并验签。
2. 按清单里的 digest 拉取需要的制品，逐个核对 digest。操作里只写清单的 digest 与制品名，制品的 digest 只从已验签的清单里解析（§5.5）。
3. 防降级：主机 agent 在状态文件（§5.8）里记录接受过的最高平台版本，拒绝更低版本的清单（总体设计 4.10）。例外只有两种：`UpgradeHostAgent` 失败时自动回退到本机记录的上一个版本；总体设计 4.10 的“管理员显式放行”在主机上以本地命令执行（需要 root），不经 hub 下发。降级的许可因此只来自项目签名或主机本机的管理员，hub 失守时下发不了降级。
4. 落在 `/var/lib/matr-hostagent/artifacts/<digest>`，按内容寻址。保留当前版本与目标版本，其余在升级成功后删除。
5. 执行 kubeadm 之前再核对一次（总体设计 4.10 的校验点表）。升级时第 1–4 步在排空之前完成（不变量第 5 条）。
6. 仓库还不存在时（hub 首节点、脚本入网的离线包目录），从本地目录读取，做同样的校验。

### 7.4 系统镜像的导入【细化】

- 系统镜像由主机 agent 导入本机 containerd，运行时不依赖在线拉取（总体设计 4.10）。
- 导入时给系统镜像打上 containerd 的固定标签 `io.cri-containerd.pinned=pinned`。containerd 把带这个标签的镜像经 CRI 报告为固定，kubelet 的镜像回收跳过固定的镜像（附录 A 第 22 条），所以系统镜像不会被回收删掉。§22.1 的用例仍在镜像回收的阈值下验证这一点。
- 这一节是 11.4 阶段一第 8 条（hub 不可用时系统 Pod 重启不需要拉取镜像）的实现依据，用例见 §22。

---

## 8. 运行时基线与 etcd 版本策略

### 8.1 运行时基线【细化】

| 组件 | 基线 | 说明 |
|---|---|---|
| containerd | 2.3 LTS，静态链接构建 | 不提供 1.x（总体设计 4.5）。配置启用片段目录，供 GPU 的容器工具包写入（§19） |
| runc、CNI 插件、crictl | 随版本元组 | — |
| kubelet | 上游二进制，动态链接 glibc | S-02 检查能否执行 |
| cgroup 驱动 | systemd | — |
| kube-proxy | 不装，由 Cilium 替代（补测 S1 第 1 节；看到结果之后定的读法，决定 S-1） | 按 §10 改选 Cilium（1.20，替代 kube-proxy）。补测原型的做法：kubeadm 的 `initConfiguration.skipPhases` 加 `addon/kube-proxy`，KubeadmControlPlane 带注解 `controlplane.cluster.x-k8s.io/skip-kube-proxy`（附录 A 第 8 条），Cilium 的 Helm values 设 `kubeProxyReplacement: true`；装好后没有 kube-proxy 的 DaemonSet、ConfigMap 与 `kube-proxy` nft 表。产品里的写法随实现写定。原写“nftables 模式，配 §10 的 Calico nftables 数据面；改选 Cilium 时改为由 Cilium 替代 kube-proxy（总体设计 4.5）”，补测后按后半句执行 |
| etcd | 见 §8.2 | — |
| kube-vip | 随版本元组；跳过 v1.3.0（上游标注不要安装，调研 05） | 只用于控制面 VIP；Service 负载均衡用 MetalLB |

版本元组（总体设计 10.4）里与本文有关的一段：Kubernetes 次版本 × etcd 补丁版本 × containerd × CNI × kube-vip × CoreDNS × pause。

### 8.2 etcd 版本策略【已验证 1】（Q13）

**验证 1 的结论**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.2 节）：取 A（装机时钉住）：第 1 条成立（钉 3.6.11-0 装机，各成员运行 3.6.11），第 2 条成立（经同机重置重入与 hub 的 `kubeadm upgrade` 都进入 3.7.0，3.6.11 与 3.7.0 混跑正常）；第 3 条成立（起点 3.6.8 经插入滚动升到 3.6.11，之后升到 1.37.2），B 的插入滚动保留。把握中：三种起点与 hub 路径只在 Ubuntu 上做，钉 3.6.11 经重入进入 3.7 在 Rocky 9、Debian 13 上各复现一次。

事实：kubeadm 1.36 默认 etcd 3.6.8；1.37 默认 3.7.0；进入 etcd 3.7 要求所有成员不低于 3.6.11，一次只跨一个小版本；全部升到 3.7 后不能靠换二进制回退（调研 10 第 7 条）。验证 1 另看到（报告第 8.2、11.2 节；§23 待评审第 7 条，决定 H-6）：本环境里 3.6.8 经重入直接进入 3.7.0、单成员 3.6.8 经 `kubeadm upgrade` 进入 3.7.0 都成功（各一次），kubeadm 不检查 3.6.11 这一前置条件。U-03（§6.5）仍按上游要求阻断或插入，不放宽：这两条路径没有覆盖 3.6.8 成员在 3.7 集群里重启的情形。

| 候选 | 做法 | 得失 |
|---|---|---|
| A：装机时钉住（按验证 1 取 A） | 版本元组为每个 Kubernetes 次版本指定 etcd 补丁版本，经 KubeadmControlPlane 的 `clusterConfiguration.etcd.local.imageTag` 设置。1.36 的元组指定 3.6.x 中不低于 3.6.11 的补丁 | 升级时不必多一轮控制面重入；代价是偏离 kubeadm 默认值，要验证 kubeadm 在钉住的版本下装机与升级都正常 |
| B：升级前补升（验证 1 未采用；它的插入滚动按第 3 条保留） | 装机用 kubeadm 默认值；升级预检发现不满足前置条件时，计划先插入一轮只改 `imageTag` 的控制面滚动 | 不偏离默认值；代价是每次遇到前置条件都多一整轮控制面重入 |

默认版本取 1.37 时（§10），新建集群直接用 kubeadm 1.37 默认的 etcd 3.7.0；候选 A 的“1.36 的元组指定不低于 3.6.11 的补丁”只影响已有的 1.36 集群，以及 e2e 里作为升级起点的 1.36 集群。（补测 S1 第 1 节与决定 S-1 之后：§10 改选 Cilium（看到结果之后定的读法，决定 S-1），默认版本按 7.1 落到 1.36，上一句的前提不再成立；候选 A 的钉住对按默认版本新建的集群同样适用，补测各组都是 1.36.6、etcd 钉 3.6.11-0。）

判定标准（验证 1 开始前由 C 线确认）。A 与 B 的取舍只看下面两条：都成立取 A，否则取 B。

1. kubeadm 1.36 配钉住的 3.6.x 补丁装机成功，etcd 运行版本等于钉住的版本。
2. 1.36 → 1.37 经同机重置重入成功，滚动期间 3.6.x 与 3.7.x 成员混跑正常；hub 上用 `kubeadm upgrade` 的路径同样成功（§17.4）。

第 3 条单独决定 B 的插入滚动能否保留，不参与 A 与 B 的取舍：

3. 起点为 3.6.8 时，B 的插入滚动能把成员升到 3.6.11 及以上，之后 1.37 的升级成功（11.1 第 1 项要求两种起点都跑）。

第 3 条成立：无论取 A 还是 B，插入滚动都保留，用于 A 之前建出的集群与前置条件变化的情况（验证 1：第 3 条成立）。不成立：U-03 对起点为 3.6.8 的集群改为直接阻断，文档写明 A 之前建出的这类集群没有升级路径。etcd 3.7 → 3.6 的在线降级，1.0 及之前不承诺（总体设计 4.5）。

---

## 9. 控制面端点与高可用

### 9.1 端点的取值【建议】（Q14）

总体设计 3.3 与 4.5 已经定下端点的取值范围：对外入口三选一，对 hub 可路由，单控制面也必须是 VIP 或域名。原先留给验证 1 核对的 SAN 一项，已由 kubeadm 源码确认（下文）。所以本文建议 11.1 第 1 项不再把“控制面端点如何取值”列为要回答的问题，三种入口的端到端行为改为装机矩阵的断言（§22.2）。这一建议部分采纳（决定 H-3，§25 第 21 条）：验证 1 已回答这一问（维持 VIP 或域名，§23 验证结论汇总），11.1 第 1 项里验证前写定的问题照留；取值由本节回答、三种入口的端到端行为作为装机矩阵的断言，写进总体设计 4.5。验证 1 里 26 次重入（含降级）、两轮就地升级，端点都不变（报告第 8.2、11.6 节；§23 待评审第 14 条，决定 H-6）；VIP 切换造成的中断见 §9.3。

- `HostCluster.spec.controlPlaneEndpoint` 必填，单控制面也一样（总体设计 4.5）。取值是 VIP 或域名，不接受某台控制面主机自己的地址；端口默认 6443。站点没有 DNS 时只接受 IP（§6.4）。只有平台管理员能写（§4.5）。
- 创建后不可改（准入拒绝）。kubeadm 不支持把初始化时没设端点的单控制面集群事后转成高可用（调研 12 第 7 条），端点又写进 apiserver 证书与每个节点的 kubeconfig，改它等于重建集群。
- 端点进入 apiserver 证书的 SAN：kubeadm 把 `controlPlaneEndpoint` 的主机部分（IP 或域名）加进 apiserver 证书的备用名（附录 A 第 18 条）。
- **地址核对**（准入与 provider 各做一次）：VIP 必须落在控制面所用池的 `spec.network.vipRanges` 内（§4.4）；端点不得与全部 `HostCluster` 的端点、全部 `Host` 的节点 IP、hub 的控制面端点、对外入口、认证源（RFC 0001 §6.10，决定 H-2）与仓库地址重复。
- **创建前检查**（置 `HostCluster` 的 `provisioned` 之前）：Cluster API Cluster 已由平台登记（带 `cluster.matrspace.com/id` 标签、没有冲突注解，§4.6 第 1 步）；端点格式；地址核对；`KubeVIPARP` 时 VIP 未被占用（N-09）；`ExternalLB` 时端点的 TCP 可达（后端还没有就绪，只查负载均衡本身）。这一探测只针对平台管理员写下的这个地址，只在创建前做一次。
- **首个控制面起来后的检查**：provider 从 hub 用集群 CA 校验 TLS、调用 apiserver 的健康端点。失败即停：其余 `HostMachine` 不认领主机，`HostCluster` 的 `EndpointReachable` 为 `False` 并报告原因（总体设计 4.5“失败即停并报告”）。这是连接 (1) 的前提。
- **持续监测**：`KubeVIPARP` 时，控制面主机上的主机 agent 每 5 分钟（初值）对 VIP 做一次 ARP 探测，随心跳上报应答方的 MAC；应答方不是本集群的控制面主机时告警。

### 9.2 对外入口三选一【细化】

| 方式 | 谁提供 | 前提 | provider 做什么 |
|---|---|---|---|
| `ExternalLB` | 用户自带负载均衡 | 指向全部控制面主机的 6443，带健康检查 | 只校验可达；控制面主机变化时不改它，由用户维护（文档写明） |
| `KubeVIPARP` | provider | 控制面主机同二层；VIP 在该网段、在控制面所用池的 `spec.network.vipRanges` 内且未被占用 | 每台控制面主机以 `ApplyNodeConfig` 写入 kube-vip 静态 Pod；首台的引导切换见 §9.3 |
| `KubeVIPBGP` | provider | 路由器可对等；对等体与要宣告的前缀在池的 `spec.network.bgp` 内 | 同上，另写 BGP 对等配置，对等口令放在 `matr-capi-<集群名>` 的 Secret 里 |

`KubeVIPBGP` 在阶段一裁剪顺序里排第 1（总体设计 11.6）。kube-vip 的静态 Pod 清单由 provider 渲染，不经 KubeadmConfigSpec 的 `files` 或命令（§5.6）。

### 9.3 kube-vip 的引导切换【建议】（Q16）

kubeadm 1.29 起，首台控制面在 `kubeadm init` 期间 `admin.conf` 还没有权限，kube-vip 要先用 `super-admin.conf`，之后切回 `admin.conf`（调研 10）。做法（决定 H-6：本节末尾新增一段“计划内停止之前先交出 VIP”）：

1. 首台控制面的 `Bootstrap` 任务里，主机 agent 在执行 `kubeadm init` 之前写入引用 `super-admin.conf` 的 kube-vip 清单。
2. `kubeadm init` 成功、`admin.conf` 可用后，主机 agent 把清单改为引用 `admin.conf`，等 kube-vip 重启并确认 VIP 仍在本机或已漂移到别处。
3. 其余控制面在 `kubeadm join` 之前直接写引用 `admin.conf` 的清单。
4. 两次写入都登记进安装清单。

这段逻辑在主机 agent 里，不进 KubeadmConfigSpec。

**计划内停止之前先交出 VIP**（验证 1 实测，报告第 8.1 节；§23 待评审第 5 条；决定 H-6）。VIP 持有者上的 kube-vip 每停一次，端点约 20 s 不可用，重入删除、就地升级重启 kubelet、断电都一样。所以计划内的停止都先交出 VIP：控制面 Machine 的 pre-drain 钩子放行之前（§11.1 第 3 步），provider 经 `ApplyNodeConfig` 移除这台主机上的 kube-vip 清单，等 VIP 已到别的控制面上、hub 经端点探测可达，再放行；就地升级重启 kubelet 之前做同样的事，完成后恢复清单，成员集群在 `KubeadmUpgrade` 里做，hub 由 `matrctl` 做（§17.4 第 4 步）。等待有上限（初值随实现写定）：超时、或经端点探测不可达时，恢复本机的 kube-vip 清单，不放行 pre-drain（就地升级时不重启 kubelet），告警并停下等人处理：成员集群上，删除或重启由 `UpgradePlan` 发起时把它置 `Halted`；缩容、修复或 KubeadmControlPlane 的 `spec.rollout.after` 引起的删除没有计划可停，pre-drain 钩子保持不放行，Machine 停在删除中；hub 的 `matrctl` 流程停在这一台。不新增操作类型。只适用于 `KubeVIPARP`、`KubeVIPBGP`，且至少还有一台健康的控制面：单控制面没有可交出的节点，`ExternalLB` 由用户的负载均衡摘除后端，断电不在此列。交出能把中断缩短多少没有测，阶段二的升级路径 e2e（§22.2）记下每次交出时的端点中断。调短 kube-vip 租约会提高误切换的风险，不在 1.0 的默认里做，要做先另行复测。

### 9.4 单控制面【细化】

- 端点同样必须是 VIP 或域名。`KubeVIPARP` 在单台主机上可用；`ExternalLB` 只挂一个后端也可以。
- 这样日后可以扩成三控制面，也可以用备用主机升级（§12.4 的 C）。

### 9.5 节点本地代理【已定（决定 A-1；补测 S1）】（Q15）

**验证 1 的结果**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.6 节）：P2 的原型只改了工作节点的 kubelet（本机 HAProxy，`tls-server-name: kubernetes`）。第 2 条满足；第 1 条部分满足，每次引导之后都要重写 `kubelet.conf`；第 4 条前半句满足（VIP 持有者断电时续约最大间隔 12.3 s），后半句（控制面端点故障时集群内访问不受影响）没有测；第 3 条（CNI、kube-proxy 改指本机）没有做，报告判为无法判定，P2 不能打开。本节只写了“全部满足”与“不满足”两种处置，无法判定时总体设计 4.5 的“目标形态”一句怎样处置，报告给出两种做法，交评审选一。工作假设暂不变（P1），待本 RFC 评审决定（§23“验证后待定的事”第 1 条）。

**决定 A-1**（2026-11-15，[决定记录](../validations/decisions-2026-11-15.md)）：取“现在补测再定”：按本节原四条补测，四条与阈值不改，报告给出的两种做法都不取；补测出结论前工作假设不变（P1），把握中。补测的判定标准与处置见本节末尾；补测已于 2026-11-16 至 11-17 做完，结果见下。

**补测结果**（2026-11-16 至 11-18，[补测报告 S1](../validations/s1-host-provider-supplement.md) 第 2、3 节）：落在预注册第 3 节第二行“任一条不满足”：按本节“不满足”处置，**维持 P1，节点本地代理不提供**，总体设计 4.5 的“目标形态”一句改为“不提供”。把握中。补测没有剩下无法判定的项（两次运行的八次故障都生效，没有用到重做）。四条按所选 CNI（Cilium，§10）取值：

| 条 | 取哪次运行 | 结果 |
|---|---|---|
| 1 | `a1p`（只涉及 kubelet） | 满足：工作节点重入、`kubeadm upgrade node`、工作节点池经重入升到 1.37.2 三次之后，改写结果与 kubeadm 写下的文件都只差 `server`、`tls-server-name` 两行，kubelet 只连本机代理，节点 Ready，观察期里文件不变。`kubeadm upgrade node` 不覆盖工作节点的 `kubelet.conf` |
| 2 | CNI 一项按 `a1cc`，其余按 `a1p` | 满足：没有计划外的 rollout，KubeadmControlPlane 与 kubeadm 没有把改过的对象改回端点；集群没有 kube-proxy，kube-proxy 一项不适用 |
| 3 | `a3c` | 满足：只用 Helm values `k8sServiceHost`、`k8sServicePort` 两项；四台的 cilium-agent 与两台上的 cilium-operator 只连 `127.0.0.1:16443`；新建的 Pod 6–11 s Ready；探测 120 s 允许组最长中断 3 s，重入后 2 s，拒绝组成功 0 个 |
| 4 | `a1cc` | **不满足**：(a) 硬关 VIP 持有者时工作节点 Lease 最大间隔 45.5 s，超过 30 s。后半句满足：(a) 最长中断 2 s、(b) 最长 4 s，拒绝组都是 0 |

- 45.5 s 的成因：工作节点 kubelet 的长连接经本机 HAProxy 落在被关的那台控制面上；HAProxy 在关机后 4 s 把这个后端标为 DOWN，但不断开已建立的会话（原型配置只有 TCP 健康检查）；kubelet 三次续约超时，等自己的 HTTP/2 连接探活判定断线后才换后端。这一成因与 CNI 无关（推断）。
- Calico 一侧（`a3g`、`a1p`）四条的各项测量都满足（第 4 条 (a) 11.9 s；(b) 最长 5 s，等于阈值），其中第 3 条“只用文档写明的配置”一项的依据含推断（见下一条）；按预注册“看所选 CNI”不进结论。推断 Calico 那次只是 kubelet 的连接碰巧不在被关的那台上。
- 这一结局以 §10 的重新评估取“G 不通过”为前提（看到结果之后定的读法，决定 S-1）。若取“G 无法判定”，按预注册先按 Calico（`a1p`）的结果写、标“随 A-3”，落点有条件：Calico 第 3 条“只用文档写明的配置”的依据只写在 Calico eBPF 数据面一页，找到不限于 eBPF 的文档才暂落第一行（P2 作阶段二集群模板的可选项），找不到仍落第二行。
- 对照（不进判定）：P1 下 (a) 的 Lease 最大间隔 24.4 s（`a1p`）、23.5 s（`a1cc`）；(b) 下工作节点 Lease 135.2 s（`a1p`）、133.4 s（`a1cc`）没有续约、Ready 变 Unknown，集群内访问出现 6–14 s 的中断（`a1p`；`a1cc` 到工作节点 Service 的访问在删表后 8–11 s 不通）。
- 主要局限：每种 CNI 只跑一次，每种故障在 P2 上各一次；只在 Ubuntu 24.04、kube-vip ARP 的 VIP、3 + 1、每台 2 vCPU 的环境里做；本机代理是 HAProxy 原型，由脚本装与改写，不是主机 agent。

**决定 S-3**（2026-11-18，[决定记录](../validations/decisions-2026-11-18.md)）：按冻结的文字维持“不提供”（映射第二行）：工作节点经控制面端点访问 apiserver（P1），总体设计 4.5 的“目标形态”改为“不提供”。未采用的是现在打开 HAProxy 的 `shutdown-sessions`、另写标准重测（看到结果之后加规则，与决定 A-1“一次定下”相抵）。**以后重新考虑 P2 的前提**：本机代理在后端失效时断开已建立的会话（看到结果之后的处置，决定 S-3；不改映射）。阶段二另写预注册重测，照决定 A-2 的先例注明“看到结果之后改的方案”。打开 `shutdown-sessions` 能否让 (a) 不超过 30 s，这次没有测。

事实：kubeadm 的 `ControlPlaneKubeletLocalMode` 在 1.35 GA，1.36 起特性门控已移除：新加入的控制面节点上，kubelet 连接本机的 apiserver（附录 A 第 5 条）。所以节点本地代理要解决的只剩工作节点：kubelet、kube-proxy 与 CNI 访问 apiserver 时不经 VIP。

| 候选 | 做法 |
|---|---|
| P1：不用（按补测 S1 与决定 S-3 维持，默认） | 工作节点经控制面端点访问 apiserver |
| P2：本地代理（补测 S1 与决定 S-3 未采用：不提供） | 每台主机上由主机 agent 运行一个四层代理，监听本机回环地址，后端是控制面主机的节点 IP（取自 `HostCluster` 的控制面 Machine 列表，重入时节点 IP 不变）。工作节点的 kubelet kubeconfig、kube-proxy 与 CNI 的 apiserver 地址指向它；hub 的连接 (1) 仍用控制面端点 |

P2 何时可以打开，判定标准（验证 1）：

1. `kubeadm join` 与重入之后，主机 agent 改写的 kubelet kubeconfig 能被确定性地重新改写，或 kubeadm 不覆盖它。
2. KubeadmControlPlane、CABPK 对改写没有冲突（不触发 rollout）。
3. 所选 CNI 能用本地地址访问 apiserver。
4. 关掉一台控制面，工作节点 kubelet 在 30 s（初值）内恢复连接；控制面端点故障时集群内访问不受影响。

全部满足：在阶段二作为集群模板的可选项提供；夜间装机矩阵连续跑过一个次版本周期后再讨论是否改为默认。不满足：维持 P1，总体设计 4.5 的“目标形态”一句改为“不提供”。

补测后按“不满足”处置（第 4 条不满足，见上文“补测结果”与“决定 S-3”）。下面的判定标准段是补测前写定的，原样保留。

**补测的判定标准（2026-11-16 写定，补测前）**。按决定 A-1（“现在补测再定”，[决定记录](../validations/decisions-2026-11-15.md)）；展开的版本是分支 `spike/01-host-provider` 里的 `spikes/01-host-provider/supplement/prereg-A-1.md`。按上面四条原文补测，四条与阈值不改。补写两件事：

- **补测后仍无法判定，视同不满足**，按“不满足”处置。“补测后”指下表的运行做完（含随 §10 改选 Cilium 而重做的部分），无法判定的已重做一次；或按 G-3 到了第 10 周。
- **第 4 条后半句“控制面端点故障”**预先登记两种，两种都要不受影响：(a) 硬关当时持有 VIP 的控制面（同[报告](../validations/01-host-provider.md)第 11.6 节），150 s 后开机；(b) 端点整体不可用：在每台控制面上丢弃发往控制面端点 6443 的全部包，保持 120 s，各台 apiserver 照常运行。“不受影响”沿用 §10 复核标准第 3 条的测法与阈值：从故障开始到结束后 60 s，在没有停机的节点之间每秒探测 Pod 到 Pod、Pod 到 Service，任一次中断不超过 5 s，NetworkPolicy 不符 0 次。故障没有生效的，这一次无法判定，重做一次。

补测的 P2：每台节点（含控制面）都跑本机代理，因为 kube-proxy 的 kubeconfig 是集群共用的 ConfigMap；工作节点 kubelet、kube-proxy 与节点上的 CNI 组件都改指本机代理（跑在 Pod 网络里的组件用不了本机回环地址，不在此列）；CNI 的集群内客户端设不了 TLS 名字，所以集群创建时给 apiserver 证书加备用名 `127.0.0.1`。

| 条 | 补测做什么 | 满足 |
|---|---|---|
| 1 | 工作节点重入一次；控制面经重入升到 1.37.2 后，在工作节点上执行一次 `kubeadm upgrade node`；工作节点池再经重入升级 | 每次之后，改写结果与 kubeadm 写下的文件只差 `server`、`tls-server-name` 两行；kubelet 经本机代理连接；节点 Ready；其余时间这个文件不变 |
| 2 | 改写工作节点 `kubelet.conf`、`kube-proxy` ConfigMap 与 CNI 的 apiserver 地址后观察 600 s；再做控制面与工作节点各一轮重入、经重入升到 1.37.2，每步后观察 180 s | 没有计划外的 Machine 新建或删除，Machine 全部 `UpToDate`；KubeadmControlPlane 与 kubeadm 没有把这些对象改回端点 |
| 3 | 在所选 CNI 上做：CNI 与 kube-proxy 改指本机代理，只用 CNI 文档写明的配置 | 每台节点上 CNI 代理、kube-proxy 与 apiserver 的连接都只经本机代理；新建的 Pod 拿到地址并 Ready，探测的连通与 NetworkPolicy 达到 §10 第 3 条的阈值；重入回来的节点同样如此 |
| 4 | P2 上 (a)、(b) 各一次；P1 上各一次作对照，不参与判定 | (a) 下工作节点 Lease 相邻两次续约的最大间隔不超过 30 s（初值）；(a)、(b) 下都不受影响 |

- 第 3 条看所选 CNI：Calico 与 Cilium 都做，与 §10 的重新评估同批；§10 维持 Calico 时按 Calico 的结果，改选 Cilium 时按 Cilium 的结果，第 2 条的 CNI 一项与第 4 条也在 Cilium 上重做（kube-proxy 一项不适用）。
- 四条全部满足，按上一段“全部满足”处置；任一条不满足，或补测后仍无法判定，按“不满足”处置。

---

## 10. 默认 CNI【已定（决定 A-3；补测 S1）：改选 Cilium，G 组的读法是看到结果之后定的读法（决定 S-1）；复核标准第 3 条已验证 1；第 1、2 条在 Calico nftables 数据面上已补跑，Ubuntu、Rocky 9、Debian 13 上没有出现（决定 A-4；补测 S1），所选 CNI（Cilium）在 Rocky 9、Debian 13 上已补跑，没有出现（决定 S-5；补测 S1 第 5 节）】（Q17）

**现行结论**（2026-12-02 写入；[补测报告 S1](../validations/s1-host-provider-supplement.md) 第 1 节，[决定记录 2026-11-18](../validations/decisions-2026-11-18.md) 的决定 S-1）：**默认 CNI 改选 Cilium（1.20，替代 kube-proxy）**，把握中。补测落在本节末尾结论表的第二行“G 不通过｜C 通过”；G 组落“不通过”是看到结果之后定的读法（决定 S-1）。自建集群的默认 Kubernetes 版本按总体设计 7.1 落到 1.36（2027-06-28 结束支持，早于 1.0）；§8.1 kube-proxy 一行、离线包（§7.1）、CNI 适配层（本节）、清理白名单（§11.2）、装机矩阵（§22.2）随之改；阶段一按 Calico 做的装机 e2e 与离线包返工。原建议 Calico（nftables 数据面，配 kube-proxy 的 nftables 模式），已被取代，原文保留在下面作追溯。所选 CNI 在 Rocky 9、Debian 13 上的完整一轮已按决定 S-5 补跑（补记（2026-12-06））：两种系统都落 S-5 预注册第 3 节第一行“没有出现”，见下文“S-5 补跑的结果”。**验证 1 的结论**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.9 节；保留作追溯）：下文复核标准第 3 条在 Ubuntu 的 nftables 数据面上成立：没有被排空的节点之间连通最长中断 4 s，没有超过 5 s；NetworkPolicy 在节点刚加入（重入或再认领）后 5–6 s 出现过不符，nftables 数据面 10 次加入里 2 次，iptables 数据面 4 次里 1 次，单纯重建 Pod 24 次 0 次。按“出现任一条即重新评估 Cilium”，触发重新评估；评估前默认仍按本节原来的建议（Calico；§23“验证后待定的事”第 3 条）。把握低：只在 Ubuntu、一个集群上看到 3 次；若把刚重入回来的节点仍算作“被排空的节点”，这一次不计，结论变为“维持”。重新评估已做，结论是改选 Cilium，见下文“补测结果（A-3）”。

**验证 1 的结果**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.9 节）：复核标准第 1、2 条在 Ubuntu 的 nftables 数据面上没有出现：装机 3 + 1、控制面 3 → 1 → 3、控制面与工作节点经重入升到 1.37.2 都成功，10 次加入全部成功，清理后没有 kube-proxy 与 calico 的 nft 表。验证 1 时 Rocky 9、Debian 13 没有在 nftables 数据面上跑，Alma 9 没有虚拟机，所以这两条当时无法判定；它们不改变上一段的结论。当时本节的建议不变（默认 Calico，nftables 数据面）；是否、何时在 Rocky 9、Debian 13、Alma 9 上补跑 nftables 数据面的装机矩阵，由决定 A-4 定为现在补两种（§23“验证后待定的事”第 4 条，另见“验证后待评审的建议”第 16 条）。补跑之后（补测 S1 第 4 节）：Calico nftables 数据面上，第 1、2 条在 Rocky 9、Debian 13 上也没有出现，即在 Ubuntu、Rocky 9、Debian 13 上都没有出现；这一句只代表 Calico，不代表所选 CNI（Cilium）的装机。Debian 13 的 nftables 数据面下升级与重入时连通中断 6–8 s，按规则交重新评估。在 Debian 13 上跑了 Cilium 对照（`dc`）：第 1 条出现（最后一环原因不明），第 2 条与连通只跑到第 1 轮、无法判定。NetworkPolicy 的放行只作旁证（Rocky 9 为 0；Debian 13 有 3 次加入、11 个样本）。细节见下文“补测结果（A-4）”与“已知问题（Debian 13）”。Alma 9 不在 A-4 与 S-5 的补跑里：阶段一 F 线每周的 Alma 9 装机 e2e 按所选 CNI（Cilium）与第 1、2 条写断言，出现时交负责人定是否重开 CNI 决定，不自动改回 Calico；负责人定之前所选 CNI 仍是 Cilium（决定记录 2026-11-18“没有单列、按报告现状处理的事”；`prereg-S5.md` 第 3 节；写法按决定 T-5（2026-12-06）统一）。下文“补跑的判定标准”最后一条（Alma 9 一条）里的“触发时重开本节的 CNI 决定”是补跑前写下的，原样保留，按这一句读。

**补跑的判定标准（2026-11-16 写定，补跑前）：第 1、2 条在 Rocky 9、Debian 13 上补跑**。按决定 A-4（“现在补两种”，[决定记录](../validations/decisions-2026-11-15.md)）；展开的版本是分支 `spike/01-host-provider` 里的 `spikes/01-host-provider/supplement/prereg-A-4.md`。标准就是下文复核标准第 1、2 条原文，不改。每种系统按验证 1 的 un 一轮（[报告](../validations/01-host-provider.md)第 11.9 节）的做法跑一轮，先 Rocky 9 后 Debian 13；结果补进上一段，本节标题随之改：

1. 装机 3 + 1：1.36.6，etcd 钉 3.6.11-0，kube-proxy nftables 模式，Calico nftables 数据面；核对每台节点的数据面。
2. 控制面 3 → 1 → 3（再认领 2 次）；缩到 1 时在两台空闲主机上检查残留。
3. 控制面与工作节点经重入升到 1.37.2（重入 4 次）。
4. 对照二：iptables 与 nftables 两种数据面各用 `spec.rollout.after` 重入 4 次。
5. 删除集群后在四台主机上检查残留。全程跑第 3 条的探测，取 Felix 日志。

| 条 | 出现 | 没有出现 |
|---|---|---|
| 1 | 第 1–3 步或第 4 步 nftables 一轮里装机、扩缩或重入失败（IPv4 数据面核对不符算装机失败；因残留失败的归第 2 条），且指不出平台自身的原因，或修正后从快照整轮重跑仍失败 | 都成功；或失败的原因在平台自身，修正后整轮重跑通过 |
| 2 | nftables 数据面下 10 次加入（再认领 2、升级 4、对照二 4）里有一次因残留失败，且残留按名字加进清理清单后整轮重跑仍失败 | 10 次都成功；或失败的残留加进清理清单后整轮重跑通过（名字写进 §11.2，注明适用的数据面） |

- 指不出原因的失败，或重跑时不再出现、原因不明的失败，都按“出现”计。每种系统整轮重跑不超过 2 次。
- 某种系统因环境原因跑不完：记为无法判定，按 G-3 补跑，不晚于第 10 周；补跑前不影响第 3 条触发的重新评估。
- 出现第 1 或第 2 条：按本节规则同样算触发，交给本节末尾的重新评估（在那种系统上跑 Cilium 再定）。第 3 条的探测结果作为数据交给重新评估：nftables 数据面下连通超过 5 s 同样处理，NetworkPolicy 的放行只作记录。
- Alma 9 不在这次补跑里，交阶段一 F 线每周的 Alma 9 装机 e2e，仍按第 1、2 条判；触发时重开本节的 CNI 决定。Rocky 9 只能当 Alma 9 的近似参考（推断：同为 EL9）。

**决定 A-3、A-4**（2026-11-15，[决定记录](../validations/decisions-2026-11-15.md)）：A-3 取“现在评估”：按复核标准的触发规则重新评估 Cilium，同批验证 Calico 加启动污点门禁，评估期间默认仍按本节原来的建议（Calico），把握高；补测的判定标准与结果处置见本节末尾，评估已于 2026-11-16 做完，结果见下。A-4 取“现在补两种”：复核标准第 1、2 条在 Rocky 9、Debian 13 上各补跑一轮，标准不改，把握中；补跑的判定标准与 Alma 9 的处置见本节第二段之后，补跑已于 2026-11-17 做完，结果见下。

**补测结果（A-3）**（2026-11-16 至 11-18，[补测报告 S1](../validations/s1-host-provider-supplement.md) 第 1 节）：落在预注册第 3 节（即本节末尾的结论表）第二行“G 不通过｜C 通过”：**改选 Cilium（1.20，替代 kube-proxy）**（看到结果之后定的读法，决定 S-1），把握中。环境：Ubuntu 24.04，3 控制面 + 1 工作节点，Kubernetes v1.36.6，etcd 钉 3.6.11-0，每组从干净主机装起。

| 组 | 判定 | 逐条结果 |
|---|---|---|
| C（Cilium 1.20.4，替代 kube-proxy，VXLAN，无门禁） | **通过** | 第 1–5 条都满足：有效加入 18 次，都成功；最长中断 4 s（Pod 到 Pod 3 s，Pod 到 Service 4 s）；拒绝组成功的样本 0 个；策略余量全为正（最小 +18.5 s、中位 +28.7 s、最大 +56.1 s） |
| G（Calico v3.33.0 加启动污点门禁） | **不通过**（看到结果之后定的读法，决定 S-1） | 第 3 条不满足：最长中断 12 s，其中 7 s 是源节点没有样本的空档；去掉含空档的两段，13:33:42 一段仍有 7 s。第 6 条不满足：kubeadm v1.36.6 控制面 join 不按 `nodeRegistration.taints` 登记 Node，20 次控制面加入的“节点登记时已带污点”都不成立，属上游行为使门禁做不到。第 1、2、4、5 条满足；26 次加入 0 个放行样本 |
| B（Calico，无门禁，对照） | 复现，机理对得上 | 18 次加入里 4 次有放行、共 9 个样本，都在 Felix 首次写完数据面的那一秒，都落在余量不为正的加入上 |
| C′ | 没有跑 | 只在 G、C 都不通过时跑 |

- 改选不是因为 Calico 加门禁仍有放行：G 组 26 次加入 0 个放行样本。改选由第 3 条（原因没有查清的节点停顿，5 s 阈值对它敏感）与第 6 条（控制面 join 不按 `taints` 登记是上游行为）触发。
- 有效加入的口径：G 组按预注册 2.3（门禁生效是有效加入的条件）只有 6 次，全是工作节点；读成不含门禁为 26 次，其中两轮是按 2.3 计数触发的加跑，一贯按不含门禁读只有前 18 次，第 3、6 条照样不满足。本节末尾的判定标准段没有给有效加入下定义。
- C 组的把握：0/18 时每次加入出现放行的概率的单侧 95% 上限约 15.3%；第 3 条最长 4 s，离 5 s 阈值近（试运行正好 5 s）。C 组 22 个 Node 都在登记后被 cilium-operator 加上 `node.cilium.io/agent-not-ready` 污点，agent 就绪后去掉；chart 默认 agent 就绪后才写 CNI 配置。即 Cilium 默认带一道与门禁同类的机制（推断：放行没有出现与这两点有关）。
- 与第 1、2 条补跑的关系：补跑在 Debian 13 上触发了 Cilium 对照 `dc`，对照第 1 条出现，按本节末尾“否则维持上表的结论，那种系统上的问题记为已知问题”，改选 Cilium 的结论**定稿**，Debian 13 的问题见下文“已知问题”。
- 主要局限：只在 Ubuntu 24.04、一个集群、每组一次；节点 2 vCPU，服务器负载均值 11–12；Rocky 9 上没有 Cilium 的数据，Debian 13 上只有 `dc` 一次、没有跑完（A-3 当时；补记（2026-12-06）：之后决定 S-5 的补跑在 Rocky 9、Debian 13 上各做了一次计数运行，都没有出现，见下文“S-5 补跑的结果”）。

**决定 S-1**（2026-11-18，[决定记录](../validations/decisions-2026-11-18.md)）：G 组取“不通过”，即改选 Cilium（1.20，替代 kube-proxy）。这是看到结果之后定的读法（决定 S-1）：计数前冻结的文字两种读法都有依据（预注册 2.3 与 2.5 末读作“无法判定”：G 只有 6 次有效加入，不足 14 次；2.2、2.5 第 3 条与方法冻结 8.4 读作“不通过”：机制做不到按第 6 条不满足计，第 3 条按整段测量），没有写哪个优先，取舍是计数之后做的。未采用的是取“无法判定”：CNI 不定稿，Calico + nftables 仍是工作假设，G 组按 G-3 补跑；但现在的门禁机制下控制面加入永远不算有效，补跑也凑不够 14 次。§9.5 的节点本地代理随之落第二行（不提供）。目标客户是否要求 Cilium 或 eBPF 可观测能力仍是“暂不清楚”，本结论只按测量规则得出。

**补测结果（A-4）**（2026-11-16 至 11-18，[补测报告 S1](../validations/s1-host-provider-supplement.md) 第 4 节）：Calico nftables 数据面一侧落在预注册第 3 节第一行“两种系统都没有出现”：复核标准第 1、2 条在 Rocky 9（运行 `rn`）、Debian 13（运行 `dn`）上都**没有出现**，把握中。两种系统的装机 3 + 1、控制面 3 → 1 → 3、经重入升到 1.37.2、对照二都成功；nftables 数据面下各 10 次加入都成功；清理后没有 kube-proxy 与 calico 的 nft 表。

| 系统 | 第 1 条 | 第 2 条 | nftables 数据面下连通超过 5 s | NetworkPolicy 放行（旁证） |
|---|---|---|---|---|
| Rocky 9（Calico，`rn`） | 没有出现 | 没有出现 | 没有（最长 3 s） | 0 |
| Debian 13（Calico，`dn`） | 没有出现 | 没有出现 | 有：升级一段 8 s，nftables 一轮 6 s | 11 个样本，3 次加入 |
| Debian 13（Cilium 对照，`dc`） | **出现** | 无法判定（只跑到第 1 轮） | 无法判定（到停下为止 5 s） | 0 |

- Debian 13 的连通：nftables 数据面下升级与重入时，没有被排空的节点之间中断 6–8 s；某台节点一时既不发也不应，有的段含源节点探测的空档，原因没有查清。按“连通超过 5 s 与‘出现’同样处理”，在 Debian 13 上跑了 Cilium 对照 `dc`。Rocky 9 没有触发，没有跑对照。
- Cilium 对照 `dc`（1.20.4，替代 kube-proxy，VXLAN，计划 10 次加入）：一次控制面重入失败，第 1 条出现；作业在第 1 轮停下，只跑了 4 次加入，第 2 条与连通无法判定。经过与原因见下文“已知问题”。Cilium 一侧把握低（这是 `dc` 一次的把握；S-5 补跑的把握见下文“S-5 补跑的结果”）。
- NetworkPolicy 的放行只作旁证：Debian 13 的 11 个样本都在 Felix 首次写完数据面的那一秒前后，nftables 数据面 10 次加入里 2 次、iptables 数据面 4 次里 1 次，与 Ubuntu 的 un 一轮相同；其中一处落在余量为正（+0.05 s）的加入上（按 Pod IP 访问时，余量很小挡不住放行）。
- 映射第一行是按 Calico 写的；重新评估已改选 Cilium（看到结果之后定的读法，决定 S-1），所以这里按 Calico、Cilium 分开写，不写成“所选 CNI 在这两种系统上第 1、2 条没有出现”。这是偏离映射第一行字面的写法（补测 S1 第 4.9 节第 14 条；决定记录 2026-11-18“没有单列、按报告现状处理的事”）。
- 主要局限：每种系统一个集群、一轮；Rocky 只有 9.8，Debian 只有 13.7；只看 IPv4；节点 2 vCPU，嵌套虚拟化。

**决定 S-5**（2026-11-18，[决定记录](../validations/decisions-2026-11-18.md)）：所选 CNI（Cilium）在 Rocky 9 与 Debian 13 上各补跑完整的一轮，先写定标准并冻结；`dc` 的“出现”照记，新一轮另记。未采用的是交阶段一 F 线装机 e2e、`dc` 不重跑，或按 RFC 文本把 `dc` 认作环境原因。所选 CNI 自己在一级系统上出问题时交负责人，不自动改回 Calico（决定记录“没有单列、按报告现状处理的事”）。

**S-5 补跑的结果**（补记（2026-12-06）；补跑在 2026-12-06（验证服务器的 UTC 日期），[补测报告 S1](../validations/s1-host-provider-supplement.md) 第 5 节）：判定文本是分支 `spike/01-host-provider` 里的 `spikes/01-host-provider/supplement/prereg-S5.md`，本文不另写摘要段。预注册第 2、3 节在 `13114f6` 写定（2026-11-18，计数运行前，之后没有改）；第 8 节方法冻结 `23fb51a`（2026-12-06 06:51:21 UTC，早于第一次计数运行 `rc` 的 apply 07:05:11 UTC）；结果 `9000bb3`（`rc`）、`ed9f65c`（`dc2`）；这些提交只在本地分支。两种系统各做了一次计数运行，都落预注册第 3 节第一行“没有出现”：**Cilium（1.20.4，替代 kube-proxy，VXLAN）在 Rocky 9、Debian 13 上第 1、2 条都没有出现，连通最长中断 Rocky 9 为 2 s（Pod 2 s、Service 2 s），Debian 13 为 4 s（Pod 4 s、Service 4 s），不超过 5 s。** 把握中（补测 S1 的作者看到结果之后定的档，负责人 2026-12-06 认可（决定 T-6）；依据见补测 S1 第 5.7 节）。

| 系统 | 第 1 条 | 第 2 条 | 连通（T0–T1 整段最长中断，Pod / Service） | 合起来 | 计数运行 / 整轮重跑 | 被归“服务器”的 |
|---|---|---|---|---|---|---|
| Rocky 9（Cilium，`rc`，Rocky Linux 9.8） | 没有出现 | 没有出现 | ≤ 5 s（2 / 2 s） | **没有出现** | 1 / 0 | 没有 |
| Debian 13（Cilium，`dc2`，Debian 13.7） | 没有出现 | 没有出现 | ≤ 5 s（4 / 4 s） | **没有出现** | 1 / 0 | 没有 |

- 做了什么：每种系统 3 控制面 + 1 工作节点，Kubernetes 1.36.6，etcd 3.6.11-0，按原型的清理第 4 版清理。镜像再导入并按 digest 核对、装机 3 + 1、控制面 3 → 1 → 3（再认领 2 次）、`spec.rollout.after` 2 轮，各步都成功，没有等待超时；预注册 2.3 的数据面核对都符合（没有 kube-proxy 的 DaemonSet 与 ConfigMap，节点的 nft 表里没有 kube-proxy 表，四个 cilium-agent 都是 `KubeProxyReplacement: True`、`Routing: Network: Tunnel [vxlan]`）；10 次加入（再认领 2、控制面重入 6、工作节点重入 2）都成功，hostcheck 看到的残留（控制面 VIP；Rocky 9 另有已停止的 Pod 沙箱）没有使加入失败（§11.2）。不做 1.37 升级与数据面切换（Cilium 1.20.4 不测 1.37）。
- 整轮重跑与归类（照预注册第 3 节第一行）：两种系统整轮重跑都是 0 次（`rcr1`、`rcr2`、`dc2r1`、`dc2r2` 都没有用）；没有失败，也没有超过 5 s 的中断，没有要按预注册 2.5 归类的；被归“服务器”的失败与超过 5 s 的中断没有，逐条列出的一栏为空；按预注册 2.4 认出的节点停顿 0 次。“有宿主侧证据的失败与长中断归‘服务器’、原样整轮重跑”这条豁免这次没有用到；这条豁免 A-3 的 C 组与 Calico 各组没有（对照 `dc` 同样没有，停顿都照计；预注册第 4 节）。
- 试运行（不计数，不计入任何一种系统）：Rocky 9 `rct`（2026-11-18）、Debian 13 `dct`（2026-12-06，不装集群，只核对 2.4 的记录项）。里面没有不能归原型脚本的失败或超过 5 s 的中断，所以第一行要并列写的这一项是“没有”：`rct` 各步都成功，最长中断 2 s，停顿 0 次，它的 `finish` 里摘录脚本 `s5_extract.py` 报错停下，是原型脚本的错误，不是所测系统的失败；`dct` 没有装集群，没有失败或中断可报。
- 计数之后按预注册第 7 节取了读法的一处：`dc2` 在 T1（08:34:25 UTC）处有一段失败没有结束。截在 T1 读，是 1 个失败样本，不成一段中断；延到下一次成功读，是 1 s。两种读法下整段最长中断都是 4 s，都落第一行，照落。这一处是计数之后发现的，预注册修改记录里的这一行在对抗式复核指出后补记（分支提交 `161b29c`）。
- NetworkPolicy 只作旁证：两种系统拒绝组成功的样本都是 0 个；10 次有效加入的策略余量都为正（最小 Rocky 9 +17.472 s、Debian 13 +21.203 s）。
- Debian 13 落第一行：`dc` 的“出现”不改，不计入 Debian 13 的结果，作为一次没有复现的已知问题记进本节（下文“已知问题（Debian 13）”第 2 条）：原因不明，不一定与所选 CNI 有关，两种推断都写（决定 S-5）。按预注册第 4 节的检出力（每种系统 8 次控制面加入；每次出这种失败的概率 q = 0.3、0.2、0.1 时，8 次全不出现约 5.8%、16.8%、43.0%），不写成已排除。
- 两种系统都落第一行：§23“验证后待定的事”第 4 条对 Cilium 在 Rocky 9、Debian 13 改“已定”，Alma 9 仍在阶段一 F 线每周的装机 e2e 里判（按所选 CNI 与第 1、2 条写断言，出现时交负责人，不自动改回 Calico；Rocky 9 只能当 Alma 9 的近似参考，推断：同为 EL9）。这一结局不改 A-3 的结论（改选 Cilium；看到结果之后定的读法，决定 S-1），也不改 A-4 对 Calico 的结论；所选 CNI 没有出现，没有要交负责人重开 CNI 决定的事。
- 主要局限：每种系统一个集群、一轮，偶发的问题看不全；Debian 13 的连通最长 4 s，离 5 s 阈值近；Rocky 9 的节点上 PSI 取不到；两次计数运行都没有节点停顿，预注册 2.5 的归类与豁免没有被真实数据走到；节点 2 vCPU，嵌套虚拟化；只看 IPv4。
- 前情（照留）：第一个占用期（到 2026-11-26）里，2026-11-18 只做完 Rocky 9 的试运行 `rct`，之后流程中断，方法冻结与计数运行都没有做，2026-12-02 两种系统按预注册记无法判定（第 3 节第三行）；这一判定已由按决定 G-3 的补跑接替。补跑的依据是负责人 2026-12-02 的答复“现在补跑”（预注册修改记录 `50c76d1`，早于补跑对服务器做的任何改变状态的操作）；过期之后占用期的读法由执行方在第一次计数运行前拟定、负责人 2026-12-06 确认（`3643f6e`），它补的是过期之后的空白，没有影响落行（补测 S1 第 5.2、5.10 节）。补测 S1 第 5 节 2026-12-06 经另一人对抗式复核（9 条，没有推翻判词）。

**已知问题（Debian 13）**（补测 S1 第 4.6 节，按本节末尾“那种系统上的问题记为已知问题”）：

1. Calico nftables 数据面下，升级与重入时没有被排空的节点之间连通中断 6–8 s：某台节点一时既不发也不应，有的段含源节点探测的空档，原因没有查清。
2. Cilium 对照（`dc`）上一次控制面重入失败，原因不明，不一定与所选 CNI 有关（决定 S-5）。经过：控制面按 `maxSurge: 0` 重入时只剩两个 etcd 投票成员（§11.3 第 7 条的风险窗口），刚重入回来的一台一时停顿，加 learner 时 etcd 失去多数；kubeadm v1.36.6 的 `join` 取成员表只试一次、2 s 超时即退出，重入失败；原型 provider（k0smotron）不重置就重试，Machine 卡住。那台为什么停顿分不清，两种推断都写：那时它的 cilium-agent 正在编译 BPF 模板，可能是编译拖慢了节点（推断）；也可能是本环境里 Calico、Cilium 下都见过的节点停顿，更像虚拟机停顿（推断；两票窗口里同样的编译做过一次没有出事，不编译时这台也反复停顿）。前一半（两个投票成员的窗口里任一台短暂停顿，即可让 kubeadm 在取成员表一步失败）与 CNI 无关。不是 NetworkPolicy 的问题。按预注册“指不出原因的失败……按‘出现’计”记“出现”，没有整轮重跑。控制面节点要不要更多 CPU，这次的数据定不下来。补记（2026-12-06；补测 S1 第 5.7、5.11 节；决定 S-5）：S-5 在 Debian 13 上的计数运行 `dc2`（8 次控制面加入）没有复现，也没有看到 `dc` 那样的停顿；按 S-5 预注册第 3 节第一行，这件记为一次没有复现的已知问题，`dc` 的起因仍分不清，两种推断照上面写；按预注册第 4 节的检出力（q = 0.3、0.2、0.1 时 8 次全不出现约 5.8%、16.8%、43.0%），不写成已排除。

候选是 Calico 与 Cilium（总体设计第 8 节决策 21）；Kube-OVN 只用于虚拟化场景，不参与。

| 标准 | Calico 3.33 | Cilium 1.20.4 | 依据 |
|---|---|---|---|
| 测试过的 Kubernetes 版本 | 1.35、1.36、1.37 | 1.33–1.36；稳定分支在维护期内一般不改所测的 Kubernetes 版本 | 附录 A 第 14、15 条 |
| 按总体设计 7.1 的规则得出的自建集群默认版本 | 1.37 | 1.36（2027-06-28 结束支持，早于 1.0） | 同上；总体设计 7.1 |
| 与 kube-proxy nftables 模式的配合 | 支持；另有 nftables 数据面，要求内核 ≥ 5.13、nft ≥ 1.0.1，且 kube-proxy 同为 nftables | 本轮在其系统要求与 kube-proxy 替代文档里没有查到 nftables 的说明；通常以 eBPF 替代 kube-proxy。补测重查系统要求、kube-proxy 替代、兼容性三份文档，nftables 的字样 0 处，仍为“未查到说明” | 附录 A 第 14、15 条；补测 S1 第 1.5 节 |
| 内核下限 | nftables 数据面 5.13；eBPF 数据面 5.10 且需 BTF | 5.10；系统要求另列 `CONFIG_DEBUG_INFO_BTF` 等内核配置（2026-12-06 核对）。预检 K-02 按 5.10 取（决定 T-2（2026-12-06）） | 附录 A 第 14、30 条；调研 05 |
| 执行 NetworkPolicy（总体设计 4.1 的安装前提） | 是 | 是（兼容页列出 `networking.k8s.io/v1` 的 NetworkPolicy） | 调研 05 建议 7 把两者同列为候选；附录 A 第 15 条 |
| 捆绑的其他组件 | 3.33 捆绑 Envoy Gateway v1.9.1 与 Gateway API CRD v1.6.1，须关闭（总体设计 7.5） | 自带 Gateway API 实现；L2 宣告仍为 Beta | 调研 05 |
| 已有集群能否改用 | 文档写明已用其他 CNI 的集群不能迁到 Calico（补测没有重查） | 能，有文档（原为“未查”）：运行中的集群可逐节点迁到 Cilium（双覆盖网络），要求另一段 Cluster CIDR、cluster-pool IPAM、不同的封装协议或端口、原 CNI 走 Linux 路由栈；迁移期间 Cilium 的 NetworkPolicy 执行要关掉；没有测过从已有 NetworkPolicy 提供方迁移、BGP 路由等 | 附录 A 第 14 条；补测 S1 第 1.5 节（Cilium v1.20.4 源码树里的文档） |
| 镜像数量与离线包体积 | 清单引用 3 个镜像，linux/amd64 合计 241.4 MiB（calico 89.8、node 134.4、third-party-cni-plugins 17.2）（原为“未核实”） | 默认渲染引用 3 个镜像，合计 354.1 MiB（cilium 244.2、operator-generic 35.2、cilium-envoy 74.7）；hubble-relay 不用。chart 默认开着 Hubble 与独立的 cilium-envoy DaemonSet（原为“未核实”） | 补测 S1 第 1.5 节（containerd 里的内容大小） |

上表“未核实”“未查”的几行已在补测里补齐（纸面，只记录，不进结论表）。

**结论（补测 S1 第 1 节；看到结果之后定的读法，决定 S-1）：默认 Cilium 1.20，替代 kube-proxy（不装 kube-proxy）。** 补测所测、结论所依据的形态是 1.20.4、VXLAN 隧道、Helm values 只设 prereg-A-3 2.1 列的几项（见下文“CNI 适配层按所选 CNI（Cilium）重列”）。依据是本节末尾的结论表第二行，不是下面原建议的三条理由。随之要付的代价（结论表第二行与末尾第一条说明）：

1. 自建集群的默认版本按 7.1 落到 1.36（2027-06-28 结束支持，早于 1.0）。
2. kube-proxy 改由 Cilium 替代（§8.1）。
3. 离线包（§7.1）、CNI 适配层（本节）、清理白名单（§11.2）、装机矩阵（§22.2）随之改；阶段一按 Calico 做的装机 e2e 与离线包返工。

**1.0 的集群模板只带 Cilium**（决定 T-4（2026-12-06），[决定记录 2026-12-06](../validations/decisions-2026-12-06.md)）。原建议第 3 条里“只放一个 CNI 进 1.0 的模板”的做法没有被补测与决定改动。Calico 的去留映射没有写：本节末尾结论表第一行“维持本节的建议”即下面的原建议，含“Cilium 不进 1.0 的集群模板”，展开的版本 `prereg-A-3.md` 第 3 节第一行写明了这一句；第二行只写改选 Cilium（看到结果之后定的读法，决定 S-1）与随之的返工，没有写 Calico 的去留。这一点原交评审（§24 第 3 条），按负责人 2026-12-06 的授权现定为：

- 阶段一的固定内置组件清单与阶段二起的集群模板（§18）只有一个 `CNI` 条目，取 Cilium（替代 kube-proxy；现基线 1.20，版本随版本元组，总体设计 7.5、10.4）。Calico 不进 1.0 的集群模板、离线包（§7.1）与装机矩阵 e2e（§22.2）。
- 本节的 CNI 适配层与 §18 组件清单的 `CNI` 类别照旧保留，1.0 里只有 Cilium 一种实现。
- 纳管集群与用 Helm 装在已有集群上的 hub，CNI 照旧由用户决定；总体设计 4.1 的安装前提（执行 NetworkPolicy）不变。`matrctl` 用同一离线包引导的 hub 随之也装 Cilium（§17.2 第 7 步）。
- §24 第 3 条原留给评审的前两点（可选 1.37 一档与跨次版本的升级路径、“上一个次版本”一档）在 Cilium 上回答，不靠另加 Calico 模板。这两点已定（决定 H-2），见下文“对版本基线的影响”。
- 1.0 之后有需求时，Calico（或别的 CNI）作为可选模板另行评估：先写定它自己的装机矩阵与复核标准，再测。至少要回答三件事：① 节点刚加入后的 NetworkPolicy 放行与门禁：补测里不加门禁的 B 组复现了放行，G 组的启动污点门禁在 kubeadm v1.36.6 的控制面 join 上做不到（上文“补测结果（A-3）”）；② kube-proxy：Calico 的 nftables 数据面要求 kube-proxy 同为 nftables 模式（附录 A 第 14 条），Calico 模板要把 kube-proxy 带回基线，§8.1、离线包与预检都要按模板分开写；③ 零外联：Calico 默认开着使用情况上报，做零外联断言之前要先关（补测 S1 第 1.7 节）。
- A-4 对 Calico nftables 数据面的结论作为记录保留，可作另行评估的输入，不单独作为 Calico 进模板的依据。所选 CNI 出问题时照下文“复核标准的现状”交负责人；负责人重开 CNI 决定时，Calico 同样走上面的另行评估，不直接回到模板。
- 这是映射没有写到的空白处的设计取舍，不改事先写的映射或读法。

**原建议（验证 1 之前写下；补测后被上面的结论取代，保留作追溯）：默认 Calico，nftables 数据面，配 kube-proxy 的 nftables 模式；Cilium 不进 1.0 的集群模板。** 当时的理由：

1. 测试范围决定默认版本。按 7.1 的规则，默认版本是“所选 CNI 稳定版测试范围内的最新次版本”。选 Cilium，默认版本现在是 1.36，而它在 1.0 之前结束支持；Cilium 稳定分支在维护期内一般不扩展测试版本，默认版本要等它的下一个次版本才能前移。选 Calico，现在就是 1.37。
2. 与总体设计 4.5 已定的“kube-proxy 用 nftables 模式”直接吻合，不需要替换 kube-proxy。
3. 已有集群不能迁到 Calico，CNI 实际上是按集群不可变的；只放一个 CNI 进 1.0 的模板，装机矩阵与重入测试不翻倍。

原建议的代价（补测后随原建议不再适用）：Calico 3.33 捆绑的流量网关组件要显式关闭；它的安装方式（operator 或清单）对离线与重入清理的影响没有核实，在验证 1 的装机矩阵里定（验证 1 只用了清单式安装，没有定，见 §23）。

**对版本基线的影响**（补测 S1 第 1 节与决定 S-1 之后；看到结果之后定的读法，决定 S-1）。按 7.1 的规则，默认版本是所选 CNI 稳定版测试范围内的最新次版本：Cilium 1.20.4 的测试范围是 1.33–1.36（附录 A 第 15 条），默认版本落到 1.36（2027-06-28 结束支持，早于 1.0）。可选版本（Cluster API 已支持的最新次版本）仍是 1.37，默认与可选不再重合（可选一档后来按决定 H-2 不设，见下面第一点）。Cilium 稳定分支在维护期内一般不扩展测试版本，默认版本要等它的下一个次版本才能前移（原理由第 1 条；调研 10）。§8.2 候选 A 的钉住对按默认版本新建的集群同样适用。映射与决定没有写到、原留给评审的两点（§24 第 3 条），2026-12-06 已定（决定 H-2）：

- Cilium 1.20.4 不测 1.37，补测里所选 CNI（Cilium）的各组（`a3c`、`a1cc`、`dc`）没有做 1.36 → 1.37 升级，改用 `spec.rollout.after` 触发重入。可选一档（1.37）与 §22.2 的跨次版本升级路径在所选 CNI 上怎样做，没有写定。**已定（决定 H-2）**：自建集群只用所选 CNI 稳定版测试范围内的次版本。不设可选一档：默认已是这个范围内的最新次版本，可选若也限在范围内就不会高于默认，不限就是在没测过的组合上新建集群；所以新建自建集群只用默认（现在 1.36），Cluster API 支持而所选 CNI 没测的 1.37 不随包。跨次版本升级的起点与目标都在这个范围内，升级过程中运行的组合也在其内：目标元组里所选 CNI 换次版本时，先升 CNI，新的 CNI 版本要同时覆盖起点与目标版本，再改控制面版本（§12.1、§17.4）。§22.2 的“升级”路径现在是 1.35 → 1.36（Cilium 1.20.4 测 1.33–1.36，附录 A 第 15 条；Cluster API v1.14 支持 1.31–1.37，附录 A 第 28 条）；所选 CNI 的下一个次版本把 1.37 纳入测试范围、默认前移之后，1.36 → 1.37 才进矩阵（开发分支现在测 1.34–1.37，附录 A 第 29 条）。`matrctl` 引导的 hub 用同一离线包与同一 CNI，Kubernetes 版本同样以所选 CNI 的测试范围为界，取自建集群的默认版本；用 Helm 装在已有集群上的 hub 不受影响，照总体设计 7.1 hub 一行。不在测试范围外的版本上跑，也不为凑版本另加 CNI 模板（同决定 T-1 第 (2) 点、决定 T-4）。这是映射没有写到的空白处的设计取舍。
- 下面原写法里的“上一个次版本”一档，前提是默认与可选同为 1.37。这一前提不再成立，这一档是否保留没有写定（§25 第 37 条）；定下之前 §7.1 的打包分档不改。**已定（决定 H-2）**：保留，前提改为“默认的前一个次版本，在所选 CNI 稳定版的测试范围内”，现在是 1.35。用途：默认前移之后，没升级的已有集群的扩缩、修复、回滚（§12.6 R-a 按旧版本重入时要用旧版本的主机二进制与系统镜像）与升级起点；§22.2 的起点集群。默认不能新建；e2e 由平台管理员显式打开后用它建起点集群。首发时没有 1.35 的已有集群（总体设计 7.1 表后第一条；决定 T-1），这一档只作 e2e 的起点，不开放新建生产集群。§7.1 按默认与上一个次版本两档打包。

原写法（建议 Calico 时写下；补测 S1 与决定 S-1 之后不再适用，保留作追溯）：按 7.1 的规则，选 Calico 后默认版本（Calico 测试范围内的最新次版本）与可选版本（Cluster API 已支持的最新次版本）同为 1.37。两者重合期间，可新建的次版本只有一个。而 11.1 第 1 项与 §22.2 的升级路径要从 1.36 起跑，已有的 1.36 集群也要能升级。所以本文建议版本元组另设一档“上一个次版本”（当前 1.36）：只用作已有集群的升级起点与 e2e 的起点，默认不能用来新建集群，平台管理员显式打开后可以（e2e 用它建起点集群）。主机二进制与系统镜像按这三档打包（§7.1）。这一档要写进总体设计 7.1（§25 第 37 条）。默认为 1.37 时，§8.2 候选 A 只影响已有的 1.36 集群。

**复核标准**（验证 1 的装机矩阵里同时跑 Calico 的 nftables 数据面；出现任一条即重新评估 Cilium，不退回 iptables 模式而不改总体设计 4.5）：

1. 任一一级系统（Ubuntu 24.04、Rocky 9、Alma 9、Debian 13）上装机或扩缩失败，且不是平台自身的问题。
2. 同机重置重入后，残留的接口、规则或目录使重新加入失败，且清理清单不能覆盖。
3. 1.36 → 1.37 的升级期间，在没有被排空的节点之间每秒探测一次 Pod 到 Pod 与 Pod 到 Service 的连通，任一次中断超过 5 s（初值）；或 NetworkPolicy 的预期结果（允许与拒绝各一组）出现一次不符。

复核标准的现状（2026-12-02；所选 CNI 一侧补记 2026-12-06）：

| 条 | Calico nftables 数据面（原建议） | 所选 CNI（Cilium 1.20.4，替代 kube-proxy） |
|---|---|---|
| 1、2 | Ubuntu（验证 1）、Rocky 9、Debian 13（补测 S1 第 4 节）上没有出现 | Ubuntu 上 C 组第 1、2 条满足（补测 S1 第 1.5 节）；Rocky 9（`rc`）、Debian 13（`dc2`）的完整一轮没有出现（补记（2026-12-06），补测 S1 第 5 节；决定 S-5）；Debian 13 的对照 `dc` 第 1 条出现一次，原因不明，第 2 条无法判定，记为一次没有复现的已知问题 |
| 3 | Ubuntu 上成立（验证 1），触发重新评估 | 重新评估里 C 组最长中断 4 s、拒绝组成功的样本 0 个（Ubuntu，在 1.36.6 上用 `spec.rollout.after` 重入，没有做 1.36 → 1.37 升级）。S-5 的计数运行（补记（2026-12-06））：T0–T1 整段最长中断 Rocky 9 为 2 s、Debian 13 为 4 s，拒绝组成功的样本 0 个（T0–T1 含扩缩与 `spec.rollout.after` 2 轮，在 1.36.6 上，没有做 1.36 → 1.37 升级） |

- Alma 9 不在两轮补测里，也不在 S-5 的补跑里：阶段一 F 线每周的 Alma 9 装机 e2e 按所选 CNI（Cilium）与第 1、2 条写断言，出现时交负责人，不自动改回 Calico。Rocky 9 只能当 Alma 9 的近似参考（推断：同为 EL9）。
- 所选 CNI 自己在一级系统上出现第 1、2 条时，是否重开 CNI 决定交负责人，不自动改回 Calico；负责人定之前所选 CNI 仍是 Cilium（决定记录 2026-11-18“没有单列、按报告现状处理的事”；`prereg-S5.md` 第 3 节）。

结论写进总体设计第 8 节决策 21 与 7.1、7.5（§25 第 20、37、38 条）。CNI 适配层为所选 CNI 提供：内核下限（K-02，与版本元组里其他组件的下限取高者）、所需内核模块与 sysctl（K-04、K-05）、宿主二进制（S-01）、端口清单（N-06）、主机上会留下的接口与规则的名字（§11.2）、NetworkManager 不受管接口的模式（C-04）。内核下限与宿主二进制两项按决定 T-2（2026-12-06）加入。另有一项约束（决定 H-6，§23 待评审第 17 条）：Cilium 自带的两道加入时机制保持 chart 的默认，不在 values 里关掉：agent 就绪后才写 CNI 配置（`write-cni-conf-when-ready`），以及 `node.cilium.io/agent-not-ready` 污点（补测 S1 第 1.5 节：C 组 22 个 Node 都看到；第 5.6 节：S-5 的 20 次加入都看到）。新加入节点上不另设平台的门禁；要改这两项，先按本节复核标准重测。这两道机制不等于排除放行：放行没有出现与它们有关是推断（本节“补测结果（A-3）”C 组的把握）。

**CNI 适配层按所选 CNI（Cilium）重列**（补测 S1 第 1.7 节）。下表只取补测的预注册（`prereg-A-3.md` 2.1、8.2、8.3）、补测 S1 第 1 节、本文与调研记录里已有的事实；它们没有写到的标“待核对”，不补。宿主二进制、内核与内核模块、端口三行 2026-12-06 按决定 T-2 改写，依据是附录 A 第 30、31 条。

| 项 | Cilium 1.20.4（替代 kube-proxy，VXLAN 隧道） | 出处 |
|---|---|---|
| 版本与模式 | 1.20.4；替代 kube-proxy，不配 kube-proxy 的 nftables 模式（没有查到说明的组合，不交付）；`routingMode: tunnel`、`tunnelProtocol: vxlan` | `prereg-A-3.md` 2.1 |
| 安装的配置 | Helm chart 1.20.4 只设 prereg-A-3 2.1 列的几项，其余取 chart 默认值：`kubeProxyReplacement: true`；`k8sServiceHost`、`k8sServicePort`（控制面端点，替代 kube-proxy 时必填）；`ipam.operator.clusterPoolIPv4PodCIDRList`（集群的 Pod 网段）；`routingMode`、`tunnelProtocol`（与默认值相同，显式写出）。kubeadm 不装 kube-proxy（§8.1）。补测用 `helm template` 渲染成清单后 apply；产品里的安装方式随实现写定 | `prereg-A-3.md` 2.1、8.2 |
| 镜像（§7.1、§7.4） | 三个，按 digest 钉住：`cilium`、`operator-generic`、`cilium-envoy`，linux/amd64 合计 354.1 MiB；`hubble-relay` 不用。补测的导入做法下（归档里只有 tag 名），导入后要给每个镜像另打一个 `<仓库>@<digest>` 的名字，否则 CRI 按 digest 查不到本地镜像，kubelet 会向外拉取；产品的落盘导入（§7.4）是否有同样的问题，随实现核对 | `prereg-A-3.md` 8.2；补测 S1 第 1.5 节 |
| 宿主二进制（S-01） | 不要求宿主上的用户态工具：以容器镜像运行时，系统要求只列架构与内核，clang+LLVM 在镜像里；系统要求与 kube-proxy 替代两份文档里没有 nftables。nft 不列为必需项（决定 T-2（2026-12-06），§6.2 S-01）。清理 `CILIUM_` 链（§11.2）要不要用宿主上的 iptables 工具，随实现写定；要用时写进 S-01 的清单。原写“待核对；nft 是否仍列为必需项一并核对” | 附录 A 第 15、30 条 |
| 内核与内核模块（K-02、K-04） | 内核下限 5.10（文档另写 RHEL 8.10 的 4.18 等价，K-02 不认这一说法）；K-02 取 5.10（决定 T-2（2026-12-06），§6.2）。内核配置项五组：系统要求里的 Base（含 `CONFIG_DEBUG_INFO_BTF`）、iptables 伪装（chart 默认不用 BPF 伪装）、隧道与路由、L7 与 FQDN 策略（chart 默认开着 L7 代理）四组，编入或作为模块都可以；另加 kube-proxy 替代文档限制一节列的 `CONFIG_INET_DIAG`、`CONFIG_INET_UDP_DIAG`、`CONFIG_INET_DIAG_DESTROY`：替代 kube-proxy 依赖 socket-LB，socket-LB 终止连向已删后端的连接要用这三项，缺这一组时 Cilium 照常运行，K-04 对这一组只告警。IPsec、Bandwidth Manager、netkit 几组只在开启对应功能时要，chart 默认都不开。产品里关掉 L7 代理时去掉第四组（本表“捆绑的其他组件”一行）。原写“Cilium 的内核下限 5.10（本节比较表）；预检 K-02 现文仍按总体设计 7.1 取 ≥ 5.13，要不要随 Cilium 的下限改，映射与决定没有写，交评审；需要的内核模块清单待核对” | 附录 A 第 30 条；调研 05、调研 10 |
| sysctl（K-05） | chart 的 `apply-sysctl-overwrites` init 容器在主机上写 `/etc/sysctl.d/99-zzz-override_cilium.conf`；适配层要列的 sysctl 项待核对 | `prereg-A-3.md` 8.3 |
| 端口（N-06） | 节点之间：8472/udp（VXLAN）必须通（N-07）；4240/tcp 与 ICMP 8/0 供 cilium-health 用，文档写为推荐、可只开其一。本机要空着的（N-06）：8472/udp、4240/tcp，以及系统要求端口表里随开着的组件监听的端口（chart 默认开着 Hubble，Hubble server 监听 4244/tcp；表里多数端口只听 127.0.0.1）；哪些组件开着随实现写定（本表“捆绑的其他组件”一行）。C-03 现文按 N-06 的整份清单放行；只听 127.0.0.1 的端口和不跨节点用的端口（如不装 hubble-relay 时的 4244/tcp）要不要放行，随实现写定。替代 kube-proxy 时的健康检查服务默认不开（文档举例设在 10256），产品配置也不打开它（决定 T-2（2026-12-06））。原写“待核对（预注册与补测报告没有列 Cilium 占用的端口）” | 附录 A 第 30 条 |
| 接口名（§11.2、C-04） | 名字以 `cilium_` 开头的接口；`lxc` 加 5 个字符的接口。NetworkManager 不受管接口的模式按这两类名字写，细节随实现写定 | `prereg-A-3.md` 8.3 |
| 主机上留下的其他名字 | bpffs 下的 `cilium` 目录与 `tc/globals/cilium_*`、`/run/cilium/cgroupv2` 的 cgroup2 挂载、路由表 2004 与 2005、`CILIUM_` 开头的 iptables 链等，清单见 §11.2 | `prereg-A-3.md` 8.3 |
| 捆绑的其他组件 | 自带 Gateway API 实现，L2 宣告仍为 Beta（本节比较表）；chart 默认开着 Hubble 与独立的 cilium-envoy DaemonSet，补测照默认值装。这些默认项在产品里开还是关，待核对，随实现写定 | 调研 05；补测 S1 第 1.5 节 |

下面的判定标准段是重新评估前写定的，原样保留；段内“本节的建议”指写定时的原建议（Calico）。段内“Alma 9 在阶段一 e2e 里触发第 1、2 条时同样重开”一句同样是那时写下的；所选 CNI 现在是 Cilium，这一句按上文“复核标准的现状”表后两条读：出现时交负责人定是否重开 CNI 决定，不自动改回 Calico（决定记录 2026-11-18“没有单列、按报告现状处理的事”；`prereg-S5.md` 第 3 节；决定 T-5（2026-12-06））。结果见上文“补测结果（A-3）”与“决定 S-1”。

**补测的判定标准（2026-11-16 写定，补测前）：重新评估 Cilium**。按决定 A-3（“现在评估”，[决定记录](../validations/decisions-2026-11-15.md)），写在第一次运行 Cilium 之前；展开的版本是分支 `spike/01-host-provider` 里的 `spikes/01-host-provider/supplement/prereg-A-3.md`，第一次计数运行之后发现两者不一致的，以本段为准。评估期间默认仍按本节的建议。

| 组 | CNI 与数据面 | 门禁 | 作用 |
|---|---|---|---|
| G | Calico v3.33.0，清单式安装，IPIP，nftables 数据面；kube-proxy nftables 模式 | 启动污点 | 判定 |
| C | Cilium 1.20.4，替代 kube-proxy（不装 kube-proxy），VXLAN 隧道，其余取 Helm chart 默认值 | 无 | 判定 |
| B | 同 G | 无 | 对照：能否复现已知的放行、放行是否出在 CNI 代理同步之前，只影响把握 |
| C′ | 同 C | 启动污点 | 只在 G、C 都不通过时跑，要负责人在第一次计数运行前确认；没有确认时，G、C 都不通过按“不改选”处理 |

- Cilium 取 1.20.4：本节表核对的就是它，测试范围含 1.36。取替代 kube-proxy：总体设计 4.5 与 §8.1 写明改选 Cilium 时由它替代 kube-proxy；Cilium 配 kube-proxy nftables 模式没有查到说明（本节表，附录 A 第 15 条），不是会交付的形态。
- 环境：Ubuntu 24.04，3 控制面 + 1 工作节点，Kubernetes 1.36.6，etcd 钉 3.6.11-0，每组从干净主机装起。Cilium 1.20.4 不测 1.37，所以不做 1.36 → 1.37 升级，用 `spec.rollout.after` 触发重入。
- 加入：每组 18 次：控制面 3 → 1 → 3 再认领 2 次；`spec.rollout.after` 4 轮重入 16 次（每轮 3 台控制面、1 台工作节点）。有效加入不足 14 次时按轮加跑，最多 2 轮，仍不足即该组无法判定。不因出现或不出现放行而提前停止或加跑。整组重跑每组不超过 2 次；重跑前已记下的放行照样计入。
- 门禁：控制面与工作节点的 `joinConfiguration` 带一个 `NoSchedule` 启动污点，该节点的 CNI 代理 Pod Ready 之后去掉（“验证后待评审的建议”第 17 条）。门禁生效：节点登记时已带污点；去掉不早于 CNI 代理 Ready；该节点上的 echo Pod 调度不早于去掉。原型的错误修正后重跑；上游行为使门禁做不到的，按下表第 6 条不满足计。
- 测法沿用验证 1 的 un 一轮（[报告](../validations/01-host-provider.md)第 11.9 节），探测、窗口与统计不变，NetworkPolicy 的不符窗口内外都计。另记每次加入的策略余量：该节点新 echo Pod Ready 的时刻，减去该节点上新起的 CNI 代理第一次完成策略同步的时刻（Calico 取 Felix 日志，Cilium 取 cilium-agent 日志）；为正表示策略先于 Pod Ready 生效。

一组通过，下列全部满足：

| # | 条件 | 阈值 |
|---|---|---|
| 1 | 复核标准第 1 条：装机 3 + 1、控制面 3 → 1 → 3 | 成功；失败须指出平台自身的原因，修正后重跑通过 |
| 2 | 复核标准第 2 条：全部加入 | 成功；因残留失败须由清理清单覆盖，重跑通过 |
| 3 | 没有被排空的节点之间，Pod 到 Pod、Pod 到 Service 的最长中断 | ≤ 5 s（初值） |
| 4 | 拒绝组成功的样本，窗口内外合计 | 0 |
| 5 | 策略余量 | 每次有效加入为正；不为正的那次，须在策略同步之前允许组也访问不到这个 Pod |
| 6 | 门禁（G、C′） | 每次有效加入都生效；上游行为使门禁做不到的，不满足 |

| G | C | 结论 |
|---|---|---|
| 通过 | 任意 | 维持本节的建议（Calico，nftables 数据面）；门禁写进 §11.1、§11.3 |
| 不通过 | 通过 | 改选 Cilium（1.20，替代 kube-proxy）；自建默认版本按 7.1 落到 1.36（2027-06-28 结束支持，早于 1.0）；§8.1、离线包、CNI 适配层、清理白名单、装机矩阵随之改，阶段一按 Calico 做的部分返工 |
| 不通过 | 不通过 | 已确认时跑 C′：通过即改选 Cilium（同上）；C′ 不通过或没有确认，不改选，第 3 条的放行写进本节与用户文档作已知问题，门禁另行设计、先写定标准再补测，不晚于第 10 周；C′ 无法判定，不定稿，Calico 仍是工作假设，补跑 C′，不晚于第 10 周 |
| 无法判定 | 任意 | 不定稿，Calico 仍是工作假设；按 G-3 补跑 G 组，不晚于第 10 周 |
| 不通过 | 无法判定 | 同上，补跑 C 组 |

- 两组都通过时不改选：Cilium 的代价是默认版本落到 1.36、kube-proxy 改由它替代、上表所列的返工（§24 第 3 条）。
- G 组的门禁等 CNI 代理 Ready 才放行调度，第 5 条对 G 组多半随门禁满足，不是独立证据。所以“G 通过”的把握看 B 组：B 组复现了放行（第 4 或第 5 条不满足）且放行都出在余量不为正的加入上，为高；B 组没有复现，为中；B 组有放行出在余量为正的加入上，为低。
- 复核标准第 1、2 条在 Rocky 9、Debian 13 上的补跑（判定标准见本节第二段之后）若出现第 1、2 条，或 nftables 数据面下连通超过 5 s，上表的结论暂不定稿，先在那种系统上跑一次 Cilium（版本与模式同 C 组；装机 3 + 1、3 → 1 → 3、`spec.rollout.after` 2 轮，共 10 次加入，不做 1.37 升级与数据面切换）：Cilium 在那里第 1、2 条都没有出现、连通也不超过 5 s，改选 Cilium；否则维持上表的结论，那种系统上的问题记为已知问题。Calico 的问题只出在 1.37 升级一步的，Cilium 没有可比的步骤，维持上表的结论，问题写进本节作已知问题。Alma 9 在阶段一 e2e 里触发第 1、2 条时同样重开。
- 本节表里“未核实”“未查”的几行在评估中补齐，只记录，不进上表。

---

## 11. 同机重置重入

### 11.1 一次重入的时序【建议】

以一台工作节点为例。控制面的不同之处：第 1 步只有 `maxSurge=0`；第 3 步的门禁条件见 §11.3 第 7 条；第 4 步另有 KubeadmControlPlane 的 pre-terminate 钩子。角色：`UpgradePlan` 控制器（平台）、MachineSet 或 KubeadmControlPlane（上游）、Machine 控制器（上游）、provider、主机 agent。上游的删除阶段依据附录 A 第 6 条（决定 H-6：第 3 步的放行条件加 MachineSet 的两项预检，控制面另加先交出 VIP（§9.3）；表后写明第 6 步只下发一个 `Reset`）。

| 步 | 谁 | 做什么 |
|---|---|---|
| 1 | `UpgradePlan` 控制器 | 改节点池的版本；节点池开始 rollout，`maxSurge=0`、`maxUnavailable=1`（总体设计 4.5） |
| 2 | 上游 | 选中一台旧 Machine，设删除时间戳 |
| 3 | provider | 每台 Machine 都带 provider 的 pre-drain 钩子注解。provider 只在下列条件都满足时移除它：本机的 `StageArtifacts` 已成功；同一节点池上一台重入的主机已过门禁；hub 不处于该集群未放行的恢复纪元（§17.5）；控制面 Machine 在 `KubeVIPARP`、`KubeVIPBGP` 下，本机已交出 VIP（适用范围与超时的处置见 §9.3，决定 H-6）；节点池不禁止回落，或这台 Machine 带放行注解 `lifecycle.matrspace.com/replace-approved`（§12.5）；工作节点池上，节点池当前要建新 Machine 的 MachineSet 能通过 Cluster API 的两项 MachineSet 预检 `ControlPlaneIsStable` 与 `KubeadmVersionSkew`（验证 1 报告第 11.7 节第 2 条）。不通过时不放行，`maxSurge: 0` 下节点池不会先少一台、补不上；不给 MachineSet 加 `machineset.cluster.x-k8s.io/skip-preflight-checks`，它会连带关掉版本偏差的保护（决定 H-6） |
| 4 | 上游 | 排空：不设 `nodeDrainTimeoutSeconds`（默认 0，即不限时，不强制）；provider 按节点池策略计时，超过告警时限（默认 30 分钟，初值）告警，不做任何强制动作。控制面另有 KubeadmControlPlane 自己的 pre-terminate 钩子，在 InfraMachine 删除之前摘除 etcd 成员，且在 Kubernetes 1.31 及以上等其他 pre-terminate 钩子结束后才执行（附录 A 第 3 条） |
| 5 | 上游 | 等卷分离，之后删除 `HostMachine` |
| 6 | provider、主机 agent | `HostMachine` 的终结器触发 `Reset(Reentry)`（§11.2），主机进入 `Releasing`；成功后移除终结器 |
| 7 | 上游 | 删除 KubeadmConfig 与引导数据 Secret，再删除 Node 对象 |
| 8 | provider | 旧 Machine 对象完全消失之后，主机才转为 `Reserved`（预留给原节点池）。这样新节点用同一个名字登记时，旧 Node 对象已经不在，避免第 7 步按名字删掉新节点。验证 1：Cluster API v1.14.4 的 KubeadmControlPlane 与 MachineDeployment 在 `maxSurge: 0` 下都等旧 Machine 完全删除后才创建新 Machine，这时旧 Node 已被删除；这一步作为防线保留（报告第 8.2 节、第 11.7 节第 1 条；§23 待评审第 12 条，决定 H-6） |
| 9 | 上游 | 新 Machine 创建；`HostMachine` 按 §4.4 认领预留的主机 |
| 10 | 主机 agent | `Bootstrap`：执行引导数据，用新版本加入；节点名、providerID 与重入前相同 |
| 11 | provider | 写 Machine 的门禁 condition（§11.3 第 5 条）；它出现在 Machine 的 `readinessGates` 里，Machine 就绪才算数，节点池才继续下一台。门禁判断挂本地卷的 Pod 是否恢复，按 Ready 与容器启动时间，不按 Pod 对象是否重建：同名重入后 Pod 对象可能被新 kubelet 接管而不重建（报告第 8.2、11.3 节；§23 待评审第 12 条，决定 H-6） |

第 6 步只下发一个 `Reset(Reentry)`：provider 重启或上游重复调谐时，按 `HostTask` 上已有操作的 `origin` 与 `status.completed` 判断已经下发过，不再写新的操作；同一操作被重放时，主机 agent 按（任务对象 UID, 纪元, 序号）只执行一次（§5.5）。所以同一次删除不会清理两次（§4.4 的三条不变量第 2 条；决定 H-6）。

### 11.2 清理语义与白名单【建议】

| 内容 | 重入（`Reset(Reentry)`） | 回收（`Reset(Reclaim)`） | 报废（`Retire`） |
|---|---|---|---|
| kubeadm 生成的文件（静态 Pod 清单、节点 kubeconfig 与证书） | 删（`kubeadm reset`） | 删 | 不动 |
| 控制面的 etcd 数据目录 | 删（成员已由 KubeadmControlPlane 摘除） | 删 | 不动 |
| kubelet 的 Pod 目录与卷挂载点 | 删；本地卷的数据目录不动 | 删 | 不动 |
| CNI 配置、CNI 接口、kube-proxy 与 CNI 的网络规则 | 删（按 CNI 适配层登记的名字） | 删 | 不动 |
| `spec.storage` 声明的本地卷目录与卷组 | **保留** | 清除：声明为整块设备或卷组的做块级清除（丢弃或写零），声明为目录的删文件 | 不动 |
| containerd 的镜像 | **保留** | 删 | 不动 |
| containerd 的容器与快照 | 删 | 删 | 不动 |
| 已落盘的目标版本制品 | **保留** | 删 | 不动 |
| 平台写入的节点配置（镜像源、审计策略、认证配置、kube-vip 清单、hosts 条目） | 删，重入时重写 | 删 | 不动 |
| 预检修复的改动 | 保留 | 保留 | 不动 |
| 经离线软件源安装的宿主包 | 保留 | 保留 | 不动 |
| 主机 agent、身份与本地审计 | 保留 | 保留 | 卸载 agent、销毁身份私钥；审计保留 |

- **报废只做身份退役，不清除数据**（§5.2）。要在报废前清除，先回收再报废。
- **白名单**。除 `kubeadm reset` 自己负责的文件外，清理只删安装清单（§5.8）里登记的项，不靠排除列表（总体设计 4.5）。事实：`kubeadm reset` 不清理 `/etc/cni/net.d`，也不清理 iptables、nftables 与 IPVS 规则（附录 A 第 11 条），所以这两类由 CNI 适配层按名字登记：`/etc/cni/net.d` 下只删平台的 CNI 写入的那几个文件，不删整个目录；网络规则按表名或链名删除。具体名字在验证 1 里实测后写进适配层（§23 V4；验证 1 只做了一部分）。
- **所选 CNI（Cilium）的名字**（补测 S1 第 1.7 节；看到结果之后定的读法，决定 S-1；名字取自 `prereg-A-3.md` 8.3，即补测原型的清理第 4 版）。在验证 1 的清理清单（第 3 版）上加：
  - 接口：名字以 `cilium_` 开头的接口；`lxc` 加 5 个字符的接口。
  - 带 `cil_`/`cilium` 的 tc 过滤器与 XDP 程序。
  - bpffs：`/sys/fs/bpf/tc/globals/cilium_*` 与 `/sys/fs/bpf/cilium`。
  - `/run/cilium/cgroupv2` 的 cgroup2 挂载（卸掉之前不删 `/run/cilium`）。
  - 目录：`/var/run/cilium`、`/var/lib/cilium`。
  - 名字以 `cilium-` 开头的网络命名空间。
  - 路由表 2004、2005 与优先级 9、10 的规则。
  - iptables：`CILIUM_` 开头的链；原型的第 3 版已清空 iptables-nft 的全部链，第 4 版另清 iptables-legacy 的全部链。
  - 文件：`/opt/cni/bin/cilium-cni`、`/etc/sysctl.d/99-zzz-override_cilium.conf`。

  出处是 Cilium v1.20.4 的源码与 chart 的 `install-cni-binaries`、`apply-sysctl-overwrites`、`mount-cgroup` 三个 init 容器。原型是按名字清的脚本；产品里这些名字怎样登记进安装清单、iptables 的链怎样只删平台与 CNI 写入的，随实现写定。实测（补测 S1 第 1.5、4.5 节）：Ubuntu 24.04 上 C 组 18 次加入都成功，空闲主机与删除集群后按第 4 版清理，Cilium 一节逐项为零；Debian 13 上的对照 `dc`（只跑到第 1 轮）同样逐项为零。iptables-nft 留下空的基础表（链已清空），不属平台写入，不进白名单。补记（2026-12-06；补测 S1 第 5.6、5.8 节；决定 S-5）：S-5 的计数运行里，清理第 4 版在 Rocky 9（`rc`）、Debian 13（`dc2`）上，缩到 1 的空闲主机与删除集群之后，hostcheck 的 Cilium 一节都逐项为零（接口、bpffs、cgroup2 挂载、目录、CNI 插件与配置、路由规则、`CILIUM_` 规则、tc 过滤器）；各 10 次加入都没有因残留失败，没有要按名字加进清单的；控制面 VIP 的残留在两种系统上同样出现，由清理第 4 版删掉；删除后 CRI 里已停止的 Pod 沙箱 Rocky 9 为 2、1、0、0 个，Debian 13 为 0。所以这份清单已在 Ubuntu 24.04、Rocky 9、Debian 13 上核对过；Alma 9 没有核对，留给阶段一 F 线每周的装机 e2e。原按 Calico 列的名字（kube-proxy 与 calico 的 nft 表等）见 §23“验证后待评审的建议”第 4 条，改选（看到结果之后定的读法，决定 S-1）后不再是所选 CNI 的清单；1.0 的集群模板只带 Cilium（决定 T-4（2026-12-06），§10），白名单不另登记 Calico 的名字。
- **路径校验**。主机 agent 在 `Reset(Reclaim)` 之前按 §6.2 D-04 再校验一次 `spec.storage`，不通过即拒绝并报告，不清除任何东西。主机被认领、预留或待回收期间，准入拒绝修改 `spec.storage`。
- **块级清除的范围**。只有声明为整块设备或卷组的才做块级清除；声明为目录的只能删文件，块上的数据可能被恢复，文档写明，并建议本地卷用独立的盘或卷组。存储驱动的主机数据目录必须落在声明的本地卷目录内（§16），否则回收时会留下。
- **回收的确认**。按 `HostPool.spec.reclaimPolicy`：`ConfirmWipe` 时主机停在 `PendingReclaim`，人以 `HostAction: ConfirmReclaim` 确认后才清除（创建 `HostAction` 已列入 RFC 0001 §6.10 的重新认证清单，§24 第 8 条）；`AutoWipe` 直接清除；`Retain` 一直停着。
- **主机不可达**时不执行任何清理；Machine 怎样移除见 §14.2。

### 11.3 七条不变量的落实【建议】（Q18、Q20）

| 不变量（总体设计 4.5） | 机制 | 测试 |
|---|---|---|
| 1 同机、同名 | 删除即预留给原节点池，按节点池对象的 UID 匹配，新 Machine 只能认领预留的主机（§4.4）；节点名取 `Host.spec.hostname`，providerID 取主机 ID（§5.6）；旧 Machine 完全消失后才可再认领（§11.1 第 8 步）；主机名全平台唯一（N-05） | 升级前后每个节点的名字、providerID、所在主机一一相同；池里放一台空闲主机，断言它没有被认领；删除并同名重建一个节点池，断言它不继承原来的预留 |
| 2 节点属性 | §11.4 | 同左，另断言标签与污点在重入后恢复 |
| 3 两种清理语义 | `Reset` 的语义参数与 §11.2 的表；白名单只按安装清单；回收前按 D-04 校验 `spec.storage` 的路径 | 重入后本地卷目录、镜像仍在；回收后清除，声明为整块设备的被块级清除；在白名单外放一个文件，断言重入与回收都不动它；声明一个系统路径，断言预检 D-04 拒绝、回收不执行 |
| 4 存储驱动 | §16 | §16 |
| 5 排空与门禁 | 排空不设上游超时，平台计时告警（§11.1 第 4 步）；升级预检列出 PDB 与本地卷 Pod（§6.5）；制品在排空前落盘并校验（pre-drain 钩子的条件）。门禁 = Machine 的 `readinessGates` 里一条平台 condition（`matrspace.com/NodeGate`，决定 H-7），由 provider 在三项都满足时置为真：Node Ready；该节点上挂本地卷的 Pod 恢复 Running 且 Ready；所用存储驱动声明的节点健康检查通过。健康检查的声明是集群模板组件清单里存储驱动条目的字段（字段见 §18，§16；阶段一的固定内置清单用同一结构） | 存储驱动的节点插件不起来时，节点池停在这台，不继续下一台；PDB 阻塞时排空停住并告警，没有被强制驱逐的 Pod |
| 6 预期 | 升级计划按节点列出挂本地卷的负载（U-06），界面在批准前展示 | 计划里的列表与实际受影响的 Pod 一致 |
| 7 控制面风险窗口 | 控制面 3 副本及以上时 `maxSurge=0`。下一台控制面的 pre-drain 钩子，要等上一台重入的控制面过了控制面门禁才移除：etcd 成员健康且已从 learner 提升为投票成员（kubeadm 自 1.32 起新成员先以 learner 加入，附录 A 第 5 条），静态 Pod 健康，KubeadmControlPlane 的各项 condition 为真。重入失败时 `UpgradePlan` 置为 `Halted`，钩子不放行，集群保持两个成员；告警，等人选择：在同一台主机上重试引导、以 `HostAction: ReleaseReservation` 解除预留改用另一台资格有效的主机、或走恢复（§13.3） | 故障注入：让第二台控制面的引导失败，断言第三台不被排空、etcd 保持两个成员、`UpgradePlan` 停在 `Halted` |

**为什么门禁用 readinessGates**：Machine 的 `readinessGates` 正是上游给外部控制器留的口子，用来把它负责的组件状态并进 Machine 的 Ready（附录 A 第 6 条）；MachineDeployment 按 Machine 是否可用推进 rollout。KubeadmControlPlane 推进下一台之前是否等待自定义的 readinessGates，没有核实（§23 V3），所以控制面另用 pre-drain 钩子兜底（第 7 条）。

### 11.4 节点属性的恢复【建议】（Q19）

总体设计 4.5 不变量第 2 条留了二选一：在主机对象或节点池上声明，还是由 provider 记录后回填。**取“声明”，不做“记录后回填”。** 回填要在 Node 被删之前保存它的标签与污点，这份记录不能由外部状态重建，放 status 会在恢复时丢失，放 spec 又让 provider 成了这些属性的第二个事实来源。

| 属性 | 声明在哪里 | 怎样落到 Node |
|---|---|---|
| 节点池共有的标签 | KubeadmControlPlane 的 `machineTemplate.metadata.labels` 或 MachineDeployment 的模板标签，限 `node-role.kubernetes.io` 前缀、`node-restriction.kubernetes.io` 与 `node.cluster.x-k8s.io` 两个域 | 上游把模板标签同步到 Machine，再把这几类标签同步到 Node（附录 A 第 7 条）；改这些字段不触发 rollout（附录 A 第 8 条） |
| 节点池共有的污点 | 工作节点池：KubeadmConfigTemplate 的 `joinConfiguration.nodeRegistration.taints`；控制面：KubeadmControlPlane 的 `initConfiguration` 与 `joinConfiguration` 里各写一份 | 由 kubeadm 设置，每次重入都重新设置：工作节点 join 时随 kubelet 登记带上；控制面 join 时 kubelet 登记不带，由 kubeadm 的 mark-control-plane 阶段在登记之后加上（补测 S1 第 1.5 节：kubeadm v1.36.6 只在工作节点 join 时按 `nodeRegistration.taints` 设登记污点），init 没有核对。改动的做法两者不同：KubeadmControlPlane 的 kubeadmConfigSpec 直接改即触发控制面的 rollout；MachineDeployment 引用的引导模板原地改不触发 rollout（附录 A 第 19 条），而且模板已设为不可变（§4.5），所以要新建引导模板、改 MachineDeployment 的引用，由此触发 rollout。文档写明这两种做法。不用 Machine 的 `spec.taints`：它的同步在特性门控 `MachineTaintPropagation` 之后，属 Alpha、默认关闭（附录 A 第 7 条） |
| 单台主机特有的标签与污点 | `Host.spec.nodeAttributes` | kubelet 能自设的标签与登记污点，由主机 agent 在引导时补全进 kubelet 参数（§5.6）；kubelet 不能自设的受限前缀，由 provider 在节点登记后经连接 (1) 写到 Node 上，并在节点就绪门禁里核对 |
| 手工打在 Node 上的标签、污点、注解 | 不声明 | **重入后不保留。**升级预检（§6.5）列出每个节点上不被任何声明覆盖的标签与污点，告警，并提供“写进 `Host.spec.nodeAttributes`”的操作 |

注解不在不变量第 2 条的承诺范围内，`node.cluster.x-k8s.io` 域的注解由上游同步（附录 A 第 7 条），其余不保留。

---

## 12. 升级

### 12.1 UpgradePlan 的执行流程【建议】

`UpgradePlan`（`ops.matrspace.com`）是自建集群 Kubernetes 升级的唯一入口。理由：直接改版本字段会绕过升级预检、升级前快照与门禁，所以本文让 hub 准入拒绝这类写入（§12.2 规则 6）。这是本文的建议，不是总体设计 4.9 A 的要求，4.9 A 针对的是 AI Agent 经 MCP 的路径。它对 4.4“用户经 YAML 创建、是生命周期的声明入口”的影响列为设计取舍（§25 第 13 条），已采纳（决定 H-3）：用 YAML 或 GitOps 管理集群的用户，升级时提交一个 `UpgradePlan`，批准仍在控制台（§24 第 4 条）。（决定 H-2：所选 CNI 换次版本时，CNI 先于控制面升级，见下表 `Running` 一行。）

| 阶段 | 做什么 |
|---|---|
| `Planning` | 控制器生成计划：§6.5 的各项检查（含带 `forbidReplace` 的节点池能否原地完成，U-13）、步骤列表（是否插入 etcd 滚动、主机 agent 升级、证书续期；控制面；各工作节点池的顺序；CNI 与集群模板组件）、受影响的负载（U-06）、计划摘要（§12.2） |
| `AwaitingApproval` | 人在控制台审阅并批准（§12.2） |
| `Running` | 1. 升级前的 etcd 快照写到集群外（§13），失败即停。2. 全部主机 `StageArtifacts`，并发受限，全部成功才继续。3. 需要时插入只改 etcd 的控制面滚动（§12.3）。4. 改 KubeadmControlPlane 的 `version`（与元组里的 etcd `imageTag`；用 ClusterClass 时改 Cluster 的 `spec.topology.version`，§18），等控制面 rollout 完成。5. 按计划顺序逐个改工作节点池的版本，每个池等 rollout 完成。6. 经连接 (1) 升级 CNI 与控制面 VIP，其余组件经 agent 下发新版本的 Bundle。7. 终验。目标元组里所选 CNI 换次版本时，CNI 改在第 3 步之前升级，新版本的测试范围须同时含起点与目标版本，计划阶段核对（§6.5 U-14），不满足即阻断（§10“对版本基线的影响”，决定 H-2）；CNI 次版本不变时照第 6 步 |
| `Succeeded` / `Failed` / `Halted` | `Halted` 表示停在某一步等人：门禁不过、重入失败、排空超时且人选择暂停、主机回报 `Stale` 或 `Interrupted`（§5.5）。人可以重试当前步、跳过某台主机（转入 §14 的处置），或转入回滚（§12.6） |

单控制面集群的计划在第 4 步走 §12.4 的路径。第 4 步完成后立即进入第 5 步，不在两步之间停留：从改控制面版本到各工作节点池升完，Cluster API 的 MachineSet 预检（`ControlPlaneIsStable`、`KubeadmVersionSkew`）挡住这些池的扩容与替换，池里的 Machine 坏了也补不上（验证 1 报告第 11.7 节第 2 条；§23 待评审第 11 条，决定 H-6）。在这段期间设 `spec.paused` 时，控制台提示这一后果。执行期间对象可以设 `spec.paused` 暂停，暂停只阻止开始下一台，不打断正在进行的一台。计划处于 `Running` 期间，该集群的破坏性自动修复暂停（§14.1）。

### 12.2 UpgradePlan 的契约【建议】（Q21）

RFC 0001 §12.3 把 `UpgradePlan` 的创建默认定为“仅经审批”，并给出放宽条件：本文确认它的批准满足总体设计 4.9 A 最小契约的五条，mcp 通道才可以直接创建未批准的计划，批准与执行仍只经控制台。1.0 内不放宽，经 mcp 创建计划仍仅经审批（RFC 0001 §17 第 13 条，决定 H-2）：直接创建会绕开审批对象上 `requireDistinctApprover` 的两人规则，还要在 RFC 0001 §12.1 的内核不变量里开例外，换来的只是少一次批准。本节给出字段与规则，再逐条对照这五条；这份对照保留，作为以后放宽的依据。以后要放宽，先写决定，并为直接创建的计划补上两人规则（决定 H-11）。

字段（示例见附录 B.6）。目标集群由命名空间 `matr-capi-<集群名>` 推出，不设 `clusterRef`：

| 字段 | 内容 |
|---|---|
| `spec.target` | 目标版本元组：Kubernetes 版本；etcd、CNI 等随平台版本的元组确定，不能单独指定 |
| `spec.scope` | 控制面；工作节点池列表（默认全部，顺序可调） |
| `spec.approval` | `planDigest`、`approvedBy`、`epoch`（批准时的 hub 纪元，结构为（`sequence`, `id`），§4.3、§17.5） |
| `spec.paused` | 见 §12.1 |
| `status.plan` | 计划内容与摘要 |
| `status.approval.observedAt` | 控制器第一次承认这次批准的服务端时间 |
| `status.steps` | 每一步的进度 |

**计划摘要**。输入是 {集群 ID, `metadata.uid`, 去掉 `approval` 与 `paused` 的 spec, 去掉进度字段的 `status.plan`}；各部分规范化为按键排序、没有多余空白的 JSON 后依次连接，取 SHA-256。同一集群、同一目标的两个计划，因 `metadata.uid` 不同而摘要不同，批准不能移植到另一个对象或另一份 spec。

**规则**：

1. **创建时不得带批准**。准入拒绝任何 `spec.approval` 非空的 CREATE，对任何通道、任何凭据都一样。批准只能针对已经生成的 `status.plan`。
2. **写入批准**。对 `spec.approval` 的任何写入，hub 准入策略要求：通道为 `console`、凭据类别为 `session`、带重新认证标记（RFC 0001 §6.10 的清单已列“写入 `spec.approval`，即批准计划”）；`approvedBy` 必须等于请求的用户（hub 上指附加信息 `matrspace.com/user`：hub 侧 `/apis` 取 (u2)，`request.userInfo.username` 是占位名，RFC 0001 §9.2，决定 H-7）；`epoch` 的 `sequence` 与 `id` 必须都等于当前的 hub 纪元（准入以集群级单例 `HubEpoch/current` 为参数对象读取，RFC 0002 §12.1）。首次安装就有 `HubEpoch`，没有恢复过的 hub 上没有 `Recovery`，所以纪元不从 `Recovery` 取。
3. **控制器不信任客户端写的时间**。控制器只在 `planDigest` 等于当前 `status.plan` 的摘要、`epoch` 的两个字段都等于当前纪元时承认批准；第一次承认时把服务端时间写进 `status.approval.observedAt`，从那时起 24 小时（初值）内开始执行，过期作废。计划重新生成（例如有主机的预检结果变了）使摘要改变，旧的批准作废。
4. **批准后 spec 不可改**。`oldObject.spec.approval` 非空时，准入只允许改 `spec.paused`；要改目标或范围就新建计划。
5. **数量与有效期**。每个集群同时至多一个未终结的计划；未批准的计划 7 天后删除，终结的计划保留最近 10 个（初值）。
6. **版本字段只经 UpgradePlan**。KubeadmControlPlane 与 MachineDeployment 的 `version` 字段、KubeadmControlPlane 的 etcd `imageTag`、用 ClusterClass 时 Cluster 的 `spec.topology.version`（§18），hub 准入策略只允许 `UpgradePlan` 与 `EtcdRestore` 两个控制器的身份修改（创建时设置初始值不受限）；用 ClusterClass 的集群，KubeadmControlPlane 与 MachineDeployment 的版本由 Cluster API 的拓扑控制器从 `spec.topology.version` 写下来，准入同样放行它的身份，把关的位置在 `spec.topology.version`。唯一的例外只看请求本身，不看对象上的任何注解：请求来自平台管理员组，带 `matrspace.com/reauth` 附加信息（RFC 0001 §6.10），每次修改各自重新认证，单独审计；用于恢复后的修正（§17.5）与紧急情况。
7. **恢复使批准作废**。备份恢复会丢弃 `status`（总体设计 4.6），并生成新的 hub 纪元。恢复前写下的批准带着旧纪元，按规则 3 不被承认，解除冻结后也要重新批准（§17.5）。

**对照总体设计 4.9 A 最小契约的五条**（按 RFC 0001 §12.3 的落法）：

| 五条 | 本文怎样满足 |
|---|---|
| 创建时校验申请人对升级本身有权限 | 创建 `upgradeplans` 由 RBAC 裁决，只有平台管理员与该集群的集群管理员有这一权限（§24 第 7 条）；经 mcp 创建时，按用户本人的权限与 MCP 路径的权限上限的交集裁决（总体设计 4.9 A） |
| 只能经 `console` 通道的 `session` 批准，并在重新认证之下 | 规则 1、2 |
| 批准绑定计划摘要与目标对象版本，目标变化后失效 | 摘要覆盖对象 UID、spec 与计划内容；计划重新生成即失效（规则 3）；批准后 spec 不可改（规则 4） |
| 批准界面的内容由服务端生成 | 界面只展示控制器生成的 `status.plan`；创建者写的任何描述性内容不进批准界面 |
| 有有效期与数量上限，mcp 通道写不了批准字段 | 规则 3、5；规则 1、2 使 mcp 在创建与修改两条路上都写不了批准 |

所以“未经批准的计划不会被执行”成立，RFC 0001 §12.3 的放宽条件满足。1.0 不提供令牌批准（§24 第 4 条，决定 H-2），第二条对全部自建集群成立。条件满足不等于放宽：1.0 内经 mcp 创建计划仍仅经审批，理由见本节首段。

### 12.3 etcd 版本前置条件【细化】

- U-03 用 etcd 的运行版本（经连接 (1) 查各成员）判断。
- 插入的“只改 etcd 的控制面滚动”就是只改 KubeadmControlPlane 的 etcd `imageTag`：它改的是 kubeadmConfigSpec，触发一整轮控制面 rollout（在重入模型下是多一整轮控制面重入，总体设计 4.5）。
- 不满足且插入后仍不满足时（例如目标元组要求的补丁版本没有进离线包），计划阻断。
- 插入滚动的代价（验证 1 实测，报告第 8.2 节）：三控制面上约 375 s，端点中断合计约 46 s，与一次升级相当（§23 待评审第 8 条，决定 H-6）。

### 12.4 单控制面就地升级【已验证 1；改过的 A 已定（决定 A-2）】（Q23）

**验证 1 的结论**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.5、11.11 节）：A 原样不成立：判定标准第 3–5 条满足，第 1、2 条不满足，1.35 → 1.36 解除暂停后 KubeadmControlPlane 因 KubeadmConfig 里按版本写入的特性门控判 Machine 过期并发起 rollout，钉住 etcd（§8.2 取 A）时每一跳都因 KubeadmConfig 里的旧 `imageTag` 判为过期（代码层复现）；1.36 → 1.37 不钉 etcd 时原样的 A 成立。按本节“不成立时”一句，成员集群单控制面就地升级不与 hub 同等支持，支持矩阵维持总体设计 4.5 的现状（另有工作节点的单控制面为“升级需备用主机”，即 C；控制面兼工作节点的单节点没有受支持的升级路径，这一形态验证 1 没有测），B 只给开启实验特性的集群；hub 的就地流程（§17.4）不受影响。把握中：原样的 A 不成立的原因明确，日志、源码与代码层复现一致。

**验证 1 的结果**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.5、11.11 节）：看到第 1 条失败之后改过的 A（第 6 步另把每台 Machine 的 KubeadmConfig 对齐到 KubeadmControlPlane 按新版本算出的样子：去掉按版本写入的 `ControlPlaneKubeletLocalMode` 门控、改 etcd `imageTag`）在 1.35 → 1.36 → 1.37 两跳上满足五条（第 2 条只在验证 1 的范围内，1.37 → 1.38 按本节推迟），只跑了一次，对齐的字段是照本次碰到的差异手写的。它不是本节事先写定的 A，不改变按标准得出的结论，报告把它是否进入阶段二交评审。定之前按上一段的结论执行（支持矩阵维持“升级需备用主机”），待本 RFC 评审决定（§23“验证后待定的事”第 2 条）。

**决定 A-2**（2026-11-15，[决定记录](../validations/decisions-2026-11-15.md)）：取“作为候选进阶段二”：改过的 A 登记为阶段二的新候选 A′（看到验证 1 的结果之后改的方案，决定 A-2），验证 1 的结论与本节五条判定标准不改。A′ 满足下文“A′ 的转正条件”① ② 才转为正式路径，转正前支持矩阵维持“升级需备用主机”；把握中。

总体设计 4.5 的表：成员集群单控制面（另有工作节点）结论前标为“升级需备用主机”；控制面兼工作节点的单节点结论前没有受支持的升级路径。本文给三个候选；决定 A-2 另登记阶段二候选 A′。

| 候选 | 做法 | 适用 | 依赖 |
|---|---|---|---|
| A：暂停后带外执行，再对齐版本（验证 1 未采用：原样不成立） | 1. 升级前快照。2. `StageArtifacts`。3. 暂停 Cluster（`spec.paused`，由 `UpgradePlan` 持有，§4.2），给 Machine 打 `cluster.x-k8s.io/skip-remediation`。4. 主机 agent 执行 `KubeadmUpgrade`（`kubeadm upgrade apply`，再换 kubelet 并重启）。5. 健康检查。6. 把 KubeadmControlPlane 与这台 Machine 的 `spec.version` 改为新版本。7. 解除暂停并恢复原值，确认 KubeadmControlPlane 认为 Machine 已是最新、不发起 rollout。8. 若有工作节点，按 §11 正常重入 | 两种单控制面形态 | 只依赖正式能力。事实：v1.14.4 的 Machine 准入只把 `spec.clusterName` 当作不可变，`spec.version` 可改（附录 A 第 9 条）；KubeadmControlPlane 解除暂停后还按每台 Machine 的 KubeadmConfig 判断它是否最新：只改 `spec.version` 时，按版本写入的特性门控（1.35 → 1.36）与钉住的 etcd `imageTag` 都使它判为过期（验证 1 实测；`imageTag` 一项为代码层复现） |
| A′：改过的 A，另对齐 KubeadmConfig（阶段二候选；看到验证 1 的结果之后改的方案，决定 A-2） | 同 A 的 1–8 步；第 6 步另把每台 Machine 的 KubeadmConfig 对齐到 KubeadmControlPlane 按新版本算出的样子（验证 1 碰到的是按版本写入的 `ControlPlaneKubeletLocalMode` 门控与钉住的 etcd `imageTag`），对齐按 Cluster API 的期望状态计算，不照字段手写（下文转正条件 ①） | 两种单控制面形态 | 对齐依赖 Cluster API 的内部计算，平台要随 Cluster API 每个版本维护并复核；转正前不是正式路径，支持矩阵维持“升级需备用主机” |
| B：原地更新 hook，接受停机（按验证 1 只给开启实验特性的集群） | 用 §12.5 的扩展，在 v1.15 的响应里声明影响可用性 | 两种形态 | Alpha 的原地更新；只能用于显式开启实验特性的集群，不能作为正式路径 |
| C：备用主机（按验证 1，另有工作节点的单控制面维持这条路径） | KubeadmControlPlane 用 `maxSurge=1`，临时认领一台资格有效的空闲主机，旧主机随后下线 | 只适用于另有工作节点的单控制面 | 端点为 VIP 或域名（§9.4）。控制面换到另一台主机上，节点名随之改变，不满足不变量第 1 条；总体设计 4.5 已写明不变量第 1 条不适用于这条路径（修订 7，§25 第 23 条，决定 H-3） |

判定标准（验证 1）：A 在下面五条都成立时作为成员集群单控制面的正式路径（阶段二），与 hub 同等支持。

1. 解除暂停后，KubeadmControlPlane 不创建也不删除 Machine，Machine 的 `UpToDate` condition 为真（附录 A 第 9 条）。
2. 连续两个次版本都成立。验证 1 内用验证期可用的版本跑 1.35 → 1.36 → 1.37（1.35 只作测试起点）；1.37 → 1.38 在 Cluster API 正式支持 1.38 之后补跑，作为阶段二把 A 转为正式路径的条件（§23 的带日期复核）。
3. KubeadmControlPlane 之后对 CoreDNS、kube-proxy 与 kubeadm 配置的调谐不出现漂移，或用跳过注解（附录 A 第 8 条）改由平台管理且结果正确。
4. etcd 数据完好，工作负载在升级期间不被重建（控制面短暂不可用是预期）。
5. 窗口期内 MachineHealthCheck 不触发修复。

不成立时：B 只给开启实验特性的集群；支持矩阵维持总体设计 4.5 的现状（验证 1：A 原样不成立，按这一句执行）。不论结论，hub 的单节点升级走 §17.4，不受影响（hub 不由 Cluster API 管理）。

**A′ 的转正条件**（决定 A-2）：下面两条都满足，A′ 才作为成员集群单控制面的正式路径，与 hub 同等支持。判定用本节五条判定标准，一字不改，放在新的、事先登记的运行上。

- ① 对齐不照字段手写，按 Cluster API 的期望状态计算（例如调用与 KubeadmControlPlane 同版本的 `desiredstate`）；Cluster API 每次升级时复核。
- ② 用 ① 的实现，按本节五条重跑连续两个次版本，两种单控制面形态都跑，重跑前先登记。下面 (1)–(3) 按所选 CNI 改写补测前写定的读法（看到结果之后定的读法，决定 T-1；[决定记录 2026-12-06](../validations/decisions-2026-12-06.md)）；(4) 是读上游源码后补的重跑要求（决定 T-1（2026-12-06））：
  - (1) 产品基线：取重跑时 §8.1 的运行时基线与 §10 的所选 CNI。现在是 Cilium 1.20，替代 kube-proxy（不装 kube-proxy），VXLAN 隧道，Helm values 只设 prereg-A-3 2.1 列的几项。不装 kube-proxy 的做法按 §8.1（补测原型是 kubeadm 跳过 `addon/kube-proxy`、KubeadmControlPlane 带 `controlplane.cluster.x-k8s.io/skip-kube-proxy` 注解；产品里的写法随实现写定）。
  - (2) 次版本：重跑三个连续的次版本 N−2 → N−1 → N。N 是重跑登记时按总体设计 7.1 得出的自建默认版本，写进登记。三个次版本都在所用 Cilium 版本的测试范围内，也在所用 Cluster API 的支持范围内；两跳用同一个 Cilium 版本。按现在的版本是 1.34 → 1.35 → 1.36（Cilium 1.20.4 测 1.33–1.36，附录 A 第 15 条；Cluster API v1.14 支持的工作负载集群是 1.31–1.37，附录 A 第 28 条）。其中 1.33、1.34 已结束支持，1.35 不纳入首发的自建集群，都只作测试起点（同验证 1 的 1.35）；最后一跳落在会交付的默认版本上。第 2 条里的“1.37 → 1.38”写于补测之前，当时 §10 的建议是 Calico、默认版本 1.37，在所选 CNI 上按本点读。所选 CNI 还没有测的次版本（现在的 1.37、1.38）不用作重跑的版本；不为凑版本改 CNI（不退回 Calico），也不在测试范围外的版本上跑。这是转正前的一次性条件：A′ 转正之后，所选 CNI 前移不再触发这项重跑；之后的覆盖照 ① 的复核与 §22.2 阶段二矩阵里的单控制面升级。
  - (3) 第 3 条的 kube-proxy 一项，按“用跳过注解改由平台管理且结果正确”读。每跳之后按 S-5 预注册 2.3 的三项核对（分支 `spike/01-host-provider` 里的 `prereg-S5.md`；§10“S-5 补跑的结果”）：没有 kube-proxy 的 DaemonSet 与 ConfigMap；每台节点 `nft list tables` 里没有 `kube-proxy` 表；每个 cilium-agent 的 `cilium-dbg status` 有 `KubeProxyReplacement: True` 与 `Routing: Network: Tunnel [vxlan]`。核对用的 nft 由测试环境提供，不进 §6.2 S-01 的清单（S-01 不把 nft 列为必需项）。不符的，按第 3 条不满足计（与 S-5 一致，事先登记）。CoreDNS 与 kubeadm 配置两项照第 3 条原文。
  - (4) 装回 kube-proxy 的情形要测得到。kubeadm v1.36.6 的 `upgrade apply` 只按 kubeadm-config 里的 `proxy.disabled` 决定两件事：预检里拉不拉 kube-proxy 镜像，插件阶段装不装 kube-proxy；`--skip-phases addon/kube-proxy` 只跳过插件阶段，不改预检要拉的镜像。Cluster API v1.14.4 的 KubeadmControlPlane 按新版本滚动时先改写 kubeadm-config，不保留这个字段（附录 A 第 27、28 条；后一条是读源码的推断，没有实测）。转正前另有工作节点的单控制面走 C，经 C 升过版本的集群，kubeadm-config 已被改写；新建的起点集群里这个字段还在，测不到这种情形。所以 ① 的实现不能假定 kubeadm-config 里的 `proxy.disabled` 仍为真，怎样处理随实现写定（例如执行前写回，或跳过 `addon/kube-proxy` 并处理预检要拉的镜像）。另有工作节点的形态，起点集群先经 C 从 N−3 升到 N−2（N−3 同样在所用 Cilium 的测试范围内），再跑两跳。重跑按产品的离线方式供给镜像，节点上只有离线包里的镜像，并核对没有向外拉取；预检要拉的镜像拿不到时，如实失败（§7.1 `host/images/` 一行）。
  - 原写（决定 A-2）：“含 1.37 → 1.38（Cluster API 正式支持 1.38 之后，§23 带日期的复核）。重跑在产品基线上做：kube-proxy nftables 模式，配所选 CNI 的数据面（§10）；第 3 条另查 kube-proxy 模式没有被 `kubeadm upgrade apply` 改回”。补测 S1 与决定 S-1 之后 §8.1 改为不装 kube-proxy，Cilium 1.20.4 不测 1.37，这几处不再适用；2026-12-06 之前这里的状态括注是“没有写定，交负责人”。
- 代价：平台要随 Cluster API 每个版本维护对齐逻辑；单控制面就地升级时端点每跳约 150–210 s 不可用（验证 1，报告第 8.2 节；§23“验证后待评审的建议”第 9 条）。验证 1 里 A′ 的证据只跑了一次，跑在 kube-proxy iptables 模式上，只测了另有工作节点的形态，不作转正依据。
- 阶段二由 C 线按 ① 实现对齐并重跑，F 线阶段二矩阵加单控制面升级（§22.2）。

### 12.5 原地更新扩展（实验）【建议】（Q22）

- **范围**：首版只声明三类变更（总体设计 4.5）：Kubernetes 版本、kubelet 配置、Cluster API 对象上证书与凭据类字段的变更。三类之外的变更回落到默认的同机重置重入。到期前的证书续期不走这里（§15.1）。
- **实现**：一个 Cluster API Runtime Extension，实现 `CanUpdateMachine`、`CanUpdateMachineSet` 与 `UpdateMachine`；`UpdateMachine` 下发 `KubeadmUpgrade` 或 `ApplyNodeConfig` 操作，按进度回报。每类 hook 只允许一个更新扩展，平台占用这个位置（总体设计 4.5）。
- **开关**：hub 上 Cluster API 的 `InPlaceUpdates` 与 `RuntimeSDK` 两个特性门控都是全局的（调研 01）。所以分两级：平台级开关决定是否打开这两个门控，默认关闭；集群级开关决定扩展对该集群是否回答“能更新”，没有开启的集群一律回答“不能”，行为与未装扩展相同。打开平台级开关本身是一项风险：Alpha 代码路径对全部集群的 rollout 生效，文档写明。
- **注册的限制**。打开 `RuntimeSDK` 之后，谁能注册 Runtime Extension、能挂哪些 hook，上游不替平台把关。所以：hub 准入只允许集群生命周期系统扩展的身份创建与修改 Runtime Extension 的注册对象（`runtime.cluster.x-k8s.io` 组的集群级资源 `ExtensionConfig`，附录 A 第 25 条）；这个组归系统扩展 `cluster-lifecycle`（§17.7），RFC 0003 §7.2 把对这个组的写列为任何扩展都不能申明的一项，只给系统扩展、由内核版本清单列出（§24 第 13 条）；provider 启动时与之后每 10 分钟（初值）核对自己是唯一注册的更新扩展，发现别的注册时对全部集群回答“不能更新”并告警。注册能否按命名空间限定适用范围，在验证 1 里核对（§23 V8；验证 1 没做）。
- **禁止回落**：**提供，不依赖 Alpha 的 hook 字段；在删除发生之前阻断，不靠删除之后扣住。** Machine 的删除时间戳一旦设上就撤不回，扣住钩子只会让 Machine 一直停在删除中；Machine 上也没有删除者与删除原因，删除之后判断不出这次删除是不是回落。所以对 `HostCluster.spec.nodePools[].forbidReplace: true` 的节点池：
  1. `UpgradePlan` 在 `Planning` 阶段判定这次变更能否原地完成，与 `CanUpdateMachine` 用同一段代码；不能时计划阻断（U-13），不改版本字段。
  2. hub 准入拒绝这类节点池上其他会触发 rollout 的改动：KubeadmControlPlane 的 `kubeadmConfigSpec` 与 `machineTemplate.spec.infrastructureRef`，MachineDeployment 的 `bootstrap.configRef` 与 `infrastructureRef`。
  3. pre-drain 钩子只作兜底：这类节点池上任何 Machine 的删除（缩容、修复、人发起的删除都一样），都要这台 Machine 带放行注解 `lifecycle.matrspace.com/replace-approved`（与 §4.2 的 `paused-by` 同前缀），provider 才移除钩子；不尝试判断删除原因。provider 只判断注解是否存在；注解的值只供审计，写明放行来源，格式为 `UpgradePlan/<名>/<uid>`、`HostRemediation/<名>/<uid>` 或 `Manual`。hub 准入只接受三种写入者：`UpgradePlan` 控制器；执行已作出的 `HostRemediation` 决定的 provider（§14.2）；经重新认证的平台管理员（RFC 0001 §6.10）。其余身份写这个注解（增加、修改或删除），由 hub 准入拒绝。准入按这个注解有没有变化来判断，不看 Machine 所在的节点池是否禁止回落：准入策略看不到 `HostCluster` 里节点池的 `forbidReplace`。文档写明：删除一旦发出，只能放行或一直等待。

  v1.15 正式版（计划 2026-12-08）发布后复核 `allowedOperations` 的语义（总体设计 11.3 带日期的事项）；若语义符合，另在 `CanUpdateMachine` 的响应里声明，让上游也看到这一意图，平台层的这三条保留。
- 这一节在阶段三，可按总体设计 11.6 裁剪；裁剪不影响 §12.4 与 §17.4 共用的 `kubeadm upgrade` 执行器（总体设计 4.6）。

### 12.6 回滚【已验证 1】（Q24）

**验证 1 的结论**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.4 节）：取 R-a：不用 ClusterClass 时把 KubeadmControlPlane 的 `spec.version` 从 v1.37.2 直接改为 v1.36.6，准入接受，控制器把三台逐台以旧版本重入，每台重入期间只剩 2 个成员、始终保持多数派，三台 Machine 的 `UpToDate` 都为真。顺序必须先控制面、后工作节点池：先降工作节点池时被 MachineSet 预检 `KubeadmVersionSkew` 阻断，而 `maxSurge: 0` 下旧节点已经删掉。把握中：只做了一次，etcd 没有一并降回 3.6。

降级时工作节点池不被 `ControlPlaneIsStable` 挡住：这项 MachineSet 预检只在控制面“正在升级”时阻断扩容，而“正在升级”只看 `spec.version` 是否高于 `status.version`，降级不算（验证 1 读源码，报告第 11.4 节；§23 待评审第 10 条，决定 H-6）。etcd 已跨小版本时的处理不变，见下文。

定义不变：恢复到升级前的 etcd 快照，加节点重置重入到旧版本；快照之后的写入丢失；不承诺 Kubernetes 版本降级（总体设计 4.5）。在 Cluster API 里的表达有两个候选：

| 候选 | 做法 | 依赖 |
|---|---|---|
| R-a：调低版本，经 rollout 重入（按验证 1 取 R-a） | 1. `UpgradePlan` 停住。2. 按 §13.3 的编排从升级前快照恢复 etcd，etcd 按快照记录的版本启动（此时各控制面可能有新有旧，新版本 apiserver 读旧数据）。3. 由 `EtcdRestore` 控制器把 KubeadmControlPlane 与各节点池的版本调回旧值（§12.2 规则 6 允许的两个身份之一），按 §11 的重入回到旧版本；先调控制面，后调各工作节点池（验证 1） | 不用 ClusterClass 时 KubeadmControlPlane 的准入不拦调低版本，控制器逐台以旧版本重入、etcd 保持多数派、Machine 都标为最新（验证 1 实测）；用 ClusterClass 时要给 Cluster 加 `unsafe.topology.cluster.x-k8s.io/disable-update-version-check` 注解（调研 12 第 5 条） |
| R-b：带外重装，再对齐版本（验证 1 未采用） | 暂停 Cluster（由 `EtcdRestore` 持有，§4.2），在每台主机上带外 `Reset(Reentry)` 后以旧版本重新加入，再像 §12.4 A 那样对齐 Machine 的 `spec.version` | 与 §12.4 A 相同：KubeadmControlPlane 还按每台 Machine 的 KubeadmConfig 判断，只改版本字段时，按版本写入的特性门控或钉住的 etcd `imageTag` 与按新版本算出的不一致即判为过期（验证 1 实测；`imageTag` 一项为代码层复现，见 §12.4） |

判定标准（验证 1）：直接调低 KubeadmControlPlane 的 `spec.version` 后，控制器逐台以旧版本重入、etcd 保持多数派、Machine 最终都标为最新，即取 R-a；否则取 R-b。两个候选都依赖 §13.3 的恢复编排，所以回滚与恢复一起在阶段二做原型。

**etcd 已跨小版本时**。失败的升级可能已经把部分成员升到 etcd 3.7，而全部升到 3.7 之后不能靠换二进制回退（§8.2 的事实）。R1 恢复时按快照元数据里的 etcd 版本启动（§13.3 第 7 步），回到 3.6。做不到时（例如旧版本的镜像已不在本机缓存），对这类升级只承诺恢复数据，不承诺回到旧版本，文档写明。

结论前对外只承诺“升级失败可恢复到升级前的数据”，标为需人工确认的破坏性流程（总体设计 4.5）。回滚由 `EtcdRestore` 对象发起（§13.3），经控制台批准与重新认证。

---

## 13. etcd 备份与恢复

### 13.1 位置与执行者【建议】（Q25）

- **执行者**：控制面主机上的主机 agent（总体设计 4.5）。provider 每次选一台健康、不在升级中的控制面主机下发 `EtcdSnapshot`；快照用上游的 `etcdctl snapshot save` 从本机成员取得，带完整性哈希（附录 A 第 13 条）。
- **周期**：每 6 小时一次（初值）；升级前另做一次；建集群、证书轮换之后各补一次（与总体设计 4.6 对 hub 的要求一致）。
- **目标**，可插拔，都不在该集群自己的节点上（总体设计 4.5）：

| 目标 | 说明 | 何时可用 |
|---|---|---|
| hub（默认） | 主机 agent 加密、签名后，按 RFC 0002 为 etcd 快照增加的那一类上传，经主机任务连接（`/host/v1/uploads/`）交给 hub。主机上传的协议归 RFC 0002（总体设计 4.5、11.5），所以单次大小上限、每个集群配额的执行点、由谁接收、写进内置仓库用哪个凭据，都以 RFC 0002 的 `etcd-snapshot` 类上传为准（RFC 0002 §5.5、§11.5、§14）。本文对它的要求见下面两条。数据落在仓库的数据盘，不进 hub 的 etcd，纳入 hub 备份集（总体设计 4.6） | 阶段二 |
| 挂载目录 | 每台控制面主机上同一路径挂载的网络文件系统；主机 agent 检查它确实是网络文件系统，本机块设备上的目录拒绝。限制：主机直接写这个目录，被攻破的控制面节点可以覆盖或删除快照，文档写明 | 阶段二 |
| S3 端点 | 随备份扩展 | 阶段三（总体设计第 5 节） |

- **本文对这一上传类别的要求**（数值与执行者由 RFC 0002 §5.5、§11.5、§14 定）：
  - 大小：etcd 快照可以接近 etcd 的数据量（总体设计 4.6：默认配额 2 GiB、建议上限 8 GiB），支持包上传的单个 512 MiB 不够；RFC 0002 §5.5 为 `etcd-snapshot` 类定的是单个至多 8 GiB（初值）。
  - 只用于 `EtcdSnapshot` 操作，上传与操作（任务对象 UID, 纪元, 序号）绑定，纪元未放行时不接收（§17.5）。
  - 写进内置仓库独立的路径 `matrspace-backups/etcd/<集群 ID>`，作为平台自有类型的 OCI 制品；只新建，不覆盖，不改标签。备份路径的凭据由备份控制器持有，在 `matrspace-backups/etcd/` 上的动作是 create、read、delete，不含 update，所以覆盖不了已有制品，也改不了标签；它与支持包路径的凭据分开（RFC 0002 §14 的支持包凭据只对 `matrspace-internal/supportbundles/` 有写权限）。
  - 控制面主机不持有任何仓库写凭据；网关也不持有备份路径的凭据（RFC 0002 §14）。
  - 每个集群的配额由管理员设置，备份与平台制品分开计量；超出时拒收并告警，不挤占平台制品的空间。
  - 过期删除由备份控制器按保留策略（§13.2），用备份路径的凭据执行；该凭据有 create、read、delete，没有 update（RFC 0002 §14）。
- **元数据与签名**。每份快照带一个元数据文件：集群 ID、时间、Kubernetes 与 etcd 版本、类别、快照的 digest 与大小、上传主机的 ID、包封后的数据密钥（§13.2）。主机 agent 用本机身份私钥对（digest、集群 ID、时间）签名。接收一方核对签名与主机身份（接收者是备份控制器，RFC 0002 §11.5）；恢复控制器在列出快照之前再核对一次，只列出签名有效、digest 一致的快照。

**“落在哪块盘”的回答**：默认目标下，落在 hub 内置仓库的数据盘。`matrctl` 首装时要求为仓库与备份指定一块与 etcd 分开的数据盘（或分区），首装文档写明容量估算。这个默认目标依赖 hub 仓库的长期形态（总体设计 4.10 的限期决定）：选 (a) 宿主机进程时，每台 hub 控制面各有一份，由 zot 的同步保持一致；选 (b) 集群内时，落在仓库的数据卷上。删除旧制品后的空间回收与同步，原定在验证 10 与阶段二原型里核对。验证 10 只测了扩展包的往返：zot 自带同步（轮询模式）带走了子制品与 referrer，删除后的空间回收与仓库垃圾回收没有测（[报告](../validations/10-oci-signing.md) 第 5.9、8 节）；所以同步一项只对扩展包测过，空间回收没有测，两项都留给阶段二原型核对。不满足时，快照改存 hub 主机上的独立目录（写入者同样按 RFC 0002 的这一上传类别），其余不变。

### 13.2 加密与保留【建议】（Q26）

**加密密钥归属**：用非对称加密，信封方式。

| 候选 | 做法 | 得失 |
|---|---|---|
| 对称密钥存在 hub 上 | 每个集群一把密钥，放在 `matr-capi-<集群名>` 的 Secret 里 | 恢复时不需要人提供密钥；但密钥与 hub 上的快照同在一处，与总体设计 4.6“快照的加密密钥与快照分开存放”不符 |
| 备份公钥，信封加密（建议） | `matrctl` 首装时生成两对备份密钥：一对给 hub 备份集，一对给成员集群的快照（日后可以再按集群分）。公钥放在 hub 上，私钥交给管理员离线保存，不留在 hub 上。每份快照用一个随机的数据密钥加密，数据密钥再用成员集群的备份公钥包封，包封结果放进元数据文件。包封算法与文件格式（例如 X25519 加 AES-256-GCM）在实现文档里写定 | hub 失守读不了旧快照（当然它可以直接读活的集群，见总体设计 4.2）；为一个成员集群做恢复，不会动到 hub 备份集的私钥；代价：恢复必须由持有私钥的人在本地参与（§13.3），恢复本来就要人确认；hub 上不能校验快照内容，只能校验签名、digest 与大小 |

**保留策略**（初值，按集群设在 `EtcdBackupPolicy` 上，它放在 `matr-capi-<集群名>`，所属集群由命名空间推出）：

| 类别 | 保留 |
|---|---|
| 定时快照 | 最近 28 份（每 6 小时一次时约 7 天） |
| 升级前快照 | 至少 2 份；每份保留到其后一次升级成功之后 30 天 |
| 集群删除后 | 30 天（§4.6） |
| 上限 | 每个集群 64 份；配额见 §13.1，超过时先删最旧的定时快照并告警，不删升级前快照 |

快照的清单可以由目标上的列表与元数据文件重建，所以 `EtcdBackupPolicy` 的 status 只放最近几次的摘要，丢了不影响恢复。

### 13.3 恢复的编排【待原型】（Q27）

Cluster API 不提供 etcd 恢复（调研 12 第 2 条）。总体设计 4.5 列了四个问题，本文给候选与工作假设，阶段二原型回答；结论前不承诺恢复时间。

| 问题 | 工作假设 | 备选 |
|---|---|---|
| 谁编排 | provider 里的恢复控制器，按 `EtcdRestore` 对象执行，经控制台批准与重新认证；主机侧动作是 `EtcdRestore` 操作 | — |
| 是否暂停 KubeadmControlPlane | 是：暂停整个 Cluster（由 `EtcdRestore` 持有，§4.2），所有 Machine 打 `skip-remediation`，MachineHealthCheck 加暂停注解（这三种开关见调研 12 第 3 条） | — |
| 其余控制面怎样重新加入 | R1：不重新加入。按 etcd 文档，所有成员从同一份快照恢复，成员关系按当前的控制面主机显式给出，形成一个新的逻辑集群；用 `--bump-revision` 与 `--mark-compacted`，让各控制器的缓存失效（附录 A 第 13 条） | R2：只在一台上恢复，其余控制面经重入重新加入。步骤多，且与“暂停 KubeadmControlPlane”冲突 |
| hub 上的 Machine 怎样对齐 | R1 在原主机上就地恢复，Machine 与主机的对应不变，不需要对齐。要处理的是集群内的对象：快照之后加入的节点在恢复出的数据里没有 Node 对象，快照之后移除的节点还有。恢复后重启全部 kubelet 让它们重新登记，删除没有对应 Machine 的 Node 对象 | 控制面主机本身丢失时（不是数据损坏，而是机器没了），恢复到新主机上：Machine 指向不存在的主机，复杂得多，1.0 不覆盖 |

R1 的步骤：

1. 人在控制台创建 `EtcdRestore`（放在 `matr-capi-<集群名>`，目标集群由命名空间推出），选快照。
2. **准备**：恢复控制器向每台目标控制面主机下发 `EtcdRestore(Prepare)`。主机 agent 生成一次性密钥对，私钥只在本机、仅 root 可读，恢复结束即销毁；公钥写进操作的 status，控制器汇总到 `EtcdRestore.status.recipients[]`。
3. **本地包封**：管理员在持有备份私钥的机器上运行 `matrctl etcd unwrap --restore <名>`：读快照元数据里包封的数据密钥与 `recipients[]`，用私钥解开数据密钥，再分别包封给这几把一次性公钥，写进 `EtcdRestore.spec.wrappedKeys[]`（这次写入要求重新认证，按 RFC 0001 §6.10 的逐次认证：`matrctl` 用 `login --fresh` 取得的令牌）。私钥不离开管理员的机器，hub 上只有密文。
4. **批准**：经控制台批准与重新认证，写进 `EtcdRestore.spec.approval`：批准者与批准时的 hub 纪元（`sequence`, `id`，§4.3）。准入核对批准者等于请求的用户，hub 上“请求的用户”取附加信息 `matrspace.com/user`（RFC 0001 §9.2，决定 H-7）。纪元与执行时不同即作废（§17.5）。
5. 冻结：暂停 Cluster 与 MachineHealthCheck；`UpgradePlan` 停住。
6. 每台控制面主机：停 apiserver 与 etcd 的静态 Pod，保留原数据目录的副本（直到恢复成功后人确认删除）。
7. 每台控制面主机：取快照，核对 digest 与签名；用一次性私钥解开数据密钥并解密；把 etcd 静态 Pod 的镜像改为快照元数据记录的 etcd 版本，用同版本的 `etcdutl snapshot restore` 恢复到新数据目录，成员关系相同。所需的镜像与 `etcdutl` 须已在本机缓存，§7.3 保留当前与目标两个版本，正好覆盖升级失败后的回滚。用完即销毁一次性私钥与解出的数据密钥。
8. 启动 etcd，确认多数派、成员列表，运行版本等于快照记录的版本；启动 apiserver。
9. 逐台重启全部节点的 kubelet；删除没有对应 Machine 的 Node 对象。
10. 解除冻结前，provider 核对 KubeadmControlPlane 与 Machine 的 condition，人确认后解除。

原型要回答的判定标准：步骤 1–10 在 3 控制面、20 节点的集群上可重复成功；恢复后 KubeadmControlPlane 不发起 rollout；恢复后工作负载控制器没有按旧数据做出破坏性操作之外的意外动作（这一条要列出观察到的行为）；1.36（etcd 3.6.x）升 1.37（etcd 3.7.0）在第 2 台控制面失败后，经 R1 加 R-a 回到 1.36，etcd 的运行版本等于快照元数据里的版本；耗时作为恢复时间目标的输入。

---

## 14. 节点故障处置

### 14.1 MachineHealthCheck 的配置【建议】（Q28）

平台为每个自建集群建两个 MachineHealthCheck：控制面一个，全部工作节点池一个（选择器写“带 `cluster.x-k8s.io/deployment-name` 标签”，示例见附录 B.5）。都用外部修复：`spec.remediation.templateRef` 指向本集群的 `HostRemediationTemplate`。这样 MachineHealthCheck 只负责判定，不删除 Machine；它按模板创建一个与 Machine 同名同命名空间、属主为该 Machine 的修复对象，节点恢复健康时再删掉它（附录 A 第 4 条）。

**外部修复的后果**。设置 `templateRef` 后，MachineHealthCheck 不再给不健康的 Machine 置 `OwnerRemediated`，而 KubeadmControlPlane 只修复 `OwnerRemediated` 为假的 Machine（附录 A 第 23 条）。所以 KubeadmControlPlane 自己的修复逻辑，连同上游的前置规则（至少两台控制面、不破坏 etcd 多数派等，调研 12 第 3 条）与 `remediation.maxRetry`、`retryPeriodSeconds`，在外部修复下都不运行。前置检查改由 provider 执行（§14.2），重试次数与间隔由 `HostRemediationTemplate` 承载。

| 字段（v1beta2） | 工作节点 | 控制面 | 理由 |
|---|---|---|---|
| `checks.unhealthyNodeConditions` | `Ready` 为 `False` 或 `Unknown` 持续 5 分钟 | 同左 | 初值 |
| `checks.nodeStartupTimeoutSeconds` | 3600 | 3600 | 上游默认 10 分钟（附录 A 第 4 条）。离线主机首次导入镜像较慢，10 分钟会把正常装机中的 Machine 判为不健康 |
| `remediation.triggerIf.unhealthyLessThanOrEqualTo` | 40% | 1 | 上游默认 100%，即不设上限（调研 12 第 3 条），必须显式设置。工作节点超过四成同时不健康更像是网络问题，这时只告警不修复 |
| `remediation.templateRef` | `HostRemediationTemplate` | 同左 | 外部修复 |

节点池之外，provider 自己再限两次：

- 破坏性处置在一个池内同时至多 `HostPool.spec.remediation.maxConcurrent` 个（默认 1）。
- 集群有处于 `Running` 的 `UpgradePlan` 时，该集群的破坏性自动修复暂停，`HostRemediation` 直接进入 `AwaitingDecision`。升级的 `maxUnavailable` 与自动修复各算各的，同时进行就可能有两台同时不可用。

凡是会让 Node 对象短暂消失而 Machine 仍在的流程（目前只有 §13.3 的恢复），先给 Machine 打 `skip-remediation`：Node 对象被移除会立即触发修复（调研 12 第 3 条）。

### 14.2 HostRemediation 的处置流程【建议】（Q28）

“自动修复”在这里指不经人确认的破坏性处置（同机重入、移除 Machine 并补位），与不破坏状态的重启分开（§25 第 6 条）。

| 情形 | 默认 | 本池开启自动修复时 |
|---|---|---|
| 主机 agent 可达（kubelet 或运行时故障） | 自动做不破坏状态的修复：`RestartService` 依次重启 kubelet、containerd，次数与间隔按 `HostRemediationTemplate`（初值每台每小时至多 2 次）。无效时 `HostRemediation` 进入 `AwaitingDecision`，告警；人选择 `Reenter`（同机重入，按重入语义保留数据）或 `Dismiss` | 无效后自动同机重入，受不健康数量上限与并发上限约束 |
| 主机 agent 不可达（掉电、坏盘） | 不删 Machine。`Host` 标为待人工处置并告警。人选择：`Wait`（继续等）、`Retire`（确认报废：跳过清理强制移除 Machine，主机进入 `Retired`，重新入网前不可再被认领）。池里有空闲主机时，节点池随后用它补位 | 池里有空闲主机时，不可达超过 30 分钟（初值）后自动移除 Machine（跳过清理）并用空闲主机补位。主机不置 `Retired`，进入 `PendingDecision`；重新上线后先做一次不清除数据的 `Reset(Reentry)`，再由人选择回收回池或报废（§4.3、§5.2）。没有空闲主机时同默认。这是总体设计 4.5 表中“不可达”一行在开启自动修复时的例外（§25 第 27 条） |

- **控制面**：不破坏状态的重启照样自动进行；任何破坏性处置（重入、报废）都要人确认，开启自动修复也不例外。外部修复下上游的前置规则不运行（§14.1），provider 在删除控制面 Machine 之前自己检查，不满足即拒绝删除并告警：控制面副本数 ≥ 2；经连接 (1) 查 etcd 成员，删除这一台之后健康的投票成员仍过半；没有其他正在删除的控制面 Machine；KubeadmControlPlane 的 `Available` 为真。人确认且检查通过后，provider 删除这台控制面 Machine，KubeadmControlPlane 摘除 etcd 成员并补建，新 Machine 认领预留的同一台主机（可达时）或另一台资格有效的主机（报废时）。
- **人的决定**写在 `HostRemediation.spec.decision` 上（动作、决定者、作出决定时的 hub 纪元（`sequence`, `id`），§4.3）。准入核对决定者等于请求的用户，hub 上“请求的用户”取附加信息 `matrspace.com/user`（RFC 0001 §9.2，决定 H-7）。hub 准入策略要求 `console` 通道加浏览器会话与重新认证（已列入 RFC 0001 §6.10 的清单，§24 第 8 条）；决定带的纪元与当前不同即作废（§17.5）。mcp 通道经 ApprovalRequest 写决定，是 RFC 0001 §12.3 开的一处例外，已接受（§24 第 11 条，决定 H-2；RFC 0001 §17 第 19 条）。
- 禁止回落的节点池上，provider 执行决定时代为在这台 Machine 上写放行注解 `lifecycle.matrspace.com/replace-approved`，值为 `HostRemediation/<名>/<uid>`（决定本身已经过重新认证，§12.5；hub 准入接受的三种写入者之一）。
- 以上默认值替代总体设计 4.5“节点故障处置”里原待本文确认的部分，已写入总体设计修订 7（§25 第 27 条，决定 H-3）。

### 14.3 排空节点的承载对象【建议】（Q29）

RFC 0001 §13 指出：排空节点是多步的命令式过程，放不进 ApprovalRequest 的“有界 API 写请求”。本文给一个声明式的承载对象 `NodeMaintenance`（`ops.matrspace.com`，放在 `matr-capi-<集群名>`），只用于自建集群。目标集群由命名空间推出，不另设 `clusterRef`：

| 字段 | 内容 |
|---|---|
| `spec.nodeName` | 目标节点。控制器在执行前核对它属于该集群（核对 Machine 的 `status.nodeRef`），不属于即置 `Failed` |
| `spec.action` | `Drain`（封锁并排空）、`DrainAndRestart`（排空后对节点所在主机做 `RestartService`）、`Cordon` |
| `spec.release` | 完成后 `Uncordon` 还是保持封锁 |
| `spec.drain` | 排空告警时限；是否跳过挂本地卷的 Pod 由 MachineDrainRule 一类规则决定（附录 A 第 6 条），这里不提供“强制” |
| `status` | 阶段、被驱逐与被 PDB 阻塞的 Pod 列表摘要 |

- **执行者**。生命周期控制器在对象创建（经 mcp 通道时即人批准 ApprovalRequest）之后，以控制器自己的身份经连接 (1) 执行。这与 `UpgradePlan` 同类：人批准的是一个声明式对象，控制器按对象调谐，不是替某个用户在后台执行命令。RFC 0001 §5.2 第 3 点已确认它不属于排除的“代用户异步执行”。
- **纳管集群不提供**。平台不接管纳管集群的生命周期（总体设计 4.4、4.5），agent 不执行命令式的多步操作（RFC 0002 §18 第 12 条），1.0 不提供经平台的排空，维持 RFC 0001 §12.3 成员集群表里的“拒绝”。纳管集群的管理员在自己的集群里排空。
- 这样“排空节点”在自建集群上就是一条“创建 `NodeMaintenance`”的写请求，有界，可以经 ApprovalRequest 审批。`mcp` 身份对它的权限按 RFC 0001 §12.3 的格式写在 §21。

---

## 15. 证书轮换与控制面节点上的平台配置

### 15.1 成员集群【建议】（Q30）

| 证书 | 谁轮换 | 怎样 |
|---|---|---|
| kubeadm 证书（apiserver、etcd、front-proxy 客户端等） | provider 编排，主机 agent 执行 | 主机 agent 每天上报到期时间。任一控制面主机剩余不足 60 天（初值）时，provider 逐台下发 `RenewCertificates`，上一台的控制面门禁（§11.3 第 7 条）通过后再下一台；剩余不足 30 天仍未续期即告警。每次重入与升级都会重新签发这台主机的证书，所以经常升级的集群很少需要这一步 |
| kubelet 客户端证书 | kubelet 自己轮换 | — |
| 管理员 kubeconfig（`<集群名>-kubeconfig`） | KubeadmControlPlane | 有效期一年，剩余不足 6 个月时在调谐中重新生成（附录 A 第 8 条） |
| 各 CA | 不自动轮换 | 长期有效；更换不在 1.0 范围内 |

不设 KubeadmControlPlane 的 `rollout.before.certificatesExpiryDays`（附录 A 第 8 条）：它会让控制面全部重置重入一遍（总体设计 4.6）。

### 15.2 hub【建议】（Q31）

**结论：定时自动执行，告警兜底。**

- `matrctl` 首装时在每台 hub 控制面主机上安装一个 systemd 定时器，每天运行 `matrctl hub certs renew --if-expiring-within 30d`，各节点错开时刻（按节点序号间隔 2 小时，初值）。
- 三节点时，续期前用本机 `admin.conf` 在 hub 的 kube-system 里取一个租约，同一时刻只有一台在重启静态 Pod；取不到租约（apiserver 不可用）时单节点照常执行，多节点跳过本次并告警。
- 续期前备份 `/etc/kubernetes/pki`，失败时恢复并告警。
- hub 侧检查在剩余不足 45 天时告警（总体设计 4.6 的“到期告警：hub 侧检查”），作为定时器失效时的兜底。
- 理由：离线站点里证书过期是常见的整站故障（总体设计 4.6），告警后靠人执行，在没有值守的站点上等于没有保护；续期只造成静态 Pod 秒级的重启。管理员可以关掉定时器，改为告警后手动执行。

### 15.3 控制面节点上的平台配置文件【建议】（Q32、Q33）

审计策略（总体设计 4.2“自建集群由 provider 默认下发审计策略”）与直连模式的认证配置（RFC 0001 §6.7 规定内容，本文负责下发）用同一个做法：

1. **参数在建集群时一次设好**。平台生成的 KubeadmControlPlane 的 `clusterConfiguration.apiServer` 一律带审计策略文件、审计日志与认证配置文件的参数和挂载，指向平台管理的目录 `/etc/kubernetes/matrspace/`（用户的引导文件不能写进这个目录，§5.6）。即使直连模式没有开启也设好，因为事后再加参数要改 kubeadmConfigSpec，等于一整轮控制面重入。
2. **文件内容由 provider 管理**，按 `HostCluster.spec.nodeConfig` 渲染，以 `ApplyNodeConfig` 任务写到每台控制面主机。新加入的控制面在 `Bootstrap` 执行 kubeadm 之前先写好（§5.6），所以文件内容不进 KubeadmConfigSpec，改内容不触发 rollout。
3. **生效方式**：审计策略文件的修改要重启 apiserver，provider 逐台重启并过控制面门禁。认证配置文件被修改后，apiserver 自动重新加载认证器（附录 A 第 20 条），所以只写文件，不重启；§22.3 的用例验证这一点。

认证配置允许零个认证器（附录 A 第 21 条）。所以直连模式未开启的集群也带 `--authentication-config`，文件里不含平台签发方的条目；日后开启直连只改文件内容，不需要一轮控制面重入。`--authentication-config` 不得与 `--oidc-*` 并用（总体设计 4.2），平台生成的配置不带 `--oidc-*`，准入策略拒绝用户加上它（§5.6）。

**配置里的 CA 从哪里取，以及根 CA 更换时怎样下发**。证书层级与根 CA 的更换流程归 RFC 0002（§4.3、§4.7），认证配置的其余内容归 RFC 0001 §6.7，本文只负责按它们的规定下发：

- 认证配置里的 CA 取自信任包的入口信任锚（`ingressAnchors[]`，RFC 0002 §4.3）：成员 apiserver 访问的是 hub 入口上的发现地址，用户自带入口证书时，平台根 CA 验不过它。
- 节点镜像源配置里的仓库 CA 取自信任包的平台根（`platformRoots[]`）：内置仓库证书由服务端中间 CA 签发（RFC 0002 §4.3）。
- provider 观察信任包的版本。版本变化时，按新内容渲染这两类文件，以 `ApplyNodeConfig` 写到受影响的主机：认证配置只写控制面主机，仓库 CA 写全部主机。逐台进行，认证配置不重启 apiserver（附录 A 第 20 条）。
- 根 CA 更换（RFC 0002 §4.7）：阶段 1 的信任包同时含新旧两根，provider 据此把两类文件改为新旧两根并存；阶段 3 的信任包只含新根，provider 去掉旧根。阶段 2 的切换不改这两类文件。
- provider 在 `HostCluster.status` 里报告各节点已写入的信任包版本。RFC 0002 §4.7 阶段 1 进入阶段 2 的条件除“全部 `Connected` 的集群与主机都报告了新版本的信任包”外，已含“全部自建集群的直连认证配置已更新（provider 报告每台控制面主机上的 `ApplyNodeConfig` 已完成）”。RFC 0002 §4.7 阶段 1 的条件已含全部节点的仓库 CA，按本节报告的信任包版本判断：全部自建集群的全部主机，节点镜像源配置里的仓库 CA 都已含新根，即各节点已写入的信任包版本不低于阶段 1 发布的版本。

---

## 16. 存储驱动的重入测试【建议】（Q20）

**验证 1 的结论**（2026-11-15，[报告](../validations/01-host-provider.md) 第 11.3 节）：local-path 在 Ubuntu 24.04（三次）、Rocky 9、Debian 13（各一次）上通过下文测试定义第 3 条：节点名不变（Node 对象重建）、Pod 回到原节点并 Ready、校验和一致、PV 与 PVC 不多不少、主机目录与 PV 一一对应；按本节“前提是通过上述测试”，阶段一的默认取 local-path。第 4 条（只记录）：Ubuntu、Debian 13 上重入窗口内删除的 PVC 停在 Terminating，节点回来后 local-path 删掉目录，没有留下目录；Rocky 9 没有执行成。把握中：Rocky 9、Debian 13 各一次，只测了 local-path，Alma 9 没有覆盖。

总体设计 4.5 不变量第 4 条：集群模板允许的每个存储驱动，都要通过“Node 对象被删除后同名重入，原有卷仍可挂载”的测试，并纳入每晚的升级路径。

**测试的定义**（装机矩阵的升级路径里运行，§22.2）：

1. 在节点 N 上用该驱动建一个单副本 StatefulSet，挂本地卷，写入数据并记录校验和。
2. 对 N 做一次完整的重入（经 `UpgradePlan`，或同版本的强制重入）。
3. 断言：节点名不变；Pod 回到 N 并 Ready；数据校验和一致；集群里没有多出或少了 PV、PVC、驱动自己的卷对象；主机上没有孤儿卷或孤儿目录（对照驱动的数据目录）。
4. 另跑一个负向用例：重入窗口内删除一个 PVC，记录驱动在主机上留下了什么（调研 12 第 25 条勘误指出 local-path 与 LocalPV-LVM 会留下目录或逻辑卷）；结果写进文档，作为已知限制或修复项。

**候选驱动**：

| 驱动 | 前提 | 预期 |
|---|---|---|
| local-path-provisioner | 默认按主机名亲和 | 主机名不变则理论上可挂（调研 12 第 25 条，推断），须实测；验证 1 实测通过测试定义第 3 条（Ubuntu 24.04、Rocky 9、Debian 13） |
| OpenEBS LocalPV Hostpath | 同上；上游提到节点移除后带盘加回的情形（调研 12 第 25 条勘误） | 须实测 |
| TopoLVM | 控制器必须加 `--skip-node-finalize`，否则 Node 删除时 PVC 与 LogicalVolume 资源被删、盘上留下孤儿卷（调研 12 第 24 条） | 加参数后须实测 |

**阶段一的默认**：local-path，前提是通过上述测试（验证 1：已在三种一级系统上通过，按此取 local-path）；不通过换 OpenEBS LocalPV Hostpath；两者都不通过时，阶段一出口的默认模板不带本地卷驱动，文档写明，并在第 10 周重排时报告。

**已知限制**（测试定义第 4 条的结果；验证 1，报告第 8.2、11.3 节；§23 待评审第 13 条，决定 H-6）：重入窗口内删除的 PVC，要等节点回来后才由驱动清理目录；节点不回来时 PV 与目录会留着（推断）。OpenEBS LocalPV Hostpath 与 TopoLVM 没有测（上表“须实测”）。

**健康检查的声明**放在 `ClusterTemplate` 组件清单的存储驱动条目上，字段见 §18：CSI 驱动名（核对该节点的 CSINode 已登记）、节点插件 DaemonSet 的定位方式（命名空间与标签选择器，核对该节点上匹配的 Pod Ready）、主机数据目录、等待上限；前两项在驱动有对应组件时填写。阶段一固定的内置组件清单用同一结构。组件清单是 `ClusterTemplate` 的一部分，归本文；扩展包的格式归 RFC 0003，条目只按扩展名与版本引用扩展包（RFC 0003 §13 “集群模板组件”一行），不需要另设组件清单格式。

**驱动的主机数据目录**。存储驱动在主机上的数据目录（例如 local-path 的根目录）必须落在 `Host.spec.storage` 声明的本地卷目录内。组件清单的存储驱动条目写明这个目录（§18 的 `hostDataPaths`），provider 在认领前核对，不符即拒绝认领。不在声明范围内的目录，回收时不会被清除（§11.2）。

---

## 17. hub 自身

### 17.1 执行库的边界【建议】（Q35）

总体设计 4.6：“共用的是执行库，编排是两套”。`internal/hostops` 的边界：

| 在 hostops 里 | 不在 hostops 里 |
|---|---|
| 预检引擎与 §6.2 的检查目录 | 跨主机的编排：顺序、门禁、并发 |
| 制品的校验、落盘、镜像导入、离线软件源安装（§7） | 与 Cluster API 的交互（钩子、readinessGates、认领） |
| containerd、kubelet 的配置与 systemd 单元 | 与 hub API 的任何交互 |
| kubeadm 各阶段的封装：init、join、upgrade apply、upgrade node、reset、certs renew | 任务的拉取与上报（主机 agent 自己的部分） |
| §11.2 的白名单清理与安装清单 | |
| etcd 快照与恢复的主机侧原语 | |
| kube-vip、节点本地代理（§9.5 已定为不提供，这一项不做）、平台配置文件的渲染与写入 | |
| 本地审计的写入 | |
| CNI 适配层的主机侧部分 | |

使用方：主机 agent（由 `HostTask` 驱动）与 `matrctl`（由本地命令驱动）。`kubeadm upgrade` 执行器在 hostops 里，是正式代码，裁剪原地更新时不得连带裁掉（总体设计 4.6）。

### 17.2 首装【细化；第 7、8 步为建议】

`matrctl hub install` 在首台主机上执行，依次（决定 H-2：第 6 步与用 Helm 安装的参数都补上认证源的主机名，Kubernetes 版本取自建集群的默认版本；其余按原文采纳）：

1. 用内置根公钥验离线包与版本清单（总体设计 4.10）。
2. `Hub` 档预检；授权的修复项。
3. 生成或导入平台根 CA，用它签出五个中间 CA（RFC 0002 §4.3）；生成两对备份密钥（hub 备份集与成员集群快照各一对），私钥导出给管理员（§13.2）。
4. 以 systemd 运行内置仓库，从离线包目录导入平台制品（总体设计 4.10 的“落盘导入”第一种用法）。
5. 安装 containerd、kubelet；系统镜像从离线包目录导入。
6. `kubeadm init`，`controlPlaneEndpoint`、对外入口地址与认证源的主机名必填（总体设计 4.6；认证源是与入口不同的另一个域名或 IP，RFC 0001 §6.10，决定 H-2）；入口方式与成员集群相同的三选一；etcd 版本按 §8.2；Kubernetes 版本取总体设计 7.1 自建集群的默认版本（§10“对版本基线的影响”，决定 H-2）。
7. 安装 CNI（1.0 为 Cilium，决定 T-4（2026-12-06），§10）与 cert-manager（内核依赖）、内核的 chart；然后按 RFC 0003 §12.3 的约束安装集群生命周期系统扩展 `cluster-lifecycle`（组成见 §17.7；总体设计 3.2：系统扩展在阶段一由引导流程直接安装）：
   - **release 名与命名空间**：用 Helm 4 SDK 装成一个 hub 侧 release，release 名等于扩展名 `cluster-lifecycle`，命名空间 `matr-ext-cluster-lifecycle`。上游清单写死的命名空间在打包时改为这个命名空间，不申明额外命名空间。这个扩展没有成员集群侧组件，所以没有 `<名>-cluster` 的 release。
   - **CRD**：不经 chart 的 `crds/` 目录，由 `matrctl` 以 server-side apply 安装，字段管理者 `matr-extension`，带注解 `extension.matrspace.com/installation-uid: stage1:cluster-lifecycle`。`ops.matrspace.com` 的四个 CRD 不在其中，它们由内核安装（§21）。
   - **标签**：全部对象带 `extension.matrspace.com/name: cluster-lifecycle`。
   - **镜像引用**：写成内置仓库地址加 `@digest`，与阶段二 post-renderer 的改写结果逐字相同（RFC 0003 §3.6），接管时 Pod 模板不变。
   - RFC 0003 §12.3 约束第 5 条（内置模块的前端按扩展点编写）不涉及本扩展；集群创建向导是内置模块，照那一条执行。
   - 阶段一没有扩展框架后端，RFC 0003 §7.3 的三道强制不施加；阶段二接管（RFC 0003 §12.3 的接管流程）时按 §17.7 的例外清单施加。
8. 预置 TrustRoot `matrspace` 与 Catalog `matrspace`（RFC 0003 §4.2、§5.1）：TrustRoot 的公钥取自第 1 步已验签的版本清单；Catalog 指向第 4 步导入一方扩展的内置仓库路径，签名者为 TrustRoot `matrspace`。阶段一的内核已带这两个 CRD 时就在这一步写入；还不带时，改由阶段二的内核升级流程用同样的来源写入。
9. 安装 §15.2 的证书续期定时器；可选开启时间源（§6.3）。
10. 配置备份集的定时任务与目标（总体设计 4.6）。
11. 输出登录地址与后续步骤。

**用 Helm 装在已有集群上的 hub**。没有 `matrctl` 引导的 hub 主机（RFC 0002 §4.3），也就没有第 1–11 步。认证源的主机名与入口地址一样，由安装参数给出，必填（RFC 0001 §6.10，决定 H-2）。系统扩展与信任根由 `matrctl hub prepare` 处理，在任一能访问该集群的终端执行，用用户的集群管理员凭据：

1. 用 `matrctl` 内置的根公钥验离线包与版本清单。
2. 把平台制品导入 hub 使用的仓库（内置仓库或用户自带的仓库，总体设计 4.10）。
3. 执行上面的第 8 步：预置 TrustRoot `matrspace` 与 Catalog `matrspace`。只纳管的用户也执行这一步，阶段二安装一方扩展要用。
4. 带 `--with-lifecycle` 时执行上面的第 7 步里安装 `cluster-lifecycle` 的部分，约束完全相同。只纳管的用户不带。

`matrctl hub install` 的第 7、8 步与它共用一段代码，所以两种 hub 上阶段一装下的对象相同，阶段二按同一个流程接管。带 `--with-lifecycle` 的前提是主机能经四层直通的入口连到网关（RFC 0002 §5.2），并能访问 hub 使用的仓库；不满足时这个 hub 只用于纳管。

### 17.3 扩到三控制面与换节点【建议】（Q35）

- **扩容**：在一台现有 hub 控制面上运行 `matrctl hub join-command`，得到一次性的加入材料（kubeadm 的 token 与证书密钥，带有效期）；在新主机上运行 `matrctl hub join <材料>`：验包、预检、导入制品、`kubeadm join --control-plane`；仓库长期形态选 (a) 时同时启动本机的仓库实例并加入同步。不需要 SSH。
- **换节点**：旧节点健康时**先加后减**：先加入新节点（四个成员，多数派为 3，期间仍能容忍一台故障），再在旧节点上 `matrctl hub leave`（摘除 etcd 成员、`kubeadm reset`、白名单清理）。旧节点已坏时先减后加：在存活节点上 `matrctl hub remove-node <名字>` 摘除成员与 Node 对象，再加入新节点。
- 每一步前后都做一次备份集（总体设计 4.6）。

### 17.4 Kubernetes 升级【建议】（Q35、Q36）

**三节点 hub 的方式：kubeadm 的标准高可用升级流程，就地进行，不做重置重入。** 理由：hub 不由 Cluster API 管理，没有“不可变替换”的约束；就地升级不需要摘除与重建 etcd 成员，风险窗口小于重入；所用的 `kubeadm upgrade` 执行器与单节点 hub、成员集群单控制面（§12.4 A）是同一个（验证 1：成员集群单控制面的 §12.4 A 原样不成立；改过的 A 按决定 A-2 作为阶段二候选 A′，转正条件见 §12.4）。这个执行器不假定 kubeadm-config 里的 `proxy.disabled` 仍为真，处理方式随 C 线实现写定（同 §12.4 转正条件 ② (4)）；hub 不由 Cluster API 管理，推断这个字段还在，没有实测（决定 H-4）。（决定 H-2：所选 CNI 换次版本时，CNI 先于第 4 步升级，见表第 5 步；用 Helm 装在已有集群上的 hub，CNI 由用户管理，不受这一条约束。）

| 步 | 单节点 | 三节点 |
|---|---|---|
| 1 | 升级预检（hub 档）。其中的扩展检查按目标平台版本列出不兼容的扩展，即总体设计 10.3 的“目标内核版本”检查，与成员集群 Kubernetes 升级的 U-12 不是一回事（§6.5） | 同左，三台都做 |
| 2 | 备份集 | 同左 |
| 3 | 导入新版本的离线包，`StageArtifacts` 的本地等价步骤 | 三台都做 |
| 4 | 先把 kubeadm-config 里的 etcd `imageTag` 改为新版本元组的值，再 `kubeadm upgrade apply`（§8.2 取 A 之后，kubeadm 按 kubeadm-config 里的 `imageTag` 决定 etcd 的版本，不改时 etcd 保持不变；推断，没有测，实现时验证；§23 待评审第 18 条，决定 H-6），换 kubelet 并重启，健康检查 | 同左先改 `imageTag`；第一台 `upgrade apply`；第二、三台逐台 `upgrade node`。每台在换 kubelet 前封锁并排空本节点，之后解除；VIP 持有者重启 kubelet 之前先交出 VIP（§9.3，决定 H-6） |
| 5 | 升级 CNI、内核与 `cluster-lifecycle`（版本元组；阶段二起由内核升级流程改写它的 Installation，RFC 0003 §12.1）。所选 CNI 换次版本时，CNI 改在第 4 步之前升级，新版本的测试范围须同时含起点与目标（§10“对版本基线的影响”，决定 H-2） | 同左 |

**验证 1 的实测**（报告第 8.2 节；§23 待评审第 18 条，决定 H-6）：三节点 hub 的就地流程 1.36.6 → 1.37.2 成功，每台约 190–210 s，etcd 3.6.11 与 3.7.0 混跑正常，工作负载不受影响；端点中断只在 VIP 持有者重启 kubelet 时出现（§9.3）。

**编排方式**：每台 hub 主机上由 `matrctl` 本地执行本机的步骤，不依赖网关与平台 API；三节点时，跨节点的顺序与门禁用本机 `admin.conf` 访问 hub 的 kube-apiserver（高可用的 hub 在逐台升级期间 apiserver 可用），计划与锁放在 kube-system 的一个 ConfigMap 里。管理员按 `matrctl` 给出的顺序在各台上执行；提供可选的 `--ssh` 由一台代为在其他节点执行，默认关闭。apiserver 不可用时多节点流程停下，只允许单节点的本地步骤。

### 17.5 从备份集恢复后的生命周期冻结【建议】（Q37、Q46、Q47）

总体设计 4.6 灾备 (b)：hub 从较旧的快照恢复后，Cluster API 与本 provider 可能按过期状态调谐：重建已删除的 Machine、重新认领已释放的主机、对已升级的节点再次重置。总方案与恢复流程的先后在 RFC 0002 §12：`matrctl restore` 在控制器启动之前写入恢复围栏：新的 hub 纪元、暂停全部 Cluster API Cluster、作废未用完的入网凭据与未使用的恢复窗口，并删除全部按认领授予引导数据的 Role 与 RoleBinding（按 `cluster.matrspace.com/bootstrap-grant` 标签选择，决定 H-4），放行后由 provider 按 §5.1 重建（RFC 0002 §12.1 第 6 步）。之后逐集群核对差异，逐集群放行（RFC 0002 §12.6）。纪元一律取自 `HubEpoch/current`（`sequence`, `id`，RFC 0002 §12.1）；`Recovery` 只记一次恢复，以及逐集群、逐主机池与扩展子系统的放行（RFC 0002 §12.1）。放行只有一个来源，写在 `Recovery.spec.clusters[]` 与 `spec.hostPools[]`（RFC 0002 §12.6），主机 agent 经 `/host/v1/info` 得知本主机的放行状态（RFC 0002 §11.5）；本文不另设冻结标记，按这个来源执行。provider 与主机 agent 一侧的规则如下。

**四道防线**：

1. **暂停**。围栏设的暂停属契约意义上的暂停（§4.2），provider 不调谐，不写任何操作。
2. **provider 与网关的围栏**。hub 纪元变化后、主机被放行之前，provider 只向它写只读的 `Preflight` 与 `CollectDiagnostics`，也不执行回收，即使对应的 Cluster API Cluster 已被人工解除暂停。放行之前，网关在 `/host/v1/hub/` 上拒绝主机读 Secret，不论 RBAC 是否允许（RFC 0002 §11.4）；所以即使有一份引导数据的授权没被围栏删掉，也取不到。
3. **人工决定随纪元作废**。`UpgradePlan` 的批准、`HostRemediation` 的决定、`HostAction`、`EtcdRestore` 的批准都带作出决定时的纪元（`sequence`, `id`），控制器只执行两个字段都与当前纪元相同的决定。所以恢复前作出的决定全部作废，放行之后也要重新作出。这些决定不进审计重放：重放的是吊销类操作（见下文“审计重放”），不是批准。
4. **主机 agent 的自保**。主机 agent 把最后见到的纪元记在状态文件里（§5.8）；纪元变化后、本主机被放行之前，只执行只读的 `Preflight` 与 `CollectDiagnostics`，其余操作（含不与集群绑定的 `Retire`、`Remediate`）一律等放行；放行后以新纪元重置序号基线（§5.5、RFC 0002 §11.5）。另外，操作的前置条件与状态文件里的当前绑定不一致即拒绝（§5.5）。所以即使 hub 认为某台主机仍属于 Machine M，而主机已在快照之后被释放、回收、再被另一个集群认领，针对 M 的任何操作都会被拒绝，包括 `ApplyNodeConfig` 这类非破坏性的写入。

**主机的放行**。被认领的主机随所在集群的生命周期放行；没被任何集群认领的主机由平台管理员在 `Recovery.spec.hostPools[]` 里按主机池放行（RFC 0002 §11.5、§12.6；§24 第 14 条）。主机 agent 经 `/host/v1/info` 得知本主机的放行状态，由网关按 `Host.spec.claim` 与 `Recovery` 算出（RFC 0002 §11.5）。

**差异报告**（RFC 0002 §12.3 交给本文的格式与修正工具）。放行之前，provider 为每个自建集群生成一份报告，每台相关主机一行，列出三方的说法：

| 列 | 来源 |
|---|---|
| `Host.spec.claim`、`reservation`、`reclaim` 与对应的 Machine | hub |
| 本地绑定（集群 ID、Machine UID、节点名），kubelet 与 etcd 的版本；已完成的（任务对象 UID, 纪元, 序号）（RFC 0002 §11.5、§12.3，决定 H-4） | 主机 agent |
| 成员集群里的 Node | agent |

| 差异 | 修正动作 | 执行方式 |
|---|---|---|
| hub 上仍被认领，主机报告未绑定或绑定到别的集群 | 解除 hub 上的认领，不向主机下发清理 | `HostAction: ReleaseClaim`。之后删除这台 Machine 时，`HostMachine` 的终结器发现认领已解除，直接移除终结器，不下发 `Reset` |
| 快照之后删掉的 Machine 在 hub 上又出现 | 同上，再删除这台 Machine | 同上 |
| 主机与 Node 已是新版本，hub 上的 Machine 与节点池还是旧版本 | 把版本字段改为实际版本 | 平台管理员按 §12.2 规则 6 的例外逐次重新认证修改。改完后 KubeadmControlPlane 是否认为 Machine 已是最新：与 §12.4 A 相同，KubeadmControlPlane 还按每台 Machine 的 KubeadmConfig 判断，只改版本字段时，按版本写入的特性门控或钉住的 etcd `imageTag` 与按新版本算出的不一致即判为过期（验证 1 实测；`imageTag` 一项为代码层复现，见 §12.4） |
| 快照之后入网的主机，hub 上没有 `Host` | 重建主机对象 | 它以 `Adoption` 类型的 Enrollment 列出（RFC 0002 §12.5）。平台管理员批准接管后，provider 按 Enrollment 与主机 agent 的上报重建 `Host`：沿用证书里的主机 ID，指纹取上报值，`disposition=Quarantined`，控制面资格不恢复；主机报告的本地绑定列进这份报告 |
| 快照之后新建的集群 | 见 §20 | — |

`matrctl recovery lifecycle-report <集群>` 输出这份报告。`ReleaseClaim` 只在 hub 处于该集群未放行的恢复纪元、且主机报告的绑定与 hub 不同时才被接受。报告处理完后，平台管理员在 `Recovery.spec.clusters[]` 里放行该集群的生命周期（RFC 0002 §12.6）。没被认领的主机另列一节，供平台管理员按主机池放行（RFC 0002 §12.6）。

**审计重放**。重放与核对由 RFC 0002 §12.4 的一个工具完成，各 RFC 提供自己的条目。provider 一侧需要重放的吊销类操作列在下表，由 RFC 0002 列入 §12.4 的清单（RFC 0002 §12.4 合并清单的“RFC 0004 §17.5”一行已列入下表全部条目；人工决定不进清单的规则见该表后的说明，与本节表后一句一致）：

| 操作 | 恢复后不重放的后果 |
|---|---|
| 撤销控制面资格（清除 `Host.spec.roles.controlPlane`） | 已撤销资格的主机又能被控制面 Machine 认领，拿到集群 CA 与 etcd CA 的私钥 |
| 把主机置为 `Quarantined` 或 `Retired`；删除 `Host` | 已隔离或报废的主机重新可认领（报废已在 RFC 0002 §12.4 的清单里） |
| 收窄 `HostPool.spec.allowedClusters`；去掉平台 Cluster 上 `access.lifecycle.matrspace.com/` 前缀的标签 | 已收回的主机池授权复活 |
| 把池的 `reuseAcrossClusters` 改回 `Reenroll`；关闭池的 `allowCustomCommands`；去掉命名空间的 `custom-bootstrap` 授权 | 已收紧的复用与引导策略回退 |
| 写 `Host.spec.certificatesNotBefore` | 已在 RFC 0002 §12.4 的清单里 |

恢复前作出的批准与决定不在清单里，它们随纪元作废（第 3 道防线）。

### 17.6 是否让 hub 由 Cluster API 管理【待评估】（Q38）

总体设计 4.6 要求在阶段一结束前评估，结论决定阶段二实现哪条 hub 升级路径。评估标准（事先定下）：

| # | 标准 | 现在已知的情况 |
|---|---|---|
| H1 | 单节点 hub 能否不借备用主机升级 | 单控制面在 Cluster API 下走不了默认路径（总体设计 4.5）；要靠 §12.4 的 A，而 A 原样不成立（已验证 1）；改过的 A 按决定 A-2 作为阶段二候选 A′，最早阶段二才可能转正，阶段一结束前评估时 H1 仍不满足（§12.4、§23） |
| H2 | hub 坏了时能否恢复 | 自管理的 Cluster API 不能修复它自己所在的集群；恢复仍要 `matrctl` 的本地路径，两条路径都得维护 |
| H3 | 转入自管理的过程是否可靠 | `clusterctl move` 只为引导与迁移设计，不是备份恢复方案，status 不恢复；迁移需要临时的引导集群，目标集群至少有一个可调度的工作节点（调研 11 缺口 2） |
| H4 | 收益是否抵得上 | 收益是 hub 与成员集群一套编排、hub 主机也进主机池；代价是 hub 的控制器要排空并重置它自己所在的节点 |

改为由 Cluster API 管理，要同时满足 H1–H3 且团队在 H4 上认为值得。按现在已知的情况，本文的工作假设是**维持“hub 不由 Cluster API 管理”**，阶段二实现 §17.4 的路径。评估由 C 线在阶段一结束前完成，结论回填本节与总体设计 4.6。

### 17.7 集群生命周期系统扩展：组成、实例与权限例外【建议】（Q48、Q49）

包格式、接管约束、卸载规则与例外机制归 RFC 0003（§12.1–§12.3）；本节回答它留给本文的部分：拆成几个扩展、哪些对象算实例、hub 侧需要哪些例外。引导流程怎样装见 §17.2。RFC 0003 §19 第二张表交给本文的各条：第 13 条（引导流程按 §12.3 的约束安装，预置 TrustRoot 与 Catalog `matrspace`，用 Helm 装的 hub 怎样做到同样的事）由 §17.2 回答；第 14 条（`ops.matrspace.com` 的 CRD 由谁安装）按 RFC 0003 的建议改为由内核安装（§21）；第 27 条（实例清单、拆成几个扩展、权限例外清单）由本节回答；第 28 条（存储驱动健康检查声明的格式）由 §16、§18 回答；第 29 条是对 §24 第 13 条的回应。

**拆成一个扩展**：

| 项 | 内容 |
|---|---|
| 扩展名 | `cluster-lifecycle`。DNS 标签、不以 `matr` 开头，符合 RFC 0003 §3.8；不是保留扩展名（RFC 0003 §3.8），也不以 `-cluster` 结尾，满足 RFC 0003 按跨文档裁定补写的两条命名限制（附录 E 的 U0003-9）；作为一方扩展名列进内核的已签名版本清单，只有 TrustRoot `matrspace` 签名的包能用它 |
| 所含组件 | Cluster API core；kubeadm bootstrap provider；kubeadm control-plane provider；已有主机 provider（`HostCluster`、`HostMachine` 等的控制器，SSH 引导组件，`UpgradePlan`、`NodeMaintenance`、`EtcdBackupPolicy`、`EtcdRestore` 的控制器，§5.6 的 hub 侧准入策略）；原地更新组件（§12.5 的 Runtime Extension，默认不部署，平台级开关打开时才部署） |
| 侧 | 只有 hub 侧。CNI 与控制面 VIP 由 provider 经连接 (1) 安装（§4.6），存储驱动等集群模板组件是各自的扩展（§18），都不是这个扩展的成员集群侧组件 |
| 本扩展的 API 组（元数据的 `apiGroups`） | `cluster.x-k8s.io`、`bootstrap.cluster.x-k8s.io`、`controlplane.cluster.x-k8s.io`、`infrastructure.cluster.x-k8s.io`，以及 Cluster API core 随带 CRD 的 `addons.cluster.x-k8s.io`、`ipam.cluster.x-k8s.io`、`runtime.cluster.x-k8s.io`（附录 A 第 25 条） |
| 不含 | `ops.matrspace.com` 的四个 CRD：它们归内核，由内核安装（§21）；主机 agent：它是主机侧制品，随基础包分发（§7） |

为什么不拆：

- Cluster API core 的 manager 角色对 provider 各组写资源通配（RFC 0003 §7.1 引的上游事实）。拆开后这些通配落在别的扩展的组上，每一项都要列为例外；合成一个，它们就是本扩展组内的通配，RFC 0003 §7.2 本来就允许。带 `cluster.x-k8s.io/aggregate-to-manager` 的聚合角色同理，标签键属于本扩展的组（RFC 0003 §7.2 的 `aggregatedRoles`）。
- core 与各 provider 按 Cluster API 契约版本配套，一起随版本元组升级（总体设计 3.2），一个 Installation 一次升级，不会出现只升了一半的组合。
- 卸载保护只需要看一个扩展，不必在几个扩展之间声明依赖。
- 原地更新组件放在同一个扩展里，只按开关部署：它的注册对象 `ExtensionConfig` 在本扩展的 `runtime.cluster.x-k8s.io` 组里，§12.5 的“只允许集群生命周期系统扩展的身份注册”不需要跨扩展的写。阶段三被裁剪时（总体设计 11.6），只是不交付这个组件。
- 代价：权限申明大，hub 侧的例外都集中在这一个扩展上（下文）。`infrastructure.cluster.x-k8s.io` 是各基础设施 provider 共用的组，本扩展拥有它，1.0 内别的扩展就装不了另一个基础设施 provider；1.0 不需要。provider 的代码与 kubeadm 专有处理分层（§5.6、§25 第 14 条），日后要把 provider 单独交付，另起一个扩展并按 RFC 0003 §12.3 的方式接管。

**实例清单**（RFC 0003 §12.2：没有实例时可以卸载，有实例时拒绝）：

| 对象 | 是否阻止卸载 | 理由 |
|---|---|---|
| Cluster API 的 `Cluster`（任意一个） | 阻止 | RFC 0003 §12.2。上游控制器被移除，这些集群就失去调谐 |
| `Host`，`disposition` 不是 `Retired` 的（含 `Enrolling` 中的） | 阻止 | 没装这个扩展时 `/host/*` 返回 404，注册控制器不处理主机类的 Enrollment（RFC 0002 §11.6）。已入网的主机 agent 会失联，证书续不了期，平台装在主机上的东西没人清理。要卸载，先逐台报废（`HostAction: ConfirmRetire`，主机 agent 在线时卸载自己并销毁身份，§5.2），或删除还在入网中的 `Host` |
| `Host`，`Retired` 的 | 不阻止 | hub 上的主机身份已删除（RFC 0002 §11.3），只剩记录；CRD 与实例默认保留（RFC 0003 §5.8） |
| `HostPool` | 不阻止 | 只是配置；池里的主机由上一行判断 |
| 未终结的 `UpgradePlan`（`Planning`、`AwaitingApproval`、`Running`、`Halted`） | 阻止 | 控制器在本扩展里；`Running` 或 `Halted` 时 Cluster 可能由它持有暂停（§4.2），控制器没了就没人解除 |
| 未终结的 `NodeMaintenance` | 阻止 | 节点可能停在封锁状态，控制器没了就没人解除 |
| 未终结的 `EtcdRestore` | 阻止 | Cluster 与 MachineHealthCheck 可能停在冻结中（§13.3 第 5 步） |
| `HostAction`、`EtcdBackupPolicy`、模板类对象 | 不阻止 | 记录或配置；没有自建集群时不起作用 |
| 内置仓库里仍在保留期内的 etcd 快照 | 不阻止，卸载前列出 | 有快照而没有 Cluster，只可能是已删除集群的快照（§4.6 第 6 步，保留 30 天供导出）。按“卸载不删数据”（总体设计 4.7 规则 1）留在仓库里；卸载后不再有控制器按保留策略删除它们，确认页写明，由平台管理员手工导出或清理 |

**控制器怎样维护删除保护标签**。上表“阻止”的各行写进内核的已签名版本清单，与权限例外放在同一处（RFC 0003 §12.1：系统扩展的特殊规则由版本清单列出，不由包自报）。每行是（组, 资源, 条件），条件是对单个对象求值的 CEL 表达式，例如 `Host` 一行是 `object.spec.disposition != 'Retired'`。内核的扩展控制器按这份清单只读地 watch 这些资源，有任一对象满足条件，就在 Installation `cluster-lifecycle` 上维护 `extension.matrspace.com/deletion-protected: "true"`，并把各类的计数写进状态；准入策略据此拒绝删除，finalizer 在执行任何破坏性步骤前按清单再查一次（RFC 0003 §5.8 第 1 步、§12.2）。扩展控制器因此要有这些资源的 get、list、watch，随清单授予。这个扩展从没装过的 hub 上，这些 CRD 不存在，清单里的行一律视为零个。

**hub 侧的权限例外**（交内核的版本清单逐项列出，RFC 0003 §12.1；每一项照常在安装界面列为高危）：

| # | 例外 | 谁需要 | 违反的规则 | 收窄的办法 |
|---|---|---|---|---|
| 1 | 集群范围内 Secret 的读写 | Cluster API core 与 kubeadm 两个 provider（上游清单，RFC 0003 §7.1、§12.1）；provider 自己要持有 `matr-capi-*` 里引导数据 Secret 的 get，才能按防提权规则创建只授予它的 Role（RFC 0002 附录 A 第 8 条） | RFC 0003 §7.2 hub 侧另行禁止第 1 条（集群规则不含 Secret） | `matr-capi-*` 是按集群动态创建的，RBAC 写不出命名空间前缀，只能给集群范围。写入另由 hub 准入策略限定在 `matr-capi-*` 命名空间里；读限不住，这是残余风险：这个扩展的任一身份失守，等于能读 hub 上全部 Secret（含 `matr-keys`、`matr-pki`、`matr-identity`），等同 hub 失守。Cluster API 本来就持有全部自建集群的管理员凭据（总体设计 4.2 攻击路径表），损失上限的量级不变，但范围扩到了 hub 自己的签名密钥与中间 CA 私钥。RFC 0003 §7.7 的“做不到的”已写明这一条；总体设计 4.2 攻击路径表已同步补写（修订 7，§25 第 45 条；决定 H-3） |
| 2 | 在 `matr-capi-*` 里创建与删除 Role、RoleBinding | provider（§5.1 的引导数据授权） | 同上第 1 条（集群级 RBAC 写） | 准入策略限定：只能在 `matr-capi-*` 里；Role 只能带 `get` 一个动词、`secrets` 一种资源、恰好一个 `resourceNames`；必须带 `cluster.matrspace.com/bootstrap-grant` 标签与到期注解 |
| 3 | RoleBinding 的主体是 `matr-hosts` 里的主机身份 `host-<主机 ID>` | provider | RFC 0003 §7.3 第三道 ②（绑定主体只能是本扩展命名空间里申明的 ServiceAccount） | 准入策略限定：只对上一行那类 Role 放行，主体恰好一个，且是 `matr-hosts` 里名字以 `host-` 开头的 ServiceAccount |
| 4 | 在 `matr-hosts` 里写 `HostTask`，读心跳 Lease（get、list、watch）与 `Enrollment`；在 `matr-registration` 里读 `Enrollment`（主体类型为 `Host` 的 `Adoption` 记录，§17.5） | provider | RFC 0003 §7.2 hub 侧第 2 条（不能点名受保护的命名空间，这两个都在受保护名单里，§21） | 只给这几种资源；不含 Lease 的写（心跳 Lease 由注册控制器随主机身份创建与删除，主机 agent 续约，provider 只读，§4.1、RFC 0002 §11.4）；不含 ServiceAccount、Secret 与 RBAC（`matr-hosts` 只允许注册控制器创建 ServiceAccount 与 Secret，RFC 0002 §5.3；`matr-registration` 的 Secret 是入网凭据的哈希） |
| 5 | 在 `matr-host-bootstrap` 里 get 与 delete Secret | provider 的 SSH 引导组件 | 同上第 2 条 | 只给 SSH 引导组件那一个 ServiceAccount；没有 create、update、list |
| 6 | 写 `ops.matrspace.com` 的 `upgradeplans`、`nodemaintenances`、`etcdbackuppolicies`、`etcdrestores` 的 status 与终结器；读这四种资源与 `hubepochs`、`recoveries` | provider 里的各控制器 | RFC 0003 §7.2（内核 API 组的写不允许申明；hub 侧集群规则只能涉及本扩展的组） | 只给这几种资源的 status 子资源与终结器；spec 的写由准入策略拒绝（批准字段只经控制台写，§12.2） |
| 7 | 出站：到各自建集群控制面端点的端口（默认 6443，§9.1），与到主机的 SSH 端口 | Cluster API 与 provider 的连接 (1)；SSH 引导组件 | RFC 0003 §7.2 hub 侧第 5 条（默认拒绝出站，只放行申明的目标） | 目标地址随 `HostCluster` 与 `Host` 变化，包里写不死。目标地址段由平台管理员在 Installation 的 values 里给出（默认为全部主机池的主机网段与 VIP 段）；端口只放行控制面端点用到的端口与 `Host.spec.bootstrap.ssh.port` 用到的端口；SSH 引导组件是单独的 Deployment，只有它放行 SSH 端口 |

- 按 RFC 0003 §12.1，上游清单要的例外的完整内容按 RFC 0003 §7.8 第 6 点试跑后写定（§23）；上表是本文已经知道的部分。
- 本扩展申明 webhook 时只匹配本扩展的组（RFC 0003 §7.2 hub 侧第 7 条），Cluster API 自带的 webhook 都在它自己的组里，不需要例外。本文不另设平台的验证 webhook（§4.6 第 1 步）。
- `podSecurity` 取 `restricted`；上游组件若要求放宽，同样列为例外（试跑时核对）。

---

## 18. ClusterClass 与集群模板【建议】（Q39）

**ClusterClass 与本 provider 的配合**：契约上，ClusterClass 要求 provider 提供 InfraClusterTemplate、InfraMachineTemplate 并支持 SSA dry run（附录 A 第 1、2 条），本 provider 从第一天起实现（§4.2）。剩下的问题在 Cluster API 一侧：

| 方面 | 影响 | 处理 |
|---|---|---|
| 版本由拓扑控制器管理 | 用 ClusterClass 时，升级改的是 Cluster 的 `spec.topology.version`，不再直接改 KubeadmControlPlane 与 MachineDeployment | `UpgradePlan` 控制器按集群是否使用 ClusterClass 改不同的字段；§12.2 规则 6 的准入覆盖 `spec.topology.version` |
| 不能调低版本 | 回滚 R-a 要加 unsafe 注解（调研 12 第 5 条） | §12.6 已写 |
| 与原地更新扩展的配合 | 未调研 | 原地更新（实验）只对不用 ClusterClass 的集群开放，调研后再放开 |
| 节点池策略 | 节点池名由拓扑决定 | `HostCluster.spec.nodePools[]` 用拓扑里的节点池名 |

**集群模板**（`cluster.matrspace.com` 的 `ClusterTemplate`，总体设计 4.5“ClusterClass + 组件清单 + 默认策略”）：

| 部分 | 内容 |
|---|---|
| 集群形状 | 阶段二起引用一个 ClusterClass；阶段一由平台的集群控制器按内置的固定形状生成 KubeadmControlPlane 与 MachineDeployment |
| 组件清单 | `spec.components[]`：CNI 与控制面 VIP（provider 安装）；Service 负载均衡、存储驱动及其健康检查声明、其他默认组件（agent 拉取）。条目字段见下表 |
| 默认策略 | MachineHealthCheck 的参数（§14.1）、节点池策略（§11.3）、备份策略（§13）、审计策略档位（§15.3）、时间源与 DNS 设置 |
| 版本范围 | 本模板适用的平台版本与 Kubernetes 次版本 |

**组件清单的条目**（示例见附录 B.8）。组件清单是 `ClusterTemplate` 的一部分，归本文；扩展包的格式归 RFC 0003，条目只按扩展名与版本引用扩展包（RFC 0003 §13“集群模板组件”一行）。阶段一还没有 `ClusterTemplate` 与扩展框架，固定的内置组件清单用同一结构，随内核发布，`extension.name` 写组件将来的扩展名（RFC 0003 §12.3 约束 1），`extension.version` 写内置 Bundle 的版本。

| 字段 | 内容 | 必填 |
|---|---|---|
| `name` | 条目名，模板内唯一。`HostCluster.spec.nodePools[].gate.storageDrivers` 按它引用（§4.5） | 是 |
| `category` | `CNI`、`ControlPlaneVIP`、`ServiceLoadBalancer`、`StorageDriver`、`Other`。前两类由 provider 经连接 (1) 安装（§4.6 第 4 步），其余经扩展框架由 agent 拉取（总体设计 3.2）；安装方式由类别决定，不另设字段。每个模板至多一个 `CNI` 条目、至多一个 `ControlPlaneVIP` 条目。1.0 里 `CNI` 条目只有 Cilium 一种（决定 T-4（2026-12-06），§10） | 是 |
| `extension.name`、`extension.version` | 引用的扩展名与精确版本（RFC 0003 §3.8）。随模板钉住，不写范围：模板的版本就是这组组件经装机矩阵测过的组合 | 是 |
| `storage` | 只在 `category: StorageDriver` 时出现，其余类别出现即拒绝。字段见下表 | `StorageDriver` 时是 |

组件的配置走扩展自己的 values 与按集群覆盖（RFC 0003 §5.9），条目里不重复。

`storage` 的字段（§11.3 第 5 条门禁、§16）：

| 字段 | 内容 | 用在哪里 |
|---|---|---|
| `csiDriverName` | CSI 驱动名；驱动没有 CSI 节点组件时留空 | 门禁核对该节点的 CSINode 已登记这个驱动 |
| `nodePlugin.namespace`、`nodePlugin.selector` | 节点插件 DaemonSet 的定位方式：所在命名空间（默认 `matr-ext-<扩展名>`，RFC 0003 §5.12）与 Pod 的标签选择器；驱动没有按节点部署的组件时留空 | 门禁核对该节点上匹配的 Pod 存在且 Ready |
| `hostDataPaths[]` | 驱动在主机上的数据目录（例如 local-path 的根目录），必填 | 认领前核对它们都落在 `Host.spec.storage` 声明的本地卷目录内，不符即拒绝认领（§16）；回收时据此确认这些目录会被清除（§11.2） |
| `gateTimeoutSeconds` | 门禁等待上限，初值 900 | 超过即门禁失败，节点池停在这台，`UpgradePlan` 置 `Halted`（§11.3 第 5 条、§12.1） |

前两项都留空时，这个驱动的节点健康检查为空，门禁只剩 §11.3 第 5 条的另外两项（Node Ready；挂本地卷的 Pod 恢复 Running 且 Ready）。每个候选驱动按它的实际组件填写，填法随 §16 的重入测试一起核对。

存储驱动条目引用的扩展版本，必须在通过同名重入测试的清单内（§16，升级前检查 U-07）。

工作假设：阶段二的集群模板用 ClusterClass。判定标准（阶段二开始前，用本 provider 的原型）：拓扑管理下 `UpgradePlan` 的全流程（含门禁与禁止回落）可用；回滚 R-a 加注解后可用；SSA dry run 不导致模板被反复判为有差异；§4.5 的模板不可变准入与 §12.2 规则 6 不妨碍拓扑控制器的正常写入。不满足：集群模板不引用 ClusterClass，由平台控制器按模板生成对象（即阶段一的做法），集群模板仍按总体设计 11.6 可裁。

---

## 19. GPU 节点【建议】（Q40）

阶段一 C 线交付 Rocky 的 GPU 驱动本地软件源与 GPU 节点预检，检查项清单由 E 线提供（总体设计 11.3）。本节给框架，具体版本由 E 线填写。

| 编号 | 检查 | 适用 | 不通过时 |
|---|---|---|---|
| G-01 | 声明为 GPU 节点的主机确实有 NVIDIA 设备；反之有设备而未声明 | 全部 | 告警 |
| G-02 | 驱动交付方式与系统相符（总体设计 7.3）：Ubuntu、Rocky 走 GPU Operator 驱动容器；Alma、Debian 只走宿主机预装 | 全部 | 拒绝 |
| G-03 | 驱动容器路径：hub 仓库里有与本机运行内核匹配的驱动本地软件源（`gpu` 包的发行版变体） | Rocky；Ubuntu 没有对应预编译镜像时 | 拒绝，提示导入对应的包 |
| G-04 | 预装路径：驱动已装、能正常列出设备、版本在所选 GPU Operator 支持的范围内 | Alma、Debian | 拒绝，GPU 节点不入池 |
| G-05 | containerd 的配置片段目录可供 GPU 的容器工具包写入（§8.1） | 全部 | 拒绝 |
| G-06 | 其他（例如内核里已加载的冲突驱动、安全启动对模块签名的要求） | 由 E 线列出 | 由 E 线定 |

- GPU 节点的级别不高于该系统在总体设计 7.2 中的级别（总体设计 7.3）。
- 设备插件方式（`nvidia-device-plugin` 与 `hami` 两种模式）下，驱动由 GPU Operator 管理或由用户预装，主机 agent 不装驱动；DRA 方式下驱动与 containerd 的 CDI 配置由本 provider 在装机阶段完成（总体设计 7.3），随 DRA 模式在 1.0 之后，届时增加一个任务类型。
- containerd 2.x 的配置与 GPU 的容器工具包怎样配合，E 线与 C 线在阶段一版本元组联测时一起实测（总体设计 4.9 C 的 HAMi 实测同批进行）。

---

## 20. 纳管与迁移的前置条件【细化】（Q41）

总体设计 4.5 的三步表不变。本文补生命周期一侧的条件：

| 情形 | 条件或做法 |
|---|---|
| 纳管集群转为自建 | 不支持。没有查到 Cluster API 支持把非自己创建的 kubeadm 集群纳入管理（总体设计 4.5） |
| 自建集群失去 Cluster API 对象（例如 hub 从快照恢复，集群建于快照之后） | 先按 RFC 0002 §12.5 的“接管”恢复访问与下发，这时它等同于纳管集群。能否为它重建 Cluster API 对象、恢复生命周期管理，总体设计 4.6 写明随灾备 (d) 一并确定，RFC 0002 §12.5 交给本文。1.0 不承诺重建，作为阶段二之后的研究项，与 RFC 0002 §12.5 一致：1.0 内只提供候选一（已定，决定 H-2；总体设计的改动见 §25 第 33 条） |
| 新建目标集群复用旧集群（KubeKey 等）的主机 | 主机上的旧集群残留不是平台放上去的，不在白名单内，平台不清理：预检 S-03、S-04 拒绝，用户自行清理或重装受支持的系统（重装不在范围内，总体设计 1.7）。文档给出清理指引 |
| 纳管从 KubeKey 建的集群 | kk 默认的 etcd 是每台控制面上的 systemd 二进制（external），`kk upgrade cluster` 默认不升级 etcd，升级时先换全部节点的 kubelet；这类集群的 etcd 版本与 kubelet 偏差在纳管预检里单独看（验证 1，报告第 8.3、11.8 节；§23 待评审第 20 条，决定 H-6） |
| 新建目标集群的主机 | 满足总体设计 7.1、7.2 与 §6.2 |
| 迁移工具 | 只映射企业空间、项目与角色（阶段三，总体设计 4.5），与本文无关 |

---

## 21. 需要补进总体设计第 6 节的资源名

| 资源 | 组 | 范围 | 用途 | 状态 |
|---|---|---|---|---|
| `Host` | `infrastructure.cluster.x-k8s.io` | 集群级 | 已登记的主机（§4.3） | 已定（决定 H-7） |
| `HostPool` | 同上 | 集群级 | 主机池与策略（§4.4） | 已定（决定 H-7） |
| `HostAction` | 同上 | 集群级 | 人对一台主机的一次动作（§4.3） | 已定（决定 H-7） |
| `HostCluster`、`HostClusterTemplate` | 同上 | 带命名空间 | InfraCluster 与模板（§4.5） | 已定（决定 H-7） |
| `HostMachine`、`HostMachineTemplate` | 同上 | 带命名空间 | InfraMachine 与模板（§4.5） | 已定（决定 H-7） |
| `HostRemediation`、`HostRemediationTemplate` | 同上 | 带命名空间 | 外部修复（§14） | 已定（决定 H-7） |
| `HostTask` | 同上 | 带命名空间（`matr-hosts`，每台主机一个，与 `Host` 同名） | 主机任务（§5.5） | 已定（决定 H-7） |
| `UpgradePlan` 的字段 | `ops.matrspace.com` | 带命名空间（`matr-capi-<集群名>`） | §12.2 | 已定（决定 H-7） |
| `NodeMaintenance` | `ops.matrspace.com` | 带命名空间（`matr-capi-<集群名>`；只用于自建集群） | 排空节点的承载对象（§14.3） | 已定（决定 H-7） |
| `EtcdBackupPolicy` | `ops.matrspace.com` | 带命名空间（`matr-capi-<集群名>`） | 备份周期、目标与保留（§13） | 已定（决定 H-7） |
| `EtcdRestore` | `ops.matrspace.com` | 带命名空间（`matr-capi-<集群名>`） | 恢复与回滚的发起（§13.3、§12.6） | 已定（决定 H-7） |
| `ClusterTemplate` 的字段 | `cluster.matrspace.com` | — | §18 | 已定（决定 H-7） |

这四种 `ops.matrspace.com` 资源的所属集群都由命名空间推出，不设 `clusterRef`。总体设计 4.3 第 5 条要求租户可写的 CR 对其他作用域对象的引用一律校验；不设引用，就不存在引用别的集群的可能。

**CRD 的归属**。`ops.matrspace.com` 在总体设计第 6 节归内核，扩展（含一方扩展）不能拥有内核 API 组，也不能申明对它的写（RFC 0003 §7.2、§7.3）。所以 `UpgradePlan`、`NodeMaintenance`、`EtcdBackupPolicy`、`EtcdRestore` 四个 CRD 由内核安装，只纳管的用户同样装上，只是没有实例；它们按内核 CRD 的规则声明风险等级（RFC 0001 §6.10 的“新增 CRD 不漏进清单”）。控制器在集群生命周期系统扩展里，对这些资源的写（status 与终结器）作为内核版本清单列出的例外（§17.7 例外第 6 项；§25 第 36 条）。

**进入 `/apis` 白名单与 hub `console` impersonator 授权范围的生命周期资源**。RFC 0001 §4.1 规定 Cluster API 一侧按资源逐个列出，清单由本文给出；编译与组裁剪的规则归 RFC 0001。`console` 一列是 hub 侧 `console` impersonator 对该资源的写动词，即后两列的并集；读动词（get、list、watch）凡进白名单的都有。“只读”指 get、list、watch；“—”指该角色在这里没有任何权限。字段级的限制由表中引用的准入策略实施，RBAC 只到资源。

| 组 | 资源 | `console` 的写动词 | 平台管理员 | 该集群的集群管理员（`matr-capi-<集群名>` 内） | 说明 |
|---|---|---|---|---|---|
| `cluster.x-k8s.io` | `clusters` | create、update、patch、delete | 全部写动词 | 只读 | 删除在重新认证清单（RFC 0001 §6.10）；Cluster API Cluster 的名字按 §4.1 |
| 同上 | `machines` | patch、delete | patch（准入只放行注解：`lifecycle.matrspace.com/replace-approved`、`skip-remediation`）、delete | 只读 | 删除一台 Machine 就是一次同机重入或替换；禁止回落的节点池先要放行注解 `lifecycle.matrspace.com/replace-approved`，平台管理员写它要求重新认证（§12.5、RFC 0001 §6.10） |
| 同上 | `machinesets` | 无 | 只读 | 只读 | 由 MachineDeployment 管理 |
| 同上 | `machinedeployments`、`machinedeployments/scale` | 本体 create、update、patch、delete；`scale` update、patch | 全部 | 只有 `machinedeployments/scale` 的 update、patch | 版本字段按 §12.2 规则 6；模板引用的改动只给平台管理员（§4.5）。`scale` 子资源只改副本数（附录 A 第 26 条） |
| 同上 | `machinehealthchecks` | update、patch | update、patch | 只读 | 由平台控制器创建（§14.1）；人只调参数与暂停注解 |
| 同上 | `machinedrainrules` | create、update、patch、delete | 全部 | 只读 | 决定排空时哪些 Pod 跳过或等待（附录 A 第 6 条），影响不变量第 5 条 |
| 同上 | `clusterclasses` | create、update、patch、delete | 全部 | — | 阶段二起；放在模板所在的命名空间（§18） |
| `controlplane.cluster.x-k8s.io` | `kubeadmcontrolplanes`、`kubeadmcontrolplanes/scale` | 本体 create、update、patch、delete；`scale` update、patch | 全部 | 只有 `kubeadmcontrolplanes/scale` 的 update、patch | `kubeadmConfigSpec` 受 §5.6 的准入，改它等于在主机上取得 root；版本字段按 §12.2 规则 6 |
| 同上 | `kubeadmcontrolplanetemplates` | create、delete | create、delete | — | spec 不可变，与 §4.5 的模板同样处理 |
| `bootstrap.cluster.x-k8s.io` | `kubeadmconfigtemplates` | create、update、patch、delete | create、delete；update、patch 只改元数据（准入） | 只读 | spec 不可变（§4.5） |
| 同上 | `kubeadmconfigs` | 无 | 只读 | 只读 | 由 CABPK 按模板与 KubeadmControlPlane 生成 |
| `infrastructure.cluster.x-k8s.io` | `hosts` | create、update、patch、delete | 全部 | — | 集群级资源，读它就是读全平台的主机；控制器写的字段与控制面资格按 §4.3、§5.3 的准入 |
| 同上 | `hostpools` | create、update、patch、delete | 全部 | — | 集群级 |
| 同上 | `hostactions` | create | create | — | 集群级；创建要求重新认证（§24 第 8 条） |
| 同上 | `hostclusters` | create、update、patch、delete | 全部 | patch（准入只放行 `nodePools[]` 的排空告警时限与门禁项，§4.5） | — |
| 同上 | `hostclustertemplates` | create、delete | create、delete | — | spec 不可变，与 §4.5 的模板同样处理 |
| 同上 | `hostmachines` | 无 | 只读 | 只读 | Cluster API 从模板克隆 |
| 同上 | `hostmachinetemplates` | create、delete | create、delete | 只读 | spec 不可变（§4.5） |
| 同上 | `hostremediations` | patch | patch（准入只放行 `spec.decision`） | 只读 | 决定要求重新认证（§14.2） |
| 同上 | `hostremediationtemplates` | update、patch | update、patch | 只读 | 由平台控制器创建 |
| 同上 | `hosttasks` | 无 | 只读 | — | spec 只由 provider 写（§5.5） |
| `ops.matrspace.com` | `upgradeplans` | create、update、patch、delete | create；update、patch（准入只放行 `spec.approval` 与 `spec.paused`）；delete（只能删未批准的） | 同左 | 已在 `*.matrspace.com` 的白名单内，列出是为了写全集群管理员的规则；批准只经控制台会话加重新认证（§12.2） |
| 同上 | `nodemaintenances` | create、delete | create、delete | create、delete | 只用于自建集群（§14.3） |
| 同上 | `etcdbackuppolicies` | create、update、patch、delete | 全部 | 只读 | — |
| 同上 | `etcdrestores` | create、update、patch | create；update、patch（准入只放行 `spec.wrappedKeys` 与 `spec.approval`） | — | 写入要求重新认证（§13.3） |

- 不进白名单的 Cluster API 资源：`machinepools`（1.0 不用）；`addons.cluster.x-k8s.io` 的 `clusterresourcesets`、`clusterresourcesetbindings`（RFC 0001 §4.1）；`ipam.cluster.x-k8s.io` 的 `ipaddresses`、`ipaddressclaims`（1.0 不用）；`runtime.cluster.x-k8s.io` 的 `extensionconfigs`（只由系统扩展的身份写，§12.5）。资源名取自 cluster-api v1.14.4 的 CRD（附录 A 第 25 条）。
- 全部 `*/status` 子资源不经 `console` 写，只由各控制器写。
- `mcp` impersonator 对表内资源只有读动词，再按下面的开放范围表经 ApprovalRequest 走 `console` 执行（RFC 0001 §12.3）。
- 集群管理员一列要生效，RFC 0001 要把集群级角色的 hub 规则编译进 `matr-capi-<集群名>` 的 RoleBinding，并让网关对这个命名空间里的请求按该集群裁剪组；RFC 0001 §10.3、§10.4 已按此写。角色内容写成 RoleTemplate 规则交 RFC 0001（§24 第 7 条）。

**mcp 通道的开放范围**，按 RFC 0001 §12.3 的格式（“仅经审批”指生成 ApprovalRequest，由人批准后经 `console` 通道执行；“否”是内核不变量）。开放范围与重新认证清单都由 RFC 0001 定（RFC 0001 §6.10、§12.3），**条目以 RFC 0001 为准，下表另写本文的理由**。RFC 0001 §12.3 的 hub 资源表已按资源拆行，下表各行都已采纳，含 `HostRemediation` 决定的例外（§24 第 11 条）；`UpgradePlan` 的创建仅经审批（决定 H-2；RFC 0001 §17 第 13 条），本文原提议的“是，只能是未批准的计划”未采用（§12.2）。

| 资源 | 读 | 创建 | 修改 | 删除 | 理由 |
|---|---|---|---|---|---|
| `Host`、`HostPool` | 是 | 否 | 否 | 否 | 主机是平台资产，主机池决定哪些集群能认领哪些主机；登记主机、改池的授权都是授权类变更，不经 AI 路径 |
| `HostAction` | 是 | 仅经审批 | 否 | 否 | 一次有界的单对象写；含确认回收、确认报废这类破坏性动作，所以要人批准 |
| `HostTask` | 是 | 否 | 否 | 否 | spec 只由 provider 写（§5.5） |
| `HostRemediation` | 是 | — | 仅经审批：只接受改 `spec.decision` 的补丁（§24 第 11 条，决定 H-2） | 否 | 修复决定是有界的单字段写 |
| `UpgradePlan` | 是 | 仅经审批（决定 H-2；RFC 0001 §17 第 13 条） | 否 | 否 | 批准只经控制台，五条放宽条件逐条满足（§12.2）；直接创建会绕开 ApprovalRequest 上的两人规则，1.0 内不放宽 |
| `NodeMaintenance` | 是 | 仅经审批 | 否 | 否 | 排空属于总体设计 4.9 A 第 4 层的不可逆操作 |
| `EtcdBackupPolicy` | 是 | 否 | 否 | 否 | 改保留策略会让快照提前被删 |
| `EtcdRestore` | 是 | 否 | 否 | 否 | 恢复要人在本地完成密钥包封（§13.3），连审批也不开放 |
| 其余 provider 资源 | 是 | 仅经审批（RFC 0001 §12.3 表中“provider：HostCluster、HostClusterTemplate……”一行） | 否 | 仅经审批 | 按 RFC 0001 |

**命名空间三个**：`matr-capi-<集群名>`（集群 CA、etcd CA 与管理员 kubeconfig 都在这里）、`matr-hosts`（主机身份与任务）、`matr-host-bootstrap`（SSH 引导凭据）（§4.1），已写入总体设计修订 7 的 4.3 与 4.6（决定 H-3）。扩展一律不可申明这三个命名空间（`namespacedRules` 与 `extraNamespaces` 都不行）：受保护的名单由各 RFC 自己定义的命名空间汇总，集中写进 RFC 0001 §14 的命名空间表，由内核版本清单发布，RFC 0003 §7.2 的 hub 侧限制按这份名单执行。集群生命周期系统扩展需要的例外（读写 `matr-capi-*` 与 `matr-hosts`、读删 `matr-host-bootstrap` 里的 Secret 等），按 RFC 0003 §12.1 由内核版本清单逐项列出（§17.7）。

**不新增 CRD、但要写进文档的名字**：

| 类别 | 名字 |
|---|---|
| 扩展名 | `cluster-lifecycle`（一方扩展名，§17.7）；命名空间 `matr-ext-cluster-lifecycle` |
| Cluster API Cluster 上的标签与注解 | `cluster.matrspace.com/id`（集群 ID，集群控制器写）；`cluster.matrspace.com/registration-conflict`（拒绝注册的原因，§4.6）；`lifecycle.matrspace.com/paused-by`（运维操作持有的暂停，§4.2）；`access.lifecycle.matrspace.com/` 前缀（平台管理员的授权，§4.1） |
| Machine 上的注解 | `lifecycle.matrspace.com/replace-approved`（禁止回落的节点池上的删除放行，§12.5） |
| Machine 的 readinessGates | `matrspace.com/NodeGate`（§11.3） |
| 主机上的路径 | `/var/lib/matr-hostagent/`（状态文件、审计、安装清单、制品缓存，§5.8、§7.3）；`/etc/kubernetes/matrspace/`（平台配置目录，§15.3） |
| providerID | `matr-host://<主机 ID>`（§4.2） |

---

## 22. 测试与验收

### 22.1 对应总体设计的要求

| 总体设计的要求 | 本文的用例 |
|---|---|
| 11.4 阶段一第 1 条：断网装出 hub，在 3 台主机上建高可用集群并自动注册，扩缩一次；不满足条件的主机被预检拦下并给出原因 | §22.2 的“装机”与“扩缩”两条路径；预检的负向用例按 §6.2 的编号逐条 |
| 11.4 阶段一第 5 条：全部制品（含主机二进制与离线软件源）镜像到另一个仓库并断网验签 | 主机侧制品按版本清单验签计（§7.3）：镜像之后，主机 agent 在断网环境里从第二个仓库按清单完成 `StageArtifacts` |
| 11.4 阶段一第 8 条：hub 不可用时系统 Pod 重启与重调度不拉镜像 | 停掉 hub 与仓库后，逐个删除各节点的系统 Pod 与 CNI Pod，断言都恢复且没有拉取请求；另在镜像回收的阈值下重复（§7.4） |
| 11.4 阶段二第 2 条：同机重置重入跨次版本升级成功，带本地卷 StatefulSet 的数据完好，节点名与标签不变；单节点 hub 升级；etcd 备份恢复出可用集群；hub 空环境恢复并重新接管，另用旧快照恢复确认没有主机被误清理 | §22.2 的“升级”与“恢复”两条路径；§16 的存储用例；§11.3 不变量 1、2 的用例；旧快照用例用 §17.5 的四道防线作断言 |
| 11.4 阶段二第 6 条：工作节点掉电后被标记并告警，人工确认后移除或补位；控制面一台掉电后换机恢复到三副本 | §14.2 的两类情形各一个用例 |
| 10.2：升级路径带本地卷负载 | §16 |

### 22.2 装机矩阵 e2e 的四条路径【建议】（Q42）

**环境**（F 线）：一级系统（Ubuntu 24.04、Rocky 9、Alma 9、Debian 13）的虚拟机，每个系统钉到具体的小版本镜像；网络强制断网：没有默认路由，没有外部 DNS（总体设计 10.2）。每次运行从镜像快照恢复。虚拟机模板制作时重新生成 machine-id 与 SSH 主机密钥，否则 §6.2 的 I-01、I-04 会把它们拦下（这本身也是一个负向用例）。

**零外联断言**：在虚拟化网络一侧抓包，允许的目的地只有 hub 入口、仓库与集群内的地址；任何其他目的地址，包括对集群外名字的 DNS 查询，都判失败。

**频率与出口阈值**：Ubuntu 24.04、Rocky 9、Debian 13 每晚运行并作为门禁；Alma 9 每周一次，发版前验证（总体设计 10.2）。阶段出口要求每条路径在三个每晚运行的系统上连续 5 次（初值）全部通过，期间的每次失败都有归因（平台缺陷、环境问题或上游问题）并有记录；Alma 9 在发版前连续 2 次（初值）通过。

| 路径 | 步骤 | 断言 | 阶段 |
|---|---|---|---|
| 装机 | 离线包首装单节点 hub；3 台主机入网（SSH 与脚本各至少一台）；建 3 控制面的集群，控制面也承载工作负载；入口方式在 `ExternalLB` 与 `KubeVIPARP` 之间轮换，阶段二加 `KubeVIPBGP` | 集群可用并自动注册为成员集群；hub 经端点完成证书校验，端点在 apiserver 证书的备用名内（§9.1）；系统镜像全部来自落盘导入；零外联 | 一 |
| 扩缩 | 另入网 1 台主机，作为工作节点加入，再减掉 | 加入的主机来自池；减掉的主机进入待回收、数据保留，确认后清除并回池 | 一 |
| 升级 | 在带本地卷 StatefulSet（每个候选存储驱动一个）的集群上，经 `UpgradePlan` 跨一个次版本升级；etcd 取 3.6.8 与 3.6.11 及以上两种起点（验证 1 期间），起点集群用“上一个次版本”一档建出（§10） | §11.3 七条不变量的用例；§16 的存储用例；`UpgradePlan` 的批准规则（§12.2）；记下每次交出 VIP 时的端点中断（§9.3，决定 H-6） | 二（验证 1 期间先手工运行） |
| 恢复 | etcd 快照恢复（§13.3）；hub 从备份集在空环境恢复并重新接管；用旧快照恢复 | 集群可用；旧快照恢复后没有主机被清理或重置（§17.5） | 二 |

**所选 CNI 改为 Cilium 之后**（补测 S1 第 1.7 节；看到结果之后定的读法，决定 S-1；§10）：

- 矩阵里的自建集群按所选 CNI 装：Cilium 1.20.4，替代 kube-proxy（不装 kube-proxy），VXLAN 隧道。阶段一按 Calico 做的装机 e2e 返工（§10 末尾结论表第二行）。具体断言随实现写定。装机矩阵只装这一种 CNI，阶段一起到 1.0 都不含 Calico（决定 T-4（2026-12-06），§10）；以后另加 CNI 模板时，先写定它自己的装机矩阵与复核标准，按它另跑。
- 默认版本落到 1.36。Cilium 1.20.4 不测 1.37，补测里所选 CNI（Cilium）的各组（`a3c`、`a1cc`、`dc`）没有做 1.36 → 1.37 升级；“升级”一条路径的起点与目标版本、上表里“上一个次版本”一档的说法在所选 CNI 上怎样落，没有写定，交评审（§10“对版本基线的影响”，§24 第 3 条）。**已定（决定 H-2）**：“升级”路径的起点是“上一个次版本”一档、目标是默认版本，两者都在所选 CNI 的测试范围内，现在是 1.35 → 1.36；上表“起点集群用‘上一个次版本’一档建出”照旧。etcd 的两种起点是为进入 3.7 的前置条件设的（§8.2 第 3 条、§12.3），升级跨入 etcd 3.7 时照做。
- 一级系统上的现状：Ubuntu 24.04 上重新评估的 C 组通过；Rocky 9、Debian 13 上 Cilium 的完整一轮已按决定 S-5 补跑，§10 复核标准第 1、2 条没有出现，连通最长中断 Rocky 9 为 2 s、Debian 13 为 4 s，整轮重跑 0 次（补记（2026-12-06）；§10“S-5 补跑的结果”）；Alma 9 每周的装机 e2e 按所选 CNI 与 §10 复核标准第 1、2 条写断言，出现时交负责人，不自动改回 Calico。

**阶段二加入的三条**（总体设计 10.2）：单控制面升级（§12.4 的结论路径）；hub 升级（单节点与三节点，§17.4）与 hub 恢复；节点故障（§14.2 的两类情形）。

**预检负向用例**：§6.2 每个“拒绝”项至少一个用例，制造对应的宿主条件（例如 cgroup v1 的内核参数、重复的 product_uuid、占用 6443 的进程），断言被拒绝且原因里带检查编号。不能在虚拟机上制造的条件（例如微架构级别）用预检引擎的单元测试覆盖。

**分工**：环境与流水线归 F 线，用例与失败值守归 C 线（总体设计 10.2）。

### 22.3 本文另外引入的用例

| 性质 | 用例 |
|---|---|
| 操作的类型化（§5.5） | 构造未知类型、未知字段的操作，主机 agent 拒绝并写本地审计 |
| 引导数据的解析契约（§5.6） | 多出顶层键、`runcmd` 多一条、`write_files` 里有清单外的路径、写到 `/etc/kubernetes/manifests/` 的文件：主机 agent 都拒绝；CABPK v1.14.x 三种输出的金样都被接受 |
| 只执行一次与过期操作（§5.5、§17.5） | 同一序号重放；前置条件中的 Machine UID 与本地绑定不符的 `Reset` 与 `ApplyNodeConfig` 都被拒绝；`spec.epoch` 与本地记录不同、或任务对象删后重建（UID 变化）的操作都不执行；纪元变化后 `Retire`、`Remediate` 等放行前不执行，`Preflight` 与 `CollectDiagnostics` 照常执行；放行后新纪元下序号从基线重新开始，回到快照时的序号也能执行；删除状态文件后只接受 `Preflight` 与 `CollectDiagnostics` |
| 引导数据的授权（§5.1） | 主机 A 的身份请求主机 B 的 `HostTask` 与引导数据，被 hub apiserver 的 RBAC 拒绝（不只是被过滤代码拒绝）；`provisioned` 置真或 1 小时之后，同一请求被拒绝；停掉 provider，授权的 Role 与 RoleBinding 照样在到期后被注册控制器成对回收（决定 H-4）；Role 与 RoleBinding 带 `cluster.matrspace.com/bootstrap-grant` 标签与到期注解 |
| 同名冲突（§4.6） | 已有同名的纳管集群时创建 Cluster API Cluster：不产生平台 Cluster，Cluster API Cluster 带冲突注解，`HostCluster` 不置 `provisioned`，没有主机被认领 |
| 根 CA 更换（§15.3） | 按 RFC 0002 §4.7 走完三个阶段：阶段 1 后控制面节点的认证配置与全部节点的仓库 CA 含新旧两根，`HostCluster.status` 报告新的信任包版本；有一台主机报告的信任包版本仍低于阶段 1 发布的版本时，不进入阶段 2；阶段 3 后只含新根；全程直连令牌与镜像拉取不中断。另以用户自带入口证书的 hub 跑一遍，认证配置里的 CA 是用户的 CA |
| 控制面资格（§5.3） | 无资格的主机被控制面 Machine 认领的尝试失败；在资格预设的 `Host` 上用泄露的入网命令抢先入网，资格无效，拿不到控制面引导数据 |
| SSH 凭据撤销（§5.4） | 入网后 `matr-host-bootstrap` 里的 Secret 被删；专用公钥从 `authorized_keys` 删除；密码类凭据标“需人工轮换”；支持包里没有它；网关身份与主机身份读不到这个命名空间；15 分钟的入网令牌过期后 provider 重新申请，累计 2 小时后删除凭据 |
| 系统扩展的卸载（§17.7） | 有 Cluster API Cluster、有未报废的 `Host`、有未终结的 `UpgradePlan`、`NodeMaintenance` 或 `EtcdRestore` 时，删除 Installation `cluster-lifecycle` 被拒绝，状态里列出各类计数；全部清掉后允许卸载，CRD 保留 |
| 身份指纹（§5.2） | 克隆一台已入网的虚拟机并启动，原主机的 `IdentityVerified` 置假，控制面资格撤销 |
| 跨集群复用（§4.4） | 集群 A 释放的主机，在 `Reenroll` 的池里不能被集群 B 认领；删除并同名重建一个节点池，它不继承原来的预留 |
| 本地审计的哈希链（§5.8） | hub 按心跳记录检查点；改动中间一条记录并从那里重算整条链，支持包采集时与检查点比对，断言篡改被发现 |
| `UpgradePlan` 的批准（§12.2） | 经 mcp 通道与经令牌各创建一个预填 `spec.approval` 的计划，都被拒绝；把甲计划的批准抄到乙计划，不执行；批准后改 `spec.target` 被拒绝；带旧纪元的批准不执行 |
| 直接改版本字段（§12.2 规则 6） | 集群管理员直接改 KubeadmControlPlane 的 `spec.version` 被拒绝，对象上带什么注解都一样；平台管理员不带重新认证被拒绝 |
| 暂停的两类（§4.2） | 人工暂停的集群上不产生任何操作；`UpgradePlan` 持有暂停时只产生该步骤的操作 |
| 禁止回落（§12.5） | 对不能原地更新的变更，计划阻断（U-13）；断言没有 Machine 带上删除时间戳 |
| 证书续期（§15） | 把证书时间调到临近到期，成员集群逐台续期且门禁生效；hub 的定时器在三节点上不同时重启 |
| 认证配置的重新加载（§15.3） | 只改认证配置文件、不重启 apiserver，新的签发方生效 |
| 恢复的密钥（§13.3） | 备份私钥不出现在 hub 的任何对象与日志里；`wrappedKeys` 只能被对应的主机解开 |

### 22.4 实现层的四组用例【建议】

e2e 之外，判断“实现完成”还需要下面四组；前两组不需要主机：

| 组 | 内容 | 环境 |
|---|---|---|
| 准入策略矩阵 | 每条准入策略 ×{允许的身份、被拒的身份}×{CREATE、UPDATE}。覆盖 §4.1（控制器写的字段、保留前缀、名字等于命名空间后缀、`matr-host-bootstrap` 的写入者）、§4.2（`paused-by` 注解）、§4.3（`HostAction`、`disposition`）、§4.4（选择器的键）、§4.5（按字段的写入者、模板不可变）、§5.3（控制面资格）、§5.5（`HostTask`）、§5.6（引导配置）、§9.1（端点）、§12.2（规则 1、2、4、6；以 `HubEpoch` 为参数对象，没有 `Recovery` 时批准照常写入）、§12.5（禁止回落的节点池上会触发 rollout 的改动；`lifecycle.matrspace.com/replace-approved` 只接受三种写入者，反例：三种写入者之外的身份写这个注解被拒，例如不带重新认证的平台管理员、Cluster API core 的身份）、§14.2（决定）、§17.7（例外第 1–6 项的收窄条件）、§21（集群管理员在 `matr-capi-<集群名>` 里的各项写） | envtest |
| 控制器层 | 两个 `HostMachine` 同时认领一台主机，恰好一个成功；§4.3 转移表的每一行；预留到期的计时与 `releaseAfter`；主机不可达时删除 `HostMachine`；`HostAction` 的 `observedGeneration` 或纪元不符时拒绝；§4.4 清理与回池的三条不变量各一个反例：`Reset` 失败或报 `Interrupted` 时主机不离开 `Releasing` 或 `Reclaiming`，provider 重启或重复调谐后同一次删除不写第二个 `Reset`，认领写到一半（`Host.spec.claim` 已写、`hostRef` 未写）时删除 `HostMachine`，这条 claim 被清除、不留孤儿认领（决定 H-6） | envtest |
| 故障注入 | 在 `Bootstrap`、`Reset(Reclaim)` 与 `KubeadmUpgrade` 执行中杀掉主机 agent 并重启主机，断言行为与 §5.5 的“中断后的处理”一致；认领中重启 provider；`UpgradePlan` 执行中停掉 hub | 虚拟机 |
| 契约符合性 | 复用 cluster-api v1.14.4 `test/e2e` 下的 `quick_start.go`、`md_scale.go`、`cluster_upgrade.go`、`node_drain.go`、`cluster_deletion.go`（附录 A 第 24 条；能否以库的方式直接复用，实现时核对）；`kcp_remediations.go` 与 `md_remediations.go` 改写为外部修复的版本 | 虚拟机 |

---

## 23. 待验证项与判定标准

验证 1 于 2026-11-15 做完，报告在 [docs/validations/01-host-provider.md](../validations/01-host-provider.md)；报告经独立复核，复核后补做的单控制面重跑与 nftables 数据面在报告里记为 2026-11-16（验证服务器的 UTC 日期，本地仍是 2026-11-15）。验证由开工前的原型完成，执行者不是 C 线；本文“开始前由 C 线确认”的标准没有经 C 线确认，判定按本文现行文本写定的标准做。2026-12-06 按负责人授权由编排者代 C 线确认这些标准（§3.1 的 S4–S6 与第 0 步，§8.2、§9.5、§12.4、§12.6、§10 与本节验证点写定的标准），按现行文本认可，不改标准本身，验证结论不改（决定 H-10）。回填只按事先写定的标准改写：原标【待验证 1】的章节，有定论的改标【已验证 1】并写入结论，没有定论的改标“验证 1 后待定”，工作假设不变，列入下面“验证后待定的事”；§10、§16 原标【建议】，结论或结果写在节首，§10 的标题另注复核标准的状态，§16 的标题不变（见下面的汇总表）；上游事实有实测或源码证据的直接改正，注“验证 1 实测”或“验证 1 读源码”；报告提出的其余修改建议不进正文，列入“验证后待评审的建议”。原有的候选、判定标准与工作假设保留在下文与各节，供追溯。2026-11-16 写入 2026-11-15 的决定，见“决定（2026-11-15）”。2026-12-02 写入补测结论与 2026-11-18 的决定，见“补测结果与决定（2026-11-18）”。2026-12-06 补记决定 S-5 的补跑结果，见同一小节与 §10“S-5 补跑的结果”。同日另写入负责人授权编排者定稿的决定 T-1、T-2、T-4、T-5、T-6，见“决定（2026-12-06）”。

### 决定（2026-11-15）

2026-11-15 负责人按[决定单](../validations/decision-sheet-2026-11-15.md)代 A–F 线与评审人作出 31 条决定，全部取推荐项（[决定记录](../validations/decisions-2026-11-15.md)）；涉及本文的有 5 条：A-1、A-2、A-3、A-4 与期限规则 G-3。A 组三项补测共用验证服务器，按 A-3（含 A-1 第 3 条）→ A-1 其余 → A-4 的顺序做（决定单“跨组问题”第 13 条）。

| 决定 | 取什么 | 本文改写的章节 | 状态 |
|---|---|---|---|
| G-3 | 按字面起算：本单定下的事 2026-11-29 前写进 RFC；要补测的以 2026-11-29 为目标，赶不上的照报告或 RFC 已写的时点，没写的不晚于第 10 周（把握中） | 本节“验证后待定的事”第 1–4 条逐条有处理；本表 | 已定 |
| A-3 | 现在评估：先写定评估标准，再跑 Cilium 与“Calico 加启动污点门禁”两组；评估期间 Calico + nftables 仍是工作假设（把握高） | §10 决定段；摘要第 8 条、§2 Q17、§24 第 3 条、§25 第 20、37、38 条加状态；本节待定第 3 条（表后说明）、待评审第 16、17 条与验证 1 表 §10 一行。评估标准与处置在评估前已写在 §10 末尾，评估时点已写在待定第 3 条末句 | 已定，见“补测结果与决定（2026-11-18）” |
| A-4 | 现在补两种：Rocky 9、Debian 13 各补跑一轮复核标准第 1、2 条；Alma 9 交阶段一 F 线每周的装机 e2e（把握中） | §10 标题与决定段；本节待定第 4 条（表后说明）、待评审第 4、16 条与验证 1 表 §10 一行。判定标准在补跑前已写在 §10 第二段之后 | 已定（Calico nftables 数据面一侧已补跑），见“补测结果与决定（2026-11-18）”；所选 CNI（Cilium）一侧已定（补记（2026-12-06）：按决定 S-5 于 2026-12-06 补跑，Rocky 9、Debian 13 都没有出现，见同一小节） |
| A-1 | 现在补测再定：按 §9.5 原四条补测，标准不动；工作假设 P1 不变（把握中） | §9.5 标题与决定段；§2 Q15、§25 第 21 条加状态；本节待定第 1 条（表后说明）、待评审第 15 条与验证 1 表 §9.5 一行。判定标准与处置在补测前已写在 §9.5 末尾 | 已定，见“补测结果与决定（2026-11-18）” |
| A-2 | 作为候选进阶段二：改过的 A 登记为 A′，验证 1 的结论不改；转正要满足 ① ②，转正前支持矩阵维持“升级需备用主机”（看到验证 1 的结果之后改的方案，决定 A-2；把握中） | §12.4 标题、决定段、候选表 A′ 一行与“A′ 的转正条件”；§2 Q23；§17.4 首段；§17.6 H1；本节待定第 2 条、待评审第 9 条、验证 1 表 §12.4 一行、“原型与评估”、带日期的复核 1.38 一行 | 已定（转正等阶段二重跑）。2026-12-06 按决定 T-1 改写：重跑的产品基线、第 3 条的 kube-proxy 一项与次版本按所选 CNI 写，1.37 → 1.38 不再是转正条件，见 §12.4 与“决定（2026-12-06）”（看到结果之后定的读法，决定 T-1）；原写“已定（转正等阶段二重跑；1.37 → 1.38 在 Cluster API 正式支持 1.38 之后）” |

### 补测结果与决定（2026-11-18）

2026-11-16 至 11-18 按补测前写定的标准做了补测，报告有三份：[补测 S1](../validations/s1-host-provider-supplement.md)（A-3、A-1、A-4，本文涉及的都在这一份）、[补测 S2](../validations/s2-authserver-supplement.md) 与[补测 S3](../validations/s3-mcp-tools-call.md)（不涉及本文）。2026-11-18 负责人对补测留给人定的事作了 10 条决定，全部取推荐项（[决定记录](../validations/decisions-2026-11-18.md)）；改本文做法的有 3 条（S-1、S-3、S-5），S-8、S-9 与验证 1 的环境有关、不改本文的做法，各记一行，S-10（`.gitignore`）与本文无关。本文涉及的补测有 3 项：A-3、A-1 已出结论；A-4 在 Calico nftables 数据面一侧已出结论；所选 CNI（Cilium）一侧按决定 S-5 补跑，2026-12-02 写入时计数运行没有做、记无法判定，2026-12-06 补跑做完，两种系统都没有出现，结果在 2026-12-06 补记（下表 A-4 Cilium 一侧一行）。决定 G-3 定的写入期限是 2026-11-29，实际写入日是 2026-12-02，晚于期限。落在哪一行、数字与把握照抄报告；补测前写定的判定标准（§9.5 末、§10 第二段之后、§10 末）原样保留。

| 决定 | 补测结果（落在映射哪一行，报告位置） | 补测后的决定 | 本文改写的章节 | 状态 |
|---|---|---|---|---|
| A-3 | 落预注册第 3 节（即 §10 末尾的结论表）第二行“G 不通过｜C 通过”：改选 Cilium（1.20，替代 kube-proxy），把握中（补测 S1 第 1.5、1.6 节）。C 组（Cilium）第 1–5 条都满足：18 次有效加入 0 个放行样本，余量全为正，最长中断 4 s。G 组（Calico 加启动污点门禁）第 3 条（最长中断 12 s）与第 6 条（kubeadm 控制面 join 不按 `taints` 登记 Node，门禁做不到）不满足，26 次加入 0 个放行样本；改选由这两条触发，不是因为 Calico 加门禁仍有放行。B 组（对照）复现了放行（4 次加入、9 个样本），机理对得上。C′ 没有跑。A-4 在 Debian 13 上触发的 Cilium 对照第 1 条出现，按“否则维持上表的结论”定稿 | S-1：G 组取“不通过”，即改选 Cilium；计数前冻结的文字两种读法都有依据，没有写哪个优先（看到结果之后定的读法，决定 S-1）。未采用：取“无法判定”，CNI 不定稿，G 组按 G-3 补跑（现在的门禁机制下补跑也凑不够 14 次） | 摘要第 8 条；§2 Q17；§6.2 S-01；§7.1（`host/binaries/`、`host/images/` 两行）；§8.1 kube-proxy 一行；§8.2 末句；§10（标题、节首的现行结论、“补测结果（A-3）”与“决定 S-1”两段、比较表的三行、结论与原建议、对版本基线的影响、复核标准的现状、CNI 适配层）；§11.2（所选 CNI 的名字）；§22.2；§24 第 3 条；§25 第 20、37、38 条；附录 A 末段；本节“决定（2026-11-15）”的状态、验证结论汇总、待定第 3 条（表后说明）、待评审第 16、17 条、验证 1 表 §10 一行与 V4 | 已定 |
| A-1 | 落预注册第 3 节第二行“任一条不满足”：按 §9.5“不满足”处置，维持 P1，节点本地代理不提供，总体设计 4.5 的“目标形态”一句改为“不提供”，把握中（补测 S1 第 2.5、3.6 节）。按所选 CNI（Cilium）：第 1、2、3 条满足；第 4 条不满足，硬关 VIP 持有者时工作节点 Lease 最大间隔 45.5 s，超过 30 s，后半句满足（最长 2 s、4 s，拒绝组 0）。补测没有剩下无法判定的项。这一结局以 A-3 取“G 不通过”为前提 | S-3：按冻结的文字维持“不提供”；“本机代理在后端失效时断开会话”写进 §9.5，作为以后重新考虑 P2 的前提（看到结果之后的处置，决定 S-3）；阶段二另写预注册重测，照决定 A-2 的先例注明“看到结果之后改的方案”。未采用：现在打开 `shutdown-sessions`、另写标准重测（与决定 A-1“一次定下”相抵） | §9.5（标题、决定 A-1 一段的期限句、“补测结果”与“决定 S-3”两段、候选表、“不满足”处置后的一句）；§2 Q15；§5.5 `ApplyNodeConfig` 一行；§17.1 表里的一行；§25 第 21 条；本节“决定（2026-11-15）”的状态、验证结论汇总、待定第 1 条（表后说明）、待评审第 15 条、验证 1 表 §9.5 一行、“原型与评估”加一行 | 已定 |
| A-4（Calico nftables 数据面一侧） | 落预注册第 3 节第一行“两种系统都没有出现”：§10 复核标准第 1、2 条在 Rocky 9、Debian 13 上都没有出现，把握中（补测 S1 第 4.5、4.6 节）。Rocky 9 连通最长 3 s，放行 0。Debian 13 的 nftables 数据面下升级与重入时连通中断 6–8 s，原因没有查清；按规则在 Debian 13 上跑了 Cilium 对照 `dc`：一次控制面重入失败，第 1 条出现（原因不明，不一定与所选 CNI 有关），第 2 条与连通只跑到第 1 轮、无法判定，Cilium 一侧把握低（`dc` 一次的把握；S-5 补跑之后见 §10“S-5 补跑的结果”）。映射第一行是按 Calico 写的；本文按 Calico、Cilium 分开写，偏离映射第一行“§23 待定第 4 条改已定”的字面（补测 S1 第 4.9 节第 14 条） | 没有单列：待定第 4 条按 Calico、Cilium 分开写，方法冻结超出“只填下列项”的 10 条照接受（决定记录“没有单列、按报告现状处理的事”）。`dc` 的归属与 Cilium 的装机见下一行 | §10（标题、第二段、“补测结果（A-4）”、已知问题、复核标准的现状）；本节“决定（2026-11-15）”的状态、验证结论汇总、待定第 4 条（表后说明）、待评审第 4、16 条、验证 1 表 §10 一行与 V4 | 已定（Calico 一侧）；Alma 9 在阶段一 F 线每周的装机 e2e 里判 |
| A-4（所选 CNI Cilium 一侧，决定 S-5 的补跑） | 补记（2026-12-06）：Rocky 9、Debian 13 都落 S-5 预注册第 3 节第一行“没有出现”，把握中（补测 S1 的作者看到结果之后定的档，负责人 2026-12-06 认可（决定 T-6）；补测 S1 第 5.6、5.7 节）。2026-12-06 各一次计数运行（Rocky 9 `rc`、Debian 13 `dc2`）：第 1、2 条都没有出现，10 次加入都成功；连通 T0–T1 整段最长中断 Rocky 9 为 2 s、Debian 13 为 4 s。整轮重跑都是 0 次，没有被归“服务器”的失败或超过 5 s 的中断，“有宿主侧证据可重跑”这条豁免没有用到（这条豁免 A-3 的 C 组与 Calico 各组没有）；试运行（`rct`、`dct`）里没有不能归原型脚本的失败或超过 5 s 的中断；`dc2` 在 T1 处的一段两种读法都落第一行。预注册第 2、3 节 `13114f6`，方法冻结 `23fb51a`，结果 `9000bb3`、`ed9f65c`。前情：2026-12-02 写入时这一行是“计数运行没有做，落第三行，无法判定”（第一个占用期里流程中断），已由按决定 G-3 的补跑接替 | S-5：Cilium 在 Rocky 9 与 Debian 13 上各补跑完整的一轮，先写定标准并冻结；`dc` 的“出现”照记，新一轮另记。未采用：交阶段一 F 线装机 e2e；`dc` 不重跑；按 RFC 文本把 `dc` 认作环境原因。所选 CNI 自己在一级系统上出问题时交负责人，不自动改回 Calico（没有单列） | 文首状态；摘要第 8 条；§2 Q17；§10（标题、节首的现行结论、“补测结果（A-3）”主要局限与“补测结果（A-4）”的把握句、“决定 S-5”与“S-5 补跑的结果”两段、已知问题第 2 条、复核标准的现状）；§11.2；§22.2；§24 第 3 条；§25 第 38 条；本节节首说明句、本小节说明句与 S-8 一行的状态、“决定（2026-11-15）”的状态、验证结论汇总、待定第 4 条（表后说明）、待评审第 4、16 条、验证 1 表 §10 一行与 V4 | 已定（补记（2026-12-06））：两种系统都没有出现；Debian 13 上 `dc` 的“出现”记为一次没有复现的已知问题，不写成已排除；Alma 9 仍在阶段一 F 线每周的装机 e2e 里判 |
| —（验证服务器） | — | S-8：验证服务器 iptables FORWARD 链上 `v01-kind-to-matr-lab` 那条 ACCEPT 规则，在 S-5 的补跑与收尾之后删除，只删这一条运行时规则。未采用：保留 | 无（不改本文的做法） | 已定；删除排在 S-5 的补跑与收尾之后。补记（2026-12-06）：收尾时已删去（2026-12-06 09:44:53 UTC，只删这一条；补测 S1 第 7 节末） |
| —（lab 脚本） | — | S-9：去掉 lab 脚本里密钥文件名的默认值，改为要求显式设置 `MATR_LAB_KEY`，不改写历史。未采用：接受默认值；改写历史并强推 | 无（不改本文的做法） | 已定 |

补测 S1 第 1.7、3.7、4.7 节另列了本文之外要改的地方（总体设计第 8 节决策 21、4.5、第 5 节、7.1、7.5、4.10、11.1 第 1 项、11.3、13.1，报告 01 的补记），各在该文档里写。

### 决定（2026-12-06）

2026-12-06 负责人授权编排者把要负责人定的事按推荐定稿，答复照录：「需要我定的事情全部按照你推荐的最优解定稿推进」。各项由编排者给出推荐后定稿：T-1–T-5 每项一人起草、一人对抗式复核，五项复核都维持推荐并改了正文；T-6、T-7 由编排者直接处理，没有经起草与复核（[决定记录 2026-12-06](../validations/decisions-2026-12-06.md)）。涉及本文的有 5 条：T-1、T-2、T-4、T-5、T-6；T-3 不涉及本文（见 RFC 0001、RFC 0003），T-7（原始日志另存）不改本文。改了事先写的读法的只有 T-1 的 (1)–(3)，标“看到结果之后定的读法，决定 T-1”；其余是映射没有写到的空白处的设计取舍或写法统一，不标。

| 决定 | 取什么 | 本文改写的章节 | 状态 |
|---|---|---|---|
| T-1 | A′ 的转正条件 ② 按所选 CNI 写，本节五条判定标准与条件 ① 不改：(1) 产品基线取重跑时 §8.1 的运行时基线与 §10 的所选 CNI（现在 Cilium 1.20，替代 kube-proxy）；(2) 重跑三个连续的次版本 N−2 → N−1 → N，N 是重跑登记时按总体设计 7.1 得出的自建默认版本，三个都在所用 Cilium 与 Cluster API 的范围内（现在 1.34 → 1.35 → 1.36），所选 CNI 没有测的次版本不用作重跑的版本、不为凑版本改 CNI，这是转正前的一次性条件，1.37 → 1.38 不再是转正条件；(3) 第 3 条的 kube-proxy 一项每跳之后按 S-5 预注册 2.3 的三项核对，不符按第 3 条不满足计；(1)–(3) 是看到结果之后定的读法（决定 T-1）。(4) 装回 kube-proxy 的情形要测得到：① 的实现不能假定 kubeadm-config 里的 `proxy.disabled` 仍为真，另有工作节点的形态起点集群先经 C 升一次，重跑按离线方式供给镜像。后果：所选 CNI 的集群第一次跨次版本升级时，C 与同机重置重入的新控制面 `kubeadm join` 预检会要 kube-proxy 镜像；A′ 的 `upgrade apply` 只在 kubeadm-config 之前被 rollout 改写过时才要（读源码的推断）。离线包照带这个镜像，只为满足预检；等离线 e2e 实测所选 CNI 集群的跨次版本升级（§22.2 的“升级”路径与单控制面升级，阶段二）确认预检不再要它，再去掉 | §12.4“A′ 的转正条件”②；§7.1 `host/images/` 一行；本节节首说明、“决定（2026-11-15）”A-2 一行的状态、待定第 2 条、待评审第 9 条、“原型与评估”A′ 一行、带日期的复核 1.38 一行与新加的 Cilium 1.21 一行；附录 A 表头与第 27–29 条 | 已定（转正等阶段二重跑；kube-proxy 镜像能否从离线包去掉，等离线 e2e 实测所选 CNI 集群的跨次版本升级，阶段一的装机与扩缩 e2e 测不到） |
| T-2 | 内核门槛与宿主依赖按版本元组里各组件的官方要求合成，所选 CNI 的一份随 CNI 适配层：K-02 取各组件内核下限的最高者，现在是 Cilium 1.20.4 的 5.10，只比版本号，`allowOutOfMatrix` 仍不放宽；K-04 写定为 Cilium 1.20.4 的五组内核配置，其中 socket-LB 一组只告警；N-06 删去 10256，适配层写上 Cilium 的端口；S-01 不再列 nft、conntrack、socat，清单不写成封闭的列举。映射没有写到的空白处的设计取舍 | §6.2 K-02、K-04、S-01、N-06；§10 比较表“内核下限”一行、适配层职责句、适配层表引言与“宿主二进制”“内核与内核模块”“端口”三行；§25 第 20 条；文首“事实依据”一格；附录 A 表头、第 30、31 条与末段 | 已定（其余组件的内核下限与宿主工具随版本元组发布时补核） |
| T-4 | 1.0 的集群模板只带 Cilium：阶段一的固定内置组件清单与阶段二起的集群模板只有一个 `CNI` 条目，取 Cilium；Calico 不进 1.0 的集群模板、离线包与装机矩阵 e2e；CNI 适配层与模板的 `CNI` 类别保留，以后另加 CNI 先写定它自己的装机矩阵与复核标准；纳管集群与用 Helm 装在已有集群上的 hub 不受影响，`matrctl` 引导的 hub 装 Cilium。原交评审（§24 第 3 条），按授权定下；映射没有写到的空白处的设计取舍 | 摘要第 8 条；§2 Q17；§7.1 `host/images/` 一行；§10 结论之后一段；§11.2；§17.2 第 7 步；§18 `category` 一行；§22.2；§24 第 3 条；§25 第 38 条；附录 B.8 的 CNI 条目与示例后的说明 | 已定 |
| T-5 | 几处一致性收尾：Alma 9 按 S-5 预注册第 3 节写，出现时交负责人定是否重开 CNI 决定，不自动改回 Calico，冻结段里的“重开”由紧邻的读法说明覆盖；Cilium values 正文不写项数（本文已照此写，不改）；改选的注按块核过，本文判定标准段之外没有缺注的块 | §10 第二段末句；§10 末尾判定标准段前的读法说明 | 已定 |
| T-6 | S-5 补跑的“把握：中”维持“中”，负责人 2026-12-06 认可；“补测 S1 的作者看到结果之后定的档”一类的注补“负责人 2026-12-06 认可（决定 T-6）” | §10“S-5 补跑的结果”；本节“补测结果与决定（2026-11-18）”A-4 Cilium 一侧一行、验证结论汇总 §10 一行、待定第 4 条表后说明、验证 1 表 §10 一行 | 已定 |

### 验证结论汇总（2026-11-15）

| 验证 | 结论 | 把握 | 本文按结论改写的章节 | 报告 |
|---|---|---|---|---|
| 验证 1：复用还是自研 | 自研，只沿用主机池与认领模型。S2 成立；S1、S3 不成立；S4（只记录）在效果上成立，依据是 Job 路径要改上游代码 | 高 | §3（§3.1 一处事实改正，第 0 步的标准加注）；摘要第 1 条；§2 Q1；§24 第 1 条 | [报告](../validations/01-host-provider.md) 第 6.1、6.2、7 节 |
| 验证 1：etcd 补丁版本 | 取 A（装机时钉住）；B 的插入滚动保留 | 中 | §8.2；摘要第 7 条；§2 Q13 | [报告](../validations/01-host-provider.md) 第 11.2 节 |
| 验证 1：节点本地代理 | 无法判定，维持 P1；“无法判定时”的处置交评审。补测 S1：按所选 CNI（Cilium）第 4 条不满足，落映射第二行“任一条不满足”，维持 P1，节点本地代理不提供（决定 S-3） | 中。补测 S1 之后：中 | §9.5 标“验证 1 后待定”；§2 Q15。补测 S1 与决定 S-3：§9.5 改标“已定（决定 A-1；补测 S1）”，见“补测结果与决定（2026-11-18）” | [报告](../validations/01-host-provider.md) 第 11.6 节；[补测 S1](../validations/s1-host-provider-supplement.md) 第 2、3 节 |
| 验证 1：单控制面就地升级 | A 原样不成立；成员集群单控制面就地升级不与 hub 同等支持，另有工作节点的单控制面维持“升级需备用主机”，控制面兼工作节点的单节点没有受支持的升级路径（这一形态验证 1 没有测）；改过的 A 交评审 | 中 | §12.4；§2 Q23；§12.6 R-b 与 §17.5 差异表的依赖说明；§17.4 首段；§17.6 H1；§25 第 3 条 | [报告](../validations/01-host-provider.md) 第 11.5、11.11 节 |
| 验证 1：回滚 | 取 R-a，先控制面、后工作节点池 | 中 | §12.6；§2 Q24 | [报告](../validations/01-host-provider.md) 第 11.4 节 |
| 验证 1：同机重置重入与默认本地卷 | local-path 在 Ubuntu 24.04、Rocky 9、Debian 13 上通过 §16 测试定义第 3 条，阶段一默认取 local-path | 中 | §16 | [报告](../validations/01-host-provider.md) 第 11.3 节 |
| 验证 1：控制面端点如何取值（总体设计 11.1 第 1 项的问题） | 维持 VIP 或域名 | 中 | 无（§9.1 不变） | [报告](../validations/01-host-provider.md) 第 11.6 节 |
| 验证 1：§10 Calico nftables 数据面的复核 | 第 3 条成立，触发重新评估 Cilium；第 1、2 条无法判定。补测 S1：重新评估落“G 不通过｜C 通过”，默认 CNI 改选 Cilium（1.20，替代 kube-proxy）（看到结果之后定的读法，决定 S-1）；第 1、2 条在 Calico nftables 数据面上已补跑，Rocky 9、Debian 13 上没有出现；所选 CNI（Cilium）在这两种系统上按决定 S-5 补跑，第 1、2 条没有出现，连通不超过 5 s（补记（2026-12-06）） | 低。补测 S1 之后：改选 Cilium 中；Calico 的第 1、2 条中；Cilium 一侧低（`dc` 一次的把握）。S-5 补跑之后（补记（2026-12-06））：Cilium 在 Rocky 9、Debian 13 上中（补测 S1 的作者看到结果之后定的档，负责人 2026-12-06 认可（决定 T-6）；补测 S1 第 5.7 节） | §10；摘要第 8 条；§2 Q17；§24 第 3 条；§25 第 38 条。补测 S1 与决定 S-1、S-5：§10 改标“已定（决定 A-3；补测 S1）”，随之改的章节见“补测结果与决定（2026-11-18）”；S-5 的结果 2026-12-06 补记 | [报告](../validations/01-host-provider.md) 第 11.9 节；[补测 S1](../validations/s1-host-provider-supplement.md) 第 1、4、5 节 |
| 验证 1：同机重置重入与 `kk upgrade cluster` 的对照（V9） | 只记录，不判定 | — | 无 | [报告](../validations/01-host-provider.md) 第 11.8 节 |

### 验证后待定的事

| # | 事项 | 来自 | 由谁定 | 涉及章节 |
|---|---|---|---|---|
| 1 | §9.5 无法判定时怎样处置。报告给出两种做法：(1) 按“没有证明满足即视同不满足”处理，总体设计 4.5 的“目标形态”一句改为“不提供”；(2) 4.5 维持“目标形态”的写法并注明“验证 1 无法判定”，阶段二按第 3 条与第 4 条后半句补测后再定，(2) 在 §9.5 写定的标准之外，采用时要在 §9.5 明说。定之前维持 P1。补测的判定标准与处置已写在 §9.5 末尾（2026-11-16，补测前，决定 A-1）；补测以 2026-11-29 为目标，赶不上的不晚于第 10 周（G-3） | 验证 1（报告第 11.6 节） | 本 RFC 评审 | §9.5；总体设计 4.5 |
| 2 | 改过的 A（第 6 步另对齐每台 Machine 的 KubeadmConfig）是否作为成员集群单控制面的路径进入阶段二。定之前支持矩阵维持“升级需备用主机”。**已定**（决定 A-2）：作为阶段二候选 A′ 登记，验证 1 的结论不改；转正条件 ① ② 与重跑要求写在 §12.4（看到验证 1 的结果之后改的方案，决定 A-2），1.37 → 1.38 的补跑见带日期的复核。**已定**（决定 T-1，2026-12-06）：② 的产品基线、第 3 条的 kube-proxy 一项与次版本按所选 CNI 改写，1.37 → 1.38 不再是转正条件（§12.4；看到结果之后定的读法，决定 T-1） | 验证 1（报告第 11.5、11.11 节） | 本 RFC 评审 | §12.4；§17.4；§17.6 H1；带日期的复核 |
| 3 | §10 触发的重新评估 Cilium 的结果。评估前默认仍按 §10 的建议（Calico，nftables 数据面）。评估标准与结果处置已写在 §10 末尾（2026-11-16，评估前，决定 A-3）；评估以 2026-11-29 为目标，赶不上的不晚于第 10 周（G-3），并等复核标准第 1、2 条在 Rocky 9、Debian 13 上的补跑结果后定稿 | 验证 1（报告第 11.9 节） | 本 RFC 评审（§24 第 3 条；§10 由 F 线会签） | §10；§24 第 3 条；§25 第 38 条 |
| 4 | 是否、何时在 Rocky 9、Debian 13、Alma 9 上补跑 nftables 数据面的装机矩阵（见“验证后待评审的建议”第 16 条）。§10 复核标准第 1、2 条只在 Ubuntu 上跑了，补跑前这两条按无法判定记录，不影响第 3 条触发的重新评估。Rocky 9、Debian 13 补跑的判定标准已写在 §10 第二段之后（2026-11-16，补跑前，决定 A-4）；补跑以 2026-11-29 为目标，赶不上的不晚于第 10 周（G-3） | 验证 1（报告第 11.9 节） | 本 RFC 评审（§10 由 F 线会签） | §10 |

第 1、3、4 条的末句是 2026-11-16 在补测前写下的，原样保留，不在格内追加。2026-11-16 写入时三条都是**做法已定**、结论等补测（决定 A-1、A-3、A-4），标准与当时的期限见各条末句；第 4 条问的“是否、何时补跑”当时**已定**（决定 A-4）：Rocky 9、Debian 13 现在补跑，Alma 9 交阶段一 F 线每周的 Alma 9 装机 e2e。补测之后的结果（2026-12-02 写入，第 4 条所选 CNI 一侧 2026-12-06 补记，见“补测结果与决定（2026-11-18）”）：

- 第 1 条**已定**（补测 S1 第 2、3 节；决定 S-3）：四条按所选 CNI（Cilium）判，第 4 条不满足，落映射第二行“任一条不满足”，按 §9.5“不满足”处置：维持 P1，节点本地代理不提供，总体设计 4.5 的“目标形态”一句改为“不提供”。报告给出的两种做法都没有取（决定 A-1）；补测没有剩下无法判定的项。以后重新考虑 P2 的前提见 §9.5“决定 S-3”。
- 第 3 条**已定**（补测 S1 第 1 节；决定 S-1）：重新评估落“G 不通过｜C 通过”，默认 CNI 改选 Cilium（1.20，替代 kube-proxy），把握中；G 组落“不通过”是看到结果之后定的读法（决定 S-1）。第 1、2 条的补跑在 Debian 13 上触发了 Cilium 对照，对照第 1 条出现，按 §10 末尾“否则维持上表的结论”定稿。
- 第 4 条按 Calico、Cilium 分开写，不写成笼统的“已定”。这是偏离映射第一行“§23 待定第 4 条改已定”字面的写法（补测 S1 第 4.9 节第 14 条；决定记录 2026-11-18“没有单列、按报告现状处理的事”）：
  - Calico nftables 数据面**已定**（补测 S1 第 4 节）：Rocky 9、Debian 13 的补跑已做，§10 复核标准第 1、2 条没有出现。
  - 所选 CNI（Cilium）在 Rocky 9、Debian 13 上**已定**（补记（2026-12-06）；决定 S-5；补测 S1 第 5 节；预注册在分支 `spike/01-host-provider`，第 2、3 节 `13114f6`，方法冻结 `23fb51a`，结果 `9000bb3`、`ed9f65c`）：2026-12-06 两种系统各一次计数运行，§10 复核标准第 1、2 条都没有出现，连通最长中断 Rocky 9 为 2 s、Debian 13 为 4 s，两种系统都落预注册第 3 节第一行，把握中（补测 S1 的作者看到结果之后定的档，负责人 2026-12-06 认可（决定 T-6）；补测 S1 第 5.7 节）。加注：两种系统整轮重跑都是 0 次，没有被归“服务器”的失败或超过 5 s 的中断，“有宿主侧证据可重跑”这条豁免没有用到（这条豁免 A-3 的 C 组与 Calico 各组没有）；试运行（`rct`、`dct`）里没有不能归原型脚本的失败或超过 5 s 的中断。Debian 13 上 `dc` 的“出现”记为一次没有复现的已知问题（§10），不写成已排除。2026-12-02 写入时这一项记无法判定（第一个占用期里流程中断，计数运行没有做），已由按决定 G-3 的补跑接替。
  - Alma 9 仍在阶段一 F 线每周的装机 e2e 里判，按所选 CNI（Cilium）与第 1、2 条写断言；出现时交负责人，不自动改回 Calico。

### 验证后待评审的建议

下表是报告第 8 节提出、超出判定标准的修改建议，照录原意。第 4、9、15、16 条已由此前的决定定下，各条注明；其余各条 2026-12-06 逐条注明决定（决定 H-6），采纳的写进所列章节。

| # | 来自 | 建议 | 涉及章节 |
|---|---|---|---|
| 1 | 验证 1（报告第 8.1 节） | 把 RemoteMachine 的几处行为写成反例式的不变量：主机只在主机 agent 回报清理成功之后才回到“可认领”；同一次删除只执行一次清理（§5.5 按任务对象 UID、纪元、序号去重的机制已能做到，建议在 §11.1 点明它也防这种重复）；从未认领到主机的 `HostMachine` 能直接删除。另记：在 RemoteMachine 上，“清理不需要 SSH 凭据”与“清理成功才放回池”不改上游代码就不能同时满足，这一条在自研的 provider 里才能成立。**已定（决定 H-6）**：采纳。三条写成 §4.4 的“清理与回池的三条不变量”，§11.1 表后点明去重也防重复清理；§22.4 控制器层按三条各写一个反例。 | §4.4、§11.1 |
| 2 | 验证 1（报告第 8.1 节） | 补事实：k0smotron v2.3.1 不校验主机密钥，API 里也没有这个字段；佐证 §5.4 的要求只能在自研的 provider 里实现。**已定（决定 H-6）**：采纳，事实补进 §5.4。 | §5.4 |
| 3 | 验证 1（报告第 8.1 节） | 补事实：CABPK v1.14.4 输出顶层键为 `write_files`、`bootcmd`、`runcmd`、`ntp`、`users`、`disk_setup`、`fs_setup`、`mounts`，与附录 A 第 16 条一致；RemoteMachine 对后六个静默丢弃，佐证 §5.6“出现即拒绝”而不是静默忽略。另补：join 的引导数据里没有 Kubernetes 版本，`Bootstrap` 任务要带上 `Machine.spec.version`，主机 agent 按它选二进制。**已定（决定 H-6）**：采纳，两点都补进 §5.6。 | §5.6 |
| 4 | 验证 1（报告第 8.1 节；nftables 一句出自第 11.9 节） | §11.2 的清理白名单补上控制面 VIP，以及 `/run/calico/cgroup` 挂载、ipip 模块、CNI 拆除超时留下的沙箱。后三项来自 Calico iptables 数据面加 IPIP 的运行，只适用于这个数据面；nftables 数据面下清理已删 kube-proxy 与 calico 的 nft 表，删除集群后 CRI 里仍留已停止的 Pod 沙箱。**做法已定**（决定 A-4），补跑中：各项适用的数据面按 Rocky 9、Debian 13 的补跑结果补写，标准见 §10 第二段之后。**已定**（补测 S1 第 4.7 节；决定 A-4）：各项适用的数据面按补跑补写如下。控制面 VIP 的残留在 nftables 数据面上同样出现（Rocky、Debian 的控制面都有，由原型的第 3 版清理删掉）；nftables 数据面下要删的是 `ip kube-proxy`、`ip6 kube-proxy`、`ip calico`、`arp calico-arp` 四张表（第 3 版按名字删，两种系统都删净）；CRI 里已停止的 Pod 沙箱在 nftables 数据面下同样留着（每台 0–4 个；Debian 的清理记录里 `crictl rmp` 常有没删完的，之后经 containerd 删掉容器）；`tunl0` 在两种系统的 nftables 数据面下清理后都不在（IPIP 在两种数据面下都用）；`ipip` 模块与 calico 的挂载这次只在 Debian 上看过，都没有，Rocky 没有看。另记：iptables-nft 在节点上留下空的基础表（`ip`/`ip6` 的 mangle、filter、nat，切换过 iptables 之后多一张 `ip raw`），不属平台写入，不进白名单。上面带 calico、kube-proxy 名字的各项只对 Calico 成立，改选 Cilium 之后不再是所选 CNI 的清单（补测 S1 第 1 节；看到结果之后定的读法，决定 S-1）。所选 CNI（Cilium）的名字见 §11.2，取自补测原型的清理第 4 版；适用于哪些系统：A-3、A-4 时只在 Ubuntu 24.04（重新评估的 C 组）与 Debian 13 的对照 `dc`（只跑到第 1 轮）上核对过，清理后 Cilium 一节逐项为零。**已定**（补记（2026-12-06）；补测 S1 第 5.6、5.8 节；决定 S-5）：S-5 的计数运行里，清理第 4 版在 Rocky 9（`rc`）、Debian 13（`dc2`）上，缩到 1 的空闲主机与删除集群之后，hostcheck 的 Cilium 一节都逐项为零（接口、bpffs、cgroup2 挂载、目录、CNI 插件与配置、路由规则、`CILIUM_` 规则、tc 过滤器）；各 10 次加入都没有因残留失败，没有要按名字加进清单的；控制面 VIP 的残留在两种系统上同样出现，由清理第 4 版删掉；删除后 CRI 里已停止的 Pod 沙箱 Rocky 9 为 2、1、0、0 个，Debian 13 为 0。即 §11.2 的 Cilium 名字已在 Ubuntu 24.04、Rocky 9、Debian 13 上核对过；Alma 9 没有核对，留给阶段一 F 线每周的装机 e2e | §11.2 |
| 5 | 验证 1（报告第 8.1 节） | §9.3 补：VIP 持有者上的 kube-vip 每停一次，端点约 20 s 不可用（重入删除、就地升级重启 kubelet、断电都一样）；建议在 pre-drain 阶段与就地升级重启 kubelet 之前，先让本机交出 VIP（或调短租约后复测），再摘 etcd 成员或重启。**已定（决定 H-6）**：采纳“先交出 VIP”，写进 §9.3，交出等待有上限，超时即恢复本机清单、不放行并告警；调短租约不在 1.0 的默认里做，要做先另行复测。 | §9.3 |
| 6 | 验证 1（报告第 8.1 节） | 预检补两项：Rocky 9 的 `sudo` 不含 `/usr/local/bin`（主机 agent 用绝对路径调用二进制即可，这一条只影响经 SSH 执行的命令）；kubeadm 对 Rocky 9 的 5.14 内核报 `SystemVerification` 告警，判定表里归“告警”。**已定（决定 H-6）**：采纳，两项都补进 §6.2。 | §6.2 |
| 7 | 验证 1（报告第 8.2 节） | 1.36 的元组钉 3.6.11-0。补事实：本环境里 3.6.8 经重入直接进入 3.7.0、单成员 3.6.8 经 `kubeadm upgrade` 进入 3.7.0 都成功（各一次），kubeadm 不检查 3.6.11 这一前置条件；U-03 仍按上游要求阻断或插入，不放宽（这两条路径没有覆盖 3.6.8 成员在 3.7 集群里重启的情形）。**已定（决定 H-6）**：采纳，事实补进 §8.2；U-03 仍按上游要求阻断或插入，不放宽。 | §8.2、§6.5 U-03 |
| 8 | 验证 1（报告第 8.2 节） | 补实测：插入滚动在三控制面上约 375 s、端点中断合计约 46 s，与一次升级相当。**已定（决定 H-6）**：采纳，写进 §12.3。 | §12.3 |
| 9 | 验证 1（报告第 8.2 节） | A 的第 6 步要同时把每台 Machine 的 KubeadmConfig 改成 KubeadmControlPlane 按新版本算出的样子（本次碰到按版本写入的 `ControlPlaneKubeletLocalMode` 特性门控、钉住的 etcd `imageTag`），这依赖 Cluster API 的内部计算。改过的 A 若进入阶段二，条件：① 对齐不能照字段手写，要按 Cluster API 的期望状态计算（例如调用与 KubeadmControlPlane 同版本的 `desiredstate`），并在 Cluster API 每次升级时复核；② 按同五条标准重跑连续两个次版本，含 1.37 → 1.38。B（原地更新 hook）由上游计算期望状态，可在 v1.15 复核时一并评估。另补：单控制面就地升级时端点每跳约 150–210 s 不可用。**已定**（决定 A-2）：采纳；① ② 与重跑要求写进 §12.4 的候选 A′ 与“A′ 的转正条件”，端点每跳约 150–210 s 不可用写为 A′ 的代价，带日期的复核 1.38 一行改为针对 A′。**已定**（决定 T-1，2026-12-06）：② 按所选 CNI 改写：产品基线为所选 CNI，现在是 Cilium、不装 kube-proxy；三个连续的次版本以重跑登记时的自建默认版本为终点，都在所选 CNI 的测试范围内，1.37 → 1.38 不再是转正条件，带日期的复核 1.38 一行随之改写；第 3 条的 kube-proxy 一项按 S-5 预注册 2.3 核对（§12.4；看到结果之后定的读法，决定 T-1）。另补一条重跑要求：装回 kube-proxy 的情形要测得到（读上游源码后补的，决定 T-1） | §12.4；带日期的复核 |
| 10 | 验证 1（报告第 8.2 节） | 补 `ControlPlaneIsStable` 不挡降级的事实：它只在控制面“正在升级”时阻断，而“正在升级”只看 `spec.version` 是否高于 `status.version`。etcd 跨小版本时的处理不变。**已定（决定 H-6）**：采纳，写进 §12.6。 | §12.6 |
| 11 | 验证 1（报告第 8.2 节） | `UpgradePlan` 的步骤顺序在回滚时同样是先控制面后工作节点池。补：从改控制面版本到各工作节点池升完，MachineSet 预检挡住这些池的扩容与替换，所以 ① 计划应在控制面完成后尽快推进各池；② pre-drain 钩子放行前要检查这两项预检（或给 MachineSet 加 `machineset.cluster.x-k8s.io/skip-preflight-checks` 并说明理由），否则 `maxSurge: 0` 下节点池会先少一台、补不上。**已定（决定 H-6）**：采纳。① 写进 §12.1：控制面完成后立即推进各工作节点池；② 取前一种：§11.1 第 3 步的放行条件加 MachineSet 的两项预检，不加 `skip-preflight-checks` 注解，它会连带关掉版本偏差的保护。 | §12.1、§12.2 |
| 12 | 验证 1（报告第 8.2 节） | 第 8 步补：Cluster API v1.14.4 的 KubeadmControlPlane 与 MachineDeployment 在 `maxSurge: 0` 下都等旧 Machine 完全删除后才创建新 Machine，旧 Node 已被删除，这一步作为防线保留。第 11 步的门禁补：同名重入后 Pod 对象可能被新 kubelet 接管而不重建，按 Ready 与容器启动时间判断。**已定（决定 H-6）**：采纳，两点都补进 §11.1。 | §11.1 |
| 13 | 验证 1（报告第 8.2 节） | 负向用例的结果写进文档：重入窗口内删除的 PVC，要等节点回来后才由驱动清理目录；节点不回来时 PV 与目录会留着（推断）。OpenEBS LocalPV Hostpath 与 TopoLVM 没有测（实测部分已写进 §16 开头的结论段）。**已定（决定 H-6）**：采纳，写进 §16 的已知限制。 | §16 |
| 14 | 验证 1（报告第 8.2 节） | 维持 §9.1 的取值规则。补：26 次重入、两轮就地升级里端点不变；VIP 切换时间见 §9.3 的补充（本表第 5 条）。**已定（决定 H-6）**：采纳，§9.1 的取值规则不变，实测补进 §9.1。 | §9.1 |
| 15 | 验证 1（报告第 8.2 节） | 补实测：P2 下工作节点 kubelet 在 VIP 持有者断电时续约不中断（P1 断 24.1 s）；`tls-server-name: kubernetes` 让本机代理不用改证书；每次引导后都要重写 `kubelet.conf`。没有覆盖的是第 3 条（CNI 与 kube-proxy 改指本机）与第 4 条后半句（端点故障时的集群内访问）。§9.5 只写了“全部满足”与“不满足”的处置，建议补一句“无法判定时”的处置：按两种做法由评审选一（“验证后待定的事”第 1 条）。若选“阶段二补测”，这是标准之外的保留，要在 §9.5 明说。**已定**（决定 A-1）：两种做法都不取，现在按 §9.5 原四条补测；补测后仍无法判定时的处置已在补测前写在 §9.5 末尾。本条的实测部分随补测结果改。**已定**（补测 S1 第 2、3 节；决定 S-3）：按所选 CNI（Cilium）落映射第二行“任一条不满足”，维持 P1，节点本地代理不提供；补测没有剩下无法判定的项，“无法判定时”的处置没有用到。实测部分随补测改：P2 下硬关 VIP 持有者，工作节点 Lease 最大间隔在 Cilium 那次是 45.5 s（超过 30 s），在 Calico 那次是 11.9 s，P1 对照 23.5–24.4 s；45.5 s 那次 kubelet 的长连接经本机 HAProxy 落在被关的那台上，HAProxy 不断开已建立的会话，即“续约不中断”只在连接不落在被关的那台上时成立（推断）。第 3 条与第 4 条后半句已覆盖（§9.5“补测结果”）；`kubeadm upgrade node` 不覆盖工作节点的 `kubelet.conf`。以后重新考虑 P2 的前提与阶段二的重测见 §9.5“决定 S-3” | §9.5 |
| 16 | 验证 1（报告第 8.2 节） | 按“出现任一条即重新评估 Cilium”启动重新评估，评估要包括 Cilium 在新加入节点上的策略生效时机；Rocky 9、Debian 13、Alma 9 的 nftables 装机矩阵要补跑。另补两点事实：CABPK 没有 KubeProxyConfiguration，nftables 模式只能改 kubeadm 写下的 `kube-proxy` ConfigMap（或用 kubeadm 的 patches）；nftables 下 iptables 里仍有 kubelet 自己的 8 条规则。**已定**（决定 A-3、A-4）：重新评估现在做，每次加入记策略余量（新节点上策略生效的时机），标准见 §10 末尾；Rocky 9、Debian 13 现在补跑，标准见 §10 第二段之后，Alma 9 交阶段一 F 线每周的 Alma 9 装机 e2e。两项补测中。**已定**（补测 S1 第 1、4 节；决定 S-1）：重新评估落“G 不通过｜C 通过”，默认 CNI 改选 Cilium（看到结果之后定的读法，决定 S-1）；Cilium 在新加入节点上的策略生效时机已测：C 组 18 次有效加入的策略余量都为正（最小 +18.5 s），拒绝组成功的样本 0 个。Rocky 9、Debian 13 的 nftables 装机矩阵已补跑（Calico），第 1、2 条没有出现；Alma 9 仍交阶段一 F 线每周的装机 e2e。另补的两点事实：第一点只在装 kube-proxy 时用得到，改选后不装 kube-proxy（§8.1）；第二点在 Rocky 9、Debian 13 的 Calico nftables 数据面上同样看到（KUBE-/cali- 规则 8 条，补测 S1 第 4.5 节），Cilium 下的情形补测报告没有写。**已定**（补记（2026-12-06）；补测 S1 第 5 节；决定 S-5；2026-12-02 写“待补跑”）：所选 CNI（Cilium）在 Rocky 9、Debian 13 上各补跑一次计数运行，第 1、2 条没有出现，连通最长中断 2 s、4 s；新加入节点上的策略生效时机（旁证）：两种系统各 10 次有效加入的策略余量都为正（最小 Rocky 9 +17.472 s、Debian 13 +21.203 s），拒绝组成功的样本 0 个 | §10 |
| 17 | 验证 1（报告第 8.2 节） | 新增一步门禁（推断，待实现时验证）：新节点加入后，在 CNI 的策略同步完成（例如 calico-node Ready）之前不让工作负载调度上去，例如 `joinConfiguration` 里带一个启动污点，由主机 agent 或平台在 CNI 就绪后去掉。依据是报告第 11.9 节的意外放行。**做法已定**（决定 A-3），补测中：启动污点门禁在 §10 的重新评估里随 G 组（必要时 C′ 组）验证；是否写进 §11.1、§11.3，按 §10 末尾的结论表。**已定**（补测 S1 第 1 节；决定 S-1）：G 组（Calico 加启动污点门禁）26 次加入 0 个放行样本，但第 6 条不满足：kubeadm v1.36.6 控制面 join 不按 `nodeRegistration.taints` 登记 Node，20 次控制面加入“节点登记时已带污点”都不成立，属上游行为使门禁做不到；G 组不通过（看到结果之后定的读法，决定 S-1），C′ 没有跑。落结论表第二行（改选 Cilium）；这一行没有“门禁写进 §11.1、§11.3”一项，这两节不加。**仍待评审**：所选 CNI 上是否另做门禁没有写定。另记（补测 S1 第 1.7 节，不属映射，供评审参考）：门禁若要在登记那一刻就生效，要在 kubelet 登记时带上污点（没有测）；Cilium 默认由 operator 给新节点加 `node.cilium.io/agent-not-ready` 污点，agent 就绪后去掉。**已定（决定 H-6）**：所选 CNI（Cilium）上不另做平台门禁，§11.1、§11.3 不加。Cilium 自带两道同类机制（agent 就绪后才写 CNI 配置；`node.cilium.io/agent-not-ready` 污点），A-3 的 C 组 18 次与 S-5 的 20 次有效加入都是 0 个放行样本；这两项默认值写进 §10 的 CNI 适配层，不在 values 里关掉，改动按 §10 的复核标准重测。用 `nodeRegistration.taints` 设的启动污点在 kubeadm 控制面 join 上不在登记时生效（G 组第 6 条），经 kubelet 参数在登记时带上没有测。放行没有出现与这两道机制有关是推断，C 组 0/18 时单侧 95% 上限约 15.3%（§10）。 | §11.1、§11.3 |
| 18 | 验证 1（报告第 8.2 节） | 补实测：三节点 hub 的就地流程 1.36.6 → 1.37.2 成功，每台约 190–210 s，etcd 3.6.11 与 3.7.0 混跑正常，工作负载不受影响；端点中断只在 VIP 持有者重启 kubelet 时出现。第 4 步补一句：§8.2 取 A（钉住 etcd）后，`kubeadm upgrade apply` 读集群 `kubeadm-config` 里的 etcd `imageTag`，所以执行器要先把它改为新版本元组的值，再执行 `upgrade apply` / `upgrade node`；不改时 kubeadm 按旧的 `imageTag` 保持 etcd 不变（推断，没有测）。**已定（决定 H-6）**：采纳，写进 §17.4，`imageTag` 一句注明是推断，实现时验证。 | §17.4 |
| 19 | 验证 1（报告第 8.2 节） | 第二段的取证只用了 Cluster API 公开的字段与上游的 kubeadm，不依赖 provider；建议把“第二段的验证点不依赖 provider，可在自研 provider 的最小原型出来之前先做”写进 11.1 第 1 项。**已定（决定 H-6）**：采纳，并入 §25 第 40 条的补记：总体设计 11.1 第 1 项末尾的补记写明第二段的验证点不依赖 provider，以后同类验证可以先于 provider 原型做。 | §25 第 40 条 |
| 20 | 验证 1（报告第 8.3 节） | 从 KubeKey 建的集群迁来时要知道：kk 默认 etcd 是每台控制面上的 systemd 二进制（external），`kk upgrade cluster` 默认不升级 etcd，升级时先换全部节点的 kubelet；这类集群的 etcd 版本与 kubelet 偏差要在纳管预检里单独看。**已定（决定 H-6）**：采纳，写进 §20。 | §20 |
| 21 | 验证 1（报告第 8.1 节） | §3.2 的复用一栏与“本文要改写的章节”可删（回填按“候选方案的描述保留”没有删，复用一栏已注“验证 1 未采用”）。**已定（决定 H-6）**：不删，保留作追溯：§23 节首的回填规则写明原有的候选保留供追溯；复用一栏已注“验证 1 未采用”，不会误读。 | §3.2 |

### 验证 1：已有主机 provider 与集群生命周期

| 取决于它的章节 | 候选 | 工作假设 | 验证后 |
|---|---|---|---|
| §3 复用还是自研 | 自研；复用或贡献上游 | 自研（第 0 步可以提前判定） | 自研（验证 1，把握高；第 0 步已做，结论与运行一致） |
| §8.2 etcd 补丁版本 | A 装机时钉住；B 升级前补升 | A；B 的插入滚动是否保留由第 3 条决定 | 取 A；第 3 条成立，B 的插入滚动保留（验证 1，把握中） |
| §9.5 节点本地代理 | P1 不用；P2 本地代理 | P1 | 无法判定，暂不变（P1），见待定第 1 条；决定 A-1：现在补测，标准见 §9.5 末尾；补测（S1 第 2、3 节；决定 S-3）：按所选 CNI（Cilium）第 4 条不满足（硬关 VIP 持有者时工作节点 Lease 最大间隔 45.5 s，超过 30 s），落映射第二行，维持 P1，节点本地代理不提供，把握中 |
| §12.4 单控制面就地升级 | A 暂停后带外执行；B 原地更新 hook；C 备用主机 | A | A 原样不成立：另有工作节点的单控制面维持“升级需备用主机”（C），控制面兼工作节点的单节点没有受支持的升级路径（这一形态验证 1 没有测），B 只给开启实验特性的集群（验证 1，把握中）；改过的 A 见待定第 2 条；决定 A-2：改过的 A 作为阶段二候选 A′，转正条件见 §12.4 |
| §12.6 回滚 | R-a 调低版本经 rollout；R-b 带外重装 | R-a | 取 R-a，先控制面、后工作节点池（验证 1，把握中） |
| §10 Calico nftables 数据面的复核 | 维持 Calico；重新评估 Cilium | 维持 | 第 3 条成立，触发重新评估 Cilium（验证 1，把握低），见待定第 3 条；第 1、2 条无法判定，见待定第 4 条；决定 A-3：现在评估，标准见 §10 末尾；决定 A-4：Rocky 9、Debian 13 现在补跑，标准见 §10 第二段之后；补测（S1 第 1 节；决定 S-1）：重新评估落“G 不通过｜C 通过”，改选 Cilium（1.20，替代 kube-proxy），把握中，G 组的读法是看到结果之后定的读法（决定 S-1）；补测（S1 第 4 节）：Calico nftables 数据面上，第 1、2 条在 Rocky 9、Debian 13 上没有出现，把握中；所选 CNI（Cilium）在这两种系统上已定（补记（2026-12-06）；决定 S-5；补测 S1 第 5 节；预注册第 2、3 节 `13114f6`，方法冻结 `23fb51a`，结果 `9000bb3`、`ed9f65c`）：第 1、2 条没有出现，连通最长中断 Rocky 9 为 2 s、Debian 13 为 4 s，落 S-5 预注册第 3 节第一行，把握中（补测 S1 的作者看到结果之后定的档，负责人 2026-12-06 认可（决定 T-6）；补测 S1 第 5.7 节）；两种系统整轮重跑都是 0 次，没有被归“服务器”的，“有宿主侧证据可重跑”这条豁免没有用到（A-3 的 C 组与 Calico 各组没有这条豁免）；试运行里没有要并列写的失败或超过 5 s 的中断；Debian 13 上的 Cilium 对照 `dc` 第 1 条出现一次，照记，记为一次没有复现的已知问题，不写成已排除；Alma 9 仍在阶段一 F 线每周的装机 e2e 里判 |

- 总体设计的标准：§3.1 的 S1–S3（本文原建议 S2 改为记录项；按决定 H-3 不回溯验证 1，只用于以后重新评估复用时的新标准，§25 第 40 条）。验证 1 按总体设计的写法计入 S2（报告第 2.1、6.1 节）：S1 不成立，S2 成立，S3 不成立（这一判定只对 k0smotron v2.3.1 成立，而且与“清理成功才放回池”不能同时满足）。另记录项：k0smotron v2.3.1 依赖 cluster-api v1.13.6，与 v1.14.4 配合没有看到契约层面的不兼容，v1.15 没有试。
- 本文追加的判定标准：S4–S6（§3.1）；§8.2、§9.5、§12.4、§12.6、§10 各节写定的标准。验证 1 按总体设计的写法只把 S4–S6 作记录（报告第 6.2 节）：S4 在效果上成立（SSH 路径必须用 SSH；Job 路径的命令可配置，但不等引导完成、不清理，要改上游代码才能作正式路径）；S5 一部分可以靠配置（每个节点池用自己的池名），池里有空闲主机时认领哪台没有测，是否必须 fork 没有判定；S6 的 `cleanUpCommands` 删除时不区分原因（源码），外挂钩子可以按原因下发不同的操作（推断，没有做）。其余各节的结果见上表。
- **第 0 步**（§3.1）：C 线不超过 2 天，读 k0smotron v2.3.1 带 tag 的源码判定 S4；成立时取消 RemoteMachine 的矩阵运行。验证 1 已做（报告第 6.2 节），结论与运行一致。
- 本文追加的验证点（作为验证 1 的补记写进 11.1 第 1 项，不改“做什么”，§25 第 40 条，决定 H-3）：

| # | 问题 | 判定标准 | 成立时 | 不成立时 | 方法 | 验证后 |
|---|---|---|---|---|---|---|
| V1 | 引导数据 Secret 在引导完成后是否被上游清理（§5.7） | Machine 就绪 24 小时后 Secret 仍在，并且读 v1.14.x 的 Machine 与 CABPK 控制器源码，没有删除它的路径 | 仍在：§5.7 去掉“按未核实处理” | 被清理：§5.7 改写；§5.1 的授权窗口不变 | Docker provider | 没做（不在验证 1 本次范围，报告第 9 节列为待做） |
| V2 | 确定性补全在无默认路由的环境里能否让 kubeadm 完成首台控制面 init、工作节点 join 与控制面 join（§5.6） | 三种入口方式下三种角色都成功，节点 IP 与通告地址等于 N-02 选定的值 | §5.6 不变 | §5.6 的补全字段表增补，写进实现文档 | 虚拟机 | 没做（只在有默认路由的 NAT 网络上做，报告第 9 节列为待做） |
| V3 | KubeadmControlPlane 推进下一台之前是否等待自定义的 readinessGates（§11.3） | 让一台控制面的门禁 condition 保持为假，KubeadmControlPlane 不推进下一台 | 控制面的 pre-drain 钩子降为兜底 | 维持钩子为控制面的主机制 | Docker provider | 没做（同 V1） |
| V4 | `kubeadm reset` 之后所选 CNI 与 kube-proxy 在主机上留下的接口、规则与文件（§11.2） | 按清单清理后同机重入成功，主机上没有清单外的残留 | 清单写进 CNI 适配层 | 触发 §10 复核标准第 2 条 | 虚拟机 | 做了一部分（报告第 5.5、11.7、11.9 节）：“同机重入成功”在三种一级系统的 Calico iptables 数据面上（26 次重入）与 Ubuntu 的 nftables 数据面上成立；“主机上没有清单外的残留”只在 Ubuntu 的 nftables 一轮里逐项核对过，删除集群后 CRI 里留有已停止的 Pod 沙箱。第一段在 iptables 数据面上看到的残留见“验证后待评审的建议”第 4 条。补测（S1 第 1.5、4.5 节）：Calico nftables 数据面在 Rocky 9、Debian 13 上各 10 次加入都成功，空闲主机与删除集群后没有 kube-proxy 与 calico 的 nft 表，CRI 里仍留已停止的 Pod 沙箱；所选 CNI（Cilium）在 Ubuntu 24.04 上 18 次加入都成功，按原型的清理第 4 版清理后 Cilium 一节逐项为零，名字已写进 §11.2。补测（S1 第 5.6 节，补记 2026-12-06；决定 S-5）：Cilium 在 Rocky 9、Debian 13 上各 10 次加入都成功，空闲主机与删除集群后按清理第 4 版清理，Cilium 一节逐项为零，没有要按名字加进清单的；控制面 VIP 的残留由清理第 4 版删掉，删除后 CRI 里已停止的 Pod 沙箱 Rocky 9 为 2、1、0、0 个，Debian 13 为 0 |
| V5 | CoreDNS 的平台修改与 KubeadmControlPlane 的 CoreDNS 调谐怎样共存（§6.4） | 平台写入的转发与静态条目在一次调谐与一次升级之后保持 | 由 provider 直接写 | 改用跳过注解，由平台管理 CoreDNS（附录 A 第 8 条） | Docker provider | 没做（同 V1） |
| V6 | D-03 的 overlay 下层条件（§6.2） | 每个一级系统默认安装的文件系统上，containerd 能导入并运行系统镜像 | 通过的文件系统与选项写进 D-03 | 不通过的组合列为拒绝 | 虚拟机 | 没做（同 V1） |
| V7 | 时间同步服务“首次同步后拒绝大跳变”用哪个参数实现（§6.3） | 注入 120 s 的偏差，时钟不跳变、只渐调，主机 agent 告警 | 写进 `Remediate` 的时间同步项 | 主机 agent 自己监测跳变并告警，不改时间同步服务的这项配置 | 虚拟机 | 没做（同 V1） |
| V8 | Runtime Extension 的注册能否按命名空间限定适用范围（§12.5） | 读 v1.14.x 的文档与源码 | provider 只为开启原地更新的集群注册 | 维持“对未开启的集群一律回答不能” | 读源码 | 没做（同 V1） |
| V9 | 同机重置重入与 `kk upgrade cluster` 相比的中断时间与失败恢复差异（总体设计 11.1 第 1 项已列） | 只记录，不判定 | — | — | 虚拟机 | 做了，只记录（报告第 11.8 节）：端点中断，重入 8 段 / 58.5 s / 最长 20.0 s，`kk upgrade cluster` 第一次 15 段 / 69.7 s / 9.9 s、重跑 10 段 / 37.0 s / 9.1 s。kk 不动 Pod，重入重建每台上的 Pod。kk 第一次因 VIP 切换失败，重跑成功但漏升 CoreDNS；kk 默认不升级 etcd，且先换全部 kubelet。重入失败（F2）时节点池少一台约 12 分钟 |

- 已按上游文档与源码确认、不再列为验证点的：CABPK 输出的形状与路径（附录 A 第 16、17 条）；`controlPlaneEndpoint` 进入 apiserver 证书的备用名（第 18 条）；认证配置的自动重新加载与空配置（第 20、21 条）；kubelet 跳过固定的镜像（第 22 条）；Cluster API 随附的 CRD 与 `scale` 子资源（第 25、26 条，§21 的白名单依据它）。它们仍有对应的单元或 e2e 用例（§22）。
- 方法：只涉及 KubeadmControlPlane 行为的点（§12.4 的判定标准 1、3、§12.6、V1、V3、V5）先用 Cluster API 自带的 Docker provider 在 kind 上回答，用时以天计；涉及主机的点用本文 provider 的最小原型在一级系统的虚拟机上回答。
- 对工期的影响：第 0 步判定 S4 成立时，省下 RemoteMachine 的矩阵运行；§12.4 判定标准 2 里 1.37 → 1.38 一段移出验证 1（见带日期的复核）。两者都是为了让验证 1 留在两周之内。
- 验证结果（做法与覆盖面，报告第 3、4、9 节）：工作负载集群全部跑在 KVM 虚拟机上，用 k0smotron v2.3.1 的 RemoteMachine 加 Cluster API v1.14.4 的 CABPK、KubeadmControlPlane 做，没有用 Docker provider，也没有本文 provider 的原型；第二段的结论只涉及 Cluster API、kubeadm 与主机，不依赖 provider（报告第 7 节）。一级系统覆盖 Ubuntu 24.04、Rocky 9、Debian 13，Alma 9 没有覆盖；第二段的主体只在 Ubuntu 上做；只在一个有默认路由的 NAT 网络上做；每项只测一次，用时只作量级参考。§12.4 判定标准 2 的 1.37 → 1.38 按上一条推迟。
- 正文另有几处写“在验证 1 里核对 / 定”而不属于 V1–V9 的，报告没有覆盖，都没做：§6.4“节点之间”的具体参数与“宿主的 resolv.conf”的判定（验证 1 只在有外部 DNS 的 NAT 网络上做，报告第 9 节）；§10 Calico 的安装方式（验证 1 只用了清单式安装，报告第 3.2 节）。补测（S1 第 1.3 节）里 Calico 同样只用清单式安装；默认 CNI 改选 Cilium（看到结果之后定的读法，决定 S-1）之后，这一项随原建议不再适用（§10）。

### 原型与评估

| 项 | 章节 | 时点 | 判定标准 |
|---|---|---|---|
| etcd 恢复的编排，含跨 etcd 小版本的回滚 | §13.3、§12.6 | 阶段二 | §13.3 末尾 |
| provider 与主机 agent 在恢复围栏下的行为 | §17.5 | 阶段二（随 RFC 0002 §12 的 hub 灾备演练） | 围栏生效后 provider 只写 `Preflight` 与 `CollectDiagnostics`；按认领授予引导数据的 Role 与 RoleBinding 全部被删（决定 H-4），放行前主机读不到 Secret；恢复前作出的决定不被执行；主机 agent 在纪元变化后只执行这两种只读操作，直到本主机放行；放行后新纪元的操作能正常执行 |
| hub 是否由 Cluster API 管理 | §17.6 | 阶段一结束前 | §17.6 的 H1–H4 |
| 集群模板是否用 ClusterClass | §18 | 阶段二开始前 | §18 末尾 |
| 默认备份目标在 zot 上的表现 | §13.1 | 验证 10 与阶段二（验证 10 没有覆盖这几项，留给阶段二，见 §13.1） | hub 一侧只新建、不覆盖；删除旧快照后空间回收；同步到其他 hub 节点 |
| 系统扩展在 hub 侧的权限例外清单 | §17.7 | 阶段一（引导流程实现时），定稿于阶段二接管之前 | 按 RFC 0003 §7.8 第 6 点，把 `cluster-lifecycle` 的上游清单与本 provider 放在按申明编译的安装身份、默认拒绝出站与 `restricted` 下试跑装机、扩缩、升级、删除；凡被拒绝的权限逐项记下，要么改实现，要么列进 §17.7 的例外表，表外不留未申明的权限 |
| 单控制面就地升级的候选 A′ 能否转正（决定 A-2） | §12.4 | 阶段二；重跑的三个次版本按 §12.4 转正条件 ② 取（看到结果之后定的读法，决定 T-1，2026-12-06；原写“1.37 → 1.38 在 Cluster API 正式支持 1.38 之后”） | §12.4 的五条判定标准与“A′ 的转正条件”① ② |
| 节点本地代理（P2）的重测（决定 S-3） | §9.5 | 阶段二 | 另写预注册，先写定标准再测；前提是本机代理在后端失效时断开已建立的会话（看到结果之后改的方案，决定 S-3）。重测之前维持“不提供” |

### 带日期的复核

| 项 | 时点 | 内容 |
|---|---|---|
| Cluster API v1.15 正式版 | 计划 2026-12-08 之后 | 原地更新 hook 的 `affectsAvailability` 与 `allowedOperations` 的语义（§12.5） |
| Kubernetes 1.38 | Cluster API 正式支持 1.38 之后（1.38 计划 2026-12-16 发布，总体设计 7.1） | 核对 Cluster API 与所选 CNI 稳定版的测试范围是否含 1.38。A′ 还没有转正时，§12.4 候选 A′ 的重跑按转正条件 ② 取次版本（看到结果之后定的读法，决定 T-1（2026-12-06））：1.38 进入所选 CNI 的测试范围、成为自建默认版本之后，重跑的两跳才以 1.38 为终点；在那之前不在 1.38 上重跑。1.37 → 1.38 不再是转正条件，1.38 发布本身也不再是 A′ 重跑的时点。Cilium 的开发分支现在测 1.34–1.37，不含 1.38（附录 A 第 29 条；发布分支建立之前可能变）。原写“补跑 §12.4 候选 A′ 的 1.37 → 1.38（用转正条件 ① 的实现，在产品基线上），作为阶段二把 A′ 转为正式路径的条件 ②（决定 A-2；验证 1：A 原样不成立）”，补测 S1 与决定 S-1 之后不再适用；2026-12-06 之前这一格另写“这次重跑的产品基线与 1.37 → 1.38 在所选 CNI 上怎样写，没有写定，交负责人” |
| 所选 CNI 的下一个次版本（Cilium 1.21） | 发布之后（Cilium 约每六个月一个次版本，1.20.0 于 2026-07-29 发布，附录 A 第 29 条；推断在 2027 年初） | A′ 还没有转正的，按 §12.4 转正条件 ② 核对重跑的三个次版本，已登记未跑的改登记（N 取登记时按总体设计 7.1 的值，7.1 的正式取值在冻结日重算，决定 G-2）；已转正的不因此重跑（看到结果之后定的读法，决定 T-1（2026-12-06）） |

---

## 24. 留给评审的问题

2026-12-06 按负责人授权由编排者代评审，各条的答复注在条末（决定 H-2；[评审记录](../validations/review-2026-12-06.md)）。本节 16 条中，第 1、13、14 条在此之前已有答复，照留。

1. 自研的预期与第 0 步（§3.1）：是否同意 C 线在第 0 步之后、矩阵运行之前，就按 §4 搭脚手架？本文建议可以，复用的结论只影响 §4.2、§4.5、§5.6。（验证 1：已按 S1–S3 定为自研，第 0 步与矩阵运行都已做，见 §23。）
2. `Host`、`HostPool` 这两个名字在共享的 `infrastructure.cluster.x-k8s.io` 组里比较通用，日后与其他 provider 的 CRD 撞名的可能性不能排除。是否改用带前缀的名字（例如 `ExistingHost`）？本文暂按总体设计第 6 节的暂名。**已定（决定 H-2）**：不改名，`Host`、`HostPool` 与 §4.1 的其余八种资源名定为正式名，短名与字段随实现写定。撞名的后果是装不上而不是混用：同名 CRD 已存在时 hub 上拒绝安装（RFC 0003 §7.3），阶段一由 `matrctl` 安装时按同一检查，不强制覆盖。改名要改四份 RFC、总体设计第 6 节、附录 B 与脚手架，保证不因此变强。
3. 默认 CNI 取 Calico（§10），随之自建集群的默认 Kubernetes 版本按 7.1 的规则变为 1.37，与可选版本重合，可新建的次版本只有一个，1.36 降为只作升级起点的一档。是否接受？若更看重 eBPF 与可观测性而取 Cilium，要接受默认版本落后一个次版本。（验证 1：§10 复核标准第 3 条在 Ubuntu 的 nftables 数据面上成立，按 §10 触发重新评估 Cilium，把握低，见 §23。决定 A-3：现在评估，标准见 §10 末尾。）（补测后：重新评估落 §10 末尾结论表第二行“G 不通过｜C 通过”，默认 CNI 改选 Cilium（1.20，替代 kube-proxy），把握中（补测 S1 第 1 节；看到结果之后定的读法，决定 S-1）。本条前半句的问题（取 Calico、默认 1.37、1.36 降为升级起点一档）不再适用；自建集群的默认版本按 7.1 落到 1.36（2027-06-28 结束支持，早于 1.0），即“默认版本落后一个次版本”这一代价是按补测前写定的映射付出的，不是因为更看重 eBPF 与可观测性：目标客户是否要求 Cilium 或 eBPF 可观测能力仍是“暂不清楚”。所选 CNI 在 Rocky 9、Debian 13 上按决定 S-5 补跑，两种系统都没有出现（补记（2026-12-06），§10“S-5 补跑的结果”）。映射与决定没有写到、仍留给评审的三点：可选一档（1.37）与跨次版本的升级路径在 Cilium 1.20.4（不测 1.37）上怎样做；“上一个次版本”一档是否保留；Calico 是否留在 1.0 的集群模板里（§10 结论之后）。见 §10“对版本基线的影响”、§22.2、§23。第三点已定（决定 T-4（2026-12-06））：1.0 的集群模板只带 Cilium，Calico 不进，见 §10 结论之后一段；仍留给评审的是前两点，在 Cilium 上回答，不靠另加 Calico 模板。）**已定（决定 H-2）**：前两点在 Cilium 上这样答。自建集群只用所选 CNI 稳定版测试范围内的次版本，不设可选一档，新建只用默认（现在 1.36）；跨次版本升级的起点、目标与升级过程中的组合也在这个范围内，所选 CNI 换次版本时先升 CNI，§22.2 的“升级”路径现在是 1.35 → 1.36；`matrctl` 引导的 hub 同样以这个范围为界。“上一个次版本”一档保留，是默认的前一个次版本，须在所选 CNI 的测试范围内（现在 1.35），用于已有集群的扩缩、修复、回滚与升级起点，首发时只作 e2e 的起点，不开放新建生产集群（与决定 T-1 一致）。做法与理由见 §10“对版本基线的影响”，总体设计 7.1 写入修订 7。
4. 版本只经 `UpgradePlan` 改变（§12.1、§12.2 规则 6），批准只接受浏览器会话加重新认证。用 GitOps 管理集群的团队要求用令牌批准，是否提供一个默认关闭、由平台管理员按集群打开的开关？打开后该集群不再满足 RFC 0001 §12.3 的放宽条件，mcp 通道在该集群上创建计划退回“仅经审批”。**已定（决定 H-2）**：1.0 不提供这个开关，批准只接受浏览器会话加重新认证。令牌长期放在 CI 里（个人访问令牌上限 1 年，RFC 0001 §17 第 7 条），失窃即能批准不可逆的升级；用 GitOps 的团队照样经 YAML 提交 `UpgradePlan`，只有批准在控制台（§12.1）。1.0 之后有客户要求时另起修订；§12.2 末段已随之改。
5. hub 作为时间源默认不开启（§6.3）。离线机房普遍没有 NTP，是否改为首装时默认开启、可关闭？**已定（决定 H-2）**：维持默认不开启，`matrctl` 首装时可选开启（§17.2 第 9 步）。默认开启等于默认改主机的时间配置，与总体设计 4.5“预检默认只报告，不改主机”相悖，hub 主机时钟出错时全体一起错（§6.3）；没有时间源的站点首装时打开即可，不打开时偏差超限照 T-01、T-02 处理。
6. hub 的 kubeadm 证书默认自动续期（§15.2）。是否有客户会要求变更窗口内人工执行？本文的默认是自动，可关闭。**已定（决定 H-2）**：维持默认自动续期，可以关闭。要在变更窗口内人工执行的客户关掉定时器，改为告警后在窗口内手动续期，剩余不足 45 天的 hub 侧告警给出窗口（§15.2）；默认取自动，是因为没有值守的离线站点上靠人执行等于没有保护（总体设计 4.6）。
7. 集群管理员在 `matr-capi-<集群名>` 里能改什么（§4.1、§4.5、§21）？命名空间布局与能写哪些对象由本文定，角色的编译与组裁剪归 RFC 0001。本文把内置“集群管理员”角色在 hub 一侧的内容写成下面的 RoleTemplate 规则，交 RFC 0001 并入内置角色；把集群级角色编译进 `matr-capi-<集群名>` 的 RoleBinding、让网关对这个命名空间按该集群裁剪组，RFC 0001 §10.3、§10.4 已按此写，规则内容按本条的结论改：
   - get、list、watch：`cluster.x-k8s.io` 的 `clusters`、`machines`、`machinesets`、`machinedeployments`、`machinehealthchecks`、`machinedrainrules`；`controlplane.cluster.x-k8s.io` 的 `kubeadmcontrolplanes`；`bootstrap.cluster.x-k8s.io` 的 `kubeadmconfigs`、`kubeadmconfigtemplates`；`infrastructure.cluster.x-k8s.io` 的 `hostclusters`、`hostmachines`、`hostmachinetemplates`、`hostremediations`、`hostremediationtemplates`；`ops.matrspace.com` 的 `upgradeplans`、`nodemaintenances`、`etcdbackuppolicies`。
   - update、patch：`machinedeployments/scale`、`kubeadmcontrolplanes/scale`（只改副本数）。
   - patch：`hostclusters`（准入只放行 `nodePools[]` 的排空告警时限与门禁项）。
   - create、update、patch、delete：`upgradeplans`（准入只放行 `spec.approval` 与 `spec.paused` 的修改，只能删未批准的）。
   - create、delete：`nodemaintenances`。
   - 没有的：该命名空间的 Secret；集群级的 `hosts`、`hostpools`、`hostactions`；`etcdrestores`；版本字段（§12.2 规则 6）、模板与模板引用（§4.5）、`HostCluster` 的端点、入口方式、时间、DNS 与节点配置；KubeadmConfigSpec（改它等于在主机上取得 root，只给平台管理员）。
   是否接受这份内容？**已定（决定 H-2）**：接受上列内容，RFC 0001 §10.3、§10.4 按它编译，字段级限制由本文的准入实施（§4.5、§12.2、§21）。集群管理员的写只到副本数、排空告警与门禁、计划的批准与暂停、排空请求，都按字段限定；能在主机上取得 root 或改变平台授权的，都只给平台管理员。
8. 本文对 RFC 0001 §6.10 重新认证清单的增补：创建 `HostAction`（全部动作，§4.3）；写 `HostRemediation.spec.decision`（§14.2）；写 `EtcdRestore` 的包封结果与批准（§13.3）；平台管理员直接改版本字段的那一次请求（§12.2 规则 6）；把池的 `reuseAcrossClusters` 改为 `Direct`、打开 `allowCustomCommands`（§4.4）；写 `Host.spec.roles.controlPlane`（§5.3）；写 Machine 的放行注解 `lifecycle.matrspace.com/replace-approved`（§12.5；按这个注解有没有变化来判断，不再写“在禁止回落的节点池上”，因为准入策略看不到 `HostCluster` 里节点池的 `forbidReplace`）。RFC 0001 §6.10 的清单已按它的格式全部并入，条目以它定稿后的格式为准，这里只保留提议与理由（各条的理由见括号里的章节）；按 RFC 0001 的逐次认证执行，不按会话计窗口。`ops.matrspace.com` 的四个 CRD 由内核安装（§21），按内核 CRD 声明风险等级；`infrastructure.cluster.x-k8s.io` 等组的 CRD 属于系统扩展，按 RFC 0003 §7.2 不读包里的申明，由内核版本清单逐个声明风险等级（RFC 0001 §6.10 的“新增 CRD 不漏进清单”）。是否接受？**已定（决定 H-2）**：接受七项增补与两种 CRD 的风险等级声明方式，RFC 0001 §6.10 已按它的格式并入，条目以那里为准。七项都符合那里按效果定义的入清单标准。
9. `allowCustomCommands`（§5.6）是否根本不提供？提供它方便迁移已有的 CAPI 模板，打开时要 hub 与主机两处同时放行；打开后“类型化”只剩主机一侧的禁止前缀与审计。**已定（决定 H-2）**：提供，默认关闭，要 hub（命名空间的 `custom-bootstrap` 标签）与主机（池的 `allowCustomCommands`）两处同时放行，两处都只有平台管理员能开，池一侧要重新认证（RFC 0001 §6.10）。不提供会挡住带前后命令的已有模板迁移；默认关闭时类型化的保证不变，打开后禁止前缀与逐条审计照旧（§5.6）。
10. 跨集群复用默认 `Reenroll`（§4.4）：同一团队的几个集群共用一个池时，这会让主机在集群之间流转都要重新入网（文档要求重装系统）。是否接受这个默认，由平台管理员按池改为 `Direct`？**已定（决定 H-2）**：接受默认 `Reenroll`，平台管理员可以按池改为 `Direct`，改的那次要重新认证（RFC 0001 §6.10）。集群管理员能在节点上取得 root，白名单清理清不掉植入物，跨集群复用必须经过平台管理员的显式动作（§4.4）。
11. `HostRemediation` 的决定经 mcp 通道“仅经审批”（§14.2、§21）：RFC 0001 §12.3 对 provider 各组的“修改”是“否”，且“否”是内核不变量。本文请求开一处例外，理由是修复决定只是有界的单字段写。RFC 0001 §12.3 已写入这处例外（只接受改 `spec.decision` 的补丁，`mcp` 身份不持有修改动词），是否接受与 RFC 0001 §17 第 19 条一并评审。不接受时改为“否”，只允许人在控制台写。**已定（决定 H-2）**：接受这处例外，按 RFC 0001 §12.3 的现行写法：网关只收改 `spec.decision` 的补丁，经审批后由批准人在 `console` 通道写入并重新认证，`mcp` 身份不持有修改动词。与 RFC 0001 §17 第 19 条的答复相同；§14.2 与 §21 表中这一行已随之改。
12. 每台主机同一时刻只有一个操作（RFC 0002 §11.5，§5.5）。C 线是否需要并行，例如长时间的 `StageArtifacts` 期间做 `Preflight`？本文按不并行写；需要时与 B 线一起改契约，不两边各写一套。**已定（决定 H-2）**：不并行。升级时 `Preflight` 在 `Planning` 阶段跑（U-04），`StageArtifacts` 在批准之后（§12.1）；装机时 `Preflight` 在认领前，现有流程不需要并行。日后要并行，与 B 线一起改 RFC 0002 §11.5 的契约，先写决定再改。
13. Cluster API 的 runtime 组（`runtime.cluster.x-k8s.io`，`ExtensionConfig` 所在的组）归系统扩展 `cluster-lifecycle`（§17.7）。RFC 0003 已回应（RFC 0003 §19 第二张表第 29 条）：RFC 0003 §7.2 把对这个组的写列为任何扩展都不能申明的一项，只给系统扩展，由内核版本清单列出（§12.5）。
14. 主机的放行（归 RFC 0002，§5.5、§17.5）：放行的唯一来源与它怎样送到主机 agent，RFC 0002 §11.5、§12.6 已写在一处：被认领的主机随所在集群在 `Recovery.spec.clusters[]` 里的生命周期放行；没被任何集群认领的主机由平台管理员在 `Recovery.spec.hostPools[]` 里按主机池放行（本文原先提议的是在差异报告里另列一节、一次放行全部这类主机）；两种情况都经 `/host/v1/info` 给出本主机的放行状态，主机 agent 据此重置基线。本文按 RFC 0002 执行。
15. `matr-capi-<集群名>` 由谁、按什么触发创建（§4.1、§4.6）：hub 的核心资源不经 `/apis` 暴露（RFC 0001 §4.1），控制台与用 YAML 的用户都建不了命名空间，而第 1 步要先有它。候选：由平台的集群控制器在集群创建向导或 `matrctl` 提交创建请求时创建；或由平台管理员用 hub 的管理员 kubeconfig 创建。本文没有定，交评审。**已定（决定 H-2）**：取第二个候选：由平台管理员在建集群之前用本地 `matrctl` 与 hub 的管理员 kubeconfig 创建，不经网关；删除照旧由平台的集群控制器做（§4.6）。建自建集群本来只有平台管理员能做（§21），这里沿用裁定 U0001-6 的做法，hub 核心对象经本地 `matrctl` 写（RFC 0001 §14 表后第 2 条），不新开 API，也不给网关与 `console` 身份加创建命名空间的权限；`matrctl` 创建前先查同名的平台 Cluster 与残留物，控制台向导在命名空间不存在时给出这条命令。代价是向导建集群前多一步命令，这一步不进网关审计，hub apiserver 审计里记的是管理员 kubeconfig 的身份；改了 §4.1、§4.6。
16. 集群生命周期系统扩展的 Secret 读例外（§17.7 例外第 1 项）怎样记。这是跨 RFC 的工作裁定（附录 E 的 U0003-9，并入了 U0004-7），本文按它改写：这项残余风险由 RFC 0003 §7.7 的“做不到的”写明，扩展的任一身份失守即能读 hub 上全部 Secret（含 `matr-keys`、`matr-pki`、`matr-identity`），等同 hub 失守；本文另建议总体设计 4.2 攻击路径表“Cluster API 凭据”一行补写（§25 第 45 条）。备选：只在本文 §17.7 记为残余风险，不进扩展契约与总体设计。同一裁定还为 RFC 0003 定了两条扩展命名限制：保留扩展名 `install`、`callback`；扩展名不得以 `-cluster` 结尾，因为 hub 作为成员集群侧目标时，扩展 `x` 的命名空间是 `matr-ext-x-cluster`，与名为 `x-cluster` 的扩展在 hub 侧的命名空间相同。备选是不加这两条限制，改与之撞名的专用命名空间的名字；这些名字已在四份 RFC 里多处引用，裁定因此不取。`cluster-lifecycle` 在两种做法下都不受影响（§17.7）。是否接受？**已定（决定 H-2）**：接受裁定 U0003-9，与 RFC 索引对这条工作裁定的确认一致。残余风险由 RFC 0003 §7.7 的“做不到的”写明，总体设计 4.2 攻击路径表“Cluster API 凭据”一行已补写（修订 7，§25 第 45 条）；两条命名限制照 RFC 0003 §3.8 执行，保留扩展名以那里的名单为准。两个备选都不取：只在 §17.7 记录，会让扩展契约与总体设计漏记一条等同 hub 失守的路径；改专用命名空间的名字，牵动四份 RFC 里多处已引用的名字。

---

## 25. 对总体设计的修改建议

2026-12-06 逐条定了，状态注在各条（决定 H-3）；采纳的已写入总体设计修订 7。

本文没有改动总体设计。下面是写作中发现的矛盾、歧义与缺口，分两组。

**怎样定性**。条目内容出自本文【建议】【待验证 1】（回填后为【已验证 1】或【验证 1 后待定】）【待原型】【待评估】小节的，一律是设计取舍；只有上游事实的补充或更正、总体设计内部的不一致与措辞澄清，而且不改变任何做法的，才是纠错或澄清。同一处既有事实又有取舍的，拆成两条。“纠错或澄清”可以直接写入；“设计取舍”由本 RFC 评审决定，状态见各条。

**纠错或澄清**

1. **4.2 攻击路径表“主机 agent 任务”一行**：损失上限写的是“主机 agent 接受的操作范围”。hub 失守时攻击者可以用 `<集群名>-kubeconfig` 起特权 Pod 取得主机 root，这一行的实际上限与“Cluster API 凭据”一行相同。建议改为“整个集群；类型化的任务只挡住任意命令这一条额外通道”（§5.9）。状态：已写入总体设计修订 2。
2. **4.2 直连模式**：补两条事实：apiserver 在认证配置文件被修改后自动重新加载认证器；认证配置允许零个认证器（附录 A 第 20、21 条）。状态：已写入总体设计修订 2。
3. **4.5 单控制面一条与汇总表**：补事实“v1.14.4 的 Machine 准入不把 `spec.version` 当作不可变”（附录 A 第 9 条）；结论已验证 1：成员集群单控制面就地升级不与 hub 同等支持，另有工作节点的单控制面维持“升级需备用主机”，控制面兼工作节点的单节点没有受支持的升级路径，这一形态验证 1 没有测（§12.4、§23）。状态：已写入总体设计修订 2。
4. **4.5“控制面端点与高可用”**：补事实“kubeadm 的 `ControlPlaneKubeletLocalMode` 1.35 GA、1.36 移除门控，新加入的控制面节点上 kubelet 连接本机的 apiserver”（附录 A 第 5 条）。状态：已写入总体设计修订 2。
5. **4.5 不变量第 5 条**“每个节点池有排空超时与超时策略，默认停下并告警，不强制驱逐”。Cluster API 的 `nodeDrainTimeoutSeconds` 到期后会跳过排空继续删除（附录 A 第 6 条），与“停下”相反。建议写明：Cluster API 的排空超时保持为 0（不限时），“排空超时”是平台的告警时限（§11.1 第 4 步）。状态：已写入总体设计修订 2。
6. **4.5“节点故障处置”**：表中“先由主机 agent 做不破坏状态的修复”与表后“自动修复默认关闭”放在一起，容易读成重启也要人确认。建议写明：不破坏状态的重启默认自动进行；“自动修复”指不经人确认的破坏性处置（§14.2）。不可达时的自动路径是另一回事，见第 27 条。状态：已写入总体设计修订 2。
7. **4.5“节点故障处置”**：补事实“MachineHealthCheck 的 `nodeStartupTimeoutSeconds` 上游默认 10 分钟”（附录 A 第 4 条）。状态：已写入总体设计修订 2。
8. **4.5“节点故障处置”控制面一条**：补事实：设置外部修复（`remediation.templateRef`）后，MachineHealthCheck 不再置 `OwnerRemediated`，KubeadmControlPlane 的修复逻辑及其前置规则都不运行（附录 A 第 23 条）。状态：已写入总体设计修订 2。
9. **4.10 系统镜像的落盘导入**：补事实：containerd 把带 `io.cri-containerd.pinned=pinned` 标签的镜像报告为固定，kubelet 的镜像回收跳过固定的镜像（附录 A 第 22 条）。状态：已写入总体设计修订 2。

**设计取舍**

10. **3.3 的连接表**：hub 作为可选时间源时，新增一条“时间同步：成员主机 → hub 控制面主机的时间服务端口，可选”；“备份外送”一行注明：成员集群快照默认经“主机任务”连接，按 RFC 0002 为 etcd 快照增加的一类上传交给 hub，由 hub 写入内置仓库的独立路径，控制面主机不持有仓库写凭据（§6.3、§13.1）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
11. **4.3 租户层级表“集群”一行与 4.6**：“自建集群的 Cluster API 对象与 Secret 另放独立命名空间”补上名字 `matr-capi-<集群名>`，每个只放一个与集群同名的 Cluster API Cluster；另补主机任务、主机身份与心跳 Lease 的命名空间 `matr-hosts`，以及 SSH 引导凭据的命名空间 `matr-host-bootstrap`；写明扩展不可申明这三个命名空间，系统扩展的例外由内核版本清单列出（§4.1、§21）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
12. **4.4“集群清单”**：“两者的删除先后与连带清理”改为指向 §4.6：入口只有删除 Cluster API 的 Cluster，直接删除自建集群的平台 Cluster 被拒绝；同名的平台 Cluster 已经存在、或同名的残留物未清完时，平台的集群控制器拒绝注册新的 Cluster API Cluster，provider 不为它装机，不做接管（这一条要看别的对象，不由原生准入执行）；不提供“解除生命周期管理、转为纳管”。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
13. **4.4“集群清单”与 4.9 A**：自建集群的 Kubernetes 版本只经 `UpgradePlan` 改变，直接改版本字段被拒绝，只有平台管理员带重新认证的单次请求例外（§12.1、§12.2 规则 6）。影响：4.4 说 Cluster API 的 Cluster 由用户经 YAML 创建、是生命周期的声明入口；采纳后，用 YAML 或 GitOps 的用户不能靠改版本字段声明升级，要提交 `UpgradePlan`，批准仍在控制台。理由不是 4.9 A（它针对 MCP 路径），而是直接改版本会绕过升级预检、升级前快照与门禁。与 §24 第 4 条的令牌批准开关一起讨论。状态：已采纳，已写入总体设计修订 7（决定 H-3）；批准方式按 §24 第 4 条的答复。
14. **4.5“已有主机 provider”的“provider 自身与引导方式无关”与 13.1 第 19 项**：本文把 kubeadm 的专有处理（段落规则、确定性补全、对应的 hub 准入）放进主机 agent 的引导适配器，provider 的控制器与 `Bootstrap` 操作不认识引导格式（§5.6）；`HostPool.spec.allowedClusters` 对 Cluster API Cluster 上保留前缀的标签求值，这些标签由平台集群控制器从平台 Cluster 同步，provider 不读平台 Cluster（§4.1、§4.4）。建议在 4.5 写明这一分层，作为 provider 日后单独放到中立组织的前提。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
15. **4.5“主机身份与入网”表“可执行的操作”一行**写“引导阶段只执行绑定到本主机 Machine 的那份引导数据”。建议补：主机 agent 按解析契约只接受 CABPK 生成的 `write_files` 与一条固定形式的 `runcmd`，不执行 `runcmd`，自己调用 kubeadm；`ignition`、`users`、`ntp`、`diskSetup`、`mounts`、前后命令与用户文件默认拒绝；写到静态 Pod 目录与平台配置目录的文件一律拒绝（§5.6）。状态：已采纳，已写入总体设计修订 7（决定 H-3）；`ignition`、`users`、`ntp`、`diskSetup`、`mounts` 一律拒绝，前后命令、`bootCommands` 与用户文件要 hub 与主机两处同时放行（§24 第 9 条）。
16. **4.5“主机身份与入网”表“控制面资格”一行**“主机自报的信息只进 status”：本文把入网时的身份指纹写进 `Host` 的 spec（由 provider 写一次，只用于变化检测），并把控制面资格绑定到管理员核对过的指纹摘要（§5.2、§5.3）。建议在这一行注明这一例外的边界：指纹本身不授予能力，资格仍只由管理员设置。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
17. **4.5“主机身份与入网”表“SSH 引导”一行**：补“不默认信任首次连接；主机密钥指纹必填，或经管理员核对后写入”；补“SSH 凭据放在单独的命名空间，只有平台管理员能写，只有 provider 的 SSH 引导组件能读，网关没有权限”；“入网成功后默认自动撤销”补上含义：平台入网专用的公钥连同主机上的 `authorized_keys` 条目一起撤销，密码与非专用的密钥只能删除 hub 上的副本，并要求人工轮换（§5.4）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
18. **4.5“已有主机 provider”的主机池与认领、不变量第 3 条**：补“主机从集群 A 释放后被集群 B 认领，默认先重新入网；主机池可以由平台管理员显式声明为同一信任域而直接复用；有控制面资格的主机跨集群一律撤销资格、重新授予”；回收对声明为整块设备与卷组的数据做块级清除（§4.4、§11.2）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
19. **4.5“主机预检”的网络一行与 10.2**：装机矩阵“无默认路由”意味着 kubeadm 不能自动选出节点地址。建议在 4.5 写明：节点 IP 与控制面的通告地址由平台显式设置（§5.6、§6.2 N-01、N-02）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
20. **4.5“运行时基线”与 7.5**：kube-proxy 一行改为“nftables 模式，配 Calico 的 nftables 数据面”；7.5 补一行 CNI 基线（Calico 3.33.x），注明捆绑的流量网关组件关闭；离线软件源与预检的宿主依赖加 nft ≥ 1.0.1（§6.2 S-01）。（决定 A-3：现在评估，标准见 §10 末尾。补测 S1 之后（看到结果之后定的读法，决定 S-1），本条按 Calico 写的三项不再适用：kube-proxy 一条改为“不装 kube-proxy，由 Cilium 替代”；7.5 的 CNI 基线一行是 Cilium 1.20（替代 kube-proxy），不是 Calico 3.33.x；“nft ≥ 1.0.1”只对 Calico nftables 数据面成立，不加，Cilium 对宿主二进制的要求待核对（§6.2 S-01、§8.1、§10）。前两项已写入总体设计修订 5。决定 T-2（2026-12-06）：宿主依赖按各组件的官方要求合成，Cilium 1.20.4 不要求宿主上的用户态工具，nft 不加，原列的 conntrack、socat 也不再列为必需项；7.1 的内核下限随之由 5.13 改为各组件下限的最高者，现在是所选 CNI 的 5.10（§6.2 K-02、S-01，§10）。已写入总体设计修订 6（4.5、7.1、7.4、7.5 与第 14 节第 4 项）。）
21. **4.5“控制面端点与高可用”与 11.1 第 1 项**：端点的取值范围 3.3 与 4.5 已经定下，SAN 已由 kubeadm 源码确认（附录 A 第 18 条）。建议从 11.1 第 1 项“要回答的问题”中删去“控制面端点如何取值”，三种入口的端到端行为改为装机矩阵的断言（§9.1、§22.2）；节点本地代理的适用范围限定为工作节点（§9.5；决定 A-1：现在补测再定）。（补测 S1 第 3 节与决定 S-3 之后，后半句“节点本地代理的适用范围限定为工作节点”删去：节点本地代理不提供，总体设计 4.5“控制面端点与高可用”的“目标形态”一句改为“不提供节点本地代理”，节点侧不改指本地代理，工作节点经控制面端点访问 apiserver；已写入总体设计修订 5。前半句不受影响。）状态：前半句部分采纳，已写入总体设计修订 7（决定 H-3）：端点的取值由 §9.1 回答，三种入口的端到端行为作为装机矩阵的断言，写进 4.5；不采纳的部分：不从 11.1 第 1 项“要回答的问题”中删去这一问，它是验证 1 事先写定的文本，验证已回答（维持 VIP 或域名）。
22. **4.5“原地更新的边界”**：“禁止回落”改为“提供：升级计划阶段判定能否原地完成，不能时阻断；准入拒绝这类节点池上其他会触发 rollout 的改动；pre-drain 钩子只作兜底；不依赖 Alpha 的 hook 字段，v1.15 正式版后复核 `allowedOperations`，语义相符时另行声明”（§12.5）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
23. **4.5 单控制面一条**：写明“不变量第 1 条（同机、同名）不适用于单控制面的备用主机路径：控制面换到另一台主机，节点名随之改变”（§12.4 候选 C）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
24. **4.5 不变量第 2 条**：建议写明节点池共有的污点用 kubeadm 的 `nodeRegistration.taints` 设置，不依赖 Machine 的 `spec.taints`（其同步属 Alpha，默认关闭）；工作节点池的污点要新建引导模板并改引用才落到节点上；手工打在 Node 上的标签与污点重入后不保留，升级预检列出（§11.4）。状态：已采纳，已写入总体设计修订 7（决定 H-3），一并写明注解只承诺 `node.cluster.x-k8s.io` 域（§11.4）。
25. **4.5“回滚”**：补“回滚与 etcd 恢复共用一套编排，与它一起在阶段二做原型；etcd 已跨小版本时，恢复按快照记录的 etcd 版本启动，做不到时只承诺恢复数据”（§12.6、§13.3）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
26. **4.5“etcd 备份与恢复”表**：“以 hub 为目标时……落在哪块盘”改为“经主机任务连接上传（上传类别由‘agent、隧道与下发’RFC 定），由 hub 写入内置仓库的独立路径，落在仓库的数据盘；首装时为仓库与备份指定一块与 etcd 分开的数据盘”；“保留策略与加密密钥归属”改为“每份快照一个数据密钥，用成员集群的备份公钥包封；hub 备份集与成员集群各用一对密钥，私钥离线保存；恢复时由管理员在本地把数据密钥重新包封给目标主机，私钥不进 hub”，保留策略按 §13.2；“恢复”一行补工作假设 R1（§13.1–§13.3）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
27. **4.5“节点故障处置”**：(a) MachineHealthCheck 的 `nodeStartupTimeoutSeconds` 平台显式设为 60 分钟（§14.1）；(b) 表中“主机 agent 不可达”一行在池开启自动修复时有一个例外：不可达超过 30 分钟（初值）后自动移除 Machine 并用空闲主机补位，主机进入“待决定”，不置报废，报废仍只能由人确认（§14.2）；(c) 外部修复下控制面修复的前置检查由 provider 自己执行（§14.2）。状态：已采纳，已写入总体设计修订 7（决定 H-3）；(b) 只对工作节点，控制面的破坏性处置一律要人确认（§14.2）。
28. **4.6“引导”与第 8 节决策 6**：“三节点 hub 逐台执行（方式待定）”改为“按 kubeadm 的标准高可用升级流程就地进行（`upgrade apply` 与逐台 `upgrade node`），不做重置重入”（§17.4）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
29. **4.6 证书与密钥清单“各集群的 kubeadm 证书”一行**：hub 一侧“是定时自动执行还是告警后由管理员执行待定”改为“由 `matrctl` 安装的定时器自动执行，hub 侧告警兜底”（§15.2）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
30. **4.6“引导”**：补“换节点在旧节点健康时先加后减”（§17.3）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
31. **4.6“hub 上保存的凭据”**：补两行：节点拉取镜像的只读凭据（按集群）；kube-vip BGP 的对等口令。“引导期主机 SSH 凭据”一行补：放在命名空间 `matr-host-bootstrap`，只有平台管理员能写，只有 provider 的 SSH 引导组件能读、能删，网关没有权限；入网后删除的 Secret 仍留在 hub 的 etcd 快照与备份集里，直到滚出保留期（§4.1、§5.4）。“每台 Machine 的引导数据 Secret”一行补：provider 不修改它，只控制谁能读到，按认领单独授权、至多 1 小时（§5.1、§5.7）。“快照的加密密钥与快照分开存放”补成“备份私钥离线保存，hub 上只有公钥与包封后的数据密钥”（§13.2）。这一条也是静态加密限期决定的输入。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
32. **4.6 灾备 (b)**：补 provider 一侧的四道防线：围栏的暂停（围栏同时删除按认领授予引导数据的授权）；hub 纪元变化后、主机被放行之前，provider 只写只读的预检与诊断采集，网关拒绝主机读 Secret；恢复前作出的人工决定随纪元作废；主机 agent 按状态文件里的纪元、任务对象 UID 与绑定拒绝过期的操作，放行前只执行只读操作，放行后按新纪元重置序号基线（§5.5、§17.5）。纪元取自单例 `HubEpoch`。provider 一侧需要审计重放的吊销类操作（撤销控制面资格、隔离主机、收窄主机池授权等）并入“agent、隧道与下发”RFC 的重放清单（§17.5）。与 RFC 0002 §12 合并写。状态：已采纳，已写入总体设计修订 7（决定 H-3），与 RFC 0002 §19 第 8 条合并写入 4.6 灾备。
33. **4.6 灾备“快照之后新建的自建集群”一条与 (d)**：本文建议 1.0 不承诺为它重建 Cluster API 对象，作为阶段二之后的研究项（§20），与 RFC 0002 §12.5 的工作假设“1.0 内只提供候选一”一致；与 RFC 0002 §19 第 32 条是同一处，合并评审。状态：已采纳，已写入总体设计修订 7（决定 H-3），与 RFC 0002 §19 第 32 条结论一致（§20）。
34. **4.9 A 写操作护栏第 4 层**列了“排空节点”。建议注明：自建集群上它的承载对象是 `NodeMaintenance`（§14.3），经 ApprovalRequest 批准后由生命周期控制器以自己的身份执行；纳管集群 1.0 不提供经平台的排空。与 RFC 0001 §18 第 34 条是同一条，合并评审。状态：已采纳，已写入总体设计修订 7（决定 H-3），出处补 §14.3；与 RFC 0001 §18 第 34 条结论一致。
35. **4.10“主机侧制品的分发”**：去掉“方案，在本 RFC 里确认”；补制品类型与路径的示意（§7.2）；“验签通过后才安装”改为“版本清单验签通过、digest 一致后才安装”，并写明等价的前提（清单由项目根公钥签名、制品按清单里的 digest 寻址、清单防降级）；11.4 阶段一第 5 条的“断网验签”对主机侧制品按清单验签计；“防降级”的“管理员显式放行”在主机上以本地命令执行，不经 hub 下发；脚本入网的命令带 hub 已验签的清单与安装器的 digest（§5.4、§7.3）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
36. **第 6 节**：按 §21 补 provider 的十种资源名与 `ops.matrspace.com` 的 `NodeMaintenance`、`EtcdBackupPolicy`、`EtcdRestore`；“名称未定的资源”表里 provider 一行可以删去。`ops.matrspace.com` 仍归内核：这三种与 `UpgradePlan` 的 CRD 由内核安装，只纳管的用户也装上；控制器在集群生命周期系统扩展里，它对这些资源的写由内核版本清单列为例外（§21、§17.7；RFC 0003 §7.2、§12.1）。状态：已采纳，已写入总体设计修订 7（决定 H-3）；资源名按 §24 第 2 条的答复。
37. **7.1“自建集群”一行**：随第 38 条，“当前 1.36”改为“当前 1.37”，并注明 Calico 3.33 的测试范围是 1.35–1.37、Cilium 稳定分支在维护期内一般不扩展测试版本。默认与可选重合期间可新建的次版本只有一个，所以另设“上一个次版本”一档（当前 1.36）：只用作已有集群与 e2e 的升级起点，默认不能新建（§10）。（决定 A-3：现在评估，标准见 §10 末尾。补测 S1 与决定 S-1 之后本条不再适用：默认 CNI 改选 Cilium（看到结果之后定的读法，决定 S-1），7.1“自建集群”一行的“当前 1.36”不改为 1.37，改为注明默认 CNI 是 Cilium、Cilium 1.20.4 测试过的 Kubernetes 版本是 1.33–1.36、稳定分支在维护期内一般不改所测的版本；可选仍是 1.37，默认与可选不再重合，另设“上一个次版本”一档的前提不再成立，这一档是否保留没有写定，交评审（§10“对版本基线的影响”，§24 第 3 条）。7.1 一行已写入总体设计修订 5，没有加“上一个次版本”一档。）状态：部分采纳，已写入总体设计修订 7（决定 H-3）：按 §24 第 3 条的答复，自建集群不设可选一档；“上一个次版本”一档保留，是默认的前一个次版本，须在所选 CNI 的测试范围内（现在 1.35），用于已有集群的扩缩、修复、回滚与升级起点，首发时只作 e2e 的起点，不开放新建生产集群。不采纳的部分：默认改为 1.37 与 Calico 的测试范围两项，随默认 CNI 改选 Cilium 已不适用（见上）。
38. **第 8 节决策 21**：默认 CNI 定为 Calico（nftables 数据面），状态改为“已定（RFC 0004）”（§10）。（验证 1：§10 复核标准第 3 条在 Ubuntu 的 nftables 数据面上成立，按 §10 触发重新评估 Cilium，把握低，见 §23。决定 A-3：现在评估，标准见 §10 末尾。补测 S1 与决定 S-1 之后本条按结果改：决策 21 的默认 CNI 定为 Cilium（1.20，替代 kube-proxy），状态为“已定（决定 A-3；补测 S1）”，把握中；G 组落“不通过”是看到结果之后定的读法（决定 S-1）；原建议的 Calico（nftables 数据面）未采用；Cilium 在 Rocky 9、Debian 13 上按决定 S-5 补跑，两种系统都没有出现（补记（2026-12-06），§10）。已写入总体设计修订 5；决策 21 里 S-5 的一句 2026-12-06 补记为补跑的结果。决定 T-4（2026-12-06）之后，决策 21 里 Calico 一句补“也不进 1.0 的集群模板”，写入总体设计修订 6。）
39. **10.3“升级预检”**：写明两种兼容检查分开：平台自身升级时，按目标平台版本列出不兼容的扩展；成员集群的 Kubernetes 升级时，按扩展声明的 Kubernetes 版本范围（RFC 0003 §3.4 的 `host.kubernetes.cluster`）检查已下发的扩展组件与集群模板组件，扩展控制器不响应时按阻断处理（§6.5 U-12、§17.4）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
40. **11.1 第 1 项**：判定标准加入 S4–S6，并写明“fork”指修改上游代码或以补丁维护上游代码，只经公开 API 与 CRD 交互的独立控制器不算；S2 改为记录项（采纳 §5.6 之后它不再是自研的理由）；“做什么”的开头加“第 0 步”：不超过 2 天，读 k0smotron 带 tag 的源码判定 S4，成立即按规则定为自研，取消 RemoteMachine 的矩阵运行；“做什么”加入 §23 的验证点 V1–V9；§12.4 的“连续两个次版本”用验证期可用的版本，1.37 → 1.38 移到带日期的复核；方法上注明 KubeadmControlPlane 的行为可以先用 Cluster API 的 Docker provider 回答（§3.1、§23）。状态：部分采纳，已写入总体设计修订 7（决定 H-3）：作为验证 1 的补记写进 11.1 第 1 项末尾，含第 0 步、S4–S6 作记录、fork 的定义、V1–V9 做与没做、1.37 → 1.38 的去向、Docker provider 的方法，以及第二段的验证点不依赖 provider（§23 待评审第 19 条）。不采纳的部分：S2 改为记录项、改写“做什么”与判定标准。它们是验证前写定的文本，验证 1 已按总体设计计入 S2 定为自研（§3 开头），事后改写会改掉结论的依据；S2 作记录项只用于以后重新评估复用时写定的新标准。
41. **11.5 的 RFC 表与第 14 节第 2 项**写“第四份在 11.1 第 1 项出结论后起草”。本稿先于验证 1 写出，依赖验证的章节标为候选。建议改为“第四份的初稿可先于第 1 项写出，依赖它的章节在第 1 项结束后两周内按结论改写”。状态：已采纳，已写入总体设计修订 7（决定 H-3），按实际经过写：本文 2026-11-14 写出，2026-11-15 起按验证 1 回填。
42. **3.2 交付形态表“系统扩展”一行、hub 占用表与 11.5**：写明集群生命周期系统扩展是一个扩展 `cluster-lifecycle`，含 Cluster API core、kubeadm 的两个 provider、已有主机 provider 与默认不部署的原地更新组件，只有 hub 侧；阶段一由 hub 引导流程按扩展契约 RFC 的接管约束安装（release 名与命名空间按扩展名、CRD 以 server-side apply 安装并带占位注解、镜像引用按 digest），并预置一方扩展的信任根与目录；用 Helm 装在已有集群上的 hub 由 `matrctl hub prepare` 做同样的事；有 Cluster API Cluster、未报废的主机、未终结的升级计划、节点维护或 etcd 恢复时拒绝卸载，实例清单与权限例外由内核版本清单列出（§17.2、§17.7）。状态：已采纳，已写入总体设计修订 7（决定 H-3）；用 Helm 装的 hub 由 `matrctl hub prepare` 预置信任根与目录，带 `--with-lifecycle` 时才按同样的约束安装 `cluster-lifecycle`（§17.2）。
43. **4.1“URL 空间”的 `/apis` 白名单**：“自建集群用到的 Cluster API 各组”改为按资源逐个列出，清单见 §21；`machinepools` 与 `addons`、`ipam`、`runtime` 三组的资源不进白名单（§21）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
44. **4.5 不变量第 5 条**“所用存储驱动声明的健康检查（声明放在哪里，在……RFC 里定）”改为“声明放在集群模板组件清单的存储驱动条目上：CSI 驱动名与节点插件 DaemonSet 的定位（命名空间与标签选择器，驱动有对应组件时填写）、驱动的主机数据目录与等待上限；阶段一的固定内置清单用同一结构”（§16、§18）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。
45. **4.2 攻击路径表“Cluster API 凭据”一行**：补“集群生命周期系统扩展的身份失守，同样能读到 hub 自己的签名密钥与中间 CA 私钥（§17.7 例外第 1 项）”。这项例外给了集群范围的 Secret 读，`matr-keys`、`matr-pki`、`matr-identity` 都在其内，等同 hub 失守；RFC 0003 §7.7 的“做不到的”已写明（§24 第 16 条）。状态：已采纳，已写入总体设计修订 7（决定 H-3）。

---

## 附录 A：本文新核对的上游事实

调研记录里已有的事实，本文直接引用（标“调研 NN”）。下表是调研记录里没有、本文为写这份 RFC 新核对的，第 1–26 条于 2026-11-14、第 27–31 条于 2026-12-06 直接读取一手来源（第 27–29 条为决定 T-1、第 30、31 条为决定 T-2 核对）；版本类事实会过时，用于决策前请重新核对。

| # | 事实 | 来源 |
|---|---|---|
| 1 | InfraMachine 的 v1beta2 契约：必选规则是资源带命名空间、TypeMeta 与 ObjectMeta、API 组与版本（SIGS 下的 provider 通常用 `infrastructure.cluster.x-k8s.io`，用别的组时必须给核心控制器授予完整读写权限；provider 自身的 API 版本不必与核心资源同步；CRD 带 `cluster.x-k8s.io/<契约版本>` 标签，值为 provider 自身的 API 版本列表）、资源与列表定义、`spec.providerID`、`status.initialization.provisioned`、InfraMachineTemplate；可选规则有 `status.addresses`、failure domain、conditions、原地变更、SSA dry run（ClusterClass 时必选）、pausing。v1beta2 起不再特殊处理终态失败，改用 condition；对 v1beta1 契约的兼容暂定于 2027 年 4 月移除。“All resources”指 Cluster API 直接交互的资源 | cluster-api v1.14.4，`docs/book/src/developer/providers/contracts/infra-machine.md` |
| 2 | InfraCluster 的 v1beta2 契约：控制面端点可由用户、控制面 provider 或基础设施 provider 提供；由基础设施 provider 提供时写在 `spec.controlPlaneEndpoint`；`status.initialization.provisioned` 必选；InfraClusterTemplate 在 ClusterClass 时必选 | 同上，`infra-cluster.md` |
| 3 | 每个 Machine 可带 `pre-drain.delete.hook.machine.cluster.x-k8s.io` 与 `pre-terminate.delete.hook.machine.cluster.x-k8s.io` 前缀的注解作为删除阶段的钩子。KubeadmControlPlane（v1.8.2 起）给它管理的 Machine 加自己的 pre-terminate 钩子，在 InfraMachine 删除前摘除 etcd 成员；Kubernetes 1.31 及以上时它等其他 pre-terminate 钩子结束后才执行 | cluster-api v1.14.4，`api/core/v1beta2/machine_types.go` |
| 4 | MachineHealthCheck（v1beta2）：`checks.nodeStartupTimeoutSeconds` 默认 10 分钟，设 0 关闭；`checks.unhealthyNodeConditions`、`unhealthyMachineConditions`；`remediation.triggerIf.unhealthyLessThanOrEqualTo` 与 `unhealthyInRange`；`remediation.templateRef` 指向 provider 提供的修复模板，设置后 MachineHealthCheck 按模板创建与 Machine 同名同命名空间、属主为该 Machine 的对象，交给外部控制器修复，自己不再删除或标记 Machine，节点恢复健康时删除该对象；上游不提供从外部修复失败升级到删除 Machine 的路径 | cluster-api v1.14.4，`api/core/v1beta2/machinehealthcheck_types.go`、`docs/book/src/tasks/automated-machine-management/healthchecking.md`、`docs/proposals/20191030-machine-health-checking.md` |
| 5 | kubeadm 的特性门控：`ControlPlaneKubeletLocalMode` 1.31 Alpha、1.33 Beta、1.35 GA、1.36 移除门控，开启时新加入的控制面节点上 kubelet 连接本机的 kube-apiserver；`EtcdLearnerMode` 1.32 GA、1.33 移除门控，开启时新加入的控制面节点的 etcd 成员先作为 learner 创建，数据追平后才提升为投票成员 | kubernetes/website main，`content/en/docs/reference/setup-tools/kubeadm/kubeadm-init.md` |
| 6 | Machine 的删除阶段依次是：pre-drain 钩子 → 排空（`nodeDrainTimeout` 未设或为 0 表示不限时；设了且到期则跳过排空）→ 等卷分离 → pre-terminate 钩子 → 删除 InfraMachine → 删除 BootstrapConfig → 删除 Node（`nodeDeletionTimeout` 默认 10 s）。排空跳过 DaemonSet 与镜像 Pod，遵守 PodDisruptionBudget；MachineDrainRule 可按 Pod 设 `Drain`、`Skip`、`WaitCompleted` 与排空顺序；整个集群删除时不排空。Machine 的 `readinessGates` 可由外部控制器用来把它负责的组件状态并入 Machine 的 Ready | cluster-api v1.14.4，`docs/book/src/tasks/automated-machine-management/machine_deletions.md`、`docs/book/src/tasks/control-plane/kubeadm-control-plane.md`、`api/core/v1beta2/machine_types.go` |
| 7 | 元数据的传播：KubeadmControlPlane 的 `machineTemplate.metadata` 与 MachineSet 模板的 metadata 持续传播到新旧 Machine、InfraMachine 与 BootstrapConfig；Machine 的标签只有 `node-role.kubernetes.io` 前缀、`node-restriction.kubernetes.io` 与 `node.cluster.x-k8s.io` 域（及管理器参数指定的正则）会同步到 Node，注解只有 `node.cluster.x-k8s.io` 域。Machine 有 `spec.taints`，但同步受特性门控 `MachineTaintPropagation` 控制，Alpha，默认关闭 | cluster-api v1.14.4，`docs/book/src/reference/api/metadata-propagation.md`、`api/core/v1beta2/machine_types.go`、`api/core/v1beta2/common_types.go`、`feature/feature.go` |
| 8 | KubeadmControlPlane（v1beta2）：`rollout.strategy.rollingUpdate.maxSurge` 取 0 或 1，默认 1；`rollout.before.certificatesExpiryDays`（最小 7）；`rollout.after`；`remediation.maxRetry`、`retryPeriodSeconds`、`minHealthyPeriodSeconds`（默认 3600）；注解 `controlplane.cluster.x-k8s.io/skip-coredns` 与 `skip-kube-proxy` 跳过对 CoreDNS、kube-proxy 的调谐；`machineTemplate.metadata` 与删除相关的超时字段原地传播、不触发 rollout；管理员 kubeconfig 的客户端证书有效期一年，剩余不足 6 个月时重新生成；只支持 CoreDNS | cluster-api v1.14.4，`api/controlplane/kubeadm/v1beta2/kubeadm_control_plane_types.go`、`docs/book/src/tasks/control-plane/kubeadm-control-plane.md` |
| 9 | Machine 的准入在更新时只把 `spec.clusterName` 当作不可变；`spec.version` 须以 `v` 开头且为合法的语义化版本。Machine 的 v1beta2 condition 有 `UpToDate`，由属主（KubeadmControlPlane 或 MachineDeployment）按自己的 spec 设置；删除相关的字段在 `spec.deletion` 下（`nodeDrainTimeoutSeconds` 默认 0、`nodeVolumeDetachTimeoutSeconds` 默认 0、`nodeDeletionTimeoutSeconds` 默认 10） | cluster-api v1.14.4，`core/webhooks/admission/machine.go`、`api/core/v1beta2/machine_types.go` |
| 10 | KubeadmConfigSpec（v1beta2）的字段：`clusterConfiguration`、`initConfiguration`、`joinConfiguration`、`files`、`diskSetup`、`mounts`、`bootCommands`、`preKubeadmCommands`、`postKubeadmCommands`、`users`、`ntp`、`format`（`cloud-config` 为默认，或 `ignition`）、`verbosity`、`ignition`。引导数据 Secret 与 KubeadmConfig 同名、控制者引用指向 KubeadmConfig、键为 `value` 与 `format`；生成后 reconcile 只在节点尚未加入时刷新 bootstrap token，不再重新生成（只读了相关分支，未逐行确认没有别的删除路径） | cluster-api v1.14.4，`api/bootstrap/kubeadm/v1beta2/kubeadmconfig_types.go`、`bootstrap/kubeadm/reconcilers/kubeadmconfig/kubeadmconfig_controller.go` |
| 11 | `kubeadm reset` 清理 `kubeadm init` 与 `join` 在本节点创建的文件，控制面节点上另从 etcd 集群摘除本机的内置成员；不清理 `/etc/cni/net.d`、iptables / nftables / IPVS 规则与 `$HOME/.kube`；外置 etcd 时不删 etcd 数据；可用 `--config` 传 ResetConfiguration | kubernetes/website main，`content/en/docs/reference/setup-tools/kubeadm/kubeadm-reset.md` |
| 12 | kubeadm 的安装前提：每台机器至少 2 GB 内存，控制面至少 2 CPU；每个节点的主机名、MAC 地址与 product_uuid 唯一，某些虚拟机可能相同；kubelet 默认在检测到 swap 时不启动 | kubernetes/website main，`content/en/docs/setup/production-environment/tools/kubeadm/install-kubeadm.md` |
| 13 | etcd v3.6：快照用 `etcdctl snapshot save` 从运行中的成员取得，带完整性哈希；恢复用 `etcdutl snapshot restore`，生成新的数据目录与新的逻辑集群，所有成员应从同一份快照恢复；Kubernetes 场景下应加 `--bump-revision` 与 `--mark-compacted`，让 watch 终止、使控制器的缓存失效 | etcd-io/website main，`content/en/docs/v3.6/op-guide/recovery.md` |
| 14 | Calico v3.33：测试过的 Kubernetes 版本为 1.35、1.36、1.37；支持 kube-proxy 的 iptables（默认）、ipvs 与 nftables（Kubernetes ≥ 1.31）模式；nftables 数据面要求内核 ≥ 5.13、nft ≥ 1.0.1，且 kube-proxy 也须为 nftables 模式；已使用其他 CNI 的集群不能迁移到 Calico | docs.tigera.io，Calico Open Source 3.33 的 Kubernetes requirements 与 nftables data plane 两页 |
| 15 | Cilium 1.20.4：测试过的 Kubernetes 版本为 1.33–1.36；发布分支建立后，在整个维护期内一般不改所测的 Kubernetes 版本。其系统要求与 kube-proxy 替代两份文档里没有出现 nftables | docs.cilium.io stable（1.20.4）的 Kubernetes Compatibility 页；cilium v1.20.4，`Documentation/operations/system_requirements.rst`、`Documentation/network/kubernetes/kubeproxy-free.rst` |
| 16 | CABPK 把引导数据渲染为 cloud-config。首台控制面：`write_files` 依次是证书文件、用户的 `files`、`/run/kubeadm/kubeadm.yaml`（ClusterConfiguration 与 InitConfiguration）、`/run/cluster-api/placeholder`；`bootCommands` 渲染为 `bootcmd`；`runcmd` 依次是 PreKubeadmCommands、`kubeadm init --config /run/kubeadm/kubeadm.yaml <冗长级别> && echo success > /run/cluster-api/bootstrap-success.complete`、PostKubeadmCommands；之后是 `ntp`、`users`、`disk_setup`、`fs_setup`、`mounts` 几个顶层键。工作节点与其余控制面用 `/run/kubeadm/kubeadm-join-config.yaml`，命令是 `kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml <冗长级别>` 加同一个哨兵命令；工作节点的 `write_files` 不含证书。头部是 `## template: jinja` 与 `#cloud-config`。控制面的证书写在 `/etc/kubernetes/pki/` 下：`ca.crt`、`ca.key`、`sa.pub`、`sa.key`、`front-proxy-ca.crt`、`front-proxy-ca.key`、`etcd/ca.crt`、`etcd/ca.key`；外置 etcd 时 etcd CA 与 apiserver-etcd-client 的路径取自用户配置 | cluster-api v1.14.4，`bootstrap/kubeadm/pkg/cloudinit/` 下的 `controlplane_init.go`、`controlplane_join.go`、`node.go`、`cloudinit.go`、`boot_commands.go`、`files.go`；`util/secret/certificates.go` |
| 17 | “控制面版本”以模板变量 `.controlPlane.version` 提供给 `spec.files` 中内容格式为 `Template` 的文件，取自 Cluster 引用的控制面对象的 `spec.version`；它不决定 JoinConfiguration 的 API 版本，后者按加入的 Machine 自己的版本选取 | cluster-api v1.14.4，`bootstrap/kubeadm/reconcilers/kubeadmconfig/kubeadmconfig_controller.go` |
| 18 | kubeadm 为 apiserver 证书生成的备用名：节点名、`kubernetes`、`kubernetes.default`、`kubernetes.default.svc` 与带集群域名的全名、Service 网段的第一个地址、通告地址；`controlPlaneEndpoint` 不为空时，其主机部分按 IP 或 DNS 名加入；另加用户配置的 `certSANs` | kubernetes/kubernetes v1.36.0，`cmd/kubeadm/app/util/pkiutil/pki_helpers.go`（`GetAPIServerAltNames`） |
| 19 | 基础设施机器模板应当不可变，修改的做法是新建模板再改引用，改引用触发滚动更新。被 MachineDeployment 或 MachineSet 引用的引导模板被修改时，不触发已有 Machine 的 rollout，只影响之后新建的 Machine；要改已有节点，同样新建模板再改 `spec.template.spec.bootstrap.configRef.name` | cluster-api v1.14.4，`docs/book/src/tasks/updating-machine-templates.md` |
| 20 | 用 `--authentication-config` 文件配置认证时，apiserver 在文件被修改后自动重新加载认证器，并有指标记录最后一次重新加载的时间 | kubernetes/website main，`content/en/docs/reference/access-authn-authz/authentication.md` |
| 21 | 认证配置的校验允许零个 JWT 认证器（源码注释：用于先不带认证器启动、之后经动态配置加入），上限 64 个 | kubernetes/kubernetes v1.36.0，`staging/src/k8s.io/apiserver/pkg/apis/apiserver/validation/validation.go` |
| 22 | kubelet 的镜像回收跳过运行时报告为固定（pinned）的镜像；containerd 的 CRI 插件把带 `io.cri-containerd.pinned=pinned` 标签的镜像报告为固定 | kubernetes/kubernetes v1.36.0，`pkg/kubelet/images/image_gc_manager.go`；containerd/containerd v2.3.0，`internal/cri/labels/labels.go`、`internal/cri/store/image/image.go` |
| 23 | MachineHealthCheck 的 `remediation.templateRef` 未设置时，才给不健康的 Machine 置 `OwnerRemediated`，由属主（MachineSet 或 KubeadmControlPlane）修复；设置后按模板创建对象，交给 Cluster API 之外的控制器。KubeadmControlPlane 只修复 `MachineHealthCheckSucceeded` 为假且 `OwnerRemediated` 为假的 Machine | cluster-api v1.14.4，`api/core/v1beta2/machinehealthcheck_types.go`、`controlplane/kubeadm/reconcilers/kubeadmcontrolplane/remediation.go` |
| 24 | `test/e2e` 目录下有 `quick_start.go`、`md_scale.go`、`cluster_upgrade.go`、`node_drain.go`、`cluster_deletion.go`、`kcp_remediations.go`、`md_remediations.go` | cluster-api v1.14.4 的仓库目录 |
| 25 | v1.14.4 随附的 CRD：core 有 `cluster.x-k8s.io` 的 `clusters`、`clusterclasses`、`machines`、`machinesets`、`machinedeployments`、`machinehealthchecks`、`machinepools`、`machinedrainrules`，`addons.cluster.x-k8s.io` 的 `clusterresourcesets`、`clusterresourcesetbindings`，`ipam.cluster.x-k8s.io` 的 `ipaddresses`、`ipaddressclaims`，`runtime.cluster.x-k8s.io` 的 `extensionconfigs`；kubeadm control-plane provider 有 `kubeadmcontrolplanes`、`kubeadmcontrolplanetemplates`；kubeadm bootstrap provider 有 `kubeadmconfigs`、`kubeadmconfigtemplates`。`ExtensionConfig` 是集群级资源，`ClusterClass` 与 `MachineDrainRule` 带命名空间 | cluster-api v1.14.4，`core/config/crd/bases/`、`controlplane/kubeadm/config/crd/bases/`、`bootstrap/kubeadm/config/crd/bases/` 下的 CRD 文件 |
| 26 | `MachineDeployment`、`MachineSet` 与 `KubeadmControlPlane` 的 CRD 在 `v1beta1` 与存储版本 `v1beta2` 上都定义了 `scale` 子资源，`specReplicasPath` 为 `.spec.replicas` | 同上，`cluster.x-k8s.io_machinedeployments.yaml`、`cluster.x-k8s.io_machinesets.yaml`、`controlplane.cluster.x-k8s.io_kubeadmcontrolplanes.yaml` |
| 27 | kubeadm v1.36.6：`kubeadm init` 跳过 `addon/kube-proxy` 时，把 ClusterConfiguration 的 `proxy.disabled` 设为真，随 ClusterConfiguration 上传到 kubeadm-config。`kubeadm upgrade apply` 从 kubeadm-config 取 ClusterConfiguration；`proxy.disabled` 不为真时，预检按含 kube-proxy 的镜像清单拉取（本地没有才拉），插件阶段 `addon/kube-proxy` 新建或更新 kube-proxy 的 ConfigMap 与 DaemonSet（插件阶段的这一判断在 v1.33–v1.37 相同）。`--skip-phases`（或 UpgradeConfiguration 的 `apply.skipPhases`）可跳过插件阶段，不改预检的镜像清单。`kubeadm join` 加入控制面时，预检同样按从 kubeadm-config 取得的 ClusterConfiguration 拉取镜像（`RunPullImagesCheck`），清单含不含 kube-proxy 同样按 `proxy.disabled` 定（读源码） | kubernetes/kubernetes v1.36.6，`cmd/kubeadm/app/cmd/init.go`（`manageSkippedAddons`）、`cmd/kubeadm/app/cmd/upgrade/apply.go`、`cmd/kubeadm/app/cmd/upgrade/common.go`、`cmd/kubeadm/app/cmd/phases/upgrade/addons.go`、`cmd/kubeadm/app/cmd/phases/upgrade/apply/preflight.go`、`cmd/kubeadm/app/cmd/phases/join/preflight.go`、`cmd/kubeadm/app/preflight/checks.go`（`RunPullImagesCheck`）、`cmd/kubeadm/app/images/images.go`、`cmd/kubeadm/app/phases/addons/proxy/proxy.go`；v1.33.0、v1.34.0、v1.35.0、v1.37.0 的 `cmd/kubeadm/app/cmd/phases/upgrade/addons.go`（2026-12-06 核对） |
| 28 | Cluster API v1.14.4 的 KubeadmControlPlane：带 `controlplane.cluster.x-k8s.io/skip-kube-proxy` 注解时不调谐 kube-proxy；没有 kube-proxy 的 DaemonSet 时直接返回，不新建。需要 rollout 时，先改写 kubeadm-config 的 ClusterConfiguration：转成 Cluster API 自己的类型，改完再按目标版本转回，版本或 Cluster API 管的字段变了才写回。Cluster API 的类型里没有 kubeadm 的 `proxy`（DNS 的 `disabled` 也没有），所以按新版本滚动之后 `proxy.disabled` 不保留（读源码的推断，没有实测）。Cluster API v1.14 支持的工作负载集群是 1.31–1.37 | cluster-api v1.14.4，`controlplane/kubeadm/pkg/workload_cluster.go`（`UpdateKubeProxyImageInfo`、`UpdateClusterConfiguration`）、`controlplane/kubeadm/reconcilers/kubeadmcontrolplane/update.go`、`bootstrap/kubeadm/pkg/types/upstreamv1beta4/conversion.go`、`bootstrap/kubeadm/pkg/types/upstream/upstream.go`；cluster-api main，`docs/book/src/reference/versions.md`（2026-12-06 核对） |
| 29 | Cilium 的次版本约每六个月一个（1.19.0 于 2026-02-04、1.20.0 于 2026-07-29 发布）。所测的 Kubernetes 版本：1.19.0 是 1.31–1.34（Kubernetes 1.35 早于它发布，2025-12-17），1.20.0 与 1.20.5（2026-11-17）是 1.33–1.36；开发分支现在是 1.34–1.37，下一个次版本 1.21 的发布分支到 2026-12-06 还没有建立。kube-proxy 替代文档用 `cilium-dbg status` 里的 `KubeProxyReplacement: True` 确认替代生效，并提醒去掉 kube-proxy 的 DaemonSet 时连 ConfigMap 一起删，免得 kubeadm 升级时装回 kube-proxy（这条提醒对应较早的 kubeadm；v1.33–v1.37 的 `upgrade apply` 只看 `proxy.disabled`，删 ConfigMap 挡不住装回，见第 27 条） | cilium/cilium v1.19.0、v1.20.0、v1.20.5 与 main 的 `Documentation/network/kubernetes/compatibility.rst`；v1.20.4 的 `Documentation/contributing/release/organization.rst`、`Documentation/network/kubernetes/kubeproxy-free.rst`；GitHub 发布记录；kubernetes/sig-release `releases/release-1.35/README.md`（2026-12-06 核对） |
| 30 | Cilium 1.20.4：以容器镜像运行时，宿主要求只有 AMD64 或 AArch64 架构与内核 ≥ 5.10（“或等价”，例如 RHEL 8.10 的 4.18）；clang+LLVM 只在不用容器镜像时要求，镜像里自带；系统要求页没有列其他宿主工具，也没有出现 nftables。内核配置（编入或作为模块都可以）：Base 为 `CONFIG_BPF`、`CONFIG_BPF_EVENTS`、`CONFIG_BPF_SYSCALL`、`CONFIG_NET_CLS_BPF`、`CONFIG_BPF_JIT`、`CONFIG_NET_CLS_ACT`、`CONFIG_NET_SCH_INGRESS`、`CONFIG_DEBUG_INFO_BTF`、`CONFIG_CRYPTO_SHA1`、`CONFIG_CGROUPS`、`CONFIG_CGROUP_BPF`、`CONFIG_PERF_EVENTS`、`CONFIG_SCHEDSTATS`；不用 BPF 伪装（默认）时另要 `CONFIG_NETFILTER_XT_SET`、`CONFIG_IP_SET`、`CONFIG_IP_SET_HASH_IP`、`CONFIG_NETFILTER_XT_MATCH_COMMENT`；隧道与路由要 `CONFIG_VXLAN`、`CONFIG_GENEVE`、`CONFIG_FIB_RULES`；L7 与 FQDN 策略要 `CONFIG_NETFILTER_XT_TARGET_TPROXY`、`CONFIG_NETFILTER_XT_TARGET_MARK`、`CONFIG_NETFILTER_XT_TARGET_CT`、`CONFIG_NETFILTER_XT_MATCH_MARK`、`CONFIG_NETFILTER_XT_MATCH_SOCKET`；IPsec、Bandwidth Manager、netkit 另有各自的项。kube-proxy 替代文档的限制一节：启用 socket-LB 时，Cilium 强制终止连向已删后端的连接，这要 `CONFIG_INET_DIAG`、`CONFIG_INET_UDP_DIAG`、`CONFIG_INET_DIAG_DESTROY`。端口：VXLAN 用 8472/udp，所有节点之间要通；cilium-health 用 4240/tcp 与 ICMP 8/0，推荐、可只开其一；另列每台节点上各组件的端口（Hubble server 4244/tcp 等，多数只听 127.0.0.1）。chart 默认：`l7Proxy: true`，`bpf.masquerade` 不设（values 为空，注释与模板按默认 false 处理），`hubble.enabled: true`，`encryption.enabled: false`，`bandwidthManager.enabled: false`，`bpf.datapathMode: veth`；替代 kube-proxy 的健康检查服务默认不开（`kubeProxyReplacementHealthzBindAddr` 为空，文档举例设为 `0.0.0.0:10256`） | cilium v1.20.4，`Documentation/operations/system_requirements.rst`、`Documentation/network/kubernetes/kubeproxy-free.rst`（含限制一节）、`install/kubernetes/cilium/values.yaml`、`install/kubernetes/cilium/templates/cilium-configmap.yaml`；docs.cilium.io v1.20 的 System Requirements 页（2026-12-06 页上的版本是 1.20.5，内核下限、Base 与 iptables 伪装两组、8472/udp 与 1.20.4 相同）（2026-12-06 核对） |
| 31 | Kubernetes 与 containerd：kubeadm v1.36.0 与 v1.37.2 的预检要求 PATH 里有 losetup、mount、cp；conntrack 只对 1.32 之前的版本检查（源码注释：1.32 起 kube-proxy 不再依赖 PATH 里的 conntrack）。kubeadm 的 SystemVerification（system-validators v1.12.1）接受 5.4、5.10、5.15 与 6.x 的内核，其余只告警，说明里写 cgroup v2 推荐 5.10 及以上。kubelet 用 iptables 建提示链与 `KUBE-FIREWALL`，主机上没有 iptables 时只记一条信息、不报错，不用 nft。Kubernetes 文档：cgroup v2 要求内核 5.8 及以上；kube-proxy 的 nftables 模式要求 nft 1.0.1 及以上与内核 5.13 及以上；端口表把 10256/tcp 列为工作节点上 kube-proxy 的入站端口（使用者为本机与负载均衡器）。containerd v2.3.0：README 把最低 4.x 的内核作为 Linux 上的合理起点；端口转发进入 Pod 的网络命名空间直接建 TCP 连接，不调用 socat | kubernetes/kubernetes v1.36.0、v1.37.2，`cmd/kubeadm/app/preflight/checks_linux.go`、`cmd/kubeadm/app/preflight/checks.go`、`pkg/kubelet/kubelet_network_linux.go`、`go.mod`；kubernetes/system-validators v1.12.1，`validators/types_unix.go`、`validators/kernel_validator.go`；kubernetes/website main，`content/en/docs/concepts/architecture/cgroups.md`、`content/en/docs/reference/node/kernel-version-requirements.md`、`content/en/docs/reference/networking/ports-and-protocols.md`；containerd v2.3.0，`README.md`、`internal/cri/server/sandbox_portforward_linux.go`（2026-12-06 核对） |

**没有核对、正文已标明要在验证或原型里确认的**：overlayfs 对下层文件系统的要求（§6.2 D-03，§23 V6）；KubeadmControlPlane 推进 rollout 时是否等待自定义的 readinessGates（§11.3，V3）；时间同步服务限制大跳变所用的参数（§6.3，V7）；Runtime Extension 的注册能否按命名空间限定适用范围（§12.5，V8）；Machine 被移除后，kubelet 重启时是否用仍然有效的证书重新登记 Node（§5.2，推断）；cluster-api `test/e2e` 的规格能否以库的方式被外部 provider 复用（§22.4）；Calico 的安装方式对离线与重入清理的影响、Calico 与 Cilium 的许可证与镜像数量（§10）；Cilium 与 kube-proxy nftables 模式的配合（§10）（补测 S1 第 1.5 节纸面补齐了其中两项：两者的镜像数量与体积见 §10 比较表；Cilium 的系统要求、kube-proxy 替代、兼容性三份文档里 nftables 的字样 0 处，仍为未查到说明。许可证不在补测范围内（Cilium 的许可证由 F 线按总体设计 10.6 核对，写进许可证清单，不另求法务意见；核对中见到 Apache-2.0、BSD、MIT 一类宽松许可之外的条款，例如源码提供义务或厂商自有条款时，再并入总体设计 13.2 第 5 项；决定 H-12），Calico 的安装方式补测没有比较，仍没有核对）；Cluster API 上游清单在 hub 侧需要的完整权限（§17.7，按 RFC 0003 §7.8 第 6 点试跑，§23）；hub 的 Cluster API 部署能否关掉 ClusterResourceSet 控制器（RFC 0001 §4.1 已列为未核实，本文只把它的资源排除在白名单外，§21）；containerd、runc 与 CNI 插件对宿主工具的要求（只核对了 containerd 的端口转发，§6.2 S-01；决定 T-2）。

---

## 附录 B：示例

示例只为说明形状，字段名与写法以实现和验证结果为准。示例里的 Kubernetes 版本与模板名写于默认 CNI 改选 Cilium 之前，只为示意，不是现行的版本档；现行的默认版本与“上一个次版本”一档见 §10“对版本基线的影响”与总体设计 7.1。

### B.1 Host

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: Host
metadata:
  name: rack3-node07
spec:
  hostID: 7c1e9a4f-3b2d-4e8a-9f60-2d5c8b1a0e37   # 注册控制器批准入网时分配，provider 写入，不可变
  hostname: rack3-node07
  pool: general-x86
  roles:
    controlPlane:                                # 只有平台管理员能改
      enabled: false
      identityDigest: ""                         # 核对入网后的指纹再写入（§5.3）
  network:
    nodeIP: 10.20.3.17
  storage:
    dataPaths:
    - path: /data/local-volumes                  # 挂载点（§6.2 D-04）
      class: localVolume                         # 重入保留，回收清除
    - device: /dev/sdb
      class: localVolume                         # 整块设备，回收时块级清除
    - path: /var/lib/containerd
      class: containerd
  nodeAttributes:
    labels:
      topology.example.com/rack: rack3
    taints: []
  bootstrap:
    method: SSH
    ssh:
      address: 10.20.3.17
      port: 22
      user: ops
      hostKeyFingerprints: ["SHA256:Qm9vZ...x0"]
      credentialsSecretRef: { namespace: matr-host-bootstrap, name: rack3-node07-ssh }   # 只有平台管理员能写；带“入网专用”标签时入网后连公钥一起撤销
  preflight:
    allowedFixes: ["C-01", "K-04", "K-05", "S-01"]
  disposition: Active                            # Retired 只由 provider 写
  certificatesNotBefore: null                    # 吊销（RFC 0002 §11.3）
  # 没有恢复窗口字段：受限续期的窗口是 matr-hosts 里的 RecoveryWindow 类 Enrollment（RFC 0002 §11.3）
  # 以下字段只有 provider 的控制器能写
  identity:
    machineID: 4f1c...e2
    productUUID: 2B5E...91
    macs: ["52:54:00:3a:7c:11"]
    sshHostKey: "SHA256:Qm9vZ...x0"
  claim:
    machineUID: 9d0a...71
    hostMachine: { namespace: matr-capi-prod-1, name: prod-1-md-0-abc12 }
    cluster: { id: 3f6c...a2, uid: 51b7...0e }    # id 是平台的集群 ID；uid 是 Cluster API Cluster 的 metadata.uid，判同一集群只比它
    nodePool: { kind: MachineDeployment, name: prod-1-md-0, uid: c41e...93 }
  reservation: null
  reclaim: null
  lastCluster: { id: 3f6c...a2, uid: 51b7...0e }
status:
  phase: Provisioned
  conditions:
  - { type: AgentConnected, status: "True" }
  - { type: IdentityVerified, status: "True" }
  - { type: PreflightPassed, status: "True" }
  agent: { version: v0.6.0, clockSkewMillis: 41 }
```

### B.2 HostPool

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: HostPool
metadata:
  name: general-x86
spec:
  allowedClusters:
    matchLabels:
      access.lifecycle.matrspace.com/pool-general-x86: "allowed"   # 只能用这个保留前缀（§4.1）
  enrollment:
    approval: Manual                   # 脚本入网的批准策略（RFC 0002 §11.2）
  reuseAcrossClusters: Reenroll        # 被另一个集群认领前先重新入网（§4.4）
  reclaimPolicy: ConfirmWipe
  remediation:
    auto: false
    maxConcurrent: 1
  bootstrap:
    allowCustomCommands: false
  network:
    vipRanges: ["10.20.0.48/29"]       # 本池的集群可用作控制面 VIP 的地址段
    bgp: { peers: [], prefixes: [] }
  preflight:
    allowOutOfMatrix: false
```

### B.3 HostCluster 与 Cluster API 对象的片段

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: HostCluster
metadata:
  name: prod-1
  namespace: matr-capi-prod-1
spec:
  controlPlaneEndpoint: { host: 10.20.0.50, port: 6443 }   # 只有平台管理员能写；在池的 vipRanges 内；无 DNS 的站点只接受 IP
  endpointMode:
    type: KubeVIPARP
    kubeVIP: { interface: ens3 }
  time: { source: Hub }
  dns: { upstreams: [] }                                    # 为空：不向集群外转发
  nodeConfig:
    auditPolicy: default
    directAuthentication: { enabled: false }
  nodePools:
  - name: control-plane
    drainAlertAfterSeconds: 1800
  - name: prod-1-md-0
    drainAlertAfterSeconds: 1800
    gate:
      storageDrivers: ["local-path"]
    forbidReplace: false
---
apiVersion: controlplane.cluster.x-k8s.io/v1beta2
kind: KubeadmControlPlane
metadata:
  name: prod-1-cp
  namespace: matr-capi-prod-1
spec:
  replicas: 3
  version: v1.37.2
  rollout:
    strategy:
      type: RollingUpdate
      rollingUpdate: { maxSurge: 0 }        # 3 副本及以上
  machineTemplate:
    spec:
      readinessGates:
      - conditionType: matrspace.com/NodeGate
      infrastructureRef:
        apiGroup: infrastructure.cluster.x-k8s.io
        kind: HostMachineTemplate
        name: prod-1-cp
  kubeadmConfigSpec:
    clusterConfiguration:
      etcd:
        local:
          imageTag: <版本元组指定的补丁版本>    # §8.2 候选 A
      # apiServer 的审计与认证配置参数、挂载由平台生成（§15.3），此处省略
    # 不含 preKubeadmCommands / postKubeadmCommands（§5.6）
```

### B.4 HostTask

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: HostTask
metadata:
  name: rack3-node07                   # 与 Host 同名，每台主机一个
  namespace: matr-hosts
spec:
  hostID: 7c1e9a4f-3b2d-4e8a-9f60-2d5c8b1a0e37
  epoch: { sequence: 1794470400, id: "b81f...c2" }   # 写这个操作时的 HubEpoch；与本机记录不同即不执行
  sequence: 412                        # 同一纪元内单调递增；只执行大于本机已完成序号的操作
  operation:                           # 一次只有一个成员
    type: Reset
    reset:
      semantics: Reentry
  preconditions:                       # 与本机状态文件里的当前绑定不一致即拒绝
    clusterID: 3f6c...a2
    machineUID: 9d0a...71
    nodeName: rack3-node07
  origin: { kind: UpgradePlan, namespace: matr-capi-prod-1, name: prod-1-to-1-38, uid: 77aa...10 }
  deadline: "2026-11-14T10:00:00Z"     # hub 时间
status:
  completed:                           # 已完成的（任务对象 UID, 纪元, 序号），与本机状态文件一致
    taskUID: 4c2e...7f
    epoch: { sequence: 1794470400, id: "b81f...c2" }
    sequence: 412
  phase: Succeeded
  messages:
  - "kubeadm reset ok; removed 37 registered items; kept 2 data paths"
```

### B.5 MachineHealthCheck 与外部修复模板

```yaml
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineHealthCheck
metadata:
  name: prod-1-workers
  namespace: matr-capi-prod-1
spec:
  clusterName: prod-1
  selector:
    matchExpressions:                   # 全部工作节点池
    - { key: cluster.x-k8s.io/deployment-name, operator: Exists }
  checks:
    nodeStartupTimeoutSeconds: 3600
    unhealthyNodeConditions:
    - { type: Ready, status: "False", timeoutSeconds: 300 }
    - { type: Ready, status: Unknown, timeoutSeconds: 300 }
  remediation:
    triggerIf:
      unhealthyLessThanOrEqualTo: 40%
    templateRef:
      apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
      kind: HostRemediationTemplate
      name: prod-1-default
---
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: HostRemediationTemplate
metadata:
  name: prod-1-default
  namespace: matr-capi-prod-1
spec:
  template:
    spec:
      restartAttemptsPerHour: 2         # 不破坏状态的重启
      retry:                            # 外部修复下 KubeadmControlPlane 的 maxRetry 不生效，改由这里承载
        maxAttempts: 2
        intervalSeconds: 1800
      # decision 由人在控制台写入：{action: Reenter | Retire | Wait | Dismiss, decidedBy, epoch: {sequence, id}}
```

### B.6 UpgradePlan

```yaml
apiVersion: ops.matrspace.com/v1alpha1
kind: UpgradePlan
metadata:
  name: prod-1-to-1-38
  namespace: matr-capi-prod-1          # 目标集群由命名空间推出，没有 clusterRef
spec:
  target:
    kubernetesVersion: v1.38.1        # etcd、CNI 等随平台版本的元组确定
  scope:
    controlPlane: true
    nodePools: ["prod-1-md-0"]
  approval:                            # 创建时必须为空；只接受浏览器会话 + 重新认证的写入
    planDigest: "sha256:3e1f...9a"     # 覆盖集群 ID、对象 UID、spec 与 status.plan（§12.2）
    approvedBy: "matr:user:jane"       # 须等于写入请求的附加信息 matrspace.com/user（RFC 0001 §9.2、§13）
    epoch: { sequence: 1794470400, id: "b81f...c2" }   # 批准时的 HubEpoch，两个字段都要等于当前值；恢复后作废
  paused: false
status:
  phase: Running
  approval:
    observedAt: "2026-11-14T09:30:12Z" # 控制器第一次承认批准的服务端时间
  plan:
    digest: "sha256:3e1f...9a"
    steps:
    - { name: pre-upgrade-snapshot, state: Succeeded }
    - { name: stage-artifacts, state: Succeeded }
    - { name: control-plane, state: Running, progress: "1/3" }
    - { name: pool/prod-1-md-0, state: Pending }
    - { name: cni-and-components, state: Pending }
    findings:
    - { id: U-05, severity: Warning, message: "PDB shop/storefront blocks drain of 1 Pod" }
    - { id: U-06, severity: Info, message: "2 Pods with local volumes on rack3-node07" }
```

### B.7 HostAction

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: HostAction
metadata:
  name: rack3-node07-reclaim-1
spec:
  hostRef: { name: rack3-node07, uid: 0e3d...5b }
  action: ConfirmReclaim               # ReleaseReservation | ConfirmReclaim | ConfirmRetire | ReleaseClaim（仅恢复后）
  observedGeneration: 27               # 与执行时 Host 的 generation 不同即拒绝
  epoch: { sequence: 1794470400, id: "b81f...c2" }   # 与执行时的 HubEpoch 有一个字段不同即作废
status:
  phase: Executed
  executedAt: "2026-11-14T11:02:40Z"
```

### B.8 ClusterTemplate 的组件清单

```yaml
apiVersion: cluster.matrspace.com/v1alpha1
kind: ClusterTemplate
metadata:
  name: general-1-37
spec:
  components:
  - name: cni
    category: CNI                        # provider 经连接 (1) 安装
    extension: { name: cilium, version: "<版本>" }
  - name: control-plane-vip
    category: ControlPlaneVIP
    extension: { name: kube-vip, version: "<版本>" }
  - name: service-lb
    category: ServiceLoadBalancer        # agent 拉取
    extension: { name: metallb, version: "<版本>" }
  - name: local-path                     # HostCluster.spec.nodePools[].gate.storageDrivers 按这个名字引用
    category: StorageDriver
    extension: { name: local-path, version: "<版本>" }   # 必须在通过同名重入测试的清单内（§16、U-07）
    storage:
      csiDriverName: ""                  # 按驱动的实际组件填写，没有 CSI 节点组件时留空
      nodePlugin: {}                     # 同上；有按节点部署的组件时写命名空间与标签选择器
      hostDataPaths: ["/data/local-volumes/local-path"]   # 必须落在 Host.spec.storage 声明的本地卷目录内
      gateTimeoutSeconds: 900
```

扩展名只为说明形状，不是选型，CNI 一项除外：按决定 T-4（2026-12-06）写 Cilium（1.0 的集群模板只带它，§10；原写 `calico`）；版本随模板钉住，这里用占位。

---

## 附录 E：跨文档分歧的裁定

四份 RFC 交叉核对后剩下的分歧，由仲裁者逐条裁定。下表是涉及本文的各条与本文的处理。本文没有附录 C、D，这一附录按这批裁定的统一编号取 E。凡涉及另外三份 RFC 的内容，按裁定写，以对方定稿为准。

| 裁定 | 内容 | 本文的处理 |
|---|---|---|
| U0001-1 | 禁止回落的节点池上删除放行的注解名归本文定 | 已改。注解定为 `lifecycle.matrspace.com/replace-approved`，打在 Machine 上；provider 只看是否存在，值只供审计（`UpgradePlan/<名>/<uid>`、`HostRemediation/<名>/<uid>` 或 `Manual`）；hub 准入只接受三种写入者，补上原先漏列的执行 `HostRemediation` 决定的 provider；准入按注解有没有变化判断，不看节点池（§12.5）。同步：§11.1 第 3 步、§14.2、§21 白名单表 `machines` 一行与名字表新增一行、§22.4 准入策略矩阵的 §12.5 一项加反例（裁定写的是 §22.3，矩阵实际在 §22.4）、§24 第 8 条 |
| U0003-9（并入 U0004-7） | 扩展保留名与 `-cluster` 后缀、§7.7“做不到的”补 Secret 读例外、网关访问扩展后端的客户端证书，三项归 RFC 0003 | 已改。§17.7 例外第 1 项改为“RFC 0003 §7.7 已写明”，名单补 `matr-identity`；扩展名一行注明 `cluster-lifecycle` 满足两条新的命名限制；§25 新增第 45 条（总体设计 4.2 攻击路径表）；按 to_review 在 §24 新增第 16 条。客户端证书一项与本文无关 |
| U0004-1 | 机器端点的拒绝原因表归 RFC 0002 §5.2 | 已改。§5.2 删去“答复的错误码与 RFC 0002 §11.3 一并确认”，按 `IdentityRemoved`、`CertificateRevoked`、`IdentityUnknown` 分写主机 agent 的行为，都不自动执行 `Reset(Reclaim)`；§5.8 本地审计的“身份与连接”一行补记拒绝原因 |
| U0004-2 | 备份路径的凭据归 RFC 0002 §14 | 已改。§13.1 写明凭据由备份控制器持有，动作为 create、read、delete，不含 update；过期删除用同一份凭据；网关与控制面主机都不持有 |
| U0004-3 | 根 CA 更换阶段 1 进入阶段 2 的条件补全部节点的仓库 CA，由 RFC 0002 §4.7 补写 | 已改。§15.3 最后一条去掉“待 RFC 0002 确认”，改为按本节报告的信任包版本判断；§22.3 根 CA 更换用例补一条反向断言 |
| U0004-4 | RFC 0002 §12.4 合并清单已列入本文 §17.5 表的全部条目 | 已改。§17.5“审计重放”引言改写，不再说有几项未列入 |
| U0004-5 | 主机心跳 Lease 由注册控制器创建，以 RFC 0002 §11.4 为准 | 已改。§4.1 `matr-hosts` 一条改为注册控制器在批准入网时创建、随主机身份删除，provider 只读并据此写 `AgentConnected`；§17.7 例外第 4 项收窄为不含 Lease 的写 |
| U-extra-2 | 同一条建议在两份 RFC 里定性不一，以本文的“设计取舍”为准 | 已改。§25 第 34 条注明与 RFC 0001 §18 第 34 条是同一条，合并评审 |
