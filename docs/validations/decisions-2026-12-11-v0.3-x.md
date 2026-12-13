# 负责人授权代定的决定：v0.3.0 的后续工作流 X1–X4（2026-12-11）

负责人的授权照旧，原话都已记在之前的决定记录里：2026-12-07「全部需要我定的地方，全部按照呢推荐的最优方案定」（决定 H-12）；2026-12-09、12-10「持续推进到完整可部署发版，需要确认的全按你推荐的执行，不要让我中途提供任何资料」「推进到可完整发版项目官网+项目可一键部署脚本，中间需要我确认的全部按照推荐执行，先搞定x86的版本全套，不要问我提供资源」（[决定记录 2026-12-10](decisions-2026-12-10.md) 文首）。按这一授权，下面的决定由编排者按推荐定下，记作“负责人授权编排者按推荐代定”，不是团队评审。要负责人提供的事实或资源没有替负责人编造，列在第八节“只能由负责人办的事”，不作决定。

**来源**：v0.3.0 整合计划的第 12 节（[`plan.md`](../plans/v0.3.0/plan.md) §12，2026-12-11 加，2026-12-12 第二轮核对后修订，核对时的 main 是 `aa4572f`）与四份后续工作流的实现规格：X1 集群生命周期 [`lifecycle.md`](../plans/v0.3.0/lifecycle.md)、X2 可观测的最小形态 [`observability.md`](../plans/v0.3.0/observability.md)、X3 组件包 [`components.md`](../plans/v0.3.0/components.md)、X4 GPU [`gpu.md`](../plans/v0.3.0/gpu.md)，都收在 [`docs/plans/v0.3.0/`](../plans/v0.3.0/README.md)。计划 §12 是把四份规格互相对照、再与计划 §2、§3 对照的结果。裁定的规则照计划 §1 与 §12.1 首段：定稿 RFC 的正文优先；RFC 没写的，取权限更小或更统一的做法；RFC 自身前后不一的，写成带日期的决定。下文引用规格时简写为 lc（`lifecycle.md`）、obs（`observability.md`）、comp（`components.md`）、gpu（`gpu.md`）。

本记录是计划项 X0.0（计划 §12.3 批次 1）。决定按计划 §12 首版的日期 2026-12-11 计；12-12 的第二轮核对（XK25–XK46）一并收入；2026-12-12 写本记录时，又对着批次 0 合入后的 main（`68afb2e`）复核了一遍，结果是第一节末的 XK-47–XK-49 与“批次 0 合入后的状态”。

**编号**：

- XK-1–XK-46 与计划 §12.1 的冲突编号 XK1–XK46 一一对应：XK-1–XK-24 是 2026-12-11 的第一轮，XK-25–XK-46 是 2026-12-12 的第二轮。XK-47 起是写本记录时复核补的决定，计划里没有对应的编号。
- L-1–L-29、OB-1–OB-13、X3-D1–X3-D15、GX-1–GX-15 沿用四份规格各自 §2 的编号，规格与代码注释可以直接引用；本记录改了的地方在该条里写明。
- XD-1–XD-11 是计划 §12.7 列出、要在 X0.0 记下的决定，编号照计划。
- 引用写“决定 XK-n”“决定 L-n”等。几套编号互不相干：L-n 不是实验室的检查行 L-X2-n、L-X4-n，也不是实验室会话 L1、L5-a、L5-b；GX-n 不是 GPU 预检项 G-01–G-06；K-n 仍指 [2026-12-10 的决定记录](decisions-2026-12-10-v0.3.md)；RFC 0004 §6.2 的预检项（K-01、O-01 等）与这些都无关。

**效力**：

- 这些决定先于依赖它们的代码写下（决定 H-11“要改先写决定”）。RFC 与总体设计的正文这一轮不改，要补的地方列在第九节，由计划项 XD.6（计划 §12.3 批次 6）写进去；2026-12-10 记录第六节的注记仍由 P4.4 写。
- 优先顺序：2026-12-10 的决定记录（K-1–K-108）> 本记录 > 计划 §12 > 四份 X 规格。例外：本记录明写修订某条 K 的（第二节列出：K-7；K-39 的第 ③ 条），以本记录为准。计划 §12 与单份 X 规格不一致时，以计划为准（计划 §12 首段）。
- **冻结**：本记录合入即冻结计划 §12.2 的接口，即 §12.2.1 单一发布引擎（`internal/delivery/helmx`、`internal/delivery/bootstrap` 的签名与隐藏命令 `matrctl hub extension install|uninstall`）、§12.2.2 版本清单的内置行与校验、§12.2.3 的名字、§12.2.5 的合并规则、§12.2.6 的 X4 接口。冻结的是经本记录修订后的样子：§12.2.3 端点一行里的 `/registration/v1/hostpools/{p}/enrollment-tokens` 由 XK-47 修订，名字留给 v0.6，v0.3.0 的网关不提供它（404）；§12.2.4 的 P2.1 行（`registration.Handlers.HostPools`）与 P3.4 行同由 XK-47 取消（XK-37、XK-39）。§12.2.4 对各计划项的其余修订随该项合入生效，没合入的按该表的退路办。之后要改的，先补一条带日期的决定修订本记录，再改代码与计划，与 2026-12-10 记录对计划 §3 的做法相同。
- 四份 X 规格与计划 §12 按收进仓库时的原文保存；本记录改动它们写法的地方（XK-47–XK-49 等）不回改原文，以本记录为准：计划的状态格与计划目录的 [README](../plans/v0.3.0/README.md) 逐条点出被取代的段落。

---

## 一、计划 §12.1 的冲突裁定（XK-1–XK-49）

### 第一轮（2026-12-11，XK-1–XK-24）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| XK-1 | 镜像仓库的取值：X2 的 chart 用 `global.imageRegistry`（`<主机>/<前缀>`，再拼 `/images/…`）；X3 注入 `matrspace.imageRegistry`（`<主机>/<前缀>/images`）与 `matrspace.imagePullSecrets`（契约第 3、5 条）；X1 的生成器把镜像写成“`<hub 仓库>/matrspace/images/…@sha256`” | 一律用 `matrspace.imageRegistry` 与 `matrspace.imagePullSecrets`：RFC 0003 §3.6 定了这个键，§12.3 第 4 条要求阶段二的改写形式。每个扩展 chart（X1、X2、X4）渲染 `{{ .Values.matrspace.imageRegistry }}/<规范主机>/<路径>@<digest>`；取值为空时得到规范名，只供开发安装。内核 chart 不是扩展 chart，保留自己的 `global.imageRegistry`（供应链规格 §13 第 10 步） | RFC 0003 §3.6、§12.3；obs §5、§7；comp §5.4、§6.5；lc §0 第 2 条 | 无 |
| XK-2 | 内置组件怎样登记：obs §7 加 Go 文件 `internal/delivery/builtin/observability.go`；X3-D1 要求清单是签名的发版数据，不用 Go 表 | 取 X3-D1：X2.6 改为在 `hack/release/components.yaml` 里加行，不建 Go 文件 | X3-D1 | 无 |
| XK-3 | 一个扩展的两侧：`observability` 有 hub 侧发布（`observability`，后端）与成员侧发布（`observability-cluster`，vmagent），RFC 0003 §5.12 允许；X3 的一行只有一个 `side`，行名又要唯一 | 行的键改为（名字, 侧）。只有被物化的行（计划 §12.2.2）才有 `Bundle`：每个名字至多一个，名字即扩展名。X3-W4 的校验照改 | RFC 0003 §5.12；obs §7、OB-7；comp §5.2 | 无 |
| XK-4 | 同一个阶段一契约有三套 hub 侧安装：lc L-3 由 `matrctl hub lifecycle install` 调 Helm 命令行；obs §9 由 `lib/observability.sh` 跑 `helm upgrade --install`；X3 在 hubagent 里用 Helm 4 SDK，默认关闭 | **一个引擎**。RFC 0004 §17.2 第 7 步与 RFC 0003 §12.3 第 1 条都写“用 Helm 4 SDK”，X3-D7 定了字段管理者：<br>• X3 的 Helm 代码移到 `internal/delivery/helmx`（计划 §12.2.1），供 agent、hubagent 与新的隐藏命令 `matrctl hub extension install`（X3-W11）共用；<br>• 版本清单的行加 `bootstrap: true`，意为“安装时由该命令装到 hub 上”；<br>• X1 没有自己的安装命令：它的 webhook 证书钩子（L-2）经 `bootstrap.Register` 登记（XK-28；取代 2026-12-11 的“`hub lifecycle install` 包装”）；<br>• 扩展的安装路径都不用 Helm 命令行；内核 chart 仍按供应链规格 §13 第 10 步 | RFC 0004 §17.2 第 7 步；RFC 0003 §12.3 第 1 条；X3-D7 | RFC 0004 §17.2（第九节） |
| XK-5 | hub 自己的采集器：obs §7 的目标含 Hub 在内的每个集群；X3-D8 让 hub 安装身份默认关闭，Hub 的 BD 会停在 `Held/InstallerUnavailable` | 维持 X3-D8（权限更小；K-31“hub 上不给 cluster-admin”）：<br>• 集群侧的 `observability` 行 `bootstrap: true`，安装时就把 `observability-cluster` 装进 hub 的 `matr-ext-observability-cluster`；该行的目标是 `{members: true, hub: false}`；<br>• 管理员打开 `delivery.hubInstaller.enabled` 与 `includeHub` 时，hubagent 原地升级同一个发布，发布身份（RFC 0003 §5.12）与字段管理者（X3-D7）不变；<br>• X4 的行同此：GPU 栈只在打开 hub 安装身份时才装到 hub 集群上，文档写明 | K-31；X3-D8、comp R6；obs §7 | 无 |
| XK-6 | 生成的口令：X2 的 chart 用 `lookup` 加 `randAlphaNum` 让口令跨升级保持；X3 契约第 9 条禁止依赖 `lookup`，X3-D14 不许单个 chart 例外 | 平台扩展的 chart 一律不用 `lookup`：<br>• `observability-cluster`：vmagent `-httpAuth` 的口令每次渲染随机生成；没有客户端用它，vmagent 会重读 `file://` 形式的口令（obs §1）；<br>• `observability`：X2 的引导钩子在 `observability-backend-auth`、`observability-admin-keys` 不存在时建它们（计划 §12.2.1 `bootstrap.Register`），chart 经 `auth.existingSecret` 引用；开发用的 make 目标先用 `kubectl` 建 | comp §5.4 第 9 条、X3-D14；obs §5.1、§5.2 | 无 |
| XK-7 | 镜像的角色：X2 把两个镜像都标为 `hub-extension:observability`；X3 加了 `component:<名>`；供应链规格 §4.3 只允许 {`hub-system`, `member-system`, `hub-extension:<名>`} | X3-W4 把角色集扩为含 `component:<名>`，指被物化的行引用、由各集群从自己的仓库拉取的镜像：<br>• VictoriaMetrics：`hub-extension:observability`；<br>• vmagent：`component:observability` 加 `hub-extension:observability`（它也经引导安装跑在 hub 上）；<br>• `cluster-lifecycle` 的镜像仍按供应链规格 §4.3 的角色 | 供应链规格 §4.3；obs §9；comp §5.3 | 无 |
| XK-8 | 打包哪些 chart：X2 要新建 `hack/release/charts.list`；X3 的发版工具按 `components.yaml` 每行的 `chartDir` 打包 | `components.yaml` 是唯一的清单：每个不同的 `chartDir` 打包一次，不建 `charts.list`。X1 生成的 `charts/cluster-lifecycle` 是其中一行，`bootstrap: true`、`side: hub` | obs §9、§11；X3-W9 | 无 |
| XK-9 | 拉取凭据 Secret 的名字：X2 把 `matr-registry-reader` 复制进自己的命名空间；X3 用 `matr-registry-pull` | 每个扩展命名空间里都叫 `matr-registry-pull`，经 `matrspace.imagePullSecrets` 注入。成员上由 `matr-registry` 生成；引导安装与 hubagent 安装从 `matr-platform/matr-registry-reader` 复制 | comp §4.4；obs §9 | 无 |
| XK-10 | 谁建发布所在的命名空间：X2 的胶水脚本（`lib/observability.sh` 第 1 步）还是引擎（comp §7.3 第 7 步） | 一律由引擎建：服务端应用，字段管理者 `matr-extension`，PSA 取该行的 `podSecurity`，带标签 `extension.matrspace.com/name`。胶水脚本只准备主机 | comp §7.3；obs §9 | 无 |
| XK-11 | `delivery.matrspace.com/owner` 与 hub 护栏 13.11：`matr-guard-managed-objects` 在 hub 上静态安装（K-27）；引导安装以 hub 管理员的身份执行，13.11 不豁免它；X3 的 post-renderer 会给 chart 的 RBAC 对象加 owner 标签，13.11 就会拒绝 | post-renderer 只在 BD 驱动的应用里加 `delivery.matrspace.com/owner=component.<b>`，这些应用以豁免的 `matr-installer` 执行；引导安装只带 `extension.matrspace.com/name`。X3-W11 的 envtest 装上 hub 的准入策略，核对 13.11 放行带 PSA 标签的命名空间 CREATE、只在 UPDATE 时比较标签 | 租户规格 13.11；K-27；comp §7.5 第 4 步 | 无 |
| XK-12 | 网关的接缝：X2 要 `wire_observability.go`，X1 要 `wire_host.go`；P0.2 的 `wiringList()` 两个都没有 | P0.2 合入时没有带（2026-12-12 核对 main 仍如此），所以批次 1 的 X0.1 必须做：两个桩文件；`wiringList()` 里两项，排在 `machineWiring()` 之前；`hubDeps` 两个字段 `hostPlane`、`metricsWrite http.Handler`。P2.1 的 `wire_machine.go` 把这两个字段交给 `machine.Options.{Host, MetricsWrite}`（XK-13、XK-37）。批次 1 只有 X0.1 改 `hub.go`，之后没有项再改它 | K-55；obs §11；lc §3.2 | 无 |
| XK-13 | 机器面的钩子被要了两次：X2 要 `machine.Options.MetricsWrite` 与 `machine.ClusterFrom(r)`；X1 要导出的 `machine.Authenticator{Kind…}`、`ConnTracker.CloseIdentity` 与 `/host/v1` 的处理器 | 对 P2.1 的一次修订（计划 §12.2.4）：<br>• `machine.IdentityFrom(ctx) (Identity, bool)`，`Kind ∈ {agent, host}`（多集群规格 MC-06 的 `Identity`）；<br>• `Options.MetricsWrite http.Handler` 挂在 `POST /agent/v1/metrics/write`：只收 agent 类，为 nil 时 404，该路径请求体上限 4 MiB；<br>• `Options.Host http.Handler` 处理 `/host/v1/*`；<br>• 每类一个 `Authenticator`；<br>• `ConnTracker.CloseIdentity(kind, id)`。<br>X2 的 `ClusterFrom` 改为 `wire_observability.go` 里的适配 | obs §11；lc §3.2 | 无 |
| XK-14 | 集群解析的类型：X2 用 `constraints.go` 的 `gateway.ResolvedCluster`；计划 §3.3 用 P2.8 `WithClusterResolution` 给的 `clusterctx.Resolved` | 用 `clusterctx.Resolved`，在 `wire_observability.go` 里适配 | 计划 §3.3；obs §4.5 | 无 |
| XK-15 | agent 的扩展点：X2.8 要 manager 的“额外 Runnable”钩子与安装渲染器的“额外对象”钩子；X3 要 `registerPart`；P3.5 加 `query_rbac.go`。X3-W7、X2.8、P3.5 都会改同一批 agent 文件 | 对 P2.5 的修订：`install.RegisterPart(name, func(Params) ([]*unstructured.Unstructured, error))` 与 `agent.RegisterRunnable(name, func(Deps) (manager.Runnable, error))`，都在新文件的 `init()` 里调。`Deps` 提供本地客户端、hub mTLS 的 `*http.Client`、hub 基地址与身份是否就绪。仍要改的共用文件每批一个负责项（计划 §12.2.5） | obs §11；comp §9.1；计划 P3.5 | 无 |
| XK-16 | depguard：K-7 只让 agent 与网关共用 `internal/requestinfo`、`internal/proxyhdr`（另有已有的 `internal/assertion`、`internal/tunnel`）；X2 的 agent 要 `internal/observability/relay`，X3 要供应链与下发的库 | 修订 K-7（第二节）：agent 可以引用的共用包扩为 `internal/{requestinfo,proxyhdr,observability/relay}`、`internal/delivery/{content,helmx,componentname}`、`internal/supplychain/{oci,sigverify,trust}`；这些包与 `internal/requestinfo` 一样，不得引用网关或 agent 任何一侧，depguard 照 `shared-request` 规则的写法加行。P0.3 合入时没有带这些行（2026-12-12 核对 `.golangci.yml`），由批次 1 拥有 `.golangci.yml` 的 X2.1 加 | K-7；obs §4；comp §7 | 无 |
| XK-17 | 谁能读指标：租户规格的内置目录让 `cluster-view`（平台只读、集群只读都含它）有 `observability…/metrics get`；X2 的 OB-5 把阶段一限为平台管理员与集群管理员 | 取 OB-5：总体设计 4.1 与 RFC 0001 §11.3 写“阶段一只对平台管理员与集群管理员开放”。P0.6 合入时没有带这项改动（2026-12-12 核对：`cluster-view` 的 hubRules 仍含 metrics 的 get），由 X2.5 在批次 3 改 `internal/rbac/builtin/catalog.yaml`，并重新生成 P1.3 的金样（计划 §2.7）。发行说明写明：平台只读与集群只读用户不再能看指标 | 总体设计 4.1、11.3；RFC 0001 §11.3；租户规格 §5 | 租户规格 §5（随 X2.5） |
| XK-18 | 计划 §3.5 缺的名字：X3 说 `matr-system/matr-installer` 与 BD `component.<b>` 在 §3.5 里，其实没有；X1、X2 的名字也都没有 | 补进计划 §12.2.3，随本记录冻结 | 计划 §3.5 | 无 |
| XK-19 | 共用的行文件：同一批里多项都改 `hack/release/{images.lock,upstream.sha256,components.yaml,versions.env}` | 新的合并规则（计划 §12.2.5）：只追加行；变基冲突时两边都留，跑 `fetch-upstream.sh --update` 重新解析 digest；不手改 digest | 计划 §2.7 | 无 |
| XK-20 | 批次 3 的内容控制器：P3.2“替换 P2.7 的桩源”，X3-W6 同时改 `clustercontent_controller.go` 与 `setup.go` | P3.2 在 `internal/mcpceiling` 里面替换桩，不改 `internal/controllers/delivery/**`；后者在批次 3 归 X3-W6 | 计划 P3.2；X3-W6 | 无 |
| XK-21 | 自建成员拉组件镜像：X3 对 SelfBuilt 集群注入 hub 仓库，需要 P3.3 推 agent 时带仓库与信任参数；lc L-4 不给成员配 containerd 镜像源 | L-4 对系统镜像照旧。另外：<br>• X1 的 `ApplyNodeConfig` 写一条仓库主机项（不是镜像源）：`/etc/containerd/certs.d/<hub 仓库>/hosts.toml`，`ca` 取平台根，格式照供应链规格 §12.3；<br>• P3.3 的 `selfbuilt.go` 传 `install.Params.{Registry,Trust}`：hub 仓库、平台根、只读凭据与已验证清单里的签名者；<br>• 两处改动都归批次 5 的 X1-16，那时没有项拥有 `selfbuilt.go` | comp §1.1、§6.5；lc L-4 | 无 |
| XK-22 | GPU 测试的命名空间：X2 的 GPU 测试把合成的 exporter 放在 member-1 的 `matr-ext-gpu-cluster`；RFC 0003 §5.12 只在 hub 上用带 `-cluster` 的命名空间 | 成员上用 `matr-ext-<X4 的扩展名>`；测试从 X4 的行取命名空间；`matr-*` 命名空间里带注解的 Pod 都会被抓取（OB-8） | RFC 0003 §5.12；obs §10.3 G1 | 无 |
| XK-23 | 行数上限：X3-D15 每个版本至多 8 行，但只在引导时安装的行不产生 BD，也没有取值 Secret | 上限只计物化的行 | X3-D15；RFC 0002 §5.5 | 无 |
| XK-24 | 决定写在哪里：X2.0 写 `decisions-<日期>-observability.md`；X3-W0 写 `decisions-<日期>-x3.md`；X1 写“经 P0.0”，而 P0.0 已经提交 | 一份补充记录，即本文件（X0.0）：收 X1 的 L-1–L-29、X2 的 OB-1–OB-13、X3-D1–X3-D15、X4 的 GX-1–GX-15、XK-1–XK-46 与计划 §12.7 | 计划 §12.1 | 无 |

