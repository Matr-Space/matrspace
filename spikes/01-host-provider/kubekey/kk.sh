#!/usr/bin/env bash
# KubeKey 对照组。在验证服务器上运行。kk 在容器 v01-kk 里执行：kk 的 playbook 对隐含的 localhost 也执行
# “all” 组的角色（native/root 等会改系统设置），放在容器里就不会改到服务器本身。
# 容器接在管理集群的 docker 网络 v01-kind 上，经已有的转发放行连到虚拟机。
# 用法：kk.sh prepare | create | upgrade <版本> | kubeconfig | exec <命令...>
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

KK="${V01}/kk"
BASE='docker.m.daocloud.io/library/ubuntu@sha256:2198e4c65076e9cb0b3d695219df667c0e3b0072da64ca3c2648aca17dcecaf5' # docker.io/library/ubuntu:24.04
LOGD="${V01}/logs/p2-kk"
mkdir -p "${KK}" "${LOGD}"
kkx() { docker exec -w /kk v01-kk "$@"; }

case "$1" in
  prepare)
    mkdir -p "${KK}/bin" "${KK}/keys" "${KK}/work/kubekey"
    tar -xzf "${V01}/cache/kubekey-v4.0.10-linux-amd64.tar.gz" -C "${KK}/bin" kk
    install -m 0600 "${SSH_KEY}" "${KK}/keys/v01-capi_ed25519"
    cp "${SPIKE}/kubekey/inventory.yaml" "${SPIKE}/kubekey/config.yaml" "${KK}/"
    # 预置 kk 的下载目录：版本与校验和都与 Cluster API 一侧相同的上游文件（报告“环境与版本”）
    b="${KK}/work/kubekey"
    for v in v1.36.6 v1.37.2; do
      mkdir -p "${b}/kube/${v}/amd64"
      cp "${V01}/cache/k8s/${v}/"{kubeadm,kubelet,kubectl} "${b}/kube/${v}/amd64/"
    done
    mkdir -p "${b}/etcd/v3.6.8/amd64" "${b}/cni/plugins/v1.10.0/amd64" "${b}/crictl/v1.37.0/amd64" "${b}/containerd/v2.3.7/amd64" "${b}/runc/v1.4.4/amd64"
    cp "${V01}/cache/etcd-v3.6.8-linux-amd64.tar.gz" "${b}/etcd/v3.6.8/amd64/"
    cp "${V01}/cache/host/cni-plugins-linux-amd64-v1.10.0.tgz" "${b}/cni/plugins/v1.10.0/amd64/"
    cp "${V01}/cache/host/crictl-v1.37.0-linux-amd64.tar.gz" "${b}/crictl/v1.37.0/amd64/"
    cp "${V01}/cache/host/containerd-2.3.7-linux-amd64.tar.gz" "${V01}/cache/containerd-static-2.3.7-linux-amd64.tar.gz" "${b}/containerd/v2.3.7/amd64/"
    cp "${V01}/cache/host/runc.amd64" "${b}/runc/v1.4.4/amd64/runc.amd64"
    (cd "${b}" && find . -type f | sort | xargs sha256sum) | tee "${LOGD}/prepopulated.sha256"
    docker image inspect "${BASE}" >/dev/null 2>&1 || docker pull "${BASE}"
    if ! docker inspect v01-kk >/dev/null 2>&1; then
      docker run -d --name v01-kk --network v01-kind -v "${KK}:/kk" "${BASE}" sleep infinity
    fi
    # kk 对 localhost 也经 sudo 执行命令；基础镜像里没有 sudo
    kkx sh -c "sed -i 's#http://archive.ubuntu.com#http://mirrors.tuna.tsinghua.edu.cn#g; s#http://security.ubuntu.com#http://mirrors.tuna.tsinghua.edu.cn#g' /etc/apt/sources.list.d/ubuntu.sources && apt-get update -q >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -q sudo curl openssl iproute2 >/dev/null"
    kkx /kk/bin/kk version
    ;;
  create)
    kkx /kk/bin/kk create cluster -i /kk/inventory.yaml -c /kk/config.yaml --workdir /kk/work 2>&1 | tee -a "${LOGD}/create.log"
    ;;
  upgrade)
    kkx /kk/bin/kk upgrade cluster -i /kk/inventory.yaml -c /kk/config.yaml --workdir /kk/work --with-kubernetes "$2" 2>&1 | tee -a "${LOGD}/upgrade-$2.log"
    ;;
  kubeconfig)
    vmssh 10.70.1.16 'sudo cat /etc/kubernetes/admin.conf' >"${V01}/kubeconfig-wl-kk"
    chmod 600 "${V01}/kubeconfig-wl-kk"
    KUBECONFIG="${V01}/kubeconfig-wl-kk" kubectl get nodes -o wide
    ;;
  exec)
    shift
    kkx "$@"
    ;;
  *) echo "用法见文件头" >&2; exit 2 ;;
esac
