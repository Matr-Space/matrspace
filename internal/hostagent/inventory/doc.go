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
//     protectedPaths）。重置时要删的类别的文件、目录与挂载点只能在这个类别的允许位置下（白名单，
//     例如 CNI 只在 /etc/cni/net.d/、/var/lib/cilium 等处，EtcdData 只是 /var/lib/etcd）；Agent 类只能
//     是二进制、单元文件与配置目录，数据目录、身份、状态、本清单与审计都不能登记；/etc/hosts 只能作
//     HostsBlock 登记，系统的核心文件不能作 File 登记（预检修复改写的三个除外）。见 paths.go。
//   - 名字与规则的模式只能在末尾带 *，之前至少 3 个字符；网络规则的标识是固定的几类
//     （iptables-chain:、ip-rule-pref:、route-table:、tc-filter:、xdp-program:），没有能写成通配
//     而删掉整张表的一段；防火墙规则不接受模式。见 rules.go。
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
// ManagedPath 是“某个路径归不归平台管”的判断（引导适配器、S-03、S-06 用）：拿不准时不回答“不管”，
// 非规范的路径报错，比对前解析父目录里的符号链接（/usr 合并的系统上 /lib 与 /usr/lib 是同一处）。
//
// 写入经 internal/hostagent/state/atomicfile：原子替换，读改写在 manifest.json.lock 的 flock 下。
package inventory
