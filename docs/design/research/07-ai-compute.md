# 调研 07：AI 算力（GPU、队列、推理、模型）

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核结论：原结论的主干事实（DRA v1.34 GA 及 v1.37 新增 stable 项、HAMi v2.11.0 与 CNCF 孵化、Kueue v0.20.6、GIE v1.6.0 把 EPP 迁到 llm-d、Envoy AI Gateway 更名 Agent Router 入 AAIF、Run:ai 于 2026-10-13 全平台开源、AI Conformance v1.37 清单）经一手页面逐条核对成立，但改正了二十余处细节：GPU Operator v26.7.0 引入 GPUCluster 时配的是 DRA driver v0.5.0（v26.7.2 才配 v0.5.1）、HAMi-DRA 最新是 v0.2.4、基础 time-slicing 并非 alpha、KServe LLMInferenceService 仍是 alpha API 且 v0.21 捆绑 llm-d v0.10、AI Conformance 的 MUST 还含自定义指标 HPA 且须先过 Kubernetes Conformance。新增三点会改设计：GPU Operator 验证矩阵只有 Ubuntu LTS/RHEL/Rocky（无 Alma、Debian，预编译驱动仅 Ubuntu），离线装驱动需本地软件源或宿主机预装；HAMi 与 GPU Operator 同用必须关掉 Operator 的 device plugin，所以“GPU 模式”应是四选一而非二选一；Run:ai 开源版经 LICENSE 核实为 Apache-2.0，含多集群控制面、MCP server 与驱动级硬隔离的 GPU Fractioning Operator（需 r615 驱动），与本平台算力套件正面重叠。说明：本轮 WebSearch 配额在第 7 次搜索后耗尽（会话共享上限），其余核对均为直接打开一手页面完成，少数项（如 Red Hat build of Kueue 对应的上游版本）因此按未核实处理。

## 论断核对

### 1. Dynamic Resource Allocation 已 GA

**结论：成立**

查到：feature gates 表显示 DynamicResourceAllocation 于 v1.34 Stable，DRAPrioritizedList 于 v1.36 Stable，DRAExtendedResource、DRADeviceTaints、DRAResourceClaimDeviceStatus 于 v1.37 Stable（与 2026-09-03 的 v1.37 DRA 博客一致）。DRAPartitionableDevices、DRAConsumableCapacity、ResourceHealthStatus 自 v1.36 为 Beta 且默认开启；DRAWorkloadResourceClaims 在 v1.37 为 Beta 但默认关闭。

来源：
  - <https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/>
  - <https://kubernetes.io/blog/2026/09/03/kubernetes-v1-37-dra-updates/>
  - <https://kubernetes.io/blog/2026/05/07/kubernetes-v1-36-dra-136-updates/>
  - <https://kubernetes.io/blog/2025/09/01/kubernetes-v1-34-dra-updates/>

### 2. HAMi 可做 GPU 共享并覆盖国产 GPU，且与 DRA 路线兼容（原两条合并）

**结论：成立**

查到：HAMi v2.11.0（2026-11-04），CNCF 页记 2026-07-02 升 Incubating；发布说明含昇腾 950、寒武纪、海光、AMD 等设备条目，CNCF 博客（社区作者，2026-08-07）称传统模式覆盖 12+ 设备族，隔离是软件级、可被静态链接等绕过。HAMi-DRA 最新 v0.2.4（2026-11-12），HAMi v2.9.0 官方博客宣布其 v0.2.0 GA，但一手资料对 DRA 支持厂商说法不一（安装文档只列 NVIDIA，v2.9 博客列 NVIDIA/昇腾/燧原，HAMi-DRA README 列 NVIDIA/海光 HCU/AMD/昇腾）。推断：国产卡短期只能按传统 device plugin 模式承诺。

来源：
  - <https://github.com/Project-HAMi/HAMi/releases/tag/v2.11.0>
  - <https://www.cncf.io/projects/hami/>
  - <https://www.cncf.io/blog/2026/08/07/does-kubernetes-dra-replace-hami/>
  - <https://project-hami.io/blog/hami-v2-9-0-release>
  - <https://project-hami.io/docs/installation/how-to-use-hami-dra>
  - <https://raw.githubusercontent.com/Project-HAMi/HAMi-DRA/main/README.md>
  - <https://github.com/Project-HAMi/HAMi-DRA/releases>

### 3. Kueue 可做队列与配额

**结论：成立**

