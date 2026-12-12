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

# 远端隧道的竞争回归用例（计划 v0.3.0 P1.2 与检查点 1；多集群规格 §7.1“go test -race ./internal/tunnel/...
# 单列一个 CI 步骤（-count=3）”；RFC 0002 §9.2 第 3 条：上游库内部的竞争在包装层规避、并有回归用例常驻 CI）。
# 由根 Makefile 最后的 -include 读入，可以直接用那里的变量（GO 等）。
#
# 回归用例：#269 时序的启停（TestConnectorCancelNoRace）、ping/pong 处理函数的写超时竞争（TestPingPongNoRace、
# TestPingPongNoRacePeer，两端各跑两个以上的 ping 周期）、并发断连压测（TestStressConcurrentDisconnect）。它们只有
# 在 -race 下才查得出数据竞争；默认的 make test 不带 -race，所以单列在这里，-count=3 让与时序有关的竞争多几次
# 机会出现。只用上游库的复现用例（MATR_TUNNEL_UPSTREAM_REPRO=1）不在这里跑：它们在 v0.6.2 上本来就报竞争。

##@ 远端隧道（mk/tunnel.mk）

TUNNEL_RACE_PKGS := ./internal/tunnel/...
TUNNEL_RACE_COUNT ?= 3

# Linux 上 -race 需要 cgo：Makefile 的 CGO_ENABLED ?= 0 是给构建的，这里显式打开（CI 的 runner 自带 gcc）。
.PHONY: test-race-tunnel
test-race-tunnel: ## 以 -race -count=3 运行隧道的全部测试（remotedialer 包装层的竞争回归用例，约 2–3 分钟）
	CGO_ENABLED=1 $(GO) test -race -count=$(TUNNEL_RACE_COUNT) -timeout 15m $(TUNNEL_RACE_PKGS)

GO_VERIFY_STEPS += test-race-tunnel

# 会话登记行的解析器（peer 链路上收到的 "+ <集群 ID>"）读的是另一个副本送来的字节，跑模糊测试冒烟。
FUZZ_TARGETS += ./internal/tunnel/remote:FuzzParseRegistryLine

# third_party/remotedialer 是 remotedialer v0.6.2 的补丁版（go.mod 的 replace；补丁与换版本的步骤见那里的
# MATRSPACE.md）。verify-remotedialer-fork 核对：
#
#   - 上游 v0.6.2（经 go mod download 取得，哈希须与这里钉住的 REMOTEDIALER_UPSTREAM_SUM 相同）根包与 metrics
#     子包的文件、go.mod、go.sum、LICENSE、README.md 一个不少；
#   - 除 REMOTEDIALER_PATCHED 外与上游逐字节相同，REMOTEDIALER_PATCHED 确实与上游不同（清单不过时）；
#   - 除此之外只多出 REMOTEDIALER_ADDED；
#   - 以 -race 跑该目录的 vet 与测试（上游的测试与补丁的回归用例）。它是嵌套的模块，根模块的 ./... 不含它；
#     它不在工作区里（根 Makefile 已导出 GOWORK=off），-mod=readonly 不让 go 命令改写它的 go.mod 与 go.sum。
#
# 取上游时要在根模块之外（根模块的 replace 指向本目录）：在 bin/ 下放一个只有 go.mod 的空模块，在那里下载。
REMOTEDIALER_FORK := third_party/remotedialer
REMOTEDIALER_UPSTREAM := github.com/rancher/remotedialer@v0.6.2
REMOTEDIALER_UPSTREAM_SUM := h1:H3NpVN5kSFK1GbNNlqphfLtJXnRbGp+5wowqo8mSwVI=
REMOTEDIALER_PATCHED := back_pressure.go connection.go
REMOTEDIALER_ADDED := MATRSPACE.md matrspace_patch_test.go
REMOTEDIALER_PROBE := $(LOCALBIN)/remotedialer-upstream

.PHONY: verify-remotedialer-fork
verify-remotedialer-fork: | $(LOCALBIN) ## 核对 third_party/remotedialer 只在声明的文件上偏离上游 v0.6.2，并以 -race 跑它的测试
	@set -e; mkdir -p "$(REMOTEDIALER_PROBE)"; \
	printf 'module matr.invalid/remotedialer-upstream\n\ngo 1.27.3\n' > "$(REMOTEDIALER_PROBE)/go.mod"; \
	json="$$(cd "$(REMOTEDIALER_PROBE)" && GOFLAGS=-mod=mod $(GO) mod download -json $(REMOTEDIALER_UPSTREAM))"; \
	up="$$(printf '%s\n' "$$json" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",*$$/\1/p')"; \
	sum="$$(printf '%s\n' "$$json" | sed -n 's/^[[:space:]]*"Sum": "\(.*\)",*$$/\1/p')"; \
	if [ "$$sum" != "$(REMOTEDIALER_UPSTREAM_SUM)" ] || [ ! -d "$$up" ]; then \
		echo "取不到 $(REMOTEDIALER_UPSTREAM)，或哈希 $$sum 不是 $(REMOTEDIALER_UPSTREAM_SUM)"; exit 1; fi; \
	status=0; \
	for f in $$(cd "$$up" && ls *.go go.mod go.sum LICENSE README.md metrics/*.go); do \
		case " $(REMOTEDIALER_PATCHED) " in \
		*" $$f "*) if cmp -s "$$up/$$f" "$(REMOTEDIALER_FORK)/$$f"; then echo "声明为补丁、却与上游相同：$$f"; status=1; fi ;; \
		*) if ! cmp -s "$$up/$$f" "$(REMOTEDIALER_FORK)/$$f"; then echo "与上游 v0.6.2 不同或缺失：$$f"; status=1; fi ;; \
		esac; \
	done; \
	for f in $$(cd "$(REMOTEDIALER_FORK)" && find . -type f | sed 's|^\./||'); do \
		case " $(REMOTEDIALER_ADDED) " in *" $$f "*) continue ;; esac; \
		if [ ! -f "$$up/$$f" ]; then echo "上游没有、也没有声明的文件：$$f"; status=1; fi; \
	done; \
	if [ $$status -ne 0 ]; then echo "$(REMOTEDIALER_FORK) 与声明不符（见 $(REMOTEDIALER_FORK)/MATRSPACE.md）"; exit 1; fi; \
	echo "$(REMOTEDIALER_FORK)：只在 $(REMOTEDIALER_PATCHED) 上偏离 $(REMOTEDIALER_UPSTREAM)"
	cd $(REMOTEDIALER_FORK) && GOFLAGS=-mod=readonly $(GO) vet ./...
	cd $(REMOTEDIALER_FORK) && GOFLAGS=-mod=readonly CGO_ENABLED=1 $(GO) test -race -count=1 ./...

GO_VERIFY_STEPS += verify-remotedialer-fork
