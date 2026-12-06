# 验证 5：agent 侧与 hub 侧的分通道 impersonation、附加信息与 Audit-ID 传递、回退档

| 项 | 内容 |
|---|---|
| 对应 | 总体设计 11.1 第 5 项 |
| 相关 RFC 小节 | RFC 0001 §3.3、§5.4、§9.1–§9.6、§12.1、§16 验证 5；RFC 0002 §9.5、§17 验证 5；RFC 0003 §8.7、§17 验证 5 |
| 日期 | 2026-11-15 |
| 分支 | `spike/05-impersonation`（原型在 `spikes/05-impersonation/`） |
| 结论 | 主路径成立：只持有 `impersonate:user-info` 与 `impersonate-on:user-info:<动词>` 时，kubectl 全工作流、hub 路径与 MCP 路径全部可用；通道、凭据类别、客户端、工具、扩展标识经附加信息到达成员集群与 hub 的审计和准入；请求 ID 取 §3.3 候选 A（`Audit-ID`）。附加信息键用 `userextras/<带域名前缀的键>` 加 `resourceNames` 按值钉死；mcp 读方向取允许清单（复刻按 `/query` 的请求域 100% 一致）。组是否限名、组数硬上限、回调规模的 P99 三条无法判定：验证服务器与 Mac 的 envtest 结论相反，标准没有参考环境；维持工作假设（组限名、硬上限 256），待 A 线补参考环境后重测。扩展回调取 RFC 0003 候选 A，扩展数上限 20 改为临时值。回退档：技术上 (a1)、(a2) 都不要求随用户改 RBAC，但威胁建模没有签署，按规则取 (b)；按 (b)，`/clusters/{name}` 不可用、`/query` 照常，且 1.35 默认没有受限 impersonation，默认配置的 1.35 纳管集群都没有经平台的访问代理。hub 落在回退档取 (h1)：补测了 §15 的 §10.1 与 §13 用例，主路径与 (h1) 下都通过。把握：主路径、`Audit-ID`、钉值写法高；允许清单高（依赖“请求域是 `/query`”的解释）；(h1) 中；回退档取 (b) 是签署规则的结果，签署后可能改为 (a2)。报告初版判“组不限名（把握高）”，经复核撤回（见附录） |

## 1. 要回答的问题

照录总体设计 11.1 第 5 项：

- 受限 impersonation 与附加信息传递能否按 4.2 工作。
- 回退档取哪个方案；其中 `resourceNames` 限定组还是逐个用户，是否因此要随用户增减改成员集群的 RBAC。

RFC 0001 §16 验证 5 列出的、取决于本项的章节（照录表头与候选）：§9.2 主路径；§9.2 通道、凭据类别、权限范围、路径的按值限定（RBAC 的 `resourceNames` 或准入策略）；§3.3 请求 ID 的传递（A：`Audit-ID` 头；B：附加信息）；§9.2 用户名是否限名（(u1)、(u2)）；§9.2 组是否限名；§9.4 成员集群的回退档（(a2)、(a1)、(b)）；§9.4 hub 落在回退档（(h1)、(h2)）；§5.4、§11.4 mcp 通道在不经 impersonator 的路径上怎样查上限（访问检查复刻、agent 代理过滤）；§12.1 读方向的排除（允许清单、agent 代理过滤）；§10.4 组数上限。RFC 0002 §17 另列五处（§9.5 的 `Audit-ID` 核对、§7.1/§7.2 的回调身份、§8.1 的 `spec.impersonation.mode`、§7.1 的两档权限、§7.2 受限档遇到不可用时的处理）。RFC 0003 §17：§8.7 回调的执行身份（A 或 B）。

## 2. 事先定下的判定标准

总体设计 11.1 第 5 项（照录）：

> - 主路径成立，要同时满足两条：只持有 `impersonate:user-info` 与 `impersonate-on:user-info:<verb>`、不持有旧的 `impersonate` 动词时，代理请求全部可用；通道、客户端、工具标识经附加信息能到达成员集群与 hub 的审计和准入策略（请求 ID 到达审计即可，经附加信息或经 `Audit-ID` 请求头都算，RFC 0001 第 16 节）。
> - 回退档取 (a)，要同时满足两条：威胁建模接受“单一 ServiceAccount 可模拟任意平台用户”；`resourceNames` 的限定不要求随用户增减改成员集群 RBAC（4.3）。否则取 (b)（4.2）。

RFC 0001 §3.3（照录）：

> 候选 A 下审计事件能用请求 ID 关联，且 `Audit-ID` 不被隧道与代理改写，即取 A。只有在发现某条准入策略确实需要请求 ID 时才考虑 B，并须附上 B 在 256 个组下的延迟数据。无论哪个候选，网关在入口处丢弃外部传入的 `Audit-ID`，只用自己生成的值（§5.1）。agent 是否核对“`Audit-ID` 等于断言的 `jti`”（RFC 0002 §9.5）随这一结论：取 A 时核对，不相等即拒绝。

RFC 0001 §9.2（照录，用户名）：

> 威胁建模接受 (u1) 的残余风险，取 (u1)；不接受，取 (u2)，并改写 §6.7 与用户文档里“两条路径用户名相同”的说法。

RFC 0001 §9.4（照录）：

> - 取 (a)，要同时满足：威胁建模接受“单一 ServiceAccount 可模拟任意平台用户”；`resourceNames` 的限定不要求随用户增减改成员集群 RBAC。
> - **威胁建模的签署**：在验证 5 结束前，由 A 线负责人与安全评审人签署一份文档，逐条列出上表各形态的风险与 §9.2 (u1) 的残余风险，每条写明接受或不接受。到期没有签署，取 (b)。
>
> (h1) 下，控制台与 `matrctl` 对平台资源的操作全部可用，且上面说的准入策略改读附加信息后通过 §15 对应的用例，取 (h1)；任一不满足，取 (h2)。

RFC 0001 §12.1（照录）：

> 受限 impersonation 能按资源收窄（文档如此描述，要在目标版本上实测），且 `/query` 路径上能用访问检查复刻同一判定，即取允许清单。“复刻”的判据是 §16 验证 5 第 3 点的差分测试 100% 一致。任一不成立，取代理过滤，并在文档里写明读方向的上限由 agent 强制。

RFC 0001 §16 验证 5（照录，本文追加的判定标准）：

> - 组是否限名：基线是同一请求在“不限名”配置下的延迟；测冷缓存，即同一用户 10 秒内的第一个请求；apiserver 上的 RoleBinding 数取 §10.3 的预算 20,000。清单 5,000 项、每请求 100 个组时，限名相对基线增加的 P99 不超过 5 毫秒（初值），即取限名，否则不限名。
> - 组数硬上限：在 16、64、256 三档中，取冷缓存下 impersonation 带来的 P99 增量不超过 10 毫秒（初值）且断言不超过 64 KiB 的最大一档；三档都不满足就取 16。
> - 复刻：第 3 点的差分测试 100% 一致。

RFC 0001 §16 验证 5 第 3 点（照录，差分测试的写法）：

> 随机生成至少 1,000 组（允许清单, 用户 RBAC, 请求），含子资源、选择器与按资源名授权；`/query` 上“用户访问检查与 `mcp` 身份的 `impersonate-on` 访问检查”的合取结论，与 `/clusters` 上真实请求的允许或拒绝 100% 一致。

RFC 0003 §8.7（照录）：

> 1. `userextras/matrspace.com/extension` 能用 `resourceNames` 钉成单一值。
> 2. 规模。基线是只有共用的 `console`、`mcp` 两个身份的同一集群。负载：每集群 50 QPS 的代理请求，用户 64 个组，20 个扩展各一对回调身份，回调与直接请求各占一半。测量点：从 agent 收到请求到成员 apiserver 返回。标准：回调请求的 P99 延迟相对基线增加不超过 5 毫秒（初值）；令牌维护单列上限：agent 内存增加不超过 20 MiB，每小时 TokenRequest 不超过 400 次。
>
> 两条都满足取 A；第 1 条不满足取 B；只有第 2 条不满足时取 A，但限制申明回调范围的扩展数（初值 20），超出的扩展安装失败并提示。

两边相抵的地方：没有。总体设计的第一条标准在 RFC 0001 §16 末尾有措辞建议（请求 ID 到达审计即可），总体设计已采纳，按总体设计判定。RFC 0001 §16 验证 5 的“本文追加”判定标准与 RFC 0003 §8.7 的标准写明“开始前由 A、B 线确认”；本项开始前没有收到确认记录，按 RFC 里写定的文字执行，没有改动。

复核后补记两点，标准本身仍按原文执行：

- 三条延迟标准（组是否限名的 5 毫秒、组数硬上限的 10 毫秒、RFC 0003 §8.7 的 5 毫秒）都是绝对阈值，没有写在什么环境上测。本项在验证服务器与 Mac 的 envtest 上得到相反的结论（§5 第 8、9 条），所以这几条判为“无法判定”，没有选其中一个环境的结果。
- 差分测试“复刻”一条，原文写的是“`/query` 上……的合取结论与 `/clusters` 上真实请求一致”，没有单独写请求域。本项把请求域取为 `/query` 能处理的读请求，这是看到全域结果之后做的解释（§5 第 6 条），不是事先写定的。

## 3. 环境与版本

| 项 | 版本与来源 |
|---|---|
| 验证服务器 | VMware 虚拟机，Ubuntu 26.04，内核 7.0，16 vCPU（Xeon E5-2690 v2，2013 年的 Ivy Bridge 代，只支持 x86-64-v2，没有 AVX2），约 61 GiB 内存。同一时段另有多项验证在跑，负载均值在 25–60 之间（16 核），即 CPU 超额订阅，规模数据受此影响（见表后） |
| Mac（复核后补测） | Apple M5，10 核，24 GiB 内存。用仓库开发环境里按校验和 sideload 的 envtest 资产：kube-apiserver、etcd、kubectl 都是 v1.37.0 darwin/arm64；Go 1.26.1 darwin/arm64。补测时负载均值约 1.4–4.5（同机另有会话）。原型二进制在工作树里离线构建（`GOPROXY=off`，依赖取自本机模块缓存，按 `go.sum` 校验）。复核者的复现用的是同一套资产 |
| envtest 与 kind 的差别 | 没有 kubelet、controller-manager、scheduler：没有工作负载，命名空间删不掉（每轮差分测试换一套新的 envtest），没有 `default` ServiceAccount（差分测试改为自己补建，见 §4 第 14 步）。apiserver 开审计（Metadata 级，策略同 `kind/audit-policy.yaml`），授权链与 kind 上相同（RBAC，差分测试与冷缓存延迟另接按选择器的测试 webhook，回调规模只用 RBAC，与服务器上 v05-m1 相同） |
| kind | v0.33.0；节点镜像 `kindest/node:v1.37.0@sha256:a1ed56cf…80ae5`（kind v0.33.0 内置的默认镜像，与本地镜像的 digest 一致）。Kubernetes 服务端 v1.37.0 |
| 集群 | 四个单节点 kind 集群：`v05-hub`（hub，另注册为 Hub 类型）、`v05-m1`（成员，受限 impersonation 开）、`v05-m2`（成员，`--feature-gates=ConstrainedImpersonation=false`；也充当“hub 落在回退档”的 hub）、`v05-scale`（差分测试与规模）。四个都开 apiserver 审计（Metadata 级，配置在 `kind/audit-policy.yaml`）。`v05-scale` 另用结构化授权配置在 RBAC 之后接一个按选择器裁决的测试 webhook（只匹配差分测试的主体） |
| 特性门控 | `ConstrainedImpersonation`：1.35 Alpha、1.36 Beta 默认开；v1.37.0 仍是 Beta，可关闭（`k8s.io/apiserver` v0.37.2 的 `kube_features.go`） |
| kubectl | v1.37.2（服务器上已装） |
| Go 与依赖 | Go 1.26.1；`k8s.io/client-go`、`apimachinery`、`apiserver`、`api` v0.37.2；隧道 `github.com/rancher/remotedialer` v0.6.1。模块经 `goproxy.cn` 取得，按 `go.sum` 校验 |
| 容器运行时 | docker 29.9.3。测试工作负载镜像 `v05-testapp:dev` 由原型二进制 `FROM scratch` 构建，经 `kind load` 载入，不拉取任何外部镜像 |
| 网络与镜像站 | 本项没有从镜像站拉取镜像；只用到 Go 模块代理 |
| 嵌套虚拟化 | 本项不涉及虚拟机 |

