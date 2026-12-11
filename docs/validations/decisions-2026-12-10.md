# 负责人授权代定的决定：首个可部署预览版（2026-12-10）

2026-12-09 至 12-10，负责人先后给出目标（照录）：「持续推进到完整可部署发版，需要确认的全按你推荐的执行，不要让我中途提供任何资料」，「推进到可完整发版项目官网+项目可一键部署脚本，中间需要我确认的全部按照推荐执行，先搞定x86的版本全套，不要问我提供资源」。按这一授权，下面八条（编号前缀 R-）由编排者给出推荐后定下，记作“负责人授权编排者代定”，不是团队评审。要负责人提供的事实或资源（商标检索结果、法务意见、目标机房硬件等）没有替负责人编造，照旧列为跟进项。

**依据与验证**：每条都在实现之后经实测核对，测试记录见文末“验证”一节。上游事实只认官方来源（2026-12-10 核对）。

## 决定一览

| # | 事项 | 决定 | 未采用的选项 |
|---|---|---|---|
| R-1 | 首个可部署构建的版本号 | `v0.3.0-alpha.1`：v0.3 的 alpha 预发布，不是阶段一出口的 v0.3.0 | `v0.3.0`（阶段一出口标准大多没满足，名不副实）；`v0.1.0`（与路线图 v0.3 / v0.6 / 1.0 的版本号体系冲突） |
| R-2 | alpha.1 的范围 | 单集群模式 hub 的最小可用切片：本地账号登录、网关的过滤器链与两条代理路径、进程内 agent 端点、hub 注册与探测、企业空间与项目、控制台（概览、集群、企业空间与项目、用户、资源浏览） | 等阶段一全部做完再发；只发脚手架 |
| R-3 | 交付形态 | 一个 x86_64 离线包加 `install.sh` 一键部署：全新主机上 kubeadm 单节点 + Cilium，再装内核；`--kubeconfig` 装到已有集群（≥ 1.36）。镜像直接导入 containerd，镜像名前缀 `registry.matrspace.invalid/matrspace`；自签根 CA 签入口证书；端到端自检随装随跑。另出官网包 | 先实现 `matrctl hub install`（RFC 0004 §17.2 的完整引导）；k3s 或 kind；在线安装脚本 |
| R-4 | 几处实现层的取舍 | 口令哈希 PBKDF2-SHA256（60 万次）；会话 AES-256-GCM；集群断言 JWS EdDSA（Ed25519）。都只用 Go 标准库。密钥首次启动生成、单副本、不轮换 | 现在就引入 authelia 与 JOSE 库；bcrypt 或 argon2（要新增依赖） |
| R-5 | impersonator 令牌的绑定对象 | 不绑定对象，只用 TokenRequest 允许的最短有效期 600 秒。RFC 0001 §9.1“一律带绑定对象（发起请求的 Pod）”在上游约束下做不到，列为 A 线跟进项 | 照 RFC 绑定到网关 Pod（上游拒绝） |
| R-6 | 离线包的版本元组 | Kubernetes v1.36.8、containerd 2.3.8、runc v1.4.4、CNI 插件 v1.10.0、crictl v1.36.0、Cilium 1.20.5、Helm v4.3.3（各自稳定分支在 2026-12-10 的最新补丁；Kubernetes 取总体设计 7.1 的自建默认次版本 1.36） | 沿用补测 S1 用的 v1.36.6、containerd 2.3.7、Cilium 1.20.4 |
| R-7 | 发布的去处 | 决定 G-5 仍有效。远端 `Matr-Space/matrspace` 经核实是**公开**仓库，所以这一版不推送提交与标签、不建 GitHub Release：标签 `v0.3.0-alpha.1` 只打在本地，发行物留在构建机的 `bin/release/out/`；官网不部署到公网，随离线包（`docs/`）与单独的官网包交付。仓库可见性交负责人处理。**补记（2026-12-10）**：负责人随后答复「决定公开，现在推」，由负责人本人把决定 G-5 改为公开发布：提交、标签与 GitHub Release 当天推送公开 | 推送到公开仓库并建 Release；官网上线 |
| R-8 | 公开发布时第三方许可的合规做法 | 离线包附 `licenses/`（各上游组件的 LICENSE 与 NOTICE 原文、编入 MatrSpace 二进制的 Go 模块与控制台 npm 包的许可全文、索引）与 `sources/runc/`（runc 与 libseccomp 的源码包，LGPL-2.1）；GPL/LGPL 组件另给三年期的书面承诺与上游源码位置（`licenses/SOURCES.md`，含镜像里的系统软件包清单）。镜像内也带两份依赖声明 | 只在 README 里写“均为 Apache-2.0”（与事实不符）；把 Ubuntu 软件包的全部源码随包附带（体积过大） |

