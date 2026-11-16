#!/usr/bin/env bash
# 第二段的运行步骤。在验证服务器上运行。
# 用法：run.sh <运行标记> <子命令> [参数]
#   运行标记 R：命名空间 v01-<R>，集群名 wl-<R>，主机清单 upgrade/hosts.<R>（cp=名字=地址,... md=...），
#              日志在 $V01/logs/p2-<R>/。
# 子命令：
#   apply                       渲染并创建对象（环境变量 K8S_VERSION、ETCD_TAG、CP_REPLICAS、MD_REPLICAS）
#   wait-init                   等首台控制面、kubeconfig，装 Calico，等全部 Machine 与节点就绪
#                               （NFT=1：kube-proxy 改为 nftables 模式，Calico 用 nftables 数据面，RFC 0004 §10）
#   wait-stable                 等 Machine 全部 Running、节点 Ready、KubeadmControlPlane 与 MachineDeployment 都已是最新
#   upgrade-cp <版本> [etcd]    改 KubeadmControlPlane 的版本（etcd：新的 imageTag；"-" 表示删掉 imageTag；不给则不动）
#   etcd-only <etcd>            只改 etcd 的 imageTag（RFC 0004 §8.2 候选 B 的插入滚动）
#   upgrade-md <版本>           新建该版本的引导模板，改 MachineDeployment 的版本与模板引用
#   etcd                        各成员的服务端版本与集群版本
#   watch start|stop            后台每 5 s 记录 Machine、节点、etcd 成员（timeline.log）
#   probe start|stop            后台每 1 s 探测控制面端点的 /readyz（probe-api.log）；集群内探测见 workload.sh
#   state                       状态快照
#   delete                      删除集群
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

R="$1"
CMD="$2"
shift 2
NS="v01-${R}"
C="wl-${R}"
. "${SPIKE}/upgrade/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
mkdir -p "${LOGD}"
exec > >(tee -a "${LOGD}/run.log") 2>&1
log "==== ${R} ${CMD} $*"
WK="${V01}/kubeconfig-${C}"
k() { KUBECONFIG="${WK}" kubectl "$@"; }

cp_ips() { echo "${cp}" | tr ',' '\n' | cut -d= -f2; }

machines_line() {
  kubectl -n "${NS}" get machines -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.spec.version}{" "}{.status.phase}{" "}{.status.nodeRef.name}{" "}{.metadata.deletionTimestamp}{"\n"}{end}' 2>/dev/null
}

# 判定稳定：Machine 全部 Running 且 Ready 与 UpToDate 为真；KCP 与 MD 的副本、最新、可用三项都等于期望
stable() {
  local bad want_cp want_md
  bad="$(kubectl -n "${NS}" get machines -o jsonpath='{range .items[*]}{.status.phase}{" "}{.status.conditions[?(@.type=="Ready")].status}{" "}{.status.conditions[?(@.type=="UpToDate")].status}{" "}{.metadata.deletionTimestamp}{"\n"}{end}' | grep -vc '^Running True True $' || true)"
  [ "${bad}" = 0 ] || return 1
  want_cp="$(kubectl -n "${NS}" get kcp "${C}-cp" -o jsonpath='{.spec.replicas}')"
  [ "$(kubectl -n "${NS}" get kcp "${C}-cp" -o jsonpath='{.status.replicas} {.status.upToDateReplicas} {.status.availableReplicas}')" = "${want_cp} ${want_cp} ${want_cp}" ] || return 1
  if kubectl -n "${NS}" get md "${C}-md" >/dev/null 2>&1; then
    want_md="$(kubectl -n "${NS}" get md "${C}-md" -o jsonpath='{.spec.replicas}')"
    [ "$(kubectl -n "${NS}" get md "${C}-md" -o jsonpath='{.status.replicas} {.status.upToDateReplicas} {.status.availableReplicas}')" = "${want_md} ${want_md} ${want_md}" ] || return 1
  fi
  KUBECONFIG="${WK}" kubectl wait --for=condition=Ready nodes --all --timeout=5s >/dev/null 2>&1
}

etcd_versions() {
  # 在每台控制面主机上读本机 etcd 成员的 /version（服务端版本与集群版本）
  local ip
  for ip in $(cp_ips); do
    printf '%s ' "${ip}"
    vmssh "${ip}" 'sudo sh -c "curl -s -m 3 --cacert /etc/kubernetes/pki/etcd/ca.crt --cert /etc/kubernetes/pki/etcd/healthcheck-client.crt --key /etc/kubernetes/pki/etcd/healthcheck-client.key https://127.0.0.1:2379/version 2>/dev/null || echo 无etcd"' 2>/dev/null || echo "连不上"
    echo
  done
}

