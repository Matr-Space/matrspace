# 实现规格：多集群——成员集群注册与 agent 隧道（v0.3.0，阶段一出口）

| | |
|---|---|
| 范围 | 总体设计 11.4 阶段一出口标准第 6 条（纳管非本平台创建的集群，代理访问与 RBAC 编译可用），第 1 条中“建成后自动注册为成员集群”一段；第 2 条“切换集群后可用”在成员集群上的前提 |
| 依据 | RFC 0002 §4、§5、§6（最小子集）、§7.1、§8.1–§8.3、§9、§13、§15、§16；RFC 0001 §5.1、§6.6、§6.8、§9.1–§9.3、§10.3–§10.5；验证 2、3、5；决定 B-1、B-2、C-3、D-1、D-2、H-2、H-4、H-5、H-6、H-7、R-1–R-8 |
| 现状基线 | `v0.3.0-alpha.1`（提交 `17e93d2`）：单集群 hub、本地隧道 `internal/tunnel/local`、进程内 agent 端点、Hub 类型 Cluster、集群 ID `c-<12hex>`、自签根直接签入口证书 |
| 原型 | 分支 `spike/03-tunnel` 的 `spikes/03-tunnel/{rdtunnel,inner,pki}`（第二版，决定 B-1/B-2 采纳的做法）；`spike/02-ocm-vs-agent` 只作结论依据，无代码可移植 |
| 读法 | “必须”= v0.3.0 出口必需；“应当”= v0.3.0 内做、做不完要写决定记录；“推迟”= 列在 §8，带去向 |

---

## 1. 出口标准对应与最小子集

### 1.1 出口标准逐条

| 出口标准 | 本规格交付的部分 | 依赖其他规格的部分 |
|---|---|---|
| 第 6 条：纳管一个非本平台创建、版本在 7.1 纳管档内的集群 | 注册（RFC 0002 §4.2 纳管十步、人工批准）、平台 PKI 的 agent/网关/服务端中间 CA（§4.3）、机器端点（§5.1–§5.4）、隧道 (a)（§9）、成员侧 impersonation（§7.1、RFC 0001 §9.2 主路径）、`/clusters/{name}` 经远端隧道 | — |
| 第 6 条：RBAC 编译可用 | **载体**：生成内容（§6.4）、`system.impersonation`、`system.admin`、`system.guards`、`tenant.roles`、`tenant.cluster`、`tenant.ws.*` 的下发与成员侧应用语义（§6.5、§6.8）；内置渲染器覆盖两个内置全局角色与项目环境命名空间 | A 线“RBAC 编译、企业空间与项目成员、NamespaceClaim”规格实现 `tenant.Renderer` 的完整版（RFC 0001 §10），本规格只定接口（§5 MC-09） |
| 第 1 条：建出的集群自动注册为成员集群 | 集群控制器经连接 (1) 安装 agent、自动批准前核对 `kube-system` UID（§4.2“自建集群”；RFC 0004 §4.6 第 4 步） | C 线 provider 置 `HostCluster` 的 `CNIReady`；`matrctl` 建 `matr-capi-<名>` 时一并授予读 `<名>-kubeconfig` 的 RoleBinding（§5 MC-14） |
| 第 2 条：切换集群后可用 | 成员集群的 `/clusters/{name}` 读写 | exec/attach/终端（控制台与终端规格）；本规格只提供隧道上的 HTTP/1.1 独占连接钩子 |

**纳管档版本**：按 7.1 与决定 G-2，v0.3.0 发布时纳管档为上游在维的三个次版本；1.35 于 2027-02-28 结束支持、1.38 计划 2026-12-16 发布，所以 v0.3.0 的纳管测试矩阵取 **1.36、1.37（加 1.38，若发版时已 GA）**。1.35 上受限 impersonation 默认关，按决定 D-1 落在回退档 (b)（没有 `/clusters/{name}`），不能用来验收第 6 条；矩阵不含 1.35。

### 1.2 最小子集的取舍（v0.3.0 做什么）

依据 RFC 0002 §16 末段“B 线阶段一出口之前必须先过”的清单：§4.2 十步与入网幂等、信任锚钉扎、签发模板、续期、吊销断开已有连接；§5.4 冒充用例；§9.5 两层 TLS；拨号接口的错误分类、重复会话与副本故障；§10 差分测试；单集群模式（含 `/clusters/<hub>` 拒绝用例）；§6.5 应用语义与 §6.8 先收窄后新增。受限档“推迟时随它移到阶段二（§17 V-R6）”。

| 部分 | v0.3.0 | 理由 |
|---|---|---|
| 纳管注册（Initial、Manual/Automatic 批准）、续期（Renewal）、恢复令牌（Recovery，§4.6 路径二） | 必须 | §16 必过；路径二复用 Initial 的全部代码 |
| 受限续期（`RecoveryWindow`、`/agent/v1/recover`，§4.6 路径一） | 推迟 v0.6 | 不在必过清单；接受过期证书的特殊中间件路径风险高，路径二能覆盖恢复 |
| 平台 PKI：根 + 五个中间 CA 全部生成；签发 agent、网关隧道客户端、入口证书 | 必须 | 钉扎、两层 TLS、签发模板必过 |
| 中间 CA / 根 CA 换发（§4.7） | 推迟 v0.6 | §16 标“二” |
| 完整档（Full） | 必须 | 第 6 条 |
| 受限档（Restricted）与护栏 2、4、5、7 | 推迟 v0.6 | §16、§17 V-R6 明文允许 |
| 隧道 (a)、内层 TLS、会话登记、重复会话拒绝、写超时 | 必须 | 必过 |
| peering（多副本路由，§9.3） | 应当（代码移植并有单测；网关仍单副本时不启用） | 网关多副本取决于 A 线的密钥环共享（决定 R-4 记网关单副本）；“副本故障”用例在单副本下按“进程被杀后重连”测 |
| 重新均衡（§9.3） | 推迟到网关多副本落地时 | 单副本无意义 |
| 下发：`System`、`Tenant` 两类，生成内容，先收窄后新增，命名空间语义，本地清单，只认删除时间戳 | 必须 | 第 6 条“RBAC 编译”的载体；必过 |
| 下发：`Component`、`Extension` 两类（Helm 4 SDK、sigstore-go 本地验签、`matr-installer`） | 推迟（交第一个需要它的规格：GPU/基础监控的内置 Bundle；否则 v0.6） | 第 6 条不需要；引入两个重依赖 |
| 分批发布（§6.7） | 推迟 v0.6 | 总体设计 11.3 排在阶段二 |
| 漂移修正 | 必须（周期性全量重放，10 分钟）；按标签 watch 的即时修正推迟 v0.6 | §16“断连期间重启”要求漂移修正仍按本地内容生效 |
| 心跳 Lease、`ClusterReport`、Cluster 状态汇总 | 必须 | 运维可见性；`AgentConnected` |
| About API（§4.1 末、§4.2 第 10 步） | 应当 | 十步之一，成本小 |
| hub 纪元：创建 `HubEpoch/current`，BundleDeployment 带 `spec.epoch`，agent 纪元变化即暂停 | 必须（只做到这一步） | §6.9 的安全网；恢复围栏、`Recovery`、接管在阶段二 |
| ClusterProfile 投影、`matrctl credential` | 推迟 v0.6 | §16 标“二” |
| 查询下推 `/query`、`matr-agent-cache` | 不在本规格（查询规格） | 端点保留 501 |
| 支持包、`CollectionTask`、上传 | 推迟 v0.6 | §16 标“二” |
| 纳管集群删除时的 `Cleanup`（agent 清理平台内容） | 推迟 v0.6；v0.3.0 按 `Orphan` 执行并在状态里写明 | §16“两种删除”标“二” |
| `system.agent`（纳管集群的 agent 平台升级） | 推迟 v0.6；自建集群由集群控制器经连接 (1) 重推清单 | 纳管集群手工 `helm upgrade` / 重跑 `matrctl cluster join` |
| hub 自己的 BundleDeployment 由 `matr-controller-manager` 内的应用器应用（§13.1“下发机制只有一套”） | 应当（MC-16） | 不在第 6 条关键路径；与 A 线跟进项 3 合做 |

**要写决定记录的推迟**：RFC 0002 §16 表里标“阶段一”、但不在“出口之前必须先过”清单里、本规格又推迟的行——受限续期（路径一）、受限档、安装身份与本地验签、release 身份核对、扩展命名空间、字节预算用满后的“只下发收窄”。按 RFC 0002 §17 导言“要改先写决定”（决定 H-11），v0.3.0 发版前在决定记录里逐条写明推迟与去向（§8），与 alpha.1 的 R-2 偏离项同一体例。§16 其余阶段一的行（到期告警、配额与限流、多片、档位核对、时钟偏差、单实例、代数倒退、只认删除时间戳、断连期间重启、身份划分的静态检查）本规格都覆盖。

---

## 2. RFC/决定与现有代码的出入

| # | 出入 | 位置 | 本规格的处理 |
|---|---|---|---|
| C1 | `go 1.26.0`，本机工具链 go1.26.1；决定 C-3 定为 Go 1.27.x，remotedialer v0.6.2 的 `go.mod` 要求 `go 1.27.3`（模块缓存实测） | `go.mod`、`api/go.mod`、`go.work` | MC-00 先升，否则隧道代码进不来 |
| C2 | 集群 ID 为 `c-` 加 12 位十六进制 | `internal/controllers/cluster/cluster_controller.go` `NewClusterID` | RFC 0002 §4.1 要求小写 UUIDv4。新 ID 一律 UUIDv4；alpha.1 已分配的 `host` 的 ID 不可变，保留（R-1：不承诺升级，长度 ≤63 仍合法） |
| C3 | `clusterID` 的不可变规则写在字段上：`oldSelf == '' \|\| self == oldSelf` | `api/cluster/v1alpha1/cluster_types.go` | RFC 0002 §4.1、附录 A 第 19 条：可选字段上的转换规则不作用于设置/删除该字段的更新，可先删再写新值。改为 `spec` 层规则 `!has(oldSelf.clusterID) \|\| (has(self.clusterID) && self.clusterID == oldSelf.clusterID)` |
| C4 | 集群命名空间只有标签 `cluster.matrspace.com/name` | `cluster_controller.go` `ensureNamespace` | RFC 0002 §4.1、§5.4 B.5 的 Lease 策略经 `namespaceObject` 读 `cluster.matrspace.com/id`。补上；已有命名空间补标签 |
| C5 | alpha.1 根 CA `MaxPathLenZero: true`，不能签中间 CA；入口证书由根直接签发，放在 `matr-platform/matr-apiserver-tls` | `internal/pki/pki.go`、`hack/release/bundle/install.sh:461` | RFC 0002 §4.3：根只签中间 CA，入口证书由服务端中间 CA 签发，放 `matr-pki-server/matr-ingress-tls`。`matrctl pki init` 用同一把根私钥重签根证书（`MaxPathLen: 1`，SPKI 指纹不变），用户须重新导入 `ca.crt`（浏览器里旧证书的路径长度为 0，新链验证不过）——写进发行说明 |
| C6 | agent 靠 `--hub-ca-file`/chart `hub.caBundle` 信任 hub | `internal/agent/manager.go`、`charts/matr-agent` | RFC 0002 §4.2 第 5 步：钉住入口信任锚 SPKI 指纹、经 `/agent/v1/bootstrap` 取信任包。删除 `--hub-ca-file` 与 `hub.caBundle`、`hub-ca-configmap.yaml` |
| C7 | agent chart 只有 `matr-agent` 一个 ServiceAccount；Deployment 无 `strategy`，`replicas` 可调 | `charts/matr-agent/templates/*` | RFC 0002 §7.1 的身份表；§6.8 `Recreate` 加成员集群内选主。按 MC-13 重写 |
| C8 | 网关监听 `RequestClientCert` 但没有 `ClientCAs` | `internal/gateway/server.go` | RFC 0002 §5.2：`ClientCAs` 设为 agent、主机两个中间 CA，供浏览器按 CA 名单过滤（V-R3 未测，见风险） |
| C9 | 集群代理在拨号结果上跑明文 HTTP/1.1 | `internal/gateway/clusterproxy/clusterproxy.go` | 只对本地隧道成立（RFC 0002 §13.1、决定 H-7）。远端集群走内层 TLS 1.3 + HTTP/2（§9.5），MC-08 |
| C10 | `tokens.Source` 只支持绑定 Pod，alpha.1 不绑定 | `internal/tokens/tokens.go` | RFC 0002 §5.3 M1：令牌绑定到同命名空间的 Secret `matr-agent-identity`（TokenRequest 允许 `boundObjectRef.kind: Secret`，且同命名空间，R-5 的限制不适用）。MC-06 扩展 |
| C11 | RFC 0002 §5.1 职责表说“按身份生成 hub 上的 ServiceAccount 与 RBAC”归注册控制器；§4.2 第 1 步说集群控制器在建 Cluster 时就建这些对象 | RFC 自身 | 取 §4.2 第 1 步：集群控制器建命名空间脚手架（SA、RoleBinding、Lease、`ClusterReport`、配额）；身份 Secret 的内容只由注册控制器写（§4.2 第 9 步）。两者同在 `matr-controller-manager`、同一个 ServiceAccount，“只由注册控制器写”靠代码归属，不靠准入 |
| C12 | 附录 B.5 网关取令牌的 Role 名 `matr:gateway:token`；RFC 0001 §9.1 与 chart 用 `matr:gateway-token:<x>` | RFC 0002 附录 B.5（“示例只为说明形状”） | 取 ClusterRole `matr:gateway-token:agent`（规则随 chart），每个集群命名空间一个同名 RoleBinding |
| C13 | §8.2 `TunnelReachable`“依据网关的会话登记表”，但网关对 Cluster 的 status 没有写权限（RFC 0001 §9.1 权限表），登记表只在网关内存 | RFC 缺口 | agent 在 `ClusterReport.status.tunnel` 上报“最后一次收到网关经隧道的 `/healthz` 探测”的时刻，集群控制器据此写 `TunnelReachable`（只作展示，符合 §5.6）；网关请求路径照常用内存登记表。不给网关新增写权限 |
| C14 | §4.2 第 6 步“网关按令牌的公开标识找到集群”，但网关在 `matr-registration` 只有 create、读不到令牌 Secret | RFC 缺口 | 令牌公开段里带集群名：`mjt1.<集群名>.<令牌标识>.<密文>`；注册控制器核对令牌 Secret 记的集群与 Enrollment 所在命名空间一致，篡改集群段只会得到 `Denied` |
| C15 | 签发 join token 与批准 Enrollment 要求重新认证（RFC 0001 §6.10），alpha.1 没有实现重新认证 | A 线跟进项 | 准入策略与处理器按 RFC 写；A 线未交付时，chart 值 `admission.requireReauth=false` 降级并写决定记录（偏离项） |
| C16 | Cluster 的画像在 `status.kubernetesVersion/nodeCount/readyNodeCount`；RFC §8.2 是 `status.profile` | `cluster_types.go` | 保留现有三个字段作为画像投影（控制台已用），新增 `status.phase`、`status.agent`，不新增 `status.profile`（v1alpha1，可在 v0.6 统一） |
| C17 | 项目控制器在 hub 上删除不再需要的环境命名空间 | `internal/controllers/tenant/project_controller.go` | 成员集群按 RFC 0002 §6.5：内容里删掉的命名空间只停用、不删除（显式删除注解除外）。hub 路径维持 alpha.1 行为，直到 MC-16 与 A 线一起改 |
| C18 | 成员集群命名空间的归属标签 `matrspace.com/owner` 取 `NamespaceClaim` 的 UID（RFC 0001 §10.5），alpha.1 没有 `NamespaceClaim` | A 线跟进项 3 | 渲染器接口里由 A 线给出声明 UID；A 线未交付时内置渲染器取 Project 的 UID 加环境名的哈希（`p-<UID>-<env>`）作临时值并写决定记录。agent 只比较值，不解析来源 |
| C19 | 成员集群的“可模拟谁”组清单在 alpha.1 是 chart 里的静态 ClusterRole | `charts/matrspace/templates/impersonation.yaml` | 成员集群一律经 `system.impersonation` 下发（RFC 0002 §6.3、RFC 0001 §10.3）；hub 维持 chart 静态清单 |
| C20 | remotedialer 在环境变量 `CATTLE_TUNNEL_DATA_DEBUG=true` 时打印隧道数据 | `remotedialer@v0.6.2/session.go init()` | 网关与 agent 启动时强制 `remotedialer.PrintTunnelData = false`（内层是密文，仍不留痕） |
| C21 | 成员侧 impersonator 令牌同样不能绑定到代取它的 Pod（决定 R-5 的上游限制对 `matr-agent` 代取同样成立） | RFC 0001 §9.1 | 与 hub 一侧同一个 A 线跟进项；v0.3.0 用 600 秒、不绑定 |
| C22 | RFC 0002 §4.3 签发模板里网关隧道客户端证书只有“客户端认证”，但 §9.3（决定 B-2）要求 peer 之间“用 `matr:gateway` 证书做双向 TLS”，被连的一方要拿它当服务端证书 | RFC 自身 | 隧道客户端证书与网关中间 CA 都带 ClientAuth+ServerAuth（原型 `spikes/03-tunnel/pki` 同此）；agent 一侧内层 TLS 只把它当客户端证书核对，不受影响。写决定记录补 §4.3 |
| C24 | RFC 0002 §6.5 要求 `matr-applier-tenant` 在命名空间带 `matrspace.com/deletion: Requested` 时删除它，但附录 B.9 的租户上限对 Namespace 只有 create/patch，没有 delete | RFC 自身 | v0.3.0 没有“删除项目并删除命名空间”的入口（A 线/控制台），应用器遇到该注解报 `Failed/NamespaceDeletionUnsupported`。交付该入口时二选一写决定：上限加 `namespaces` delete 并由护栏 1 限定“带归属标签且带删除注解”；或改由 `matr-applier-system` 执行（受限档下不可用） |
| C23 | RFC 0002 附录 B.9 的租户上限（初值）比 hub 的“非敏感只读”（`charts/matrspace/templates/_helpers.tpl` 的 `matrspace.nonSensitiveRead`）窄：缺 `replicationcontrollers`、`ingressclasses`、`endpointslices`、`csidrivers`、`csinodes`、`volumeattachments`、`events.k8s.io/events`、`customresourcedefinitions`、`metrics.k8s.io` 的读 | B.9 末句“初值，随内置角色模板的实际需要增减” | 上限的内置部分追加一条只读规则覆盖这份清单（只有 get/list/watch，不含 Secret），否则 `matr-applier-tenant` 建不出平台只读角色（RBAC 防提权）；渲染器另按“规则 ⊆ 上限”分类（MC-09） |

