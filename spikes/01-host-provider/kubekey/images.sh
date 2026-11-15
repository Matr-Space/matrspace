#!/usr/bin/env bash
# KubeKey 对照组的镜像：
#   push <地址>...   把服务器上按 digest 拉好的 Calico、busybox、local-path 镜像（workload.tar、extra.tar）导入节点
#   verify <地址>... 列出节点上全部镜像的 digest，与上游 digest（host/images.lock、upgrade/images.extra.lock）逐个核对。
#                    kk 经 k8s.m.daocloud.io 按标签拉取的 kube-* / coredns / pause 也在其中（名字是镜像站的），按仓库路径与标签对到上游
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"
case "$1" in
  push)
    shift
    for ip in "$@"; do
      scp -q "${SSHO[@]}" "${V01}/cache/images/workload.tar" "${V01}/cache/images/extra.tar" "${SSH_USER}@${ip}:/tmp/"
      vmssh "${ip}" 'sudo sh -c "ctr -n k8s.io images import --platform linux/amd64 /tmp/workload.tar >/dev/null && ctr -n k8s.io images import --platform linux/amd64 /tmp/extra.tar >/dev/null && ctr -n k8s.io images tag --force docker.io/library/busybox:1.37.0 docker.io/library/busybox:latest >/dev/null; rm -f /tmp/workload.tar /tmp/extra.tar; echo imported $(hostname)"'
    done
    ;;
  verify)
    shift
    want="$(cat "${SPIKE}/host/images.lock" "${SPIKE}/upgrade/images.extra.lock" | grep -v '^#' | awk 'NF==2{r=$1; sub(/^[^\/]+\//,"",r); print r, $2}')"
    for ip in "$@"; do
      echo "## ${ip}"
      vmssh "${ip}" 'sudo ctr -n k8s.io images ls' | awk 'NR>1 && $1 !~ /^sha256:/ {print $1, $3}' | while read -r ref dig; do
        key="${ref#*/}"
        case "${ref}" in k8s.m.daocloud.io/*) key="${ref#k8s.m.daocloud.io/}" ;; esac
        exp="$(echo "${want}" | awk -v k="${key}" '$1==k{print $2}')"
        if [ -z "${exp}" ]; then echo "无上游记录 ${ref} ${dig}"; elif [ "${exp}" = "${dig}" ]; then echo "一致 ${ref}"; else echo "不一致 ${ref} ${dig} != ${exp}"; fi
      done
    done
    ;;
esac
