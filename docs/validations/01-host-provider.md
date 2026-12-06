# 验证 1：k0smotron RemoteMachine + kubeadm（复用还是自研 provider）

| 项 | 内容 |
|---|---|
| 对应 | 总体设计 11.1 第 1 项 |
| 相关 RFC 小节 | RFC 0004 §3（待验证 1，Q1）、§8.2（Q13）、§9.1（Q14）、§9.5（Q15）、§12.4（Q23）、§12.6（Q24）、§16、§17.4、§23 验证 1；另涉及 §4.4、§5.4、§5.6、§9.3、§10、§11、§12.1–§12.3 |
| 日期 | 2026-11-15；复核后补做 2026-11-16（验证服务器的 UTC 日期，本地仍是 2026-11-15） |
| 分支 | `spike/01-host-provider`。第一段的提交 8e157b6、eb9e902、a10ff95；第二段的提交见第 4 节。原型在 `spikes/01-host-provider/` |
| 本文范围 | 第一段：安装与基本运维（装机、扩到三控制面、缩容、清理）。第二段：升级与重入（第 11 节）。复核后补做：单控制面重跑与 nftables 数据面（11.11、11.9） |
| 复核 | 独立复核提出 8 条意见（r01-01 至 r01-08），全部成立，已按意见改正；其中 r01-01、r01-02 补了实验。改动处注明了意见编号 |
| 补记 | 2026-12-02：第 11.6 节末、第 11.9 节末各加一段“补记（2026-12-02）”，记决定 A-1、A-3、A-4 的补测结果（[补测 S1](s1-host-provider-supplement.md)）与补测后的决定 S-1、S-3、S-5（[决定记录](decisions-2026-11-18.md)）；第 10 节开头 `MATR_LAB_KEY` 的一句按决定 S-9 改为要显式设置。2026-12-06：第 11.9 节补记里决定 S-5 一条由“计数运行没有做，两种系统记无法判定”改为补跑的结果（补记（2026-12-06））；同日按决定 T-6（[决定记录 2026-12-06](decisions-2026-12-06.md)），这一条把握“中”的注改为负责人 2026-12-06 认可。其余原文没有改；下一行“结论”与正文是 2026-11-15 的记录，节点本地代理与默认 CNI 两处的现行结论见这两段补记 |
| 结论 | **provider 自研**，只沿用主机池与认领模型，把握高：按总体设计的标准 S2 成立（RemoteMachine 静默丢弃文件与命令以外的段落），S1、S3 不成立（S3 的“可外挂改造”依赖 v2.3.1 吞掉清理失败的行为）；另 RFC 0004 追加的 S4 在效果上成立（依据是 Job 路径要改上游代码才能用）。其余四问按 RFC 0004 的标准：**etcd 装机时钉住**（§8.2 A），B 的插入滚动保留，把握中；**“按旧版本重入”用 R-a**（直接调低 KubeadmControlPlane 的版本，先控制面后工作节点池），把握中；**成员集群单控制面就地升级不与 hub 同等支持**，§12.4 A 原样在 1.35 → 1.36 解除暂停后触发了 rollout、钉住 etcd 时每一跳都会，支持矩阵维持“升级需备用主机”，把握中（另记：改过的 A 在两跳上满足五条，由评审定是否进入阶段二）；**控制面端点维持 VIP 或域名，节点本地代理维持不用**（§9.5 无法判定，4.5 那一句的处置交评审）。同机重置重入与 local-path 在三种一级系统上通过 §16 的测试。RFC 0004 §23 追加的 **§10 复核触发“重新评估 Cilium”**，把握低：Ubuntu 的 nftables 数据面上节点刚加入后出现过 NetworkPolicy 不符（iptables 数据面同样出现），其余一级系统没有跑。与 `kk upgrade cluster` 相比（只记录）：端点中断量级相同，重入要重建每台上的 Pod、就地升级不动 Pod；失败时就地升级不少节点但留下版本混杂的节点，重入先少一台节点 |

## 1. 要回答的问题

照录总体设计 11.1 第 1 项：

- provider 复用上游、贡献上游，还是自研。
- etcd 补丁版本是装机时指定，还是升级前补升。
- 控制面端点如何取值；节点侧能否、何时改指本地代理。
- 成员集群的单控制面就地升级是否与 hub 同等支持。
- 另记录：同机重置重入与 `kk upgrade cluster` 相比的中断时间与失败恢复差异。

第一段回答第一问。后四问由第二段回答（第 11 节）。

## 2. 事先定下的判定标准

### 2.1 第一问（第一段）

总体设计 11.1 第 1 项（照录）：

> 出现下列任一情况即自研，只沿用主机池与认领模型；另记录 k0smotron main 依赖 cluster-api v1.13.6 对 v1.14 / v1.15 的影响。
> - 需要 fork 才能满足 v1beta2 契约。
> - CABPK（Cluster API 的 kubeadm bootstrap provider）引导数据中文件与命令以外的段落不被执行。
> - 清理必须长期保留 SSH 凭据，不能改造为“SSH 仅引导 + 主机 agent 出站执行”。

RFC 0004 §3.1 把这三条编号为 S1–S3，并给出“fork”的定义（照录）：

> **“fork”的定义**（S1、S5、S6 共用）：修改上游代码，或以补丁形式维护上游代码。只经上游公开的 API 与 CRD 交互的独立控制器（§3.2 复用一栏里的 `Host`、`HostPool`、`HostTask` 与主机 agent）算“外挂”，不算 fork。

RFC 0004 §3.1 另追加 S4–S6，并建议把 S2 改为记录项（照录追加的三条，“为什么”一栏从略）：

> | S4 | 装机本身（含每次重入时的引导）必须经 SSH 执行 | … |
> | S5 | 不 fork 就实现不了“释放的主机只能被同一节点池的新 Machine 认领”（§4.4 的预留规则） | … |
> | S6 | 不 fork 就区分不了“重入”与“回收”两种清理语义 | … |

RFC 写明这些追加“建议在验证开始前由 C 线确认后并入 11.1 第 1 项”，总体设计尚未并入。按约定以总体设计的写法判定：本文按 S1–S3 判定，S2 仍计入；S4–S6 只作记录（6.2 节）。两份文档在 S1–S3 上没有相抵之处。

### 2.2 其余四问（第二段）

总体设计 11.1 第 1 项“做什么”（照录）：

> - 升级含 1.36 → 1.37 经同机重置重入，etcd 取 3.6.8 与 3.6.11 及以上两种起点（kubeadm 从 1.36 直升 1.37 的行为调研未核实）。
> - 同机重置重入与默认本地卷的组合。
> - 单控制面就地升级与 KubeadmControlPlane 的配合。
> - “按旧版本重入”在 Cluster API 里如何表达；含不用 ClusterClass、直接调低 KubeadmControlPlane 的 `spec.version` 时控制器的实际行为（准入不拦，控制器对降级滚动的表现没有查到上游文档或测试；调研 12 第 5 条）。

总体设计对这四问没有写判定标准，只要求回答，并写明“其余问题的结论写进‘已有主机 provider 与集群生命周期’RFC”。RFC 0004 为它们写了更细的标准，本文按 RFC 的标准判定（照录，出处 RFC 0004）：

§8.2 etcd 版本策略：

> A 与 B 的取舍只看下面两条：都成立取 A，否则取 B。
> 1. kubeadm 1.36 配钉住的 3.6.x 补丁装机成功，etcd 运行版本等于钉住的版本。
> 2. 1.36 → 1.37 经同机重置重入成功，滚动期间 3.6.x 与 3.7.x 成员混跑正常；hub 上用 `kubeadm upgrade` 的路径同样成功（§17.4）。
>
> 第 3 条单独决定 B 的插入滚动能否保留，不参与 A 与 B 的取舍：
> 3. 起点为 3.6.8 时，B 的插入滚动能把成员升到 3.6.11 及以上，之后 1.37 的升级成功（11.1 第 1 项要求两种起点都跑）。

§12.4 单控制面就地升级（候选 A：暂停后带外执行，再对齐版本）：

> A 在下面五条都成立时作为成员集群单控制面的正式路径（阶段二），与 hub 同等支持。
> 1. 解除暂停后，KubeadmControlPlane 不创建也不删除 Machine，Machine 的 `UpToDate` condition 为真（附录 A 第 9 条）。
> 2. 连续两个次版本都成立。验证 1 内用验证期可用的版本跑 1.35 → 1.36 → 1.37（1.35 只作测试起点）；1.37 → 1.38 在 Cluster API 正式支持 1.38 之后补跑，作为阶段二把 A 转为正式路径的条件（§23 的带日期复核）。
> 3. KubeadmControlPlane 之后对 CoreDNS、kube-proxy 与 kubeadm 配置的调谐不出现漂移，或用跳过注解（附录 A 第 8 条）改由平台管理且结果正确。
> 4. etcd 数据完好，工作负载在升级期间不被重建（控制面短暂不可用是预期）。
> 5. 窗口期内 MachineHealthCheck 不触发修复。
>
> 不成立时：B 只给开启实验特性的集群；支持矩阵维持总体设计 4.5 的现状。

§12.6 回滚：

> 直接调低 KubeadmControlPlane 的 `spec.version` 后，控制器逐台以旧版本重入、etcd 保持多数派、Machine 最终都标为最新，即取 R-a；否则取 R-b。

§9.5 节点本地代理（P2 何时可以打开）：

> 1. `kubeadm join` 与重入之后，主机 agent 改写的 kubelet kubeconfig 能被确定性地重新改写，或 kubeadm 不覆盖它。
> 2. KubeadmControlPlane、CABPK 对改写没有冲突（不触发 rollout）。
> 3. 所选 CNI 能用本地地址访问 apiserver。
> 4. 关掉一台控制面，工作节点 kubelet 在 30 s（初值）内恢复连接；控制面端点故障时集群内访问不受影响。
>
> 全部满足：在阶段二作为集群模板的可选项提供……不满足：维持 P1。

§16 存储驱动的重入测试（测试定义第 3、4 条）：

> 3. 断言：节点名不变；Pod 回到 N 并 Ready；数据校验和一致；集群里没有多出或少了 PV、PVC、驱动自己的卷对象；主机上没有孤儿卷或孤儿目录（对照驱动的数据目录）。
> 4. 另跑一个负向用例：重入窗口内删除一个 PVC，记录驱动在主机上留下了什么……结果写进文档，作为已知限制或修复项。

§10 默认 CNI 的复核标准（全文照录；§23 验证 1 的候选表列为“§10 Calico nftables 数据面的复核：维持 Calico / 重新评估 Cilium”，工作假设“维持”）：

> **复核标准**（验证 1 的装机矩阵里同时跑 Calico 的 nftables 数据面；出现任一条即重新评估 Cilium，不退回 iptables 模式而不改总体设计 4.5）：
> 1. 任一一级系统（Ubuntu 24.04、Rocky 9、Alma 9、Debian 13）上装机或扩缩失败，且不是平台自身的问题。
> 2. 同机重置重入后，残留的接口、规则或目录使重新加入失败，且清理清单不能覆盖。
> 3. 1.36 → 1.37 的升级期间，在没有被排空的节点之间每秒探测一次 Pod 到 Pod 与 Pod 到 Service 的连通，任一次中断超过 5 s（初值）；或 NetworkPolicy 的预期结果（允许与拒绝各一组）出现一次不符。

本文初版只照录了第 3 条并标为“只作记录”，第 1、2 条没有列，§23 的这一行也没有给结论。RFC 没有这个限定，属于漏列标准；复核后改为照录全文，并在 nftables 数据面上补做（11.9）。

§23 另追加 V1–V9 九个验证点，RFC 写明“建议并入 11.1 第 1 项的‘做什么’”，与 S4–S6 一样总体设计尚未并入。本文做了 V4（11.7、11.9）与 V9（11.8）；V2（无默认路由）没有做；V1、V3、V5–V8 不在本次范围。三者都列为待做（第 9 节）。

两份文档相抵之处：RFC 0004 §9.1 建议 11.1 第 1 项不再把“控制面端点如何取值”列为要回答的问题，总体设计仍列着。按约定照总体设计回答（11.6）。“kk 对照”在 RFC 0004 §23 V9 写明“只记录，不判定”，与总体设计一致。

## 3. 环境与版本

### 3.1 位置与环境因素

| 项 | 内容 |
|---|---|
| 运行位置 | 验证服务器（VMware 虚拟机，Ubuntu 26.04，内核 7.0，16 vCPU）。管理集群是其上的 kind 集群 `v01-mgmt`；工作负载集群跑在 `hack/lab` 建的 KVM 虚拟机上 |
| 嵌套虚拟化 | KVM 跑在 VMware 之上，虚拟机固件是 UEFI（`hack/lab` 的约定）。下文的用时只作量级参考，每项只测了一次；服务器同时在跑其他验证项，负载在 18–35 之间 |
| 虚拟机 | 每种系统 4 台（3 台作控制面池、1 台作工作节点池），每台 2 vCPU、4 GiB、40 GiB；同一时间只开一种系统的 4 台。网络是 `matr-lab`（libvirt NAT，10.70.1.0/24，有默认路由与外部 DNS）。控制面端点是 kube-vip 的 VIP 10.70.1.5 |
| 镜像站 | `registry.k8s.io` 在服务器上只能访问到重定向入口，后端的 `*-docker.pkg.dev` 连不上。凡 `registry.k8s.io` 的镜像，先在能直连的机器上读出上游清单 digest（`host/upstream-digests.sh`），再在服务器上按这个 digest 从 `k8s.m.daocloud.io` 拉取、打回上游的名字（`host/mirror-pull.sh`），拉到后再核对一次 digest。`quay.io`、`ghcr.io` 直接按 digest 拉取；Docker Hub 的镜像（第二段）经 `docker.m.daocloud.io` 按 digest 拉取。工作负载集群的镜像在服务器上拉一次，导出成归档分发到虚拟机，导入后逐个核对 digest。第二段另发现：虚拟机经 NAT 能直接从 `registry.k8s.io` 拉到镜像（11.5 F1），拉到的 digest 与上游一致 |
| GitHub release 资产 | 服务器上太慢，在这台 Mac 上下载，用 GitHub release API 公布的 `digest` 或上游的校验和文件核对后复制到服务器 |
| 网络上的改动 | 服务器 `FORWARD` 链最前面加了一条放行：源为管理集群所在的 docker 网络 `v01-kind`（172.31.101.0/24），目的为 10.70.1.0/24。原因是 libvirt 的 `LIBVIRT_FWI` 拒绝从别的网段新建到 `matr-lab` 的连接，而管理集群里的控制器要 SSH 到主机、访问工作负载集群的 VIP。S3 原型另在 10.70.1.1:20101 起过一个 TCP 转发（docker 29 在 raw 表里丢弃从别的网卡直接发往容器地址的包，虚拟机连不到 kind 节点），实验结束后已停。没有改 `ens160`、默认路由与 libvirt 的网络定义 |

### 3.2 上游组件

| 组件 | 版本 | 来源与核对 |
|---|---|---|
| kind | v0.33.0 | 服务器已装 |
| 管理集群节点镜像 | `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5` | kind v0.33.0 发布说明列出的镜像与 digest；服务器本地已有，镜像 ID 与之一致 |
| Cluster API core、kubeadm bootstrap、kubeadm control-plane | v1.14.4 | GitHub release 的 `core-components.yaml`、`bootstrap-components.yaml`、`control-plane-components.yaml`、`metadata.yaml`，sha256 与 release API 公布的 digest 一致（`mgmt/artifacts.sha256`）。镜像 `registry.k8s.io/cluster-api/{cluster-api-controller,kubeadm-bootstrap-controller,kubeadm-control-plane-controller}:v1.14.4`，digest 依次为 `sha256:ee7b274a…bd26`、`674dd5e6…3e62`、`49f5cc1a…befc`（全文见 `host/images.lock`）。第二段读的源码取自 Go 模块代理上的同版本模块，API 类型（另一个模块）读的是 tag 下的文件 |
| clusterctl | v1.14.4 | GitHub release 的 `clusterctl-linux-amd64`，sha256 与 release API 一致。用本地仓库（`file://`）安装，关掉版本检查 |
| cert-manager | v1.21.3 | clusterctl v1.14.4 的默认版本（`cmd/clusterctl/client/config/cert_manager_client.go`）；`cert-manager.yaml` 的 sha256 与 release API 一致；镜像从 `quay.io/jetstack` 直接拉取 |
| k0smotron infrastructure provider | v2.3.1（2026-10-29） | GitHub release 的 `infrastructure-components.yaml`（sha256 `2ee917da…53ca`）与 `metadata.yaml`，与 release API 一致；镜像 `quay.io/k0sproject/k0smotron:v2.3.1@sha256:e4149f54acf79bc6bcfad86a8790655a461e04bb0b1ffaf6fee066a7c918399e`。源码读的是 v2.3.1 tag；main 另看了 `go.mod`（提交 `aa74bca`，2026-11-13）。它依赖的 SSH 库 rig v0.21.11 读的是 Go 模块代理上的同版本源码 |
| Kubernetes（工作负载集群） | v1.35.10、v1.36.6、v1.37.2 | `kubeadm`、`kubelet`、`kubectl` 取自 dl.k8s.io，按同目录的 `.sha256` 核对。默认镜像：v1.35.10 为 etcd `3.6.6-0`、CoreDNS `v1.13.1`；v1.36.6 为 etcd `3.6.8-0`、CoreDNS `v1.14.2`；v1.37.2 为 etcd `3.7.0-0`、CoreDNS `v1.14.6`、pause `3.10.2`。另导入 etcd `3.6.11-0` 作钉住用。v1.35.10 与其镜像是第二段补的（`upgrade/images.extra.lock`） |
| containerd / runc / CNI 插件 / crictl | 2.3.7 / v1.4.4 / v1.10.0 / v1.37.0 | 上游静态二进制（GitHub release），按上游的 `.sha256sum`、`.sha256` 核对；containerd 用上游的 `containerd.service`；kubelet 的单元文件与 kubeadm drop-in 取自 kubernetes/release 的模板 |
| Calico | v3.33.0 | tag 下的 `manifests/calico.yaml`（清单式安装，默认 iptables 数据面、IPIP）；镜像来自 `quay.io/calico` |
| kube-vip | v1.3.1 | `ghcr.io/kube-vip/kube-vip:v1.3.1@sha256:1962f9da…1e33`；静态 Pod 清单由 kube-vip 自己生成（ARP、控制面、选主，租约 15 s），见 `manifests/kube-vip.yaml` |
| local-path-provisioner（第二段） | v0.0.37 | tag 下的 `deploy/local-path-storage.yaml`，未改动，sha256 `9781b39c…dcd65`（`upgrade/artifacts.sha256`）；镜像 `docker.io/rancher/local-path-provisioner:v0.0.37@sha256:e757967a…0a86f` |
| busybox（第二段，测试负载与 local-path 的 helper Pod） | 1.37.0 | `docker.io/library/busybox:1.37.0@sha256:a7dbc319…289ec`；helper Pod 用的 `busybox:latest` 在主机上打成同一份 |
| HAProxy（第二段，§9.5 P2 原型） | 2.8.30-0ubuntu0.24.04.2 | Ubuntu 24.04 软件源（工作节点上 `apt-get install`） |
| KubeKey（第二段，对照组） | v4.0.10（2026-11-13） | GitHub release 的 `kubekey-v4.0.10-linux-amd64.tar.gz`，sha256 `4c0a57c3…3fd6`，与 release API 及 `kubekey_v4.0.10_checksums.txt` 一致；源码读的是 Go 模块代理上的同版本模块。另预置了 etcd `v3.6.8` 二进制包（sha256 `cf9cfe91…a693`，与 etcd 的 `SHA256SUMS` 一致）与 containerd `2.3.7` 的静态构建包（sha256 `828db4f3…5a33`，与 release API 一致）。kk 在容器里运行，基础镜像 `docker.io/library/ubuntu:24.04@sha256:2198e4c6…caf5`（经 `docker.m.daocloud.io` 按 digest 拉取） |

