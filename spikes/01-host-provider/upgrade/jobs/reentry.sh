#!/usr/bin/env bash
# 一轮“经同机重置重入升级”的固定步骤（集群已由 run.sh apply / wait-init 建好）。在验证服务器上后台运行。
# 用法：reentry.sh <运行标记> <阶段>...
#   workload           装 local-path 与测试负载并记录
#   cp <版本> [etcd]    控制面经重入升级（etcd：新的 imageTag，"-" 删掉 imageTag），前后记录 etcd 与负载
#   etcd-only <etcd>   只改 etcd imageTag 的插入滚动
#   md <版本>          工作节点经重入升级；工作节点 Machine 开始删除后，删掉负向用例的 PVC；完成后核对数据
#   md-plain <版本>    工作节点经重入升级，不做负向用例
# 每个阶段结束打印 “JOBSTEP <阶段> rc=<码>”，全部结束打印 “JOBDONE”。
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
R="$1"
shift
NS="v01-${R}"

step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }

while [ "$#" -gt 0 ]; do
  case "$1" in
    workload)
      bash "${D}/workload.sh" "${R}" install && bash "${D}/workload.sh" "${R}" record
      step workload $?
      shift
      ;;
    cp)
      v="$2"
      e="${3:-}"
      shift 2
      case "${e}" in [0-9]* | -) shift ;; *) e="" ;; esac
      bash "${D}/run.sh" "${R}" etcd
      bash "${D}/run.sh" "${R}" upgrade-cp "${v}" ${e:+"${e}"}
      rc=$?
      bash "${D}/run.sh" "${R}" etcd
      bash "${D}/workload.sh" "${R}" probe-log
      bash "${D}/workload.sh" "${R}" record
      step "cp ${v} ${e}" "${rc}"
      [ "${rc}" = 0 ] || break
      ;;
    etcd-only)
      bash "${D}/run.sh" "${R}" etcd-only "$2"
      rc=$?
      bash "${D}/run.sh" "${R}" etcd
      bash "${D}/workload.sh" "${R}" probe-log
      step "etcd-only $2" "${rc}"
      shift 2
      [ "${rc}" = 0 ] || break
      ;;
    md | md-plain)
      v="$2"
      neg="$1"
      shift 2
      bash "${D}/workload.sh" "${R}" record
      bash "${D}/run.sh" "${R}" upgrade-md "${v}" &
      pid=$!
      if [ "${neg}" = md ]; then
        # 等工作节点 Machine 进入删除（重入窗口），删除负向用例的 Pod 与 PVC
        for _ in $(seq 1 120); do
          if KUBECONFIG="${V01:-$HOME/validations/v01}/kubeconfig-mgmt" kubectl -n "${NS}" get machines -l cluster.x-k8s.io/deployment-name -o jsonpath='{.items[*].metadata.deletionTimestamp}' | grep -q .; then
            sleep 15
            bash "${D}/workload.sh" "${R}" del-scratch
            break
          fi
          sleep 5
        done
      fi
      wait "${pid}"
      rc=$?
      sleep 30
      bash "${D}/workload.sh" "${R}" check
      bash "${D}/workload.sh" "${R}" record
      step "md ${v}" "${rc}"
      [ "${rc}" = 0 ] || break
      ;;
    *) echo "不认识的阶段 $1"; break ;;
  esac
done
echo "JOBDONE $(date -u +%FT%TZ)"
