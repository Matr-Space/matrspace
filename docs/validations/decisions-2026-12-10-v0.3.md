# 负责人授权代定的决定：v0.3.0 的实施计划（2026-12-10）

负责人的授权照旧，原话都已记在之前的决定记录里：2026-12-07「全部需要我定的地方，全部按照呢推荐的最优方案定」（决定 H-12）；2026-12-09、12-10「持续推进到完整可部署发版，需要确认的全按你推荐的执行，不要让我中途提供任何资料」「推进到可完整发版项目官网+项目可一键部署脚本，中间需要我确认的全部按照推荐执行，先搞定x86的版本全套，不要问我提供资源」（[决定记录 2026-12-10](decisions-2026-12-10.md) 文首）。按这一授权，下面的决定由编排者按推荐定下，记作“负责人授权编排者按推荐代定”，不是团队评审。要负责人提供的事实或资源没有替负责人编造，列在“只能由负责人办的事”，不作决定。

**来源**：v0.3.0 的整合实施计划与五份子系统实现规格（[`docs/plans/v0.3.0/`](../plans/v0.3.0/README.md)），都在 main `17e93d2` 上只读写成；计划核对过规格引用的代码事实与 RFC 原文（计划 §1）。裁定的规则照计划 §1：定稿 RFC 的正文优先；RFC 没写的，取权限更小或更统一的做法；RFC 自身前后不一的，在这里写成带日期的决定。`/query` 的规格原来缺着（计划缺口 G1），本轮补写为 [`query.md`](../plans/v0.3.0/query.md)。

**编号**：前缀 K-，此前的决定记录没有用过。K-1–K-58 与计划 §2 的冲突编号 K1–K58 一一对应；K-59–K-68 依次是计划 §4 的缺口 G1–G10；K-69 是版本命名；K-70–K-103 是计划 §9 列的规格级决定；K-104 起是实施中复核补的决定，带日期，接在第四节末。引用写“决定 K-n”。RFC 0004 §6.2 的预检项 K-01–K-06 是两位数、不带“决定”二字，与这里的编号无关。

**效力**：

- 这些决定先于依赖它们的代码写下（决定 H-11“要改先写决定”）。RFC 与总体设计的正文这一轮不改，要补的地方列在文末“待补到 RFC 与总体设计的注记”，由计划项 P4.4 统一写进去，写时在各文文首状态格记日期。以前的决定记录原文不改：决定 R-4 里“断言 EdDSA”一项由 K-2 取代，以本记录为准。
- 批次 0 结束时冻结计划 §3 的共用接口（计划 §11 第 3 条）。之后要改的，先补一条带日期的决定修订本记录，再改代码。
- 计划或规格与本记录不一致时，以本记录为准；计划与单份规格不一致时，以计划为准。

**工具链**：Go 工具链 go1.27.5，go 指令 1.27.3，`GOTOOLCHAIN=local`，已在 main（`300fa6f`）。计划写的 go1.27.4 是写计划时的最新补丁；按决定 C-3 的跟进规则取实施时的最新补丁（K-1）。

---

## 一、跨规格冲突的裁定（K-1–K-58）

### 工具链、密码学与线格式（K-1–K-6）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-1 | Go 版本：三份规格各自升级，版本不同 | 一项做完（P0.1）：`go.mod`、`api/go.mod`、`go.work` 的 go 指令 1.27.3（remotedialer v0.6.2 要求，`go mod tidy` 也会升到它）；开发、CI、镜像与发版的工具链 go1.27.5，`GOTOOLCHAIN=local`。golangci-lint 随之升到 v2.15.0（v2.12.2 的发布包由 go1.26.2 构建，检查不了 go 1.27 的 module）。新依赖由第一个导入它的工作项加（K-58 后的合并规则）。供应链规格的 sigstore-go v1.3.0 退路不再需要。P0.1 的 `internal/timescale` 与 `mk/*.mk` 不在 `300fa6f` 里，仍归 P0.1 | 决定 C-3；总体设计 7.5；多集群规格 C1、MCP 规格 C7、供应链规格 C1 | 总体设计 7.5、10.4 与 13.1 第 36 项里的 go1.27.4（仓库里的 CI、`versions.env`、`hack/README.md` 已改） |
| K-2 | 断言算法：代码用 EdDSA（决定 R-4），RFC 写“一律 ES256” | 断言改为 ES256（P0.4），趁还没有远端 agent，没有兼容负担（v0.3 不承诺升级）。JOSE 头 `{"alg":"ES256","kid":"assertion-<hex12(sha256(SPKI))>","typ":"matr-assertion+jwt"}`；`matr-keys/matr-key-assertion` 改为 P-256 PKCS#8；agent 公钥集 `{"version":<毫秒>,"keys":[{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid","x","y"}]}`。只用标准库 `crypto/ecdsa`，断言路径仍不引入 JOSE 库。取代决定 R-4 的“断言 EdDSA”一项 | RFC 0001 §6.1、§7.1；MCP 规格 C1 | 无（代码向 RFC 对齐） |
| K-3 | 前缀 `mrt1.` 用了两次：多集群的恢复令牌与 MCP 的刷新令牌 | 刷新令牌保留 `mrt1.`（补测 S2 已验证）；恢复令牌改为 `mrc1.<集群>.<id10>.<secret43>`；join token 仍是 `mjt1.`。新文件 `internal/registration/token/doc.go` 列出全部前缀（`matr_pat_`、`mjt1.`、`mrc1.`、`mrt1.`），文档公布供密钥扫描用的正则 | 多集群规格 §6、MCP 规格 9.5 | RFC 0001 附录的凭据格式表；RFC 0002 §4.2、§4.6 |
| K-4 | `IssueClusterAssertion` 被三份规格三种改法 | 一个签名，P0.4 落地（计划 §3.1）：`IssueClusterAssertion(ctx, subject, groups expand.TargetGroups, audience, binding, o IssueOptions)`，`IssueOptions{MaxConnectionAge; MCP *assertion.MCPClaims; RequestID, DownstreamID}`。签出的断言超过 `--assertion-max-bytes`（65,536）时返回 `ErrAssertionTooLarge` | 长连接 W6、MCP W7、租户 T7 | 无 |
| K-5 | jws 校验用 `DisallowUnknownFields`，不查 `scope`、`mcp` 的取值 | P0.4：不认识的声明忽略，认识的声明类型与取值严格检查（MCP 规格 13.5 的清单）；同一项补升级请求 `rth` 的黄金向量（长连接规格 §3.2） | RFC 0001 §6.6；MCP 规格 C2 | 无（代码向 RFC 对齐） |
| K-6 | PAT 的格式 | 取租户规格的 `matr_pat_<id26>_<secret52>`（base32），与 RFC 的 `matr_pat_<标识>_<密文>` 相容 | RFC 0001 §6.1；租户规格 T8 | RFC 0001 附录的凭据格式表（写明长度） |

### 网关的请求路径（K-7–K-20）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-7 | 请求在三处各自解析 | `internal/requestinfo` 是唯一的解析器（P0.3）：租户的过滤器把 `requestinfo.Parse(...)` 的结果写进 `request.WithRequestInfo`；MCP 的写闸门调 `requestinfo.Parse`。`.golangci.yml` 的 depguard 只放 agent 导入 `internal/requestinfo` 与 `internal/proxyhdr` | 长连接 W1、租户 §11.5、MCP 13.6 | 无 |
| K-8 | 出站请求头：三份规格三种做法 | 各处都用 `internal/proxyhdr.Outbound`：`/apis` 的 hub 代理、MCP 的 hub 传输层、集群代理、agent 的 impersonation、M1 的机器 hub 代理（只放 `Accept`、`Accept-Encoding`、`Content-Type`、`User-Agent`）。“出站头集合等于白名单”的测试按路径各跑一次（P3.6） | RFC 0001 §5.1 第 3 点；长连接 W2、MCP 13.3、多集群 MC-06 | 无 |
| K-9 | 集群代理的传输抽象有三种 | 只留长连接规格 §3.4 的 `AgentTransport{BaseURL, RoundTripper, UpgradeRoundTripper}`。实现：`NewLocalAgentTransport(tunnel.Dialer)`；`inner.NewAgentTransport(pool)`（h2 按集群复用；升级请求新拨一条，内层 TLS 的 ALPN 只给 `http/1.1`）；`cmd/matr-apiserver/transports.go` 的选择器（hub 的 ID 走本地，其余走远端）。MCP 的 `Transport.For` 改为 `AgentTransport.RoundTripper` 之上的签名 RoundTripper；`/clusters` 与 MCP 共用 `clusterproxy.sign(ctx, id, tg, cluster, req, opts)`。多集群规格的 `TransportSelector` 不要 | RFC 0001 §5 首段“同一份转发代码”；多集群 MC-08、长连接 W4、MCP W7 | 无 |
| K-10 | hub 代理的签名有两种 | 一个签名（计划 §3.2）：`SetImpersonation(h, id, tg, path, mcp)`；组的裁剪在 `Transport.RoundTrip` 里逐个出站请求做，按出站请求的 RequestInfo 求目标，`/apis` 与 MCP 的 `_platform` 裁剪相同 | 租户 T7 §11.4、MCP 13.3 | 无 |
| K-11 | 长连接登记表在同一个包里定义了两次 | `internal/gateway/longconn` 归长连接规格，租户的 `Track` 不要。组变化的触发是 `wire_authn.go` 里接的 `expand.Index.Subscribe(func(gen))`：重算 `longconn.GroupsHash(index.Full(user))` 并 `CloseWhere(ErrGroupsChanged, …)`。`Entry` 加 `Credential` 与 `CredentialID`（会话 ID 或 PAT 标识），删 PAT 时以 `ErrSessionRevoked`（4003）关闭它的流。MCP 的 `subscriptions/listen` 流以 `Kind: "mcp-stream"`、`Cluster: "mcp"` 登记，撤销同样关闭它们 | 租户 T7、长连接 W3/W9 | 无 |
| K-12 | agent 的 impersonation 代理被四份规格改 | 单一负责项 P2.4，一次改完长连接 W5、多集群 MC-12、租户 T9、MCP W7 的要求 | 计划 §2.2 | 无 |
| K-13 | agent 一侧的组过滤有两种来源 | 接口 `internal/agent/groupset.Filter`，两个实现：远端 agent 用 `FromApplied`，读 `apply.AppliedImpersonationGroups(channel)`（最近一次应用的 `system.impersonation` 里该通道各分片 `resourceNames` 的并集），不要额外的 RBAC；网关进程内的 hub agent 用 `FromClusterRoleCache`（网关按标签选的 ClusterRole 缓存）。硬上限 256，超过先 403 再过滤。`matr-agent-cache` 只随 `/query`（P3.5，K-59）引入 | 多集群 MC-12、租户 T9 §8.4 | RFC 0002 §7.1 |
| K-14 | 自检实现了两次 | 只用 `internal/impcheck`（P2.4，六项访问检查）。远端 agent 以 `matr-agent` 的身份跑（`subjectaccessreviews create` 已在 `matr:agent:self`）；结果写新字段 `ClusterReport.status.capabilities.selfCheck[]`（P0.5a） | RFC 0001 §9.2 自检；多集群 MC-12、MCP W11 | RFC 0002 §8.2 |
| K-15 | `ImpersonationReady` 的原因与 Hub 的上报 | 原因按 RFC 0001 §14：`Constrained`、`ConstrainedUnavailable`、`FallbackConfirmed`、`Misconfigured`，alpha 的两个原因删去。`Hub` 类型同走上报管线：集群控制器在 `matr-cluster-<hub>` 建脚手架子集（RB `matr:controller-manager`、SA `matr-agent`、RB `matr:agent`、RB `matr:gateway-token:agent`、Lease `agent`、`ClusterReport report`）；网关进程内的 agent 以 `matr-cluster-<hub>/matr-agent` 的 M1 令牌跑 `report.Reporter` 与 `impersonation.Probe`。所有集群类型一条状态路径，MCP 的闸门读到真实原因 | RFC 0001 §9.3、§14；多集群 MC-04/12、MCP C9 | RFC 0002 §13.3 |
| K-16 | 自身端点（join/恢复令牌、PAT 的 `?owner=`、撤销）的访问检查主体 | 一个辅助函数 `internal/authz/selfsar.Check(ctx, id, tg, attrs)`：`user: matr:proxy`、目标命名空间的裁剪后组、与 impersonation 相同的附加信息；不缓存。与决定 D-2、H-7 一致：hub 的 RBAC 从不绑定真实用户名 | RFC 0001 §15 第 59 行；多集群 MC-06、租户 §12.3 | RFC 0001 §4.2 末 |
| K-17 | `/registration/v1/` 受理的凭据 | （2026-12-11 修订，见第八节）认证用 P2.8 的 `authn.Chain{PAT, Session}`；MCP 令牌拒绝（错投矩阵，P3.6）。v0.3.0 这条路径上只有 `clusters/{c}/join-tokens` 与 `clusters/{c}/recovery-tokens` 两个处理器，都签出凭据，签出的令牌最终换来该集群 ID 的机器证书，所以两者都是凭据类：只接受 `session` 加有效的 `Matr-Reauth`（K-39），新鲜的 `oidc` 随 `matrctl login` 加入（v0.6）。PAT 不论范围一律 403 `PersonalTokensCannotIssueTokens`（与签发 PAT 同一个原因，租户规格 §12.3）：令牌不能再签出凭据。P3.6 的错投矩阵加一行：`admin` 范围的 PAT `POST /registration/v1/clusters/{c}/join-tokens` 与 `…/recovery-tokens` → 403。以后加的非凭据类端点（列出未登记的 agent 等）照 §6.1 的验证方矩阵受理 PAT | RFC 0001 §4.1、§6.1 验证方矩阵、§6.10“网关自有端点”与“各类凭据怎样满足”、§15 第 38 行 | 无（向 RFC 对齐） |
| K-18 | hub console 上限：alpha 对平台组写 `resources: ["*"]`，暴露身份状态 | 两层都要，出自一张表：`internal/rbac/ceiling.KernelPlatformResources` 与 `IdentityStateResources`（`accesstokens`、`revocations`、`oauthgrants`、`oauthauthorizationcodes`、`oauthpkcechallenges`）。生成 `charts/matrspace/files/hub-console-ceiling-rules.yaml`（不含身份状态）；hub 代理对身份状态 403；准入策略 `matr-identity-state-protect`（MCP 规格 14.5 第 2 条）扩到 `accesstokens`。`internal/mcpceiling` 引用这张表，不留副本 | RFC 0001 §8.3、§12.3；MCP C4 | RFC 0001 §9.2 |
| K-19 | 准入策略 `matr-scope-read-deny-write` 定义了两次 | 一份，取 MCP 的写法（`!('read' in …)`，含 CONNECT，即升级子资源）；放在 hub 的 `admission-identity.yaml` 与成员的 `system.guards` | 租户 T10、MCP W9 | 无 |
| K-20 | 读 PAT 与升级请求 | 相容：读 PAT 在第 10 步对升级请求 403；写、管理 PAT 可以升级，不查 Origin（没有 cookie）。两者都在 P3.6 测 | RFC 0001 §5.5 第 5 点；租户 §12.4、长连接 W7 | 无 |