addons() {
  k -n kube-system get ds kube-proxy -o jsonpath='{"kube-proxy "}{.spec.template.spec.containers[0].image}{"\n"}' 2>&1 || true
  k -n kube-system get deploy coredns -o jsonpath='{"coredns "}{.spec.template.spec.containers[0].image}{"\n"}' 2>&1 || true
  k -n kube-system get cm kubeadm-config -o jsonpath='{.data.ClusterConfiguration}' 2>/dev/null | grep -E 'kubernetesVersion|imageTag' || true
}

etcd_members() {
  local pod
  pod="$(k -n kube-system get pods -l component=etcd --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.metadata.deletionTimestamp}{"\n"}{end}' 2>/dev/null | awk 'NF==1{print $1; exit}')"
  [ -n "${pod}" ] || { echo "没有运行中的 etcd Pod"; return 0; }
  k -n kube-system exec "${pod}" -- etcdctl --endpoints=https://127.0.0.1:2379 \
    --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt \
    --key=/etc/kubernetes/pki/etcd/server.key member list -w table 2>&1 || true
}

case "${CMD}" in
  apply)
    bash "${SPIKE}/upgrade/render.sh" cluster "${NS}" "${C}" "${cp}" "${md:--}" >"${LOGD}/cluster.yaml"
    kubectl apply -f "${LOGD}/cluster.yaml"
    date +%s >"${LOGD}/apply.ts"
    ;;
  wait-init)
    wait_for 1800 "首台控制面 Machine Running" bash -c "kubectl -n ${NS} get machines -l cluster.x-k8s.io/control-plane -o jsonpath='{.items[*].status.phase}' | grep -qw Running"
    wait_for 600 "工作负载集群 kubeconfig" kubectl -n "${NS}" get secret "${C}-kubeconfig"
    wkc "${NS}" "${C}" >/dev/null
    # 首台控制面刚 Running 时 VIP 可能还在切换（kube-vip 从 super-admin.conf 换回 admin.conf 时重启），先等端点可达
    # （us2b 第一次运行时 Calico 清单因 “no route to host” 没有装上，复核后补上这一步）
    wait_for 300 "控制面端点可达" k get --raw /readyz
    if [ "${NFT:-0}" = 1 ]; then
      # RFC 0004 §10 的数据面：kube-proxy 用 nftables 模式，Calico 用 nftables 数据面。
      # CABPK 的 KubeadmConfigSpec 没有 KubeProxyConfiguration，只能改 kubeadm init 写下的 ConfigMap；
      # 重入加入的节点读同一个 ConfigMap，KubeadmControlPlane 升级时只改 kube-proxy 的镜像，不改它。
      k -n kube-system get cm kube-proxy -o json |
        python3 -I -c 'import json,re,sys; d=json.load(sys.stdin); c=d["data"]["config.conf"]; n,k=re.subn(r"(?m)^mode: .*$", "mode: nftables", c); assert k==1, "mode 行不唯一"; d["data"]["config.conf"]=n; print(json.dumps(d))' |
        k replace -f - >/dev/null
      k -n kube-system rollout restart ds kube-proxy >/dev/null
      k apply --server-side -f "${V01}/calico/calico.yaml" >/dev/null
      # FelixConfiguration 的 nftablesMode 默认 Auto（按 kube-proxy 的模式自动选），这里显式打开
      k -n kube-system set env ds/calico-node FELIX_NFTABLESMODE=Enabled >/dev/null
      log "kube-proxy 改为 nftables 模式；已装 Calico ${CALICO_VERSION}（FELIX_NFTABLESMODE=Enabled）"
    else
      k apply --server-side -f "${V01}/calico/calico.yaml" >/dev/null
      log "已装 Calico ${CALICO_VERSION}"
    fi
    wait_for 3600 "全部 Machine 就绪、最新" bash -c "$(declare -f stable); NS=${NS} C=${C} WK=${WK}; stable"
    log "从 apply 起用时 $(($(date +%s) - $(cat "${LOGD}/apply.ts")))s"
    machines_line
    k get nodes -o wide
    ;;
  wait-stable)
    wait_for "${1:-3600}" "全部 Machine 就绪、最新" bash -c "$(declare -f stable); NS=${NS} C=${C} WK=${WK}; stable"
    ;;
  upgrade-cp)
    v="$1"
    etcd="${2:-}"
    start="$(date +%s)"
    if [ -z "${etcd}" ]; then
      kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"version\":\"${v}\"}}"
    elif [ "${etcd}" = - ]; then
      kubectl -n "${NS}" patch kcp "${C}-cp" --type json -p "[{\"op\":\"replace\",\"path\":\"/spec/version\",\"value\":\"${v}\"},{\"op\":\"remove\",\"path\":\"/spec/kubeadmConfigSpec/clusterConfiguration/etcd/local/imageTag\"}]"
    else
      kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"version\":\"${v}\",\"kubeadmConfigSpec\":{\"clusterConfiguration\":{\"etcd\":{\"local\":{\"imageTag\":\"${etcd}\"}}}}}}"
    fi
    sleep 20
    wait_for "${TIMEOUT:-5400}" "控制面 rollout 完成（${v} ${etcd}）" bash -c "$(declare -f stable); NS=${NS} C=${C} WK=${WK}; stable"
    log "控制面 rollout 用时 $(($(date +%s) - start))s"
    machines_line
    etcd_versions
    addons
    ;;
  etcd-only)
    start="$(date +%s)"
    kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"kubeadmConfigSpec\":{\"clusterConfiguration\":{\"etcd\":{\"local\":{\"imageTag\":\"$1\"}}}}}}"
    sleep 20
    wait_for "${TIMEOUT:-5400}" "只改 etcd 的控制面 rollout 完成（$1）" bash -c "$(declare -f stable); NS=${NS} C=${C} WK=${WK}; stable"
    log "只改 etcd 的 rollout 用时 $(($(date +%s) - start))s"
    machines_line
    etcd_versions
    ;;
  upgrade-md)
    v="$1"
    start="$(date +%s)"
    bash "${SPIKE}/upgrade/render.sh" mdtemplate "${NS}" "${C}" "${v}" | kubectl apply -f -
    kubectl -n "${NS}" patch md "${C}-md" --type merge -p "{\"spec\":{\"template\":{\"spec\":{\"version\":\"${v}\",\"bootstrap\":{\"configRef\":{\"name\":\"${C}-md-$(echo "${v}" | tr . -)\"}}}}}}"
    sleep 20
    wait_for "${TIMEOUT:-3600}" "工作节点 rollout 完成（${v}）" bash -c "$(declare -f stable); NS=${NS} C=${C} WK=${WK}; stable"
    log "工作节点 rollout 用时 $(($(date +%s) - start))s"
    machines_line
    ;;
  etcd)
    etcd_members
    etcd_versions
    addons
    ;;
  watch)
    if [ "$1" = start ]; then
      nohup bash "${SPIKE}/upgrade/watch.sh" "${R}" >>"${LOGD}/timeline.log" 2>&1 &
      echo $! >"${LOGD}/watch.pid"
      log "watch pid $(cat "${LOGD}/watch.pid")"
    else
      kill "$(cat "${LOGD}/watch.pid")" 2>/dev/null || true
    fi
    ;;
  probe)
    if [ "$1" = start ]; then
      nohup bash -c "
        while true; do
          t=\$(date -u +%FT%T.%3NZ)
          code=\$(curl -sk -m 2 -o /dev/null -w '%{http_code}' https://${VIP}:6443/readyz)
          echo \"\${t} \${code}\"
          sleep 1
        done" >>"${LOGD}/probe-api.log" 2>&1 &
      echo $! >"${LOGD}/probe.pid"
      log "probe pid $(cat "${LOGD}/probe.pid")"
    else
      kill "$(cat "${LOGD}/probe.pid")" 2>/dev/null || true
    fi
    ;;
  state)
    clusterctl describe cluster -n "${NS}" "${C}" --grouping=false 2>&1 | sed 's/[[:space:]]*$//'
    kubectl -n "${NS}" get kcp,md,ms,machines -o wide 2>&1
    kubectl -n "${NS}" get remotemachines.infrastructure.cluster.x-k8s.io,pooledremotemachines.infrastructure.cluster.x-k8s.io 2>&1
    k get nodes -o wide 2>&1 || true
    ;;
  delete)
    start="$(date +%s)"
    kubectl -n "${NS}" delete cluster "${C}" --wait=false
    wait_for 3600 "Cluster 删除完成" bash -c "! kubectl -n ${NS} get cluster ${C}"
    log "删除用时 $(($(date +%s) - start))s"
    ;;
  *) echo "不认识的子命令 ${CMD}" >&2; exit 2 ;;
esac