查到：Kueue 最新 v0.20.6（2026-11-12），v0.19.13 同日并行维护，仍是 0.x；v0.20.0（2026-09-30）发布说明写明 “Kueue no longer serves kueue.x-k8s.io/v1beta1”，升级前须跑迁移脚本。DRA 配额的 ResourceClaimTemplate 路径自 v0.18 beta、extended resource 路径自 v0.19 默认开启，官方有 HAMi vGPU 配额指南（ResourceTransformation）。

来源：
  - <https://github.com/kubernetes-sigs/kueue/releases>
  - <https://github.com/kubernetes-sigs/kueue/releases/tag/v0.20.0>
  - <https://kueue.sigs.k8s.io/docs/concepts/dynamic_resource_allocation/>
  - <https://kueue.sigs.k8s.io/docs/tasks/run/using_hami/>

### 4. KServe + Gateway API Inference Extension 可做推理服务

**结论：已过时**

查到：GIE v1.6.0（2026-08-17）发布说明与 README 写明完整 EPP、BBR、Latency Predictor 及 InferenceObjective/InferenceModelRewrite 已迁到 llm-d，仓库只留 InferencePool API、轻量 lwepp 与一致性测试。KServe v0.21.0（2026-09-25）的 EPP 预设改用 llm-d router 插件，但捆绑的是 llm-d v0.10 镜像，且 LLMInferenceService 仍是 serving.kserve.io 下的 alpha API（源码树只有 v1alpha1/v1alpha2）。gateway-api#4919（2026-05-28 开）仍 open、2026-10-19 被标 stale，且有维护者反对，不能当作既定路线。

来源：
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/releases/tag/v1.6.0>
  - <https://raw.githubusercontent.com/kubernetes-sigs/gateway-api-inference-extension/main/README.md>
  - <https://kserve.github.io/website/blog/kserve-0.21-release>
  - <https://github.com/kserve/kserve/tree/v0.21.0/pkg/apis/serving>
  - <https://github.com/kubernetes-sigs/gateway-api/issues/4919>

### 5. （设计隐含）GPU Operator、HAMi、DRA 可在同一集群并列启用

**结论：不成立**

查到：NVIDIA GPU Operator 文档写明一个集群只能有 GPUCluster（DRA）或 ClusterPolicy（device plugin）之一，不支持从 ClusterPolicy 或独立 DRA driver 原地迁移，且托管的 DeviceClass 不设置 extendedResourceName=nvidia.com/gpu（旧写法需另建 DeviceClass）。HAMi 官方 FAQ 写明其 device plugin 与 GPU Operator 的 device plugin 同节点冲突，须设 devicePlugin.enabled=false。“HAMi 传统模式与 DRA 模式不能同集群”出自 CNCF 博客（社区作者）与 HAMi 文档预览版，正式站安装页未见此句。

来源：
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/dra-intro-install.html>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/release-notes.html>
  - <https://project-hami.io/docs/faq>
  - <https://www.cncf.io/blog/2026/08/07/does-kubernetes-dra-replace-hami/>

### 6. （设计隐含）NVIDIA DRA driver 已成熟到可承担生产级 GPU 共享

**结论：不成立**

查到：驱动仓库位于 kubernetes-sigs，最新 v0.5.1（2026-10-12）；GPU Operator v26.7.0（2026-08-21）首次以 GPUCluster 托管它（当时配 v0.5.0，v26.7.2 配 v0.5.1），要求 K8s ≥1.34.2、驱动 ≥580、运行时预先配好 CDI。成熟度表：整卡与已有 MIG 设备分配、ComputeDomains 为 GA；ConsumableShares、DynamicMIG、MPSSupport、TimeSlicingSettings（自定义时间片）、NVMLDeviceHealthCheck 为 Alpha 默认关闭，经共享 claim 的基础 time-slicing 不需要 alpha gate。仓库 README（main 与 v0.5.1 tag）仍写 GPU 分配 “not yet officially supported”、Helm 默认关闭 GPU kubelet plugin，与 v25.12.0 发布说明的 GA 表述矛盾。

来源：
  - <https://github.com/kubernetes-sigs/dra-driver-nvidia-gpu/releases>
  - <https://raw.githubusercontent.com/kubernetes-sigs/dra-driver-nvidia-gpu/v0.5.1/README.md>
  - <https://github.com/kubernetes-sigs/dra-driver-nvidia-gpu/releases/tag/v25.12.0>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/dra-intro-install.html>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/release-notes.html>

