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

package v1alpha1

// 集群命名空间里身份 Secret 的格式与 Enrollment 的对象数配额：集群控制器建身份 Secret 与配额，注册控制器写签发
// 记录，网关读记录、按配额给续期留余量（RFC 0002 §4.2 第 9 步、§5.5；多集群规格 MC-04、MC-05、MC-06）。放在 API
// 包里只定义一次：此前集群控制器与注册控制器各写了一份，网关又不能引用控制器的包（.golangci.yml 的 depguard
// 规则 hub-side），两边的取值只能靠人对齐。
//
// 这几个名字不是 CRD 的字段，不经 controller-gen；身份 Secret 的类型写成无类型的字符串常量，免得 API 包为一个
// corev1.SecretType 引入 k8s.io/api，调用方按需转换。
const (
	// AgentIdentitySecretType 是身份 Secret（AgentIdentitySecret）的类型。Secret 由集群控制器建（脚手架，内容是空
	// 的记录数组），内容只由注册控制器写；类型不对的同名 Secret 注册控制器不认，也不覆盖。
	AgentIdentitySecretType = "matrspace.com/agent-identity"
	// AgentIdentityRecordsKey 是身份 Secret 里的签发记录：JSON 数组，按签发时刻升序，至多两条（当前证书与上一张，
	// RFC 0002 §4.4 第 6 步）。集群控制器读它判断 Registered 与证书到期，网关按它为 M1 令牌绑定对象。
	AgentIdentityRecordsKey = "records.json"
	// AgentIdentityKubeSystemUIDKey 是首次入网时上报的成员集群 kube-system 命名空间 UID。签发记录只留最近两条，
	// 首次入网的事实因此单独存放，恢复时拿它核对（多集群规格 MC-05 第 8 步）。只给平台管理员看：注册控制器不把
	// 它写进 Enrollment 的 status.message，那里的内容会经网关的轮询端点返回给提交请求的人。
	AgentIdentityKubeSystemUIDKey = "kubeSystemUID"

	// MaxEnrollmentsPerCluster 是每个非 Hub 集群命名空间的 Enrollment 对象数配额
	// （count/enrollments.cluster.matrspace.com，RFC 0002 §5.5；数值待压测）。Initial、Recovery、Renewal 共用它，
	// ResourceQuota 没有能按类型区分自定义资源的作用域。
	MaxEnrollmentsPerCluster = 10
	// RenewalReservedEnrollments 是配额里留给续期的余量（检查点 1 的复核 S4/S7 及其后续复核）。门槛
	// MaxEnrollmentsPerCluster − RenewalReservedEnrollments 用在两处：
	//
	//   - 注册控制器（强制的那一道）：没证明过凭据就被拒的 Enrollment，判定时集群命名空间里已有门槛个及以上的
	//     Enrollment（任何类型、任何阶段，含它自己）就当场删除，不留那一分钟的短保留期。一个这样的拒绝要留下来，
	//     它被判定时看到的对象数（含之前留下来的每一个）必须低于门槛，所以同一时刻留下来的至多“门槛 − 1”个；
	//     其余的只在网关建出它到控制器处理完之间（加配额控制器回补用量的延迟）占着配额。要一直挡住续期，就得以
	//     控制器处理的速度不停地建，网关按来源地址的限流让这代价很高。
	//   - 网关（计划 P2.1，尽力而为的那一道）：创建不需要客户端证书的 Initial 与 Recovery 之前，它的 informer 里
	//     这个命名空间已有门槛个及以上的 Enrollment 时拒绝创建，凭证书的 Renewal 不受这条限制。这条读的是
	//     informer，不是原子的：几个网关副本同时收到一批不认识的请求，看到的都是门槛以下，一起建出来照样能把
	//     配额填满。它只是让多数垃圾请求根本建不出来，上界靠的是注册控制器那一道；P2.1 若要更紧的保证，另做按
	//     集群的原子预留（例如带 resourceVersion 前置条件的计数），并在计划里记下。
	//
	// 这样不知道令牌的人塞满命名空间，挡住的至多是入网，挡不住已入网的 agent 续期。agent 的续期在成功之前一直
	// 用同一个请求 ID，同一时刻至多一两个 Renewal，留三个够用。
	RenewalReservedEnrollments = 3
)
