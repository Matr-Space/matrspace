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

// Package api 是平台 API 类型所在的独立 Go module（matrspace.com/matrspace/api），
// 见总体设计 10.1。
//
// 各 API 组按 <组>/v1alpha1 的目录放置，组名为 <组>.matrspace.com。本 module 只有归内核的六组：
// iam、tenant、cluster、delivery、extension、ops。
//
// 归扩展的组不在本 module：app.matrspace.com（应用交付扩展）与 ai.matrspace.com（助手扩展与
// 算力套件）的类型与 CRD 随各自的扩展包交付（总体设计第 6 节；RFC 0003 §3.2、§7.2），放在
// extensions/<名>/ 下，见 extensions/README.md。
//
// 资源清单以总体设计第 6 节为准，再加四份 RFC 建议补充的资源名（RFC 0001 第 14 节、
// RFC 0002 第 15 节、RFC 0003 第 15 节、RFC 0004 第 21 节）；这些名称与字段都待 RFC 评审。
// RFC 标为“仅当某验证结论为候选 B 时才有”的资源（RFC 0001 的 OAuthGrant、
// OAuthAuthorizationCode）不建。每个组包的 doc.go 列出本组的资源与范围。
//
// 脚手架阶段每个类型只有 Spec 与 Status 的骨架：Status 里有 ObservedGeneration 与标准
// Conditions，其余字段以 TODO 指出该在哪份 RFC 的哪一节定。
//
// 已有主机 provider 的 infrastructure.cluster.x-k8s.io 类型不在本 module，
// 放在根 module 的 providers/host/api/。
package api
