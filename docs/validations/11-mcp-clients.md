# 限时验证 11：主流 MCP 客户端对新规范、预注册、协议内确认的支持

| | |
|---|---|
| 对应 | 总体设计 11.1 第 11 项（E、A 线） |
| 相关章节 | 总体设计 4.2、4.9 A、11.1 第 4 项、11.4 阶段一出口第 3 条；RFC 0001 §6.4、§8.2、§12.2、§12.4、§16 验证 4 与验证 11；RFC 0003 §11.1、§11.3、§17 验证 11 |
| 日期 | 2026-11-15 |
| 分支 | `spike/11-mcp-clients`（501b880：原型与测点定义，正式运行前；32a9bdd：正式运行的证据；fb196f2：证据脱敏修正；feab006、6239c2c：复核后的补测），原型在 `spikes/11-mcp-clients/` |
| 结论 | 受支持清单为 Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0：三个都能用预注册的 client_id 完成授权，授权、令牌、刷新请求都带 `resource`。预注册够用，CIMD 不补；没有客户端要求 RFC 9207。能写的外部客户端只有 Claude Code（Codex 要打开开发中的开关 `mcp_2026_07_28`），其余在本端点只读。工具集范围按 RFC 0003 §11.3 的判定标准**取 B**：按两条路径的字面，路径 1 只在 Codex 上成立，路径 2 只在 Claude Code 上成立，没有客户端两条都成立。A 只有改走“用户重新授权、同意页签发未申请的范围”这条 RFC 里没有的路径才成立，要不要这样改由 E、A 线裁定。把握：中 |

## 1. 要回答的问题

照录总体设计 11.1 第 11 项：

- 受支持客户端清单。
- 预注册是否够用（结果是第 4 项选库的输入）。
- 外部客户端实际能否执行写操作。

按 RFC 0003 初稿另测（11.1 第 11 项“做什么”）：把工具集映射为令牌权限范围时扩充工具集的两条路径与 `insufficient_scope` 增量授权，结果是 4.9 A“工具预算”两个候选取舍的输入。

## 2. 事先定下的判定标准

总体设计 11.1 第 11 项（照录）：

- 进入受支持清单的条件：能用预注册的 client_id 完成 OAuth 授权并带 resource 参数。
- 不支持协议内确认的客户端在本端点只读（4.9 A）。

RFC 0001 §16 验证 11（照录“本文追加”）：

- 补做 CIMD 的条件是“能用预注册的客户端不足两个，且这些客户端支持 CIMD”（§6.4）。被测的 3–4 个客户端的名称与版本，由 E 线在验证 11 开始前写进本节，“不足两个”按这份名单计；本文不预先指定。
- 工具集范围取 A 还是 B，按 RFC 0003 §11.3 的判定标准：受支持清单里至少两个客户端上，按它的两条扩充路径各做 5 次（初值），每次都能完成授权、并在新令牌下拿到含新工具集的 `tools/list`，取 A；否则取 B，§6.4 的工具集范围一项撤回。

RFC 0001 §6.4 Q24 表（照录与本项相关的两行）：

- RFC 9207：所选的库原生支持就打开；不支持时，只有验证 11 发现受支持清单里有客户端**要求**它，才自己补。
- CIMD：默认不做。只有同时满足两条才补：能用预注册完成授权的客户端不足两个；这些客户端支持 CIMD。

RFC 0003 §11.3（照录两条路径与判定标准）：

- 路径 1：模型调用 `matr.tools.search`，结果里带所需的权限范围；客户端（或用户在客户端里）据此发起带新权限范围的授权。
- 路径 2：管理员启用工具集后，网关对开了订阅流的客户端发工具列表变化的通知；用户在客户端里重新授权，选中新工具集。
- 在受支持清单里至少两个客户端上，按上面的路径 1 与路径 2 各做 5 次（初值），每次都能完成授权，并在新令牌下拿到含新工具集的 `tools/list`，取 A；否则取 B。
- 另设一个单独的测点，不进判定：客户端会不会调用 `tools/list` 之外的工具名。会的客户端，`insufficient_scope` 路径对它额外可用；结果记进受支持客户端清单。
- 两者不同时提供：B 的通用调用工具若不再按权限范围限制，A 的限制就失效。

RFC 0003 §17 验证 11 另列一点（不进判定）：同一服务端对不同令牌返回不同的工具列表时客户端是否正常。

两处说明：

- 被测名单。本项不改 RFC，名单与各测点的操作定义写在原型的 `README.md`，在正式运行之前提交（501b880）：Claude Code、Codex CLI、Gemini CLI，各取 2026-11-15 时 npm 上的最新版；官方 Go SDK v1.8.0 的客户端只作对照，不计入名单。
- 两条路径的操作定义。README 的测点表是在探索阶段看清各客户端行为之后写的，有两处偏离了 RFC 0003 §11.3 的字面：对 Claude Code 与 Gemini CLI，路径 1 第②步写成“用户重新授权、同意页选中该工具集”，客户端的申请里并不带新范围；路径 2 的通知被定为“单独记录、不改变逐次判定”，等于去掉了它的触发环节。初版报告据此判定“两条路径都是 5/5、取 A”。复核指出后，本报告改为按 RFC 的字面判定（5.5、5.8）；README 操作定义下的计数作为另一条做法的结果保留，不作为路径 1、路径 2 的计数。

## 3. 环境与版本

| 组件 | 版本 | 来源 |
|---|---|---|
| Claude Code | 2.1.325（npm 发布于 2026-11-13） | npm `@anthropic-ai/claude-code`，pnpm 装进实验目录，用其 darwin-arm64 原生二进制 |
| Codex CLI | 0.169.0（npm 上的最新稳定版） | npm `@openai/codex` 的 darwin-arm64 二进制 |
| Gemini CLI | 0.68.0（2026-11-10） | npm `@google/gemini-cli` |
| MCP 端点与对照客户端 | 官方 Go SDK v1.8.0，Stateless | Go 模块代理 goproxy.cn |
| 本机 | macOS 26.6.2 arm64，Go 1.26.1，Node 24.14.0，pnpm 11.17.0 | — |

