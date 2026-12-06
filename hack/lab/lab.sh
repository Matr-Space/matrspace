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

# 验证服务器上的虚拟机实验室（总体设计 7.2 的一级系统、10.2 的装机矩阵 e2e、11.1 第 1 项）。
# 本机只拼命令：每个子命令都把 hack/lab/remote.sh 经 ssh 传到服务器上，以 root 执行（sudo -n bash -s）；
# ssh 与 check 再用取回的地址与主机密钥经服务器跳板登录虚拟机。用法见 hack/lab/README.md。
#
# 服务器的地址、用户名与私钥的文件名不写进仓库，从环境变量读取：
#   MATR_LAB_SSH           服务器，形如 user@host（必填）
#   MATR_LAB_KEY           登录服务器与虚拟机用的私钥的路径（必填，没有默认值；没设时报错退出）
#   MATR_LAB_PUBKEY        授权给虚拟机用户 matr 的公钥，默认 ${MATR_LAB_KEY}.pub
#   MATR_LAB_MAX_RUNNING   同时运行的实验室虚拟机上限，默认 4（资源预算）
#   MATR_LAB_PKG_MIRROR    matr-lab 网络上的虚拟机用的软件源：cn（默认，国内镜像站）或 official（保持官方源）
#   MATR_LAB_IMAGE_MIRROR  下载云镜像时先试国内镜像站（cn，默认）或只用官方地址（official）；
#                          校验和与签名始终取自官方地址
#
# 不改 ~/.ssh/config 与 ~/.ssh/known_hosts：登录虚拟机时用临时的 known_hosts，内容是服务器上
# 为该虚拟机预生成的主机密钥。兼容 macOS 自带的 bash 3.2。

set -o errexit
set -o nounset
set -o pipefail

LAB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REMOTE_SH="${LAB_DIR}/remote.sh"
VM_CHECK_SH="${LAB_DIR}/vm-check.sh"
VM_USER=matr
KNOWN_HOSTS_TMP=""

usage() {
  cat <<'EOF'
用法：hack/lab/lab.sh <子命令> [参数]

  images [系统...]          下载三种云镜像并核对官方校验和（默认全部；已有且校验一致的跳过）
  verify-images             重新计算基础镜像的校验和，确认没有被改动
  net                       建 matr-lab（NAT）与 matr-offline（隔离）两个网络并设为自动启动
  create <名> <系统> [--net nat|offline] [--cpus N] [--memory MiB] [--disk GiB] [--no-wait]
                            用后备文件方式建虚拟机（默认 nat、2 vCPU、4096 MiB、40 GiB），
                            等 SSH 就绪与 cloud-init 完成
  start <名>...             开机并等 SSH 就绪
  stop [--force] <名>...    正常关机；--force 在 180 秒后仍未关机时强制断电
  destroy <名>...           删除虚拟机、它的快照、磁盘、种子盘与 DHCP 预留（基础镜像不动）
  list                      列出实验室虚拟机
  snapshot <名> <快照名> [--live]
                            打内部快照；默认要求已关机，--live 打带内存状态的运行中快照
  restore <名> <快照名> [--start]
                            恢复到快照（运行中的先断电）；--start 恢复后开机
  ssh <名> [命令...]        经服务器跳板以 matr 登录虚拟机，或在虚拟机上执行命令
  ip <名>                   打印虚拟机的地址
  known-hosts <名>          打印虚拟机的 known_hosts 行（手工 ssh 时用，见 README）
  check <名>...             逐项检查：主机名、内核、cgroup v2、免密码 sudo、禁止密码登录、外网连通性

系统：ubuntu2404、rocky9、debian13
环境变量：MATR_LAB_SSH（必填）、MATR_LAB_KEY（必填，私钥路径）、MATR_LAB_PUBKEY、
          MATR_LAB_MAX_RUNNING、MATR_LAB_PKG_MIRROR、MATR_LAB_IMAGE_MIRROR（见 hack/lab/README.md）
EOF
}

die() {
  echo "错误：$*" >&2
  exit 1
}

cleanup() {
  if [ -n "${KNOWN_HOSTS_TMP}" ]; then
    rm -f "${KNOWN_HOSTS_TMP}"
  fi
}
trap cleanup EXIT

expand_home() {
  case "$1" in
    "~/"*) printf '%s/%s' "${HOME}" "${1#\~/}" ;;
    *) printf '%s' "$1" ;;
  esac
}

q() {
  printf '%q' "$1"
}

