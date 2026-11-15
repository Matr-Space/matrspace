#!/usr/bin/env bash
# 复核意见 r05-1 的补测：在 Mac 的 envtest 上重测冷缓存下组限名与不限名的延迟（参数同服务器第二轮：
# 2,000 个命名空间、20,000 个 RoleBinding、冷缓存、每格 1,200 个样本、12 轮交错）。授权链与 v05-scale 相同。
#   ENVTEST_BIN=... V05_DIR=... mac/latency.sh <结果名> [latency 的其余参数...]
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
: "${ENVTEST_BIN:?设 ENVTEST_BIN}" "${V05_DIR:?设 V05_DIR}"
name="$1"; shift
mkdir -p "$V05_DIR/out"
bash "$HERE/envtest.sh" up v05-lat 20570 "" authz
"$V05_DIR/bin/v05" latency -kubeconfig "$V05_DIR/kube/v05-lat.kubeconfig" -setup -namespaces 2000 -rolebindings 20000 \
  -out "$V05_DIR/out/$name.json" "$@" 2>&1 | tee "$V05_DIR/out/$name.log"
bash "$HERE/envtest.sh" down v05-lat
