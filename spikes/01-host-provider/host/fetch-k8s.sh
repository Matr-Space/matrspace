#!/usr/bin/env bash
# 在验证服务器上把 kubeadm、kubelet、kubectl 从 dl.k8s.io 取到 $V01/cache/k8s/<版本>/，
# 用 dl.k8s.io 同目录的 .sha256 核对。每个版本一个新目录；已有且核对通过的跳过。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../env.sh"

for v in ${K8S_VERSIONS_STAGED}; do
  d="${V01}/cache/k8s/${v}"
  mkdir -p "${d}"
  for b in kubeadm kubelet kubectl; do
    if [ -f "${d}/${b}" ] && [ -f "${d}/${b}.sha256" ] &&
      [ "$(sha256sum "${d}/${b}" | cut -d' ' -f1)" = "$(cat "${d}/${b}.sha256")" ]; then
      continue
    fi
    curl -fsSL --retry 3 -o "${d}/${b}.sha256" "https://dl.k8s.io/release/${v}/bin/linux/amd64/${b}.sha256"
    curl -fsSL --retry 3 -o "${d}/${b}" "https://dl.k8s.io/release/${v}/bin/linux/amd64/${b}"
    got="$(sha256sum "${d}/${b}" | cut -d' ' -f1)"
    want="$(cat "${d}/${b}.sha256")"
    if [ "${got}" != "${want}" ]; then
      echo "校验和不符：${v}/${b} ${got} != ${want}" >&2
      rm -f "${d}/${b}"
      exit 1
    fi
    chmod 0755 "${d}/${b}"
  done
  (cd "${d}" && for b in kubeadm kubelet kubectl; do echo "$(cat ${b}.sha256)  ${v}/${b}"; done)
  "${d}/kubeadm" config images list --kubernetes-version "${v}" | tee "${d}/images.txt"
done
