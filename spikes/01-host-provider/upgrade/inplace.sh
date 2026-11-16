#!/usr/bin/env bash
# RFC 0004 §12.4 候选 A：暂停后带外执行 kubeadm upgrade，再对齐版本。在验证服务器上运行。
# 主机 agent 的那一步（KubeadmUpgrade）在原型里由本脚本经 SSH 执行；控制器一侧的步骤只经 Cluster API 公开的字段。
# 用法：inplace.sh <运行标记> <目标版本> [--etcd <imageTag>]
#   --etcd：同时把 KubeadmControlPlane 与集群 kubeadm-config 里的 etcd imageTag 改为新值（钉住 etcd 时用）
#   环境变量 ALIGN=1：另把每台控制面 KubeadmConfig 里按版本写入的特性门控对齐到新版本（改过的 A，见下文第 5 步）
# 控制面有多台时按清单顺序：第一台 kubeadm upgrade apply，其余 kubeadm upgrade node（RFC 0004 §17.4 的 hub 流程）。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

R="$1"
V="$2"
shift 2
ETCD=""
if [ "${1:-}" = --etcd ]; then ETCD="$2"; fi
NS="v01-${R}"
C="wl-${R}"
. "${SPIKE}/upgrade/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
mkdir -p "${LOGD}"
exec > >(tee -a "${LOGD}/inplace.log") 2>&1
log "==== inplace ${R} → ${V} ${ETCD:+etcd=${ETCD}}"
WK="${V01}/kubeconfig-${C}"
k() { KUBECONFIG="${WK}" kubectl "$@"; }
cp_ips() { echo "${cp}" | tr ',' '\n' | cut -d= -f2; }

snapshot_state() {
  local tag="$1"
  {
    echo "## ${tag} $(date -u +%FT%TZ)"
    kubectl -n "${NS}" get machines -o custom-columns=NAME:.metadata.name,UID:.metadata.uid,VERSION:.spec.version,PHASE:.status.phase,NODE:.status.nodeRef.name,UPTODATE:'.status.conditions[?(@.type=="UpToDate")].status',READY:'.status.conditions[?(@.type=="Ready")].status'
    kubectl -n "${NS}" get kcp "${C}-cp" -o jsonpath='{"KCP version="}{.spec.version}{" replicas="}{.status.replicas}{" upToDate="}{.status.upToDateReplicas}{" available="}{.status.availableReplicas}{" generation="}{.metadata.generation}{" observed="}{.status.observedGeneration}{"\n"}'
    kubectl -n "${NS}" get kcp "${C}-cp" -o jsonpath='{range .status.conditions[*]}{"  "}{.type}{"="}{.status}{" "}{.reason}{" "}{.message}{"\n"}{end}'
    kubectl -n "${NS}" get kubeadmconfigs -o custom-columns=NAME:.metadata.name,UID:.metadata.uid,ETCD:.spec.clusterConfiguration.etcd.local.imageTag,FEATUREGATES:.spec.clusterConfiguration.featureGates
    k get nodes -o custom-columns=NAME:.metadata.name,UID:.metadata.uid,KUBELET:.status.nodeInfo.kubeletVersion,READY:'.status.conditions[?(@.type=="Ready")].status'
    k -n kube-system get ds kube-proxy -o jsonpath='{"kube-proxy image="}{.spec.template.spec.containers[0].image}{" generation="}{.metadata.generation}{"\n"}'
    k -n kube-system get deploy coredns -o jsonpath='{"coredns image="}{.spec.template.spec.containers[0].image}{" generation="}{.metadata.generation}{"\n"}'
    k -n kube-system get cm kubeadm-config -o jsonpath='{.metadata.resourceVersion}{"\n"}{.data.ClusterConfiguration}' | grep -E '^[0-9]+$|kubernetesVersion|imageTag|imageRepository|controlPlaneEndpoint'
    k -n kube-system get pods -l tier=control-plane -o custom-columns=NAME:.metadata.name,IMAGE:.spec.containers[0].image
    k -n v01-app get pods -o custom-columns=NAME:.metadata.name,UID:.metadata.uid,NODE:.spec.nodeName,RESTARTS:.status.containerStatuses[0].restartCount 2>/dev/null || true
    k -n default get cm v01-marker -o jsonpath='{"marker="}{.data.v}{" rv="}{.metadata.resourceVersion}{"\n"}' 2>/dev/null || true
    kubectl -n "${NS}" get mhc -o custom-columns=NAME:.metadata.name,EXPECTED:.status.expectedMachines,HEALTHY:.status.currentHealthy,REMEDIATIONS:.status.remediationsAllowed 2>/dev/null || true
  } >>"${LOGD}/inplace-state.log" 2>&1
}

