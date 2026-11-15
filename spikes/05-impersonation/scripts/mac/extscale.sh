#!/usr/bin/env bash
# 复核意见 r05-3 的补测：在 Mac 的 envtest 上重测 RFC 0003 §8.7 第 2 条的延迟（基线 2 个身份对候选 A 42 个身份，
# 50 QPS，每用户 64 个组，回调与直接各半，交错 ROUNDS 轮），组按“限名（清单 1,000 项）”与“不限名”分开，
# 用户数单列成参数。每次用一套新的 envtest（两种组规则建的是同名身份）。
#   ENVTEST_BIN=... V05_DIR=... mac/extscale.sh <open|list1000> <用户数> [轮数]
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
SRCD="$(cd "$HERE/../.." && pwd)"
: "${ENVTEST_BIN:?设 ENVTEST_BIN}" "${V05_DIR:?设 V05_DIR}"
rule="$1" users="$2" rounds="${3:-5}"
export V05_PATH_PREFIX="$ENVTEST_BIN:$V05_DIR/bin"
source "$SRCD/scripts/env.sh"
cat > "$RUN/cluster-ids.env" <<'EOF'
ID_M1=11111111-1111-4111-8111-111111111111
ID_M2=22222222-2222-4222-8222-222222222222
ID_HUB=33333333-3333-4333-8333-333333333333
EOF
"$BIN" pki -dir "$RUN/pki-ext" -clusters 11111111-1111-4111-8111-111111111111 >/dev/null
bash "$HERE/envtest.sh" up v05-ext 20560
K="$KUBE/v05-ext.kubeconfig"
if [ "$rule" = open ]; then
  "$BIN" extscale -kubeconfig "$K" -setup -open-groups -extensions 20 -list 1000
else
  "$BIN" extscale -kubeconfig "$K" -setup -extensions 20 -list 1000
fi
server=$(kc v05-ext config view -o jsonpath='{.clusters[0].cluster.server}')
ca=$(kc v05-ext config view -o jsonpath='{.clusters[0].cluster.certificate-authority}')
tok=$(kc v05-ext -n matr-scale create token ext-agent --duration=6h)
cat > "$KUBE/agent-ext-mac.kubeconfig" <<EOK
apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "$server", certificate-authority: "$ca"}}]
users: [{name: u, user: {token: "$tok"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
current-context: c
EOK
chmod 600 "$KUBE/agent-ext-mac.kubeconfig"
sleep 5
# t-extscale-lat.sh 用 $RUN/pki：这里临时指向 pki-ext。
rm -rf "$RUN/pki"; cp -R "$RUN/pki-ext" "$RUN/pki"
AGENT_KC="$KUBE/agent-ext-mac.kubeconfig" TAG="-mac-$rule-u$users" ROUNDS="$rounds" USERS="$users" \
  bash "$SRCD/scripts/t-extscale-lat.sh" 2>&1 | tee "$OUT/extlat-mac-$rule-u$users.txt"
bash "$HERE/envtest.sh" down v05-ext
