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

// Package v1alpha1 是 extension.matrspace.com 组的 v1alpha1 版本：扩展的来源、信任、
// 安装与扩展点资源。
//
// 归属：内核。依据：总体设计 4.7、4.8、第 6 节；RFC 0003（扩展契约）§15。
//
// 本组的资源如下，名称已按 RFC 定稿，字段随实现写定、以 RFC 定稿文本为准；各类型的注释写明用途、
// 范围与依据：
//
//   - Catalog（集群级）
//   - Extension（集群级）
//   - ExtensionVersion（集群级）
//   - Installation（集群级）
//   - APIRoute（集群级）
//   - UIPlugin（集群级）
//   - ToolSet（集群级）
//   - TrustRoot（集群级）
//   - FormHint（集群级）
//   - ColumnSet（集群级）
//   - Dashboard（集群级）
//
// RoleTemplate 在 iam 组（RFC 0003 §10.1）。<扩展名>.ext.matrspace.com 形式的组只是 RBAC
// 里的权限点命名空间，不对应任何 API（RFC 0003 §8.5、§15）。
//
// +kubebuilder:object:generate=true
// +groupName=extension.matrspace.com
package v1alpha1