### 第二轮（2026-12-12，XK-25–XK-46：最终的 X1 规格与 X4 规格）

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| XK-25 | 内核的包引用扩展的 Go 类型：lc §9.10 让 `internal/hostagent/**` 引用 `providers/host/api/v1alpha1`；lc §7.2–§7.3 让 `hostregistration` 与 `hostplane` 按 `Host.spec.hostID`、`spec.identity.*` 建索引并读 `HostPool` 的批准策略。仓库 `.golangci.yml` 的 depguard 规则 `kernel` 禁止 `**/internal/**` 引用 `matrspace.com/matrspace/providers` | 规则不变：hub 内核要能在没有扩展时构建与运行（RFC 0002 §11.6：没有扩展时 `/host/*` 是 404，主机的 Enrollment 不处理）。<br>• hub 内核的 `internal/controllers/{hostregistration,lifecycle}` 与 `internal/gateway/hostplane` 以 `unstructured.Unstructured` 读 `Host`、`HostPool` 与 CAPI 的 `Cluster`，与 P3.3 读 `HostCluster` 的做法相同（MC-14）。GVK 与字段路径集中在一个内核文件 `internal/registration/hostref/hostref.go`（X1-4a）；`spec.hostID`、`spec.identity.machineID`、`spec.identity.productUUID` 与每个 MAC 的字段索引登记在非结构化的 `Host` 上；<br>• 主机 agent 是主机侧的制品，不属于扩展（RFC 0004 §17.7“不含…主机 agent”），也是 `HostTask` 唯一的客户端（RFC 0004 §5.5）。给它一条 depguard 例外：`**/internal/hostagent/**` 可以引用 `matrspace.com/matrspace/providers/host/api/...`，`providers` 下别的都不行；同一条规则另禁止它引用 `internal/gateway/**` 与 `internal/controllers/**`（计划 §12.2.5）；<br>• `internal/hostops/**`（含 `gpucheck`）仍不引用 `providers`；`cmd/**` 不在这条规则内，`matrctl host …` 与 `bootstrap_lifecycle.go` 可以引用 `providers/host/**`；<br>• P0.3 合入时没有带这些行（2026-12-12 核对），由 X2.1 在批次 1 与 XK-16 的行一起加 | 总体设计 3.2；RFC 0004 §17.7；RFC 0002 §11.6；`.golangci.yml` 的 `kernel` 规则 | 无 |
| XK-26 | 两套预检契约：lc §9.4 定义 `preflight.Check{ID(); Profiles(); Run(ctx, *Env) Result}`，结果为 `Pass\|Warn\|Reject\|Fixable\|Skipped\|Error`，X1-2 在批次 1 重构已有的 `hostops.Check{Name(); Run}`（`Pass\|Warn\|Fail\|Info\|Unsupported`）；gpu §7.1（X4.3，批次 2）按旧接口写 | 取 X1 的契约，它用 RFC 的词汇（RFC 0004 §6.1：处置“拒绝、告警、可修复”，档位 `Install`、`Upgrade`、`GPU`、`ControlPlane`、`Hub`）：<br>• `gpucheck` 实现 `preflight.Check`，ID `G-01`…`G-06`，档位 `GPU`；gpu 规格的 `Fail` 对应 `Reject`，`Info` 对应带原因的 `Pass`，“不适用”对应 `Skipped`；<br>• `matrctl gpu preflight -o json` 输出 `[]preflight.Result`，有任何 `Reject` 时退出码为 2；<br>• X1-2 定义常量 `ProfileGPU`、`ProfileHub`；X1-1 的 `PreflightProfile` 枚举含 `GPU`；<br>• X4.3 依赖 X1-2 | RFC 0004 §6.1；lc §9.4、X1-2；gpu §7.1、§7.2 | 无 |
| XK-27 | 自建主机的 GPU 档（gpu AM-8）：RFC 0004 §6.1 有档位 `GPU`；§19 写“阶段一 C 线交付…GPU 节点预检，检查项清单由 E 线提供”；§8.1 要求 containerd 配置启用片段目录，供 GPU 的容器工具包写入。lc 三样都没有 | 采纳，RFC 正文要求的：<br>(a) X1-3b 写的 `/etc/containerd/config.toml` 带 `imports = ["/etc/containerd/conf.d/*.toml"]`（RFC 0004 §8.1；0 人日）。`Reset` 与 `ApplyNodeConfig` 都不删 `/etc/containerd/conf.d/*` 与 `/etc/kubernetes/node-feature-discovery/features.d/*`，它们本来也不在 RFC 0004 §11.2 的白名单上；<br>(b) 新工作项 X1-19（批次 3，1 人日）。GPU 的声明是 Host 标签 `hosts.matrspace.com/gpu: "true"`，X1-1 的 API 不再改。provider 给带这个标签的主机的 `Preflight` 任务加档位 `GPU`；主机 agent 在这一档跑 `gpucheck`，G-03 查制品时用 `StageArtifacts` 的清单与仓库客户端；结果并入 `Host.status.preflight` | RFC 0004 §6.1、§8.1、§19；gpu §7.3、§15 AM-8；lc §9.7.3、§9.7.6 | RFC 0004 §19（第九节） |
| XK-28 | `hub lifecycle install` 包装与 `cluster prepare-selfbuilt`：计划 XK4、2026-12-11 的 C 线（`cmd/matrctl/{cluster_selfbuilt,hub_lifecycle}.go`）与 XI.5（“X1 第 10b 步”）都假定有包装命令；lc L-3 与 §3.3 AM-2 不要它 | 取 lc：一个引擎、一个命令（计划 §12.2.1）。`matrctl hub extension install` 安装所有 `bootstrap: true` 的行，`cluster-lifecycle` 在内；X1 的钩子在 `init()` 里登记（计划 §12.2.5）。<br>• X1 的命令都在 `matrctl host …` 下：X1-13 从批次 3 起拥有 P0.2 的占位 `cmd/matrctl/host.go`，另有新的 `host_*.go` 与 `bootstrap_lifecycle.go`（空白导入 `providers/host/bootstrap`）；<br>• `cmd/matrctl/cluster.go` 仍归 X3-W7；<br>• XI.5 只跑一次 `hub extension install` | lc L-3、§3.3 AM-2、§7.6 | 无 |
| XK-29 | 引导钩子的顺序：计划 §12.2.1 第 3 步原写“钩子、EnsureNamespace、ApplyCRDs、InstallOrUpgrade”；X1 的钩子要往发布命名空间写 webhook 证书 Secret、改 CRD 的 `caBundle`，X2 的钩子（XK-6）要往 `matr-ext-observability` 写 Secret，都要先有命名空间 | 顺序为 `EnsureNamespace` → 钩子 → `ApplyCRDs` → `InstallOrUpgrade`：<br>• 钩子拿到 hub 管理员的 `client.Client`，能读 `matr-pki-server` 与 `matr-pki`；<br>• `in.CRDs` 与 `in.Values` 可由钩子修改；<br>• X1 自己调用 `EnsureNamespace` 的退路不要了；<br>• X3-W11 的 envtest 核对这个顺序 | lc §3.2（X3-W11 行）、§8.2；XK-6 | 无 |
| XK-30 | 行的字段（角色、digest 的填写、运行时镜像与自有镜像）：lc §11.1 的行带 `roles: [hub-extension:cluster-lifecycle]`，并在 `hack/tools/release/**` 里“按 images.lock”填 chart 的 `images.*.digest`；comp §5.3 经 `images[]{ref, valuesPath}` 钉 digest，并推出 `component:<名>`；供应链规格 §4.3 把角色放在 images.lock 第 5 列；gpu AM-3 要不带 `valuesPath` 的条目、自有镜像的引用与按镜像的 `package` | images.lock 第 5 列是声明角色的唯一位置（供应链规格 §4.3），行不带 `roles`。X3-W9 的发版工具：<br>(a) 只经 `images[].valuesPath` 填 digest；<br>(b) 接受不带 `valuesPath` 的运行时条目、`hack/release/images.own` 里列出的自有镜像的引用（XK-31），以及按镜像的 `package`，如 `gpu:rocky9`（AM-3，+0.5 人日）；<br>(c) 核对每行引用的每个镜像都带该行蕴含的角色，缺了就让构建失败：`side: hub` 蕴含 `hub-extension:<名>`；物化的行蕴含 `component:<名>`；`side: cluster` 且 `bootstrap` 两者都蕴含（XK-7）。<br>X1 的行列四个镜像：三个 CAPI 控制器与 `matr-host-provider`，各带 `valuesPath: images.<键>.digest` | 供应链规格 §4.3；lc §8.1、§11.1；comp §5.3；gpu §4.3、AM-3 | 无 |
| XK-31 | 自有镜像与按变体分的包：X1 加 `matr-host-provider`（lc §4.1）；X4 加 `gpu-driver-repo-rocky9`，另有只供开发的 `matr-gpusim`；P2.11 的工具只构建固定的清单；gpu AM-4 要只追加的 `images.own`、images.lock 第 4 列写作 `<类别>[:<变体>]`、每个（类别, 变体）一个包，以及 `licenses/nvidia/` | AM-4 由 P2.11 承担（批次 2，+1 人日）：<br>• X1-10 往 `images.own` 追加 `matr-host-provider`：同一个 `hack/images/Dockerfile`，`BINARY=matr-host-provider`，角色 `hub-extension:cluster-lifecycle`；<br>• X4.7 追加 `gpu-driver-repo-rocky9`，它的构建上下文（软件源目录树）由 X4.7 的 `prebuild.d` 脚本生成；<br>• `matr-gpusim` 只由 `mk/gpu.mk` 的开发目标构建，`hack/verify-binaries` 把它列为只供开发（AM-5）。<br>退路：P2.11 没带时，由批次 4 里 `hack/tools/release/**` 唯一的负责项 X1-10 为两条流实现 AM-4 的各项，三个 `gpu*` 包在检查点 4 照样有；gpu 规格“X4.7 放到批次 5”的退路不要了 | lc §4.1、§11.1；gpu §6.1、§15 AM-4、AM-5 | 无 |
| XK-32 | 打包前的生成器与 `build.sh`：X1-10 要跑 `make lifecycle-chart`（生成的 chart 部分被 git 忽略），X4.7 要跑 `build-driver-repos.sh`；两者都在批次 4，那时 `build.sh` 没有负责项，会有两个人改它 | P3.8（批次 3，+0.25 人日）在 `matr-release assemble` 之前加一个循环，按字典序跑 `hack/release/prebuild.d/*.sh`；每个脚本可重复执行，只写本流自己的路径。<br>• X1-10 加 `prebuild.d/20-lifecycle-chart.sh`；<br>• X4.7 加 `prebuild.d/30-gpu-driver-repos.sh`。<br>退路：P3.8 没带时，X4.7 作为批次 4 唯一改 `build.sh` 的项加这个循环，X1-10 随之依赖它 | lc §8.1、§11.1；gpu §6.2、X4.7 | 无 |
| XK-33 | 元组里的 etcd：lc L-6 把成员与 hub 的 `ETCD_IMAGE_TAG` 由 `3.6.8-0` 改为 `3.6.17-0`（RFC 0004 §8.2 A：1.36 的元组钉 3.6.x 中不低于 3.6.11 的补丁）；计划 §12.2.5 只许追加行，批次 4 的 X 项又不得改 `beta.1` 的 hub | 由 P3.8 改值并换 images.lock 的那一行（批次 3，+0.25 人日）；P4.1 的 kubeadm 配置从元组设 `etcd.local.imageTag`（+0.25 人日）。这样 `beta.1` 的 hub 已满足 §8.2 A，`host-images` 包带同一个 etcd。退路：随批次 5 的 XI.5 改，绝不在批次 4 改；批次 5 之前实验室里不建成员。2026-12-12 核对 main 的 `versions.env` 仍是 `3.6.8-0` | RFC 0004 §8.2 A；lc L-6、§11.1、§3.2（P3.8 行） | 无 |
| XK-34 | 开发行的闸门与 K-69 的命名：comp §5.2 只在版本的预发布段以 `dev.` 或 `e2e.` 开头时接受 `e2e-*` 行，comp §13.4 构建 `v0.3.0-dev.N`；K-69 禁止这种名字（它排在 `v0.3.0-beta.1` 之上，会触发 K-103 的防降级），规定 `v0.3.0-alpha.1.<n>`、`v0.3.0-beta.<k>.<n>`、`v0.3.0-rc.<k>.<n>`；gpu 的 S3 与 X 的实验室构建都要在这样命名的构建里带开发行 | 闸门看签名清单里的一个字段，不看版本名：<br>• `Manifest.DevBuild bool`（`devBuild`）只由 `make release-dev` 写；<br>• `Validate` 拒绝 `e2e-*` 行，除非 `devBuild` 为真；<br>• `LoadVerified` 拒绝 `devBuild` 的清单，除非验证用的根是开发根（构建标签 `matrdevroots` 或 `MATR_DEV_TRUST_ROOTS`，供应链规格 §3.3），正式的二进制因此永远不接受它；<br>• 开发与实验室构建一律按 K-69 命名。<br>X3-W4 实现检查，X3-W9 写这个字段（0 人日） | K-69、K-103；comp §5.2、§13.4 | 无 |
| XK-35 | 特权行的按集群选择（gpu AM-2）：comp §5.1 只有 `BuiltinTargets{members, hub}`，覆盖项的默认 `clusterSelector` 是 `{}`，即选中所有成员 | 采纳（权限更小）：加 `BuiltinTargets.MemberSelector *metav1.LabelSelector`；覆盖项的默认值改为 `row.memberSelector ?? {}`（X3-W4、X3-W5；+0.5 人日）。`gpu` 行选 `gpu.matrspace.com/enabled: "true"` | gpu GX-3、AM-2；comp §5.1、§6.2 | 无 |
| XK-36 | 子 chart 的平台取值（gpu AM-1）：子 chart 读不到父 chart 顶层的 `matrspace` | 采纳：`helmx.PlatformValues` 把同一块另以 `global.matrspace` 输出（X3-W3，+0.25 人日）。行的取值、`Bundle.spec.helm.values` 的 CEL 与 `hub extension install --set` 都拒绝 `matrspace` 与 `global.matrspace` 两个键。包装 chart 自己的模板仍用 `.Values.matrspace.*`（XK-1） | gpu §5.2–§5.4、AM-1；计划 §12.2.1 | RFC 0003 §3.6（第九节） |
| XK-37 | 主机池令牌的路由：lc 在 XK-13 之外还要 P2.1 提供 `registration.Handlers.HostPools http.Handler` | 计划原定：加进对 P2.1 的修订（+0.25 人日），退路是 X1-4c 在批次 3 新建 `internal/gateway/registration/hostpools.go`。**按 XK-47，v0.3.0 不需要**：网关在 v0.3.0 不提供主机池令牌端点；P2.1 已加了的话，钩子保持为 nil（404） | lc §3.2（P2.1 行）、§7.3；XK-47 | 无 |
| XK-38 | P1.1 里与主机有关的细节：角色 `matr:controller-manager:pki` 的 `resourceNames` 要保留 `matr-ca-host`；P1.1 的 Enrollment `decision` 准入策略（console 通道加重新认证）只能匹配 `matr-cluster-*`，`matr-hosts` 里主机的 Enrollment 由 X1 的 H5 管 | 加进对 P1.1 的修订。退路：X1-12 在批次 3 改 `charts/matrspace/templates/{multicluster-rbac,admission-multicluster}.yaml`，这两个文件批次 3 没有负责项 | lc §3.2（P1.1 行）、§10.4 H5 | 无 |
| XK-39 | 主机入网令牌的重新认证：lc §7.3 对 `POST /registration/v1/hostpools/{p}/enrollment-tokens` 套用 `admission.requireReauth`（K-39），P3.4 的覆盖清单却没有它 | 计划原定：P3.4 把 `hostpools/enrollmenttokens create` 加进覆盖清单（0 人日），X1-4c 调用 P3.4 导出的网关检查，P3.4 延误时同样适用 K-39 的退路。**按 XK-47，v0.3.0 不加这一行**（没有这个端点）；端点随 v0.6 的控制台向导与 `matrctl login` 加入时，按凭据类的规则只收 `session` 加 `Matr-Reauth` 与新鲜的 `oidc`，并把这一行加进清单 | K-17、K-39；RFC 0001 §6.10；lc §7.3；XK-47 | 无 |
| XK-40 | XI.5 之前的 `hostAgentSHA256`：X1-4c 的令牌响应（批次 3）读 `matr-release.hostAgentSHA256`，而 XI.5 在批次 5 才加这个键 | 键不存在时不猜 digest：生成一行命令的 `matrctl host enroll-command` 拒绝执行，消息写明缺的键；kind 测试预置这个键。原写“端点省去 `hostAgentDigest`”，网关端点按 XK-47 不在 v0.3.0，规则落在命令上 | lc §7.3、§11.3 第 7 条；XK-47 | 无 |
| XK-41 | 夜间任务：X1（`test/lifecycle/kind`）、X2、X3、X4（`test/gpu/e2e`）都要 kind 的夜间任务；批次 4 里 `ci.yaml`、`Makefile` 与 `hack/lab/*` 归 P4.3 | 对 P4.3 的修订：夜间任务跑 `make test-e2e-components test-e2e-observability test-lifecycle-kind test-gpu-e2e`，各目标定义在各流自己的 `mk/*.mk`。退路：X1-17 在批次 5 为四条流加 `.github/workflows/x-nightly.yaml`。实验室的夜间任务（X1-17）由实验室的定时任务启动，每晚一种系统，kind 在跑时不跑 | lc §13.3、§13.4.5；gpu §12.3；计划 §12.2.4（P4.3 行） | 无 |
| XK-42 | X4 的实验室容量：gpu §12.4 要 4 台虚拟机（hub 与 Ubuntu、Rocky、Debian 三个成员）；2026-12-11 的 L5-a 用 3 台，hub 在 40 GiB 的 `ubuntu2404-off1` 上；`gpu*` 包的大小没人量过 | L5-a 合成一次会话、4 台虚拟机（计划 §12.4）：hub 是 L5-b 在 Ubuntu 上建的 `<xhub>`（4 vCPU、8 GiB、`--disk 128`，两次会话之间恢复到 `clean`）；成员是三台新建的 `--net offline` 虚拟机 `<m-ubuntu>`、`<m-rocky>`、`<m-debian>`（占位名，建时命名，[`hack/lab`](../../hack/lab/README.md) 只给已有的虚拟机定名）。qcow2 按需增长，量到的大小写进报告 | gpu §12.4；`hack/lab/README.md` | 无 |
| XK-43 | GPU 主机侧的工作归哪条线：RFC 0004 §19 与总体设计 11.3 写 C 线交付 Rocky 的驱动软件源与 GPU 节点预检，检查项清单由 E 线提供；gpu 规格把 X4.3、X4.7 派给 E 线 | 责任照 RFC：C 线负责人评审并验收 X4.3、X4.7 与 X1-19，计划 §8 的按线统计把这约 10 人日记到 C 线；人仍由 E 线出，以保护 X1 的关键路径。这是非技术的决定 | RFC 0004 §19；总体设计 11.3；gpu §16 | 无 |
| XK-44 | 批次 1 的编译断裂：X1-2 重构 `hostops.Preflight`/`ProbeSystem`，它们唯一的调用方 `cmd/matr-hostagent/main.go` 归批次 2 的 X1-3b | X1-2 在批次 1 另拥有对 `cmd/matr-hostagent/main.go` 的最小适配改动；X1-3b 在批次 2 重写该文件 | lc X1-2、X1-3b；仓库现状 | 无 |
| XK-45 | 同一批里多项改的登记文件：`internal/controllers/all/all.go` 在批次 2 有 P2.6（`rbac`）、P2.7（`hubagent`）与 X1-4a 加行，批次 3 有 X1-11；`cmd/matrctl/host.go` 在批次 3 被 X1-13 与 X1-4c 都用到 | `all.go` 只追加：每个新包一行导入，冲突时两行都留（计划 §12.2.5）。`host.go`：X1-13 先落一个子命令钩子 `addHostCommand(func() *cobra.Command)`，X1-4c 的 `host_enroll.go` 在 `init()` 里经它登记；这是流内的先后 | lc §3.3 AM-4；计划 P2.6、P2.7 | 无 |
| XK-46 | SSH 引导器用的 hub 地址：lc §8.7 第 6 步跑 `matr-hostagent install --hub-url <externalURL>`，没定这个地址从哪里来；扩展的取值只有 `provider.hubAddresses`，`matr-release`（供应链规格 §12.5）也没有地址键 | chart 取值 `provider.hubURL` 由 XI.5 设为 `--set cluster-lifecycle.provider.hubURL=<install.sh 的 --external-url>`，与内核的 `apiserver.externalURL` 同值（K-44）；Deployment `matr-host-ssh-bootstrap` 加参数 `--hub-url`。取值为空时 provider 拒绝 SSH 入网，条件 `HubURLUnset`，从不猜。X1-8 加取值，X1-9 加参数（0 人日） | K-44；lc §8.1、§8.7 | 无 |

