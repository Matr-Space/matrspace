# 实现规格：查询下推 `/query` 的最小形态（v0.3.0，阶段一出口第 3 条的硬约束 4）

| | |
|---|---|
| 范围 | 计划缺口 G1（[`plan.md`](plan.md) §4，计划项 P3.5）：agent 的常驻缓存与 `/query/v1/...` 处理器、`matr-agent-cache` 身份、网关 `/query/v1/clusters/{c}/...` 路由、硬约束 4 的差分测试。出口标准第 3 条要求“4.1 的五条硬约束的回归测试通过”，对一条不存在的路径做测试没有意义；MCP 规格的 HC4-02 也等这条路径 |
| 依据 | 总体设计 3.4 第 3 步、4.1（查询下推、硬约束 4 与 5）、4.8；RFC 0001 §4.1、§5.4、§5.5、§5.6、§9.2、§11.2、§15（第 12、66 行）；RFC 0002 §7.1、§7.2、§9.1、§10、§13.1；决定 D-2、D-5、H-3、H-7、R-5；本目录的决定记录 K-7、K-9、K-12、K-13、K-16、K-59（[`decisions-2026-12-10-v0.3.md`](../../validations/decisions-2026-12-10-v0.3.md)） |
| 现状基线 | main `300fa6f`：`internal/agent/query` 只有接口与 `Noop`（处理器 501），`TestQueryMatchesClusters` 跳过；网关 `/query/` 挂在路由表上（`internal/gateway/routes.go`），处理器为空时 501；`internal/gateway/constraints.go` 硬约束 4、5 的说明与 TODO |
| 原型 | `spike/05-impersonation` 的 `spikes/05-impersonation/pkg/difftest/difftest.go`（访问检查“复刻”的差分测试，验证 5 第 5 节第 6 条，读请求域三轮 4,800 组全部一致）；同分支 `pkg/common/common.go` 的 `NewUpstream` |
| 读法 | “必须”= v0.3.0 出口必需；“推迟”= 列在 §11，带去向。本规格与 RFC 的出入逐条列在 §2，并在决定 K-59 里登记；RFC 原文不在这一轮改，注记见决定记录“待补到 RFC 的注记” |

---

## 0. 摘要

1. **只做控制台通道的列表查询**。agent 为一份固定清单（13 种资源，§5.1）常驻 informer 缓存；`/query` 只受理这些类型的 `list`（可带标签选择器、字段选择器、名字子串、排序与分页）。清单外的类型、按名字取单个对象、watch 一律返回 `409 UseAPIServer`，控制台改走 `/clusters/{c}/...`，由 apiserver 以用户本人的身份裁决（RFC 0002 §10.2 的透传）。`mcp` 通道的断言到 `/query` 一律 403：v0.3.0 的 MCP 工具不走 `/query`（MCP 规格 HC4-01），D-5 的上限复刻随 MCP 改走 `/query` 时实现（v0.6）。
2. **访问检查与 `/clusters` 是同一个判定**。对每个（动词, 组, 资源, 命名空间, 名字, 选择器），agent 以 `matr-agent-cache` 发两次 SubjectAccessReview：一次的主体是 `/clusters` 路径上被模拟的同一个身份（占位名 `matr:proxy`、过滤后的组加 `system:authenticated`、同一组附加信息，决定 D-2），一次的主体是本通道的成员侧 impersonator，动词 `impersonate-on:user-info:<动词>`；两者都允许才算允许。后一次对应 apiserver 在受限 impersonation 里做的上限检查：在非 hub 成员集群上 console 的上限就是用户本人的 RBAC（RFC 0001 §9.2），总是允许；在 `Hub` 类型的集群上上限被收窄（RFC 0002 §13.3），少了这一次 `/query` 就会比 `/clusters/<hub>` 多给。
3. **结果缓存按 RFC 0001 §5.4 第 3 点**：键含主体、组与附加信息的哈希、动词、组、资源、子资源、命名空间、名字与规范化后的两类选择器；允许 30 秒、拒绝 10 秒；缓存里任何一个 RBAC 对象变化即清空。
4. **跨命名空间的列表是过滤视图**（RFC 0001 §5.4 第 2 点）：先检查集群范围的 `list`；不允许时，候选命名空间取“带归属标签、且有一个 RoleBinding 的主体含断言里任一组”的那些，逐个检查，返回通过的；候选超过 500 个返回 `409 UseAPIServer`。
5. **回落只在可证明时给**：单个命名空间（或集群级类型）的无名字 `list` 被拒时，agent 用缓存里的 RBAC 找出这些组被授予的资源名，至多 10 个，按规则实际授予的动词探测：`get` 这个名字，和（或）带这个名字的 `list`（即 `fieldSelector=metadata.name=<n>`）；任一个允许才返回 `409 UseAPIServer`（原因 `NameOnly`），否则 403。这样“返回回落时 `/clusters` 上至少允许一种带名字的请求”恒成立；反过来，缓存里的 RBAC 能找到的名字只要有一个在 `/clusters` 上可按名字 `get` 或 `list`，就给回落，只有按名字 `list` 权限的用户不会得到 403。
6. **硬约束 5**：agent 的响应由类型化的结构编码；网关按自己的 schema 严格解析、校验、重新序列化，`Content-Type` 固定为 `application/json`，覆盖写入 `X-Content-Type-Options: nosniff` 与 `Content-Security-Policy: sandbox; default-src 'none'`，不透传 agent 的任何响应头；解析失败 502。
7. **审计**：agent 为每次查询写一条 `audit.k8s.io/v1` 事件（`auditID` = 请求 ID = 断言 `jti`），它发出的访问检查带同一个 `Audit-ID`；网关照常写自己的审计。
8. **差分测试**：移植 spike/05 的 `difftest`，分两层：L1 访问检查复刻（`query` 的判定 vs 经 agent impersonation 代理打到 apiserver 的真实请求，100% 一致）；L2 端到端三分判定（`/query` vs `/clusters`，RFC 0001 §5.4 测试一节的三种情况）。envtest 每次 CI，kind 每晚。
9. **退路**：P3.5 在检查点 3 前没有合入并通过时，`/query/v1/clusters/...` 对一切凭据 404，HC4 测试改为断言不存在绕开 apiserver 读成员集群对象的路径，RFC 0001 §15 第 12 行移到 v0.6，出口标准第 3 条记为“满足，HC4 路径缺席”（§10）。

---

