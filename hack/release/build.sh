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

# 构建一个版本的 x86_64 发行物（v0.3.0-alpha.1 起，决定 R-3）：
#   <输出目录>/matrspace-<版本>-linux-amd64.tar.gz   离线包：一键部署脚本、二进制、全部镜像、chart、CRD、文档
#   <输出目录>/matrspace-website-<版本>.tar.gz        项目官网（静态站点）
#   <输出目录>/SHA256SUMS                             以上两个文件的校验和
#
# 用法：hack/release/build.sh --version <版本> [--cache <上游制品缓存>] [--out <输出目录>] [--skip-console]
#   上游制品先用 hack/release/fetch-upstream.sh <缓存> 取齐（默认缓存 bin/release/cache）。
#   BASE_IMAGE_MIRROR 透传给 make images（访问不了 gcr.io 时用）。
# 依赖：make、go、pnpm（控制台）、docker（buildx）、helm、tar、shasum 或 sha256sum。

set -o errexit
set -o nounset
set -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
HERE="${ROOT}/hack/release"
VERSION="" CACHE="${ROOT}/bin/release/cache" OUT="${ROOT}/bin/release/out" SKIP_CONSOLE=0
while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --cache) CACHE="$2"; shift 2 ;;
    --out) OUT="$2"; shift 2 ;;
    --skip-console) SKIP_CONSOLE=1; shift ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
