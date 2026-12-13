# hack

构建与开发用的脚本、许可头样板，以及项目本地工具（`bin/`）的说明。

## 文件

| 文件 | 用途 |
|---|---|
| `boilerplate.go.txt` | 许可头（Apache-2.0 短头）的样板。Go 源文件以它开头、后接一个空行；`make generate` 经 controller-gen 的 `headerFile` 把它写进生成文件；`make lint` 的 goheader 检查它。其余类型的文件用同一段正文，套各自的注释形式（见 `verify-boilerplate.sh`） |
| `kind-up.sh`、`kind-down.sh` | 拉起与删除本地开发用的三个 kind 集群 `matr-hub`、`matr-member-1`、`matr-member-2`（总体设计 10.2），由 `make kind-up`、`make kind-down` 调用。Makefile 以环境变量 `KIND`（`bin/kind`）与 `KUBECTL` 传入命令路径。kind 配置在 `test/e2e/kind/`，kubeconfig 写到 `hack/.kube/<集群名>.kubeconfig`（已在 `.gitignore`），不改 `~/.kube/config`。容器运行时不可用时打印提示后退出。建完集群后等 kube-system 的 kube-proxy 与 CoreDNS 就绪（`kind create cluster --wait` 只等节点 Ready），没就绪时报错退出。可以重复执行 |
| `lib/kind.sh` | 上面两个脚本共用的定义：集群清单、预建的命名空间、运行时与命令检查。Linux 宿主机上另检查 `fs.inotify.max_user_instances` 不低于 512（Ubuntu 默认 128，第三个集群的 kube-proxy 会因 too many open files 反复重启），不够时打印 `sysctl` 调整方法并退出；`MATR_KIND_SKIP_INOTIFY_CHECK=1` 跳过。macOS 上不检查 |
| `verify-boilerplate.sh` | `make verify-boilerplate`（`make ci-go` 的一步）调用。按文件类型检查许可头：`.go`（`/* */`，许可头之前只允许构建约束与空行）；`.sh`、`Makefile`、`mk/*.mk`、`Dockerfile`、`.golangci.yml`、`.github/workflows/*.yaml`（`#`，允许 shebang）；控制台的 TS、JS、CSS（`/* */`）与 HTML（`<!-- -->`，允许 `<!doctype html>`）；Helm 模板（`{{- /* */ -}}`，不进渲染结果）。年份不限。另检查 `charts/` 下四个 chart（`matrspace`、`matr-agent`、`observability`、`observability-cluster`）与 `console/packages/{sdk,ui}` 里的 `LICENSE` 与根目录逐字相同。不依赖 Go 工具链 |
| `verify-charts.sh` | `make verify-charts` 调用。对 `charts/` 下每个 chart：断言默认取值渲染失败（镜像仓库地址与网关证书必须显式给出）；用 `ci/*.yaml` 的各组取值（至少有 `ci/minimal-values.yaml`）执行 `helm lint --strict` 与 `helm template`（输出到临时目录，设 `MATR_CHART_OUT_DIR` 可保留）；检查没有 `crds/` 目录、渲染结果里没有 CRD（总体设计 4.6） |
| `verify-observability-charts.sh` | `make verify-observability-charts`（`mk/observability.mk`，挂在 `make verify-charts` 上，随 `make ci-helm` 跑）调用。可观测扩展两个 chart 在 `verify-charts.sh` 的通用检查之外的专项检查：静态的 `LICENSE` 副本、appVersion 与镜像 tag 一致、`values.yaml` 里没有平台注入的 `matrspace` 与 `global`、模板不用 `lookup`；多组取值、两侧命名空间的渲染结果逐个对象核对没有绕过网关的入口（对象种类白名单、只有显式的 ClusterIP、没有主机网络与 hostPath、restricted 安全上下文、镜像按 digest、默认拒绝的 NetworkPolicy 与 hub 侧唯一放行网关到后端、RBAC 逐字相同）与组件 chart 契约；错误的取值被模板自己拒绝；Pod 模板逐次渲染相同。结构检查用 Helm 自己做（临时目录里生成一个只含检查模板的 chart，用 `fromYaml` 核对），只依赖 helm 与 POSIX 工具；两份故意违规的清单证明检查不是空转。`MATR_CHART_OUT_DIR` 可保留渲染结果 |
| `verify-agent-identities.sh` | `make verify-agent-identities`（`mk/components.mk`，`make ci-go` 的一步）调用。成员集群内身份划分的静态门禁（RFC 0002 §7.1）：应用组件的身份 `matr-installer`（集群上是 cluster-admin）的名字字面量只能出现在 `internal/agent/component`、`internal/agent/install` 与 `internal/rbac/names`（不查 `_test.go`）；处理用户请求的模块（agent 的 query、impersonation、endpoint，以及网关与授权服务器）的传递依赖（`go list -deps`，不含测试）里没有能以调用方的 `rest.Config` 写集群的 `internal/agent/component` 与 `internal/delivery/helmx`。第二条要 Go 工具链 |
| `verify-binaries.sh` | `make verify-binaries`（`make ci-go` 的一步）与发行流水线（`hack/release/build.sh` 构建镜像之后，此时 `bin/linux_amd64/` 里正是装进镜像与离线包的二进制）调用：`hack/verify-binaries.sh <目录> <二进制名> ...`。逐个检查：带 `-trimpath`（`go version -m`）；不含本机的项目路径与主目录；不是测试时间构建，即构建信息的 `-tags` 里没有 `matrtesttime`、符号表里没有 `timescale.testScale`（见下文“测试时间构建”）。报告全部问题后以非零状态退出。`internal/timescale` 的测试用探针程序真实构建五种二进制核对它的判定 |
| `verify-identity-headers.sh` | `make verify-identity-headers` 调用。身份类请求头（`Impersonate-User/Group/Uid/Extra-*`、`X-Remote-*`）的字符串字面量只能出现在 `internal/gateway/filters`、`internal/gateway/hubproxy`、`internal/agent/impersonation` 里（RFC 0001 §5.1 第 3 点）；标识符一侧由 `.golangci.yml` 的 forbidigo 检查 |
| `devpki/` | `make dev-pki` 运行的小 Go 程序（只用 `crypto/x509`）：生成开发 CA 与网关证书到 `hack/.pki/`（已在 `.gitignore`），已有 CA 时复用；SAN 含 `127.0.0.1`、`::1`、`localhost`、hub 节点在 kind 网络里的地址与 `matr-apiserver.matr-platform.svc`。开发环境同样走 TLS |
| `tools/gen-rbac/` | `make generate` 运行的小 Go 程序（经 `mk/rbac.mk` 的 `generate-rbac`）：把 `internal/rbac/ceiling` 里的规则表写成内核 chart 的副本——`templates/generated/_ceiling.tpl`（助手 `matrspace.nonSensitiveRead`）、`files/hub-console-ceiling-rules.yaml`（hub console 上限的平台组规则，不含身份状态）、`files/tenant-ceiling-rules.yaml`（租户上限 `matr:agent:tenant-ceiling:builtin`）。`templates/generated/` 只放它的产物，不再生成的旧文件会被删掉；`make verify-generate` 比对这两个目录 |
| `lab/` | 验证服务器上的 libvirt 虚拟机实验室（总体设计 7.2 的一级系统、10.2 的装机矩阵 e2e、11.1 第 1 项）：`lab.sh` 在本机拼命令，经 ssh 把 `remote.sh` 交给服务器执行；下载并核对 Ubuntu 24.04、Rocky 9、Debian 13 的云镜像，建 NAT 与隔离两个网络，用后备文件方式建虚拟机、打快照、经服务器跳板登录。服务器的地址与用户名从环境变量 `MATR_LAB_SSH`、`MATR_LAB_KEY` 读取，不写进仓库。用法见 [lab/README.md](lab/README.md) |
| `images/Dockerfile` | `make images` 用的开发镜像：只 `COPY` 宿主机上交叉编译好的二进制（与 `matr-apiserver` 的控制台构建产物），容器里不编译、不跑 `go mod download`。基础镜像是按 digest 钉死的 distroless static nonroot（uid 65532，与 chart 的 securityContext 一致），digest 于 2026-11-15 查得。访问不了 gcr.io 时用 `make images BASE_IMAGE_MIRROR=<镜像站上对应 gcr.io 的前缀>`（例如 `gcr.m.daocloud.io`）：只换仓库地址，tag 与 digest 不变，docker 按 digest 校验 |