### 下发、RBAC 编译与成员侧应用（K-21–K-38）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-21 | 生成内容的包有两个 | `internal/delivery/content`（P1.4）。规范排序键（apiGroup, kind, namespace, name），加组是为了避开 `events` 与 `events.k8s.io` 同名；摘要 `sha256:` 取规范数组；分片摘要取未压缩分片字节；ConfigMap `bdc-<分片摘要的前 20 位十六进制>`、`immutable: true`、`binaryData["content.json.gz"]`、ownerRef 指向 BD、标签 `delivery.matrspace.com/bundledeployment`；至多 5 片 × 900 KiB；保留两个版本。租户的 `generated.Publish` 不要 | RFC 0002 §6.4；多集群 MC-09、租户 T5 §8.1 | RFC 0002 §6.4 |
| K-22 | 应用器的包有两套 | `internal/agent/apply` 放核心（SSA、`Plan` 先收窄后新增、顺序、本地清单、`AppliedImpersonationGroups`）；已有的 `internal/agent/tenantsync` 在其上实现 RFC 0002 §6.5 的命名空间语义；已有的 `internal/agent/pull` 放拉取。字段管理者：`system.*`、`tenant.roles`、`tenant.cluster` 用 `matr-agent/<BD 名>`，企业空间分片用 `matr-agent/tenant.ws.<ws UID>`。归属标签值：`system.<用途>`、`tenant.roles`、`tenant.cluster`、`tenant.ws.<ws UID>`。本地清单：成员上 Secret `matr-agent-inventory-<n>`，hub `matr-system` 里 `matr-hubagent-inventory-<n>`。租户规格的“临时按标签选的清单”不要 | RFC 0002 §6.5、§6.8；多集群 MC-11、租户 T6 | 无 |
| K-23 | 谁渲染 BundleDeployment | 只有内容控制器（P2.7）为每个集群渲染全部 BD，**含 Hub**（档位 `Hub`）：调 `system.Render(...)`，并经适配层 `internal/delivery/render/tenant/compiled.go` 调 `internal/rbac/compile` 实现的 `tenant.Renderer`。租户规格的 `render_controller.go` 不建；它的状态职责：`Cluster.status.rbac` 与预算条件归内容控制器（字段管理者 `matr-content-controller`），`role.status.undeliveredClusters` 归 hub 编译器。多集群的内置渲染器只留作测试夹具；`Output` 按计划 §3.4 扩展 | RFC 0002 §13.1“下发的机制只有一套”；多集群 MC-09、租户 T5 | 无 |
| K-24 | `system.impersonation` 的内容 | 按 RFC。Managed/SelfBuilt：`matr:impersonator:{console,mcp}:identity`、`matr:impersonator:console:ceiling`、`matr:impersonator:mcp:ceiling`（由 `mcpceiling.Compile(best(policies, c), MemberCluster)` 编出）、组分片，以及绑定到 `matr-system/matr-impersonator-{console,mcp}` 的 CRB；agent 渲染器（MC-13）只建 SA。Hub：带成员侧组分片与每个环境命名空间里的 RB `matr:impersonator:console:environment`（RFC 0002 §13.3 ③）；hub 的 identity 与 ceiling ClusterRole 留在 chart，hub 的 `matr:impersonator:mcp:ceiling` 由 MCPAccessPolicy 控制器以 SSA 写（MCP 规格 15.1）。租户规格“identity 与 ceiling 静态放 agent chart、只有分片动态”不采用 | RFC 0002 §6.3、§13.3；租户 §8.5 | 无 |
| K-25 | 组分片的名字 | 按 RFC 分通道。成员 `matr:impersonator:<ch>:groups:<分片>`，hub `matr:hub-impersonator:<ch>:groups:<分片>`；`ch ∈ {console, mcp}`；分片 ∈ {`platform`, `ws:<ws>`, `ws:<ws>:<n>`}。`ws:` 前缀防止名为 `platform` 的企业空间撞名，是与 RFC 示例唯一的出入。CRB 同名，主体是该通道的 SA；标签 `iam.matrspace.com/impersonator-groups: member\|hub`；5,000 名的预算按通道计。租户规格 C15（不分通道）不采用。MCP 对 alpha 的 `…groups:platform` 的绑定由编译器的分通道分片代替（参数 `--hub-impersonators`、`--member-impersonators` 取 `通道=命名空间/名字` 对） | RFC 0001 §10.3、附录 B.2；租户 C15、MCP 14.1 | RFC 0001 §10.3 |
| K-26 | `system.admin` 里绑定 `cluster-admin` 的 CRB 名 | `matr:admin:global:<r>` 与 `matr:admin:cluster:<r>`；`matr:global:<r>`、`matr:cluster:<r>` 留给编译出的角色 | RFC 0001 §10.3 名表；多集群 MC-09、租户 §4 | RFC 0001 §10.3 |
| K-27 | 护栏怎样下发 | Managed/SelfBuilt（完整档）经 `system.guards`，照 RFC（RFC 0002 §7.2 接受完整档上 hub 可改）；内容取租户规格的定义与名字（13.6、13.8 按 K-19、13.9、13.11；保留命名空间的参数放在同一个 BD 的 ConfigMap 里）。Hub：静态放在 hub chart 的 `admission-tenancy.yaml`（护栏 1、2、3，带 `path=member` 条件的护栏 5，managed-objects），比 RFC 更严，hub 的应用器没有 VAP 权限。agent 渲染器不带护栏。拉取按“系统类先于租户类”，护栏先于租户内容生效 | RFC 0002 §6.3、§7.2、§13.3；多集群 MC-09、租户 §13 | RFC 0002 §13.3 |
| K-28 | 租户上限里有没有 `namespaces delete` | 取租户规格 C6：上限 = 附录 B.9 + K-76 的读扩展 + `namespaces delete`，由 `internal/rbac/ceiling.TenantCeilingRules()` 生成进 agent 渲染器（MC-13）与 hub 的 `appliers.yaml`；护栏 1 只放行带归属标签且带 `matrspace.com/deletion: Requested` 的删除。多集群规格 C24 的“暂不支持删除”不采用 | RFC 0002 §6.5、附录 B.9（“初值”） | RFC 0002 附录 B.9 |
| K-29 | 上限与非敏感清单有三份副本 | 一个包 `internal/rbac/ceiling`（P0.6）：`Namespaced`、`NonSensitiveRead`（从 chart 助手 `matrspace.nonSensitiveRead` 搬来）、`Sensitive`、`TenantCeilingRules()`、`KernelPlatformResources`、`IdentityStateResources`、`HubNonSensitive`。`make generate` 生成 chart 助手与文件，`verify-generate` 比对 | 多集群 MC-09、租户 T1、MCP W10 | 无 |
| K-30 | 环境命名空间的归属值 | 取 NamespaceClaim 的 UID（两者都在 v0.3.0 落地）；多集群规格 C18 的临时值 `p-<项目 UID>-<env>` 不要 | RFC 0001 §10.5 | 无 |
| K-31 | hub 的进程内应用器 | 必须，单一负责项 P2.7；用租户规格的 hub 窄角色 `matr:applier-system:hub`，hub 上不给 `cluster-admin`；多集群 MC-16 并入 | RFC 0002 §13.1 | 无 |
| K-32 | 项目控制器被两份规格改 | 单一负责项 P2.6（租户 T4），含多集群 MC-09 的成员路径规则：环境状态取自分片 BD、`ClusterNotAcceptingEnvironments`、`cluster.AllowsNewEnvironments`。放置环境要同时满足企业空间授权（VAP 13.3）与 `AllowsNewEnvironments` | 计划 §2.3 | 无 |
| K-33 | Cluster 类型的字段分散在三份规格 | 全部在 P0.5a：`ClusterSpec.Tenancy *ClusterTenancy{AllowNewEnvironments *bool}`（不设 CRD 默认值，决定 H-2）；`ClusterStatus.RBAC *ClusterRBACStatus`；条件 `RoleBindingBudget`、`GroupListBudget`、`ContentBudget`、`MCPPolicyApplied` 与多集群规格的条件 | 多集群 MC-01、租户 §3.3、MCP 15.1 | 总体设计第 6 节资源名（P4.4 核对） |
| K-34 | `BundleDeployment`、`HubEpoch` 谁加 | 归 P0.5a，按多集群 MC-01 的形状；租户规格“谁先做谁加”的条款作废 | 计划 §2.3 | 无 |
| K-35 | 集群命名空间护栏会挡住编译器与 agent | （2026-12-11 修订，见第八节）`matr-cluster-namespace-guard` 加 `matchConditions` 豁免：<br>• `system:serviceaccount:matr-platform:matr-rbac-compiler` 写 RoleBinding，按操作豁免：CREATE 要 object 带 `iam.matrspace.com/compiled: hub`；UPDATE 要 object 与 oldObject 都带；DELETE 要 oldObject 带。不用“object 或 oldObject”：那样编译器能先给 `matr:agent`、`matr:controller-manager`、`matr:gateway-token:agent` 这些不带标签的脚手架 RoleBinding 加上标签，再删掉它（它自己的清理循环也会删），护栏的纵深防御就没了，而删除不经 RBAC 的防提权检查。租户 13.12 那条保护规则用“或”是对的，豁免用“或”就成了放行；<br>• `'system:serviceaccount:' + request.namespace + ':matr-agent'` 对 bundledeployments 的 UPDATE（更新的内容由 `matr-hub-agent-finalizer` 限定，附录 B.5）。<br>VAP 的 envtest 加两行拒绝：编译器给 `matr:agent` RoleBinding 加标签；编译器删一个不带标签的脚手架 RoleBinding。放行的三行（建、改、删带标签的）照常 | 多集群 MC-03、MC-11，租户 §6.4 | RFC 0002 附录 B.5 |
| K-36 | controller-manager 的 ConfigMap 权限 | 取多集群规格按集群命名空间的 RoleBinding（`matr:controller-manager` → `matr:controller-manager:cluster-ns`），不给集群范围的 ConfigMap 增删改；内容写入器经不缓存的读者（`mgr.GetAPIReader()`）读 ConfigMap | 最小权限；租户 §9、多集群 MC-03 | 无 |
| K-37 | MCP 上限怎样到成员 | 内容控制器自己调纯函数 `mcpceiling.Compile(...)`（K-24）；MCPAccessPolicy 控制器按 `system.impersonation` 的状态置 `MCPPolicyApplied`：`appliedDigest` 等于 spec 摘要，策略代数记在 BD 注解 `iam.matrspace.com/mcp-policy=<名>@<代数>`。`sink.SetMCPCeiling` 接口不要 | MCP 15.1、多集群 MC-09 | 无 |
| K-38 | hub 环境命名空间里的 exec 权限 | 相容：内置目录的 `env-edit` 含 `pods/exec`、`pods/attach`、`pods/portforward` 的 `get` 与 `create`（RFC 0001 §9.2、决定 D-5）。冒烟与 e2e 以 `ProjectRole` developer 或 admin 执行 exec，不用平台只读 | 长连接 W5、租户 §5 | 无 |

