#!/usr/bin/env bash
# 在服务器上构建原型与测试工作负载镜像（FROM scratch，不拉基础镜像），并载入各 kind 集群。
source "$(dirname "$0")/env.sh"
cd "$SRC"
CGO_ENABLED=0 go build -o "$BIN" ./cmd/v05
mkdir -p "$RUN/img" && cp "$BIN" "$RUN/img/v05"
printf 'FROM scratch\nCOPY v05 /v05\nENTRYPOINT ["/v05"]\n' > "$RUN/img/Dockerfile"
docker build -q -t v05-testapp:dev "$RUN/img"
for c in ${CLUSTERS:-v05-hub v05-m1 v05-m2}; do kind load docker-image v05-testapp:dev --name "$c" >/dev/null; done
echo "构建完成：$BIN"
