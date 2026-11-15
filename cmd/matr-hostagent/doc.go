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

// Command matr-hostagent 是主机 agent，以 systemd 服务运行在自建集群的每台主机上：
// 预检、离线制品安装、kubeadm 操作、升级、证书轮换、控制面主机上的 etcd 快照、清理。
// 它出站连接 hub，只领取本主机的任务。
//
// 设计依据：总体设计 3.2、4.5；RFC 0002 第 11 节、RFC 0004 第 5 节。
// 主机侧的执行原语放在 internal/hostops，本目录只放进程入口与任务的拉取、上报。
package main