### 写本记录时复核补的决定（XK-47 起，2026-12-12）

写本记录时把计划 §12 与四份规格再对照了一遍 RFC 正文、2026-12-10 的记录与批次 0 合入后的 main（`68afb2e`），找出三处要先定下来的地方。计划 §12 与规格原文不改，以这几条为准（文首“效力”）。

| # | 事项 | 决定 | 依据 | 影响的文档 |
|---|---|---|---|---|
| XK-47 | **主机池入网令牌的签发凭据**。lc §7.3 让 `POST /registration/v1/hostpools/{p}/enrollment-tokens` 受理 `authn.Chain{PAT(admin 范围), Session}`，lc §7.6 让 `matrctl host enroll-command` 以会话或 PAT 调它。RFC 0001 §4.1、§6.1 的验证方矩阵与 §6.10“网关自有端点上的操作”写明：签发三种入网令牌（join token、恢复令牌、主机入网令牌）只接受 `session`（带本次操作的重新认证）与认证时间新鲜的 `oidc`，令牌不能再签出凭据；K-17（2026-12-11 修订）对 join token 与恢复令牌已照此做。v0.3.0 的 `matrctl` 两样都没有（`matrctl login` 在 v0.6，K-45、K-39 ②），控制台也没有主机页面（L-11），照 lc 原文就只剩违背 RFC 的 PAT 一条路 | • 网关在 v0.3.0 **不提供**主机池令牌端点（`/registration/v1/hostpools/…` 一律 404）。v0.6 随控制台向导与 `matrctl login` 加入时，它是凭据类端点：只收 `session` 加 `Matr-Reauth`（K-39 的退路下是 5 分钟的新鲜登录，仍只收 `session`）与新鲜的 `oidc`；PAT 不论范围 403 `PersonalTokensCannotIssueTokens`；P3.4 的清单同时加 `hostpools/enrollmenttokens create`（XK-39）。<br>• v0.3.0 的脚本入网照 L-11 走本地的 hub 管理员 kubeconfig：X1-4c 的 `matrctl host enroll-command --pool P [--hostname H] [--ttl 2h]` 与其余 `matrctl host` 命令一样用 `--kubeconfig`（默认 `/etc/kubernetes/admin.conf`），不经网关。它核对 `HostPool` 存在；在本地生成 `mht1.<池>.<id10>.<secret43>`（L-7）；在 `matr-registration` 建哈希 Secret `ht-<id10>`（类型 `matrspace.com/host-enrollment-token`，标签 `registration.matrspace.com/kind: host`、`hosts.matrspace.com/mode: script`、`hosts.matrspace.com/pool: <池>`，给了 `--hostname` 时另有 `hosts.matrspace.com/hostname: <H>`；`data` 有 `secretHash`、`expiresAt`（默认 2 小时、上限 24 小时，RFC 0002 §11.2）、`issuedBy`（`SelfSubjectReview` 得到的用户名）、`issuedAt`）；读 `matr-platform/matr-release` 的 `manifestDigest`、`hostAgentSHA256`（缺了按 XK-40 拒绝）与 `matr-pki-public` 的入口指纹；打印 lc §7.6.2 的一行命令。令牌明文只打印一次，不写进任何对象。<br>• `--hostname H` 是 RFC 0002 §11.2“可选再绑定期望的主机名”：H 须是小写的 DNS-1123 标签（≤63，与 `Host.spec.hostname` 同一规则），不合规的命令直接拒绝。`hostregistration`（X1-4a）在 lc §7.2 第 1 步、与池的核对同处（消费令牌之前）检查：Secret 带这个标签且不等于 `reported.host.hostname` → `Denied/TokenMismatch`，令牌不消费，绑定的主机仍能用它。主机名是主机自报的，这个绑定防的是令牌用错了机器，不防持有令牌的冒名者；后者照旧由池的 `Manual` 批准与 RFC 0002 §11.2 第 5 步（控制面资格只由管理员设置）约束。lc §7.3 的请求体原有 `hostname`，却没有任何一步核对它，本条补上。<br>• 令牌的校验、一次消费与过期照旧由 `hostregistration` 处理（同一种 Secret，lc §7.1）；准入策略按 XK-48 放行本地管理员，不另加例外。lc §10.2 给网关的 `matr-registration` 里 secrets create（“host tokens, script mode”）与 `matr-platform` 里 `configmaps get [matr-release]` 只为这个端点而设，X1-12 不给。<br>• X1-4c（批次 3）的范围随之改为 `cmd/matrctl/host_enroll.go` 与它的测试，依赖 X1-4a（令牌格式与消费）与 X1-13（`addHostCommand` 钩子），不再依赖 P2.8、P3.4、X1-4b，不再建 `internal/gateway/hostplane/tokens.go`，也没有 `internal/gateway/registration/hostpools.go` 的退路；约 3 人日（原 4）。测试（envtest）：建出的 Secret 能被 `hostregistration` 消费一次；带 `--hostname` 的令牌被别的主机名使用时 `Denied/TokenMismatch` 且令牌未被消费，绑定的主机名随后能用它入网；缺 `hostAgentSHA256` 时拒绝；以会话或 PAT 访问 `/registration/v1/hostpools/…` 得 404（新测试文件放在 P2.1 已完成的 `internal/gateway/registration` 包里）。P2.1 的修订少 0.25 人日（XK-37）。实验室 Gate A3 不变。<br>• 计划里写这个端点的段落都以本条为准，原文不改：§12.1 的 XK37、XK39、XK40；§12.2.3 端点一行里的 `/registration/v1/hostpools/{p}/enrollment-tokens`（名字留给 v0.6）；§12.2.4 的 P2.1 行（`registration.Handlers.HostPools`）与 P3.4 行；§12.3 的 X1-4c 行与批次 3 冲突核对里它的两处；§12.6 里 P2.1、X1-4c 的人日。计划状态格与计划目录 README 列出这些段落。<br>• 安全性不收窄：hub 管理员 kubeconfig 本来就能读主机中间 CA 的私钥、直接签证书；PAT 这类长期令牌仍签不出任何凭据。对 RFC 0002 §11.2“经 `POST /registration/v1/hostpools/<池>/enrollment-tokens` 签发”一行，这是 v0.3.0 的出入，记入第九节。<br>未采用：照 lc 收 admin 范围的 PAT（违背 RFC 0001 §6.1、§6.10 与 K-17）；只建端点（v0.3.0 没有能满足它的客户端）；把脚本入网整个裁掉（总体设计 11.6 阶段一第 2 项允许，但走本地管理员的路以同等安全性保留了它；X1-4c 延误时再按 11.6 裁，只留 SSH 入网） | RFC 0001 §4.1、§6.1、§6.10；RFC 0002 §11.2；RFC 0004 §5.4；K-17、K-39、K-45；L-11 | RFC 0002 §11.2、RFC 0004 §5.4（第九节）；lc §3.2（P2.1 行）、§5.1、§7.2 第 1 步、§7.3、§7.6、§10.2（网关一行）、§14（X1-4c 行）与计划 §12.1、§12.2.3、§12.2.4、§12.3、§12.6 的上述段落（以本条为准） |
| XK-48 | **hub 管理员 kubeconfig 的身份**。多集群规格的准入策略一节写“凡带 `system:masters` 的请求放行，供 `matrctl` 与卸载”；lc §10.4 的 H4、H5、A1、P4 只放行 `system:masters`，并注明那就是“管理员 kubeconfig”（L-11）。install.sh 建的 hub 由 kubeadm 1.36 初始化，交给管理员的是 `/etc/kubernetes/admin.conf`（install.sh 还把它复制为 `/root/.kube/config`）；kubeadm 1.29 起这个文件的用户属于组 `kubeadm:cluster-admins`，由 kubeadm 建的同名 ClusterRoleBinding 绑定 `cluster-admin`，只有 `super-admin.conf` 带 `system:masters`（RFC 0004 §9.3 的 kube-vip 引导切换正是因为 init 期间 `admin.conf` 还没有权限）。照原文，`matrctl host ssh-credential`、`host action` 与 `Manual` 池的批准都会被拒 | 凡要放行“本地管理员”（本地 `matrctl`、卸载、L-11 的生命周期写入）的准入策略，条件写作 `'system:masters' in request.userInfo.groups \|\| 'kubeadm:cluster-admins' in request.userInfo.groups`：多集群规格的准入策略（P1.1；已经在做的按本条补）、lc 的 H4、H5、A1、P4（X1-12），以及以后同类的策略。只作破窗用、有意不放行日常管理员的策略只认 `system:masters`，例如 X3-D2 的 `matr-bundle-writers`（管理员经 chart 取值配置内置组件）。envtest 里放行的行用组 `kubeadm:cluster-admins` 的用户（测试里另绑 `cluster-admin`），不只用 `system:masters`；kind 的集群同由 kubeadm 建，用 `kubectl auth whoami` 核对一次组名，结果写进测试注释。v0.3.0 的生命周期只支持 install.sh 建的 hub（lc §1.2）；在已有集群上用 Helm 装的 hub，管理员身份各不相同，随 v0.6 的 `matrctl hub prepare --with-lifecycle` 改为 chart 取值 | kubeadm 1.29 起 `admin.conf` 与 `super-admin.conf` 分开；RFC 0004 §9.3；`hack/release/bundle/install.sh`；lc §7.6、§10.4；多集群规格的准入策略一节 | 多集群规格、lc §10.4（以本条为准） |
| XK-49 | **主机首次入网的主机 ID**（修订 L-21）。L-21 的前提是 P0.5a 的 CEL 规则要求 Host 主体带 `spec.subject.hostID`，所以让网关建 Initial Enrollment 时写一个新的 UUIDv4。P0.5a 复核的修复（main `b340e80`，2026-12-11）已改了这条规则：Host 主体只要求不带 `clusterID`，`hostID` 可有可无；批准时分配的 ID 写在新字段 `status.hostID`；spec 的 `hostID` 只给带原 ID 重新入网（RFC 0002 §11.3） | L-21 改为照 RFC 0002 §11.2 第 6 步原文“批准时分配”：<br>• 网关建 Initial 主机 Enrollment 时，`subject` 只有 `kind: Host`，不写 `hostID`；<br>• `hostregistration` 批准时生成 UUIDv4 写进 `status.hostID`，已写过的不再换（同一请求 ID 的重试得到同一个对象，也就是同一个 ID），按它签证书（URI SAN `matr:host:<status.hostID>`）；Initial 请求的 CSR 不得带 URI SAN；<br>• 轮询响应里的 `hostID`、provider 写的 `Host.spec.hostID`（lc §8.4.5）都取 `status.hostID`；<br>• Renewal Enrollment 的 `subject.hostID` 是证书里的主机 ID，名字 `host-renewal-<hex10>` 照旧；<br>• lc §5.1 第 4 步、§7.2 第 4 步、§7.3 的 `POST /host/v1/enroll` 一行按此读。<br>旧的 L-21 把主机 ID 放在不可变的 `spec.subject` 里；挪进 status 后不能只靠控制器的约定，网关的身份也有 `enrollments/status` 的 patch（为写 `firstSeenTime`，lc §10.2、多集群规格的网关 RBAC）。RFC 0002 §5.7 已承认失守的网关能经显式路径拿到机器证书，下面几条是纵深防御，补回 API 层面的不可变：<br>• **API**（X1-1，同在 `enrollment_types.go`）：`Enrollment` 根上加 CEL 转换规则 `!has(oldSelf.status) \|\| !has(oldSelf.status.hostID) \|\| (has(self.status) && has(self.status.hostID) && self.status.hostID == oldSelf.status.hostID)`，一经写入不能改也不能删；另加 `!has(self.status) \|\| !has(self.status.hostID) \|\| self.spec.subject.kind == 'Host'`。规则写在根上而不在 `EnrollmentStatus` 上，是因为经状态子资源去掉整段 `status` 时，类型上的转换规则不求值；状态子资源的更新同样要过根上的规则。X1-1 在 `internal/controllers/crds` 加 CEL 测试（新文件）：改、删 `status.hostID`，去掉整段 `status`，给 Agent 主体写 `status.hostID`，都被拒。<br>• **谁能写**（X1-12，内核模板 `lifecycle-hosts.yaml`，`failurePolicy: Fail`）：一条准入策略管 `enrollments/status` 的 UPDATE，`status.hostID` 由无到有时只放行 `system:serviceaccount:matr-platform:matr-controller-manager`。网关对主机 Enrollment 的状态写入照 lc §10.2 只有 `firstSeenTime`。`test/lifecycle/envtest/**` 加两行：以网关的 ServiceAccount PATCH 主机 Enrollment 的 `status.hostID` 被拒，PATCH `firstSeenTime` 放行。<br>• **控制器**（X1-4a）：只对 Initial 主机请求，`status.hostID` 只在 `hostregistration` 自己批准的那次状态更新里写，与 `phase: Approved` 同一次写入，带 `resourceVersion` 前提；之后才建身份对象、签证书。身份对象另带注解 `hosts.matrspace.com/enrollment: <Enrollment 名>`，重试时据此认出自己建的。批准前就已有 `status.hostID` → `Denied/HostIDPreset`；建身份对象前发现已有 `spec.hostID` 等于它的 `Host`，或已有不是本请求建的 ServiceAccount `matr-hosts/host-<id>` → `Denied/HostIDConflict`。两种情况都不签证书 | RFC 0002 §11.2 第 6 步、§11.3；main `b340e80`（`api/cluster/v1alpha1/enrollment_types.go`） | lc L-21、§5.1、§6.7、§7.2、§7.3、§10.4（以本条为准） |

