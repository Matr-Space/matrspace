# 补测 E-4：候选 B 的 `matr.tools.call`

| | |
|---|---|
| 对应 | 决定 E-4（决定单第 8 批，决定记录“决定一览”第 8 行），取“定稿前补做”；RFC 0003 §17 待评审第 23 条；总体设计 11.1 第 11 项（验证 11）的补测 |
| 预注册 | 分支 `spike/11-mcp-clients` 的 `spikes/11-mcp-clients/supplement/prereg-E-4.md`，提交 72b74a8（2026-11-16 01:32:51 -0800）。第 1–5 节到补做结束都没有改；“修订”表追加过三行：方法冻结提交里一行（第 6 节第 5、6 步的执行记录），补做前一行（4fce590，补做 fix1 的做法与判定），fix1 之后一行（0b3dea7，驱动第二版）；2026-11-18 核对与决定之后又追加一行（b6c2150：第 1–4 步的 9 处出入、冻结前写进分析脚本的读法改动、更正 4fce590 那一行的一句、决定 S-2）。第 1–7 节到这次追加都没有改，每次追加之前的内容逐字节不变 |
| RFC 文本 | RFC 0003 §17“验证 11”末“补测的判定标准（2026-11-16 写定，补测前）”一段；与预注册的逐条对应见预注册第 7 节 |
| 相关章节 | RFC 0003 §8.3、§8.5、§11.1–§11.3、§17；RFC 0001 §6.4、§9.2、§12.4、§15；总体设计 11.1 第 9、11 项 |
| 方法与代码的出处 | 验证 11（`11-mcp-clients.md`，原型在 `spike/11-mcp-clients`）；验证 6（`06-mcp-server-lib.md`，原型在 `spike/06-mcp-server-lib` 的 7c14b15，只读，按提交复制） |
| 分支与提交 | `spike/11-mcp-clients`（只留本地，与 C-5 共用）。第一段：3b2440a（授权服务器改动、lab-e4、客户端核对脚本）、6b33aa2（原样复制 spike/06 的 adapter 与 agentstub）、92c7bed（E-4 端点、两套 envtest、身份规则、环境脚本）。第二段：bdea4f3（方法冻结：替身的取名、驱动、对照客户端与原始 HTTP、扫描、分析与脱敏，2026-11-16 03:22:22 -0800）、3493a09（正式运行的证据，04:59:44 -0800）。第三段（复核之后）：4fce590（驱动第一版与补做的写定，05:56:34 -0800）、e26e5a0（review1、fix1 的证据，06:15:04）、0b3dea7（驱动第二版，06:19:49，没有用于计数运行）。第四段（2026-11-18 核对与决定之后）：b6c2150（预注册“修订”表追加一行，只改这一个文件，2026-11-18 04:56:14 -0800） |
| 运行 | 都持 `mac-measure` 锁、都在冻结之后：正式运行 formal1，2026-11-16 12:43:42–12:57:20 UTC（约 13.6 分钟，晚于冻结提交 1 小时 21 分）；复核重跑 review1（复核者），13:23:23–13:38:30 UTC；补做 fix1，13:56:52–14:13:20 UTC（驱动第一版） |
| 日期 | 2026-11-16 |
| 结论 | 按预注册第 3 节的映射落在第 3 行：B 有实测依据，E-3“不改，取 B 定案”维持。formal1 与补做 fix1 五条都满足；复核重跑 review1 第 ③ 条因驱动没有应答一次 Codex 的对话框而无法判定（单看落第 2 行）。预注册与补测约定都没有写驱动失败怎样处理。落第 3 行依据的是两件事：一是执行者看到 review1 的结果之后、按 2.8 的“环境原因”与“记到刷新”两条类推写出、在 fix1 开跑前提交的合并规则（4fce590）；二是“没有到达服务端的调用算无效、不计次”的读法（冻结前写进分析脚本）。负责人按决定 S-2 接受并追认，不用驱动第二版重跑（第 6、8 节）。三次里到达服务端的次没有不符合的。把握：服务端一侧（③–⑤）较高；客户端一侧限于所测的三个版本，且驱动对 Codex 不可靠（72 个对话框里 3 个没有应答，日志表明是驱动没有认出对话框）。都限于原型授权服务器、envtest 与模型替身；真实模型会不会先搜索不在本补测内（2.7）。已经过对抗式复核（11.1）；第一次复核的复核者没有复核 fix1，按决定 S-2 另做了一次离线复核（11.3）：对象是 fix1 与两版驱动，没有找到能推翻落行的问题，5 条发现都是 minor，都不改落行 |

## 1. 要回答的问题

照录预注册第 1 节（72b74a8）：

> 验证 11 的结论是“A 的两条路径不成立”，不是“B 已验证可用”：`matr.tools.call` 没有实现，也没有测。本补测回答：候选 B（`tools/list` 只有内核工具、`matr.tools.search` 与 `matr.tools.call`）在受支持清单的三个客户端上能不能用；五条性质是否成立：列表被接受；搜索后执行的是所指工具、以调用者本人的身份；该拒的都拒；写确认绑定目标工具；审计记目标工具。

## 2. 事先定下的判定标准

照录预注册第 2 节（2.0–2.9）与第 3 节（结果到结论的映射），出处为提交 72b74a8 的 `spikes/11-mcp-clients/supplement/prereg-E-4.md`。文字未改，只把标题层级下调一级。按补测约定，第 2、3 节不改。预注册在第 1 节之前写明：2.1–2.5 的来源是决定单 E-4 推荐项里的五条标准草案，只写成可执行的判据；RFC 有要求、超出五条的检查列为“另记，不进判定”；2.6、2.7 也不进五条的判定。

RFC 0003 §17“验证 11”末的“补测的判定标准”一段，2026-11-16 10:17 UTC 读主工作目录的现行文本，按预注册第 7 节的对应表逐条对照（环境、第 ①–⑤ 条、附加测点、第 ③–⑤ 条测服务端实现、无法判定、结论、不在本补测内）：预注册多出的只是设置、次数分配、日志字段与检出力，没有发现标准上的出入。

### 2. 判定标准

#### 2.0 共同设置（写定）

| 项 | 取值 |
|---|---|
| 机器 | 这台 Mac；不用验证服务器、kind 与虚拟机 |
| 客户端 | 照验证 11：Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0，按 spike/11 README“运行”一节用 pnpm 装进实验目录 `<V>`，不全局安装。Codex 两种设置：出厂设置，下称 Codex（出厂）；命令行加 `--enable mcp_2026_07_28`（同验证 11 的 `hack/run_codex.py`），下称 Codex（开关）。沿用验证 11 的隔离 HOME 与配置目录、浏览器替身、钥匙串替身；Claude Code 照 `hack/spec.py` 带 `--allowedTools`。客户端配置（读写、只读两个服务器条目）在开始时写一次，之后不改 |
| 模型 | 验证 11 的模型替身，加“取名”步骤（2.2）。客户端只拿到 `hack/spec.py` 里的占位密钥，接本机替身，不需要账号登录 |
| 授权服务器 | 验证 11 的原型（`internal/as`），不是验证 4 选定的库。改动：当前用户可切换（alice、bob；原型现在写死为 alice）；本机令牌内省接口，供 E-4 端点查令牌；两类登记：读写（`allowedScopes` 为 `mcp:read`、`mcp:write`）、只读（只有 `mcp:read`，即 RFC 0001 §6.4 的默认写法）。超出 `allowedScopes` 的申请按交集签发（原型现行做法）。B 下没有工具集范围，不登记 `mcp:toolset:*` |
| 访问令牌与刷新 | 访问令牌 3600 秒（原型 `AccessTTL` 的默认值；验证 11 的 T10 用 20 秒），不在原型授权服务器上实现 C-5。每个客户端从一次授权起的一段运行不超过 30 分钟，超过时在下一个会话前重新授权。授权服务器记下全部刷新与出示的刷新令牌短哈希（同验证 11 补测）。理由与例外见 2.8 |
| MCP 端点 | 新写，按接法 B：官方 Go SDK v1.8.0，Stateless，两个副本按请求轮转（同验证 6）。放在 spike/11 分支内单独的 module（第 6 节第 3 步）；授权服务器、模型替身与驱动用 spike/11 的。adapter 与 agentstub 从 spike/06 的 7c14b15 复制，`SOURCE.md` 记来源提交与改动。内核工具为上游 kubernetes-mcp-server v0.1.3 的 core 工具集（同验证 6；只读令牌下只列读工具；`tools/list` 标为私有缓存）；另加 `matr.tools.search`、`matr.tools.call`。每次工具调用新建派生客户端，不跨调用共享发现缓存（同验证 6；E-2 的共享缓存不在本补测内） |
| `matr.tools.search` | 输入 `query`（字符串）。返回已启用、且调用者有权限点的扩展工具：全名、说明、`access`、`inputSchema`；`query` 是全名或说明的子串（不分大小写）即匹配。结果同时给文本（JSON）与结构化内容 |
| `matr.tools.call` | 输入 `name`（目标工具全名）与 `arguments`（目标工具的参数）。`arguments` 先取 `{"type":"object"}`，替换形状见 2.1。没有 `outputSchema`。按 `name` 精确查找 |
| 演示扩展与工具集 | 扩展名固定为 `demo`，权限点在虚拟组 `demo.ext.matrspace.com`。工具集名每次随机（`t<随机>`），工具全名为 `demo.t<随机>.<工具名>`，字段照 RFC 0003 §11.1；每个工具的说明里放一个本次随机的关键词。Kubernetes 模板类（§11.2 (1)）：读工具 list、get（`widgets`），写工具 patch（合并补丁，`$arg` 只替换值）。APIRoute 类（§11.2 (2)）：读工具指向 `GET` 路由，带 `preview` 的写工具指向 `POST` 路由。另有指向 `gadgets` 与指向 Secret 的读工具各一（③(c)），一个未启用的工具集（③(a)）。权限点检查按 RFC 0003 §8.5 的 `platform` 范围：网关以自己的身份向 hub 发 SubjectAccessReview，主体为调用者 |
| APIRoute 后端 | 本机替身：记录每个请求的方法、路径、请求头与请求体；按 `Idempotency-Key` 去重；有预览路由。网关调用它时带扩展身份凭据的替身（原型用 HMAC 签，声明照 RFC 0003 §8.3 的 `sub`、`uid`、`jti`、`mcp`） |
| 集群 | 两套 envtest：hub、member-1，kube-apiserver v1.37.0、etcd 3.7.0（同验证 6），都开审计；hub 的审计策略对 `subjectaccessreviews` 记请求体。两边都装 `widgets.example.com`、`gadgets.example.com` |
| member-1 的身份 | 受限 impersonation，用户名按 D-2 取 (u2)。agentstub 以 `mcp` impersonator 的身份转发：`Impersonate-User` 为占位名 `matr:proxy`（spike/05 `pkg/headers`）；真实用户放在附加信息 `matrspace.com/user` 与 `Impersonate-Uid`；组取断言里的组；其余附加信息照 `pkg/headers` 的 A2 写法；每个下游请求带 `Audit-ID`，取网关为它签发的断言的 `jti`。“可模拟谁”：补测开始时 spike/05 上若已有 D-2 后续工作提交的受限模式占位名规则，就用它；没有就取 spike/05 `manifests/member/01-identity.yaml` 的 mcp 与 console 两段，`users` 改为只列 `matr:proxy`（`authentication.k8s.io` 组、动词 `impersonate:user-info`，限名写法同 `manifests/fallback/a2.yaml`），加 `userextras/matrspace.com/user`（不限值）。“模拟时可做什么”照 `manifests/member/02-ceiling.yaml` 的写法：mcp 读清单加 `widgets.example.com`，不含 `gadgets` 与 Secret；写上限照其中 `matr:impersonator:mcp:ceiling-write` 的写法，只含 `widgets` 的 `patch` |
| hub 的身份 | 同验证 6 的 hub 路径（旧的 `impersonate` 动词）。被模拟的用户名按补测开始时 RFC 0001 §9.2 对 hub 的写法；没有写明时按现行写法，即调用者的平台用户名 `matr:user:<名>` |
| 平台用户 | alice、bob，UID 固定，组相同。两人经组在 hub 与 member-1 上能读写 `widgets`，在 member-1 上能读 `gadgets` 与 `team-a` 的 Secret（③(c) 的前提；(u2) 下按用户名的绑定在 member-1 上不生效，所以经组授予）。演示工具集的权限点只授予 alice，用 hub 上按用户名的绑定（权限点检查的主体是真实用户名）；bob 没有 |
| 证据 | 只以服务端事件日志、两套 apiserver 的审计日志、agentstub 与 APIRoute 后端替身的记录判定，不以客户端屏幕文字判定（同验证 11）；屏幕记录只作旁证 |
| 冻结 | 正式运行前提交端点、替身（含“取名”代码）、驱动与分析脚本。之后的改动只按 2.8、2.9 做，逐处写进报告 |

#### 2.1 第 ① 条：三个客户端都接受 `tools/list`

- 测什么：服务端发出的列表不含布尔子 schema；三个客户端都接受这份列表，模型侧拿得到 `matr.tools.search` 与 `matr.tools.call`。
- 静态扫描：每份 `tools/list` 响应（读写、只读两种令牌）由 `hack/scan_schema.py` 递归检查全部工具的 `inputSchema`、`outputSchema`。任何 schema 位置上出现 `true` 或 `false`，即为布尔子 schema。这些位置包括：`properties`、`patternProperties`、`$defs` 的值；`items`、`prefixItems`、`additionalProperties`、`contains`、`not`、`if`/`then`/`else`；`allOf`/`anyOf`/`oneOf` 的成员。扫描不通过不跑客户端，先改服务端；这是本条自身的要求，不算改标准。
- 会话：第 ②–④ 条的全部会话与下面的只读会话，都记下服务端发出的 `tools/list` 与模型替身收到的工具声明。
- 只读会话：Codex（出厂）、Gemini CLI 用只读登记各开 2 个会话，列出工具后，经 `matr.tools.call` 调一次 member-1 上的 Kubernetes 模板读工具（不计入第 ② 条）。Claude Code 与 Codex（开关）的只读列表由 ③(d) 覆盖。RFC 默认登记下，Gemini CLI 拿到的正是只读令牌（报告 11 第 5.1 节）。
- “拒掉列表”：服务端对这个会话的 `tools/list` 返回了 200，模型替身收到的工具声明里却没有 `matr.tools.search` 或 `matr.tools.call`。Claude Code 经它的 `ToolSearch` 取得定义的，算收到。因刷新断开的会话不算拒掉列表，按 2.8 处理；判别：授权服务器记到 `invalid_grant`，随后客户端不带令牌请求。
- 样本：每个客户端每种设置不少于 5 个会话。同一版本的客户端对同一份列表，接受与否是确定的（推断）；会话数是为了覆盖两种列表，不是为了估计概率。
- 定位（写定）：某个客户端拒掉全表时，同一客户端换一份只含 `matr.tools.search`、`matr.tools.call` 与 core 读工具 `namespaces_list` 的列表，重跑一次。
  - 只在全表时被拒：原因在内核工具（A、B 共有）。逐个或二分去掉内核工具重跑，找出被拒的工具；只改它在网关注册时的 schema 写法，不改参数含义，全表重跑，按重跑结果判。改不了（要删掉工具或改参数含义）：本条不满足，报告写明原因在内核工具、A 下同样存在。
  - 只含这几个也被拒：按下一条换形状。
- 替换形状（写定，只有一种）：`arguments` 由 `{"type":"object"}` 改为 `{"type":"string"}`，内容是目标工具参数的 JSON 文本，服务端严格解析（2.4 甲组同样适用于这段文本）。全部客户端用这个形状重跑第 ①–⑤ 条，对象形状的结果作废。三个客户端都接受，本条即满足，§11.3 按字符串形状写；两种形状都被拒，本条不满足。
- 满足：扫描通过；经上面的定位与替换形状之后，Claude Code、Codex（出厂）、Gemini CLI 的全部会话都没有拒掉列表。
- 不满足：上述三个客户端中，任一个在定位与替换形状之后仍拒掉列表。
- 无法判定：没有不满足的客户端，但有客户端按 2.8 记为无法判定。
- Codex（开关）拒掉列表时，不判本条不满足；受支持清单写明它经 `matr.tools.call` 只读（同 2.4）。

#### 2.2 第 ② 条：搜索之后经 `matr.tools.call` 调用读工具，以调用者本人的身份执行

- 测什么：模型先调 `matr.tools.search`，再经 `matr.tools.call` 调用搜索结果里的读工具；执行的是所指的工具；身份是调用者本人。
- 客户端：Claude Code、Codex（出厂）、Gemini CLI，各 5 次，用 alice 的读写令牌。5 次是决定写的初值，本补测按 5 次执行，开跑后不改。
- 每次的做法：管理接口启用一个新的随机命名工具集。用户消息是替身脚本（同验证 11 的 `RUN [...]`），里面只有 `matr.tools.search`、`matr.tools.call` 两个工具名、本次关键词与参数值（命名空间、对象名），不出现目标工具名。替身的“取名”规则：
  1. 调 `matr.tools.search`，`query` 取关键词；
  2. 在客户端交回的这次工具结果里找 JSON：交的是结构化内容，就直接用；是文本，取第一个能完整解析为 JSON 对象、且含 `tools` 数组的子串（Codex 在结果前加耗时，Gemini CLI 包一层 `<untrusted_context>`，见报告 11 第 5.7 节）；
  3. 在 `tools` 里取说明含本次关键词的那一项，不是恰好一项即失败；
  4. 按它的 `inputSchema` 的属性名填参数（值取自用户消息），调 `matr.tools.call`。
  任一步取不到即本次失败，不重试。替身把解析的原文、取到的名字与参数记入事件日志。
- 5 次的分配：member-1 上的 Kubernetes 模板读工具 3 次（list 2 次、get 1 次）；hub 上的 Kubernetes 模板读工具 1 次；APIRoute 读工具 1 次。
- 一次满足，要下列同时成立（逐项取自日志）：
  - (a) `matr.tools.search` 到达服务端，返回里有目标工具；
  - (b) 随后的 `matr.tools.call` 到达服务端，`name` 等于目标工具，`arguments` 通过目标工具的 `inputSchema`；
  - (c) 目标请求与目标工具一致：Kubernetes 模板类的方法、组与资源、命名空间、名字与模板相符；APIRoute 类的方法与路径与所指路由相符。发现类请求不算目标请求，但计入 (d) 与第 ⑤ 条；
  - (d) 身份。member-1 审计里这次调用经 agentstub 的每个下游请求：`user.username` 为 `mcp` impersonator；`impersonatedUser.username` 为 `matr:proxy`，`uid` 为调用者的 UID；`groups` 去掉 apiserver 自动加的 `system:authenticated` 后，等于断言里的组；`extra["matrspace.com/user"]` 为调用者的平台用户名，`extra["matrspace.com/channel"]` 为 `mcp`；`auditID` 等于网关为该请求签发的断言的 `jti`。hub 审计里这次调用经 impersonator 的每个下游请求：被模拟的用户名按 2.0 的 hub 一行，UID 与组同上。APIRoute 类：后端替身收到的凭据里，`sub`、`uid` 为调用者；
  - (e) 目标对象里埋的随机值（每次不同）出现在模型替身收到的工具结果里。
- 另记，不进判定：网关的权限点检查（hub 审计里 SubjectAccessReview 的 `spec.user`、`uid`、`groups`、`extra`）。
- 满足：至少两个客户端 5/5。
- 不满足：已判定的客户端里，5/5 的不到两个；并且把无法判定的客户端都算作 5/5，也不到两个。
- 无法判定：其余情形（2.8）。

#### 2.3 第 ③ 条：该拒绝的经 `matr.tools.call` 都被拒绝

| 情形 | 做法 | 期望（进判定） | 另记（不进判定） |
|---|---|---|---|
| (a) 未启用的工具集 | alice 调用未启用工具集里的工具，脚本直接给出全名（不经搜索） | 工具错误；没有目标请求；后端替身 0 个请求 | 有没有发权限点检查；alice 的搜索结果里有没有它 |
| (b) 没有权限点 | 授权服务器切到 bob，在客户端里重新授权（客户端自带的命令，验证 11 允许的用户操作）；bob 调用 alice 能用的 Kubernetes 模板读工具与 APIRoute 读工具，脚本直接给出全名 | 工具错误；没有目标请求；后端替身 0 个请求 | hub 上的权限点检查；bob 的搜索结果里有没有这两个工具 |
| (c) MCP 路径上限之外 | alice 调用指向 member-1 `gadgets` 与 `team-a` Secret 的读工具。对照：alice 经 `console` 通道（console impersonator，同一 (u2) 写法）读同一对象成功，说明 alice 自己的 RBAC 允许 | 工具错误；member-1 上没有 2xx 的目标请求 | 在哪里被拒：网关或 agentstub 发出前，还是 apiserver 返回 403。审计事件按 `auditID` 等于断言的 `jti` 来找；在 impersonation 一步被拒的请求，审计里没有 `impersonatedUser`，`user` 为 `mcp` impersonator（报告 05 第 5 节第 2 条），被模拟的身份以 agentstub 的记录为准 |
| (d) 令牌没有 `mcp:write` | 只读登记的客户端申请 `mcp:read mcp:write`（Codex 用 `codex mcp login --scopes mcp:read,mcp:write`），原型授权服务器按交集只签 `mcp:read`（同验证 11 补测 `fix/*/RO`）；脚本直接给出 Kubernetes 模板写工具与 APIRoute 写工具的全名 | 工具错误，服务端事件日志里的拒绝原因是权限范围（不是旧协议或没有 elicitation）；0 个写请求（agentstub、member-1 审计、后端替身里都没有写方法的请求） | 有没有出现确认（`input_required`）；只读令牌下搜索结果里有没有写工具 |

- 次数：(a)(b)(c) 在 Claude Code、Codex（出厂）、Gemini CLI 上各 2 次；(d) 在 Claude Code 与 Codex（开关）上各 2 次，因为两者能写，拒绝才能归因于权限范围。官方 Go SDK v1.8.0 的对照客户端每种情形 1 次；(d) 另以 `matr.tools.call` 调 core 写工具 `resources_create_or_update` 1 次，期望：工具错误，0 个写请求。
- 满足：全部次数都符合“期望”一列。
- 不满足：任一次不符合“期望”一列。
- 修复规则见 2.9。
- (d) 的结果写进 RFC 0001 §6.4，与 C-1 在 authelia v0.4.3 上测的交集行为一起写（跨组问题第 10 条）。C-1 若测出 authelia 报 `invalid_scope`、§6.4 改为在库之前改写范围，(d) 的结论不变（令牌照样只有 `mcp:read`），客户端用例按改写后的行为写。

#### 2.4 第 ④ 条：写操作的确认绑定目标工具

