#!/usr/bin/env bash
# 在服务器上从源码构建 clusteradm v1.4.0，装到 ~/validations/v02/bin（只需一次）。
# clusteradm v1.4.0 要求 Go ≥ 1.26.2，本机 Go 1.26.1 会经 GOPROXY 自动切换到更新的工具链。
source "$(dirname "$0")/env.sh"
mkdir -p "${V02_HOME}/bin"
GOBIN="${V02_HOME}/bin" go install "open-cluster-management.io/clusteradm/cmd/clusteradm@${OCM_VERSION}" \
  > "${LOG_DIR}/build-clusteradm.log" 2>&1
clusteradm version
