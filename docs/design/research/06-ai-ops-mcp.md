# 调研 06：AI 运维与 MCP

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核结论：原结论的主干成立（MCP 2026-07-28 无状态化与弃用 DCR、Go SDK v1.8.0、K8s 受限 impersonation v1.36 Beta、kubernetes-mcp-server v0.1.3、kagent v1.0.1、A2A 入 AAIF、两起事故均在一手页面核实），三条 high 建议的事实前提都站得住。主要改动有四处：kagent v1 硬依赖 PostgreSQL 和 Agent Substrate，"与状态全在 CRD 一致"的说法不成立，相关建议已改写；Go SDK 的 Stateless 模式下无法对旧版客户端做 elicitation、受限 impersonation 会回退到旧 impersonate 动词，这两点已补进 high 建议；原"按用户裁剪 tools/list 是否合规"的未决问题已由规范原文解决（允许）；另修正了 KServe 日期、Ollama 版本、Anthropic 数字、PocketOS 日期，并用 Red Hat 一手博客替换了 OpenShift 5 的二手来源。方法说明：本轮 WebSearch 配额在第 1 次搜索后即被共享上限用尽，未达到 8 次搜索的要求，其余核实改为直接打开约 40 个一手页面（规范原文、GitHub releases / tags / README / values、KEP、CNCF 项目页、官方博客），未使用搜索引擎绕行。

## 论断核对

### 1. MCP 可以用 streamable HTTP + OAuth 做远程服务端，并且有官方 Go SDK

**结论：成立**

查到：versioning 页写明现行（Current）版本为 2026-07-28，授权基于 OAuth 2.1 草案 + RFC 9728 / 8707 / 9207，旧 HTTP+SSE 传输列为 Deprecated。官方 Go SDK v1.8.0（2026-09-14）为最新稳定版，SDK 页列为 Tier 1，v1.7.0（2026-07-28）起完整支持新规范，文档提供 auth.RequireBearerToken 与 ProtectedResourceMetadataHandler。

来源：
  - <https://modelcontextprotocol.io/specification/versioning.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/changelog.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization.md>
  - <https://github.com/modelcontextprotocol/go-sdk/releases>
  - <https://raw.githubusercontent.com/modelcontextprotocol/go-sdk/main/docs/protocol.md>
  - <https://modelcontextprotocol.io/docs/sdk.md>

### 2. 工具调用以用户身份 impersonate 执行，是可行的安全模型

**结论：成立**

查到：规范写明 MCP server 访问上游 API 时 MUST NOT 透传从客户端收到的令牌，且 MUST 校验令牌是专门签发给自己的；kubernetes-mcp-server 文档写明各类开关不改变所用身份的集群权限。OWASP Top 10 for Agentic Applications 于 2025-12-09 发布（ASI03 条目原文本次未在一手页面逐字核对）。推断：网关用自身凭据 impersonate 满足"不透传"，但 agent 继承用户全部权限并不充分，需叠加收窄、审批和审计。

来源：
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/security-considerations.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization.md>
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/docs/configuration.md>
  - <https://genai.owasp.org/resource/owasp-top-10-for-agentic-applications-for-2026/>

### 3. （隐含）网关内建 MCP 端点按有状态会话实现（initialize 握手 + Mcp-Session-Id）

**结论：已过时**

查到：2026-07-28 删除了 initialize 握手、协议级会话与 Mcp-Session-Id、SSE 断点续传和 ping，新增服务端必须实现的 server/discover，服务端要输入改用 MRTR（resultType: input_required）。Go SDK 的 Streamable HTTP 只有在 Stateless=true 时才接受 2026-07-28 请求，否则客户端降级协商到 2025-11-25；并且 Stateless 模式下服务端无法向客户端发起请求。Roots、Sampling、Logging 已弃用，最早在 2027-07-28 及之后发布的修订中移除。

来源：
  - <https://modelcontextprotocol.io/specification/2026-07-28/changelog.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/deprecated.md>
  - <https://github.com/modelcontextprotocol/go-sdk/releases/tag/v1.7.0>
  - <https://raw.githubusercontent.com/modelcontextprotocol/go-sdk/main/docs/protocol.md>

### 4. （隐含）MCP 端点可直接复用平台现有 OIDC 登录：同一令牌、靠动态客户端注册（DCR）接入各类 MCP 客户端

