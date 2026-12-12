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

# 网关长连接运行时（internal/gateway/longconn；v0.3.0 计划 P1.6，检查点 1）挂到 mk/race-fuzz.mk 的两个
# 列表上：登记表、劫持包装与空闲计时的并发只有在 -race 下才查得出数据竞争；WebSocket 帧扫描器解析的是
# 客户端发来的字节（不可信输入），FuzzFrameScanner 对照一次解析全部字节的参考解析器。

RACE_PKGS += ./internal/gateway/longconn/...
FUZZ_TARGETS += ./internal/gateway/longconn:FuzzFrameScanner
