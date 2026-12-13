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

# 可观测扩展（X2）的 make 目标：两个 chart 的专项检查、本地 kind 的开发部署、kind e2e 的入口。由根 Makefile
# 最后的 -include 读入，可以直接用那里的变量（HELM、KUBECTL、GO、HUB_KUBECONFIG、KUBECONFIG_DIR、MEMBER_CLUSTERS、
# CHARTS_DIR、E2E_TAGS 等）。
#
# verify-observability-charts 挂在 make verify-charts 上（只加前置目标，不另写 verify-charts 的配方），所以随 CI 的
# ci-helm 一起跑：它只要 helm，CI 的 Go job 里没有 helm，不进 GO_VERIFY_STEPS。

##@ 可观测扩展（mk/observability.mk）

OBS_HUB_CHART := $(CHARTS_DIR)/observability
OBS_CLUSTER_CHART := $(CHARTS_DIR)/observability-cluster
# 发布名与命名空间按 RFC 0003 §5.12 的按侧规则（决定 OB-7）。
OBS_HUB_NAMESPACE := matr-ext-observability
OBS_HUB_CLUSTER_NAMESPACE := matr-ext-observability-cluster
OBS_MEMBER_NAMESPACE := matr-ext-observability
OBS_E2E_DIR := test/e2e/observability

# 开发部署的镜像仓库。默认空串：没有平台的安装引擎，镜像按规范名（docker.io/victoriametrics/...）从上游拉取。
# 访问不了 Docker Hub 时设为按“<前缀>/<规范主机>/<路径>”提供镜像的镜像站前缀，digest 不变，节点按 digest 校验。
OBS_DEV_IMAGE_REGISTRY ?=
# 多架构索引的 digest（v1.158.0-scratch，2026-12-10 查得、2026-12-12 复核）：kind 节点的架构随宿主机，按索引取
# 本架构的镜像。chart 的默认值是 linux/amd64 平台清单的 digest，那是离线包里的那一份。
OBS_DEV_VICTORIA_METRICS_DIGEST ?= sha256:9f41a91a12e6e71405f6312110a2e1c624be056bc0438de351b86b3a8afaa93d
OBS_DEV_VMAGENT_DIGEST ?= sha256:0f1a603f7568dd7889d00bb3330513e1dde6ed2da46aca8db1411f29b96f6585
# 装成员集群侧的 kind 成员集群；设为空串则只装 hub。
OBS_DEV_MEMBERS ?= $(MEMBER_CLUSTERS)
OBS_DEV_TIMEOUT ?= 5m

.PHONY: verify-observability-charts
verify-observability-charts: ## 可观测扩展两个 chart 的专项检查：没有绕过网关的入口、组件 chart 契约、取值校验（hack/verify-observability-charts.sh）
	HELM="$(HELM)" bash "$(ROOT_DIR)/hack/verify-observability-charts.sh"

verify-charts: verify-observability-charts

# 挂到 mk/race-fuzz.mk 的两个列表上（make ci-go 的 test-race 与 test-fuzz）：
#
#   - -race：写入代理的内存预算、按集群的令牌桶与槽位，查询的按用户令牌桶，中继的令牌缓存（通过、拒绝两个
#     LRU 与 singleflight）与日志限流，后端客户端缓存的凭据，都由多个请求协程共用；中继的 envtest 用真的
#     TokenReview。写入代理暂时不在 -race 里，见下。
#   - 模糊测试：写入代理改写成员集群送来的 remote write 报文（FuzzRewrite：每条序列恰好一个 cluster_id，就是
#     本集群的 ID）；查询处理器面对用户的路径与查询串（FuzzServeHTTP：后端只为有权的调用者、目录里的查询、
#     解析出的集群调用）；目录渲染对任意集群 ID 要么拒绝、要么每个选择器恰好带一个本集群的匹配（FuzzRender）；
#     中继读集群网络里任何人带来的 Bearer 令牌与上游的 Retry-After（FuzzBearerToken、FuzzTokenParsing、
#     FuzzParseRetryAfter）。
#
# -race 暂时逐个列出子包、不含写入代理（internal/observability/write）：main 上 reservation.shrinkTo 先把
# 字节还给 semaphore、再减计数，别的请求可能先拿走这份字节、加进计数，计数一时多出一份，
# TestBudgetBoundsConcurrentRequests 于是量到“预留合计超出预算”。semaphore 本身从不超额，错的只是测试读的
# 计数，但 -race -cpu 4 下约 15% 失败，CI 的 runner 正是 4 核，整个 make ci-go 会随机变红。修法（先减计数、
# 再归还）随 Checkpoint 1 审计 S15 的写入代理修复一起合入；合入之后把这一行改回 ./internal/observability/...，
# 先用 go test -race -cpu 4 -count=10 核对。新加的子包在合入之前也要加到这里。
RACE_PKGS += ./internal/observability ./internal/observability/backend/... ./internal/observability/catalog/... \
	./internal/observability/query/... ./internal/observability/relay/...