环境因素：

- 全部在 Mac 上运行，没有用验证服务器、kind 与虚拟机。所有服务只监听 127.0.0.1，端口 21100–21199；被测客户端与 MCP 端点、授权服务器、模型替身之间的流量都不出本机。
- 没有真实模型。三个客户端的模型 API 都指向原型里的本地替身（Anthropic Messages、OpenAI Responses、Gemini），替身按用户消息里的脚本决定调用哪个工具。客户端的 MCP 实现、授权、确认表单与工具呈现都是原样的；模型自己会不会想到去搜索、去调用，没有测。
- 授权服务器是原型自带的最小实现（只有预注册客户端、没有注册端点，用户同意一步自动通过），不是第 4 项选定的库。“用户在同意页勾选了工具集”由管理接口模拟（`consentExtra`），授予范围按“（申请的 ∪ 同意页勾选的）∩ `allowedScopes`”计算。
- 正式运行里被测客户端的 `allowedScopes` 是 `mcp:read`、`mcp:write`、`mcp:toolset:*`。这与 RFC 0001 §6.4 不同：RFC 不允许工具集通配，`mcp:write` 默认不在其中。按 RFC 默认写法登记的客户端只在补测里用过（5.1）。
- 浏览器一步由 `hack/fake-browser.sh` 代替（只打开本机授权服务器的地址）。客户端在隔离的 HOME 与配置目录里运行，只拿到 `hack/spec.py` 列出的环境变量。
- Claude Code 在 macOS 上把 MCP 令牌存进钥匙串（按名字调用 `security`）。为了不动本机钥匙串，被测客户端的 PATH 里放了一个替身（`hack/fake-security.py`），把条目存成隔离目录下的文件。没有替身时，在隔离的 HOME 下写入失败，表现为“授权成功、重连被拒”（探索时观察到）。
- Codex 的 `codex mcp add`（带 client_id 时）会立即发起登录，并调用系统默认浏览器；探索时有一次因此在本机浏览器里打开过本机授权服务器的地址。正式运行与补测一律用 `codex mcp login --no-browser`，由脚本代替浏览器。Codex 的 TUI 一律带 `--no-daemon`，不改它的共享后台设置。
- npm 经本机代理访问；pnpm 的存储放在实验目录里，没有全局安装。

## 4. 做了什么

1. 原型（`spikes/11-mcp-clients/`）：
   - `internal/as`：授权服务器。登记了 `lab-claude-code`、`lab-codex`、`lab-gemini`、`lab-ref` 等预注册公开客户端；接受回环地址的任意端口（RFC 8252 §7.3）；要求 PKCE S256；记录授权与令牌请求的全部参数；刷新令牌严格轮换；元数据可切换 RFC 9207 与 CIMD 的声明。补测时另加了按 RFC 默认写法登记的 `lab-*-ro` 三个客户端，并在令牌事件里记录出示与签出的刷新令牌短哈希。
   - `internal/rs`：MCP 端点。RFC 9728 元数据（`scopes_supported` 为 `mcp:read mcp:write`）；缺令牌或令牌无效时 401，质询里 `scope="mcp:read"`；调用缺范围的工具时 403 `insufficient_scope`，`scope` 为“已有 + 所需”；`tools/list` 按令牌的权限范围裁剪、标为私有缓存（RFC 0003 §11.3 候选 A）；`core.tools.search` 返回已启用工具集与所需范围；写工具 `core.config.set` 用 2026-07-28 的多轮往返（MRTR）做协议内确认，`requestState` 是绑定主体、客户端、参数与到期时间的签名串，旧协议或没有声明 elicitation 的客户端一律拒绝写；管理员启用工具集时，SDK 向开着 `subscriptions/listen` 的流发 `notifications/tools/list_changed`。候选 B 的 `matr.tools.call` 没有实现。
   - `internal/mockllm`：三种模型 API 的替身；`cmd/refclient`：Go SDK 对照客户端。
   - `hack/`：伪终端驱动、各客户端的测试脚本（`run_cc.py`、`run_codex.py`、`run_gemini.py`）、分析脚本（`analyze.py`）、总入口（`run-all.sh`）。完成与否一律以服务端的事件日志判断，不以屏幕文字判断（TUI 重绘会让旧文字再次出现）。
2. 探索：逐个客户端手工走通一遍，弄清界面与线上行为。由此改了四处（都在正式运行前）：钥匙串替身；Codex 改用 `--no-browser`；模型替身支持 Claude Code 的延迟加载（先调 `ToolSearch`）与 Codex 的命名空间工具；`core.whoami` 的输出 schema 去掉 `any`（见 5.7）。
   每条路径只跑 1 次的试运行另发现两处脚本与原型的问题，也在正式运行前改掉：服务端判断“所需范围”时只认 `demo.ts` 开头的工具名，其他名字的工具集工具没有要求工具集范围；TUI 驱动按屏幕文字判断完成，会被重绘出的旧文字误判，改为按事件日志判断。试运行的结果没有归档。
3. 写定测点（README 的测点表，提交 501b880）：T1 预注册 + resource、T2 协议版本、T3 协议内确认、T4 `insufficient_scope`、T5 未列出的工具名、P1 与 P2 各 5 次、T8 不带 `iss`、T9 不配 client_id、T10 刷新。P1、P2 的操作定义与 RFC 字面的出入见第 2 节。
4. 正式运行（`hack/run-all.sh`，约 11 分钟）：对照客户端 → Claude Code → Codex → Gemini CLI。附加测点（`hack/run-extras.sh`）：输出 schema 含布尔子 schema 时三个客户端能否列出工具。
5. P1、P2 在三个客户端上实际的做法：

