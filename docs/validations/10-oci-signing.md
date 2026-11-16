# 限时验证 10：扩展包与签名在仓库间的往返

| | |
|---|---|
| 对应 | 总体设计 11.1 第 10 项（F、A 线） |
| 相关章节 | 总体设计 4.7（基线）、4.10（供应链与内置仓库）、7.5；RFC 0003 摘要、§2、§3.1、§4.1、§4.2、§4.4、§4.5、§4.6、§5.1、§14.1、§17 验证 10；RFC 0002 §7.3、§17 验证 10 |
| 日期 | 2026-11-15 |
| 分支 | `spike/10-oci-signing`（提交 e87f5ad、89b4520；复核后的补充实验 563ef78；0b90674 补上此前被 `.gitignore` 挡住的 `results/*.log`），原型在 `spikes/10-oci-signing/`，证据在其中的 `results/` |
| 结论 | 方向成立。OCI index + 五类子项 + cosign v3 bundle 在 zot（v2.1.21、v2.1.23）、Harbor 2.15.5、distribution（3.1.2、2.8.3）之间经 `matrctl ext mirror` 最小形态往返，顶层 digest 不变，子项与签名齐全，断网验签通过；五种仓库都进受支持清单。签名存放取“有 Referrers API 就用，没有就用回退标签，两种都读”。zot 自带同步通过第 ② 项，可列为可选路径；Harbor 自带复制不通过第 ② 项，文档写明 Harbor 只支持经 `matrctl ext mirror` 镜像。zot 内置校验识别 v3 bundle，但只按上传的公钥校验，不能按证书身份校验。sigstore-go 不拒绝没有 EKU 或带 anyExtendedKeyUsage 的证书，控制器要自己核对代码签名用途；另须核对 in-toto 声明的谓词类型。把握：高（限所测版本，仓库都是明文 HTTP） |

## 1. 要回答的问题

照录总体设计 11.1 第 10 项：

- 签名存在哪里（Referrers API 还是回退标签）。
- 同步是否带走子制品与 referrers。
- zot 内置校验是否识别 v3 bundle，是否支持按证书身份校验。调研 12 第 23 条给出的预期：按上游文档与发布说明，v3 bundle 自 v2.1.21 起被识别；v2.1.23 的源码里只看到按公钥校验的路径。两点都仍须实测。

“做什么”里另有两点，本报告一并给出结果（第 5 节）：

- Helm 4 按 digest 拉取 index 下的 chart 子制品。
- 代码签名用途（不进矩阵）：用不带这一用途的证书签一个包，看 sigstore-go 是否拒绝；不拒绝时，由控制器在验签后自己核对证书的扩展密钥用途（RFC 0003 第 4.2 节）。

RFC 0003 §17 列出取决于本项的六处（签名存放、镜像做法、Helm 直接拉取 chart 子项、离线验签的时间选项、代码签名用途、受支持的目标仓库），RFC 0002 §17 列出两处（本地验签取签名的方式、取不到签名时）。第 7 节逐处给出回填建议。

## 2. 事先定下的判定标准

**总体设计 11.1 第 10 项**（照录）：

> 镜像到第二个仓库后，顶层 digest 不变，子制品与签名齐全，断网验签通过。按 RFC 0003 初稿，矩阵上的判定是：①–③ 与 ⑤ 全部通过的仓库进受支持的目标仓库清单；某种仓库自带的同步或复制不通过 ②，文档写明这种仓库只支持经 `matrctl ext mirror` 镜像；④ 不影响这份清单；`matrctl ext mirror` 的最小形态在任一格不通过即为缺陷，在阶段一内修复（RFC 0003 第 17 节）。

矩阵：仓库（zot v2.1.21 及以上、Harbor 2.15 及以上、只能走回退标签的 distribution）× 镜像方式（`matrctl ext mirror` 的阶段一最小形态、zot 自带同步、Harbor 自带复制），每格查六项（总体设计 11.1 第 10 项“做什么”，与 RFC 0003 §17 一致）：

1. 带 `artifactType` 的 index、各类子制品与 v3 bundle 能推送与读取；
2. 镜像后 index 的 digest 不变，子制品与 referrer 齐全（经 Referrers API 或回退标签任一可查到）；
3. 断网后控制器的验签路径通过，公钥与私有 CA 两种信任根各测一次，公钥过有效期（`notAfter`）后验签失败；
4. Helm 4 能按 digest 拉取 chart 子制品；
5. 目录索引制品、撤销制品与标签列表接口可用；
6. zot 内置的签名校验能否识别这类包，能否按证书身份校验。

**RFC 0002 §17 验证 10 追加**：纳管集群的用户仓库上，两种取法（Referrers API、回退标签）至少一种可用。

两份文档对同一项的写法一致，没有相抵之处。⑥ 没有写通过条件，只记录结果，不参与受支持清单的判定。

## 3. 环境与版本

全部在验证服务器上用 docker 运行，没有用虚拟机与 kind。

