#!/usr/bin/env bash
# 复核意见 r01-01 后补做：从干净的单控制面（1 控制面 + 1 工作节点，带 MachineHealthCheck）重跑 RFC 0004 §12.4 候选 A。
# 初版 us 的第二跳是在第一跳触发的 rollout 尚未结束时做的，不能作为 1.36 → 1.37 的实测证据。
#   us2a：etcd 不钉，1.36.6 → 1.37.2，原样的 A（第 6 步只改 spec.version）。
#   us2b：etcd 钉住，1.35.10（3.6.6-0）→ 1.36.6（3.6.11-0）→ 1.37.2（3.7.0-0），改过的 A（ALIGN=1：
#         另把每台 KubeadmConfig 的 etcd imageTag 与按版本写入的特性门控对齐到新版本）。这是 §8.2 取 A 之后的产品路径。
# 主机已恢复到 v01-prep 并开机。在验证服务器上后台运行，输出到 logs/p2-<R>/job.out。
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
. "${D}/../run/lib.sh"
R="$1"
step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }

case "${R}" in
  us2a)
    export K8S_VERSION=v1.36.6 CP_REPLICAS=1 MD_REPLICAS=1
    hops="v1.37.2"
    ;;
  us2b)
    export K8S_VERSION=v1.35.10 ETCD_TAG=3.6.6-0 CP_REPLICAS=1 MD_REPLICAS=1 ALIGN=1
    hops="v1.36.6:3.6.11-0 v1.37.2:3.7.0-0"
    ;;
  *) echo "运行标记只能是 us2a 或 us2b" >&2; exit 2 ;;
esac

bash "${D}/run.sh" "${R}" watch start
bash "${D}/run.sh" "${R}" probe start
bash "${D}/run.sh" "${R}" apply
bash "${D}/run.sh" "${R}" wait-init
step wait-init $?
# shellcheck disable=SC2086
bash "${D}/jobs/inplace.sh" "${R}" mhc ${hops}
step inplace $?
echo "== KubeadmControlPlane 控制器日志里本集群的 rollout 原因"
kubectl -n capi-kubeadm-control-plane-system logs deploy/capi-kubeadm-control-plane-controller-manager --since=2h 2>&1 |
  grep "v01-${R}/" | grep -i -E "need.*rollout|outdated" | cut -c1-400 | tail -n 10
echo "（以上为空即没有 rollout）"
kubectl -n "v01-${R}" get events --field-selector reason=MachineMarkedUnhealthy 2>&1 | tail -n 5
bash "${D}/run.sh" "${R}" state
bash "${D}/run.sh" "${R}" watch stop
bash "${D}/run.sh" "${R}" probe stop
echo "JOBDONE $(date -u +%FT%TZ)"
