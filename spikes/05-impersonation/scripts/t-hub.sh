#!/usr/bin/env bash
# hub 路径与 Hub 类型的 Cluster（v05-hub）的功能用例：
#   一、/apis（hub 侧两个 impersonator）：平台资源的读写、mcp 只读加创建审批对象、reauth 与批准人准入；
#   二、/clusters/hub（hub 上成员角色的一组 impersonator，path=member）：RFC 0001 §9.5 的三层；
#   三、hub 侧身份的附加信息钉值（直接请求 apiserver）。
#   t-hub.sh [kubeconfig 前缀，默认 gw-apis] —— (h1) 时传 gw2-apis，并设 H1=1
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/lib-expect.sh"
P="${1:-gw-apis}"
HUBK="${HUBK:-v05-hub}"
WS=ws-shop
W() { cat <<EOF
apiVersion: tenant.matrspace.com/v1alpha1
kind: Widget
metadata: {name: $1, namespace: $WS, labels: {risk: "$2"}}
spec: {size: 3, owner: "matr:user:alice"}
EOF
}
AR() { cat <<EOF
apiVersion: iam.matrspace.com/v1alpha1
kind: ApprovalRequest
metadata: {name: $1, namespace: $WS}
spec: {requester: "$2", action: "delete widget w-high"}
EOF
}
TMP="$RUN/hub-tmp"; mkdir -p "$TMP"
W w-low low > "$TMP/w-low.yaml"; W w-high high > "$TMP/w-high.yaml"
AR ar-alice matr:user:alice > "$TMP/ar-alice.yaml"; AR ar-admin matr:user:admin > "$TMP/ar-admin.yaml"; AR ar-mcp matr:user:alice > "$TMP/ar-mcp.yaml"
kubectl --kubeconfig "$KUBE/$HUBK.kubeconfig" -n $WS delete widgets,approvalrequests --all >/dev/null 2>&1

echo "== 一、/apis（hub 侧 impersonator）"
kx "console 发现：api-resources 列出平台组"          ok   $P-t-alice-console api-resources --api-group=tenant.matrspace.com
kx "console apply widget（低风险）"                 ok   $P-t-alice-console apply -f "$TMP/w-low.yaml"
kx "console apply --server-side widget（高风险）"    ok   $P-t-alice-console apply --server-side -f "$TMP/w-high.yaml"
kx "console get / list widgets"                    ok   $P-t-alice-console -n $WS get widgets
total=$((total+1)); if timeout 5 kubectl --kubeconfig "$KUBE/$P-t-alice-console.kubeconfig" -n $WS get widgets -w 2>&1 | grep -q w-low; then pass=$((pass+1)); echo "PASS [ok] console watch widgets（5 秒）"; else echo "FAIL console watch widgets"; fi
kx "console patch widget"                          ok   $P-t-alice-console -n $WS patch widget w-low --type=merge -p '{"spec":{"size":4}}'
kx "console 越出用户 RBAC（读审批对象之外的命名空间）"   deny $P-t-alice-console -n default get widgets
kx "/apis 下非平台组（apps）被网关拒绝"                deny $P-t-alice-console -n $WS get deployments.apps
kx "mcp list widgets（hub 读清单内）"                ok   $P-t-alice-mcp -n $WS get widgets
kx "mcp 建 widget（hub 上 mcp 不写平台资源）"          deny $P-t-alice-mcp apply -f "$TMP/w-low.yaml" --dry-run=server
kx "mcp 创建审批对象（§12.3：只可创建）"               ${MCP_AR:-ok} $P-t-alice-mcp create -f "$TMP/ar-mcp.yaml"
kx "mcp 改审批对象"                                 deny $P-t-alice-mcp -n $WS label approvalrequest ar-mcp x=y
kx "alice 创建审批对象"                             ok   $P-t-alice-console create -f "$TMP/ar-alice.yaml"
kx "管理员创建自己的审批对象"                         ok   $P-t-admin-console create -f "$TMP/ar-admin.yaml"
kx "管理员批准自己的审批对象（批准人准入拒绝）"          deny $P-t-admin-console -n $WS patch approvalrequest ar-admin --subresource=status --type=merge -p '{"status":{"phase":"Approved","approver":"matr:user:admin"}}'
kx "管理员批准 alice 的审批对象"                      ok   $P-t-admin-console -n $WS patch approvalrequest ar-alice --subresource=status --type=merge -p '{"status":{"phase":"Approved","approver":"matr:user:admin"}}'
kx "mcp 批准审批对象（mcp 不能批准）"                  deny $P-t-admin-mcp -n $WS patch approvalrequest ar-admin --subresource=status --type=merge -p '{"status":{"phase":"Approved"}}'
kx "管理员删除高危 widget，没有重新认证（准入拒绝）"      deny $P-t-admin-console -n $WS delete widget w-high
kx "管理员删除高危 widget，带 reauth=true"             ok   $P-t-admin-reauth -n $WS delete widget w-high
kx "alice 删除低风险 widget"                          ok   $P-t-alice-console -n $WS delete widget w-low
kx "新用户 bob 读 widgets（hub 上 RBAC 未改动）"        ok   $P-t-bob-console -n $WS get widgets