init_conn() {
  [ -n "${MATR_LAB_SSH:-}" ] || die "请设置 MATR_LAB_SSH=<用户>@<服务器>（见 hack/lab/README.md）"
  printf '%s' "${MATR_LAB_SSH}" | grep -Eq '^[A-Za-z0-9._-]+@[A-Za-z0-9.:_-]+$' \
    || die "MATR_LAB_SSH 应形如 user@host：${MATR_LAB_SSH}"
  [ -n "${MATR_LAB_KEY:-}" ] || die "请设置 MATR_LAB_KEY=<私钥路径>（没有默认值，见 hack/lab/README.md）"
  KEY="$(expand_home "${MATR_LAB_KEY}")"
  PUBKEY="$(expand_home "${MATR_LAB_PUBKEY:-${KEY}.pub}")"
  [ -r "${KEY}" ] || die "读不到私钥 ${KEY}（MATR_LAB_KEY）"
  SSH_OPTS=(-i "${KEY}" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10
    -o ServerAliveInterval=15 -o ServerAliveCountMax=8)
}

# remote <子命令> [参数...]：把 remote.sh 经标准输入传到服务器，以 root 执行。
remote() {
  local args="" a
  for a in "$@"; do
    args="${args} $(q "${a}")"
  done
  ssh "${SSH_OPTS[@]}" "${MATR_LAB_SSH}" \
    "sudo -n env MATR_LAB_MAX_RUNNING=$(q "${MATR_LAB_MAX_RUNNING:-4}") MATR_LAB_PKG_MIRROR=$(q "${MATR_LAB_PKG_MIRROR:-cn}") MATR_LAB_IMAGE_MIRROR=$(q "${MATR_LAB_IMAGE_MIRROR:-cn}") bash -s --${args}" \
    <"${REMOTE_SH}"
}

valid_name() {
  printf '%s' "$1" | grep -Eq '^[a-z][a-z0-9-]{0,30}[a-z0-9]$' || die "虚拟机名不合法：$1（小写字母开头，只含小写字母、数字与 -，2–32 个字符）"
}

valid_number() {
  printf '%s' "$2" | grep -Eq '^[0-9]{1,6}$' || die "$1 应为正整数：$2"
}

# vm_ssh <名> <0|1 是否分配终端> [命令...]：经服务器跳板登录虚拟机。
# 跳板用 ProxyCommand（ssh -W）而不是 -J：-J 不会把 -i 与 IdentitiesOnly 带给跳板连接。
vm_ssh() {
  local name="$1" tty="$2" info ip ktype kval proxy tflag=-T rc=0
  shift 2
  info="$(remote sshinfo "${name}")" || exit 1
  read -r ip ktype kval <<EOF
${info}
EOF
  [ -n "${kval:-}" ] || die "取不到 ${name} 的地址与主机密钥"
  if [ -z "${KNOWN_HOSTS_TMP}" ]; then
    KNOWN_HOSTS_TMP="$(mktemp "${TMPDIR:-/tmp}/lab-known_hosts.XXXXXX")"
  fi
  printf '%s %s %s\n' "${ip}" "${ktype}" "${kval}" >"${KNOWN_HOSTS_TMP}"
  proxy="ssh -i $(q "${KEY}") -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -W %h:%p $(q "${MATR_LAB_SSH}")"
  if [ "${tty}" = 1 ]; then
    tflag=-t
  fi
  set -- -i "${KEY}" -o IdentitiesOnly=yes -o UserKnownHostsFile="${KNOWN_HOSTS_TMP}" \
    -o GlobalKnownHostsFile=/dev/null -o StrictHostKeyChecking=yes \
    -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no \
    -o ConnectTimeout=20 -o ServerAliveInterval=15 -o LogLevel=ERROR \
    -o ProxyCommand="${proxy}" "${tflag}" "${VM_USER}@${ip}" "$@"
  ssh "$@" || rc=$?
  return "${rc}"
}

# wait_cloud_init <名>：SSH 刚就绪时用户可能还没建好，ssh 失败（255）就重试。
wait_cloud_init() {
  local name="$1" i rc out
  for i in $(seq 1 24); do
    rc=0
    out="$(vm_ssh "${name}" 0 'cloud-init status --wait >/dev/null 2>&1; cloud-init status --long' 2>&1)" || rc=$?
    if [ "${rc}" != 255 ]; then
      break
    fi
    sleep 5
  done
  printf '%s\n' "${out}" | sed 's/^/  /'
  case "${rc}" in
    0) echo "${name}：cloud-init 已完成" ;;
    2) echo "${name}：cloud-init 完成但有告警（degraded），见上面的输出" ;;
    255) die "${name}：经跳板 ssh 登录失败" ;;
    *) die "${name}：cloud-init 出错（退出码 ${rc}），用 lab.sh ssh ${name} sudo cloud-init status --long 查看" ;;
  esac
}

