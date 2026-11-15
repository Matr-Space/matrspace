#!/usr/bin/env bash
# 把成员集群从 hub 上撤下，回到未注册状态，以便换一种驱动或网关形态重做。用法：09-unjoin.sh <集群>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?集群名}"

kc "${HUB}" -n "${CLUSTER}" delete managedclusteraddon --all --wait=true --timeout=120s 2>/dev/null || true
kc "${HUB}" -n "${CLUSTER}" delete manifestwork --all --wait=false 2>/dev/null || true
clusteradm unjoin --cluster-name "${CLUSTER}" --kubeconfig "${KUBE_DIR}/${CLUSTER}.kubeconfig" 2>&1 | tail -2 || true
kc "${CLUSTER}" delete ns open-cluster-management-agent open-cluster-management-agent-addon --wait=false 2>/dev/null || true
# klusterlet 不在时，hub 上的 ManifestWork 终结器没人摘，这里替它摘掉，免得集群命名空间卡住。
for w in $(kc "${HUB}" -n "${CLUSTER}" get manifestwork -o name 2>/dev/null); do
  kc "${HUB}" -n "${CLUSTER}" patch "${w}" --type=merge -p '{"metadata":{"finalizers":[]}}' >/dev/null || true
done
kc "${HUB}" delete managedcluster "${CLUSTER}" --wait=true --timeout=180s 2>/dev/null || true
kc "${HUB}" delete csr -l open-cluster-management.io/cluster-name="${CLUSTER}" 2>/dev/null || true
for i in $(seq 1 36); do
  kc "${HUB}" get ns "${CLUSTER}" >/dev/null 2>&1 || break
  sleep 5
done
log "${CLUSTER} 已撤下（hub 上集群命名空间：$(kc "${HUB}" get ns "${CLUSTER}" -o name 2>/dev/null || echo 已删除)）"
