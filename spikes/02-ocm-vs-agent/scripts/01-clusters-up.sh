#!/usr/bin/env bash
# 建两个隔离的 docker 网络与 kind 集群：v02-hub 在 v02-hubnet，v02-m1 在 v02-memnet。
# WITH_M2=1 时另建 v02-m2（本次验证时服务器的 inotify 实例数已被占满，v02-m2 的 kube-proxy 起不来，没有用它）。
source "$(dirname "$0")/env.sh"

ensure_net() {
  local name="$1" subnet="$2"
  if ! docker network inspect "${name}" >/dev/null 2>&1; then
    log "创建 docker 网络 ${name} ${subnet}"
    docker network create --driver bridge --subnet "${subnet}" \
      -o com.docker.network.bridge.enable_ip_masquerade=true "${name}" >/dev/null
  fi
}
ensure_net "${HUB_NET}" "${HUB_SUBNET}"
ensure_net "${MEM_NET}" "${MEM_SUBNET}"

create() {
  local name="$1" cfg="$2" net="$3"
  if kind get clusters 2>/dev/null | grep -qx "${name}"; then
    log "${name} 已存在"
  else
    log "创建 ${name}（网络 ${net}）"
    KIND_EXPERIMENTAL_DOCKER_NETWORK="${net}" kind create cluster --name "${name}" \
      --config "${SPIKE_DIR}/kind/${cfg}.yaml" --image "${KIND_NODE_IMAGE}" \
      --kubeconfig "${KUBE_DIR}/${name}.kubeconfig" --wait 180s
  fi
  chmod 600 "${KUBE_DIR}/${name}.kubeconfig"
}
create "${HUB}" hub "${HUB_NET}"
create "${M1}" m1 "${MEM_NET}"
[[ "${WITH_M2:-0}" == 1 ]] && create "${M2}" m2 "${MEM_NET}"

for c in "${HUB}" "${M1}" "${M2}"; do
  docker inspect "${c}-control-plane" >/dev/null 2>&1 || continue
  echo "${c}: $(docker inspect -f '{{range $k,$v := .NetworkSettings.Networks}}{{$k}}={{$v.IPAddress}} {{end}}' "${c}-control-plane")"
done
