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

// Package v1alpha1 是 tenant.matrspace.com 组的 v1alpha1 版本：租户层级（企业空间、
// 项目）、配额与命名空间归属。
//
// 归属：内核。依据：总体设计 4.3、第 6 节；RFC 0001 §10、§14。
//
// 本组的资源如下，名称已按 RFC 定稿，字段随实现写定、以 RFC 定稿文本为准；各类型的注释写明用途、
// 范围与依据：
//
//   - Workspace（集群级）
//   - Project（带命名空间）
//   - WorkspaceQuota（带命名空间）
//   - NamespaceClaim（集群级）
//
// +kubebuilder:object:generate=true
// +groupName=tenant.matrspace.com
package v1alpha1