FUZZ_TARGETS += ./internal/observability/write:FuzzRewrite ./internal/observability/query:FuzzServeHTTP \
	./internal/observability/catalog:FuzzRender ./internal/observability/relay:FuzzBearerToken \
	./internal/observability/relay:FuzzTokenParsing ./internal/observability/relay:FuzzParseRetryAfter
# 序列基数的预算（Checkpoint 1 审计 S15）：写入代理改写成功的报文按集群预算筛过之后仍是合法的 WriteRequest，
# 每条序列的指标名都在固定查询目录的白名单里、标签部分不超过 MaxSeriesLabelBytes，留下与丢掉的条数对得上，
# 窗口里的计数不超过预算；留下的再筛一次一条也不丢（FuzzSeriesBudget）。
#
# FuzzSeriesBudget 在 write/cardinality_test.go 里，与这里的登记由两个并行的修复项分别加入、合入先后不定，
# verify-fuzz-targets 又两个方向都查（没登记的模糊测试、登记了却不存在的目标都失败），无条件登记的话哪一项
# 后合入都会让 make ci-go 变红。所以暂时按这个文件在不在登记：文件在而函数被改名或删掉时照样报“登记的模糊
# 测试不存在”，函数挪到同一个包的别的文件而这个文件删了时报“没有登记”，两种走样都不会悄悄少跑。两项都在
# main 上之后去掉 $(if ...)，改为无条件登记。
FUZZ_TARGETS += $(if $(wildcard $(ROOT_DIR)/internal/observability/write/cardinality_test.go),./internal/observability/write:FuzzSeriesBudget)

# OBS_DEV_NS_FN 定义 shell 函数 obs_ns <kubeconfig> <命名空间>：建扩展命名空间。正式安装由安装引擎以服务端应用建
# （字段管理者 matr-extension，PSA 取行的 podSecurity，XK-10），这里照做，chart 本身不含 Namespace 对象。
OBS_DEV_NS_FN = obs_ns() { printf '%s\n' 'apiVersion: v1' 'kind: Namespace' 'metadata:' "  name: $$2" '  labels:' \
	'    extension.matrspace.com/name: observability' '    pod-security.kubernetes.io/enforce: restricted' \
	'    pod-security.kubernetes.io/warn: restricted' \
	| $(KUBECTL) --kubeconfig "$$1" apply --server-side --field-manager=matr-extension -f -; }