## 各项

### R-1 版本号取 `v0.3.0-alpha.1`

术语表把首发定为阶段一出口的 v0.3。对照总体设计 11.4 阶段一的 9 条出口标准，alpha.1 满足或部分满足的只有：第 2 条的子集（控制台对工作负载的创建、扩缩、看日志、删除，单集群；没有终端与回滚）、第 9 条（安装与运维文档随版本打包，见离线包的 `docs/`）、第 1 条里“断网安装”的单节点部分（在没有默认路由、没有上游 DNS 的虚拟机上从离线包装出 hub）。其余（3 台主机建高可用集群并自动注册、MCP、GPU、指标隔离、一条命令镜像全部制品、纳管集群）都没有。所以版本号取 v0.3 的 alpha 预发布，按语义化版本排在 v0.3.0 之前。v0.3 的性质照旧（13.1 第 13 项）：预览版，API 为 `v1alpha1`，不承诺升级。

### R-2 alpha.1 的范围与与设计的出入

**有的**：

- 授权服务器的子集：本地用户口令登录（`/login`，网关渲染）、浏览器会话（RFC 0001 §6.2：`__Host-` cookie、空闲 2 小时、绝对 12 小时、过半续期、不含组）、CSRF 双重提交与 Origin 校验、登出、`/oauth/userinfo`、登录失败限速。
- 网关：过滤器链的请求 ID、崩溃恢复、审计日志、硬约束 1（外部身份头拒收）、认证；`/apis` 只代理白名单内的平台组，按 (u2) 经 hub 侧 console impersonator 受限 impersonation（决定 D-2、H-7）；`/clusters/{name}` 每个下游请求签一枚断言（RFC 0001 §6.6），经本地隧道交给进程内的 agent 端点（RFC 0002 §13.1），响应按硬约束 5 过滤。
- agent 一侧：断言的七项检查与 Audit-ID 等于 jti（RFC 0001 §3.3、§6.6），按 (u2) 以成员侧 console impersonator 转给 apiserver；Hub 类型拒绝成员路径上的平台组读请求，写请求另由 chart 装的准入策略拒绝（RFC 0001 §9.5）。
- 控制器：hub 注册为 Hub 类型的平台 Cluster、分配不可变集群 ID、建集群命名空间、探测版本与节点；企业空间命名空间 `matr-ws-<名>`；项目环境命名空间（带归属标签与 Pod 安全 baseline）与其中的 RoleBinding；用户的 Ready 条件。
- `matrctl user create / passwd`、`matrctl pki ingress-cert`。
- 控制台：见发行说明。

**与设计的出入（都列为跟进项，见文末）**：

1. 登录页与控制台同源，没有决定 H-2 要求的独立认证源（另一个主机名）。
2. 撤销只在网关进程内存里（RFC 0001 §8.3 的撤销列表没有实现），网关重启后已登出的 cookie 在空闲期内仍可用。
3. 只有两个内置全局角色（平台管理员、平台只读），它们在 hub 上的规则随 chart 安装，不经 RBAC 编译；企业空间与项目成员、用户组、RoleTemplate 都没有实现；impersonator 可模拟的组是静态清单。
4. 项目控制器直接在 hub 上建环境命名空间与 RoleBinding，不经 NamespaceClaim 与租户类 BundleDeployment；不导入已有命名空间。
5. 平台 Cluster 的 `ImpersonationReady` 只按 Kubernetes 版本（≥ 1.36）判断，没有 RFC 0001 §9.3 的能力探测与 (h1) 切换。
6. 用户只能在 hub 主机上用 `matrctl` 与管理员 kubeconfig 创建，控制台只读用户列表。
7. exec、attach、端口转发与终端返回 501。
8. CRD 由安装脚本 `kubectl apply --server-side` 安装，不是由控制器安装与升级（总体设计 4.6）。

### R-3 交付形态

