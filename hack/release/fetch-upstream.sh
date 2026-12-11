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

# 取齐离线包里的上游制品（v0.3.0-alpha.1，只取 linux/amd64），放进缓存目录，逐个校验：
#   - 文件：先对上游发布的校验和，再对本仓库钉住的 hack/release/upstream.sha256（两者都要一致）；
#   - 镜像：按 hack/release/images.lock 里的 digest 拉取（docker 按 digest 校验内容），打回原引用，按分组存成
#     images/<分组>.tar。
# 已有且校验一致的跳过，所以可以反复运行。
#
# 用法：hack/release/fetch-upstream.sh <缓存目录> [--update]
#   --update  按当前下载到的文件重写 hack/release/upstream.sha256（换版本时用；改完要人工核对 diff）。
# 环境变量（访问官方地址慢时）：
#   UPSTREAM_FILE_MIRROR   文件的镜像站前缀，按 <前缀>/<原主机>/<原路径> 改写下载地址，例如 https://files.m.daocloud.io。
#                          上游校验和仍从官方地址取，镜像站只负责搬运字节。
#   UPSTREAM_IMAGE_MIRROR  镜像仓库的改写规则，逗号分隔的 <原仓库>=<镜像站>，例如
#                          registry.k8s.io=k8s.m.daocloud.io,quay.io=quay.m.daocloud.io。按 digest 拉取，内容校验不变。
# 依赖：bash 3.2+、curl、shasum 或 sha256sum、tar、docker（含 buildx，能拉 linux/amd64 镜像）。

set -o errexit
set -o nounset
set -o pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=versions.env
. "${HERE}/versions.env"
CACHE="${1:?用法：fetch-upstream.sh <缓存目录> [--update]}"
UPDATE=0
[ "${2:-}" = "--update" ] && UPDATE=1
PINNED="${HERE}/upstream.sha256"
mkdir -p "${CACHE}/files" "${CACHE}/images"
CACHE="$(cd "${CACHE}" && pwd)"

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

# upstream_sum <校验和地址> <文件名>：取上游发布的校验和（先整份存下再解析，免得管道提前关闭）。
upstream_sum() {
  local tmp
  tmp="$(mktemp)"
  curl -fsSL --retry 3 --connect-timeout 20 -o "${tmp}" "$1" || { rm -f "${tmp}"; return 0; }
  awk -v f="$2" 'NF == 1 {print $1; exit} $2 == f || $2 == "*"f || $2 == "./"f {print $1; exit}' "${tmp}"
  rm -f "${tmp}"
}

pinned_sum() { [ -f "${PINNED}" ] && awk -v f="$1" '$2 == f {print $1}' "${PINNED}" || true; }

# fetch <文件名> <地址> <上游校验和的地址或空> [<上游校验和文件里的文件名>]
fetch() {
  local name="$1" url="$2" sumurl="$3" sumname="${4:-$1}" dst="${CACHE}/files/$1" want got pin
  pin="$(pinned_sum "${name}")"
  if [ -f "${dst}" ] && [ -n "${pin}" ] && [ "$(sha256 "${dst}")" = "${pin}" ]; then
    echo "已有 ${name}"
    return
  fi
  if [ -f "${dst}" ] && [ -z "${pin}" ] && [ -n "${sumurl}" ]; then
    want="$(upstream_sum "${sumurl}" "${sumname}")"
    if [ -n "${want}" ] && [ "$(sha256 "${dst}")" = "${want}" ]; then
      echo "已有 ${name}（与上游校验和一致）"
      return
    fi
  fi
  echo "下载 ${name}"
  local src="${url}"
  if [ -n "${UPSTREAM_FILE_MIRROR:-}" ]; then src="${UPSTREAM_FILE_MIRROR%/}/${url#https://}"; fi
  curl -fsSL --retry 3 --connect-timeout 20 -o "${dst}.part" "${src}"
  got="$(sha256 "${dst}.part")"
  if [ -n "${sumurl}" ]; then
    want="$(upstream_sum "${sumurl}" "${sumname}")"
    if [ "${got}" != "${want}" ]; then
      rm -f "${dst}.part"
      echo "上游校验和不符：${name} ${got} != ${want:-（没有取到）}" >&2
      exit 1
    fi
  fi
  if [ -n "${pin}" ] && [ "${got}" != "${pin}" ] && [ "${UPDATE}" = 0 ]; then
    rm -f "${dst}.part"
    echo "与钉住的校验和不符：${name} ${got} != ${pin}（换版本时用 --update）" >&2
    exit 1
  fi
  mv "${dst}.part" "${dst}"
}