**结论：已过时**

查到：客户端 MUST 在授权和令牌请求里带 resource 参数（RFC 8707），服务端 MUST 校验受众；2026-07-28 把 DCR 列为 Deprecated（最早 2027-07-28 后移除），注册优先级为 预注册 > CIMD > DCR > 手工输入。Keycloak 文档（当前版本 26.8.2）把 CIMD 和 RFC 8707 都标为 Experimental，需分别用 --features=cimd 和 resource-indicators 开启。推断：离线环境里授权服务器取不到公网上的 CIMD 文档，只能靠预注册或 DCR 兜底。

来源：
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/client-registration.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/security-considerations.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/deprecated.md>
  - <https://www.keycloak.org/securing-apps/mcp-authz-server>

### 5. （隐含）Kubernetes impersonation 是全有或全无，无法只授权 agent 做部分动作

**结论：已过时**

查到：KEP-5284 Constrained Impersonation 在 v1.35 Alpha、v1.36 Beta 且默认开启、目标 v1.38 Stable；权限拆为 impersonate:user-info（可限定用户、组、UID、extra 字段）和 impersonate-on:user-info:<verb> 两层。受限检查失败时 API server 会回退检查旧的 impersonate 动词，审计事件带 authenticationMetadata.impersonationConstraint 字段。当前最新小版本为 v1.37（维护分支 1.37 / 1.36 / 1.35）。

来源：
  - <https://kubernetes.io/docs/reference/access-authn-authz/user-impersonation/>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-auth/5284-constrained-impersonation/kep.yaml>
  - <https://kubernetes.io/releases/>

### 6. （隐含）Kubernetes MCP 工具集没有成熟的可复用实现，需要在网关里自研

**结论：已过时**

查到：containers/kubernetes-mcp-server v0.1.3（2026-11-13，Apache-2.0，Go 原生不包 kubectl，go.mod 依赖官方 go-sdk v1.8.0）提供 12 个 toolset（默认 core + config）以及 read_only / disable_destructive / denied_resources / confirmation_rules。集群认证为 passthrough（带 bearer token 时默认，可接 rfc8693 / keycloak-v1 / entra-obo 令牌交换）或 kubeconfig / in-cluster 自身身份，文档里没有 impersonation 模式；集群发现支持 kubeconfig / in-cluster / kcp 和自定义 provider。openshift/openshift-mcp-server 是它的 fork，Red Hat 于 2026-05-05 宣布进入 Technology Preview。

来源：
  - <https://github.com/containers/kubernetes-mcp-server/releases>
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/README.md>
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/docs/configuration.md>
  - <https://github.com/openshift/openshift-mcp-server>
  - <https://www.redhat.com/en/blog/model-context-protocol-server-red-hat-openshift-now-available-technology-preview>

### 7. （隐含）在 MCP 层隐藏工具或开只读开关就能构成安全边界

**结论：不成立**

查到：kubernetes-mcp-server 文档明确 read_only、toolsets、denied_resources、confirmation_rules 和 SSAR 预检都是 best-effort 护栏，且客户端无法确认时 confirmation_fallback 默认为 allow。Flux159/mcp-server-kubernetes（包 kubectl 的实现）公告页列出："展示层过滤、执行层未强制"的工具访问控制绕过（2026-05-17）、flag 注入致 bearer token 外泄（2026-05-22、2026-08-28，另有 2026-09-04 的不完整修复公告）。CVE-2026-39884（2026-04-14 公布）是其 port_forward 工具的参数注入。

来源：
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/docs/configuration.md>
  - <https://github.com/Flux159/mcp-server-kubernetes/security/advisories>
  - <https://cveawg.mitre.org/api/cve/CVE-2026-39884>

### 8. （隐含）把所有工具定义直接暴露给模型即可，工具数量不是问题

**结论：不成立**

查到：Anthropic（2025-11-24）称 5 个 server / 58 个工具约占 55K token，50+ 工具全量加载约 77K，改用 Tool Search 后约 8.7K（降 85%），Opus 4.5 的 MCP 评测准确率从 79.5% 升到 88.1%。Cloudflare（2026-02-20）用 search() + execute() 两个工具把 2500+ 端点的 API 从约 117 万 token 压到约 1000。MCP 2026-07-28 规定 tools/list SHOULD 保持确定顺序，并要求结果带 ttlMs / cacheScope。