---

## 3. 前置条件与依赖

### 3.1 MC-00 工具链与依赖

- `go.mod`、`api/go.mod`、`go.work`：`go 1.27.3`；开发、CI、镜像构建、`hack/release` 的工具链 `go1.27.4`，保留 `GOTOOLCHAIN=local`（决定 C-3）。改 `.github/workflows/ci.yaml`、`hack/images/Dockerfile` 的构建阶段、`hack/release/versions.env`、`Makefile` 的工具版本、`README.md` 依赖表、`hack/README.md`。
- 新依赖（全部纯 Go，许可已核对或待 `hack/release/notices.py` 自动收录，决定 R-8）：

| 模块 | 版本 | 许可 | 用途 |
|---|---|---|---|
| `github.com/rancher/remotedialer` | v0.6.2 | Apache-2.0 | 隧道会话层（决定 B-1） |
| `github.com/gorilla/websocket` | v1.5.4-0.20250319132907-e064f32e3674（remotedialer 钉的版本，原型同） | BSD-2-Clause | 两端自建 WebSocket |
| `github.com/sirupsen/logrus` | v1.10.2（间接） | MIT | remotedialer 的日志；启动时 `logrus.SetOutput(io.Discard)`，包装层自己用 logr 记 |
| `github.com/pkg/errors` | v0.9.1（间接） | BSD-2-Clause | remotedialer |
| `github.com/google/uuid` | 已是间接依赖，转直接 | BSD-3-Clause | 集群 ID、请求 ID |
| `golang.org/x/time/rate` | 已是间接依赖，转直接 | BSD-3-Clause | 机器端点限流 |
| `k8s.io/client-go/tools/leaderelection` | 已有 | — | agent 单实例 |

- 不引入：Helm 4 SDK、sigstore-go、cert-manager、JOSE 库（断言仍用 `internal/assertion/jws`，决定 R-4）、konnectivity-client（决定 B-1）。
- 测试时间压缩：新包 `internal/timescale`，构建标签 `matrtesttime`（只在 e2e 镜像里），生产构建里没有这些代码（RFC 0002 §4.4 末）。`hack/verify-binaries` 增一项：发行二进制里不得出现符号 `timescale.testScale`。

### 3.2 跨规格依赖（本规格不实现、但用到）

| 依赖 | 提供方 | 没有时的降级 |
|---|---|---|
| 重新认证（RFC 0001 §6.10）的标记 `matrspace.com/reauth` | A 线 | `admission.requireReauth=false`，写决定记录 |
| RBAC 编译（`tenant.Renderer` 完整实现）、`NamespaceClaim` | A 线 | 内置渲染器：两个内置全局角色 + 项目环境命名空间；归属值按 C18 |
| 网关多副本（密钥环共享与选主） | A 线 | peering 不启用，`replicas: 1` |
| `HostCluster` 的 `CNIReady` 条件；`matrctl` 建 `matr-capi-<名>` 时授予集群控制器读 `<名>-kubeconfig` | C 线 | 第 1 条“自动注册”无法验收；纳管不受影响 |
| 成员集群取得 agent 镜像（纳管集群的仓库，总体设计 4.10） | F 线（`matrctl mirror`） | 离线包附 `images/matr-agent.tar`，成员集群管理员 `ctr -n k8s.io images import` |

---

## 4. 总体结构

```
 成员集群（纳管/自建）                                        hub
 ┌────────────────────────────────────┐    TCP 443/30443   ┌─────────────────────────────────────────────┐
 │ matr-system/matr-agent (1 Pod,     │  四层直通（NodePort/│ matr-apiserver（网关）                        │
 │   Recreate + Lease 选主)           │  VIP/LB 直通）      │  监听: RequestClientCert + ClientCAs         │
 │  enroll ──── POST /agent/v1/enroll ├───────────────────►│  internal/gateway/machine  (机器端点)         │
 │  hubclient ─ /agent/v1/hub/...  ───┤  外层 TLS(钉锚)    │    └─ M1: TokenRequest(matr-cluster-x/matr-agent,│
 │  report ──── Lease/ClusterReport   │  + agent 证书 mTLS │         bound Secret matr-agent-identity)    │
 │  pull+apply◄ BundleDeployment/bdc-*│                    │         → hub kube-apiserver（白名单）       │
 │  connector ═ /agent/v1/tunnel (WS) ╞═══════════════════╡  internal/tunnel/remote.Server  (会话表/登记) │
 │   └ remotedialer 会话 ─ 只放行      │  remotedialer 会话  │  internal/tunnel/inner.Pool  (内层 TLS1.3,h2) │
 │     agent.invalid:443 → 内层 TLS 服务│◄══ 内层 TLS ══════ │  internal/gateway/clusterproxy (/clusters/x) │
 │     (agent 证书，只认 matr:gateway)  │   端到端加密       │ matr-controller-manager                      │
 │   endpoint: /k8s /query /healthz   │                    │  cluster  controller (脚手架/状态/自建注册)    │
 │   impersonation → kube-apiserver   │                    │  registration controller (令牌/Enrollment/签发)│
 │    (matr-impersonator-console, u2) │                    │  delivery content controller (system/tenant)  │
 └────────────────────────────────────┘                    └─────────────────────────────────────────────┘
```

hub 上新增/使用的命名空间（`charts/matrspace/templates/namespaces.yaml` 增加，RFC 0002 §15）：`matr-pki`、`matr-pki-server`、`matr-pki-ext`、`matr-registration`、`matr-gateway-certs`；每个集群一个 `matr-cluster-<名>`（集群控制器建）。

---

## 5. 工作项

### MC-01 API 类型（`api/cluster/v1alpha1`、`api/delivery/v1alpha1`、`api/ops/v1alpha1`）

改完 `make generate`（deepcopy、`config/crd/bases`），CRD 仍由 install.sh 以 server-side apply 安装（alpha.1 偏离项 8 不在本规格）。

**`Cluster`**（`cluster_types.go`，RFC 0002 §8.1）

```go
// spec 层规则（替换字段上的 clusterID 规则，C3）：
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.clusterID) || (has(self.clusterID) && self.clusterID == oldSelf.clusterID)",message="clusterID is immutable once set"
// +kubebuilder:validation:XValidation:rule="self.type == 'SelfBuilt' || !has(self.capiClusterRef)",message="capiClusterRef is only for SelfBuilt"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.capiClusterRef) || self.capiClusterRef == oldSelf.capiClusterRef",message="capiClusterRef is immutable"
// +kubebuilder:validation:XValidation:rule="self.type != 'SelfBuilt' || ((!has(self.registration) || self.registration.approval == 'Automatic') && (!has(self.agent) || self.agent.privilegeProfile == 'Full'))",message="SelfBuilt clusters are Automatic and Full"
// （保留现有的 HubLegacyScoped 规则）
type ClusterSpec struct {
    Type          ClusterType        `json:"type"`                     // 已有，不可变
    ClusterID     string             `json:"clusterID,omitempty"`      // 小写 UUIDv4；MaxLength 63；Pattern 不加（兼容 alpha.1 的 c-…）
    DisplayName, Description string                                    // 已有
    Impersonation *ImpersonationSpec `json:"impersonation,omitempty"`  // 已有
    CAPIClusterRef *CAPIClusterReference `json:"capiClusterRef,omitempty"` // {namespace,name,uid}
    Registry      *RegistrySpec      `json:"registry,omitempty"`       // {endpoint string; caBundle []byte; pullSecretRef *corev1.SecretReference}（v0.3.0 只存不用）
    Registration  *RegistrationSpec  `json:"registration,omitempty"`   // {approval: Manual|Automatic，default Manual}
    Agent         *AgentSpec         `json:"agent,omitempty"`
    Tenancy       *TenancySpec       `json:"tenancy,omitempty"`        // {allowNewEnvironments *bool}，CRD 不设默认（决定 H-2）
    DeletionPolicy ClusterDeletionPolicy `json:"deletionPolicy,omitempty"` // Cleanup|Orphan，default Cleanup（v0.3.0 一律按 Orphan 执行，C17/§8）
}
type AgentSpec struct {
    PrivilegeProfile      PrivilegeProfile `json:"privilegeProfile,omitempty"`      // Full|Restricted，default Full
    UpgradePolicy         UpgradePolicy    `json:"upgradePolicy,omitempty"`         // Platform|Manual，default Platform（v0.3.0 只存不用）
    CertificateValidity   *metav1.Duration `json:"certificateValidity,omitempty"`   // ≤ 平台值，7d–90d
    CertificatesNotBefore *metav1.Time     `json:"certificatesNotBefore,omitempty"` // 吊销（§4.5）
    ArtifactVerification  string           `json:"artifactVerification,omitempty"`  // Signature|DigestOnly，default Signature（v0.3.0 只存不用）
}
type ClusterStatus struct {
    // 已有：ObservedGeneration、Conditions、KubernetesVersion、NodeCount、ReadyNodeCount、LastProbeTime
    Phase string              `json:"phase,omitempty"` // Deleting>Quarantined>CertificateExpired>Enrolling>Disconnected>Connected>Pending（§8.2）
    Agent *ClusterAgentStatus `json:"agent,omitempty"`
}
type ClusterAgentStatus struct {
    Version, ReportedPrivilegeProfile string
    Contract int32
    CertificateSerial string
    CertificateNotAfter, LastHeartbeatTime *metav1.Time
    JWKSVersion, TrustBundleVersion int64
}
```

条件常量（`cluster_types.go`）：`Registered`、`AgentConnected`、`TunnelReachable`、`CertificateExpiring`、`CertificateExpired`、`DeliveryHeld`、`PrivilegeProfileMismatch`、`ContractUnsupported`、`AboutAPIConflict`、`ClusterIDConflict`（已有 `Ready`、`ImpersonationReady`）。`ImpersonationReady` 的原因：`Constrained`、`ConstrainedUnavailable`、`Misconfigured`（成员集群无 `FallbackConfirmed`，决定 D-1）。打印列加 `Phase`、`ID`（`.spec.clusterID`）。

常量：`LabelClusterID = "cluster.matrspace.com/id"`、`LabelClusterName = "cluster.matrspace.com/name"`（移到 api 包，控制器与网关共用）、`ClusterFinalizer = "cluster.matrspace.com/cleanup"`、`NamespacePrefix = "matr-cluster-"`、`ReportName = "report"`、`HeartbeatLeaseName = "agent"`、`AgentIdentitySecret = "matr-agent-identity"`、`AgentServiceAccount = "matr-agent"`。

**`Enrollment`**（`enrollment_types.go`，RFC 0002 §4.2、附录 B.2）

```go
// +kubebuilder:validation:XValidation:rule="self.type == oldSelf.type && self.subject == oldSelf.subject && self.requestID == oldSelf.requestID && self.publicKey == oldSelf.publicKey && self.csr == oldSelf.csr && (has(self.tokenID) == has(oldSelf.tokenID)) && (!has(self.tokenID) || self.tokenID == oldSelf.tokenID)",message="enrollment spec is immutable except decision"
// +kubebuilder:validation:XValidation:rule="oldSelf.decision == 'Pending' || self.decision == oldSelf.decision",message="decision is final"
type EnrollmentSpec struct {
    Type            EnrollmentType     `json:"type"`            // Initial|Renewal|Recovery|RecoveryWindow|Adoption（后两种 v0.6）
    Subject         EnrollmentSubject  `json:"subject"`         // {kind: Agent|Host; clusterID; hostID}
    RequestID       string             `json:"requestID"`       // UUID
    TokenID         string             `json:"tokenID,omitempty"`
    TokenSecretHash string             `json:"tokenSecretHash,omitempty"` // "sha256:<hex>"
    PublicKey       string             `json:"publicKey"`       // PEM PKIX
    CSR             string             `json:"csr"`             // PEM PKCS#10，≤4 KiB
    Proof           string             `json:"proof,omitempty"` // Renewal：base64 ASN.1 ECDSA
    Reported        *EnrollmentFacts   `json:"reported,omitempty"`
    Decision        EnrollmentDecision `json:"decision,omitempty"` // Pending|Approved|Denied，default Pending
    ExpiresAt       *metav1.Time       `json:"expiresAt,omitempty"` // RecoveryWindow（v0.6）
}
type EnrollmentFacts struct {
    KubeSystemUID, KubernetesVersion, AgentVersion, PrivilegeProfile, SourceAddress string
    Nodes, AgentContract int32
}
type EnrollmentStatus struct {
    ObservedGeneration int64; Conditions []metav1.Condition
    Phase   string // Pending|AwaitingApproval|Approved|Issued|Denied
    Reason, Message string // Denied 原因：TokenInvalid|TokenMismatch|TokenAlreadyUsed|TokenClusterMismatch|CSRInvalid|ProofInvalid|CertificateRevoked|KubeSystemUIDMismatch|RestrictedProfileNotAvailable|Rejected
    Certificate   string       `json:"certificate,omitempty"`   // PEM：叶子 + agent 中间 CA
    SerialNumber  string       `json:"serialNumber,omitempty"`  // 十六进制
    NotAfter      *metav1.Time `json:"notAfter,omitempty"`
    FirstSeenTime *metav1.Time `json:"firstSeenTime,omitempty"` // 网关第一次在 mTLS 里见到该证书（§4.4 第 6 步）
    CompletionTime *metav1.Time
}
```

打印列：`Type`、`Phase`、`Decision`、`Age`。

**`ClusterReport`**（`clusterreport_types.go`，§6.10）。`spec` v0.3.0 保持空（放行镜像、孤儿决定在 v0.6）。`status`：