K8S="https://dl.k8s.io/release/${KUBERNETES_VERSION}/bin/linux/amd64"
for b in kubeadm kubelet kubectl; do
  fetch "${b}-${KUBERNETES_VERSION}" "${K8S}/${b}" "${K8S}/${b}.sha256"
done
GH=https://github.com
fetch "containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz" \
  "${GH}/containerd/containerd/releases/download/v${CONTAINERD_VERSION}/containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz" \
  "${GH}/containerd/containerd/releases/download/v${CONTAINERD_VERSION}/containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz.sha256sum"
fetch "runc-${RUNC_VERSION}.amd64" "${GH}/opencontainers/runc/releases/download/${RUNC_VERSION}/runc.amd64" \
  "${GH}/opencontainers/runc/releases/download/${RUNC_VERSION}/runc.sha256sum" runc.amd64
fetch "cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz" \
  "${GH}/containernetworking/plugins/releases/download/${CNI_PLUGINS_VERSION}/cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz" \
  "${GH}/containernetworking/plugins/releases/download/${CNI_PLUGINS_VERSION}/cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz.sha256"
fetch "crictl-${CRICTL_VERSION}-linux-amd64.tar.gz" \
  "${GH}/kubernetes-sigs/cri-tools/releases/download/${CRICTL_VERSION}/crictl-${CRICTL_VERSION}-linux-amd64.tar.gz" \
  "${GH}/kubernetes-sigs/cri-tools/releases/download/${CRICTL_VERSION}/crictl-${CRICTL_VERSION}-linux-amd64.tar.gz.sha256"
fetch "helm-${HELM_VERSION}-linux-amd64.tar.gz" "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz" \
  "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz.sha256sum"
# Cilium 的 chart 没有单独的校验和文件，对照仓库索引里的 digest。
index_yaml="$(mktemp)"
curl -fsSL --retry 3 -o "${index_yaml}" https://helm.cilium.io/index.yaml
cilium_sum="$(awk -v v="${CILIUM_VERSION}" '/^  - / || /^- /{d=""} /digest:/{d=$2} $1=="version:" && $2==v {print d; exit}' "${index_yaml}")"
rm -f "${index_yaml}"
fetch "cilium-${CILIUM_VERSION}.tgz" "https://helm.cilium.io/cilium-${CILIUM_VERSION}.tgz" ""
if [ -n "${cilium_sum}" ] && [ "$(sha256 "${CACHE}/files/cilium-${CILIUM_VERSION}.tgz")" != "${cilium_sum}" ]; then
  echo "Cilium chart 与仓库索引里的 digest 不符" >&2
  exit 1
fi

