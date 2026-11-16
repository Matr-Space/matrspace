#!/usr/bin/env bash
# RFC 0004 §10 复核标准：Calico nftables 数据面 + kube-proxy nftables 模式下的扩缩与重入升级（复核意见 r01-02 后补做）。
# 集群由 NFT=1 run.sh <运行标记> apply / wait-init 建好（3 控制面 + 1 工作节点，1.36.6，etcd 钉 3.6.11-0）。
# 步骤：核对数据面 → 布置 netprobe → 控制面 3 → 1 → 3（清理后的主机再认领）→ 控制面经重入升到 1.37.2（etcd 3.7.0-0）
#       → 工作节点经重入升到 1.37.2 → 取回探测记录并统计 → 再核对数据面。在验证服务器上后台运行。
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
. "${D}/../run/lib.sh"
R="$1"
NS="v01-${R}"
C="wl-${R}"
. "${D}/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }

dataplane() {
  local ip
  for ip in $(echo "${cp},${md}" | tr ',' '\n' | cut -d= -f2); do
    echo "## ${ip}"
    vmssh "${ip}" 'sudo sh -c "nft list tables | tr \"\n\" \" \"; echo; echo iptables KUBE-/cali- 规则 \$(iptables-save 2>/dev/null | grep -c -E \"KUBE-|cali-\")"' 2>&1
  done
  KUBECONFIG="${V01}/kubeconfig-${C}" kubectl -n kube-system get cm kube-proxy -o jsonpath='{.data.config\.conf}' | grep -E '^mode:'
  KUBECONFIG="${V01}/kubeconfig-${C}" kubectl -n kube-system logs ds/kube-proxy 2>&1 | grep -m 2 -i -E 'nftables|proxier'
  KUBECONFIG="${V01}/kubeconfig-${C}" kubectl -n kube-system logs ds/calico-node -c calico-node 2>&1 | grep -m 3 -i 'nftables'
}

dataplane
bash "${D}/netprobe.sh" "${R}" install
step netprobe $?
bash "${D}/netprobe.sh" "${R}" podwatch start
sleep 30

echo "SCALE_START $(date +%s)"
kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p '{"spec":{"replicas":1}}'
sleep 20
bash "${D}/run.sh" "${R}" wait-stable 1800
step "scale-cp 1" $?
kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p '{"spec":{"replicas":3}}'
sleep 20
bash "${D}/run.sh" "${R}" wait-stable 2400
step "scale-cp 3" $?
echo "SCALE_END $(date +%s)"
sleep 60

echo "UPGRADE_START $(date +%s)"
bash "${D}/run.sh" "${R}" upgrade-cp v1.37.2 3.7.0-0
step "cp v1.37.2" $?
bash "${D}/run.sh" "${R}" upgrade-md v1.37.2
step "md v1.37.2" $?
sleep 60
echo "UPGRADE_END $(date +%s)"

bash "${D}/netprobe.sh" "${R}" podwatch stop
bash "${D}/netprobe.sh" "${R}" collect
s0="$(grep -m1 '^SCALE_START' "${LOGD}/job.out" | cut -d' ' -f2)"
s1="$(grep -m1 '^SCALE_END' "${LOGD}/job.out" | cut -d' ' -f2)"
u0="$(grep -m1 '^UPGRADE_START' "${LOGD}/job.out" | cut -d' ' -f2)"
u1="$(grep -m1 '^UPGRADE_END' "${LOGD}/job.out" | cut -d' ' -f2)"
echo "== 扩缩期间"
python3 -I "${D}/netprobe_analyze.py" "${LOGD}" "${s0}" "${s1}"
echo "== 升级期间（1.36.6 → 1.37.2）"
python3 -I "${D}/netprobe_analyze.py" "${LOGD}" "${u0}" "${u1}"
bash "${D}/run.sh" "${R}" etcd
dataplane
echo "JOBDONE $(date -u +%FT%TZ)"
