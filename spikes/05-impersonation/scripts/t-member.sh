#!/usr/bin/env bash
# 成员集群主路径（v05-m1）的功能用例：
#   一、经网关的请求：通道、凭据类别、客户端、扩展回调在 RBAC 与准入两处各自生效；
#   二、绕过网关与 agent，以 impersonator 直接请求：附加信息由 RBAC 按值钉死、组限名、(u1) 的残余风险；
#   三、旧 impersonate 与受限规则并存时收窄失效（RFC 0001 §9.2、总体设计 4.2）。
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/lib-expect.sh"
NS=shop-storefront
A="$KUBE/agent-m1.kubeconfig"
CM='{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"imp-test","namespace":"shop-storefront"}}'

kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" apply -f "$SRC/manifests/member/10-testapp.yaml" >/dev/null
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" -n $NS rollout status deploy/testapp --timeout=90s >/dev/null
echo "== 一、经网关 /clusters/m1"
kx "console 读 Secret（用户本人 RBAC 为上限）"            ok   gw-m1-t-alice-console -n $NS get secret app-secret
kx "console 越出用户 RBAC（shop-other）"                 deny gw-m1-t-alice-console -n shop-other get cm
kx "新用户 bob（RBAC 未改动，组相同）"                      ok   gw-m1-t-bob-console -n $NS get cm app-config
kx "pat scope=read 写 ConfigMap（准入拒绝）"              deny gw-m1-t-alice-pat-read -n $NS create cm pat-read-test
kx "pat scope=read 读"                                  ok   gw-m1-t-alice-pat-read -n $NS get cm app-config
kx "mcp 读 Pod（允许清单内）"                             ok   gw-m1-t-alice-mcp -n $NS get pods
kx "mcp 读 Secret（允许清单外）"                          deny gw-m1-t-alice-mcp -n $NS get secret app-secret
kx "mcp list Secret（允许清单外）"                        deny gw-m1-t-alice-mcp -n $NS get secrets
kx "mcp 写 ConfigMap（本集群写清单内，client-a）"           ok   gw-m1-t-alice-mcp -n $NS create cm mcp-write-test
kx "mcp 写 ConfigMap（client-blocked，按客户端准入拒绝）"   deny gw-m1-t-alice-mcp-blocked -n $NS create cm mcp-blocked-test
kx "mcp 建 Deployment（写清单外）"                        deny gw-m1-t-alice-mcp -n $NS create deployment mcp-dep --image=v05-testapp:dev
kx "mcp exec（不在清单）"                                deny gw-m1-t-alice-mcp -n $NS exec deploy/testapp -- /v05 testapp x
kx "扩展 demo（console）读 Pod（回调范围内）"               ok   gw-m1-t-alice-ext-demo -n $NS get pods
kx "扩展 demo（console）写 ConfigMap（回调范围内）"          ok   gw-m1-t-alice-ext-demo -n $NS create cm ext-write-test
kx "扩展 demo（console）读 Secret（回调范围外）"            deny gw-m1-t-alice-ext-demo -n $NS get secret app-secret
kx "扩展 demo（mcp）读 Pod"                               ok   gw-m1-t-alice-ext-demo-mcp -n $NS get pods
kx "扩展 demo（mcp）写 ConfigMap（mcp 交集只剩读）"          deny gw-m1-t-alice-ext-demo-mcp -n $NS create cm ext-mcp-write
kx "扩展 other（本集群没有它的回调身份）"                   deny gw-m1-t-alice-ext-other -n $NS get pods
kx "平台管理员读 kube-system 的 Secret（console 不收窄）"   ok   gw-m1-t-admin-console -n kube-system get secrets
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" -n $NS delete cm mcp-write-test ext-write-test --ignore-not-found >/dev/null

