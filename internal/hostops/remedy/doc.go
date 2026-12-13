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

// Package remedy 是预检可修复项的修复动作（RFC 0004 §6.1“可修复”；实现规格 lifecycle §9.5）。
//
// 主机 agent 在 Remediate 任务里调用 Apply，修复编号取任务的 fixes 与 Host.spec.preflight.allowedFixes 的
// 交集（agent 侧做这一层核对，lifecycle §9.7.2）。每个修复：
//
//   - 先按对应的预检项复查：不是 Fixable 就不动（幂等；Reject 的项不靠修复解决）；
//   - 每处改动先登记进安装清单、再落盘（类别 PreflightFix，包是 OSPackage；internal/hostagent/inventory 的
//     使用约定），回收与报废时保留（RFC 0004 §11.2）；
//   - 改完再跑一遍对应的预检项，仍不通过就报 Failed，不报成功。
//
// 修复编号就是预检编号：K-04、K-05、C-01、C-02、C-03、C-04、S-01、N-04、N-05、I-01、T-01；另有决定 L-17
// 预先定下、只在管理员显式授权时执行的 C-02:permissive 与 C-03:disable，从不默认执行。
//
// 要装包的修复（S-01、C-02、T-01 的 chrony）只从离线软件源装：调用方用 supplychain/stage 的 ExtractOSRepo
// 解出版本清单里本机的 osrepo 并生成源配置（PackageSource），这里按 supplychain §9.4 的形状核对（只指向解出
// 的目录、只信清单里的厂商钥匙、gpgcheck=1 或 signed-by，没有放宽校验的选项），写进临时目录、只启用这一个源，
// 装完删掉临时文件；不改系统的源配置（总体设计 4.10；RFC 0004 §6.2 O-03、O-04）。
//
// 写配置的修复只写平台自己的文件（/etc/sysctl.d/90-matrspace.conf、/etc/modules-load.d/90-matrspace.conf、
// /etc/NetworkManager/conf.d/90-matrspace.conf），或在系统文件里只动平台的受管段（/etc/hosts 的
// “# BEGIN matrspace-managed”…“# END matrspace-managed”，chrony 主配置末尾的同名段）与带标记注释掉的行
// （/etc/fstab 的交换区）；别人的行原样保留。
package remedy
