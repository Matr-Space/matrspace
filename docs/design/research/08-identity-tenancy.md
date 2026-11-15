# 调研 08：身份、租户与授权

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核方式说明：本轮 WebSearch 配额已耗尽、WebFetch 持续报错，未能做关键词搜索，改为直接抓取约 50 个一手页面（kubernetes.io 文档与 releases、KEP kep.yaml、GitHub advisory / release feed / 源码与 README、MCP 规范、CNCF landscape.yml、厂商文档）逐条核对；原结论的版本号、日期、许可证、KEP 阶段和 CVE 细节绝大多数属实（Structured AuthN GA v1.34、VAP GA v1.30、MAP GA v1.36、Constrained Impersonation v1.36 beta 默认开启、MCP 2026-07-28、HNC 归档、fosite 停滞等均确认）。必须改的有四处：(1) CVE-2026-44945 的 GHSA 发布于 2026-07-31 而非 8 月，它证明的是“检查集群与执行集群必须一致、不能信任传入的 Impersonate-* 头”，并不能推出“把模拟放到 agent 就避免 hub 失守”，且 Rancher 文档写明每用户 SA 正是为规避“单一 SA 可模拟任意用户”的旧 CVE；(2) “Dex 和 zitadel/oidc 是仅有的 Go 选项”不成立，authelia.com/provider/oauth2（fosite 硬分叉，Apache-2.0，v0.4.3，2026-11-13）活跃且已支持 RFC 8707/9207、DCR 与 CIMD；(3) MCP 规范对 CIMD 和 iss 只是 SHOULD、预注册是第一优先级，MUST 的是 RFC 9728 与受众校验。另外删除了没有一手来源的 Rancher KB token 堆积与 KubeSphere 审计说法，补充了 OCM cluster-proxy 已在 apiserver-network-proxy 隧道上实现“成员侧认证 + impersonation”这一与本设计同构的先例，以及 vCluster 把 air-gapped 部署放在付费档这一与离线首发场景直接相关的事实。

## 论断核对

### 1. Structured Authentication Configuration 可以让集群信任多个 OIDC 签发方并动态重载

**结论：成立**

事实：官方文档标注 Stable since v1.34（首次可用 v1.29，KEP-3331 beta v1.30），配置文件可定义多个 JWT authenticator（issuer.url 必须唯一，源码校验上限 64 个），文件修改后 apiserver 自动重载；与 --oidc-* 参数并用会报错退出，egressSelectorType 字段自 v1.34 起为 beta（当前文档仍是 beta）。托管侧不一致：EKS 自 2026-08-24 起每集群最多 10 个 OIDC provider，OKD 直连外部 OIDC 目前只允许配置 1 个，AKS 的 structured authentication 在 Microsoft Learn 上仍标注 preview。

来源：
  - <https://kubernetes.io/docs/reference/access-authn-authz/authentication/>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/3331-structured-authentication-configuration/kep.yaml>
  - <https://github.com/kubernetes/kubernetes/blob/master/staging/src/k8s.io/apiserver/pkg/apis/apiserver/validation/validation.go>
  - <https://aws.amazon.com/about-aws/whats-new/2026/08/amazon-eks-multiple-oidc-providers/>
  - <https://docs.okd.io/latest/authentication/external-auth.html>
  - <https://learn.microsoft.com/en-us/azure/aks/external-identity-provider-authentication-overview>

### 2. ValidatingAdmissionPolicy 已 GA

**结论：成立**

事实：官方文档标注 Stable since Kubernetes v1.30。kubernetes.io/releases 显示维护中的分支是 1.35、1.36、1.37（1.34 的 EOL 为 2026-10-27，1.38 列为 upcoming），全部可用。

来源：
  - <https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/>
  - <https://kubernetes.io/releases/>

### 3. （问题 1）MutatingAdmissionPolicy 可作为 GA 能力使用

**结论：成立**

事实：KEP-3962 的 kep.yaml 为 implemented，alpha v1.32、beta v1.34、stable v1.36；官方文档标注 Stable since v1.36 且默认开启（文档 feature-state 写“首次可用 v1.30”，与 KEP 的 alpha v1.32 不一致，不影响结论）。推断：支持矩阵里的 1.35（EOL 2027-02-28）上它还不是 GA，不能作为必备依赖。

