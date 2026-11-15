#!/usr/bin/env bash
# 一轮“暂停后带外 kubeadm upgrade 再对齐版本”（RFC 0004 §12.4 候选 A；三控制面时即 §17.4 的 hub 流程）。
# 集群已建好。在验证服务器上后台运行。
# 用法：jobs/inplace.sh <运行标记> [mhc] <版本>[:<etcd imageTag>]... [md <版本>]
#   mhc：先装 MachineHealthCheck（判定标准 5）
#   md <版本>：最后把工作节点池经重入升到该版本
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
R="$1"
shift
NS="v01-${R}"
step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }
bash "${D}/workload.sh" "${R}" install && bash "${D}/workload.sh" "${R}" record
step workload $?
while [ "$#" -gt 0 ]; do
  case "$1" in
    mhc)
      bash "${D}/render.sh" mhc "${NS}" "wl-${R}" | KUBECONFIG="${V01:-$HOME/validations/v01}/kubeconfig-mgmt" kubectl apply -f -
      step mhc $?
      shift
      ;;
    md)
      bash "${D}/run.sh" "${R}" upgrade-md "$2"
      rc=$?
      sleep 20
      bash "${D}/workload.sh" "${R}" check
      step "md $2" "${rc}"
      shift 2
      ;;
    *)
      v="${1%%:*}"
      e=""
      case "$1" in *:*) e="${1#*:}" ;; esac
      bash "${D}/inplace.sh" "${R}" "${v}" ${e:+--etcd "${e}"}
      rc=$?
      bash "${D}/run.sh" "${R}" etcd
      bash "${D}/workload.sh" "${R}" probe-log
      bash "${D}/workload.sh" "${R}" record
      step "inplace ${1}" "${rc}"
      shift
      [ "${rc}" = 0 ] || break
      ;;
  esac
done
echo "JOBDONE $(date -u +%FT%TZ)"