cmd_create() {
  local name os net=nat cpus=2 memory=4096 disk=40 wait=1 pub_b64
  [ "$#" -ge 2 ] || die "用法：create <名> <系统> [--net nat|offline] [--cpus N] [--memory MiB] [--disk GiB] [--no-wait]"
  name="$1"
  os="$2"
  shift 2
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --net) net="${2:-}"; shift 2 ;;
      --cpus) cpus="${2:-}"; shift 2 ;;
      --memory) memory="${2:-}"; shift 2 ;;
      --disk) disk="${2:-}"; shift 2 ;;
      --no-wait) wait=0; shift ;;
      *) die "create 不认识的参数：$1" ;;
    esac
  done
  valid_name "${name}"
  case "${os}" in ubuntu2404 | rocky9 | debian13) ;; *) die "系统只能是 ubuntu2404、rocky9、debian13：${os}" ;; esac
  case "${net}" in nat | offline) ;; *) die "--net 只能是 nat 或 offline：${net}" ;; esac
  valid_number --cpus "${cpus}"
  valid_number --memory "${memory}"
  valid_number --disk "${disk}"
  [ -r "${PUBKEY}" ] || die "读不到公钥 ${PUBKEY}（MATR_LAB_PUBKEY）"
  pub_b64="$(base64 <"${PUBKEY}" | tr -d '\n')"
  remote create "${name}" "${os}" "${net}" "${cpus}" "${memory}" "${disk}" "${pub_b64}"
  if [ "${wait}" = 1 ]; then
    wait_cloud_init "${name}"
  fi
}

cmd_ssh() {
  local name tty=0
  [ "$#" -ge 1 ] || die "用法：ssh <名> [命令...]"
  name="$1"
  shift
  valid_name "${name}"
  if [ "$#" -eq 0 ] && [ -t 0 ]; then
    tty=1
  fi
  vm_ssh "${name}" "${tty}" "$@"
}

cmd_known_hosts() {
  [ "$#" -eq 1 ] || die "用法：known-hosts <名>"
  valid_name "$1"
  remote sshinfo "$1"
}

# info_get <vminfo 的输出> <键>
info_get() {
  printf '%s\n' "$1" | sed -n "s/^$2=//p" | head -n 1
}

cmd_check() {
  local name info net kernel state ip rc all=0
  [ "$#" -ge 1 ] || die "用法：check <名>..."
  for name in "$@"; do
    valid_name "${name}"
    echo "== ${name}"
    info="$(remote vminfo "${name}")" || { all=1; continue; }
    net="$(info_get "${info}" NET)"
    kernel="$(info_get "${info}" KERNEL_EXPECT)"
    state="$(info_get "${info}" STATE)"
    ip="$(info_get "${info}" IP)"
    if [ "${state}" != running ]; then
      echo "失败  ${name} 没有运行（${state}）"
      all=1
      continue
    fi
    rc=0
    vm_ssh "${name}" 0 bash -s -- "${net}" "${kernel}" "${name}" <"${VM_CHECK_SH}" || rc=$?
    case "${rc}" in
      0 | 1) echo "通过  从本机经服务器跳板 ssh 登录 ${VM_USER}@${ip}（主机密钥核对通过）" ;;
      *) echo "失败  从本机经服务器跳板 ssh 登录 ${VM_USER}@${ip}（ssh 退出码 ${rc}）" ;;
    esac
    if [ "${net}" = offline ]; then
      remote probe "${name}" || rc=1
    fi
    if [ "${rc}" != 0 ]; then
      all=1
    fi
  done
  return "${all}"
}

main() {
  local cmd="${1:-help}"
  case "${cmd}" in
    help | -h | --help)
      usage
      return 0
      ;;
  esac
  shift
  init_conn
  case "${cmd}" in
    images | verify-images | net | start | stop | destroy | list | snapshot | restore | ip)
      remote "${cmd}" "$@"
      ;;
    create) cmd_create "$@" ;;
    ssh) cmd_ssh "$@" ;;
    known-hosts) cmd_known_hosts "$@" ;;
    check) cmd_check "$@" ;;
    *)
      usage >&2
      die "不认识的子命令：${cmd}"
      ;;
  esac
}

main "$@"
