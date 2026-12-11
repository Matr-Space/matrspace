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

# 检查要分发的二进制。由 make verify-binaries（make ci-go 的一步）调用，逐个检查：
#
#   1. 带 -trimpath 构建（go version -m 的构建信息）：本机路径与用户名不随二进制分发（总体设计 4.10、10.2）；
#   2. 不含本机的项目路径（ROOT_DIR）与主目录（$HOME/）；
#   3. 不是测试时间构建（internal/timescale，RFC 0002 §4.4 末）：构建信息的 -tags 里没有 matrtesttime，
#      符号表里没有 timescale.testScale。发行构建用 -ldflags "-s -w" 去掉了符号表，所以以构建信息为准，
#      符号表只在还有符号表时多核一道（构建信息记录 -tags 不论标签来自命令行还是 GOFLAGS）。
#
# 用法：hack/verify-binaries.sh <目录> <二进制名> ...
# 环境变量：GO（go 命令，默认 go；go version -m 与 go tool nm 都能读别的平台的二进制），
# ROOT_DIR（项目路径，默认本脚本所在仓库的根目录；Makefile 传入它的 ROOT_DIR）。
# 报告每个二进制的全部问题后再以非零状态退出。

set -o errexit
set -o nounset
set -o pipefail

GO="${GO:-go}"
ROOT_DIR="${ROOT_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
# 测试时间构建的标记：构建标签与 internal/timescale 里只在该构建中存在的包级变量（改名时同步修改那里）。
TEST_TIME_TAG=matrtesttime
TEST_TIME_SYMBOL=timescale.testScale

if [ "$#" -lt 2 ]; then
  echo "用法：$0 <目录> <二进制名> ..." >&2
  exit 2
fi
dir="$1"
shift

failed=0
fail() {
  echo "$1" >&2
  failed=$((failed + 1))
}

for b in "$@"; do
  f="${dir}/${b}"
  if [ ! -f "${f}" ]; then
    fail "${b}：找不到 ${f}（先构建）"
    continue
  fi
  if ! info="$("${GO}" version -m "${f}" 2>&1)"; then
    fail "${b}：读不出构建信息：${info}"
    continue
  fi

  case "${info}" in
    *-trimpath=true*) ;;
    *) fail "${b}：没有用 -trimpath 构建" ;;
  esac

  if grep -qaF -- "${ROOT_DIR}" "${f}"; then
    fail "${b}：含有本机的项目路径"
  fi
  if [ -n "${HOME:-}" ] && [ "${HOME}" != / ] && grep -qaF -- "${HOME}/" "${f}"; then
    fail "${b}：含有本机的主目录"
  fi

  # 构建信息里的一行形如 “<制表符>build<制表符>-tags=e2e,matrtesttime”。下面两处都用 <<< 而不用管道：
  # grep 找到即退出时，管道上游会收到 SIGPIPE，pipefail 下整条管道算失败，把“找到”误判成“没找到”。
  if awk -v tag="${TEST_TIME_TAG}" '
      $1 == "build" && index($2, "-tags=") == 1 {
        n = split(substr($2, 7), tags, ",")
        for (i = 1; i <= n; i++) if (tags[i] == tag) found = 1
      }
      END { exit found ? 0 : 1 }' <<<"${info}"; then
    fail "${b}：带构建标签 ${TEST_TIME_TAG}（测试时间构建，协议时长被压缩），不得分发"
  fi

  # 去掉了符号表的二进制 go tool nm 报错退出，这时只靠上面的构建信息。
  syms="$("${GO}" tool nm "${f}" 2>/dev/null || true)"
  if grep -qF -- "${TEST_TIME_SYMBOL}" <<<"${syms}"; then
    fail "${b}：含有符号 ${TEST_TIME_SYMBOL}（测试时间构建），不得分发"
  fi
done

if [ "${failed}" -ne 0 ]; then
  echo "二进制检查失败：${failed} 处问题" >&2
  exit 1
fi
echo "二进制检查通过：$*"
