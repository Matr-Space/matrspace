# v0.3.0 实现规格：长连接、容器终端、回滚与控制台缺口（阶段一出口标准第 2 条）

| | |
|---|---|
| 目标版本 | v0.3.0（总体设计 11.4 阶段一出口） |
| 出口标准 | 11.4 阶段一第 2 条：“控制台对 Deployment、StatefulSet、Service、ConfigMap / Secret 能完成创建、扩缩、回滚、看日志、进终端、删除；其余资源经通用资源浏览器管理；单集群和切换集群后都可用。租户用户经控制台与经 kubectl（走网关的 `/clusters/{name}` 路径）得到相同的权限结果” |
| 关闭的偏差 | 决定 R-2“与设计的出入”第 7 条（exec、attach、端口转发与终端返回 501） |
| 依据 | RFC 0001 §4.2、§4.3、§5.1、§5.3、§5.5、§6.6、§6.9、§9.2、§9.5、§12.3、§15；RFC 0002 §9.1、§9.5、§9.6、§9.7、§13.1；总体设计 3.4 第 4 步、4.1 硬约束第 5 条、4.8；验证 5（exec/端口转发 WebSocket 走 GET、SPDY 走 POST）、验证 7（xterm.js 6.0.0 在 CSP 下可用）；决定 D-2、D-5、H-6、H-7、R-4、R-5、R-8 |
| 代码基线 | `main` @ `17e93d2`（v0.3.0-alpha.1 之后） |

本文只覆盖“长连接（exec / attach / 端口转发 / watch / 日志跟随）、控制台终端、回滚、控制台为第 2 条缺的部分”。多集群隧道（remotedialer、内层 TLS、agent 注册）归 B 线的规格，OAuth 令牌与 `matrctl login`（kubectl 走网关的前提）归 A 线的规格；本文给出与它们的接口（§3.4 `AgentTransport`、§4 W5 的 agent 侧代码），保证切换到成员集群时不用再改长连接代码。

---

## 0. 结论摘要

1. **端到端路径**：浏览器或 kubectl → 网关 `/clusters/{name}/api/v1/namespaces/{ns}/pods/{pod}/{exec|attach|portforward}`（WebSocket `GET` 或 SPDY `POST`，HTTP/1.1 升级）→ 网关为这一个下游请求签一枚断言（`rth` 的请求体项取空串摘要，另带 `cmax`）→ 经 `tunnel.Dialer` 新拨一条**专用 HTTP/1.1 连接**（不进连接池）→ agent 端点 `/k8s/...` 校验断言（七项 + Audit-ID = jti + 长连接必须带合法 `cmax`）→ agent 用**只走 HTTP/1.1 的上游传输层**以成员侧 console impersonator 按 (u2) 转给 kube-apiserver → kube-apiserver 返回 101 → 两段 `httputil.ReverseProxy` 各自劫持连接、双向拷贝字节。
2. **转发实现**：网关与 agent 都用标准库 `net/http/httputil.ReverseProxy`（Go ≥ 1.12 原生支持协议升级，请求上下文取消即关闭后端连接），不用 RFC 0001 §4.3 写的 apimachinery `UpgradeAwareHandler`。理由与要改的 RFC 文字见 §2 第 1 条。SPDY 必须走 HTTP/1.1：Go 的 `http.Transport` 只对 WebSocket 升级强制 HTTP/1.1（`net/http` 的 `requiresHTTP1`，Go 1.26.1 源码核对），client-go 的传输层又开着 HTTP/2，所以 agent 另建一个关掉 HTTP/2 的上游传输层（移植 `spike/05-impersonation:spikes/05-impersonation/pkg/common/common.go` 的 `NewUpstream` 里的 `H1`）。
3. **寿命与空闲**（RFC 0001 §6.9）：exec / attach / 端口转发默认 4 小时、上限 24 小时；watch 与日志跟随 60 分钟；`tty=true` 的 exec / attach 空闲 15 分钟断开。“空闲”定义为**客户端到服务端方向没有 WebSocket 数据帧**（ping/pong/close 控制帧不算，kubectl 每 5 秒一个 ping 的心跳因此不会让会话永不空闲）；SPDY 按字节计。网关到期或空闲时先在帧边界上补一个 WebSocket 关闭帧（4001–4004，§5.3），再断开；agent 按断言里的 `cmax` 加 10 秒宽限兜底。watch 与日志跟随到期**正常结束响应体**（EOF），不中止连接。
4. **撤销断开**（RFC 0001 §6.9、§15“撤销生效与缓存落后”v0.3 行）：网关的长连接登记表按（用户, 会话 ID, 组集合哈希）登记；登出、`User` 禁用或删除、组集合变化时关闭相关连接；进程退出前全部关闭（1001）。每集群长连接并发上限 128（RFC 0002 §9.6 的交互流上限，v0.3.0 只计长连接）。
5. **Origin 校验**（RFC 0001 §5.5 第 5 点、§15“升级请求的 Origin 校验”v0.3 行；总体设计 4.8）：带会话 cookie 的升级请求必须带 `Origin` 且等于控制台源，否则 403。
6. **控制台**：Pod 详情页新增“终端”页签（`@xterm/xterm` 6.0.0 + `@xterm/addon-fit` 0.11.0，子协议 `v5.channel.k8s.io`，回落 `v4.channel.k8s.io`）；Deployment / StatefulSet / DaemonSet 详情页新增“容器组”（看日志、进终端的入口）与“版本记录”（回滚）页签；回滚在浏览器里按 kubectl `rollout undo` 的算法算出补丁、以用户身份 PATCH，不新增服务端 API；StatefulSet、Secret 模板；动作按 SelfSubjectAccessReview 显示而不是写死“只读”；通用资源浏览器（发现 + Table）覆盖“其余资源”。
7. **不新增 CRD、不新增 API 组**。新线格式只有：断言声明 `cmax` 的实际使用、WebSocket 关闭码 4001–4004、四个网关参数与对应的 chart 取值。产品代码不新增 Go 模块；测试新增 `github.com/gorilla/websocket`、`github.com/moby/spdystream`（client-go 执行器带入）；控制台新增两个 MIT 的 npm 包。

---

## 1. 现状（2026-12-10 读代码核对）

| 位置 | 现状 | 本文要改的 |
|---|---|---|
| `internal/gateway/clusterproxy/clusterproxy.go` | `isUpgrade` 命中即 501（`TODO(RFC 0001 §6.9；RFC 0002 §9.7)`）；`isUpgrade` 判定过宽（只要有 `Upgrade` 头或 `Connection` 含 upgrade）；出站请求头是 `r.Clone` 后删凭据，**其余入站头全部透传**；一个 `http.Transport` 承载全部请求；`FilterUntrustedResponse` 对 101 也会改写 `Content-Type`；没有单元测试 | W4 |
| `internal/agent/impersonation/proxy.go` | 每个请求先 `io.ReadAll` 请求体；上游传输层是 `hubproxy.AnonymousTransport`（client-go，开着 HTTP/2）；出站头同样是 `r.Clone` 后删几项；平台组判定用字符串切路径；不认识 `cmax`；测试全部 Skip | W5 |
| `internal/assertion` | `Claims.MaxConnectionAge`（`cmax`）已定义，未使用；`RequestBinding` 注释已写“升级请求没有请求体” | W6 |
| `internal/authserver/assertions.go` | `IssueClusterAssertion(ctx, subject, audience, binding)`，无法带 `cmax` | W6 |
| `internal/gateway/identity` | `Identity` 没有会话 ID，§6.9 的登记做不了 | W6 |
| `internal/authserver/local.go` | 登出只写进程内的 `revoked`，没有回调 | W6 |
| `internal/gateway/filters/chain.go` | `WithCSRF` 对 GET 直接放行，升级请求不校验 Origin；`statusWriter.Hijack` 不记 101 | W7 |
| `internal/tunnel/local/local.go` | `Serve` 退出时 `srv.Close()` 关不掉已劫持的连接，读写也不返回 `ErrSessionLost`，与 `tunnel.Dialer` 的契约（RFC 0002 §9.1）不符 | W8 |
| `internal/gateway/constraints.go` | `ProxySubresourcePolicy`（RFC 0001 §5.5 第 1 点）只有接口与 TODO | W4 顺带实现（若“硬约束”工作项已交付则复用） |
| `cmd/matr-apiserver/hub.go` | 组装 clusterproxy、本地隧道与进程内 agent | W9 |
| `charts/matrspace` | 没有长连接参数；hub 上成员角色的上限在环境命名空间里是 `*/*` 全部 `impersonate-on` 动词（含 `pods/exec` 的 get 与 create），`hub-read` 不含连接类子资源——RBAC **不用改** | W9（只加参数） |
| `console/` | Pod 详情页有日志页签（fetch 流）；没有终端、没有工作负载的容器组与版本记录、没有 StatefulSet 与 Secret 模板；`kinds.ts` 用写死的 `readOnly`（按 hub 的权限契约写）；资源浏览只覆盖 13 种内置资源；数据 10 秒轮询 | W10–W13 |
| `hack/smoke-hub.sh` | 断言 exec 返回 501 | W14 |

---

## 2. RFC 文字与代码的出入，以及要改的 RFC 文字