### 3.3 一级系统

| 系统 | 镜像（`hack/lab`） | 内核 | 主机准备的差异 |
|---|---|---|---|
| Ubuntu 24.04.5 LTS | `release-20261017` | 6.8.0-147-generic | 无 |
| Rocky Linux 9.8 | `20260525.0` | 5.14.0-687.10.1.el9_8.0.1 | SELinux 改为 permissive；`sudo` 的 `secure_path` 不含 `/usr/local/bin`，主机上的脚本要自己补 `PATH`（5.5 第 8 条）；kubeadm 预检对这个内核报告警 `SystemVerification`（不在它列的 5.x LTS 之内），不阻断 |
| Debian 13 | `20261111-2659` | 6.12.116+deb13-cloud-amd64 | 无 |

## 4. 做了什么

原型都在分支的 `spikes/01-host-provider/` 下，服务器上的工作目录是 `~/validations/v01/`。原型没有改上游代码，也没有改脚手架。

### 4.1 第一段

| 步骤 | 做什么 | 代码 |
|---|---|---|
| 1 | 建管理集群 `v01-mgmt`（kind 单节点，单独的 docker 网络 `v01-kind`，apiserver 只在服务器的 127.0.0.1:20100 上发布），加 3.1 节所述的转发放行，用 clusterctl 本地仓库装 cert-manager、Cluster API core、kubeadm 两个 provider 与 k0smotron 的 infrastructure provider | `mgmt/up.sh`、`mgmt/artifacts.sha256` |
| 2 | 镜像按上游 digest 经镜像站拉进服务器 containerd 的 `v01` 命名空间，导出归档 | `host/upstream-digests.sh`、`host/images.lock`、`host/mirror-pull.sh`、`host/build-image-cache.sh` |
| 3 | 每种系统建 4 台虚拟机，打 `clean` 快照；把一把专用 SSH 公钥 `v01-capi` 加进 `authorized_keys`；在 RemoteMachine 的流程之外准备主机（containerd、kubeadm 等，导入镜像并核对 digest），打 `v01-prep` 快照 | `host/authorize.sh`、`host/push-host.sh`、`host/prep.sh` |
| 4 | 生成 Cluster API 对象：`Cluster`、`RemoteCluster`、`KubeadmControlPlane`、`KubeadmConfigTemplate`、`MachineDeployment`、两个 `RemoteMachineTemplate`（控制面池、工作节点池）、每台主机一个 `PooledRemoteMachine` 与 SSH 密钥 Secret；KubeadmConfigSpec 里另放 S2 的探针段落 | `manifests/render.sh`、`manifests/files/` |
| 5 | 每种系统依次：1 控制面 + 1 工作节点 → 扩到 3 控制面 → 缩到 1（清理）→ 再扩到 3（清理过的主机再认领）→ 工作节点缩到 0 再扩到 1 → 删除集群；每步之后在主机上取证；做完恢复到 `v01-prep` 并关机 | `run/lifecycle.sh`、`run/hosts.*`、`host/hostcheck.sh` |
| 6 | S3 的三个实验（只在 Ubuntu 上做）：删掉 SSH Secret 后缩容；撤销主机上的公钥后缩容；“SSH 仅引导 + 主机 agent 出站执行清理”的原型 | `s3/hook.sh`、`s3/agent.sh`、`s3/setup-agent.sh`、`s3/relay.py` |

清理脚本（`cleanUpCommands` 指向它）在三轮之间改过两次，三种系统各用一版：Ubuntu 用第 1 版（`manifests/files/v01-cleanup.v1.sh`），Rocky 用第 2 版（`v01-cleanup.v2.sh`），Debian 用第 3 版（`v01-cleanup.sh`）。改动的原因见 5.5 第 6、7 条。第二段全部用第 3 版。

### 4.2 第二段

第二段的代码在 `upgrade/` 与 `kubekey/` 下。仍是 RemoteMachine + CABPK + KubeadmControlPlane，没有改上游代码。与第一段相比的三处补充：

- **按 Machine 的版本切换主机上的二进制**。RemoteMachine 不把 `Machine.spec.version` 传到主机，CABPK 的 join 数据里也没有版本（`bootstrap/kubeadm/pkg/cloudinit` 的模板不用 `KubernetesVersion`）。`upgrade/files/v01-pre-kubeadm.sh` 按角色取：工作节点读引导模板写下的 `/etc/v01/k8s-version`（每个版本一个模板）；首台控制面读 init 配置的 `kubernetesVersion`；其余控制面用 join 配置里的引导令牌读集群的 `kubeadm-config`（CA 按 `caCertHashes` 核对）。这样控制面换版本不需要改 kubeadmConfigSpec。
- **同机重置重入**。KubeadmControlPlane 三副本时 `maxSurge: 0`；MachineDeployment `maxSurge: 0`、`maxUnavailable: 1`。每个池的主机数等于副本数，被删除的 Machine 释放的主机就是新 Machine 唯一能认领的主机。
- **测量**。`upgrade/watch.sh` 每 5 s 记录 Machine、节点、各控制面主机本机 etcd 成员的 `/version`；`run.sh probe` 从服务器每 1 s 访问一次控制面端点的 `/readyz`；工作负载集群里一个 Pod 每 1 s 经 Service 名访问一次分布在所有节点上的 echo（`upgrade/workload.sh`）；`upgrade/outages.sh` 统计中断段。

| 运行 | 系统 | 起点 | 做什么 | 代码 |
|---|---|---|---|---|
| ua | Ubuntu | 1.36.6，etcd 钉 3.6.11-0，3 控制面 + 1 工作节点 | 装 local-path 与测试负载；控制面经重入升到 1.37.2（etcd 改钉 3.7.0-0）；工作节点池经重入升到 1.37.2，重入窗口内删一个 PVC；再按旧版本重入：先降工作节点池（被阻断，见 11.4），再把 KubeadmControlPlane 直接调低到 1.36.6 | `upgrade/render.sh`、`run.sh`、`workload.sh`、`jobs/reentry.sh` |
| ub | Ubuntu | 1.36.6，etcd 默认 3.6.8 | 控制面经重入直接升到 1.37.2（etcd 用 1.37 默认的 3.7.0） | 同上 |
| uc | Ubuntu | 1.36.6，etcd 默认 3.6.8 | 先插入一轮只改 etcd 的控制面滚动（3.6.11-0，§8.2 候选 B），再经重入升到 1.37.2（3.7.0-0） | 同上 |
| uh | Ubuntu | 1.36.6，etcd 钉 3.6.11-0，3 控制面 + 1 工作节点 | 暂停 Cluster，三台控制面逐台 `kubeadm upgrade apply` / `upgrade node` 到 1.37.2（etcd 3.7.0-0），对齐版本后解除暂停（§12.4 A 的三控制面形态，也是 §17.4 hub 的流程）；之后做 §9.5 P2 的原型：工作节点 kubelet 改指本机 HAProxy，硬关 VIP 持有者，P1 再做一次对照 | `upgrade/inplace.sh`、`jobs/inplace.sh`、`localproxy.sh`、`lease-gaps.sh` |
| us | Ubuntu | 1.35.10，1 控制面 + 1 工作节点，带 MachineHealthCheck | §12.4 A：1.35.10 → 1.36.6 → 1.37.2 两跳就地升级；两次故障注入（F1 目标版本镜像缺失；F2 工作节点重入时二进制缺失）；工作节点池经重入升到 1.37.2 | `jobs/single-cp.sh` |
| kk | Ubuntu（回到 `clean` 快照） | KubeKey 装 1.36.6，3 控制面 + 1 工作节点 | `kk upgrade cluster` 到 1.37.2，同样的探测 | `kubekey/` |
| ra、da | Rocky 9、Debian 13 | 同 ua | 控制面与工作节点池经重入升到 1.37.2，带 local-path | 同 ua |
| us2a（复核后补做） | Ubuntu（干净主机） | 1.36.6，etcd 默认 3.6.8，1 控制面 + 1 工作节点，带 MachineHealthCheck | §12.4 A 原样（第 6 步只改 `spec.version`）就地升到 1.37.2 | `jobs/single-cp-rerun.sh` |
| us2b（复核后补做） | Ubuntu（干净主机） | 1.35.10，etcd 钉 3.6.6-0，其余同 us2a | 改过的 A（另对齐每台 KubeadmConfig 的 etcd `imageTag` 与按版本写入的特性门控）：1.35.10 → 1.36.6（3.6.11-0）→ 1.37.2（3.7.0-0） | `jobs/single-cp-rerun.sh`、`inplace.sh`（`ALIGN=1`） |
| un（复核后补做） | Ubuntu（干净主机） | 1.36.6，etcd 钉 3.6.11-0，3 控制面 + 1 工作节点，kube-proxy nftables 模式 + Calico nftables 数据面 | §10 复核标准：控制面 3 → 1 → 3，控制面与工作节点池经重入升到 1.37.2；期间每秒探测各节点之间 Pod 到 Pod、Pod 到 Service 与 NetworkPolicy 的允许、拒绝 | `run.sh`（`NFT=1`）、`jobs/nft.sh`、`netprobe.sh`、`netprobe_analyze.py` |

第二段的提交：9f4808c（重入升级的原型：版本切换、local-path、探测）、0e016d0（就地升级的运行脚本、本机代理、故障注入、KubeKey 对照）、20ab5ac（负向用例的修正）。复核后补做的提交：4ed460c（单控制面重跑、nftables 数据面、探测与对照，11.11、11.9）。第二段改了第一段的两处：`env.sh` 的 `K8S_VERSIONS_STAGED` 可以覆盖，`host/mirror-pull.sh` 补了 Docker Hub 经 `docker.m.daocloud.io` 的一支；都向后兼容。

## 5. 结果（第一段）

### 5.1 装机、扩缩、清理

三种系统、全部步骤都没有改上游代码。用时从改副本数（或创建对象）起算，到 Machine 全部 Running、节点 Ready 为止。

| 步骤 | Ubuntu 24.04 | Rocky 9 | Debian 13 |
|---|---|---|---|
| 1 控制面 + 1 工作节点（含装 Calico） | 成功，184 s（首台控制面 Running 90 s） | 成功，144 s（116 s） | 成功，141 s（99 s） |
| 扩到 3 控制面 | 成功，226 s；etcd 3 个成员 | 成功，188 s；etcd 3 个成员 | 成功，301 s；etcd 3 个成员 |
| 缩到 1 控制面（经 SSH 清理） | 成功，149 s | 成功，84 s | 成功，65 s |
| 清理过的主机再认领，扩回 3 控制面 | 成功，181 s | 成功，但用了 1053 s：被释放的 rocky9-1 上留着 VIP，`kubeadm join` 的发现阶段三次各等约 5 分钟后失败；手工删掉 VIP 后约 2.5 分钟加入（5.5 第 6 条） | 成功，226 s（第 3 版清理在 debian13-1 上删掉了残留的 VIP） |
| 工作节点缩到 0、再扩到 1 | 在 S3 实验里做，见 5.3 | 成功，32 s / 63 s | 成功，43 s / 74 s |
| 删除集群 | 成功，709 s，其中约 10 分钟是 S3 原型的钩子控制器崩溃造成的等待（5.3 实验 C） | 成功，42 s | 成功，53 s |
| providerID | kubelet 的 `--provider-id`（模板占位符，主机上替换） | 不设，由 k0smotron 的 `ProviderIDController` 补写 | 同 Rocky |

集成上补的几处，都用 CABPK 的 `files` 与前后命令完成：

| 事项 | 做法 | 原因 |
|---|---|---|
| 主机准备 | 在 RemoteMachine 之外用脚本准备（`host/prep.sh`） | RemoteMachine 不准备主机，CABPK 的引导数据假定 kubeadm、kubelet、containerd 已在主机上 |
| 节点 IP | `kubeletExtraArgs` 里放占位符，由 `preKubeadmCommands` 按本机地址替换 | CABPK 的模板对每台机器相同，而 RemoteMachine 不做 jinja 渲染，`{{ ds.meta_data.* }}` 一类写法用不了 |
| providerID | 两种做法都通过（见上表）。`ProviderIDController` 随 infrastructure provider 一并启用（`cmd/main.go`），按节点名、`k0smotron.io/machine-name` 标签或地址匹配节点后补写 Node 的 `spec.providerID` | Cluster API 按 providerID 把 Machine 与 Node 对上 |
| kube-vip | 清单放在 `files` 里，网卡名在主机上替换；首台控制面 init 期间用 `super-admin.conf`，init 后改回；其余控制面 join 之后再放进静态 Pod 目录 | kubeadm ≥ 1.29 的已知要求 |
| 清理 | `PooledRemoteMachine.spec.machine.cleanUpCommands` 指向 `files` 写下的清理脚本 | 引导不是 k0s 时，RemoteMachine 只执行 `cleanUpCommands`，不设就什么也不做（`ssh_provisioner.go` 的 `Cleanup`） |

### 5.2 CABPK 引导数据里文件与命令以外的段落（S2）

KubeadmConfigSpec 里放了五种探针：`bootCommands`（`touch /var/tmp/v01-probe-bootcmd`）、`users`（用户 `v01probe`）、`ntp`（服务器 10.70.1.1）、`diskSetup`（在 `/dev/vdz` 上建卷标 `v01probe` 的 ext4）、`mounts`（`tmpfs` 挂到 `/mnt/v01-probe`）。CABPK 生成的引导数据 Secret（`format: cloud-config`）里，控制面与工作节点的顶层键都是：

```
write_files: bootcmd: runcmd: ntp: users: disk_setup: fs_setup: mounts:
```

每台主机引导之后、每次清理之后都核对一遍（`host/hostcheck.sh` 的“S2 探针”一节），三种系统的控制面与工作节点结果相同：

| 段落 | 核对方法 | Ubuntu 24.04 | Rocky 9 | Debian 13 |
|---|---|---|---|---|
| `bootcmd` | 标记文件是否存在 | 没有执行 | 没有执行 | 没有执行 |
| `users` | 用户是否存在 | 没有执行 | 没有执行 | 没有执行 |
| `ntp` | chrony / timesyncd 配置里有没有 10.70.1.1 | 没有执行 | 没有执行 | 没有执行 |
| `disk_setup` / `fs_setup` | 有没有该卷标 | 没有执行 | 没有执行 | 没有执行 |
| `mounts` | `/etc/fstab` 有没有该项 | 没有执行 | 没有执行 | 没有执行 |
| `write_files`、`runcmd` | kubeadm 配置、前后命令的日志、哨兵文件 | 执行了 | 执行了 | 执行了 |

源码（v2.3.1）与之一致：控制器把引导数据按 YAML 解进只有两个字段的结构 `InputProvisionData{Files yaml:"write_files"; Commands yaml:"runcmd"}`（`internal/provisioner/provisioner.go`、`internal/controller/infrastructure/remote_machine_controller.go`），其余键在解析时丢掉，没有报错、没有 condition、没有日志。另两点只读了源码、没有运行：不做 jinja 渲染；`format: ignition` 的引导数据同样按 YAML 解析，解不出文件与命令，最后因找不到哨兵文件而失败。

### 5.3 清理与 SSH 凭据（S3）

源码（v2.3.1）里的清理路径：每次调谐都先读 `sshKeyRef` 指向的 Secret（`getSSHKey`），读不到就报错重试，走不到删除分支；删除分支里 `Cleanup` 先用这把密钥建 SSH 连接，再执行 `cleanUpCommands`；`Cleanup` 出错只记日志，随后照样把主机放回池（`returnMachineToPool`）、去掉 finalizer。Ubuntu 上做了三个实验：