来源：
  - <https://kubernetes.io/docs/reference/access-authn-authz/mutating-admission-policy/>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-api-machinery/3962-mutating-admission-policies/kep.yaml>
  - <https://kubernetes.io/releases/>

### 4. （问题 1）Structured Authorization Configuration 已 GA，可串联多个授权 webhook

**结论：成立**

事实：Stable since v1.32（alpha 1.29、beta 1.30）；多 webhook、failurePolicy、CEL matchConditions（最多 64 条）只有配置文件方式才有，文件变更时及每 60 秒重载。限制：重载时不能增删 Node/RBAC authorizer，且不能与 --authorization-mode 并用（并用时 apiserver 启动报错退出）。

来源：
  - <https://kubernetes.io/docs/reference/access-authn-authz/authorization/>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/3221-structured-authorization-configuration/kep.yaml>

### 5. 通过 impersonation 代理访问成员集群是成熟做法（如 Rancher）

**结论：成立**

事实：Rancher 认证代理在每次调用上设置 impersonation 头，并在下游为每个用户建一个只能模拟该用户的 ServiceAccount（文档称“单一 SA 可模拟任意用户”曾是一个 CVE 的根源）；Karmada 源码 pkg/util/proxy/proxy.go 同样由 hub 侧设置 Impersonate-User/Group，并使用存在 hub Secret 里的 impersonator token。成熟不等于默认安全：CVE-2026-44945（GHSA-v584-7w32-jwpq，Critical 9.1，2026-07-31 发布）是 Rancher impersonation 中间件按 URL 里的集群做 SAR、却在 local 管理集群执行，并原样转发 Impersonate-* 头，默认 user 角色加一个自己导入的集群即可拿到全局管理权。修复版本 2.14.4、2.13.8、2.12.12、2.11.16，修法是 SAR 固定针对 local 集群、身份取自认证上下文而不是请求头。

来源：
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/about-rancher/architecture/communicating-with-downstream-clusters.html>
  - <https://github.com/rancher/rancher/security/advisories/GHSA-v584-7w32-jwpq>
  - <https://github.com/karmada-io/karmada/blob/master/pkg/util/proxy/proxy.go>

### 6. （隐含）K8s 的 impersonate 权限无法收窄，代理组件只能持有无约束的模拟权

**结论：已过时**

事实：KEP-5284 Constrained Impersonation 的 kep.yaml 为 alpha v1.35、beta v1.36、目标 stable v1.38，官方文档标注 Beta since v1.36 且默认开启；它新增 impersonate:user-info 与 impersonate-on:user-info:<verb> 等动词，要求同时具备“可模拟谁”和“模拟时可做什么”两类权限，检查不过才回退到旧 impersonate。KEP 把“controller 作为 deputy 代用户转发请求”列为用户故事，代价是多两次 SAR 检查（成功结果短时缓存），审计事件会带 authenticationMetadata.impersonationConstraint。

来源：
  - <https://kubernetes.io/docs/reference/access-authn-authz/user-impersonation/>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/5284-constrained-impersonation/kep.yaml>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/5284-constrained-impersonation/README.md>

### 7. “把平台角色编译成原生 RBAC + 每个租户一个 hub 命名空间”是可行的

**结论：成立**

事实：Rancher 文档称单一资源类型超过约 6 万对象后常出现性能问题且通常是 RoleBinding，给出最小估算式 32C+U+2UaC+8P+5Pa 并建议把权限绑定到组；SIG-Scalability 的阈值是每集群 10000 个命名空间。Capsule 文档明确写 Kubernetes RBAC 没有 ACL 过滤的 list API，RBAC 文档也说明用 resourceNames 限制 list/watch 时客户端必须带 metadata.name 字段选择器。推断：方案可行，但租户数和绑定数要有容量预算，“只看自己的命名空间”必须由网关实现。

来源：
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/installation-and-upgrade/best-practices/tuning-rancher-at-scale.html>
  - <https://github.com/kubernetes/community/blob/master/sig-scalability/configs-and-limits/thresholds.md>
  - <https://kubernetes.io/docs/reference/access-authn-authz/rbac/>
  - <https://projectcapsule.dev/docs/proxy/>

### 8. （隐含）网关 MCP 端点可以直接复用平台 OIDC 登录完成授权

**结论：不成立**

