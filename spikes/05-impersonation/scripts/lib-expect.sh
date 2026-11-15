#!/usr/bin/env bash
# 用例断言的小工具，由 t-*.sh source。用例会失败，不能在 set -e 下运行。
set +e +o pipefail
pass=0; total=0
# kx <用例> <ok|deny> <kubeconfig 名> <kubectl 参数...>：ok 要求退出码 0；deny 要求非 0。输出首行原因。
kx() {
  local name="$1" want="$2" kcfg="$3"; shift 3
  total=$((total+1))
  local out rc
  out=$(kubectl --kubeconfig "$KUBE/$kcfg.kubeconfig" "$@" 2>&1); rc=$?
  local got=ok; [ $rc -ne 0 ] && got=deny
  local why; why=$(echo "$out" | grep -m1 -E "Error|error|denied|Forbidden|forbidden" | cut -c1-300)
  [ -z "$why" ] && why=$(echo "$out" | head -n 1 | cut -c1-200)
  if [ "$got" = "$want" ]; then pass=$((pass+1)); echo "PASS [$want] $name | $why"; else echo "FAIL [want $want got $got] $name | $why"; fi
}
# ix <用例> <期望状态码> <imp 参数...>：以 impersonator 直接请求 apiserver。
ix() {
  local name="$1" want="$2"; shift 2
  total=$((total+1))
  local out code
  out=$("$BIN" imp -name "$name" "$@" 2>&1)
  code=$(echo "$out" | sed -n 's/.*"code":\([0-9]*\).*/\1/p')
  if [ "$code" = "$want" ]; then pass=$((pass+1)); echo "PASS [$want] $out"; else echo "FAIL [want $want] $out"; fi
}
summary() { echo "合计：$pass/$total 通过（$1）"; }
