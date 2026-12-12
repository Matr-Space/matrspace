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

// Package query 是可观测访问代理 /ext/-/observability/ 的处理器（v0.3.0 实现规格 X2 §4.5；决定
// OB-4、OB-13；RFC 0001 §11.3；总体设计 4.1“可观测访问代理”与硬约束 5）。
//
// 阶段一只有三个 GET，只有集群范围，只执行固定目录（internal/observability/catalog）里的查询：
//
//	GET /ext/-/observability/query                 目录（QueryCatalog）
//	GET /ext/-/observability/access?cluster=<名>   调用者能不能看这个集群的指标（AccessReview）
//	GET /ext/-/observability/query/{id}?cluster=<名>[&start&end&step | &time]   查询结果（QueryResult）
//
// 处理 query/{id} 的顺序（obs §4.5）：
//
//  1. 只收 console 通道、凭据类别为会话、oidc 访问令牌或个人访问令牌的已认证主体；MCP 令牌与扩展
//     凭据在认证一步就被拒（RFC 0001 §3.2、§6.1），这里再拒一次。
//  2. 参数严格白名单：不认识的参数、重复的参数、形状不对的集群名一律 400。客户端给不出表达式，也给
//     不出 match[]、extra_label、cluster_id 之类会被后端解读的参数。
//  3. 按用户的令牌桶限流（每个请求都可能触发一次 hub 上的访问检查，所以限流放在访问检查之前）。
//  4. 解析集群（结果先留着）；凭据范围（个人访问令牌限于别的集群或企业空间时）不允许就 403；hub 上
//     的访问检查不允许就 403。集群不存在时同样是 403：无权的调用者得不到“哪些集群存在”的信息。
//  5. 有权之后才区分：集群不存在 404，集群 ID 冲突 409，还没有 ID 503；再解析一次，ID 变了 409
//     （与删除重建赛跑）。
//  6. 查目录，没有这条查询 404；按查询类别校验时间参数，算出步长。
//  7. 全局并发上限（等待至多 2 秒）；用已授权的集群 ID 渲染表达式，交给后端。后端不可用 503，超时
//     504，响应解析不了或不合预期 502（Backend 的错误约定）。返回之后再解析一次集群，ID 变了 409：
//     结果只在“名字仍指向这个 ID”时交出去。
//  8. 按自己的格式重新序列化：只留目录列出的标签（cluster_id 从不出现），标签值截到 253 字节，数值
//     经 strconv 解析后重新格式化，解析不了的 502。后端的字节从不原样写回（硬约束 5）。
//
// 每个响应（含错误）都带 Content-Type: application/json、X-Content-Type-Options: nosniff、
// Content-Security-Policy: sandbox; default-src 'none' 与 Cache-Control: no-store；错误是 Kubernetes
// 的 Status，kubectl get --raw 能直接打印。
//
// 本包只定义处理器与它依赖的接口；实现分别在 internal/observability/access（hub 上的
// SubjectAccessReview，X2.5）、internal/observability/backend（后端客户端，X2.1）与网关组装的适配器
// （cmd/matr-apiserver/wire_observability.go，X2.5）。集群解析的结果用本包自己的 Cluster 类型，由
// 组装代码从网关的集群解析结果转换（计划 §12.1 XK14），所以本包不依赖网关过滤器链的内部类型。
package query
