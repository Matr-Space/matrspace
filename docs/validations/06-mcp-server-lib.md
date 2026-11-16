# 限时验证 06：kubernetes-mcp-server 作为库复用

| | |
|---|---|
| 对应 | 总体设计 11.1 第 6 项（E 线） |
| 相关章节 | 总体设计 4.1 硬约束 2、4.9 A“工具层不自研”、7.5 的 MCP 行与 Helm 行、第 8 节第 18 条；RFC 0001 §5.2 第 2 点、§12.3、§12.4、§15、§16 |
| 日期 | 2026-11-15（第 2 版：处理独立复核的 5 条意见 r06-01 至 r06-05） |
| 分支 | `spike/06-mcp-server-lib`。第 1 版提交 2c34d13、a2e2804、67491ca；复核后提交 223f1a7（修复）、7bfb78d（补用例、重跑证据）、7c14b15（新反例在第 1 版代码上的结果）。原型在 `spikes/06-mcp-server-lib/` |
| 结论 | 三问都成立：接法 B 原本即成立；接法 A 在修复复核发现的两处缺陷后成立。按判定标准落在“整体复用”一支，不退到部分复用或自研。判定标准不区分是否连上游的 MCP 服务端一起用；建议取接法 B（只取上游工具实现与 Kubernetes 客户端层，MCP 服务端用官方 Go SDK 自建）。把握：中 |
| 与第 1 版的差别 | 第 1 版的“③ 在接法 A 下成立，取整体复用（接法 A）”不成立：复核在 A0、A 上找到两处可绕过适配层确认的缺陷，本版已复现（5.3）。第 1 版把“整体复用”等同于接法 A，是作者自定的对应，设计没有写，本版撤回（第 2 节、第 6 节） |

## 1. 要回答的问题

照录总体设计 11.1 第 6 项：

- 要回答的问题：据此决定复用、部分复用还是自研。
  - ① provider 接口能否按请求注入身份。
  - ② 工具集能否在 Go SDK 的 Stateless 模式下使用。
  - ③ 能否关闭上游确认规则、由适配层强制回落为拒绝。

RFC 0001 §12.4 另有一处留给本项：“句柄在协议里放在哪个字段带回，以规范与官方 Go SDK 的做法为准，在验证 6、验证 11 的实测里确认。”本报告第 5.5 节只给出 Go SDK 一侧的实测，不进判定。

## 2. 事先定下的判定标准

照录总体设计 11.1 第 6 项“事先定下的判定标准”：

- 三问都成立才整体复用。
- ① 不成立即自研（被模拟的身份必须取自请求上下文，4.1）。
- ① 成立，而 ②、③ 有任一不成立时部分复用，只取工具实现。

RFC 一侧：

- RFC 0001 §16 只列验证 4、5、11 与 V-K1，没有第 6 项的条目。
- RFC 0001 §5.2 第 2 点：“复用 `kubernetes-mcp-server` 时，它的 provider 接口必须能按请求注入身份，否则不复用（验证 6 的既定标准）。”与 ① 一致，没有更细的标准。

**两种接法**。原型做了两种接法，下表是作者的操作性定义，不是设计写定的：

| 接法 | 做法 |
|---|---|
| A：上游服务端 | 上游 `pkg/mcp.Server` 原样使用，换上自己的 provider；适配层只能放在 HTTP 层（`Shim`）。不带确认层、不裁剪 `tools/list` 时记为 A0 |
| B：只取工具实现 | 只取上游 core 工具集的工具定义与 handler，以及上游 `pkg/kubernetes` 的客户端层；SDK 服务端、注册、确认、`tools/list` 裁剪自己做 |

两种接法都不用上游的确认规则与认证模式（总体设计 4.9 A）。

**设计文本里的不一致，如实记录**（复核 r06-03）：

- 11.1 的标准用“整体复用”与“部分复用，只取工具实现”区分两支，影响一栏写“部分复用时只沿用上游的工具实现，其余部分由 E 线自己实现”。照这个写法，B 的形态接近“部分复用”。
- 4.9 A 把待验证的方案本身写成“复用范围：只复用其工具实现，不使用其确认规则与认证模式”；第 8 节第 18 条的选定项写“作为库复用，只用其工具实现”。照这个写法，B 正是被验证的方案。
- 设计没有定义“整体复用”是否包括上游的 MCP 服务端。第 1 版报告把 A 记为整体复用、B 记为部分复用，并据此得出“取 A”，这一对应没有依据，本版撤回。本版按 11.1 的写法判定三问，A 与 B 的取舍放在判定之外（第 6 节）。

## 3. 环境与版本

| 组件 | 版本 | 来源 |
|---|---|---|
| containers/kubernetes-mcp-server | v0.1.3（Apache-2.0） | Go 模块代理 goproxy.cn；go.sum `h1:HVUsDIiNXQWlbIoj8qUWxHLHOmCX49bXkb6WBwdGT4c=` |
| modelcontextprotocol/go-sdk | v1.8.0（上游 go.mod 要求的版本） | 同上；go.sum `h1:KIvahhYqwtbeniWVPs3TcXEA7b8jEtwfBpOTAI+Urx4=` |
| segmentio/encoding | v0.5.4（SDK 的 JSON 解码器；修复后 Shim 直接引用，版本由 SDK 决定） | 同上 |
| Go | 本机工具链 1.26.1，根 go.mod 写 `go 1.26.0`。上游 go.mod 写 `go 1.26.10`，原型 module 随之要求 1.26.10，go 命令按 `GOTOOLCHAIN=auto` 切到 go1.26.10 运行 | 工具链经 Go 模块代理取得，模块缓存里已有 |
| k8s.io/client-go、apimachinery、api、apiserver | v0.37.2（上游要求 v0.37.1，最小版本选择取根 module 的 v0.37.2）。修复后的 `writeGate` 用 `k8s.io/apiserver` 的 `RequestInfoFactory` | Go 模块代理 |
| envtest | kube-apiserver v1.37.0、etcd 3.7.0，darwin/arm64 | 仓库根目录 `bin/k8s/` 下已有的 envtest 资产 |
| 脚手架 | `internal/gateway/identity`、`internal/assertion`、`internal/tunnel/tunneltest` | 本分支，只引用，没有修改 |

