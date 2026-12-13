# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# MatrSpace 根 Makefile。
#
# 兼容 GNU Make 3.81（macOS 自带）：不用 .ONESHELL、.SHELLFLAGS、::=、!=、$(file)、
# undefine 等 3.82 之后才有的语法。每个配方行在独立的 shell 里执行，多行逻辑用 “\” 续行。
#
# 检查清单只在这里维护一份：CI（.github/workflows/ci.yaml）的每个 job 只调用 ci-go、ci-console、
# ci-helm 之一，本地的 make verify 依次调用这三个。

SHELL := /bin/sh
.DEFAULT_GOAL := help

# 隐私与网络：本项目的 module 路径不可从网络解析，也不得出现在对外请求里。
# make 里的每条 go 命令（含 controller-gen、golangci-lint 内部调用的 go list）都带下面这些变量；
# 不要用 go env -w 改全局配置。详见 hack/README.md。
#
# GONOPROXY 的效果是让 matrspace.com/... 的查询绕过代理、直连该域名（GOPROXY=off 也拦不住），
# 所以另有 verify-imports 在 -mod=readonly 下先确认没有无法解析的导入。CI 用命令行变量把
# GOFLAGS 收紧为 -mod=readonly（make ci-go GOFLAGS=-mod=readonly）；export 的赋值挡不住命令行变量。
export GOPRIVATE := matrspace.com
export GONOSUMDB := matrspace.com
export GONOPROXY := matrspace.com
export GOFLAGS := -mod=mod
# 工作区模式（go.work）不接受 -mod=mod，所以 make 里一律关闭工作区，按各自的 module 运行：
# 根 module 经 go.mod 里的 replace 使用 ./api，api module 单独运行。go.work 留给编辑器与 gopls。
export GOWORK := off
# 依赖要求更高的 Go 版本时直接报错，不静默下载另一个工具链（与 .github/workflows/ci.yaml 一致）。
export GOTOOLCHAIN := local

ROOT_DIR := $(CURDIR)
LOCALBIN ?= $(ROOT_DIR)/bin
GO ?= go

# 工具版本（2026-11-14 钉定，见 hack/README.md）。
CONTROLLER_TOOLS_VERSION ?= v0.23.0
ENVTEST_VERSION ?= v0.25.2
KIND_VERSION ?= v0.33.0
KUSTOMIZE_VERSION ?= v5.8.3
# envtest 使用的 kube-apiserver 与 etcd 的 Kubernetes 次版本，与 k8s.io/* v0.37 对应。
ENVTEST_K8S_VERSION ?= 1.37

CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
SETUP_ENVTEST ?= $(LOCALBIN)/setup-envtest
KIND ?= $(LOCALBIN)/kind
KUSTOMIZE ?= $(LOCALBIN)/kustomize
# 以下用本机已有的命令（CI 里装到 bin/ 并校验 sha256，见 ci.yaml）。
GOLANGCI_LINT ?= golangci-lint
PNPM ?= pnpm
HELM ?= helm
KUBECTL ?= kubectl
DOCKER ?= docker