| 实验 | 做法 | 看到的 |
|---|---|---|
| A：Secret 被删 | 删掉工作节点所用的 Secret `ssh-ubuntu2404-4`，再把 MachineDeployment 缩到 0 | RemoteMachine 带着 finalizer 卡在删除中（删除时间戳 16:45:59），日志反复报 `secrets "ssh-ubuntu2404-4" not found`。Secret 一删，这台已就绪的 RemoteMachine 也开始报同样的错。恢复 Secret 后不会立刻继续：k0smotron 不监视 Secret，重试已退避到约 11 分钟，16:56:57 才重新调谐，执行清理、放回池 |
| B：凭据失效 | Secret 还在，把公钥从主机的 `authorized_keys` 删掉，再缩到 0 | 日志 `Failed to cleanup RemoteMachine … ssh: unable to authenticate`，约 11 秒删除完成，`PooledRemoteMachine` 变为 `reserved: false`。主机实际没有清理：kubelet 仍在运行，7 个容器，171 条 KUBE-/cali- 规则，`/etc/kubernetes/kubelet.conf` 仍在（还持有加入集群的凭据）。恢复公钥后扩到 1，这台“空闲”主机被认领，`kubeadm join` 预检失败（`kubelet.conf already exists`、`Port 10250 is in use`、`pki/ca.crt already exists`），Machine 停在 Provisioning；人工清理后约 2 分钟加入 |
| C：SSH 仅引导，清理由主机 agent 出站执行 | 外挂控制器 `s3/hook.sh` 给落在“装了 agent 的主机”上的 Machine 加注解 `pre-terminate.delete.hook.machine.cluster.x-k8s.io/v01-hostagent`；Machine 删除走到 `WaitingForPreTerminateHook` 时，在该主机的任务对象（ConfigMap `hosttask-<名>`，agent 的身份只能 get、patch 这一个）上写 `reset`，等 agent 回报完成再去掉注解。主机上的 `s3/agent.sh` 只做出站轮询，不监听端口。两台空闲的控制面主机的 `PooledRemoteMachine` 去掉 `cleanUpCommands`，扩容引导完成后把它们的 Secret 的值清空、从 `authorized_keys` 删掉公钥，再缩容（用 `cluster.x-k8s.io/delete-machine` 注解指定删这两台） | 两台都由 agent 完成清理（各约 12–17 s）。KubeadmControlPlane 自己的 `kcp-cleanup` 钩子按 Kubernetes ≥ 1.31 的规则等外挂钩子去掉之后才执行，缩容完成，KubeadmControlPlane 报告 1/1 可用。RemoteMachine 自己的清理报 `failed to parse ssh key`，只记日志，删除照常完成；主机放回池时已是干净的。随后删除整个集群时，这两台同样由 agent 清理。第二台在缩容时多等了约 10 分钟，删除集群时又停了约 10 分钟，原因都在原型（agent 没有重启到新配置；钩子控制器在某个 Machine 消失时退出），不是上游的行为。这也说明钩子方式在外挂控制器或 agent 不在时会一直等，不会跳过清理 |

实验 C 能成立，依赖 v2.3.1 的两处现有行为（复核意见 r01-04 指出）：

- **Secret 对象必须还在**。`getSSHKey` 在删除分支之前执行（`remote_machine_controller.go` 第 204–208 行），读不到就重试，走不到清理与放回池（实验 A）。实验 C 因此只清空了 Secret 的值，没有删对象。
- **RemoteMachine 自己的清理失败被吞掉**。第 231–239 行：`Cleanup` 出错只记日志，照样放回池、去掉 finalizer。实验 C 里 `failed to parse ssh key` 就是这样被忽略的。这正是 5.5 第 3 条列为缺陷的“清理失败也放回池”。

所以“可以外挂改造”只对 v2.3.1 的现有行为成立。上游若修正第 3 条缺陷（清理失败就不去 finalizer），实验 C 的做法会把删除卡住。“清理不需要 SSH 凭据”与“清理成功才放回池”这两条，在不改上游代码时不能同时满足。

实验 C 还看到一点，属于 S4：两台主机放回池后再扩容，RemoteMachine 认领其中一台时报 `failed to provision RemoteMachine: failed to parse ssh key: … no key found`，Machine 停在 Provisioning，直到恢复 Secret 与公钥。也就是说，清理可以不再需要 SSH 凭据，但每一次认领都要重新经 SSH 引导。

### 5.4 v1beta2 契约（S1）

| 契约项 | k0smotron v2.3.1 | 证据 |
|---|---|---|
| clusterctl 契约版本 | `metadata.yaml` 里 2.0–2.3 为 `contract: v1beta2` | clusterctl v1.14.4 安装时没有契约告警 |
| CRD 契约标签 | `remotemachines`、`remotemachinetemplates`、`remoteclusters` 等同时带 `cluster.x-k8s.io/v1beta1: v1beta1` 与 `cluster.x-k8s.io/v1beta2: v1beta2`，存储版本 `v1beta2` | 管理集群上读出 |
| InfraMachine | 必选的 `spec.providerID`、`status.initialization.provisioned` 已实现；可选的 `status.addresses`（SSH 地址写为 ExternalIP）、conditions、pausing（`paused.EnsurePausedCondition`）已实现 | `api/infrastructure/v1beta2/remote_machine_types.go`、控制器源码；运行中 Machine 正常进入 Running |
| InfraCluster | `RemoteCluster` 置 `status.initialization.provisioned`；端点取用户在 `Cluster` 上填写的值 | `cluster_controller.go`；运行中 `RemoteCluster` 为 Ready |
| 与 core 版本的配合 | v2.3.1 的 `go.mod` 依赖 `sigs.k8s.io/cluster-api v1.13.6`，main 在 2026-11-13 仍是 v1.13.6；与 v1.14.4 的 core 与 kubeadm 两个 provider 配合，三种系统的全部步骤都通过，日志里没有契约相关的错误 | 管理集群日志 |

调研 01 第 5 条与 RFC 0004 §3.1 写的“RemoteMachine 自身的 API 版本为 v1beta1”已经过时：v2.0 起 k0smotron 的 API 有 v1beta2，release 里另附转换工具 `convert-v1beta1-to-v1beta2`。

### 5.5 运行中另外看到的

| # | 现象 | 证据 | 影响 |
|---|---|---|---|
| 1 | **不校验主机密钥**。k0smotron 把 rig 的 known_hosts 路径固定为 `/dev/null`，rig v0.21.11 对这个路径直接返回 `InsecureIgnoreHostKeyCallback`；RemoteMachine 的 API 里也没有主机密钥字段 | `ssh_provisioner.go` 的 `init()`；rig 的 `pkg/ssh/hostkey/callbacks.go` | 与 RFC 0004 §5.4“主机密钥指纹必填”相抵，要满足只能改上游代码 |
| 2 | **同一台主机的清理常执行两次**。第一次调谐清理完、放回池、去掉 finalizer 后，一次基于旧缓存的调谐又执行一遍清理，随后报 `no pooled machine found` 与 `not found` | 第一段三种系统都出现，控制面与工作节点都有：Ubuntu 3 次、Rocky 4 次、Debian 5 次（控制器日志里同一 Machine 有两条 `Cleaning up remote machine...`，第二条紧接在第一次执行结束之后；主机上的清理日志也是两条 `cleanup start`）。第二段前三轮（ua、ub、uc）的重入里又出现 7 次（11.7） | 清理命令必须可重复执行。主机在第一次放回池之后、第二次清理之前若已被另一台 Machine 认领，第二次清理会清掉新装的节点。第二段的重入里第二次清理都在新引导开始前约 17–20 s 结束，没有撞上（11.7） |
| 3 | **清理失败也放回池**（实验 B） | 5.3 | 池里的“空闲”主机可能仍在运行 kubelet、持有集群凭据；下一次认领时 join 失败，要人工处理 |
| 4 | **Secret 变化不触发调谐**（实验 A） | 5.3 | 凭据恢复后要等退避，本次约 8 分钟 |
| 5 | **Job 方式的引导**（`spec.provisionJob`）创建 Job 后立即视为引导成功：`Provision` 建完 Job 直接返回，监视 Job 的 goroutine 什么也不做，也不检查哨兵文件；`Cleanup` 是空操作。Job 里调用的命令默认是 `ssh`、`scp`，但这是可配置字段（`ProvisionJob.sshCommand` / `scpCommand`，kubebuilder 默认值 `ssh` / `scp`），Job 模板（镜像、容器）也由用户提供 | `api/infrastructure/v1beta2/remote_machine_types.go` 第 114–122 行、`job_provisioner.go`，只读源码，没有运行 | 命令可以换成经主机 agent 出站中转的外挂程序（推断，没有做），所以“Job 里也是 SSH”不是它不能替代 SSH 的原因。真正的原因是它不等引导完成、不清理：要作为正式路径必须改上游代码 |
| 6 | **VIP 留在被释放的主机上**。kube-vip 的静态 Pod 被强制停掉时不收回 VIP。Rocky 一轮（第 2 版清理先强制删 Pod）缩容后，rocky9-1 上留着 10.70.1.5/32，与新的持有者争 ARP；这台主机再被认领时连不上 VIP，`kubeadm join` 的发现阶段三次超时。Ubuntu 一轮删除集群后，有两台主机也留着 VIP。第 3 版清理删掉残留的 VIP，Debian 一轮在 debian13-1 上实际删掉了一次，再认领正常 | `hostcheck.sh` 的 VIP 一行；Rocky 再认领的时间线（5.1） | 与 provider 是谁无关，RFC 0004 §11.2 的清理白名单要包含控制面 VIP |
| 7 | **`kubeadm reset` 之后的其他残留**。第 1 版清理（Ubuntu）留下 `/run/calico/cgroup` 挂载、`tunl0`（ipip 模块）与 CNI 拆除超时的 Pod 沙箱：KubeadmControlPlane 缩容先删最老的控制面，正是 kube-vip 的选主者，它的 etcd 成员被摘掉后 VIP 要等租约过期才转移，期间 `kubeadm reset` 读不到 `kubeadm-config`、Calico 的 CNI 拆除超时。第 2、3 版先删沙箱、再绕过 CRI 从 containerd 删、卸挂载与 ipip 模块，缩容后释放的主机上没有这些残留（VIP 另见第 6 条）；删除整个集群时（apiserver 已不在），每台控制面仍各留 1 个 Pod 沙箱 | 清理日志、`hostcheck.sh` 输出 | RFC 0004 §11.2 白名单与 §23 V4 的输入 |
| 8 | **`sudo` 的 PATH**。Rocky 9 的 `secure_path` 不含 `/usr/local/bin`；RemoteMachine 以 `sudo` 执行命令，放在那里的二进制找不到。kubeadm 本身不受影响（在 `/usr/bin`，v1.37 的预检也不要求 crictl） | 主机准备时 `ctr: command not found`；kubeadm v1.37.2 的 `checks_linux.go` | 主机准备与预检的事项，与 provider 无关 |
| 9 | **认领按名字取第一台空闲主机**，范围是同一命名空间、同一池名；没有“优先认领本节点池刚释放的那台”的语义；`PooledRemoteMachine` 被认领期间 spec 不可改（准入拒绝） | `reservePooledMachineAndPopulateRemoteMachine`、`remote_machine_webhook.go`；运行中再扩容时按名字顺序认领 | S5 的记录（6.2 节） |

## 6. 按判定标准的结果

### 6.1 总体设计的三条（第一问）

| # | 标准 | 判定 | 证据 |
|---|---|---|---|
| S1 | 需要 fork 才能满足 v1beta2 契约 | 不满足（不需要 fork） | 5.4：v2.3.1 的契约版本、CRD 标签、InfraMachine 与 InfraCluster 的必选字段都已按 v1beta2 实现；不改代码，与 Cluster API v1.14.4 配合完成三种系统的全部步骤 |
| S2 | CABPK 引导数据中文件与命令以外的段落不被执行 | 满足（这些段落不被执行） | 5.2：五种段落在三种系统的控制面与工作节点上都没有被执行；源码只解析 `write_files` 与 `runcmd`，其余静默丢弃 |
| S3 | 清理必须长期保留 SSH 凭据，不能改造为“SSH 仅引导 + 主机 agent 出站执行” | 不满足（可以改造） | 5.3：原样使用时清理确实依赖 SSH 凭据（实验 A、B）；但只经 Cluster API 公开的 pre-terminate 钩子加外挂控制器与出站 agent，清理就不再需要 SSH 凭据（实验 C），RemoteMachine 只需留一个不含凭据的 Secret 对象。按 RFC 0004 §3.1 的定义这是外挂，不是 fork。前提是 v2.3.1 的两处现有行为：Secret 对象不能删，RemoteMachine 自己的清理失败被吞掉、照样放回池（5.3 末尾）。所以这一判定只对 v2.3.1 成立，而且与“清理成功才放回池”不能同时满足 |

另记录（总体设计要求）：k0smotron v2.3.1 依赖 cluster-api v1.13.6，main 仍是 v1.13.6。两段在 v1.14.4 上都没有看到契约层面的不兼容；v1.15 没有试（正式版计划 2026-12-08 之后）。

### 6.2 RFC 0004 追加的 S4–S6（只作记录）

| # | 标准 | 观察 |
|---|---|---|
| S4 | 装机本身（含每次重入时的引导）必须经 SSH 执行 | 在效果上成立，依据是 Job 路径不能作正式路径，而不是“Job 里也是 SSH”。源码里 RemoteMachine 只有 SSH 与 Job 两条引导路径。SSH 路径必须用 SSH：运行中清理过的主机再认领时要重新经 SSH 引导，没有凭据就停在 Provisioning（5.3）；第二段的每一次重入（三控制面一轮 3 次、工作节点 1 次）都经 SSH 重新引导。Job 路径里的命令可配置，理论上可以外挂一个经主机 agent 出站中转的程序，不必改上游代码；但它不等 Job 完成就视为引导成功，清理是空操作（5.5 第 5 条），要作为正式路径仍得改上游代码。本文初版写“Job 里执行的也是 ssh”，把默认值当成了限制，复核后更正（r01-03）。RFC 0004 §3.1 的“第 0 步”（读带 tag 的源码判定 S4）本文也做了 |
| S5 | 不 fork 就实现不了“释放的主机只能被同一节点池的新 Machine 认领” | 一部分可以靠配置：每个节点池用自己的池名，主机就只回到这个池。第二段的重入里池内没有别的空闲主机，新 Machine 每次都认领了刚释放的那台（节点名不变）。池里放了空闲主机时会按名字先认领哪台，第二段没有做（推断：按 5.5 第 9 条，不保证回到原主机）。是否必须 fork 没有判定 |
| S6 | 不 fork 就区分不了“重入”与“回收”两种清理语义 | `cleanUpCommands` 每台主机一组，删除时不区分原因（源码）。第二段的升级、降级、删除集群用的是同一份清理脚本：重入时保住了 local-path 的数据目录（11.3），删除集群时同样不会清掉它。用实验 C 的外挂钩子可以按原因下发不同的操作（推断，没有做） |

### 6.3 其余四问（第二段，详见第 11 节）

| 问题 | 依据的标准 | 判定 | 要点 |
|---|---|---|---|
| etcd 补丁版本装机时指定还是升级前补升 | RFC 0004 §8.2 第 1、2 条 | 都满足 → 取 A（装机时钉住） | 11.2 |
| B 的插入滚动是否保留 | §8.2 第 3 条 | 满足 → 保留 | 11.2 |
| 单控制面就地升级与 KubeadmControlPlane 的配合；成员集群是否与 hub 同等支持 | §12.4 五条 | 第 1、2 条不满足（1.35 → 1.36 一跳解除暂停后发起了 rollout；钉住 etcd 时每一跳都会），第 3–5 条满足 → A 原样不成立，支持矩阵维持现状。另记：改过的 A（另对齐 KubeadmConfig）在两跳上五条都满足，各一次 | 11.5、11.11 |
| “按旧版本重入”怎样表达 | §12.6 | 满足 → 取 R-a，带顺序约束 | 11.4 |
| 同机重置重入与默认本地卷 | §16 第 3、4 条 | 第 3 条在 Ubuntu、Rocky 9、Debian 13 上都满足；第 4 条（只记录）在 Ubuntu、Debian 13 上做了，没有留下孤儿目录 | 11.3 |
| 控制面端点如何取值；节点侧能否、何时改指本地代理 | 总体设计只要求回答；§9.5 四条 | 端点：维持 VIP 或域名。P2：第 2 条满足，第 1 条部分满足，第 4 条部分满足（后半句没有测），第 3 条没有做 → 无法判定，维持 P1；4.5 那一句的处置交评审（11.6） | 11.6 |
| 同机重置重入与 `kk upgrade cluster` 的差异 | 只记录 | — | 11.8 |
| （RFC 0004 §23 追加）§10 Calico nftables 数据面的复核 | §10 复核标准 1–3 | 第 1、2 条：Ubuntu 上没有出现，其余一级系统没有跑 → 无法判定。第 3 条：连通没有超过 5 s；NetworkPolicy 在节点刚加入后出现过一次不符 → 成立 → 按规则重新评估 Cilium（iptables 数据面同样出现） | 11.9 |

## 7. 结论

第一问（第一段）：

- 按总体设计 11.1 第 1 项写定的规则：S2 成立，定为**自研**，只沿用主机池与认领模型。把握高：S2 在三种系统的控制面与工作节点上都看到了，与源码一致。
- RFC 0004 建议把 S2 降为记录项（§3.1）并追加 S4。S4 在效果上成立，但依据比初版写的弱：Job 路径的命令可配置，可以外挂非 SSH 的中转；它不能作正式路径，是因为不等引导完成、不清理，这要改上游代码（6.2）。所以 S2 若被降为记录项，结论改由 S4 支撑，S4 的依据是“Job 路径要改上游代码才能用”，不是“只能走 SSH”。初版“结论不依赖 S2 的去留”的说法偏强，复核后改弱（r01-03）。
- S1、S3 都不构成障碍：契约已跟上 v1beta2，清理也能外挂改造。但 S3 的“可外挂改造”依赖 v2.3.1 吞掉清理失败的行为（5.3 末尾），与“清理成功才放回池”不能同时满足。但要满足 RFC 0004 的主机密钥校验（§5.4）、类型化的引导执行（§5.6）、“清理成功才放回池”、“未认领的 Machine 可删除”、把版本传给主机（11.7），都得改 RemoteMachine 的代码或在外面再包一层；复用省下的工作量有限。

其余四问（第二段，按 RFC 0004 写定的标准；这些结论只涉及 Cluster API、kubeadm 与主机，不依赖 provider 是谁写的）：