### 7. （设计隐含，复核新增）GPU Operator 的驱动容器可覆盖支持矩阵中的 Ubuntu LTS / Rocky / Alma / Debian，并可直接离线使用

**结论：不成立**

查到：GPU Operator v26.7.2 平台支持页的验证矩阵为 Ubuntu 22.04/24.04/26.04 LTS、RHCOS、RHEL 8/9/10、Rocky Linux 8.10/9.7/10.1（K8s 1.33–1.37），未列 AlmaLinux 与 Debian；预编译驱动容器只有 Ubuntu。离线安装文档写明非预编译驱动容器在装驱动前要下载 OS 包，需自建本地软件源，预编译驱动容器可免去这一步。推断：Alma/Debian 的 GPU 节点只能走宿主机预装驱动路径。

来源：
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/platform-support.html>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/install-gpu-operator-air-gapped.html>

### 8. （设计隐含）Envoy AI Gateway 是可直接采用的 Envoy 体系 AI 网关

**结论：已过时**

查到：AAIF 公告（2026-09-09）确认 Envoy AI Gateway 更名 Agent Router 并加入 Agentic AI Foundation，仓库迁至 theagentrouter/agent-router（旧地址重定向）；v1.2.0（2026-10-07）是新名字下首个版本，最新 v1.2.1（2026-11-06）。API group aigateway.envoyproxy.io、CRD、Helm chart、镜像与 aigw CLI 均不变；v1.2.0 要求 Envoy Gateway v1.9 与 Gateway API v1.6 CRD，对接 GIE v1.6，并带 MCPRoute。

来源：
  - <https://aaif.io/blog/agent-router-joins-aaif>
  - <https://github.com/theagentrouter/agent-router/releases/tag/v1.2.0>
  - <https://github.com/theagentrouter/agent-router/releases>

### 9. （设计隐含）Kubeflow Trainer v2、JobSet、LeaderWorkerSet、KubeRay 可作为训练与批任务底座

**结论：成立**

查到：Kubeflow Trainer v2.4.0（2026-11-06，5 项 BREAKING CHANGE；README 写明整个项目 “currently in alpha status, and APIs may change”），Kubeflow 于 2026-07-24 CNCF 毕业；JobSet v0.13.0（2026-10-12）、LWS v1.0.0（2026-10-16，含 DisaggregatedSet）、KubeRay v1.7.2（2026-11-06，CNCF Sandbox 2026-09-28，仓库已迁到 kuberay-project/kuberay）。OpenShift AI 3.4 发布说明记录已知问题：Kubeflow Trainer 与 Red Hat build of Kueue 1.4+ 不兼容，升级前被挂起的 TrainJob 因 JobSet 字段不可变无法恢复。

来源：
  - <https://github.com/kubeflow/trainer/releases/tag/v2.4.0>
  - <https://raw.githubusercontent.com/kubeflow/trainer/master/README.md>
  - <https://www.cncf.io/projects/kubeflow/>
  - <https://github.com/kubernetes-sigs/jobset/releases/tag/v0.13.0>
  - <https://github.com/kubernetes-sigs/lws/releases/tag/v1.0.0>
  - <https://github.com/kuberay-project/kuberay>
  - <https://www.cncf.io/projects/kuberay/>
  - <https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.4/html-single/release_notes>

### 10. （设计隐含）模型可以像扩展一样用 OCI 制品分发并直接挂载

**结论：成立**

查到：ImageVolume 自 v1.36 Stable 且默认开启（v1.31 alpha）；ModelPack（CNCF Sandbox，2025-05-13）的 model-spec 最新 tag 仍是 v0.0.7（2025-07-21），KitOps v1.17.0（2026-11-06，CNCF Sandbox 2025-03-04）同时支持 ModelKit 与 ModelPack 格式；Dragonfly 于 2025-10-28 毕业，最新 v2.5.4（2026-11-13）。KServe v0.21 新增 oci+fetch://（init 容器拉取 OCI 镜像，不依赖运行时特性）与 modelscope:// 存储。

来源：
  - <https://kubernetes.io/docs/concepts/storage/volumes/>
  - <https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/>
  - <https://www.cncf.io/projects/modelpack/>
  - <https://github.com/modelpack/model-spec/tags>
  - <https://raw.githubusercontent.com/kitops-ml/kitops/main/README.md>
  - <https://www.cncf.io/projects/dragonfly/>
  - <https://kserve.github.io/website/blog/kserve-0.21-release>

### 11. （设计隐含）Run:ai 是闭源商业竞品，开源侧只有 KAI Scheduler

