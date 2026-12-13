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

# 检查源文件都以 hack/boilerplate.go.txt 的许可头开头，并检查要单独发布的目录里带 LICENSE 副本。
#
# 许可头的正文取自 boilerplate.go.txt（去掉首尾的 /* 与 */），按文件类型套用对应的注释形式再比较：
#
#   go        *.go                                         /* … */（与样板逐字相同）
#   hash      *.sh、Makefile、mk/*.mk、Dockerfile、          每行加 “# ”
#             .golangci.yml、.github/workflows/*.yaml
#   block     console/ 下的 *.ts、*.tsx、*.js、*.mjs、*.cjs、*.css   /* … */
#   html      console/ 下的 *.html                          <!-- … -->
#   helm      charts/*/templates/ 下的文件                    {{- /* … */ -}}（不进渲染结果）
#
# - 年份可以是任意 20xx：许可头里写文件创建的年份（CONTRIBUTING.md）。
# - 许可头之前允许的行：go 文件的构建约束（gofmt 把 //go:build 放在最前面）、脚本的 shebang、
#   html 的 <!doctype html>，以及空行。
# - 跳过 bin/、.git/、docs/、node_modules/、vendor/、testdata/、dist/、coverage/ 与 test/e2e/_artifacts/，
#   以及 .claude/（本机工具的目录，已在 .gitignore，里面可能放着整个仓库的 git worktree）。
# - 跳过 third_party/：那里是上游代码的补丁版，保留上游的许可与版权声明，不套本项目的许可头
#   （third_party/remotedialer/MATRSPACE.md）。
#
# LICENSE 副本：charts/ 下的四个 chart（内核与 agent 以 OCI chart 发布；可观测扩展的 observability 与
# observability-cluster 是组件 chart，随签名的版本清单交付）与 console/packages/sdk、ui（RFC 0003 §9.3 计划发布
# 到 npm）的目录里各有一份与根目录逐字相同的 LICENSE：helm package 与 npm pack 只打包本目录。
#
# 用法：hack/verify-boilerplate.sh [文件或目录 ...]，不带参数时检查整个仓库（含 LICENSE 副本）。
# 不依赖 Go 工具链，可以在 CI 的任何 job 里运行。兼容 macOS 自带的 bash 3.2。

set -o errexit
set -o nounset
set -o pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BOILERPLATE="${ROOT_DIR}/hack/boilerplate.go.txt"
LICENSE_COPIES="charts/matrspace charts/matr-agent charts/observability charts/observability-cluster console/packages/sdk console/packages/ui"

if [ ! -f "${BOILERPLATE}" ]; then
  echo "错误：找不到许可头样板 ${BOILERPLATE}" >&2
  exit 1
fi

# 把 “Copyright <年份> ” 统一成 “Copyright YEAR ” 再比较（前面可以有注释符号）。
normalize_year() {
  sed -E 's/Copyright 20[0-9]{2} /Copyright YEAR /'
}

# 许可头正文：样板去掉首行 /* 与末行 */。
INNER="$(sed '1d;$d' "${BOILERPLATE}")"
INNER_LINES="$(printf '%s\n' "${INNER}" | wc -l | tr -d ' ')"

# expected <类型>：该类型的完整许可头。
expected() {
  case "$1" in
    go | block) printf '/*\n%s\n*/\n' "${INNER}" ;;
    html) printf '<!--\n%s\n-->\n' "${INNER}" ;;
    helm) printf '{{- /*\n%s\n*/ -}}\n' "${INNER}" ;;
    hash) printf '%s\n' "${INNER}" | sed -e 's/^$/#/' -e 's/^\([^#]\)/# \1/' ;;
  esac
}

# header_lines <类型>：许可头的行数。
header_lines() {
  case "$1" in
    hash) echo "${INNER_LINES}" ;;
    *) echo $((INNER_LINES + 2)) ;;
  esac
}

# style_of <相对路径>：文件的类型；不检查的文件输出空串。
style_of() {
  case "$1" in
    *.go) echo go ;;
    *.sh | Makefile | */Makefile | *.mk | Dockerfile | */Dockerfile | .golangci.yml) echo hash ;;
    .github/workflows/*.yaml | .github/workflows/*.yml) echo hash ;;
    charts/*/templates/*) echo helm ;;
    console/*.ts | console/*.tsx | console/*.js | console/*.mjs | console/*.cjs | console/*.css) echo block ;;
    console/*.html) echo html ;;
    *) echo "" ;;
  esac
}

# head_of <文件> <类型>：去掉允许出现在许可头之前的行后，取与许可头同样多的行。
head_of() {
  awk -v n="$(header_lines "$2")" -v style="$2" '
    started == 0 && $0 ~ /^[[:space:]]*$/ { next }
    started == 0 && style == "go" && ($0 ~ /^\/\/go:build / || $0 ~ /^\/\/ \+build /) { next }
    started == 0 && style == "hash" && NR == 1 && $0 ~ /^#!/ { next }
    started == 0 && style == "html" && tolower($0) ~ /^<!doctype html>$/ { next }
    { started = 1; print; count++; if (count >= n) exit }
  ' "$1"
}

# list_files [路径 ...]：列出候选文件（相对仓库根目录）。
list_files() {
  if [ "$#" -eq 0 ]; then
    set -- .
  fi
  (cd "${ROOT_DIR}" && find "$@" \
    \( -path ./bin -o -path ./docs -o -path ./.claude -o -path ./test/e2e/_artifacts -o -path ./third_party \
       -o -name .git -o -name node_modules \
       -o -name vendor -o -name testdata -o -name dist -o -name coverage -o -name playwright-report \
       -o -name test-results \) -prune \
    -o -type f -print) | sed 's|^\./||'
}

checked=0
failed=0
while IFS= read -r file; do
  style="$(style_of "${file}")"
  [ -n "${style}" ] || continue
  checked=$((checked + 1))
  want="$(expected "${style}" | normalize_year)"
  got="$(head_of "${ROOT_DIR}/${file}" "${style}" | normalize_year)"
  if [ "${got}" != "${want}" ]; then
    echo "缺少或不符合许可头（${style}）：${file}"
    failed=$((failed + 1))
  fi
done < <(list_files "$@")

license_failed=0
if [ "$#" -eq 0 ]; then
  for dir in ${LICENSE_COPIES}; do
    if ! cmp -s "${ROOT_DIR}/LICENSE" "${ROOT_DIR}/${dir}/LICENSE"; then
      echo "缺少 LICENSE 副本，或与根目录的 LICENSE 不同：${dir}/LICENSE"
      license_failed=$((license_failed + 1))
    fi
  done
fi

if [ "${failed}" -ne 0 ] || [ "${license_failed}" -ne 0 ]; then
  echo
  if [ "${failed}" -ne 0 ]; then
    echo "${failed} 个文件（共检查 ${checked} 个）没有以许可头开头。请按上面的注释形式把" >&2
    echo "hack/boilerplate.go.txt 的正文放在文件开头（年份写文件创建的年份）。" >&2
  fi
  if [ "${license_failed}" -ne 0 ]; then
    echo "请把根目录的 LICENSE 复制到上面列出的目录。" >&2
  fi
  exit 1
fi
echo "许可头检查通过：共 ${checked} 个文件；LICENSE 副本一致。"
