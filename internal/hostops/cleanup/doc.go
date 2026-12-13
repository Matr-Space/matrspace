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
//     /run/cluster-api 与 kubelet 的两条 iptables 链）、容器运行时的 Pod（CRI 的沙箱与 cni-* 网络命名空间）、
//     kubelet 的 Pod 日志（/var/log/pods 里的东西与 /var/log/containers 里 kubelet 建的链接）和回收时
//     containerd 的 k8s.io 名字空间里的全部镜像之外，只删安装清单（internal/hostagent/inventory）里登记的
//     项，不靠排除列表（总体设计 4.5）。Cilium 的名字由 kubeadm.Run 在 Bootstrap 时按 CNI 适配层登记
//     （internal/hostops/cni）。
//   - kubelet 的 Pod 日志（RFC 0004 §11.2 “kubelet 的 Pod 目录”，检查点 1 的 S17）：kubeadm reset 不删，
//     安装清单也登记不了（/var/log 是系统目录），所以同 kubeadm 的目录树一样是固定的名字，两种语义都删：
//     /var/log/pods 里的全部东西（目录本身留下），/var/log/containers 里名字以 .log 结尾、指向
//     /var/log/pods 的符号链接（目录与别的项留下）。残留扫描核对两处都不再有剩下的。两处解析后落在
//     保留的位置里时（/var/log 指向声明的本地卷里）不删、报失败，扫描也不报干净。
//   - 每个登记项的去留按它的类别（inventory.Category.Retention）：重入删 kubeadm 生成的文件、etcd 与
//     kubelet 数据、CNI、平台写入的节点配置；回收另删已落盘的制品与声明的本地卷里的内容。预检修复、
//     宿主包、agent、身份、审计、节点运行时从不删。
//   - 镜像（RFC 0004 §11.2 “containerd 的镜像”）：重入全部保留；回收删 k8s.io 名字空间里的全部镜像，不只
//     是登记的（登记的只有暂存的平台镜像，kubelet 为租户拉下的镜像从不登记；lc §9.7.6 “每个登记的 Image”
//     的写法收窄了 RFC，检查点 1 的 S16），再删这个名字空间里的租约、同步做一次垃圾回收，让镜像层的
//     blob 与快照也从磁盘上消失；残留扫描核对不再有镜像与内容。暂存的平台镜像在下一次认领之前重新
//     StageArtifacts（决定 L-28）。
//   - 原型里整片删除的几处改成按名字删：iptables 不再对 filter/nat/mangle/raw 做 -F、-X，只删登记的链
//     与跳到它们的规则（iptables-restore --noflush 一次提交）；/etc/cni/net.d 不再 rm -rf *，只删 Cilium
//     写的配置与 .cilium_bak；tc 过滤器按优先级与句柄逐个删，XDP 只卸名字匹配的程序；VIP 取自状态文件，
//     不是常量。
//   - 删目录树从不进到挂载点里（读挂载表，/var/lib/kubelet 下 kubelet 的卷挂载先懒卸载，别处的挂载点
//     跳过并报失败；删的时候逐层经 openat 核对挂载 ID，读挂载表之后才出现的挂载点也不进去），也不进到
//     保留的子树里：/etc/kubernetes/matrspace、node-feature-discovery 的特征目录与 containerd 的配置片段
//     目录（计划 XK27）、agent 的目录、声明的本地卷。符号链接不跟随。一次卸载有 CommandTimeout 的时限，
//     卡住的 NFS 卷不会让 Reset 停在那里。
//   - kubelet 或容器可能还在时（StopKubelet、RemoveContainers 失败，或 kubelet 仍在运行），不删
//     /var/lib/kubelet 里的东西与 Pod 日志、不清空本地卷，Reset 失败。
//   - 本地卷不能在 /var/lib/kubelet 里：kubeadm reset 的 cleanup-node 阶段卸载并清空那里，Keep 管不到
//     （BuildPlan 拒绝；与 lc §9.7.6 “声明的本地卷路径除外”的写法不同，见 localVolumeForbidden）。回收
//     清空本地卷之前，Run 要求调用方经 Env.VerifyLocalVolumes 按预检 D-04 再校验一次。
//
// 用法（主机 agent 的 Reset 操作，X1-3b）：
//
//	plan, err := cleanup.BuildPlan(cleanup.Options{Semantics: …, Manifest: m, LocalVolumes: …, VIPs: …})
//	report, err := cleanup.Run(ctx, cleanup.Env{Root: "/", Exec: cleanup.OSExecutor{}, OnChange: journal…,
//	    VerifyLocalVolumes: preflight D-04…}, plan)
//	if report.Err() == nil {
//	    // 解除绑定（state.ClearBinding），注销 plan.Unregister()；回收时另清掉 state.Staged。
//	}
//
// BuildPlan 是纯函数，可以对照安装清单单独测试（重入与回收各删什么、留什么）；Run 经 Executor 运行
// 命令、经 Mounter 读挂载表，测试用临时目录树与假的主机。Run 的每一步都是幂等的，中断之后重跑是安全的；
// 最后的残留扫描（Judge）不为空时 Reset 失败，报告列出残留。
package cleanup