```go
type ClusterReportStatus struct {
    ObservedGeneration int64; Conditions []metav1.Condition
    Profile      *ReportProfile      // {kubernetesVersion; nodes; readyNodes int32; capacity corev1.ResourceList}
    Agent        *ReportAgent        // {version; contract int32; instance; leader bool; startTime; privilegeProfile; certificateSerial; certificateNotAfter; jwksVersion, trustBundleVersion int64; kubeSystemUID}
    Capabilities *ReportCapabilities // {constrainedImpersonation: {result: Available|Unavailable|Misconfigured; message; probeTime}}
    Clock        *ReportClock        // {offsetMilliseconds, rttMilliseconds int64; measureTime}
    Tunnel       *ReportTunnel       // {connected bool; connectedSince; lastInboundProbeTime}（C13）
    Delivery     *ReportDelivery     // {paused bool; reason; epoch{sequence,id}; held[], orphans[] ([]{uid,name,reason} ≤50)}
    AboutAPIConflict bool
}
```

**`BundleDeployment`**（v0.3.0 子集，§6.3；其余字段 v0.6 追加，v1alpha1 允许）

```go
type BundleDeploymentSpec struct {
    Class         BundleClass        `json:"class"`  // System|Tenant|Component|Extension（后两种 v0.3.0 agent 报 Unsupported）
    Epoch         EpochRef           `json:"epoch"`  // {sequence int64; id string}
    Source        BundleSource       `json:"source"` // generated: {digest "sha256:…"; encoding "gzip+json"; parts []{configMapName; digest; size int64}}
    Priority      int32              `json:"priority,omitempty"`
    Compatibility *Compatibility     `json:"compatibility,omitempty"` // {agentContract int32}
}
type BundleDeploymentStatus struct {
    ObservedGeneration, AppliedGeneration int64
    AppliedEpoch  *EpochRef; AppliedDigest string
    Phase         string // Pending|Applying|Applied|Failed|Held|Deleting
    Conditions    []metav1.Condition // Applied|Ready|Held|Conflict|Drifted
    Summary       *ApplySummary      // {objects, ready, failed int32}
    Failures      []ApplyFailure     // ≤10，{object; message ≤512B}
    Namespaces    *NamespaceProgress // {deleting, deleted []string ≤200}
    LastAppliedTime *metav1.Time
}
```

常量：`AgentCleanupFinalizer = "delivery.matrspace.com/agent-cleanup"`、`LabelOwner = "delivery.matrspace.com/owner"`、`LabelBundleDeployment = "delivery.matrspace.com/bundledeployment"`、`ContentKey = "content.json.gz"`。名字规则：`system.<用途>`、`tenant.roles`、`tenant.cluster`、`tenant.ws.<企业空间名>.<桶号>`（RFC 0002 §6.3；B.4 用的就是企业空间名，标签值用 UID）。

**`HubEpoch`**（`api/ops/v1alpha1/hubepoch_types.go`，§12.1）：`spec.sequence int64`、`spec.id string`（12 位十六进制）；单例名 `current`。

单元测试：`api/*/scheme_test.go` 补；envtest（MC-04）里测 CEL 规则（C3 的“先删后写”被拒）。

---

### MC-02 平台 PKI（`internal/pki`、`cmd/matrctl`）

**包 `internal/pki`**（重写，保留 `IssueIngress` 的文件布局兼容）：

```go
type Kind string // "server" | "agent" | "host" | "gateway" | "ext"
type CA struct{ Cert *x509.Certificate; Key crypto.Signer; Chain []*x509.Certificate }
func LoadOrCreateRoot(dir string, now time.Time) (*CA, error)      // ca.crt/ca.key；已存在且 MaxPathLen 为 0 时用同一私钥重签（C5）
func IssueIntermediate(root *CA, k Kind, now time.Time) (*CA, error)
func SignLeaf(ca *CA, pub crypto.PublicKey, t LeafTemplate, now time.Time) (*x509.Certificate, error)
func AgentTemplate(clusterID string, validity time.Duration) LeafTemplate
func GatewayTunnelTemplate() LeafTemplate                           // 30d
func HostTemplate(hostID string, validity time.Duration) LeafTemplate // 供 C 线
func IngressTemplate(dns []string, ips []net.IP) LeafTemplate        // 1y
func SPKIFingerprint(c *x509.Certificate) string                     // "sha256:" + hex(sha256(RawSubjectPublicKeyInfo))
func IdentityFromCert(c *x509.Certificate) (kind, id string, err error) // 解析唯一的 URI SAN matr:<kind>:<id>
func VerifyMachineChain(certs []*x509.Certificate, intermediates []*x509.Certificate, roots *x509.CertPool, at time.Time, kind string) (id string, leaf *x509.Certificate, err error)
type TrustBundle struct {
    Version              int64    `json:"version"`              // max(上一版+1, 发布时毫秒时间戳)（§4.3）
    IngressAnchors       []string `json:"ingressAnchors"`       // PEM
    PlatformRoots        []string `json:"platformRoots"`
    ServerIntermediates  []string `json:"serverIntermediates"`  // 仅入口锚为平台根时
    GatewayIntermediates []string `json:"gatewayIntermediates"`
}
```

签发模板（RFC 0002 §4.3）：

| 证书 | 签发者 | 有效期 | URI SAN | EKU | 其他 |
|---|---|---|---|---|---|
| 根 | 自签 | 10 年 | — | — | `IsCA`、`MaxPathLen: 1`、KeyUsage CertSign/CRLSign、SubjectKeyId |
| 中间 CA ×5 | 根 | 3 年 | — | server: ServerAuth；agent: ClientAuth+ServerAuth；host: ClientAuth；gateway: ClientAuth+ServerAuth（见 C22）；ext: ServerAuth+ClientAuth（中间 CA 上的 EKU 限制下级，Go 的 `x509.Verify` 会嵌套检查） | `MaxPathLenZero: true`；CN `MatrSpace <kind> intermediate CA` |
| agent | agent 中间 | 平台值 30d（`--agent-certificate-validity`，7d–90d），可被 `spec.agent.certificateValidity` 缩短 | `matr:agent:<集群 ID>` | ClientAuth+ServerAuth | CN 同 SAN（只为日志可读）；无 DNS/IP SAN |
| 网关隧道客户端 | gateway 中间 | 30d，剩一半换 | `matr:gateway` | ClientAuth | peer 双向 TLS 也用它（决定 B-2），所以另加 ServerAuth |
| 入口 | server 中间 | 1 年 | — | ServerAuth | DNS/IP 取入口地址与认证源主机名（RFC 0001 §6.10） |

共同项：ECDSA P-256；`NotBefore = now − 5m`（吊销后重签时取 `max(now−5m, spec.agent.certificatesNotBefore)`，否则刚签的证书被 §4.5 第 3 条拒绝）；128 位随机序列号。URI `matr:agent:<UUID>` 是不透明 URI，Go `x509` 解析时 `Host` 为空，合法（已核对 `crypto/x509` 的 `parseSANExtension` 只校验非空 Host）。

**hub 上的落点**

| 对象 | 内容 | 写入者 | 读者 |
|---|---|---|---|
| `matr-pki/matr-ca-agent`、`matr-pki/matr-ca-host`、`matr-pki/matr-ca-gateway`（Secret，type `kubernetes.io/tls`，另带 `ca.crt`=根） | 中间 CA 证书与私钥 | `matrctl pki init` | 注册控制器（Role `matr:controller-manager:pki`，`resourceNames` 逐个列名） |
| `matr-pki-server/matr-ca-server` | 服务端中间 CA | `matrctl pki init` | 只有 `matrctl`（v0.3.0 无 cert-manager） |
| `matr-pki-ext/matr-ca-ext` | 扩展服务中间 CA（阶段二用） | `matrctl pki init` | 无 |
| `matr-pki-server/matr-ingress-tls`（`kubernetes.io/tls`，`tls.crt` = 叶子 + server 中间） | 入口证书 | `matrctl pki init` / `pki ingress-cert` | 网关（get，`resourceNames: [matr-ingress-tls]`，RFC 0001 §9.1） |
| `matr-platform/matr-pki-public`（ConfigMap，公开） | `trust-bundle.json`、`agent-intermediates.pem`、`host-intermediates.pem`、`root.pem` | 注册控制器（从 `matr-pki` 派生，内容变才升版本） | 网关（Role：configmaps get/list/watch，`resourceNames: [matr-pki-public]`，list/watch 带字段选择器） |
| `matr-gateway-certs/matr-gateway-tunnel-tls` | 网关隧道客户端证书 | 注册控制器 | 网关（get/list/watch，RFC 0001 §9.1） |

**`matrctl` 命令**（`cmd/matrctl/pki.go`，替换 `pki rotate`/`import` 占位中的 `import`，新增 `init`、`fingerprint`）

```
matrctl pki init   [--kubeconfig FILE] [--dir /etc/matrspace/pki] [--ingress-dns N]... [--ingress-ip IP]... [--archive-dir DIR]
matrctl pki import --root-cert FILE --root-key FILE [--kubeconfig FILE] [...同上]   # 用 Helm 装在已有集群上的 hub（§4.3 末）
matrctl pki ingress-cert ...   # 改为用 matr-ca-server 签发，写 matr-pki-server/matr-ingress-tls；保留 --out 文件输出
matrctl pki fingerprint [--dir DIR | --kubeconfig FILE]  # 打印入口信任锚的 SPKI 指纹
```

`init` 幂等：已有的中间 CA 不重签；最后把根与五个中间 CA 写进 `--archive-dir`（`pki-archive-<UTC>.tar`，0600，root 所有）。PKI 归档的加密与外送归备份规格（总体设计 4.6），v0.3.0 只落盘（§8）。

**install.sh**（F 线配合，`hack/release/bundle/install.sh`）：全新主机模式把 `matrctl pki ingress-cert` + `kubectl create secret tls matr-apiserver-tls` 换成 `matrctl pki init --kubeconfig /etc/kubernetes/admin.conf --dir /etc/matrspace/pki --ingress-ip <地址>`，chart 改设 `apiserver.tls.ingressSecret=matr-pki-server/matr-ingress-tls`；末尾打印 `pki fingerprint` 的结果（安装命令要用）。已有集群模式同理，`--dir ./matrspace-pki`。

测试：单元——模板（SAN/EKU/路径长度/NotBefore 夹紧）、`VerifyMachineChain`（别的 CA、类型段不符、agent 证书当网关证书、过期）、根重签后 SPKI 不变、TrustBundle 版本单调；`matrctl` 子命令的 envtest（Secret 名与类型）。

---

### MC-03 hub 侧准入策略与 RBAC（`charts/matrspace`）

**ClusterRole**（新模板 `templates/multicluster-rbac.yaml`）

- `matr:agent`：照抄 RFC 0002 附录 B.5（去掉 `collectiontasks` 两行，v0.6 再加）。
- `matr:gateway-token:agent`：`serviceaccounts/token` create，`resourceNames: [matr-agent]`。
- `matr:controller-manager:cluster-ns`：在集群命名空间里对 `secrets`、`configmaps`、`serviceaccounts`、`resourcequotas`、`rolebindings`、`coordination.k8s.io/leases`、`delivery.matrspace.com/bundledeployments`、`cluster.matrspace.com/{clusterreports,enrollments}` 的全部动词（不含 `escalate`、`bind`、`impersonate*`）。集群控制器建命名空间后先建 RoleBinding `matr:controller-manager` 绑到它，再建其余对象——这样 `matr-controller-manager` 不需要全集群的 Secret 读写（`matr-capi-*` 的管理员 kubeconfig、`matr-keys` 都在集群级范围里，不能放开）。

**`matr-controller-manager` 的 RBAC**（`+kubebuilder:rbac` 标记，`make generate` 生成 `charts/matrspace/files/controller-manager-rules.yaml`）：`rolebindings` create/get/list/watch/update/delete（集群级；防提权限制它只能绑下面三个角色）；`clusterroles` `bind`，`resourceNames: [matr:agent, matr:gateway-token:agent, matr:controller-manager:cluster-ns]`；`namespaces` 已有；`hubepochs` get/create；`clusterreports`、`bundledeployments` get/list/watch（集群级，供缓存）；`clusters/finalizers` update。固定命名空间里的 Role（chart 模板）：`matr-pki`（secrets get，`resourceNames` 三个中间 CA）、`matr-registration`（secrets 全部动词）、`matr-gateway-certs`（secrets create/get/update，`resourceNames: [matr-gateway-tunnel-tls]` 之外的 create）、`matr-platform`（configmaps create/get/update，`matr-pki-public`）。

**网关（`matr-apiserver`）的 RBAC**（`templates/apiserver-rbac.yaml`，补 RFC 0001 §9.1 表里 v0.3.0 用到的行）：`enrollments` create（集群级 ClusterRole；准入只放行到集群命名空间）；`enrollments/status` update/patch；`matr-registration` 里 secrets create；`matr-gateway-certs` 里 secrets get/list/watch；`matr-pki-server` 里 secrets get（`resourceNames: [matr-ingress-tls]`）；`matr-platform` 里 configmaps get/list/watch（`matr-pki-public`）与 `discovery.k8s.io/endpointslices` list/watch（peering）；`hubepochs` 已在平台组只读里。每个集群命名空间里的 `matr:gateway-token:agent` RoleBinding 由集群控制器建（MC-04）。

**平台角色**：`matr:global:platform-admin` 对 `cluster.matrspace.com` 的 `*` 已覆盖 `clusters/jointokens`、`clusters/recoverytokens` 与 `enrollments` 的更新（RBAC 的资源 `*` 匹配子资源），不改。

**准入策略**（`templates/admission.yaml` 增加；每条配一个 `ValidatingAdmissionPolicyBinding`，`validationActions: [Deny]`；`$cm` = `system:serviceaccount:{{ .Release.Namespace }}:matr-controller-manager`，`$gw` = `…:matr-apiserver`；凡带 `system:masters` 的请求放行，供 `matrctl` 与卸载）

| 名字 | 匹配 | 规则（CEL 要点） | 依据 |
|---|---|---|---|
| `matr-cluster-id` | clusters CREATE/UPDATE | CREATE：`!has(object.spec.clusterID) \|\| object.spec.clusterID == ''`（接管 v0.6）；UPDATE：旧值为空、新值非空时 `request.userInfo.username == '$cm'` | §4.1 |
| `matr-cluster-type` | clusters CREATE/DELETE | CREATE：`object.spec.type == 'Managed' \|\| username == '$cm'`；DELETE：`oldObject.spec.type != 'Hub'`（`system:masters` 除外）；`oldObject.spec.type != 'SelfBuilt' \|\| username == '$cm'` | §8.1、§8.3、§13.3 |
| `matr-cluster-reserved-labels` | clusters CREATE/UPDATE | 非 `$cm` 时，`cluster.matrspace.com/`、`matrspace.com/` 前缀的标签增删改一律拒绝 | §6.6 |
| `matr-cluster-agent-revocation` | clusters UPDATE | `spec.agent.certificatesNotBefore`、`spec.agent.privilegeProfile` 变化时：经网关（`username == 'matr:proxy'`）须 `extra['matrspace.com/credential'] == ['session']`，`requireReauth` 打开时另须 `extra['matrspace.com/reauth'] == ['true']`；`$cm` 不得改 `certificatesNotBefore` | §4.5、§8.1 |
| `matr-enrollment-writes` | enrollments CREATE/UPDATE（主资源） | CREATE：`username in ['$gw','$cm']`；UPDATE 改 `spec.decision`：`$cm`（Automatic），或 `username == 'matr:proxy' && extra channel == ['console'] && extra credential == ['session'] && 'matr:global:platform-admin' in groups && (!requireReauth \|\| extra reauth == ['true'])` | §4.2 第 8 步 |
| `matr-cluster-namespace-guard` | `namespaceSelector: cluster.matrspace.com/id Exists`；secrets、configmaps、serviceaccounts、roles、rolebindings、resourcequotas、bundledeployments、clusterreports（主资源）CREATE/UPDATE/DELETE | `username == '$cm'` | §5.4、§6.10；RBAC 之外的纵深防御 |
| `matr-hub-agent-finalizer`、`matr-hub-agent-lease` | 照抄附录 B.5 | — | §5.4 |
| `matr-registration-secrets` | `matr-registration` 里 secrets | CREATE：`$gw` 或 `$cm`；UPDATE/DELETE：`$cm` | §4.2 第 2 步 |

chart 值：`admission.requireReauth: true`（C15）。

测试：envtest 起真 apiserver（先确认 envtest 的 kube-apiserver 参数没有关掉 `ValidatingAdmissionPolicy` 准入插件，必要时在 `internal/envtestutil` 里显式加 `--enable-admission-plugins`），逐条正反例（`internal/controllers/admission_test.go` 以 chart 渲染出的策略 YAML 为输入：`helm template` 的产物放 `testdata`，`make verify-generate` 时重渲染比对）。

