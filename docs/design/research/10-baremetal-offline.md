# 调研 10：裸机 / VM 离线装机

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核结论：对方给出的版本号、日期与生命周期事实（Kubernetes、containerd、etcd、Cilium、Cluster API、四个发行版族）经一手页面逐条核对基本属实，“矩阵钉到具体版本并排除 cgroup v1 / EL8”“基线改为 containerd 2.3 LTS + kube-proxy nftables”“回滚按快照恢复设计、SSH 仅引导”三点结论成立。修正六处：ipvs 是自 v1.35 起弃用而非 1.37；“EL8 不满足 Cilium 内核下限”有误；“kubelet / containerd 上游都是静态二进制”有误；“没有可复用的已有主机 CAPI provider”漏了 KubeKey v4 内置的 CAPKK，降为 unverifiable；etcd 3.7 另有官方在线降级流程；CAPI in-place 在控制面 maxSurge=1 或 worker maxUnavailable=0 时仍要先新建一台机器。复核局限：WebSearch 配额在本轮开始前已耗尽（0 次成功搜索）、WebFetch 持续报 Socket is closed，全部核对改用 curl 直连约 70 个官方一手页面与原始文件完成，没有做搜索引擎检索，所以“是否还有未被点名的同类项目”这类只能靠搜索发现的遗漏覆盖不足。

## 论断核对

### 1. 首发支持矩阵 x86_64 + Ubuntu LTS / Rocky / Alma / Debian 是合理的基线

**结论：成立**

事实：Kubespray master README 的支持列表为 Ubuntu 22.04/24.04/26.04、Debian Bookworm/Trixie、Alma/Rocky 9 与 10（Rocky 10 标 experimental），与四个发行版族一致。事实：Rocky/Alma 9 的 active support 止于 2027-05-31（安全支持到 2032-05-31），Ubuntu 22.04 标准支持到 2027-04（发行说明；release-cycle 页写 2027-05），Debian 12 自 2026-07-11 起只剩 LTS。推断：矩阵必须写到版本号与 CPU 微架构级别，且 EL9、Ubuntu 22.04 两格在 2027 年中就进入维护尾期。

来源：
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/README.md>
  - <https://docs.rockylinux.org/10/releases/>
  - <https://wiki.almalinux.org/release-notes/>
  - <https://www.debian.org/releases/>
  - <https://documentation.ubuntu.com/release-notes/22.04/>
  - <https://ubuntu.com/about/release-cycle>

### 2. （隐含）Ubuntu LTS 各版本可按同一套装机逻辑对待

**结论：已过时**

事实：Ubuntu 26.04 LTS（2026-04-23 发布，支持到 2031-04）内核 7.0、systemd 259 已移除 cgroup v1，默认 sudo 为 sudo-rs、coreutils 为 rust-coreutils（cp/mv/rm 仍用 GNU 实现）、时间同步为 chrony、OpenSSH 升到 10.2p1；24.04 为内核 6.8（到 2029-05-31），22.04 为 5.15。事实：Kubespray CI 对 ubuntu26 只覆盖 containerd + calico 一种组合。推断：依赖 sudo 与 coreutils 行为的装机脚本在 26.04 上需要单独回归。

来源：
  - <https://documentation.ubuntu.com/release-notes/26.04/>
  - <https://documentation.ubuntu.com/release-notes/26.04/summary-for-lts-users/>
  - <https://documentation.ubuntu.com/release-notes/24.04/>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/docs/developers/ci.md>

### 3. （隐含）Rocky / Alma 的 9 与 10 可同等支持，x86_64 无需再细分

**结论：已过时**

事实：Rocky 10（2025-06-11 发布，现为 10.2，2026-05-29）以 x86-64-v3 为基线、不支持 v2 及更早 CPU；AlmaLinux 10（10.2，2026-05-26）另提供 x86_64_v2 构建，但其发行说明提示第三方 RHEL 10 软件包只面向 v3；两者内核均为 6.12。事实：RKE2 文档要求 RHEL 10 系先装 kernel-modules-extra（否则缺 nf_conntrack），Kubespray 把 Rocky 10 标为 experimental 并指出官方云镜像不带该包。事实：Rocky/Alma 9（内核 5.14，现为 9.8）active support 到 2027-05-31、安全支持到 2032-05-31。

来源：
  - <https://docs.rockylinux.org/releases/release_notes/10_0/>
  - <https://docs.rockylinux.org/10/releases/>
  - <https://wiki.almalinux.org/release-notes/>
  - <https://wiki.almalinux.org/release-notes/10.0.html>
  - <https://docs.rke2.io/install/requirements>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/docs/operating_systems/rhel.md>

### 4. （隐含）Debian 的在用版本都在常规支持期

**结论：已过时**