| 客户端 | P1 第②步 | P2 第③步 | 之后怎样拿到新工具列表 |
|---|---|---|---|
| Claude Code | `/mcp` → Re-authenticate；申请里没有新范围，同意页加入该工具集 | 同左 | 重新授权后自动重连并重取 `tools/list`，会话内 |
| Codex CLI | `codex mcp login <名> --scopes <已有>,<新>`，申请里带新范围 | 同左 | 运行中的会话不重新读令牌，开新会话（`codex exec`） |
| Gemini CLI | `/mcp auth <名>`；申请里没有新范围，同意页加入该工具集 | 同左 | 授权后自动重新发现工具，会话内 |

6. 复核后的补测（`hack/run-review.sh`，约 6 分钟，标签 `fix/…`，证据 `results/review-*`）。在正式运行与复核之后做，用来核对复核指出的几处事实，不替换正式运行的计数：
   - 路径 1 的字面（Claude Code、Gemini CLI 各 2 次）：搜索得到所需范围 → 用户在客户端里重新授权 → 同意页不另勾选。
   - Codex 重新登录时申请里不带新范围、同意页另勾选一个工具集（1 次）。
   - 按 RFC 0001 §6.4 默认写法登记的客户端（`allowedScopes` 为 `mcp:read`、`mcp:toolset:demo.ro-a`，没有 `mcp:write`、没有通配），三个客户端各一次授权与只读调用，再加一次同意页勾选一个允许、一个不允许的工具集。
   - Gemini CLI 的刷新（3 次），授权服务器记录每次出示的刷新令牌的短哈希。
   - 另修了证据的脱敏规则（`hack/sanitize.sh`），对已提交的证据重跑一遍（`hack/resanitize.sh`），内容没有重新生成。

## 5. 结果

证据都在分支的 `spikes/11-mcp-clients/results/`：`summary.txt`（逐测点的事实与逐次结果）、`summary.json`、`events.jsonl.gz`（授权服务器、MCP 端点、模型替身的全部事件，已脱敏）、`refclient.txt`、`run_*.txt`、`extras-*`、`env.txt`；补测在 `review-summary.txt`、`review-events.jsonl.gz`、`review-run.txt`。

### 5.1 T1 预注册 + resource

| 客户端 | 预注册 client_id 写在哪里 | 授权请求带 resource | 令牌请求带 resource | 回调地址 | 首次授权申请的 scope |
|---|---|---|---|---|---|
| Claude Code | `claude mcp add --client-id … --callback-port …` | 14/14 | 14/14 | `http://localhost:<配置的端口>/callback` | `mcp:read mcp:write`，即元数据的 `scopes_supported` 全部，不取 401 质询里的 `mcp:read` |
| Codex CLI | `config.toml` 的 `[mcp_servers.<名>.oauth] client_id`（`codex mcp add --oauth-client-id` 写的是同一处） | 14/14 | 14/14 | `http://127.0.0.1:<随机端口>/callback/<一段固定串>`；用 `codex mcp add` 写的配置时是 `/callback` | 401 质询里的 `mcp:read`；`--scopes` 可指定 |
| Gemini CLI | `settings.json` 的 `mcpServers.<名>.oauth.clientId` | 13/13 | 13/13 | `http://localhost:<随机端口>/oauth/callback` | `mcp:read mcp:write`，同 Claude Code |
| 对照：Go SDK | `PreregisteredClient` | 3/3 | 3/3 | 配置的回环地址 | 质询里的 scope |

- 计数只含正式运行。三个客户端都是公开客户端，全部授权请求都带 PKCE S256，令牌端点不做客户端认证；`resource` 的取值都等于 MCP 端点的规范地址。补测里 18 次授权、18 次授权码换令牌、12 次刷新也都带 `resource`（`review-events.jsonl.gz`）。
- 三个客户端都按 RFC 9728 先取受保护资源元数据，再取授权服务器元数据；都没有尝试动态客户端注册。
- **授予多于申请**（同意页加入了申请之外的工具集）：Claude Code 与 Gemini CLI 在正式运行里各 10 次，都接受并使用这枚令牌（5.5）。Codex 在正式运行里没有出现过（它的 14 次授权都是按 `--scopes` 申请多少就授予多少），补测 `fix/codex/consent`：Codex 申请 `mcp:read mcp:write`，同意页另加 `demo.fix-cx-con`，Codex 接受这枚令牌，新会话里 `tools/list` 含新工具集，模型调用成功（1 次）。所以三个客户端都接受比申请更宽的范围，Codex 只做了 1 次。
- **授予少于申请**：正式运行里没有出现过。被测客户端的 `allowedScopes` 用了通配且含 `mcp:write`，所有授权的被剔除范围都为空。补测按 RFC 默认写法登记（`fix/*/RO`）：

| 客户端 | 申请 | 授予（被剔除） | 之后 | 同意页另勾选 `demo.ro-a`（允许）与 `demo.ro-b`（不允许） |
|---|---|---|---|---|
| Claude Code | `mcp:read mcp:write` | `mcp:read`（`mcp:write`） | 正常重连；`tools/list` 只有 `core.tools.search`、`core.whoami`；`core.whoami` 调用成功；15 秒内没有再次授权 | 授予 `mcp:read`、`demo.ro-a`，剔除 `mcp:write`、`demo.ro-b`；新工具到达模型并调用成功 |
| Gemini CLI | `mcp:read mcp:write` | `mcp:read`（`mcp:write`） | 正常重新发现工具；`tools/list` 只有两个只读内核工具；`core.whoami` 调用成功；15 秒内没有再次授权 | 同 Claude Code |
| Codex CLI | 按质询 `mcp:read`；`--scopes mcp:read,mcp:write` 时 `mcp:read mcp:write` | `mcp:read`（后一次剔除 `mcp:write`） | 两次都登录成功；新会话里 `tools/list` 只有两个只读内核工具，`core.whoami` 调用成功（Codex 每次是新会话，不观察重新授权） | `--scopes mcp:read` 时授予 `mcp:read`、`demo.ro-a`，剔除 `demo.ro-b`；新工具到达模型并调用成功 |

  三个客户端都没有因为授予少于申请而报错或反复重新授权。各只做了一次。复核者在自己的副本上对 Claude Code 与 Gemini CLI 做过同样的检查，结果一致。

