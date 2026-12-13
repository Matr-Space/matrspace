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

// Package preflight 是主机预检的检查目录（RFC 0004 §6；实现规格 lifecycle §9.4，决定 L-14）。
//
// 目录只含主机本地能判定的项：RFC 0004 §6.2 判定表里的 K-01…K-06、O-01…O-05、S-01…S-06、C-01…C-05、
// N-01…N-07、N-09、N-11、I-01、T-01、T-03、D-01…D-05、R-01，编号稳定，按判定表的顺序排列；出口标准
// 第 1 条的“被预检拦下并给出原因”按编号验收（§22.2）。要看别的主机才能判定的项（I-01…I-05 的全平台唯一、
// N-05 的重名、N-08、N-10、T-02）在 hub 侧由 provider 判定（lifecycle §8.4.4），不在这里。GPU 节点的
// G-01…G-06 由 hostops/gpucheck 实现本包的 Check 接口，调用方用 RunChecks 把它们与 Catalog 拼在一起
// （计划 XK26；gpucheck 引用本包，本包不能反过来引用它）。
//
// 契约用 RFC 0004 §6.1 的词：
//
//   - 档位（Profile）：Install（入池与认领前）、Upgrade（升级前，§6.5）、ControlPlane（控制面资格的主机，
//     附加更严的阈值）、Hub（hub 主机，由 matrctl 运行，等同 ControlPlane）、GPU（GPU 节点的附加检查，
//     §19）。一次运行有一个基本档位，阈值按它定；另加的档位只能是只增加检查的 GPU（如 Install 加 GPU），
//     控制面的阈值要以 ControlPlane 或 Hub 为基本档位。
//   - 处置（Status）：Pass、Warn（可以继续，结果进 Host 的 status）、Reject（不能装、不能升级）、Fixable
//     （列出修复动作，管理员在 Host.spec.preflight.allowedFixes 里逐项授权后由 Remediate 执行，见
//     hostops/remedy）、Skipped（不适用，或所需的输入这次没有）、Error（检查本身没能完成）。
//
// 预检只读（总体设计 4.5）：不改主机配置。两项要实测的检查例外地在临时目录里写入并当场删除：D-03 在
// containerd 数据目录所在的文件系统上做一次 overlay 挂载，D-05 在 etcd 目录所在的文件系统上测 fdatasync
// 延迟；它们不留下任何东西。
//
// 每项检查都能对着夹具树测：读文件经 Env.FS（生产是 os.DirFS("/")，测试是 fstest.MapFS），运行命令经
// Env.Exec，statfs、挂载与 fsync 经 Env.Sys，解析名字、TCP 连接与 ARP 探测经 Env.Net，连 hub 与仓库经
// Env.Hub，全都可以换成假的。原因（Result.Reason）是英文、至多 256 字节、以 “<代码>: ” 开头，进
// Host.status.preflight，可以按代码机读。
package preflight