**结论：已过时**

查到：NVIDIA 技术博客（2026-10-13）宣布完整 Run:ai 平台开源，含可独立采用的 KAI Scheduler、GPU Fractioning Operator、KAI Resource Management、Workload Map；dsx-ai-factory/run-ai 仓库 LICENSE 为 Apache-2.0，单仓含控制面、集群服务、安装器、CLI 与 MCP server，NGC 社区版不含 NVIDIA 企业支持。GPU Fractioning Operator 由驱动强制显存上限（硬隔离），要求 r615 驱动（CUDA 13.4，GPU Operator v26.7.1 默认不装）并按与 KAI Scheduler 搭配设计。KAI Scheduler 为 CNCF Sandbox（2025-12-21），最新 v0.19.0（2026-11-11）。

来源：
  - <https://developer.nvidia.com/blog/nvidia-runai-is-now-open-source-as-part-of-nvidia-dsx-ai-factory-platform/>
  - <https://raw.githubusercontent.com/dsx-ai-factory/run-ai/main/LICENSE>
  - <https://raw.githubusercontent.com/dsx-ai-factory/run-ai/main/README.md>
  - <https://raw.githubusercontent.com/kai-scheduler/kai-gpu-fractioning/main/README.md>
  - <https://www.cncf.io/projects/kai-scheduler/>
  - <https://github.com/kai-scheduler/KAI-Scheduler/releases>

### 12. （设计隐含）“认证发行版”在 AI 算力方向有可对标的中立认证

**结论：成立**

查到：cncf/k8s-ai-conformance 的 v1.37 清单 MUST 项为 ai_inference（Gateway API）、gang_scheduling、cluster_autoscaling 与 pod_autoscaling（均为“如平台提供则必须”，后者要求按自定义指标伸缩）、accelerator_metrics、ai_service_metrics、secure_accelerator_access、robust_controller；SHOULD 含 GPU 共享、GAIE 实现、分离式推理、沙箱等。v1.37 起为混合验证（推荐提交 kubernetes-sigs/ai-conformance 自动化测试产物，其余手工举证，经 PR 提交）。前提是平台已通过 Kubernetes Conformance，认证有效期 1 年。

来源：
  - <https://raw.githubusercontent.com/cncf/k8s-ai-conformance/main/docs/AIConformance-1.37.yaml>
  - <https://raw.githubusercontent.com/cncf/k8s-ai-conformance/main/README.md>
  - <https://kubernetes.io/blog/2026/10/29/sig-arch-ai-conformance-2026/>

## 生态现状

- **DRA + NVIDIA DRA driver + GPU Operator** — DRA 核心 v1.34 GA，v1.37（2026-08-26 发布）extended resource GA；NVIDIA DRA driver v0.5.1（2026-10-12，kubernetes-sigs）；GPU Operator v26.7.0（2026-08-21）引入 GPUCluster，最新 v26.7.2（2026-10-14）。整卡与已有 MIG 分配为 GA，共享类特性多为 alpha。
  - 与本设计的关系：GPUCluster 与 ClusterPolicy 按集群互斥且不支持原地迁移；GPUCluster 不管理 GPU 驱动与 Container Toolkit，要求运行时预先配好 CDI。推断：离线裸机首发以 device plugin 模式为默认，DRA 模式的驱动与 CDI 前置条件要由主机 provider 负责。
  - <https://kubernetes.io/blog/2026/08/26/kubernetes-v1-37-release/>
  - <https://github.com/kubernetes-sigs/dra-driver-nvidia-gpu/releases>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/dra-intro-install.html>
  - <https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/release-notes.html>
  - <https://github.com/NVIDIA/gpu-operator/releases>
- **HAMi 与 HAMi-DRA** — HAMi v2.11.0（2026-11-04，新增 Cluster Autoscaler、PodGroup、AMD、昇腾 950 支持），CNCF Incubating（2026-07-02）；HAMi-DRA v0.2.4（2026-11-12），要求 K8s ≥1.34 且开启 DRAConsumableCapacity（v1.36 起默认开）与 CDI 运行时。
  - 与本设计的关系：国产卡与细粒度共享的主流开源方案，CNCF 案例称 DaoCloud 在超过 10,000 张卡上使用。与 GPU Operator 同用须关闭后者的 device plugin，隔离是软件级；HAMi-DRA 不带调度器，可与 Volcano、KAI 配合，但各厂商 DRA 支持的一手说法不一致。
  - <https://github.com/Project-HAMi/HAMi/releases/tag/v2.11.0>
  - <https://github.com/Project-HAMi/HAMi-DRA/releases>
  - <https://project-hami.io/docs/faq>
  - <https://www.cncf.io/blog/2026/08/07/does-kubernetes-dra-replace-hami/>
  - <https://www.cncf.io/case-studies/daocloud/>