| # | 位置 | 出入 | 本文的处理（按“负责人授权代定”的推荐；已在决定记录里登记，见 `docs/validations/decisions-2026-12-10-v0.3.md` 决定 K-82–K-89） |
|---|---|---|---|
| 1 | RFC 0001 §4.3 表“复用（非过滤器）”行：exec、日志流、watch 经 apimachinery 的可升级代理处理器转发 | 现有代码（alpha.1）全部用 `httputil.ReverseProxy`；验证 5 的原型在网关用 `ReverseProxy`、在 agent 用 `UpgradeAwareHandler`，两种都实测通过 kubectl 全工作流 | **取 `httputil.ReverseProxy`，改 §4.3 这一行**。理由：① `UpgradeAwareHandler.tryUpgrade` 劫持后不看请求上下文（`k8s.io/apimachinery@v0.37.2/pkg/util/proxy/upgradeaware.go`），`cmax` 与撤销要自己关两端连接；`ReverseProxy.handleUpgradeResponse` 在 `req.Context().Done()` 时关后端连接（Go 1.26.1 源码）；② 它对普通请求 `CloneHeader`、对升级请求 `CloneRequest` 再追加 `X-Forwarded-For`（RFC 0001 附录 A 第 14 条），§5.1 第 3 点反正要先自己按白名单造头；③ 它会把 `k8s.io/streaming`、`github.com/mxk/go-flowrate` 编进产品二进制（决定 R-8 的声明清单变长）；④ 网关与 agent 一套代码。代价：`RejectForwardingRedirects` 没有了，重定向限制（§5.5 第 4 点）本来就由网关的响应过滤做；SPDY 要显式的 HTTP/1.1 传输层（W5）。`.golangci.yml` 里禁止 `proxy.NewUpgradeAwareHandler` 的 forbidigo 规则保留 |
| 2 | RFC 0001 §5.1 第 3 点：出站请求头从空白按白名单构造 | 网关集群代理、agent、hub 代理三处都是复制入站头再删几项（`Origin`、`Sec-WebSocket-Extensions`、`X-Forwarded-*`、任意自定义头都会透传到成员 apiserver） | W2 新增共用的白名单包，W4、W5 改用；hub 代理同样改（S，可与“硬约束”工作项合并）。§5.1 的测试“出站请求头的集合恰好等于白名单”对普通与升级请求各一组 |
| 3 | RFC 0002 §9.5“内层 TLS 用 HTTP/2，网关按集群复用连接，每个请求不重新握手” | HTTP/2 上没有 HTTP/1.1 式的升级（RFC 8441 的扩展 CONNECT 在 Go 里默认关闭：`h2_bundle.go` 只在 `GODEBUG=http2xconnect=1` 时通告 `ENABLE_CONNECT_PROTOCOL`） | **改 §9.5**：普通请求走按集群复用的 HTTP/2；升级请求每条长连接单独 `Dial` 一条隧道流、单独做内层 TLS 握手，ALPN 只给 `http/1.1`，不复用（原型 `spike/05-impersonation:spikes/05-impersonation/pkg/gateway/gateway.go` 的 `clusterTransport(id, upgrade)` 就是这样做的）。agent 的内层 TLS 服务端须同时通告 `h2` 与 `http/1.1`（Go 默认）。本文用 `AgentTransport` 接口把这条规则交给 B 线实现（§3.4） |
| 4 | RFC 0001 §6.9“终端空闲 15 分钟断开” | 没有定义“空闲”，也没说是否只对控制台 | 定义：只对 `tty=true` 的 exec 与 attach（含 `kubectl exec -it`），客户端到服务端方向连续 15 分钟没有 WebSocket 数据帧（opcode 0x0/0x1/0x2）即空闲；控制帧不算；SPDY 按字节计；端口转发与非 tty 会话不按空闲断开。补进 §6.9 |
| 5 | RFC 0001 §6.6“`cmax` 仅长连接”与第 6 步 | 没写 agent 收到不带 `cmax` 的长连接怎么办、哪些请求算长连接 | 补：长连接的判定在网关与 agent 共用的 `internal/requestinfo`（W1）；agent 对长连接**要求** `0 < cmax ≤ 86400`，否则 401（fail-closed）；`cmax` 从 agent 收到请求起算，agent 另加 10 秒（`assertion.ClockSkew`）宽限，让网关的关闭（带关闭码）先于 agent 的兜底 |
| 6 | RFC 0001 §6.9“watch、日志跟随：到期由网关关闭” | 若用请求上下文截止，`ReverseProxy` 在拷贝响应体出错时 `panic(http.ErrAbortHandler)`（Go 1.26.1 `reverseproxy.go` 第 612 行），客户端看到的是连接被中止而不是流结束 | 写明：到期时网关**正常结束响应体**（分块编码的终止块 / HTTP/2 的 END_STREAM），客户端按流结束重连；agent 同 |
| 7 | RFC 0002 §9.1 `Dialer` 的契约“会话断开时已返回的连接被关闭，读写返回 `ErrSessionLost`” | 本地实现不满足（§1） | W8 修 |
| 8 | RFC 0002 §9.6“每个集群的隧道上交互流至多 128 个并发” | 未实现 | v0.3.0 只对长连接计数（登记表准入），普通请求不计；把“只计长连接”的读法写进决定记录，普通请求的并发在 B 线隧道规格里定 |
| 9 | RFC 0001 §6.9“可由平台管理员调到至多 24 小时” | 没有对应的 API | v0.3.0 用网关参数与 chart 取值；做成平台设置对象推迟到 v0.6 |
| 10 | 总体设计 4.1“实时性：K8s watch 透传为 WebSocket / SSE，控制台不轮询” | 控制台 10 秒轮询（`apps/shell/src/api/queries.ts` 的 `REFRESH_INTERVAL`） | 第 2 条不依赖它，推迟到 v0.6；网关照常透传分块的 watch 流（kubectl `get -w` 可用） |
| 11 | 总体设计 4.8“基础交互：…kubectl Web 终端” | 无 | 推迟到 v0.6（第 2 条只要求“进终端”，即容器终端） |
| 12 | `hack/smoke-hub.sh` 第 163–165 行断言 exec 501 | 随 W4 失效 | W14 改为握手 101 与 Origin 403 |

---

## 3. 端到端设计

### 3.1 一次控制台终端会话（单集群；多集群只换 `AgentTransport`）

```
浏览器                    网关 matr-apiserver（:8443）                              进程内 agent 端点（本地隧道）                 kube-apiserver
  │ GET /clusters/host/api/v1/namespaces/a/pods/web-0/exec?command=…&container=web&stdin=true&stdout=true&tty=true
  │ Connection: Upgrade; Upgrade: websocket; Sec-WebSocket-Key/Version; Sec-WebSocket-Protocol: v5.channel.k8s.io, v4.channel.k8s.io
  │ Cookie: __Host-matr-session=…; Origin: https://hub.example
  ├──────────────────────────►│ ① RequestID/Recovery/Audit/硬约束1
  │                            │ ② WithCSRF：GET + 升级 + 有会话 cookie → Origin 必须在允许源内（W7）
  │                            │ ③ 认证（会话）→ Identity{name,uid,groups,cred=session,sessionID}
  │                            │ ④ clusterproxy：解析集群一次（硬约束 3）→ requestinfo.Classify → Upgrade{exec,tty}
  │                            │    请求体必须为空；§5.5(1)；Registry.Admit（每集群 ≤128）→ ctx(截止=4h, 取消原因)
  │                            │    IssueClusterAssertion(binding{GET,"",target,""}, cmax=14400) → Matr-Assertion, Audit-ID=jti
  │                            │    出站头 = proxyhdr.Outbound(白名单) + 断言 + Audit-ID + X-Forwarded-For
  │                            │ ⑤ AgentTransport.UpgradeRoundTripper：Dial(clusterID) 新连接，HTTP/1.1
  │                            ├──── GET /k8s/api/v1/…/exec?… ───────────────────►│ ⑥ 拒外来 Impersonate-*；Classify；体为空
  │                            │                                                   │ ⑦ Verify（七项，rth 的体项=空串摘要）；Audit-ID==jti
  │                            │                                                   │ ⑧ 长连接：0<cmax≤86400；通道=console；截止=cmax+10s
  │                            │                                                   │ ⑨ 出站头=白名单 + Authorization(impersonator 令牌) + Impersonate-*(u2) + Audit-ID
  │                            │                                                   ├── UpgradeTransports[console]（HTTP/1.1）──►│ ⑩ 受限 impersonation：
  │                            │                                                   │                                             │ impersonate-on get+create pods/exec；
  │                            │                                                   │                                             │ 用户 RBAC get+create（edit/admin 都有）
  │                            │                                                   │◄────────────── 101 Switching Protocols ─────┤
  │                            │◄───────────── 101（agent 的 ReverseProxy 劫持本地隧道连接）┤
  │◄── 101（ModifyResponse：CSP/nosniff/删 Set-Cookie，不改 Content-Type）
  │                            │ ⑪ longconn.ResponseWriter.Hijack → clientConn：帧扫描、空闲计时、关闭帧注入
  │═══ v5.channel.k8s.io 帧双向拷贝（两段 ReverseProxy 的 switchProtocolCopier）══════════════════════════════════════════════════════│
  │ 4h 到期 / 15min 无数据帧 / 登出 / 禁用 / 组变 / 隧道断 → ctx 取消（带原因）→ 关后端 → clientConn.Close 在帧边界补关闭帧 4001–4004
```

### 3.2 `rth` 对升级请求的算法（RFC 0001 §6.6 第 5 步）

不变：`rth = "sha256:" + hex(SHA-256(方法 "\n" Content-Type "\n" 请求目标 "\n" 请求体摘要))`，`assertion.RequestBinding.Hash()` 是两侧唯一实现。升级请求：

- 方法：WebSocket 为 `GET`，SPDY 为 `POST`（验证 5 实测，kubectl 1.37 默认 WebSocket，回落 SPDY）。
- Content-Type：请求里的原值，通常为空串。网关与 agent 都必须把它原样转发（W2 白名单含 `Content-Type`）。
- 请求目标：网关去掉 `/clusters/<名>` 的原始请求行字节（路径保持原始编码，查询串原样，`command` 的重复参数顺序不动）。
- 请求体：**两侧都不读**；`RequestBinding.BodySHA256` 留空，即按 `EmptyBodySHA256` 计。两侧都要求 `ContentLength == 0` 且没有 `Transfer-Encoding`，否则 400（防止“声称升级、实际带体”绕过体绑定）。

黄金向量（本文按上式算出，与现有向量同一算法；第四行复核了现有 RFC 例子的 `a44aab42…`）——加进 `internal/assertion/assertiontest/vectors.go`：

| Name | Method | RequestURI（agent 收到） | ContentType | WantTarget | WantHash |
|---|---|---|---|---|---|
| `WebSocket exec` | GET | `/k8s/api/v1/namespaces/a/pods/web-0/exec?command=sh&container=web&stdin=true&stdout=true&tty=true` | `""` | 去掉 `/k8s` | `sha256:a035a632a5b15b1edee6093b04018a9b8e0fd1de57223f3110aa1e025cd96eba` |
| `SPDY exec` | POST | 同上 | `""` | 同上 | `sha256:fd8c5a97ceb2eb3ece608313e06cb6eda7738e2d35b0ca3951546474490c21e1` |
| `WebSocket 端口转发` | GET | `/k8s/api/v1/namespaces/a/pods/web-0/portforward?ports=8080` | `""` | 去掉 `/k8s` | `sha256:976a7f2064ad2539800f2c6a494f67487b5a5c823cf98c79b766c3ba4856990a` |

残余风险照 §6.6 原文：泄漏的断言 30 秒内可再开一次同样的 exec，`jti` 去重尽力而为。

### 3.3 长连接的分类（W1，网关与 agent 共用一份）

| 类 | 条件（对 `RequestInfo` 判定，不做字符串匹配） | `cmax` | 空闲 | 其余 |
|---|---|---|---|---|
| `Upgrade` | `Connection` 含令牌 `upgrade` 且 `Upgrade` 非空；`Upgrade` 不区分大小写等于 `websocket` 或 `SPDY/3.1`；方法 `GET` 或 `POST`；核心组 `pods`，子资源 `exec`/`attach`/`portforward`，有命名空间与名字 | `--exec-max-connection-age`（默认 4h） | exec/attach 且 `tty` 为真时 `--terminal-idle-timeout`（默认 15m） | 其余升级（`h2c`、proxy 子资源、watch over WebSocket 等）一律 400 `ErrUnsupportedUpgrade` |
| `Stream` | `RequestInfo.Verb == "watch"`（含 `?watch=1`、旧式 `/watch/` 路径）；或 `pods/log` 且 `follow` 为真 | `--stream-max-connection-age`（默认 60m） | 无 | 到期正常结束响应体 |
| `Normal` | 其余 | 不带 | — | 不登记 |

`tty`、`follow` 按 kube-apiserver 解码查询参数的规则取第一个值（`k8s.io/apimachinery` 的 `runtime.Convert_Slice_string_To_bool`）：缺省、`0` 或不区分大小写的 `false` 为假，其余一律为真，包括空值、`yes`、`f`。原写的 `strconv.ParseBool`（解析失败按假）会把 `follow=yes` 判成 `Normal`，而 apiserver 把它当跟随的流，长连接就绕过了 `cmax`；理由见 `internal/requestinfo/doc.go`。各处一律调 `requestinfo.Classify`，不要在调用处自己解析布尔值。

### 3.4 网关到 agent 的传输层抽象（交给 B 线的接口）

```go
// internal/gateway/clusterproxy/transport.go
// AgentTransport 给出到某个集群 agent 端点的传输层（RFC 0002 §9.1、§9.5）。
type AgentTransport interface {
	// BaseURL 返回出站请求的 scheme 与 host（不含路径）。
	BaseURL(id assertion.ClusterID) *url.URL
	// RoundTripper 返回普通请求的传输层：可复用连接（远端隧道下是内层 TLS 上按集群复用的 HTTP/2）。
	RoundTripper(id assertion.ClusterID) http.RoundTripper
	// UpgradeRoundTripper 返回升级请求的传输层：每个请求新 Dial 一条连接、只说 HTTP/1.1
	// （远端隧道下内层 TLS 的 NextProtos 只给 "http/1.1"），DisableKeepAlives，101 之后连接归调用方。
	UpgradeRoundTripper(id assertion.ClusterID) http.RoundTripper
}

// NewLocalAgentTransport 是单集群模式（本地隧道）的实现：http://<集群 ID>.agent.matrspace.invalid，
// DialContext 经 tunnel.Dialer；升级用的 *http.Transport：DisableKeepAlives=true、ForceAttemptHTTP2=false、
// TLSNextProto={}（空映射）、ResponseHeaderTimeout=30s、DisableCompression=true。
func NewLocalAgentTransport(d tunnel.Dialer) AgentTransport
```

