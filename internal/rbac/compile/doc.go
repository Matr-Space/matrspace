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

// Package compile 是 RBAC 编译器：把 hub 上的 RoleTemplate、四种角色、四种绑定与租户对象（Workspace、
// Project、NamespaceClaim、Cluster）编译成 hub 一侧与每个成员集群一侧的原生 RBAC 对象（RFC 0001 §10.1–
// §10.4；RFC 0002 §6.5、§7.1、§13.3；tenancy 规格 §6、§10；集成计划 P1.3，决定 K-23–K-26、K-47）。
//
// 包是纯函数：不读集群、不写集群，输入是一份 Snapshot，输出是确定的（排序后的）对象。谁来写由调用方定：
// hub 一侧由 hub 编译控制器以 matr-rbac-compiler 的身份 server-side apply（P2.6）；成员一侧由内容控制器
// 经适配层 internal/delivery/render/tenant/compiled.go 写成 BundleDeployment（P2.7，决定 K-23）。
//
// 编译分四步：
//
//  1. 展平（Flatten）：角色的内容 = spec.templates 加 aggregateTo 指向它的模板；不存在、级别不符、规则
//     不合法的模板不参与，报在角色状态里，其余照常编译（RBAC 只增不减，少一个模板只是少权限）。规则拆成
//     最细的授权（API 组 × 资源 × 对象名集合 × 动词）再合并成规范形式，所以同一份内容无论模板怎样写、
//     顺序怎样排，编出的规则都相同。集群级、企业空间级、项目级角色的 hub 规则里落在作用域对象本身上的
//     部分（clusters、workspaces、projects）另放一边，编译时按对象名限定（tenancy C8，RFC 0001 §10.1）。
//  2. 分类（Classify）：按集群的档位与租户上限决定成员规则下发到哪个 BundleDeployment，或不下发
//     （RFC 0002 §7.1“集群级绑定的后果”，tenancy C7）。
//  3. 在用的（作用域, 角色）：只为被绑定过的（作用域, 角色）生成绑定（RFC 0001 §10.3）。“在用”的判定与
//     网关组展开采信绑定的条件一致（tenancy §11.2）：角色存在，绑定、作用域对象都没有在删除，集群级绑定
//     的 status.clusterUID 等于当前 Cluster 的 UID。这样编出的组清单与网关算出的组一致，agent 与网关
//     求交集时只会丢掉还没下发到的组。
//  4. 渲染：Hub 产出 hub 上的对象与 hub 角色 impersonator 的组清单分片；Cluster 产出某个集群的
//     tenant.roles、tenant.cluster、system.admin（只完整档）、tenant.ws.<企业空间>.0、成员角色
//     impersonator 的组清单（按通道的分片对象由系统类渲染器用 ShardObjects 生成，决定 K-24、K-25）、
//     Hub 类型集群上环境命名空间里的 matr:impersonator:console:environment RoleBinding，以及两项预算的用量。
//
// 输入里的对象只读不改：调用方传进来的通常是 controller-runtime 缓存里的对象。
package compile