case "${VERSION}" in
  v[0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "--version 必须形如 v0.3.0-alpha.1" >&2; exit 2 ;;
esac
# shellcheck source=versions.env
. "${HERE}/versions.env"
CHART_VERSION="${VERSION#v}"
REGISTRY=registry.matrspace.invalid/matrspace
NAME="matrspace-${VERSION}-linux-amd64"
STAGE_ROOT="${ROOT}/bin/release/stage"
STAGE="${STAGE_ROOT}/${NAME}"
F="${CACHE}/files"

# tar_c <输出> <目录名>：在 STAGE_ROOT 下打包。macOS 的 bsdtar 默认带上扩展属性与 AppleDouble 文件，
# Linux 的 GNU tar 解包时会告警，这里一律去掉；属主统一为 0:0。
tar_c() {
  local extra=()
  if tar --version 2>/dev/null | grep -q bsdtar; then
    extra=(--no-xattrs --no-mac-metadata --uid 0 --gid 0 --uname root --gname root)
  else
    extra=(--owner=root:0 --group=root:0 --no-xattrs)
  fi
  COPYFILE_DISABLE=1 tar "${extra[@]}" -czf "$1" -C "${STAGE_ROOT}" "$2"
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

for f in "kubeadm-${KUBERNETES_VERSION}" "kubelet-${KUBERNETES_VERSION}" "kubectl-${KUBERNETES_VERSION}" \
  "containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz" "runc-${RUNC_VERSION}.amd64" \
  "cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz" "crictl-${CRICTL_VERSION}-linux-amd64.tar.gz" \
  "helm-${HELM_VERSION}-linux-amd64.tar.gz" "cilium-${CILIUM_VERSION}.tgz"; do
  [ -f "${F}/${f}" ] || { echo "缺少上游制品 ${F}/${f}：先运行 hack/release/fetch-upstream.sh ${CACHE}" >&2; exit 1; }
done
for g in kubernetes cilium; do
  [ -f "${CACHE}/images/${g}.tar" ] || { echo "缺少 ${CACHE}/images/${g}.tar" >&2; exit 1; }
done
# 钉住的校验和再核一遍（缓存可能被改动过）。
(cd "${F}" && grep -v '^#' "${HERE}/upstream.sha256" | grep . | sha256 -c --quiet -) ||
  { echo "上游制品与 upstream.sha256 不符" >&2; exit 1; }

echo "== 构建 ${VERSION}（linux/amd64）"
cd "${ROOT}"
COMMIT="$(git rev-parse HEAD 2>/dev/null || echo unknown)"
if [ -n "$(git status --porcelain 2>/dev/null)" ]; then COMMIT="${COMMIT}-dirty"; fi
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}"
# 官网与声明里的发布日期取提交者所在时区的提交日期（UTC 换算可能差一天）。
export MATR_SITE_DATE="${MATR_SITE_DATE:-$(git log -1 --format=%cd --date=format:%Y-%m-%d 2>/dev/null || date +%Y-%m-%d)}"
BUILD_DATE="$(date -u -r "${SOURCE_DATE_EPOCH}" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -d "@${SOURCE_DATE_EPOCH}" +%Y-%m-%dT%H:%M:%SZ)"
VPKG=matrspace.com/matrspace/internal/version
LDFLAGS="-s -w -X ${VPKG}.gitVersion=${VERSION} -X ${VPKG}.gitCommit=${COMMIT} -X ${VPKG}.buildDate=${BUILD_DATE}"
if [ "${SKIP_CONSOLE}" = 0 ]; then make console-build; fi
# 第三方声明（决定 R-8）：控制台的 npm 依赖与二进制的 Go 依赖，先生成再打进镜像。
NOTICES="${STAGE_ROOT}/notices"
rm -rf "${NOTICES:?}"
mkdir -p "${NOTICES}"
python3 -I "${HERE}/notices.py" console "${NOTICES}/console-dependencies.txt" "${ROOT}/console"
install -m 0644 "${NOTICES}/console-dependencies.txt" "${ROOT}/console/apps/shell/dist/THIRD_PARTY_LICENSES.txt"
make build-linux LINUX_GOARCH=amd64 VERSION="${VERSION}" GIT_COMMIT="${COMMIT}" GO_LDFLAGS="${LDFLAGS}"
MATR_GO_LICENSE="${F}/license-go-LICENSE" python3 -I "${HERE}/notices.py" go "${NOTICES}/go-dependencies.txt" \
  "${ROOT}"/bin/linux_amd64/matrctl "${ROOT}"/bin/linux_amd64/matr-apiserver \
  "${ROOT}"/bin/linux_amd64/matr-controller-manager "${ROOT}"/bin/linux_amd64/matr-agent
make images LINUX_GOARCH=amd64 VERSION="${VERSION}" GIT_COMMIT="${COMMIT}" GO_LDFLAGS="${LDFLAGS}" \
  DEV_IMAGE_REGISTRY="${REGISTRY}" BASE_IMAGE_MIRROR="${BASE_IMAGE_MIRROR:-}" IMAGE_LICENSES_DIR="${NOTICES}"
# 要分发的二进制：带 -trimpath、不含本机路径、不是测试时间构建（构建标签 matrtesttime，hack/verify-binaries.sh）。
# 放在 make images 之后：images 依赖 build-linux，会把 bin/linux_amd64 重新构建一遍；镜像里的三个二进制与
# 下面装进离线包的 matrctl 都取自这一遍，在这里检查的正是要分发的文件。
make verify-binaries VERIFY_BINARIES_DIR="${ROOT}/bin/linux_amd64"

echo "== 组装离线包 ${NAME}"
rm -rf "${STAGE:?}"
mkdir -p "${STAGE}"/bin "${STAGE}"/k8s "${STAGE}"/systemd "${STAGE}"/images "${STAGE}"/charts \
  "${STAGE}"/manifests/crds "${STAGE}"/tools "${STAGE}"/licenses "${STAGE}"/sources/runc
install -m 0755 "${HERE}/bundle/install.sh" "${HERE}/bundle/uninstall.sh" "${STAGE}/"
install -m 0644 "${HERE}/bundle/README.md" "${STAGE}/README.md"
echo "${VERSION}" >"${STAGE}/VERSION"
{
  grep -v '^#' "${HERE}/versions.env" | grep .
  echo "MATRSPACE_VERSION=${VERSION}"
  echo "MATRSPACE_COMMIT=${COMMIT}"
} >"${STAGE}/versions.env"
install -m 0644 "${ROOT}/LICENSE" "${STAGE}/LICENSE"

install -m 0755 "${ROOT}/bin/linux_amd64/matrctl" "${STAGE}/bin/matrctl"
tar -xzf "${F}/helm-${HELM_VERSION}-linux-amd64.tar.gz" -C "${STAGE}/bin" --strip-components=1 linux-amd64/helm
tar -xzf "${F}/helm-${HELM_VERSION}-linux-amd64.tar.gz" -O linux-amd64/LICENSE >"${STAGE}/licenses/helm-LICENSE"
for b in kubeadm kubelet kubectl; do install -m 0755 "${F}/${b}-${KUBERNETES_VERSION}" "${STAGE}/k8s/${b}"; done
install -m 0644 "${F}/containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz" "${STAGE}/k8s/containerd.tar.gz"
install -m 0755 "${F}/runc-${RUNC_VERSION}.amd64" "${STAGE}/k8s/runc"
install -m 0644 "${F}/cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz" "${STAGE}/k8s/cni-plugins.tgz"
install -m 0644 "${F}/crictl-${CRICTL_VERSION}-linux-amd64.tar.gz" "${STAGE}/k8s/crictl.tar.gz"
install -m 0644 "${HERE}"/bundle/systemd/* "${STAGE}/systemd/"

install -m 0644 "${CACHE}/images/kubernetes.tar" "${CACHE}/images/cilium.tar" "${STAGE}/images/"
docker save --platform linux/amd64 -o "${STAGE}/images/matrspace.tar" \
  "${REGISTRY}/matr-apiserver:${VERSION}" "${REGISTRY}/matr-controller-manager:${VERSION}" "${REGISTRY}/matr-agent:${VERSION}"
chmod 0644 "${STAGE}/images/matrspace.tar"
{
  grep -v '^#' "${HERE}/images.lock" | awk 'NF == 3 {print $1}'
  for b in matr-apiserver matr-controller-manager matr-agent; do echo "${REGISTRY}/${b}:${VERSION}"; done
} >"${STAGE}/images/images.txt"

helm package "${ROOT}/charts/matrspace" --version "${CHART_VERSION}" --app-version "${VERSION}" -d "${STAGE}/charts" >/dev/null
helm package "${ROOT}/charts/matr-agent" --version "${CHART_VERSION}" --app-version "${VERSION}" -d "${STAGE}/charts" >/dev/null
mv "${STAGE}/charts/matrspace-${CHART_VERSION}.tgz" "${STAGE}/charts/matrspace.tgz"
mv "${STAGE}/charts/matr-agent-${CHART_VERSION}.tgz" "${STAGE}/charts/matr-agent.tgz"
install -m 0644 "${F}/cilium-${CILIUM_VERSION}.tgz" "${STAGE}/charts/cilium.tgz"
install -m 0644 "${ROOT}"/config/crd/bases/*.yaml "${STAGE}/manifests/crds/"
install -m 0644 "${HERE}/bundle/cilium-values.yaml" "${STAGE}/manifests/cilium-values.yaml"
install -m 0755 "${ROOT}/hack/smoke-hub.sh" "${STAGE}/tools/smoke-hub.sh"

echo "== 许可与源码（决定 R-8）"
for c in kubernetes containerd runc libseccomp cni-plugins cri-tools cilium etcd coredns envoy; do
  for f in "${F}"/license-"${c}"-*; do
    [ -e "${f}" ] || continue
    install -m 0644 "${f}" "${STAGE}/licenses/${c}-${f##*/license-"${c}"-}"
  done
