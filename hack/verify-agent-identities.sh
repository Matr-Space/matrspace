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

# 成员集群内身份划分的静态门禁（RFC 0002 §7.1：“用静态检查保证模块之间不共享客户端，做法同 RFC 0001
# §5.1 第 3 点”；§16 的验收行：查询与 impersonation 模块不持有任何应用身份的客户端；实现规格 X3 §7.2）。
# 由 make verify-agent-identities（make ci-go 的一步，mk/components.mk）调用。两条检查：
#
# 1. 应用组件类内容的身份 matr-installer（集群上是 cluster-admin）的名字字面量 "matr-installer" 只能出现在
#    下面的包里。客户端只由 internal/agent/component 构造；internal/agent/install 渲染这个 ServiceAccount
#    与它的 RBAC（不构造客户端）；internal/rbac/names 是名字表。hub 上的进程内 agent 引用
#    component.InstallerServiceAccount，不写字面量。
# 2. 处理用户请求的模块（agent 的 query、impersonation、endpoint，以及网关与授权服务器）不得引用
#    internal/agent/component 与 internal/delivery/helmx：两者都能以调用方给的 rest.Config 写集群，
#    引用它们就等于能持有应用身份的客户端。
#
# _test.go 不检查（测试要构造这些身份）。不依赖 Go 工具链。跳过 .claude/：那是本机工具的目录（已在
# .gitignore），里面可能放着整个仓库的 git worktree。

set -o errexit
set -o nounset
set -o pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}"

go_files() {
  find . \( -path ./bin -o -path ./docs -o -path ./.claude -o -name node_modules -o -name .git -o -name vendor \) -prune \
    -o -type f -name '*.go' ! -name '*_test.go' -print
}

status=0

LITERAL_ALLOWED='^\./internal/(agent/component|agent/install|rbac/names)/'
hits="$(go_files | grep -Ev "${LITERAL_ALLOWED}" | xargs grep -n -E '"matr-installer"' 2>/dev/null || true)"
if [ -n "${hits}" ]; then
  echo "身份 matr-installer 的名字字面量只能出现在 internal/agent/component、internal/agent/install 与" >&2
  echo "internal/rbac/names 里（RFC 0002 §7.1；其余位置引用 component.InstallerServiceAccount）：" >&2
  echo "${hits}" >&2
  status=1
fi

REQUEST_PATHS='^\./internal/(agent/query|agent/impersonation|agent/endpoint|gateway|authserver)/'
hits="$(go_files | grep -E "${REQUEST_PATHS}" \
  | xargs grep -n -E '"matrspace\.com/matrspace/internal/(agent/component|delivery/helmx)"' 2>/dev/null || true)"
if [ -n "${hits}" ]; then
  echo "处理用户请求的模块不得引用 internal/agent/component 或 internal/delivery/helmx（RFC 0002 §7.1、§16）：" >&2
  echo "${hits}" >&2
  status=1
fi

if [ "${status}" -ne 0 ]; then
  exit "${status}"
fi
echo "agent 身份划分检查通过。"