事实：Debian 13 trixie（2025-08-09 发布，最新点版本 13.7，2026-09-12）常规支持到 2028-08-09、LTS 到 2030-06-30。事实：Debian 12 bookworm 的常规支持已于 2026-07-11 结束，只剩 LTS 到 2028-06-30；Debian 11 的 LTS 已于 2026-08-31 结束。推断：首发只应承诺 Debian 13，Debian 12 作为尽力支持。

来源：
  - <https://www.debian.org/releases/>

### 5. （隐含）EL8 系等 cgroup v1 / 老内核主机可以纳入支持范围

**结论：不成立**

事实：Kubernetes 1.35 起 kubelet 的 failCgroupV1 默认为 true，kubeadm init/join/upgrade 的 SystemVerification 预检在 kubelet 不低于 1.35 且检测到 cgroup v1 时直接报错。事实：官方博客（2026-10-06）称该兜底计划在 v1.38 移除，KEP-5573 的表述是“不早于 1.38”，而截至 v1.38.0-beta.0（2026-11-06）的 CHANGELOG 里没有检索到 cgroup v1 移除条目。事实：官方以内核 5.8 为 cgroup v2 的最低版本，而 EL 8.10 的内核是 4.18.0-553。

来源：
  - <https://kubernetes.io/blog/2026/10/06/kubernetes-cgroups-v2-shift/>
  - <https://kubernetes.io/blog/2026/08/26/kubernetes-v1-37-release/>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-node/5573-remove-cgroup-v1/kep.yaml>
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/master/CHANGELOG/CHANGELOG-1.38.md>
  - <https://docs.rockylinux.org/10/releases/>
  - <https://docs.k0sproject.io/stable/external-runtime-deps/>

### 6. （隐含）容器运行时用 containerd 即可，版本无特别约束

**结论：已过时**

事实：containerd 1.7 于 2026-09-30 EOL、2.1 于 2026-07-03 EOL、2.2 的 EOL 日期为 2026-11-06（表内状态栏尚未更新），在维护的是 2.0 LTS（至 2027-03）、2.3 LTS（2026-04-30 至 2028-04-30）与 2.4 Active（至 2027-05-16），最新补丁 2.3.7 / 2.4.2（2026-10-13）。事实：官方矩阵为 Kubernetes 1.36 配 2.3.0+ / 2.2.0+，1.37 配 2.4.0+ / 2.3.0+，而 1.35 一行只列 2.2 / 2.1 / 1.7（都已过 EOL 日期）。事实：KubeKey v4.0.9（2026-10-27）仍在修 containerd 2.x 的 config version 3 布局，说明 1.x 到 2.x 的配置迁移是真实踩坑点。

来源：
  - <https://raw.githubusercontent.com/containerd/containerd/main/RELEASES.md>
  - <https://github.com/containerd/containerd/releases>
  - <https://github.com/kubesphere/kubekey/releases>

### 7. （隐含）kubeadm 管理的 etcd 升级后可以随时换回旧二进制回退

**结论：不成立**

事实：kubeadm 默认 etcd 为 1.35 对应 3.6.6、1.36 对应 3.6.8、1.37 对应 3.7.0（各 release 分支 constants.go），1.36.1 至 1.36.6 的 CHANGELOG 没有 etcd 版本上调。事实：etcd 3.7 升级指南要求所有成员先到 3.6.11 以上、一次只跨一个小版本，全部成员升到 3.7 后不能再靠换二进制回退，只能用升级前快照恢复或走官方 3.7→3.6 在线降级流程（etcdctl downgrade enable 3.6）。事实：etcd 3.7（2026-07-08 发布）移除了 v2store 与全部 --experimental-* 参数，最新补丁为 3.7.3 / 3.6.16 / 3.5.35（2026-10-22）。

来源：
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/release-1.37/cmd/kubeadm/app/constants/constants.go>
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/release-1.36/cmd/kubeadm/app/constants/constants.go>
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/master/CHANGELOG/CHANGELOG-1.36.md>
  - <https://etcd.io/docs/v3.7/upgrades/upgrade_3_7/>
  - <https://etcd.io/docs/v3.7/downgrades/downgrade_3_7/>
  - <https://kubernetes.io/blog/2026/07/08/announcing-etcd-3.7/>
  - <https://github.com/etcd-io/etcd/releases>

### 8. （隐含）kubeadm upgrade 失败可以整体回滚到旧版本

**结论：不成立**

事实：kubeadm 只在当前节点做静态 Pod 级的自动回滚，并在 /etc/kubernetes/tmp 留下 kubeadm-backup-etcd-* 与 kubeadm-backup-manifests-* 供手工恢复；官方给出的失败处理是重跑幂等的 kubeadm upgrade，且不支持跨小版本升级。事实：v1.38.0-alpha.3 的 CHANGELOG 修复了“etcd 升级失败后的自动回滚把备份拷进 member 目录的子目录、没有恢复到正确位置”的缺陷（PR #143087），是否回移到 1.37 及更早分支未核实。推断：集群级“回滚”只能靠平台自己做的 etcd 快照恢复（或 etcd 官方降级流程）加节点重装，快照之后的写入会丢失。

