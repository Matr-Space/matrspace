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
// 现状，第一步已经做到的不会再做，目标内容里已经没有的对象也不会重建。各种类的规则见 Plan。
//
// 与多集群规格 MC-11 的表相比，有一处按 RFC 0002 §6.8 的原则（“第一步只做删除与收窄……第二步才做新增与
// 放宽”）收紧：准入策略（ValidatingAdmissionPolicy 与其绑定）是约束，和 NetworkPolicy 一样新建的在第一步、
// 修改与删除在第二步；表里写的“删掉目标里没有的”放在第一步会让护栏在两步之间缺席，比新旧两版都宽。
//
// # 本地清单
//
// 每个 BundleDeployment 一条记录：名字、类、来源、纪元、代数、摘要、应用出的对象（组、版本、种类、命名空间、
// 名字、UID）与最近一版内容。清理只针对记录里有、且集群里带本来源标记的对象（RFC 0002 §6.8）。新对象在写入
// 集群之前先记进清单（先写意图），进程在两次写之间崩溃也不会留下清单外、带本来源标记的对象。清单存在
// matr-system 的 Secret <前缀>-<n> 里：<前缀>-0 是目录，其余每个至多 900 KiB；换一条记录时先写新片、再一次写
// 目录、最后删旧片，任一步之间崩溃，目录指向的都是一份完整的旧记录或新记录。
package apply
