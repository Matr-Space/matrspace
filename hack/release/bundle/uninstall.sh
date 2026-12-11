#!/usr/bin/env bash
# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# 卸载 install.sh 装的东西。
#
# 全新主机模式（/etc/matrspace/install.env 里 MODE=host）：kubeadm reset，停掉并删除 kubelet、containerd、
#   Kubernetes 与 Cilium 留在主机上的文件、网卡与 iptables 链，删除安装的二进制与 systemd 单元，恢复 /etc/hosts。
#   这台主机上的全部容器与数据（含 etcd）都会删除，不能恢复。
# 已有集群模式（--kubeconfig）：只删 MatrSpace 的 release 与命名空间；CRD 与其中的数据默认保留（--purge 才删）。

set -o nounset
set -o pipefail

STATE_DIR=/etc/matrspace
ASSUME_YES=0
PURGE=0
KUBECONFIG_PATH=""

usage() {
  cat <<'EOF'
用法：
  sudo ./uninstall.sh [--yes] [--purge]              拆除 install.sh 在这台主机上装的全部内容（含 Kubernetes）
  ./uninstall.sh --kubeconfig <文件> [--yes] [--purge] 从已有集群上卸载 MatrSpace

  --purge   全新主机模式：连 /etc/matrspace（根 CA、管理员口令）一起删除；
            已有集群模式：连 MatrSpace 的 CRD（以及其中的全部平台数据）一起删除
  --yes     不询问
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --yes | -y) ASSUME_YES=1; shift ;;
    --purge) PURGE=1; shift ;;
    --kubeconfig) KUBECONFIG_PATH="$2"; shift 2 ;;
    -h | --help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

confirm() {
  [ "${ASSUME_YES}" = 1 ] && return 0
  [ -t 0 ] || { echo "非交互运行时需要 --yes" >&2; exit 1; }
  printf '%s [y/N] ' "$1"
  read -r ans
  case "${ans}" in y | Y | yes) return 0 ;; *) echo "已取消"; exit 1 ;; esac
}

if [ -n "${KUBECONFIG_PATH}" ]; then
  export KUBECONFIG="${KUBECONFIG_PATH}"
  HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  HELM="$(command -v helm || echo "${HERE}/bin/helm")"
  # install.sh 的已有集群模式不要求本机装 kubectl：没有时用离线包里的。
  KUBECTL="$(command -v kubectl || echo "${HERE}/k8s/kubectl")"
  kubectl() { "${KUBECTL}" "$@"; }
  confirm "从 ${KUBECONFIG_PATH} 所指的集群卸载 MatrSpace$([ "${PURGE}" = 1 ] && echo '（连同 CRD 与全部平台数据）')？"
  if [ "${PURGE}" = 1 ]; then
    # 先趁控制器还在，删掉项目与企业空间：控制器经 finalizer 清理它们建的命名空间。
    echo "== 删除项目与企业空间（等控制器清理环境命名空间，至多 3 分钟）"
    kubectl delete projects.tenant.matrspace.com --all -A --wait=false >/dev/null 2>&1 || true
    kubectl delete workspaces.tenant.matrspace.com --all --wait=false >/dev/null 2>&1 || true
    for _ in $(seq 1 36); do
      left="$(kubectl get projects.tenant.matrspace.com -A -o name 2>/dev/null; kubectl get workspaces.tenant.matrspace.com -o name 2>/dev/null)"
      [ -z "${left}" ] && break
      sleep 5
    done
  fi
  "${HELM}" uninstall matrspace -n matr-platform --wait || true
  kubectl delete namespace matr-platform matr-identity matr-keys --ignore-not-found --wait=false || true
  if [ "${PURGE}" = 1 ]; then
    crds="$(kubectl get crd -o name | grep '\.matrspace\.com$' || true)"
    # 控制器已经卸掉：剩下的对象若还带 finalizer，去掉 finalizer，CRD 才删得掉。
    for crd in ${crds}; do
      res="${crd#*/}"
      kubectl get "${res}" -A -o jsonpath='{range .items[?(@.metadata.finalizers)]}{.metadata.namespace}{"/"}{.metadata.name}{"\n"}{end}' 2>/dev/null |
        while IFS=/ read -r ns name; do
          [ -n "${name}" ] || continue
          kubectl patch "${res}" "${name}" ${ns:+-n "${ns}"} --type merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1 || true
        done
    done
    # shellcheck disable=SC2086
    [ -z "${crds}" ] || kubectl delete ${crds} --wait=true --timeout=120s || true
    # 控制器建的其余命名空间（集群命名空间 matr-cluster-*，以及没清完的企业空间与环境命名空间）。
    kubectl delete namespace -l app.kubernetes.io/managed-by=matrspace --wait=false >/dev/null 2>&1 || true
  fi
  echo "已卸载。"
  exit 0
