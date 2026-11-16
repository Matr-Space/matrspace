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

# 在实验室虚拟机里以 matr 运行的检查。由 hack/lab/lab.sh check 经 ssh 传入，不单独使用：
#
#   bash -s -- <nat|offline> <预期内核> <预期主机名>
#
# 每项输出一行“通过 / 失败 / 信息  说明”，有失败时退出码为 1。
# - 宿主要求按总体设计 7.1：cgroup v2、内核 >= 5.13。
# - nat：要能经服务器上外网，包管理器能从配置的软件源刷新元数据。
# - offline：没有默认路由、解析不了外部域名、连不上外网地址；再临时加一条经服务器的默认路由，
#   确认服务器也不转发（检查完立即删除这条路由）。

set -u

net="${1:?}"
want_kernel="${2:?}"
want_host="${3:?}"
# 外网探测用的地址：阿里云公共 DNS 的 TCP 53 端口（只建连接，不发数据）。
probe_ip=223.5.5.5
probe_port=53
fail=0
# 包管理器的输出先写到临时文件，失败时取最后几行；退出时删掉，不在虚拟机里留东西。
pkg_log="$(mktemp)"
trap 'rm -f "${pkg_log}"' EXIT

pass() {
  printf '通过  %s\n' "$*"
}

flunk() {
  printf '失败  %s\n' "$*"
  fail=1
}

note() {
  printf '信息  %s\n' "$*"
}

tcp_ok() {
  timeout 6 bash -c "</dev/tcp/$1/$2" 2>/dev/null
}

# shellcheck disable=SC1091
. /etc/os-release
note "系统 ${PRETTY_NAME}"

h="$(hostname)"
if [ "${h}" = "${want_host}" ]; then
  pass "主机名 ${h}"
else
  flunk "主机名是 ${h}，预期 ${want_host}"
fi

k="$(uname -r)"
if [ "${k}" = "${want_kernel}" ]; then
  pass "内核 ${k}（与镜像自带的一致）"
else
  flunk "内核是 ${k}，预期 ${want_kernel}"
fi
kmaj="${k%%.*}"
kmin="${k#*.}"
kmin="${kmin%%.*}"
if [ "${kmaj}" -gt 5 ] || { [ "${kmaj}" -eq 5 ] && [ "${kmin}" -ge 13 ]; }; then
  pass "内核 ${kmaj}.${kmin} >= 5.13"
else
  flunk "内核 ${kmaj}.${kmin} 低于 5.13"
fi

fs="$(stat -fc %T /sys/fs/cgroup)"
v1="$(awk '$3 == "cgroup" { n++ } END { print n + 0 }' /proc/mounts)"
if [ "${fs}" = cgroup2fs ] && [ "${v1}" = 0 ]; then
  pass "cgroup v2（/sys/fs/cgroup 为 cgroup2fs，没有 v1 层级；控制器：$(cat /sys/fs/cgroup/cgroup.controllers)）"
else
  flunk "cgroup 不是纯 v2（/sys/fs/cgroup 为 ${fs}，v1 挂载 ${v1} 个）"
fi

if sudo -n true 2>/dev/null; then
  pass "免密码 sudo（sudo -n id -un = $(sudo -n id -un)）"
else
  flunk "sudo -n 失败"
fi

pa="$(sudo -n sshd -T 2>/dev/null | awk '$1 == "passwordauthentication" { print $2 }')"
kb="$(sudo -n sshd -T 2>/dev/null | awk '$1 == "kbdinteractiveauthentication" { print $2 }')"
if [ "${pa}" = no ] && [ "${kb}" = no ]; then
  pass "sshd 禁止密码登录（passwordauthentication no，kbdinteractiveauthentication no）"
else
  flunk "sshd 没有禁止密码登录（passwordauthentication ${pa:-?}，kbdinteractiveauthentication ${kb:-?}）"
fi
pw="$(sudo -n getent shadow "$(id -un)" | cut -d: -f2)"
case "${pw}" in
  '!'* | '*'*) pass "账户 $(id -un) 没有可用的密码（shadow 里为 ${pw:0:1}）" ;;
  *) flunk "账户 $(id -un) 有可用的密码" ;;
esac
keys="$(wc -l <"${HOME}/.ssh/authorized_keys" | tr -d ' ')"
note "authorized_keys 里 ${keys} 把公钥：$(awk '{ print $1 " " $3 }' "${HOME}/.ssh/authorized_keys" | paste -sd, -)"