环境因素对结果的影响：

- 服务器的 inotify 实例数（`max_user_instances=512`）一度被七个以上的 kind 节点与其他进程占满（全机 572 个实例）。kubelet 跟随日志要新建 fsnotify 监视，失败（在节点里 `crictl logs -f` 报 `failed to create fsnotify watcher: too many open files`），这期间 `kubectl logs -f` 无论直连 apiserver 还是经网关，都只收到第一行。之后 root 的实例数回落到 489，重跑通过（§5 第 1、2 条）。本项没有改动服务器的 sysctl。
- 规模测量与其他验证共用 CPU，P99 有噪声；每格样本按轮次交错发出，以减小时段偏差。
- 环境对规模数据的影响不只是噪声（复核意见 r05-1）。同一个原型二进制、同一组参数下，impersonation 过滤器的耗时在服务器上约为 Mac 的 25 倍：组限名 5,000 项、100 个组时 26.51 对 1.03 ms，不限名时 1.19 对 0.04 ms（§5 第 8 条）。原因应是 CPU 代际与超额订阅叠加（推断：没有在同一台机器上分别控制这两个因素）。报告初版只把负载写成 P99 的噪声，低估了它对耗时的整体放大，并据此写了“差距是阈值的数倍，不受环境影响”，这一句已删去。

## 4. 做了什么

原型是独立的 Go module（`spikes/05-impersonation/`，module 路径 `spike.local/impersonation`），一个二进制 `v05`，子命令如下。原型的网关与 agent 跑在集群外（服务器本机），经 kind 映射的端口访问各 apiserver。

| 部件 | 代码 | 做什么 |
|---|---|---|
| 网关 | `pkg/gateway` | 静态测试令牌 → 平台主体（代替会话、OIDC、PAT、MCP 令牌与扩展凭据）；入口丢弃外部传入的 `Impersonate-*` 与 `Audit-ID`，生成请求 ID；`/clusters/<名>`：签发绑定单次请求的断言（ES256，`jti` = `<请求 ID>.1`），`Audit-ID` 取 `jti`，经 remotedialer 隧道内的内层 TLS（HTTP/2；升级请求走 HTTP/1.1）转给 agent；`/apis/<*.matrspace.com>`：hub 路径，以 hub 侧 `console`/`mcp` 两个 impersonator（TokenRequest 取 600 秒令牌）直接访问 hub apiserver；写网关审计（JSONL） |
| agent | `pkg/agent` | 隧道客户端；内层端点只接受 `matr:gateway` 客户端证书；核对断言（签名、受众、有效期、前缀、组数）、请求绑定 `rth`、`Audit-ID == jti`，拒绝带 `Impersonate-*` 的入站请求；按通道（与扩展）选 impersonator，写 impersonation 头后用 apimachinery 的可升级代理处理器（`UpgradeAwareHandler`）转给本集群 apiserver。`-mode a1/a2` 切到回退档的头部构造，`-mcp-readonly-filter` 打开回退档的 mcp 过滤，`-reject-platform-groups` 打开 Hub 类型集群的平台组拒绝 |
| 请求头构造 | `pkg/headers` | 附加信息键 `matrspace.com/channel`、`credential`、`scope`、`path`、`mcp-client`、`mcp-tool`、`extension`、`approval`、`reauth`；键名里的 `/` 按 client-go 的规则做百分号编码。(a2)/(h1) 下用户名换成占位名 `matr:proxy`，真实用户进 `matrspace.com/user` 与 `Impersonate-Uid` |
| 规则 | `manifests/` | 成员集群：`member/01-identity.yaml`（可模拟谁）、`02-ceiling.yaml`（模拟时可做什么，含 mcp 读清单、写清单、扩展 demo 的回调范围）、`03-vap.yaml`（只读范围拒写、按客户端拒写）；hub：`hub/02-constrained.yaml`、`03-vap.yaml`（path=member 拒写平台组、高危删除要 reauth、批准人不得是申请人）、`04-hubtype-ceiling.yaml`（Hub 类型集群上成员角色的上限）；回退档：`fallback/a2.yaml`、`a1.yaml`、`vap.yaml`、`h1.yaml`、`h1-vap.yaml` |
| 探测 | `v05 probe` | RFC 0001 §9.3 两步探测与运行期拒绝的分类 |
| 直接请求 | `v05 imp` | 以某个 impersonator 的令牌直接向 apiserver 发带 impersonation 头的请求（不经网关与 agent），测 RBAC 钉值与残余风险 |
| 差分测试 | `v05 difftest` | 见 §5 第 6 条 |
| 规模 | `v05 latency`、`v05 extscale` | 见 §5 第 8、9 条 |
| 审计关联 | `v05 correlate` | 网关审计的 `jti` 与 kube-apiserver 审计的 `auditID` 逐条关联，核对 `requestURI` 与附加信息 |

步骤（脚本都在 `scripts/`，在服务器的工作目录里运行）：

1. `up.sh` 建四个集群；`build.sh` 构建原型与测试镜像；`setup.sh` 应用规则、生成开发证书、测试令牌与各身份的 kubeconfig；`start.sh main`、`start.sh m2 constrained` 起网关与三个 agent。
2. `t-kubectl.sh <集群> <令牌>`：kubectl 全工作流（23 步）经网关跑在 m1（主路径）、hub 的成员路径、m2 的 (a2) 与 (a1)。
3. `t-member.sh`：m1 上经网关的 19 个用例、绕过 agent 直接请求 apiserver 的 24 个用例（钉值、组限名、(u1) 残余风险）与 4 个旧动词并存的用例。
4. `t-hub.sh`：hub 路径、Hub 类型集群的成员路径、hub 侧钉值；多集群（网关注册三个集群）与单集群（只注册 hub）各跑一遍。
5. `v05 probe`：m1（门控开）与 m2（门控关）各做一次两步探测。
6. `t-fallback.sh switch a2|a1` 按 §9.3 切档（先删受限规则、再下发旧规则），`t-fallback.sh test` 跑回退档用例；`start.sh gw2` 与 `H1=1 t-hub.sh gw2-apis` 跑 (h1)。
7. `t-headers.sh`：外部 `Audit-ID`、`Impersonate-*` 的丢弃，agent 对 `Audit-ID` 的核对。
8. `t-audit.sh`：网关审计与三个集群的 apiserver 审计关联。
9. `v05 difftest`：在 `v05-scale` 上跑三轮差分测试。
10. `v05 latency -setup`：在 `v05-scale` 上建 2,000 个命名空间、20,000 个 RoleBinding、清单 1,000 与 5,000 项的组分片，测三轮延迟（全场景每格 400 个样本；冷缓存与候选 B 每格 1,200 个样本；冷缓存每格 600 个样本并取过滤器直方图）。
11. RFC 0003 §8.7 的规模：`t-extscale.sh`（建身份、令牌维护 20 分钟）、`t-extscale-lat.sh`（基线与候选 A 交错 5 轮，组限名，v05-m1）、`t-extscale-open.sh`（同样的交错，组不限名，v05-scale）。
12. 收尾：`collect.sh` 整理结果，`down.sh` 删除四个集群与测试镜像。

复核后在 Mac 的 envtest 上补做的（脚本在 `scripts/mac/`，`envtest.sh` 起停 etcd 与 kube-apiserver，端口仍在 20500–20599 内）：

13. `mac/hub.sh up|test`（复核意见 r05-2）：两套 envtest，`v05-hub` 门控默认（受限 impersonation 开），`v05-m2` 门控关；两个网关原型，主路径一个、`-hub-mode a2`（即 (h1)）一个，只有 `/apis`，没有 agent。跑原有的 `t-hub.sh`（跳过成员路径一段）与新增的 `t-iam.sh`：§10.1 的防提权与项目隔离、§13 里比较用户身份的批准条件。新增的规则：`manifests/hub/05-iam.yaml`（两种模式共用：项目角色与绑定的 CRD、两个项目的 hub 命名空间、编译出的角色、防提权准入策略）、`06-iam-main.yaml`（主路径：组清单分片、比较用户名的两条）、`fallback/h1-iam.yaml`（(h1)：旧动词的组清单分片、改读 `matrspace.com/user` 的两条）。
14. `mac/difftest.sh`（r05-4）：允许清单从 12 份加到 240 份、用户从 150 个加到 600 个、每轮 2,400 组，只读、全域、全域加 `-connect-create` 各一轮。`difftest` 改了两处：在测试命名空间里补建 `default` ServiceAccount（envtest 没有控制器，否则建 Pod 的请求被 ServiceAccount 准入拒绝，是与授权无关的伪差异）；结果文件记下本轮参数与带选择器规则的份数。
15. `mac/latency.sh`（r05-1）：冷缓存延迟复测，参数同服务器第二轮（2,000 个命名空间、20,000 个 RoleBinding、清单 5,000 项、每格 1,200 个样本、12 轮）。
16. `mac/extscale.sh`（r05-3）：RFC 0003 §8.7 的回调规模复测，组按限名（清单 1,000 项）与不限名各测，用户数 500，另在不限名下测 50 与 5,000 个用户。`t-extscale-lat.sh` 加了 `USERS` 参数。

结果文件在分支的 `spikes/05-impersonation/results/`：服务器上的在根下，Mac 补测的在 `results/mac/`，复核者在 Mac 上复现的原始输出在 `results/mac-review/`（差分测试的结果文件只保留了前 20 组明细与全部不一致的组）。

## 5. 结果

### 第 1 条：只凭两类受限动词，代理请求是否全部可用

满足。

- 成员集群（m1）的 `console` 身份只有 `impersonate:user-info`（users、uids、组清单、按值的附加信息）与 `impersonate-on:user-info:<八个动词>`（资源通配、动词逐个列出），没有旧 `impersonate`。kubectl 全工作流经网关 → 隧道 → agent 23/23 通过（表后注）。审计里经 agent 的全部成功请求 `authenticationMetadata.impersonationConstraint` 都是 `impersonate:user-info`，没有一次落到旧模式（m1 276 次、hub 343 次；hub 一栏含 `/apis` 与 `/clusters/hub` 两条路径）。门控关的 m2 上 163 次都是旧模式（`impersonationConstraint` 为空）。
- 发现类的非资源请求（`/api`、`/apis`、`/openapi/v3`、`/version`）按 `impersonate-on:user-info:get` 加 `nonResourceURLs` 授权。把 mcp 上限里的这条规则去掉、换一个新的发现缓存目录后，`kubectl api-versions` 失败，`get --raw /version` 返回 `cannot impersonate-on:user-info:get path "/version"`；恢复后正常（`results/discovery-nonresource.txt`）。kubectl 的发现缓存会掩盖这一点：用旧缓存时 `get pods` 仍然成功。
- exec、端口转发：kubectl 1.37 默认走 WebSocket，请求是 `GET pods/<名>/exec`、`GET pods/<名>/portforward`，`impersonate-on` 检查的动词是 `get`；回落到 SPDY 时是 `POST`，动词是 `create`。另外，kube-apiserver 对 `GET` 方式的 exec 在处理器里还要查被模拟用户的 `create`（只有 `get` 的用户得到消息为空的 403，实测见第 6 条）。所以：impersonator 对这两个子资源，WebSocket 客户端要 `impersonate-on:user-info:get`，SPDY 客户端要 `create`，两种都要支持就两个都给；用户本人对 exec 要 `get` 与 `create`（内置的 `edit` 都有）。attach 与端口转发的处理器是否同样另查 `create`，本项没有单独测（推断同理）。
- hub 路径：`/apis` 上 widgets 的 apply（客户端与服务端）、get、list、watch、patch、delete，审批对象的创建与批准，都只凭两类受限动词完成（`results/hub.txt`，38/38）。
- mcp 与扩展回调：允许清单内的读、写清单内的写都成功；清单外（Secret、exec、建 Deployment）都被 `impersonate-on` 拒绝（`results/member-m1.txt` 第一段）。