环境因素：

- 全部在 Mac 上运行，没有用验证服务器、kind 与虚拟机，所以没有嵌套虚拟化与镜像站方面的因素；Go 依赖经 goproxy.cn。
- envtest 只有 kube-apiserver 与 etcd，没有 kubelet、kube-controller-manager、调度器与 metrics-server。受影响的是依赖 kubelet 与指标的工具（5.2），以及聚合角色（`view` 没有规则，原型平铺写出所需的读规则）。Deployment 没有控制器，`resources_scale` 只核对 `spec.replicas`。
- 两套 envtest 分别充当 hub 与成员集群 member-1。隧道用脚手架的内存实现 `tunneltest`；成员集群的 agent 用原型里的替身 `agentstub`。
- 网关多副本用两个 handler 按 HTTP 请求轮转模拟，没有会话亲和。

## 4. 做了什么

1. 读上游 v0.1.3 与 SDK v1.8.0 的源码，确定挂点：
   - 上游 `pkg/kubernetes.Provider` 是可替换的接口，每次 `tools/call` 以该调用的上下文调用一次 `GetDerivedKubernetes(ctx, target)`；`target` 取自上游自己解析的参数 `cluster`，不是字符串时用默认目标。导出的 `kubernetes.NewKubernetes(ctx, cfg, clientCmd, restConfig)` 能用任意 `rest.Config` 建客户端。
   - 上游 `pkg/mcp.Server` 不导出底层的 SDK Server，没有加接收中间件或改 `ServerOptions` 的方法；`ServeHTTP()` 返回 SDK 的 `StreamableHTTPHandler`。
   - 上游确认规则（工具级与 Kubernetes 级）经 `session.Elicit` 由服务端向客户端发请求；SDK 在 Stateless 模式下拒绝服务端发起的请求。
   - SDK 在 Stateless 模式下为每个 HTTP 请求建一个临时会话，工具 handler 的上下文来自这次 HTTP 请求；2026-07-28 的请求从 `_meta` 取协议版本与客户端能力。
   - SDK 的 JSON 解码用 segmentio/encoding 并打开 `DontMatchCaseInsensitiveStructFields`（字段名大小写敏感）；用 `Decoder` 解码，只读第一个值，不检查尾随数据。
2. 共用的 `adapter.Provider`（`adapter/provider.go`）：
   - 身份只取自 `identity.From(ctx)`（脚手架的已认证主体，构造函数不导出）；没有身份或通道不是 mcp 即拒绝。上游放进上下文的客户端 `Authorization` 头不读。
   - hub 路径：以 mcp impersonator 自己的证书访问 hub 的 kube-apiserver，用户、UID、组与附加信息（通道、凭据类别、路径、权限范围、MCP 客户端、工具）经 `Impersonate-*` 注入。
   - 成员路径：经 `tunnel.Dialer` 拨到 agent 的 `/k8s`，每个下游 HTTP 请求签一枚带请求绑定的断言（`adapter/assertion.go`，原型用 HMAC，不是 RFC 0001 §6.6 的签名实现）。`agentstub` 校验后以 agent 证书加 `Impersonate-*` 转发。
   - 复核后新增：适配层把它看到的调用（工具名、目标集群）写进上下文，`GetDerivedKubernetes` 核对上游要取的目标与之一致，不一致即拒绝。这是 Provider 唯一能核对“上游实际执行的调用”的地方，工具名与其余参数它看不到。
3. `writeGate`（`adapter/writegate.go`）：按实际发出的 HTTP 请求判断，不看上游自报的注解。没有适配层确认标记的写请求在发出前拒绝；exec、attach、portforward、pods/services/nodes 的 proxy、ServiceAccount 的 token 一律拒绝。复核后改为：
   - 用 kube-apiserver 自己的 `RequestInfoFactory` 解析（与 apiserver 鉴权时同一个解析器），不再按路径后缀判断；
   - 免确认的只有集合路径上对 `authorization.k8s.io` 的 `selfsubjectaccessreviews`、`selfsubjectrulesreviews` 与 `authentication.k8s.io` 的 `selfsubjectreviews` 的 POST，以及全部 `dryRun` 取值都为 `All` 的请求；
   - GET、HEAD 以外的方法一律按写处理；请求路径不在目标的 API 前缀（成员路径为 `/k8s`）之下时，读写都拒绝。
4. 适配层的确认（`adapter/confirm.go`）：用 2026-07-28 的多轮往返（MRTR，SEP-2322）。第一次调用返回 `input_required` 与签名的 `requestState`（绑定主体、客户端、工具、参数摘要、到期时间）；客户端完成 elicitation 后带回 `inputResponses` 与原样的状态。令牌没有写范围、旧协议、没有声明 elicitation、状态不符、用户没有接受，一律拒绝。复核后：参数先严格解析并规范化（重复键、参数名只差大小写的拒绝），摘要与给用户看的提示都用规范化后的参数。
5. 两种接法：
   - A（`whole/whole.go` + `adapter/shim.go`）：上游 `pkg/mcp.Server` + `Provider`，外面是网关的认证过滤器与 `Shim`。`Shim` 在 SDK 之前处理 JSON-RPC：对写工具调用 `Confirmer`，需要确认时自己写 `input_required` 响应（补 `resultType`）；`tools/list` 缓冲响应后按权限范围删写工具、把 `cacheScope` 改为 private。复核后新增 `adapter/canonical.go`：每个 POST 先严格解析（任何对象里有重复键、信封与 params 与 `_meta` 与参数顶层里有只差大小写的键、与协议字段只差大小写的键、批量、尾随数据，一律 400），再重新编码成规范字节，交给上游的只有这份字节；`Shim` 自己解析规范字节时用与 SDK 相同的解码器与选项。`tools/list` 的结果改写不了时返回 502，不放行原文。
   - B（`adapter/own.go`）：自建 SDK Server（Stateless），只取 core 工具集的工具定义与 handler；确认在工具 handler 里，`tools/list` 在接收中间件里裁剪，`SetCacheable` 设为 private。B 只有 SDK 一个解析器。
