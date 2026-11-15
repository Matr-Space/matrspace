#!/usr/bin/env bash
# RFC 0002 §3.1 第 1 点的“凭据”一项：成员集群持有的每一份 hub 凭据由谁签发、hub kube-apiserver 是否直接接受。
# 做法：从成员集群里取出 OCM 存放的凭据（Secret），在服务器上绕过网关替身、直连 hub kube-apiserver，
# 发一个 SelfSubjectReview；返回 201 并给出用户名即“被直接接受”，401 即不接受。
# 用法：08-creds.sh <成员集群>
source "$(dirname "$0")/env.sh"

CLUSTER="${1:?成员集群}"
HUB_API="https://127.0.0.1:20201"
tmp="$(mktemp -d "${STATE_DIR}/creds.XXXX")"
trap 'rm -rf "${tmp}"' EXIT

ssr() { # $@: curl 认证参数
  curl -s -o "${tmp}/out.json" -w '%{http_code}' --cacert "${PKI_DIR}/hub-ca.crt" \
    -H 'Content-Type: application/json' -X POST "${HUB_API}/apis/authentication.k8s.io/v1/selfsubjectreviews" \
    -d '{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview"}' "$@"
}
user_of() { python3 -c 'import json,sys
try:
  d=json.load(open(sys.argv[1])); u=d.get("status",{}).get("userInfo",{}); print(u.get("username","-"), u.get("groups",[]))
except Exception: print("-")' "${tmp}/out.json"; }

check_secret() { # ns name
  local ns="$1" name="$2" d="${tmp}/${1}_${2}"
  mkdir -p "${d}"
  kc "${CLUSTER}" -n "${ns}" get secret "${name}" -o json > "${d}/s.json" 2>/dev/null || { echo "  ${ns}/${name}: 不存在"; return; }
  python3 - "${d}" <<'PY'
import base64, json, os, sys, yaml
d = sys.argv[1]; s = json.load(open(os.path.join(d, "s.json")))
for k, v in (s.get("data") or {}).items():
    open(os.path.join(d, k), "wb").write(base64.b64decode(v))
# kubeconfig 里内嵌的令牌
for k in ("kubeconfig",):
    p = os.path.join(d, k)
    if os.path.exists(p):
        kc = yaml.safe_load(open(p))
        for u in kc.get("users", []):
            t = (u.get("user") or {}).get("token")
            if t: open(os.path.join(d, "kubeconfig-token"), "w").write(t)
        for c in kc.get("clusters", []):
            open(os.path.join(d, "server"), "w").write(c["cluster"]["server"])
# gRPC 配置里的令牌与地址
p = os.path.join(d, "config.yaml")
if os.path.exists(p):
    g = yaml.safe_load(open(p)) or {}
    if g.get("token"): open(os.path.join(d, "grpc-token"), "w").write(g["token"])
    open(os.path.join(d, "grpc-url"), "w").write(str(g.get("url", "")))
PY
  echo "  ${ns}/${name}：键 $(ls "${d}" | grep -v s.json | tr '\n' ' ')"
  [[ -f "${d}/server" ]] && echo "    kubeconfig 指向：$(cat "${d}/server")"
  [[ -f "${d}/grpc-url" ]] && echo "    gRPC 配置指向：$(cat "${d}/grpc-url")"
  if [[ -f "${d}/tls.crt" ]]; then
    echo "    证书：$(openssl x509 -in "${d}/tls.crt" -noout -subject -issuer -enddate | tr '\n' ' ')"
    echo "    直连 hub apiserver（客户端证书）：HTTP $(ssr --cert "${d}/tls.crt" --key "${d}/tls.key")，用户 $(user_of)"
  fi
  for t in token kubeconfig-token grpc-token; do
    [[ -f "${d}/${t}" ]] || continue
    echo "    直连 hub apiserver（${t}）：HTTP $(ssr -H "Authorization: Bearer $(cat "${d}/${t}")")，用户 $(user_of)"
  done
}

echo "== ${CLUSTER} 持有的 hub 凭据（$(date -u +%FT%TZ)）"
echo "  hub kube-apiserver 的客户端 CA：$(openssl x509 -in "${PKI_DIR}/hub-ca.crt" -noout -subject)"
echo "  OCM gRPC 服务的 CA：$(openssl x509 -in "${PKI_DIR}/grpc-ca.crt" -noout -subject 2>/dev/null)"
for s in bootstrap-hub-kubeconfig hub-kubeconfig-secret; do
  check_secret open-cluster-management-agent "${s}"
done
for s in $(kc "${CLUSTER}" -n open-cluster-management-agent-addon get secret -o name 2>/dev/null | sed 's#secret/##' | grep hub-kubeconfig); do
  check_secret open-cluster-management-agent-addon "${s}"
done
