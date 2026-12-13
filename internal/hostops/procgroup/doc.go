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

// Package procgroup 让主机 agent 运行的命令在超时或取消时连同它派生的子进程一起结束。
//
// exec.CommandContext 默认只杀直接启动的那个进程。命令经 /bin/sh 运行、或命令自己再起子进程（kubeadm 调
// systemctl、iptables-restore 调 modprobe 等）时，子进程继承了标准输出与标准错误的管道：直接的进程被杀之后，
// 子进程还开着管道，Wait 要等到它自己退出或 WaitDelay 到期才返回，超时形同虚设，残留的子进程还可能接着改主机。
// Debian、Ubuntu 的 /bin/sh 是 dash，sh -c 的最后一条命令不经 exec 替换，正是这种情形（macOS 的 sh 会 exec，
// 所以只在 Linux 上看得到）。
//
// Apply 让命令在自己的进程组里启动，取消时向整个进程组发 SIGKILL。只给以 systemd 服务运行的主机 agent 的执行器
// 用：交互终端里的 matrctl 若让子进程另起进程组，终端的 Ctrl-C 就到不了子进程，镜像导入（ctr）等不派生子进程的
// 命令因此保持原样。
package procgroup