- **Kueue** — v0.20.6（2026-11-12），0.x；自 v0.20.0（2026-09-30）只服务 v1beta2，具备 TAS、MultiKueue、DRA 配额（beta）与 HAMi 配额指南。Red Hat build of Kueue 1.3（2026-04-16）引入 v1beta2 与 JobSet/LWS 集成，其对应的上游版本未在一手页面查到。
  - 与本设计的关系：不替换调度器，只做准入、队列与配额；OpenShift AI 3.x 已改用 Red Hat build of Kueue。推断：适合作平台默认队列层，但 API 迁移会波及 Trainer 等集成方（OpenShift AI 3.4 已出现此类不兼容）。
  - <https://github.com/kubernetes-sigs/kueue/releases>
  - <https://github.com/kubernetes-sigs/kueue/releases/tag/v0.20.0>
  - <https://kueue.sigs.k8s.io/docs/concepts/dynamic_resource_allocation/>
  - <https://developers.redhat.com/articles/2026/04/16/red-hat-build-kueue-1-3-batch-workload-kubernetes>
  - <https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.4/html-single/release_notes>
- **Volcano / Koordinator / KAI Scheduler（含 GPU Fractioning Operator）** — Volcano v1.16.0（2026-10-14，CNCF Incubating；NamespaceQueue、fairshare、DRA scoring、K8s 1.36 依赖），补丁线 v1.15.4/v1.14.7（2026-11-12）；Koordinator v1.8.0（2026-04-16，CNCF Sandbox）；KAI Scheduler v0.19.0（2026-11-11，CNCF Sandbox），同组织新增 Apache-2.0 的 kai-gpu-fractioning 与 kai-resource-management。
  - 与本设计的关系：三者都替换或并行于 kube-scheduler，Volcano 与 HAMi 有官方集成（Volcano vGPU）。推断：Koordinator 约半年一版且近 7 个月无新版；KAI 生态随 Run:ai 开源补齐了硬隔离分片与组织配额，应作为可选 profile 跟踪而非进默认。
  - <https://github.com/volcano-sh/volcano/releases/tag/v1.16.0>
  - <https://github.com/koordinator-sh/koordinator/releases>
  - <https://github.com/kai-scheduler/KAI-Scheduler/releases>
  - <https://raw.githubusercontent.com/kai-scheduler/kai-gpu-fractioning/main/README.md>
  - <https://www.cncf.io/projects/koordinator/>
- **KServe + llm-d + Gateway API Inference Extension** — KServe v0.21.0（2026-09-25，CNCF Incubating 自 2025-09-29），LLMInferenceService 仍为 alpha API；llm-d v1.0.0（2026-10-20，CNCF Sandbox 2026-03-12，router 配置 API 升 v1）；GIE v1.6.2（2026-09-17）。
  - 与本设计的关系：llm-d 承载路由智能（EPP、流控、prefill/decode 分离），GIE 只留 InferencePool 契约与一致性测试，KServe 是面向用户的 CRD 层并依赖 Gateway API、GIE CRD（须先于网关安装）与 LWS。KServe v0.21 还加入 ServingRuntime 的 DRA resourceClaims 与直接 KEDA 伸缩。
  - <https://kserve.github.io/website/blog/kserve-0.21-release>
  - <https://kserve.github.io/website/docs/model-serving/generative-inference/llmisvc/llmisvc-dependencies>
  - <https://github.com/llm-d/llm-d/releases/tag/v1.0.0>
  - <https://www.cncf.io/projects/llm-d/>
  - <https://github.com/kubernetes-sigs/gateway-api-inference-extension/releases>
- **vLLM production-stack 与 KAITO** — vLLM production-stack Helm chart vllm-stack-0.1.14（2026-11-07）；KAITO v0.13.0（2026-10-24，CNCF Sandbox 自 2024-10-17），本版新增对象存储自带模型权重，InferenceSet 已是 v1beta1。
  - 与本设计的关系：两者都是比 KServe 更轻的“一键起模型”路径。推断：production-stack 仍是 0.1.x 的 Helm 栈；KAITO 的自动节点供给依赖 Karpenter-core API，离线裸机只能用其 BYO 节点方式，适合当参考而非默认。
  - <https://github.com/vllm-project/production-stack/releases>
  - <https://github.com/kaito-project/kaito/releases/tag/v0.13.0>
  - <https://raw.githubusercontent.com/kaito-project/kaito/main/README.md>
  - <https://www.cncf.io/projects/kaito/>
