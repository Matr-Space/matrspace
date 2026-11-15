#!/usr/bin/env bash
# 启动（或切换）网关替身 v02-gw。用法：03-gw.sh l7|l4
#   l7：在 443 上终结 TLS 的反向代理（判定第 1、2 点所用的形态）
#   l4：按 SNI 四层直通（对照组）
# 容器同时接在 v02-hubnet 与 v02-memnet 上，只监听容器内的 443，不发布任何宿主机端口。
source "$(dirname "$0")/env.sh"

MODE="${1:?用法：03-gw.sh l7|l4}"
HUB_IP="$(node_ip "${HUB}" "${HUB_NET}")"
GW_STATE="${STATE_DIR}/gw"
mkdir -p "${GW_STATE}"

grpc_location=""
if [[ -s "${PKI_DIR}/grpc-ca.crt" ]]; then
  grpc_location=$(cat <<EOF
    location /io.cloudevents.v1.CloudEventService/ {
      grpc_pass grpcs://hub_grpc;
      grpc_ssl_trusted_certificate /etc/gw/grpc-ca.crt;
      grpc_ssl_verify on;
      grpc_ssl_name ${GRPC_HOST};
      grpc_ssl_server_name on;
      grpc_read_timeout 3600s;
      grpc_send_timeout 3600s;
    }
EOF
)
fi

case "${MODE}" in
  l7) tmpl="${SPIKE_DIR}/gw/nginx-l7.conf.tmpl" ;;
  l4) tmpl="${SPIKE_DIR}/gw/nginx-l4.conf.tmpl" ;;
  *) echo "未知形态 ${MODE}" >&2; exit 2 ;;
esac

python3 - "${tmpl}" "${GW_STATE}/nginx.conf" <<PY
import sys
s = open(sys.argv[1]).read()
s = (s.replace("@HUB_IP@", "${HUB_IP}")
      .replace("@GRPC_NODEPORT@", "${GRPC_NODEPORT}")
      .replace("@GRPC_HOST@", "${GRPC_HOST}")
      .replace("@GRPC_LOCATION@", """${grpc_location}"""))
open(sys.argv[2], "w").write(s)
PY

docker rm -f "${GW_NAME}" >/dev/null 2>&1 || true
docker create --name "${GW_NAME}" --network "${HUB_NET}" --ip "${GW_HUB_IP}" \
  -v "${GW_STATE}/nginx.conf:/etc/nginx/nginx.conf:ro" -v "${PKI_DIR}:/etc/gw:ro" \
  "${GW_IMAGE}" >/dev/null
docker network connect --ip "${GW_MEM_IP}" "${MEM_NET}" "${GW_NAME}"
docker start "${GW_NAME}" >/dev/null
sleep 1
docker exec "${GW_NAME}" nginx -t 2>&1 | tail -1
echo "${MODE}" > "${STATE_DIR}/gw-mode"
log "网关替身 ${GW_NAME} 已按 ${MODE} 形态启动（hub 上游 ${HUB_IP}）"