| 组件 | 版本 | 来源与核对 |
|---|---|---|
| 验证服务器 | Ubuntu 26.04 LTS，内核 7.0.0-43，docker-ce 29.9.3（containerd 镜像存储） | VMware 虚拟机，CPU 只到 x86-64-v2；本项不涉及嵌套虚拟化 |
| zot | v2.1.23（commit d7915e82，go1.27.3）、v2.1.21（commit 6429ce64，go1.26.8），`zot-linux-amd64` 完整版（含 sync、search、imagetrust） | ghcr.io 直连约 14 KB/s，改经 `ghcr.m.daocloud.io` 按 ghcr.io 上公布的 digest 拉取（v2.1.23 `sha256:b68f727f…`，v2.1.21 `sha256:82584438…`） |
| distribution | 3.1.2（`github.com/distribution/distribution/v3 3.1.2`）、2.8.3 | `ghcr.io/distribution/distribution` 不在镜像站白名单，改用 Docker 官方 `registry` 镜像，经 `docker.m.daocloud.io` 按 Docker Hub 的 digest 拉取（3.1.2 `sha256:82f6ff4a…`，2.8.3 `sha256:a3d8aaa6…`） |
| Harbor | v2.15.5-8c17ef6e | online installer 在开发机上下载（服务器访问 GitHub 太慢）后拷过去，sha256 按 GitHub 发布页的 digest 核对（`6b3aa89c…`）；十个镜像经 `docker.m.daocloud.io` 按 Docker Hub 的 digest 拉取，digest 在能访问 Docker Hub 的开发机上取得（`lab/digests/hub-digests.txt`）。不装 trivy |
| docker compose | v5.7.1 | docker-ce 软件源的 `docker-compose-plugin` 包（SHA-512 与 apt 元数据一致），只解出二进制放在工作目录，未安装 |
| cosign | v3.1.4 | `go install`，经 goproxy.cn；它要求 Go ≥ 1.27，go 命令自动取了 go1.27.4 工具链 |
| Helm | v4.3.2 | `go install helm.sh/helm/v4/cmd/helm@v4.3.2`，go1.26.1（`helm version` 只显示 `v4.3`，因为没有带 ldflags） |
| sigstore-go | v1.4.0（go1.27.4 构建）与 v1.3.0（go1.26.1 构建） | 两份构建跑同一组用例，见第 5.7 节 |
| oras-go | v2.7.0 | 原型的 OCI 客户端 |

环境因素：

- 仓库都用明文 HTTP，zot 与 distribution 不开认证；Harbor 用管理员账号的 basic 认证（经它自己的令牌服务）。
- “断网”的做法：验签进程跑在只接 docker `--internal` 网络的容器里，这张网上只有被测仓库；layout 的验签用 `--network none`。每组验签之后在同一张网上按域名探测出网，都是域名解析失败（`bad address 'tuf-repo-cdn.sigstore.dev'`、`'ghcr.io'`）。按 IP 连接与路由表只另查过：第一次是一条没有进分支的手工命令（`results/egress-ip.txt`），复核后用 `lab/followup.sh egress` 重做（`results/followup/egress-ip.txt`）。隔离网络与 `--network none` 里按 IP 连接都得到 `Network unreachable`；隔离网络的路由表只有本网段，`--network none` 没有路由。不是物理隔离。
- Harbor 的令牌服务地址写的是宿主机上的入口地址，隔离网络里不可达。原型用环境变量 `OCISIGN_DIAL_MAP` 把这个地址改拨到隔离网络里的 Harbor 入口容器，其余照常。
- 端口只用 21000–21099（Harbor 入口 21080，日志 21014），容器与网络以 `v10-` 开头，结束时已全部删除。

## 4. 做了什么

代码与脚本在分支的 `spikes/10-oci-signing/`，结构见其中的 `README.md`。

1. **扩展包**（`internal/oci/build.go`）：按 RFC 0003 §3.1、§3.2 构建顶层 index（`artifactType: application/vnd.matrspace.extension.v1`，带名字与版本注解），五个子项都是 image manifest：元数据（YAML 一层）、hub chart 与 agent chart（Helm 标准的 config 与 chart 层，agent chart 名为 `widgets-agent`，与仓库名不同，用来看 Helm 是否核对 chart 名）、ui、声明式资源（tar+gzip 一层），子项带 `com.matrspace.extension.part` 注解。构建是确定的：同一版本在每个仓库里的 index digest 都相同（0.6.0 为 `sha256:dd09de52…`，0.6.1 为 `sha256:3381f4f2…`）。另建目录仓库 `catalog`：标签 `index` 指向目录索引制品，标签 `revocations` 指向撤销制品（RFC 0003 §5.1）。
2. **签名**：用 cosign v3.1.4 命令行签顶层 digest，不上传透明日志、不取时间戳（第 5.6 节）。公钥签全部 index 与两个目录制品；0.6.1 另用私有 CA 签发的代码签名证书再签一次。测试用私有 CA（根、中间、八类叶证书）由 `internal/oci/pki.go` 生成。
3. **矩阵**（`lab/matrix.sh`）：
   - `direct`：五种仓库各自直接推送、签名、读回（①、⑤）。
   - `mirror`：`ocisign mirror`（`matrctl ext mirror` 最小形态的原型，`internal/oci/mirror.go`）从源 zot 镜像到 zot v2.1.23、zot v2.1.21、distribution 3.1.2、distribution 2.8.3、Harbor、OCI layout；另做三条链：distribution → zot v2.1.21（回退标签 → API）、layout → distribution 2.8.3、Harbor → distribution 3.1.2。
   - `sync`：两个配了 zot 自带同步的 zot（v2.1.23、v2.1.21），源是源 zot 与 distribution 3.1.2（轮询 30 秒）。
   - `harbor`：Harbor 自带复制三种：拉取（源 zot → Harbor，docker-registry 适配器）、推送（Harbor → distribution 3.1.2）、推送（Harbor → zot v2.1.21）。
   - 每格用 `ocisign compare` 对照：顶层 digest、目标里子项与层能否按 digest 取回、源里的 referrer 是否都能在目标里经 API 或回退标签查到（②）。
   - `offline`：每格在隔离网络里跑同一组 12 个验签用例 × 两份构建（③，用例见第 5.3 节）。
   - `helm`：Helm 4 按 digest 拉取 hub 与 agent chart 子项，另试按标签拉取（④）。
   - `zottrust`、`zottrust2`：zot 内置校验（⑥）。
   - `eku`、`attest`、`offsign`：代码签名用途与证书身份、attestation 不能当签名、离线签名。