### 5.2 T2 协议版本

| 客户端 | 协商到的版本 | 线上特征 | 声明的能力 |
|---|---|---|---|
| Claude Code | 2026-07-28 | `server/discover`，没有 `initialize`；每个请求的 `_meta` 带协议版本、客户端能力与客户端信息；请求头 `Mcp-Protocol-Version: 2026-07-28`；每次连接开一条 `subscriptions/listen`（共 14 条） | elicitation（form、url）、roots、扩展 `io.modelcontextprotocol/tasks` |
| Codex CLI（出厂设置） | 2025-06-18 | 认证前先发一个 GET 探测（请求头版本 2024-11-05）；之后 `initialize` | elicitation（form、url）；TUI 里另带扩展 `openai/elicitation` |
| Codex CLI（开发中开关 `mcp_2026_07_28`） | 2026-07-28 | `server/discover`；不开 `subscriptions/listen`，另开 `mcp_tool_list_changed` 也不开 | 同上 |
| Gemini CLI | 2025-06-18 | HEAD 探测；`initialize`；之后发 GET 想开 SSE 流，Stateless 下得到 405；`initialize` 之后的请求不带 `Mcp-Protocol-Version`，SDK 按 2025-03-26 处理 | 只有 roots，没有 elicitation |
| 对照：Go SDK | 2026-07-28 | `server/discover`、`subscriptions/listen` | elicitation（form）、roots |

Codex 0.169.0 的 `codex features list` 里，`mcp_2026_07_28` 与 `mcp_tool_list_changed` 都标为 under development、默认关闭。

### 5.3 T3 协议内确认

| 客户端 | 情况 | 服务端看到的 | 结果 |
|---|---|---|---|
| Claude Code | 用户勾选后点 Accept | 首次调用回 `input_required`；客户端弹出“MCP server … requests your input”的表单，带 `inputResponses`（accept，`approve: true`）与原样的 `requestState` 重试 | 执行 |
| Claude Code | 用户按 Esc 取消 | 重试带 `action: cancel` | 拒绝，没有执行 |
| Codex（出厂设置） | Codex 先弹自己的“允许运行工具”，选允许 | 协议 2025-06-18 | 服务端拒绝写（旧协议），没有执行 |
| Codex（开关） | 允许运行工具后，表单里选 True | accept，`approve: true`，`requestState` 原样带回 | 执行 |
| Codex（开关） | 表单里选 False | accept，`approve: false` | 拒绝，没有执行 |
| Gemini CLI | — | 没有声明 elicitation，协议按 2025-03-26 | 服务端拒绝写，没有执行 |
| 对照：Go SDK | 确认处理函数返回 accept | 同 Claude Code | 执行 |

- `requestState` 为 79 字节，两个客户端都原样带回，签名校验通过（`events.jsonl.gz` 里的 `mcp_write`）。
- Claude Code 的 `--allowedTools`、Codex 的“允许运行工具”是客户端本地的放行，网关看不到，不是协议内确认。

### 5.4 T4 insufficient_scope 与 T5 未列出的工具名

| 客户端 | T4：已列出、令牌缺范围的工具，服务端回 403 | T5：模型调用 `tools/list` 之外的工具名 |
|---|---|---|
| Claude Code | 提示“needs additional permissions … Re-authenticate now?”；确认后按质询里的 scope（已有 + 所需）重新授权，自动重试一次，成功 | 客户端直接拒绝（No such tool available），服务端收到 0 次 |
| Codex CLI（出厂设置与开关两种） | 调用失败（Transport send error … Insufficient scope），不发起授权 | 客户端直接拒绝（unsupported call），0 次 |
| Gemini CLI | 返回工具错误，不发起授权 | 客户端直接拒绝（Tool … not found），0 次 |
| 对照：Go SDK | 自动增量授权并重试 | 会发给服务端（按名调用），服务端回 403 后增量授权 |

### 5.5 P1 与 P2：扩充工具集

**按 RFC 0003 §11.3 的字面逐个环节核对**（正式运行的事件，补测核对）：

| 客户端 | 路径 1 ②：客户端（或用户在客户端里）发起的授权带新范围 | 路径 1 按字面 | 路径 2 ②：通知送达 | 路径 2 ③：用户在客户端里重新授权、选中新工具集 | 路径 2 按字面 |
|---|---|---|---|---|---|
| Claude Code | 0/5（P2 的 5 次重新授权也一样）。重新授权每次申请同一组 `mcp:read mcp:write mcp:toolset:demo.cc-ins`（上一次增量授权时质询给出的），客户端里没有指定范围的办法。补测 2/2：同意页不另勾选时新令牌下 `tools/list` 只有内核三个工具，模型侧 `tool_not_offered` | 不满足 | 5/5；收到后 11–16 毫秒内用旧令牌重取 `tools/list` | 5/5（同意页加入） | 满足，5/5 |
| Codex CLI | 5/5。用户手工执行 `codex mcp login --scopes`，并且要把已有的范围一起写上，否则以前的工具集会丢 | 满足，5/5 | 0/5（不开订阅流，开发中开关下也不开） | 5/5（`--scopes`） | 不满足：没有触发，用户要从别处得知 |
| Gemini CLI | 0/5（P2 的 5 次也一样）。每次都申请 `mcp:read mcp:write`。补测 2/2：同意页不另勾选时新令牌下没有新工具集，模型侧 `tool_not_offered` | 不满足 | 0/5（Stateless 下没有 GET 流） | 5/5（同意页加入） | 不满足：没有触发 |

- 证据：`events.jsonl.gz` 里 `cc/P1/*`、`gemini/P1/*` 的 `as_authorize`，申请的 `scope` 都不含新工具集，授予里的新工具集全部来自 `consent_extra`；`codex/*` 的 14 次授权 `consent_extra` 都为空。补测见 `review-summary.txt` 的 `fix/*/P1-literal/*`。
- 路径 1 按字面只在 Codex 上成立，路径 2 按字面只在 Claude Code 上成立。没有一个客户端两条路径都成立，也没有一条路径在两个客户端上成立。