fi

[ "$(id -u)" = 0 ] || { echo "需要 root：sudo ./uninstall.sh" >&2; exit 1; }
if [ ! -f "${STATE_DIR}/install.env" ]; then
  echo "没有找到 ${STATE_DIR}/install.env：这台主机不是由 install.sh 装的，什么也没做。" >&2
  exit 1
fi
confirm "将删除这台主机上的 Kubernetes、全部容器与数据（含 etcd），不能恢复。继续？"

export PATH="/usr/local/bin:/usr/local/sbin:${PATH}"
echo "== kubeadm reset"
if command -v kubeadm >/dev/null 2>&1; then
  kubeadm reset -f --cri-socket unix:///run/containerd/containerd.sock >/dev/null 2>&1 || true
fi
echo "== 停止服务"
for s in kubelet containerd; do
  systemctl disable --now "${s}" >/dev/null 2>&1 || true
done
# containerd 停止后可能留下的容器进程（shim）。
pkill -f containerd-shim >/dev/null 2>&1 || true

echo "== 清理网络"
for l in cilium_host cilium_net cilium_vxlan cilium_geneve; do ip link delete "${l}" >/dev/null 2>&1 || true; done
for t in filter nat mangle raw; do
  if command -v iptables-save >/dev/null 2>&1; then
    iptables-save -t "${t}" 2>/dev/null | grep -oE '^:(CILIUM|KUBE)[A-Z0-9_-]*' | tr -d : | while read -r chain; do
      iptables -t "${t}" -F "${chain}" >/dev/null 2>&1 || true
    done
  fi
done
mountpoint -q /run/cilium/cgroupv2 && umount /run/cilium/cgroupv2 >/dev/null 2>&1 || true
mount | awk '/\/var\/lib\/kubelet/ {print $3}' | sort -r | xargs -r -n1 umount >/dev/null 2>&1 || true

echo "== 删除文件"
rm -rf /etc/kubernetes /var/lib/etcd /var/lib/kubelet /var/lib/cni /etc/cni/net.d /opt/cni/bin \
  /var/lib/containerd /run/containerd /etc/containerd /etc/crictl.yaml /var/run/cilium /run/cilium /root/.kube/config
rm -f /usr/local/bin/kubeadm /usr/local/bin/kubelet /usr/local/bin/kubectl /usr/local/bin/helm /usr/local/bin/matrctl \
  /usr/local/bin/crictl /usr/local/bin/ctr /usr/local/bin/containerd /usr/local/bin/containerd-shim-runc-v2 \
  /usr/local/bin/containerd-stress /usr/local/sbin/runc
rm -f /etc/systemd/system/containerd.service /etc/systemd/system/kubelet.service
rm -rf /etc/systemd/system/kubelet.service.d
rm -f /etc/modules-load.d/matrspace.conf /etc/sysctl.d/90-matrspace.conf
sed -i '/ # matrspace$/d' /etc/hosts
systemctl daemon-reload
if [ "${PURGE}" = 1 ]; then
  rm -rf "${STATE_DIR}"
else
  rm -f "${STATE_DIR}/install.env" "${STATE_DIR}/kubeadm.yaml"
  echo "保留了 ${STATE_DIR}（根 CA 与管理员口令）；--purge 可一并删除。"
fi
cat <<'EOF'
已卸载。swap、SELinux 与 firewalld 的改动没有恢复（/etc/fstab 的原文件在 /etc/fstab.matrspace.bak）。
建议重启一次，清掉残留的内核网络状态。
EOF