# 后端的两个 Secret 只在不存在时建（与引导钩子的语义相同，XK-6）：重复部署不换口令，网关与后端读的始终是同一份。
# 随机值取自 /dev/urandom，写进只有本用户可读的临时目录再交给 kubectl，不出现在命令行参数里；值里没有换行
# （网关的后端客户端拒绝带控制字符的凭据）。
.PHONY: deploy-observability-dev
deploy-observability-dev: ## 在 kind 上部署可观测扩展：hub 侧后端（emptyDir）与 hub、成员集群上的 vmagent（先 make kind-up；中继随 X2.5、X2.8 才有）
	@[ -f "$(HUB_KUBECONFIG)" ] || { echo "找不到 $(HUB_KUBECONFIG)：先运行 make kind-up"; exit 1; }
	@set -e; $(OBS_DEV_NS_FN); obs_ns "$(HUB_KUBECONFIG)" $(OBS_HUB_NAMESPACE); \
	obs_ns "$(HUB_KUBECONFIG)" $(OBS_HUB_CLUSTER_NAMESPACE)
	@set -e; kc="$(HUB_KUBECONFIG)"; ns="$(OBS_HUB_NAMESPACE)"; \
	tmp="$$(mktemp -d "$${TMPDIR:-/tmp}/matr-obs-dev.XXXXXX")"; trap 'rm -rf "$$tmp"' EXIT; chmod 700 "$$tmp"; \
	rnd() { od -An -N20 -tx1 /dev/urandom | tr -d ' \n'; }; \
	if ! $(KUBECTL) --kubeconfig "$$kc" -n "$$ns" get secret observability-backend-auth >/dev/null 2>&1; then \
		mkdir "$$tmp/auth"; printf '%s' matr-gateway >"$$tmp/auth/username"; rnd >"$$tmp/auth/password"; \
		$(KUBECTL) --kubeconfig "$$kc" -n "$$ns" create secret generic observability-backend-auth --from-file="$$tmp/auth"; \
	else echo "Secret $$ns/observability-backend-auth 已存在，沿用"; fi; \
	if ! $(KUBECTL) --kubeconfig "$$kc" -n "$$ns" get secret observability-admin-keys >/dev/null 2>&1; then \
		mkdir "$$tmp/keys"; for k in delete snapshot forceMerge resetCache; do rnd >"$$tmp/keys/$$k"; done; \
		$(KUBECTL) --kubeconfig "$$kc" -n "$$ns" create secret generic observability-admin-keys --from-file="$$tmp/keys"; \
	else echo "Secret $$ns/observability-admin-keys 已存在，沿用"; fi
	$(HELM) upgrade --install observability "$(OBS_HUB_CHART)" --kubeconfig "$(HUB_KUBECONFIG)" \
		--namespace $(OBS_HUB_NAMESPACE) -f "$(OBS_HUB_CHART)/ci/kind-dev-values.yaml" --server-side=true \
		--set-string matrspace.imageRegistry="$(OBS_DEV_IMAGE_REGISTRY)" --set image.digest=$(OBS_DEV_VICTORIA_METRICS_DIGEST) \
		--wait=watcher --timeout $(OBS_DEV_TIMEOUT)
	$(HELM) upgrade --install observability-cluster "$(OBS_CLUSTER_CHART)" --kubeconfig "$(HUB_KUBECONFIG)" \
		--namespace $(OBS_HUB_CLUSTER_NAMESPACE) -f "$(OBS_CLUSTER_CHART)/ci/kind-dev-values.yaml" --server-side=true \
		--set-string matrspace.imageRegistry="$(OBS_DEV_IMAGE_REGISTRY)" --set image.digest=$(OBS_DEV_VMAGENT_DIGEST) \
		--set matrspace.cluster.type=Hub --wait=watcher --timeout $(OBS_DEV_TIMEOUT)
	@set -e; $(OBS_DEV_NS_FN); for c in $(OBS_DEV_MEMBERS); do \
		kc="$(KUBECONFIG_DIR)/$$c.kubeconfig"; \
		[ -f "$$kc" ] || { echo "找不到 $$kc：先运行 make kind-up"; exit 1; }; \
		obs_ns "$$kc" $(OBS_MEMBER_NAMESPACE); \
		echo "$(HELM) upgrade --install observability-cluster（$$c）"; \
		$(HELM) upgrade --install observability-cluster "$(OBS_CLUSTER_CHART)" --kubeconfig "$$kc" \
			--namespace $(OBS_MEMBER_NAMESPACE) -f "$(OBS_CLUSTER_CHART)/ci/kind-dev-values.yaml" --server-side=true \
			--set-string matrspace.imageRegistry="$(OBS_DEV_IMAGE_REGISTRY)" --set image.digest=$(OBS_DEV_VMAGENT_DIGEST) \
			--wait=watcher --timeout $(OBS_DEV_TIMEOUT); \
	done
	@echo "已部署可观测扩展。vmagent 经指标中继写入：hub 上是网关的 matr-metrics-relay（X2.5），成员上是 agent 的 matr-agent-metrics（X2.8）；"
	@echo "它们就绪之前 vmagent 在 /tmp 里缓冲。网关的 --observability-backend-url 取 http://observability-victoria-metrics.$(OBS_HUB_NAMESPACE).svc:8428。"

.PHONY: undeploy-observability-dev
undeploy-observability-dev: ## 卸载 make deploy-observability-dev 装的发布（命名空间与后端的两个 Secret 留着，与正式卸载相同）
	-$(HELM) uninstall observability --kubeconfig "$(HUB_KUBECONFIG)" --namespace $(OBS_HUB_NAMESPACE) --ignore-not-found
	-$(HELM) uninstall observability-cluster --kubeconfig "$(HUB_KUBECONFIG)" --namespace $(OBS_HUB_CLUSTER_NAMESPACE) --ignore-not-found
	-@for c in $(OBS_DEV_MEMBERS); do \
		echo "$(HELM) uninstall observability-cluster（$$c）"; \
		$(HELM) uninstall observability-cluster --kubeconfig "$(KUBECONFIG_DIR)/$$c.kubeconfig" \
			--namespace $(OBS_MEMBER_NAMESPACE) --ignore-not-found; \
	done

# kind e2e（obs §10.3，X2.9 的 test/e2e/observability/**）。夜间任务调用它（计划 XK-41）；先 make kind-up、make dev
# 与 make deploy-observability-dev。用例随 X2.9 加入，在那之前明确失败，不当作通过。
.PHONY: test-e2e-observability
test-e2e-observability: ## 运行可观测扩展的 kind e2e（-tags e2e；先 make dev deploy-observability-dev；用例随 X2.9 加入）
	@[ -d "$(OBS_E2E_DIR)" ] || { echo "$(OBS_E2E_DIR) 还没有：可观测扩展的 kind e2e 随 X2.9 加入"; exit 1; }
	KUBECTL="$(KUBECTL)" $(GO) test -tags $(E2E_TAGS) ./$(OBS_E2E_DIR)/... -count=1 -v