done
install -m 0644 "${F}/license-cilium-bpf-COPYING" "${STAGE}/licenses/cilium-bpf-COPYING"
install -m 0644 "${NOTICES}/go-dependencies.txt" "${NOTICES}/console-dependencies.txt" "${STAGE}/licenses/"
for f in "runc-${RUNC_VERSION}.tar.xz" "runc-${RUNC_VERSION}.tar.xz.asc" \
  "libseccomp-${LIBSECCOMP_VERSION}.tar.gz" "libseccomp-${LIBSECCOMP_VERSION}.tar.gz.asc"; do
  install -m 0644 "${F}/${f}" "${STAGE}/sources/runc/${f}"
done
RELEASE_DATE="${MATR_SITE_DATE}"
GO_MODULES="$(grep -c '^[^ ].* v[0-9][^ ]*（用于：' "${NOTICES}/go-dependencies.txt" || true)"
NPM_PACKAGES="$(grep -cE '^[^ =-][^ ]* [0-9][^ ]*（' "${NOTICES}/console-dependencies.txt" || true)"
fill() { # fill <模板> <输出>：替换 @@变量@@
  sed -e "s|@@MATRSPACE_VERSION@@|${VERSION}|g; s|@@DATE@@|${RELEASE_DATE}|g; s|@@GO_MODULES@@|${GO_MODULES}|g" \
    -e "s|@@NPM_PACKAGES@@|${NPM_PACKAGES}|g; s|@@GO_VERSION@@|${GO_VERSION}|g; s|@@KUBERNETES_VERSION@@|${KUBERNETES_VERSION}|g" \
    -e "s|@@ETCD_IMAGE_TAG@@|${ETCD_IMAGE_TAG}|g; s|@@COREDNS_IMAGE_TAG@@|${COREDNS_IMAGE_TAG}|g" \
    -e "s|@@CONTAINERD_VERSION@@|${CONTAINERD_VERSION}|g; s|@@RUNC_VERSION@@|${RUNC_VERSION}|g" \
    -e "s|@@LIBSECCOMP_VERSION@@|${LIBSECCOMP_VERSION}|g; s|@@CNI_PLUGINS_VERSION@@|${CNI_PLUGINS_VERSION}|g" \
    -e "s|@@CRICTL_VERSION@@|${CRICTL_VERSION}|g; s|@@HELM_VERSION@@|${HELM_VERSION}|g" \
    -e "s|@@CILIUM_VERSION@@|${CILIUM_VERSION}|g; s|@@ENVOY_VERSION@@|${ENVOY_VERSION}|g" "$1" >"$2"
  if grep -q '@@' "$2"; then echo "模板 $1 里还有没替换的占位符" >&2; exit 1; fi
}
fill "${HERE}/bundle/licenses-README.md" "${STAGE}/licenses/README.md"
fill "${HERE}/bundle/STATIC-LINKING.md" "${STAGE}/sources/runc/STATIC-LINKING.md"
fill "${HERE}/bundle/SOURCES-header.md" "${STAGE}/licenses/SOURCES.md"
python3 -I "${HERE}/notices.py" images "${NOTICES}/images.md" \
  "${STAGE}/images/matrspace.tar" "${CACHE}/images/kubernetes.tar" "${CACHE}/images/cilium.tar"
cat "${NOTICES}/images.md" >>"${STAGE}/licenses/SOURCES.md"

echo "== 文档（官网，离线可读）"
"${ROOT}/hack/build-website.sh" "${STAGE}/docs" "${VERSION}" >/dev/null

(cd "${STAGE}" && find . -type f ! -name SHA256SUMS | sed 's#^\./##' | LC_ALL=C sort |
  while read -r f; do sha256 "$f"; done >SHA256SUMS)

echo "== 打包"
mkdir -p "${OUT}"
OUT="$(cd "${OUT}" && pwd)"
tar_c "${OUT}/${NAME}.tar.gz" "${NAME}"
WEB_NAME="matrspace-website-${VERSION}"
rm -rf "${STAGE_ROOT:?}/${WEB_NAME:?}"
"${ROOT}/hack/build-website.sh" "${STAGE_ROOT}/${WEB_NAME}" "${VERSION}" >/dev/null
tar_c "${OUT}/${WEB_NAME}.tar.gz" "${WEB_NAME}"
(cd "${OUT}" && sha256 "${NAME}.tar.gz" "${WEB_NAME}.tar.gz" >SHA256SUMS)
ls -lh "${OUT}"
echo "完成：${OUT}"
