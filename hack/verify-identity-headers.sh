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

# 身份类请求头的静态门禁（RFC 0001 §5.1 第 3 点）：字符串字面量 "Impersonate-…" 与 "X-Remote-…" 只能
# 出现在下面三个包里。golangci-lint 的 forbidigo（.golangci.yml）管标识符，管不到字符串字面量，
# 所以另用这个脚本补上。由 make verify-identity-headers（make ci-go 的一步）调用。
#
#   internal/gateway/filters        入站检查（过滤器链第 2 步）
#   internal/gateway/hubproxy       hub 代理的出站构造（将来）
#   internal/agent/impersonation    agent 的出站构造
#
# 头名大小写不敏感，所以按不区分大小写匹配；只匹配头名（Impersonate-User、-Group、-Uid、-Extra-*，
# X-Remote-*），不误伤 RBAC 的 impersonate-on 类动词。_test.go 不检查：对抗性用例要构造这些头
# （RFC 0001 §5.6）。不依赖 Go 工具链。跳过 .claude/：那是本机工具的目录（已在 .gitignore），
# 里面可能放着整个仓库的 git worktree，允许的包会以别的路径再出现一遍。

set -o errexit
set -o nounset
set -o pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}"

ALLOWED='^\./internal/(gateway/filters|gateway/hubproxy|agent/impersonation)/'

hits="$(find . \( -path ./bin -o -path ./docs -o -path ./.claude -o -name node_modules -o -name .git -o -name vendor \) -prune \
  -o -type f -name '*.go' ! -name '*_test.go' -print \
  | grep -Ev "${ALLOWED}" \
  | xargs grep -n -i -E '"(Impersonate-(User|Group|Uid|Extra-)|X-Remote-)' 2>/dev/null || true)"

if [ -n "${hits}" ]; then
  echo "身份类请求头的字面量只能出现在 internal/gateway/filters、internal/gateway/hubproxy 与" >&2
  echo "internal/agent/impersonation 里（RFC 0001 §5.1 第 3 点）：" >&2
  echo "${hits}" >&2
  exit 1
fi
echo "身份类请求头检查通过。"