- **全新主机**：`install.sh` 依次做离线包校验（`SHA256SUMS`）、预检（7.1、7.2 的宿主要求与端口、已有运行时）、主机准备（内核模块、sysctl、swap、SELinux permissive、停 firewalld）、装 containerd 与 Kubernetes 二进制、导入镜像、`kubeadm init`（`imagePullPolicy: Never`，跳过 `addon/kube-proxy`）、Cilium（替代 kube-proxy、VXLAN、Kubernetes IPAM）、内核（CRD、入口证书、chart）、管理员、端到端自检。主机没有上游 DNS 时，CoreDNS 去掉 forward 段，只解析集群内名字。宿主依赖不含 conntrack、socat、nft（决定 T-2），kubeadm 对它们的检查只告警。
- **镜像不经仓库**：单节点 hub 上镜像直接导入 containerd，chart 按 `IfNotPresent` 引用。镜像名前缀取保留的 `.invalid` 顶级域，节点缺镜像时只会拉取失败，不会误向公网拉取未发布的镜像名（与 chart README 对 `global.imageRegistry` 的约束一致）。内置仓库（总体设计 4.10）随多节点与成员集群交付。
- **证书**：`matrctl pki ingress-cert` 生成自签根 CA（10 年）并签入口证书（1 年），存于 `/etc/matrspace/pki`。设计的平台 PKI（根 CA 加五个中间 CA，RFC 0002 §4.3）只做了入口证书这一段。
- **已有集群**：`--kubeconfig` 只装内核，要求 Kubernetes ≥ 1.36；`./install.sh images push --registry` 用 docker、podman 或 nerdctl 推镜像。
- **卸载**：`uninstall.sh` 拆除全新主机上装的全部内容；已有集群模式只删内核，`--purge` 先删企业空间与项目让控制器清理，再删 CRD。
- **构建**：`make release-fetch` 取上游制品（官方校验和与仓库里钉住的校验和双重核对，镜像按 digest 拉取，可经国内镜像站搬运），`make release` 构建离线包与官网包。

**未采用**：`matrctl hub install` 是设计里的引导路径（RFC 0004 §17.2：内置仓库、cert-manager、集群生命周期系统扩展、证书续期与备份定时器等），工作量与阶段一同量级，留给阶段一；k3s、kind 偏离设计选定的 kubeadm 与 Cilium；在线安装脚本（从公网下载离线包再安装）留待以后：做这个决定时还没有公开下载地址（R-7）。

### R-4 实现层的取舍

- 口令：PBKDF2-HMAC-SHA256，60 万次迭代、16 字节盐、32 字节输出，格式 `pbkdf2-sha256$<次数>$<盐>$<哈希>`。Go 1.24 起 `crypto/pbkdf2` 在标准库，不需要新依赖。用户不存在时也算一次哈希，响应时间不泄露用户是否存在。
- 会话：AES-256-GCM，附加数据是 cookie 名。
- 断言：JWS Compact，JOSE 头固定为 `{"alg":"EdDSA","kid":…,"typ":"matr-assertion+jwt"}`，不接受其他 alg；Ed25519 用标准库。internal/assertion 原有的约定是“本包不引入 JOSE 库”，这里另建 internal/assertion/jws 实现 Issuer 与 Verifier，两侧仍只依赖契约包。授权服务器的完整实现按决定 C-1 用 authelia，届时可以换掉这份实现，断言的线格式不变。
- 密钥：首次启动时生成在 `matr-keys`（session、assertion 两种用途），之后只读；网关单副本。RFC 0001 §7.2、§7.4 的多副本共享、选主与轮换没有实现。

### R-5 impersonator 令牌不绑定对象

**上游事实**（2026-12-10 在 kind v1.37.0 上实测）：TokenRequest 带 `boundObjectRef` 指向 Pod 时，kube-apiserver 要求该 Pod 以同一个 ServiceAccount 运行、在同一命名空间，否则返回 “cannot bind token for serviceaccount … to pod running with different serviceaccount name”。RFC 0001 §9.1 写“impersonator 的令牌一律带绑定对象（发起请求的 Pod）”，而 impersonator 的令牌由网关 Pod（以 `matr-apiserver` 运行）代取，所以做不到；该节原文也注明“能否用准入策略强制带绑定对象与最短有效期，未核实，原型时确认”。

**决定**：alpha.1 只用 600 秒有效期，不带绑定对象，令牌只在网关进程内存里。**跟进项**（A 线，v0.3.0 之前）：在 RFC 0001 §9.1 重定令牌的绑定方式，候选有：绑定到 impersonator 所在命名空间里一个随网关 Pod 生灭的 Secret；或把 impersonation 代理放进以 impersonator 身份运行的独立 Pod。RFC 0001 §9.1 已加带日期的注。

