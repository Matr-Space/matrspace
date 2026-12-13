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

# 内置组件（组件类 Bundle，扩展的阶段一形态；实现规格 X3）的检查。由根 Makefile 最后的 -include 读入，
# 可以直接用那里的变量（GO、ROOT_DIR、LOCALBIN 等）。
#
# - verify-agent-identities：身份 matr-installer 的字面量与“处理请求的模块的传递依赖里没有应用器”的
#   静态门禁（RFC 0002 §7.1，hack/verify-agent-identities.sh，后一条用 go list），进 make ci-go；
# - verify-helm-sdk：Helm 4 SDK 与本仓库钉的依赖（oras-go v2.7.1 高于 Helm v4.3.3 自己的 v2.6.2，MVS 取高）
#   一起编译 Helm 的 pkg/registry 与 pkg/action（实现规格 X3 风险 R1）。我们不调用 Helm 的仓库客户端，
#   但它随 pkg/action 链接进二进制，所以必须能编译、能过 vet；进 make ci-go；
# - test-components：只跑组件引擎的单元测试与 envtest（开发时的快速回路；make test 已包含它们）；
# - FUZZ_TARGETS 追加 release 身份核对与后渲染器的模糊测试（mk/race-fuzz.mk 的 make test-fuzz）。

##@ 内置组件（mk/components.mk）

COMPONENTS_PKGS := ./internal/delivery/... ./internal/agent/component/...

.PHONY: verify-agent-identities
verify-agent-identities: ## 检查 matr-installer 的字面量只在允许的包里、处理请求的模块不引用组件应用器（RFC 0002 §7.1）
	GO="$(GO)" bash "$(ROOT_DIR)/hack/verify-agent-identities.sh"

.PHONY: verify-helm-sdk
verify-helm-sdk: ## 以本仓库的依赖版本编译并 vet Helm 4 SDK 的 pkg/registry 与 pkg/action（oras-go 由 MVS 抬高，风险 R1）
	$(GO) build -mod=readonly helm.sh/helm/v4/pkg/registry/... helm.sh/helm/v4/pkg/action/...
	$(GO) vet -mod=readonly helm.sh/helm/v4/pkg/registry helm.sh/helm/v4/pkg/action

.PHONY: test-components
test-components: ## 运行组件引擎（internal/delivery、internal/agent/component）的单元测试与 envtest（先运行 make envtest）
	@assets="$$("$(SETUP_ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -i -p path 2>/dev/null)"; \
	KUBEBUILDER_ASSETS="$$assets" $(GO) test $(COMPONENTS_PKGS) -count=1

FUZZ_TARGETS += ./internal/delivery/componentname:FuzzCheckRelease ./internal/delivery/helmx:FuzzPostRenderer

GO_VERIFY_STEPS += verify-agent-identities verify-helm-sdk
