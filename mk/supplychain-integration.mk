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

# 供应链集成测试（实现规格 supplychain §17.2；计划 v0.3.0 检查点 1 的 CI job supplychain，SC-W16 提前做的一部分）。
# 由根 Makefile 最后的 -include 读入，可以直接用那里的变量（GO、GOLANGCI_LINT、DOCKER、LOCALBIN 等）。
# mk/supplychain.mk 归另一个工作项，这里另起一个文件。
#
#   - test-integration-supplychain：真实的 zot v2.1.24、distribution 3.x（容器，按 digest 钉住）与 cosign v3.1.6
#     （下载上游发布的二进制，按 sha256 钉住）上跑 test/integration/supplychain（构建标签 integration）。要 docker，
#     CI 的 supplychain job 调用它；不进 make ci-go（拉镜像与等 zot 回收要十分钟上下）。
#   - verify-integration-supplychain：只编译、vet、lint 带 integration 标签的测试，不要 docker，进 make ci-go，
#     免得默认构建看不到的这些文件随依赖的 API 变化悄悄坏掉。

##@ 供应链集成测试（mk/supplychain-integration.mk）

INTEGRATION_TAGS := integration
SUPPLYCHAIN_INTEGRATION_PKGS := ./test/integration/supplychain/...
SUPPLYCHAIN_INTEGRATION_TIMEOUT ?= 30m

# cosign 只用于互通测试，不随发行物分发（实现规格 supplychain §16）。下载上游发布的单个二进制，按下面的 sha256 校验后
# 放进 bin/cosign-<版本>，bin/cosign 指向它。四个 sha256 逐字取自上游随该版本发布的校验和文件
#   https://github.com/sigstore/cosign/releases/download/v3.1.6/cosign_checksums.txt
# （该文件本身的 sha256 为 b49a1a585b46c225a951e4138da2a233cdd2396867b5aeaa13f6405e7968281d，2026-12-13 下载；与 GitHub
# 发布 API 给每个资产记的 digest 一致）。升级时按同样的办法从新版本的 cosign_checksums.txt 取，不要自己算。
COSIGN_VERSION ?= v3.1.6
COSIGN_SHA256_linux_amd64 := 318a99ade4156a0c4113aa983b46c0a0830fa7896a096c63121ee47b610a94c6
COSIGN_SHA256_linux_arm64 := bbb2ebc765f483cf9fac42da8763dddc2b55b350ee12ea0c44a520a6d6d52334
COSIGN_SHA256_darwin_amd64 := a91eebd5824c1d40a2f3fb730a65f470ec0acf99e5c63dc7b79c322eeb9b5549
COSIGN_SHA256_darwin_arm64 := 0ce6045c42e9f21427b3a8b70d54b130ca35cdd88a38358cc303fc6fec7366ba
# 访问不了 github.com 时换成按同样路径提供发布资产的镜像站（.../<版本>/cosign-<系统>-<架构>）；sha256 不变。
COSIGN_DOWNLOAD_BASE ?= https://github.com/sigstore/cosign/releases/download
COSIGN ?= $(LOCALBIN)/cosign
# 递归展开：只有用到 cosign 目标时才调用 go env。
COSIGN_PLATFORM = $(shell $(GO) env GOHOSTOS)_$(shell $(GO) env GOHOSTARCH)

# 集成测试的镜像（zot、distribution）按 digest 钉在 test/integration/supplychain/registries_test.go 里；访问不了
# ghcr.io 时设 MATR_INTEGRATION_IMAGE_MIRROR=<镜像站前缀>（如 ghcr.m.daocloud.io），digest 不变，docker 按 digest 校验。
MATR_INTEGRATION_IMAGE_MIRROR ?=

.PHONY: cosign
cosign: | $(LOCALBIN) ## 下载 cosign $(COSIGN_VERSION) 到 bin/（上游发布的二进制，按 sha256 校验；只用于互通测试）
	@set -e; plat="$(COSIGN_PLATFORM)"; \
	case "$$plat" in \
		linux_amd64) want="$(COSIGN_SHA256_linux_amd64)" ;; \
		linux_arm64) want="$(COSIGN_SHA256_linux_arm64)" ;; \
		darwin_amd64) want="$(COSIGN_SHA256_darwin_amd64)" ;; \
		darwin_arm64) want="$(COSIGN_SHA256_darwin_arm64)" ;; \
		*) echo "cosign $(COSIGN_VERSION)：没有钉住 $$plat 的 sha256"; exit 1 ;; \
	esac; \
	bin="$(LOCALBIN)/cosign-$(COSIGN_VERSION)"; \
	sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$$1" | cut -d' ' -f1; else shasum -a 256 "$$1" | cut -d' ' -f1; fi; }; \
	if [ -f "$$bin" ] && [ "$$(sum "$$bin")" = "$$want" ]; then :; else \
		f="cosign-$$(echo "$$plat" | tr _ -)"; tmp="$$bin.download"; rm -f "$$tmp"; \
		echo "下载 $(COSIGN_DOWNLOAD_BASE)/$(COSIGN_VERSION)/$$f"; \
		curl -fsSL --retry 3 -o "$$tmp" "$(COSIGN_DOWNLOAD_BASE)/$(COSIGN_VERSION)/$$f"; \
		got="$$(sum "$$tmp")"; \
		if [ "$$got" != "$$want" ]; then rm -f "$$tmp"; echo "$$f 的 sha256 是 $$got，不是钉住的 $$want"; exit 1; fi; \
		chmod 0755 "$$tmp"; mv "$$tmp" "$$bin"; \
	fi; \
	ln -sf "cosign-$(COSIGN_VERSION)" "$(LOCALBIN)/cosign"; \
	"$(LOCALBIN)/cosign" version 2>/dev/null | grep -E '^GitVersion' || true

# MATR_REQUIRE_INTEGRATION=1：docker 或 cosign 不可用时失败而不是跳过（CI 用它保证这些用例一定真跑）。
.PHONY: test-integration-supplychain
test-integration-supplychain: cosign ## 在真实的 zot、distribution 与 cosign 上跑供应链集成测试（要 docker；-tags integration）
	MATR_INTEGRATION_COSIGN="$(COSIGN)" MATR_INTEGRATION_DOCKER="$(DOCKER)" \
	MATR_INTEGRATION_IMAGE_MIRROR="$(MATR_INTEGRATION_IMAGE_MIRROR)" \
		$(GO) test -tags $(INTEGRATION_TAGS) $(SUPPLYCHAIN_INTEGRATION_PKGS) -count=1 -v -timeout $(SUPPLYCHAIN_INTEGRATION_TIMEOUT)

.PHONY: verify-integration-supplychain
verify-integration-supplychain: ## 带 integration 标签对 test/integration/supplychain 做导入检查、vet 与 lint（不运行，不要 docker）
	$(GO) list -mod=readonly -deps -test -tags $(INTEGRATION_TAGS) $(SUPPLYCHAIN_INTEGRATION_PKGS) >/dev/null
	$(GO) vet -tags $(INTEGRATION_TAGS) $(SUPPLYCHAIN_INTEGRATION_PKGS)
	GOFLAGS=-mod=readonly $(GOLANGCI_LINT) run --build-tags $(INTEGRATION_TAGS) $(SUPPLYCHAIN_INTEGRATION_PKGS)

GO_VERIFY_STEPS += verify-integration-supplychain