## 1. 为什么在 v0.3.0、做多少

- 总体设计 11.3 B 线阶段一列了“查询下推”，11.6 的可裁剪清单里没有它；RFC 0001 §15 第 12 行（`/query` 与 `/clusters` 的差分测试）标 v0.3。
- 控制台在 v0.3.0 仍只用通用资源浏览器的路径 (a)（长连接规格 W13，`/clusters` 透传 Table 响应）；列表页改走 `/query` 的路径 (b) 推迟到 v0.6（长连接规格 §7）。所以本规格交付的是 API 与它的安全性质（硬约束 4、5 的回归测试），不改控制台。
- 最小形态的边界：只读、只 `list`、只控制台通道、只内置的 13 种类型、只内置列。每一处都按 RFC 的规则做，只是覆盖面小；出入见 §2。

---

## 2. 与 RFC、计划的出入（本规格的取舍）

| # | 出处 | RFC 或计划写的 | 本规格 | 理由 |
|---|---|---|---|---|
| Q1 | RFC 0002 §10.1 | 常驻缓存 23 种资源（有 Gateway API 时 25 种） | v0.3.0 缓存 13 种（§5.1）；清单外的类型按 §10.2 返回“不在缓存清单内” | 最小形态；其余类型走 `/clusters` 的 Table 响应，功能不缺，只缺排序与模糊搜索。RBAC 四种必须在：缓存失效与候选索引都靠它（RFC 0002 §10.5） |
| Q2 | 计划 §4 G1 | 清单含 `events`，不含 RBAC 对象 | 不含 `events`，含 RBAC 四种 | RFC 0002 §10.1 明文“events 不进清单”，§10.5 要求按缓存里的 RBAC 对象失效；计划写的是简写，定稿 RFC 优先（计划 §1 的规则） |
| Q3 | 计划 §4 G1 | 访问检查缓存键（组哈希, 通道, gvr, 命名空间），10 秒 | 按 RFC 0001 §5.4 第 3 点的完整键，允许 30 秒、拒绝 10 秒（初值），RBAC 变化清空 | 键里没有选择器时，只凭某个选择器得到的允许会被不带选择器的请求命中（RFC 原文点名的漏洞）；计划的写法是简写 |
| Q4 | 计划 §4 G1 | 网关路由 `…/{group}/{version}/{resource}?namespace=&sortBy=` | 路径按 RFC 0002 §10.3：`[namespaces/<ns>/]<组>/<版本>/<资源>`，核心组写 `core`；参数名 `sort` | 定稿 RFC 优先；与已有的路由测试（`internal/gateway/routes_test.go`）一致 |
| Q5 | RFC 0001 §5.4 第 1 点 | console 通道只检查用户本人 | 另查本通道成员侧 impersonator 的 `impersonate-on` 上限 | 见 §0 第 2 条：`Hub` 类型集群的 console 上限被收窄，只查用户会比 `/clusters/<hub>` 多给；非 hub 成员上这次检查恒允许，代价只是一次（可缓存的）访问检查。是更严，不是放宽 |
| Q6 | RFC 0001 §5.4 第 5 点 | mcp 通道另套上限复刻 | v0.3.0 不受理 mcp 通道（403 `ChannelNotServed`）；网关上 MCP 令牌投到 `/query` 本来就 401（凭据错投矩阵） | v0.3.0 没有 MCP 工具走 `/query`（MCP 规格 HC4-01）；不实现一条没有调用方的路径。MCP 规格的 HC4-02 随之改为“mcp 通道到不了 `/query`”，上限复刻在 MCP 改走 `/query` 时实现 |
| Q7 | RFC 0001 §5.4 第 2 点、RFC 0002 §10.5 | 候选命名空间：断言里的企业空间组、项目组在其中有**平台编译**的绑定 | 候选取“绑定主体含断言里任一组（含 `system:authenticated`）的任何 RoleBinding 所在、且带 `matrspace.com/owner` 标签”的命名空间 | 是 RFC 候选集的超集，候选仍逐个经访问检查。只认平台编译的绑定时，集群管理员手工给平台组建的 RoleBinding 会让“不少给”一条不成立 |
| Q8 | RFC 0001 §5.4 第 4 点 | 只有按资源名或选择器的权限时返回“回落” | 回落用 `409`，原因四种（§7.4）；`NameOnly` 只在探测到确有可读的名字时给，否则 403；只凭选择器授权（RBAC 之外的授权器）的用户，带上那个选择器直接得到结果，不带则 403 | RFC 测试一节第三种情况要求“返回回落时 `/clusters` 上至少允许一种带名字或带选择器的请求”；agent 枚举不了选择器授权，只能对名字做到可证明 |
| Q9 | RFC 0002 §10.3 | 字段选择器可用于投影里的任何字段；列由 `ColumnSet` 定义并在 agent 一侧求值 | v0.3.0 字段选择器只收 kube-apiserver 对该类型也支持的字段；列是编进 agent 的内置列（§5.5） | 差分测试要拿同一个请求比 `/clusters`；`ColumnSet` 的求值器随扩展框架（v0.6） |
| Q10 | RFC 0002 §10.3 | 响应 `columns`、`items`、`total`、`continue`、`cacheSyncedAt` | 另加 `scope`（`namespace`、`cluster`、`filtered`） | 过滤视图与 `/clusters` 上同形请求的语义不同（RFC 0001 §5.4 第 2 点），控制台要能告诉用户“只列出了你能看的命名空间” |
| Q11 | RFC 0002 §10.6 | 审计可写标准输出、文件或 OTLP；`verb` 为 `list` 或 `get` | 只写标准输出；只有 `list` | 最小形态 |
| Q12 | 计划 G4 | 过滤视图（命名空间、企业空间）在网关 `GET /query/v1/filters/...`，基于展开索引 | 不在本规格；网关的 `/query/v1/` 下 `filters/` 归 P2.8，`clusters/` 归本规格 | 两者读的数据不同：前者是 hub 上调用者自己的成员关系，后者是成员集群里的对象 |

---

## 3. 总体结构

