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

# 竞态检测与模糊测试冒烟（计划 v0.3.0 §5 检查点 0：CI 跑 go test -race ./internal/tunnel/local/... 与
# requestinfo 的模糊测试冒烟）。由根 Makefile 最后的 -include 读入，可以直接用那里的变量（GO 等）。
#
# 默认的 make test 不带 -race，模糊测试也只跑种子语料。并发契约的回归测试（本地隧道会话断开的
# TestDialRacesSessionEnd、requestid.BindSeq 的 TestBindSeqConcurrent）只有在 -race 下才查得出数据竞争，
# 解析器的不变式只有真跑模糊测试才会碰到种子以外的输入，所以这两项单独进 make ci-go。
#
# 两个列表是共用的挂接点：其他 mk 文件用 RACE_PKGS += <包> 与 FUZZ_TARGETS += <包>:<Fuzz 函数名>
# 追加（配方在执行时才展开，与包含顺序无关）。子系统有自己的 mk 文件时登记在那里（mk/observability.mk、
# mk/supplychain.mk、mk/identity.mk 等）；还没有 mk 文件的子系统先登记在本文件下面，分组写明出处。
#
# 模糊测试分两档（批次 1 之后有四十多个目标）：
#
#   - make test-fuzz（make ci-go 的一步，每个 PR 都跑）：FUZZ_TARGETS 每个跑 FUZZ_TIME，默认 10s。它是冒烟：
#     种子语料先全部跑一遍，再在种子附近变异一小段时间，查的是“改动让不变式在近旁的输入上失效”。四十多个
#     目标按 30s 跑要二十多分钟，CI 的 Go job 只有 40 分钟（还要跑 envtest、-race 等），所以每个 PR 只给 10s。
#   - make test-fuzz-long（给夜间任务的长跑）：FUZZ_TARGETS 加上只在长跑里跑的 FUZZ_LONG_TARGETS，每个跑
#     FUZZ_LONG_TIME，默认 2m（全部约一个半小时）。真正往远处找输入靠它。注意：现在还没有任何任务调用它——
#     计划 XK-41 定下的夜间命令（P4.3 接进 workflow，X1-17 的 x-nightly.yaml 是退路）不含它，.github/workflows
#     里也没有定时任务。接上之前 FUZZ_LONG_TARGETS 只跑种子语料（随 make test），其余目标每个 PR 只跑 FUZZ_TIME；
#     要往远处找就在本地手动跑。
#
# 两档都按 $(sort) 去重（两个 mk 文件登记了同一个目标时只跑一次），逐个目标串行跑，第一个失败就停下；
# 失败的输入由 go test 写进该包的 testdata/fuzz/<Fuzz 函数名>/，复现与修好后连同它一起提交，成为种子语料。
# api module 的目标写作 ./api/<包>:<Fuzz 函数名>，在 api 目录里跑：GOWORK=off 下根 module 不含它的包。

##@ 竞态检测与模糊测试（mk/race-fuzz.mk）

# 在 -race 下跑测试的包。
RACE_PKGS += ./internal/tunnel/local/... ./internal/requestid/...
# 主机 agent（X1-3a）：常驻 agent 与本机管理员命令同时改状态文件（state 的 TestConcurrentStores）、两个写者
# 同时追加日志（journal 的 TestConcurrentWriters），并发的正确性只有 -race 查得出。
RACE_PKGS += ./internal/hostagent/...

# 模糊测试冒烟：<包>:<Fuzz 函数名>。go test -fuzz 一次只接受一个包里的一个模糊测试，所以逐个跑。
FUZZ_TARGETS += ./internal/requestinfo:FuzzClassify ./internal/requestinfo:FuzzReplacedCallSites
# 集群生命周期（X1）：主机 agent 读的本机文件（状态、清单、配置、日志）可能被改坏或被本机别的进程写过；
# 主机执行库解析的 /etc/os-release、/proc/self/mountinfo、/proc/net/*、ARP 表、内核版本、iptables-save 与
# iproute2 的输出，以及 hub 下发的引导数据（kubeadm 的 cloud-config）与 Pod 里用户写的镜像名，都是不可信输入；
# providerID 也出现在成员集群的 Node 上。日志的 FuzzRecover 每次都 fsync，只在长跑里跑（FUZZ_LONG_TARGETS）。
FUZZ_TARGETS += ./internal/hostagent/state:FuzzDecode ./internal/hostagent/config:FuzzDecode \
	./internal/hostagent/inventory:FuzzDecode ./internal/hostagent/inventory:FuzzRuleIdentifier \
	./internal/hostagent/journal:FuzzVerify
