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

# 供应链（计划 v0.3.0 P1.8：版本清单、mirror、stage）挂到 mk/race-fuzz.mk 的两个列表上。由根 Makefile
# 最后的 -include 读入；列表在配方执行时才展开，与包含顺序无关。
#
#   - 模糊测试冒烟：版本清单的严格解码（FuzzDecode，签过名的 JSON 也会被 jq 等别的读者读，解码不能有歧义）
#     与离线包里 tar 层的解包（FuzzUntar，解出的只能是目标目录里的普通文件与目录）。
#   - -race：mirror 的推送与核对按 --parallel 并发处理制品，报告与共用的“已核对 blob”记录由多个 goroutine 写。

FUZZ_TARGETS += ./internal/supplychain/manifest:FuzzDecode ./internal/supplychain/stage:FuzzUntar
RACE_PKGS += ./internal/supplychain/mirror/...