```
浏览器 / API 客户端（会话或 PAT，console 通道）
   │  GET /query/v1/clusters/<c>/namespaces/<ns>/core/v1/pods?labelSelector=…&limit=50
   ▼
网关  过滤器链：请求 ID → 审计 → 硬约束 1 → 认证（PAT、会话） → 凭据规则 → 组展开与按目标裁剪
      → WithClusterResolution（名字 → 集群 ID）
      internal/gateway/query：只认已知参数、按规范顺序重建查询串；clusterproxy.sign() 签断言（console）
      → AgentTransport.RoundTripper(集群 ID)（本地隧道或远端隧道 + 内层 TLS）
   ▼
agent 端点 /query/v1/namespaces/<ns>/core/v1/pods?…   （单集群模式下在网关进程内，RFC 0002 §13.1）
   断言七项检查 + Audit-ID = jti；通道必须是 console；就绪门
   internal/agent/query：
     解析 → 是否在缓存清单 → 访问检查（两次 SAR，经结果缓存）→ 过滤视图 / 回落判定
     → 读常驻缓存、过滤、排序、分页 → 按内置列取值 → 类型化 JSON → 审计一条
   ▼                                         │ SubjectAccessReview（matr-agent-cache，带 Audit-ID）
网关  严格解析 + 校验 + 重新序列化            ▼
      强制响应头，不透传 agent 头           kube-apiserver（本集群）
   ▼
客户端
```

`internal/agent/query` 不导入 `internal/agent/apply`，不持有任何应用身份或 impersonator 的客户端，只有 `matr-agent-cache` 一个客户端（`hack/verify-agent-clients.sh`，多集群规格 §7.1）。

---

## 4. 身份 `matr-agent-cache` 与它的权限

RFC 0002 §7.1 的身份表：查询缓存与访问检查。计划决定 K-13 写“v0.3.0 不建 `matr-agent-cache`，除非 P3.5 加上”，本规格加上。

### 4.1 成员集群（Managed、SelfBuilt，完整档）

| 对象 | 内容 |
|---|---|
| ServiceAccount | `matr-system/matr-agent-cache` |
| ClusterRole `matr:agent:cache` | 核心组 `pods`、`services`、`configmaps`、`namespaces`：`list`、`watch`；`apps` 组 `deployments`、`statefulsets`、`daemonsets`、`replicasets`：`list`、`watch`；`batch` 组 `jobs`：`list`、`watch`；`rbac.authorization.k8s.io` 组 `roles`、`rolebindings`、`clusterroles`、`clusterrolebindings`：`list`、`watch`；`authorization.k8s.io` 组 `subjectaccessreviews`：`create`。没有 `get`，没有通配，没有 `secrets`，没有任何写动词 |
| ClusterRoleBinding `matr:agent:cache` | → `matr-system/matr-agent-cache` |
| `matr-agent` 取令牌的 Role | `serviceaccounts/token` `create` 的 `resourceNames` 加 `matr-agent-cache`（租户规格 §8.5 已列） |
| 令牌 | TokenRequest，600 秒，`boundObjectRef` 指向同命名空间的 Secret `matr-agent-identity`（与 M1 令牌同法，多集群规格 C10；同命名空间，决定 R-5 的限制不适用）：agent 被注销、身份 Secret 被删时令牌随之失效 |

产出：安装渲染器 `internal/agent/install/query_rbac.go` 与 chart 模板 `charts/matr-agent/templates/query-cache-rbac.yaml`，两者经 P2.5 的 `hack/verify-agent-manifests.sh` 比对一致。

### 4.2 hub（`Hub` 类型的集群，进程内 agent 在网关里）

| 对象 | 内容 |
|---|---|
| ServiceAccount | hub 的 `matr-system/matr-agent-cache` |
| ClusterRole、ClusterRoleBinding | 同 4.1，chart 模板 `charts/matrspace/templates/query-cache.yaml`（本项新建，K-58 的规则：新模板归建它的工作项） |
| 网关取令牌 | ClusterRole `matr:gateway-token:agent-cache`（`serviceaccounts/token` `create`，`resourceNames: [matr-agent-cache]`）与 `matr-system` 里的同名 RoleBinding → `matr-platform/matr-apiserver`；同一个模板文件 |
| 令牌 | 600 秒，不绑定对象：令牌在 `matr-system`、网关 Pod 在 `matr-platform`，跨命名空间绑不了（与 hub 上成员角色的 impersonator 同，决定 K-64） |

网关内存因此多了 hub 这个集群的查询缓存，RFC 0002 §13.1 已接受，计入“内核空载 ≤ 1 GiB”的测量（P4.3 性能行）。

### 4.3 静态与故障注入检查

- envtest：渲染出的 `matr:agent:cache` 规则恰为 4.1 的表（黄金文件），不含 `secrets`、`*`、`get` 与任何写动词。
- envtest 故障注入：用 `matr-agent-cache` 的令牌发 `create`、`patch`、`delete` 与 `get secrets`，apiserver 一律 403（RFC 0002 §16“成员集群内的身份划分”）。
- `hack/verify-agent-clients.sh`：`internal/agent/query` 不导入 `internal/agent/apply`，不引用 `matr-applier-*`、`matr-impersonator-*` 的令牌源。

---

## 5. agent 一侧（`internal/agent/query`）

### 5.1 常驻缓存的清单与投影

| API 组 | 资源 | 投影（informer 的 `TransformFunc`，进缓存之前做） |
|---|---|---|
| 核心 | `pods` | 元数据；`spec.nodeName`；容器与初始化容器的名字、镜像；`status.phase`、`status.conditions`、容器状态（就绪、重启次数、等待与终止原因）、`status.podIP`、`status.podIPs` |
| 核心 | `services` | 元数据；`spec.type`、`spec.clusterIP(s)`、`spec.ports`、`spec.selector`；`status.loadBalancer` |
| 核心 | `configmaps` | 元数据；`data` 与 `binaryData` 只保留键名（值置空） |
| 核心 | `namespaces` | 元数据；`status.phase` |
| `apps` | `deployments`、`statefulsets`、`daemonsets`、`replicasets` | 元数据；`spec.replicas`、`spec.selector`、Pod 模板里容器的名字与镜像；`status` 全部 |
| `batch` | `jobs` | 同上；另 `spec.completions`、`spec.parallelism` |
| `rbac.authorization.k8s.io` | `roles`、`rolebindings`、`clusterroles`、`clusterrolebindings` | 元数据；其余字段全量；也用于访问检查缓存的失效与候选索引 |

