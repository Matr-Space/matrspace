# 验证 2：以 OCM 为内核，还是自研薄 agent

| 项 | 内容 |
|---|---|
| 对应 | 总体设计 11.1 第 2 项 |
| 相关 RFC 小节 | RFC 0002 §3（§3.1 判定标准、§3.3 结论为 OCM 时的改写范围）、§17 验证 2；受影响的 §4.2–§4.7、§5.3–§5.4、§5.7、§6、§6.9、§7.1、§9.5、§12、§13 |
| 日期 | 2026-11-15（复核意见处理后修订同日） |
| 分支 | `spike/02-ocm-vs-agent`（原型在 `spikes/02-ocm-vs-agent/`） |
| 结论 | 维持自研薄 agent，把握：高。OCM v1.4.0 默认配置下第 1、2 点不满足（gRPC 驱动卡在网络一项，csr 驱动卡在凭据一项），按规则直接维持自研；把 hub 的 kube-apiserver-client 签发者换成另一个 CA、由网关认证并以 front-proxy 身份转交后，csr 驱动能满足第 1、2 点，但第 3 点 OCM 不占优（成员侧镜像数超出初值，租户内容体积约为自研估算的 30 倍），结论不变。还有一个没有实测的组合要靠第 4–6 点的差距判定，见 §6。service-proxy 只对照其威胁模型，不复用 |

## 1. 要回答的问题

照录总体设计 11.1 第 2 项：

- 自研薄 agent，还是以 OCM 为内核。

“做什么”一栏（照录）：

- 用 OCM 的注册、ManifestWork、addon-framework 承载平台自有 CRD。
- 评估 cluster-proxy 的 service-proxy 能否承载 agent 侧 impersonation（直接复用，或只对照其威胁模型）。

## 2. 事先定下的判定标准

总体设计 11.1 第 2 项（照录）：

> 按下面三点判定。前两点任一不满足（必须直连，或不能只经一个端口）即维持自研，因为与 4.4“agent 只需访问网关的一个 HTTPS 端口”相抵；都满足时再比第三点，对照 3.2 与第 9 节的占用目标。
>
> - 成员集群是否必须直连 hub 的 kube-apiserver。
> - addon 能否只经网关的一个 HTTPS 端口下发。
> - agent 体积与离线镜像数量。

RFC 0002 §3.1 把这三点写成可测的条件，并追加四点（照录表格的“条件”“怎样测”“不满足时”三列）：

| # | 条件 | 怎样测 | 不满足时 |
|---|---|---|---|
| 1 | 成员集群不需要直连 hub 的 kube-apiserver | 两项都要满足。**网络**：成员集群只能到达 hub 的一个 TCP 443 端点，其后是终结 TLS 的反向代理，其余端口一律丢弃。**凭据**：成员集群持有的任何凭据都不被 hub kube-apiserver 直接接受。检查方法：看 OCM 注册签出的凭据由谁签发、hub apiserver 是否直接接受它（签发者未核实，在验证中确认）。只看网络不够：在 443 上放一个四层转发到 hub apiserver 就能通过网络一项，而总体设计要排除的正是成员集群持有 hub apiserver 的凭据、直接与它通话 | 维持自研（总体设计的标准） |
| 2 | addon 能只经网关的一个 HTTPS 端口下发与回报 | 第 1 点的网络与凭据条件下，注册、ManifestWork 下发与状态回报、至少一个 addon 的安装与状态回报全部可用 | 维持自研（总体设计的标准） |
| 3 | agent 体积与离线镜像数量 | 在 §10.1 定义的基准规模下测成员集群侧的镜像数与单副本常驻内存 | 初值：镜像数不多于自研估算加 2，常驻内存不超过 200 MiB（第 9 节）。超出任一项，判 OCM 在这一点上不占优 |
| 4 | hub 恢复旧快照后的销毁性差异能被拦截 | 在 hub 上删除一个 ManifestWork 后恢复删除前的快照、再恢复删除后的快照，观察成员集群上的资源；要求做到“不删、只报告”。观察时长不短于 OCM 文档写明的任何清理宽限期的 2 倍，查不到时不短于 24 小时，期间每 10 分钟核对一次资源是否还在 | 见表后 |
| 5 | 单集群模式不多出组件 | hub 只有自己一个集群时，按 OCM 的方式需要额外部署哪些进程 | 单集群模式另走 §13 的进程内方案；两套代码路径的维护成本计入第 3 点 |
| 6 | 每集群命名空间与 hub 一侧的 RBAC 隔离达到 §5.4 的契约 | 验证开始前把 §16 的冒充用例翻译成 OCM 上的四个用例：集群 A 的凭据读写 B 的命名空间；改写 B 的 ManifestWork 状态；以 A 的身份冒充 B 注册；B 删除后同名重建，A 的旧凭据被拒绝 | 见表后 |
| 7 | 能承载 hub 生成的租户内容 | 单集群 2,000 个环境命名空间、每个 6 个在用角色时，内容的大小与下发延迟（§6.4 的规模） | 记录差距；差距超过自研估算的 2 倍时并入第 3 点，按“不占优”处理 |

第 4、6 点怎样计入（照录 RFC 0002 §3.1 表后）：

> **负责人确认之前按 11.1 的现行规则执行**：第 4、6 点与第 7 点一样只记录差距、计入第 3 点的比较，不单独否决。

两份文档的关系：

- RFC 0002 的第 1、2 点比总体设计具体（网络加凭据两项、用现成反向代理充当网关替身），按“以更具体的为准”执行；两者不相抵。第 4–7 点按 RFC 的现行规则只记录。
- RFC 0002 内部有一处口径差别，记录在此，不改判定：§3.1 把网关替身写定为“终结 TLS 的反向代理”；而 §5.2 要求 hub 入口四层直通，§9.4 (b2) 把“入口按 SNI 分流给自己终结 mTLS 的后端”列为隧道的候选。按 §9.4 (b2) 的口径，OCM 的 gRPC 服务也可以挂在 SNI 分流之后，gRPC 驱动就能通过网络一项（见 §5 第 1 点）。本验证按 §3.1 事先写定的口径判定。今后重新评估 OCM 时，要先定用哪种口径。
- 第 6 点第 4 个用例的原文是“A 的旧凭据被拒绝”，RFC 0002 §16 的对应用例是“B 被删除后同名重建，用 B 的旧证书连接”；本验证按 §16 测 B 的旧证书，并在结果里注明。

## 3. 环境与版本

| 项 | 版本与来源 |
|---|---|
| 验证服务器 | VMware 虚拟机，Ubuntu 26.04 LTS，内核 7.0，16 vCPU（x86-64-v2），内存约 61 GiB；docker-ce 29.9.3（containerd 镜像存储）。本项没有用虚拟机与嵌套虚拟化 |
| kind | v0.33.0；节点镜像 `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5`，与 kind v0.33.0 发布说明一致（经 GitHub API 核对）；Kubernetes v1.37.0，etcd 3.7.0；kubectl v1.37.2 |
| OCM | v1.4.0（2026-10-07）。镜像全部直接从 quay.io 拉取（`quay.io/open-cluster-management/*:v1.4.0`），digest 见下表 |
| clusteradm | v1.4.0，在服务器上经 goproxy.cn 用 `go install` 从源码构建。它要求 Go ≥ 1.26.2，Go 自动切换到 go1.26.11 工具链（同样经 goproxy.cn 取得） |
| addon-framework | v1.4.0（Go 模块，经 goproxy.cn）；原型另依赖 `open-cluster-management.io/api` v1.4.0、`sdk-go` v1.4.0 |
| cluster-proxy | v0.13.0，只读源码（Go 模块缓存），没有部署 |
| 网关替身 | nginx 1.30.6：`quay.io/nginx/nginx-unprivileged:1.30.6-alpine@sha256:6b0610b60dff09248d642643a29393543a92eb355b00bbd1d12c7af562ef94c4`，由上游直接发布到 quay.io，按 digest 拉取 |
| Go | 1.26.1（原型的编译） |

OCM 镜像（成员集群节点上 `crictl images` 报告的大小）：

| 镜像 | digest | 大小 |
|---|---|---|
| `registration-operator:v1.4.0` | `sha256:dd9699e34ce761de289fe00d5a6554cdbba26cf42418d742ed806921aafd3d3e` | 89.6 MiB |
| `registration:v1.4.0` | `sha256:d7c98339085630210e10d1735008e447503b7095a2baf04f867a7bc585e4a0ef` | 139.5 MiB |
| `work:v1.4.0` | `sha256:997310dadb3dbb848795da7f2615cdea585340a8bb93ca3624de866c8e9bca42` | 88.8 MiB |
| `placement:v1.4.0`（只在 hub） | `sha256:81f90898e0905ae77403c5c92220ba046cda8a40eafdf773ee514a4dbc8c2a69` | 53.1 MiB |
| `addon-manager:v1.4.0`（只在 hub） | `sha256:38b46afe1183312d41ab5fa7793859db7a4a317ea4a5bcff7229f37a0a892ba0` | 56.0 MiB |

环境因素：