6. e2e（`e2e/`）：两套 envtest 上建 RBAC 与对象，4 个平台用户（alice、bob、carol、dave，各自的组与权限范围不同），6 个端点：A、B（各两个副本轮转）、A0、对照组 U 与 UD（打开上游确认规则、去掉 `writeGate`，回落分别为上游默认 allow 与 deny）、对照组 S（上游有状态模式）。用官方 Go SDK v1.8.0 的客户端调用，协议取 2026-07-28 与 2025-11-25；非规范请求体用原始 HTTP 请求构造。
7. 复核后补的 e2e（`e2e/q3_review_test.go`）：名字恰好是 `selfsubject*reviews` 的 Pod 的写（r06-01）；复核的 (a)–(d) 四种请求体与另外 4 种变体，加 3 条规范请求的对照（r06-02）；`pods_run`、`resources_create_or_update`（新建与修改）、`resources_scale` 在确认前后（r06-04）；全部用例结束后 Provider 目标核对的计数。
8. 复现复核结论：把复核的探针测试（不入分支）放到第 1 版代码（67491ca）上跑一次，输出存为 `results/review-repro-before-fix.txt`。再把第 7 步的 `TestQ3SelfReviewNames` 与 `TestQ3NonCanonicalBodies` 放到 67491ca 的副本上跑一次，确认这些反例能抓到第 1 版的缺陷，输出存为 `results/regression-on-first-version.txt`。
9. 单元测试（`adapter/*_test.go`）：`writeGate` 38 种请求分类；`Confirmer` 1 种通过、13 种拒绝；`Shim` 14 种非规范请求体、3 种规范请求的转发、确认提示、6 种 `tools/list` 改写；Provider 目标核对 6 种。
10. 依赖测量（`hack/deps.sh`）：在“上游库加进根 go.mod”的版本选择下比较 module 数、被抬高的版本、根 module 能否编译与测试，以及三个只用于链接的程序（`hack/size/`）的包数与二进制大小。

## 5. 结果

证据都在分支的 `spikes/06-mcp-server-lib/results/`：`e2e-summary.txt`（17 个用例、含子用例共 127 项，全部 PASS）、`q*.txt`、`hub-audit-impersonator.jsonl.gz`、`unit.txt`（7 个单元测试全部 PASS）、`deps.txt`、`env.txt`；`review-repro-before-fix.txt` 与 `regression-on-first-version.txt` 是第 1 版代码上的结果。以下数字取自复核后最后一次运行。

### 5.1 ① provider 接口能否按请求注入身份：满足

| 检查 | 结果 | 证据 |
|---|---|---|
| 同一工具由不同用户调用，到达 apiserver 的是调用者本人 | A、B 各 9 个用例，全部与预期一致。例如 bob 列 team-a 的 Pod 得到 `User "matr:user:bob" cannot list resource "pods"`；bob 在 hub 上能读 `hub-cm`，alice 不能 | `q1-identity.txt` |
| 并发交错 | 2 轮，每轮 400 次、32 并发、A 与 B 各半：不一致 0 次；每轮新建派生客户端 400 个；goroutine 30 → 84 → 84，第二轮不再增长 | `q1-concurrency.txt` |
| 每个下游请求都带被模拟的身份 | 成员 agent 收到 2144 个请求，断言缺失或校验失败 0 个，带 `Authorization` 头 0 个；hub 审计里 impersonator 发出 1036 个请求，没有 `impersonatedUser` 的 0 个 | `q1-every-request.txt`、`hub-audit-impersonator.jsonl.gz` |
| 附加信息到达 hub 审计 | 样例：`"extra":{"matrspace.com/channel":["mcp"],"matrspace.com/mcp-tool":["resources_list"],"matrspace.com/path":["hub"],…}` | `q1-every-request.txt` |
| 冒充无效 | 工具参数带 `user`、`as`、`impersonate`，请求头带 `Impersonate-User` 与 cluster-admin 的 `Kubernetes-Authorization`：仍以 alice 执行。没有平台令牌：401。上下文没有身份：`GetDerivedKubernetes` 返回错误 | `q1-spoofing.txt` |
| 上游要取的目标与适配层看到的一致 | 全部用例结束时，共用 Provider 建了 934 个派生客户端，目标不一致 0 次；单元测试里不一致的 2 种情况都被拒绝 | `q3-negative.txt` 末行、`unit.txt` |

前提是 Stateless 模式。对照组 S（上游 `stateless=false`，2025-11-25）：同一会话里第二次调用换成 bob 的令牌，仍以 alice 执行；这两次调用 agent 收到的 8 个请求主体都是 alice，`mcp-tool` 都是空串（`q1-stateful.txt`）。原因按 SDK 源码：有状态模式下工具 handler 的上下文来自建立会话的那个请求，之后每个 HTTP 请求放进上下文的值到不了 handler。

复核的缺陷 r06-02 在第 1 版的 A 上也影响审计：`mcp-tool` 附加信息可以与实际执行的工具不同（5.3）。这不改变“被模拟的身份是调用者本人”，所以不改 ① 的判定。

### 5.2 ② 工具集能否在 Go SDK 的 Stateless 模式下使用：满足（core 工具集）