### 批次 0 合入后，计划 §12.2.4 对批次 0 各项的请求落在哪里（2026-12-12 核对 main `68afb2e`）

| 项 | 请求 | 合入时带了没有 | 由谁做 |
|---|---|---|---|
| P0.2 | 网关桩 `wire_observability.go`、`wire_host.go` | 没有 | X0.1（批次 1，XK-12） |
| P0.3 | XK-16、XK-25 的 depguard 行 | 没有 | X2.1（批次 1） |
| P0.5a | `EnrollmentFacts.Host *HostEnrollmentFacts`、`EnrollmentStatus.HostName`、Initial 主机 Enrollment 的 CEL 规则（lc §6.7）；`ReportAgent.{RegistryEndpoint, TrustSigners}`（comp §4.3） | 没有；另有复核加的 `status.hostID`（XK-49） | X1-1、X3-W1（批次 1；各改各的文件，生成代码重新生成） |
| P0.6 | OB-5 的目录改动 | 没有（`cluster-view` 仍含 metrics 的 get） | X2.5（批次 3，XK-17） |
| P0.7 | 主机中间 CA | 有（`matr-pki/matr-ca-host`） | — |

---

## 二、与 2026-12-10 记录（K-n）的关系

本记录在后。下表前两行（K-7；K-39 的第 ③ 条）是修订，以本记录为准；其余是对照，K 条目不变。