FUZZ_TARGETS += ./internal/hostops:FuzzParseOSRelease ./internal/hostops:FuzzParseMountInfo \
	./internal/hostops:FuzzNormalizeImageRef ./internal/hostops/kubeadm:FuzzParseCloudConfig \
	./internal/hostops/preflight:FuzzParseProcNet ./internal/hostops/preflight:FuzzParseARP \
	./internal/hostops/preflight:FuzzParseKernelVersion \
	./internal/hostops/cleanup:FuzzParseMountInfo ./internal/hostops/cleanup:FuzzParseNetJSON
FUZZ_TARGETS += ./providers/host/api/v1alpha1:FuzzHostIDFromProviderID
# 交付（P1.4、P1.5）：agent 读到的内容分片不可信（摘要只防传输错误），规范化要幂等；应用器的核对与计划不能
# 因任意内容或被成员集群管理员改过的本地清单崩溃。BundleDeployment 的问题记录（api module）要过得了 CRD 的规则。
FUZZ_TARGETS += ./internal/delivery/content:FuzzDecode ./internal/delivery/content:FuzzCanonicalize \
	./internal/agent/apply:FuzzValidateAndPlan ./api/delivery/v1alpha1:FuzzNewBundleProblem
# 组件与信任（X3-W1、X3-W2）：仓库来的 chart manifest、Secret 里的 matr-registry 与 trust.json 都可能被写错或
# 被篡改，解析不能崩溃，接受的内容一定合规。
FUZZ_TARGETS += ./internal/agent/component:FuzzParseChartManifest ./internal/agent/component:FuzzRegistryFromSecret \
	./internal/agent/trust:FuzzParse
# 只在 make test-fuzz-long 里跑的目标（单次执行太慢，10s 里跑不出几轮）。
FUZZ_LONG_TARGETS += ./internal/hostagent/journal:FuzzRecover
# 暂时只跑种子语料的目标：模糊测试已经找到、还没修好的缺陷。放进 test-fuzz 会让每个 PR 随机失败，放进
# test-fuzz-long 又会挡住排在它后面的目标（第一个失败就停下）。它们仍算登记过：verify-fuzz-targets 认它们、
# 每次逐个打印出来，同时出现在 FUZZ_TARGETS 里时报错；种子语料照常随 make test 跑。修好之后把复现的输入作为
# 种子提交，从这里删掉，改登记进 FUZZ_TARGETS。每一项写明复现的输入与要修什么：
#
#   - ./internal/hostops/cleanup:FuzzParseIPTablesSave：ParseIPTablesSave 接受同一张表里重复声明的链，输入
#     "*a\n:0 0\n:0 -\nCOMMIT"、模式 "0" 时先声明为内置链（有策略）、再声明为用户链（策略 -），chainDeletion
#     于是对一条同时声明为内置链的链生成 -F/-X，违反“内置链从不匹配”。iptables-save 不会这样输出，但解析器
#     的契约是“解析错了的规则表上算出来的删除是错的，所以一律报错”：重复声明应当报错。
FUZZ_SEED_ONLY_TARGETS += ./internal/hostops/cleanup:FuzzParseIPTablesSave

# 每个模糊测试跑多久（go test -fuzztime 的写法）：每个 PR 的冒烟与长跑。
FUZZ_TIME ?= 10s
FUZZ_LONG_TIME ?= 2m