事实：MCP 2026-07-28（当前 latest）写明授权对实现是 OPTIONAL，但一旦采用：MCP server MUST 实现 RFC 9728 并 MUST 校验 token 是签发给自己的（RFC 8707），客户端 MUST 带 resource 参数；授权服务器对 Client ID Metadata Documents 和 RFC 9207 iss 参数只是 SHOULD，预注册是规范列出的第一优先级注册方式，动态客户端注册已 deprecated。Dex master 的 discovery 结构里没有 registration_endpoint 和 CIMD 标志，zitadel/oidc 的特性表也没有客户端注册；Dex 是否支持 resource 参数本次未能核实。推断：把登录用的 ID token 直接当 MCP access token 不满足受众校验，不补授权面就只能支持预注册的 MCP 客户端。

来源：
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization>
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/client-registration>
  - <https://modelcontextprotocol.io/specification/2026-07-28/changelog>
  - <https://github.com/dexidp/dex/blob/master/server/discovery/discovery.go>
  - <https://github.com/zitadel/oidc>

### 9. （隐含）ory/fosite 是可长期依赖的独立嵌入库

**结论：已过时**

事实：ory/fosite 独立仓库最后一个 tag 是 v0.49.0（2024-12-12），master 最后提交在 2025-07-03，仓库未标记归档；ory/hydra master 下有 fosite/ 目录（无独立 go.mod，提交持续到 2026-07-22），Hydra 的 go.mod 不再引用 github.com/ory/fosite，Pinniped（v0.48.0，2026-11-13）仍钉在 2025-07-03 的伪版本。另有活跃的硬分叉 authelia/oauth2-provider（模块 authelia.com/provider/oauth2，Apache-2.0，v0.4.3，2026-11-13）。推断：fosite 已并入 Hydra 单仓、独立库事实上冻结，但没有找到 Ory 的官方公告。

来源：
  - <https://github.com/ory/fosite/releases>
  - <https://github.com/ory/fosite/commits/master>
  - <https://github.com/ory/hydra/tree/master/fosite>
  - <https://github.com/ory/hydra/blob/master/go.mod>
  - <https://github.com/vmware/pinniped/blob/main/go.mod>
  - <https://github.com/authelia/oauth2-provider>

### 10. （隐含）HNC 可用于层级命名空间租户

**结论：已过时**

事实：仓库在 kubernetes-retired/hierarchical-namespaces，页面标注 2025-04-17 被归档为只读，最后版本是 v1.1.0（2023-06-23）。

来源：
  - <https://github.com/kubernetes-retired/hierarchical-namespaces>
  - <https://github.com/kubernetes-retired/hierarchical-namespaces/releases>

### 11. （问题 4）vCluster 的开源许可没有变化

**结论：成立**

事实：loft-sh/vcluster 的 LICENSE 仍是 Apache-2.0，最新稳定版 v0.37.7（2026-11-10，另有 v0.38.0-rc.2），官方文档写明 OSS 不需要 license，也不需要连接 Platform。但内嵌 etcd、Private Nodes、自定义资源同步等属于 Free 档（需连 vCluster Platform 做 license 校验），air-gapped 部署、外部数据库、审计日志等属付费档；Helm chart 默认镜像是 vcluster-pro，OSS 镜像把这些功能编译掉。它在 CNCF landscape.yml 里没有 project 字段，不是 CNCF 项目。

来源：
  - <https://github.com/loft-sh/vcluster/blob/main/LICENSE>
  - <https://github.com/loft-sh/vcluster/releases>
  - <https://www.vcluster.com/docs/vcluster/introduction/oss-vs-free>
  - <https://github.com/cncf/landscape/blob/master/landscape.yml>

### 12. （隐含）内置 OIDC 的用户、会话、令牌状态可以全部存 CRD，不引入外部数据库

**结论：成立**

事实：Dex 官方支持 Kubernetes CRD 存储，文档说可免外部数据库，但“可能不适合大量用户”；Rancher 文档给出单类型约 6 万对象的经验阈值。推断：中小规模成立，但会话和刷新令牌是高频写对象（Dex v2.46.0 又新增了 Auth Session、UserIdentity 等实体），需要 GC 和数量上限，审计日志不应走同一路径。

来源：
  - <https://dexidp.io/docs/configuration/storage/>
  - <https://github.com/dexidp/dex/releases/tag/v2.46.0>
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/installation-and-upgrade/best-practices/tuning-rancher-at-scale.html>