# 许可、NOTICE 与随包附带的源码（公开前审计 LIC-1、LIC-4、LIC-5，决定 R-8）。raw 文件没有上游发布的校验和，
# 首次下载后钉进 upstream.sha256；runc 的源码包对照 runc.sha256sum。
RAW=https://raw.githubusercontent.com
RUNC_REL="${GH}/opencontainers/runc/releases/download/${RUNC_VERSION}"
fetch "runc-${RUNC_VERSION}.tar.xz" "${RUNC_REL}/runc.tar.xz" "${RUNC_REL}/runc.sha256sum" runc.tar.xz
fetch "runc-${RUNC_VERSION}.tar.xz.asc" "${RUNC_REL}/runc.tar.xz.asc" ""
fetch "libseccomp-${LIBSECCOMP_VERSION}.tar.gz" "${RUNC_REL}/libseccomp-${LIBSECCOMP_VERSION}.tar.gz" ""
fetch "libseccomp-${LIBSECCOMP_VERSION}.tar.gz.asc" "${RUNC_REL}/libseccomp-${LIBSECCOMP_VERSION}.tar.gz.asc" ""
fetch_text() { # fetch_text <组件> <仓库> <标签> <文件>
  fetch "license-$1-${4##*/}" "${RAW}/$2/$3/$4" ""
}
fetch_text kubernetes kubernetes/kubernetes "${KUBERNETES_VERSION}" LICENSE
fetch_text containerd containerd/containerd "v${CONTAINERD_VERSION}" LICENSE
fetch_text containerd containerd/containerd "v${CONTAINERD_VERSION}" NOTICE
fetch_text runc opencontainers/runc "${RUNC_VERSION}" LICENSE
fetch_text runc opencontainers/runc "${RUNC_VERSION}" NOTICE
fetch_text libseccomp seccomp/libseccomp "v${LIBSECCOMP_VERSION}" LICENSE
fetch_text cni-plugins containernetworking/plugins "${CNI_PLUGINS_VERSION}" LICENSE
fetch_text cri-tools kubernetes-sigs/cri-tools "${CRICTL_VERSION}" LICENSE
fetch_text cilium cilium/cilium "v${CILIUM_VERSION}" LICENSE
fetch_text cilium-bpf cilium/cilium "v${CILIUM_VERSION}" bpf/COPYING
fetch_text etcd etcd-io/etcd "v${ETCD_IMAGE_TAG%-*}" LICENSE
fetch_text coredns coredns/coredns "${COREDNS_IMAGE_TAG}" LICENSE
fetch_text envoy envoyproxy/envoy "v${ENVOY_VERSION}" LICENSE
fetch_text envoy envoyproxy/envoy "v${ENVOY_VERSION}" NOTICE
fetch_text go golang/go "go${GO_VERSION}" LICENSE

if [ "${UPDATE}" = 1 ]; then
  {
    sed -n '1,14p' "${HERE}/versions.env"
    echo
    echo "# fetch-upstream.sh 钉住的上游文件校验和（与上游发布的校验和一致后才写入）。换版本时用 --update 重写。"
    (cd "${CACHE}/files" && for f in *; do echo "$(sha256 "$f")  $f"; done)
  } >"${PINNED}"
  echo "已重写 ${PINNED}"
fi

# 镜像：按分组存成 tar。
groups="$(grep -v '^#' "${HERE}/images.lock" | awk 'NF == 3 {print $3}' | sort -u)"
for g in ${groups}; do
  refs=""
  while read -r ref digest group; do
    [ -n "${ref}" ] && [ "${group}" = "${g}" ] || continue
    repo="${ref%:*}"
    pull="${repo}"
    for rule in $(printf '%s' "${UPSTREAM_IMAGE_MIRROR:-}" | tr ',' ' '); do
      from="${rule%%=*}"; to="${rule#*=}"
      case "${repo}" in "${from}"/*) pull="${to}/${repo#"${from}"/}" ;; esac
    done
    if [ "$(docker image inspect --format '{{.Id}}' "${ref}" 2>/dev/null || true)" = "" ] ||
      ! docker image inspect --format '{{json .RepoDigests}}' "${ref}" 2>/dev/null | grep -q "${digest}"; then
      echo "拉取 ${ref}@${digest}"
      docker pull --quiet --platform linux/amd64 "${pull}@${digest}" >/dev/null
      docker tag "${pull}@${digest}" "${ref}"
    fi
    refs="${refs} ${ref}"
  done < <(grep -v '^#' "${HERE}/images.lock")
  out="${CACHE}/images/${g}.tar"
  stamp="${CACHE}/images/${g}.refs"
  if [ -f "${out}" ] && [ -f "${stamp}" ] && [ "$(cat "${stamp}")" = "${refs}" ]; then
    echo "已有 images/${g}.tar"
    continue
  fi
  echo "导出 images/${g}.tar"
  # shellcheck disable=SC2086
  docker save --platform linux/amd64 -o "${out}.part" ${refs}
  mv "${out}.part" "${out}"
  echo "${refs}" >"${stamp}"
done
echo "上游制品已齐：${CACHE}"
