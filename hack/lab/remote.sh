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

# 虚拟机实验室的服务器端（用法见 hack/lab/README.md）。不要直接运行：由 hack/lab/lab.sh 经 ssh
# 传到验证服务器上，以 root 身份从标准输入执行：
#
#   ssh <服务器> 'sudo -n env MATR_LAB_...=<值> bash -s -- <子命令> [参数...]' < hack/lab/remote.sh
#
# - 脚本本身从标准输入读入，所以 main 一开始就把标准输入换成 /dev/null，子命令都不读标准输入。
# - 参数在 lab.sh 里检查过一次，这里按白名单再校验一遍。
# - 只用服务器上已装好的 libvirt、qemu-img、virt-install、cloud-localds、curl、gpg、gpgv、jq、openssh。
# - 不碰服务器的 ens160、默认路由与 libvirt 的 default 网络；虚拟机只接本脚本建的两个网络。
# - 语法兼容 bash 3.2（make verify-scripts 在 macOS 上执行 bash -n），服务器上由 bash 5 执行。
#
# 服务器上的目录：
#   /var/lib/libvirt/images/matr-base/            基础云镜像（root 所有、0444），旁边的 <文件>.info 记录来源与校验和
#   /var/lib/libvirt/images/matr-lab/<名>.qcow2   虚拟机磁盘，以基础镜像为后备文件（qcow2 backing file）
#   /var/lib/libvirt/images/matr-lab/<名>-seed.iso  cloud-init 的 NoCloud 种子盘
#   /var/lib/libvirt/images/matr-lab/meta/<名>/   vm.env、user-data、meta-data、预生成的 SSH 主机密钥
#   /var/lib/libvirt/qemu/nvram/<名>_VARS.qcow2   UEFI 变量存储
#
# virt-install 第一次用 matr-lab/ 目录时会自动建一个同名的目录型存储池（matr-lab），不影响别的东西。

set -o errexit
set -o nounset
set -o pipefail

export LIBVIRT_DEFAULT_URI=qemu:///system
export LC_ALL=C

BASE_DIR=/var/lib/libvirt/images/matr-base
LAB_DIR=/var/lib/libvirt/images/matr-lab
META_DIR="${LAB_DIR}/meta"
LOCK_FILE="${LAB_DIR}/.lock"
VM_USER=matr
ALL_OS="ubuntu2404 rocky9 debian13"

# 由 lab.sh 经 env 传入。
MAX_RUNNING="${MATR_LAB_MAX_RUNNING:-4}"
PKG_MIRROR="${MATR_LAB_PKG_MIRROR:-cn}"
IMAGE_MIRROR="${MATR_LAB_IMAGE_MIRROR:-cn}"

# 两个 libvirt 网络。网段避开服务器所在局域网 192.168.0.0/16、Docker 与 kind 的 172.17–172.31，
# 以及 test/e2e/kind 里三个集群的 10.10–10.12、10.110–10.112。
#   matr-lab      NAT，经服务器上外网；dnsmasq 提供 DHCP 与 DNS（本地域 lab.internal）
#   matr-offline  隔离，没有转发、不下发默认路由、不提供 DNS；服务器经 10.70.2.1 访问虚拟机
NAT_NET=matr-lab
NAT_BRIDGE=virbr-matrlab
NAT_PREFIX=10.70.1
OFF_NET=matr-offline
OFF_BRIDGE=virbr-matroff
OFF_PREFIX=10.70.2
# .10–.99 由 create 逐台分配并写成 DHCP 预留（重启、恢复快照后地址不变，供多节点集群使用），.100–.254 是动态池。
STATIC_FIRST=10
STATIC_LAST=99

# 等待虚拟机 SSH 就绪的时长（秒）。
READY_TIMEOUT=420

# 固件：UEFI（OVMF，不开安全启动）。这台服务器本身是 VMware 虚拟机，经嵌套虚拟化跑 KVM；
# 用 SeaBIOS 时 Rocky 9 与 Debian 13 在 BIOS 阶段执行实模式的软中断（int 19h、int 10h）时
# 必然报 “KVM: entry failed, hardware error 0x7” 并暂停，UEFI 下没有这个问题（2026-11-15 实测）。
# 变量存储（nvram）是 /var/lib/libvirt/qemu/nvram/<名>_VARS.qcow2，由 create 从 OVMF_VARS 转换生成，随内部快照一起保存。
OVMF_CODE=/usr/share/OVMF/OVMF_CODE_4M.fd
OVMF_VARS=/usr/share/OVMF/OVMF_VARS_4M.fd
NVRAM_DIR=/var/lib/libvirt/qemu/nvram

# 退出时要清理的东西。
DL_TMP=""
CREATE_NAME=""
CREATE_DONE=0

log() {
  printf '%s\n' "$*" >&2
}

die() {
  printf '错误：%s\n' "$*" >&2
  exit 1
}

