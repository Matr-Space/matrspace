#!/usr/bin/env bash
# 启动 hub 侧 addon 管理器（宿主机进程），为成员集群启用 v02-agent 与 v02-agent-reg 两个 addon，
# 再经 ManifestWork 下发一个平台自有 CRD 的实例（TenantContent），用状态反馈规则读回 agent 写的状态。
# 用法：10-addon-run.sh <集群> <结果日志>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?集群名}"
OUT="${2:?结果日志}"

PIDFILE="${STATE_DIR}/addon-manager.pid"
if [[ "${RESTART_MANAGER:-0}" == 1 && -s "${PIDFILE}" ]]; then
  kill "$(cat "${PIDFILE}")" 2>/dev/null || true
  rm -f "${PIDFILE}"
  sleep 2
fi
if [[ ! -s "${PIDFILE}" ]] || ! kill -0 "$(cat "${PIDFILE}")" 2>/dev/null; then
  nohup "${SPIKE_DIR}/addon/bin/manager" --kubeconfig "${KUBE_DIR}/${HUB}.kubeconfig" -v=2 \
    >> "${LOG_DIR}/addon-manager.log" 2>&1 &
  echo $! > "${PIDFILE}"
  sleep 3
fi

for a in v02-agent v02-agent-reg; do
  kc "${HUB}" apply -f - >/dev/null <<EOF
apiVersion: addon.open-cluster-management.io/v1alpha1
kind: ClusterManagementAddOn
metadata:
  name: ${a}
spec:
  addOnMeta: {displayName: ${a}}
  installStrategy: {type: Manual}
---
apiVersion: addon.open-cluster-management.io/v1alpha1
kind: ManagedClusterAddOn
metadata:
  name: ${a}
  namespace: ${CLUSTER}
spec:
  installNamespace: open-cluster-management-agent-addon
EOF
done

digest="sha256:$(date +%s | sha256sum | cut -c1-16)"
kc "${HUB}" apply -f - >/dev/null <<EOF
apiVersion: work.open-cluster-management.io/v1
kind: ManifestWork
metadata:
  name: v02-tenant-content
  namespace: ${CLUSTER}
spec:
  workload:
    manifests:
      - apiVersion: spike.v02.local/v1alpha1
        kind: TenantContent
        metadata: {name: tenants, namespace: open-cluster-management-agent-addon}
        spec:
          digest: "${digest}"
          namespaces: [v02-env-a, v02-env-b]
  manifestConfigs:
    - resourceIdentifier: {group: spike.v02.local, resource: tenantcontents, name: tenants, namespace: open-cluster-management-agent-addon}
      feedbackRules:
        - type: JSONPaths
          jsonPaths:
            - {name: phase, path: .status.phase}
            - {name: observedDigest, path: .status.observedDigest}
EOF

log "等两个 addon 可用、ManifestWork 回报状态（最多 5 分钟）"
for i in $(seq 1 60); do
  fb=$(kc "${HUB}" -n "${CLUSTER}" get manifestwork v02-tenant-content \
    -o jsonpath='{.status.resourceStatus.manifests[0].statusFeedback.values[?(@.name=="observedDigest")].fieldValue.string}' 2>/dev/null || true)
  a1=$(kc "${HUB}" -n "${CLUSTER}" get managedclusteraddon v02-agent -o jsonpath='{.status.conditions[?(@.type=="Available")].status}' 2>/dev/null || true)
  a2=$(kc "${HUB}" -n "${CLUSTER}" get managedclusteraddon v02-agent-reg -o jsonpath='{.status.conditions[?(@.type=="Available")].status}' 2>/dev/null || true)
  [[ "${fb}" == "${digest}" && "${a1}" == True && "${a2}" == True ]] && break
  sleep 5
done

{
  echo "== $(date -u +%FT%TZ) ${CLUSTER}：网关替身形态 $(cat "${STATE_DIR}/gw-mode")"
  echo "-- ManagedCluster"
  kc "${HUB}" get managedcluster "${CLUSTER}" -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}{"\n"}{end}'
  for a in v02-agent v02-agent-reg; do
    echo "-- ManagedClusterAddOn ${a}"
    kc "${HUB}" -n "${CLUSTER}" get managedclusteraddon "${a}" -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}' | cut -c1-220
  done
  echo "-- ManifestWork v02-tenant-content（下发的摘要 ${digest}）"
  kc "${HUB}" -n "${CLUSTER}" get manifestwork v02-tenant-content -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}{"\n"}{end}'
  echo "状态反馈：$(kc "${HUB}" -n "${CLUSTER}" get manifestwork v02-tenant-content -o jsonpath='{.status.resourceStatus.manifests[0].statusFeedback.values}')"
  echo "-- 成员集群里的命名空间（TenantContent 列出的）"
  kc "${CLUSTER}" get ns v02-env-a v02-env-b --no-headers 2>&1
  echo "-- v02-agent-reg 的 hub 心跳"
  kc "${CLUSTER}" -n open-cluster-management-agent-addon logs deploy/v02-agent-reg --tail=200 2>&1 | grep -oE "hub 心跳(成功|失败).*" | sed -E 's/[0-9]{2}:[0-9]{2}:[0-9]{2}//' | sort | uniq -c | cut -c1-260
  echo "hub 上的心跳对象：$(kc "${HUB}" -n "${CLUSTER}" get cm v02-agent-reg-heartbeat -o jsonpath='{.data.at}' 2>&1)"
} | tee -a "${OUT}"