- 没有用 Docker Hub 镜像站：所需镜像都在 quay.io、registry.k8s.io 上，服务器直连可达。
- 服务器是共用的，本项运行期间另有多项验证同时在跑（另有别项的 kind 集群；复核者还看到 4 台虚拟机与第 3 项的压测）。首轮运行（约 14:10–17:31，时间均为 UTC）没有记录负载。复核者约 17:40 看到 1 分钟负载为 85–96（16 vCPU）。补做一轮（§4 步骤 14）记了负载，1 分钟负载在 17–65 之间（`logs/30-env.log`）。负载会影响第 7 点的延迟与第 3 点的读数，不影响体积、凭据与通过与否的结果（推断）。
- 宿主机 `fs.inotify.max_user_instances` 为 512，已被占满。本项原计划建两个成员集群，第二个（v02-m2）的 kube-proxy 报 `fsnotify watcher init: too many open files` 起不来，于是删掉它；第 6 点的集群 B 改为照 klusterlet 的做法直接向 hub 注册（见 §4 步骤 9）。没有改宿主机的内核参数。
- 第 3 点的“基准规模”只是 API 对象：100 个没有 kubelet 的节点、5,000 个指定到这些节点上的 Pod。
- 拓扑：hub 集群 `v02-hub` 接在 docker 网络 `v02-hubnet`，成员集群 `v02-m1` 接在 `v02-memnet`，两个网络之间不转发；只有网关替身容器 `v02-gw` 同时接在两边，并且只监听容器内的 443，不发布宿主机端口。

## 4. 做了什么

脚本都在 `spikes/02-ocm-vs-agent/scripts/`，按编号执行；完整顺序见 `00-run-all.sh`（事后整理的顺序，与首轮实际运行有三处差别，见 §9）。服务器上的输出在工作目录 `~/validations/v02/` 的 `logs/` 下，文件名带同样的编号。

1. **集群与网络**（`01-clusters-up.sh`）：建 `v02-hub` 与 `v02-m1`（另建过 `v02-m2`，见上）。hub 的 apiserver 证书加了网关替身的名字与地址，供 L4 对照组用。
2. **网关替身**（`02-gw-certs.sh`、`03-gw.sh`、`gw/*.tmpl`）：nginx 有四种形态。前两种是首轮做的，后两种是复核意见 r02-01 之后补做的（步骤 14）。
   - **L7**（首轮判定第 1、2 点所用）：在 443 上用网关替身自己的 CA 终结 TLS，按路径反向代理：gRPC 路径 `/io.cloudevents.v1.CloudEventService/` 转给 hub 上 OCM 的 gRPC 服务，其余转给 hub kube-apiserver。请求客户端证书只为记录（`ssl_verify_client optional_no_ca`，写进访问日志），不转交身份。
   - **L4**（对照组）：443 上不终结 TLS，按 SNI 四层转发：`v02-grpc` 到 gRPC 服务，其余到 kube-apiserver。这一形态只能通过“网络”一项，不能用来判定第 1 点，用它看 OCM 在“一个端口、但 TLS 直通”时能否工作，以及成员持有的凭据由谁接受。
   - **L7 + 转交**（`l7fp`，`gw/nginx-l7fp.conf.tmpl`）：同样终结 TLS，但网关替身按 hub kube CA 校验客户端证书，再用 hub 的 front-proxy 客户端证书（kubeadm 生成的 `front-proxy-client`）连 hub kube-apiserver，把证书的 CN 与两个 O 放进 `X-Remote-User`、`X-Remote-Group`。这是 kube-apiserver 原生的 requestheader 认证，hub 用 kind 默认的 `--requestheader-*` 参数，没有改动。引导令牌照常经 `Authorization` 头交给 hub 认证。
   - **L7 + 网关认证**（`l7gw`，同一模板）：在 `l7fp` 之上再做两处，使成员不持有任何 hub kube-apiserver 直接接受的凭据。一是 hub kube-controller-manager 的 `kubernetes.io/kube-apiserver-client` 签发者改用另一个 CA，hub kube-apiserver 的 `--client-ca-file` 里没有它（`17-hub-signer.sh`）；网关替身按这个 CA 校验证书。二是成员拿到的引导令牌由网关替身自己发，hub 不认；网关替身认出它后以 OCM 引导身份（`system:serviceaccount:open-cluster-management:agent-registration-bootstrap`）转交。`Authorization` 头一律不转发。
3. **网络探测**（`04-probe-network.sh`）：从成员集群节点逐个探测 hub 一侧的地址与端口。
4. **OCM hub**（`05-ocm-hub.sh`）：`clusteradm init --registration-drivers csr,grpc --grpc-server v02-grpc`，另建一个 NodePort 供网关替身转发到 gRPC 服务。
5. **四种组合的注册**（`06-join.sh`、`09-unjoin.sh`）：成员集群的 hub 地址一律写网关替身的成员侧地址，依次做 csr 驱动 + L7、gRPC 驱动 + L7、csr 驱动 + L4、gRPC 驱动 + L4；另做 gRPC 驱动 + L4 + Singleton 模式。每次由管理员 `clusteradm accept`。
6. **addon 与平台自有 CRD**（`addon/`、`07-addon-build.sh`、`10-addon-run.sh`）：用 addon-framework v1.4.0 写了一个 hub 侧 addon 管理器，注册两个 addon：
   - `v02-agent`：不向 hub 注册凭据，装一个平台自有 CRD `TenantContent`（组 `spike.v02.local`）与 agent 替身，健康经成员集群里的 Lease 由 klusterlet 回报；
   - `v02-agent-reg`：另声明 KubeClient 注册，agent 拿到 hub kubeconfig，每 10 秒在 hub 的集群命名空间里写一个心跳 ConfigMap。
   再经 ManifestWork 下发一个 `TenantContent` 实例，用 JSONPaths 状态反馈规则读回 agent 写的 `status.phase` 与 `status.observedDigest`。
7. **凭据核对**（`08-creds.sh`）：从成员集群取出 OCM 存放的每一份 hub 凭据，在服务器上绕过网关替身直连 hub kube-apiserver 发 SelfSubjectReview，看是否被直接接受；同时记下签发者与有效期。
8. **占用**（`11-footprint.sh`、`12-load-baseline.sh`、`tools/gen-baseline.py`）：空载与 §10.1 基准规模（约 2 万个对象）下，成员集群一侧 OCM 组件的镜像与容器工作集（kubelet summary API 的 `workingSetBytes`）。
9. **第 6 点的四个用例**（`13-isolation.sh`）：A 为 `v02-m1`（用它实际持有的证书与引导令牌）；B 为 `v02-m2`，照 klusterlet 的做法用引导令牌提交 ManagedCluster 与 CSR，再由管理员 `clusteradm accept`，得到 B 的真实证书。
10. **第 4 点**（`14-restore.sh`）：hub etcd 存快照 S，之后建 ManifestWork X（一个命名空间加一个 ConfigMap）并等它应用到成员集群，再把 hub etcd 恢复到 S（`etcdutl snapshot restore --bump-revision --mark-compacted`）。对成员集群来说，X 在 hub 上凭空消失，agent 从没看到删除时间戳。做了两轮：宽限期 5 分钟（观察 15 分钟）与宽限期 876000 小时（关掉驱逐，观察 10 分钟）。
11. **第 7 点**（`15-tenant-scale.sh`、`tools/gen-tenant-mw.py`）：按 §6.4 的形状生成 2,000 个环境命名空间的租户内容，装箱成 ManifestWork 下发，记体积与延迟，并算出同样内容按 §6.4 自研做法（规范化 JSON 加 gzip）的体积。
12. **第 5 点**（`16-self-manage.sh`）：把 hub 自己注册为一个 ManagedCluster，列出多出的进程。
13. **service-proxy**：读 cluster-proxy v0.13.0 的 `pkg/serviceproxy/` 源码与说明，没有部署。
14. **复核之后的补做**（`30-review-round.sh`、`17-hub-signer.sh`、`18-gw-header-probe.sh`）。复核者用一个 front-proxy 转交的网关替身，让 csr 驱动经终结 TLS 的 443 完成了注册与 ManifestWork 下发（复核意见 r02-01）。本轮：
   - 18:43–19:24 另建一套 `v02-hub` 与 `v02-m1`，版本同上。
   - 按复核者的做法写 `l7fp`，从头加入，另测了复核没有测的两个 addon；再做 `l7gw`，看凭据一项能否也补上。只测 csr 驱动。
   - 每种形态都测注册、ManifestWork（含平台 CRD 的状态反馈）、两个 addon、凭据核对（`08-creds.sh`），以及成员自己伪造 `X-Remote-*` 请求头时 hub 认出的身份。
   - 脚本中途因自身的错误停过四次：`grep` 没有匹配行时在 `pipefail` 下返回 1；`docker cp` 写不进 kind 节点的 tmpfs；nginx 的 `map_hash_bucket_size` 先是太小、后是位置不对。每次修好后用 `FROM=C` 或 `FROM=D` 接着跑，没有重建集群（`logs/30-run-*.out`）。
   - `09-unjoin.sh` 撤下后，成员上的 Klusterlet 对象还在，agent 命名空间被 operator 重新建出；`l7gw` 一轮加入前先把它们删掉。

## 5. 结果

### 网络探测