### 身份、认证与重新认证（K-39–K-47）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-39 | 重新认证：三份规格依赖它，各自想了退路，没人实现 `/oauth/reauth` | （2026-12-11 修订，见第八节）新计划项 P3.4，照 RFC 0001 §6.10 `session` 流程的第 1–4 步做，不另设“最小形态”：<br>• **质询**（第 1 步）：网关在 §4.2 第 10 步发现请求命中清单而没有 `Matr-Reauth`，返回 401 与一枚质询（`typ: matr-reauth-challenge+jwt`，`reauth` 密钥 HMAC，60 秒）。质询里是网关算出的操作摘要 `op`（方法、含查询串的路径与请求体原始字节的 SHA-256）、网关从请求生成的操作说明 `desc`，以及当前的会话 ID `sid` 与用户 UID `uid`。质询与重新认证凭据用同一把密钥，靠 `typ` 区分，互相顶替不了。<br>• **认证源**（第 2、3 步）：控制台以顶层跳转把质询带到认证源的 `/oauth/reauth`。认证源核对质询的 MAC 与有效期，只显示其中的 `desc`，请求方给的文字一概不用；然后要 `uid` 这个用户本人输入口令，不沿用认证源上已有的会话，失败计入 §6.10 的失败计数。v0.3.0 只有本地用户、没有第二因素；上游 OIDC 用户随其能力按 §6.10“上游 OIDC 的新鲜度”。成功后签 `matr-reauth+jwt`（§6.1 线格式：`sid`、`uid`、`op` 取自质询，另带 `iat`、`exp`、`jti`，60 秒），经跳转带回控制台源上的固定回调路径，放在 URL 片段里，不进服务端日志；不接受请求方给的回跳地址。<br>• **网关核对**（第 4 步）：控制台把凭据放进请求头 `Matr-Reauth` 重试原请求。网关核对 `typ`、签名与有效期；`sid`、`uid` 等于本次请求的会话与用户；`op` 等于由本次请求重算的摘要；然后以 `jti` 的哈希为名创建一条 `Token` 撤销条目，创建成功才放行，已存在即重放，拒绝。通过后只在这一个下游请求上加附加信息 `matrspace.com/reauth=true`，只在 hub 一侧：hub 的 console identity ClusterRole 加 `userextras/matrspace.com/reauth`、`resourceNames: ["true"]`，mcp 身份与成员集群上的身份从不给（RFC 0001 §15 第 25 行）。<br>• **清单**：一张 Go 表（P3.4）收 §6.10 清单里资源在 v0.3.0 hub 上已有的**全部**行，即所有内核 CRD 的行：iam 的 `oauthclients`、`identityproviders`（凭据类）；`globalroles`、`memberclusterroles`、`workspaceroles`、`projectroles`、`roletemplates`、`globalrolebindings` 的写；`memberclusterrolebindings`、`workspacerolebindings`、`projectrolebindings` 指向管理员类角色的写（参数对象列角色名，P3.4 按角色的模板维护：含 `*-manage` 模板或带 `bindClusterAdmin` 的算管理员类，内置的三个 `admin` 在内）；`groups` 改成员或上游组映射；`users` 改禁用标记；`mcpaccesspolicies`；ops 的 `approvalrequests/status`、`recoveries`、`upgradeplans`、`nodemaintenances`、`etcdbackuppolicies`、`etcdrestores` 各行；extension 的 `trustroots`、`catalogs`、`installations`、`uiplugins`；delivery 的 `bundles`；tenant 的 `workspaces`、`projects` 的删除与带导入标记的 `namespaceclaims` 创建；cluster 的 `enrollments`（打开恢复窗口、写 `spec.decision`，凭据类）、`clusters`（带 `spec.clusterID` 的创建即接管，凭据类；改 `spec.agent.certificatesNotBefore`、`privilegeProfile`、`artifactVerification` 或 `spec.impersonation.mode`；删除）与 `clusterreports` 的 `spec.orphanDecisions[]`。按字段变化判断的行，网关取当前对象（以本次请求的同一身份经 hub 代理 get）比较新旧值，取不到或比较不了（如 apply 补丁）按命中处理。每个内核 CRD 在表里声明风险等级（高危或普通），CI 检查漏声明的，漏了按高危处理。网关第 10 步的判定与 hub 准入策略都出自这张表：`make generate` 生成策略 `matr-reauth-gated-writes`、它的绑定与参数对象（无条件的行进参数对象，凭据类行单独标出；按字段判断的行生成 CEL），`verify-generate` 比对；MCP 规格 14.5 第 3 条的同名策略只是其中两行，并入。<br>• **各类凭据**（§6.10 表）：`session` 走上面的流程。`pat` 权限范围为 `admin` 时可做非凭据类的行，不要重新认证；别的范围的 PAT 做清单内的行，或任何 PAT 做凭据类的行，网关 403，准入策略同样拒绝（只有 `reauth=true`，或凭据类别为 `pat`、`serviceaccount`、范围为 `admin` 且命中的不是凭据类行，才放行）。mcp 通道一律不放行。网关自有端点（签发 PAT、join token、恢复令牌）只接受 `session` 加 `Matr-Reauth`（K-17）。<br>• **v0.3.0 与 §6.10 的出入**（记入第六节 RFC 0001 第 10 条）：① 控制台登录仍在主入口（K-45），认证源看不到控制台的会话，所以质询带 `sid` 与 `uid`，认证源按质询里的用户要口令；② `oidc`（`auth_time` ≤ 5 分钟）与 `serviceaccount` 两类凭据在 v0.3.0 不存在（`matrctl login`、PlatformServiceAccount 都在 v0.6），随之加入；为某个客户端同意 `mcp:write`（v0.3 不签，K-92）与重置他人密码这两个自有端点 v0.3.0 没有；③ Cluster API 与主机 provider 各组的行在 X1 把这些 CRD 装上 hub 时加入（§15 第 38 行“生命周期与恢复部分随对应能力进入”）；④ 批准 ApprovalRequest 时把摘要绑定到“这个对象的这个计划摘要”随 v0.6 的审批流程，v0.3.0 `approvalrequests/status` 一行用通用的操作摘要；⑤ 多集群规格的 `matr-cluster-agent-revocation`、`matr-enrollment-writes` 只放 `session`，比本表严（admin PAT 写不了 `certificatesNotBefore`、`privilegeProfile`），保留。除此之外不收窄。<br>**退路**（P3.4 延误时）：`admission.requireReauth=false`；网关自有端点改用 5 分钟的新鲜登录窗口，仍只收 `session`；MCP 的“只能本地改”规则不变；另写一条决定；v0.6 插件运行时之前必须去掉。租户规格 C13 的 `auth_time ≤ 5 分钟` 只作退路（§6.10 明确否定它作正式做法） | RFC 0001 §6.1、§6.10、§15 第 25、38 行；多集群 C15、租户 C13、MCP W4/W9 | RFC 0001 §6.10 |
| K-40 | 新鲜度信号两套 | 一个包 `internal/cachefresh`（P1.7）：`Tracker{Synced(), WatchErrorSince(), HeartbeatAge()}`。撤销用心跳（15 秒写、60 秒过期），展开索引用同步与 watch 错误（60 秒）；都映射到 503 `Retry-After: 5` 与指标 `matr_identity_cache_stale{kind}` | RFC 0001 §8.3；租户 §11.1、MCP 10.3 | 无 |
| K-41 | `Directory.Groups` 被租户规格删掉，MCP 与长连接还在用 | 一律用 `expand.Index.Full(user)`；MCP 的认证器拿到索引 | 租户 §11.2 | 无 |
| K-42 | 身份对象的配额两套 | 一个 `ResourceQuota matr-identity-objects`，加 `count/accesstokens.iam.matrspace.com: 10000`；chart 键 `identity.quota.{grants,authorizationCodes,pkceChallenges,revocations,accessTokens}`，删 `accessTokens.quota`；模板 `identity-quota.yaml`（P3.C） | RFC 0001 §8.1 | 无 |
| K-43 | 入口 CA 的分发两套 | 保留端点 `GET /.well-known/matrspace/ingress-ca.crt`，网关从缓存的 `matr-pki-public` 提供 `root.pem`；租户规格的 `--ingress-ca-file`、chart `ingress.caBundle` 与 install 的 `--set-file` 不要 | 多集群 MC-02/05、租户 §12.3 | RFC 0001 §4.1 |
| K-44 | 外部地址与认证源地址 | chart `apiserver.externalURL`（P2.C 起必填）、`apiserver.authURL`（P4.1 之前可选，之后必填）、`multicluster.agentImage`（install 从 `matr-release` 填 digest）；网关参数 `--external-url`、`--auth-url`，controller-manager `--hub-external-url`、`--agent-image`；join token 响应的 `hubURL` 取外部地址 | 多集群 MC-06/14、MCP §17 | 无 |
| K-45 | 控制台登录在哪个源 | 控制台登录迁到认证源推迟到 v0.6，必须在插件运行时之前，与完整的 §6.10 一起。v0.3.0 有两个独立的登录面：控制台在主入口，MCP/OAuth 与重新认证在认证源 | 决定 H-2；MCP 规格 §8 | RFC 0001 §6.10；总体设计 4.2 |
| K-46 | 删除用户时不留 15 天 | 接受租户规格 §7.6：在 (u2) 下成员集群从不绑定用户，“下发过相关绑定的集群”是空集；hub 上按名字的残留绑定在删除时清掉，同名重建的用户不会继承权限 | RFC 0001 §10.2 | RFC 0001 §10.2 |
| K-47 | 租户规格的七处取舍 | 照租户规格接受：C1 `SubjectKind` 只有 `User;Group`（PSA 到 v0.6 才有凭据）；C2 hub 侧编译产物用前缀 `matr:hub:`，chart 里的静态对象删除；C3 hub 上同样展平、不用聚合（编译器不要 `escalate`；§15“聚合标签受保护”改为“带 `iam.matrspace.com/compiled=hub` 的对象只有 `matr-rbac-compiler` 能写”）；C5 hub 上护栏 5 加 `extra['matrspace.com/path'] == ['member']` 条件；C7 完整档上带写动词或敏感资源的全局、集群角色一律进 `system.admin`，`tenant.cluster` 在任何档位都只读且不含敏感资源；C8 按（作用域对象, 角色）的集群级授权 `matr:hub:workspace:<ws>:<r>`、`matr:hub:cluster:<c>:<r>`，具名的 `workspaces/<ws>`、`clusters/<c>` 请求按该作用域裁剪组，集合列表仍只带全局组；`globalRoleSubjects`：`matr:global:platform-admin` 作为 `matr:workspace:admin` RoleBinding 的第二个主体（§10.3 的补充） | 租户规格 §2、§5 | RFC 0001 §10.1、§10.3、§10.4、§15；RFC 0002 §7.2、§13.3 |