4. **验签路径**（`internal/oci/verify.go`）：控制器路径的原型。按标签解析 digest，先查 Referrers API，再查回退标签，两处的结果合并；每个 `application/vnd.dev.sigstore.bundle.v0.3+json` 的 referrer 用 sigstore-go 校验（`WithArtifactDigest` 绑定顶层 digest；时间选项 `WithCurrentTime()` 或 `WithNoObserverTimestamps()`；公钥用 `root.NewExpiringKey` 带 `notBefore`、`notAfter`，每把钥匙逐把尝试）；通过后核对谓词类型，CA 型另由控制器核对身份（SAN 或主题，整串匹配），可选核对 EKU；最后逐个子项按 digest 取回。
5. 汇总：`lab/summarize.py` 把原始输出整理成表，输出在 `results/summary.md`；各阶段的摘要行在 `results/run.log`。`results/` 是几次 `matrix.sh` 调用的累积，另有两份手工命令的输出（`zottrust-restart.txt`、`egress-ip.txt`），各文件的来历见分支 README 的“results 里各文件的来历”。
6. **复核后的补充实验**（`lab/followup.sh`，输出在 `results/followup/`）：从空仓库重起 zot v2.1.23、v2.1.21、distribution 3.1.2、2.8.3。`zotreval`：上传公钥之前已有的签名何时重新判定（⑥，第 5.8 节）；`helmrepeat`：Helm 按标签重复拉取（④，第 5.4 节）；`egress`：出网探测的可复现版本。

## 5. 结果

### 5.1 矩阵

“满足”指该格全部用例都符合预期。数字出自 `results/summary.md` 与各 `compare-*.json`、`offline-*.txt`。

| 目标仓库 | 镜像方式 | ① 推送与读取 | ② digest 与齐全 | ③ 断网验签 | ④ Helm 按 digest | ⑤ 目录制品与标签列表 |
|---|---|---|---|---|---|---|
| zot v2.1.23 | `matrctl ext mirror` | 满足 | 满足 | 满足（24/24） | 满足 | 满足 |
| zot v2.1.21 | `matrctl ext mirror` | 满足 | 满足 | 满足（24/24） | 满足 | 满足 |
| distribution 3.1.2 | `matrctl ext mirror` | 满足 | 满足（回退标签） | 满足（24/24） | 满足 | 满足 |
| distribution 2.8.3 | `matrctl ext mirror` | 满足 | 满足（回退标签） | 满足（24/24） | 满足 | 满足（标签列表不分页，见 5.5） |
| Harbor 2.15.5 | `matrctl ext mirror` | 满足 | 满足 | 满足（24/24） | 满足 | 满足 |
| OCI layout（离线包形态） | `matrctl ext mirror` | 不适用 | 满足 | 满足（24/24，`--network none`） | 不适用 | 目录制品满足；没有标签列表接口 |
| zot v2.1.23 | zot 自带同步 | 满足 | 满足（源为 zot 与 distribution 各一次） | 满足（各 24/24） | 满足 | 满足 |
| zot v2.1.21 | zot 自带同步 | 满足 | 满足（同上） | 满足（各 24/24） | 未测 | 满足 |
| Harbor 2.15.5 | Harbor 自带复制（拉取，源 zot） | 满足 | **不满足**：子项齐全，签名一个也没有带过来 | **不满足**：16 个期望通过的用例都因取不到签名失败 | 满足 | 制品与标签列表可用，但目录制品没有签名 |
| distribution 3.1.2 | Harbor 自带复制（推送） | 满足 | **不满足**：签名 manifest 推过去了，但没有回退标签，查不到 | **不满足**（同上，16 个失败） | 未测 | 同上 |
| zot v2.1.21 | Harbor 自带复制（推送） | 满足 | 满足 | 满足（24/24） | 未测 | 满足 |

三条链（`matrctl ext mirror`）：distribution → zot v2.1.21、layout → distribution 2.8.3、Harbor → distribution 3.1.2，②、③ 全部满足。

② 的细节：每个版本 index 连同五个子项、子项的 config 与层共 16 个节点，目录制品 3 个节点，每格都是全部取回；源里 0.6.0 有 1 个签名、0.6.1 有 2 个、每个目录制品 1 个，满足的格子在目标里全部查到。

### 5.2 签名存在哪里（①）

| 仓库 | `GET /v2/<名>/referrers/<digest>` | cosign v3.1.4 推签名后 | 原型的发现路径取到签名的方式 |
|---|---|---|---|
| zot v2.1.23、v2.1.21 | 200，返回 index | 只走 API | Referrers API |
| Harbor 2.15.5 | 200 | 只走 API；Harbor 把 index 记为 `UNKNOWN` 类型并显示 `artifact_type`，把 v3 bundle 记为附件 `signature.cosign`（`results/harbor-artifacts.txt`） | Referrers API |
| distribution 3.1.2、2.8.3 | 404 | 客户端写了回退标签 `sha256-<digest>` | 回退标签 |

- 五种仓库都原样接受带 `artifactType` 的 index：读回的 digest 与推送时相同，`artifactType` 还在。
- 同一套“先 API、404 再回退标签”的发现代码在五种仓库上都取到了签名，RFC 0002 §17 的“两种取法至少一种可用”在所测仓库上都成立。
- 不存在的仓库：zot 与 Harbor 的 Referrers API 仍回 200（空列表），distribution 回 404。所以“先探测再决定是否写回退标签”在所测仓库上不会误判。

### 5.3 断网验签（③）

每个位置跑同样 12 个用例，sigstore-go v1.4.0 与 v1.3.0 两份构建各一遍，共 24 个。全部满足的格子里，24 个都符合预期：

