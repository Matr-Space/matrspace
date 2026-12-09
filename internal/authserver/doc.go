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

// Package authserver 是网关内嵌的授权服务器：OIDC / OAuth 2.1、浏览器会话（BFF）、
// 令牌与集群断言的签发、签名密钥。
//
// 设计依据：总体设计 4.2；RFC 0001 第 6 节（凭据）、第 7 节（签名密钥）、
// 第 8 节（授权服务器的状态落点）。
//
// 内嵌授权服务器用 authelia.com/provider/oauth2（已验证 4，决定 C-1）；授权码取候选 B，刷新令牌与同
// 意记录取候选 A（RFC 0001 §8.2，决定 C-2）。
package authserver