| 工作流（经网关，`scripts/t-kubectl.sh`） | m1 主路径 | hub 的成员路径（Hub 类型） | m2 回退档 (a2) | m2 回退档 (a1) |
|---|---|---|---|---|
| 发现（api-versions、api-resources、version、explain） | 通过 | 通过 | 通过 | 通过 |
| apply（客户端、服务端）、diff | 通过 | 通过 | 通过 | 通过 |
| rollout status、get -w（watch） | 通过 | 通过 | 通过 | 通过 |
| logs | 通过 | 通过 | 通过 | 通过 |
| logs -f | 通过（见注） | 通过（见注） | 通过 | 通过 |
| exec、exec -i | 通过 | 通过 | 通过 | 通过 |
| port-forward | 通过 | 通过 | 通过 | 通过 |
| auth whoami、can-i、can-i --list | 通过 | 第一次不通过，补授权后通过（见下） | 通过 | 通过 |
| events、secrets、scale、label、delete | 通过 | 通过 | 通过 | 通过 |
| 合计 | 23/23 | 19/23 → 23/23 | 23/23 | 23/23 |

注：服务器 inotify 用满时，m1 与 hub 的 `logs -f` 收到首行之后，kubelet 在流里返回 `failed to create fsnotify watcher: too many open files`，流提前结束（§3；`results/kubectl-*-inotify-full.txt`）。之后 root 的 inotify 实例回落到 489 个（上限 512），两条路径重跑都是 23/23，经网关的 `logs -f` 每秒一行持续到达（`results/logs-follow.txt`）。

Hub 类型集群的成员路径第一次跑时，`auth whoami`、`auth can-i`、`auth can-i --list` 被拒：`cannot impersonate-on:user-info:create resource "selfsubjectaccessreviews"`。原因是这组身份的上限收窄到环境命名空间，集群级的自查类接口（`selfsubjectreviews`、`selfsubjectaccessreviews`、`selfsubjectrulesreviews`）没有授予。补上这三个资源的 `impersonate-on:user-info:create`（`manifests/hub/04-hubtype-ceiling.yaml`）后通过（`results/kubectl-hub-alice-before-selfreview.txt` 与 `kubectl-hub-alice.txt`）。这三个接口只返回用户自己的信息。

### 第 2 条：附加信息能否到达成员集群与 hub 的审计和准入；请求 ID 能否到达审计

满足。

审计（`v05 correlate`，网关审计逐条对 apiserver 审计；`results/audit-gw1.json`、`audit-gw2.json`）：

| 网关 | 下游请求 | 到达 apiserver | `auditID == jti` 且 `requestURI` 一致 | 其中 impersonation 成功 | 附加信息的通道正确 | mcp 的客户端与工具正确 | 扩展回调的 `extension` 正确 | 在 impersonation 一步被拒 |
|---|---|---|---|---|---|---|---|---|
| 主网关（m1、hub、m2） | 848 | 824 | 824/824 | 782 | 782/782 | 54/54 | 6/6 | 42 |
| (h1) 网关（m2 充当 hub） | 40 | 39 | 39/39 | 39 | 39/39 | 11/11 | — | 0 |

没有到达 apiserver 的 25 个请求：agent 拒绝平台组（hub，6 个）、回退档的 mcp 过滤（m2，12 个）、没有回调身份的扩展（m1，2 个）；网关拒绝非平台组的 `/apis`（4 个）与单集群部署下未注册的集群（1 个）。到达的请求里有 24 个是 exec 与端口转发的升级请求，`auditID` 同样等于 `jti`。

- 每个到达 apiserver 的下游请求，审计事件的 `auditID` 都等于网关签发的 `jti`，`requestURI` 等于网关去掉 `/clusters/<名>` 前缀后的请求目标。exec、端口转发（升级请求）、watch、流式日志也是如此。
- 被模拟成功的请求，`impersonatedUser.extra` 里带全部附加信息：通道、凭据类别、path，mcp 请求另带 `mcp-client` 与 `mcp-tool`，扩展回调另带 `extension`。
- 在 impersonation 一步被拒绝的请求（上限之外、值不被允许），审计事件里没有 `impersonatedUser`，也就没有附加信息；`user` 是发起 impersonation 的 ServiceAccount，`auditID` 照样是 `jti`。这类事件靠身份名区分通道（`console`、`mcp`、每扩展的身份名字各不相同）。
- 隧道（remotedialer）、网关的反向代理、agent 的 `UpgradeAwareHandler` 都没有改写 `Audit-ID`。apiserver 的响应头 `Audit-Id` 也等于 `jti`；网关审计里少数升级请求没记到它，原因应是原型的响应包装在 101 之后拿不到响应头（推断），不影响 apiserver 审计。

`Audit-ID` 与 `Impersonate-*` 的边界（`results/headers.txt`）：

| 用例 | 结果 |
|---|---|
| 经网关的请求带 `Audit-ID: forged-audit-id-0001`、`Impersonate-User: system:admin`、`Impersonate-Group: system:masters` | 200；成员集群审计里没有 `forged-audit-id-0001`，事件的 `auditID` 是网关生成的 `jti`；被模拟的用户是断言里的 `matr:user:alice`，组里没有 `system:masters` |
| 直接调用 agent 内层端点，`Audit-ID` 与断言 `jti` 不等 | 400，`Audit-ID … 不等于断言的 jti` |
| 不带 `Audit-ID` | 400 |
| 带 `Impersonate-Group` | 400，`入站请求带 Impersonate-* 头` |
| `Audit-ID == jti`（对照） | 200，响应头 `Audit-Id` 等于 `jti` |

准入（`request.userInfo.extra`）：

| 准入策略 | 集群 | 结果 |
|---|---|---|
| `scope=read` 拒写 | m1、m2 | `t-alice-pat-read` 建 ConfigMap 被拒，读照常 |
| mcp 通道、`mcp-client` 在名单里拒写 | m1 | `client-blocked` 建 ConfigMap 被拒，消息里带出 `mcp-tool` 的值；`client-a` 同一请求成功 |
| `path=member` 拒写平台组 | hub | 关掉 agent 的平台组拒绝后，成员路径对 widget 的 label 与 delete 被拒 |
| 删除 `risk=high` 的 widget 要 `reauth=true` | hub、(h1) | 没有 reauth 被拒，带 reauth 成功 |
| 批准人不得是申请人 | hub（比较用户名）、(h1)（比较 `matrspace.com/user`） | 管理员批准自己的被拒，批准 alice 的成功 |
| 回退档按通道拒绝 mcp 写 | m2 | 绕过 agent、以 mcp 身份直接写 ConfigMap 被拒（422） |

流式日志的持续送达：inotify 有余量时，经网关 `/clusters/m1` 与 `/clusters/hub` 的 `kubectl logs -f` 6 秒内收到 7 行，间隔约 1 秒，与工作负载的输出节奏一致（`results/logs-follow.txt`）；网关与 agent 两层代理都按 `FlushInterval=-1` 立即刷出。

### 第 3 条：受限 impersonation 能否按资源收窄

满足。mcp 身份的上限只列 `pods`、`pods/log`、`services`、`configmaps`、`events`、`namespaces`、`nodes`、`persistentvolumeclaims` 与 apps 的四种工作负载的读动词时：用户本人能读的 Secret，经 mcp 读与 list 都被拒（`cannot impersonate-on:user-info:get resource "secrets"`）；exec 被拒；写清单只放 ConfigMap 时，建 ConfigMap 成功、建 Deployment 被拒。按命名空间收窄同样成立：Hub 类型集群上成员角色的上限经 RoleBinding 只授予在环境命名空间里，平台管理员经成员路径读 `kube-system`、`matr-platform` 的 Secret、在 `kube-system` 建 Pod 都被拒，尽管他本人的 RBAC 允许。

### 第 4 条：带域名前缀的附加信息键在 RBAC 里怎样写才能按值限定

写法：资源 `userextras/<键>`（例如 `userextras/matrspace.com/channel`），`resourceNames` 列出允许的值，在 `authentication.k8s.io` 组，动词 `impersonate:user-info`（旧模式为 `impersonate`）。RBAC 把 `userextras/matrspace.com/channel` 当作“资源/子资源”整串精确匹配，键里的 `/` 不影响匹配；`userextras/*` 不是通配（RBAC 只有 `*` 与 `*/<子资源>` 两种通配），要放开全部键只能写资源 `*`。

| 用例（以 impersonator 直接请求 apiserver） | 期望 | 结果 |
|---|---|---|
| console 写 `channel=mcp`；mcp 写 `channel=console` | 拒绝 | 403，`cannot impersonate:user-info resource "userextras/matrspace.com/channel"`，`details.name` 是被拒的值 |
| 共用 console 写 `credential=extension`、带 `extension` 键 | 拒绝 | 403 |
| 扩展 demo 的身份写 `extension=demo` / `other` / 两个值 | 允许 / 拒绝 / 拒绝 | 200 / 403 / 403 |
| 扩展 demo 的身份写 `credential=session` | 拒绝 | 403 |
| 成员侧写 `path=hub`、`reauth=true`；hub 侧写 `path=member`；hub 的 mcp 写 `reauth=true`；mcp 写 `approval` | 拒绝 | 403 |
| hub console 写 `reauth=true` | 允许 | 200 |
| 键写成大写（`matrspace.com/Channel=console`） | — | 200：请求头名不区分大小写，apiserver 把键转成小写后授权，等同小写的键；`matrspace.com/Channel=mcp` 照样 403 |
| 旧模式（m2，门控关）下 console 写 `channel=mcp` 等 | 拒绝 | 403（`cannot impersonate resource "userextras/…"`） |

RFC 0003 §8.7 判定标准第 1 条（`extension` 钉成单一值）满足。

### 第 5 条：两步探测与运行期拒绝的分类

| 集群 | 第 1 步（console 自问两个动词） | 第 2 步（模拟探测身份调 SelfSubjectReview） | 判定 |
|---|---|---|---|
| m1（门控开） | 允许 | 201，用户名、UID、组、附加信息原样回显 | 受限 impersonation 可用 |
| m2（门控关，受限规则已下发） | 允许 | 403，`cannot impersonate resource "users" in API group ""` | 不可用，可以进入回退档 |
| m2（已切到回退档规则） | 不允许 | — | 规则没有下发：配置错误（切档之后再探测就是这个结果，符合 §9.3 的表） |

运行期拒绝的 status 能区分三类，但只能靠消息里的动词串加 `details`（status 没有结构化的“动词”字段）：

| 类别 | `details` | 消息里的动词 |
|---|---|---|
| 某个组或附加信息的值不被允许 | `group=authentication.k8s.io`，`kind=groups` 或 `userextras`，`name=被拒的值` | `impersonate:user-info` |
| 上限之外（不是配置漂移） | `kind=目标资源` | `impersonate-on:user-info:<动词>` |
| 受限 impersonation 不可用（旧过滤器） | `group=""`，`kind=users` 或 `groups` | `impersonate` |

一个要处理的上游行为：apiserver 按发起者的用户名记住“上次成功的 impersonation 模式”（`modeIndexCache`，LRU 一万项，没有 TTL），下次先试那个模式，失败时返回的是那个模式的错误。实测给 mcp 身份误绑旧 `impersonate`、成功一次、再解除误绑后，门控开的 m1 上 mcp 的拒绝消息变成旧模式的 `cannot impersonate resource "users"`，直到这个身份经受限模式成功一次才恢复（`results/probe-m1-*.json`）。所以“旧动词形式的拒绝”在门控开的集群上也可能出现，原因是该身份近期被误绑过旧动词。按 §9.3 的处理（触发一次限流的重新探测）正好覆盖：重新探测加 §9.2 的自检会发现误绑。

### 第 6 条：mcp 读方向的排除与“复刻”的差分测试

做法（按复核意见 r05-4 更正了初版的描述）：`v05 difftest` 先建 `-mcp` 份允许清单（每份对应一个 mcp 身份，2–6 条 `impersonate-on` 规则，含子资源、按资源名、命名空间内 Role）与 `-users` 个用户的 RBAC（1–4 条规则，含按资源名、子资源、聚合角色、约四分之一绑定到组）。每份允许清单以 1/3 的概率另带一条经 webhook 按选择器放行的规则，每个用户以 1/5 的概率带一条。然后每组从中随机各取一份允许清单与一个用户，再生成一个请求（动词、组、资源、子资源、命名空间、名字、标签与字段选择器；写请求带 `dryRun=All`），请求三分之一取自所选用户的规则、三分之一取自所选允许清单的规则、其余完全随机。初版写的“每组随机生成一个允许清单、一个用户的 RBAC”不准确：服务器上三轮都用默认值，允许清单 12 份、用户 150 个，1,200 组在其中重复取用；带选择器规则的允许清单期望约 4 份，原结果文件没有记下实际份数。

