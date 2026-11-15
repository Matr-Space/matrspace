#!/bin/bash
# 在验证服务器上启动验证 10 的 zot 与 distribution（Harbor 见 harbor.sh，带同步的 zot 见 up-sync.sh）。
# 每次都从空数据开始。端口只用 21000–21099 并只绑 127.0.0.1；容器、网络以 v10- 开头。
# 镜像是 pull.sh 按上游 digest 拉取后打的标签。
#   v10-zot   zot v2.1.23  21000  源仓库：发布者推送与签名的地方；⑥ 的内置校验也在这里测
#   v10-zot2  zot v2.1.23  21006  镜像目标
#   v10-zot21 zot v2.1.21  21001  镜像目标（版本下限）
#   v10-dist  distribution 3.1.2（Docker 官方 registry 镜像）21003  镜像目标
#   v10-reg2  distribution 2.8.3 21004  镜像目标（旧版，对照）
set -euo pipefail
WORK=${WORK:-$HOME/validations/v10}
CFG=$WORK/src/spike/lab/cfg
ZOT=ghcr.io/project-zot/zot-linux-amd64
NAMES="v10-zot v10-zot2 v10-zot21 v10-dist v10-reg2"
docker rm -f $NAMES >/dev/null 2>&1 || true
for n in $NAMES; do sudo rm -rf "$WORK/data/$n"; mkdir -p "$WORK/data/$n"; done
docker network inspect v10-net >/dev/null 2>&1 || docker network create v10-net >/dev/null
# 断网验签用的隔离网络：--internal，没有出口。验签进程只接在这张网上。
docker network inspect v10-offline >/dev/null 2>&1 || docker network create --internal v10-offline >/dev/null
run() {
  local name=$1 port=$2; shift 2
  docker run -d --name "$name" --network v10-net -p "127.0.0.1:$port:5000" \
    -v "$WORK/data/$name:/var/lib/registry" "$@" >/dev/null
  docker network connect v10-offline "$name"
  if docker network inspect v10-harbor_harbor >/dev/null 2>&1; then docker network connect v10-harbor_harbor "$name"; fi
  echo "$name 127.0.0.1:$port"
}
run v10-zot   21000 -v "$CFG/zot.json:/etc/zot/config.json:ro" $ZOT:v2.1.23
run v10-zot2  21006 -v "$CFG/zot.json:/etc/zot/config.json:ro" $ZOT:v2.1.23
run v10-zot21 21001 -v "$CFG/zot.json:/etc/zot/config.json:ro" $ZOT:v2.1.21
run v10-dist  21003 -v "$CFG/dist.yml:/etc/distribution/config.yml:ro" registry:3.1.2
run v10-reg2  21004 -v "$CFG/dist.yml:/etc/docker/registry/config.yml:ro" registry:2.8.3
for p in 21000 21006 21001 21003 21004; do
  for i in $(seq 1 30); do curl -sf -o /dev/null "http://127.0.0.1:$p/v2/" && break; sleep 1; done
done
