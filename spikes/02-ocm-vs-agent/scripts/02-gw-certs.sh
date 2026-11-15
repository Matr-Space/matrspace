#!/usr/bin/env bash
# 网关替身自己的 CA 与服务端证书（模拟网关在 443 上终结 TLS 时出示的证书）。
# 另导出 hub kube-apiserver 的 CA，供网关替身校验上游。
source "$(dirname "$0")/env.sh"

cd "${PKI_DIR}"
if [[ ! -f gw-ca.crt ]]; then
  log "生成网关替身 CA 与服务端证书"
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 \
    -keyout gw-ca.key -out gw-ca.crt -subj "/CN=v02-gw-ca" 2>/dev/null
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
    -keyout gw.key -out gw.csr -subj "/CN=v02-gw" 2>/dev/null
  cat > gw.ext <<EOF
subjectAltName = DNS:${GW_NAME}, DNS:${GRPC_HOST}, IP:${GW_MEM_IP}, IP:${GW_HUB_IP}
extendedKeyUsage = serverAuth
EOF
  openssl x509 -req -in gw.csr -CA gw-ca.crt -CAkey gw-ca.key -CAcreateserial \
    -days 30 -extfile gw.ext -out gw.crt 2>/dev/null
  # nginx-unprivileged 以 uid 101 运行，测试用私钥放开读权限。
  chmod 644 gw.key
fi

kc "${HUB}" config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' \
  | base64 -d > hub-ca.crt

# 以下供 l7fp / l7gw 形态（复核意见 r02-01 之后补做）。
# 1. hub 的 front-proxy 客户端证书（kubeadm 生成，CN=front-proxy-client，在 --requestheader-allowed-names 里）。
docker exec "${HUB}-control-plane" cat /etc/kubernetes/pki/front-proxy-client.crt > fp-client.crt
docker exec "${HUB}-control-plane" cat /etc/kubernetes/pki/front-proxy-client.key > fp-client.key
chmod 644 fp-client.key   # 测试用：nginx-unprivileged 以 uid 101 读
# 2. 另配的 kube-apiserver-client 签发 CA：hub kube-apiserver 的 --client-ca-file 里没有它（17-hub-signer.sh 用）。
if [[ ! -f apiclient-ca.crt ]]; then
  openssl req -x509 -newkey rsa:2048 -nodes -days 30 \
    -keyout apiclient-ca.key -out apiclient-ca.crt -subj "/CN=v02-apiclient-ca" \
    -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign,digitalSignature" 2>/dev/null
fi
# 3. l7gw 形态下网关替身自己发的引导令牌（只有网关替身认）。
[[ -s "${GW_TOKEN_FILE}" ]] || { openssl rand -hex 24 > "${GW_TOKEN_FILE}"; chmod 600 "${GW_TOKEN_FILE}"; }
log "PKI 就绪：$(ls "${PKI_DIR}" | tr '\n' ' ')"
