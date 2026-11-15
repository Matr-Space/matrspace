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

# 删除 hack/kind-up.sh 拉起的三个 kind 集群，并删除 hack/.kube/ 里对应的 kubeconfig。
# 由 make kind-down 调用，也可以单独运行；不存在的集群直接跳过。只删除本脚本管理的这三个集群。
#
# 环境变量同 hack/kind-up.sh：KIND、KIND_EXPERIMENTAL_PROVIDER、MATR_KUBECONFIG_DIR。

set -o errexit
set -o nounset
set -o pipefail

# shellcheck source=hack/lib/kind.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/kind.sh"

main() {
  matr::kind::require_runtime
  matr::kind::require_kind

  local role name kubeconfig
  for role in ${MATR_KIND_ROLES}; do
    name="$(matr::kind::cluster_name "${role}")"
    kubeconfig="$(matr::kind::kubeconfig "${role}")"
    if matr::kind::cluster_exists "${name}"; then
      matr::log "删除集群 ${name}"
      "${KIND}" delete cluster --name "${name}" --kubeconfig "${kubeconfig}"
    else
      matr::log "集群 ${name} 不存在，跳过"
    fi
    rm -f "${kubeconfig}"
  done

  # 目录空了就一并删掉；里面还有别的文件时保留。
  if [ -d "${MATR_KUBECONFIG_DIR}" ]; then
    rmdir "${MATR_KUBECONFIG_DIR}" 2>/dev/null || true
  fi
  matr::log "完成"
}

main "$@"
