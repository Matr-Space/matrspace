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
log "PKI 就绪：$(ls "${PKI_DIR}" | tr '\n' ' ')"
