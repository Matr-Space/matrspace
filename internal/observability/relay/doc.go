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

// Package relay 是采集器（vmagent）与网关写入代理之间的指标中继（v0.3.0 实现规格 X2 §4.3；决定
// OB-2、OB-3）。网关与 agent 共用这一份代码：
//
//   - 成员集群上它跑在 matr-agent 里（:9440，Service matr-system/matr-agent-metrics）。vmagent 的远程
//     写入经它，走连接 (2)（agent 的 hub mTLS 客户端，机器证书 matr:agent:<ID>）到机器端点
//     POST /agent/v1/metrics/write（HTTPForwarder）。按集群签发、可吊销的凭据是 agent 的机器证书，
//     vmagent 手里没有任何能出本集群的凭据。
//   - hub 集群上它跑在网关里（:9440，Service matr-platform/matr-metrics-relay），直接交给写入代理
//     （FuncForwarder）。单集群模式没有 agent 证书，机器端点又只收机器证书（RFC 0002 §5.1），所以 hub
//     自己的 vmagent 走这个 hub 内部端口。
//
// 中继只认一个调用方：投射的 ServiceAccount 令牌，经本集群 apiserver 的 TokenReview（NewTokenReviewAuthenticator），
// 要求受众是 matrspace.com/metrics-relay、用户名是固定的 vmagent ServiceAccount、令牌绑定了 Pod
// （status.user.extra 里有 authentication.kubernetes.io/pod-uid）。三条各有用处：
//
//   - 受众把令牌限定在中继上。中继是明文 HTTP，令牌在集群网络里被看到，也只能拿来向本中继写本集群的
//     指标，拿不去访问 apiserver；反过来，vmagent 的普通 ServiceAccount 令牌（受众是 apiserver）也进不来。
//   - 用户名里带命名空间，别的命名空间里同名的 ServiceAccount（租户能建）不算数。
//   - 绑定 Pod 排除了长期有效的 Secret 令牌与不绑定对象的令牌；Pod 删除后令牌随之失效（apiserver 自己对
//     通过的令牌缓存约 10 秒，加上本包的 60 秒，最迟约 70 秒后中继不再放行）。
//
// 中继不看也不改请求体：删除客户端自带的保留标签、盖上不可变的 cluster_id 都在写入代理（决定 OB-2、
// OB-9）。中继只决定“谁能写”；写进哪个集群由上游的凭据（成员集群上是 agent 的机器证书，hub 上是网关
// 自己定的 hub 集群 ID）决定，客户端说了不算。
//
// 转发的规矩：
//
//   - 只复制 Content-Type、Content-Encoding、X-Prometheus-Remote-Write-Version 三个请求头（白名单，
//     与 internal/proxyhdr 的做法一样从空白开始抄），Authorization 与其余请求头一律不转发。
//   - 上游的状态码只透传 204、400、413、415、429、503，其余一律 503。vmagent 遇 400 丢弃这批数据，
//     其余状态码都留在磁盘缓冲里重试；只有 204 算写成，认不出的状态码（包括别的 2xx 与重定向）按 503
//     处理，数据宁可重发也不被当作已经写进去。
//   - 成员集群上 agent 的身份还没就绪（还没入网、证书不可用）时回 503（WithReadiness）。
//
// 先认证再做其余的事：没有通过认证的请求不占转发名额、不读请求体，未就绪也只告诉通过认证的调用方。
// TokenReview 的结果按令牌的 SHA-256 缓存（通过 60 秒且不超过令牌自身的过期时间，拒绝 10 秒，LRU 1024），
// 同一令牌并发的复核合并成一次，同时进行的复核最多 4 个：伪造令牌的洪水打不垮本集群的 apiserver，
// 也挤不掉缓存里已经通过的 vmagent。
//
// 依赖方向（决定 XK16）：本包由网关与 agent 共用，不引用 internal 下的任何包（imports_test.go 核对）。
package relay
