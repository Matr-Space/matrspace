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

// Package cleanup 是主机 agent 的 Reset 操作在主机上的白名单清理与残留扫描（RFC 0004 §11.2；实现规格
// lifecycle §9.7.6，X1-5b）。它是原型清理第 4 版（spike/01 的 v01-cleanup.v4.sh）与 host/hostcheck.sh
// 的移植，限定在白名单之内：
//
//   - 除 kubeadm reset 自己负责的东西（/etc/kubernetes、/var/lib/kubelet、/var/lib/etcd、/run/kubeadm、
//     /run/cluster-api 与 kubelet 的两条 iptables 链）和容器运行时的 Pod（CRI 的沙箱与 cni-* 网络命名空间）
//     之外，只删安装清单（internal/hostagent/inventory）里登记的项，不靠排除列表（总体设计 4.5）。
//     Cilium 的名字由 kubeadm.Run 在 Bootstrap 时按 CNI 适配层登记（internal/hostops/cni）。
//   - 每个登记项的去留按它的类别（inventory.Category.Retention）：重入删 kubeadm 生成的文件、etcd 与
//     kubelet 数据、CNI、平台写入的节点配置；回收另删镜像、已落盘的制品与声明的本地卷里的内容。预检修复、
//     宿主包、agent、身份、审计、节点运行时从不删。
//   - 原型里整片删除的几处改成按名字删：iptables 不再对 filter/nat/mangle/raw 做 -F、-X，只删登记的链
//     与跳到它们的规则（iptables-restore --noflush 一次提交）；/etc/cni/net.d 不再 rm -rf *，只删 Cilium
//     写的配置与 .cilium_bak；tc 过滤器按优先级与句柄逐个删，XDP 只卸名字匹配的程序；VIP 取自状态文件，
//     不是常量。
//   - 删目录树从不进到挂载点里（读挂载表，/var/lib/kubelet 下 kubelet 的卷挂载先卸载，别处的挂载点跳过
//     并报失败），也不进到保留的子树里：/etc/kubernetes/matrspace、node-feature-discovery 的特征目录与
//     containerd 的配置片段目录（计划 XK27）、agent 的目录、声明的本地卷。符号链接不跟随。
//
// 用法（主机 agent 的 Reset 操作，X1-3b）：
//
//	plan, err := cleanup.BuildPlan(cleanup.Options{Semantics: …, Manifest: m, LocalVolumes: …, VIPs: …})
//	report, err := cleanup.Run(ctx, cleanup.Env{Root: "/", Exec: cleanup.OSExecutor{}, OnChange: journal…}, plan)
//	if report.Err() == nil {
//	    // 解除绑定（state.ClearBinding），注销 plan.Unregister()；回收时另清掉 state.Staged。
//	}
//
// BuildPlan 是纯函数，可以对照安装清单单独测试（重入与回收各删什么、留什么）；Run 经 Executor 运行
// 命令、经 Mounter 读挂载表，测试用临时目录树与假的主机。Run 的每一步都是幂等的，中断之后重跑是安全的；
// 最后的残留扫描（Judge）不为空时 Reset 失败，报告列出残留。
package cleanup