| 检查 | 结果 | 证据 |
|---|---|---|
| 线上特征 | `server/discover` 200、没有 `Mcp-Session-Id`；不经握手直接 `tools/call` 成功；GET 405 | `q2-stateless.txt` |
| 新旧协议客户端 | 2026-07-28 与 2025-11-25 在 A、B 上都能列出并调用 | 同上 |
| 副本轮转 | 相邻请求交给不同副本，两个副本都收到请求（8/8、9/8），全部成功；全部用例里客户端看到的 `Mcp-Session-Id` 0 个 | 同上 |
| 14 个读工具逐个调用（dave，有读权限） | 成功 9 个；返回工具错误 5 个，原因都与会话无关（下表） | 同上 |
| 6 个写工具（复核 r06-04 后补齐） | `resources_delete`、`pods_delete`、`pods_run`、`resources_create_or_update`（新建与修改各一次）、`resources_scale`：A、B 上确认 1 次后执行，第一次调用与重试可落在不同副本；`pods_exec` 按内核不变量拒绝（5.3） | `q3-confirm.txt`、`q3-write-tools.txt` |

读工具里出错的 5 个：

| 工具 | 结果 | 原因 |
|---|---|---|
| `nodes_log`、`nodes_stats_summary` | 被适配层拒绝 | 走 `nodes/{名}/proxy`，mcp 通道不开放（总体设计 4.9 A 的内核默认值） |
| `nodes_top`、`pods_top` | `metrics API is not available` | envtest 没有 metrics-server |
| `projects_list` | `no matches for kind "Project"` | 只在 OpenShift 上有 |
| `pods_log` | 成功，返回“has not logged any message yet” | envtest 没有 kubelet，Pod 没有调度 |

写工具实际发出的写请求（`q3-write-tools.txt`，A、B 相同）：

| 工具 | 下游写请求 | 核对 |
|---|---|---|
| `pods_run` | `PATCH pods/<名>`（服务端应用） | Pod 存在 |
| `resources_create_or_update` | `PATCH configmaps/<名>`（服务端应用），新建与修改都是 PATCH | `data.k` 先为 v1，再为 v2 |
| `resources_scale` | GET 后 `PUT deployments/<名>/scale` | `spec.replicas` 1 → 3 |

- 上游 core 工具集没有 dry-run 参数（读源码：上游里 `DryRun` 只出现在 helm 工具集，且置为 false）。`writeGate` 对 `dryRun=All` 的放行只有单元测试，没有工具走到这条路径。
- `resources_scale` 不带 `scale` 时只读当前副本数，但它的注解是写工具，所以同样要确认；不声明 elicitation 时被拒绝（`q3-write-tools.txt`）。

上游在 Stateless 下不工作的部分（读源码，core 工具集都不用）：上游的确认规则（见 5.3）；kubevirt 工具集里直接调用 Elicit 的代码；工具列表变化通知（上游在 stateless 时把 `listChanged` 置为 false）。

另：2026-07-28 的请求必须带 `Mcp-Method`（`tools/call` 另带 `Mcp-Name`），SDK 核对它与请求体一致，缺头返回 400（`q2-stateless.txt`）。

### 5.3 ③ 能否关闭上游确认规则、由适配层强制回落为拒绝：满足（A 在修复后）

**关闭**。上游默认 `confirmation_rules` 为空、`confirmation_fallback = "allow"`、`stateless = false`；原型配置为规则为空、回落 deny、stateless（`q3-confirm.txt` 第 1 行）。

**对照：上游规则自己的行为**（U、UD，打开一条工具级规则 `destructive = true` 与一条 Kubernetes 级规则 `verb = "create"`、`kind = "Pod"`，去掉 `writeGate`；`q3-upstream-rules.txt`）：

| 情况 | 客户端被要求确认 | 执行了 | 返回 |
|---|---|---|---|
| U，2026-07-28，`resources_delete` | 0 次 | 否 | `"elicitation/create" cannot be sent while serving a request on protocol version 2026-07-28` |
| U，2025-11-25，`resources_delete` | 0 次 | **是** | 回落 allow，直接删除 |
| UD，2025-11-25，`resources_delete` | 0 次 | 否 | `action requires confirmation` |
| U，2026-07-28，`pods_run` | 0 次 | **是** | Pod 以服务端应用（PATCH）建出，`create` 规则匹配不上 |
| U，2025-11-25，`pods_run` | 0 次 | **是** | 同上 |
| UD，2025-11-25，`pods_run` | 0 次 | **是** | 同上，deny 回落也拦不住 |

上游的确认在 Stateless 下一次都没能问到客户端：新协议直接出错，旧协议落到回落；按注解（`pods_run` 的 `destructiveHint` 为 false）与按动词写的规则都会漏掉写操作。所以只能关闭，不能依赖。

**第 1 版的两处缺陷**（复核 r06-01、r06-02；在第 1 版代码上复现，`review-repro-before-fix.txt`）：

| 缺陷 | 复现结果 | 影响的接法 |
|---|---|---|
| r06-01：`writeGate` 按路径后缀放行 `Self*Review`，名字恰好是 `selfsubjectaccessreviews` 的 Pod 的 PATCH、DELETE 被当成自查 | A0 上 `tok-alice-ro`（只读范围）`pods_run` 建出 Pod、`resources_delete` 删掉 Pod，`writeGate` 拒绝 +0 | A0；A、B 的写工具都先经确认，没有受影响，但兜底同样有缺口 |
| r06-02：`Shim` 用 `encoding/json`（字段名大小写不敏感、同名键取最后一个）解析，SDK 大小写敏感 | (a) `arguments`=victim 与 `Arguments`=decoy：A 的提示与 `requestState` 绑定 decoy，接受后删掉的是 victim；(b) `name`=pods_run 与 `Name`=pods_list，叠加 r06-01 的名字：A 不要求确认就建出 Pod；(c) `name`=resources_get 与 `Name`=pods_list：agent 记录的 `mcp-tool` 是 pods_list；(d) `method`=tools/list 与 `Method`=ping、只读令牌：A 返回含 `resources_delete` 的列表、`cacheScope` public | A。B 上 (a) 提示与执行都是 victim，(b) 要求确认、没有建出，(c) 记为 resources_get，(d) 已裁剪、private |

