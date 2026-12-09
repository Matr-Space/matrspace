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

// Package v1alpha1 是 cluster.matrspace.com 组的 v1alpha1 版本：成员集群的清单、分组、
// 模板，以及注册与状态上报。
//
// 归属：内核。依据：总体设计 4.4、4.5、第 6 节；RFC 0002（agent、隧道与下发）§8、§15；
// RFC 0004 §18、§21。
//
// 本组的资源如下，名称已按 RFC 定稿，字段随实现写定、以 RFC 定稿文本为准；各类型的注释写明用途、
// 范围与依据：
//
//   - Cluster（集群级）
//   - ClusterSet（集群级）
//   - ClusterTemplate（集群级）
//   - Enrollment（带命名空间）
//   - ClusterReport（带命名空间）
//
// ClusterProfile（multicluster.x-k8s.io）是上游类型的只读投影，不在本组（总体设计第 6 节，
// RFC 0002 §8.4）。
//
// +kubebuilder:object:generate=true
// +groupName=cluster.matrspace.com
package v1alpha1
