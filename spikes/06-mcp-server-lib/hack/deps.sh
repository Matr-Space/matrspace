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

# 总体设计 11.1 第 6 项：引入 kubernetes-mcp-server 对依赖与二进制的影响。
#
# 原型 module require 根 module（replace 到 ../..），所以这里的最小版本选择结果，与“把上游库加进
# 根 go.mod”时相同。输出写到标准输出，不含本机路径。
#
# 用法：hack/deps.sh [输出目录]   （默认只打印）
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
root="$(cd "${here}/../.." && pwd)"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com \
  GONOPROXY=matrspace.com GOFLAGS=-mod=mod GOWORK=off
tmp="$(mktemp -d)"
# 在根 module 里运行 go list -m all 会往根 go.sum 补 /go.mod 的校验和；脚手架的文件不改，结束时还原。
cp "${root}/go.mod" "${root}/go.sum" "${tmp}/"
trap 'cp "${tmp}/go.mod" "${tmp}/go.sum" "${root}/"; rm -rf "${tmp}"' EXIT

up="$(cd "${here}" && go list -m -f '{{.Dir}}' github.com/containers/kubernetes-mcp-server)"

echo "## go 指令与工具链"
echo "根 go.mod：$(grep -E '^go ' "${root}/go.mod")；本机 go：$(cd "${root}" && GOTOOLCHAIN=local go version | awk '{print $3}')"
echo "上游 v0.1.3 go.mod：$(grep -E '^go ' "${up}/go.mod")"
echo "原型 go.mod：$(grep -E '^(go|toolchain) ' "${here}/go.mod" | tr '\n' ' ')；实际使用：$(cd "${here}" && go version | awk '{print $3}')"
echo

echo "## module 数（go list -m all）"
nroot="$(cd "${root}" && go list -m all | wc -l | tr -d ' ')"
nspike="$(cd "${here}" && go list -m all | wc -l | tr -d ' ')"
echo "根 module：${nroot}；加入上游后：${nspike}（含原型 module 自身与 replace 的两个本地 module）"
echo

echo "## 根 module 已有依赖中被抬高的版本"
(cd "${root}" && go list -m -f '{{.Path}} {{.Version}}' all) | sort >"${tmp}/root.txt"
(cd "${here}" && go list -m -f '{{.Path}} {{.Version}}' all) | sort >"${tmp}/spike.txt"
join "${tmp}/root.txt" "${tmp}/spike.txt" | awk '$2 != $3 && $2 != "" {print "- " $1 ": " $2 " → " $3}'
echo

echo "## 值得注意的新增 module"
for m in helm.sh/helm/v3 helm.sh/helm/v4 github.com/tektoncd/pipeline k8s.io/kubectl k8s.io/cli-runtime k8s.io/metrics \
  github.com/prometheus/prometheus github.com/prometheus/alertmanager github.com/philippgille/chromem-go \
  github.com/coreos/go-oidc/v3 github.com/modelcontextprotocol/go-sdk; do
  v="$(grep -E "^${m} " "${tmp}/spike.txt" | awk '{print $2}' || true)"
  r="$(grep -E "^${m} " "${tmp}/root.txt" | awk '{print $2}' || true)"
  [[ -n "${v}" ]] && echo "- ${m} ${v}$([[ -z "${r}" ]] && echo '（根 module 原来没有）')"
done
echo

echo "## 根 module 在抬高后的版本下能否编译与通过单元测试（不含 envtest）"
if (cd "${here}" && go build matrspace.com/matrspace/... 2>"${tmp}/build.err"); then
  echo "- go build matrspace.com/matrspace/...：通过"
else
  echo "- go build matrspace.com/matrspace/...：失败"; sed 's/^/    /' "${tmp}/build.err" | head -20
fi
if (cd "${here}" && KUBEBUILDER_ASSETS= go test -count=1 matrspace.com/matrspace/... >"${tmp}/test.out" 2>&1); then
  echo "- go test matrspace.com/matrspace/...：通过（$(grep -c '^ok' "${tmp}/test.out") 个包 ok）"
else
  echo "- go test matrspace.com/matrspace/...：失败"; grep -E '^(FAIL|---)' "${tmp}/test.out" | head -20
fi
echo

echo "## 各程序链接的包数与二进制大小（-trimpath -ldflags=-s -w，$(go env GOOS)/$(go env GOARCH)）"
echo "| 程序 | 链接的包 | 其中上游包 | 含 helm.sh/helm/v3 | 二进制 |"
echo "|---|---|---|---|---|"
for p in base b a; do
  pkg="matrspace.com/matrspace/spikes/06-mcp-server-lib/hack/size/${p}"
  deps="$(cd "${here}" && go list -deps "${pkg}")"
  n="$(echo "${deps}" | wc -l | tr -d ' ')"
  nu="$(echo "${deps}" | grep -c '^github.com/containers/kubernetes-mcp-server' || true)"
  helm="$(echo "${deps}" | grep -q '^helm.sh/helm/v3' && echo 是 || echo 否)"
  (cd "${here}" && go build -trimpath -ldflags='-s -w' -o "${tmp}/${p}" "${pkg}")
  sz="$(wc -c <"${tmp}/${p}" | tr -d ' ')"
  echo "| ${p} | ${n} | ${nu} | ${helm} | $(awk -v s="${sz}" 'BEGIN{printf "%.1f MiB", s/1048576}') |"
done
(cd "${root}" && GOTOOLCHAIN=local go build -trimpath -ldflags='-s -w' -o "${tmp}/gw" ./cmd/matr-apiserver)
echo "| 参照：现有 cmd/matr-apiserver（根 module 自己的版本） | $(cd "${root}" && GOTOOLCHAIN=local go list -deps ./cmd/matr-apiserver | wc -l | tr -d ' ') | 0 | 否 | $(awk -v s="$(wc -c <"${tmp}/gw")" 'BEGIN{printf "%.1f MiB", s/1048576}') |"
echo
echo "base：官方 Go SDK 的 Stateless handler + 网关认证过滤器 + client-go；b：接法 B（只注册 core 工具集）；a：接法 A（上游 pkg/mcp，连带全部工具集）。"
