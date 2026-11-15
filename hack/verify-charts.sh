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

# 检查 charts/ 下的每个 chart：
#   1. 没有 crds/ 目录，渲染结果里也没有 CustomResourceDefinition（总体设计 4.6：CRD 由平台控制器安装与升级）；
#   2. 默认取值渲染失败：镜像仓库地址（两个 chart）与网关证书（内核 chart）必须显式给出，默认值不能是
#      localhost 仓库或明文入口；
#   3. helm lint --strict 与 helm template：ci/*.yaml 的每组取值各一次（至少有 ci/minimal-values.yaml），
#      渲染结果写到临时目录。
#
# 环境变量：
#   HELM                 helm 的路径，默认取 PATH 里的 helm（Helm 4）
#   MATR_CHART_OUT_DIR   渲染结果的目录；为空时用临时目录，结束时删除

set -o errexit
set -o nounset
set -o pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
HELM="${HELM:-helm}"

if ! command -v "${HELM}" >/dev/null 2>&1; then
  echo "错误：找不到 helm：${HELM}。请安装 Helm 4，或用环境变量 HELM 指定路径。" >&2
  exit 1
fi

OUT_DIR="${MATR_CHART_OUT_DIR:-}"
if [ -z "${OUT_DIR}" ]; then
  tmp_base="${TMPDIR:-/tmp}"
  OUT_DIR="$(mktemp -d "${tmp_base%/}/matr-charts.XXXXXX")"
  KEEP_OUT=0
  trap 'rm -rf "${OUT_DIR}"' EXIT
else
  mkdir -p "${OUT_DIR}"
  KEEP_OUT=1
fi

# namespace_for <chart 名>：渲染时用的命名空间。agent 只装在 matr-system（RFC 0002 §7.1）；
# 内核的命名空间设计未定，按本地开发的约定用 matr-platform（charts/matrspace/README.md）。
namespace_for() {
  case "$1" in
    matr-agent) echo "matr-system" ;;
    *) echo "matr-platform" ;;
  esac
}

# check_one <chart 目录> <chart 名> <命名空间> <输出名> <取值文件>
check_one() {
  local dir="$1" name="$2" ns="$3" out="${OUT_DIR}/$4.yaml" values="$5"

  echo "==> ${name}：取值 ${values#"${ROOT_DIR}"/}"
  "${HELM}" lint --strict --namespace "${ns}" "${dir}" -f "${values}"
  "${HELM}" template "${name}" "${dir}" --namespace "${ns}" -f "${values}" >"${out}"

  if grep -q '^kind: CustomResourceDefinition' "${out}"; then
    echo "错误：${name} 的渲染结果里有 CustomResourceDefinition。CRD 由平台控制器安装，不随 chart 安装（总体设计 4.6）。" >&2
    exit 1
  fi
  if [ "${KEEP_OUT}" -eq 1 ]; then
    echo "    渲染结果：${out}"
  fi
}

found=0
for chart_yaml in "${ROOT_DIR}"/charts/*/Chart.yaml; do
  [ -f "${chart_yaml}" ] || continue
  found=1
  dir="$(dirname "${chart_yaml}")"
  name="$(basename "${dir}")"
  ns="$(namespace_for "${name}")"

  if [ -d "${dir}/crds" ]; then
    echo "错误：${name} 有 crds/ 目录。CRD 由平台控制器安装与升级，不放在 Helm 的 crds/ 目录里（总体设计 4.6）。" >&2
    exit 1
  fi

  echo "==> ${name}：默认取值应渲染失败"
  if "${HELM}" template "${name}" "${dir}" --namespace "${ns}" >"${OUT_DIR}/${name}-defaults.yaml" 2>"${OUT_DIR}/${name}-defaults.err"; then
    echo "错误：${name} 用默认取值也能渲染。镜像仓库地址与网关证书必须显式给出（charts/README.md）。" >&2
    exit 1
  fi
  if ! grep -q '必须' "${OUT_DIR}/${name}-defaults.err"; then
    echo "错误：${name} 用默认取值渲染失败，但不是预期的“必须设置”提示：" >&2
    cat "${OUT_DIR}/${name}-defaults.err" >&2
    exit 1
  fi
  echo "    $(grep -m1 '必须' "${OUT_DIR}/${name}-defaults.err" | sed 's/^Error: //')"

  if [ ! -f "${dir}/ci/minimal-values.yaml" ]; then
    echo "错误：${name} 缺少 ci/minimal-values.yaml（渲染所需的最少取值）。" >&2
    exit 1
  fi
  for values in "${dir}"/ci/*.yaml; do
    [ -f "${values}" ] || continue
    check_one "${dir}" "${name}" "${ns}" "${name}-$(basename "${values}" .yaml)" "${values}"
  done
done

if [ "${found}" -eq 0 ]; then
  echo "charts/ 下还没有 chart，跳过"
  exit 0
fi
echo "chart 检查通过。"
