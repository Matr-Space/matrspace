#!/bin/sh
# CABPK 的 preKubeadmCommands（RemoteMachine 经 SSH 以 sudo 执行）。
# 把模板里的占位符换成本机的值：RemoteMachine 不渲染 jinja，CABPK 的模板对每台机器相同。
set -eu
VIP=10.70.1.5
IFACE="$(ip -4 route show default | awk '{print $5; exit}')"
ADDR="$(ip -4 -o addr show dev "${IFACE}" scope global | awk '{print $4}' | cut -d/ -f1 | grep -vx "${VIP}" | head -n 1)"
for f in /run/kubeadm/kubeadm.yaml /run/kubeadm/kubeadm-join-config.yaml; do
  if [ -f "${f}" ]; then sed -i "s#__V01_ADDR__#${ADDR}#g" "${f}"; fi
done
if [ -f /etc/v01/kube-vip.yaml ]; then
  sed -i "s#__V01_IFACE__#${IFACE}#g" /etc/v01/kube-vip.yaml
  if [ -f /run/kubeadm/kubeadm.yaml ]; then
    # 首台控制面：kubeadm ≥ 1.29 在 init 完成前 admin.conf 没有权限，kube-vip 临时用 super-admin.conf
    mkdir -p /etc/kubernetes/manifests
    sed 's#path: /etc/kubernetes/admin.conf#path: /etc/kubernetes/super-admin.conf#' /etc/v01/kube-vip.yaml \
      >/etc/kubernetes/manifests/kube-vip.yaml
  fi
fi
echo "$(date -u +%FT%TZ) pre-kubeadm addr=${ADDR} iface=${IFACE} k8s=$(cat /opt/v01/k8s/current 2>/dev/null)" >>/var/log/v01-bootstrap.log
