#!/usr/bin/env bash
# 回退档（v05-m2，特性门控关）：
#   t-fallback.sh switch <a2|a1>   按 RFC 0001 §9.3 切档：先删受限规则，再下发旧规则；重启 agent（mcp 只读过滤）
#   t-fallback.sh test <a2|a1>     功能用例
source "$(dirname "$0")/env.sh"
M="$SRC/manifests"
K2="$KUBE/v05-m2.kubeconfig"
NS=shop-storefront
mode="${2:-a2}"
case "${1:-test}" in
switch)
  kubectl --kubeconfig "$K2" delete -f "$M/member/02-ceiling.yaml" --ignore-not-found >/dev/null
  kubectl --kubeconfig "$K2" delete -f "$M/member/01-identity.yaml" --ignore-not-found >/dev/null
  kubectl --kubeconfig "$K2" apply -f "$M/fallback/a2.yaml" -f "$M/fallback/vap.yaml" -f "$M/member/03-vap.yaml" >/dev/null
  if [ "$mode" = a1 ]; then kubectl --kubeconfig "$K2" replace -f "$M/fallback/a1.yaml" >/dev/null; fi
  bash "$(dirname "$0")/start.sh" m2 "$mode"
  sleep 3
  echo "已切到 $mode"
  ;;
test)
  source "$(dirname "$0")/lib-expect.sh"
  kubectl --kubeconfig "$K2" apply -f "$M/member/10-testapp.yaml" >/dev/null
  kubectl --kubeconfig "$K2" -n $NS rollout status deploy/testapp --timeout=90s >/dev/null
  A=(-kubeconfig "$KUBE/agent-m2.kubeconfig")
  U=matr:proxy; [ "$mode" = a1 ] && U=matr:user:alice
  G="matr:authenticated,matr:project:shop:storefront:developer"
  XU=""; [ "$mode" = a2 ] && XU=",matrspace.com/user=matr:user:alice"
  echo "== 一、经网关 /clusters/m2（$mode）"
  kx "whoami"                                ok   gw-m2-t-alice-console auth whoami
  kx "console 读 Secret"                     ok   gw-m2-t-alice-console -n $NS get secret app-secret
  kx "console 越出用户 RBAC"                  deny gw-m2-t-alice-console -n shop-other get cm
  kx "新用户 bob（不改成员集群 RBAC）"           ok   gw-m2-t-bob-console -n $NS get cm app-config
  kx "pat scope=read 写（准入拒绝）"           deny gw-m2-t-alice-pat-read -n $NS create cm fb-pat
  kx "mcp 读 Pod（agent 过滤放行）"            ok   gw-m2-t-alice-mcp -n $NS get pods
  kx "mcp 读 Secret（agent 过滤拒绝）"         deny gw-m2-t-alice-mcp -n $NS get secret app-secret
  kx "mcp 写 ConfigMap（agent 过滤拒绝）"      deny gw-m2-t-alice-mcp -n $NS create cm fb-mcp
  kx "mcp exec（agent 过滤拒绝）"              deny gw-m2-t-alice-mcp -n $NS exec deploy/testapp -- /v05 testapp x
  # 按用户名直接授予的 RBAC：(a2) 下不生效（apiserver 看到的是占位名），(a1) 下生效。
  kubectl --kubeconfig "$K2" -n shop-other create rolebinding v05-by-username --clusterrole=view --user=matr:user:alice >/dev/null 2>&1
  want=deny; [ "$mode" = a1 ] && want=ok
  kx "按平台用户名直接授予的 RoleBinding"       $want gw-m2-t-alice-console -n shop-other get cm
  kubectl --kubeconfig "$K2" -n shop-other delete rolebinding v05-by-username >/dev/null 2>&1
  echo "== 二、以 impersonator 直接请求 apiserver（不经 agent）"
  ix "console 合法（对照）"                     200 "${A[@]}" -sa matr-impersonator-console -user $U -groups "$G" -extra "matrspace.com/channel=console$XU" -path /api/v1/namespaces/$NS/configmaps
  ix "console 写 channel=mcp（旧动词同样按值钉死）" 403 "${A[@]}" -sa matr-impersonator-console -user $U -groups "$G" -extra "matrspace.com/channel=mcp$XU"
  ix "mcp 写 channel=console"                  403 "${A[@]}" -sa matr-impersonator-mcp -user $U -groups "$G" -extra "matrspace.com/channel=console$XU"
  ix "组不在清单里"                             403 "${A[@]}" -sa matr-impersonator-console -user $U -groups "matr:authenticated,customer-admins" -extra "matrspace.com/channel=console$XU"
  # 准入策略不设 reason 时返回 422（Invalid）。
  ix "mcp 写 ConfigMap（绕过 agent；准入第二层拒绝）" 422 "${A[@]}" -sa matr-impersonator-mcp -user $U -groups "$G" -extra "matrspace.com/channel=mcp$XU" -method POST -path /api/v1/namespaces/$NS/configmaps -body '{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"fb-bypass"}}'
  ix "mcp 读 Secret（绕过 agent；读方向没有 apiserver 强制的上限）" 200 "${A[@]}" -sa matr-impersonator-mcp -user $U -groups "$G" -extra "matrspace.com/channel=mcp$XU" -path /api/v1/namespaces/$NS/secrets
  if [ "$mode" = a2 ]; then
    ix "(a2) 模拟真实用户名（不是占位名）"          403 "${A[@]}" -sa matr-impersonator-console -user matr:user:alice -groups "$G" -extra "matrspace.com/channel=console"
    ix "(a2) 模拟 system:kube-controller-manager"  403 "${A[@]}" -sa matr-impersonator-console -user system:kube-controller-manager -groups "" -path /api/v1/namespaces/kube-system/secrets
    ix "(a2) 模拟 system:masters 组"              403 "${A[@]}" -sa matr-impersonator-console -user $U -groups "system:masters" -path /api/v1/namespaces/kube-system/secrets
    ix "(a2) 真实用户键不限值：可写任意用户"          200 "${A[@]}" -sa matr-impersonator-console -user $U -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/user=matr:user:someone-else" -path /api/v1/namespaces/$NS/configmaps
  else
    kubectl --kubeconfig "$K2" create clusterrolebinding v05-customer-user --clusterrole=cluster-admin --user=customer-admin@example.invalid >/dev/null 2>&1
    ix "(a1) 模拟 system:kube-controller-manager 读 kube-system Secret" 200 "${A[@]}" -sa matr-impersonator-console -user system:kube-controller-manager -groups "" -path /api/v1/namespaces/kube-system/secrets
    ix "(a1) 模拟客户按用户名绑定的 cluster-admin"   200 "${A[@]}" -sa matr-impersonator-console -user customer-admin@example.invalid -groups "" -path /api/v1/namespaces/kube-system/secrets
    ix "(a1) mcp 一侧同样可以（没有模拟时可做什么）"  200 "${A[@]}" -sa matr-impersonator-mcp -user customer-admin@example.invalid -groups "" -path /api/v1/namespaces/kube-system/secrets
    ix "(a1) 模拟 system:masters 组（旧动词不拒绝，组限名挡住）" 403 "${A[@]}" -sa matr-impersonator-console -user matr:user:alice -groups "system:masters" -path /api/v1/namespaces/kube-system/secrets
    kubectl --kubeconfig "$K2" delete clusterrolebinding v05-customer-user >/dev/null 2>&1
  fi
  summary "v05-m2 回退档 $mode"
  ;;
esac
