# 调研 05：可观测、流量与裸机网络

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

独立复核结论：对方给出的版本号、日期、许可证与项目状态，经约 60 个一手页面（GitHub releases feed、raw README / CHANGELOG、官方文档、CNCF 项目页、KEP）逐条核对基本属实，12 条 claim 的 verdict 全部维持。必须改的有五处：VictoriaMetrics 多租户仅集群版支持且 URL 路径里的租户优先于请求头；kube-proxy nftables 后端要求内核 5.13（EL8 的 4.18 大概率不支持，上游默认仍是 iptables，计划 1.40 才切换），原"新集群一律默认 nftables"站不住；Alertmanager webhook 已支持自定义 payload 模板、OTel Operator 并不强制依赖 cert-manager、上游建议 VictoriaMetrics 与 VictoriaLogs 各跑独立 vmalert。方法说明：WebSearch 只成功 2 次就因多 agent 共享配额耗尽，其余核实全部靠直接抓取一手页面完成，未用搜索引擎替代，"至少 8 次搜索"未能按字面满足。

## 论断核对

### 1. VictoriaMetrics / VictoriaLogs 是 Apache-2.0 许可、轻量、适合做默认后端的开源选择

**结论：成立**

事实：两仓库 LICENSE 均为 Apache-2.0，README 写明单机版与集群版都开源；最新为 VictoriaMetrics v1.156.0（changelog 记 2026-11-09）、VictoriaLogs v1.54.0（2026-11-13）。事实：Enterprise 页把降采样、多保留期、备份自动化、mTLS、vmalert 多租户、LTS 线列为付费能力，社区版只支持单一保留期。推断："轻量"缺中立基准，方向可信但需自测。

来源：
  - <https://raw.githubusercontent.com/VictoriaMetrics/VictoriaMetrics/master/LICENSE>
  - <https://raw.githubusercontent.com/VictoriaMetrics/VictoriaLogs/HEAD/README.md>
  - <https://github.com/VictoriaMetrics/VictoriaMetrics/releases>
  - <https://docs.victoriametrics.com/victoriametrics/changelog/>
  - <https://docs.victoriametrics.com/victoriametrics/enterprise/>
  - <https://docs.victoriametrics.com/victoriametrics/single-server-victoriametrics/>

### 2. OpenTelemetry Collector 可以统一采集指标、日志、链路与 K8s 事件

**结论：成立**

事实：contrib v0.165.1（2026-11-09）各 README 标注 k8sattributes 为 stable，filelog、k8s_objects、kubeletstats、k8s_cluster（指标）、prometheus receiver 为 beta，k8s_events 与 journald 为 alpha。事实：官方文档称 filelog 是 K8s 日志的事实方案、集群级 receiver 多副本会重复数据；k8s_objects / k8s_events / k8s_cluster 可接 k8s_leader_elector 扩展（alpha）做多副本选主。推断：四类信号可统一采集，但事件与日志链路只有 beta 级。

来源：
  - <https://github.com/open-telemetry/opentelemetry-collector-contrib/releases>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-collector-contrib/v0.165.1/receiver/k8sobjectsreceiver/README.md>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-collector-contrib/v0.165.1/receiver/k8seventsreceiver/README.md>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-collector-contrib/v0.165.1/receiver/filelogreceiver/README.md>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-collector-contrib/v0.165.1/extension/k8sleaderelector/README.md>
  - <https://opentelemetry.io/docs/platforms/kubernetes/collector/components/>

### 3. 社区已宣布 ingress-nginx 于 2026 年 3 月停止维护

**结论：成立**

事实：Kubernetes 官方博客 2025-11-11 宣布尽力维护到 2026 年 3 月，此后无发布、无 bug 修复、无安全更新。事实：最后一批版本 controller-v1.15.1 / v1.14.5 / v1.13.9 发布于 2026-03-19，仓库页显示 2026-03-24 归档只读，README 明确建议新用户不要再部署。

来源：
  - <https://kubernetes.io/blog/2025/11/11/ingress-nginx-retirement/>
  - <https://github.com/kubernetes/ingress-nginx>
  - <https://raw.githubusercontent.com/kubernetes/ingress-nginx/main/README.md>
  - <https://github.com/kubernetes/ingress-nginx/releases>

### 4. Gateway API 是流量管理的标准方向

**结论：成立**

事实：Gateway API v1.7.0 于 2026-10-29 发布（HTTPRoute 重试进 Standard）；v1.5.0（2026-02-27）起改为 release train；v1.6.0（GitHub 时间 2026-06-29 UTC，官方博客记 6 月 30 日）把 TCPRoute / UDPRoute 升入 Standard，v1.6 线最新为 v1.6.3（2026-10-06）。事实：K8s 文档写明 Ingress API 已冻结并推荐 Gateway，ingress-nginx README 与 CNCF 博客（2026-07-09）同样指向 Gateway API。事实：官方 implementations 页列出 20 个 Conformant 网关实现。