真实结果：mcp 身份模拟该用户向 apiserver 发这条请求，任何 403 算拒绝。复刻：以只能建 SubjectAccessReview 的缓存身份发两次访问检查（用户；mcp 身份加 `impersonate-on:user-info:<动词>`），两者都允许才算允许。属性由 apiserver 的 `RequestInfoFactory` 从同一个 URL 解析。

跑的顺序（初版没有写）：服务器上先跑全域（种子 20261115）。第一次把消息里不含 `cannot` 的 403 当作“不是授权拒绝”，得到 1,200/1,200（`results/difftest-1200.json`）；随后改为“任何 403 都算拒绝”，同一种子 1,197/1,200（`difftest-all-strict.json`）。看到这 3 组不一致之后，才把请求域按 `/query` 理解，加了 `-reads-only`（只生成 GET，且路径不含 `/exec`；请求池里只有 exec 这一种连接类子资源）与 `-connect-create`。

| 环境 | 种子 | 允许清单 / 用户 / 组数 | 请求域 | 复刻规则 | 一致 | 含选择器 | 含子资源 | 按名字的 list/watch |
|---|---|---|---|---|---|---|---|---|
| 服务器 | 20261116 | 12 / 150 / 1,200 | 只读 | RFC 0001 §5.4 第 5 点原样 | 1,200/1,200 | 339 | 354 | 127 |
| 服务器 | 20261115 | 12 / 150 / 1,200 | 全域：八个动词与 exec、token 等子资源 | 原样 | 1,197/1,200 | 190 | 439 | 47 |
| 服务器 | 20261115 | 同上 | 同上 | 对 `GET` 的 exec/attach/portforward 另查用户的 `create` | 1,200/1,200 | 190 | 439 | 47 |
| Mac（复核者） | 31337 | 12 / 150 / 1,200 | 只读 | 原样 | 1,200/1,200 | 326 | 322 | 120 |
| Mac（复核者） | 31338 | 12 / 150 / 1,200 | 全域 | 原样 | 1,195/1,200（4 组 GET exec，1 组 envtest 伪差异） | 175 | 417 | 42 |
| Mac（复核者） | 31338 | 同上 | 同上 | 另查 `create` | 1,199/1,200（只剩那组伪差异） | 175 | 417 | 42 |
| Mac（补测） | 20261201 | 240（80 份带选择器规则）/ 600（116 个）/ 2,400 | 只读 | 原样 | 2,400/2,400 | 738 | 651 | 244 |
| Mac（补测） | 20261202 | 240（91 份）/ 600（117 个）/ 2,400 | 全域 | 原样 | 2,399/2,400（1 组 GET exec） | 391 | 810 | 113 |
| Mac（补测） | 20261202 | 同上 | 同上 | 另查 `create` | 2,400/2,400 | 391 | 810 | 113 |

结果文件：服务器 `results/difftest-*.json`；复核者 `results/mac-review/difftest-*-mac.json`；补测 `results/mac/mac-difftest-*.json`（文件里有 `params`）。复核者那组伪差异是 envtest 没有 `default` ServiceAccount，建 Pod 被准入拒绝；补测已在测试命名空间里补建，没有再出现。

全域的不一致全部是 `GET pods/<名>/exec`（服务器 3 组、复核者 4 组、补测 1 组）：用户有 `get`、没有 `create`，复刻判允许，真实请求得到消息为空的 403。单独复现：只有 `get` 的用户 `GET …/exec` 得到空消息的 403，只有 `create` 的用户得到 `cannot get resource "pods/exec"`，两者都有才进入处理器（404）。这是 kube-apiserver 在处理器里对 `GET` 方式的 exec 另查 `create` 的行为，SubjectAccessReview 看不到。`/query` 不转发连接类子资源。

判定：**按 `/query` 的请求域满足**：只读请求三轮共 4,800 组，复刻全部一致，其中允许清单加到 240 份的一轮 2,400/2,400。**全域不满足**：差异已定位到 `GET` 方式的连接类子资源，复刻补上“另查 `create`”后全域也一致。受限 impersonation 能按资源收窄（第 3 条），按 §12.1 取允许清单；§5.4、§11.4 的 mcp 上限检查取“访问检查复刻 `impersonate-on`”。这个判定依赖“请求域是 `/query` 的读请求”这一解释，建议 A 线在 §16 第 3 点里写明（§7）。附带的条件：若以后有路径要用访问检查预判连接类子资源，须对 `GET` 另查 `create`。

### 第 7 条：Hub 类型的 Cluster，成员路径读写不到平台 API 组

满足，单集群部署（网关只注册 hub）与多集群部署（注册三个集群）各跑一遍，结果相同（`results/hub.txt`、`hub-single.txt`，各 38/38）。

| 层 | 用例 | 结果 |
|---|---|---|
| agent | 经 `/clusters/hub` 读、写 `tenant.matrspace.com` 的 widget | 403（agent 拒绝，提示改用 `/apis`）；`/apis/<平台组>/<版本>` 的发现文档（非资源请求）放行 |
| 准入 | 关掉 agent 的拒绝，平台管理员经成员路径 label、delete 落在环境命名空间里的 widget | 被 `path=member` 的准入策略拒绝 |
| 读 | 同上，get | 成功：准入管不到读，RBAC 也挡不住（成员角色在环境命名空间里是通配上限、管理员本人有平台组权限）。这正是 RFC 0001 §9.5 要求 agent 拒绝读的原因 |
| 上限 | 平台管理员经成员路径读 `kube-system`、`matr-platform` 的 Secret，在 `kube-system` 建 Pod | 403（`impersonate-on`），尽管他本人有 cluster-admin |
| 钉值 | hub 侧身份写 `path=member`、成员侧身份写 `path=hub` | 403 |

### 第 8 条：组是否限名、组数上限、候选 A 与 B 的缓存命中

做法（`pkg/latency`）：`v05-scale` 上先建 2,000 个命名空间、20,000 个 RoleBinding（§10.3 的预算，绑定到随机的平台组），再建三种 impersonator：组不限名（`imp-open`）、组按 `resourceNames` 限名且清单 1,000 项（10 片，每片 100 项）与 5,000 项（50 片），另有一个不做 impersonation 的身份作基线。附加信息按值钉死。请求是读一个 ConfigMap，单连接顺序发出，按“配置 × 组数 × 场景”交错，每轮打乱顺序。场景：

- cold：每个请求换一个用户名，两层缓存都不命中（判定标准要的冷缓存）；
- inner：同一用户、每次读不同的对象，只命中“可模拟谁”那一层；
- outer：同一用户、同一请求，整体命中（候选 A 下同一用户的重复请求）；
- reqid：同一用户，附加信息里每次带不同的请求 ID（候选 B），两层都不命中；
- direct：不做 impersonation 的同一请求（基线）。

另从 apiserver 的指标取每格的授权检查次数与 impersonation 过滤器耗时（`apiserver_impersonation_authorization_attempts_total`、`apiserver_impersonation_attempts_duration_seconds`），它们只计 impersonation 过滤器本身，不含网络与 apiserver 其余处理，但仍受 CPU 争用影响。共跑三轮：第一轮全场景每格 400 个样本；第二轮 cold 与 reqid 每格 1,200 个样本；第三轮只测 cold、每格 600 个样本，另取过滤器耗时的直方图（第三轮时 `v05-scale` 上已多了第 9 条的 42 个回调身份及其绑定）。

冷缓存（第二轮，每格 1,200 个样本；`results/latency-focused.json`）：

| 每请求组数 | 断言字节数 | 检查次数：不限名 / 限名 | 过滤器均值：不限名 | 限名 1,000 | 限名 5,000 | 端到端 P99：基线 | 不限名 | 限名 1,000 | 限名 5,000 |
|---|---|---|---|---|---|---|---|---|---|
| 16 | 1,662 | 6 / 22 | 1.45 ms | 3.20 ms | 6.60 ms | 77.3 ms | 64.6 ms | 64.3 ms | 93.6 ms |
| 64 | 4,350 | 6 / 70 | 1.19 ms | 8.90 ms | 13.65 ms | 53.9 ms | 54.0 ms | 175.8 ms | 144.5 ms |
| 100 | 6,366 | 6 / 106 | 1.19 ms | 13.03 ms | 26.51 ms | 67.4 ms | 57.1 ms | 102.4 ms | 240.0 ms |
| 256 | 15,102 | 6 / 262 | 1.79 ms | 26.40 ms | 50.08 ms | 85.9 ms | 60.2 ms | 155.4 ms | 276.6 ms |

第三轮（每格 600 个样本，`results/latency-hist.json`）补测了 impersonation 过滤器耗时直方图的 P99。直方图的桶是 1、2、4、8、16、32… ms，表里是 P99 所在桶的上界：

| 每请求组数 | 过滤器 P99（上界）：不限名 | 限名 5,000 | 端到端 P99 增量（相对基线）：不限名 | 限名 5,000 |
|---|---|---|---|---|
| 16 | ≤ 8 ms | ≤ 32 ms | −17.9 ms | −2.0 ms |
| 64 | ≤ 8 ms | ≤ 128 ms | +22.8 ms | +83.5 ms |
| 100 | ≤ 16 ms | ≤ 128 ms | +16.7 ms | +129.3 ms |
| 256 | ≤ 16 ms | ≤ 256 ms | +8.2 ms | +138.0 ms |

不限名时端到端 P99 增量三轮的值（16 / 64 / 100 / 256 个组）：第一轮 −18.7 / +8.9 / −3.8 / +8.3 ms，第二轮 −12.7 / +0.1 / −10.3 / −25.7 ms，第三轮 −17.9 / +22.8 / +16.7 / +8.2 ms。同一配置在三轮之间差到 ±25 ms，而且组数少的档反而出现过更大的增量，说明这个量在这台服务器上由排队噪声主导。

读法：

- 检查次数与上游源码一致：不限名时组只做一次通配检查；限名时通配不通过，逐组检查，共组数加 1 次（RFC 0001 附录 A 第 2 条）。其余 5 次是用户名、`impersonate-on` 与三个附加信息值（不足 4 个，不走通配）。
- 端到端 P99 的噪声很大：同一个不做 impersonation 的请求，四行的基线 P99 在 54–86 ms 之间。服务器负载均值 30–60（16 核），P99 主要是排队。所以小于约 30 ms 的 P99 差异在这里分辨不出来；过滤器耗时是更干净的信号。
- 限名的代价随组数与清单分片数线性增长：每次组检查都要遍历 ClusterRoleBinding 与命中的分片角色，5,000 项（50 片）约是 1,000 项（10 片）的两倍。

复核后在 Mac 的 envtest 上复测（复核意见 r05-1）。同一个原型二进制，参数同服务器第二轮：2,000 个命名空间、20,000 个 RoleBinding、清单 5,000 项分 50 片、冷缓存、每格 1,200 个样本、12 轮交错，每请求的检查次数与服务器相同（100 个组时 106 次）。复核者跑了两遍（`results/mac-review/latency-focused-mac.json`、`latency-cold-mac-2.json`），补测跑了一遍（`results/mac/mac-latency-cold.json`）：

| 环境 | 每请求组数 | 过滤器均值：不限名 / 限名 5,000 | P99：基线 / 不限名 / 限名 5,000 | 限名相对不限名 | 限名相对基线 | 不限名相对基线 |
|---|---|---|---|---|---|---|
| 服务器第二轮 | 100 | 1.19 / 26.51 ms | 67.4 / 57.1 / 240.0 ms | +182.9 ms | +172.6 ms | −10.3 ms |
| Mac 复核者第一遍 | 100 | 0.04 / 1.03 ms | 3.93 / 4.45 / 6.18 ms | +1.73 ms | +2.25 ms | +0.52 ms |
| Mac 复核者第二遍 | 100 | 0.04 / 1.06 ms | 4.14 / 4.14 / 7.00 ms | +2.86 ms | +2.86 ms | 0.00 ms |
| Mac 补测 | 100 | 0.04 / 0.93 ms | 0.28 / 0.47 / 2.76 ms | +2.30 ms | +2.48 ms | +0.18 ms |
| 服务器第二轮 | 256 | 1.79 / 50.08 ms | 85.9 / 60.2 / 276.6 ms | +216.4 ms | +190.7 ms | −25.7 ms |
| Mac 复核者第一遍 | 256 | 0.05 / 2.46 ms | 4.02 / 4.15 / 11.21 ms | +7.06 ms | +7.19 ms | +0.13 ms |
| Mac 复核者第二遍 | 256 | 0.06 / 2.49 ms | 4.04 / 4.83 / 10.23 ms | +5.40 ms | +6.19 ms | +0.78 ms |
| Mac 补测 | 256 | 0.05 / 2.28 ms | 0.29 / 0.65 / 6.77 ms | +6.12 ms | +6.48 ms | +0.37 ms |