# 构建。
BINARIES := matr-apiserver matr-controller-manager matr-agent matr-hostagent matrctl
# 主机 provider 属于集群生命周期系统扩展，不属于内核（RFC 0004 §17.7）；入口在 providers/host/cmd/manager。
HOST_PROVIDER_BINARY := matr-host-provider
HOST_PROVIDER_PKG := ./providers/host/cmd/manager
VERSION ?= v0.0.0-dev
CGO_ENABLED ?= 0
# -trimpath：二进制里不带本机的项目路径与 module 缓存路径（其中有本机用户名），构建也才可复现
# （总体设计 4.10、10.2）。镜像、离线包与发布流水线沿用同一组参数。
GO_BUILD_FLAGS ?= -trimpath
# 构建信息注入 internal/version（各二进制的 --version 输出它；这是唯一的注入路径）。
# Makefile 不调用 git：GIT_COMMIT 默认 unknown，需要时由调用方传入（例如 CI）；
# 为 unknown 时二进制回退到 Go 工具链写入的 vcs.revision（只在 git 工作树里构建时才有）。
# 构建时间优先取 SOURCE_DATE_EPOCH（可复现构建的约定；CI 取提交时间），兼容 GNU 与 BSD 的 date。
VERSION_PKG := matrspace.com/matrspace/internal/version
GIT_COMMIT ?= unknown
BUILD_DATE ?= $(shell e="$${SOURCE_DATE_EPOCH:-$$(date +%s)}"; date -u -d "@$$e" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$$e" +%Y-%m-%dT%H:%M:%SZ)
GO_LDFLAGS ?= -X $(VERSION_PKG).gitVersion=$(VERSION) -X $(VERSION_PKG).gitCommit=$(GIT_COMMIT) -X $(VERSION_PKG).buildDate=$(BUILD_DATE)

# 生成。
BOILERPLATE := $(ROOT_DIR)/hack/boilerplate.go.txt
API_DIR := api
PROVIDER_API_DIR := providers/host/api
# 内核六组的 CRD（含 ops 组的 UpgradePlan、NodeMaintenance、EtcdBackupPolicy、EtcdRestore，RFC 0004 §21）。
CRD_DIR := config/crd/bases
# 已有主机 provider 的 infrastructure.cluster.x-k8s.io CRD 归集群生命周期系统扩展，不与内核 CRD 混放：
# 只纳管的用户可以不装（总体设计 3.2），阶段一由 matrctl 单独安装（RFC 0004 §17.2 第 7 步）。
PROVIDER_CRD_DIR := providers/host/config/crd/bases
# 由控制器上的 +kubebuilder:rbac 标记生成的 ClusterRole。
RBAC_DIR := config/rbac
CONTROLLERS_DIR := internal/controllers
PROVIDER_CONTROLLERS_DIR := providers/host/controllers
# 内核 chart 直接使用生成的 controller-manager 规则（templates/controller-manager-rbac.yaml 经 .Files.Get 读取）。
CHART_RBAC_RULES := charts/matrspace/files/controller-manager-rules.yaml
# make verify-generate 比较这些目录在 generate 前后是否一致。
GENERATED_DIRS := $(API_DIR) $(PROVIDER_API_DIR) $(CRD_DIR) $(PROVIDER_CRD_DIR) $(RBAC_DIR) charts/matrspace/files

CONSOLE_DIR := console
CHARTS_DIR := charts

# test/e2e 的用例带构建标签 e2e，默认的 ./... 不包含它们，所以 vet 与 lint 另对它们带标签运行一次。
E2E_DIR := test/e2e
E2E_TAGS := e2e

# 本地开发环境（总体设计 10.2；hack/kind-up.sh）。kind 只用于开发，产品的任何路径都不依赖它。
KUBECONFIG_DIR := $(ROOT_DIR)/hack/.kube
HUB_KUBECONFIG := $(KUBECONFIG_DIR)/matr-hub.kubeconfig
MEMBER_CLUSTERS := matr-member-1 matr-member-2
# 内核在 hub 上装在平台命名空间 matr-platform（RFC 0001 §14，决定 H-5）。
KERNEL_NAMESPACE := matr-platform
AGENT_NAMESPACE := matr-system
# 开发用的镜像名前缀，只用于 kind：镜像经 kind load 预载，节点上不会去拉（chart 的 ci/kind-*-values.yaml）。
DEV_IMAGE_REGISTRY ?= localhost:5001
KERNEL_IMAGES := matr-apiserver matr-controller-manager
AGENT_IMAGES := matr-agent
# kind 节点是 linux，架构随宿主机。交叉编译的产物放在 bin/linux_<架构>/，不覆盖本机的二进制。
LINUX_GOARCH ?= $(shell $(GO) env GOARCH)
LINUX_BIN_DIR = $(LOCALBIN)/linux_$(LINUX_GOARCH)
IMAGE_STAGE_DIR := $(LOCALBIN)/images
CONSOLE_DIST_DIR := $(CONSOLE_DIR)/apps/shell/dist
# 开发 PKI（hack/devpki）：开发环境同样走 TLS。产物在 hack/.pki/（已在 .gitignore）。
DEV_PKI_DIR := $(ROOT_DIR)/hack/.pki
# hub 节点在 kind 网络里的地址：成员集群经它加 NodePort 30443 访问网关（test/e2e/kind/hub.yaml）。
HUB_NODE_IP ?= $(shell $(DOCKER) inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' matr-hub-control-plane 2>/dev/null | awk '{print $$1}')
HUB_NODE_PORT := 30443
# 控制台 dev server 把 API 请求代理到这里（console/apps/shell/rsbuild.config.ts）。
MATR_DEV_HUB ?= https://127.0.0.1:$(HUB_NODE_PORT)

##@ 帮助

.PHONY: help
help: ## 列出可用的目标
	@awk 'BEGIN { FS = ":.*##"; print "用法：make <目标>" } /^[a-zA-Z0-9_-]+:.*##/ { printf "  %-24s %s\n", $$1, $$2 } /^##@/ { printf "\n%s\n", substr($$0, 5) }' $(MAKEFILE_LIST)

##@ 工具（装到 bin/，不动全局环境）

.PHONY: tools
tools: controller-gen setup-envtest kind kustomize ## 安装 controller-gen、setup-envtest、kind、kustomize 到 bin/
	@echo "工具已就绪："
	@"$(CONTROLLER_GEN)" --version
	@"$(SETUP_ENVTEST)" version
	@"$(KIND)" version
	@"$(KUSTOMIZE)" version

.PHONY: controller-gen
controller-gen: | $(LOCALBIN) ## 安装 controller-gen 到 bin/
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: setup-envtest
setup-envtest: | $(LOCALBIN) ## 安装 setup-envtest 到 bin/
	$(call go-install-tool,$(SETUP_ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: kind
kind: | $(LOCALBIN) ## 安装 kind 到 bin/
	$(call go-install-tool,$(KIND),sigs.k8s.io/kind,$(KIND_VERSION))

.PHONY: kustomize
kustomize: | $(LOCALBIN) ## 安装 kustomize 到 bin/
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: envtest
envtest: setup-envtest ## 下载 envtest 所需的 kube-apiserver 与 etcd 到 bin/k8s/（需要网络，只需一次）
	"$(SETUP_ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path

##@ 开发

.PHONY: generate
generate: controller-gen ## 生成 deepcopy、CRD（内核 → config/crd/bases/，provider → providers/host/config/crd/bases/）与控制器的 RBAC
	@mkdir -p "$(CRD_DIR)" "$(PROVIDER_CRD_DIR)"
	@rm -f "$(CRD_DIR)"/*.yaml "$(PROVIDER_CRD_DIR)"/*.yaml
	cd "$(API_DIR)" && "$(CONTROLLER_GEN)" object:headerFile="$(BOILERPLATE)" paths="./..."
	cd "$(API_DIR)" && "$(CONTROLLER_GEN)" crd paths="./..." output:crd:artifacts:config="$(ROOT_DIR)/$(CRD_DIR)"
	"$(CONTROLLER_GEN)" object:headerFile="$(BOILERPLATE)" paths="./$(PROVIDER_API_DIR)/..."
	"$(CONTROLLER_GEN)" crd paths="./$(PROVIDER_API_DIR)/..." output:crd:artifacts:config="$(ROOT_DIR)/$(PROVIDER_CRD_DIR)"
	@mkdir -p "$(RBAC_DIR)/controller-manager" "$(RBAC_DIR)/host-provider" "$(dir $(CHART_RBAC_RULES))"
	@rm -f "$(RBAC_DIR)/controller-manager"/*.yaml "$(RBAC_DIR)/host-provider"/*.yaml
	"$(CONTROLLER_GEN)" rbac:roleName=matr:controller-manager paths="./$(CONTROLLERS_DIR)/..." output:rbac:artifacts:config="$(ROOT_DIR)/$(RBAC_DIR)/controller-manager"
	"$(CONTROLLER_GEN)" rbac:roleName=matr:host-provider paths="./$(PROVIDER_CONTROLLERS_DIR)/..." output:rbac:artifacts:config="$(ROOT_DIR)/$(RBAC_DIR)/host-provider"
	@{ echo "# 由 make generate 从 $(RBAC_DIR)/controller-manager/role.yaml 的 rules 生成，不要手工修改。"; \
		echo "# 规则来自 internal/controllers 里的 +kubebuilder:rbac 标记。"; \
		sed -n '/^rules:/,$$p' "$(RBAC_DIR)/controller-manager/role.yaml" | sed '1d'; } > "$(CHART_RBAC_RULES)"
	@echo "已生成 $(CHART_RBAC_RULES)"

.PHONY: fmt
fmt: ## go fmt（根 module 与 api module），就地改写文件
	$(GO) fmt ./...
	cd "$(API_DIR)" && $(GO) fmt ./...

.PHONY: vet
vet: ## go vet（根 module、api module，以及带 e2e 标签的 test/e2e）
	$(GO) vet ./...
	$(GO) vet -tags $(E2E_TAGS) ./$(E2E_DIR)/...
	cd "$(API_DIR)" && $(GO) vet ./...

# golangci-lint 一律在 -mod=readonly 下运行：goimports 格式化器的缓存不命中时要初始化模块解析，执行
# go list -m -e -json ...（整张模块图），在 make 默认的 -mod=mod 下把图里各 module 的 go.mod 校验和
# 写进 go.sum（根 module 近两百行，api module 几十行），make tidy 又删掉它们，于是 make ci-go 末尾的
# gomod-check 随 golangci-lint 的缓存命中与否时过时不过。readonly 下这条 go list 只在结果里报缺少的
# 校验和（-e），格式与静态检查的结论不变。
.PHONY: lint
lint: ## golangci-lint（根 module、api module，以及带 e2e 标签的 test/e2e）
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { \
		echo "未找到 $(GOLANGCI_LINT)：请安装 golangci-lint v2，或用 GOLANGCI_LINT=<路径> 指定"; exit 1; }
	GOFLAGS=-mod=readonly $(GOLANGCI_LINT) run ./...
	GOFLAGS=-mod=readonly $(GOLANGCI_LINT) run --build-tags $(E2E_TAGS) ./$(E2E_DIR)/...
	cd "$(API_DIR)" && GOFLAGS=-mod=readonly $(GOLANGCI_LINT) run --config "$(ROOT_DIR)/.golangci.yml" ./...

.PHONY: tidy
tidy: verify-imports ## go mod tidy（api module 与根 module）；先确认没有无法解析的导入
	cd "$(API_DIR)" && $(GO) mod tidy
	$(GO) mod tidy

# envtest 资产只取本地已下载的（-i 不联网）；没有时 KUBEBUILDER_ASSETS 为空，envtest 测试跳过
# （设 MATR_REQUIRE_ENVTEST=1 时改为失败，CI 这样设）。先运行 make envtest。
# 跳过只在 go test -v 里看得到，所以找不到资产时先打印一行警告，免得把跳过当成通过。
.PHONY: test
test: ## 运行根 module 与 api module 的测试（已运行过 make envtest 时自动带上 envtest 资产）
	@assets="$$("$(SETUP_ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -i -p path 2>/dev/null)"; \
	if [ -z "$$assets" ]; then \
		echo "警告：$(LOCALBIN)/k8s/ 下没有 Kubernetes $(ENVTEST_K8S_VERSION) 的 envtest 资产，envtest 测试将跳过（先运行 make envtest）"; \
	fi; \
	echo "KUBEBUILDER_ASSETS=$$assets $(GO) test ./... -coverprofile cover.out"; \
	KUBEBUILDER_ASSETS="$$assets" $(GO) test ./... -coverprofile cover.out
	cd "$(API_DIR)" && $(GO) test ./... -coverprofile cover.out

# 先运行 make kind-up；kubeconfig 默认取 hack/.kube/（与 hack/kind-up.sh 一致）。
.PHONY: test-e2e
test-e2e: ## 运行 kind 多集群冒烟测试（-tags e2e；先运行 make kind-up）
	KUBECTL="$(KUBECTL)" $(GO) test -tags $(E2E_TAGS) ./$(E2E_DIR)/... -count=1 -v

.PHONY: build
build: | $(LOCALBIN) ## 构建五个内核二进制与主机 provider（matr-host-provider）到 bin/（-trimpath）
	@set -e; for b in $(BINARIES); do \
		echo "$(GO) build $(GO_BUILD_FLAGS) -o bin/$$b ./cmd/$$b"; \
		CGO_ENABLED=$(CGO_ENABLED) $(GO) build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o "$(LOCALBIN)/$$b" "./cmd/$$b"; \
	done
	@echo "$(GO) build $(GO_BUILD_FLAGS) -o bin/$(HOST_PROVIDER_BINARY) $(HOST_PROVIDER_PKG)"
	@CGO_ENABLED=$(CGO_ENABLED) $(GO) build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o "$(LOCALBIN)/$(HOST_PROVIDER_BINARY)" "$(HOST_PROVIDER_PKG)"

.PHONY: build-linux
build-linux: ## 交叉编译 linux 二进制到 bin/linux_<架构>/（供 make images；架构默认随宿主机，LINUX_GOARCH 可覆盖）
	@mkdir -p "$(LINUX_BIN_DIR)"
	@set -e; for b in $(BINARIES); do \
		echo "GOOS=linux GOARCH=$(LINUX_GOARCH) $(GO) build $(GO_BUILD_FLAGS) -o bin/linux_$(LINUX_GOARCH)/$$b ./cmd/$$b"; \
		GOOS=linux GOARCH=$(LINUX_GOARCH) CGO_ENABLED=0 $(GO) build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o "$(LINUX_BIN_DIR)/$$b" "./cmd/$$b"; \
	done
	@GOOS=linux GOARCH=$(LINUX_GOARCH) CGO_ENABLED=0 $(GO) build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o "$(LINUX_BIN_DIR)/$(HOST_PROVIDER_BINARY)" "$(HOST_PROVIDER_PKG)"

# 本机直接运行，连 kind 的 hub（先 make kind-up dev-pki install-crds；网关还要先 make console-build）。
# 不进容器的快速回路：改完 Go 代码重新运行即可；控制台另开 make console-dev，并设 MATR_DEV_HUB=https://127.0.0.1:9443。
.PHONY: run-apiserver
run-apiserver: ## 在本机运行网关，连 kind 的 hub（TLS 用 hack/.pki，监听 127.0.0.1:9443，健康检查 127.0.0.1:9081）
	$(GO) run ./cmd/matr-apiserver --kubeconfig "$(HUB_KUBECONFIG)" --zap-devel \
		--bind-address=127.0.0.1:9443 --health-probe-bind-address=127.0.0.1:9081 \
		--tls-cert-file="$(DEV_PKI_DIR)/tls.crt" --tls-private-key-file="$(DEV_PKI_DIR)/tls.key" \
		--console-assets-dir="$(ROOT_DIR)/$(CONSOLE_DIST_DIR)" --external-url=https://127.0.0.1:9443

.PHONY: run-controller-manager
run-controller-manager: ## 在本机运行 matr-controller-manager，连 kind 的 hub（健康检查 127.0.0.1:9082，不开指标）
	$(GO) run ./cmd/matr-controller-manager --kubeconfig "$(HUB_KUBECONFIG)" --zap-devel \
		--health-probe-bind-address=127.0.0.1:9082 --metrics-bind-address=0

##@ 控制台（pnpm workspace）

# 先 cd 进 console/ 再运行 pnpm，不用 pnpm -C：pnpm 由 corepack 提供时，corepack 按当前目录查找
# package.json 的 packageManager 来决定 pnpm 版本。在仓库根目录（没有 package.json）运行 pnpm -C console，
# corepack 会改用它的全局默认版本（未设置时是最新版），与 console/package.json 钉住的 11.17.0 不符，
# pnpm 报 ERR_PNPM_BAD_PM_VERSION。PNPM 若给相对路径，按 console/ 解析。
.PHONY: console-install
console-install: ## 安装控制台依赖（在 console/ 下运行 pnpm install）
	cd "$(CONSOLE_DIR)" && $(PNPM) install

.PHONY: console-build
console-build: ## 构建控制台（在 console/ 下运行 pnpm run build）
	cd "$(CONSOLE_DIR)" && $(PNPM) run build

.PHONY: console-test
console-test: ## 运行控制台测试（在 console/ 下运行 pnpm run test）
	cd "$(CONSOLE_DIR)" && $(PNPM) run test

.PHONY: console-lint
console-lint: ## 检查控制台代码（在 console/ 下运行 pnpm run lint）
	cd "$(CONSOLE_DIR)" && $(PNPM) run lint

.PHONY: console-typecheck
console-typecheck: ## 控制台类型检查（在 console/ 下运行 pnpm run typecheck）
	cd "$(CONSOLE_DIR)" && $(PNPM) run typecheck

# 控制台与网关同源（RFC 0001 §6.2、总体设计 4.8）：dev server 把 API 路径代理到 MATR_DEV_HUB，
# 并信任开发 CA（NODE_EXTRA_CA_CERTS，hack/.pki/ca.crt）。
.PHONY: console-dev
console-dev: ## 运行控制台 dev server，API 代理到 MATR_DEV_HUB（默认 kind 的 hub，https://127.0.0.1:30443）
	cd "$(CONSOLE_DIR)" && MATR_DEV_HUB="$(MATR_DEV_HUB)" NODE_EXTRA_CA_CERTS="$(DEV_PKI_DIR)/ca.crt" $(PNPM) run dev

##@ 本地开发环境（kind：hub 加两个成员集群，总体设计 10.2）

.PHONY: kind-up
kind-up: kind ## 用 kind 拉起本地开发集群（调用 hack/kind-up.sh）
	KIND="$(KIND)" KUBECTL="$(KUBECTL)" bash "$(ROOT_DIR)/hack/kind-up.sh"

.PHONY: kind-down
kind-down: kind ## 删除本地 kind 集群（调用 hack/kind-down.sh）
	KIND="$(KIND)" KUBECTL="$(KUBECTL)" bash "$(ROOT_DIR)/hack/kind-down.sh"

.PHONY: dev-pki
dev-pki: ## 生成开发 CA 与网关证书到 hack/.pki/（hack/devpki；已有 CA 时复用，SAN 含 hub 节点的 kind 地址）
	$(GO) run ./hack/devpki --out "$(DEV_PKI_DIR)" --ip "$(HUB_NODE_IP)" \
		--dns "matr-apiserver.$(KERNEL_NAMESPACE).svc,matr-apiserver.$(KERNEL_NAMESPACE).svc.cluster.local"

# 基础镜像只在 hack/images/Dockerfile 里钉一处（gcr.io/distroless/...:nonroot@sha256:...）。访问不了 gcr.io 时
# 设 BASE_IMAGE_MIRROR 为镜像站上与 gcr.io 对应的前缀（例如 BASE_IMAGE_MIRROR=gcr.m.daocloud.io）：只替换
# 仓库地址，tag 与 digest 原样保留，docker 按 digest 校验拉到的内容，核对不上就失败。
BASE_IMAGE_MIRROR ?=
# 非空时把这个目录里的文件（第三方声明）复制进每个镜像的 /usr/share/matrspace/licenses/（hack/release/build.sh 设置）。
IMAGE_LICENSES_DIR ?=
DEV_DOCKERFILE := $(ROOT_DIR)/hack/images/Dockerfile

.PHONY: images
images: build-linux ## 构建开发镜像 localhost:5001/<二进制>:<VERSION>（hack/images/Dockerfile；先 make console-build；BASE_IMAGE_MIRROR 可换基础镜像的仓库地址）
	@[ -f "$(CONSOLE_DIST_DIR)/index.html" ] || { echo "找不到 $(CONSOLE_DIST_DIR)/index.html：先运行 make console-build"; exit 1; }
	@set -e; base_arg=""; \
	if [ -n "$(BASE_IMAGE_MIRROR)" ]; then \
		base="$$(sed -n 's/^ARG BASE_IMAGE=//p' "$(DEV_DOCKERFILE)")"; \
		case "$$base" in \
			gcr.io/*@sha256:*) ;; \
			*) echo "$(DEV_DOCKERFILE) 的 BASE_IMAGE 不是 gcr.io/...@sha256:... 的形式，不能换成 $(BASE_IMAGE_MIRROR)"; exit 1 ;; \
		esac; \
		base="$(BASE_IMAGE_MIRROR)/$${base#gcr.io/}"; base_arg="--build-arg BASE_IMAGE=$$base"; \
		echo "基础镜像经 $(BASE_IMAGE_MIRROR) 拉取（digest 不变）：$$base"; \
	fi; \
	for b in $(KERNEL_IMAGES) $(AGENT_IMAGES); do \
		ctx="$(IMAGE_STAGE_DIR)/$$b"; rm -rf "$$ctx"; mkdir -p "$$ctx/rootfs/usr/local/bin"; \
		cp "$(LINUX_BIN_DIR)/$$b" "$$ctx/rootfs/usr/local/bin/$$b"; \
		ln -s "$$b" "$$ctx/rootfs/usr/local/bin/entrypoint"; \
		if [ "$$b" = matr-apiserver ]; then \
			mkdir -p "$$ctx/rootfs/usr/share/matrspace/console"; \
			cp -R "$(CONSOLE_DIST_DIR)/." "$$ctx/rootfs/usr/share/matrspace/console/"; \
		fi; \
		if [ -n "$(IMAGE_LICENSES_DIR)" ]; then \
			mkdir -p "$$ctx/rootfs/usr/share/matrspace/licenses"; \
			cp "$(IMAGE_LICENSES_DIR)"/* "$$ctx/rootfs/usr/share/matrspace/licenses/"; \
		fi; \
		echo "$(DOCKER) build -t $(DEV_IMAGE_REGISTRY)/$$b:$(VERSION)"; \
		$(DOCKER) build --platform "linux/$(LINUX_GOARCH)" -f "$(DEV_DOCKERFILE)" $$base_arg \
			-t "$(DEV_IMAGE_REGISTRY)/$$b:$(VERSION)" "$$ctx"; \
	done

.PHONY: kind-load
kind-load: kind ## 把内核镜像装进 matr-hub、agent 镜像装进两个成员集群（kind load docker-image）
	@set -e; for b in $(KERNEL_IMAGES); do \
		"$(KIND)" load docker-image "$(DEV_IMAGE_REGISTRY)/$$b:$(VERSION)" --name matr-hub; \
	done
	@set -e; for c in $(MEMBER_CLUSTERS); do for b in $(AGENT_IMAGES); do \
		"$(KIND)" load docker-image "$(DEV_IMAGE_REGISTRY)/$$b:$(VERSION)" --name "$$c"; \
	done; done

.PHONY: install-crds
install-crds: ## 在 kind 的 hub 上以 server-side apply 安装内核 CRD（config/crd/bases；控制器接管之前的开发期做法）
	$(KUBECTL) --kubeconfig "$(HUB_KUBECONFIG)" apply --server-side -f "$(CRD_DIR)"

# 集群生命周期系统扩展的 CRD 单独安装，只在需要自建集群时（RFC 0004 §17.2 第 7 步：由 matrctl 以
# server-side apply 安装，字段管理者 matr-extension，带 installation-uid 注解）。
.PHONY: install-provider-crds
install-provider-crds: ## 在 kind 的 hub 上安装集群生命周期系统扩展的 CRD（providers/host/config/crd/bases；只在需要自建集群时）
	$(KUBECTL) --kubeconfig "$(HUB_KUBECONFIG)" apply --server-side --field-manager=matr-extension -f "$(PROVIDER_CRD_DIR)"

# 镜像 tag 固定为 $(VERSION)、pullPolicy 为 IfNotPresent，所以重新 kind load 之后要 rollout restart。
.PHONY: deploy-dev
deploy-dev: ## 把网关证书写进 hub、用两个 chart 分别装到 hub 与成员集群，并滚动重启
	@[ -f "$(DEV_PKI_DIR)/tls.crt" ] || { echo "找不到 $(DEV_PKI_DIR)/tls.crt：先运行 make dev-pki"; exit 1; }
	@[ -n "$(HUB_NODE_IP)" ] || { echo "取不到 matr-hub-control-plane 在 kind 网络里的地址：先运行 make kind-up"; exit 1; }
	$(KUBECTL) --kubeconfig "$(HUB_KUBECONFIG)" -n $(KERNEL_NAMESPACE) create secret tls matr-apiserver-tls \
		--cert="$(DEV_PKI_DIR)/tls.crt" --key="$(DEV_PKI_DIR)/tls.key" --dry-run=client -o yaml \
		| $(KUBECTL) --kubeconfig "$(HUB_KUBECONFIG)" apply -f -
	$(HELM) upgrade --install matrspace "$(CHARTS_DIR)/matrspace" --kubeconfig "$(HUB_KUBECONFIG)" \
		--namespace $(KERNEL_NAMESPACE) -f "$(CHARTS_DIR)/matrspace/ci/kind-hub-values.yaml" \
		--set apiserver.externalURL=https://$(HUB_NODE_IP):$(HUB_NODE_PORT)
	$(KUBECTL) --kubeconfig "$(HUB_KUBECONFIG)" -n $(KERNEL_NAMESPACE) rollout restart deployment/matr-apiserver deployment/matr-controller-manager
	@set -e; for c in $(MEMBER_CLUSTERS); do \
		kc="$(KUBECONFIG_DIR)/$$c.kubeconfig"; \
		echo "$(HELM) upgrade --install matr-agent（$$c）"; \
		$(HELM) upgrade --install matr-agent "$(CHARTS_DIR)/matr-agent" --kubeconfig "$$kc" \
			--namespace $(AGENT_NAMESPACE) -f "$(CHARTS_DIR)/matr-agent/ci/kind-member-values.yaml" \
			--set hub.address=https://$(HUB_NODE_IP):$(HUB_NODE_PORT) --set-file hub.caBundle="$(DEV_PKI_DIR)/ca.crt"; \
		$(KUBECTL) --kubeconfig "$$kc" -n $(AGENT_NAMESPACE) rollout restart deployment/matr-agent; \
	done
	@echo "已部署。网关：$(MATR_DEV_HUB)（信任 $(DEV_PKI_DIR)/ca.crt）；控制台 dev server：make console-dev"

# TODO(总体设计 10.2)：前后端热更新。目前后端改完要重新 make dev（或走 run-apiserver / run-controller-manager
# 的本机回路），前端用 make console-dev 的 HMR；镜像内的热更新（如 Tilt 式的同步）待定。
.PHONY: dev
dev: kind-up dev-pki console-build images kind-load install-crds deploy-dev ## 一条命令拉起本地开发环境：kind 三个集群、开发 PKI、镜像、CRD 与两个 chart

##@ 校验（CI 的三个 job 各调用一个 ci-* 目标）

# mk/*.mk 用 GO_VERIFY_STEPS += <目标> 在末尾追加各自的检查（本文件最后的 -include）。
GO_VERIFY_STEPS := verify-imports verify-boilerplate verify-scripts verify-identity-headers verify-generate verify-fmt vet lint test build verify-binaries

.PHONY: verify
verify: ci-go ci-console ci-helm ## 依次运行 CI 的三组检查：ci-go、ci-console、ci-helm
	@echo "verify 通过"

.PHONY: ci-go
ci-go: tools ## CI 的 Go job：导入、许可头、脚本、身份类请求头、generate、gofmt、vet、lint、test、build、二进制、mk/*.mk 追加的检查，最后检查 go.mod 与 go.sum 没有被改写
	@$(MAKE) --no-print-directory gomod-snapshot
	@set -e; for t in $(GO_VERIFY_STEPS); do $(MAKE) --no-print-directory $$t; done
	@$(MAKE) --no-print-directory gomod-check

.PHONY: ci-console
ci-console: ## CI 的 Console job：lint、typecheck、test、build（依赖先由 make console-install 装好）
	@$(MAKE) --no-print-directory console-lint
	@$(MAKE) --no-print-directory console-typecheck
	@$(MAKE) --no-print-directory console-test
	@$(MAKE) --no-print-directory console-build

.PHONY: ci-helm
ci-helm: ## CI 的 Helm job：helm-lint 与 verify-charts
	@$(MAKE) --no-print-directory helm-lint
	@$(MAKE) --no-print-directory verify-charts

# -mod=readonly 下缺失的导入直接报错，不发起任何查询；-mod=mod 下一处写错的 matrspace.com 导入就会
# 直连该域名（GONOPROXY），并且因为 GONOSUMDB 不经校验和数据库写进 go.mod（hack/README.md）。
# 命令行的 -mod 覆盖 GOFLAGS 里的 -mod=mod。
.PHONY: verify-imports
verify-imports: ## 在 -mod=readonly 下列出全部依赖，确认没有无法解析的导入（不联网查询本项目的 module 路径）
	$(GO) list -mod=readonly -deps -test ./... >/dev/null
	$(GO) list -mod=readonly -deps -test -tags $(E2E_TAGS) ./$(E2E_DIR)/... >/dev/null
	GOOS=linux $(GO) list -mod=readonly -deps -test ./... >/dev/null
	cd "$(API_DIR)" && $(GO) list -mod=readonly -deps -test ./... >/dev/null
	@echo "导入检查通过"

GOMOD_SNAPSHOT_DIR := $(LOCALBIN)/.gomod-snapshot
GOMOD_FILES := go.mod go.sum $(API_DIR)/go.mod $(API_DIR)/go.sum

.PHONY: gomod-snapshot
gomod-snapshot: | $(LOCALBIN)
	@rm -rf "$(GOMOD_SNAPSHOT_DIR)"; mkdir -p "$(GOMOD_SNAPSHOT_DIR)/$(API_DIR)"
	@for f in $(GOMOD_FILES); do cp "$$f" "$(GOMOD_SNAPSHOT_DIR)/$$f"; done

.PHONY: gomod-check
gomod-check:
	@status=0; for f in $(GOMOD_FILES); do \
		if ! diff -u "$(GOMOD_SNAPSHOT_DIR)/$$f" "$$f"; then echo "go 命令改写了 $$f"; status=1; fi; \
	done; \
	if [ $$status -ne 0 ]; then echo "请在本地运行 make tidy 并保留结果"; exit 1; fi; \
	echo "go.mod 与 go.sum 没有被改写"

# 没有 git，所以用复制的快照代替 CI 里的 git status 检查。
.PHONY: verify-gomod
verify-gomod: ## 运行 vet 与 test，检查 go 命令没有改写 go.mod 与 go.sum
	@$(MAKE) --no-print-directory gomod-snapshot
	@$(MAKE) --no-print-directory vet
	@$(MAKE) --no-print-directory test
	@$(MAKE) --no-print-directory gomod-check

.PHONY: verify-fmt
verify-fmt: ## 检查 Go 代码已 gofmt（只检查，不改写；改写用 make fmt）
	@files="$$(find . \( -path ./bin -o -path ./.claude -o -name node_modules -o -name .git \) -prune -o -type f -name '*.go' -print | xargs "$$($(GO) env GOROOT)/bin/gofmt" -s -l)"; \
	if [ -n "$$files" ]; then echo "以下文件没有 gofmt（运行 make fmt）："; echo "$$files"; exit 1; fi; \
	echo "gofmt 检查通过"

.PHONY: verify-scripts
verify-scripts: ## 检查 hack/ 下 shell 脚本的语法（bash -n）
	@set -e; for f in hack/*.sh hack/lib/*.sh hack/lab/*.sh; do echo "bash -n $$f"; bash -n "$$f"; done

.PHONY: verify-identity-headers
verify-identity-headers: ## 检查身份类请求头的字面量只出现在允许的包里（RFC 0001 §5.1 第 3 点）
	bash "$(ROOT_DIR)/hack/verify-identity-headers.sh"

# 没有 git，所以先把生成目录复制到临时目录，generate 之后逐目录比较。
.PHONY: verify-generate
verify-generate: controller-gen ## 运行 generate，并检查生成目录与运行前一致
	@tmp=$$(mktemp -d "$${TMPDIR:-/tmp}/matr-verify.XXXXXX") || exit 1; \
	trap 'rm -rf "$$tmp"' EXIT; \
	for d in $(GENERATED_DIRS); do \
		mkdir -p "$$tmp/$$d"; \
		if [ -d "$$d" ]; then cp -R "$$d/." "$$tmp/$$d/"; fi; \
	done; \
	$(MAKE) --no-print-directory generate || exit 1; \
	status=0; \
	for d in $(GENERATED_DIRS); do \
		if [ -d "$$d" ]; then cur="$$d"; else cur="$$tmp/.empty"; mkdir -p "$$cur"; fi; \
		if ! diff -r "$$tmp/$$d" "$$cur"; then \
			echo "生成结果与运行前不一致：$$d"; status=1; \
		fi; \
	done; \
	if [ $$status -ne 0 ]; then \
		echo "请运行 make generate 并保留生成的文件"; exit 1; \
	fi; \
	echo "生成文件无变化"

.PHONY: verify-boilerplate
verify-boilerplate: ## 检查源文件的许可头（Go、shell、Makefile 与 mk/*.mk、Helm 模板、workflow、控制台源码）与 LICENSE 副本
	bash "$(ROOT_DIR)/hack/verify-boilerplate.sh"

# 本机路径与用户名不得随二进制分发（-trimpath）；测试时间构建（internal/timescale，构建标签 matrtesttime）
# 不得分发。逐项见 hack/verify-binaries.sh：构建参数写进二进制，用 go version -m 核对，符号用 go tool nm 核对。
# 发行流水线（hack/release/build.sh）在 make images 之后以 VERIFY_BINARIES_DIR=bin/linux_amd64 检查交叉编译的
# 二进制：images 依赖 build-linux 会再构建一遍，镜像与离线包里的二进制都取自这一遍。
VERIFY_BINARIES_DIR ?= $(LOCALBIN)

.PHONY: verify-binaries
verify-binaries: ## 检查 bin/ 下的二进制带 -trimpath、不含本机的项目路径与主目录、不是测试时间构建（matrtesttime）
	GO="$(GO)" ROOT_DIR="$(ROOT_DIR)" bash "$(ROOT_DIR)/hack/verify-binaries.sh" "$(VERIFY_BINARIES_DIR)" $(BINARIES) $(HOST_PROVIDER_BINARY)

# TODO(总体设计 10.2、10.6)：依赖许可证扫描。Go 一侧用 go-licenses 装到 bin/（版本按约定核对后钉住），
# 对根 module 与 api module 运行 check --ignore matrspace.com --allowed_licenses=<CNCF 允许清单>；控制台一侧
# 用 pnpm licenses list --prod --json 读本地 node_modules（离线）对照同一份清单。工具与清单定下后加进 ci-go
# 与 ci-console。

.PHONY: helm-lint
helm-lint: ## 对 charts/ 下每个 chart 用 ci/minimal-values.yaml 执行 helm lint（默认取值按设计渲染失败）
	@found=0; for c in $(CHARTS_DIR)/*/Chart.yaml; do \
		[ -f "$$c" ] || continue; \
		found=1; d=$$(dirname "$$c"); \
		echo "$(HELM) lint $$d -f $$d/ci/minimal-values.yaml"; \
		$(HELM) lint "$$d" -f "$$d/ci/minimal-values.yaml" || exit 1; \
	done; \
	if [ $$found -eq 0 ]; then echo "$(CHARTS_DIR)/ 下还没有 chart，跳过"; fi

.PHONY: verify-charts
verify-charts: ## 对每个 chart 用 ci/*.yaml 执行 helm lint --strict 与 helm template，确认默认取值渲染失败、不含 CRD
	HELM="$(HELM)" bash "$(ROOT_DIR)/hack/verify-charts.sh"

##@ 发布（x86_64 离线包与官网，决定 R-3）

RELEASE_VERSION ?= $(VERSION)
RELEASE_CACHE ?= $(LOCALBIN)/release/cache
RELEASE_OUT ?= $(LOCALBIN)/release/out

.PHONY: release-fetch
release-fetch: ## 取齐离线包的上游制品到 $(RELEASE_CACHE)（hack/release/fetch-upstream.sh；可设 UPSTREAM_FILE_MIRROR、UPSTREAM_IMAGE_MIRROR）
	"$(ROOT_DIR)/hack/release/fetch-upstream.sh" "$(RELEASE_CACHE)"

.PHONY: release
release: ## 构建 x86_64 离线包与官网到 $(RELEASE_OUT)（make release RELEASE_VERSION=v0.3.0-alpha.1；先 make release-fetch）
	"$(ROOT_DIR)/hack/release/build.sh" --version "$(RELEASE_VERSION)" --cache "$(RELEASE_CACHE)" --out "$(RELEASE_OUT)"

.PHONY: website
website: ## 构建项目官网到 $(LOCALBIN)/website（hack/build-website.sh）
	"$(ROOT_DIR)/hack/build-website.sh" "$(LOCALBIN)/website" "$(RELEASE_VERSION)"

##@ 清理

.PHONY: clean
clean: ## 删除构建产物、覆盖率文件与控制台构建产物（保留 bin/ 下的工具）
	rm -f $(addprefix "$(LOCALBIN)"/,$(BINARIES) $(HOST_PROVIDER_BINARY))
	rm -rf "$(LOCALBIN)"/linux_* "$(IMAGE_STAGE_DIR)" "$(GOMOD_SNAPSHOT_DIR)"
	rm -f cover.out "$(API_DIR)/cover.out"
	@if [ -d "$(CONSOLE_DIR)" ]; then \
		find "$(CONSOLE_DIR)" -name node_modules -prune -o -type d -name dist -prune -exec rm -rf {} + ; \
	fi

.PHONY: clean-tools
clean-tools: ## 删除整个 bin/（含工具与 envtest 资产）
	@if [ -d "$(LOCALBIN)" ]; then chmod -R u+w "$(LOCALBIN)" && rm -rf "$(LOCALBIN)"; fi

$(LOCALBIN):
	mkdir -p "$(LOCALBIN)"

# go-install-tool 把 <模块路径>@<版本> 用 GOBIN=bin/ 安装为 bin/<名>-<版本>，
# 再让 bin/<名> 指向它；版本变化时自动重装。工具同样带 -trimpath 构建。
# $(1) 目标路径，$(2) 包路径，$(3) 版本。
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink "$(1)" 2>/dev/null)" = "$(notdir $(1))-$(3)" ] || { \
	set -e; \
	echo "安装 $(2)@$(3)"; \
	rm -f "$(1)"; \
	GOBIN="$(LOCALBIN)" $(GO) install -trimpath "$(2)@$(3)"; \
	mv "$(1)" "$(1)-$(3)"; \
}; \
ln -sf "$(notdir $(1))-$(3)" "$(1)"
endef

# 子系统的目标放在 mk/<名>.mk（计划 v0.3.0 §2.7：本文件归批次 0 与批次 4，其间各工作项不改它，
# 在自己的 mk 文件里加目标）。包含放在最后，mk 文件因此能用上面的全部变量与 go-install-tool；
# 要进 make ci-go 的检查用 GO_VERIFY_STEPS += <目标> 追加。按文件名排序后包含：GNU Make 3.81 与
# 3.82–4.2 的通配结果顺序不同。约定见 hack/README.md。
-include $(sort $(wildcard mk/*.mk))
