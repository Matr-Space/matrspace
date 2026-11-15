#!/usr/bin/env bash
# 往成员集群灌入 §10.1 的基准规模对象（见 tools/gen-baseline.py）。用法：12-load-baseline.sh <集群>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?集群名}"
OUT="${STATE_DIR}/baseline"

python3 "${SPIKE_DIR}/tools/gen-baseline.py" "${OUT}"
start=$(date +%s)
for f in "${OUT}"/*.json; do
  n=$(kc "${CLUSTER}" create -f "${f}" -o name 2>&1 | grep -c "AlreadyExists\|rror" || true)
  echo "$(basename "${f}")：报错 ${n} 行"
done
log "灌入用时 $(( $(date +%s) - start )) 秒"
total=0
for r in pods nodes configmaps services serviceaccounts deployments.apps replicasets.apps statefulsets.apps jobs.batch cronjobs.batch \
         networkpolicies.networking.k8s.io ingresses.networking.k8s.io roles.rbac.authorization.k8s.io rolebindings.rbac.authorization.k8s.io \
         persistentvolumeclaims horizontalpodautoscalers.autoscaling poddisruptionbudgets.policy namespaces; do
  n=$(kc "${CLUSTER}" get "${r}" -A --no-headers 2>/dev/null | wc -l)
  total=$((total + n)); printf '  %-48s %6d\n' "${r}" "${n}"
done
echo "  合计 ${total}"