Mac 上三遍的基线 P99 不同（复核者两遍约 4 ms，补测约 0.3 ms），原因没有查（推断：同机其他负载的时段不同）；两两相减后的增量三遍一致。限名时 16、64 个组一档在 Mac 上相对基线的增量都不超过 2 ms（三遍）。

判定：

- 组是否限名：**无法判定**，结论随环境翻转。清单 5,000 项、100 个组、冷缓存，限名相对不限名的 P99 增量在服务器上是 +182.9 ms（第一轮 +71.2 ms），在 Mac 上是 +1.73、+2.86、+2.30 ms，阈值 5 ms。过滤器耗时在两种环境之间差约 25 倍，而这条标准是一个没有参考环境的绝对阈值。按检查次数折算：限名比不限名每请求多约 100 次检查，Mac 上每次约 10 µs，服务器上约 250 µs，5 ms 的阈值大致对应每次 50 µs（推断：只按均值折算，没有计 P99 的尾部）。生产集群的控制面落在两者之间的哪里，本项回答不了。按复核意见，在 A 线给这条标准补上参考环境（CPU 档次与负载上限，或改为相对于基线的比例）并重测之前，维持 RFC 的工作假设（组限名）。初版的“不满足，取不限名”与“即使按负载打几折，增量也是标准的数倍”撤回：后一句是推断，与 Mac 上的实测不符。
- 组数硬上限：**无法判定**，随组规则与环境而定。断言体积一项都满足（256 个组 15,102 字节，小于 64 KiB）。P99 一项：不限名时两种环境都取 256（服务器三轮 +8.3、−25.7、+8.2 ms，噪声大；Mac 三遍 +0.13、+0.78、+0.37 ms）。限名（维持的工作假设）时，服务器上 64 与 256 两档三轮都超过 10 ms（+65.5 到 +190.7 ms），16 档 +2.2、+16.3、−2.0 ms，按“三档都不满足就取 16”取 16；Mac 上 256 档 +7.19、+6.19、+6.48 ms，取 256。维持工作假设 256，与上一条一起在参考环境里重测。RFC 0001 §10.4 写明“256 这个数值随 §9.2 的限名结论一起定”，两条要一起定。

候选 A 与 B 的缓存命中（第一轮，每格 400 个样本；`results/latency-full.json`；过滤器均值，括号里是每请求的检查次数）：

| 每请求组数 | 不限名：A 整体命中（outer） | 不限名：B（reqid） | 限名 5,000：A 整体命中 | 限名 5,000：B |
|---|---|---|---|---|
| 16 | 0.21 ms（0.1） | 1.73 ms（8） | 0.25 ms（0.4） | 6.68 ms（24） |
| 64 | 0.24 ms（0.1） | 2.54 ms（8） | 0.72 ms（1.4） | 21.99 ms（72） |
| 100 | 0.34 ms（0.1） | 1.80 ms（8） | 0.94 ms（2.1） | 29.02 ms（108） |
| 256 | 0.78 ms（0.1） | 3.13 ms（8） | 1.89 ms（5.1） | 66.09 ms（264） |

B 下每个请求都要重做全部检查（不限名时 8 次：多出的是请求 ID 这个键，附加信息值到了 4 个，先做一次不会通过的通配检查）。256 个组下 B 的过滤器均值，不限名 3.13 ms、限名 66.09 ms；端到端 P99 分别是 70.2 ms 与 195.4 ms（同轮基线 53.0 ms）。§3.3 要求取 B 时附上的数据就是这一组；本项取 A。

### 第 9 条：每个扩展一对回调身份的规模（RFC 0003 §8.7 第 2 条）

做法（`pkg/latency/ext.go`、`scripts/t-extscale.sh`、`t-extscale-lat.sh`、`t-extscale-open.sh`）：两个 agent 同时运行，基线只有共用的 `console`、`mcp` 两个身份，候选 A 另有 20 个扩展各一对（共 42 个身份）。负载按 RFC 0003 写定：每秒 50 个代理请求，500 个用户、每人 64 个组，基线全部是直接请求，候选 A 回调与直接各半。测量点是 agent 自己记录的“收到请求到成员 apiserver 返回”。交错 5 轮，每轮先对基线打 60 秒、再对候选 A 打 60 秒，样本跨轮累计。组按两种规则各测一轮：限名（清单 1,000 项，在 v05-m1 上）与不限名（当时第 8 条的结论，在 v05-scale 上；第 8 条现已改为“无法判定”，两种规则都要看）。负载里的“500 个用户”是本项自定的参数，RFC 0003 §8.7 没有写（见下文“读法”）。

| 组规则 | 基线（直接请求）P50 / P99 / 均值 | 候选 A 直接请求 | 候选 A 回调请求 | 回调 P99 − 基线 P99 | 回调均值 − 基线均值 |
|---|---|---|---|---|---|
| 不限名 | 10.9 / 96.3 / 17.3 ms（15,000 个） | 11.7 / 104.2 / 18.0 ms（7,447 个） | 12.7 / 116.3 / 19.4 ms（7,553 个） | +20.0 ms | +2.1 ms |
| 限名 1,000 项 | 22.5 / 299.1 / 38.6 ms | 24.0 / 447.1 / 47.8 ms | 27.4 / 500.7 / 56.4 ms | +201.7 ms | +17.8 ms |

令牌维护（候选 A 的 agent 连续运行 20 分钟，`results/extscale-a-t0.json`、`extscale-a-t20m.json`）：

| 项 | 结果 | 上限 |
|---|---|---|
| agent 常驻内存（RSS）增加 | 空闲时 +0.7 MiB（28.5 → 29.2）；负载后 +0.3 MiB；交错测时 −1.1 / +0.5 MiB | 20 MiB |
| TokenRequest | 启动 42 次，之后每 8 分钟一轮 42 次（600 秒令牌、到期前 2 分钟换新）：20 分钟内 126 次；稳态折算每小时 315 次 | 400 次 |

读法：

- 回调请求比直接请求慢，主要原因是缓存被身份切碎：上游的两层缓存键都含发起者身份，同一个用户经 40 个回调身份进来，就要各自冷启动一次。组限名时每次冷启动约 70 次检查，所以差距放大到 P99 +201.7 ms；不限名时冷启动只要 6–8 次检查（回调多一个 `extension` 键，附加信息值到 4 个，先做一次不会通过的通配检查），差距缩到均值 +2.1 ms、P99 +20.0 ms。
- 同一个 agent 上候选 A 的直接请求与基线是同一类请求，P99 也差了 7.9 ms，说明这台服务器上 P99 的噪声在 ±10 ms 量级，+20.0 ms 里有一部分是噪声；但均值与 P50 的差（+2.1 ms、+1.7 ms）同向，回调确有额外开销。

复核后在 Mac 的 envtest 上复测（复核意见 r05-3；`scripts/mac/extscale.sh`，结果 `results/mac/extlat-*-mac-*.json`，汇总 `extlat-mac-summary.txt`）。负载、身份与测量点同上，每种配置一套新的 envtest，没有 2,000 个命名空间与 20,000 个 RoleBinding。

| 环境与配置 | 基线（直接请求）P50 / P99 / 均值 | 候选 A 直接请求 | 候选 A 回调请求 | 回调 P99 − 基线 P99 | 回调均值 − 基线均值 |
|---|---|---|---|---|---|
| 服务器，不限名，500 个用户，5 轮 | 10.9 / 96.3 / 17.3 ms | 11.7 / 104.2 / 18.0 ms | 12.7 / 116.3 / 19.4 ms | +20.0 ms | +2.1 ms |
| 服务器，限名 1,000 项，500 个用户，5 轮 | 22.5 / 299.1 / 38.6 ms | 24.0 / 447.1 / 47.8 ms | 27.4 / 500.7 / 56.4 ms | +201.7 ms | +17.8 ms |
| Mac，不限名，500 个用户，5 轮 | 2.59 / 5.43 / 2.43 ms | 2.81 / 5.70 / 2.70 ms | 2.95 / 6.48 / 2.82 ms | +1.05 ms | +0.39 ms |
| Mac，限名 1,000 项，500 个用户，5 轮 | 4.50 / 14.28 / 4.69 ms | 4.77 / 14.60 / 4.84 ms | 5.63 / 15.42 / 5.53 ms | +1.14 ms | +0.84 ms |
| Mac，不限名，50 个用户，3 轮 | 3.12 / 5.71 / 2.95 ms | 3.19 / 4.83 / 3.04 ms | 3.37 / 5.67 / 3.28 ms | −0.03 ms | +0.33 ms |
| Mac，不限名，5,000 个用户，3 轮 | 3.28 / 5.90 / 3.12 ms | 3.32 / 5.37 / 3.15 ms | 3.41 / 5.74 / 3.28 ms | −0.16 ms | +0.16 ms |

用户数的影响（初版没有写）：“500 个用户”是本项自定的参数，RFC 0003 §8.7 没有写。按 50 QPS 算，每个用户每个通道约 0.05 次/秒，基线约四成请求命中 10 秒缓存（推断，按泊松到达估算），回调分散到 40 个身份上几乎都不命中；用户越少，基线越热，回调与基线的差距越大。所以在单次检查代价高的服务器上，这个参数直接影响结论。Mac 上单次检查只有约 10 µs，50、500、5,000 个用户三档的差距都在 ±0.2 ms 之内，看不出这个影响。令牌维护的两项（内存、TokenRequest 次数）只在服务器上测；Mac 上原型读不到进程的常驻内存（`/proc` 不存在），没有复测。

判定（RFC 0003 §8.7）：第 1 条满足（第 4 条）。第 2 条：令牌维护两项满足（服务器）；回调请求的 P99 增量一项**无法判定**，与第 8 条同理，结论随环境翻转：服务器上不限名 +20.0 ms、限名 +201.7 ms，超过 5 ms；Mac 上两种组规则都在 +1.1 ms 左右，满足。初版判“不满足”，证据被服务器的环境主导，撤回。第 1 条满足时，无论第 2 条如何都取候选 A，所以**取 A 不变**；只有“申明回调范围的扩展数上限 20”取决于第 2 条，改为临时值，待参考环境重测后再定。

### 第 10 条：回退档

技术部分（`results/fallback-a2.txt`、`fallback-a1.txt`、`kubectl-m2-a2.txt`、`kubectl-m2-a1.txt`）：

| 项 | (a2) | (a1) |
|---|---|---|
| kubectl 全工作流 | 23/23 | 23/23 |
| 新用户 bob 不改成员集群 RBAC 即可用 | 是 | 是 |
| 被模拟的用户名（审计、whoami） | `matr:proxy`；真实用户在 `extra["matrspace.com/user"]`，UID 是真实用户的 UID | 真实用户名 |
| 按平台用户名直接授予的 RoleBinding | 不生效 | 生效 |
| 附加信息按值钉死（旧动词 `impersonate` 加 `resourceNames`） | 成立 | 成立 |
| 组限名挡住清单外的组、`system:masters` | 成立 | 成立（旧模式不单独拒绝 `system:masters`，靠组限名） |
| 可模拟 `system:kube-controller-manager`、客户按用户名绑定的 cluster-admin 主体 | 不能（用户名只能是占位名） | 能，且以 mcp 身份同样能读 `kube-system` 的 Secret（旧 impersonation 没有“模拟时可做什么”） |
| `matrspace.com/user` 的取值 | 不能按值限定：impersonator 可以写任意真实用户 | 不适用 |
| mcp 读 Secret、写、exec（经 agent） | agent 过滤拒绝 | 同左 |
| mcp 写（绕过 agent） | 准入拒绝 | 同左 |
| mcp 读 Secret（绕过 agent） | 成功：读方向没有 apiserver 强制的上限 | 同左 |

agent 的 mcp 过滤要看子资源，不能只看动词：WebSocket 方式的 exec、端口转发是 `GET`，`RequestInfo` 的动词是 `get`。原型按“资源/子资源”的允许清单过滤，`pods/exec` 不在清单里，所以被拒。

威胁建模：见第 11 条。没有签署。