---

### MC-04 集群控制器（`internal/controllers/cluster`）

文件：`cluster_controller.go`（改）、`scaffold.go`、`status.go`、`deletion.go`、`epoch.go`、`selfbuilt.go`（MC-14）。

**ID**：`NewClusterID()` 改为 `uuid.NewString()`（小写 v4）。字段索引 `spec.clusterID`（`mgr.GetFieldIndexer().IndexField(&Cluster{}, "spec.clusterID", …)`），多于一个 Cluster 声明同一 ID 时全部置 `ClusterIDConflict=True`，不再建/改脚手架（§4.1）。

**纳管集群的调谐**（`Spec.Type == Managed`）

1. 删除中 → `deletion.go`。
2. 加终结器 `cluster.matrspace.com/cleanup`。
3. 分配 ID（Update spec）。
4. 命名空间 `matr-cluster-<名>`：标签 `cluster.matrspace.com/name`、`cluster.matrspace.com/id`、`cluster.matrspace.com/type`、`app.kubernetes.io/managed-by=matrspace`、`pod-security.kubernetes.io/enforce=restricted`。已存在且 `id` 标签与本 Cluster 不同 → 条件 `Registered=False`、原因 `ResidualNamespace`，停止（同名残留未清完，RFC 0001 §10.2）。
5. 脚手架（全部带 `app.kubernetes.io/managed-by=matrspace` 与 `cluster.matrspace.com/id`，`client.Apply` 字段管理者 `matr-cluster-controller`）：
   - RoleBinding `matr:controller-manager` → ClusterRole `matr:controller-manager:cluster-ns`，主体 `matr-platform/matr-controller-manager`（先建）；
   - ServiceAccount `matr-agent`（`automountServiceAccountToken: false`）；
   - Secret `matr-agent-identity`（type `matrspace.com/agent-identity`，`data.records.json = "[]"`；只在不存在时建，内容归注册控制器）；
   - RoleBinding `matr:agent` → ClusterRole `matr:agent`，主体本命名空间 `matr-agent`；
   - RoleBinding `matr:gateway-token:agent` → ClusterRole `matr:gateway-token:agent`，主体 `matr-platform/matr-apiserver`；
   - Lease `agent`（`holderIdentity: <集群 ID>`，`leaseDurationSeconds: 90`；只建不续）；
   - `ClusterReport` `report`；
   - ResourceQuota `matr-cluster-objects`：`count/bundledeployments.delivery.matrspace.com: 300`、`configmaps: 2000`、`secrets: 250`、`count/enrollments.cluster.matrspace.com: 10`、`count/leases.coordination.k8s.io: 2`（§5.5，数值待压测）。
6. 系统类与租户类 BundleDeployment 由 MC-09 的内容控制器写（同一 Manager，watch Cluster）。
7. 状态汇总（`status.go`，每 30 秒重排一次以判断新鲜度）：

| 条件 | 来源与判定 |
|---|---|
| `Registered` | 身份 Secret 的签发记录非空 |
| `AgentConnected` | Lease `agent` 的 `renewTime` 距今 ≤ 90s |
| `TunnelReachable` | `ClusterReport.status.tunnel.lastInboundProbeTime` 距今 ≤ 90s（C13） |
| `CertificateExpiring` | 最后一张证书剩余 < V/3（原因 `Expiring`），< 2 天（原因 `Critical`，并写 Warning 事件） |
| `CertificateExpired` | 现在 > 最后一张证书的 `NotAfter` |
| `ImpersonationReady` | `report.capabilities.constrainedImpersonation.result`：Available→True/`Constrained`；Unavailable→False/`ConstrainedUnavailable`；Misconfigured→False/`Misconfigured`；无报告→Unknown |
| `PrivilegeProfileMismatch` | `report.agent.privilegeProfile` 与 `spec.agent.privilegeProfile` 不同 → True，Warning 事件；内容控制器据此暂停系统类更新（§7.2） |
| `ContractUnsupported` | `report.agent.contract` 不在 `[1,1]` |
| `DeliveryHeld` | `report.delivery.paused` |
| `AboutAPIConflict` | `report.aboutAPIConflict` |
| `Ready`（alpha.1 已有，控制台用） | `Registered ∧ AgentConnected` |

   `status.phase` 按 §8.2 的优先级取；`Enrolling` = 本命名空间有 `phase == AwaitingApproval` 的 Enrollment。`status.agent`、`kubernetesVersion`、`nodeCount`、`readyNodeCount` 抄自 `ClusterReport`。只在内容变化时写 status（沿用 `statusEqual` 的做法）。
8. 新环境放置（§13.3、§13.4）：导出 `func AllowsNewEnvironments(target *Cluster, all []Cluster) bool`——显式值优先；`Hub` 类型未设时“存在任何非 Hub、未删除完的 Cluster”即为假；其他类型未设为真。供项目控制器用（MC-09）。

**Hub 类型**：保留现有探测；补 `cluster.matrspace.com/id` 标签（C4）。不建脚手架（hub 的 agent 逻辑在进程内，§13.1），MC-16 落地时再加 `ClusterReport` 与 BundleDeployment。

**删除**（`deletion.go`，v0.3.0）：`phase=Deleting`；网关因 `deletionTimestamp` 拒绝该 ID 的证书并在 10 秒内断开（MC-06）；去掉集群命名空间里全部 BundleDeployment 的终结器（`deletionPolicy` 一律按 `Orphan`，条件消息写明 “member-side cleanup ships in v0.6; uninstall the agent with helm uninstall / kubectl delete -f”）；删 `matr-registration` 里带 `cluster.matrspace.com/name=<名>` 的令牌 Secret；删命名空间；等命名空间消失后去掉终结器。每次删除打一条结构化日志 `event=ClusterDeleted clusterID=… name=…`（hub 之外的审计输出归 A 线，§8.3 不变量 4 先以日志代替）。

**`HubEpoch`**（`epoch.go`）：`manager.Runnable`（需选主），`HubEpoch/current` 不存在时创建 `{sequence: 1, id: <12 位十六进制随机>}`（§12.1“用 Helm 安装时由集群控制器创建”）。

测试（envtest，`cluster_controller_test.go` 扩写）：UUID 格式；命名空间与九个脚手架对象；残留命名空间挡住注册；ID 冲突两个都置条件；C3 的“删再写”被 CRD 拒；非控制器把 ID 从空写成非空被 VAP 拒；条件随 Lease/ClusterReport 变化；删除后命名空间与令牌 Secret 消失；`AllowsNewEnvironments` 表驱动。

---

### MC-05 注册控制器（`internal/controllers/registration`）

文件：`enrollment_controller.go`（改）、`tokens.go`、`issuer.go`、`identity.go`、`publish.go`、`gatewaycert.go`。

**入网令牌**

- 线格式：`mjt1.<集群名>.<令牌标识>.<密文>`（join）、`mrt1.<集群名>.<令牌标识>.<密文>`（recovery）。令牌标识 10 位 `[a-z0-9]`；密文 32 字节随机，base64url 无填充。哈希：`"sha256:" + hex(sha256(密文))`（密文高熵，不用 KDF）。生成函数 `registration.NewToken(kind, cluster)` 放在 `internal/registration/token`（网关与控制器共用的纯函数包）。
- 存放：`matr-registration/jt-<令牌标识>`，type `matrspace.com/join-token`，标签 `cluster.matrspace.com/name`、`registration.matrspace.com/kind: join|recovery`；`data`：`cluster`、`clusterUID`、`clusterID`、`secretHash`、`expiresAt`（RFC3339）、`issuedBy`、`issuedAt`。注解（只控制器写）：`registration.matrspace.com/consumed-by`、`registration.matrspace.com/failures`。
- `TokenReconciler`（watch `matr-registration` 的 Secret）：同一集群同一 kind 只保留最新一个未消费的，其余删除（§4.2 第 2 步“签发新的即作废旧的”）；过期后删除（已消费的同样等到过期，§4.2 第 7 步）；`failures ≥ 5` 删除。

**Enrollment 处理**（`EnrollmentReconciler`，Initial / Recovery）

1. 命名空间 → Cluster（按 `cluster.matrspace.com/name` 标签）；`spec.subject.clusterID` 必须等于 `Cluster.spec.clusterID`。
2. 读 `jt-<tokenID>`：不存在/过期 → `Denied/TokenInvalid`；`data.cluster`、`clusterUID` 与本 Cluster 不符 → `Denied/TokenClusterMismatch`；kind 与 Enrollment 类型不符（join↔Initial，recovery↔Recovery）→ `TokenInvalid`。
3. `subtle.ConstantTimeCompare(spec.tokenSecretHash, data.secretHash)`；不等 → 带 `resourceVersion` 前置条件把 `failures` 加一，`Denied/TokenMismatch`。
4. 消费：`consumed-by` 为空 → 带前置条件写入 `spec.requestID`（冲突则重排）；等于本请求 ID → 继续（幂等）；其他 → `Denied/TokenAlreadyUsed`。这一步保证“同一令牌并发 100 个请求 ID 恰好一个通过”（§16），与网关副本数无关。
5. CSR：PEM 解码、`CheckSignature`、公钥为 ECDSA P-256 且与 `spec.publicKey` 的 PKIX 字节相同；不得带 DNS/IP/Email SAN；URI SAN 为空或恰为 `matr:agent:<ID>`；不得带 `extensionRequest` 里 SAN 之外的扩展 → 否则 `Denied/CSRInvalid`（§4.3“只取公钥”）。
6. 批准：
   - `spec.agent.privilegeProfile == Restricted` 或上报 `Restricted` → `Denied/RestrictedProfileNotAvailable`（v0.3.0 不提供受限档）。
   - `Automatic`：上报档位与字段不一致 → 停在 `AwaitingApproval`，消息写明（§4.2 第 8 步）；`SelfBuilt` 另经连接 (1) 读新集群 `kube-system` 的 UID 与 `reported.kubeSystemUID` 核对，不等 → `Denied/KubeSystemUIDMismatch` 并 Warning 事件（§4.2“自建集群”）；通过则控制器写 `spec.decision: Approved`。
   - `Manual`：`phase=AwaitingApproval`，等平台管理员经控制台写 `decision`。
   - Recovery 且集群已被吊销（`certificatesNotBefore` 晚于最后一张证书的 `NotBefore`）→ 一律按 Manual（§4.6 路径二第 3 步）。
   - `Denied` → `phase=Denied/Rejected`。
7. 签发（`issuer.go`）：有效期 = min(平台值, `spec.agent.certificateValidity`)；`NotBefore` 按 MC-02 的夹紧；用 `matr-ca-agent` 签；`status.certificate` = 叶子 + 中间 CA；`serialNumber`、`notAfter`、`phase=Issued`。已有证书时不重签（幂等）。
8. 身份记录（`identity.go`，Secret `matr-agent-identity`，只此处写）：`records.json` 为数组，保留最近 2 条：`{serial, notBefore, notAfter, publicKeySHA256, publicKeyPEM, enrollment, type, issuedAt, firstSeenTime}`；首次 Initial 另写 `kubeSystemUID`。Recovery 上报的 UID 与记录不同 → 不自动批准，Warning。为已 `Connected` 的集群签出 Initial/Recovery 证书时写 Warning 事件“已连接集群重新入网”（§5.7）。
9. 回收：`Issued`/`Denied` 的 Enrollment 在 `completionTime` 后 1 小时删除（配额 10）。

**Renewal**：消息 `"matr-renew\n" + hex(sha256(csrDER)) + "\n" + enrollmentName`，签名为 ASN.1 ECDSA-SHA256；验证用公钥 = 最后一条记录的公钥；最后一条从未被网关见到（`firstSeenTime` 为空）时也接受上一条的公钥（§4.4 第 6 步、§4.6 的同一规则）。当前证书 `NotBefore < certificatesNotBefore` → `Denied/CertificateRevoked`。通过即自动批准、签发、追加记录。`FirstSeenTime`：网关写进 Enrollment.status，控制器抄进记录。

**公开 PKI 与网关证书**

- `publish.go`：读三个中间 CA 与 `matr-pki/matr-root-ca`（ConfigMap，`matrctl pki init` 写），生成 `matr-platform/matr-pki-public`；内容摘要变化才把 `trust-bundle.json` 的 `version` 升为 `max(旧+1, 毫秒时间戳)`。
- `gatewaycert.go`：`matr-gateway-certs/matr-gateway-tunnel-tls` 不存在或剩余 < 15 天 → 新密钥、`GatewayTunnelTemplate`、`matr-ca-gateway` 签发（§4.3 表）；剩余 < 10 天未换成功 → Warning。

测试：单元——令牌解析/生成、CSR 拒绝表（额外 SAN、RSA 公钥、公钥与 spec 不符）、Renewal 证明（别的私钥签、旧证书签、`firstSeen` 为空时接受上一张）、`NotBefore` 夹紧；envtest——100 个不同请求 ID 的 Enrollment 并发用同一令牌恰好 1 个 `Issued`；失败 5 次令牌被删；Manual 停在 `AwaitingApproval`；Restricted 被拒；`matr-pki-public` 版本单调；隧道证书过半续签。

---

### MC-06 网关的机器面（`internal/gateway/machine`、`internal/gateway/registration`、`internal/gateway/server.go`、`internal/tokens`）

**监听**（`server.go`）

- `tls.Config{MinVersion: TLS12, NextProtos: ["h2","http/1.1"], ClientAuth: tls.RequestClientCert, GetConfigForClient: …}`：`GetConfigForClient` 每次返回最新的 `ClientCAs`（agent + host 中间 CA，取自 `matr-pki-public`）与 `GetCertificate`（入口证书热加载）。
- 新参数：`--tls-secret=<ns>/<name>`（与 `--tls-cert-file` 二选一；chart `apiserver.tls.ingressSecret` 设它），`--pki-public-configmap=matr-pki-public`，`--tunnel-cert-secret=matr-gateway-certs/matr-gateway-tunnel-tls`，`--machine-conn-max-lifetime=60m`，`--peer-bind-address`（空=不启用），`--peer-service=matr-apiserver-peers`，`--join-token-max-ttl=168h`。
- `http.Server.ConnContext` 把底层连接放进上下文（`machine.WithConn`）；监听包一层 `remote.WrapListener`（写超时，原型 `rdtunnel/wsconn.go`）。

**认证中间件**（`machine/auth.go`，§4.5、§5.2）

- 路径表（默认拒绝）：`GET /agent/v1/bootstrap`、`POST /agent/v1/enroll`、`GET /agent/v1/enroll/{cluster}/{name}` 不要求证书；其余 `/agent/v1/*` 要求有效 agent 证书；`/agent/v1/recover` v0.3.0 返回 404；`/host/v1/*` 留给 C 线（同一中间件按类型段 `host`）。
- 判定：`pki.VerifyMachineChain(r.TLS.PeerCertificates, agentIntermediates, roots, now, "agent")`，结果按（连接, 叶子摘要）缓存，中间 CA 集合换版本时清缓存；然后每个请求复查：集群 ID 在索引里恰好对应一个 Cluster；不在删除中；无 `ClusterIDConflict`；`leaf.NotBefore ≥ spec.agent.certificatesNotBefore`；未过期（hub 时钟，不加容忍）。
- 拒绝：链不过 → 401（无原因）；身份不存在/删除中/冲突 → 403 `{"reason":"IdentityRemoved"}`（v0.3.0 没有恢复流程，`IdentityUnknown` 不出现，§5.2、§12.5）；被吊销 → 403 `{"reason":"CertificateRevoked"}`。
- 上下文：`machine.Identity{Kind:"agent", ClusterID, ClusterName, Namespace:"matr-cluster-"+name, Serial}`；审计主体 `matr:agent:<ID>`（RFC 0001 §3.1）。机器证书在 `/apis`、`/clusters` 等用户路径上不被接受（已有的用户认证不读客户端证书，补一个断言测试）。
- 首次见到新证书：按序列号查 Enrollment（缓存索引 `status.serialNumber`），`status.firstSeenTime` 为空时补写（§4.4 第 6 步）。
- **连接跟踪**（`machine/conns.go`）：认证通过的连接登记到集群 ID；Cluster 的 `certificatesNotBefore` 变化、进入删除、出现 `ClusterIDConflict` 时，10 秒内关闭该 ID 的全部连接与隧道会话（`remote.Server.CloseSession`）；每分钟扫一次，关闭登记超过 60 分钟的连接（§4.5“最长寿命”）。