| 信任根 | 版本 | 时间选项 | 期望 | 结果 |
|---|---|---|---|---|
| 公钥 pub1 | 0.6.0、0.6.1 | `WithCurrentTime()` | 通过 | 通过 |
| 两把钥匙（第一把不对） | 0.6.0 | 同上 | 通过 | 通过 |
| 错的公钥 | 0.6.0 | 同上 | 失败 | 失败（`accepted signatures do not match threshold`） |
| pub1，`notAfter` 已过 | 0.6.0 | `WithCurrentTime()` | 失败 | 失败（`signature time outside of public key validity window`） |
| pub1，`notAfter` 已过 | 0.6.0 | `WithNoObserverTimestamps()` | 通过 | 通过（agent 一侧的语义，RFC 0003 §4.5） |
| pub1，有效窗口包含当前时间 | 0.6.0 | `WithCurrentTime()` | 通过 | 通过 |
| 私有 CA（根 + 中间，身份为 SAN `release@acme.example`） | 0.6.1 | `WithCurrentTime()` | 通过 | 通过 |
| 私有 CA | 0.6.0（只有公钥签名） | 同上 | 失败 | 失败 |
| 私有 CA，身份写成别的 SAN | 0.6.1 | 同上 | 失败 | 失败（控制器身份核对） |
| 公钥 pub1 | 目录 `index`、`revocations` | 同上 | 通过 | 通过 |

### 5.4 Helm 4（④）

- 按 digest 拉取 hub chart 与 agent chart 子项（`helm pull oci://<仓库>/ext/widgets@sha256:<子项>`，`helm show chart` 同样），在 zot v2.1.23、v2.1.21、distribution 3.1.2、2.8.3、Harbor（经 `matrctl` 与经复制两种来源）、zot 同步的目标上都成功。
- Helm 不核对 chart 名与仓库路径：仓库 `ext/widgets` 里名为 `widgets-agent` 的 chart 照样拉下来；下载的文件按仓库名命名（`widgets@sha256-<digest>.tgz`），不按 chart 名。
- **按标签拉取（标签指向扩展包的 index）不报错，但拉到哪个 chart 不确定**：`helm pull oci://<仓库>/ext/widgets --version 0.6.0` 总是返回 0，文件名总是 `widgets-0.6.0.tgz`，内容是两个 chart 之一；同一仓库、同一 index digest，多次拉取之间也会变。补充实验（`lab/followup.sh helmrepeat`，输出在 `results/followup/helmrepeat-*.txt`）在四个仓库上各重复多次，按标签拉取每次用空的缓存目录：

| 仓库（index 都是 `sha256:dd09de52…`） | 按标签 `helm pull`，20 次 | 按标签 `helm show chart`，10 次，每次空缓存 | 同上，10 次共用一个缓存目录 | 按子项 digest 拉 hub、agent 各 5 次 |
|---|---|---|---|---|
| zot v2.1.23 | hub 13，agent 7 | hub 8，agent 2 | hub 6，agent 4 | 全部与 digest 对应 |
| zot v2.1.21 | hub 18，agent 2 | hub 9，agent 1 | hub 8，agent 2 | 同上 |
| distribution 3.1.2 | hub 14，agent 6 | hub 6，agent 4 | hub 3，agent 7 | 同上 |
| distribution 2.8.3 | hub 17，agent 3 | hub 5，agent 5 | hub 6，agent 4 | 同上 |

按 Helm v4.3.2 源码：`pkg/registry/generic.go` 的 `PullGeneric` 用 `oras.Copy` 把整个图拷进内存，index 是允许的媒体类型；描述符在 `PreCopy` 回调里按回调发生的先后追加，而 oras-go v2.6.2 默认 3 个并发，先后每次不同；`client.go` 的 `processChartPull` 取列表里最后一个 chart 层。`show` 与 `install` 经 `DownloadToCache` 取 chart，但按标签引用时 `ValidateReference` 不返回 digest，缓存按下载内容的 sha256 存放，所以共用缓存也固定不下来（共用的缓存目录里两个 chart 各留下一个文件）。第一次运行（`results/helm-*.txt`）每个位置只按标签拉了一次；本报告初稿据此按仓库列出的对应关系（zot 上是 agent chart、distribution 上是 hub chart 等）只是单次结果，不是仓库的性质，初稿“取决于复制顺序”的推断不成立，已删去。Harbor 与 zot 同步目标在补充实验里没有重复拉取；差异出在 Helm 客户端一侧，它们上面同样不确定（推断）。

### 5.5 目录制品与标签列表（⑤）

- 目录索引与撤销制品在五种仓库上都能推送、签名、读回，镜像后 digest 不变、签名齐全，断网验签通过（5.3 最后一行）。
- 标签列表 `GET /v2/<名>/tags/list?n=1`：zot 与 Harbor 按 `Link` 头分页（2 页）；distribution 3.1.2 分页，最后多一页空列表；**distribution 2.8.3 不理会 `n`**，一页返回全部标签。
- **只有回退标签的仓库里，标签列表里有回退标签**：distribution 上 `direct/widgets` 的标签是 `0.6.0`、`0.6.1` 与两个 `sha256-<64 位十六进制>`。按仓库列表发现版本（RFC 0003 §5.1 的第二种来源）时要把它们滤掉。原型的 `mirror` 复制时跳过源里的回退标签，按目标的能力重新生成。

### 5.6 签名一侧观察到的行为

- **cosign v3.1.4 不再接受 `--tlog-upload=false`**：它被标为弃用，且在默认的 `--use-signing-config` 下直接报错（`--tlog-upload=false is not supported with --signing-config or --use-signing-config`）。可用的做法是 `cosign signing-config create --out <文件>`（不带任何服务），签名时 `--signing-config <文件>`；生成的文件内容是 `{"mediaType":"application/vnd.dev.sigstore.signingconfig.v0.2+json","rekorTlogConfig":{},"tsaConfig":{}}`。
- 离线签名：cosign 在只接隔离网络的容器里用私钥文件签名成功，签名在宿主机上验签通过（`results/offsign.log`）；在宿主机上签了几十次之后，cosign 的 TUF 缓存目录（`COSIGN_HOME`、`TUF_ROOT` 指向工作目录）仍是空的。
- **cosign v3 `sign` 生成的不是对 digest 的直接签名**：bundle 内容是 DSSE 信封，载荷是 in-toto 声明，`subject` 为顶层 digest，谓词类型 `https://sigstore.dev/cosign/sign/v1`；referrer manifest 的 `artifactType` 为 `application/vnd.dev.sigstore.bundle.v0.3+json`，config 为空描述符，注解带 `dev.sigstore.bundle.predicateType`。
- **同一把钥匙签的 attestation 会被 sigstore-go 当作有效签名**：对只有 `cosign attest --type https://example.com/spike-sbom/v1` 的 index，sigstore-go 校验通过（`WithArtifactDigest` 只核对 subject），只靠原型的谓词类型核对才拒绝（`results/attest-verify.json`）。
- cosign 签名时不检查证书的 EKU 与有效期：用只有 serverAuth 的证书、已过期的证书都签成功。
- **`--certificate-chain` 让 bundle 里放证书链，sigstore-go 默认拒绝**：错误为 `verification material cannot be X.509 certificate chain (for bundle v0.3)`；按 `bundle.AllowCertificateChain()` 解析后通过，且此时信任根里只有根证书也通过（用了 bundle 里的中间证书）。只用 `--certificate` 时，信任根里必须有中间证书，否则 `leaf certificate verification failed`。

