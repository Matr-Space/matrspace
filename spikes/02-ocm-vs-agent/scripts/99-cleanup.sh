#!/usr/bin/env bash
# 清理验证 2 在服务器上建的全部资源：kind 集群、网关替身容器、两个 docker 网络、addon 管理器进程。
source "$(dirname "$0")/env.sh"

if [[ -s "${STATE_DIR}/addon-manager.pid" ]]; then
  kill "$(cat "${STATE_DIR}/addon-manager.pid")" 2>/dev/null || true
  rm -f "${STATE_DIR}/addon-manager.pid"
fi
for c in "${HUB}" "${M1}" "${M2}"; do
  kind get clusters 2>/dev/null | grep -qx "${c}" && kind delete cluster --name "${c}"
done
docker rm -f "${GW_NAME}" >/dev/null 2>&1 || true
docker network rm "${HUB_NET}" "${MEM_NET}" >/dev/null 2>&1 || true
docker image rm spike.local/v02-agent:dev >/dev/null 2>&1 || true
log "剩余：集群 $(kind get clusters 2>/dev/null | grep -c '^v02-' || true) 个，容器 $(docker ps -a --format '{{.Names}}' | grep -c '^v02-' || true) 个，网络 $(docker network ls --format '{{.Name}}' | grep -c '^v02-' || true) 个"
