#!/bin/sh
# CABPK 的 postKubeadmCommands。
set -eu
if [ -f /etc/v01/kube-vip.yaml ]; then
  if [ -f /run/kubeadm/kubeadm.yaml ]; then
    # 首台控制面：init 完成后改回 admin.conf
    sed -i 's#path: /etc/kubernetes/super-admin.conf#path: /etc/kubernetes/admin.conf#' /etc/kubernetes/manifests/kube-vip.yaml
  elif grep -q '^controlPlane:' /run/kubeadm/kubeadm-join-config.yaml 2>/dev/null; then
    # 其余控制面：join 时经现有控制面持有的 VIP 加入，用不着本机的 kube-vip；join 之后再放
    cp /etc/v01/kube-vip.yaml /etc/kubernetes/manifests/kube-vip.yaml
  fi
fi
echo "$(date -u +%FT%TZ) post-kubeadm ok" >>/var/log/v01-bootstrap.log
