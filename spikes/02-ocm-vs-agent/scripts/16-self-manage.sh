#!/usr/bin/env bash
# RFC 0002 §3.1 第 5 点：单集群模式下按 OCM 的方式要多出哪些进程。
# 做法：hub 只有自己一个集群时，OCM 的做法是把 hub 自己也注册为一个 ManagedCluster（自管理），
# 即在 hub 上再装一套 klusterlet。这里实际装上、等它可用，列出 hub 上 OCM 的全部 Pod，再撤掉。
# 用法：16-self-manage.sh
source "$(dirname "$0")/env.sh"
SELF=v02-local
H="${KUBE_DIR}/${HUB}.kubeconfig"

token=$(clusteradm get token --kubeconfig "${H}" 2>/dev/null | sed -n 's/.*--hub-token \([^ ]*\).*/\1/p' | head -1)
apiserver=$(kc "${HUB}" config view --minify -o jsonpath='{.clusters[0].cluster.server}')
log "把 hub 自己注册为 ${SELF}（集群内地址，csr 驱动）"
clusteradm join --kubeconfig "${H}" --hub-token "${token}" --hub-apiserver "${apiserver}" \
  --force-internal-endpoint-lookup --cluster-name "${SELF}" --bundle-version "${OCM_VERSION#v}" --wait=false 2>&1 \
  | grep -v -- "--hub-token" | tail -2
for i in $(seq 1 60); do
  kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="${SELF}" 2>/dev/null | grep -q Pending && break; sleep 5
done
clusteradm accept --clusters "${SELF}" --kubeconfig "${H}" 2>&1 | tail -1
for i in $(seq 1 60); do
  [[ "$(kc "${HUB}" get managedcluster "${SELF}" -o jsonpath='{.status.conditions[?(@.type=="ManagedClusterConditionAvailable")].status}')" == True ]] && break
  sleep 5
done
kc "${HUB}" get managedcluster "${SELF}"
NSS="open-cluster-management open-cluster-management-hub open-cluster-management-agent"
echo "-- hub 上 OCM 的全部 Deployment（自管理之后）"
for ns in ${NSS}; do kc "${HUB}" -n "${ns}" get deploy --no-headers -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,READY:.status.readyReplicas,IMAGE:.spec.template.spec.containers[0].image; done
FP_NSS="${NSS}" "$(dirname "$0")/11-footprint.sh" "${HUB}" "hub 自管理之后"
log "撤掉自管理"
clusteradm unjoin --cluster-name "${SELF}" --kubeconfig "${H}" 2>&1 | tail -1 || true
kc "${HUB}" delete managedcluster "${SELF}" --wait=false 2>/dev/null || true