# NO_MEMBER=1：没有成员路径（Mac 上的 envtest 没有 agent 与工作负载）时跳过第二段。
if [ -z "${H1:-}" ] && [ -z "${NO_MEMBER:-}" ]; then
echo "== 二、/clusters/hub（成员角色，path=member）"
kx "成员路径读环境命名空间的 Pod"                       ok   gw-hub-t-alice-console -n shop-storefront get pods
kx "成员路径写环境命名空间的 ConfigMap"                  ok   gw-hub-t-alice-console -n shop-storefront create cm hubtype-cm
kx "成员路径读平台组（agent 拒绝）"                     deny gw-hub-t-alice-console -n shop-storefront get widgets
kx "成员路径写平台组（agent 拒绝）"                     deny gw-hub-t-alice-console -n shop-storefront label widget w-in-env x=y
kx "成员路径读 /apis/<平台组>/ 的发现（非资源请求放行）"   ok   gw-hub-t-alice-console get --raw /apis/tenant.matrspace.com/v1alpha1
kx "平台管理员经成员路径读 kube-system Secret"            deny gw-hub-t-admin-console -n kube-system get secret hub-sensitive
kx "平台管理员经成员路径在 kube-system 建 Pod"            deny gw-hub-t-admin-console -n kube-system run v05-pod --image=v05-testapp:dev --restart=Never
kx "平台管理员经成员路径读 matr-platform 的 Secret"       deny gw-hub-t-admin-console -n matr-platform get secrets
kubectl --kubeconfig "$KUBE/v05-hub.kubeconfig" -n shop-storefront delete cm hubtype-cm --ignore-not-found >/dev/null
echo "-- 关掉 agent 的平台组拒绝，看剩下的两层"
REJECT_PLATFORM=false GW_CLUSTERS="${GW_CLUSTERS:-}" bash "$(dirname "$0")/start.sh" main >/dev/null; sleep 3
# 平台管理员在 hub 上对平台组有全部动词（用户本人 RBAC 放行），成员角色的 console 在环境命名空间里是通配（上限放行）。
kx "（agent 不拦）成员路径读环境命名空间里的平台对象：RBAC 与准入都不拦读" ok gw-hub-t-admin-console -n shop-storefront get widget w-in-env
kx "（agent 不拦）成员路径写平台对象：准入按 path=member 拒绝"           deny gw-hub-t-admin-console -n shop-storefront label widget w-in-env x=y
kx "（agent 不拦）成员路径删平台对象：准入按 path=member 拒绝"           deny gw-hub-t-admin-console -n shop-storefront delete widget w-in-env
GW_CLUSTERS="${GW_CLUSTERS:-}" bash "$(dirname "$0")/start.sh" main >/dev/null; sleep 3
fi

echo "== 三、hub 侧身份的钉值（直接请求 apiserver）"
H=(-kubeconfig "$KUBE/gw-${HUBK#v05-}.kubeconfig" -namespace matr-platform)
[ "$HUBK" = v05-m2 ] && H=(-kubeconfig "$KUBE/gw-m2hub.kubeconfig" -namespace matr-platform)
U=(-user matr:user:alice -groups matr:authenticated,matr:workspace:shop:member -path /apis/tenant.matrspace.com/v1alpha1/namespaces/$WS/widgets)
[ -n "${H1:-}" ] && U=(-user matr:proxy -groups matr:authenticated,matr:workspace:shop:member -path /apis/tenant.matrspace.com/v1alpha1/namespaces/$WS/widgets)
ix "hub console 合法（对照）"       200 "${H[@]}" -sa matr-hub-impersonator-console "${U[@]}" -extra "matrspace.com/channel=console,matrspace.com/path=hub"
ix "hub console 写 path=member"    403 "${H[@]}" -sa matr-hub-impersonator-console "${U[@]}" -extra "matrspace.com/channel=console,matrspace.com/path=member"
ix "hub console 写 reauth=true（允许）" 200 "${H[@]}" -sa matr-hub-impersonator-console "${U[@]}" -extra "matrspace.com/channel=console,matrspace.com/reauth=true"
ix "hub mcp 写 reauth=true"        403 "${H[@]}" -sa matr-hub-impersonator-mcp "${U[@]}" -extra "matrspace.com/channel=mcp,matrspace.com/reauth=true"
ix "hub mcp 写 channel=console"    403 "${H[@]}" -sa matr-hub-impersonator-mcp "${U[@]}" -extra "matrspace.com/channel=console"
if [ -n "${H1:-}" ]; then
ix "(h1) hub console 模拟真实用户名（不是占位名）" 403 "${H[@]}" -sa matr-hub-impersonator-console -user matr:user:alice -groups matr:authenticated -extra "matrspace.com/channel=console" -path /apis/tenant.matrspace.com/v1alpha1/namespaces/$WS/widgets
ix "(h1) hub console 读 hub 的 Secret（旧 impersonation 没有模拟时可做什么，只剩用户本人 RBAC）" 403 "${H[@]}" -sa matr-hub-impersonator-console -user matr:proxy -groups matr:authenticated,matr:workspace:shop:member -extra "matrspace.com/channel=console" -path /api/v1/namespaces/kube-system/secrets
ix "(h1) 平台管理员组经 hub console 读 kube-system 的 ConfigMap（上限只剩该组的权限）" 200 "${H[@]}" -sa matr-hub-impersonator-console -user matr:proxy -groups matr:authenticated,matr:platform:admin -extra "matrspace.com/channel=console" -path /api/v1/namespaces/kube-system/configmaps
else
ix "hub console 读 hub 的 Secret（hub 侧上限只在白名单）" 403 "${H[@]}" -sa matr-hub-impersonator-console -user matr:user:admin -groups matr:authenticated,matr:platform:admin -extra "matrspace.com/channel=console" -path /api/v1/namespaces/kube-system/secrets
fi
summary "hub（${P}）"
