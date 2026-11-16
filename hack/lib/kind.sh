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

# hack/kind-up.sh 与 hack/kind-down.sh 共用的定义，由它们 source，不单独执行。
# 兼容 macOS 自带的 bash 3.2：不用关联数组与 mapfile，set -u 下不展开空数组。

# 仓库根目录。
MATR_ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# 命令路径。Makefile 以环境变量 KIND、KUBECTL 传入（hack/README.md）；单独运行脚本时用这里的默认值。
KIND="${KIND:-${MATR_ROOT_DIR}/bin/kind}"
KUBECTL="${KUBECTL:-kubectl}"
# kind 的容器运行时，与 kind 自己读的环境变量同名；默认 docker。
MATR_KIND_PROVIDER="${KIND_EXPERIMENTAL_PROVIDER:-docker}"

# 三个集群的角色。kind 配置文件为 test/e2e/kind/<角色>.yaml，kind 集群名为 matr-<角色>。
# 改动时同步 test/e2e/e2e_test.go 里的集群清单。
MATR_KIND_ROLES="hub member-1 member-2"
MATR_KIND_CONFIG_DIR="${MATR_ROOT_DIR}/test/e2e/kind"

# kubeconfig 写到项目内的 hack/.kube/（已在 .gitignore），不改用户的 ~/.kube/config。
MATR_KUBECONFIG_DIR="${MATR_KUBECONFIG_DIR:-${MATR_ROOT_DIR}/hack/.kube}"

# 节点镜像；为空时用 bin/kind 版本自带的默认镜像（kind v0.33.0 为 Kubernetes v1.37.0）。
KIND_NODE_IMAGE="${KIND_NODE_IMAGE:-}"

# 等待控制面就绪的时长（kind create cluster --wait）。
MATR_KIND_WAIT="${MATR_KIND_WAIT:-180s}"

matr::log() {
  echo "[kind] $*"
}

matr::err() {
  echo "[kind] 错误：$*" >&2
}

# matr::kind::cluster_name <角色>：kind 集群名。
matr::kind::cluster_name() {
  echo "matr-$1"
}

# matr::kind::kubeconfig <角色>：该集群 kubeconfig 的路径。
matr::kind::kubeconfig() {
  echo "${MATR_KUBECONFIG_DIR}/$(matr::kind::cluster_name "$1").kubeconfig"
}

# matr::kind::namespaces <角色>：拉起集群后预先建好的命名空间，与 test/e2e/e2e_test.go 一致。
# - hub：平台命名空间 matr-platform（RFC 0001 §14）。内核在 hub 上的命名空间设计未定，本地开发暂装在这里。
# - 成员集群：matr-system，agent 与它的全部身份所在的命名空间（RFC 0002 §7.1）。
# TODO(RFC 0001 §14)：内核的命名空间定下后同步这里、e2e 与 charts/matrspace/README.md。
matr::kind::namespaces() {
  case "$1" in
    hub) echo "matr-platform" ;;
    *) echo "matr-system" ;;
  esac
}

# matr::kind::require_runtime：kind 用容器充当节点，容器运行时不可用时打印提示并退出。
matr::kind::require_runtime() {
  local provider="${MATR_KIND_PROVIDER}" detail
  if ! command -v "${provider}" >/dev/null 2>&1; then
    matr::err "未找到 ${provider} 命令。"
    if [ "${provider}" = "docker" ]; then
      echo "  kind 用 Docker 容器充当集群节点。请先安装提供 docker 命令的运行时（Docker Desktop、colima、OrbStack 等），" >&2
      echo "  或设 KIND_EXPERIMENTAL_PROVIDER=podman 改用 Podman。" >&2
    fi
    exit 1
  fi
  if ! detail="$("${provider}" info 2>&1 >/dev/null)"; then
    matr::err "${provider} 守护进程不可用（${provider} info 失败）。"
    if [ -n "${detail}" ]; then
      echo "${detail}" | sed -n '1,5s/^/  | /p' >&2
    fi
    if [ "${provider}" = "docker" ]; then
      echo "  请先启动 Docker Desktop（或 colima start 等），确认 docker info 能正常输出后重试。" >&2
    fi
    exit 1
  fi
}

# matr::kind::check_inotify：Linux 宿主机上检查 inotify 实例数的上限，不够时打印调整方法并退出。
# kind 节点是与宿主机共用内核的容器，节点里的 systemd、kubelet、kube-proxy 等占用的 inotify 实例都记在
# 宿主机同一个用户（root）的 fs.inotify.max_user_instances 上。Ubuntu 等发行版默认 128，拉起第三个集群时
# kube-proxy 报 “fsnotify watcher init: too many open files” 并反复重启，而节点照样 Ready，集群内的
# Service 不通（kind 文档 known-issues 的 “Pod errors due to too many open files”）。阈值取该文档的建议值。
# macOS 上节点跑在 Docker Desktop、colima 等的 Linux 虚拟机里，宿主机没有 /proc，直接跳过。
# 设 MATR_KIND_SKIP_INOTIFY_CHECK=1 可跳过（例如容器运行时在另一台 Linux 机器或虚拟机里）。
matr::kind::check_inotify() {
  local f=/proc/sys/fs/inotify instances watches
  if [ "${MATR_KIND_SKIP_INOTIFY_CHECK:-0}" = "1" ] || [ "$(uname -s)" != "Linux" ] \
    || [ ! -r "${f}/max_user_instances" ]; then
    return 0
  fi
  instances="$(cat "${f}/max_user_instances")"
  watches="$(cat "${f}/max_user_watches")"
  if [ "${instances}" -lt 512 ]; then
    matr::err "fs.inotify.max_user_instances=${instances}，低于 512：三个 kind 集群会耗尽 inotify 实例，kube-proxy 起不来。"
    echo "  请先调大（需要 root；kind 文档建议的取值）：" >&2
    echo "    sudo sysctl -w fs.inotify.max_user_instances=512 fs.inotify.max_user_watches=524288" >&2
    echo "  要重启后仍生效，把这两行写进 /etc/sysctl.d/ 下的一个 .conf 文件。" >&2
    echo "  确认运行时不在本机内核上时，可设 MATR_KIND_SKIP_INOTIFY_CHECK=1 跳过本检查。" >&2
    exit 1
  fi
  if [ "${watches}" -lt 524288 ]; then
    matr::log "提示：fs.inotify.max_user_watches=${watches}，低于 kind 文档建议的 524288；集群多或负载重时可能出现 too many open files"
  fi
}

# matr::kind::require_kind：检查 bin/kind（或 KIND 指定的路径）可执行。
matr::kind::require_kind() {
  if [ ! -x "${KIND}" ]; then
    matr::err "找不到可执行的 kind：${KIND}。先运行 make kind 安装到 bin/，或用环境变量 KIND 指定路径。"
    exit 1
  fi
}

# matr::kind::require_kubectl：检查 kubectl 可用。
matr::kind::require_kubectl() {
  if ! command -v "${KUBECTL}" >/dev/null 2>&1; then
    matr::err "找不到 kubectl：${KUBECTL}。请安装 kubectl，或用环境变量 KUBECTL 指定路径。"
    exit 1
  fi
}

# matr::kind::cluster_exists <集群名>：该 kind 集群是否已存在。
matr::kind::cluster_exists() {
  local name="$1" clusters existing
  clusters="$("${KIND}" get clusters 2>/dev/null)" || return 1
  for existing in ${clusters}; do
    if [ "${existing}" = "${name}" ]; then
      return 0
    fi
  done
  return 1
}