B 线的远端实现（内层 TLS）照 `spike/05-impersonation:…/pkg/gateway/gateway.go` 第 292–312 行：普通请求按集群缓存 `ForceAttemptHTTP2: true` 的 `*http.Transport`，会话断开（`SessionRegistry.Watch`）时丢弃；升级请求每次新建 `NextProtos: ["http/1.1"]`、`TLSNextProto` 为空映射的 `*http.Transport`，`ServerName` 与证书主体备用名核对目标集群 ID（RFC 0002 §9.5）。

---

## 4. 工作项

尺寸：S ≤ 2 人日，M 3–5 人日，L 6–10 人日。

### W1（S）共用的请求信息与长连接分类：`internal/requestinfo`（新包）

依据：RFC 0001 §4.3（“网关与 agent 都用 `RequestInfo`…两侧必须用同一个版本”）、§5.5 第 1 点、§6.9。

文件：`internal/requestinfo/requestinfo.go`、`requestinfo_test.go`、`doc.go`。

```go
package requestinfo

import "k8s.io/apiserver/pkg/endpoints/request" // 已在 go.mod（k8s.io/apiserver v0.37.2）

// Parse 按 kube-apiserver 的默认规则（APIPrefixes api/apis，GrouplessAPIPrefixes api）解析请求目标
// （去掉 /clusters/<名> 或 /k8s 前缀之后、带查询串的原始字节）。
func Parse(method, target string) (*request.RequestInfo, error)

type ConnKind uint8
const (
	Normal ConnKind = iota
	Stream
	Upgrade
)

type Protocol string
const (
	WebSocket Protocol = "websocket"
	SPDY      Protocol = "SPDY/3.1"
)

type Classification struct {
	Kind        ConnKind
	Info        *request.RequestInfo
	Protocol    Protocol // 只在 Upgrade
	Subresource string   // exec | attach | portforward | log
	TTY         bool     // exec/attach 的 tty
}

var ErrUnsupportedUpgrade = errors.New("upgrade is only supported for pods/exec, pods/attach and pods/portforward")

// IsUpgrade：httpguts.HeaderValuesContainsToken(h["Connection"], "upgrade") && h.Get("Upgrade") != ""。
// 与 httputil.ReverseProxy 的 upgradeType 判定一致（golang.org/x/net/http/httpguts，x/net 已在 go.mod）。
func IsUpgrade(h http.Header) bool
func Classify(method, target string, h http.Header) (Classification, error)
// IsProxySubresource：核心组 pods/services/nodes 的 proxy 子资源（RFC 0001 §5.5 第 1 点）。
func IsProxySubresource(info *request.RequestInfo) bool
// IsPlatformGroup：APIGroup 以 .matrspace.com 结尾或等于 matrspace.com（替换 agent 里的字符串切分）。
func IsPlatformGroup(info *request.RequestInfo) bool
```

`.golangci.yml` 的 depguard 两条 deny 的说明文字改为“只共用 internal/assertion、internal/tunnel、internal/requestinfo、internal/proxyhdr”。

测试（表驱动）：exec/attach/portforward × GET/POST × websocket/SPDY 大小写；`tty=true|1|t|yes|f|空值` → 真、`tty=false|FALSE|0|缺失` → 假、`tty=false&tty=true` 取第一个值（§3.3 的布尔规则）；`Connection: keep-alive, Upgrade`；只有 `Upgrade` 没有 `Connection` 令牌 → `Normal`；`Upgrade: h2c` → 错误；`services/x/proxy` 升级 → 错误；`?watch=true`、`?watch=1`、`/api/v1/watch/namespaces/a/pods` → `Stream`；`pods/x/log?follow=true`、`follow=yes` → `Stream`，`follow=false`、`follow=0` → `Normal`；编码变体 `%2F`、`..`。

### W2（S）出站请求头白名单：`internal/proxyhdr`（新包）

依据：RFC 0001 §5.1 第 3 点、附录 A 第 14 条。

```go
package proxyhdr

// Outbound 从空白开始构造出站请求头。身份类请求头（Impersonate-*）与断言头不在这里写：
// 前者只在 hubproxy 与 agent/impersonation 写，后者只在 clusterproxy 写。
func Outbound(in http.Header, upgrade requestinfo.Protocol) http.Header

var (
	Common    = []string{"Accept", "Accept-Encoding", "Content-Type", "User-Agent"}
	WebSocket = []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol"}
	SPDY      = []string{"X-Stream-Protocol-Version"} // 可重复，全部值照抄
)
// upgrade 非空时另写 Connection: Upgrade 与 Upgrade: <原值>。
// 不转发：Cookie、Authorization、Origin、Referer、X-CSRF-Token、Sec-WebSocket-Extensions（不协商压缩，帧扫描器只看帧头，
// 但不压缩便于排错）、Sec-WebSocket-Protocol 里以 base64url.bearer.authorization.k8s.io. 开头的项（kube-apiserver 的
// 子协议认证器把它当持有者令牌，与 Authorization 并列；代理自己的令牌失效时客户端的令牌就会被认证、顶替代理身份。含这类
// 项的那一行逐项去掉后重写，其余项与其余行照抄）、Forwarded / X-Forwarded-*（网关自己写）、Te、Trailer、Proxy-*、Matr-*、
// Audit-ID、Impersonate-*、X-Remote-*。

// ForwardedFor 只给 agent 用：取网关写的 X-Forwarded-For 原样转发（agent 端点只经隧道可达，且请求已过断言校验）。
func ForwardedFor(in, out http.Header)
```

用法：两处都在 `ReverseProxy.Rewrite` 里整体替换 `pr.Out.Header`（`ReverseProxy` 在调 `Rewrite` 之前已删逐跳头、补回 `Connection`/`Upgrade`、删 `X-Forwarded-*`；整体替换后由 `Outbound` 重新写升级头）。网关再写 `X-Forwarded-For: <客户端地址>`（取 `RemoteAddr` 的主机部分；入站的一律不采信）。

测试：对普通请求与两种升级请求，经网关与 agent 两段 `ReverseProxy` 之后到达假 apiserver 的头集合**恰好等于**白名单（加上 agent 写的身份头、`Authorization`、`Audit-ID`、`X-Forwarded-For`）；WebSocket 一组的入站子协议另带 `base64url.bearer.authorization.k8s.io.<令牌>`，到达 apiserver 时只剩正常子协议，`k8s.io/apiserver` 的子协议认证器取不到令牌；`hack/verify-identity-headers.sh` 照常通过（本包不含 `Impersonate-` 字面量）。

### W3（M）网关的长连接运行时：`internal/gateway/longconn`（新包）

依据：RFC 0001 §6.9、RFC 0002 §9.6、§9.7、总体设计 4.8。

文件：`registry.go`、`conn.go`、`wsframe.go`、`body.go`、`causes.go`、`metrics.go` 与测试（含 `wsframe_fuzz_test.go`）。

**取消原因与关闭码**（`causes.go`）：

| 变量 | WebSocket 关闭码 | 关闭原因文本（≤ 123 字节） | 触发 |
|---|---|---|---|
| `ErrMaxConnectionAge` | 4001 | `max connection age reached` | 截止时间到 |
| `ErrIdleTimeout` | 4002 | `idle timeout` | 空闲计时到 |
| `ErrSessionRevoked` | 4003 | `session revoked` | 登出 |
| `ErrUserDisabled` | 4003 | `user disabled` | `User.spec.disabled`、删除、UID 变化 |
| `ErrGroupsChanged` | 4003 | `group membership changed` | 组集合哈希变化 |
| `ErrTunnelLost` | 4004 | `cluster disconnected` | 隧道连接读写返回 `tunnel.ErrSessionLost` |
| `ErrShutdown` | 1001 | `server shutting down` | 网关退出 |
| `ErrTooManyConnections` | —（准入时 429） | — | 每集群上限 |

**登记表**（`registry.go`）：

```go
type Kind string // "exec" | "attach" | "portforward" | "watch" | "log"

type Entry struct {
	ID, RequestID          string              // jti、入口请求 ID
	Cluster                assertion.ClusterID // hub 的 /apis 流用 "hub"
	ClusterName            string
	User, UserUID          string              // matr:user:<名>
	SessionID, GroupsHash  string
	Kind                   Kind
	MaxAge, IdleTimeout    time.Duration       // IdleTimeout 为 0 表示不按空闲断开
	Started                time.Time
	cancel                 context.CancelCauseFunc
}

type Options struct{ MaxPerCluster int; Now func() time.Time }
func NewRegistry(o Options) *Registry
// Admit 登记并返回带取消原因的上下文：context.WithCancelCause(parent) 再套
// context.WithDeadlineCause(…, Started+MaxAge, ErrMaxConnectionAge)。release 在请求结束时调用（注销、记指标、写结束审计）。
func (r *Registry) Admit(parent context.Context, e Entry) (ctx context.Context, release func(), err error)
func (r *Registry) CloseWhere(cause error, match func(*Entry) bool) int
func (r *Registry) CloseAll(cause error)
func (r *Registry) Snapshot() []Entry
func EntryFrom(ctx context.Context) (*Entry, bool)
// GroupsHash：组排序去重后以 "\n" 连接取 SHA-256，取前 16 个十六进制字符。
func GroupsHash(groups []string) string
```

**劫持包装与客户端连接**（`conn.go`）：

```go
// WrapResponseWriter 只用于 Upgrade 类请求。返回的 ResponseWriter 实现 Header/Write/WriteHeader/Flush/Hijack/Unwrap。
// Hijack 调下层 Hijack，把 net.Conn 包成 clientConn；从此开始空闲计时。
func WrapResponseWriter(w http.ResponseWriter, ctx context.Context, e *Entry, proto requestinfo.Protocol) http.ResponseWriter
```

`clientConn`（**只嵌入 `net.Conn` 接口**，不能暴露具体类型的 `ReadFrom`/`WriteTo`，否则 `io.Copy` 绕过包装）：

- `Read`：读到的字节喂给客户端方向的帧扫描器（WebSocket，掩码帧）；返回数据帧载荷字节数 > 0 时刷新“最后活动时间”。SPDY 或扫描器损坏时任何字节都算活动。
- `Write`：持锁写，写出的字节喂给服务端方向的帧扫描器（不掩码），只用来知道是否停在帧边界。
- `CloseWrite`：委托给下层（`ReverseProxy` 在后端 EOF 时调用）。
- `Close`：持锁；若 `context.Cause(ctx)` 是本包的原因之一、协议是 WebSocket、服务端方向停在帧边界且扫描器未损坏，先设 1 秒写截止、写一个关闭帧 `[0x88, 2+len(reason), code>>8, code&0xff, reason...]`，再关下层连接。
- 空闲计时：`IdleTimeout > 0` 时起一个 `time.Ticker`（间隔 `min(IdleTimeout/4, 30s)`），`now - lastActivity ≥ IdleTimeout` 即 `cancel(ErrIdleTimeout)`；连接关闭时停。

**帧扫描器**（`wsframe.go`，RFC 6455 §5.2）：被动解析帧头，**从不修改字节**。状态：`hdr [14]byte`、已收头字节数、需要的头长（2；`len7==126` 加 2；`==127` 加 8；`MASK` 位加 4）、剩余载荷、当前 opcode、`broken`。`Feed(p) (dataPayload int)`；`AtBoundary() bool`；`Broken() bool`。控制帧（opcode ≥ 0x8）载荷 > 125 或 FIN 为 0、保留 opcode（0x3–0x7、0xB–0xF）、64 位长度最高位为 1 → `broken`，之后不再解析（退化为按字节计活动、不注入关闭帧）。

**响应体截止**（`body.go`）：

```go
// DeadlineBody：ctx 结束时关闭下层 body，随后的 Read 返回 (n, io.EOF)，使 ReverseProxy 正常结束响应（§2 第 6 条）。
func DeadlineBody(ctx context.Context, rc io.ReadCloser) io.ReadCloser
// 把 Stream 类请求的登记上下文挂在出站请求上下文里（出站请求本身不用它取消），ModifyResponse 取出后包 body。
func WithStreamContext(ctx, stream context.Context) context.Context
func StreamContextFrom(ctx context.Context) (context.Context, bool)
```