start="$(date +%s)"
k -n default create cm v01-marker --from-literal=v="before-${V}-$(date +%s)" --dry-run=client -o yaml | k apply -f - >/dev/null
snapshot_state "before ${V}"

# 1. 升级前快照（etcd 数据目录是 hostPath，快照留在第一台控制面主机上）
first="$(cp_ips | head -n 1)"
vmssh "${first}" "sudo sh -c 'export PATH=/usr/local/bin:\$PATH; c=\$(crictl ps --name etcd -q | head -n 1); crictl exec \$c etcdctl --endpoints=https://127.0.0.1:2379 --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt --key=/etc/kubernetes/pki/etcd/server.key snapshot save /var/lib/etcd/v01-pre-${V}.db >/dev/null && ls -la /var/lib/etcd/v01-pre-${V}.db'"

# 2. 暂停：Cluster.spec.paused，Machine 打 skip-remediation
kubectl -n "${NS}" patch cluster "${C}" --type merge -p '{"spec":{"paused":true}}'
for m in $(kubectl -n "${NS}" get machines -l cluster.x-k8s.io/control-plane -o name); do
  kubectl -n "${NS}" annotate "${m}" cluster.x-k8s.io/skip-remediation="" --overwrite
done
log "已暂停 $(($(date +%s) - start))s"

# 3. 带外执行：kubeadm 先换，upgrade apply / upgrade node，再换 kubelet 并重启
i=0
for ip in $(cp_ips); do
  i=$((i + 1))
  if [ "${i}" = 1 ]; then
    if [ -n "${ETCD}" ]; then
      # 钉住 etcd 时，kubeadm upgrade apply 读集群 kubeadm-config 的 imageTag：先在那里改为新值
      k -n kube-system get cm kubeadm-config -o json |
        python3 -c 'import json,sys,re; d=json.load(sys.stdin); cc=d["data"]["ClusterConfiguration"]; n=re.sub(r"(etcd:\n  local:\n(?:    .*\n)*?    imageTag: )\S+", r"\g<1>'"${ETCD}"'", cc, count=1); assert n!=cc, "etcd imageTag not found"; d["data"]["ClusterConfiguration"]=n; print(json.dumps(d))' |
        k replace -f - >/dev/null
    fi
    sub="apply ${V} -y"
  else
    sub="node"
  fi
  t0="$(date +%s)"
  vmssh "${ip}" "sudo sh -c 'export PATH=/usr/local/sbin:/usr/local/bin:\$PATH
    ln -sfn /opt/v01/k8s/${V}/kubeadm /usr/bin/kubeadm
    kubeadm upgrade ${sub} >/var/log/v01-kubeadm-upgrade-${V}.log 2>&1; rc=\$?
    tail -n 25 /var/log/v01-kubeadm-upgrade-${V}.log
    [ \$rc = 0 ] || exit \$rc
    v01-use-k8s ${V} && systemctl daemon-reload && systemctl restart kubelet'"
  log "主机 ${ip}：kubeadm upgrade ${sub%% *} 与 kubelet 重启用时 $(($(date +%s) - t0))s"
  wait_for 600 "${ip} 节点 Ready 且 kubelet 为 ${V}" bash -c "KUBECONFIG=${WK} kubectl get nodes -o jsonpath='{range .items[*]}{.status.addresses[?(@.type==\"InternalIP\")].address}{\" \"}{.status.nodeInfo.kubeletVersion}{\" \"}{.status.conditions[?(@.type==\"Ready\")].status}{\"\n\"}{end}' | grep -qx '${ip} ${V} True'"