| 问题 | 结论 | 把握 |
|---|---|---|
| etcd 补丁版本装机时指定还是升级前补升 | **装机时钉住（§8.2 A）**：钉 3.6.11 装机、经重入与经 kubeadm 就地进入 3.7 都成功；**B 的插入滚动保留**。另记：3.6.8 直接进入 3.7 在本环境也成功，但只跑了一次，不据此放宽前置条件 | 中：三种起点与 hub 路径只在 Ubuntu 上做，钉 3.6.11 经重入进入 3.7 在 Rocky 9、Debian 13 上各复现一次 |
| 控制面端点如何取值；节点侧能否、何时改指本地代理 | 端点维持 VIP 或域名（§9.1 不变），代价是 VIP 持有者每次停下端点约 20 s 不可用；**维持 P1**：P2 让工作节点 kubelet 在 VIP 切换时不断线，但 CNI 与 kube-proxy 一条没有测、端点故障时的集群内访问没有测，按 §9.5 不能打开。§9.5 的结果是无法判定而不是不满足，总体设计 4.5“目标形态”一句怎样处置，本文给出两种做法，由评审决定（11.6） | 中 |
| 成员集群单控制面就地升级是否与 hub 同等支持 | **不同等支持**，支持矩阵维持“升级需备用主机”。§12.4 A 原样不满足判定标准 1、2：1.35 → 1.36 解除暂停后 KubeadmControlPlane 因 KubeadmConfig 里按版本写入的特性门控判 Machine 过期并发起 rollout；钉住 etcd（§8.2 A）后每一跳都会因 KubeadmConfig 里的旧 `imageTag` 判为过期（代码层复现）。1.36 → 1.37 不钉 etcd 时原样的 A 成立（us2a）。改过的 A（另对齐 KubeadmConfig）在 1.35 → 1.36 → 1.37 上五条都满足（us2b），但它是看到结果之后改的候选，不改变按事先标准得出的结论，是否进入阶段二由评审定。hub 的就地流程（§17.4）不受影响，三节点实测成功 | 中：原样的 A 不成立的原因明确（日志、源码与代码层复现一致）；改过的 A 只跑了一次 |
| “按旧版本重入”怎样表达 | **R-a**：不用 ClusterClass 时直接调低 KubeadmControlPlane 的 `spec.version`，准入不拦，控制器逐台以旧版本重入、etcd 保持多数派、Machine 都标为最新；顺序必须先控制面、后工作节点池 | 中：只做了一次，etcd 没有一并降回 3.6 |
| 同机重置重入与默认本地卷 | local-path 在三种一级系统上都通过 §16 的测试（节点名不变、Pod 回到原节点、数据一致、PV/PVC 不多不少、没有孤儿目录）；负向用例里窗口内删除的 PVC 在节点回来后被正常清理。阶段一的默认可以是 local-path | 中：每种系统一次，只测了 local-path |
| §10 默认 CNI 的复核（RFC 0004 §23 追加） | **触发“重新评估 Cilium”**：Ubuntu 的 nftables 数据面上，节点刚加入（重入或再认领）后 5–6 s，拒绝组访问到了新 Pod，10 次加入里 2 次；iptables 数据面 4 次里 1 次，单纯重建 Pod 0 次。连通没有超过 5 s，装机、扩缩、重入都成功。不论 CNI 选哪个，重入都要补“CNI 策略同步前不调度”的门禁 | 低：只在 Ubuntu、一个集群上看到 3 次；“刚加入的节点算不算没有被排空”有另一种读法，那样结论是“维持” |
| 与 `kk upgrade cluster` 相比（只记录） | 端点中断量级相同（都由 VIP 切换决定）；重入要排空并重建每台上的全部 Pod，就地升级不动 Pod；失败时就地升级留下版本混杂的节点、不少节点、可重跑，重入先少一台节点、不留下半升级的主机 | — |

受环境限制的部分：用时受嵌套虚拟化与服务器负载影响，每项只测一次；只在有默认路由的 NAT 网络上做；端点中断的长短取决于 kube-vip 的租约配置；第二段原有的运行用的是 iptables 数据面，nftables 数据面只在 Ubuntu 上补跑；Alma 9 没有覆盖。

## 8. 对设计的影响（只写建议）

### 8.1 第一问（provider）

| 文档 | 小节 | 建议 |
|---|---|---|
| 总体设计 | 11.1 第 1 项 | 第一问的结论记为“自研，只沿用主机池与认领模型”，依据 S2（另 S4 成立）；“另记录”一句补上“v2.3.1 依赖 cluster-api v1.13.6，与 v1.14.4 配合未见问题，v1.15 未试” |
| 总体设计 | 4.5“已有主机 provider” | 去掉“复用或贡献上游”的分支，按自研写 |
| RFC 0004 | §3（Q1）、§3.3 | 【待验证 1】改为已定：自研。§3.1“另记录两项”里“RemoteMachine 自身的 API 只有 v1beta1”改为“v2.0 起有 v1beta2 API，契约为 v1beta2”；§3.2 的复用一栏与“本文要改写的章节”可删；§3.3 的工作假设改为结论 |
| RFC 0004 | §23 验证 1 | 第一行“§3 复用还是自研”的候选改为结论“自研（验证 1 第一段）”；第 0 步注明已做，结论与运行一致。其余各行按 8.2 改 |
| RFC 0004 | §4.4、§11.1 | 把 RemoteMachine 的几处行为写成反例式的不变量：主机只在主机 agent 回报清理成功之后才回到“可认领”；同一次删除只执行一次清理（§5.5 按任务对象 UID、纪元、序号去重的机制已能做到，建议在 §11.1 点明它也防这种重复）；从未认领到主机的 `HostMachine` 能直接删除（11.7 第 5 条）。另记：在 RemoteMachine 上，“清理不需要 SSH 凭据”（实验 C）与“清理成功才放回池”不改上游代码就不能同时满足（5.3 末尾），这一条在自研的 provider 里才能成立 |
| RFC 0004 | §5.4 | 补事实：k0smotron v2.3.1 不校验主机密钥，API 里也没有这个字段；佐证 §5.4 的要求只能在自研的 provider 里实现 |
| RFC 0004 | §5.6 | 补事实：CABPK v1.14.4 输出顶层键为 `write_files`、`bootcmd`、`runcmd`、`ntp`、`users`、`disk_setup`、`fs_setup`、`mounts`，与附录 A 第 16 条一致；RemoteMachine 对后六个静默丢弃，佐证 §5.6“出现即拒绝”而不是静默忽略。另补：join 的引导数据里没有 Kubernetes 版本，`Bootstrap` 任务要带上 `Machine.spec.version`，主机 agent 按它选二进制（11.7 第 6 条） |
| RFC 0004 | §9.3、§11.2 | §11.2 的清理白名单补上控制面 VIP（5.5 第 6 条），以及 `/run/calico/cgroup` 挂载、ipip 模块、CNI 拆除超时留下的沙箱（5.5 第 7 条）。后三项来自 Calico iptables 数据面加 IPIP 的运行，只适用于这个数据面；nftables 数据面的残留见 11.9。§9.3 补：VIP 持有者上的 kube-vip 每停一次，端点约 20 s 不可用（重入删除、就地升级重启 kubelet、断电都一样，11.1）；建议在 pre-drain 阶段与就地升级重启 kubelet 之前，先让本机交出 VIP（或调短租约后复测），再摘 etcd 成员或重启 |
| RFC 0004 | §6.2 | 预检补两项：Rocky 9 的 `sudo` 不含 `/usr/local/bin`（主机 agent 用绝对路径调用二进制即可，这一条只影响经 SSH 执行的命令）；kubeadm 对 Rocky 9 的 5.14 内核报 `SystemVerification` 告警，判定表里归“告警” |

### 8.2 其余四问（升级与重入）

| 文档 | 小节 | 建议 |
|---|---|---|
| 总体设计 | 11.1 第 1 项 | 记下其余四问的答案：etcd 装机时钉住（A），插入滚动（B）保留；控制面端点维持 VIP 或域名，节点本地代理维持“不用”（P2 待补 CNI 一条）；成员集群单控制面就地升级**不**与 hub 同等支持（§12.4 A 原样不满足判定标准 1）；kk 对照见 11.8。“做什么”第一句可注明：第一段已按 S1–S3 判定，第二段的验证不依赖 provider 是谁写的 |
| 总体设计 | 4.5（单控制面的支持矩阵） | 维持“升级需备用主机”。单控制面兼工作节点的单节点集群本次没有测，维持“没有受支持的升级路径” |
| 总体设计 | 7.1（“单控制面的自建集群”一条）、第 8 节决策 6 的状态栏 | 两处都写着“未调研，并入 11.1 第 1 项，结论前标为‘升级需备用主机’”。改为本次结论：验证 1 已做，成员集群单控制面的就地停机升级不与 hub 同等支持，支持矩阵为“升级需备用主机”；控制面兼工作节点的单节点集群没有受支持的升级路径。决策 6 的 (1) 由“未定”改为“已定（11.1 第 1 项）”，(2) 不变 |
| 总体设计 | 4.5（“节点本地代理……是目标形态”一句） | §9.5 无法判定（11.6）。按 11.6 的两种做法由评审选一：改为“不提供”，或注明“验证 1 无法判定，阶段二补测后再定” |
| 总体设计 | 4.5（升级与回滚） | “回滚”一句补：调低版本经 rollout 重入在 Cluster API 里可行（R-a），顺序必须先控制面、后工作节点池；etcd 已进入 3.7 时只能保持 3.7，回到 3.6 要先从快照恢复（不变） |
| 总体设计 | 第 8 节决策 21（默认 CNI）、4.5（kube-proxy 模式） | 按 RFC 0004 §10，结论要写进决策 21。本次结果：§10 复核标准第 3 条在 Ubuntu 的 nftables 数据面上成立一次，触发重新评估 Cilium，决策 21 的状态写“验证 1 触发重新评估（11.9），评估前 Calico + nftables 仍是工作假设”。4.5 的“kube-proxy 用 nftables 模式”不变：意外放行在 iptables 数据面上同样出现，退回 iptables 解决不了 |
| 总体设计 | 7.1、10.4（版本元组） | 元组为每个次版本显式写 etcd 与 CoreDNS 的 `imageTag`：etcd 的不能留空回到默认（CRD 拒绝空的 `etcd.local`），CoreDNS 的不写就不会随重入升级（11.7 第 3 条） |
| RFC 0004 | §8.2 | 【待验证 1】改为已定：A，1.36 的元组钉 3.6.11-0；第 3 条成立，B 的插入滚动保留。补事实：本环境里 3.6.8 经重入直接进入 3.7.0、单成员 3.6.8 经 `kubeadm upgrade` 进入 3.7.0 都成功（各一次，11.2），kubeadm 不检查 3.6.11 这一前置条件；U-03 仍按上游要求阻断或插入，不放宽（这两条路径没有覆盖 3.6.8 成员在 3.7 集群里重启的情形） |
| RFC 0004 | §12.3 | 补实测：插入滚动在三控制面上约 375 s、端点中断合计约 46 s，与一次升级相当 |
| RFC 0004 | §12.4 | 【待验证 1】改为：A 原样不成立（判定标准 1 在 1.35 → 1.36 不成立；§8.2 取 A 钉住 etcd 后，每一跳都因 KubeadmConfig 里的旧 `imageTag` 不成立）。补：A 的第 6 步要同时把每台 Machine 的 KubeadmConfig 改成 KubeadmControlPlane 按新版本算出的样子（本次碰到按版本写入的 `ControlPlaneKubeletLocalMode` 特性门控、钉住的 etcd `imageTag`），这依赖 Cluster API 的内部计算。改过的 A 在验证 1 内跑了一次 1.35 → 1.36 → 1.37（us2b，11.11），五条都满足；它是看到结果之后改的候选，是否进入阶段二由评审定。若进入，条件：① 对齐不能照字段手写，要按 Cluster API 的期望状态计算（例如调用与 KubeadmControlPlane 同版本的 `desiredstate`），并在 Cluster API 每次升级时复核；② 按同五条标准重跑连续两个次版本，含 1.37 → 1.38（§23 的带日期复核）。B（原地更新 hook）由上游计算期望状态，可在 v1.15 复核时一并评估。另补：单控制面就地升级时端点每跳约 150–210 s 不可用 |
| RFC 0004 | §12.6 | 【待验证 1】改为已定：R-a。补顺序约束（先控制面、后工作节点池，MachineSet 预检 `KubeadmVersionSkew` 要求同一个次版本）与 `ControlPlaneIsStable` 不挡降级的事实（11.4）。etcd 跨小版本时的处理不变 |
| RFC 0004 | §12.1、§12.2 | `UpgradePlan` 的步骤顺序在回滚时同样是先控制面后工作节点池。补：从改控制面版本到各工作节点池升完，MachineSet 预检挡住这些池的扩容与替换（11.7 第 2 条），所以 ① 计划应在控制面完成后尽快推进各池；② pre-drain 钩子放行前要检查这两项预检（或给 MachineSet 加 `machineset.cluster.x-k8s.io/skip-preflight-checks` 并说明理由），否则 `maxSurge: 0` 下节点池会先少一台、补不上 |
| RFC 0004 | §11.1 | 第 8 步补：Cluster API v1.14.4 的 KubeadmControlPlane 与 MachineDeployment 在 `maxSurge: 0` 下都等旧 Machine 完全删除后才创建新 Machine，旧 Node 已被删除（11.7 第 1 条），这一步作为防线保留。第 11 步的门禁补：同名重入后 Pod 对象可能被新 kubelet 接管而不重建（11.3），按 Ready 与容器启动时间判断 |
| RFC 0004 | §16 | 阶段一的默认定为 local-path（三种一级系统都通过测试定义的第 3 条）。负向用例的结果写进文档：重入窗口内删除的 PVC，要等节点回来后才由驱动清理目录；节点不回来时 PV 与目录会留着（推断）。OpenEBS LocalPV Hostpath 与 TopoLVM 没有测 |
| RFC 0004 | §9.1 | 维持本节的取值规则。补：26 次重入、两轮就地升级里端点不变；VIP 切换时间见 §9.3 的补充 |
| RFC 0004 | §9.5 | 【待验证 1】的结论：无法判定，维持 P1。补实测：P2 下工作节点 kubelet 在 VIP 持有者断电时续约不中断（P1 断 24.1 s）；`tls-server-name: kubernetes` 让本机代理不用改证书；每次引导后都要重写 `kubelet.conf`。没有覆盖的是第 3 条（CNI 与 kube-proxy 改指本机）与第 4 条后半句（端点故障时的集群内访问）。本节只写了“全部满足”与“不满足”的处置，建议补一句“无法判定时”的处置：按 11.6 的两种做法由评审选一。若选“阶段二补测”，这是标准之外的保留，要在本节明说 |
| RFC 0004 | §10 | 复核标准的结果写入本节（11.9）：Ubuntu 的 nftables 数据面上，第 1、2 条没有出现，第 3 条的连通一项没有出现（最长 4 s），NetworkPolicy 一项在节点刚加入后出现过不符（nftables 10 次加入里 2 次、iptables 4 次里 1 次，单纯重建 Pod 0 次）。按“出现任一条即重新评估 Cilium”启动重新评估，评估要包括 Cilium 在新加入节点上的策略生效时机；Rocky 9、Debian 13、Alma 9 的 nftables 装机矩阵要补跑。另补两点事实：CABPK 没有 KubeProxyConfiguration，nftables 模式只能改 kubeadm 写下的 `kube-proxy` ConfigMap（或用 kubeadm 的 patches）；nftables 下 iptables 里仍有 kubelet 自己的 8 条规则 |
| RFC 0004 | §11.1（另一处）、§11.3 | 新增一步门禁（推断，待实现时验证）：新节点加入后，在 CNI 的策略同步完成（例如 calico-node Ready）之前不让工作负载调度上去，例如 `joinConfiguration` 里带一个启动污点，由主机 agent 或平台在 CNI 就绪后去掉。依据是 11.9 的意外放行 |
| RFC 0004 | §17.4 | 补实测：三节点 hub 的就地流程 1.36.6 → 1.37.2 成功，每台约 190–210 s，etcd 3.6.11 与 3.7.0 混跑正常，工作负载不受影响；端点中断只在 VIP 持有者重启 kubelet 时出现（见 §9.3 的补充）。第 4 步补一句：§8.2 取 A（钉住 etcd）后，`kubeadm upgrade apply` 读集群 `kubeadm-config` 里的 etcd `imageTag`，所以执行器要先把它改为新版本元组的值，再执行 `upgrade apply` / `upgrade node`（uh 的 `upgrade/inplace.sh` 就是这样做的）；不改时 kubeadm 按旧的 `imageTag` 保持 etcd 不变（推断，没有测） |
| RFC 0004 | §23 | 各行候选改为结论：§8.2 → A（B 的插入保留）；§9.5 → 无法判定，维持 P1；§12.4 → A 原样不成立，维持现状（改过的 A 的记录见 11.11）；§12.6 → R-a；§10 → 第 3 条在 Ubuntu 的 nftables 数据面上成立一次（NetworkPolicy 不符），按规则重新评估 Cilium，第 1、2 条无法判定（初版漏了这一行，r01-02）。V4 的“同机重入成功”在三种一级系统的 iptables 数据面与 Ubuntu 的 nftables 数据面上成立；清理后的残留只在 Ubuntu 的 nftables 一轮里逐项核对过。V9 的记录见 11.8。V1、V2、V3、V5–V8 没有做，列为待做 |
| RFC 0004 | §25 第 40 条 | 第二段的取证只用了 Cluster API 公开的字段与上游的 kubeadm，不依赖 provider；建议把“第二段的验证点不依赖 provider，可在自研 provider 的最小原型出来之前先做”写进 11.1 第 1 项 |

### 8.3 kk 对照带来的

| 文档 | 小节 | 建议 |
|---|---|---|
| 总体设计 | 4.5（“默认同机重置重入”） | 记下代价：重入每台都要排空并重建其上的全部 Pod，带本地卷的 Pod 不可用的时间等于这台主机的重入时间（本次工作节点约 2 分钟）；`kk upgrade cluster` 这类就地升级不动 Pod。这是“不可变替换”的已知取舍，不改结论；原地更新扩展（§12.5，阶段三）正是为这类负载留的口子 |
| RFC 0004 | §23 V9 | 填入 11.8 的记录 |
| RFC 0004 | §20（纳管与迁移） | 从 KubeKey 建的集群迁来时要知道：kk 默认 etcd 是每台控制面上的 systemd 二进制（external），`kk upgrade cluster` 默认不升级 etcd，升级时先换全部节点的 kubelet；这类集群的 etcd 版本与 kubelet 偏差要在纳管预检里单独看 |