### PKI、安装与发行物（K-48–K-54）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-48 | `matrctl pki init` 要 kubeconfig，但 PKI 要在建集群之前 | 拆开：`matrctl pki init --dir DIR [--ingress-dns/--ingress-ip]… [--auth-dns …] [--registry-dns/--registry-ip …]` 只写文件、建集群之前跑；`matrctl pki publish --kubeconfig F --dir DIR` 在内核命名空间建好后跑，写 `matr-pki/matr-ca-{agent,host,gateway}`、`matr-pki-server/{matr-ca-server,matr-ingress-tls,matr-registry-tls}`、`matr-pki-ext/matr-ca-ext` 与 ConfigMap `matr-pki/matr-root-ca`。`pki ingress-cert`、`pki registry-cert` 留作续期命令（服务端中间 CA 签）；`pki import` 供 Helm 安装；`pki fingerprint` 打印 SPKI 指纹 | RFC 0004 §17.2 的顺序；多集群 MC-02、供应链 §13 | RFC 0004 §17.2 |
| K-49 | `internal/pki/pki.go` 被三份规格改 | 单一负责项 P0.7，含 `RegistryTemplate` 与认证源的 SAN；供应链 W10、MCP W4 只调用 | 计划 §2.5 | 无 |
| K-50 | `install.sh` 被四份规格改 | 单一负责项 P4.1（供应链 W13 重写），吸收多集群与 MCP 的改动；在此之前谁都不改 install.sh，开发安装用 `helm upgrade --set` | 计划 §2.5 | 无 |
| K-51 | 纳管集群怎样拿到 agent 镜像 | 不出 tar 包。两条路：`matrctl mirror push --to <成员仓库>/matrspace` 后 `matrctl cluster join --image <仓库>/matrspace/images/registry.matrspace.invalid/matrspace/matr-agent@sha256:…`；或在离线的成员节点上 `matrctl hub package import-images --dir <包> --role member-system --pin`（钉住，出口第 8 条）。`cluster join` 的默认镜像取规范名加版本清单里的 digest | 供应链 §8；多集群 §3.2 | 无 |
| K-52 | `hack/smoke-hub.sh` 被四份规格改 | 单一负责项 P4.2；之前每批的 kind 检查点跑各规格自己的 Go e2e。唯一例外：P2.2 用一个只改测试的补丁去掉“exec 返回 501”那一条，P4.2 再整体改写 | 计划 §2.5 | 无 |
| K-53 | 安装时的两个“指纹” | 两个名字都留：`--ingress-fingerprint`（PKI 的 SPKI 钉扎）与 `--root-fingerprint`（发版签名根）；文档与 `install.sh --help` 说明区别，安装摘要两个都打印 | 多集群、供应链规格 | 无 |
| K-54 | 自建集群默认的 Kubernetes 版本 | v0.3.0 冻结时按总体设计 7.1 的规则重选（1.38 计划 2026-12-16 发布）；纳管测试矩阵 1.36、1.37，1.38 若已 GA 再加 | 决定 G-2；总体设计 7.1 | 无 |

### 文件级争用（K-55–K-58）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-55 | `cmd/matr-apiserver/hub.go` 被五份规格改 | P0.2 拆成 `hub.go`（共用的 `hubDeps`、缓存、启动）与 `wire_authn.go`、`wire_hubproxy.go`、`wire_clusterproxy.go`、`wire_longconn.go`、`wire_agent_local.go`、`wire_machine.go`、`wire_mcp.go`、`wire_oauth.go`、`wire_query.go`（先是桩）；之后每项只拥有一个 `wire_*.go` | 计划 §2.6 | 无 |
| K-56 | `cmd/matrctl/commands.go` | P0.2：各命令文件在 `init()` 里 `register(*cobra.Command)`；`commands.go` 只留根命令与占位 | 计划 §2.6 | 无 |
| K-57 | `internal/controllers/manager.go` | P0.2：`controllers.Register(name, setupFunc)` 表，每个包一个 `setup.go` | 计划 §2.6 | 无 |
| K-58 | chart 的共用模板 | 各子系统的新模板（`multicluster-rbac.yaml`、`admission-multicluster.yaml`、`admission-tenancy.yaml`、`admission-identity.yaml`、`rbac-compiler.yaml`、`appliers.yaml`、`oauth-clients.yaml`、`identity-quota.yaml` 等）归建它的项。共用的（`values.yaml`、`values.schema.json`、`apiserver-deployment.yaml`、`controller-manager-deployment.yaml`、`apiserver-rbac.yaml`、`controller-manager-rbac.yaml`、`impersonation.yaml`、`admission.yaml`、`ci/full-values.yaml`）每批只由一个“chart 整合”项改（P1.C–P3.C），它按本批各项的要求加取值、参数与 RBAC 行 | 计划 §2.6 | 无 |

**共用文件的合并规则**（计划 §2.7，不另编号）：`go.mod`、`go.sum` 由各项自己 `go get`，变基冲突时重跑 `go mod tidy`，不手改，`make verify-gomod` 把关；生成的文件（deepcopy、CRD、chart 的 `files/*.yaml`、由 `internal/rbac/ceiling` 生成的 chart 助手）用 `make generate` 重新生成，`make verify-generate` 把关；控制台的共用文件（`router.tsx`、`layout/sidebar.tsx`、`i18n/messages.ts`、`api/mock-gateway.ts`、`resources/kinds.ts`、`routes/resource/detail.tsx`）由 D 线一条流按序改（P1.9 → P2.12 → P3.7）；`.github/workflows/ci.yaml` 与 `Makefile` 在批次 0 归 P0.1、批次 4 归 P4.3，中间各项在新的 `mk/*.mk` 里加目标。

---

## 二、计划补上的缺口（K-59–K-68）

