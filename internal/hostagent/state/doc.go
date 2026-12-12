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

// Package state 是主机 agent 的状态文件（/var/lib/matr-hostagent/state.json；RFC 0004 §5.8；实现规格
// lifecycle §9.2.2）：安全判定所用的全部本地记录都在这里，审计日志只作记录、不作判定依据。
//
// 记录的内容与用途：
//
//   - 主机身份（主机 ID、Host 对象名），入网签发后写入，之后不变（重新入网是新主机，决定 L-12）。
//   - 基线（任务对象 UID, hub 纪元）与这个基线下已完成的序号、进行中的操作：只执行一次与中断后的
//     处理（RFC 0004 §5.5）。
//   - 最后见到的 hub 纪元与本主机是否已在这个纪元下被放行（Released）：恢复纪元的核对与放行后的
//     基线（RFC 0004 §5.5、§17.5；RFC 0002 §12.1）。纪元只往前走，见到更小的纪元是回滚，拒绝。
//   - 当前绑定（集群 ID、Machine UID、节点名）与引导中的待定绑定：前置条件的核对。只有 Bootstrap
//     成功才建立绑定，只有 Reset 成功才解除（RFC 0004 §5.5“绑定的状态机”）。
//   - kube-vip 的配置（本机运行 kube-vip 期间）、已落盘的制品、接受过的最高平台版本与上一个版本
//     （防降级与回退，RFC 0004 §7.3）、入网时记录的系统基线（§6.2 S-06）。
//
// 文件缺失或损坏时失败关闭（RFC 0004 §5.8）：Load 与 Update 都返回 ErrStateLost，调用方只接受
// Preflight；Update 不会用默认值覆盖损坏的文件，损坏的文件留在原地，等管理员处理（通常是重新入网，
// 由 install 重写）。“损坏”包括语法错误、未知字段、版本不符、违反下面 Validate 的不变量，以及属主或
// 权限不对（atomicfile.Read）。
//
// 写入经 atomicfile：临时文件、fsync、改名、fsync(目录)，从不截断；读改写在 <文件>.lock 的 flock
// 排他锁下重新读盘，常驻 agent 与本机管理员的命令（allow-downgrade）不会互相覆盖。Store 不缓存
// 内容，每次 Load 都读盘，所以“已丢失”在每次读取时重新判定，不会被内存里的旧值掩盖。
//
// 磁盘格式用本包自己的类型，不用 API 类型：它是主机上的安全记录，按 Version 演进，不随 API 版本
// 改名或换组而变；把 HostTask 等 API 对象换算成这里的值是任务循环（X1-3b）的事。
package state
