#!/usr/bin/env bash
# 让成员集群经网关替身加入 hub。用法：06-join.sh <集群> csr|grpc
# hub 地址一律写网关替身的成员侧地址（https://172.31.201.250:443），成员没有别的路可走。
# 信任锚按网关替身的当前形态取：l7 时是网关替身自己的 CA；l4 时是 hub kube-apiserver 与 gRPC 服务的 CA。
source "$(dirname "$0")/env.sh"

CLUSTER="${1:?集群名}"
AUTH="${2:?csr|grpc}"
MODE="$(cat "${STATE_DIR}/gw-mode")"

# 成员集群的 CoreDNS 把网关替身的两个名字解析到它的成员侧地址。
if ! kc "${CLUSTER}" -n kube-system get cm coredns -o jsonpath='{.data.Corefile}' | grep -q "${GRPC_HOST}"; then
  kc "${CLUSTER}" -n kube-system get cm coredns -o jsonpath='{.data.Corefile}' > "${STATE_DIR}/Corefile.${CLUSTER}"
  python3 - "${STATE_DIR}/Corefile.${CLUSTER}" <<PY
import sys
p = sys.argv[1]; s = open(p).read()
s = s.replace("ready\n", "ready\n    hosts {\n       ${GW_MEM_IP} ${GW_NAME} ${GRPC_HOST}\n       fallthrough\n    }\n", 1)
open(p, "w").write(s)
PY
  kc "${CLUSTER}" -n kube-system create cm coredns --from-file=Corefile="${STATE_DIR}/Corefile.${CLUSTER}" \
    --dry-run=client -o yaml | kc "${CLUSTER}" apply -f -
  kc "${CLUSTER}" -n kube-system rollout restart deploy coredns
  kc "${CLUSTER}" -n kube-system rollout status deploy coredns --timeout=120s
fi

# clusteradm get token 给出的引导令牌是 hub 上 ServiceAccount 的 TokenRequest 令牌，有效期 1 小时，每次加入前重取。
clusteradm get token --kubeconfig "${KUBE_DIR}/${HUB}.kubeconfig" 2>/dev/null \
  | sed -n 's/.*--hub-token \([^ ]*\).*/\1/p' | head -1 > "${STATE_DIR}/hub-token"

case "${MODE}" in
  l7|l7fp|l7gw) CA="${PKI_DIR}/gw-ca.crt"; GRPC_CA="${PKI_DIR}/gw-ca.crt" ;;
  l4) CA="${PKI_DIR}/hub-ca.crt"; GRPC_CA="${PKI_DIR}/grpc-ca.crt" ;;
esac

# l7gw：成员拿到的引导令牌是网关替身自己发的，hub 不认（网关替身把它换成引导身份转交）。
TOKEN_FILE="${STATE_DIR}/hub-token"
[[ "${MODE}" == l7gw ]] && TOKEN_FILE="${GW_TOKEN_FILE}"

args=(join --kubeconfig "${KUBE_DIR}/${CLUSTER}.kubeconfig"
  --hub-token "$(cat "${TOKEN_FILE}")"
  --hub-apiserver "https://${GW_MEM_IP}:443" --ca-file "${CA}"
  --cluster-name "${CLUSTER}" --bundle-version "${OCM_VERSION#v}" --wait=false)
if [[ "${AUTH}" == grpc ]]; then
  args+=(--registration-auth grpc --grpc-server "${GRPC_HOST}:443" --grpc-ca-file "${GRPC_CA}")
fi
# SINGLETON=1：klusterlet 的 Singleton 模式（注册与 work 合在一个 klusterlet-agent 里），用来量最小占用。
if [[ "${SINGLETON:-0}" == 1 ]]; then
  args+=(--singleton)
fi
log "${CLUSTER} 以 ${AUTH} 驱动经网关替身（${MODE}）加入"
clusteradm "${args[@]}" 2>&1 | grep -v -- "--hub-token" | tail -5
