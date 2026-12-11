# 参与贡献

感谢参与 MatrSpace。本文说明贡献的法律前提、设计流程与代码约定。

## 开发者原创声明（DCO）

贡献采用 [Developer Certificate of Origin](https://developercertificate.org/)（DCO），不签 CLA（总体设计 1.8）。

- 每个提交的说明末尾都要有一行签署，声明你有权以本项目的许可（Apache-2.0）提交这段代码：

  ```
  Signed-off-by: 你的名字 <你的邮箱>
  ```

- 用 `git commit -s` 自动加上这一行；名字与邮箱取自 git 配置，须是真实身份。
- 漏签的提交可以用 `git commit --amend -s`（最近一个提交）或 `git rebase --signoff`（一组提交）补签。
- 没有 DCO 签署的提交不会被合入。

本项目全部自有代码以 Apache-2.0 发布，无附加条款（见 [LICENSE](LICENSE)）。

## 设计流程

- 重大设计变更先写 RFC，放在 [docs/rfcs/](docs/rfcs/)，经评审后再实现（总体设计 10.2）。总体设计见 [docs/design/00-overall-design.md](docs/design/00-overall-design.md)。
- 四份 RFC 已于 2026-12-06 定稿（负责人授权编排者代评审）。定稿之后，纠错与澄清直接改，在文首状态格记日期；改契约或改设计取舍的，先写决定再改（决定 H-11）。
- 代码按定稿的 RFC 实现，注释里引用定稿的章节或决定编号。API 类型的名称已按 RFC 定稿；字段与短名随实现写定，以 RFC 定稿文本为准，注释里照此写。
- 还没有实现的地方，只写接口与占位，用 TODO 写明依据，例如：

  ```go
  // TODO(RFC 0002 §9.2 (a)、§9.3)：隧道按决定 B-1 取 (a)，随实现补上。
  ```

## 代码约定

- **许可头**：每个 Go 源文件以 [hack/boilerplate.go.txt](hack/boilerplate.go.txt) 的内容开头，后接一个空行，`make lint` 会检查（goheader）。shell、Makefile 与 `mk/*.mk`、Dockerfile、workflow、Helm 模板与控制台源码用同一段正文套各自的注释形式，`make verify-boilerplate` 检查（形式见 `hack/verify-boilerplate.sh`）。年份写文件创建的年份。
- **语言**：注释与文档用中文，标识符用英文。
- **API 类型**：遵循 Kubernetes API 规范（spec/status、conditions、finalizer、对 server-side apply 友好），版本为 `v1alpha1`，组名为 `<组>.matrspace.com`（总体设计第 6 节）。改了类型后运行 `make generate`，并提交生成的 deepcopy 与 CRD。
- **依赖**：新增的上游依赖钉到确切版本，许可证限定在 CNCF 的许可允许清单内（总体设计 10.6）。不要对 `matrspace.com/...` 执行 `go get`。
- **控制台**：pnpm workspace 的内部包互相引用写 `"workspace:*"`，内部包都设 `"private": true`。

## 本地环境与网络

- 工具装到项目内的 `bin/`（`make tools`），不要改全局环境：不用 `go env -w`、`npm -g`。
- Makefile 统一 export `GOPRIVATE`、`GONOSUMDB`、`GONOPROXY`、`GOFLAGS=-mod=mod`、`GOWORK=off` 与 `GOTOOLCHAIN=local`。在命令行直接运行 go 命令时带上同样的变量，原因见 [README.md](README.md) 的“Go module 与网络”与 [hack/README.md](hack/README.md)。
- **IDE 要配同样的六个变量**，否则 GoLand 或 gopls 的 “go get” 快捷修复会经公共代理与 sum.golang.org 查询本项目的 module 路径：
  - GoLand：Settings › Go › Go Modules › Environment，填 `GOPRIVATE=matrspace.com;GONOSUMDB=matrspace.com;GONOPROXY=matrspace.com;GOFLAGS=-mod=mod;GOTOOLCHAIN=local`（编辑器用 `go.work`，所以不设 `GOWORK=off`；工作区模式下 gopls 会忽略 `-mod=mod`）。
  - VS Code：在 `settings.json` 的 `go.toolsEnvVars` 里写同样的键值。
  - 不要在 IDE 里对 `matrspace.com/...` 接受 “go get” 的快捷修复，也不要运行 `go get -u`、`go list -m -u`。
- 对外的任何请求（搜索、下载、包管理器查询、问题报告）里不要带本项目的未发布名称、域名或本机路径。

## 提交前

1. `make verify`：依次运行 CI 的三组检查 `ci-go`、`ci-console`、`ci-helm`（与 CI 同一份清单）。只改了一部分时可以只跑对应的一组。
2. 改了 API 类型、`+kubebuilder:rbac` 标记或 `internal/rbac/ceiling` 里的规则表：`make generate` 并保留生成的文件（含 `charts/matrspace/files/` 与 `charts/matrspace/templates/generated/`）。
3. 身份类请求头（`Impersonate-*`、`X-Remote-*`）与 impersonation 只能在 `internal/gateway/filters`、`internal/gateway/hubproxy`、`internal/agent/impersonation` 里出现（RFC 0001 §5.1 第 3 点），由 lint 与 `make verify-identity-headers` 拦下；包之间的依赖方向由 depguard 检查（`.golangci.yml`）。
4. 涉及五条硬约束、断言校验、租户越权、agent 冒充、可观测隔离的改动，补上对应的安全回归用例（总体设计 10.2）。

## 安全问题

不要公开提 issue，按 [SECURITY.md](SECURITY.md) 私下报告。