- 表里的“元数据”对每种类型都一样：`metadata` 去掉 `managedFields` 与注解 `kubectl.kubernetes.io/last-applied-configuration`，其余保留。那个注解存着 `kubectl apply` 时的整个对象，ConfigMap 的值也在里面；只对 Pod 去掉的话，用 `kubectl apply` 建的 ConfigMap 会把值经注解带进缓存，“只保留键名”就不成立，内存估算也偏小（2026-12-11 按复核修订）。
- 投影是内存手段，不是权限边界（RFC 0002 §10.1）：`matr-agent-cache` 对 configmaps 有完整的读权限，只是不把值放进缓存。用户文档写明。
- informer 用 client-go 的 `SharedInformerFactory`（类型化），`resyncPeriod` 0；watch 断开由 reflector 自己重连。
- `Cache.Synced()`：13 个 informer 全部 `HasSynced`。之前处理器返回 503 + `Retry-After: 2`。另外遵守 agent 的就绪门：重连后系统类与租户类处理完一轮之前，端点对 `/query` 返回 503（多集群规格 MC-10）。
- `cacheSyncedAt`：按类型记“首次同步完成或最近一次重新 list 完成”的时刻，响应里给被查类型的那个值。

### 5.2 候选索引

由缓存里的 Namespace 与 RoleBinding 增量维护：`组名 → {命名空间}`，只收带标签 `matrspace.com/owner` 的命名空间里、`subjects` 含 `kind: Group` 的 RoleBinding（取其组名）。Namespace 的标签变化与 RoleBinding 的增删改都触发对应条目重算。求候选时取断言里过滤后的组加 `system:authenticated` 的并集（§0 第 4 条，§2 Q7）。

### 5.3 访问检查（`AccessChecker`）

**主体**。与 `/clusters` 路径上 agent 发给 apiserver 的 impersonation 头完全相同，由同一个函数产出：P2.4 在 `internal/agent/impersonation` 导出 `Subject(c *assertion.Claims, f groupset.Filter) (Subject, error)`，返回 `{User, UID, Groups, Extra}`，并且它自己的 `setImpersonation` 也只从这个结构写头（P2.4 没有导出时，本项新建 `internal/agent/impersonation/subject.go`，只加文件不改已有文件）：

- `User`：`assertion.ProxyUser`（`matr:proxy`，决定 D-2）；`UID`：断言的 `uid`；
- `Groups`：断言里的组经 `groupset.Filter` 过滤（与“可模拟谁”的已下发清单求交集，K-13；超过硬上限 256 时两条路径都 403），SAR 里另加 `system:authenticated`（apiserver 对被模拟的非匿名用户会加上它；spike/05 的差分测试单独统计过这一项）；
- `Extra`：`matrspace.com/channel`、`credential`、`path=member`、`user`、`scope`，取值同 `setImpersonation`。

**属性**。把 `/query` 请求换写成等价的 `/api(s)/...` 列表请求（同一组、版本、资源、命名空间与两类选择器），交给共用的 `internal/requestinfo.Parse`（K-7）得出属性：带 `fieldSelector=metadata.name=<n>` 的 `list` 因此与 apiserver 一样得到名字 `<n>`。SAR 的 `resourceAttributes` 带 `labelSelector`、`fieldSelector` 的原始串（按选择器授权自 1.34 起 GA）。

**两次检查**（都以 `matr-agent-cache` 的身份创建 SubjectAccessReview，请求头带 `Audit-ID: <请求 ID>`）：

1. 用户：`spec.user/uid/groups/extra` 取上面的主体，动词取原动词。
2. 上限：`spec.user` = `system:serviceaccount:matr-system:matr-impersonator-console`，`groups` = `system:serviceaccounts`、`system:serviceaccounts:matr-system`、`system:authenticated`，动词 = `impersonate-on:user-info:<原动词>`，其余属性相同。

两者都 `allowed` 才算允许。“可模拟谁”的四类检查（`users`、`groups`、`uids`、`userextras/*`）不另发：用户名、附加信息的取值由断言校验与 RBAC 钉死，组经过同一个过滤器；L1 差分测试（§8.1）会发现任何偏差。

**结果缓存**（`sarcache.go`）：

- 键：`sha256` 覆盖规范编码的（主体用户名, UID, 排序后的组, 排序后的附加信息（含通道）, 动词, 组, 资源, 子资源, 命名空间, 名字, 规范化的标签选择器, 规范化的字段选择器）。用户检查与上限检查主体不同，自然分开。
- 时长：允许 30 秒、拒绝 10 秒（RFC 0001 §5.4 第 3 点的初值）；容量 10,000 项，LRU 淘汰。
- 失效：缓存里四种 RBAC 对象任何一次增、改、删（含聚合 ClusterRole 被控制器重算）都清空整个结果缓存。成员集群若另配了 RBAC 之外的授权器，变化观察不到，以时长为准；文档写明（RFC 0001 §11.1）。
- 访问检查请求失败（超时、5xx、令牌取不到）：不缓存，处理器 503 + `Retry-After: 5`。失败从不当作允许。

### 5.4 请求处理

1. **入口**（端点已做完断言七项检查与 `Audit-ID` = `jti`）：只受理 `GET`（其余 405）；通道不是 `console` → 403 `ChannelNotServed`；未就绪 → 503。
2. **解析**：路径 `/query/v1/[namespaces/<ns>/]<组>/<版本>/<资源>`，组 `core` 表示核心组；多出的路径段（按名字取对象、子资源）→ `409 UseAPIServer`（原因 `Unsupported`）；集群级类型带命名空间段 → 400。参数只收 `limit`（默认 50，1–500）、`continue`、`sort`、`labelSelector`、`fieldSelector`、`q`（名字子串，至多 253 字节）；有未知参数或 `watch` → 400。选择器按 `k8s.io/apimachinery` 的语法解析，解析失败 400。字段选择器的字段限 §5.5 表里该类型列出的几项（与 kube-apiserver 对该类型支持的一致），其余 400。
3. **清单外的类型**（含 `secrets`、`events` 与一切 CRD）→ `409 UseAPIServer`（原因 `NotCached`），不做访问检查（没有返回任何数据）。
4. **定范围与检查**：

| 请求 | 检查 | 允许 | 不允许 |
|---|---|---|---|
| 命名空间级类型，路径带命名空间 | `list`，该命名空间 | 返回该命名空间里的对象，`scope: namespace` | 回落判定（第 5 步） |
| 集群级类型（`namespaces`、`clusterroles`、`clusterrolebindings`） | `list`，命名空间为空 | 返回全部，`scope: cluster` | 回落判定（第 5 步） |
| 命名空间级类型，路径不带命名空间 | 先 `list`，命名空间为空 | 返回全部命名空间里的对象，`scope: cluster` | 过滤视图：取候选（§5.2）；超过 500 个 → `409 UseAPIServer`（`TooManyCandidates`）；否则对每个候选检查 `list`，返回通过的命名空间里的对象，`scope: filtered`（可以为空列表，200） |