来源：
  - <https://kubernetes.io/docs/tasks/administer-cluster/kubeadm/kubeadm-upgrade/>
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/master/CHANGELOG/CHANGELOG-1.38.md>

### 9. （隐含）kube-proxy 可沿用同类产品常见的 ipvs 模式

**结论：已过时**

事实：kube-proxy 的 ipvs 模式自 v1.35 起弃用（v1.37 加入启动告警与 KubeProxyIPVS feature gate），计划 v1.40 默认禁用、v1.43 移除。事实：nftables 模式自 v1.33 GA、要求内核不低于 5.13；v1.37 的默认模式仍是 iptables，但未显式指定模式时已告警“Linux 默认值将在未来版本从 iptables 切到 nftables”。事实：KEP-3866 指出 RHEL 9 已弃用 iptables，并预期 RHEL 10 用户将无法依赖 iptables 模式。

来源：
  - <https://kubernetes.io/docs/reference/networking/virtual-ips/>
  - <https://kubernetes.io/blog/2026/08/26/kubernetes-v1-37-release/>
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/master/CHANGELOG/CHANGELOG-1.37.md>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-network/3866-nftables-proxy/README.md>
  - <https://raw.githubusercontent.com/kubernetes/enhancements/master/keps/sig-network/3866-nftables-proxy/kep.yaml>

### 10. （隐含）支持矩阵内的内核都满足 Cilium 的要求

**结论：成立**

事实：Cilium 稳定版 1.20.4（2026-10-23）要求内核不低于 5.10（RHEL 8.10 的 4.18 被视为等价），netkit 需 6.8、BIG TCP 需 5.19 / 6.3，Ubuntu 22.04+、EL9 与 EL10、Debian 13 均满足。事实：Cilium 1.20 文档列出的 e2e 验证 Kubernetes 版本为 1.33 至 1.36、不含 1.37，但 Kubespray master 已把 Kubernetes 1.37.1 与 Cilium 1.20.4 集成并在 debian12/13、rocky9/10、ubuntu24 上跑 CI。推断：默认 Kubernetes 版本取 1.36 是保守选择，不是硬约束。

来源：
  - <https://docs.cilium.io/en/stable/operations/system_requirements/>
  - <https://docs.cilium.io/en/stable/network/kubernetes/compatibility/>
  - <https://github.com/cilium/cilium/releases>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/README.md>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/docs/developers/ci.md>

### 11. 集群生命周期用 Cluster API + 自研已有主机 provider 实现原地升级

**结论：成立**

事实：Cluster API v1.14.4（2026-11-03；v1.14.1 起支持 Kubernetes 1.37）有 in-place update 机制，通过 CanUpdateMachine、CanUpdateMachineSet、UpdateMachine 三个 Runtime Hook 让外部扩展不重建 Machine 就执行变更。事实：它仍列在 experimental features 下（EXP_IN_PLACE_UPDATES），hook API 为 v1alpha1，每类 hook 只能注册一个扩展，扩展覆盖不了的变更回落到滚动替换；且控制面 maxSurge=1 或 worker maxUnavailable=0 时必须先新建一台机器才会开始原地更新。推断：已有主机没有备用机器，默认 rollout 参数与回落路径都会让升级卡住，provider 必须自己兜底。

来源：
  - <https://cluster-api.sigs.k8s.io/tasks/experimental-features/experimental-features>
  - <https://cluster-api.sigs.k8s.io/tasks/experimental-features/runtime-sdk/implement-in-place-update-hooks>
  - <https://cluster-api.sigs.k8s.io/reference/versions>
  - <https://github.com/kubernetes-sigs/cluster-api/releases>

### 12. （隐含）没有可直接复用的已有主机 CAPI provider，需要自研

**结论：无法核实**

事实：vmware-tanzu BYOH 最后一次提交在 2024-02-22（v0.5.0，2023-11-01），只声明支持 Ubuntu 20.04；k0smotron RemoteMachine（SSH，含 PooledRemoteMachine 主机池，v2.3.1，2026-10-29）仍在维护，但团队只针对 k0s 引导做测试。事实：CAPI 官方 provider 列表里还有 KubeKey，KubeKey v4（Apache-2.0）仓库内含 CAPKK（KKCluster / KKMachine / KKMachineTemplate，infrastructure v1beta1），走 SSH + kubeadm，2026-10 仍有提交。未核实：CAPKK 对 CAPI v1beta2 契约与 in-place hook 的支持程度，所以“必须自研”目前无法证实。

来源：
  - <https://cluster-api.sigs.k8s.io/reference/providers>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost/commits/main>
  - <https://docs.k0smotron.io/stable/capi-remote/>
  - <https://github.com/k0sproject/k0smotron/releases>
  - <https://github.com/kubesphere/kubekey/tree/main/api/capkk/infrastructure/v1beta1>
  - <https://raw.githubusercontent.com/kubesphere/kubekey/main/LICENSE>