## 9. 局限与没有覆盖的部分

- 一级系统 Alma 9 没有跑。总体设计 7.2 把它列为一级系统，11.1 第 1 项要求“在一级系统上跑装机、扩缩、清理、升级”。原因是验证服务器上没有 Alma 9 的虚拟机，`hack/lab` 只支持 Ubuntu 24.04、Rocky 9、Debian 13（初版没有写出，复核后补上，r01-08）。
- RFC 0004 §23 追加的验证点里，V1（引导数据 Secret 是否被清理）、V3（KubeadmControlPlane 是否等 readinessGates）、V5（CoreDNS 的平台修改与调谐共存）、V6（D-03 的 overlay 下层条件）、V7（时间同步拒绝大跳变）、V8（Runtime Extension 按命名空间限定）都没有做，也不在本次范围：它们与 S4–S6 同属总体设计尚未并入 11.1 的建议项。V2 没有做（下一条）。这几项列为待做。
- 只在 matr-lab 一个 NAT 网络上做（有默认路由、有外部 DNS）；离线与无默认路由（RFC 0004 §23 V2）没有做。虚拟机经 NAT 能直接访问 `registry.k8s.io`，这使第二段的 F1 故障注入没有生效。
- 嵌套虚拟化，服务器同时在跑其他验证项；每项用时只测了一次，只作量级参考。
- 只试了 k0smotron v2.3.1 与 Cluster API v1.14.4；Job 方式的引导只读了源码；v1.15 没有试。第二段读的 Cluster API 源码与运行是同一个版本。
- S3 原型很小：任务对象用 ConfigMap，agent 是 shell 脚本，管理集群的 apiserver 经服务器上的 TCP 转发到达，令牌 48 小时。没有测 agent 离线、令牌过期等故障。实验 A、B、C 只在 Ubuntu 上做。
- 第一段三种系统用的清理脚本版本不同（4.1），残留情况不能直接横比；第二段都用第 3 版。
- 第二段原有的运行（ua 到 kk）全用 Calico 清单式安装的默认 iptables 数据面与 kube-proxy iptables 模式，不是 RFC 0004 §10 与总体设计 4.5 要求的 nftables，初版也没有说明（11.9）。复核后只在 Ubuntu 上补跑了 nftables 数据面（un 一轮，加两组对照），Rocky 9、Debian 13、Alma 9 没有跑；nftables 一轮仍是 IPIP。§11.2 白名单里来自 iptables 数据面的几项（`/run/calico/cgroup`、ipip 模块、残留沙箱）只对那个数据面成立。
- 第二段的主体（重入升级的三种 etcd 起点、降级、就地升级、P2、kk 对照）只在 Ubuntu 上做；Rocky 9、Debian 13 只各做了一轮“钉 3.6.11 → 经重入升到 1.37.2（控制面与工作节点池）+ local-path”，Rocky 的负向用例没有执行成（11.3）。
- etcd：3.6.8 直接进入 3.7.0 的两条路径各只跑了一次；3.6.8 成员在 3.7 集群里重启或重新加入、etcd 从 3.7 降回 3.6 都没有测。回滚只测了 Cluster API 的版本调低，没有做 §12.6 的快照恢复。
- 单控制面只测了“另有一台工作节点”的形态；控制面兼工作节点的单节点集群没有测。§12.4 判定标准 2 的 1.37 → 1.38 按 RFC 移到 Cluster API 支持 1.38 之后。改过的 A（同时对齐 KubeadmConfig）复核后在 1.35 → 1.36 → 1.37 上按五条跑了一次（us2b），对齐的字段是照本次碰到的差异手写的，没有覆盖别的版本组合；原样的 A 钉住 etcd 时每一跳不成立，这一点只有代码层复现，环境里没有原样跑。
- 重入时池里没有空闲主机，“优先认领原主机”的语义（S5）没有测；池里放一台空闲主机时 RemoteMachine 会认领哪台，第二段没有做。
- P2 只改了工作节点的 kubelet；kube-proxy、CNI 改指本机没有做；HAProxy 是原型里的选择，不代表最终实现。
- 用 ClusterClass 时的降级路径、原地更新 hook（§12.4 B、§12.5）没有测。
- kk 对照只在 Ubuntu 上跑了一次，etcd 用的是 kk 默认的 external，与 Cluster API 一侧的 stacked etcd 不同；kk 的 kube-vip 租约（5 s）与 Cluster API 一侧（15 s）不同。kk 第一次的失败由 VIP 切换引起，没有在别的条件下重复。kk 在容器里运行（原因见 11.8）。

## 10. 复现方法

在这台 Mac 上设好 `MATR_LAB_SSH`（形如 `user@host`）与 `MATR_LAB_KEY`（私钥路径，要显式设置，没有默认值）；把分支里的 `spikes/01-host-provider/` 同步到服务器 `~/validations/v01/spike/`，下文的路径相对于 `~/validations/v01/`。

第一段：

1. 制品：按 `spike/mgmt/artifacts.sha256` 把 Cluster API、k0smotron、cert-manager 的 release 资产放到 `repo/<provider>/<version>/`，clusterctl 放到 `bin/`，Calico 清单放到 `calico/`，然后 `grep -v '^#' spike/mgmt/artifacts.sha256 | sha256sum -c -`。
2. 管理集群：`bash spike/mgmt/up.sh`。Cluster API 的三个镜像按 `spike/host/images.lock` 拉进 kind 节点：把 `mirror-pull.sh` 与 `images.lock` 复制进节点后 `docker exec v01-mgmt-control-plane mirror-pull.sh /root/images.lock cluster-api/`。
3. 主机缓存：`bash spike/host/fetch-k8s.sh`；`bash spike/host/build-image-cache.sh`；containerd、runc、CNI 插件、crictl 的上游二进制与 `containerd.service`、kubelet 单元文件放进 `cache/host/`。
4. 虚拟机（在 Mac 上）：`hack/lab/lab.sh create <名> <系统>`、`check`，关机打 `clean` 快照；`LAB=hack/lab/lab.sh spikes/01-host-provider/host/authorize.sh <名>...`。在服务器上 `bash spike/host/push-host.sh <地址>...`，关机打 `v01-prep` 快照。
5. 生命周期：写 `spike/run/hosts.<标记>`，依次执行 `bash spike/run/lifecycle.sh <标记> apply`、`wait-init`、`scale-cp 3`、`scale-cp 1`、`scale-cp 3`、`scale-md 0`、`scale-md 1`、`delete`，每步后 `hc`。Rocky、Debian 在 `apply` 前加 `PROVIDER_ID_ARG=0`。
6. S3 实验 C：把空闲主机的 `PooledRemoteMachine` 去掉 `cleanUpCommands`；`bash spike/s3/setup-agent.sh <名>=<地址>...`；后台运行 `bash spike/s3/hook.sh <命名空间>`；扩容引导完成后清空这些主机 Secret 的值，在 Mac 上 `authorize.sh --revoke <名>...`；给对应 Machine 加 `cluster.x-k8s.io/delete-machine` 注解后缩容。

第二段：

7. 补充制品：`K8S_VERSIONS_STAGED=v1.35.10 bash spike/host/fetch-k8s.sh`；local-path 清单放到 `manifests/` 后 `grep -v '^#' spike/upgrade/artifacts.sha256 | sha256sum -c -`；`bash spike/upgrade/extra-host.sh cache`。虚拟机恢复到 `v01-prep` 并开机后 `bash spike/upgrade/extra-host.sh push <地址>...`。
8. 重入升级（ua）：`R=spike/upgrade/run.sh`；`bash $R ua watch start`、`bash $R ua probe start`；`K8S_VERSION=v1.36.6 ETCD_TAG=3.6.11-0 CP_REPLICAS=3 MD_REPLICAS=1 bash $R ua apply`、`bash $R ua wait-init`；`bash spike/upgrade/jobs/reentry.sh ua workload cp v1.37.2 3.7.0-0 md v1.37.2`；按旧版本重入：`bash spike/upgrade/jobs/reentry.sh ua cp v1.36.6`（先控制面），再 `md-plain v1.36.6`。ub 不设 `ETCD_TAG`，`jobs/reentry.sh ub workload cp v1.37.2`；uc 为 `jobs/reentry.sh uc workload etcd-only 3.6.11-0 cp v1.37.2 3.7.0-0`。中断统计：`bash spike/upgrade/outages.sh logs/p2-<R>/probe-api.log <起> <止>`。
9. 三控制面就地（uh）：建法同 ua，然后 `bash spike/upgrade/jobs/inplace.sh uh v1.37.2:3.7.0-0`；P2：`bash spike/upgrade/localproxy.sh uh install`，后台 `localproxy.sh uh probe 150`，硬关 VIP 持有者（`virsh destroy`），`lease-gaps.sh` 统计；`localproxy.sh uh off` 后对 P1 再做一次。
10. 单控制面（us）：`K8S_VERSION=v1.35.10 CP_REPLICAS=1 MD_REPLICAS=1 bash $R us apply`、`wait-init`，然后 `bash spike/upgrade/jobs/single-cp.sh`。
11. KubeKey 对照：四台 Ubuntu 恢复到 `clean`、`authorize.sh`；`bash spike/kubekey/kk.sh prepare`、`create`；装 Calico 清单与测试负载后 `kk.sh upgrade v1.37.2`。

复核后补做（11.11）：

12. 单控制面重跑：主机恢复到 `v01-prep` 并开机，`bash spike/upgrade/jobs/single-cp-rerun.sh us2a >logs/p2-us2a/job.out`（原样的 A，etcd 不钉，1.36.6 → 1.37.2）；删除集群、主机恢复到 `v01-prep` 后 `bash spike/upgrade/jobs/single-cp-rerun.sh us2b >logs/p2-us2b/job.out`（改过的 A，etcd 钉住，1.35.10 → 1.36.6 → 1.37.2）。
13. nftables 数据面：四台主机恢复到 `v01-prep`；`bash $R un watch start`、`probe start`；`K8S_VERSION=v1.36.6 ETCD_TAG=3.6.11-0 CP_REPLICAS=3 MD_REPLICAS=1 bash $R un apply`、`NFT=1 bash $R un wait-init`；`bash spike/upgrade/jobs/nft.sh un >>logs/p2-un/job.out`（脚本从 `job.out` 读时间标记）；再依次 `bash spike/upgrade/jobs/nft-followup.sh un >logs/p2-un/job.followup.out`（扩缩与对照一）、`bash spike/upgrade/jobs/nft-followup2.sh un >logs/p2-un/job.followup2.out`（对照二）；删除集群后在四台主机上 `hc`。

## 11. 第二段：升级与重入

运行的组成与代码见 4.2。日志在服务器的 `logs/p2-<运行标记>/`（`run.log`、`timeline.log`、`probe-api.log`、`workload.log`、`inplace*.log`）。

### 11.1 各步用时与中断

“端点中断”是从服务器每 1 s 访问一次控制面端点（VIP）`/readyz` 的结果，按连续失败计段，长度从第一次失败到下一次成功。“Service 探测”是工作节点上的一个 Pod 每 1 s 经 Service 名访问一次 echo（后端在每个节点上各一个，含正在被排空的控制面），取“相邻两次成功的最大间隔”。

| 运行 | 步骤 | 结果 | 用时 | 端点中断（段数 / 合计 / 最长） | Service 探测 |
|---|---|---|---|---|---|
| ua | 装机 3 控制面 + 1 工作节点（1.36.6，etcd 3.6.11-0） | 成功 | 372 s | — | — |
| ua | 控制面经重入升到 1.37.2（etcd 3.7.0-0） | 成功 | 530 s | 8 / 58.5 s / 20.0 s | 最大间隔 22 s |
| ua | 工作节点经重入升到 1.37.2 | 成功 | 127 s | 0 | 工作节点上的 Pod 全部重建，`data-0` 约 2 分钟不可用 |
| ua | 先降工作节点池到 1.36.6 | 被 MachineSet 预检阻断（11.4） | — | — | 工作节点数为 0 约 2.5 分钟（人工改为先降控制面后恢复） |
| ua | KubeadmControlPlane 直接调低到 1.36.6（etcd 保持 3.7.0-0） | 成功 | 413 s | 1 / 19.8 s / 19.8 s | 最大间隔 10 s |
| ub | 控制面经重入从 1.36.6（etcd 3.6.8）直接升到 1.37.2（etcd 3.7.0） | 成功 | 457 s | 2 / 23.3 s / 20.3 s | 最大间隔 8 s |
| uc | 只改 etcd 的插入滚动 3.6.8 → 3.6.11-0 | 成功 | 375 s | 3 / 45.7 s / 21.7 s | 最大间隔 9 s |
| uc | 控制面经重入升到 1.37.2（3.7.0-0） | 成功 | 395 s | 3 / 40.2 s / 19.9 s | 失败 34 次，间隔不超过 9 s |
| uh | 三台控制面暂停后就地 `kubeadm upgrade`（1.36.6 → 1.37.2，etcd 3.6.11-0 → 3.7.0-0） | 成功 | 每台 208 / 189 / 198 s，暂停窗口 644 s | 2 / 43.2 s / 21.7 s | 0 次失败，最大间隔 3 s |
| us | 单控制面就地 1.35.10 → 1.36.6 | kubeadm 部分成功；解除暂停后 KubeadmControlPlane 发起 rollout（11.5） | 主机 214 s，暂停窗口 257 s | 3 / 152.7 s / 77.2 s | 最大间隔 2 s |
| us | 单控制面就地 1.36.6 → 1.37.2（在第一跳触发的 rollout 尚未结束时执行，见 11.5） | 主机上成功；解除暂停 180 s 后这台 Machine 仍不是最新 | 主机 213 s，暂停窗口 256 s | 3 / 143.4 s / 74.8 s | 最大间隔 44 s（21:22:46–21:23:30，推断与 kubelet 重启、CoreDNS 被替换同时） |
| kk | `kk upgrade cluster` 1.36.6 → 1.37.2（3 控制面 + 1 工作节点，etcd external 3.6.8） | 第一次在第一台控制面失败，重跑成功（11.8） | 333 s + 481 s | 15 / 69.7 s / 9.9 s；重跑 10 / 37.0 s / 9.1 s | 0 次失败 |
| ra | Rocky 9：装机 3 + 1（1.36.6，etcd 3.6.11-0） | 成功 | 397 s | — | — |
| ra | Rocky 9：控制面经重入升到 1.37.2（3.7.0-0） | 成功 | 499 s | 4 / 40.2 s / 18.0 s | 最大间隔 17 s |
| ra | Rocky 9：工作节点经重入升到 1.37.2 | 成功 | 126 s | 0 | 同 ua |
| da | Debian 13：装机 3 + 1（1.36.6，etcd 3.6.11-0） | 成功 | 396 s | — | — |
| da | Debian 13：控制面经重入升到 1.37.2（3.7.0-0） | 成功 | 439 s | 4 / 56.7 s / 19.7 s | 最大间隔 7 s |
| da | Debian 13：工作节点经重入升到 1.37.2，窗口内删一个 PVC | 成功 | 139 s | 0 | 同 ua |

所有约 20 s 的端点中断，都与某台控制面上的 kube-vip 停下的时刻重合：重入时是那台 Machine 被删除，就地升级时是那台的 kubelet 重启（uh 的两段分别在第一、二台重启 kubelet 后 21 s、17 s 开始，第三台重启时没有中断），硬关机时是那台被断电（11.6）。kube-vip 的租约是 15 s。其余的中断都是 1 次失败（约 3 s）。单控制面时 etcd 与 apiserver 各重启一次，端点两段约 75 s 与 55 s 不可用，这是 §12.4 写的“控制面短暂不可用”的实际量级。

### 11.2 etcd 补丁版本（RFC 0004 §8.2）

| # | 标准 | 判定 | 证据 |
|---|---|---|---|
| 1 | kubeadm 1.36 配钉住的 3.6.x 补丁装机成功，etcd 运行版本等于钉住的版本 | 满足 | ua、uh：KubeadmControlPlane 的 `clusterConfiguration.etcd.local.imageTag: "3.6.11-0"`，三台控制面本机 etcd 的 `/version` 都是 `{"etcdserver":"3.6.11","etcdcluster":"3.6.0"}` |
| 2 | 1.36 → 1.37 经同机重置重入成功，3.6.x 与 3.7.x 混跑正常；hub 上用 `kubeadm upgrade` 的路径同样成功 | 满足 | 重入（ua）：第一台 3.7.0 成员 19:31:19 加入时日志 `set cluster version from store, cluster-version 3.6`，与两台 3.6.11 混跑到 19:35:35，最后一台 3.6.11 被摘掉后日志 `updating cluster version using v3 API from 3.6 to 3.7`；三台 Machine 最终都是最新，etcd 3 个成员。kubeadm 就地（uh，即 §17.4 的 hub 流程）：20:43:16 起第一台为 3.7.0、其余两台 3.6.11，20:49:46 三台都是 3.7.0 后集群版本才变为 3.7 |
| 3 | 起点为 3.6.8 时，插入滚动能把成员升到 3.6.11 及以上，之后 1.37 的升级成功 | 满足 | uc：只改 `imageTag` 的一轮控制面滚动 375 s，三台都是 3.6.11；之后升到 1.37.2，三台都是 3.7.0 |

按 §8.2 的规则：第 1、2 条都成立，取 **A（装机时钉住）**；第 3 条成立，**B 的插入滚动保留**。

另记录：

