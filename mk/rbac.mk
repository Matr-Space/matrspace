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

# RBAC 规则表在内核 chart 里的副本（集成计划 v0.3.0 K18、K28、K29）。由根 Makefile 最后的 -include 读入，
# 可以直接用那里的变量（GO、BOILERPLATE、GENERATED_DIRS 等）。
#
# hack/tools/gen-rbac 把 internal/rbac/ceiling 里的表写成 chart 的 templates/generated/_ceiling.tpl（助手
# matrspace.nonSensitiveRead）、files/hub-console-ceiling-rules.yaml 与 files/tenant-ceiling-rules.yaml。
# 这里把它挂到 make generate 上（只加前置目标，不另写 generate 的配方），并把 templates/generated 加进
# make verify-generate 比对的目录；files/ 本来就在里面。

##@ RBAC 规则表（mk/rbac.mk）

RBAC_CHART_DIR := charts/matrspace

.PHONY: generate-rbac
generate-rbac: ## 从 internal/rbac/ceiling 生成内核 chart 里的上限规则与 matrspace.nonSensitiveRead 助手（make generate 的一部分）
	$(GO) run ./hack/tools/gen-rbac --chart-dir "$(RBAC_CHART_DIR)" --boilerplate "$(BOILERPLATE)"

generate: generate-rbac

GENERATED_DIRS += $(RBAC_CHART_DIR)/templates/generated
