# v0.3.0 的实施计划

这里是 v0.3.0（[总体设计](../../design/00-overall-design.md) 11.4“阶段一”出口）的实施计划与十份子系统实现规格。它们从已定稿的四份 RFC（[`docs/rfcs/`](../../rfcs/README.md)，2026-12-06 定稿）与之前的决定记录推出，回答“按什么顺序、改哪些文件、用什么测试证明”，不另立设计：与 RFC 的出入在各文里逐条标出，并登记在两份决定记录里：批次 0–4 的在[决定记录 2026-12-10（v0.3 实施计划）](../../validations/decisions-2026-12-10-v0.3.md)，决定 K-1–K-107；后续工作流 X1–X4 的在[决定记录 2026-12-11（v0.3 后续工作流）](../../validations/decisions-2026-12-11-v0.3-x.md)，决定 XK-1–XK-49、L-1–L-29、OB-1–OB-13、X3-D1–X3-D15、GX-1–GX-15、XD-1–XD-11。

| 文件 | 内容 | 语言 |
|---|---|---|
| [`plan.md`](plan.md) | 整合计划：五份规格之间的 58 处冲突与裁定（K1–K58）、各批共用的接口签名、规格没有覆盖的缺口（G1–G10）、五个批次（0–4）与检查点、出口标准对照、后续工作流 X1–X5、工作量；§12 是后续工作流 X1–X4 的冲突裁定（XK1–XK46）、接口修订、批次 1–6 的工作项与检查点 5、6 | 英文 |
| [`multicluster.md`](multicluster.md) | 多集群：成员集群注册、平台 PKI、机器面、隧道、下发与 agent（MC-00–MC-17） | 中文 |
| [`tenancy.md`](tenancy.md) | 租户、RBAC 编译、组展开与个人访问令牌（T1–T13） | 英文 |
| [`longconn.md`](longconn.md) | 长连接、容器终端、回滚与控制台缺口（W1–W15） | 中文 |
| [`mcp.md`](mcp.md) | MCP 只读端点与 OAuth 授权（W0–W14） | 中文 |
| [`supplychain.md`](supplychain.md) | 供应链：签名、SBOM、版本清单、镜像搬运、内置仓库（SC-W01–SC-W17） | 英文 |
| [`query.md`](query.md) | 查询下推 `/query` 的最小形态与硬约束 4 的差分测试（计划缺口 G1，P0.0 补写） | 中文 |
| [`lifecycle.md`](lifecycle.md) | X1 集群生命周期：主机 provider、主机 agent、预检、kubeadm 与 kube-vip、自建集群的扩缩与回收、实验室 Gate A–C（出口第 1 条与第 8 条的成员部分；L-1–L-29，X1-1–X1-18） | 英文 |
| [`observability.md`](observability.md) | X2 可观测的最小形态：VictoriaMetrics 与 vmagent、按集群凭据的写入、固定查询、没有旁路的网络（出口第 7 条与第 4 条的指标部分；OB-1–OB-13，X2.0–X2.13） | 英文 |
| [`components.md`](components.md) | X3 组件包：签名清单里的内置 Bundle、agent 上的 Helm 4 SDK 与本地验签、hub 侧的变体（X2、X4 的交付手段；X3-D1–X3-D15，X3-W0–X3-W10） | 英文 |
| [`gpu.md`](gpu.md) | X4 GPU：GPU Operator 与 HAMi 的包装 chart、驱动的离线交付、GPU 节点预检 G-01–G-06、模拟层级 S0–S3、事先登记的负责人验收（出口第 4 条；GX-1–GX-15，X4.0–X4.9） | 英文 |

## 读法与优先级