- **3.6.8 直接进入 3.7 也成功了**。ub：控制面经重入从 3.6.8 直接升到 3.7.0，3.7.0 成员与 3.6.8 成员在集群版本 3.6 下混跑 3.5 分钟（20:03:05–20:06:29），最后一台 3.6.8 被摘掉后 7 s 集群版本变为 3.7。us：单成员的 3.6.8 经 `kubeadm upgrade apply` 就地换成 3.7.0，也成功。kubeadm v1.37.2 的源码里没有 3.6.11 这一前置检查，只拒绝降级（`phases/upgrade/staticpods.go`）。“进入 3.7 要求所有成员不低于 3.6.11”这条（调研 10 第 7 条）在这两条路径上都没有被强制（推断：两条路径里集群版本都要等全部成员是 3.7 之后才变，3.6.8 的成员从未在集群版本 3.7 下运行；这条要求要防的情形，例如 3.6.8 的成员在 3.7 集群里重启或重新加入，这里没有出现，也没有测）。各只跑了一次。
- **imageTag 不能“删掉以回到默认值”**。uc 第一次试着用 JSON patch 删掉 `imageTag`，被 CRD 校验拒绝：`spec.kubeadmConfigSpec.clusterConfiguration.etcd.local in body should have at least 1 properties`。改为显式写 `3.7.0-0`。版本元组要为每个次版本显式写 etcd 的 `imageTag`。
- kubeadm v1.37.2 的 `SupportedEtcdVersion` 只有 1.34–1.36 三个键（都映射到 `3.7.0-0`），1.37 自己落到“最近的版本”并给出告警（`cmd/kubeadm/app/constants/constants.go`）；默认值仍是 `3.7.0-0`。
- 插入滚动就是一整轮控制面重入（§12.3 的说法成立）：用时与端点中断都与一次升级相当（375 s、45.7 s，对比 395 s、40.2 s）。

### 11.3 同机重置重入与默认本地卷（RFC 0004 §16）

ua 的工作节点在 local-path 上挂一个单副本 StatefulSet（`data-0`，写入 20 MiB 随机数据并记下 sha256），另有一个独立的 PVC `scratch` 供负向用例。工作节点前后经历两次重入：升到 1.37.2；降回 1.36.6（先被 MachineSet 预检阻断，旧 Machine 19:42:44 已删，控制面降级后 19:46:10 重新加入，是同一次，11.4）。初版把降级这一次拆成两次、写成“三次”，复核后更正（r01-05）。

| 断言（§16 第 3 条） | 结果 |
|---|---|
| 节点名不变 | 两次都是 `ubuntu2404-4`；Node 对象被删除后重建（UID 依次为 `2a433e7c…`、`bb30a440…`、`f2ae81c1…`，第一个是首次部署时的） |
| Pod 回到 N 并 Ready | `data-0` 两次都回到 `ubuntu2404-4` 并 Ready（Pod UID 依次为 `27f43602…`、`3ae1223e…`、`88a1c0df…`；`/data/starts` 记录了 19:28:58 首次启动与 19:40:56、19:47:13 两次重入后的启动） |
| 数据校验和一致 | 两次之后 `sha256sum -c` 都是 `OK` |
| PV、PVC 数量 | 重入前后都只有 `d-data-0` 对应的一个 PV 与一个 PVC（负向用例的那一对按预期被删掉） |
| 主机上没有孤儿目录 | `/opt/local-path-provisioner/` 下只剩 `d-data-0` 的目录 |

Ubuntu 上另有一次工作节点重入：us 的 F2（11.5，带故障注入，旧节点删除后约 12 分钟才重新加入）。之后 `data-0` 回到 `ubuntu2404-4`，`sha256sum -c` 为 `OK`，两个 PV、两个 PVC 都在（这一轮不做负向用例），主机目录与 PV 一一对应。Ubuntu 合计三次：ua 两次、us 一次。

负向用例（§16 第 4 条）：19:38:55 工作节点 Machine 进入删除、Pod 正被驱逐时，删除 Pod `scratch` 与 PVC `scratch`。PVC 停在 Terminating，PV 一直是 Bound；节点重新加入后，local-path 在 19:40:54 起了 helper Pod 删除数据目录，19:41:05 完成，PV 随之删除，主机上没有留下目录。调研 12 第 25 条勘误担心的“留下目录”在这次时序下没有出现：删除要等 Pod 真正结束，而 Pod 要等节点回来（推断：重入窗口更长，或节点不回来时，PV 与目录会一直留着）。

另看到：一个 DaemonSet 的 Pod 对象在重入后 UID 不变、重启次数为 1，即 Node 对象被删除到同名节点重新注册之间（约 25 s），这个 Pod 对象没有被回收，新 kubelet 直接接管了它。门禁若用“Pod 被重建”判断重入完成会误判，应看 Pod 的 Ready 与容器启动时间。

Rocky 9（ra）与 Debian 13（da）各做了一次工作节点重入（1.36.6 → 1.37.2）：

| 断言 | Rocky 9 | Debian 13 |
|---|---|---|
| 节点名不变 | `rocky9-4`，Node 重建（UID `c9f6822a…` → `5ad20ea2…`） | `debian13-4`，Node 重建（UID `8bcae8e0…` → `c7a53d93…`） |
| Pod 回到 N 并 Ready、数据一致 | 是，`sha256sum -c` 为 `OK` | 是，`sha256sum -c` 为 `OK` |
| PV、PVC 数量与主机目录 | 两个 PV、两个 PVC 都在（负向用例没有执行成，见下），目录与 PV 一一对应 | 一个 PV、一个 PVC，主机上只剩 `d-data-0` 的目录 |
| 负向用例 | 没有执行成：裸 Pod `scratch` 在排空开始 15 s 内已被删掉，`kubectl delete pod` 报 NotFound，脚本随之退出，PVC 没有删（之后脚本已改为容忍这种情况） | 与 Ubuntu 相同：23:37:07 删除，节点回来后 23:39:17 起 helper Pod 删除目录，23:39:30 完成，没有留下目录 |

两种系统上控制面经重入升级也都成功：Rocky 9 上 3.7.0 成员与 3.6.11 成员在集群版本 3.6 下混跑 23:01:15–23:04:30，Debian 13 上 23:30:36–23:33:29，之后集群版本变为 3.7。

### 11.4 “按旧版本重入”在 Cluster API 里的表达（RFC 0004 §12.6）

ua 升到 1.37.2 之后做降级，不用 ClusterClass：

| 做法 | 看到的 |
|---|---|
| 先降工作节点池：MachineDeployment 的版本改回 1.36.6、引导模板换回 1.36.6 的那个 | 旧 Machine 按 `maxSurge: 0` 先被删除（19:42:44），新的 MachineSet 不创建 Machine，condition 写明 `MachineSet version (1.36.6) and ControlPlane version (1.37.2) do not conform to kubeadm version skew policy as kubeadm only supports joining with the same major+minor version as the control plane ("KubeadmVersionSkew" preflight check failed)`。工作节点数为 0，直到改为先降控制面 |
| 直接把 KubeadmControlPlane 的 `spec.version` 从 v1.37.2 改为 v1.36.6（etcd `imageTag` 保持 3.7.0-0） | 准入接受（`webhooks/admission/kubeadmcontrolplane.go` 的 `validateVersion` 只拒绝一次跨两个次版本以上的升级）。控制器把三台逐台以 1.36.6 重入，413 s 完成；每台重入期间只剩 2 个成员（`timeline.log` 里 19:46:10–19:47:01 等时段只有两台的 etcd 可达），始终保持多数派，结束时 3 个成员、都是 3.7.0；三台 Machine 的 `UpToDate` 都为真；kube-proxy 被 KubeadmControlPlane 改回 v1.36.6。KubeadmControlPlane 的版本一改，被阻断的工作节点 MachineSet 立即创建了 1.36.6 的 Machine（19:45:49），19:46:10 加入 |

判定（§12.6）：直接调低 `spec.version` 后控制器逐台以旧版本重入、etcd 保持多数派、Machine 最终都标为最新，**取 R-a**。另记录：

- **顺序必须是先控制面、后工作节点池**，升级与降级都一样。MachineSet 的预检 `KubeadmVersionSkew` 要求工作节点池与控制面同一个次版本（`core/reconcilers/machineset/machineset_preflight.go`）；降级先动工作节点池，在 `maxSurge: 0` 下旧节点已经删掉才被阻断。
- **控制面降级期间工作节点池不被挡住**。预检 `ControlPlaneIsStable` 只在控制面“正在升级”时阻断扩容，而“正在升级”只看 `spec.version` 是否高于 `status.version`（`internal/contract/controlplane.go` 的 `IsUpgrading`），降级不算。
- 本次保持了 etcd 3.7.0（kubeadm 1.36.6 加入时照用集群 `kubeadm-config` 里的 `imageTag`）。把 etcd 一并降回 3.6 没有测；按 §12.6，那要先从升级前快照恢复，属于阶段二的 §13.3。用 ClusterClass 时的 `unsafe.topology.cluster.x-k8s.io/disable-update-version-check` 注解路径也没有测。

### 11.5 单控制面就地升级与 KubeadmControlPlane 的配合（RFC 0004 §12.4 候选 A）

us：1 台控制面（ubuntu2404-1）+ 1 台工作节点，带两个 MachineHealthCheck（节点 Ready 为 False 或 Unknown 超过 60 s、节点启动超过 600 s 即判为不健康）。每一跳按 §12.4 A 的步骤执行（`upgrade/inplace.sh`）：升级前 etcd 快照 → 暂停 Cluster、给 Machine 打 `cluster.x-k8s.io/skip-remediation` → 主机上先换 kubeadm、`kubeadm upgrade apply`、再换 kubelet 并重启 → 健康检查 → 把 KubeadmControlPlane 与 Machine 的 `spec.version` 改为新版本 → 解除暂停、去掉注解 → 观察 180 s。uh 用同一个脚本做三控制面（第一台 `upgrade apply`，其余 `upgrade node`），钉住 etcd 时另把集群 `kubeadm-config` 与 KubeadmControlPlane 的 `imageTag` 改为新值。

| # | 标准 | 判定 | 证据 |
|---|---|---|---|
| 1 | 解除暂停后 KubeadmControlPlane 不创建也不删除 Machine，`UpToDate` 为真 | 不满足 | us 第一跳（1.35.10 → 1.36.6）解除暂停后，KubeadmControlPlane 判这台 Machine 过期并发起 rollout，日志：`Machine KubeadmConfig is outdated: diff: … FeatureGates: map[string]bool{"ControlPlaneKubeletLocalMode": true} → nil`。Cluster API 在 1.36 之前的版本里把这个特性门控写进每台 Machine 的 KubeadmConfig，1.36 起不写，而“对齐版本”只改了 `spec.version`。详见下文。1.36.6 → 1.37.2 一跳：etcd 不钉时原样的 A 满足这一条（us2a，复核后从干净主机重跑，11.11）；etcd 钉住时（§8.2 取 A）原样的 A 每一跳都要改 KubeadmControlPlane 的 etcd `imageTag`，而每台 KubeadmConfig 里仍是旧值，KubeadmControlPlane 判为过期。后一点是复核时用 v1.14.4 的 `pkg.UpToDate` 做的代码层复现，环境里没有原样跑（uh 跑的是同时对齐 KubeadmConfig 的做法） |
| 2 | 连续两个次版本都成立（1.35 → 1.36 → 1.37） | 不满足 | 第一跳不成立。初版写“第二跳在手工去掉上述门控之后成立”，与日志时序不符，us 的第二跳不能作证据（下文）。原样的 A 在 1.36 → 1.37 上成立的证据改为 us2a（etcd 不钉）。uh（三控制面）同时对齐了每台 KubeadmConfig 的 etcd `imageTag`，是改过的 A：三台 Machine 的 UID 不变、`UpToDate` 为真、KubeadmControlPlane `generation=2` 且 `observedGeneration=2` |
| 3 | 之后的 CoreDNS、kube-proxy、kubeadm 配置调谐不漂移 | 满足 | 解除暂停 180 s 后：kube-proxy 镜像等于 KubeadmControlPlane 的版本（KubeadmControlPlane 只把标签改成自己的版本，kubeadm 已改成同一个值）；CoreDNS 未被改动（KubeadmControlPlane 只在设了 `dns.imageTag` 时才改，`pkg/workload_cluster_coredns.go`），保持 kubeadm 升级后的版本；`kubeadm-config` 的 resourceVersion 在观察窗内不变（us 第一跳 1417 → 1417，uh 2575 → 2575，us2a 1671 → 1671，us2b 两跳 1636 → 1636、2598 → 2598） |
| 4 | etcd 数据完好，工作负载不被重建 | 满足 | 升级前写入的 ConfigMap 都在；工作节点与控制面上的 Pod UID 不变、重启次数为 0（us 第一跳、uh、us2a、us2b）；控制面短暂不可用见 11.1 与 11.11 |
| 5 | 窗口期内 MachineHealthCheck 不触发修复 | 满足 | us：MachineHealthCheck 的事件只针对 rollout 多出来的那台 Machine 与 F2 里引导失败的工作节点，都不在暂停窗口内；控制面那台 Machine 没有被标为不健康。us2a、us2b：没有 `MachineMarkedUnhealthy` 事件 |

按 §12.4：五条没有全部成立，**A 不作为成员集群单控制面的正式路径，支持矩阵维持总体设计 4.5 的现状（升级需备用主机）**。

第 1 条失败之后的经过，也说明了这条路径失败时的样子。按时间顺序（`logs/p2-us/` 的 `inplace.log`、`inplace-state.log`、`recovery-featuregate.log`）：

- 21:15:43 起 rollout 多出来一台 Machine（单控制面时 `maxSurge` 为 1）。池里没有空闲主机，它一直 Provisioning，KubeadmControlPlane 为 2/1。
- us 第二跳（1.36.6 → 1.37.2）是在这个 rollout 尚未结束时执行的：21:18:57 开始，21:23:13 解除暂停，脚本把多出的那台 Machine 也改了版本。第二跳自己的观察窗结束时（21:26:13），原来那台 `wl-us-cp-sgs4x` 的 `UpToDate` 仍为假，KubeadmControlPlane `replicas=2`、`upToDate=1`、`RollingOut=True`。初版写“第二跳在手工去掉门控之后成立”，时序写反了：门控是第二跳结束之后才去掉的。复核后更正（r01-01）。
- 约 10 分钟后（21:26 前后）MachineHealthCheck 按“节点启动超过 600 s”把多出的那台标为不健康，KubeadmControlPlane 删除了它（没有删原来那台）。
- 那台从未认领到主机的 RemoteMachine 删不掉：k0smotron 去读空的 `sshKeyRef`，反复报 `resource name may not be empty`，finalizer 不去掉。人工去掉 finalizer 后才删除完成（21:30:32）。
- 21:28:35，在 F1 那一次重跑（21:26:51–21:30:34）期间，把原来那台 Machine 的 KubeadmConfig 去掉 `featureGates`。21:30:30 起它的 `UpToDate` 为真，KubeadmControlPlane 回到 1/1。

所以 us 的第二跳不能作为 1.36 → 1.37 的实测证据。复核后从干净的单控制面重跑了这一跳，并按 §8.2 A 的产品路径（钉住 etcd）重跑了两跳，见 11.11。

A 要成立，第 6 步“对齐版本”不能只改 `spec.version`，还要把每台 Machine 的 KubeadmConfig 改成 KubeadmControlPlane 按新版本算出的样子：本次碰到的是按版本写入的特性门控（1.35 → 1.36）与钉住的 etcd `imageTag`（钉住时每一跳都有）。这等于在平台里复刻 Cluster API 的“期望 KubeadmConfig”计算（`controlplane/kubeadm/pkg/desiredstate`），跟着上游每个版本变。

复核后按这个改法补跑了一次（us2b，11.11）：etcd 钉住，1.35.10 → 1.36.6 → 1.37.2，第 6 步另对齐这两处。两跳都满足第 1、3、4、5 条，所以在验证 1 的范围内（1.37 → 1.38 按 RFC 推迟）也满足第 2 条。但这是看到第 1 条失败之后改过的候选，不是 RFC 写定的 A；而且对齐的字段是照本次碰到的差异手写的，不是通用的计算。按事先写定的标准，结论仍是“A 原样不成立”。改过的 A 能否进入阶段二，由评审决定，条件见 8.2 的 §12.4 一行。

两次故障注入：

| # | 注入 | 看到的 |
|---|---|---|
| F1 | 第二跳之前，在控制面主机上删掉 `kube-apiserver:v1.37.2` 的镜像，想让就地升级在改动之前失败 | 没有注入成功：`kubeadm upgrade apply` 的预检直接从 `registry.k8s.io` 拉到了这个镜像（虚拟机经 NAT 能访问，3.1），digest 与上游一致，升级照常完成。随后按原计划又执行了一遍同一步（1.37.2 → 1.37.2），24 s 完成、没有改动，说明就地这一步可以重跑 |
| F2 | 工作节点池经重入升到 1.37.2 之前，把工作节点上 v1.37.2 的二进制移走 | 旧 Machine 先按 `maxSurge: 0` 删除（21:30:49），新 Machine 的引导在前置命令处失败，RemoteMachine 的 `BootstrapExecSucceeded` 为假，k0smotron 按退避自行重试（21:34:15、21:37:07……）。这段时间集群里没有工作节点，`data-0` 等 Pod 停在 Pending。21:41:15 放回二进制，下一次重试成功，116 s 后全部就绪，`data-0` 的数据校验通过。从旧节点被删到恢复约 12 分钟 |

hub 的 Kubernetes 升级（§17.4 的三节点流程）就是 uh：kubeadm 标准的高可用升级逐台就地进行，每台约 190–210 s，etcd 3.6.11 与 3.7.0 混跑约 6.5 分钟后全部为 3.7.0；kubeadm 在最后一台完成后才升级 kube-proxy 与 CoreDNS（第一台的日志 `Skipping upgrade of addons because control plane instances … have not been upgraded`）。端点中断只出现在 VIP 持有者重启 kubelet 时；工作负载一个也没有被重建，Service 探测 0 次失败。单节点 hub 的步骤与 us 每一跳的主机部分相同。

### 11.6 控制面端点与节点本地代理（RFC 0004 §9.1、§9.5）

**端点**。全部运行都用 kube-vip ARP 的 VIP 10.70.1.5 作 `controlPlaneEndpoint`，单控制面也一样。26 次重入（含降级）、两轮就地升级之后，端点始终不变，节点与管理集群一直经它访问。经 VIP 读到的 apiserver 证书备用名是 `kubernetes`、`kubernetes.default`、`kubernetes.default.svc`、`kubernetes.default.svc.cluster.local`、本机主机名、`10.96.0.1`、本机节点 IP 与 `10.70.1.5`（Rocky 一轮，重入升级之前），与附录 A 第 18 条一致；`127.0.0.1` 不在其中，所以 P2 用 `tls-server-name` 而不是改证书。代价是 11.1 的约 20 s 中断：每当 VIP 持有者上的 kube-vip 停下，就要等租约过期才转移。重入时 KubeadmControlPlane 按“最老的先删”选 Machine，与谁持有 VIP 无关；就地升级时重启 kubelet 会让 kube-vip 重启（推断：kubelet 换版本后重建了静态 Pod）。

