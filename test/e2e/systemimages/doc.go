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

// Package systemimages 是出口第 8 条（hub 宕机时系统 Pod 重启、重新调度都不必拉取镜像）的审计：对系统命名空间
// 里的每个 Pod，核对拉取策略不是 Always、镜像能对到版本清单里带相应角色的条目、节点上的这个镜像已钉住
// （实现规格 supplychain §14.3；lc §11.2 对 matr-ext-cluster-lifecycle 的修订）。
//
// 审计的规则（Audit）不带构建约束，单元测试随 go test ./... 运行；拿 kind 集群跑的用例带构建约束 e2e：
//   - TestSystemImagesAudit 读一个集群的 Pod 与各节点 crictl images 的输出做审计，需要版本清单里的镜像表
//     （MATR_E2E_SYSTEM_IMAGES），没有时跳过：kind 集群里的系统镜像来自 kind 的节点镜像，不是离线包；
//   - TestImportImagesOnKindNode 经 docker exec 在 kind 节点的 containerd 上跑 hostops.ImportImages，核对
//     两个名字都导入、钉住、CRI 能按 digest 名解析（实现规格 supplychain §20 风险 5 在 kind 上的那一半）。
//
// 安装自检里的 tools/check-system-images.sh 由 P4.2 按同样的规则写，这里的规则是它的对照。
package systemimages