## 生态现状

- **Kubernetes 原生认证、授权、准入能力** — Structured AuthN GA v1.34，Structured AuthZ GA v1.32，VAP GA v1.30，MAP GA v1.36，Authorize with Selectors GA v1.34（均由 kep.yaml 与官方文档双重确认）。kubernetes.io/releases 显示最新为 1.37.1（2026-09-15），在支持期的是 1.35（EOL 2027-02-28）、1.36、1.37，1.38 列为 upcoming。
  - 与本设计的关系：首发矩阵内所有受支持版本都能用结构化认证/授权和 VAP，可作为“直连模式”和租户护栏的基础。MAP 只能在 1.36 及以上依赖。
  - <https://kubernetes.io/releases/>
  - <https://kubernetes.io/docs/reference/access-authn-authz/authentication/>
  - <https://kubernetes.io/docs/reference/access-authn-authz/authorization/>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/4601-authorize-with-selectors/kep.yaml>
- **KEP-5284 Constrained Impersonation 与 KEP-5681 Conditional Authorization** — 5284：kep.yaml 为 stage beta，alpha v1.35、beta v1.36（默认开启）、目标 stable v1.38，disable-supported 为 true。5681：kep.yaml 为 implementable，alpha 目标 v1.38（v1.38 尚未发布）。
  - 与本设计的关系：5284 就是“代用户转发”场景的官方收窄手段，应当采用；但 beta 期间集群管理员可以关闭该特性门控，agent 需要探测并回退。5681 目前不能依赖。
  - <https://kubernetes.io/docs/reference/access-authn-authz/user-impersonation/>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/5284-constrained-impersonation/kep.yaml>
  - <https://github.com/kubernetes/enhancements/blob/master/keps/sig-auth/5681-conditional-authorization/kep.yaml>
- **Rancher 认证代理 + impersonation（教训）** — 仍是默认访问路径（最新 v2.15.3，2026-10-29），每个用户在每个下游集群有 SA、token Secret、ClusterRole、ClusterRoleBinding 各一个；2026-07-31 发布 CVE-2026-44945（Critical 9.1）。另提供 Authorized Cluster Endpoint 直连（kube-api-auth 组件，适用于 Rancher 创建或注册的 RKE2/K3s 集群，EKS 等托管集群不可用），文档给的理由是 Rancher 宕机时仍可访问和减少跨地域延迟。
  - 与本设计的关系：三条教训：授权检查与执行必须针对同一集群；被模拟身份要取自认证上下文，不能信任客户端传入的 Impersonate-* 头；每用户 SA 是有意的安全设计（文档称单一 SA 可模拟任意用户曾是 CVE 根源），代价是每用户每集群 4 个对象。
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/about-rancher/architecture/communicating-with-downstream-clusters.html>
  - <https://github.com/rancher/rancher/security/advisories/GHSA-v584-7w32-jwpq>
  - <https://github.com/rancher/rancher/releases>
- **OCM cluster-proxy 与 Karmada（成员侧 / hub 侧 impersonation 的两种先例）** — OCM（CNCF Incubating，landscape.yml 记录 2026-11-04 晋级）的 cluster-proxy v0.13.0（2026-10-07）基于 apiserver-network-proxy 隧道，其 service-proxy 运行在被管集群侧：依次尝试本集群 TokenReview、hub TokenReview、外部 OIDC ID token 校验，通过后用自身 SA 模拟对应的用户名和组，并默认保留 system: 前缀防止映射到 system:masters。Karmada（CNCF Graduated，2026-09-03；v1.19.1，2026-10-31）则由 hub 侧聚合 API 设置 Impersonate 头，impersonator token 存在 hub 的 Secret 里。
  - 与本设计的关系：OCM 的做法与本设计“konnectivity 反向隧道 + 成员侧 agent”几乎同构，是“模拟动作留在成员集群”的现成参照，可评估直接复用或对照其威胁模型。Karmada 与 Rancher 代表 hub 持有模拟凭据的另一条路线。
  - <https://github.com/open-cluster-management-io/cluster-proxy/blob/main/README.md>
  - <https://github.com/open-cluster-management-io/cluster-proxy/blob/main/pkg/serviceproxy/readme.md>
  - <https://github.com/open-cluster-management-io/cluster-proxy/releases>
  - <https://github.com/karmada-io/karmada/blob/master/pkg/util/proxy/proxy.go>
  - <https://github.com/cncf/landscape/blob/master/landscape.yml>