- **Agent Router（原 Envoy AI Gateway）与 Higress** — Agent Router v1.2.1（2026-11-06，Agentic AI Foundation 项目；AAIF 公告称 v1.0 于 2026-06 发布并承诺 1.x 兼容）；Higress v2.2.6（2026-11-10，CNCF Sandbox 自 2026-03-15，仓库已迁至 higress-group/higress）。
  - 与本设计的关系：两者都同时做 LLM 路由与 MCP 网关，与设计中“网关内建 MCP 端点”功能重叠。推断：平台 MCP 端点应限定为平台自身工具，模型流量与第三方 MCP 聚合交给这类网关。
  - <https://github.com/theagentrouter/agent-router/releases>
  - <https://aaif.io/blog/agent-router-joins-aaif>
  - <https://github.com/higress-group/higress/releases>
  - <https://www.cncf.io/projects/higress/>
- **训练与批任务：Kubeflow Trainer v2 / JobSet / LWS / KubeRay** — Trainer v2.4.0（2026-11-06）、JobSet v0.13.0（2026-10-12）、LWS v1.0.0（2026-10-16）、KubeRay v1.7.2（2026-11-06，v1.8.0-rc.0 于 2026-11-05，仓库在 kuberay-project/kuberay）。
  - 与本设计的关系：Trainer v2 依赖 JobSet，KServe 多节点推理与 llm-d 分离式推理依赖 LWS/DisaggregatedSet，三者是事实上的组合。上游 GenericWorkload 在 v1.37 为 Beta 但默认关闭，Trainer v2.4 与 JobSet v0.13 的 Workload-Aware Scheduling 对接仍是 alpha 且默认关闭。
  - <https://github.com/kubeflow/trainer/releases/tag/v2.4.0>
  - <https://github.com/kubernetes-sigs/jobset/releases/tag/v0.13.0>
  - <https://github.com/kubernetes-sigs/lws/releases/tag/v1.0.0>
  - <https://github.com/kuberay-project/kuberay>
  - <https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/>
- **模型制品与分发：ModelPack / KitOps / image volume / Dragonfly** — image volume 在 K8s v1.36 stable 且默认开启；ModelPack（model-spec 最新 tag v0.0.7，2025-07-21）与 KitOps（v1.17.0，2026-11-06）均为 CNCF Sandbox；Dragonfly 已毕业，v2.5.4（2026-11-13）。
  - 与本设计的关系：与设计中“OCI 制品 + cosign”的扩展供应链同构，离线场景可用同一个镜像仓库承载模型。推断：ModelPack 规范仍是 0.0.x 且一年多无新 tag，平台应把打包格式做成可替换。
  - <https://kubernetes.io/docs/concepts/storage/volumes/>
  - <https://www.cncf.io/projects/modelpack/>
  - <https://github.com/modelpack/model-spec/tags>
  - <https://github.com/kitops-ml/kitops/releases>
  - <https://github.com/dragonflyoss/dragonfly/releases>
- **同类平台：SUSE AI Factory / OpenShift AI / Run:ai / DaoCloud AI Lab** — SUSE AI Factory 是 Rancher Prime UI 扩展加 operator，以 AI Library 应用与 blueprint 交付并支持离线镜像源；OpenShift AI 3.4 发布说明确认 Models-as-a-Service GA、llm-d 分布式推理与 Red Hat build of Kueue；Run:ai 于 2026-10-13 以 Apache-2.0 全平台开源（含控制面与 MCP server）；DaoCloud AI Lab 以资源池加队列、vGPU、Triton/vLLM 推理组织。
  - 与本设计的关系：推断：各家收敛到“GPU 运维 + 共享 + 队列配额 + 推理服务 + 应用目录”，Run:ai 开源后“队列配额 + 分片 + 多集群控制面”已有 Apache-2.0 现成实现，本平台的差异点应落在离线裸机交付与国产卡。灵雀云、KubeSphere 等其他国内平台未查到一手资料。
  - <https://documentation.suse.com/suse-ai-factory/latest/html/AI-Factory-introduction/aif-building-blocks.html>
  - <https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.4/html-single/release_notes>
  - <https://developer.nvidia.com/blog/nvidia-runai-is-now-open-source-as-part-of-nvidia-dsx-ai-factory-platform/>
  - <https://raw.githubusercontent.com/dsx-ai-factory/run-ai/main/README.md>
  - <https://docs.daocloud.io/en/baize/intro/>

