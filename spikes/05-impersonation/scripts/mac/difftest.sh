#!/usr/bin/env bash
# 复核意见 r05-4 的补测：允许清单加到 240 份、用户加到 600 个，在 Mac 的 envtest 上重跑差分测试。
# 授权链与 v05-scale 相同（Node、RBAC，之后接按选择器授权的测试 webhook）。每轮用一套新的 envtest，
# 因为 envtest 没有命名空间控制器，上一轮的命名空间删不掉。
#   ENVTEST_BIN=... V05_DIR=... mac/difftest.sh <名字> <种子> [其余 difftest 参数...]
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
: "${ENVTEST_BIN:?设 ENVTEST_BIN}" "${V05_DIR:?设 V05_DIR}"
name="$1" seed="$2"; shift 2
mkdir -p "$V05_DIR/out"
bash "$HERE/envtest.sh" up v05-scale 20550 "" authz
"$V05_DIR/bin/v05" difftest -kubeconfig "$V05_DIR/kube/v05-scale.kubeconfig" -webhook-listen 127.0.0.1:20595 \
  -cases "${CASES:-2400}" -mcp "${MCP:-240}" -users "${USERS:-600}" -seed "$seed" -out "$V05_DIR/out/$name.json" "$@" \
  2>&1 | tee "$V05_DIR/out/$name.log"
bash "$HERE/envtest.sh" down v05-scale
