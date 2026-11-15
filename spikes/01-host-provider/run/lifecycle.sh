#!/usr/bin/env bash
# 一种系统上的装机、扩缩与清理，逐步执行。在验证服务器上运行。
# 用法：lifecycle.sh <系统标记> <子命令> [参数]
#   系统标记：ubuntu、rocky、debian（命名空间 v01-<标记>，集群名 wl-<标记>，主机清单见 hosts.<标记>）
#   子命令：
#     apply            渲染并创建 Cluster API 对象（1 控制面 + 1 工作节点）
#     wait-init        等首台控制面与工作节点就绪，装 Calico，等节点 Ready
#     scale-cp <N>     KubeadmControlPlane 副本数改为 N，等 Machine 数与就绪数一致
#     scale-md <N>     MachineDeployment 副本数改为 N，同上
#     etcd             列出 etcd 成员
#     state            打印管理集群与工作负载集群的状态
#     hc [地址...]     在主机上取证（默认全部主机）
#     delete           删除 Cluster，等所有 Machine 与 RemoteMachine 消失
# 每一步的输出追加到 $V01/logs/<标记>/lifecycle.log。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/lib.sh"

TAG="$1"
CMD="$2"
shift 2
NS="v01-${TAG}"
C="wl-${TAG}"
# hosts.<标记>：两行，cp=<名>=<地址>,...  与 md=<名>=<地址>,...
. "${SPIKE}/run/hosts.${TAG}"
LOGD="${V01}/logs/${TAG}"
mkdir -p "${LOGD}"
exec > >(tee -a "${LOGD}/lifecycle.log") 2>&1
log "==== ${TAG} ${CMD} $*"

all_ips() { echo "${cp},${md}" | tr ',' '\n' | cut -d= -f2; }

machines_ready() {
  # $1 = 选择器，$2 = 期望数量：Machine 数等于期望，且全部 Running、节点 Ready
  local sel="$1" want="$2" n ready
  n="$(kubectl -n "${NS}" get machines -l "${sel}" --no-headers 2>/dev/null | wc -l)"
  ready="$(kubectl -n "${NS}" get machines -l "${sel}" -o jsonpath='{range .items[*]}{.status.phase}{" "}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}' | grep -c '^Running True$' || true)"
  [ "${n}" = "${want}" ] && [ "${ready}" = "${want}" ]
}

case "${CMD}" in
  apply)
    CP_REPLICAS=1 MD_REPLICAS=1 bash "${SPIKE}/manifests/render.sh" "${NS}" "${C}" "${cp}" "${md}" >"${LOGD}/cluster.yaml"
    kubectl apply -f "${LOGD}/cluster.yaml"
    ;;
  wait-init)
    wait_for 1800 "首台控制面 Machine Running" bash -c "kubectl -n ${NS} get machines -l cluster.x-k8s.io/control-plane -o jsonpath='{.items[*].status.phase}' | grep -qw Running"
    wait_for 600 "工作负载集群 kubeconfig" kubectl -n "${NS}" get secret "${C}-kubeconfig"
    WK="$(wkc "${NS}" "${C}")"
    KUBECONFIG="${WK}" kubectl apply --server-side -f "${V01}/calico/calico.yaml" >/dev/null
    log "已装 Calico ${CALICO_VERSION}"
    wait_for 1800 "工作节点 Machine Running" bash -c "kubectl -n ${NS} get machines -l cluster.x-k8s.io/deployment-name -o jsonpath='{.items[*].status.phase}' | grep -qw Running"
    wait_for 1200 "全部节点 Ready" bash -c "KUBECONFIG=${WK} kubectl wait --for=condition=Ready nodes --all --timeout=10s"
    wait_for 900 "控制面 1/1、工作节点 1/1 就绪" bash -c "$(declare -f machines_ready); NS=${NS}; machines_ready cluster.x-k8s.io/control-plane 1 && machines_ready cluster.x-k8s.io/deployment-name 1"
    state "${NS}" "${C}"
    ;;
  scale-cp)
    kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"replicas\":$1}}"
    wait_for 3600 "控制面 ${1} 台就绪" bash -c "$(declare -f machines_ready); NS=${NS}; machines_ready cluster.x-k8s.io/control-plane $1"
    wait_for 900 "KubeadmControlPlane 副本 ${1}，全部可用" bash -c "[ \"\$(kubectl -n ${NS} get kcp ${C}-cp -o jsonpath='{.status.replicas} {.status.availableReplicas} {.status.upToDateReplicas}')\" = '$1 $1 $1' ]"
    state "${NS}" "${C}"
    ;;
  scale-md)
    kubectl -n "${NS}" patch md "${C}-md" --type merge -p "{\"spec\":{\"replicas\":$1}}"
    wait_for 2400 "工作节点 ${1} 台就绪" bash -c "$(declare -f machines_ready); NS=${NS}; machines_ready cluster.x-k8s.io/deployment-name $1"
    state "${NS}" "${C}"
    ;;
  etcd)
    WK="${V01}/kubeconfig-${C}"
    # 已删除节点的静态 Pod 镜像会以 Terminating 留一段时间，取一个没有删除时间戳的
    pod="$(KUBECONFIG="${WK}" kubectl -n kube-system get pods -l component=etcd -o jsonpath='{range .items[?(@.metadata.deletionTimestamp)]}{end}{range .items[*]}{.metadata.name}{" "}{.metadata.deletionTimestamp}{"\n"}{end}' | awk 'NF==1{print $1; exit}')"
    KUBECONFIG="${WK}" kubectl -n kube-system exec "${pod}" -- etcdctl --endpoints=https://127.0.0.1:2379 \
      --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt \
      --key=/etc/kubernetes/pki/etcd/server.key member list -w table
    ;;
  state)
    state "${NS}" "${C}"
    ;;
  hc)
    if [ "$#" -eq 0 ]; then set -- $(all_ips); fi
    hc "$@"
    ;;
  delete)
    start="$(date +%s)"
    kubectl -n "${NS}" delete cluster "${C}" --wait=false
    wait_for 3600 "Cluster 删除完成" bash -c "! kubectl -n ${NS} get cluster ${C}"
    kubectl -n "${NS}" get machines,remotemachines.infrastructure.cluster.x-k8s.io,pooledremotemachines.infrastructure.cluster.x-k8s.io 2>&1
    log "删除用时 $(($(date +%s) - start))s"
    ;;
  *) echo "不认识的子命令 ${CMD}" >&2; exit 2 ;;
esac
