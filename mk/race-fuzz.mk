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
# 追加（配方在执行时才展开，与包含顺序无关）。

##@ 竞态检测与模糊测试（mk/race-fuzz.mk）

# 在 -race 下跑测试的包。
RACE_PKGS += ./internal/tunnel/local/... ./internal/requestid/...
# 模糊测试冒烟：<包>:<Fuzz 函数名>。go test -fuzz 一次只接受一个包里的一个模糊测试，所以逐个跑。
FUZZ_TARGETS += ./internal/requestinfo:FuzzClassify ./internal/requestinfo:FuzzReplacedCallSites
# 每个模糊测试跑多久（go test -fuzztime 的写法）。
FUZZ_TIME ?= 30s

# Linux 上 -race 需要 cgo：Makefile 的 CGO_ENABLED ?= 0 是给构建的，这里显式打开（CI 的 runner 自带 gcc）。
.PHONY: test-race
test-race: ## 以 -race 运行 RACE_PKGS 的测试（本地隧道的会话断开、requestid.BindSeq 等并发契约）
	CGO_ENABLED=1 $(GO) test -race $(RACE_PKGS)

.PHONY: test-fuzz
test-fuzz: ## 对 FUZZ_TARGETS 的每个模糊测试各跑 FUZZ_TIME（默认 30s；requestinfo 的 FuzzClassify 等）
	@set -e; for t in $(FUZZ_TARGETS); do \
		pkg="$${t%%:*}"; fn="$${t#*:}"; \
		echo "$(GO) test -run '^\$$' -fuzz '^$$fn\$$' -fuzztime $(FUZZ_TIME) $$pkg"; \
		$(GO) test -run '^$$' -fuzz "^$$fn\$$" -fuzztime $(FUZZ_TIME) "$$pkg"; \
	done

GO_VERIFY_STEPS += test-race test-fuzz
