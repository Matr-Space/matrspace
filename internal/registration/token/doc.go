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

// Package token 是集群入网凭据的线格式：join token 与恢复令牌的生成、解析与哈希，hub 上存放令牌哈希的
// Secret 的格式，凭令牌入网与续期的 Enrollment 名，以及续期的持有证明（RFC 0002 §4.2、§4.4、§4.6；
// 多集群规格 MC-05、MC-06；决定 K-3、K-73）。
//
// 网关（签发令牌、建 Enrollment）、agent（入网、续期）与注册控制器（比对、消费、签发）三方共用这里的
// 纯函数，免得各写一份、格式漂移。包只做计算，不读写 hub；网关按 depguard 不能引用控制器，agent 不能
// 引用网关，所以放在 internal/registration 之下，三方都可以引用。
//
// # 平台凭据的前缀登记表（决定 K-3）
//
// 平台签出的不透明凭据都带一个固定前缀，前缀全平台唯一：日志与代码仓库里的密钥扫描靠前缀认出凭据，
// 两种凭据共用前缀时，扫描结果分不清泄漏的是哪一种，吊销时就可能撤错（v0.3.0 计划冲突 K3：恢复令牌
// 原定的 mrt1. 与 MCP 的刷新令牌撞了，恢复令牌因此改为 mrc1.）。新加一种凭据时，先在这张表与 Patterns
// 里登记前缀，再写生成代码。
//
//	前缀        凭据                      格式                                       签发者           定义处
//	matr_pat_   个人访问令牌（PAT）        matr_pat_<id26>_<secret52>（base32 小写）   网关             租户规格 §12；决定 K-6
//	mjt1.       集群 join token           mjt1.<集群名>.<id10>.<secret43>            网关             本包（KindJoin）
//	mrc1.       集群恢复令牌               mrc1.<集群名>.<id10>.<secret43>            网关             本包（KindRecovery）
//	mht1.       主机入网令牌               mht1.<主机池>.<id10>.<secret43>            网关、主机 provider 生命周期规格 L-7（token/host.go）
//	mrt1.       MCP 刷新令牌               mrt1.<kid>.<base64url(nonce‖密文)>         授权服务器       MCP 规格 9.5
//
// <id10> 是 10 个 [a-z0-9]，是令牌的公开标识，hub 上存哈希的 Secret 以它命名；<secret43> 是 32 字节随机数的
// base64url（无填充），hub 上只存它的 SHA-256。join token 与恢复令牌的公开段里带集群名：网关在
// matr-registration 里只能建 Secret、读不到它们，要靠令牌本身找到集群；集群段被篡改只会让注册控制器在核对
// Secret 里记的集群时拒绝（决定 K-73）。
//
// # 供密钥扫描用的正则
//
// Patterns 列出每种前缀的扫描正则（RE2 语法，Go regexp 与 gitleaks 可直接用；别的扫描器按各自的语法转写），
// 测试核对本包生成的令牌都能被它命中、且不被别种凭据的正则命中。join token、恢复令牌与主机令牌的密文是 32 字节的 base64url，
// 最后一个字符只编码 4 个有效比特、低 2 位恒为 0，所以总是字母或数字，结尾的 \b 不会漏掉以 - 或 _ 结尾的
// 令牌；刷新令牌的密文长度不定、结尾可能是 - 或 _，正则不带结尾的 \b。
//
//	matr_pat_   \bmatr_pat_[a-z2-7]{26}_[a-z2-7]{52}\b
//	mjt1.       \bmjt1\.[a-z0-9-]{1,50}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b
//	mrc1.       \bmrc1\.[a-z0-9-]{1,50}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b
//	mht1.       \bmht1\.[a-z0-9-]{1,63}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b
//	mrt1.       \bmrt1\.[a-z]+-[0-9a-f]{12}\.[A-Za-z0-9_-]{40,}
//
// # 令牌在 hub 上的存放
//
// 令牌的哈希存在 matr-registration/jt-<id10>（type matrspace.com/join-token，见 Record）。网关只 create
// 这些 Secret，比对、消费与作废都由注册控制器做（RFC 0002 §4.2 第 2、7 步）：
//
//   - 比对用常数时间（EqualHash），比的是 "sha256:" 加密文 SHA-256 的十六进制（HashSecret）；密文本身是
//     32 字节的随机数，熵足够，不需要慢哈希；
//   - 消费是带 resourceVersion 前置条件的更新，把注解 AnnotationConsumedBy 写成请求 ID、AnnotationConsumedByKey
//     写成请求所提交公钥的指纹：并发的请求里恰好一个写得进去，与网关、控制器的副本数无关；之后只有同一请求 ID
//     加同一把钥匙的重试算作“已被本请求消费”；
//   - 同一次更新里还记下消费它的 Enrollment 对象的 UID、当时上报事实的摘要与 Cluster 的批准方式
//     （AnnotationConsumedByUID、AnnotationConsumedReported、AnnotationConsumedApproval）；请求完结之前把结果写成
//     AnnotationOutcome（Issued 或 Denied）。回收之后按同一个名字重建的请求，只在原请求已签发、上报的事实相同
//     时才算 agent 的重试，被拒绝过的一律不再受理；
//   - 比对失败把注解 AnnotationFailures 加一，到 MaxFailures 即作废。
//
// 这几个注解只由注册控制器写，hub 的准入策略 matr-registration-secrets 不许网关建带
// registration.matrspace.com/ 注解的 Secret。
package token
