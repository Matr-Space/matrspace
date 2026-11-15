#!/bin/bash
# 启动两个配了 zot 自带同步的 zot（v2.1.23 与 v2.1.21），源是 v10-zot（ext/**）与 v10-dist（fb/**）。
set -euo pipefail
WORK=${WORK:-$HOME/validations/v10}
CFG=$WORK/src/spike/lab/cfg
ZOT=ghcr.io/project-zot/zot-linux-amd64
for spec in "v10-zotsync 21002 v2.1.23" "v10-zotsync21 21005 v2.1.21"; do
  set -- $spec
  docker rm -f "$1" >/dev/null 2>&1 || true
  sudo rm -rf "$WORK/data/$1"; mkdir -p "$WORK/data/$1"
  docker run -d --name "$1" --network v10-net -p "127.0.0.1:$2:5000" \
    -v "$WORK/data/$1:/var/lib/registry" -v "$CFG/zot-sync.json:/etc/zot/config.json:ro" $ZOT:$3 >/dev/null
  docker network connect v10-offline "$1"
  echo "$1 127.0.0.1:$2 ($3)"
done