- **Dex（dexidp/dex）** — Apache-2.0，CNCF Sandbox（2020-06-25 接受），最新 v2.46.1（2026-10-21）；v2.46.0（2026-10-07）新增 client credentials、Auth Sessions、TOTP、WebAuthn、Kerberos、CEL、RP-initiated logout。
  - 与本设计的关系：Go 实现并支持 CRD 存储，最贴合“内核不依赖外部数据库”。缺口：上游连接器表没有钉钉、企业微信、飞书，SAML 连接器被标注为无人维护且可能存在认证绕过，master 的 discovery 结构不含客户端注册或 CIMD 字段。
  - <https://github.com/dexidp/dex/releases>
  - <https://github.com/dexidp/dex/releases/tag/v2.46.0>
  - <https://github.com/dexidp/dex/blob/master/README.md>
  - <https://github.com/dexidp/dex/blob/master/server/discovery/discovery.go>
  - <https://dexidp.io/docs/configuration/storage/>
  - <https://github.com/cncf/landscape/blob/master/landscape.yml>
- **可嵌入的 Go OP / 授权服务器库：zitadel/oidc、authelia/oauth2-provider、ory/fosite** — zitadel/oidc：Apache-2.0，v3.52.0（2026-11-10），同时提供 OP 和 RP，支持 PKCE、Token Exchange、Device Authorization、Back-Channel Logout，特性表无客户端注册。authelia/oauth2-provider（authelia.com/provider/oauth2）：Apache-2.0，fosite 硬分叉，v0.4.3（2026-11-13），README 标注支持 RFC 8707、RFC 9207、RFC 7591、CIMD draft-03（需显式开启）、DPoP、PAR、Token Exchange，不含 RFC 9728。ory/fosite 独立仓库停在 v0.49.0（2024-12-12），代码在 ory/hydra 模块内继续；Zitadel 服务端本体是 AGPL-3.0（v4.20.3，2026-11-13）。
  - 与本设计的关系：如果要把 OP 编进网关进程，候选是 zitadel/oidc 与 authelia 的框架，后者对 MCP 所需的 RFC 覆盖更全，但仍是 0.x 且只官方支持最新的 Go 小版本。两者的存储、登录 UI、上游连接器都要自己实现。
  - <https://github.com/zitadel/oidc>
  - <https://github.com/zitadel/oidc/releases>
  - <https://github.com/authelia/oauth2-provider>
  - <https://github.com/zitadel/zitadel/blob/main/LICENSE>
  - <https://github.com/ory/fosite/releases>
  - <https://github.com/ory/hydra/tree/master/fosite>
- **Keycloak / authentik / Casdoor（独立 IdP）** — Keycloak：Apache-2.0，CNCF Incubating（2023-04-10），26.8.2（2026-11-09）。authentik：核心 MIT、authentik/enterprise 目录另行许可，2026.8.5（2026-10-21）。Casdoor：Apache-2.0，v4.27.1（2026-11-10），Go + Beego + XORM，必须外接 XORM 支持的数据库（MySQL、PostgreSQL、SQLite 等）。
  - 与本设计的关系：三者都要独立进程和数据库，不适合嵌入内核，只宜作为可对接的外部 IdP（Keycloak 是 Java、authentik 是 Python 属于既有认识，本次未核对）。Casdoor 文档列有钉钉、企业微信、Lark（飞书）的登录 provider 和组织 syncer，README 已把 MCP gateway、A2A 列为功能。
  - <https://github.com/keycloak/keycloak/releases>
  - <https://github.com/goauthentik/authentik/blob/main/LICENSE>
  - <https://github.com/goauthentik/authentik/releases>
  - <https://github.com/casdoor/casdoor>
  - <https://casdoor.ai/docs/basic/server-installation>
  - <https://casdoor.ai/docs/provider/oauth/overview/>
  - <https://casdoor.ai/docs/syncer/overview/>
  - <https://github.com/cncf/landscape/blob/master/landscape.yml>