来源：
  - <https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.7.0>
  - <https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.6.3>
  - <https://kubernetes.io/blog/2026/04/21/gateway-api-v1-5/>
  - <https://kubernetes.io/blog/2026/08/03/gateway-api-v1-6-release/>
  - <https://kubernetes.io/docs/concepts/services-networking/ingress/>
  - <https://www.cncf.io/blog/2026/07/09/navigating-the-ingress-nginx-retirement/>
  - <https://gateway-api.sigs.k8s.io/implementations/>

### 5. （隐含）Victoria 系三件套均已稳定，可一次覆盖指标、日志、链路

**结论：不成立**

事实：VictoriaTraces 最新为 v0.13.0（2026-11-05），尚未到 1.0。事实：README 顶部仍标注项目在开发中，磁盘数据结构与 API 可能变化且不保证向后兼容。

来源：
  - <https://github.com/VictoriaMetrics/VictoriaTraces/releases>
  - <https://raw.githubusercontent.com/VictoriaMetrics/VictoriaTraces/HEAD/README.md>

### 6. （隐含）默认后端自带多租户鉴权与查询隔离

**结论：不成立**

事实：官方文档写明三个数据库不做认证、不限制数据访问，须置于可信网络并由 vmauth 等代理鉴权；租户为 AccountID:ProjectID 数字对，缺省落到 0:0，VictoriaLogs / VictoriaTraces 不支持单次跨租户查询。事实：VictoriaMetrics 仅集群版支持多租户（单机版只能用标签加 extra_label 模拟），按请求头选租户自 v1.143.0 提供、v1.150.0 起默认开启，URL 路径里带租户 ID 时请求头被忽略，AccountID: multitenant 可跨租户读。事实：VictoriaLogs v1.54.0（及 Enterprise LTS v1.52.2）修复了请求体可覆盖代理注入的 hidden_fields_filters 的安全问题。

来源：
  - <https://docs.victoriametrics.com/victoriastack/access-control/>
  - <https://docs.victoriametrics.com/victoriastack/multitenancy/>
  - <https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/>
  - <https://docs.victoriametrics.com/victoriametrics/single-server-victoriametrics/>
  - <https://github.com/VictoriaMetrics/VictoriaLogs/releases/tag/v1.54.0>
  - <https://github.com/VictoriaMetrics/VictoriaLogs/releases/tag/v1.52.2>

### 7. （隐含）降采样、分级保留和上游 LTS 版本线可直接从开源版获得

**结论：不成立**

事实：降采样、多保留期（含按租户保留）、LTS 线都在 Enterprise 功能清单中；VictoriaMetrics LTS 每条线支持 12 个月（当前 v1.148.x、v1.136.x），VictoriaLogs 的 LTS 线 v1.52.x 同样只面向 Enterprise，社区版修复只进最新版本。事实：Envoy Gateway 每个小版本支持 6 个月（v1.10 到 2027-05-05），Prometheus LTS 为 3.13（到 2027-07-31）。推断：以 LTS 盈利的发行版要自己承担这些组件的 backport。

来源：
  - <https://docs.victoriametrics.com/victoriametrics/enterprise/>
  - <https://docs.victoriametrics.com/victoriametrics/lts-releases/>
  - <https://github.com/VictoriaMetrics/VictoriaLogs/releases/tag/v1.52.2>
  - <https://gateway.envoyproxy.io/news/releases/matrix/>
  - <https://gateway.envoyproxy.io/news/releases/>
  - <https://prometheus.io/docs/introduction/release-cycle/>

### 8. （隐含）eBPF 零代码插桩已有稳定的上游可用

**结论：成立**

事实：OpenTelemetry eBPF Instrumentation v1.0.0 于 2026-10-30 发布，是首个稳定版，要求内核 5.8+ 或 RHEL 系 4.18+（带 eBPF backport）且需 BTF，支持 amd64 / arm64。事实：其 Collector receiver 仍在独立的 v0 线（collector/v0.15.2），发布说明列出 Pod 重启后应用指标偶发缺失、span 时间戳乱序等已知限制。事实：OTel Operator 的自动注入语言列表不含 OBI。

来源：
  - <https://github.com/open-telemetry/opentelemetry-ebpf-instrumentation/releases/tag/v1.0.0>
  - <https://opentelemetry.io/docs/zero-code/obi/>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-operator/main/docs/auto-instrumentation/README.md>

