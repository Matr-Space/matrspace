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

# 用 bin/kind 拉起本地开发用的三个集群：matr-hub、matr-member-1、matr-member-2（总体设计 10.2）。
# kind 只用于开发与 e2e，产品的任何路径都不依赖它。由 make kind-up 调用，也可以单独运行。
#
# 可以重复执行：已存在的集群不重建，只重新导出 kubeconfig、补建命名空间。
#
# 环境变量：
#   KIND                        kind 的路径，默认 bin/kind（make kind 安装）
#   KUBECTL                     kubectl 的路径，默认取 PATH 里的 kubectl
#   KIND_NODE_IMAGE             节点镜像，默认用 kind 版本自带的
#   KIND_EXPERIMENTAL_PROVIDER  kind 的容器运行时，默认 docker
#   MATR_KUBECONFIG_DIR         kubeconfig 的目录，默认 hack/.kube
#   MATR_KIND_WAIT              等待控制面就绪、再等 kube-proxy 与 CoreDNS 就绪的时长，默认 180s
#   MATR_KIND_SKIP_INOTIFY_CHECK  设为 1 时跳过 Linux 宿主机的 inotify 上限检查（hack/lib/kind.sh）
#
# make dev 在此基础上生成开发 PKI、构建镜像、kind load 到各集群、装 CRD 与两个 chart（根 Makefile）。

set -o errexit
set -o nounset
set -o pipefail

# shellcheck source=hack/lib/kind.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/kind.sh"

# create_cluster <角色>：创建一个集群；已存在时只重新导出 kubeconfig。
create_cluster() {
  local role="$1" name kubeconfig config
  name="$(matr::kind::cluster_name "${role}")"
  kubeconfig="$(matr::kind::kubeconfig "${role}")"
  config="${MATR_KIND_CONFIG_DIR}/${role}.yaml"

  if [ ! -f "${config}" ]; then
    matr::err "找不到 kind 配置文件：${config}"
    exit 1
  fi

  if matr::kind::cluster_exists "${name}"; then
    matr::log "集群 ${name} 已存在，跳过创建，重新导出 kubeconfig"
    "${KIND}" export kubeconfig --name "${name}" --kubeconfig "${kubeconfig}"
  else
    matr::log "创建集群 ${name}（配置 test/e2e/kind/${role}.yaml）"
    if [ -n "${KIND_NODE_IMAGE}" ]; then
      "${KIND}" create cluster --name "${name}" --config "${config}" --kubeconfig "${kubeconfig}" \
        --image "${KIND_NODE_IMAGE}" --wait "${MATR_KIND_WAIT}"
    else
      "${KIND}" create cluster --name "${name}" --config "${config}" --kubeconfig "${kubeconfig}" \
        --wait "${MATR_KIND_WAIT}"
    fi
  fi
  chmod 600 "${kubeconfig}"
}

# wait_system_pods <角色>：等该集群 kube-system 里的 kube-proxy 与 CoreDNS 就绪。
# kind create cluster --wait 只等控制面节点 Ready。kube-proxy 反复重启时节点照样 Ready，但集群内的 Service
# 不通（例如宿主机的 inotify 上限不够），要到 make deploy-dev 才以别的形式失败；这里提前报出来。
wait_system_pods() {
  local role="$1" name kubeconfig workload
  name="$(matr::kind::cluster_name "${role}")"
  kubeconfig="$(matr::kind::kubeconfig "${role}")"
  matr::log "等待 ${name} 的 kube-proxy 与 CoreDNS 就绪"
  for workload in daemonset/kube-proxy deployment/coredns; do
    if ! "${KUBECTL}" --kubeconfig "${kubeconfig}" -n kube-system rollout status "${workload}" \
      --timeout="${MATR_KIND_WAIT}" >/dev/null; then
      matr::err "${name} 的 ${workload} 在 ${MATR_KIND_WAIT} 内没有就绪。排查：${KUBECTL} --kubeconfig ${kubeconfig} -n kube-system get pods"
      exit 1
    fi
  done
}

# ensure_namespaces <角色>：建好该集群预期的命名空间（已存在时跳过）。
ensure_namespaces() {
  local role="$1" kubeconfig ns
  kubeconfig="$(matr::kind::kubeconfig "${role}")"
  for ns in $(matr::kind::namespaces "${role}"); do
    if "${KUBECTL}" --kubeconfig "${kubeconfig}" get namespace "${ns}" >/dev/null 2>&1; then
      continue
    fi
    matr::log "在 $(matr::kind::cluster_name "${role}") 上创建命名空间 ${ns}"
    "${KUBECTL}" --kubeconfig "${kubeconfig}" create namespace "${ns}" >/dev/null
  done
}

# print_summary：打印 kubeconfig 的位置与 hub 在 kind 网络里的地址。
print_summary() {
  local role hub_node hub_ip=""
  echo
  matr::log "三个集群已就绪。kubeconfig（只在本项目内，不改 ~/.kube/config）："
  for role in ${MATR_KIND_ROLES}; do
    echo "  $(matr::kind::cluster_name "${role}")  ${MATR_KUBECONFIG_DIR}/$(matr::kind::cluster_name "${role}").kubeconfig"
  done
  echo "  例：kubectl --kubeconfig ${MATR_KUBECONFIG_DIR}/matr-hub.kubeconfig get nodes"

  hub_node="$(matr::kind::cluster_name hub)-control-plane"
  if [ "${MATR_KIND_PROVIDER}" = "docker" ]; then
    hub_ip="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "${hub_node}" 2>/dev/null \
      | awk '{print $1}')" || hub_ip=""
  fi
  echo
  echo "  hub 网关（内核 chart 用 charts/matrspace/ci/kind-hub-values.yaml，Service 为 NodePort 30443，走 TLS）："
  echo "    本机访问：      https://127.0.0.1:30443"
  if [ -n "${hub_ip}" ]; then
    echo "    成员集群内访问：https://${hub_ip}:30443（agent chart 的 hub.address，make deploy-dev 会自动传入）"
  fi
  echo "    网关证书由开发 CA 签发（make dev-pki，产物在 hack/.pki/；SAN 含上面两个地址）。"
  echo
  echo "  下一步：make dev-pki console-build images kind-load install-crds deploy-dev"
  echo "         （或直接 make dev，它包含 kind-up）；之后 make console-dev 运行控制台 dev server。"
  echo "  运行 e2e 冒烟测试：make test-e2e"
}

main() {
  matr::kind::require_runtime
  matr::kind::require_kind
  matr::kind::require_kubectl
  matr::kind::check_inotify

  (umask 077 && mkdir -p "${MATR_KUBECONFIG_DIR}")

  local role
  for role in ${MATR_KIND_ROLES}; do
    create_cluster "${role}"
  done
  for role in ${MATR_KIND_ROLES}; do
    wait_system_pods "${role}"
  done
  for role in ${MATR_KIND_ROLES}; do
    ensure_namespaces "${role}"
  done
  print_summary
}

main "$@"