| # | 缺口 | 决定 | 退路 | 依据 | 影响的文档 |
|---|---|---|---|---|---|
| K-59 | G1：`/query` 查询下推与硬约束 4 的差分测试，没有规格 | 新计划项 P3.5，规格 [`query.md`](../plans/v0.3.0/query.md)（本轮补写）。最小形态：控制台通道、只 `list`、13 种缓存类型（RFC 0002 §10.1 的子集，不含 events，含 RBAC 四种）；身份 `matr-agent-cache`（只有清单内的 list、watch 与 `subjectaccessreviews create`）；每个检查发两次访问检查（`/clusters` 上被模拟的同一主体，加本通道 impersonator 的 `impersonate-on` 上限），结果缓存按 RFC 0001 §5.4 第 3 点；过滤视图；只在可证明时给的 `409 UseAPIServer`；网关严格解析并重新序列化（硬约束 5）；每次查询一条审计；差分测试移植 spike/05 的 `difftest`。与 RFC、计划的出入 12 处，列在 `query.md` §2，其中：计划写的缓存清单、缓存键与路由参数按 RFC 改回；mcp 通道在 v0.3.0 不受理，MCP 规格 HC4-02 随之改为“mcp 通道到不了 `/query`”；console 通道也查 impersonator 上限（否则在 `Hub` 类型集群上会比 `/clusters/<hub>` 多给） | 检查点 3 时 P3.5 没有合入、或差分测试不稳定：`/query/v1/clusters/...` 对一切凭据 404，agent 端点的 `/query/` 同样 404；HC4 测试改为断言不存在绕开 apiserver 读成员集群对象的路径；RFC 0001 §15 第 12 行移到 v0.6；出口标准第 3 条记为“满足，HC4 路径缺席”；另写决定 | RFC 0001 §5.4、§11.2、§15 第 12、66 行；RFC 0002 §10；总体设计 4.1 硬约束 4、11.3 B 线 | RFC 0001 §5.4、§15；RFC 0002 §7.1、§10.1、§10.3、§10.5、§10.6 |
| K-60 | G2：重新认证（RFC 0001 §15 第 38 行） | 即 K-39（P3.4：后端 M+，控制台 S，准入策略与测试 M；2026-12-11 随 K-39 的修订加大） | 见 K-39 | RFC 0001 §6.10 | 见 K-39 |
| K-61 | G3：控制台路径（`/apis`、`/clusters`）的硬约束测试，没有网关规格 | P3.6：在 MCP W13 的 `test/security` 设施上补 `/apis`、`/clusters` 的 HC1–HC5，凭据错投矩阵里机器证书与 PAT 的行，出站请求头集合的测试 | 无：出口第 3 条要五条硬约束的回归测试（推断：延误则 beta.1 推迟） | 总体设计 11.4 第 3 条；MCP 规格 §1 | 无 |
| K-62 | G4：过滤视图（只列出我能看到的命名空间、企业空间） | P2.8，基于展开索引，在网关本地处理：`GET /query/v1/filters/namespaces?cluster=<c>` 返回调用者裁剪后的组在其中有绑定的环境命名空间（有全局或集群读角色时返回该集群声明索引里的全部）；`GET /query/v1/filters/workspaces` 按成员关系列企业空间。读的是 hub 上调用者自己的成员关系，与 `/query/v1/clusters/...`（成员集群里的对象）不同。RFC 0001 §15 第 66 行的性能在 P4.3 测 | 无：总体设计 11.6 列为不可裁剪 | 总体设计 11.6；RFC 0001 §15 第 66 行 | RFC 0001 §4.1 |
| K-63 | G5：断言算法 | 即 K-2（P0.4） | P0.4 来不及时：断言暂留 EdDSA，按 MCP 规格 C1 的另一选项改写 RFC 0001 §6.1，另写决定 | RFC 0001 §6.1 | 见 K-2 |
| K-64 | G6：impersonator 令牌的绑定（决定 R-5 的跟进项第 1 条，A 线，v0.3.0 之前） | P2.1b（应当，S）：复用 `tokens.Identity.Bound{Kind: Secret}`（多集群 C10）。网关在 `matr-platform` 建 Secret `matr-apiserver-anchor-<pod>`（ownerRef 指向网关自己的 Pod，同命名空间），把 `matr-hub-impersonator-{console,mcp}` 的令牌绑定到它，令牌随 Pod 消亡。hub `matr-system` 里的成员角色 impersonator 与 `matr-agent-cache` 跨命名空间，ownerRef 做不到，仍不绑定、600 秒。成员集群上 `matr-agent` 代取的令牌与 Secret `matr-agent-identity` 同在 `matr-system`，可以绑定到它（应当，随 P2.5；做不到时照多集群规格 C21 不绑定） | P2.1b 延误时维持决定 R-5（600 秒、不绑定），另写决定 | 决定 R-5；RFC 0001 §9.1 | RFC 0001 §9.1 |
| K-65 | G7：组装接缝 | 即 K-55–K-58（P0.2） | 无 | 计划 §2.6 | 无 |
| K-66 | G8：偏离要先写决定 | 本记录（P0.0），先于依赖它的代码 | — | 决定 H-11 | — |
| K-67 | G9：CRD 由控制器安装、`matrctl hub install`（决定记录 2026-12-10 跟进项第 4 条） | 推迟：不是出口标准。install.sh 继续从安装程序制品以服务端应用的方式装 CRD（供应链规格 §13），延续决定 R-2 的出入第 8 条；随 X1 再看 | — | 决定 R-2 | 总体设计 4.6（出入照旧） |
| K-68 | G10：网关的密钥轮换与多副本（决定记录 2026-12-10 跟进项第 2 条） | 推迟到 v0.6：不是出口标准；v0.3.0 网关单副本（决定 R-4）。多集群规格的 peering 代码移植并有单测，不启用（`--peer-bind-address` 为空） | — | 决定 R-4 | 无（RFC 0001 §7.2、§7.4 与 RFC 0002 §9.3 的设计不变，只是 v0.3.0 不启用） |

---

## 三、版本命名（K-69）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-69 | v0.3 的预发布怎样命名、何时叫 `v0.3.0` | 批次 4 之后，出口标准第 2、3、5、6、9 条与第 8 条的 hub 部分满足，打 **`v0.3.0-beta.1`**，之后要修再发 `beta.N`。第 1、4、7 条与第 8 条的成员集群部分靠后续工作流 X1–X4；**九条全部满足**、X1–X4 也过了同一道实验室关之后，才打 **`v0.3.0`**，在此之前以九条为目标的候选发 `v0.3.0-rc.N`。理由同决定 R-1：版本名要与出口标准相符。<br>构建与候选的名字按语义化版本排序，不能排在下一个要发的版本之上：防降级（K-103）按语义化版本比较，装过一个排在上面的构建之后，下一个正式版本会被当作降级拒绝。所以候选与开发构建一律取“上一个已发版本加一段数字”：`v0.3.0-alpha.1.<n>`（批次 0–4 的检查点与 beta.1 的候选）、`v0.3.0-beta.<k>.<n>`（下一个 beta 或 rc 的候选）、`v0.3.0-rc.<k>.<n>`（下一个 rc 或 `v0.3.0` 的候选）。计划检查点 0 的 `v0.3.0-dev.0` 与检查点 4 的 `v0.3.0-rc.N` 都排在 `v0.3.0-beta.1` 之上，改用 `v0.3.0-alpha.1.<n>`。通过检查点 4 的候选，用同一提交按可复现构建重建为 `v0.3.0-beta.1`，再在一台干净快照上跑一遍安装与自检 | 决定 R-1；计划 §0、§6、§7；供应链规格 SC-11 | 总体设计 11.4；发行说明 |

---

## 四、采纳的规格级决定（K-70–K-108）

计划 §9“From the specs”列的、各规格自己提出的取舍，去重后逐条记下。已由上文覆盖的不再编号：租户规格的 C1、C2、C3、C5、C7、C8 与 `globalRoleSubjects` 见 K-47，删除用户见 K-46；MCP 规格的 C2 见 K-5，C4 见 K-18，`/oauth/reauth` 见 K-39。

### 多集群规格（K-70–K-77）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-70 | C5：alpha.1 的根 CA 不能签中间 CA | `matrctl pki init` 用同一把根私钥重签根证书（`MaxPathLen: 1`，SPKI 指纹不变）；根只签中间 CA，入口证书由服务端中间 CA 签发，放 `matr-pki-server/matr-ingress-tls`。浏览器里旧根的路径长度为 0，新链验证不过，用户要重新导入 `ca.crt`，写进发行说明 | RFC 0002 §4.3 | 发行说明；官网安装页 |
| K-71 | C12：网关取令牌的角色名 | ClusterRole `matr:gateway-token:agent`（规则随 chart），每个集群命名空间一个同名 RoleBinding；不用附录 B.5 的 `matr:gateway:token`（附录写明“示例只为说明形状”） | RFC 0001 §9.1 与 chart 已用 `matr:gateway-token:<x>` | RFC 0002 附录 B.5 |
| K-72 | C13：`TunnelReachable` 的依据在网关内存，网关又不能写 Cluster 状态 | agent 在 `ClusterReport.status.tunnel` 上报最后一次收到网关经隧道的 `/healthz` 探测的时刻，集群控制器据此写 `TunnelReachable`（只作展示，§5.6）；网关的请求路径照用内存登记表；不给网关新增写权限 | RFC 0002 §8.2；RFC 0001 §9.1 权限表 | RFC 0002 §8.2 |
| K-73 | C14：网关按令牌的公开标识找集群，但读不到令牌 Secret | 公开段带集群名：`mjt1.<集群名>.<令牌标识>.<密文>`（恢复令牌同形，前缀 `mrc1.`，K-3）；注册控制器核对令牌 Secret 记的集群与 Enrollment 所在命名空间一致，篡改集群段只会得到 `Denied` | RFC 0002 §4.2 第 6 步 | RFC 0002 §4.2 |
| K-74 | C16：画像字段 | 不加 `status.profile`：保留 `status.kubernetesVersion`、`nodeCount`、`readyNodeCount` 作画像投影（控制台已用），新增 `status.phase`、`status.agent`；v0.6 再统一 | RFC 0002 §8.2；`v1alpha1` | RFC 0002 §8.2 |
| K-75 | C22：peer 之间要拿网关隧道证书当服务端证书 | 网关隧道客户端证书与网关中间 CA 都带 ClientAuth 与 ServerAuth；agent 一侧内层 TLS 只把它当客户端证书核对 | RFC 0002 §4.3 与 §9.3（决定 B-2）；原型 `spikes/03-tunnel/pki` | RFC 0002 §4.3 |
| K-76 | C23：租户上限比 hub 的非敏感只读窄 | 上限的内置部分加一条只读规则（get、list、watch，不含 Secret），覆盖 `replicationcontrollers`、`ingressclasses`、`endpointslices`、`csidrivers`、`csinodes`、`volumeattachments`、`events.k8s.io/events`、`customresourcedefinitions` 与 `metrics.k8s.io`；否则 `matr-applier-tenant` 建不出平台只读角色（RBAC 防提权）。与 K-28 一起由 `TenantCeilingRules()` 生成 | RFC 0002 附录 B.9（“初值，随内置角色模板的实际需要增减”） | RFC 0002 附录 B.9 |
| K-77 | RFC 0002 §16 标“阶段一”、但不在“出口之前必须先过”清单里的行 | v0.3.0 推迟，各自的去向：<br>• 受限档与护栏 2、4、5、7（v0.3.0 的 chart 与注册控制器拒绝 `Restricted`）→ v0.6；<br>• 受限续期（恢复路径一，`/agent/v1/recover`）→ v0.6，路径二（恢复令牌）照做；<br>• 安装身份、本地验签、`Component` 与 `Extension` 两类、`matr-installer` → 随 X3（内置 Bundle），否则 v0.6；<br>• 字节预算用满后的“只下发收窄” → 随 A 线编译与 V-R5；<br>• 纳管集群的 `Cleanup` 删除 → v0.6，v0.3.0 按 `Orphan` 执行并在状态里写明；<br>• `system.agent` 与纳管集群的平台升级 → v0.6（自建集群由集群控制器经连接 (1) 重推）；<br>• 网关多副本的 peering：代码移植并有单测，不启用（K-68）；<br>• About API：应当（v0.3.0 内做，做不完另写决定） | RFC 0002 §16、§17 导言（决定 H-11）；多集群规格 §1.2、§8 | RFC 0002 §16 |