### 9. （隐含）存量 ingress-nginx 配置可以借助工具迁移到 Gateway API

**结论：成立**

事实：ingress2gateway v1.0.0（2026-03-20）支持 30 多个 ingress-nginx 注解并配有行为等价的集成测试，最新 v1.2.0（2026-07-07），emitter 含 agentgateway、envoy-gateway、gce、kgateway。事实：无法翻译的配置只给出警告，需人工处理。事实：Chainguard 维护性 fork 最新 controller-v1.15.13（2026-11-09），其 README 写明是尽力而为的安全修复、不接受社区贡献。

来源：
  - <https://kubernetes.io/blog/2026/03/20/ingress2gateway-1-0-release/>
  - <https://github.com/kubernetes-sigs/ingress2gateway/releases>
  - <https://raw.githubusercontent.com/kubernetes-sigs/ingress2gateway/main/README.md>
  - <https://github.com/chainguard-forks/ingress-nginx/releases>
  - <https://raw.githubusercontent.com/chainguard-forks/ingress-nginx/main/README.md>

### 10. （隐含）OpenELB 仍是可选的裸机负载均衡方案

**结论：已过时**

事实：CNCF 项目页显示 OpenELB 于 2021-11-09 被接纳，2025-05-22 转入 Archived。事实：GitHub 最后一次发布是 v0.6.0（2024-06-14）。

来源：
  - <https://www.cncf.io/projects/openelb/>
  - <https://github.com/openelb/openelb/releases>

### 11. （隐含）Cilium L2 宣告已稳定，可替代 MetalLB 做默认裸机 LB

**结论：不成立**

事实：Cilium 1.20.4（2026-10-23）文档的标题与正文仍把 L2 Announcements 标为 Beta。事实：LB IPAM 示例已是 cilium.io/v2 API，Gateway API 支持到 v1.6.3。

来源：
  - <https://docs.cilium.io/en/stable/network/l2-announcements/>
  - <https://docs.cilium.io/en/stable/network/lb-ipam/>
  - <https://docs.cilium.io/en/stable/network/servicemesh/gateway-api/gateway-api/>
  - <https://github.com/cilium/cilium/releases>

### 12. （隐含）Alertmanager 原生覆盖国内 IM 通道（钉钉、飞书、企业微信）

**结论：不成立**

事实：Alertmanager 0.35.0（2026-11-09）的接收器里只有 wechat_configs（企业微信）属于国内通道，没有钉钉和飞书专用接收器。事实：webhook_config 提供 payload 自定义模板，可直接拼出第三方机器人所需 JSON，但文档注明风险自担、官方不提供支持。推断：加签、限流等需求仍要适配器。

来源：
  - <https://raw.githubusercontent.com/prometheus/alertmanager/v0.35.0/docs/configuration.md>
  - <https://raw.githubusercontent.com/prometheus/alertmanager/v0.35.0/CHANGELOG.md>

## 生态现状

- **VictoriaMetrics / VictoriaLogs / VictoriaTraces** — 事实：VictoriaMetrics v1.156.0（2026-11-09）、VictoriaLogs v1.54.0（2026-11-13）、VictoriaTraces v0.13.0（2026-11-05，README 标 WIP），均 Apache-2.0；operator v0.75.2（2026-10-28）文档列出 VMCluster / VLCluster / VTCluster / VMRule / VMAuth / VMUser / VMAlertmanagerConfig 等 CRD。事实：多租户在 VictoriaMetrics 仅集群版可用，鉴权靠 vmauth，仅 VictoriaMetrics 支持跨租户查询；OTLP 指标与日志写入口文档只给出 HTTP 端点。事实：Enterprise 自 v1.156.0（LTS v1.136.23 / v1.148.9、VictoriaLogs v1.54.0）起改用 -eula 开关且不再校验 license key，但文档写明生产使用仍需合同或许可。
  - 与本设计的关系：VM + VL 可做默认后端，状态可完全用 CRD 表达，符合"平台状态存 CRD"。推断：要先决定小规模场景用单机版（无租户，只能靠标签）还是集群版，且发行版不得打包 enterprise 镜像；链路后端要标预览。
  - <https://github.com/VictoriaMetrics/VictoriaMetrics/releases>
  - <https://github.com/VictoriaMetrics/VictoriaLogs/releases>
  - <https://github.com/VictoriaMetrics/VictoriaTraces/releases>
  - <https://github.com/VictoriaMetrics/operator/releases>
  - <https://docs.victoriametrics.com/operator/resources/>
  - <https://docs.victoriametrics.com/victoriastack/multitenancy/>
  - <https://docs.victoriametrics.com/victoriametrics/enterprise/>
  - <https://docs.victoriametrics.com/victoriametrics/integrations/opentelemetry/>