来源：
  - <https://www.anthropic.com/engineering/advanced-tool-use>
  - <https://blog.cloudflare.com/code-mode-mcp/>
  - <https://modelcontextprotocol.io/specification/2026-07-28/changelog.md>

### 9. （隐含）AI 运维助手没有成熟的开源实现可复用，需要自研 agent 框架

**结论：已过时**

查到：kagent v1.0.0（2026-11-09）/ v1.0.1（2026-11-12），CNCF Sandbox（2025-05-22 接受），支持按工具 requireApproval 并已迁移到 A2A v1.0；但 v1 架构硬依赖 PostgreSQL（会话、任务、历史）和 Agent Substrate（gVisor，或需 KVM 节点的 microVM 沙箱），CRD 仍是 api.kagent.dev/v1alpha3。HolmesGPT 0.46.0（2026-11-04，CNCF Sandbox 2025-10-08，Apache-2.0）README 称只读访问并遵循 RBAC；k8sgpt v0.4.41（2026-10-21，CNCF Sandbox 2023-12-19）。推断：不必自研框架，但 kagent 的集成成本明显高于原结论所述。

来源：
  - <https://github.com/kagent-dev/kagent/releases/tag/v1.0.0>
  - <https://github.com/kagent-dev/kagent/blob/main/README.md>
  - <https://github.com/kagent-dev/kagent/blob/main/docs/architecture/README.md>
  - <https://raw.githubusercontent.com/kagent-dev/kagent/v1.0.1/helm/kagent/values.yaml>
  - <https://kagent.dev/docs/kagent/examples/human-in-the-loop>
  - <https://www.cncf.io/projects/kagent/>
  - <https://github.com/HolmesGPT/holmesgpt>
  - <https://www.cncf.io/projects/holmesgpt/>
  - <https://github.com/k8sgpt-ai/k8sgpt/releases>

### 10. （隐含）A2A 仍是单一厂商主导的早期协议，可以不考虑

**结论：已过时**

查到：A2A v1.0.0（2026-03-12）、v1.0.1（2026-05-28），v1.1.0-rc 标签提交于 2026-10-29；2026-08-17 作为托管项目加入 AAIF，官方称 150+ 组织支持；ACP 于 2025-08-29 宣布并入 A2A。kagent v1.0.0 发行说明含"A2A: Migrate to v1.0 across all integration surfaces"和"feat(mcp): discover and invoke agents"。

来源：
  - <https://github.com/a2aproject/A2A/releases>
  - <https://github.com/a2aproject/A2A/tags>
  - <https://aaif.io/blog/a2a-joins-aaif>
  - <https://lfaidata.foundation/communityblog/2025/08/29/acp-joins-forces-with-a2a-under-the-linux-foundations-lf-ai-data/>
  - <https://github.com/kagent-dev/kagent/releases/tag/v1.0.0>

### 11. （隐含）离线 / 私有化环境下可以自托管模型并支持工具调用

**结论：成立**

查到：vLLM 文档提供 --enable-auto-tool-choice + --tool-call-parser 的 OpenAI 兼容工具调用；KServe v0.21.0（2026-09-25）的 LLMInferenceService 文档称构建于 llm-d（v1.0.0，2026-10-20，CNCF Sandbox 2026-03-12 接受）之上，API 仍为 v1alpha。Gateway API Inference Extension v1.6.2（2026-09-17）、Ollama 稳定版 v0.40.16（2026-11-09）、LocalAI v4.12.1（2026-10-23）都在活跃发布，OCI 镜像卷（KEP-4639）在 v1.36 Stable。哪些开源权重模型在多步运维工具调用上足够可靠，没有查到可信基准。

来源：
  - <https://docs.vllm.ai/en/latest/features/tool_calling.html>
  - <https://github.com/kserve/kserve/releases/tag/v0.21.0>
  - <https://kserve.github.io/website/docs/model-serving/generative-inference/llmisvc/llmisvc-overview>
  - <https://github.com/llm-d/llm-d/releases>
  - <https://www.cncf.io/projects/llm-d/>
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/releases>
  - <https://github.com/ollama/ollama/releases>
  - <https://github.com/mudler/LocalAI/releases>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-node/4639-oci-volume-source/kep.yaml>

