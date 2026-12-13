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

// Package authorigin 是认证源（决定 H-2；RFC 0001 §4.1、§6.10；MCP 规格第 8 节 W4；决定 K-44、K-45）：
// 首装时固定的第二个主机名（--auth-url），与 hub 入口同一个监听、同一张入口证书，只放登录、同意与重新
// 认证这几个页面。
//
// 为什么要另一个主机名：控制台的源上将来会跑扩展的前端插件（RFC 0003 §9.5）。登录页、同意页与重新认证
// 页如果和它们同源，同源的脚本就能读写这些页面、替用户点“同意”或填口令。放到另一个主机名上，浏览器的
// 同源策略把两边隔开；cookie 不按端口隔离，所以只差端口不行（OriginOptions 的校验）。
//
// 组成：
//
//   - Split（split.go）：挂在 RejectIdentityHeaders 之后、路由之前，按规范化的 Host（小写、去掉结尾的点与
//     默认端口 443）分流。认证源上只有 GET/POST /login、POST /logout、GET/POST /oauth/authorize、
//     /oauth/reauth，其余一律 404；主入口上的 /oauth/authorize 与 /oauth/reauth 返回 404。认证源的全部
//     响应带 SecurityHeaders（不许被嵌入、不缓存、不带 Referer）。
//   - Server（server.go）：认证源上的登录与登出。会话 cookie __Host-matr-authn 用 session 用途的密钥
//     认证加密，附加数据是 cookie 名（cookie.go），所以主入口的会话 cookie __Host-matr-session 拿到这里
//     解不开，反之亦然；内容与主入口的会话相同（会话 ID、用户、认证时间、空闲 2 小时、绝对 12 小时）。
//     __Host-matr-authn-csrf 是同意表单与登出的双重提交。登录成功只种认证源的 cookie；then 只接受认证源上
//     的 /oauth/authorize?…（SafeAuthThen，then.go）。登出写 Session 撤销条目，带用户 UID（接近上限时能
//     升级、能合并）。会话每次使用都按撤销列表核对，撤销列表落后时 503（internal/authserver/revocation）。
//     登录与重新认证的失败限速、口令核对的并发上限默认与主入口的 /login 共用进程里的同一个
//     loginlimit.Limiter（internal/authserver/loginlimit）：失败过多 429，槽位满 503 加 Retry-After。
//
// 控制台的登录在 v0.3.0 仍在主入口（决定 K-45），两处 cookie 相互独立。授权端点（同意页）与重新认证页由
// 各自的计划项挂到 Server.Authorize、Server.Reauth（v0.3.0 计划 P2.9、P3.4），它们经 Server.Session、
// RedirectToLogin、CSRFToken、CheckCSRF 用这里的会话。
//
// --auth-url 在 v0.3.0 计划 P4.1（安装器）之前可选（决定 K-44）：没给时不分流，网关照旧只有主入口，
// OAuth 的授权端点回 501。
package authorigin