- 定稿 RFC 的正文优先于这些文件；RFC 没写、或这些文件与 RFC 不一致的地方，以决定记录为准。顺序是：2026-12-10 的记录 > 2026-12-11 的补充记录 > `plan.md` > 单份规格；补充记录明写修订某条 K 的除外（补充记录第二节：K-7；K-39 的第 ③ 条，Cluster API 与主机 provider 各组的重新认证行到 v0.6）。例如工具链取 go1.27.5（决定 K-1）；构建的版本名（决定 K-69、XK-34）。
- 四份 X 规格与 `plan.md` §12 按收进仓库时的原文保存，补充记录改了的写法不回改原文，读时以补充记录为准，尤其是：
  - `lifecycle.md` 里主机池令牌端点与 `matrctl host enroll-command` 的各处（§3.1、§3.2 的 P2.1 行、§5.1、§7.3、§7.6、§10.2 的网关一行、§14 的 X1-4c 行）：v0.3.0 网关不提供这个端点，脚本入网用本地 hub 管理员 kubeconfig 签发，`--hostname` 绑定上报的主机名（决定 XK-47）；
  - `plan.md` 里写这个端点的段落（决定 XK-47）：§12.1 的 XK37、XK39、XK40；§12.2.3 端点一行里的 `/registration/v1/hostpools/{p}/enrollment-tokens`（名字留给 v0.6，v0.3.0 不提供）；§12.2.4 的 P2.1 行（`registration.Handlers.HostPools`）与 P3.4 行；§12.3 的 X1-4c 行与批次 3 冲突核对里它的两处（改为只做 `cmd/matrctl/host_enroll.go` 与测试，依赖 X1-4a 与 X1-13 的钩子，约 3 人日）；§12.6 里 P2.1、X1-4c 的人日；
  - `plan.md` §3 K39 一行的“CAPI/provider rows with X1”：v0.3.0 不加这些行，随 RFC 0004 §21 的 `/apis` 行在 v0.6 加入（补充记录第二节对 K-39 第 ③ 条的修订）；
  - `lifecycle.md` §10.4 的 H4、H5、A1、P4 与 `multicluster.md` 准入策略一节对 `system:masters` 的放行：hub 管理员 kubeconfig 的组是 `kubeadm:cluster-admins`，两个组都放行（决定 XK-48）；
  - `lifecycle.md` L-21 与 §5.1、§6.7、§7.2、§7.3 里 Initial 主机 Enrollment 的主机 ID：批准时分配，写在 `status.hostID`，一经写入不可变、只由 `matr-controller-manager` 写（决定 XK-49）；
  - `observability.md` OB-12 的 hub 一半（决定 XK-5）与 §7 的 Go 登记（决定 XK-2）；`gpu.md` §7 的预检接口（决定 XK-26）。
- 这些文件按 RFC 0001–0004 的编号引用章节（“§”），按决定记录引用决定（“决定 X-n”）；规格内部的编号（MC-*、T*、W*、SC-*、C*、AM-*、R*、实验室的检查行与 Gate）只在本目录里有意义。
- 实施过程中要改 `plan.md` §3 或 §12.2 的共用接口、或改某条决定的，先写一条带日期的决定（决定 H-11 的“要改先写决定”），再改代码与这些文件。
- 实验室步骤里的虚拟机名只用 [`hack/lab`](../../../hack/lab/README.md) 里已有的；要新建的写作占位名（如 `<xhub>`、`<xh1>`…`<xh3>`、`<m-ubuntu>`、`<m-rocky>`、`<m-debian>`），建时再定名。仓库不写服务器地址、用户名与密钥文件名。

## 状态

- 2026-12-10：计划与五份规格在 main `17e93d2` 上只读写成，随决定记录收进仓库；`query.md` 同日补写。批次 0 的 P0.1 工具链部分已在 main（`300fa6f`：go 指令 1.27.3，开发、CI 与发版用 go1.27.5，golangci-lint v2.15.0）。
- 2026-12-11、12-12：四份 X 规格写成，计划加 §12（12-11 第一轮核对，12-12 对最终的 X1 规格与 X4 规格做第二轮）与 §6 的两段状态注记；2026-12-12 随补充记录（X0.0）收进仓库，同时冻结计划 §12.2 的接口。写补充记录时批次 0 已全部合入 main（`68afb2e`），各项对批次 0 的请求落在哪里见补充记录第一节末。
- 出口标准第 1、4、7 条与第 8 条的成员集群部分不在批次 0–4 之内，靠后续工作流 X1–X4（批次 1–6）；批次 4 之后发 `v0.3.0-beta.1`，检查点 6 之后发 `v0.3.0-beta.2`；在 Alma 9 与 GPU 主机上有证据、九条全部满足之后才发 `v0.3.0`（决定 K-69、XD-6）。