done

# 4. 健康检查
wait_for 300 "控制面端点 /readyz" bash -c "curl -sfk -m 3 https://${VIP}:6443/readyz >/dev/null"
snapshot_state "after kubeadm ${V}, still paused"

# 5. 对齐版本：KubeadmControlPlane 与各控制面 Machine 的 spec.version（钉住 etcd 时另改 KCP 的 imageTag）
if [ -n "${ETCD}" ]; then
  kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"version\":\"${V}\",\"kubeadmConfigSpec\":{\"clusterConfiguration\":{\"etcd\":{\"local\":{\"imageTag\":\"${ETCD}\"}}}}}}"
else
  kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p "{\"spec\":{\"version\":\"${V}\"}}"
fi
for m in $(kubectl -n "${NS}" get machines -l cluster.x-k8s.io/control-plane -o name); do
  kubectl -n "${NS}" patch "${m}" --type merge -p "{\"spec\":{\"version\":\"${V}\"}}"
  if [ -n "${ETCD}" ]; then
    # KubeadmControlPlane 判断 Machine 是否最新时比较 KubeadmConfig 的 clusterConfiguration（含 etcd imageTag，
    # controlplane/kubeadm/pkg/filters.go 的 matchesKubeadmConfig），所以每台的 KubeadmConfig 也要改成同一个值
    kc="$(kubectl -n "${NS}" get "${m}" -o jsonpath='{.spec.bootstrap.configRef.name}')"
    kubectl -n "${NS}" patch kubeadmconfig "${kc}" --type merge -p "{\"spec\":{\"clusterConfiguration\":{\"etcd\":{\"local\":{\"imageTag\":\"${ETCD}\"}}}}}"
  fi
  if [ "${ALIGN:-0}" = 1 ]; then
    # 改过的 A（报告 11.5）：另把 KubeadmControlPlane 按版本写入的特性门控对齐到新版本的样子。
    # v1.14.4 在 1.36 以下的版本里给每台控制面的 KubeadmConfig 写 ControlPlaneKubeletLocalMode: true，1.36 起不写；
    # 这里只照这一处差异手工对齐，不是通用的“期望 KubeadmConfig”计算。
    kc="$(kubectl -n "${NS}" get "${m}" -o jsonpath='{.spec.bootstrap.configRef.name}')"
    minor="$(echo "${V}" | cut -d. -f2)"
    if [ "${minor}" -ge 36 ] && [ -n "$(kubectl -n "${NS}" get kubeadmconfig "${kc}" -o jsonpath='{.spec.clusterConfiguration.featureGates.ControlPlaneKubeletLocalMode}')" ]; then
      kubectl -n "${NS}" patch kubeadmconfig "${kc}" --type json -p '[{"op":"remove","path":"/spec/clusterConfiguration/featureGates/ControlPlaneKubeletLocalMode"}]'
      if [ "$(kubectl -n "${NS}" get kubeadmconfig "${kc}" -o jsonpath='{.spec.clusterConfiguration.featureGates}')" = "{}" ]; then
        kubectl -n "${NS}" patch kubeadmconfig "${kc}" --type json -p '[{"op":"remove","path":"/spec/clusterConfiguration/featureGates"}]'
      fi
      log "${kc}：已去掉 ControlPlaneKubeletLocalMode 特性门控"
    fi
  fi
done

# 6. 解除暂停，去掉 skip-remediation，观察 3 分钟
kubectl -n "${NS}" patch cluster "${C}" --type merge -p '{"spec":{"paused":false}}'
for m in $(kubectl -n "${NS}" get machines -l cluster.x-k8s.io/control-plane -o name); do
  kubectl -n "${NS}" annotate "${m}" cluster.x-k8s.io/skip-remediation-
done
log "已解除暂停，带外部分合计 $(($(date +%s) - start))s"
sleep 180
snapshot_state "180s after unpause ${V}"
log "==== inplace ${R} → ${V} 结束，合计 $(($(date +%s) - start))s"
