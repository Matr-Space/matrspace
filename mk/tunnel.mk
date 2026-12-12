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