**指标**（`metrics.go`，注册到 `sigs.k8s.io/controller-runtime/pkg/metrics.Registry`，`internal/health` 已用它；标签低基数，不带集群与用户）：`matr_gateway_long_connections{kind}`（gauge）、`matr_gateway_long_connections_closed_total{kind,reason}`、`matr_gateway_long_connections_rejected_total{reason="limit"}`。

**审计**：`Admit` 成功写一条 `longconn start`（requestID、jti、user、cluster、kind、maxAge、idle），`release` 写 `longconn end`（加 duration、closeReason、bytesIn、bytesOut）；入口审计行由 W7 补 `status=101`。

测试：登记表并发（`-race`）；准入上限；`CloseWhere` 只关匹配项、原因先到先得；截止与空闲用 `Options.Now` 与短时长；`DeadlineBody` 让 `httputil.ReverseProxy` 返回完整的分块响应（客户端读到 EOF 而不是 `unexpected EOF`）；帧扫描器：随机切分边界（1 字节到整帧）、7/16/64 位长度、掩码与不掩码、控制帧穿插、`Go` 原生模糊测试 `FuzzFrameScanner`（不崩溃、不越界、`dataPayload` 与参考解析器一致）；关闭帧注入只在边界发生（构造“后端在帧中间断开”的用例，断言不注入）。

### W4（M）网关集群代理的长连接路径：`internal/gateway/clusterproxy`

依据：RFC 0001 §5.3、§5.5、§6.6、§6.9；RFC 0002 §9.1、§9.7；总体设计 3.4 第 4 步。

改 `clusterproxy.go`，新增 `transport.go`（§3.4）、`clusterproxy_test.go`。

```go
type Options struct {
	Clusters   client.Reader
	Assertions authserver.AssertionIssuer
	// Agents 替代原 Dialer；为 nil 时用 NewLocalAgentTransport(Dialer)（兼容）。
	Agents AgentTransport
	Dialer tunnel.Dialer
	// 长连接（RFC 0001 §6.9）。
	Registry          *longconn.Registry
	ExecMaxAge        time.Duration // 默认 4h
	StreamMaxAge      time.Duration // 默认 60m
	TerminalIdle      time.Duration // 默认 15m
	Log               logr.Logger
}
```

处理步骤（替换现有 `ServeHTTP` 的 501 分支与其后逻辑）：

1. 取 `identity.From`；解析集群一次（不变）；算 `target`（不变）。
2. `cls, err := requestinfo.Classify(r.Method, target, r.Header)`；`ErrUnsupportedUpgrade` → 400 `BadRequest`；其他解析错误 → 400。
3. `id.Credential() == session && requestinfo.IsProxySubresource(cls.Info)` → 403（RFC 0001 §5.5 第 1 点；`constraints.go` 的 `ProxySubresourcePolicy` 用这个实现）。
4. `Upgrade`：`r.ContentLength != 0 || len(r.TransferEncoding) > 0` → 400 `upgrade request must not have a body`；不读体。其余类照旧读体（≤ 3 MiB）。
5. `maxAge`：`Upgrade` 取 `ExecMaxAge`，`Stream` 取 `StreamMaxAge`；`idle`：`Upgrade` 且子资源为 exec/attach 且 `cls.TTY` 时取 `TerminalIdle`。
6. `maxAge > 0` 时 `Registry.Admit(r.Context(), Entry{…, SessionID: id.SessionID(), GroupsHash: longconn.GroupsHash(id.Groups())})`；`ErrTooManyConnections` → 429 `TooManyRequests` 加 `Retry-After: 5`；`defer release()`。
7. 签断言：`IssueClusterAssertion(ctx, id, cid, binding, authserver.IssueOptions{MaxConnectionAge: maxAge})`；`binding.BodySHA256` 对升级与空体为空。
8. 出站请求的上下文：`Upgrade` 用登记上下文（截止与撤销会让 `ReverseProxy` 关后端连接）；`Stream` 用 `r.Context()`，另以 `WithStreamContext` 挂登记上下文；`Normal` 用 `r.Context()`。
9. 一个 `httputil.ReverseProxy`：
   - `Transport`：按 `requestinfo.IsUpgrade(req.Header)` 与 `req.URL.Host` 里的集群 ID 选 `Agents.UpgradeRoundTripper` 或 `Agents.RoundTripper`。升级传输层的 `DialContext` 把隧道连接包一层：读写错误 `errors.Is(err, tunnel.ErrSessionLost)` 时 `entry.cancel(ErrTunnelLost)`（在返回错误之前），让客户端连接关闭时能补 4004。
   - `Rewrite`：`pr.Out.Header = proxyhdr.Outbound(pr.In.Header, cls.Protocol)`；写 `Matr-Assertion`、`Audit-ID = jti`、`X-Forwarded-For`；URL 与现有一致（`Opaque = "/k8s" + rest`）。
   - `ModifyResponse`：`FilterUntrustedResponse`（改：`StatusCode == 101` 时只删 `Set-Cookie`、加 CSP 与 nosniff，**不改写 `Content-Type`/`Content-Disposition`**）；有 `StreamContextFrom` 时 `resp.Body = longconn.DeadlineBody(...)`。
   - `ErrorHandler`：在现有基础上，`context.Cause` 是 `ErrTunnelLost` 时 503 加 `Retry-After: 5`；是本包其他原因时不写响应（已劫持或客户端已走）。
   - `FlushInterval: -1`（不变）。
10. `Upgrade` 类把 `w` 换成 `longconn.WrapResponseWriter(w, ctx, entry, cls.Protocol)` 再交给 `ReverseProxy`。

注意：网关业务端口的 `http.Server` 不得设 `GODEBUG=http2xconnect=1`（否则浏览器可能走 HTTP/2 扩展 CONNECT 发 WebSocket，没有 `Upgrade` 头也不能劫持）；在 `gateway.Server.Serve` 的注释与 chart 的 `extraEnv` 说明里写明。

测试（`clusterproxy_test.go`，用 `internal/tunnel/tunneltest` 的内存隧道 + 一个测试 agent 处理器；不依赖真实 apiserver）：

- 升级请求：测试 agent 用同一 `jws.Verifier` 校验断言（`rth` 与 §3.2 向量一致、`cmax == 14400`、`Audit-ID == jti`），回 101 并回显；客户端用测试里的最小 WebSocket 客户端（或 `gorilla/websocket`）收发 v5 帧。
- 带会话 cookie、`Origin` 缺失或不符 → 403（与 W7 联测）；令牌鉴权（无 cookie）不要求 `Origin`。
- 升级带请求体 → 400；`services/x/proxy` 升级 → 400；会话 + proxy 子资源普通请求 → 403。
- 截止（`ExecMaxAge = 200ms`）→ 客户端收到关闭码 4001；`tty=true` 空闲 → 4002，期间每 50ms 发 ping 帧不重置计时、发数据帧重置；非 tty 不按空闲断开。
- `CloseWhere(ErrSessionRevoked)` → 4003；`tunneltest.InMemory.Disconnect` → 4004；网关上下文取消 → 1001。
- 每集群上限 2 时第 3 条得 429。
- `Stream`：`?watch=true` 的响应在 `StreamMaxAge` 到期时以完整分块结束。
- 101 响应没有 `Content-Disposition: attachment`，有 CSP 与 nosniff，没有后端的 `Set-Cookie`。
- 出站头集合等于白名单（W2）。

### W5（M）agent 的 impersonation 代理支持长连接：`internal/agent/impersonation`

依据：RFC 0001 §5.1 第 4 点、§6.6、§6.9、§9.2（“连接类子资源的 get 与 create 一起授予或一起不授：WebSocket 客户端走 GET，SPDY 走 POST”）、§9.5、§12.3；验证 5 报告第 5 节第 1 条。

新增 `transport.go`，改 `proxy.go`、`impersonation_test.go`，新增 `proxy_test.go`。

```go
// NewUpstreamTransports 返回到本集群 apiserver 的两个匿名传输层（令牌由 tokens.Source 另加）：
// normal：rest.TransportFor(rest.AnonymousClientConfig(cfg))（client-go，含 HTTP/2）；
// upgrade：*http.Transport{TLSClientConfig: rest.TLSConfigFor(anon) 的克隆且 NextProtos=["http/1.1"],
//   ForceAttemptHTTP2: false, TLSNextProto: map[string]func(string,*tls.Conn) http.RoundTripper{},
//   Proxy: utilnet.NewProxierWithNoProxyCIDR(http.ProxyFromEnvironment), DisableKeepAlives: true,
//   ResponseHeaderTimeout: 30s}。
// 移植自 spike/05-impersonation:spikes/05-impersonation/pkg/common/common.go 的 NewUpstream。
func NewUpstreamTransports(cfg *rest.Config) (normal, upgrade http.RoundTripper, err error)

type Proxy struct {
	// …现有字段…
	// UpgradeTransports 按通道给出升级请求用的传输层（只走 HTTP/1.1）；缺少的通道一律拒绝升级。
	UpgradeTransports map[assertion.Channel]http.RoundTripper
	// MaxConnectionAgeLimit 是本集群接受的 cmax 上限，默认 assertion.MaxConnectionAgeLimit（24h）。
	MaxConnectionAgeLimit time.Duration
}
```

`internal/assertion` 加常量 `MaxConnectionAgeLimit = 24 * time.Hour`（RFC 0001 §6.9 的“至多 24 小时”）。

`serve` 的新顺序：

1. 拒外来 `Impersonate-*`、`X-Remote-*`（不变）。
2. `target := assertion.Target(r.RequestURI)`；`cls := requestinfo.Classify(...)`；`ErrUnsupportedUpgrade` → 400。
3. `Upgrade`：体必须为空（同网关），不读；否则照旧读体。
4. `Verify`（不变，binding 体项为空）；`Audit-ID == jti`（不变）。
5. `IsHub && requestinfo.IsPlatformGroup(cls.Info)` → 403（替换 `isPlatformGroupPath`）。
6. 长连接（`Stream`、`Upgrade`）：`claims.MaxConnectionAge` 必须在 `(0, MaxConnectionAgeLimit]`，否则 401 `invalid cluster assertion`，日志原因 `cmax missing or out of range`。
7. `Upgrade` 且 `claims.Channel != console` → 403（mcp 通道永不提供 exec/attach/端口转发，RFC 0001 §12.3 成员集群不变量表；双保险，主路径由 mcp impersonator 的 RBAC 保证）。
8. 上下文：`Upgrade` 用 `context.WithDeadline(r.Context(), now + cmax + assertion.ClockSkew)`；`Stream` 用 `r.Context()`，并在 `ModifyResponse` 里 `DeadlineBody`（agent 侧自带一份 20 行的实现，不引用网关包；或把 `DeadlineBody` 放进 `internal/proxyhdr` 旁的共用小包，实现者二选一，不得让 agent 引用 `internal/gateway/...`）。
9. 选 `ReverseProxy`：`Upgrade` 用 `upgradeProxies[ch]`（`Transport = UpgradeTransports[ch]`），其余用 `proxies[ch]`。两组的 `Rewrite`：`pr.Out.Header = proxyhdr.Outbound(pr.In.Header, cls.Protocol)`、`proxyhdr.ForwardedFor(pr.In.Header, pr.Out.Header)`、`setImpersonation(pr.Out.Header, claims)`、`Audit-ID`；URL 与 `Host` 照旧。
10. 开始与结束各写一行日志（jti、kind、通道、时长、关闭原因），成员一侧的审计由 kube-apiserver 记录（`auditID == jti`）。

`cmd/matr-apiserver/hub.go` 的 `serveLocalAgent` 改用 `NewUpstreamTransports`：`Transports[console] = tokens.Transport(normal, memberImpersonator)`、`UpgradeTransports[console] = tokens.Transport(upgrade, memberImpersonator)`。B 线的 `cmd/matr-agent` 用同一份 `Proxy`。