L7 与 L4 两种形态的结果相同（`logs/04-probe-l7.log`、`04-probe-l4.log`）：从成员集群节点只有网关替身的 443 可达。补做一轮没有重跑探测；它用同一组脚本建出同样的网络、地址与网关替身容器，`l7fp`、`l7gw` 也只监听容器内的 443。

| 目标 | 结果 |
|---|---|
| 网关替身成员侧地址 :443 | 可达 |
| 网关替身成员侧地址 :6443、:80、:8090、:8091、:30290 | 不可达 |
| 网关替身 hub 侧地址 :443 | 不可达 |
| hub 节点 :6443（kube-apiserver）、:30290（gRPC 的 NodePort）、:10250 | 不可达 |
| 成员网络的网关（宿主机）:20201（hub apiserver 映射端口，只绑在宿主机回环）、:6443 | 不可达 |

### 第 1 点：成员集群是否必须直连 hub 的 kube-apiserver —— 默认配置下不满足；csr 驱动在 `l7gw` 配置下满足

**网络一项**：首轮的 L7 替身只终结 TLS、不转交身份，两种驱动都注册不上。复核之后补做的 L7 + 转交（`l7fp`）下，csr 驱动能注册；gRPC 驱动的失败不受这一改动影响（见下）。

| 驱动 | 引导阶段（经 L7） | 换成正式凭据之后（经 L7） | ManagedCluster 条件 |
|---|---|---|---|
| csr | 通过。引导令牌经 `Authorization` 头被转发，CSR 与 ManagedCluster 创建成功 | 失败。正式凭据是客户端证书，终结 TLS 后到不了 hub，hub 把请求当成 `system:anonymous`：registration agent 列 ManagedCluster、CSR、ManagedClusterAddOn，work agent 列 ManifestWork，全部 403。网关替身的访问日志里记下了 agent 出示的证书主体 `CN=system:open-cluster-management:v02-m1:…`，58 次 403 | 只有 `HubAcceptedManagedCluster=True`；没有 `ManagedClusterJoined`、`Available` |
| gRPC | 通过。gRPC 服务以 TokenReview 认证引导令牌；CSR 由 gRPC 服务的 ServiceAccount 代为创建，签发者 `open-cluster-management.io/grpc` | 失败。正式凭据换成 mTLS 客户端证书，registration agent 每次订阅都收到 `rpc error: code = Unauthenticated desc = could not verify peer certificate`（gRPC 服务的 mTLS 认证只认 TLS 连接上的对端证书） | `ManagedClusterConditionAvailable=Unknown`（`ManagedClusterLeaseUpdateStopped`） |

日志：`logs/10-csr-l7-result.log`、`11-grpc-l7-result.log`。

csr 驱动在 L7 下的失败是网关替身的配置造成的，不是协议使然（复核意见 r02-01）。网关替身校验客户端证书，再以 front-proxy 身份转交（`l7fp`），csr 驱动就能经终结 TLS 的 443 工作。本轮从头加入（`logs/31-csr-l7fp-result.log`、`32-addon-csr-l7fp.log`）：

| 项 | csr 驱动 + L7 + 转交 |
|---|---|
| 注册 | 18:49:23 开始加入，`clusteradm accept` 后约 10 秒 `ManagedClusterJoined=True`、`Available=True` |
| 网关替身访问日志 | 不带证书的请求（引导阶段与 `clusteradm join` 本身，`verify=NONE`）32 次 201、4 次 200；集群证书请求（`verify=SUCCESS`，转交为 `system:open-cluster-management:v02-m1:<随机>`）102 次 201、23 次 200；另有 6 次 403，都在证书刚签出的同一秒（18:50:23），是 hub 为该集群建好 RBAC 之前的列表请求，之后不再出现 |
| ManifestWork 与平台 CRD | `Applied=True`、`Available=True`；状态反馈读回 `phase=Applied` 与下发的摘要；成员上建出两个命名空间 |
| 两个 addon | `v02-agent` 与 `v02-agent-reg` 都 `Available=True`；`v02-agent-reg` 的 addon 证书签到 2027-11-15，经网关替身写 hub 心跳 8 次成功（转交为 addon 身份，14 次 200） |

hub kube-apiserver 用的是 kind 默认的 requestheader 参数，没有改动。复核者在另一套集群上得到同样的结果（只测了注册与 ManifestWork）。

转交时 hub 认出的身份（`logs/34-gw-header-probe-l7fp.log`，经网关替身发 SelfSubjectReview）：

| 请求 | 结果 |
|---|---|
| 集群证书 | 201，集群身份与它的两个组 |
| 集群证书，另带伪造的 `X-Remote-User: system:admin`、`X-Remote-Group: system:masters` | 201，仍是集群身份（网关替身的 `proxy_set_header` 覆盖了同名头） |
| 集群证书，另带伪造的 `X-Remote-Extra-V02-Probe` | 201，集群身份，**附加信息里多了 `v02-probe`**：nginx 不能按前缀删头，成员自带的附加信息头被转给了 hub |
| 不带证书，只带伪造的 `X-Remote-User`、`X-Remote-Group` | 401 |

所以 front-proxy 转交能用，前提是网关从空白构造出站请求头（RFC 0001 §5.1 第 3 点已有这条要求）；现成反向代理按名字覆盖做不到这一点。

gRPC 驱动不同：OCM 的 gRPC 服务只有两种认证方式，TokenReview 认证令牌、或取 TLS 连接上已校验的对端证书（`sdk-go` v1.4.0 `pkg/server/grpc/authn/` 只有 `token.go` 与 `mtls.go`），没有信任前置网关请求头的方式。终结 TLS 的网关转交不了 mTLS 身份；改成网关认证证书后换一枚 hub 令牌再转给 gRPC 服务，属于“网关改写 OCM 协议”，本验证没有做（§8）。gRPC 驱动 + `l7fp` 没有测。

对照组（L4，TLS 直通）：csr 驱动与 gRPC 驱动下，注册、ManifestWork、两个 addon 都全部可用（见第 2 点）。按 RFC 0002 §9.4 (b2) 的口径（入口按 SNI 分流给自己终结 mTLS 的后端），gRPC 驱动能通过网络一项（§2 两份文档的关系）。

**凭据一项**：hub 与 OCM 按默认配置时，两种驱动下成员都持有 hub kube-apiserver 直接接受的凭据（`logs/08-creds-m1-csr-l7.log`、`11-grpc-l7-result.log`、`14-creds-csr-l4.log`、`21-creds-grpc-l4.log`）。

| 驱动 | 成员集群里的 Secret | 凭据 | 签发者与有效期 | 直连 hub kube-apiserver |
|---|---|---|---|---|
| 两种 | `open-cluster-management-agent/bootstrap-hub-kubeconfig` | 引导令牌：hub 上 ServiceAccount `open-cluster-management/agent-registration-bootstrap` 的 TokenRequest 令牌（gRPC 驱动下同一个令牌同时写在 kubeconfig 与 gRPC 配置里） | hub kube-apiserver；`clusteradm get token` 取出的令牌有效期 1 小时。Secret 在注册完成后仍留在成员集群 | 接受（SelfSubjectReview 201，用户即该 ServiceAccount） |
| csr | `open-cluster-management-agent/hub-kubeconfig-secret` | 集群的客户端证书，`CN=system:open-cluster-management:v02-m1:<随机>`，`O=system:open-cluster-management:v02-m1`、`O=…:managed-clusters` | hub kube-apiserver 的 CA（`CN=kubernetes`，签发者 `kubernetes.io/kube-apiserver-client`）；有效期 1 年（clusteradm 默认 `--client-cert-expiration-seconds=31536000`） | 接受（201） |
| gRPC | 同上 | 集群的客户端证书，主体同上 | OCM 自己的 CA（`CN=cluster-manager-webhook@…`，签发者 `open-cluster-management.io/grpc`）；有效期 30 天 | **不接受**（401） |
| csr | `open-cluster-management-agent-addon/v02-agent-reg-hub-kubeconfig` | addon 的客户端证书，`CN=system:open-cluster-management:cluster:v02-m1:addon:v02-agent-reg:agent:v02` | hub kube-apiserver 的 CA；有效期 1 年 | 接受（201） |
| gRPC | 同上 | addon 的客户端证书，主体同上。CSR 经 gRPC 服务提交（申请者是 gRPC 服务的 ServiceAccount），kubeconfig 指向 hub kube-apiserver | 仍是 hub kube-apiserver 的 CA（签发者 `kubernetes.io/kube-apiserver-client`）；有效期 1 年 | 接受（201） |

csr 驱动 + `l7fp` 下结果相同（`logs/33-creds-csr-l7fp.log`）：引导令牌、集群证书（`CN=kubernetes` 签发，到期 2027-11-15）、addon 证书直连 hub kube-apiserver 都是 201。转交只改变成员经哪条路到 hub，不改变成员持有什么。

引导令牌在 hub 上的权限（ClusterRole `open-cluster-management:bootstrap`，`logs/26-rbac-facts.log`）：ConfigMap get；CSR create、get、list、watch；ManagedCluster get、create、list、watch（集群级）；ManagedClusterSet 的 join。

