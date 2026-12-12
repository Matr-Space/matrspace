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

# RBAC 编译器（internal/rbac/compile，集成计划 P1.3）的模糊测试冒烟：编出的每条规则都经过规范化，它要与输入
# 授出完全相同的权限。挂到 mk/race-fuzz.mk 的 test-fuzz 上（make ci-go 的一步），每次跑 FUZZ_TIME。

FUZZ_TARGETS += ./internal/rbac/compile:FuzzCanonical