# ---------------------------------------------------------------------------
# 三种系统。版本与校验和钉在这里，改版本时同步 hack/lab/README.md 的系统表。
#
# OS_DIRS          官方发布目录（可以有多个，依次尝试；校验和文件与签名只从这里取，不从镜像站取）
# OS_FILE          官方目录里的镜像文件名
# OS_MIRROR_URLS   国内镜像站上同一个文件（MATR_LAB_IMAGE_MIRROR=cn 时先试；内容按官方校验和核对，不一致就丢弃）
# OS_SUMS_FILE     官方校验和文件；OS_SUMS_NAME 是镜像在其中的条目名
# OS_SIG_FILE      校验和文件的 OpenPGP 签名；OS_SIG_TYPE：keyring（用服务器系统自带的密钥环）、
#                  key（从官方取公钥并核对钉住的指纹）、none（上游不发布签名）
# OS_DIGEST        钉住的校验和：官方校验和文件里的值与下载文件的值都必须等于它
# OS_KERNEL        镜像自带的内核（Ubuntu 与 Debian 取自官方的包清单，Rocky 取自镜像里装的 kernel 包），
#                  lab.sh check 核对虚拟机的 uname -r 与它一致
# ---------------------------------------------------------------------------
os_def() {
  OS_KEY="$1"
  OS_KEYRING=""
  OS_KEY_URL=""
  OS_KEY_FPR=""
  OS_SIG_FILE=""
  case "$1" in
    ubuntu2404)
      OS_TITLE="Ubuntu 24.04 LTS (noble) server cloud image amd64, release-20261017"
      OS_OSINFO=ubuntu24.04
      OS_FAMILY=ubuntu
      OS_BASE=ubuntu-24.04-server-cloudimg-amd64-20261017.qcow2
      OS_DIRS="https://cloud-images.ubuntu.com/releases/noble/release-20261017"
      OS_FILE=ubuntu-24.04-server-cloudimg-amd64.img
      # 清华的 ubuntu-cloud-images 只同步按构建序号命名的目录；release-20261017 就是序号 20261017 的构建。
      OS_MIRROR_URLS="https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cloud-images/noble/20261017/noble-server-cloudimg-amd64.img"
      OS_SUMS_FILE=SHA256SUMS
      OS_SUMS_NAME=ubuntu-24.04-server-cloudimg-amd64.img
      OS_SIG_FILE=SHA256SUMS.gpg
      OS_SIG_TYPE=keyring
      OS_KEYRING=/usr/share/keyrings/ubuntu-cloudimage-keyring.gpg
      OS_ALGO=sha256
      OS_DIGEST=04e8f2461a16a44e78a370284471f29616cdd9baf1893df25807b71f985b6c94
      OS_KERNEL=6.8.0-147-generic
      ;;
    rocky9)
      OS_TITLE="Rocky Linux 9.8 GenericCloud Base x86_64, 20260525.0"
      OS_OSINFO=rocky9
      OS_FAMILY=rocky
      OS_BASE=Rocky-9-GenericCloud-Base-9.8-20260525.0.x86_64.qcow2
      # 9.9 发布后 9.8 的目录会移到 vault。
      OS_DIRS="https://download.rockylinux.org/pub/rocky/9.8/images/x86_64 https://dl.rockylinux.org/vault/rocky/9.8/images/x86_64"
      OS_FILE=Rocky-9-GenericCloud-Base-9.8-20260525.0.x86_64.qcow2
      OS_MIRROR_URLS="https://mirrors.ustc.edu.cn/rocky/9.8/images/x86_64/Rocky-9-GenericCloud-Base-9.8-20260525.0.x86_64.qcow2"
      OS_SUMS_FILE=Rocky-9-GenericCloud-Base-9.8-20260525.0.x86_64.qcow2.CHECKSUM
      OS_SUMS_NAME=Rocky-9-GenericCloud-Base-9.8-20260525.0.x86_64.qcow2
      OS_SIG_FILE=Rocky-9-GenericCloud-Base-9.8-20260525.0.x86_64.qcow2.CHECKSUM.asc
      OS_SIG_TYPE=key
      # Rocky Enterprise Software Foundation - Release key 2022（RPM-GPG-KEY-Rocky-9）。指纹于 2026-11-15 核对：
      # download.rockylinux.org、mirrors.ustc.edu.cn、mirrors.aliyun.com 三处取得的公钥逐字节相同。
      OS_KEY_URL=https://download.rockylinux.org/pub/rocky/RPM-GPG-KEY-Rocky-9
      OS_KEY_FPR=21CB256AE16FC54C6E652949702D426D350D275D
      OS_ALGO=sha256
      OS_DIGEST=92c206cc6f790c61583247eefe87890f8828420662c17cacf247cec78ab4eec8
      OS_KERNEL=5.14.0-687.10.1.el9_8.0.1.x86_64
      ;;
    debian13)
      OS_TITLE="Debian 13 (trixie) genericcloud amd64, 20261111-2659"
      OS_OSINFO=debian13
      OS_FAMILY=debian
      OS_BASE=debian-13-genericcloud-amd64-20261111-2659.qcow2
      OS_DIRS="https://cloud.debian.org/images/cloud/trixie/20261111-2659"
      OS_FILE=debian-13-genericcloud-amd64-20261111-2659.qcow2
      # 中科大的 debian-cdimage/cloud 同步有滞后，没有这个构建时自动退回官方地址。
      OS_MIRROR_URLS="https://mirrors.ustc.edu.cn/debian-cdimage/cloud/trixie/20261111-2659/debian-13-genericcloud-amd64-20261111-2659.qcow2"
      OS_SUMS_FILE=SHA512SUMS
      OS_SUMS_NAME=debian-13-genericcloud-amd64-20261111-2659.qcow2
      # Debian 的云镜像目录不发布签名，只能核对经 HTTPS 从 cloud.debian.org 取得的 SHA512SUMS 与钉住的值。
      OS_SIG_TYPE=none
      OS_ALGO=sha512
      OS_DIGEST=3247873136ba09b060fab45e9c115239f81c1d401fce00b8fa9b872013f7135d6a40b12462ab5ac03b9fa4ed5955dd0e8d1c900109a939ad7a0a4dafe7dea47b
      OS_KERNEL=6.12.116+deb13-cloud-amd64
      ;;
    *)
      die "不认识的系统：$1（可选：${ALL_OS}）"
      ;;
  esac
}

# ---------------------------------------------------------------------------
# 通用
# ---------------------------------------------------------------------------

need_cmds() {
  local c
  for c in "$@"; do
    command -v "$c" >/dev/null 2>&1 || die "服务器上缺少命令 ${c}"
  done
}

valid_name() {
  printf '%s' "$1" | grep -Eq '^[a-z][a-z0-9-]{0,30}[a-z0-9]$'
}

valid_snap() {
  printf '%s' "$1" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$'
}

valid_uint() {
  printf '%s' "$1" | grep -Eq '^[0-9]{1,6}$'
}

check_name() {
  valid_name "$1" || die "虚拟机名不合法：$1（小写字母开头，只含小写字母、数字与 -，2–32 个字符）"
}

# env_get <文件> <键>：读 vm.env 里的一个值（不 source 文件）。
env_get() {
  sed -n "s/^$2=//p" "$1" | head -n 1
}

vm_env() {
  printf '%s/%s/vm.env' "${META_DIR}" "$1"
}

# require_vm <名>：只操作本脚本建的虚拟机。
require_vm() {
  check_name "$1"
  [ -f "$(vm_env "$1")" ] || die "没有由本脚本创建的虚拟机 $1（lab.sh list 查看）"
  virsh dominfo "$1" >/dev/null 2>&1 || die "libvirt 里没有域 $1，但 ${META_DIR}/$1 存在：请人工检查"
}

dom_state() {
  virsh domstate "$1" 2>/dev/null | head -n 1 || true
}