5. **回落判定**：在缓存里找出“绑定到主体任一组（含 `system:authenticated`）的 Role/ClusterRole 中（命名空间级类型看该命名空间里的 RoleBinding 与全部 ClusterRoleBinding，集群级类型只看 ClusterRoleBinding），`apiGroups`、`resources` 覆盖本资源、动词含 `get` 或 `list`（或 `*`）、带 `resourceNames`”的规则，取这些名字（去重、排序），至多 10 个，每个名字记下给出它的规则授予的动词（`get`、`list` 或两者）。按记下的动词探测，每次都是 §5.3 的两次检查、经结果缓存：`get` → 动词 `get`、名字 n；`list` → 动词 `list`、名字 n，即 `requestinfo` 对 `list?fieldSelector=metadata.name=<n>` 得出的同一组属性（SAR 里带这个字段选择器）。只探测 `get` 不够：只有按名字 `list` 权限的用户在 `/clusters` 上 `list?fieldSelector=metadata.name=<n>` 能成功，`get` 却被拒。任一允许 → `409 UseAPIServer`（`NameOnly`），否则 403 `Forbidden`。响应里不带名字。
6. **过滤与排序**：在允许的范围内按标签选择器、字段选择器、`q`（不分大小写的名字子串）过滤；按 `sort`（列名，前缀 `-` 为降序；缺省 `name`，带命名空间的类型缺省为 `namespace,name`）排序，同值按（命名空间, 名字, UID）定序。`total` 是过滤后的精确条数。
7. **分页**：`continue` 是 base64url 编码的 JSON `{"v":1,"k":<最后一项的排序键>,"u":<最后一项的 UID>,"h":<除 limit、continue 外查询参数的哈希>}`；`h` 不符 → 400 `InvalidContinue`。令牌只编码位置，不带任何授权结果：每一页都重新做第 4、5 步（命中结果缓存）。缓存不是一致性快照，翻页期间的变化可能让某个对象出现两次或漏掉（RFC 0002 §10.3），文档写明。
8. **编码**：从投影后的对象按内置列取值，填进类型化的 `QueryResult`（§7.2），`encoding/json` 编码，`Content-Type: application/json`。

### 5.5 内置列与可用的字段选择器

所有类型都有 `name`（string）、`age`（date，取 `metadata.creationTimestamp`），命名空间级类型另有 `namespace`（string）。

| 资源 | 另外的列 | 字段选择器 |
|---|---|---|
| `pods` | `ready`（string，“就绪数/容器数”）、`status`（string，阶段或等待原因）、`restarts`（integer）、`node`（string）、`ip`（string） | `metadata.name`、`metadata.namespace`、`spec.nodeName`、`status.phase` |
| `deployments` | `ready`（string）、`upToDate`（integer）、`available`（integer） | `metadata.name`、`metadata.namespace` |
| `statefulsets` | `ready`（string） | 同上 |
| `daemonsets` | `desired`、`current`、`ready`、`available`（integer） | 同上 |
| `replicasets` | `desired`、`current`、`ready`（integer） | 同上 |
| `jobs` | `completions`（string，“成功数/期望数”）、`failed`（integer） | 同上 |
| `services` | `type`（string）、`clusterIP`（string）、`ports`（string） | 同上 |
| `configmaps` | `keys`（integer） | 同上 |
| `namespaces` | `status`（string） | `metadata.name`、`status.phase` |
| `roles`、`clusterroles` | `rules`（integer） | `metadata.name`（`roles` 另有 `metadata.namespace`） |
| `rolebindings`、`clusterrolebindings` | `role`（string，`<kind>/<name>`）、`subjects`（integer） | 同上 |

列名合 `^[a-z][A-Za-z0-9]{0,31}$`；类型只有 `string`、`integer`、`date`（RFC 3339，UTC）。

### 5.6 审计（RFC 0002 §10.6）

每个到达处理器的 `/query` 请求（含 403、409、400）写一行 JSON 到标准输出（logger 名 `query-audit`），结构为 `audit.k8s.io/v1` 的 `Event`：

| 字段 | 取值 |
|---|---|
| `level`、`stage` | `Metadata`、`ResponseComplete` |
| `auditID` | 请求 ID（= 断言 `jti` = `Audit-ID`） |
| `requestURI`、`verb` | agent 一侧的路径与查询串；`list` |
| `user` | 断言里的用户（`matrspace.com/user` 的值）、UID、过滤后的组；`extra` 带通道与凭据类别 |
| `objectRef` | `apiGroup`、`apiVersion`、`resource`、`namespace` |
| `responseStatus.code` | HTTP 状态码 |
| `annotations` | `query.matrspace.com/scope`；`query.matrspace.com/sar-cache`（`hit`、`miss`、`mixed`）；`query.matrspace.com/namespaces`（过滤视图时“允许 N、拒绝 M”，列出至多 20 个允许的命名空间）；`query.matrspace.com/fallback`（409 的原因）；`query.matrspace.com/items`（返回条数） |

agent 发出的访问检查带同一个 `Audit-ID`，成员集群开了 apiserver 审计时可按它关联；网关对同一请求另有一条审计。

---

## 6. 网关一侧（`internal/gateway/query`、`cmd/matr-apiserver/wire_query.go`）