RBAC：hub 上**不改**（环境命名空间的上限 `matr:impersonator:console:environment` 已含全部 `impersonate-on` 动词，用户侧 `admin` 内置角色含 `pods/exec|attach|portforward` 的 get 与 create——验证 5 报告第 5 节第 1 条注明“内置的 edit 都有”）。B 线的 `charts/matr-agent` 给成员集群 console impersonator 的上限时，连接类子资源必须同时给 `impersonate-on:user-info:get` 与 `create`（RFC 0001 §9.2、决定 D-5、H-6），mcp 两者都不给。

测试：

- 单元（`proxy_test.go`，`httptest.NewUnstartedServer` + `EnableHTTP2 = true` + `StartTLS` 作假 apiserver，回 101 后回显）：SPDY `POST` 经 `UpgradeTransports` 成功；同一请求若误用 `normal`（HTTP/2）失败——锁住 §0 第 2 点；WebSocket `GET` 成功；不带 `cmax`、`cmax = 86401` → 401；mcp 通道升级 → 403；体非空的升级 → 400；截止生效（`cmax = 1`，1 秒加宽限后两端关闭）；出站头集合等于白名单加身份头；把三个 Skip 的占位用例实现掉（外来 `Impersonate-*`、受众不符、目标向量）。
- envtest（`internal/agent/impersonation`，`envtestutil`，Kubernetes 1.37 资产，受限 impersonation 默认开）：按 chart 建两个 impersonator 与环境命名空间的 RoleBinding；建一个不会被调度的 Pod；经 `Proxy` 以 (u2) 对环境命名空间里的 Pod 发 WebSocket 升级，期望 kube-apiserver 在授权之后、因 Pod 没有节点而拒绝（4xx 且不是 403），对 `kube-system` 期望 403；用户 RBAC 只有 `view` 时期望 403。envtest 里 TokenRequest 是否可用要在实现时确认；不可用则这组用例移到 kind e2e（W14）。

### W6（S）断言签发、身份与撤销回调

依据：RFC 0001 §5.2、§6.6、§6.9。

- `internal/authserver/authserver.go`：

  ```go
  type IssueOptions struct {
  	// MaxConnectionAge 大于 0 时写进 cmax（向上取整到秒）。
  	MaxConnectionAge time.Duration
  }
  type AssertionIssuer interface {
  	IssueClusterAssertion(ctx context.Context, subject *identity.Identity, audience assertion.ClusterID,
  		binding assertion.RequestBinding, opts IssueOptions) (assertion.Signed, error)
  }
  ```

  `ClusterAssertions.IssueClusterAssertion` 写 `Claims.MaxConnectionAge`；`opts.MaxConnectionAge > assertion.MaxConnectionAgeLimit` 返回错误（签发方自检）。
- `internal/gateway/identity`：`Result.SessionID string`；`Identity.SessionID() string`（`newIdentity` 拷贝）。`authserver.Local.Authenticator` 填 `s.ID`。令牌类凭据（A 线）以后填令牌的 jti 或空。
- `internal/authserver/local.go`：`func (l *Local) OnRevoke(fn func(sessionID, userName string))`；`serveLogout` 在写 `revoked` 之后同步调用已注册的回调。A 线的撤销列表（RFC 0001 §8.3，跟进项第 2 条）落地后在它的 informer 回调里调同一个登记表接口。
- `internal/assertion/assertiontest/vectors.go`：加 §3.2 的三条向量；`internal/assertion/jws` 的测试加“带 `cmax` 的声明能签能验”。

### W7（S）过滤器：升级请求的 Origin 校验与审计

依据：RFC 0001 §5.5 第 5 点、§6.2；总体设计 4.8“经 cookie 鉴权的 WebSocket / SSE 升级必须校验 Origin 等于控制台源”。

- `filters.WithCSRF`：`GET/HEAD/OPTIONS` 分支里，若 `requestinfo.IsUpgrade(r.Header)` 且带会话 cookie，则**必须**有 `Origin`，且 `u.Host == r.Host || allowedOrigin(o)`（与现有非安全方法的判定相同；`ExternalURL` 改为必填之前沿用 Host 回退）；否则 403 `cross-origin upgrade rejected`。SPDY 的 `POST` 走原有分支（CSRF 头 + Origin）。
- `statusWriter.Hijack` 成功时记 `code = 101`。
- `filters.Annotate(ctx, kv ...any)`：往审计槽里追加字段，入口审计行带 `longConn`、`cluster`、`jti`、`closeReason`。
- 测试：cookie + 升级 + 无 Origin / 他源 / 同源 / 允许的开发源；无 cookie 的升级不检查；审计行状态为 101。

### W8（S）本地隧道的会话断开语义：`internal/tunnel/local`

依据：RFC 0002 §9.1、§9.7。

- `Tunnel` 记录 `Dial` 返回的每条连接（`map[*sessionConn]struct{}`，连接 `Close` 时移除）。`sessionConn` 包住 `net.Pipe` 的客户端一端：`lost` 标志置位后，`Read`/`Write` 的错误一律包成 `fmt.Errorf("%w", tunnel.ErrSessionLost)`。
- `Serve` 退出时：先置位全部 `lost`，再关闭全部连接（含已被 agent 侧劫持的那一端），再关 listener 与 server。
- 测试：建立一条劫持后的长连接，取消 `Serve` 的 ctx，网关一侧读到 `errors.Is(err, tunnel.ErrSessionLost)`。

### W9（S）组装、参数与 chart

依据：RFC 0001 §6.9；RFC 0002 §9.6；决定 R-4（单副本网关）。

`internal/gateway/server.go` 的 `Options` 增加并在 `BindFlags`、`Validate` 里处理：

| 参数 | 字段 | 默认 | 校验 |
|---|---|---|---|
| `--exec-max-connection-age` | `ExecMaxConnectionAge time.Duration` | `4h` | `0 < v ≤ 24h` |
| `--stream-max-connection-age` | `StreamMaxConnectionAge` | `60m` | `0 < v ≤ 24h` |
| `--terminal-idle-timeout` | `TerminalIdleTimeout` | `15m` | `0 < v ≤ ExecMaxConnectionAge` |
| `--max-long-connections-per-cluster` | `MaxLongConnectionsPerCluster int` | `128` | `≥ 1` |

`cmd/matr-apiserver/hub.go`：

- 建 `reg := longconn.NewRegistry(…)`，交给 `clusterproxy.Options`（与四个参数）。
- `h.local.OnRevoke(func(sid, _ string) { reg.CloseWhere(longconn.ErrSessionRevoked, func(e *longconn.Entry) bool { return e.SessionID == sid }) })`。
- `User` informer（`h.cache` 里已有）的更新与删除：`spec.disabled`、删除中、UID 变化 → `CloseWhere(ErrUserDisabled, e.User == authserver.UserName(name))`。
- `GlobalRoleBinding` informer 的增删改：1 秒去抖后，对 `reg.Snapshot()` 里每个用户 `Directory.Groups(ctx, name)` 重算哈希，不等即 `CloseWhere(ErrGroupsChanged, 该用户且哈希不等)`；另每 60 秒全量核对一次（缓存事件丢失的兜底）。RBAC 编译（A 线，跟进项第 3 条）落地后，组来源变化的事件改由它触发，接口不变。
- 退出：在 `srv.Start` 返回前（ctx 取消时）先 `reg.CloseAll(longconn.ErrShutdown)`，再 `Shutdown`（`http.Server.Shutdown` 不跟踪已劫持的连接）。
- hub 代理（`/apis`）上的 `?watch=true`：同样按 `Stream` 登记（`Cluster = "hub"`）并在 `ModifyResponse` 里 `DeadlineBody`，60 分钟到期（RFC 0001 §6.9 的 watch 一行不分路径）。

`charts/matrspace/values.yaml`：

```yaml
apiserver:
  # 长连接（RFC 0001 §6.9；RFC 0002 §9.6）。exec、attach、端口转发与终端的最长寿命至多 24h。
  longConnections:
    execMaxAge: 4h
    streamMaxAge: 60m
    terminalIdleTimeout: 15m
    maxPerCluster: 128
```

`values.schema.json`：三个时长 `type: string`、`pattern: "^([0-9]+h)?([0-9]+m)?([0-9]+s)?$"`、`minLength: 2`；`maxPerCluster` `type: integer, minimum: 1`。`templates/apiserver-deployment.yaml` 的 `args` 加四行 `--…={{ … }}`。`ci/full-values.yaml` 给一组非默认值；`make verify-charts` 通过。离线包的 `install.sh` 不需要新参数（用默认值）。

### W10（M）控制台终端

依据：总体设计 4.8（xterm.js；终端；CSP `script-src 'self'`）；验证 7（`@xterm/xterm` 6.0.0，DOM 渲染器，0 条 CSP 违规）；RFC 0001 §5.5 第 5 点。

**依赖**（`console/pnpm-workspace.yaml` 的 `catalog`；`apps/shell/package.json` 的 `dependencies` 写 `"catalog:"`）：

| 包 | 版本 | 许可 | 依据 |
|---|---|---|---|
| `@xterm/xterm` | `6.0.0` | MIT | 验证 7 所用版本；npm 上 6.x 的最新正式版（2026-12-10 `npm view` 核对，发布于 2025-12-22，满足 `minimumReleaseAge`） |
| `@xterm/addon-fit` | `0.11.0` | MIT | 与 xterm 6.0.0 同日发布的配套正式版，没有 peerDependencies（同上核对） |

两者不进 Module Federation 的共享清单（RFC 0003 §9.2 只共享 React、ReactDOM、sdk、ui）；`allowBuilds` 不变（两包没有安装脚本）。许可声明由 `hack/release/notices.py` 的 `pnpm licenses list` 自动收进 `console-dependencies.txt`（决定 R-8）。

**SDK：`packages/sdk/src/api/exec.ts`**（协议与会话，不依赖 xterm；从 `src/index.ts` 导出，插件 API 次版本加 1）：

```ts
export const EXEC_SUBPROTOCOLS = ['v5.channel.k8s.io', 'v4.channel.k8s.io'] as const;
export const ExecChannel = { Stdin: 0, Stdout: 1, Stderr: 2, Error: 3, Resize: 4, Close: 255 } as const;
export const GatewayCloseCode = { MaxConnectionAge: 4001, IdleTimeout: 4002, SessionRevoked: 4003, ClusterDisconnected: 4004 } as const;

export interface PodExecOptions {
  cluster: string; namespace: string; name: string; container: string;
  command: readonly string[]; tty: boolean; stdin: boolean;
}
/** /clusters/<c>/api/v1/namespaces/<ns>/pods/<name>/exec?command=…(逐个参数)&container=…&stdin=true&stdout=true&tty=true；
 *  tty 为假时另加 stderr=true（tty 时 kubelet 忽略 stderr）。 */
export function podExecPath(o: PodExecOptions): string;
/** 同源的 ws(s) 地址：location.protocol 为 https: 时用 wss:。 */
export function websocketURL(path: string): string;
export function encodeStdin(data: string | Uint8Array): Uint8Array;           // [0, ...utf8]
export function encodeResize(cols: number, rows: number): Uint8Array;        // [4, ...utf8('{"Width":c,"Height":r}')]
export function decodeFrame(data: ArrayBuffer): { channel: number; payload: Uint8Array }; // 空帧忽略
/** 错误通道（3）上的 metav1.Status：Success；或 Failure 且 reason 为 NonZeroExitCode 时从
 *  details.causes 里 type 为 ExitCode 的那一项的 message 取退出码（client-go v4.go 的 errorDecoderV4 同法）。 */
export function parseExitStatus(payload: Uint8Array): { success: boolean; exitCode?: number; message?: string };

export type WebSocketFactory = (url: string, protocols: readonly string[]) => WebSocket;
export interface ExecHandlers {
  onOpen(protocol: string): void;
  onOutput(bytes: Uint8Array, stream: 'stdout' | 'stderr'): void;
  onExit(status: ReturnType<typeof parseExitStatus>): void;
  onClose(code: number, reason: string, opened: boolean): void;
}
export interface ExecSession { send(data: string | Uint8Array): void; resize(cols: number, rows: number): void; close(): void }
export function openPodExec(o: PodExecOptions, h: ExecHandlers, factory?: WebSocketFactory): ExecSession; // binaryType='arraybuffer'
```

