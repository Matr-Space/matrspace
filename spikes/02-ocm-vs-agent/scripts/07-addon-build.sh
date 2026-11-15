#!/usr/bin/env bash
# 编译 addon 原型：hub 侧管理器（宿主机进程）与成员侧 agent 替身（scratch 镜像，kind load 进成员集群）。
source "$(dirname "$0")/env.sh"

cd "${SPIKE_DIR}/addon"
go mod tidy >/dev/null
CGO_ENABLED=0 go build -trimpath -o bin/manager ./cmd/manager
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/agent ./cmd/agent
docker build -q -t spike.local/v02-agent:dev . >/dev/null
for c in "$@"; do
  kind load docker-image spike.local/v02-agent:dev --name "${c}" >/dev/null
done
ls -l bin/
docker image inspect spike.local/v02-agent:dev --format '镜像 {{.Id}} {{.Size}} 字节'