1. **路由**：`/query/v1/clusters/{c}/...` 归本项（替换 P0.2 的 501 桩）；`/query/v1/filters/...` 归 P2.8（G4）；`/query/` 下其余路径 404。通道 `console`。
2. **过滤器链**：与 `/clusters` 相同的前段（请求 ID、崩溃恢复、审计、硬约束 1、`authn.Chain{PAT, Session}`、凭据规则、组展开与按目标裁剪、`WithClusterResolution`）。裁剪的目标是（集群 c, 命名空间或空, 资源），与同形的 `/clusters` 请求相同（K-10）。MCP 访问令牌 401（凭据错投矩阵，P3.6）。PAT：`read` 及以上都可；`cluster:<c>` 范围必须与 c 一致；`workspace:<w>` 范围按裁剪后的组生效。
3. **集群解析的闸门**：沿用 `/clusters` 的闸门（计划 §3.3 第 2 步），只去掉 `ImpersonationReady`：受限 impersonation 不可用时 `/query` 照常（RFC 0002 §7.2 候选一）。其余照旧，都在签断言之前判：Cluster 不存在 → 404；还没有 `spec.clusterID`，或在删除中（`deletionTimestamp` 非空）→ 503 + `Retry-After: 5`（现有 `clusterproxy` 已是这样）；`ClusterIDConflict=True` → 503。不能只看 agent 会话在不在：两个 Cluster 声明同一个 ID 时，机器面最多要 10 秒才关掉会话（多集群规格 MC-06），这段时间里 `/query/v1/clusters/A/...` 可能由占着这个 ID 的另一个集群的会话应答，那个集群的数据就会以 A 的名义返回，`cluster:A` 范围的 PAT 也会对它生效。拨号错误按 `/clusters` 的映射：没有会话 503 + `Retry-After: 5`，拨号失败 502。
4. **出站请求**：方法 `GET`；路径 `/query/v1/` 加网关解析过的 `[namespaces/<ns>/]<组>/<版本>/<资源>`（每段按 DNS 标签或 Kubernetes 名字规则校验，不合 400）；查询串只放已知参数、按固定顺序重新编码，不转发客户端原始查询串；请求头只经 `proxyhdr.Outbound`（`Accept: application/json`、`User-Agent`），另加断言头。断言由 `clusterproxy.sign()` 签发（console，`rth` 绑定方法、路径与空请求体，不带 `cmax`）；传输取 `AgentTransport.RoundTripper(集群 ID)`（K-9）。
5. **响应（硬约束 5，RFC 0001 §5.5 第 2、3 点）**：
   - 只读至多 8 MiB，超出 502 `BadAgentResponse`。
   - 状态码只认 200、400、403、409、503；其余 502。
   - 按状态码解析为 `QueryResult` 或 `QueryStatus`（§7），`DisallowUnknownFields`，再逐项校验：`apiVersion`、`kind` 完全相等；列至多 32 个、列名与类型合 §5.5；`items` 不多于请求的 `limit`；每项的 `cells` 数等于列数、类型与列一致；字符串是合法 UTF-8、每个至多 4,096 字节；`continue` 至多 1,024 字节、只含 base64url 字符；`total ≥ len(items)`；`cacheSyncedAt` 是 RFC 3339；`scope` 与原因取固定枚举；`message` 至多 1,024 字节。任何一项不合 → 502 `BadAgentResponse`，审计注明。
   - 用 `encoding/json` 从校验过的结构重新编码。响应头全部由网关写：`Content-Type: application/json`、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: sandbox; default-src 'none'`、`Cache-Control: no-store`；agent 的响应头一个不留（含 `Set-Cookie`、`Location`）；agent 返回 503 时网关自己写 `Retry-After: 2`。
6. **审计**：网关审计照常一行，注解里加集群 ID 与 agent 返回的状态。

---

## 7. 线格式

### 7.1 请求

```
GET /query/v1/clusters/<集群名>/[namespaces/<命名空间>/]<组|core>/<版本>/<资源>
    ?limit=50&continue=…&sort=-age&labelSelector=app%3Dweb&fieldSelector=spec.nodeName%3Dn1&q=web
```

agent 一侧去掉 `clusters/<集群名>`：`GET /query/v1/[namespaces/<命名空间>/]<组|core>/<版本>/<资源>?…`。

### 7.2 成功响应（200）

```json
{
  "apiVersion": "query.matrspace.com/v1alpha1",
  "kind": "QueryResult",
  "scope": "filtered",
  "columns": [
    {"name": "name", "type": "string"},
    {"name": "namespace", "type": "string"},
    {"name": "ready", "type": "string"},
    {"name": "status", "type": "string"},
    {"name": "restarts", "type": "integer"},
    {"name": "node", "type": "string"},
    {"name": "ip", "type": "string"},
    {"name": "age", "type": "date"}
  ],
  "items": [
    {
      "object": {"apiVersion": "v1", "kind": "Pod", "namespace": "shop-prod", "name": "web-7d9c-abcde", "uid": "6f1c…"},
      "resourceVersion": "48213",
      "cells": ["web-7d9c-abcde", "shop-prod", "1/1", "Running", 0, "node-1", "10.244.1.7", "2026-12-10T08:00:00Z"]
    }
  ],
  "total": 1,
  "continue": "",
  "cacheSyncedAt": "2026-12-10T08:05:12Z"
}
```

`query.matrspace.com/v1alpha1` 只是这份 JSON 的类型标记，不是 Kubernetes 的 API 组，不建 CRD。

### 7.3 状态响应（400、403、409、503）

```json
{"apiVersion": "query.matrspace.com/v1alpha1", "kind": "QueryStatus",
 "code": 409, "reason": "UseAPIServer", "cause": "NotCached", "message": "…"}