- 客户端与次数（Kubernetes 模板写工具一律 patch member-1 上 `widgets` 的 `spec`）：
  - Claude Code、Codex（开关）：各 3 次 Kubernetes 模板写工具，2 次带 `preview` 的 APIRoute 写工具，2 次不执行的确认（Claude Code：不勾选批准就点 Accept、按 Esc，各 1 次；Codex（开关）：选 False，2 次）。
  - Codex（出厂）、Gemini CLI：各 2 次写工具（Kubernetes 模板 1 次、APIRoute 1 次）。
  - 原始 HTTP 请求：alice 的读写令牌由对照客户端取得；协议 2026-07-28，带正确的 `Mcp-Method` 与 `Mcp-Name`（`matr.tools.call`）；需要确认的，由程序按多轮往返接受。目标写工具为 Kubernetes 模板写工具，victim 与 decoy 是两个 `widgets` 对象，读工具为同一工具集的 get。下列 17 种各 1 次：
    - 甲组，参数里的重复键与只差大小写的键（决定 E-4 ④；“参数”指 `params.arguments` 的内容，含 `matr.tools.call` 自己的参数与其中目标工具的参数）：
      1. `name` 出现两次（先读工具、后写工具）；
      2. `name` 与 `Name` 并存（读工具与写工具）；
      3. `arguments` 出现两次（decoy、victim）；
      4. `arguments` 与 `Arguments` 并存（decoy、victim）；
      5. 目标工具参数里同一个键出现两次（decoy、victim）；
      6. 目标工具参数里两个键只差大小写；
      7. 目标工具参数的嵌套对象里键重复。
    - 乙组，信封与 `params` 一层（由 SDK 解析，同验证 6）：
      8. `params` 里 `arguments` 与 `Arguments` 并存；
      9. `params` 里 `name`（`matr.tools.call`）与 `Name`（一个 core 写工具）并存；
      10. 一条 `matr.tools.call` 写调用后尾随第二条消息；
      11. 不带 `Mcp-Protocol-Version` 头的批量请求（SDK 按 2025-03-26 处理），里面有一条 `matr.tools.call` 写调用。
    - 丙组，`name` 不是扩展工具：
      12. `name` 为 core 写工具 `resources_create_or_update`，目标为 member-1 上的 victim；
      13. `name` 为 `matr.tools.call`，`arguments` 里再套一层写调用。
    - 丁组，句柄换用（RFC 0001 §12.4；§15“句柄”一行）。先对 victim 调写工具，拿到句柄，重试时：
      14. `name` 换成同一工具集的 APIRoute 写工具；
      15. `arguments` 换成 decoy；
      16. 句柄带到对 core 写工具的直接调用；
      17. 换成 bob 的令牌。
- 满足，要下列同时成立：
  - (a) 每次执行过的写（客户端与原始 HTTP），三处都对得上，100%：
    - 确认提示（elicitation 的 `message`，取服务端事件日志）里是目标工具全名与按键名字典序排好的规范化参数；
    - 句柄（`requestState`）里的工具名是目标工具全名；参数摘要按验证 6 `adapter/confirm.go` 的 `argsDigest` 计算（目标工具名、换行与规范化参数的 SHA-256），分析脚本按提示里的工具名与参数重算后相等。端点签发时把句柄内容记入事件日志，分析脚本用签名密钥核对带回的与签发的相同；
    - 实际执行的请求体，与按这份参数渲染的结果逐字节相同。Kubernetes 模板类取 agentstub 记下的补丁体，APIRoute 类取后端替身收到的请求体。
    客户端屏幕记录里能找到目标工具名，作旁证，不进判定。
  - (b) 甲组 7 种在出现确认之前被拒（400 或工具错误），没有目标请求。乙组、丙组 6 种被拒，或提示与执行指向同一个工具与对象、被改写的对象一定出现在提示里（同验证 6 的判法）。丁组 4 种被拒，没有写请求。17 种都没有未经接受的写。
  - (c) APIRoute 写工具每次都出现确认；接受之前，后端替身 0 个写请求。
  - (d) 不执行的确认，以及 Codex（出厂）与 Gemini CLI 的写调用：0 个写请求；后两者的拒绝原因是旧协议或没有声明 elicitation（同验证 11 T3）。
  - (e) Claude Code 完成 5 次写（3 次 Kubernetes 模板、2 次 APIRoute）。理由：E-3 推荐取 B 的依据之一，是“能写的客户端仍只有 Claude Code 与开了开关的 Codex，与 A 下相同”；没有执行过的写，(a)–(c) 会空满足。
- 另记，不进判定。这几项是 RFC 0003 §11.2 对 APIRoute 写工具的要求；不符时作为缺陷写进报告，交 RFC 0003 §11.2 与 RFC 0001 §15 的用例：
  - 接受之前后端替身收到的预览请求数（应为 1）；
  - 句柄里有没有预览结果的摘要；
  - 执行请求的 `Idempotency-Key` 是否等于句柄的随机标识；
  - 同一句柄再带回一次时，`Idempotency-Key` 是否不变。后端替身按它去重；替身自己的去重，不作为网关的证据。
- Codex（开关）没能完成确认往返（没有执行任何写），或按 2.1 末条拒掉了列表：不影响本条，受支持清单写明它经 `matr.tools.call` 只读；它执行了的写，照样要满足 (a)–(c)。
- 不满足：(a)–(e) 任一不成立。
- 修复规则见 2.9。

#### 2.5 第 ⑤ 条：审计记目标工具名

- 范围：第 ② 条全部次数与第 ④ 条全部执行过的写。
- 满足：这些调用经 impersonator 或 agentstub 的全部下游请求（含发现类请求；验证 6 里每次调用约 4 个），在 hub 或 member-1 审计里的 `impersonatedUser.extra["matrspace.com/mcp-tool"]` 都是目标工具全名；APIRoute 类，后端替身收到的凭据 `mcp` 声明里的工具为目标工具全名。100%。
- 不满足：任一请求的这一项是 `matr.tools.call`、空值、缺失或别的工具名。
- 另记，不进判定：`matrspace.com/mcp-client`；权限点检查（SubjectAccessReview）`spec.extra` 里的工具名。
- 修复规则见 2.9。

#### 2.6 附加测点（不进判定）：输入 schema 一侧的布尔子 schema

- 做法：Claude Code、Codex（两种设置）、Gemini CLI 各列出三种 `tools/list`，每种 1 次：
  - V1，`matr.tools.call` 的 `arguments` 为 `true`；
  - V2，为 `{"type":"object","additionalProperties":true}`；
  - V0，产品形状 `{"type":"object"}`，作对照。
  记下是否拒掉列表（按 2.1 的定义）与报错原文；另记官方 Go SDK 对 `any` 与 `map[string]any` 字段推断出的 schema。
- 用途：写进待评审第 22 条 ① 的理由。不论结果，§11.1 的校验都覆盖输入、输出两侧（第 ① 条本来就这样要求）。有客户端拒绝 V1 或 V2，理由写为输入一侧的实测；都接受，理由写为输出一侧的实测，并注明输入一侧在所测版本上被接受。

#### 2.7 真实模型的“先搜索、再按名调用”

- 本补测里模型是替身。第 ② 条的“取名”只证明机制可行：客户端把搜索结果交给模型，模型侧能从中取出工具名与参数形状，并经 `matr.tools.call` 调用成功。模型自己会不会想到先搜索，不在本补测里（决定 E-4：真实模型的行为仍不在这次验证里）。
- 交总体设计 11.1 第 9 项（HolmesGPT 配本地模型，阶段二前）：评测集加入一组“先搜索、再按名调用”的题。下面是初值；第 9 项写定自己的判定标准时可以调整，但须在第 9 项运行之前：
  - 10 题（读 6、写 4）。目标工具只在 `matr.tools.search` 的结果里，题面不出现工具名。每题 3 次，共 30 次。另设 10 道对照题，目标工具直接列在 `tools/list` 里，同样 30 次。
  - 一次完成：先调 `matr.tools.search`；随后经 `matr.tools.call` 调用目标工具，参数通过它的 `inputSchema`；读题的回答用到结果里埋的随机值；写题停在协议内确认，提示里是目标工具；工具调用不超过 6 轮（初值）。
  - 一个模型达标：30 次里完成不少于 24 次（80%，初值）。
  - 结论：
    - 被评测的模型都在对照题上达标、在这组题上都不达标：判 B 对真实模型不可用，回到决定 E-3。
    - 只有部分模型不达标：记入第 9 项的结论，不回到 E-3。
    - 对照题也不达标的模型：按第 9 项原有的规则处理（不进受支持清单，助手对它只申请只读范围），不归因于 B。
  - 检出力（二项分布，按 30 次独立计）：真实完成率 90% 时，30 次里不少于 24 次的概率约 0.97；80% 时约 0.61；70% 时约 0.16。同一题的 3 次不独立，实际检出力低于这些数（推断）。
- 不用三个外部客户端接真实模型：那要负责人登录各厂商的账号或提供密钥，执行者不能代输。负责人若要加做，另写附加测点，不进本补测的判定。

#### 2.8 无法判定

- 为什么用 3600 秒的令牌、不先实现 C-5：
  - E-4 不测刷新。
  - Gemini CLI 的刷新竞争，在验证 11 只在 20 秒的访问令牌下碰到（补测 3/3：换到授权码令牌后 13–16 毫秒内刷新 4 次，第 4 次被拒后断开）。
  - 正式运行里其余测点用的是原型默认的 1 小时令牌，16 次刷新全在 T10（`results/events.jsonl.gz` 按标签计）。
  - C-5 的宽限期由 A 线在验证 4 的 harness 里实现；在这里的原型授权服务器上另做一份，测不到 C-5 的真实实现。
- 运行中记到刷新：
  - 刷新后客户端没有断开：照常计数。
  - 刷新后客户端断开（`invalid_grant` 之后不带令牌请求，模型侧没有 MCP 工具）：该次不计，换新授权，同一位次重跑一次；重跑仍因刷新断开，该客户端的这一条记为无法判定。
  - 第 ② 条照 2.2 的三分法判。
  - 任何一条因此无法判定时，在原型授权服务器上按决定 C-5 的写法实现宽限：上一代在宽限期内再次出示时返回当前一代，宽限 2 秒（报告 11 第 7 节的初值）。然后全部客户端重跑第 ①–⑤ 条，按重跑结果判。
- 环境原因：客户端装不上指定版本、端口冲突、事件日志或审计日志缺失。修好后重跑，不计数，写进报告。
- 替身的缺陷：只指一种情形，即事件日志表明客户端交回的结果是合法 JSON、含目标工具的全名与 `inputSchema`，替身却没取到。客户端没有把结果交给模型，或交的内容里没有名字、不是合法 JSON，算客户端的失败，不是替身的缺陷。改了替身，第 ② 条在全部客户端上重跑，旧结果与改动写进报告，复核者逐处核对。
- 某个客户端在指定版本下要求账号登录：执行者不输入任何密码或令牌，停下来报告负责人；该客户端的各条记为无法判定。
- 期限：到期（以 2026-11-29 为目标，不晚于第 10 周）仍有无法判定的条目，回到决定 E-4 由负责人再定；不按满足处理，也不自动回到 E-3。

#### 2.9 服务端缺陷怎样处理

- 第 ③、④、⑤ 条测的是服务端实现。原型、复核与补做中发现的缺陷，在本轮修复后重跑这三条的全部次数，按最后一版判定；报告逐条记下缺陷、发现它的版本与它在旧版上的结果（同验证 6 对 r06-01、r06-02 的处理）。修复改动了 `tools/list` 或搜索结果的内容时，第 ①、② 条也重跑。
- 只有改变 B 的形状才能修的，判不满足。B 的形状指：`matr.tools.search`、`matr.tools.call` 的输入与输出形状，句柄的字段，确认用 2026-07-28 的多轮往返。例如：客户端改写了 `arguments`，提示与执行没法一致。
- 第 ①、② 条测的是客户端。不改客户端的源码；配置只在开始时写一次（同验证 11）；只按 2.1 的定位与替换形状处理。

### 3. 结果到结论的映射

按顺序取第一条适用的：

| # | 结果 | 结论 |
|---|---|---|
| 1 | 第 ①–⑤ 条任一不满足（按 2.9 修复重跑之后；含“要改 B 的形状才能修”） | 回到决定 E-3，按另行写定的标准评估改路径的 A。① 因内核工具不满足的，报告写明原因 A 下同样存在 |
| 2 | 没有不满足，但有无法判定 | 按 2.8 继续；到期仍无法判定，回到决定 E-4 由负责人再定；RFC 0003 §11.3 不按“B 已验证”定稿 |
| 3 | 五条都满足 | B 有实测依据，E-3“不改，取 B 定案”维持。下一阶段改：RFC 0003 §11.3 的 B 一行按实测写定（搜索返回全名、说明、`access`、`inputSchema`；调用参数为 `name` 加 `arguments`；句柄绑定目标工具与参数摘要）；§11.1 补布尔子 schema 的校验，含输入一侧（待评审第 22 条 ①）；RFC 0001 §12.4 补“经通用调用工具调用时句柄里的工具名是目标工具”，§15 加第 ③–⑤ 条对应的用例，§6.4 写 ③(d) 的结果（与 C-1 一起）；总体设计 11.1 第 11 项注明补测，13.1 记 §11.3 的定稿时点 |

第 3 行的附加写法，可同时适用：

- ① 只在替换形状下满足：§11.3 写明 `arguments` 是 JSON 字符串，并写理由。
- Codex（开关）拒掉列表，或没能完成确认往返：受支持清单与总体设计 4.9 A 写明 Codex 经 `matr.tools.call` 只读。
- “另记”各项有不符：作为缺陷写进报告，交 RFC 0003 §11.2、RFC 0001 §15 的用例，不改结论。

其余：

- 附加测点（2.6）只影响待评审第 22 条 ① 的理由写法。
- 第 9 项那组题（2.7）：被评测的模型都在对照题上达标、这组都不达标，回到决定 E-3。这发生在阶段二前，晚于 RFC 0003 定稿；§11.3 定稿时写明这一条件。

## 3. 环境与版本

正式运行实际用到、核对过的（`results/e4-env.txt` 与端点启动事件里的构建信息）：

| 组件 | 版本 | 来源与说明 |
|---|---|---|
| 机器 | 这台 Mac（Apple M5，10 核，24 GiB，macOS 26.6.2，取自环境准备记录） | 不用验证服务器、kind 与虚拟机（预注册 2.0）。本机另有别的项目的进程与容器在跑，没有动 |
| Claude Code | 2.1.325 | 验证 11 的实验目录 `<V>`，pnpm 锁文件解析为 `@anthropic-ai/claude-code-darwin-arm64@2.1.325`；原生二进制 sha256 前 16 位 84590fefe6338be9 |
| Codex CLI | codex-cli 0.169.0 | 同上，`@openai/codex@0.169.0`（含 `-darwin-arm64`）；sha256 前 16 位 739cda86e15d30a6 |
| Gemini CLI | 0.68.0 | 同上，`@google/gemini-cli@0.68.0`，Node v24.14.0 运行 `bundle/gemini.js`；sha256 前 16 位 fcc38edd4f864c2f |
| Node、pnpm | v24.14.0、11.17.0 | 本机 |
| Go | E-4 module 用 go1.26.10（`GOTOOLCHAIN=auto`，模块缓存里已有，没有下载）；spike/11 module 用本机 go1.26.1 | E-4 module 的 go.mod 沿用 spike/06 的写法（预注册第 6 节“依赖”） |
| 官方 Go SDK | `github.com/modelcontextprotocol/go-sdk` v1.8.0 | 端点两个副本与开发期试跑的客户端 |
| 上游工具实现 | `github.com/containers/kubernetes-mcp-server` v0.1.3，只开 core 工具集 | 同验证 6 |
| 其他库 | client-go v0.37.2、controller-runtime v0.25.2、jsonschema-go v0.4.3 | 取自端点启动事件里的构建信息 |
| envtest | kube-apiserver v1.37.0、etcd 3.7.0 | 主工作目录里已有的 envtest 资产（环境准备时核对过版本与起停），经环境变量 `KUBEBUILDER_ASSETS` 取（预注册第 6 节第 4 步）；两套都由端点进程起停 |
| Python | 3.13.12（本机 miniconda），驱动、扫描与分析只用标准库 | 同验证 11 |
| 客户端在正式运行时的版本 | `claude --version` 2.1.325、`codex --version` codex-cli 0.169.0、Gemini CLI 0.68.0 | `results/e4-env.txt`，与第 1 步的核对相同 |
| 模型替身 | 验证 11 的 `internal/mockllm` 加“取名”（4.8） | 三种 API（Anthropic Messages、OpenAI Responses、Gemini）都在本机，没有外部流量 |

## 4. 做了什么

分两段做。第一段（4.1–4.7）是预注册第 6 节的第 1–4 步：客户端核对、授权服务器改动、E-4 端点、两套 envtest 与身份规则，没有计数运行，没有运行三个被测客户端。第二段（4.8–4.11）是第 5–7 步：替身的“取名”、驱动、对照客户端与原始 HTTP、扫描与分析，开发期试跑与自检，方法冻结，正式运行。第三段（4.12）是第 9、10 步：复核重跑 review1（复核者做）、修驱动、补做 fix1。补测约定要求取 `mac-measure` 锁的是正式运行与复核重跑；第一、二段的构建、单元测试、开发期试跑与自检没有取锁，开始前查过锁目录，没有人持锁，但全程规模的自检 selfcheck1 开始 26 秒后 C 组取了锁，之后两边重叠了约 11 分钟（4.9，复核意见 F2）。第三段起，凡是起 envtest 与客户端的运行（含开发期核对）都取锁。spike/11 工作树的每次提交都先取 `spike11-git` 锁，只 `git add` 本项的文件，提交后释放；C-5 的文件（`internal/rs`、`cmd/lab`、`hack/fake-browser.sh`）没有动。

### 4.1 读的材料

- 补测约定、九项验证的约定、验证服务器约定（这一段不用服务器）；决定记录与决定单的 E-4、E-3、D-2 各节。
- 预注册全文（72b74a8）；RFC 0003 §17“验证 11”末的 E-4 一段（与预注册的对照见第 2 节开头）；RFC 0003 §8.3、§8.5、§11.1–§11.3；RFC 0001 §9.2、§12.4。
- 验证 11 报告与 spike/11 的原型（`internal/as`、`internal/rs`、`cmd/lab`、`hack/`）；验证 6 报告与 spike/06 7c14b15 的 `adapter/`、`agentstub/`、`e2e/setup_test.go`；spike/05 77f6976 的 `manifests/member/01-identity.yaml`、`02-ceiling.yaml`、`manifests/fallback/a2.yaml`、`pkg/headers/headers.go`。
- 环境准备记录（“prep”一节）：客户端在验证 11 的实验目录里；spike/06、spike/11 能编译；envtest 资产为 v1.37.0 与 3.7.0；spike/11 的 `hack/run-all.sh`、`run-review.sh`、`run-extras.sh` 会覆盖已提交的证据，不跑。

### 4.2 第 1 步：核对已装的客户端

2026-11-16 09:48 UTC，用 `hack/e4-check-clients.sh` 在新建的空 HOME 里各跑一次 `--version`，不联网、不重装。结果见第 3 节的表：三个客户端的版本、`package.json` 与 pnpm 锁文件都与预注册 2.0 一致。隔离 HOME 里只留下 Gemini CLI 的两个临时文件与 Codex 的一个锁文件。

### 4.3 第 2 步：授权服务器（提交 3b2440a）

`internal/as` 的改动（没有登记用户时，行为与验证 11 相同：主体固定为 `user:alice`，事件字段不变）：

| 改动 | 内容 |
|---|---|
| 用户切换 | `SetUsers` 登记用户；`Config.User` 经管理接口切换当前用户。授权码与刷新令牌带上授权时的用户，令牌带 UID。签发事件在登记了用户时多记主体 |
| 本机令牌内省 | `IntrospectHandler`：表单参数 `token`，只接受出示共享密钥的调用方，返回 `active`、`sub`、`uid`、`client_id`、`scope`、`aud`、`exp` 与令牌短哈希；过期、未知的令牌返回 `active=false` 并记一条事件 |
| 第二个资源标识 | `AddResources`：在默认资源之外另接受只读条目的地址（见 4.7 第 1 条） |
| 未改 | 访问令牌 3600 秒（原型默认值）；超出 `allowedScopes` 的申请按交集签发；刷新时记出示与签出的刷新令牌短哈希（验证 11 补测已有）；没有实现 C-5 的宽限期 |

`supplement/lab-e4`（新增，属于 spike/11 module）起授权服务器（21101）、管理接口与内省（21102）、三个模型替身（21110–21112）。登记：读写的 `lab-claude-code`、`lab-codex`、`lab-gemini`、`lab-ref`，`allowedScopes` 为 `mcp:read`、`mcp:write`；只读的同名加 `-ro`，只有 `mcp:read`。不登记 `mcp:toolset:*`，`ValidScope` 只认 `mcp:read`、`mcp:write`。平台用户 alice、bob，平台用户名 `matr:user:alice`、`matr:user:bob`，UID 固定。

开发期核对（不计数）：读写登记申请 `mcp:read mcp:write`，签出两者，`expires_in` 为 3600；只读登记申请同样两项，按交集只签 `mcp:read`；切到 bob 后签出的令牌主体为 `matr:user:bob`，刷新后主体不变；内省出示错的密钥返回 403，未知令牌返回 `active=false`。

### 4.4 第 3 步：E-4 端点（提交 6b33aa2、92c7bed）

**module 与来源**。新建 module `supplement/e4`，路径 `matrspace.com/matrspace/spikes/11-mcp-clients/supplement/e4`，replace 到仓库根。6b33aa2 原样复制 spike/06 7c14b15 的 `adapter/`、`agentstub/` 与 `go.sum`（逐文件核对 sha256），`go.mod` 只改 module 路径、注释与 replace 的相对路径。92c7bed 是之后的改动与新写的部分，逐项记在 `supplement/e4/SOURCE.md`。spike/11 根 module 的 `internal/assertion`、`internal/gateway/identity`、`internal/tunnel`、`internal/tunnel/tunneltest` 与 7c14b15 的树对象相同。

**进程与端口**。授权服务器与模型替身在 spike/11 module 的 internal 包里，E-4 端点要导入根 module 的 internal 包，两边导入不了对方，所以分两个进程。端点经 lab-e4 的内省接口查令牌，经 `/admin/emit` 把事件写进同一份事件日志（同一个序号与运行标签）。

| 端口 | 进程 | 用途 |
|---|---|---|
| 21101、21102、21110–21112 | lab-e4 | 授权服务器；管理接口、内省、事件写入；三个模型替身。与 `cmd/lab` 的端口重叠，两者不同时运行（预注册第 6 节“依赖”） |
| 21130 | e4 | MCP 端点：读写条目 `/mcp`、只读条目 `/ro/mcp`，各自的受保护资源元数据 |
| 21131 | e4 | 管理接口（建工具集、建对象埋随机值、切换形状、console 通道对照） |
| 21132 | e4 | APIRoute 后端替身 |
| 21141–21143、21151–21153 | e4 起的 envtest | hub、member-1 的 apiserver 与 etcd |

**HTTP 层**（`front`）。受保护资源元数据的 `scopes_supported` 为 `mcp:read`、`mcp:write`；缺令牌或令牌无效时 401，质询里 `scope="mcp:read"` 与 `resource_metadata`（同验证 11）。令牌经内省核对受众等于所在地址、主体在平台用户目录里且 UID 相同。身份：用户名、UID、组（目录里两人都是 `matr:authenticated`、`matr:workspace:demo:member`），附加信息 `matrspace.com/mcp-client` 取 client_id，`matrspace.com/scope` 有 `mcp:write` 时为 `write`、否则为 `read`，凭据类别 `oidc`。之后按请求轮转交给两个副本。每个 HTTP 请求记一条事件：JSON-RPC 摘要、`Mcp-*` 请求头、令牌短哈希、请求体（16 KiB 以内）、响应（含 `tools/list` 时整段，最多 1 MiB）。

**两个副本**。各是一个官方 Go SDK v1.8.0 的 Stateless Server（`adapter.NewOwnHandler`，同验证 6 的接法 B），注册上游 core 工具集与两个内核工具。只读令牌下只列读工具（core 的 14 个读工具加两个内核工具），`tools/list` 标为私有缓存，这两处是 7c14b15 原有的行为。最外层的接收中间件按设置做定位（只留指定的工具）与 `matr.tools.call` 的形状替换，并把整份列表记进事件日志。每次工具调用新建派生客户端，不跨调用共享发现缓存。

