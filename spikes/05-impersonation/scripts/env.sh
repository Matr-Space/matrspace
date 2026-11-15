#!/usr/bin/env bash
# 验证 5 的公共环境，由其余脚本 source。脚本都在验证服务器上运行（工作目录 ~/validations/v05）。
# 连接信息不写进仓库：从 Mac 同步与登录时用环境变量 MATR_LAB_SSH、MATR_LAB_KEY（见 sync.sh）。
set -euo pipefail
V05_DIR="${V05_DIR:-$HOME/validations/v05}"
SRC="$V05_DIR/src"
RUN="$V05_DIR/run"
KUBE="$V05_DIR/kube"
BIN="${BIN:-$V05_DIR/bin/v05}"
OUT="$V05_DIR/out"
# V05_PATH_PREFIX：在 Mac 上补做实验时，让 envtest 自带的 kubectl 排在前面。
export PATH="${V05_PATH_PREFIX:+$V05_PATH_PREFIX:}/usr/local/go/bin:/usr/local/bin:$PATH"
export GOPROXY=https://goproxy.cn,direct GOFLAGS=-mod=mod GOWORK=off GOTOOLCHAIN=local
mkdir -p "$RUN" "$KUBE" "$OUT" "$V05_DIR/bin"
kc() { kubectl --kubeconfig "$KUBE/$1.kubeconfig" "${@:2}"; }
