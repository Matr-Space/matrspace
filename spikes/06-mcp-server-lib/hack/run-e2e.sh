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

# 总体设计 11.1 第 6 项：在 envtest（两套 kube-apiserver + etcd，Kubernetes 1.37）上跑三问的全部用例，
# 证据写进 results/。
#
# 用法：
#   KUBEBUILDER_ASSETS=<envtest 资产目录> hack/run-e2e.sh
# 不设 KUBEBUILDER_ASSETS 时，取仓库根目录 bin/k8s/ 下 1.37 的资产（make envtest 下载的位置），
# 或主工作目录由 MATR_MAIN_REPO 指定。
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
root="$(cd "${here}/../.." && pwd)"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com \
  GONOPROXY=matrspace.com GOFLAGS=-mod=mod GOWORK=off MATR_REQUIRE_ENVTEST=1

if [[ -z "${KUBEBUILDER_ASSETS:-}" ]]; then
  suffix="$(go env GOOS)-$(go env GOARCH)"
  for base in "${root}" "${MATR_MAIN_REPO:-}"; do
    [[ -n "${base}" ]] || continue
    cand="$(ls -d "${base}"/bin/k8s/1.37.*-"${suffix}" 2>/dev/null | tail -1 || true)"
    if [[ -n "${cand}" ]]; then
      export KUBEBUILDER_ASSETS="${cand}"
      break
    fi
  done
fi
[[ -n "${KUBEBUILDER_ASSETS:-}" ]] || { echo "没有 envtest 资产：先在仓库根目录运行 make envtest，或设 KUBEBUILDER_ASSETS" >&2; exit 1; }

out="${here}/results"
mkdir -p "${out}"
# deps.txt 由 hack/deps.sh 生成；review-repro-before-fix.txt 与 regression-on-first-version.txt 是在第 1 版代码
# （67491ca）上跑出的结果（见报告 5.3），这里都不动。
find "${out}" -maxdepth 1 -type f ! -name deps.txt ! -name review-repro-before-fix.txt ! -name regression-on-first-version.txt -delete
raw="$(mktemp -d)"
trap 'rm -rf "${raw}"' EXIT

cd "${here}"
{
  echo "日期：$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "go：$(go version | awk '{print $3, $4}')"
  echo "envtest kube-apiserver：$("${KUBEBUILDER_ASSETS}/kube-apiserver" --version)"
  echo "etcd：$("${KUBEBUILDER_ASSETS}/etcd" --version | head -1)"
  echo "kubernetes-mcp-server：$(go list -m -f '{{.Version}}' github.com/containers/kubernetes-mcp-server)"
  echo "go-sdk：$(go list -m -f '{{.Version}}' github.com/modelcontextprotocol/go-sdk)"
} >"${out}/env.txt"

go test -count=1 -v ./adapter/ >"${out}/unit.txt" 2>&1 || true
status=0
SPIKE_RESULTS_DIR="${raw}" go test -count=1 -v ./e2e/ >"${raw}/test.log" 2>&1 || status=$?

# 只留结论行（PASS/FAIL）；完整日志里有临时目录路径，不入库。
grep -E '^\s*--- (PASS|FAIL)|^(ok|FAIL|PASS)' "${raw}/test.log" >"${out}/e2e-summary.txt" || true
cp "${raw}"/q*.txt "${out}/"
# hub 审计日志只留 impersonator 发出的请求的 ResponseComplete 事件。
grep '"stage":"ResponseComplete"' "${raw}/hub-audit.log" | grep '"username":"matr-mcp-impersonator"' | gzip -9 >"${out}/hub-audit-impersonator.jsonl.gz" || true

cat "${out}/e2e-summary.txt"
exit "${status}"