`ApiClient` 增加 `authorization.review(attrs)`（W12 用）。`createApiClient(http, { webSocket?: WebSocketFactory })`：模拟网关模式下由外壳注入假的 WebSocket。

**外壳**：

- `apps/shell/src/routes/resource/terminal-tab.tsx`：`TerminalTab({ cluster, pod })`。容器下拉（只列 `status.containerStatuses[].state.running` 的普通容器）；Shell 下拉：自动（默认）/ `sh` / `bash`。自动的命令：`["/bin/sh", "-c", "export TERM=xterm-256color; if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"]`。挂载时连接；`new Terminal({ scrollback: 5000, fontFamily: 令牌里的等宽字体, theme: xtermTheme(), convertEol: false })`，`FitAddon`；`ResizeObserver` → 100ms 去抖 `fit()` → `session.resize(cols, rows)`；`onOpen` 后立即发一次 resize；`term.onData(d => session.send(d))`；`onOutput` → `term.write(bytes)`（xterm 直接收 UTF-8 字节）。状态条：连接中 / 已连接（显示协商的子协议）/ 已结束（原因）；“重新连接”按钮。卸载时 `session.close()`（1000）与 `term.dispose()`。
- 关闭原因的文案：4001 “会话已达最长时长（{h} 小时）”、4002 “终端空闲超过 {m} 分钟，已断开”、4003 “登录状态已失效或权限已变化”、4004 “集群已断开”；错误通道 Success → “进程已退出”，非零退出码 → “进程已退出（退出码 N）”；`opened === false` 的 1006 → 先查 Pod（不存在 / 未运行）与 W12 的权限（`pods/exec` 的 `get` 与 `create`），给出“没有进入该容器的权限”或“连接失败（集群未连接或被网关拒绝）”——浏览器拿不到握手失败的 HTTP 状态码。
- `apps/shell/src/terminal/xterm-theme.ts`：由 `--matr-*` 令牌（`getComputedStyle`）生成 xterm 主题，随明暗主题切换。
- `detail.tsx`：Pod 的页签加 `terminal`（Pod 处于 Running 且 W12 判定可 exec 时显示）；页签与容器由路由查询参数 `tab`、`container` 决定（`router.tsx` 给两条对象路由加 `validateObjectSearch`，`tab ∈ overview|yaml|logs|terminal|pods|revisions`）。
- i18n：`shell.terminal.*`（中、英）。
- 模拟网关：`apps/shell/src/api/mock-exec.ts`，一个假 `WebSocket`：协商 `v5.channel.k8s.io`，打印提示符 `$ `，回显输入，`exit` 回错误通道 Success 后关闭 1000；`PUBLIC_MATR_MOCK_API=true` 时注入。
- CSP：网关现在只下发 `script-src 'self'`；xterm 的 DOM 渲染器插入 `<style>` 元素，当前不受限。D 线以后收紧 `style-src-elem` 时必须带上终端页的回归（验证 7 已在只报告模式下记录 xterm 插入内联样式）。`connect-src` 若以后加上，须含同源的 `wss:`（写进 `internal/gateway/console/console.go` 的 TODO）。

测试：`packages/sdk/src/api/exec.test.ts`（编码与解码、退出码解析、`podExecPath` 的参数顺序与编码、v4 回落）；`terminal-tab.test.tsx`（假 WebSocket：打开后先发 resize、键入转成通道 0、4002 显示空闲文案、卸载时关闭）；Playwright `e2e/terminal.spec.ts`（模拟网关：打开 Pod 的终端页签，键入 `echo hi`，看到回显；`exit` 后显示“进程已退出”）。

### W11（M）工作负载的容器组、日志与终端入口、版本记录与回滚

依据：出口标准第 2 条“扩缩、回滚、看日志、进终端”对 Deployment 与 StatefulSet；kubectl 的 `rollout undo` 算法（`k8s.io/kubectl/pkg/polymorphichelpers/rollback.go` 的 `DeploymentRollbacker`、`StatefulSetRollbacker`、`DaemonSetRollbacker`，实现时对照 kubectl v1.37 源码核对细节）。回滚在浏览器里算补丁、以用户身份经 `/clusters/{name}` PATCH，所以经控制台与经 kubectl 的权限结果由同一组 RBAC 决定（需要 `replicasets`/`controllerrevisions` 的 list 与工作负载的 patch；`admin`、`edit` 都有，`view` 只能看）。不新增服务端 API，不新增“代用户执行”的组件（RFC 0001 §5.2 第 3 点）。

**文件**：

- `apps/shell/src/resources/selector.ts`：`labelSelectorString(sel: LabelSelector): string`——`matchLabels` → `k=v`；`matchExpressions`：`In` → `k in (a,b)`、`NotIn` → `k notin (a,b)`、`Exists` → `k`、`DoesNotExist` → `!k`；逗号连接；值按 `encodeURIComponent` 交给查询串。
- `apps/shell/src/resources/rollout.ts`：

  ```ts
  export const REVISION_ANNOTATION = 'deployment.kubernetes.io/revision';
  export const CHANGE_CAUSE_ANNOTATION = 'kubernetes.io/change-cause';
  export const POD_TEMPLATE_HASH_LABEL = 'pod-template-hash';
  /** kubectl 的 annotationsToSkip：回滚时这些键保留 Deployment 当前的值，不从 ReplicaSet 拷。 */
  export const ANNOTATIONS_TO_SKIP = [
    'kubectl.kubernetes.io/last-applied-configuration', 'deployment.kubernetes.io/revision',
    'deployment.kubernetes.io/revision-history', 'deployment.kubernetes.io/desired-replicas',
    'deployment.kubernetes.io/max-replicas', 'deprecated.deployment.rollback.to',
  ] as const;

  export interface Revision {
    revision: number; name: string; created?: string; images: string[];
    changeCause?: string; current: boolean; source: KubeObject; // ReplicaSet 或 ControllerRevision
  }
  export function deploymentRevisions(d: KubeObject, replicaSets: readonly KubeObject[]): Revision[];
  export function controllerRevisions(owner: KubeObject, revs: readonly KubeObject[]): Revision[];
  export type RollbackPlan =
    | { kind: 'patch'; type: 'json' | 'strategic'; patch: unknown; from: number; to: number }
    | { kind: 'skip'; reason: 'paused' | 'noHistory' | 'notFound' | 'alreadyCurrent'; revision?: number };
  export function planDeploymentRollback(d: KubeObject, replicaSets: readonly KubeObject[], toRevision = 0): RollbackPlan;
  export function planControllerRevisionRollback(owner: KubeObject, revs: readonly KubeObject[], toRevision = 0): RollbackPlan;
  ```

**Deployment 的算法**：

1. `d.spec.paused` 为真 → `skip: paused`（kubectl 同样拒绝暂停中的 Deployment）。
2. 历史 = `GET /clusters/<c>/apis/apps/v1/namespaces/<ns>/replicasets?labelSelector=<labelSelectorString(d.spec.selector)>` 里 `ownerReferences` 有 `controller: true` 且 `uid == d.metadata.uid` 的项；版本号取注解 `deployment.kubernetes.io/revision` 的整数，取不到的忽略。
3. 目标：`toRevision > 0` 取相等者，没有 → `notFound`；`toRevision == 0` 取版本号第二大者，历史不足 2 → `noHistory`。
4. `tmpl = clone(target.spec.template)`，删 `metadata.labels['pod-template-hash']`；与 `d.spec.template` 深比较相等 → `alreadyCurrent`（kubectl 的“skipped rollback”）。
5. 注解：先取 `d.metadata.annotations` 里 `ANNOTATIONS_TO_SKIP` 的键，再并入 `target.metadata.annotations` 里不在 `ANNOTATIONS_TO_SKIP` 的键（kubectl 同法，带回旧版本的 `change-cause`）。
6. 补丁（`Content-Type: application/json-patch+json`）：

   ```json
   [
     {"op": "replace", "path": "/metadata/resourceVersion", "value": "<d 的 resourceVersion>"},
     {"op": "replace", "path": "/spec/template", "value": <tmpl>},
     {"op": "add",     "path": "/metadata/annotations", "value": <注解>}
   ]
   ```

   第一项是本平台加的乐观并发：补丁结果带上读取时的 `resourceVersion`，对象已被改动时 kube-apiserver 返回 409，控制台提示刷新重试（kubectl 没有这一项）。注解用 `add` 而不是 kubectl 的 `replace`，免得 `annotations` 缺失时补丁失败。

**StatefulSet 与 DaemonSet 的算法**：

1. 历史 = `controllerrevisions?labelSelector=<owner.spec.selector>` 里受 owner 控制（controller `uid` 相等）的项，按 `revision`（整数字段）排序。
2. 目标同上（第二大或指定）。当前版本：StatefulSet 标 `status.updateRevision` 指向的那一项（`currentRevision != updateRevision` 时另标“更新中”）；DaemonSet 标版本号最大者。
3. `cr.data` 是控制器写入的策略合并补丁 `{"spec":{"template":{…,"$patch":"replace"}}}`；去掉 `$patch` 后与 `owner.spec.template` 深比较，相等 → `alreadyCurrent`。
4. 补丁：`Content-Type: application/strategic-merge-patch+json`，体 = `cr.data` 深合并 `{"metadata":{"resourceVersion":"<owner 的 rv>"}}`（kubectl 直接以 `cr.data` 作策略合并补丁，本平台多加乐观并发）。

**界面**：

- `kinds.ts`：`ResourceKind` 加 `pods?: true`（Deployment、StatefulSet、DaemonSet、Job）、`rollout?: 'replicaSet' | 'controllerRevision'`（Deployment → replicaSet；StatefulSet、DaemonSet → controllerRevision）；StatefulSet 的 `template` 改为 `'StatefulSet'`，Secret 改为 `'Secret'`。
- `manifest.ts` 加模板：`StatefulSet`（带 `serviceName: web` 与同一文件里 `---` 分隔的无头 Service，`replicas: 1`，不带 `volumeClaimTemplates` 以免在没有默认 StorageClass 的离线单节点上挂起）、`Secret`（`type: Opaque`、`stringData`）。
- `routes/resource/pods-tab.tsx`：按选择器列 Pod（名字、就绪、状态、重启、节点、创建时间），每行“日志”“终端”两个链接，跳到 Pod 详情页 `?tab=logs|terminal&container=<第一个容器>`；Job 同样适用。
- `routes/resource/revisions-tab.tsx`：表格（版本、名字、镜像、变更原因、创建时间、当前标记），每行“回滚到此版本”（当前版本禁用）；页面操作区另加“回滚”（回到上一个版本）。确认对话框列出“从版本 A 回滚到版本 B”与两边镜像的差异；`skip` 的四种原因各有文案；成功后失效该资源与 ReplicaSet / ControllerRevision 的查询缓存。
- 可选（不计入出口）：“重新启动”——对 `spec.template.metadata.annotations["kubectl.kubernetes.io/restartedAt"]` 写当前时间（kubectl `rollout restart` 同法）。

**模拟网关**（`apps/shell/src/api/mock-gateway.ts`）：PATCH 增加 `application/json-patch+json`（`add`、`replace`、`remove`、`test`，JSON Pointer）与 `application/strategic-merge-patch+json`（按 merge patch 处理，遇到带 `"$patch":"replace"` 的对象整体替换）；补丁结果的 `resourceVersion` 与当前不等时 409；Deployment 的模板变化时生成新的 ReplicaSet（版本号加一、写注解、旧的副本数归零），StatefulSet / DaemonSet 的模板变化时生成新的 ControllerRevision；种子数据加一个有三个历史版本的 Deployment 与一个有两个版本的 StatefulSet；另加一个集群 `member-1`（`clusterNames`）供“切换集群”的用例。