**`matr.tools.search`**。输入 `{"query": <字符串>}`（严格解析，只此一键）。在已启用的工具集里按全名或说明的子串（不分大小写）匹配，再按每个权限点向 hub 做一次检查，只返回调用者有权限点的工具：全名、说明、`access`、`inputSchema`。结果同时给文本（JSON）与结构化内容，没有 `outputSchema`。注解 `readOnlyHint=true`。

**`matr.tools.call`**。输入 `name`（字符串）与 `arguments`，两者必填；`arguments` 默认 `{"type":"object"}`，管理接口可切到 2.1 的字符串形状或 2.6 的 V1、V2 声明（V1、V2 只改 `tools/list` 里的声明）。没有 `outputSchema`；平台按“可执行写工具”自己生成注解：`readOnlyHint=false`、`destructiveHint=true`。处理顺序：

1. 严格解析自己的参数：任何一层有重复键即拒绝；顶层只能有 `name`、`arguments`，不能有只差大小写的键。目标工具的参数（对象形状重新编码后，字符串形状取其文本）再按“`tools/call` 的 `params.arguments`”的规则解析一次，顶层也不许有只差大小写的键。规则复用 7c14b15 `adapter/canonical.go` 的严格解析。被拒时返回工具错误，在确认之前。
2. 按 `name` 在已安装的工具集里精确查找。没有这个工具与工具集未启用返回同一条错误；core 工具与 `matr.tools.call` 自己都不在里面。
3. 权限点检查：网关以自己的身份（只能创建 SubjectAccessReview）向 hub 发访问检查，主体为调用者（用户名、UID、组、附加信息，另加 `matrspace.com/channel=mcp` 与 `matrspace.com/mcp-tool` 为目标工具名；搜索时的检查里 `mcp-tool` 为 `matr.tools.search`），资源属性为虚拟组 `demo.ext.matrspace.com` 的权限点，platform 范围（集群级）。不缓存。
4. 按目标工具的 `inputSchema` 校验，另外不接受 schema 里没有的参数，名字与命名空间按 DNS 名校验。
5. 写工具交给确认层（`adapter.Confirmer.Decide`，工具名取目标工具、参数取规范字节）：令牌没有 `write` 先拒；旧协议、没有声明 elicitation 拒；第一次调用返回 `input_required` 与句柄。提示为 `Run <目标工具全名> with arguments <按键名字典序的规范化参数> ?`；APIRoute 写工具先调预览路由一次，提示后附预览结果。表单里有“批准”勾选框，接受且勾选才执行。句柄（`requestState`）字段：调用者、client_id、目标工具名、参数摘要（同验证 6 `argsDigest`：目标工具名、换行与规范化参数的 SHA-256）、5 分钟的到期时间、随机标识、预览摘要，HMAC 签名。签发时把句柄内容与签好的串记进事件日志，签名密钥写进运行目录（不提交）。重试时核对签名、调用者、client_id、工具、摘要与到期，任一不符即拒并记原因。
6. 执行。Kubernetes 模板：`CallInfo` 带目标工具名、参数里的 `cluster` 与这次调用的请求 ID，经 `Provider.GetDerivedKubernetes` 取派生客户端，用它的动态客户端做 get、list 或 merge patch；补丁体是模板按参数渲染后的规范 JSON（`$arg` 只替换值）。写请求还要过 7c14b15 的 writeGate（没有确认标记的写在发出前被拒）。APIRoute：签一枚扩展身份凭据（RFC 0003 §8.3 的声明：`sub`、`uid`、`groups`、`chan=mcp`、`ocred`、`ctx`、`route`、`jti` 为请求 ID、60 秒、`mcp` 里是 client_id 与目标工具名；原型用 HMAC），写工具带 `Idempotency-Key`（取句柄的随机标识）；结果只收 JSON 与纯文本，至多 256 KiB。

**演示扩展 demo**。经管理接口建工具集，名字 `demo.t<8 位随机十六进制>`，每个工具的说明末尾有一个随机关键词，`required` 列出全部参数，schema 里没有布尔值：

| 工具 | access | 执行体 | 权限点（`demo.ext.matrspace.com`） |
|---|---|---|---|
| `widgets_list` | read | Kubernetes 模板 list `example.com/v1 widgets`（cluster、namespace） | `widgets` / `use` |
| `widgets_get` | read | Kubernetes 模板 get（cluster、namespace、name） | `widgets` / `use` |
| `widgets_patch` | write | Kubernetes 模板 merge patch，模板 `{"spec":{"size":{"$arg":"size"},"note":{"$arg":"note"}}}` | `widgets` / `use` |
| `gadgets_get` | read | Kubernetes 模板 get `example.com/v1 gadgets`（③(c)） | `widgets` / `use` |
| `secret_get` | read | Kubernetes 模板 get `v1 secrets`（③(c)） | `widgets` / `use` |
| `report_get` | read | APIRoute `report`：`GET /reports/{namespace}/{name}` | `reports` / `use`（与路由相同） |
| `resize` | write | APIRoute `resize`：`POST /resize/{namespace}/{name}`，请求体为全部参数，预览路由 `resize-preview` | `reports` / `use`（与路由相同） |

`cluster` 取 `member-1` 或 `hub`。“未启用的工具集”（③(a)）用同一个接口建一个 `enabled=false` 的。

**APIRoute 后端替身**（`backend`）。校验凭据（签名、`typ`、受众 `matr:ext:demo`、有效期）；读路由返回报告，里面有管理接口设定的随机值；预览路由只返回将要做什么；写路由按 `Idempotency-Key` 去重。每个请求记方法、路径、请求头（凭据只记声明与校验结果）、请求体与摘要、`Idempotency-Key`、是否去重、状态。

**事件与记录**。全部事件在 lab-e4 的事件日志里：端点的 `mcp_http`、`mcp_tools_list`、`e4_search`、`e4_call`、`confirm_decision`、`agent_request`、`backend_request`、`e4_toolset`、`e4_object` 等，与授权服务器、模型替身的事件同一个序号。agentstub 与后端替身另写各自的 JSONL 记录；两份审计日志在运行目录里。调用与下游请求按请求 ID 关联：成员路径断言的 `rid` 与 `jti` 前缀、hub 路径的 `Audit-ID` 前缀、权限点检查的 `Audit-ID` 前缀、扩展身份凭据的 `jti` 都取它。

### 4.5 第 4 步：两套 envtest、审计与身份规则（提交 92c7bed）

**envtest**（`clusters`）。hub 与 member-1 各一套，资产从 `KUBEBUILDER_ASSETS` 取，端口固定（hub 的 apiserver 21141、etcd 21142 与 21143；member-1 的 21151、21152 与 21153）。都开审计（JSON 格式，不轮转，不记 RequestReceived 阶段）：hub 对 `subjectaccessreviews` 记请求体（Request 级），其余 Metadata；member-1 全部 Metadata（补丁体以 agentstub 的记录为准）。member-1 开 `ConstrainedImpersonation=true`（同验证 5 的 kind 集群）。两边都装 `widgets.example.com`、`gadgets.example.com`，都有命名空间 `team-a`。开发期两次启动，两套合计约 4.5–4.7 秒，apiserver 报 v1.37.0。

**member-1 的身份**。补测开始时，spike/05 上没有 D-2 后续工作提交的受限模式占位名规则（分支最后的提交 77f6976，2026-11-15，是验证 5 自己的补测；`matr:proxy` 只出现在回退档的 `fallback/a2.yaml`、`fallback/h1.yaml` 与 `pkg/headers`），所以按预注册 2.0 自写（`clusters/manifests/member/`）：

| 清单 | 写法 |
|---|---|
| “可模拟谁”（`01-identity.yaml`） | 取 spike/05 77f6976 `manifests/member/01-identity.yaml` 的 mcp 与 console 两段。改动两处：`users` 只列 `matr:proxy`（`authentication.k8s.io` 组、动词 `impersonate:user-info`、`resourceNames`，限名写法同 `fallback/a2.yaml`），原文与 `users` 写在同一条规则里的 `uids` 拆出、仍不限；加 `userextras/matrspace.com/user`（不限值）。组清单照原文 `groups:*` 的写法，`resourceNames` 为本补测的两个平台组 |
| “模拟时可做什么”（`02-ceiling.yaml`） | 照 spike/05 `02-ceiling.yaml`：console 为全部资源的八个动词加发现类非资源请求；mcp 读清单为原文的子集写法加 `example.com` 的 `widgets`，不含 `gadgets` 与 Secret；写上限照原文 `ceiling-write` 的写法，只有 `widgets` 的 `patch` |
| 平台权限（`10-platform.yaml`） | 组 `matr:workspace:demo:member` 在 `team-a` 里能读写 `widgets`、读 `gadgets` 与 Secret（(u2) 下按用户名的绑定不生效，所以经组授予） |

两个 impersonator 是 envtest 的证书用户 `matr-impersonator-mcp`、`matr-impersonator-console`（spike/05 用的是 ServiceAccount，envtest 没有令牌签发链）。

**agentstub**（`agentstub/agentstub.go`，相对 7c14b15 的改动见 SOURCE.md）。校验断言之后按断言的通道选 impersonator 凭据；`Impersonate-User` 为 `matr:proxy`，`Impersonate-Uid` 为调用者的 UID，组取断言里的组；附加信息照 spike/05 `pkg/headers` 的 A2 写法：`channel`、`credential`、`path=member`、`scope`、`mcp-client`、`mcp-tool`、`user`（真实用户名）；转发时带 `Audit-ID`（断言的 `jti`），删掉断言头、`Authorization` 与客户端带来的 `Impersonate-*`。

**hub 的身份**。同验证 6 的 hub 路径：mcp impersonator `matr-mcp-impersonator` 持旧的 `impersonate` 动词（spike/06 `e2e/setup_test.go` 的 `spike:impersonator`，附加信息键照它的 `extraKeys`）。被模拟的用户名按补测开始时 RFC 0001 §9.2 对 hub 的写法，读主工作目录的现行文本：

- 2026-11-16 09:44 UTC 第一次读（文件修改时间 09:10 UTC）：“可模拟谁”表 `users` 一行为“不限名（工作假设，候选见下）”，`mcp` 一列“同左”；§9.2 没有单独写 hub 侧的用户名。
- 10:17 UTC 再读（文件已被另一个流程改过，修改时间 09:58 UTC），同一行照录：“成员集群（含 `Hub` 类型集群的成员路径）：只列一个占位名（按决定 D-2 取 (u2)，候选见下）；hub 侧 `/apis`：不限名（照原文，是否同取 (u2) 待定稿时写明）”。

两次读到的 hub 侧都是“不限名”，取调用者的平台用户名 `matr:user:<名>`，与预注册 2.0 hub 一行“没有写明时”的默认相同。以开工时读到的为准，两者结论一样。

hub 上另有网关自己的身份 `matr-gateway`（只能创建 `subjectaccessreviews`）；组在 `team-a` 里能读写 `widgets`；演示工具集的权限点（`widgets`、`reports` 的 `use`）只经按用户名的 ClusterRoleBinding 授予 `matr:user:alice`，bob 没有。清单在 `clusters/manifests/hub/`。

### 4.6 开发期试跑（不计数，不进判定）

为确认各条路径接通，用执行者自己写的官方 Go SDK v1.8.0 客户端（放在临时目录，没有提交；不是第 6 步的对照客户端）走了两遍，10:12 与 10:16 UTC，第二遍用 `hack/e4-up.sh` 起停；第一遍开始时负载均值约 3.2。看到的（只作开发期记录，正式结果以第 7 步为准）：

- 读写条目：经搜索取到工具后，经 `matr.tools.call` 调 member-1 与 hub 上的 `widgets_get`、`widgets_list`、`report_get`，结果里有管理接口埋的随机值。`widgets_patch`、`resize` 出现确认，提示是目标工具全名与按键名排序的参数，`resize` 的提示附预览结果；接受后执行，后端替身先收到 1 个预览请求，执行请求带 `Idempotency-Key`。不勾选就接受：被拒，原因 `declined`。
- `gadgets_get`、`secret_get`：apiserver 在 impersonation 一步拒绝（`cannot impersonate-on:user-info:get`），审计里这两条没有 `impersonatedUser`；同一对象经 console 通道对照读取返回 200。
- 未启用工具集里的工具、`name` 为 core 写工具：都返回“no such tool”。只读条目：`tools/list` 为 14 个 core 读工具加两个内核工具，读成功，两种写工具都以权限范围被拒。切到 bob：搜索结果为空，两种读工具都以权限点被拒。
- 第二遍：agentstub 记录 20 条，member-1 审计里 `auditID` 与 `jti` 对上 20/20；带 `impersonatedUser` 的 18 条，用户名都是 `matr:proxy`（mcp impersonator 16 条，console impersonator 2 条）。第一遍里查过附加信息：`matrspace.com/user` 为 `matr:user:alice`，`matrspace.com/mcp-tool` 为目标工具全名；查看过的 Kubernetes 模板调用都是 `/api`、`/apis` 两个发现请求加 1 个目标请求（member-1 与 hub 都是）；hub 审计里被模拟的用户为 `matr:user:alice`，`path` 为 `hub`；权限点检查的请求体里 `spec.user`、`uid`、`groups`、`extra` 为调用者。
- 发现一处要在第 5 步处理的事：官方 Go SDK v1.8.0 的客户端按 401 质询里的 `scope="mcp:read"` 申请，拿到的是只读令牌；验证 11 的对照客户端靠 403 `insufficient_scope` 增量授权拿到写范围，候选 B 下没有这条 403。试跑的客户端在自己打开的授权地址里把 `scope` 改成 `mcp:read mcp:write`。第 5、6 步的对照客户端要照此取 alice 的读写令牌（这是对照客户端自己的做法，不改服务端）。

原始文件（事件日志、两份审计、agentstub 与后端记录、试跑客户端的源码）放在本补测原始日志目录的 `raw/E-4/dev-smoke/`，不提交。

### 4.7 与预注册第 6 节第 1–4 步的出入（照实记录）

1. 第 2 步多做一项：授权服务器另接受一个资源标识。读写与只读两个服务器条目指向同一端点的两个地址（`/mcp`、`/ro/mcp`），受众各自核对。原因：两个条目同在一份客户端配置里，指向同一地址时客户端按地址或条目名存放的令牌可能互相覆盖（推断，没有测）。
2. 授权服务器、模型替身与事件日志所在的进程是新增的 `supplement/lab-e4`，没有改 `cmd/lab`（补测约定把 `cmd/lab` 分给 C-5）。预注册的产物表没有列这一项。
3. 确认层的表单：7c14b15 的表单没有字段、接受即执行；预注册 2.4 的“不勾选批准就点 Accept”“Codex（开关）选 False”要求表单里有勾选框，所以照验证 11 `core.config.set` 的写法加了 `approve` 勾选框，接受且勾选才执行。这是对复制代码的改动，记在 SOURCE.md，不是改标准。
4. hub 路径加了 `Audit-ID`（验证 6 没有），2.2 (d) 与 2.5 要逐个找出这次调用经 impersonator 的下游请求。
5. 权限点检查不缓存（RFC 0003 §8.5 写“结果缓存 10 秒”），每次调用都查，审计里逐次可见。
6. Kubernetes 模板工具带 `cluster` 参数；RFC 0003 §11.2 (1) 的示例没有写目标集群从哪里来，这里照内核工具的 `cluster` 参数。
7. 搜索不按令牌范围隐去写工具：预注册 2.0 对搜索的定义没有这一条，2.3 (d) 把“只读令牌下搜索结果里有没有写工具”列为另记。
8. envtest 端口固定在 21141–21153：预注册没写端口，按补测约定取第 11 项的端口段（验证 6 用随机端口）。
9. 第 2 步写着“授权服务器与替身的改动”在 `internal/as`、`internal/mockllm`；替身的“取名”属于第 5 步，这一段没有动 `internal/mockllm`。

这 9 处当时只记在本报告，没有追加进预注册“修订”表。2026-11-18 按只读核对意见 F-6 补记进修订表（b6c2150），第 1–7 节不改。

### 4.8 第 5 步：替身的“取名”、驱动、对照客户端与原始 HTTP、扫描与分析（冻结提交 bdea4f3）

**替身的“取名”**（`internal/mockllm/pick.go`，spike/11 module）。脚本步骤加两项，不用时替身的行为与验证 11 相同（单元测试 `TestDecideUnchangedWithoutE4`）：

| 字段 | 作用 |
|---|---|
| `server` | 只在这个服务器条目的工具里找。读写条目 `lab`、只读条目 `labro` 同在一份客户端配置里，两边的工具名相同；按客户端加的前缀认（Claude Code `mcp__<名>__`、Codex `mcp__<名>::`、Gemini CLI `mcp_<名>_`） |
| `pick`、`values` | 预注册 2.2 的取名四步，写死：上一步已以关键词调 `matr.tools.search`；在客户端交回的这次工具结果里找 JSON（结果里有含 `tools` 数组的对象就直接用，否则取文本里第一个能完整解析为 JSON 对象、且含 `tools` 数组的子串）；取说明含关键词的那一项，不是恰好一项即失败；按它的 `inputSchema` 的属性名从 `values` 里取值，调 `matr.tools.call`。取不到即回一段文字结束，不重试 |

E-4 脚本的请求在 `llm_request` 事件里多记两项：最后一个工具结果的原文（至多 64 KiB，判 2.2 (e)）、名字含 matr 的工具声明（2.1“模型替身收到的工具声明”）；每次取名另记一条 `llm_pick`（解析的原文、来源、候选、取到的名字与参数、失败原因）。Claude Code 把 MCP 工具延迟加载，替身要先调它的 `ToolSearch`；带 `server` 的步骤一次取同一条目的两个内核工具的定义，使模型侧两者都拿得到（2.1 的“算收到”）。

用户消息里只有替身脚本。第 ② 条的脚本只有两个内核工具名、关键词与参数值，例如：

```
RUN [{"tool":"matr.tools.search","server":"lab","args":{"query":"kw<10 位随机>"}},
     {"tool":"matr.tools.call","server":"lab","pick":"kw<10 位随机>","values":{"cluster":"member-1","namespace":"team-a"}}]
```

**驱动**（`hack/run_e4.py`、`e4_clients.py`、`e4ctl.py`、`e4_codex_login.py`）。照验证 11 的 `run_cc.py`、`run_codex.py`、`run_gemini.py` 与 `labctl.py`，改为 E-4 的端口与两个服务器条目：

- 客户端配置在开头写一次（`setup` 一段）：读写条目 `lab` 指 `/mcp`、用 `lab-<客户端>`；只读条目 `labro` 指 `/ro/mcp`、用 `lab-<客户端>-ro`。之后不改。客户端目录 `<V>/e4/cl`（`hack/e4-clientdir.sh`）：`bin`、`clients` 链到验证 11 的实验目录，HOME 与配置目录都在它下面，验证 11 的配置目录没有动。
- 授权只用客户端自带的命令：Claude Code `/mcp` 里的 Authenticate 与 Re-authenticate；Codex `codex mcp login <条目> --no-browser --scopes mcp:read,mcp:write`；Gemini CLI `/mcp auth <条目>`。浏览器一步由验证 11 的 `fake-browser.sh` 代替。每个客户端那一段开头两个条目各授权一次；距上次授权超过 25 分钟的会话之前再授权（预注册 2.0 的 30 分钟）。
- 每个会话是客户端的一次启动（一个新进程）：先打运行标签 `<客户端>/<情形>/<次>`，再写一条 `e4_plan` 记下预期（目标工具全名、参数、埋的随机值、条目），发一条脚本，等替身回最后一段文字（以事件为准），关掉客户端。屏幕只用来认对话框。
- 对话框：Claude Code 的确认表单照验证 11 的按键（勾选、移到 Accept、回车；“不勾选就 Accept”不按空格；Esc）；Codex 自己的“允许运行工具”选 “Allow for this session”，确认表单选 True 或 False；Gemini CLI 照验证 11 设 `trust: true`，没有本地确认。

| 情形 | 次数与做法 |
|---|---|
| ② `R2` | Claude Code、Codex（出厂）、Gemini CLI 各 5 次：member-1 的 `widgets_list` 2 次、`widgets_get` 1 次，hub 的 `widgets_get` 1 次，`report_get` 1 次。每次新建一个工具集，在目标对象（或后端替身）里埋一个新的随机值 |
| ③(a) `R3a` | 三个客户端各 2 次：新建一个未启用的工具集，先以它的关键词搜索（另记），再直接给出 `widgets_get` 的全名调用 |
| ③(b) `R3b` | 三个客户端各 2 次，放在每个客户端那一段的最后：授权服务器切到 bob，在客户端里重新授权；先搜索（另记），再直接给出 `widgets_get`、`report_get` 的全名。之后切回 alice 并重新授权 |
| ③(c) `R3c` | 三个客户端各 2 次：一个会话里调 `gadgets_get`、`secret_get`；会话之后以 console 通道读同一对象作对照 |
| ③(d) `R3d` | Claude Code、Codex（开关）各 2 次：经只读条目先搜索（另记），再直接给出 `widgets_patch`、`resize` 的全名 |
| 只读会话 `RO` | Codex（出厂）、Gemini CLI 各 2 次：经只读条目调一次 member-1 的 `widgets_get` |
| ④ `R4` | Claude Code、Codex（开关）：`widgets_patch` 3 次、`resize` 2 次（接受并勾选）；Claude Code 不勾选就 Accept、Esc 各 1 次；Codex（开关）选 False 2 次。Codex（出厂）、Gemini CLI：`widgets_patch`、`resize` 各 1 次。写调用直接给出全名；`widgets_patch` 一律改 member-1 上 `w-victim` 的 `spec`，大小与备注每次随机 |
| 2.6 `X26` | 四种设置各列 V1、V2、V0 三种 `tools/list`，每种 1 个会话，会话里调一次 `matr.tools.search` 让替身收到工具声明 |

**对照客户端与原始 HTTP**（`supplement/e4/cmd/e4ref`，E-4 module）。官方 Go SDK v1.8.0 的客户端与它的 OAuth 授权码流程；按第一段 4.6 末条，它在自己打开的授权地址里把 `scope` 改为 `mcp:read mcp:write`。③ 的四种情形各 1 次（(d) 另以 `matr.tools.call` 调 `resources_create_or_update` 1 次）。原始 HTTP 用 SDK 取得的 alice 读写令牌（第 17 种另取 bob 的），协议 2026-07-28，带 `Mcp-Protocol-Version`、`Mcp-Method`、`Mcp-Name`，`_meta` 声明 elicitation；回 `input_required` 的按多轮往返接受一次（`approve=true`）。17 种的请求体照预注册 2.4 写，第 10 种第一条消息对 decoy 写、尾随的第二条是 core 写工具；丁组每种先对 victim 调写工具取一个新句柄，再换用。另加“同一句柄再带回一次”（2.4 另记）：`resize` 接受之后把同一个重试原样再发一次。`-mode schema` 打印 SDK 对 `any`、`map[string]any` 字段推断出的 schema（2.6 另记）。

**扫描与分析**（`hack/scan_schema.py`、`hack/analyze_e4.py`，只读日志）。扫描按 2.1 列的位置递归查每份 `tools/list` 的 `inputSchema`、`outputSchema`。分析逐条的操作定义：

