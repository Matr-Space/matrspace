#!/usr/bin/env bash
# 删除验证 5 建的 kind 集群与镜像，停掉网关与 agent 进程。
source "$(dirname "$0")/env.sh"
pkill -f "$BIN " || true
for c in v05-hub v05-m1 v05-m2 v05-scale; do kind delete cluster --name "$c" || true; done
docker image rm v05-testapp:dev 2>/dev/null || true
