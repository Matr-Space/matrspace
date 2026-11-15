#!/usr/bin/env bash
# 复核意见 r05-2 的补测：在 Mac 的 envtest 上跑 hub 路径的功能用例，主路径与 (h1) 各一套。
#   v05-hub：特性门控默认（ConstrainedImpersonation 开），hub 侧两个 impersonator 用受限动词；
#   v05-m2：ConstrainedImpersonation=false，hub 侧两个 impersonator 按 (h1) 用旧 impersonate、占位名 matr:proxy。
# 两个网关原型：127.0.0.1:20500（主路径）、127.0.0.1:20501（-hub-mode a2，即 (h1)）。只有 /apis，没有 agent 与 /clusters。
#
#   ENVTEST_BIN=<envtest 二进制目录> V05_DIR=<工作目录> mac/hub.sh up | test | down
#   二进制取 $V05_DIR/bin/v05（在 spikes/05-impersonation 下 go build -o "$V05_DIR/bin/v05" ./cmd/v05）。
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
SRCD="$(cd "$HERE/../.." && pwd)"
: "${ENVTEST_BIN:?设 ENVTEST_BIN}" "${V05_DIR:?设 V05_DIR}"
mkdir -p "$V05_DIR/bin"
# macOS 没有 timeout（t-hub.sh 的 watch 用例要用）：放一个只在本目录生效的替身。
if [ ! -x "$V05_DIR/bin/timeout" ]; then
  printf '#!/bin/sh\nexec perl -e '\''alarm shift; exec @ARGV'\'' "$@"\n' > "$V05_DIR/bin/timeout"; chmod +x "$V05_DIR/bin/timeout"
fi
export V05_PATH_PREFIX="$ENVTEST_BIN:$V05_DIR/bin"
source "$SRCD/scripts/env.sh"
M="$SRCD/manifests"
CRDS="crd/widgets.tenant.matrspace.com crd/approvalrequests.iam.matrspace.com crd/projectroles.iam.matrspace.com crd/projectrolebindings.iam.matrspace.com"

