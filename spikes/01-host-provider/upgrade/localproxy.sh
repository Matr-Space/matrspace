#!/usr/bin/env bash
# RFC 0004 §9.5 候选 P2（节点本地代理）的最小原型，只针对工作节点的 kubelet。在验证服务器上运行。
# 用法：localproxy.sh <运行标记> install|status|probe <秒>|off
#   install：在工作节点上装 HAProxy（发行版软件源），监听 127.0.0.1:16443，后端是各控制面主机的 6443（带 TCP 健康检查）；
#            把 kubelet.conf 的 server 改指 127.0.0.1:16443，tls-server-name 设为 kubernetes（apiserver 证书的备用名之一），
#            重启 kubelet。这一步相当于主机 agent 在每次 kubeadm join 之后做的改写。
#   status： 打印 kubelet.conf 的 server 与 kubelet 的连接
#   probe：  每秒记录工作节点 Node 的 Ready 与 Lease 续约时间，持续 <秒>
#   off：    恢复 kubelet.conf（指回控制面端点）
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"
R="$1"
CMD="$2"
NS="v01-${R}"
C="wl-${R}"
. "${SPIKE}/upgrade/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
WK="${V01}/kubeconfig-${C}"
W_IP="$(echo "${md}" | cut -d, -f1 | cut -d= -f2)"
W_NAME="$(echo "${md}" | cut -d, -f1 | cut -d= -f1)"
backends="$(echo "${cp}" | tr ',' '\n' | awk -F= '{printf "    server %s %s:6443 check inter 1s fall 2 rise 2\n", $1, $2}')"

case "${CMD}" in
  install)
    vmssh "${W_IP}" "sudo sh -s" <<EOF
set -eu
export DEBIAN_FRONTEND=noninteractive
command -v haproxy >/dev/null || { apt-get update -q >/dev/null; apt-get install -y -q haproxy >/dev/null; }
cat >/etc/haproxy/haproxy.cfg <<'CFG'
global
    log stdout format raw local0
defaults
    mode tcp
    timeout connect 2s
    timeout client 1h
    timeout server 1h
frontend apiserver
    bind 127.0.0.1:16443
    default_backend cp
backend cp
    option tcp-check
${backends}
CFG
systemctl enable --now haproxy >/dev/null 2>&1; systemctl restart haproxy
cp -n /etc/kubernetes/kubelet.conf /etc/kubernetes/kubelet.conf.v01-orig
sed -i 's#server: https://.*#server: https://127.0.0.1:16443#' /etc/kubernetes/kubelet.conf
grep -q 'tls-server-name' /etc/kubernetes/kubelet.conf || sed -i 's#^\(    server: https://127.0.0.1:16443\)#\1\n    tls-server-name: kubernetes#' /etc/kubernetes/kubelet.conf
systemctl restart kubelet
haproxy -v | head -n 1
grep -E 'server:|tls-server-name' /etc/kubernetes/kubelet.conf
EOF
    ;;
  status)
    vmssh "${W_IP}" "sudo sh -c 'grep -E \"server:|tls-server-name\" /etc/kubernetes/kubelet.conf; ss -tnp | grep kubelet | grep -E \":6443|:16443\" | head -n 5; systemctl is-active haproxy 2>/dev/null || true'"
    ;;
  probe)
    # 探测本身不经 VIP：直接连一台不会被停掉的控制面（第 4 个参数，默认清单里第二台），TLS 按备用名 kubernetes 校验
    direct="${4:-$(echo "${cp}" | cut -d, -f2 | cut -d= -f2)}"
    sed "s#server: https://.*#server: https://${direct}:6443\n    tls-server-name: kubernetes#" "${WK}" >"${WK}-direct"
    WK="${WK}-direct"
    end=$(($(date +%s) + $3))
    while [ "$(date +%s)" -lt "${end}" ]; do
      r="$(KUBECONFIG="${WK}" kubectl --request-timeout=2s get node "${W_NAME}" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null || echo err)"
      l="$(KUBECONFIG="${WK}" kubectl --request-timeout=2s -n kube-node-lease get lease "${W_NAME}" -o jsonpath='{.spec.renewTime}' 2>/dev/null || echo err)"
      echo "$(date -u +%FT%TZ) ready=${r} lease=${l}"
      sleep 1
    done | tee -a "${LOGD}/localproxy-probe.log"
    ;;
  off)
    vmssh "${W_IP}" "sudo sh -c 'cp /etc/kubernetes/kubelet.conf.v01-orig /etc/kubernetes/kubelet.conf && systemctl restart kubelet && grep server: /etc/kubernetes/kubelet.conf'"
    ;;
  *) echo "用法见文件头" >&2; exit 2 ;;
esac