**另一条做法：用户在客户端里重新授权，授权服务器在同意页加入未申请的工具集**（README 操作定义下的 P1、P2）。这条做法 RFC 0003 §11.3 里没有，计数只作为它的结果记录：

| 客户端 | 次数 | 新工具到达模型 | 说明 |
|---|---|---|---|
| Claude Code | 10/10（P1 5、P2 5） | 10/10，会话内 | 同意页加入 |
| Gemini CLI | 10/10 | 10/10，会话内 | 同意页加入 |
| Codex CLI | 10/10 靠 `--scopes`；申请里不带、同意页加入：补测 1/1 | 11/11，每次是新会话 | — |

- “满足”= 签发了含该工具集范围的令牌，且这枚令牌（或由它刷新出的令牌）下的 `tools/list` 含该工具集的工具。逐次结果见 `summary.txt` 末尾各段（那里的“满足”按的是 README 的操作定义）。
- 这条做法的前提：授权服务器要能签发比申请更宽的范围；同意页要能列出“已启用、未授予”的工具集；Codex 与 Gemini CLI 收不到通知，用户要从搜索结果或控制台得知该去重新授权。这几点只在原型里模拟过，没有真实同意界面，也没有用第 4 项的候选库测过。
- Claude Code 与 Gemini CLI 的令牌里只剩最近一次勾选的工具集，前几次的不再出现（例如 `gemini/P1/2` 的令牌只有 `demo.gm-p1-2`）。原型的授权服务器不保留同意记录；正式实现若按同意记录补回以前同意过的工具集，就不会丢（推断）。
- RFC 0003 §17 那一点：令牌变了、`tools/list` 跟着变，三个客户端都正常使用新列表，没有报错，也没有用旧的缓存（服务端 `ttlMs` 为 0）。Codex 运行中的会话不会因为在别处重新登录而换用新令牌（探索时观察到一次），所以表里 Codex 的做法是开新会话。

### 5.6 T8、T9、T10

| 测点 | Claude Code | Codex CLI | Gemini CLI |
|---|---|---|---|
| T8：元数据不声明、授权响应不带 `iss` | 完成授权并调用 | 完成授权并调用 | 完成授权并调用 |
| T9：不配 client_id；授权服务器声明支持 CIMD、没有注册端点 | 出示 `https://claude.ai/oauth/claude-code-client-metadata` 作为 client_id（CIMD） | `auto` 与 `cimd` 两种方式都出示 `https://chatgpt.com/oauth/codex/client.json` | 不发授权请求，报“No client ID provided and dynamic registration not supported” |
| T10：访问令牌 20 秒过期 | 5 次刷新，5/5 带 `resource`，都成功 | 7 次，7/7 带 `resource`，都成功 | 4 次，4/4 带 `resource`；其中 1 次 `invalid_grant` |

- T9 里授权服务器不认识这两个 URL，授权都失败；原型没有去抓这两份文档。
- 20 秒短于客户端提前刷新的时间窗，三个客户端在授权刚完成时就几乎每个请求都刷新，这是放大了的条件；正常的 10 分钟有效期下会不会撞上，没有测。
- T10 的 Gemini CLI（正式运行）：换到授权码令牌之后 7–12 毫秒内发了 4 次刷新，前 3 次成功，第 4 次 `invalid_grant: unknown refresh token`；随后 Gemini CLI 断开这个服务器，模型那边一个 MCP 工具都看不到。正式运行的日志没有记录出示的是哪一枚刷新令牌，所以当时写的“同一枚、并发”是推断。
- 补测 `fix/gemini/T10/1–3`（授权服务器记录出示的刷新令牌短哈希）：3/3 复现。每次在换到授权码令牌之后 13–16 毫秒内发 4 次刷新：前 3 次依次出示上一次签出的刷新令牌，都成功；第 4 次出示的与第 3 次是同一枚（`rt_in` 相同），它在 0–1 毫秒前刚被第 3 次轮换掉，是紧挨着的上一代（`rt_in_prev_gen: true`），返回 `invalid_grant`。随后 Gemini CLI 不带令牌发 `tools/list`（401），断开这个服务器，模型侧 `tool_not_offered`。所以“同一枚刷新令牌几乎同时出示两次、第二次是刚轮换掉的上一代”是实测结果；两次请求是否同时在途，从 0–2 毫秒的间隔看几乎可以肯定，但服务端不能直接观察（推断）。

### 5.7 附加测点与其他观察

**布尔子 schema**（`results/extras-summary.txt`，不进判定）。官方 Go SDK 把 Go 的 `any` 字段推断成 JSON Schema 的 `true`。一个工具的输出 schema 里有它时：

| 客户端 | 结果 |
|---|---|
| Gemini CLI 0.68.0 | 整个 `tools/list` 被拒，模型那边一个 MCP 工具都没有（探索时的报错：`Error discovering tools from lab: … outputSchema … Invalid input`） |
| Claude Code、Codex CLI | 正常列出并调用 |

Gemini CLI 0.68.0 内置的 MCP TypeScript SDK，`LATEST_PROTOCOL_VERSION` 为 2025-06-18。

**工具名的映射**：

| 客户端 | MCP 工具 `core.tools.search` 在模型那边的名字 | 其他 |
|---|---|---|
| Claude Code | `mcp__<服务器名>__core_tools_search`（`.` 换成 `_`） | MCP 工具默认不放进工具数组，只在提示里列出名字，模型先调 `ToolSearch` 取定义 |
| Codex CLI | 命名空间 `mcp__<服务器名>` 下的 `core_tools_search` | 工具结果前加执行耗时 |
| Gemini CLI | `mcp_<服务器名>_core.tools.search`（保留 `.`） | 工具结果包在 `<untrusted_context>` 里交给模型 |

**其他**：