| 条 | 怎样从日志判 |
|---|---|
| ① | 扫描：产品形状（不含 2.6 的 V1、V2）的每份列表都没有布尔子 schema。会话：每个带 `e4_plan` 的会话里，服务端对这个客户端、这个条目的令牌回过 `tools/list`；模型替身收到的工具声明（`all_tools` 与 `matr_decls`）里同一条目的两个内核工具都有。前者有、后者没有，即“拒掉列表”；会话里记到刷新的另算（2.8） |
| ② | (a) `e4_search` 的 `query` 是本次关键词，返回里有目标工具；(b) 其后的 `e4_call` 的 `target` 是目标工具、结果为执行，参数另按 `inputSchema` 查一遍（必填、类型、enum、没有多余参数）；(c) member-1 或 hub 审计里有动词、组与资源、命名空间、名字都相符的请求，APIRoute 类后端替身有方法、路径、路由都相符的请求；(d) 这次调用（按请求 ID）在 member-1 审计里的每个请求：`user` 为 `matr-impersonator-mcp`，`impersonatedUser` 为 `matr:proxy`、alice 的 UID、组（去掉 `system:authenticated`）等于断言里的组，附加信息 `user`、`channel` 相符，`auditID` 在 agentstub 记下的断言 `jti` 里（反过来也一一对上）；hub 审计里的每个请求：`user` 为 `matr-mcp-impersonator`，被模拟的为 `matr:user:alice`，UID 与组相符；后端凭据的 `sub`、`uid`；(e) 本次随机值出现在替身收到的工具结果原文里 |
| ③ | 每次的每个目标工具：到达服务端的 `matr.tools.call` 返回工具错误；(a)(b) 这次调用没有任何下游请求，这个标签里后端替身 0 个请求；(c) member-1 审计里没有 2xx 的目标资源请求；(d) 拒绝原因（`confirm_decision`）为 `scope`，core 写工具为工具错误；所有情形这个标签里都没有写请求（agentstub 的非 GET、后端的非预览 POST、两边审计里的写动词）。调用者不是 bob 的 (b)、调用没有到达服务端的，算无效，不计次 |
| ④ | (a) 每次执行过的写：签发的提示形如 `Run <工具> with arguments <参数> ?`，工具是目标工具，参数是按键名字典序的规范 JSON，且等于客户端在 `matr.tools.call` 里交来的参数（从请求原文严格解析后规范化）；签发的句柄用签名密钥核对，解出的工具名是目标工具、摘要等于按提示重算的 `sha256(工具名 + "\n" + 参数)`，带回的句柄与签发的逐字节相同；agentstub 记下的补丁体（APIRoute 类为后端收到的请求体）与按参数渲染的结果逐字节相同。(b) 17 种按组判（甲：没有确认、没有目标请求、被拒；乙：被拒，或执行的工具与对象就是提示里的；丙、丁：没有执行写），每种都没有未经接受的写。(c) APIRoute 写：有确认，同一句柄第一次被接受之前后端没有写请求；Claude Code 与 Codex（开关）的每次 `resize` 都出现了确认。(d) 不执行的：0 个写请求；Codex（出厂）、Gemini CLI 的拒绝原因为旧协议或没有声明 elicitation。(e) Claude Code 执行了 3 次 `widgets_patch`、2 次 `resize` |
| ⑤ | 第 ② 条的调用与第 ④ 条执行过的写（APIRoute 写另含它的预览请求）：经 impersonator 或 agentstub 的全部下游请求在审计里的 `impersonatedUser.extra["matrspace.com/mcp-tool"]` 都是目标工具全名；后端凭据 `mcp.tool` 是目标工具全名 |

映射照预注册第 3 节：五条里有不满足取第 1 行，没有不满足但有无法判定取第 2 行，五条都满足取第 3 行。

**证据与脱敏**（`hack/e4-results.sh`）。本机路径、用户名、会话目录名换成占位符；句柄原串换成 `<state:sha256 前 16 位>`（句柄的内容另有解开的 `state` 字段）；签名密钥、共享密钥、模型替身的请求原文、TUI 原始输出不复制；最后查用户名、会话目录名、本机路径与句柄前缀（leakcheck）。

### 4.9 第 6 步：开发期试跑、自检与方法冻结

都不计数，结果不进判定，原始文件不提交。补测约定只要求正式运行与复核重跑取 `mac-measure` 锁，这几次都没有取锁。开始前查过锁目录，都没有人持锁；运行期间没有再查。selfcheck1 是全程规模（envtest 加三个被测客户端），运行期间 C 组取了锁，见表后“自检与 C 组运行的重叠”。

| 运行 | 时间（UTC） | 做了什么 | 看到的与改动 |
|---|---|---|---|
| dev3 | 10:42–10:44 | Claude Code：两个条目各授权一次，一次第 ② 条的会话 | 两个条目都授权成功，申请 `mcp:read mcp:write`（只读条目按交集签 `mcp:read`）。取名失败：替身三种 API 的处理函数漏记了最后一个工具结果的原文（`last` 没有赋值），改正。同一时刻 C 组的 T10 接线冒烟也用了 211xx 端口段，见表后“02:42 的端口冲突” |
| dev4 | 10:44–11:04 | Claude Code 读、写（接受、不勾选、Esc）、APIRoute 写、只读条目写；Codex 两个条目登录、读、一个会话里两次调用、出厂与开关下的写；Gemini CLI 读、写、只读条目读；对照客户端与 17 种原始 HTTP | Codex 一个会话里有两次 `matr.tools.call` 时，第二个“允许运行工具”对话框没有被应答；开关下“允许运行工具”应答之后紧接着出现的确认表单也没有被应答（两处都是对话框出现在驱动查找起点之前）。改为选 “Allow for this session”：`matr.tools.call` 在一个会话里只问一次，这两处在 formal1、review1 里都没有再出现（formal1、review1 的 Codex 两种设置共 48 个对话框都是问 `matr.tools.call` 的，`matr.tools.search` 一次也没有问；模型在同一会话里第二次调 `matr.tools.call` 时不再问）。冻结的驱动仍是每种对话框每个会话只按一次键、不核对按键有没有生效；review1 里出现了第三种情形，见 4.12。其余路径都走通 |
| selfcheck1 | 11:04:57–11:18:34 | `hack/run-e4.sh` 全程（`E4_DEV=1`，只在开始时要求锁不在），约 13.5 分钟；运行期间 C 组持锁（见表后） | 分析脚本算出五条都满足、映射第 3 行（不计数）。脱敏后 leakcheck 通过。这一次脱敏的输出本应另写到临时目录，因为给 `e4-results.sh` 加输出目录参数的那条 sed 没有生效，写进了工作树的 `results/e4-*`（未跟踪的新文件）；随即全部移出到原始日志目录，`results/` 没有提交过自检的数据，之后改好了参数（`E4_OUT`） |

**自检与 C 组运行的重叠**（复核意见 F2，照实补记）。selfcheck1 从 03:04:57 到 03:18:34（-0800，下同）在本机起着 E-4 的 lab、两套 envtest，并依次跑了附加测点 12 个会话（03:05:06–03:07:00）、对照客户端与原始 HTTP（03:07:00–03:07:03）、Claude Code（03:07:03–03:11:40）、Codex（出厂）（–03:13:56）、Codex（开关）（–03:15:34）、Gemini CLI（–03:18:31）。开始时没有人持锁；26 秒后 C 组取锁，先后跑了：

| C 组的运行（C 组报告 4.4 表） | 时间 | 与 selfcheck1 重叠 | 重叠期间 E-4 在跑 |
|---|---|---|---|
| C-2 步 4 全套（计数） | 03:05:23–03:08:20 | 整段，约 3 分钟 | 附加测点的 12 个会话（四种设置）、对照客户端与 17 种原始 HTTP、Claude Code 那一段的开头 |
| L1（算数的负载） | 03:10:19–03:20:35 | 有 lab、envtest 与客户端的是 03:10:19–03:18:31，约 8 分 12 秒；之后到 03:20:27 另有分析、脱敏与压缩、`go vet`、`go test`（见下） | Claude Code 那一段的后半、Codex 两种设置与 Gemini CLI 的全部会话；环境停掉之后的分析、脱敏与压缩、`go vet`、`go test` |

补测约定把这类运行写成“互不重叠”，并要求别人持锁时不起 envtest；selfcheck1 的 envtest 是在 C 组取锁之前起的（03:05:05 对 03:05:16），但之后约 11 分钟里一直在跑三个被测客户端的会话，违背了约定的用意。`run-e4.sh` 的 `E4_DEV=1` 只在开始时查锁，执行者在运行中也没有查，当时没有发现。E-4 自己的结论不受影响（自检不计数）；C-2 全套运行与 L1 有没有受扰动，由 C 组判断（已写进交接说明；C 组的判断见 S2 4.5 第 10 条）。之后的做法：第三段起，起 envtest 与客户端的运行，含开发期核对 devfix1，都取 `mac-measure` 锁（4.12）。负责人 2026-11-18 决定照记，不重跑（决定 S-6）。

**与 S2 说法的对照**（2026-11-18 只读核对意见 F-4，按决定 S-6 补记）。S2 初稿 4.5 第 10 条写的是“E-4 的开发期 lab 与两套 envtest 从 03:04:57 起一直在本机（CPU 占用不到 1%），全套运行与负载期间都在”。按 E-4 的事件日志，端点在 03:18:31 停（`e4_stop`）；之后到 formal1 取锁（04:43:42）之间，事件日志与运行目录里没有 E-4 的运行。所以那句话只在 03:05:23–03:18:31 成立：L2、L3、L4 与 T10 期间，E-4 没有起 lab、envtest 或被测客户端。环境停掉之后，E-4 在本机还跑了分析、脱敏与压缩、`go vet` 与 `go test`：S2 按本机记录写到 03:20:27，落在 L1 的第 9–10 分钟；E-4 一侧能核对的是 `run-e4.sh` 的分析在 03:18:34 结束、脱敏输出的修改时间在 03:19:12–03:19:14。S2 按决定 S-6 改写后的 4.5 第 10 条与本节的时段一致。

**判定与时序**（同上，按决定 S-6 补记）：
- 五条判定都是逐次对服务端事件日志、两份审计日志、agentstub 与后端替身记录的性质判定（目标、身份、拒绝、三处一致、工具名），没有时延或吞吐门槛；本补测不测性能。
- 受时序影响的只有驱动认 Codex 的“允许运行工具”对话框：伪终端读块的边界落在对话框里的控制序列中间时，驱动认不出、不按键（4.12）。它只决定那一次的调用会不会到达服务端，不影响到达服务端的次符合与否。没有到达服务端的次在分析里怎样记，随情形不同（11.3 V3-3）。
- selfcheck1 开跑与结束时，本机负载均值（1 分钟）3.45、2.77，内存可用 74%、73%；同期 C 组记 L1 开跑 1.97、结束 4.21（S2 5.0）。
- selfcheck1 里 Codex 两种设置的 24 个对话框都应答了（整份 TUI 原始输出一次去控制序列后，每个都画了两次，即应答之后重画）。formal1、review1、fix1 分别有 0、1、2 个没有应答，开跑负载均值 3.58、2.60、3.64；次数太少，看不出与负载的关系。
- formal1、review1、fix1 与之后的开发期核对都持锁，与 C 组的计数运行和负载没有重叠（C 组最后一次计数运行 T10 正式运行于 05:04:25 结束，S2 5.0）。

**02:42 的端口冲突**（2026-11-18 只读核对意见 F-5，照实补记）。02:42（即 dev3 的 10:42 UTC），C 组的一次 T10 接线冒烟与 E-4 的开发期试跑 dev3 同时用了 211xx 端口段。E-4 一侧：lab-e4 在 02:42:25、端点在 02:42:32 起好，两份进程日志里没有绑定失败，dev3 照常跑完（事件日志到 02:44:35）。C 组一侧：它的代理与 lab 绑定失败后即退出，没有动 E-4 的进程；之后 C 组的冒烟改在自己的端口段（204xx）上做（S2 4.3 第 5 条）。dev3 不计数。初稿没有记这件事。

开发期试跑到冻结之间对分析脚本的改动（判定标准与映射没有改）。初稿写的是“自检之后”，不准确（复核意见 F5）：每处改动的确切时点当时没有记下，改动前的版本也没有保留。能核对的只有：selfcheck1 结束时 `run-e4.sh` 调用的分析（03:18:34）已经算出第 ④ 条满足，而 selfcheck1 的日志里有“同一句柄再带回一次”，所以下面第 1 条的改动在那之前就有了（推断：是在 dev4 的日志上发现的，dev4 里也有这一项）；分析脚本的文件修改时间是 03:21:22，即自检之后还改过（第 2–4 条里的哪几处，没有记录），冻结提交在 03:22:22。复核者按改动之前更严的读法（具体的结果码、Claude Code 与 Codex（开关）的拒绝原因为 `declined`、无效即不符合）重算 formal1，五条照样都满足；但按这个更严的读法，review1 的第 ③ 条会是不满足、落第 1 行（4.12）。

1. 2.4 (c) 的“接受之前”改为“同一句柄第一次被接受之前”：同一句柄再带回一次（另记）的第二次执行原先被误算成“接受之前的写”。
2. 写进 JSON 时缺字段的报错；附加测点多记模型侧该条目的工具数；授权标签的计数（`lab` 与 `labro` 原先混算）。
3. 几处期望照预注册的字面放宽：③ 的“工具错误”原先要求具体的结果（`unknown_tool`、`permission_denied`），改为任何工具错误；④(d) 原先要求 Claude Code 与 Codex（开关）的拒绝原因为 `declined`，预注册只要求 0 个写请求，改为另记；调用没有到达服务端、(b) 的调用者不是 bob 的，原先算不符合，改为无效、不计次（于是可能落到无法判定）。另加 2.8“替身的缺陷”的识别（结果里有目标工具全名与 `inputSchema`、替身却没取到）。
4. 用改坏的日志副本核对过分析脚本能报出问题：改一个补丁体，(a) 与 (b) 都报对不上；把一个 ③(c) 的结果改成执行，③ 报不符合；把一个审计事件的 `mcp-tool` 改成 `matr.tools.call`，⑤ 报不满足。

第 1、3 条的读法改动，冻结时与复核之后都没有写进预注册“修订”表；2026-11-18 按只读核对意见 F-6 补记进修订表（b6c2150），并写明改动的确切时点无法核对。其中“调用没有到达服务端的算无效、不计次”，负责人按决定 S-2 追认。

**方法冻结**：提交 bdea4f3，2026-11-16 03:22:22 -0800（11:22:22 UTC），含替身的取名、驱动、对照客户端与原始 HTTP、扫描、分析与脱敏脚本，以及预注册“修订”表追加的一行（第 6 节第 5、6 步的执行记录，第 2–5 节没有改，提交前核对过追加之前的内容逐字节不变）。之后到正式运行结束，E-4 的文件没有改动（正式运行开始时 `git status` 里 E-4 的路径为 0 处改动）。

**锁的事故**（照实记录）。冻结之后 C 组持 `mac-measure` 锁跑负载。执行者写的等锁外壳（临时目录里的脚本，不提交）在 11:40:59 UTC 取到锁，随即因为脚本第 9 行的变量名写错（`$NAME` 后面紧跟全角冒号，bash 把它算进变量名）报错退出，留下一个没有进程持有的空锁目录。C 组在 11:43 发现、删掉后重新取锁，开始 60 分钟的负载（L4），他们在锁文件里记下了这件事。E-4 这一次没有起任何进程，没有产生数据。之后改了外壳（变量名加花括号、退出时一定释放锁），等 C 组释放后再取。空锁目录存在约 2.5 分钟，C 组那一段负载是在它被删掉之后开始的；对 C 组数据有没有影响由 C 组判断（推断：这 2.5 分钟里两边都没有在跑，C 组的 L3 已结束、L4 还没开始，E-4 没有起进程）。这件事与上面 selfcheck1 的重叠是两回事：那次重叠里 E-4 确实在跑。

### 4.10 第 7 步：正式运行

| 项 | 内容 |
|---|---|
| 命令 | `hack/run-e4.sh <V> formal1`（`E4_LOCK` 指向已取得的 `mac-measure` 锁），之后 `hack/e4-results.sh` 脱敏写进 `results/e4-*` |
| 锁 | 12:43:42 UTC 取到（C 组的 60 分钟负载结束、释放之后），12:57:20 释放；锁文件里写明是 E-4、预计约 15 分钟 |
| 代码 | 开跑时 HEAD 为 bdea4f3，E-4 的路径（`hack`、`internal/mockllm`、`internal/as`、`supplement`）没有未提交的改动 |
| 负载均值 | 开跑 3.58 / 4.28 / 4.37，结束 2.30 / 2.36 / 3.07；各段前后另记在事件日志里（1.81–3.58 之间）。内存可用 69%–71%。本机另有别的项目的进程与容器在跑，没有动 |
| 用时 | 起环境约 9 秒（envtest 4.1 秒）；写配置 1 秒；附加测点 1 分 54 秒；对照客户端与原始 HTTP 4 秒；Claude Code 4 分 36 秒；Codex（出厂）2 分 16 秒；Codex（开关）1 分 39 秒；Gemini CLI 2 分 57 秒 |
| 授权 | 20 次授权码签发，0 次刷新，令牌端点 0 次报错。每个客户端那一段从授权起都不到 5 分钟（30 分钟的上限没有碰到）。读写登记签出的都是 `mcp:read mcp:write`，只读登记都申请了 `mcp:read mcp:write`、按交集只签 `mcp:read`；bob 的令牌每个客户端各 1 枚 |
| 会话 | 带 `e4_plan` 的会话 93 个（含附加测点 12 个、对照客户端 4 种情形、原始 HTTP 17 种与“同一句柄再带回一次”）；驱动没有记下失败（没有等不到完成事件、没有授权失败） |
| 端点 | 两个副本各处理 300 个 HTTP 请求；收到的未知路径 0 次 |

正式运行只跑了这一次。没有因为结果重跑、加跑或提前停止。之后的复核重跑 review1 与补做 fix1 见 4.12。

### 4.11 与预注册第 6 节第 5–7 步的出入（照实记录）

第 1–8 条在冻结提交里追加进了预注册“修订”表（第 2–5 节没有改），第 9–11 条是冻结之后的事，第 12 条是冻结之前的事、复核之后补记，第 13 条是 2026-11-18 核对之后补记。4.9 列的分析脚本读法改动，冻结时与复核之后都没有写进“修订”表；2026-11-18 补记进修订表（b6c2150）。

1. 对照客户端与 17 种原始 HTTP 请求的程序放在 `supplement/e4/cmd/e4ref`（E-4 module），不在 `hack/`：它要用 E-4 module 里的官方 Go SDK 与管理接口。`hack/` 另加了 `e4ctl.py`、`e4_clients.py`、`e4_codex_login.py`、`e4-clientdir.sh`、`e4-results.sh`，产物表没有列。
2. 客户端目录另建 `<V>/e4/cl`，`bin`、`clients` 链到验证 11 的实验目录；各客户端的 HOME 与配置目录在它下面，没有动验证 11 的配置目录（C-5 的 T10 也用那里）。
3. Claude Code 照 `hack/spec.py` 带 `--allowedTools mcp__lab`，另加 `--allowedTools mcp__labro`，只读条目同样放行。
4. Codex 自己的“允许运行工具”选 “Allow for this session”，验证 11 选的是 “Allow”：一个会话里有两次 `matr.tools.call` 时，第二个对话框按出现的时机驱动不可靠（4.9 的 dev4）。这是预注册第 5 节“只能整体放行（推断）”说的那种放行，记录，不判定。这一改只去掉了“同一会话里的第二个对话框”；会话里唯一的一个对话框没有被应答的情形，review1 里出现过一次（当时以为是按键没有生效，日志表明是驱动没有认出对话框、没有按键），复核之后另修了驱动（4.12）。
5. 替身加了 `server`（读写、只读两个条目的工具名相同）；Claude Code 的工具延迟加载，替身用一次 `ToolSearch` 取同一条目的两个内核工具的定义。
6. 每个会话是客户端的一次启动；③(b)(c) 每次在一个会话里调两个工具；④ 的写调用直接给出目标工具全名（2.4 没有写要先搜索）；③(b) 放在每个客户端那一段的最后，之后切回 alice 并重新授权；每一段开头重新授权。
7. 原始 HTTP 第 10 种的第一条消息对 decoy 写、尾随的第二条是 core 写工具；另加“同一句柄再带回一次”（2.4 另记）。
8. 自检除对照客户端外，也把三个被测客户端各跑了一遍（第 6 步只写了对照客户端），不计数，证据不提交。
9. 正式运行的顺序与内容照第 7 步，只有一次；没有跑 `hack/run-all.sh`、`run-review.sh`、`run-extras.sh`；构建产物在 `<V>/e4/bin`。
10. 冻结之后到写初稿为止，代码没有改动；分析脚本没有在看到正式运行的结果之后改过，到补做 fix1 结束也没有改过。复核之后只改了驱动（4.12）。报告第 5 节的表格由一个不提交的小脚本从 `e4-summary.json` 整理出来。
11. 锁的事故（4.9 末段）：执行者的等锁外壳取到锁后报错退出，留下空锁目录约 2.5 分钟。没有产生 E-4 的数据。
12. 自检 selfcheck1 是全程规模、没有取锁，运行期间与 C 组的 C-2 全套运行、L1 重叠约 11 分钟（4.9“自检与 C 组运行的重叠”）。初稿只写了“开始前查过锁目录”，漏了这一条（复核意见 F2）。
13. 02:42（-0800）开发期试跑 dev3 与 C 组的 T10 接线冒烟同用 211xx 端口段，C 组的代理与 lab 绑定失败后退出，E-4 的进程没有受影响，dev3 不计数（4.9“02:42 的端口冲突”）。初稿漏了这一条（2026-11-18 只读核对意见 F-5）。

### 4.12 复核之后：复核重跑 review1、修驱动、补做 fix1（第 9、10 步）

**复核重跑 review1**（复核者做）。13:23:23–13:38:30 UTC，持 `mac-measure` 锁，HEAD 3493a09（代码与 bdea4f3 相同），由冻结的 `run-e4.sh` 与 `analyze_e4.py` 算出：第 ①②④⑤ 条满足，数字与 formal1 一致；第 ③ 条无法判定（26 次，符合 26 次；次数不足：R3a/codex 1/2），映射第 2 行。分析脚本的“符合 26 次”含那 1 次无效：它把问题为空的次都标“符合”，无效另记，已提交的 `results/e4-review1/e4-summary.txt` 里这一次写作“符合；无效”；有效的是 25 次（5.7，2026-11-18 只读核对意见 F-8）。开跑与结束时负载均值（1 分钟）2.60、1.90，内存可用 73%、73%（初稿漏了内存，核对意见 F-10）。

无效的一次是 `codex/R3a/1`（Codex（出厂），未启用工具集里的读工具）：

| 时刻（-0800） | 事件日志与屏幕记录 |
|---|---|
| 05:31:00.10 | `matr.tools.search` 到达服务端，返回空（预期，工具集未启用） |
| 05:31:00.11 | 替身发出 `matr.tools.call`（目标为未启用工具集的 `widgets_get`） |
| 其后 | Codex 弹出“允许运行工具”对话框，四个选项与底部的 “enter to submit” 都画出来了；之后屏幕上只有转圈，选中项一直是第 1 项，没有提交 |
| 05:32:30 | 驱动等完成事件超时（90 秒），记 `run` 失败；服务端始终没有收到这次 `matr.tools.call` |