### 12. （补充，原列为未决问题）2026-07-28 下按用户权限裁剪 tools/list 仍然合规

**结论：成立**

查到：规范写明 tools/list 的结果 MUST NOT 随连接或同一连接上的其他请求而变化，但 MAY 随请求携带的授权变化（原文举例：只返回调用者 scope 允许的工具），理由是凭据属于逐请求输入而非连接状态。cacheScope（public / private）控制共享中间层能否缓存该结果。推断：按用户 RBAC 裁剪工具列表时应返回 cacheScope=private。

来源：
  - <https://modelcontextprotocol.io/specification/2026-07-28/server/tools.md>
  - <https://modelcontextprotocol.io/specification/2026-07-28/changelog.md>

## 生态现状

- **MCP 规范 2026-07-28 与授权模型** — 现行版本（Current），上一版为 2025-11-25；无状态核心、server/discover、MRTR、subscriptions/listen、扩展框架、标准请求头 Mcp-Method / Mcp-Name；授权为 OAuth 2.1 + RFC 9728 / 8707 / 9207，DCR 弃用改 CIMD。ext-auth 仓库里 Enterprise-Managed Authorization 与 OAuth Client Credentials 两个扩展均为 Stable。MCP 于 2025-12-09 随 AAIF 成立捐入 Linux Foundation。
  - 与本设计的关系：网关 MCP 端点必须按这一版设计，否则一发布就落后一代。企业 IdP 统一管控（ID-JAG）和无人值守 agent（client credentials）都有现成扩展可对齐；标准请求头让网关不解析请求体也能按方法和工具名做审计与限流（后半句为推断）。
  - <https://modelcontextprotocol.io/specification/2026-07-28/changelog.md>
  - <https://modelcontextprotocol.io/specification/versioning.md>
  - <https://github.com/modelcontextprotocol/ext-auth>
  - <https://www.linuxfoundation.org/press/linux-foundation-announces-the-formation-of-the-agentic-ai-foundation>
- **官方 Go SDK（modelcontextprotocol/go-sdk）** — v1.8.0（2026-09-14）为最新稳定版；v1.7.0（2026-07-28）起完整支持新规范，并保留对 2025-11-25 及更早版本的协商；SDK 页列为 Tier 1。提供 RequireBearerToken 中间件、ProtectedResourceMetadataHandler、企业托管授权 extauth.EnterpriseHandler（SEP-990）。
  - 与本设计的关系：Go 网关可直接采用，不需要第三方 SDK。新协议只在 Stateless=true 下启用，而该模式下服务端不能向客户端发起请求，旧版客户端因此收不到 elicitation 确认。
  - <https://github.com/modelcontextprotocol/go-sdk/releases>
  - <https://github.com/modelcontextprotocol/go-sdk/releases/tag/v1.7.0>
  - <https://raw.githubusercontent.com/modelcontextprotocol/go-sdk/main/docs/protocol.md>
  - <https://modelcontextprotocol.io/docs/sdk.md>