**补做：凭据一项也能补上（`l7gw`）**。csr 驱动的凭据之所以被 hub kube-apiserver 直接接受，是因为它们由 `kubernetes.io/kube-apiserver-client` 签发者签出，而 kubeadm 让这个签发者用的就是 hub kube-apiserver 信任的 CA。本轮把这个签发者换成另一个 CA，再让网关替身自己发引导令牌，从头加入一次（`logs/35-hub-signer.log`、`36-csr-l7gw-result.log`、`37-addon-csr-l7gw.log`、`38-creds-csr-l7gw.log`、`39-gw-header-probe-l7gw.log`）：

| 项 | 结果 |
|---|---|
| hub 签发者的改动 | kube-controller-manager 去掉 `--cluster-signing-{cert,key}-file`，四个签发者逐一指定，只有 `kube-apiserver-client` 换成另配的 CA。自检：以该签发者签出的测试证书由 `CN=v02-apiclient-ca` 签发，直连 hub kube-apiserver 得到 401 |
| 注册 | 19:21:39 开始加入，约 10 秒 `ManagedClusterJoined=True`、`Available=True`。CSR 的申请者是 OCM 的引导身份（由网关替身转交），签发者 `kubernetes.io/kube-apiserver-client` |
| 网关替身访问日志 | 引导请求（转交为引导身份）21 次 201、4 次 200；集群证书请求（按另配的 CA 校验通过）102 次 201、18 次 200；addon 证书请求 16 次 200；另有 1 次 404、1 次 409（更新冲突），没有 403。2 次 401 是下面探测里故意发的 |
| ManifestWork 与平台 CRD | `Applied=True`、`Available=True`；状态反馈读回本次下发的新摘要（两个命名空间是上一轮建的，还在） |
| 两个 addon | 都 `Available=True`；`v02-agent-reg` 经网关替身写 hub 心跳 8 次成功 |

成员持有的凭据（`logs/38-creds-csr-l7gw.log`，绕过网关替身直连 hub kube-apiserver）：

| 凭据 | 签发者 | 直连 hub kube-apiserver |
|---|---|---|
| `bootstrap-hub-kubeconfig` 里的引导令牌 | 网关替身自己发的随机串，hub 不认识 | 401 |
| 集群证书 | `CN=v02-apiclient-ca`；到期 2026-12-15，被另配 CA 自身的 30 天有效期截短（申请的是 365 天） | 401 |
| `v02-agent-reg` 的 addon 证书 | 同上 | 401 |

经网关替身的探测（`logs/39-gw-header-probe-l7gw.log`）：伪造的 `X-Remote-User`、`X-Remote-Group` 被覆盖，伪造的 `X-Remote-Extra-*` 仍被转给 hub（同 `l7fp`）；网关替身发的引导令牌被转交为 OCM 引导身份；hub 上真正的 ServiceAccount 引导令牌经网关替身得到 401，因为网关替身不转发 `Authorization` 头。

即：网络与凭据两项都满足，没有改 OCM 的代码或配置项。代价有四：

- 改的是 hub Kubernetes 控制面的参数。只有平台自己引导 hub（kubeadm）时做得到；用户用 Helm 把内核装在已有集群上时（总体设计 3.2 交付形态）做不到。改动对整个 hub 生效：此后 hub 上任何人经 `kubernetes.io/kube-apiserver-client` 签出的证书，hub kube-apiserver 都不认（推断，没有逐一核对 hub 上还有谁用这个签发者）。
- 网关持有 front-proxy 客户端证书，能向 hub kube-apiserver 断言任意用户与组（含 `system:masters`），hub 不对断言本身做授权。本轮用的是 kubeadm 现成的 `front-proxy-client`，它同时是 hub 聚合层访问扩展 apiserver 的凭据；平台若这样做，要另签一张并加进 `--requestheader-allowed-names`，又是一处控制面改动。
- 网关要从空白构造出站请求头，否则成员能塞进附加信息（上面的探测）。
- 网关要懂 OCM 的身份：把自己的引导令牌换成 OCM 的引导身份。本轮用 nginx 的一张静态映射表代替，所有集群共用一枚令牌，不是 RFC 0002 §4.2 的每集群一次性 join token。

判定：

| 驱动与配置 | 网络 | 凭据 | 第 1 点 |
|---|---|---|---|
| csr，hub 与 OCM 按默认配置（网关 L7 或 `l7fp`） | L7 不通过；`l7fp` 通过 | 不通过：集群证书、addon 证书（hub kube CA，1 年）与引导令牌都被直接接受 | **不满足** |
| csr，`l7gw`（hub 签发者改用另一个 CA，网关认证并转交） | 通过 | 通过：三份凭据直连都是 401 | **满足**，有上面四项代价；只适用于平台自己引导的 hub |
| gRPC，hub 与 OCM 按默认配置 | 不通过：gRPC 服务只认令牌或 TLS 连接上的对端证书，终结 TLS 后 mTLS 认证失败；按 RFC 0002 §9.4 (b2) 的 SNI 分流口径则通过 | 不通过，但范围小：集群证书由 OCM 的 CA 签发，直连 401；被直接接受的只有引导令牌（`clusteradm get token` 签出后 1 小时内有效，Secret 留在成员上）与声明了 KubeClient 的 addon 的凭据；不声明 KubeClient 的 addon（如 `v02-agent`）不持有 hub 凭据 | **不满足** |

gRPC 驱动的集群证书本身不被接受，是 OCM v1.4.0 向前走的一步。gRPC 驱动 + `l7gw` 没有测：网络一项的问题在 gRPC 服务的认证方式，与 hub 的签发者无关。

### 第 2 点：addon 能否只经网关的一个 HTTPS 端口下发 —— 默认配置下不满足；csr 驱动在 `l7gw` 配置下满足

首轮在 L7 替身下（OCM 默认配置）：

| 项 | csr 驱动 + L7 | gRPC 驱动 + L7 |
|---|---|---|
| 注册 | 失败（见上） | 失败（见上） |
| ManifestWork 下发与状态回报 | 失败：work agent 列 ManifestWork 403 | 失败：`v02-tenant-content` 没有任何状态，成员集群上没有出现它的资源 |
| addon 安装与状态回报 | 未到这一步（注册未完成） | 失败：两个 ManagedClusterAddOn 停在 `Progressing=False WaitingForManifestApplied`，`Available=Unknown ManagedClusterLeaseUpdateStopped` |

日志：`logs/10-csr-l7-result.log`、`12-addon-grpc-l7.log`。

复核之后补做的两种形态（csr 驱动，§5 第 1 点）：

| 项 | csr 驱动 + `l7fp` | csr 驱动 + `l7gw` |
|---|---|---|
| 注册 | 可用 | 可用 |
| ManifestWork 下发与状态回报（平台 CRD 实例） | 可用，状态反馈读回下发的摘要 | 可用，同左 |
| addon 安装与状态回报 | 两个都 `Available=True`；`v02-agent-reg` 经网关写 hub 心跳 8 次成功 | 同左 |
| 是否满足第 1 点的凭据条件 | 否：成员持有的三份凭据直连都是 201 | 是：三份凭据直连都是 401 |

日志：`logs/32-addon-csr-l7fp.log`、`37-addon-csr-l7gw.log`。

对照组（csr 驱动 + L4，`logs/13-addon-csr-l4.log`）——这是首轮里 OCM 能工作的形态，也是“做什么”第一条的结果（`l7fp`、`l7gw` 下的结果见上表）：

| 项 | 结果 |
|---|---|
| ManagedCluster | `Available=True`、`Joined=True` |
| `v02-agent`（不连 hub） | `ManifestApplied=True`，`Available=True ManagedClusterAddOnLeaseUpdated` |
| `v02-agent-reg`（连 hub） | 同上，另有 `ClusterCertificateRotated=True`（addon 证书签到 2027-11-15）；agent 写 hub 心跳 3 次成功 |
| ManifestWork 承载平台自有 CRD 的实例 | `Applied=True`、`Available=True`；状态反馈读回 `phase=Applied`、`observedDigest` 与下发的摘要一致；agent 替身按 `TenantContent` 建出了两个命名空间 |

承载平台自有 CRD 时另外遇到三件事：

- work agent（`klusterlet-work-sa`）默认只绑内置 `admin` 角色和它自己的几类权限，应用平台自有 CRD 的实例与 ResourceQuota 都被拒（403）。要给它一个带 `open-cluster-management.io/aggregate-to-work: "true"` 标签的 ClusterRole（原型里随 addon 下发；ResourceQuota 一条在第 7 点里补上）。
- work agent 的 ClusterRole（`logs/26-rbac-facts.log`）含 `clusterroles`、`roles` 的 `escalate` 与 `bind`，`serviceaccounts` 的 `impersonate`，CRD 的增删，webhook 配置的创建与更新。它在成员集群里等同集群管理员，与 RFC 0002 §7.1 按用途拆身份的做法不同；OCM 的收窄手段是 ManifestWork 的 executor（以指定 ServiceAccount 的身份应用），本验证没有试。
- addon-framework 的模板目录按路径前缀收集文件：`manifests/v02-agent` 会把 `manifests/v02-agent-reg` 下的文件也收进来，第一次运行时 `v02-agent` 渲染出了另一个 addon 的 Deployment。改成互不为前缀的目录名后正常。