## 生态现状

- **Kubernetes 上游版本与发布节奏** — 受支持分支为 1.37 / 1.36 / 1.35，GitHub 上最新补丁为 1.37.2、1.36.6、1.35.10（均 2026-10-28；kubernetes.io/releases 页面抓取时仍停在 9 月的 1.37.1 / 1.36.5 / 1.35.9），EOL 分别为 2027-10-28、2027-06-28、2027-02-28，1.34 已于 2026-10-27 EOL。1.37 于 2026-08-26 发布，1.38 计划 2026-12-16（v1.38.0-beta.0 于 2026-11-06 发出，代码冻结在 2026-11-16/17）。
  - 与本设计的关系：每个小版本约 14 个月寿命（12 个月补丁 + 2 个月维护），kubeadm 不支持跨小版本升级，kubelet 最多可落后控制面 3 个小版本，离线制品必须按小版本持续出包。推断：商业 LTS 意味着自己承担上游 EOL 之后的 backport。
  - <https://github.com/kubernetes/kubernetes/releases>
  - <https://kubernetes.io/releases/>
  - <https://kubernetes.io/releases/patch-releases/>
  - <https://raw.githubusercontent.com/kubernetes/sig-release/master/releases/release-1.38/README.md>
  - <https://kubernetes.io/blog/2026/08/26/kubernetes-v1-37-release/>
  - <https://raw.githubusercontent.com/kubernetes/kubernetes/release-1.37/cmd/kubeadm/app/constants/constants.go>
- **发行版生命周期与内核（截至 2026-11）** — Ubuntu 22.04（5.15，到 2027-04/05）/ 24.04（6.8，到 2029-05-31）/ 26.04（7.0，到 2031-04）；Rocky/Alma 9.8（5.14，active support 到 2027-05-31）与 10.2（6.12，到 2030-05-31），8.10（4.18）只剩安全更新到 2029-05-31；Debian 13（到 2028-08-09），Debian 12 仅 LTS。Rocky 与 Alma 都只支持各大版本的最新小版本，AlmaLinux 10.3 / 9.9 Beta 已于 2026-09 发出。
  - 与本设计的关系：EL9/10、Ubuntu 22.04+、Debian 13 的内核都满足 kube-proxy nftables（5.13）与 Cilium（5.10）的下限；EL8 的 4.18 不满足 nftables 模式的 5.13 和官方 cgroup v2 的 5.8，但 Cilium 明确把 RHEL 8.10 的 4.18 视为满足。推断：离线软件源必须跟随 EL 小版本滚动，否则依赖包与内核模块包版本对不上。
  - <https://documentation.ubuntu.com/release-notes/26.04/summary-for-lts-users/>
  - <https://documentation.ubuntu.com/release-notes/24.04/>
  - <https://ubuntu.com/about/release-cycle>
  - <https://docs.rockylinux.org/10/releases/>
  - <https://wiki.almalinux.org/release-notes/>
  - <https://www.debian.org/releases/>
  - <https://docs.cilium.io/en/stable/operations/system_requirements/>
- **运行时栈兼容基线（containerd / etcd / Cilium / kube-vip）** — containerd 2.3 LTS（至 2028-04-30）同时在 Kubernetes 1.36 与 1.37 的官方矩阵内，2.4 为当前 Active 分支（至 2027-05-16），2.5 计划 2027-01-06；官方文档写明 1.7 LTS 直升 2.3 LTS 的路径受测试与支持。Kubespray master 的已集成组合是 Kubernetes 1.37.1 + etcd 3.7.2 + containerd 2.3.7 + Cilium 1.20.4 + kube-vip 1.0.3，最低支持 Kubernetes 1.35（最新正式版为 v2.32.0，2026-09-22）。
  - 与本设计的关系：给出了可直接对标、别人已做过集成测试的版本组合。推断：首发锁定 containerd 2.3 LTS 可以一份运行时覆盖 1.36 与 1.37 两个小版本；官方矩阵 1.35 一行未列 2.3，纳入 1.35 需自行验证。
  - <https://raw.githubusercontent.com/containerd/containerd/main/RELEASES.md>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/README.md>
  - <https://github.com/kubernetes-sigs/kubespray/releases>
  - <https://github.com/etcd-io/etcd/releases>