### 租户规格（K-78–K-81）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-78 | C4：受限档与按企业空间动态分片不能同时满足 | v0.3.0 纳管集群只支持完整档（Full），受限档推迟。v0.6 的提案：chart 预建 32 个固定分片，名字照 K-25 分通道，即 `matr:impersonator:<ch>:groups:h00..h31`（`ch ∈ {console, mcp}`），企业空间按哈希落入，受限应用器按 `resourceNames` 更新。租户规格 C4 原写的不分通道的 `matr:impersonator:groups:h00..h31` 不采用（2026-12-11 修订，见第八节） | RFC 0002 §7.2；RFC 0001 §10.3 | RFC 0002 §7.2 |
| K-79 | C12：AccessToken 放在哪个命名空间 | `matr-identity`；受配额（K-42），只有网关写，hub 代理拒绝经 `/apis` 访问（K-18） | RFC 0001 §9.1“所在命名空间”没有写定 | RFC 0001 §6.3、§14 |
| K-80 | C17：集群代理的内容类型白名单只认 OpenAPI v2 的 protobuf | 白名单加 `application/com.github.proto-openapi.spec.v3@v1.0+protobuf`；kubectl 工作流测试覆盖 `explain` | RFC 0001 §5.5 第 3 点 | RFC 0001 §5.5 |
| K-81 | NamespaceClaim 的名字 | 集群级，名字 `<集群 ID>.<命名空间>`，spec 不可变；同名而 `spec.project.uid` 不同 → `NamespacesClaimed=False/Conflict`，环境 `Failed` | RFC 0001 §10.5 第 1 条 | RFC 0001 §10.5 |

### 长连接规格（K-82–K-89）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-82 | 第 1 条：exec、日志流、watch 用什么转发 | 网关与 agent 都用标准库 `httputil.ReverseProxy`，不用 apimachinery 的 `UpgradeAwareHandler`：后者劫持后不看请求上下文（`cmax` 与撤销要自己关两端），还会编入额外依赖；前者在请求上下文取消时关后端连接，网关与 agent 一套代码。重定向限制由网关的响应过滤做；SPDY 走显式的 HTTP/1.1 上游传输层；`.golangci.yml` 禁止 `proxy.NewUpgradeAwareHandler` 的规则保留 | RFC 0001 §4.3 表“复用（非过滤器）”行；验证 5 两种都实测通过 | RFC 0001 §4.3 |
| K-83 | 第 3 条：HTTP/2 上没有 HTTP/1.1 式的升级 | 普通请求走按集群复用的 HTTP/2；升级请求每条长连接单独拨一条隧道流、单独做内层 TLS 握手，ALPN 只给 `http/1.1`，不复用；agent 的内层 TLS 服务端同时通告 `h2` 与 `http/1.1` | RFC 0002 §9.5；原型 `spike/05-impersonation` 的 `clusterTransport(id, upgrade)` | RFC 0002 §9.5 |
| K-84 | 第 4 条：终端“空闲”没有定义 | 只对 `tty=true` 的 exec 与 attach：客户端到服务端方向连续 15 分钟没有 WebSocket 数据帧（opcode 0x0、0x1、0x2）；控制帧不算；SPDY 按字节计；端口转发与非 tty 会话不按空闲断开 | RFC 0001 §6.9 | RFC 0001 §6.9 |
| K-85 | 第 5 条：长连接不带 `cmax` 怎么办 | 长连接的判定在网关与 agent 共用的 `internal/requestinfo`；agent 对长连接要求 `0 < cmax ≤ 86400`，否则 401（失败即拒）；从 agent 收到请求起算，另加 10 秒宽限，让网关带关闭码的关闭先于 agent 的兜底 | RFC 0001 §6.6 | RFC 0001 §6.6 |
| K-86 | 第 6 条：watch 与日志跟随到期 | 到期时网关与 agent 正常结束响应体（分块编码的终止块或 HTTP/2 的 END_STREAM），客户端按流结束重连；不用上下文截止中止连接 | RFC 0001 §6.9 | RFC 0001 §6.9 |
| K-87 | 第 8 条：每个集群至多 128 个交互流 | v0.3.0 只对长连接计数（登记表准入），普通请求不计；普通请求的并发在隧道一侧另定 | RFC 0002 §9.6 | RFC 0002 §9.6 |
| K-88 | 第 9 条：长连接寿命由谁调 | v0.3.0 用网关参数与 chart 取值，做成平台设置对象推迟到 v0.6 | RFC 0001 §6.9“可由平台管理员调到至多 24 小时” | RFC 0001 §6.9 |
| K-89 | 第 10、11 条：控制台轮询与 kubectl Web 终端 | 控制台仍 10 秒轮询，改用 watch 推迟到 v0.6（网关照常透传分块的 watch 流，`kubectl get -w` 可用）；kubectl Web 终端推迟到 v0.6（出口第 2 条只要求容器终端） | 总体设计 4.1“实时性”、4.8 | 总体设计 4.1、4.8 |

### MCP 规格（K-90–K-92）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-90 | C8：上游工具名会与扩展工具撞名 | 上游工具一律改名为 `matr.<上游名>`，审计的 `mcp-tool` 记改名后的名字 | RFC 0003 §11.1“内核工具以 `matr.` 开头” | RFC 0003 §11.1 |
| K-91 | C15：mcp 身份的附加信息取值 | v0.3.0 收紧：`credential` 只列 `oidc`，`scope` 只列 `read`（v0.3 不签别的取值，RBAC 钉得更死）；v0.6 随平台服务账号、助手与 MCP 写加回。更严，不是放宽 | RFC 0001 §9.2 表 | RFC 0001 §9.2、附录 B.2 |
| K-92 | v0.3 不签发 `mcp:write` | 令牌只可能带 `mcp:read`：只读登记的客户端申请 `mcp:read mcp:write` 时授予恰为 `mcp:read`，只申请 `mcp:write` 或不带 `scope` 时返回 `invalid_scope`；mcp 身份没有任何写动词，另有“`scope=read` 拒写”的准入策略（K-19）。只读由执行层三道各自保证 | 决定 C-1、H-7；RFC 0001 §6.4、§12.2 | RFC 0001 §12.2 |

### 供应链规格（K-93–K-103，依次是 SC-1–SC-11）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-93 | SC-1：密钥模型 | 两把：离线的项目根密钥 `matrspace-root-2026`（ECDSA P-256），只签版本清单与 `SHA256SUMS`；发版制品密钥 `matrspace-release-2026`（ECDSA P-256），签每个 OCI 制品，也是 TrustRoot `matrspace` 的公钥。不用 Rekor、Fulcio、TSA。私钥用 cosign 的加密格式保存，cosign 可作备用签名器。根公钥编进 `matrctl` 与 `matr-hostagent`，指纹另经带外渠道公布。未采用：根签一切；keyless；Ed25519 | RFC 0003 §4.2、§4.5；验证 10 §5.6 | 总体设计 4.10 |
| K-94 | SC-2：签名格式 | OCI 制品：与验证 10 相同的 cosign v3 bundle 引用者（DSSE in-toto，谓词 `https://sigstore.dev/cosign/sign/v1`）；文件（`SHA256SUMS`）：带 `messageSignature` 的 sigstore bundle，另附原始 DER 签名 `SHA256SUMS.sig` 供 `openssl dgst` 用。签名器是自写的 Go 代码（移植原型的 `sign.go`），必须过与 cosign v3.1.6 双向的互通测试；不过则退回 cosign 命令行。未采用：只用 cosign 命令行 | 验证 10 | 总体设计 4.10 |
| K-95 | SC-3：版本清单 | JSON `ReleaseManifest`（`release.matrspace.com/v1alpha1`），存为 OCI 制品 `release/manifest:<版本>`，根签名作为引用者；RFC 0004 §5.4、§5.5 的“版本清单的 digest”即这个制品的 OCI manifest digest。未采用：分离的 `manifest.json` 加 `.sig` | RFC 0004 §5.4、§5.5 | RFC 0004 §5.4、§5.5 |
| K-96 | SC-4：包的格式 | 每个包一个 OCI image layout（共用 blob 存储，引用名 `<仓库>:<标签>`）加少量普通文件；外层 `.tar`，不再 gzip。未采用：`.tar.gz`；每仓库一个 layout；layout 旁再放 docker 归档 | 总体设计 4.10“包内以 OCI layout 存放制品” | 总体设计 4.10 |
| K-97 | SC-5：仓库路径与 artifactType | 按供应链规格 §4 写定，取代 RFC 0004 §7.2 的“示意”；系统镜像包是同仓库里带子项的 OCI index，不是 blob 里的 tar；前缀默认 `matrspace` | RFC 0004 §7.2（“具体名字随离线包流水线定”） | RFC 0004 §7.2；总体设计 4.10 |
| K-98 | SC-6：SBOM | 构建时用 syft v1.57.2 生成 SPDX 2.3 JSON，每个制品一份，作为 OCI 引用者推送，digest 列进签名的版本清单；v0.3.0 不另签 SBOM（由清单覆盖）。未采用：CycloneDX、trivy、安装时生成 | 总体设计 10.5 | 总体设计 4.10、10.5 |
| K-99 | SC-7：hub 内置仓库的长期形态 | 取 (a)：zot 以 systemd 服务 `matr-registry` 跑在每个 hub 控制面节点上（v0.3.0 只有一个），之后的实例用 zot sync 同步；地址 `<hub 地址>:5000` 首装时固定；TLS、htpasswd（`matr-import` 可写 `matrspace/**`，`matr-reader` 只读）；保留策略不删平台内容。未采用：(b) 集群内工作负载（要从引导实例迁移，且让仓库依赖它要引导、恢复的那个集群） | 总体设计 4.10 表（“阶段一内定”） | 总体设计 4.10 |
| K-100 | SC-8：镜像命名 | 上游镜像保留上游规范名；自有镜像规范名 `registry.matrspace.invalid/matrspace/<名>`（沿用决定 R-3）；仓库里的映射 `<前缀>/images/<规范主机>/<路径>`；系统镜像以规范名导入并钉住。未采用：全部改写成 hub 仓库的名字 | 决定 R-3；出口第 8 条 | 总体设计 4.10 |
| K-101 | SC-9：v0.3.0 基础包的内容 | 只带 Kubernetes 1.36 一套，不带 1.35 一套与 kube-proxy 镜像（随升级路径到 v0.6）；只出 amd64（arm64 到 v0.6）；不写 TrustRoot、Catalog `matrspace` 对象（CRD 还没有字段），已验证的清单记在磁盘与 ConfigMap `matr-platform/matr-release`，作阶段二的输入 | RFC 0004 §7.1（kube-proxy 只在跨次版本滚动时需要，决定 T-1 的后果）、§17.2 第 8 步；总体设计 4.10“双架构”、7.4 | RFC 0004 §7.1、§17.2；RFC 0003 §4.2；总体设计 4.10 |
| K-102 | SC-10：离线软件源的签名 | EL：厂商签名的 RPM 加我们生成的 `createrepo_c` 元数据，`gpgcheck=1` 用主机上的厂商公钥；Debian/Ubuntu：冻结时刻归档快照里厂商签名的 `InRelease` 与 `Packages`，只带需要的 `.deb`，`signed-by=<主机的厂商密钥环>`、`check-valid-until=no`。两者都以厂商的签名满足“离线软件源强制开启包签名校验”；元数据摘要进签名的版本清单。未采用：自己的密钥签 `Release`；`[trusted=yes]` | 总体设计 4.10；RFC 0004 §6.2 O-04 | RFC 0004 §6.2；总体设计 4.10 |
| K-103 | SC-11：防降级 | 与本机状态文件里已接受的最高版本按语义化版本比较（`golang.org/x/mod/semver`，预发布低于正式版）；只有本机 root 显式 `--allow-downgrade` 才放行；`mirror` 不做这项检查（搬旧版本是正当的）。构建与候选的命名随之受约束（K-69） | 总体设计 4.10 | 总体设计 4.10 |

