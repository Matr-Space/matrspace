# 上游选型核实记录（2026-11）

[总体设计](../00-overall-design.md)里涉及上游项目的事实，以这里的记录为依据。

## 方法

- 10 个主题各由一个 agent 联网调研，再各由另一个 agent 独立复核，最后由一个 agent 查漏并找出主题间的冲突。共 21 个 agent，1324 次工具调用。
- 每条论断给出四种结论之一：成立、已过时、不成立、无法核实，并附来源链接。
- 标注“推断”的内容不是查到的事实。
- 第二轮（调研 12，同日）：由一个 agent 按总体设计第 14 节第 4 项的清单补查，没有另设复核。搜索只用了 6 次，其余是直接读一手页面。

## 局限

- 复核阶段的搜索额度很快用尽，复核主要靠直接打开一手页面完成（GitHub 发布页与源码、官方文档、KEP、CNCF 项目页、厂商协议）。因此“有没有没想到的替代项目”这类只能靠开放搜索发现的遗漏，覆盖不足。
- 版本号与日期是 2026-11-14 当天的状态，会过时。用于决策前请重新核对。
- 第一轮（01–11）没有调研或未能核实的各点：银河麒麟 V10 SP3 与统信 V20 的内核和 cgroup 版本、zot 上 cosign v3 bundle 的存储路径、SeaweedFS 与 RustFS 作为 Velero / VictoriaMetrics 备份后端的兼容性、hub 凭据静态加密（KMS v2）、扩展后端的最小权限模型、虚拟化与 DevOps 流水线。其中国产操作系统的内核版本、zot 对 cosign v3 bundle 的存取、KMS v2 的机制已在调研 12 补查；其余仍未调研，清单见调研 12 的“没有做的项”。
- 调研 12 没有经过独立复核，且有 7 条结论是“无法核实”。

## 目录

| 文件 | 主题 | 成立 | 已过时 | 不成立 | 无法核实 |
|---|---|---|---|---|---|
| [01-cluster-lifecycle.md](01-cluster-lifecycle.md) | 集群生命周期（Cluster API、已有主机、原地更新） | 6 | 3 | 3 | 0 |
| [02-multicluster.md](02-multicluster.md) | 多集群（隧道、清单 API、下发、OCM / Karmada） | 7 | 1 | 4 | 0 |
| [03-kubesphere-landscape.md](03-kubesphere-landscape.md) | KubeSphere 现状与同类平台格局 | 6 | 2 | 3 | 1 |
| [04-extension-frontend.md](04-extension-frontend.md) | 扩展框架与前端（Module Federation、OCI、签名、表单） | 6 | 2 | 3 | 0 |
| [05-observability-traffic.md](05-observability-traffic.md) | 可观测、流量与裸机网络 | 6 | 1 | 5 | 0 |
| [06-ai-ops-mcp.md](06-ai-ops-mcp.md) | AI 运维与 MCP | 4 | 6 | 2 | 0 |
| [07-ai-compute.md](07-ai-compute.md) | AI 算力（GPU、队列、推理、模型） | 6 | 3 | 3 | 0 |
| [08-identity-tenancy.md](08-identity-tenancy.md) | 身份、租户与授权 | 8 | 3 | 1 | 0 |
| [09-business-model.md](09-business-model.md) | 开源治理与商业模式 | 3 | 4 | 4 | 1 |
| [10-baremetal-offline.md](10-baremetal-offline.md) | 裸机 / VM 离线装机 | 3 | 5 | 3 | 1 |
| [11-gaps-and-conflicts.md](11-gaps-and-conflicts.md) | 查漏与跨主题冲突（7 个缺口、9 处冲突） | | | | |
| [12-round-2.md](12-round-2.md) | 第二轮核实：评审补充的上游事实（20 条），与阶段一有关的未调研领域（8 条），其余 1 条；文末列出总体设计需要修改的 25 处 | 17 | 0 | 5 | 7 |

调研 12 写成后做过一次独立复核，7 处细节更正记在该文件末尾的“独立复核与勘误”里。