- **对比栈：Prometheus 3、Thanos、Mimir、Loki、Tempo、Jaeger、ClickHouse 系** — 事实：Prometheus 3.16.0（2026-11-04）、Thanos v0.42.5（2026-10-27）、Mimir 3.2.5（2026-11-13）、Loki 3.7.10（2026-11-13）、Tempo v3.1.1（2026-10-21）、Jaeger v2.23.0（2026-11-05）；Loki 4.0.0-rc.3（2026-11-07）的升级文档写明移除 SSD 模式以及 BoltDB / BigTable / Cassandra / DynamoDB / gRPC store。事实：Loki、Mimir、Tempo、OpenObserve 为 AGPL-3.0，ClickHouse、Jaeger 为 Apache-2.0，HyperDX 为 MIT，SigNoz 的 ee 目录另行许可。事实：Mimir 3.0 发布说明称引入基于 Kafka 的 ingest storage 新架构，经典架构仍受支持。
  - 与本设计的关系：推断：Grafana 系为 AGPL 且正转向 Kafka + 对象存储，不适合离线裸机的小规模默认栈。推断：链路与大规模日志的可换后端优先 Jaeger v2 与 ClickHouse 系。
  - <https://github.com/prometheus/prometheus/releases>
  - <https://github.com/thanos-io/thanos/releases>
  - <https://github.com/grafana/mimir/releases>
  - <https://github.com/grafana/loki/releases>
  - <https://github.com/grafana/tempo/releases>
  - <https://github.com/jaegertracing/jaeger/releases>
  - <https://grafana.com/docs/loki/next/setup/upgrade/>
  - <https://grafana.com/docs/mimir/latest/release-notes/v3.0/>
  - <https://raw.githubusercontent.com/grafana/tempo/main/LICENSE>
  - <https://raw.githubusercontent.com/SigNoz/signoz/main/LICENSE>
- **OTel Collector 与 Operator 在 K8s 上采集日志、事件、审计** — 事实：Collector contrib v0.165.1（2026-11-09）；Operator v0.163.0（2026-11-11），OpenTelemetryCollector 为 v1beta1，Instrumentation 示例仍是 v1alpha1。事实：README 的清单安装要求先装 cert-manager，但 Helm chart 另支持 autoGenerateCert 或自带证书。事实：日志靠 filelog（beta），事件靠 k8s_objects（beta，v0.151.0 由 k8sobjects 改名、旧名为弃用别名）或 k8s_events（alpha），官方 K8s 组件文档未提到审计专用组件。
  - 与本设计的关系：推断：自建控制面可在 master 节点用 filelog 读 apiserver 审计文件，audit policy 由 kubeadm 配置统一下发。集群级 receiver 需单副本或启用选主扩展。
  - <https://github.com/open-telemetry/opentelemetry-collector-contrib/releases>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-collector-contrib/v0.165.1/CHANGELOG.md>
  - <https://github.com/open-telemetry/opentelemetry-operator/releases/tag/v0.163.0>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-operator/main/README.md>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-operator/main/docs/reference/crd-changelog.md>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-helm-charts/main/charts/opentelemetry-operator/values.yaml>
  - <https://opentelemetry.io/docs/platforms/kubernetes/collector/components/>
- **eBPF 自动插桩（OBI、Beyla）** — 事实：OpenTelemetry eBPF Instrumentation v1.0.0（2026-10-30）是首个稳定版，支持 amd64 / arm64，要求内核 5.8+ 或 RHEL 系 4.18+ 且需 BTF。事实：Grafana Beyla 最新 v3.42.0（2026-11-12）。事实：OTel Operator 支持注入 Apache HTTPD、.NET、Go、Java、Nginx、Node.js、PHP、Python、Ruby，不含 OBI。
  - 与本设计的关系：可作为可选扩展，以 DaemonSet 自行编排。OS 支持矩阵要写明内核与 BTF 下限。
  - <https://github.com/open-telemetry/opentelemetry-ebpf-instrumentation/releases/tag/v1.0.0>
  - <https://opentelemetry.io/docs/zero-code/obi/>
  - <https://github.com/grafana/beyla/releases>
  - <https://raw.githubusercontent.com/open-telemetry/opentelemetry-operator/main/docs/auto-instrumentation/README.md>