lab_vms() {
  local f
  [ -d "${META_DIR}" ] || return 0
  for f in "${META_DIR}"/*/vm.env; do
    [ -f "$f" ] || continue
    basename "$(dirname "$f")"
  done
}

running_count() {
  local n=0 v
  for v in $(lab_vms); do
    if [ "$(dom_state "$v")" = "running" ]; then
      n=$((n + 1))
    fi
  done
  echo "$n"
}

# check_budget：同一时间最多开 MAX_RUNNING 台（资源预算，hack/lab/README.md）。
check_budget() {
  local n
  n="$(running_count)"
  if [ "$n" -ge "${MAX_RUNNING}" ]; then
    die "已有 ${n} 台实验室虚拟机在运行，达到上限 ${MAX_RUNNING}（MATR_LAB_MAX_RUNNING）；先 stop 其他虚拟机"
  fi
}

take_lock() {
  install -d -m 0711 -o root -g root "${LAB_DIR}"
  exec 9>"${LOCK_FILE}"
  flock -w 300 9 || die "等待 ${LOCK_FILE} 超时：另一个实验室命令正在执行"
}

net_name_of() {
  case "$1" in
    nat) echo "${NAT_NET}" ;;
    offline) echo "${OFF_NET}" ;;
    *) die "网络只能是 nat 或 offline：$1" ;;
  esac
}

net_prefix_of() {
  case "$1" in
    nat) echo "${NAT_PREFIX}" ;;
    offline) echo "${OFF_PREFIX}" ;;
  esac
}

net_active() {
  virsh net-info "$1" 2>/dev/null | awk '$1 == "Active:" { print $2 }'
}

file_digest() {
  "${1}sum" "$2" | awk '{ print $1 }'
}

on_exit() {
  local rc=$?
  if [ -n "${DL_TMP}" ] && [ -d "${DL_TMP}" ]; then
    rm -rf -- "${DL_TMP}"
  fi
  if [ -n "${CREATE_NAME}" ] && [ "${CREATE_DONE}" = 0 ]; then
    log "创建 ${CREATE_NAME} 失败，回滚已建的部分"
    remove_vm_files "${CREATE_NAME}" || true
  fi
  exit "$rc"
}
trap on_exit EXIT

# ---------------------------------------------------------------------------
# images：下载并核对三种云镜像
# ---------------------------------------------------------------------------

# fetch_small <URL> <文件>：取校验和、签名、公钥这类小文件。只允许 HTTPS（含重定向）。
fetch_small() {
  curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 --retry-delay 3 \
    --connect-timeout 20 --max-time 600 -o "$2" "$1"
}

# fetch_big <URL> <文件>：下载镜像，断线或卡住（60 秒低于 50 KB/s）时续传，最多 8 次。
# HTTP 错误（如 404）不重试，由调用方换下一个来源。
fetch_big() {
  local url="$1" out="$2" i rc
  for i in 1 2 3 4 5 6 7 8; do
    rc=0
    curl -fL --proto '=https' --proto-redir '=https' -sS -C - \
      --connect-timeout 20 --speed-limit 51200 --speed-time 60 \
      -w '  已下载 %{size_download} 字节，%{speed_download} 字节/秒\n' \
      -o "$out" "$url" >&2 || rc=$?
    case "$rc" in
      0) return 0 ;;
      22) return 1 ;;
    esac
    log "  下载中断（curl 退出码 ${rc}），$((i * 5)) 秒后续传（第 ${i} 次）"
    sleep $((i * 5))
  done
  return 1
}

# sums_lookup <校验和文件> <条目名>：同时认 GNU 格式（<值> [*]<名>）与 BSD 格式（SHA256 (<名>) = <值>）。
sums_lookup() {
  awk -v n="$2" '
    $1 ~ /^SHA(256|512)$/ && $2 == "(" n ")" && $3 == "=" { print $4; exit }
    $2 == n || $2 == "*" n { print $1; exit }
  ' "$1"
}

# verify_sums <下载目录>：从官方目录取校验和文件与签名，验签，并核对其中的值等于钉住的值。
verify_sums() {
  local dl="$1" dir got="" official fpr npub
  for dir in ${OS_DIRS}; do
    rm -f "${dl}/sums" "${dl}/sums.sig"
    if ! fetch_small "${dir}/${OS_SUMS_FILE}" "${dl}/sums"; then
      log "  取不到 ${dir}/${OS_SUMS_FILE}"
      continue
    fi
    if [ -n "${OS_SIG_FILE}" ] && ! fetch_small "${dir}/${OS_SIG_FILE}" "${dl}/sums.sig"; then
      log "  取不到 ${dir}/${OS_SIG_FILE}"
      continue
    fi
    SUMS_URL="${dir}/${OS_SUMS_FILE}"
    got=1
    break
  done
  [ -n "${got}" ] || die "[${OS_KEY}] 所有官方目录都取不到校验和文件"
  log "  官方校验和：${SUMS_URL}"

  install -d -m 0700 "${dl}/gnupg"
  case "${OS_SIG_TYPE}" in
    keyring)
      [ -f "${OS_KEYRING}" ] || die "[${OS_KEY}] 服务器上没有密钥环 ${OS_KEYRING}"
      GNUPGHOME="${dl}/gnupg" gpgv --keyring "${OS_KEYRING}" "${dl}/sums.sig" "${dl}/sums" >&2 \
        || die "[${OS_KEY}] ${OS_SIG_FILE} 验签失败"
      SIG_DESC="gpgv 用服务器自带的 ${OS_KEYRING} 验证 ${OS_SIG_FILE} 通过"
      ;;
    key)
      fetch_small "${OS_KEY_URL}" "${dl}/key.asc" || die "[${OS_KEY}] 取不到公钥 ${OS_KEY_URL}"
      gpg --homedir "${dl}/gnupg" --batch --show-keys --with-colons "${dl}/key.asc" >"${dl}/key.colons" 2>/dev/null \
        || die "[${OS_KEY}] 解析公钥 ${OS_KEY_URL} 失败"
      npub="$(grep -c '^pub:' "${dl}/key.colons" || true)"
      fpr="$(awk -F: '$1 == "fpr" { print $10; exit }' "${dl}/key.colons")"
      [ "${npub}" = 1 ] && [ "${fpr}" = "${OS_KEY_FPR}" ] \
        || die "[${OS_KEY}] ${OS_KEY_URL} 的指纹是 ${fpr:-空}（主密钥 ${npub} 个），与钉住的 ${OS_KEY_FPR} 不符"
      gpg --homedir "${dl}/gnupg" --batch --dearmor -o "${dl}/key.gpg" "${dl}/key.asc"
      GNUPGHOME="${dl}/gnupg" gpgv --keyring "${dl}/key.gpg" "${dl}/sums.sig" "${dl}/sums" >&2 \
        || die "[${OS_KEY}] ${OS_SIG_FILE} 验签失败"
      SIG_DESC="gpgv 用指纹 ${OS_KEY_FPR} 的公钥验证 ${OS_SIG_FILE} 通过"
      ;;
    none)
      SIG_DESC="上游不发布签名，只核对经 HTTPS 取得的 ${OS_SUMS_FILE}"
      ;;
  esac
  log "  ${SIG_DESC}"

  official="$(sums_lookup "${dl}/sums" "${OS_SUMS_NAME}")"
  [ -n "${official}" ] || die "[${OS_KEY}] ${OS_SUMS_FILE} 里没有 ${OS_SUMS_NAME}"
  [ "${official}" = "${OS_DIGEST}" ] \
    || die "[${OS_KEY}] 官方 ${OS_ALGO} 是 ${official}，与脚本里钉住的 ${OS_DIGEST} 不符：上游可能重新发布了，请核实后更新 remote.sh"
  log "  官方 ${OS_ALGO} 与钉住的值一致：${OS_DIGEST}"
}

# check_image <文件>：只接受没有后备文件、没有外部数据文件的 qcow2。
check_image() {
  local info fmt backing datafile
  info="$(qemu-img info --output=json -f qcow2 "$1")" || die "[${OS_KEY}] qemu-img info 失败"
  fmt="$(printf '%s' "${info}" | jq -r '.format')"
  backing="$(printf '%s' "${info}" | jq -r '."backing-filename" // empty')"
  datafile="$(printf '%s' "${info}" | jq -r '."format-specific".data."data-file" // empty')"
  [ "${fmt}" = qcow2 ] || die "[${OS_KEY}] 镜像格式是 ${fmt}，不是 qcow2"
  [ -z "${backing}" ] || die "[${OS_KEY}] 镜像带后备文件 ${backing}，拒绝使用"
  [ -z "${datafile}" ] || die "[${OS_KEY}] 镜像带外部数据文件 ${datafile}，拒绝使用"
}

image_fetch() {
  local final digest url urls dir
  os_def "$1"
  final="${BASE_DIR}/${OS_BASE}"
  log "[${OS_KEY}] ${OS_TITLE}"
  if [ -f "${final}" ]; then
    digest="$(file_digest "${OS_ALGO}" "${final}")"
    [ "${digest}" = "${OS_DIGEST}" ] \
      || die "[${OS_KEY}] ${final} 的 ${OS_ALGO} 是 ${digest}，与钉住的值不符：基础镜像可能被改动过，请人工检查（不会自动覆盖）"
    log "  已有 ${final}，${OS_ALGO} 与钉住的值一致，跳过下载"
    return 0
  fi

  # 每个镜像下载到自己的新目录，验证通过后才移到 matr-base/。
  DL_TMP="$(mktemp -d "${BASE_DIR}/.download-${OS_KEY}.XXXXXX")"
  verify_sums "${DL_TMP}"

  urls=""
  if [ "${IMAGE_MIRROR}" = cn ]; then
    urls="${OS_MIRROR_URLS}"
  fi
  for dir in ${OS_DIRS}; do
    urls="${urls} ${dir}/${OS_FILE}"
  done
  IMAGE_URL=""
  for url in ${urls}; do
    rm -f "${DL_TMP}/image"
    log "  下载 ${url}"
    if ! fetch_big "${url}" "${DL_TMP}/image"; then
      log "  这个来源不可用，换下一个"
      continue
    fi
    digest="$(file_digest "${OS_ALGO}" "${DL_TMP}/image")"
    if [ "${digest}" = "${OS_DIGEST}" ]; then
      IMAGE_URL="${url}"
      break
    fi
    log "  ${OS_ALGO} 是 ${digest}，与官方值不符，丢弃，换下一个来源"
  done
  [ -n "${IMAGE_URL}" ] || die "[${OS_KEY}] 所有来源都没有得到校验和一致的镜像"
  log "  ${OS_ALGO} 与官方值一致"

  check_image "${DL_TMP}/image"
  chown root:root "${DL_TMP}/image"
  chmod 0444 "${DL_TMP}/image"
  mv -- "${DL_TMP}/image" "${final}"
  {
    echo "os=${OS_KEY}"
    echo "title=${OS_TITLE}"
    echo "file=${final}"
    echo "downloaded_from=${IMAGE_URL}"
    echo "checksum_file=${SUMS_URL}"
    echo "signature=${SIG_DESC}"
    echo "${OS_ALGO}=${OS_DIGEST}"
    echo "kernel=${OS_KERNEL}"
    echo "downloaded_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"${final}.info"
  chmod 0444 "${final}.info"
  rm -rf -- "${DL_TMP}"
  DL_TMP=""
  log "  已放到 ${final}（只读）"
}

cmd_images() {
  local os list="$*"
  need_cmds curl gpg gpgv qemu-img jq sha256sum sha512sum
  [ -n "${list}" ] || list="${ALL_OS}"
  install -d -m 0755 -o root -g root "${BASE_DIR}"
  for os in ${list}; do
    image_fetch "${os}"
  done
  ls -l "${BASE_DIR}"
}

# cmd_verify_images：重新计算已下载的基础镜像的校验和，确认没有被改动。
cmd_verify_images() {
  local os final digest bad=0
  for os in ${ALL_OS}; do
    os_def "${os}"
    final="${BASE_DIR}/${OS_BASE}"
    if [ ! -f "${final}" ]; then
      echo "缺少  ${os}  ${final}"
      bad=1
      continue
    fi
    digest="$(file_digest "${OS_ALGO}" "${final}")"
    if [ "${digest}" = "${OS_DIGEST}" ]; then
      echo "一致  ${os}  ${OS_ALGO} ${digest}  $(stat -c '%U:%G %a' "${final}")"
    else
      echo "不符  ${os}  ${OS_ALGO} ${digest}（钉住的是 ${OS_DIGEST}）"
      bad=1
    fi
  done
  return "${bad}"
}

# ---------------------------------------------------------------------------
# net：建两个 libvirt 网络并设为自动启动
# ---------------------------------------------------------------------------

net_xml() {
  local name="$1" bridge="$2" prefix="$3" kind="$4"
  echo "<network>"
  echo "  <name>${name}</name>"
  if [ "${kind}" = nat ]; then
    echo "  <forward mode='nat'><nat><port start='1024' end='65535'/></nat></forward>"
  fi
  echo "  <bridge name='${bridge}' stp='on' delay='0'/>"
  if [ "${kind}" = nat ]; then
    echo "  <domain name='lab.internal' localOnly='yes'/>"
  else
    # 隔离网络不提供 DNS（dnsmasq 只做 DHCP），也就不会替虚拟机向外解析域名。
    echo "  <dns enable='no'/>"
  fi
  echo "  <ip address='${prefix}.1' netmask='255.255.255.0'>"
  echo "    <dhcp>"
  echo "      <range start='${prefix}.100' end='${prefix}.254'/>"
  echo "    </dhcp>"
  echo "  </ip>"
  echo "</network>"
}

ensure_net() {
  local name="$1" bridge="$2" prefix="$3" kind="$4" cur other xml
  if virsh net-info "${name}" >/dev/null 2>&1; then
    cur="$(virsh net-dumpxml "${name}" | sed -n "s/.*<ip address='\([0-9.]*\)'.*/\1/p" | head -n 1)"
    [ "${cur}" = "${prefix}.1" ] || die "已有网络 ${name} 的地址是 ${cur}，不是 ${prefix}.1：请人工检查"
    log "网络 ${name} 已存在（${prefix}.0/24）"
  else
    # 网段不能已被占用：服务器上没有这个网段的地址，也没有比默认路由更具体的路由覆盖它。
    if ip -4 -o addr show | awk '{ print $4 }' | grep -q "^${prefix}\."; then
      die "服务器上已有 ${prefix}.0/24 的地址，不能建 ${name}"
    fi
    other="$(ip -4 route show match "${prefix}.0/24" | grep -v '^default ' || true)"
    [ -z "${other}" ] || die "服务器上已有覆盖 ${prefix}.0/24 的路由：${other}"
    xml="$(mktemp)"
    net_xml "${name}" "${bridge}" "${prefix}" "${kind}" >"${xml}"
    virsh net-define "${xml}" >&2
    rm -f "${xml}"
  fi
  virsh net-autostart "${name}" >/dev/null
  if [ "$(net_active "${name}")" != yes ]; then
    virsh net-start "${name}" >&2
  fi
}