脚本兼容 macOS 自带的 bash 3.2：不用关联数组与 `mapfile`，`set -u` 下不展开空数组。

## bin/ 下的工具

`make tools` 用 `GOBIN=<项目>/bin go install <模块>@<版本>` 安装下表的工具，不动全局环境（不用 `go env -w`、`npm -g`、brew）。每个工具装成 `bin/<名>-<版本>`，再由 `bin/<名>` 这个符号链接指向它；Makefile 里的版本变了，下次运行相关目标时会自动重装。`bin/` 已在 `.gitignore` 里。

| 工具 | 版本 | 模块 | 用途 | 查看版本 |
|---|---|---|---|---|
| controller-gen | v0.23.0 | `sigs.k8s.io/controller-tools/cmd/controller-gen` | 生成 deepcopy 与 CRD（`make generate`） | `bin/controller-gen --version` |
| setup-envtest | v0.25.2 | `sigs.k8s.io/controller-runtime/tools/setup-envtest` | 下载与定位 envtest 用的 kube-apiserver、etcd（`make envtest`、`make test`） | `bin/setup-envtest version` |
| kind | v0.33.0 | `sigs.k8s.io/kind` | 本地开发集群（`make kind-up`、`make kind-down`） | `bin/kind version` |
| kustomize | v5.8.3 | `sigs.k8s.io/kustomize/kustomize/v5` | 渲染 `config/` 下的清单 | `bin/kustomize version` |