gRPC 驱动 + L4（`logs/20-addon-grpc-l4.log`、`21-creds-grpc-l4.log`）：同样全部可用。注册与 ManifestWork 走 OCM 的 gRPC 服务；`v02-agent-reg` 的 CSR 也经 gRPC 服务提交，但签出的是 hub kube-apiserver 的客户端证书，它的 kubeconfig 指向 hub kube-apiserver，心跳（8 次成功）走的是 kube-apiserver：这段时间网关替身的 L4 日志里，已结束的连接都经默认路由到了 6443。所以在 v1.4.0 里，addon 的凭据申请可以走 gRPC，addon 自己访问 hub 仍要直连 kube-apiserver；不访问 hub 的 addon（`v02-agent`）不受影响。

按源码另记两件事（都没有实测）：

- 声明 KubeClient 注册的 addon，凭据有两种驱动可选，由 Klusterlet 的 `spec.registrationConfiguration.addOnKubeClientRegistrationDriver.authType` 指定（`csr` 或 `token`，`api` v1.4.0 `operator/v1/types_klusterlet.go`）。本验证用的是默认的 `csr`，签出 hub kube CA 的证书。`token` 驱动签出 hub ServiceAccount 的令牌，`TokenConfig.ExpirationSeconds` 不设时与 hub kube-controller-manager 签发证书的期限相同（通常 1 年）；gRPC 模式下经 gRPC 服务的 TokenRequest 申请（`ocm` v1.4.0 `pkg/registration/register/grpc/spoke_driver.go`、`pkg/server/services/tokenrequest`）。它生成的 kubeconfig 只换认证方式，地址沿用 hub kubeconfig 的模板（`pkg/registration/register/token/token.go`），即仍指向 hub kube-apiserver。ServiceAccount 令牌由 hub kube-apiserver 认证，所以两种驱动签出的凭据都被它直接接受（推断）。
- gRPC 模式下，成员侧仍有组件拿集群证书访问 hub kube-apiserver 的地址：klusterlet operator 的 SSAR 控制器（`pkg/operator/operators/klusterlet/controllers/ssarcontroller/klusterlet_ssar_controller.go`）用 `hub-kubeconfig-secret` 向其中的 kube-apiserver 地址发 SelfSubjectAccessReview，结果只写进 Klusterlet 的 `HubConnectionDegraded` 条件。复核者经 L7 替身记到 6 次带集群证书的这类请求，都是 403。gRPC 驱动 + L4 下注册与下发照常可用（`logs/20`），所以它不在注册与下发的路径上；`HubConnectionDegraded` 的取值本验证没有核对。复核意见把这个调用归在 registration agent 的 `pkg/registration/spoke/bootstrapkubeconfigs.go`；按源码，那里用的是引导 kubeconfig（令牌），并且只在 `MultipleHubs` 特性开启时调用。

判定：

- OCM 默认配置下**不满足**：第 1 点的凭据条件不成立（两种驱动都持有 hub kube-apiserver 直接接受的凭据），网络条件下 gRPC 驱动连注册都不通。
- csr 驱动 + `l7gw` 下**满足**：在第 1 点的网络与凭据条件都成立时，注册、ManifestWork 下发与状态回报、两个 addon 的安装与状态回报全部可用。代价与适用范围同第 1 点。
- 首轮写的“只有四层直通才全部可用”不成立（复核意见 r02-01），已删去。

### 第 3 点：agent 体积与离线镜像数量 —— 不满足（OCM 不占优）

OCM 默认配置下前两点不满足，不比第 3 点；但 csr 驱动 + `l7gw` 下前两点满足，按总体设计的规则要比第 3 点，所以这一点在复核之后参与判定。占用与网关形态无关（推断：网关形态只改变成员到 hub 的路径，成员侧进程与镜像相同），沿用首轮的实测值（`logs/15-footprint-csr-idle.log`、`15-footprint-csr-baseline.log`、`22-footprint-grpc.log`、`24-footprint-singleton.log`）。

| 形态 | 成员集群一侧 OCM 的进程 | OCM 镜像 | 工作集（空载） | 工作集（基准规模） |
|---|---|---|---|---|
| csr 驱动，默认模式 | klusterlet operator、registration agent、work agent，各 1 个 Pod | 3 个：registration-operator 89.6 MiB、registration 139.5 MiB、work 88.8 MiB | 30.6 + 26.5 + 28.0 = 85.1 MiB | 34.5 + 28.3 + 26.3 = 89.1 MiB |
| gRPC 驱动，默认模式 | 同上 3 个 | 同上 3 个 | — | 51.1 + 30.4 + 48.1 = 129.6 MiB（*） |
| gRPC 驱动，Singleton 模式（`--singleton`） | klusterlet operator、klusterlet-agent（注册与 work 合在一个进程），各 1 个 Pod | 1 个：两个进程都用 registration-operator 镜像，89.6 MiB | — | 49.4 + 51.1 = 100.5 MiB（*） |

（*）这两行测于第 7 点之后，集群上另有约 2 万个租户对象（含 2,000 个命名空间），klusterlet operator 也已运行约 2 小时；与前两列不是同一条件。Singleton 模式下注册、ManifestWork 与两个 addon 同样全部可用（`logs/23-addon-grpc-singleton-l4.log`）。

- 基准规模：101 个节点、5,014 个 Pod、合计 19,911 个对象（`logs/16-load-baseline.log`，灌入用时 704 秒）。灌入前后，csr 驱动三个进程的合计从 85.1 MiB 变为 89.1 MiB：OCM 的成员侧组件不缓存 Pod 等工作负载对象。gRPC 两种模式下 klusterlet operator 读数为 49–51 MiB，增长来自对象增多还是运行时长，没有分开测。
- agent 替身（`spike.local/v02-agent:dev`）镜像 12.0 MiB，工作集 7–9 MiB；它只代表 matr-agent 作为 addon 的位置，不代表 matr-agent 的占用。
- 与初值对照（推断）：自研估算是成员集群 1 个镜像（`matr-agent`）。采用 OCM 时 matr-agent 仍作为 addon 存在，镜像数为 1 加 OCM 的镜像数：默认模式 4 个，超过“自研估算加 2”；Singleton 模式 2 个，不超过。单个 OCM 进程的工作集都在 52 MiB 以内，低于 200 MiB；但它们的合计 85–130 MiB 是在 matr-agent 之外另加的。
- hub 一侧（1 个成员时，`logs/15-footprint-csr-idle.log`）：cluster-manager operator 3 个副本加 7 个 Deployment（registration controller、registration webhook、work webhook、placement、addon manager、addon webhook、gRPC 服务），10 个 Pod、11 个容器，工作集合计 264.4 MiB，5 个镜像。这些都在总体设计 3.2 的“内核 2 个 Deployment”之外。

判定：**不满足**，OCM 在这一点上不占优。依据按 RFC 0002 §3.1 的规则：

- 默认模式成员侧镜像 4 个，超过初值 3 个（超出任一项即不占优）。
- 第 7 点的体积差距超过自研估算的 2 倍（约 30 倍），按规则并入本点，按“不占优”处理。
- 第 4、6 点的差距与第 5 点的两套代码路径按规则计入本点的比较（§5 第 4–6 点）。

Singleton 模式只有 2 个镜像，不超过初值；单个进程的工作集都低于 200 MiB。所以若只看镜像数与内存，选 Singleton 模式就过线，“不占优”靠的是第 7 点并入。Singleton 模式只在 gRPC 驱动下测过；csr 驱动 + `l7gw` + Singleton 没有测（推断：镜像同为 registration-operator，数量相同）。hub 一侧另有 10 个 Pod、264 MiB，在 3.2“内核 2 个 Deployment、空载 ≤ 1 GiB”之外，RFC 0002 §3.1 的测法只看成员侧，这里只记录。

### 第 4 点：hub 恢复旧快照后的销毁性差异 —— 不满足（只记录）

| 轮次 | work agent 宽限期 | 观察 | 成员集群上 X 的资源 |
|---|---|---|---|
| 1 | 5 分钟（默认 60 分钟） | 15 分钟，每分钟一次 | hub 恢复于 16:10:41；agent 于 16:10:49 在 AppliedManifestWork 上记下驱逐开始时间；T+5 分钟命名空间进入 Terminating、ConfigMap 消失，T+6 分钟起全部不存在。work agent 日志：`AppliedManifestWork evicted after eviction grace period` |
| 2 | 876000 小时（等于源码里的上界 `EvictionGracePeriodBound`，即关掉驱逐） | 10 分钟，每分钟一次 | 一直存在；AppliedManifestWork 上没有记驱逐开始时间 |

日志：`logs/18-restore.log`、`18b-restore-no-evict.log`。

按源码（`pkg/work/spoke/controllers/finalizercontroller/unmanaged_appliedmanifestwork_controller.go`）：ManifestWork 在 hub 上不见了而 agent 没看到删除时间戳时，agent 记下驱逐开始时间，宽限期（默认 60 分钟，Klusterlet 的 `spec.workConfiguration.appliedManifestWorkEvictionGracePeriod`）到了就删除 AppliedManifestWork，连带删除它应用过的资源；宽限期不小于 100 年时不驱逐。

