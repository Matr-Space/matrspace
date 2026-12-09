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

// Command matrctl 是命令行工具：hub 的引导安装、备份与恢复、扩容与换节点、升级
// （在 hub 主机本地执行，不依赖 hub API 可用）；平台 PKI 的换发、恢复之后的核对；
// 主机入网、自建集群 etcd 恢复的本地包封；离线包与镜像同步、登录（exec 凭据插件）、
// 支持包、扩展的脚手架与发布。
//
// 子命令按对象分组（hub、cluster、host、pki、recovery、etcd、ext），跨对象的单一动作
// 在顶层（login、credential、backup、restore、mirror、support-bundle）；决定 H-5。
//
// 设计依据：总体设计 3.2、4.6、10.3；RFC 0003 第 14.1 节；RFC 0004 第 17 节。
package main
