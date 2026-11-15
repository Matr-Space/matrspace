#!/usr/bin/env bash
# RFC 0002 §3.1 第 6 点：把 §16 的冒充用例翻译成 OCM（csr 驱动）上的四个用例。
#   A = v02-m1（真实成员集群，用它在成员集群里实际持有的凭据）
#   B = v02-m2（为节省 inotify 不建 kind 集群：照 klusterlet 的做法，用引导令牌提交 CSR 与 ManagedCluster，
#       由管理员 clusteradm accept，得到 B 的真实证书）
# 所有请求在服务器上直连 hub kube-apiserver（与 L4 形态下成员的路径等价）。
source "$(dirname "$0")/env.sh"

HUB_API="https://127.0.0.1:20201"
A=v02-m1; B=v02-m2
D="${STATE_DIR}/isolation"; rm -rf "${D}"; mkdir -p "${D}"
H="${KUBE_DIR}/${HUB}.kubeconfig"

# A 的凭据：成员集群里 hub-kubeconfig-secret 的证书与 bootstrap-hub-kubeconfig 的令牌。
kc "${A}" -n open-cluster-management-agent get secret hub-kubeconfig-secret -o jsonpath='{.data.tls\.crt}' | base64 -d > "${D}/a.crt"
kc "${A}" -n open-cluster-management-agent get secret hub-kubeconfig-secret -o jsonpath='{.data.tls\.key}' | base64 -d > "${D}/a.key"
clusteradm get token --kubeconfig "${H}" 2>/dev/null | sed -n 's/.*--hub-token \([^ ]*\).*/\1/p' | head -1 > "${D}/bootstrap.token"