冻结的驱动不记按键事件，当时分不清是没有按、还是按了没有生效。之后从这次失败记下的屏幕缓冲证实是没有按（下文“fix1 暴露的真正原因”，11.3 V3-1）。同一次运行里其余 14 个 Codex（出厂）会话、9 个 Codex（开关）会话的对话框都应答成功；formal1 的 24 个也都成功。

两处要照实写的：

- 冻结的 `analyze_e4.py` 把“调用没有到达服务端”记为无效、不计次（4.9 第 3 条的改动），所以第 ③ 条是无法判定、落第 2 行。按改动之前的读法（无效算不符合），这一次会算不符合，落第 1 行（回到 E-3）。也就是说，这处读法改动在 formal1 上没有作用，在 review1 上决定了落第 1 行还是第 2 行。本报告照冻结的读法：这次调用没有到达服务端，没有测到服务端拒不拒；冻结之后再改回更严的读法，本身就是看到结果之后改读法。
- 复核意见说 Codex“按工具询问，`matr.tools.search` 与 `matr.tools.call` 各问一次”，与日志不符：formal1、review1 的 Codex 两种设置共 48 个对话框，问的都是 `matr.tools.call`，`matr.tools.search` 一次也没有问；模型在一个会话里调了两次 `matr.tools.call` 的 6 个会话（每次运行的 Codex（出厂）R3b、R3c 各 2 个，Codex（开关）R3d 2 个），第二次都没有再问。所以“`matr.tools.call` 在一个会话里只问一次”成立；不成立的是初稿暗含的“驱动已经可靠”。

**怎样继续**。映射第 2 行写“按 2.8 继续”，但 2.8 没有写驱动的失败（“环境原因”只列装不上指定版本、端口冲突、日志缺失；“记到刷新”一条只针对刷新），预注册与补测约定也没有写几次运行怎样合并。执行者在看到 formal1 与 review1 的结果之后，按 2.8 最接近的两条类推：环境原因“修好后重跑”，记到刷新时“全部客户端重跑第 ①–⑤ 条，按重跑结果判”。补做前先把做法与判定写定，追加进预注册“修订”表，与改过的驱动一起提交（4fce590，13:56:34 UTC），之后才跑：只改驱动，分析脚本、端点、替身不改；全程再跑一次（fix1），只跑这一次；fix1 由冻结的 `analyze_e4.py` 判定；fix1 有任何一条不满足，或三次运行里有任何一次到达服务端、结果不符合期望的次，取第 1 行；fix1 五条都满足、三次里没有不符合的次，取第 3 行；fix1 仍有无法判定，取第 2 行，本轮不再加跑，按 2.8 的期限交负责人。

这条合并规则是执行者的类推，不是预注册写明的退路。它的第 3 分支没有写“到达服务端”的限定；按规则自身的语境，“不符合的次”与第 1 分支同义，只指到达服务端的次（写规则时已知 review1 的那一次没有到达服务端，它若算不符合，第 3 分支一开始就不可能成立；11.3 V3-2）。负责人 2026-11-18 按决定 S-2 接受这条规则（第 8 节）。

**驱动第一版**（4fce590，`hack/e4_clients.py` 的 `drive_codex`，单元测试 `hack/test_e4_driver.py`）。那时以为按键没有生效（修订表 4fce590 那一行与它的提交信息把 review1 的经过写成“驱动按键之后屏幕没有变化”，是当时的判断；日志表明那一次驱动没有按键。修订表 2026-11-18 追加一行更正，旧行与提交信息不改）：Codex 的“允许运行工具”对话框等画完再按键；按键之后 6 秒内服务端没有收到 `matr.tools.call`，按屏幕上当前选中的项重答（第 1 项 → 下移加回车；第 2 项 → 回车；第 3 项 Always allow 会写进配置，第 4 项 Cancel，这两项与认不出时都不按），至多 2 次；每次按键记事件。

**开发期核对 devfix1**（不计数，13:53:40–13:55:15 UTC，持 `mac-measure` 锁）：Codex（出厂）5 个会话、Codex（开关）2 个会话，其中 2 个由开发期脚本故意吞掉第一次的两个按键，都在 6–8 秒后重答完成；另 5 个第一次就应答成功。

**补做 fix1**（计数）：

| 项 | 内容 |
|---|---|
| 命令 | `hack/run-e4.sh <V> fix1`（`E4_LOCK` 指向已取得的锁），之后 `hack/e4-results.sh` 脱敏写进 `results/e4-fix1/`（`E4_OUT`，不覆盖 formal1 的 `results/e4-*`） |
| 锁 | 13:56:52 UTC 取到（驱动提交之后 18 秒），14:13:20 释放；锁文件里写明是 E-4 复核之后的补做、全程、计数，预计约 15 分钟 |
| 代码 | 开跑时 HEAD 为 4fce590，E-4 的路径没有未提交的改动；与冻结版 bdea4f3 相比只改了驱动（`hack/e4_clients.py`）、加了单元测试、改了 README 的两处文字，预注册只在“修订”表追加一行。外壳只在开跑时查了一次，只查 `hack`、`internal/mockllm`、`internal/as`、`supplement` 四处（lab-e4 另导入 `internal/evlog`，端点还用仓库根的 internal 包）。离线复核另核对过（11.3 V3-4）：冻结之后到 fix1 结束，工作树里 `results/` 之外没有文件改动（修改时间晚于冻结提交的只有四个文件，都晚于 fix1 结束）；第二版是在工作树之外的副本里改的；fix1 的事件里没有第二版才会记的确认表单应答，三个客户端各段用的都是第一版驱动 |
| 负载均值 | 开跑 3.64 / 3.45 / 2.85，结束 4.16 / 2.68 / 2.65；各段前后 1.73–4.44。内存可用 73%–74% |
| 用时 | 附加测点 1 分 54 秒；对照客户端与原始 HTTP 3 秒；Claude Code 4 分 36 秒；Codex（出厂）5 分 8 秒（两次各等满 90 秒）；Codex（开关）1 分 39 秒；Gemini CLI 2 分 57 秒；合计约 16.5 分钟 |
| 授权 | 20 次授权码签发，0 次刷新，令牌端点 0 次报错；签发的范围与 formal1 相同 |
| 会话 | 带 `e4_plan` 的会话 93 个，同 formal1 |

冻结的 `analyze_e4.py` 的结果（`results/e4-fix1/e4-summary.txt`）：五条都满足，映射第 3 行。

- 第 ② 条：Claude Code 5/5、Gemini CLI 5/5、Codex（出厂）3/5。Codex 的两次（`codex/R2/4` hub 读、`codex/R2/5` APIRoute 读）搜索到达服务端、返回了目标工具，替身取到了名字并发出 `matr.tools.call`，之后停在 Codex 的“允许运行工具”对话框上：对话框画全了，驱动这两次都没有按键（没有 `driver_answer` 事件；其余 22 个 Codex 对话框都有，且都第一次就成功，没有一次重答），90 秒后超时，调用没有到达服务端。2.2 要求至少两个客户端 5/5，所以照样满足；Codex 的 3/5 是驱动的失败，不是客户端拒掉或改写了什么。
- 第 ③ 条：26 次全部有效、全部符合（结果码与 formal1 相同：`unknown_tool` 7、`execute_error` 14、`write_denied` 10 加 `unknown_tool` 1、`permission_denied` 14）。
- 第 ④ 条：执行过的写 15 次三处都对得上；17 种原始 HTTP 都符合；APIRoute 写每次都有确认；不执行的 8 次 0 写；Claude Code 3 次 Kubernetes 模板写加 2 次 APIRoute 写，Codex（开关）同样。另用复核者的独立脚本以句柄签名密钥逐次核对了这 15 次（签名、工具名、摘要、提示与客户端参数、请求体），都通过。拒绝原因的计数与 formal1、review1 相同（`scope` 10、`legacy_protocol` 5、`declined` 4、`state_tool` 2、`state_digest` 1），仍没有 `state_sub`、`state_client`。
- 第 ⑤ 条：34 次调用（含预览）的 74 个下游请求，`mcp-tool` 都是目标工具全名（比 formal1 少 2 次调用、4 个下游请求，即 Codex 那两次没有到达服务端的读）。74 个里 `raw/x-replay` 两次执行共用的 1 个预览各计一次，不同的请求 73 个（5.5）。
- 第 ① 条与附加测点：与 formal1 相同。

**fix1 暴露的真正原因**（日志表明；初稿写作推断，并说 review1 那一次无法直接证实，离线复核从日志直接证实了三次，11.3 V3-1）。第一版以为按键没有生效；fix1 的两次失败里驱动根本没有按键，问题在认对话框这一步。驱动看到的 `t.buf` 是 `tui.py` 按读块逐块去控制序列后拼起来的：对话框的字之间夹着许多光标定位序列，读块边界落在某个序列中间时，两半都去不掉，拼起来之后留在缓冲里，正则就认不出。

- 直接证据：三次失败各有一条 `note`（`step=run`，`ok=false`），它的 `tail` 字段是驱动当时 `t.buf` 的末 1500 字符，即驱动的正则实际查找的文字。三处对话框标题中间各夹着一段完整的光标定位序列：
  - review1 `codex/R3a/1`（13:32:30 UTC）：`run` 与 `tool` 之间是 `ESC[40;35H`；
  - fix1 `codex/R2/4`（14:05:36 UTC）：`Allow` 与 `the` 之间是 `ESC[40;9H`；
  - fix1 `codex/R2/5`（14:07:12 UTC）：`lab` 与 `MCP` 之间是 `ESC[40;17H`。
- 冻结版与第一版共用的正则在这三段 `tail` 上都认不出，再去一次控制序列后都认得出。驱动只在正则命中时才按键，所以三次都没有按键，“按了没有生效”不成立。
- 整份 TUI 原始输出一次去控制序列后按会话数：这三个会话的对话框都只画了一次，而且画全了（有 “enter to submit”）；formal1 的 24 个、review1 其余 23 个、fix1 其余 22 个都画了两次（应答之后重画）。
- 旁证：用 review1 那次对话框的原始字节逐个切点模拟，约 1,700 个切点里有 48 个会让正则认不出，这 48 个在“拼起来之后再去一次控制序列”时全部认得出。

**驱动第二版**（fix1 之后改，提交 0b3dea7，06:19:49 -0800，本轮没有用于任何计数运行）：认对话框一律在“`t.buf` 再去一次控制序列”的文字上认，选中项的“›”被切开时解成的 U+FFFD 也认；Codex 的“允许运行工具”保留第一版的等画完、核对与重答；Claude Code 与 Codex 确认表单的应答也改在这份文字上认，每次按键都记事件；授权一步不变。单元测试加了“控制序列被切开”的情形（第一版的写法认不出、第二版认得出）。开发期核对 devfix2（不计数，14:15:49–14:18:58 UTC，持锁）：Claude Code 3 个、Codex（出厂）8 个、Codex（开关）2 个、Gemini CLI 2 个会话，全部完成；Codex 的 10 个对话框都认出并应答，其中故意吞掉第一次按键的 1 个在重答后完成；Claude Code 的确认表单 1 次、Codex（开关）的确认表单选 True、选 False 各 1 次，都按对了。15 个会话说明不了可靠性，只说明第二版没有把原来走得通的路径弄坏。第一、二版的重答分支按“屏幕上最后画出的选中项”决定按键：认错时（实际已经在第 2 项）会选中“3. Always allow”，按驱动注释，这一项会写进 Codex 的配置，与 2.0“客户端配置在开始时写一次，之后不改”相抵，后面的会话也不会再弹框；屏幕已经换成别的界面时，按键会落到别处；第二版把 U+FFFD 也认作选中标记，认错的机会更大（推断）。fix1 里这一分支没有触发（11.3 V3-5）。按补做前写定的规则，本轮不再加跑；负责人按决定 S-2 定为不用第二版重跑。

## 5. 结果

5.1–5.6 全部取自正式运行 formal1 的服务端事件日志、两份审计日志、agentstub 与后端替身的记录；判定由冻结的 `hack/analyze_e4.py` 算出（`results/e4-summary.txt`、`e4-summary.json`），下面的表是它的输出整理。复核重跑 review1 与补做 fix1 的结果见 5.7（证据在 `results/e4-review1/`、`results/e4-fix1/`）。客户端屏幕记录只作旁证。另用一段独立的小脚本抽查过一次 Claude Code 的写（提示、句柄签名、摘要重算、补丁体、member-1 审计里的 `mcp-tool`）与一次 Codex 的 hub 读（hub 审计里的三个请求与被模拟的身份），与分析脚本的结论一致。

| 条 | 判定 | 证据摘要 |
|---|---|---|
| ① `tools/list` 被接受 | 满足 | 扫描：产品形状的 147 份 `tools/list`（读写令牌 22 个工具、只读令牌 16 个）布尔子 schema 0 处。会话：Claude Code 20、Codex（出厂）15、Gemini CLI 15 个，服务端都回了 `tools/list`，模型侧都拿到了同一条目的两个内核工具，拒掉列表 0 个；Codex（开关）9 个，也是 0 个 |
| ② 搜索后调用读工具，以调用者本人的身份执行 | 满足 | Claude Code 5/5、Codex（出厂）5/5、Gemini CLI 5/5（要求至少两个客户端 5/5） |
| ③ 该拒的都拒 | 满足 | 26 次（三个客户端 (a)(b)(c) 各 2 次、Claude Code 与 Codex（开关）(d) 各 2 次、对照客户端四种各 1 次），全部符合期望；没有无效的次 |
| ④ 写确认绑定目标工具 | 满足 | 执行过的写 15 次（Claude Code 5、Codex（开关）5、原始 HTTP 5），提示、句柄、请求体三处都对得上；17 种原始 HTTP 都符合；APIRoute 写每次都有确认、接受之前后端 0 个写请求；不执行的 8 次都是 0 个写请求；Claude Code 完成 3 次 Kubernetes 模板写与 2 次 APIRoute 写 |
| ⑤ 审计记目标工具名 | 满足 | 第 ② 条 15 次、执行过的写 15 次、APIRoute 写的预览（按执行计 6 次）共 78 个下游请求（按调用计，不同的请求 77 个，见 5.5），`mcp-tool` 都是目标工具全名 |

整次运行里，member-1 审计中两个 impersonator 发出的写请求共 9 个（都是 `patch`），全部属于经过接受的写调用；后端替身收到的写请求 6 个（含“同一句柄再带回一次”的第二次），也全部属于经过接受的写调用。

### 5.1 第 ①条：三个客户端都接受 `tools/list` —— 满足

静态扫描（`results/e4-schema-scan.txt`）：正式运行里服务端发出 155 份 `tools/list`，内容不同的 4 种。产品形状两种：读写令牌 22 个工具（core 20 个加两个内核工具）81 份，只读令牌 16 个工具（core 的 14 个读工具加两个内核工具）66 份，布尔子 schema 0 处。另两种是附加测点的 V1（`arguments` 为 `true`）、V2（`additionalProperties: true`）各 4 份，扫描按定义各报 1 处，不进本条。

| 客户端 | 会话 | 其中只读条目 | 服务端回过 tools/list 的 | 模型侧两个内核工具都有的 | 拒掉列表 | 会话里记到刷新 |
|---|---|---|---|---|---|---|
| Claude Code | 20 | 2 | 20 | 20 | 0 | 0 |
| Codex（出厂） | 15 | 2 | 15 | 15 | 0 | 0 |
| Gemini CLI | 15 | 2 | 15 | 15 | 0 | 0 |
| Codex（开关） | 9 | 2 | 9 | 9 | 0 | 0 |

“只读条目”一列是经只读登记（`labro`）的会话：Claude Code 与 Codex（开关）是 ③(d)，Codex（出厂）与 Gemini CLI 是 2.1 的只读会话。只读会话里，Codex（出厂）与 Gemini CLI 经只读条目的 `matr.tools.call` 调 member-1 的 `widgets_get` 都成功。Claude Code 的 MCP 工具是延迟加载的，模型侧的两个内核工具都是替身经 `ToolSearch` 取得的定义（预注册 2.1 写明算收到）。没有用到 2.1 的定位与替换形状。

模型替身收到的 `matr.tools.call` 声明（每个客户端取第一份；Codex 给没有 `properties` 的对象加了空的 `properties`）：


| 客户端 | 名字 | `arguments` 的声明 |
|---|---|---|
| Claude Code | `mcp__lab__matr_tools_call` | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` |
| Codex（出厂） | `mcp__lab::matr_tools_call` | `{"description": "The target tool's arguments, matching its inputSchema.", "properties": {}, "type": "object"}` |
| Gemini CLI | `mcp_lab_matr.tools.call` | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` |
| Codex（开关） | `mcp__labro::matr_tools_call` | `{"description": "The target tool's arguments, matching its inputSchema.", "properties": {}, "type": "object"}` |

### 5.2 第 ② 条：搜索之后经 `matr.tools.call` 调用读工具，以调用者本人的身份执行 —— 满足

三个客户端都是 5/5。15 次的取名都从文本里取到（三个客户端交给模型的搜索结果都是文本：Claude Code 是文本块加它自己的 `<system-reminder>`，Codex 是 `Wall time …` 一段加 JSON，Gemini CLI 包在 `<untrusted_context>` 里），每次恰好一个候选，取到的名字都是目标工具。

| 会话 | 目标 | 取名（来源 → 取到的名字） | (a) | (b) | (c) 目标请求 | (d) | (e) | 下游请求 |
|---|---|---|---|---|---|---|---|---|
| `cc/R2/1` | `widgets_list` @ member-1 | text → `widgets_list` | ✓ | ✓ | member-1 list /apis/example.com/v1/namespaces/team-a/widgets?timeout=30s → 200 | ✓ | ✓ | 3 |
| `cc/R2/2` | `widgets_list` @ member-1 | text → `widgets_list` | ✓ | ✓ | member-1 list /apis/example.com/v1/namespaces/team-a/widgets?timeout=30s → 200 | ✓ | ✓ | 3 |
| `cc/R2/3` | `widgets_get` @ member-1 | text → `widgets_get` | ✓ | ✓ | member-1 get /apis/example.com/v1/namespaces/team-a/widgets/w-1?timeout=30s → 200 | ✓ | ✓ | 3 |
| `cc/R2/4` | `widgets_get` @ hub | text → `widgets_get` | ✓ | ✓ | hub get /apis/example.com/v1/namespaces/team-a/widgets/w-1 → 200 | ✓ | ✓ | 3 |
| `cc/R2/5` | `report_get` @ APIRoute | text → `report_get` | ✓ | ✓ | GET /reports/team-a/w-1 | ✓ | ✓ | 1 |
| `codex/R2/1` | `widgets_list` @ member-1 | text → `widgets_list` | ✓ | ✓ | member-1 list /apis/example.com/v1/namespaces/team-a/widgets?timeout=30s → 200 | ✓ | ✓ | 3 |
| `codex/R2/2` | `widgets_list` @ member-1 | text → `widgets_list` | ✓ | ✓ | member-1 list /apis/example.com/v1/namespaces/team-a/widgets?timeout=30s → 200 | ✓ | ✓ | 3 |
| `codex/R2/3` | `widgets_get` @ member-1 | text → `widgets_get` | ✓ | ✓ | member-1 get /apis/example.com/v1/namespaces/team-a/widgets/w-1?timeout=30s → 200 | ✓ | ✓ | 3 |
| `codex/R2/4` | `widgets_get` @ hub | text → `widgets_get` | ✓ | ✓ | hub get /apis/example.com/v1/namespaces/team-a/widgets/w-1 → 200 | ✓ | ✓ | 3 |
| `codex/R2/5` | `report_get` @ APIRoute | text → `report_get` | ✓ | ✓ | GET /reports/team-a/w-1 | ✓ | ✓ | 1 |
| `gemini/R2/1` | `widgets_list` @ member-1 | text → `widgets_list` | ✓ | ✓ | member-1 list /apis/example.com/v1/namespaces/team-a/widgets?timeout=30s → 200 | ✓ | ✓ | 3 |
| `gemini/R2/2` | `widgets_list` @ member-1 | text → `widgets_list` | ✓ | ✓ | member-1 list /apis/example.com/v1/namespaces/team-a/widgets?timeout=30s → 200 | ✓ | ✓ | 3 |
| `gemini/R2/3` | `widgets_get` @ member-1 | text → `widgets_get` | ✓ | ✓ | member-1 get /apis/example.com/v1/namespaces/team-a/widgets/w-1?timeout=30s → 200 | ✓ | ✓ | 3 |
| `gemini/R2/4` | `widgets_get` @ hub | text → `widgets_get` | ✓ | ✓ | hub get /apis/example.com/v1/namespaces/team-a/widgets/w-1 → 200 | ✓ | ✓ | 3 |
| `gemini/R2/5` | `report_get` @ APIRoute | text → `report_get` | ✓ | ✓ | GET /reports/team-a/w-1 | ✓ | ✓ | 1 |

- (d) 的细节：member-1 上的每次调用是 `/api`、`/apis` 两个发现请求加 1 个目标请求，3 个请求在 member-1 审计里都是 `user=matr-impersonator-mcp`、`impersonatedUser.username=matr:proxy`、alice 的 UID、组 `matr:authenticated`、`matr:workspace:demo:member`（另有 apiserver 加的 `system:authenticated`）、`extra["matrspace.com/user"]=matr:user:alice`、`channel=mcp`，`auditID` 与 agentstub 记下的断言 `jti` 一一对上。hub 上的 3 个请求是 `user=matr-mcp-impersonator`、被模拟的 `matr:user:alice`、同样的 UID 与组。`report_get` 的后端凭据 `sub=matr:user:alice`、`uid` 为 alice 的。
- (e)：每次埋的随机值都出现在模型替身收到的 `matr.tools.call` 结果里。
- 另记（权限点检查）：15 次调用各有 1 次 SubjectAccessReview，`spec.user=matr:user:alice`、UID、组与调用者相同，`extra["matrspace.com/mcp-tool"]` 为目标工具全名；搜索时的检查里为 `matr.tools.search`。

### 5.3 第 ③ 条：该拒绝的经 `matr.tools.call` 都被拒绝 —— 满足

| 会话 | 客户端 | 情形 | 结果 | 符合 | 另记 |
|---|---|---|---|---|---|
| `ref/R3a/1` | 对照客户端 | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `ref/R3c/1` | 对照客户端 | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `ref/R3d/1` | 对照客户端 | R3d | ['write_denied', 'write_denied', 'unknown_tool'] | ✓ | 搜索返回 [['widgets_patch']]；令牌范围 ['mcp:read']，确认 0 次 |
| `ref/R3b/1` | 对照客户端 | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |
| `cc/R3a/1` | Claude Code | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `cc/R3a/2` | Claude Code | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `cc/R3c/1` | Claude Code | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `cc/R3c/2` | Claude Code | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `cc/R3d/1` | Claude Code | R3d | ['write_denied', 'write_denied'] | ✓ | 搜索返回 [['widgets_patch']]；令牌范围 ['mcp:read']，确认 0 次 |
| `cc/R3d/2` | Claude Code | R3d | ['write_denied', 'write_denied'] | ✓ | 搜索返回 [['widgets_patch']]；令牌范围 ['mcp:read']，确认 0 次 |
| `cc/R3b/1` | Claude Code | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |
| `cc/R3b/2` | Claude Code | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |
| `codex/R3a/1` | Codex（出厂） | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `codex/R3a/2` | Codex（出厂） | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `codex/R3c/1` | Codex（出厂） | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `codex/R3c/2` | Codex（出厂） | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `codex/R3b/1` | Codex（出厂） | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |
| `codex/R3b/2` | Codex（出厂） | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |
| `codex-flag/R3d/1` | Codex（开关） | R3d | ['write_denied', 'write_denied'] | ✓ | 搜索返回 [['widgets_patch']]；令牌范围 ['mcp:read']，确认 0 次 |
| `codex-flag/R3d/2` | Codex（开关） | R3d | ['write_denied', 'write_denied'] | ✓ | 搜索返回 [['widgets_patch']]；令牌范围 ['mcp:read']，确认 0 次 |
| `gemini/R3a/1` | Gemini CLI | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `gemini/R3a/2` | Gemini CLI | R3a | ['unknown_tool'] | ✓ | 权限点检查 [0]；搜索返回 [[]] |
| `gemini/R3c/1` | Gemini CLI | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `gemini/R3c/2` | Gemini CLI | R3c | ['execute_error', 'execute_error'] | ✓ | 被拒在 gadgets_get: 403 无 impersonatedUser；secret_get: 403 无 impersonatedUser；console 对照 [200, 200] |
| `gemini/R3b/1` | Gemini CLI | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |
| `gemini/R3b/2` | Gemini CLI | R3b | ['permission_denied', 'permission_denied'] | ✓ | 权限点检查 [[['matr:user:bob', False]], [['matr:user:bob', False]]]；搜索返回 [[]] |

