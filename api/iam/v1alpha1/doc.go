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

// Package v1alpha1 是 iam.matrspace.com 组的 v1alpha1 版本：平台的身份与授权资源。
//
// 归属：内核。依据：总体设计 4.2、4.3、第 6 节；RFC 0001（API、身份与授权模型）§14。
//
// 本组的资源如下，名称已按 RFC 定稿，字段随实现写定、以 RFC 定稿文本为准；各类型的注释写明用途、
// 范围与依据：
//
//   - User（集群级）
//   - Group（集群级）
//   - IdentityProvider（集群级）
//   - AccessToken（带命名空间）
//   - OAuthClient（集群级）
//   - RoleTemplate（集群级）
//   - GlobalRole（集群级）
//   - GlobalRoleBinding（集群级）
//   - MemberClusterRole（集群级）
//   - MemberClusterRoleBinding（带命名空间）
//   - WorkspaceRole（集群级）
//   - WorkspaceRoleBinding（带命名空间）
//   - ProjectRole（集群级）
//   - ProjectRoleBinding（带命名空间）
//   - Revocation（带命名空间）
//   - MCPAccessPolicy（集群级）
//   - PlatformServiceAccount（带命名空间）
//   - OAuthGrant（带命名空间，matr-identity）
//   - OAuthAuthorizationCode（带命名空间，matr-identity）
//   - OAuthPKCEChallenge（带命名空间，matr-identity）
//
// 最后三种是授权服务器的状态（RFC 0001 §8.1、§8.2、§14，名字已定，决定 H-7）：授权记录（刷新令牌族的
// 状态加同意记录，候选 A，决定 C-2）、授权码（候选 B，验证 4）、PKCE 重用记录（决定 C-4）。它们与
// AccessToken、Revocation 合称身份状态，只该由网关（与回收它们的控制器）写，不经 /apis 暴露。
//
// TODO(决定 K-18)：身份状态的两层保护——hub 代理对这五类资源回 403（计划 P2.3）、准入策略
// matr-identity-state-protect（MCP 规格 14.5 第 2 条，扩到 accesstokens，计划 P3.C）——都还没有：现在
// chart 的 platform-admin 对 iam 组有 *、platform-viewer 能读，hub 代理也放行整个 iam 组。
//
// 四级角色、四种绑定与 RoleTemplate 共用的类型在 rbac_types.go；授权服务器状态对象的命名在 names.go。
//
// +kubebuilder:object:generate=true
// +groupName=iam.matrspace.com
package v1alpha1
