#!/usr/bin/env bash
# RFC 0001 §15“绑定的防提权与项目隔离（§10.1）”一行，及 §13 里比较用户身份的批准条件，经网关 /apis 跑。
# 主路径与 (h1) 各跑一遍（复核意见 r05-2：(h1) 的判据要求“上面说的准入策略”改读附加信息后通过 §15 的用例，
# “上面说的”含 §6.10、§10.1、§13）。规则在 manifests/hub/05-iam.yaml、06-iam-main.yaml、fallback/h1-iam.yaml。
#   t-iam.sh [kubeconfig 前缀，默认 gw-apis] —— (h1) 时传 gw2-apis，并设 H1=1、HUBK=v05-m2
# §15 这一行里的“查询项目 B 的指标”“经 /ext 调用项目 B 的 scope: project 路由”原型没有对应的路径，没有测。
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/lib-expect.sh"
P="${1:-gw-apis}"
HUBK="${HUBK:-v05-hub}"
NA=matr-proj-5f1c2a7e-0000-4000-8000-00000000000a
NB=matr-proj-5f1c2a7e-0000-4000-8000-00000000000b
TMP="$RUN/iam-tmp"; mkdir -p "$TMP"
PRB() { # <文件> <命名空间> <名字> <角色> <主体组>
  cat > "$TMP/$1.yaml" <<EOF
apiVersion: iam.matrspace.com/v1alpha1
kind: ProjectRoleBinding
metadata: {name: $3, namespace: $2}
spec:
  roleRef: {name: $4}
  subjects: [{kind: User, name: "$5"}]
EOF
}
AR() { # <文件> <命名空间> <名字> <申请人>
  cat > "$TMP/$1.yaml" <<EOF
apiVersion: iam.matrspace.com/v1alpha1
kind: ApprovalRequest
metadata: {name: $3, namespace: $2}
spec: {requester: "$4", action: "delete deployment web"}
EOF
}
approve() { # <批准人>
  echo "{\"status\":{\"phase\":\"Approved\",\"approver\":\"$1\"}}"
}
kubectl --kubeconfig "$KUBE/$HUBK.kubeconfig" -n $NA delete projectrolebindings,approvalrequests --all >/dev/null 2>&1
kubectl --kubeconfig "$KUBE/$HUBK.kubeconfig" -n $NB delete projectrolebindings,approvalrequests --all >/dev/null 2>&1

PRB a-admin-by-admin  $NA b-admin-1 admin     matr:user:xavier
PRB a-admin-by-binder $NA b-admin-2 admin     matr:user:yara
PRB a-dev-by-op       $NA b-dev     developer matr:user:zack
PRB a-admin-by-op     $NA b-admin-3 admin     matr:user:olivia
PRB a-dev-by-dev      $NA b-dev-2   developer matr:user:dave
PRB b-admin-by-paadm  $NB b-admin-x admin     matr:user:carol
AR  ar-a-1     $NA ar-a-1     matr:user:dave
AR  ar-b-1     $NB ar-b-1     matr:user:gina
AR  ar-b-2     $NB ar-b-2     matr:user:gina
AR  ar-b-3     $NB ar-b-3     matr:user:gina
AR  ar-b-spoof $NB ar-b-spoof matr:user:frank
AR  ar-b-own   $NB ar-b-own   matr:user:frank

echo "== 一、防提权（§10.1：带角色组，或对角色有 bind，满足其一）"
kx "A 的管理员在 A 绑定 admin（带角色组，规则①）"                         ok   $P-t-pa-admin  create -f "$TMP/a-admin-by-admin.yaml"
kx "binder 在 A 绑定 admin（不带角色组、对 admin 有 bind，规则②）"          ok   $P-t-pa-binder create -f "$TMP/a-admin-by-binder.yaml"
kx "operator 在 A 绑定 developer（对 developer 有 bind）"                   ok   $P-t-pa-op     create -f "$TMP/a-dev-by-op.yaml"
kx "operator 在 A 绑定 admin（既不带该角色组、也没有 bind）"                 deny $P-t-pa-op     create -f "$TMP/a-admin-by-op.yaml"
kx "operator 把已有的 developer 绑定改成 admin（UPDATE 同样检查）"           deny $P-t-pa-op     -n $NA patch projectrolebinding b-dev --type=merge -p '{"spec":{"roleRef":{"name":"admin"}}}'
kx "developer 在 A 建绑定（没有绑定的写权限，RBAC）"                         deny $P-t-pa-dev    create -f "$TMP/a-dev-by-dev.yaml"