判定：**不满足**“不删、只报告”。默认配置下 60 分钟后删除；关掉驱逐可以做到“不删”（不需要 fork），但没有“报告”：成员集群上不留任何标记，hub 上也看不到；而且关掉之后，ManifestWork 真被删除、agent 又恰好错过删除时间戳的情况也不再清理（推断）。观察时长按约定缩短：第 1 轮是所设宽限期的 3 倍，第 2 轮 10 分钟；没有按默认 60 分钟做 2 倍观察。

第 2 轮与第 7 点在时间上重叠：hub 于 16:27:33 恢复，观察从 16:27:45 到约 16:37:45；第 7 点的 15 个 ManifestWork 从 16:28:02 开始创建，正落在这个窗口里，work agent 在这段时间里同时收到了第 7 点的内容。第 2 轮关掉了驱逐，资源留存与否不取决于 agent 的处理快慢，所以这一轮的结论不受影响（推断）；但这 10 分钟不是一段只有恢复事件的观察。

### 第 5 点：单集群模式是否多出组件 —— 不满足（只记录）

hub 只有自己一个集群时，OCM 的做法是把 hub 自己也注册为一个 ManagedCluster（自管理）。实测（`logs/25-self-manage.log`）：在 hub 上已有的 cluster-manager operator（3 个副本）与 7 个 hub 组件之外，又多出 klusterlet operator、registration agent、work agent 三个 Deployment。

| 项 | 数量 |
|---|---|
| hub 上 OCM 的 Deployment | 11 个（cluster-manager、klusterlet 两个 operator；registration controller、registration webhook、work webhook、placement、addon manager、addon webhook、gRPC 服务；registration agent、work agent） |
| Pod | 13 个（cluster-manager operator 3 个副本，其余各 1 个） |
| 镜像 | 5 个 |
| 工作集 | 337.2 MiB（读数时 work agent 尚未就绪，不含它） |

gRPC 服务是因为本验证启用了 gRPC 驱动，只用 csr 驱动时少 1 个。自研方案的单集群模式不多出进程：agent 的请求路径逻辑编入网关，应用器与租户同步器编入 `matr-controller-manager`（RFC 0002 §13.1）。

判定：**不满足**“不多出组件”。按 RFC 的现行规则只记录；若采用 OCM，单集群模式要另走 §13 的进程内方案，两套代码路径的维护成本计入第 3 点。

### 第 6 点：每集群隔离的四个用例 —— 第 4 个不满足（只记录）

csr 驱动，直连 hub kube-apiserver（与 L4 形态下成员的路径等价），`logs/17-isolation.log`：

| 用例 | 操作 | 结果 |
|---|---|---|
| 1. A 的凭据读写 B 的命名空间 | A 证书：列 B 命名空间的 ManifestWork；读 ManagedCluster B；在 B 命名空间建 ConfigMap；改 ManagedCluster B 的 status；列全部 ManagedCluster | 全部 403。对照：列自己命名空间的 ManifestWork 200 |
| 2. 改写 B 的 ManifestWork 状态 | A 证书：PATCH B 的 ManifestWork status；改 B 命名空间里的 Lease | 全部 403 |
| 3. 以 A 的身份冒充 B 注册 | A 证书提交一份 CN 为 B 的 CSR；A 持有的引导令牌（所有集群共用一个）提交一份 B 的 CSR；引导令牌列全部 ManagedCluster | 两份 CSR 都能创建（201），20 秒后都没有被自动批准；之后管理员照常执行 `clusteradm accept --clusters v02-m2`，没有批准任何一份（输出 `no csr is approved yet`；按 clusteradm 源码，同一集群名下出现不同的申请者时它跳过批准，要管理员用 `--requesters` 指明）。引导令牌能列出全部集群名（`v02-m1`、`v02-m2`） |
| 4. B 删除后同名重建，B 的旧证书 | 删除 ManagedCluster B，等命名空间删完；再以同名建 ManagedCluster 并接受 | 删除后旧证书 403；**同名重建后旧证书读 ManagedCluster B、列 B 命名空间的 ManifestWork（读到重建后新下发的 `b-work-new`）、改 B 的 status，全部 200** |

判定：用例 1、2 满足；用例 3 部分满足：没有自动批准，clusteradm 的批准流程能发现冲突，但引导凭据是所有集群共用的、能以任意集群名提交注册申请并列出全部集群名，而 RFC 0002 §4.2 的 join token 是每个集群一次性的；用例 4 不满足：OCM 的权限按集群名绑定，证书有效期 1 年且没有吊销，同名重建会把旧证书的权限还回去，与总体设计 4.4“同名重建不继承旧证书的权限”相反。默认的 1 年有效期可以在 join 时调短，但调短不能消除这个窗口（推断）。

### 第 7 点：租户内容的体积与下发延迟 —— 体积差距超过 2 倍（只记录，计入第 3 点）

内容：2,000 个环境命名空间，每个一个 Namespace（带归属与 Pod 安全标签）、6 个 RoleBinding（引用 6 个展平后的 ClusterRole）、1 个 ResourceQuota、2 条 NetworkPolicy，合计 20,006 个对象（`tools/gen-tenant-mw.py`）。按整个命名空间装箱，每个 ManifestWork 的清单不超过 480 KiB（OCM work webhook 的默认上限是 500 KiB），得到 15 个。成员集群上同时有第 3 点灌入的约 2 万个对象。日志：`logs/19-tenant-scale.log`。

体积：

| 承载方式 | 体积 |
|---|---|
| 自研（§6.4：规范化 JSON，gzip） | 未压缩 6.13 MiB，压缩后 112 KiB，1 片（上限 900 KiB），1 个不可变 ConfigMap |
| OCM：hub 上 15 个 ManifestWork 的 spec | 6.57 MiB |
| OCM：同上，应用完成后的 status | 13.66 MiB（每个清单项一条资源状态，约为 spec 的 2 倍） |
| OCM：hub 上合计 | 20.23 MiB；单个 ManifestWork 最大 1,477 KiB，接近 etcd 默认的单请求上限 1.5 MiB |
| OCM：成员集群上的 AppliedManifestWork | 3.42 MiB |

hub 上的体积是本次实测自研体积的约 180 倍（只算 spec 也有约 59 倍）。按 RFC 0002 §6.4 自己的估算（压缩后约 700 KiB）比，是约 30 倍（只算 spec 约 9.6 倍）。两种比法都超过“自研估算的 2 倍”。另一个发现：清单接近 500 KiB 上限的 ManifestWork，加上 status 后已接近 etcd 的单请求上限，上限本身留不出余量。

延迟（从创建第一个 ManifestWork 起算）：

| 时刻 | 事件 |
|---|---|
| T+20 秒 | 15 个 ManifestWork 在 hub 上创建完 |
| T+644 秒 | 发现 work agent 没有 ResourceQuota 的写权限（只绑了内置 `admin`），补一个带 `aggregate-to-work` 标签的 ClusterRole；之前 Namespace、RoleBinding、NetworkPolicy 照常应用 |
| T+1,134 秒 | 成员集群上 20,006 个对象全部建出（取各对象 `creationTimestamp` 的最大值） |
| T+2,197 秒 | hub 上 15 个 ManifestWork 全部 `Available`。最后约 18 分钟花在状态回报上，work agent 日志里反复出现回写 status 的冲突（`the object has been modified`） |

自研一侧没有可比的延迟估算（RFC 0002 §6.4 只给了体积估算），延迟一项无法判定。上表的延迟只作参考，原因有三：

- 缺权限耽误的约 11 分钟没有扣除，也没有在补权限后重跑。
- 本点开始于 hub 从快照恢复后约 30 秒（第 4 点第 2 轮，16:27:33 恢复），第 4 点第 2 轮的观察也还在进行。恢复用了 `--mark-compacted`，work agent 与 hub 控制器的 watch 此时要重新 list（推断）。
- 运行时服务器上另有多项验证，负载没有记录（§3）。

判定：体积差距超过 2 倍，按 RFC 0002 §3.1 并入第 3 点，判 OCM“不占优”；延迟无法判定。

这一差距取决于承载方式。本验证按 RFC 0002 §3.3 的写法，让 ManifestWork 直接承载租户对象（每个对象一个清单项，work agent 应用并逐项回报状态）。另一种做法没有测：ManifestWork 只承载一个装着压缩内容的 ConfigMap，由 matr-agent 解开并应用。那样 hub 上的体积应与自研接近（推断），差距可能不到 2 倍；但应用语义（不接管已有命名空间、只清理带归属标记的对象等）就全落在 matr-agent 里，OCM 只剩传输。

另记：§6.4 的容量估算（2,000 个环境命名空间压缩后约 700 KiB）比本次实测的 112 KiB 大约 6 倍，本次内容的形状是按 §6.4 生成的，不含真实租户的差异。

### “做什么”第二条：cluster-proxy 的 service-proxy —— 只对照其威胁模型，不直接复用

按 cluster-proxy v0.13.0 的源码与 `pkg/serviceproxy/readme.md`（没有部署）：

