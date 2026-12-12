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

// Package catalog 是可观测访问代理的固定查询目录（v0.3.0 实现规格 X2 §4.4；决定 OB-4）。
//
// 阶段一不接受用户提交的 PromQL（总体设计 4.1“可观测访问代理”；RFC 0001 §11.3）：网关只执行编译进
// 二进制的这张表里的查询，客户端只能给出查询 ID、集群名与时间参数。每条表达式只有一个占位符
// $CLUSTER_ID，而且只出现在带引号的 cluster_id 等值匹配里；渲染时代入的是已解析、已授权的不可变集群
// ID（决定 OB-9），ID 的字符集限为 DNS 标签，所以代入不会改变表达式的结构。这是第一层过滤；后端
// 客户端另以 extra_label=cluster_id=<ID> 发出第二层，两层互不依赖（obs §0 第 4 点、§15 第 7 条）。
//
// 表达式里每个指标选择器都必须恰好带一个 cluster_id="$CLUSTER_ID"，不得有 offset、@ 与子查询，输出
// 标签只能是 by (…) 里出现过的名字。这些静态性质由 catalog_test.go 用 VictoriaMetrics 的 MetricsQL
// 解析器检查（只在测试里引用，不进产品代码）。
//
// GPU 的查询按决定 OB-10 同时认 dcgm-exporter 4.9 起的新名字与 4.9 之前的旧名字（用 or 回落）；
// 查询 ID 以 cluster.gpu. 开头的几条是控制台 GPU 面板与 X4.9 共用的契约（计划 §12.2.4 gpu AM-7），
// 不改名。
//
// 本包只依赖 internal/assertion，网关的访问代理（internal/observability/query）与测试都引用它。
package catalog