- Claude Code 在授权前后会去取授权服务器源上的 `/.well-known/oauth-protected-resource`（404），不影响授权。
- Codex 会在 `CODEX_HOME` 下复制一份自己的二进制并常驻后台（app-server-daemon）；测试脚本在开始与结束时清掉。

### 5.8 判定

| 判定标准 | 判定 | 依据 |
|---|---|---|
| 进入受支持清单：能用预注册的 client_id 完成 OAuth 授权并带 resource 参数 | 满足：Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0 三个都进清单 | 5.1：授权 41/41、令牌 41/41 带 `resource`，刷新 16/16 带 `resource`（正式运行） |
| 不支持协议内确认的客户端在本端点只读 | 满足 | 5.3：Codex（出厂设置）与 Gemini CLI 的写调用都被服务端拒绝，没有执行；支持的只有 Claude Code 与开了开关的 Codex |
| CIMD：能用预注册的客户端不足两个，且这些客户端支持 CIMD，才补 | 条件不成立，不补 | 三个都能用预注册；另见 5.6 T9：Claude Code 与 Codex 支持 CIMD，Gemini CLI 不支持 |
| RFC 9207：受支持清单里有客户端要求它，才自己补 | 没有客户端要求 | 5.6 T8：三个客户端在不带 `iss` 时都完成授权；带 `iss`（其余测点）时也都正常 |
| RFC 0003 §11.3：至少两个受支持客户端上，路径 1 与路径 2 各 5 次，每次完成授权并在新令牌下拿到含新工具集的 `tools/list`，取 A；否则取 B | 不满足，按标准取 B | 5.5：按字面，路径 1 只有 Codex 满足（5/5，用户手工给 `--scopes`），路径 2 只有 Claude Code 满足（5/5）；Claude Code、Gemini CLI 的路径 1 与 Codex、Gemini CLI 的路径 2 都缺了触发环节。“用户重新授权、同意页加入范围”这条 RFC 里没有的做法三个客户端都走得通，不计入本条 |
| 单独测点：客户端会不会调用 `tools/list` 之外的工具名 | 三个都不会 | 5.4 T5：服务端各收到 0 次 |

## 6. 结论

- 受支持客户端清单：Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0。清单不少于两个，11.1 第 11 项“结论为另一选项时的影响”里阶段一出口第 3 条的改写不需要做。
- 预注册够用。CIMD 不补；没有客户端要求 RFC 9207（第 4 项选的库原生支持，按 RFC 0001 §6.4 打开即可，打开后三个客户端都正常）。
- 外部客户端能否写：Claude Code 能（2026-07-28 的 MRTR 表单，拒绝与取消都不执行）；Codex 出厂设置下不能（协商到 2025-06-18），打开开发中的开关后能；Gemini CLI 不能（2025-06-18，没有 elicitation）。不能的两个在本端点只读，由服务端强制。
- 工具集范围：**按事先定下的判定标准取 B**，RFC 0001 §6.4 的工具集范围一项按 RFC 0003 §17 撤回。
  - 依据：两条路径按字面各只在一个客户端上成立（5.5）。原因都在客户端一侧：Claude Code 与 Gemini CLI 重新授权时只申请固定的一组范围，搜索结果给出的范围进不了申请；Codex 能带上新范围，但要用户手工写全；通知只有 Claude Code 收得到。
  - 这条结论是“A 的两条路径不成立”，不是“B 已验证可用”：B 的 `matr.tools.call` 没有实现、没有测。B 的通用调用工具是已列出的工具，T5 的“客户端不调用未列出的工具名”不影响它（推断）。B 依赖服务端的协议内确认，而外部客户端里本来只有 Claude Code 能写，这一点与上一条结论一致（推断）。
  - A 还能成立的唯一做法：用户在客户端里重新授权，授权服务器在同意页签发未申请的工具集范围。三个客户端都走得通（Claude Code、Gemini CLI 各 10/10；Codex 靠 `--scopes` 10/10，申请里不带、同意页加入的补测 1/1）。要采用它，须由 E、A 线改 RFC 0003 §11.3 的路径定义与判定标准，并接受这些前提：① 第 4 项所选的库允许在同意时授予申请之外的范围，并在令牌响应里返回实际授予的范围（本项只在原型里模拟，没有用真实的库与同意界面测过）；② 重新授权时按同意记录补回以前同意过的工具集；③ Codex 与 Gemini CLI 收不到通知，用户要从搜索结果或控制台得知该去重新授权。是否这样改，由 E、A 线裁定，本项不替它选。
  - 附带的事实：没有客户端会调用未列出的工具名，所以 A 下 `insufficient_scope` 增量授权只对“已列出、缺范围”的工具可达，且只有 Claude Code 会自动走。
- 把握：中。原因：
  - 工具集一项：按标准取 B 依据的是客户端申请里有没有新范围、通知有没有送达，事实清楚，把握高；但 B 本身没有测，改路径后取 A 的前提没有在真实的库与同意界面上测过，把握低。
  - 模型是替身，真实模型会不会先搜索、会不会提示用户去重新授权，没有测。
  - 每个客户端只测了一个版本；三个都在快速迭代，Codex 的 2026-07-28 支持还在开发中开关后面。
  - VS Code、Cursor 没有测（第 8 节）。
- 受环境限制的部分：Codex TUI 里的 `/mcp login` 会调用系统浏览器，没有测，Codex 的重新授权只测了 `codex mcp login --no-browser`；VS Code 只有图形界面的授权流程，本机没有可用的图形界面自动化。

## 7. 对设计的影响（建议，未改文档）

按判定标准（取 B）与其余结论：

