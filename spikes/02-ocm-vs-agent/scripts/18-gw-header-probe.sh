#!/usr/bin/env bash
# 复核意见 r02-01 之后补做：网关替身以 front-proxy 身份转交时，hub 最终认出的是谁。
# 经网关替身的成员侧地址发 SelfSubjectReview，分别带/不带成员的集群证书，并附上成员自己伪造的
# X-Remote-* 请求头，看伪造的头能否改变身份。用法：18-gw-header-probe.sh <成员集群>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?成员集群}"
MODE="$(cat "${STATE_DIR}/gw-mode")"
GW="https://${GW_MEM_IP}:443"
t="$(mktemp -d "${STATE_DIR}/probe.XXXX")"; trap 'rm -rf "${t}"' EXIT

kc "${CLUSTER}" -n open-cluster-management-agent get secret hub-kubeconfig-secret -o jsonpath='{.data.tls\.crt}' | base64 -d > "${t}/c"
kc "${CLUSTER}" -n open-cluster-management-agent get secret hub-kubeconfig-secret -o jsonpath='{.data.tls\.key}' | base64 -d > "${t}/k"

ssr() { # 说明 curl参数...
  local what="$1"; shift
  local code
  code=$(curl -s -o "${t}/o" -w '%{http_code}' --cacert "${PKI_DIR}/gw-ca.crt" -H 'Content-Type: application/json' \
    -X POST "${GW}/apis/authentication.k8s.io/v1/selfsubjectreviews" \
    -d '{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview"}' "$@")
  printf '  %-58s HTTP %s  %s\n' "${what}" "${code}" "$(python3 -c '
import json,sys,re
try:
  d=json.load(open(sys.argv[1]))
  u=d.get("status",{}).get("userInfo")
  if u is None: print(d.get("message","")[:120]); sys.exit()
  n=re.sub(r":[a-z0-9]{5}$",":<随机>",u.get("username",""))
  print("user="+n, "groups="+",".join(g for g in u.get("groups",[]) if g!="system:authenticated"), "extra="+",".join(sorted((u.get("extra") or {}).keys())))
except Exception as e: print("-")' "${t}/o")"
}

echo "== $(date -u +%FT%TZ) 经网关替身（${MODE}）发 SelfSubjectReview"
ssr "集群证书" --cert "${t}/c" --key "${t}/k"
ssr "集群证书 + 伪造 X-Remote-User/X-Remote-Group" --cert "${t}/c" --key "${t}/k" \
  -H 'X-Remote-User: system:admin' -H 'X-Remote-Group: system:masters'
ssr "集群证书 + 伪造 X-Remote-Extra-V02-Probe" --cert "${t}/c" --key "${t}/k" -H 'X-Remote-Extra-V02-Probe: injected'
ssr "无证书 + 伪造 X-Remote-User/X-Remote-Group" -H 'X-Remote-User: system:admin' -H 'X-Remote-Group: system:masters'
if [[ "${MODE}" == l7gw ]]; then
  ssr "网关替身发的引导令牌" -H "Authorization: Bearer $(cat "${GW_TOKEN_FILE}")"
  hubtok="$(clusteradm get token --kubeconfig "${KUBE_DIR}/${HUB}.kubeconfig" 2>/dev/null | sed -n 's/.*--hub-token \([^ ]*\).*/\1/p' | head -1)"
  ssr "hub 上 ServiceAccount 的引导令牌（网关替身不认）" -H "Authorization: Bearer ${hubtok}"
fi