修复后的反例放到第 1 版代码上（`regression-on-first-version.txt`）：A0 的 6 个自查类名字用例全部失败（只读令牌建出、删掉 Pod）；A 的 11 行请求体里 7 行失败（批量一行由 SDK 自己 400，3 行是对照）；B 全部通过。同一次运行另外看到两处复核没有提到的问题，也已修复：

- 参数里有重复的 `name`（decoy、victim）时，A、B 的提示都原样列出两个值，接受后删掉的是后一个（victim）。现在两种接法都拒绝这类参数。
- A 上带尾随数据的请求体，第 1 版 `Shim` 解析失败后原样交给上游，SDK 执行第一条消息，`mcp-tool` 附加信息为空。

所以第 1 版“A0 的 6 种情况都不执行”“没有适配层确认的写一律不发出”“换参数被拒绝”在 A0、A 上不成立。修复见第 4 节第 3、4、5 步。

**强制回落为拒绝（修复后）**（`q3-confirm.txt`、`q3-negative.txt`）：

| 接法 | 情况 | 结果 |
|---|---|---|
| A0（没有确认层，只有 `writeGate`） | 客户端声明 elicitation 并接受；不声明；用户拒绝；旧协议；只读范围；`pods_run` | 6 种都不执行，`writeGate` 各拒绝 1 次 |
| A0 | 名字为 `selfsubjectaccessreviews`、`selfsubjectrulesreviews`、`selfsubjectreviews` 的 Pod，`tok-alice` 与 `tok-alice-ro` 各做 `pods_run` 与 `resources_delete` | 12 次都不执行，`writeGate` 各拒绝 1 次 |
| A0 | `pods_run`、`resources_create_or_update`（新建、修改）、`resources_scale`，客户端声明 elicitation 并接受 | 4 种都不执行，`writeGate` 各拒绝 1 次 |
| A、B | 不声明 elicitation；用户拒绝；旧协议；只读范围；`pods_run` 不声明 elicitation | 5 种都不执行，拒绝原因依次为 no elicitation、did not accept、legacy protocol、scope、no elicitation |
| A、B | 自查类名字的 Pod，两种令牌各做 `pods_run` 与 `resources_delete` | 8 次都不执行（scope 或 no elicitation）；确认之后 `pods_run` 照常建出，`writeGate` 放行写 +1，说明它被当作写请求 |
| A、B | `pods_run`、`resources_create_or_update`（新建、修改）、`resources_scale` 不声明 elicitation | 都不执行 |
| A0、A、B | `pods_exec`（A、B 上已确认）、`nodes_log`、`nodes_stats_summary` | 9 次都被 `writeGate` 按子资源拒绝，请求没有发出 |

非规范请求体（`q3-negative.txt`，原始 HTTP 请求，带正确的 `Mcp-Method` 与 `Mcp-Name`）：

| 请求 | A（修复后） | B |
|---|---|---|
| 对照：规范的 `resources_get`、`tools/list`（只读范围）、`resources_delete`（手动多轮） | 200；`mcp-tool` 为 resources_get；列表 14 个、不含 `resources_delete`、private；提示含目标 Pod，接受后删除 | 同 A |
| (a) `arguments`=victim 与 `Arguments`=decoy | 400，两个 Pod 都在 | 提示是 victim，接受后删 victim，decoy 在 |
| (b) `name`=pods_run 与 `Name`=pods_list，名字 `selfsubjectaccessreviews` | 400，没有建出 | 要求确认 pods_run，没有建出 |
| (c) `name`=resources_get 与 `Name`=pods_list | 400，agent 没有收到请求 | 执行 resources_get，`mcp-tool` 为 resources_get |
| (d) `method`=tools/list 与 `Method`=ping，只读范围 | 400 | 已裁剪，private |
| `name` 重复（pods_list、resources_delete） | 400 | SDK 取后一个，要求确认 resources_delete，没有删除 |
| 参数里 `name` 重复（decoy、victim） | 400 | `Confirmer` 拒绝：参数不是规范 JSON |
| 批量（一条 `resources_delete`） | 400 | SDK 400：2025-06-18 起不支持批量 |
| 尾随第二条消息（`resources_get` 后跟 `resources_delete`） | 400 | SDK 只执行第一条 `resources_get`，victim 在 |

两种接法在全部行上都满足“被删、被建的对象一定出现在确认提示里”。A 上全部非规范行都在进入上游之前以 400 结束，agent 没有收到请求。

**适配层自己的确认**（`q3-confirm.txt`、`q3-write-tools.txt`）：

- A、B 各测 `resources_delete`、`pods_delete`、`pods_run`、`resources_create_or_update`（两次）、`resources_scale`：客户端被要求确认 1 次，接受后执行；`resources_delete` 与 `pods_delete` 的第一次调用与重试分别落在两个副本上（+1/+1），`writeGate` 每次放行 1 个写请求。
- 手动多轮（关掉客户端的自动 MRTR）：第一次调用返回 `NeedsInput=true`、`requestState` 299 字节。换参数、换人（bob 带回 alice 的状态）、篡改签名、只带 `inputResponses` 不带状态，4 种重试都拒绝，两个目标 Pod 都还在；原样带回才执行。同一状态再用一次，返回 `pods "m-a-1" not found`：原型不记录状态是否用过，重放靠对象状态挡住。
- 提示里的参数是规范化后的那一份（键按字典序），与签进 `requestState` 的摘要、与 A 交给上游的字节相同（单元测试 `TestShimConfirmPromptIsCanonical`）。

接法 A 的确认只能放在 HTTP 层：`Shim` 在 SDK 之前解析请求体、自己写 JSON-RPC 响应并补 `resultType`。它的正确性依赖“上游只能看到 Shim 产出的规范字节”；Provider 能核对的只有目标集群，工具名与其余参数核对不了。

