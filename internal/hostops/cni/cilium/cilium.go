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

// Package cilium 是 Cilium 1.20.x 的 CNI 适配器（RFC 0004 §10 “CNI 适配层按所选 CNI（Cilium）重列”，
// 附录 A 第 30 条；lc §9.8）。
//
// 适配的形态是成员集群上 provider 预渲染后经连接 (1) 装进去的那一份（lc L-5）：替代 kube-proxy、VXLAN 隧道、
// chart 默认的 L7 代理开着、Hubble 关着、不用 BPF 伪装、不开加密与带宽管理。改了这些开关，下面的清单要跟着
// 重核：例如关掉 L7 代理就去掉 L7 一组，打开 Hubble 就要加 4244/tcp。
//
// 每一项的出处写在值旁边。RFC 里标“待核对”而这里也没有再核对的，不补值（见 Sysctls）。
package cilium

import "matrspace.com/matrspace/internal/hostops/cni"

// Version 是本适配器核对过的 Cilium 版本，等于版本元组 hack/release/versions.env 的 CILIUM_VERSION。
// 单元测试比对两者：元组升级而这里没有重核时测试失败。
const Version = "1.20.5"

// Adapter 是 Cilium 的适配器。零值可用。
type Adapter struct{}

var _ cni.Adapter = Adapter{}

// New 返回 Cilium 适配器。
func New() Adapter { return Adapter{} }

// Name 实现 cni.Adapter。
func (Adapter) Name() string { return "cilium" }

// Version 实现 cni.Adapter。
func (Adapter) Version() string { return Version }

// KernelMin 实现 cni.Adapter：eBPF 数据面要求 5.10。Cilium 文档另写 RHEL 8.10 的 4.18“等价”，
// K-02 不认这一说法（决定 T-2（2026-12-06），RFC 0004 §6.2）。
func (Adapter) KernelMin() string { return "5.10" }

// KernelConfig 实现 cni.Adapter：附录 A 第 30 条的五组（Cilium 1.20.4 的 system_requirements.rst 与
// kubeproxy-free.rst 限制一节；docs.cilium.io v1.20 页上 1.20.5 的内核下限、Base 与 iptables 伪装两组相同）。
// IPsec、Bandwidth Manager、netkit 只在开启对应功能时要，产品配置不开，不列。
//
// 模块名取自内核源码的 Makefile：NETFILTER_XT_TARGET_MARK 与 NETFILTER_XT_MATCH_MARK 都经
// NETFILTER_XT_MARK 编进 xt_mark；只能编入的 bool 项没有模块名。
func (Adapter) KernelConfig() []cni.ConfigGroup {
	return []cni.ConfigGroup{
		{
			// 系统要求里的 Base 一组。
			Name:     "base",
			Severity: cni.SeverityRequired,
			Options: []cni.KernelOption{
				{Name: "CONFIG_BPF"},
				{Name: "CONFIG_BPF_EVENTS"},
				{Name: "CONFIG_BPF_SYSCALL"},
				{Name: "CONFIG_NET_CLS_BPF", Module: "cls_bpf"},
				{Name: "CONFIG_BPF_JIT"},
				{Name: "CONFIG_NET_CLS_ACT"},
				{Name: "CONFIG_NET_SCH_INGRESS", Module: "sch_ingress"},
				{Name: "CONFIG_DEBUG_INFO_BTF"},
				{Name: "CONFIG_CRYPTO_SHA1", Module: "sha1_generic"},
				{Name: "CONFIG_CGROUPS"},
				{Name: "CONFIG_CGROUP_BPF"},
				{Name: "CONFIG_PERF_EVENTS"},
				{Name: "CONFIG_SCHEDSTATS"},
			},
		},
		{
			// 不用 BPF 伪装（chart 默认 bpf.masquerade 不设）时的 iptables 伪装一组。
			Name:     "iptables-masquerade",
			Severity: cni.SeverityRequired,
			Options: []cni.KernelOption{
				{Name: "CONFIG_NETFILTER_XT_SET", Module: "xt_set"},
				{Name: "CONFIG_IP_SET", Module: "ip_set"},
				{Name: "CONFIG_IP_SET_HASH_IP", Module: "ip_set_hash_ip"},
				{Name: "CONFIG_NETFILTER_XT_MATCH_COMMENT", Module: "xt_comment"},
			},
		},
		{
			// 隧道与路由一组（routingMode: tunnel、tunnelProtocol: vxlan）。
			Name:     "tunnel-routing",
			Severity: cni.SeverityRequired,
			Options: []cni.KernelOption{
				{Name: "CONFIG_VXLAN", Module: "vxlan"},
				{Name: "CONFIG_GENEVE", Module: "geneve"},
				{Name: "CONFIG_FIB_RULES"},
			},
		},
		{
			// L7 与 FQDN 策略一组（chart 默认 l7Proxy: true，lc L-5 不改）。
			Name:     "l7-fqdn-policy",
			Severity: cni.SeverityRequired,
			Options: []cni.KernelOption{
				{Name: "CONFIG_NETFILTER_XT_TARGET_TPROXY", Module: "xt_TPROXY"},
				{Name: "CONFIG_NETFILTER_XT_TARGET_MARK", Module: "xt_mark"},
				{Name: "CONFIG_NETFILTER_XT_TARGET_CT", Module: "xt_CT"},
				{Name: "CONFIG_NETFILTER_XT_MATCH_MARK", Module: "xt_mark"},
				{Name: "CONFIG_NETFILTER_XT_MATCH_SOCKET", Module: "xt_socket"},
			},
		},
		{
			// 替代 kube-proxy 依赖 socket-LB；socket-LB 终止连向已删后端的连接要这三项。缺了 Cilium 照常运行，
			// 只是不终止这类连接，所以 K-04 对这一组只告警（RFC 0004 §6.2 K-04）。
			Name:     "socket-lb-destroy",
			Severity: cni.SeverityWarn,
			Options: []cni.KernelOption{
				{Name: "CONFIG_INET_DIAG", Module: "inet_diag"},
				{Name: "CONFIG_INET_UDP_DIAG", Module: "udp_diag"},
				{Name: "CONFIG_INET_DIAG_DESTROY"},
			},
		},
	}
}

