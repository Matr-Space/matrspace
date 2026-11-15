#!/usr/bin/env bash
# 从成员集群节点（Pod 出站经节点 SNAT，路由相同）探测能到达 hub 一侧的哪些端点。
# 期望：只有网关替身的 443 可达；hub 节点与 hub 的 kube-apiserver 一律不可达。
source "$(dirname "$0")/env.sh"

HUB_IP="$(node_ip "${HUB}" "${HUB_NET}")"
MEM_GW="$(docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' "${MEM_NET}")"
targets=(
  "${GW_MEM_IP}:443"   "${GW_MEM_IP}:6443" "${GW_MEM_IP}:80" "${GW_MEM_IP}:8090" "${GW_MEM_IP}:8091" "${GW_MEM_IP}:${GRPC_NODEPORT}"
  "${GW_HUB_IP}:443"
  "${HUB_IP}:6443"     "${HUB_IP}:${GRPC_NODEPORT}" "${HUB_IP}:10250"
  "${MEM_GW}:20201"    "${MEM_GW}:6443"
)
for m in "${M1}" "${M2}"; do
  docker inspect "${m}-control-plane" >/dev/null 2>&1 || continue
  echo "== 从 ${m} 节点探测（hub 节点 ${HUB_IP}，成员网关 ${MEM_GW}）"
  for t in "${targets[@]}"; do
    h="${t%:*}"; p="${t#*:}"
    if docker exec "${m}-control-plane" timeout 3 bash -c "exec 3<>/dev/tcp/${h}/${p}" 2>/dev/null; then
      r="可达"
    else
      r="不可达"
    fi
    printf '  %-22s %s\n' "${t}" "${r}"
  done
done
