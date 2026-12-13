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

# 身份缓存、撤销列表与认证源（v0.3.0 计划 P1.7）挂到 mk/race-fuzz.mk 的两个列表上：
#
#   - 新鲜度的 Tracker 与撤销列表的索引由 informer 的处理协程写、请求协程读，并发只有 -race 查得出；
#   - 认证源的 then 参数与会话 cookie 都是浏览器带来的不可信输入，模糊测试的不变式是“接受的 then 只能
#     解析到认证源自己的授权端点”“解得开的 cookie 只能是本源用同一把密钥写的”。
RACE_PKGS += ./internal/cachefresh/... ./internal/authserver/revocation/...
# 登录限速（Checkpoint 1 审计 S8）：检查与占位是一步，在途计数与 Attempt 的状态都由 Limiter 的锁保护，
# TestConcurrentBeginReservesAtomically 的并发契约只有 -race 查得出。-race 下约 2 秒。authserver 与
# authorigin 两个包不放进来：它们的测试真算 PBKDF2，-race 下要几分钟。
RACE_PKGS += ./internal/authserver/loginlimit/...
FUZZ_TARGETS += ./internal/authserver/authorigin:FuzzSafeAuthThen ./internal/authserver/authorigin:FuzzCookieDecode

# 集群入网（P1.1）挂到同一个列表上：join token 与恢复令牌、续期的持有证明（Enrollment 的 spec.proof）与 CSR 都由
# agent 送来，是不可信输入。不变式：令牌只有一种写法、错误文本不含密文段；随机串从不验过证明；接受的 CSR 一定
# 满足签发前提（P-256、没有 DNS/IP/邮箱名、URI 至多是要求的那一个、只有主体备用名扩展）。
FUZZ_TARGETS += ./internal/registration/token:FuzzParse ./internal/registration/token:FuzzVerifyProof \
	./internal/controllers/registration:FuzzValidateCSR