sakc() { # <集群> <命名空间> <SA> <输出>
  local server ca tok
  server=$(kc "$1" config view -o jsonpath='{.clusters[0].cluster.server}')
  ca=$(kc "$1" config view -o jsonpath='{.clusters[0].cluster.certificate-authority}')
  tok=$(kc "$1" -n "$2" create token "$3" --duration=24h)
  cat > "$4" <<EOK
apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "$server", certificate-authority: "$ca"}}]
users: [{name: u, user: {token: "$tok"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
current-context: c
EOK
  chmod 600 "$4"
}

gwkc() { # <输出> <令牌> <端口>
  cat > "$1" <<EOK
apiVersion: v1
kind: Config
clusters: [{name: gw, cluster: {server: "https://127.0.0.1:$3", certificate-authority: "$RUN/pki/ca.crt"}}]
users: [{name: u, user: {token: "$2"}}]
contexts: [{name: gw, context: {cluster: gw, user: u}}]
current-context: gw
EOK
}

bg() { # <名字> <命令...>
  local name="$1"; shift
  if [ -f "$RUN/$name.pid" ]; then kill "$(cat "$RUN/$name.pid")" 2>/dev/null || true; sleep 0.5; fi
  nohup "$@" >"$RUN/$name.log" 2>&1 &
  echo $! > "$RUN/$name.pid"
}

up() {
  bash "$HERE/envtest.sh" up v05-hub 20540
  bash "$HERE/envtest.sh" up v05-m2 20545 ConstrainedImpersonation=false
  # 第一次 apply 时 CRD 还没就绪，ProjectRole 会失败；等 CRD 就绪后再 apply 一遍。
  kc v05-hub apply -f "$M/hub/00-crds.yaml" -f "$M/hub/05-iam.yaml" >/dev/null 2>&1 || true
  kc v05-m2 apply -f "$M/hub/00-crds.yaml" -f "$M/hub/05-iam.yaml" >/dev/null 2>&1 || true
  kc v05-hub wait --for=condition=Established $CRDS >/dev/null
  kc v05-m2 wait --for=condition=Established $CRDS >/dev/null
  kc v05-hub apply -f "$M/hub/01-base.yaml" -f "$M/hub/02-constrained.yaml" -f "$M/hub/03-vap.yaml" \
    -f "$M/hub/05-iam.yaml" -f "$M/hub/06-iam-main.yaml" >/dev/null
  # v05-m2 在服务器上同时是成员集群（平台管理员组编译成 cluster-admin），t-hub.sh 的 (h1) 用例依赖这一点。
  kc v05-m2 apply -f "$M/member/00-base.yaml" >/dev/null
  kc v05-m2 apply -f "$M/hub/01-base.yaml" -f "$M/fallback/h1.yaml" -f "$M/fallback/h1-vap.yaml" \
    -f "$M/hub/05-iam.yaml" -f "$M/fallback/h1-iam.yaml" >/dev/null
  sakc v05-hub matr-platform matr-apiserver "$KUBE/gw-hub.kubeconfig"
  sakc v05-m2 matr-platform matr-apiserver "$KUBE/gw-m2hub.kubeconfig"
  "$BIN" pki -dir "$RUN/pki" -clusters 33333333-3333-4333-8333-333333333333 >/dev/null
  local SHOP='"matr:authenticated","matr:workspace:shop:member","matr:project:shop:storefront:developer"'
  local A='"matr:authenticated"'
  cat > "$RUN/tokens.json" <<EOF
{
  "t-alice-console":     {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"console","credential":"session"},
  "t-alice-mcp":         {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"mcp","credential":"oidc","scope":"write","mcpClient":"client-a","mcpTool":"k8s.resources.update"},
  "t-bob-console":       {"user":"matr:user:bob","uid":"uid-bob","groups":[$SHOP],"channel":"console","credential":"session"},
  "t-admin-console":     {"user":"matr:user:admin","uid":"uid-admin","groups":[$A,"matr:platform:admin"],"channel":"console","credential":"session"},
  "t-admin-reauth":      {"user":"matr:user:admin","uid":"uid-admin","groups":[$A,"matr:platform:admin"],"channel":"console","credential":"session","reauth":true},
  "t-admin-mcp":         {"user":"matr:user:admin","uid":"uid-admin","groups":[$A,"matr:platform:admin"],"channel":"mcp","credential":"oidc","scope":"write","mcpClient":"client-a","mcpTool":"k8s.resources.create"},
  "t-pa-admin":          {"user":"matr:user:carol","uid":"uid-carol","groups":[$A,"matr:project:shop:pa:admin"],"channel":"console","credential":"session"},
  "t-pa-admin-reauth":   {"user":"matr:user:carol","uid":"uid-carol","groups":[$A,"matr:project:shop:pa:admin"],"channel":"console","credential":"session","reauth":true},
  "t-pa-dev":            {"user":"matr:user:dave","uid":"uid-dave","groups":[$A,"matr:project:shop:pa:developer"],"channel":"console","credential":"session"},
  "t-pa-op":             {"user":"matr:user:olivia","uid":"uid-olivia","groups":[$A,"matr:project:shop:pa:operator"],"channel":"console","credential":"session","reauth":true},
  "t-pa-binder":         {"user":"matr:user:erin","uid":"uid-erin","groups":[$A,"matr:project:shop:pa:binder"],"channel":"console","credential":"session"},
  "t-pb-admin":          {"user":"matr:user:frank","uid":"uid-frank","groups":[$A,"matr:project:shop:pb:admin"],"channel":"console","credential":"session"},
  "t-pb-admin-reauth":   {"user":"matr:user:frank","uid":"uid-frank","groups":[$A,"matr:project:shop:pb:admin"],"channel":"console","credential":"session","reauth":true},
  "t-pb-admin-pat":      {"user":"matr:user:frank","uid":"uid-frank","groups":[$A,"matr:project:shop:pb:admin"],"channel":"console","credential":"pat","scope":"admin","reauth":true},
  "t-pb-admin-mcp":      {"user":"matr:user:frank","uid":"uid-frank","groups":[$A,"matr:project:shop:pb:admin"],"channel":"mcp","credential":"oidc","scope":"write","mcpClient":"client-a","mcpTool":"k8s.resources.update"},
  "t-pb-dev":            {"user":"matr:user:gina","uid":"uid-gina","groups":[$A,"matr:project:shop:pb:developer"],"channel":"console","credential":"session"}
}
EOF
  for t in $(python3 -I -c 'import json,sys; print(" ".join(json.load(open(sys.argv[1]))))' "$RUN/tokens.json"); do
    gwkc "$KUBE/gw-apis-$t.kubeconfig" "$t" 20500
    gwkc "$KUBE/gw2-apis-$t.kubeconfig" "$t" 20501
  done
  bg gateway "$BIN" gateway -listen 127.0.0.1:20500 -pki "$RUN/pki" -tokens "$RUN/tokens.json" \
    -hub-kubeconfig "$KUBE/gw-hub.kubeconfig" -audit-log "$RUN/gateway-audit.jsonl"
  bg gateway2 "$BIN" gateway -listen 127.0.0.1:20501 -pki "$RUN/pki" -tokens "$RUN/tokens.json" \
    -hub-kubeconfig "$KUBE/gw-m2hub.kubeconfig" -hub-mode a2 -audit-log "$RUN/gateway2-audit.jsonl"
  sleep 3
  echo "hub 补测环境就绪"
}

tst() {
  NO_MEMBER=1 bash "$SRCD/scripts/t-hub.sh" gw-apis 2>&1 | tee "$OUT/mac-hub-main.txt"
  H1=1 HUBK=v05-m2 MCP_AR=deny bash "$SRCD/scripts/t-hub.sh" gw2-apis 2>&1 | tee "$OUT/mac-hub-h1.txt"
  bash "$SRCD/scripts/t-iam.sh" gw-apis 2>&1 | tee "$OUT/mac-iam-main.txt"
  H1=1 HUBK=v05-m2 bash "$SRCD/scripts/t-iam.sh" gw2-apis 2>&1 | tee "$OUT/mac-iam-h1.txt"
}

down() {
  for n in gateway gateway2; do
    if [ -f "$RUN/$n.pid" ]; then kill "$(cat "$RUN/$n.pid")" 2>/dev/null || true; rm -f "$RUN/$n.pid"; fi
  done
  bash "$HERE/envtest.sh" down v05-hub
  bash "$HERE/envtest.sh" down v05-m2
}

case "${1:-}" in
  up) up ;;
  test) tst ;;
  down) down ;;
  *) echo "用法：mac/hub.sh up | test | down" >&2; exit 2 ;;
esac