| K | 关系 |
|---|---|
| K-7 | **修订**：agent 与网关共用的包扩为 XK-16 的清单，共用包都不得引用任何一侧；XK-25 另给 `internal/hostagent/**` 一条引用 `providers/host/api/...` 的例外 |
| K-39 | **修订**（第 ③ 条；其余各条不变）：原写 Cluster API 与主机 provider 各组的行“在 X1 把这些 CRD 装上 hub 时加入”，改为 v0.3.0 不加，随 RFC 0004 §21 的 `/apis` 行与控制台向导在 v0.6 加入（L-10、L-11）；P3.4 的表与风险等级检查不收它们（它们也不是内核 CRD），XK-39 的 `hostpools/enrollmenttokens create` 一行同样到 v0.6。理由：① v0.3.0 里这些资源经 `/apis` 到不了：它们不在 hub console 上限里（K-18），网关 `/apis` 只代理六个内核组（2026-12-12 核对 `internal/rbac/ceiling` 的 `kernelPlatformGroups`）；它们只能用本地 hub 管理员 kubeconfig 写（L-11），由 H4、H5、P1–P10 等准入策略约束。② 重新认证是网关的机制：质询、核对与附加信息 `matrspace.com/reauth` 都在网关上（K-39），本地管理员的写入不经网关，这些行在 v0.3.0 没有能保护的路径；不收进清单，也免得 P3.4 生成的准入策略 `matr-reauth-gated-writes` 碰到 L-11 依赖的本地管理员写入。③ RFC 0001 §15 第 38 行写“生命周期与恢复部分随对应能力进入”，这些资源经网关可达的能力在 v0.6 才有，那时按 §6.10 的清单加。2026-12-10 记录第六节 RFC 0001 第 10 条（P4.4 写入）里“Cluster API 与主机 provider 各行随 X1”照本条改写为随 v0.6；计划 §3 K39 一行的“CAPI/provider rows with X1”同此 |
| K-17 | 主机入网令牌同属凭据类；v0.3.0 不提供它的网关端点，脚本入网走本地管理员 kubeconfig（XK-47）。P3.6 的错投矩阵不加主机池一行，X1-4c 自己测 404 |
| K-31 | X3-D8 是 K-31 之外、默认关闭的例外：只有管理员显式打开 `delivery.hubInstaller.enabled` 时，hub 上的 `matr-system/matr-installer` 才绑 `cluster-admin`；hub 的进程内应用器本身仍用窄角色 `matr:applier-system:hub` |
| K-44 | `provider.hubURL` 取 `apiserver.externalURL` 的同一个值（XK-46） |
| K-50、K-52、K-58 | 批次 4 之后的整合项接着单一负责的规则：XI.5 改 `install.sh`、`uninstall.sh` 与 `hack/smoke-hub.sh`（P4.1、P4.2 之后），XC.5 改内核 chart 的共用文件（P3.C 之后） |
| K-67 | `cluster-lifecycle` 的 CRD 由 `matrctl hub extension install` 以服务端应用安装（`helmx.ApplyCRDs`，字段管理者 `matr-extension`）；内核 CRD 仍由 install.sh 安装 |
| K-69、K-103 | XK-34 落实：开发行看签名清单的 `devBuild`，不看版本名；X 的开发与实验室构建一律按 K-69 命名 |
| K-77 | 写“随 X3”的几项在 v0.3.0 由 X3 交付：`Component` 类、`matr-installer`、成员上的本地验签（X3-D4）；`Extension` 类与 `spec.adopts` 到 v0.6（X3-D3） |
| K-3 | 前缀登记表加 `mht1.`（L-7）；`internal/registration/token/doc.go` 列出它与供扫描的正则（P1.1 的修订） |
| K-51、K-100 | 成员的系统镜像以规范名钉住导入，另以 digest 名导入（L-4、L-26） |

---

## 三、X1 集群生命周期（L-1–L-29）

照 lc §2（XD-2）。L-1–L-20 出自早先的草稿，L-3、L-13、L-19 在定稿里改过，L-21–L-29 是定稿新加的；“澄清”是决定 H-11 所说“纠错与澄清直接改”的一类，其余是先于代码记下的实现取舍或推迟。计划 §12 的改动：XK-4、XK-28（没有包装命令，Helm 4 SDK 经 `matrctl hub extension install`）、XK-33（etcd 的值经 P3.8）；另有 XK-21（成员节点上的仓库主机项）、XK-25（hub 内核的包不引用 `providers`，主机 agent 例外）、XK-27（containerd 的 `imports`；`GPU` 档经 X1-19）。本记录另按 XK-49 改 L-21，按 XK-48 定 L-11 的管理员身份，按 XK-47 改脚本入网的签发。

| # | 决定 | 依据 |
|---|---|---|
| L-1 | Cluster API **v1.15.0**（core、CABPK、KCP；2026-12-08 发布；管理集群 1.34–1.37，工作负载集群 1.32–1.37）为基线，冻结时重选最新的 v1.15.x（决定 G-2）。Go 代码只引用模块 `sigs.k8s.io/cluster-api/api` v1.15.0（包 `core/v1beta2`、`bootstrap/kubeadm/v1beta2`、`controlplane/kubeadm/v1beta2`），不引用根模块 | 总体设计 7.5；计划 §11 第 4 条（依赖增长） |
| L-2 | **不用 cert-manager**。生成器去掉上游的 `Certificate`/`Issuer` 对象与 `cert-manager.io/inject-ca-from` 注解；X1 的引导钩子用 `matr-pki-server/matr-ca-server` 签三张 webhook 服务端证书（1 年），在 webhook 配置与 CRD 的转换段写 `caBundle`（平台根）。续期就是重跑 `matrctl hub extension install`（剩不到 30 天时续）；自检在剩不到 30 天时告警 | 计划 §10（cert-manager 到 v0.6）；K-48；RFC 0004 §17.2 第 7 步由 install.sh 承担（决定 R-3） |
| L-3 | （按 XK-4、XK-28）`cluster-lifecycle` 是版本清单的一行 `{side: hub, bootstrap: true, podSecurity: restricted}`，只由 X3-W11 的引擎安装。上游命名空间 `capi-system`、`capi-kubeadm-bootstrap-system`、`capi-kubeadm-control-plane-system` 改写为 `matr-ext-cluster-lifecycle`，改写后（类型, 命名空间, 名字）有重复时生成器报错。没有 `matrctl hub lifecycle install` 包装：证书的事由登记的钩子做，计划 2026-12-11 C 线的 `hub_lifecycle.go` 不要 | RFC 0004 §17.2 第 7 步；RFC 0003 §12.3；计划 §12.2.1 |
| L-4 | **澄清**：RFC 0004 §5.6“`imageRepository` 必须等于 hub 仓库里平台制品的路径”读作“等于签名清单为系统镜像记录的规范仓库”（`registry.k8s.io`）。成员的系统镜像像 hub 一样以规范名钉住导入（供应链规格 §14.1–§14.2）；成员不配系统镜像的 containerd 镜像源；XK-21 只为组件镜像加仓库主机项（批次 5） | K-51、K-100；供应链规格 §14.2 |
| L-5 | 成员的 Cilium 在发版构建时**预先渲染**：用 hub 所用的同一个 `chart/cilium` 1.20.5，取补测 S1 的取值（`kubeProxyReplacement: true`、`routingMode: tunnel`、`tunnelProtocol: vxlan`，另用哨兵值 `__MATR_K8S_SERVICE_HOST__`、`64999`、`__MATR_POD_CIDR__` 占住 `k8sServiceHost`、`k8sServicePort`、`ipam.operator.clusterPoolIPv4PodCIDRList`）、供应链规格 §14.2 的镜像键（`useDigest: false`、`pullPolicy: IfNotPresent`）与 `hubble.enabled: false`；gzip 压缩后放在 `cluster-lifecycle` chart 里。provider 按结构替换哨兵（lc §8.6.2）后以服务端应用写入；它不是成员上的 Helm 发布。关 Hubble 是因为 chart 生成的 Hubble TLS 材料只烘一次，会被所有集群共用 | RFC 0004 §10 适配表“安装方式随实现写定”“Hubble…随实现写定”；决定 H-6 让 `write-cni-conf-when-ready` 与 `agent-not-ready` 污点保持 chart 默认 |
| L-6 | （etcd 一项按 XK-33 经 P3.8）元组：成员（KCP 的 `etcd.local.imageTag`）与 hub 的 etcd 为 **`3.6.17-0`**（RFC 0004 §8.2 A 要求不低于 3.6.11；alpha 的 hub 跑的是 kubeadm 默认的 3.6.8-0）；**kube-vip v1.3.2**（Apache-2.0；照 §8.1 跳过 v1.3.0）；Kubernetes v1.36.8、containerd 2.3.8、Cilium 1.20.5 不变（决定 R-6）。新元组键 `clusterAPI`、`kubeVIP`（供应链规格 §5.1 预留），`versions.env` 里是 `CLUSTER_API_VERSION=v1.15.0`、`KUBE_VIP_VERSION=v1.3.2`（P3.8） | RFC 0004 §8.1、§8.2；决定 G-2 |
| L-7 | 主机入网令牌 **`mht1.<池>.<id10>.<secret43>`**，加入 K-3 的前缀登记表。哈希 Secret `matr-registration/ht-<id10>`，类型 `matrspace.com/host-enrollment-token`，标签 `registration.matrspace.com/kind: host`、`hosts.matrspace.com/mode: ssh\|script`、`hosts.matrspace.com/pool: <池>`、`hosts.matrspace.com/host: <Host 名>`（只用于 SSH）、`hosts.matrspace.com/hostname: <主机名>`（只用于脚本入网，可选，不等于上报的主机名即 `Denied/TokenMismatch`，XK-47）；`data` 有 `secretHash`、`expiresAt`、`issuedBy`、`issuedAt`。SSH 令牌的实际到期为 min(`expiresAt`, `creationTimestamp` + 15 分钟)，由控制器执行（准入策略读不到时钟）。脚本入网的令牌在 v0.3.0 由本地 `matrctl` 签发（XK-47） | RFC 0002 §11.2“形态与 join token 相同”；K-3 |
| L-8 | 系统扩展的第 8 条例外：`matr-host-ssh-bootstrap` 可以在 `matr-registration` 建主机令牌 Secret（准入策略核对类型、`ht-` 前缀、`mode: ssh` 标签与绑定的主机标签）。涉及受保护命名空间的例外（第 4、5、8 条，以及读公开的 `matr-platform/{matr-pki-public,matr-release}` ConfigMap）由**内核** chart（`lifecycle-exceptions.yaml`）渲染，不由扩展 chart | RFC 0004 §17.7（“本文已经知道的部分”）；RFC 0002 §11.2 |
| L-9 | **澄清**：后加入的控制面上，kube-vip 的清单在 `kubeadm join` 成功**之后**写入（RFC 0004 §9.3 第 3 步写在之前）。join 之前 `/etc/kubernetes/admin.conf` 不存在，不带类型的 `hostPath` 会在那里建出一个目录；验证 1 用的就是 join 之后的顺序 | spike/01 `manifests/files/v01-post-kubeadm.sh`；验证 1 §5.1 |
| L-10 | lc §1.2 列的推迟项照列，到 v0.6：CRD `HostClusterTemplate`、`HostRemediation`、`HostRemediationTemplate` 不装；恢复窗口、`Adoption` 与保留主机 ID 的重新入网；`RestartService`、`RenewCertificates`、`KubeadmUpgrade`、`EtcdSnapshot`、`EtcdRestore`、`CollectDiagnostics`、`UpgradeHostAgent` 七种操作（agent 答 `Rejected/Unsupported`）；`KubeVIPBGP`；`Hub` 时间源；自定义引导命令与文件；`nodeConfig`（审计策略、直连认证）；块设备与卷组的声明和擦除；升级、模板替换与 `rollout.after`；MachineHealthCheck 与 `HostRemediation`；hub 恢复的围栏；`/apis` 行与控制台向导；Helm 装的 hub 上的生命周期 | 总体设计 11.3、11.6；K-77 |
| L-11 | 生命周期对象由平台管理员用 **hub 管理员 kubeconfig** 写（`matrctl host …` 或 `kubectl`）；这个身份在准入策略里怎样认，见 XK-48。推迟：RFC 0004 §21 的 `/apis` 行、控制台向导、`matr-capi-*` 里编译出的 hub RBAC、`HostAction` 的重新认证 | 没有计划项负责它们；出口第 1 条不要求界面；RFC 0004 §4.1 对 `matr-capi-*` 已经用管理员 kubeconfig |
| L-12 | 重新入网 = `HostAction: ConfirmRetire`（agent 销毁私钥并卸载）+ 删除 Retired 的 `Host` + 以新的主机 ID 重新入网 | RFC 0004 §4.3“Retired → 重新入网”、§4.4；RFC 0002 §11.3 的同 ID 路径推迟 |
| L-13 | （定稿改过）网关经 `Host.spec.hostID` 上的字段索引解析主机证书（网关有 `hosts` 的 get/list/watch），从不读 `matr-hosts` 里的 Secret 与 ServiceAccount | 最小权限（RFC 0001 §4.1）；RFC 0002 §5.3 M1 |
| L-14 | 预检分两半：主机本地的在 `internal/hostops/preflight`；全平台或全集群范围的在 provider 的 hub 侧（I-01…I-05 的唯一性、N-05 的唯一性、N-08、N-10、T-02），并入 `Host.status.hubPreflight` | RFC 0004 §6.2（I-* “全平台唯一”）；一台主机看不到别的主机 |
| L-15 | D-01 **按文件系统**算：所需空间 = 落在同一文件系统上的各目录下限之和（控制面只有一个根文件系统时 50 + 20 + 20 + 10 = 100 GiB；工作节点 80 GiB）。实验室的主机虚拟机用 `--disk 128` | RFC 0004 §6.2 D-01 没写几个目录同在一个文件系统上的情形 |
| L-16 | S-01 平台自身的要求（决定 T-2）：`iptables`（任一后端；lc §9.7.6 删 `CILIUM_` 链要用）与 iproute2 的 `ip`、`tc`；可从离线软件源修复 | RFC 0004 §6.2 S-01、§11.2；决定 T-2 |
| L-17 | 接受 SELinux `enforcing` 与运行中的 firewalld（C-02、C-03），但验证 1 与补测 S1 都没有覆盖。事先定下的退路：Gate A 在 Rocky 9 上因它们失败时，提供要管理员授权的修复 `C-02:permissive` 与 `C-03:disable`，从不默认执行 | RFC 0004 §6.2；spike/01 `host/prep.sh` |
| L-18 | 只供测试的构建标签 **`matrhostsim`**（只在保留 X1-15 时）：让 `matr-hostagent` 跑在特权的 systemd 容器里，内核模块、swap、磁盘与 `/proc` 的检查改为 `Warn`，kubeadm 加 `--ignore-preflight-errors=SystemVerification,Swap`；P0.1 的 `hack/verify-binaries` 的符号检查让它进不了发版构建 | 计划 P0.1 对 `matrtesttime` 的做法 |
| L-19 | （定稿扩充）建好之后，`KubeadmControlPlane` 与 `MachineDeployment` 只能改 `spec.replicas`（与 `metadata`）；`spec.version`、`spec.kubeadmConfigSpec`、基础设施与引导模板的引用、`spec.rollout.after` 都不可改（准入策略；三个 CAPI 控制器的身份豁免）。没有滚动，`matrspace.com/NodeGate` 无可把守，v0.3.0 不用 `readinessGates` | RFC 0004 §12.2 第 6 条（取最严的形式）；总体设计 11.3 C 线阶段二 |
| L-20 | 内核控制器 `internal/controllers/lifecycle` 把平台 `Cluster` 上的 `access.lifecycle.matrspace.com/*` 标签同步到 CAPI `Cluster` 与命名空间 `matr-capi-<c>`，CAPI 的 Cluster 删除后删 `matr-capi-<c>`；它以非结构化对象读 CAPI 的 `Cluster`（XK-25） | RFC 0004 §4.1、§4.6 删除第 5 步；P3.3 两样都不做 |
| L-21 | （本记录按 XK-49 修订）主机 ID 照 RFC 0002 §11.2 第 6 步在批准时分配：Initial 主机 Enrollment 不写 `spec.subject.hostID`；`hostregistration` 批准时生成 UUIDv4 写进 `status.hostID`，按它签证书；`status.hostID` 一经写入不能改也不能删（CEL），只有 `matr-controller-manager` 能写（准入策略），批准前已有值或与已有主机冲突即拒绝。定稿原写“网关建 Initial Enrollment 时往 `spec.subject.hostID` 写一个新的 UUIDv4，批准时才成为主机 ID”，它的前提（P0.5a 的 CEL 要求 Host 主体带 `hostID`）已由 `b340e80` 去掉 | RFC 0002 §11.2；main `b340e80` |
| L-22 | v0.3.0 的 `Host.spec.storage.dataPaths[]` 只收目录；设备与卷组的声明和块擦除（RFC 0004 §11.2）推迟到 v0.6（CEL 拒绝 `device`） | 实验室证明不了擦除（`hack/lab` 不能挂第二块盘） |
| L-23 | 主机读平台制品：内核在 `matr-platform` 建 Role 与 RoleBinding，给组 `system:serviceaccounts:matr-hosts` 对 Secret `matr-registry-reader` 与 ConfigMap `matr-release`、`matr-pki-public` 的 `get`（`resourceNames`）；网关的主机白名单恰好放这三个 GET | 供应链规格 §12.5 把主机凭据的发放留给本规格；只读凭据只能读签名的公开制品 |
| L-24 | **没有 DNS 时解析 hub 的名字**：agent 的配置有 `hub.url`（TLS 名）与可选的 `hub.dialAddress`（`ip:port`），主机不靠 `/etc/hosts` 也能连到 hub。成员上的 Pod（`matr-agent`）经 provider 管理的 CoreDNS `hosts` 块解析 hub 的名字，内容取自 `HostCluster.spec.dns.hosts`；`spec.dns.upstreams` 为空时 CoreDNS 不配 `forward`（离线时它会因“no nameservers found”崩溃，alpha 的 `fix_offline_dns` 即为此） | RFC 0004 §6.4；`hack/release/bundle/install.sh` 的 `fix_offline_dns` |
| L-25 | kubeadm 的离线设置：`nodeRegistration.imagePullPolicy: Never`（确定性补全填空值，别的值拒绝）；`--ignore-preflight-errors=FileExisting-conntrack,FileExisting-socat,FileExisting-ethtool,FileExisting-tc,FileExisting-ebtables,FileExisting-iptables`（与 alpha 的 hub 同一张表）；`initConfiguration.skipPhases` 含 `addon/kube-proxy`，KCP 带注解 `controlplane.cluster.x-k8s.io/skip-kube-proxy`（准入策略要求） | RFC 0004 §8.1、附录 A 第 8、27 条；alpha `install.sh` 的 `kubeadm_init` |
| L-26 | **digest 引用**：`ImportImages` 给每个镜像起两个名字 `<仓库>:<标签>` 与 `<仓库>@<平台 digest>`，都钉住。以 `名字@digest` 引用的 Pod（P3.3 用 `--agent-image` 给的 `matr-agent`）离线时也要命中 CRI 的镜像缓存。containerd 2.3.8 的 CRI 能否把 digest 引用解析到只按标签导入的镜像**未核实**，由 kind 测试 `TestImportedDigestRefResolves`（lc §13.3 K0）定论；能解析的话，第二个名字也无害 | K-51；供应链规格 §14.2 |
| L-27 | v0.3.0 不做 hub 恢复：`/host/v1/info` 的 `release` 为 `{epoch: HubEpoch/current, released: true}`，只要存在任何 `Recovery` 对象就是 `released: false`（失败即关）。agent 照样实现 RFC 0004 §5.5 完整的纪元规则 | K-77（恢复一族推迟）；main 上 `Recovery.spec` 是空的 |
| L-28 | `StageArtifacts` 安装节点运行时（containerd、runc、CNI 插件、crictl、kubeadm/kubelet/kubectl、单元文件与 containerd 配置，配置带 XK-27 的 `imports`），因为钉住的导入要有运行中的 containerd。`Reset(Reclaim)` 删镜像与已暂存的制品（RFC 0004 §11.2），回收的主机在下次认领前重新暂存 | RFC 0004 §5.5、§7.3、§11.2 |
| L-29 | 预先暂存：provider 让 `Available` 的主机保持预检有效（结果不早于 `--preflight-max-age`，默认 1 小时），并为该版本的默认 Kubernetes 版本暂存好。认领时的 `Preflight` 另加对等探测（加入的控制面探测运行中控制面的 2379、2380、6443）与 VIP 的 ARP 探测（首台控制面） | RFC 0004 §6.2 N-07、N-09（“认领后、引导前”）、§4.4 第 2 条 |

