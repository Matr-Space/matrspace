#!/usr/bin/env bash
# jobs/nft-followup.sh 之后：升级期间那一次“拒绝组意外放行”出现在刚重入的节点上，而单纯重建 Pod 时两种数据面都没有出现。
# 这里比较重入时的情形：集群当前是 iptables 模式（nft-followup.sh 最后切过去），先滚动一轮（spec.rollout.after，
# 版本不变：3 台控制面与 1 台工作节点各重入一次），再切回 nftables 滚动一轮。在验证服务器上后台运行，
# 输出到 logs/p2-<R>/job.followup2.out。
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
. "${D}/../run/lib.sh"
R="$1"
NS="v01-${R}"
C="wl-${R}"
LOGD="${V01}/logs/p2-${R}"
WK="${V01}/kubeconfig-${C}"
k() { KUBECONFIG="${WK}" kubectl "$@"; }
step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }

roll() {
  echo "ROLL_START $1 $(date +%s)"
  kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"rollout\":{\"after\":\"$(date -u +%FT%TZ)\"}}}"
  sleep 20
  bash "${D}/run.sh" "${R}" wait-stable 3600
  step "roll cp $1" $?
  kubectl -n "${NS}" patch md "${C}-md" --type merge -p "{\"spec\":{\"rollout\":{\"after\":\"$(date -u +%FT%TZ)\"}}}"
  sleep 20
  bash "${D}/run.sh" "${R}" wait-stable 1800
  step "roll md $1" $?
  sleep 60
  echo "ROLL_END $1 $(date +%s)"
}

bash "${D}/netprobe.sh" "${R}" podwatch start
roll iptables
k -n kube-system get cm kube-proxy -o json |
  python3 -I -c 'import json,re,sys; d=json.load(sys.stdin); c=d["data"]["config.conf"]; n,k=re.subn(r"(?m)^mode: .*$", "mode: nftables", c); assert k==1; d["data"]["config.conf"]=n; print(json.dumps(d))' |
  k replace -f - >/dev/null
k -n kube-system rollout restart ds kube-proxy >/dev/null
k -n kube-system set env ds/calico-node FELIX_NFTABLESMODE=Enabled >/dev/null
k -n kube-system rollout status ds/kube-proxy --timeout=600s >/dev/null
k -n kube-system rollout status ds/calico-node --timeout=900s >/dev/null
step "switch nftables" $?
sleep 60
roll nft
bash "${D}/netprobe.sh" "${R}" podwatch stop
bash "${D}/netprobe.sh" "${R}" collect
for mode in iptables nft; do
  t0="$(grep -m1 "^ROLL_START ${mode} " "${LOGD}/job.followup2.out" | cut -d' ' -f3)"
  t1="$(grep -m1 "^ROLL_END ${mode} " "${LOGD}/job.followup2.out" | cut -d' ' -f3)"
  echo "== ${mode}"
  python3 -I "${D}/netprobe_analyze.py" "${LOGD}" "${t0}" "${t1}"
done
echo "FOLLOWUP2DONE $(date -u +%FT%TZ)"