## 建议

1. **（把握：高）** 把“GPU Operator、HAMi、DRA”并列清单改为集群级 GPU 模式枚举（nvidia-device-plugin / hami / nvidia-dra / hami-dra 四选一），由平台 CRD 声明并在准入时校验互斥；选 hami 时自动把 GPU Operator 的 devicePlugin.enabled 置 false。模式切换按“重建节点池或新集群”设计，不提供原地迁移。
   - 理由：NVIDIA 文档写明 GPUCluster 与 ClusterPolicy 同集群互斥且不支持原地迁移，HAMi 官方 FAQ 写明其 device plugin 与 GPU Operator 的 device plugin 同节点冲突。四值枚举是基于这两条事实的推断（HAMi-DRA 自带 DRA kubelet plugin，会与 NVIDIA DRA driver 管理同一批卡）。
2. **（把握：高）** 首发默认 profile 定为 GPU Operator（ClusterPolicy，关 device plugin）+ HAMi 传统模式，并在文档写明软件级隔离边界；DRA 模式作为 K8s ≥1.36 的可选 profile，只承诺整卡与已有 MIG 设备，HAMi-DRA 标为预览。为 NVIDIA 驱动 ≥r615 的集群预留“驱动级分片”后端位（kai-gpu-fractioning），放第二阶段评估。
   - 理由：NVIDIA DRA driver 的 ConsumableShares、MPS、动态 MIG 仍是 alpha，HAMi-DRA 对国产卡的支持在其一手资料中互相不一致，而 HAMi 传统模式的设备覆盖在发布说明中可见。NVIDIA 已开源由驱动强制显存上限的分片方案，但依赖非默认的 r615 驱动且按 KAI Scheduler 搭配设计。
3. **（把握：高）** 把 GPU 节点支持矩阵从通用矩阵中单列：Ubuntu LTS 与 Rocky 走 GPU Operator 驱动容器（Ubuntu 优先用预编译驱动容器，Rocky 需在离线制品中带本地软件源），Alma 与 Debian 只承诺“宿主机预装驱动”路径。驱动安装与 containerd 的 CDI 配置由“已有主机”provider 在装机阶段完成。
   - 理由：GPU Operator v26.7.2 的验证矩阵没有 AlmaLinux 与 Debian，预编译驱动容器只有 Ubuntu；离线安装文档写明非预编译驱动容器要下载 OS 包，需自建本地软件源。DRA 模式下 GPUCluster 不管理驱动与 Container Toolkit，CDI 必须预先配置。
4. **（把握：中）** 批处理栈定为：Kueue 作默认队列/配额层并保留 kube-scheduler，Volcano 为可替换调度扩展，Koordinator 与 KAI 不进默认；训练用 Kubeflow Trainer v2 + JobSet + LWS，KubeRay 可选，不引入 Training Operator v1。平台自有的队列/配额 API 只映射到 Kueue v1beta2，并把 Kueue × Trainer × JobSet 作为一个联测过的版本元组整体发布和升级。
   - 理由：Kueue v0.20.0 已停止服务 v1beta1，Trainer README 自称 alpha 且 v2.4.0 单版 5 项破坏性变更；OpenShift AI 3.4 发布说明已记录 Trainer 与新版 Kueue 不兼容、挂起的 TrainJob 升级后无法恢复。选型本身（Kueue 优先）是基于这些事实的推断。
5. **（把握：高）** 把“KServe + Gateway API Inference Extension”改为“KServe LLMInferenceService + llm-d router（EPP）+ 任一通过 GIE 一致性的 Gateway 实现”，平台只依赖 InferencePool v1 契约，不引用 GIE 仓库的 EPP 镜像。LLMInferenceService 是 alpha API，平台以自有的推理服务 API 包一层，并按 KServe 发布说明锁定其捆绑的 llm-d 版本。离线制品要包含 GIE CRD（先于网关安装）、LWS 与 cert-manager，并为裸机提供 LoadBalancer 实现。
   - 理由：GIE v1.6.0 发布说明与 README 确认完整 EPP/BBR 已迁到 llm-d、alpha API 被移除，KServe v0.21 的 EPP 预设已改用 llm-d router 插件并捆绑 llm-d v0.10。gateway-api#4919 已 stale 且有维护者反对，不应作为设计依据。