cmd_net() {
  need_cmds virsh ip
  ensure_net "${NAT_NET}" "${NAT_BRIDGE}" "${NAT_PREFIX}" nat
  ensure_net "${OFF_NET}" "${OFF_BRIDGE}" "${OFF_PREFIX}" offline
  virsh net-list --all
}

require_nets() {
  local n
  for n in "${NAT_NET}" "${OFF_NET}"; do
    [ "$(net_active "${n}")" = yes ] || die "网络 ${n} 不存在或没有启动：先运行 lab.sh net"
  done
}

# ---------------------------------------------------------------------------
# create
# ---------------------------------------------------------------------------

# alloc_ip <libvirt 网络> <前缀>：取 .10–.99 里没有被预留、没有记在 vm.env 里、也没有被租出的最小地址。
# 删掉的虚拟机的租约在 dnsmasq 里要到期（1 小时）才释放，期间 dnsmasq 不会把这个地址给别的 MAC，
# 所以跳过仍有租约的地址。
alloc_ip() {
  local net="$1" prefix="$2" used i
  used="$(virsh net-dumpxml "${net}" | grep -o "ip='${prefix}\.[0-9]*'" | sed "s/.*\.\([0-9]*\)'/\1/" || true)"
  used="${used} $(cat "${META_DIR}"/*/vm.env 2>/dev/null | sed -n "s/^IP=${prefix}\.//p" || true)"
  used="${used} $(virsh net-dhcp-leases "${net}" 2>/dev/null | awk -v p="${prefix}." '
    index($5, p) == 1 { ip = substr($5, length(p) + 1); sub(/\/.*/, "", ip); print ip }' || true)"
  for i in $(seq "${STATIC_FIRST}" "${STATIC_LAST}"); do
    if ! printf '%s\n' ${used} | grep -qx "${i}"; then
      echo "${prefix}.${i}"
      return 0
    fi
  done
  die "${net} 的静态地址（.${STATIC_FIRST}–.${STATIC_LAST}）已用完"
}