| RFC 0001、RFC 0002 的要求 | service-proxy 的做法 | 差距 |
|---|---|---|
| 断言受众绑定到本集群，各类凭据互不通用（总体设计第 9 节“安全”①） | 先在成员集群做 TokenReview，失败后在 hub 做 TokenReview（不带 audiences），再试外部 OIDC | 任何在 hub 上有效的令牌在所有成员集群都有效，没有受众绑定 |
| 主路径只持有 `impersonate:user-info` 与 `impersonate-on:user-info:<动词>`（验证 5） | 它的 ServiceAccount 持有 `users`、`groups` 的旧 `impersonate` 动词，不带 `resourceNames` | 可模拟任意用户与组 |
| 被模拟的用户名与组加平台前缀，拒绝 `system:` 前缀（总体设计 4.2） | hub 路径只给 ServiceAccount 用户名加 `cluster:hub:` 前缀，组原样透传（OIDC 路径才保留 `system:` 前缀） | hub 上 `system:masters` 组里的用户在成员集群也带着这个组 |
| 通道、客户端、工具标识经附加信息传递；请求 ID 经 `Audit-ID` 传递（验证 5） | 只设 `Impersonate-User` 与 `Impersonate-Group` | 没有附加信息，也不处理 `Audit-ID` |
| 客户端自带的 `Impersonate-*` 头一律丢弃（RFC 0001 §5.1） | 客户端带了 `Impersonate-*` 头时，跳过自己的认证，把原令牌与这些头原样转给成员集群 apiserver | 由成员集群 RBAC 兜底，与本平台“agent 只按断言模拟”的规则不同 |
| agent 只需访问网关的一个 HTTPS 端口（总体设计 4.4） | 认证 hub 令牌要一份 hub kubeconfig；隧道由 apiserver-network-proxy 承担，proxy-server 的 agent 端口默认 8091，入口类型为 LoadBalancerService、Hostname 或 PortForward | 端口与隧道的问题归验证 3；hub kubeconfig 的问题同第 1 点 |

结论：同构的只有“成员侧认证、用自身 ServiceAccount 模拟”这一骨架，RFC 0001 已经按这个骨架写。差距在上表六处，补齐要改它的认证与模拟逻辑，等于重写，所以不直接复用。

## 6. 结论

**维持自研薄 agent。** 实测过的每一种配置，按事先写定的规则都得出这个结论，只是经过的判定点不同：

| 配置 | 第 1、2 点 | 第 3 点 | 按总体设计的规则 |
|---|---|---|---|
| OCM 默认，csr 驱动 | 不满足：凭据一项。成员持有 hub kube CA 签发、默认 1 年的集群证书与 addon 证书，以及 hub ServiceAccount 的引导令牌，都被 hub kube-apiserver 直接接受。网络一项在网关校验证书、以 front-proxy 身份转交时能通过（`l7fp`） | 不比 | 维持自研 |
| OCM 默认，gRPC 驱动 | 不满足：网络一项。gRPC 服务只认 TokenReview 令牌或 TLS 连接上的对端证书，终结 TLS 的网关转交不了。凭据一项只剩引导令牌（1 小时内）与 KubeClient 类 addon 的凭据 | 不比 | 维持自研 |
| csr 驱动，`l7gw`（hub 的 kube-apiserver-client 签发者改用另一个 CA；网关认证全部机器凭据后以 front-proxy 身份转交） | 满足，不改 OCM；只适用于平台自己引导的 hub，网关要持有能断言任意身份的凭据 | 不满足：默认模式镜像数超出初值；第 7 点体积差距约 30 倍，并入本点 | 维持自研 |

- 与首轮相比，结论不变，理由变了。首轮写“失败的原因在协议层面，不是配置疏漏”，对 csr 驱动不成立（复核意见 r02-01），本轮补做又发现 csr 驱动的凭据一项也能靠配置补上。所以“OCM 不能只经网关的一个端口工作”这个说法不再成立；成立的是：OCM 默认配置下不能，要能就得改 hub 控制面的签发参数，并让网关持有 front-proxy 凭据；而即便这样，第 3 点 OCM 也不占优。
- 把握：高。依据是：三种配置都有直接的实测日志；`l7gw` 这条路上，第 3 点的“不占优”来自两处，镜像数超过初值，第 7 点的体积差距按 RFC 0002 自己的估算是约 30 倍，远超 2 倍。
- 没有实测、可能让判定变得不确定的组合：csr 驱动 + `l7gw` + Singleton 模式，租户内容只以一个压缩的 ConfigMap 经 ManifestWork 传输（§5 第 3、7 点）。那时镜像数（2 个）与内存都过线，第 7 点的体积差距也可能不到 2 倍（推断），判定就要靠第 4–6 点计入第 3 点的差距：恢复旧快照后过宽限期即删除或无报告，单集群模式多出 3 个进程，同名重建继承旧证书（与总体设计 4.4 的权限契约相反）。按这些差距仍应维持自研，但那是比较而不是数值判定，这一情形的把握为中。RFC 0002 §19 第 24 条（第 4、6 点升为否决条件）若经确认，这一情形也会直接判为自研。
- 受环境限制的部分：第 3 点的基准规模只是 API 对象；第 4 点的观察时长按约定缩短；第 6 点的集群 B 没有真实的 klusterlet；第 7 点的延迟只作参考（§5 第 7 点）；只测了 OCM v1.4.0，没有测更早的版本，也没有测 OCM 尚未发布的改动。
- 可能改变结论的条件（推断）：OCM 的 gRPC 服务若支持信任前置网关转交的身份，或 hub 改用不被 kube-apiserver 信任的签发者成为 OCM 支持的常规做法，第 1、2 点就不再需要改 hub 控制面；届时第 3 点与第 4–6 点成为全部判定依据，要按上一条重新比较。

## 7. 对设计的影响（建议，不改原文）

总体设计：

| 节 | 建议 |
|---|---|
| 4.4 开头“一个待验证的根本决策” | 改为“已验证（11.1 第 2 项，见 `docs/validations/02-ocm-vs-agent.md`）：自研薄 agent”。三条理由按实测改写：① OCM 默认的 csr 驱动下，成员持有 hub kube CA 签发、默认 1 年的集群与 addon 客户端证书，以及 hub ServiceAccount 的引导令牌，都被 hub kube-apiserver 直接接受；网关要终结 TLS，只能校验证书后以 front-proxy 身份代为断言。要让成员不再持有这类凭据，还得把 hub 的 `kube-apiserver-client` 签发者换成 hub kube-apiserver 不信任的 CA，只有平台自己引导 hub 时做得到，网关也因此持有能向 hub kube-apiserver 断言任意身份的凭据。② v1.4.0 的 gRPC 驱动把注册与 ManifestWork 移到 OCM 的 gRPC 服务，集群证书由 OCM 的 CA 签发、不被 hub kube-apiserver 接受；但 gRPC 服务只认 TokenReview 令牌或 TLS 连接上的对端证书，终结 TLS 的网关转交不了，只能在入口按 SNI 分流直通；引导仍用 hub ServiceAccount 令牌。addon 的 KubeClient 凭据可选 csr（hub kube CA 证书）或 token（hub ServiceAccount 令牌，默认约 1 年，gRPC 模式下经 gRPC 服务申请），两种都被 hub kube-apiserver 直接接受，kubeconfig 都指向 hub kube-apiserver；klusterlet operator 仍拿集群证书访问 hub kube-apiserver 的地址做权限自检。③ 不变。另加一条：④ 即使按 ① 改了配置、使第 1、2 点满足，体积与镜像数（第 3 点，含并入的租户内容体积）OCM 也不占优，恢复旧快照、单集群模式与同名重建三处也有差距。原来的“OCM 默认要求成员集群直连 hub 的 kube-apiserver”与“OCM 的 gRPC 模式下 add-on 仍不能走 gRPC”两句删去，由 ① ② 代替 |
| 4.4 service-proxy 一条 | “直接复用或对照威胁模型”改为“只对照威胁模型，不复用”，并列出本报告 §5 表中的六处差距 |
| 4.4“无论结论如何，注册的安全模型照搬 OCM” | 保留，补一句不照搬的三处：OCM 的权限按集群名绑定、同名重建会继承旧证书（本平台按不可变 ID 绑定，已在 4.4）；OCM 的引导凭据所有集群共用（本平台每集群一次性 join token，RFC 0002 §4.2）；OCM 在期望状态凭空消失后过宽限期即清理（本平台只认删除时间戳，RFC 0002 §6.9） |
| 第 6 节 `delivery.matrspace.com` 组的说明 | 去掉“按自研薄 agent 这一工作假设写”与“结论若是采用 OCM，本组在 RFC 里重写”两句 |
| 第 8 节决策表第 3 行 | 选择列改为“自研薄 agent”，状态改为“已定（11.1 第 2 项）” |
| 11.1 第 2 项 | 补结论与报告链接，写明 OCM 默认配置下前两点不满足；改 hub 签发者并由网关转交身份后前两点满足，结论经第三点得出。判定标准不改 |

RFC 0002：

