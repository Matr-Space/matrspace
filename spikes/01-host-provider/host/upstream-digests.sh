#!/usr/bin/env bash
# 在一台能直接访问 registry.k8s.io 的机器上运行（验证服务器只能经镜像站拉取），
# 读出上游镜像的清单 digest（多架构时是 index 的 digest），写成 “上游引用 digest” 两列。
# 服务器上 mirror-pull.sh 按这份清单经镜像站按 digest 拉取，再打回上游的名字。
# 用法：upstream-digests.sh <镜像引用>... > images.lock
set -o errexit -o nounset -o pipefail

accept='application/vnd.oci.image.index.v1+json,application/vnd.docker.distribution.manifest.list.v2+json,application/vnd.oci.image.manifest.v1+json,application/vnd.docker.distribution.manifest.v2+json'

for ref in "$@"; do
  host="${ref%%/*}"
  rest="${ref#*/}"
  repo="${rest%:*}"
  tag="${rest##*:}"
  hdr=(-H "Accept: ${accept}")
  if [ "${host}" != registry.k8s.io ]; then
    # quay.io 与 ghcr.io 匿名拉取也要先取令牌
    case "${host}" in
      ghcr.io) tok="$(curl -fsSL "https://ghcr.io/token?scope=repository:${repo}:pull" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')" ;;
      *) tok="" ;;
    esac
    if [ -n "${tok}" ]; then hdr+=(-H "Authorization: Bearer ${tok}"); fi
  fi
  d="$(curl -fsSL -o /dev/null -D - "${hdr[@]}" "https://${host}/v2/${repo}/manifests/${tag}" |
    tr -d '\r' | awk 'tolower($1)=="docker-content-digest:"{print $2}' | tail -n 1)"
  [ -n "${d}" ] || { echo "取不到 ${ref} 的 digest" >&2; exit 1; }
  echo "${ref} ${d}"
done