echo "== 二、§13 申请人等于请求的用户"
kx "A 的开发者建审批对象，申请人是自己"                                     ok   $P-t-pa-dev    create -f "$TMP/ar-a-1.yaml"
kx "B 的开发者建审批对象，申请人是自己（三个）"                              ok   $P-t-pb-dev    create -f "$TMP/ar-b-1.yaml" -f "$TMP/ar-b-2.yaml" -f "$TMP/ar-b-3.yaml"
kx "B 的开发者建审批对象，申请人写成别人"                                   deny $P-t-pb-dev    create -f "$TMP/ar-b-spoof.yaml"
kx "B 的管理员建自己的审批对象"                                             ok   $P-t-pb-admin  create -f "$TMP/ar-b-own.yaml"

echo "== 三、项目隔离（§10.1）"
kx "A 的管理员在 B 建绑定"                                                  deny $P-t-pa-admin  create -f "$TMP/b-admin-by-paadm.yaml"
kx "A 的管理员列出 B 的审批对象"                                            deny $P-t-pa-admin  -n $NB get approvalrequests
kx "A 的管理员读取 B 的审批对象"                                            deny $P-t-pa-admin  -n $NB get approvalrequest ar-b-1
kx "A 的管理员（带重新认证）批准 B 的审批对象"                               deny $P-t-pa-admin-reauth -n $NB patch approvalrequest ar-b-1 --subresource=status --type=merge -p "$(approve matr:user:carol)"
kx "A 的管理员列出 A 的审批对象（对照）"                                     ok   $P-t-pa-admin  -n $NA get approvalrequests

echo "== 四、§13 批准的条件"
kx "B 的管理员批准，没有重新认证"                                           deny $P-t-pb-admin        -n $NB patch approvalrequest ar-b-1 --subresource=status --type=merge -p "$(approve matr:user:frank)"
kx "B 的管理员用个人访问令牌（带重新认证）批准：凭据类别不是 session"          deny $P-t-pb-admin-pat    -n $NB patch approvalrequest ar-b-1 --subresource=status --type=merge -p "$(approve matr:user:frank)"
kx "B 的管理员经 mcp 批准"                                                  deny $P-t-pb-admin-mcp    -n $NB patch approvalrequest ar-b-1 --subresource=status --type=merge -p "$(approve matr:user:frank)"
kx "B 的管理员（带重新认证）批准时把批准人写成别人"                           deny $P-t-pb-admin-reauth -n $NB patch approvalrequest ar-b-1 --subresource=status --type=merge -p "$(approve matr:user:zoe)"
kx "operator（能写 status、没有 approve，带重新认证）批准 A 的审批对象"        deny $P-t-pa-op           -n $NA patch approvalrequest ar-a-1 --subresource=status --type=merge -p "$(approve matr:user:olivia)"
kx "B 的管理员（带重新认证）批准自己的审批对象（两人规则）"                    deny $P-t-pb-admin-reauth -n $NB patch approvalrequest ar-b-own --subresource=status --type=merge -p "$(approve matr:user:frank)"
kx "B 的管理员（带重新认证）批准 B 的开发者的审批对象（对照）"                 ok   $P-t-pb-admin-reauth -n $NB patch approvalrequest ar-b-1 --subresource=status --type=merge -p "$(approve matr:user:frank)"

echo "== 五、绕过网关，以 hub console 身份直接请求 apiserver：准入看到的“用户”由谁决定"
H=(-kubeconfig "$KUBE/gw-${HUBK#v05-}.kubeconfig" -namespace matr-platform -sa matr-hub-impersonator-console)
[ "$HUBK" = v05-m2 ] && H=(-kubeconfig "$KUBE/gw-m2hub.kubeconfig" -namespace matr-platform -sa matr-hub-impersonator-console)
G=matr:authenticated,matr:project:shop:pb:admin
EX="matrspace.com/channel=console,matrspace.com/credential=session,matrspace.com/reauth=true,matrspace.com/path=hub"
ST=/apis/iam.matrspace.com/v1alpha1/namespaces/$NB/approvalrequests
if [ -n "${H1:-}" ]; then
ix "(h1) impersonator 自报 matrspace.com/user=zed，批准人写 zed：放行（取值不受 RBAC 限定）" 200 "${H[@]}" -user matr:proxy -groups $G -extra "$EX,matrspace.com/user=matr:user:zed" -method PATCH -path $ST/ar-b-2/status -body "$(approve matr:user:zed)"
ix "(h1) 不带 matrspace.com/user：拒绝（策略在缺值时拒绝；准入拒绝不设 reason 时是 422）" 422 "${H[@]}" -user matr:proxy -groups $G -extra "$EX" -method PATCH -path $ST/ar-b-3/status -body "$(approve matr:user:frank)"
else
ix "主路径 impersonator 自报用户名 zed，批准人写 zed：放行（hub 侧 users 不限名）"          200 "${H[@]}" -user matr:user:zed -groups $G -extra "$EX" -method PATCH -path $ST/ar-b-2/status -body "$(approve matr:user:zed)"
fi
summary "iam（${P}）"
