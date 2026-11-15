#!/usr/bin/env bash
# 复核意见 r02-01 之后补做：把 hub kube-controller-manager 的 kubernetes.io/kube-apiserver-client
# 签发者改用另一个 CA（02-gw-certs.sh 生成的 apiclient-ca），hub kube-apiserver 的 --client-ca-file 不含它。
# 目的：看 csr 驱动签出的集群证书与 addon 证书能否不再被 hub kube-apiserver 直接接受（第 1 点的“凭据”一项），
# 同时由网关替身（l7gw）按这个 CA 校验后以 front-proxy 身份转交。
# 这改的是 hub 的 Kubernetes 控制面参数，不是 OCM；只在 hub 由平台自己装（kubeadm）时可行。
# 用法：17-hub-signer.sh split
source "$(dirname "$0")/env.sh"
[[ "${1:-}" == split ]] || { echo "用法：17-hub-signer.sh split" >&2; exit 2; }
NODE="${HUB}-control-plane"
MAN=/etc/kubernetes/manifests/kube-controller-manager.yaml

docker cp "${PKI_DIR}/apiclient-ca.crt" "${NODE}:/etc/kubernetes/pki/v02-apiclient-ca.crt"
docker cp "${PKI_DIR}/apiclient-ca.key" "${NODE}:/etc/kubernetes/pki/v02-apiclient-ca.key"

# kube-controller-manager 不允许 --cluster-signing-{cert,key}-file 与按签发者的参数同时出现，
# 所以去掉前两项，四个签发者逐一指定：只有 kube-apiserver-client 换成另一个 CA。
if docker exec "${NODE}" grep -q -- "--cluster-signing-kube-apiserver-client-cert-file" "${MAN}"; then
  log "kube-controller-manager 已按另配的签发者运行，不再改写"
else
docker exec "${NODE}" cat "${MAN}" > "${STATE_DIR}/kcm.yaml.orig"
python3 - "${STATE_DIR}/kcm.yaml.orig" "${STATE_DIR}/kcm.yaml" <<'PY'
import sys
lines = open(sys.argv[1]).read().splitlines()
out = []
for l in lines:
    s = l.strip()
    if s.startswith("- --cluster-signing-cert-file=") or s.startswith("- --cluster-signing-key-file="):
        continue
    out.append(l)
    if s == "- kube-controller-manager":
        ind = l[: len(l) - len(l.lstrip())]
        ca, key = "/etc/kubernetes/pki/ca.crt", "/etc/kubernetes/pki/ca.key"
        sep_ca, sep_key = "/etc/kubernetes/pki/v02-apiclient-ca.crt", "/etc/kubernetes/pki/v02-apiclient-ca.key"
        for signer, c, k in (("kubelet-serving", ca, key), ("kubelet-client", ca, key),
                             ("legacy-unknown", ca, key), ("kube-apiserver-client", sep_ca, sep_key)):
            out.append(f"{ind}- --cluster-signing-{signer}-cert-file={c}")
            out.append(f"{ind}- --cluster-signing-{signer}-key-file={k}")
open(sys.argv[2], "w").write("\n".join(out) + "\n")
PY
# kind 节点的 /tmp 是 tmpfs，docker cp 写不进去；经标准输入写到 manifests 目录之外，再整份覆盖。
docker exec -i "${NODE}" sh -c 'cat > /etc/kubernetes/v02-kcm.yaml' < "${STATE_DIR}/kcm.yaml"
docker exec "${NODE}" cp /etc/kubernetes/v02-kcm.yaml "${MAN}"
log "已改写 ${MAN}，等 kube-controller-manager 按新参数重启"
fi
for i in $(seq 1 60); do
  if docker exec "${NODE}" sh -c 'ps -eo args | grep -q "[c]luster-signing-kube-apiserver-client-cert-file"'; then
    if kc "${HUB}" -n kube-system get pod "kube-controller-manager-${NODE}" \
         -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null | grep -q True; then break; fi
  fi
  sleep 5
done
docker exec "${NODE}" sh -c 'ps -eo args | grep "[k]ube-controller-manager" | tr " " "\n" | grep cluster-signing'

# 自检：以 kube-apiserver-client 签发者签一张测试证书，看签发者，再直连 hub kube-apiserver。
t="$(mktemp -d "${STATE_DIR}/signer.XXXX")"; trap 'rm -rf "${t}"' EXIT
openssl req -newkey rsa:2048 -nodes -keyout "${t}/k" -out "${t}/r" -subj "/CN=v02-signer-probe/O=v02-probe" 2>/dev/null
kc "${HUB}" delete csr v02-signer-probe --ignore-not-found >/dev/null
kc "${HUB}" apply -f - >/dev/null <<EOF
apiVersion: certificates.k8s.io/v1
kind: CertificateSigningRequest
metadata: {name: v02-signer-probe}
spec:
  request: $(base64 -w0 "${t}/r")
  signerName: kubernetes.io/kube-apiserver-client
  expirationSeconds: 600
  usages: [client auth]
EOF
kc "${HUB}" certificate approve v02-signer-probe >/dev/null
for i in $(seq 1 30); do
  kc "${HUB}" get csr v02-signer-probe -o jsonpath='{.status.certificate}' | base64 -d > "${t}/c" 2>/dev/null
  [[ -s "${t}/c" ]] && break; sleep 2
done
echo "测试证书：$(openssl x509 -in "${t}/c" -noout -subject -issuer | tr '\n' ' ')"
code=$(curl -s -o /dev/null -w '%{http_code}' --cacert "${PKI_DIR}/hub-ca.crt" --cert "${t}/c" --key "${t}/k" \
  -H 'Content-Type: application/json' -X POST https://127.0.0.1:20201/apis/authentication.k8s.io/v1/selfsubjectreviews \
  -d '{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview"}')
echo "测试证书直连 hub kube-apiserver：HTTP ${code}"
kc "${HUB}" delete csr v02-signer-probe >/dev/null