(h1)（`results/hub-h1.txt`，29/29）：hub 侧两个 impersonator 用旧 `impersonate`，组限名，用户名只能是 `matr:proxy`。经网关 `/apis` 的 widgets apply、get、list、watch、patch、delete，审批对象的创建与批准全部可用；批准人准入改读 `matrspace.com/user` 后，“管理员批准自己的”被拒、“批准 alice 的”成功；高危删除的 reauth 准入照常；mcp 的写（含创建审批对象）被准入拒绝。没有“模拟时可做什么”的后果也实测到了：hub console 身份带平台管理员组直接请求 apiserver，能读 `kube-system` 的 ConfigMap，上限只剩该组本人的权限；网关的 `/apis` 白名单在网关代码里，网关失守时不起作用。

(h1) 的补测（复核意见 r05-2）。初版只做了批准人、reauth、mcp 只读三类，§15“绑定的防提权与项目隔离（§10.1）”一行没有做，判定却写了“满足”。补测在 Mac 的 envtest 上进行（§4 第 13 步）：门控关的 `v05-m2` 按 (h1) 配置，门控开的 `v05-hub` 按主路径配置作对照，两边用同一套用例 `t-iam.sh`。原有的 `t-hub.sh` 在 envtest 上重跑：(h1) 29/29、主路径 27/27（不含成员路径一段，envtest 上没有 agent）。新用例的规则：两个项目 pa、pb，各有 hub 命名空间 `matr-proj-<UID>`；项目角色 admin（对 developer、operator 有 `bind`，对 admin 本身没有，好把防提权的两条分开测）、developer、operator（能写绑定、只对 developer 有 `bind`；能写审批对象的 status 但没有 `approve`）、测试用的 binder（对 admin 有 `bind`、不带 admin 的组）；防提权准入只看组与 `authorizer`，两种模式共用一份；比较用户身份的两条（申请人等于请求的用户、批准人等于请求的用户），主路径比较 `request.userInfo.username`，(h1) 比较 `matrspace.com/user`。

| 用例（经网关 `/apis`） | 期望 | 主路径 | (h1) | 拒绝来自 |
|---|---|---|---|---|
| A 的管理员在 A 绑定 admin（带角色组） | 允许 | 允许 | 允许 | — |
| binder 在 A 绑定 admin（不带角色组、有 `bind`） | 允许 | 允许 | 允许 | — |
| operator 在 A 绑定 developer（有 `bind`） | 允许 | 允许 | 允许 | — |
| operator 在 A 绑定 admin（**既不带该角色组、也没有 `bind`**） | 拒绝 | 拒绝 | 拒绝 | 防提权准入 |
| operator 把已有的 developer 绑定改成 admin | 拒绝 | 拒绝 | 拒绝 | 防提权准入（UPDATE） |
| developer 在 A 建绑定 | 拒绝 | 拒绝 | 拒绝 | RBAC |
| **A 的管理员在 B 建绑定** | 拒绝 | 拒绝 | 拒绝 | RBAC |
| **A 的管理员列出、读取 B 的审批对象** | 拒绝 | 拒绝 | 拒绝 | RBAC |
| **A 的管理员（带重新认证）批准 B 的审批对象** | 拒绝 | 拒绝 | 拒绝 | RBAC |
| A 的管理员列出 A 的审批对象 | 允许 | 允许 | 允许 | — |
| 开发者建审批对象，申请人是自己 / 写成别人 | 允许 / 拒绝 | 允许 / 拒绝 | 允许 / 拒绝 | 申请人准入 |
| B 的管理员批准：没有重新认证 / 用个人访问令牌 / 经 mcp | 拒绝 | 拒绝 | 拒绝 | 批准准入 / 批准准入 / 主路径 mcp 上限，(h1) mcp 只读准入 |
| B 的管理员批准时把批准人写成别人 | 拒绝 | 拒绝 | 拒绝 | 批准准入 |
| operator（能写 status、没有 `approve`）批准 | 拒绝 | 拒绝 | 拒绝 | 批准准入（`authorizer` 查 `approve`） |
| B 的管理员批准自己的（两人规则） | 拒绝 | 拒绝 | 拒绝 | 两人规则准入 |
| B 的管理员（带重新认证）批准开发者的 | 允许 | 允许 | 允许 | — |
| 合计 | | 23/23 | 24/24 | |

（(h1) 多一条，见下段。）结果在 `results/mac/mac-iam-main.txt`、`mac-iam-h1.txt`、`mac-hub-main.txt`、`mac-hub-h1.txt`。§15 这一行里另有两项原型没有对应的路径，没有测：查询项目 B 的指标（可观测访问代理）、经 `/ext` 调用项目 B 的 `scope: project` 路由。

两点读法：

- §10.1 的防提权准入只比较组（“请求者带目标角色的组”）与 `authorizer` 的 `bind` 检查，不比较用户名；(h1) 下组与 `authorizer` 看到的身份（占位名加真实的组）都照常，所以这条策略不用为 (h1) 改写。项目隔离靠 hub 命名空间与按组的 RBAC，同样不受占位名影响。要为 (h1) 改写的只有 §13 里比较用户身份的几条。
- 绕过网关、以 hub console 身份直接请求 apiserver：(h1) 下自报 `matrspace.com/user=zed` 并把批准人写成 zed，批准被放行；不带这个键则被拒（422，策略在缺值时拒绝）。主路径下自报用户名 zed 同样被放行，因为 hub 侧 `users` 也不限名。所以“准入看到的用户由网关决定”在主路径上同样成立，(h1) 改变的只是比较的字段。RFC 0001 §9.4 把“比较的正确性回到网关代码”列为 (h1) 的代价，这一句不准确（§7）。

### 第 11 条：威胁建模（待签署）

RFC 0001 §9.4 要求 A 线负责人与安全评审人在本项结束前签署，逐条写明接受或不接受。本项没有收到签署。下表列出各形态的风险与本项的实测证据，签署栏留空。

**2026-11-15 补注**：负责人按决定 D-1、D-2（[决定记录](decisions-2026-11-15.md)）代 A 线负责人与安全评审人签署，见下表签署栏；T8 是条件项，不签。签署后成员集群回退档维持 (b)。本条标题、上一段与报告其余各处“待签署”“没有签署”的说法是验证时的记录，不改；本项按未签署所做的判定（第 6 节）不变。

| # | 形态 | 风险 | 前提 | 损失上限 | 实测证据 | 缓解 | 接受 / 不接受（签署） |
|---|---|---|---|---|---|---|---|
| T1 | 主路径 (u1) 用户名不限名 | `console` 身份可模拟任意非节点、非 ServiceAccount 的用户名，含 `system:kube-controller-manager` 与客户按用户名绑定的主体 | agent 的前缀校验失效，或网关签出不带前缀的断言而 agent 没拒 | 这些主体的权限，经 `console` 的八个动词全部可用（实测读到 `kube-system` 的 Secret）；`mcp` 一侧仍受上限约束（实测 403） | `results/member-m1.txt` 第二段 | agent 前缀校验；§9.2 自检；纳管集群文档提醒不要按裸用户名授予高权限 | **不接受**（决定 D-2）：取 (u2)，成员集群上只能模拟占位名。2026-11-15 负责人代 A 线负责人与安全评审人签署 |
| T2 | 回退档 (a1) | 单一 ServiceAccount 可模拟任意用户名（同 T1），且没有“模拟时可做什么”，mcp 身份同样可以 | 同 T1 | 被模拟主体的全部权限，`console` 与 `mcp` 两个身份都可以 | `results/fallback-a1.txt` | agent 前缀校验、mcp 只读过滤、准入拒 mcp 写 | **不接受**（决定 D-1）：维持 (b)，(a1) 不取。2026-11-15 负责人代签 |
| T3 | 回退档 (a2) | 可模拟任意平台用户（这是代理的本意），模拟不了平台之外的用户名；但 `matrspace.com/user` 取值不受限，审计里的“真实用户”由 impersonator 自报 | hub 失守或 agent 失守 | 以任意平台组组合访问该集群，与主路径相同；审计归属可伪造 | `results/fallback-a2.txt` | 组限名；成员集群审计按 `user`（impersonator）与 `auditID` 关联到网关审计 | **不接受**（决定 D-1）：维持 (b)，(a2) 不取。2026-11-15 负责人代签 |
| T4 | 回退档（两种形态） | mcp 读方向没有 apiserver 强制的上限，只有 agent 代码过滤 | agent 代码缺陷或 agent 失守 | 用户本人可读的全部资源（实测绕过 agent 读到 Secret） | 同上 | 文档与界面写明保证弱于主路径 | **不接受**（决定 D-1）：维持 (b)。2026-11-15 负责人代签 |
| T5 | (a2) 的功能代价 | 按平台用户名直接授予的 RBAC 不生效；审计、whoami 显示占位名 | — | 可用性与可审计性，不是越权 | 同上 | 平台只按组编译 RBAC（总体设计 4.3 本来如此） | **不适用**（决定 D-1）：随 T2–T4 不接受，(a2) 不取。2026-11-15 负责人代签 |
| T6 | (h1) | hub 侧 impersonator 的上限是 hub 上全部平台组的权限之和；hub 审计是占位名；比较用户身份的准入改读不可限值的附加信息（主路径下 hub 侧 `users` 同样不限名，准入看到的用户同样由网关决定，这一点不是 (h1) 独有）；mcp 对 hub 只读，“仅经审批”的操作一律拒绝 | 网关失守 | 平台组权限之和；hub 注册为成员集群时含集群级角色组，可能等于 hub 失守（实测读到 `kube-system`） | `results/hub-h1.txt`；`results/mac/mac-iam-h1.txt`、`mac-iam-main.txt` 第五段 | 网关的 `/apis` 白名单（只防网关代码缺陷，不防网关失守）；准入改读 `matrspace.com/user` | **接受**（决定 D-1）：hub 落在回退档取 (h1)，签署只记录风险。2026-11-15 负责人代签 |
| T7 | (b) | 受限 impersonation 不可用的集群没有经平台的访问代理（`/clusters/{name}`）；1.35 上这个特性门控默认关，按 (b)，默认配置的 1.35 纳管集群都落在这里 | — | 功能缺失，不是越权 | — | 7.1 纳管档的能力栏改写 | **接受**（决定 D-1）：维持 (b)；去掉成员集群“平台管理员确认进入回退档”这一步，探测不通过即代理关闭、状态报原因。2026-11-15 负责人代签 |
| T8 | 主路径的组不限名（条件项：第 8 条已改为“无法判定”、维持限名，只在以后改取不限名时才需要签署这一条） | `console` 与 `mcp` 身份可模拟任意组名（`system:masters` 与空组名由受限模式自己拒绝），含 `system:` 开头的其他组与纳管集群里客户自己的组 | 同 T1 | 这些组的权限；`mcp` 仍受上限约束 | 组限名时这类组被拒（`results/member-m1.txt` 第二段的“组不在清单里”“模拟客户自己的组”）；不限名的规则在 `v05-scale` 上用于规模测量 | agent 前缀校验；§9.2 自检 | **不签**（决定 D-1，2026-11-15）：条件项 |

## 6. 结论