### R-6 版本元组

| 组件 | 版本 | 说明 |
|---|---|---|
| Kubernetes | v1.36.8 | 总体设计 7.1：自建默认取所选 CNI 稳定版测试范围内的最新次版本 1.36；取 2026-12-10 的 `stable-1.36` |
| containerd | 2.3.8 | 7.5：2.3 LTS |
| runc | v1.4.4 | |
| CNI 插件 | v1.10.0 | |
| crictl | v1.36.0 | 与 Kubernetes 次版本对齐 |
| Cilium | 1.20.5 | 7.5：1.20；补测 S1 用的是 1.20.4，同一稳定分支的补丁 |
| Helm | v4.3.3 | 7.5：4.3.x |
| kubeadm 默认镜像 | etcd 3.6.8-0、CoreDNS v1.14.2、pause 3.10.2 | 取自 kubeadm v1.36.8 的常量 |

版本、镜像 digest 与文件校验和钉在 `hack/release/versions.env`、`images.lock`、`upstream.sha256`。验证服务器访问 dl.k8s.io 与 GitHub 超时，本机直连很慢，所以制品经 files.m.daocloud.io 与 k8s / quay 的 daocloud 镜像站搬运；文件的校验和仍取官方地址，镜像按 digest 拉取，内容校验不变。

### R-7 发布的去处

决定 G-5（正式商标检索完成前仓库保持私有、不对外发布）仍有效。发版前核实远端时发现：`Matr-Space/matrspace` 在 GitHub 上是**公开**仓库（2026-12-10 匿名访问 GitHub API 返回 `"private": false, "visibility": "public"`，创建于 2026-11-15），与 G-5 不符；此前的记录把它当作私有远端，是错的。往这个仓库推送提交、标签或建 Release，都等于对外发布，所以这一版：

- 提交与标签 `v0.3.0-alpha.1` 只在本地仓库，不推送；
- 发行物（离线包、官网包、`SHA256SUMS`）留在构建机的 `bin/release/out/`，可以经内网交给使用者；
- 官网不部署到任何公网地址，以 `matrspace-website-v0.3.0-alpha.1.tar.gz` 与离线包里的 `docs/` 交付，官网下载页的链接指向 Release 页面的占位地址（构建时可用 `hack/build-website.sh` 的第三个参数换成内网地址）。

**交负责人处理**（跟进项第 9、10 条）：仓库的可见性（改为私有，或决定公开）是仓库设置，只有负责人能改；之后要发布时，按下面的命令推送并在 Release 页面上传 `bin/release/out/` 里的三个文件：

```sh
git push origin main
git push origin v0.3.0-alpha.1
```

**补记（2026-12-10，负责人决定）**：编排者把上面的情况报给负责人之后，负责人答复（照录）：「决定公开，现在推」。这是负责人本人的决定，不是代定：决定 G-5（检索完成前保持私有）由负责人改为现在公开发布，商标检索（决定 G-4）照旧要做，结果出来前项目名与品牌的风险由负责人承担（13.2 第 2 项）。据此，推送前做了一轮公开前审计（凭据与密钥、私有基础设施与个人信息、发行物内容、第三方许可、公开后文档的准确性，每个方面另有一人复核），修掉审计确认的问题之后，推送了 main 与标签 `v0.3.0-alpha.1`，在 GitHub 上建了 Release 并上传三个发行物。设计要求仓库公开前开通私有漏洞报告通道（13.1 第 38 项，决定 H-12）：编排者在推送前开启了 GitHub 的私有漏洞报告（可随时在仓库设置里关闭）。按决定 H-12，开通平台设置原由负责人做；这一项是在负责人「决定公开，现在推」之后、为满足“公开前开通”而由编排者代做的例外，SECURITY.md 写了入口；备用的安全邮箱仍由负责人开设（跟进项第 11 条）。负责人同时要求（照录）：「顺便把 GitHub Pages 官网也开起来」：官网由新加的 `.github/workflows/pages.yaml` 构建并发布到 GitHub Pages（<https://matr-space.github.io/matrspace/>），Pages 的来源设为 GitHub Actions。

### R-8 第三方许可的合规做法