测试：`selector.test.ts`；`rollout.test.ts`（暂停、历史不足、指定版本不存在、已是当前、注解保留与带回、`pod-template-hash` 不参与比较、补丁形状与 kubectl 一致、乐观并发项）；`revisions-tab.test.tsx`（409 的提示）；Playwright `e2e/rollback.spec.ts`（模拟网关：Deployment 回滚到上一版本后镜像列变回旧值）与 `e2e/workload.spec.ts`（Deployment → 容器组 → 日志 / 终端）。

### W12（S）按权限显示操作；切换集群

依据：出口标准第 2 条“单集群和切换集群后都可用”“经控制台与经 kubectl 得到相同的权限结果”；RFC 0001 §9.2（成员角色与自查接口的 `impersonate-on:user-info:create`，hub 的 `hub-read` 已含）。

- SDK：`client.authorization.review({ cluster, namespace?, group, resource, subresource?, verb, name? }): Promise<boolean>` → `POST /clusters/<c>/apis/authorization.k8s.io/v1/selfsubjectaccessreviews`（不带 cluster 时发到 `/apis/authorization.k8s.io/...` 不在 `/apis` 白名单里，所以 hub 平台资源不做预检，照旧按错误显示）。
- 外壳 `src/api/access.ts`：`useCan(attrs)`（react-query，键含集群、命名空间、组、资源、子资源、动词，`staleTime: 60_000`；请求失败按“允许”处理，由服务端裁决）。
- 用它替换 `kinds.ts` 的静态 `readOnly`（创建、编辑、删除、扩缩、回滚、终端各自的动词：create、update、delete、patch `*/scale`、patch、`pods/exec` 的 get 与 create 两者都要）。`readOnly` 只保留给没有写语义的 Event。这是界面提示，不是授权：受限 impersonation 下真实结果是“用户 RBAC ∩ impersonator 上限”，SelfSubjectAccessReview 只反映前者，两者不一致时按钮可见、服务端返回 403，界面显示错误。
- 切换集群（`layout/root-layout.tsx`）：在资源详情页切换时跳到新集群的同类资源列表（现有行为）；在“全部资源”页（W13）切换时保留组、版本与资源。集群没有隧道会话时网关返回 503 加 `Retry-After`，`ErrorView` 已显示；终端页签因路由变化而卸载，会话随之关闭。
- 测试：`access.test.ts`（缓存键、失败按允许）；Playwright `e2e/switch-cluster.spec.ts`（模拟网关的 `member-1`：切换后列表与详情、扩缩可用）。

### W13（L）通用资源浏览器（“其余资源经通用资源浏览器管理”）

依据：总体设计 4.8“通用资源浏览器”(a)：经 `/clusters/{name}/...` 透传 apiserver 的 Table 响应，任意资源第一天就有列表、详情、YAML。v0.3.0 只做 (a)；(b)（`/query` 的分页排序过滤）与表单层不在本文。

- SDK：
  - `client.discovery.resources(cluster): Promise<ApiResource[]>`：`GET /clusters/<c>/api` 与 `/clusters/<c>/apis`，`Accept: application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json;q=0.9`（聚合发现 v2；未核对，印象中是 1.30 起 GA，纳管档 1.35 起全部支持——实现时对照上游文档核对；不支持时服务端按 `q=0.9` 回落到旧的 `APIGroupList`，SDK 须同时能解析两种）。从 `items[].versions[0].resources[]` 取 `resource`、`responseKind`、`scope`、`verbs`、`shortNames`、`categories`，跳过没有 `list` 动词与带 `/` 的子资源。发现类非资源请求在 hub 的成员角色上限里已授（`nonResourceURLs` 的 `impersonate-on:user-info:get`）。
  - `client.resources.table(ref, { limit, continue, labelSelector })`：`Accept: application/json;as=Table;v=v1;g=meta.k8s.io,application/json;q=0.9`，`limit=100`；返回 `columnDefinitions`、`rows[].cells`、`rows[].object.metadata`（`PartialObjectMetadata`）与 `metadata.continue`。响应 `Content-Type` 是 `application/json`，在网关的白名单内。
- 外壳路由：`/clusters/$cluster/api-resources`（按 API 组分组、可搜索的资源目录）、`/clusters/$cluster/api-resources/$group/$version/$resource`（Table 列表：只显示 `priority == 0` 的列，“加载更多”按 `continue`，命名空间筛选沿用现有组件；`$group` 以 `core` 表示核心组）、`…/$resource/$name?namespace=`（详情：YAML 查看与编辑（`PUT`）、删除；复用 `YamlTab` 与 `ConfirmDialog`）。侧栏的集群导航加“全部资源”。已有精修页的资源在目录里直接链到精修页。
- “从 YAML 创建”：`manifest.ts` 的映射表查不到的 `kind` 改按发现结果映射（`apiVersion` + `kind` → 资源复数名与作用范围），覆盖 CRD。
- 测试：发现 v2 解析（核心组 `metadata.name` 为空、多个版本取第一个）、Table 渲染与翻页、模拟网关的 Table 响应；Playwright 打开“全部资源”→ `ReplicaSet` 列表。

### W14（M）测试设施与验证

**1. `hack/smoke-hub.sh`（离线包的安装自检也调用它）**——替换第 163–165 行，新增（都用 curl，只验握手与拒绝，不解析帧）：

| 用例 | 请求 | 期望 |
|---|---|---|
| WebSocket exec 握手 | `GET …/pods/${pod}/exec?command=/pause&command=-v&container=main&stdout=true`，`--http1.1`，`Connection: Upgrade`、`Upgrade: websocket`、`Sec-WebSocket-Version: 13`、`Sec-WebSocket-Key: <16 字节随机数的 base64>`、`Sec-WebSocket-Protocol: v5.channel.k8s.io`、`Origin: ${URL}`，`-D headers --max-time 10`，忽略 curl 退出码 | 响应头首行 `HTTP/1.1 101`；`Sec-WebSocket-Protocol: v5.channel.k8s.io`。101 来自 kube-apiserver，说明会话、断言、impersonation 与用户 RBAC 全部通过。若体里能看到 `pause.c`（pause 的 `-v` 打印版本，实现时核对；不成立就改用不存在的命令名并看错误通道里的 `not found`）再记一项 |
| SPDY exec 握手 | 同一路径，`POST`，`Upgrade: SPDY/3.1`、`X-Stream-Protocol-Version: v4.channel.k8s.io`，带 `X-CSRF-Token` | `HTTP/1.1 101` |
| Origin 不符 | 同第一行，`Origin: https://evil.invalid` | 403 |
| 不支持的升级 | 对 `…/configmaps` 发 WebSocket 升级头 | 400 |
| 回滚 | 改 Deployment 的镜像（`application/merge-patch+json`）→ 等 ReplicaSet 版本 2 出现 → 按 §W11 的 JSON 补丁回滚到版本 1 | 200；Deployment 的模板镜像回到 `${IMAGE}`，出现版本 3 的 ReplicaSet |
| StatefulSet | 建 StatefulSet（`${IMAGE}`）、扩到 2、改镜像、按 ControllerRevision 回滚、删除 | 各步 2xx |
| Secret | 建、读（环境命名空间里）、删 | 2xx |

`--image` 默认仍是 pause（离线包里一定有）；第二个镜像用离线包里的 `registry.k8s.io/etcd:3.6.8-0`（改镜像再回滚用）。

**2. Go 端到端：`test/e2e/longconn`（新目录，构建约束 `e2e`）**——用 client-go 的执行器，覆盖数据面；在 kind 与实验室虚拟机上都能跑：

- 环境变量：`MATR_E2E_URL`、`MATR_E2E_CACERT`、`MATR_E2E_USER`（默认 `admin`）、`MATR_E2E_PASSWORD_FILE`、`MATR_E2E_CLUSTER`（默认 `host`；B 线落地后加 `member-1`）、`MATR_E2E_IMAGE`（默认 pause）、`MATR_E2E_SERVER_IMAGE`（默认 `registry.k8s.io/etcd:3.6.8-0`，端口转发的目标：`etcd --listen-client-urls http://0.0.0.0:2379 --advertise-client-urls http://127.0.0.1:2379 --data-dir /tmp/etcd`，经转发 `GET /health`）。
- 登录：`POST /login` 拿 cookie；`rest.Config{Host: URL + "/clusters/" + cluster, TLSClientConfig.CAFile, WrapTransport: 加 Cookie、Origin 与（POST 时）X-CSRF-Token}`——A 线的令牌落地之前以此代替 kubectl；落地后同一组用例改用令牌并加 kubectl 工作流（移植 `spike/05-impersonation:spikes/05-impersonation/scripts/t-kubectl.sh` 的 get -w、logs -f、exec、exec -i、port-forward 五步）。
- 用例：`remotecommand.NewWebSocketExecutor`（v5）exec 取 stdout 与退出码；`NewSPDYExecutor` exec；`exec -i`（stdin）；attach 到 `stdin: true, tty: true` 的容器；`portforward` 经 WebSocket 隧道（`portforward.NewSPDYOverWebsocketDialer`）与纯 SPDY 各一次；`logs?follow=true` 与 `?watch=true` 收到数据；平台管理员 exec `kube-system` 的 Pod → 403；断开类：网关以 `--exec-max-connection-age=1m --terminal-idle-timeout=30s --stream-max-connection-age=1m` 部署时（`helm upgrade --set apiserver.longConnections.*`）分别得到 4001、4002、watch 正常结束；登出后已开的 exec 得 4003；禁用用户（`kubectl patch user … disabled=true`，用 hub 的管理员 kubeconfig）后 4003。
- 构建给虚拟机：`GOOS=linux GOARCH=amd64 go test -c -tags e2e -o bin/e2e-longconn.test ./test/e2e/longconn`。
- 新测试依赖（只在 go.mod 里出现、不进产品二进制）：`github.com/gorilla/websocket`、`github.com/moby/spdystream`，以 `go mod tidy` 的结果为准；`make verify-gomod` 照常。

**3. kind（验证服务器上的 `make dev` 环境）**：每晚跑 `make test-e2e`（含 `test/e2e/longconn`）；镜像可额外用 `spike/05-impersonation:spikes/05-impersonation/pkg/testapp` 移植成的 `test/e2e/testapp`（只供 kind，不进离线包）做 HTTP 回显与 exec 回显。B 线的成员集群接入后，同一组用例对 `matr-member-1` 再跑一遍（“切换集群后都可用”的服务端部分）。

**4. 实验室虚拟机（离线）**：

1. `make release-fetch && make release RELEASE_VERSION=v0.3.0-rc.N`；`make` 另产出 `bin/e2e-longconn.test`。
2. `hack/lab/lab.sh restore ubuntu2404-off1 <干净快照> --start`；拷包（与 alpha.1 同法）与测试二进制：`hack/lab/lab.sh ssh ubuntu2404-off1 'cat > /tmp/e2e-longconn.test' < bin/e2e-longconn.test`。
3. `sudo ./install.sh --yes`：安装末尾的自检即扩展后的 `smoke-hub.sh`，须全部通过。
4. `sudo MATR_E2E_URL=https://127.0.0.1:30443 MATR_E2E_CACERT=/etc/matrspace/pki/ca.crt MATR_E2E_PASSWORD_FILE=/etc/matrspace/admin-password /tmp/e2e-longconn.test -test.v`。
5. 断开类：在虚拟机上 `helm upgrade` 缩短三个时长后跑 `-test.run 'Disconnect'`，再恢复默认值。
6. 浏览器手工清单：经服务器跳板做 `ssh -L 30443:<虚拟机地址>:30443`，导入 `/etc/matrspace/pki/ca.crt`，打开 `https://127.0.0.1:30443/console/`（`--dev-allowed-origins` 不需要：Origin 与 Host 相同）。依次：建企业空间、项目与环境；从 YAML 建 Deployment（镜像 `quay.io/cilium/cilium:v1.20.5`，命令 `["sleep","infinity"]`——离线包里唯一带 shell 的镜像）、Service、ConfigMap、Secret、StatefulSet；扩缩；Deployment → 容器组 → 终端，`ls /`、`stty size` 与窗口大小一致、改窗口后再看、`exit` 显示退出；日志跟随；改镜像后回滚；StatefulSet 回滚；删除全部；登出后已开的终端显示 4003。
7. 同样的 1–5 在 `rocky9-1`、`debian13-1` 上各做一次（决定记录 2026-12-10 跟进项第 8 条的装机矩阵）；Alma 9 仍按跟进项第 7 条。

