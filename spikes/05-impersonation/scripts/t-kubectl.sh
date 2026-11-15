#!/usr/bin/env bash
# kubectl 的完整工作流（发现、apply、exec、日志、watch、端口转发），全部经网关 /clusters/<集群> → 隧道 → agent。
#   t-kubectl.sh <集群 m1|m2|hub> <令牌> [命名空间]
# 每一步输出 PASS / FAIL；最后一行是通过数与总数。
source "$(dirname "$0")/env.sh"
C="$1"; T="$2"; NS="${3:-shop-storefront}"
K="kubectl --kubeconfig $KUBE/gw-$C-$T.kubeconfig"
APP="$SRC/manifests/member/10-testapp.yaml"
pass=0; total=0
step() { # <名字> <命令...>：命令退出码为 0 即通过
  local name="$1"; shift
  total=$((total+1))
  local out
  if out=$("$@" 2>&1); then pass=$((pass+1)); echo "PASS $name"; else echo "FAIL $name: $(echo "$out" | tail -n 3 | tr '\n' ' ')"; fi
  echo "$out" | head -n 8 | sed 's/^/    | /'
}
has() { grep -q -- "$1"; }

step "发现：api-versions"        $K api-versions
step "发现：api-resources"       $K api-resources --namespaced=true -o name
step "发现：version"             $K version -o json
step "发现：explain（OpenAPI v3）" $K explain deployment.spec.replicas
step "apply（客户端）"            $K apply -f "$APP"
step "apply --server-side"       $K apply --server-side --force-conflicts -f "$APP"
step "diff（服务端 dry-run）"     bash -c "$K diff -f $APP; [ \$? -le 1 ]"
step "rollout status（watch）"    $K -n "$NS" rollout status deploy/testapp --timeout=120s
step "get pods"                   $K -n "$NS" get pods -l app=testapp -o wide
step "get -w（watch 5 秒）"        bash -c "timeout 5 $K -n $NS get pods -w -l app=testapp | grep -q testapp"
step "logs"                       bash -c "$K -n $NS logs deploy/testapp --tail=2 | grep -q 'testapp tick'"
# 流式日志：判定“被授权、拿到首行、连接保持到超时”（timeout 的退出码 124）。后续行能否持续到达取决于 kubelet 的
# fsnotify；验证服务器的 inotify 实例数已用满时 kubelet 跟不了日志，直连 apiserver 也一样（报告的环境限制）。
step "logs -f（流式 4 秒）"         bash -c "timeout 4 $K -n $NS logs -f deploy/testapp --tail=1 > $RUN/logs-f.out; rc=\$?; cat $RUN/logs-f.out; [ \$rc -eq 124 ] && grep -q 'testapp tick' $RUN/logs-f.out"
step "exec"                       bash -c "$K -n $NS exec deploy/testapp -- /v05 testapp hello-exec | grep -q 'exec on .*hello-exec'"
step "exec -i（stdin）"            bash -c "echo stdin | $K -n $NS exec -i deploy/testapp -- /v05 testapp hello-stdin | grep -q 'hello-stdin'"
step "port-forward"               bash -c "($K -n $NS port-forward deploy/testapp 20530:8080 >/dev/null 2>&1 & echo \$! > $RUN/pf.pid); sleep 3; r=\$(curl -s --max-time 5 http://127.0.0.1:20530/); kill \$(cat $RUN/pf.pid); echo \"\$r\"; echo \"\$r\" | grep -q 'testapp ok'"
step "auth whoami"                $K auth whoami
step "auth can-i"                 bash -c "$K -n $NS auth can-i create deployments | grep -qx yes"
step "auth can-i --list"          $K -n "$NS" auth can-i --list
step "get events"                 $K -n "$NS" get events
step "get secrets"                $K -n "$NS" get secrets
step "scale（子资源）"             $K -n "$NS" scale deploy/testapp --replicas=1
step "label / annotate（patch）"   $K -n "$NS" label cm testapp-config v05=yes --overwrite
step "delete"                     $K delete -f "$APP" --wait=true --timeout=60s
echo "合计：$pass/$total 通过（集群 $C，令牌 $T）"