// Sysctls 实现 cni.Adapter。返回空：Cilium 要的 sysctl（rp_filter 等）由 chart 的 apply-sysctl-overwrites
// init 容器在运行时写进 /etc/sysctl.d/99-zzz-override_cilium.conf，不要求主机事先设好；RFC 0004 §10 的
// sysctl 一行写着“适配层要列的 sysctl 项待核对”，这里不补没有核对过的值。kubeadm 自己要求的
// net.ipv4.ip_forward 与 bridge-nf-call-iptables 是预检 K-05 的基本项，不属于 CNI。
// 那份覆盖文件是 Cilium 写的，列在 CleanupNames 里，重置时删除。
func (Adapter) Sysctls() map[string]string { return map[string]string{} }

// Ports 实现 cni.Adapter：附录 A 第 30 条。VXLAN 的 8472/udp 节点之间必须通；cilium-health 的 4240/tcp
// 是文档的“推荐”（与 ICMP 8/0 可只开其一）。Hubble（4244/tcp）在产品配置里关着（lc L-5），不列；
// 替代 kube-proxy 的健康检查服务（10256）产品不打开（决定 T-2）。只听 127.0.0.1 的组件端口不列。
func (Adapter) Ports() []cni.Port {
	return []cni.Port{
		{Number: 8472, Protocol: cni.UDP, InterNode: true, Required: true, Purpose: "VXLAN overlay between nodes"},
		{Number: 4240, Protocol: cni.TCP, InterNode: true, Required: false, Purpose: "cilium-health connectivity checks"},
	}
}

// NMUnmanaged 实现 cni.Adapter：名字以 cilium_ 开头的接口与 lxc 开头的接口（RFC 0004 §10 接口名一行；
// lc §9.8）。
func (Adapter) NMUnmanaged() []string {
	return []string{"interface-name:cilium_*", "interface-name:lxc*"}
}

// CleanupNames 实现 cni.Adapter：Cilium 1.20 在主机上留下的名字（RFC 0004 §11.2；验证 1 补测的清理第 4 版
// 取自 cilium-dbg post-uninstall-cleanup、linux_defaults 与 chart 的 init 容器）。与清理第 4 版的两处不同，
// 都是为了守住白名单：XDP 只卸名字以 cil_ 开头的程序，不卸别人的；/etc/cni/net.d 只删 Cilium 写的配置与
// 它改名留下的 .cilium_bak，不清空目录。
func (Adapter) CleanupNames() cni.CleanupSpec {
	return cni.CleanupSpec{
		Links:                 []string{"cilium_*", "lxc*"},
		NetNamespaces:         []string{"cilium-*"},
		TCFilters:             []string{"cil_*", "cilium*"},
		XDPPrograms:           []string{"cil_*"},
		BPFPins:               []string{"/sys/fs/bpf/tc/globals/cilium_*"},
		BPFDirs:               []string{"/sys/fs/bpf/cilium"},
		Mounts:                []string{"/run/cilium/cgroupv2"},
		IPRulePrefs:           []int{9, 10},
		RouteTables:           []int{2004, 2005},
		IPTablesChainPrefixes: []string{"CILIUM_"},
		Dirs:                  []string{"/var/run/cilium", "/var/lib/cilium"},
		Files:                 []string{"/opt/cni/bin/cilium-cni", "/etc/sysctl.d/99-zzz-override_cilium.conf"},
		CNIConfigs:            []string{"/etc/cni/net.d/05-cilium.conflist", "/etc/cni/net.d/*.cilium_bak"},
	}
}

// HostBinaries 实现 cni.Adapter：以容器镜像运行时，Cilium 不要求宿主上的用户态工具（附录 A 第 30 条；
// 决定 T-2）。清理 CILIUM_ 链用的 iptables 与 ip、tc 是平台自己的要求（lc L-16，S-01），不属于 CNI。
func (Adapter) HostBinaries() []string { return nil }