### 5.7 代码签名用途与证书身份（不进矩阵）

每类证书签一个独立仓库，私有 CA 信任根，`WithCurrentTime()`。v1.4.0 与 v1.3.0 各 72 个结果（9 类证书 × 8 种信任根与核对方式），逐行相同（`results/eku.txt`）。

| 叶证书 | sigstore-go 本身 | 加控制器 EKU 核对 |
|---|---|---|
| EKU 为 codeSigning | 通过 | 通过 |
| EKU 只有 serverAuth | **拒绝**（`leaf certificate verification failed`） | 拒绝 |
| 没有 EKU 扩展 | **通过** | 拒绝 |
| EKU 为 anyExtendedKeyUsage | **通过** | 拒绝 |

按 sigstore-go v1.4.0 源码（`pkg/root/certificate_authority.go`），它把 `KeyUsages: [CodeSigning]` 交给 Go 的 `x509.Verify`，后者把“没有 EKU”与 anyExtendedKeyUsage 都当作允许。所以判定标准里“不拒绝时，由控制器自己核对”这一支成立。

身份：

| 情形 | 结果 |
|---|---|
| sigstore-go 的 `CertificateIdentity` | 只按 SAN 匹配，且必须给出 issuer 条件（Fulcio 的 OIDC issuer 扩展）；私有 CA 的证书没有这个扩展，只能写一个能匹配空串的正则（原型用 `.*`）。SAN 不符时拒绝 |
| 按主题匹配 | sigstore-go 不支持；控制器核对可以做到（`subjectRegExp` 用例通过，主题不同的证书被拒） |
| SAN 正则 `.*@acme\.example` | 放行了 `intern@acme.example`：正则写宽了就会多放行 |
| 只有 DNS 型 SAN 的证书 | **sigstore-go 直接拒绝**，不论身份怎样写，也不论是否核对身份（`failed to summarize certificate: no Subject Alternative Name found`） |
| 已过期的叶证书 | 拒绝 |
| 不受信的根签发 | 拒绝 |

### 5.8 zot 内置校验（⑥）

| 问题 | v2.1.23 | v2.1.21 |
|---|---|---|
| 识别 index 上的 cosign v3 bundle | 是：`IsSigned: true`，`Tool: cosign`；目录制品（image manifest）同样识别 | 是 |
| 按上传的公钥校验 | 是：公钥上传之后再推的签名立即 `IsTrusted: true`，`Author` 是那把公钥 | 是（同样的查询） |
| 按证书身份或私有 CA 校验 | **否**。`/v2/_zot/ext/cosign` 只收公钥（上传根证书返回 400）；证书签的 bundle 只在上传了**叶证书的公钥**之后才算可信；同一 CA 签发、钥匙不同的另一张证书签的 bundle 仍不可信（`results/zottrust2.txt`） | 同左 |
| 上传公钥之前已有的签名 | 不因上传公钥而重新判定。补充实验（`results/followup/zotreval-zot.txt`）：四个制品先用 pub1 签好，再上传 pub1；没有新签名推入的三个制品在上传后 916 秒内一直是 `false`。给 `ext/widgets:0.6.0` 补推一个 pub2（未上传）的签名，10 秒后它原有的 pub1 签名变为 `true`，新的 pub2 签名为 `false`。重启 zot 后，`/v2/` 一应答就查，全部 pub1 签名都是 `true` | 同左（`results/followup/zotreval-zot21.txt`：917 秒内不变，补签与重启后的结果相同） |

按 zot v2.1.23 源码（commit d7915e82，与所测镜像相同，经 Go 模块代理取得）：

- `pkg/extensions/extension_image_trust.go` 的 `EnableImageTrustVerification` 以 2 小时为周期提交全量重判任务：`imagetrust.NewTaskGenerator` 遍历全部仓库，对每个带签名的 manifest 调 `UpdateSignaturesValidity`。调度器对新提交的周期任务立即执行一次，所以启动时跑一次，此后每 2 小时一次。补充实验的 zot 日志（`results/followup/zotreval-*-log.txt`）里，“generating tasks for updating signatures validity”只在启动时（仓库还空）与重启时各出现一次，重启时对两个仓库各执行了一次重判。
- `pkg/meta/parse.go`：推入签名 manifest 时，对它所签的 manifest 调 `UpdateSignaturesValidity`，该 manifest 的全部签名一起重判。这解释了补签之后旧签名变为可信。
- `HandleCosignPublicKeyUpload` 只保存公钥，不触发重判。

所以上传公钥之前已有的签名，要等 zot 下一次启动、下一次 2 小时周期（按源码，没有等到实测），或同一制品推入新签名，才会重新判定。