- **KubeKey v4 与 Kubespray 的离线做法（SSH 推送型）** — KubeKey v4（v4.0.10，2026-11-13，Apache-2.0）是类 Ansible 的 playbook 执行器：联网机打 artifact.tgz，目标环境需要私有镜像仓库角色（最低 8C/16G/100G，可与其他角色同机，类型为 harbor 或 docker-registry）并开放 5000（local-registry）与 5080（local-apt）端口，仓库内另含 CAPI provider（CAPKK）。Kubespray 离线要求用户自备静态文件 HTTP 服务、内部 yum/deb 源、镜像仓库三件套（PyPI 与 Helm 仓库可选）。
  - 与本设计的关系：两者都把 OS 包依赖交给离线软件源解决，这是多发行版矩阵里维护成本最高的部分。KubeKey v4 离线文档列的 OS 是 Ubuntu 18.04–24.04、Debian 10/11、CentOS 8、AlmaLinux 9.0、Kylin v10，没有 EL10、Ubuntu 26.04、Debian 13。
  - <https://github.com/kubesphere/kubekey/releases>
  - <https://raw.githubusercontent.com/kubesphere/kubekey/main/docs/en/installation/offline.md>
  - <https://raw.githubusercontent.com/kubesphere/kubekey/main/README.md>
  - <https://github.com/kubesphere/kubekey/tree/main/api/capkk/infrastructure/v1beta1>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/docs/operations/offline-environment.md>
- **RKE2 / k3s / k0s 的离线做法（自包含二进制型）** — RKE2（v1.37.2+rke2r1，2026-11-05）把镜像 tar.zst 放进 /var/lib/rancher/rke2/agent/images 启动时自动导入，也可用私有仓库、Hauler（v2.1.2，2026-10-14）或内嵌的 Spegel 分发；SELinux 节点需手工先装 rke2-selinux RPM。k0s（v1.37.2+k0s.1）是静态链接单二进制、不依赖宿主 libc，镜像以 OCI archive 放入 /var/lib/k0s/images（只需放到 worker），k0sctl（v0.33.1）可上传二进制与镜像包。
  - 与本设计的关系：它们靠“静态二进制 + 镜像包落盘”把 OS 包依赖压到接近零，不需要离线软件源和独立仓库节点。事实：kubeadm 路线只能部分照搬——kubeadm / kubectl 是静态二进制，kubelet 不在 Kubernetes 的静态构建列表内（动态链接 glibc），containerd 默认发布包为 glibc 动态链接、另有 containerd-static 包。
  - <https://docs.rke2.io/install/airgap>
  - <https://docs.rke2.io/install/registry_mirror>
  - <https://github.com/rancher/rke2/releases>
  - <https://docs.k0sproject.io/stable/airgap-install/>
  - <https://docs.k0sproject.io/stable/external-runtime-deps/>
  - <https://github.com/k0sproject/k0sctl/releases>
  - <https://github.com/kubernetes/kubernetes/blob/release-1.37/hack/lib/golang.sh>
  - <https://raw.githubusercontent.com/containerd/containerd/main/docs/getting-started.md>
- **Talos / Kairos / Sealos** — Talos v1.14.6（2026-11-11，v1.15.0-beta.0 已出）纯 API 管理，离线需自建镜像仓库、Image Factory 与 Discovery Service，其中自托管 Discovery Service 需要 Sidero Labs 许可。Kairos v4.5.0（2026-11-11）是 CNCF 下的不可变 Linux“元发行版”；Sealos 的 README 已自述为“AI-native Cloud Operating System”，最近的发布停在 v5.1.2-rc6（2026-08-16）。
  - 与本设计的关系：不可变 OS 把宿主依赖与回滚问题整体消掉，但与“在客户已有的 Ubuntu / Rocky 主机上装机”的首发场景不是同一条路线。推断：可作为二期“受管 OS”选项，不宜与首发并行。
  - <https://github.com/siderolabs/talos/releases>
  - <https://docs.siderolabs.com/talos/v1.14/platform-specific-installations/air-gapped.md>
  - <https://github.com/kairos-io/kairos/releases>
  - <https://raw.githubusercontent.com/kairos-io/kairos/master/README.md>
  - <https://github.com/labring/sealos/releases>
  - <https://raw.githubusercontent.com/labring/sealos/main/README.md>
- **内嵌镜像仓库选项（zot / Spegel / Harbor / distribution）** — zot v2.1.23（2026-11-02）是厂商中立的 OCI 镜像仓库；Spegel v0.8.1（2026-10-28）做集群内 P2P 镜像分发，RKE2 内嵌后默认关闭，开启需节点间互通 TCP 5001 与 9345。Harbor 上游最新为 v2.16.0（2026-11-10），KubeKey v4.0.10 提供的是 v2.13.0 离线包；Kubespray 集成的 distribution registry 为 3.1.2。
  - 与本设计的关系：推断：引导期集群尚不存在，只能用宿主机进程形态的仓库或直接导入 containerd，Spegel 这类依赖集群的方案只能负责 day-2 分发。推断：轻量仓库加落盘导入兜底，比依赖数据库的 Harbor 更贴合“内核不依赖外部数据库”的取向。
  - <https://github.com/project-zot/zot/releases>
  - <https://raw.githubusercontent.com/project-zot/zot/main/README.md>
  - <https://github.com/spegel-org/spegel/releases>
  - <https://docs.rke2.io/install/registry_mirror>
  - <https://github.com/goharbor/harbor/releases>
  - <https://github.com/kubesphere/kubekey/releases>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/README.md>
