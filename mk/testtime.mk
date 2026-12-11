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

# 测试时间构建（internal/timescale，构建标签 matrtesttime；RFC 0002 §4.4 末）的检查。
# 由根 Makefile 最后的 -include 读入，可以直接用那里的变量（GO、GOLANGCI_LINT、ROOT_DIR 等）。
#
# 默认的 vet、lint、test 不带这个标签，带标签的文件（internal/timescale 里的 *_testtime*.go）
# 只在这里编译与检查。带这个构建约束的源文件只能在 internal/timescale/ 里：其余包只调用
# timescale.Scale、Factor 与 Enabled，在两种构建里都参与编译，所以这里只对 internal/timescale 跑。
# 发行物不是测试时间构建由 make verify-binaries 检查（hack/verify-binaries.sh）。

##@ 测试时间构建（mk/testtime.mk）

TEST_TIME_TAGS := matrtesttime
TEST_TIME_PKGS := ./internal/timescale/...

.PHONY: verify-testtime
verify-testtime: ## 带 matrtesttime 标签对 internal/timescale 运行导入检查、vet、lint、test；该构建约束只在 internal/timescale/ 里
	@hits="$$(grep -rlE --include='*.go' --exclude-dir=.git --exclude-dir=.claude --exclude-dir=bin --exclude-dir=node_modules \
		'^//go:build .*$(TEST_TIME_TAGS)' . | grep -v '^\./internal/timescale/' || true)"; \
	if [ -n "$$hits" ]; then \
		echo "构建约束 $(TEST_TIME_TAGS) 只能出现在 internal/timescale/ 里："; echo "$$hits"; exit 1; \
	fi
	$(GO) list -mod=readonly -deps -test -tags $(TEST_TIME_TAGS) $(TEST_TIME_PKGS) >/dev/null
	$(GO) vet -tags $(TEST_TIME_TAGS) $(TEST_TIME_PKGS)
	$(GOLANGCI_LINT) run --build-tags $(TEST_TIME_TAGS) $(TEST_TIME_PKGS)
	$(GO) test -tags $(TEST_TIME_TAGS) $(TEST_TIME_PKGS)

GO_VERIFY_STEPS += verify-testtime
