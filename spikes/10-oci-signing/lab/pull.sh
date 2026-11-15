#!/bin/bash
# 拉取验证 10 用到的仓库镜像，按上游公布的 digest 拉取（docker 按 digest 拉取时自己核对内容）。
#   ghcr.io 直连太慢（约 14 KB/s）：经 ghcr.m.daocloud.io，digest 取自 ghcr.io（digests/ghcr-digests.txt）。
#     distribution 不在该镜像站的白名单里，改用 Docker 官方的 registry 镜像（digests/hub-registry-digests.txt）。
#   Docker Hub 不可达：经 docker.m.daocloud.io，digest 取自 Docker Hub（digests/hub-*.txt，在能访问 Docker Hub 的机器上取得）。
# Harbor online installer 另行下载，sha256 按 GitHub 发布页的 digest 核对后放到 $WORK/dl/。
set -u
D=$(cd "$(dirname "$0")" && pwd)/digests
while read -r ref dg; do
  repo=${ref%:*}; tag=${ref##*:}
  [ "$repo" = distribution/distribution ] && continue
  docker pull -q "ghcr.m.daocloud.io/$repo@$dg" && docker tag "ghcr.m.daocloud.io/$repo@$dg" "ghcr.io/$repo:$tag" || echo "FAILED $ref $dg"
done < "$D/ghcr-digests.txt"
while read -r ref dg; do
  docker pull -q "docker.m.daocloud.io/library/registry@$dg" && docker tag "docker.m.daocloud.io/library/registry@$dg" "$ref" || echo "FAILED $ref $dg"
done < "$D/hub-registry-digests.txt"
while read -r n dg; do
  [ -z "$dg" ] && continue
  docker pull -q "docker.m.daocloud.io/goharbor/$n@$dg" && docker tag "docker.m.daocloud.io/goharbor/$n@$dg" "goharbor/$n:v2.15.5" || echo "FAILED $n $dg"
done < "$D/hub-digests.txt"
docker images --digests | grep -E "zot|registry|goharbor"