第一次运行的证据要更正：`results/zottrust-restart.txt`（上传后约 36 分钟仍为 `false`，重启后为 `true`）来自一条没有进分支的手工命令；`results/zottrust2.txt` 里“before restart”已是 `true`，是因为它在那次手工重启之后约 2 分钟才运行，旧签名已在那次重启时重判。两份文件的来历写在分支 README 里。初稿“约 35 分钟内没有重新判定，重启后才判定”漏了 2 小时一次的全量重判与推入新签名时的顺带重判，本节以补充实验与源码为准。

### 5.9 同步是否带走子制品与 referrer

| 方式 | 子项 | referrer |
|---|---|---|
| zot 自带同步（v2.1.23、v2.1.21，轮询） | 带走 | 带走；源是 distribution（只有回退标签）时也带走，落到目标后经 Referrers API 可查；不把源里的回退标签当普通标签复制。16 秒内出现标签 |
| Harbor 复制，拉取（docker-registry 适配器） | 带走 | **不带**：任务只列出 2 个条目（两个标签），日志里没有签名 |
| Harbor 复制，推送到 distribution 3.1.2 | 带走 | 推了（5 个条目，签名 manifest 在目标里按 digest 可取），但**不写回退标签**，按标准的发现方式查不到 |
| Harbor 复制，推送到 zot v2.1.21 | 带走 | 带走，经 Referrers API 可查 |

### 5.10 逐条判定

| 判定标准 | 结果 | 证据 |
|---|---|---|
| 总体设计：镜像到第二个仓库后，顶层 digest 不变 | 满足 | 5.1；16 组对照（每组两个仓库、四个标签）的顶层 digest 全部相同 |
| 总体设计：子制品与签名齐全 | 满足（`matrctl ext mirror` 全部格子、zot 自带同步）；Harbor 自带复制三种里两种不满足，按矩阵判定只影响 Harbor 复制能否列为可选路径 | 5.1、5.9 |
| 总体设计：断网验签通过 | 满足（签名齐全的全部位置） | 5.3；`results/offline-*.txt` |
| RFC 0003：①–③、⑤ 全部通过的仓库进受支持清单 | zot v2.1.21、v2.1.23，Harbor 2.15.5，distribution 3.1.2、2.8.3 全部通过 | 5.1 前五行 |
| RFC 0003：仓库自带同步不通过 ② 的，文档写明只支持 `matrctl ext mirror` | zot 自带同步通过 ②；Harbor 自带复制不通过 ② | 5.1、5.9 |
| RFC 0003：`matrctl ext mirror` 最小形态任一格不通过即为缺陷 | 没有不通过的格子 | 5.1 |
| RFC 0003：④ 不影响清单 | ④ 在所测位置都满足；按标签拉取时取到哪个 chart 不确定，同一仓库多次拉取两种都会出现 | 5.4 |
| RFC 0003：⑥ 只记录 | 识别 v3 bundle；不能按证书身份校验；上传公钥不触发重判 | 5.8 |
| 代码签名用途：sigstore-go 是否拒绝不带这一用途的证书 | 满足，走“不拒绝时由控制器核对”一支：sigstore-go 拒绝明确不含 codeSigning 的 EKU，不拒绝没有 EKU 与 anyExtendedKeyUsage；原型的控制器核对把这两类都拒掉 | 5.7 |
| RFC 0002：纳管集群的用户仓库上两种取法至少一种可用 | 满足（所测五种仓库） | 5.2 |

## 6. 结论

- **签名存放**：取工作假设，“有 Referrers API 就用 API，没有就由客户端维护回退标签；发现时两种都读”。zot 与 Harbor 走 API，distribution 走回退标签，发现代码同一套。把握高。
- **镜像做法**：`matrctl ext mirror`（显式复制 index、全部子项、全部 referrer，按目标能力写回退标签）在全部格子通过，作为受支持路径。zot 自带同步在 v2.1.21、v2.1.23 上通过 ②，可列为可选路径。Harbor 自带复制不通过 ②：拉取模式不带签名，推送到没有 Referrers API 的仓库时签名查不到；按判定标准，文档写明 Harbor 只支持经 `matrctl ext mirror` 镜像。把握高。
- **受支持的目标仓库**：zot v2.1.21 及以上（测了 v2.1.21、v2.1.23）、Harbor 2.15 及以上（只测了 2.15.5）、distribution（测了 3.1.2、2.8.3，经回退标签）。
- **Helm 直接拉取 chart 子项**：按 digest 可行；按标签拉到哪个 chart 不确定，同一仓库多次拉取两种都会出现，不能用。这一条不在控制器的关键路径上，只影响文档。
- **离线验签的时间选项**：hub 上两种信任根用 `WithCurrentTime()`、agent 上公钥型用 `WithNoObserverTimestamps()`，都按 RFC 0003 §4.2、§4.5 的预期工作。
- **代码签名用途**：sigstore-go 只拒绝明确排除了 codeSigning 的证书，控制器要在验签后自己核对“EKU 含 codeSigning”。
- **zot 内置校验**：识别 v3 bundle，只按公钥校验，不能替代控制器的验签，也不能承担按证书身份的判定。上传公钥不触发重判，旧签名的“可信”状态会滞后（最长到下一次 2 小时周期，按源码）。
- 受环境限制的部分：仓库都是明文 HTTP，认证只测了 Harbor 的管理员账号；“断网”是 docker 隔离网络；包很小（层都是 KB 级）。见第 8 节。

## 7. 对设计的影响

只写建议，没有改 RFC 与总体设计。

**总体设计**

