#!/usr/bin/env bash
# 构建原型与上游二进制。用法：build.sh [race]
#   不带参数：$BIN/ 下的普通构建；带 race：$BIN/race/ 下的 -race 构建。
set -euo pipefail
. "$(dirname "$0")/env.sh"
out=$BIN; flags=()
if [[ "${1:-}" == race ]]; then out=$BIN/race; flags=(-race); fi
# MODFILE：换一份 go.mod 构建原型（patched-races.sh 生成的、replace 到打过补丁的 remotedialer），
# 产物放 $OUT（默认 $BIN/race-patched）。只构建原型，不构建上游二进制。
if [[ -n "${MODFILE:-}" ]]; then
  out=${OUT:-$BIN/race-patched}; mkdir -p "$out"; cd "$SPIKE"
  for c in v03-pki v03-lb v03-gateway v03-agents v03-load; do
    go build "${flags[@]}" -modfile="$MODFILE" -o "$out/$c" ./cmd/$c
  done
  ls -la "$out"; exit 0
fi
mkdir -p "$out"
cd "$SPIKE"
for c in v03-pki v03-lb v03-gateway v03-agents v03-load; do
  go build "${flags[@]}" -o "$out/$c" ./cmd/$c
done
# 上游 apiserver-network-proxy v0.37.1 的 proxy-server 与 proxy-agent，从模块源码构建
#（registry.k8s.io 的晋升清单里还没有 v0.37.1 的镜像）。
cd "$SPIKE/anpbin"
go build "${flags[@]}" -o "$out/proxy-server" sigs.k8s.io/apiserver-network-proxy/cmd/server
go build "${flags[@]}" -o "$out/proxy-agent" sigs.k8s.io/apiserver-network-proxy/cmd/agent
ls -la "$out"