- **控制面高可用负载均衡** — kube-vip v1.3.1（2026-10-19）以静态 Pod 提供 ARP（leader 选举 + gratuitous ARP）或 BGP 的 VIP，kubeadm 1.29 起需先用 super-admin.conf 引导再切回 admin.conf；kubeadm 的 HA 文档以 keepalived + haproxy 为主要软件负载均衡方案。节点本地代理是另一主流：Kubespray 的 nginx localhost LB 默认开启（只在非控制面节点），Talos KubePrism 默认监听 7445，RKE2 agent 自带客户端负载均衡，k0s NLLB（默认 Envoy）需显式启用。
  - 与本设计的关系：节点本地代理不要求同二层网络、不占 VIP，解决的是节点到 apiserver 的可用性，外部访问入口仍需 VIP 或用户自带 LB。推断：两层应分开设计，默认本地代理、可选 kube-vip。
  - <https://kube-vip.io/docs/installation/static/>
  - <https://kube-vip.io/docs/modes/arp/>
  - <https://github.com/kube-vip/kube-vip/releases>
  - <https://raw.githubusercontent.com/kubernetes/kubeadm/main/docs/ha-considerations.md>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/docs/operations/ha-mode.md>
  - <https://docs.k0sproject.io/stable/nllb/>
  - <https://docs.siderolabs.com/kubernetes-guides/advanced-guides/kubeprism.md>
  - <https://docs.rke2.io/install/ha>
- **SSH 推送与主机 agent 拉取** — SSH 推送型有 Kubespray（Ansible）、KubeKey 及其 CAPKK、k0sctl、k0smotron RemoteMachine；agent 拉取型有 BYOH host agent（2024-02 后无提交）与 rancher-system-agent（在主机上执行下发的 plan，用于 Rancher 的 CAPI 驱动集群）；Talos 则是主机自带 API。
  - 与本设计的关系：推断：SSH 推送要求 hub 能入站连到主机并长期持有高权限凭据，与本设计“出站反向隧道 + pull”的网络方向相反。推断：agent 拉取方向一致，但引导时要先把 agent 放上主机，两者并存时必须明确谁是 day-2 的唯一执行通道。
  - <https://raw.githubusercontent.com/kubesphere/kubekey/main/README.md>
  - <https://github.com/kubesphere/kubekey/tree/main/api/capkk/infrastructure/v1beta1>
  - <https://docs.k0smotron.io/stable/capi-remote/>
  - <https://raw.githubusercontent.com/rancher/system-agent/main/README.md>
  - <https://github.com/vmware-tanzu/cluster-api-provider-bringyourownhost/commits/main>
- **工程量参考与常见故障类别** — Kubespray 仓库 9,080 次提交，CI 矩阵含 15 个 OS 镜像 × 3 种运行时 × 6 种 CNI 但只稀疏覆盖（Cilium 仅在 debian12/13、rocky9/10、ubuntu24 上跑）；KubeKey 2,911 次提交，v4 在 2026-10-23 至 11-13 三周内发了 v4.0.8、v4.0.9、v4.0.10。官方文档记录的故障有：firewalld 与默认 CNI 冲突、NetworkManager 干扰 CNI 接口、Calico VXLAN 封装问题（RKE2 known issues），缺 ebtables / ethtool 等宿主工具（kubeadm 排障文档），缺 kernel-modules-extra（RKE2、Kubespray），以及对时钟同步与 resolv.conf 可用性的前置要求（KubeKey 离线文档）。
  - 与本设计的关系：推断：把四个发行版族做稳是持续性投入而非一次性开发，7 人团队需要常设专人加一套多 OS 的夜间 e2e。推断：矩阵每多一格都是长期成本，所以分级与收敛比功能更重要。
  - <https://github.com/kubernetes-sigs/kubespray>
  - <https://raw.githubusercontent.com/kubernetes-sigs/kubespray/master/docs/developers/ci.md>
  - <https://github.com/kubesphere/kubekey>
  - <https://docs.rke2.io/known_issues>
  - <https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/troubleshooting-kubeadm/>
  - <https://raw.githubusercontent.com/kubesphere/kubekey/main/docs/en/installation/offline.md>

## 建议

1. **（把握：高）** 把支持矩阵改写为带版本与分级的表：Tier 1（每晚 e2e）为 Ubuntu 24.04、Rocky/Alma 9、Debian 13；Tier 2（发版前验证）为 Ubuntu 26.04、Rocky/Alma 10、Ubuntu 22.04，并在路线图写明 EL10 与 Ubuntu 26.04 须在 2027-05-31（EL9 active support 结束）前升为 Tier 1。明确不支持 EL8、Ubuntu 20.04、Debian 11 及任何 cgroup v1 主机，Debian 12 仅尽力支持，并把 x86_64 细化为“EL10 需 x86-64-v3，AlmaLinux 10 的 v2 构建不承诺”。
   - 理由：Kubernetes 1.35 起默认拒绝在 cgroup v1 上启动，EL10 的 CPU 基线与 kernel-modules-extra、Ubuntu 26.04 的 sudo-rs / rust-coreutils 变化都需要单独验证，Kubespray 自己也把 Rocky 10 标为 experimental 且对 ubuntu26 只测一种组合。EL9 的 active support 与 Ubuntu 22.04 的标准支持都在 2027 年 4–5 月结束，一个从零开始的产品首发时这两格已接近尾期（推断）。
