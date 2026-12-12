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

// Package kubeadm 是主机 agent 的 CABPK 引导适配器与 kubeadm 执行（RFC 0004 §5.6、§9.3；lc §9.6）。
//
// 分两步，对应 Bootstrap 操作的 Validate 与之后的几步（lc §9.7.4）：
//
//  1. ParseCloudConfig：按解析契约读 CABPK 渲染好的 cloud-config（格式只认 cloud-config；顶层只有
//     write_files 与一条固定形式的 runcmd；write_files 的路径在 RFC 的精确清单里），按约束表检查其中的
//     kubeadm 配置，再做确定性补全（节点名、node-ip、provider-id、节点地址、imagePullPolicy、criSocket、
//     kubelet 可自设的标签与污点）。只补模板留空的字段，模板显式填了不同的值就拒绝。结果是一份 Plan，
//     其中 runcmd 只用来判定是 init 还是 join，从不执行（第 5 条）。
//  2. Run：先重新核对 Plan（Plan.Validate：Plan 的字段是导出的，可能被调用方改过或从存储读回），把文件写到
//     主机上，把所选 CNI 的名字模式登记进安装清单（类别 CNI），按需写 kube-vip 清单，调用 kubeadm init 或
//     join（固定 --v=2），首台控制面把 kube-vip 从 super-admin.conf 换到 admin.conf 并等端点恢复，最后写
//     哨兵文件。
//
// 主机 agent 不信任 hub：hub 一侧的准入策略对同样的字段把关（lc §10.4），这里照样再查一遍，hub 失守时
// 准入策略可以被改掉（RFC 0004 §5.6）。
//
// 允许清单（各组件 extraArgs、featureGates、kubelet 参数、skipPhases）是暂定的：testdata/provisional 的金样是
// 按 CABPK v1.15.0 的模板源码与 lc §7.6.3 的集群模板手写的，不是从真实控制器采集的；它们是拒绝用例、Run
// 测试与模糊测试的底稿，不是清单的证据。X1-14 在 kind 上采集真实输出（lc §13.3 K2）放进
// testdata/cabpk-v1.15（与 provisional 并存）之后，清单才冻结；之后改清单必须有采集的金样作证。
package kubeadm
