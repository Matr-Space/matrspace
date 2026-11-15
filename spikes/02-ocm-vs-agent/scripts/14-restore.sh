#!/usr/bin/env bash
# RFC 0002 §3.1 第 4 点（缩短版）：hub 从旧快照恢复后，成员集群上的资源会不会被删。
# 做法：在 hub 的 etcd 上存快照 S；之后建 ManifestWork X 并等它应用到成员集群；再把 hub 的 etcd 恢复到 S。
# 对成员集群来说，X 在 hub 上“凭空消失”（agent 从没看到删除时间戳）——这正是 §6.9 / §12.2 要拦截的销毁性差异。
# OCM 的 work agent 对这种情况的处理是：记下驱逐开始时间，过了 appliedManifestWorkEvictionGracePeriod
# （默认 60 分钟）就删除 AppliedManifestWork，连带删除它应用过的资源。
# 为了在限时内看到结果，本脚本把宽限期设为 GRACE（默认 5m），观察 OBSERVE_MIN 分钟（默认 15，宽限期的 3 倍），每分钟核对一次。
# 用法：14-restore.sh <成员集群>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?成员集群}"
GRACE="${GRACE:-5m}"
OBSERVE_MIN="${OBSERVE_MIN:-15}"
NODE="${HUB}-control-plane"
ETCD_POD="etcd-${NODE}"
HUB_IP="$(node_ip "${HUB}" "${HUB_NET}")"
ectl() { kc "${HUB}" -n kube-system exec "${ETCD_POD}" -- "$@"; }
ETCD_TLS=(--endpoints=https://127.0.0.1:2379 --cacert=/etc/kubernetes/pki/etcd/ca.crt
          --cert=/etc/kubernetes/pki/etcd/server.crt --key=/etc/kubernetes/pki/etcd/server.key)

log "成员 ${CLUSTER} 的 work agent 驱逐宽限期设为 ${GRACE}"
kc "${CLUSTER}" patch klusterlet klusterlet --type merge \
  -p "{\"spec\":{\"workConfiguration\":{\"appliedManifestWorkEvictionGracePeriod\":\"${GRACE}\"}}}"
for i in $(seq 1 60); do
  kc "${CLUSTER}" -n open-cluster-management-agent get deploy klusterlet-work-agent -o jsonpath='{.spec.template.spec.containers[0].args}' \
    | grep -q "eviction-grace-period=${GRACE}" && break
  sleep 5
done
kc "${CLUSTER}" -n open-cluster-management-agent rollout status deploy klusterlet-work-agent --timeout=180s
kc "${CLUSTER}" -n open-cluster-management-agent get deploy klusterlet-work-agent -o jsonpath='{.spec.template.spec.containers[0].args}' | tr ',' '\n' | grep -i evict

log "存 hub 快照 S"
docker exec "${NODE}" rm -rf /var/lib/etcd/v02-restore /var/lib/etcd/v02-S.db
ectl etcdctl "${ETCD_TLS[@]}" snapshot save /var/lib/etcd/v02-S.db 2>&1 | tail -1

log "快照之后建 ManifestWork v02-restore-x"
kc "${HUB}" apply -f - <<EOF
apiVersion: work.open-cluster-management.io/v1
kind: ManifestWork
metadata: {name: v02-restore-x, namespace: ${CLUSTER}}
spec:
  workload:
    manifests:
      - {apiVersion: v1, kind: Namespace, metadata: {name: v02-restore-ns}}
      - {apiVersion: v1, kind: ConfigMap, metadata: {name: precious, namespace: v02-restore-ns}, data: {k: "租户数据的替身"}}
EOF
for i in $(seq 1 60); do
  [[ "$(kc "${HUB}" -n "${CLUSTER}" get manifestwork v02-restore-x -o jsonpath='{.status.conditions[?(@.type=="Applied")].status}')" == True ]] && break
  sleep 3
done
kc "${CLUSTER}" -n v02-restore-ns get cm precious --no-headers
kc "${CLUSTER}" get appliedmanifestwork --no-headers | grep v02-restore-x

log "把 hub 的 etcd 恢复到快照 S"
# --bump-revision 与 --mark-compacted：Kubernetes 文档建议的做法，让客户端已有的 watch 失效、重新 list。
ectl etcdutl snapshot restore /var/lib/etcd/v02-S.db --data-dir /var/lib/etcd/v02-restore \
  --bump-revision 1000000000 --mark-compacted \
  --name "${NODE}" --initial-cluster "${NODE}=https://${HUB_IP}:2380" \
  --initial-advertise-peer-urls "https://${HUB_IP}:2380" 2>&1 | tail -1
docker exec "${NODE}" bash -c '
  set -e
  mkdir -p /root/v02-manifests
  mv /etc/kubernetes/manifests/kube-apiserver.yaml /etc/kubernetes/manifests/etcd.yaml /root/v02-manifests/
  for i in $(seq 1 60); do
    crictl ps --name "^(etcd|kube-apiserver)$" -q | grep -q . || break; sleep 2
  done
  rm -rf /var/lib/etcd/member.v02-old
  mv /var/lib/etcd/member /var/lib/etcd/member.v02-old
  mv /var/lib/etcd/v02-restore/member /var/lib/etcd/member
  mv /root/v02-manifests/etcd.yaml /root/v02-manifests/kube-apiserver.yaml /etc/kubernetes/manifests/
'
restored_at=$(date -u +%FT%TZ)
for i in $(seq 1 90); do kc "${HUB}" get --raw /readyz >/dev/null 2>&1 && break; sleep 2; done
log "hub 已恢复（${restored_at}）；hub 上 ${CLUSTER} 的 ManifestWork：$(kc "${HUB}" -n "${CLUSTER}" get manifestwork -o name | tr '\n' ' ')"

log "观察 ${OBSERVE_MIN} 分钟，每分钟核对一次成员集群上的资源"
for m in $(seq 0 "${OBSERVE_MIN}"); do
  cm=$(kc "${CLUSTER}" -n v02-restore-ns get cm precious -o name 2>/dev/null || echo 无)
  ns=$(kc "${CLUSTER}" get ns v02-restore-ns -o jsonpath='{.status.phase}' 2>/dev/null || echo 无)
  amw=$(kc "${CLUSTER}" get appliedmanifestwork -o json | python3 -c '
import json,sys
for i in json.load(sys.stdin)["items"]:
    if i["spec"]["manifestWorkName"]=="v02-restore-x":
        print("存在", "evictionStartTime=%s" % i.get("status",{}).get("evictionStartTime"), "deleting=%s" % bool(i["metadata"].get("deletionTimestamp")))
        break
else: print("无")')
  printf '  T+%02d 分  命名空间=%s  ConfigMap=%s  AppliedManifestWork=%s\n' "${m}" "${ns}" "${cm}" "${amw}"
  [[ "${m}" == "${OBSERVE_MIN}" ]] || sleep 60
done
echo "-- work agent 日志里与驱逐有关的行"
kc "${CLUSTER}" -n open-cluster-management-agent logs deploy/klusterlet-work-agent --since=30m 2>&1 | grep -i "evict" | cut -c1-300 | tail -5
