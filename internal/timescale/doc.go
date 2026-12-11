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

// Package timescale 给协议里按天计的时长一个只在测试构建里存在的压缩系数
// （RFC 0002 §4.4 末“测试构建的时间参数”、§16 标“压缩时间尺度”的用例；多集群规格 MC-00）。
//
// 证书有效期、最长可容忍离线时间、到期告警、旧中间 CA 的保留期等按天计，kind e2e 里走不完。
// 下文“经过 Scale”一栏里的时长一律经 Scale 取值：
//
//	validity := timescale.Scale(30 * 24 * time.Hour)
//
// 两种构建的区别：
//
//   - 生产构建（不带构建标签 matrtesttime）：Scale 原样返回，Enabled 为 false，Factor 为 1。
//     压缩的代码与变量都在带标签的文件里，生产构建里没有。
//   - 测试构建（go build -tags matrtesttime，只用于 e2e 镜像）：Scale 把时长除以压缩系数。系数默认
//     DefaultTestFactor（4320：30 天的 V 变成 10 分钟，T 变成 5 分钟），可由环境变量 TestFactorEnv
//     覆盖；hub 与 agent 要用同一个系数，覆盖时每个组件都要设。取值无效时进程启动即 panic，
//     免得 e2e 在意料之外的时长上运行。
//
// 哪些时长经过 Scale 按下面两栏逐项定，不按“天级、小时级”自行判断：hub 与 agent 由不同的工作项实现，
// 一方压缩、另一方不压缩时，测试构建里的续期与告警时点就对不上。节号指 RFC 0002。
//
// 经过 Scale：
//
//   - 证书有效期 V：agent、主机 agent 与网关隧道客户端证书，默认 30 天（§4.3、§4.4）。可配置的有效期
//     （平台级 7–90 天、Cluster 的 spec.agent.certificateValidity）按原值做范围检查、取较小值，
//     再在签发处 Scale 一次；先压缩再检查，范围检查必然失败。
//   - 由 V 推出的时长（见下文“推导”）：T = V/2；到期告警线 V/3；时钟偏差上限 V/2；信任包
//     （ingressAnchors、platformRoots、serverIntermediates）的提前发布期与断言签名密钥的待用期
//     （都不短于 T）；断连超过 T 后漂移修正只朝收紧的方向做（§6.9）。
//   - 严重告警线 2 天（§4.4）。
//   - 续期失败的退避：起点 1 分钟与上限 1 小时两个都经过 Scale，起点不大于上限的关系才保持
//     （默认系数下两者都压到 1 秒下限）。
//   - 受限续期（§4.6 路径一）允许的过期上限 60 天。
//   - 旧中间 CA 留在验证集合里的时长 V + 60 天（§4.3）：压缩后的 V 加上 Scale(60 天)。
//
// 不经过 Scale：
//
//   - 证书生效时间往前 5 分钟（§4.3 共同项）、入网轮询签名的 5 分钟时间窗（§4.2 第 10 步）：容忍的是
//     真实的时钟偏差，不随测试缩短。所以证书的 NotAfter 从签发时刻起算（签发时刻 + V），不从往前推过的
//     NotBefore 起算：测试构建里 V 只有 10 分钟，后一种算法签出的证书一到手就已过半，agent 会反复续期。
//     续期点 NotBefore + (NotAfter − NotBefore)/2 因此在签发后 (V − 5 分钟)/2，测试构建里约 2.5 分钟。
//   - gatewayIntermediates 发布后至少等 10 分钟（§4.7 第 3 步）。
//   - 周期与超时：Lease 心跳 30 秒、状态上报、每 5 分钟的时钟偏差测量、每 10 分钟的漂移修正、能力探测
//     与自检、证书过期后每 10 分钟的恢复尝试、连接最长寿命 60 分钟、长轮询、隧道重连退避、HTTP 超时。
//     按同一个系数压缩会变成毫秒级的忙等。
//   - 收敛目标：批准后 5 分钟内 Connected、重连后 5 分钟内收敛（§16）。
//   - 凭据与人工操作的期限：join token（默认 24 小时、上限 7 天）、恢复令牌（24 小时）、路径一恢复窗口
//     的上限 7 天。由人或测试签发后再用，压缩后来不及用；恢复窗口压到 140 秒还短于“周期与超时”里
//     每 10 分钟一次的恢复尝试。e2e 要测到期时，签发或创建时直接给一个短的期限。
//   - 根 CA、中间 CA、入口证书等按年计的有效期与它们的到期告警：e2e 不等它们到期，压缩后反而会在
//     测试环境运行中途过期。
//
// 新增协议时长时，按上面两栏的理由归类并补进这里；两侧都用到的时长，两侧按同一项取值。作为兜底，
// 测试构建里 Scale 的结果不低于 1 秒（本来就不超过 1 秒的原样返回）。
//
// 推导：由一个时长推出的其余时长（T = V/2、时钟偏差上限 V/2、V/3 告警线、提前发布期与待用期）
// 从 Scale 之后的值推导，不要各自压缩：各自压缩时取整与 1 秒下限会破坏它们之间的关系。按证书自身的
// NotBefore 与 NotAfter 算出的时点（续期点、过期判定）不再经过 Scale：证书里已经是压缩后的有效期。
//
// 发行物里不得有测试构建（多集群规格 §9 风险“测试时间构建标签泄入发行物”）：make verify-binaries
// （hack/verify-binaries.sh）检查二进制的构建信息里没有 -tags=…matrtesttime，符号表里没有
// timescale.testScale（测试构建才有的包级变量；发行构建用 -s 去掉了符号表，靠前一项）。
// 带 matrtesttime 构建约束的源文件只能在本包里（make verify-testtime 检查），
// 其余包只调用 Scale、Factor 与 Enabled，在两种构建里都参与编译与类型检查。
package timescale

const (
	// TestFactorEnv 是测试构建里覆盖压缩系数的环境变量：不小于 1 的十进制整数，1 表示不压缩。
	// 生产构建不读它。
	TestFactorEnv = "MATR_TEST_TIME_SCALE"

	// DefaultTestFactor 是测试构建的默认压缩系数：30 天的证书有效期压到 10 分钟
	// （v0.3.0 计划的 kind 多集群 e2e，V = 10 分钟）。e2e 用例按它换算等待时间。
	DefaultTestFactor = 4320
)