---

## 四、X2 可观测的最小形态（OB-1–OB-13）

照 obs §2（XD-3），两处改动：OB-12 里 hub 的一半成为常规路径（XK-5）；obs §7 的 Go 登记改为 `components.yaml` 里的行（XK-2）。

| # | 决定 | 依据 | 未采用 |
|---|---|---|---|
| OB-1 | **后端与采集器**：VictoriaMetrics 单节点与 vmagent，社区版 **v1.158.0**，`-scratch` 镜像，自写的最小 chart `charts/observability` 与 `charts/observability-cluster`。不用 VictoriaMetrics operator，不用 CRD，不用 Grafana | 总体设计 §5（VictoriaMetrics；单节点加强制标签过滤，13.1 第 29 项）、7.5（社区版）；计划 §7 X2 行；v1.158.0 是第一个修好 extra_filters“或”合并的版本 | `victoria-metrics-k8s-stack`（operator 与 CRD 会让 RFC 0003 §12.3 第 2 条变复杂；Grafana 是 AGPL，总体设计 §5 排除）；阶段一用 OTel Collector（总体设计 §5 把它留给阶段二的扩展，“抓取方式…在可观测扩展设计里定”；下面的写入路径是与采集器无关的 remote-write，扩展以后可以换采集器） |
| OB-2 | **写入凭据与路径**：RFC 0001 §3.1 的采集器主体 `matr:collector:<ID>` 在阶段一落为“agent 代采集器写”。凭据是本集群的 agent 机器证书，用在新的机器端点 `POST /agent/v1/metrics/write`；网关的审计主体记 `matr:collector:<ID>`，经由 `matr:agent:<ID>`。vmagent 到中继的认证，是对受众为 `matrspace.com/metrics-relay` 的投射令牌做 TokenReview，令牌要绑定 Pod，期望的 SA 固定。写代理删掉客户端带来的保留标签，盖上 `cluster_id`。**扩充决定 H-5**：agent 的 TokenReview 权限也用来认证中继（RFC 0002 §7.1 注记）；RFC 0002 §6.1（连接 (2) 承载指标上传）与 §5.1（机器端点）各加一行 | RFC 0001 §3.1“待可观测扩展设计”；总体设计 4.1“写入：…按集群签发的凭据…覆盖写入…集群标签，丢弃客户端自带的同名…标签”；沿用已有的、按集群可吊销的凭据，不新增证书种类与签发流程；RFC 0002 §5.1“机器端点只接受机器证书”不变 | 单独的采集器证书（新的入网种类，Secret 要分发到扩展命名空间）；每个集群一个放在 Secret 里的持有者令牌（生成的内容是 ConfigMap，RFC 0002 §6.4）；vmagent 以 `-remoteWrite.label` 直写后端（客户端自报身份，与总体设计 4.1 相悖） |
| OB-3 | **网关上的 hub 内部指标中继端口**（`:9440`，Service `matr-metrics-relay`，明文 HTTP），只收 hub 集群自己的 vmagent 发来的 `POST /api/v1/write`（TokenReview，固定 SA）。这是 RFC 0001 §4.1 的内部监听与 peer 端口之外第三个 hub 内部端口 | 单集群模式没有 agent 证书（RFC 0002 §13.1）；在机器端点上收持有者令牌会破坏 RFC 0002 §5.1 | hub 的指标直写后端（后端的 NetworkPolicy 就得放第二个客户端） |
| OB-4 | **读取接口（阶段一）**：<br>• `/ext/-/observability/` 下三个 GET：`query`、`query/{id}`、`access`；<br>• 只有固定查询，只有集群范围；<br>• 参数严格白名单，响应重新序列化为自己的格式；<br>• 在 hub 上对 `matr-cluster-<名>` 里 `observability.matrspace.com/metrics` 的 `get` 做访问检查，经 `selfsar`（K-16），允许与拒绝都缓存 10 秒，键照 RFC 0001 §11.4 第 6 点；<br>• 个人访问令牌要 `read` 或更高的范围，且不受限或限于 `cluster:<该集群>`；<br>• MCP 令牌一律拒绝，没有 MCP 工具（MCP 规格【延】）；<br>• 项目与企业空间范围、用户 PromQL 的白名单改写、日志与告警都到阶段二（总体设计 4.1、11.3） | RFC 0001 §11.1、§11.3；总体设计 4.1 阶段一的形态 | 让用户 PromQL 经强制标签的改写器（按设计在阶段二） |
| OB-5 | **阶段一谁能读指标**：只有 GlobalRole `platform-admin`（经 `platform-manage` 的 `*`）与 MemberClusterRole `admin`。具体：RoleTemplate `cluster-view` 去掉 `observability.matrspace.com metrics get`；新增 RoleTemplate `cluster-metrics-view`（层级 Global、Cluster；hubRules `[{apiGroups: [observability.matrspace.com], resources: [metrics], verbs: [get]}]`），并入 MemberClusterRole `admin`。平台只读与集群只读在 v0.3 看不到指标。P0.6 没有带，由 X2.5 在批次 3 改（XK-17） | 总体设计 4.1“阶段一…只对平台管理员与集群管理员开放”、11.3 A 线；RFC 0001 §11.3 | 保留租户规格把它放在 `cluster-view` 的做法（只读用户能看指标，与阶段一的原文相反） |
| OB-6 | **网络**：<br>• hub 的 `matr-ext-observability`：入站与出站都默认拒绝；唯一的放行是内核发布命名空间里带 `app.kubernetes.io/name=matr-apiserver` 的 Pod → VictoriaMetrics `:8428/TCP`；<br>• 成员侧的命名空间：入站默认拒绝；<br>• 都用标准的 `networking.k8s.io/v1` 策略，由 Cilium 执行；<br>• 后端要 basic auth（口令 Secret 经带 `resourceNames` 的 Role 只有网关的 SA 能读）；vmagent 开 `-httpAuth`；<br>• 只有 ClusterIP，不用主机网络。<br>在已有集群上用 Helm 装的 hub，“CNI 执行 NetworkPolicy”仍是设计要求的安装前提（总体设计 4.1 网络；§5“mTLS … 用 NetworkPolicy 限定入站”） | 总体设计 4.1、§5 社区版表 | CiliumNetworkPolicy（绑定 CNI；标准策略就够） |
| OB-7 | **名字**：<br>• 扩展名 `observability`（RFC 0003 §3.8 的一方名字）；<br>• hub 发布 `observability`，命名空间 `matr-ext-observability`；<br>• 成员发布 `observability-cluster`，命名空间 `matr-ext-observability`，hub 集群上为 `matr-ext-observability-cluster`；<br>• 每个对象带标签 `extension.matrspace.com/name: observability`；<br>• 镜像以阶段二改写形式的 `@sha256` 引用（RFC 0003 §12.3 第 1、3、4 条）；<br>• hub 的存储：自举的 hub 上用本地 PV（hub 上没有存储供给器） | RFC 0003 §5.12、§12.3；决定 R-3（hub 没有 StorageClass） | 把后端打进 `matrspace` chart（阶段二收编不了发布名 `matrspace`） |
| OB-8 | **抓取范围**：<br>• kubelet 的 `/metrics/resource`（全部序列）与 `/metrics/cadvisor`（只留 `machine_cpu_cores`、`machine_memory_bytes`）；<br>• 带注解 `observability.matrspace.com/scrape: "true"` 的 Pod，**只**在匹配 `^(kube-system\|matr-.*)$` 的命名空间里，`honor_labels: false`；<br>• 不用 node-exporter（要主机访问，破坏 restricted PSA），不用 kube-state-metrics；<br>• kubelet 的 TLS 默认 `insecure_skip_verify: true`（kubeadm 默认的 kubelet 服务端证书是自签的）；服务端证书由 CA 签发时，用 chart 取值 `kubelet.caFile` 校验。这是集群内部一处已知的完整性局限 | 总体设计 4.1“集群内由采集器按数据来源打命名空间等标签，不采信应用自报的同名属性”；阶段一的最小集合 | 经 apiserver 的 `nodes/proxy` 抓取（这个权限可以在 kubelet 上 exec） |
| OB-9 | **序列身份只用不可变的集群 ID**（`cluster_id`），不存集群名标签。名字在删除后可以重用（RFC 0002 §4.1），按名字过滤会让重建的集群看到旧集群的数据；已删除集群的数据随保留期过期，之后选不到 | 硬约束 3（同一集群）；RFC 0002 §4.1 | 名字与 ID 都存 |
| OB-10 | **GPU 序列**：固定查询接受 dcgm-exporter 4.9 及以后的名字，用 `or` 回落到 4.9 之前的名字。v0.3 只用合成的序列证明（没有 GPU 主机，那是负责人的资源） | GPU operator v26.7.3 带 dcgm-exporter 4.9.0（obs §1） | 写死一代命名 |
| OB-11 | **保留与容量**：`-retentionPeriod=15d`，PVC 20 GiB，1 个副本；不降采样、不备份（社区版；总体设计 §5“降采样 不提供”“vmbackupmanager 属企业版”）。阶段一接受 hub 重装时丢数据 | 总体设计 §5 | — |
| OB-12 | （按 XK-5 改）规格原写“X3 延误时的退路：hub 的成员侧由 X2 的安装胶水 `helm upgrade --install observability-cluster` 装”。改为：hub 的成员侧一律是 `bootstrap: true` 的集群侧行，由 `matrctl hub extension install` 装进 `matr-ext-observability-cluster`（同一个发布名与命名空间，hub 安装身份打开时 hubagent 原地升级）；这是常规路径，不再是退路。X3 延误时，成员的退路照旧：成员集群管理员按文档 `helm install`。出口第 7 条不受影响，读写两条路径都与 vmagent 怎样装上无关 | 计划 §7（X3 是 X2 的前提）；XK-4、XK-5 | 让 X2 等 X3 |
| OB-13 | **失败即关**：后端没有配置时，`Handlers.Observability` 保持 nil（现有的 501）；后端不可达时，有权的调用者得 503，无权的仍得 403（访问检查在前）；写代理连不上后端时返回 503 带 `Retry-After`（vmagent 在磁盘上缓冲） | — | — |