- **命名空间租户与“过滤列表层”：Capsule + capsule-proxy、Rancher Steve、OpenShift project；HNC 已归档** — Capsule：Apache-2.0，CNCF Sandbox（2022-12-13 接受），v0.15.2（2026-10-26），capsule-proxy v0.15.3（2026-10-25）专门过滤租户对集群级资源的 list。Rancher Steve 用 SQLite 缓存资源并把请求转成用户可访问的分区（命名空间或资源名）；OKD 的 project 列表按授权策略只返回用户可见的项目。HNC 于 2025-04-17 归档，最后版本 v1.1.0（2023-06-23）。
  - 与本设计的关系：三家都在原生 RBAC 之上另加了一个会过滤的列表 API，说明这一层省不掉，设计里的网关应承担同样的职责。Capsule 是“命名空间即租户 + 原生 RBAC”路线里仍然活跃的参照实现，HNC 不应再作为依赖。
  - <https://github.com/projectcapsule/capsule/releases>
  - <https://github.com/projectcapsule/capsule-proxy/releases>
  - <https://projectcapsule.dev/docs/proxy/>
  - <https://github.com/rancher/steve>
  - <https://docs.okd.io/latest/applications/projects/working-with-projects.html>
  - <https://github.com/kubernetes-retired/hierarchical-namespaces>
  - <https://github.com/cncf/landscape/blob/master/landscape.yml>
- **vCluster / Kamaji / k0smotron（控制面级隔离）** — vCluster：Apache-2.0 未变，v0.37.7（2026-11-10），内嵌 etcd 与 Private Nodes 在 Free 档、air-gapped 部署在付费档。Kamaji：Apache-2.0，README 写明基于 kubeadm 并有 Cluster API control-plane provider，最新 26.11.3-edge（2026-11-09，文档称 edge 每月发布、实际 feed 近似每周），自 2024-07 起稳定版制品只按订阅提供。k0smotron：Apache-2.0，v2.3.1（2026-10-29，另有 1.x 线 v1.10.11，2026-11-04），所属的 k0s 是 CNCF Sandbox（2025-01-19）。
  - 与本设计的关系：硬隔离租户需要这一层。推断：与设计的 kubeadm + Cluster API 路线契合度是 Kamaji 高于 vCluster OSS 高于 k0smotron（k0s 体系），但 Kamaji 只有 edge 版的开源通道与 LTS 承诺有张力，vCluster 的离线部署又在付费档。
  - <https://github.com/loft-sh/vcluster/releases>
  - <https://www.vcluster.com/docs/vcluster/introduction/oss-vs-free>
  - <https://github.com/clastix/kamaji/releases>
  - <https://github.com/clastix/kamaji/blob/master/README.md>
  - <https://kamaji.clastix.io/reference/versioning/>
  - <https://github.com/k0sproject/k0smotron/releases>
  - <https://github.com/k0sproject/k0smotron/blob/main/LICENSE>
  - <https://github.com/cncf/landscape/blob/master/landscape.yml>
- **平台级审计** — Rancher：API Audit Log（AUDIT_LEVEL 0 至 3，Helm 安装时由 rancher-audit-log sidecar 输出到 stdout，AuditPolicy auditlog.cattle.io/v1 做脱敏和过滤），下游集群的 API 审计有单独的开启文档。K8s audit.k8s.io/v1 事件同时记录 user 和 impersonatedUser，另有 authenticationMetadata.impersonationConstraint（仅在使用 constrained impersonation 时设置）。
  - 与本设计的关系：通行做法是“平台 API 审计 + 各集群 apiserver 审计”两层，用同一身份关联。Rancher 曾因审计日志泄露敏感信息出过 CVE-2024-58269（GHSA-mw39-9qc2-f7mg，Moderate 4.3，2025-10-24 发布，v2.12.3 修复），所以脱敏策略要内建。
  - <https://documentation.suse.com/cloudnative/rancher-manager/latest/en/observability/logging/enable-api-audit-log.html>
  - <https://kubernetes.io/docs/reference/config-api/apiserver-audit.v1/>
  - <https://kubernetes.io/docs/reference/access-authn-authz/user-impersonation/>
  - <https://github.com/advisories/GHSA-mw39-9qc2-f7mg>

## 建议