**机器端点**（`machine/handlers.go`）

| 端点 | 行为 |
|---|---|
| `GET /agent/v1/bootstrap` | 返回 `trust-bundle.json`（§6 线格式），`Cache-Control: no-store` |
| `POST /agent/v1/enroll` | 限流：每来源地址每分钟 10 次（`rate.Limiter` 的 LRU，1 万项）。解析令牌 → 集群名找 Cluster（不存在一律 403 `{"reason":"TokenInvalid"}`）；Enrollment 名 = `<集群名>-<initial\|recovery>-<hex(sha256(tokenID+"/"+requestID))[:10]>`；在 `matr-cluster-<名>` 创建，`spec.subject.clusterID` 取自 Cluster，`tokenSecretHash` 由网关算（网关不比对），`reported.sourceAddress` 取连接对端；已存在 → 核对 `requestID` 与公钥相同后直接返回；202 `{"enrollment":"…","cluster":"…"}` |
| `GET /agent/v1/enroll/{cluster}/{name}?wait=30s` | 头 `Matr-Enroll-Time`（Unix 毫秒）、`Matr-Enroll-Signature`（base64 ASN.1 ECDSA over `"matr-enroll-poll\n"+name+"\n"+time`）；用 `spec.publicKey` 验签，时间差 ≤ 5 分钟；在 informer 上等状态变化，至多 30 秒；返回 `{"phase","reason","message","clusterID","certificateChain"}` |
| `POST /agent/v1/renew` | mTLS；body `{"requestID","csr","proof"}`；名 `<集群名>-renewal-<hex(sha256(clusterID+"/"+requestID))[:10]>`；建 `Renewal` 类 Enrollment；轮询同上（签名用新公钥） |
| `GET /agent/v1/info` | `{"clusterID","hubEpoch":{"sequence","id"},"jwksVersion","trustBundleVersion","hubTime","agentContract":{"min":1,"max":1}}` |
| `GET /agent/v1/jwks` | `{"version":<毫秒>,"keys":[{"kty":"OKP","crv":"Ed25519","kid","x","alg":"EdDSA","use":"sig"}]}`；版本取密钥 Secret 的创建时间（alpha.1 不轮换，决定 R-4） |
| `GET /agent/v1/trust` | 同 bootstrap，但要求 mTLS |
| `GET /agent/v1/time` | 请求头 `Matr-Time-T1`；返回 `{"t1","t2","t3"}`（纳秒），agent 按 NTP 四时间戳算偏差（§6.1） |
| `/agent/v1/hub/...` | 见下 |
| `GET /agent/v1/tunnel` | `remote.Server.AgentHandler()`，身份取自上下文，不重复验链 |

**hub 代理**（`machine/hubproxy.go`，§5.3 M1、§5.4）

- 白名单（`/agent/v1/hub` 之后的路径；命名空间必须等于身份的命名空间，否则 403）：

| 路径模板 | 方法与动词 |
|---|---|
| `/apis/delivery.matrspace.com/v1alpha1/namespaces/{ns}/bundledeployments` | GET（list、`watch=true`） |
| `…/bundledeployments/{name}` | GET；PATCH（`application/merge-patch+json`，只为去终结器，内容由 VAP 卡） |
| `…/bundledeployments/{name}/status` | GET、PUT、PATCH |
| `/api/v1/namespaces/{ns}/configmaps/{name}` | GET |
| `/api/v1/namespaces/{ns}/secrets/{name}` | GET |
| `/apis/cluster.matrspace.com/v1alpha1/namespaces/{ns}/clusterreports` | GET（list/watch，必须带 `fieldSelector=metadata.name=report`） |
| `…/clusterreports/report`、`…/clusterreports/report/status` | GET；status 的 PUT、PATCH |
| `/apis/coordination.k8s.io/v1/namespaces/{ns}/leases` | GET（list/watch，`fieldSelector=metadata.name=agent`） |
| `…/leases/agent` | GET、PUT |

  发现类路径（`/api`、`/apis`）不放行：agent 的 hub 客户端用静态 RESTMapper（MC-10）。
- 出站：从空白构造请求头（RFC 0001 §5.1 第 3 点），带 `Authorization: Bearer <M1 令牌>` 与 `Audit-ID: <请求 ID>`，`FlushInterval: -1`。
- 令牌：`tokens.Source` 扩展——`Identity` 增加 `Bound *BoundObject{Kind:"Secret", Name}`（UID 留空，apiserver 只在给出时核对，网关因此不需要读这个 Secret）；`ExpirationSeconds: 600`，提前 120 秒换新（§5.3“到 80% 时换新”）。
- 限流（§5.5）：每集群 ID 每秒 20 次、突发 100；同时存在的 watch ≤ 30；超出 429。

**注册端点**（`internal/gateway/registration`，§5.1 访问检查表）

- `POST /registration/v1/clusters/{name}/join-tokens`、`…/recovery-tokens`：走用户认证链（会话 cookie + CSRF；alpha.1 只有 `session` 类别），`requireReauth` 时核对重新认证；SubjectAccessReview：`user=<身份>`、`groups=<身份的组>`、`resourceAttributes{group: cluster.matrspace.com, resource: clusters, subresource: jointokens|recoverytokens, verb: create, name}`，不缓存。Cluster 必须存在、`type: Managed`、不在删除中（自建集群的令牌由控制器内部签发）。body `{"ttl":"24h"}`，上限 `--join-token-max-ttl`。网关生成令牌、只 create 哈希 Secret；201，`Cache-Control: no-store`：

```json
{"token":"mjt1.prod-2.k3x9p2ab0c.<密文>","expiresAt":"2026-12-11T08:00:00Z","cluster":"prod-2",
 "hubURL":"https://hub.example.com:30443","ingressFingerprint":"sha256:<64hex>",
 "install":{"matrctl":"matrctl cluster join --hub-url https://hub.example.com:30443 --ingress-fingerprint sha256:… --token-file ./join-token | kubectl apply -f -",
            "helm":"helm install matr-agent ./charts/matr-agent -n matr-system --create-namespace --set hub.address=… --set hub.ingressFingerprint=sha256:… --set-file enrollment.token=./join-token"}}
```

  审计记签发（不记密文）。

**接线**（`cmd/matr-apiserver/hub.go`）：`gateway.Handlers.Machine`、`.Registration` 接上；缓存加 Enrollment（带 `status.serialNumber` 索引）、HubEpoch、`matr-pki-public`、`matr-gateway-tunnel-tls`（`cache.ByObject` 按命名空间与字段选择器收窄）；启动时 `remotedialer.PrintTunnelData = false`、`logrus.SetOutput(io.Discard)`。

测试：单元——路径表默认拒绝、三种拒绝原因、`certificatesNotBefore`、白名单（别的命名空间、非白名单资源、`watch` 无字段选择器）、令牌绑定参数、限流；`machine/handlers_test.go` 用 `httptest` + 假 Cluster 缓存跑 enroll/poll 的签名与时间窗、幂等重试；集成（envtest + 进程内网关）：agent 证书经 `/agent/v1/hub/` 读写本命名空间成功、读写别的集群命名空间 403（RBAC 与网关两层）。

---

### MC-07 远端隧道（`internal/tunnel/remote`、`internal/tunnel/inner`）

**移植**（从 `spike/03-tunnel:spikes/03-tunnel/`，第二版，决定 B-1、B-2）：

| 原型 | 目标 | 改动 |
|---|---|---|
| `rdtunnel/server.go` | `internal/tunnel/remote/server.go` | 身份改从 `machine.IdentityFrom(ctx)` 取，删掉自带的 `pki.AgentIDFromChain`；重复会话返回 409 `{"reason":"DuplicateSession"}` 并写 Warning 日志与指标 `matr_tunnel_sessions_rejected_total{reason="duplicate"}`；旧会话 60 秒无 ping 视为已死、关闭后接受新的（§9.3）；去掉 `DialPlain`/`PseudoAddrPlain`（只为验证对照）；`Stats` 改成 Prometheus 指标 |
| `rdtunnel/wsconn.go` | `remote/wsconn.go` | 原样（`installHandlers`、`writeTimeoutConn`、`WrapListener`、写超时 60s） |
| `rdtunnel/client.go` | `remote/connector.go` | 外层 TLS 从 `hubclient` 取（钉锚、证书热换、hub 时钟）；本地拨号只放行 `agent.invalid:443`，接到 `inner` 的管道监听；退避 1s→60s、抖动 50%、连接保持 ≥30s 后归零（§9.7） |
| `rdtunnel/peer.go` | `remote/peer.go` | peer 端口 `--peer-bind-address`（chart 默认关），路径 `/peer/v1/link`；双向 TLS 用 `matr-gateway-tunnel-tls`（证书带 ServerAuth，MC-02），对方须链到网关中间 CA 且 URI SAN 为 `matr:gateway`；peer 发现读无头 Service `matr-apiserver-peers` 的 EndpointSlice；NetworkPolicy 只放行网关自己的 Pod（§9.3） |
| `inner/inner.go` | `internal/tunnel/inner/{pool.go,server.go}` | 见下 |
| `rdtunnel/{identity,race,pingpong}_test.go`、`rdrepro/` | `remote/*_test.go` | 全部保留为回归用例，CI 里 `-race` 跑（§9.2 第 3 条“回归用例随包装层维护”） |

**内层 TLS**（§9.5）

- 网关侧 `inner.Pool`：每集群 ID 一个 `http.Transport`（`ForceAttemptHTTP2`，`MaxIdleConnsPerHost: 4`），`DialTLSContext` = `Dial(id)` + `tls.Client`：`MinVersion: TLS13`、`NextProtos: ["h2"]`、`GetClientCertificate` 取热加载的隧道客户端证书、`InsecureSkipVerify: true` 加 `VerifyConnection`：以平台根为根、对方给出的链为中间，`x509.Verify`（KeyUsages ServerAuth，时间 = 当前），要求签发者是 agent 中间 CA（`AuthorityKeyId` 对上），且唯一 URI SAN 等于 `matr:agent:<目标 ID>`（Go 的主机名校验不认 URI SAN，所以自己核对，原型用 DNS SAN 只适用于验证）。握手失败归 `tunnel.ErrDialFailed`。`FreshTransport(id)` 走 `http/1.1`、不复用（exec 等升级请求的钩子）。订阅 `SessionRegistry.Watch`，会话断开即 `Forget(id)`。
- agent 侧 `inner.ServerConfig`：`Certificates` 经 `GetCertificate` 取当前 agent 证书；`ClientAuth: RequireAnyClientCert` 加 `VerifyConnection`：链到平台根、经信任包里的 `gatewayIntermediates`、EKU ClientAuth、URI SAN 恰为 `matr:gateway`；`Time` = hub 时钟；`NextProtos: ["h2","http/1.1"]`。

**探测**（§9.7）：网关对本副本每个会话每 30 秒 `GET /healthz`（经内层 TLS），连续 3 次失败关闭会话；agent 记最后一次收到 `/healthz` 的时刻，上报 `ClusterReport.status.tunnel`（C13）。

**接口不变**：`internal/tunnel.Dialer`、`SessionRegistry`、`Connector`（`tunnel.go`）照用；`ErrNoSession`/`ErrDialFailed`/`ErrSessionLost` 由 `remote.trackedConn` 归类（原型已有）。

测试：单元——原型的全部用例（身份、错拨被内层 TLS 拒、peer 登记与重复、ping/pong 无竞争、写超时、取消无竞争）；新增——非 `matr:gateway` 证书连内层 TLS 失败；agent 证书当网关证书失败；网关对 A 拨号拿到 B 的会话时内层握手失败（§16 第二行）；连接授权回调拒绝非伪地址（§16“隧道的连接授权”）。

---

### MC-08 集群代理走远端隧道（`internal/gateway/clusterproxy`）

- `Options` 增加 `Transports TransportSelector`：

```go
type TransportSelector interface {
    // RoundTripper 返回到集群 id 的 agent 端点的传输；upgrade 为真时返回独占连接的 HTTP/1.1 传输。
    RoundTripper(id assertion.ClusterID, upgrade bool) (http.RoundTripper, string /*scheme*/, error)
}
```

  实现放 `cmd/matr-apiserver/transports.go`：hub 自己的 ID → 现有的本地隧道 + 明文 HTTP/1.1（§13.1，决定 H-7）；其余 → `inner.Pool.Transport(id)`，scheme `https`。`ReverseProxy` 按请求取传输（`httputil.ReverseProxy.Transport` 换成按上下文分派的 `RoundTripper`）。`Opaque` 路径与 `rth` 的计算不变（RFC 0001 §6.6）。
- 门控：非 Hub 集群的 `ImpersonationReady` 为 False（`ConstrainedUnavailable`/`Misconfigured`）→ 503 `Status{reason: ServiceUnavailable, message: "constrained impersonation is unavailable on cluster <名> (RFC 0001 §9.3, decision D-1)"}`，不签断言；`ClusterIDConflict` → 503。
- 错误映射照 §9.1：`ErrNoSession` → 503 + `Retry-After: 5`；`ErrDialFailed` → 502；`ErrSessionLost` → 503。
- 升级请求维持 501（终端规格开关），`upgrade=true` 的传输已就绪。

测试：单元（假 `TransportSelector`）——三类错误的返回码、门控、hub 走本地；集成见 MC-17。

---

### MC-09 下发：生成内容、系统类与租户类渲染（`internal/delivery`、`internal/controllers/delivery`、`internal/controllers/tenant`）

**包 `internal/delivery/content`**（hub 与 agent 共用，§6.4）

```go
const MaxPartCompressed = 900 << 10; const MaxParts = 5
func Canonicalize(objs []*unstructured.Unstructured) ([]byte, error) // 去掉 status、metadata.{managedFields,resourceVersion,uid,creationTimestamp,generation,selfLink}；按 (kind, namespace, name) 排序；json.Marshal（map 键有序）
func Encode(objs) (Encoded{Digest string; Parts []Part{Name, Digest string; Data []byte /*gzip*/; Size int64}}, error)
func Decode(spec deliveryv1alpha1.GeneratedSource, fetch func(cmName string) ([]byte, error)) ([]*unstructured.Unstructured, error)
```

- 分片：按对象边界贪心切，每片是一个 JSON 数组；片摘要 = `sha256(未压缩的片)`；整体摘要 = `sha256(Canonicalize(全部对象))`。ConfigMap 名 `bdc-<片摘要前 20 位十六进制>`，`immutable: true`，`binaryData.content.json.gz`，属主为 BundleDeployment，标签 `delivery.matrspace.com/bundledeployment=<名>`。超过 5 片 → `ErrTooLarge`。
- `Decode` 逐片核对摘要、拼接、重新规范化后核对整体摘要。

**`content.Writer`**（hub）：`Sync(ctx, ns, bdName, class, priority, objs)`——算编码；缺的 ConfigMap 创建；摘要变了才更新 BundleDeployment 的 `spec.source.generated` 与 `spec.epoch`（取 `HubEpoch/current`）；创建时带终结器 `delivery.matrspace.com/agent-cleanup`；把上一版片名记在注解 `delivery.matrspace.com/previous-parts`；`status.appliedDigest == spec.digest` 之后回收不再引用的 `bdc-*`（保留两版，§6.4）。单集群字节预算 8 MiB（§5.5）超出 → Cluster 条件 `ContentBudget=True` 并不更新（“只下发收窄”的回退归 A 线，§8）。

**系统类渲染**（`internal/delivery/render/system`，纳管与自建集群；Hub 类型不经此路，§13.1）