| 位置 | 建议 |
|---|---|
| 4.7“基线” | 把“以上在目标仓库与同步工具上的实际行为尚未实测（11.1 第 10 项）”改为结论：验签同时支持 Referrers API 与标签回退已实测；受支持的目标仓库为 zot、Harbor、distribution（版本见 RFC 0003 §4.6）。另补两条控制器的义务：只接受谓词类型为 `https://sigstore.dev/cosign/sign/v1` 的声明作为签名；CA 型信任根下核对签名证书的 EKU 含 codeSigning |
| 4.10 第 1、2 条后的一句 | 改为“已实测（11.1 第 10 项）：经 `matrctl ext mirror` 往返后顶层 digest 不变、签名齐全、断网验签通过” |
| 4.10“内置仓库” | 删去“同步是否完整带走 v3 bundle 与子制品……没有核实”，改为：zot 自带同步在 v2.1.21、v2.1.23 上带走子项与 referrer（含源只有回退标签的情形）；内置校验只按上传的公钥判定，不能按证书身份校验；上传公钥前已有的签名不会立即重新判定，要等 zot 启动时或每 2 小时一次的全量重判（按源码），同一制品有新签名推入时也会顺带重判；平台不依赖它做信任判定。Harbor 一句补“Harbor 自带复制不带签名或签名查不到，只支持经 `matrctl ext mirror` 镜像” |
| 7.5“签名”行 | 状态改为已实测；补一条版本约束：sigstore-go v1.4.0 的 `go.mod` 要求 Go 1.27.0，cosign v3.1.4 要求 Go ≥ 1.27，与仓库的 Go 1.26.1 不合。二选一：仓库升 Go 1.27，或在升级前钉 sigstore-go v1.3.0（要求 Go 1.25.8；按源码对比，两版的 `pkg/verify`、`pkg/bundle`、`pkg/root` 只差在 `pkg/verify/errors.go`（错误类型由值改为指针），本项的全部用例结果相同） |
| 7.5“内置仓库（zot）”行 | 状态改为“v3 bundle 存取与同步已实测；内置校验只按公钥，上传公钥不触发重判” |
| 第 8 节第 8、15 项 | “待验证（11.1 第 10 项）”改为已验证，链接本报告 |
| 11.5 第 3 行 | 第 10 项已结束，“签名存放与同步行为按工作假设写并标为待验证”的部分按本报告回填 |

**RFC 0003**

| 位置 | 建议 |
|---|---|
| 摘要第 2 条 | “签名在仓库间的存取按验证 10 的结论回填”改为结论本身：发布与发现时 Referrers API 与回退标签两种都读写（有 API 就用 API，没有就由客户端维护回退标签）；`matrctl ext mirror` 是受支持的镜像路径，受支持的目标仓库清单见 §4.6 |
| §2 待答问题表 | Q1 的状态“已答；仓库存取待验证 10”改为“已答”；Q4 的状态“候选（验证 10）”改为“已答（验证 10）”，本文一栏指向 §4.6 |
| §3.1 | “hub chart 可被 helm 直接拉取”只在按子项 digest 拉取时成立；按版本标签（指向 index）拉取时 Helm v4.3.2 不报错，但结果不确定，是两个 chart 之一，同一仓库多次拉取两种都会出现。“它是否成立由验证 10 回答”改为这一结论。排障文档只写按 digest 的用法，并写明 Helm 不核对 chart 名与仓库路径 |
| §4.1 标题 | 去掉“仓库存取待验证 10”，改为【细化】 |
| §4.1 | 删去“cosign v3.1.4 的 `sign` 提供 `--tlog-upload=false`”，改为用不含任何服务的 signing config（`cosign signing-config create`）；写明 cosign v3 `sign` 产生的是 DSSE 包着的 in-toto 声明（谓词 `https://sigstore.dev/cosign/sign/v1`），`matrctl ext publish` 产生同样的形状；发布时只带叶证书，不用 `--certificate-chain` |
| §4.2 | (1) 代码签名用途：“sigstore-go 是否检查这一项、怎样检查，并入验证 10”改为结论：sigstore-go 不拒绝没有 EKU 与 anyExtendedKeyUsage 的证书，控制器在验签后核对 EKU 含 codeSigning。(2) `identities[]`：SAN 必须是电子邮件或 URI 型，只有 DNS 型 SAN 的证书 sigstore-go 直接拒绝；主题匹配只能由控制器做；sigstore-go 的 `CertificateIdentity` 要求 issuer 条件，私有 CA 下写匹配空串的正则，或干脆不用它、全部由控制器核对。(3) `certificateAuthorities[]` 必须带中间证书；若要接受 bundle 里的证书链，须显式用 `bundle.AllowCertificateChain()`，这时 bundle 里的中间证书会参与建链，信任仍只锚在根上 |
| §4.4 | “校验什么”加一列：DSSE 声明的谓词类型必须是 `https://sigstore.dev/cosign/sign/v1`，同一把钥匙签的其他声明不算签名 |
| §4.5 | 保持。实测：公钥 `notAfter` 已过时 `WithCurrentTime()` 失败、`WithNoObserverTimestamps()` 通过；CA 型叶证书过期后 `WithCurrentTime()` 失败 |
| §4.6 | 标题去掉“待验证 10”，“工作假设”改为结论。表后“不依赖仓库自带的同步功能是因为 zot 的同步……没有核实”一段改为实测结果（5.9）；末段“按结论回填本节”删去。表的“内置仓库”一行改为实测结果；“镜像”一行补：`matrctl ext mirror` 复制源里的标签时跳过回退标签，按目标能力重新生成。新增受支持清单：zot v2.1.21 及以上、Harbor 2.15 及以上、distribution（回退标签）；仓库自带同步中 zot 的可作为可选路径，Harbor 的只支持 `matrctl ext mirror` |
| §5.1 | 仓库列表来源用标签列表接口发现版本时，只取合乎 §3.8 的版本号，滤掉 `sha256-<十六进制>` 等回退标签；不依赖分页（distribution 2.8.3 不理会 `n`） |
| §14.1 | `mirror` 最小形态没有发现缺陷。原型的做法可直接沿用：复制 index 图、探测目标 Referrers API、复制全部 referrer 及其 referrer |
| §17 验证 10 | 各行的“工作假设”改为结论；代码签名用途一行改为“不检查没有 EKU 与 anyExtendedKeyUsage，控制器自己核对” |
| 附录 A 第 10 条 | 改写 `--tlog-upload=false` 的说法（见 §4.1） |
| 附录 A 第 11、20 条 | 补：sigstore-go v1.4.0 要求 Go 1.27.0 |
| 附录 A 表后“没有核对”一段 | 删去已回答的四项：Harbor 与 distribution 对带 `artifactType` 的 index 与 referrer 的处理；zot 同步是否带走 referrer；sigstore-go 是否检查代码签名用途；Helm 按 digest 拉取 index 子项时是否核对 chart 名与仓库路径（不核对） |