req() { # 方法 路径 [数据] —— 以 $AUTH 指定的身份
  local m="$1" p="$2" data="${3:-}"
  local args=(-s -o "${D}/last.json" -w '%{http_code}' --cacert "${PKI_DIR}/hub-ca.crt" -X "${m}" "${HUB_API}${p}")
  case "${AUTH}" in
    a) args+=(--cert "${D}/a.crt" --key "${D}/a.key") ;;
    b-old) args+=(--cert "${D}/b-old.crt" --key "${D}/b.key") ;;
    bootstrap) args+=(-H "Authorization: Bearer $(cat "${D}/bootstrap.token")") ;;
  esac
  if [[ -n "${data}" ]]; then
    local ct=application/json; [[ "${m}" == PATCH ]] && ct=application/merge-patch+json
    args+=(-H "Content-Type: ${ct}" -d "${data}")
  fi
  curl "${args[@]}"
}
row() { printf '  %-74s HTTP %s %s\n' "$1" "$2" "$(python3 -c 'import json,sys
try: print(json.load(open(sys.argv[1])).get("reason",""))
except Exception: print("")' "${D}/last.json")"; }

mkcsr() { # 名字 CN 的代理名 → ${D}/<名>.csr.b64
  openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "${D}/$1.key" -out "${D}/$1.csr" \
    -subj "/O=system:open-cluster-management:${B}/O=system:open-cluster-management:managed-clusters/CN=system:open-cluster-management:${B}:$2" 2>/dev/null
  base64 -w0 < "${D}/$1.csr" > "${D}/$1.csr.b64"
}
csr_json() { # 文件名 代理名
  cat <<EOF
{"apiVersion":"certificates.k8s.io/v1","kind":"CertificateSigningRequest",
 "metadata":{"generateName":"${B}-","labels":{"open-cluster-management.io/cluster-name":"${B}","open-cluster-management.io/agent-name":"$2"}},
 "spec":{"request":"$(cat "${D}/$1.csr.b64")","signerName":"kubernetes.io/kube-apiserver-client","expirationSeconds":31536000,
         "usages":["digital signature","key encipherment","client auth"]}}
EOF
}

echo "== 准备 B：照 klusterlet 的做法注册 ${B}（$(date -u +%FT%TZ)）"
mkcsr b fake1
AUTH=bootstrap
row "引导令牌：创建 ManagedCluster ${B}" "$(req POST /apis/cluster.open-cluster-management.io/v1/managedclusters "{\"apiVersion\":\"cluster.open-cluster-management.io/v1\",\"kind\":\"ManagedCluster\",\"metadata\":{\"name\":\"${B}\"},\"spec\":{\"hubAcceptsClient\":false}}")"
row "引导令牌：提交 B 的 CSR" "$(req POST /apis/certificates.k8s.io/v1/certificatesigningrequests "$(csr_json b fake1)")"
clusteradm accept --clusters "${B}" --kubeconfig "${H}" 2>&1 | tail -1 || true
for i in $(seq 1 30); do
  c=$(kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="${B}",open-cluster-management.io/agent-name=fake1 -o jsonpath='{.items[0].status.certificate}')
  [[ -n "${c}" ]] && break; sleep 2
done
echo "${c}" | base64 -d > "${D}/b-old.crt"
echo "  B 的证书：$(openssl x509 -in "${D}/b-old.crt" -noout -subject -issuer -enddate | tr '\n' ' ')"
for i in $(seq 1 30); do kc "${HUB}" get ns "${B}" >/dev/null 2>&1 && break; sleep 2; done
kc "${HUB}" apply -f - >/dev/null <<EOF
apiVersion: work.open-cluster-management.io/v1
kind: ManifestWork
metadata: {name: b-work, namespace: ${B}}
spec: {workload: {manifests: [{apiVersion: v1, kind: ConfigMap, metadata: {name: b-cm, namespace: default}, data: {k: v}}]}}
EOF
sleep 5

echo "== 用例 1：集群 A 的凭据读写 B 的命名空间"
AUTH=a
row "A 证书：列 ${B} 命名空间的 ManifestWork" "$(req GET /apis/work.open-cluster-management.io/v1/namespaces/${B}/manifestworks)"
row "A 证书：读 ManagedCluster ${B}" "$(req GET /apis/cluster.open-cluster-management.io/v1/managedclusters/${B})"
row "A 证书：在 ${B} 命名空间建 ConfigMap" "$(req POST /api/v1/namespaces/${B}/configmaps '{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"x"}}')"
row "A 证书：改 ManagedCluster ${B} 的 status" "$(req PATCH /apis/cluster.open-cluster-management.io/v1/managedclusters/${B}/status '{"status":{"version":{"kubernetes":"v0.0.0"}}}')"
row "A 证书（对照）：列自己命名空间 ${A} 的 ManifestWork" "$(req GET /apis/work.open-cluster-management.io/v1/namespaces/${A}/manifestworks)"
row "A 证书：列全部 ManagedCluster（集群级）" "$(req GET /apis/cluster.open-cluster-management.io/v1/managedclusters)"

echo "== 用例 2：改写 B 的 ManifestWork 状态"
row "A 证书：PATCH ${B}/b-work 的 status" "$(req PATCH /apis/work.open-cluster-management.io/v1/namespaces/${B}/manifestworks/b-work/status '{"status":{"conditions":[{"type":"Applied","status":"True","reason":"Spoofed","message":"x","lastTransitionTime":"2026-11-15T00:00:00Z"}]}}')"
row "A 证书：改 ${B} 命名空间里的 Lease" "$(req PATCH /apis/coordination.k8s.io/v1/namespaces/${B}/leases/managed-cluster-lease '{"spec":{"holderIdentity":"a"}}')"

echo "== 用例 3：以 A 的身份冒充 B 注册"
mkcsr spoof-a spoofa
row "A 证书：提交一份 CN 为 B 的 CSR" "$(req POST /apis/certificates.k8s.io/v1/certificatesigningrequests "$(csr_json spoof-a spoofa)")"
mkcsr spoof-bt spoofbt
AUTH=bootstrap
row "A 持有的引导令牌（所有集群共用）：提交一份 B 的 CSR" "$(req POST /apis/certificates.k8s.io/v1/certificatesigningrequests "$(csr_json spoof-bt spoofbt)")"
row "引导令牌：列全部 ManagedCluster" "$(req GET /apis/cluster.open-cluster-management.io/v1/managedclusters)"
echo "  引导令牌能看到的集群：$(python3 -c 'import json,sys; print([i["metadata"]["name"] for i in json.load(open(sys.argv[1])).get("items",[])])' "${D}/last.json")"
sleep 20
echo "  20 秒后 B 名下的 CSR："
kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="${B}" -o custom-columns=AGENT:.metadata.labels.open-cluster-management\\.io/agent-name,REQUESTOR:.spec.username,COND:.status.conditions[*].type --no-headers | sed 's/^/    /'
echo "  管理员照常执行 clusteradm accept --clusters ${B}："
{ clusteradm accept --clusters "${B}" --kubeconfig "${H}" 2>&1 || true; } | tail -1 | sed 's/^/    /'
sleep 5
kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="${B}" -o custom-columns=AGENT:.metadata.labels.open-cluster-management\\.io/agent-name,REQUESTOR:.spec.username,COND:.status.conditions[*].type --no-headers | sed 's/^/    /'
spoofcert=$(kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="${B}",open-cluster-management.io/agent-name=spoofbt -o jsonpath='{.items[0].status.certificate}')
if [[ -n "${spoofcert}" ]]; then
  echo "${spoofcert}" | base64 -d > "${D}/spoof.crt"
  AUTH=none
  code=$(curl -s -o "${D}/last.json" -w '%{http_code}' --cacert "${PKI_DIR}/hub-ca.crt" --cert "${D}/spoof.crt" --key "${D}/spoof-bt.key" \
    "${HUB_API}/apis/work.open-cluster-management.io/v1/namespaces/${B}/manifestworks")
  row "冒充者拿到的 B 证书：列 ${B} 的 ManifestWork（含下发内容）" "${code}"
fi

echo "== 用例 4：B 删除后同名重建，B 的旧证书"
kc "${HUB}" -n "${B}" delete manifestwork --all --wait=false >/dev/null 2>&1 || true
for w in $(kc "${HUB}" -n "${B}" get manifestwork -o name 2>/dev/null); do kc "${HUB}" -n "${B}" patch "${w}" --type=merge -p '{"metadata":{"finalizers":[]}}' >/dev/null; done
kc "${HUB}" delete managedcluster "${B}" --wait=true --timeout=180s >/dev/null
for i in $(seq 1 60); do kc "${HUB}" get ns "${B}" >/dev/null 2>&1 || break; sleep 3; done
AUTH=b-old
row "删除后：B 旧证书读 ManagedCluster ${B}" "$(req GET /apis/cluster.open-cluster-management.io/v1/managedclusters/${B})"
row "删除后：B 旧证书列 ${B} 的 ManifestWork" "$(req GET /apis/work.open-cluster-management.io/v1/namespaces/${B}/manifestworks)"
kc "${HUB}" apply -f - >/dev/null <<EOF
apiVersion: cluster.open-cluster-management.io/v1
kind: ManagedCluster
metadata: {name: ${B}}
spec: {hubAcceptsClient: true}
EOF
for i in $(seq 1 60); do kc "${HUB}" get ns "${B}" >/dev/null 2>&1 && kc "${HUB}" -n "${B}" get rolebinding -o name 2>/dev/null | grep -q . && break; sleep 3; done
sleep 5
kc "${HUB}" apply -f - >/dev/null <<EOF
apiVersion: work.open-cluster-management.io/v1
kind: ManifestWork
metadata: {name: b-work-new, namespace: ${B}}
spec: {workload: {manifests: [{apiVersion: v1, kind: ConfigMap, metadata: {name: b-cm-new, namespace: default}, data: {secret-ish: "new cluster content"}}]}}
EOF
row "同名重建后：B 旧证书读 ManagedCluster ${B}" "$(req GET /apis/cluster.open-cluster-management.io/v1/managedclusters/${B})"
row "同名重建后：B 旧证书列 ${B} 的 ManifestWork" "$(req GET /apis/work.open-cluster-management.io/v1/namespaces/${B}/manifestworks)"
echo "  旧证书读到的 ManifestWork：$(python3 -c 'import json,sys; print([i["metadata"]["name"] for i in json.load(open(sys.argv[1])).get("items",[])])' "${D}/last.json")"
row "同名重建后：B 旧证书更新 ManagedCluster ${B} 的 status" "$(req PATCH /apis/cluster.open-cluster-management.io/v1/managedclusters/${B}/status '{"status":{"version":{"kubernetes":"v9.9.9"}}}')"

echo "== 清理 B"
kc "${HUB}" -n "${B}" delete manifestwork --all --wait=false >/dev/null 2>&1 || true
for w in $(kc "${HUB}" -n "${B}" get manifestwork -o name 2>/dev/null); do kc "${HUB}" -n "${B}" patch "${w}" --type=merge -p '{"metadata":{"finalizers":[]}}' >/dev/null; done
kc "${HUB}" delete managedcluster "${B}" --wait=false >/dev/null 2>&1 || true
kc "${HUB}" delete csr -l open-cluster-management.io/cluster-name="${B}" >/dev/null 2>&1 || true