---

## 五、X3 组件包（X3-D1–X3-D15）

照 comp §2（XD-4），改动：X3-D1 扩出 `bootstrap`（XK-4）、`memberSelector`（XK-35）与清单的 `devBuild`（XK-34），行的键为（名字, 侧）（XK-3）；X3-D15 只计物化的行（XK-23）；平台取值另以 `global.matrspace` 输出（XK-36）。

| # | 决定 | 未采用 |
|---|---|---|
| X3-D1 | 内置 Component 清单放在根签名的 `ReleaseManifest.builtinBundles[]`（新的顶层字段，结构见 comp §5.1，加上计划 §12.2.2 的字段）。hub 只渲染 `matr-platform/matr-release` 所指清单里的行；每行的 chart digest 都是同一份清单里的制品 | 编进 controller-manager 的 Go 表（digest 仍要清单；开发与实验室的行要构建标签；X2、X4 得改控制器代码） |
| X3-D2 | v0.3.0 的 `Bundle` 只有平台内置的：准入策略 `matr-bundle-writers` 只让 `matr-controller-manager`（与破窗用的 `system:masters`，XK-48）建、改、删。管理员经 chart 取值 → ConfigMap `matr-builtin-bundles` 配置（启用、选择器、含 hub、排除、取值） | 现在就让管理员写 Bundle（要为非发版的 chart 设计信任、分批滚动与版本记录） |
| X3-D3 | 随扩展框架推迟到 v0.6：`Extension` 类、`spec.adopts`、分批滚动（B 线阶段二，总体设计 11.3；RFC 0002 §6.7）、版本记录 ConfigMap、`overrides[]`、`valuesFrom[]`、`secretsFrom[]`、`clusterSets`、`source.inline`、`artifactType ∈ {manifests, extension}` | — |
| X3-D4 | 成员上 Component chart 一律要有效签名；`Cluster.spec.agent.artifactVerification: DigestOnly` 在 v0.3.0“存而不用”。给纳管集群的仓库灌内容，支持的做法是 `matrctl mirror push`（带引用者）；文档写明 Harbor 复制会得到 `SignatureUnavailable`（验证 10） | 现在就照 DigestOnly 办（要一条新的 hub → agent 通道传这个开关） |
| X3-D5 | agent 上核对发布身份，比 RFC 0002 §6.3 对 Component 的要求严：成员上只能是（`<b>-cluster`, `matr-ext-<b>`）；hub 上是这一对但命名空间为 `matr-ext-<b>-cluster`，或 `side: hub` 的（`<b>`, `matr-ext-<b>`）。不符时 `Verified=False/ReleaseIdentityMismatch`。RFC 0003 §12.3 第 1 条的“或该扩展将要申明的命名空间”v0.3.0 不提供 | 原样信 `spec.helm`（有缺陷的 hub 可能指向 `kube-system`） |
| X3-D6 | 命名空间的 PSA 级别取自该行的 `podSecurity`（默认 `baseline`），作为平台注入的取值 `matrspace.namespace.podSecurity` 下发；agent 自己建发布命名空间并打标签（XK-10）；v0.3.0 不给 Component 命名空间默认拒绝的 NetworkPolicy（vmagent 这类组件要入站；X4 另加按 Pod 的策略，GX-15） | chart 自带 Namespace 对象；Helm 的 `CreateNamespace`（不带标签） |
| X3-D7 | Helm 服务端应用的字段管理者固定为 `matr-helm`（`kube.ManagedFieldsManager`，进程全局，两个二进制都设）；CRD 的字段管理者为 `matr-extension`（RFC 0003 §12.3 第 2 条）。两个名字都是阶段二收编的契约 | Helm 的默认值（二进制名，agent 与 controller-manager 不同） |
| X3-D8 | hub 的 `matr-system/matr-installer` 绑 `cluster-admin`（RFC 0002 §7.2 完整档、§13.2），只在 `delivery.hubInstaller.enabled=true`（默认 `false`）时渲染；controller-manager 的令牌 Role 只点名这个 SA。关闭时，指向 Hub 的 BD 报 `Held/InstallerUnavailable`。这是 K-31 之外、默认关闭的例外（第二节） | 一直打开（controller-manager 被攻破即默认得到 hub 的 cluster-admin）；手工收窄的 hub 角色（GPU Operator 这类 chart 要集群范围的 RBAC，经防提权规则实际等于 cluster-admin） |
| X3-D9 | agent 的契约版本仍是 `1`（`/agent/v1/info` 的范围 `[1,1]`，多集群规格）。Component 属于契约 1，因为 v0.3 不承诺升级；X3 之前的 agent 报 `Held/Unsupported`，由 `Bundle.status.problems` 显示 | 升到 2 |
| X3-D10 | 拉取来源 = agent 本地的 Secret `matr-system/matr-registry`（随 agent 安装，RFC 0002 §6.4“由 agent 按本集群的配置补上”；凭据“由成员集群管理员在安装 agent 时提供”）。取值里的镜像仓库由 hub 按集群注入：Managed 取 `Cluster.spec.registry.endpoint`（必填），Hub 与 SelfBuilt 取 hub 仓库（RFC 0003 §3.6）。agent 在 `ClusterReport.status.agent.registryEndpoint` 报自己的地址；两边都知道而又不同时，内容控制器冻结该集群（`RegistryMismatch`）。`spec.registry.caBundle`、`pullSecretRef` 仍只作信息 | agent 读 `Cluster`（RFC 0002 §5.4 x-04 禁止） |
| X3-D11 | v0.3.0 的 chart 漂移：每 10 分钟（±20%）取已部署发布清单里的对象，缺了对象且 `driftCorrection: Enabled` 时以同样的输入做一次 Helm upgrade；字段级漂移与按标签 watch 的纠正推迟。健康状况在同一时刻用 kstatus 重算 | 逐个对象做服务端应用的试运行比较（API 调用更多、边界情况更多） |
| X3-D12 | 硬杀留下的 `pending-*` 发布从不自动强行解锁（与 RFC 0003 §5.14 对扩展控制器的规则相同）：`Failed/HelmPending`，消息点名该发布；恢复由集群管理员 `helm rollback` 或 `helm uninstall`。agent 每次 Helm 动作之前在本地清单里写进行中的标记，消息据此说明是不是 agent 自己被中断的 | 重启时自动回滚 |
| X3-D13 | 因事实跳过时从不删已有的 BD：`IncompatibleKubernetesVersion`、`ClusterFactsUnknown`、`RegistryNotConfigured`、`RegistryMismatch`、`DependencyNotTargeted` 让 BD 原样冻结；只有选择变化（未被选中、被排除、Hub 未点名、Bundle 删除或停用）才删（随之卸载） | 任何跳过都删（上报短暂缺失就会卸掉组件） |
| X3-D14 | 内置 chart 必须满足 Component chart 契约（comp §5.4）；post-renderer 执行其中第 2–4、6 条 | 逐个 chart 的例外 |
| X3-D15 | 每个版本至多 8 行内置行（每个集群命名空间的 Secret 配额 250，RFC 0002 §5.5；2 个版本 × 8 行至少留出 16 个）；按 XK-23 只计物化的行 | — |

comp §2 列的 RFC 注记（RFC 0002 §6.2、§6.3、§6.7、§7.3，RFC 0003 §12.3）并入第九节，由 XD.6 写入，不再经 P4.4。

---

## 六、X4 GPU（GX-1–GX-15）

照 gpu §2（XD-9），三处改动：预检契约用 X1 的（XK-26，见 GX-11）；AM-4 由 P2.11 承担，退路改为批次 4 的 X1-10（XK-31）；GPU 主机侧的工作按 RFC 0004 §19 由 C 线负责（XK-43）。GX-13 的判定规则事先登记，看到结果之后不再重新解释。

| # | 决定 | 依据 | 未采用 |
|---|---|---|---|
| GX-1 | **一行 `gpu`**（扩展名 `gpu`，由 X3-W9 在 `policy.firstPartyExtensionNames` 里保留）。成员发布 `gpu-cluster`，命名空间 `matr-ext-gpu`；Hub 上 `gpu-cluster` 在 `matr-ext-gpu-cluster`。NFD 用 GPU Operator 自带的子 chart（NVIDIA 与 v26.7.3 一起测的版本）。已经跑着 NFD 的集群不得被选中，除非管理员在该行的覆盖取值里设 `gpu-operator.nfd.enabled: false`；这一设置作用于所有被选中的集群（文档写明） | 总体设计 10.4（测过的组合作为一个整体发布与升级）；X3-D15 的行数预算；RFC 0003 §5.12 的名字；XK-22 | NFD、GPU Operator、HAMi 各一行（三个发布要排序、三个命名空间，排除其中一个时 `dependsOn` 会冻结）；留作 AM-1 不被采纳时的退路 |
| GX-2 | **阶段一用 `hami` 模式，不共享**：GPU Operator `devicePlugin.enabled: false`；HAMi `deviceSplitCount: 1`、`deviceMemoryScaling: 1`、`deviceCoreScaling: 1`；不建 ResourceQuota、Kueue 或 HAMi 的配额对象。模式是该行的取值（全平台一种）；按集群的模式 CRD（`ai.matrspace.com`）与准入时的互斥随算力套件到 v0.6（一个 chart 只渲染一种模式，互斥在结构上成立）。有 GPU 节点的集群换模式要先清空这些节点（总体设计 4.9 C“清空并重建”） | 总体设计 4.9 C（“阶段一即按 `hami` 模式安装，只交付发现与监控；共享与配额在阶段二打开”）、11.5 | 阶段一默认 `nvidia-device-plugin`（v0.6 会被迫重建 GPU 节点池，设计正是要避免这一点） |
| GX-3 | **按集群选择加入**：`defaultEnabled: false`；该行默认的成员选择器为 `gpu.matrspace.com/enabled: "true"`（AM-2、XK-35）。Hub 集群只在打开 `delivery.hubInstaller.enabled` 且 `includeHub` 时（XK-5）。被选中的集群里，GPU 节点自动识别，后加的节点也是 | 计划 §12.2.2、§12.2.6 第 2、4 条；特权的栈不该落到每个集群上 | 每个集群都装 NFD，再由 hub 自动给集群打标签（默认到处都有特权 DaemonSet；要新的上报字段与 hub 控制器） |
| GX-4 | **驱动的交付**：`driver.nvidiaDriverCRD.enabled: true`、`deployDefaultCR: false`；CR `matr-ubuntu2404`（预编译，`version: "595"`，nodeSelector 系统 ID `ubuntu`、VERSION_ID `24.04`）与 CR `matr-rocky9`（编译，`version: sha256:<595.91.07-rocky9>`，`repoConfig: gpu-driver-repo-rocky9`，nodeSelector 系统 ID `rocky`、VERSION_ID 的主版本 `9`）。AlmaLinux 9 与 Debian 13 的 GPU 节点不匹配任何 CR，必须预装驱动（总体设计 7.3） | 总体设计 7.3；RFC 0004 §19 G-02；gpu §1 的上游事实 | ClusterPolicy 里只用一个驱动镜像（一个 digest 服务不了两个系统族）；Ubuntu 也走编译路径加 apt 源（设计倾向预编译；推迟） |
| GX-5 | **Ubuntu 的预编译驱动镜像按标签引用**，经 hub 仓库（`<仓库>/nvcr.io/nvidia/driver:595-<内核>-ubuntu24.04`）。这是 RFC 0003 §3.6 的 `split` 情形（“不能的，只把仓库字段改写…保留原标签”），也是 `charts/gpu` 里 X3 契约第 8 条唯一的例外。完整性：标签与 digest 的对照在根签名的清单里，`matrctl mirror verify` 核对；只有 `matr-import` 能写 hub 仓库（K-99）。控制台与文档把它们列为“镜像未钉 digest” | RFC 0003 §3.6；上游在预编译驱动下拒绝 digest（gpu §1） | Ubuntu 上钉 digest 的编译路径（要第二条离线软件源流水线；与总体设计 7.3 的倾向相反） |
| GX-6 | **Rocky 的离线软件源**是镜像 `registry.matrspace.invalid/matrspace/gpu-driver-repo-rocky9:<版本>`（`FROM scratch`：`matr-reposerver` 加 `/repo`，内有厂商签名的 RPM 与 `createrepo_c` 元数据），放在包 `matrspace-gpu-rocky9-<v>-amd64` 里，由 `matr-ext-gpu` 里的 Deployment 与 ClusterIP Service 提供。软件源的 ConfigMap 覆盖驱动容器的 `/etc/yum.repos.d`，开 `gpgcheck=1`，Rocky 的公钥放在同一个 ConfigMap 里（K-102 的规则：厂商签名，加签名清单里的元数据摘要）。内核覆盖 = 供应链规格的离线软件源所带的每个 Rocky 9 次版本的 GA 内核，加冻结时最新的勘误内核，始终含实验室的内核 `5.14.0-687.10.1.el9_8.0.1.x86_64` | 总体设计 4.10（`gpu` 包里带分发版变体的驱动源）、7.3、11.3 C 线；K-102 | 在集群里提供 `osrepo` OCI 制品（服务器要仓库凭据与仓库 CA，组件命名空间里没有）；主机路径上的软件源（驱动容器挂不到） |
| GX-7 | **HAMi 的设置**：`devices.nvidia.runtimeClassName: nvidia`、`createRuntimeClass: false`（RuntimeClass `nvidia` 由 GPU Operator 建；总体设计 4.9 C 对 GPU Operator 25.10 及以后写的就是这个办法）；`devicePlugin.gpuOperatorToolkitReady.enabled: true`；`devicePlugin.nvidiaNodeSelector: {nvidia.com/gpu.deploy.device-plugin: "true"}`（由 GPU Operator 自动设置，设备插件因此保持自动，也尊重 operator 按节点的退出）；两个 Service 都是 `ClusterIP`；webhook 跳过 `kube-system` 与 `matr-system`；kube-scheduler 镜像**按 Kubernetes 次版本各钉 digest**（1.36 取元组里的 1.36 补丁，现在是 `v1.36.8`；1.37 取冻结时最新的 1.37 补丁），按 `.Capabilities.KubeVersion` 选，不支持的次版本渲染 `fail`；该行 `compatibility.kubernetesVersions: ">=1.36.0-0 <1.38.0-0"` | 总体设计 4.9 C、4.10（“含 HAMi 调度器自带的 kube-scheduler 镜像…不按 digest 固定”，这里改为钉住）；GPU Operator 26.7 验证过 Kubernetes 1.33–1.37（总体设计 7.5） | HAMi 默认的 `gpu: "on"`（要手工打标签，与“自动识别”相反）；按集群版本取标签的 kube-scheduler（不钉，离线不安全） |
| GX-8 | **dcgm-exporter**：注解 `observability.matrspace.com/scrape: "true"`、`observability.matrspace.com/port: "9400"`；`serviceMonitor.enabled: false`（没有 Prometheus Operator）；默认的计数器；`enablePodLabels: false`、`enablePodUID: false` | obs §5.2 的契约、OB-8、OB-10；计划 §12.2.6 第 3 条 | 自定义计数器（X2 的查询只用默认的） |
| GX-9 | **v0.3 关掉的 GPU Operator 组件**：MIG manager、独立的 DCGM、node-status-exporter、GDS、GDRCopy、vGPU manager 与 device manager、sandbox/kata/vfio/cc、DRA（`gpuCluster.deployCR: false`）、`operator.upgradeCRD: false`、`operator.cleanupCRD: false`、`psa.enabled: false`（PSA 由 X3 设）。关掉的组件 `repository/image/version` 置空，ClusterPolicy 里没有未钉住的镜像串 | 总体设计 4.9 C（阶段一只做发现与监控；DRA 在 1.0 之后）；X3 契约第 4、8 条；租户护栏 13.11 禁止改命名空间的 PSA 标签 | 上游默认（CR 里有用不上的镜像，钩子 Job 以外来的字段管理者写 CRD） |
| GX-10 | **控制台**：X4 在 X2 的监控模块里加 GPU 节点表，GPU 面板的显示条件扩为“有 GPU 节点或有 GPU 序列”。数据取自以用户自己的身份发的 `GET /clusters/<c>/api/v1/nodes?labelSelector=nvidia.com/gpu.present=true`（硬约束 1、5）。受众与 X2 相同（OB-5：平台管理员与集群管理员） | 总体设计 11.4 第 4 条、11.5（内置模块按扩展点编写）；obs §8 | hub 侧的 GPU 清单接口或新的 ClusterReport 字段（不需要：Nodes 与 `profile.capacity` 已经有） |
| GX-11 | （按 XK-26 改）**预检**：G-01…G-06 照 gpu §7，ID 稳定，实现 X1 的 `preflight.Check`（档位 `GPU`；`Fail` 记为 `Reject`，`Info` 记为带原因的 `Pass`，不适用记为 `Skipped`）。自建主机：由 X1 的 `Preflight` 任务在 `GPU` 档执行（X1-19，XK-27）。纳管集群：平台不在它们的主机上运行代码，`matrctl gpu preflight` 只作提示并写进文档，负责人验收时运行它 | RFC 0004 §6.1、§19；总体设计 7.1（纳管：平台不改其节点配置） | 经集群内的特权 DaemonSet 跑主机检查（在纳管集群上新开一个特权面） |
| GX-12 | **模拟只供开发**：行 `e2e-gpu-sim` 只在 `components.dev.yaml` 里（发版清单拒绝 `e2e-*` 行，按 XK-34 看 `devBuild`）；`matr-gpusim` 只由 `make release-dev` 与 e2e 构建，永不进发版包；模拟在 kind 里从不跑驱动容器（共用宿主内核） | comp §5.2；安全 | `charts/gpu` 里带模拟开关（一个能宣告假 GPU 的正式 chart） |
| GX-13 | **证据与事先登记的退路**：出口第 4 条只凭负责人在真实硬件上的验收报告（gpu §13）报“满足”。事先登记：`hami` 模式下 A5、A6 或 A9 失败，而同一台主机在 `nvidia-device-plugin` 模式下每步都通过时，v0.3.0 以 `nvidia-device-plugin` 作为该行的默认，发行说明写明以后改到 `hami` 要重建 GPU 节点池（总体设计 4.9 C 的原文规则）。别的失败一律让第 4 条保持未满足。不在看到结果之后再决定怎样解读 | 总体设计 4.9 C；决定 R-1；XD-6；项目事先登记的做法（决定 S-1…S-5） | 凭模拟宣布满足 |
| GX-14 | **在启用时接受 NVIDIA 条款**：`gpu` 各包在 `licenses/nvidia/` 下带 NVIDIA 的许可文本；除非在该行的覆盖取值（`delivery.builtinBundles.gpu.values`）里设 `nvidia.licenseAccepted: true`，chart 渲染 `fail`。启用这一行的管理员就是接受条款的人（总体设计 4.10“随包附协议，安装时由用户确认”；13.1 第 30 项：不等法务意见即发布） | 总体设计 4.10、10.6、13.1 第 30 项、13.2 第 5 项 | 在 `matrctl mirror push` 时询问（导入不是安装，总体设计 4.10） |
| GX-15 | **`matr-ext-gpu` 里的 NetworkPolicy**（X3-D6 默认不设；X4 加按 Pod 的）：dcgm-exporter 的 `:9400` 只放 vmagent；软件源服务器的 `:8080` 只放 `matr-ext-gpu` 里的 Pod；HAMi 设备插件的 Pod 不收入站。不设整个命名空间的默认拒绝：HAMi 的 webhook 由 kube-apiserver（主机网络）调用，HAMi 自己的文档提醒很多 CNI 匹配不到这种流量（`failurePolicy: Ignore` 会让 HAMi 被悄悄跳过） | 总体设计 4.1（“指标后端没有绕过网关的访问入口”；dcgm-exporter 会暴露别的租户的 Pod 名）；HAMi 的取值文档 | 命名空间默认拒绝（apiserver 在主机网络上时 webhook 会坏） |