| 文档 | 章节 | 建议 |
|---|---|---|
| 总体设计 | 4.2 身份与凭据（“CIMD 与 RFC 9207 是否补做，取决于 11.1 第 11 项”一句） | 写定：11.1 第 11 项结论为预注册够用（三个主流客户端），CIMD 不补；没有客户端要求 RFC 9207，所选库原生支持即打开。补一句理由：不配 client_id 时 Claude Code 与 Codex 出示的是厂商托管在公网上的 CIMD 地址，离线环境取不到（推断，未测抓取） |
| 总体设计 | 4.9 A“协议” | “保留对上一版规范客户端的协商兼容……协商到上一版规范的客户端在本端点只读”改为“协商到 2026-07-28 之前任一版本的客户端只读”。实测主流客户端里有协商到 2025-06-18 的（Codex 出厂设置、Gemini CLI），也有之后的请求不带 `Mcp-Protocol-Version` 的（Gemini CLI，SDK 按 2025-03-26 处理）；兼容测试要覆盖这两种 |
| 总体设计 | 4.9 A“写操作的护栏分层”第 2 层 | “哪些客户端支持协议内确认，见 11.1 第 11 项”后补实测结果：Claude Code 2.1.325 支持；Codex 0.169.0 出厂设置不支持、开发中开关 `mcp_2026_07_28` 打开后支持；Gemini CLI 0.68.0 不支持。并写明客户端自带的工具放行（Claude Code 的允许清单、Codex 的“允许运行工具”）网关看不到，不算“人的确认” |
| 总体设计 | 4.9 A“工具预算” | 按验证 11 的判定标准取 B（目录搜索加按名调用）。补两条实测约束：主流客户端不调用未列出的工具名；工具列表变化的通知目前只有 Claude Code 收得到。若 E、A 线改路径保留 A，见下一张表 |
| 总体设计 | 7.5 MCP 行 | 备注补“受支持客户端（2026-11）：Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0；其中按 2026-07-28 协商的只有 Claude Code” |
| 总体设计 | 11.1 第 4 项“事先定下的判定标准” | 补一条（不论 A、B）：所选的库能按 `allowedScopes` 与同意结果签发少于申请的范围、不报错，并在令牌响应的 `scope` 里返回实际授予的范围。理由：Claude Code 与 Gemini CLI 首次授权就申请 `mcp:write`（Codex 给了 `--scopes` 时也会），RFC 默认配置下要剔除（5.1 补测：三个客户端都接受只读令牌，各 1 次） |
| RFC 0001 | §6.4 Q24 | 两行改为结论：RFC 9207 由库原生打开，没有客户端要求；CIMD 不做（验证 11） |
| RFC 0001 | §6.4 权限范围与工具集范围的规则 | 按 §16 验证 11 与 RFC 0003 §17：结论为 B，撤回 `mcp:toolset:<扩展名>.<工具集名>` 一类范围及其规则（除非 E、A 线改路径保留 A） |
| RFC 0001 | §6.4（新增一条，接入） | 客户端申请的范围来源不同：Claude Code 与 Gemini CLI 首次授权申请 `scopes_supported` 的全部（含 `mcp:write`），Codex 按 401 质询。授权服务器对超出 `allowedScopes` 的申请按交集签发，不报错：补测里三个客户端拿到少于申请的令牌后都正常使用（5.1）；报错会怎样没有测。受保护资源元数据的 `scopes_supported` 只列 `mcp:read`、`mcp:write` |
| RFC 0001 | §6.4（新增一条，回调地址） | 回环回调要同时接受 `localhost` 与 `127.0.0.1`、任意端口（Codex、Gemini CLI 每次随机端口）；回调路径因客户端而异（Claude Code `/callback`，Gemini CLI `/oauth/callback`，Codex 取决于配置），预注册时按客户端登记路径。接入文档逐个写出三个客户端配置 client_id 的位置（5.1 表） |
| RFC 0001 | §8.2 刷新令牌的判定 | 要容得下“同一枚刷新令牌几乎同时出示两次”：Gemini CLI 每次都这样做（5.6 补测 3/3，第二次出示的是 0–1 毫秒前刚轮换掉的上一代），第二次被拒后随即断开这个服务器。按 §8.2 现在的表，这种出示“只拒绝、不撤销”，不会误删整族，但 Gemini CLI 照样断开。建议：上一代在很短的宽限期内（例如 2 秒，初值）再次出示时不拒绝。可选的做法有两种，各有代价：返回与当前一代相同的结果（§8.2 只存哈希，要另存密文）；或签发同一族的新一代（同一族会分叉）。取哪种由 A 线定 |
| RFC 0001 | §16 验证 4（本文追加） | 两条判据（不论 A、B）：① “并发刷新恰好 1 次成功且正常重试不误撤销”与 Gemini CLI 的行为相抵，建议改为“并发刷新不误撤销，且两次出示都拿到可用的令牌”，并把“同一枚、间隔 0–2 毫秒、第二次是刚轮换掉的上一代”列为必测的情形；② 同上“签发少于申请的范围、在令牌响应里返回实际范围” |
| RFC 0001 | §12.4 | 句柄的位置写定：`CallToolResult` 的 `requestState`，确认结果在重试的 `inputResponses`；Claude Code 与 Codex（开关）都原样带回（5.3）。与验证 6 的结论一致 |
| RFC 0001 | §16 验证 11 | 写入被测名单与版本（Claude Code 2.1.325、Codex CLI 0.169.0、Gemini CLI 0.68.0）与结论；“不足两个”不成立；工具集范围按判定标准取 B |
| RFC 0003 | §11.1 声明格式 | 补两条校验：① `inputSchema`、`outputSchema`（含内核工具）不允许布尔子 schema，控制器拒绝；Go 代码里不要用 `any` 字段直接生成 schema。理由：Gemini CLI 0.68.0 会因一个工具拒掉整个 `tools/list`（5.7）。② 工具名把 `.` 换成 `_` 之后仍须唯一：Claude Code 与 Codex 都这样换（5.7），只差 `.` 与 `_` 的两个名字会撞（推断，未测撞名本身） |
| RFC 0003 | §11.3 启用与发现 | 按判定标准取 B，第二级写成 B。记下 A 被否的原因：路径 1 的“客户端据此发起带新范围的授权”只有 Codex 能做（用户手工 `--scopes`），Claude Code 与 Gemini CLI 重新授权只申请固定的一组范围；路径 2 的通知只有 Claude Code 收到。B 的 `matr.tools.call` 要另行验证（本项没有测） |
| RFC 0003 | §17 验证 11 | 记入结论（B）与附加测点的结果：三个客户端都不调用未列出的工具名；令牌变化后三个客户端都正常使用新的工具列表（Codex 要新会话） |