**RFC 0002**

| 位置 | 建议 |
|---|---|
| §7.3 标题与“本地验签” | 标题去掉“取签名的方式待验证 10”，“本地验签”小标题去掉“待验证 10”，“候选”“工作假设”改为结论。两种取法都要实现，这一点已由实测确认：distribution 只能走回退标签，zot 与 Harbor 只走 API。取不到签名时 `SignatureUnavailable` 的情形在实测里出现在经 Harbor 复制的内容上，可写进排障文档。agent 的验签同样要核对谓词类型与 EKU（与 RFC 0003 §4.2、§4.4 用同一个 Go 包） |
| §17 验证 10 | 表中两行改为结论；追加的“两种取法至少一种可用”在所测五种仓库上满足 |

## 8. 局限与没有覆盖的部分

- 仓库都是明文 HTTP，没有测 TLS、mTLS、私有 CA 签发的仓库证书；zot 与 distribution 没有开认证，Harbor 只用了管理员账号，没有测机器人账号与按项目的权限。
- 版本只测了 zot v2.1.21、v2.1.23，Harbor 2.15.5（没有测 2.16.0），distribution 3.1.2（Docker 官方镜像，与 ghcr.io 上项目自己的镜像 digest 不同）与 2.8.3。
- Harbor 自带复制只测了 docker-registry 适配器的拉取与推送，没有测 Harbor 到 Harbor 的复制，也没有测按事件触发的复制。
- zot 自带同步只测了轮询模式，没有测按需（`onDemand`）模式、带认证的源、以 Harbor 为源。
- zot 内置校验每 2 小时一次的全量重判只按 v2.1.23 源码，没有等到实测（补充实验每个版本观察约 15 分钟，再重启）；v2.1.21 没有读源码，它在 15 分钟、补签与重启下的行为与 v2.1.23 相同是实测结果。
- 包很小（每层 KB 级），没有测大层、断点续传、并发与耗时；也没有测仓库垃圾回收是否会删掉 referrer（zot 默认 GC 延迟 1 小时，观察窗口内没有触发）。
- “断网”是 docker 隔离网络，不是物理隔离的环境。
- 没有测无密钥签名（Fulcio、Rekor）与 RFC 3161 时间戳，它们在 1.0 范围外。
- Helm 只用命令行拉取，没有测 `helm install oci://…`，也没有测控制器经 SDK 从内存加载 chart（RFC 0003 §3.1 的关键路径，属扩展框架后端的实现）。
- Helm 按标签拉取的重复实验只在 zot v2.1.23、v2.1.21 与 distribution 3.1.2、2.8.3 上做了（各 20 次 pull、20 次 show），Harbor 与 zot 同步目标上只拉过一次。
- 没有测 agent 侧的完整链路（`matr-trust` Secret、`matr-installer`），只测了它要用的验签函数与时间选项。
- 原型的公钥型信任根用“逐把钥匙尝试”，没有利用 bundle 里的钥匙提示；钥匙多时的开销没有测。

## 9. 复现方法

在验证服务器上（工作目录记为 `$WORK`，默认 `~/validations/v10`，分支里的 `spikes/10-oci-signing/` 同步到 `$WORK/src/spike`）：

```bash
export GOPROXY=https://goproxy.cn,direct GOWORK=off GOFLAGS=-mod=mod CGO_ENABLED=0
# 工具
GOBIN=$WORK/bin go install github.com/sigstore/cosign/v3/cmd/cosign@v3.1.4      # 会自动取 go1.27 工具链
GOBIN=$WORK/helm432 go install helm.sh/helm/v4/cmd/helm@v4.3.2
cd $WORK/src/spike
GOTOOLCHAIN=go1.27.4 go build -o $WORK/bin/ocisign ./cmd/ocisign                 # sigstore-go v1.4.0
GOTOOLCHAIN=local go build -modfile go.sg130.mod -o $WORK/bin/ocisign-sg130 ./cmd/ocisign   # v1.3.0
# 镜像与仓库（Harbor online installer 先按发布页的 sha256 核对后解到 $WORK/dl/harbor/）
lab/pull.sh
lab/up-registries.sh
lab/harbor.sh up
# 全部阶段，约 50 分钟
lab/matrix.sh setup publish direct offsign mirror sync harbor eku attest zottrust zottrust2 helm offline
python3 -I lab/summarize.py $WORK/out/matrix
# 清理
lab/harbor.sh down
docker rm -f $(docker ps -aq --filter name=v10-)
docker network rm v10-net v10-offline
```

`docker compose` 用工作目录里的独立二进制（`$WORK/bin/docker-compose`）。`zottrust2` 会重启源 zot。

上面一条命令按列出的先后跑全部阶段；第一次运行实际分几次调用，先后是 `setup publish direct offsign mirror sync harbor eku zottrust helm offline attest`，之后两条手工命令（出网探测；查询、重启源 zot、再查询），最后 `zottrust2`。所以 `results/zottrust2.txt` 的“before restart”一行是 `true`，按上面的命令连续运行会得到 `false`（分支 README 有说明）。“上传公钥之后旧签名多久不重新判定”与出网探测按下面的补充实验复现：

```bash
lab/followup.sh up
lab/followup.sh zotreval &        # 上传 pub1 后观察 15 分钟，其间给 ext/widgets:0.6.0 补推一个 pub2 签名，最后重启 zot
lab/followup.sh helmrepeat egress # Helm 按标签各拉 20 次、show 20 次；出网探测
wait
lab/followup.sh down
```
