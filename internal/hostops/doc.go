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
// 设计依据：总体设计 4.5、4.6；RFC 0004 第 17.1 节（执行库的边界）、第 6、7、11 节。
package hostops