2. **（把握：高）** 把主机预检做成一等组件，在装机与每次升级前强制执行：cgroup v2、内核版本（不低于 5.13）、x86-64 微架构级别、kernel-modules-extra 与 conntrack 等模块和二进制、glibc 可用性、firewalld / NetworkManager 配置、SELinux 状态、时间同步、DNS、磁盘与端口占用。
   - 理由：RKE2、kubeadm、Kubespray、KubeKey 文档记录的故障与前置要求几乎都是宿主环境问题而不是 Kubernetes 本身。k0s 用 k0s sysinfo 做同类检查并把 cgroup v2 作为预检硬条件，kubeadm 的 SystemVerification 预检也已把 cgroup v1 升为硬错误。
3. **（把握：高）** 运行时基线定为 containerd 2.3 LTS + kubeadm 默认 etcd + kube-proxy nftables 模式（或由 Cilium 替代 kube-proxy），不提供 ipvs 与 containerd 1.x 选项。Kubernetes 版本不写死，规则定为“默认 = 所选 CNI 稳定版 e2e 列表内的最新小版本（当前 1.36），可选 = CAPI 已支持的上游最新小版本（当前 1.37）”，随上游每个小版本滚动。首发不纳入 1.35（2027-02-28 EOL，且 containerd 官方矩阵 1.35 一行未列 2.3）。
   - 理由：containerd 1.7、2.1、2.2 都已过 EOL 日期，2.3 LTS（至 2028-04-30）同时在 1.36 与 1.37 的官方矩阵内；ipvs 自 1.35 弃用并将在 1.40 默认禁用，nftables 自 1.33 GA 且 1.37 已预告默认值将切换。Cilium 1.20 的 e2e 列表只到 1.36，而 1.36 本身 2027-06-28 EOL、1.38 定于 2026-12-16 发布，所以写死“首发 1.36”到发版时很可能已过时（推断）。
4. **（把握：中）** 离线制品以上游二进制（kubeadm、kubelet、kubectl、containerd-static 包、runc、CNI plugins、crictl、etcdctl）加 OCI layout 镜像包为主体，不通过发行版的 deb/rpm 安装 Kubernetes 组件，并在每个 Tier 1 发行版上验证 kubelet 与 glibc 的兼容性。无法避免的宿主依赖（conntrack、socat、ebtables、nftables、chrony、container-selinux、kernel-modules-extra 等）按“发行版 × 小版本”打成可选的最小离线软件源包，由预检先判断是否已满足。
   - 理由：k0s 与 RKE2 证明自包含二进制能把 OS 依赖压到接近零，KubeKey（5080 端口的本地 apt 源）与 Kubespray（用户自备 yum/deb 源）的做法正是多发行版维护的主要负担。但 kubeadm 路线不能完全照搬：kubelet 不在 Kubernetes 的静态构建列表内，containerd 默认发布包为 glibc 动态链接，须显式选用 containerd-static。
5. **（把握：中）** 内嵌仓库按两阶段设计：引导期在首个控制面节点以 systemd 服务运行轻量 OCI 仓库（如 zot），并保留“镜像包落盘直接导入 containerd”的无仓库兜底；集群起来后可选开启 Spegel 做节点间分发，Harbor 只作为扩展而非装机前置。
   - 理由：KubeKey 的私有仓库角色最低配置为 8C/16G/100G，对小规模离线部署偏重，其打包的 Harbor 2.13.0 也落后上游 2.16.0 三个小版本。RKE2 的“落盘导入 + 内嵌 Spegel”已是成熟模式，而 Spegel 依赖集群存在，无法用于引导（推断）。
6. **（把握：中）** 控制面 HA 默认采用每节点本地代理（kubelet 与 kube-proxy/CNI 指向 localhost）解决集群内访问，对外入口提供三选一：用户自带 LB、kube-vip ARP（要求控制面同二层）、kube-vip BGP。kube-vip 静态 Pod 的 super-admin.conf 引导切换逻辑写进 provider；并单独设计 hub 侧 CAPI 访问工作负载集群所需的 controlPlaneEndpoint（可由 agent 反向隧道提供），不要假设本地代理能覆盖它。
   - 理由：Kubespray（默认开启）、Talos KubePrism（默认开启）、RKE2 agent 都内置节点本地代理，k0s NLLB 则需显式启用，说明这是裸机环境的常见形态但并非处处默认。kube-vip 文档明确 1.29 之后需要 super-admin.conf 变通；“本地代理与 KubeadmControlPlane 的 controlPlaneEndpoint 如何配合”本轮没有找到上游文档佐证，属于推断，故降为 medium。