公开前审计（许可一项另有一人复核）确认：首次构建的离线包再分发了上游组件，却只附了项目自己的 `LICENSE` 与 Helm 的许可，README 还写“上游组件均为 Apache-2.0”。具体缺口：runc 的发布二进制静态链接 LGPL-2.1 的 libseccomp 2.6.0（上游发布页的 Static Linking Notices 随同发布源码包）与 GNU C 库；containerd、runc、Envoy 有 NOTICE；MatrSpace 自己的二进制编入了 89 个 Go 模块（BSD-3-Clause、MIT、ISC 要求随附版权与许可声明，部分 Apache-2.0 模块有 NOTICE），控制台打进了一百多个 npm 包（MIT、ISC、0BSD 等，含设计系统用到的 Radix UI）；Cilium 的 BPF 程序是 GPL-2.0-only 或 BSD-2-Clause 双许可，它的镜像以 Ubuntu 为基础，含 GPL 的系统软件包。

**决定**：

- `licenses/`：各上游组件在所钉版本的 LICENSE 与 NOTICE 原文（取自上游仓库的对应标签，钉进 `hack/release/upstream.sha256`）；`go-dependencies.txt` 与 `console-dependencies.txt` 由 `hack/release/notices.py` 从 `go version -m`、模块缓存与 `pnpm licenses list` 生成，含许可全文；`README.md` 是逐组件的许可索引。两份依赖声明也复制进每个 MatrSpace 镜像的 `/usr/share/matrspace/licenses/`，控制台的另放在 matr-apiserver 镜像的 `/usr/share/matrspace/console/THIRD_PARTY_LICENSES.txt`（网关在 `/console/THIRD_PARTY_LICENSES.txt` 提供）。MatrSpace 镜像的基础镜像（distroless）里的 Debian 软件包也列进 `SOURCES.md`。上游 Go 二进制各自编入的依赖，本版只收了各项目顶层的许可，列为跟进项。
- `sources/runc/`：随包附带上游随 runc v1.4.4 发布的 runc 源码包与 libseccomp 2.6.0 源码包（带上游签名），满足 LGPL-2.1 的随附源码；说明在 `STATIC-LINKING.md`。
- `licenses/SOURCES.md`：对 GPL、LGPL 组件（glibc、Cilium 的 BPF 程序、Cilium 镜像里的 Ubuntu 软件包等）给出三年期的书面承诺（经仓库的 issue 索取，只收不高于实际成本的费用），并列出上游源码位置与镜像里的系统软件包清单（由 `notices.py` 从镜像的 dpkg 记录生成）。书面承诺是项目维护者对外的承诺，按负责人的授权代定，负责人可以改由别的方式履行。
- 包的 README、发行说明改为如实的许可说明；systemd 单元保留上游（containerd、Kubernetes）的版权行。

**未采用**：只在 README 里写“均为 Apache-2.0”（与事实不符）；把 Ubuntu 软件包的全部源码随包附带（数百 MB，且上游已公开提供）；不发 runc，改为要求用户自备（违背一键离线部署）。

## 验证（2026-12-10）

| 环境 | 做了什么 | 结果 |
|---|---|---|
| 验证服务器上的 kind 集群 `matr-alpha1`（Kubernetes v1.37.0，与已有的 matr-hub 等集群隔离） | 用 Helm 装内核，跑 `hack/smoke-hub.sh`：登录、userinfo、`/apis`、身份头与 CSRF 的拒绝、建企业空间与项目、环境就绪、全集群只读、Secret 全集群 403、系统命名空间写 403、成员路径上的平台组 403、在环境里建 Deployment 与 ConfigMap、Pod 运行、日志、扩缩、exec 501、清理、登出后 401 | 32 项全部通过 |
| 同上，控制台 dev server 经本机代理连网关 | 浏览器里登录、概览、建企业空间与项目、从 YAML 建 Deployment、看 Pod 日志 | 通过；发现并修了日志请求的 Accept 头（kube-apiserver 不接受 `text/plain`） |
| 实验室虚拟机 `ubuntu2404-off1`（Ubuntu 24.04.5，`matr-offline` 网络：没有默认路由、没有上游 DNS） | 从干净快照，`sha256sum -c`、解包、`sudo ./install.sh --yes` | 第一轮发现 CoreDNS 在没有 nameserver 时退出，修复后第二轮全程通过，含安装末尾的端到端自检 |
| `rocky9-1`（Rocky Linux 9.8） | 干净快照上首装；之后用新包再跑一次（更新路径） | 两轮都通过 |
| `debian13-1`（Debian 13） | 干净快照上首装；`uninstall.sh --yes` 之后不重启直接重装 | 两轮都通过 |
| kind 集群 `matr-alpha1` | `uninstall.sh --kubeconfig --purge` 后，`install.sh --kubeconfig` 装到已有集群，再跑冒烟 | 通过（32 项）；发现并修了 `--purge` 删 CRD 时被 finalizer 卡住 |