| BundleDeployment | 内容 | 档位 |
|---|---|---|
| `system.registration` | 空内容，只带终结器（注销指令的载体，§6.3；v0.3.0 不执行注销清理） | 全部 |
| `system.impersonation` | ClusterRole `matr:impersonator:console:identity`（`users` 只列 `matr:proxy`；`uids` 不限；附加信息 `channel=console`、`credential∈{session,oidc,pat,serviceaccount}`、`scope∈{read,write,admin}`、`path=member`、`user` 不限值——与 hub chart 的 member 侧一致）；`matr:impersonator:console:groups:<分片>`（`groups` 的 `resourceNames` 来自渲染器的 `ImpersonationGroups`，分片 `platform` 加每企业空间一片，单片 ≤1000 名）；`matr:impersonator:console:ceiling`（`apiGroups: ["*"]`、`resources: ["*"]`、八个 `impersonate-on:user-info:<动词>` 逐个列出，另加发现类 `nonResourceURLs` 的 `impersonate-on:user-info:get`，RFC 0001 §9.2）；对应 ClusterRoleBinding 绑到 `matr-system/matr-impersonator-console`。`mcp` 一侧只下发 `identity`（`channel=mcp`），上限由 MCP 规格供给，未供给时 `mcp` 通道在成员集群一律 403 | 全部 |
| `system.admin` | ClusterRoleBinding `matr:global:platform-admin` → `cluster-admin`，主体组 `matr:global:platform-admin`（RFC 0001 §10.3 唯一例外） | 仅 Full |
| `system.guards` | VAP + 绑定：`matr-guard-platform-labels`（RFC 0001 §10.5 第 6 条：只有 `system:serviceaccount:matr-system:matr-applier-{system,tenant}` 能改带 `matrspace.com/owner` 的命名空间上的归属与 `pod-security.kubernetes.io/*` 标签、带 `delivery.matrspace.com/owner` 的 RBAC 对象）；`matr-guard-tenant-writes`（§7.2 护栏 1：`matr-applier-tenant` 只能写 Namespace、RoleBinding、ClusterRole、ClusterRoleBinding、ResourceQuota、LimitRange、NetworkPolicy；命名空间级写只落在带 `matrspace.com/owner` 的命名空间或新建带该标签的命名空间；`enforce` 只能 `baseline`/`restricted`，除非命名空间有注解 `matrspace.com/allow-privileged: "true"`；保留命名空间 `kube-*`、`matr-system`、`default` 不能带归属标签）；`matr-guard-tenant-roles`（护栏 3）。护栏 2、4、5、6、7 在受限档或缓存身份落地时加 | 仅 Full（受限档推迟） |
| `system.about` | CRD `clusterproperties.about.k8s.io`（从 `sigs.k8s.io/about-api` 的发布标签复制 YAML 到 `render/system/assets/`，Apache-2.0，记入 `licenses/`） | 全部（应当） |

**租户类渲染接口**（`internal/delivery/render/tenant`，A 线的 RBAC 编译实现它）

```go
type Input struct{ Cluster *clusterv1alpha1.Cluster; Profile string /*Full*/ }
type WorkspaceShard struct{ WorkspaceName, WorkspaceUID string; Objects []*unstructured.Unstructured }
type Output struct {
    Roles               []*unstructured.Unstructured // → tenant.roles：ClusterRole matr:role:<级别>:<角色>，展平、无聚合（决定 H-2）
    ClusterBindings     []*unstructured.Unstructured // → tenant.cluster：ClusterRoleBinding matr:global:<角色>、matr:cluster:<角色>
    AdminObjects        []*unstructured.Unstructured // → 并入 system.admin（超出租户上限的角色与绑定，仅 Full）
    Workspaces          []WorkspaceShard             // → tenant.ws.<企业空间名>.<桶号>
    ImpersonationGroups map[string][]string          // 分片名 → 组名，进 system.impersonation
}
type Renderer interface{ Render(ctx context.Context, in Input) (Output, error) }
```

- 桶：命名空间名的 FNV-1a 哈希 mod 桶数；每企业空间初始 1 桶，某桶压缩后 > 1 MiB 翻倍（§6.5）。v0.3.0 实现桶计算与翻倍的单测；翻倍时“先写接收方、等应用再从原分片去掉”的两阶段推迟（规模到不了）。
- 对象一律带标签 `delivery.matrspace.com/owner`（`tenant.roles`、`tenant.cluster`、`tenant.ws.<企业空间 UID>`）、`app.kubernetes.io/managed-by=matrspace`。
- **按租户上限分类**（§7.1“集群级绑定的后果”）：渲染器输出的每个角色，规则若 ⊆ 该集群的租户上限（内置部分随 agent 版本固定，`internal/rbac/ceiling.go` 与 chart 的 B.9 同源生成）→ 角色进 `tenant.roles`、绑定进 `tenant.cluster`；否则角色与绑定进 `AdminObjects`（`system.admin`，仅 Full），并在 Cluster 与该角色的状态里报“超出租户上限”。`internal/delivery/render/tenant` 提供 `Classify(rules, ceiling)` 供 A 线复用。
- **内置渲染器** `builtin.go`（A 线交付之前的唯一实现，之后作为其子集）：`tenant.roles` = `matr:role:global:platform-viewer`（非敏感只读；规则表从 chart 助手 `matrspace.nonSensitiveRead` 移到 `internal/rbac/nonsensitive.go`，chart 侧由 `make generate` 生成同一份，`verify-generate` 比对）；`tenant.cluster` = CRB `matr:global:platform-viewer`；`tenant.ws.<ws>.0` = 每个落在本集群的项目环境一个 Namespace（标签 `matrspace.com/owner=<C18 的值>`、`matrspace.com/project-environment=true`、企业空间/项目/环境三个标签、`pod-security.kubernetes.io/enforce=baseline`、`warn=restricted`；注解项目 UID）；`ImpersonationGroups["platform"] = [matr:authenticated, matr:global:platform-admin, matr:global:platform-viewer]`。

**内容控制器**（`internal/controllers/delivery/clustercontent_controller.go`）：对每个非 Hub、未删除、已有 ID 的 Cluster 渲染系统类与租户类并 `Writer.Sync`；watch Cluster、Project、Workspace、GlobalRoleBinding（A 线追加它的对象）、HubEpoch；2 秒防抖。`PrivilegeProfileMismatch=True` 时不更新系统类（§7.2）。

**项目控制器**（`project_controller.go` 的非 Hub 分支）：不再直接建命名空间；渲染由内容控制器做；环境状态读对应分片 BundleDeployment——`status.appliedGeneration == metadata.generation && appliedDigest == spec.source.generated.digest` 且该命名空间不在 `failures` 里 → `Ready`；`Conflict` 条件点名它 → `Failed`；否则 `Pending`。新环境的放置按 `cluster.AllowsNewEnvironments`（MC-04），不允许 → `Failed/ClusterNotAcceptingEnvironments`，已 `Ready` 的环境不受影响（§13.4）。

测试：单元——规范化稳定（字段顺序、去字段）、多片切分与摘要、`Decode` 篡改检测、桶函数、系统类渲染的黄金文件（`testdata/*.yaml`）、ceiling 不含动词通配、`impersonate` 旧动词；envtest——Cluster 建好后七个系统/租户 BundleDeployment 与 ConfigMap 出现，内容变化只换变化的片，旧片在 `appliedDigest` 追上后回收，项目环境指向成员集群时 hub 上不建命名空间、分片里出现该命名空间。

---

### MC-10 agent 核心（`internal/agent/{identity,hubstate,hubclock,hubclient,enroll,report}`、`internal/agent/manager.go`、`cmd/matr-agent`）

**参数**（`agent.Options`，chart 同步）：`--hub-address`（已有）、`--ingress-fingerprint=sha256:<hex>`（新，必填，与 `--hub-address` 同时给）、`--enrollment-token-file`（已有，挂 Secret `matr-agent-join`）、`--privilege-profile`（v0.3.0 只接受 `Full`）、`--leader-elect`、`--identity-secret=matr-agent-identity`、`--state-secret=matr-agent-hub`、`--join-secret=matr-agent-join`。删除 `--hub-ca-file`（C6）。

**本地状态**（成员集群 `matr-system`）

| 对象 | 键 |
|---|---|
| Secret `matr-agent-identity` | `tls.key`、`tls.crt`（当前证书链）、`pending.key`、`pending.request-id`、`pending.enrollment`、`enrollment.request-id`、`enrollment.name`、`enrollment.cluster`、`cluster-id`、`state`（`Enrolling\|Enrolled\|Revoked\|Expired\|Deregistered`） |
| Secret `matr-agent-hub` | `trust-bundle.json`、`jwks.json`、`epoch.json`、`clock.json` |
| Secret `matr-agent-join` | `token`（入网成功后删除，§4.2 第 10 步） |
| Secret `matr-agent-inventory-<n>` | 本地清单（MC-11） |
| ConfigMap `matr-agent-status` | 给成员集群管理员看的本地状态：`state`、`message`（含“已注销，可以卸载”） |
| Lease `matr-agent-leader` | 选主 |

所有写入用 `resourceVersion` 前置条件；只有持有选主 Lease 的实例写。

**`hubclock`**：`Clock{offset atomic.Int64}`，`Now() = time.Now().Add(offset)`；每 5 分钟与每次重连 `GET /agent/v1/time` 更新（往返时延 > 2s 的样本丢弃）；偏差 > V/2 时停止续期并告警（§4.4）。

**`hubclient`**

- 外层 TLS：`RootCAs` = 本地信任包里 SPKI 指纹等于钉住值的入口锚（首次 bootstrap 之后的连接只用它，§4.2 第 5 步③）；`VerifyConnection` 另要求入口叶子由 `serverIntermediates` 之一签发（入口锚是平台根时）；`GetClientCertificate` 返回当前 agent 证书（入网前返回空）；`Time` = hub 时钟；`MinVersion: TLS12`。
- `MachineClient`：`Bootstrap(pin)`（用 `InsecureSkipVerify` 的独立连接，取完即关）、`Enroll`、`Poll`、`Renew`、`Info`、`JWKS`、`Trust`、`Time`；403 的 `reason` 映射成 `ErrIdentityRemoved`、`ErrCertificateRevoked`。
- `HubRESTConfig()`：`Host = <hub>/agent/v1/hub`，`Transport` = 上面的传输（`rest.Config` 里不再设 TLS 字段），静态 `RESTMapper`（BundleDeployment、ClusterReport、ConfigMap、Secret、Lease 五个 GVK），`QPS 15、Burst 50`（低于网关的 20/100）。

**入网**（`enroll.Enroller`，§4.2 第 5–10 步）

1. 读身份 Secret：有未过期的证书（hub 时钟）→ `Enrolled`。
2. 读 `--enrollment-token-file`：没有令牌 → 等待（每 30 秒重读）并在 `matr-agent-status` 写原因。
3. 没有入网密钥时：生成 P-256 私钥与 `requestID`（UUID），**先**写进身份 Secret，再发任何请求。
4. `Bootstrap`：取信任包，任何一个 `ingressAnchors` 的 SPKI 指纹等于 `--ingress-fingerprint` 才接受，否则停止并报错（不发送令牌）；存进 `matr-agent-hub`。
5. 采集事实：`kube-system` 的 UID（`namespaces` get）、`/version`、节点数、agent 版本、契约 1、档位。
6. CSR：`x509.CreateCertificateRequest`，Subject CN `matr:agent`，不带 SAN。
7. `POST /agent/v1/enroll`（经校验过的连接）→ 记 `enrollment.name`。
8. 长轮询直到 `Issued`/`Denied`（错误按 1s→60s 退避）；`Issued` → 核对公钥是自己的、URI SAN 为 `matr:agent:<ID>`、链到信任包里的平台根 → 写 `tls.crt`/`tls.key`/`cluster-id`、`state=Enrolled` → 删 `matr-agent-join`。崩溃或断网后从第 7 步以同一 `requestID` 重试，得到同一个 Enrollment。
9. **续期**：到 `NotBefore + (NotAfter−NotBefore)/2`（hub 时钟）→ 新私钥与续期请求 ID 先写 `pending.*` → `POST /agent/v1/renew`（证明见 MC-05）→ 轮询 → 换上新证书后再删旧私钥；失败按 1 分钟起、上限 1 小时退避（§4.4）。重启时发现 `pending.*` 就继续轮询同一个 Enrollment。
10. **过期**（hub 时钟）：停隧道与拉取，已应用的内容不动；`state=Expired`；每 10 分钟查 `matr-agent-join` 里有没有 `mrt1.` 令牌，有就以 `Recovery` 类型重走第 3–8 步（§4.6 路径二）。
11. **403 `CertificateRevoked`**：停续期，`state=Revoked`，等恢复令牌（同上）。**403 `IdentityRemoved`**：停全部模块，`state=Deregistered`，`matr-agent-status` 写“已注销，可以卸载”，不清理任何东西（§5.2、§8.3）。

**状态上报**（`report.Reporter`）：Lease `agent` 每 30 秒 `PUT`（`holderIdentity=集群 ID`，`renewTime`）；`ClusterReport.status` 变化时写、两次至少 30 秒、每 10 分钟全量；`/agent/v1/info` 每 60 秒与每次重连：纪元变化 → 通知拉取模块暂停（MC-11），`jwksVersion` 变 → 刷新公钥集，`trustBundleVersion` 变 → 取 `/agent/v1/trust`，版本更旧 → 保持本地、报告 `TrustBundleRegressed`（§4.3）。重连顺序：先刷新公钥集与信任包，再拉取应用，最后才放行隧道请求（§6.1、§9.7）。

**Manager**：`leaderelection`（Lease `matr-system/matr-agent-leader`，15s/10s/2s）；当选后依次启动 enroller → reporter/puller → connector；落选即取消全部模块。`/readyz` 在“未当选”时也为就绪（单副本 + `Recreate`）。

**About API**（应当）：入网成功后写 ClusterProperty `cluster.clusterset.k8s.io`（`spec.value=<集群 ID>`）；已存在且值不同 → 不覆盖、上报 `aboutAPIConflict`（§4.1）；CRD 不存在时等 `system.about` 应用后再写。

测试：单元——入网状态机（每一步之后崩溃重启只产生一个 Enrollment）、钉扎（指纹不符不发令牌）、续期时点按 hub 时钟、过期与两种 403 的状态迁移、信任包版本回退；`hubclient` 对假网关（`httptest.NewUnstartedServer` + 平台 PKI）的 TLS：MITM 自签叶子加真根、agent 证书当服务端证书都失败。

---

### MC-11 agent 的拉取与应用（`internal/agent/pull`、`internal/agent/apply`）

**拉取**（`pull.Puller`，§6.1、§6.9）

- 在 `HubRESTConfig` 上建 controller-runtime 缓存，只含本命名空间的 BundleDeployment；ConfigMap 按名直接 GET。
- 每个 BundleDeployment：
  - `spec.class` 为 `Component`/`Extension` → `Held`，原因 `Unsupported`（v0.3.0）。
  - `spec.compatibility.agentContract > 1` → 跳过并报告。
  - 纪元（`sequence`,`id`）与本地不同 → 全部暂停，只比对不应用，`report.delivery.paused=true/EpochChanged`（`sequence` 变小另报 `EpochRegressed`）；v0.3.0 不提供放行流程（§8）。
  - 同 UID、同纪元、代数小于已应用 → `Held/GenerationRegressed`。
  - 带删除时间戳且有本终结器 → 按 `Delete` 清理本地清单里带本来源标记的对象（命名空间例外：停用不删），然后 merge patch 去掉终结器（带 `resourceVersion`）。
  - 本地清单有、hub 上不存在且没见过删除 → 孤儿，上报，不清理。
  - 取片、`content.Decode`、按类白名单校验种类（System：ClusterRole、ClusterRoleBinding、ValidatingAdmissionPolicy、ValidatingAdmissionPolicyBinding、CustomResourceDefinition；Tenant：Namespace、ClusterRole（名字须 `matr:role:` 前缀）、ClusterRoleBinding、RoleBinding、ResourceQuota、LimitRange、NetworkPolicy）→ 交应用器。
- 顺序：System → Tenant，类内按 `priority`；4 个工作者，同一 BundleDeployment 串行，同一企业空间的分片串行（§6.8）。
- 就绪门：重连后系统类与租户类全部处理完一轮之前，`endpoint` 对 `/k8s`、`/query` 返回 503 + `Retry-After: 2`（§6.9 第 4 步）；`/healthz` 不受门控。
- 状态：`/status` 子资源 merge patch：`observedGeneration`、`appliedGeneration`、`appliedEpoch`、`appliedDigest`、`phase`、条件 `Applied`/`Ready`/`Held`/`Conflict`、`summary`、`failures`、`namespaces`；总大小 ≤ 16 KiB（§6.3）。

**应用器**（`apply.Applier`，§6.5、§6.8）