### 实施中补的决定（K-104 起，2026-12-11）

批次 0 实施时的复核找出的、要改规格写法的地方。批次 0 还没结束、共用接口还没冻结（文首“效力”），按“要改先写决定”（决定 H-11）先记在这里，相关规格同步改，改处注明决定编号。

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-104 | P0.5b 复核：`User` 撤销条目续不了。MCP 规格 6.3 的对象名 `user-<sha256(uid) 前 40 位>` 只由 UID 算出，spec 又不可变；10.1 的写入方把 `AlreadyExists` 当成功。同一用户第二次被撤销（再次强制下线、改密码）时创建得到 `AlreadyExists`，`notBefore` 停在第一次，其间重新登录得到的会话与刷新令牌族照样有效，“撤销全部会话”静默失效，直到第一条到期；RFC 0001 §8.3 到达上限时“合并成一条 `User` 条目”同样失效。没有 `notBefore` 的 `User` 条目也能写进去，读者对它是“全不撤”还是“全撤”会各说各的 | `User` 条目的对象名带时刻：`user-<sha256(uid) 前 40 位十六进制>-<notBefore 的 Unix 秒>`，至多 56 个字符（`iamv1alpha1.UserRevocationName`）；`Session`、`Grant`、`Token` 照旧 `<小写类型>-<sha256(subject) 前 40 位>`。<br>• 同一用户每次撤销都建新对象，`notBefore` 取这次的时刻，写入方向上取整到整秒（`metav1.Time` 只存到秒，同一秒里早于撤销签发的凭据也算无效）；同一秒内重复撤销即同名，`AlreadyExists` 仍视为成功。<br>• 读者的 `byUser` 索引对同一 UID 取各条目 `notBefore` 的最大值；旧条目照常按 `expiresAt` 回收。<br>• CRD：`User` 条目必须带 `notBefore`（`self.type != 'User' \|\| has(self.notBefore)`）；对象根上校验名字形状 `^user-[0-9a-f]{40}-[0-9]{1,10}$` 并核对后缀等于 `notBefore` 的秒数，写入方误用不带时刻的名字得到 Invalid，不会悄悄得到 `AlreadyExists`。spec 照旧整体不可变。<br>未采用：只让 `User` 条目的 `notBefore`、`expiresAt` 单调后移（spec 不再整体不可变；写入方要在 `AlreadyExists` 后读出、带 `resourceVersion` 前置条件更新，与其余三类“直接创建”的写法不一致，也多一条 CEL 要维护） | RFC 0001 §8.3；MCP 规格 6.3、10.1、10.2 | MCP 规格 6.3、10.1、10.2（已同步改）；RFC 0001 §8.3（第六节 RFC 0001 第 20 条） |
| K-105 | P0.5b 复核：租户规格 §3 要求四种角色**与 `RoleTemplate`** 都加“DNS 标签、至多 63 个字符”的名字规则，但扩展带的 RoleTemplate 名是 `<扩展名>.<名>`（RFC 0003 §10.1），带点 | 四种角色照规格加；`RoleTemplate` 不加，名字只受 Kubernetes 对象名本身的 DNS 子域名限制（至多 253 个字符，角色 `spec.templates` 的各项同此上限）。RFC 0001 §10.2 把角色名限为 DNS 标签只为给组名一个长度上限；模板只在 hub 上展平进角色，名字既不进组名，也不进成员集群的对象名。扩展带的模板名以 `<扩展名>.` 开头这一条 CRD 校验不了（对象根上的 CEL 只能读 `metadata.name` 与 `generateName`，读不到标签），照 RFC 0003 §7.6 由扩展控制器与 hub 上对带 `extension.matrspace.com/name` 标签的 RoleTemplate 的准入策略核对，随扩展框架做 | RFC 0001 §10.2；RFC 0003 §7.6、§10.1 | 租户规格 §3（已同步改） |
| K-106 | P0.6 复核：内置目录的 `env-view` 比租户规格 §5 列的多两项读（get、list、watch）：`replicationcontrollers` 与 `metrics.k8s.io` 的 `pods`。`env-edit`、`env-admin` 照抄 `env-view`，所以 WorkspaceRole viewer、admin 与三种 ProjectRole 都带上了；`builtin` 的测试要求 `env-view` 等于命名空间内的非敏感只读，把它固定了下来，规格里却没有记这条出入 | 照目录现状：`env-view` 定义为 `ceiling.HubNonSensitive` 里能在命名空间内授予的部分（按 `ceiling.Namespaced` 判断）加 `namespaces` 的 get，随非敏感清单增减，`builtin` 的测试双向比对。两项都是非敏感的读，都在 `Namespaced` 之内（K-76 已把它们加进租户上限）。理由：alpha 在环境命名空间里给只读组绑的是 Kubernetes 内置的 `view`，它含 `replicationcontrollers`，装了 metrics-server 时还经聚合标签含 `metrics.k8s.io` 的 `pods`（`kubectl top pod`），裁回规格的清单就比 alpha 少；`cluster-view`、MCP 内核默认策略与 `env-view` 用同一张表，不再另维护一份命名空间级的清单。未采用：裁回 §5 的清单、测试改为子集检查 | 租户规格 §5；K-76；RFC 0002 附录 B.9（“初值，随内置角色模板的实际需要增减”） | 租户规格 §5（已同步改） |
| K-107 | P0.6 复核：hub console 上限的平台组规则改为逐个列资源（K-18）之后，子资源也一并没了。alpha 的 `resources: ["*"]` 覆盖各平台资源的 `status`，新表只列顶层资源；K-18 只说去掉身份状态，这一处收窄没有记下。表的原注释还写“平台资源的 status 只由控制器写、不经 `/apis`”，与 RFC 0001 §6.10 清单“AI”行的 `approvalrequests/status`（批准人经控制台写批准记录，§13）不合 | v0.3.0 的 console 上限有意不含平台资源的任何子资源。内核 CRD 的子资源只有 `status`，v0.3.0 里由控制器与网关以自身身份写；控制台与 `matrctl` 都不经 `/apis` 写子资源（已核对），v0.3.0 没有审批流，不受影响。审批流随 v0.6 落地（MCP 规格 §22 推迟项）时，`ceiling.PlatformResource` 加子资源字段，`approvalrequests` 列上 `status`，生成的上限随之多出这一项；批准记录的其余约束照 RFC 0001 §13 由准入策略管。`ceiling` 的测试钉住：上限里没有子资源与通配，也不覆盖任何内核资源的 `status`。表的注释已改正 | RFC 0001 §6.10、§9.2、§13；K-18 | RFC 0001 §9.2（并入第六节 RFC 0001 第 12 条） |

### 检查点 1 补的决定（K-108 起，2026-12-13）

批次 1 合入后，检查点 1 的复核（供应链集成测试第一次在真实的 zot v2.1.24 上运行）找出的、要改规格写法的地方。照“要改先写决定”（决定 H-11）记在这里，相关规格同步改，改处注明决定编号。

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| K-108 | 检查点 1 复核：hub 内置仓库收不下 docker 格式的上游镜像。供应链规格 §12.2 的 zot 配置（`registry.RenderZotConfig` 照它写）没有 `http.compat`；zot v2.1.24 不带它时只收 OCI 的 manifest 与 index（`pkg/storage/common` 的 `IsSupportedMediaType`），对 docker schema 2 manifest（`application/vnd.docker.distribution.manifest.v2+json`）与 docker manifest list 的 PUT 回 415。K-100 让上游镜像保留上游规范名、以规范名导入并钉住，版本里存的就是上游的 manifest 与 digest：`hack/release/images.lock` 里 `registry.k8s.io/coredns/coredns:v1.14.2` 与 `registry.k8s.io/etcd:3.6.8-0` 钉住的都是 docker manifest list，linux/amd64 的子项是 docker schema 2 manifest（2026-12-13 核对 registry.k8s.io 的应答）。照原配置，install.sh 第 5 步把版本 `mirror push` 进内置仓库时在第一个这样的镜像上失败，版本清单推不进去。`test/integration/supplychain` 在真实的 zot 上复现了 415 | 内置仓库的配置在 `http` 下加 `"compat": ["docker2s2"]`（zot v2.1.24 的键，见其 `examples/config-docker-compat.json`），总是写，不做开关。<br>• zot 带它时按原样存放 docker schema 2 manifest 与 manifest list，不转换，digest 不变，平台的签名与版本清单里的 digest 照样对得上；<br>• 它只放宽能存的媒体类型，认证、`accessControl` 与保留策略都不变，能推送的仍只有 `matr-import`；<br>• K-99 之后用 zot sync 同步的实例同样要它（不带时 sync 拒收 docker 的媒体类型）。<br>测试：`internal/hostops/registry` 的金样与逐项核对固定这一项，键白名单加 `http.compat[]`；集成测试从未经改动的渲染结果启动 zot，docker schema 2 manifest 能推进去并原样读回，去掉这一项时 415。<br>未采用：发版时把上游镜像转成 OCI 格式（digest 随之改变，与 `images.lock` 钉住的上游 digest、K-100 的“以规范名导入并钉住”都不再一致） | K-99；K-100；zot v2.1.24 的 `pkg/compat`、`pkg/storage/common` | 供应链规格 §12.2（已同步改） |

---

## 五、只能由负责人办的事（不代定）

这些是事实、资源或要负责人本人办的事，不在授权代定的范围内；列出来是为了让依赖它们的计划项知道等什么。

| # | 事项 | 出处 | 谁在等 |
|---|---|---|---|
| 1 | 密钥仪式，两把私钥与口令的保管 | 供应链规格 F-1；计划项 P4.5 | 检查点 4 用它签候选 |
| 2 | 在 `SECURITY.md` 与官网公布根指纹（改的是已公开的渠道） | 供应链规格 F-2 | P4.4、P4.5 |
| 3 | 是否把发行物发布到公开的 OCI 仓库（社区通道） | 供应链规格 F-3 | 定之前只有 GitHub Release |
| 4 | 离线软件源再分发的法务意见 | 供应链规格 F-4；总体设计 13.2 第 5 项；FU-006 | 发版照 13.1 第 30 项进行 |
| 5 | Alma 9 的虚拟机 | 决定记录 2026-12-10 跟进项第 7 条 | X1 的 Alma 9 装机 e2e |
| 6 | GPU 实验室主机 | 计划 X4 | X4 验收 |
| 7 | 决定 D-3 的参考硬件 | FU-001 | 组数限制的重测 |
| 8 | 决定 E-5 的补测：同意推送 `spike/07-plugin-contract` 并在 CI 的 Windows 托管机器上运行（环境已按决定 H-12 定） | FU-002 | RFC 0003 的 E-5 一行 |
| 9 | RFC 0002 V-R3 的完整浏览器矩阵（Windows 11、企业智能卡） | FU-002；多集群规格 L4 | 检查点 3 只做 macOS 上的最小形态 |
| 10 | 备用的专用安全邮箱 | FU-010；决定记录 2026-12-10 跟进项第 11 条 | `SECURITY.md` |
| 11 | 商标检索 | 决定 G-4；FU-005；决定记录 2026-12-10 跟进项第 9 条 | 品牌与改名风险 |

---

