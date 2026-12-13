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

// Package apply 是 agent 应用器的核心：把一个 BundleDeployment 的生成内容（系统类与租户类）以
// server-side apply 写进本集群，先收窄后新增，并在本地清单里记下应用出的对象。远端 agent（成员集群上的
// matr-agent）与 hub 进程内的 agent（hubagent）共用它，区别只在客户端身份与清单 Secret 的名字。
//
// 设计依据：RFC 0002 §6.3（系统类与租户类的固定应用选项）、§6.5（租户内容）、§6.8（agent 侧的应用）、§6.9
// （断连自治）；决定 K-13、K-22；多集群规格 MC-11“应用器”；租户规格 T6 §8.2。
//
// # 身份与写法
//
//   - 系统类用 matr-applier-system 的客户端、forceConflicts=true；租户类用 matr-applier-tenant 的客户端、
//     forceConflicts=false（RFC 0002 §6.3 的固定选项表），两个客户端由调用方经 TokenRequest 取令牌后传入。
//     应用器自己不带任何身份类请求头。
//   - 字段管理者 matr-agent/<来源>，来源即归属标签 delivery.matrspace.com/owner 的值：系统类与
//     tenant.roles、tenant.cluster 是 BundleDeployment 名，企业空间分片是 tenant.ws.<企业空间 UID>，同一企业空间的
//     全部分片共用一个来源（K-22）。每个应用出的对象都带这个标签。
//   - 同一来源的全部 BundleDeployment 合并成一份“应当存在的对象集合”：只清理不在任何一份里的对象（RFC 0002
//     §6.5 的分片合并）。
//
// # 先收窄后新增（Plan）
//
// 一次应用分两步。第一步只做删除与收窄：同一个对象既有收窄又有放宽时写新旧两版的交集；第二步才做新增与
// 放宽。第一步有失败（冲突之外的）就不做第二步；第二步失败时重做只会重做第二步，因为计划的基准是集群里的
// 现状，第一步已经做到的不会再做，目标内容里已经没有的对象也不会重建。各种类的规则见 Plan。租户类的例外：
// 命名空间里一个对象被 apiserver 确定地拒绝（准入策略、RBAC、校验）时，只有这个命名空间的第二步不做，别的
// 命名空间照做（见 Applier.run）——按整个来源算，一个对象就让整个企业空间在这个集群上永远加不了新环境。
// 这是对 RFC 0002 §6.8“成功后第二步才做新增与放宽”的修订（S11，记入决定记录），不是 RFC 没写到的选择：租户
// 类的先收窄后新增按命名空间成立。为了不让访问借此挪到别处（内容把一个组的绑定从命名空间 A 挪到 B，A 里的删除
// 被拒、B 里照建，这个组两边都有，比新旧两版都宽），第一步在 A 里没收回访问的主体，第二步也不在别处给它们
// 新增或放宽访问（新增或改写绑定、放宽它们绑着的角色），记为失败，A 里的收窄做成之后的重试再做。
//
// 与多集群规格 MC-11 的表相比，有一处按 RFC 0002 §6.8 的原则（“第一步只做删除与收窄……第二步才做新增与
// 放宽”）收紧：准入策略（ValidatingAdmissionPolicy 与其绑定）是约束，和 NetworkPolicy 一样新建的在第一步、
// 修改与删除在第二步；表里写的“删掉目标里没有的”放在第一步会让护栏在两步之间缺席，比新旧两版都宽。
//
// 计划的基准是集群里的现状（按本来源标记各种类列一次，内容里点名、还没带标记的逐个读），不是上次的内容：
// 被人改宽的对象在第一步就收回来，第二步失败后的重试也不会重做第一步。单个 BundleDeployment 的两步管不到
// 跨 BundleDeployment 的中间状态（tenant.roles 放宽了角色、企业空间分片还没收窄绑定）。拉取模块一轮里先对每个
// BundleDeployment 以 ModeTightenOnly 做一遍，再逐个完整应用，就得到全局的先收窄后新增；漂移修正在断连超过
// 最长离线时间之后也只用 ModeTightenOnly（RFC 0002 §6.9）。
//
// 租户类不接管对象、不强制接管字段：内容点名的对象在集群里已有、却不带本来源标记（命名空间里的用户抢先建了
// 同名绑定、成员集群管理员去掉了标记、别的企业空间的对象）时报 Conflict，不进计划，第一步不对它收窄、第二步
// 也不写（护栏 1 本来就不许）；平台的另一个来源占着字段时同样报 Conflict。对象带着本来源标记、占着字段的是
// 平台之外的管理者（成员集群管理员的 kubectl edit），那是漂移，强制写回；命名空间的归属标签例外，谁占着都不强写。
//
// # 租户类与命名空间
//
// 租户类必须经命名空间规则表（Request.Admit，由 tenantsync 实现；没有时 Sync 返回 ErrNoNamespacePolicy）。
// 企业空间分片里的对象只能落在同一分片列出的命名空间里，规则表因此看得到每个要写入的命名空间。规则表读过之后
// 命名空间仍可能被别人认领，所以执行时还有两道核对：读现状时归属值与内容不符的命名空间，以及命名空间本身没有
// 写成（冲突、失败、写完归属值不符）的命名空间，其中的对象这次两步都不写。内容里删掉的命名空间，其中的绑定与
// 配额有没删成的就不停用：停用去掉归属标签之后，护栏 1 不再允许租户应用身份在其中删除。
//
// # 本地清单
//
// 每个 BundleDeployment 一条记录：名字、类、来源、纪元、代数、摘要、应用出的对象（组、版本、种类、命名空间、
// 名字、UID）与最近一版内容。清理只针对记录里有、且集群里带本来源标记的对象（RFC 0002 §6.8）。新对象在写入
// 集群之前先记进清单（先写意图），进程在两次写之间崩溃也不会留下清单外、带本来源标记的对象。因为先写意图，
// 记录里的内容不一定已经写进集群：内容变过、还没两步都做完的对象，以及冲突、失败、被挡下的对象记在 Pending
// 里，计划不拿它们在内容里的写法当基准。
//
// 记录确定读不回来（分片缺失、摘要不符、解不开）时既不报告清理完成，也不拿新记录取代它（ErrRecordUnreadable）：
// 取代就丢了它记着、还没清理的对象。装载时遇到暂时性的读错误不算读不回来，装载失败、由调用方重试。清单存在
// matr-system 的 Secret 里：<前缀>-0 是目录，分片 <前缀>-<n>-<会话标记> 每个至多 900 KiB；换一条记录时先写新片、
// 再以 resourceVersion 前置条件写一次目录、最后删旧片，任一步之间崩溃，目录指向的都是一份完整的旧记录或新记录。
// 目录写入的结果不明（超时、响应丢失）时先 fence 再重读目录、决定删不删新片，确定冲突（409）时只重读；两个
// 写入者的分片名互不相同。Init 接手清单（fence），在它之后 Init 的另一个 agent 接手时，本实例的写入一律返回
// ErrFenced、不再碰清单，不抢回来（见 Inventory）。
package apply
