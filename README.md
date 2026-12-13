# MatrSpace

MatrSpace 是一个微内核、声明式、可完全自托管的 Kubernetes 全生命周期平台：从集群的创建、纳管、升级、治理，到其上的租户、应用、可观测与 AI 工作负载，全部通过同一套 Kubernetes 风格 API 管理。控制台、kubectl、GitOps 与 AI Agent 是平权的客户端。全部自有代码以 Apache-2.0 开源。

> **状态：首个预览版 [v0.3.0-alpha.1](https://github.com/Matr-Space/matrspace/releases/tag/v0.3.0-alpha.1)（2026-12-10，只有 x86_64）。** 单集群模式的 hub 可以用离线包一键部署：本地账号登录、网关的两条代理路径（受限 impersonation 与集群断言）、企业空间与项目、控制台的资源浏览。它是阶段一（v0.3）之前的预发布，范围、与设计的出入和跟进项见[发行说明](docs/releases/v0.3.0-alpha.1.md)与[决定记录](docs/validations/decisions-2026-12-10.md)。总体设计 v0.2 已评审至修订 7（修订 8 记首个预览版的代定决定 R-1–R-8 与负责人 2026-12-10 公开发布的决定，没有经评审）；四份 RFC 已于 2026-12-06 定稿（负责人授权编排者代评审）。尚未实现的地方，代码里以 `TODO(RFC 000N §x)` 标出依据。

## 一键部署（x86_64）

从 [Release 页面](https://github.com/Matr-Space/matrspace/releases/tag/v0.3.0-alpha.1)下载离线包与 `SHA256SUMS`，在一台全新的 Ubuntu 24.04、Rocky Linux 9、AlmaLinux 9（本版没有实测）或 Debian 13 主机上（≥ 2 核、≥ 4 GiB 内存）：

```sh
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf matrspace-v0.3.0-alpha.1-linux-amd64.tar.gz
cd matrspace-v0.3.0-alpha.1-linux-amd64
sudo ./install.sh
```

全程不联网，装完打印控制台地址（默认 `https://<主机地址>:30443/console/`）与管理员口令所在的文件。离线包由 `make release-fetch` 与 `make release RELEASE_VERSION=v0.3.0-alpha.1` 构建（`hack/release/`），参数与卸载见离线包里的 `README.md` 与 [`docs/releases/v0.3.0-alpha.1.md`](docs/releases/v0.3.0-alpha.1.md)。项目官网在 <https://matr-space.github.io/matrspace/>，源码在 [`website/`](website/README.md)，也随离线包的 `docs/` 一起交付。

## 文档

| 文档 | 内容 |
|---|---|
| [总体设计](docs/design/00-overall-design.md) | 定位、总体架构、核心子系统、领域模型、工程组织、路线图 |
| [调研记录](docs/design/research/README.md) | 上游选型的核实记录 |
| [评审记录](docs/design/review/v0.2-review.md) | 总体设计 v0.2 的评审 |
| [RFC 0001](docs/rfcs/0001-api-identity-authz.md) | API、身份与授权模型 |
| [RFC 0002](docs/rfcs/0002-agent-tunnel-delivery.md) | agent、隧道与下发 |
| [RFC 0003](docs/rfcs/0003-extension-contract.md) | 扩展契约 |
| [RFC 0004](docs/rfcs/0004-host-provider-cluster-lifecycle.md) | 已有主机 provider 与集群生命周期 |
| [RFC 索引](docs/rfcs/README.md) | 四份 RFC 的状态与跨 RFC 的裁定 |
| [发行说明 v0.3.0-alpha.1](docs/releases/v0.3.0-alpha.1.md) | 首个预览版：发行物、安装、能力、不含的内容、已知限制 |
| [决定记录 2026-12-10](docs/validations/decisions-2026-12-10.md) | 首个可部署预览版的决定 R-1–R-8（负责人授权编排者代定）与负责人公开发布的决定、验证与跟进项 |
| [验证索引](docs/validations/README.md) | 限时验证与补测的报告、决定记录 |
| [RFC 定稿评审记录](docs/validations/review-2026-12-06.md) | 四份 RFC 的定稿评审（2026-12-06，负责人授权编排者代评审）与定稿后的跟进项 |

术语（hub、成员集群、网关、agent、通道等）以总体设计文首的“术语”表为准。

## 目录结构

按总体设计 10.1。每个目录里的 `doc.go` 或 `README.md` 写明用途与对应的设计章节。

```
MatrSpace/
├── api/                        平台 API 类型，只有内核六组（独立 Go module：matrspace.com/matrspace/api）
├── cmd/
│   ├── matr-apiserver/         网关：hub 的唯一入口
│   ├── matr-controller-manager/  hub 上的控制器
│   ├── matr-agent/             成员集群里的 agent
│   ├── matr-hostagent/         自建集群每台主机上的主机 agent
│   └── matrctl/                命令行：hub 引导、备份恢复、离线包、登录等
├── internal/
│   ├── gateway/                过滤器链、代理、查询、审计、MCP
│   ├── authserver/             内嵌授权服务器、会话、断言签发
│   ├── controllers/            iam、tenant、cluster、registration、extension、delivery、ops、crds
│   ├── agent/                  拉取与应用、租户同步、查询、impersonation
│   ├── tunnel/                 拨号接口与实现（单集群模式的本地实现在 tunnel/local）
│   ├── assertion/              网关与 agent 共用的集群断言契约（头名、声明集、受众、rth）
│   └── hostops/                主机执行库：预检、离线制品安装、kubeadm 操作
├── providers/host/             已有主机的 Cluster API provider（API 类型在 providers/host/api/，CRD 在 providers/host/config/crd/bases/）
├── console/                    控制台：pnpm workspace（shell、sdk、ui、内置模块）
├── extensions/                 一方扩展
├── charts/                     内核 Helm chart
├── config/                     kustomize 清单；crd/bases/（内核 CRD）由 make generate 生成
├── test/e2e/                   kind 多集群端到端测试
├── hack/                       构建脚本、许可头样板、工具说明；release/ 是离线包与一键部署脚本
├── mk/                         根 Makefile 包含的各子系统目标（mk/<名>.mk，约定见 hack/README.md）
├── website/                    项目官网（静态站点）
├── docs/                       设计文档与 RFC
└── bin/                        项目本地工具与构建产物（不提交）
```

## 前置条件

| 工具 | 版本 | 用途 |
|---|---|---|
| Go | 1.27.x（开发与 CI 用 go1.27.5；go 指令按依赖的最高要求写，现为 1.27.3；决定 C-3） | 构建与测试 |
| GNU Make | 3.81 及以上（macOS 自带的 3.81 即可） | 构建入口 |
| golangci-lint | v2.15.0（须用 Go 1.27 构建的版本，否则检查不了 go 1.27 的 module），用本机已安装的 | `make lint` |
| Node.js、pnpm | Node 24、pnpm 11 | 控制台 |
| Helm | 4.x | `make helm-lint`、`make deploy-dev` |
| kubectl、Docker | 当前版本 | kind 本地集群、`make images` |

controller-gen、setup-envtest、kind、kustomize 不需要预先安装：`make tools` 按钉定的版本装到项目内的 `bin/`，不动全局环境。版本与说明见 [hack/README.md](hack/README.md)。

## Go module 与网络

- 根 module 是 `matrspace.com/matrspace`，API 类型是独立 module `matrspace.com/matrspace/api`（目录 `api/`）。这两个路径眼下不能从网络解析（总体设计第 6 节约定、13.2 第 2 项）；原定商标检索完成前不对外发布，2026-12-10 随仓库公开已对外可见。仓库原定在正式商标检索（决定 G-4）完成前保持私有（决定 G-5，见[决定记录](docs/validations/decisions-2026-11-15.md)）；负责人 2026-12-10 决定现在公开发布（[决定记录 2026-12-10](docs/validations/decisions-2026-12-10.md) R-7 的补记），商标检索照旧要做。根 `go.mod` 用 `replace matrspace.com/matrspace/api => ./api` 引用本地的 api module；`go.work` 供编辑器与 gopls 使用。
- 为了不让 module 路径被拿去做代理或校验和查询，Makefile 统一 export 以下变量。在命令行直接运行 go 命令时也要带上：

  ```sh
  GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com GONOPROXY=matrspace.com GOFLAGS=-mod=mod GOWORK=off GOTOOLCHAIN=local go build ./...
  ```

- 工作区模式不接受 `-mod=mod`，所以 make 里的 go 命令都带 `GOWORK=off`，根 module 与 api module 分别运行。
- `GOTOOLCHAIN=local`：依赖要求更高的 Go 版本时直接报错，不静默下载另一个工具链。
- 不要对 `matrspace.com/...` 执行 `go get`，不要对本仓库执行 `go get -u` 与 `go list -m -u`，不要用 `go env -w` 修改全局配置。
- `GONOPROXY` 等于直连 `matrspace.com`：一处无法解析的导入就会把域名与 module 路径发到网络上。`make verify-imports` 先在 `-mod=readonly` 下检查，CI 全程用 `-mod=readonly`（详见 [hack/README.md](hack/README.md)）。IDE 要配同样的变量，见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 常用 make 目标

运行 `make help` 列出全部目标。

| 目标 | 作用 |
|---|---|
| `make tools` | 安装 controller-gen、setup-envtest、kind、kustomize 到 `bin/`，并打印版本 |
| `make generate` | 用 controller-gen 生成 deepcopy、CRD（内核 → `config/crd/bases/`，已有主机 provider → `providers/host/config/crd/bases/`）与控制器的 RBAC（`config/rbac/`，controller-manager 的规则另复制到 `charts/matrspace/files/`） |
| `make fmt` / `make vet` / `make lint` | 格式化（就地改写）、静态检查、golangci-lint（根 module 与 api module；vet 与 lint 另对带 `e2e` 标签的 `test/e2e` 运行一次） |
| `make envtest` | 下载 envtest 所需的 kube-apiserver 与 etcd 到 `bin/k8s/`（需要网络，只需一次） |
| `make test` | 运行根 module 与 api module 的测试；envtest 资产只取本地已下载的，找不到时打印警告并跳过 envtest 测试（设 `MATR_REQUIRE_ENVTEST=1` 时失败，CI 这样设） |
| `make build` | 构建 `matr-apiserver`、`matr-controller-manager`、`matr-agent`、`matr-hostagent`、`matrctl`，以及主机 provider `matr-host-provider`（`providers/host/cmd/manager`）到 `bin/`，带 `-trimpath`；版本、提交与构建时间注入 `internal/version`（`VERSION`、`GIT_COMMIT`、`SOURCE_DATE_EPOCH` 可覆盖） |
| `make build-linux` | 交叉编译 linux 二进制到 `bin/linux_<架构>/`（供 `make images`） |
| `make test-e2e` | 对 `make kind-up` 拉起的三个 kind 集群运行冒烟测试（`go test -tags e2e ./test/e2e/...`） |
| `make tidy` | 先 `make verify-imports`，再对 api module 与根 module 执行 `go mod tidy` |
| `make console-install` / `console-build` / `console-test` / `console-lint` / `console-typecheck` | 控制台的安装、构建、测试、检查（先进入 `console/` 再运行 `pnpm ...`，corepack 才会按 `console/package.json` 的 `packageManager` 选 pnpm 版本） |
| `make console-dev` | 控制台 dev server（页面在 `/console/`），网关路径代理到 `MATR_DEV_HUB`（默认 kind 的 hub），信任开发 CA |
| `make kind-up` / `make kind-down` | 用 kind 拉起或删除本地开发集群（`hack/kind-up.sh`、`hack/kind-down.sh`） |
| `make dev` | 一条命令拉起本地开发环境（总体设计 10.2）：`kind-up`、`dev-pki`、`console-build`、`images`、`kind-load`、`install-crds`、`deploy-dev`。前后端热更新见 Makefile 的 TODO；不进容器的快速回路用 `run-apiserver`、`run-controller-manager` 加 `console-dev` |
| `make dev-pki` / `images` / `kind-load` / `install-crds` / `install-provider-crds` / `deploy-dev` | `make dev` 的各步：开发 CA 与网关证书（`hack/devpki`）、开发镜像（`hack/images/Dockerfile`）、装进 kind、装内核 CRD、只在需要自建集群时装集群生命周期系统扩展的 CRD、装两个 chart 并滚动重启 |
| `make run-apiserver` / `run-controller-manager` | 在本机运行网关或控制器管理器，用 `--kubeconfig hack/.kube/matr-hub.kubeconfig --zap-devel` 连 kind 的 hub |
| `make helm-lint` | 对 `charts/` 下每个 chart 用 `ci/minimal-values.yaml` 执行 `helm lint`（默认取值按设计渲染失败） |
| `make verify-charts` | 断言每个 chart 的默认取值渲染失败；用 `ci/*.yaml` 执行 `helm lint --strict` 与 `helm template`，并检查不含 CRD（`hack/verify-charts.sh`）；可观测扩展的两个 chart 另跑专项检查 `make verify-observability-charts`（没有绕过网关的入口、组件 chart 契约，`hack/verify-observability-charts.sh`） |
| `make verify-boilerplate` | 检查 Go、shell、Makefile 与 `mk/*.mk`、Dockerfile、workflow、Helm 模板与控制台源码的许可头，以及四个 chart 与 `console/packages/{sdk,ui}` 里的 `LICENSE` 副本（`hack/verify-boilerplate.sh`） |
| `make verify-imports` | 在 `-mod=readonly` 下列出全部依赖，确认没有无法解析的导入（不联网查询本项目的 module 路径） |
| `make verify-fmt` / `verify-scripts` / `verify-identity-headers` / `verify-binaries` / `verify-gomod` | gofmt 只检查不改写；脚本 `bash -n`；身份类请求头的字面量只在允许的包里；二进制带 `-trimpath`、不含本机路径、不是测试时间构建（`hack/verify-binaries.sh`）；go 命令没有改写 `go.mod` 与 `go.sum` |
| `make test-race` / `test-race-tunnel` | 以 `-race` 运行 `RACE_PKGS` 登记的包（本地隧道、requestid、身份缓存、长连接、mirror、主机 agent、可观测等）/ 以 `-race -count=3` 运行隧道的全部测试（remotedialer 包装层的竞争回归用例，`mk/tunnel.mk`），都是 `ci-go` 的步骤 |
| `make test-fuzz` / `test-fuzz-long` / `verify-fuzz-targets` | 每个 PR 的模糊测试冒烟，`FUZZ_TARGETS` 每个目标跑 `FUZZ_TIME`（默认 10s）/ 给夜间任务的长跑（还没有任务调用），另加 `FUZZ_LONG_TARGETS`，每个跑 `FUZZ_LONG_TIME`（默认 2m）/ 每个 `func FuzzXxx` 都已登记、登记的都存在（`mk/race-fuzz.mk`，约定见 [hack/README.md](hack/README.md)） |
| `make verify-agent-identities` / `verify-helm-sdk` / `test-components` | 成员集群内身份划分的静态门禁（`matr-installer` 的字面量只在允许的包里，处理请求的模块不依赖组件应用器，`hack/verify-agent-identities.sh`）/ 以本仓库的依赖版本编译并 vet Helm 4 SDK / 只跑组件引擎的单元测试与 envtest（`mk/components.mk`） |
| `make verify-remotedialer-fork` | 核对 `third_party/remotedialer` 只在声明的文件上偏离上游 v0.6.2，并以 `-race` 跑它的测试（`mk/tunnel.mk`） |
| `make deploy-observability-dev` / `undeploy-observability-dev` / `test-e2e-observability` | 在 kind 上部署或卸载可观测扩展（hub 侧后端与各集群的 vmagent，先 `make kind-up`）/ 可观测扩展的 kind e2e（夜间任务调用，`mk/observability.mk`） |
| `make verify-testtime` | 带构建标签 `matrtesttime` 对 `internal/timescale`（e2e 用的协议时长压缩，生产构建里没有）运行导入检查、vet、lint 与 test，并检查该构建约束只出现在这个包里（`mk/testtime.mk`） |
| `make ci-go` / `ci-console` / `ci-helm` | CI 三个 job 各调用一个，检查清单只在 Makefile 里维护一份（`mk/*.mk` 用 `GO_VERIFY_STEPS +=` 追加到 `ci-go`） |
| `make verify` | 依次运行 `ci-go`、`ci-console`、`ci-helm`，与 CI 一致 |
| `make release-fetch` / `make release` / `make website` | 取齐离线包的上游制品（校验和双重核对，镜像按 digest，可设 `UPSTREAM_FILE_MIRROR`、`UPSTREAM_IMAGE_MIRROR` 经镜像站搬运）/ 构建 x86_64 离线包与官网包到 `bin/release/out/`（`RELEASE_VERSION`）/ 只构建官网 |
| `make clean` / `make clean-tools` | 删除构建产物与覆盖率文件 / 删除整个 `bin/` |

## 参与贡献

见 [CONTRIBUTING.md](CONTRIBUTING.md)。贡献采用 DCO，重大设计变更先写 RFC。安全问题请按 [SECURITY.md](SECURITY.md) 私下报告，不要公开提 issue。

## 许可

[Apache License 2.0](LICENSE)。
