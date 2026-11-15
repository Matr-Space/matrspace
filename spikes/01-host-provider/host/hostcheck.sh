#!/bin/sh
# 在虚拟机上以 root 运行，只读：打印一台主机的状态，供报告取证。
#  - S2：CABPK 引导数据里文件与命令以外的段落（bootcmd、users、ntp、disk_setup/fs_setup、mounts）有没有留下痕迹；
#  - 引导：本机的引导日志、哨兵文件、RemoteMachine 的工作目录；
#  - 清理：清理日志与残留（kubeadm / kubelet / etcd 目录、CNI 配置、接口、iptables 与 nftables 规则、容器）；
#  - SSH：v01-capi 这把公钥是否仍在 authorized_keys 里。
export PATH=/usr/local/sbin:/usr/local/bin:${PATH}
echo "## $(hostname) $(date -u +%FT%TZ)"
echo "### S2 探针"
[ -e /var/tmp/v01-probe-bootcmd ] && echo "bootcmd: 执行了（/var/tmp/v01-probe-bootcmd 存在）" || echo "bootcmd: 没有痕迹"
getent passwd v01probe >/dev/null && echo "users: 执行了（用户 v01probe 存在）" || echo "users: 没有痕迹"
if grep -rqs '10\.70\.1\.1\b' /etc/chrony /etc/chrony.conf /etc/chrony.d /etc/systemd/timesyncd.conf /etc/systemd/timesyncd.conf.d /etc/ntp.conf 2>/dev/null; then
  echo "ntp: 执行了（时间同步配置里有 10.70.1.1）"
else
  echo "ntp: 没有痕迹"
fi
grep -qs 'v01-probe' /etc/fstab && echo "mounts: 执行了（/etc/fstab 有 v01-probe）" || echo "mounts: 没有痕迹"
mountpoint -q /mnt/v01-probe 2>/dev/null && echo "mounts: /mnt/v01-probe 已挂载" || true
blkid -L v01probe >/dev/null 2>&1 && echo "disk_setup/fs_setup: 执行了（有 v01probe 卷标）" || echo "disk_setup/fs_setup: 没有痕迹"
echo "### 引导"
ls -la /run/cluster-api/ 2>/dev/null || echo "/run/cluster-api 不存在"
ls -la /run/kubeadm/ 2>/dev/null || echo "/run/kubeadm 不存在"
ls -la /etc/k0smotron/ 2>/dev/null || echo "/etc/k0smotron 不存在"
tail -n 5 /var/log/v01-bootstrap.log 2>/dev/null || echo "没有 v01-bootstrap.log"
echo "### 清理"
tail -n 8 /var/log/v01-cleanup.log 2>/dev/null || echo "没有 v01-cleanup.log"
for d in /etc/kubernetes /var/lib/kubelet /var/lib/etcd /etc/cni/net.d /var/lib/calico; do
  if [ -e "${d}" ]; then echo "残留 ${d}: $(find "${d}" -mindepth 1 2>/dev/null | wc -l) 项"; else echo "无 ${d}"; fi
done
echo "kubelet: $(systemctl is-active kubelet 2>/dev/null)"
echo "容器: $(crictl ps -aq 2>/dev/null | wc -l) 个；Pod 沙箱: $(crictl pods -q 2>/dev/null | wc -l) 个"
echo "接口: $(ip -o link show | awk -F': ' '{print $2}' | grep -E '^(cali|tunl0|vxlan|kube-ipvs)' | cut -d@ -f1 | tr '\n' ' ')"
echo "iptables KUBE-/cali- 规则: $(iptables-save 2>/dev/null | grep -c -E 'KUBE-|cali-')"
echo "nft 表: $(nft list tables 2>/dev/null | tr '\n' ' ')"
echo "VIP: $(ip -4 -o addr show | grep -c '10\.70\.1\.5/')"
echo "### SSH"
grep -q ' v01-capi$' /home/matr/.ssh/authorized_keys && echo "authorized_keys 里有 v01-capi" || echo "authorized_keys 里没有 v01-capi"
# RemoteMachine 的 SSH 与本脚本的取证连接都从服务器出来（同一源地址、同一把密钥），这里不区分；
# RemoteMachine 何时连接、执行了什么，以 k0smotron 控制器的日志为准。