- **ingress-nginx 退役结果与迁移工具** — 事实：仓库 2026-03-24 归档只读，最后版本 controller-v1.15.1（2026-03-19）；Ingress API 未退役但已冻结。事实：ingress2gateway v1.2.0（2026-07-07）的 provider 含 apisix、cilium、ingress-nginx、istio、gce、kong、nginx、openapi、traefik；Chainguard fork 最新 controller-v1.15.13（2026-11-09），README 提到回移了上游未发布的 NGINX CVE 补丁（如 CVE-2026-49975）。事实：Traefik v3.7 文档有兼容 ingress-nginx 注解的 kubernetesIngressNGINX provider，其引入版本未核实。
  - 与本设计的关系：平台不应再把 ingress-nginx 作为默认或推荐组件。纳管存量集群时要能识别它并给出迁移路径。
  - <https://github.com/kubernetes/ingress-nginx>
  - <https://github.com/kubernetes-sigs/ingress2gateway/releases>
  - <https://raw.githubusercontent.com/kubernetes-sigs/ingress2gateway/main/README.md>
  - <https://github.com/chainguard-forks/ingress-nginx/releases>
  - <https://raw.githubusercontent.com/chainguard-forks/ingress-nginx/main/README.md>
  - <https://doc.traefik.io/traefik/reference/install-configuration/providers/kubernetes/kubernetes-ingress-nginx/>
  - <https://www.cncf.io/blog/2026/07/09/navigating-the-ingress-nginx-retirement/>
- **Gateway API 版本节奏** — 事实：v1.5.0（2026-02-27）把 ListenerSet、TLSRoute 等升入 Standard 并改为 release train；v1.6.0（2026-06-29 UTC）把 TCPRoute / UDPRoute 升入 Standard 并把实验资源迁到 gateway.networking.x-k8s.io 组，后续补丁为 v1.6.1（2026-07-16）、v1.6.2（2026-09-03）、v1.6.3（2026-10-06）。事实：v1.7.0（2026-10-29）把 HTTPRoute 重试升入 Standard，新增实验性 XTelemetryPolicy、pre-routing filters、ClusterTrustBundle 引用，并对实验性 SessionPersistence / XBackend 做了破坏性改动。
  - 与本设计的关系：推断：约 4 个月一版，主流实现的稳定版对齐 v1.6.x。平台 API 只应依赖 Standard channel 并滞后一个小版本。
  - <https://github.com/kubernetes-sigs/gateway-api/releases>
  - <https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.7.0>
  - <https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.6.0>
  - <https://kubernetes.io/blog/2026/04/21/gateway-api-v1-5/>
  - <https://kubernetes.io/blog/2026/08/03/gateway-api-v1-6-release/>
- **Gateway API 主要实现** — 事实：Envoy Gateway v1.10.0（2026-11-06，Gateway API v1.6.1，K8s 1.34–1.37，EOL 2027-05-05）、Cilium 1.20.4（v1.6.3）、NGINX Gateway Fabric 2.8.1（v1.6.3，K8s 1.32+）、Istio 1.32.0（2026-11-09，K8s 1.33–1.37）、kgateway v2.5.2（2026-11-13，CNCF Sandbox）、Higress v2.2.6（feed 时间 2026-11-10，2026-03-15 入 CNCF Sandbox）、Traefik v3.7.19（2026-11-13）、APISIX Ingress Controller 2.2.0（2026-08-18）。事实：官方页 Conformant 名单共 20 个，含 Agentgateway、Calico、Cilium、Envoy Gateway、Higress、Istio、Kgateway、Kong Operator、NGINX Gateway Fabric、Traefik，未见 APISIX。未核实：Istio 1.32 与 kgateway 2.5 对应的 Gateway API 版本。
  - 与本设计的关系：推断：默认实现选 Envoy Gateway 最稳妥，因为它是 Apache-2.0、Calico 也捆绑它、ingress2gateway 有专用 emitter。推断：Higress 与 kgateway / agentgateway 可作为 AI 网关方向的可选扩展。
  - <https://gateway.envoyproxy.io/news/releases/matrix/>
  - <https://github.com/envoyproxy/gateway/releases>
  - <https://github.com/kgateway-dev/kgateway/releases>
  - <https://docs.cilium.io/en/stable/network/servicemesh/gateway-api/gateway-api/>
  - <https://istio.io/latest/news/releases/1.32.x/announcing-1.32/>
  - <https://docs.nginx.com/nginx-gateway-fabric/overview/technical-specifications/>
  - <https://gateway-api.sigs.k8s.io/implementations/>
  - <https://www.cncf.io/projects/higress/>
  - <https://github.com/alibaba/higress/releases>
  - <https://github.com/apache/apisix-ingress-controller/releases>