echo "== 二、以 impersonator 直接请求 apiserver（不经 agent 的前缀校验）"
C=(-kubeconfig "$A" -sa matr-impersonator-console)
Mc=(-kubeconfig "$A" -sa matr-impersonator-mcp)
E=(-kubeconfig "$A" -sa matr-impersonator-ext-demo-console)
G="matr:authenticated,matr:project:shop:storefront:developer"
ix "console 合法请求（对照）"                200 "${C[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/credential=session,matrspace.com/path=member"
ix "console 写 channel=mcp"                403 "${C[@]}" -groups "$G" -extra "matrspace.com/channel=mcp"
ix "mcp 写 channel=console"                403 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=console"
ix "mcp 合法读（对照）"                     200 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=mcp,matrspace.com/credential=oidc,matrspace.com/mcp-client=any-client,matrspace.com/mcp-tool=any.tool"
ix "console 写 credential=extension"       403 "${C[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/credential=extension"
ix "console（共用身份）带 extension 键"      403 "${C[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/extension=demo"
ix "扩展 demo 身份写 extension=demo（对照）" 200 "${E[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/credential=extension,matrspace.com/extension=demo"
ix "扩展 demo 身份写 extension=other"       403 "${E[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/credential=extension,matrspace.com/extension=other"
ix "扩展 demo 身份带两个 extension 值"       403 "${E[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/credential=extension,matrspace.com/extension=demo,matrspace.com/extension=other"
ix "扩展 demo 身份写 credential=session"    403 "${E[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/credential=session,matrspace.com/extension=demo"
ix "成员侧 console 写 path=hub"             403 "${C[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/path=hub"
ix "成员侧 console 写 reauth=true"          403 "${C[@]}" -groups "$G" -extra "matrspace.com/channel=console,matrspace.com/reauth=true"
ix "mcp 写 approval"                       403 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=mcp,matrspace.com/approval=ns/x"
# 请求头名不区分大小写，apiserver 把附加信息键一律转成小写再授权，所以大写的键等同于小写的键。
ix "附加信息键写成大写（按小写键授权）"        200 "${C[@]}" -groups "$G" -extra "matrspace.com/Channel=console"
ix "附加信息键写成大写、值不允许"              403 "${C[@]}" -groups "$G" -extra "matrspace.com/Channel=mcp"
ix "组不在清单里"                           403 "${C[@]}" -groups "matr:authenticated,matr:workspace:other:member"
ix "模拟 system:masters 组"                403 "${C[@]}" -groups "system:masters"
ix "模拟客户自己的组（未列名）"               403 "${C[@]}" -groups "customer-admins"
ix "不带组、不带附加信息（对照，SelfSubjectReview）" 201 "${C[@]}" -user "matr:user:alice" -groups "" -method POST -path /apis/authentication.k8s.io/v1/selfsubjectreviews -body '{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview"}'
ix "模拟节点用户名（user-info 模式不适用）"    403 "${C[@]}" -user "system:node:v05-m1-control-plane" -groups "" -path /api/v1/nodes
ix "模拟 ServiceAccount 用户名（不适用）"      403 "${C[@]}" -user "system:serviceaccount:kube-system:default" -groups "" -path /api/v1/namespaces/kube-system/configmaps
# (u1) 的残余风险：users 不限名时，console 身份可以模拟按用户名授权的系统身份与客户按用户名绑定的主体。
ix "(u1) 残余：模拟 system:kube-controller-manager 读 kube-system Secret" 200 "${C[@]}" -user "system:kube-controller-manager" -groups "" -path /api/v1/namespaces/kube-system/secrets
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" create clusterrolebinding v05-customer-user --clusterrole=cluster-admin --user=customer-admin@example.invalid >/dev/null 2>&1 || true
ix "(u1) 残余：模拟客户按用户名绑定的 cluster-admin 主体" 200 "${C[@]}" -user "customer-admin@example.invalid" -groups "" -path /api/v1/namespaces/kube-system/secrets
ix "(u1) 残余在 mcp 一侧仍受上限约束（读 Secret）"           403 "${Mc[@]}" -user "customer-admin@example.invalid" -groups "" -extra "matrspace.com/channel=mcp" -path /api/v1/namespaces/kube-system/secrets
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" delete clusterrolebinding v05-customer-user >/dev/null 2>&1 || true

echo "== 三、旧 impersonate 与受限规则并存（误绑）"
ix "mcp 读 Secret（误绑前）" 403 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=mcp" -path /api/v1/namespaces/$NS/secrets
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" apply -f - >/dev/null <<'EOY'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: v05-legacy-impersonate}
rules:
  # 与 cluster-admin 的通配等效的那一部分：两个组里全部资源的旧 impersonate。
  - {apiGroups: ["", "authentication.k8s.io"], resources: ["*"], verbs: ["impersonate"]}
EOY
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" create clusterrolebinding v05-legacy-impersonate --clusterrole=v05-legacy-impersonate --serviceaccount=matr-system:matr-impersonator-mcp >/dev/null
sleep 2
ix "mcp 读 Secret（误绑旧 impersonate 之后：回退到旧动词放行）" 200 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=mcp" -path /api/v1/namespaces/$NS/secrets
ix "mcp 写 channel=console（误绑之后也放行）"                   200 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=console" -path /api/v1/namespaces/$NS/secrets
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" delete clusterrolebinding v05-legacy-impersonate >/dev/null
kubectl --kubeconfig "$KUBE/v05-m1.kubeconfig" delete clusterrole v05-legacy-impersonate >/dev/null
sleep 2
ix "mcp 读 Secret（解除误绑后）" 403 "${Mc[@]}" -groups "$G" -extra "matrspace.com/channel=mcp" -path /api/v1/namespaces/$NS/secrets
summary "v05-m1 主路径"