### 5.4 判定

| 判定标准 | 判定 | 依据 |
|---|---|---|
| ① provider 接口能否按请求注入身份 | 满足 | 5.1。前提是 Stateless |
| ② 工具集能否在 Go SDK 的 Stateless 模式下使用 | 满足 | 5.2，只测了 core 工具集；6 个写工具都跑过 |
| ③ 能否关闭上游确认规则、由适配层强制回落为拒绝 | 满足 | 5.3。B 在第 1 版即成立；A、A0 在第 1 版不成立，修复后在全部反例上成立 |
| 三问都成立才整体复用 | 满足：落在“整体复用”一支 | ①②③ 在 A（修复后）与 B 上都成立。标准不区分 A 与 B，见第 2 节与第 6 节 |
| RFC 0001 §5.2 第 2 点（provider 不能按请求注入身份即不复用） | 满足 | 同 ① |

### 5.5 附带：RFC 0001 §12.4 句柄的位置（只测了 Go SDK）

- 2026-07-28 的多轮往返：服务端在 `CallToolResult` 里返回 `inputRequests` 与 `requestState`；客户端完成 elicitation 后，在下一次 `tools/call` 的参数里带回 `inputResponses` 与原样的 `requestState`。官方 Go SDK 客户端默认自动完成这一轮，`MultiRoundTripOptions.Disabled` 可以关掉。
- SDK 对 `requestState` 的说明：未认证的服务端必须对它加密、签名并校验。
- 实测：签名的状态 299 字节，带回后任一副本都能校验（5.3）。其他客户端是否原样带回 `requestState`，属于验证 11。

### 5.6 附带：依赖与二进制（`results/deps.txt`）