**发版验证**：公开发布的发行物由标签 `v0.3.0-alpha.1` 所指的提交构建（离线包的 `versions.env` 记着 `MATRSPACE_COMMIT`，二进制的 `--version` 也带这个提交），校验和以 GitHub Release 页面上的 `SHA256SUMS` 为准。为免文档与发行物来回相差一个提交，这里不再抄录提交号与校验和。依次做过的实测：

- 只差文档提交的 `d5d1b6e` 构建：三台虚拟机的干净快照上全部通过（含自检，解包没有告警）；`a262e57` 构建又在断网的 `ubuntu2404-off1` 上复验通过。
- 公开前审计之后，一键部署脚本改了几处（预检检查 curl；安装记录在改动主机之前写下、带 `INSTALL_STATE`）。用改后的 `c5d62c3` 构建，在断网的 `ubuntu2404-off1` 与 `debian13-1` 的干净快照上各做了一次首装（含端到端自检）加一次重跑（更新路径，预检识别出 `INSTALL_STATE=complete`），都通过。之后的提交只改了已有集群模式的两项检查（可写目录、curl）、确认提示的文字、许可声明与文档；发布用的最终构建在断网的 `ubuntu2404-off1` 上再做一次首装复验，结果写在 Release 说明里。

Alma 9 没有虚拟机（实验室只有三种一级系统的镜像），没有测；按 7.2 它与 Rocky 9 同属 EL9（推断），发版前验证留作跟进项。

## 跟进项

| # | 事项 | 负责 | 期限 |
|---|---|---|---|
| 1 | impersonator 令牌的绑定方式（R-5），改 RFC 0001 §9.1 | A 线 | v0.3.0 之前 |
| 2 | 独立认证源（决定 H-2）、撤销列表（RFC 0001 §8.3）、密钥轮换与多副本（§7） | A 线 | v0.3.0 之前 |
| 3 | RBAC 编译、企业空间与项目成员、NamespaceClaim（RFC 0001 §10） | A 线 | v0.3.0 之前 |
| 4 | `matrctl hub install`、内置仓库、平台 PKI 的中间 CA、CRD 由控制器安装 | C、F 线 | v0.3.0 之前 |
| 5 | 多集群：agent 经隧道注册成员集群（RFC 0002） | B 线 | v0.3.0 之前 |
| 6 | 制品签名与 SBOM（alpha.1 只有 SHA256SUMS，总体设计 4.10） | F 线 | v0.3.0 之前 |
| 7 | Alma 9 的装机验证 | F 线 | 下一个预发布之前 |
| 8 | 每晚装机 e2e（10.2）：把本轮的手工步骤（恢复快照、拷包、安装、自检）做成实验室脚本 | F 线 | 下一个预发布之前 |
| 9 | 商标检索（决定 G-4）照旧要做：项目已于 2026-12-10 公开发布（R-7 补记），检索结果若有冲突，由负责人决定改名等处置 | 负责人提供检索结果 | 照决定 G-4 |
| 10 | 远端仓库现为公开，与决定 G-5 不符：改为私有，或明确改变 G-5；之后再推送本地领先于 origin/main 的提交与标签 `v0.3.0-alpha.1`、建 Release（R-7） | 负责人 | 已办（2026-12-10）：负责人决定公开，已推送并建 Release |
| 11 | 私有漏洞报告通道：GitHub 的私有漏洞报告已开启并写进 SECURITY.md（2026-12-10）；备用的专用安全邮箱还要开设（13.1 第 38 项、决定 H-12） | 负责人 | 尽快（仓库已公开） |
| 12 | 漏洞处理的分级与补丁时限（SECURITY.md“处理流程”，原定首个对外版本前定稿）；总体设计里与“首次对外发布”挂钩、这次没有赶上的期限，在下一次评审时重排 | 负责人与 F 线 | 下一个预发布之前 |
| 13 | 上游 Go 二进制（kubeadm、kubelet、kubectl、containerd、runc、crictl、CNI 插件、Helm）编入的第三方依赖的逐项许可声明（R-8） | F 线 | 随签名与 SBOM |