# $(call RACE_FUZZ_RUN,<目标列表>,<时长>)：逐个跑模糊测试（写成 define，配方里的 # 不被当成注释）。
define RACE_FUZZ_RUN
@set -e; for t in $(sort $(1)); do \
	pkg="$${t%%:*}"; fn="$${t#*:}"; dir=.; \
	case "$$pkg" in ./$(API_DIR)/*) dir="$(API_DIR)"; pkg="./$${pkg#./$(API_DIR)/}" ;; esac; \
	echo "(cd $$dir) $(GO) test -run '^\$$' -fuzz '^$$fn\$$' -fuzztime $(2) $$pkg"; \
	(cd "$$dir" && $(GO) test -run '^$$' -fuzz "^$$fn\$$" -fuzztime $(2) "$$pkg"); \
done
endef

# Linux 上 -race 需要 cgo：Makefile 的 CGO_ENABLED ?= 0 是给构建的，这里显式打开（CI 的 runner 自带 gcc）。
.PHONY: test-race
test-race: ## 以 -race 运行 RACE_PKGS 的测试（本地隧道的会话断开、requestid.BindSeq、主机 agent 的并发写等并发契约）
	CGO_ENABLED=1 $(GO) test -race $(RACE_PKGS)

.PHONY: test-fuzz
test-fuzz: ## 每个 PR 的模糊测试冒烟：FUZZ_TARGETS 的每个目标各跑 FUZZ_TIME（默认 10s）
	$(call RACE_FUZZ_RUN,$(FUZZ_TARGETS),$(FUZZ_TIME))

.PHONY: test-fuzz-long
test-fuzz-long: ## 模糊测试长跑（给夜间任务，还没有任务调用）：FUZZ_TARGETS 与 FUZZ_LONG_TARGETS 的每个目标各跑 FUZZ_LONG_TIME（默认 2m）
	$(call RACE_FUZZ_RUN,$(FUZZ_TARGETS) $(FUZZ_LONG_TARGETS),$(FUZZ_LONG_TIME))

# 批次 1 合入时有三十多个模糊测试没有登记，只在 make test 里跑种子语料（各工作项不拥有 mk 文件，登记留给了
# 别人）。verify-fuzz-targets 让漏登记在 CI 里失败，而不是悄悄少跑：
#
#   - 根 module 与 api module 里每个 func FuzzXxx 都在 FUZZ_TARGETS、FUZZ_LONG_TARGETS 或 FUZZ_SEED_ONLY_TARGETS 里；
#   - 反过来，登记的每个目标都对得上一个存在的模糊测试。写错的名字不会让 go test -fuzz 失败（它只打印
#     “no fuzz tests to fuzz” 后通过），所以要在这里查；
#   - 暂时只跑种子语料的目标不能同时在另两个列表里（修好后要从 FUZZ_SEED_ONLY_TARGETS 删掉），每次逐个打印。
#
# 只看 _test.go 文件里行首的 func FuzzXxx(（模糊测试只能写在测试文件里；与 go test 的规则相同，Fuzz 之后
# 不能紧跟小写字母，Fuzzy 之类不算）。扫根 module 里有 Go 代码的顶层目录与 api module；hack/ 也属于根 module
# （devpki、tools/gen-rbac 等都有测试）。不扫 testdata/ 与 third_party/（上游代码，有自己的 CI）。新加有 Go
# 代码的顶层目录时加到这里，否则那里的模糊测试漏登记也查不出来。
RACE_FUZZ_SCAN_DIRS := internal providers cmd test hack $(API_DIR)

.PHONY: verify-fuzz-targets
verify-fuzz-targets: ## 每个 func FuzzXxx 都登记过（FUZZ_TARGETS、FUZZ_LONG_TARGETS 或 FUZZ_SEED_ONLY_TARGETS），登记的目标也都存在
	@set -e; \
	found="$$(cd "$(ROOT_DIR)" && grep -rE -o --include='*_test.go' --exclude-dir=testdata \
			'^func Fuzz([A-Z0-9_][A-Za-z0-9_]*)?\(' $(RACE_FUZZ_SCAN_DIRS) \
		| sed -E 's|^(.*)/[^/]*_test\.go:func (Fuzz[A-Za-z0-9_]*)\($$|./\1:\2|' | sort -u)"; \
	fuzzed="$(sort $(FUZZ_TARGETS) $(FUZZ_LONG_TARGETS))"; \
	registered="$(sort $(FUZZ_TARGETS) $(FUZZ_LONG_TARGETS) $(FUZZ_SEED_ONLY_TARGETS))"; \
	status=0; \
	for t in $(sort $(FUZZ_SEED_ONLY_TARGETS)); do \
		case " $$fuzzed " in \
		*" $$t "*) echo "$${t} 同时在 FUZZ_SEED_ONLY_TARGETS 与 FUZZ_TARGETS/FUZZ_LONG_TARGETS 里：修好之后从前者删掉"; status=1 ;; \
		*) echo "警告：$${t} 暂时只跑种子语料（已知缺陷没修好，见 mk/race-fuzz.mk 的 FUZZ_SEED_ONLY_TARGETS）" ;; esac; \
	done; \
	for f in $$found; do \
		case " $$registered " in *" $$f "*) ;; \
		*) echo "模糊测试没有登记：$${f}（在子系统的 mk 文件里 FUZZ_TARGETS += $${f}）"; status=1 ;; esac; \
	done; \
	for t in $$registered; do \
		case " $$(echo $$found) " in *" $$t "*) ;; \
		*) echo "登记的模糊测试不存在：$${t}（包路径或函数名写错，或测试已删除）"; status=1 ;; esac; \
	done; \
	[ $$status -eq 0 ] || exit 1; \
	echo "模糊测试登记一致：$$(echo $$found | wc -w | tr -d ' ') 个"

GO_VERIFY_STEPS += test-race verify-fuzz-targets test-fuzz