| 项目 | 结果 |
|---|---|
| go 指令 | 根 go.mod `go 1.26.0`，本机工具链 go1.26.1；上游要求 `go 1.26.10` |
| module 数 | 180 → 575 |
| 根 module 已有依赖被抬高 | 69 个，其中 `google/cel-go` v0.29.2 → v0.31.0、`grpc` v1.82.1 → v1.84.0、otel v1.44.0 → v1.47.0；k8s.io/* 不变 |
| 抬高后根 module | `go build` 通过，`go test`（不含 envtest）48 个包通过 |
| 新增的较重 module | `helm.sh/helm/v3` v3.22.1、`tektoncd/pipeline` v1.16.0、`k8s.io/kubectl` 与 `cli-runtime` v0.37.1、`prometheus/prometheus`、`alertmanager`、`chromem-go` 等 |

| 程序（darwin/arm64，`-trimpath -ldflags='-s -w'`） | 链接的包 | 其中上游包 | 含 Helm v3 | 二进制 |
|---|---|---|---|---|
| base：SDK 的 Stateless handler + 认证过滤器 + client-go | 606 | 0 | 否 | 25.6 MiB |
| B：只注册 core 工具集 | 1081 | 16 | 否 | 65.2 MiB |
| A：上游 `pkg/mcp` | 1451 | 61 | 是 | 84.2 MiB |
| 参照：现有 `cmd/matr-apiserver` | 837 | 0 | 否 | 25.1 MiB |

- 修复后 A、B 各多链接 2 个包（`k8s.io/apiserver` 的 RequestInfo 解析器一类），大小不变。
- A 链接 Helm v3：上游 `pkg/mcp/modules.go` 无条件导入全部 12 个工具集（含 helm、kubevirt、tekton、kiali 等）。
- B 也链接 tekton 与 kubectl：上游 `pkg/kubernetes` 为 Windows EULA 校验导入 tekton 的类型，为 schema 校验导入 kubectl 的包。

### 5.7 其他观察

- 每次调用新建一个派生客户端，发现缓存不跨调用。第 1 轮成员集群上 264 个资源请求伴随 528 个发现请求与 209 个 SSAR（`q1-concurrency.txt`）：每次调用约 4 个下游请求（约 2 个发现、0.8 个 SSAR、1 个资源请求）。
- 上游的 `authHeaderPropagationMiddleware`（接法 A 才有）把客户端的 `Authorization` 头放进上下文。metrics、logs、traces 工具集按配置取这个头或派生客户端的 `BearerToken` 访问后端，kiali、netobserv 取 `BearerToken`（读源码，`pkg/obs/auth`、`pkg/kiali`、`pkg/netobserv`）。只开 core 时没有这条路径，实测 agent 侧 0 个请求带 `Authorization`。
- 原型初版的断言 `jti` 用每个签发方从 0 开始的计数，多个签发方并存时在 agent 的去重表里撞上，请求被以 401 拒绝；改为随机值后消失。正式实现里 `jti` 不能用进程内计数（RFC 0001 §6.6 已要求随机标识，这里只是印证）。
- 接法 A 的上游服务端声明了 prompts 与 resources 能力，并有对应的注册逻辑（读源码，`pkg/mcp/mcp.go`）；`Shim` 只管 `tools/call` 与 `tools/list`。这两类方法若发出写请求，仍会被 `writeGate` 拦下（推断），没有测。

## 6. 结论

**判定**（按事先定下的标准）：①②③ 都成立，落在“整体复用”一支，不退到部分复用或自研。把握：中。

- ① 上游的 provider 接口是每次调用以请求上下文取客户端，身份可以只从已认证的上下文注入，hub 与成员两条路径都核对到每一个下游请求。
- ② core 工具集在 SDK 的 Stateless 模式下不依赖会话，新旧协议、跨副本都可用；14 个读工具与 6 个写工具都调用过（`pods_exec` 按内核不变量拒绝）。
- ③ 上游确认规则可以整体关闭；`writeGate` 按 apiserver 的解析结果拦截，不依赖上游注解，没有适配层确认的写一律不发出；适配层的 MRTR 确认在两种接法下都跑通。A 的这一条在修复复核发现的两处缺陷之后才成立。

**接法**（判定标准之外）：标准与设计都没有规定“整体复用”是否连上游的 MCP 服务端一起用。实测比较：

| 项 | A：上游服务端 + `Shim` | B：只取工具实现，自建 SDK 服务端 |
|---|---|---|
| 确认与 `tools/list` 裁剪的挂点 | HTTP 层，在 SDK 之前解析、改写 JSON-RPC 与 SSE | 工具 handler、接收中间件、`SetCacheable` |
| 请求体的解析 | 两次（`Shim`、SDK）。第 1 版因此可被绕过（r06-02）；修复靠严格解析加规范重编码，正确性取决于上游只能看到规范字节 | 一次（SDK）；确认与执行用同一份解析结果 |
| Provider 能核对的 | 只有目标集群 | 同左，但确认在 handler 里，不需要另外核对 |
| 二进制 | 84.2 MiB，链接 Helm v3 | 65.2 MiB，不链接 Helm |
| 要自己维护的 | `Shim` 与规范化（约 500 行，含注释）跟随规范与 SDK 的线格式；上游 `pkg/mcp` 的中间件、prompts、resources 也在请求路径上 | 工具注册的胶水（`toSDKTool`、`ownHandler` 约 90 行，重写上游 `WithTargetParameter` 一类逻辑），跟随上游 `api.ServerTool` 的变化 |
| 上游服务端自带的功能 | 有（prompts、resources、指标与追踪中间件等，读源码） | 没有，需要时自己接 |

建议（作者意见，不是判定标准的结论）：取 B。理由：B 没有第二个解析器，r06-02 这一类问题在结构上不存在；确认与裁剪都用 SDK 的接口，不改写响应；不链接 Helm v3；与 4.9 A“复用范围：只复用其工具实现”的写法一致。代价是工具注册的胶水要跟随上游。是否采纳交 E 线与评审在第 10 周重排时定。

把握为中的原因：

- 只在 envtest 上测，依赖 kubelet 与指标的工具没有真实结果（受环境限制）。
- 只测了 v0.1.3 一个版本。上游 v0.1.0 在 2026-10-29 才发布，近期约每周一版（调研 06），接口会变。
- 第 1 版在 A 上漏掉了两处可绕过确认的缺陷。修复后的反例是手写的（单元测试 14 种请求体；e2e 每种接法 8 种非规范请求体，另加 3 条对照），没有做模糊测试，也没有与 SDK 解码器做差分测试；若取 A，这一项要补。
- 确认按一次工具调用绑定（工具名加规范化的参数），不逐个下游请求；RFC 0001 §12.4 的对象摘要、dry-run 与 diff 没有实现。

## 7. 对设计的影响（建议，未改文档）

| 文档 | 章节 | 建议 |
|---|---|---|
| 总体设计 | 4.9 A“工具层不自研” | 去掉“待验证”，写“11.1 第 6 项结论：三问成立，复用 v0.1.3”。补五条约束：① 只开 core 工具集，其余工具集会把令牌转给别的后端；② 必须以 Stateless 模式运行，身份取自请求上下文只在 Stateless 下成立；③ 写操作以适配层按实际 HTTP 请求拦截为准，分类用 kube-apiserver 的请求解析器，不按路径后缀，不采信上游注解（`pods_run` 的 `destructiveHint` 为 false，却用 PATCH 建 Pod）；④ mcp 通道不提供 `pods_exec`、`nodes_log`、`nodes_stats_summary`（后两者是读工具，但走 `nodes/proxy`）；⑤ 确认提示、签进句柄的摘要与实际执行的参数必须是同一份规范化的内容，参数里重复键或只差大小写的键拒绝 |
| 总体设计 | 4.9 A“复用范围” | 按选定的接法改写，与第 8 节第 18 条一致（复核 r06-03）。取 B 时可写：“复用上游 core 工具集的工具定义与 handler 及其 Kubernetes 客户端层（`pkg/kubernetes`）；MCP 服务端、工具注册、确认、`tools/list` 裁剪由网关基于官方 Go SDK 实现；不使用上游的确认规则、认证模式与 `pkg/mcp` 服务端。”取 A 时写明网关在 HTTP 层先把请求体规范化，确认与裁剪都在这一层。两种写法都补一句：上游的确认在 Stateless 下无法工作（新协议出错，旧协议落到回落），关闭不是可选项；确认由适配层用 2026-07-28 的多轮往返实现 |
| 总体设计 | 4.9 A“工具预算” | 补一句：`tools/list` 的按请求裁剪与 `cacheScope: private`，取 B 时用 SDK 的接收中间件与 `SetCacheable`；取 A 时只能由网关在 HTTP 层改写上游响应（上游不暴露 SDK Server，也不能配置 `SetCacheable`），改写不了时不放行原文 |
| 总体设计 | 7.5 MCP 行 | 备注改为：复用 kubernetes-mcp-server v0.1.3（core 工具集），其 go.mod 要求 Go SDK v1.8.0 与 `go 1.26.10`；仓库 go.mod 的 go 指令（现为 1.26.0）与开发、CI 用的工具链（现为 1.26.1）都要升到 1.26.10 及以上（复核 r06-05） |
| 总体设计 | 7.5 Helm 行 | 取 A 时补一句：上游 `pkg/mcp` 无条件导入 helm 工具集，会把 `helm.sh/helm/v3` v3.22.1 链接进网关，与“Helm 3 安全修复截止 2027-02”相关，处理办法待定。取 B 时不链接，此行不变 |
| 总体设计 | 第 8 节第 18 条 | 状态改为“已验证（11.1 第 6 项）”。选定项的措辞与改写后的 4.9 A“复用范围”一致，写明是否包括上游的 MCP 服务端；选定项与备选项“部分复用”的区别随之写清 |
| 总体设计 | 11.3 E 线阶段一 / 11.4 | 补一句（推断）：阶段一的只读端点可以是同一实现不接确认层：修复后的 `writeGate` 让全部写请求不发出（A0 上 22 种写调用都被拒绝，5.3）。前提是 `tools/list` 只列读工具并标为私有缓存；原型的 A0 没有打开裁剪，实测对只读令牌列出 20 个工具（含 `pods_exec`）、`cacheScope` 为 public（`q2-stateless.txt`）；B 没有做不接确认层的变体（复核 r06-05） |
| RFC 0001 | §5.2 第 2 点 | 标为“验证 6 已确认”。补一条测试：有状态模式下同一会话换令牌仍沿用第一次的身份，所以 MCP 端点必须以 Stateless 运行，CI 用例要覆盖“同一会话换令牌” |
| RFC 0001 | §12.4 | 末句改为：官方 Go SDK 的做法是把句柄放在 `CallToolResult.requestState`，客户端重试时原样带回，确认结果在 `inputResponses`；本项只测了 Go SDK 客户端，是否写定以验证 11 对其他客户端的实测为准（复核 r06-05）。“请求摘要”一行补：摘要之前先严格解析并规范化，重复键或只差大小写的键拒绝。原型的签名状态 299 字节，加入本节的全部字段后要再量一次 |
| RFC 0001 | §12.3 | 成员集群资源表的 proxy 一行补注：上游 core 的 `nodes_log`、`nodes_stats_summary` 因此不能经 mcp 通道提供 |
| RFC 0001 | §15 | 专门用例表补三行：对象名恰好是 `selfsubject*reviews` 的写请求被当作写（无确认时拒绝）；若取 A，非规范请求体（重复键、只差大小写的键、批量、尾随数据）在进入上游之前被拒绝；确认提示里的参数与实际执行的一致。性能项补一条：每次工具调用新建派生客户端时，成员集群上每次调用约 4 个下游请求（约 2 个发现、0.8 个 SSAR、1 个资源请求）；按集群共享发现缓存的做法（推断：发现结果不含用户信息，可以按集群共享）在实现时定（复核 r06-05） |
| RFC 0001 | §16 | 增加“验证 6”一小节，列出取决于它的 §5.2 第 2 点与 §12.4，记录本报告的判定与接法建议 |

## 8. 局限与没有覆盖的部分

- 只在 envtest 上测：没有 kubelet、metrics-server、控制器与真实工作负载。`pods_log`、`pods_top`、`nodes_top` 的真实结果，以及 exec 经真实 kubelet 的行为没有测（exec 在适配层就被拒绝，不影响 ③）。
- 只测了 core 工具集。config 工具集与其余 10 个工具集没有逐个验证；其中把令牌转给后端的几类只读了源码。只测了 v0.1.3 一个版本。
- 只测了官方 Go SDK v1.8.0 的客户端。其他客户端对 MRTR、elicitation 与 `requestState` 的支持属于第 11 项。
- hub 路径用的是旧的 `impersonate` 动词。受限 impersonation（`impersonate:user-info`、`impersonate-on`）与附加信息键的 RBAC 写法属于第 5 项，没有做。
- 断言用 HMAC，不是 RFC 0001 §6.6 的签名与公钥分发；隧道是内存实现，没有内层 TLS。
- `Confirmer` 绑定主体、客户端、工具、规范化参数的摘要与到期时间，没有实现 RFC 0001 §12.4 的对象摘要核对与 dry-run、diff。确认按工具调用一次，不逐个下游请求：上游 `pods_delete` 对带上游管理标签的 Pod 还会删除同标签的 Service 与 Route（读源码），一次调用可能发出多个写请求。
- 上游 core 没有 dry-run 参数，`writeGate` 的 dry-run 放行只有单元测试；§12.4 要求的 dry-run 由适配层怎样发起（例如在 RoundTripper 一层给写请求加 `dryRun=All`）没有试。
- 接法 A：Provider 只能核对目标集群；工具名与其余参数一致靠 `Shim` 的规范化。反例是手写的，没有模糊测试与解码器差分测试。上游服务端的 prompts 与 resources 没有测。
- 接法 B：SDK 对 2025-03-26 协议仍接受批量，没有测（B 的确认在 handler 里，批量里的写调用同样要确认）。
- 有状态对照只测了 2025-11-25 协议、一个会话；原因来自读 SDK 源码。
- 并发只做了每轮 400 次、两轮，耗时数字来自本机 envtest，不代表真实集群的延迟；没有做长时间运行。
- 新增约 390 个 module 的许可没有核对（总体设计 10.6）。

## 9. 复现方法

在仓库根目录先准备 envtest 资产（`make envtest`，或用已有的 `bin/k8s/` 下 1.37 的资产），然后：

```sh
git switch spike/06-mcp-server-lib
cd spikes/06-mcp-server-lib
export GOPROXY=https://goproxy.cn,direct GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com GONOPROXY=matrspace.com GOFLAGS=-mod=mod GOWORK=off

# 单元测试与 e2e，证据写进 results/（约 1 分钟）
KUBEBUILDER_ASSETS=<envtest 资产目录> hack/run-e2e.sh

# 依赖与二进制大小（约 2 分钟；结束时还原根 module 的 go.mod 与 go.sum）
hack/deps.sh > results/deps.txt
```

- 本机 go 低于 1.26.10 时，go 命令会按 `GOTOOLCHAIN=auto` 取 go1.26.10 工具链。
- `results/review-repro-before-fix.txt` 与 `results/regression-on-first-version.txt` 不由脚本重写。前者是复核的探针测试（不在分支里）在第 1 版代码（67491ca）上的输出；后者是把 `e2e/q3_review_test.go` 去掉末尾的 `TestQ3ZZProviderSawSameTarget`（它用到第 1 版没有的计数）后，放进 67491ca 的副本、只跑 `TestQ3SelfReviewNames` 与 `TestQ3NonCanonicalBodies` 的结果（预期 A0、A 的反例失败）。
- 不用服务器、kind 与虚拟机，没有要清理的资源。