- **containers/kubernetes-mcp-server** — v0.1.3（2026-11-13），Apache-2.0；v0.1.0 于 2026-10-29 才发布，近一个月约每周一版、此前约每月一版，仍是 0.x。Go 原生、基于官方 go-sdk v1.8.0，12 个 toolset（config、core、helm、kcp、kiali、kubevirt、netobserv、observability/*、tekton），默认只开 core + config，带 SSAR 预检、schema 校验、基于 elicitation 的确认规则和 OTel。
  - 与本设计的关系：工具层最值得复用的上游，openshift-mcp-server 即其 fork。它的集群认证只有令牌透传 / 令牌交换或自身 kubeconfig 身份，需要通过自定义 cluster provider 接入本平台的隧道与 impersonation；作为 0.x 库依赖要锁版本并预期接口变动。
  - <https://github.com/containers/kubernetes-mcp-server/releases>
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/README.md>
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/docs/configuration.md>
  - <https://github.com/openshift/openshift-mcp-server>
- **kagent（含 kmcp、agentgateway）** — kagent v1.0.1（2026-11-12），CNCF Sandbox；v1 架构为 Controller + PostgreSQL（连接串为必填）+ Agent Substrate（gVisor 或 microVM 沙箱）+ agent runtime，Agent / Harness 等配置是 v1alpha3 CRD，Session 不是 Kubernetes 资源。支持按工具 requireApproval、A2A v1.0、OTel 追踪，Helm values 提供统一镜像仓库的离线镜像开关；kmcp v0.4.0（2026-09-17）、agentgateway v1.7.0（2026-10-27，Linux Foundation 项目，Apache-2.0）。
  - 与本设计的关系：可作为可选的 agent 运行时扩展，但它自带数据库和沙箱基座，只有以扩展形式存在时才不违背"内核不依赖外部数据库"。v1.0 发布不足一周且相对 0.x 重构很大，离线裸机场景要先做 PoC 再决定是否作为官方扩展。
  - <https://github.com/kagent-dev/kagent/releases>
  - <https://github.com/kagent-dev/kagent/blob/main/README.md>
  - <https://github.com/kagent-dev/kagent/blob/main/docs/architecture/README.md>
  - <https://raw.githubusercontent.com/kagent-dev/kagent/v1.0.1/helm/kagent/values.yaml>
  - <https://www.cncf.io/projects/kagent/>
  - <https://github.com/kagent-dev/kmcp/releases>
  - <https://github.com/agentgateway/agentgateway>
- **HolmesGPT / k8sgpt / kubectl-ai** — HolmesGPT 0.46.0（2026-11-04）：CNCF Sandbox、Apache-2.0，README 称只读访问并遵循 RBAC，有 24/7 Operator 模式和大量数据源集成。k8sgpt v0.4.41（2026-10-21）：CNCF Sandbox（后端与 MCP 细节本次未重新核对）。kubectl-ai v0.0.31（2026-03-27）之后没有新 release，main 分支最近一次提交在 2026-07-15。
  - 与本设计的关系：HolmesGPT 适合做根因诊断引擎，依赖轻，适合作为首个助手扩展；k8sgpt 适合做规则化巡检。kubectl-ai 活跃度偏低，不宜作为依赖。
  - <https://github.com/HolmesGPT/holmesgpt/releases>
  - <https://github.com/HolmesGPT/holmesgpt>
  - <https://www.cncf.io/projects/holmesgpt/>
  - <https://github.com/k8sgpt-ai/k8sgpt/releases>
  - <https://www.cncf.io/projects/k8sgpt/>
  - <https://github.com/GoogleCloudPlatform/kubectl-ai/releases>
  - <https://github.com/GoogleCloudPlatform/kubectl-ai/commits/main/>
- **竞品内置助手：Rancher Liz、Headlamp AI Assistant、OpenShift Lightspeed** — Rancher：rancher-ai-agent / rancher-ai-mcp 开源（Apache-2.0），稳定标签 v1.1.1、v1.2.0-alpha 标签更新到 2026-11-11，文档版本 1.1.0；MCP server 从请求头取 Rancher 用户令牌，文档列有 Read Only 模式、用户确认、Ollama 与离线安装。Headlamp ai-assistant 0.5.0-alpha（2026-11-09），MCP 仅桌面版可用。OpenShift 5（2026-11-09 GA）：Lightspeed 的辅助排障和升级风险分析为 GA，自主排障与 agentic updates 为 Technology Preview，所有变更须人工批准。
  - 与本设计的关系：三家都选了"以当前用户权限执行 + 只读默认 + 人工确认"的路线，印证设计方向。OpenShift 的 agentic run（先汇总预检和阻塞项成计划、人审后才执行升级）可直接借鉴到本平台的原地升级流程；三者都与各自平台强绑定，不能直接复用。
  - <https://github.com/rancher/rancher-ai-mcp>
  - <https://github.com/rancher/rancher-ai-agent/tags>
  - <https://documentation.suse.com/cloudnative/rancher-ai/latest/en/introduction.html>
  - <https://headlamp.dev/docs/latest/learn/mcp-support>
  - <https://github.com/headlamp-k8s/plugins/releases>
  - <https://www.redhat.com/en/blog/intelligent-red-hat-openshift-5>
- **上下文膨胀的应对实践** — 三类做法并存：按 toolset 分组并默认只开少量（kubernetes-mcp-server 默认 core + config，并提供 server_instructions 配合客户端 Tool Search）；客户端侧工具搜索 / 延迟加载（Anthropic，2025-11-24）；代码执行模式（Cloudflare Code Mode，2026-02-20，search + execute 两个工具）。MCP 官方 Skills 扩展（SEP-2640，Final）可把多步流程说明随服务端分发，但文档注明 SDK 与宿主支持仍在实现中。
  - 与本设计的关系：本平台是扩展框架，每个扩展都可能贡献工具，膨胀风险比单体产品更大。"通用资源工具 + 可搜索目录"比"每个 CRD 一个工具"更可持续（推断）。
  - <https://github.com/containers/kubernetes-mcp-server/blob/main/docs/configuration.md>
  - <https://www.anthropic.com/engineering/advanced-tool-use>
  - <https://blog.cloudflare.com/code-mode-mcp/>
  - <https://modelcontextprotocol.io/extensions/skills/overview.md>
- **安全护栏实践与事故教训** — 事故：PocketOS（事发于周五 2026-04-24，The Register 04-27 报道），编码 agent 找到一枚本用于管理域名但可做任意操作的令牌，9 秒内一次 API 调用删掉生产卷和同卷备份；AWS Kiro（2025-12 发生，2026-02-20 报道），agent 决定"删除并重建环境"致约 13 小时中断，Amazon 归因于访问控制配置错误。实践：只读默认、破坏性工具单独开关、逐工具审批、dry-run / SSAR 预检、OTel 追踪。Kubernetes 侧有受限 impersonation（v1.36 Beta）、kube-agentic-networking v0.2.0（2026-09-01，MCP 工具级授权 + SPIFFE 身份）、agent-sandbox v1.0.11（2026-11-12）。
  - 与本设计的关系：两起事故的共同点是 agent 拿到了超出任务所需的凭据，且不可逆操作没有执行路径之外的审批（归纳为推断）。本平台管的是集群生命周期，删集群、原地升级、drain 节点的破坏力更大。
  - <https://www.theregister.com/2026/04/27/cursoropus_agent_snuffs_out_pocketos/>
  - <https://www.theregister.com/2026/02/20/amazon_denies_kiro_agentic_ai_behind_outage/>
  - <https://github.com/kubernetes-sigs/kube-agentic-networking>
  - <https://github.com/kubernetes-sigs/kube-agentic-networking/releases>
  - <https://github.com/kubernetes-sigs/agent-sandbox/releases>
  - <https://github.com/Flux159/mcp-server-kubernetes/security/advisories>
- **A2A 协议** — v1.0.0（2026-03-12）为首个 1.0 版本，带一批破坏性变更，把协议定义与传输绑定分离、新增 tasks/list、更新 OAuth 流程；v1.0.1（2026-05-28），v1.1.0-rc 标签（2026-10-29）。2026-08-17 加入 AAIF，官方称 150+ 组织支持；kagent 与 agentgateway 均支持。
  - 与本设计的关系：已是 agent 间互通的主流开放标准，值得预留。预留点应是"助手可被外部 agent 发现和委派"，由 agent 运行时扩展承担，而不是内核协议栈（推断）。
  - <https://github.com/a2aproject/A2A/releases/tag/v1.0.0>
  - <https://github.com/a2aproject/A2A/tags>
  - <https://aaif.io/blog/a2a-joins-aaif>
  - <https://github.com/kagent-dev/kagent/releases/tag/v1.0.0>
- **私有化 / 离线模型服务** — 推理栈：vLLM v0.33.0（2026-11-08，v0.34.0 处于 rc3）、KServe v0.21.0（2026-09-25，LLMInferenceService 仍为 v1alpha）+ llm-d v1.0.0（2026-10-20）、Gateway API Inference Extension v1.6.2（2026-09-17）。轻量方案：Ollama v0.40.16（2026-11-09，v0.40.17 仅有 rc0）、LocalAI v4.12.1（2026-10-23）。权重分发：OCI 镜像卷 v1.36 Stable、ModelPack（CNCF Sandbox，2025-05-13 接受）。
  - 与本设计的关系：与设计里的 AI 算力套件（KServe）、OCI 制品 + cosign、Gateway API 中心三条线重合。助手只需面向 OpenAI 兼容端点，模型服务本身可以是平台自己的一个扩展（推断）。
  - <https://github.com/vllm-project/vllm/tags>
  - <https://github.com/kserve/kserve/releases/tag/v0.21.0>
  - <https://github.com/llm-d/llm-d/releases>
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/releases>
  - <https://github.com/ollama/ollama/releases>
  - <https://github.com/mudler/LocalAI/releases>
  - <https://www.cncf.io/projects/modelpack/>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-node/4639-oci-volume-source/kep.yaml>

## 建议

1. **（把握：高）** 网关 MCP 端点按 2026-07-28 无状态模型实现：Go SDK ≥ v1.7 且 Stateless=true，实现 server/discover，跨调用状态用显式句柄或 CRD 保存，并保留对 2025-11-25 客户端的协商兼容。不采用已弃用的 Roots / Sampling / Logging 和旧 HTTP+SSE。对协商到旧版本的客户端，凡需人工确认的写操作一律拒绝或转带外审批。
   - 理由：现行规范已删除握手和会话，Go SDK 在有状态模式下只会协商到旧版本。Go SDK 文档写明 Stateless 模式下服务端无法向客户端发起请求，所以旧版客户端走不了 elicitation，确认只能靠新版 MRTR。无状态也适配网关多副本和反向隧道（推断）。
2. **（把握：中）** 把"网关做 OIDC 认证"细化为"网关是 OAuth 2.1 资源服务器"：发布 RFC 9728 元数据，只接受受众绑定到 MCP 端点的访问令牌，不接受控制台会话令牌或 id_token。客户端注册以预注册为主、DCR 兜底、CIMD 可选，并在网关内置一个薄的授权服务器门面来补齐客户 IdP 缺的能力。
   - 理由：规范强制受众校验并把 DCR 列为 Deprecated，预注册在规范的优先级里排第一。Keycloak 对 CIMD 和 RFC 8707 仍是实验特性，离线环境又取不到公网 CIMD 文档（推断），不自带门面就会在每个客户的 IdP 上各踩一遍坑。
3. **（把握：高）** impersonation 从"全权代表用户"改为"用户权限 ∩ agent 策略"：MCP / agent 路径使用与控制台路径不同的 impersonator 身份，在 1.36+ 集群上只授予 impersonate:user-info 加 impersonate-on:user-info:<verb>，不得同时持有旧的 impersonate 动词，并在 Impersonate-Extra 里带上 agent、会话、工具标识。无人值守的 agent 改用独立 ServiceAccount 身份。低于 1.36 或关闭该 Beta 特性的集群要另有收窄方案（如成员集群 agent 侧代理加策略）。
   - 理由：受限 impersonation 在 v1.36 Beta 且默认开启、目标 v1.38 Stable，但 API server 在受限检查失败时会回退到旧 impersonate，两条路径共用身份会让收窄失效。带 extra 字段后审计日志和准入策略能区分"人做的"和"AI 代做的"，而持有 impersonate 权限的凭据本身是全舰队级高危资产（这两点为推断）。
4. **（把握：中）** Kubernetes 工具层不自研：以库或上游贡献的方式复用 containers/kubernetes-mcp-server 的 toolset，用自定义 cluster provider 替换集群发现（接本平台隧道 + ClusterProfile），并把集群认证改为 impersonation。锁定上游版本并保留一层适配，禁止任何工具通过拼接 kubectl / helm 命令行实现。
   - 理由：该项目 Go 原生、Apache-2.0、基于官方 Go SDK，护栏配置齐全，7 人团队重写是重复投入。但它 2026-10-29 才到 v0.1.0，文档里没有 impersonation 模式，provider 接口能否按请求注入身份尚未核实。包 kubectl 的同类实现在 2026 年连续出现 flag 注入导致令牌外泄的公告。
5. **（把握：高）** 护栏分层并写进设计：默认只读；写操作先做 server-side dry-run 并展示 diff，再经 MRTR 人工确认，客户端不支持确认时默认拒绝。强制点放在执行层（RBAC + 按 impersonation extra 匹配的 ValidatingAdmissionPolicy）。删集群、原地升级、drain、删 PV / 命名空间等不可逆操作走 agent 执行路径之外的审批 CRD，升级类操作先生成可审阅的计划再执行。
   - 理由：上游文档自己写明工具隐藏和确认只是 best-effort，kubernetes-mcp-server 的 confirmation_fallback 默认是 allow。PocketOS 与 Kiro 两起事故都涉及凭据过宽且破坏性操作无额外审批；OpenShift 5 的 agentic updates 也采用"先出计划、人审后执行"。
6. **（把握：中）** 在扩展规范里为 MCP 工具设预算：内核只暴露少量通用工具（资源 get / list / apply、日志、事件）加一个工具目录搜索，扩展贡献的工具按 toolset 分组、默认不加载、带命名空间前缀和 server instructions。tools/list 按调用者授权裁剪并返回 cacheScope=private，保持确定顺序并带 ttlMs。代码执行模式留作二期，届时配合 agent-sandbox。
   - 理由：Anthropic 的数据是 58 个工具约占 55K token，延迟加载后准确率明显提升，而扩展框架下工具数会随扩展数增长。规范明确允许 tools/list 随请求授权变化，但不得随连接变化。
7. **（把握：中）** AI 运维助手不进内核、不自研 agent 框架：内核只提供 MCP 端点、审批、审计和模型接入配置。首个官方助手扩展用 HolmesGPT 做只读诊断；kagent 作为可选的重型扩展，先在离线裸机环境做 PoC（PostgreSQL、Agent Substrate、gVisor 能否随离线制品交付）再决定是否官方支持。A2A 只做预留，由运行时扩展对外发布 Agent Card，内核 v1 不实现 A2A 协议栈。
   - 理由：kagent v1.0 发布不足一周，硬依赖 PostgreSQL 和 Substrate，CRD 仍是 v1alpha3，直接绑定会给离线装机增加明显的交付面。HolmesGPT 只读、Apache-2.0、依赖轻，更适合 7 人团队先落地。
8. **（把握：中）** 助手只依赖一个可配置的 OpenAI 兼容端点，不绑定任何云厂商；离线制品包提供可选的模型服务扩展（GPU 用 vLLM / KServe LLMInferenceService，小规模用 Ollama），权重按 OCI 制品分发并 cosign 签名。建立一套工具调用评测集来认证"受支持模型"，模型不达标时助手自动降级为只读诊断；没有模型时平台其余功能必须完全可用。
   - 理由：首发场景是离线裸机，不能假设能访问公有模型 API；上游推理栈和 OCI 镜像卷（v1.36 Stable）已就绪，与现有 OCI + cosign 设计一致，但 LLMInferenceService 仍是 v1alpha。开源权重模型的多步工具调用可靠性没有查到可信数据，必须自己测并留降级路径。

## 未决问题

- 平台打算内置或对接哪种 IdP（Dex、Keycloak 还是客户自有）？Dex 对 RFC 8707、DCR、CIMD 的支持情况本次仍未查到；Keycloak 26.8 两项都还是实验特性。
- 主流 MCP 客户端（Claude Code、VS Code、Cursor 等）是否都已支持 2026-07-28，以及在离线环境下是否都支持预注册的 client_id？本次没有找到一手的客户端支持矩阵数据，需要实测。
- 支持矩阵的最低 Kubernetes 版本是多少？受限 impersonation 在 1.36 才 Beta 默认开启，更老的成员集群需要另一套收窄方案。
- kubernetes-mcp-server 自身是否已按 2026-07-28 无状态模式对外服务（其 stateless 配置默认 false），其 cluster provider 接口能否按请求注入 impersonation 身份？文档未说明，需要读代码确认。
- 哪些开源权重模型在多步 Kubernetes 运维工具调用上足够可靠、需要多大 GPU？没有查到可信的公开基准，需要自建评测。
- kagent 执行工具时用的是 agent 自己的身份还是可以代表终端用户？v1.0.0 发行说明提到 AgentSTS、gateway Actor JWT、human / machine principals 和 RFC 8707 令牌交换，但没有提 impersonation；Agent Substrate（发行说明里出现过 v0.0.30）的成熟度和离线可交付性也未核实。
- SUSE Rancher AI（Liz）的文档称其集成在 SUSE Rancher Prime 环境中，社区版 Rancher 是否同样可用未在一手文档确认。
- A2A v1.1（目前只有 rc 标签）相对 v1.0 有哪些不兼容变化，以及 kube-agentic-networking（v0.2.0）的 API 是否会并入 Gateway API，会影响"以 Gateway API 为中心"的流量设计如何治理 agent 流量。
- 本轮搜索配额用尽，未能做开放式搜索来排查遗漏的新项目或新事故；如需补查，可在后续消息中继续。
