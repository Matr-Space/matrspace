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

// Package observability 是阶段一“基础监控”在内核里的代码（v0.3.0 实现规格 X2；总体设计 4.1 的
// “可观测访问代理”，硬约束 5；RFC 0001 §3.1、§11.3）。指标后端（VictoriaMetrics 单机版）与采集器
// （vmagent）是系统扩展 observability 的两半，装在 matr-ext-observability* 命名空间里；内核只做
// 两件事：写入经网关改写集群标签后转给后端，读取只经网关的固定查询。后端没有绕过网关的入口
// （NetworkPolicy 只放网关的 Pod 进 :8428，后端另要基本认证，凭据只有网关读得到）。
//
// 子包与它们所在的一侧：
//
//   - backend（hub 侧）：网关访问后端的唯一客户端。只请求 /api/v1/write、/api/v1/query、
//     /api/v1/query_range 三个路径，不做任何通用转发；凭据从 Secret 读，不经命令行。
//   - write（hub 侧）：远程写入代理。机器端点 POST /agent/v1/metrics/write（agent 机器证书）与 hub 的
//     指标中继都经它：删掉客户端自带的保留标签，盖上不可变的 cluster_id（决定 OB-2、OB-9）。
//   - catalog、query、access（hub 侧）：固定查询目录、/ext/-/observability 的处理器与 hub 上的
//     SubjectAccessReview（决定 OB-4、OB-5）。
//   - relay（两侧共用）：采集器到网关之间的中继，成员集群上跑在 matr-agent 里，hub 上跑在网关里。
//
// 依赖方向由 .golangci.yml 的 depguard 管：hub 侧的子包（含本包）不引用 internal/agent 与
// internal/controllers；relay 由网关与 agent 共用，不引用任何一侧，也不引用 hub 侧的可观测子包；
// agent 在可观测子包里只能引用 relay（决定 XK16）。
package observability