## 六、待补到 RFC 与总体设计的注记

这一轮不改 RFC 与总体设计的正文。下列注记由 P4.4 写进去（带日期、注明决定编号），写时各文文首状态格记一笔；纠错与澄清直接改，改契约或设计取舍的按本记录的决定写。

**RFC 0001**

1. §4.1 端点表：加 `/.well-known/matrspace/ingress-ca.crt`（K-43）；`/query/v1/clusters/<c>/[namespaces/<ns>/]<组>/<版本>/<资源>` 的路径形状（K-59）；`/query/v1/filters/*` 是网关本地的命名空间与企业空间视图（K-62）。
2. §4.2 末：自身端点的访问检查主体是 `matr:proxy`、目标命名空间的裁剪后组与 impersonation 相同的附加信息（K-16）。
3. §4.3 表“复用（非过滤器）”行：改为 `httputil.ReverseProxy`（K-82）。
4. §5.4：v0.3.0 的形态（K-59，`query.md` §2）：console 通道也查 impersonator 的 `impersonate-on` 上限；mcp 通道 v0.3.0 不受理；候选命名空间取超集；“回落”编码为 `409 UseAPIServer`，`NameOnly` 只在探测到确有可读的名字时给；退路。
5. §5.5 第 3 点：内容类型白名单加 OpenAPI v3 的 protobuf（K-80）。
6. §6.1 与附录的凭据格式表：PAT 的长度（K-6）；`mjt1.`、`mrc1.`、`mrt1.` 三个前缀与供扫描的正则（K-3）。
7. §6.3、§14：AccessToken 在 `matr-identity`（K-79）。
8. §6.6：长连接必带 `cmax`、agent 的宽限（K-85）。
9. §6.9：空闲的定义（K-84）；到期正常结束响应体（K-86）；寿命用参数，不用设置对象（K-88）。
10. §6.10：v0.3.0 照第 1–4 步做，与 RFC 的出入逐条写明（K-39 的①–⑤）：两个登录面下质询带 `sid` 与 `uid`、认证源按质询里的用户要口令；`oidc`、`serviceaccount` 两类凭据与两个自有端点 v0.3.0 不存在；Cluster API 与主机 provider 各行随 X1；ApprovalRequest 的计划摘要绑定随 v0.6；多集群两条策略只放 `session`（更严）。另记退路（K-39）；控制台登录到 v0.6 仍在主入口（K-45）。
11. §9.1：hub 侧 impersonator 令牌绑定到锚 Secret，hub 上成员角色的身份仍不绑定，成员集群上的令牌绑定到 `matr-agent-identity`（K-64）。
12. §9.2 与附录 B.2：mcp 身份的 `credential`、`scope` 收紧（K-91）；hub console 上限逐个列资源、身份状态除外（K-18），v0.3.0 不含子资源，`approvalrequests/status` 随 v0.6 的审批流加上（K-107）。
13. §10.1：`SubjectKind` 暂不含 PSA（K-47）。
14. §10.2：删除用户不留 15 天（K-46）。
15. §10.3：分片名的 `ws:` 前缀（K-25）；`matr:admin:*` 两行（K-26）；hub 侧前缀 `matr:hub:`、展平、按作用域对象的集群级授权、`globalRoleSubjects`（K-47）。
16. §10.4：具名作用域请求的组裁剪（K-47）。
17. §10.5：NamespaceClaim 的名字（K-81）。
18. §12.2：v0.3 不签 `mcp:write`（K-92）。
19. §15：第 12 行在退路下移到 v0.6（K-59）；“聚合标签受保护”一行改写（K-47）。
20. §8.3（2026-12-11 补）：`User` 条目必带 `notBefore`；同一用户可以有多条，以 `notBefore` 最晚的为准，“合并成一条 `User` 条目”即新建一条（K-104）。

**RFC 0002**

1. §4.2、§4.6：join token 带集群名（K-73）；恢复令牌前缀 `mrc1.`（K-3）。
2. §4.3：根重签为 `MaxPathLen: 1`（K-70）；网关隧道证书与网关中间 CA 带 ServerAuth（K-75）。
3. §6.4：规范排序键含 API 组（K-21）。
4. §7.1：`matr-agent-cache` 随 `/query` 才建，令牌绑定到 `matr-agent-identity`（K-13、K-59、K-64）。
5. §7.2：v0.3.0 纳管集群只支持完整档，v0.6 受限档的固定分片提案照 K-25 分通道命名（K-78）；护栏 3 在各档位一致，完整档上带写动词或敏感资源的全局、集群角色进 `system.admin`（K-47）。
6. §8.2：`TunnelReachable` 取自 `ClusterReport`（K-72）；不加 `status.profile`（K-74）；`status.capabilities.selfCheck[]`（K-14）。
7. §9.5：升级请求单独的内层 TLS，ALPN 只给 `http/1.1`（K-83）。
8. §9.6：128 只计长连接（K-87）。
9. §10.1、§10.3、§10.5、§10.6：v0.3.0 的缓存子集、响应里的 `scope`、候选超集、审计只写标准输出（K-59）。
10. §13.3：Hub 也建上报脚手架（K-15）；Hub 的护栏静态安装（K-27），护栏 5 在 hub 上带 `path=member` 条件（K-47）。
11. §16：各推迟行注明去向（K-77）。
12. 附录 B.5：`matr:gateway-token:agent`（K-71）；集群命名空间护栏的两条豁免（K-35）。
13. 附录 B.9：租户上限加 `namespaces delete` 与读扩展（K-28、K-76）。

**RFC 0003**

1. §11.1：上游工具改名为 `matr.<上游名>`（K-90）。
2. §4.2、§14.1：v0.3.0 不写 TrustRoot、Catalog `matrspace` 对象（K-101）。

**RFC 0004**

1. §5.4、§5.5：版本清单 digest 的定义（K-95）。
2. §6.2 O-04：离线软件源的签名做法（K-102）。
3. §7.1：v0.3.0 基础包只带 1.36，不带 kube-proxy 镜像（K-101）。
4. §7.2：路径与 artifactType 写定（K-97）。
5. §17.2：`pki init` 与 `pki publish` 拆开（K-48）；CRD 仍由 install.sh 安装（K-67）；不写 TrustRoot、Catalog（K-101）。

**总体设计**

1. 7.5、10.4、13.1 第 36 项：工具链 go1.27.5（K-1）。
2. 4.1：硬约束 4 的 v0.3.0 形态（K-59）；“实时性”一条：控制台仍轮询（K-89）。
3. 4.2：控制台登录到 v0.6 仍在主入口（K-45）。
4. 4.6：CRD 的安装方式照旧（K-67）。
5. 4.8：kubectl Web 终端推迟（K-89）。
6. 4.10：密钥模型、签名格式、包格式、SBOM、仓库形态 (a)、命名、离线软件源的签名、防降级（K-93–K-103）；v0.3.0 只出 amd64（K-101）。
7. 11.4：v0.3 的预发布阶段与命名（K-69）。
8. 第 6 节资源名：Cluster 的新字段与条件、`BundleDeployment`、`HubEpoch`（K-33、K-34）。
9. 修订记录与 13.1：新加一项记本决定记录（修订 9）。

---

## 七、写入（2026-12-10）

- 本文件；[验证索引](README.md)新增“2026-12-10 的决定（K-1–K-103）：v0.3.0 的实施计划”一节。
- `docs/plans/v0.3.0/`：整合计划与五份子系统规格。收进仓库时去掉了实验室服务器的地址与示例 IP、仓库里没有的虚拟机名与几处工作笔记的引用，计划里改了文件路径与状态行，其余照原文；补写 `query.md`；`README.md` 作索引。
- RFC、总体设计、RFC 索引与以前的决定记录原文都不改（第六节）。

---

## 八、复核后的修订（2026-12-11）

本记录合入 main 之后的复核找出几处与定稿 RFC 不合或自相矛盾的地方，批次 0 还没结束、共用接口还没冻结（文首“效力”），所以直接改条目原文，条目里注明“2026-12-11 修订”，改动列在这里。计划（[`plan.md`](../plans/v0.3.0/plan.md)）与 [`query.md`](../plans/v0.3.0/query.md) 同步改了。

| 条目 | 原文的问题 | 改成 |
|---|---|---|
| K-17 | 让 `admin` 范围的 PAT 用 `/registration/v1/`，所引的 RFC 0001 §4.1、§6.1 恰好相反：签发三种入网令牌只接受 `session`（带本次操作的重新认证）与新鲜的 `oidc`；§6.10 写明令牌不能再签出或延长凭据，§15 第 38 行要求令牌类凭据做凭据类条目被拒。v0.3.0 这条路径上只有 join token 与恢复令牌两个处理器，都是凭据类，原文等于让长期有效的 PAT 签出最终换成机器证书的令牌 | 认证链仍是 `{PAT, Session}`，两个处理器只收 `session` 加 `Matr-Reauth`，PAT 一律 403 `PersonalTokensCannotIssueTokens`；P3.6 的错投矩阵加“admin PAT 签 join token、恢复令牌 → 403”。向 RFC 对齐，不需要注记 |
| K-39 | “最小形态”只把凭据绑定到操作摘要（RFC 要绑定会话 ID、用户 UID 与摘要，§15 第 38 行要求换会话被拒）；`/oauth/reauth?op=<摘要>` 只带裸摘要，没有经 MAC 的质询与服务端写的操作说明，用户看不到自己批准的是什么，控制台源上的脚本可以为自己挑的操作取得重新认证；覆盖面只是 §6.10 清单的一小部分，也没写 admin 范围的 PAT 可做非凭据类行 | 照 §6.10 第 1–4 步：带 `reauth` 密钥 MAC 的质询（摘要、服务端写的说明、会话与用户），认证源只显示说明；凭据绑定 `sid`、`uid`、`op`，网关核对三者并以撤销条目保证一次性；清单按 v0.3.0 hub 上已有的全部内核 CRD 编译，凭据类行单独标出；与 RFC 的出入逐条列在 K-39 并记入第六节 |
| K-35 | 编译器的豁免条件是“object 或 oldObject 带标签”，编译器因此能先给不带标签的脚手架 RoleBinding 加标签、再删掉它 | 按操作：CREATE 看 object，UPDATE 要两者都带，DELETE 看 oldObject；envtest 加两行拒绝 |
| K-78 | v0.6 提案里的固定分片名不分通道，与 K-25 冲突，又排进了 RFC 0002 §7.2 的注记 | 分通道：`matr:impersonator:<ch>:groups:h00..h31` |
| K-60 | P3.4 的大小 | 随 K-39 加大 |

`query.md` 的三处改动（K-59 的范围内，条目原文不变）：回落判定按规则实际授予的动词探测（`get` 与按名字的 `list`），只有带名字的 `list` 权限的用户也得到 `409 NameOnly`；`/query` 沿用 `/clusters` 的集群解析闸门，只去掉 `ImpersonationReady`（`ClusterIDConflict`、删除中都 503；计划 §3.3 第 2 步同时写明 `/clusters` 对删除中的 Cluster 503）；投影对每种类型都去掉 `managedFields` 与 `kubectl.kubernetes.io/last-applied-configuration` 注解，ConfigMap 的值不再经这个注解进缓存。
