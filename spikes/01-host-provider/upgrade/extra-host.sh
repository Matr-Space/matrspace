#!/usr/bin/env bash
# 第二段的主机补充：在 v01-prep 快照之上，把 v1.35.10 的 kubeadm/kubelet/kubectl、第二段另用的镜像
# （images.extra.lock）与本地卷驱动的数据目录准备好。在验证服务器上运行。
# 用法：extra-host.sh cache          在服务器上按 digest 拉取 images.extra.lock 的镜像并导出成归档
#       extra-host.sh push <地址>...  复制到虚拟机、导入并逐个核对 digest
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

lock="${V01}/cache/images/extra.lock"
tar="${V01}/cache/images/extra.tar"

case "$1" in
  cache)
    grep -v '^#' "${SPIKE}/upgrade/images.extra.lock" | grep . >"${lock}"
    sudo NS=v01 bash "${SPIKE}/host/mirror-pull.sh" "${lock}"
    mapfile -t refs < <(awk '{print $1}' "${lock}")
    sudo ctr -n v01 images export --platform linux/amd64 "${tar}" "${refs[@]}"
    sudo chown "$(id -u):$(id -g)" "${tar}"
    sha256sum "${tar}" | tee "${tar}.sha256"
    ;;
  push)
    shift
    for ip in "$@"; do
      log "== ${ip}"
      vmssh "${ip}" 'rm -rf /tmp/v01-extra && mkdir -p /tmp/v01-extra/k8s'
      scp -q "${SSHO[@]}" "${tar}" "${lock}" "${SSH_USER}@${ip}:/tmp/v01-extra/"
      for v in ${K8S_VERSIONS_EXTRA}; do
        scp -q -r "${SSHO[@]}" "${V01}/cache/k8s/${v}" "${SSH_USER}@${ip}:/tmp/v01-extra/k8s/"
      done
      vmssh "${ip}" "sudo sh -s" <<EOF
set -eu
export PATH=/usr/local/sbin:/usr/local/bin:\${PATH}
for v in ${K8S_VERSIONS_EXTRA}; do
  install -d /opt/v01/k8s/\${v}
  for b in kubeadm kubelet kubectl; do install -m 0755 /tmp/v01-extra/k8s/\${v}/\${b} /opt/v01/k8s/\${v}/\${b}; done
done
ctr -n k8s.io images import --platform linux/amd64 /tmp/v01-extra/extra.tar >/dev/null
bad=0
while read -r ref digest; do
  got="\$(ctr -n k8s.io images ls "name==\${ref}" | awk 'NR==2{print \$3}')"
  [ "\${got}" = "\${digest}" ] || { echo "digest 不符 \${ref}：\${got:-无} != \${digest}"; bad=1; }
done </tmp/v01-extra/extra.lock
# local-path 的 helper Pod 默认用 docker.io/library/busybox（latest），这里打成同一份 1.37.0
ctr -n k8s.io images tag --force docker.io/library/busybox:1.37.0 docker.io/library/busybox:latest >/dev/null
rm -rf /tmp/v01-extra
ls /opt/v01/k8s/
[ "\${bad}" = 0 ] && echo "镜像 digest 全部一致"
EOF
    done
    ;;
  *) echo "用法见文件头" >&2; exit 2 ;;
esac