6. **（把握：中）** 设计文档中的 Envoy AI Gateway 改称 Agent Router，依赖清单按新仓库 theagentrouter/agent-router 与 Agentic AI Foundation 治理登记（API group 与 chart 不变）。明确平台网关内建的 MCP 端点只暴露平台自身工具，LLM 流量路由与第三方 MCP 聚合交给 Agent Router 或 Higress 这类扩展。
   - 理由：Agent Router v1.2 与 Higress v2.2 都已内建 MCP 网关与 LLM 路由，平台自研会重复造轮子；项目更名与换基金会也影响依赖治理评估。边界划分属于推断。
7. **（把握：中）** 模型以 OCI 制品进同一个离线镜像仓库并用 cosign 签名，打包格式（ModelPack 或 KitOps ModelKit）做成可替换而非写死。K8s ≥1.36 用 image volume 挂载，低版本或运行时不支持时回退到 KServe 的 oci+fetch://；Dragonfly 只作为大规模集群的可选加速扩展。
   - 理由：image volume 在 v1.36 stable 且默认开启，KServe v0.21 的 oci+fetch:// 不依赖运行时特性；ModelPack 规范最新 tag 仍是 v0.0.7（2025-07），不宜当作稳定契约。Dragonfly 对 7 人团队首发过重属于推断。
8. **（把握：中）** 把“AI 助手与算力套件并重”收敛为分阶段：算力 MVP = GPU Operator + HAMi + Kueue + KServe（vLLM 运行时）+ DCGM/HAMi 指标 + 基于自定义指标的 HPA（KEDA 或 prometheus-adapter）+ 配额与队列 UI，以 AI Conformance v1.37 的 MUST 项为验收线。训练栈、llm-d 分离式推理、DRA 模式放第二阶段；“认证发行版”路线图先排 Kubernetes Conformance，再排 AI Conformance（按年复审）。
   - 理由：v1.37 清单的 MUST 项除 gang scheduling、加速器指标、Gateway API 推理、访问隔离、复杂 operator 外，还含带加速器的自定义指标 HPA 与（如提供）集群自动伸缩，原 MVP 缺伸缩这一环。AI Conformance 要求先有 Kubernetes Conformance 证明且认证有效期 1 年；7 人团队的容量判断属于推断。

## 未决问题

- NVIDIA DRA driver 的 GPU 分配到底算不算正式支持：仓库 README（main 与 v0.5.1 tag）写 “not yet officially supported” 且 Helm 默认关闭，v25.12.0 发布说明与 GPU Operator 文档却写 GA，需在目标版本上实测确认。
- Alma/Debian 上是否有社区或厂商维护的 NVIDIA 驱动容器镜像未查到；Rocky 离线场景所需本地软件源的包清单需按内核版本实测。
- 昇腾、海光、燧原、寒武纪各自 DRA 驱动的版本与成熟度：HAMi 三处一手资料（安装文档、v2.9.0 博客、HAMi-DRA README）说法不一，厂商仓库未逐一核对。
- HAMi v2.11.0 与 K8s 1.37、containerd 2.x、GPU Operator 26.7 的兼容矩阵未查到；HAMi FAQ 提到升级到 GPU Operator 25.10+ 后曾出现故障，需在目标版本元组上实测。
- Kueue 何时发布 v1 API 未查到路线图；Red Hat build of Kueue 1.3/1.4 对应的上游版本未在一手页面核实。
- KServe v0.21 捆绑 llm-d v0.10，与 llm-d v1.0.0（2026-10-20）的兼容性、以及 LLMInferenceService 何时升 beta 未查到。
- gateway-api#4919（InferencePool 并入 gateway-api、弃用 GIE 仓库）仍 open 且已 stale，InferencePool 的最终归属与对 CRD group 的影响未知。
- DRA 模式下 Kueue 抢占的实际行为未核实：NVIDIA 文档写 “Kubernetes does not support preemption for DRA resources”，未查到 Kueue 侧的对应说明。
- Run:ai 开源版与 CNCF KAI Scheduler 的治理边界（kai-resource-management、kai-gpu-fractioning 是否属于 CNCF 项目范围）未查到；SUSE AI 1.0 架构页、灵雀云、KubeSphere 未核对一手资料。
- 本轮 WebSearch 配额在第 7 次搜索后耗尽（会话共享上限），其后均为直接打开一手页面核对；国产卡 DRA 驱动、Kueue 路线图等如需补搜要另起一轮。