1. **（把握：高）** 把三条硬性约束写进网关与 agent 的设计并加回归测试：一律丢弃外部传入的 Impersonate-* 头；被模拟身份只取自已认证的请求上下文；授权判定（SAR）与请求执行必须针对同一个集群，专门测试“URL 路径里的集群不等于实际执行集群”的情况。MCP 工具调用路径同样适用。
   - 理由：这三点正是 CVE-2026-44945（GHSA 2026-07-31，Critical 9.1）的根因和官方修法：SAR 打在 URL 指定的下游集群、请求却在 local 集群执行，且 Impersonate-* 头被原样转发。本设计的网关和 MCP 端点都“以用户身份 impersonate 执行”，结构上与出问题的中间件同类。
2. **（把握：中）** 把模拟动作放到成员集群 agent（参照 OCM cluster-proxy 的 service-proxy）：agent 校验 hub 签发的、受众绑定到本集群的短时断言后用自身 SA 模拟。K8s 1.36 及以上只授予 impersonate:user-info 与 impersonate-on:user-info:<verb> 并在启动时探测特性门控；1.35（2027-02-28 EOL）回退到带 resourceNames 的旧 impersonate 或直接不支持；被模拟的用户名和组统一加平台前缀，拒绝 system: 前缀、节点和 ServiceAccount。
   - 理由：事实：OCM 已在 apiserver-network-proxy 隧道上实现成员侧认证加模拟；Constrained Impersonation 在 v1.36 beta 默认开启且先于旧权限检查，1.35 上仍是 alpha。推断与风险：hub 被攻破后仍可签出任意平台身份的断言，损失上限由 agent 的模拟 RBAC 决定，并非原结论所说的“避免全域失守”；Rancher 文档指出单一 SA 可模拟任意用户曾是 CVE 根源，所以 1.35 回退档需要威胁建模和 PoC。
3. **（把握：中）** 增加“直连模式”：对平台自建的 kubeadm 集群，由 infrastructure provider 在每个控制面节点下发 --authentication-config（不得与 --oidc-* 并用），让成员 apiserver 直接信任 hub 签发方（issuer.discoveryURL 指向成员可达地址），kubectl 可不经网关访问。纳管的托管集群不默认开启。
   - 理由：Structured AuthN 在 1.35 至 1.37 均为 GA 且可热重载，可以替代 Rancher ACE 那种额外的 kube-api-auth 组件，并消除网关作为数据面单点和跨地域延迟。托管侧能力不一：EKS 最多 10 个、OKD 只允许 1 个、AKS 仍是 preview，GKE 未查到。
4. **（把握：高）** 内置 OIDC 在 ADR 里三选一并做 PoC：捆绑 Dex（独立 Deployment + CRD 存储），或在网关内用 zitadel/oidc，或用 authelia.com/provider/oauth2 自实现授权服务器。明确排除 ory/fosite 独立库和 Zitadel 服务端，Keycloak、authentik、Casdoor 只作为外部 IdP 对接；钉钉、企业微信、飞书的登录与组织同步做成平台自有的连接器扩展，不要假设 Dex 上游会提供。
   - 理由：事实：fosite 独立仓库自 2025-07-03 无提交，Zitadel 本体是 AGPL-3.0，与“全部 Apache-2.0”的商业模式冲突；Dex 上游连接器表没有这三家国内 IM，Casdoor 有但必须外接数据库。原结论“Dex 和 zitadel/oidc 是仅有选项”不成立：authelia 的框架同为 Apache-2.0、Go、活跃，且自带 CIMD、DCR、RFC 8707/9207，但它是 0.x，API 稳定性需要评估。
5. **（把握：高）** 为 MCP 端点单独设计 OAuth 2.1 授权面：网关作为资源服务器暴露 RFC 9728 元数据并校验 access token 的受众是自己（RFC 8707），这两项按规范 MUST 处理。授权服务器侧把预注册客户端作为首发路径，把 Client ID Metadata Documents 与 RFC 9207 iss 参数列为应支持项，不新做动态客户端注册；禁止把登录用的 ID token 当作 MCP access token。
   - 理由：MCP 2026-07-28 规范：server MUST 实现 RFC 9728 并校验受众，client MUST 带 resource 参数；CIMD 与 iss 是 SHOULD，DCR 已 deprecated，客户端注册优先级为预注册、CIMD、DCR。Dex master 的 discovery 与 zitadel/oidc 特性表都没有客户端注册或 CIMD，authelia.com/provider/oauth2 的 README 标注已支持 CIMD draft-03、RFC 8707、RFC 9207。