| 问题 | 结论 | 依据 |
|---|---|---|
| 受限 impersonation 与附加信息传递能否按 4.2 工作 | 能，主路径成立 | 第 1、2 条都满足 |
| §3.3 请求 ID 的传递 | 候选 A（`Audit-ID`）。agent 核对 `Audit-ID == jti`，不相等或缺失即拒绝 | 审计能用请求 ID 关联；隧道与两层代理都没有改写它；没有准入策略需要请求 ID |
| §9.2 通道等键的按值限定 | RBAC（`userextras/<键>` 加 `resourceNames`） | 第 4 条 |
| §9.2 用户名 (u1) / (u2) | (u1) 的残余风险已实测（T1），没有签署。§9.2 写“签署规则同 §9.4”，§9.4 的规则是到期未签署取保守项；按此类推取 (u2)（推断：§9.2 没有写明未签署时的默认项，须 A 线确认） | 第 10、11 条 |
| §9.2 组是否限名 | 无法判定。维持 RFC 的工作假设（限名），待 A 线给标准补上参考环境后重测 | 清单 5,000 项、100 个组、冷缓存，限名相对不限名的 P99 增量：服务器 +182.9 ms（第一轮 +71.2 ms），Mac envtest 三遍 +1.73、+2.86、+2.30 ms；阈值 5 ms，结论随环境翻转（第 8 条） |
| §10.4 组数上限 | 无法判定。维持工作假设：硬上限 256；软上限 100 本项没有判定标准，不变。与组是否限名一起在参考环境重测 | 断言 15,102 字节，满足。P99：不限名时两种环境都取 256；限名时服务器取 16（64、256 两档超过 10 ms），Mac 取 256（+7.19、+6.19、+6.48 ms）（第 8 条） |
| §9.4 成员集群的回退档 | (b)。技术上 (a1)、(a2) 都满足“不要求随用户增减改成员集群 RBAC”（限定组、不逐个列用户；(a3) 排除），但第一条（威胁建模接受）没有签署，按“到期没有签署，取 (b)” | 第 10、11 条 |
| §9.4 hub 落在回退档 | (h1)，把握中 | kubectl（代替控制台与 `matrctl`）经 `/apis` 对平台资源的操作可用（服务器 29/29，envtest 29/29）。补测后，§15 里 §10.1 的防提权与项目隔离、§13 比较用户身份的批准条件、§6.10 的 reauth 准入，在 (h1) 下全部通过，与主路径结果相同（24/24 对 23/23）。§15 §10.1 一行的“查询项目 B 的指标”“经 `/ext` 调用项目 B 的路由”原型没有对应路径，未测（第 10 条） |
| §12.1 读方向的排除 | 允许清单 | 第 3、6 条：按 `/query` 的请求域，复刻三轮 4,800 组全部一致（允许清单加到 240 份的一轮 2,400/2,400）；全域的差异只在 `GET` 方式的连接类子资源。请求域按 `/query` 理解是看到全域结果之后做的解释 |
| §5.4、§11.4 不经 impersonator 的路径上怎样查 mcp 上限 | 访问检查复刻 `impersonate-on` | 第 6 条 |
| 回退档 (b) 下纳管集群还剩什么（总体设计 7.1） | 只有 `/clusters/{name}` 不可用；观测、RBAC 编译与下发之外，`/query` 的缓存查询（含 mcp 通道的上限检查）照常。1.35 上受限 impersonation 是 Alpha、默认关，按 (b)，默认配置的 1.35 纳管集群都没有经平台的访问代理 | (b) 的定义是不提供经平台的 impersonation 代理；`/query` 用缓存身份加访问检查，不经 impersonation。门控关的 m2 上第 1 步探测（对受限动词的访问检查）返回允许，RBAC 对这些动词照常求值，所以 mcp 上限的访问检查复刻在门控关的集群上也能用（推断：差分测试只在门控开的集群上跑过）。门控的阶段取自 `k8s.io/apiserver` v0.37.2 的 `kube_features.go`（复核意见 r05-5） |
| RFC 0003 §8.7 回调的执行身份 | 候选 A。申明回调范围的扩展数上限 20 改为临时值，待参考环境重测 | 第 1 条满足，按 §8.7 的规则无论第 2 条如何都取 A。第 2 条：令牌维护两项满足；P99 增量无法判定，服务器上 +20.0 ms（不限名）与 +201.7 ms（限名），Mac 上 +1.05 与 +1.14 ms，结论随环境翻转（第 9 条） |

受环境限制的结论：三条延迟标准（组是否限名、组数硬上限、回调规模的 P99）在验证服务器与 Mac 的 envtest 上得到相反的结论，都判为“无法判定”，维持工作假设，待 A 线给标准补参考环境后重测。服务器的 CPU 是 2013 年的一代，16 vCPU 上负载 25–60，impersonation 过滤器的耗时约为 Mac 的 25 倍；Mac 比一般服务器快、几乎空闲。两者都不能代表生产控制面，也就不能只取其中一个的结果。初版写的“‘组是否限名’的差距是阈值的数倍，不受影响”不成立。流式日志在 inotify 用满时不能持续送达，回落后复测通过（§5 第 1、2 条）。

## 7. 对设计的影响（建议，不改原文）

总体设计：

| 节 | 建议的改动 |
|---|---|
| 4.2“在 agent 侧 impersonate”末条 | 去掉“传递方式待 11.1 第 5 项验证”：附加信息经 `Impersonate-Extra-*` 到达 `impersonatedUser.extra` 与 `request.userInfo.extra` 已实测；请求 ID 经 `Audit-ID` 传递已定（RFC 0001 §3.3 候选 A）。补一句：在 impersonation 一步被拒绝的请求，审计里只有发起者身份与 `auditID`，没有附加信息 |
| 4.2 回退档 | (a)/(b) 改为“取 (b)：受限 impersonation 不可用的集群不提供经平台的访问代理（`/clusters/{name}`）；观测、下发与 `/query` 的缓存查询照常”；(a) 的 (a2) 形态保留为“威胁建模签署接受后可启用的选项”，写明它的四项代价（第 11 条 T3–T5）。另写明后果：1.35 上受限 impersonation 是 Alpha、默认关，按 (b)，默认配置的 1.35 纳管集群都没有经平台的访问代理 |
| 4.2 第二个列表“hub 上受限 impersonation 不可用时” | 补“按 RFC 0001 §9.4 的 (h1) 运行”，并写明 (h1) 下 hub 侧 impersonator 没有“模拟时可做什么”的收窄（第 11 条 T6） |
| 4.3 第 1 条括号“回退档下是否仍成立见 4.2” | 取 (b) 后回退档没有 impersonation RBAC，这句可删；若以后启用 (a2)，同样成立（限定的是组，不随用户变） |
| 7.1 纳管集群行的能力栏 | “回退档不提供 MCP 写，其余能力取决于回退档取哪个方案”改为“受限 impersonation 不可用时没有经平台的访问代理（`/clusters/{name}`）；观测、RBAC 编译、下发与 `/query` 的缓存查询照常”。`/query` 不经 impersonation（缓存身份加访问检查），不属于 (b) 去掉的部分；mcp 通道在 `/query` 上的上限检查用访问检查复刻，RBAC 在门控关的集群上照常对受限动词求值（第 5 条第 1 步探测）。初版建议连 `/query` 一并不可用，超出了 (b) 的定义，没有理由，已撤回。再补一句：本档支持 1.35–1.37，1.35 上这个门控默认关，按 (b)，默认配置的 1.35 集群都只有观测、下发与 `/query`（复核意见 r05-5） |
| 7.1 hub 行 | 补“受限 impersonation 不可用时按 (h1) 运行” |
| 11.1 第 5 项 | 记录结论，含“默认配置的 1.35 纳管集群没有经平台的访问代理”这一条影响。“复刻”的标准建议写明请求域为 `/query` 的请求（get、list、watch，不含连接类子资源），并注明连接类子资源 `GET` 时 apiserver 另查 `create`。三条延迟标准（RFC 0001 §16 的两条、RFC 0003 §8.7 的一条）补上参考环境后重测，见 RFC 0001 §16 一行 |

RFC 0001：

| 节 | 建议的改动 |
|---|---|
| §3.3 | 标记改为“建议”：取候选 A。agent 在 `Audit-ID` 缺失或不等于 `jti` 时都拒绝（不只是“不相等”）。补审计的一条事实：被 impersonation 拒绝的请求没有 `impersonatedUser` |
| §9.2“可模拟谁” | 写法定为 `userextras/<键>` + `resourceNames`（不是“待验证 5 实测”）。注明：RBAC 没有 `userextras/*` 这种通配；键名在 apiserver 一侧一律转小写；附录 B.2 的注释“键的写法待验证 5 实测”删去 |
| §9.2“模拟时可做什么” | 补两点：① 发现类非资源请求要 `nonResourceURLs`（`/api`、`/api/*`、`/apis`、`/apis/*`、`/openapi`、`/openapi/*`、`/version`）上的 `impersonate-on:user-info:get`，四类上限（console、mcp、Hub 类型集群的成员角色、每扩展的回调身份）都要编译进去，附录 B.2 的 mcp 示例缺这一条；② 上限收窄时（mcp、Hub 类型集群、回调身份）另授予 `selfsubjectreviews`、`selfsubjectaccessreviews`、`selfsubjectrulesreviews` 的 `impersonate-on:user-info:create`，否则 `kubectl auth whoami`/`can-i` 不可用，§9.3 第 2 步的探测也依赖前者。exec、attach、端口转发写明 WebSocket 走 `GET`、SPDY 走 `POST`，两种客户端都要支持就同时给 `get` 与 `create`（mcp 默认两者都不给） |
| §9.2 用户名 | (u1) 的残余风险已实测（第 11 条 T1）。签署前按 (u2) 准备：§6.7 与用户文档“两条路径用户名相同”的说法要改。若签署接受 (u1)，维持现状 |
| §9.2 组是否限名、§10.4 组数上限 | 维持工作假设（组限名、硬上限 256），标为“待参考环境重测”。补两条实测事实：同一组参数下，过滤器耗时在验证服务器与 Mac 之间差约 25 倍，限名与否的判定随之翻转；限名的代价是每个组一次授权检查，与组数、组清单分片数线性相关（Mac 上每次约 10 µs，服务器上约 250 µs）。初版建议的“组改不限名、§10.3 的组清单不再下发到 impersonator、§10.4 不再求交集、T8 补进威胁建模”撤回，等重测之后再定 |
| §9.3 | 第 2 步的 SelfSubjectReview 可用（去掉“候选，原型里确认”）。运行期拒绝的分类写明方法：看消息里的动词串（`impersonate:user-info`、`impersonate-on:user-info:<动词>`、`impersonate`）与 `details` 的 group/kind/name，status 没有结构化的动词字段；补 `modeIndexCache` 的影响（身份被误绑过旧动词后，拒绝消息会是旧模式的，按“impersonation 本身”处理并触发自检）。补：切到回退档规则后，按受限规则做的第 1 步会报“配置错误”，回退档下的探测要换成对旧规则的检查（取 (b) 时不需要） |
| §9.4 | 成员集群：取 (b)（未签署）。`spec.impersonation.mode` 只有 `Constrained`；探测不通过时代理关闭、状态报原因，不需要“平台管理员确认进入回退档”这一步（因为 (b) 不给 impersonator 任何更宽的 RBAC）。(a2) 保留为签署后的选项，并补两条实测结论：agent 的 mcp 过滤必须按“资源/子资源”过滤（WebSocket exec 是 `GET`）；准入策略不设 `reason` 时返回 422 |
| §9.4 (h1) | 取 (h1)。补三点：① §10.1 的防提权准入只比较组与 `authorizer` 的 `bind`，(h1) 下不用改写；要改读附加信息的只有 §13 比较用户身份的几条（申请人、批准人、两人规则；撤回原型没有测），补测在 (h1) 下全部通过。② 代价第三项“这个键的取值不能按值限定，比较的正确性回到网关代码”不准确：主路径下 hub 侧 `users` 同样不限名，准入看到的用户同样由网关决定（实测两种模式下绕过网关自报用户都能批准），(h1) 改变的只是比较的字段。③ RFC 写的是改读真实用户 UID；原型比较的是 `matrspace.com/user`；(h1) 下 `Impersonate-Uid` 照样带真实 UID，也可以直接比较 `request.userInfo.uid`（推断，没有测）。另补一条：(h1) 下网关的 `/apis` 白名单是唯一把 hub 侧 impersonator 限在平台组之内的约束，网关失守时不起作用 |
| §5.4 第 5 点、§12.1 | 取访问检查复刻与允许清单。补：若以后要对连接类子资源（exec、attach、portforward）用访问检查预判，`GET` 时另查用户的 `create` |
| §9.1 末“能否用准入策略强制带绑定对象与最短有效期” | 本项没有做，仍待原型 |
| §16 验证 5 | 各行的“工作假设”换成本项结论（组是否限名、组数上限两行维持工作假设，注明“无法判定，待重测”）。“本文追加”的判定标准：差分测试的请求域写明为 `/query` 的读请求（本项是看到全域结果之后这样解释的，请 A 线确认）；两条延迟标准补参考环境（CPU 档次与负载上限，或改为相对于基线的比例） |

RFC 0002：