gen_mac() {
  od -An -N3 -tx1 /dev/urandom | awk '{ printf "52:54:00:%s:%s:%s\n", $1, $2, $3 }'
}

dhcp_host_xml() {
  printf "<host mac='%s' name='%s' ip='%s'/>" "$1" "$2" "$3"
}

net_update() {
  local net="$1" op="$2" xml="$3" flags="--config"
  if [ "$(net_active "${net}")" = yes ]; then
    flags="--live --config"
  fi
  # shellcheck disable=SC2086
  virsh net-update "${net}" "${op}" ip-dhcp-host "${xml}" ${flags} >/dev/null
}

# 软件源（只用于 matr-lab 网络上的虚拟机；离线虚拟机保持镜像自带的配置）。
# MATR_LAB_PKG_MIRROR=cn（默认）用国内镜像站，official 保持官方源。
pkg_mirror_yaml() {
  [ "${PKG_MIRROR}" = cn ] || return 0
  case "${OS_FAMILY}" in
    ubuntu)
      cat <<'EOF'
apt:
  preserve_sources_list: false
  primary:
    - arches: [default]
      uri: https://mirrors.tuna.tsinghua.edu.cn/ubuntu/
  security:
    - arches: [default]
      uri: https://mirrors.tuna.tsinghua.edu.cn/ubuntu/
EOF
      ;;
    debian)
      cat <<'EOF'
apt:
  preserve_sources_list: false
  primary:
    - arches: [default]
      uri: https://mirrors.tuna.tsinghua.edu.cn/debian/
  security:
    - arches: [default]
      uri: https://mirrors.tuna.tsinghua.edu.cn/debian-security/
EOF
      ;;
    rocky)
      # 清华没有 Rocky，用阿里云。原文件留作 *.repo.orig（dnf 只读 *.repo）。
      cat <<'EOF'
runcmd:
  - "sed -i.orig -e 's|^mirrorlist=|#mirrorlist=|' -e 's|^#baseurl=http://dl.rockylinux.org/$contentdir|baseurl=https://mirrors.aliyun.com/rockylinux|' /etc/yum.repos.d/rocky*.repo"
EOF
      ;;
  esac
}

# write_user_data <名> <网络 nat|offline> <公钥> <主机密钥前缀>
write_user_data() {
  local name="$1" net="$2" pubkey="$3" hk="$4"
  cat <<EOF
#cloud-config
# 由 hack/lab/remote.sh 生成。
hostname: ${name}
preserve_hostname: false
manage_etc_hosts: true
package_update: false
package_upgrade: false
disable_root: true
ssh_pwauth: false
# 主机密钥由服务器预先生成，lab.sh 据此核对虚拟机的身份（不用 StrictHostKeyChecking=no）。
# ssh_genkeytypes 不能为空（schema 要求），列出的类型已由 ssh_keys 提供时不会重新生成。
ssh_deletekeys: true
ssh_genkeytypes: [ed25519]
ssh_keys:
  ed25519_private: |
$(sed 's/^/    /' "${hk}")
  ed25519_public: $(cat "${hk}.pub")
users:
  - name: ${VM_USER}
    gecos: lab
    shell: /bin/bash
    lock_passwd: true
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    ssh_authorized_keys:
      - "${pubkey}"
write_files:
  - path: /etc/ssh/sshd_config.d/00-lab.conf
    owner: root:root
    permissions: "0644"
    content: |
      # 由实验室的 cloud-init 写入：只允许公钥登录，不允许 root 登录。
      PasswordAuthentication no
      KbdInteractiveAuthentication no
      PermitRootLogin no
EOF
  if [ "${net}" = nat ]; then
    pkg_mirror_yaml
  fi
}

