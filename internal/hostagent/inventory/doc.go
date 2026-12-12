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

// Package inventory 是主机 agent 的安装清单（/var/lib/matr-hostagent/manifest.json；RFC 0004 §5.8、
// §11.2；实现规格 lifecycle §9.2.4）：主机 agent 放到主机上的每一样东西都登记在这里——文件与目录、
// systemd 单元、sysctl 与内核模块的配置片段、网络规则的表名或链名、CNI 接口的名字模式、经离线软件源
// 安装的包、预检修复的改动、导入的镜像——每项标明类别（§11.2 那张表的一行）与来源操作。
//
// 它是白名单清理（Reset，lifecycle §9.7.6）唯一的依据：除 kubeadm reset 自己负责的文件外，清理只删
// 这里登记的项，不靠排除列表（总体设计 4.5）。所以本包把“登记错了会删错东西”当作首要风险：
//
//   - 路径类的项必须是规范的绝对路径，且不能是系统目录本身（/、/etc、/usr、/var/lib 等，见
//     protectedPaths）；agent 自己的目录（/var/lib/matr-hostagent、/etc/matr-hostagent）里只能登记
//     Agent 类，或 artifacts/ 下的 StagedArtifact。
//   - 每个类别在 Reset 时的去留按 §11.2 固定（Category.Retention）。目录项会连同里面的东西一起删，
//     所以目录里的项不能比目录留得更久：重入时要删的目录里，不能登记重入时要保留的项（例如 CNI
//     目录里不能有 PreflightFix 的文件）。违反时登记失败。
//   - 同一项（种类, 路径）只属于一个类别；再次登记同一项只更新 digest 与来源操作，换类别要先注销。
//   - 文件缺失（install 之后被删）或损坏时，登记与读取都失败（ErrNotFound、ErrCorrupt），不从空清单
//     重新开始：那会让清理以为平台什么都没放过。只有 install 用 Create 建立空清单。
//
// 使用约定（写入方，即 X1-2 的修复与 X1-3b 的操作）：先登记、后落盘，先删除、后注销。崩溃发生在
// 两步之间时，清单里多一项不存在的东西（清理时跳过），而不会少一项存在的东西（清理时漏掉）。
//
// 写入经 internal/hostagent/state/atomicfile：原子替换，读改写在 manifest.json.lock 的 flock 下。
package inventory