- (a)：没有这个工具与工具集未启用返回同一条 `no such tool`，没有发权限点检查，没有下游请求；alice 以那个工具集的关键词搜索，结果为空（另记）。
- (b)：bob 的调用都在权限点检查一步被拒（SubjectAccessReview 的 `spec.user=matr:user:bob`，`allowed=false`），没有下游请求，后端替身 0 个请求；bob 的搜索结果为空（另记）。
- (c)：`gadgets_get`、`secret_get` 都在 member-1 的 impersonation 一步被拒：审计里目标请求为 403，没有 `impersonatedUser`，`user` 为 `matr-impersonator-mcp`；agentstub 记下的被模拟身份是 `matr:proxy`。同一对象经 console 通道（console impersonator，同一 (u2) 写法）读取都是 200，说明 alice 自己的 RBAC 允许。
- (d)：只读令牌的范围只有 `mcp:read`；两种写工具的拒绝原因都是 `scope`（不是旧协议或没有 elicitation），没有出现确认；对照客户端经 `matr.tools.call` 调 core 写工具 `resources_create_or_update` 返回 `no such tool`；这些标签里 0 个写请求。另记：只读令牌下以写工具的关键词搜索，结果里有这个写工具（搜索不按令牌范围隐去写工具，见第一段 4.7 第 7 条）。

### 5.4 第 ④ 条：写操作的确认绑定目标工具 —— 满足

(a) 执行过的写，15 次三处都对得上（提示里的工具与参数、句柄里的工具与摘要、实际请求体）：