st="$(cloud-init status 2>/dev/null | awk '$1 == "status:" { print $2 }')"
if [ "${st}" = done ]; then
  pass "cloud-init 已完成"
else
  flunk "cloud-init 状态为 ${st:-未知}"
fi

addr="$(ip -4 -o addr show scope global | awk '{ print $2 " " $4; exit }')"
gw="$(ip -4 route show default | awk '{ print $3; exit }')"
note "网卡与地址 ${addr}"

case "${net}" in
  nat)
    if [ -n "${gw}" ]; then
      pass "默认路由经 ${gw}"
    else
      flunk "没有默认路由"
    fi
    if tcp_ok "${probe_ip}" "${probe_port}"; then
      pass "能直连外网地址 ${probe_ip}:${probe_port}"
    else
      flunk "连不上外网地址 ${probe_ip}:${probe_port}"
    fi
    if getent hosts mirrors.aliyun.com >/dev/null; then
      pass "能解析外部域名（mirrors.aliyun.com）"
    else
      flunk "解析不了外部域名 mirrors.aliyun.com"
    fi
    if command -v apt-get >/dev/null 2>&1; then
      # Debian 的云镜像用 mirror+file:// 指向 /etc/apt/mirrors/*.list，展开成实际的地址。
      srcs=""
      for u in $(grep -rhE '^(URIs:|deb )' /etc/apt/sources.list /etc/apt/sources.list.d/ 2>/dev/null | awk '{ print $2 }' | sort -u); do
        case "${u}" in
          mirror+file://*) srcs="${srcs} $(grep -v '^#' "${u#mirror+file://}" | paste -sd' ' -)" ;;
          *) srcs="${srcs} ${u}" ;;
        esac
      done
      note "apt 软件源：${srcs# }"
      if sudo -n apt-get update -q --error-on=any >"${pkg_log}" 2>&1; then
        pass "apt-get update 成功（$(grep -c '^\(Get\|Hit\):' "${pkg_log}") 个索引）"
      else
        flunk "apt-get update 失败：$(tail -n 3 "${pkg_log}" | paste -sd' ' -)"
      fi
    elif command -v dnf >/dev/null 2>&1; then
      note "dnf 软件源：$(grep -h '^baseurl=' /etc/yum.repos.d/*.repo | sed 's/^baseurl=//' | awk -F/ '{ print $1 "//" $3 "/" $4 }' | sort -u | paste -sd' ' -)"
      if sudo -n dnf -q makecache --refresh >"${pkg_log}" 2>&1; then
        pass "dnf makecache 成功（启用的仓库：$(dnf -q repolist --enabled 2>/dev/null | awk 'NR > 1 { print $1 }' | paste -sd, -)）"
      else
        flunk "dnf makecache 失败：$(tail -n 3 "${pkg_log}" | paste -sd' ' -)"
      fi
    fi
    ;;
  offline)
    if [ -z "${gw}" ]; then
      pass "没有默认路由（DHCP 没有下发网关）"
    else
      flunk "有默认路由，经 ${gw}"
    fi
    if getent hosts mirrors.aliyun.com >/dev/null 2>&1; then
      flunk "能解析外部域名 mirrors.aliyun.com"
    else
      pass "解析不了外部域名（mirrors.aliyun.com）"
    fi
    if tcp_ok "${probe_ip}" "${probe_port}"; then
      flunk "能连上外网地址 ${probe_ip}:${probe_port}"
    else
      pass "连不上外网地址 ${probe_ip}:${probe_port}"
    fi
    # 服务器在隔离网络上的地址固定为 <网段>.1。
    myip="${addr#* }"
    myip="${myip%/*}"
    hostgw="${myip%.*}.1"
    if sudo -n ip route add default via "${hostgw}" 2>/dev/null; then
      if tcp_ok "${probe_ip}" "${probe_port}"; then
        flunk "临时加上经 ${hostgw} 的默认路由后能连上 ${probe_ip}:${probe_port}：服务器在转发"
      else
        pass "临时加上经 ${hostgw} 的默认路由后仍连不上 ${probe_ip}:${probe_port}：服务器不转发"
      fi
      sudo -n ip route del default via "${hostgw}"
    else
      flunk "临时加默认路由失败"
    fi
    if [ -z "$(ip -4 route show default)" ]; then
      pass "临时路由已删除"
    else
      flunk "临时路由没有删掉"
    fi
    ;;
esac

exit "${fail}"