若 E、A 线改 RFC 0003 §11.3 的路径、保留 A（本项不作此建议，只列出需要的改动）：

| 文档 | 章节 | 需要的改动 |
|---|---|---|
| RFC 0003 | §11.3 | 两条路径改为一条：用户在客户端里重新授权，同意页列出“已启用、未授予”的工具集供勾选，授权服务器签发申请之外的范围；搜索结果与控制台提示用户去重新授权（Codex、Gemini CLI 收不到通知）。判定标准相应改写并重新验证（要用真实的同意界面与第 4 项选定的库） |
| 总体设计 | 11.1 第 4 项、RFC 0001 §16 验证 4 | 增加判据：所选的库允许在同意时授予申请之外的范围，并在令牌响应里返回实际授予的范围。取 A 以此为前提 |
| RFC 0001 | §6.4 用户同意、§8.2 同意记录 | 重新授权时按同意记录补回用户以前同意过、仍启用的工具集范围。理由：Claude Code 与 Gemini CLI 重新授权时只申请固定的一组范围，不补回的话每勾选一个新工具集就丢掉以前的（5.5）。这与“新启用的工具集不因用户以前同意过就自动进入”不冲突：补回的只是以前明确同意过的 |
| RFC 0001 | §6.4 工具集范围的规则 | “令牌缺少某个工具集的范围时……客户端据此做增量授权”补一句：未授予的工具集不在 `tools/list` 里，三个客户端都不会调用未列出的工具名，所以这条质询实际不会被触发。另一个做法未测、只作推断：给一个已列出的“申请工具集”工具，调用时回 403 `insufficient_scope`，Claude Code 会据此自动增量授权（5.4 T4 的行为）；Codex 与 Gemini CLI 不会 |

## 8. 局限与没有覆盖的部分

- 只测了三个 CLI 客户端各一个版本。VS Code（本机装的是 1.139.0，当时的最新版是 1.146.0）与 Cursor 没有测：VS Code 的授权要在图形界面里点选，工具调用还要登录 Copilot，本机没有可用的图形界面自动化；Cursor 没有安装。
- 模型是替身，按脚本调用工具。真实模型在搜索之后会怎样做、会不会调用写工具，没有测。
- 授权服务器是原型的最小实现，同意页自动通过；没有用第 4 项选定的库，也没有真实的同意界面。“同意页加入申请之外的范围”只由管理接口模拟。授权服务器拒绝多余 scope（报错而不是按交集签发）时客户端会怎样，没有测。
- 正式运行的 `allowedScopes` 用了工具集通配且含 `mcp:write`，与 RFC 0001 §6.4 不同；按 RFC 默认写法的情形只在补测里各做了一次。
- 候选 B（`matr.tools.call`）没有实现、没有测。
- P1、P2 的操作定义写于探索之后，偏离了 RFC 的字面（第 2 节）；判定已改按字面，但正式运行没有按字面各做 5 次：路径 1 的字面在 Claude Code、Gemini CLI 上只在补测里各做了 2 次（正式运行里申请不带新范围的事实各 10 次）。
- Codex 只测了 `codex mcp login --no-browser` 这一条授权入口；TUI 里的 `/mcp login` 与 `codex mcp add` 的自动登录会调用系统浏览器，正式运行没有用。“运行中的 Codex 会话不换用新令牌”只在探索时观察到一次。
- Codex 的“开发中开关”只测了 `mcp_2026_07_28` 与 `mcp_tool_list_changed` 两个，结果不代表它们正式发布后的行为。
- T9 只记录了客户端出示的 client_id，没有让授权服务器去抓 CIMD 文档（本机测试，且离线环境本来就抓不到）。
- T10 用 20 秒的访问令牌，比正常的 10 分钟短得多；Gemini CLI 的并发刷新在正常有效期下出现的频率没有测。
- 没有测 `iss` 不匹配时客户端会不会拒绝（RFC 9207 的校验本身）。
- 没有测 2025-11-25 协议：三个客户端都没有协商到这个版本。
- 只在 Mac 上测；Linux、Windows 上客户端的令牌存储与浏览器调用方式不同（例如 Claude Code 在 Linux 上存文件），没有测。
- 每个测点除 P1、P2 外只做了一次（T3 的批准与拒绝各一次）；补测各项做 1–3 次。试运行的结果没有归档。

## 9. 复现方法

```sh
git switch spike/11-mcp-clients
cd spikes/11-mcp-clients
export V=<实验目录> GOPROXY=https://goproxy.cn,direct GOFLAGS=-mod=mod GOWORK=off
# 按 README.md“运行”一节，用 pnpm 把三个客户端装进 $V/clients/ 并在 $V/bin/ 建链接
hack/run-all.sh      # 约 11 分钟；证据写进 results/
hack/run-extras.sh   # 附加测点，约 2 分钟
hack/run-review.sh   # 复核后的补测，约 6 分钟；证据写进 results/review-*
```

- 只用本机回环地址，不需要验证服务器、kind 与虚拟机；没有常驻进程留下（Codex 的后台进程由脚本清掉）。
- 每个客户端的配置目录与 HOME 都在 `$V` 下，每次运行重建；本机的客户端配置、钥匙串与浏览器不受影响（Codex 的登录一律用 `--no-browser`）。
- 证据的脱敏规则在 `hack/sanitize.sh`，各运行脚本最后用 `leakcheck` 检查输出里没有用户名与本机路径。
- 测点的做法与操作定义见 `README.md`；单个客户端可单独运行：先启动 `$V/bin/lab -log $V/run/events.jsonl`，再运行 `python3 hack/run_cc.py $V $PWD`（`run_codex.py`、`run_gemini.py` 同理；补测为 `python3 hack/run_review.py $V $PWD cc`），`ITER` 环境变量控制路径的次数。
