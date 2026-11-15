#!/usr/bin/env bash
# 补做实验用：在 Mac 上起一套 envtest（etcd + kube-apiserver，v1.37.0 darwin/arm64），代替 kind。
# 没有 kubelet、controller-manager 与 scheduler：命名空间删不掉（要手工 finalize）、没有 default ServiceAccount。
#
#   ENVTEST_BIN=<含 etcd、kube-apiserver、kubectl 的目录> V05_DIR=<工作目录> envtest.sh up <名字> <端口基数> [特性门控] [authz]
#   envtest.sh down <名字>          停进程并删除数据
#   envtest.sh pki                  只生成证书（up 会自动做）
#
# 端口：etcd 客户端 = 基数，etcd 对等 = 基数+1，apiserver = 基数+3（都在第 5 项的 20500–20599 内）。
# 第四个参数为 authz 时，授权链与 v05-scale 相同：RBAC 之后接差分测试的按选择器授权 webhook（127.0.0.1:20595）。
# 产物：$V05_DIR/kube/<名字>.kubeconfig（system:masters 的客户端证书）；$V05_DIR/envtest/<名字>/ 下是数据、日志与审计。
set -euo pipefail
: "${ENVTEST_BIN:?设 ENVTEST_BIN}" "${V05_DIR:?设 V05_DIR}"
SRC="$(cd "$(dirname "$0")/../.." && pwd)"
P="$V05_DIR/envtest/pki"
mkdir -p "$V05_DIR/kube" "$V05_DIR/envtest"

pki() {
  [ -f "$P/admin.crt" ] && return 0
  mkdir -p "$P"
  ( cd "$P"
    openssl ecparam -name prime256v1 -genkey -noout -out ca.key
    openssl req -x509 -new -key ca.key -subj "/CN=v05-envtest-ca" -days 30 -out ca.crt
    openssl ecparam -name prime256v1 -genkey -noout -out server.key
    openssl req -new -key server.key -subj "/CN=kube-apiserver" -out server.csr
    printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\nextendedKeyUsage=serverAuth\n' > server.ext
    openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 30 -extfile server.ext -out server.crt
    openssl ecparam -name prime256v1 -genkey -noout -out admin.key
    openssl req -new -key admin.key -subj "/O=system:masters/CN=v05-admin" -out admin.csr
    printf 'extendedKeyUsage=clientAuth\n' > client.ext
    openssl x509 -req -in admin.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 30 -extfile client.ext -out admin.crt
    openssl genrsa -out sa.key 2048
    openssl rsa -in sa.key -pubout -out sa.pub ) >/dev/null 2>&1
  chmod 600 "$P"/*.key
}

up() { # <名字> <端口基数> [门控] [authz]
  local name="$1" base="$2" gates="${3:-}" authz="${4:-}"
  local d="$V05_DIR/envtest/$name" ep=$(( $2 )) pp=$(( $2 + 1 )) ap=$(( $2 + 3 ))
  pki
  down "$name" >/dev/null 2>&1 || true
  mkdir -p "$d"
  cp "$SRC/kind/audit-policy.yaml" "$d/audit-policy.yaml"
  nohup "$ENVTEST_BIN/etcd" --name "$name" --data-dir "$d/etcd" \
    --listen-client-urls "http://127.0.0.1:$ep" --advertise-client-urls "http://127.0.0.1:$ep" \
    --listen-peer-urls "http://127.0.0.1:$pp" --initial-advertise-peer-urls "http://127.0.0.1:$pp" \
    --initial-cluster "$name=http://127.0.0.1:$pp" > "$d/etcd.log" 2>&1 &
  echo $! > "$d/etcd.pid"
  local az=(--authorization-mode=RBAC)
  if [ "$authz" = authz ]; then
    cat > "$d/webhook.kubeconfig" <<EOF
apiVersion: v1
kind: Config
clusters: [{name: v05-selector, cluster: {server: "http://127.0.0.1:20595/authorize"}}]
users: [{name: apiserver, user: {}}]
contexts: [{name: default, context: {cluster: v05-selector, user: apiserver}}]
current-context: default
EOF
    sed -e "s#kubeConfigFile: .*#kubeConfigFile: $d/webhook.kubeconfig#" "$SRC/kind/authz-config.yaml" > "$d/authz-config.yaml"
    az=(--authorization-config="$d/authz-config.yaml")
  fi
  local fg=()
  [ -n "$gates" ] && fg=(--feature-gates="$gates")
  sleep 1
  local gm=()
  [ -n "${APISERVER_GOMAXPROCS:-}" ] && gm=(GOMAXPROCS="$APISERVER_GOMAXPROCS")
  nohup env ${gm[@]+"${gm[@]}"} "$ENVTEST_BIN/kube-apiserver" \
    --etcd-servers="http://127.0.0.1:$ep" --bind-address=127.0.0.1 --secure-port="$ap" \
    --tls-cert-file="$P/server.crt" --tls-private-key-file="$P/server.key" --client-ca-file="$P/ca.crt" \
    --service-cluster-ip-range=10.96.0.0/16 \
    --service-account-issuer=https://kubernetes.default.svc.cluster.local \
    --service-account-key-file="$P/sa.pub" --service-account-signing-key-file="$P/sa.key" \
    --audit-policy-file="$d/audit-policy.yaml" --audit-log-path="$d/audit.log" --audit-log-maxsize=0 \
    "${az[@]}" ${fg[@]+"${fg[@]}"} > "$d/apiserver.log" 2>&1 &
  echo $! > "$d/apiserver.pid"
  cat > "$V05_DIR/kube/$name.kubeconfig" <<EOF
apiVersion: v1
kind: Config
clusters: [{name: $name, cluster: {server: "https://127.0.0.1:$ap", certificate-authority: "$P/ca.crt"}}]
users: [{name: admin, user: {client-certificate: "$P/admin.crt", client-key: "$P/admin.key"}}]
contexts: [{name: $name, context: {cluster: $name, user: admin}}]
current-context: $name
EOF
  for _ in $(seq 1 60); do
    if curl -sf --cacert "$P/ca.crt" --cert "$P/admin.crt" --key "$P/admin.key" "https://127.0.0.1:$ap/readyz" >/dev/null 2>&1; then
      echo "envtest $name 就绪（apiserver 127.0.0.1:${ap}，门控 ${gates:-默认}，授权 ${authz:-RBAC}）"; return 0
    fi
    sleep 1
  done
  echo "envtest $name 没有就绪，见 $d/apiserver.log" >&2; return 1
}

down() { # <名字>
  local d="$V05_DIR/envtest/$1"
  local p pid
  for p in apiserver etcd; do
    [ -f "$d/$p.pid" ] || continue
    pid="$(cat "$d/$p.pid")"
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 60); do kill -0 "$pid" 2>/dev/null || break; sleep 0.5; done
  done
  rm -rf "$d"
  echo "envtest $1 已停止并删除"
}

case "${1:-}" in
  up) shift; up "$@" ;;
  down) shift; down "$@" ;;
  pki) pki ;;
  *) echo "用法：envtest.sh up <名字> <端口基数> [门控] [authz] | down <名字> | pki" >&2; exit 2 ;;
esac