6. **（把握：高）** RBAC 编译器加三条约束：只绑定到组；用聚合 ClusterRole，每个（租户角色 × 命名空间）至多一个 RoleBinding；为每个集群设绑定数预算并压测。“只看自己的命名空间/集群级资源”由网关的过滤 API 提供，文档写明 kubectl 直连时不保证。
   - 理由：RBAC 没有 ACL 过滤的 list（Capsule 文档原话），Rancher Steve、OpenShift project、capsule-proxy 都另建了过滤层。RoleBinding 数量随集群、用户、项目线性增长，是 Rancher 文档记录的主要规模瓶颈（单类型约 6 万对象，官方建议绑定到组）。
7. **（把握：中）** 租户模型明确分两档：软隔离用命名空间 + 编译出的 RBAC + VAP 护栏（MAP 只在 1.36 及以上启用），并评估直接复用 Capsule 而不是重写；硬隔离用托管控制面，优先对 Kamaji（kubeadm 系，有 Cluster API control-plane provider）做 PoC。设计文档里删除对 HNC 的任何依赖，也不要依赖 vCluster 的 Free 或付费档功能。
   - 理由：HNC 已于 2025-04-17 归档；vCluster 的内嵌 etcd、Private Nodes 在 Free 档，air-gapped 部署在付费档，与离线首发场景直接冲突。Kamaji 是 Apache-2.0，但自 2024-07 起稳定版制品只按订阅提供、开源侧只有 edge 版，需要确认能否支撑认证发行版/LTS 承诺。
8. **（把握：中）** 审计改为网关产出结构化审计流（主体、租户、集群、动词、资源、MCP 工具调用 ID、决策），经 OTel 写入 VictoriaLogs，不落 CRD，并内建可配置脱敏。通过 Impersonate-Extra-* 把原始身份和请求 ID 带到成员集群，自建集群默认下发 audit policy；会话和刷新令牌若存 CRD，要有 GC 和对象数上限。
   - 理由：K8s 审计事件同时含 user、impersonatedUser 和（使用 constrained impersonation 时）impersonationConstraint，可与网关审计关联；Rancher 的 CVE-2024-58269 说明审计日志本身会泄露敏感信息。审计是高写入数据，与“状态全部存 CRD”冲突，Dex 文档也提示 CRD 存储不适合大量用户；用 Impersonate-Extra-* 传递关联 ID 是我的推断，需要 PoC 验证。

## 未决问题

- 本轮复核未能执行任何关键词搜索（WebSearch 配额已被耗尽，WebFetch 报错），只能直接抓取已知的一手页面；因此“是否存在我没想到的替代项目或更新的公告”这一类遗漏检查做得不充分，建议后续补一轮搜索。
- v1.38 在 kubernetes.io/releases 上仍列为 upcoming：KEP-5284 能否如期在 v1.38 GA、KEP-5681 是否进入 alpha，需要发布后再核对。
- Dex 是否支持 RFC 8707 resource 参数、是否计划支持 Client ID Metadata Documents，以及其 server 包能否作为库稳定嵌入，本次没有找到一手说明。
- authelia.com/provider/oauth2 仍是 0.x 且只官方支持最新 Go 小版本：其存储接口能否用 CRD 实现、API 破坏性变更频率是否可接受，需要 PoC。
- 成员侧 agent 用单一 SA 做模拟，与 Rancher“每用户一个 SA”的取舍相反：在 1.35（无 Constrained Impersonation beta）上的风险是否可接受，或干脆把最低支持版本定为 1.36，需要威胁建模后决定。
- Rancher KB 000021553（impersonation token 堆积）的官方页面跳转到需要脚本的支持站点，无法读取，相关说法已删除；Rancher 是否计划改用 Constrained Impersonation 也没有查到。
- GKE 对 Structured Authentication 的支持情况没有查到；OpenShift 的结论取自 OKD 文档，未核对 Red Hat 官方文档。
- 本设计自身的租户数和绑定数上限需要压测确定；Rancher 的 6 万对象是其经验值，不是通用上限。
- Kamaji 能否满足 kubeadm + 原地升级 + 离线装机的全部要求，以及只有 edge 版的开源通道能否被 LTS/认证发行版覆盖，需要 PoC。
- fosite 并入 Hydra 单仓是根据两个仓库的提交和 go.mod 状态推断的，没有找到 Ory 的官方公告。
