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

// Package timescale 给协议里按天、按小时计的时长一个只在测试构建里存在的压缩系数
// （RFC 0002 §4.4 末“测试构建的时间参数”、§16 标“压缩时间尺度”的用例；多集群规格 MC-00）。
//
// 证书有效期 V（默认 30 天）、最长可容忍离线时间 T = V/2、到期告警的 V/3 与 2 天、续期退避、
// 旧中间 CA 的保留期 V + 60 天、信任包与断言密钥的提前发布期（不短于 T）、恢复窗口等都按天计，
// kind e2e 里走不完。用到这些时长的地方一律经 Scale 取值：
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
// 只对按天、按小时计的协议时长用 Scale。本来就是秒级、分钟级的周期（Lease 心跳 30 秒、状态上报、
// 每 10 分钟的漂移修正与能力探测、HTTP 超时）不经过它：按同一个系数压缩会变成毫秒级的忙等。
// 作为兜底，测试构建里 Scale 的结果不低于 1 秒（本来就不超过 1 秒的原样返回）。
//
// 由一个时长推出的其余时长（T = V/2、续期点、时钟偏差上限 V/2、V/3 告警线）从 Scale 之后的值推导，
// 不要各自压缩：各自压缩时取整与 1 秒下限会破坏它们之间的关系。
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
