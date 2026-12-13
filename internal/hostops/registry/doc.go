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

// Package registry 是 hub 内置仓库在主机上的部分：zot 的配置、htpasswd、systemd unit、安装与就绪检查，以及
// containerd 信任这个仓库用的 certs.d 主机配置（实现规格 supplychain §12，决定 K-99 即 SC-7 的形态 (a)）。
//
// 仓库是 hub 主机上的 systemd 服务 matr-registry（zot v2.1.24），TLS 证书由服务端中间 CA 签发（matrctl pki
// registry-cert），htpasswd 里只有两个用户：matr-import 可写 <前缀>/**，matr-reader 只读；平台路径不给
// delete，保留策略不删未打标签的子清单与 referrer（总体设计 1.8“已发布的公共制品不删除”）。
//
// 配置的字段名对照 zot v2.1.24 的源码（pkg/api/config/config.go，经 viper 按不区分大小写的键读入）与
// examples/config-policy.json、config-retention.json、config-tls.json、config-docker-compat.json。几处行为也按源码
// 确认过：
//   - accessControl 取匹配的最长模式（pkg/api/authz.go），所以 <前缀>/** 的策略压过 ** 的空策略；
//   - 保留策略里没有 keepTags 时 HasTagRetention 为假，标签不受保留规则影响；deleteUntagged 显式为 false 时
//     不删未打标签的清单（多架构索引的子清单、referrer 都是未打标签的）；
//   - htpasswd 只认 bcrypt、SHA-256/512 crypt，这里一律用 bcrypt（cost 10）；
//   - 不写 http.compat 时只收 OCI 的 manifest 与 index，docker schema 2 manifest 与 manifest list 的 PUT 回 415
//     （pkg/storage/common 的 IsSupportedMediaType）。上游镜像原样保留（决定 K-100），所以总是写 ["docker2s2"]
//     （决定 K-108）；这在真实的 zot 上由 test/integration/supplychain 核对。
//
// 每次安装都重启服务，不依赖 zot 的热加载（实现规格 supplychain §13、§20 风险 4）。安装以 root 运行，只接管
// 只有 root 能改的路径：配置与存储目录互不包含，上级目录归 root 且不可被别人写，目录与文件都不跟随符号链接，
// 已有的非空目录属主不对就拒绝接管（Install 的文档）。
package registry