# remove_vm_files <名>：删除域、DHCP 预留与文件。destroy 与创建失败时的回滚共用。
remove_vm_files() {
  local name="$1" envf net mac ip
  envf="$(vm_env "${name}")"
  if virsh dominfo "${name}" >/dev/null 2>&1; then
    if [ "$(dom_state "${name}")" != "shut off" ]; then
      virsh destroy "${name}" >/dev/null 2>&1 || true
    fi
    virsh undefine "${name}" --snapshots-metadata --nvram >/dev/null
  fi
  if [ -f "${envf}" ]; then
    net="$(env_get "${envf}" LIBVIRT_NET)"
    mac="$(env_get "${envf}" MAC)"
    ip="$(env_get "${envf}" IP)"
    if [ -n "${net}" ] && [ -n "${mac}" ] && virsh net-dumpxml "${net}" 2>/dev/null | grep -q "mac='${mac}'"; then
      net_update "${net}" delete "$(dhcp_host_xml "${mac}" "${name}" "${ip}")" || log "删除 ${net} 里 ${mac} 的 DHCP 预留失败"
    fi
  fi
  rm -f -- "${LAB_DIR}/${name}.qcow2" "${LAB_DIR}/${name}-seed.iso" "${NVRAM_DIR}/${name}_VARS.qcow2"
  rm -rf -- "${META_DIR:?}/${name:?}"
}

# scan_hostkey <IP> <超时秒数>：虚拟机出示的 ed25519 主机密钥（“ssh-ed25519 <base64>”）。
# ssh-keyscan 会在标准输出上另打一行以 # 开头的版本信息，要滤掉。
scan_hostkey() {
  ssh-keyscan -T "$2" -t ed25519 "$1" 2>/dev/null \
    | awk '$1 !~ /^#/ && $2 == "ssh-ed25519" { print $2 " " $3; exit }' || true
}

# wait_ready <名> <IP>：等虚拟机的 22 端口打开，并且出示的 ed25519 主机密钥就是预生成的那把。
wait_ready() {
  local name="$1" ip="$2" want got end
  want="$(awk '{ print $1 " " $2 }' "${META_DIR}/${name}/ssh_host_ed25519_key.pub")"
  end=$((SECONDS + READY_TIMEOUT))
  while [ "${SECONDS}" -lt "${end}" ]; do
    got="$(scan_hostkey "${ip}" 3)"
    if [ -n "${got}" ] && [ "${got}" = "${want}" ]; then
      log "${name}（${ip}）的 SSH 已就绪，主机密钥与预生成的一致"
      return 0
    fi
    sleep 5
  done
  die "${name}（${ip}）在 ${READY_TIMEOUT} 秒内没有就绪；用 virsh console ${name} 查看启动输出"
}