- 上表四个工具都用本机的 Go 1.27.5 构建（决定 C-3）。
- 本机的 Go 低于 go 指令（现为 1.27.3）时，`GOTOOLCHAIN=local` 会直接报错。系统自带的 Go 不便升级时，可以把 Go 官方工具链 module 取到 module 缓存（`GOTOOLCHAIN=go1.27.5 go version`，经 `GOPROXY` 取得并按校验和数据库核对），再把 `$(GOTOOLCHAIN=go1.27.5 go env GOROOT)/bin` 放到 `PATH` 最前面。
- envtest 资产：`make envtest` 把 Kubernetes `ENVTEST_K8S_VERSION`（默认 1.37，对应 k8s.io/* v0.37）的 kube-apiserver 与 etcd 下载到 `bin/k8s/`，需要网络，只需一次。`make test` 只查找已下载的资产（`setup-envtest use -i`，不联网），找到时设置 `KUBEBUILDER_ASSETS`，找不到时打印一行警告，envtest 测试跳过。
- 升级某个工具：改 Makefile 里对应的 `*_VERSION`，再运行 `make tools`，并同步更新本表。

- 上表四个工具与 `go install` 的其余用途都带 `-trimpath` 构建。

以下命令不装到 `bin/`，用本机已有的（CI 里 golangci-lint 与 Helm 从上游下载发布包，对照 `ci.yaml` 里钉住的 sha256 校验后放进 `bin/`）：

| 命令 | 本机版本 | 用途 | Makefile 变量 |
|---|---|---|---|
| golangci-lint | 2.15.0（须由 Go 1.27 构建；v2.12.2 的发布包由 go1.26.2 构建，检查不了 go 1.27 的 module） | `make lint`，配置在根目录 `.golangci.yml`（v2 格式；含 forbidigo 与 depguard 两条门禁） | `GOLANGCI_LINT` |
| pnpm | 11.17.0 | `make console-*`；`console/package.json` 的 `packageManager` 带完整性哈希 | `PNPM` |
| helm | 4.2.3 | `make helm-lint`、`make verify-charts`、`make deploy-dev` | `HELM` |
| kubectl | 本机已有 | kind 脚本、`make install-crds`、`make deploy-dev` | `KUBECTL` |
| docker | 本机已有 | kind 的节点、`make images` | `DOCKER` |

## 构建参数

- `go build` 一律带 `-trimpath`（`GO_BUILD_FLAGS`）：二进制里不带本机的项目路径与 module 缓存路径（其中有本机用户名），构建也才可复现（总体设计 4.10、10.2）。`make verify-binaries`（`hack/verify-binaries.sh`）用 `go version -m` 核对，并检查二进制里没有项目路径与主目录；默认检查 `bin/`，发行流水线在 `make images` 之后以 `VERIFY_BINARIES_DIR=bin/linux_amd64` 检查交叉编译的二进制（`images` 依赖 `build-linux`，会重新构建一遍，镜像与离线包取的是这一遍）。
- 构建时间（`BUILD_DATE`）优先取 `SOURCE_DATE_EPOCH`（CI 取提交时间），兼容 GNU 与 BSD 的 `date`。
- 版本信息只经 `-X matrspace.com/matrspace/internal/version.<名>=<值>` 注入，main 包里没有版本变量。

## 测试时间构建（`internal/timescale`，构建标签 `matrtesttime`）

证书有效期等协议时长按天计（RFC 0002 §4.4），kind e2e 里走不完。用到它们的代码经 `timescale.Scale` 取值：生产构建原样返回；带构建标签 `matrtesttime` 的测试构建（只用于 e2e 镜像）除以压缩系数，默认 4320（30 天的有效期压到 10 分钟），可由环境变量 `MATR_TEST_TIME_SCALE` 覆盖，结果不低于 1 秒。用法与哪些时长该经过它，见 `internal/timescale` 的包文档。

- 压缩的代码只在带标签的文件里，生产构建里没有。带这个构建约束的源文件只能在 `internal/timescale/` 里。
- 默认的 `vet`、`lint`、`test` 不带这个标签；`make verify-testtime`（`mk/testtime.mk`，`make ci-go` 的最后一步）带标签对 `internal/timescale` 运行导入检查、vet、lint 与 test，并检查上一条。
- 发行物不得是测试构建：`make verify-binaries` 查构建信息的 `-tags`（不论标签来自命令行还是 `GOFLAGS`）与符号 `timescale.testScale`。发行构建用 `-ldflags "-s -w"` 去掉了符号表，以构建信息为准。

## mk/：子系统的 make 目标

根 `Makefile` 在末尾以 `-include $(sort $(wildcard mk/*.mk))` 按文件名顺序读入 `mk/` 下的文件。v0.3.0 起 `Makefile` 与 `.github/workflows/ci.yaml` 只由批次 0 与批次 4 的整合项修改（计划 v0.3.0 §2.7），其间各工作项把自己的目标放进 `mk/<子系统>.mk`。示例见 `mk/testtime.mk`。

- 文件以 `#` 形式的许可头开头（`make verify-boilerplate` 检查 `*.mk`）。
- 包含放在 `Makefile` 最后，所以 mk 文件可以直接用那里的全部变量（`GO`、`LOCALBIN`、`ROOT_DIR`、`GOLANGCI_LINT` 等）与 `go-install-tool`；不要在 mk 文件里重新定义它们，也不要给 `Makefile` 里已有的目标再写配方（GNU Make 会以后一份覆盖并告警）。
- 变量与目标名带子系统前缀，免得与其他 mk 文件冲突；新目标写 `.PHONY`。
- 目标后的 `## 说明` 出现在 `make help` 里；在第一个目标之前写一行 `##@ <分组名>`，否则会归到 `Makefile` 的最后一组下。
- 要进 `make ci-go` 的检查在文件末尾 `GO_VERIFY_STEPS += <目标>`，按文件名顺序排在 `Makefile` 自己的步骤之后。CI 只调用 `make ci-go`、`ci-console`、`ci-helm`，不必改 workflow。
- 与 `Makefile` 一样兼容 GNU Make 3.81：不用 `.ONESHELL`、`::=`、`!=`、`$(file)`、`undefine` 等，多行逻辑用 `\` 续行。

现有的 mk 文件（`make help` 按 `##@` 分组列出全部目标）：

| 文件 | 目标与登记 |
|---|---|
| `mk/testtime.mk` | `verify-testtime`（`make ci-go`，见上文“测试时间构建”） |
| `mk/rbac.mk` | `generate-rbac`（`make generate` 的一部分，运行 `tools/gen-rbac/`） |
| `mk/race-fuzz.mk` | `test-race`、`verify-fuzz-targets`、`test-fuzz`（`make ci-go`）与给夜间任务的长跑 `test-fuzz-long`（还没有任务调用）；共用的列表 `RACE_PKGS`、`FUZZ_TARGETS`、`FUZZ_LONG_TARGETS`（见下文）。还没有自己 mk 文件的子系统（集群生命周期、交付、组件与信任）也登记在这里 |
| `mk/tunnel.mk` | `test-race-tunnel`（隧道的全部测试以 `-race -count=3` 运行）、`verify-remotedialer-fork`（`third_party/remotedialer` 只在声明的文件上偏离上游 v0.6.2），都进 `make ci-go` |
| `mk/components.mk` | `verify-agent-identities`、`verify-helm-sdk`（`make ci-go`）与开发时的 `test-components` |
| `mk/observability.mk` | `verify-observability-charts`（挂在 `make verify-charts` 上，随 `make ci-helm` 跑）；kind 上的 `deploy-observability-dev`、`undeploy-observability-dev`；夜间的 `test-e2e-observability`（计划 XK-41） |
| `mk/identity.mk`、`mk/longconn.mk`、`mk/supplychain.mk`、`mk/rbac-compile.mk` | 没有自己的目标，只往 `RACE_PKGS` 与 `FUZZ_TARGETS` 上登记 |

### 竞态检测与模糊测试（`mk/race-fuzz.mk`）

默认的 `make test` 不带 `-race`，模糊测试也只跑种子语料。并发的回归用例只有 `-race` 查得出，解析器的不变式只有真跑模糊测试才碰得到种子以外的输入，所以单列成步骤：

- 子系统在自己的 mk 文件里 `RACE_PKGS += <包>`、`FUZZ_TARGETS += <包>:<Fuzz 函数名>`；api module 的目标写作 `./api/<包>:<Fuzz 函数名>`。
- `make test-fuzz`（`make ci-go` 的一步，每个 PR 都跑）：每个目标跑 `FUZZ_TIME`，默认 10s。四十多个目标按 30s 跑要二十多分钟，CI 的 Go job 只有 40 分钟，所以每个 PR 只做冒烟。
- `make test-fuzz-long`（给夜间任务的长跑）：`FUZZ_TARGETS` 加上单次执行太慢、只在长跑里跑的 `FUZZ_LONG_TARGETS`（如主机 agent 日志的 `FuzzRecover`，每次都 fsync），每个跑 `FUZZ_LONG_TIME`，默认 2m（全部约一个半小时）。两个时长都可以在命令行覆盖，例如 `make test-fuzz-long FUZZ_LONG_TIME=10m`。**现在还没有任务调用它**：计划 XK-41 定下的夜间命令不含它，`.github/workflows` 里也没有定时任务。接上之前 `FUZZ_LONG_TARGETS` 只跑种子语料，其余目标每个 PR 只跑 `FUZZ_TIME`，要往远处找输入就在本地手动跑。
- `make verify-fuzz-targets`（`make ci-go` 的一步）：根 module（`internal`、`providers`、`cmd`、`test`、`hack`；新加有 Go 代码的顶层目录时加进 `RACE_FUZZ_SCAN_DIRS`）与 api module 里每个 `func FuzzXxx` 都已登记，登记的每个目标都存在。写错的名字不会让 `go test -fuzz` 失败（它只打印 “no fuzz tests to fuzz” 后通过），所以要单独查。新写模糊测试时同时登记。
- 模糊测试找到的失败输入由 `go test` 写进该包的 `testdata/fuzz/<Fuzz 函数名>/`；复现并修好之后连同它一起提交，成为种子语料。
- 已经找到、一时修不好的缺陷：把目标从 `FUZZ_TARGETS` 移到 `mk/race-fuzz.mk` 的 `FUZZ_SEED_ONLY_TARGETS`，写明复现的输入与要修什么。它只跑种子语料（随 `make test`），`verify-fuzz-targets` 每次打印它、它同时出现在 `FUZZ_TARGETS` 里时失败；修好后移回去。不要为了让 CI 变绿删掉登记。

## go 命令的环境变量

Makefile 顶部统一 export：

| 变量 | 值 | 原因 |
|---|---|---|
| `GOPRIVATE`、`GONOSUMDB`、`GONOPROXY` | `matrspace.com` | 本项目的 module 路径不得被拿去做代理或校验和查询 |
| `GOFLAGS` | `-mod=mod` | 允许 go 命令按需更新 go.mod 与 go.sum |
| `GOWORK` | `off` | 工作区模式不接受 `-mod=mod`（会报 “-mod may only be set to readonly or vendor when in workspace mode”）。根 module 经 `replace` 使用 `./api`，api module 单独运行；`go.work` 只给编辑器与 gopls 用 |
| `GOTOOLCHAIN` | `local` | 只用本机的 Go；依赖要求更高的 Go 版本时直接报错，不静默下载另一个工具链（与 CI 一致） |

在 make 之外直接运行 go 命令（含 controller-gen 与 golangci-lint，它们内部会调用 go list）时，带上同样的六个变量。IDE 的配置见 [CONTRIBUTING.md](../CONTRIBUTING.md)。

要知道的三点：

- **`GONOPROXY` 等于直连该域名，`GOPROXY=off` 也拦不住**：匹配 `GONOPROXY` 的路径不经代理，go 命令直接请求 `https://matrspace.com/<路径>?go-get=1`（含 DNS 查询）；`GONOSUMDB` 又关掉了校验和数据库。所以在 `-mod=mod` 下，一处无法解析的 `matrspace.com/...` 导入（写错版本、引用还不存在的子包），就会把自有域名与 module 路径发到网络上，并且把域名持有者返回的元数据不经 sumdb 校验写进 `go.mod` 与 `go.sum`。`make verify-imports`（`make tidy` 与 `make ci-go` 的第一步）先在 `-mod=readonly` 下列出全部依赖（含 `-tags e2e`、`GOOS=linux` 与 api module），缺失的导入直接报错，不发起任何查询。CI 另以命令行变量把 `GOFLAGS` 收紧为 `-mod=readonly`（`make ci-go GOFLAGS=-mod=readonly`；Makefile 里 `export GOFLAGS :=` 的赋值挡得住环境变量，挡不住命令行变量）。
- **不要对本仓库执行 `go get -u` 与 `go list -m -u`**：升级查询会去查 `require` 里的 `matrspace.com/matrspace/api`。升级第三方依赖时逐个 `go get <模块>@<版本>`。
- **以后启用 Dependabot 或 Renovate 时**，不开 gomod 生态（或忽略 `matrspace.com`），只开 github-actions。