---

## 七、计划 §12.7 的决定（XD-1–XD-11）

| # | 决定 |
|---|---|
| XD-1 | XK-1–XK-46 照计划 §12.1 的裁定（第一节）；XK-47 起是本记录的复核 |
| XD-2 | X1 的 L-1–L-29 照 lc §2，计划 §12 的改动与本记录另加的改动见第三节首段 |
| XD-3 | X2 的 OB-1–OB-13，两处改动见第四节首段 |
| XD-4 | X3-D1–X3-D15，改动见第五节首段 |
| XD-5 | `beta.1` 不暴露任何指标面：内核 chart 的 `observability.enabled` 在 XC.5 之前默认 `false`，可观测的两行在批次 5 才进正式的 `components.yaml`（X2.6）。`beta.1` 不装任何 X 组件，`/ext/-/observability/` 保持 501 |
| XD-6 | 版本命名：<br>• 批次 4 之后打 `v0.3.0-beta.1`，不变（K-69）；<br>• 检查点 6 之后打 `v0.3.0-beta.2`，由一个 `v0.3.0-beta.1.<n>` 候选重建（K-69）；<br>• **在 Alma 9（出口第 1 条）与 GPU 主机（第 4 条）上有证据之前，不打 `v0.3.0`**。理由同决定 R-1 与计划 §0 第 1 条。<br>不建议为了迁就现有的实验室改写第 1、4 条；那本身要一条 H-11 的决定 |
| XD-7 | （2026-12-11 已满足）X4 的规格已写成，X4 各项排在批次 2–5（计划 §12.3） |
| XD-8 | （2026-12-12 已满足）X1 的规格完整，它的工作项取代原来的“线”。计划 §12.3 之外的 X1 文件，要先修订计划该节 |
| XD-9 | X4 的 GX-1–GX-15，改动见第六节首段 |
| XD-10 | 批次 4 里加发版数据的 X 项（X1-10、X2.11、X4.1、X4.7、X4.8）只在检查点 4 的候选提交固定之后合入；K-69 从那个提交重建 `beta.1`，`beta.1` 的制品因此正是检查点 4 测过的东西。这几项的检查点 4 行跑在合入后代码树的开发构建上 |
| XD-11 | 检查点 6 不等 RFC 0004 §22.2“每种系统连续 5 晚全绿”的门槛：门禁报告写明每种系统、每条路径达到的晚数；“第 1 条在三种系统上满足”只在门槛达到之后才说，可能晚于 `beta.2`。不建议降低门槛（H-11） |

---

## 八、只能由负责人办的事（不代定）

这些是事实、资源或要负责人本人办的事，不在授权代定的范围内；与 2026-12-10 记录第五节重合的照那里的编号。

| # | 事项 | 出处 | 谁在等 |
|---|---|---|---|
| 1 | Alma 9 的虚拟机与镜像（`hack/lab` 现在没有） | 2026-12-10 记录第五节第 5 项；lc §13.5 | 出口第 1 条在 Alma 9 上的证据与每周装机 e2e；`v0.3.0` 的打标签（XD-6） |
| 2 | 一台带 NVIDIA 数据中心 GPU 的主机，并照 gpu §13 跑验收（`hack/gpu/acceptance.sh`），提交 `docs/validations/x4-gpu-acceptance.md` | 2026-12-10 记录第五节第 6 项；GX-13 | 出口第 4 条；`v0.3.0` 的打标签（XD-6） |
| 3 | 检查点 6 的候选用负责人的密钥签（密钥仪式与保管） | 2026-12-10 记录第五节第 1 项；计划 XG.6 | `v0.3.0-beta.2` |
| 4 | 可选：一台外部负载均衡器，用来端到端证明 `ExternalLB` 端点模式 | lc §13.5；计划 §12.5 | 出口第 1 条里 `ExternalLB` 那一半；不提供时报告照写“未证明” |

---

## 九、待补到 RFC 与总体设计的注记（由 XD.6 写入）

这一轮不改 RFC 与总体设计的正文。下列注记由计划项 XD.6 写进去（带日期、注明决定编号），写时各文文首状态格记一笔；纠错与澄清直接改，改契约或设计取舍的按本记录的决定写。

**RFC 0001**

1. §3.1 采集器一行：阶段一由 agent 代采集器写，经 `/agent/v1/metrics/write`，审计主体 `matr:collector:<ID>`、经由 `matr:agent:<ID>`（OB-2）。
2. §4.1 端点表：`/ext/-/observability/{query,query/{id},access}` 三个 GET（OB-4）；hub 内部的第三个端口 `:9440`（OB-3）；`/registration/v1/` 上签发主机入网令牌的端点 v0.3.0 不提供（XK-47）。
3. §11.3：阶段一读指标的只有平台管理员与集群管理员，内置目录用 `cluster-metrics-view`（OB-5）。

**RFC 0002**

1. §5.1 机器端点表：加 `POST /agent/v1/metrics/write`，只收 agent 证书（OB-2）。
2. §6.1：连接 (2) 承载指标上传（OB-2）。
3. §6.2、§6.3：v0.3.0 的 Bundle 只有平台内置的，只由 controller-manager 写（X3-D2）；推迟项（X3-D3）；agent 上发布身份的核对比 §6.3 严（X3-D5）。
4. §6.7：分批滚动与版本记录推迟（X3-D3）。
5. §7.1：决定 H-5 的扩充，agent 的 TokenReview 也认证指标中继（OB-2）。
6. §7.3：成员一律验签，`DigestOnly` 存而不用（X3-D4）。
7. §11.2：v0.3.0 脚本入网的令牌由本地 `matrctl` 以 hub 管理员 kubeconfig 签发，不经网关端点（XK-47）；主机 ID 在批准时分配，写在 Enrollment 的 `status.hostID`，一经写入不可变、只由注册控制器写（XK-49）。

**RFC 0003**

1. §3.6：平台取值另以 `global.matrspace` 输出，供子 chart 读取（XK-36）。
2. §12.3：阶段一的 hub 侧安装经 `matrctl hub extension install`，用 Helm 4 SDK（XK-4）；agent 上发布身份的核对（X3-D5）；字段管理者 `matr-helm`、`matr-extension`（X3-D7）。

**RFC 0004**

1. §5.4：v0.3.0 的 `matrctl host enroll-command` 用本地 hub 管理员 kubeconfig（XK-47）。
2. §5.6：`imageRepository` 的读法（L-4）。
3. §6.2 D-01：按文件系统算（L-15）。
4. §9.3：后加入的控制面在 `kubeadm join` 之后写 kube-vip 清单（L-9）。
5. §17.2：第 7 步改为用 Helm 4 SDK 经 `matrctl hub extension install`，不用 cert-manager，webhook 证书由平台服务端中间 CA 签（L-2、L-3、XK-4）。
6. §19：G-01…G-06 写定（GX-11，gpu §7）；Rocky 驱动软件源与 GPU 节点预检的责任在 C 线（XK-43）。

**总体设计**

1. 3.3“可观测数据”一行：存储在 hub；写入经连接 (2)，由 agent 或 hub 上的中继转交；读取只经网关；连接中断时 vmagent 缓冲至多 512 MB，其间没有新样本（obs §2 的注记）。
2. §5“抓取”一条（OB-8）。
3. 4.9 C：阶段一的 GPU 模式是全平台一种（GX-2）。
4. 4.10：`gpu` 的变体包 `gpu-ubuntu24.04`、`gpu-rocky9`（GX-6）。
5. 7.3：Ubuntu 的预编译驱动按标签引用（GX-5）；没有预编译镜像的 Ubuntu 内核在 v0.3 不支持。
6. 11.4：`v0.3.0-beta.2` 与打 `v0.3.0` 的条件（XD-6）。

---

## 十、写入（2026-12-12）

- 本文件；[验证索引](README.md)新增“2026-12-11 的决定（XK-1–XK-49 等）：v0.3.0 的后续工作流 X1–X4”一节。
- `docs/plans/v0.3.0/`：`plan.md` 换成含 §12 与 §6 两段状态注记的版本，前 11 节保留仓库里 2026-12-11 的修订（K-17、K-35、K-39 等），状态格注明本记录、XK-47–XK-49 取代的计划段落与本记录对 K-7、K-39 第 ③ 条的修订；四份 X 规格收进，做法与批次 0 相同：规格互引改成同目录的链接，实验室的域名改为 `example.test`，仓库里没有的虚拟机名改为占位名，去掉工作笔记与本机路径的引用，其余照原文；[`README.md`](../plans/v0.3.0/README.md) 加四份规格与读法。
- RFC、总体设计、以前的决定记录原文都不改（第九节）；计划 §12 与四份 X 规格的原文也不因 XK-47–XK-49 回改，以本记录为准（计划状态格与计划目录 README 列出被取代的段落）。