- 客户端：`System` 用 `matr-applier-system` 的令牌，`Tenant` 用 `matr-applier-tenant` 的令牌（`tokens.Source` 由 `matr-agent` 经 TokenRequest 取，600 秒）。这些身份不发 impersonation 头（`hack/verify-identity-headers.sh` 的允许包清单不变）。
- 方式：server-side apply，`c.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(fm), client.ForceOwnership /*仅 System*/)`；字段管理者 `matr-agent/<BundleDeployment 名>`，租户分片按企业空间共用 `matr-agent/tenant.ws.<企业空间 UID>`；每个对象加标签 `delivery.matrspace.com/owner`。
- **先收窄后新增**：`Plan(applied, desired)` 产出两步：

| 种类 | 第一步（删除与收窄） | 第二步 |
|---|---|---|
| RoleBinding、ClusterRoleBinding | 删掉目标里没有的；`roleRef` 变了的删掉；`subjects` 写成新旧交集 | 新建与写全新 `subjects` |
| ClusterRole（`matr:role:*`、`matr:impersonator:*`） | 规则写成新旧交集（规范化后逐条比较） | 写新规则 |
| ResourceQuota、LimitRange | `hard` 每个键取 min(旧, 新)，缺键按 +∞；旧有新无的键保留 | 写新值 |
| NetworkPolicy | 新增的（隔离）在第一步建；删除与修改放第二步 | — |
| Namespace | 内容里删掉的：去掉平台下发的绑定与配额、标 `matrspace.com/state: disabled`、清归属标签（不删除）；带 `matrspace.com/deletion: Requested` 的 v0.3.0 报 `NamespaceDeletionUnsupported`（C24） | 新建 |
| ValidatingAdmissionPolicy(+Binding)、CRD | 删掉目标里没有的 | 建/改 |

  步内顺序：ClusterRole → Namespace → ResourceQuota/LimitRange/NetworkPolicy → RoleBinding → ClusterRoleBinding（§6.5）。第二步失败只重试第二步。
- **命名空间规则**（§6.5 表）：不存在 → 建，带内容给出的归属值；存在且归属值相同 → 应用；归属值不同或没有归属标签 → `Conflict`，不应用、不停用、不删除（导入标记 v0.6）；只管理 `matrspace.com/`、`pod-security.kubernetes.io/` 前缀的标签（server-side apply 的字段归属自然做到）。
- **本地清单**：`matr-agent-inventory-<n>`，JSON `{bundleDeployments: {<uid>: {name, class, epoch, generation, digest, fieldManager, objects: [{group,version,kind,namespace,name,uid}], content: <最近一版的 gzip 规范化内容，base64>}}}`，每片 ≤ 900 KiB。清理只针对清单里有、且带本来源标记的对象。
- **漂移修正**：每 10 分钟（±20% 抖动）按清单里的内容全量重放；断连超过 15 天后只朝收紧方向（不重建被删的 RoleBinding、ClusterRoleBinding，§6.9）。按标签 watch 的即时修正推迟（§8）。

测试：单元——`Plan` 的表驱动（每种类的交集/最小值、顺序）、命名空间规则表、清单分片；envtest（agent 应用器对一个空 apiserver）——两档之一（Full）下 `tenant.roles`/`tenant.cluster`/分片全部 `Applied`；已存在无归属的命名空间报冲突；删掉环境 → 停用不删；一次变更既删又加绑定时中间状态不宽于新旧任一版（在两步之间注入断点读状态）；护栏拒绝新 RoleBinding 时已删的绑定不复现。

---

### MC-12 成员侧 impersonation（`internal/agent/impersonation`）

- `Proxy`（已有）在 agent 里的组装：`ClusterID` = 证书里的 ID；`IsHub=false`；`Verifier = &jws.Verifier{Keys: hubstate.JWKS, Now: hubclock.Now}`；`Transports[console]` = `tokens.Source{Client: 本集群}`.`Transport(base, Identity{matr-system, matr-impersonator-console})`；`mcp` 只在 MCP 规格供给上限后加。
- `jws.KeySet` 新实现 `hubstate.JWKS`：未知 `kid` 触发一次刷新，每分钟至多 1 次（RFC 0001 §6.6 第 1 项）。
- **组求交集**（RFC 0001 §6.6 第 6 项、§10.4）：`Proxy` 增加 `Groups func(ch assertion.Channel) map[string]bool`，取自最近一次应用的 `system.impersonation` 内容（应用器导出 `AppliedImpersonationGroups`）；断言里不在清单内的组丢弃，记一条 Warning 审计日志（请求照常转发）。
- **能力探测**（RFC 0001 §9.3，新文件 `probe.go`）：启动时、与 apiserver 重连后、每 10 分钟：① 以 `matr-impersonator-console` 的令牌发 SelfSubjectAccessReview：`users` `impersonate:user-info`（`resourceName: matr:proxy`），以及 `selfsubjectreviews` 的 `impersonate-on:user-info:create`；② 以同一令牌、`Impersonate-User: matr:proxy`、`Impersonate-Group: matr:authenticated`、附加信息 `channel=console`、`credential=session`、`path=member`、`user=matr:user:matr-probe` 调 SelfSubjectReview，核对回显。判定表照 §9.3：①允许②成功 → `Available`；①允许②被拒 → `Unavailable`；①不允许 → `Misconfigured`。结果进 `ClusterReport`；`Unavailable`/`Misconfigured` 时代理直接 503（失败方向是关闭，决定 D-1）。运行期遇到 impersonation 本身的拒绝触发一次限流的重新探测。
- **自检**（RFC 0001 §9.2）：每 10 分钟以 SubjectAccessReview 查两个 impersonator 是否持有旧 `impersonate` 动词，持有即告警（v0.3.0 不停 MCP，因成员 MCP 写未开放）。

测试：单元——组求交集、探测判定表（假 apiserver 响应）、未知 `kid` 限流刷新、hub 时钟偏差下断言仍有效；kind e2e 见 MC-17。

---

### MC-13 agent 安装清单（`internal/agent/install`、`charts/matr-agent`、`cmd/matrctl/cluster.go`）

**渲染器**（唯一事实来源，`matrctl` 与集群控制器共用）

```go
type Params struct {
    HubURL, IngressFingerprint string
    JoinToken  string            // 空 = 不建 matr-agent-join（Helm 另给）
    Image      string            // registry/repository@sha256:… 或 :tag
    ImagePullSecrets []string
    PrivilegeProfile string      // v0.3.0 只接受 Full
    Version    string
}
func Render(p Params) ([]*unstructured.Unstructured, error)
```

产物（全部在 `matr-system`，命名空间带 `pod-security.kubernetes.io/enforce=restricted`）：

| 对象 | 内容（§7.1、§7.2 完整档） |
|---|---|
| ServiceAccount | `matr-agent`（唯一挂载令牌的）、`matr-impersonator-console`、`matr-impersonator-mcp`、`matr-applier-system`、`matr-applier-tenant`（后四个 `automountServiceAccountToken: false`） |
| Role/RoleBinding `matr-agent` | secrets、configmaps 全部动词（本命名空间）；`serviceaccounts/token` create，`resourceNames` = 上面四个；leases get/list/watch/create/update；events create/patch |
| ClusterRole/CRB `matr:agent:self` | namespaces get（`resourceNames: [kube-system]`）；nodes list；`about.k8s.io/clusterproperties` get/create/update/patch；`tokenreviews`、`subjectaccessreviews` create（只给指标端点，决定 H-5） |
| CRB `matr:applier-system` | → `cluster-admin` |
| ClusterRole `matr:agent:tenant-ceiling`（聚合）+ `matr:agent:tenant-ceiling:builtin`；CRB `matr:applier-tenant` | 照 RFC 0002 附录 B.9，`:builtin` 另加 C23 的只读规则；规则表由 `internal/rbac/ceiling.go` 生成到 chart 与渲染器，`verify-generate` 比对 |
| Secret `matr-agent-join` | `token`（给了才建） |
| Deployment `matr-agent` | `replicas: 1`、`strategy: Recreate`（§6.8）；参数 `--hub-address`、`--ingress-fingerprint`、`--enrollment-token-file=/etc/matrspace/enrollment/token`、`--privilege-profile=Full`、`--leader-elect=true`；`serviceAccountName: matr-agent`；沿用现有安全上下文与只读根文件系统 |

**chart**：按同一张表重写模板；值 `hub.address`（必填）、`hub.ingressFingerprint`（必填，`values.schema.json` 以 `^sha256:[0-9a-f]{64}$` 校验）、`enrollment.token`（建 Secret）或 `enrollment.tokenSecretName`；`privilegeProfile` 只允许 `Full`（`Restricted` → `fail "受限档在 v0.6 提供（RFC 0002 §7.2，§16 V-R6）"`）；删 `hub.caBundle`、`hub-ca-configmap.yaml`、`replicas`；`ci/*.yaml` 同步。**一致性检查** `hack/verify-agent-manifests.sh`：用同一组参数跑 `helm template` 与 `matrctl cluster join -o yaml`，经 `hack/tools/manifestdiff`（去掉 Helm 标签与注解后按 GVK/名排序比较）比对，接进 `ci-helm`。

**`matrctl cluster`**（替换占位）

```
matrctl cluster join --hub-url URL --ingress-fingerprint sha256:… (--token-file FILE | --token-stdin)
                     [--image REF] [--image-pull-secret NAME]... [-o yaml|json]
matrctl cluster recover --token-file FILE [--kubeconfig MEMBER_KUBECONFIG] [--namespace matr-system]
```

`join` 只渲染、不访问 hub（安装命令由网关给出，§4.2 第 3 步），默认镜像 `registry.matrspace.invalid/matrspace/matr-agent:<版本>`（与离线包的镜像名一致，决定 R-3）。`recover` 用成员集群管理员的 kubeconfig 把恢复令牌写进 `matr-agent-join`，并给 Deployment 打重启注解（§4.6 路径二第 2 步）。

测试：渲染器黄金文件；`Render` 拒绝 `Restricted`、非法指纹；`verify-agent-manifests.sh` 进 CI；`matrctl` 子命令单测（`cmd/matrctl/main_test.go` 扩写）。

---

### MC-14 自建集群自动注册（`internal/controllers/cluster/selfbuilt.go`、`internal/controllers/registration`）

依据 RFC 0002 §4.2“自建集群”、§8.3；RFC 0004 §4.6 第 1、4 步。

1. 启动时经 discovery 判断 `clusters.cluster.x-k8s.io` 与 `hostclusters.infrastructure.cluster.x-k8s.io/v1alpha1` 是否存在；不存在则不注册这部分控制器（每 5 分钟复查，出现后需重启 Manager——记为已知限制）。
2. watch `matr-capi-*` 命名空间里的 CAPI Cluster（unstructured，`cluster.x-k8s.io/v1beta2`）：名字须等于命名空间后缀；同名平台 Cluster 已存在且 `capiClusterRef.uid` 不同、或 `matr-cluster-<名>` 残留 → 在 CAPI Cluster 上写注解 `cluster.matrspace.com/registration-conflict=<原因>` 并发 Warning 事件，不注册；否则建平台 Cluster `{type: SelfBuilt, capiClusterRef{namespace,name,uid}, registration.approval: Automatic, agent.privilegeProfile: Full}`，分到 ID 后给 CAPI Cluster 打标签 `cluster.matrspace.com/id`。
3. `HostCluster`（同命名空间同名）的条件 `CNIReady=True` 且平台 Cluster 尚未 `Registered`（或注解 `cluster.matrspace.com/agent-installed-version` 与当前内核版本不同）：读 `matr-capi-<名>/<名>-kubeconfig` 的 `value` 得 rest.Config；控制器直接写一个 1 小时有效的 join 令牌 Secret；`install.Render(Params{HubURL: --hub-external-url, IngressFingerprint: 取自 matr-pki-public, Image: --agent-image, JoinToken})`；以字段管理者 `matr-cluster-controller` server-side apply 到新集群；写注解记录版本。v0.3.0 自建集群的 agent 升级就走这一步（`system.agent` 推迟，§8）。
4. 注册控制器批准前，经同一个 kubeconfig 读 `kube-system` 的 UID 与上报值核对（MC-05 第 6 步）。
5. 删除：入口只有删除 CAPI Cluster（RFC 0004 §4.6）。CAPI Cluster 进入删除 → 集群控制器删平台 Cluster（VAP 只放行控制器删 SelfBuilt），按 MC-04 删除流程，不等 agent。
6. 权限：`matr-controller-manager` 对 `<名>-kubeconfig` 的 get 由 **C 线的 `matrctl`** 在创建 `matr-capi-<名>` 时一并建 Role/RoleBinding `matr:cluster-controller:kubeconfig`（`resourceNames: [<名>-kubeconfig]`）——写进 C 线规格的接口约定；CAPI Cluster 的 get/list/watch/patch（标签与注解）、HostCluster 的 get/list/watch 进 `+kubebuilder:rbac`。

参数：`matr-controller-manager --hub-external-url=https://… --agent-image=<ref@digest>`（chart 从 `apiserver.externalURL` 与 `multicluster.agentImage` 传入）。

测试：envtest（装 CAPI Cluster 与 HostCluster 的最小 CRD，放 `testdata/crds`）——注册、冲突注解、标签回写、`CNIReady` 触发推送（假成员集群用第二个 envtest）、UID 不符拒绝；装机 e2e 见 §7.4。

---

### MC-15 控制台（`console/`，D 线合做）

- 集群列表：名字、类型、`phase`、条件徽标（`AgentConnected`、`TunnelReachable`、`ImpersonationReady`、`CertificateExpiring`）、版本、节点数、agent 版本、证书到期。
- “接入集群”向导：① 建 Cluster（名字 ≤50、显示名、标签、批准方式默认 Manual）经 `/apis`；② `POST /registration/v1/clusters/<名>/join-tokens`（CSRF 头），令牌只显示一次，给出 `matrctl` 与 Helm 两条命令与入口指纹；③ 等待 Enrollment：批准页并排显示上报事实（`kube-system` UID、版本、节点数、来源地址、agent 版本、上报档位）与 `spec.agent.privilegeProfile`，批准/拒绝写 `spec.decision`。
- 集群详情：条件表、身份记录（序列号、到期）、“吊销证书并要求重新入网”（写 `certificatesNotBefore=now`，二次确认）、“签发恢复令牌”。
- 中英文文案；Playwright 用例在 kind 环境跑（总体设计 10.2）。

---

### MC-16 hub 自己的下发走进程内应用器（应当，RFC 0002 §13.1）

`internal/controllers/hubagent`：在 `matr-controller-manager` 里复用 `internal/agent/pull` 与 `internal/agent/apply`，数据源换成本集群的 `matr-cluster-<hub 名>`（直接读写，不经 `/agent/v1/hub/`），身份为 hub 的 `matr-system` 里的 `matr-applier-system`、`matr-applier-tenant`（chart 建，令牌由 `matr-controller-manager` 取，RFC 0001 §9.1）。Hub 类型按受限档的编译规则渲染（不下发 `system.admin`，`tenant.cluster` 只读，环境命名空间里的成员 impersonator RoleBinding，§13.3 候选一）。项目控制器的 hub 分支随之改走分片。与 A 线跟进项 3 一起交付；赶不上时维持 alpha.1 的直写并记决定。

---

### MC-17 测试设施与 e2e 用例（`test/e2e`、`hack`、`Makefile`）

- `test/e2e/multicluster_test.go`（构建标签 `e2e`）与 `test/e2e/framework/`：会话登录（照 `hack/smoke-hub.sh` 的 `/login` 表单）、签 join token、渲染与应用 agent 清单、等条件、经网关的 kubectl 封装、member 节点上的断网（`docker exec … iptables`）。用例 E1–E19 见 §7.2。
- `Makefile`：`images` 增加带 `matrtesttime` 标签的 `matr-agent`、`matr-apiserver`、`matr-controller-manager` e2e 变体（`E2E_TIME_SCALE=1`）；`deploy-dev` 改为：hub 上 `matrctl pki init --kubeconfig …`，成员集群改用 `matrctl cluster join`（删 `--set-file hub.caBundle`）；新目标 `test-e2e-multicluster`。
- `hack/smoke-multicluster.sh`：人工冒烟（E1、E11、E12 的子集），也给实验室虚拟机用（§7.4 L1）。
- `hack/devpki` 退役，改用 `matrctl pki init`（入口证书的 SAN 仍取 hub 节点的 kind 地址）。
- CI：`.github/workflows/ci.yaml` 的 kind e2e job（alpha.1 留的 TODO）至少跑 E1、E7、E8、E11、E18。

---

## 6. 线格式汇总