```

### 7.4 状态码

| 码 | `reason` | `cause` | 含义与控制台的处理 |
|---|---|---|---|
| 200 | — | — | 结果 |
| 400 | `BadRequest` | `InvalidPath`、`InvalidParameter`、`InvalidSelector`、`InvalidContinue` | 请求有误 |
| 403 | `Forbidden` | `AccessDenied`、`ChannelNotServed` | 拒绝；`/clusters` 上同一请求同样被拒 |
| 409 | `UseAPIServer` | `NotCached`、`NameOnly`、`TooManyCandidates`、`Unsupported` | 回落：改走 `/clusters/<c>/...`，由 apiserver 裁决 |
| 503 | `Unavailable` | `CacheNotSynced`、`AgentNotReady`、`AccessCheckFailed` | 带 `Retry-After` |
| 502 | `BadAgentResponse`（只由网关产生） | — | agent 的响应不合 schema |

网关在转发之前就拒绝的请求（认证失败 401，集群解析的闸门给的 404、503，§6 第 3 条）照 `/clusters` 的写法返回，不经 agent。

---

## 8. 测试

### 8.1 差分测试（`test/security/difftest`，移植 spike/05 `pkg/difftest`）

**沿用 spike 的部分**：资源池 `pool` 与随机规则 `randomRule`（含按资源名、子资源、`*/子资源`、通配）；用户规则 `userRules`（集群范围与命名空间内、绑定到用户名或组）；5 个聚合 ClusterRole；绑定到 `system:authenticated` 的公共规则；按选择器授权的测试 webhook（标签 `app=foo`、字段 `spec.nodeName=node-1`）；`Case` 记录、按类别计数、不一致明细、种子与参数写进结果文件；envtest 上补建 `default` ServiceAccount 的处理。

**相对 spike 的改动**：

1. 主体按决定 D-2：被模拟的用户名是占位名，真实用户在附加信息与 UID 里；组按 RFC 0001 §10.2 的形状生成（`matr:workspace:<ws>:<r>`、`matr:project:<ws>:<p>:<r>`、`matr:global:<r>`），另混入非平台组，检验两条路径同样被 `groupset.Filter` 去掉；`groupset` 的已下发清单与 console impersonator 的“可模拟谁”规则（占位名、这些组、`uids`、附加信息的键与取值，同 spike 的 `v05-diff-who`）由测试按生成的组写入。
2. 请求域取 `/query` 处理的请求：`list`（带命名空间、不带命名空间、集群级类型），带或不带标签选择器、`metadata.name` 字段选择器、Pod 的 `spec.nodeName`；类型取缓存清单，另以 10% 的比例混入清单外的类型（期望 `NotCached`）。
3. spike 的 mcp 一半（`diff-mcp-<k>` 允许清单）在 v0.3.0 不跑（§2 Q6），换成 console 上限的两种形态各跑一半：“成员”形态（上限为全部资源的八个 `impersonate-on` 动词）与“hub”形态（按 RFC 0002 §13.3 收窄：写只在环境命名空间，集群级只有非敏感资源的读）。
4. 环境：envtest 的 kube-apiserver 用 `--authorization-config`（结构化授权配置：Node、RBAC、指向测试 webhook 的 Webhook）启动；受限 impersonation 打开。

**L1：访问检查复刻**（envtest，每次 CI，1,200 组，固定种子 + 按日期轮换的种子，两者都打印）。对每组（RBAC, 主体, 请求）：

- 复刻：`query` 包的 `AccessChecker`（§5.3 的两次检查，不经结果缓存）；
- 真实：经 `internal/agent/impersonation` 的代理（同一个 `Subject` 产出的头）把同一个列表请求打到 apiserver，403 即拒绝；
- 要求 100% 一致。另记 spike 的几个计数（选择器、按名字的 list、`system:authenticated` 起作用的组数）以说明覆盖面。

**L2：端到端三分判定**（envtest 上网关与进程内 agent 经本地隧道相连，即单集群模式，每次 CI 500 组；kind 上对 `member-1` 的远端 agent 每晚 2,000 组，随机种子）。测试先在三个平台命名空间（带归属标签）与一个非平台命名空间里建对象（Pod 写好 `spec.nodeName`，envtest 没有调度器），等缓存追上（对比各类型的 `resourceVersion`），再对每组用同一个凭据（会话与 PAT 各半）发 `/query` 请求与等价的 `/clusters` 请求：

| `/query` 的结果 | 判定 |
|---|---|
| 200，`scope: namespace` 或 `cluster`（集群级类型） | `/clusters` 同一请求 200，对象的 UID 集合相同 |
| 200，`scope: cluster`（不带命名空间） | `/clusters` 的全命名空间列表 200，UID 集合相同 |
| 200，`scope: filtered` | 不多给：返回的每一项所在命名空间，`/clusters` 上该命名空间的同一列表 200 且含这一项。不少给：每个带归属标签、`/clusters` 上同一列表 200 的命名空间，其中的项全部在结果里 |
| 403 | `/clusters` 同一请求 403 |
| 409 `NameOnly` | `/clusters` 同一请求 403，且存在一个名字 n，`GET /clusters/.../<n>` 或 `GET /clusters/...?fieldSelector=metadata.name=<n>`（列表）为 200 |
| 409 `TooManyCandidates` | 候选数确实超过 500（专门的用例，建 501 个平台命名空间） |
| 409 `NotCached` | 类型不在清单内 |

缓存追不上导致的数据不一致（UID 集合不同而判定相同）在等待同步后重跑一次，仍不同即失败；授权结果的不一致不重跑。失败时把种子、参数与不一致的组写进结果文件（CI 的产物）。

### 8.2 固定用例（表驱动，envtest）

- 只有按资源名的 `get` 权限：`409 NameOnly`，`GET` 那个名字 200。只有按资源名的 `list` 权限：`409 NameOnly`，`list?fieldSelector=metadata.name=<n>` 200，`GET` 那个名字 403。规则里的名字都不可读时 403。
- 集群解析的闸门：两个 Cluster 声明同一 ID（`ClusterIDConflict=True`）→ 两者的 `/query` 都 503，不签断言；Cluster 在删除中 → 503；`ImpersonationReady=False` 而会话在 → 照常 200。
- 只凭选择器授权（webhook）：带那个选择器 200 且与 `/clusters` 相同；不带 403；带另一个选择器 403。
- RBAC 变化：允许 → 删绑定后下一次查询 403；拒绝 → 加绑定后下一次查询 200（等 informer 收到事件）；聚合 ClusterRole 的成员变化同样生效。
- 非 RBAC 授权器（webhook 翻转结果）：用可注入的时钟验证允许 30 秒、拒绝 10 秒后失效。
- 结果缓存的键：同一用户的会话与 `scope=read` 的 PAT（附加信息不同）不共用缓存项；带选择器得到的允许不被不带选择器的请求命中。
- 组：不在已下发清单里的组在两条路径上都被去掉；257 个组两条路径都 403。
- `mcp` 通道的断言 → 403 `ChannelNotServed`；网关上 MCP 令牌 → 401。
- `Hub` 形态：平台管理员列 `kube-system` 的 Pod，`/query` 与 `/clusters/<hub>` 结果一致。
- 清单外：`secrets`、`events`、一个 CRD → `409 NotCached`；`/clusters` 照旧由 apiserver 裁决。
- 就绪：缓存未同步 503；访问检查请求失败 503，且之后不留缓存项。
- 审计：每次查询恰好一条，`auditID` 等于请求 ID；SAR 请求带同一个 `Audit-ID`。

### 8.3 硬约束 5（`internal/gateway/query` 的单元测试；P3.6 的浏览器探针复用同一个假 agent）

假 agent 依次返回：`text/html` 页面；带脚本的 SVG；`Set-Cookie` 与 `Location`；与内容不符或缺失的 `Content-Type`；9 MiB 的响应；多出字段；单元格类型不符；非法 UTF-8；超长 `continue`；不在枚举里的状态码与原因。期望：502，或重新序列化后的 JSON 且带强制的响应头，任何 agent 头都不出现。

### 8.4 其他

- 解析：`FuzzParseQueryPath`（路径与参数），不 panic，不接受多余段。
- 投影（单元测试，表驱动）：每种类型投影后都没有 `managedFields` 与 `last-applied-configuration` 注解；一个带这个注解、`data` 与 `binaryData` 的 ConfigMap 投影后序列化，任何一个值都不出现（注解里的也算）。
- 性能（P4.3 的性能行）：kind 上 5,000 个 Pod、100 个命名空间时，agent 常驻内存与单次过滤视图（冷、热结果缓存）的 P99，记录在验证记录里，作为 RFC 0002 §10.1 两个斜率的第一批数据。

---

## 9. 工作项与文件

| ID | 内容 | 大小（人日） | 文件 |
|---|---|---|---|
| Q-W1 | 常驻缓存：13 个 informer、投影、候选索引、`Synced`、`cacheSyncedAt` | 4 | `internal/agent/query/{cache,projection,index}.go` |
| Q-W2 | 访问检查：主体（`impersonation.Subject`）、属性、两次 SAR、结果缓存与失效 | 3 | `internal/agent/query/{access,sarcache}.go`，必要时 `internal/agent/impersonation/subject.go`（新文件） |
| Q-W3 | 处理器：解析、范围、过滤视图、回落判定、内置列、排序分页、审计；替换 `Noop` | 3 | `internal/agent/query/{handler,protocol,columns,audit}.go`、`query.go` |
| Q-W4 | 网关路由、出站重建、严格解析与重新序列化、组装 | 2 | `internal/gateway/query/*`、`cmd/matr-apiserver/wire_query.go` |
| Q-W5 | 身份与 RBAC：渲染器、agent chart、hub chart 模板与网关取令牌的权限 | 1 | `internal/agent/install/query_rbac.go`、`charts/matr-agent/templates/query-cache-rbac.yaml`、`charts/matrspace/templates/query-cache.yaml` |
| Q-W6 | 测试：L1、L2、固定用例、硬约束 5 的假 agent、每晚 kind 接线 | 4 | `test/security/difftest/*`、`internal/agent/query/*_test.go`、`internal/gateway/query/*_test.go` |
| Q-W7 | 用户文档：过滤视图的语义、非平台命名空间不进过滤视图、投影不是权限边界、翻页的一致性 | 1 | 交 P4.4 写进官网（`website/docs/`），本项提供文字 |
| | 合计 | 18 | |

依赖：P2.2（`AgentTransport`、`clusterproxy.sign()`）、P2.4（`Subject`、`groupset.Filter`、断言校验）、P2.5（agent 安装渲染器与就绪门）、P0.3（`internal/requestinfo`、`proxyhdr`）、P2.8（`authn.Chain`、组裁剪）。chart 的共用文件不动；网关 Deployment 上没有新参数。

---

## 10. 退路（决定 K-59）

**触发**：检查点 3 时 P3.5 没有合入 main，或 L1、L2 没有在 CI 上连续三次通过。

**做法**：

1. 网关不挂 `/query/v1/clusters/`：对一切凭据（会话、PAT、MCP 令牌）返回 404（不是 501）；agent 端点的 `/query/` 同样 404，`internal/agent/query` 保持 `Noop`；不建 `matr-agent-cache`。
2. HC4 的回归测试（P3.6）改为断言：上面两处 404；agent 端点只挂 `/k8s/`、`/healthz`，`/k8s/` 只经 impersonation 转给 apiserver；没有别的包读成员集群对象再返回给用户（`hack/verify-agent-clients.sh` 加一项）。`/query/v1/filters/*`（G4）只返回 hub 上由调用者自己的成员关系算出的名字，有自己的测试，不受影响。
3. RFC 0001 §15 第 12 行移到 v0.6；出口标准第 3 条在发行说明里记为“满足，HC4 路径缺席”；另写一条带日期的决定。

---

## 11. 推迟到 v0.6

| 事项 | 依据 |
|---|---|
| `mcp` 通道走 `/query` 与它的上限复刻（决定 D-5） | RFC 0001 §5.4 第 5 点；MCP 规格 HC4-02 |
| RFC 0002 §10.1 其余 10 种类型（`persistentvolumeclaims`、`persistentvolumes`、`nodes`、`serviceaccounts`、`cronjobs`、`ingresses`、`networkpolicies`、`storageclasses`、`horizontalpodautoscalers`、`poddisruptionbudgets`）与 Gateway API 两种 | §2 Q1 |
| `ColumnSet` 定义的列与扩展的 `queryCache`、`system.cache` 下发 | RFC 0002 §10.2、§10.4；RFC 0003 §10.3 |
| 投影字段上的任意字段选择器、按名字取对象、watch | §2 Q9 |
| 跨集群搜索的扇出 | RFC 0001 §11.1 |
| 审计写文件与 OTLP | RFC 0002 §10.6 |
| 控制台列表页改走 `/query`（通用浏览器路径 (b)） | 长连接规格 §7 |

---

## 12. 风险

| 风险 | 影响 | 对策 |
|---|---|---|
| 过滤视图在冷缓存时对成员 apiserver 的访问检查较多（至多 2 + 2×500 次） | 成员 apiserver 负载；首次查询慢 | 结果缓存；候选上限 500；§8.4 测一次并记下来；超过时控制台改用按命名空间的视图 |
| `internal/requestinfo` 与 apiserver 对 `metadata.name` 字段选择器的处理不同 | 名字类授权判定偏差 | L1 覆盖带名字的 `list`；`requestinfo` 自带与 `k8s.io/apiserver` 的对照测试（P0.3） |
| `groupset.Filter` 在两条路径上不是同一个实例或版本 | 组集合不同，结果不同 | `Subject` 是唯一的入口；L1 与 L2 都经它 |
| informer 追不上导致 L2 偶发失败 | CI 抖动 | 比较前按 `resourceVersion` 等待；数据不一致重跑一次，授权不一致不重跑 |
| envtest 的结构化授权配置与 webhook | 测试环境搭不起来 | spike/05 在 envtest 上已跑通 webhook；不行时选择器用例只在 kind 上跑，并写进决定 |
| hub 的查询缓存占网关内存 | 内核空载预算 | 投影；P4.3 测量；必要时缩短 hub 上的清单（只影响 hub，写决定） |
