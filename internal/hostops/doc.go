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

// Package hostops 是主机执行库：预检、离线制品安装、kubeadm 操作（含升级）、
// etcd 快照的主机侧原语、白名单清理等。主机 agent 与 matrctl 共用，hub 与成员集群
// 共用；跨主机的编排、与 Cluster API 或 hub API 的交互都不在这里。
//
// 本包根上是主机事实的只读采集（sysinfo.go：发行版、内核、cgroup、挂载、单元与模块清单），供各子包
// 与主机 agent 上报的 Host.status.facts 共用。其余按子包分：
//
//   - preflight：预检目录（RFC 0004 §6.2 的主机本地各项，编号稳定），只读；档位 Install、Upgrade、
//     ControlPlane、Hub、GPU（§6.1），处置 Pass、Warn、Reject、Fixable、Skipped、Error。GPU 节点的
//     G-01…G-06 由 hostops/gpucheck 实现同一个 preflight.Check 接口（计划 XK26）。
//   - remedy：可修复项的修复动作，幂等，每处改动先登记进安装清单（类别 PreflightFix）再落盘（§6.1、§5.8）。
//
// 设计依据：总体设计 4.5、4.6；RFC 0004 第 17.1 节（执行库的边界）、第 6、7、11 节。
package hostops