| 名字 | 格式 |
|---|---|
| join/恢复令牌 | `mjt1.<集群名>.<10 位 [a-z0-9]>.<43 位 base64url>`；`mrt1.…` |
| 令牌哈希 | `sha256:<hex(sha256(密文))>` |
| SPKI 指纹 | `sha256:<hex(sha256(SubjectPublicKeyInfo DER))>`，64 位小写十六进制 |
| 证书身份 | URI SAN `matr:agent:<UUID>`、`matr:gateway`、`matr:host:<ID>`（与 RFC 0001 §3.1 主体名逐字相同） |
| 信任包 | `{"version":<int64>,"ingressAnchors":[PEM],"platformRoots":[PEM],"serverIntermediates":[PEM],"gatewayIntermediates":[PEM]}` |
| 入网请求 | `POST /agent/v1/enroll` `{"token","requestID","csr","facts":{"kubeSystemUID","kubernetesVersion","nodes","agentVersion","agentContract","privilegeProfile"}}` → 202 `{"enrollment","cluster"}` |
| 轮询签名 | `Matr-Enroll-Time: <ms>`；`Matr-Enroll-Signature: base64(ECDSA-SHA256("matr-enroll-poll\n"+name+"\n"+time))` |
| 续期证明 | `base64(ECDSA-SHA256("matr-renew\n"+hex(sha256(csrDER))+"\n"+enrollmentName))`，用当前证书私钥 |
| Enrollment 名 | `<集群>-initial-<h10>`、`<集群>-recovery-<h10>`：h10 = `hex(sha256(tokenID+"/"+requestID))[:10]`；`<集群>-renewal-<h10>`：`hex(sha256(clusterID+"/"+requestID))[:10]` |
| 机器端点拒绝 | 403 `{"reason": …}`，取值 `IdentityRemoved`、`CertificateRevoked`、`TokenInvalid`、`DuplicateSession`；链不过 401 |
| 时钟 | 请求头 `Matr-Time-T1: <ns>`；响应 `{"t1","t2","t3"}` |
| 断言 | 头 `Matr-Assertion`（已有）；`Audit-ID` = `jti`（候选 A，已有） |
| 隧道 | `wss://<入口>/agent/v1/tunnel`；会话内只拨 `tcp agent.invalid:443`；peer `wss://<pod>:8444/peer/v1/link`，协议 `<集群 ID>::tcp`、`matr-registry` |
| 生成内容 | ConfigMap `bdc-<20hex>`，`binaryData.content.json.gz` = gzip(规范化 JSON 数组) |

---

## 7. 测试计划

### 7.1 单元与 envtest（CI 的 `ci-go`，每个 PR）

各工作项下已列。另：身份划分的静态检查（RFC 0002 §7.1、§16“成员集群内的身份划分”）——新脚本 `hack/verify-agent-clients.sh` 用 `go list -deps` 确认 `internal/agent/impersonation`、`internal/agent/query` 不导入 `internal/agent/apply`，且只有 `internal/agent/apply` 引用 `matr-applier-*` 身份名；`hack/verify-identity-headers.sh` 的允许清单不扩大（只有 `internal/agent/impersonation` 与 `internal/gateway/hubproxy` 写身份头）；`go test -race ./internal/tunnel/...` 单列一个 CI 步骤（`-count=3`）。

### 7.2 kind 多集群 e2e（`test/e2e/multicluster_test.go`，构建标签 `e2e`；镜像带 `matrtesttime`，V=10 分钟）

环境：`make dev` 的 `matr-hub` + `matr-member-1` + `matr-member-2`（kind 节点 v1.37.0；另加 `KIND_NODE_IMAGE` 指向 1.36 的一轮）。成员经 docker 网络访问 `https://<hub 节点 IP>:30443`。新目标 `make test-e2e-multicluster`，`hack/smoke-multicluster.sh` 供人工跑。

| # | 用例（对应 RFC 0002 §16） | 通过条件 |
|---|---|---|
| E1 | §4.2 十步：建 Cluster → 经网关签 join token（会话登录）→ `matrctl cluster join` 的输出 `kubectl apply` 到 member-1 → 批准 | 批准前无证书、无 BundleDeployment `Applied`；批准后 5 分钟内 `phase=Connected`、系统类与租户类全部 `Applied`、About API 属性为集群 ID |
| E2 | 入网幂等：Enrollment 建出后、签发前删 agent Pod；轮询中切断出站（member 节点上 iptables 丢 30443） | 只有一个 Enrollment；无需新令牌 |
| E3 | 一次性：同一令牌、100 个请求 ID 并发打 `/agent/v1/enroll` | 恰好 1 个 `Issued`，其余 `Denied/TokenAlreadyUsed` |
| E4 | 钉扎：错指纹；在 member 与 hub 之间放一个 MITM（自签叶子 + 真根的信任包）；MITM 出示一张 agent 证书当服务端证书 | 三种都失败，hub 上没有 Enrollment（令牌没发出） |
| E5 | 签发模板：手工构造带 `DNS:evil` 的 CSR 走 `/agent/v1/enroll` | `Denied/CSRInvalid` |
| E6 | 续期（压缩时间）：第 5 分钟续期；续期响应前断网再恢复；用别的私钥签证明 | 前两种成功且只签一张；第三种 `ProofInvalid` |
| E7 | 吊销：`/clusters/member-1/api/v1/pods?watch=1` 打开时写 `certificatesNotBefore`；再删 Cluster | 10 秒内 watch 断开；重连 403 依次 `CertificateRevoked`、`IdentityRemoved`；agent 状态 `Deregistered`，成员集群对象未被清理 |
| E8 | 冒充（§16 第一行）：用 member-1 的证书经 `/agent/v1/hub/` 读写 `matr-cluster-member-2`；写 member-2 的 `ClusterReport`；建隧道时头里自报 member-2；复制 member-1 的身份 Secret 到 member-2 的 agent | 前两项 403；会话记在 member-1 名下；第二个会话 409 + 告警 |
| E9 | 两层 TLS：hub 节点上 `tcpdump` 抓网关↔agent 流量；用一张非 `matr:gateway` 的证书经隧道连内层 TLS | 抓包字节里没有 `Matr-Assertion` 与 `eyJ`（JWT 头）；握手失败 |
| E10 | 拨号错误分类与副本故障：agent 未连时请求；杀网关 Pod 20 次 | 503 + `Retry-After`；会话重新可用 P99 ≤ 30 秒（单副本时含进程重启） |
| E11 | 代理访问（第 6 条）：平台管理员与平台只读用户经控制台 API 与 `kubectl --server https://hub/clusters/member-1` 列 Pod、读 Secret、建 Deployment | 两条路径结果一致；只读用户读 Secret 与写都 403；`Audit-ID` 在网关审计与 member-1 审计里相同 |
| E12 | RBAC 下发（第 6 条）：建企业空间与项目，环境落在 member-1；A 线编译就绪时另绑项目成员 | member-1 上出现环境命名空间（归属标签、PSA baseline）与绑定；项目成员只在本环境可写；删环境 → 命名空间 `disabled`、绑定消失、命名空间与工作负载保留 |
| E13 | 应用语义：member-1 上预建同名、无归属标签的命名空间 | 分片 `Conflict`，不接管 |
| E14 | 先收窄后新增：让护栏拒绝一个新 RoleBinding，同一变更删掉另一个 | 删掉的不复现；中间状态不宽于新旧任一版 |
| E15 | 只认删除时间戳：强行去掉 BundleDeployment 终结器后删除；同纪元把代数改回旧值 | 成员对象不清理、出现在孤儿清单；`Held/GenerationRegressed` |
| E16 | 断连与重启：member-1 出站全断 1 小时，期间删 agent Pod；删一个已下发 RoleBinding | 已应用对象一个不少；10 分钟内被周期重放修回 |
| E17 | 能力探测：member-2 的 apiserver 以 `--feature-gates=ConstrainedImpersonation=false` 启动（kind 配置变体） | `ImpersonationReady=False/ConstrainedUnavailable`；`/clusters/member-2` 503；拉取与下发照常 |
| E18 | 单集群回归：`hack/smoke-hub.sh` 32 项；接入 member-1 后在 hub 上建新环境；删掉 member-1 | 32 项通过；新环境 `ClusterNotAcceptingEnvironments`，已有 hub 环境照常；删除后恢复 |
| E19 | `/clusters/<hub>` 拒绝：平台管理员经成员路径读 hub `kube-system` Secret、建 Pod | 全部拒绝（alpha.1 已有，回归） |

### 7.3 验证服务器（kind，长跑）

- 规模烟测（不是 V-R1/V-R4 的正式压测）：50 个 kind 成员（或 500 个原型 agent 模拟器 `spikes/03-tunnel/cmd/v03-agents` 改接真网关）连单副本网关 1 小时；记录网关每会话内存（§9.2 规模负载预算初值约 2 MiB/会话）与令牌请求 P99。结果写进验证记录，作为 V-R1、V-R4 的预备数据。

### 7.4 实验室虚拟机（`hack/lab`，发版前）

| 场景 | 步骤 | 通过条件 |
|---|---|---|
| L1 纳管（第 6 条） | `ubuntu2404-off1`：离线包 `install.sh` 装 hub；`debian13-1`（`matr-offline` 网络，同网段可达）：用离线包里的 kubeadm/containerd 手工起一个 1.36 单节点集群（F 线可加 `install.sh --kubernetes-only`），`ctr -n k8s.io images import images/matr-agent.tar`；控制台接入、批准 | 5 分钟内 `Connected`；E11、E12 的人工版通过；全程无外联（hub 与成员都无默认路由） |
| L2 断连与重启 | 断开 `debian13-1` 网卡 1 小时；重启两台虚拟机 | 恢复后 5 分钟内收敛，无销毁性变化 |
| L3 自建（第 1 条） | 依赖 C 线：hub + 3 台 `rocky9-*` 建高可用集群 | CAPI 集群就绪起 ≤ 10 分钟 `Connected`，系统类与租户类 `Applied`（§16） |
| L4 浏览器（V-R3 的最小形态） | Chrome、Firefox 在 macOS 上访问控制台（hub 入口请求客户端证书且带 CA 名单），本机有一张别的 CA 签的客户端证书 | 不弹选择框；完整矩阵（Windows 11、智能卡）仍待负责人提供环境 |

---

## 8. 推迟到 v0.6 / 1.0

| 事项 | 依据 | 去向 |
|---|---|---|
| 受限档与护栏 2、4、5、6、7、允许清单、本地开关 `matr-agent-local` | RFC 0002 §7.2、§16、§17 V-R6 | v0.6（B 线阶段二）；v0.3.0 chart 与注册控制器拒绝 `Restricted` |
| 受限续期（`RecoveryWindow`、`/agent/v1/recover`、网关读身份 Secret 的权限） | §4.6 路径一 | v0.6 |
| 中间 CA 换发、根 CA 更换、PKI 归档加密与外送、`matrctl pki rotate` | §4.7 | v0.6（与备份恢复一起） |
| 用户自带入口证书（入口锚 ≠ 平台根、双钉扎） | §4.3、§16 标“二” | v0.6 |
| cert-manager 签发入口证书、V-R8 | §4.3 | hub 引导规格（`matrctl hub install`）；否则 v0.6 |
| `Component`/`Extension` 两类、Helm 4 SDK、sigstore-go 本地验签、`matr-installer`、`matr-trust`、`spec.source.oci`/`helm`/`secretRefs`/`adopts`/`install` | §6.2–§6.4、§7.3 | 交第一个需要内置 Bundle 的规格（GPU/基础监控，出口第 4、7 条）；否则 v0.6 |
| 分批发布、修订记录、`Bundle` 控制器 | §6.2、§6.7 | v0.6 |
| 按标签 watch 的即时漂移修正 | §6.8 | v0.6 |
| `system.agent` 与纳管集群的平台升级、契约范围 >1 的处理 | §4.2 表、§6.1 | v0.6 |
| 纳管集群 `Cleanup` 删除（agent 清理平台内容、`system.registration` 删除即注销） | §8.3 | v0.6（v0.3.0 按 Orphan，文档写手工卸载） |
| 恢复围栏、`Recovery`、放行、`Adoption`、`IdentityUnknown`、`/registration/v1/adoptions`、接管时带 `spec.clusterID` 创建 | §12 | v0.6（阶段二出口第 2 条） |
| ClusterProfile 投影、`matrctl credential`、非交互流量分类与限额 | §8.4、§9.6 | v0.6 |
| 查询下推、`matr-agent-cache`、`system.cache` | §10 | 查询规格（v0.3.0 内，另一工作项）；否则 v0.6 |
| 支持包、`CollectionTask`、上传端点、`matr-agent-collector` | §14 | v0.6 |
| 网关多副本下的重新均衡 | §9.3 | A 线网关多副本落地时 |
| 主机 agent 端点 `/host/v1/*`、主机中间 CA 的使用 | §11 | C 线规格（中间 CA 已由 MC-02 生成） |
| 字节预算到达时“只下发收窄” | §5.5、§6.5 | 与 A 线编译、V-R5 一起 |
| 显式删除成员集群上的环境命名空间（`matrspace.com/deletion`）、导入已有命名空间（导入标记） | §6.5；RFC 0001 §10.5 第 4 条 | 随 A 线的入口交付，先解决 C24 |
| 租户分片的桶翻倍两阶段迁移 | §6.5 | v0.6（v0.3.0 只实现桶函数与翻倍判断） |
| V-R1、V-R3（完整矩阵）、V-R4、V-R5 正式压测；500 集群规模 | §17；总体设计第 9 节 | V-R* 阶段一原型期内补（负责人提供 V-R3 环境）；500 集群在阶段三 |
| exec/attach/端口转发经隧道 | RFC 0001 §6.9 | 终端规格（传输钩子已在 MC-08） |

---

## 9. 风险

| 风险 | 影响 | 对策 |
|---|---|---|
| V-R3 未测：共用 443 时浏览器因 `RequestClientCert` 弹证书选择框 | 控制台体验；最坏需改端口 | 带 `ClientCAs` 名单（§5.2）；L4 做最小验证；预留 `--machine-bind-address` 独立端口的退路（改总体设计 3.3 前先写决定） |
| Go 1.27 升级 | CI、lint、离线包构建链 | MC-00 单独先合；发版前在三台虚拟机复跑 alpha.1 的安装验证 |
| remotedialer 上游竞争（#269 等） | 进程崩溃或会话卡死 | 只用会话层，回归用例 `-race` 常驻 CI（验证 3 第二版） |
| NodePort/SNAT 抹掉来源地址 | 批准页的“来源地址”失真 | 文档写明；建议 `externalTrafficPolicy: Local` 或 VIP 直通 |
| 跨规格依赖（重新认证、RBAC 编译、NamespaceClaim、网关多副本、`CNIReady`、`matr-capi-*` 的 RoleBinding、成员集群取镜像） | 第 6 条“RBAC 编译”与第 1 条无法完整验收 | §3.2 的降级与决定记录；E12 拆成“载体”与“编译”两段验收 |
| 测试时间构建标签泄入发行物 | 证书有效期被压缩 | `verify-binaries` 检查符号；发行镜像构建不带该标签 |
| 生成内容与本地清单的大小 | Secret 1 MiB 上限 | 分片与 8 MiB 集群预算；V-R5 前以 2,000 命名空间的生成数据做单测 |
| impersonator 令牌不能绑定到代取它的 Pod（R-5 同样适用于成员集群） | 令牌泄漏后 10 分钟内可用 | 与 A 线同一跟进项；600 秒有效期 |

---

## 10. 实施顺序

1. MC-00（Go 1.27.3 与依赖）→ MC-01（类型）→ MC-02（PKI）、MC-03（准入与 RBAC）并行。
2. MC-04（集群控制器）→ MC-05（注册控制器）。
3. MC-06（机器面）与 MC-07（隧道移植）并行；MC-08 随后。
4. MC-09（下发内容）与 MC-10（agent 核心）并行；MC-11、MC-12 随后；MC-13 与 MC-10 同步定参数。
5. MC-15（控制台）在 MC-06 之后；MC-14（自建）等 C 线的 `CNIReady`；MC-16 与 A 线合做。
6. MC-17：E1–E19 随各项陆续加入；发版前 L1–L4。

关键路径：MC-00 → MC-02 → MC-05 → MC-06 → MC-07 → MC-10 → MC-11 → E1/E11/E12。