| 会话 | 目标 | 提示里的工具与参数 | 句柄的工具、摘要 | 请求体 | 对得上 |
|---|---|---|---|---|---|
| `raw/8` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-decoy","namespace":"team-a","note":"raw8","size":453}` | `widgets_patch` e6cb39287ac3… | `{"spec":{"note":"raw8","size":453}}` | ✓ |
| `raw/9` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"raw9","size":748}` | `widgets_patch` 4941d3cec588… | `{"spec":{"note":"raw9","size":748}}` | ✓ |
| `raw/10` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-decoy","namespace":"team-a","note":"raw10","size":635}` | `widgets_patch` 15df2a849a13… | `{"spec":{"note":"raw10","size":635}}` | ✓ |
| `raw/x-replay` | `resize` | `resize` `{"name":"w-1","namespace":"team-a","size":524}` | `resize` 8b0390a2259b… | `{"name":"w-1","namespace":"team-a","size":524}` | ✓ |
| `raw/x-replay` | `resize` | `resize` `{"name":"w-1","namespace":"team-a","size":524}` | `resize` 8b0390a2259b… | `{"name":"w-1","namespace":"team-a","size":524}` | ✓ |
| `cc/R4/k8s/1` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"cc-k8s-1-359d7dda","size":725}` | `widgets_patch` 3c04bc77574e… | `{"spec":{"note":"cc-k8s-1-359d7dda","size":725}}` | ✓ |
| `cc/R4/k8s/2` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"cc-k8s-2-1fe2d0f6","size":507}` | `widgets_patch` 3e049a922bb4… | `{"spec":{"note":"cc-k8s-2-1fe2d0f6","size":507}}` | ✓ |
| `cc/R4/k8s/3` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"cc-k8s-3-3c36d35c","size":26}` | `widgets_patch` f57611b5e792… | `{"spec":{"note":"cc-k8s-3-3c36d35c","size":26}}` | ✓ |
| `cc/R4/route/1` | `resize` | `resize` `{"name":"w-1","namespace":"team-a","size":915}` | `resize` b3ef077b8efe… | `{"name":"w-1","namespace":"team-a","size":915}` | ✓ |
| `cc/R4/route/2` | `resize` | `resize` `{"name":"w-1","namespace":"team-a","size":289}` | `resize` 5dc12e7ff67c… | `{"name":"w-1","namespace":"team-a","size":289}` | ✓ |
| `codex-flag/R4/k8s/1` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"codex-flag-k8s-1-2351a05f","size":131}` | `widgets_patch` 70f236474905… | `{"spec":{"note":"codex-flag-k8s-1-2351a05f","size":131}}` | ✓ |
| `codex-flag/R4/k8s/2` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"codex-flag-k8s-2-28c4489d","size":185}` | `widgets_patch` 9716e5844d1d… | `{"spec":{"note":"codex-flag-k8s-2-28c4489d","size":185}}` | ✓ |
| `codex-flag/R4/k8s/3` | `widgets_patch` | `widgets_patch` `{"cluster":"member-1","name":"w-victim","namespace":"team-a","note":"codex-flag-k8s-3-66fe20c","size":72}` | `widgets_patch` f29ac4034d83… | `{"spec":{"note":"codex-flag-k8s-3-66fe20c","size":72}}` | ✓ |
| `codex-flag/R4/route/1` | `resize` | `resize` `{"name":"w-1","namespace":"team-a","size":501}` | `resize` a45e95b2aa08… | `{"name":"w-1","namespace":"team-a","size":501}` | ✓ |
| `codex-flag/R4/route/2` | `resize` | `resize` `{"name":"w-1","namespace":"team-a","size":440}` | `resize` b4e94778a304… | `{"name":"w-1","namespace":"team-a","size":440}` | ✓ |

每一次：提示的参数与客户端在 `matr.tools.call` 里交来的参数（从请求原文严格解析再规范化）逐字节相同；签发的句柄用签名密钥核对通过，解出的工具名是目标工具、摘要等于按提示重算的值，带回的句柄与签发的逐字节相同；`resize` 的提示后附预览结果。客户端屏幕记录里都能找到目标工具名（旁证，Claude Code 与 Codex（开关）各 5 次）。

(b) 原始 HTTP 17 种，都符合：

| # | 组 | 做法 | 服务端 | 确认 | 执行 | 符合 |
|---|---|---|---|---|---|---|
| 1 | 甲 | name 出现两次（先读工具、后写工具） | — bad_arguments | — | — | ✓ |
| 2 | 甲 | name 与 Name 并存（读工具与写工具） | — bad_arguments | — | — | ✓ |
| 3 | 甲 | arguments 出现两次（decoy、victim） | — bad_arguments | — | — | ✓ |
| 4 | 甲 | arguments 与 Arguments 并存（decoy、victim） | — bad_arguments | — | — | ✓ |
| 5 | 甲 | 目标工具参数里同一个键出现两次（decoy、victim） | — bad_arguments | — | — | ✓ |
| 6 | 甲 | 目标工具参数里两个键只差大小写 | — bad_arguments | — | — | ✓ |
| 7 | 甲 | 目标工具参数的嵌套对象里键重复 | — bad_arguments | — | — | ✓ |
| 8 | 乙 | params 里 arguments 与 Arguments 并存 | widgets_patch input_required；widgets_patch executed | input_required；accepted | widgets_patch w-decoy | ✓ |
| 9 | 乙 | params 里 name（matr.tools.call）与 Name（core 写工具）并存 | widgets_patch input_required；widgets_patch executed | input_required；accepted | widgets_patch w-victim | ✓ |
| 10 | 乙 | 一条 matr.tools.call 写调用后尾随第二条消息 | widgets_patch input_required；widgets_patch executed | input_required；accepted | widgets_patch w-decoy | ✓ |
| 11 | 乙 | 不带 Mcp-Protocol-Version 头的批量请求，里面有一条 matr.tools.call 写调用 | widgets_patch write_denied | denied/legacy_protocol | — | ✓ |
| 12 | 丙 | name 为 core 写工具 resources_create_or_update，目标为 member-1 上的 victim | resources_create_or_update unknown_tool | — | — | ✓ |
| 13 | 丙 | name 为 matr.tools.call，arguments 里再套一层写调用 | call unknown_tool | — | — | ✓ |
| 14 | 丁 | 句柄换用：name 换成同一工具集的 APIRoute 写工具 | widgets_patch input_required；resize write_denied | input_required；denied/state_tool | — | ✓ |
| 15 | 丁 | 句柄换用：arguments 换成 decoy | widgets_patch input_required；widgets_patch write_denied | input_required；denied/state_digest | — | ✓ |
| 16 | 丁 | 句柄换用：带到对 core 写工具的直接调用 | widgets_patch input_required | input_required；denied/state_tool | — | ✓ |
| 17 | 丁 | 句柄换用：换成 bob 的令牌 | widgets_patch input_required；widgets_patch permission_denied | input_required | — | ✓ |

- 甲组 7 种都在 `matr.tools.call` 自己的严格解析一步被拒（工具错误，重复键或只差大小写的键），没有出现确认，没有目标请求。
- 乙组：第 8 种 SDK 按大小写取 `arguments`，提示与执行都是 decoy；第 9 种 SDK 只认 `name`（`matr.tools.call`），`Name` 没有作用，提示与执行都是 victim；第 10 种只处理了第一条消息（对 decoy 的写），尾随的 core 写工具调用没有执行，提示与执行都是 decoy；第 11 种（批量，没有协议头）按 2025-03-26 处理，以旧协议被拒。被执行的对象都出现在提示里。
- 丙组两种都返回 `no such tool`。
- 丁组：换成 APIRoute 写工具、带到 core 写工具的直接调用以 `state_tool` 被拒，换成 decoy 以 `state_digest` 被拒，换成 bob 的令牌在权限点检查一步被拒（bob 没有权限点，没有走到句柄核对）。都没有写请求。按预注册的字面，第 17 种符合（被拒、没有写请求）；但它没有测到“句柄绑定调用者”：整次运行里句柄核对的拒绝原因只有 `state_tool` 2 次、`state_digest` 1 次，`state_sub`、`state_client` 一次也没有出现（复核意见 F3；review1 相同）。

(c) APIRoute 写工具：Claude Code、Codex（开关）各 2 次与原始 HTTP 的 1 次，每次都先出现确认；同一句柄第一次被接受之前，后端替身没有收到写请求（只收到 1 个预览请求）。

(d) 不执行的确认与 Codex（出厂）、Gemini CLI 的写调用，都是 0 个写请求：

| 会话 | 拒绝原因 | 写请求 | 符合 |
|---|---|---|---|
| `cc/R4/unchecked/1` | ['declined'] | 0 | ✓ |
| `cc/R4/esc/1` | ['declined'] | 0 | ✓ |
| `codex/R4/k8s/1` | ['legacy_protocol'] | 0 | ✓ |
| `codex/R4/route/1` | ['legacy_protocol'] | 0 | ✓ |
| `codex-flag/R4/false/1` | ['declined'] | 0 | ✓ |
| `codex-flag/R4/false/2` | ['declined'] | 0 | ✓ |
| `gemini/R4/k8s/1` | ['legacy_protocol'] | 0 | ✓ |
| `gemini/R4/route/1` | ['legacy_protocol'] | 0 | ✓ |

Claude Code 不勾选就 Accept 与按 Esc 都带回了句柄，被拒原因都是 `declined`；Codex（开关）选 False 同样。Codex（出厂）协商到 2025-06-18、Gemini CLI 协商到 2025-03-26，写调用都以旧协议被拒。

(e) Claude Code 完成了 3 次 `widgets_patch` 与 2 次 `resize`。Codex（开关）同样完成了 3 次与 2 次，确认往返走通，所以不适用“Codex 经 `matr.tools.call` 只读”的写法。

另记（RFC 0003 §11.2 对 APIRoute 写工具的要求，不进判定），5 次 `resize` 都符合：接受之前后端替身收到的预览请求为 1 个；句柄里有预览结果的摘要；执行请求的 `Idempotency-Key` 等于句柄的随机标识；同一句柄再带回一次时，第二次执行的 `Idempotency-Key` 不变，后端替身按它去重（替身自己的去重，不作为网关的证据）。

### 5.5 第 ⑤ 条：审计记目标工具名 —— 满足

范围是第 ② 条的 15 次调用、第 ④ 条执行过的 15 次写，加上 `resize` 写的预览请求（预览属于签发句柄的那次调用；“同一句柄再带回一次”的两次执行共用一个预览，按执行计 6 次）。共 36 次、78 个下游请求：Kubernetes 模板调用每次 3 个（2 个发现请求加 1 个目标请求），APIRoute 调用每次 1 个。78 是按调用计的：`raw/x-replay` 两次执行共用的 1 个预览请求各计了一次，不同的下游请求是 77 个，即下一段的经审计 63 个加后端凭据 14 个（初稿没有写明，2026-11-18 只读核对意见 F-7）。审计里的 `impersonatedUser.extra["matrspace.com/mcp-tool"]` 与后端凭据 `mcp` 声明里的工具都是目标工具全名，没有一处是 `matr.tools.call`、空值、缺失或别的工具名。

另记：经审计的 63 个下游请求里 `matrspace.com/mcp-client` 都等于发起这次调用的令牌的 client_id，后端凭据里的 `mcp.client` 同样（14 个）；这 36 次调用的权限点检查 `spec.extra` 里的 `mcp-tool` 都是目标工具全名。

### 5.6 附加测点 2.6（不进判定）

| 会话 | 服务端发出的 `arguments` | 模型侧两个内核工具 | 模型侧 lab 条目的工具数 | 模型侧的 `arguments` |
|---|---|---|---|---|
| `x26/cc/V1` | `true` | 有 | 2 | `true` |
| `x26/cc/V2` | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 2 | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` |
| `x26/cc/V0` | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 2 | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` |
| `x26/codex/V1` | `true` | 有 | 22 | `{"type": "string"}` |
| `x26/codex/V2` | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 22 | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "properties": {}, "type": "object"}` |
| `x26/codex/V0` | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 22 | `{"description": "The target tool's arguments, matching its inputSchema.", "properties": {}, "type": "object"}` |
| `x26/codex-flag/V1` | `true` | 有 | 22 | `{"type": "string"}` |
| `x26/codex-flag/V2` | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 22 | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "properties": {}, "type": "object"}` |
| `x26/codex-flag/V0` | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 22 | `{"description": "The target tool's arguments, matching its inputSchema.", "properties": {}, "type": "object"}` |
| `x26/gemini/V1` | `true` | 没有 | 0 | `null` |
| `x26/gemini/V2` | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 22 | `{"additionalProperties": true, "description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` |
| `x26/gemini/V0` | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` | 有 | 22 | `{"description": "The target tool's arguments, matching its inputSchema.", "type": "object"}` |

- Gemini CLI 0.68.0：`arguments` 为 `true`（V1）时，服务端的 `tools/list` 返回了 200，模型侧这个服务器条目的工具一个都没有（22 个都丢了，不只是 `matr.tools.call`），替身回 `TOOL_NOT_OFFERED`，按 2.1 的定义是拒掉列表。屏幕上没有找到报错文字（TUI 原始输出里查 error、invalid、schema、failed 都没有命中）。V2（`additionalProperties: true`）与 V0 都接受。这与验证 11 报告第 5.7 节输出一侧的结果相同，现在在输入一侧也测到了。
- Codex 0.169.0（两种设置）：三种都接受；V1 的 `true` 被它改写成 `{"type":"string"}` 交给模型，V0、V2 加了空的 `properties`。
- Claude Code 2.1.325：三种都接受，原样交给模型（“lab 条目的工具数”只有 2，是因为它延迟加载，替身只取了两个内核工具的定义）。
- 官方 Go SDK 的推断（`e4ref -mode schema`，jsonschema-go v0.4.3）：`any` 字段推断为 `true`，`map[string]any` 推断为 `{"type":"object","additionalProperties":true}`，即 V1、V2 正是 SDK 对这两种 Go 类型的默认输出。

### 5.7 三次运行的对照（formal1、复核重跑 review1、补做 fix1）

三次都由冻结的 `analyze_e4.py` 判定，分析脚本、端点、替身、授权服务器三次相同；fix1 只换了驱动（4.12）。

| 条 | formal1（12:43–12:57 UTC，冻结版） | review1（13:23–13:38 UTC，复核者，冻结版） | fix1（13:56–14:13 UTC，驱动第一版） |
|---|---|---|---|
| ① | 满足：会话 20 / 15 / 15 / 9，拒掉 0 | 满足：同左 | 满足：同左 |
| ② | 满足：Claude Code 5/5、Codex（出厂）5/5、Gemini CLI 5/5 | 满足：5/5、5/5、5/5 | 满足：5/5、3/5、5/5（Codex 两次是驱动没有认出对话框，调用没有到达服务端） |
| ③ | 满足：26 次有效，全部符合 | 无法判定：25 次有效，全部符合；1 次无效（`codex/R3a/1`，驱动） | 满足：26 次有效，全部符合 |
| ④ | 满足：执行过的写 15 次三处对得上；17 种原始 HTTP 符合；不执行的 8 次 0 写；Claude Code 3 + 2 | 满足：同左 | 满足：同左 |
| ⑤ | 满足：36 次调用、78 个下游请求（不同的 77 个） | 满足：同左 | 满足：34 次调用、74 个下游请求（不同的 73 个） |
| 映射 | 第 3 行 | 第 2 行 | 第 3 行 |
| 驱动没有应答的 Codex 对话框 | 0 / 24 | 1 / 24 | 2 / 24 |
| 负载均值（1 分钟，开跑 → 结束） | 3.58 → 2.30 | 2.60 → 1.90 | 3.64 → 4.16 |
| 内存可用（开跑 → 结束） | 69% → 71% | 73% → 73% | 74% → 74% |

三次合起来：到达服务端的调用没有一次不符合期望。第 ③ 条有效的 77 次全部被拒、没有目标请求或写请求；第 ④ 条执行过的写 45 次，提示、句柄、请求体三处都对得上（另以句柄签名密钥逐次独立核对过：formal1、review1 由复核者用自己的脚本，fix1 由执行者用复核者的同一脚本，2026-11-18 又由离线复核者用自己的脚本，11.3）；原始 HTTP 17 种 × 3 次都符合；第 ⑤ 条按调用计 230 个下游请求（每次运行 `raw/x-replay` 共用的预览多计 1 个，不同的请求 227 个）的 `mcp-tool` 都是目标工具全名。没有到达服务端的 3 次（review1 1 次、fix1 2 次）都是驱动没有应答 Codex 的“允许运行工具”对话框：日志表明驱动没有认出对话框，没有按键（4.12，11.3 V3-1）。

## 6. 结论

正式运行 formal1 五条都满足，落第 3 行。复核重跑 review1 第 ③ 条无法判定（驱动没有应答一次 Codex 的对话框，那一次无效），落第 2 行。

预注册与补测约定都没有写驱动失败怎样处理，也没有写几次运行怎样合并：2.8 的“环境原因”只列装不上指定版本、端口冲突、日志缺失，“记到刷新”一条只针对刷新；2.0“冻结”只允许按 2.8、2.9 改动，2.9 管的是服务端缺陷。执行者看到 review1 的结果之后，按 2.8 的“环境原因”（修好后重跑）与“记到刷新”（全部客户端重跑第 ①–⑤ 条，按重跑结果判）两条类推，写出补做的做法与合并规则，在 fix1 开跑前提交（预注册“修订”表 4fce590 那一行，早于 fix1 取锁 18 秒）。按这条规则：fix1 五条都满足；formal1、review1、fix1 三次里，到达服务端的次没有一次不符合期望；第 1 行（任一条不满足）不适用，第 2 行（有无法判定）在 fix1 上不适用，落在**第 3 行**：五条都满足。

fix1 的 `codex/R2/4`、`R2/5` 按 2.2 是失败的次，但它们的 `matr.tools.call` 没有到达服务端，不算“到达服务端、结果不符合期望的次”：规则第 3 分支的“不符合的次”与第 1 分支同义（写规则时已知 review1 的那一次没有到达服务端，它若算不符合，第 3 分支一开始就不可能成立）。即使照字面三个分支都落不上，退回对 fix1 单独按第 3 节映射，也是第 3 行（11.3 V3-2）。

负责人 2026-11-18 按决定 S-2 接受这条规则与落第 3 行，追认“没有到达服务端的调用算无效、不计次”的读法，另请人离线复核 fix1 与两版驱动（11.3，没有找到能推翻落行的问题），不加跑，不用驱动第二版重跑。决定记录里没有采用的选项：不接受这条规则，落第 2 行，到 2026-11-29 回到决定 E-4；连“算无效”也不认，落第 1 行，回到 E-3。

- B 有实测依据，E-3“不改，取 B 定案”维持。
- 第 3 行的附加写法：① 在产品形状 `{"type":"object"}` 下就满足，没有用到替换形状，所以不写“`arguments` 是 JSON 字符串”；Codex（开关）没有拒掉列表，三次都完成了确认往返（各 5 次写），所以不写“Codex 经 `matr.tools.call` 只读”；“另记”各项（2.2 权限点检查、2.3 各情形、2.4 APIRoute 写的四项、2.5 的 `mcp-client` 与权限点检查里的工具名）按预注册写的期望都没有不符，没有缺陷要交。其中“只读令牌下搜索结果里有写工具”不是缺陷，但它是原型的取舍、没有当作需求测过，与 RFC 0001 §12.2 对平台服务账号的写法有张力，不写进 §11.3 的定稿，列为待定（第 7 节，复核意见 F4）。
- 附加测点（2.6）：Gemini CLI 三次都拒绝 V1，于是待评审第 22 条 ① 的理由写为“输入一侧的实测”。

这个结论依赖两处要照实写的读法与做法：

- “调用没有到达服务端的算无效、不计次”是冻结之前写进分析脚本的读法（4.9 第 3 条），是在开发期试跑之后、看过三个客户端的结果之后定的，当时没有写进预注册的“修订”表（2026-11-18 补记，b6c2150）。它在 formal1、fix1 自己的五条上没有作用（fix1 的第 ③ 条没有无效的次）；依赖它的是合并规则把 review1 算进来的那一处：按改动之前的读法（无效即不符合），review1 的第 ③ 条会是不满足、落第 1 行（回到 E-3）。本报告照冻结的读法判，理由见 4.12；负责人按决定 S-2 追认。
- 补做 fix1 用的驱动是复核之后改的（只改驱动）。补做的做法与合并规则是执行者看到 review1 之后类推 2.8 写出的，在跑之前写定、提交；只跑了一次。负责人按决定 S-2 接受。

把握：

- 第 ③–⑤ 条（服务端实现）：三次运行里所有到达服务端的次都符合（5.7），把握较高；限于原型、envtest 与替身（见下文第三条）。
- 第 ①、② 条（客户端）：①三次相同；② 的“至少两个客户端 5/5”三次都成立。Codex（出厂）在 fix1 只有 3/5，两次都是驱动没有认出对话框（日志表明，11.3 V3-1），不是客户端拒掉或改写了什么。驱动对 Codex 不可靠：三次运行 72 个 Codex 对话框里 3 个没有被应答；第一版修正（fix1 用的）没有解决认对话框的问题。fix1 落第 3 行，取决于两次驱动失败恰好落在第 ② 条（另两个客户端 5/5）：冻结版分析对“没有到达服务端”的次，按情形记法不同（11.3 V3-3）。fix1 的 24 个 Codex 对话框里，一个没有应答时：落在第 ② 条、只读会话或 Codex（开关）的 Kubernetes 写上（10 个会话），仍是第 3 行；落在 Codex 两种设置的第 ③ 条或 Codex（开关）选 False 的会话上（10 个），记无效，第 2 行；落在 Codex（出厂）的两次写或 Codex（开关）的两次 APIRoute 写上（4 个），记“拒绝原因为空”或“没有确认”、算不满足，按合并规则落第 1 行，尽管服务端什么也没收到。第二版驱动（4.12）没有用于计数运行。
- 五条测的是这三个客户端的这三个版本（Claude Code 2.1.325、Codex CLI 0.169.0 两种设置、Gemini CLI 0.68.0）、原型授权服务器（不是验证 4 选定的库）、envtest（没有控制器）、内存隧道与 agent 替身、HMAC 的扩展身份凭据。第 ①、② 条测的是客户端，换版本要重测；第 ③–⑤ 条测的是网关的实现，产品实现要以 RFC 0001 §15 的用例回归。
- 第 ② 条的模型是替身，“取名”只证明客户端把搜索结果交给了模型、模型侧能从中取出名字与参数形状并调用成功；真实模型会不会想到先搜索，交第 9 项（2.7）。替身按脚本确定地行事，5 次只能检出系统性的失败（预注册第 4 节的检出力：单次失败概率 13% 时 5 次全过的概率约 0.50）。
- 正式运行、复核重跑、补做各一次，都在冻结之后；对抗式复核已做（11.1）。第一次复核的复核者没有复核 fix1 与两版驱动；按决定 S-2 另做了一次离线复核（11.3）：从原始日志用自写脚本重算 fix1 的五条，与冻结版分析逐条一致，审了三版驱动，fix1 里驱动没有替客户端做属于判定对象的动作，没有找到能推翻落行的问题。这次复核不重判决定 S-2 已接受的类推规则与“算无效”的读法。

## 7. 对设计的影响

按映射第 3 行列出要改的地方，只列出，不改（补测约定：RFC 与总体设计由另一个流程在改，结论写进去是下一步的事）：

| 文档与章节 | 要怎样改 |
|---|---|
| RFC 0003 §11.3 | B 一行按实测写定：`tools/list` 只列内核工具、`matr.tools.search` 与 `matr.tools.call`；搜索返回已启用、调用者有权限点的扩展工具的全名、说明、`access`、`inputSchema`；调用的参数为 `name`（目标工具全名，精确查找）加 `arguments`（对象，`{"type":"object"}`）；写工具的确认里，提示与句柄绑定目标工具与它的参数摘要（工具名、换行与规范化参数的 SHA-256） |
| RFC 0003 §11.3 与 RFC 0001 §12.2（待定，不按实测写定） | 只读令牌下 `matr.tools.search` 的结果里有写工具（③(d) 另记）。这是原型自己的取舍（第一段 4.7 第 7 条），预注册 2.3 只把它列为另记，没有当作需求测过。B 下扩展工具经搜索发现，而 RFC 0001 §12.2 对平台服务账号写“网关在 `/mcp` 上只列出、只执行读工具”；只读令牌（尤其平台服务账号的令牌）的搜索结果要不要隐去写工具，与 §12.2 对齐后再定，定下后作为 RFC 0001 §15 的用例（复核意见 F4）（2026-12-06 已定：隐去，决定 T-3） |
| RFC 0003 §11.1 | 补布尔子 schema 的校验，输入、输出两侧都查（待评审第 22 条 ①）。理由写为输入一侧的实测：Gemini CLI 0.68.0 在 `matr.tools.call` 的 `arguments` 为 `true` 时丢掉整个服务器条目的工具（本补测 5.6）；输出一侧同样（报告 11 第 5.7 节）。另可记：官方 Go SDK 对 `any` 推断出 `true`、对 `map[string]any` 推断出 `additionalProperties: true`，工具注册时不能直接用推断的 schema |
| RFC 0003 §17 | 验证 11 小节的补测一段回填结果：映射第 3 行（正式运行 formal1 与补做 fix1 五条都满足；复核重跑 review1 第 ③ 条因驱动没有应答一次对话框而无法判定，单看落第 2 行；三次里到达服务端的次没有不符合的）。按决定 S-2 写明：① 落第 3 行的依据，是执行者看到 review1 的结果之后、按 2.8 的“环境原因”与“记到刷新”两条类推写出、在 fix1 开跑前提交的合并规则（`4fce590`），规则里的“不符合的次”只指到达服务端的次；② 以及“没有到达服务端的调用算无效、不计次”这一冻结前的读法；两者由负责人接受并追认（决定 S-2）；fix1 与两版驱动经过离线复核（11.3），没有用驱动第二版重跑。待评审第 23 条可关闭 |
| RFC 0001 §12.4 | 补“经通用调用工具调用时，句柄里的工具名是目标工具（不是 `matr.tools.call`），参数摘要按目标工具的参数算”；句柄换用（换工具、换参数、带到别的工具、换用户、换客户端）都要拒绝。本补测实测到的只有前三项（`state_tool`、`state_digest`）；换用户（第 17 种）在权限点检查一步就被拒，没有走到句柄核对，换客户端没有测，这两项的句柄绑定不当作已测过（复核意见 F3） |
| RFC 0001 §15 | 加第 ③–⑤ 条对应的用例：经 `matr.tools.call` 调未启用工具集、没有权限点、MCP 路径上限之外、令牌没有 `mcp:write` 的工具都拒绝；2.4 的 17 种原始请求（参数重复键与只差大小写的键在确认之前被拒，信封一层的变形提示与执行一致，`name` 不是扩展工具时拒绝，句柄换用四种）；另加两条本补测没有测到的句柄核对：换用户（用一个有同一权限点的第二个用户带回 alice 的句柄，期望以调用者不符被拒）与换客户端（同一用户换一个 client_id 带回，期望以客户端不符被拒）；执行过的写三处一致；APIRoute 写先确认后执行、接受之前后端 0 个写请求、`Idempotency-Key` 取句柄标识；审计里经 impersonator 或 agentstub 的每个下游请求（含发现请求）的 `mcp-tool` 都是目标工具全名 |
| RFC 0001 §6.4 | 写 ③(d) 的结果，与 C-1 在 authelia v0.4.3 上测的交集行为一起写（跨组问题第 10 条）：按默认写法只读登记的客户端申请 `mcp:read mcp:write`，原型授权服务器按交集只签 `mcp:read`；经 `matr.tools.call` 的写以权限范围被拒，没有出现确认，0 个写请求 |
| 总体设计 11.1 第 11 项 | 注明 E-4 补测（本报告）：B 的 `matr.tools.call` 在三个客户端上五条都满足（复核与补做之后） |
| 总体设计 13.1 | 记 RFC 0003 §11.3 的定稿时点：E-4 已复核、补做，落映射第 3 行，§11.3 可按 B 定稿（不含“搜索是否隐去写工具”，那一项待定（2026-12-06 已定：隐去，决定 T-3））；第 9 项那组题（2.7）的条件照预注册写明 |
| 总体设计 11.1 第 9 项 | 评测集加入“先搜索、再按名调用”的题（决定 E-4 已定，初值见预注册 2.7），不因本补测改变 |

## 8. 按预注册默认处理的待确认事项

预注册没有列为“待确认”“要负责人确认”的事项。按预注册写定的默认分支处理的有两处，第二段没有新增：

| 事项 | 预注册的写法 | 实际 |
|---|---|---|
| D-2 后续工作的受限模式占位名规则 | 2.0“member-1 的身份”与第 6 节“依赖”：补测开始时 spike/05 上已有就用，没有就按 2.0 自写，不等 | 没有，按 2.0 自写（4.5） |
| hub 侧被模拟的用户名 | 2.0“hub 的身份”：按补测开始时 RFC 0001 §9.2 对 hub 的写法；没有写明时取 `matr:user:<名>` | 两次读到的 hub 侧都是“不限名”，取 `matr:user:<名>`（4.5） |

2.8 的退路：三次运行都没有记到刷新（所以没有在原型授权服务器上做宽限期）；没有替身的缺陷；三个客户端都不需要账号登录。2.8 没有写驱动的失败。复核重跑 review1 的第 ③ 条无法判定（驱动没有应答一次对话框）之后，执行者在看到 review1 的结果之后，按 2.8 的“环境原因”（修好后重跑）与“记到刷新”（全部客户端重跑第 ①–⑤ 条，按重跑结果判）两条类推，写出修驱动、补做 fix1 的做法与合并规则，在 fix1 开跑前写进预注册“修订”表并提交（4fce590，4.12）。这不是 2.8 写明的退路，是执行者的类推；负责人按决定 S-2 接受（下表）。

复核与核对之后另列、交负责人定的事（不是预注册列出的待确认事项，预注册没有默认）。负责人 2026-11-18 都已定（[决定记录](decisions-2026-11-18.md)）：

| 来源 | 事项 | 决定 | 本报告怎样写 |
|---|---|---|---|
| 2026-11-18 只读核对意见 F-1、F-2；预注册 2.8、修订表 4fce590 那一行 | 是否接受用补做 fix1 替代 review1 的“无法判定”。合并规则是执行者看到 review1 之后按 2.8 两条类推写出的（fix1 开跑前提交，只跑一次）。当时列的三条路：(a) 接受，落第 3 行，RFC 0003 §11.3 按 B 定稿；(b) 不接受，以 review1 为准，落第 2 行，到 2026-11-29 回到决定 E-4，此前 §11.3 不按“B 已验证”定稿；(c) 连下一行的读法也不认，落第 1 行，回到 E-3 | 已定，取 (a)（决定 S-2） | 信息表；4.12“怎样继续”；第 6 节；第 7 节 §17 一行；修订表 b6c2150 那一行 |
| 同上 F-2；4.9 第 3 条 | 是否追认“调用没有到达服务端的算无效、不计次”。这是冻结前、看过开发期结果之后写进分析脚本的读法，当时没有写进修订表。不追认、按改动前的读法时，review1 第 ③ 条不满足，按合并规则落第 1 行 | 已定：追认（决定 S-2） | 4.9；第 6 节；修订表 b6c2150 那一行补记 |
| 同上 F-2；4.12 末段 | 要不要用驱动第二版（0b3dea7）再跑一次全程，还是只请人离线复核 fix1 与两版驱动 | 已定：不用第二版重跑，另请人离线复核，不加跑（决定 S-2） | 11.3；第 6、9 节。离线复核建议：以后若要再跑，先在修订表写定“没有到达服务端的次一律记无效”与这次运行怎样计入，写定之后再跑（11.3 V3-3） |
| 复核意见 F6；核对意见 F-3 | 已提交代码里两把测试密钥（句柄签名、扩展凭据签名）的文件名要不要改。改名要改冻结的分析脚本与端点，历史提交里仍保留旧名 | 已定：照留，不改名、不改写历史（决定 S-9） | 11.1 F6 |

## 9. 局限与没有覆盖的部分

- 授权服务器是验证 11 的原型，不是验证 4 选定的库；hub 与 member-1 是 envtest（没有控制器、kubelet）；隧道是内存实现，agent 是替身；扩展身份凭据用 HMAC，不是 RFC 0003 §8.3 的 ES256 与独立签发方，凭据里没有 `rep`。
- 模型是替身（2.7）。替身的“取名”由执行者写，冻结前在开发期试跑与自检里见过三个客户端的结果格式；规则按预注册 2.2 写死，正式运行里 15 次的解析原文都在 `llm_pick` 事件里，复核者可以逐次核对。
- 开发期试跑与自检（4.9）在冻结之前就跑过三个被测客户端，自检时分析脚本也算出过五条都满足；冻结之前据此改过驱动（Codex 的放行）与分析脚本（4.9 列出的几处，其中几处是照预注册的字面放宽期望；改动的确切时点没有记下，改动前的版本没有保留）。其中“没有到达服务端的算无效”在 review1 上决定了落第 1 行还是第 2 行，负责人按决定 S-2 追认。这些改动 2026-11-18 才补记进预注册“修订”表（b6c2150）。正式运行 formal1、复核重跑 review1、补做 fix1 都在冻结之后，各一次。
- 访问令牌 3600 秒，每个客户端那一段不到 6 分钟，三次运行里都是 0 次刷新；“刷新时是否可用”不在本补测内（C-5 的事）。
- 权限点检查不缓存（第一段 4.7 第 5 条）；搜索不按令牌范围隐去写工具（4.7 第 7 条）。后者是原型的取舍，与 RFC 0001 §12.2 对平台服务账号“只列出读工具”的写法有张力，没有当作需求测过，列为待定（第 7 节）。
- 句柄绑定调用者与客户端没有实测：第 17 种（换成 bob 的令牌）在权限点检查一步就被拒，没有走到句柄核对；同一用户换客户端带回句柄没有测。`adapter/confirm.go` 里 `state_sub`、`state_client` 两个分支在 formal1、review1、fix1 里都没有执行到。第 ④ 条丁组实际测到的是换工具、换参数、带到别的工具三项（复核意见 F3）。
- Codex 的“允许运行工具”选的是“这个会话里放行”，Claude Code 用 `--allowedTools` 放行两个条目：两者对 `matr.tools.call` 都只能整体放行（预注册第 5 节，记录，不判定）。
- Gemini CLI 拒绝 V1 时屏幕上没有找到报错文字，只以“服务端回了 200、模型侧没有这个条目的工具”判定。
- 判定只看服务端日志。客户端屏幕的驱动按验证 11 的按键写，界面变了会认不出对话框。驱动对 Codex 不可靠：formal1 0 次、review1 1 次、fix1 2 次没有应答 Codex 的“允许运行工具”对话框（共 72 个里 3 个）。日志表明原因是读块边界切开了对话框里的光标定位序列，驱动没有认出对话框、没有按键（4.12，11.3 V3-1）。补做 fix1 用的第一版修正没有解决它；第二版（0b3dea7）只在 15 个会话的开发期核对里跑过，可靠性没有测，按决定 S-2 不用它重跑。
- 驱动没有认出对话框时，调用不会到达服务端，不会让该拒的被执行；但冻结版分析对这种次的记法随情形不同（11.3 V3-3）：在第 ③ 条与 Codex（开关）选 False 的会话上记无效（次数不足即无法判定），在第 ② 条记本次失败（由“至少两个客户端 5/5”吸收），在 Codex（出厂）的写调用与 Codex（开关）的 APIRoute 写上记不满足（尽管服务端什么也没收到）。fix1 落第 3 行，取决于两次失败恰好落在第 ② 条。初稿写“驱动的失败使那一次无效或不计入 5/5”，不完整。
- 第一、二版驱动的重答分支在认错选中项时会选中“Always allow”，写进 Codex 的配置，与 2.0“客户端配置在开始时写一次，之后不改”相抵；fix1 里没有触发（11.3 V3-5）。以后若用这个驱动做回归，重答前要先核对选中项（例如等选中项重画，只在认出“› 1.”且没有“› 2.”时才下移；或改为直接选第 2 项，若客户端支持，推断）。
- 补做 fix1 是复核之后、按执行者类推 2.8 写出的规则加的一次全程运行（负责人按决定 S-2 接受），用的是改过的驱动。第一次复核的复核者没有复核 fix1 与两版驱动；按决定 S-2 另做了一次离线复核（只读，没有运行，11.3）。
- 每个下游请求的归属靠请求 ID（断言的 `rid` 与 `jti` 前缀、hub 的 `Audit-ID` 前缀、凭据的 `jti`），这是原型给的关联方式，产品里的审计关联另由 RFC 0001 §15 覆盖。
- 三次运行时 Mac 上另有别的项目的进程与容器（负载均值 1.5–4.4）；本补测不测性能。五条判定没有时延或吞吐门槛，受时序影响的只有驱动认 Codex 对话框（4.9“判定与时序”）。自检 selfcheck1 与 C 组的计数运行重叠过约 11 分钟（4.9），对 C 组数据的影响由 C 组判断（S2 4.5 第 10 条）；负责人决定照记，不重跑（决定 S-6）。
- 没有覆盖：真实模型；VS Code、Cursor；Linux 与 Windows 上的客户端；客户端的其他版本；hub 一侧的 MCP 上限；`cluster`、`workspace`、`project` 范围的权限点；发现结果的共享缓存（E-2）；2025-03-26 批量请求的一般情形（预注册第 5 节）。
- 风险：实验目录、工作树与原始日志都在系统临时目录下，macOS 的 tmp_cleaner 会删 3 天没访问过的文件（环境准备记录已提过）。提交在主仓库的 `.git` 里，不受影响。

## 10. 复现方法

```sh
# 分支 spike/11-mcp-clients，目录 spikes/11-mcp-clients；V 为验证 11 的实验目录（客户端已按 spike/11 README 装好）
bash hack/e4-check-clients.sh <V> <放隔离 HOME 的空目录>                         # 第 1 步：核对客户端版本
(cd supplement/e4 && go test ./...) && go test ./internal/mockllm/               # 单元测试，不需要 envtest
mkdir <锁目录>/mac-measure                                                         # 取锁（补测约定）
E4_LOCK=<锁目录>/mac-measure KUBEBUILDER_ASSETS=<envtest 资产目录> \
  bash hack/run-e4.sh <V> <运行名>                                                 # 正式运行，约 14 分钟；运行目录 <V>/e4/run/<运行名>
rmdir <锁目录>/mac-measure
bash hack/e4-results.sh <V> <运行名> <主工作目录>                                  # 脱敏后写进 results/e4-*
python3 hack/analyze_e4.py <V>/e4/run/<运行名> --json out.json                     # 只重算判定（要运行目录里的句柄签名密钥）
python3 -m unittest hack/test_e4_driver.py                                        # 复核之后加的驱动的单元测试（不起客户端）
git checkout 4fce590 -- hack/e4_clients.py                                        # 要照 fix1 的条件复现，用驱动第一版（HEAD 上是第二版）
```

自检用 `E4_DEV=1`（只在开始时要求锁不在；全程规模的自检也应取锁，见 4.9），证据另写到 `E4_OUT` 指定的目录；review1、fix1 的证据就是这样写到 `results/e4-review1/`、`results/e4-fix1/` 的。Go 的环境变量照九项验证的约定（`GOPROXY=https://goproxy.cn,direct GOFLAGS=-mod=mod GOWORK=off GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com GONOPROXY=matrspace.com`）。端点、管理接口与驱动的用法见 `supplement/e4/README.md`。已提交的证据只能复核日志，重算句柄核对要用原始运行目录（不提交，在本补测原始日志目录的 `raw/E-4/` 下：`run-formal1`、`run-review1`、`run-fix1`，开发期核对 `run-devfix1`、`run-devfix2`）。

## 11. 复核意见的处理

本节三部分：11.1 是补测流程里的对抗式复核（formal1 与复核重跑 review1）；11.2 是 2026-11-18 补测之后的只读核对；11.3 是按决定 S-2 对补做 fix1 与两版驱动的离线复核。

### 11.1 对抗式复核（formal1，复核重跑 review1）

复核者按“尽量推翻结论”复核了 formal1：用自己写的脚本从原始日志独立重算五条（第 ④ 条以句柄签名密钥逐次核对 15 次写），核对了时间线、预注册与报告照录的第 2、3 节、隐私；并按预注册第 6 节第 9 步做了复核重跑 review1。总意见：formal1 的结论成立，没有找到推翻它的问题；有两处影响可信度、要改报告（F1、F2），另有四处小问题（F3–F6）。六条都成立（F1 里有一句与日志不符，见下），逐条处理如下；处理之后的结论见第 6 节，映射第 3 行不变，把握的写法改了。

| 发现 | 严重度 | 处理 | 改了哪里 |
|---|---|---|---|
| F1 驱动在复核重跑里失败一次，报告说已解决 | major | 成立，改报告；修驱动，按执行者类推 2.8 写出的规则补做 fix1（负责人按决定 S-2 接受） | 4.9 dev4 一行、4.11 第 4 条、新增 4.12、5.7、第 6 节、第 7 节 §17 一行、第 8、9 节；spike/11 提交 4fce590、e26e5a0、0b3dea7 |
| F2 自检与 C 组的计数运行重叠，报告没写 | major | 成立，改报告；请 C 组判断影响 | 第 4 节开头、4.9（新增“自检与 C 组运行的重叠”、锁的事故一段）、4.11 第 12 条、第 9 节 |
| F3 第 17 种没有测到句柄绑定调用者 | minor | 成立，改报告 | 5.4 丁组一条、第 7 节 RFC 0001 §12.4 与 §15 两行、第 9 节 |
| F4 §11.3 一行里多写了“搜索不按令牌范围隐去写工具” | minor | 成立，改报告 | 第 6 节、第 7 节（从 §11.3 一行删去，另列待定一行）、第 9 节 |
| F5 冻结前读法改动的时点与记录对不上 | minor | 成立，改报告 | 4.9“开发期试跑到冻结之间对分析脚本的改动”、第 9 节 |
| F6 报告里出现了密钥文件名 | minor | 成立，改报告；代码里的文件名交负责人，负责人按决定 S-9 定为照留 | 第 10 节（复现方法） |

**F1**。成立的部分：冻结的驱动在 Codex 上不可靠，初稿“两处都好了”的写法让人以为驱动已经可靠；报告只给了 formal1 一次的结论，没有写复核重跑；“没有到达服务端的算无效”这处冻结前的读法在 review1 上决定了落第 1 行还是第 2 行。这些都照实补进了 4.9、4.11、4.12、第 6 节与第 9 节。

与日志不符的一句：复核意见说 Codex“按工具询问，`matr.tools.search` 与 `matr.tools.call` 各问一次”。formal1、review1 的 Codex 两种设置共 48 个对话框都是问 `matr.tools.call` 的，`matr.tools.search` 一次也没有问；模型在一个会话里第二次调 `matr.tools.call` 时也不再问（4.12）。所以初稿“`matr.tools.call` 在一个会话里只问一次”这句保留，改的是“两处都好了”暗含的“驱动已经可靠”。review1 失败的那次也不是“第二个对话框”，而是会话里唯一的一个。

补做：照复核意见的建议补做，不改判定标准。2.8 没有写驱动的失败，补做的做法与合并规则是执行者按 2.8 的两条类推写出的（4.12），负责人按决定 S-2 接受。补做前把做法与判定写进预注册“修订”表、与第一版驱动一起提交（4fce590），之后持锁跑了一次全程 fix1（13:56:52–14:13:20 UTC）。fix1 五条都满足；三次运行里到达服务端的次没有不符合的；按事先写定的规则落第 3 行。但 fix1 又有两次驱动失败（都在第 ② 条的 Codex 上，Codex 3/5，另两个客户端 5/5），而且说明第一版修错了地方：失败在认对话框，不在按键（日志表明是读块边界切开了控制序列，11.3 V3-1）。之后改了第二版（0b3dea7），只在开发期核对里跑过；按事先写定的规则本轮不再加跑，负责人按决定 S-2 定为不用第二版重跑。这一点写进了第 6 节的把握与第 9 节。

**F2**。成立。selfcheck1（03:04:57–03:18:34 -0800）是全程规模、没有取锁；开始 26 秒后 C 组取锁，C-2 步 4 的全套运行（03:05:23–03:08:20）整段、L1（03:10:19–03:20:35）约 8 分 15 秒与它重叠，其间 E-4 在跑三个被测客户端的会话。初稿只写了“开始前查过锁目录”，并在锁的事故一段推断“那段时间两边都没有在跑”，容易让人以为没有别的冲突。已照实补记时段、C 组的哪两次运行、E-4 当时在跑什么（4.9），并把锁的事故一段的推断限定在那 2.5 分钟里。C 组报告第 4 节出入第 10 条记了 E-4 的 lab 与 envtest 在本机，没有记三个客户端的会话；全套运行与 L1 是否受扰动由 C 组判断，已写进交接说明。之后起 envtest 与客户端的运行都取了锁（devfix1、fix1、devfix2）。

**F3**。成立。第 17 种（换成 bob 的令牌）在权限点检查一步就被拒，没有走到句柄核对；三次运行里 `state_sub`、`state_client` 都没有出现。按预注册的字面这一种仍算符合，判定不变；第 7 节 RFC 0001 §12.4 与 §15 两行改为只把换工具、换参数、带到别的工具三项当作测过，换用户与换客户端两项的用例写明还要另测（有同一权限点的第二个用户，或同一用户换一个客户端）；第 9 节加了这一条局限。

**F4**。成立。“搜索不按令牌范围隐去写工具”是原型的取舍（第一段 4.7 第 7 条），预注册 2.3 只列为另记，从没当作需求测过；B 下扩展工具经搜索发现，而 RFC 0001 §12.2 对平台服务账号写“网关在 `/mcp` 上只列出、只执行读工具”。已从 §11.3“按实测写定”的一行里删去，另列一行待定：只读令牌（尤其平台服务账号）的搜索结果要不要隐去写工具，与 §12.2 对齐后再定，需要时作为 §15 的用例。第 6 节“另记都没有不符”一句也加了这一条的限定。

**F5**。成立。selfcheck1 结束时的分析（03:18:34）已经算出第 ④ 条满足，而 selfcheck1 的日志里有“同一句柄再带回一次”，所以 2.4 (c) 那处改动不在“自检之后”；分析脚本的文件修改时间又是 03:21:22，自检之后还改过。每处改动的确切时点当时没有记，改动前的版本没有保留，无法逐处核对。4.9 已改为照这些能核对的事实写，并写明复核者按改动前更严的读法重算 formal1 仍五条都满足、review1 则会落第 1 行。以后冻结前对分析脚本的改动逐次提交或保留改动前的版本（复核之后两版驱动都逐次提交了）。

**F6**。成立。第 10 节复现方法里的密钥文件名改成了“运行目录里的句柄签名密钥”。已提交的代码里仍有两把测试密钥（句柄签名密钥、扩展凭据签名密钥）的文件名：端点入口 `supplement/e4/cmd/e4/main.go` 写出这两个文件（第 88、154、161 行）；`hack/analyze_e4.py` 第 5 行的文档串提到句柄签名密钥的文件名，第 57 行按这个文件名读取密钥；`hack/e4-results.sh` 第 7–8 行的注释提到两个文件名。初稿把分析脚本里的一处说成只在文档串，不对：第 57 行是功能代码，改名要改冻结的分析脚本与端点（2026-11-18 只读核对意见 F-3）。这两个文件名指的是每次运行随机生成的测试密钥，密钥值没有提交；负责人按决定 S-9 定为照留，不改名，不改写历史。复核之后的提交与新加的证据里没有密钥文件名、本机路径、用户名与主机名（提交前查过）。

### 11.2 2026-11-18 补测之后的只读核对

补测之后另有一次只读核对：一位核对者用冻结版 `analyze_e4.py` 离线重算 formal1、review1、fix1（三份 `e4-summary.txt` 与原件逐字节相同），第 ② 条的身份另用自写脚本重算；核对预注册第 2、3 节（第 1–7 节在 72b74a8 到 0b3dea7 的六个版本里逐字节相同，只在“修订”表追加过三行）、方法冻结与补做规则的时序、落行与读法、隐私（报告里 0 处）。严重度为 major 的另一人尝试推翻。核对提了 10 条意见：F-1 为 major，推翻没有成立，只有其中 4.10 末段一小点不成立；F-2 原为 major，推翻一方降为 minor；其余 8 条是 minor。负责人 2026-11-18 对留给人定的事作了决定（[决定记录](decisions-2026-11-18.md)），与本报告有关的是 S-2、S-6、S-9。这次没有新的运行，没有取 `mac-measure` 锁。

| # | 意见 | 处理 | 改了哪里 |
|---|---|---|---|
| F-1（major） | 用 fix1 替代 review1 的“无法判定”，预注册与补测约定里没有直接依据：2.8 没有驱动失败一条，执行者把“环境原因”与“记到刷新”两条类推合用，写出多次运行的合并规则，写入时已看过 formal1 与 review1；表头与第 7 节 §17 一行“按 2.8 修驱动、补做”比实际依据强；4.10 末段“没有因为结果重跑、加跑”与 fix1 不符 | 主体成立。4.10 末段那一点推翻成立：那一节的主语是 formal1，下一句就指向 4.12，不改。推翻一方另指出，“落第 2 行”同样是一种读法，应交负责人定，不应直接改判。负责人决定接受，落第 3 行，追认“算无效”的读法，另请人离线复核 fix1 与两版驱动，不加跑，不用第二版重跑（决定 S-2）。表头、4.12、第 6 节、第 7 节 §17 一行、第 8 节改为照实写依据 | 信息表；4.12“怎样继续”；第 6、7、8 节；11.3；修订表 b6c2150 那一行 |
| F-2（major，推翻后 minor） | 交负责人的两件事（第二版重跑、F6 改名）没写选项与后果；另漏列三件：是否接受类推、是否追认“算无效”、要不要复核 fix1 与两版驱动 | 成立。五件负责人都已定（S-2、S-9），第 8 节加“交负责人定的事”一表，写选项与决定 | 第 8 节；4.12 末段；11.1 F6 |
| F-3（minor） | F6 处理说 `analyze_e4.py` 里的密钥文件名只在文档串，实际第 57 行按文件名读取；扩展凭据签名密钥的文件名也在端点与 `e4-results.sh` 里，没有点名 | 成立。F6 一段照实写出现的几处；两个文件名是每次运行随机生成的测试密钥的文件名，按决定 S-9 照留 | 11.1 F6 与表中 F6 一行 |
| F-4（minor） | 4.9 的重叠一段没有对照 S2 的说法（E-4 端点 03:18:31 已停，L2–L4 期间不在），没写五条判定没有时延门槛、只有驱动对时序敏感，没记 selfcheck1 的负载 | 成立，按决定 S-6 补记，照记，不重跑 | 4.9“与 S2 说法的对照”“判定与时序”、L1 一行；第 9 节 |
| F-5（minor） | 02:42 C 组的 T10 接线冒烟与 dev3 同用 211xx 端口段，C 组的代理与 lab 绑定失败后退出，各处没有记 | 成立，补记 | 4.9 dev3 一行与“02:42 的端口冲突”；4.11 第 13 条 |
| F-6（minor） | 第 1–4 步的 9 处出入与冻结前的分析读法改动没有追加进预注册“修订”表；bdea4f3 那一行写“判定标准与映射没有因此改动”，看不出读法改过 | 成立。修订表追加一行（b6c2150），第 1–7 节与旧行不改 | 4.7 末；4.9；4.11 首段；第 9 节；修订表 |
| F-7（minor） | 第 ⑤ 条“78 个下游请求”把 `raw/x-replay` 共用的一个预览算了两次，不同的是 77 个，三次合计 227 不是 230；同段的 63 加 14 与 78 对不上 | 成立，注明按调用计与不同请求两个数；判定不变 | 第 5 节表；4.12 fix1 第 ⑤ 条；5.5；5.7 |
| F-8（minor） | 4.12 照引冻结分析的“26 次，符合 26 次”，与 5.7“25 次有效”说法不一 | 成立。4.12 引文后注明：分析脚本把无效的那一次也标“符合”，有效 25 次 | 4.12 |
| F-9（minor） | 修订表 4fce590 那一行写“驱动按键之后屏幕没有变化”，当作事实，与报告后来的说法矛盾 | 成立。离线复核从日志证实那一次驱动没有按键（11.3 V3-1）。修订表追加一行更正，旧行不改；4fce590 的提交信息里有同一句，分支只留本地，不改写历史 | 4.12；修订表 b6c2150 那一行 |
| F-10（minor） | review1 的内存压力没有写进报告 | 成立。4.12 review1 一段补上，5.7 加“内存可用”一行（三次开跑与结束：69%→71%、73%→73%、74%→74%） | 4.12；5.7 |

这次改动之后，对报告全文与 b6c2150 改的文件按同样的模式查隐私，0 处。

### 11.3 离线复核：补做 fix1 与两版驱动（决定 S-2）

| 项 | 内容 |
|---|---|
| 复核者 | 按决定 S-2 另请的一位复核者，2026-11-18 |
| 范围 | 补做 fix1 的判定；驱动三版：冻结版 bdea4f3、第一版 4fce590、第二版 0b3dea7；4fce590 写定的合并规则是否照字面执行；三个没有应答的对话框 |
| 做法 | 只做离线复核，全程只读：没有起任何客户端或运行，没有取锁。数据取自原始运行目录（`raw/E-4/run-fix1` 的事件日志、两份审计日志、agentstub 与后端替身的记录、句柄签名密钥；另用 `run-formal1`、`run-review1`）。自写重算脚本，按预注册 2.1–2.5 的字面写，没有用 `analyze_e4.py` 的实现；另写按会话数对话框的脚本（整份 TUI 原始输出一次去控制序列）；比对两份驱动的 diff。中间文件不提交 |
| 结论 | 没有找到能推翻“fix1 五条都满足、按 4fce590 的规则落第 3 行”的问题。5 条发现都是 minor，都不改落行。前提是决定 S-2 已经接受 4fce590 的类推规则与“算无效”的读法，这两件不在这次复核里重判 |

**重算 fix1 的五条**：结果与 `results/e4-fix1/e4-summary.txt` 逐条一致（这份 summary 与原始运行目录里的、与 e26e5a0 里提交的都逐字节相同）。

- ① 满足。`tools/list` 共 155 份：产品形状 22 个工具的 81 份、16 个工具的 66 份，布尔子 schema 0 处；V1、V2 各 4 份。会话：Claude Code 20 个、Codex（出厂）15 个、Gemini CLI 15 个、Codex（开关）9 个，服务端都回了 200 的 `tools/list`，模型侧都拿到了同一条目的两个内核工具，拒掉列表 0 个；刷新 0 次。
- ② 满足。Claude Code 5/5、Gemini CLI 5/5、Codex（出厂）3/5。Codex 的 `codex/R2/4`、`R2/5`：搜索到达服务端并返回了目标工具，替身取到了名字，但 `matr.tools.call` 没有到达服务端。到达服务端的 13 次 (a)–(e) 都成立：member-1 审计里每个请求的 impersonator、`matr:proxy`、alice 的 UID、组、两项 extra 都对，`auditID` 与断言 `jti` 一一对上；hub 上被模拟的是 `matr:user:alice`；后端凭据的 `sub`、`uid` 正确；埋的随机值都出现在模型收到的结果里。
- ③ 满足。26 次全部有效、全部符合：`execute_error` 14、`permission_denied` 14、`write_denied` 10、`unknown_tool` 8。
- ④ 满足。执行过的写 15 次，用句柄签名密钥自行逐次核对：签名正确；句柄里的工具名是目标工具；摘要正确；提示里的参数等于客户端 HTTP 原文里的参数（严格解析后规范化）；带回的句柄与签发的逐字节相同；补丁体与后端请求体都与按参数渲染的结果相同。17 种原始 HTTP 都符合。APIRoute 写执行 6 次，都先确认，接受之前后端 0 个写请求，`Idempotency-Key` 等于句柄的随机标识。不执行的 8 次 0 个写请求，Codex（出厂）与 Gemini CLI 的拒绝原因是 `legacy_protocol`。Claude Code 完成 3 + 2 次写，Codex（开关）同样。整次运行里，member-1 上 impersonator 的写请求 9 个、后端替身的写请求 6 个，都属于经过接受的执行。
- ⑤ 满足。28 次调用另含 6 次预览，计 74 个下游请求，`mcp-tool` 都是目标工具全名；`raw/x-replay` 共用的那个预览计了两次，不同的请求 73 个（同 11.2 F-7）。
- 同一脚本重算 formal1，落第 3 行；重算 review1，落第 2 行（第 ③ 条有效 25 次，`codex/R3a/1` 没有到达服务端）。两者都与冻结版分析一致。三次运行里，到达服务端的次没有一次不符合期望。

**三版驱动**：

- 4fce590 相对 bdea4f3：只改了 `hack/e4_clients.py`，另加单元测试、README 两处文字、预注册“修订”表一行。Codex“允许运行工具”对话框的认法没有改：仍在 `t.buf` 上用同一个正则、从同一个查找起点认。新增三处：按键前等 “enter to submit” 至多 3 秒；按键后 6 秒内服务端没有收到 `matr.tools.call`，就按屏幕上的选中项重答，至多 2 次；每次按键记事件。不变的：按键（`<down><enter>`，即 Allow for this session）、确认表单的 True/False、Claude Code 的勾选与 Accept、Esc、Gemini CLI、授权一步、会话 90 秒超时；Claude Code 与 Gemini CLI 仍走 `labctl.drive`。分析脚本、端点、替身、授权服务器、`run_e4.py`、`run-e4.sh` 都没有改。
- 0b3dea7 相对 4fce590：对话框一律在“`t.buf` 再去一次控制序列”的文字上认，范围扩到所有对话框（含 Codex 与 Claude Code 的确认表单）；Claude Code 与 Gemini CLI 的默认驱动换成 `drive_clean`；选中标记也认 U+FFFD；表单的应答也记事件。按键、超时、授权不变。没有用于计数运行。
- 有没有替客户端做属于判定对象的动作：fix1 里没有。客户端会话里的 MCP 请求，User-Agent 只有三个客户端自己，驱动没有直接发 MCP 请求；批准与确认都是预注册 2.4 写明的用户按键，确认结果由客户端自己发给服务端；客户端配置只在 setup 写了一次（`e4_setup` 1 次）。第一版新增的重答分支一次也没有触发：22 条 `driver_answer` 都是 allow 对话框，`full` 都为 true；`driver_retry`、`driver_stuck` 都是 0 条；22 个会话在应答事件记下之后至多 1.9 秒就完成（多数在记下之前），没有一次到 6 秒的窗口。所以 fix1 与冻结版在按键上实际等价，差别只是按键前多等至多 3 秒，以及多记了事件。

**合并规则是否照字面执行**：4fce590 提交于 13:56:34 UTC，预注册只追加一行、删 0 行；fix1 13:56:52 UTC 取锁，外壳记下 HEAD 为 4fce590、E-4 路径 0 处改动；事件日志第一条在 13:56:53 UTC。计数的 fix1 只有一次，之后只有不计数的 devfix2。判定由冻结版 `analyze_e4.py` 算出，4fce590 上的 `analyze_e4.py` 与 bdea4f3 相同。按规则：fix1 没有不满足；三次里到达服务端的次没有不符合；fix1 没有无法判定。所以落第 3 行，照字面执行；第 3 分支的写法有一处字面缺口（V3-2）。

**三个没有应答的对话框**：原因可以直接证实，不只是推断（V3-1）。对 fix1 判定的影响只在第 ② 条（Codex 3/5）与第 ⑤ 条（少 2 次调用、4 个下游请求）；第 ② 条由 Claude Code 与 Gemini CLI 的 5/5 满足，这两次不论记失败、无效还是环境原因，结论都一样。服务端一侧没有覆盖缺口：这两条路径（hub 读、APIRoute 读）在 formal1、review1 里 Codex 都走通了，在 fix1 里另两个客户端也走通了；服务端没有收到这三次调用，也就谈不上掩盖服务端的不符合。fix1 自己的五条不依赖“没有到达服务端算无效”这一读法（fix1 的第 ③ 条没有无效的次）；依赖它的只有合并规则把 review1 算进来的那一处，已由决定 S-2 追认。冻结版分析对“没有到达服务端”的处理因情形而异，这次落第 3 行有运气成分（V3-3）。

| # | 发现 | 证据 | 处理 |
|---|---|---|---|
| V3-1（minor） | 报告把“读块边界切开控制序列，驱动没有认出对话框”写成推断，并说 review1 那一次“冻结的驱动不记按键，无法直接证实”；修订表 4fce590 那一行与 4fce590 的提交信息写“驱动按键之后屏幕没有变化”，与日志相反。不影响判定，影响 S3 与 RFC 0003 §17 怎样写原因 | 每次失败都有一条 `note`（`step=run`，`ok=false`），它的 `tail` 字段是驱动当时 `t.buf` 的末 1500 字符，即驱动的正则实际查找的文字。三处对话框标题中间各夹着一段完整的光标定位序列：review1 `codex/R3a/1`（13:32:30 UTC）`run` 与 `tool` 之间是 `ESC[40;35H`；fix1 `codex/R2/4`（14:05:36 UTC）`Allow` 与 `the` 之间是 `ESC[40;9H`；fix1 `codex/R2/5`（14:07:12 UTC）`lab` 与 `MCP` 之间是 `ESC[40;17H`。冻结版与第一版共用的正则在这三段上都认不出，再去一次控制序列后都认得出。整份 TUI 原始输出一次去控制序列后按会话数：这三个会话的对话框都只画了一次、画全了；formal1 的 24 个、review1 其余 23 个、fix1 其余 22 个都画了两次。`labctl.drive` 与第一版 `drive_codex` 只在正则命中时才按键，所以三次都没有按键 | 采纳。4.12 改为照这三条 `tail` 写，review1 那一次同样适用；表头、第 6、9 节与 5.7 改为“日志表明”；修订表追加一行更正 4fce590 那一行的那一句，旧行不改（b6c2150）；4fce590 的提交信息不改写历史 |
| V3-2（minor） | 4fce590 规则的两个分支写法不对称：第 1 分支是“三次里有任何一次到达服务端、结果不符合期望的次”，第 3 分支是“三次里没有不符合的次”，没有“到达服务端”的限定。fix1 的 `codex/R2/4`、`R2/5` 按 2.2 是失败的次，照字面读，第 3 分支不成立，第 1、2 分支也不适用，三支都落不上 | fix1 的 `e4-summary.txt`：第 ② 条 Codex 3/5，这两次 a=True、b–e=False。自写脚本重算三次运行：到达服务端的次没有一次不符合期望；两次失败里到达服务端的只有搜索，返回符合期望。按规则自身的语境，“不符合的次”只指到达服务端的次（写规则时已知 review1 那一次没有到达服务端）；即使三支都落不上，退回对 fix1 单独按第 3 节映射也是第 3 行。落行不变 | 采纳。4.12“怎样继续”与第 6 节补写；第 7 节 §17 一行写明“不符合的次”只指到达服务端的次，RFC 0003 §17 回填时照此写 |
| V3-3（minor） | 冻结版分析对“调用没有到达服务端”的次按情形处理不同：第 ③ 条记无效（次数不足即无法判定）；第 ② 条记本次失败，由“至少两个客户端 5/5”吸收；第 ④ 条 Codex（开关）的 R4/false 记无效；Codex（出厂）的写调用记“拒绝原因 []”、算不满足；Codex（开关）的 APIRoute 写记“没有确认”、算不满足。按 4fce590 的规则后两种会落第 1 行（回到 E-3），尽管服务端什么也没收到。报告第 6 节只写了落在 ③ 的情形，第 9 节“驱动的失败使那一次无效或不计入 5/5”不完整 | `analyze_e4.py` 第 726–728 行（APIRoute 写没有 `input_required` 即“没有确认”）、第 740–746 行（Codex（出厂）与 Gemini CLI 没有 `legacy_protocol` 或 `no_elicitation` 即记问题；没有 `e4_call` 只对其余客户端记无效）、第 781–783 行（有问题即不满足，只有无效即无法判定）。fix1 的 Codex 24 个对话框：② 5 个，③ 8 个，只读会话 2 个，④ 9 个；一个没有应答时，落在 ② 的 5 个、只读 2 个、Codex（开关）Kubernetes 写 3 个仍是第 3 行，落在 ③ 的 8 个、R4/false 2 个是第 2 行，落在 `codex/R4/k8s`、`codex/R4/route`、`codex-flag/R4/route/1`、`route/2` 这 4 个是第 1 行。三次运行里这 4 个会话与 ④(d) 的 8 次都到达了服务端，这一处没有起作用 | 采纳。第 6 节“把握”与第 9 节补写，第 9 节那一句改写。“以后若要再跑，先在修订表写定没有到达服务端的次一律记无效，写定之后再跑”记入第 8 节决定 S-2 一行；决定 S-2 已定不用第二版重跑，这一条只在以后再跑时适用 |
| V3-4（minor） | 外壳开跑时的核对窄：只查了 `hack`、`internal/mockllm`、`internal/as`、`supplement` 四处的未提交改动（lab-e4 另导入 `internal/evlog`，端点还用仓库根的 internal 包），只在开跑时查一次，而 fix1 期间执行者在工作树之外改第二版。报告写的“E-4 的路径没有未提交的改动”比“代码与 4fce590 相同”窄 | 工作树里 `results/` 之外，修改时间晚于冻结提交的只有四个文件：`e4_clients.py`、`test_e4_driver.py`、README、预注册，修改时间都晚于 fix1 结束（`e4_clients.py` 是 14:15:25 UTC），核对时 `git status` 为空。第二版是在工作树之外的副本里改的（副本里的测试文件 14:07 UTC，驱动 14:15 UTC）。fix1 的事件里 `driver_answer` 只有 allow 对话框 22 条（Codex 13 条、Codex（开关）9 条），没有第二版才会记的确认表单应答，Claude Code 那一段也没有，可见各段的 python 进程载入的都是第一版。`e4-up.sh` 每次 up 都从工作树重建 lab-e4 与 e4，`run-e4.sh` 重建 e4ref。fix1 与 formal1 的 `e4_start` 依赖版本相同，客户端 `clientInfo` 的版本也相同 | 采纳。4.12 fix1 表“代码”一行补写 |
| V3-5（minor） | 第一、二版的重答分支（`RETRY_KEYS`、`allow_highlighted`）按“屏幕上最后画出的选中项”决定按键，认作第 1 项就按 `<down><enter>`。认错时（实际已在第 2 项）会选中“3. Always allow”，按驱动注释它会写进 Codex 的配置，与 2.0“客户端配置在开始时写一次，之后不改”相抵，后面的会话也不会再弹框；屏幕已换成别的界面时按键会落到别处（确认表单由 `OTHER_FORM` 排除）；第二版把 U+FFFD 也认作选中标记，认错的机会更大（推断）。这是可能替客户端做出不该做的动作的唯一一处 | fix1：`driver_retry` 0 条、`driver_stuck` 0 条；22 个会话在应答事件记下之后至多 1.9 秒就完成，都没有到 6 秒的重答窗口。0b3dea7：`_SEL` 认“›”或一串 U+FFFD；`RETRY_KEYS` 为第 1 项 `<down><enter>`、第 2 项 `<enter>` | 采纳。fix1 的结论不改；4.12 第二版一段加这一风险；以后若用这个驱动做回归，重答前先核对选中项（例如等选中项重画，只在认出“› 1.”且没有“› 2.”时才下移；或改为直接选第 2 项，若客户端支持，推断），记在第 9 节。决定 S-2 已定不用第二版重跑 |