7. **（把握：中）** 自研 provider 之前先做限时 spike，评估 KubeKey v4 内置的 CAPKK 与 k0smotron RemoteMachine 能否复用、fork 或仅借鉴主机池模型。执行通道定为 SSH 只用于首次引导（预检与安装 agent）并提供“在主机上执行离线包自带脚本”的无 SSH 入网方式，day-2 的升级、证书轮换、配置变更一律由主机 agent 拉取执行。原地升级经 CAPI InPlaceUpdates hook 落到 agent，锁定 CAPI 小版本，把 KCP / MachineDeployment 的 rollout 参数设成不需要新增机器（如 maxSurge=0、maxUnavailable≥1，需实测），并加“hook 不可用时禁止回落到滚动替换”的保护。
   - 理由：CAPI 官方 provider 列表里已有两个仍在维护的 SSH 型已有主机 provider（KubeKey、k0smotron RemoteMachine），对方只评估了后者和已停更的 BYOH。CAPI in-place 仍是 experimental（v1alpha1 hook、单扩展限制），且文档写明控制面 maxSurge=1 或 worker maxUnavailable=0 时要先新建机器，而已有主机没有备用机器；hub 长期持有 SSH 凭据并要求入站可达也与出站隧道 + pull 的设计相悖。
8. **（把握：中）** 把升级流程固化为：只允许逐小版本升级，升级前由平台自己做 etcd 快照并存到集群外（不依赖 kubeadm 的本地备份目录），加 etcd 版本前置检查（进 1.37 前所有成员不低于 3.6.11，必要时先单独把 etcd 补丁升上去），控制面逐台升级并设健康门禁。对外把“回滚”定义为“快照恢复 + 节点重装”，把 etcd 官方 3.7→3.6 在线降级作为需单独实现和测试的可选路径，不承诺 Kubernetes 版本降级。为支持矩阵建立覆盖安装、扩缩容、升级、恢复四条路径的夜间 e2e。
   - 理由：kubeadm 只有节点级自动回滚，且其 etcd 数据目录自动回滚的一个缺陷到 v1.38.0-alpha.3 才修复；etcd 3.7 全员升级后不能换回旧二进制，而 kubeadm 1.36 的默认 etcd（3.6.8，各补丁版未上调）低于 etcd 3.7 升级指南要求的 3.6.11。Kubespray 的稀疏 CI 矩阵说明没有自动化就守不住多发行版（推断）。

## 未决问题

- kubeadm 1.36 默认 etcd 为 3.6.8（1.36.1–1.36.6 的 CHANGELOG 未见上调），而 etcd 3.7 升级指南要求成员先到 3.6.11 以上；用 kubeadm 从 1.36 直接升到 1.37（etcd 3.7.0）是否出问题，kubeadm 升级文档没有说明，需要实测或查 kubeadm issue。
- cgroup v1 代码是否真的在 v1.38（计划 2026-12-16 发布）移除：官方博客写“计划 v1.38 移除兜底”，KEP-5573 写“不早于 1.38”且 kep.yaml 最新里程碑仍是 v1.35，截至 v1.38.0-beta.0 的 CHANGELOG 未检索到相关条目，需在 1.38 正式发布说明里确认。
- CAPKK（KubeKey v4 内置的 CAPI provider）的成熟度没有核实：是否兼容 CAPI v1.14 / v1beta2 契约、是否支持 in-place hook、离线与多发行版覆盖如何，决定“自研 provider”还是“复用 / fork”。
- KubeadmControlPlane 在已有主机上做 in-place 升级时，maxSurge=0 的可用条件与行为，以及 kubeadm 1.38 修复的 etcd 自动回滚缺陷（PR #143087）是否回移到 1.37 / 1.36，均未核实。
- Cilium 1.20 的 e2e 验证列表不含 Kubernetes 1.37；1.21（目前为 1.21.0-pre.4，2026-11-02）何时发布并覆盖 1.37 / 1.38，决定默认版本何时能前移。
- RHEL 10 系里 iptables-nft / ipset 的确切状态（已移除还是仅弃用）仍未能从 Red Hat 官方文档核实（docs.redhat.com 返回 403），目前只有 KEP-3866 的预期性表述。
- 是否需要 arm64 与国产发行版（Kylin、openEuler、UOS；Kubespray 列为 experimental，KubeKey 离线文档列入 Kylin v10）取决于目标市场，设计没有说明；若面向国内政企，x86_64-only 的首发范围可能不够。
- 复核局限：本轮 WebSearch 配额在开始前已耗尽（0 次成功搜索），WebFetch 持续报 Socket is closed，所有核对都是用 curl 直连官方站点、GitHub 页面与 raw 文件完成的；GitHub API 也被限流，发布日期取自各仓库 releases 页面与 Atom feed。Debian 13 的内核版本、k3s 离线细节、Sealos 与 Kairos 的离线机制没有逐项重新核实。
