/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package revocation 是撤销列表在网关一侧的两半（RFC 0001 §8.3；MCP 规格第 10 节 W3；决定 K-40、K-104）：
//
//   - Writer（writer.go）：在 matr-identity 里新建 Revocation，实现 authserver.RevocationWriter。对象名由
//     内容算出（iamv1alpha1.RevocationName、UserRevocationName），同一主体重复撤销即 AlreadyExists，按成功
//     处理；User 条目的 notBefore 向上取整到整秒（决定 K-104）。一次性凭据的“已使用”标记（MarkUsed）
//     直接创建、不经缓存，已存在即判重放。条目的 spec.expiresAt 是凭据的自然到期；回收在 controller-manager
//     的时钟上要它再加 RetentionGrace（验证方的宽限加节点间的时钟偏差）也过了才删，不能早于任何网关副本还
//     接受这枚凭据的时刻。同一秒里同一用户的 User 条目已存在而到期更早时，顺延一秒另写一条（writeUser），
//     不把撤得更短的那条当成功。条目数接近上限（软线，默认配额的 90%）或撞上配额时，带了用户 UID 的单点
//     撤销升级为该用户的 User 条目，并把该用户已被它覆盖的条目合并掉（覆盖的判断见 coveredBy：不比被删的
//     条目先到期，被删条目撤的凭据都签发于 notBefore 之前）；User 条目也写不进时记“列表已满”，调用方据此
//     拒绝新的令牌签发（§8.3；v0.3.0 不自动轮换密钥，MCP 规格 10.1）。条目数回落（回收控制器删了到期
//     条目）后自动恢复，不必等下一次写入（Full）。
//   - Index（index.go）：各副本 informer 上的内存索引，按（类型, 主体）与按用户 UID（同一 UID 取各条目
//     notBefore 的最大值）查。IsRevoked 不产生 etcd 读。撤销列表的新鲜度用心跳（heartbeat 子包，
//     controller-manager 每 15 秒改一次 Revocation/heartbeat）：未同步或超过 60 秒没见到心跳时，查不到
//     撤销的请求返回包着 identity.ErrUnavailable 的错误，认证过滤器回 503 与 Retry-After: 5，不放行；
//     查到撤销的照常判为已撤销。指标 matr_identity_cache_stale{kind="revocation"}（internal/cachefresh）。
//
// 与 RFC 0001 §8.3 的出入（待记入决定记录）：§8.3 写的是到达上限时“先把同一用户的多条合并成一条 User
// 条目，之后新的单点撤销自动升级”。这里只在某个用户的撤销升级时合并该用户的条目；不撤销的用户名下已有
// 的多条不会被主动合并，没带用户 UID 的条目也合并不了。原因：单点条目只有用户标签（UID 的哈希），没有
// UID，写不出该用户的 User 条目；主动合并要从用户缓存按哈希反查 UID，归令牌端点的接线（v0.3.0 计划 P2.9）。
// 再者，User 条目撤掉的是 notBefore 之前签发的全部凭据，不只是已撤销的那几枚：主动合并等于让这些用户在
// 所有客户端上重新登录，这个代价该由决定记录拍板。于是列表可能在还有可合并的条目时就到达配额、拒绝签发。
// 另外“软线”（配额的 90% 就开始升级）也是这里加的。
//
// 本包只提供这两半，不接线：网关的缓存登记（cache.ByObject 只含 matr-identity）、验证器里调 IsRevoked、
// 登出与令牌端点调 Writer、长连接按 OnRevoke 断开，由各自的计划项在 cmd/matr-apiserver 的 wire_*.go 里接
// （v0.3.0 计划 P2.8、P2.9、P2.10）。到期条目的回收在 controller-manager
// （internal/controllers/iam/identitygc_controller.go）。
//
// 权限（随接线由 chart 集成项补，这里只写需要什么）：网关对 matr-identity 的 revocations 要
// get、list、watch（索引）与 create、delete（写入与合并）；controller-manager 要 list、watch、delete（回收）
// 与 get、create、patch（心跳）。撤销条目只有这两个身份能删（RFC 0001 §8.3，准入策略
// matr-identity-state-protect，计划 P3.C）。
package revocation