| 节 | 建议 |
|---|---|
| §3 标题与 §3.1 | 标记从【待验证 2】改为【已验证 2：自研】；§3.1 表后补七点的实测结论（本报告 §5），写明第 1、2 点在 OCM 默认配置下不满足、在 `l7gw` 配置下 csr 驱动满足，结论经第 3 点得出。§3.3 的改写范围表不再适用，保留为记录或删去 |
| §3.1 第 1 点的测法 | 为今后重新评估 OCM 补三处口径，本次不改判定：（a）网关替身取“终结 TLS 的反向代理”，与 §5.2 的四层直通入口、§9.4 (b2) 的 SNI 分流不一致，要写明 SNI 分流给 OCM 自己的 gRPC 服务算不算通过网络一项；（b）改 hub Kubernetes 控制面参数（如签发者）换来的通过算不算，要写明；（c）要求在两种 hub 安装方式（平台引导、Helm 装在已有集群上）下都成立，还是只看其一 |
| §3.2 | 补“只对照、不复用”的 service-proxy 差距表（本报告 §5），并入 §9.5 或 §7.4 |
| §5.3 访问 hub apiserver 的专用身份 | M1、M2 之外补记一个不取的候选“front-proxy 转交”（kube-apiserver 的 requestheader 认证）：网关校验 agent 证书后，以 `X-Remote-User`、`X-Remote-Group` 断言 agent 身份。它不需要每身份的令牌，也不依赖受限 impersonation；但这份凭据能断言任意用户与组，hub 不对断言本身做授权，比 M2 用旧 `impersonate` 的情形更宽；实测还看到现成代理会把客户端自带的 `X-Remote-Extra-*` 转给 hub。不取 |
| §17 验证 2 | 工作假设“自研”改为结论；“结论为 OCM 时”一列删去；依赖它的 §4.2–§4.7、§5.3–§5.4、§5.7、§6、§12.1、§12.4–§12.5、§6.9、§12.2、§13、§7.1、§9.5 按现行文本定稿，不需要重写 |
| §19 第 24 条（第 4、6 点是否升为否决条件） | 本次两点都不满足，对本次结论没有影响。但第 1、2 点在 `l7gw` 配置下可以满足，今后重新评估 OCM 时，第 4、6 点怎样计入会直接左右结果（§6 没有实测的那个组合）；建议负责人在下次评估前确认这条 |
| §6.4 容量估算 | 按第 7 点的实测更新：按 §6.4 的形状生成的 2,000 个环境命名空间，规范化 JSON 6.13 MiB，gzip 后 112 KiB（原估 700 KiB）。真实租户内容的差异更大，压缩比会低一些（推断），定值仍以 §17 V-R5 为准 |
| 附录 A | 补本报告核对过的上游事实：OCM v1.4.0 两种驱动的签发者与默认有效期；gRPC 服务只有两种认证方式（TokenReview 与 TLS 对端证书），没有信任前置代理请求头的方式；addon 的 KubeClient 凭据可选 `csr` 或 `token` 驱动（Klusterlet 的 `addOnKubeClientRegistrationDriver.authType`），`token` 驱动签出 hub ServiceAccount 令牌、默认期限与 hub 证书签发期限相同，gRPC 模式下经 gRPC 服务的 TokenRequest 申请；gRPC 模式下 klusterlet operator 仍用集群证书向 hub kube-apiserver 的地址发 SelfSubjectAccessReview（只影响 `HubConnectionDegraded` 条件）；`clusteradm get token` 的令牌有效期 1 小时；csr 驱动的证书由 hub kube-controller-manager 的 `kube-apiserver-client` 签发者签出，换成另一个 CA 后 OCM 照常工作、签出的证书不再被 hub kube-apiserver 接受；work agent 的驱逐宽限期默认 60 分钟、上界 100 年；ManifestWork 清单的默认上限 500 KiB；work agent 的 ClusterRole 含 `escalate` 与 `bind`、平台 CRD 要经 `aggregate-to-work` 标签授权；service-proxy 的认证顺序与模拟方式 |

## 8. 局限与没有覆盖的部分

- 只测了 OCM v1.4.0 与 clusteradm 的默认安装方式。没有试 `--proxy-url`（HTTP CONNECT 代理对 TLS 是直通的，不终结 TLS，不改变第 1 点的结论，推断），没有试 AWS IRSA 驱动（与本平台场景无关）。
- 网关替身是 nginx，不是本平台的网关。首轮报告写的“终结 TLS 后客户端证书无法转交”对 csr 驱动不成立：kube-apiserver 原生的 requestheader 认证就是给前置代理转交身份用的。这条路是复核者先测出来的（复核意见 r02-01），本轮按同样的做法补测了 `l7fp` 与 `l7gw`（§4 步骤 14）。对 gRPC 驱动仍成立：gRPC 服务没有信任请求头的认证方式。
- 没有做“网关改写 OCM 协议”这类适配，例如网关认证 agent 证书后，换成每集群的 hub ServiceAccount 令牌再转给 gRPC 服务。那要为 OCM 的协议另写一层网关逻辑，超出“现成反向代理充当替身”的约定。gRPC 驱动 + `l7fp`、gRPC 驱动 + `l7gw` 也没有测。
- `l7fp`、`l7gw` 各只跑了一轮，只测了 csr 驱动的默认模式，没有测占用、第 4–7 点与 Singleton 模式。`l7gw` 的几处简化：front-proxy 用的是 kubeadm 现成的 `front-proxy-client` 证书；网关替身的引导令牌是一枚静态的、所有集群共用的令牌；另配的签发 CA 有效期 30 天，签出的证书被它截短；没有核对 hub 上是否还有别的组件依赖 `kube-apiserver-client` 签发者。`l7gw` 一轮的成员集群上留着上一轮建的两个命名空间，ManifestWork 的结果以状态反馈读回新摘要为准。
- 第 7 点只测了“ManifestWork 直接承载租户对象”一种承载方式；“ManifestWork 只传一个压缩的 ConfigMap、由 matr-agent 解开应用”没有测（§5 第 7 点、§6）。
- 第 3 点：基准规模的节点与 Pod 只是 API 对象；没有测 matr-agent 本身（属于 V-R4）。
- 第 4 点：观察时长缩短（见上）；只测了“快照之后新建的 ManifestWork 在恢复后消失”这一种销毁性差异，没有测“删除后恢复删除前的快照、再恢复删除后的快照”的完整往返；第一种已经触发删除，结论不变。
- 第 6 点：集群 B 是照 klusterlet 的请求手工注册的，没有真实的 B 集群；只测了 csr 驱动。gRPC 驱动下集群证书由 OCM 的 CA 签发，同名重建是否同样继承，没有测（推断：权限同样按集群名绑定，结论相同）。
- addon 的 KubeClient 凭据只测了默认的 `csr` 驱动，`token` 驱动（hub ServiceAccount 令牌）没有测，相关说法来自源码（§5 第 2 点）。
- service-proxy 只读了源码，没有部署运行。
- cluster-proxy 的隧道与端口属于验证 3，本项没有测。
- 没有建自研薄 agent 的原型：判定标准只考 OCM，自研一侧的同类用例在 RFC 0002 §16 里，归阶段一。

## 9. 复现方法

在验证服务器上（需要 kind、kubectl、docker、Go，以及能访问 quay.io 与 goproxy.cn）：

```bash
# 1. 取分支里的原型
git switch spike/02-ocm-vs-agent
rsync -a spikes/02-ocm-vs-agent/ <服务器>:validations/v02/spike/

# 2. 跑完整流程（没有 clusteradm 时先从源码构建；约 2.5 小时，结果在 ~/validations/v02/logs/）
cd ~/validations/v02/spike && ./scripts/00-run-all.sh
#    复核意见之后补做的 l7fp、l7gw 两种网关形态（另建一套集群，结束时自行清理；约 40 分钟）
./scripts/30-review-round.sh

# 只看某一点时，先跑 01–05 与 07，再单独执行对应脚本，例如：
./scripts/03-gw.sh l7 && ./scripts/06-join.sh v02-m1 grpc   # 第 1 点，gRPC 驱动 + 终结 TLS
./scripts/13-isolation.sh                                     # 第 6 点（需要 csr 驱动已注册）
GRACE=5m OBSERVE_MIN=15 ./scripts/14-restore.sh v02-m1        # 第 4 点

# 3. 清理
./scripts/99-cleanup.sh
```

集群、容器与网络名都以 `v02-` 开头；宿主机只占 127.0.0.1 上的 20201、20202（两个 kind apiserver；建 v02-m2 时另占 20203）。

`00-run-all.sh` 是事后整理的顺序，与首轮实际运行有三处差别（脚本开头也写了）：

- 首轮有几步是分开手工执行、出错后重跑的。`logs/20a-rejoin-grpc-l4.log`、`23a-rejoin-singleton.log` 是重跑时撤下与重新加入的输出；`19-tenant-scale.keep.log` 是 `19-tenant-scale.log` 的副本，内容相同。
- 首轮跑第 7 点时，work agent 还没有 ResourceQuota 的写权限，是运行到 T+644 秒时手工补的。现在的 `15-tenant-scale.sh` 开头已预先授权，照脚本跑复现不出那约 11 分钟的耽误（推断：延迟会更短）。第 7 点的延迟只作参考。
- 第 7 点紧接在第 4 点第 2 轮之后，两者的时间窗口重叠（§5 第 4、7 点）。