**P2：工作节点 kubelet 改指本机代理**（uh，升级完成后）。工作节点上装 HAProxy，监听 `127.0.0.1:16443`，后端是三台控制面的 6443（TCP 健康检查 1 s 一次）；把 `/etc/kubernetes/kubelet.conf` 的 `server` 改为 `https://127.0.0.1:16443`，加 `tls-server-name: kubernetes`（apiserver 证书的备用名之一，不用改证书），重启 kubelet。然后硬关（`virsh destroy`）当时持有 VIP 的控制面，从服务器经另一台控制面（不经 VIP）每 1 s 读工作节点的 Node 与 Lease。P1 对照：改回指 VIP，硬关新的 VIP 持有者，同样测。

| | VIP 中断 | 工作节点 Lease 相邻两次续约的最大间隔 | 工作节点 Ready |
|---|---|---|---|
| P2（本机代理） | 21.6 s | 12.3 s（续约照常，每 10–12 s 一次） | 一直为 True |
| P1（经 VIP） | 18.5 s | 24.1 s | 一直为 True（未超过 40 s 的判定时限） |

| # | §9.5 标准 | 判定 | 证据 |
|---|---|---|---|
| 1 | `kubeadm join` 与重入之后，改写能被确定性地重新做，或 kubeadm 不覆盖 | 部分满足 | 每次重入，清理删掉 `/etc/kubernetes`，`kubeadm join` 重新写 `kubelet.conf` 并指向端点，所以每次引导之后都要重写（原型是一条 `sed` 加一行 `tls-server-name`，结果确定）。`kubeadm upgrade node` 是否改写工作节点的 `kubelet.conf` 没有测 |
| 2 | KubeadmControlPlane、CABPK 对改写没有冲突 | 满足 | 改写只发生在主机文件上；改写前后 Machine 的 UID、版本不变，没有 rollout |
| 3 | 所选 CNI 能用本地地址访问 apiserver | 没有做 | Calico 经 Service IP 访问 apiserver，而 kube-proxy 的 kubeconfig（集群共用的 ConfigMap）指向端点；本次只改了 kubelet |
| 4 | 关掉一台控制面，工作节点 kubelet 在 30 s 内恢复连接；控制面端点故障时集群内访问不受影响 | 部分满足 | 前半句满足：上表，P2 下续约没有中断（最大间隔 12.3 s）。后半句没有测：`lp-p2.out`、`lp-p1.out` 只记录了 Node 的 Ready 与 Lease，没有在断电期间测集群内的访问。P1 的 24.1 s 不是这一条要证明的量，只作对照。初版把这一条判为“满足”，是把后半句的推断写成了结果，复核后更正（r01-06） |

判定：第 3 条没有做、第 4 条后半句没有测，**无法判定**。P2 只能在四条全部满足时打开，所以维持 P1。

§9.5 只写了“全部满足”与“不满足”两种处置；“不满足”时另要把总体设计 4.5 的“目标形态”一句改为“不提供”。本次是无法判定，不是不满足，这一处置不能按标准直接套用。本文不替评审保留选项，两种做法都写明，由评审决定：(1) 按“没有证明满足即视同不满足”处理，4.5 改为“不提供”；(2) 4.5 维持“目标形态”的写法并注明“验证 1 无法判定”，阶段二按第 3 条与第 4 条后半句补测后再定。(2) 在 §9.5 写定的标准之外，采用时要在 RFC 里明说。

**补记（2026-12-02）**。本节上文是 2026-11-15 的记录，没有改。之后的经过：

- 2026-11-15 负责人按决定 A-1 取“现在补测再定”（[决定记录](decisions-2026-11-15.md)），上面两种做法都没有取；补测的判定标准与“补测后仍无法判定”的处置在补测前写进 RFC 0004 §9.5 末。
- 补测在 2026-11-16 至 11-17（验证服务器的 UTC 日期）做（[补测 S1](s1-host-provider-supplement.md) 第 2、3 节）。四条按所选 CNI（Cilium）判：第 1 条满足（`kubeadm upgrade node` 不覆盖工作节点的 `kubelet.conf`），第 2 条满足，第 3 条满足；第 4 条不满足：硬关 VIP 持有者时工作节点 Lease 最大间隔 45.5 s > 30 s（kubelet 的长连接经本机 HAProxy 落在被关的那台上，HAProxy 不断开已建立的会话），后半句满足（端点故障时集群内访问最长中断 2 s、4 s，拒绝组 0）。本节 P2 那一次（12.3 s）没有碰到这一情形（S1 第 3.6 节）。
- 结论（S1 第 3.6 节）：落预注册映射第二行“任一条不满足”，按 §9.5“不满足”处置，**维持 P1，总体设计 4.5 的“目标形态”一句改为“不提供”**，把握中。补测没有剩下无法判定的项。这一结局以决定 A-3 的补测取“G 不通过”为前提（见第 11.9 节的补记）。
- 2026-11-18 负责人按决定 S-3（[决定记录](decisions-2026-11-18.md)）按冻结的文字维持“不提供”；“本机代理在后端失效时断开会话”写进 RFC 0004 §9.5，作为以后重新考虑 P2 的前提（看到结果之后的处置）；阶段二另写预注册重测。没有采用的是现在打开 `shutdown-sessions`、另写标准重测。

### 11.7 重入中另外看到的

| # | 现象 | 证据 | 影响 |
|---|---|---|---|
| 1 | **新 Machine 要等旧 Machine 完全删除后才创建**（`maxSurge: 0`，KubeadmControlPlane 与 MachineDeployment 都是）。工作节点：旧 Machine 19:39:20 前后消失，新 Machine 19:39:26 创建；旧 Node 被删除，新 Node 同名、新 UID | ua 的 `timeline.log` | RFC 0004 §11.1 第 8 步担心的“按名字删掉新节点”在 v1.14.4 的这两种控制器上没有出现 |
| 2 | **MachineSet 预检在控制面升级期间挡住工作节点池的扩容与替换**：`ControlPlaneIsStable`（控制面正在升级）与 `KubeadmVersionSkew`（次版本不同） | 11.4；源码 `machineset_preflight.go` | 从改 KubeadmControlPlane 的版本，到各工作节点池升完，这些池里的 Machine 坏了也补不上（MachineHealthCheck 删了旧的，新的建不出来）。在 `maxSurge: 0` 下，删除之前没有检查这两项，节点池会先少一台 |
| 3 | **重入升级不升级 CoreDNS**。ua、ub、uc 升到 1.37.2 后 CoreDNS 仍是 v1.14.2（kubeadm 1.37 的默认是 v1.14.6）；kube-proxy 在控制面 rollout 完成后由 KubeadmControlPlane 改为新版本（`UpdateKubeProxyImageInfo` 只在全部 Machine 都是最新时执行） | `run.log` 的 addons 一行；源码 | `kubeadm join` 不碰附加组件，KubeadmControlPlane 只在设了 `dns.imageTag` 时改 CoreDNS。版本元组要显式写 CoreDNS 的 `imageTag`，或由平台管理 CoreDNS（§23 V5） |
| 4 | **同一台主机的清理执行两次**（5.5 第 2 条）在第二段前三轮（ua、ub、uc，k0smotron 日志）又出现 7 次。第二次都紧接在第一次之后（1–3 s），比新 Machine 开始引导早约 17–20 s | 主机上的 `v01-cleanup.log` 与 `v01-bootstrap.log` 合起来的时间线 | 没有撞上新引导；余量只有十几秒，取决于 KubeadmControlPlane / MachineSet 创建新 Machine 的快慢 |
| 5 | **从未认领到主机的 RemoteMachine 删不掉**（11.5） | k0smotron 日志 `Failed to get ssh key … resource name may not be empty` | 自研 provider 要允许删除“未认领”的 `HostMachine` |
| 6 | **版本要由 provider 传到主机**。RemoteMachine 不传，CABPK 的 join 数据里没有版本，原型只好读集群的 `kubeadm-config`（控制面）或按版本建引导模板（工作节点）（4.2） | `bootstrap/kubeadm/pkg/cloudinit` | RFC 0004 §5.6 的 `Bootstrap` 任务要带上 `Machine.spec.version`，主机 agent 据此选二进制，不从引导数据里推断 |
| 7 | **清理残留**。第二段共 26 次重入（Ubuntu 18 次，Rocky 9、Debian 13 各 4 次），都用第 3 版清理，没有一次因为残留而加入失败。第二段没有在每次重入后跑 `hostcheck`，残留只按“重新加入是否成功”判断 | 各轮 `run.log`、主机上的 `v01-cleanup.log` | §23 V4 的“同机重入成功”在三种一级系统、Calico iptables 数据面上成立；“主机上没有清单外的残留”第二段没有逐项核对。nftables 数据面复核后只在 Ubuntu 上补了（11.9）：加入都成功，清理后的残留逐项核对过 |

### 11.8 与 `kk upgrade cluster` 的对照

KubeKey 拿到了：v4.0.10（2026-11-13），它有 `kk upgrade cluster`（`cmd/kk/app/builtin/upgrade.go`、`builtin/core/playbooks/upgrade_cluster.yaml`）。做法与 Cluster API 一侧尽量相同：同样四台 Ubuntu（回到 `clean` 快照，由 kk 自己装 containerd 等），3 台控制面 + 1 台工作节点，同一个 VIP，kube-vip v1.3.1，kube-proxy iptables 模式，同一份 Calico 清单与测试负载。不同之处：

- etcd 用 kk 的默认 `external`：每台控制面上一个 systemd 管理的 etcd 二进制，1.36 的默认是 3.6.8。`kk upgrade cluster` 默认不升级 etcd（要 `--all` 或 `--set upgrade.etcd=true`）。
- kube-vip 的静态 Pod 由 kk 的模板生成，租约 5 s（Cluster API 一侧是 15 s）。
- kk 对 inventory 里没有写的 localhost 也执行 “all” 组的角色（`pkg/variable` 里 “all group includes implicit localhost”），会改它的系统设置；所以 kk 跑在服务器上的一个容器里（`kubekey/kk.sh`），不改服务器本身。`cni.type` 不支持 `other`，用 `none` 后另装 Calico。
- kk 经 `k8s.m.daocloud.io` 按标签拉取 kube-* / CoreDNS / pause，拉到后在节点上逐个与上游 digest 核对，全部一致（`kubekey/images.sh verify`）。

装机（kk create）从 `clean` 起用了约 14 分钟，含装系统包与 containerd，与 Cluster API 一侧用 `v01-prep` 主机的装机时间不可比。

升级 1.36.6 → 1.37.2：

| 项 | 同机重置重入（ua） | Cluster API 暂停后就地 kubeadm（uh） | `kk upgrade cluster` |
|---|---|---|---|
| 用时 | 控制面 530 s + 工作节点 127 s | 644 s（只做了控制面） | 第一次 333 s 后失败；重跑 481 s 成功 |
| 端点中断（段数 / 合计 / 最长） | 8 / 58.5 s / 20.0 s | 2 / 43.2 s / 21.7 s | 第一次 15 / 69.7 s / 9.9 s；重跑 10 / 37.0 s / 9.1 s |
| 经 Service 的访问 | 最大间隔 22 s；工作节点重入时其上的 Pod 全部重建 | 0 次失败 | 两次运行期间 0 次失败 |
| 工作负载 | 每个节点上的 Pod 都被驱逐重建；`data-0` 约 2 分钟不可用，本地卷数据保留 | Pod UID 不变、重启 0 | Pod UID 不变、重启 0（kk 不封锁、不排空节点，文档也这样写） |
| etcd | 3.6.11 → 3.7.0（逐个替换成员） | 3.6.11 → 3.7.0（逐台就地） | 不变，仍是 external 3.6.8 |
| CoreDNS | 不变（v1.14.2） | kubeadm 升到 v1.14.6 | 不变（v1.14.2），见下 |
| 版本偏差 | 先控制面后工作节点，kubelet 不新于 apiserver | 同左（工作节点未升） | kk 在升级控制面之前就把四个节点的 kubelet 都换成 1.37.2 并重启，约 7 分钟里 1.37 的 kubelet 对 1.36 的 apiserver，不符合“kubelet 不新于 apiserver”的偏差规则 |
| 降级 | R-a：调低版本经重入（11.4） | kubeadm 不支持 | kk 文档要求目标版本高于当前，不支持 |

失败与恢复：

| | 看到的 |
|---|---|
| kk | 第一次在第一台控制面的 `kubeadm upgrade apply` 失败：静态 Pod 已经换成 1.37.2，到 `addon/coredns` 阶段经 VIP 列 apiserver Pod 超时（`net/http: request canceled (Client.Timeout exceeded while awaiting headers)`），正是 VIP 切换的那几秒。集群停在“第一台控制面 1.37、另两台 1.36、全部 kubelet 1.37”，没有少节点，工作负载不受影响。重跑同一条命令：kk 看到 `kubeadm-config` 已是 1.37.2，跳过 `upgrade apply`（kk 的幂等保护），继续 `upgrade node` 其余节点，成功。代价是这次没有执行的附加组件升级没有补上：CoreDNS 仍是 1.36 的 v1.14.2 |
| 同机重置重入 | F2（11.5）：旧节点在失败之前已被删除，节点池少一台，其上的 Pod 一直 Pending；k0smotron 自行重试，制品放回后自动恢复，共约 12 分钟。主机每次从清理后的状态重新引导，失败不会留下半升级的节点。控制面重入失败时会只剩两个 etcd 成员（RFC 0004 §11.3 第 7 条），本次没有注入 |
| 就地（kubeadm） | 同一步重跑是安全的（11.5 F1 之后重跑 24 s 完成）。kubeadm 失败时会把静态 Pod 清单换回备份（kubeadm 的行为，本次没有触发）；一旦部分节点已就地升级，没有“回到旧版本”的路径 |

小结（只作记录，RFC 0004 §23 V9 不判定）：

- **中断**。端点的中断三种做法量级相同，都由 VIP 切换决定；kk 的 kube-vip 租约短，单段短但次数多。工作负载的差别最大：就地升级（kk 与 kubeadm）不动 Pod，重入每台都要排空、重建其上的全部 Pod，本地卷的 Pod 要等这台主机回来。
- **失败恢复**。就地升级失败时不少节点、可以原地重跑，但会留下版本混杂的节点，附加组件可能漏升；重入失败时节点先没了，要等主机修好，但不会留下半升级的主机。
- kk 默认不动 etcd、先换全部 kubelet，这两点与本项目“版本元组整体升级、先控制面后工作节点”的做法不同。

kk 的运行只做了一次；失败是环境里的 VIP 切换造成的，不代表 kk 在别的环境里同样会失败。

### 11.9 §10 默认 CNI 的复核标准（Calico nftables 数据面）

**初版的偏差**。第二段原有的运行全程用 Calico 清单式安装的默认 iptables 数据面（IPIP）与 kubeadm 默认的 kube-proxy iptables 模式。总体设计 4.5 定的是“kube-proxy 用 nftables 模式”，RFC 0004 §10 要求在装机矩阵里同时跑 Calico 的 nftables 数据面。初版没有照做，也没有说明；原因只是沿用了第一段的安装方式，没有别的理由。初版的探测也不是第 3 条定义的量：Service 的后端含正在被排空的控制面，没有测 Pod 到 Pod 与 NetworkPolicy。那组数据只作记录：控制面经重入升级时，从未被排空的工作节点经 Service 访问的最大间隔 8–22 s；三控制面就地升级时没有一次失败。

复核后在 Ubuntu 上补跑一轮（un，11.11 的环境）。Rocky 9、Debian 13 没有在 nftables 数据面上跑，Alma 9 没有虚拟机。

**做法**。3 台控制面（ubuntu2404-1–3）+ 1 台工作节点（ubuntu2404-4），1.36.6，etcd 钉 3.6.11-0。

- 数据面：CABPK 不带 KubeProxyConfiguration，首台控制面 init 之后把 `kube-proxy` ConfigMap 的 `mode` 改为 `nftables` 并重启；Calico 仍是清单式安装、IPIP，另设 `FELIX_NFTABLESMODE=Enabled`（`run.sh` 的 `NFT=1`）。核对：每个节点上有 `ip kube-proxy`、`ip6 kube-proxy`、`ip calico`、`arp calico-arp` 四张 nft 表；kube-proxy 日志 `Using nftables Proxier`；calico-node 日志 `Parsing value for NFTablesMode: Enabled`。iptables 里只剩 kubelet 自己的 8 条（`KUBE-FIREWALL`、`KUBE-KUBELET-CANARY`、`KUBE-IPTABLES-HINT`）。重入加入的节点读同一个 ConfigMap，升级之后仍是 nftables。
- 探测（`upgrade/netprobe.sh`）：每个节点一个钉在该节点的 echo，各配一个无头 Service（解析 Pod IP）与一个只有这一个后端的 ClusterIP Service；NetworkPolicy 只允许 `role=allow` 的 Pod 访问 echo。两个 DaemonSet（`role=allow`、`role=deny`）在每个节点上每秒并发访问其他每个节点的 echo，Pod IP 与 ClusterIP 各一次，超时 1 s，结果写到主机目录（被重入的节点上的记录也留得下）。同一对节点相邻两次探测的间隔：1 s 占 88%，2 s 占 12%（busybox 的 `wget` 与 fork 在 2 vCPU 上的开销），偶有 3–4 s。
- “没有被排空的节点之间”（`upgrade/netprobe_analyze.py`）：节点 N 从它的 Machine 出现删除时间起，到 N 上新的 echo Pod 第一次 Ready 再加 35 s 为止，算排空与重入窗口；源或目的在窗口内的样本不计入连通的统计。后延 35 s 是为了盖住无头 Service 的解析刷新（kubeadm 的 CoreDNS 给这类记录的 TTL 是 30 s）。这个后延是测量方法的需要，不是标准的一部分，所以 NetworkPolicy 的不符另按“窗口内外都看”统计。

**结果**（`logs/p2-un/`：`job.out`、`job.followup.out`、`job.followup2.out`、`net/`、`net-pods.log`）

