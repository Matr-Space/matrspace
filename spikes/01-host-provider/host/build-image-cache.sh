#!/usr/bin/env bash
# 在验证服务器上把工作负载集群要用的镜像按 images.lock 拉进服务器 containerd 的命名空间 v01，
# 导出成一个 OCI 归档 $V01/cache/images/workload.tar，供 push-host.sh 分发到虚拟机后导入。
# 这样每台虚拟机不必各自经镜像站拉取。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../env.sh"

mkdir -p "${V01}/cache/images"
lock="${V01}/cache/images/workload.lock"
grep -v '^#' "${SPIKE}/host/images.lock" | grep -v 'cluster-api/' >"${lock}"
sudo NS=v01 bash "${SPIKE}/host/mirror-pull.sh" "${lock}"
mapfile -t refs < <(awk '{print $1}' "${lock}")
sudo ctr -n v01 images export --platform linux/amd64 "${V01}/cache/images/workload.tar" "${refs[@]}"
sudo chown "$(id -u):$(id -g)" "${V01}/cache/images/workload.tar"
ls -la "${V01}/cache/images/workload.tar"
sha256sum "${V01}/cache/images/workload.tar" | tee "${V01}/cache/images/workload.tar.sha256"