- **裸机负载均衡（MetalLB、Cilium LB、kube-vip、OpenELB）** — 事实：MetalLB v0.16.2（2026-11-04）；v0.16.0（2026-05-20）起 FRR-K8s 成为默认 BGP 后端、FRR 模式弃用，指标端点改为仅 HTTPS。事实：kube-vip v1.3.1（2026-10-19），v1.3.0 因二进制版本号错误被官方标注不要安装，且把共享 VIP 限制为同一 lease 的 Service（破坏性）。事实：Cilium L2 Announcements 仍为 Beta，OpenELB 已被 CNCF 归档。
  - 与本设计的关系：推断：首发的裸机 / VM 场景下，MetalLB L2 负责 Service LB、kube-vip 负责控制面 VIP 是最稳的组合。BGP 场景需把 frr-k8s 纳入离线制品。
  - <https://metallb.io/release-notes/>
  - <https://github.com/metallb/metallb/releases>
  - <https://github.com/kube-vip/kube-vip/releases/tag/v1.3.0>
  - <https://github.com/kube-vip/kube-vip/releases>
  - <https://docs.cilium.io/en/stable/network/l2-announcements/>
  - <https://www.cncf.io/projects/openelb/>
- **CNI 选型与 kube-proxy** — 事实：Cilium 1.20.4 要求内核 ≥5.10 或 RHEL 8.10 的 4.18；Calico v3.33.1（2026-11-13）发布说明记捆绑 Envoy Gateway v1.9.1 与 Gateway API CRD v1.6.1、原生 v3 CRD GA、eBPF 数据面要求内核 5.10+ 且有 BTF；Kube-OVN v1.17.1（2026-11-13，CNCF Sandbox）。事实：KEP-5495 记 ipvs 模式 1.35 弃用、1.40 特性门默认关闭、1.43 移除代码。事实：KEP-5343 计划 nftables 默认化 1.37 Alpha（仅告警）、1.39 Beta、1.40 GA，并写明 nftables 后端要求内核 5.13、RHEL 8 的 4.18 大概率不支持；当前最新稳定版为 K8s v1.37.2。
  - 与本设计的关系：内核下限直接约束 OS 支持矩阵：按 KEP 所列，Ubuntu 22.04（5.15）、Debian 12（6.1）、EL9（5.14）可用 nftables，EL8（4.18）只能留在 iptables。ipvs 弃用影响依赖 ipvs 的旧装机模板。
  - <https://docs.cilium.io/en/stable/operations/system_requirements/>
  - <https://docs.tigera.io/calico/latest/release-notes/>
  - <https://github.com/kubeovn/kube-ovn/releases>
  - <https://www.cncf.io/projects/kube-ovn/>
  - <https://www.kubernetes.dev/resources/keps/5495/>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-network/5495-deprecate-ipvs-mode-in-kube-proxy/kep.yaml>
  - <https://www.kubernetes.dev/resources/keps/5343/>
  - <https://kubernetes.io/docs/reference/networking/virtual-ips/>
  - <https://github.com/kubernetes/kubernetes/releases>
- **告警与通知（Alertmanager、vmalert、国内 IM）** — 事实：Alertmanager 0.35.0（2026-11-09）新增实验性 ConnectRPC API 与新 UI，国内通道原生只有企业微信，webhook_config 支持 payload 自定义模板（官方不提供支持）。事实：vmalert 通过 stats API 支持 VictoriaLogs 规则，但只有一个 -datasource.url，官方建议 VictoriaMetrics 与 VictoriaLogs 各跑独立实例，按组多租户（-clusterMode）属 Enterprise。事实：kubesphere/notification-manager v2.7.0（2026-06-22，Apache-2.0）支持钉钉、飞书、企业微信、短信、邮件、Slack、Webhook 等并以 Receiver / Config / Router / Silence CRD 存配置，另有 PrometheusAlert 5.0.0（2026-07-21，MIT）和 Nightingale v9.3.0（2026-10-21，Apache-2.0）。
  - 与本设计的关系：推断：规则与路由可用 VMRule / VMAlertmanagerConfig CRD 表达，符合"状态存 CRD"。钉钉、飞书无专用接收器，简单场景可用 payload 模板，完整能力需适配层。
  - <https://raw.githubusercontent.com/prometheus/alertmanager/v0.35.0/CHANGELOG.md>
  - <https://raw.githubusercontent.com/prometheus/alertmanager/v0.35.0/docs/configuration.md>
  - <https://docs.victoriametrics.com/victorialogs/vmalert/>
  - <https://docs.victoriametrics.com/victoriametrics/enterprise/>
  - <https://docs.victoriametrics.com/operator/integrations/prometheus/>
  - <https://raw.githubusercontent.com/kubesphere/notification-manager/master/README.md>
  - <https://github.com/kubesphere/notification-manager/releases>
  - <https://github.com/feiyu563/PrometheusAlert/releases>
  - <https://github.com/ccfos/nightingale/releases>

