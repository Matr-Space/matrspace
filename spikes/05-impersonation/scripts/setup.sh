#!/usr/bin/env bash
# 在三个功能集群上应用清单，生成开发证书、测试令牌与各身份的 kubeconfig。
#   v05-m1：成员集群，主路径（受限 impersonation 开）。
#   v05-hub：hub；另注册为 Hub 类型的 Cluster（matr-system 里成员角色的一组 impersonator）。
#   v05-m2：特性门控关；先装主路径规则做探测，之后由 fallback.sh 切到回退档；也充当“hub 落在回退档”的 hub。
source "$(dirname "$0")/env.sh"
M="$SRC/manifests"

kc v05-m1 apply -f "$M/member/00-base.yaml" -f "$M/member/01-identity.yaml" -f "$M/member/02-ceiling.yaml" -f "$M/member/03-vap.yaml"

kc v05-hub apply -f "$M/hub/00-crds.yaml"
kc v05-hub wait --for=condition=Established crd/widgets.tenant.matrspace.com crd/approvalrequests.iam.matrspace.com
kc v05-hub apply -f "$M/hub/01-base.yaml" -f "$M/hub/02-constrained.yaml" -f "$M/hub/03-vap.yaml" \
  -f "$M/member/00-base.yaml" -f "$M/member/01-identity.yaml" -f "$M/hub/04-hubtype-ceiling.yaml"

kc v05-m2 apply -f "$M/member/00-base.yaml" -f "$M/member/01-identity.yaml" -f "$M/member/02-ceiling.yaml"
kc v05-m2 apply -f "$M/hub/00-crds.yaml"
kc v05-m2 wait --for=condition=Established crd/widgets.tenant.matrspace.com crd/approvalrequests.iam.matrspace.com
kc v05-m2 apply -f "$M/hub/01-base.yaml"

# 集群 ID（About API 的不可变 ID 的替身）。
cat > "$RUN/cluster-ids.env" <<'EOF'
ID_M1=11111111-1111-4111-8111-111111111111
ID_M2=22222222-2222-4222-8222-222222222222
ID_HUB=33333333-3333-4333-8333-333333333333
EOF
source "$RUN/cluster-ids.env"
"$BIN" pki -dir "$RUN/pki" -clusters "$ID_M1,$ID_M2,$ID_HUB"

# 某个 ServiceAccount 的 kubeconfig：地址与 CA 取自管理员 kubeconfig，凭据是 TokenRequest 的令牌。
sakc() { # <集群> <命名空间> <SA> <输出>
  local server ca tok
  server=$(kc "$1" config view --raw -o jsonpath='{.clusters[0].cluster.server}')
  ca=$(kc "$1" config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
  tok=$(kc "$1" -n "$2" create token "$3" --duration=48h)
  cat > "$4" <<EOK
apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "$server", certificate-authority-data: "$ca"}}]
users: [{name: u, user: {token: "$tok"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
current-context: c
EOK
  chmod 600 "$4"
}
sakc v05-m1 matr-system matr-agent "$KUBE/agent-m1.kubeconfig"
sakc v05-m2 matr-system matr-agent "$KUBE/agent-m2.kubeconfig"
sakc v05-hub matr-system matr-agent "$KUBE/agent-hub.kubeconfig"
sakc v05-hub matr-platform matr-apiserver "$KUBE/gw-hub.kubeconfig"
sakc v05-m2 matr-platform matr-apiserver "$KUBE/gw-m2hub.kubeconfig"

# 网关的静态测试令牌：令牌 → 平台主体（代替真实的会话、OIDC、PAT、MCP 令牌与扩展凭据）。
SHOP='"matr:authenticated","matr:workspace:shop:member","matr:project:shop:storefront:developer"'
cat > "$RUN/tokens.json" <<EOF
{
  "t-alice-console":     {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"console","credential":"session"},
  "t-alice-pat-read":    {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"console","credential":"pat","scope":"read"},
  "t-alice-mcp":         {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"mcp","credential":"oidc","scope":"write","mcpClient":"client-a","mcpTool":"k8s.resources.update"},
  "t-alice-mcp-blocked": {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"mcp","credential":"oidc","scope":"write","mcpClient":"client-blocked","mcpTool":"k8s.resources.update"},
  "t-alice-ext-demo":    {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"console","credential":"extension","ocred":"session","ext":"demo"},
  "t-alice-ext-demo-mcp":{"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"mcp","credential":"extension","ocred":"oidc","scope":"read","ext":"demo","mcpClient":"client-a","mcpTool":"demo.pods.list"},
  "t-alice-ext-other":   {"user":"matr:user:alice","uid":"uid-alice","groups":[$SHOP],"channel":"console","credential":"extension","ocred":"session","ext":"other"},
  "t-bob-console":       {"user":"matr:user:bob","uid":"uid-bob","groups":[$SHOP],"channel":"console","credential":"session"},
  "t-admin-console":     {"user":"matr:user:admin","uid":"uid-admin","groups":["matr:authenticated","matr:platform:admin"],"channel":"console","credential":"session"},
  "t-admin-reauth":      {"user":"matr:user:admin","uid":"uid-admin","groups":["matr:authenticated","matr:platform:admin"],"channel":"console","credential":"session","reauth":true},
  "t-admin-mcp":         {"user":"matr:user:admin","uid":"uid-admin","groups":["matr:authenticated","matr:platform:admin"],"channel":"mcp","credential":"oidc","scope":"write","mcpClient":"client-a","mcpTool":"k8s.resources.create"}
}
EOF

# 经网关的 kubeconfig：每个（令牌, 路径）一份。
gwkc() { # <输出> <server 路径> <令牌> [端口]
  cat > "$1" <<EOK
apiVersion: v1
kind: Config
clusters: [{name: gw, cluster: {server: "https://127.0.0.1:${4:-20500}$2", certificate-authority: "$RUN/pki/ca.crt"}}]
users: [{name: u, user: {token: "$3"}}]
contexts: [{name: gw, context: {cluster: gw, user: u}}]
current-context: gw
EOK
}
for t in t-alice-console t-alice-pat-read t-alice-mcp t-alice-mcp-blocked t-alice-ext-demo t-alice-ext-demo-mcp t-alice-ext-other t-bob-console t-admin-console t-admin-reauth t-admin-mcp; do
  for c in m1 m2 hub; do gwkc "$KUBE/gw-$c-$t.kubeconfig" "/clusters/$c" "$t"; done
  gwkc "$KUBE/gw-apis-$t.kubeconfig" "" "$t"
  gwkc "$KUBE/gw2-apis-$t.kubeconfig" "" "$t" 20501
done
echo "setup 完成"