**5. Playwright**：模拟网关的用例照现在的做法（不下载浏览器）；另加一组对真实 hub 的用例 `e2e/real/*.spec.ts`，设了 `MATR_E2E_HUB_URL` 才运行，用本机已装的 Chrome（`channel: 'chrome'`，验证 7 的做法），覆盖“登录 → Deployment → 终端 `echo hi` → 回滚”。

### W15（S）文档与决定记录

- 决定记录（新文件 `docs/validations/decisions-<日期>.md`，按“负责人授权代定”登记）：§2 第 1、3、4、5、6、8、9 条的取舍。
- RFC 加带日期的注（不改编号）：RFC 0001 §4.3（转发实现）、§5.1 第 3 点（白名单落在 `internal/proxyhdr`）、§6.6（长连接必须带 `cmax`）、§6.9（空闲的定义、流的正常结束、关闭码）；RFC 0002 §9.5（升级请求的内层 TLS 用 HTTP/1.1）、§9.6（v0.3.0 只计长连接）。A 线、B 线负责人照例复核。
- 用户文档：`website/docs/user-guide.html` 加“容器终端”“回滚”“全部资源”三节与最长寿命、空闲断开、关闭码的说明；`website/docs/install.html` 写明入口必须四层直通或支持 WebSocket（RFC 0002 §5.2 已要求四层直通）、不要设 `GODEBUG=http2xconnect=1`；chart README 加 `apiserver.longConnections`。
- 发行说明（v0.3.0）的“能力”与“已知限制”：kubectl 走网关的 exec 依赖 A 线的令牌；空闲判定对 SPDY 按字节；控制台仍轮询。

---

## 5. 线格式汇总

| 项 | 内容 |
|---|---|
| 升级请求（入站） | HTTP/1.1；`Connection` 含 `upgrade`；`Upgrade: websocket`（`GET`）或 `SPDY/3.1`（`POST`）；只对核心组 `pods/{exec,attach,portforward}`；无请求体 |
| WebSocket 子协议 | exec/attach：`v5.channel.k8s.io`、`v4.channel.k8s.io`（控制台按此顺序申请）；端口转发：`SPDY/3.1+portforward.k8s.io`（kubectl 的 WebSocket 隧道）或 `portforward.k8s.io`；网关与 agent 转发 `Sec-WebSocket-Protocol`（去掉携带令牌的 `base64url.bearer.authorization.k8s.io.` 项，§W2），由 kube-apiserver 选择 |
| v5 消息 | 二进制消息，首字节为通道：0 stdin、1 stdout、2 stderr、3 错误（`metav1.Status` JSON）、4 resize（`{"Width":列,"Height":行}`），v5 另有 `[255, 通道]` 关闭某条流（`k8s.io/streaming@v0.37.2/pkg/httpstream/wsstream/doc.go`；`k8s.io/apimachinery/pkg/util/remotecommand` 的 `StreamStdIn..StreamResize`） |
| 退出状态 | 通道 3：`status: Success`；或 `Failure` + `reason: NonZeroExitCode` + `details.causes[{type: ExitCode, message: "<码>"}]` |
| 断言 | `Matr-Assertion`；`rth` 体项为空串摘要（§3.2）；长连接必带 `cmax`（秒，`0 < cmax ≤ 86400`）；`Audit-ID == jti` |
| 网关到 agent | 升级：每条长连接一条新的隧道连接，HTTP/1.1（远端隧道下内层 TLS ALPN `http/1.1`）；普通：复用 |
| 出站请求头 | §W2 白名单 |
| 关闭码 | 4001 最长寿命、4002 空闲、4003 会话撤销 / 用户禁用 / 组变化、4004 集群断开、1001 网关退出 |
| 拒绝 | 400 不支持的升级或升级带体；403 cookie 升级的 Origin 不符、会话访问 proxy 子资源、mcp 通道升级、权限不足；401 断言无效（含 `cmax` 缺失或越界）；429 每集群长连接超限（`Retry-After: 5`）；503 集群未连接或隧道断开（`Retry-After: 5`） |

---

## 6. 依赖

| 类 | 项 | 说明 |
|---|---|---|
| Go 产品代码 | 无新模块 | 用到的 `k8s.io/apiserver/pkg/endpoints/request`、`k8s.io/apimachinery/pkg/util/net`、`k8s.io/client-go/rest`、`golang.org/x/net/http/httpguts` 都在现有 go.mod 里（`golang.org/x/net` 由间接变直接）。不用 `k8s.io/apimachinery/pkg/util/proxy`，所以不带入 `github.com/mxk/go-flowrate` |
| Go 测试 | `github.com/gorilla/websocket`（BSD-2-Clause）、`github.com/moby/spdystream`（Apache-2.0）及其余以 `go mod tidy` 为准 | 来自 `k8s.io/client-go/tools/remotecommand`、`tools/portforward`、`transport/spdy`；不编进产品二进制，所以不进离线包的 `go-dependencies.txt` |
| npm | `@xterm/xterm` 6.0.0、`@xterm/addon-fit` 0.11.0（MIT） | catalog 钉版本；许可声明随 `notices.py` 自动生成 |
| 原型移植 | `spike/05-impersonation:spikes/05-impersonation/pkg/common/common.go`（`NewUpstream` 的 `H1`）→ W5 `NewUpstreamTransports`；`…/pkg/gateway/gateway.go`（`clusterTransport(id, upgrade)`）→ §3.4 的接口与 B 线的远端实现；`…/pkg/agent/agent.go` 第 250–260 行（升级不读体）→ W5；`…/scripts/t-kubectl.sh` → W14 的 kubectl 工作流；`…/pkg/testapp` → `test/e2e/testapp`；`spike/07-plugin-contract:spikes/07-plugin-contract/host/src/lab/xterm.tsx` → W10 的起点 | 不移植 `UpgradeAwareHandler` 的用法（§2 第 1 条） |

---

## 7. 推迟到 v0.6 / 1.0

| 项 | 推迟到 | 说明 |
|---|---|---|
| `/ext` 上的流式路由（SSE、WebSocket）及扩展身份凭据的续期（RFC 0003 §8.1、§8.3；RFC 0001 §6.5、§6.9 第三行） | v0.6 | 扩展框架后端在阶段二 |
| 最长寿命做成平台设置对象（API 可调） | v0.6 | v0.3.0 用参数与 chart 取值 |
| 非交互流量的分类与分开限额（OAuthClient `spec.usage: Controller`；非交互 64、每消费方每集群 watch 50；RFC 0002 §9.6） | v0.6 | 依赖平台服务账号与 ClusterProfile |
| 普通请求计入每集群 128 的交互流上限 | v0.6（B 线压测后定） | |
| 控制台的 watch（WebSocket / SSE）替代轮询（总体设计 4.1“实时性”） | v0.6 | |
| kubectl Web 终端（总体设计 4.8 基础交互） | v0.6 | |
| proxy 子资源的升级（令牌客户端经 `pods/…/proxy` 的 WebSocket） | v0.6 | v0.3.0 返回 400 |
| 临时调试容器（`kubectl debug`）的控制台入口、端口转发的控制台入口 | v0.6 / 不计划 | kubectl 可用 |
| 回滚的模板差异视图（Monaco diff）、回滚前 server-side dry-run | v0.6 | |
| 通用浏览器的 (b) 路径（`/query`）、表单层（RJSF + 界面提示） | v0.6 | 总体设计 4.8 |
| 终端输入的审计录制 | 1.0 评估 | |
| 多副本下长连接的再均衡（概率性 GOAWAY 对隧道无效，RFC 0002 §9.3） | 1.0 | v0.3.0 网关单副本（决定 R-4） |
| 撤销列表驱动的断开（RFC 0001 §8.3） | 随 A 线跟进项第 2 条 | 登记表接口已备好 |

---

## 8. 风险

1. **浏览器拿不到握手失败的状态码**：终端只能看到 1006；靠打开前后的 Pod 查询与 SelfSubjectAccessReview 推断原因（W10）。
2. **帧扫描器的缺陷会伤到会话**：它只读不写；解析失败即退化为按字节计活动、不注入关闭帧；有模糊测试与边界用例。
3. **SPDY 的空闲判定按字节**：SPDY 连接上若有心跳，空闲永不触发，只剩最长寿命兜底；kubectl 1.37 的 exec 与端口转发默认走 WebSocket（验证 5 实测），只在回落时用 SPDY，影响小。
4. **入口必须透传 WebSocket**：离线安装是 NodePort 四层直通，没有问题；用户自带七层入口（不符合 RFC 0002 §5.2 的前提）时终端不可用，文档写明。
5. **ControllerRevision 的 `data` 格式是控制器的内部约定**：kubectl 依赖同一约定；e2e 覆盖 StatefulSet 与 DaemonSet 回滚，升级 Kubernetes 次版本时随版本元组回归。
6. **SelfSubjectAccessReview 只反映用户 RBAC、不含 impersonator 上限**：按钮可见但 403 的情形在受限档成员集群上会出现，界面显示服务端错误。
7. **4 小时的终端与 2 小时的会话空闲**：终端页每 10 秒轮询 Pod，会经代理路径续期会话 cookie；关掉轮询的页面上，会话可能先于终端到期（终端本身不依赖 cookie 续期，但其后的 API 调用会 401 并跳登录，卸载终端）。
8. **测试依赖进 go.mod**：`gorilla/websocket`、`spdystream` 出现在根 module 的 go.mod 里，不进产品二进制；R-8 的声明按二进制生成，不受影响。
9. **kubectl 经网关依赖 A 线令牌**：出口标准第 2 条的“kubectl 结果相同”要等 A 线；本文的 e2e 先以会话 cookie 驱动 client-go 执行器覆盖同一条服务端路径。
10. **成员集群依赖 B 线**：“切换集群后都可用”的长连接部分要等 B 线的远端隧道实现 `AgentTransport`（升级走 HTTP/1.1）与 agent 侧复用 W5 的 `Proxy`。

---

## 9. 出口标准第 2 条逐项对照

| 子项 | Deployment | StatefulSet | Service | ConfigMap / Secret | 交付 |
|---|---|---|---|---|---|
| 创建 | 已有（YAML） | W11 模板 | 已有 | ConfigMap 已有；Secret W11 模板 | |
| 扩缩 | 已有（`/scale`） | 已有 | — | — | |
| 回滚 | W11（ReplicaSet） | W11（ControllerRevision） | — | — | DaemonSet 同 W11 |
| 看日志 | W11 容器组 → Pod 日志（已有） | 同左 | — | — | 网关的日志跟随 60 分钟（W3、W4） |
| 进终端 | W11 容器组 → W10 终端 | 同左 | — | — | W1–W9 服务端 |
| 删除 | 已有 | 已有 | 已有 | 已有 | |
| 其余资源经通用资源浏览器管理 | | | | | W13 |
| 单集群可用 | | | | | W1–W14（本地隧道） |
| 切换集群后可用 | | | | | W12 界面；服务端依赖 B 线（§3.4 接口、W5 复用） |
| 经控制台与经 kubectl 权限相同 | | | | | 回滚与终端都以用户身份经 `/clusters/{name}` 执行、无平台侧额外裁决；WebSocket 与 SPDY 两种 kubectl 客户端都支持；kubectl 的令牌依赖 A 线 |
| RFC 0001 §15 的 v0.3 行 | | | | | “升级请求的 Origin 校验”（W7）；“撤销…已有的长连接被断开”（W3、W9）；“cookie 访问 proxy 子资源被拒绝”（W4，若硬约束工作项未交付） |