| 节 | 建议的改动 |
|---|---|
| §9.5 | 取候选 A：agent 核对 `Audit-ID`（缺失也拒绝），原样带给成员 apiserver；已实测网关、remotedialer、`UpgradeAwareHandler` 不改写它 |
| §8.1 | `spec.impersonation.mode` 取值只剩 `Constrained`（取 (b) 时回退档没有可选形态）；若以后启用 (a2)，再加一个取值 |
| §7.1、§7.2 | 两个 impersonator 的权限只有主路径一套；§7.2 受限档遇到不可用时取候选一（等同回退档 (b)），候选二（放行 (a2)）随 (a2) 的签署。§17 已点名“含纳管档里的 1.35”：按候选一，默认配置的 1.35 集群没有 `/clusters/{name}` |
| §13.3 | Hub 类型集群成员角色的上限，实测按 §5 第 7 条成立；补自查类接口的授予（同 RFC 0001 §9.2） |

RFC 0003：

| 节 | 建议的改动 |
|---|---|
| §8.7 | 取候选 A（第 1 条满足即取 A）。“申明回调范围的扩展数上限 20”标为临时值：第 2 条的 P99 一项在两种环境上结论相反，待参考环境重测后再定是否需要上限。补三点：① 回调变慢的机制是上游缓存按发起者身份分开、被 40 个回调身份切碎，代价是单次检查耗时乘以检查次数，所以与组是否限名、与环境都强相关；② 负载的用户数要写进标准（本项自定 500），它决定基线的缓存命中率；③ 与 RFC 0001 §16 一样补参考环境 |
| §8.7 回调范围的编译 | 每扩展身份的上限里也要有发现类 `nonResourceURLs`，否则扩展后端用 client-go 做发现会失败（推断：原型里扩展 demo 的上限没有这一条，经网关的 kubectl 用的是同一地址下已有的发现缓存，没有单独测；机制与 mcp 去掉这条规则后的失败相同，第 1 条） |

## 8. 局限与没有覆盖的部分

- 网关与 agent 是为本项写的最小原型：静态测试令牌代替真实凭据，断言只实现了本项用到的声明；agent 与网关跑在集群外，TokenRequest 的令牌不带绑定对象（RFC 0001 §9.1 的“绑定 Pod、600 秒”只做了 600 秒）。能否用准入策略强制 TokenRequest 带绑定对象（§9.1 末“原型时确认”）没有做。
- 单节点 kind、单副本网关；没有测 hub 多副本、隧道断连（归验证 3）。
- `matrctl` 与控制台不存在，(h1) 用 kubectl 经网关 `/apis` 代替，平台资源只有四种替身 CRD（widgets、审批对象、项目角色与绑定）。§15 §10.1 一行里“查询项目 B 的指标”“经 `/ext` 调用项目 B 的路由”原型没有对应路径，没有测；§13 的“撤回”与审批状态机的其余迁移没有测。若有写入者身份的变更型准入或控制器逻辑（例如按 `request.userInfo.username` 记创建者），(h1) 下会记成占位名，本项没有覆盖（推断：原型里没有这类逻辑）。
- (h1) 与 §10.1 的补测、差分测试的加量与延迟复测都在 Mac 的 envtest 上做，不经隧道，没有 kubelet 与控制器；hub 路径本来就不经隧道，差分测试与延迟只涉及 apiserver 的授权与 impersonation，推断不受影响。
- 三条延迟标准都没有参考环境。本项给出了两种环境的数据，没有在“有代表性的生产控制面”上测；Mac 是比一般服务器更快的单机，服务器是又旧又超额订阅的虚拟机，生产环境落在两者之间的哪里不知道。
- 差分测试“只读请求域”的取法是看到全域结果之后定的；补测加大了允许清单的份数（240 份），但规则生成器本身没有改（每份 2–6 条规则、资源池 16 种），覆盖面受生成器限制。
- RFC 0001 §9.3 的“切档过程中两套规则不并存”只按脚本顺序执行，没有并发压测切档窗口。
- §9.2 自检（误绑旧动词后告警并停 MCP 写）只验证了“误绑会让收窄失效”这一前提，没有实现自检本身。
- 选择器授权用测试 webhook 模拟；纳管集群上真实的授权 webhook 不在范围内。
- 威胁建模没有签署。
- 规模只在单个 apiserver 上测；没有测 etcd 与多 apiserver。
- 隐私的一处疏漏：Mac 上第一次跑回调规模时，脚本访问 agent 统计端点的 `curl` 走了环境里设的 HTTP 代理（本机端口），CONNECT 的目标是 `<集群 ID>.agent.matr.invalid`（保留的顶级域，不可解析），共 6 次，都因 TLS 握手失败没有拿到数据。发现后加了 `--noproxy`，之后的请求只连本机。代理之后是否有外发不知道。

## 9. 复现方法

在 Mac 上（环境变量 `MATR_LAB_SSH` 指向验证服务器）：

```sh
cd spikes/05-impersonation
./scripts/sync.sh                      # 同步到服务器的 ~/validations/v05/src
```

在服务器上（`~/validations/v05`）：

```sh
bash src/scripts/up.sh                 # 四个 kind 集群（v05-hub、v05-m1、v05-m2、v05-scale）
bash src/scripts/build.sh              # 原型与测试镜像
bash src/scripts/setup.sh              # 规则、证书、令牌、kubeconfig
bash src/scripts/start.sh main && bash src/scripts/start.sh m2 constrained
bash src/scripts/t-kubectl.sh m1 t-alice-console
bash src/scripts/t-kubectl.sh hub t-alice-console
bash src/scripts/t-member.sh
bash src/scripts/t-hub.sh
GW_CLUSTERS="hub=<hub 的集群 ID>" bash src/scripts/start.sh main && bash src/scripts/t-hub.sh   # 单集群部署
bin/v05 probe -kubeconfig kube/agent-m1.kubeconfig
bin/v05 probe -kubeconfig kube/agent-m2.kubeconfig
bash src/scripts/t-headers.sh
bash src/scripts/t-fallback.sh switch a2 && bash src/scripts/t-kubectl.sh m2 t-alice-console && bash src/scripts/t-fallback.sh test a2
bash src/scripts/t-fallback.sh switch a1 && bash src/scripts/t-kubectl.sh m2 t-alice-console && bash src/scripts/t-fallback.sh test a1
kubectl --kubeconfig kube/v05-m2.kubeconfig apply -f src/manifests/fallback/h1.yaml -f src/manifests/fallback/h1-vap.yaml
bash src/scripts/start.sh gw2 && H1=1 HUBK=v05-m2 MCP_AR=deny bash src/scripts/t-hub.sh gw2-apis
bash src/scripts/t-audit.sh run/gateway-audit.jsonl audit-gw1 m1=v05-m1 hub=v05-hub m2=v05-m2
bin/v05 difftest -kubeconfig kube/v05-scale.kubeconfig -cases 1200 -seed 20261116 -reads-only -webhook-listen 172.18.0.1:20520
bin/v05 difftest -kubeconfig kube/v05-scale.kubeconfig -cases 1200 -webhook-listen 172.18.0.1:20520
bin/v05 difftest -kubeconfig kube/v05-scale.kubeconfig -cases 1200 -connect-create -webhook-listen 172.18.0.1:20520
bin/v05 latency -kubeconfig kube/v05-scale.kubeconfig -setup -namespaces 2000 -rolebindings 20000 -lists 1000,5000 -groups 16,64,100,256 -samples 400 -rounds 8
bin/v05 latency -kubeconfig kube/v05-scale.kubeconfig -lists 1000,5000 -groups 16,64,100,256 -scenarios cold,reqid -samples 1200 -rounds 12
EXT_CLUSTER=v05-m1 bash src/scripts/t-extscale.sh 5m          # 建回调身份；令牌维护 20 分钟
EXT_CLUSTER=v05-m1 ROUNDS=5 bash src/scripts/t-extscale-lat.sh  # 组限名，交错 5 轮
bash src/scripts/t-extscale-open.sh    # 组不限名（v05-scale），交错 5 轮；之后测过滤器直方图
bash src/scripts/collect.sh            # 整理结果到 out/results
bash src/scripts/down.sh               # 删除集群、镜像与进程
```

复核后的补测在 Mac 上（`ENVTEST_BIN` 指向 envtest 资产目录，`V05_DIR` 是任一工作目录；端口仍在 20500–20599 内）：

```sh
cd spikes/05-impersonation
export ENVTEST_BIN=<envtest 资产目录> V05_DIR=<工作目录>
GOFLAGS=-mod=mod GOWORK=off GOPROXY=off go build -o "$V05_DIR/bin/v05" ./cmd/v05
bash scripts/mac/hub.sh up && bash scripts/mac/hub.sh test && bash scripts/mac/hub.sh down   # (h1) 与主路径的 hub 用例、§10.1 补测
bash scripts/mac/difftest.sh mac-difftest-reads 20261201 -reads-only
bash scripts/mac/difftest.sh mac-difftest-all 20261202
bash scripts/mac/difftest.sh mac-difftest-all-connect 20261202 -connect-create
bash scripts/mac/latency.sh mac-latency-cold -lists 5000 -groups 16,64,100,256 -scenarios cold -samples 1200 -rounds 12
bash scripts/mac/extscale.sh open 500 5; bash scripts/mac/extscale.sh list1000 500 5
bash scripts/mac/extscale.sh open 50 3; bash scripts/mac/extscale.sh open 5000 3
```

延迟类的几条要串行跑，不与别的实验同时占 CPU。脚本里访问 agent 统计端点的 `curl` 带 `--noproxy`，环境里设了 HTTP 代理时也只连本机。

差分测试的 webhook 监听在 kind 网络的宿主机网关地址（`kind/authz-webhook-kubeconfig.yaml` 里写的是 docker 默认的 `172.18.0.1`，网络不同时改这两处）。端口都在第 5 项的 20500–20599 段内。

## 附录：复核意见的处理（2026-11-15）

独立复核者提出 5 条意见，认为初版结论不成立。逐条处理如下，5 条都成立，都已改；需要补实验的在 Mac 的 envtest 上补做（§4 第 13–16 步）。

| 编号 | 意见（摘要） | 处理 | 改了什么 |
|---|---|---|---|
| r05-1 | “组不限名（把握高）”被复现推翻：Mac envtest 上同一二进制、同一参数，100 个组时限名只比不限名多 +1.73、+2.86 ms；服务器上的差距主要来自环境 | 成立 | 补测一遍（+2.30 ms）。第 8 条“组是否限名”“组数硬上限”改判“无法判定”，维持 RFC 的工作假设（限名、硬上限 256），请 A 线补参考环境后重测。§3 补写服务器的 CPU 代际与超额订阅对耗时的整体放大（约 25 倍）。删去“不受环境影响”“打几折也是数倍”。§7 撤回“组改不限名”“不再下发组清单与求交集”等建议；T8 改为条件项 |
| r05-2 | (h1) 判“满足”，但判据要求的 §15 §10.1 用例没有做 | 成立 | 新增 `t-iam.sh` 与三份规则，主路径与 (h1) 各跑一遍（23/23、24/24），原有 hub 用例在 envtest 上重跑（27/27、29/29）。§10.1 行里“查询指标”“`/ext` 路由”原型没有路径，仍未测，写进局限。(h1) 的把握改为中。另发现 RFC 对 (h1) 第三项代价的说法不准确（主路径下 hub 侧准入看到的用户同样由网关决定），补进 §7 |
| r05-3 | RFC 0003 §8.7 的 P99 判“不满足”，证据被噪声主导；“500 个用户”是自定参数，决定缓存命中 | 成立 | 在 Mac 上复测两种组规则（+1.05、+1.14 ms）与 50、5,000 个用户（−0.03、−0.16 ms）。第 9 条的 P99 一项改判“无法判定”，取 A 不变，扩展数上限 20 改为临时值；写明 500 个用户是自定参数及其对缓存命中的影响 |
| r05-4 | 差分测试的描述不准（12 份允许清单、150 个用户重复取用）；请求域是看到全域结果之后才收窄的 | 成立 | 更正描述，写明跑的顺序（含初版宽松判定的一轮）；允许清单 240 份、用户 600 个、每轮 2,400 组重跑三轮；判定写成“按 `/query` 请求域满足；全域不满足，差异已定位”；§2 补记请求域是事后的解释 |
| r05-5 | 对总体设计 7.1 的建议超出 (b) 的定义（`/query` 不经 impersonation），又漏了 1.35 默认没有受限 impersonation 的后果 | 成立 | 7.1 的建议只写 `/clusters/{name}` 不可用，写明 `/query` 保留的理由；1.35 的后果写进信息表结论、§6、§7（总体设计 4.2、7.1、11.1 与 RFC 0002 §7.2）与 T7 |
