#!/usr/bin/env bash
# 外挂控制器的最小原型（只为判定 S3）：只经 Cluster API 公开的 Machine 删除钩子与 k0smotron 公开的 CRD 交互，
# 不改上游代码。
#  - 给命名空间里落在“装了主机 agent 的主机”上的 Machine 加 pre-terminate 钩子注解；
#  - Machine 删除走到 WaitingForPreTerminateHook 时，按 RemoteMachine 的地址找到主机，在它的任务对象上
#    写一个 reset（序号加一），等主机 agent 回报完成，再去掉钩子注解，Cluster API 才继续删 RemoteMachine。
# 用法：hook.sh <命名空间>（前台循环，Ctrl-C 结束）
set -o nounset -o pipefail  # 不用 errexit：Machine 随时可能消失，单次查询失败跳过即可
. "$(dirname "$0")/../run/lib.sh"

NS="$1"
NSP=v01-hosts
HOOK=pre-terminate.delete.hook.machine.cluster.x-k8s.io/v01-hostagent
declare -A pending=()

while true; do
  while IFS='|' read -r m del reason; do
    del="${del:--}"
    reason="${reason:--}"
    [ -n "${m}" ] || continue
    has="$(kubectl -n "${NS}" get machine "${m}" -o jsonpath="{.metadata.annotations.pre-terminate\.delete\.hook\.machine\.cluster\.x-k8s\.io/v01-hostagent}" 2>/dev/null)" || continue
    # 只管装了主机 agent 的主机（有任务对象 hosttask-<名>）；地址在 RemoteMachine 认领主机之后才有
    rm_name="$(kubectl -n "${NS}" get machine "${m}" -o jsonpath='{.spec.infrastructureRef.name}')"
    addr="$(kubectl -n "${NS}" get remotemachines.infrastructure.cluster.x-k8s.io "${rm_name}" -o jsonpath='{.spec.address}' 2>/dev/null || true)"
    [ -n "${addr}" ] || continue
    host="$(kubectl -n "${NS}" get pooledremotemachines.infrastructure.cluster.x-k8s.io -o jsonpath="{range .items[?(@.spec.machine.address=='${addr}')]}{.metadata.name}{end}")"
    cm="hosttask-${host}"
    kubectl -n "${NSP}" get cm "${cm}" >/dev/null 2>&1 || continue
    if [ "${del}" = "-" ]; then
      if [ -z "${has}" ]; then
        kubectl -n "${NS}" annotate machine "${m}" "${HOOK}=v01-hook" >/dev/null && log "加钩子 ${m}"
      fi
      continue
    fi
    [ -n "${has}" ] || continue
    [ "${reason}" = WaitingForPreTerminateHook ] || continue
    if [ -z "${pending[${m}]:-}" ]; then
      seq=$(( $(kubectl -n "${NSP}" get cm "${cm}" -o jsonpath='{.data.seq}') + 1 ))
      kubectl -n "${NSP}" patch cm "${cm}" --type merge -p "{\"data\":{\"op\":\"reset\",\"seq\":\"${seq}\"}}" >/dev/null
      pending[${m}]="${seq}"
      log "Machine ${m} 等 pre-terminate：给主机 ${host}（${addr}）下发 reset seq=${seq}"
    fi
    done_seq="$(kubectl -n "${NSP}" get cm "${cm}" -o jsonpath='{.data.doneSeq}')"
    if [ "${done_seq:-0}" = "${pending[${m}]}" ]; then
      result="$(kubectl -n "${NSP}" get cm "${cm}" -o jsonpath='{.data.result}')"
      log "主机 ${host} 回报 seq=${done_seq} result=${result}，去掉 ${m} 的钩子"
      kubectl -n "${NS}" annotate machine "${m}" "${HOOK}-" >/dev/null
      unset "pending[${m}]"
    fi
  done < <(kubectl -n "${NS}" get machines -o jsonpath='{range .items[*]}{.metadata.name}{"|"}{.metadata.deletionTimestamp}{"|"}{.status.conditions[?(@.type=="Deleting")].reason}{"\n"}{end}')
  sleep 3
done
