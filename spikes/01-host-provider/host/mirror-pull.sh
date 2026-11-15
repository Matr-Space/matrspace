#!/usr/bin/env bash
# 按 images.lock（“上游引用 digest” 两列）把镜像拉进本机 containerd 的命名空间 $NS（默认 k8s.io）。
# registry.k8s.io 的镜像在验证服务器的网络里只能经镜像站 k8s.m.daocloud.io 取，所以按上游 digest
# 从镜像站拉取（内容按 digest 寻址，拉到的就是上游那份），再打回上游的名字；其余仓库直接按 digest 拉取。
# 用法（root）：mirror-pull.sh <images.lock> [只拉匹配的 grep -E 模式]
set -o errexit -o nounset -o pipefail

lock="$1"
pattern="${2:-.}"
CTR="${CTR:-ctr}"
NS="${NS:-k8s.io}"

grep -v '^#' "${lock}" | grep -E -- "${pattern}" | while read -r ref digest; do
  [ -n "${ref}" ] || continue
  host="${ref%%/*}"
  rest="${ref#*/}"
  repo="${rest%:*}"
  case "${host}" in
    registry.k8s.io) src="k8s.m.daocloud.io/${repo}@${digest}" ;;
    docker.io) src="docker.m.daocloud.io/${repo}@${digest}" ;; # Docker Hub 在服务器上不可达（第二段补）
    *) src="${host}/${repo}@${digest}" ;;
  esac
  have="$(${CTR} -n "${NS}" images ls -q "name==${ref}" 2>/dev/null || true)"
  if [ -n "${have}" ] &&
    [ "$(${CTR} -n "${NS}" images ls "name==${ref}" | awk 'NR==2{print $3}')" = "${digest}" ]; then
    echo "已有 ${ref} ${digest}"
    continue
  fi
  for i in 1 2 3; do
    if ${CTR} -n "${NS}" images pull --platform linux/amd64 "${src}" >/dev/null; then break; fi
    [ "${i}" = 3 ] && { echo "拉取失败 ${src}" >&2; exit 1; }
    sleep 5
  done
  ${CTR} -n "${NS}" images tag --force "${src}" "${ref}" >/dev/null
  got="$(${CTR} -n "${NS}" images ls "name==${ref}" | awk 'NR==2{print $3}')"
  if [ "${got}" != "${digest}" ]; then
    echo "digest 不符 ${ref}：${got} != ${digest}" >&2
    exit 1
  fi
  echo "已拉取 ${ref} ${digest}（来源 ${src%%/*}）"
done