## 建议

1. **（把握：高）** 把"默认后端"收窄为 VictoriaMetrics + VictoriaLogs，链路后端标为预览（VictoriaTraces 0.x）或默认不装，可换项列 Jaeger v2（Apache-2.0）与 ClickHouse 系，Tempo 因 AGPL-3.0 只作"对接用户自带后端"。"后端可换"契约改写为：写入统一走 OTLP/HTTP（指标可加 remote write），查询走平台定义的后端适配器接口。文档明示 PromQL 可移植、LogsQL 不可移植，UI 与 AI 工具不得直接绑定 LogsQL。
   - 理由：事实：VictoriaTraces v0.13.0 的 README 仍声明磁盘格式和 API 可能不兼容，不能进入有 LTS 承诺的默认栈；Tempo / Loki / Mimir 为 AGPL-3.0；VictoriaMetrics / VictoriaLogs 的 OTLP 文档只给出 HTTP 端点。推断：日志查询语言随后端变化，不抽象成适配器就谈不上后端可换。
2. **（把握：高）** 新增"可观测查询代理"：网关在 OIDC 认证后把平台租户 / 集群 / 命名空间编译成 AccountID / ProjectID 头与 extra_label / extra_filters，并且必须重写 URL 路径（VictoriaMetrics 路径里的租户 ID 优先于头）、拒绝 AccountID: multitenant、丢弃客户端自带的同名头、查询参数和请求体参数，后端不直接暴露。设计里写明部署形态：单机版 VictoriaMetrics 无租户，只能靠标签加 extra_label；要硬租户必须上集群版（≥v1.150.0）。VictoriaLogs 最低版本锁到 v1.54.0。
   - 理由：事实：官方文档写明三个数据库不做认证与数据访问限制；VictoriaMetrics 多租户仅集群版支持，URL 中带租户 ID 时请求头被忽略；v1.54.0 修复的是请求体覆盖代理注入的 hidden_fields_filters。推断：同类"请求体覆盖查询串"的风险要求代理对所有注入参数做白名单重写而不是只追加，这与"平台角色编译 + 网关 impersonation"的思路一致。
3. **（把握：高）** 在设计文档列出"不依赖的 Enterprise 能力"清单：降采样、多保留期 / 按租户保留、LTS 线、mTLS、vmbackupmanager、vmalert 多租户（-clusterMode）。分级保留改用"按保留期拆实例"（官方文档给出的社区版做法），告警多租户改用"每租户或每集群一个 vmalert 实例"。发行版与离线制品只收录社区版镜像，不得打包 enterprise 镜像。
   - 理由：事实：这些能力都在 Enterprise 清单中，社区版只支持单一保留期；Enterprise 自 v1.156.0 起只需 -eula 且不校验 key，但文档写明生产使用需合同。推断：全功能开源的商业模式不能让默认栈的关键能力落在上游付费版上，LTS 承诺需自行 backport 社区版修复。
4. **（把握：中）** 采集层拆成两种部署：节点级 DaemonSet（filelog 读容器日志与 master 节点审计文件、kubeletstats、OTLP 接收）和集群级 Deployment（k8s_objects 采事件、k8s_cluster），集群级默认单副本，需要高可用时再启用 k8s_leader_elector（alpha）。事件用 k8s_objects 而非 k8s_events，配置一律用新名；指标抓取用 vmagent + VM operator（可自动转换 ServiceMonitor / PodMonitor / PrometheusRule / Probe）。OTel Operator 只作可选扩展，不进内核。
   - 理由：事实：k8s_events 仍为 alpha，集群级 receiver 多副本会重复数据；OTel Operator 仍是 0.x、Instrumentation 为 v1alpha1。更正：cert-manager 不是硬依赖（Helm chart 支持 autoGenerateCert 或自带证书），不应作为排除 Operator 的理由。
5. **（把握：中）** eBPF 自动插桩做成可选扩展，基于 OBI v1.x 以 DaemonSet 交付。OS 支持矩阵增加"内核 ≥5.8 且有 BTF（RHEL 系 4.18+ 带 backport）"一栏，文档写明已知限制，并在工作负载重启后做指标发射校验。
   - 理由：事实：OBI 1.0 已给出兼容性承诺，但 Collector receiver 仍在 v0 线、Operator 尚未集成，发布说明列出应用指标缺失（需重启 OBI 恢复）与 span 时间戳乱序等已知问题。
