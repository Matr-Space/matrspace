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

// Package manifest 是发布的版本清单（release.matrspace.com/v1alpha1 ReleaseManifest，决定 K-95）：类型、
// 严格解码与校验、从仓库或离线包读取并按根公钥验签（LoadVerified），以及防降级（CheckDowngrade 与本机
// 状态文件，决定 K-103）。
//
// 版本清单是供应链里唯一由项目根钥匙签名的 OCI 制品（决定 K-93）。它列出这个版本每个制品的 digest、
// 制品签名用的发版公钥、版本元组与包的清单。信任的传递是：编进二进制的根公钥 → 清单的根签名 → 清单里的
// digest 与发版公钥 → 每个制品。所以取用制品的一方（matrctl、主机 agent、内置 Bundle 的解析）只认
// 已验签清单里的 digest，从不按标签解析制品（RFC 0004 §5.5、§7.3）。
//
// 清单在仓库里是 <前缀>/release/manifest:<版本>，一层 application/vnd.matrspace.release.manifest.v1+json；
// RFC 0004 §5.4、§5.5 说的“版本清单的 digest”就是这个制品的 OCI manifest digest。
//
// 版本号的写法受决定 K-69 约束：防降级按语义化版本比较，候选与开发构建若排在下一个正式版本之上，装过
// 之后正式版本会被当作降级拒绝，所以预发布段只允许 alpha.<n>、beta.<n>、rc.<n>，各自可再带一段数字
// （v0.3.0-alpha.1.<n>、v0.3.0-beta.<k>.<n>、v0.3.0-rc.<k>.<n>）。Validate 拒绝别的写法，签名之前的
// 发布工具与验签之后的使用方用的是同一条规则。
package manifest
