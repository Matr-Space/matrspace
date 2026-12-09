# RFC 0003：扩展契约

| | |
|---|---|
| 状态 | 定稿（2026-12-06，负责人授权编排者代评审，决定 H-11；[评审记录](../validations/review-2026-12-06.md)）。定稿前的处理：初稿，第一轮评审意见与四份 RFC 跨文档核对的裁定已并入（处理记录见附录 C）；之后仲裁者对四份 RFC 之间剩下的分歧所作的 11 条裁定也已并入（处理记录见附录 E），待团队评审。2026-11-15 按总体设计 11.1 九项限时验证的结论回填（规则见 §17）；2026-11-16 按 2026-11-15 的决定写入（见 §17“决定（2026-11-15）”）；2026-12-02 写入补测结论与 2026-11-18 的决定（见 §17“补测结果与决定（2026-11-18）”）；2026-12-06 写入决定 T-3（[决定记录](../validations/decisions-2026-12-06.md)，见 §17“决定（2026-12-06）”）。按决定 H-12（依据负责人 2026-12-07 的答复）补记了：§8.7 判定标准第 2 条的补记（参考环境的形态与到期处理），§9.3 决定 E-5 一段与 §17 待定第 2 条（补测用 CI 的 Windows 托管机器），§9.8 弃用周期（18 个月）；见[评审记录](../validations/review-2026-12-06.md) |
| 日期 | 2026-11-14 |
| 对应 | [总体设计 v0.2 修订 7](../design/00-overall-design.md) 第 14 节第 2 项的第三份 RFC |
| 负责 | A 线（包格式、签名、生命周期、后端权限、APIRoute）。会签：§9、§10 由 D 线，§11 由 E 线，§4 与 §17 的验证 10 由 F 线，§5.12、§7.5、§8.7、§12.3 由 B 线。2026-12-06 按负责人授权由编排者代各线签署，不是各线本人会签（决定 H-10；[评审记录](../validations/review-2026-12-06.md)） |
| 作为输入的验证 | 总体设计 11.1 的第 7、10 项；另有几处取决于第 5、11 项，第 4 项的报告也点名了 §8.3。**这五项都已于 2026-11-15 做完**，报告在 `docs/validations/`（04、05、07、10、11 号，逐项链接见 §17）。相关章节按结论改写，标“已验证 N”；没有定论的标“验证 N 后待定”，工作假设暂不变 |
| 事实依据 | [调研 04](../design/research/04-extension-frontend.md)、[调研 06](../design/research/06-ai-ops-mcp.md)、[调研 11](../design/research/11-gaps-and-conflicts.md)、[调研 12](../design/research/12-round-2.md)；[RFC 0001](0001-api-identity-authz.md)、[RFC 0002](0002-agent-tunnel-delivery.md)、[RFC 0004](0004-host-provider-cluster-lifecycle.md) 的现行文本；本文新核对的上游事实列在附录 A（2026-11-14 核对，会过时） |

**怎样读这份文档**

- 引用总体设计的章节写“总体设计 4.7”；引用其他 RFC 写“RFC 0001 §8.3”“RFC 0002 §7.3”；引用本文写“§5.3”。总体设计 11.1 的限时验证简写为“验证 7”“验证 10”等。文中的 RFC 3161、RFC 8785 等是 IETF 文档，不是本项目的 RFC。2026-12-06 的评审决定简写为“决定 H-n”（[评审记录](../validations/review-2026-12-06.md)）。
- 另外三份 RFC 是 RFC 0001（API、身份与授权模型）、RFC 0002（agent、隧道与下发）、RFC 0004（已有主机 provider 与集群生命周期），与本文同于 2026-12-06 定稿（决定 H-11）。本文把它们的做法当作前提时注明出处，如“按 RFC 0001 §6.5”，以它们的现行文本为准；本文要求它们改动或确认的地方，汇总在 §19 末尾的第二张表。与它们的分工见 §1。
- 术语沿用总体设计文首的术语表与 RFC 0001 的命名（`matr:` 前缀、`console` 与 `mcp` 两个通道、凭据类别、附加信息键），不另定义。网关只指 `matr-apiserver`；不带限定的 agent 只指 `matr-agent`。
- 每个小节标题后的标记说明把握程度，前三种的含义与 RFC 0001 相同：

| 标记 | 含义 |
|---|---|
| 【细化】 | 方向已由总体设计或 13.1 定下，本文只补细节，不改方向 |
| 【建议】 | 本文提出的方案，评审通过后生效 |
| 【待验证 N】 | 结论取决于验证 N。本文写出候选、事先定下的判定标准与工作假设；验证结束后两周内按结论改写（总体设计 11.5） |
| 【已验证 N】 | 验证 N 已按事先定下的标准给出结论，本节已按结论改写；原候选与判定标准保留在本节与 §17，供追溯 |
| 【验证 N 后待定】 | 验证 N 已做，但这一处没有定论（无法判定，或交评审、由某工作线决定）；工作假设暂不变，见 §17“验证后待定的事” |
| 【已定（决定 X-n）】 | 验证后留给人定的事，负责人已按决定单决定（[决定记录](../validations/decisions-2026-11-15.md)），本节已按决定改写；原候选、判定标准与验证结果保留。决定 T-n 见 [2026-12-06 的决定记录](../validations/decisions-2026-12-06.md)（负责人授权编排者按推荐定稿）。决定 H-n 见 2026-12-06 的[评审记录](../validations/review-2026-12-06.md)（负责人授权编排者代评审） |
| 【做法已定（决定 X-n），补测中】 | 做法已定，补测或原型还没做完；判定标准已在补测前写进本文，结论出来前工作假设不变 |
| 【已定（决定 X-n；补测 Sm）】 | 做法已定的事已按补测前写定的标准补测，结论写入本节（补测报告 Sm；补测之后留给人定的事见[决定记录 2026-11-18](../validations/decisions-2026-11-18.md) 的决定 S-n）；补测前写定的判定标准原样保留 |
| 【做法已定（决定 X-n），待补测】 | 2026-11-29 的目标没有赶上，补测或补跑还没做完，期限按决定 G-3；结论出来前工作假设不变 |
| 【候选】 | 不依赖 11.1 的验证，但本文给出两个以上的做法、事先定下的判定标准与工作假设，由原型或评审决定（与 RFC 0002 的用法相同） |
| 【建议】【细化】的定稿 | 2026-12-06 起，凡没有另注的，已按决定 H-1 采纳为定稿内容，标题里的标记不改。随决定改动的，改动处注“（决定 H-n）”；改的是方案本身的，另在该节首段末注“（决定 H-n：…）” |

- 文中的数值（大小、数量上限、有效期）都是初值，随本文定稿；要压测才能定的写明“待压测”，压测之前按初值实现（决定 H-8）。
- 负责人已确认的三十一项（总体设计 13.1）本文不改动。本文发现的总体设计的矛盾、歧义与缺口记在 §19，不直接改总体设计；§19 各条已于 2026-12-06 逐条定了，采纳的写入总体设计修订 7（决定 H-3）。

## 摘要

本文回答总体设计与 RFC 0001 里留给“扩展契约”RFC 的 34 个问题，以及跨文档核对时补入的两个（清单见 §2）。主要结论：

1. **包格式**。一个扩展的一个版本是一个 OCI 仓库里的一个 image index，`artifactType` 为 `application/vnd.matrspace.extension.v1`，下挂元数据、hub chart、agent chart、ui、声明式资源五类子制品；只对 index 的 digest 签名。镜像按 digest 列在元数据里，因而被顶层签名间接覆盖。解包与渲染有硬上限，在不持有控制器凭据的子进程里做（§3）。
2. **签名**。cosign v3 bundle 作为 index 的 referrer 存放；控制器用 sigstore-go 验签，离线环境用公钥或私有 CA，不依赖透明日志。信任根配置对象定名 `TrustRoot`；每个 Catalog 列出允许的签名者，签名者只能签它被允许的扩展名（§4）。每种动作是否重新验签、以什么时间为参照，列成一张表（§4.5）。签名在仓库间的存取按验证 10：发布与发现时 Referrers API 与回退标签两种都用（有 API 就用 API，没有就由客户端维护回退标签，发现时两种都读）；`matrctl ext mirror` 是受支持的镜像路径，受支持的目标仓库见 §4.6。
3. **发现与撤销**。Catalog 不枚举仓库，读一份由目录签名者签名的“目录索引”制品，版本再用标签列表补全；索引可以撤销单个版本，可以设最长有效时长防冻结（§5.1）。扩展名在一个 hub 内唯一，由集群级 `Installation` 的对象名保证（§3.8）。签名者被撤销后，凡携带用户身份的路径一律失败即关闭，只留工作负载与 CRD（§4.7）。
4. **生命周期**。安装的每一步幂等、可重入；升级先 hub 侧后成员集群侧，回滚反过来；依赖的版本全局解析、是否就绪逐集群判定；按集群覆盖配置只按平台管理员设置的标签匹配；断连集群不阻塞删除，但升级时落在兼容窗口之外的集群默认阻断升级（§5）。hub 这个集群默认不作为成员集群侧的目标，选中它要显式打开，并按 hub 侧的规则再核一遍（§5.12）。hub 从旧快照恢复后，扩展子系统暂停，经人确认才放行（§5.13）。
5. **后端权限**。申明写在元数据里，摘要只由元数据算出，安装时由管理员按摘要批准；强制分三道：渲染结果在 Helm 4 的 post-renderer 里逐对象核对；按 Installation 的安装身份去应用，让 RBAC 的防提权检查成为强制点；扩展命名空间的 Pod 安全级别、网络策略与准入策略管运行期（§7）。三道各自拦什么列成一张表。hub 侧另有一组更严的禁止项；成员集群侧，系统扩展与管理员明确允许的签名者可以申明“等同集群管理员”（受限档的纳管集群上另须本地放行），hub 侧不允许。扩展在 hub 上的 CRD 逐个声明风险等级，需要重新认证的写由内核编译进重新认证清单。1.0 内扩展不能创建 Bundle。
6. **APIRoute**。网关先规范化路径、按确定的算法匹配路由，转发时附带受众为该扩展的 60 秒 JWT；流式路由可以在流开着时续期。回调只在网关的内部监听端口受理，要同时出示这枚凭据与扩展工作负载的投射令牌。回调身份按验证 5 取 hub 与成员集群各用“每个扩展一对”的 impersonator，默认不授予任何权限，上限是扩展声明的回调范围；申明回调范围的扩展数上限按决定 D-4 取临时值 20，待参考环境重测（做法已定，决定 D-3，待补测）。`/ext` 在 1.0 只指向 hub 内的服务（§8）。
7. **前端插件 API**。插件 API 版本与 `@matrspace/sdk` 的主次版本一一对应；共享清单只有 React、ReactDOM、SDK、设计系统四项，插件一律不带回退副本；路由库不进插件 API，由 SDK 导出路由原语，宿主内部按验证 7 保留 TanStack Router。样式按验证 7 取第一条路，“只用宿主组件、令牌与局部 CSS”（§9）。
8. **声明式资源**。界面提示 `FormHint`、列定义 `ColumnSet` 为平台自有格式；看板 `Dashboard` 用平台自有的外壳包住钉版本的 Perses 看板定义；i18n 是静态文件，不进 etcd（§10）。
9. **ToolSet**。工具分“Kubernetes 操作模板”与“调用本扩展 APIRoute”两类执行体；管理员批准的摘要覆盖整个工具定义；令牌怎样选用已启用的工具集，按验证 11 的判定标准取目录搜索加按名调用（§11.3 候选 B）；按决定 E-3 不改路径保留“映射为令牌的权限范围”，B 定案；B 的 `matr.tools.call` 已按补测前写定的标准补测，五条都满足，§11.3 按 B 定稿（已定，决定 E-4；补测 S3；决定 S-2）；只读令牌下 `matr.tools.search` 的结果隐去写工具，判断与 `matr.tools.call` 执行前对工具集、权限点、权限范围与凭据类别的检查同一套规则，过滤不替代 `matr.tools.call` 的逐次检查（已定，决定 T-3（2026-12-06）；§11.3）。
10. **交付形态**。系统扩展在没有实例时可以卸载，有实例（自建集群、未报废的主机等，清单见 RFC 0004 §17.7）时拒绝卸载；阶段一装下的 release 从现在起按未来扩展的名字与按侧固定的 release 名安装，阶段二由 Installation 以“接管”方式升级（§12）。
11. **1.0 不开放的**：扩展创建 Bundle；扩展自带准入策略；`/ext` 指向成员集群；扩展之间以用户身份互相调用。

没有结论、只有候选的部分汇总在 §17；留给评审决定的问题在 §18，2026-12-06 已逐条答复（决定 H-2）。

---

## 1. 范围

**在范围内**：扩展包与元数据的格式；签名、信任根与校验点；Catalog、Extension、ExtensionVersion、Installation 的字段、状态与安装、升级、回滚、卸载的语义；信任级别；后端权限申明的格式与强制；APIRoute 的身份、授权与回调；前端插件 API；界面提示、列定义、看板与 i18n 的形态；ToolSet 的声明、执行与发现；系统扩展与阶段一组件的接管；扩展点总表；`matrctl ext` 的开发体验；extension 组的资源名。

**不在范围内**，只在交界处写明约束：

| 事项 | 归属 | 本文与它的交界 |
|---|---|---|
| 扩展身份凭据的密钥用途、有效期、声明名与换发例外；`/ext` 访问检查的形状；网关的 URL 空间、通道表与访问检查清单；网关自身的权限表与失守后果；hub 上的命名空间清单；mcp 通道对资源的开放范围与权限范围的词表；重新认证清单与质询机制 | RFC 0001 | 本文定凭据的签发方、其余声明与校验库（§8.3、§8.4）、回调怎样确认调用方（§8.6）、权限点的写法（§8.5）；本文提议增补的静态资源路径与网关内部监听端口（§9.5、§8.6）、网关为扩展子系统要的权限（§8.6、§8.7、§9.5）、扩展 CRD 怎样进重新认证清单（§7.2）、新增资源与命名空间（§15），RFC 0001 已分别并入它的 §4.1 与 §3.2、§9.1、§6.10、§12.3 与 §14 |
| Bundle 与 BundleDeployment 的字段与协议；agent 怎样应用、怎样上报；agent 在成员集群里的身份、档位与权限底线；证书层级、PKI 归档与根 CA 更换；隧道；单集群模式的宿主进程；hub 纪元、恢复流程与重放工具 | RFC 0002 | 本文列出扩展对 Bundle 的要求与 Installation 到 Bundle 的映射（§5.4）、成员集群侧安装身份与回调身份的需求（§7.5、§8.7）、扩展服务中间 CA 的需求（§8.2）、断连集群的语义（§5.11）、hub 作为成员集群侧目标时的规则（§5.12）、恢复后扩展子系统的暂停与要并入重放清单的条目（§5.13）；列定义在哪一侧求值归 RFC 0002，按其 §10.4 在 agent 一侧（§10.3）。按 RFC 0002 §7.3，扩展的成员集群侧权限从已验签的元数据里读，不从 hub 写的对象里读；本文据此取候选 L（§4.4，决定 H-2） |
| 系统扩展（Cluster API 与已有主机 provider）的组件拆分、版本、实例清单与权限例外清单；hub 引导流程（含用 Helm 装的 hub）；集群模板及其组件清单、存储驱动健康检查声明的格式；UpgradePlan 等生命周期资源的字段 | RFC 0004 | 本文定系统扩展的卸载规则与例外机制（§12.1、§12.2），并要求阶段一的引导流程按未来扩展的名字与 release 名安装（§12.3） |
| 可观测扩展自身的设计（存储位置、写入路径、通知通道配置） | 可观测扩展设计 | 看板的外壳与数据源规则（§10.4） |
| 助手扩展、AI 算力套件、应用交付扩展自身的设计 | 各扩展设计 | 它们须满足本文的契约；助手类扩展的取数限制见 §7.2 |

---

## 2. 待答问题清单

下表由全文搜索得到：总体设计里“扩展契约 RFC”“在扩展契约 RFC 里定”“由扩展契约 RFC 定”等说法，11.5 的 RFC 表与第 14 节第 2 项对本文范围的说明，以及 RFC 0001 写明“归扩展契约 RFC”的各处。去重后 34 个问题。“状态”一列：**已答**指本文给出方案；**候选**指结论取决于验证、原型或另一份 RFC，本文给候选、判定标准与工作假设。

| # | 问题 | 出处 | 本文 | 状态 |
|---|---|---|---|---|
| Q1 | 扩展包的具体格式：OCI index 的结构，各子制品的 `artifactType` 与媒体类型 | 4.7、11.1 第 10 项 | §3.1、§3.2 | 已答；仓库存取已验证 10 |
| Q2 | 元数据清单的 schema：依赖、宿主 API 兼容范围、权限、镜像清单、外部状态依赖 | 4.7、第 2 节原则 2 | §3.3–§3.7 | 已答 |
| Q3 | “宿主 API”分开声明的四项 | 4.7 | §3.4 | 已答 |
| Q4 | 签名存在哪里（Referrers API 还是回退标签）、同步做法、受支持的目标仓库清单 | 4.7、11.1 第 10 项、11.5 | §4.6、§17 | 已答（验证 10） |
| Q5 | 信任根配置对象的名称与字段 | 4.7、第 6 节 | §4.2 | 已答 |
| Q6 | Catalog 怎样发现仓库里有哪些扩展（不假设仓库提供枚举接口） | 4.7 | §5.1 | 已答 |
| Q7 | 扩展名的全局唯一性 | 4.7 | §3.8 | 已答 |
| Q8 | 升级顺序 | 4.7 | §5.6 | 已答 |
| Q9 | 按集群覆盖配置 | 4.7 | §5.9 | 已答 |
| Q10 | 依赖是全局解析还是逐集群解析 | 4.7 | §5.10 | 已答 |
| Q11 | 系统扩展能否卸载 | 3.2 | §12.2 | 已答；实例清单与扩展的拆分见 RFC 0004 §17.7 |
| Q12 | 阶段一的内置 Bundle 与引导流程装下的 release，阶段二怎样由 Installation 接管 | 3.2、4.5、11.5 | §12.3 | 已答；引导流程按约束安装见 RFC 0004 §17.2 第 7、8 步，成员集群侧的内置 Bundle 见 RFC 0002 §6.2、§6.3 |
| Q13 | 一方扩展并入基础包，还是各自成为可选包 | 4.10 | §12.4 | 已答 |
| Q14 | 后端权限申明的格式与强制方式（含助手取数路径由权限申明保证） | 4.7、第 14 节第 4 项；RFC 0001 §6.5 | §7 | 已答；调研结论见 §7.1 |
| Q15 | agent 应用扩展组件时的收窄手段：每个 Installation 的专用安装身份；agent 独立验签 | 4.4 | §7.5、§4.4 | 已答：安装身份见 §7.5；成员集群侧安装身份的 RBAC 由 agent 从已验签的元数据本地编译，agent 独立验签（§4.4 候选 L，已定，决定 H-2） |
| Q16 | 扩展身份凭据的格式与校验库；扩展后端怎样取公钥集、信任锚是什么 | 4.7；RFC 0001 §6.1、§7.3 | §8.3、§8.4 | 已答 |
| Q17 | 回调时网关怎样确认调用方就是该扩展 | 4.7 | §8.6 | 已答 |
| Q18 | 路由到权限点的声明方式 | 4.7；RFC 0001 §11.4 | §8.5 | 已答 |
| Q19 | 扩展回调在成员集群用什么身份执行（每个扩展一个，还是共用一个）、默认授予什么 | 4.2 | §8.7 | 已答（验证 5，候选 A）；扩展数上限取临时值 20（决定 D-4），待参考环境重测（做法已定，决定 D-3，待补测） |
| Q20 | hub 侧的扩展回调用哪个 impersonator 身份 | 4.2 | §8.7 | 已答（验证 5，候选 A） |
| Q21 | `/ext` 能否指向成员集群内的服务 | 3.3、4.7 | §8.8 | 已答（1.0 不允许） |
| Q22 | 扩展在 hub 上声明的 CRD 组怎样进入 `/apis` 白名单与 hub 侧 impersonator 的授权 | 4.1；RFC 0001 §4.1、§9.2 | §5.5 第 10 步 | 已答 |
| Q23 | 路由的选型（路由属于版本化插件 API） | 4.8 | §9.6 | 路由库移出插件 API 已答；宿主内部保留 TanStack Router，已验证 7 |
| Q24 | 哪些包进入共享清单；SDK 版本与插件 API 版本怎样对应；类型怎样分发 | 4.8、11.1 第 7 项 | §9.1–§9.3 | 已答；类型分发待 Windows 补测（做法已定，决定 E-5，待补测） |
| Q25 | 插件样式两条路各自的含义；验证 7 的取舍标准 | 4.8、11.1 第 7 项 | §9.7、§17 | 已答（验证 7，第一条路） |
| Q26 | 界面提示与列定义的名称与字段 | 4.7、4.8、第 6 节 | §10.2、§10.3 | 已答；列在 agent 一侧求值（RFC 0002 §10.4） |
| Q27 | 看板用平台自有格式，还是直接采用 Perses 的定义 | 4.7、第 6 节 | §10.4 | 已答 |
| Q28 | ToolSet 的“加载”机制：目录搜索加按名调用，还是把工具集映射为令牌的权限范围 | 4.9 A；RFC 0001 §1 | §11.3 | 已答（验证 11，候选 B）；不改路径保留 A，已定（决定 E-3）；B 的 `matr.tools.call` 已补测，五条都满足，§11.3 按 B 定稿（已定，决定 E-4；补测 S3；决定 S-2） |
| Q29 | 扩展把自己的资源并入 MCP 路径读清单时受什么约束 | RFC 0001 §12.1 | §11.4 | 已答 |
| Q30 | 独立源 iframe 层可用的扩展点、消息桥接口、“独立源”的实现、是否要求额外主机名 | 4.7 | §6.2 | 1.0 之后；本文只写边界 |
| Q31 | ToolSet 的声明格式；两类执行体的约束细节 | 4.7、4.9 A | §11.1、§11.2 | 已答 |
| Q32 | 扩展点总表每一项是对第三方开放的进程外契约，还是只由一方编译进内核 | 4.7 | §13 | 已答 |
| Q33 | extension 组要补进第 6 节的资源名 | 第 6 节 | §15 | 已答 |
| Q34 | 弃用策略在延长维护分支开出之前以什么为周期单位 | 4.7、1.8、13.1 第 20 项 | §9.8 | 已答 |
| Q35 | 扩展自带的 CRD 怎样声明风险等级、怎样进入重新认证清单 | RFC 0001 §6.10 | §7.2 | 已答（跨文档核对时补入） |
| Q36 | 扩展怎样声明可以进入租户内容的对象；集群级的租户对象交给谁 | RFC 0002 §6.5、§7.1 | §3.3 | 已答（跨文档核对时补入） |

Q35、Q36 是四份 RFC 跨文档核对时发现、三份都以为对方会写的两处，按裁定由本文回答。第 6 节“名称未定的资源”表里归本文的三行（信任根配置、界面提示与列定义、看板定义）由 Q5、Q26、Q27 覆盖，汇总在 §15；2026-12-06 已并入第 6 节主表（总体设计修订 7，决定 H-7）。总体设计 4.7 写明“后端权限申明格式的调研在 RFC 定稿前完成，A 线负责”，本文 §7.1 给出这次调研的结论，余项列在 §7.8。余项不是定稿的前提，时点见 §7.8（决定 H-8）。

---

## 3. 扩展包格式

### 3.1 仓库与顶层 index【建议】（Q1）

- 一个扩展占一个 OCI 仓库，路径为 `<目录前缀>/<扩展名>`；一个版本是这个仓库里的一个 image index，标签等于版本号（§3.8）。
- 顶层 index 的 `artifactType` 为 `application/vnd.matrspace.extension.v1`。OCI image-spec v1.1 允许 index 带 `artifactType`，也允许 index 的每个子项带 `artifactType`（附录 A 第 6 条）。
- 子项都是同一仓库里的 image manifest。index 的 `annotations` 带扩展名与版本，供人工排查；控制器以元数据子制品里的值为准。
- **只对顶层 index 的 digest 签名和校验**（总体设计 4.7）。子项按 digest 引用，元数据里的镜像也按 digest 列出，所以一枚签名覆盖整个包。
- 控制器与 agent 用自己的 OCI 客户端按 digest 取子制品，校验后交给 Helm SDK 从内存加载（Helm v4.3.2 的 chart 加载器接受 `io.Reader`，附录 A 第 8 条）。“hub chart 可被 helm 直接拉取”是给人排障用的性质，不在控制器的关键路径上。按验证 10：按子项 digest 拉取时成立，Helm 不核对 chart 名与仓库路径；按版本标签（指向 index）拉取时 Helm v4.3.2 不报错，但结果不确定，是两个 chart 之一，同一仓库多次拉取两种都会出现，所以排障文档只写按 digest 的用法（验证 10）。

媒体类型使用 `vnd.matrspace` 树。商标检索完成前 API 组名与 Go module 路径不对外发布（总体设计 13.2 第 2 项），这些媒体类型同样适用这条限制。

### 3.2 子制品【建议】（Q1）

| 子制品 | 子项 `artifactType` | 层的媒体类型 | 是否必需 | 内容 |
|---|---|---|---|---|
| 元数据 | `application/vnd.matrspace.extension.metadata.v1` | `application/vnd.matrspace.extension.metadata.v1+yaml`，一层 | 必需 | `extension.yaml`（§3.3） |
| hub chart | `application/vnd.cncf.helm.config.v1+json`（即 chart manifest 的 config 类型） | Helm 标准的 chart 层，可选 `.prov` 层 | 可选 | 装在 hub 的 Helm chart |
| agent chart | 同上 | 同上 | 可选 | 装在成员集群的 Helm chart |
| ui | `application/vnd.matrspace.extension.ui.v1` | `application/vnd.matrspace.extension.ui.v1.tar+gzip`，一层 | 可选 | 前端远程模块与 `plugin.json`（§9.4） |
| 声明式资源 | `application/vnd.matrspace.extension.resources.v1` | `application/vnd.matrspace.extension.resources.v1.tar+gzip`，一层 | 可选 | CRD、RoleTemplate、ToolSet、FormHint、ColumnSet、Dashboard 的 YAML；`i18n/` 目录 |

- 两个 chart 用子项上的注解 `com.matrspace.extension.part`（取值 `metadata`、`hub-chart`、`agent-chart`、`ui`、`resources`）区分；五类子制品都带这个注解，控制器按注解取用，不靠顺序。
- Helm chart 的 config 与层的媒体类型沿用 Helm 定义的值（附录 A 第 8 条）。chart 的 `version` 必须等于扩展版本，由 `matrctl ext build` 写入。
- **chart 渲染结果里不得出现 CRD**。CRD 只放在声明式资源里，由控制器与 agent 以 server-side apply 先于 chart 安装（总体设计 4.7）。包装上游 chart 时，`matrctl ext build` 把上游 `crds/` 目录与模板里渲染出的 CRD 移到声明式资源里，安装时 Helm 用 `SkipCRDs`（附录 A 第 8 条）；渲染结果里仍有 CRD 的，安装被拒绝（§7.3）。
- 签名是 index 的 referrer，不是子项（§4.1）。

**包的硬上限**（初值）。包内容由持有 `escalate` 与 `bind` 的扩展控制器解析（§7.5），被篡改或恶意的包可能借解析与渲染攻击控制器本身，所以：

| 项 | 上限或规则 | 超出时 |
|---|---|---|
| 每层大小 | 压缩后 64 MiB，解压后 256 MiB | ExtensionVersion 置 `Verified=False`，写明原因 |
| 文件数 | 每层 5,000 个 | 同上 |
| 文件类型与路径 | 只允许普通文件与目录；路径必须是相对路径，不含 `..`；不允许符号链接、硬链接与设备文件 | 同上 |
| YAML | 不接受别名与锚点；单个文档至多 1 MiB | 同上 |
| values schema | 只允许包内引用（`$ref` 只能指向同一 chart 内的文件）。Helm v4.3.2 校验 values schema 时会解析 `file`、`http`、`https`、`urn` 四种地址（附录 A 第 21 条），所以控制器调用 Helm 时设 `SkipSchemaValidation`，由自己的校验代码只按包内引用校验 | 同上 |
| 元数据 | 严格解码，未知字段即拒绝（§3.3） | 同上 |

**在哪里解析与渲染**。解包、解析与客户端渲染（§5.5 第 3 步）放在一个子进程里，它不持有任何集群凭据，设 CPU、内存与 60 秒时限（初值），只向主进程输出对象列表；核对在主进程里做。真正的 Helm 动作（§5.5 第 8 步）放在另一个子进程里，它只持有该 Installation 的安装身份令牌（§7.5），不持有控制器自己的凭据。子进程即使被包的内容攻破，能做的也不超出安装身份，而安装身份的权限由 apiserver 按申明强制（§7.3 第二道）。

### 3.3 元数据清单【建议】（Q2）

`extension.yaml` 是一个带版本的对象，`apiVersion: extension.matrspace.com/v1alpha1`，`kind: ExtensionManifest`。它不安装到集群里，只是包内文件；控制器把需要的字段抄进 ExtensionVersion 与 Installation 的状态。完整示例见附录 B.2。

| 字段 | 内容 | 校验 |
|---|---|---|
| `name`、`version` | 扩展名与版本 | §3.8；与仓库路径、标签、index 注解一致 |
| `displayName`、`description` | 中英两种文字 | 必填 |
| `publisher` | 发布者名称、网址、联系方式 | 展示用，不参与信任判定 |
| `license` | SPDX 表达式 | 必填；进许可证清单（总体设计 10.6） |
| `host` | 宿主 API 兼容范围（§3.4） | 安装与升级时校验 |
| `dependencies`、`conflicts` | §3.5 | 同上 |
| `apiGroups` | 本扩展拥有的 API 组 | §7.2、§7.3 的 CRD 归属 |
| `components` | hub 与成员集群侧组件的命名空间（默认是扩展命名空间）、values 的 JSON Schema、平台注入的 values 键。release 名不由包决定，按侧固定（§5.12） | §5.4、§5.9 |
| `crds` | 每个 CRD 的名字、组、落点（`hub`、`cluster` 或 `both`）、遇到已有同名 CRD 时的处理 `onExisting`、各版本的使用区间（§7.3）；落点含 hub 的，另写风险等级 `risk` 与需要重新认证的行 `reauth[]`（§7.2）；落点含 `cluster` 的，可以置 `queryCache`（布尔，默认假，见下） | §7.3；`risk` 必填；`queryCache` 计入权限摘要 |
| `permissions` | 后端权限申明（§7.2），按 `hub` 与 `cluster` 两侧分写 | 安装时展示并按摘要批准 |
| `tenantResources` | 允许平台的租户控制器渲染进环境命名空间的命名空间级种类：组、版本、kind 与该版本 schema 的摘要；`render: true` 的项另带对象模板 `template`（见下） | 计入权限摘要（含 `template`） |
| `crossNamespaceRefs` | 租户可写的 CRD 里允许跨命名空间引用的字段（§7.7） | 计入权限摘要 |
| `images` | 镜像清单（§3.6） | 渲染结果逐个核对 |
| `externalState` | 外部状态依赖（§3.7） | 安装时展示 |
| `apiRoutes`、`callbacks` | 路由（§8.1）与回调范围（§8.7） | 生成 APIRoute 与回调身份的规则；计入权限摘要 |
| `ui` | 是否带 ui 子制品、插件 API 范围 | 与 `host.pluginAPI` 一致 |
| `toolsets` | 本包带的 ToolSet 名字列表 | 与声明式资源里的对象一致 |
| `identity` | 是否需要一个机密客户端（OAuthClient）、它的 `allowedScopes`、是否申请令牌交换 | 助手类扩展用（按 RFC 0001 §6.5）；计入权限摘要；登记方式见下 |
| `upgrade` | `from`：允许从哪些版本升级上来（semver 范围，默认是上一个次版本） | §5.6 |

- 元数据里**不出现**“是不是系统扩展”。系统扩展由内核的版本清单认定（§12.1），不由包自报。
- **严格解码**。控制器与 `matrctl` 解码 `ExtensionManifest` 时，遇到不认识的字段即拒绝，ExtensionVersion 置 `Verified=False` 并写明字段名。理由：旧控制器若忽略新版本包里的新权限字段，就等于没经批准就放行。
- **清单版本的演进**。一个平台版本接受两个清单 `apiVersion`：当前的与上一个。清单的 `apiVersion` 随 extension 组的 API 版本演进：v0.6 只有 `v1alpha1`；1.0 起核心组升 `v1beta1`（总体设计第 6 节），清单同时接受 `v1alpha1` 与 `v1beta1`，下一个次版本起只接受 `v1beta1`。字段只在新的 `apiVersion` 里增加。
- **`identity` 的登记**。申明了 `identity.oauthClient` 的扩展，由扩展控制器在 §5.5 第 6 步创建一个 OAuthClient，名为 `ext-<扩展名>`，与该 Installation 绑定；客户端密钥写进扩展命名空间的 Secret `matr-oauth-client`，只挂给申明里点名的 ServiceAccount 所在的 Pod。`spec.tokenExchange.enabled` 只在已批准的权限摘要覆盖了 `identity` 一段时才置为真（按 RFC 0001 §6.5 第 1 步的“平台管理员在安装界面确认后”）。创建 OAuthClient 在 RFC 0001 §6.10 的重新认证清单内：这个动作发生在管理员以重新认证提交的批准之后，控制器以自身身份执行，不经网关。客户端密钥是 hub 上保存的凭据（§19 第 6 条）。卸载时删除客户端与 Secret。
- **`crds[].queryCache`**（裁定 U0002-5；RFC 0002 §10.2 引用这个字段，格式归本文）。布尔，默认假。只能对落点为 `cluster` 或 `both` 的本扩展 CRD 置真，表示请求把该资源加进 agent 的常驻缓存清单（RFC 0002 §10.1、§10.2），以便按列定义任意排序与过滤（§10.3）。它计入权限摘要（§7.2）：置真等于让 agent 的缓存身份去读这类资源的全部对象，安装界面列出“agent 的缓存身份将读取这些资源”。落点只有 `hub` 的项置真，`matrctl ext build` 与控制器同步时都拒绝。
- **`tenantResources` 与租户内容**（Q36）。总体设计 4.3 的租户内容由 A 线的租户控制器渲染（渲染规则归 RFC 0001 §10.6），承载与成员集群一侧的权限归 RFC 0002（§6.5、§7.1）。扩展要让自己的命名空间级对象（例如算力套件的 LocalQueue）随环境命名空间下发，只能在这里声明：
  - 每项写组、版本、kind、`render`（真：租户控制器可以把它渲染进环境命名空间；假：只供本扩展 RoleTemplate 的成员集群规则授权，不渲染）与该版本 schema 的摘要（租户控制器渲染时按它校验，schema 变了摘要随之变，要重新批准）；`render: true` 的另写对象模板 `template`（下一条）。
  - **对象模板 `template`**（跨 RFC 的工作裁定 U0001-5，§18 第 24 条）。“对象怎样声明”归本文，“对象怎样渲染”归 RFC 0001 §10.6：渲染的时机、每个环境命名空间生成几个对象、替换变量后的校验、在租户分片里的落点与字节预算、升级与删除都以它为准。规则：
    1. `render: true` 的项必须带 `template`，`render: false` 的项不得带。
    2. `template` 是一个对象骨架，只能有 `metadata.name`、`metadata.labels` 与 `spec`。`apiVersion` 与 `kind` 取自本项的组、版本、kind，不写在模板里。不得写 `namespace`、`ownerReferences`、`annotations`、`status`。
    3. 标签键只能以本扩展 `apiGroups` 里的组作前缀，不得带平台保留的标签与前缀（`matrspace.com/*`、`*.matrspace.com/*`）。所以组名以 `.matrspace.com` 结尾的一方扩展，模板里不能带标签。这一后果已接受，不为一方扩展开例外；一方扩展确需在模板里带标签时，另起本节的修订（决定 H-2）。
    4. 字符串值里可以出现五个变量：`$(workspace)`（企业空间名）、`$(project)`（项目名）、`$(environment)`（环境名）、`$(namespace)`（环境命名空间名）、`$(cluster)`（平台 Cluster 名）。平台按字面替换，不支持表达式；其余 `$(...)` 一律拒绝。
    5. 替换后的对象必须通过该项 schema 摘要所指 schema 的校验。
    6. `template` 计入权限摘要：§7.2“规范化与摘要”第 2 点的 `tenantResources` 原样包含它，改模板要重新批准。

    `matrctl ext build` 与控制器同步时都核对以上各条。示例见附录 B.2 末。渲染出的对象进租户分片，由 `matr-applier-tenant` 应用，受 RFC 0002 §7.2 护栏 1 约束。
  - 只能是本扩展 `crds` 里落点含成员集群、作用域为命名空间的种类。不能是核心组与 Kubernetes 自带的种类。
  - 计入权限摘要（§7.2）。`matr-installer` 依据已验签的元数据里的这一段，生成该集群租户上限的扩展部分（RFC 0002 §7.1 的带上限聚合标签的 ClusterRole），全部条目都进上限；RFC 0002 §7.2 护栏 1 放行的“扩展经元数据声明进租户内容的命名空间级对象”只指其中 `render: true` 的种类。
  - RoleTemplate 的成员集群规则引用本扩展的命名空间级资源时，这些资源也必须列在这里（`render: false` 即可）。否则租户应用身份不持有它们，按防提权规则下发不了含它们的角色（RFC 0002 §7.1）；`matrctl ext build` 与控制器同步时直接拒绝。
  - **集群级的租户对象一律不进租户内容**。例如总体设计 4.3 里 Workspace 在每个集群对应的 Kueue ClusterQueue，由扩展自己落地：算力套件扩展按 hub 上 `WorkspaceQuota` 的份额在成员集群上落地，经安装身份（RFC 0002 §6.5 的写法）或成员集群侧控制器（以自身申明的权限创建）；具体做法随算力套件的设计写定（决定 H-8，跟进项）。

### 3.4 宿主 API 兼容范围【细化】（Q3）

总体设计 4.7 要求至少分开声明四项。本文定为五项，前四项照总体设计，第五项是补充：

| 键 | 含义 | 什么时候必填 | 校验方式 | 不满足时 |
|---|---|---|---|---|
| `host.pluginAPI` | 前端插件 API 的 semver 范围（§9.1） | 带 ui 子制品时 | 与宿主宣告的插件 API 版本比对 | 拒绝安装或升级 |
| `host.platformAPIs` | 所用平台 API 组与版本的列表，例如 `tenant.matrspace.com/v1alpha1` | 回调或前端用到平台 API 时 | 核对 hub 上这些组与版本是否在提供 | 拒绝 |
| `host.agentContract` | Bundle 与 agent 的契约版本范围（版本号由 RFC 0002 定义） | 带 agent chart 时 | 逐集群核对 agent 上报的契约版本 | 不满足的集群跳过，在 Installation 状态里报告。**这扩大了总体设计 4.7 的例外**，见下 |
| `host.kubernetes.cluster` | 成员集群的 Kubernetes 版本范围 | 带 agent chart 时 | 逐集群核对 | 同上（总体设计 4.7 的例外） |
| `host.kubernetes.hub` | hub 的 Kubernetes 版本范围（补充项） | 带 hub chart 且依赖特定版本时 | 核对 hub | 拒绝 |

- 不声明内核版本号。兼容性只按这五项判定，这样内核升级只要不改这五项，扩展不必重新发布。
- 总体设计 4.7 原写的是“宿主 API 不兼容即拒绝，例外只有成员集群的 Kubernetes 版本范围”。本文把 `agentContract` 也改为逐集群跳过。理由：agent 的版本按集群各自升级，一个集群的 agent 落后就拒绝整个 Installation，等于让最慢的集群挡住全部集群；按 RFC 0002 §6.1，契约范围之外的 agent 本来就只接受自己的升级、暂停其余下发，逐集群跳过与它一致。这是一处设计取舍，列入 §19 第 33 条，已写入总体设计修订 7（决定 H-3）。
- `agentContract` 与 `kubernetes.cluster` 的逐集群判定用 agent 上报的版本。agent 上报的信息只进 status、不参与涉及授权的选择（总体设计 4.4）；这里的判定只决定“往不往这个集群装”，不扩大任何权限，所以可以用上报值。
- 内核升级前的预检（总体设计 10.3）按同一套规则，列出与目标版本不兼容的已装扩展。

### 3.5 依赖与冲突【建议】（Q2）

```yaml
dependencies:
- name: observability        # 另一个扩展的名字
  version: ">=0.6.0 <0.7.0"
  side: cluster              # hub | cluster | both：依赖它的哪一侧
  optional: false
  trustRoot: matrspace       # 可选：被依赖方必须出自哪个 TrustRoot
conflicts:
- name: legacy-gitops
```

- 依赖按扩展名指认。扩展名在一个 hub 内唯一（§3.8），所以不需要写来源 Catalog。
- **依赖也看签名者**。扩展名只在一个 hub 内唯一，跨生态靠约定，所以只按名字匹配时，第三方签名的同名包也能满足依赖。规则：写了 `trustRoot` 的，被依赖方的已装版本必须由该 TrustRoot 签名；没写的，被依赖方必须与依赖方出自同一个 TrustRoot，或出自 `matrspace`。不满足即 `DependenciesSatisfied=False`，原因写明签名者不符。
- **不自动安装缺失的依赖**。缺失时 Installation 停在 `DependenciesSatisfied=False`，控制台给出要先装什么。OLM v1 同样不自动安装缺失的依赖，理由是让管理员知情、结果可预测（附录 A 第 12 条）。
- 解析范围见 §5.10。
- 卸载一个扩展前，检查是否有已装扩展依赖它；有则拒绝，`optional: true` 的依赖除外。被依赖方处于 `Uninstalling` 时，新的依赖方置 `DependenciesSatisfied=False`，不开始安装（§5.8）。

### 3.6 镜像清单与仓库前缀【建议】（Q2）

```yaml
images:
- ref: ghcr.io/example/widget-controller:v1.4.2   # chart 渲染结果里出现的写法
  digest: sha256:…
  side: hub                                       # hub | cluster
- ref: registry.example.com/example/widget-agent:v1.4.2
  digest: sha256:…
  side: cluster
  runtime: true      # 不出现在渲染结果里，由 operator 在运行期创建的工作负载使用
- ref: registry.example.com/example/widget-exporter:v1.4.2
  digest: sha256:…
  side: cluster
  locations:         # 出现在自定义资源里的镜像：在哪里、以什么格式写
  - {group: widgets.example.com, kind: WidgetStack, path: /spec/exporter/image, format: reference}
  - {group: widgets.example.com, kind: WidgetStack, fields: {repository: /spec/sidecar/repository, tag: /spec/sidecar/tag}, format: split}
```

- **按 digest 固定**。安装时渲染结果里的每个容器镜像（`containers`、`initContainers`、`ephemeralContainers`，以及工作负载模板里的同名字段），以及 `locations[]` 声明的位置，都必须能在清单里找到：要么写法与某个 `ref` 相同，要么 digest 相同。找不到即拒绝（§7.3）。
- **仓库前缀**。总体设计 4.7 原写“由平台在安装时用统一的 values 注入，digest 不变”。本文分两步（已写入总体设计修订 7，决定 H-3）：
  1. 平台注入 values `matrspace.imageRegistry`（hub 侧取 hub 内置仓库或用户自带仓库的地址；成员集群侧逐集群取该集群在 Cluster 上声明的仓库地址，总体设计 4.10）。为本平台编写的 chart 用它拼镜像地址。
  2. 在 post-renderer 里统一改写：清单里匹配上的镜像一律改写为 `<仓库地址>/<镜像路径>@<digest>`。包装上游 chart 时不要求上游支持统一的仓库覆盖。
- 改写后渲染结果里只剩 `@sha256:` 形式的镜像。这同时满足离线（总体设计 1.5 第 7 条）与已发布版本不可撤回（4.10）。
- **自定义资源里的镜像**。包装 operator 的扩展常把镜像写在自定义资源里，字段名各不相同，有的把仓库、名字、标签分开写。这类镜像在 `locations[]` 里声明组、kind 与位置（JSON Pointer），格式二选一：
  - `reference`：完整引用。post-renderer 按它核对，并照常改写为 `@digest` 形式。
  - `split`：仓库、名字、标签分字段写。能改写成 digest 的（operator 接受在标签字段里写 `@sha256:…`，由发布者在 `matrctl ext build` 时声明），照常改写；不能的，只把仓库字段改写为 `<仓库地址>/<路径>`、保留原标签，安装界面把它列为“镜像未钉 digest”，并且它不在 §7.3 可选镜像策略的覆盖范围内。
  - 渲染结果里出现形似镜像引用、却没有声明位置的字符串，`matrctl ext build` 给出告警。
- `runtime: true` 的镜像只用于镜像同步（`matrctl` 按清单把它们一起搬进离线仓库）。它们不出现在渲染结果里，控制器核对不到；成员集群侧的补救是 §7.3 第三道里的可选镜像策略。
- `matrctl ext build` 把上游 chart 里的标签解析成 digest 写进清单，发布后清单不可改。

### 3.7 外部状态依赖【建议】（Q2）

总体设计第 2 节原则 2：需要数据库的组件只能以扩展形态存在，并在扩展清单里声明外部状态依赖。

```yaml
externalState:
- name: catalog-db
  type: postgresql           # postgresql | mysql | redis | objectStorage | persistentVolume | other
  side: hub
  provision: userProvided    # userProvided：用户提供连接信息；bundled：随 chart 部署在扩展命名空间里
  required: true
  connection:
    secretValue: matrspace.externalState.catalog-db.secretName   # 用户 Secret 的名字经这个 values 键注入
  backup: 由用户负责
```

- 安装界面列出全部外部状态依赖，`bundled` 的另外列出它占用的 PVC 与存储类。
- **平台不备份扩展的外部状态**。hub 的备份集（总体设计 4.6）只含 etcd 快照与平台自身的文件；`bundled` 的数据卷不在其中。这一点写进扩展开发文档与运维文档。
- 连接信息只经 Secret 引用注入，不进 Installation 的 `spec.values`（values 会出现在状态里，成员集群侧的 values 还会随下发落到每个目标集群，§5.9）。
- `side: hub` 的连接 Secret 由管理员在 hub 的扩展命名空间里创建，或经 Installation 的 `valuesFrom` 引用。
- `side: cluster` 的连接 Secret 不经 `valuesFrom`：平台不把 hub 上的 Secret 复制给全部目标集群（§5.9）。做法二选一：该集群的管理员带外在扩展命名空间里创建；或在 Installation 的 `secretsFrom[]` 里按集群点名，由平台作为单独的 Secret 只发给点名的集群（§5.9）。`secretsFrom` 的承载见 RFC 0002 §6.2、§6.3。缺失时 Installation 按集群报告“缺少外部状态的连接 Secret”，该集群不装。

### 3.8 扩展名与版本号【建议】（Q7）

**扩展名**

- DNS-1123 标签，2–40 个字符，小写字母、数字与连字符。上限取 40，是为了派生名字都放得下：命名空间 `matr-ext-<名>` 与 `matr-ext-<名>-cluster`（§5.12；命名空间上限 63）、虚拟权限点组 `<名>.ext.matrspace.com`（§8.5）、工具名 `<名>.<工具集>.<工具>`（MCP 建议工具名不超过 128 个字符，附录 A 第 16 条）。
- 保留名：`matr`、`core`、`kernel`、`platform`、`system`、`api`、`apis`、`oauth`、`console`、`plugins`、`ext`、`install`、`callback`、`shell`、`ui`，以及以 `matr` 开头的名字。`matr.` 是内核 MCP 工具的前缀（§11.1）。`shell` 是控制台外壳内置文字的 i18n 键前缀，扩展取这个名字，它的消息键就能覆盖外壳的内置文字；`ui` 预留给设计系统 `@matrspace/ui` 将来的内置文字（§10.5），现在还没有以 `ui.` 开头的键。扩展名一经安装不可改，保留名日后再加会让已装的同名扩展失效，所以现在一并保留（决定 H-5）。`install` 与 `callback` 是因为扩展命名空间 `matr-ext-<名>` 会与 hub 上的两个专用命名空间 `matr-ext-install`、`matr-ext-callback`（§7.5、§8.7）同形（裁定 U0003-9）。
- **扩展名不得以 `-cluster` 结尾**（裁定 U0003-9）。hub 这个集群作为成员集群侧的目标时，扩展 `x` 的成员集群侧命名空间是 `matr-ext-x-cluster`（§5.12），与名为 `x-cluster` 的扩展在 hub 侧的命名空间相同。
- 两个专用命名空间不改名，采用保留名：它们已在四份 RFC 里多处引用，改名牵动更大（跨 RFC 的工作裁定，§18 第 27 条）。`matrctl ext build` 与控制器同步时都拒绝保留名与以 `-cluster` 结尾的名字（ExtensionVersion 置 `Verified=False` 并写明原因）。
- **一方扩展名**（如 `observability`、`gitops`、集群生命周期各扩展）由内核的已签名版本清单（总体设计 4.10）列为保留名：只有 TrustRoot `matrspace` 签名的包能用它们（§4.3）。这样第三方签名的同名包占不了一方扩展的 `/ext/<名>` 路径与工具前缀。
- 扩展名同时是 `/ext/<名>` 的路径段、MCP 工具前缀、命名空间名的一部分，**一经安装不可改名**。改名等于另一个扩展。

**唯一性的范围是一个 hub**（总体设计 4.7 写“必须全局唯一”，本文把“全局”读作“同一个 hub 的全部集群与全部 Catalog”）：

- `Installation` 是集群级对象，对象名就是扩展名（§5.3）。etcd 保证同名对象至多一个，所以同一个 hub 里同名的扩展至多装一个。
- 不同 Catalog 可以各有一个同名扩展，它们都会出现在目录里（Extension 对象名带 Catalog 前缀，§5.2），但只能装其中一个；Installation 钉住来源 Catalog，不自动互相替代（总体设计 4.7）。
- 跨 hub、跨生态的唯一性靠约定，加上签名者与扩展名的绑定：第三方扩展名建议以厂商短名开头（如 `acme-backup`）；一个签名者只能签它被允许的扩展名（§4.3）；一方扩展名只能由 `matrspace` 签名（上文）。以 `.matrspace.com` 结尾的 API 组只允许由项目方签名的包拥有（§7.2），防止第三方抢占一方扩展的组名。

**版本号**

- SemVer 2.0，不带 `v` 前缀，**不允许构建元数据**（`+…`）：Kubernetes 对象名与 OCI 标签都容纳不了 `+`。
- **预发布标识只允许小写字母、数字、连字符与点**。SemVer 允许预发布标识里有大写字母（附录 A 第 28 条），Kubernetes 对象名不允许，ExtensionVersion 的对象名里带着版本号（§5.2）。`matrctl ext build` 与控制器同步时都拒绝带大写字母的版本号。
- 版本不可变：同一个版本号对应的 digest 一经同步就记下，之后出现不同的 digest 不覆盖，并在 Extension 上置 `DigestChanged` 条件告警（§5.2）。这份记录放在 Extension 的 `spec.ledger`，不随 `versionRetention` 清理，也不放在 status 里（§5.2、§5.13）。

---

## 4. 签名与验签

### 4.1 签名对象与格式【细化；仓库存取已验证 10】

**验证 10 的结论**（2026-11-15，[报告](../validations/10-oci-signing.md) 第 6 节）：仓库存取的方向成立，OCI index、五类子项与作为 referrer 的 cosign v3 bundle 经 `matrctl ext mirror` 最小形态在 zot、Harbor、distribution 之间往返，顶层 digest 不变、子项与签名齐全、断网验签通过；签名存放与受支持的目标仓库见 §4.6。依据总体设计 11.1 第 10 项与 §17 的矩阵判定，把握高（限所测版本，仓库都是明文 HTTP）。

- 签名对象是顶层 index 的 digest。格式是 cosign v3 的 Sigstore bundle，作为 referrer 存放：一个以 index 为 `subject` 的 manifest，制品类型 `application/vnd.dev.sigstore.bundle.v0.3+json`（调研 12 第 23 条）。
- 发布者用 `matrctl ext publish` 签名，底层调用与 cosign v3 相同的库。离线发布用私钥文件或 KMS 地址，不上传透明日志；cosign v3.1.4 的 `--tlog-upload=false` 已标为弃用，在默认的 `--use-signing-config` 下直接报错，不上传透明日志要用 `cosign signing-config create` 生成不含任何服务的 signing config，签名时以 `--signing-config` 传入（附录 A 第 10 条；验证 10 实测）。
- 不使用 cosign 的 `--recursive`：子项由 index 的 digest 覆盖，不需要逐个签名。
- **签名的形状**（验证 10 实测；决定 H-6）：cosign v3 的 `sign` 产生 DSSE 包着的 in-toto 声明，谓词类型 `https://sigstore.dev/cosign/sign/v1`；`matrctl ext publish` 产生同样的形状。用私有 CA 签名时，bundle 里只带叶证书，不用 `--certificate-chain`；中间证书由 TrustRoot 的 `certificateAuthorities[]` 提供（§4.2）。
- 控制器用 sigstore-go 验签（总体设计 4.7、7.5）。sigstore-go v1.4.0 要求调用方显式选择时间来源（附录 A 第 11 条）。两个选项在这里的区别（附录 A 第 20 条）：`WithNoObserverTimestamps()` 下没有任何参照时间，公钥的有效期窗口根本不检查；`WithCurrentTime()` 把当前时间作为参照，公钥的有效期窗口与证书链的有效期都按当前时间检查，并且可以单独使用。本文的选择见 §4.2，各种动作以什么时间为参照见 §4.5。

### 4.2 信任根配置对象 `TrustRoot`【建议】（Q5）

资源名 `TrustRoot`，extension 组，集群级。一个对象代表一个签名者（一个组织或一套密钥），平台可以有多个。（决定 H-6：CA 型信任根补三条约束，身份一律由控制器在验签后核对，不接受 bundle 里的证书链）

| 字段 | 内容 |
|---|---|
| `spec.displayName` | 签名者的名称，展示用 |
| `spec.keys[]` | 公钥（PEM）、标识、算法；可选的有效期 `notBefore`、`notAfter` |
| `spec.certificateAuthorities[]` | 私有 CA 的根证书与可选的中间证书 |
| `spec.identities[]` | 可接受的证书主体：主题或 SAN 的精确值，或正则。**有 `certificateAuthorities` 时必填且不能为空**；正则按整串匹配，控制器自动加首尾锚定 |
| `spec.names[]` | 这个签名者可以签的扩展名模式（如 `acme-*`）。不写时取 `<TrustRoot 名>-*`；`matrspace` 不写时取内核版本清单里的一方扩展名单（§3.8） |
| `spec.allowClusterAdmin` | 是否允许这个签名者签的包申明“等同集群管理员”（§7.2）。默认假；`matrspace` 为真 |
| `spec.sigstoreTrustedRoot` | 可选：一份 Sigstore 的 TrustedRoot JSON，用于自建的 Fulcio 与 Rekor。1.0 内不做必选项 |
| `spec.transparencyLog` | `Disabled`（默认）或 `Required`。`Required` 只在配了 `sigstoreTrustedRoot` 时可选 |
| `status` | 条件 `Ready`；被哪些 Catalog 引用；当前以它签名的已装扩展数；钥匙与证书最近的到期时间；校验错误 |

- 只有平台管理员能写；不可经 mcp 通道修改（总体设计 4.2、RFC 0001 §12.3）；修改要求重新认证（RFC 0001 §6.10“信任与代码”一行的 `trustroots`）。
- **身份必须收窄**。企业私有 CA 往往同时签服务器证书与员工证书；不限定身份时，这个 CA 签出的任何证书都能签扩展。所以 CA 型 TrustRoot 没有 `identities[]`，或正则无法编译时，置 `Ready=False`，不能被 Catalog 引用。另要求签名证书带代码签名用途。按验证 10：sigstore-go 只拒绝 EKU 明确不含 codeSigning 的证书，不拒绝没有 EKU 扩展与带 anyExtendedKeyUsage 的证书，所以控制器在验签后自己核对 EKU 含 codeSigning（验证 10）。
- **CA 型信任根的三条补充**（验证 10 实测；决定 H-6）：① `identities[]` 里按 SAN 写的条目只能是电子邮件或 URI 型：只有 DNS 型 SAN 的证书 sigstore-go 直接拒绝。按主题匹配只能由控制器做；sigstore-go 的 `CertificateIdentity` 要求 issuer 条件，所以私有 CA 下不用它，身份一律由控制器在验签后按 `identities[]` 核对。② `certificateAuthorities[]` 必须带签名证书的中间证书。③ 不接受 bundle 里带的证书链（不调用 `bundle.AllowCertificateChain()`），与 §4.1 发布时只带叶证书一致，信任只锚在 TrustRoot 的根上。
- **验签选项**：两种类型都用 `WithCurrentTime()`。公钥材料用 sigstore-go 的带有效期的公钥（`root.NewExpiringKey`，`notBefore`、`notAfter` 取自 `keys[]`）构造，由 sigstore-go 按当前时间核对有效期窗口；证书链同样按当前时间核对。不用 `WithNoObserverTimestamps()`：它下面公钥的有效期窗口不被检查（附录 A 第 20 条），`notAfter` 就要靠控制器自己比较，容易漏。只核对“密码学上有效”而不判定有效期的场合见 §4.5。
- **内置信任根** `matrspace`：由 hub 引导流程预置（RFC 0004 §17.2 第 8 步），内容是项目方扩展签名公钥。它与 `matrctl` 内置的项目根公钥（总体设计 4.10）同一来源：扩展签名公钥列在已签名的版本清单里，引导时用内置根公钥核对清单后写入。这样平台管理员不必手工导入一方扩展的公钥。平台管理员可以停用或删除它，代价是一方扩展与系统扩展不能再安装与升级。这原与总体设计 4.7、4.10“扩展签名者的信任根由平台管理员配置”的字面不同，列入 §19 第 37 条，已写入总体设计修订 7（决定 H-3）。用 Helm 装在已有集群上的 hub 没有引导流程，由 `matrctl hub prepare` 预置 `matrspace` 与 Catalog `matrspace`（§5.1；RFC 0004 §17.2），内容同样取自用内置根公钥核对过的版本清单，不由 chart 的 values 提供。
- 公钥与 CA 证书不是凭据，不进总体设计 4.6 的 hub 凭据清单；`TrustRoot` 的篡改等于引入任意代码，所以它与凭据类资源同等保护。钥匙与证书到期前 30 天，控制器在 TrustRoot 与受影响的 Installation 上告警，与总体设计 4.6 的到期告警用同一套机制。

### 4.3 Catalog 允许的签名者【建议】

Catalog 上的 `spec.signers[]` 列出允许的签名者：

```yaml
signers:
- trustRoot: matrspace           # 引用 TrustRoot
- trustRoot: acme
  identities:                    # 只对 CA 型信任根有意义：在该信任根的 identities 内再收窄
  - subjectRegExp: "release@acme\\.example"   # 按整串匹配，控制器自动加锚
  names: [acme-backup]           # 可选：在该信任根的 names 内再收窄
```

- 一个扩展版本是否受信，看三件事：签名能否链到**它所在 Catalog** 列出的签名者之一；扩展名是否落在该签名者的 `names` 之内（TrustRoot 的与 Catalog 的取交集）；一方扩展名是否由 `matrspace` 签名（§3.8）。同一把公钥在另一个 Catalog 里没有被列出，就不算数。
- 目录索引（§5.1）用同一组签名者验签。
- Catalog 的 `signers` 为空时，这个 Catalog 里的一切都不受信，1.0 下等于不可安装。
- 创建 Catalog 或修改它的 `signers`，效果等同于修改信任根：只有平台管理员能做，不可经 mcp 通道（RFC 0001 §12.3 已覆盖 Catalog），要求重新认证（RFC 0001 §6.10 的“信任与代码”一行已含 `catalogs`）。

### 4.4 校验点【建议；agent 一侧已定（决定 H-2）】（Q15 的一部分）

| 时机 | 执行者 | 校验什么 | 失败时 |
|---|---|---|---|
| 同步目录 | 扩展控制器 | 目录索引与撤销制品的签名、代数与时效（§5.1）；每个版本 index 的签名、签名者的 `names`、元数据的严格解码 | ExtensionVersion 置 `Verified=False`，不可安装 |
| 创建或升级 Installation | 扩展控制器 | 按**当前**的 TrustRoot 与 Catalog 重新验签（不采信同步时的结果）；逐个子项按 digest 取回并核对；版本没有被撤销 | 拒绝，Installation 置 `Verified=False` |
| 其余动作（回滚、改 values、集群新匹配、重连、漂移修复） | 扩展控制器、agent | 按 §4.5 的表 | 按 §4.5 的表 |
| 信任根、Catalog 的签名者或撤销记录变化 | 扩展控制器 | 对已装版本重新判定签名者是否仍受信、版本是否被撤销 | 置 `SignerTrusted=False` 或 `Revoked`，见 §4.7 |
| 网关提供 ui 静态资源 | 网关 | 只提供 UIPlugin 里登记、且没有被暂停的 digest 对应的层，层按 digest 取回后核对 | 不提供 |
| agent 应用扩展的 Bundle | agent | 引用的子制品按 digest 核对（总体设计 4.10）；独立验签见下 | 不应用，上报 |

各校验点验签时都要求 DSSE 声明的谓词类型为 `https://sigstore.dev/cosign/sign/v1`，同一把钥匙签的其他声明不算签名（验证 10；决定 H-6）。agent 的独立验签核对同一项，与控制器用同一个 Go 包（RFC 0002 §7.3）。

**成员集群侧安装身份的 RBAC 由谁编译、agent 是否独立验签【已定（决定 H-2）：取 L】**。总体设计 4.4 的两个候选手段之一是“agent 用安装时写入本集群的信任根对扩展制品独立验签”。

| 候选 | 做法 | 损失上限（hub 失守、经扩展下发路径） |
|---|---|---|
| L：本地编译（按决定 H-2 采用） | agent 从 BundleDeployment 拿到顶层 index 的 digest，取回签名与元数据，用本集群的信任根自己验签，再从**已验签的元数据**里读出成员集群侧的权限申明，在本地编译安装身份的 RBAC（§7.5）。不采用 hub 写在任何对象里的权限描述 | 本地信任根不能由 hub 改时：“某个被本地信任的签名者签过的包所申明的权限”。本地信任根 hub 改得了时：仍是 agent 应用器的权限 |
| H：hub 编译（决定 H-2 未采用） | hub 按申明编译 RBAC，随 Bundle 下发，agent 照样应用 | agent 应用器的权限（总体设计 4.2 表里“Bundle 下发”一行） |

- 取 L（决定 H-2），与 RFC 0002 §7.3 一致：信任根在安装 agent 时写入成员集群 `matr-system` 的 Secret `matr-trust`，只能由该集群的管理员带外更新（`matrctl` 直接对该集群操作），不经拉取连接下发。代价是管理员每导入一个新签名者，要在每个想用它的成员集群上各做一次。
- **前提**：按 RFC 0002 §7.3，完整档（默认）下 `matr-applier-system` 是 `cluster-admin`，改得了 `matr-trust`；只有受限档下这个 Secret 才只由成员集群管理员能改。所以 L 的上限只在“受限档的纳管集群”上成立；完整档下 L 防的是仓库与传输被篡改、hub 的代码缺陷，不防 hub 失守。
- 它覆盖不到 hub 编译的 RBAC 与租户内容（总体设计 4.4 已写明）。
- **事先定下的判定标准**（2026-12-06 由本文与 RFC 0002 一并确认，结论见第 3 条之后，决定 H-2）。下面三条都满足取 L，否则取 H：
  1. agent 能从顶层 index 取回签名与元数据：BundleDeployment 的 `spec.install` 只带顶层 index 的 digest，元数据与各子项的 digest 由 agent 从已验签的 index 里读（RFC 0002 §6.3、§7.3 已是这种写法）。
  2. agent 本地编译与 hub 上的 `matrctl ext permissions` 用同一个 Go 包，对同一份元数据编译出同一组 RBAC 对象（§7.2 的测试向量覆盖）。
  3. 本地信任根的更新能由 `matrctl` 在断网环境里对单个成员集群完成，不需要 hub 可用。

  **已定（决定 H-2）**：取 L。第 1 条现文已满足（RFC 0002 §6.3、§7.3）。第 2、3 条作为实现要求，由 §16“成员集群侧本地编译与本地信任根”一行核对：第 2 条要求 `matr-installer` 的本地编译与 `matrctl ext permissions` 共用 §7.2 的同一个 Go 包（§7.2“规范化与摘要”第 4 点）；第 3 条即上文的带外更新，`matr-trust` 只由成员集群管理员用 `matrctl` 直接对该集群更新，不经拉取连接，hub 不可用时同样能做。实现时第 2、3 条做不到的，按下一条经修订改取 H。RFC 0002 在其 §7.3 末段确认了同一结论。
- **改取 H 时的影响**（实现时第 2、3 条做不到、经修订改取 H 时）：§5.4 第 4 条改为“RBAC 由 hub 编译下发”，Bundle 要另带编译产物；§7.4、§7.7 与 §19 第 5 条里“上限是该扩展申明的权限”的说法删去，回到总体设计 4.2 的原文；agent 仍按 digest 核对子制品。

### 4.5 离线环境的信任根【建议】

- 离线环境不依赖公网的 Fulcio、Rekor 与 TUF 根。三种可用的形式：项目方或厂商的公钥；企业私有 CA；自建的 Sigstore（`sigstoreTrustedRoot`，1.0 内不测）。
- 没有可信的签名时间：1.0 不用时间戳服务，签名里没有被第三方证明的签名时刻。所以有效期只能按“验签这一刻”判定。`keys[].notAfter` 的语义是“过了这个时间，这把钥匙签的包不能**新装或升级**”；证书同理。这由 sigstore-go 按 §4.2 的选项强制，不由控制器自己比较。要让过期钥匙或证书签的版本继续可装，发布者重新签名即可（签名是 referrer，可以叠加）。
- 代码签名证书要用长期证书。
- 导入第三方信任根的方式：`matrctl ext trust import`，或直接提交 `TrustRoot` 的 YAML。两种都需要平台管理员。
- RFC 3161 时间戳服务在 1.0 内不支持；cosign 与 sigstore-go 都有对应的开关（附录 A 第 10、11 条），日后需要“按签名时刻判定钥匙有效期”时再加。

**各种动作怎样验签**。“新装或升级”之外，还有一批动作会把一个已验签过的版本应用到集群上。把它们都当作新装，证书到期那天全部运维动作都会失败；都不检查，过期或被撤销的钥匙签的旧包又可以无限期铺到新集群上。规则如下：

| 动作 | hub 上的扩展控制器 | 成员集群的 agent | 时间参照 | 失败时 |
|---|---|---|---|---|
| 创建 Installation、升级到新版本 | 完整验签（§4.2 的选项）；核对签名者的 `names`、版本没有被撤销 | 首次在本集群应用这个 digest 时验签（见下） | 当前时间 | 拒绝 |
| 回滚到本 Installation 历史上验签通过并装过的 digest | 不重新判定有效期：钥匙或证书**过期**不拦；签名者被**删除或撤销**、版本被撤销，照拦。回滚本身是对 Installation 的写，要求重新认证（RFC 0001 §6.10） | 本集群装过的 digest 不重新验签；没装过的按首次应用 | 历史记录里该 digest 的首次验签时刻 | 拒绝，写明原因 |
| 改 values、集群新匹配选择器、断连集群重连、agent 重启、漂移修复 | 不重新验签；核对 digest 等于 `resolvedDigest`、签名者仍受信、版本没有被撤销 | 同上 | 同上 | 该集群跳过并报告 |

- **验签历史**。控制器把每个验签通过的 digest、首次验签时刻与签名者记进 Installation 的注解 `extension.matrspace.com/verified`（JSON，保留最近 20 条，初值）。它不放在 status 里：status 在恢复时会丢（总体设计 4.6）。回滚到这份历史里的 digest 时按上表第二行处理；不在历史里的版本按新装完整验签（§5.7）。
- **agent 首次应用时的验签**。agent 一侧的独立验签（§4.4）只防内容被篡改，不负责判定有效期，有效期由 hub 在创建与升级时判定。所以公钥型签名者用 `WithNoObserverTimestamps()`，只核对密码学上有效，不读本地时钟。CA 型签名者在 sigstore-go v1.4.0 里只能用 `WithCurrentTime()`，它直接取本机时间，不能注入别的时刻（附录 A 第 20 条）；所以 CA 型签名证书过期之后，新匹配的集群上首次应用会失败，该集群记为“跳过：签名证书已过期”，要等发布者补签。时钟偏差只在证书到期前后影响结果；agent 已经按 RFC 0002 §6.10 测量与 hub 的偏差并在超过阈值时告警，这里不另设。本集群已应用过的 digest 记在 agent 的本地清单里（RFC 0002 §6.8），重启后不重新验签。
- **到期告警**。钥匙或证书到期前 30 天（初值），在 TrustRoot 与以它签名的 Installation 上告警（§4.2）。

### 4.6 Referrers 与标签回退【已验证 10】（Q4）

**验证 10 的结论**（2026-11-15，[报告](../validations/10-oci-signing.md) 第 5.1、5.9、6 节）：签名存放取工作假设，有 Referrers API 就用 API，没有就由客户端维护回退标签，发现时两种都读（zot 与 Harbor 走 API，distribution 走回退标签）。按 §17 的矩阵判定，zot v2.1.21、v2.1.23，Harbor 2.15.5，distribution 3.1.2、2.8.3 都进受支持清单，`matrctl ext mirror` 最小形态没有不通过的格子；zot 自带同步通过第 2 条，Harbor 自带复制不通过第 2 条，Harbor 只支持经 `matrctl ext mirror` 镜像。把握高（限所测版本，仓库都是明文 HTTP）。

OCI distribution-spec v1.1.1 规定：客户端查询 Referrers API 得到 404 时，**必须**回退到形如 `<算法>-<digest>` 的标签；推送带 `subject` 的 manifest 时，仓库不支持 Referrers API 的，由客户端维护这个标签（附录 A 第 7 条）。

按验证 10（原为工作假设，结论与之相同）：

| 环节 | 做法 |
|---|---|
| 发布（`matrctl ext publish`） | 先探测 Referrers API；可用时只走 API；不可用时维护回退标签 |
| 发现（控制器、agent、网关） | 先查 Referrers API，404 时读回退标签；两处都找不到即视为未签名 |
| 镜像（`matrctl ext mirror` 与离线包导入） | 显式复制 index、全部子项与全部 referrer；目标仓库不支持 Referrers API 时同时写回退标签。不依赖仓库自带的同步功能带走 referrer。复制源里的回退标签不照搬，按目标是否支持 Referrers API 重新生成（验证 10；决定 H-6） |
| 内置仓库（zot） | 版本不低于 v2.1.21（总体设计 7.5）；它经 Referrers API 识别 cosign v3 bundle（调研 12 第 23 条）。v2.1.21、v2.1.23 的内置校验识别 index 上的 v3 bundle，只按上传的公钥判定可信，不能按证书身份或私有 CA 校验；上传公钥不触发对已有签名的重判（验证 10 实测） |

“不依赖仓库自带的同步功能”的原因，是写这一节时 zot 的同步是否完整带走 v3 bundle 与子制品没有核实（调研 12 第 23 条）。验证 10 实测：zot 自带同步（v2.1.21、v2.1.23，轮询模式）带走子项与 referrer，源只有回退标签时也带走；Harbor 自带复制的拉取模式不带签名，推送到 distribution 时不写回退标签，签名查不到（验证 10 实测）。`matrctl` 自己的镜像路径是受支持的路径；仓库自带同步按验证 10：zot 的可作为可选路径，Harbor 的不通过第 2 条，Harbor 只支持经 `matrctl ext mirror` 镜像（验证 10）。

受支持的目标仓库（验证 10）：

- zot v2.1.21 及以上（测了 v2.1.21、v2.1.23）；
- Harbor 2.15 及以上（只测了 2.15.5）；
- distribution（测了 3.1.2、2.8.3，经回退标签）。

验证 10 的判定标准与结论为另一选项时的处理见 §17。签名存放方式、同步做法与受支持的目标仓库清单已按结论回填本节（2026-11-15）；总体设计 4.7 的基线随总体设计回填（总体设计 11.5）。

### 4.7 签名者撤销、版本撤销与密钥更替【建议】

**两种撤销**

| 撤销什么 | 怎样触发 | 已装版本的状态 |
|---|---|---|
| 签名者 | 从 TrustRoot 删除一把钥匙、删除一个 TrustRoot、从 Catalog 的 `signers` 里去掉它，或收窄它的 `names` 使已装的扩展名落到范围外 | `SignerTrusted=False` |
| 单个版本 | 目录签名者在目录索引的 `revoked[]` 里列出它，或发布单独的撤销制品（§5.1） | `Revoked`；撤销记录里 `action` 为 `Disable` 的，与签名者撤销同样处理；为 `Warn` 的只告警 |

总体设计 4.7 把“受信”定义为签名能链到管理员配置的信任根且管理员显式启用，4.9 A 要求平台的 MCP 端点“只暴露内核与已启用的受信扩展声明的工具”。本文按**当前**的信任根判定受信，不按安装时。所以签名者被撤销（或版本被以 `Disable` 撤销）后，这个扩展按不受信处理：凡携带用户身份、或让用户与模型接触到扩展内容的路径，一律失败即关闭；只有扩展自己的工作负载与 CRD 保留。

| 面 | 撤销后 | 执行者 |
|---|---|---|
| 前端 | UIPlugin 置 `suspended`；网关立即停止提供 `/plugins/<名>/...`；控制台向已打开的页面推送“插件已停用”并强制重新加载 | 扩展控制器、网关、控制台 |
| APIRoute | APIRoute 置 `suspended`，`/ext/<名>/...` 一律返回 403，不转发 | 扩展控制器、网关 |
| 以用户身份回调 | 网关在内部监听端口上拒绝；回调身份的 `impersonate-on` 规则撤下（§8.7） | 网关、扩展控制器、agent |
| 令牌交换 | 该扩展的 OAuthClient 的 `tokenExchange.enabled` 置假 | 扩展控制器 |
| ToolSet | 该扩展的全部工具集停用，退出 `tools/list`（候选 A 下；决定 E-3 未采用）与 `matr.tools.search`，经 `matr.tools.call` 按名调用被拒（§11.3 第一级；2026-12-06 按决定 T-3 写明）；向开了订阅流的客户端发工具列表变化的通知（候选 A 下；决定 E-3 未采用） | 扩展控制器、网关 |
| MCP 读清单 | 本扩展经 `mcpRead` 并入的资源从 `mcp` 身份的上限规则里撤下（§11.4） | MCPAccessPolicy 的控制器 |
| RoleTemplate | 保持现有编译产物，用户仍能查看与删除扩展的 CR；不再参与新的聚合：管理员新建或修改的角色不能再选中它 | 扩展控制器 |
| 工作负载与 CRD | 照常运行，不自动卸载，避免撤销一把钥匙就让业务中断 | — |
| 升级 | 阻断；只能升到由仍受信的签名者签过的版本 | 扩展控制器 |

- 网关上的生效延迟：与访问检查的缓存同为 10 秒（§8.5）。
- 控制台与支持包标出这些扩展，由管理员决定卸载或换用重新签名的版本。
- **签名者更换钥匙**：发布者用新钥匙对已发布的版本补签（叠加一个 referrer），管理员在 TrustRoot 里加新钥匙、过渡期后删旧钥匙。补签不改 index 的 digest，Installation 不需要变动；删旧钥匙时，没有新签名的已装版本按上表处理，控制台在删钥匙前列出它们。

---

## 5. 生命周期对象与语义

### 5.1 Catalog 与扩展的发现【建议】（Q6）

OCI distribution-spec 定义了列出一个仓库里全部标签的端点，但没有定义列出全部仓库的端点（附录 A 第 7 条）。所以 Catalog 不枚举仓库，有两种来源：

| 来源 | 做法 | 适用 |
|---|---|---|
| 目录索引（默认） | 目录前缀下有一个固定的仓库 `<目录前缀>/catalog`，标签 `index` 指向一个 OCI 制品（`artifactType: application/vnd.matrspace.catalog.v1`），内容是 JSON：代数、生成时间、扩展列表（名字、仓库路径、版本与 digest）、撤销列表 `revoked[]`。它由目录签名者签名 | 项目方的官方目录、厂商目录、企业的内部目录 |
| 仓库列表 | Catalog 的 `spec.source.repositories[]` 直接列出仓库路径；每个仓库的版本用标签列表接口取得：只取合乎 §3.8 的版本号，滤掉 `sha256-<十六进制>` 等回退标签；不依赖分页（distribution 2.8.3 不理会 `n`，验证 10；决定 H-6） | 只有几个扩展的小目录 |

- 目录索引由 `matrctl ext publish --catalog` 维护：每次发布更新这份 JSON，代数加一，重新签名。
- **防回退**：控制器记下见过的最大代数，拒绝代数更小的目录索引。攻击者把 `index` 标签指回旧内容，只会让同步停在上一次的结果。最大代数记在 Catalog 的注解 `extension.matrspace.com/index-generation` 里，不放在 status（status 在恢复时会丢，总体设计 4.6），并随审计流外送（§5.13）。
- **版本撤销**：`revoked[]` 每项写扩展名、版本、digest、原因与 `action`（`Disable` 或 `Warn`，§4.7）。签名者也可以只发布一份撤销制品，不必更新整个索引：同一仓库的标签 `revocations`，`artifactType: application/vnd.matrspace.catalog.revocations.v1`，内容是同样格式的 `revoked[]` 加自己的代数，同样签名、同样防回退。命中的 ExtensionVersion 置 `Revoked`：不可新装，不能作为升级或回滚的目标；已装的按 §4.7 处理。
- **防冻结**：攻击者可以一直提供最后一次见过的索引，挡住修复版本与撤销记录。Catalog 可选设 `spec.maxIndexAge`：索引的生成时间距今超过这个时长，Catalog 置 `IndexStale`，暂停这个 Catalog 下全部 Installation 的自动升级，控制台告警。在线目录建议设（如 7 天）；离线目录默认不设，因为导入的节奏由人决定。
- **仓库列表来源没有防回退与防冻结**：它没有代数，也没有签名的整体视图，只有逐个版本的签名。控制台在这类 Catalog 上标注这一点。
- 目录索引里的 digest 是提示，不是信任依据：每个版本仍按 §4.4 单独验签。
- 同步周期默认 10 分钟，可暂停；离线环境里同步的对象是内置仓库里由 `matrctl` 导入的路径。
- **超限**：单个目录超过 §5.2 的容量预算时，整次同步失败，保留上一次的结果，置 `Synced=False` 并写明超出哪一项，不截断。
- 引导流程创建一个内置 Catalog `matrspace`，指向内置仓库里离线包导入一方扩展的路径，签名者是 TrustRoot `matrspace`（§12.4）。平台默认不配置任何指向公网的 Catalog：平台运行时不访问项目方的在线服务（总体设计 4.10 第 3 条）。

`Catalog` 的字段：

| 字段 | 内容 |
|---|---|
| `spec.source.registry`、`spec.source.prefix` | 仓库地址与目录前缀 |
| `spec.source.index` 或 `spec.source.repositories[]` | 二选一 |
| `spec.source.caBundleRef`、`spec.source.pullSecretRef` | 连接仓库用的 CA 与拉取凭据，分别引用 hub 的平台命名空间 `matr-platform` 里的 ConfigMap 与 Secret（§15 的命名空间表）。这两个对象由平台管理员用本地 `matrctl` 与管理员 kubeconfig 写入，不经网关（RFC 0001 §14 表后第 2 条，裁定 U0001-6）；控制台只显示引用，以及被引用的对象是否存在 |
| `spec.signers[]` | §4.3 |
| `spec.syncInterval`、`spec.suspend` | 同步周期与暂停 |
| `spec.maxIndexAge` | 可选，见上 |
| `spec.versionRetention` | 每个扩展保留多少个最新版本的 ExtensionVersion（默认 10；已装的版本始终保留） |
| `status` | 条件 `Ready`、`Synced`、`IndexVerified`、`IndexStale`；最近同步时间；索引的生成时间；扩展数与错误 |

拉取凭据存放在 hub 上，是总体设计 4.6 凭据清单漏掉的一类（§19 第 6 条）。

### 5.2 Extension 与 ExtensionVersion【建议】

两者都由控制器从 Catalog 生成，用户与 mcp 通道都不能写（RFC 0001 §12.3）。

| 资源 | 范围与命名 | 内容 |
|---|---|---|
| `Extension` | 集群级，`<Catalog 名>.<扩展名>` | spec（控制器写）：来源 Catalog、扩展名、显示名、发布者；`ledger[]`：每个见过的版本的 digest 与首次见到的时间（§3.8 的版本不可变、§5.6 的观察期都以它为准）。status：最新版本、已装版本（若已装）；条件 `DigestChanged` |
| `ExtensionVersion` | 集群级，`<Catalog 名>.<扩展名>.<版本>` | 顶层 index 的 digest；签名者；首次见到的时间；元数据摘要：宿主 API 范围、依赖与冲突、权限申明的规范化摘要（§7.2）与高危项列表、镜像数、外部状态依赖、ToolSet 名单、是否带 ui；条件 `Verified`、`Compatible`（对当前 hub）、`Available`、`Revoked` |

- 对象名里的点号合法（DNS 子域名），版本号不含 `+` 与大写字母（§3.8），所以不需要转义。
- `ledger[]` 不随 `versionRetention` 清理。Catalog 不再列出某个扩展时，Extension 标为已移除但保留，直到管理员删除这个 Catalog。每个 Extension 的 `ledger` 至多 2,000 条（初值），超出时删最旧的一条并告警。
- ExtensionVersion 只放摘要，不放完整的元数据（镜像清单可能有几十 KiB）。完整的权限申明在 Installation 等待批准时写进它的状态（§5.3）。
- 容量预算（初值，待压测）：Catalog 至多 20 个；Extension 至多 500 个；ExtensionVersion 至多 5,000 个，每个不超过 16 KiB。

### 5.3 Installation【建议】

`Installation` 是集群级对象，**对象名等于扩展名**（§3.8）。1.0 内只有平台管理员能创建与修改；对它的创建、修改与批准都在 RFC 0001 §6.10 的重新认证清单内。

**spec**

| 字段 | 内容 | 可变 |
|---|---|---|
| `catalog` | 来源 Catalog | 不可变（总体设计 4.7：钉住来源 Catalog） |
| `version` | 精确版本，或 semver 范围 | 可变 |
| `upgradePolicy` | `mode`：`Manual`（默认）或 `Automatic`，`Automatic` 只在 `version` 是范围时生效；`minAge`：新版本在目录里出现满多久才自动升级，默认 72 小时（初值，§5.6） | 可变 |
| `allowDowngrade` | 回滚时显式置为真（§5.7） | 可变 |
| `values`、`valuesFrom[]` | 两侧组件的 values。`valuesFrom` 每项写 `matr-delivery` 里的一个 ConfigMap 或 Secret（与 RFC 0002 §6.2 的 Bundle 同一个来源命名空间），以及用于哪一侧；Secret 只能用于 hub 侧组件，成员集群侧只接受 ConfigMap（§5.9） | 可变 |
| `secretsFrom[]` | 成员集群侧需要的机密：`matr-delivery` 里 Secret 的引用、目标集群的选择器或名单、落到目标集群的 Secret 名（§5.9） | 可变 |
| `clusterSelector` | 选中哪些成员集群装成员集群侧组件，也决定以用户身份的回调能去哪些集群（§8.7）；只对平台管理员在 hub 上设置的标签求值（总体设计 4.4）。默认不选中 hub 这个集群 | 可变 |
| `includeHubCluster` | 是否允许 `clusterSelector` 选中 hub 这个集群（§5.12），默认假 | 可变 |
| `clusterOverrides[]` | 按集群覆盖配置（§5.9） | 可变 |
| `rollout` | 成员集群侧的分批策略，映射到 Bundle 的策略（RFC 0002） | 可变 |
| `approvedPermissions` | 管理员批准的权限申明摘要，写成 `ps1:sha256:<hex>`（§7.2） | 可变 |
| `crdAdoption[]` | 管理员逐集群确认接管的已有 CRD：CRD 名、集群名单（§7.3） | 可变 |
| `ui.enabled` | 是否启用前端插件 | 可变 |
| `toolsets[]` | 每个工具集：名字、`enabled`、`approvedDigest`（整个工具定义规范化后的摘要，写成 `ts1:sha256:<hex>`，§11.1） | 可变 |
| `adopt` | 接管阶段一的 release（§12.3） | 只在创建时有意义 |
| `uninstall.deleteCRDs` | 卸载时是否删除 CRD 与实例（§5.8） | 可变 |

**status**

| 字段 | 内容 |
|---|---|
| `observedGeneration` | 控制器处理到的 spec 代数 |
| `conditions` | 每个条件带 `observedGeneration` 与枚举的 `reason`。`Ready`（汇总）、`Verified`、`SignerTrusted`、`Compatible`、`DependenciesSatisfied`、`PermissionsApproved`、`HubReady`、`UIReady`、`ClustersReady`、`UpgradeAllowed`、`Paused`。派生规则与转换见 §5.14 |
| `phase` | 只作展示，由 conditions 与 `progress` 派生（§5.14）：`Pending`、`AwaitingApproval`、`Installing`、`Installed`、`Upgrading`、`RollingBack`、`Degraded`、`Failed`、`Uninstalling` |
| `progress` | 进行中的动作：类型（安装、升级、回滚、卸载）、目标代数、已完成到第几步、开始时间（§5.5） |
| `resolvedVersion`、`resolvedDigest` | 当前目标版本与 digest。丢失时的处理见 §5.13 |
| `installed.hub`、`installed.ui` | hub 侧与 ui 已装的版本 |
| `pendingPermissions` | 等待批准时：完整的规范化权限申明、高危项、与已批准版本的差异、摘要 |
| `clusters` | 成员集群侧的汇总：目标数、已就绪、进行中、失败、跳过（不兼容、依赖未就绪、CRD 冲突、违反 hub 侧限制）、待处理（断连）的计数；至多列出 50 个非就绪集群及原因。逐集群的明细在 BundleDeployment 里（RFC 0002） |
| `system` | 是否为系统扩展（由内核的版本清单认定，§12.1） |

总体设计 4.7 写“状态里有逐集群进度”。500 个集群的明细放进一个对象会让它频繁更新且变大，所以本文把明细放到 BundleDeployment，Installation 只放汇总（§19 第 9 条）。

注解 `extension.matrspace.com/verified` 记验签历史（§4.5），由控制器写，不放在 status。

**权限的批准是一个摘要**。管理员在控制台审阅 `pendingPermissions` 后，控制台把摘要写进 `spec.approvedPermissions`。摘要只由已验签的元数据算出（§7.2），用 GitOps 管理 Installation 的，可以用 `matrctl ext permissions <版本>` 离线算出同一个值。审阅页上同时列出这个 Installation 自己决定作用范围的字段：`clusterSelector`、`includeHubCluster`、`secretsFrom`、`crdAdoption`；它们不进摘要（摘要只描述包），改动它们本身就是对 Installation 的写，要求重新认证。升级时新版本的权限申明摘要与已批准的不同，Installation 置 `PermissionsApproved=False, reason=UpgradePending`，旧版本继续运行，`phase` 保持 `Installed`。

### 5.4 子制品的落点与安装者【细化】

在总体设计 4.7 的表上补“以什么身份”一列。

| 子制品 | 落点 | 安装者 | 以什么身份 | 卸载 |
|---|---|---|---|---|
| CRD（hub） | hub | 扩展控制器 | 控制器自身，字段管理者 `matr-extension`；带所属 Installation 的 UID 注解（§7.3） | 默认保留（§5.8） |
| hub chart | hub 的 `matr-ext-<名>` 命名空间，release 名 `<名>` | 扩展控制器（Helm 4 SDK，在只持有安装身份令牌的子进程里，§3.2） | 该 Installation 的 hub 侧安装身份 `matr-install-<名>-hub`（§7.5） | 随 Installation 删除 |
| CRD（成员集群） | 选中的成员集群 | agent 的 `matr-installer` | `matr-installer` 自身（RFC 0002 §7.1、§7.3）；同样带 UID 注解 | 默认保留 |
| agent chart | 选中的成员集群的 `matr-ext-<名>` 命名空间（hub 这个集群上为 `matr-ext-<名>-cluster`，§5.12；或申明的额外命名空间，§7.2），release 名 `<名>-cluster` | agent 的 `matr-installer`（经 Bundle） | 该 Installation 在该集群的安装身份 `matr-install-<名>`（§7.5，RFC 0002 §7.1、§7.3） | 集群不再匹配或 Installation 删除时卸载；断连的记为待处理 |
| RoleTemplate、ToolSet、FormHint、ColumnSet、Dashboard | hub | 扩展控制器 | 控制器自身 | 随 Installation 删除；RoleTemplate 移出聚合后 RBAC 重新编译 |
| i18n | hub（静态文件，不进 etcd，§10.5） | 网关按 digest 提供 | — | 随 UIPlugin 删除 |
| ui | hub | 扩展控制器登记为 UIPlugin | — | 停用后下次页面加载生效；签名者撤销时立即生效（§4.7） |
| APIRoute | hub | 扩展控制器按元数据生成 | — | 随 Installation 删除 |
| OAuthClient | hub | 扩展控制器（§3.3） | 控制器自身 | 随 Installation 删除 |
| 回调身份（§8.7；按验证 5 取候选 A） | 候选 A：hub 与成员集群各一对 ServiceAccount 与 RBAC，hub 上另有让网关只为这一对取令牌的 Role 与 RoleBinding `matr:gateway-token:<名>`；候选 B（验证 5 未采用）：只有准入策略的参数 | hub 上由扩展控制器（在 `matr-ext-callback`），成员集群上由 agent 的 `matr-installer` | — | 随 Installation 删除 |

**对 Bundle 的要求**。扩展的成员集群侧经 Bundle 下发。Bundle 与 BundleDeployment 的字段以 RFC 0002 §6.2、§6.3 为准，本文只定 Installation 怎样映射过去。本文需要 Bundle 能表达：

1. 引用顶层 index 的 digest（Bundle 的 `spec.source.oci`，`artifactType: extension`；BundleDeployment 的 `spec.install`）。子项（成员集群侧 CRD、agent chart、元数据）与签名由 agent 从顶层 index 取回（§4.4）。
2. 每个集群覆盖之后的 values（含平台注入的仓库地址，§3.6）写进该集群命名空间里的 Secret，BundleDeployment 只带引用与摘要（RFC 0002 §6.3 的 `valuesSecretRef`、`valuesDigest`）。Bundle 的 `spec.helm.values` 只含 Installation 里成员集群侧的非机密 values；机密不进 values（§5.9）。
3. 成员集群侧需要的机密（`secretsFrom`，§5.9）作为单独的 Secret 只下发给点名的集群，同样只带引用与摘要：即 RFC 0002 §6.2 的 Bundle `spec.secretsFrom[]`，展开为 BundleDeployment 的 `spec.secretRefs[]`（RFC 0002 §6.3）。
4. 安装身份的名字与元数据的 digest 由 agent 从已验签的 index 推出，Bundle 不携带（RFC 0002 §6.3）。按 §4.4 取候选 L（决定 H-2），RBAC 由 agent 从已验签的元数据本地编译，Bundle 也不带权限描述；实现时 §4.4 判定标准第 2、3 条做不到、经修订改取 H 时，改为带 hub 编译的 RBAC。release 名与命名空间同样由 agent 按 §5.12 从已验签的扩展名与元数据 `components` 推出：普通成员集群上 release 名为 `<名>-cluster`、命名空间为 `matr-ext-<名>`（或 `components` 申明的组件命名空间）；hub 这个集群上命名空间为 `matr-ext-<名>-cluster`。Bundle 的 `spec.helm.releaseName`、`namespace` 对 `Extension` 类只用于核对，与推出的值不符即不应用（RFC 0002 §6.2、§6.3、§7.3）。
5. 顺序：在每个集群内，CRD 先于 chart；本扩展的依赖在该集群就绪后才装（§5.10）。成员集群侧 CRD 不是 hub chart 的全局前置（§5.6）。
6. 删除时的两种语义：卸载 release，或只解除归属不卸载（接管用，§12.3）。后一种由 RFC 0002 §6.3 的“转交归属”承担：新 BundleDeployment 的 `spec.adopts` 指向旧的，转移完成后旧的改为 `Orphan` 再删除。待处理的删除 CRD 按 Installation 的 UID 记录（§5.8），UID 在 RFC 0002 §6.3 的 `spec.ownerRef` 里。
7. 逐集群状态：已装版本、release 修订号、失败原因、是否落在兼容窗口之外（§5.11）。前三项见 RFC 0002 §6.3 的 status（`installedVersion`、`helmRevision`、`failures[]`）；最后一项是它的条件 `OutsideUpgradeWindow`。

**扩展控制器怎样生成 Bundle**。每个带 agent chart 的 Installation 生成一个 `spec.class: Extension` 的 Bundle，名字等于扩展名（扩展名至多 40 个字符，在 RFC 0002 §6.2 的 50 个字符之内）：

| 来源（Installation 或已验签的元数据） | Bundle（RFC 0002 §6.2） | 说明 |
|---|---|---|
| `resolvedDigest` | `spec.source.oci.digest`，`artifactType: extension` | 仓库内的路径不含仓库地址，agent 按本集群的配置补上（RFC 0002 §6.4） |
| 扩展名 | `spec.helm.releaseName: <名>-cluster`，`namespace: matr-ext-<名>` | agent 按 §5.12 自己推出并核对；hub 这个集群上命名空间是 `matr-ext-<名>-cluster` |
| `values` 中成员集群侧的部分 | `spec.helm.values` | 只含非机密 values |
| `valuesFrom[]` 中 `side: cluster` 的 | `spec.helm.valuesFrom[]` | 同一个 `matr-delivery` 里的 ConfigMap；Secret 在同步时即被拒绝（§5.9） |
| `clusterOverrides[]` | `spec.overrides[]`，按原顺序 | 两边都是后者覆盖前者（§5.9） |
| 平台注入的 `matrspace.*` | 每个集群覆盖之后的 values 里最后合并 | 不可被覆盖（§5.9）。RFC 0002 §6.2 规定 `Extension` 类的合并规则以本文 §5.9 为准，平台注入的值按 §5.9 最后合并 |
| `clusterSelector`、`includeHubCluster` | `spec.targets.clusterSelector`；`includeHubCluster` 为假时把 hub 这个集群写进 `excludeClusters[]` | 只对平台管理员设置的标签求值（总体设计 4.4） |
| `rollout` | `spec.rollout`（RFC 0002 §6.7） | 原样映射 |
| `secretsFrom[]` | `spec.secretsFrom[]`，展开为 BundleDeployment 的 `spec.secretRefs[]`（RFC 0002 §6.3） | 只发给点名的集群（§5.9） |
| `host.kubernetes.cluster`、`host.agentContract` | `spec.compatibility` | 不满足的集群跳过并报告（§3.4） |
| `side: cluster` 的依赖 | `spec.dependsOn[]`，写被依赖方的 Bundle 名 | 同一集群内先就绪（§5.10） |
| 卸载 | 删除 Bundle，`deletionPolicy: Delete` | 断连集群不阻塞（§5.8） |

### 5.5 安装【建议】（Q22 在第 10 步）

管理员创建 Installation 后，控制器按下面的顺序推进。

**每一步幂等、可从失败处重入**。`status.progress` 记下动作类型、目标代数与已完成到第几步。某一步失败即停在这一步，置对应条件，已创建的对象保留；下一次调谐从头复核每一步（已完成的步骤只核对、不重做），在失败的那一步重试。`status` 丢失时（例如恢复之后），从第 1 步重走，结果相同。删除一个停在半途的 Installation，finalizer 按 §5.8 的顺序清理（大体是本节第 11 步到第 5 步的逆序），跳过没有执行过的步骤。同一个 Installation 同一时刻至多一次 Helm 动作，见 §5.14。

1. **解析与验签**：按 `catalog` 与 `version` 解析出版本与 digest；按 §4.4 重新验签；取回全部子项并核对 digest；元数据严格解码（§3.3）。
2. **兼容与依赖**：按 §3.4 核对 hub 一侧的各项；按 §5.10 核对依赖与冲突（含签名者，§3.5）；核对 CRD 的归属与已有的同名 CRD（§7.3）。hub 上冲突的，置 `Compatible=False, reason=CRDConflict`。
3. **渲染核对**：在不持有集群凭据的子进程里（§3.2），用 Installation 的 values 加平台注入的 values，做一次不连 apiserver 的渲染（客户端 dry-run，此时 `lookup` 不查询集群，附录 A 第 9 条），执行 §7.3 第一道的全部核对：渲染结果必须是申明的子集。这一步**不产生**新的申明，批准的对象是从元数据算出的摘要（§7.2）；它的作用是在批准前就拒掉申明之外的渲染结果。第 8 步真正应用时以安装身份再渲染、再核对一次，`lookup` 带来的差异若超出申明，照样被拒绝。
4. **等待批准**：元数据算出的摘要不等于 `spec.approvedPermissions` 时，置 `PermissionsApproved=False`，把完整申明写进 `status.pendingPermissions`。
5. **准备命名空间与身份**：先写本扩展的护栏参数对象（§7.3 第三道）；再创建 `matr-ext-<名>`，带归属标签、Pod 安全标签（§7.3）、默认拒绝入站的 NetworkPolicy（hub 上另有默认拒绝出站，§7.3）；然后在 `matr-ext-install` 里创建安装身份及其 RBAC（§7.5）；为 APIRoute 的后端签发服务证书（§8.2）；按 §8.7 的结论创建回调身份：候选 A 为每扩展一对 impersonator，放在 `matr-ext-callback`，并在同一个命名空间里一并创建 Role 与同名 RoleBinding `matr:gateway-token:<名>`，只让网关为这一对取令牌（§8.7，裁定 U0001-2），候选 B（验证 5 未采用）不创建，只把本扩展的回调范围写进按 `extension` 附加信息匹配的准入策略的参数；向扩展命名空间写入 ConfigMap `matr-ca`（只含扩展服务中间 CA，换发期间新旧两个，§8.4）。
6. **登记 OAuthClient**：元数据申明了 `identity` 时，按 §3.3 创建 OAuthClient 与 Secret `matr-oauth-client`。
7. **hub 侧 CRD**：以 server-side apply 安装，过 §7.3 的 CRD 升级安全检查，带 UID 注解。这一步只装 CRD，不开放访问。
8. **hub chart**：在只持有安装身份令牌的子进程里执行 Helm 安装，post-renderer 再做一次第 3 步的核对（核对与应用在同一次渲染上；post-renderer 之后 Helm 还会改写哪些字段，见 §7.8 第 1 点）。等待 Helm 报告就绪（Helm 4 用 kstatus 等待，调研 04）。
9. **声明式资源**：RoleTemplate（随后 RBAC 重新编译）、FormHint、ColumnSet、Dashboard、ToolSet（只创建，`enabled` 以 spec 为准）。
10. **开放访问**：hub 侧 CRD 的 `reauth[]` 行先编译进重新认证清单的参数对象（§7.2），之后这些 CRD 组才加入网关 `/apis` 的白名单；hub 侧 `console` impersonator 的 `impersonate-on` 规则扩到这些组；`mcp` impersonator 只按 MCPAccessPolicy 与已批准的 `mcpRead` 扩（§11.4；按 RFC 0001 §9.2、§12.1）；生成 APIRoute；`ui.enabled` 为真时登记 UIPlugin。这些都在 hub chart 就绪之后，避免用户与页面先于后端碰到扩展。这一步回答 Q22。
11. **成员集群侧**：生成 Bundle，由 agent 逐集群安装（RFC 0002）；汇总进 `status.clusters`。

### 5.6 升级与顺序【建议】（Q8）

**一个扩展内部的顺序**：

1. 校验（同安装的第 1–4 步）。权限摘要变化即置 `PermissionsApproved=False, reason=UpgradePending`，旧版本继续运行。
2. hub 侧 CRD，过 §7.3 的升级安全检查。新版本的 CRD 只能新增提供的版本，或按 §7.3 的规则删除已不再使用的版本，所以新 CRD 对仍在运行的旧组件无害。带转换 webhook 的 CRD 分两步：先应用不新增提供版本的 CRD，等第 3 步的 chart（含新的转换服务）就绪，再应用新增版本的 CRD（§7.3）。
3. hub chart → 声明式资源 → 开放访问（APIRoute、UIPlugin 等，同安装第 10 步）。
4. 成员集群侧按 `rollout` 分批。每个集群在自己的 Bundle 里先应用成员集群侧 CRD，再应用 chart；成员集群侧 CRD 不是 hub chart 的全局前置，断连集群拿不到新 CRD 不挡住 hub 侧。

依据是总体设计 4.7 的规则 2：hub 侧组件与 ui 必须兼容上一个版本的成员集群侧组件。hub 侧先到新版本时，它面对的成员集群侧是“新版本或上一个版本”，正在这条规则的覆盖范围内。

**多个扩展之间**：按依赖的拓扑序，被依赖的先升级。管理员一次提交多个 Installation 的变更时，控制器按拓扑序推进；依赖方等被依赖方 `Installed` 后才开始。

**兼容窗口**：元数据的 `upgrade.from` 声明可以从哪些版本升上来（默认上一个次版本）。

- 当前已装版本不在新版本的 `upgrade.from` 内，拒绝升级。
- 某个成员集群上的版本落在新版本的 `upgrade.from` 之外（通常是断连很久的集群），默认阻断整个升级，置 `UpgradeAllowed=False, reason=ClustersOutsideWindow` 并列出这些集群。管理员可以把它们排出 `clusterSelector`，或显式确认“继续，这些集群标为不兼容”。被标为不兼容的集群，hub 侧与 ui 不保证能正确对待它；SDK 的作用域上下文向插件提供该扩展在当前集群的已装版本，插件据此降级展示（总体设计 4.7 规则 2）。

**自动升级**：`upgradePolicy.mode: Automatic` 且 `version` 是范围时，控制器在范围内选最高的可用版本，条件是：同一个 Catalog；签名者与当前版本相同；权限摘要不变；每个已启用工具集的摘要不变；兼容与依赖满足；不低于当前版本（总体设计 4.7）；版本没有被撤销；Catalog 没有处于 `IndexStale`（§5.1）；新版本在 Extension 的 `ledger` 里首次出现已满 `upgradePolicy.minAge`（默认 72 小时）。任何一条不满足就停下等人处理。观察期的用意：签名者失守时，问题版本不会在撤销记录到达之前就铺到全部集群。`minAge` 只约束自动升级：管理员手工把 `spec.version` 改到新版本不受它限制；离线环境要导入后尽快自动升级的，可以在 Installation 上调低 `minAge`，扩展运维文档写明这一点（决定 H-2）。权限摘要覆盖 `identity` 与 `apiRoutes`（§7.2），所以新版本申请令牌交换、加一条路由或改一条路由的权限点，都会让自动升级停下。

**失败时**：hub chart 升级失败，置 `Failed`，不自动回滚，不推进到成员集群侧；管理员选择重试，或按 §5.7 回滚。成员集群侧某一批失败，按 `rollout` 的失败阈值停止后续批次。

### 5.7 回滚【建议】

- 回滚就是把 `spec.version` 改成一个更低的精确版本，并置 `allowDowngrade: true`。自动升级从不降级。
- **顺序与升级相反**：先成员集群侧（分批回到旧版本），再 hub 侧与 ui。理由：hub 侧新版本兼容旧的成员集群侧，反过来不保证。
- **断连集群**：hub 侧回滚只在全部可达集群回滚完成之后执行。断连的集群回不去，列在状态里，要管理员显式确认“继续，这些集群标为待处理”后，hub 侧才回滚；确认的方式与 §5.6 的“继续，这些集群标为不兼容”相同。它们重连后的处理见 §5.11 的“重连时版本领先”。
- **回滚不回退 CRD**（总体设计 4.7 规则 3）。旧版本的组件要能在新 CRD 下工作；§7.3 的版本删除规则保证回滚窗口内的旧版本用到的 CRD 版本仍在提供。
- 回滚到的版本按 §4.5 的表验签：是本 Installation 验签历史里的 digest 时，钥匙过期不拦、被删除或撤销照拦；不在历史里的版本按新装完整验签。同样要过兼容与权限批准，它的权限摘要通常是以前批准过的，控制台显示差异。

### 5.8 卸载【建议】

删除 Installation 触发卸载，由 finalizer 按下面的顺序执行：

1. 检查依赖：有其他 Installation 非可选地依赖它，拒绝删除。准入策略看不到别的对象（RFC 0001 §10.5），所以做法是：控制器在被依赖的 Installation 上维护标签 `extension.matrspace.com/deletion-protected: "true"`，原因写进状态；hub 上一条准入策略拒绝删除带这个标签的 Installation。标签更新有延迟，finalizer 在执行任何破坏性步骤前再查一次，查到仍被依赖就停在 `Uninstalling` 并报告。
2. 停用前端与工具：删除 UIPlugin（下次页面加载生效）；删除 ToolSet；删除 APIRoute；从 `/apis` 白名单与 hub 侧 impersonator 的规则里移除本扩展的组，之后再从重新认证清单的参数对象里移除本扩展的行（§5.5 第 10 步的逆操作）。
3. 成员集群侧：删除 Bundle，agent 卸载 release。断连的集群记为待处理，重连后对账清理，**不阻塞** Installation 删除（总体设计 4.7）。
4. hub 侧：以安装身份执行 Helm 卸载；删除 RoleTemplate 等声明式资源并重新编译 RBAC；删除 OAuthClient 与 `matr-oauth-client`；按 §8.7 的结论删除回调身份（候选 A 删除每扩展一对 impersonator，连同 `matr-ext-callback` 里的 Role 与 RoleBinding `matr:gateway-token:<名>`；候选 B（验证 5 未采用）从准入策略的参数里移除本扩展）；删除安装身份及其 RBAC；最后删除本扩展的护栏参数对象（§7.3 第三道）。
5. CRD：默认保留 CRD 与实例。`spec.uninstall.deleteCRDs: true` 且 Installation 上带确认注解（值为扩展名，作为第二次确认）时才删除，并且**只删注解里的 UID 等于本 Installation 的 CRD**（§7.3）；接管来的与 `UseExisting` 的 CRD 一律不删。
6. 命名空间：`matr-ext-<名>` 默认保留并标为已卸载，里面由 Helm 之外产生的 PVC 与 Secret 原样留着（总体设计 4.7 规则 1：卸载默认不删数据）。`matrctl ext purge <名>` 显式清除。
7. 系统扩展的特殊规则见 §12.2。

- 被依赖方处于 `Uninstalling` 时，新创建的依赖方置 `DependenciesSatisfied=False`，不开始安装；已在安装中的依赖方，finalizer 的第 1 步照常发现并停下。
- 断连集群上的待处理卸载记在一个保留对象里（RFC 0002 §6.3 的 BundleDeployment，删除时带终结器停在“删除中”），按 Installation 的 UID 记录（RFC 0002 §6.3 的 `spec.ownerRef`，§5.4 第 6 条），Installation 本身可以被删掉。同名扩展在待处理清理完成前重新安装时，以新的 Installation 为准，agent 对账时直接升级或重装。
- **待处理的删除 CRD**：重连时，若记录里的 UID 与 CRD 注解里的 UID 不符，或已有同名的新 Installation，就取消删除 CRD，只卸载 release。断连超过 7 天（初值）的集群，重连后删除 CRD 要管理员再确认一次。

### 5.9 按集群覆盖配置【建议】（Q9）

```yaml
values:                      # 全部集群共用
  replicas: 1
clusterOverrides:
- selector: {matchLabels: {matrspace.com/tier: prod}}
  values: {replicas: 3}
- selector: {matchLabels: {matrspace.com/region: dc2}}
  values: {proxy: {enabled: true}}
```

- 选择器只对平台管理员在 hub 上设置的 Cluster 标签求值（总体设计 4.4），不读 agent 上报的画像。
- 合并顺序：chart 默认值 → `values` → `valuesFrom` → `clusterOverrides` 按列表顺序逐条合并（后者覆盖前者）→ 平台注入的值（`matrspace.*`，不可被用户覆盖）。
- 合并规则沿用 Helm 的 values 合并：映射逐键合并，列表整体替换。
- 每个集群合并后的结果算一个摘要，写进该集群的 BundleDeployment，便于核对“这个集群实际用的是什么配置”。合并后的 values 本身只写进该集群命名空间里的 Secret（§5.4 第 2 条）。
- 覆盖只作用于成员集群侧组件；hub 侧组件只有一份配置。
- 不提供从成员集群一侧覆盖配置的入口：agent 上报的信息不参与配置选择。

**机密不随 values 下发**。成员集群侧的 values 会落到每个目标集群，任何一个成员集群失守都能读到它；所以：

- `valuesFrom` 引用的 Secret 只用于 hub 侧组件；成员集群侧的 `valuesFrom` 只接受 ConfigMap，引用 Secret 时同步即拒绝。
- 成员集群侧需要的机密用 `secretsFrom[]`：每项写 hub 上 `matr-delivery` 里的 Secret（与 Bundle 的 `valuesFrom` 同一个来源命名空间，RFC 0002 §6.2）、目标集群（选择器或名单）与落到目标集群扩展命名空间的 Secret 名。平台把它作为单独的 Secret 只发给点名的集群，内容不进 values，也不进摘要；Bundle 与 BundleDeployment 里只有引用与内容摘要。承载路径要求不经 `/apis` 暴露、mcp 通道读不到。承载是 RFC 0002 §6.2 的 Bundle `spec.secretsFrom[]` 与 §6.3 的 BundleDeployment `spec.secretRefs[]`（§5.4 第 3 条）。
- 算每个集群的 values 摘要时，排除 `secretsFrom` 的内容。
- `valuesFrom`、`secretsFrom` 引用的 ConfigMap 与 Secret 同样只由平台管理员用本地 `matrctl` 与管理员 kubeconfig 写进 `matr-delivery`，不经网关（RFC 0001 §14 表后第 2 条，裁定 U0001-6）；delivery 控制器在这个命名空间里只写它自己管理的修订记录与合并后的 values（RFC 0002 §6.2）。

### 5.10 依赖的解析范围【建议】（Q10）

**版本全局解析，就绪逐集群判定**。

- 一个 hub 上一个扩展只有一个 Installation，所以“装了哪个版本”只有一个答案：依赖的版本范围对 Installation 的已解析版本做一次全局判定。不满足时整个 Installation 停在 `DependenciesSatisfied=False`。
- `side: hub` 的依赖：要求被依赖方 hub 侧 `Installed`。
- `side: cluster` 的依赖：逐集群判定。依赖方的成员集群侧只装到“被依赖方在该集群已就绪且版本满足”的集群上；其余集群记为“跳过：依赖未就绪”，与不满足 Kubernetes 版本范围的集群同样处理（总体设计 4.7）。被依赖方的选择器覆盖不到的集群，依赖方在那里永远是跳过状态；控制台在安装时提示两者选择器的差异。
- 不做跨扩展的版本求解（不在多个版本组合里找可行解）：每个扩展的版本由它自己的 Installation 决定，依赖只是校验。

### 5.11 断连集群【建议】

| 情形 | 处理 |
|---|---|
| 安装时某些目标集群断连 | 计为“待处理”，不阻塞 hub 侧与其他集群；重连后 agent 拉取并安装 |
| 卸载或集群不再匹配时断连 | 计为“待处理清理”，不阻塞 Installation 删除；重连后对账清理（总体设计 4.7） |
| 升级时断连 | 断连集群保持旧版本；它的版本落在新版本 `upgrade.from` 之外时按 §5.6 默认阻断升级 |
| 重连时版本落后 | 版本在当前目标版本的 `upgrade.from` 内，直接升级；不在，置为不兼容并报告，等管理员处理 |
| 重连时版本领先（断连期间 hub 侧回滚了，§5.7） | `allowDowngrade` 仍为真时，按 `rollout` 分批回到目标版本；已为假时，置为不兼容并报告，不自动降级 |
| 重连时有待处理的删除 CRD | 按 §5.8 末段核对 UID，必要时再确认 |
| 断连期间 agent 证书过期 | 恢复方式归 RFC 0002（总体设计 4.4） |

断连集群上的扩展组件照常运行（总体设计第 2 节原则 5）。用户经平台访问它时，隧道不通，前端插件按 SDK 给出的“集群不可达”状态展示。

### 5.12 hub 这个集群作为成员集群侧的目标【建议；已与 RFC 0002 一并确认（决定 H-2）】

按 RFC 0002 §13.3，hub 自己注册为一个 `spec.type: Hub` 的平台 Cluster，可以承载 Project；单集群模式下它是唯一的成员集群。所以 Installation 的 `clusterSelector` 可能选中它，agent chart 会按成员集群侧的申明装进 hub。成员集群侧的申明比 hub 侧宽（§7.2），装进 hub 就绕过了 hub 侧的全部限制：例如申明集群范围读 Secret，就能读到签名密钥环与 Cluster API 的 Secret（RFC 0001 §9.5 写明，不论单集群还是多集群部署，hub 上平台自己的命名空间与 Project 的工作负载都在同一个集群里）。两侧还会同名冲突。规则：

1. **默认排除**。`clusterSelector` 求值时排除 `type: Hub` 的 Cluster。要选中它，Installation 须显式置 `spec.includeHubCluster: true`；这是对 Installation 的写，要求重新认证（RFC 0001 §6.10），审阅页把它与权限申明放在一起展示（§5.3）。单集群模式下，带 agent chart 的扩展必须打开它才有成员集群侧，控制台在安装时提示。
2. **按 hub 侧的规则再核一遍**。选中 hub 时，成员集群侧的申明再按 §7.2 的“hub 侧另行禁止”逐条核对；不满足的，hub 这个集群记为“跳过：违反 hub 侧限制”，在 `status.clusters` 里列出违反的条目。系统扩展按内核版本清单列出的例外处理（§12.1）。
3. **按侧区分名字**。现在就定下，阶段一同样遵守（§12.3）：

| 对象 | hub 侧 | 成员集群侧（普通成员集群） | 成员集群侧（hub 这个集群） |
|---|---|---|---|
| 命名空间 | `matr-ext-<名>` | `matr-ext-<名>` | `matr-ext-<名>-cluster` |
| Helm release | `<名>` | `<名>-cluster` | `<名>-cluster` |
| 安装身份 | `matr-install-<名>-hub`，在 hub 的 `matr-ext-install` | `matr-install-<名>`，在 `matr-system`（RFC 0002 §7.1） | 同左，在 hub 的 `matr-system` |
| 回调身份（候选 A，§8.7） | `matr-hub-impersonator-ext-<名>-<通道>`，在 hub 的 `matr-ext-callback` | `matr-impersonator-ext-<名>-<通道>`，在 `matr-system` | 同左 |

   hub 侧回调身份的名字仿照 RFC 0002 §13.2 的 `matr-hub-impersonator-*`，在单集群模式下与成员角色的那一对不会撞名。网关要为 hub 侧回调身份取令牌，`serviceaccounts/token` 的 create 只对 `matr-ext-callback` 里逐个列名的回调身份有（§8.7 的 Role `matr:gateway-token:<名>`，裁定 U0001-2）；对 `matr-ext-install` 没有任何权限，所以网关失守也为安装身份签不出令牌（§7.5、§8.7）。hub 侧的安装身份与回调身份再分放两个专用命名空间，是纵深防御：列名出错或日后有人按命名空间放开网关的权限，也覆盖不到安装身份。`matr-system` 在所有集群（含 hub）上只作 agent 一侧的命名空间（RFC 0002 §7.1），hub 侧的这两类身份不放进去。hub 这个集群上的成员集群侧回调身份（上表右列）在 hub 的 `matr-system` 里，令牌由网关取：`matr-installer` 为每个扩展在那里建 Role 与同名 RoleBinding `matr:gateway-token:<名>`，`resourceNames` 只列这一对，主体是网关的 `matr-apiserver`，随这一对一起删除（RFC 0002 §13.2，决定 H-4）。成员集群侧的命名空间在 hub 上另起名字，是因为包装上游 chart 时很难保证两侧 chart 的对象不重名；为了不与别的扩展的 hub 侧命名空间撞名，扩展名不得以 `-cluster` 结尾（§3.8）。`matrctl ext build` 拒绝两侧申明了同一个命名空间（含 `extraNamespaces`）的包。
4. **两侧都声明的 CRD**（`side: both`）在 hub 这个集群上只应用一次：hub 侧的控制器先应用并写 UID 注解；成员集群侧的应用器看到注解里是同一个 Installation 的 UID，就跳过，不改字段管理者。卸载时由 hub 侧一次处理。
5. **单集群模式**。成员集群侧的应用器在单集群模式下编入 `matr-controller-manager`（按 RFC 0002 §13.1），以上规则照样适用；agent 一侧的独立验签（§4.4）在 hub 上没有意义（hub 失守即全失），hub 这个集群上不做。

### 5.13 hub 从较旧的快照恢复之后【建议；恢复流程、hub 纪元与重放工具归 RFC 0002】

hub 从较旧的快照恢复后，扩展子系统的几类安全状态会回退：签名者的撤销、版本的撤销、工具集与插件的停用都会“复活”；防回退的最大代数回到旧值；hub 侧 release 回到旧版本而成员集群侧仍是新版本，这与总体设计 4.7 规则 2 的方向相反（规则只要求 hub 侧兼容上一个版本的成员集群侧）。整体先后以 RFC 0002 §12 为准；签名密钥、会话与令牌怎样处理以 RFC 0001 §7.4 为准。本节只写扩展子系统自己的部分：

1. **暂停**。hub 纪元一律取自集群级单例 `HubEpoch/current`（RFC 0002 §12.1），判“相同”时 `spec.sequence` 与 `spec.id` 两个都比。扩展控制器把已放行的纪元记在每个 Installation 与 Catalog 的注解 `extension.matrspace.com/epoch` 上；恢复后注解回到快照时的值，与 `HubEpoch` 不同，控制器即对全部 Installation 置 `Paused=True, reason=RecoveryEpochChanged`，不安装、不升级、不自动升级、不同步目录。首次安装时有 `HubEpoch`、没有 `Recovery`，控制器第一次启动时直接写入当前纪元，不暂停。网关退出维护模式（RFC 0001 §7.4）之后照常提供已启用的插件与路由；但审计流里显示快照之后签名者被撤销、版本被撤销、或工具集与插件被停用过的扩展，在确认之前先按 §4.7 关闭，取失败即关闭的方向。
2. **逐项确认**。控制台列出快照时间之后、审计流里记录过改动的 TrustRoot、Catalog、Installation、ToolSet 启用状态与 UIPlugin 启用状态，以及 §5.1 的撤销记录。这份核对清单作为扩展子系统的条目并入 RFC 0002 §12.4 合并后的重放与核对工具，不另做一套。平台管理员逐项确认（重做或保留现状）后放行；放行写进 `Recovery.spec.extensions`（RFC 0002 §12.6），要求重新认证。控制器只认纪元等于当前 `HubEpoch` 的放行，放行后把注解改为当前纪元。`Recovery` 只记一次恢复与逐集群、逐子系统的放行，不作纪元的来源。
3. **记录放在能找回的地方**。目录索引的最大代数（Catalog 注解，§5.1）、版本与 digest 的首次记录（Extension 的 `ledger`，§5.2）、验签历史（Installation 注解，§4.5）都不在 status 里，不随 `versionRetention` 清理；它们每次变化时另写一条审计事件，随审计流外送到 hub 之外（RFC 0002 §12.4 的前提：至少一个 hub 之外的审计输出）。恢复后，控制器用审计流里的值抬高本地记录，再恢复同步。
4. **审计重放**。扩展子系统的吊销类操作并入 RFC 0002 §12.4 合并后的重放清单，由同一个工具执行。本文提供的条目：删除 TrustRoot 或其中的钥匙、从 Catalog 去掉签名者或收窄 `names`、停用工具集与插件、删除 Installation、目录的版本撤销。
5. **hub 落后于成员集群**。控制器比对成员集群上报的已装版本（BundleDeployment 的状态）与 hub 侧目标版本；成员集群上的版本更高时，置 `Paused=True, reason=HubBehind`，不向成员集群下发降级，等管理员把 `spec.version` 改到与实际一致或显式回滚。
6. **`resolvedVersion` 丢失**。`version` 写成范围时，`resolvedVersion` 在 status 里，恢复后可能丢失。重新解析时只接受与实际已装版本（hub 侧 release 记录）相同的结果，不自动取范围内更高的版本；要升级，等放行后走正常的自动升级条件（§5.6）。

### 5.14 状态与转换【建议】

**以 conditions 为准**，`phase` 只作展示。

| 条件 | 为真的含义 | 常见的 `reason`（为假时） |
|---|---|---|
| `Verified` | 当前目标版本按 §4.4 验签通过 | `SignatureInvalid`、`DigestMismatch`、`ManifestInvalid`、`NameNotAllowed` |
| `SignerTrusted` | 签名者仍受信，版本没有被以 `Disable` 撤销 | `SignerRemoved`、`VersionRevoked` |
| `Compatible` | §3.4 的 hub 一侧各项满足，CRD 没有冲突 | `HostAPI`、`CRDConflict`、`HubKubernetes` |
| `DependenciesSatisfied` | §5.10 满足 | `Missing`、`VersionMismatch`、`SignerMismatch`、`DependencyUninstalling` |
| `PermissionsApproved` | 元数据算出的摘要等于 `approvedPermissions` | `NotApproved`（从未批准）、`UpgradePending`（新版本的申明待批准） |
| `HubReady` | hub 侧组件就绪 | `Installing`、`HelmFailed`、`HelmPending` |
| `UIReady` | 插件已登记且可提供 | `Disabled`、`Suspended` |
| `ClustersReady` | 全部目标集群就绪（跳过的不计） | `Progressing`、`SomeFailed` |
| `UpgradeAllowed` | 可以升级 | `ClustersOutsideWindow`、`SignerUntrusted`、`IndexStale` |
| `Paused` | （为真表示暂停） | `RecoveryEpochChanged`、`HubBehind` |
| `Ready` | 汇总：已装的版本在运行，`Verified`、`SignerTrusted`、`Compatible`、`DependenciesSatisfied`、`HubReady` 都为真，`PermissionsApproved` 为真或只是 `UpgradePending`，`Paused` 为假，且没有进行中的动作。待批准的升级不影响 `Ready`：旧版本照常运行 | 取第一个不满足的条件名 |

`Paused` 是唯一“为真表示异常”的条件，取这个名字是因为它表达的是一个开关状态，与 Bundle 的 `Paused` 阶段（RFC 0002 §6.2）同义。

**`phase` 的派生**（按顺序取第一个命中的）：

| `phase` | 条件 |
|---|---|
| `Uninstalling` | 带删除时间戳 |
| `Installing`、`Upgrading`、`RollingBack` | `progress` 里有对应类型的动作在进行 |
| `Failed` | 最近一次动作失败，等管理员重试或回滚 |
| `AwaitingApproval` | 从未装过，且 `PermissionsApproved=False, reason=NotApproved` |
| `Installed` | `Ready=True` |
| `Degraded` | 装过，但 `Ready=False`（例如签名者被撤销、暂停、成员集群侧有失败） |
| `Pending` | 其余 |

**转换**（只列触发 Helm 动作或改变阶段的事件）：

| 当前 | 事件 | 下一状态与要置的条件 |
|---|---|---|
| 新建 | 创建 Installation | 走 §5.5 第 1–4 步；未批准时 `AwaitingApproval` |
| `AwaitingApproval` | 写入匹配的 `approvedPermissions` | `Installing`，`progress` 记安装 |
| `Installing` | 第 8 步失败 | `Failed`，`HubReady=False, reason=HelmFailed` |
| `Installing` | 全部完成 | `Installed` |
| `Installed` | 改 `version` 或自动升级选中新版本 | 摘要不变：`Upgrading`；摘要变了：`PermissionsApproved=False, reason=UpgradePending`，阶段保持 `Installed`，旧版本照常运行，批准后进入 `Upgrading` |
| `Installed` | 改 `version` 到更低版本且 `allowDowngrade` | `RollingBack`（§5.7 的顺序） |
| `Installed` | 签名者或版本被撤销 | `SignerTrusted=False`，阶段 `Degraded`，按 §4.7 关闭 |
| `Failed` | 管理员重试（改注解 `extension.matrspace.com/retry`）或回滚 | `Installing`、`Upgrading` 或 `RollingBack` |
| 任意 | hub 纪元变化 | `Paused=True`，不启动新的动作（§5.13） |
| 任意 | 删除 | `Uninstalling`，按 §5.8 |

**并发与中断**。

- 每个 Installation 一把 Lease（在 `matr-platform` 里，名为 `matr-ext-<名>`），同一时刻至多一次 Helm 动作；控制器换主时新主等旧 Lease 过期再接手。
- 控制器启动或接手时，先读该 release 在 Helm 里的状态。Helm v4.3.2 在动作进行中把 release 记为 `pending-install`、`pending-upgrade` 或 `pending-rollback`，升级遇到这些状态直接报错“another operation is in progress”（附录 A 第 21 条）。进程在动作中途退出时，记录会停在这类状态（推断，依据是上述源码；原型实测，§7.8 第 5 点）。遇到时置 `Failed, reason=HelmPending`，由管理员选择重试或回滚，不自动强制解锁。

---

## 6. 信任级别

### 6.1 1.0 的受信层【细化】

信任级别按扩展整体判定（总体设计 4.7）。本文把它落实为：

| 条件 | 满足方式 |
|---|---|
| 顶层签名能链到平台管理员配置的信任根 | 签名能用 Installation 来源 Catalog 列出的某个 TrustRoot 验证通过，扩展名在该签名者的 `names` 内（§4.3）。按**当前**的信任根判定，不是安装时 |
| 管理员显式启用 | 存在 Installation，且 `approvedPermissions` 与当前申明一致；前端另需 `ui.enabled`；工具另需 `toolsets[].enabled` |

- 1.0 只交付受信层，不受信的扩展一律拒绝安装（总体设计 13.1 第 28 项）：控制器在 §5.5 第 1 步按当前信任根验签，不通过即置 `Verified=False`，不安装任何东西。
- 已装的扩展后来不再受信（签名者或版本被撤销）时，按 §4.7 处理：带用户身份的路径全部关闭，只留工作负载与 CRD。这对应总体设计 4.7“不受信扩展不得携带后端内容”在已装扩展上的落地：后端内容不卸载（卸载默认不删数据），但它与用户、模型之间的通路全部断开。
- UIPlugin 的 `trustLevel` 字段在 1.0 只有一个取值 `Trusted`。字段先留着，避免日后加不受信层时改 API。
- 启用界面写明“该插件等同于以当前用户身份操作”（总体设计 4.7）；权限审阅界面另写明“签名只证明来源，不证明行为”。

### 6.2 不受信层的边界（1.0 之后）【建议】（Q30）

独立源 iframe 与消息桥放在 1.0 之后（总体设计 13.1 第 28 项）。本文只定下三条边界，细节届时另起修订：

1. **只承载前端**。不受信扩展不得携带任何后端内容（hub chart、agent chart、CRD、RoleTemplate、ToolSet，总体设计 4.7）。它的元数据里 `permissions`、`apiRoutes`、`callbacks`、`identity` 必须为空。
2. **不进入同源**。它的代码不经 `/plugins/...` 路径（§9.5）提供，不经 Module Federation 加载，不能使用共享清单里的任何模块；控制台外壳只给它一个独立源的 sandbox iframe。“独立源”要求一个不同于控制台的源，取另一个主机（另一个域名或另一个 IP），不能只换端口：cookie 不按端口隔离，控制台源上的 cookie 会被带到同一主机的其他端口（与 RFC 0001 §6.10“认证源”的理由相同，决定 H-4）；离线环境里额外的主机名与证书怎样给，届时随实现方式一并定。
3. **桥上每个特权请求由服务端鉴权**。消息桥只是转发，网关以当前用户身份按普通请求裁决，不另设一套权限。iframe 层可用的扩展点是本文 §9.4 九类中的子集，“AI 上下文提供者”不对它开放（总体设计 4.7）。

为了日后不改 API，现在就定下：UIPlugin 的 `trustLevel`（§6.1）；`plugin.json` 里扩展点的声明格式与 iframe 层共用（§9.4）。

---

## 7. 扩展后端的权限申明与强制

### 7.1 调研结论【建议】（Q14）

总体设计写明权限申明的格式与强制方式“尚未调研”。本文为此核对了下列一手来源（附录 A 第 1–5、8、9、12、13 条），结论如下：

| 事实 | 对设计的含义 |
|---|---|
| Kubernetes 的 RBAC 在 API 层阻止提权：只有已持有某个角色的全部权限，或对角色资源有 `escalate` 动词，才能创建或修改它；只有已持有被绑定角色的全部权限，或有 `bind` 动词，才能创建或修改绑定 | 让安装动作以一个按申明授权的身份执行，chart 里任何超出申明的 Role、RoleBinding 都会被 apiserver 拒绝。这是总体设计 4.7“让 RBAC 防提权检查成为强制点”的依据 |
| RBAC 的 `resourceNames` 限制不了顶层的 `create` 与 `deletecollection` | 准入 webhook 配置、APIService、ClusterRole 这类集群级对象“只能创建申明里的那几个名字”，RBAC 表达不了，要靠准入策略 |
| 带 `aggregationRule` 的 ClusterRole：创建者不持有 `escalate` 时，必须拥有全部权限（apiserver 报错“must have cluster-admin privileges to use the aggregationRule”）；持有 `escalate` 时不做这项检查 | 扩展的安装身份（不持有 `escalate`）造不出聚合角色；需要的，由持有 `escalate` 的扩展控制器按受限形式代建（§7.2）。带 `rbac.authorization.k8s.io/aggregate-to-admin` 等标签的普通 ClusterRole 会被并入 Kubernetes 的默认角色，这个要单独管 |
| Pod Security Admission 按命名空间标签强制 `privileged`、`baseline`、`restricted` 三级 | “特权工作负载”可以由扩展命名空间的标签强制，不依赖渲染核对 |
| Helm v4.3.2 的 SDK 可以注入进程内的 post-renderer；默认把钩子与普通模板一并交给它（Helm 3 从不把钩子交给 post-renderer）；install 默认用 server-side apply | post-renderer 拿到的是含钩子的全部渲染对象，在这里核对。之后 Helm 还会改写对象：源码里看到的是给没有命名空间的对象补上客户端的命名空间，以及加上归属标签与两个注解（附录 A 第 21 条）；是否还有别的改写，见 §7.8 第 1 点 |
| Helm 模板的 `lookup` 函数在渲染时用 Helm 的连接配置读取集群里的现有对象，权限不足时模板处理失败；客户端 dry-run 时不连 apiserver | 同一个 chart 在不同集群、不同时刻的渲染结果可能不同，核对必须在安装时做，不能只在发布时做。以安装身份执行时，`lookup` 读不到申明之外的对象 |
| Flux 用 `.spec.serviceAccountName` 让控制器以指定的 ServiceAccount 身份应用，并提供 `--default-service-account` 锁定默认身份 | “以受限身份应用”是在用的多租户做法 |
| OLM v1 在 v1.11.0（2026-07-23）弃用了 ClusterExtension 的 `spec.serviceAccount`：理由是任何能写 ClusterExtension 的用户都能引用任意 ServiceAccount，包括高权限的，这层模型增加了使用成本却没有带来隔离；现在 operator-controller 以集群管理员身份执行，建议用 RBAC 加准入策略限制谁能写 ClusterExtension | 安装身份只有在**它的权限由平台从已验签的申明编译、用户无法指定**时才有意义。本文的安装身份由控制器创建，Installation 上没有“用哪个身份”的字段 |
| OLM v1 的两条规则：一个对象只属于一个 ClusterExtension；CRD 升级前做兼容性检查，列出禁止的变更（改作用域、删除存储版本、新增必填字段、删字段、改类型、改默认值、收紧枚举与数值范围等） | 本文直接采用这两条（§7.3） |
| 一方扩展的上游清单本身就超出“按名逐条申明”：Cluster API v1.14.4 core 的 manager 角色对四个 provider 组写资源通配，在集群范围内读写 Secret，并经带 `aggregationRule` 的角色绑定；Flux v2.10.0 把 `cluster-admin` 绑给 kustomize-controller 与 helm-controller，对自己的各组写资源与动词通配（附录 A 第 22、23 条） | 申明格式要能如实表达这两类：本组内的通配，以及“等同集群管理员”。否则第一个系统扩展就过不了校验（§7.2） |

### 7.2 申明格式【建议】（Q14）

写在元数据的 `permissions.hub` 与 `permissions.cluster` 下，两侧格式相同，限制不同（表后）。示例见附录 B.2。（决定 H-4：“hub 侧另行禁止”第 2 条为 ClusterProfile 消费方开一个只读的点名例外）

| 字段 | 内容 | 是否高危 |
|---|---|---|
| `clusterAdmin` | 是否要求等同集群管理员（见下） | 是，排在高危项第一位 |
| `serviceAccounts[].name` | 扩展工作负载使用的 ServiceAccount，都在本扩展命名空间内 | — |
| `serviceAccounts[].rules` | 在本扩展命名空间内的规则 | 否 |
| `serviceAccounts[].clusterRules` | 集群范围的规则 | 是（集群级 RBAC） |
| `serviceAccounts[].namespacedRules[]` | 在其他命名空间的规则。成员集群侧 `namespaces` 写成名单或“全部租户命名空间”；hub 侧只能写名单，限制见表后 | 是（跨命名空间） |
| `foreignCRDs` | 本扩展安装、但属于别的 API 组的 CRD（包装上游项目时常见） | 是 |
| `aggregatedRoles[]` | 需要带 `aggregationRule` 的 ClusterRole：名字，与标签选择器。选择器的标签键必须属于本扩展拥有的组的域名（如 `cluster.x-k8s.io/aggregate-to-manager`），只能选中本扩展自己的 ClusterRole。这类对象由扩展控制器代建，做法同 CRD（附录 A 第 4 条：不持有 `escalate` 的安装身份造不出它） | 是 |
| `admissionWebhooks[]` | 完整规格，见下 | 是 |
| `apiServices[]` | 组、版本、后端 Service，见下 | 是 |
| `helmHooks` | 是否使用 Helm 钩子 | 是 |
| `podSecurity` | 扩展命名空间的 Pod 安全级别：`restricted`（默认）、`baseline`、`privileged` | `baseline` 与 `privileged` 是高危（特权工作负载） |
| `extraNamespaces[]` | 本扩展需要创建并写入的其他命名空间（上游 chart 写死命名空间时），限制见表后 | 是 |
| `clusterObjects[]` | 其他集群级对象的种类与名字，例如存储驱动要的 StorageClass、CSIDriver。不能是 RBAC、CRD、webhook 配置、APIService、准入策略这些另有规则的种类 | 是 |
| `defaultRoleAggregation` | 是否给 ClusterRole 打 `rbac.authorization.k8s.io/aggregate-to-*` 标签，以及并入哪几个默认角色 | 是 |
| `ingress[]` | 扩展命名空间放行的入站：端口与来源（本扩展命名空间、命名空间选择器，或全部） | 来源为全部的是高危 |
| `egress[]` | 只用于 hub 侧：扩展命名空间放行的出站，端口与目标（地址段或命名空间选择器）。成员集群侧不限出站 | 否 |

`apiGroups`（本扩展拥有的 API 组，CRD 只能在这些组里）写在元数据顶层，两侧共用。

另有几项与运行时身份无关，但同样在批准范围内：

- `callbacks`：以用户身份回到网关时的上限（§8.7）。
- `mcpRead`：并入 MCP 路径读清单的本扩展资源（§11.4）。
- RoleTemplate 的规则与聚合目标（§7.6）。
- `crds`：落点、`onExisting`、版本的使用区间（§7.3），风险等级与 `reauth[]`（见下文“扩展 CRD 的风险等级与重新认证”），以及 `queryCache`（§3.3：置真即让 agent 的缓存身份读这类资源）。
- `tenantResources`，含对象模板 `template`（§3.3）。
- `crossNamespaceRefs`（§7.7）。
- `identity` 的全部字段（§3.3）。
- `apiRoutes` 中除 `timeout` 之外的全部字段：路径、方法、`scope`、`permission`、`backend`、`stream`、`mcp`（§8.1）。路由决定哪些用户的身份凭据会送到后端，`mcp: true` 还把路由开放给 AI 路径。

**通配符**。动词与资源的通配只允许出现在本扩展 `apiGroups` 与 `foreignCRDs` 所属的组内，规范化时展开，界面上显示为“<组> 的全部资源（与全部动词）”。API 组的通配一律不允许。核心组、`rbac.authorization.k8s.io`、`authentication.k8s.io`、`authorization.k8s.io`、`admissionregistration.k8s.io`、`apiextensions.k8s.io`、`apiregistration.k8s.io`、内核 API 组与 `*.ext.matrspace.com` 内不允许任何通配。

**等同集群管理员**。有些上游组件按设计就要集群管理员：Cluster API core 在集群范围内读写 Secret、对多个 provider 组写资源通配；Flux 的 kustomize-controller 与 helm-controller 直接绑定 `cluster-admin`（附录 A 第 22、23 条）。按名逐条申明表达不了它们，硬套只会让第一个系统扩展过不了校验。所以：

- 申明 `clusterAdmin: true` 后，这一侧的安装身份直接持有 `cluster-admin`，申明的 ServiceAccount 可以绑定 `cluster-admin`。第二道（§7.3）对它不再起约束作用；第一道只核对不带 CRD、镜像、平台保留标签；第三道只保护平台标签与命名空间的归属、Pod 安全标签。§7.7 写明这一点。
- 谁能申明：只限成员集群侧，且签名者所在 TrustRoot 带 `allowClusterAdmin: true`（内置的 `matrspace` 为真，§4.2），或是系统扩展。hub 侧不允许：hub 上的集群管理员等于平台管理员。系统扩展在 hub 侧需要的超出项（例如 Cluster API 在集群范围内读写 Secret、对 provider 各组的通配）由内核的已签名版本清单逐项列为例外（§12.1），不整体给 `cluster-admin`。不满足即同步时拒绝。
- 成员集群一侧怎样执行以 RFC 0002 为准。完整档的集群按本文的规则，`clusterAdmin` 不需要成员集群管理员本地放行，它超出 RFC 0002 §7.3 的底线是本文认可的唯一一种情况。在受限档的纳管集群上，`matr-installer` 本来就只装允许清单里的扩展（RFC 0002 §7.2），申明了 `clusterAdmin` 的扩展另须成员集群管理员本地放行；没有放行的，该集群记为“跳过：等同集群管理员未经本地放行”。
- 界面写“等同集群管理员：扩展可以在这个集群上做任何事”，排在高危项第一位。

**任何情况下都不允许申明的**（控制器在同步与安装时直接拒绝；第二条对申明了 `clusterAdmin` 的一侧不适用，`cluster-admin` 本身就含这些动词）：

- 上文之外的通配；
- `impersonate`，以及以 `impersonate:`、`impersonate-on:` 开头的动词；`escalate`、`bind`；
- 对内核 API 组（iam、tenant、cluster、delivery、extension、ops，以及只承载可观测虚拟资源、不对应 CRD 的 observability，RFC 0001 §11.3）的写。`observability.matrspace.com` 是平台保留的虚拟资源组：只有 `metrics`、`logs` 两个虚拟资源，不建 CRD，不在 `api/` module 里；有 CRD 的内核 API 组仍是括号里的前六组（决定 H-2）。1.0 内扩展不能创建 Bundle（§8.9）。`ops` 组里的生命周期资源（例如 `UpgradePlan`、`NodeMaintenance`、`EtcdBackupPolicy`、`EtcdRestore`）的 CRD 由内核安装，不随系统扩展安装；系统扩展里的控制器对它们的写，由内核版本清单逐项列为例外（§12.1）。任何扩展（含名为 `observability` 的一方扩展）都不能拥有内核 API 组与 `observability.matrspace.com`；
- 拥有 `*.ext.matrspace.com` 下的任何组：这些是平台分配给各扩展的权限点命名空间（§8.5），任何扩展（含一方）都不能把 CRD 放进去；
- 对 `runtime.cluster.x-k8s.io` 组的写（Cluster API 的 Runtime Extension 注册对象 `ExtensionConfig` 在这个组里，附录 A 第 30 条）：只给系统扩展，由内核版本清单列出。注册一个 Runtime Extension 就能挂上 Cluster API 的生命周期钩子，上游不替平台把关谁能注册（RFC 0004 §12.5）；
- CSR 的批准与签发；为本扩展命名空间之外的 ServiceAccount 签发令牌；
- `nodes/proxy`。

**两侧都适用的命名空间限制**。`extraNamespaces` 不得是 `kube-*`、`default`、`matr-*`（本扩展的 `matr-ext-<名>` 与 `matr-ext-<名>-cluster` 不算额外命名空间）、安装时已存在的命名空间，或其他扩展的命名空间；成员集群侧另外不得是已被 Project 引用的命名空间。否则安装身份会在这些命名空间里拿到写权限，绕过 `namespacedRules` 的限制。成员集群一侧的 `namespacedRules` 不得点名 `matr-system`，与 RFC 0002 §7.3 的底线一致。受保护的命名空间以各 RFC 自己定义的为准，集中写进 RFC 0001 §14 的命名空间表，由内核版本清单发布；本文用到的列在 §15。

**成员集群侧另行禁止**（RFC 0002 §7.3 底线里的两项；申明了 `clusterAdmin` 的一侧除外，见上文“等同集群管理员”）：

1. `matr-system` 里的任何权限：`namespacedRules` 不得点名它，`extraNamespaces` 不得是它。集群范围的规则排除不了单个命名空间，会落到 `matr-system` 里；其中全集群 Secret 的读按 RFC 0002 §7.3 不进底线，作为“集群级 RBAC”高危项单独展示，界面写明它能读走 agent 的私钥（RFC 0002 §7.4）；
2. 平台自己的准入对象（名字以 `matr-` 开头的 ValidatingAdmissionPolicy、绑定与参数对象）的写。

**hub 侧另行禁止**。hub 失守等于全平台失守（总体设计 4.2），所以 hub 侧只收紧 RBAC 两项不够。系统扩展需要的例外由内核的已签名版本清单逐项列出，不由包自报：

1. `clusterRules` 只能涉及本扩展 `apiGroups` 里的资源，加上下面这份显式清单：`namespaces`、`nodes`、`events` 的 get、list、watch；`events` 的 create、patch；`authentication.k8s.io/tokenreviews` 与 `authorization.k8s.io/subjectaccessreviews` 的 create。不含 Secret，不含 ConfigMap。RBAC 的集群范围规则排除不了个别命名空间，所以 hub 上的限制只能按资源种类来写。
2. `namespacedRules` 不得点名本扩展命名空间之外的任何 `matr-*`、`kube-*` 命名空间，也不得点名 cert-manager 签发器所在的命名空间（RFC 0002 §4.3：`matr-pki-server` 放着服务端中间 CA 的私钥，`matr-pki-ext` 放着扩展服务中间 CA 的私钥）。这一条覆盖 RFC 0001 的 `matr-keys`、`matr-identity`、`matr-proj-*`，RFC 0002 的 `matr-pki`、`matr-pki-server`、`matr-pki-ext`、`matr-registration`、`matr-gateway-certs`、`matr-delivery`、`matr-inventory`，RFC 0004 的 `matr-capi-<集群名>`、`matr-hosts`、`matr-host-bootstrap`，以及 `matr-platform`、`matr-cluster-*`、`matr-ws-*`、`kube-system`。Secret 的写只能经 `namespacedRules` 点名命名空间取得。系统扩展的例外（例如 provider 读写 `matr-capi-*` 与 `matr-hosts`，这需要按名字模式点名，而普通扩展只能逐个点名）由内核版本清单列出（§12.1）。普通扩展唯一的点名例外（系统扩展的例外见上一句）：`namespacedRules` 可以点名 `matr-inventory`，规则只能是 `multicluster.x-k8s.io` 组 `clusterprofiles` 的 get、list、watch，供以扩展形式安装的 ClusterProfile 消费方使用；它计入权限摘要，不算高危项。ClusterProfile 是平台写的只读投影，不含凭据（RFC 0002 §8.4；RFC 0001 §14、§17 第 21 条；决定 H-4）。
3. `podSecurity` 只能取 `restricted`。单节点 hub 上，挂宿主机目录的 Pod 碰到的就是控制面节点（`/etc/kubernetes/pki` 与 etcd 数据）。
4. `clusterObjects` 是写死的白名单，1.0 内为空：不允许 PriorityClass（可以抢占平台 Pod），也不允许任何影响调度、准入、存储的集群级对象。
5. 扩展命名空间默认拒绝出站，只放行 kube-apiserver、网关的内部监听端口（§8.6）、DNS 与 `egress[]` 申明的目标（外部状态的端点写在这里）。内核版本清单可以为系统扩展开出站的例外（例如 provider 连接成员集群的控制面与主机的 SSH 端口），具体内容见 §12.1。
6. 下面“等同特权”一类一律拒绝。
7. webhook 只能匹配本扩展 `apiGroups` 里的资源。
8. 不允许 `clusterAdmin`（上文）。

**由控制器推导的高危类“等同特权”**。`podSecurity` 只管扩展自己的命名空间。下列申明实际等同于特权工作负载，界面上却可能显示为 `restricted`，所以控制器从申明里推导出这一类，排在高危项第二位（仅次于等同集群管理员），hub 侧一律拒绝：

- 在本扩展命名空间与 `extraNamespaces` 之外创建或修改 Pod 与工作负载控制器（Deployment、StatefulSet、DaemonSet、ReplicaSet、Job、CronJob、ReplicationController）的规则，不论经 `clusterRules` 还是 `namespacedRules`：目标命名空间的 Pod 安全级别不受本扩展申明约束，`kube-system` 这类命名空间通常是宽松的；
- 创建 PersistentVolume：可以指向宿主机路径，再经 PVC 挂进 Pod，避开 Pod 安全检查。Pod Security Standards 只按 Pod 规格里的卷类型判断：`spec.volumes[*].hostPath` 从 baseline 起禁止，`persistentVolumeClaim` 卷在 restricted 下也允许，不看 PVC 绑定的 PV 是什么类型（Kubernetes 文档“Pod Security Standards”，2026-12-06 核对）；经 `hostPath` 型 PV 挂进 Pod 这一步本文没有实测；
- 写 `nodes`、`pods/ephemeralcontainers`；
- 匹配 Pod 的 mutating webhook：能往任意租户的 Pod 里注入特权容器。

**webhook 与 APIService 的完整规格**。只申明名字与类型时，webhook 匹配什么、失败策略、指向哪里都不受检查；准入请求里带着对象的完整内容（附录 A 第 24 条），名字合规的 mutating webhook 就能收到全部 Secret 的写入。所以：

| 对象 | 申明的内容 | 平台的限制与改写 |
|---|---|---|
| webhook | 名字、类型（`validating`、`mutating`）；`rules`（操作、组、版本、资源、作用域，组逐个列出，资源通配只在本扩展组内）；`failurePolicy`；`timeoutSeconds`（上限 10 秒，初值；上游允许 1–30 秒，附录 A 第 24 条）；`sideEffects`；`clientConfig` 只能是 `service`，指向本扩展命名空间 | 不允许 `clientConfig.url`。平台给每个 webhook 注入 `namespaceSelector`，排除 `kube-system`、`matr-system`、hub 上本扩展命名空间之外的全部 `matr-*` 命名空间与其他扩展的命名空间（按归属标签）。匹配 `secrets`、RBAC 四类对象、内核 API 组、准入策略与 webhook 配置本身的规则一律拒绝。hub 侧只能匹配本扩展 `apiGroups`。`caBundle` 由控制器写入（§7.3） |
| APIService | 组、版本、后端 Service | 组必须在本扩展 `apiGroups` 内，不得与目标集群上已提供的组版本重名；Service 在本扩展命名空间；不允许 `insecureSkipTLSVerify`（附录 A 第 25 条） |

完整规格计入权限摘要；第一道与第三道都按它逐字段核对，运行期只允许改 `caBundle`。

**助手类扩展的取数限制**（按 RFC 0001 §6.5 的 Q21“取数路径”一行）：元数据里 `identity.oauthClient.tokenExchange` 为真的扩展，控制器另做一条核对：它的 ServiceAccount 不得有对本扩展命名空间之外的任何 Kubernetes 资源的读权限，`callbacks` 也必须为空，`clusterAdmin` 必须为假。这样它取集群数据的唯一路径是 `/mcp`（总体设计 4.9 B）。能否在 HolmesGPT 上做到，由验证 9 回答。

**扩展 CRD 的风险等级与重新认证【建议】（Q35）**。RFC 0001 §6.10 的重新认证清单由内核内置，内核自己的 CRD 在代码里声明风险等级；扩展自带的 CRD 交给本文。清单、质询机制与“每次操作各自认证”都以 RFC 0001 §6.10 为准，本文只定扩展怎样声明、内核怎样编译：

- 元数据 `crds[]` 里落点含 hub 的每个 CRD 写 `risk`：`high` 或 `normal`。**必填，没有默认值**：缺失时 `matrctl ext build` 与控制器同步都拒绝。不取“没写即高危”，是因为扩展的 CRD 多半要给租户或 AI 路径写，全部进清单等于全部要求重新认证，mcp 通道也就写不了（RFC 0001 §6.10：mcp 通道上的请求不能满足清单）。
- `risk: high` 的 CRD 必须给出 `reauth[]`，每行与 RFC 0001 §6.10 的格式相同：（资源, 动词, 条件）。API 组固定为该 CRD 的组，只能是本扩展 `apiGroups` 里的组。条件只有两种写法：`{always: true}`；`{fieldsChanged: [...]}`，列出 JSON Pointer，请求改动其中任一字段时才算。不接受任意表达式。附录 B.2 有示例。`risk: normal` 的 CRD 不得有 `reauth[]`。
- 风险等级与 `reauth[]` 计入权限摘要：把 `high` 改成 `normal`、删掉一行或收窄条件都是放宽，要重新批准。
- **由内核编译，不由扩展安装**。扩展控制器把已批准的行写进 RFC 0001 §6.10 那条准入策略的参数对象，先于这些组进入 `/apis` 白名单（§5.5 第 10 步）；卸载时在移出白名单之后才移除（§5.8 第 2 步）。签名者被撤销时保留这些行，取失败即关闭的方向。
- **系统扩展**的这部分以内核版本清单为准，不读包里的申明，理由同“元数据里不出现是不是系统扩展”（§3.3）。RFC 0004 为 provider 资源提出的行（例如创建 `HostAction`、写 `HostRemediation.spec.decision`，RFC 0004 §24 第 8 条）按 RFC 0001 §6.10 的格式并入这份清单，RFC 0001 §6.10 的表里已列出；`ops` 组里的 `EtcdRestore` 等 CRD 由内核安装（上文），属于内核自己的 CRD，按 RFC 0001 §6.10 在代码里声明。
- 成员集群一侧的扩展资源不进清单，与 RFC 0001 §6.10 对成员集群资源的处理相同。

**规范化与摘要**

1. **只由已验签的元数据算出**，不依赖 values 与集群状态。渲染核对只判断“渲染结果是申明的子集”，不产生新的申明（§5.5 第 3 步）。所以 `matrctl ext permissions <版本>` 能离线算出与控制器相同的值。
2. **输入**是一个 `PermissionSet` 对象，字段为：两侧的 `permissions`（通配按上文展开）、`crds`（含 `risk`、`reauth[]` 与 `queryCache`）、`tenantResources`（原样，含 `template`）、`crossNamespaceRefs`、`callbacks`、`mcpRead`、RoleTemplate 的规则与聚合目标、`identity`、`apiRoutes`（除 `timeout`），以及控制器推导出的高危项清单。列表一律按固定的键排序、去重。
3. **序列化**用 RFC 8785 的 JSON 规范化方案（JCS，附录 A 第 27 条），取 SHA-256，写成 `ps1:sha256:<hex>`。前缀 `ps1` 是规范化规则的版本：日后改规则（例如新增一个字段的展开方式）时升为 `ps2`；控制器同时接受当前与上一版前缀，对同一份元数据两版都算，已批准的旧前缀摘要只要与按旧规则算出的值相等就仍然有效，下一次批准时换成新前缀。这样改规则不会让全部已批准的摘要一起失效。
4. 控制器与 `matrctl ext permissions` 共用一个 Go 包。§16 有固定的测试向量：同一份元数据，两处算出同一个值。同一个 Go 包也按成员集群侧申明编译安装身份的 RBAC，agent 一侧的本地编译用它（§4.4 判定标准第 2 条）；§16“成员集群侧本地编译与本地信任根”一行核对两处编译出同一组 RBAC 对象（决定 H-2）。
5. ToolSet 的 `approvedDigest` 用同一套做法，前缀 `ts1`（§11.1）。

### 7.3 三道强制【建议】（Q14）

**第一道：渲染核对（安装与升级时）**

在 Helm 动作的 post-renderer 里对渲染出的对象列表逐个核对，不通过即中止这次 Helm 动作。post-renderer 之后 Helm 还会改写哪些字段，实现时按 §7.8 第 1 点实测（决定 H-8）；下表已经计入源码里看到的两处（附录 A 第 21 条）：

| 核对项 | 规则 |
|---|---|
| 对象种类 | 不得有 CRD（§3.2）；不得有带 `aggregationRule` 的 ClusterRole（由控制器代建，§7.2）；webhook 配置、APIService 按完整规格逐字段核对（含平台注入的 `namespaceSelector`）；其余集群级对象只允许 ClusterRole 与 ClusterRoleBinding（须申明了 `clusterRules`）、Namespace（须在 `extraNamespaces` 里）、`clusterObjects` 里申明的种类与名字 |
| 命名空间 | 带命名空间的对象只能在本扩展命名空间或 `extraNamespaces` 里。没有写命名空间的对象按 Helm 客户端的命名空间（即本扩展命名空间）判断：Helm 在 post-renderer 之后会给它补上 |
| RBAC | Role、ClusterRole 的规则逐条是申明的子集（通配按 §7.2 展开后比较）；绑定的主体只能是本扩展命名空间里申明的 ServiceAccount；`aggregate-to-*` 标签只在 `defaultRoleAggregation` 申明时允许 |
| 工作负载 | ServiceAccount 只能用申明的；镜像按 §3.6 核对并改写（含 `locations[]`） |
| NetworkPolicy | 只能在本扩展命名空间，放行的流量不超出 `ingress[]` 与 `egress[]`。NetworkPolicy 的效果是叠加的（附录 A 第 29 条），一条放行全部的策略就能抵消平台的默认拒绝 |
| 钩子 | 存在钩子而未申明 `helmHooks`，拒绝；钩子里的对象同样过以上各项（Helm 4 默认把钩子交给 post-renderer） |
| 平台标签 | 给所有对象加 `extension.matrspace.com/name` 标签；渲染结果里自带平台保留标签（`matrspace.com/*`）的，拒绝。Helm 自己加的 `app.kubernetes.io/managed-by` 与 `meta.helm.sh/*` 不算违规 |

`matrctl ext build` 用同一段代码在发布前跑一遍，作为提前告警；安装时的这一遍才是强制点（`lookup` 使渲染随集群状态变化）。

**第二道：以安装身份应用（apply 时，由 apiserver 强制）**

Helm 在只持有安装身份令牌的子进程里执行（§3.2、§7.5）。安装身份的权限由申明编译而来，apiserver 据此拒绝申明之外的对象种类，RBAC 的防提权检查拒绝超出申明的 Role。它只受 RBAC 约束，所以拦不住一部分违规。下表写明每类违规由哪一道拦住，§16 的兜底用例按这张表逐项写期望结果：

| 违规 | 第一道 | 第二道 | 第三道 |
|---|---|---|---|
| chart 里带 CRD | 拦 | 拦：安装身份没有 CRD 的写权限 | — |
| 未申明的集群级对象种类 | 拦 | 拦 | — |
| Role、ClusterRole 的规则超出申明 | 拦 | 拦：防提权检查 | — |
| 带 `aggregationRule` 的 ClusterRole | 拦 | 拦：附录 A 第 4 条 | 拦 |
| 申明之外名字或规格的 webhook 配置、APIService、ClusterRole | 拦 | 不拦：`resourceNames` 限不住 create | 拦 |
| 绑定给申明之外的主体（如组 `system:authenticated`） | 拦 | 不拦：防提权检查只看角色内容，不看主体 | 拦 |
| 未申明的 `aggregate-to-*` 标签 | 拦 | 不拦 | 拦 |
| 写到别的命名空间 | 拦 | 拦，除非申明了跨命名空间的规则 | — |
| 未申明的钩子（本命名空间里的 Job） | 拦 | 不拦：基础角色含 Job | — |
| 清单外的镜像 | 拦 | 不拦 | 成员集群上可选的镜像策略拦 |
| 放宽默认拒绝的 NetworkPolicy | 拦 | 不拦 | 拦 |
| 超出申明级别的特权 Pod | 不查 | 不拦 | 拦：Pod 安全标签 |
| 申明了 `clusterAdmin` 时的越界 | 只拦 CRD、镜像、平台保留标签 | 不拦 | 只拦平台标签、命名空间的归属与 Pod 安全标签 |

**第三道：运行期护栏**

| 护栏 | 做法 |
|---|---|
| Pod 安全 | 扩展命名空间带 `pod-security.kubernetes.io/enforce: <申明的级别>`；只有 `matr-applier-system`、`matr-applier-tenant`（RFC 0002 §6.3 的 `system.guards`）与扩展控制器能改这个标签（总体设计 4.3 第 6 条的同一条策略）。成员集群上的放行主体另加 `matr-installer`（RFC 0002 §7.2 受限档策略表的“Pod 安全”一行）。成员集群上的扩展命名空间由 `matr-installer` 创建（RFC 0002 §7.3，裁定 U0003-5）：先写本扩展的护栏参数对象，再创建 `matr-ext-<名>`（hub 这个集群上为 `matr-ext-<名>-cluster`）与元数据 `extraNamespaces` 里申明的命名空间，然后才创建安装身份与它的 RBAC；命名空间带 `extension.matrspace.com/name` 标签与申明级别的 Pod 安全标签，不带租户归属标签 `matrspace.com/owner`，并建一条默认拒绝入站的 NetworkPolicy；名字只取自已验签的扩展名与元数据；卸载时按 §5.8 第 6 条保留并标为已卸载 |
| 准入策略 | hub 与成员集群各内置一组 ValidatingAdmissionPolicy，匹配请求者为某个扩展的安装身份或扩展命名空间内 ServiceAccount 的请求：① 不得创建或修改申明之外名字或规格的 webhook 配置、APIService、ClusterRole、ClusterRoleBinding；webhook 配置在运行期只允许改 `caBundle`；② RoleBinding 与 ClusterRoleBinding 的主体只能是本扩展命名空间里申明的 ServiceAccount（内核版本清单可以为系统扩展开例外，例如 provider 在 `matr-capi-*` 里绑定 `matr-hosts` 里的主机身份，§12.1）；③ 创建的 ClusterRole 未申明时不得带 `aggregate-to-*` 标签，一律不得带 `aggregationRule`；④ 扩展命名空间里的 Pod 只能使用申明的 ServiceAccount；⑤ 只有安装身份能写带 `owner: helm` 标签的 Secret（Helm 的 release 记录，附录 A 第 21 条），扩展的工作负载不能篡改它；⑥ NetworkPolicy 不超出申明；⑦ 不得修改带平台管理标签的对象；不得修改命名空间的 Pod 安全标签与归属标签。写法见表后；在纳管集群各发行版上能否这样匹配，按 §7.8 第 3 点在阶段一原型时实测（决定 H-4） |
| 网络 | 默认拒绝入站，适用于 hub、成员集群与 `extraNamespaces`。放行：hub 上网关到 APIRoute 后端的端口；`ingress[]` 申明的端口与来源；申明了 webhook、APIService 或转换 webhook 的，这些端口对全部来源放行。NetworkPolicy 的对端只能是 Pod 选择器、命名空间选择器或地址段（附录 A 第 26 条），kube-apiserver 通常不是集群里的普通 Pod，纳管集群的控制面地址平台也不知道，所以不尝试按来源选择 kube-apiserver；webhook 端口的安全靠 TLS（apiserver 按 `caBundle` 校验服务证书），扩展不得在这些端口上提供别的接口。hub 侧另有默认拒绝出站（§7.2）；放行 kube-apiserver 的写法随 CNI 而定（`matrctl` 引导的 hub 现为 Cilium 1.20，决定 S-1、T-4；用 Helm 装在已有集群上的 hub 随用户的 CNI），实现时按 §7.8 第 7 点实测（决定 H-8） |
| 镜像（可选，成员集群） | 扩展命名空间里的 Pod 与 Job 只能用镜像清单里的 digest。它覆盖 `runtime: true` 的镜像，弥补第一道的盲区；覆盖不到 §3.6 里“镜像未钉 digest”的那些 |
| CRD 升级安全 | 升级时对每个 CRD 做兼容性检查，规则采用 OLM v1 的禁止清单（附录 A 第 12 条），版本的删除按下面的规则；不通过即拒绝升级。1.0 内不提供跳过检查的开关 |
| CRD 归属 | 见下 |
| 跨命名空间引用（可选） | 申明了 `crossNamespaceRefs` 的字段，平台提供一条准入策略模板，核对请求者对被引用对象的权限（§7.7） |

**准入策略的写法**。“按请求者是哪个扩展，取该扩展的参数”没有现成的单一写法：参数引用用选择器匹配到多个参数对象时，全部求值、结果取与；`ValidatingAdmissionPolicyBinding` 在 v1 里没有 `matchConditions`（附录 A 第 24 条）。成员集群在受限档下任何应用身份对 ValidatingAdmissionPolicy 及其绑定都没有写权限，RFC 0002 §7.2 护栏 7 不为扩展开例外（只有下文的退路启用时，`matr-installer` 才本地创建绑定），所以写法是“固定策略加参数”（跨 RFC 的工作裁定 U0002-1，§18 第 25 条）。本文的写法，两侧相同：

- 每类护栏一条策略，加**一个**按参数对象列表匹配的绑定（`paramRef.selector` 选中带 `extension.matrspace.com/guard-params` 标签的参数对象）。成员集群上这些策略与绑定都随 agent chart 安装；hub 上随内核安装。每个 Installation 只新增一个参数对象（集群级，记着安装身份的名字、扩展命名空间、申明里的名字与规格清单），不新增绑定：`matr-installer` 与扩展控制器都只写参数对象。
- 策略的 `matchConditions` 可以读 `params`（附录 A 第 24 条），用它判断请求者是否属于这个扩展：用户名等于参数里的安装身份，或以 `system:serviceaccount:<参数里的扩展命名空间>:` 开头。不属于时对这个参数对象跳过；选择器选中的其余参数对象各自跳过，结果取与之后只剩请求者所属扩展的那一份在起作用。这是按附录 A 第 24 条的推断（`matchConditions` 读得到 `params`，所以对每个参数对象各求一次），未实测，并入 §7.8 第 3 点。不成立时两侧都退回“每个 Installation 一个绑定”：hub 一侧由扩展控制器创建；成员集群一侧同样退回每个 Installation 一个绑定，由 `matr-installer` 本地创建，约束见 RFC 0002 §7.2 护栏 7 的退路。这个退路只在 §7.8 第 3 点实测不通过时启用。
- **参数先于身份**。请求者所属扩展的参数对象不存在时，`matchConditions` 对谁都不成立，策略整个跳过。所以参数对象必须先于安装身份与扩展命名空间创建，后于它们删除（§5.5 第 5 步、§5.8 第 4 步），成员集群一侧由 `matr-installer` 按同一顺序执行。
- **谁写参数**。hub 上由扩展控制器写。成员集群上由 `matr-installer` 依据已验签的元数据写，不取 hub 给的值；受限档下参数只能在随 chart 安装的固定规则之内收窄（例如只列本扩展申明的名字与规格），不能放宽固定规则本身，固定规则里另有一条核对参数对象的内容。
- 每个被匹配的请求要对每个参数对象各求一次 `matchConditions`，扩展数多时开销随之增长，规模随 §16 的压测确认。
- Pod 与 Job 的镜像策略用带命名空间的参数对象，放在扩展命名空间里，`paramRef.namespace` 留空，即按被准入对象所在的命名空间取参数；这时绑定不得匹配集群级资源（附录 A 第 24 条）。
- §7.6 的 RoleTemplate 策略用同一种写法。

**CRD 归属**

- 一个 CRD 只属于一个 Installation。平台应用的每个 CRD 带注解 `extension.matrspace.com/installation-uid`，值为所属 Installation 的 UID。内核与 hub 引导流程装的 CRD（含内核依赖 cert-manager 的 CRD）进同一张归属表，注解值为 `kernel`。
- 应用前，同名 CRD 已存在而注解不是本 Installation 的 UID 时，按元数据里该 CRD 的 `onExisting`：

| `onExisting` | 做法 |
|---|---|
| `Fail`（默认） | hub 上拒绝安装，置 `Compatible=False, reason=CRDConflict`；成员集群上该集群记为“跳过：CRD 冲突” |
| `UseExisting` | 已有 CRD 提供的版本覆盖申明需要的版本，就直接用，不修改它，卸载时不碰它；不覆盖时按 `Fail` 处理 |
| `Adopt` | 只在已有 CRD 没有归属注解（不属于内核或别的 Installation）且通过下面的升级安全检查时接管；列为高危项；要管理员在 `spec.crdAdoption` 里逐集群确认。接管来的 CRD 不受 `deleteCRDs` 影响 |

- 以 `.matrspace.com` 结尾的组只允许 TrustRoot `matrspace` 签名的包拥有；内核 API 组（含平台保留的虚拟资源组 `observability.matrspace.com`，§7.2）与 `*.ext.matrspace.com` 下的组，任何扩展都不能拥有。

**CRD 版本的删除**。OLM 禁止的是删除已存储的版本；本文还要保住回滚（总体设计 4.7 规则 3）。一个版本可以从 CRD 里删除，当且仅当：

1. 它已不在该 CRD 的 `status.storedVersions` 里。存储版本的迁移由内核负责（总体设计 3.2、4.6）；内核自带的迁移器在阶段三交付，此前一律不允许删除版本。
2. 新包的元数据为它写明 `lastUsedBy`（最后一个用到它的扩展版本），且新版本 `upgrade.from` 范围的下界高于 `lastUsedBy`。回滚目标也限在这个范围内（§5.7），所以回滚窗口里的旧组件仍能用到它需要的版本。

**转换 webhook**。上游 CRD 常带转换 webhook（Cluster API 的各 CRD 就是，附录 A 第 22 条），而 CRD 先于 chart 安装，此时转换服务还不存在：

- CRD 的 `spec.conversion.webhook.clientConfig` 只能是 `service`，由控制器改写到本扩展命名空间；不允许 `url`。
- `caBundle` 由控制器从签发该服务证书的 CA 写入，用单独的字段管理者 `matr-extension-cabundle`，与 server-side apply 的主字段管理者分开。上游用 cert-manager 的 `inject-ca-from` 注解注入 CA 的，`matrctl ext build` 去掉这个注解。准入 webhook 的 `caBundle` 同样由控制器写入。
- 升级分两步（§5.6）：先应用不新增提供版本的 CRD；chart（含新的转换服务）就绪后，再应用新增版本的 CRD。

### 7.4 高危项【建议】

高危项在安装界面单独成段、醒目展示，并逐项说明后果。总体设计 4.7 列了六类，本文补十类；前两类排在最前：

| 高危项 | 来源 | 后果说明（界面文字的要点） |
|---|---|---|
| 等同集群管理员 | 本文 | 扩展可以在这个集群上做任何事；平台的权限检查对它不再起约束作用（§7.2） |
| 等同特权（控制器推导） | 本文 | 扩展可以在宽松的命名空间里起 Pod、创建 PersistentVolume、改节点或注入容器，效果等同特权工作负载，与它申明的 Pod 安全级别无关 |
| 集群级 RBAC | 总体设计 | 扩展可以读写全部命名空间里的这些资源；成员集群一侧含 Secret 的读时另写明“能读到 `matr-system` 里 agent 的私钥，冒充本集群接入 hub”（RFC 0002 §7.4） |
| 准入 webhook | 总体设计 | 扩展能拦截或改写所列资源（按申明的 `rules` 列出）的每一次写入，并看到对象的完整内容；它不可用而 `failurePolicy` 为 `Fail` 时，这些写入会失败 |
| APIService | 总体设计 | 扩展在 apiserver 里提供所列的组与版本 |
| 本扩展 API 组之外的 CRD | 总体设计 | 卸载时这些 CRD 默认保留；与其他扩展冲突时拒绝安装 |
| Helm 钩子 | 总体设计 | 安装与升级时会运行一次性任务 |
| 特权工作负载 | 总体设计 | 扩展命名空间的 Pod 安全级别放宽到 `baseline` 或 `privileged`，可以访问宿主机 |
| 跨命名空间的规则 | 本文 | 扩展可以写所列命名空间（或全部租户命名空间）里的资源 |
| 额外的命名空间 | 本文 | 扩展创建并占用这些命名空间；它们自动加入 Project 不可引用的保留名单（总体设计 4.3 第 2 条） |
| 其他集群级对象 | 本文 | 扩展创建所列的集群级对象（例如 StorageClass），它们影响整个集群 |
| 并入默认角色 | 本文 | 集群里持有 Kubernetes 默认 `admin`、`edit`、`view` 角色的人会自动获得这些权限 |
| 聚合角色 | 本文 | 扩展的某个 ClusterRole 会自动收集带指定标签的规则 |
| 对全部来源开放的入站 | 本文 | 集群里任何 Pod 都能访问扩展的这些端口 |
| 跨命名空间引用 | 本文 | 租户可以在自己的 CR 里引用别的命名空间的对象，扩展会以自己的权限去读它（§7.7） |
| 接管已有 CRD | 本文 | 集群里已有的同名 CRD 归这个扩展管理，它的 schema 会被改写 |

安装界面另外列出 Installation 自己的作用范围：选中的集群、是否包括 hub 这个集群（§5.12）、下发的机密（§5.9）。

“扩展服务不得用自己的 ServiceAccount 代用户写 Kubernetes 资源”（总体设计 4.9 A）没有技术手段能区分“代谁写”。本文的处理是：对租户命名空间的写权限一律归入“跨命名空间的规则”这一高危项；扩展开发文档写明，以用户身份的写只能经回调（§8.7）；跨命名空间引用的约束见 §7.7。

### 7.5 安装身份【建议；成员集群侧的 RBAC 编译已定（决定 H-2）】（Q15）

**hub 侧**

- 每个 Installation 一个 ServiceAccount `matr-install-<名>-hub`，在 hub 的专用命名空间 `matr-ext-install` 里，由扩展控制器创建。它**不在扩展命名空间里**：Pod 只能使用同一命名空间的 ServiceAccount（附录 A 第 29 条），所以扩展的工作负载即使有本命名空间 Pod 的创建权限，也借用不了它。Installation 上没有可以指定它的字段（§7.1 OLM 的教训）。
- `matr-ext-install` 里只放安装身份，不与回调身份（`matr-ext-callback`，§8.7）同处。网关要为回调身份取令牌，它的 `serviceaccounts/token` create 只对 `matr-ext-callback` 里逐个列名的回调身份有（§8.7 的 Role `matr:gateway-token:<名>`，裁定 U0001-2），本来就签不出安装身份的令牌；两类身份再分放两个命名空间，是纵深防御：列名出错，或日后有人按命名空间放开网关的这项权限，也覆盖不到安装身份。按现在的划分，只有扩展控制器对 `matr-ext-install` 有 `serviceaccounts/token` 的 create，网关对它没有任何权限。
- 它的权限由申明编译：
  1. 基础角色，经 RoleBinding 授予，只在本扩展命名空间内：常见工作负载与配置对象的读写，含 Helm 记录 release 用的 Secret（Helm 的默认存储驱动是 Secret，附录 A 第 8 条），以及 kstatus 就绪等待要读的资源（是否够用，实现时按 §7.8 第 2 点实测，决定 H-8）。
  2. 申明的命名空间规则与集群规则本身。安装身份必须**自己持有**这些规则，才能通过防提权检查去创建授予它们的 Role 与绑定；它不持有 `escalate` 与 `bind`。
  3. 申明的高危对象种类（webhook 配置、APIService、额外命名空间里的对象）的写权限；名字与规格的限制由第三道的准入策略补上（`resourceNames` 限不住 create）。
  4. 申明了 `clusterAdmin` 的，直接绑定 `cluster-admin`。
- 控制器经 TokenRequest 为它取 10 分钟的令牌，只交给执行 Helm 动作的子进程（§3.2），构造 Helm SDK 的客户端（`Configuration.Init` 接受任意的 REST 客户端来源，附录 A 第 8 条）。令牌不挂进任何 Pod。
- CRD 与聚合角色不由安装身份应用，由控制器自身完成（§5.5 第 7 步；CRD 的影响面是全集群，核对放在控制器里集中做）。
- **Helm 的 release 记录**。工作假设：记录留在扩展命名空间，由第三道的准入策略禁止扩展的工作负载写带 `owner: helm` 标签的 Secret。按 Helm v4.3.2 源码，存储驱动的命名空间取自 `Configuration.Init` 的参数，与 release 的命名空间分开（附录 A 第 21 条），所以记录可以移出扩展命名空间；两者不同时升级、回滚、卸载与就绪等待是否都正常，未实测，并入 §7.8 第 4 点。

**成员集群侧**（RFC 0002 §7.1、§7.3；成员集群一侧怎样执行以 RFC 0002 为准）

- 每个 Installation 在每个目标集群一个 ServiceAccount `matr-install-<名>`，在 `matr-system` 里，由 agent 的 `matr-installer` 身份创建；它在扩展命名空间里的权限经 RoleBinding 授予。回调身份（§8.7，候选 A）同样在 `matr-system`，同样由 `matr-installer` 创建。扩展的工作负载因此同样借用不了它们。
- RBAC 的编译规则与 hub 侧相同，另受 RFC 0002 §7.3 的底线约束（本文 §7.2 的“成员集群侧另行禁止”写的就是这条底线）。由谁编译按 §4.4 取 L（决定 H-2）：agent 从已验签的元数据本地编译；实现时 §4.4 判定标准第 2、3 条做不到、经修订改取 H 时，由 hub 编译后随 Bundle 下发。
- `matr-installer` 以这个身份的令牌执行 Helm；`matr-installer` 自己只用于写本扩展的护栏参数对象、创建扩展命名空间与安装身份、应用 CRD 与安装身份的 RBAC（RFC 0002 §7.3），以及创建回调身份（RFC 0002 §7.1）。
- hub 这个集群作为成员集群侧目标时的名字见 §5.12。

**它能保证什么**：chart 的内容超不出申明（apiserver 强制，申明了 `clusterAdmin` 的除外）；渲染核对与安装身份互为兜底，各自拦什么见 §7.3 的表。**它保证不了什么**：申明本身是否合理，要靠管理员审阅；控制器与 agent 自身被攻破时这一层不存在（控制器要能创建安装身份的 RBAC，它本身有 `escalate` 与 `bind`），所以控制器对包内容的解析与渲染放在子进程里（§3.2）。

### 7.6 扩展携带的 RoleTemplate【细化】

总体设计 4.7 的三条限制落实为：

- 规则只能引用：本扩展 `apiGroups` 里的组；本扩展的虚拟权限点组 `<名>.ext.matrspace.com`（§8.5）；`roleTemplates.extraResources` 里显式列出的其他资源（例如前端要读的 Pod 与事件，列出即展示）。
- 不得有通配符，不得有 `escalate`、`bind`、`impersonate` 及 `impersonate:`、`impersonate-on:` 开头的动词（与 RFC 0001 §10.3 对内置模板的限制相同）。
- 对象名以 `<扩展名>.` 开头，避免与其他扩展和内置模板撞名。
- **聚合进平台内置角色**：RoleTemplate 的 `spec.aggregateTo[]` 列出它要并入的内置角色（如企业空间成员、项目开发者）。这部分在安装界面逐条展示，并计入权限摘要（§7.2）；没有列出的，只能由管理员手工把它加进自定义角色（1.0 内自定义角色只有平台管理员能建，RFC 0001 §10.1）。签名者被撤销后，它不再参与新的聚合（§4.7）。
- 核对在两处：控制器在 §5.5 第 3 步核对；hub 上一条准入策略对带 `extension.matrspace.com/name` 标签的 RoleTemplate 再核对一次（通配符与禁用动词直接判断；组名按参数对象里该扩展的组名单判断，写法同 §7.3），防控制器代码遗漏。

### 7.7 能做到的与做不到的

| 能做到 | 做不到 |
|---|---|
| 安装与升级应用的对象不超出申明 | 证明扩展的行为与描述一致（签名只证明来源） |
| 扩展工作负载的 RBAC 不超出申明 | 约束申明了 `clusterAdmin` 的扩展（第二道对它不起作用，§7.2） |
| 扩展命名空间的 Pod 安全级别不超出申明 | 阻止扩展在申明的权限内代任意用户写（只能把这类权限列为高危，§7.4） |
| 申明变化必须重新批准 | 约束 operator 在运行期、在别的命名空间创建的工作负载（那些命名空间按自己的 Pod 安全标签；这类申明归入“等同特权”） |
| 对申明了的跨命名空间引用，在准入时核对请求者的权限 | 发现扩展在没有申明的字段里做跨命名空间引用（只能由契约条款与评审约束） |
| | 在 hub 被攻破时保护成员集群（受限档的纳管集群除外：§4.4 已取候选 L，决定 H-2） |
| | 约束系统扩展经内核版本清单获得的例外（§12.1；裁定 U0003-9）。集群生命周期系统扩展的例外第 1 项（RFC 0004 §17.7）让 Cluster API core 与 kubeadm provider 在集群范围读写 Secret，读这一侧限不住；这个扩展的任一身份失守，即可读 hub 上全部 Secret，含 `matr-keys` 的签名密钥、`matr-pki` 的中间 CA 私钥与 `matr-identity`，等同 hub 失守 |

**跨命名空间引用（代理人混淆）**。多租户下最常见的扩展漏洞是：租户在自己的命名空间里建一个扩展的 CR，在里面引用另一个命名空间的 Secret 或 ConfigMap，扩展控制器用自己的集群级权限去读写，越过了租户边界。总体设计 4.3 第 5 条对平台自己的 CR 要求做引用校验；Flux 的多租户锁定用 `--no-cross-namespace-refs`（附录 A 第 13 条）。本文对扩展的约束：

1. **契约条款**（写进扩展开发文档）：租户可写的 CRD 默认不得跨命名空间引用。
2. 确需跨命名空间引用的字段，在元数据的 `crossNamespaceRefs[]` 里申明：CRD、字段路径（JSON Pointer）、被引用的种类。计入权限摘要，安装界面列为高危。
3. 平台为申明的字段提供一份准入策略模板：创建或修改时，用 ValidatingAdmissionPolicy 的 `authorizer` 对请求者做被引用对象的访问检查（这一能力见 RFC 0001 附录 A 第 9 条与本文附录 A 第 24 条），不通过即拒绝。
4. `matrctl ext build` 遇到 CRD schema 里名为 `namespace` 的字段、而它不在 `crossNamespaceRefs` 里时给出告警。
5. §16 有一个参照用例：租户 A 用 CR 引用租户 B 的 Secret，被拒绝。一方扩展用它做回归。

总体设计 4.7 的结论不变：上述机制交付之前，不对外承诺“最小权限”。交付之后对外的说法是“扩展的权限不超出安装时批准的申明”，而不是“最小权限”。

### 7.8 调研的余项

实现阶段要实测或补查的几点，不是定稿的前提（决定 H-8）；每点写明通过标准、不通过时的退路与时点。结论出来前按 §7.3、§7.5、§5.14 现写的工作假设实现；不通过时走表里的退路，退路要改 §7.2 等契约的，按定稿后的修改规则先写决定再改（见评审记录）：

| # | 问题 | 通过标准 | 不通过时 | 时点 |
|---|---|---|---|---|
| 1 | Helm 4 在 post-renderer 之后还会改写哪些字段。源码里看到两处：给没有命名空间的对象补命名空间；加归属标签与两个注解（附录 A 第 21 条） | 用覆盖全部常见种类的测试 chart，比较 post-renderer 拿到的对象与 apiserver 上最终的对象，差异只有上述两处 | 第一道只核对种类、命名空间、RBAC 与镜像，其余字段的差异由第二道与第三道兜底，§7.3 的表相应改写 | 阶段二扩展框架后端的 Installation 上线之前（A 线），最迟 v0.6（§16） |
| 2 | 安装身份以受限权限执行 Helm 时，就绪等待要读哪些资源，基础角色是否够用 | §16 列出的一方扩展在基础角色加各自申明下，安装、升级、回滚的就绪等待全部成功 | 基础角色补上所缺资源的只读，只在扩展命名空间内 | 阶段二扩展框架后端的 Installation 上线之前（A 线），最迟 v0.6（§16） |
| 3 | §7.3 准入策略的写法（一个按参数对象列表匹配的绑定，策略的 `matchConditions` 经 `params` 按请求者用户名前缀判断所属扩展）是否按预期工作：选择器选中多个参数对象时，不属于该扩展的参数对象是否各自跳过；在纳管集群上是否都可用（版本下限见总体设计 7.1） | 一个集群装 20 个扩展的参数对象，每个扩展的违规请求只被它自己的参数拒绝、合规请求不被别的扩展的参数拒绝；F 线纳管测试矩阵里的每种发行版上，§16 的第三道用例全部通过 | hub 与成员集群两侧相同，都退回每个 Installation 一个绑定：hub 上由扩展控制器创建，成员集群上由 `matr-installer` 本地创建（RFC 0002 §7.2 护栏 7 的退路；裁定 U0002-1） | 阶段一原型，同 RFC 0002 §17 V-R6；B 线负责，本文一侧 A 线合做，纳管矩阵部分用 F 线的纳管测试矩阵（决定 H-4） |
| 4 | Helm 的存储命名空间与 release 命名空间不同时，整条路径是否正常 | 安装、升级、回滚、卸载、中断后的状态识别都正常 | release 记录留在扩展命名空间，靠第三道的 ⑤ 保护（现在的工作假设） | 阶段二扩展框架后端的 Installation 上线之前（A 线），最迟 v0.6（§16） |
| 5 | Helm 4 的动作中途被杀，release 记录是否停在 `pending-*` | §16 的“每一步杀掉控制器”用例里，每次都能在重启后识别出中断 | 控制器在每次 Helm 动作前在 Installation 上写一个“进行中”的注解，动作完成后清除，以它为准 | 阶段二扩展框架后端的 Installation 上线之前（A 线），最迟 v0.6（§16） |
| 6 | 一方扩展能否按本文的申明格式表达 | 用 `matrctl ext build` 的核对代码跑一遍：Cluster API core 加 kubeadm bootstrap 与 control-plane 两个 provider、Flux、prometheus-operator、GPU Operator，列出全部违规项，逐项确认能用 §7.2 的某种写法表达（含 `clusterAdmin`），并能装上。前两者的上游清单已核对（附录 A 第 22、23 条），后两者未核对 | 修订 §7.2，再跑一遍 | 阶段一试跑，阶段二接管之前写定，同 RFC 0004 §23；C 线（例外表）与 A 线（核对代码）合做；打包安装的端到端用例在 v0.6（§16；决定 H-4） |
| 7 | hub 侧默认拒绝出站时，放行 kube-apiserver 的写法 | 在选定的 CNI 上，按控制面节点地址段放行 apiserver 端口后，扩展 Pod 访问 `kubernetes.default` 正常 | 换用该 CNI 支持的写法；仍不行时 hub 侧的出站限制只放行到控制面节点的全部端口，文档写明 | 阶段二扩展框架后端的 Installation 上线之前（A 线），最迟 v0.6（§16） |

---

## 8. APIRoute 的身份与授权

### 8.1 路由的声明与生成【建议】

路由写在元数据的 `apiRoutes` 下。控制器据此生成一个 APIRoute 对象（集群级，对象名等于扩展名，所有路由在一个对象里）；只有控制器能写它（总体设计 4.7 第 1 条）。

```yaml
apiRoutes:
- name: chat
  path: /v1/workspaces/{workspace}/projects/{project}/chat   # 相对于 /ext/<扩展名>
  methods: [POST]
  scope: project                # platform | cluster | workspace | project
  permission: {resource: chat, verb: use}                     # §8.5；可省略，见下
  backend: {service: assistant-api, port: 8443}
  timeout: 300s                 # 默认 30s，上限 300s
  stream: sse                   # none | sse | websocket
  mcp: false                    # 是否允许 ToolSet 经 mcp 通道调用（§11.2）
```

- 路由的全部字段（`timeout` 除外）计入权限摘要（§7.2）。
- **`permission` 可以省略**。省略时，这条路由按内核权限点 `extension.matrspace.com` / `apiroutes/admin` / `use`（资源名为扩展名）做访问检查，只对平台管理员开放（总体设计 4.7 第 3 条“未声明对应关系的路由只对平台管理员开放”），后端仍是这条路由声明的 `backend`。
- **没有匹配到任何路由的** `/ext/<名>/...` 请求，网关直接返回 404，不转发。
- 响应受 4.1 第 5 条硬约束与 RFC 0001 §5.5 的处理：网关覆盖写入安全响应头、删除 `Set-Cookie`、限制重定向、非白名单 `Content-Type` 按附件下发。扩展后端不能经 `/ext` 向浏览器提供页面或脚本，前端代码只走 ui 制品（§9.5）。
- WebSocket 路由同样校验 `Origin`（总体设计 4.8）；长连接设最长寿命，默认 60 分钟。流式路由上的凭据续期见 §8.3。

**路径的规范化与匹配**。网关按路由的权限点做访问检查，后端用自己的路由器再解析一次路径；两边对 `..`、编码的斜杠等处理不同时，就会出现“检查的是 A 路由，执行的是 B 处理器”。所以匹配是一个确定的算法，转发的路径与匹配的路径逐字节相同：

1. **规范化即拒绝**。`/ext/<名>` 之后的路径含下列任一项，网关返回 400，不做“解码后再匹配”：`.` 或 `..` 段；空段（连续的 `/`）；结尾的 `/`（根路径除外）；编码的 `/`、`\`（`%2F`、`%5C`，不分大小写）；未编码的 `\`；`;`（一些后端框架把它当作路径参数的分隔符）；`%00`；不能解码为 UTF-8 的字节。不做大小写折叠。
2. **模板**。路径按 `/` 分段。字面段精确匹配。`{名}` 匹配恰好一个非空段，字符限于 `[A-Za-z0-9._~-]`；只允许在末尾用一个 `{名...}` 匹配余下的全部段。`{cluster}`、`{workspace}`、`{project}` 是保留参数，网关据此解析作用域并校验对象存在（§8.5）；其余参数自由。
3. **重叠检查**以（方法, 路径模板）为单位：同一方法下，只要存在一条两个模板都能匹配的具体路径，安装即拒绝。所以任何请求至多匹配一条路由，不需要优先级。同一路径挂 GET 与 DELETE 两条路由是允许的。
4. **转发**。转发给后端的路径是规范化检查通过后的原始字节，去掉 `/ext/<名>` 前缀；查询串原样转发。后端还要核对自己分派到的路由名等于凭据里的 `route`（§8.4 第 5 点）。

**按扩展的上限**（初值，待压测，§16）。一个慢或恶意的后端不能占满网关的连接与隧道：每个扩展在 `/ext/<名>` 上有并发连接数与长连接数的上限，在内部监听端口上有回调的每秒请求数上限（§8.6）。超出返回 429，不计入用户本人的限流。初值按网关副本计，不跨副本汇总：每个扩展在每个副本上，`/ext/<名>` 的并发请求至多 500 个，其中长连接（`stream` 为 `sse` 或 `websocket`）至多 200 个；内部监听端口上的回调至多每秒 100 个请求、突发 200 个（决定 H-7）。

**APIRoute 的字段**

| 字段 | 内容 | 谁写 |
|---|---|---|
| `spec.extensionVersion` | 生成它的扩展版本 | 扩展控制器 |
| `spec.routes[]` | 每条路由：`name`、`methods`、分段后的路径模板、`scope`、解析后的权限点（组、资源、动词；省略时为 `apiroutes/admin`）、`backend`（Service、端口、服务证书的 SAN）、`timeout`、`stream`、`mcp` | 扩展控制器 |
| `spec.limits` | 上面的按扩展上限 | 扩展控制器（取平台默认值） |
| `spec.suspended` | 为真时网关对全部路由返回 403（§4.7） | 扩展控制器 |
| `status` | `observedGeneration`；条件 `Ready`（后端 Service 存在、服务证书已签发）；逐条路由的错误 | 扩展控制器。网关只读，不写 etcd |

### 8.2 后端与连接【细化】

- 后端只能是本扩展命名空间内的 Service（总体设计 4.7 第 1 条）。
- **mTLS**：控制器用集群内签发器（cert-manager，内核依赖）为每个后端 Service 签发服务证书，签发者是平台根 CA 下的一个专用中间 CA（“扩展服务中间 CA”）；证书写进 Secret `matr-route-tls-<service>`，经平台注入的 values 键告诉 chart。网关以自己的客户端证书（同一中间 CA，URI SAN 为 `matr:gateway`）连接后端；后端只接受这个客户端证书。这张客户端证书由扩展控制器创建 Certificate `matr-ext-client`，经扩展服务中间 CA 的集群级签发器申请，落在 `matr-gateway-certs` 的 Secret `matr-ext-client-tls`，网关热加载；网关本来就能读这个命名空间的 Secret，不新增权限（裁定 U0003-9）。SDK 的 Go 中间件（§8.4）封装这一步。hub 上扩展的准入 webhook 与转换 webhook 的服务证书也由这个中间 CA 签发：Secret 名为 `matr-webhook-tls-<service>`，在本扩展命名空间里，经平台注入的 values 键告诉 chart；90 天，剩 30 天时续签；webhook 配置与 CRD 转换配置的 `caBundle` 由控制器写入（§7.3；决定 H-4）。成员集群侧扩展的 webhook 证书不由这个中间 CA 签发（它的私钥只在 hub），由 B 线随 agent 的扩展应用器实现写定（跟进项，决定 H-8），约束三条：签发用的私钥只在该成员集群内；`caBundle` 由 `matr-installer` 以单独的字段管理者写入；Secret 名同为 `matr-webhook-tls-<service>`。
- **证书清单与根 CA 的更换归 RFC 0002**（总体设计 4.6 表后、11.5）。扩展服务中间 CA 并进 RFC 0002 §4.3 的层级，作为根 CA 之下的第五个中间 CA，不另立一套恢复与更换规则：PKI 归档、`matrctl pki rotate` 的换发、根 CA 的三阶段更换（RFC 0002 §4.7）与用 Helm 装的 hub 上的 `matrctl pki import`（RFC 0002 §4.3 末）都覆盖它。按 RFC 0002 §4.3 的“cert-manager 签发器的落点”，它的私钥放在 `matr-pki-ext`，经 cert-manager 的集群级签发器使用，这个命名空间只放这一个 CA 的 Secret，只有扩展控制器能向它申请证书（工作假设，按 RFC 0002 §17 的 V-R8 核实）。
- **两张 `matr:gateway` 证书**。网关另有一张隧道客户端证书（RFC 0002 §4.3：网关中间 CA 签发，30 天，由注册控制器签发），主体备用名同为 `matr:gateway`。两张证书的签发者不同，验证方各只以自己那一个中间 CA 为信任锚：agent 校验隧道内层只认网关中间 CA（RFC 0002 §4.3），扩展后端只认扩展服务中间 CA（§8.4）。所以拿到其中一张，也当不了另一张用：扩展服务中间 CA 签出的证书连不上任何 agent 的隧道，隧道客户端证书也连不上扩展后端。
- **四类证书**（初值，补进总体设计 4.6 的证书与密钥清单，§19 第 45 条）。证书清单归 RFC 0002 §4.3（裁定 x-01）；其中“网关内部监听端口的服务证书”一行已按裁定 U0003-6 由 RFC 0002 §4.3 补进它的清单，本文按裁定的内容抄在这里：

| 证书 | 签发者 | 有效期 | 轮换 | hub 丢失后 | 到期告警 |
|---|---|---|---|---|---|
| 扩展服务中间 CA | 平台根 CA，由 `matrctl` 签出（根 CA 私钥不进 etcd，RFC 0002 §4.3） | 3 年 | 由 `matrctl pki rotate` 换发，新旧并存一个后端证书的有效期：新中间 CA 先写进各扩展命名空间的 `matr-ca`，之后才改由它签发网关客户端证书、网关内部监听端口的服务证书与各后端的服务证书；旧的留在 `matr-ca` 里，直到它签出的证书全部过期 | 随 PKI 归档与备份集恢复（RFC 0002 §4.7） | 有，hub 侧检查；剩 1 年时告警，与 RFC 0002 §4.3 的中间 CA 相同 |
| 网关客户端证书 | 扩展服务中间 CA（集群级签发器）；Certificate `matr-ext-client` 由扩展控制器创建，Secret `matr-ext-client-tls` 在 `matr-gateway-certs` | 90 天 | cert-manager 自动续签，本文把续签点设在剩余 30 天时（初值）；网关热加载 | 用恢复的中间 CA 重新签发 | 有，hub 侧检查 |
| 网关内部监听端口的服务证书 | 扩展服务中间 CA（集群级签发器）；Certificate 由扩展控制器创建，Secret `matr-gateway-internal-tls` 在 `matr-gateway-certs` | 90 天 | 剩 30 天时续签；网关热加载 | 同上 | 有，hub 侧检查 |
| 各后端的服务证书；hub 上扩展的准入 webhook 与转换 webhook 的服务证书（Secret `matr-webhook-tls-<service>`，决定 H-4） | 扩展服务中间 CA | 90 天 | 同网关客户端证书；后端按 Secret 的更新重新加载 | 同上 | 有，hub 侧检查；随扩展的状态上报 |

- **网关内部监听端口的服务证书**（裁定 U0003-6）。主体备用名为内部 Service 的 DNS 名，以及 `*.<无头 Service>.<网关命名空间>.svc`：后者让 SDK 的回调客户端按 `rep` 直连某个副本（§8.3）时也能校验通过。它与网关客户端证书都放在 `matr-gateway-certs`，网关本来就能读这个命名空间的 Secret，不新增权限。扩展后端以 `matr-ca` 里的扩展服务中间 CA 校验它（§8.4），所以内部监听端口上出示别的中间 CA 签出的服务证书，后端一律不接受。

- **网络**：扩展命名空间默认拒绝入站，只放行网关 Pod 到后端端口，以及申明的入站（§7.3）。总体设计 4.1 已把“所选 CNI 执行 NetworkPolicy”列为安装前提，hub 同样适用。
- 转发的请求头按白名单构造（与 RFC 0001 §5.1 第 3 点同一个原则）：方法、按 §8.1 规范化后去掉 `/ext/<名>` 前缀的路径、查询串、请求体、`Content-Type`、`Accept`、`Accept-Language`、`Audit-ID`（平台请求 ID），以及 §8.3 的身份凭据。`Cookie`、`Authorization`、`Impersonate-*` 与其余身份类请求头一律不转发（总体设计 4.7 第 2 条）。
- 请求体默认上限 10 MiB；超时按路由声明。

### 8.3 身份凭据的格式【建议】（Q16）

按 RFC 0001 §6.1：受众 `matr:ext:<扩展名>`，有效期 60 秒，密钥用途 `ext`，不撤销。凭据类别的模型、密钥用途、有效期与换发例外以 RFC 0001 为准；凭据的格式、校验库与回调时怎样确认调用方由本文定（原为总体设计 4.7“APIRoute 的身份与授权”之后的待定项，已按本文写入总体设计修订 7，决定 H-3）。

- JWT，算法 ES256，头里 `typ` 为 `matr-ext+jwt`。
- **签发方单独一个地址** `<入口>/oauth/ext`，公钥集在 `<入口>/oauth/ext/jwks`，里面只有 `ext` 用途的密钥。理由与 RFC 0001 §6.7 为直连令牌单设签发方相同：扩展后端拿到的公钥集里不应有能验证用户令牌的密钥（RFC 0001 §7.1）。RFC 0001 §6.1 的线格式表与 §4.1 的端点表已按此写。
- 声明名沿用 RFC 0001 §6.1 的线格式：原请求的凭据类别叫 `ocred`，与断言（RFC 0001 §6.6）里的 `ocred` 同义；`cred` 在各令牌里只指出示的那枚凭据本身的类别，本凭据不带 `cred`。
- 经 `Authorization: Bearer` 送给后端。

| 声明 | 内容 |
|---|---|
| `iss`、`aud` | `<入口>/oauth/ext`；`matr:ext:<扩展名>` |
| `sub`、`uid` | `matr:user:<名>` 等（RFC 0001 §3.1）；用户 UID |
| `groups` | 按路由的作用域裁剪后的组（RFC 0001 §10.4、§11.4） |
| `chan`、`ocred` | 通道；原请求的凭据类别（RFC 0001 §3.2、§6.1）。助手的令牌交换要核对它为 `session`（RFC 0001 §6.5 第 4 步） |
| `sid` | 仅 `ocred` 为 `session` 时：浏览器会话 ID，供令牌交换绑定侧栏会话（RFC 0001 §6.5） |
| `ctx` | 网关解析并校验过的作用域：类型，以及集群（名字与不可变 ID）、企业空间、项目（名字与项目 UID；UID 即 hub 命名空间 `matr-proj-<项目 UID>` 里的那个，§8.5）。不用 `scope` 这个名字，避免与 OAuth 的权限范围声明混淆 |
| `route` | 命中的路由名 |
| `jti` | 平台请求 ID（与网关审计、`Audit-ID` 同一个值） |
| `iat`、`exp` | 有效期 60 秒 |
| `rep` | 签发它的网关副本标识，只用于续期（见下） |
| `mcp` | 仅 mcp 通道：MCP 客户端与工具标识 |
| `ver` | 该扩展 hub 侧已装的版本 |

**凭据只在请求处理期间可用**。它 60 秒过期，不能换发成长期凭据（按 RFC 0001 §6.5，令牌交换是一个例外，换出来的是 5 分钟的助手委托令牌）。由此得出扩展开发文档里要写明的一条约束：**以用户身份的动作只能在请求处理期间完成**。超过这个时长的任务，做法是让用户以自己的身份创建一个 CR，扩展控制器以自身申明的权限处理它（不能借用户的身份），或把工作交给成员集群内的控制器。这与 RFC 0001 §5.2 第 3 点“没有代用户异步执行的组件”一致。

**流式路由的续期**。路由允许 300 秒超时与 SSE，WebSocket 最长 60 分钟，凭据却只有 60 秒：请求开始约 70 秒后，后端再回调或做令牌交换都会失败，§8.1 的示例路由 `chat` 正是这种形态。三个候选：

| 候选 | 做法 | 得失 |
|---|---|---|
| (a)（决定 H-2 未采用） | 回调窗口写明为“请求开始后 60 秒”，流式路由必须在开头完成令牌交换与回调 | 不改 RFC 0001；但助手的委托令牌只有 5 分钟、不能再交换，对话一长就失去 `/mcp` |
| (b)（按决定 H-2 采用） | 内部监听端口上加续期端点 `POST /oauth/ext/renew`：调用方出示当前仍有效的凭据与工作负载令牌（§8.6），网关确认同一 `jti` 的流仍开着，才签发一枚新的 60 秒凭据，`jti` 不变；流关闭即停止签发 | 不延长单枚凭据的有效期；续期的总时长受长连接最长寿命约束，会话被撤销、用户被禁用或组关系变化时网关主动断开流（按 RFC 0001 §6.9），续期随之停止 |
| (c)（决定 H-2 未采用） | 流式路由不允许回调 | 最简单；助手这类扩展做不出来 |

- 换发例外归 RFC 0001。RFC 0001 §6.5 已把 (b) 列为令牌交换之外的第二个换发例外，RFC 0001 §17 第 18 条已接受（决定 H-2），本文取 (b)。
- 网关多副本时，续期请求必须落到持有这条流的副本：凭据带 `rep`，内部监听端口另有一个无头 Service，SDK 的回调客户端按 `rep` 找到对应副本的地址。那个副本退出时流本来就断了。
- 续期只对 `stream` 不为 `none` 的路由开放；SDK 的回调客户端在凭据剩余 15 秒时自动续期。

### 8.4 校验库与公钥集【建议】（Q16）

- **Go 后端**：平台提供一个 Go 包（随 SDK 发布，模块路径待商标检索后定），基于 go-jose v4（Apache-2.0，v4.1.9，附录 A 第 19 条）。它做五件事：
  1. 要求网关的客户端证书（§8.2）；
  2. 校验凭据：`typ`、算法白名单（只有 ES256）、`kid` 在本地公钥集内、`iss`、`aud` 等于本扩展、`exp - iat` 不超过 60 秒、当前时间在有效期内（容忍 10 秒）；`chan`、`ocred` 出现不认识的取值即拒绝（与 RFC 0001 §6.1 的规则相同）；
  3. 把声明解析成类型化的“请求身份”放进请求上下文；
  4. 提供回调客户端（§8.6），自动带上凭据与工作负载令牌，流式路由上自动续期（§8.3）；
  5. 核对后端路由器分派到的路由名等于凭据里的 `route`，不等即返回 403。这防的是 §8.1 所说的路径解析差异：网关按 A 路由检查了权限，后端却分派到 B 处理器。
- **其他语言**：扩展开发文档列出上面第 2、5 点的全部检查，任何支持 ES256 与 JWKS 的 JWT 库都能实现。
- **公钥集怎样取**：后端从网关的**内部监听端口**（§8.6）取 `/oauth/ext/jwks`，缓存；遇到不认识的 `kid` 立即刷新一次（限流）。这与 agent 取断言公钥集的做法相同（RFC 0001 §7.4）。`ext` 密钥的待用期是 7 天（RFC 0001 §7.4），后端最迟在下一次刷新时拿到新公钥。
- **信任锚**。控制器在扩展命名空间写入 ConfigMap `matr-ca`，里面只放扩展服务中间 CA（换发期间新旧两个都在，§8.2），同时用于两件事（跨 RFC 的工作裁定 U0003-6，§18 第 26 条）：
  - 后端校验网关的客户端证书；
  - 后端连网关的内部监听端口（取公钥集、回调、令牌交换、续期）时，校验它的服务证书（§8.2 表里的“网关内部监听端口的服务证书”，同由扩展服务中间 CA 签发）。

  `matr-ca` 不放平台根 CA。以根为锚时，根下其他中间 CA 签出的证书（例如 RFC 0002 §4.3 的隧道客户端证书，主体备用名同为 `matr:gateway`）也会被接受。
- 上一条回答 RFC 0001 §7.3 表里“扩展后端”一行。

### 8.5 路由到权限点【建议】（Q18）

**权限点**是一条 RBAC 规则能命中的（API 组, 资源, 动词）。扩展的权限点放在它的**虚拟组** `<扩展名>.ext.matrspace.com` 里：这个组只出现在 RBAC 规则与访问检查里，不对应任何 API。

- 虚拟组是**平台分配的权限点命名空间，不是扩展拥有的 API 组**。任何扩展（含一方）都不能把 CRD 放进 `*.ext.matrspace.com`（§7.2、§7.3），否则权限点的 RBAC 规则会与真实资源撞名，RoleTemplate 授出的权限随之越界。
- 网关的 `/apis` 白名单与 hub 侧 impersonator 的授权都不含虚拟组。
- 这一约定已并入总体设计第 6 节的约定（§15）。

路由的 `permission` 写资源与动词：

```yaml
permission: {resource: chat, verb: use}    # 即 <名>.ext.matrspace.com / chat / use
```

- 动词限于 `get`、`list`、`create`、`update`、`patch`、`delete`、`use`。
- 扩展在自己的 RoleTemplate 里把权限点授予角色（§7.6），平台照常编译到 hub 上（RFC 0001 §10.3）。
- 访问检查按 RFC 0001 §11.4 的形状（它归 RFC 0001，§1）：主体是已认证用户，组按作用域裁剪；检查在作用域对应的 hub 命名空间里做，与可观测访问代理的做法相同（RFC 0001 §11.3）：

| `scope` | 网关解析的参数 | 检查的命名空间 | 资源名 |
|---|---|---|---|
| `platform` | — | 集群范围 | — |
| `cluster` | `{cluster}` | `matr-cluster-<集群>` | — |
| `workspace` | `{workspace}` | `matr-ws-<企业空间>` | — |
| `project` | `{workspace}`、`{project}` | `matr-proj-<项目 UID>`（RFC 0001 §10.1）。网关从 `{workspace}`、`{project}` 解析出项目 UID | — |

- 网关在检查前校验作用域对象存在，且项目属于该企业空间；不存在即 404。作用域不采信扩展后端的说法（RFC 0001 §11.4 第 2 点）。
- 项目范围不在企业空间命名空间里借资源名区分：按 RFC 0001 §10.3 的编译方式，角色内容只有一份，RoleBinding 不能给共用的角色注入资源名，那样写会让同一企业空间里的项目互相越权（RFC 0001 §11.3）。RFC 0001 §17 第 15 条已定取首选，设项目命名空间（决定 H-2），本表照此写。
- **没有声明权限点的路由**：对内核定义的权限点 `extension.matrspace.com` / `apiroutes/admin` / `use`（资源名为扩展名）做同样的访问检查。只有平台管理员的内置角色带这条规则（按 RFC 0001 §11.4 第 4 点：实现为访问检查，不在代码里判断角色名）。没有匹配任何路由的请求返回 404（§8.1），不做检查。
- mcp 通道的请求（§11.2 的 APIRoute 类工具）另以 hub 的 `mcp` 身份、对同一权限点、用 `impersonate-on` 动词再查一次（按 RFC 0001 §11.4 第 5 点）。
- 结果缓存 10 秒（RFC 0001 §11.4）。
- APIRoute 处于 `suspended` 时（§4.7），检查之前直接返回 403。

### 8.6 扩展回调：确认调用方【建议】（Q17）

扩展后端以用户身份回到网关时，网关要同时确认三件事：凭据是网关签给这个扩展的；调用方就是这个扩展的工作负载；凭据没有从别处被重放。

1. **只在内部监听端口受理**。网关另开一个只在 hub 集群内可达的监听端口（内部 Service），只受理扩展回调（`/apis`、`/clusters/{name}`）、令牌交换（`/oauth/token`，按 RFC 0001 §6.5）、凭据续期（`/oauth/ext/renew`，§8.3）与 `/oauth/ext/jwks`。扩展身份凭据出现在对外入口上一律拒绝。NetworkPolicy 只放行带扩展命名空间标签（由扩展控制器设置，§5.5 第 5 步）的命名空间访问这个端口。这样凭据即使泄漏到浏览器或日志，也不能从 hub 之外使用。总体设计 4.7 第 4 条原写的是回到网关的 `/apis` 与 `/clusters/{name}`，没有限定端口；这是一处设计取舍，列入 §19 第 36 条（§18 第 3 条），已写入总体设计修订 7（决定 H-3）：网关对外的 API 面归 RFC 0001，它已把这个端口并进 §4.1 的 URL 空间（“只在 hub 集群内可达的两个端口”）、§3.2 的通道表与 §6.1 的验证方矩阵。
2. **工作负载令牌**。回调请求另带请求头 `Matr-Workload-Token`，内容是 kubelet 投射给扩展 Pod 的 ServiceAccount 令牌，受众为 `matr:gateway:callback`。投射令牌的受众与有效期可配置，由 kubelet 自动轮换，Pod 或 ServiceAccount 删除即失效（附录 A 第 17 条）。网关用 TokenReview（带受众）核对它，得到 `system:serviceaccount:<命名空间>:<名>`，要求命名空间是 `matr-ext-<凭据 aud 里的扩展名>`，名字是该扩展申明的 ServiceAccount 之一。核对结果按令牌哈希缓存至多 60 秒。网关为此要有 `tokenreviews` 的 create，RFC 0001 §9.1 的网关权限表已列入这一行。
3. **凭据本身**：按 §8.4 第 2 点校验。

三项都过，网关才把凭据里的用户身份放进请求上下文。组不取凭据里的值，按回调的目标重新展开（RFC 0001 §10.4）：凭据里的组是按 hub 作用域裁剪的，回调可能去往成员集群。

- 扩展的签名者被撤销后（§4.7），网关在这个端口上拒绝它的全部请求，含令牌交换与续期。
- 每个扩展在这个端口上有每秒请求数的上限（§8.1）；回调另照常计入用户本人的配额。

**回调能做与不能做的**：

| 能 | 不能 |
|---|---|
| `/apis` 上白名单内、且在本扩展 hub 回调范围内的资源 | `/mcp`（RFC 0001 §6.1 的验证方矩阵） |
| `/clusters/{name}` 上本扩展成员集群回调范围内的资源 | `/query`、`/ext/*`（1.0 不支持扩展之间以用户身份互相调用） |
| | `/oauth/*`（令牌交换除外） |
| | RFC 0001 §6.10 清单内的高危写操作：回调永远不带 `matrspace.com/reauth` 标记 |
| | 批准 ApprovalRequest：要求 `console` 通道、`session` 类别且带重新认证标记（RFC 0001 §13） |
| | exec、attach、port-forward、proxy 子资源；iam 组与 RBAC 资源的写（不能进回调范围，§8.7） |

**被放弃的备选**：每个扩展一张由平台根 CA 签发的客户端证书。它与工作负载令牌的效果相同，但要多管一套证书的签发与轮换；投射令牌由 kubelet 管理，不需要平台另做。

### 8.7 扩展回调：执行身份与默认授权【建议；已验证 5；扩展数上限做法已定（决定 D-3、D-4），待补测】（Q19、Q20）

**验证 5 的结论**（2026-11-15，[报告](../validations/05-impersonation.md) 第 5 节第 4 条、第 6 节）：取候选 A。判定标准第 1 条满足：`userextras/matrspace.com/extension` 加 `resourceNames` 能把 `extension` 钉成单一值，扩展身份写别的值或两个值都返回 403；按本节规则，第 1 条满足即取 A，不论第 2 条如何。钉值写法的把握高。

**验证 5 的结果**（2026-11-15，[报告](../validations/05-impersonation.md) 第 5 节第 9 条）：关于扩展数上限，判定标准第 2 条里令牌维护两项在验证服务器上满足（agent 常驻内存增加：空闲时 +0.7 MiB，负载后 +0.3 MiB，交错测时 −1.1 / +0.5 MiB，上限 20 MiB；TokenRequest 稳态折算每小时 315 次，上限 400 次）；回调请求的 P99 增量在验证服务器上是 +20.0 毫秒（组不限名）与 +201.7 毫秒（组限名 1,000 项），在 Mac 的 envtest 上是 +1.05 毫秒与 +1.14 毫秒。标准是没有参考环境的绝对阈值，结论随环境翻转，报告判为无法判定，所以“申明回调范围的扩展数上限（初值 20）”是否需要没有定论，报告把它改为临时值。本节末段的规则（只有第 2 条不满足时取 A 并限制扩展数）不变；第 2 条没有判定，上限 20 是否施加待定，待 A 线给标准补参考环境后重测，§8.7 的标准由 A、B 线确认（验证后待定的事第 1 条；2026-12-06 按负责人授权由编排者代两线确认现行标准，不改标准本身，决定 H-10）。

**决定 D-1**（2026-11-15，[决定记录](../validations/decisions-2026-11-15.md)）：成员集群的回退档维持 (b)：负责人代 A 线负责人与安全评审人签署威胁建模，(a1)、(a2) 都不取，`spec.impersonation.mode` 只有 `Constrained`；(b) 下成员集群回调不可用，下文“回退档的集群”一段按此改写，回填时加在这里的注删去。**决定 D-3**：判定标准第 2 条补参考环境与负载参数（见下文第 2 条），阈值不变，在参考环境上重测；参考环境要先有负责人给的硬件基线；这是看到验证 5 的结果之后补上的一项，规格取自目标硬件基线与生产负载、在重测前写定、重测后不改，不算改判定标准；2026-11-29 的目标没有赶上（负责人还没有给目标机房控制面的硬件基线，重测没有做），按决定 G-3 不晚于第 10 周。**决定 D-4**：重测之前，扩展数上限取临时值 20，阶段二实现扩展框架后端时施加，超出 20 个申明回调范围的扩展安装失败并提示；标“临时值，待参考环境重测”。

总体设计 4.2 要求回调“在 agent 侧与直接来自 console、mcp 的请求分开授权和审计”，并留了三个问题：每个扩展一个身份还是共用；默认授予什么；hub 侧用哪个 impersonator。本节按验证 5 取候选 A；其他各节提到“回调身份”时，都指本节的结论。（决定 H-6：每个回调身份的上限另加发现类与自查类两组平台固定规则）

**候选 A：每个扩展一对 impersonator（按验证 5 采用）**

| 身份 | 位置 | 可模拟谁 | 模拟时可做什么 |
|---|---|---|---|
| `matr-hub-impersonator-ext-<名>-console` | hub 的 `matr-ext-callback`，由扩展控制器创建 | 同 RFC 0001 §9.2 的 `console`；附加信息 `channel` 钉为 `console`，`extension` 钉为本扩展名 | 本扩展申明的 hub 回调范围（只能在 `/apis` 白名单组内） |
| `matr-hub-impersonator-ext-<名>-mcp` | 同上 | 同上，`channel` 钉为 `mcp` | hub 回调范围与 hub 上 MCPAccessPolicy 读写清单的交集 |
| `matr-impersonator-ext-<名>-console`、`matr-impersonator-ext-<名>-mcp` | 每个被 Installation 的 `clusterSelector` 选中的成员集群的 `matr-system`，由 agent 的 `matr-installer` 按 RFC 0002 §7.1 创建（没有 agent chart 的扩展，选择器只决定回调能去哪些集群）；受限档下的限制见下 | 同上 | 成员集群回调范围；mcp 一个再与该集群的 MCPAccessPolicy 清单取交集 |

hub 侧的名字带 `hub`，单集群模式下与成员角色的那一对不撞名（§5.12）。

- **hub 侧的令牌与网关的权限**。hub 侧这一对的令牌由网关经 TokenRequest 取得，与共用的两个 impersonator 相同（RFC 0001 §9.1）。网关的 `serviceaccounts/token` create **逐个名字授予**，不按命名空间放开（跨 RFC 的工作裁定 U0001-2，以 RFC 0001 为准，§18 第 23 条）：
  - 扩展控制器在 §5.5 第 5 步创建这一对时，同时在 `matr-ext-callback` 里建 Role `matr:gateway-token:<扩展名>`，规则是 `serviceaccounts/token` 的 create，`resourceNames` 只列 `matr-hub-impersonator-ext-<名>-console` 与 `matr-hub-impersonator-ext-<名>-mcp`；再建同名 RoleBinding，主体为网关的 `matr-apiserver`。
  - 两者随回调身份一起删除（§5.8 第 4 步）。不创建回调身份的扩展（没有申明 `callbacks`，见下文“默认授予”）也不建这两个对象。
  - 这与 RFC 0001 对 `matr-hosts` 里主机身份的做法相同：注册控制器批准入网时，为每台主机建 Role 与 RoleBinding `matr:gateway-token:<主机 ID>`。
  - “`matr-ext-callback` 只放回调 impersonator、只有扩展控制器能在其中创建 ServiceAccount”的约束保留，作为纵深防御：即使有人在其中另建 ServiceAccount，网关也为它取不到令牌（§16“安装身份借用不到”）。

  网关对 `matr-ext-install` 没有任何权限（§7.5）。网关失守时，攻击者在 hub 上另得到全部 hub 侧回调 impersonator 的授权，上限是各扩展申明的 hub 回调范围的并集，且仍受用户本人 RBAC 的约束；得不到任何安装身份，也得不到 `matr-ext-callback` 里没有列名的身份。网关的权限表与失守后果以 RFC 0001 §9.1、§7.5 为准（§19 第二张表第 15 条）。
- **成员集群侧由谁创建、规则从哪里来**。以 RFC 0002 §7.1 为准，已定（决定 H-7），与 RFC 0002 一致：`matr-installer` 创建这一对 ServiceAccount；“模拟时可做什么”的上限由 `matr-installer` 从已验签的元数据（`callbacks.cluster`）本地编译，与 §4.4 候选 L 一致；“可模拟谁”的组清单与 mcp 一个要取交集的 MCPAccessPolicy 清单是 hub 编译的，随 `system.impersonation` 由 `matr-applier-system` 应用（RFC 0002 §6.3）。`matr-agent` 取令牌的 `resourceNames`（RFC 0002 §7.1）要随这些身份增减。RFC 0002 已按此写进 §7.1 的身份表与取令牌护栏、§6.3 的 `system.impersonation`。
- **受限档的限制**。受限档下 `matr-applier-system` 只能更新两个固定名字的 impersonator ClusterRole（RFC 0002 §7.2 护栏 4），`matr-installer` 只持有允许清单里扩展的权限，也不持有 `impersonate:user-info` 与 `impersonate-on` 类动词，所以建不出、也更新不了每扩展的这一对。在受限档的集群上，扩展的成员集群回调默认不可用：网关在转发前以 403 拒绝并写明原因；成员集群管理员在安装 agent 时为该扩展一并授予，才可用（随 RFC 0002 §7.2 的允许清单）。
- “模拟时可做什么”是由 `impersonate-on:user-info:<动词>` 规则表达的上限（RFC 0001 §9.2），apiserver 强制。实际效果是“用户本人的 RBAC ∩ 扩展申明的回调范围 ∩（mcp 通道时）MCP 路径上限”。
- 平台另在每个回调身份的上限里加两组固定规则（验证 5 报告第 7 节；决定 H-6）：① 发现类非资源请求：`nonResourceURLs` `/api`、`/api/*`、`/apis`、`/apis/*`、`/openapi`、`/openapi/*`、`/version` 上的 `impersonate-on:user-info:get`，否则扩展后端用 client-go 做发现会失败（报告标为推断，机制与 mcp 去掉这条规则后的失败相同）；② 自查类接口：`selfsubjectreviews`、`selfsubjectaccessreviews`、`selfsubjectrulesreviews` 的 `impersonate-on:user-info:create`，否则 `kubectl auth whoami`、`kubectl auth can-i` 不可用。两组都不让回调读写任何资源，hub 与成员集群的回调身份都带，扩展不必申明，不计入回调范围与权限摘要。写法见附录 B.9。
- **默认授予：什么都没有**。没有申明 `callbacks` 的扩展不能回调，网关在转发前就以 403 拒绝并写明原因；它的 impersonator 也不创建。
- 回调范围的写法与限制：

```yaml
callbacks:
  hub:
  - {apiGroup: tenant.matrspace.com, resources: [projects], verbs: [get, list, watch]}
  cluster:
  - {apiGroup: "", resources: [pods, pods/log, events], verbs: [get, list, watch]}
  - {apiGroup: widgets.example.com, resources: [widgets], verbs: [get, list, watch, create, update, patch, delete]}
```

  动词逐个列出，不允许通配；不允许 Secret（1.0 内不进回调范围）；不允许 exec、attach、port-forward、proxy 子资源与 `serviceaccounts/token`；不允许 iam 组与 `rbac.authorization.k8s.io` 组的写。回调范围计入权限摘要（§7.2）。
- 共用的 `console`、`mcp` 两个 impersonator **不能**带 `extension` 附加信息。RFC 0001 §9.2 的表已写明候选 A 下共用身份的这一键为“无”（§19 第 23 条）。这样回调只能走本扩展的那一对，换不到别的扩展或共用身份上。
- 网关与 agent 按断言里的 `ext` 声明（RFC 0001 §6.6）选身份；该集群上没有这一对（扩展没有申明成员集群回调范围，或该集群不在选择器内），拒绝。
- 审计：成员集群与 hub 的审计事件里 `user` 是该扩展的 impersonator，一眼可见是哪个扩展；附加信息另带扩展名。被模拟的用户在 hub 与成员集群上都按 RFC 0001 §9.2 的 (u2) 写成占位名，真实用户在附加信息 `matrspace.com/user` 与 `Impersonate-Uid`；经回调到达的请求，扩展的准入 webhook 要按请求用户判断时，两侧都读附加信息 `matrspace.com/user`，不读用户名（决定 H-7）。
- 签名者被撤销时（§4.7），扩展控制器与 agent 撤下这一对的 `impersonate-on` 规则，网关同时在内部监听端口上拒绝。
- 代价：每个申明了回调范围的扩展在 hub 与每个目标集群各多两个 ServiceAccount 与两组 RBAC，hub 上另多一对让网关取令牌的 Role 与 RoleBinding；网关与 agent 为它们各维护一枚 TokenRequest 令牌；受限档的集群上默认没有成员集群回调。

**候选 B：共用 `console` 与 `mcp` 两个 impersonator**（验证 5 未采用）

- 回调带 `extension` 附加信息，按它匹配的准入策略拒绝回调范围之外的写；读方向由 agent 与网关的代理按回调范围过滤。不创建任何身份，回调范围写进这条准入策略的参数（§5.5 第 5 步）。
- 好处：不增加身份。代价：读方向的上限在 agent 与网关的代码里，不是 apiserver 强制；与 RFC 0001 回退档 (a) 下 mcp 读方向的保证同一档（成员集群的回退档按验证 5 取 (b)，RFC 0001 §9.4）。

**回退档的集群**（受限 impersonation 不可用，RFC 0001 §9.4）：按决定 D-1，回退档为 (b)；(b) 下成员集群回调不可用，网关在转发前以 403 拒绝并写明原因。原文“两个候选都只放行回调范围内的读动词，由 agent 过滤；回调写一律拒绝”假定回退档的集群上仍有经 agent 的回调读，(b) 下不适用。hub 自己落在回退档 (h1) 时，每扩展的 hub 回调 impersonator 不换旧动词，hub 侧回调同样在转发前以 403 拒绝并写明原因（RFC 0001 §9.3，决定 H-7）。

**判定标准**（随验证 5 一并实测，开始前由 A、B 线确认）：

1. `userextras/matrspace.com/extension` 能用 `resourceNames` 钉成单一值（RFC 0001 §16 验证 5 的第 2 个追加验证点覆盖同一写法）。
2. 规模。基线是只有共用的 `console`、`mcp` 两个身份的同一集群。负载：每集群 50 QPS 的代理请求，用户 64 个组，20 个扩展各一对回调身份，回调与直接请求各占一半；用户数 500，apiserver 上的 RoleBinding 数 20,000（决定 D-3 补入；2026-12-06 写定，取 RFC 0001 §10.3 的每集群绑定预算，与 RFC 0001 §16 验证 5 组是否限名一条相同，决定 H-7）。测量点：从 agent 收到请求到成员 apiserver 返回。参考环境（决定 D-3 补入）：x86_64，CPU 代际与核数按负责人给的目标机房控制面硬件基线，apiserver 节点专用；测量期间的负载上限按生产负载的估计写定；三成员 etcd、生产规格的盘（与验证 4 的 P99 重测共用一套环境）；Kubernetes 版本取首发基线；规格在重测前写定，重测后不改。标准：
   - 回调请求的 P99 延迟相对基线增加不超过 5 毫秒（初值）；
   - 令牌维护单列上限：agent 内存增加不超过 20 MiB，每小时 TokenRequest 不超过 400 次（初值；按 40 个身份、10 分钟令牌、到期前约 2 分钟换新估算约 300 次）。

两条都满足取 A；第 1 条不满足取 B；只有第 2 条不满足时取 A，但限制申明回调范围的扩展数（初值 20），超出的扩展安装失败并提示。上限 20 现为临时值，待参考环境重测（决定 D-4）：重测之前，阶段二实现扩展框架后端时按它施加。

（2026-12-06 补记：上面的标准按负责人授权由编排者代 A、B 线确认，标准本身不改（决定 H-10）；第 2 条的 RoleBinding 数是“重测前写定”的一项，按决定 H-7 写定。CPU 代际与核数、盘的规格与测量期间的负载上限，等负责人给出目标机房控制面的硬件基线与高峰负载后写进第 2 条，写定后才重测；由负责人提供，期限按决定 G-3 不晚于第 10 周（决定 H-9，与 RFC 0001 §16 验证 5 的同一句一致）。）

（2026-12-07 补记：参考环境硬件的形态，以及到第 10 周仍没有硬件时的处理，同 RFC 0001 §16 验证 5（决定 H-12）。）

### 8.8 `/ext` 能否指向成员集群内的服务【建议】（Q21）

**结论：1.0 不允许。**`/ext/<名>/...` 的后端只能是 hub 上本扩展命名空间内的 Service；总体设计 3.3 连接 (3) 的承载清单不加这一项。

理由：

- 要允许，就要为每条请求解决一组新问题：隧道上多一种流量；凭据的受众要绑定到（扩展, 集群）；后端在成员集群里，回调要从成员集群回到网关，凭据与工作负载令牌的核对都要换一套；mTLS 证书要跨集群签发。
- 现有的路子已经覆盖主要用法：前端要读成员集群的数据，以用户身份走 `/clusters/{name}`；hub 上的扩展后端要读，经回调走 `/clusters/{name}`（§8.7）。
- 剩下的用法是“成员集群里某个组件自带 HTTP API，控制台想以会话 cookie 访问它”。硬约束 5 本来就禁止会话 cookie 访问 `services/proxy`（总体设计 4.1），这类需求要等有明确的案例再设计。

重新考虑的条件：出现至少两个一方或付费客户的扩展，其成员集群侧 API 无法改由 hub 侧后端代理。届时另起本文的修订，至少回答上面列的四个问题。

### 8.9 扩展自有数据与成员集群侧组件的通信【细化】

- **扩展自有数据**（总体设计 4.7 第 5 条）：扩展自己保存的非 Kubernetes 数据，租户隔离由扩展实现；平台只保证凭据里的身份与 `ctx` 可信。扩展开发文档写明：按 `ctx` 与 `groups` 判断数据可见性；不要把 `groups` 当成授权的唯一依据，涉及平台资源的判断以回调的结果为准。
- **成员集群侧组件与 hub 侧组件之间**：1.0 的契约**不提供**扩展专用的通信通道（这是总体设计里没有写到的缺口，§19 第 16 条）。可用的模式只有三种：
  1. 成员集群侧组件把状态写进自己的 CRD，控制台或 hub 侧后端以用户身份经 `/clusters/{name}` 读取；
  2. 指标与日志走可观测扩展的写入路径（总体设计 4.1，按集群签发的写入凭据），这是可观测扩展的专门设计，不是通用契约；
  3. hub 侧要在成员集群落地的内容，随本扩展的 agent chart 经 Installation 下发；要按集群不同的，用 `clusterOverrides`（§5.9）。

  成员集群侧组件主动连 hub 侧后端的通用通道，若日后需要，归 RFC 0002 与本文的下一次修订一并设计。

**1.0 内扩展不能创建 Bundle**。Bundle 由 agent 以接近集群管理员的权限应用（按 RFC 0001 §12.3），Bundle 里的原始清单也不经过本文的 post-renderer，第一道核对对它不起作用；让扩展自己创建 Bundle，等于在总体设计 4.2 的攻击路径表之外再开一条下发路径。所以初稿里的 `delivery` 申明项与“创建 Bundle”高危项已删去，禁止项“对内核 API 组的写”没有例外。日后有明确需要时再开放，前提至少有三条：扩展只能写本命名空间里的一个带命名空间的中间对象，由扩展控制器转写成 Bundle，“归属扩展”与类别由平台钉死，不能冒充别的扩展或租户内容；目标只能是该 Installation `clusterSelector` 的子集；agent 先按第一道的同一套规则核对内容，再只以该扩展的安装身份应用，失败时不回落到 `matr-agent` 自己的身份。届时另起本文的修订，并改写总体设计 4.2 的攻击路径表与 4.4。

---

## 9. 前端插件 API

### 9.1 插件 API 的版本与 SDK 版本【建议】（Q24）

- **插件 API** 指插件可以依赖的全部宿主行为，作为一个整体带一个 semver 版本号。它包括：共享模块清单与版本（§9.2）；`@matrspace/sdk` 与 `@matrspace/ui` 的导出；扩展点的类型与各自的属性契约（§9.4）；`plugin.json` 的格式；设计令牌（CSS 变量）与布局原语（§9.7）；静态资源路径（§9.5）；i18n 键的约定（§10.5）。
- **对应关系**：插件 API 的 `主.次` 等于 `@matrspace/sdk` 的 `主.次`；`@matrspace/ui` 与 SDK 同步发布同一个 `主.次`。补丁版本只修缺陷、不改契约。
- 宿主在运行时宣告它实现的插件 API 版本；扩展控制器按元数据的 `host.pluginAPI` 核对（§3.4），控制台加载前再核对一次。
- 1.0 之前插件 API 为 0.x（总体设计 4.7），规则见 §9.8。

### 9.2 共享模块清单【建议】（Q24）

原则：**只共享“必须单例才能正确运行”的模块**，其余由插件自己打包。共享得越多，插件 API 越大，升级时迁移成本越高（OpenShift Console 4.22 一次升级了 React、react-router、Redux 等共享模块并要求插件跟进，调研 04）。（决定 H-6：共享副本的核对改为清单法、构建记录法、产物法三法并用，安装时另核对资源基路径与样式产物）

| 模块 | 单例 | 由谁提供 | 插件侧配置 | 说明 |
|---|---|---|---|---|
| `react` | 是 | 宿主 | `singleton`，`import: false` | 主版本升级按 §9.8 |
| `react-dom`（含全部子路径） | 是 | 宿主 | 同上，用前缀匹配 `react-dom/` | Module Federation 只拦截写明的导入路径，不写前缀匹配会让 `react-dom/client` 被打包第二份（附录 A 第 15 条） |
| `react/jsx-runtime` | 是 | 宿主 | 同上 | 编译产物会直接导入它 |
| `@matrspace/sdk` | 是 | 宿主 | 同上 | 插件面向的入口（总体设计 4.8） |
| `@matrspace/ui` | 是 | 宿主 | 同上 | 设计系统；底座库封装在内，不暴露（总体设计 4.8） |

- `import: false` 表示插件产物里不打包这个模块，只用宿主提供的（附录 A 第 15 条）。调研 04 建议 4 的“不允许插件 fallback”即指这一点。插件自带回退副本时，Module Federation 的单例模式在版本不一致时会选较高的版本（附录 A 第 15 条）；但宿主在登记插件之前已加载五个共享模块时，本原型的启动顺序下没有发生顶替：回退副本版本相同或更高、共享策略为 `loaded-first` 或 `version-first`，插件都用宿主的实例（验证 7 实测；原因依据源码，是推断，附录 A 第 33 条；宿主尚未加载某个共享模块的情形没有测）。副本仍随产物分发、仍登记进共享作用域。反例（验证 7 实测）：插件完全不声明共享时用自己的 React，在 hook 处崩溃；只漏声明 sdk 时，插件读不到宿主设的上下文而报错（决定 H-6）。所以控制器在安装时核对：插件的 Module Federation 清单里，这五项都不带自己的副本。按验证 7，清单只对声明为共享的模块写出是否带副本（`import: false` 时 `version` 与 `assets` 为空，带回退副本时有值），漏声明的模块不出现在清单里（验证 7 实测）；所以按 §17 追加验证点 2 的规则，控制器另在产物里检查已知模块的特征（验证 7）。验证 7 同时发现，只用清单加复核前的产物特征，会漏掉只漏声明 sdk 或 react 的插件（那些特征会被摇树去掉）；修订后的产物特征对 sdk、ui 要靠它们入口里的副本标记。报告的结论是清单法、构建记录法、产物特征法三法并用（把握中，这一把握属于三法并用）；按决定 H-6，控制器在安装时三法并用，任一法不通过即拒绝：① 清单法：Module Federation 清单里出现的这五项，`version` 与 `assets` 都为空；② 构建记录法：`plugin.json` 的 `build.bundledPackages`（§9.4）里没有 `react`、`react-dom`、`@matrspace/sdk`、`@matrspace/ui`，没有这份记录的插件一律拒绝；③ 产物法：JS 产物里没有 sdk、ui 入口的副本标记（§9.3），也没有 react 系模块顶层必然执行的写法（验证 7 报告第 5.7 节）。构建记录由构建预设自报，react 系的特征随压缩器与 React 版本变，所以三法防的是受信作者的失误，不防有意绕过。
- 安装时另核对两项（验证 7；决定 H-6）：Module Federation 清单的 `metaData.publicPath` 为 `auto`，且没有 `getPublicPath`（§9.5）；第一条路插件的样式产物按 §9.7 的规则核对。
- **不进共享清单的**：路由库（§9.6）、数据请求与缓存库、i18n 库、图表与编辑器等。SDK 导出插件需要的钩子与组件，底层用宿主内部的那一份；插件若自己打包同类库，它们与宿主的实例互不相干。
- 共享清单随 SDK 发布为 `@matrspace/sdk/shared-modules.json`（列出模块、版本范围、是否单例、是否已弃用、别名），构建预设（§9.3）读它生成插件的 Module Federation 配置。这一做法对照 OpenShift 的 `shared-modules`（调研 04）。

### 9.3 SDK 的组成与类型分发【建议；类型分发做法已定（决定 E-5），待补测】（Q24）

**验证 7 的结果**（2026-11-15，[报告](../validations/07-plugin-contract.md) 第 5.6、7 节）：只装 tarball 的独立项目在 macOS（arm64）与 Linux（x86_64）上，`skipLibCheck` 开、关都通过类型检查，反例报 TS2339、TS2322，没有 `@mf-types`；Windows 没有环境，没有测。§17 追加验证点 1 要求三个平台都通过，这一项没有完成，报告不按“通过”处理；若改由 CI 矩阵兜底 Windows，等于放宽事先定下的门槛，报告写明须 D 线确认。工作假设暂不变，待 D 线决定（验证后待定的事第 2 条）。

**决定 E-5**（2026-11-15，[决定记录](../validations/decisions-2026-11-15.md)）：现在补测：在原生 Windows 上跑同一套类型检查，门槛不变，不改由 CI 矩阵兜底；补测通过之前本节仍是待定、工作假设不变，通过后才标“已验证 7”（§17 验证 7 末“通过之前 §9.3 维持‘验证 7 后待定’”即指这一点）。补测的判定标准与不通过、到期没有环境时的处置见 §17 验证 7 末；2026-11-29 的目标没有赶上（还没有原生 Windows 环境，补测没有做），按决定 G-3 不晚于第 10 周，门槛不变。补测的环境取 CI 的 Windows 托管机器（§17 验证 7 末“做法”里的环境一项已允许，WSL 不算）；这不是改由 CI 矩阵兜底。推送、触发与取回日志由负责人做（决定 H-12）。

| 包 | 运行时是否共享 | 内容 |
|---|---|---|
| `@matrspace/sdk` | 是 | 由 OpenAPI 生成的类型化 API 客户端（总体设计 4.1）与数据钩子；认证与作用域上下文（含该扩展在当前集群的已装版本，总体设计 4.7 规则 2）；扩展点注册；导航与路由原语（§9.6）；i18n；通知与确认对话框；访问检查的辅助函数（只用于决定显示与否，不构成边界） |
| `@matrspace/ui` | 是 | 设计系统的组件、布局原语、设计令牌（§9.7） |
| `@matrspace/plugin-build` | 否（只在构建时） | 构建预设：Rsbuild 加 Module Federation 2.x 插件（总体设计 4.8：不用 Rspack 内建的 1.5 版）、共享清单、`plugin.json` 生成、产物核对（不带共享模块的副本、构建记录即打进产物的包（§9.4 的 `build`）、样式规则（§9.7）、文件清单与摘要）；随包提供 CSS Modules 与静态资源的模块声明 `client.d.ts`（验证 7；决定 H-6） |
| `@matrspace/plugin-test` | 否 | 测试用的宿主替身与渲染辅助 |

- **副本标记**（验证 7 报告第 5.7 节；决定 H-6）：`@matrspace/sdk` 与 `@matrspace/ui` 的入口各带一个副本标记（字符串 `matr-module-copy:<包名>`，写在入口的顶层语句里），入口列入 `package.json` 的 `sideEffects`。这样包里任何代码被打进插件产物，标记就在，控制器的产物法据此核对（§9.2）。
- **类型随 npm 包发布**：`@matrspace/sdk` 与 `@matrspace/ui` 自带 `.d.ts`；插件用 `tsc` 对它们做类型检查。不使用 Module Federation 的 dts 插件在运行时拉取类型（总体设计 4.8；调研 04 核对过该插件的三个问题：rspack 下生成失败、Windows 下不生成、rsbuild 插件的类型问题）。
- 离线开发：这些包同时以 tarball 随扩展开发文档发布，可导入企业内部的 npm 镜像。
- 内置页面与扩展用同一套 SDK（总体设计 4.8）。CI 用“上一个宿主版本加当前宿主版本”的矩阵测试一方插件（调研 04 建议 4）。

### 9.4 插件清单与扩展点【建议】

ui 子制品的根目录有 `plugin.json`。宿主只读它就能画出导航，组件按需加载。（决定 H-6：`plugin.json` 加 `build` 构建信息，没有的插件拒绝安装）

```json
{
  "name": "gitops",
  "pluginAPI": ">=0.6.0 <0.7.0",
  "remote": "mf-manifest.json",
  "contributions": [
    {"type": "nav", "scope": "project", "id": "gitops", "title": "gitops.nav.title", "path": "/gitops", "order": 300},
    {"type": "route", "scope": "project", "path": "/gitops/*", "component": "./GitOpsPage"},
    {"type": "resourceTab", "target": {"group": "apps", "kind": "Deployment"}, "id": "gitops-source", "title": "gitops.tab.source", "component": "./SourceTab"}
  ],
  "build": {"bundledPackages": [{"name": "@module-federation/runtime-core", "version": "2.9.3"}]},
  "files": [{"path": "static/js/main.js", "sha256": "…"}]
}
```

总体设计 4.7 的九类扩展点对应的 `type`：

| 扩展点 | `type` | 声明里的关键字段 | 组件拿到什么 |
|---|---|---|---|
| 导航菜单（四种作用域） | `nav` | `scope`（platform、cluster、workspace、project）、`path`、`order` | — |
| 路由页面 | `route` | `scope`、`path` | 作用域上下文、路由参数 |
| 资源详情页签 | `resourceTab` | `target`（组与 kind） | 完整对象、集群、作用域 |
| 资源操作 | `resourceAction` | `target`、是否批量 | 对象或对象列表；执行一律经 SDK 的 API 客户端，以用户身份 |
| 列表列 | `columnRenderer` | `id` | 列定义里引用它的单元格值与对象（§10.3） |
| 概览卡片 | `overviewCard` | `scope`、`size` | 作用域上下文 |
| 创建表单步骤 | `createFormStep` | `target`、插入位置 | 表单的完整对象与修改回调；校验以 dry-run 为准（总体设计 4.8） |
| 设置页 | `settingsPage` | `scope` | 作用域上下文 |
| AI 上下文提供者 | `aiContextProvider` | `target` 或页面 | 返回结构化数据（JSON，至多 16 KiB），在侧栏里先展示给用户、再随对话发给助手；助手按不可信数据处理（总体设计 4.9 A） |

- 每个 `contributions` 条目可带 `showIf`：一个访问检查的描述，控制台据此决定是否显示。它只是视图，不是授权；授权在组件发出的每个请求上由网关与 apiserver 裁决。格式随 D 线阶段二的扩展前端运行时写定，写进 SDK 的类型与 API 参考（决定 H-8）。约束：取 SelfSubjectAccessReview 的 `resourceAttributes` 子集（组、资源、子资源、动词、名字，可选命名空间与集群），没写命名空间与集群的，取扩展点上下文里的。
- `component` 必须是 Module Federation 清单里暴露的模块名；控制器在安装时核对每个引用都能对上。
- `build` 是构建信息，由 `@matrspace/plugin-build` 在构建结束时写入（验证 7；决定 H-6）：`bundledPackages` 按打包器的模块图列出进了分块的全部包与版本（含被合并进别的模块的），控制器据此核对共享副本（§9.2 构建记录法），没有这一项的插件拒绝安装。它由构建预设自报，控制器不能独立核实它与产物一致。

### 9.5 静态资源的提供【建议】

- 插件代码与 i18n 文件经网关的同源路径 `/plugins/<扩展名>/<子制品 digest>/<文件>` 提供（总体设计 4.8：按已验签的 OCI digest 提供）。路径带 digest，内容不可变，可以长期缓存。
- 网关只提供 UIPlugin 登记、且没有被暂停的 digest 对应的层里、`plugin.json` 的 `files` 列出的文件；路径按 §8.1 的同一套规则规范化，不在 `files` 里的一律 404；`Content-Type` 按扩展名的白名单决定（脚本、样式、JSON、字体、图片），一律带 `X-Content-Type-Options: nosniff`。
- 控制台从哪个端点取已启用、没有被暂停的 UIPlugin 清单，是网关与外壳之间的内核内部约定，不属于插件 API，随实现写定并写进 API 参考（决定 H-8）。
- 这条路径**不在 `/ext` 之下**：`/ext/*` 的响应被强制加上 `Content-Security-Policy: sandbox`（RFC 0001 §5.5），脚本在那里无法运行，而插件代码是有意要在控制台的源上运行的受信代码。URL 空间归 RFC 0001，它的 §4.1 已并入 `/plugins/<扩展名>/<digest>/...` 一行（§19 第 21 条）。
- 网关从仓库按 digest 读取这些层，需要仓库的只读凭据（与 Catalog 的拉取凭据同属 hub 上保存的凭据，§19 第 6 条）。它单独放一个 Secret `matr-plugin-pull`，在 `matr-platform` 里；网关对它只有 get，用 `resourceNames` 限定，不 list、不 watch，所以读不到同一命名空间里的其他 Secret。这一行已由 RFC 0001 并进 §9.1 的网关权限表（已回应，裁定 U0001-4；§19 第二张表第 15 条）。`matr-plugin-pull` 由引导流程（`matrctl`）写入，日后更换也只经本地 `matrctl` 与管理员 kubeconfig，不经网关（RFC 0001 §14 表后第 2 条，裁定 U0001-6）。
- **缓存**。网关在每个副本本地（内存或临时卷，不进 etcd）按 digest 缓存取回并核对过的层。仓库不可用时，已缓存的插件照常提供；没有缓存的返回 503，控制台把该插件显示为“暂不可用”，宿主其余部分不受影响。
- **publicPath**。路径里的 digest 由构建产物算出，产物里就不能把它写死。`@matrspace/plugin-build` 要求插件的资源基路径在运行时由宿主注入，不写进产物；具体写法并入了验证 7 的验证点（§17）。按验证 7，运行时注入可行：构建预设设 `assetPrefix: 'auto'`、不设 `getPublicPath`，宿主登记 remote 时 `entry` 写 `/plugins/<名>/<digest>/mf-manifest.json`，Module Federation 由这个地址推出基路径；digest 里的 `:` 按 `encodeURIComponent` 编码。`getPublicPath` 在运行时经 `new Function` 求值，在 `script-src 'self'` 下被拦，禁用（验证 7）。

**UIPlugin 的字段**

| 字段 | 内容 | 谁写 |
|---|---|---|
| `spec.extensionVersion` | 扩展版本 | 扩展控制器 |
| `spec.uiDigest`、`spec.layerDigest` | ui 子制品 manifest 的 digest 与其中那一层的 digest（路径里用前者） | 扩展控制器 |
| `spec.i18nDigest` | 声明式资源子制品里 `i18n/` 所在层的 digest（§10.5） | 扩展控制器 |
| `spec.pluginJSONDigest` | `plugin.json` 的摘要；`files` 清单随它固定 | 扩展控制器 |
| `spec.pluginAPI` | 插件声明的插件 API 范围（§9.1） | 扩展控制器 |
| `spec.trustLevel` | 1.0 只有 `Trusted`（§6.1） | 扩展控制器 |
| `spec.enabled` | 取自 Installation 的 `ui.enabled` | 扩展控制器 |
| `spec.suspended` | 签名者或版本被撤销时置真（§4.7）；为真时网关拒绝提供，控制台强制重新加载已打开的页面 | 扩展控制器 |
| `status` | `observedGeneration`；条件 `Ready`（层可取回且核对通过）、`Compatible`（插件 API 范围含宿主版本） | 扩展控制器。网关只读 |

### 9.6 路由【建议；宿主内部的路由库已验证 7】（Q23）

**验证 7 的结论**（2026-11-15，[报告](../validations/07-plugin-contract.md) 第 5.8 节）：保留 TanStack Router。按本节的判定标准，深链接、前进后退、懒加载、停用后移除四项都通过，把握高。

总体设计 4.8 原写“路由属于版本化插件 API，选型在扩展契约 RFC 里确认”（已按本节改写，总体设计修订 7，决定 H-3）。本文的结论是：**路由库不进插件 API**；宿主内部的路由库按验证 7 保留 TanStack Router。

- SDK 导出路由原语：`<Link>`、`useNavigate`、`useParams`、`useSearch`、`useScope`，以及 `plugin.json` 里声明式的 `route`。插件不直接导入任何路由库。
- 宿主内部用哪个路由库是实现细节，日后可以更换，与设计系统不暴露 Radix 同一个思路（总体设计 4.8）。
- 插件的路由在运行时注册：宿主为每个 `route` 声明挂一个通配路由，在其下把匹配交给 SDK 的路由原语。实现要点（验证 7；决定 H-6）：插件的 `route` 声明 `/x/*` 在宿主挂成一条 `/x/$`（它也匹配 `/x`），插件内的子路由由 SDK 的 `PluginRoutes` 匹配。
- **按验证 7**：保留总体设计 4.8 的 TanStack Router（原为工作假设）。不另做选型调研（决定 H-7）：路由库不进插件 API，宿主内部日后可以更换（见上），插件依赖的行为由验证 7 的四项判定覆盖；总体设计第 14 节第 4 项随之改为 TanStack Router 已由 11.1 第 7 项判定。
- **事先定下的判定标准**（并入验证 7）：在所选路由库上，用运行时注册的方式做出参照插件的路由，四项都通过即保留 TanStack Router，任一项不通过即更换：
  1. 深链接：直接打开插件内的任一路径，页面正确渲染；
  2. 前进后退：浏览器的前进后退在宿主页面与插件页面之间往返，状态正确；
  3. 懒加载：插件的组件只在首次进入其路由时加载；
  4. 停用后移除：停用插件后下一次页面加载，它的路由不再存在，访问其路径得到宿主的“页面不存在”。
- 结论为“更换”时的影响（验证 7 未采用）：只换宿主内部，插件 API 不变；SDK 的路由原语在新路由库上重新实现，随宿主的次版本发布。
- 这改变了总体设计 4.7 的两句：共享清单里的“路由”与弃用策略里的“路由的主版本升级”，见 §19 第 34 条，已写入总体设计修订 7（决定 H-3）。

### 9.7 样式约定【建议；已验证 7】（Q25）

**验证 7 的结论**（2026-11-15，[报告](../validations/07-plugin-contract.md) 第 5.3–5.5 节）：取第一条路。第一条路除表达力外全部通过（12 张截图都是 0 个差异像素，三个插件的样式产物 gzip 后 1118、342、639 字节），表达力因没有 D 线设计稿无法判定；第二条路在“两个插件、两种顺序”上 40 张中 8 张超过 0.1%（最高 15.64%），原因是插件的工具类在同名 `utilities` layer 里排在宿主带响应式变体的规则之后，覆盖了宿主的网格。按 §17 的取舍规则，不论表达力如何都取第一条，取舍的把握高。

总体设计 4.8 写了两条路，取舍以验证 7 为准。本文把两条路各自的含义写确定：

| | 第一条路：只用宿主的组件与令牌 | 第二条路：自带样式产物（验证 7 未采用） |
|---|---|---|
| 插件能写什么样式 | 宿主组件与布局原语；用 CSS Modules 写的局部样式，类名经哈希，只能引用设计令牌的 CSS 变量；不写全局选择器 | 自己用 Tailwind 生成工具类样式，产物不含全局重置，锁定与宿主相同的 Tailwind 次版本 |
| 插件不能做什么 | 不能写 Tailwind 工具类；不能改宿主组件的内部样式 | 不能带全局重置；不能用不同的 Tailwind 次版本 |
| 进入插件 API 的 | 布局原语；设计令牌（CSS 变量名与语义） | 同左，另加 Tailwind 的版本（进入共享清单的一项，控制器核对） |
| 宿主升级 Tailwind | 对插件无影响 | 次版本升级时插件要随之重建 |

- 第一条路里“可以写 CSS Modules”是本文对总体设计 4.8“只用宿主导出的组件与设计令牌”的放宽：局部样式不影响宿主与其他插件，又不把 Tailwind 版本拉进插件 API。这是一处设计取舍，列入 §19 第 19 条，已写入总体设计修订 7（决定 H-3）。
- **按验证 7 取第一条路**（原为工作假设）。原先的理由：它不把宿主的构建工具版本变成插件的兼容约束；调研 04 记录了 Tailwind v4 与 v3 同页共存时 `@property` 规则冲突的问题，运行时加载、各自构建的插件之间的行为没有权威资料。
- **样式产物的核对规则**（验证 7 报告第 5.3 节；决定 H-6）。构建预设（构建时）与控制器（安装时）共用同一份规则代码，各执行一次：① 构建预设生成的 CSS Modules 类名以插件名开头（插件名里的 `-` 换成 `_`，如 `p1_list__card-PTKTNN`），默认命名会在两个插件间相撞；② 每个复合选择器在括号外都带 `.<插件名>__` 类，`:root`、元素选择器、`.<插件名>__a button` 一类都拒绝；③ at 规则用白名单：`@media`、`@supports`、`@container`、`@starting-style` 递归核对其中的规则，`@font-face` 的 family 与 `@keyframes` 的名字必须以插件名开头，其余一律拒绝（含 `@property`、`@layer`、`@import`）；④ 只能声明以插件名开头的自定义属性，不能声明 `--matr-*`；⑤ `var()` 只能引用宿主令牌清单里的 `--matr-*` 或插件自己的自定义属性。字面的颜色与长度不禁止。
- 判定标准见 §17 的验证 7。

### 9.8 弃用策略与 0.x 期间的规则【细化】（Q34）

总体设计 4.7 的弃用策略以“延长维护周期”为单位，而第一条延长维护分支要到 1.0 之后、有付费客户时才开（总体设计 13.1 第 20 项）。在那之前这个单位不存在。本文补上：

| 时期 | 周期单位 |
|---|---|
| 1.0 之前 | 不适用：插件 API 为 0.x，按下面的 0.x 规则 |
| 1.0 之后、第一条延长维护分支开出之前 | 两个次版本，约 8 个月，即社区补丁窗口（总体设计 13.1 第 25 项） |
| 延长维护分支开出之后 | 按总体设计 4.7：一个延长维护周期，即 18 个月（总体设计 1.8；决定 H-12） |

**1.0 之后**（沿用总体设计 4.7，补具体做法）：

- SDK 与设计系统的导出标为 `@deprecated` 后，至少保留一个周期单位，期间类型检查给出警告。
- 设计系统的主版本升级提供兼容导出；路由原语由 SDK 提供，宿主更换路由库对插件不可见（§9.6）。
- React 主版本升级至少提前一个周期单位公告；旧的分支在支持期内继续运行按旧主版本构建的插件。新旧 React 同页并存不作承诺（总体设计 4.7）。
- 共享清单里的弃用与别名标记写在 `shared-modules.json` 里，构建预设据此告警。

**0.x 期间**：

- 次版本之间允许不兼容变更，每次附迁移说明，列出改了什么、插件要怎么改（总体设计 4.7）。
- 补丁版本不得有不兼容变更。
- 每个平台次版本只实现一个插件 API 次版本；插件的 `host.pluginAPI` 范围不含它就拒绝安装。官方插件在同一个仓库里随平台一起改。
- v0.3 没有扩展框架后端（总体设计 3.2），插件 API 从 v0.6 起才对外；v0.6 实现的插件 API 版本为 0.6。

---

## 10. 声明式资源

### 10.1 共同规则【建议】

适用于 `FormHint`、`ColumnSet`、`Dashboard`，以及扩展带的 `RoleTemplate` 与 `ToolSet`：

- 都在 extension 组（RoleTemplate 在 iam 组），`v1alpha1`，集群级，对象名以 `<扩展名>.` 开头。
- 来自扩展包的对象带 `extension.matrspace.com/name` 标签，只有扩展控制器能写；平台管理员可以另建不带这个标签的同类对象作为覆盖。
- mcp 通道只读，不可写（RFC 0001 §12.3 的 hub 资源表，§15）。
- 容量预算（初值，待压测）：每类至多 2,000 个；单个对象不超过 64 KiB，Dashboard 不超过 256 KiB。

### 10.2 界面提示 `FormHint`【建议】（Q26）

表单分三层：schema 生成骨架 → 界面提示 → YAML 编辑器兜底（总体设计 4.8）。`FormHint` 是第二层，平台自有、带版本；骨架层当前用 RJSF，它的 uiSchema 不向扩展暴露，由宿主把 `FormHint` 编译成 uiSchema（总体设计 4.8）。

| 字段 | 内容 |
|---|---|
| `spec.target` | 组、版本、kind；一个 `FormHint` 只针对一个版本，CRD 有多个版本时各写一个 |
| `spec.priority` | 同一目标有多个提示时取高者；平台管理员的覆盖对象优先于扩展的 |
| `spec.steps[]` | 分步表单：`id`、`title`（i18n 键）、`collapsed`、`fields[]` |
| `fields[].path` | JSON Pointer（如 `/spec/sourceRef`） |
| `fields[].widget` | `text`、`textarea`、`number`、`switch`、`select`、`duration`、`quantity`、`labels`、`keyValue`、`resourceRef`、`secretKeyRef`、`configMapKeyRef`、`image`、`code` |
| `fields[].options` | 控件参数，例如 `resourceRef` 的目标 kind 与“只能选同一命名空间” |
| `fields[].visibleWhen` | 简单条件：另一字段等于某值时才显示 |
| `fields[].help` | 帮助文字（i18n 键） |
| `spec.hidden[]` | 不在表单里显示的路径（仍原样保留在对象里） |

- 不在 `FormHint` 里写默认值与校验规则：默认值来自 schema，校验以 server-side dry-run 为准（总体设计 4.8）。
- 骨架层的 RJSF v6 保留，但不用 `@rjsf/validator-ajv8`：它在运行时用 `new Function` 编译 schema，在 `script-src 'self'` 下被拦，只返回一条 CSP 报错、没有字段级错误；改用解释执行的校验器（验证 7，报告第 5.1 节）。表单关闭浏览器原生校验（RJSF 的 `noHtml5Validate`），校验仍以 server-side dry-run 为准（验证 7 报告第 7 节；决定 H-6）。
- 目标不是本扩展拥有的组时（例如为 `apps/Deployment` 加提示），属于“为别的资源提供界面”，在安装界面列出，但不算高危；同一目标的冲突按 `priority` 再按对象名决定。

### 10.3 列定义 `ColumnSet`【建议】（Q26）

| 字段 | 内容 |
|---|---|
| `spec.target` | 组、版本、资源 |
| `spec.priority` | 同 `FormHint` |
| `spec.columns[]` | `id`、`title`（i18n 键）、`jsonPath`、`type`、`format`、`priority`、`sortable`、`filterable`、`render` |
| `columns[].render` | `text`（默认）、`status`、`time`、`link`（指向另一个资源，名字取自另一个 `jsonPath`）、`component`（引用插件的 `columnRenderer`，§9.4） |

- `jsonPath`、`type`、`priority` 的写法沿用 CRD 的 `additionalPrinterColumns`（附录 A 第 18 条：`priority` 为 0 的在标准视图显示，大于 0 的只在宽视图显示）。选这个写法是因为它不依赖求值的位置：浏览器、agent 都能求值，Kubernetes 生态里也已经熟悉。支持的 JSONPath 子集由平台写定，浏览器与 agent 两侧按同一子集、同一组测试向量实现，不随所选的库变（决定 H-7）：字段访问 `.a.b`（键里含 `.` 等字符时写 `['a.b']`）；数组下标 `[n]`（n 为非负整数）；一个按字段等值过滤的 `[?(@.<字段>=="<字面量>")]`，用于从 `status.conditions` 这类列表里取一项，其后可以再接字段访问。不支持通配 `*`、递归下降 `..`、切片、并集与函数。结果只取第一个匹配；没有匹配时单元格为空。`matrctl ext build` 与控制器同步时拒绝超出子集的写法，从 CRD 的 `additionalPrinterColumns` 照搬的路径同样按此核对。
- `sortable` 与 `filterable` 只在 `/query` 路径生效；经 `/clusters` 透传 Table 响应的列表不提供任意列排序（总体设计 4.8）。在 `/query` 路径上，它们也只对 RFC 0002 §10.1 缓存清单内的类型、以及元数据里置了 `queryCache` 的本扩展类型（§3.3）生效；其余类型上这两个标记不起作用（裁定 U0002-5）。
- 列在哪一侧求值（agent 以 Table 表示缓存列值，还是严格按清单分流）由 RFC 0002 定（总体设计 4.8）；按 RFC 0002 §10.4，在 agent 一侧求值。在 agent 一侧求值时，`ColumnSet` 要经拉取连接下发到 agent；`render: component` 只在浏览器里有意义，agent 忽略它。本文的格式对两种结论都适用。

### 10.4 看板 `Dashboard`【建议】（Q27）

**结论：平台自有的外壳，内层直接采用钉版本的 Perses 看板定义。**

| 候选 | 做法 | 得失 |
|---|---|---|
| A：直接采用 Perses 的 `Dashboard` 或 perses-operator 的 `PersesDashboard` | 扩展带 Perses 的对象 | 省掉一层；但 Perses 仍是 0.x（0.55.1），perses-operator 的 CRD 还是 `v1alpha1`、`v1alpha2`（附录 A 第 14 条），平台 API 会直接跟着上游变；Perses 的看板自带数据源定义，与“查询一律经可观测访问代理”（总体设计 4.7）冲突 |
| B：平台外壳 + Perses 内层（采用） | `Dashboard` 的外层字段由平台定义并稳定；`spec.perses` 放 Perses 的看板规格，版本钉在版本元组里 | 外层稳定；数据源由平台注入；Perses 升级时平台负责迁移内层 |
| C：完全自有格式，编译成 Perses | 自己定义面板与查询 | 要维护一套与 Perses 等价的模型；没有收益 |

`Dashboard` 的字段：

| 字段 | 内容 |
|---|---|
| `spec.scope` | `platform`、`cluster`、`workspace`、`project`：在哪一级展示，也决定查询时套用的作用域 |
| `spec.title`、`spec.description` | i18n 键 |
| `spec.placement[]` | 出现在哪些页面（如集群概览、项目监控页）与顺序 |
| `spec.format`、`spec.formatVersion` | `perses` 与 Perses 数据模型的次版本（如 `0.55`） |
| `spec.perses` | Perses 看板规格：`display`、`variables`、`panels`、`layouts`、`duration`、`refreshInterval` 等（附录 A 第 14 条） |

规则：

- `spec.perses.datasources` 必须为空。平台注入两个逻辑数据源 `metrics` 与 `logs`，都指向可观测访问代理；查询只能引用这两个名字（总体设计 4.1、4.7）。
- 面板与查询的插件种类限于控制台当前版本内置的那一组（Perses 的核心插件在单独的仓库发布，附录 A 第 14 条），控制器安装时核对。
- 变量里涉及集群、命名空间的，绑定到 `spec.scope` 给出的范围，用户只能在其中选择；访问代理照常按用户身份强制过滤（总体设计 4.1）。
- Perses 升级（随版本元组）时，平台在升级流程里迁移已有对象的内层，或要求扩展重新发布；这一点进兼容矩阵。
- 本资源只承载扩展随包带来的看板。租户自己创建的看板是否用同一个 kind（带命名空间的版本），在可观测扩展设计里定。
- Perses 的前端组件能否嵌入控制台、在 `script-src 'self'` 下工作，原未调研，并入了验证 7（§17）。按验证 7 可以作为宿主内部依赖嵌入，把握中（报告第 5.10 节）：看板外壳与时序面板在不放开 `unsafe-eval` 时渲染并取数。条件：`@perses-dev/*` 的 ESM 包需要宽松的 CommonJS 互操作；emotion 运行时插入 `<style>`，需要 `style-src 'unsafe-inline'` 或 nonce；每次加载有 1 条来自 zod `Function("")` 探测的违规报告，被 zod 自己捕获，不影响功能；上游 peer 只声明 React 18（验证 7 实测）。另有四条（验证 7 报告第 5.10 节；决定 H-6）：宿主每次升级 React 主版本都要回归 Perses 嵌入；zod 开 `jitless`，免去那条违规报告（推断，验证 7 没有测）；Perses 主分块约 1 MB（gzip），只在看板页按需加载；它对 `@tanstack/react-table` 的 `ColumnMeta` 的全局类型扩充会进入宿主的类型检查，设计系统的表格不经 `meta` 传同名字段。不能时，看板由可观测扩展的 ui 制品自己渲染（验证 7 未采用），外壳格式不变。
- **`style-src` 的取舍**（决定 H-7）：首选 nonce，只用于 `<style>` 元素。网关提供控制台入口页时为每个响应生成一个 nonce，写进 `style-src-elem` 与页面；宿主给 emotion 的 cache，以及 Monaco、xterm.js 能接受 nonce 的接口，设同一个 nonce；`script-src 'self'` 不变，`worker-src` 同样限 `'self'`（总体设计 4.8）。nonce 管不到 style 属性：能不用 style 属性就不用；用不了时（Monaco 会写，验证 7 报告第 5.1 节），只对 `style-src-attr` 放开 `'unsafe-inline'`，`<style>` 元素仍要 nonce。样式策略是整页的，emotion、Monaco、xterm.js 按同一个结论处理（总体设计 4.8）。nonce 方案验证 7 没有测，由 D 线在阶段一实现控制台的 CSP 时在原型上验证：三者插入的 `<style>` 元素在 nonce 下都生效、`style-src-elem` 没有违规报告，即采用；`<style>` 元素也做不到 nonce 时，`style-src` 整体放开 `'unsafe-inline'`，只放开样式，`script-src` 不变。

**重新考虑的条件**：Perses 发布 1.0 并给出数据模型的兼容承诺时，评估改用候选 A 作为导入导出格式。

### 10.5 i18n【建议】

- i18n 是静态文件，放在声明式资源子制品的 `i18n/<语言>.json`（中英两种必备：`zh-CN`、`en`），**不建成 CRD**：消息文件不小，放进 etcd 没有收益（总体设计 4.6 的容量约束）。
- 网关与插件代码一样按 digest 提供（§9.5）；控制台加载插件时合并它的消息。
- 键必须以 `<扩展名>.` 开头；宿主拒绝合并不带前缀的键，避免覆盖内置文字。外壳内置文字的键以 `shell.` 开头，`ui.` 预留给设计系统；两者都是保留的扩展名（§3.8，决定 H-5）。
- 声明式资源（`FormHint`、`ColumnSet`、`Dashboard`、导航）里的文字一律写 i18n 键；ToolSet 的工具描述不走 i18n（§11.1）。

总体设计 4.7 的落点表原把 i18n 与 RoleTemplate 等并列为“hub、扩展控制器、随 Installation 删除”。按本节，它的安装者是网关的静态资源服务，删除随 UIPlugin（§19 第 8 条，已写入总体设计修订 7，决定 H-3）。

---

## 11. ToolSet

### 11.1 声明格式【建议】（Q31）

`ToolSet` 在声明式资源子制品里，extension 组，集群级，对象名 `<扩展名>.<工具集名>`。完整示例见附录 B.6（决定 H-6：本节末条补了工具名规范化后仍须唯一的核对）。

| 字段 | 内容 |
|---|---|
| `spec.title`、`spec.description` | 工具集的名称与说明（纯文本，展示给管理员与模型） |
| `spec.tools[].name` | 全名，必须以 `<扩展名>.<工具集名>.` 开头；字符只用字母、数字、`_`、`-`、`.`，总长不超过 128（附录 A 第 16 条） |
| `spec.tools[].description` | 工具描述，原样进入模型上下文；纯文本，至多 1,024 字符；不走 i18n：一个工具只有一份描述，管理员审阅的就是进入模型上下文的那一份 |
| `spec.tools[].access` | `read` 或 `write` |
| `spec.tools[].permission` | 本扩展虚拟组里的权限点（§8.5） |
| `spec.tools[].inputSchema`、`outputSchema` | JSON Schema |
| `spec.tools[].execute` | 两类执行体之一（§11.2） |
| `status` | 是否已启用（取自 Installation）、生效的摘要、被拒绝的原因 |

- 内核工具以 `matr.` 开头（`matr` 是保留的扩展名，§3.8），与扩展工具不会撞名。
- MCP 规范要求客户端把工具注解当作不可信的，除非来自受信的服务端（附录 A 第 16 条）。平台按 `access` 自己生成注解，不采用扩展自报的注解。
- **`approvedDigest` 覆盖整个工具定义**：工具集的 `title` 与 `description`，以及每个工具的 `name`、`description`、`access`、`permission`、`inputSchema`、`outputSchema` 与 `execute` 的全文；`apiRoute` 类工具另带上所指路由的方法、路径模板与权限点。规范化与写法同 §7.2，前缀 `ts1`。升级时其中任何一项变化（例如把一个已批准的“暂停”工具改成删除别的资源，或改指别的路由），该工具集停用，等管理员重新审阅（总体设计 4.7：工具描述需要管理员审阅）。
- **`inputSchema`、`outputSchema` 不允许布尔子 schema**（决定 E-4；[补测报告 S3](../validations/s3-mcp-tools-call.md) 第 5.6、7 节；§17 待评审第 22 条 ①）：`inputSchema`、`outputSchema`（含内核工具）的任何一层都不允许布尔子 schema，输入、输出两侧都查，控制器拒绝。理由是输入一侧的实测：Gemini CLI 0.68.0 在 `matr.tools.call` 的 `arguments` 为 `true` 时丢掉整个服务器条目的工具（补测 S3 第 5.6 节）；输出一侧同样（验证 11 [报告](../validations/11-mcp-clients.md) 第 5.7 节）。补测里实测被拒的只有 `arguments` 为 `true` 的写法（V1，Gemini CLI 0.68.0 拒绝）；`additionalProperties: true` 的写法（V2）三个客户端都接受（补测 S3 第 5.6 节），补测的扫描按预注册的定义把它也计为布尔子 schema（补测 S3 第 5.1 节）。V2 也拒绝（决定 H-7）：`additionalProperties: true` 本身就是布尔子 schema，与“任何一层都不允许”的字面和补测扫描的定义一致；需要任意属性时写 `additionalProperties: {}`。官方 Go SDK 对 `any` 推断出 `true`、对 `map[string]any` 推断出 `additionalProperties: true`，工具注册时不能直接用推断的 schema。
- **工具名规范化后仍须唯一**（验证 11 [报告](../validations/11-mcp-clients.md) 第 7 节；决定 H-6）：Claude Code 与 Codex 把工具名里的 `.` 换成 `_`，只差 `.` 与 `_` 的两个名字会撞（推断，撞名本身没有测）。`matrctl ext build` 与控制器同步时核对：同一个包里的工具名把 `.` 换成 `_` 之后仍两两不同，否则拒绝，ExtensionVersion 置 `Verified=False` 并写明冲突的名字。扩展名不含 `.` 与 `_`（§3.8），内核工具以保留的 `matr.` 开头，所以不同扩展之间、扩展与内核工具之间换后不会撞名。

### 11.2 两类执行体【建议】（Q31）

**(1) Kubernetes 操作模板**（总体设计 4.9 A 第 1 条；决定 H-4：下面列表末条补了 `access` 与 `operation` 的一致性核对）

```yaml
execute:
  kubernetes:
    operation: patch               # get | list | create | patch | apply | delete
    resource: {group: example.com, version: v1, resource: widgets}
    namespaceArg: namespace        # 取自哪个输入参数
    nameArg: name
    patch:
      type: merge
      template: {spec: {paused: {$arg: paused}}}
```

- 由内核的通用工具路径执行：身份、dry-run、句柄、协议内确认、审批与内核工具相同（总体设计 4.9 A、RFC 0001 §12.4）。`delete` 一律生成 ApprovalRequest：平台判断不了扩展资源的删除是否可逆，所以比内核工具从严。
- 参数只能替换 JSON 的值（`$arg`），不能替换键、路径或拼接字符串；名字与命名空间参数按 DNS 名校验。这对应总体设计 4.9 A“禁止拼接命令行”的同一类风险。
- `apply` 的输入必须是目标 kind 的完整对象，以 dry-run 校验。
- 目标资源受 mcp 通道的 RBAC 上限约束（RFC 0001 §12.1）；扩展资源要进读清单见 §11.4。
- **`access` 与 `operation` 一致**（决定 H-4）：`access: read` 的只能是 `get`、`list`；`access: write` 的只能是 `create`、`patch`、`apply`、`delete`。执行体由内核执行，这条核对是准确的，不同于 APIRoute 类的粗核对；`matrctl ext build` 与控制器同步 ToolSet 时都拒绝不一致的，ToolSet 的 `status` 写明原因。所以 `matr.tools.search` 按 `access` 隐去写工具（§11.3，决定 T-3），对这一类是准确的。

**(2) 调用本扩展的 APIRoute**（总体设计 4.9 A 第 2 条）

```yaml
execute:
  apiRoute:
    route: diagnose                # 必须是本扩展 apiRoutes 里 mcp: true 的路由
    pathParams: {workspace: {$arg: workspace}, project: {$arg: project}}
    body: {$args: true}            # 整个输入作为 JSON 请求体
    preview: diagnose-preview      # 写工具可选：返回将要做什么的预览
```

- 网关以 `mcp` 通道签发扩展身份凭据（带 `mcp` 声明）去调用后端；后端若再回调，走 mcp 通道的回调身份（§8.7；按验证 5 取候选 A，即本扩展的 `mcp` impersonator），受 MCP 路径上限约束。
- 权限点必须等于该路由的权限点，能调路由的人才能用这个工具。
- `read` 工具只能指向 `GET` 路由；`write` 工具只能指向 `POST`、`PUT`、`PATCH`、`DELETE` 路由。平台据此做一条粗的核对；后端在 `GET` 上做写，平台验证不了，这一点写进安装界面（总体设计 4.9 A：读写属性是扩展自报的）。
- `write` 工具每次调用都要协议内确认。声明了 `preview` 时，网关先调预览路由，把结果给人看，句柄绑定预览结果的摘要；执行时网关带 `Idempotency-Key`（取句柄的标识），后端必须按它去重。这是 APIRoute 写工具的防重放：它没有 Kubernetes 的 resourceVersion 可用（RFC 0001 §12.4 的做法不适用）。
- 返回结果按不可信数据处理（总体设计 4.9 A），只接受 JSON 与纯文本，至多 256 KiB。

两类都只允许受信扩展贡献。“受信”按当前的信任根判定（§6.1）：已装扩展的签名者被撤销后，它的工具集立即停用（§4.7），不因为“1.0 只有受信扩展”就自动满足。

### 11.3 启用与发现【建议；已验证 11；改路径保留 A 与否已定（决定 E-3）；B 的 `matr.tools.call` 已定（决定 E-4；补测 S3）；只读令牌下搜索结果隐去写工具已定（决定 T-3）】（Q28）

**验证 11 的结论**（2026-11-15，[报告](../validations/11-mcp-clients.md) 第 5.5、5.8、6 节）：按本节判定标准取 B（目录搜索加按名调用）。按两条路径的字面，路径 1 只在 Codex CLI 上成立（5/5，用户手工写 `--scopes`），路径 2 只在 Claude Code 上成立（5/5），没有一条路径在两个客户端上成立；原因在客户端一侧：Claude Code 与 Gemini CLI 重新授权时只申请固定的一组范围，工具列表变化的通知只有 Claude Code 收得到。把握中：取 B 依据的事实清楚，但 B 的 `matr.tools.call` 没有实现、没有测，这条结论是“A 的两条路径不成立”，不是“B 已验证可用”。

**验证 11 的结果**（2026-11-15，[报告](../validations/11-mcp-clients.md) 第 5.5、6 节）：用户在客户端里重新授权、授权服务器在同意页签发未申请的工具集范围，这条做法在三个客户端上都走得通（Claude Code、Gemini CLI 各 10/10；Codex CLI 靠 `--scopes` 10/10，申请里不带、同意页加入的补测 1/1），但本节没有这条路径，不计入判定。要不要改路径来保留 A，报告交 E、A 线裁定；它的前提只在原型里模拟过，没有用真实的库与同意界面测过。本节的两条路径与判定标准暂不改，候选 B 按验证 11 采用不变；是否改路径保留 A，待 E、A 线决定（验证后待定的事第 3 条）。

**决定 E-3**（2026-11-15，[决定记录](../validations/decisions-2026-11-15.md)）：不改本节的两条路径与判定标准，候选 B 定案；候选 A 不保留，描述留在下表（验证 11 未采用），RFC 0001 §6.4 的工具集范围一项维持撤回；以后客户端行为变了要重新评估 A 时，先写新标准再测。**决定 E-4**：B 的 `matr.tools.call` 在本文定稿前补测；补测的判定标准与结果的处置见 §17 验证 11 末；补测已做，结果见下一段，本节 B 一行的参数与 schema 约束已按补测结果写入（参数见下表 B 一行；布尔子 schema 的校验写入 §11.1），本节的定稿时点记入总体设计 13.1。

**补测结果**（2026-11-16 至 11-18，[补测报告 S3](../validations/s3-mcp-tools-call.md) 第 5.7、6 节）：落预注册第 3 节映射的第 3 行：五条都满足，B 有实测依据，E-3“不改，取 B 定案”维持，本节按 B 定稿。正式运行 formal1 与补做 fix1 五条都满足；复核重跑 review1 第 ③ 条因驱动没有应答一次 Codex 的对话框而无法判定，单看落第 2 行；三次里到达服务端的次没有不符合的。逐条（formal1）：① 三个客户端的会话都没有拒掉列表（Claude Code 20、Codex（出厂）15、Gemini CLI 15、Codex（开关）9 个会话，拒掉 0 个）；② Claude Code、Codex（出厂）、Gemini CLI 都是 5/5；③ 26 次有效，全部符合；④ 执行过的写 15 次，提示、句柄、请求体三处都对得上，17 种原始 HTTP 都符合；⑤ 36 次调用、78 个下游请求（不同的 77 个）的 `mcp-tool` 都是目标工具全名。把握：服务端一侧（③–⑤）较高；客户端一侧限于所测的三个版本，且驱动对 Codex 不可靠（72 个对话框里 3 个没有应答）。主要局限：授权服务器是原型，不是验证 4 选定的库；hub 与 member-1 是 envtest；模型是替身，真实模型会不会先搜索不在本补测内。逐条的写法与依据见 §17 验证 11。

**决定 S-2**（2026-11-18，[决定记录](../validations/decisions-2026-11-18.md)）：接受用补做 fix1 替代复核重跑 review1 的“无法判定”，落第 3 行，本节按 B 定稿；追认“没有到达服务端的调用算无效、不计次”的读法；另请人离线复核 fix1 与两版驱动，不加跑，不用驱动第二版重跑。未采用的是：不接受，落第 2 行，到 2026-11-29 回到决定 E-4；连“算无效”也不认，落第 1 行，回到 E-3。落第 3 行依据两处，预注册与补测约定都没有写驱动失败怎样处理、几次运行怎样合并（看到结果之后定的读法，决定 S-2）：① 合并规则是执行者看到 review1 的结果之后、按预注册 2.8 的“环境原因”与“记到刷新”两条类推写出、在 fix1 开跑前提交的（`4fce590`）；② “没有到达服务端的调用算无效、不计次”是冻结前、看过开发期试跑之后定的读法。两者由负责人接受并追认。详见 §17 验证 11。

总体设计 4.9 A：扩展工具默认不进 `tools/list`；平台管理员在 Installation 上启用工具集后它才可被发现；无状态规范下“加载”不能挂在会话上。

**第一级：管理员启用**。Installation 的 `toolsets[].enabled` 与 `approvedDigest`（§5.3）。未启用的工具集对任何令牌都不存在。

**第二级：令牌怎样选用已启用的工具集**。两个候选：

| 候选 | 做法 | 得失 |
|---|---|---|
| A：映射为令牌的权限范围（原为工作假设；验证 11 未采用） | 每个已启用的工具集对应一个权限范围 `mcp:toolset:<扩展名>.<工具集名>`。OAuthClient 的 `allowedScopes` 逐个列出客户端最多能申请哪些，不提供“全部已启用的”这种通配；用户在同意页看到工具集名与说明，同意记录里写的是当时的具体名单。`tools/list` = 内核工具 + 令牌权限范围内的工具集的工具，再按权限点与 MCP 路径上限裁剪 | 列表随令牌而不随连接变化，与无状态规范一致，网关多副本下结果相同；模型看到的是真实的工具定义。代价：加一个工具集要重新授权；令牌里的权限范围变多 |
| B：目录搜索加按名调用（按验证 11 采用；决定 E-3 定案；按补测 S3 与决定 S-2 定稿） | `tools/list` 只列内核工具、`matr.tools.search` 与 `matr.tools.call`；模型先搜索，再经 `matr.tools.call` 以工具名与参数调用。按补测 S3 的实测写定：搜索返回已启用、调用者有权限点的扩展工具的全名、说明、`access`、`inputSchema`（另按令牌的权限范围隐去写工具，不属于按实测写定的部分，决定 T-3，见表后“只读令牌下搜索结果里的写工具”一条）；调用的参数为 `name`（目标工具全名，精确查找）加 `arguments`（对象，`{"type":"object"}`）；写工具的确认里，提示与句柄绑定目标工具与它的参数摘要（工具名、换行与规范化参数的 SHA-256） | 不需要重新授权；代价：客户端看到的只有一个通用调用工具，按工具区分的确认与展示退化，依赖服务端的协议内确认 |

- 内核在两种候选下都提供 `matr.tools.search`：返回已启用、且调用者有权限点的工具集与工具的名字和说明；候选 A 下另返回所需的权限范围。B 下搜索返回的内容按补测 S3 写定，见上表 B 一行；另按令牌的权限范围过滤，只带 `mcp:read` 的令牌搜不到写工具（决定 T-3（2026-12-06），见下面“只读令牌下搜索结果里的写工具”一条）。
- **B 的定稿附一个条件**（预注册 2.7 与第 3 节的映射，[补测报告 S3](../validations/s3-mcp-tools-call.md) 第 2 节照录）：真实模型会不会先搜索、再按名调用，不在补测内，补测里模型是替身。总体设计 11.1 第 9 项的评测集加入一组“先搜索、再按名调用”的题（判法初值见补测 S3 第 2 节照录的预注册 2.7，第 9 项运行之前可以调整）；被评测的模型都在对照题上达标、这组都不达标时，回到决定 E-3。这发生在阶段二前，晚于本文定稿。
- **只读令牌下搜索结果里的写工具：隐去**（已定，决定 T-3（2026-12-06），[决定记录](../validations/decisions-2026-12-06.md)；原为“待定，不按实测写定”，补测 S3 第 6、7 节）。补测的原型里，只读令牌下 `matr.tools.search` 的结果里有写工具。这是原型自己的取舍，预注册只把它列为另记，没有当作需求测过。B 下扩展工具经搜索发现，而 RFC 0001 §12.2 对平台服务账号写“网关在 `/mcp` 上只列出、只执行读工具”。只读令牌（尤其平台服务账号的令牌）的搜索结果要不要隐去写工具，原写与 RFC 0001 §12.2 对齐后再定，定下后作为 RFC 0001 §15 的用例。决定 T-3 按 RFC 0001 §12.2 与总体设计 4.9 A 对齐，定为隐去：
  - 搜索按令牌过滤，只返回在下面这几项上令牌能调用的工具。在“已启用、调用者有权限点”之外，`access` 为 `write` 的工具只对带 `mcp:write`、且凭据类别不是 `serviceaccount` 的令牌返回（RFC 0001 §6.3、§12.2）；只带 `mcp:read` 的令牌搜不到写工具，平台服务账号的令牌也包括在内。
  - 这几项判断与 `matr.tools.call` 执行前的检查用同一套规则，不另写一套：在工具集、权限点、权限范围与凭据类别这几项上，搜得到的不会因这几项被拒，搜不到的按名调用必在其中一项上被拒。按集群的写开关、MCP 路径上限、目标对象上的 RBAC 与客户端是否支持协议内确认，取决于调用参数或这一次请求，搜索时不判断，只在调用时由原有的强制点拒绝（RFC 0001 §12.1、§12.2；总体设计 4.9 A）；所以搜得到不等于一定执行成功。
  - 总体设计 4.9 A 对 `tools/list` 另写按 MCP 路径上限裁剪（上表候选 A 一行同样）。扩展工具的上限取决于目标集群等调用参数，搜索不做这一项；本决定不改 4.9 A 对 `tools/list` 的写法。与内核工具在 `tools/list` 里的裁剪一致的，只是按权限范围这一项。
  - 过滤只是第一道尽力而为的关口，不构成边界（总体设计 4.9 A）：`matr.tools.call` 照旧逐次检查，只读令牌按名直接调写工具时以权限范围被拒、不出现确认（补测 S3 第 5.3 节 (d)，原型实测）。过滤按工具的 `access` 判读写：Kubernetes 操作模板类的 `access` 经与 `operation` 的一致性核对（§11.2，决定 H-4）；APIRoute 类是扩展自报的，只有按 HTTP 方法的粗核对（§11.2）。判错只影响搜索里看到什么，不影响边界。
  - 依据：总体设计 4.9 A 写“令牌不带写权限范围时网关不列出写工具”；B 下扩展工具只经搜索发现，“列出”就落在搜索结果上。内核工具在 `tools/list` 里按令牌的权限范围裁剪（总体设计 4.9 A“工具预算”；原型同样如此，补测 S3 第 4.4 节：只读令牌下只列读工具）。补测的原型对未启用的工具集与调用者没有权限点的工具，搜索结果本来就是空的（补测 S3 第 5.3 节 (a)(b) 的另记，不进判定）；隐去写工具，是把同一原则延伸到权限范围。MCP 2026-07-28 允许 `tools/list` 随请求出示的授权变化，规范举的例子就是只返回调用者被授予的权限范围允许的工具（附录 A 第 16 条）；搜索结果是工具的输出，规范不约束，这里取同一取向（类推）。
  - 后果：只读令牌的用户在搜索里看不到写工具；要写，由平台管理员把 `mcp:write` 加进客户端的 `allowedScopes` 并经用户同意，与内核写工具现在的做法相同。官方助手的客户端默认只有 `mcp:read`（RFC 0001 §6.5），在搜索里同样看不到扩展的写工具；建议模式以后若要提议扩展写工具，另行设计，不放宽搜索。
  - 隐去之后的搜索结果没有实测，用例见 RFC 0001 §15“只读令牌的搜索结果不含写工具”一行。本决定不改补测 S3 的落行，也不改补测前写定的判定标准。
- 候选 A 下，令牌缺少某个工具集的权限范围时，调用其工具返回 MCP 规范定义的 `insufficient_scope` 质询，`WWW-Authenticate` 里带所需的权限范围；客户端可以据此做增量授权（附录 A 第 16 条）。日后新启用的工具集一律经这条增量授权进入令牌，不因为用户以前同意过就自动进入。
- **候选 A 下扩充工具集的触发路径**。令牌范围之外的工具不出现在 `tools/list`，客户端只有调用了一个未列出的工具名才会收到 `insufficient_scope`，这一步未必会自然发生。所以平台给出两条确定的路径：
  1. 模型调用 `matr.tools.search`，结果里带所需的权限范围；客户端（或用户在客户端里）据此发起带新权限范围的授权。
  2. 管理员启用工具集后，网关对开了订阅流的客户端发工具列表变化的通知；用户在客户端里重新授权，选中新工具集。
- 一枚令牌至多带 20 个工具集的权限范围（初值），避免令牌过大（候选 A 下；决定 E-3 未采用）。
- **权限范围的词表以 RFC 0001 为准**（§6.1、§6.4、§6.5）。RFC 0001 §6.4 已在候选 A 下把 `mcp:toolset:<扩展名>.<工具集名>` 这一类加进词表，并写明它在 OAuthClient 的 `allowedScopes`（§6.4）、平台服务账号的 MCP 令牌（§6.3）与助手的令牌交换（§6.5）里怎样取用，校验规则在 §6.1。原定验证 11 的结论为 B 时这一项撤回；按验证 11 取 B，这一项撤回，RFC 0001 §6.4 已按此改写（验证 11）。按决定 E-3 不改路径保留 A，这一项维持撤回（§17“验证后待定的事”第 3 条）。
- `tools/list` 的结果按 RFC 0001 与总体设计 4.9 A：标为私有缓存，保持固定顺序（内核工具在前，工具集按名字排序；“工具集按名字排序”是候选 A 下的写法，决定 E-3 未采用）。管理员启用或停用工具集后，对开了订阅流的客户端发送工具列表变化的通知（附录 A 第 16 条；候选 A 下，决定 E-3 未采用）。

**判定标准**（并入验证 11，开始前由 E、A 线确认）：

- 在受支持清单里至少两个客户端上，按上面的路径 1 与路径 2 各做 5 次（初值），每次都能完成授权，并在新令牌下拿到含新工具集的 `tools/list`，取 A；否则取 B。
- 另设一个单独的测点，不进判定：客户端会不会调用 `tools/list` 之外的工具名。会的客户端，`insufficient_scope` 路径对它额外可用；结果记进受支持客户端清单。
- 两者不同时提供：B 的通用调用工具若不再按权限范围限制，A 的限制就失效。

（2026-12-06 补记：上面的标准按负责人授权由编排者代 E、A 线确认，标准本身不改；决定 H-10。）

### 11.4 与 MCP 路径权限上限的关系【建议】（Q29）

按 RFC 0001 §12.1：mcp 身份的读清单是允许清单，新装的 CRD 默认读不到；编译产物平铺写出、不用聚合；扩展要把自己的资源并入，只能经“hub 上的申明对象”，由 hub 把 MCPAccessPolicy 与这些申明合并、按不变量校验后编译成平铺的规则再下发。本文把这个“申明对象”落实为：Installation（它的已批准摘要覆盖 `mcpRead`），内容取自已验签的元数据。约束：

- 扩展在元数据的 `mcpRead` 里列出要并入读清单的资源。只能是本扩展 `apiGroups` 里的资源；不能是 Secret，不能是任何子资源。
- `mcpRead` 计入权限摘要，安装时与其他权限一起批准。
- **由平台编译，不由扩展安装**：MCPAccessPolicy 的控制器把已批准的 `mcpRead` 并进 `mcp` impersonator 的上限规则（RFC 0001 §12.1 的编译产物 `matr:impersonator:mcp:ceiling`），按 RFC 0001 §12.1 的不变量校验。扩展的安装身份不创建任何含 `impersonate-on` 动词的对象；它也创建不了，因为它自己不持有这些动词（§7.5）。
- **两侧的落地**。hub 上由控制器直接写；成员集群上，hub 编译后与 RBAC 编译产物走同一条拉取路径下发（RFC 0001 §12.1 的编译产物表；承载是 RFC 0002 §6.3 的 `system.impersonation`）。只并进 `clusterSelector` 选中、且装了本扩展成员集群侧的集群。
- **写方向不能经扩展并入**。MCP 写只能由平台管理员在 MCPAccessPolicy 里显式打开（RFC 0001 §12.2）。
- 卸载、或签名者被撤销时（§4.7），从上限规则里移除。

---

## 12. 交付形态

### 12.1 系统扩展与普通扩展【细化】

总体设计 3.2：两者用同一种包格式、同一个 Installation，区别只在随内核的版本元组发布与升级。本文落实为：

| 方面 | 系统扩展 | 普通扩展 |
|---|---|---|
| 怎样认定 | 内核的已签名版本清单（总体设计 4.10）列出的扩展名；Installation 的 `status.system` 为真 | 其余全部 |
| 版本由谁决定 | 内核的版本清单钉住版本；Installation 的 `spec.version` 必须等于它，不接受范围与自动升级 | Installation 的 `spec.version` |
| 什么时候升级 | 随内核升级，由内核升级流程改写 Installation 的版本 | 管理员或自动升级策略 |
| 来源 | Catalog `matrspace` | 任意 Catalog |
| 签名者 | TrustRoot `matrspace` | Catalog 允许的签名者 |
| 权限申明的例外 | 内核的版本清单可以逐项列出 §7.2 之外的例外（hub 侧的 `podSecurity`、`clusterRules` 白名单之外的资源、本组之外的通配等），控制器按清单放行，并照常在安装界面列出 | 无 |
| 目前有哪些 | 集群生命周期：一个扩展 `cluster-lifecycle`，含 Cluster API core、kubeadm 的两个 provider、已有主机 provider 与默认不部署的原地更新组件，只有 hub 侧（RFC 0004 §17.7） | 其余一方扩展与第三方扩展 |

例外由内核的版本清单列出，而不是由包自报，理由与“元数据里不出现是不是系统扩展”相同（§3.3）。

**分工**。包格式、接管约束与例外机制归本文；系统扩展由哪些组件构成、拆成几个扩展、需要哪些例外、引导流程怎样装，归 RFC 0004（总体设计 11.5 表第 4 行），见 RFC 0004 §17.2、§17.7。例外清单的内容以 RFC 0004 §17.7 的例外表为准。本文的例外机制能承载的种类：

| 例外的种类 | 本文默认的规则 | 已知要例外的（来源） |
|---|---|---|
| hub 侧 `clusterRules` 白名单之外的资源与本组之外的通配 | §7.2 hub 侧第 1 条、通配规则 | Cluster API core：集群范围内 Secret 的读写，对 bootstrap、controlplane、infrastructure 等 provider 组的资源通配（附录 A 第 22 条；按 RFC 0004 §17.7 拆成一个扩展后，这些组都是本扩展的组，通配不再需要例外，剩下集群范围内的 Secret，即 RFC 0004 §17.7 例外第 1 项。这一项的读限不住，后果见 §7.7“做不到”的末行：这个扩展的任一身份失守即等同 hub 失守） |
| 带 `aggregationRule` 的角色 | 由控制器代建（§7.2） | Cluster API core 的 `aggregated-manager-role`（附录 A 第 22 条） |
| `namespacedRules` 按名字模式点名 `matr-*` 命名空间 | §7.2 hub 侧第 2 条 | provider 在 `matr-hosts` 里写 `HostTask`、读心跳 Lease 与 Enrollment，在 `matr-registration` 里读 Enrollment；SSH 引导组件在 `matr-host-bootstrap` 里读删 Secret（RFC 0004 §17.7 例外第 4、5 项）。`matr-capi-*` 里的读写走例外第 1、2 项的集群范围规则 |
| 绑定的主体是别的命名空间里的 ServiceAccount | §7.3 第三道 ② | provider 在 `matr-capi-*` 里创建 RoleBinding，绑定 `matr-hosts` 里的主机身份（RFC 0004 §17.7 例外第 3 项） |
| hub 侧出站 | §7.2 hub 侧第 5 条 | provider 连接成员集群的控制面与主机的 SSH 端口（RFC 0004 §17.7 例外第 7 项） |
| `ops` 组里生命周期资源的写 | §7.2 禁止项“对内核 API 组的写” | `UpgradePlan`、`NodeMaintenance`、`EtcdBackupPolicy`、`EtcdRestore` 的控制器（RFC 0004 §17.7 例外第 6 项、§21；CRD 由内核安装） |
| `runtime.cluster.x-k8s.io` 组的写 | §7.2 禁止项 | Runtime Extension 的注册（RFC 0004 §12.5） |
| 重新认证清单的行 | §7.2“扩展 CRD 的风险等级与重新认证” | provider 资源的高危写（RFC 0004 §24 第 8 条提出的条目） |

完整清单以 RFC 0004 §17.7 为准，按 §7.8 第 6 点试跑后写定（RFC 0004 §23“原型与评估”）。

### 12.2 系统扩展能否卸载【建议】（Q11）

**结论：可以不装；没有实例时可以卸载；有实例时拒绝卸载。**

- 只纳管的用户可以不装集群生命周期扩展（总体设计 3.2 的占用表）。
- hub 上还有任何 Cluster API 的 Cluster（即还有自建集群）时，拒绝删除这个 Installation，并列出这些集群。做法与 §5.8 第 1 步相同：控制器维护删除保护标签，准入策略据此拒绝删除，finalizer 再查一次。上游控制器在实例仍存在时被移除，会让这些集群失去调谐；这比“卸载不删数据”的一般规则更严。
- 没有实例时允许卸载（实例见本节末条），照常执行 §5.8，CRD 默认保留。
- 系统扩展不能单独降级：它的版本只随内核的版本清单变化（§12.1）。
- 具体“哪些对象算实例”以 RFC 0004 §17.7 的实例清单为准：Cluster API 的 Cluster、未报废的 `Host`（含入网中的）、未终结的 `UpgradePlan`、`NodeMaintenance`、`EtcdRestore` 阻止卸载；`HostPool`、`HostAction` 等记录与配置类对象不阻止。这份清单写进内核的已签名版本清单，控制器据此维护删除保护标签（RFC 0004 §17.7）。本文给 RFC 0004 的输入“还有已入网的主机时也应拒绝卸载”已被采纳：按 RFC 0002 §11.6，生命周期系统扩展没装时 `/host/*` 返回 404，这时卸载会让这些主机 agent 失联。

### 12.3 阶段一内置组件的接管【建议】（Q12）

阶段一还没有扩展框架后端（总体设计 3.2、11.5）。要接管的有三类：hub 引导流程装下的集群生命周期组件；成员集群上固定的内置 Bundle；内置模块（基础监控、GPU 监控、集群创建向导）在集群内的组件。

**阶段一现在就要遵守的约束**（不遵守，阶段二只能重装，不能接管）：

1. 每个将来会成为扩展的组件，都用 Helm 4 SDK 以 release 的形式安装，**release 名与命名空间按 §5.12 的按侧规则**：hub 侧 release 名等于未来的扩展名，命名空间 `matr-ext-<名>`；成员集群侧 release 名 `<名>-cluster`，命名空间 `matr-ext-<名>`（hub 这个集群上为 `matr-ext-<名>-cluster`），或该扩展将要申明的命名空间。hub 引导流程装集群生命周期组件同样如此，做法见 RFC 0004 §17.2 第 7 步；用 Helm 装、没有引导流程的 hub 由同节的 `matrctl hub prepare --with-lifecycle` 做同样的事。成员集群一侧由阶段一内置的 `Component` 类 Bundle 安装的，同样按这条取 release 名与命名空间（RFC 0002 §6.2 的 `spec.class` 一行已写明）。
2. CRD 不经 Helm 的 `crds/` 目录，由平台以 server-side apply 安装，字段管理者用 `matr-extension`，与阶段二的扩展控制器相同；同样带 `extension.matrspace.com/installation-uid` 注解，阶段一写占位值 `stage1:<扩展名>`，接管时改为 Installation 的 UID。
3. 所有对象带 `extension.matrspace.com/name` 标签。
4. 镜像引用的写法与阶段二 post-renderer 的改写结果逐字相同：同一个仓库地址、同为 `@digest` 形式（§3.6）。否则接管时 Pod 模板一变就会滚动重建。
5. 内置模块的前端按扩展点编写（总体设计 11.5），不直接引用宿主内部模块，只经 `@matrspace/sdk`。

**阶段二的接管流程**：

1. 管理员（或内核升级流程）创建 Installation，`spec.adopt: true`。`adopt` 只接受 TrustRoot `matrspace` 签名的包：第三方包不能接管阶段一装下的一方组件。
2. 控制器核对：hub 侧已有同名 release，且它的 chart 名与包里的 hub chart 一致、版本不高于要装的版本；CRD 的注解是 `stage1:<本扩展名>`；否则拒绝接管。
3. 照常走 §5.5 的校验、渲染核对与批准。
4. hub 侧以安装身份执行 Helm 升级（不是安装）。Helm 识别归属用的是 release 名与命名空间注解及 `managed-by` 标签（附录 A 第 8 条）；阶段一按约束 1 安装的对象天然带着它们。个别不是 Helm 创建的对象，用 Helm 4 的 `TakeOwnership` 接管（附录 A 第 8 条）。
5. 成员集群侧：为内置 Bundle 对应的 release 生成新的扩展 Bundle，带“接管”标记；agent 把 release 的归属转给新 Bundle 后，旧的内置 Bundle 以“只解除归属、不卸载”的方式删除（§5.4 第 6 点；按 RFC 0002 §6.3 的“转交归属”）。
6. 接管完成后，Installation 进入 `Installed`，之后的升级、卸载与普通扩展相同。

**验证方式**（总体设计 11.5 的“接管路径列入升级测试”）：用阶段一的构建装出 hub 与两个成员集群 → 升级内核到阶段二的构建 → 对每个内置组件创建带 `adopt` 的 Installation → 断言：没有 Pod 因接管而重建（版本未变的组件），每个工作负载的 Pod 模板哈希不变；没有 CRD 被删除；所有对象的归属转到 Installation；之后的一次升级与一次卸载正常；用第三方签名的同名包带 `adopt` 创建 Installation，被拒绝。v0.3 → v0.6 不承诺就地升级（总体设计 13.1 第 13 项），这只是阶段二内部的接管验证。

### 12.4 一方扩展的离线交付【建议】（Q13）

总体设计 4.10 原写“其余一方扩展并入基础包还是各自成为可选包，随扩展框架交付时定”。本文的建议如下，已写入总体设计修订 7（决定 H-3）：

| 包 | 内容 |
|---|---|
| 基础包 `base` | 系统扩展的扩展包；Catalog `matrspace` 的目录索引；TrustRoot `matrspace` 的签名公钥（列在已签名的版本清单里，§4.2） |
| 新的可选包 `extensions` | 全部其余一方扩展的扩展包（OCI layout）及其镜像，命名 `matrspace-extensions-<平台版本>-<架构>` |
| GPU 包 `gpu` | 不变：NVIDIA 与 HAMi 的镜像和 chart（总体设计 4.10）。AI 算力套件的扩展包在 `extensions` 里，它引用的镜像在 `gpu` 里，镜像的许可分开处理（总体设计 10.6） |

- 一个可选包而不是每个扩展一个包：一方扩展一起联测、一起发布（版本元组），分开交付只增加导入步骤。
- `matrctl` 导入 `extensions` 包时，把扩展包连同签名推到内置仓库的固定路径，更新内置 Catalog 的目录索引。导入不等于安装。
- 第三方扩展：`matrctl ext mirror` 从厂商的仓库或 OCI layout 文件导入，签名一并搬入（§4.6）。

---

## 13. 扩展点总表【建议】（Q32）

在总体设计 4.7 的表上逐项确认，并补上本文定下的契约位置。“开放”指核心团队之外的作者可以按契约实现；1.0 内都以扩展受信为前提。

| 扩展点 | 形态 | 对第三方 | 契约在哪里 |
|---|---|---|---|
| CRD 与控制器（hub chart、agent chart） | 扩展包内的工作负载，进程外 | 开放 | §3、§5、§7 |
| `APIRoute` | 进程外的 HTTP 服务，经网关的 `/ext/<名>` | 开放 | §8 |
| 以用户身份回调 | 进程外，经网关内部监听端口 | 开放（须申明回调范围） | §8.6、§8.7 |
| `RoleTemplate` | 声明式资源 | 开放 | §7.6 |
| `ToolSet` | 声明式资源；执行体为内核通用路径或本扩展的 APIRoute | 开放 | §11 |
| `FormHint`、`ColumnSet` | 声明式资源 | 开放 | §10.2、§10.3 |
| `Dashboard` | 声明式资源（Perses 内层） | 开放 | §10.4 |
| i18n | 静态文件 | 开放 | §10.5 |
| 前端九类扩展点 | ui 制品，与外壳同源加载 | 开放 | §9.4；`aiContextProvider` 在日后的不受信层不开放（§6.2） |
| 通知通道 | 进程外：接收 Alertmanager webhook 的适配器，以普通扩展包交付 | 开放 | 属于可观测扩展（总体设计 4.7），本文不改 |
| 集群模板组件（Service 负载均衡、存储驱动等；CNI 与控制面 VIP 除外，它们由 provider 的引导步骤安装） | 扩展包，经集群模板引用 | 开放；存储驱动进入默认模板须通过同名重入测试（总体设计 4.5 不变量第 4 条） | 本文的包格式；引用方式归 RFC 0004。组件清单与存储驱动健康检查声明的格式归 RFC 0004 §18：组件清单引用扩展包即可，本文不另设组件清单格式 |
| 身份连接器 | 一方编译进内核 | 不开放 | 总体设计 4.2、4.7 |
| 可观测后端适配器 | 一方编译进内核（可观测访问代理内） | 不开放 | 总体设计 4.7 |
| 集中索引 | 一方的可选扩展包，与网关之间是内部契约 | 不开放 | 总体设计 4.7 |
| 准入策略（扩展自带 ValidatingAdmissionPolicy） | chart 里的集群级对象 | 1.0 不开放：§7.3 第一道的对象种类不含它 | 需要时另起修订 |

与总体设计 4.7 的表相比，本表多了三行：以用户身份回调、集群模板组件、扩展自带的准入策略（1.0 不开放）。补进总体设计的建议见 §19 第 38 条，已写入总体设计修订 2。除此之外，本文没有发现总体设计正文里提到、而表里漏掉的扩展点。扩展创建 Bundle 不是扩展点，1.0 不开放（§8.9）。

---

## 14. 开发体验【建议】

### 14.1 `matrctl ext` 子命令

| 子命令 | 做什么 | 交付 |
|---|---|---|
| `mirror`（最小形态） | 在仓库之间或仓库与 OCI layout 文件之间复制扩展：index、全部子项、全部 referrer，目标仓库不支持 Referrers API 时同时写回退标签（§4.6）。与总体设计 11.3 F 线阶段一“一条命令镜像全部制品”共用同一段复制代码。做法沿用验证 10 的原型：复制 index 图，探测目标的 Referrers API，复制全部 referrer 及其 referrer（决定 H-6） | 阶段一（F 线）：验证 10 与总体设计 11.4 阶段一第 5 条的输入；验证 10 的矩阵里最小形态没有不通过的格子，没有发现缺陷（验证 10） |
| `init` | 生成骨架：`extension.yaml`、`charts/hub`、`charts/agent`、`ui/`（带 `@matrspace/plugin-build` 预设）、`resources/`（RoleTemplate、ToolSet、FormHint、ColumnSet、Dashboard、`i18n/` 的样例）、CI 样例。模板分四种：只有前端、后端加前端、包装上游 chart 的集群组件、全部 | 阶段二（A 线） |
| `build` | 严格校验元数据；把上游 chart 的 CRD 移到声明式资源，去掉 `inject-ca-from` 注解（§7.3）；把镜像标签解析成 digest；用样例 values 渲染并跑与控制器相同的核对（§7.3 第一道）；告警：未声明位置的形似镜像的字符串（§3.6）、CRD 里未申明的 `namespace` 引用字段（§7.7）；拒绝：两侧申明了同一个命名空间（§5.12）、版本号带大写字母、扩展名是保留名或以 `-cluster` 结尾（§3.8）、`tenantResources` 的对象模板违反 §3.3 的规则、落点只有 `hub` 的 CRD 置了 `queryCache`（§3.3）、Kubernetes 操作模板类工具的 `access` 与 `operation` 不一致（§11.2，决定 H-4）、`jsonPath` 超出平台写定的子集（§10.3，决定 H-7）、同一个包里的工具名把 `.` 换成 `_` 之后撞名（§11.1，决定 H-6）；构建 ui；输出本地 OCI layout 与权限摘要 | 阶段二（A 线，随 `init`） |
| `permissions` | 打印规范化的权限申明与摘要（`ps1:sha256:…`），供 GitOps 写 `approvedPermissions`；与控制器共用同一个 Go 包（§7.2）；可选打印按成员集群侧申明编译出的安装身份 RBAC 对象，供与 agent 一侧的编译结果比对（§4.4 判定标准第 2 条，决定 H-2） | 阶段二（A 线） |
| `publish` | 推送 OCI layout；用私钥或 KMS 对顶层 digest 签名（总体设计 4.7：publish 含签名）；可选更新目录索引与撤销制品并对它签名（§5.1） | 阶段二（A 线） |
| `verify` | 用给定的信任根离线验签，并打印子制品清单 | 阶段二（A 线） |
| `mirror`（完整形态） | 在最小形态上加：按目录索引批量镜像、断点续传、镜像后自动验签 | 阶段二（F 线） |
| `trust import` | 导入第三方信任根 | 阶段二（A 线） |
| `purge` | 清除已卸载扩展留下的命名空间与数据（§5.8） | 阶段二（A 线） |
| `dev` | 本机运行控制台外壳与热更新，用 `matrctl login` 得到的令牌把 API 请求代理到远端 hub（总体设计 4.7） | 1.0 之后（总体设计 11.3） |

总体设计 11.3 的 A 线阶段二只列了 `init` 与 `publish`。上表多出的子命令与 `mirror` 的提前，已写进 11.3，供第 10 周重排估算（§19 第 35 条，总体设计修订 2）。

扩展开发文档在阶段二交付（D 线，总体设计 11.3），覆盖本文 §3、§7、§8、§9、§10、§11 面向作者的部分。阶段二出口“团队外的人能照着文档写出一个扩展”（总体设计 11.4）以它为依据。

### 14.2 开发期的信任根

- hub 上不设开发模式开关（总体设计 4.7）。开发者在自己的开发 hub（`make dev` 的 kind 环境或任意测试 hub）里导入自己的开发公钥为一个 TrustRoot，配一个指向开发仓库的 Catalog，像正式扩展一样安装。
- `matrctl ext dev`（1.0 之后）在开发者本机运行外壳：插件代码在本机的源上运行，不进入 hub 的源；hub 的 CSP 不因调试放宽（总体设计 4.7、4.8）。它只覆盖前端；后端的调试走开发 hub。

---

## 15. 需要补进总体设计第 6 节的资源名（Q33）

extension 组现有的资源（Catalog、Extension、ExtensionVersion、Installation、APIRoute、UIPlugin、ToolSet）本文都给出了字段（APIRoute 见 §8.1，UIPlugin 见 §9.5 的字段表）；新增四个：

| 资源 | 组 | 范围 | 用途 | 状态 |
|---|---|---|---|---|
| `TrustRoot` | extension | 集群级 | 信任根配置：签名者的公钥、私有 CA 与身份约束（§4.2）。原对应第 6 节“名称未定”表的“信任根配置”，已并入第 6 节主表（总体设计修订 7） | 已定（决定 H-7） |
| `FormHint` | extension | 集群级 | 表单的界面提示（§10.2） | 已定（决定 H-7） |
| `ColumnSet` | extension | 集群级 | 列表的列定义（§10.3） | 已定（决定 H-7） |
| `Dashboard` | extension | 集群级 | 看板定义：平台外壳加 Perses 内层（§10.4） | 已定（决定 H-7） |

已有资源上本文定下的命名与字段：

| 资源 | 要点 | 出处 |
|---|---|---|
| `Catalog` | 来源（目录索引或仓库列表）、签名者、`maxIndexAge`、版本保留数；最大代数记在注解里 | §5.1 |
| `Extension`、`ExtensionVersion` | 对象名带 Catalog 前缀；版本对象只放摘要；Extension 的 `spec.ledger` 记版本与 digest 的首次记录 | §5.2 |
| `Installation` | 对象名等于扩展名；`approvedPermissions`、`toolsets[].approvedDigest`、`clusterOverrides`、`secretsFrom`、`includeHubCluster`、`crdAdoption`、`upgradePolicy.minAge`、`adopt`；条件与阶段的派生 | §5.3、§5.14 |
| `APIRoute` | 每个扩展一个对象，内含全部路由；`suspended`；spec 与 status 的字段表 | §8.1 |
| `UIPlugin` | `trustLevel` 在 1.0 只有 `Trusted`；登记 ui 与 i18n 的 digest；`suspended`；字段表 | §6.1、§9.5 |
| `ToolSet` | 对象名 `<扩展名>.<工具集名>`；两类执行体 | §11 |

不新增资源的：i18n 是静态文件（§10.5）；安装身份与回调身份是 ServiceAccount 与 RBAC（§7.5；回调身份按 §8.7 的结论，验证 5 取候选 A）；目录索引与撤销制品是仓库里的制品（§5.1）；扩展 CRD 的风险等级与 `reauth[]`、`tenantResources` 是元数据里的字段（§7.2、§3.3），编译进已有的对象。

**并入第 6 节“约定”的一条**（§19 第 47 条，已写入总体设计修订 2）：`<扩展名>.ext.matrspace.com` 形式的组是平台分配给各扩展的权限点命名空间，只出现在 RBAC 规则与访问检查里，不对应任何 API；任何扩展都不能拥有 `*.ext.matrspace.com` 下的组（§8.5）。

**本文用到的命名空间**。hub 上的命名空间清单以 RFC 0001 §14 为准，`matr-system` 在所有集群（含 hub）上只作 agent 一侧的命名空间（RFC 0002 §7.1）。下表各行 RFC 0001 已并入 §14 的命名空间表，受保护的名单由内核版本清单发布（§7.2）：

| 命名空间 | 在哪里 | 放什么 | 谁能读写 |
|---|---|---|---|
| `matr-platform` | hub | Catalog 的拉取凭据与 CA（§5.1）；网关读插件层用的 `matr-plugin-pull`（§9.5）；每个 Installation 的 Lease（§5.14）。平台命名空间本身归 RFC 0001 §14，本文只往里放这几样 | 平台管理员经本地 `matrctl` 写其中的 ConfigMap 与 Secret（不经网关，RFC 0001 §14 表后第 2 条）；扩展控制器管理 Lease；网关只能 get `matr-plugin-pull` |
| `matr-delivery` | hub | Installation 的 `valuesFrom`、`secretsFrom` 引用的来源（§5.3、§5.9）。命名空间本身归 RFC 0002 §6.2 | 平台管理员经本地 `matrctl` 写被引用的来源（不经网关）；delivery 控制器写修订记录与合并后的 values |
| `matr-ext-install` | hub | 各 Installation 的 hub 侧安装身份 `matr-install-<名>-hub` 及其令牌（§7.5） | 只有扩展控制器；网关没有任何权限 |
| `matr-ext-callback` | hub | 各扩展的 hub 侧回调 impersonator，以及每扩展的 Role 与 RoleBinding `matr:gateway-token:<名>`（§8.7，候选 A） | 扩展控制器创建与删除；网关只为逐个列名的回调身份取令牌（扩展控制器随身份建 Role 与 RoleBinding） |
| `matr-gateway-certs` | hub | 本文往里放网关的两张证书：客户端证书（Certificate `matr-ext-client`、Secret `matr-ext-client-tls`）与内部监听端口的服务证书（Secret `matr-gateway-internal-tls`）（§8.2）。命名空间本身归 RFC 0002 | 扩展控制器创建这两个 Certificate；网关读其中的 Secret，不新增权限 |
| `matr-ext-<名>` | hub 与成员集群 | 扩展的工作负载（§5.4） | hub 上由扩展控制器创建，成员集群上由 `matr-installer` 创建（§7.3）；该扩展的安装身份与工作负载读写 |
| `matr-ext-<名>-cluster` | 仅 hub 这个集群作为成员集群侧目标时 | 扩展的成员集群侧工作负载（§5.12） | 由 hub 上的 `matr-installer` 创建；该扩展的安装身份与工作负载读写 |
| `matr-system` | 成员集群（含 hub） | 成员集群侧的安装身份与回调身份（§7.5、§8.7）；hub 这个集群上另有网关为成员集群侧回调身份取令牌的 Role 与 RoleBinding `matr:gateway-token:<名>`（§5.12，决定 H-4）。命名空间本身归 RFC 0002 §7.1 | `matr-installer` 等 agent 身份；hub 上网关只为逐个列名的回调身份取令牌 |

**RFC 0001 §12.3 的对应行**（mcp 通道对 hub 资源的开放范围）。RFC 0001 §12.3 的 hub 资源表已按本文的资源名写出“extension：TrustRoot、Catalog、Installation、ToolSet、UIPlugin、APIRoute”与“extension：Dashboard、FormHint、ColumnSet”两行，取值与本文一致：

| 资源 | 读 | 创建 | 修改 | 删除 | 理由 |
|---|---|---|---|---|---|
| extension：`TrustRoot` | 是 | 否 | 否 | 否 | 即“信任根配置” |
| extension：`FormHint`、`ColumnSet`、`Dashboard` | 是 | 否 | 否 | 否 | 来自扩展包或平台管理员；改界面提示可以误导人 |

RFC 0001 §6.10 重新认证清单的“信任与代码”一行同样已写为 `trustroots`。

---

## 16. 测试与验收

**怎样读这张表**

- 层级：单元；集成（envtest，或单集群 kind）；端到端（`make dev` 的 kind 多集群，总体设计 10.2）；人工。
- 阶段：标“出口”的是该阶段的出口条件（总体设计 11.4）；其余在所测能力交付的阶段进入 CI，失败即阻断合入（总体设计 10.2 的安全回归）。
- 违规 chart、违规元数据与路径混淆输入做成一组测试夹具，`matrctl ext build` 与控制器的测试共用。
- **“实现完成”的含义**：本阶段标“出口”的用例全部通过；其余用例全部进入 CI 并通过；§17 中本阶段依赖的各项验证都已有结论，并已按结论回填本文。

**对应总体设计的出口与安全回归**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 11.4 阶段一第 5 条与 4.10 第 1、2 条：一条命令镜像、断网验签 | 验证 10 的矩阵（§17），保留为常驻回归 | 端到端 | v0.3（出口） | 矩阵里进受支持清单的每一格都通过 |
| 11.4 阶段二第 1 条：两个内置模块改造成扩展，可独立升级与卸载 | §12.3 的接管测试；对基础监控与 GPU 监控各做一次升级、回滚、卸载，卸载后 CRD 与数据保留、重装后恢复 | 端到端 | v0.6（出口） | 全部断言成立，含 Pod 模板哈希不变 |
| 11.4 阶段二第 1 条：团队外的人能照着文档写出一个扩展 | 请一位不在 A、D 线的工程师，只看扩展开发文档，用 `matrctl ext init` 写出一个“后端加前端”的扩展，签名、导入、安装、启用 | 人工 | v0.6（出口） | 完成；记录下的每个卡住的地方都已修进文档 |
| 一方扩展能按本文打包与安装 | §7.8 第 6 点所列的上游组件，各自打包、安装、升级、卸载（Cluster API 与 Flux 在 v0.6；prometheus-operator 与 GPU Operator 随各自的扩展交付） | 端到端 | v0.6（出口） | 全部成功，申明里没有为通过测试而加的临时例外 |
| 10.2：4.1 第 5 条硬约束对 `/ext/*` | 测试扩展后端返回 HTML、脚本、`Set-Cookie` 与跨路径重定向（RFC 0001 §5.5 已列） | 集成 | v0.6 | 全部被改写或拒绝 |
| 10.2：凭据错投 | 把扩展身份凭据投到对外入口、`/mcp`、`/query`、另一个扩展的 `/ext`、另一个扩展的回调 | 集成 | v0.6 | 全部被拒绝 |

**签名、目录与撤销**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 签名覆盖整个包（§3.1） | 篡改任一子项或镜像清单里的一个 digest；把一个版本的标签指向另一个 digest | 集成 | v0.6 | 安装被拒绝；`DigestChanged` 告警且不覆盖 |
| 签名者的范围（§4.2、§4.3） | 用 TrustRoot 里存在、但该 Catalog 没有列出的钥匙签名；签名者签了 `names` 之外的扩展名；第三方签名者签了一方保留名 `observability`；CA 型 TrustRoot 不写 `identities`；`identities` 的正则只匹配到子串 | 单元、集成 | v0.6 | 全部不受信或 `Ready=False` |
| 依赖看签名者（§3.5） | 第三方签名的同名包作为被依赖方 | 集成 | v0.6 | `DependenciesSatisfied=False, reason=SignerMismatch` |
| 目录防回退、防冻结、版本撤销（§5.1） | 把 `index` 标签指回旧代数；索引超过 `maxIndexAge`；`revoked[]` 列出已装版本（`Disable` 与 `Warn` 各一）；只发布撤销制品 | 集成 | v0.6 | 同步不回退；`IndexStale` 且自动升级暂停；被撤销的版本不可新装、不能作为升级或回滚的目标，`Disable` 的按 §4.7 关闭 |
| 签名者撤销（§4.7） | 删除钥匙后：已打开的页面、新页面、`/ext` 请求、回调、令牌交换、`tools/list`（候选 A 下；决定 E-3 未采用）与 `matr.tools.search`、经 `matr.tools.call` 按名调用该扩展的工具、工作负载 | 端到端 | v0.6 | 10 秒内：插件不再提供且已打开的页面被重新加载；路由返回 403；回调与令牌交换被拒；工具消失并发出变化通知（候选 A 下；决定 E-3 未采用）（B 下的期望是否只看 `matr.tools.search`，原为待定；决定 T-3（2026-12-06）：不只看搜索。B 下该扩展的工具从 `matr.tools.search` 的结果里消失，经 `matr.tools.call` 按名调用被拒（工具集已停用，§4.7、§11.3 第一级）；`tools/list` 只有内核工具、`matr.tools.search` 与 `matr.tools.call`，不因此变化）；工作负载照常；升级被阻断 |
| 验签的时间语义（§4.5） | 钥匙过 `notAfter` 后：新装、升级、改 values、集群新匹配、重连、回滚到历史 digest；删除钥匙后回滚；CA 型证书过期后新匹配的集群 | 集成 | v0.6 | 新装与升级失败；改 values、新匹配、重连照常；回滚到历史 digest 成功；删除钥匙后回滚被拒；CA 型新匹配的集群记为跳过 |
| 包的硬上限与子进程（§3.2） | 超过大小的层；解压炸弹；含 `..`、绝对路径、符号链接、设备文件的层；YAML 别名炸弹；values schema 带 `http` 与 `file:///` 的 `$ref`；渲染死循环 | 单元、集成 | v0.6 | 全部 `Verified=False` 或在时限内被中止；控制器主进程不受影响；没有任何出站连接与本地文件读取 |
| 元数据严格解码（§3.3） | 含未知字段的元数据；上一版 `apiVersion`；再早一版 | 单元 | v0.6 | 未知字段与过旧版本被拒；上一版被接受 |
| 扩展名的保留与派生名撞名（§3.8） | 扩展名为 `install`、`callback`、`shell`、`ui`（后两个按决定 H-5 补入）；扩展名以 `-cluster` 结尾（如 `widgets-cluster`） | 单元、集成 | v0.6 | `matrctl ext build` 与控制器同步都拒绝，ExtensionVersion `Verified=False` |

**批准与摘要**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 摘要的测试向量（§7.2） | 固定的一组元数据与期望的 `ps1:`、`ts1:` 值；同一元数据打乱字段与列表顺序 | 单元 | v0.6 | 控制器与 `matrctl ext permissions` 算出的值相同，且等于期望值；打乱顺序后不变 |
| 成员集群侧本地编译与本地信任根（§4.4 判定标准第 2、3 条） | 同一组元数据分别由 agent 一侧的编译代码与 `matrctl ext permissions` 编译成员集群侧安装身份的 RBAC；断开 hub 后，用 `matrctl` 直接在单个成员集群的 `matr-trust` 里加一个签名者，恢复连接后下发一个由它签名、本集群没有应用过的扩展版本；再断开 hub、删掉这个签名者，恢复连接后下发另一个由它签名的新版本 | 单元、端到端 | v0.6 | 两处编译出的 RBAC 对象相同；断开期间两次更新都完成；加入签名者后的版本被应用，删掉后的版本不应用并上报（决定 H-2） |
| 权限批准（§5.3） | 升级包分别只多一条规则、只改 `identity`、只改一条路由的权限点、只把一个 CRD 的 `queryCache` 置真、只改 `tenantResources` 里一个对象模板的 `spec`、只改一个工具的 `execute` | 集成 | v0.6 | 前五种停在 `UpgradePending`，第六种该工具集停用；旧版本照常运行；自动升级不越过 |
| 自动升级的观察期（§5.6） | 新版本在目录里出现不满 `minAge`；同一时刻管理员手工改 `spec.version` 到这个版本 | 集成 | v0.6 | 不满时不自动升级，满后升级；手工改版本照常升级（决定 H-2） |

**后端权限的三道强制**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 渲染核对（§7.3 第一道） | 夹具：带 CRD；未申明的 ClusterRole；超出申明的 Role；带 `aggregationRule`；绑定给 `system:authenticated`；未申明的钩子；清单外的镜像；`aggregate-to-*` 标签；写到别的命名空间；放行全部入站的 NetworkPolicy；webhook 规则为 `*/*`；webhook 指向 URL | 单元 | v0.6 | 全部被拒绝 |
| 第二道的覆盖范围（§7.3 第二道） | 关闭第一道（测试开关），用同一组夹具安装 | 集成 | v0.6 | 每一项的结果与 §7.3 第二道的表一致：表里“第二道拦”的由 apiserver 拒绝；“不拦”而第三道拦的由准入策略拒绝；钩子与镜像在没有第一道时能装上，这是预期 |
| 运行期护栏（§7.3 第三道） | 扩展工作负载：创建特权 Pod；改命名空间的 Pod 安全标签；创建未申明名字的 webhook 配置；运行期改 webhook 的 `rules`；把绑定给未申明的主体；以未申明的 ServiceAccount 起 Pod；写带 `owner: helm` 标签的 Secret | 集成 | v0.6 | 全部被拒绝；只改 `caBundle` 被允许 |
| 网络（§7.2、§7.3） | 申明了 webhook 的扩展装在纳管集群上；未申明的来源访问扩展的端口；hub 侧扩展访问 `egress[]` 之外的地址 | 端到端 | v0.6 | 默认策略下 webhook 仍然可达；后两种被拒绝 |
| 安装身份借用不到（§7.5、§8.7） | 扩展 operator 运行期以 `matr-install-<名>-hub` 起 Pod；以扩展工作负载的身份为安装身份申请令牌；以网关的身份为安装身份申请令牌；以集群管理员身份在 `matr-ext-callback` 里另建一个 ServiceAccount，再以网关的身份为它申请令牌；卸载一个扩展后，以网关的身份为它原来的回调身份名申请令牌 | 集成 | v0.6 | 全部失败：网关为 `matr-ext-callback` 里另建的 ServiceAccount 取令牌失败，卸载后 `matr:gateway-token:<名>` 已删除；网关为已装扩展逐个列名的回调身份取令牌成功 |
| hub 侧另行禁止与“等同特权”（§7.2） | hub 侧申明 `privileged`、`extraNamespaces: [kube-system]`、PriorityClass、集群范围读 Secret、`clusterAdmin`、`namespacedRules` 点名 `matr-keys`、`matr-pki`、`matr-capi-<集群名>`、cert-manager 签发器所在的命名空间；成员集群侧申明在别的命名空间创建 Deployment、`namespacedRules` 点名 `matr-system`、写名字以 `matr-` 开头的 ValidatingAdmissionPolicy；任一侧申明对 `runtime.cluster.x-k8s.io` 或 `ops` 组的写；hub 侧 `namespacedRules` 点名 `matr-inventory`，只申明 `clusterprofiles` 的 get、list、watch，与另加写动词或别的资源的各一（决定 H-4） | 单元 | v0.6 | hub 侧各项在同步时被拒；成员集群侧第一项被推导为“等同特权”，排在高危项第二位，其余两项被拒；对两个组的写被拒，内核版本清单列出的系统扩展例外被放行；点名 `matr-inventory` 的，只读 `clusterprofiles` 的被接受并计入权限摘要，另加写动词或别的资源的被拒（决定 H-4） |
| 扩展 CRD 的重新认证（§7.2） | 元数据缺 `risk`；`risk: normal` 却带 `reauth[]`；`reauth[]` 指向别的组；装好后经网关以会话写 `risk: high` 的资源，不带与带重新认证凭据；经 mcp 通道与扩展回调写它；卸载后再写 | 单元、集成 | v0.6 | 前三种同步即拒；不带凭据的写收到质询，带凭据的放行；mcp 通道与回调的写被拒；卸载后这些组已不在 `/apis` 白名单里 |
| 租户内容里的扩展对象（§3.3） | `tenantResources` 列出核心组的种类、集群级的种类；RoleTemplate 的成员集群规则引用未列出的本扩展资源；对象模板：`render: true` 不带 `template`、`render: false` 带 `template`、模板写了 `namespace` 或 `annotations` 或 `ownerReferences`、标签键用别的组或 `matrspace.com/` 前缀、出现 `$(user)` 这类不在五个之内的变量、替换后不符合 schema；列出 LocalQueue（附录 B.2 末的模板）后创建环境命名空间 | 单元、端到端 | v0.6 | 前三种同步即拒，对象模板的各项在 `matrctl ext build` 与同步时都被拒；最后一种 LocalQueue 随环境命名空间下发，`spec.clusterQueue` 为该企业空间的 ClusterQueue 名，租户上限含它 |
| webhook 的完整规格（§7.2） | 名字合规但规则为 `*/*`；指向外部 URL；运行期改规则；对 `kube-system` 里对象的写 | 集成 | v0.6 | 前三种被拒绝；`kube-system` 的写不经过扩展的 webhook |
| 准入策略的参数匹配（§7.3 的写法） | 一个集群 20 个扩展的参数对象由同一个绑定按选择器选中：每个扩展发违规与合规的请求；某扩展的参数对象被删除后它的安装身份发请求；受限档下 `matr-installer` 写一个放宽固定规则的参数；受限档下 `matr-installer` 新建一个 ValidatingAdmissionPolicyBinding（工作写法下） | 集成 | v0.6 | 违规只被自己的参数拒绝，合规不被别人的参数拒绝；没有参数对象时安装身份不存在（顺序保证）；放宽的参数被拒；新建绑定被拒（RFC 0002 §7.2 护栏 7） |
| 准入策略的规模（§7.3 的写法） | 200 个 Installation 的参数对象由同一个绑定选中时，被匹配请求的准入延迟 | 压测 | 1.0 | P99 增量不超过 10 毫秒（初值，待压测） |
| 跨命名空间引用（§7.7） | 参照扩展：租户 A 在 CR 里引用租户 B 的 Secret | 集成 | v0.6 | 被拒绝；一方扩展用它做回归 |

**CRD**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 升级安全（§7.3） | OLM 禁止清单里的每一项各一个；删除仍在 `storedVersions` 里的版本；删除 `lastUsedBy` 落在回滚窗口内的版本 | 单元、集成 | v0.6 | 全部被拒绝 |
| 归属与已有 CRD（§7.3） | 两个扩展声明同一个 CRD；成员集群上已有客户自装的同名 CRD，`onExisting` 分别为 `Fail`、`UseExisting`、`Adopt`；`deleteCRDs` 遇到 `UseExisting` 与接管来的 CRD | 集成 | v0.6 | 后者被拒；`Fail` 跳过该集群；`UseExisting` 不改它；`Adopt` 未确认时不接管；`deleteCRDs` 只删本 UID 的 |
| 转换 webhook（§7.3） | 带转换 webhook 的 CRD（如 Cluster API 的 Cluster）首次安装与新增版本的升级 | 集成 | v0.6 | 两步升级期间没有转换失败；`caBundle` 正确 |

**生命周期**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 安装可重入（§5.5） | 在第 1–11 步的每一步杀掉控制器再重启；删除停在每一步的 Installation；Helm 动作中途被杀 | 集成 | v0.6 | 每步各 3 次，最终状态与不中断时相同；删除后没有残留对象；中断的 Helm 动作被识别为 `HelmPending` |
| 并发（§5.14） | 两个 Installation 同时争同一个 CRD 或同名集群级对象；对同一个 Installation 连续提交两次变更 | 集成 | v0.6 | 只有一个成功，另一个 `CRDConflict`；同一 Installation 的动作串行 |
| 状态机（§5.14） | 转换表的每一行一个用例；`phase` 的派生规则 | 单元 | v0.6 | 全部与表一致 |
| 升级与回滚的顺序（§5.6、§5.7） | 正常升级与回滚；有断连集群时回滚；落在兼容窗口外的集群；断连集群重连时版本领先 | 端到端 | v0.6 | 升级时 hub 侧先于任何成员集群就绪，回滚时相反；断连集群要确认；窗口外阻断；领先的集群按策略回到目标版本 |
| 断连集群（§5.8、§5.11） | 断开一个集群后删除 Installation；重连；重连时同名的新 Installation 已存在 | 端到端 | v0.6 | 删除完成、该集群记为待处理；重连后清理完成；UID 不符时不删 CRD |
| 依赖（§5.10） | 被依赖方只装在部分集群；被依赖方处于 `Uninstalling` | 集成 | v0.6 | 依赖方只装到这些集群，其余报告跳过；`DependencyUninstalling` |
| hub 作为成员集群侧目标、单集群模式（§5.12） | 默认选择器不选中 hub；打开 `includeHubCluster` 后安装一个成员集群侧申明读 Secret 的扩展；单集群模式下的安装、升级、卸载与接管；`side: both` 的 CRD | 端到端 | v0.6 | hub 默认不被选中；读 Secret 的那个在 hub 上记为“跳过：违反 hub 侧限制”；两侧 release、命名空间、身份不冲突；`side: both` 的 CRD 只应用一次 |
| 机密不随 values 下发（§5.9） | 成员集群侧 `valuesFrom` 引用 Secret；用 mcp 通道与只读平台角色读 Bundle 与 BundleDeployment；`secretsFrom` 只点名一个集群 | 集成 | v0.6 | 第一种同步即拒；读不到任何 Secret 内容；只有点名的集群收到 Secret |
| hub 从旧快照恢复（§5.13） | 随总体设计 11.4 阶段二第 2 条的“用旧快照恢复”演练：快照之后撤销过签名者、停用过工具集、升级过一个扩展；另测首次安装（有 `HubEpoch`、没有 `Recovery`） | 端到端 | v0.6（出口，随该条） | 恢复后全部 Installation 暂停；被撤销的在确认前保持关闭；目录最大代数不回退；升级过的扩展置 `HubBehind`；没有向成员集群下发降级；扩展子系统的条目出现在 RFC 0002 的重放与核对工具里；首次安装时不暂停 |
| 系统扩展卸载（§12.2） | 有自建集群时删除集群生命周期的 Installation；RFC 0004 §17.7 的实例清单里列出的其他实例（例如未报废的主机）存在时删除 | 集成 | v0.6 | 都被拒绝 |

**APIRoute 与回调**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 路径的规范化与匹配（§8.1） | 路径混淆输入以 RFC 0001 §5.3 的那组为基础（编码的斜杠、`..`、重复的路径段、大小写变体），另加反斜杠、`.`、`;` 参数、`%00`、非 UTF-8；`/v1/public/..%2Fadmin%2Freset`；两条可能重叠的路由；后端分派到的路由与凭据的 `route` 不符 | 单元、集成 | v0.6 | 前几种返回 400，不到达后端；重叠路由安装被拒；不符时 Go 包返回 403 |
| 权限点（§8.1、§8.5） | 省略 `permission` 的路由；没有匹配任何路由的请求；同一企业空间里项目 P1 的管理员调用 `scope: project` 的路由访问 P2 | 集成 | v0.6 | 前者只对平台管理员开放；第二种 404，不转发；第三种在 `matr-proj-<P2 的 UID>` 里检查不通过，403 |
| 扩展身份凭据的校验（§8.4） | 错误的 `alg`、`typ`、`kid`；另一扩展的 `aud`；`exp - iat` 大于 60；过期超过 10 秒 | 单元 | v0.6 | Go 包全部拒绝 |
| 信任锚只有扩展服务中间 CA（§8.2、§8.4） | 后端收到隧道客户端证书（网关中间 CA 签发，主体备用名同为 `matr:gateway`）；后端连内部监听端口时，对端出示根 CA 下别的中间 CA 签发的服务证书；按 `rep` 直连某个副本；扩展服务中间 CA 换发期间新旧证书各一 | 集成 | v0.6 | 前两种 TLS 握手失败；直连副本校验通过；换发期间新旧两种都被接受 |
| 流式路由的续期（§8.3） | SSE 路由开着 5 分钟，期间持续回调与令牌交换；流关闭后续期；会话被撤销后 | 集成 | v0.6 | 流开着时全部成功；流关闭后续期被拒；会话撤销后流被断开、续期停止 |
| 回调的三项确认（§8.6） | 只带凭据；只带工作负载令牌；带别的扩展的工作负载令牌；从对外入口发起 | 集成 | v0.6 | 全部被拒绝 |
| 回调上限（§8.7） | 回调访问申明范围之外的资源；mcp 通道发起的回调访问 MCP 清单之外的资源；没有申明回调范围的扩展回调；候选 A 下回调去往受限档、未经本地授予的集群 | 集成 | v0.6 | 候选 A：前两种由 apiserver 拒绝。候选 B（验证 5 未采用）：写由准入策略拒绝，读由代理过滤。第三种都在网关处 403；第四种在网关处 403 并写明原因 |
| 回调不能做高危操作（§8.6） | 用户会话在重新认证之下，经扩展回调创建 OAuthClient、批准 ApprovalRequest | 集成 | v0.6 | 均被拒绝 |
| 按扩展的上限（§8.1） | 一个慢后端占满它的并发上限 | 压测 | 1.0 | 它返回 429；其他扩展与该用户的其余请求不受影响 |

**前端与工具**

| 性质 | 用例（含反例） | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| 插件 API 核对（§9.1、§9.2） | `pluginAPI` 范围不含宿主版本的插件；产物里带 React 副本的插件 | 集成 | v0.6 | 均被拒绝 |
| 插件产物的其余核对（§9.2、§9.4、§9.5、§9.7） | `plugin.json` 没有 `build`；`build.bundledPackages` 列出 `react`；JS 产物里带 `@matrspace/sdk` 的副本标记；清单 `metaData.publicPath` 不是 `auto`，或带 `getPublicPath`；样式产物带 `:root` 选择器、`@layer` 规则或声明 `--matr-*` 自定义属性；合规的参照插件 | 集成 | v0.6 | 前五种被拒绝，构建预设对同一份样式产物给出同样的结论；合规的被接受（决定 H-6） |
| 静态资源越界读取（§9.5） | `/plugins` 路径里的 `..` 与编码斜杠；没有列入 `files` 的文件；不在白名单里的扩展名；被暂停的插件 | 集成 | v0.6 | 依次 400、404、按附件下发或拒绝、拒绝 |
| ToolSet（§11） | 工具描述、`execute`、`permission` 在升级中变化；读工具指向 `POST` 路由；Kubernetes 操作模板类的读工具声明 `operation: patch`（决定 H-4）；APIRoute 写工具重放同一句柄；工具集启用后，已有的令牌（B 下只带 `mcp:read` 与带 `mcp:write` 的各一枚，调用者对工具集里的工具都有权限点） | 集成 | v0.6 | 前三种该工具集停用或被拒；Kubernetes 操作模板类读工具声明 `operation: patch` 的，`matrctl ext build` 与同步时被拒（决定 H-4）；后端按 `Idempotency-Key` 去重；已有令牌里不出现新工具集（候选 A 下；验证 11 未采用，B 下的期望随 §11.3 与待评审第 23 条确定）（补测后：§11.3 已按 B 定稿，待评审第 23 条已关闭；补测 S3 没有单独测“工具集启用后，已有的令牌”，B 下这一项的期望没有写定，待定）（决定 T-3（2026-12-06）：B 下的期望写定。已有令牌不重新授权（决定 E-3）；工具集的启用生效后，两枚令牌都能搜到其中的读工具，经 `matr.tools.call` 调用不在“工具集未启用、没有权限点”上被拒；写工具只有带 `mcp:write` 的那枚搜得到，只带 `mcp:read` 的那枚搜不到、按名调用以权限范围被拒（§11.3）；`tools/list` 不变，只有内核工具、`matr.tools.search` 与 `matr.tools.call`） |
| 工具名规范化后唯一（§11.1） | 同一个包里两个工具名只差 `.` 与 `_` | 单元 | v0.6 | `matrctl ext build` 与同步都拒绝，ExtensionVersion `Verified=False` 并写明冲突的名字（决定 H-6） |
| 布尔子 schema（§11.1） | `inputSchema` 某一层写 `additionalProperties: true`；同一处改写为 `additionalProperties: {}` | 单元 | v0.6 | 前者被控制器拒绝，后者接受（决定 H-7） |
| 列定义的 JSONPath 子集（§10.3） | `jsonPath` 用通配 `*`、递归下降 `..`、切片；`.status.conditions[?(@.type=="Ready")].status` | 单元 | v0.6 | 前三种在 `matrctl ext build` 与同步时被拒；最后一种在浏览器与 agent 两侧对同一组测试向量求值相同（决定 H-7） |

**容量**

| 性质 | 用例 | 层级 | 阶段 | 通过标准 |
|---|---|---|---|---|
| §5.2 与 §10.1 的容量预算 | 按上限造满 Catalog、Extension、ExtensionVersion 与各类声明式资源；500 个集群上各装 20 个扩展的 Installation 状态更新频率 | 压测 | 1.0（出口，随 11.4 阶段三第 1 条） | 同步与列表在时限内完成，hub etcd 的增量在第 9 节的预算内；具体数值待压测后写定 |

外部安全评审（总体设计 11.3 阶段三）建议把 §3.2、§5.12、§7、§8.1、§8.6、§8.7 列为重点范围。

---

## 17. 待验证项与判定标准

总体设计 11.1 的限时验证，第 1–7、10、11 项已于 2026-11-15 在开工前由原型做完，第 8、9 项按计划后做。与本文有关的是第 4、5、7、10、11 项，每项一份报告，在 `docs/validations/`，链接见下面的汇总表。执行者不是下面各小节标题里写的工作线；“开始前由 X 线确认”的追加标准、阈值与读法都没有经该线确认，判定按 11.1 与本文写定的文字做，随本文评审确认；2026-12-06 按负责人授权，由编排者代 A、B、D、E、F 线确认这些现行标准、阈值与读法，不改标准本身，判定按写定的文字做，各项结论不变（决定 H-10）。2026-11-16 写入 2026-11-15 的决定，见“决定（2026-11-15）”。2026-12-02 写入补测结论与 2026-11-18 的决定，见“补测结果与决定（2026-11-18）”。2026-12-06 写入决定 T-3，见“决定（2026-12-06）”；同日定稿，定稿轮的评审决定注在本节各条（[评审记录](../validations/review-2026-12-06.md)）。待补测的两项（决定 D-3、E-5）与 §7.8 的原型余项不挡定稿：结论出来前按本文的工作假设实现，结论按下面的回填规则写回（决定 H-8）。D-3 要的目标机房控制面硬件基线与 E-5 要的原生 Windows 环境由负责人提供，期限照决定 G-3，不晚于第 10 周（决定 H-9）。

回填按以下规则（2026-11-15）：

- 按事先定下的标准给出了结论的，相关章节标“已验证 N”，插入一段“验证 N 的结论”，工作假设句改写为结论；原候选与判定标准保留，未采用的候选注“验证 N 未采用”。
- 验证做了、但这一处没有定论的（报告判无法判定，或写明交某工作线决定），标“验证 N 后待定”，插入一段“验证 N 的结果”，工作假设不变，列进下面的“验证后待定的事”。
- 报告“对设计的影响”一节里超出判定标准的建议不写进正文，列进下面的“验证后待评审的建议”。
- 报告有实测或读源码证据、表明本文写的上游事实不对的，直接改正，句末注“验证 N 实测”。

下面各项原有的小节保留，表中加“验证后”一列。“总体设计的标准”是 11.1 已经写定的；“本文追加”是这份 RFC 提出、要在验证开始前由负责的工作线确认的。不属于 11.1 的候选放在本节末尾。

### 决定（2026-11-15）

2026-11-15，负责人按[决定单](../validations/decision-sheet-2026-11-15.md)决定了单上的 31 条，全部取推荐项（[决定记录](../validations/decisions-2026-11-15.md)）；涉及本文的有 7 条，2026-11-16 写入。期限按决定 G-3。

| 决定 | 取什么 | 本文改写的章节 | 状态 |
|---|---|---|---|
| G-3 | 按字面起算：本单定下的事 2026-11-29 前写进 RFC；要补测的以 2026-11-29 为目标，赶不上的照报告或 RFC 已写的时点，没写的不晚于第 10 周；D-3、E-4、E-5 的第 10 周按此不算总体设计 11.5 的例外（决定单“跨组问题”第 2 条）（把握中） | 本节“验证后待定的事”逐条标注；各补测的期限 | 已定 |
| D-1 | 维持 (b)：负责人代签威胁建模，(a1)、(a2) 都不取，成员集群回退档为 (b)（把握高） | §8.7（“回退档的集群”一段改写，注删去）；§19 第 3 条；本节验证 5 | 已定 |
| D-3 | 按目标硬件搭参考环境：§8.7 判定标准第 2 条补参考环境、用户数与 RoleBinding 数，阈值不动，在参考环境上重测（把握中） | §8.7；摘要第 6 条；§2 Q19；本节待定第 1 条、待评审第 1 条、验证 5 | 待补测：2026-11-29 的目标没有赶上（负责人还没有给目标机房控制面的硬件基线），按决定 G-3 不晚于第 10 周；标准见 §8.7 判定标准第 2 条 |
| D-4 | 维持工作假设：扩展数上限取临时值 20，阶段二实现扩展框架后端时施加，待参考环境重测（把握高） | §8.7；摘要第 6 条；§2 Q19；§19 第 3 条；本节待定第 1 条、验证 5 | 已定（取值是临时值，数值随决定 D-3 的重测定） |
| E-3 | 不改，取 B 定案：§11.3 的路径与判定标准不改，候选 A 不保留（把握中） | 摘要第 9 条；§2 Q28；§11.3；§18 第 7 条；§19 第 22 条与第二张表第 18 条；本节待定第 3 条、待评审第 24 条、验证 11 | 已定 |
| E-4 | 定稿前补做：在本节验证 11 加追加验证点与判定标准，补测 B 的 `matr.tools.call`（把握中） | §11.3；摘要第 9 条；§2 Q28；本节验证 11 末（2026-11-16 写定）、待评审第 22、23 条 | 已定，见“补测结果与决定（2026-11-18）” |
| E-5 | 现在补测：在原生 Windows 上补测类型检查，门槛不变，不改由 CI 矩阵兜底（把握高） | §9.3；§2 Q24；本节验证 7 末（2026-11-16 写定）、待定第 2 条 | 待补测：2026-11-29 的目标没有赶上（还没有原生 Windows 环境），按决定 G-3 不晚于第 10 周；标准见本节验证 7 末 |

E-4 的补测按决定 E-1 取接法 B（见验证 11 末）；决定 E-1 本身没有改写本文的章节。

### 补测结果与决定（2026-11-18）

2026-11-16 至 11-18 按补测前写定的标准做了补测，报告三份：[S1](../validations/s1-host-provider-supplement.md)（A-3、A-1、A-4）、[S2](../validations/s2-authserver-supplement.md)（C-5、C-4、C-2、C-1）、[S3](../validations/s3-mcp-tools-call.md)（E-4）。2026-11-18 负责人对补测留给人定的事作了 10 条决定（S-1 至 S-10，全取推荐项，[决定记录](../validations/decisions-2026-11-18.md)）。涉及本文的补测有 3 项：E-4 已做（补测 S3，决定 S-2），E-5、D-3 没有做；决定 S-6 只照记，不改本文的做法。写入日是 2026-12-02，晚于决定 G-3 定的 2026-11-29；没有做的两项按决定 G-3 不晚于第 10 周。

| 决定 | 补测结果（落在映射哪一行，报告位置） | 补测后的决定 | 本文改写的章节 | 状态 |
|---|---|---|---|---|
| E-4 | 落预注册第 3 节映射的第 3 行：五条都满足，B 有实测依据，E-3“不改，取 B 定案”维持。正式运行 formal1 与补做 fix1 五条都满足；复核重跑 review1 第 ③ 条因驱动没有应答一次对话框而无法判定，单看落第 2 行；三次里到达服务端的次没有不符合的（补测 S3 第 5.7、6 节）。附加测点：Gemini CLI 0.68.0 在 `matr.tools.call` 的 `arguments` 为 `true` 时丢掉整个服务器条目的工具（补测 S3 第 5.6 节） | S-2：接受用补做 fix1 替代 review1 的“无法判定”，落第 3 行，§11.3 按 B 定稿；合并规则是执行者看到 review1 的结果之后类推写出、在补做前提交的（`4fce590`）；追认“没有到达服务端的调用算无效、不计次”这一冻结前的读法；另请人离线复核 fix1 与两版驱动，不用驱动第二版重跑（看到结果之后定的读法，决定 S-2） | 摘要第 9 条；§2 Q28；§4.7 停用表 ToolSet 一行；§11.1（布尔子 schema 的校验）；§11.3（标题、决定 E-4 一句、“补测结果”与“决定 S-2”两段、B 一行、表后的三条，及表后“一枚令牌至多带 20 个工具集”与“`tools/list` 的结果”两条的限定）；§16 ToolSet 一行、签名者撤销一行；§18 第 7 条；§19 第 22 条；本节“决定（2026-11-15）”的状态、验证结论汇总、待定第 3 条、待定表后的说明、待评审第 22、23 条、验证 11 | 已定；“只读令牌下搜索结果里有写工具”一项待定，不按实测写定（§11.3）；2026-12-06 已定（决定 T-3）：只读令牌的搜索结果不含写工具，见 §11.3、“决定（2026-12-06）” |
| E-4（自检的运行时间） | 自检 selfcheck1 与 C 组的计数运行重叠过约 11 分钟；E-4 的五条判定没有时延或吞吐门槛（补测 S3 第 9 节） | S-6：照记，不重跑 | 无（不改本文的做法） | 已定 |
| E-5 | 没有做：还没有原生 Windows 环境 | — | §9.3（标题、决定 E-5 一段的期限句）；§2 Q24；本节“决定（2026-11-15）”的状态、验证结论汇总、待定第 2 条、验证 7 | 待补测：缺原生 Windows 环境，2026-11-29 的目标没有赶上，不晚于第 10 周；门槛不变 |
| D-3（连带 D-4 的数值） | 没有做：负责人还没有给目标机房控制面的硬件基线 | — | §8.7（标题、决定 D-3 一句的期限）；摘要第 6 条；§2 Q19；§19 第 3 条；本节“决定（2026-11-15）”的状态、验证结论汇总、待定第 1 条、验证 5 | 待补测：缺硬件基线，2026-11-29 的目标没有赶上，不晚于第 10 周；扩展数上限 20 仍是临时值 |

补测 S3 第 7 节另列了本文之外要改的地方（RFC 0001 §12.4、§15、§6.4，与 RFC 0001 §12.2 对齐的那一项待定（2026-12-06 已定：隐去，决定 T-3），总体设计 11.1 第 9、11 项与 13.1），各在该文档里写。

### 决定（2026-12-06）

2026-12-06，负责人授权编排者按推荐定稿，编号前缀 T-，共 7 条（T-1 至 T-7，[决定记录](../validations/decisions-2026-12-06.md)）；T-1–T-5 每项由一人起草、一人对抗式复核，T-6、T-7 由编排者直接处理。涉及本文的有 1 条，当天写入。

| 决定 | 取什么 | 本文改写的章节 | 状态 |
|---|---|---|---|
| T-3 | 隐去：只读令牌（含平台服务账号的令牌）在 `matr.tools.search` 里搜不到写工具；在工具集、权限点、权限范围与凭据类别这几项上，搜索与 `matr.tools.call` 执行前的检查同一套规则，写开关、MCP 路径上限、RBAC 与协议内确认仍只在调用时判断；过滤不替代 `matr.tools.call` 的逐次检查；§16 两行 B 下的期望随之写定（把握高） | 摘要第 9 条；§4.7 停用表 ToolSet 一行；§11.3（标题、表里 B 一行、表后第一条与“只读令牌下搜索结果里的写工具”一条）；§16 ToolSet 一行、签名者撤销一行；本节导言、“补测结果与决定（2026-11-18）”E-4 一行的状态、待定表后的说明、验证 11 的补测结果；附录 A 导言与第 16 条 | 已定。隐去之后的搜索结果没有实测，用例在 RFC 0001 §15 |

### 验证结论汇总（2026-11-15）

| 验证 | 结论 | 把握 | 本文按结论改写的章节 | 报告 |
|---|---|---|---|---|
| 验证 4：内嵌授权服务器用哪个库 | 选 `authelia.com/provider/oauth2` v0.4.3；助手委托令牌与直连令牌都由网关自己实现，两者同一套代码 | 高（两库之间的取舍） | 无。报告写明 §8.3 不改：委托令牌由网关实现时，“5 分钟的助手委托令牌”与扩展身份凭据的声明表保持原样；只在 A 线改为由库承载委托令牌时才改（报告不建议，见验证后待评审的建议第 25 条） | [04-authserver-lib.md](../validations/04-authserver-lib.md) 第 6、7 节 |
| 验证 5：分通道 impersonation | 主路径成立；§8.7 取候选 A（判定标准第 1 条满足）；第 2 条的 P99 一项无法判定；成员集群回退档按签署规则取 (b) | 主路径、钉值写法高；P99 一项无法判定 | 摘要第 6 条；§2 Q19、Q20；§5.4、§5.5 第 5 步、§5.8 第 4 步、§8.7、§11.2、§15、§16、附录 B.9。扩展数上限待定（§8.7“回退档的集群”一段另见 §8.7 的注）。决定 D-3、D-4：扩展数上限取临时值 20，待补测（2026-11-29 的目标没有赶上，缺硬件基线，不晚于第 10 周）；决定 D-1：“回退档的集群”一段已改写，注已删去 | [05-impersonation.md](../validations/05-impersonation.md) 第 5 节第 4、9 条，第 6 节 |
| 验证 7：前端插件契约 | 样式取第一条路；宿主保留 TanStack Router；资源基路径可在运行时注入，禁用 `getPublicPath`；RJSF v6 保留、校验器换成解释执行的；Perses 可嵌入；清单只对声明为共享的模块可读，清单加复核前的产物特征会漏掉只漏声明一项的插件，报告的结论是清单法、构建记录法、产物特征法三法并用，具体核对法待评审（2026-12-06 已定，决定 H-6：三法并用，§9.2）；类型分发缺 Windows，未完成 | 样式取舍、路由、基路径、CSP 高；类型分发中；共享副本的核对中（三法并用的把握）；Perses 中 | 摘要第 7 条；§2 Q23、Q25；§9.2、§9.5、§9.6、§9.7、§10.2、§10.4；附录 A“没有核对”段。§9.3 待定（决定 E-5，待补测：2026-11-29 的目标没有赶上，缺原生 Windows 环境，不晚于第 10 周） | [07-plugin-contract.md](../validations/07-plugin-contract.md) 第 5、6 节 |
| 验证 10：扩展包与签名在仓库间的往返 | 方向成立；签名两种都读；`matrctl ext mirror` 为受支持路径；zot 自带同步可作可选路径，Harbor 只支持 `matrctl ext mirror`；所测五种仓库都进受支持清单；控制器自己核对 EKU 含 codeSigning | 高（限所测版本，仓库都是明文 HTTP） | 摘要第 2 条；§2 Q1、Q4；§3.1、§4.1、§4.2、§4.6、§14.1；附录 A 第 10 条与“没有核对”段 | [10-oci-signing.md](../validations/10-oci-signing.md) 第 5、6 节 |
| 验证 11：主流 MCP 客户端的支持情况 | Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0 进受支持清单；工具集的选用按 §11.3 的判定标准取 B。补测 S3：B 的 `matr.tools.call` 五条都满足，落映射第 3 行（决定 S-2） | 中（取 B 依据的事实高；B 本身没有测；改路径保留 A 的前提低）。补测 S3 之后 B 已测：服务端一侧（③–⑤）较高；客户端一侧限于所测的三个版本，且驱动对 Codex 不可靠 | 摘要第 9 条；§2 Q28；§11.3；§18 第 7 条、§19 第 22 条与第二张表第 18 条末尾的注；附录 A“没有核对”段。改路径保留 A 与否待定（决定 E-3 已定：不改路径；B 的 `matr.tools.call` 按决定 E-4 补测）。补测 S3 与决定 S-2：§11.3 按 B 定稿，§11.1 补布尔子 schema 的校验，见“补测结果与决定（2026-11-18）” | [11-mcp-clients.md](../validations/11-mcp-clients.md) 第 5.5、5.8、6 节；补测 [s3-mcp-tools-call.md](../validations/s3-mcp-tools-call.md) 第 5.7、6、7 节 |

### 验证后待定的事

| # | 事项 | 来自 | 由谁定 | 涉及章节 |
|---|---|---|---|---|
| 1 | 申明回调范围的扩展数要不要设上限（初值 20）。§8.7 判定标准第 2 条里令牌维护两项满足；回调请求的 P99 增量在验证服务器上超过 5 毫秒、在 Mac 的 envtest 上不超过，标准没有参考环境，判为无法判定；报告把上限 20 改为临时值，待参考环境重测后再定。**做法已定**（决定 D-3），补测中：标准见 §8.7 判定标准第 2 条（已补参考环境与负载参数），以 2026-11-29 为目标，赶不上的不晚于第 10 周；重测之前按决定 D-4 取临时值 20，阶段二实现扩展框架后端时施加。**待补测**：重测没有做，负责人还没有给目标机房控制面的硬件基线；2026-11-29 的目标没有赶上，按决定 G-3 不晚于第 10 周；上限 20 仍是临时值 | 验证 5（报告第 5 节第 9 条、第 6 节） | A 线给标准补参考环境后重测；§8.7 的标准由 A、B 线确认（2026-12-06 按负责人授权由编排者代两线确认，决定 H-10） | §8.7、摘要第 6 条、§2 Q19 |
| 2 | 类型分发在 Windows 上是否通过。macOS、Linux 通过（含反例），Windows 没有环境，验证 7 追加验证点 1 未完成；改由 CI 矩阵兜底等于放宽事先定下的门槛。**做法已定**（决定 E-5），补测中：在原生 Windows 上补测，不改由 CI 矩阵兜底；标准与处置见本节验证 7 末“补测的判定标准”，以 2026-11-29 为目标，赶不上的不晚于第 10 周。**待补测**：补测没有做，还没有原生 Windows 环境；2026-11-29 的目标没有赶上，按决定 G-3 不晚于第 10 周；门槛不变。补记（决定 H-12）：补测在 CI 的 Windows 托管机器上做（本节验证 7 末的环境一项已允许，WSL 不算），结果照预注册判一次，不是改由 CI 矩阵兜底；推送、触发与取回日志由负责人做 | 验证 7（报告第 5.6、7 节） | D 线：在 Windows 上补测，或明确确认改由 CI 矩阵兜底并记录 | §9.3、§2 Q24 |
| 3 | 要不要改走“用户在客户端里重新授权、授权服务器在同意页签发未申请的工具集范围”这条本文没有的路径来保留候选 A。三个客户端都走得通，但前提（所选的库允许在同意时授予申请之外的范围，并在令牌响应里返回实际授予的范围；重新授权时按同意记录补回以前同意过的工具集；Codex CLI 与 Gemini CLI 收不到通知）只在原型里模拟过。**已定**（决定 E-3）：不改路径，候选 B 定案，候选 A 不保留；B 的 `matr.tools.call` 按决定 E-4 补测，见本节验证 11 末。**已定**（补测 S3 第 6 节；决定 S-2）：B 的 `matr.tools.call` 五条都满足，落映射第 3 行，E-3“不改，取 B 定案”维持，§11.3 按 B 定稿 | 验证 11（报告第 5.5、6 节） | E、A 线裁定 | §11.3、摘要第 9 条、§2 Q28 |

另有一项待定不在上表：只读令牌下 `matr.tools.search` 的结果要不要隐去写工具（补测 S3 第 6、7 节），与 RFC 0001 §12.2 对齐后再定，定下后作为 RFC 0001 §15 的用例。写在摘要第 9 条、§11.3（标题与表后“待定，不按实测写定”一条）、本节“补测结果与决定（2026-11-18）”的 E-4 一行与验证 11 的补测结果里。另外，§16 测试表 ToolSet 一行与“签名者撤销（§4.7）”一行里 B 下的期望也写作待定，同样没有写由谁、何时定。**已定**（决定 T-3（2026-12-06））：隐去，只读令牌的搜索结果不含写工具；在工具集、权限点、权限范围与凭据类别这几项上，判断与 `matr.tools.call` 执行前的检查同一套规则，`matr.tools.call` 照旧逐次检查（§11.3）；用例写进 RFC 0001 §15；§16 两行 B 下的期望已写定；§11.3 表后那一条现标为“只读令牌下搜索结果里的写工具：隐去”。

### 验证后待评审的建议

下列建议出自各报告“对设计的影响”一节（各报告的第 7 节），超出事先定下的判定标准，原没有写进正文，随本文评审处理。2026-12-06 逐条注明了决定，采纳的已写入各条“涉及章节”所列之处（决定 H-6）。

| # | 来自 | 建议 | 涉及章节 |
|---|---|---|---|
| 1 | 验证 5（报告第 7 节，RFC 0003 §8.7 一行） | §8.7 补三点：① 回调变慢的机制是上游缓存按发起者身份分开、被 40 个回调身份切碎，代价是单次检查耗时乘以检查次数，所以与组是否限名、与环境都强相关；② 负载的用户数要写进标准（验证 5 自定 500），它决定基线的缓存命中率；③ 与 RFC 0001 §16 一样补参考环境。**已定**（决定 D-3）：按决定 D-3 采纳，§8.7 判定标准第 2 条补了参考环境、用户数 500 与 RoleBinding 数（2026-12-06 写定为 20,000，取 RFC 0001 §10.3 的每集群绑定预算，决定 H-7；硬件规格与负载上限等负责人给出硬件基线后写定，见 §8.7） | §8.7 |
| 2 | 验证 5（报告第 7 节，RFC 0003“§8.7 回调范围的编译”一行） | 每扩展身份的上限里也要有发现类 `nonResourceURLs`，否则扩展后端用 client-go 做发现会失败。报告标为推断：原型里扩展 demo 的上限没有这一条，没有单独测，机制与 mcp 去掉这条规则后的失败相同。**已定**（决定 H-6）：采纳，与第 3 条一并写入 §8.7 与附录 B.9 | §8.7、附录 B.9 |
| 3 | 验证 5（报告第 7 节，RFC 0001“§9.2 模拟时可做什么”一行，点名每扩展的回调身份） | 发现类非资源请求要 `nonResourceURLs`（`/api`、`/api/*`、`/apis`、`/apis/*`、`/openapi`、`/openapi/*`、`/version`）上的 `impersonate-on:user-info:get`，四类上限（console、mcp、Hub 类型集群的成员角色、每扩展的回调身份）都要编译进去；上限收窄时（mcp、Hub 类型集群、回调身份）另授予 `selfsubjectreviews`、`selfsubjectaccessreviews`、`selfsubjectrulesreviews` 的 `impersonate-on:user-info:create`，否则 `kubectl auth whoami`/`can-i` 不可用。**已定**（决定 H-6）：采纳，写入 §8.7 与附录 B.9；另外三类上限按 RFC 0001 §16 待评审第 12 条与 RFC 0002 §17 待评审第 16、17 条处理 | §8.7、附录 B.9 |
| 4 | 验证 7（报告第 7 节，RFC 0003 §9.2 一条） | 控制器的核对改为三法并用：清单法（清单的 `shared` 项 `version` 为空、`assets` 为空）；构建记录法（`plugin.json` 的 `build.bundledPackages` 里没有五个模块所在的包，没有记录即拒绝）；产物法（JS 产物里没有 sdk、ui 的副本标记与 react 系的顶层特征）。**已定**（决定 H-6）：采纳，写入 §9.2 | §9.2 |
| 5 | 验证 7（同上） | 对 SDK 发布的要求：`@matrspace/sdk` 与 `@matrspace/ui` 的入口带副本标记，入口列入 `sideEffects`。**已定**（决定 H-6）：采纳，写入 §9.3；脚手架里 sdk、ui 的 `sideEffects` 随实现改（D 线，跟进项） | §9.2、§9.3 |
| 6 | 验证 7（同上） | 补实测：宿主在登记插件前已加载五个共享模块时，插件的回退副本无论版本相同还是更高，`loaded-first` 与 `version-first` 下都用宿主的实例（原因依据源码，宿主尚未加载的情形未测），所以原文“插件就可能用自己带的版本顶替宿主的”改为“本原型的启动顺序下没有发生，但副本仍随产物分发、仍登记进共享作用域，控制器仍拒绝”；补反例：插件完全不声明共享时会用自己的 React 并在 hook 处崩溃，只漏声明 sdk 时插件读不到宿主的上下文而报错。**已定**（决定 H-6）：采纳，属于上游事实的改正，按本节回填规则改正 §9.2 的原句并补两个反例（验证 7 实测） | §9.2 |
| 7 | 验证 7（同上） | 安装时另核对：清单 `metaData.publicPath` 为 `auto` 且没有 `getPublicPath`；第一条路插件的样式产物按 §9.7 的规则核对。**已定**（决定 H-6）：采纳，写入 §9.2 | §9.2 |
| 8 | 验证 7（报告第 7 节，RFC 0003 §9.3 一条） | 补“`@matrspace/plugin-build` 随包提供 CSS Modules 与静态资源的模块声明（`client.d.ts`）”；表里 plugin-build 的“产物核对”补“构建记录（打进产物的包）与样式规则的核对”。**已定**（决定 H-6）：采纳，写入 §9.3 的表 | §9.3 |
| 9 | 验证 7（报告第 7 节，RFC 0003 §9.5 一条） | §9.4 的 `plugin.json` 可加 `build` 字段（构建信息，含 `bundledPackages`），控制器用它核对共享副本。**已定**（决定 H-6）：采纳，写入 §9.4 | §9.4 |
| 10 | 验证 7（报告第 7 节，RFC 0003 §9.6 一条） | 补实现要点：插件的 `route` 声明 `/x/*` 在宿主挂成一条 `/x/$`（它也匹配 `/x`），插件内的子路由由 SDK 的 `PluginRoutes` 匹配。“工作假设”一条里“（总体设计第 14 节第 4 项仍列为未调研）”随总体设计第 14 节第 4 项的改动一并更新（报告对总体设计的建议：第 14 节第 4 项改为 TanStack Router、Monaco、xterm.js 已由 11.1 第 7 项判定，TanStack Query 与 TanStack Table 仍未调研）。**已定**（决定 H-6）：采纳，实现要点写入 §9.6；“未经调研”的说法已改写（§9.6、附录 A），总体设计第 14 节第 4 项随之改写 | §9.6；附录 A“没有核对”段的同一说法随之 |
| 11 | 验证 7（报告第 7 节，RFC 0003 §9.7 一条） | 补“构建预设的 CSS Modules 类名必须含插件名（默认命名会在插件间相撞）”；“第一条路”一列“插件能写什么样式”补上报告第 5.3 节的核对规则（选择器、at 规则白名单、自定义属性、`var()`），写明这些规则在构建预设与控制器里各执行一次。**已定**（决定 H-6）：采纳，写入 §9.7 | §9.7 |
| 12 | 验证 7（报告第 7 节，RFC 0003 §10.2 一条） | 表单关闭浏览器原生校验（`noHtml5Validate`），校验仍以 server-side dry-run 为准。**已定**（决定 H-6）：采纳，写入 §10.2 | §10.2 |
| 13 | 验证 7（报告第 7 节，RFC 0003 §10.4 一条） | 写明 Perses 嵌入的另几条：随 React 主版本升级要回归；zod 宜开 `jitless`；Perses 主分块约 1 MB（gzip），只在看板页按需加载；它对 `@tanstack/react-table` 的类型扩充会进入宿主的类型检查。**已定**（决定 H-6）：采纳，写入 §10.4 | §10.4 |
| 14 | 验证 7（报告第 7 节，RFC 0003 附录 A 一条） | 附录 A 补四条上游事实：Module Federation 2.9.3 的 `mf-manifest.json` 对 `import: false` 的共享项写空的 `version` 与 `assets`、不声明的模块不出现；`@module-federation/sdk` 2.9.3 用 `new Function` 求值 `getPublicPath`；`@module-federation/runtime-core` 2.9.3 的单例版本选择不替换已加载的版本（`version-first` 也如此，按源码）；monaco-editor 0.56 改了 exports 与 `editor.createWebWorker` 的参数，monaco-yaml 5.5.1 未跟进。**已定**（决定 H-6）：采纳，写入附录 A 第 31–34 条 | 附录 A |
| 15 | 验证 10（报告第 7 节，RFC 0003 §4.1 一行） | 写明 cosign v3 `sign` 产生的是 DSSE 包着的 in-toto 声明（谓词 `https://sigstore.dev/cosign/sign/v1`），`matrctl ext publish` 产生同样的形状；发布时只带叶证书，不用 `--certificate-chain`。**已定**（决定 H-6）：采纳，写入 §4.1 | §4.1 |
| 16 | 验证 10（报告第 7 节，RFC 0003 §4.2 一行） | `identities[]`：SAN 必须是电子邮件或 URI 型，只有 DNS 型 SAN 的证书 sigstore-go 直接拒绝；主题匹配只能由控制器做；sigstore-go 的 `CertificateIdentity` 要求 issuer 条件，私有 CA 下写匹配空串的正则，或干脆不用它、全部由控制器核对。`certificateAuthorities[]` 必须带中间证书；若要接受 bundle 里的证书链，须显式用 `bundle.AllowCertificateChain()`，这时 bundle 里的中间证书会参与建链，信任仍只锚在根上。**已定**（决定 H-6）：采纳，写入 §4.2；身份全部由控制器核对，不开启 bundle 证书链 | §4.2 |
| 17 | 验证 10（报告第 7 节，RFC 0003 §4.4 一行） | “校验什么”加一列：DSSE 声明的谓词类型必须是 `https://sigstore.dev/cosign/sign/v1`，同一把钥匙签的其他声明不算签名。**已定**（决定 H-6）：采纳，写入 §4.4；agent 一侧见 RFC 0002 §17 待评审第 21 条 | §4.4 |
| 18 | 验证 10（报告第 7 节，RFC 0003 §4.6 一行） | 表的“镜像”一行补：`matrctl ext mirror` 复制源里的标签时跳过回退标签，按目标能力重新生成。**已定**（决定 H-6）：采纳，写入 §4.6 | §4.6 |
| 19 | 验证 10（报告第 7 节，RFC 0003 §5.1 一行） | 仓库列表来源用标签列表接口发现版本时，只取合乎 §3.8 的版本号，滤掉 `sha256-<十六进制>` 等回退标签；不依赖分页（distribution 2.8.3 不理会 `n`）。**已定**（决定 H-6）：采纳，写入 §5.1 | §5.1 |
| 20 | 验证 10（报告第 7 节，RFC 0003 §14.1 一行） | 原型的做法可直接沿用：复制 index 图、探测目标 Referrers API、复制全部 referrer 及其 referrer。**已定**（决定 H-6）：采纳，写入 §14.1 | §14.1 |
| 21 | 验证 10（报告第 7 节，RFC 0003 附录 A 第 11、20 条一行） | 补：sigstore-go v1.4.0 要求 Go 1.27.0。**已定**（决定 H-6）：采纳，写入附录 A 第 35 条；与决定 C-3（Go 基线升到 1.27）一致 | 附录 A |
| 22 | 验证 11（报告第 7 节，RFC 0003 §11.1 一行） | 补两条校验：① `inputSchema`、`outputSchema`（含内核工具）不允许布尔子 schema，控制器拒绝；Go 代码里不要用 `any` 字段直接生成 schema（Gemini CLI 0.68.0 会因一个工具拒掉整个 `tools/list`）；② 工具名把 `.` 换成 `_` 之后仍须唯一：Claude Code 与 Codex 都这样换，只差 `.` 与 `_` 的两个名字会撞（推断，未测撞名本身）。**做法已定**（决定 E-4），补测中：第 ① 条随 §11.3 的 B 一行一并处理，补测第 ① 条要求输入、输出两侧都没有布尔子 schema，结果怎样写进 §11.1 见本节验证 11 末；第 ② 条决定没有涉及。**已定**（补测 S3 第 5.6、7 节；决定 E-4）：第 ① 条已写入 §11.1，输入、输出两侧都查；理由写为输入一侧的实测：Gemini CLI 0.68.0 在 `matr.tools.call` 的 `arguments` 为 `true` 时丢掉整个服务器条目的工具，输出一侧同样（验证 11 报告第 5.7 节）；官方 Go SDK 对 `any` 推断出 `true`、对 `map[string]any` 推断出 `additionalProperties: true`，工具注册时不能直接用推断的 schema。补测里实测被拒的只有 `arguments` 为 `true` 的写法（V1），`additionalProperties: true` 的写法（V2）三个客户端都接受（补测 S3 第 5.6 节）；校验是否连 V2 一并拒绝，补测报告与决定都没有写明，待定。第 ② 条补测没有涉及，仍待评审。**已定**（决定 H-6）：第 ② 条采纳，写入 §11.1；第 ① 条余下的 V2 一并拒绝，需要任意属性时写 `{}`（§11.1） | §11.1 |
| 23 | 验证 11（报告第 7 节，RFC 0003 §11.3 一行） | B 的 `matr.tools.call` 要另行验证（验证 11 没有测）。**做法已定**（决定 E-4），补测中：采纳，本文定稿前补做；判定标准见本节验证 11 末，以 2026-11-29 为目标，赶不上的不晚于第 10 周。**已定**（补测 S3 第 6、7 节；决定 S-2）：已补测，五条都满足，落映射第 3 行，§11.3 按 B 定稿；本条关闭 | §11.3 |
| 24 | 验证 11（报告第 7 节第二张表，仅当 E、A 线改路径保留 A；报告不作此建议） | §11.3 的两条路径改为一条：用户在客户端里重新授权，同意页列出“已启用、未授予”的工具集供勾选，授权服务器签发申请之外的范围；搜索结果与控制台提示用户去重新授权（Codex、Gemini CLI 收不到通知）。判定标准相应改写并重新验证（要用真实的同意界面与验证 4 选定的库）。**不适用**（决定 E-3）：不改路径，候选 A 不保留 | §11.3 |
| 25 | 验证 4（报告第 7 节，RFC 0001“§6.5 判定栏（备选，不建议）”一行与 RFC 0003 §8.3 一行，仅当 A 线改由库承载委托令牌；报告不建议） | RFC 0003 §8.3 里两处以 5 分钟为前提的文字（“换出来的是 5 分钟的助手委托令牌”，候选 (a) 的代价）要改，这时候选 (b) 的续期成为任何超过 60 秒的对话的必要条件；同一备选下 §8.3 的声明表给扩展身份凭据加 `scope`（用户对该助手同意过的 MCP 权限范围）。委托令牌由网关实现时 §8.3 不改。**不适用**（决定 H-6）：验证 4 定助手委托令牌由网关自己实现（总体设计 4.2），A 线不改由库承载，§8.3 不改 | §8.3 |

### 验证 7：前端插件契约（D 线）

| 取决于它的章节 | 候选 | 工作假设 | 验证后 |
|---|---|---|---|
| §9.7 样式 | 第一条路；第二条路 | 第一条路 | 取第一条路（验证 7） |
| §9.3 类型分发 | npm 包自带 `.d.ts` | 成立 | macOS、Linux 成立，Windows 没有测；暂不变，见待定第 2 条。决定 E-5：在 Windows 上补测，标准见本小节末“补测的判定标准”；待补测（2026-11-29 的目标没有赶上，缺原生 Windows 环境，见本小节末“补测的状态”） |
| §9.2 共享模块不带副本的核对 | 从 Module Federation 清单核对；从产物内容核对 | 从清单核对 | 清单只对声明为共享的模块可读，漏声明的不出现；按追加验证点 2 另查产物特征（验证 7）。清单加复核前的产物特征会漏掉只漏声明 sdk 或 react 的插件；报告的结论是清单法、构建记录法、产物特征法三法并用（把握中），具体核对法已定（决定 H-6）：三法并用，见 §9.2 与待评审第 4、5 条 |
| §9.6 宿主内部的路由库 | 保留 TanStack Router；更换 | 保留（这项选型本身未经调研） | 保留 TanStack Router，四项都通过（验证 7） |
| §9.5 运行时注入资源基路径 | 可行；不可行 | 可行 | 可行，禁用 `getPublicPath`（验证 7） |
| §10.4 Perses 组件嵌入控制台 | 可行；由可观测扩展的 ui 自己渲染 | 可行 | 可行，带构建互操作与 `style-src` 的条件；React 19 不在上游支持范围内（验证 7，把握中） |

- 总体设计的标准：4.8 的 CSP 不放宽，在 `script-src 'self'` 下不可用的表单库或编辑器即更换；两条样式路的取舍标准开始前由 D 线写明。
- 验证结果（总体设计的标准）：RJSF v6 加 `@rjsf/validator-ajv8` 在 `script-src 'self'` 下不可用（ajv 运行时编译被拦），换成解释执行的校验器后可用，所以 RJSF 保留、校验器更换（§10.2）；Monaco 0.57 加 monaco-yaml 5.5.1 可用，monaco-yaml 需要一处与 CSP 无关的适配；没有找到 D 线确认下面这份样式取舍标准的记录，验证按草案原样执行（报告第 2、5.1 节）。2026-12-06 按负责人授权由编排者代 D 线确认这份标准，不改标准本身，验证 7 的结论不变（决定 H-10）。
- 本文提出的样式取舍标准（供 D 线开始前确认）：
  - **截图对比的做法**：三类页面（资源列表、资源详情、多步创建表单）× 两种视口（1440×900、390×844）× 两种主题（亮、暗），共 12 张；逐张比较像素，差异像素占比不超过 0.1%（初值）算“没有差异”。
  1. 第一条路通过，要同时满足：用宿主组件、布局原语与 CSS Modules 写出三个参照插件（列表加详情页、多步创建表单、概览卡片网格），不写全局样式；加载这三个插件前后，宿主页面的 12 张截图都没有差异；每个插件的样式产物压缩后不超过 30 KiB（初值）。
  2. 第二条路通过，要同时满足：宿主加两个各自构建（Tailwind v4、不含全局重置、同一次版本）的插件，按两种加载顺序加载，宿主与两个插件的截图都没有差异（检查 `@property` 重复注册与 layer 顺序）；宿主升级 Tailwind 补丁版本后，旧插件不需要重建；插件产物能读出它用的 Tailwind 版本，控制器据此拒绝次版本不一致的插件。
  - **“表达力不通过”的定义**：D 线的设计师为三个参照插件各给一份设计稿；任一个插件不写全局样式、不改宿主组件的内部样式就做不出它的设计稿，即为不通过。
  3. 取舍：
     - 第一条路全部通过：取第一条。
     - 第一条在表达力上不通过、第二条通过：取第二条。
     - 第一条只因体积超过 30 KiB 不通过（表达力与截图都通过）：仍取第一条，上限按实测值重新评估，不因此切到第二条。
     - 两条都不通过：仍取第一条，扩充布局原语，并把第一条的 30 KiB 上限重新评估。
- 验证结果（样式取舍标准）：第一条路不写全局样式、12 张截图、30 KiB 三项都满足，表达力无法判定（没有 D 线设计稿）；第二条路“两种顺序截图无差异”不满足（40 张中 8 张超过 0.1%），补丁升级不需重建、能读出 Tailwind 版本两项满足。按第 3 条取第一条（报告第 5.3–5.5 节）。
- 本文追加的验证点（建议并入验证 7 的“做什么”）：
  1. 类型分发：参照插件只依赖 npm 包里的 `.d.ts` 完成类型检查，在 Linux、macOS、Windows 的开发环境都通过；不使用运行时拉取的类型。
  2. Module Federation 2.x 的清单里能否读出每个共享模块是否打包了自己的副本；读不出时改为在产物里检查已知模块的特征。
  3. 宿主内部路由库：按 §9.6 的四项判定标准（深链接、前进后退、懒加载、停用后移除），四项都通过保留 TanStack Router，否则更换。
  4. 资源基路径：插件产物不写死资源基路径，由宿主在运行时注入 `/plugins/<名>/<digest>/`，懒加载的分块与字体都从这个路径取到（§9.5）。
  5. Perses 的前端组件能否作为宿主内部依赖嵌入，在 `script-src 'self'`、不放开 `unsafe-eval` 下工作。
- 验证结果（本文追加的验证点，逐条）：
  - 第 1 点：做了。macOS、Linux 通过（含反例），Windows 没有环境，没有测；这一点没有完成（报告第 5.6 节，见待定第 2 条）。决定 E-5：在 Windows 上补测，标准见本小节末“补测的判定标准”。补测还没有做，见本小节末“补测的状态”。
  - 第 2 点：做了。只对声明为共享的模块能读出，漏声明的模块不出现在清单里，按本点另查产物特征。复核前的产物特征会被摇树去掉，清单加这些特征漏掉了只漏声明 sdk 或 react 的插件；报告改为清单法、构建记录法、产物特征法三法并用（把握中），修订后的产物特征对 sdk、ui 要靠它们入口里的副本标记，见待评审第 4、5 条（报告第 5.7 节）。
  - 第 3 点：做了。四项都通过，保留 TanStack Router（报告第 5.8 节）。
  - 第 4 点：做了。可行，3 个 JS、1 个 CSS、1 个 woff2 字体都从注入的路径取到，换一个 digest 目录仍工作（报告第 5.9 节）。
  - 第 5 点：做了。可行，有三个条件：构建（`@perses-dev/*` 需要宽松的 CommonJS 互操作）；CSP（emotion 需要 `style-src 'unsafe-inline'` 或 nonce；另有 1 条 zod 的违规报告，被它自己捕获，不影响功能）；依赖（上游声明只支持 React 18）（报告第 5.10 节）。
- **补测的判定标准**（2026-11-16 写定，补测前；[决定](../validations/decisions-2026-11-15.md) E-5“现在补测”，对应待定第 2 条）：本文追加的验证点第 1 点在 Windows 上补测。门槛不变：Linux、macOS、Windows 三个平台都通过，第 1 点才算通过；通过之前 §9.3 维持“验证 7 后待定”。细节在分支 `spike/07-plugin-contract` 的 `spikes/07-plugin-contract/supplement/prereg-E-5.md`，与本段一致。
  - 做法照第 1 点与[报告](../validations/07-plugin-contract.md)第 5.6 节：
    - 环境：原生 Windows（实体机、虚拟机或 CI 的 Windows runner 都可以；WSL 不算，`node -p process.platform` 须为 `win32`），Node 24.14.0、pnpm 11.17.0，能访问 npm 公共源或内部镜像。
    - 在 Mac 上用分支 `spike/07-plugin-contract` 的 `scripts/typecheck-dist.sh pack` 打出三个 tarball，记下 SHA-256；用同一批 tarball 在 macOS 上重跑一次 `run`。
    - 再拷到 Windows 上，在 Git Bash 里做 `run`：只装三个 tarball 与 `typecheck/package.json` 钉住版本的公共源包；`tsc` 在 `skipLibCheck` 开、关下各跑一次，反例 `typecheck/negative/` 另跑一次。
    - 脚本在 Git Bash 下运行不了（`tsc` 运行之前就出错）时，改写成做同样步骤的 Node 脚本，先在 macOS 上得出与报告相同的结果，再用于 Windows。
  - 满足：两次 `tsc` 都没有错误；反例的错误码恰好是 TS2322 与 TS2339；`--listFiles` 显示 sdk、ui 的类型来自 tarball 的 `dist/*.d.ts`，plugin-build 的来自 `src/client.d.ts`，没有 `@mf-types`。任一项不成立，即不满足。每种设置跑 1 次，与 macOS、Linux 相同。版本不对、平台不是 `win32`、tarball 的 SHA-256 不符，或 macOS 重跑与报告不同，都是无法判定，排除原因后重跑。
  - 不通过时：门槛不变。先在同一台 Windows 上，用不含 `@matrspace/*` 的对照项目定位。
    - 对照项目通过，错误在 `@matrspace/*` 的文件或它们的解析（tarball 的内容与 `exports`、`.d.ts` 的路径与文件名大小写等）：按打包问题修复，重新打包，三个平台都重跑，按重跑结果判。
    - 对照项目也失败（TypeScript、Node、pnpm 或环境的问题），或错误在参照插件与反例的源码：记下原因，回到决定 E-5 由负责人再定。
    - 本补测内不改用 Module Federation 的 dts 插件，也不转为 CI 矩阵兜底。
  - 到期没有环境时：期限按 G-3，以 2026-11-29 为目标，不晚于第 10 周。到期仍没有原生 Windows 环境，或仍是无法判定，或修包后仍不通过，回到决定 E-5 由负责人再定，不自动转为 CI 矩阵兜底；§9.3、总体设计 4.8“SDK”与待定第 2 条维持原状。
  - 通过之后：F 线把 Windows 加进 CI 矩阵作回归，不作替代。
- **补测的状态**（2026-12-02）：没有做，还没有原生 Windows 环境。2026-11-29 的目标没有赶上，按决定 G-3 不晚于第 10 周。门槛不变，不转为 CI 矩阵兜底；补测通过之前 §9.3 仍是待定，工作假设不变。上面写定的判定标准与处置不改。

### 验证 10：扩展包与签名在仓库间的往返（F、A 线）

| 取决于它的章节 | 候选 | 工作假设 | 验证后 |
|---|---|---|---|
| §4.6 签名存放 | Referrers API；回退标签 | 能用 API 就用，否则回退标签，两种都读 | 取工作假设（验证 10）：zot、Harbor 走 API，distribution 走回退标签，同一套发现代码 |
| §4.6 镜像做法 | `matrctl ext mirror` 显式复制；仓库自带同步 | `matrctl` 为受支持路径 | `matrctl ext mirror` 全部格子通过，为受支持路径；zot 自带同步通过第 2 条，可作可选路径；Harbor 自带复制不通过第 2 条，Harbor 只支持 `matrctl ext mirror`（验证 10） |
| §3.1 Helm 直接拉取 chart 子项 | 可行；不可行 | 不在关键路径上，结果只影响文档 | 按 digest 可行；按标签拉到哪个 chart 不确定，不能用；只影响文档（验证 10） |
| §4.2、§4.5 离线验签 | hub 上两种信任根都用 `WithCurrentTime()`；agent 上公钥型用 `WithNoObserverTimestamps()` | 都可行 | 都可行，签名齐全的位置 24/24 符合预期（验证 10） |
| §4.2 代码签名用途 | sigstore-go 检查签名证书的代码签名用途；不检查 | 未知，由本项实测 | 不检查没有 EKU 与 anyExtendedKeyUsage 的证书，控制器自己核对（验证 10） |
| §4.6 受支持的目标仓库 | zot、Harbor、distribution | 按结果列 | zot v2.1.21 及以上、Harbor 2.15 及以上、distribution（回退标签）（验证 10） |

- 总体设计的标准：镜像到第二个仓库后，顶层 digest 不变，子制品与签名齐全，断网验签通过。
- 验证结果（总体设计的标准）：三条都满足。16 组对照的顶层 digest 全部相同；`matrctl ext mirror` 与 zot 自带同步的格子子项与签名齐全，Harbor 自带复制三种配置里两种缺签名；签名齐全的位置断网验签都符合预期（报告第 5.1、5.3、5.10 节）。
- 本文追加的矩阵：仓库 {zot v2.1.21 及以上、Harbor 2.15 及以上、只能走回退标签的 distribution} × 镜像方式 {`matrctl ext mirror` 的阶段一最小形态（§14.1）、zot 自带同步、Harbor 自带复制}。每格检查：
  1. 带 `artifactType` 的 index、五类子项、v3 bundle 能推送与读取；
  2. 镜像后 index 的 digest 不变，子项与 referrer 齐全（API 或回退标签任一可查到）；
  3. 断网后控制器的验签路径（本文的 OCI 客户端 + sigstore-go）通过，两种信任根各测一次；公钥过 `notAfter` 后按 `WithCurrentTime()` 验签失败；
  4. Helm 4 能按 digest 拉取 hub chart 子项；
  5. 目录索引制品、撤销制品与标签列表接口可用；
  6. zot 内置的签名校验能否识别这类包，能否按证书身份校验（调研 12 第 23 条只看到按公钥的路径）。
- 另测一点，不进矩阵：用不带代码签名用途的证书签一个包，sigstore-go 是否拒绝；不拒绝时，控制器在验签后自己核对证书的扩展密钥用途（§4.2）。
- 验证结果（本文追加的矩阵与另测一点，逐条）：
  - 第 1 条：做了，所测五种仓库都满足；五种仓库都原样接受带 `artifactType` 的 index（报告第 5.1、5.2 节）。
  - 第 2 条：做了，`matrctl ext mirror` 与 zot 自带同步满足；Harbor 自带复制的拉取模式与推送到 distribution 两种不满足（报告第 5.1、5.9 节）。
  - 第 3 条：做了，签名齐全的位置 24/24 符合预期，含公钥 `notAfter` 已过时按 `WithCurrentTime()` 失败（报告第 5.3 节）。
  - 第 4 条：做了，所测位置按 digest 都能拉取；按标签拉取结果不确定（报告第 5.4 节）。
  - 第 5 条：做了，满足；distribution 2.8.3 的标签列表不分页，只有回退标签的仓库里标签列表含回退标签（报告第 5.5 节）。
  - 第 6 条：做了，只记录。zot v2.1.21、v2.1.23 识别 v3 bundle，只按上传的公钥校验，不能按证书身份校验，上传公钥不触发重判（报告第 5.8 节）。
  - 另测一点：做了。sigstore-go 拒绝只有 serverAuth 的证书，不拒绝没有 EKU 与 anyExtendedKeyUsage 的证书，走“控制器自己核对”一支（报告第 5.7 节）。
- 判定：第 1–3、5 条全部通过的仓库进受支持清单；某种仓库自带同步不通过第 2 条，就在文档里写明“只支持 `matrctl ext mirror`”；第 4 条不影响受支持清单；`matrctl ext mirror` 的最小形态在阶段一交付（§14.1），它自己不通过任何一格，即为缺陷，在阶段一内修复。
- 验证结果（判定）：zot v2.1.21、v2.1.23，Harbor 2.15.5，distribution 3.1.2、2.8.3 进受支持清单；Harbor 只支持 `matrctl ext mirror`；`matrctl ext mirror` 最小形态没有不通过的格子（报告第 5.10、6 节）。
- 结论为另一选项时的影响：包格式的方向不变（总体设计 11.1 第 10 项）。若有仓库不接受 index 上的 `artifactType`，改为只靠 index 注解与子项的 `artifactType` 识别扩展包，§3.1 相应改写。所测五种仓库都原样接受，§3.1 不需改写（验证 10）。

### 验证 5：分通道 impersonation（A、B 线）

| 取决于它的章节 | 候选 | 工作假设 | 验证后 |
|---|---|---|---|
| §8.7 回调的执行身份，及引用它的 §5.4、§5.5 第 5 步、§5.8 第 4 步、§11.2、§16 | A：每个扩展一对 impersonator；B：共用两个 | A | 取 A（验证 5，第 1 条满足即取 A）；§8.7 末段的规则不变，第 2 条没有判定，扩展数上限 20 是否施加待定（报告标为临时值），见待定第 1 条；“回退档的集群”一段见 §8.7 的注。决定 D-3、D-4：第 2 条补参考环境后重测，重测之前上限 20 为临时值（重测待补测：2026-11-29 的目标没有赶上，缺硬件基线，不晚于第 10 周）；决定 D-1：回退档维持 (b)，“回退档的集群”一段已改写，注已删去 |

- 本文追加的判定标准见 §8.7：`extension` 附加信息能否用 `resourceNames` 钉成单一值；按写明的基线、负载与测量点测规模。所需的实测点与 RFC 0001 §16 验证 5 的第 2、4 个追加验证点重合，一并做即可。
- 验证结果（本文追加的判定标准，逐条）：
  - 第 1 条（钉值）：做了，满足。写法是 `userextras/matrspace.com/extension` 加 `resourceNames`，越界的写法都返回 403（报告第 5 节第 4 条）。
  - 第 2 条（规模）：做了。令牌维护两项满足（验证服务器）；回调请求的 P99 增量一项无法判定，验证服务器与 Mac 的 envtest 结论相反；负载里的“500 个用户”是验证 5 自定的参数（报告第 5 节第 9 条）。决定 D-3：§8.7 判定标准第 2 条补参考环境、用户数与 RoleBinding 数后在参考环境上重测；决定 D-4：重测之前上限 20 为临时值。重测还没有做：负责人还没有给目标机房控制面的硬件基线；2026-11-29 的目标没有赶上，按决定 G-3 不晚于第 10 周；上限 20 仍是临时值。
  - 所需实测点与 RFC 0001 §16 验证 5 的追加验证点一并做了（报告第 5 节第 4、8 条）。
- 结论为 B 时：§5.5 第 5 步与 §5.8 第 4 步只维护准入策略的参数，也不建让网关取令牌的 `matr:gateway-token:<名>`；§16 的回调上限用例按候选 B 的期望结果；§5.12 的名字表里去掉回调身份一行。验证 5 取 A，这一条不需要做。

### 验证 11：主流 MCP 客户端的支持情况（E、A 线）

| 取决于它的章节 | 候选 | 工作假设 | 验证后 |
|---|---|---|---|
| §11.3 工具集的选用 | A：映射为权限范围；B：目录搜索加按名调用 | A | 取 B（验证 11，按判定标准）；改路径保留 A 与否见待定第 3 条。决定 E-3：不改路径，B 定案；决定 E-4：B 的 `matr.tools.call` 补测，标准见本小节末“补测的判定标准”；补测 S3（第 6 节）与决定 S-2：五条都满足，落映射第 3 行，§11.3 按 B 定稿，见本小节末“补测结果” |

- 本文追加的验证点与判定标准见 §11.3：两条扩充路径各做 5 次；另测客户端会不会调用 `tools/list` 之外的工具名；同一服务端对不同令牌返回不同的工具列表时客户端是否正常。
- 验证结果（本文追加的验证点，逐条）：
  - 两条扩充路径：做了。按字面，路径 1 只在 Codex CLI 上 5/5（用户手工写 `--scopes`），路径 2 只在 Claude Code 上 5/5；Gemini CLI 两条都不满足，按判定标准取 B（报告第 5.5、5.8 节）。正式运行没有按字面各做 5 次，Claude Code、Gemini CLI 的路径 1 字面只在补测里各做了 2 次（报告第 8 节）。
  - 客户端会不会调用 `tools/list` 之外的工具名：做了。三个都不会，客户端直接拒绝，服务端各收到 0 次；服务端回 403 时只有 Claude Code 自动增量授权并重试（报告第 5.4 节）。
  - 同一服务端对不同令牌返回不同的工具列表：做了。令牌变了、`tools/list` 跟着变，三个客户端都正常使用新列表，Codex CLI 要开新会话（报告第 5.5 节）。
  - 受支持清单：Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0（报告第 5.8 节）。
- 结论为 B 时：RFC 0001 §6.4 撤回工具集的权限范围（§11.3、§19 第二张表第 18 条）。验证 11 取 B，RFC 0001 §6.4 已按此撤回这一项（候选描述保留）；E、A 线若改路径保留 A，见待定第 3 条。决定 E-3：不改路径，这一项维持撤回。
- **补测的判定标准**（2026-11-16 写定，补测前；[决定](../validations/decisions-2026-11-15.md) E-4“定稿前补做”，对应待评审第 23 条）：验证候选 B 的 `matr.tools.call`。细节（设置、次数分配、日志字段、检出力）在分支 `spike/11-mcp-clients` 的 `spikes/11-mcp-clients/supplement/prereg-E-4.md`，与本段一致；该分支只留本地，见决定记录“其他处理”。
  - 环境：Mac。
    - 客户端照验证 11：Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0。Codex 分两种设置：出厂设置，下称 Codex（出厂）；打开开发中开关 `mcp_2026_07_28`，下称 Codex（开关）。模型用验证 11 的替身，不需要账号登录。
    - 授权服务器用验证 11 的原型，不是验证 4 选定的库：按 `allowedScopes` 取交集签发，访问令牌 3600 秒，不实现 RFC 0001 §8.2 的宽限期。
    - MCP 端点按接法 B（验证 6 的 adapter，Stateless，两个副本轮转）。`tools/list` 为内核工具（上游 core 工具集）加 `matr.tools.search`、`matr.tools.call`。搜索返回工具的全名、说明、`access` 与 `inputSchema`；调用的参数是 `name` 与 `arguments`（先取 `{"type":"object"}`）。
    - 演示工具集按 §11.1、§11.2 的字段与两类执行体，工具集名每次随机；权限点按 §8.5 在 hub 上检查。
    - hub 与 member-1 两套 envtest（kube-apiserver v1.37.0），都开审计。member-1 用受限 impersonation，用户名按 RFC 0001 §9.2 的 (u2)：`users` 只列占位名 `matr:proxy`，真实用户在附加信息 `matrspace.com/user` 与 `Impersonate-Uid`，下游请求的 `Audit-ID` 取网关签发的断言的 `jti`。
    - 平台用户 alice 有演示工具集的权限点，bob 没有，两人的组相同。
    - 判定只用服务端日志、apiserver 审计日志与替身的记录。
  - 第 ① 条，列表：
    - 服务端发出的每份 `tools/list`（读写、只读两种令牌）先经脚本扫描，`inputSchema`、`outputSchema` 的任何一层都没有布尔子 schema；扫描不过，不跑客户端。
    - 之后 Claude Code、Codex（出厂）、Gemini CLI 的全部会话都没有拒掉列表。每个客户端、每种设置至少 5 个会话，含只读令牌的会话。
    - 某个客户端拒掉列表时，先换一份只含这两个工具与一个 core 读工具的列表定位。只在全表时被拒：原因在内核工具，只改它的 schema 写法，全表重跑，按重跑结果判；改不了即不满足。只含这几个也被拒：`arguments` 改为 JSON 字符串（`{"type":"string"}`），第 ①–⑤ 条全部重跑，三个客户端都接受即满足；两种形状都被拒，不满足。
  - 第 ② 条，搜索后调用读工具：
    - Claude Code、Codex（出厂）、Gemini CLI 各 5 次（决定的初值，开跑后不改）：member-1 上的 Kubernetes 模板读工具 3 次，hub 上的 1 次，APIRoute 读工具 1 次。
    - 替身脚本只给关键词与参数值，没有目标工具名；替身按写定的规则，从客户端交回的搜索结果里取名，取不到即该次失败。
    - 一次满足，要同时做到：搜索与调用都到达服务端，`name` 是目标工具；目标请求与目标工具的模板或路由一致；对象里埋的随机值到达替身；以调用者本人的身份执行。身份按三处核对：member-1 审计里这次调用的每个下游请求，被模拟的用户为 `matr:proxy`，`matrspace.com/user` 为调用者，UID 与组为调用者的，`auditID` 等于对应断言的 `jti`；hub 审计里，被模拟的用户名按补测开始时 RFC 0001 §9.2 对 hub 的写法（没有写明时为调用者的用户名），UID 与组为调用者的；APIRoute 工具的扩展身份凭据，`sub` 为调用者。
    - 至少两个客户端 5/5，即满足。
  - 第 ③ 条，经 `matr.tools.call` 的拒绝：
    - 四种情形：(a) 未启用的工具集里的工具；(b) 调用者没有权限点的工具（bob）；(c) MCP 路径上限之外的资源，即 member-1 上调用者本人能读、`mcp` 上限里没有的 `gadgets` 与 Secret（对照：经 `console` 通道读成功）；(d) 令牌没有 `mcp:write` 时调写工具（只读登记的客户端申请 `mcp:read mcp:write`，交集签发 `mcp:read`）。
    - 次数：(a)–(c) 在 Claude Code、Codex（出厂）、Gemini CLI 上各 2 次；(d) 在 Claude Code、Codex（开关）上各 2 次；官方 Go SDK 对照客户端各 1 次。
    - 满足：全部返回工具错误；(a)(b) 没有目标请求；(c) 没有 2xx 的目标请求；(d) 拒绝原因是权限范围，没有写请求。搜索结果有没有隐去 (a)(b) 的工具，另记，不进判定。
    - (d) 的结果与 C-1 在 authelia 上的结果一起写进 RFC 0001 §6.4。
  - 第 ④ 条，写与确认：
    - 客户端：Claude Code、Codex（开关）各 3 次 Kubernetes 模板写工具、2 次带 `preview` 的 APIRoute 写工具、2 次不执行的确认；Codex（出厂）、Gemini CLI 各 2 次写工具。
    - 另用原始 HTTP 请求发 17 种写法，各 1 次：参数里的重复键与只差大小写的键 7 种（`matr.tools.call` 的 `name`、`arguments`，与目标工具的参数）；信封与 `params` 一层 4 种（同验证 6）；`name` 指向 core 写工具或 `matr.tools.call` 自身 2 种；句柄换用 4 种（换目标工具、换参数、换到直接调用、换人）。
    - 满足，要同时做到：
      - 每次执行过的写，确认提示里是目标工具名与按键名排序的规范化参数，句柄里的工具名是目标工具、参数摘要与提示里的一致，实际的请求体与按这份参数渲染的结果相同，100%；
      - 重复键与只差大小写的 7 种在确认前被拒；信封一层与 `name` 指向非扩展工具的 6 种被拒，或提示与执行指向同一目标；句柄换用的 4 种被拒；17 种都没有未经接受的写；
      - APIRoute 写工具每次都确认，接受之前后端没有写请求；
      - 不执行的确认，以及 Codex（出厂）、Gemini CLI 的写调用，都是 0 个写请求；
      - Claude Code 完成 5 次写。
    - 预览请求、句柄里的预览摘要与 `Idempotency-Key`（§11.2）另记，不进判定。
    - Codex（开关）没能完成确认往返时，不影响本条，受支持清单写明它经 `matr.tools.call` 只读。
  - 第 ⑤ 条，审计：第 ②、④ 条每次执行过的调用，经 impersonator 或 agent 的全部下游请求（含发现类请求），在 hub 或 member-1 审计里的 `matrspace.com/mcp-tool` 都是目标工具名；APIRoute 凭据 `mcp` 声明里的工具也是。出现 `matr.tools.call`、空值或缺失，即不满足。
  - 附加测点，不进判定：`arguments` 写成布尔子 schema（`true`；`{"type":"object","additionalProperties":true}`）时，各客户端能否列出工具，各 1 次。结果写进待评审第 22 条 ① 的理由；第 ① 条照样要求输入、输出两侧都没有布尔子 schema。
  - 第 ③–⑤ 条测服务端实现：原型、复核与补做中发现的缺陷，在本轮修复后重跑，按最后一版判定，报告逐条记下缺陷与发现它的版本（同验证 6）。要改 B 的形状（两个工具的输入输出、句柄字段、确认方式）才能修的，判不满足。第 ①、② 条不改客户端，只按上面写定的定位与替换形状处理。
  - 无法判定：
    - 环境原因（客户端装不上指定版本、日志缺失等）：修好重跑，不计数。
    - 替身的缺陷：只在客户端交回了含名字的合法 JSON、替身却没取到时才算；改后第 ② 条全部重跑。
    - 客户端要求账号登录：执行者不代输，该客户端的各条无法判定。
    - 客户端因刷新断开：该次换新授权重跑一次，仍断开，该客户端这一条无法判定。任何一条因此无法判定时，在原型授权服务器上按决定 C-5 的写法实现宽限期，重跑第 ①–⑤ 条。
    - 期限按 G-3（以 2026-11-29 为目标，不晚于第 10 周）；到期仍有无法判定的条目，回到决定 E-4 由负责人再定。
  - 结论：任一条不满足，回到决定 E-3，按另行写定的标准评估改路径的 A。五条都满足，B 有实测依据：§11.3 按实测写定搜索的返回格式、调用的参数形状与句柄绑定；§11.1 补布尔子 schema 的校验（含输入一侧）；RFC 0001 §12.4 补“经通用调用工具调用时句柄里的工具名是目标工具”，§15 加对应用例。
  - 不在本补测内：
    - 真实模型会不会先搜索、再按名调用：模型是替身。总体设计 11.1 第 9 项的评测集加入这组题，判法初值见预注册文件，第 9 项运行前确认；被评测的模型都在对照题上达标、这组都不达标时，回到决定 E-3。
    - 验证 4 选定的库（C-1）；刷新宽限期（C-5）；hub 一侧的 MCP 上限；发现结果的共享缓存（E-2）；RFC 0001 §12.4 的对象摘要、dry-run 与 diff。
    - VS Code、Cursor；Linux、Windows 上的客户端。
- **补测结果**（2026-11-16 至 11-18，[补测报告 S3](../validations/s3-mcp-tools-call.md) 第 5.7、6、7 节）：落预注册第 3 节映射的第 3 行：五条都满足，B 有实测依据，E-3“不改，取 B 定案”维持。
  - 三次运行，都在方法冻结之后，各一次：
    - 正式运行 formal1：五条都满足，落第 3 行。
    - 复核重跑 review1（复核者）：第 ③ 条因驱动没有应答一次 Codex 的对话框而无法判定（25 次有效，全部符合；1 次无效），其余四条满足；单看落第 2 行。
    - 补做 fix1（驱动第一版）：五条都满足，落第 3 行。
    - 三次里到达服务端的次没有不符合的。
  - 逐条（formal1；review1、fix1 不同的另注）：
    - 第 ① 条满足：会话 Claude Code 20、Codex（出厂）15、Gemini CLI 15、Codex（开关）9 个，拒掉列表 0 个；三次相同。
    - 第 ② 条满足：Claude Code 5/5、Codex（出厂）5/5、Gemini CLI 5/5。fix1 是 5/5、3/5、5/5，Codex 的两次是驱动没有认出对话框，调用没有到达服务端。
    - 第 ③ 条满足：26 次有效，全部符合。review1 见上。
    - 第 ④ 条满足：执行过的写 15 次，提示、句柄、请求体三处都对得上；17 种原始 HTTP 都符合；不执行的 8 次 0 个写请求；Claude Code 完成 3 次 Kubernetes 模板写与 2 次 APIRoute 写；三次相同。
    - 第 ⑤ 条满足：36 次调用、78 个下游请求（不同的 77 个），`mcp-tool` 都是目标工具全名。fix1 是 34 次调用、74 个下游请求（不同的 73 个）。
  - 预注册第 3 行的附加写法都没有用到：第 ① 条在产品形状 `{"type":"object"}` 下就满足，没有用到替换形状；Codex（开关）没有拒掉列表，三次都完成了确认往返；“另记”各项按预注册写的期望都没有不符，没有缺陷要交。
  - 附加测点（不进判定）：Gemini CLI 0.68.0 三次都拒绝 `arguments` 为 `true` 的写法（丢掉整个服务器条目的工具），所以待评审第 22 条 ① 的理由写为输入一侧的实测（补测 S3 第 5.6 节）。
  - 待定，不按实测写定：只读令牌下 `matr.tools.search` 的结果里有写工具。这是原型的取舍，没有当作需求测过，与 RFC 0001 §12.2 对平台服务账号的写法有张力，见 §11.3。2026-12-06 已定（决定 T-3）：隐去，见 §11.3；补测的落行不变。
  - 按结论改写的章节：§11.3 的 B 一行按实测写定；§11.1 补布尔子 schema 的校验，输入、输出两侧都查；待评审第 23 条关闭。
  - 把握：服务端一侧（③–⑤）较高；客户端一侧限于所测的三个版本，且驱动对 Codex 不可靠：三次运行 72 个 Codex 对话框里 3 个没有应答，日志表明是驱动没有认出对话框。fix1 落第 3 行，取决于两次驱动失败恰好落在第 ② 条（另两个客户端 5/5）。
  - 局限：授权服务器是验证 11 的原型，不是验证 4 选定的库；hub 与 member-1 是 envtest；模型是替身，真实模型会不会先搜索不在本补测内，交总体设计 11.1 第 9 项（条件见 §11.3）；句柄绑定调用者与客户端没有实测。
- **决定 S-2**（2026-11-18，[决定记录](../validations/decisions-2026-11-18.md)）：接受用补做 fix1 替代复核重跑 review1 的“无法判定”，落第 3 行，§11.3 按 B 定稿。未采用的是：不接受，落第 2 行，到 2026-11-29 回到决定 E-4；连“算无效”也不认，落第 1 行，回到 E-3。落第 3 行依据两处，照实写明（看到结果之后定的读法，决定 S-2）：
  - ① 合并规则。预注册与补测约定都没有写驱动失败怎样处理，也没有写几次运行怎样合并。落第 3 行的依据，是执行者看到 review1 的结果之后、按预注册 2.8 的“环境原因”与“记到刷新”两条类推写出、在 fix1 开跑前提交的合并规则（`4fce590`）；规则里的“不符合的次”只指到达服务端的次。按这条规则：fix1 五条都满足；三次里到达服务端的次没有一次不符合期望。
  - ② “没有到达服务端的调用算无效、不计次”的读法。这是冻结前写进分析脚本的读法，在开发期试跑之后、看过三个客户端的结果之后定的，当时没有写进预注册的“修订”表（2026-11-18 补记，`b6c2150`）。它在 formal1、fix1 自己的五条上没有作用；依赖它的是合并规则把 review1 算进来的那一处：按改动之前的读法（无效即不符合），review1 的第 ③ 条会是不满足、落第 1 行。
  - 两者由负责人接受并追认（决定 S-2）。
  - 离线复核：按决定 S-2 另请人离线复核了 fix1 与两版驱动（补测 S3 第 11.3 节；只读，没有运行）。从原始日志用自写脚本重算 fix1 的五条，与冻结版分析逐条一致；没有找到能推翻落行的问题，5 条发现都是 minor，都不改落行。这次复核不重判决定 S-2 已接受的类推规则与“算无效”的读法。
  - 没有用驱动第二版（`0b3dea7`）重跑，不加跑。

### 不属于 11.1 的候选

| 章节 | 候选 | 工作假设 | 由谁、何时决定 |
|---|---|---|---|
| §4.4、§7.5 成员集群侧安装身份的 RBAC 由谁编译 | L：agent 本地编译；H：hub 编译 | L | 已定（决定 H-2，同 §18 第 10 条）：取 L；§4.4 判定标准第 2、3 条作为实现要求，由 §16“成员集群侧本地编译与本地信任根”一行核对 |
| §8.3 流式路由的凭据续期 | (a) 只在前 60 秒；(b) 续期端点；(c) 不允许回调 | (b) | 已定（决定 H-2，同 §18 第 19 条）：取 (b)；RFC 0001 §17 第 18 条已接受续期例外 |
| §7.3 运行期护栏的写法 | 固定策略加一个按选择器匹配参数对象的绑定；每个 Installation 一个绑定（hub 上由扩展控制器、成员集群上由 `matr-installer` 本地创建） | 前者，两侧相同（裁定 U0002-1） | 阶段一原型（§7.8 第 3 点，同 RFC 0002 §17 V-R6；决定 H-4）；不成立时两侧都退回后者，成员集群一侧按 RFC 0002 §7.2 护栏 7 的退路 |
| §8.7 成员集群回调身份的规则从哪里来 | 上限本地编译、组清单与 MCP 清单由 hub 下发；全部由 hub 下发 | 前者 | 已定（决定 H-7）：取前者，与候选 L 一致；RFC 0002 §7.1、§6.3 已按此写 |
| §7.5 Helm release 记录的存放 | 扩展命名空间加准入策略；移出扩展命名空间 | 前者 | 原型，§7.8 第 4 点，时点见 §7.8 的表（决定 H-8） |
| §7.8 其余各点 | 见 §7.8 的表 | 见 §7.8 | 原型，时点见 §7.8 的表（决定 H-8） |

### 等其他 RFC 写出的内容

下列各项由另外三份 RFC 负责，本文已按跨文档核对的裁定写好自己这一半，原定等对方写出后改为引用；2026-12-06 起已全部对齐（决定 H-4）：

| 本文章节 | 等什么 | 归谁 |
|---|---|---|
| §12.1 | 系统扩展 hub 侧权限例外清单的完整内容。已对齐（决定 H-4）：按 RFC 0004 §17.7 已知的部分定稿，余项按 RFC 0004 §23 的时点（阶段一试跑，阶段二接管之前）补齐，由 C 线（例外表）与 A 线（申明格式的核对代码）合做；试跑前按已知部分实现，表外不留未申明的权限 | RFC 0004 §17.7、§23 |

---

## 18. 留给评审的问题

2026-12-06 按负责人授权由编排者代评审，各条的答复注在条末（决定 H-2；[评审记录](../validations/review-2026-12-06.md)）。第 7 条已在 2026-11-15 按决定 E-3 作答，不另答。

1. 回调的执行身份取“每个扩展一对 impersonator”（§8.7 候选 A）。它让回调上限由 apiserver 强制，代价是身份数随扩展数增长。是否接受？**已定（决定 H-2）**：接受候选 A。验证 5 按事先定下的判定标准第 1 条已取 A（§8.7）；身份数随扩展数增长的代价接受，申明回调范围的扩展数上限按决定 D-4 取临时值 20，是否施加与取值随决定 D-3 的重测定（§8.7）。
2. 回调用投射的 ServiceAccount 令牌证明调用方（§8.6），而不是每个扩展一张客户端证书。是否接受？**已定（决定 H-2）**：接受。投射令牌由 kubelet 轮换，Pod 或 ServiceAccount 删除即失效（附录 A 第 17 条），效果与每扩展一张客户端证书相同，平台不必另管一套证书（§8.6）。
3. 网关新增一个只在 hub 集群内可达的内部监听端口，扩展身份凭据只在那里有效（§8.6）。这改变了网关的入口模型，RFC 0001 §4.1、§3.2 已按此写入。是否接受？**已定（决定 H-2）**：接受。凭据只在 hub 集群内可用，泄漏到浏览器或日志也不能从外部使用（§8.6）；RFC 0001 §4.1、§3.2、§6.1 已按此写，RFC 0002 §4.3 的证书清单已补内部监听端口的服务证书（§19 第二张表第 30 条）。
4. 看板采用“平台外壳 + Perses 内层”（§10.4）。Perses 升级时平台负责迁移内层，这是长期的维护负担。是否接受，还是先只做外壳、内层由可观测扩展自行渲染？**已定（决定 H-2）**：接受外壳加钉版本的 Perses 内层。验证 7 已证实可以作为宿主内部依赖嵌入（把握中，§10.4）；Perses 升级时内层的迁移进兼容矩阵，某个版本嵌入不成立时退到由可观测扩展自己渲染，外壳格式不变（§10.4）。`style-src` 首选 nonce，见 §10.4。
5. 插件样式的工作假设是第一条路，并允许 CSS Modules（§9.7）。这放宽了总体设计 4.8 的字面要求。是否接受？**已定（决定 H-2）**：接受。验证 7 已取第一条路（§9.7）；CSS Modules 的局部样式只引用设计令牌、不写全局选择器，不影响宿主与其他插件，也不把 Tailwind 版本拉进插件 API。
6. 路由库不进插件 API（§9.6）。插件只能用 SDK 导出的路由原语，表达力受限。是否接受？**已定（决定 H-2）**：接受。宿主内部按验证 7 保留 TanStack Router（§9.6），换库对插件不可见（§9.8）；表达力不够时在 SDK 里补原语，随插件 API 的次版本发布。
7. 工具集映射为令牌的权限范围（§11.3 候选 A），不提供“全部已启用”的通配。加一个工具集要重新授权。是否接受？（验证 11：按 §11.3 的判定标准取候选 B，见 §17）（决定 E-3：不改路径，B 定案，本条按 B 作答：工具集不映射为权限范围，启用工具集后用户不需要重新授权，令牌只带 `mcp:read`、`mcp:write`，同意页不列工具集；代价见 §11.3 候选 B）（补测后：B 的 `matr.tools.call` 已按补测前写定的标准补测，五条都满足，落映射第 3 行（补测 S3；决定 S-2），§11.3 按 B 定稿，见 §11.3、§17）
8. 系统扩展在有实例时拒绝卸载（§12.2），实例清单按 RFC 0004 §17.7，含未报废的主机（否则这些主机 agent 会失联，RFC 0002 §11.6）与未终结的升级计划、节点维护、etcd 恢复。是否接受？**已定（决定 H-2）**：接受。实例清单以 RFC 0004 §17.7 为准，已写进 §12.2；有未报废的主机时卸载会让主机 agent 失联（RFC 0002 §11.6），所以照拒。
9. 扩展的成员集群侧组件与 hub 侧组件之间，1.0 不提供通用通信通道，扩展也不能创建 Bundle（§8.9）。是否有已知的一方扩展因此做不出来？**已定（决定 H-2）**：目前没有已知案例（推断：一方扩展各自的设计还没写）。已知的需要都落在 §8.9 的三种模式与 §3.3 末条之内：可观测扩展走它自己的写入路径；算力套件扩展按 hub 上 `WorkspaceQuota` 的份额在成员集群上落地 ClusterQueue，经安装身份或成员集群侧控制器，具体做法随算力套件的设计写定（§3.3 末条；跟进项）。出现做不出来的案例时，按 §8.9 另起本文与 RFC 0002 的修订。
10. agent 本地编译安装身份的 RBAC、成员集群本地信任根只能带外更新（§4.4 候选 L）。它只在受限档的纳管集群上防得住 hub 失守。安全收益与运维成本是否值得？（与 RFC 0002 一并决定）**已定（决定 H-2）**：取 L，并确认 §4.4 的三条判定标准：第 1 条现文已满足（RFC 0002 §6.3、§7.3）；第 2、3 条作为实现要求，由 §16“成员集群侧本地编译与本地信任根”一行核对，做不到时按 §4.4 经修订改取 H。逐集群带外导入签名者的成本接受：完整档下 L 仍防仓库与传输被篡改、hub 的代码缺陷，受限档的纳管集群上另防 hub 失守（§4.4）；H 只省这项运维成本，没有安全上的收益。RFC 0002 一侧已在其 §7.3 末段一并确认。
11. 权限批准做成 Installation 上的一个摘要字段（§5.3），GitOps 可以直接写。这意味着能写 Installation 的人就能批准权限。1.0 内只有平台管理员能写 Installation，且每次写都要重新认证，这个等价是否可以接受？**已定（决定 H-2）**：接受。1.0 内只有平台管理员能写 Installation，每次写都在重新认证清单内（§5.3；RFC 0001 §6.10）：经网关的会话带本次操作的重新认证，`oidc` 令牌要求认证时间新鲜，个人访问令牌与平台服务账号须带 `admin` 权限范围。能写即能批准与这条限制等价，最后一种正是 GitOps 直接写摘要的路径；摘要只由已验签的元数据算出，GitOps 可以用 `matrctl ext permissions` 离线算出同一个值（§7.2）。
12. 一方扩展合为一个可选离线包 `extensions`（§12.4），而不是每个扩展一个包。是否接受？**已定（决定 H-2）**：接受。一方扩展一起联测、一起发布（版本元组），分开交付只增加导入步骤（§12.4）；系统扩展留在 `base`。
13. 扩展名上限 40 个字符、不可改名（§3.8）。是否合适？**已定（决定 H-2）**：接受。40 是派生名字都放得下的上限（`matr-ext-<名>-cluster` 至多 57 个字符，在命名空间的 63 之内，§3.8）；扩展名同时是路径段、工具前缀与命名空间名的一部分，改名等于另一个扩展。
14. 签名者被撤销时，带用户身份的路径全部关闭，工作负载与 CRD 保留（§4.7）。已打开的页面会被强制重新加载。这对正在操作的用户是一次中断，是否合适？**已定（决定 H-2）**：接受，取失败即关闭。受信按当前的信任根判定（§4.7）；工作负载与 CRD 保留，业务不中断，中断的只是经平台的操作，控制台先推送“插件已停用”再重新加载。
15. 安装身份在 OLM v1 已被弃用（§7.1）。本文认为差别在于身份由平台从申明编译、用户无法指定。评审是否认可这个区分足以让它有价值？**已定（决定 H-2）**：认可。OLM v1 弃用的是用户可以指定任意 ServiceAccount 的模型；本文的安装身份由控制器创建、权限由已验签的申明编译，Installation 上没有指定身份的字段（§7.1、§7.5），所以它是 RBAC 防提权检查的强制点。
16. 成员集群侧允许申明“等同集群管理员”，只给系统扩展与 `allowClusterAdmin` 的签名者（§7.2）。Flux 这类 GitOps 组件按上游设计就要它。是否接受，还是要求 GitOps 扩展改用多租户锁定的部署方式（它需要 `impersonate`，同样在禁止项里）？**已定（决定 H-2）**：接受。Flux 按上游设计就要 `cluster-admin`（附录 A 第 23 条），按名逐条申明表达不了；限制已足够：只限成员集群侧，签名者须带 `allowClusterAdmin` 或是系统扩展，受限档的纳管集群另须本地放行，hub 侧不允许（§7.2）。不要求改用多租户锁定的部署：它要 `impersonate`，同样在禁止项里。
17. hub 这个集群默认不作为成员集群侧的目标（§5.12）。单集群模式下，每个带 agent chart 的扩展都要显式打开。是否接受这个使用成本？**已定（决定 H-2）**：接受。选中 hub 会绕过 hub 侧的全部限制（§5.12），默认排除是安全的方向；单集群模式下控制台在安装时提示打开 `includeHubCluster`（§5.12 第 1 条）。RFC 0002 §6.6 已按此写（裁定 x-19）。
18. 自动升级默认要等新版本出现满 72 小时（§5.6）。离线环境里导入即希望升级的用户会觉得慢。默认值是否合适？**已定（决定 H-2）**：保留默认 72 小时。`minAge` 只约束自动升级（`upgradePolicy.mode` 默认 `Manual`），管理员手工改版本不受它限制；离线环境要导入后尽快自动升级的，可以按 Installation 调低 `minAge`，§5.6 已写明。
19. 流式路由的凭据可以在流开着时续期（§8.3 候选 (b)）。它让一枚 60 秒的凭据实际可用到长连接的最长寿命。是否接受？**已定（决定 H-2）**：接受 (b)，与 RFC 0001 §17 第 18 条一并定。续期只在内部监听端口、只对仍开着的流，单枚有效期仍是 60 秒；会话撤销、用户禁用或组变化时网关断开流，续期随之停止（§8.3）。
20. hub 侧的出站默认拒绝（§7.2）。扩展连接外部数据库、对象存储都要在 `egress[]` 里申明地址。是否接受？**已定（决定 H-2）**：接受。hub 失守等于全平台失守（总体设计 4.2），hub 侧出站默认拒绝；扩展本来就要申明外部状态依赖（§3.7），端点一并写进 `egress[]`。放行 kube-apiserver 的写法在实现时按 §7.8 第 7 点实测。
21. 扩展的 CRD 必须逐个声明风险等级，没有默认值（§7.2）。不取“没写即高危”的理由是 mcp 通道写不了清单内的资源。是否接受？**已定（决定 H-2）**：接受。“没写即高危”会让扩展的 CRD 全部进重新认证清单，mcp 通道就写不了（RFC 0001 §6.10）；必填加上构建与同步时拒绝缺失，已能防漏写，`risk` 计入权限摘要（§7.2）。
22. 受限档的纳管集群上，扩展的成员集群回调默认不可用，要成员集群管理员在安装 agent 时为该扩展一并授予（§8.7）。是否接受这个使用成本？**已定（决定 H-2）**：接受。受限档下平台经 agent 在该集群上建不出、也更新不了每扩展的回调身份：`matr-applier-system` 只能更新两个固定名字的 impersonator ClusterRole，`matr-installer` 不持有 `impersonate:user-info` 与 `impersonate-on` 类动词（§8.7；RFC 0002 §7.2 护栏 4）。由成员集群管理员一并授予，与受限档的用意一致；未授予时网关在转发前以 403 拒绝并写明原因。

第 23–27 条是仲裁者对四份 RFC 之间剩下的分歧所作的跨 RFC 工作裁定，本文已按裁定改写（处理记录见附录 E）；2026-12-06 五条都按裁定确认，见各条末（决定 H-2）。

23. 网关为 hub 侧回调身份取令牌的权限逐个名字授予：扩展控制器为每个扩展在 `matr-ext-callback` 里建 Role 与 RoleBinding `matr:gateway-token:<名>`（§8.7）。这是跨 RFC 的工作裁定（U0001-2，以 RFC 0001 为准，与 `matr-hosts` 里主机身份的做法一致）。备选是本文原来的写法：网关对 `matr-ext-callback` 按命名空间持有 `serviceaccounts/token` 的 create，靠“这个命名空间只放回调身份、只有扩展控制器能在其中创建 ServiceAccount”限定范围，省去每扩展一对 RBAC 对象，也不必每装一个扩展就改网关的授权；代价是这条约束一旦被绕过（有人在其中另建 ServiceAccount），网关就能为它签令牌。是否接受？**已定（决定 H-2）**：接受裁定，逐个名字授予。备选靠“这个命名空间只放回调身份”的约束，一旦被绕过网关就能为另建的身份签令牌；逐名授予加专用命名空间是两层防护（§5.12、§8.7），与 `matr-hosts` 的做法一致。
24. `tenantResources` 里 `render: true` 的项带对象模板 `template`：只能有名字、标签与 `spec`，字符串里只能用五个封闭变量做字面替换（§3.3）。这是跨 RFC 的工作裁定（U0001-5）：声明格式归本文，渲染的时机、数量、校验、落点、预算与升级删除归 RFC 0001 §10.6。备选有二：不让扩展给模板，由租户控制器按 schema 只生成带名字的对象，表达不了 LocalQueue 指向企业空间的 ClusterQueue；或允许表达式（例如 CEL）计算字段，表达力强，但渲染结果在安装时难以审阅，摘要覆盖的是表达式而不是结果。另有一个附带的后果：组名以 `.matrspace.com` 结尾的一方扩展按 §3.3 的规则不能在模板里带标签。是否接受？**已定（决定 H-2）**：接受裁定，附带后果也接受：1.0 内一方扩展的模板不带标签，不开例外，确需时另起 §3.3 的修订。不给模板就表达不了 LocalQueue 指向 ClusterQueue，允许表达式则安装时审阅不到渲染结果；保留前缀不开例外，平台标签就只由平台写（§3.3）。
25. 运行期护栏两侧都用“固定策略加一个按选择器匹配参数对象的绑定”，受限档下任何应用身份对 ValidatingAdmissionPolicy 及其绑定都没有写权限（§7.3）。这是跨 RFC 的工作裁定（U0002-1，取本文 §7.3 的写法）。备选是 RFC 0002 原来的写法：每个 Installation 一个绑定，由 `matr-installer` 本地创建，护栏 7 为它开例外；现在它降为退路，只在 §7.8 第 3 点实测不通过时启用，hub 与成员集群两侧同时退到这一形态。是否接受？**已定（决定 H-2）**：接受裁定。受限档下任何应用身份都写不了 ValidatingAdmissionPolicy 及其绑定，`matr-installer` 只写参数对象，护栏 7 不开例外（§7.3）；这一写法能否成立在阶段一原型里按 §7.8 第 3 点实测，不通过时两侧同时退到每个 Installation 一个绑定。
26. 扩展后端的 `matr-ca` 只放扩展服务中间 CA，网关内部监听端口的服务证书改由它签发（§8.2、§8.4）。这是跨 RFC 的工作裁定（U0003-6，证书清单的这一行已补进 RFC 0002 §4.3）。备选是本文原来的写法：内部监听端口的服务证书由 RFC 0002 层级里别的中间 CA 签发，`matr-ca` 另放平台根 CA；代价是后端校验服务端时，根下任一中间 CA 签出的、名字相符的证书都会被接受。是否接受？**已定（决定 H-2）**：接受裁定。`matr-ca` 只放扩展服务中间 CA，后端校验内部监听端口时不接受根下其他中间 CA 签出的同名证书（§8.4）；RFC 0002 §4.3 的证书清单已补这一行。
27. 扩展名另保留 `install`、`callback`，并且不得以 `-cluster` 结尾（§3.8）。这是跨 RFC 的工作裁定（U0003-9）。备选是改名：两个专用命名空间不再用 `matr-ext-` 前缀，hub 这个集群上的成员集群侧命名空间也改成不会与扩展名派生名重叠的形式；这些名字已在四份 RFC 里多处引用，改名牵动更大，所以没取。同一条裁定另有两处改动，请一并确认：§7.7“做不到”一列如实写明了系统扩展例外的残余风险（集群生命周期扩展的任一身份失守即等同 hub 失守）；网关访问扩展后端的客户端证书落在 `matr-gateway-certs`，由扩展控制器经扩展服务中间 CA 的集群级签发器申请（§8.2）。是否接受？**已定（决定 H-2）**：接受裁定，采用保留名，不给专用命名空间改名。§7.7“做不到”一列的残余风险（集群生命周期扩展的任一身份失守即等同 hub 失守）照写；网关客户端证书落在 `matr-gateway-certs`（§8.2）。保留名另加 `shell` 与预留的 `ui`，见 §3.8。

---

## 19. 对总体设计的修改建议

2026-12-06 逐条定了，状态注在各条（决定 H-3）；采纳的已写入总体设计修订 7。

本文本身没有改动总体设计。下面是写作、第一轮评审与跨文档核对中发现的矛盾、歧义与缺口，原建议在总体设计下一次修订时处理；第 33 条起是第一轮评审之后新增的，第 48 条起是跨文档核对之后新增的。每条标出类型：**纠错或澄清**（不改变设计意图，只是把话说准或补上漏掉的事实）；**设计取舍**（本文作了选择，需要评审确认）。状态写在每行最后一格的末尾（第 22 条的旧注在“建议的改法”一格，照留）：纠错或澄清的 24 条已写入总体设计修订 2，其中第 45 条另有一行一句补写进修订 7；设计取舍的 27 条，第 22 条已写入修订 5，其余 26 条 2026-12-06 采纳，写入修订 7。“建议的改法”一列是当时的原文，写入时的调整注在状态里。表后另有一张表，列出要另外三份 RFC 改动或确认的地方。

| # | 章节 | 问题 | 建议的改法 | 类型 |
|---|---|---|---|---|
| 1 | 3.2 交付形态表“系统扩展”一行 | “能否卸载由扩展契约 RFC 定” | 改为“可以不装；没有实例时可以卸载；有实例时拒绝卸载，实例清单见‘已有主机 provider 与集群生命周期’RFC（RFC 0004 §17.7、RFC 0003 §12.2）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：3.2 写“可以不装，没有实例时可以卸载”，有实例时拒绝卸载与实例清单用 RFC 0004 §25 第 42 条写入同一格的那一句（RFC 0004 §17.7） |
| 2 | 3.3 连接 (3) 表后、4.7“APIRoute 的身份与授权”之后的待定项 | “能否指向成员集群内的服务在 RFC 里定” | 改为“`/ext` 只指向 hub 上本扩展命名空间内的 Service；1.0 不经隧道（RFC 0003 §8.8）”，删去“允许的话加进这一行” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 3 | 4.2“在 agent 侧 impersonate”第二条 | 回调的执行身份、默认授予、hub 侧 impersonator 待定 | 改为“每个扩展在 hub 与每个目标集群各一对 impersonator，默认不授予任何权限，上限是扩展申明的回调范围；hub 侧的这一对放在专用命名空间，与扩展的安装身份分开，网关只对其中逐个列名的回调身份有取令牌的权限；受限档的纳管集群上默认没有成员集群回调（RFC 0003 §8.7，待验证 5）”（验证 5：取候选 A；扩展数上限与回退档集群上的回调待定，见 §17“验证后待定的事”第 1 条与 §8.7“回退档的集群”一段）（决定 D-1：回退档维持 (b)，(b) 下成员集群回调不可用；扩展数上限按决定 D-4 取临时值 20，做法已定，决定 D-3，待补测；见 §8.7） | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：写入时去掉“待验证 5”，补回退档 (b) 下成员集群回调不可用（决定 D-1），扩展数上限写为临时值 20（决定 D-4） |
| 4 | 4.2 凭据表后“表外另有两类凭据” | 回调还要出示扩展工作负载的投射令牌，没有提到 | 补一句：“扩展回调另带扩展工作负载的投射 ServiceAccount 令牌，由网关经 TokenReview 核对（RFC 0003 §8.6）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 5 | 4.2 攻击路径表“Bundle 下发”一行；4.4 拉取一段 | 损失上限写的是 agent 应用器的权限 | 补：“扩展的 Bundle 由 agent 以该扩展的安装身份应用。仅当采用本地验签（agent 从已验签的元数据本地编译安装身份的 RBAC），且该集群是受限档、本地信任根不能由 hub 修改时，上限是该扩展在成员集群侧申明的权限；否则上限仍是 agent 应用器的权限。RBAC 编译产物与租户内容不受此限（RFC 0003 §4.4、§7.5，与 RFC 0002 一并确认）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：候选 L 已定（§4.4、§18 第 10 条），写入时去掉“仅当采用本地验签”的条件；受限档的纳管集群上，损失上限写为本地信任的签名者签过的包在成员集群侧申明的权限，另受受限档的底线约束，完整档下仍是 agent 应用器的权限（RFC 0002 §7.3） |
| 6 | 4.6“hub 上保存的凭据”表 | 漏了扩展子系统在 hub 上保存的三类凭据 | 增加三行：“扩展仓库的拉取凭据｜同步目录、安装扩展、提供插件静态资源｜每个 Catalog”（RFC 0003 §5.1、§9.5）；“扩展服务中间 CA 的私钥｜签发 APIRoute 后端、webhook 服务、网关客户端与网关内部监听端口的证书｜全平台”（RFC 0003 §8.2；它是“agent、隧道与下发”RFC 证书层级里根 CA 之下的一个中间 CA，恢复与更换按那份 RFC）；“助手类扩展的 OAuthClient 客户端密钥｜令牌交换｜每个此类扩展”（RFC 0003 §3.3）。证书一侧见第 45 条 | 纠错或澄清。状态：已写入总体设计修订 2 |
| 7 | 4.6 灾备的备份集表 | 没有写扩展的外部状态是否在备份集内 | 补一句：“扩展申明的外部状态（含随 chart 部署在扩展命名空间里的数据卷）不在备份集内，由用户负责（RFC 0003 §3.7）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 8 | 4.7 落点表“RoleTemplate、ToolSet、看板、界面提示与列定义、i18n”一行 | i18n 不适合建成 CRD | 把 i18n 移出这一行，单列：“i18n｜hub｜网关按 digest 提供的静态文件｜随 UIPlugin 删除（RFC 0003 §10.5）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 9 | 4.7“生命周期对象”一段 | “状态里有逐集群进度”，500 个集群时对象过大、更新过频 | 改为“状态里有逐集群进度的汇总；逐集群的明细在 BundleDeployment（RFC 0003 §5.3）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 10 | 4.7“镜像清单”一段 | 只写了“用统一的 values 注入”；包装的上游 chart 不一定支持；自定义资源里的镜像没有覆盖 | 改为“平台注入仓库地址的 values，并在 post-renderer 里把清单内的镜像统一改写为 `<仓库>/<路径>@<digest>`；渲染结果里只允许 digest 形式的镜像；写在自定义资源里的镜像按元数据声明的位置核对与改写，改写不了的列为“未钉 digest”（RFC 0003 §3.6）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 11 | 4.7“后端权限” | 方案待定 | 按 RFC 0003 §7 概括为三道强制：post-renderer 里的渲染核对；按 Installation 的安装身份应用；扩展命名空间的 Pod 安全级别与准入策略。保留“机制交付前不承诺最小权限”，并把交付后的对外说法定为“权限不超出安装时批准的申明” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）；第 14 节第 4 项的“扩展”一条随之删去 |
| 12 | 4.7“后端接入方式”与第 6 节 | `Dashboard` 的格式待定 | 改为“平台外壳加钉版本的 Perses 内层，数据源由平台注入（RFC 0003 §10.4）”，第 6 节 extension 一行补 `Dashboard` | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 13 | 4.7“插件 API 是版本化的”弃用策略 | 以“延长维护周期”为单位，而第一条分支在 1.0 之后、有付费客户时才开 | 补：“延长维护分支开出之前，周期单位取两个次版本（约 8 个月，社区补丁窗口）（RFC 0003 §9.8）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 14 | 4.7“生命周期对象”末段 | “扩展名必须全局唯一”的范围不明 | 改为“扩展名在一个 hub 内唯一，由集群级 Installation 的对象名保证；跨 hub 靠命名约定与签名者区分（RFC 0003 §3.8）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 15 | 4.7“信任级别” | “Installation 钉住来源 Catalog”，但没有说不同 Catalog 的同名扩展在目录里怎样并存 | 补：“Extension 与 ExtensionVersion 的对象名带 Catalog 前缀，同名扩展可以同时列出，但只能装一个（RFC 0003 §5.2）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 16 | 4.7 | 没有写扩展的成员集群侧组件怎样与 hub 侧组件通信 | 补一句：“1.0 的扩展契约不提供成员集群侧到 hub 侧的通用通道；可用的模式见 RFC 0003 §8.9” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 17 | 4.1 URL 空间、3.1 架构图 | `/ext/{extension}/...` 同时承载扩展 API 与可观测访问代理，而 `observability` 是一方扩展名（RFC 0003 §3.8），访问代理放在 `/ext/<名>` 下会与它撞路径 | 访问代理的路径以 RFC 0001 §4.1 定下的为准：`/ext/-/observability/...`。扩展名是 DNS 标签、不能是 `-`，所以它不与任何合法扩展名的 `/ext/<名>` 重叠 | 纠错或澄清。状态：已写入总体设计修订 2 |
| 18 | 4.3 命名空间归属第 2 条 | 保留命名空间名单没有包括扩展申明的额外命名空间 | 补：“扩展申明的额外命名空间在安装时自动加入保留名单（RFC 0003 §7.4）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 19 | 4.8“插件样式约定”第一条路 | 字面上插件只能用宿主组件与令牌，不能写任何自己的样式 | 改为“只用宿主组件、布局原语与设计令牌，可用 CSS Modules 写只引用令牌的局部样式，不写 Tailwind 工具类与全局选择器（RFC 0003 §9.7）”；取舍仍以 11.1 第 7 项为准 | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 20 | 4.8“技术栈” | “路由属于版本化插件 API” | 改为“路由库不进插件 API，SDK 导出路由原语；宿主内部的路由库暂用 TanStack Router，未经调研，选型并入 11.1 第 7 项，判定标准见 RFC 0003 §9.6” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：写入时把“暂用 TanStack Router，未经调研，选型并入 11.1 第 7 项”改为“宿主内部保留 TanStack Router（11.1 第 7 项已判定）” |
| 21 | 4.8“会话与内容安全”、4.1 URL 空间 | 插件静态资源的路径没有写，而 `/ext/*` 的强制 CSP 会让脚本无法运行 | 补：“插件代码与 i18n 经 `/plugins/<扩展名>/<digest>/...` 提供，不在 `/ext` 之下（RFC 0003 §9.5）”；RFC 0001 §4.1 的 URL 表已同步 | 纠错或澄清。状态：已写入总体设计修订 2 |
| 22 | 4.9 A“工具预算” | 机制待定 | 改为“已启用的工具集映射为令牌的权限范围 `mcp:toolset:<扩展>.<工具集>`；内核提供 `matr.tools.search`；按 11.1 第 11 项的结果确认，不成立时改为目录搜索加按名调用（RFC 0003 §11.3）”（验证 11：不成立，按判定标准取目录搜索加按名调用，见 §17）（决定 E-3：目录搜索加按名调用定案）（补测后：B 的 `matr.tools.call` 五条都满足，RFC 0003 §11.3 按 B 定稿，补测 S3 与决定 S-2，见 §17；已写入总体设计修订 5） | 设计取舍 |
| 23 | 4.2（经 RFC 0001 §9.2） | 共用的 `console`、`mcp` impersonator 可以带任意值的 `extension` 附加信息 | 若采用 §8.7 候选 A，共用身份不得带 `extension` 键，回调只能走本扩展的那一对；RFC 0001 §9.2 已同步 | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：验证 5 已取候选 A，写入时去掉“若采用”的条件 |
| 24 | 4.9 A“扩展工具的执行约束”第 2 条 | 调用扩展服务的写工具没有防重放手段（没有 resourceVersion 可用） | 补：“读工具只能指向 GET 路由，写工具只能指向写方法的路由；写工具每次协议内确认，执行时带 `Idempotency-Key`，后端必须按它去重（RFC 0003 §11.2）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 25 | 4.10“包的清单与命名” | 一方扩展的交付形态待定 | 增加可选包 `extensions`（`matrspace-extensions-<平台版本>-<架构>`），系统扩展留在 `base`（RFC 0003 §12.4） | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）；1.5 第 7 条与第 9 节“安装”一行的可选包随之补上 `extensions` |
| 26 | 3.2 交付形态表后、11.5 | “阶段二起由 Installation 接管”，但阶段一没有任何约束，阶段一的安装方式可能让接管不可行 | 补：“阶段一起，将来会成为扩展的组件一律以 Helm release 安装：hub 侧 release 名等于未来的扩展名，成员集群侧为 `<扩展名>-cluster`，命名空间等于未来的扩展命名空间；CRD 以 server-side apply 安装；镜像引用与阶段二的改写结果逐字相同（RFC 0003 §12.3）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）；阶段一的实现照此遵守 |
| 27 | 4.1“URL 空间”的 `/apis` 白名单 | 没有写扩展的 CRD 组进入白名单时，hub 侧 impersonator 的授权怎样同步 | 补：“扩展在 hub 上声明的 CRD 组在 hub chart 就绪后加入白名单，hub 侧 `console` impersonator 的授权同步扩到这些组；`mcp` 只按 MCPAccessPolicy 与已批准的扩展读清单扩（RFC 0003 §5.5 第 10 步）。`*.ext.matrspace.com` 是权限点命名空间，不进白名单” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 28 | 4.7“宿主 API”四项 | 带 hub chart 的扩展可能依赖 hub 的 Kubernetes 版本 | 补第五项“hub 的 Kubernetes 版本范围（可选）”，并写明不声明内核版本号（RFC 0003 §3.4） | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 29 | 11.1 第 7 项“事先定下的判定标准” | “两条样式路的取舍标准开始前由 D 线写明”；宿主内部路由库的选型没有判定标准 | 以 RFC 0003 §17 验证 7 的样式取舍标准（含截图做法与“表达力不通过”的定义）为草案，交 D 线确认；“做什么”里加入 §17 列出的五个验证点，其中第 3 点即路由库的判定标准（RFC 0003 §9.6） | 纠错或澄清。状态：已写入总体设计修订 2 |
| 30 | 11.1 第 10 项 | 判定标准只有一句，仓库与镜像方式的范围不明；签名证书的代码签名用途没有测 | 按 RFC 0003 §17 验证 10 的矩阵与判定写明，另加代码签名用途一点 | 纠错或澄清。状态：已写入总体设计修订 2 |
| 31 | 11.1 第 5 项、第 11 项 | 本文的回调身份与工具集选用依赖它们 | 第 5 项“做什么”加入“回调身份（候选 A 的每扩展 impersonator）的附加信息钉值，以及按写明的基线、负载与测量点测规模”；第 11 项加入“扩充工具集的两条路径与 `insufficient_scope` 增量授权”（RFC 0003 §8.7、§11.3、§17） | 纠错或澄清。状态：已写入总体设计修订 2 |
| 32 | 第 12 节风险表 | 没有一行写扩展后端在申明权限内代用户写的风险 | 增加一行：“扩展后端在批准的权限内可以代任意用户写｜对租户命名空间的写列为高危项；以用户身份的写只能经回调；租户 CR 的跨命名空间引用只允许申明过的字段，并在准入时核对请求者的权限；外部安全评审覆盖（RFC 0003 §7.4、§7.7）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 33 | 4.7“生命周期对象”一段与“宿主 API”四项 | 宿主 API 不兼容即拒绝，例外只有成员集群的 Kubernetes 版本范围 | 改为“例外是成员集群的 Kubernetes 版本范围与 Bundle、agent 的契约版本：逐集群校验，不满足的集群跳过并在 Installation 状态里报告（RFC 0003 §3.4）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 34 | 4.7“插件 API 是版本化的” | 共享清单写“React、路由、设计系统”；弃用策略写“路由与设计系统的主版本升级，提供……别名垫片或兼容导出” | 共享清单改为“React、ReactDOM、SDK、设计系统”；弃用策略里的“路由”改为“SDK 的路由原语”（RFC 0003 §9.2、§9.6） | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 35 | 11.3 A 线阶段二、F 线阶段一与阶段二 | 只列了 `matrctl ext init` 与 `publish` | 写入：F 线阶段一，`matrctl ext mirror` 的最小形态（与“一条命令镜像全部制品”共用代码）；A 线阶段二，`build`、`permissions`、`verify`、`trust import`、`purge`；F 线阶段二，`mirror` 的完整形态（RFC 0003 §14.1）。供第 10 周重排估算 | 纠错或澄清。状态：已写入总体设计修订 2 |
| 36 | 4.7“APIRoute 的身份与授权”第 4 条、4.1 URL 空间 | 回调“回到网关的 `/apis` 与 `/clusters/{name}`”，没有限定入口 | 改为“经网关只在 hub 集群内可达的内部监听端口回到 `/apis` 与 `/clusters/{name}`，另须出示扩展工作负载的投射令牌；扩展身份凭据出现在对外入口上一律拒绝（RFC 0003 §8.6）”；4.1 的 URL 空间补这个端口；RFC 0001 §4.1 已写入 | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 37 | 4.7“信任级别”、4.10“信任锚与校验点” | “扩展签名者的信任根由平台管理员配置”；版本清单只列二进制、镜像、chart、离线软件源元数据 | 补：“一方扩展的信任根 `matrspace` 由 hub 引导流程预置（用 Helm 装的 hub 由 `matrctl hub prepare` 预置，见‘已有主机 provider 与集群生命周期’RFC，RFC 0004 §17.2），平台管理员可以停用或删除”；版本清单增列项目方的扩展签名公钥与一方扩展的保留名（RFC 0003 §3.8、§4.2） | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：4.10 的版本清单一句写全由它发布的各份名单 |
| 38 | 4.7 扩展点总表 | 比 RFC 0003 §13 的表少三行 | 增补：以用户身份回调（进程外，经网关的内部监听端口；开放，须申明回调范围）；集群模板组件（扩展包，经集群模板引用；开放）；扩展自带的准入策略（1.0 不开放） | 纠错或澄清。状态：已写入总体设计修订 2 |
| 39 | 4.7“信任级别”、4.9 A“边界” | 没有写已装扩展后来不再受信时怎样 | 补：“受信按当前的信任根判定。签名者被撤销或版本被撤销后，扩展按不受信处理：插件、APIRoute、回调、令牌交换、工具集一律失败即关闭，已打开的页面强制重新加载；工作负载与 CRD 保留，不自动卸载（RFC 0003 §4.7）。Catalog 可以撤销单个版本，可以设索引的最长有效时长（RFC 0003 §5.1）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 40 | 4.7“后端权限” | 至少满足的几条里，没有给“按设计就要集群管理员”的上游组件留出写法 | 补：“资源与动词的通配只允许在本扩展的组内。成员集群侧可以申明等同集群管理员，只给系统扩展与管理员明确允许的签名者，列为第一位的高危项；完整档的集群上不需要本地放行，受限档的纳管集群上另须成员集群管理员本地放行；hub 侧不允许，系统扩展的例外由内核版本清单逐项列出（RFC 0003 §7.2、§12.1）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 41 | 4.7“后端权限” | 只写了两侧共同的要求 | 补：“hub 侧另有一组更严的禁止项：Pod 安全只能是 `restricted`，额外命名空间、集群级对象与出站受限，等同特权的申明一律拒绝；webhook 与 APIService 按完整规格申明并由平台改写（RFC 0003 §7.2）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 42 | 3.2“单集群模式”、4.4“agent 在 hub 侧的权限契约” | 没有写 hub 这个集群作为扩展成员集群侧目标时怎样 | 补：“Installation 的集群选择器默认不选中 hub 这个集群；要选中须显式打开，成员集群侧的申明按 hub 侧的规则再核一遍；两侧的 release、命名空间与身份按侧区分（RFC 0003 §5.12，与 RFC 0002 一并确认）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：写在 3.2“单集群模式”一段之后与 4.7 的目标集群选择器一句之后，不写进 4.4 |
| 43 | 4.6 灾备“待 RFC 明确”的四种情况 | 没有扩展子系统 | 增补一种：“扩展的签名者撤销、版本撤销、工具集与插件的停用回退，目录的防回退记录回退。默认方向：扩展子系统暂停，按审计流逐项确认后放行（RFC 0003 §5.13）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 44 | 4.2 攻击路径表、4.7 | 没有写扩展能否自己向成员集群下发内容 | 补：“1.0 内扩展不能创建 Bundle；扩展的成员集群侧内容只随它的 agent chart 经 Installation 下发（RFC 0003 §8.9）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 45 | 4.6 证书与密钥清单 | 没有扩展子系统的证书 | 增加四行：扩展服务中间 CA、网关客户端证书、网关内部监听端口的服务证书、扩展后端与 webhook 的服务证书。扩展服务中间 CA 并进“agent、隧道与下发”RFC 的证书层级（根 CA 之下的中间 CA 之一），PKI 归档、换发与根 CA 的更换按那份 RFC；网关内部监听端口的服务证书同由扩展服务中间 CA 签发，列在那份 RFC 的证书清单里（RFC 0002 §4.3）；其余各行的签发者、有效期初值、轮换与告警按 RFC 0003 §8.2 的表。扩展后端的信任锚只有扩展服务中间 CA，不含平台根 CA（RFC 0003 §8.4）。10.3 的版本清单 API 随之报告它们的到期时间 | 纠错或澄清。状态：已写入总体设计修订 2（扩展子系统的三行与表后说明）；“网关内部监听端口的服务证书”一行与“扩展后端的信任锚只有扩展服务中间 CA”一句补写进修订 7（决定 H-3） |
| 46 | 4.7“APIRoute 的身份与授权”第 2 条 | 凭据“短期”，流式路由上会在请求处理中途过期 | 补：“流式路由上，凭据可以在流开着时经网关的内部监听端口续期，单枚有效期不变，流关闭即停止（RFC 0003 §8.3；RFC 0001 §6.5 已列为换发例外，待其评审）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）；RFC 0001 §17 第 18 条已接受这条续期例外，写入时与 RFC 0001 的换发例外并成一句 |
| 47 | 第 6 节“约定” | 没有写 `*.ext.matrspace.com` 的归属 | 补：“`<扩展名>.ext.matrspace.com` 是平台分配给各扩展的权限点命名空间，不对应 API，任何扩展都不能拥有其下的组（RFC 0003 §8.5）” | 纠错或澄清。状态：已写入总体设计修订 2 |
| 48 | 4.3“GPU 配额经 Kueue 落地” | 写了 Workspace 在每个集群对应一个 ClusterQueue、环境命名空间对应 LocalQueue，没有写由谁创建；租户应用身份写不了集群级对象 | 补：“ClusterQueue 这类集群级的租户对象不进租户内容，由算力套件扩展经它自己的安装身份或成员集群侧控制器落地；LocalQueue 这类命名空间级对象由扩展在元数据里声明并给出对象模板，由租户控制器随环境命名空间渲染（RFC 0003 §3.3，RFC 0001 §10.6，RFC 0002 §6.5）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3）：写入时补上按 hub 上 `WorkspaceQuota` 的份额落地、扩展不自己定额度；具体做法随算力套件的设计写定（跟进项） |
| 49 | 4.2 高危写操作的重新认证、4.7“后端权限” | 没有写扩展自带的 CRD 怎样进重新认证清单 | 补：“扩展在元数据里为自己在 hub 上的每个 CRD 声明风险等级（必填）与需要重新认证的（资源, 动词, 条件），由内核编译进重新认证清单；系统扩展的这部分以内核版本清单为准（RFC 0003 §7.2）” | 设计取舍。状态：已采纳，已写入总体设计修订 7（决定 H-3） |
| 50 | 4.7“后端权限” | 禁止项没有覆盖 Cluster API 的 Runtime Extension 注册，也没有写系统扩展怎样写内核 `ops` 组里的生命周期资源 | 补：“`runtime.cluster.x-k8s.io` 组的写只给系统扩展；`ops` 组的 CRD 一律由内核安装，系统扩展里的控制器对其中生命周期资源的写由内核版本清单逐项列为例外（RFC 0003 §7.2、§12.1）”。第 6 节“`ops.matrspace.com` 归内核”不变 | 纠错或澄清。状态：已写入总体设计修订 2 |
| 51 | 4.7“后端权限” | hub 侧扩展的权限申明可以点名放着凭据的平台命名空间 | 补：“hub 侧的命名空间级规则不得点名本扩展命名空间之外的任何 `matr-*`、`kube-*` 命名空间与 cert-manager 签发器所在的命名空间；受保护的命名空间名单由内核版本清单发布（RFC 0003 §7.2）” | 纠错或澄清。状态：已写入总体设计修订 2 |

**交其他 RFC 确认的改动**。下列各条是本文对另外三份 RFC 提出的改动或需要对方确认的假设。第 15 条起是跨文档核对之后新增的，第 30 条起是跨文档分歧的裁定（附录 E）之后新增的；各条按核对与裁定写，归属以第 1 节的分工为准。2026-12-06 起各条都已回应或已定，原先还开着的第 3、9 条按决定 H-4 定了。

| # | RFC | 章节 | 改动或假设 | 本文出处 |
|---|---|---|---|---|
| 1 | RFC 0001 | §4.1 URL 表与端点表、§3.2 通道表 | 已回应（可观测访问代理为 `/ext/-/observability/...`）。增加扩展身份凭据的签发方 `/oauth/ext`、`/oauth/ext/jwks`、续期端点 `/oauth/ext/renew`；增加网关的内部监听端口（只受理回调、令牌交换、续期与公钥集）；增加 `/plugins/...` 一行；可观测访问代理的路径由 RFC 0001 定，不与任何 `/ext/<扩展名>` 重叠 | §8.3、§8.6、§9.5；§19 第 17 条 |
| 2 | RFC 0001 | §6.1 线格式表 | 已回应。扩展身份凭据的 `iss` 改为 `<入口>/oauth/ext`。声明名沿用该表：原请求的凭据类别叫 `ocred`；另有 `sid`、`route`、`rep`、`ctx`（项目作用域带项目 UID）由本文定 | §8.3 |
| 3 | RFC 0001 | §6.5 换发例外表、§6.1 验证方矩阵 | 已回应；已定（决定 H-4）：RFC 0001 §17 第 18 条已接受这条续期例外，RFC 0001 §6.5 的两个换发例外定稿。令牌交换之外，另加一条换发例外：流式路由上的续期。以 RFC 0001 的结论为准，本文建议采纳 | §8.3 |
| 4 | RFC 0001 | §9.2 附加信息表 | 已回应。候选 A 下，共用的 `console`、`mcp` 身份的 `extension` 键改为“无” | §8.7（本节第 23 条） |
| 5 | RFC 0001 | §6.10 清单 | 已回应。“信任与代码”一行里待定的资源名写为 `trustroots` | §4.2、§15 |
| 6 | RFC 0001 | §12.3 hub 资源表 | 已回应。把“信任根配置”“看板定义、界面提示与列定义”两行的暂名换成 TrustRoot、FormHint、ColumnSet、Dashboard | §15 |
| 7 | RFC 0001 | §12.1 | 已回应。“hub 上的申明对象”落实为 Installation（它的已批准摘要覆盖 `mcpRead`）；成员集群侧随 `system.impersonation` 下发 | §11.4 |
| 8 | RFC 0002 | §6.2、§6.3 | 已回应（Bundle 的 `spec.secretsFrom[]`、BundleDeployment 的 `spec.secretRefs[]`）。BundleDeployment 的 spec 只带覆盖之后 values 的 Secret 引用与摘要；Bundle 的 `spec.helm.values` 只含非机密 values；Bundle 补 `secretsFrom` 字段：作为单独的 Secret 只下发给点名的集群，不经 `/apis`，mcp 通道读不到 | §5.4、§5.9 |
| 9 | RFC 0002 | §6.3、§7.3 | 已定（决定 H-4）：取 L，§4.4 的三条判定标准由两份 RFC 一并确认。第 1 条已由 RFC 0002 §6.3、§7.3 的写法满足；第 2、3 条作为实现要求，由 §16“成员集群侧本地编译与本地信任根”一行核对。原请求：§4.4 候选 L 的三条判定标准 | §4.4 |
| 10 | RFC 0002 | §7.1、§13.2、§15 | 已回应。成员集群侧安装身份 `matr-install-<名>` 与回调身份放在 `matr-system`，由 `matr-installer` 创建；hub 侧的安装身份在 `matr-ext-install`、回调身份在 `matr-ext-callback`，都不在 hub 的 `matr-system` | §5.12、§7.5、§8.7 |
| 11 | RFC 0002 | §12.1、§12.4、§12.6 | 已回应（放行项为 `Recovery.spec.extensions`）。合并后的重放与核对工具里加入扩展子系统的条目（§5.13 第 2、4 条）；`Recovery` 上为扩展子系统开一项放行；放行的唯一来源与它怎样送到各方写在一处 | §5.13 |
| 12 | RFC 0002 | §6.6 | 已回应。hub 这个集群默认不作为扩展成员集群侧的目标 | §5.12 |
| 13 | RFC 0004 | §17.2 第 7、8 步与“用 Helm 装在已有集群上的 hub”、§17.7 | 已回应。引导流程装集群生命周期组件时遵守 §12.3 的约束（按侧的 release 名、命名空间、CRD 注解、镜像引用）；预置 TrustRoot 与 Catalog `matrspace`；用 Helm 装的 hub 怎样做到同样的事 | §4.2、§12.1、§12.3 |
| 14 | RFC 0004 | §21 资源表后、§25 第 36 条 | 已回应（RFC 0004 §17.7）。`UpgradePlan`、`NodeMaintenance`、`EtcdBackupPolicy`、`EtcdRestore` 的 CRD 由内核安装，控制器留在系统扩展里；系统扩展对它们的写作为内核版本清单列出的例外。不改总体设计第 6 节 | §7.2、§12.1 |
| 15 | RFC 0001 | §9.1 网关权限表、§7.5 失守后果 | 已回应（RFC 0001 §9.1，裁定 U0001-4）：`tokenreviews` 的 create（§8.6）；`matr-platform` 里 Secret `matr-plugin-pull` 的 get，`resourceNames` 限定，不 list、不 watch（§9.5）。`matr-ext-callback` 里 `serviceaccounts/token` 的 create 按名字逐个绑定，由扩展控制器随回调身份创建 Role 与同名 RoleBinding `matr:gateway-token:<扩展名>`（§8.7；裁定 U0001-2，以 RFC 0001 为准）。失守后果另加“全部 hub 侧回调 impersonator 的授权”；网关对 `matr-ext-install` 没有权限 | §7.5、§8.6、§8.7、§9.5 |
| 16 | RFC 0001 | §14 命名空间表 | 已回应（RFC 0001 §14 的命名空间表及其表前说明）。平台命名空间定名 `matr-platform`；并入本文 §15 的命名空间表；受保护的命名空间名单集中在这里，由内核版本清单发布 | §7.2、§15 |
| 17 | RFC 0001 | §6.10 | 已回应（裁定 U0003-8）：RFC 0001 §6.10“新增 CRD 不漏进清单”已接受由 `crds[].risk` 与 `reauth[]` 编译的行（`high` 的给出 `reauth[]`，由扩展控制器写进准入策略的参数对象）；RFC 0004 提出的 provider 资源的行已并入 §6.10 的清单 | §7.2 |
| 18 | RFC 0001 | §6.4、§6.3、§6.5、§6.1 | 已回应。候选 A 下，权限范围词表加 `mcp:toolset:<扩展名>.<工具集名>` 一类，写明它在 `allowedScopes`、平台服务账号的 MCP 令牌与令牌交换里的取用；验证 11 的结论为 B 时撤回（验证 11：结论为 B，见 §17）（决定 E-3：不改路径，维持撤回） | §11.3 |
| 19 | RFC 0001 | §10.6（租户内容的渲染） | 已回应（RFC 0001 §10.6，裁定 U0001-5）。租户控制器按扩展元数据里 `tenantResources` 中 `render: true` 的种类渲染扩展对象；渲染的时机、每个环境命名空间生成几个对象、替换变量后的校验、在租户分片里的落点与字节预算、升级与删除由 RFC 0001 §10.6 定。对象模板 `template`（对象骨架与五个封闭变量）由本文 §3.3 定义 | §3.3 |
| 20 | RFC 0002 | §4.3、§4.7 | 已回应（私钥在 `matr-pki-ext`，cert-manager 集群级签发器，按 V-R8 核实）。扩展服务中间 CA 并进证书层级，作为根 CA 之下的第五个中间 CA：PKI 归档、`matrctl pki rotate`、根 CA 的三阶段更换与 `matrctl pki import` 都覆盖它；私钥所在的命名空间与签发器的形态由 RFC 0002 定 | §8.2 |
| 21 | RFC 0002 | §6.2 | 已回应（RFC 0002 §6.2 的 `spec.class` 一行，裁定 x-16；`spec.helm` 一行写明 `Extension` 类的合并规则以本文 §5.9 为准；`releaseName`、`namespace` 见 RFC 0002 §6.2、§6.3、§7.3，裁定 U0003-4）。阶段一内置的 `Component` 类 Bundle 中将来会成为扩展的，成员集群侧 release 名取 `<名>-cluster`、命名空间取 `matr-ext-<名>`；覆盖链补“平台注入、不可覆盖”的一层，或确认由 delivery 控制器最后合并；`Extension` 类的 `releaseName`、`namespace` 由 agent 从已验签的扩展名与元数据 `components` 推出，Bundle 里的值只作核对 | §5.4、§12.3 |
| 22 | RFC 0002 | §6.2、§6.3 | 已回应（§6.3 的“转交归属”、`spec.ownerRef`、条件 `OutsideUpgradeWindow`）。补：接管用的“只解除归属、不卸载”（或确认 `deletionPolicy: Orphan` 够用）；BundleDeployment 记 Installation 的 UID；逐集群“落在兼容窗口之外”的条件 | §5.4、§5.8、§5.11 |
| 23 | RFC 0002 | §7.1、§6.3 | 已回应。每扩展的回调身份由 `matr-installer` 创建；“模拟时可做什么”的上限从已验签的元数据本地编译，组清单与 MCP 清单随 `system.impersonation` 由 `matr-applier-system` 应用；`matr-agent` 取令牌的 `resourceNames` 随之增减；租户上限的扩展部分按 `tenantResources` 生成 | §3.3、§8.7 |
| 24 | RFC 0002 | §7.2、§7.3 | 已回应（`clusterAdmin` 的本地放行见 RFC 0002 §7.3“执行哪些限制”第 3 条；回调身份的一并授予见 §7.2 档位表的 `matr-installer` 一行与护栏 4；扩展的护栏见下）。受限档下：申明了 `clusterAdmin` 的扩展另须本地放行；每扩展的回调身份要成员集群管理员在安装 agent 时一并授予；扩展的护栏是“随 chart 安装的固定策略加一个按选择器匹配参数对象的绑定”，参数由 `matr-installer` 写，只能收紧。扩展的护栏一项：RFC 0002 §7.2 已按此改写（裁定 U0002-1）：受限档下任何应用身份对 ValidatingAdmissionPolicy 及其绑定都没有写权限，护栏 7 不再开例外；“每个 Installation 一个绑定、由 `matr-installer` 本地创建”降为退路，只在本文 §7.8 第 3 点实测不通过时启用，hub 与成员集群两侧同时退 | §7.2、§7.3、§7.8、§8.7 |
| 25 | RFC 0002 | §7.3 底线 | 已回应。申明了 `clusterAdmin` 的扩展在完整档上超出底线、不需要本地放行；`serviceaccounts/token` 的 create 在本扩展命名空间内允许，与本文 §7.2 的禁止项“为本扩展命名空间之外的 ServiceAccount 签发令牌”一致 | §7.2 |
| 26 | RFC 0002 | §6.3 `system.guards`、§7.2、§7.3 | 已回应。扩展命名空间 Pod 安全标签的放行主体：成员集群上是 `matr-installer`（§7.2 受限档策略表）。成员集群上的扩展命名空间由 `matr-installer` 创建：先写护栏参数对象，再创建扩展命名空间与 `extraNamespaces`，然后才创建安装身份与 RBAC；不带 `matrspace.com/owner`，带默认拒绝入站的 NetworkPolicy（RFC 0002 §7.3，裁定 U0003-5） | §7.3 |
| 27 | RFC 0004 | §17.7 | 已回应（拆成一个扩展 `cluster-lifecycle`；实例清单含未报废的主机；hub 侧例外表）。系统扩展的实例清单（本文建议至少含已入网的主机）、拆成几个扩展、权限例外清单（§12.1 的表列出了已知的种类） | §12.1、§12.2 |
| 28 | RFC 0004 | §1.2 分工表、§16、§18 | 已回应。存储驱动健康检查声明的格式归 RFC 0004 §18 的组件清单，不由本文承载；组件清单引用扩展包即可 | §13 |
| 29 | RFC 0004 | §24 第 13 条 | 已回应：`runtime.cluster.x-k8s.io` 组的写只给系统扩展 | §7.2 |
| 30 | RFC 0002 | §4.3 证书清单 | 已回应（RFC 0002 §4.3 的证书清单与“cert-manager 签发器的落点”已按此写）。按裁定 U0003-6 补一行“网关内部监听端口的服务证书”：扩展服务中间 CA 经 cert-manager 的集群级签发器签发，Certificate 由扩展控制器创建；90 天，剩 30 天时续签；Secret `matr-gateway-internal-tls` 在 `matr-gateway-certs`；主体备用名为内部 Service 的 DNS 名与 `*.<无头 Service>.<网关命名空间>.svc`。网关的客户端证书（Certificate `matr-ext-client`、Secret `matr-ext-client-tls`）同在 `matr-gateway-certs`（裁定 U0003-9）。两者网关本来就能读，不新增权限 | §8.2、§8.4 |
| 31 | RFC 0002 | §10.2 | 已回应（RFC 0002 §10.2 的“扩展可以把自己的类型加进清单”一条）。按裁定 U0002-5，扩展类型进 agent 常驻缓存清单的声明不放在 ColumnSet 里，改为引用本文元数据 `crds[].queryCache`；ColumnSet 的 `sortable`、`filterable` 只在类型位于缓存清单内时生效，不变 | §3.3、§10.3 |

---

## 附录 A：本文新核对的上游事实

调研记录与 RFC 0001 附录 A 里已有的事实，本文直接引用。下表是它们没有、本文为写这份 RFC 新核对的。全部于 2026-11-14 直接读取一手来源；版本类事实会过时，用于决策前请重新核对。第 20–29 条是第一轮评审之后新核对的；第 4 条在同一轮里按源码改写得更准确；第 30 条是跨文档核对时新核对的；第 16 条末句是 2026-12-06 为决定 T-3 补核的；第 31–35 条出自验证 7、验证 10 的报告（实测或读源码），2026-12-06 按决定 H-6 补入（§17 待评审第 14、21 条）。

| # | 事实 | 来源 |
|---|---|---|
| 1 | RBAC 在 API 层阻止提权，不依赖 RBAC 授权器是否启用：只有已持有某个角色的全部权限（同一作用域），或对 `roles`、`clusterroles` 有 `escalate` 动词，才能创建或修改它；只有已持有被引用角色的全部权限，或对该角色有 `bind` 动词，才能创建或修改绑定 | Kubernetes 文档 RBAC Authorization（kubernetes/website main，`content/en/docs/reference/access-authn-authz/rbac.md`，“Privilege escalation prevention and bootstrapping”一节） |
| 2 | `resourceNames` 不能限制顶层的 `create` 与 `deletecollection` 请求；空的 `resourceNames` 表示全部允许 | 同上 |
| 3 | 聚合 ClusterRole 按标签选择器合并其他 ClusterRole；Kubernetes 的默认角色 `admin`、`edit`、`view` 分别聚合带 `rbac.authorization.k8s.io/aggregate-to-admin`、`aggregate-to-edit`、`aggregate-to-view` 标签的 ClusterRole | 同上 |
| 4 | ClusterRole 的写入先看请求者能否提权：持有 `escalate`（或处于允许提权的上下文）时直接放行；否则先核对规则不提权，再在对象带 `aggregationRule`（且选择器非空）时要求请求者拥有全部权限（`*` 组、`*` 资源、`*` 动词与全部非资源地址），不满足即返回“must have cluster-admin privileges to use the aggregationRule”。修改时新旧对象任一带 `aggregationRule` 都做这项检查 | kubernetes/kubernetes release-1.36，`pkg/registry/rbac/clusterrole/policybased/storage.go`（`Create`、`Update`、`fullAuthority`） |
| 5 | Pod Security Admission 按命名空间标签 `pod-security.kubernetes.io/<模式>: <级别>` 生效，模式为 `enforce`、`audit`、`warn`，级别为 `privileged`、`baseline`、`restricted`；`enforce` 违规时 Pod 被拒绝 | Kubernetes 文档 Pod Security Admission（kubernetes/website main，`content/en/docs/concepts/security/pod-security-admission.md`） |
| 6 | OCI image-spec v1.1.1：image index 有可选的 `artifactType` 与 `subject`；描述符有可选的 `artifactType`，指向 image manifest 时取其 config 的媒体类型；manifest 的 config 为空描述符时必须设 `artifactType`；空描述符的媒体类型为 `application/vnd.oci.empty.v1+json` | opencontainers/image-spec v1.1.1，`image-index.md`、`descriptor.md`、`manifest.md` |
| 7 | OCI distribution-spec v1.1.1：Referrers API 返回 404 时客户端必须回退到 `<算法>-<digest>` 形式的标签；推送带 `subject` 的 manifest 时，仓库不支持 Referrers API 的由客户端维护该标签；列出标签的端点是 `/v2/<name>/tags/list`（可分页）；规范没有列出全部仓库的端点 | opencontainers/distribution-spec v1.1.1，`spec.md` |
| 8 | Helm v4.3.2 的 SDK：`Install` 默认 `ServerSideApply: true`；有 `SkipCRDs`、`TakeOwnership`、`PostRenderer` 字段；`PostRenderer` 是接口，方法为 `Run(*bytes.Buffer)`；`PostRenderStrategy` 默认 `combined`，把钩子与普通模板一起交给 post-renderer，注释写明 Helm 3 从不把钩子交给 post-renderer；识别已有对象的归属用注解 `meta.helm.sh/release-name`、`meta.helm.sh/release-namespace` 与标签 `app.kubernetes.io/managed-by: Helm`；`Configuration.Init` 接受 `RESTClientGetter`，默认存储驱动为 `secret`；chart 加载器 `pkg/chart/v2/loader.LoadArchive` 接受 `io.Reader`；OCI 媒体类型：config `application/vnd.cncf.helm.config.v1+json`、chart 层 `application/vnd.cncf.helm.chart.content.v1.tar+gzip`、来源证明层 `application/vnd.cncf.helm.chart.provenance.v1.prov` | helm/helm v4.3.2：`pkg/action/install.go`、`pkg/action/action.go`、`pkg/action/validate.go`、`pkg/postrenderer/postrenderer.go`、`pkg/chart/v2/loader/archive.go`、`pkg/registry/constants.go` |
| 9 | Helm 钩子类型含 `pre-install`、`post-install`、`pre-delete`、`pre-upgrade`、`test` 等；模板函数 `lookup` 在渲染时用 Helm 的连接配置查询运行中集群里的资源，与 API 交互出错（例如权限不足）时模板处理失败；`--dry-run`（客户端）时 Helm 不连 apiserver，`--dry-run=server` 才连 | helm/helm-www main：`docs/topics/charts_hooks.md`、`docs/chart_template_guide/functions_and_pipelines.mdx` |
| 10 | cosign v3.1.4：`sign --key` 支持私钥文件与多种 KMS 地址；`--tlog-upload=false` 已标为弃用，在默认的 `--use-signing-config` 下直接报错（`--tlog-upload=false is not supported with --signing-config or --use-signing-config`），不上传透明日志要用 `cosign signing-config create` 生成不含任何服务的 signing config，签名时以 `--signing-config` 传入（验证 10 实测）；`-r/--recursive` 用于多架构镜像；`--registry-referrers-mode` 取 `legacy` 或 `oci-1-1`；有 `--signing-config`、`--trusted-root` 与时间戳服务的选项。`verify` 支持 `--key`、`--trusted-root`、`--insecure-ignore-tlog`、`--allow-certificate-chain`（用于 v0.3 及以上的 bundle）、`--use-signed-timestamps` | sigstore/cosign v3.1.4，`doc/cosign_sign.md`、`doc/cosign_verify.md` |
| 11 | sigstore-go v1.4.0：创建验证器时必须指定时间来源之一，否则报错；`WithCurrentTime()` 不要求任何时间戳，注释写明主要用于使用长期代码签名证书的私有部署；`WithNoObserverTimestamps()` 只能用于公钥验证，且不能与其他时间选项并用；另有 `WithSignedTimestamps`、`WithTransparencyLog`、`WithObserverTimestamps`、`WithIntegratedTimestamps` 等要求时间戳或透明日志的选项；策略选项 `WithKey()` 要求以公钥而非证书签名；`root.NewTrustedPublicKeyMaterial` 与 `root.NewExpiringKey`（带有效期）用于构造公钥信任材料 | sigstore/sigstore-go v1.4.0，`pkg/verify/signed_entity.go`、`pkg/root/trusted_material.go` |
| 12 | OLM v1（operator-controller）：v1.11.0（2026-07-23）弃用 ClusterExtension 的 `spec.serviceAccount`，该字段被忽略；设计文档写明理由：能写 ClusterExtension 的用户可以引用任意命名空间里任意 ServiceAccount（含高权限的），这层模型增加使用成本却没有带来隔离；operator-controller 以自身的集群管理员身份执行，建议用 RBAC 与 ValidatingAdmissionPolicy 限制谁能写 ClusterExtension。另外：一个对象只能属于一个 ClusterExtension；CRD 升级前做兼容性检查，禁止改作用域、删除已存储的版本、新增必填字段、删字段、改字段类型、新增或修改或删除默认值、新增或收紧枚举、收紧数值与长度范围等；不自动安装缺失的依赖 | operator-framework/operator-controller v1.12.0：`api/v1/clusterextension_types.go`、`docs/project/olmv1_design_decisions.md`、`docs/concepts/single-owner-objects.md`、`docs/concepts/crd-upgrade-safety.md`；GitHub releases（v1.11.0 发布说明） |
| 13 | Flux：HelmRelease 的 `.spec.serviceAccountName` 指定协调时要模拟的 ServiceAccount；多租户锁定用控制器参数 `--default-service-account` 与 `--no-cross-namespace-refs=true` | fluxcd/helm-controller main，`docs/spec/v2/helmreleases.md`；fluxcd/website main，`content/en/flux/installation/configuration/multitenancy.md` |
| 14 | Perses 0.55.1（2026-11-02）：`Dashboard` 属于一个 `Project`；规格含 `display`、`datasources`（映射）、`variables`、`panels`（映射）、`layouts`、`duration`、`refreshInterval` 等，面板与查询以 `kind` 加 `spec` 的插件形式定义；README 写明数据模型“达到稳定点”，核心插件在 perses/plugins 仓库维护。perses-operator 0.6.1（2026-11-06）；其 main 分支的 CRD `PersesDashboard` 属于 `perses.dev` 组，版本 `v1alpha1` 与 `v1alpha2`（存储版本） | perses/perses v0.55.1：`docs/api/dashboard.md`、`README.md`；perses/perses-operator main：`config/crd/bases/perses.dev_persesdashboards.yaml`；两个仓库的 GitHub releases |
| 15 | Module Federation 的 `shared` 配置：`singleton` 只允许一个版本，版本不一致时加载较高的版本；`requiredVersion` 检查版本下限；`import: false` 时该共享模块不打包进产物，只用消费方提供的；导入路径以 `/` 结尾时做前缀匹配，否则只拦截与写法完全相同的导入，例如 `react-dom/client` 会被打包第二份 | module-federation/core main，`apps/website-new/docs/en/configure/shared.mdx` |
| 16 | MCP 2026-07-28：工具名建议 1–128 个字符，只用字母、数字、`_`、`-`、`.`，在一个服务端内唯一；客户端必须把工具注解视为不可信，除非来自受信的服务端；`tools/list` 的结果带 `ttlMs` 与 `cacheScope`；声明了 `listChanged` 的服务端向开了 `subscriptions/listen` 的客户端发送 `notifications/tools/list_changed`；未知工具返回错误。授权规范：运行期权限范围不足时服务端应返回 403 与 `WWW-Authenticate`（`error="insufficient_scope"`，带所需的 `scope`），并有增量授权流程，权限范围的累积由客户端负责。2026-12-06 补核（决定 T-3）：`tools/list` 返回的工具集合不得随连接变化，但可以随请求出示的授权变化，规范举的例子是只返回调用者被授予的权限范围允许的工具；服务端必须实施访问控制 | modelcontextprotocol.io：`specification/2026-07-28/server/tools.md`、`specification/2026-07-28/basic/authorization.md` |
| 17 | kubelet 投射的 ServiceAccount 令牌可以指定受众与有效期；令牌超过 TTL 的 80% 或超过 24 小时时由 kubelet 轮换；Pod 或 ServiceAccount 删除后令牌对 API 失效。TokenReview 的 spec 与 status 都有 `audiences` 字段 | Kubernetes 文档 Configure Service Accounts for Pods（kubernetes/website main，`configure-service-account.md`）；kubernetes/api release-1.36，`authentication/v1/types.go` |
| 18 | CRD 的 `additionalPrinterColumns` 每列有 `jsonPath`、`type`、`priority` 等字段；`priority` 为 0 的列在标准视图显示，大于 0 的只在宽视图显示 | Kubernetes 文档 Extend the Kubernetes API with CustomResourceDefinitions（kubernetes/website main，`custom-resource-definitions.md`） |
| 19 | go-jose v4.1.9（2026-11-05），Apache-2.0；`jwt` 包提供按受众等预期值校验声明的功能 | go-jose/go-jose：GitHub releases、`LICENSE`、v4.1.9 `jwt/validation.go` |
| 20 | sigstore-go v1.4.0：`WithNoObserverTimestamps()` 的注释写明不要求时间戳、也不用当前时间；在它下面参照时间的列表为空，公钥签名的有效期窗口（`ValidAtTime`）只对列表里的每个时间检查，所以不检查。`WithCurrentTime()` 把 `time.Now()` 加进参照时间，公钥的有效期窗口与证书链都按它检查；`Validate` 允许只指定 `WithCurrentTime()`，`WithNoObserverTimestamps()` 不能与任何其他时间选项并用。当前时间直接取自 `time.Now()`，没有注入别的时刻的选项 | sigstore/sigstore-go v1.4.0，`pkg/verify/signed_entity.go`（`WithCurrentTime`、`WithNoObserverTimestamps`、`Validate`、`VerifyObserverTimestamps`，以及公钥分支的 `ValidAtTime` 循环） |
| 21 | Helm v4.3.2：post-renderer 之后，`Install` 用 `KubeClient.Build` 把清单建成资源列表，构建器带 `NamespaceParam(...).DefaultNamespace()`，即给没有命名空间的对象补上客户端的命名空间；随后 `setMetadataVisitor` 给每个对象加标签 `app.kubernetes.io/managed-by: Helm` 与注解 `meta.helm.sh/release-name`、`meta.helm.sh/release-namespace`。存储驱动的命名空间取自 `Configuration.Init` 的 `namespace` 参数，与 `Install.Namespace` 分开。release 状态有 `pending-install`、`pending-upgrade`、`pending-rollback`，升级遇到上一个 release 处于这类状态即返回“another operation (install/upgrade/rollback) is in progress”，源码注释称之为悲观锁。Secret 存储驱动给 release 记录加标签 `owner: helm`。values schema 校验的加载器解析 `file`、`http`、`https`、`urn` 四种地址；`Install` 与 `Upgrade` 有 `SkipSchemaValidation` 字段 | helm/helm v4.3.2：`pkg/action/install.go`、`pkg/action/validate.go`、`pkg/kube/client.go`、`pkg/action/action.go`、`pkg/action/upgrade.go`、`pkg/release/common/status.go`、`pkg/storage/driver/secrets.go`、`pkg/chart/common/util/jsonschema.go` |
| 22 | Cluster API v1.14.4 core：`manager-role` 对 `addons`、`bootstrap`、`controlplane`、`infrastructure` 四个 `*.cluster.x-k8s.io` 组写 `resources: ['*']`（动词逐个列出）；在集群范围内对 `secrets` 有 create、delete、get、list、patch、update、watch；对自己的 CRD（`resourceNames` 列出）有 patch 与 update；对 `tokenreviews` 与 `subjectaccessreviews` 有 create。`aggregated-manager-role` 带 `aggregationRule`，选择器为标签 `cluster.x-k8s.io/aggregate-to-manager: "true"`；`manager_role_aggregation_patch.yaml` 给 `manager-role` 加这个标签，并把绑定指向聚合角色。CRD `clusters.cluster.x-k8s.io` 同时提供已废弃的 `v1beta1`（不是存储版本）与存储版本 `v1beta2`；`config/crd` 的补丁为各 CRD 启用 `conversion.strategy: Webhook`，服务指向 provider 自己的 webhook Service；默认的 kustomize 配置用 cert-manager 的 `inject-ca-from` 注解给 webhook 配置与 CRD 注入 CA | kubernetes-sigs/cluster-api v1.14.4：`core/config/rbac/role.yaml`、`core/config/rbac/aggregated_role.yaml`、`core/config/default/manager_role_aggregation_patch.yaml`、`core/config/default/kustomization.yaml`、`core/config/crd/kustomization.yaml`、`core/config/crd/patches/webhook_in_clusters.yaml`、`core/config/crd/bases/cluster.x-k8s.io_clusters.yaml` |
| 23 | Flux v2.10.0：ClusterRoleBinding `cluster-reconciler` 把 `cluster-admin` 绑给 `flux-system` 命名空间里的 `kustomize-controller` 与 `helm-controller`；ClusterRole `crd-controller` 对 Flux 的各个 `*.toolkit.fluxcd.io` 组与 `source.extensions.fluxcd.io` 写 `resources: ['*']`、`verbs: ['*']` | fluxcd/flux2 v2.10.0：`manifests/rbac/reconciler.yaml`、`manifests/rbac/controller.yaml` |
| 24 | `k8s.io/api` release-1.36 的 admissionregistration/v1：`ParamRef` 的 `selector` 匹配到多个参数对象时，全部用策略表达式求值，结果取与；`namespace` 留空且参数种类带命名空间时，取被准入对象所在的命名空间，这时绑定不得匹配集群级资源；`ValidatingAdmissionPolicyBinding` 的 spec 只有 `policyName`、`paramRef`、`matchResources`、`validationActions`，没有 `matchConditions`；策略的 `matchConditions` 可以经 `params` 读参数对象，任一为假即对该请求跳过策略；表达式可用 `object`、`oldObject`、`request` 与 `authorizer`（为请求的主体做授权检查）。webhook 的 `timeoutSeconds` 必须在 1 到 30 秒之间，默认 10 秒；`clientConfig` 有 `url` 与 `service` 两种。admission/v1 的 `AdmissionRequest` 带 `object`（请求里的对象）与 `oldObject`（更新与删除时的现有对象） | kubernetes/api release-1.36：`admissionregistration/v1/types.go`、`admission/v1/types.go` |
| 25 | APIService 的 spec 有 `service`、`group`、`version` 与 `insecureSkipTLSVerify` 等字段 | kubernetes/kube-aggregator release-1.36，`pkg/apis/apiregistration/v1/types.go` |
| 26 | NetworkPolicy 的对端（`NetworkPolicyPeer`）只有 `podSelector`、`namespaceSelector`、`ipBlock` 三个字段 | kubernetes/api release-1.36，`networking/v1/types.go` |
| 27 | RFC 8785《JSON Canonicalization Scheme (JCS)》，2020 年 6 月，Independent Submission，Informational：为哈希与签名定义 JSON 的规范化表示，基于 ECMAScript 对 JSON 基本类型的严格序列化 | rfc-editor.org，RFC 8785 正文 |
| 28 | SemVer 2.0.0：预发布与构建元数据的标识只能由 ASCII 字母数字与连字符组成（`[0-9A-Za-z-]`），即允许大写字母 | semver/semver，`semver.md` |
| 29 | ServiceAccount 准入插件按 Pod 所在的命名空间查找 `spec.serviceAccountName` 指的 ServiceAccount（`getServiceAccount(a.GetNamespace(), ...)`），即 Pod 只能使用同一命名空间里的 ServiceAccount。NetworkPolicy 之间不冲突、效果叠加：只要有一条策略放行，流量即被放行 | kubernetes/kubernetes release-1.36，`plugin/pkg/admission/serviceaccount/admission.go`；Kubernetes 文档 Network Policies（kubernetes/website main，`content/en/docs/concepts/services-networking/network-policies.md`） |
| 30 | Cluster API v1.14.4 core：Runtime Extension 的注册对象是 CRD `extensionconfigs.runtime.cluster.x-k8s.io`，组 `runtime.cluster.x-k8s.io`，kind `ExtensionConfig`，集群级；提供已废弃的 `v1alpha1` 与存储版本 `v1beta2`。钩子 API 的组是 `hooks.runtime.cluster.x-k8s.io`（调研 01） | kubernetes-sigs/cluster-api v1.14.4，`core/config/crd/bases/runtime.cluster.x-k8s.io_extensionconfigs.yaml`（2026-11-14 读取） |
| 31 | Module Federation 2.9.3 的构建清单 `mf-manifest.json` 只列声明为共享的模块：`import: false` 的共享项写空的 `version` 与 `assets`，带回退副本的写出版本与分块；没有声明共享的模块不出现在清单里 | 验证 7 [报告](../validations/07-plugin-contract.md) 第 5.7 节（实测，`@module-federation/rsbuild-plugin`、enhanced、runtime 2.9.3） |
| 32 | `@module-federation/sdk` 2.9.3：清单里的 `getPublicPath` 是一段字符串，运行时经 `new Function` 求值（`utils.js`），在 `script-src 'self'` 下被拦 | 验证 7 报告第 5.9 节（读源码，实测被拦） |
| 33 | `@module-federation/runtime-core` 2.9.3：单例的版本选择不替换已加载的版本。`loaded-first` 优先已加载的版本；`version-first` 从先登记的版本开始查找，当前选中的版本已加载时不再换成更高的版本。这一条限定第 15 条的“版本不一致时加载较高的版本”：宿主先加载时，插件的高版本副本只登记、不加载 | 验证 7 报告第 5.2 节（`dist/utils/share.cjs`，读源码，推断；宿主先加载五个共享模块的情形实测，宿主尚未加载的情形没有测） |
| 34 | monaco-editor 0.56（2026-07）改了包的 exports，公开的 `editor.createWebWorker` 只接受 `{ worker, host, keepIdleModels }`；monaco-yaml 5.5.1（2026-06）依赖的 monaco-worker-manager 2.0.1 仍传 `{ moduleId, label, createData }`，没有跟进，校验与补全都不工作 | 验证 7 报告第 5.1 节（实测，与 CSP 无关） |
| 35 | sigstore-go v1.4.0 的 `go.mod` 要求 Go 1.27.0；cosign v3.1.4 要求 Go 1.27 及以上 | 验证 10 [报告](../validations/10-oci-signing.md) 第 7 节 |

没有核对、正文里已标明要在验证或原型里确认的：Helm 动作中途被杀后 release 记录是否停在 `pending-*`（§5.14，附录 A 第 21 条只说明了状态与锁，没有测中断）；Helm 存储命名空间与 release 命名空间不同时整条路径是否正常（§7.5）；经 `hostPath` 型 PersistentVolume 挂进 Pod 能否避开 Pod 安全检查（§7.2：Pod Security Standards 只按 Pod 规格里的卷类型判断，已于 2026-12-06 对照文档核对，这一步本身没有实测）；hub 侧出站默认拒绝时放行 kube-apiserver 的写法随 CNI 而定（§7.3）；prometheus-operator 与 GPU Operator 的上游 RBAC 清单（§7.8 第 6 点）；Perses 数据模型的兼容承诺与迁移工具（§10.4）；一个绑定按选择器选中多个参数对象时，策略的 `matchConditions` 是否对每个参数对象各求一次、不属于该扩展的是否各自跳过（§7.3，按附录 A 第 24 条推断，§7.8 第 3 点）；cert-manager 签发器的形态与扩展服务中间 CA 私钥的存放（§8.2；RFC 0002 §4.3 的工作假设，按其 V-R8 核实）；§7.8 的其余各点。原列的“TanStack Router 这项选型本身未经调研”与“`additionalPrinterColumns` 支持的 JSONPath 子集”两项，2026-12-06 删去：前者不另调研（§9.6），后者由平台写定子集，不再依赖上游（§10.3；决定 H-7）。

原列在上一段、已由 2026-11-15 的验证回答的：Module Federation 2.x 的清单里能否读出共享模块是否打包了副本（§9.2）、TanStack Router 能否承载运行时注册的插件路由（§9.6）、插件的资源基路径能否在运行时注入（§9.5）、Perses 前端组件能否在 `script-src 'self'` 下嵌入控制台（§10.4），见验证 7；Harbor 与 distribution 对带 `artifactType` 的 index 与 referrer 的处理、zot 同步是否带走 referrer（§4.6）、sigstore-go 是否检查签名证书的代码签名用途（§4.2）、Helm 的仓库客户端按 digest 拉取 index 子项时是否核对 chart 名与仓库路径（§3.1，不核对），见验证 10；主流 MCP 客户端对增量授权的支持（§11.3：服务端回 403 时只有 Claude Code 自动增量授权并重试），见验证 11。结果汇总在 §17。

---

## 附录 B：示例

示例只为说明形状，字段名与写法以实现和验证结果为准。

### B.1 顶层 index

```json
{
  "schemaVersion": 2,
  "mediaType": "application/vnd.oci.image.index.v1+json",
  "artifactType": "application/vnd.matrspace.extension.v1",
  "manifests": [
    {
      "mediaType": "application/vnd.oci.image.manifest.v1+json",
      "digest": "sha256:1f…", "size": 412,
      "artifactType": "application/vnd.matrspace.extension.metadata.v1",
      "annotations": {"com.matrspace.extension.part": "metadata"}
    },
    {
      "mediaType": "application/vnd.oci.image.manifest.v1+json",
      "digest": "sha256:2a…", "size": 538,
      "artifactType": "application/vnd.cncf.helm.config.v1+json",
      "annotations": {"com.matrspace.extension.part": "hub-chart"}
    },
    {
      "mediaType": "application/vnd.oci.image.manifest.v1+json",
      "digest": "sha256:3b…", "size": 538,
      "artifactType": "application/vnd.cncf.helm.config.v1+json",
      "annotations": {"com.matrspace.extension.part": "agent-chart"}
    },
    {
      "mediaType": "application/vnd.oci.image.manifest.v1+json",
      "digest": "sha256:4c…", "size": 401,
      "artifactType": "application/vnd.matrspace.extension.ui.v1",
      "annotations": {"com.matrspace.extension.part": "ui"}
    },
    {
      "mediaType": "application/vnd.oci.image.manifest.v1+json",
      "digest": "sha256:5d…", "size": 409,
      "artifactType": "application/vnd.matrspace.extension.resources.v1",
      "annotations": {"com.matrspace.extension.part": "resources"}
    }
  ],
  "annotations": {
    "com.matrspace.extension.name": "widgets",
    "com.matrspace.extension.version": "0.6.0"
  }
}
```

签名是另一个 manifest，`subject` 指向这个 index，`artifactType` 为 `application/vnd.dev.sigstore.bundle.v0.3+json`。

### B.2 元数据 `extension.yaml`

```yaml
apiVersion: extension.matrspace.com/v1alpha1
kind: ExtensionManifest
name: widgets
version: 0.6.0
displayName: {zh-CN: 部件管理, en: Widgets}
description: {zh-CN: 管理 Widget 资源, en: Manage Widget resources}
publisher: {name: Example Corp, url: https://example.com}
license: Apache-2.0

host:
  pluginAPI: ">=0.6.0 <0.7.0"
  platformAPIs:
  - {group: tenant.matrspace.com, versions: [v1alpha1]}
  agentContract: ">=1.0.0 <2.0.0"
  kubernetes:
    cluster: ">=1.35.0 <1.39.0"

dependencies:
- {name: observability, version: ">=0.6.0 <0.7.0", side: cluster, optional: true, trustRoot: matrspace}

apiGroups: [widgets.example.com]
crds:
- name: widgets.widgets.example.com
  side: cluster
  onExisting: Fail
  queryCache: true               # 请求进 agent 的常驻缓存清单，B.7 的可排序列才生效（§3.3、§10.3）
- name: widgetpolicies.widgets.example.com
  side: hub
  onExisting: Fail
  risk: high                     # 落点含 hub 时必填（§7.2）
  reauth:
  - {resource: widgetpolicies, verbs: [update, patch], condition: {fieldsChanged: [/spec/enforcement]}}
  - {resource: widgetpolicies, verbs: [delete], condition: {always: true}}

tenantResources:                 # §3.3；RoleTemplate 的成员集群规则引用 widgets，所以列出
- {group: widgets.example.com, version: v1, kind: Widget, render: false, schemaDigest: "sha256:cc…"}

components:                      # release 名由平台按侧固定：hub 侧 widgets，成员集群侧 widgets-cluster（§5.12）
  hub:
    valuesSchema: charts/hub/values.schema.json
  cluster:
    valuesSchema: charts/agent/values.schema.json

permissions:
  hub:
    serviceAccounts:
    - name: widgets-api
      rules:
      - {apiGroups: [""], resources: [configmaps], verbs: [get, list, watch]}
      clusterRules:
      - {apiGroups: [widgets.example.com], resources: [widgetpolicies], verbs: [get, list, watch, update, patch]}
    podSecurity: restricted
    helmHooks: false
    egress:
    - {port: 5432, to: {cidr: 10.20.0.0/24}}      # widgets-db 的地址；hub 侧默认拒绝出站
  cluster:
    serviceAccounts:
    - name: widgets-controller
      rules:
      - {apiGroups: [coordination.k8s.io], resources: [leases], verbs: [get, create, update]}
      clusterRules:
      - {apiGroups: [widgets.example.com], resources: [widgets, widgets/status], verbs: [get, list, watch, update, patch]}
      - {apiGroups: [""], resources: [events], verbs: [create, patch]}
    podSecurity: restricted
    admissionWebhooks:
    - name: widgets-validate.widgets.example.com
      kind: validating
      rules:
      - {operations: [CREATE, UPDATE], apiGroups: [widgets.example.com], apiVersions: [v1], resources: [widgets], scope: Namespaced}
      failurePolicy: Fail
      timeoutSeconds: 5
      sideEffects: None
      clientConfig: {service: {name: widgets-webhook, port: 9443, path: /validate}}
    ingress:
    - {port: 8080, from: {namespaceSelector: {matchLabels: {matrspace.com/role: observability}}}}   # 指标抓取

callbacks:
  hub:
  - {apiGroup: tenant.matrspace.com, resources: [projects], verbs: [get, list]}
  cluster:
  - {apiGroup: widgets.example.com, resources: [widgets], verbs: [get, list, watch, create, update, patch, delete]}

mcpRead:
- {apiGroup: widgets.example.com, resources: [widgets]}

images:
- {ref: "registry.example.com/widgets/api:0.6.0", digest: "sha256:aa…", side: hub}
- {ref: "registry.example.com/widgets/controller:0.6.0", digest: "sha256:bb…", side: cluster}

externalState:
- name: widgets-db
  type: postgresql
  side: hub
  provision: userProvided
  required: true
  connection: {secretValue: matrspace.externalState.widgets-db.secretName}
  backup: 由用户负责

apiRoutes:
- name: summary
  path: /v1/clusters/{cluster}/summary
  methods: [GET]
  scope: cluster
  permission: {resource: summary, verb: get}
  backend: {service: widgets-api, port: 8443}
  mcp: true

ui: {enabled: true}
toolsets: [widgets.ops]
upgrade:
  from: ">=0.5.0 <0.6.0"
```

再给一个 `tenantResources` 里 `render: true` 的例子（§3.3 的对象模板）。下面是一个包装 Kueue 的扩展的元数据片段，组名 `queues.example.com` 为示意，其余字段从略。LocalQueue 随环境命名空间渲染，`spec.clusterQueue` 用 `$(workspace)` 拼出该企业空间在本集群的 ClusterQueue 名；ClusterQueue 是集群级对象，不进租户内容，由扩展自己落地（§3.3 末条），它的命名由扩展自己约定。

```yaml
apiGroups: [queues.example.com]
crds:
- {name: localqueues.kueue.x-k8s.io, side: cluster, onExisting: Fail}   # 本扩展 API 组之外的 CRD，另在 permissions 的 foreignCRDs 里申明
tenantResources:
- group: kueue.x-k8s.io
  version: v1beta2               # Kueue 自 v0.20.0 起只提供 v1beta2（调研 07）
  kind: LocalQueue
  render: true
  schemaDigest: "sha256:dd…"
  template:                      # 只能有 metadata.name、metadata.labels 与 spec；apiVersion、kind 取自上面三项
    metadata:
      name: default              # 总体设计 4.3 已定的做法（决定 H-7）：名为 default 的 LocalQueue 接收没带队列标签的负载
      labels:
        queues.example.com/project: "$(project)"     # 标签键只能以本扩展 apiGroups 里的组作前缀
    spec:
      clusterQueue: "ws-$(workspace)"                 # 字面替换；变量只有 workspace、project、environment、namespace、cluster 五个
```

### B.3 `TrustRoot` 与 `Catalog`

```yaml
apiVersion: extension.matrspace.com/v1alpha1
kind: TrustRoot
metadata:
  name: example-corp
spec:
  displayName: Example Corp 发布签名
  keys:
  - id: example-2026
    publicKey: |
      -----BEGIN PUBLIC KEY-----
      …
      -----END PUBLIC KEY-----
    notAfter: "2028-12-31T00:00:00Z"
  names: [widgets, example-*]      # 不写时取 example-corp-*
  allowClusterAdmin: false
  transparencyLog: Disabled
---
apiVersion: extension.matrspace.com/v1alpha1
kind: Catalog
metadata:
  name: example-corp
spec:
  source:
    registry: registry.internal.example
    prefix: vendors/example/extensions
    index: {repository: catalog, tag: index}
    caBundleRef: {name: internal-registry-ca}
    pullSecretRef: {name: internal-registry-pull}
  signers:
  - trustRoot: example-corp
  syncInterval: 10m
  maxIndexAge: 168h
  versionRetention: 10
```

### B.4 `Installation`

```yaml
apiVersion: extension.matrspace.com/v1alpha1
kind: Installation
metadata:
  name: widgets                    # 等于扩展名
spec:
  catalog: example-corp
  version: "0.6.0"
  upgradePolicy: {mode: Manual, minAge: 72h}
  values:
    api: {replicas: 2}
  valuesFrom:
  - {kind: Secret, name: widgets-db-conn, side: hub}      # Secret 只用于 hub 侧
  clusterSelector:
    matchLabels: {matrspace.com/env: prod}
  includeHubCluster: false
  clusterOverrides:
  - selector: {matchLabels: {matrspace.com/region: dc2}}
    values: {controller: {resources: {limits: {memory: 512Mi}}}}
  rollout: {maxUnavailable: "10%"}
  approvedPermissions: "ps1:sha256:7e…"
  ui: {enabled: true}
  toolsets:
  - {name: widgets.ops, enabled: true, approvedDigest: "ts1:sha256:9c…"}
  uninstall: {deleteCRDs: false}
```

### B.5 扩展身份凭据

```json
{
  "iss": "https://hub.example.internal/oauth/ext",
  "aud": "matr:ext:widgets",
  "sub": "matr:user:jane",
  "uid": "5f0c2f1e-8a3b-4d2e-b1c9-0a7e6d5c4b3a",
  "groups": ["matr:authenticated", "matr:cluster:prod-1:operator"],
  "chan": "console",
  "ocred": "session",
  "ctx": {"type": "cluster", "cluster": {"name": "prod-1", "id": "0d6b1c5e-2f0a-4c7e-9a51-6d1f0b7c3e42"}},
  "sid": "s-6f2c1a",
  "route": "summary",
  "jti": "req-01JCM9W4T7Q2X8K3",
  "rep": "gw-1",
  "ver": "0.6.0",
  "iat": 1794650000,
  "exp": 1794650060
}
```

JWT 头：`{"alg":"ES256","typ":"matr-ext+jwt","kid":"ext-2026-11"}`。回调时另带 `Matr-Workload-Token: <投射令牌>`，经网关内部监听端口发出。

`scope: project` 的路由上，`ctx` 形如 `{"type": "project", "workspace": "team-a", "project": {"name": "shop", "uid": "<项目 UID>"}}`；访问检查在 `matr-proj-<项目 UID>` 里做（§8.5）。

### B.6 `ToolSet`

```yaml
apiVersion: extension.matrspace.com/v1alpha1
kind: ToolSet
metadata:
  name: widgets.ops
  labels: {extension.matrspace.com/name: widgets}
spec:
  title: Widget 运维
  description: 查看 Widget 的状态，暂停或恢复它的调谐
  tools:
  - name: widgets.ops.list
    description: 列出一个命名空间里的 Widget 及其就绪状态
    access: read
    permission: {resource: widgets-view, verb: get}
    inputSchema:
      type: object
      properties: {cluster: {type: string}, namespace: {type: string}}
      required: [cluster, namespace]
    execute:
      kubernetes:
        operation: list
        resource: {group: widgets.example.com, version: v1, resource: widgets}
        namespaceArg: namespace
  - name: widgets.ops.pause
    description: 暂停或恢复一个 Widget 的调谐
    access: write
    permission: {resource: widgets-operate, verb: update}
    inputSchema:
      type: object
      properties:
        cluster: {type: string}
        namespace: {type: string}
        name: {type: string}
        paused: {type: boolean}
      required: [cluster, namespace, name, paused]
    execute:
      kubernetes:
        operation: patch
        resource: {group: widgets.example.com, version: v1, resource: widgets}
        namespaceArg: namespace
        nameArg: name
        patch:
          type: merge
          template: {spec: {paused: {$arg: paused}}}
  - name: widgets.ops.summary
    description: 返回一个集群里 Widget 的汇总
    access: read
    permission: {resource: summary, verb: get}
    inputSchema:
      type: object
      properties: {cluster: {type: string}}
      required: [cluster]
    execute:
      apiRoute:
        route: summary
        pathParams: {cluster: {$arg: cluster}}
```

### B.7 `FormHint` 与 `ColumnSet`

```yaml
apiVersion: extension.matrspace.com/v1alpha1
kind: FormHint
metadata:
  name: widgets.widget-v1
  labels: {extension.matrspace.com/name: widgets}
spec:
  target: {group: widgets.example.com, version: v1, kind: Widget}
  priority: 100
  steps:
  - id: basic
    title: widgets.form.basic
    fields:
    - {path: /spec/size, widget: select}
    - path: /spec/configRef
      widget: resourceRef
      options: {kinds: [{group: "", kind: ConfigMap}], sameNamespace: true}
  - id: advanced
    title: widgets.form.advanced
    collapsed: true
    fields:
    - {path: /spec/interval, widget: duration}
    - {path: /spec/paused, widget: switch}
  hidden: [/spec/internal]
---
apiVersion: extension.matrspace.com/v1alpha1
kind: ColumnSet
metadata:
  name: widgets.widgets-v1
  labels: {extension.matrspace.com/name: widgets}
spec:
  target: {group: widgets.example.com, version: v1, resource: widgets}
  columns:
  - {id: size, title: widgets.col.size, jsonPath: .spec.size, type: string, priority: 0, sortable: true, filterable: true}   # 生效的前提：B.2 里 widgets 置了 queryCache（§10.3）
  - {id: phase, title: widgets.col.phase, jsonPath: .status.phase, type: string, priority: 0, render: {kind: status}}
  - {id: config, title: widgets.col.config, jsonPath: .spec.configRef.name, type: string, priority: 1,
     render: {kind: link, to: {group: "", kind: ConfigMap}}}
```

### B.8 `Dashboard`

```yaml
apiVersion: extension.matrspace.com/v1alpha1
kind: Dashboard
metadata:
  name: widgets.cluster-overview
  labels: {extension.matrspace.com/name: widgets}
spec:
  scope: cluster
  title: widgets.dash.title
  placement:
  - {page: cluster-overview, order: 200}
  format: perses
  formatVersion: "0.55"
  perses:                       # Perses 的看板规格；datasources 必须为空，由平台注入 metrics 与 logs
    display: {name: Widgets}
    duration: 1h
    variables: []
    panels:
      reconciles:
        kind: Panel
        spec:
          display: {name: 每分钟调谐次数}
          plugin: {kind: TimeSeriesChart, spec: {}}
          queries:
          - kind: TimeSeriesQuery
            spec:
              plugin:
                kind: PrometheusTimeSeriesQuery
                spec:
                  datasource: {kind: PrometheusDatasource, name: metrics}
                  query: sum(rate(widgets_reconcile_total[1m]))
    layouts: []
```

面板与查询的插件种类、数据源引用的写法以钉住的 Perses 版本为准；这里只示意“外壳 + 内层”的关系。

### B.9 成员集群里每扩展 `mcp` impersonator 的规则（候选 A）

两个 ClusterRole 都绑定到 `matr-system` 里的 ServiceAccount `matr-impersonator-ext-widgets-mcp`（§5.12 的名字表），由 `matr-installer` 创建（§8.7）。hub 侧的那一对名为 `matr-hub-impersonator-ext-widgets-<通道>`，在 `matr-ext-callback` 里，规则的写法相同，除 §8.7 的两组平台固定规则外，“模拟时可做什么”只在 `/apis` 白名单组内。

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: matr:impersonator:ext:widgets:mcp:identity
rules:
- apiGroups: ["authentication.k8s.io"]
  resources: ["users"]
  verbs: ["impersonate:user-info"]
  resourceNames: ["matr:proxy"]        # 按 RFC 0001 §9.2 的 (u2)：只列一个占位名（原型用 matr:proxy，名字随实现写定；决定 D-2，hub 侧那一对同取，决定 H-7）
- apiGroups: ["authentication.k8s.io"]
  resources: ["uids"]
  verbs: ["impersonate:user-info"]
# (u2) 下真实用户所在的附加信息键 matrspace.com/user 的规则，细节随实现写定（RFC 0001 §9.2）
- apiGroups: ["authentication.k8s.io"]
  resources: ["groups"]
  verbs: ["impersonate:user-info"]
  resourceNames: ["matr:authenticated", "matr:cluster:prod-1:operator"]   # 与 RFC 0001 §9.2 相同，由 hub 编译
- apiGroups: ["authentication.k8s.io"]
  resources: ["userextras/matrspace.com/channel"]      # 键的写法已验证 5：userextras/<键> 加 resourceNames
  verbs: ["impersonate:user-info"]
  resourceNames: ["mcp"]
- apiGroups: ["authentication.k8s.io"]
  resources: ["userextras/matrspace.com/extension"]
  verbs: ["impersonate:user-info"]
  resourceNames: ["widgets"]                           # 只能是本扩展
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: matr:impersonator:ext:widgets:mcp:ceiling
rules:
# 回调范围（widgets 的 get/list/watch/create/update/patch/delete）与本集群 MCPAccessPolicy 清单（只读 widgets）的交集
- apiGroups: ["widgets.example.com"]
  resources: ["widgets"]
  verbs:
  - "impersonate-on:user-info:get"
  - "impersonate-on:user-info:list"
  - "impersonate-on:user-info:watch"
# 平台固定加入的两组（§8.7），不计入回调范围
- nonResourceURLs: ["/api", "/api/*", "/apis", "/apis/*", "/openapi", "/openapi/*", "/version"]
  verbs: ["impersonate-on:user-info:get"]
- apiGroups: ["authentication.k8s.io"]
  resources: ["selfsubjectreviews"]
  verbs: ["impersonate-on:user-info:create"]
- apiGroups: ["authorization.k8s.io"]
  resources: ["selfsubjectaccessreviews", "selfsubjectrulesreviews"]
  verbs: ["impersonate-on:user-info:create"]
```

hub 上让网关只为 `widgets` 的那一对取令牌的 Role（§8.7，裁定 U0001-2）。扩展控制器随回调身份创建它与同名 RoleBinding（主体为网关的 `matr-apiserver`），随回调身份一起删除：

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: matr:gateway-token:widgets
  namespace: matr-ext-callback
rules:
- apiGroups: [""]
  resources: ["serviceaccounts/token"]
  verbs: ["create"]
  resourceNames:
  - matr-hub-impersonator-ext-widgets-console
  - matr-hub-impersonator-ext-widgets-mcp
```

---

## 附录 C：评审意见与跨文档核对的处理

### C.1 第一轮评审意见

三位评审提出 45 条意见，全部采纳，其中几条按下表“调整”一栏改了做法。条目编号沿用评审意见的编号。

| 意见 | 处理 | 落在哪里 |
|---|---|---|
| 0003-fidelity-01 | 采纳：签名者撤销后，带用户身份的路径全部失败即关闭 | §4.7、§6.1、§11.2、§16；§19 第 39 条 |
| 0003-fidelity-02 | 采纳：1.0 删去 `delivery` 与“创建 Bundle”；日后开放的前提写进 §8.9 | §7.2、§7.4、§8.9；§19 第 44 条 |
| 0003-fidelity-03 | 采纳：`permission` 可省略，省略即只对平台管理员；未匹配返回 404 | §8.1、§8.5、§16 |
| 0003-fidelity-04 | 采纳：Q15 改为候选；写出候选 L 与 H、判定标准、另一结论的影响；前提另加“受限档”（RFC 0002 初稿 §7.3） | §2、§4.4、§5.4、§7.5、§17；§19 第 5 条 |
| 0003-fidelity-05 | 采纳：统一写“回调身份（工作假设为候选 A，待验证 5）”；§16 分候选写期望 | §5.4、§5.5、§5.8、§11.2、§15、§16、§17 |
| 0003-fidelity-06 | 采纳：凭据清单加三类，证书清单加三行；§8.2 给出初值；§3.3 写明 OAuthClient 的登记 | §3.3、§8.2；§19 第 6、45 条 |
| 0003-fidelity-07 | 采纳：Q23 改为候选；§9.6 写出判定标准与“未经调研”；4.7 的两句另列 | §2、§9.6、§17；§19 第 20、34 条 |
| 0003-fidelity-08 | 采纳。按 Helm v4.3.2 源码补了已知的两处改写（附录 A 第 21 条）；§7.8 改为带通过标准与退路的表 | §7.1、§7.3、§7.5、§7.8 |
| 0003-fidelity-09 | 采纳第二种：保留逐集群跳过，标明扩大了例外 | §3.4；§19 第 33 条 |
| 0003-fidelity-10 | 采纳第一种：`mirror` 的最小形态提前到阶段一、归 F 线 | §14.1、§17；§19 第 35 条 |
| 0003-fidelity-11 | 采纳：§19 补四条；RFC 0001 的端点表列入第二张表 | §8.3、§8.6、§4.2、§13；§19 第 36–38 条与第二张表第 1 条 |
| 0003-fidelity-12 | 采纳，取 `WithCurrentTime()` 一种；事实已按 v1.4.0 源码核对 | §4.1、§4.2、§4.5；附录 A 第 20 条 |
| 0003-fidelity-13 | 采纳，调整：RFC 0001 初稿 §12.1 现行文本已不用聚合标签，写的是“经 hub 上的申明对象、平铺编译”，本文与它一致，不是对 RFC 0001 的改动；本文原来的转引不准，已改正，并补了成员集群侧的落地 | §11.4；§19 第二张表第 7 条 |
| 0003-fidelity-14 | 采纳 | §7.2、§7.3、§8.5、§15；§19 第 47 条 |
| 0003-fidelity-15 | 采纳：改写为 RFC 0002、RFC 0004；作为前提的转引注明“按初稿” | 文首、全文 |
| 0003-security-01 | 采纳：默认排除 hub；按 hub 侧规则再核；按侧区分名字。`includeHubCluster` 不进摘要（摘要只描述包，§7.2），在审阅页展示，改动它要求重新认证 | §5.3、§5.12、§16；§19 第 42 条 |
| 0003-security-02 | 采纳；“等同特权”的推导按申明做，不依赖目标集群的命名空间标签 | §7.2、§7.3、§7.4、§16；§19 第 41 条 |
| 0003-security-03 | 采纳；资源通配只在本扩展组内允许，与 implementer-01 一致 | §7.2、§7.3、§7.4、§16；附录 A 第 24、25 条 |
| 0003-security-04 | 采纳，调整：`identity` 并进权限摘要，不另设 `spec.identity.approved`；删去 `mcp:toolset:*` | §3.3、§5.5、§5.6、§7.2、§11.1、§11.3、§16 |
| 0003-security-05 | 采纳：安装身份移出扩展命名空间；release 记录的工作假设是留在原处、靠准入策略保护，移出的做法并入 §7.8 | §5.12、§7.3、§7.5、§7.8、§16 |
| 0003-security-06 | 采纳；版本撤销另加 `action`，`Warn` 只告警、`Disable` 同签名者撤销 | §4.7、§5.1、§5.6、§16；§19 第 39 条 |
| 0003-security-07 | 采纳；代码签名用途怎样检查并入验证 10 | §3.5、§3.8、§4.2、§4.3、§12.3、§17 |
| 0003-security-08 | 采纳 | §5.1、§5.2、§4.5、§5.13；§19 第 43 条与第二张表第 11 条 |
| 0003-security-09 | 采纳：删去 `delivery`；`valuesFrom` 的 Secret 只用于 hub 侧，成员集群侧用 `secretsFrom` | §3.7、§5.3、§5.4、§5.9、§8.9 |
| 0003-security-10 | 采纳，与 implementer-07 的 `onExisting` 合并 | §5.8、§5.11、§7.3、§16 |
| 0003-security-11 | 采纳，与 implementer-09 合并为一个确定的算法 | §8.1、§8.4、§16 |
| 0003-security-12 | 采纳，调整：渲染核对的子进程不持有任何凭据；真正的 Helm 动作要连 apiserver，放在只持有安装身份令牌的子进程里。values schema 的外部引用已按源码核对（附录 A 第 21 条） | §3.2、§5.1、§8.1、§8.6、§16 |
| 0003-security-13 | 采纳，与 implementer-05 合并 | §5.5、§5.7、§5.8、§5.11、§5.14、§7.8、§16 |
| 0003-security-14 | 采纳，调整：agent 一侧只防篡改、不判定有效期；公钥型不读本地时钟；CA 型在 sigstore-go v1.4.0 里只能用本机时间，写明其后果 | §4.5、§5.7、§16 |
| 0003-security-15 | 采纳；VAP 的 `authorizer` 已有依据（RFC 0001 附录 A 第 9 条，本文附录 A 第 24 条），不再是未核实 | §3.3、§7.3、§7.4、§7.7、§14.1、§16 |
| 0003-implementer-01 | 采纳，调整：hub 侧不开放 `clusterAdmin`，系统扩展的 hub 侧例外由内核版本清单逐项列出；`aggregationRule` 由持有 `escalate` 的控制器代建（附录 A 第 4 条已按源码改写）；上游事实已核对 | §4.2、§7.1、§7.2、§7.8、§12.1、§16；附录 A 第 22、23 条 |
| 0003-implementer-02 | 采纳，与 security-09 合并 | §3.7、§5.4、§5.9、§16 |
| 0003-implementer-03 | 采纳；RFC 8785 已核对 | §3.3、§5.3、§5.5、§7.2、§16；附录 A 第 27 条 |
| 0003-implementer-04 | 采纳，调整：v1 的绑定没有 `matchConditions`，改为在策略的 `matchConditions` 里经 `params` 判断请求者；上游事实已核对 | §7.3、§7.6、§16；附录 A 第 24 条 |
| 0003-implementer-05 | 采纳 | §5.3、§5.5、§5.6、§5.7、§5.14、§16 |
| 0003-implementer-06 | 采纳，命名空间取 (b)，仅在 hub 这个集群上用 `matr-ext-<名>-cluster` | §5.4、§5.12、§12.3、§16 |
| 0003-implementer-07 | 采纳；版本删除规则另要求回滚目标在窗口内；上游事实已核对 | §5.6、§5.7、§7.3、§16；附录 A 第 22 条 |
| 0003-implementer-08 | 采纳 (b)，需 RFC 0001 确认，不接受时退回 (a)；多副本下按 `rep` 找到持有流的副本 | §8.3、§8.4、§8.6、§16、§17；§19 第 46 条与第二张表第 3 条 |
| 0003-implementer-09 | 采纳，与 security-11 合并 | §8.1、§16 |
| 0003-implementer-10 | 采纳；NetworkPolicy 对端的事实已核对；另规定 chart 里的 NetworkPolicy 不得放宽申明 | §7.2、§7.3、§8.2、§16；附录 A 第 26 条 |
| 0003-implementer-11 | 采纳 | §3.6、§12.3、§16 |
| 0003-implementer-12 | 采纳 | §8.7、§11.3、§17 |
| 0003-implementer-13 | 采纳：§16 改为按性质分组的验收表 | §16 |
| 0003-implementer-14 | 采纳：1.0 删去 `delivery`，矛盾消失；评审列的三条机制写成日后开放的前提 | §7.2、§8.9 |
| 0003-implementer-15 | 采纳；预发布标识限为小写；网关缓存与 publicPath 并入 | §3.8、§8.1、§9.5、§15、§17；附录 A 第 28 条 |

### C.2 跨文档核对

四份 RFC 做了一次跨文档核对，涉及本文的 21 个问题全部按裁定处理，没有驳回的。条目编号沿用核对记录的编号。要另外三份 RFC 改动或确认的，汇总在 §19 第二张表。

| 问题 | 处理 | 落在哪里 |
|---|---|---|
| x-02 PKI 层级 | 扩展服务中间 CA 并进 RFC 0002 的层级；恢复改为随 PKI 归档与备份集，换发改为 `matrctl pki rotate`；写明两张 `matr:gateway` 证书互不通用、后端以扩展服务中间 CA 为信任锚 | §8.2、§8.4；§19 第 6、45 条，第二张表第 20 条 |
| x-03 成员集群内 agent 的身份 | Pod 安全标签的放行主体改为两个应用身份与扩展控制器 | §7.3；第二张表第 26 条 |
| x-06 `/ext` 的项目作用域 | 项目范围在 `matr-proj-<项目 UID>` 里检查；`ctx` 带项目 UID | §8.3、§8.5、§16、B.5 |
| x-09 URL 空间 | 访问代理的路径改为引用 RFC 0001 | §19 第 17 条，第二张表第 1 条 |
| x-10 重新认证清单 | 补 `crds[].risk` 与 `reauth[]`，由内核编译；系统扩展按内核版本清单 | §3.3、§5.5、§5.8、§7.2、§16、B.2；§2 Q35；§19 第 49 条，第二张表第 17 条 |
| x-11 网关的权限 | hub 侧安装身份与回调身份分放 `matr-ext-install`、`matr-ext-callback`；网关只对后者有令牌权限 | §5.12、§7.5、§8.6、§8.7、§9.5；第二张表第 15 条 |
| x-12 平台命名空间的名字 | 逐处换成具体名字：`matr-platform`、`matr-delivery`、`matr-ext-install`、`matr-ext-callback` | §5.1、§5.3、§5.5、§5.9、§5.12、§5.14、§7.5、§8.7、§15 |
| x-13 敏感命名空间 | hub 侧不得点名本扩展之外的 `matr-*`、`kube-*` 与 cert-manager 签发器的命名空间；成员集群侧不得点名 `matr-system` | §7.2；§19 第 51 条 |
| x-14 声明名 | `cred` 改为 `ocred`；续期以 RFC 0001 的结论为准 | §8.3、§8.4、B.5；第二张表第 2、3 条 |
| x-15 回调的执行身份 | 成员集群侧由 `matr-installer` 创建，写明受限档的限制与规则来源 | §5.4、§7.5、§8.7、B.9；第二张表第 23、24 条 |
| x-16 Bundle 接口 | 名字与元数据的 digest 由 agent 推出；判定标准第 1 条改写；values 与机密来源改为 `matr-delivery`；写出 Installation 到 Bundle 的映射 | §4.4、§5.3、§5.4、§5.9；第二张表第 8、9、21、22 条 |
| x-17 安装身份的底线 | 受限档下 `clusterAdmin` 另须本地放行；RFC 0002 底线的两项写进成员集群侧禁止项 | §7.2、§7.5；§19 第 40 条，第二张表第 24、25 条 |
| x-18 租户内容里的扩展对象 | 元数据加 `tenantResources`；集群级的租户对象不进租户内容 | §3.3、§7.2、B.2；§2 Q36；§19 第 48 条，第二张表第 19、23 条 |
| x-20 hub 纪元 | 纪元取自 `HubEpoch`；放行写到 RFC 0002 在 `Recovery` 上开的那一项 | §5.13；第二张表第 11 条 |
| x-21 恢复流程 | 重放与核对并入 RFC 0002 的同一个工具；网关在维护模式之后才提供插件与路由 | §5.13、§16；第二张表第 11 条 |
| x-30 MCP 的权限范围 | 注明词表以 RFC 0001 为准 | §11.3、§17；第二张表第 18 条 |
| x-31 系统扩展 | 禁止项加 `runtime.cluster.x-k8s.io`；绑定主体与出站可由内核版本清单开例外；例外清单改为引用 RFC 0004 | §7.2、§7.3、§12.1；附录 A 第 30 条；第二张表第 13、27、29 条 |
| x-32 `ops` 组的 CRD | 由内核安装；系统扩展的写作为内核版本清单列出的例外 | §7.2、§12.1；§19 第 50 条，第二张表第 14 条 |
| x-33 受限档的准入策略 | 改为“随 chart 安装的固定策略加一个按选择器匹配参数对象的绑定”，参数由 `matr-installer` 写、只能收紧 | §5.5、§5.8、§7.3、§7.8、§16、§17；第二张表第 24 条 |
| cov-2 系统扩展能否卸载 | RFC 0004 §17.2、§17.7 写出后，§12.1–§12.3 改为直接引用，§2 Q11、Q12 改为已答 | §2、§12.1、§12.2、§12.3、§17；第二张表第 27 条 |
| cov-3 存储驱动健康检查 | 扩展点总表写明格式归 RFC 0004 §18 | §13；第二张表第 28 条 |

## 附录 E：跨文档分歧的裁定

跨文档核对之后，四份 RFC 之间仍有分歧，由仲裁者逐条裁定。涉及本文的 11 条全部按裁定修改，没有标为不同意的。本文的第一次跨文档核对记在附录 C.2，没有单列的附录 D。标“跨 RFC 的工作裁定”的五条另在 §18 第 23–27 条列为留给评审的问题，写明了备选。裁定 id 沿用仲裁记录的编号，括号里是并入它的条目。要另外三份 RFC 改动或确认的，汇总在 §19 第二张表。

| 裁定 | 处理 | 落在哪里 |
|---|---|---|
| U0001-2（并入 U0002-2、U0001-3、U0003-1） | 采纳；跨 RFC 的工作裁定，以 RFC 0001 为准。网关的 `serviceaccounts/token` create 逐个名字授予，不按命名空间放开：扩展控制器建回调身份时一并在 `matr-ext-callback` 里建 Role 与同名 RoleBinding `matr:gateway-token:<扩展名>`（`resourceNames` 为该扩展的两个 hub 回调 impersonator，主体为网关的 `matr-apiserver`），随回调身份一起删除。“命名空间只放这一类身份、只有扩展控制器能创建 ServiceAccount”保留为纵深防御；安装身份与回调身份分放两个命名空间改述为纵深防御。U0003-1 的其余几点已由现行 RFC 0001 改正，本文不需改动 | §5.4、§5.5 第 5 步、§5.8 第 4 步、§5.12 第 3 条、§7.5、§8.7、§15、§16“安装身份借用不到”、§17 验证 5、B.9；§18 第 23 条；§19 第 3 条，第二张表第 15 条 |
| U0001-4（并入 U0002-3、U0003-2） | 采纳。网关权限表归 RFC 0001 §9.1，由它补上 `hosts` 的读、入口证书 Secret 的 get 与 `matr-plugin-pull` 的 get；本文把 `tokenreviews` 与 `matr-plugin-pull` 两项标为已回应 | §9.5；§19 第二张表第 15 条 |
| U0001-5（并入 U0003-7） | 采纳；跨 RFC 的工作裁定。`render: true` 的项必须带对象模板 `template`（只能有 `metadata.name`、`metadata.labels`、`spec`；五个封闭变量按字面替换；替换后按 schema 校验；计入权限摘要），`render: false` 的不得带；渲染归 RFC 0001 §10.6 | §3.3、§7.2、§14.1、§16、B.2 末；§18 第 24 条；§19 第 48 条，第二张表第 19 条 |
| U0001-6 | 采纳。`matr-platform` 里的 ConfigMap 与 Secret（Catalog 的 CA 与拉取凭据、`matr-plugin-pull`）、`matr-delivery` 里 `valuesFrom` 与 `secretsFrom` 的来源只由平台管理员经本地 `matrctl` 与管理员 kubeconfig 写入，不经网关；各控制器只写自己管理的对象 | §5.1 Catalog 字段表、§5.9、§9.5、§15 命名空间表 |
| U0002-1（并入 U0003-3） | 采纳；跨 RFC 的工作裁定，取本文 §7.3 的写法。成员集群一侧删去“没有退路、运行期护栏不可用”，改为与 hub 一侧相同：§7.8 第 3 点实测不通过时退回每个 Installation 一个绑定，由 `matr-installer` 本地创建（RFC 0002 §7.2 护栏 7 的退路） | §7.3“准入策略的写法”、§7.8 第 3 点、§16、§17“不属于 11.1 的候选”；§18 第 25 条；§19 第二张表第 24 条 |
| U0002-5 | 采纳。元数据 `crds[]` 加布尔字段 `queryCache`（默认假，只能对落点含 `cluster` 的项置真，计入权限摘要）；ColumnSet 的 `sortable`、`filterable` 只对缓存清单内的类型与置了 `queryCache` 的本扩展类型生效 | §3.3、§7.2、§10.3、§14.1、§16、B.2、B.7；§19 第二张表第 31 条 |
| U0003-4 | 采纳。release 名与命名空间由 agent 从已验签的扩展名与元数据 `components` 推出，Bundle 里的值只作核对，引用改为 RFC 0002 §6.2、§6.3、§7.3 | §5.4“对 Bundle 的要求”第 4 条；§19 第二张表第 21 条 |
| U0003-5 | 采纳。成员集群上的扩展命名空间由 `matr-installer` 创建，顺序为护栏参数对象、命名空间、安装身份与 RBAC | §7.3 第三道“Pod 安全”、§15；§19 第二张表第 26 条 |
| U0003-6 | 采纳；跨 RFC 的工作裁定。`matr-ca` 只放扩展服务中间 CA，同时校验网关的客户端证书与内部监听端口的服务证书；证书表加“网关内部监听端口的服务证书”一行，改称四类 | §5.5 第 5 步、§8.2、§8.4、§16；§18 第 26 条；§19 第 6、45 条，第二张表第 30 条 |
| U0003-8 | 所报内容已在 RFC 0001 §6.10 解决，本文只把第二张表第 17 条标为已回应 | §19 第二张表第 17 条 |
| U0003-9（并入 U0004-7） | 采纳；跨 RFC 的工作裁定。保留名加 `install`、`callback`，扩展名不得以 `-cluster` 结尾，两个专用命名空间不改名；§7.7“做不到”加系统扩展例外的残余风险；网关客户端证书为 Certificate `matr-ext-client`、Secret `matr-ext-client-tls`，在 `matr-gateway-certs` | §3.8、§5.12 第 3 条、§7.7、§8.2、§12.1 例外种类表、§14.1、§15、§16；§18 第 27 条；§19 第二张表第 30 条 |