6. **（把握：中）** 流量部分明确三点：不再交付 ingress-nginx；默认 Gateway API 实现定为 Envoy Gateway，其余实现走扩展；平台只使用 Standard channel 资源，把 Gateway API CRD 作为平台托管对象锁在 v1.6.x（当前 v1.6.3）。另内置基于 ingress2gateway 的存量 Ingress 扫描与迁移向导，Ingress API 仅作兼容层。LTS 策略里写明 Envoy Gateway 每个小版本只有 6 个月上游支持。
   - 理由：事实：Envoy Gateway v1.10（v1.6.1）、Cilium 1.20（v1.6.3）、NGINX Gateway Fabric 2.8.1（v1.6.3）、Calico 3.33（v1.6.1）都对齐 v1.6.x，v1.7.0 才发布两周且对实验性 API 有破坏性改动。事实：ingress2gateway 已 1.x 并带行为等价测试，Envoy Gateway v1.10 的 EOL 为 2027-05-05。
7. **（把握：中）** 裸机网络默认矩阵：CNI 选 Cilium 或 Calico（Kube-OVN 作为虚拟化 / VPC 场景可选），Service LB 用 MetalLB（L2 默认，BGP 走 FRR-K8s 并纳入离线制品），控制面 VIP 用 kube-vip（跳过 v1.3.0）；删除 OpenELB，Cilium L2 标为实验。kube-proxy 不提供 ipvs，模式按内核选择：≥5.13（Ubuntu 22.04+、Debian 12+、EL9+）默认 nftables，EL8（4.18）显式固定 iptables，或把 EL8 移出首发矩阵。把各 CNI 与 nftables 的内核下限写入 OS 支持矩阵并在装机预检中校验。
   - 理由：事实：OpenELB 已被 CNCF 归档，Cilium L2 仍为 Beta，ipvs 自 1.35 弃用且 1.40 起默认关闭，MetalLB 0.16 已把 FRR-K8s 设为默认 BGP 后端。事实：KEP-5343 写明 nftables 后端要求内核 5.13、RHEL 8 的 4.18 大概率不支持，上游默认到 1.40 才计划切换。推断：原建议"新集群一律默认 nftables"在 Rocky / Alma 8 上会出问题，故改为按内核分支并降为 medium。
8. **（把握：中）** 告警设计改为：规则与路由用 VMRule / VMAlertmanagerConfig（兼容 PrometheusRule / AlertmanagerConfig）CRD，评估用 vmalert 且指标规则与日志规则各跑独立实例，路由用 Alertmanager。新增"通知通道"扩展点：钉钉、飞书的简单机器人可先用 webhook payload 模板直连，加签、短信等走适配器（集成 notification-manager 或自研薄适配器）。
   - 理由：事实：Alertmanager 0.35.0 无钉钉、飞书专用接收器，webhook payload 模板官方不提供支持；vmalert 只有一个 -datasource.url，官方建议 VictoriaMetrics 与 VictoriaLogs 分实例。事实：notification-manager 为 Apache-2.0、用 CRD 存接收器配置；推断：其租户解析依赖 tenant sidecar 机制，集成前需评估与平台租户模型的对接成本。

## 未决问题

- VictoriaTraces 何时发布 1.0 并承诺磁盘格式兼容，未查到公开时间表。
- VictoriaLogs / VictoriaTraces 的跨租户查询：官方文档仍只说"跟踪 issue"，进度未核实。
- "VictoriaMetrics / VictoriaLogs 轻量"缺少中立基准，需按首发场景自测；单机版（无租户）与集群版的取舍也要按规模定。
- Rocky / Alma 8.10（内核 4.18）能否跑 kube-proxy nftables 模式：KEP-5343 只说"大概率不支持"，需实测后决定 EL8 是否留在首发矩阵。
- Loki 4.0 正式版时间（目前 rc.3）与 Mimir 经典架构的弃用计划，未查到。
- 各 Gateway API 实现何时支持 v1.7，以及 Istio 1.32、kgateway 2.5 对应的具体 Gateway API 版本，未核实。
- APISIX Ingress Controller 2.2.0 未出现在 Conformant 名单的原因、Traefik ingress-nginx 兼容 provider 的引入版本，未核实。
- ingress-nginx 归档后上游未修复 CVE 的完整清单未核实（仅见 Chainguard fork README 提到回移 CVE-2026-49975 等）；该 fork 为尽力而为且不接受社区贡献，长期可持续性存疑。
- Cilium L2 Announcements 何时 GA 未查到（1.21 仍在预发布）；KEP 中 ipvs 1.43 移除、nftables 1.40 默认的时间表仍可能调整。
- 方法说明：WebSearch 只成功 2 次就因多 agent 共享配额耗尽，WebFetch 报 Socket is closed；其余核实均用 curl 直接抓取公开一手页面，未用搜索引擎替代，因此"至少 8 次搜索"未能按字面满足，需要的话可在后续补搜。