cmd_create() {
  [ "$#" -eq 7 ] || die "用法：create <名> <系统> <nat|offline> <vCPU> <内存 MiB> <磁盘 GiB> <公钥 base64>"
  local name="$1" os="$2" net="$3" cpus="$4" mem="$5" disk="$6" pub_b64="$7"
  local libnet prefix base vsize ip mac meta seed vdisk nvram pubkey hk

  need_cmds virsh virt-install qemu-img cloud-localds ssh-keygen ssh-keyscan flock base64 jq
  [ -f "${OVMF_CODE}" ] && [ -f "${OVMF_VARS}" ] || die "服务器上没有 ${OVMF_CODE} 或 ${OVMF_VARS}（ovmf 软件包）"
  check_name "${name}"
  os_def "${os}"
  libnet="$(net_name_of "${net}")"
  prefix="$(net_prefix_of "${net}")"
  valid_uint "${cpus}" && [ "${cpus}" -ge 1 ] && [ "${cpus}" -le 16 ] || die "vCPU 应在 1–16：${cpus}"
  valid_uint "${mem}" && [ "${mem}" -ge 1024 ] && [ "${mem}" -le 32768 ] || die "内存应在 1024–32768 MiB：${mem}"
  valid_uint "${disk}" && [ "${disk}" -ge 10 ] && [ "${disk}" -le 500 ] || die "磁盘应在 10–500 GiB：${disk}"
  pubkey="$(printf '%s' "${pub_b64}" | base64 -d 2>/dev/null | tr -d '\r\n' || true)"
  printf '%s' "${pubkey}" | grep -Eq '^(ssh-ed25519|ecdsa-sha2-nistp(256|384|521)|ssh-rsa) [A-Za-z0-9+/=]+( [A-Za-z0-9@._:+-]*)?$' \
    || die "公钥格式不对（只接受一行 OpenSSH 公钥，注释只含字母、数字与 @._:+-）"

  base="${BASE_DIR}/${OS_BASE}"
  [ -f "${base}" ] || die "没有 ${os} 的基础镜像 ${base}：先运行 lab.sh images"
  vsize="$(qemu-img info --output=json -f qcow2 "${base}" | jq -r '."virtual-size"')"
  [ $((disk * 1024 * 1024 * 1024)) -ge "${vsize}" ] || die "磁盘 ${disk} GiB 小于基础镜像的 ${vsize} 字节"

  require_nets
  take_lock
  if virsh dominfo "${name}" >/dev/null 2>&1; then
    die "libvirt 里已有域 ${name}"
  fi
  [ ! -e "${META_DIR}/${name}" ] || die "${META_DIR}/${name} 已存在"
  check_budget

  ip="$(alloc_ip "${libnet}" "${prefix}")"
  mac="$(gen_mac)"
  while virsh net-dumpxml "${libnet}" | grep -q "mac='${mac}'"; do
    mac="$(gen_mac)"
  done
  meta="${META_DIR}/${name}"
  seed="${LAB_DIR}/${name}-seed.iso"
  vdisk="${LAB_DIR}/${name}.qcow2"
  nvram="${NVRAM_DIR}/${name}_VARS.qcow2"
  hk="${meta}/ssh_host_ed25519_key"

  CREATE_NAME="${name}"
  install -d -m 0711 -o root -g root "${LAB_DIR}" "${META_DIR}"
  install -d -m 0700 -o root -g root "${meta}"
  {
    echo "NAME=${name}"
    echo "OS=${os}"
    echo "NET=${net}"
    echo "LIBVIRT_NET=${libnet}"
    echo "IP=${ip}"
    echo "MAC=${mac}"
    echo "CPUS=${cpus}"
    echo "MEMORY_MIB=${mem}"
    echo "DISK_GIB=${disk}"
    echo "BASE=${base}"
    echo "KERNEL_EXPECT=${OS_KERNEL}"
    echo "CREATED=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"${meta}/vm.env"

  ssh-keygen -q -t ed25519 -N '' -C "${name}" -f "${hk}"
  write_user_data "${name}" "${net}" "${pubkey}" "${hk}" >"${meta}/user-data"
  printf 'instance-id: %s-%s\nlocal-hostname: %s\n' "${name}" "$(date -u +%Y%m%d%H%M%S)" "${name}" >"${meta}/meta-data"
  chmod 0600 "${meta}/user-data" "${meta}/meta-data"
  cloud-localds "${seed}" "${meta}/user-data" "${meta}/meta-data"
  chmod 0600 "${seed}"

  # 后备文件方式：基础镜像只读，虚拟机的写入只落在自己的 qcow2 里。
  qemu-img create -q -f qcow2 -F qcow2 -b "${base}" "${vdisk}" "${disk}G"
  chmod 0600 "${vdisk}"
  # UEFI 变量存储用 qcow2：内部快照（含 --live）要求 pflash 也能打快照，raw 的不行；
  # libvirt 12 不会把 raw 模板转成 qcow2，所以这里自己转好，不再给 libvirt 模板。
  [ -d "${NVRAM_DIR}" ] || install -d -m 0755 "${NVRAM_DIR}"
  qemu-img convert -q -f raw -O qcow2 "${OVMF_VARS}" "${nvram}"
  chmod 0600 "${nvram}"

  net_update "${libnet}" add-last "$(dhcp_host_xml "${mac}" "${name}" "${ip}")"

  log "创建 ${name}：${OS_TITLE}，${cpus} vCPU，${mem} MiB，${disk} GiB，网络 ${libnet}，地址 ${ip}"
  virt-install \
    --name "${name}" \
    --osinfo "${OS_OSINFO}" \
    --vcpus "${cpus}" \
    --memory "${mem}" \
    --cpu host-passthrough \
    --boot "loader=${OVMF_CODE},loader.readonly=yes,loader.type=pflash,loader.secure=no,nvram=${nvram}" \
    --xml ./os/nvram/@format=qcow2 \
    --import \
    --disk "path=${vdisk},format=qcow2,bus=virtio,discard=unmap" \
    --disk "path=${seed},device=cdrom,bus=sata" \
    --network "network=${libnet},model=virtio,mac=${mac}" \
    --graphics none \
    --console pty,target_type=serial \
    --rng /dev/urandom \
    --metadata "title=lab ${os} ${net}" \
    --noautoconsole >&2
  CREATE_DONE=1
  # 地址与 MAC 已经落定，放开锁再等开机，别的 create 不必排队。
  exec 9>&-

  wait_ready "${name}" "${ip}"
  echo "${ip}"
}

# ---------------------------------------------------------------------------
# start / stop / destroy / list
# ---------------------------------------------------------------------------

cmd_start() {
  local name ip
  [ "$#" -ge 1 ] || die "用法：start <名>..."
  need_cmds virsh ssh-keyscan flock
  require_nets
  take_lock
  for name in "$@"; do
    require_vm "${name}"
    if [ "$(dom_state "${name}")" = running ]; then
      log "${name} 已在运行"
      continue
    fi
    check_budget
    virsh start "${name}" >&2
  done
  for name in "$@"; do
    ip="$(env_get "$(vm_env "${name}")" IP)"
    wait_ready "${name}" "${ip}"
  done
}

cmd_stop() {
  local force=0 name i state pending=""
  if [ "${1:-}" = --force ]; then
    force=1
    shift
  fi
  [ "$#" -ge 1 ] || die "用法：stop [--force] <名>..."
  for name in "$@"; do
    require_vm "${name}"
    if [ "$(dom_state "${name}")" = "shut off" ]; then
      log "${name} 已关机"
      continue
    fi
    virsh shutdown "${name}" >/dev/null
    pending="${pending} ${name}"
  done
  # 只等这次发出了关机请求的虚拟机；原本就关着的上面已经报过。
  for name in ${pending}; do
    for i in $(seq 1 60); do
      state="$(dom_state "${name}")"
      [ "${state}" = "shut off" ] && break
      sleep 3
    done
    if [ "$(dom_state "${name}")" != "shut off" ]; then
      if [ "${force}" = 1 ]; then
        log "${name} 180 秒内没有关机，强制断电"
        virsh destroy "${name}" >/dev/null
      else
        die "${name} 180 秒内没有关机；可用 stop --force 强制断电"
      fi
    fi
    log "${name} 已关机"
  done
}

cmd_destroy() {
  local name
  [ "$#" -ge 1 ] || die "用法：destroy <名>..."
  need_cmds virsh flock
  take_lock
  for name in "$@"; do
    require_vm "${name}"
    remove_vm_files "${name}"
    log "已删除 ${name}（域、快照、磁盘、种子盘与 DHCP 预留）"
  done
}

cmd_list() {
  local name envf state snaps
  # 表头按显示宽度手工对齐：LC_ALL=C 下 printf 按字节补空格，一个汉字占 3 字节、显示 2 列，用 %-Ns 会错位。
  # 列宽与下面每行的格式一致：20 11 8 9 4 7 5 12。
  echo '名称                 系统        网络     状态      vCPU 内存MiB 磁盘G 地址         快照'
  for name in $(lab_vms); do
    envf="$(vm_env "${name}")"
    state="$(dom_state "${name}")"
    snaps="$(virsh snapshot-list --name "${name}" 2>/dev/null | sed '/^$/d' | paste -sd, - || true)"
    printf '%-20s %-11s %-8s %-9s %4s %7s %5s %-12s %s\n' "${name}" "$(env_get "${envf}" OS)" \
      "$(env_get "${envf}" NET)" "${state:-未定义}" "$(env_get "${envf}" CPUS)" "$(env_get "${envf}" MEMORY_MIB)" \
      "$(env_get "${envf}" DISK_GIB)" "$(env_get "${envf}" IP)" "${snaps:--}"
  done
  echo "运行中 $(running_count) 台，上限 ${MAX_RUNNING} 台"
}

# ---------------------------------------------------------------------------
# snapshot / restore：libvirt 内部快照，存在虚拟机自己的 qcow2 里，不涉及基础镜像
# ---------------------------------------------------------------------------

# disk_specs <名>：普通磁盘打内部快照，光驱（种子盘）不打。
disk_specs() {
  virsh domblklist "$1" --details | awk '
    NR > 2 && NF >= 3 {
      if ($2 == "cdrom") printf "--diskspec %s,snapshot=no ", $3
      else printf "--diskspec %s,snapshot=internal ", $3
    }'
}

cmd_snapshot() {
  local live=0 name snap specs
  [ "$#" -ge 2 ] || die "用法：snapshot <名> <快照名> [--live]"
  name="$1"
  snap="$2"
  [ "${3:-}" = --live ] && live=1
  require_vm "${name}"
  valid_snap "${snap}" || die "快照名不合法：${snap}"
  if virsh snapshot-info "${name}" "${snap}" >/dev/null 2>&1; then
    die "${name} 已有快照 ${snap}"
  fi
  specs="$(disk_specs "${name}")"
  if [ "$(dom_state "${name}")" = "shut off" ]; then
    # shellcheck disable=SC2086
    virsh snapshot-create-as --domain "${name}" --name "${snap}" --atomic \
      --description "lab snapshot (shut off)" ${specs} >&2
  elif [ "${live}" = 1 ]; then
    # shellcheck disable=SC2086
    virsh snapshot-create-as --domain "${name}" --name "${snap}" --atomic \
      --description "lab snapshot (live, with memory)" --memspec snapshot=internal ${specs} >&2
  else
    die "${name} 正在运行：先 stop 再打快照（关机快照，恢复后从开机开始），或加 --live 打带内存状态的快照"
  fi
  virsh snapshot-list "${name}" >&2
}

cmd_restore() {
  local start=0 name snap ip
  [ "$#" -ge 2 ] || die "用法：restore <名> <快照名> [--start]"
  name="$1"
  snap="$2"
  [ "${3:-}" = --start ] && start=1
  require_vm "${name}"
  valid_snap "${snap}" || die "快照名不合法：${snap}"
  virsh snapshot-info "${name}" "${snap}" >/dev/null 2>&1 || die "${name} 没有快照 ${snap}"
  if [ "$(dom_state "${name}")" != "shut off" ]; then
    log "${name} 正在运行，先断电（恢复快照会丢弃当前状态）"
    virsh destroy "${name}" >/dev/null
  fi
  virsh snapshot-revert --domain "${name}" --snapshotname "${snap}" >&2
  log "${name} 已恢复到快照 ${snap}，当前状态：$(dom_state "${name}")"
  if [ "${start}" = 1 ] && [ "$(dom_state "${name}")" != running ]; then
    cmd_start "${name}"
  elif [ "$(dom_state "${name}")" = running ]; then
    ip="$(env_get "$(vm_env "${name}")" IP)"
    wait_ready "${name}" "${ip}"
  fi
}

# ---------------------------------------------------------------------------
# 供 lab.sh 的 ssh、ip、check 使用
# ---------------------------------------------------------------------------

cmd_ip() {
  require_vm "$1"
  env_get "$(vm_env "$1")" IP
}

# sshinfo <名>：一行 “<地址> <主机密钥类型> <主机密钥>”，lab.sh 据此写临时的 known_hosts。
cmd_sshinfo() {
  require_vm "$1"
  printf '%s %s\n' "$(env_get "$(vm_env "$1")" IP)" \
    "$(awk '{ print $1 " " $2 }' "${META_DIR}/$1/ssh_host_ed25519_key.pub")"
}

cmd_vminfo() {
  require_vm "$1"
  grep -E '^(NAME|OS|NET|LIBVIRT_NET|IP|KERNEL_EXPECT)=' "$(vm_env "$1")"
  echo "STATE=$(dom_state "$1" | tr ' ' '_')"
}

# probe <名>：从服务器本身经虚拟机所在的网络连它的 SSH，核对主机密钥（离线虚拟机的“服务器能访问”）。
cmd_probe() {
  local ip want got route
  require_vm "$1"
  ip="$(env_get "$(vm_env "$1")" IP)"
  want="$(awk '{ print $1 " " $2 }' "${META_DIR}/$1/ssh_host_ed25519_key.pub")"
  route="$(ip -4 route get "${ip}" | head -n 1)"
  echo "服务器到 ${ip} 的路由：${route}"
  got="$(scan_hostkey "${ip}" 5)"
  if [ -n "${got}" ] && [ "${got}" = "${want}" ]; then
    echo "通过  服务器直接连到 ${ip}:22，出示的主机密钥与预生成的一致"
  else
    echo "失败  服务器连不上 ${ip}:22，或主机密钥不一致（得到：${got:-无}）"
    return 1
  fi
}

main() {
  # 脚本经标准输入传来：先把标准输入换掉，子命令里的程序就读不到脚本剩下的部分。
  exec </dev/null
  [ "$(id -u)" = 0 ] || die "remote.sh 要以 root 运行（lab.sh 用 sudo -n 调用）"
  case "${MAX_RUNNING}" in '' | *[!0-9]*) die "MATR_LAB_MAX_RUNNING 不是数字：${MAX_RUNNING}" ;; esac
  case "${PKG_MIRROR}" in cn | official) ;; *) die "MATR_LAB_PKG_MIRROR 只能是 cn 或 official" ;; esac
  case "${IMAGE_MIRROR}" in cn | official) ;; *) die "MATR_LAB_IMAGE_MIRROR 只能是 cn 或 official" ;; esac
  [ "$#" -ge 1 ] || die "缺少子命令"
  local cmd="$1"
  shift
  case "${cmd}" in
    images) cmd_images "$@" ;;
    verify-images) cmd_verify_images ;;
    net) cmd_net ;;
    create) cmd_create "$@" ;;
    start) cmd_start "$@" ;;
    stop) cmd_stop "$@" ;;
    destroy) cmd_destroy "$@" ;;
    list) cmd_list ;;
    snapshot) cmd_snapshot "$@" ;;
    restore) cmd_restore "$@" ;;
    ip) cmd_ip "$@" ;;
    sshinfo) cmd_sshinfo "$@" ;;
    vminfo) cmd_vminfo "$@" ;;
    probe) cmd_probe "$@" ;;
    *) die "不认识的子命令：${cmd}" ;;
  esac
}

main "$@"
