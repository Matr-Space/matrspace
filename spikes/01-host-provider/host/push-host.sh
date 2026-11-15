#!/usr/bin/env bash
# 在验证服务器上运行：把缓存（主机二进制、kubeadm/kubelet/kubectl、镜像归档）复制到虚拟机，执行 prep.sh。
# 用法：push-host.sh <地址>...
# 连接用 $SSH_KEY（平台入网专用的一把密钥，已由 Mac 侧经 lab.sh 加进虚拟机 matr 的 authorized_keys），
# 主机密钥按 $V01/keys/known_hosts 严格核对（内容取自 hack/lab 为每台虚拟机预生成的主机密钥）。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../env.sh"

SSHO=(-i "${SSH_KEY}" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes
  -o UserKnownHostsFile="${V01}/keys/known_hosts" -o ConnectTimeout=10)

stage="$(mktemp -d)"
trap 'rm -rf "${stage}"' EXIT
cat >"${stage}/versions.env" <<EOF
CONTAINERD_VERSION=${CONTAINERD_VERSION}
CNI_PLUGINS_VERSION=${CNI_PLUGINS_VERSION}
CRICTL_VERSION=${CRICTL_VERSION}
K8S_VERSION=${K8S_VERSION}
K8S_VERSIONS_STAGED="${K8S_VERSIONS_STAGED}"
PAUSE_IMAGE=registry.k8s.io/pause:3.10.2
EOF

for ip in "$@"; do
  log "== ${ip}"
  ssh "${SSHO[@]}" "${SSH_USER}@${ip}" 'rm -rf /tmp/v01-host && mkdir -p /tmp/v01-host/k8s'
  scp -q "${SSHO[@]}" "${stage}/versions.env" "${SPIKE}/host/prep.sh" \
    "${V01}"/cache/host/{containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz,runc.amd64,cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz,crictl-${CRICTL_VERSION}-linux-amd64.tar.gz,containerd.service,kubelet.service,10-kubeadm.conf} \
    "${V01}/cache/images/workload.tar" "${V01}/cache/images/workload.lock" \
    "${SSH_USER}@${ip}:/tmp/v01-host/"
  scp -q -r "${SSHO[@]}" "${V01}"/cache/k8s/* "${SSH_USER}@${ip}:/tmp/v01-host/k8s/"
  ssh "${SSHO[@]}" "${SSH_USER}@${ip}" 'sudo bash /tmp/v01-host/prep.sh /tmp/v01-host && sudo rm -rf /tmp/v01-host' \
    2>&1 | tee "${V01}/logs/prep-${ip}.log" | tail -n 12
done
