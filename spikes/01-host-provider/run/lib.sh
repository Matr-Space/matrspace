# 运行步骤共用的函数。在验证服务器上 source。
. "$(dirname "${BASH_SOURCE[0]}")/../env.sh"

SSHO=(-i "${SSH_KEY}" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes
  -o UserKnownHostsFile="${V01}/keys/known_hosts" -o ConnectTimeout=10 -o LogLevel=ERROR)
V01_FP="$(ssh-keygen -lf "${SSH_KEY}.pub" | awk '{print $2}')"

# vmssh <地址> <命令>：以 matr 登录虚拟机执行命令（取证与观察用，不参与 RemoteMachine 的流程）
vmssh() { local ip="$1"; shift; ssh "${SSHO[@]}" "${SSH_USER}@${ip}" "$@"; }

# hc <地址>...：在虚拟机上运行 hostcheck.sh
hc() {
  local ip
  for ip in "$@"; do
    vmssh "${ip}" "sudo sh -s" <"${SPIKE}/host/hostcheck.sh"
  done
}

# wkc <命名空间> <集群名>：工作负载集群的 kubeconfig 路径（从管理集群的 Secret 取出）
wkc() {
  local f="${V01}/kubeconfig-$2"
  kubectl -n "$1" get secret "$2-kubeconfig" -o jsonpath='{.data.value}' | base64 -d >"${f}"
  chmod 600 "${f}"
  echo "${f}"
}

# state <命名空间> <集群名>：管理集群一侧与工作负载集群一侧的状态
state() {
  local ns="$1" c="$2"
  log "---- state ${ns}/${c}"
  clusterctl describe cluster -n "${ns}" "${c}" --grouping=false 2>&1 | sed 's/[[:space:]]*$//'
  kubectl -n "${ns}" get kcp,md,machines -o wide 2>&1
  kubectl -n "${ns}" get remotemachines.infrastructure.cluster.x-k8s.io,pooledremotemachines.infrastructure.cluster.x-k8s.io 2>&1
  if kubectl -n "${ns}" get secret "${c}-kubeconfig" >/dev/null 2>&1; then
    KUBECONFIG="$(wkc "${ns}" "${c}")" kubectl get nodes -o wide 2>&1 || true
    KUBECONFIG="${V01}/kubeconfig-${c}" kubectl get nodes -o custom-columns=NAME:.metadata.name,PROVIDERID:.spec.providerID 2>&1 || true
  fi
}

# wait_for <超时秒> <描述> <命令...>：命令成功为止
wait_for() {
  local t="$1" what="$2" start
  shift 2
  start="$(date +%s)"
  until "$@" >/dev/null 2>&1; do
    if [ $(($(date +%s) - start)) -ge "${t}" ]; then
      log "超时（${t}s）：${what}"
      return 1
    fi
    sleep 10
  done
  log "就绪（$(($(date +%s) - start))s）：${what}"
}
