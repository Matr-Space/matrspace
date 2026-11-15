#!/usr/bin/env bash
# 单控制面（另有一台工作节点）的一轮：RFC 0004 §12.4 候选 A 连续两个次版本（1.35 → 1.36 → 1.37），
# 外加两次故障注入，对照“就地升级”与“重入”在失败时的状态与恢复：
#  F1：第二跳之前删掉控制面主机上 kube-apiserver v1.37.2 的镜像（模拟目标版本制品缺失），就地升级应在改动之前失败；
#      之后导回镜像、重跑同一步。
#  F2：工作节点池经重入升到 1.37.2 之前，把工作节点上 v1.37.2 的二进制移走，重入应在旧 Machine 已删除之后失败；
#      之后放回二进制，观察 RemoteMachine 是否自行重试。
# 集群由 run.sh us apply / wait-init 建好（v1.35.10，1 控制面 + 1 工作节点）。在验证服务器上后台运行。
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
. "${D}/../run/lib.sh"
R=us
NS="v01-${R}"
. "${D}/hosts.${R}"
CP_IP="$(echo "${cp}" | cut -d= -f2)"
W_IP="$(echo "${md}" | cut -d= -f2)"
step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }
img=registry.k8s.io/kube-apiserver:v1.37.2

bash "${D}/jobs/inplace.sh" "${R}" mhc v1.36.6
# F1：删掉镜像（先导出，之后导回）
vmssh "${CP_IP}" "sudo sh -c 'export PATH=/usr/local/bin:\$PATH; ctr -n k8s.io images export /var/tmp/v01-apiserver-1372.tar ${img} && ctr -n k8s.io images rm ${img} >/dev/null && echo removed'"
bash "${D}/inplace.sh" "${R}" v1.37.2
step "F1 inplace v1.37.2（镜像缺失）" $?
bash "${D}/run.sh" "${R}" state | grep -E "Paused|paused|Machine|wl-us" | head -n 12
KUBECONFIG="${V01}/kubeconfig-wl-${R}" kubectl get nodes -o wide
vmssh "${CP_IP}" "sudo sh -c 'export PATH=/usr/local/bin:\$PATH; crictl ps --name kube-apiserver -o json | grep -m1 \"\\\"image\\\": \\\"registry\" ; ctr -n k8s.io images import /var/tmp/v01-apiserver-1372.tar >/dev/null && ctr -n k8s.io images ls name==${img} | tail -n 1'"
bash "${D}/jobs/inplace.sh" "${R}" v1.37.2
# F2：工作节点上的 v1.37.2 二进制移走，再经重入升级工作节点池
vmssh "${W_IP}" "sudo mv /opt/v01/k8s/v1.37.2 /opt/v01/k8s/v1.37.2.hidden"
TIMEOUT=600 bash "${D}/run.sh" "${R}" upgrade-md v1.37.2
step "F2 md v1.37.2（二进制缺失）" $?
bash "${D}/run.sh" "${R}" state | grep -E "wl-us-md|Machine" | head -n 8
vmssh "${W_IP}" "sudo sh -c 'tail -n 3 /var/log/v01-bootstrap.log; ls /opt/v01/k8s; mv /opt/v01/k8s/v1.37.2.hidden /opt/v01/k8s/v1.37.2'"
echo "F2 已放回二进制 $(date -u +%FT%TZ)"
TIMEOUT=1200 bash "${D}/run.sh" "${R}" wait-stable 1200
step "F2 放回之后" $?
bash "${D}/workload.sh" "${R}" check
echo "JOBDONE $(date -u +%FT%TZ)"
