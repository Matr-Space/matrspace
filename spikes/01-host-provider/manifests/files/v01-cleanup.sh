#!/bin/sh
# 清理（RemoteMachine 删除时经 SSH 以 sudo 执行的 cleanUpCommands；s3/ 的主机 agent 原型也调用它）。
# kubeadm reset 之外，按 kubeadm 文档补清它不管的部分：CNI 配置、iptables / nftables 规则、
# Calico 的接口、挂载与目录、kubelet 与 etcd 的数据目录、残留的 Pod 沙箱。
# 保留 /opt/v01 与本脚本，主机可再次被认领。脚本可重复执行（k0smotron 会对同一台主机执行两次，见报告）。
# 第 3 版（Debian 用）。第 1 版（Ubuntu 用，v01-cleanup.v1.sh）留下了 /run/calico/cgroup 挂载、tunl0
# 与一个 CNI 拆除超时的 Pod 沙箱，第 2 版（Rocky 用，v01-cleanup.v2.sh）补上这三项；第 2 版先强制删 Pod，
# kube-vip 来不及收回 VIP，第 3 版在最后删掉残留的 VIP。
set -u
# Rocky 9 的 sudo 用 secure_path，不含 /usr/local/bin（ctr、crictl 在那里）
export PATH=/usr/local/sbin:/usr/local/bin:${PATH}
exec >>/var/log/v01-cleanup.log 2>&1
echo "== $(date -u +%FT%TZ) cleanup start ($(hostname), by ${V01_CLEANUP_BY:-ssh}) v3"
# 先在 CNI 配置还在时删 Pod 沙箱（Calico 的 CNI 拆除要访问 apiserver，可能超时，见报告）
timeout 60 crictl rmp -fa >/dev/null 2>&1 || echo "crictl rmp 未全部成功"
kubeadm reset -f --cleanup-tmp-dir || echo "kubeadm reset 失败：$?"
systemctl stop kubelet || true
# 仍未删掉的沙箱与容器：绕过 CRI，直接从 containerd 删
for c in $(ctr -n k8s.io containers ls -q 2>/dev/null); do
  ctr -n k8s.io tasks kill -s KILL "${c}" >/dev/null 2>&1
  ctr -n k8s.io tasks rm -f "${c}" >/dev/null 2>&1
  ctr -n k8s.io containers rm "${c}" >/dev/null 2>&1 || echo "containerd 容器 ${c} 删不掉"
done
for n in $(ip netns list 2>/dev/null | awk '/^cni-/{print $1}'); do ip netns delete "${n}"; done
umount /run/calico/cgroup 2>/dev/null || true
rm -rf /etc/cni/net.d/* /var/lib/cni /var/lib/calico /run/calico /var/log/calico /opt/cni/bin/calico /opt/cni/bin/calico-ipam
rm -rf /var/lib/kubelet /var/lib/etcd /etc/kubernetes /run/kubeadm /run/cluster-api /etc/v01/kube-vip.yaml
for i in vxlan.calico vxlan-v6.calico kube-ipvs0 nodelocaldns; do ip link delete "${i}" 2>/dev/null || true; done
for i in $(ip -o link show | awk -F': ' '{print $2}' | grep '^cali' | cut -d@ -f1); do ip link delete "${i}" 2>/dev/null || true; done
# kube-vip 被强制停掉时不收回 VIP；留在空闲主机上会与新的持有者争 ARP（第 3 版补上，见报告）
VIP=10.70.1.5
for dev in $(ip -o -4 addr show | awk -v v="${VIP}/32" '$4==v{print $2}'); do ip addr del "${VIP}/32" dev "${dev}" && echo "已删掉残留的 VIP（${dev}）"; done
# tunl0 是 ipip 模块自带的设备，删不掉，只能卸模块
modprobe -r ipip 2>/dev/null || echo "ipip 模块卸不掉"
echo "iptables KUBE-/cali- 规则（清理前）：$(iptables-save 2>/dev/null | grep -c -E 'KUBE-|cali-')"
for t in filter nat mangle raw; do iptables -t "${t}" -F 2>/dev/null; iptables -t "${t}" -X 2>/dev/null; done
for t in filter nat mangle raw; do ip6tables -t "${t}" -F 2>/dev/null; ip6tables -t "${t}" -X 2>/dev/null; done
nft list tables 2>/dev/null | awk '/kube-proxy|calico/{print $2" "$3}' | while read -r fam tbl; do nft delete table "${fam}" "${tbl}"; done
ipset destroy 2>/dev/null || true
systemctl restart containerd
echo "== $(date -u +%FT%TZ) cleanup done"