| # | 标准 | Ubuntu（un） | 判定 |
|---|---|---|---|
| 1 | 任一一级系统上装机或扩缩失败，且不是平台自身的问题 | 装机 3 + 1 成功（368 s）。控制面 3 → 1（约 106 s）→ 3（约 186 s）成功；`jobs/nft.sh` 里第一次缩容被准入拒绝（`maxSurge: 0` 时缩容要求副本数至少 3），改 `maxSurge: 1` 后做的（`jobs/nft-followup.sh`），与数据面无关。控制面与工作节点经重入升到 1.37.2 成功（527 s、96 s） | Ubuntu 上没有出现。Rocky 9、Debian 13、Alma 9 没有在 nftables 数据面上跑，整条**无法判定** |
| 2 | 同机重置重入后，残留使重新加入失败，且清理清单不能覆盖 | nftables 数据面下：升级的 4 次重入、缩容后的 2 次再认领、对照二第二轮的 4 次重入，全部加入成功（对照二第一轮在 iptables 下的 4 次也都成功）。缩到 1 时在两台空闲主机上跑 `hostcheck`：没有 `kube-proxy`、`calico` 的 nft 表，没有 `cali*`、`tunl0`、`vxlan` 接口，iptables 的 KUBE-/cali- 规则为 0，没有 VIP、容器、Pod 沙箱，`/etc/kubernetes`、`/var/lib/kubelet`、`/var/lib/etcd`、`/var/lib/calico` 都已删除。第 3 版清理已含“删除 kube-proxy 与 calico 的 nft 表”一步。删除整个集群之后（apiserver 已不在）四台同样没有这些残留，只有 CRI 里留着已停止的 Pod 沙箱（控制面各 4 个、工作节点 1 个），与 5.5 第 7 条同类；ubuntu2404-3 上的残留 VIP 由清理删掉（`hostcheck-after-delete.log`） | 同上，Ubuntu 上没有出现，整条**无法判定** |
| 3 | 1.36 → 1.37 升级期间，没有被排空的节点之间 Pod 到 Pod、Pod 到 Service 任一次中断超过 5 s；或 NetworkPolicy 的预期结果出现一次不符 | 连通：计入的样本 Pod 到 Pod 2607 个、Pod 到 Service 2608 个，失败 27 个、35 个，最长中断都是 4 s（工作节点 → ubuntu2404-1，01:43:38）。NetworkPolicy：窗口外 0 次不符；窗口内有 1 次——01:43:55，ubuntu2404-2 上的拒绝组访问刚重入回来的 ubuntu2404-3 上的新 echo，Pod IP 与 ClusterIP 两种方式都成功了一次（那个 Pod 01:43:50 Ready，前后的探测都被拒绝） | 见下文 |

**这一次意外放行算不算**。它落在本文为 DNS 刷新加的 35 s 后延里，按分析脚本是“窗口内、不计入”。但那时 ubuntu2404-3 已重新加入、其上的 echo 已 Ready 5 s，它已经不是“被排空的节点”。后延是测量方法的需要，不是标准的一部分，所以本文把它算作一次不符。按这个理解，第 3 条在 Ubuntu 的这一轮里**成立**：出现了一次 NetworkPolicy 的不符。

为了看它是不是 nftables 数据面特有的，在同一个集群上做了两组对照（版本不变）：

| 对照 | 做法 | nftables 数据面 | iptables 数据面（kube-proxy 改回 `iptables`、`FELIX_NFTABLESMODE=Disabled`） |
|---|---|---|---|
| 一：只重建 Pod，不重入（`jobs/nft-followup.sh`） | 轮流删掉 ubuntu2404-1、ubuntu2404-4 上的 echo，各 6 次，每次看 30 s | 12 次里 0 次意外放行 | 12 次里 0 次 |
| 二：重入（`jobs/nft-followup2.sh`，`spec.rollout.after` 触发，3 台控制面与 1 台工作节点各重入一次） | 同升级时的探测与窗口 | 4 次重入里 0 次 | 4 次重入里 1 次：02:21:22–23，ubuntu2404-3、ubuntu2404-1 上的拒绝组访问刚重入回来的 ubuntu2404-2 上的新 echo，Pod IP 一次、ClusterIP 两次成功，在那个 Pod Ready 之后 5–6 s |
| 另：缩容后再认领（对照一之前的 1 → 3） | 事后按同样的办法查了全部记录 | 2 次再认领里 1 次：01:53:38，工作节点上的拒绝组访问刚再认领回来的 ubuntu2404-1 上的新 echo，Pod IP 与 ClusterIP 各一次，在那个 Pod Ready 之后 6 s | — |

合起来：nftables 数据面下节点加入 10 次（升级 4、再认领 2、对照二 4），2 次出现意外放行；iptables 数据面下 4 次，1 次出现；单纯重建 Pod 24 次，0 次。四份探测记录里拒绝组成功的样本只有这三处（01:43:55、01:53:38、02:21:22–23）。

对照二里两种数据面的连通也都没有超过 5 s：iptables 那一轮最长 5 s（ubuntu2404-2 → ubuntu2404-1，02:14:54，正好在 ubuntu2404-1 的窗口起点之前；`timeline.log` 每 5–10 s 记一次，窗口起点会晚几秒），nftables 那一轮最长 3 s。

读法：

- 意外放行只在**节点刚加入**（重入或再认领）之后出现，单纯重建 Pod 时两种数据面都没有；两种数据面都出现过。所以它不是 nftables 数据面特有的，而是“刚加入的节点上，新 Pod 已 Ready 5–6 s、Calico 的策略还没生效”的约 1–2 s（推断：kubelet 在 calico-node 完成策略同步之前就把 Pod 调度并启动起来了；没有取到当时 Felix 的日志，机理没有核实）。
- 次数不多（14 次加入里 3 次，每次 1–3 个样本），只在 Ubuntu 上、一个集群里看到。

**判定（§10）**。§10 写定“出现任一条即重新评估 Cilium，不退回 iptables 模式而不改总体设计 4.5”。

- 第 1、2 条：Ubuntu 上没有出现；其余一级系统没有在 nftables 数据面上跑，**无法判定**。
- 第 3 条：连通一项没有出现；NetworkPolicy 一项在 nftables 数据面上出现了一次不符，按上文的理解**成立**。

所以按 §10 的规则，**触发“重新评估 Cilium”**，把握低。理由与保留：

- 若把刚重入回来的节点仍算作“被排空的节点”，这一次不计，结论就变成“维持”。本文不取这个理解：那时节点已加入、Pod 已 Ready 并在接收流量。
- 对照显示 iptables 数据面同样会出现，所以“退回 iptables”本来就解决不了，这与 §10 的写法一致。重新评估时要看 Cilium 在新加入的节点上是否有同样的空档，不能只比数据面。
- 不论 CNI 选哪个，同机重置重入都要补一道门禁：新节点上 CNI 的策略同步完成之前，不让工作负载调度上去（建议见 8.2 的 §11.1 一行）。

**补记（2026-12-02）**。本节上文是 2026-11-15 的记录，没有改。2026-11-15 负责人按决定 A-3 取“现在评估”、按决定 A-4 取“现在补两种”（[决定记录](decisions-2026-11-15.md)），判定标准在补测前写进 RFC 0004 §10。补测在 2026-11-16 至 11-17（验证服务器的 UTC 日期）做（[补测 S1](s1-host-provider-supplement.md)）；2026-11-18 负责人对补测留给人定的事作了决定（[决定记录](decisions-2026-11-18.md)）。

- **重新评估 Cilium**（决定 A-3，S1 第 1 节）：落预注册映射“G 不通过｜C 通过”一行，**默认 CNI 改选 Cilium（1.20，替代 kube-proxy）**，把握中。Cilium（C 组）第 1–5 条都满足：18 次有效加入 0 个放行样本，余量全为正，最长中断 4 s。Calico 加启动污点门禁（G 组）第 3 条（最长中断 12 s）与第 6 条（kubeadm 控制面 join 不按 `taints` 登记 Node，门禁做不到）不满足，26 次加入 0 个放行样本；改选由这两条触发，不是因为加门禁之后仍有放行。G 组落“不通过”还是“无法判定”，计数前冻结的文字两种读法都有依据、没有写哪个优先；负责人按决定 S-1 取“不通过”，这是看到结果之后定的读法（S1 第 1.6 节）。
- **本节的意外放行**（上文“没有取到当时 Felix 的日志，机理没有核实”）：S1 的对照 B 组（Calico，无门禁）复现了放行，18 次加入里 4 次、9 个样本，都与该节点 Felix 首次写完数据面在同一秒，机理对得上（S1 第 1.5 节）。
- **第 1、2 条的补跑**（决定 A-4，S1 第 4 节）：Calico nftables 数据面上，第 1、2 条在 Rocky 9、Debian 13 上都没有出现，把握中；Rocky 9 连通最长 3 s、放行 0。Debian 13 的 nftables 数据面下升级与重入时连通中断 6–8 s（> 5 s，原因没有查清），按规则在 Debian 13 上跑了 Cilium 对照 `dc`：一次控制面重入失败，第 1 条出现，第 2 条与连通只跑到第 1 轮、无法判定；失败的原因不明，不一定与所选 CNI 有关（S1 第 4.5、4.6 节）。A-3 的结论按“否则维持本表结论”定稿，Debian 13 的这两件事写进 RFC 0004 §10 作已知问题。Alma 9 仍没有跑，在阶段一 F 线的装机 e2e 里判。
- **所选 CNI（Cilium）在 Rocky 9、Debian 13 上的完整一轮**（决定 S-5，S1 第 5 节）：判定标准在计数运行前写定（分支 `spike/01-host-provider` 的 `spikes/01-host-provider/supplement/prereg-S5.md`，第 2、3 节提交 `13114f6`）。补记（2026-12-06）：2026-12-06（验证服务器的 UTC 日期）按决定 G-3 补跑，第 8 节方法冻结 `23fb51a` 在第一次计数运行之前；两种系统各做了一次计数运行（Rocky 9 `rc`、Debian 13 `dc2`），**都“没有出现”**，落 S-5 预注册第 3 节第一行，把握中（报告作者看到结果之后定的档，负责人 2026-12-06 认可（决定 T-6）；S1 第 5.7 节）。装机 3 + 1、3 → 1 → 3、`rollout.after` 2 轮各步都成功，10 次加入都成功，第 1、2 条都没有出现；连通 T0–T1 整段最长中断 Rocky 9 为 Pod 2 s、Service 2 s，Debian 13 为 Pod 4 s、Service 4 s；按预注册 2.4 认出的节点停顿 0 次。整轮重跑 0 次，没有被归“服务器”的失败或超过 5 s 的中断，“有宿主侧证据可重跑”这条豁免没有用到（A-3 的 C 组与 Calico 各组没有这条豁免）；试运行里没有不能归原型脚本的失败或超过 5 s 的中断。所选 CNI 仍是 Cilium；`dc` 的“出现”作为一次没有复现的已知问题记进 RFC 0004 §10，原因不明，不一定与所选 CNI 有关，按预注册第 4 节的检出力不写成已排除。Alma 9 仍在阶段一 F 线的装机 e2e 里判。结果 `9000bb3`（`rc`）、`ed9f65c`（`dc2`），都只在本地分支。前情：2026-11-18 只做完 Rocky 9 的一次试运行（不计数）就中断，2026-12-02 按第一个占用期（到 2026-11-26）两种系统记无法判定，已由这次按决定 G-3 的补跑接替。

### 11.10 清理

第二段结束时已删除：管理集群 `v01-mgmt`；它的 docker 网络 `v01-kind`；服务器 `FORWARD` 链上那条 `v01-kind-to-matr-lab` 放行；服务器 containerd 的 `v01` 命名空间（镜像、快照、内容都已删）；KubeKey 用的容器 `v01-kk` 与它的基础镜像；虚拟机 `ubuntu2404-2`–`4`、`rocky9-2`–`4`、`debian13-2`–`4`。`ubuntu2404-1`、`rocky9-1`、`debian13-1` 与 `ubuntu2404-off1` 恢复到快照 `clean` 并关机，三台的 `v01-prep` 快照已删，只留 `clean`。

保留的只有服务器上的工作目录 `~/validations/v01/`：日志（`logs/`，本报告引用的证据）、制品缓存（`cache/`、`repo/`、`kk/`）与 `v01-capi` 密钥（`keys/`；恢复到 `clean` 的虚拟机上已没有这把公钥）。

复核后补做（11.11）结束时，回到同样的状态：重建的 `v01-mgmt`、`v01-kind` 网络与 `FORWARD` 放行已删除；`ubuntu2404-2`–`4` 已删除；`ubuntu2404-1` 恢复到 `clean` 并关机，`v01-prep` 快照已删；服务器 containerd 里没有 `v01` 命名空间，没有 `v01-` 开头的容器。另更正一处：初版说服务器上“已没有 v01 的后台进程”，复核后清理时发现还留着 12 个第二段的 `tail -F`（观察作业日志用，只读），已结束。日志新增 `logs/p2-us2a/`、`logs/p2-us2b/`、`logs/p2-un/`、`logs/rerun/`，工作目录约 2.3 GB。

### 11.11 复核后补做的实验（2026-11-16）

独立复核提出 8 条意见，其中两条（r01-01、r01-02）需要补实验。补做在同一台验证服务器上：按第 10 节第 1–4 步重建了管理集群 `v01-mgmt`（同样的版本与 digest），重新建了 `ubuntu2404-2`–`4`（同一个 Ubuntu 镜像与地址），四台主机按第二段的做法准备后打 `v01-prep` 快照；每一轮之前都恢复到这个快照，主机是干净的。服务器负载这时在 2–12 之间，比第二段低。代码改动见 4.2 表末三行与第 10 节第 12、13 步。

**单控制面就地升级的重跑（r01-01）**

us2a：原样的 A，etcd 不钉。us2b：改过的 A，etcd 钉住，两跳。两轮都是 1 控制面（ubuntu2404-1）+ 1 工作节点（ubuntu2404-4），带与 us 相同的两个 MachineHealthCheck 与测试负载（`logs/p2-us2a/`、`logs/p2-us2b/`）。

| 运行 | 跳 | 第 6 步对齐了什么 | 主机上 | 暂停窗口 | 端点中断（段数 / 合计 / 最长） | 解除暂停 180 s 后 |
|---|---|---|---|---|---|---|
| us2a | 1.36.6 → 1.37.2（etcd 3.6.8 → 3.7.0，kubeadm 默认） | 只改 KubeadmControlPlane 与 Machine 的 `spec.version` | 成功，297 s | 347 s | 4 / 209.9 s / 119.0 s | Machine UID 不变（`b8343a3f…`），`UpToDate` 为真；KubeadmControlPlane 1/1，`RollingOut=False`，`generation=2`、`observedGeneration=2`；控制器日志里没有本集群的 rollout 原因 |
| us2b | 1.35.10 → 1.36.6（etcd 3.6.6-0 → 3.6.11-0） | 另改 KubeadmControlPlane 与 KubeadmConfig 的 etcd `imageTag`，去掉 KubeadmConfig 里的 `ControlPlaneKubeletLocalMode` 门控 | 成功，219 s | 269 s | 3 / 146.1 s / 78.9 s | Machine UID 不变（`02b9ce53…`），`UpToDate` 为真；KubeadmControlPlane 1/1，`RollingOut=False`，`generation=2`、`observedGeneration=2` |
| us2b | 1.36.6 → 1.37.2（3.6.11-0 → 3.7.0-0） | 另改两处的 etcd `imageTag`（门控已不在） | 成功，214 s | 262 s | 3 / 147.4 s / 71.0 s | 同上，`generation=3`、`observedGeneration=3`；控制器日志里没有本集群的 rollout 原因 |

其余几条，两轮相同：

- 第 3 条：观察窗内 `kubeadm-config` 的 resourceVersion 不变（us2a 1671 → 1671；us2b 1636 → 1636、2598 → 2598）。kube-proxy 为目标版本；CoreDNS 由 kubeadm 升级（1.37.2 时 v1.14.6），KubeadmControlPlane 没有再改。
- 第 4 条：升级前写入的 marker ConfigMap 都在；`data-0`、两个 echo、client、scratch 的 Pod UID 在各次快照里不变，重启次数 0。etcd 结束时为 3.7.0（us2b 第一跳后为 3.6.11）。经 Service 的探测：us2a 失败 1 次、最大间隔 3 s；us2b 第一跳 1 次、4 s，第二跳 6 次、25 s（推断与 kubeadm 替换 CoreDNS、kube-proxy 同时，与 us 第二跳的 44 s 同类）。
- 第 5 条：两个 MachineHealthCheck 都没有 `MachineMarkedUnhealthy` 事件。
- 单控制面时端点每跳合计约 150–210 s 不可用，与 us（约 150 s）同一量级；us2a 的主机一步更慢（297 s 对 214 s），用时只作量级参考。
- us2b 第一次运行时，首台控制面刚 Running，装 Calico 时端点报 `no route to host`（推断 kube-vip 正从 `super-admin.conf` 换回 `admin.conf` 而重启），`wait-init` 失败。集群与主机没有动，`run.sh` 补了“先等端点可达”之后从 `wait-init` 续跑（`job.out` 里有记录）。这与 §12.4 的判定无关。

结论（只改证据，不改判定）：

- 原样的 A：1.36 → 1.37 在 etcd 不钉时成立（us2a），1.35 → 1.36 不成立（us 第一跳），钉住 etcd 时每一跳都不成立（代码层复现）。§12.4 判定标准 1、2 仍不满足，A 原样不成立。
- 改过的 A：在 1.35 → 1.36 → 1.37 两跳上满足五条（各一次）。它是看到结果之后改过的候选，对齐的字段是照本次碰到的差异手写的。
- 按事先写定的标准，§12.4 的结论不变；改过的 A 的这次结果交评审（8.2 的 §12.4 一行）。

**nftables 数据面（r01-02）**

un 一轮及两组对照的做法、数据与判定见 11.9。要点：装机、扩缩（3 → 1 → 3）、升级的重入都成功，清理后没有 kube-proxy 与 calico 的 nft 表残留；升级期间连通最长中断 4 s；节点刚加入后 5–6 s 出现过 NetworkPolicy 的意外放行，iptables 数据面同样出现，按 §10 触发重新评估 Cilium。
