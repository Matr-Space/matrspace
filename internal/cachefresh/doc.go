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

// Package cachefresh 判断认证所依赖的 informer 缓存是否新鲜（RFC 0001 §8.3“缓存的新鲜度”；决定 K-40）。
//
// 撤销列表、组展开等身份缓存落后时，网关不能带着旧数据放行：已登出的会话、已撤销的令牌、刚被解除的
// 角色绑定会在落后的那段时间里继续生效。§8.3 的规则是：未同步时副本不就绪；任一类落后超过 60 秒（初值），
// 对依赖它的新请求一律 503，不放行。两份规格各自想了一个“落后”的信号（租户规格 §11.1：informer 同步加
// watch 错误；MCP 规格 10.3：撤销列表的心跳），决定 K-40 把它们收成这一个包：
//
//   - Tracker 记一类缓存的三个信号：是否已同步（Synced）、第一次未恢复的 watch 错误从何时起
//     （WatchErrorSince）、最近一次心跳距今多久（HeartbeatAge）。按 Policy 选用哪几个信号，Check 给出
//     结论：新鲜时返回 nil，否则返回 *StaleError（errors.Is 对 ErrStale 成立）。
//   - 映射到 HTTP 由调用方做：网关的验证器把它包进 identity.ErrUnavailable，认证过滤器回 503 与
//     Retry-After: 5（RetryAfter）；令牌端点等不经认证过滤器的地方按同一个秒数写。本包不引用网关，
//     组展开（internal/authz/expand）与撤销列表（internal/authserver/revocation）都能用它。
//   - 指标 matr_identity_cache_stale{kind}：每类一条，落后时为 1。Check 与 Run 都会更新它，Run 另把
//     “新鲜 → 落后”“落后 → 新鲜”的转变写进日志，没有请求时告警也能触发。
//   - Router 把 client-go reflector 的 watch 错误按对象类型分给各 Tracker，挂在 controller-runtime 缓存的
//     DefaultWatchErrorHandler 上。
//
// 信号的局限（写在这里，免得调用方以为 watch 错误能单独证明“恢复了”）：client-go 的 reflector 在出错后
// 重试成功时没有回调；本包把“之后又收到了事件”“informer 的 LastSyncResourceVersion 变了”“收到了心跳”
// 当作已恢复。一类对象长时间没有变化时（安静期，H-8），出过一次 watch 错误之后可能一直等不到这几种信号，
// 超过 MaxStaleness 就按落后处理——失败方向是关闭，但会误报。撤销列表因此用心跳（controller-manager 每
// 15 秒改一次心跳对象，见 internal/authserver/revocation/heartbeat），不用 watch 错误；组展开选哪几个信号
// 由它自己的计划项定（v0.3.0 计划 P2.8）。
package cachefresh
