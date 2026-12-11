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

# MatrSpace 一键部署（离线包自带，全程不联网）。
#
# 全新主机（默认）：预检 → 主机准备 → containerd → 导入镜像 → kubeadm 单节点 Kubernetes → Cilium（替代 kube-proxy）
#   → MatrSpace 内核（CRD、入口证书、chart）→ 管理员账号 → 自检。
# 已有集群（--kubeconfig）：只装 MatrSpace 内核，要求 Kubernetes ≥ 1.36，镜像需事先可拉取（见 images push）。
#
# 设计依据：总体设计 4.6（hub 引导）、7.1、7.2、7.5；v0.3.0-alpha.1 的取舍见 docs/validations/decisions-2026-12-10.md。

set -o errexit
set -o nounset
set -o pipefail
umask 022

BUNDLE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
VERSION="$(cat "${BUNDLE_DIR}/VERSION" 2>/dev/null || echo unknown)"
# shellcheck source=/dev/null
. "${BUNDLE_DIR}/versions.env"

STATE_DIR=/etc/matrspace
LOG_FILE=/var/log/matrspace-install.log
IMAGE_REGISTRY=registry.matrspace.invalid/matrspace
KERNEL_NS=matr-platform

ADVERTISE_ADDRESS=""
EXTERNAL_URL=""
EXTRA_SANS=""
NODE_PORT=30443
ADMIN_USER=admin
ADMIN_PASSWORD_FILE=""
POD_CIDR=10.244.0.0/16
SERVICE_CIDR=10.96.0.0/12
NODE_NAME=""
KUBECONFIG_PATH=""
REGISTRY=""
ASSUME_YES=0
ALLOW_UNSUPPORTED_OS=0
SKIP_VERIFY=0
MODE=host

usage() {
  cat <<EOF
MatrSpace ${VERSION} 一键部署

用法：
  sudo ./install.sh [参数]                       在这台全新的 x86_64 主机上装出单节点 hub（含 Kubernetes）
  ./install.sh --kubeconfig <文件> [参数]         装到已有的 Kubernetes（≥ 1.36）上
  ./install.sh images push --registry <仓库>     把 MatrSpace 镜像推到你的仓库（需要 docker、podman 或 nerdctl）

参数：
  --advertise-address <IP>       本机对外的地址（默认取默认路由所在网卡的地址，没有默认路由时取第一个全局地址）
  --external-url <URL>           控制台与 API 的入口地址（默认 https://<地址>:<节点端口>）
  --extra-sans <名,...>          入口证书额外的主机名或 IP，逗号分隔
  --node-port <端口>             入口的 NodePort，30000–32767（默认 30443）
  --node-name <名>               Kubernetes 节点名（默认取主机名的第一段并转小写）
  --admin-password-file <文件>   管理员 admin 的初始口令（第一行；至少 10 个字符）。不给时随机生成
  --pod-cidr <CIDR>              Pod 网段（默认 ${POD_CIDR}）
  --service-cidr <CIDR>          Service 网段（默认 ${SERVICE_CIDR}）
  --kubeconfig <文件>            已有集群模式：用这个 kubeconfig，跳过装 Kubernetes
  --registry <仓库>              已有集群模式：镜像所在的仓库前缀（默认 ${IMAGE_REGISTRY}，即镜像已在各节点上）
  --allow-unsupported-os         矩阵外的系统降为尽力支持（总体设计 7.2），不放宽内核与 cgroup 的要求
  --skip-verify                  装完不跑端到端自检
  -y, --yes                      不询问，直接执行
  -h, --help                     显示本帮助

日志：${LOG_FILE}（已有集群模式写在当前目录的 matrspace-install.log）
EOF
}

# ---------------------------------------------------------------- 输出与通用函数

if [ -t 1 ]; then BOLD=$'\e[1m' RED=$'\e[31m' GREEN=$'\e[32m' YELLOW=$'\e[33m' RESET=$'\e[0m'; else BOLD="" RED="" GREEN="" YELLOW="" RESET=""; fi
STEP=0
STEPS=10
step() { STEP=$((STEP + 1)); printf '\n%s[%d/%d] %s%s\n' "${BOLD}" "${STEP}" "${STEPS}" "$*" "${RESET}"; }
info() { printf '  %s\n' "$*"; }
warn() { printf '  %s警告：%s%s\n' "${YELLOW}" "$*" "${RESET}"; }
die() { printf '\n%s错误：%s%s\n' "${RED}" "$*" "${RESET}" >&2; printf '详细日志：%s\n' "${LOG_FILE}" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
run() { "$@" >>"${LOG_FILE}" 2>&1 || die "命令失败：$*"; }

# version_ge a b：a ≥ b（只比数字段）。
version_ge() {
  local IFS=.
  # shellcheck disable=SC2206
  local a=($1) b=($2)
  for i in 0 1 2; do
    local x="${a[$i]:-0}" y="${b[$i]:-0}"
    x="${x//[^0-9]/}"; y="${y//[^0-9]/}"
    [ "${x:-0}" -gt "${y:-0}" ] && return 0
    [ "${x:-0}" -lt "${y:-0}" ] && return 1
  done
  return 0
}

retry() { # retry <次数> <间隔秒> <命令...>
  local n="$1" d="$2" i
  shift 2
  for i in $(seq 1 "${n}"); do
    if "$@" >>"${LOG_FILE}" 2>&1; then return 0; fi
    sleep "${d}"
  done
  return 1
}

random_password() { head -c 24 /dev/urandom | base64 | tr -d '/+=\n' | head -c 20; }

# ---------------------------------------------------------------- 参数

if [ "${1:-}" = images ]; then
  shift
  [ "${1:-}" = push ] || { echo "用法：./install.sh images push --registry <仓库>" >&2; exit 2; }
  shift
  MODE=push
fi
while [ $# -gt 0 ]; do
  case "$1" in
    --advertise-address) ADVERTISE_ADDRESS="$2"; shift 2 ;;
    --external-url) EXTERNAL_URL="${2%/}"; shift 2 ;;
    --extra-sans) EXTRA_SANS="$2"; shift 2 ;;
    --node-port) NODE_PORT="$2"; shift 2 ;;
    --node-name) NODE_NAME="$2"; shift 2 ;;
    --admin-password-file) ADMIN_PASSWORD_FILE="$2"; shift 2 ;;
    --pod-cidr) POD_CIDR="$2"; shift 2 ;;
    --service-cidr) SERVICE_CIDR="$2"; shift 2 ;;
    --kubeconfig) KUBECONFIG_PATH="$2"; MODE=existing; shift 2 ;;
    --registry) REGISTRY="${2%/}"; shift 2 ;;
    --allow-unsupported-os) ALLOW_UNSUPPORTED_OS=1; shift ;;
    --skip-verify) SKIP_VERIFY=1; shift ;;
    -y | --yes) ASSUME_YES=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *) echo "未知参数：$1（--help 查看用法）" >&2; exit 2 ;;
  esac
done
case "${NODE_PORT}" in
  '' | *[!0-9]*) echo "--node-port 必须是数字" >&2; exit 2 ;;
esac
if [ "${NODE_PORT}" -lt 30000 ] || [ "${NODE_PORT}" -gt 32767 ]; then
  echo "--node-port 必须在 30000–32767 之间" >&2
  exit 2
fi

# ---------------------------------------------------------------- 镜像推送（images push）

push_images() {
  [ -n "${REGISTRY}" ] || { echo "需要 --registry <仓库>，例如 harbor.example.com/matrspace" >&2; exit 2; }
  local tool=""
  for t in docker podman nerdctl; do have "${t}" && { tool="${t}"; break; }; done
  [ -n "${tool}" ] || { echo "需要 docker、podman 或 nerdctl 之一" >&2; exit 1; }
  echo "用 ${tool} 导入 images/matrspace.tar"
  "${tool}" load -i "${BUNDLE_DIR}/images/matrspace.tar"
  for b in matr-apiserver matr-controller-manager matr-agent; do
    local src="${IMAGE_REGISTRY}/${b}:${VERSION}" dst="${REGISTRY}/${b}:${VERSION}"
    "${tool}" tag "${src}" "${dst}"
    "${tool}" push "${dst}"
  done
  echo "已推送。安装时加 --registry ${REGISTRY}"
}

# ---------------------------------------------------------------- 预检（全新主机）

detect_address() {
  local a
  a="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i=1;i<NF;i++) if ($i=="src") {print $(i+1); exit}}')"
  if [ -z "${a}" ]; then
    a="$(ip -4 -o addr show scope global 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1)"
  fi
  echo "${a}"
}

iface_of() { ip -4 -o addr show 2>/dev/null | awk -v ip="$1" '{split($4,a,"/"); if (a[1]==ip) {print $2; exit}}'; }

port_in_use() { ss -Hltn "sport = :$1" 2>/dev/null | grep -q .; }

preflight_host() {
  local errors=0
  fail() { printf '  %s✗ %s%s\n' "${RED}" "$*" "${RESET}"; errors=$((errors + 1)); }
  pass() { printf '  %s✓%s %s\n' "${GREEN}" "${RESET}" "$*"; }

  [ "$(id -u)" = 0 ] && pass "以 root 运行" || fail "需要 root：sudo ./install.sh"
  [ "$(uname -m)" = x86_64 ] && pass "架构 x86_64" || fail "只支持 x86_64，本机是 $(uname -m)"

  # 一级系统（总体设计 7.2）。
  local os_ok=0 os_name="unknown" os_id=""
  if [ -r /etc/os-release ]; then
    # 在子 shell 里读：os-release 定义的 VERSION 等变量不能覆盖本脚本的变量。
    # shellcheck source=/dev/null
    os_name="$(. /etc/os-release && echo "${PRETTY_NAME:-${ID:-?}}")"
    # shellcheck source=/dev/null
    os_id="$(. /etc/os-release && echo "${ID:-}:${VERSION_ID:-}")"
    case "${os_id}" in
      ubuntu:24.04 | debian:13 | rocky:9.* | almalinux:9.* | rocky:9 | almalinux:9) os_ok=1 ;;
    esac
  fi
  if [ "${os_ok}" = 1 ]; then
    case "${os_id}" in
      almalinux:*) pass "操作系统 ${os_name}（一级；本版没有在 AlmaLinux 上实测）" ;;
      *) pass "操作系统 ${os_name}（一级）" ;;
    esac
  elif [ "${ALLOW_UNSUPPORTED_OS}" = 1 ]; then
    warn "操作系统 ${os_name} 不在支持矩阵里，按 --allow-unsupported-os 尽力支持"
  else
    fail "操作系统 ${os_name} 不在支持矩阵里（Ubuntu 24.04、Rocky 9、Alma 9、Debian 13）；可加 --allow-unsupported-os"
  fi

  local kver
  kver="$(uname -r | cut -d- -f1)"
  version_ge "${kver}" 5.10 && pass "内核 $(uname -r)（≥ 5.10）" || fail "内核 $(uname -r) 低于 5.10（总体设计 7.1）"
  [ "$(stat -fc %T /sys/fs/cgroup 2>/dev/null)" = cgroup2fs ] && pass "cgroup v2" || fail "需要 cgroup v2（总体设计 7.1）"

  local cpus mem_kb disk_kb
  cpus="$(nproc)"
  [ "${cpus}" -ge 2 ] && pass "CPU ${cpus} 核" || fail "至少 2 核 CPU，本机 ${cpus}"
  mem_kb="$(awk '/MemTotal/ {print $2}' /proc/meminfo)"
  [ "${mem_kb}" -ge 3500000 ] && pass "内存 $((mem_kb / 1024)) MiB" || fail "至少 4 GiB 内存，本机 $((mem_kb / 1024)) MiB"
  mkdir -p /var/lib
  disk_kb="$(df -Pk /var/lib | awk 'NR==2 {print $4}')"
  [ "${disk_kb}" -ge 15000000 ] && pass "/var/lib 可用 $((disk_kb / 1024 / 1024)) GiB" ||
    fail "/var/lib 至少要 15 GiB 可用空间，现有 $((disk_kb / 1024 / 1024)) GiB"

  local t missing=""
  for t in systemctl mount nsenter ip modprobe sysctl tar ss awk base64 sha256sum curl; do have "${t}" || missing="${missing} ${t}"; done
  [ -z "${missing}" ] && pass "系统工具齐全" || fail "缺少系统工具：${missing}"

  if [ -z "${ADVERTISE_ADDRESS}" ]; then ADVERTISE_ADDRESS="$(detect_address)"; fi
  if [ -n "${ADVERTISE_ADDRESS}" ] && [ -n "$(iface_of "${ADVERTISE_ADDRESS}")" ]; then
    pass "对外地址 ${ADVERTISE_ADDRESS}（网卡 $(iface_of "${ADVERTISE_ADDRESS}")）"
  else
    fail "找不到本机地址 ${ADVERTISE_ADDRESS:-（未检测到）}；用 --advertise-address 指定本机网卡上的 IPv4 地址"
  fi

  if [ -z "${NODE_NAME}" ]; then NODE_NAME="$(hostname | tr '[:upper:]' '[:lower:]' | cut -d. -f1)"; fi
  if printf '%s' "${NODE_NAME}" | grep -Eq '^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$'; then
    pass "节点名 ${NODE_NAME}"
  else
    fail "节点名 ${NODE_NAME} 不合法；用 --node-name 指定（小写字母、数字、-）"
  fi

  if [ -f "${STATE_DIR}/install.env" ] && grep -q '^INSTALL_STATE=complete$' "${STATE_DIR}/install.env"; then
    pass "发现本工具之前的安装，只更新 MatrSpace 部分"
    REINSTALL=1
  elif [ -f "${STATE_DIR}/install.env" ]; then
    fail "上一次安装没有完成（${STATE_DIR}/install.env）；先运行 sudo ./uninstall.sh --yes 清理，再重新安装"
    REINSTALL=0
  else
    REINSTALL=0
    if [ -e /etc/kubernetes/admin.conf ] || [ -n "$(ls -A /etc/kubernetes/manifests 2>/dev/null || true)" ]; then
      fail "这台主机上已有 Kubernetes（/etc/kubernetes）；请换一台全新主机，或用 --kubeconfig 装到已有集群"
    fi
    for t in docker containerd crio kubelet k3s rke2-server; do
      if systemctl is-active --quiet "${t}" 2>/dev/null; then
        fail "服务 ${t} 正在运行，会与本工具装的容器运行时或 Kubernetes 冲突"
      fi
    done
    local p busy=""
    for p in 6443 2379 2380 10250 10257 10259 "${NODE_PORT}"; do port_in_use "${p}" && busy="${busy} ${p}"; done
    [ -z "${busy}" ] && pass "端口空闲（6443、2379–2380、10250、10257、10259、${NODE_PORT}）" || fail "端口被占用：${busy}"
  fi

  if [ "${errors}" -gt 0 ]; then
    die "预检有 ${errors} 项不通过（见上），没有改动这台主机"
  fi
}

# ---------------------------------------------------------------- 主机准备与 Kubernetes

prepare_host() {
  cat >/etc/modules-load.d/matrspace.conf <<'EOF'
overlay
br_netfilter
EOF
  run modprobe overlay
  run modprobe br_netfilter
  cat >/etc/sysctl.d/90-matrspace.conf <<'EOF'
net.ipv4.ip_forward = 1
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1
fs.inotify.max_user_instances = 8192
fs.inotify.max_user_watches = 524288
EOF
  run sysctl --system
  if [ -n "$(swapon --show 2>/dev/null || true)" ]; then
    info "关闭 swap（kubelet 要求），并在 /etc/fstab 里注释掉 swap 行"
    run swapoff -a
    sed -ri.matrspace.bak 's/^([^#].*[[:space:]]swap[[:space:]].*)$/# \1/' /etc/fstab
  fi
  if have getenforce && [ "$(getenforce)" = Enforcing ]; then
    info "SELinux 改为 permissive（v0.3.0-alpha.1 的已知限制）"
    run setenforce 0
    sed -ri 's/^SELINUX=enforcing/SELINUX=permissive/' /etc/selinux/config
  fi
  if systemctl is-active --quiet firewalld 2>/dev/null; then
    info "停用 firewalld（Cilium 自己管理数据面规则；需要主机防火墙时放通 6443 与 ${NODE_PORT}）"
    run systemctl disable --now firewalld
  fi
  if ! getent hosts "${NODE_NAME}" >/dev/null 2>&1; then
    info "把 ${NODE_NAME} 写进 /etc/hosts"
    printf '%s %s # matrspace\n' "${ADVERTISE_ADDRESS}" "${NODE_NAME}" >>/etc/hosts
  fi
}

install_runtime() {
  run tar -xzf "${BUNDLE_DIR}/k8s/containerd.tar.gz" -C /usr/local
  run install -m 0755 "${BUNDLE_DIR}/k8s/runc" /usr/local/sbin/runc
  mkdir -p /opt/cni/bin /etc/cni/net.d /etc/containerd
  run tar -xzf "${BUNDLE_DIR}/k8s/cni-plugins.tgz" -C /opt/cni/bin
  run tar -xzf "${BUNDLE_DIR}/k8s/crictl.tar.gz" -C /usr/local/bin
  for b in kubeadm kubelet kubectl; do run install -m 0755 "${BUNDLE_DIR}/k8s/${b}" "/usr/local/bin/${b}"; done
  run install -m 0755 "${BUNDLE_DIR}/bin/helm" /usr/local/bin/helm
  run install -m 0755 "${BUNDLE_DIR}/bin/matrctl" /usr/local/bin/matrctl
  run install -m 0644 "${BUNDLE_DIR}/systemd/containerd.service" /etc/systemd/system/containerd.service
  run install -m 0644 "${BUNDLE_DIR}/systemd/kubelet.service" /etc/systemd/system/kubelet.service
  mkdir -p /etc/systemd/system/kubelet.service.d
  run install -m 0644 "${BUNDLE_DIR}/systemd/10-kubeadm.conf" /etc/systemd/system/kubelet.service.d/10-kubeadm.conf

  /usr/local/bin/containerd config default >/etc/containerd/config.toml
  # systemd cgroup 驱动与 kubelet 一致；pause 镜像钉到离线包里的版本。
  sed -i "s#SystemdCgroup = false#SystemdCgroup = true#; s#sandbox = '[^']*'#sandbox = '${PAUSE_IMAGE}'#" /etc/containerd/config.toml
  if ! grep -q 'SystemdCgroup = true' /etc/containerd/config.toml; then
    sed -i "/\[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options\]/a\            SystemdCgroup = true" /etc/containerd/config.toml
  fi
  cat >/etc/crictl.yaml <<'EOF'
runtime-endpoint: unix:///run/containerd/containerd.sock
image-endpoint: unix:///run/containerd/containerd.sock
timeout: 30
EOF
  run systemctl daemon-reload
  run systemctl enable --now containerd
  retry 30 1 /usr/local/bin/ctr version || die "containerd 没有起来（journalctl -u containerd）"
  run systemctl enable kubelet
}

import_images() {
  local f
  for f in kubernetes cilium matrspace; do
    info "导入 images/${f}.tar"
    run /usr/local/bin/ctr -n k8s.io images import --platform linux/amd64 "${BUNDLE_DIR}/images/${f}.tar"
  done
  local ref missing=""
  while read -r ref; do
    [ -n "${ref}" ] || continue
    /usr/local/bin/ctr -n k8s.io images ls -q "name==${ref}" | grep -q . || missing="${missing} ${ref}"
  done <"${BUNDLE_DIR}/images/images.txt"
  [ -z "${missing}" ] || die "镜像导入后缺少：${missing}"
}

kubeadm_init() {
  mkdir -p "${STATE_DIR}"
  cat >"${STATE_DIR}/kubeadm.yaml" <<EOF
apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
localAPIEndpoint:
  advertiseAddress: ${ADVERTISE_ADDRESS}
  bindPort: 6443
nodeRegistration:
  name: ${NODE_NAME}
  criSocket: unix:///run/containerd/containerd.sock
  imagePullPolicy: Never
  kubeletExtraArgs:
    - name: node-ip
      value: ${ADVERTISE_ADDRESS}
skipPhases:
  - addon/kube-proxy
---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
kubernetesVersion: ${KUBERNETES_VERSION}
controlPlaneEndpoint: ${ADVERTISE_ADDRESS}:6443
imageRepository: registry.k8s.io
networking:
  podSubnet: ${POD_CIDR}
  serviceSubnet: ${SERVICE_CIDR}
apiServer:
  certSANs:
    - ${ADVERTISE_ADDRESS}
    - ${NODE_NAME}
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
cgroupDriver: systemd
EOF
  # 宿主依赖不含 conntrack、socat、nft 等（决定 T-2）：kubeadm 对它们的检查只告警。
  if ! /usr/local/bin/kubeadm init --config "${STATE_DIR}/kubeadm.yaml" \
    --ignore-preflight-errors=FileExisting-conntrack,FileExisting-socat,FileExisting-ethtool,FileExisting-tc,FileExisting-ebtables,FileExisting-iptables \
    >>"${LOG_FILE}" 2>&1; then
    die "kubeadm init 失败（日志里有 kubeadm 的输出）；重试前先运行 sudo ./uninstall.sh --yes 清理"
  fi
  mkdir -p /root/.kube
  install -m 0600 /etc/kubernetes/admin.conf /root/.kube/config
}

install_cilium() {
  local iface
  iface="$(iface_of "${ADVERTISE_ADDRESS}")"
  run helm upgrade --install cilium "${BUNDLE_DIR}/charts/cilium.tgz" -n kube-system \
    -f "${BUNDLE_DIR}/manifests/cilium-values.yaml" \
    --set k8sServiceHost="${ADVERTISE_ADDRESS}" --set k8sServicePort=6443 \
    --set "devices={${iface}}" --wait --timeout 10m
  retry 120 5 kubectl wait --for=condition=Ready "node/${NODE_NAME}" --timeout=5s || die "节点没有就绪（kubectl describe node ${NODE_NAME}）"
  kubectl taint nodes "${NODE_NAME}" node-role.kubernetes.io/control-plane- >>"${LOG_FILE}" 2>&1 || true
  fix_offline_dns
  retry 60 5 kubectl -n kube-system rollout status deploy/coredns --timeout=5s || die "CoreDNS 没有就绪"
}

# fix_offline_dns：断网主机常常没有任何上游 DNS（kubelet 用的 resolv.conf 里没有 nameserver），CoreDNS 的 forward
# 插件这时启动即退出（plugin/forward: no nameservers found）。去掉 forward 段，只解析集群内的名字。
fix_offline_dns() {
  local rc corefile
  rc="$(awk '$1 == "resolvConf:" {print $2}' /var/lib/kubelet/config.yaml 2>/dev/null)"
  rc="${rc:-/etc/resolv.conf}"
  if grep -Eq '^[[:space:]]*nameserver[[:space:]]+[0-9a-fA-F:.]+' "${rc}" 2>/dev/null; then
    return
  fi
  info "主机没有上游 DNS（${rc} 里没有 nameserver），CoreDNS 只解析集群内的名字"
  corefile="${STATE_DIR}/Corefile"
  kubectl -n kube-system get configmap coredns -o 'jsonpath={.data.Corefile}' >"${corefile}.orig" 2>>"${LOG_FILE}" ||
    die "读不到 CoreDNS 的配置"
  awk 'skip == 1 { if ($0 ~ /}/) skip = 0; next }
       $1 == "forward" { if ($0 ~ /{[[:space:]]*$/) skip = 1; next }
       { print }' "${corefile}.orig" >"${corefile}"
  kubectl -n kube-system create configmap coredns --from-file=Corefile="${corefile}" --dry-run=client -o yaml |
    kubectl apply -f - >>"${LOG_FILE}" 2>&1 || die "更新 CoreDNS 配置失败"
  run kubectl -n kube-system rollout restart deploy/coredns
}

# ---------------------------------------------------------------- MatrSpace 内核

install_matrspace() {
  local registry="${REGISTRY:-${IMAGE_REGISTRY}}" sans ip
  kubectl create namespace "${KERNEL_NS}" --dry-run=client -o yaml | kubectl apply -f - >>"${LOG_FILE}" 2>&1
  info "安装 CRD"
  run kubectl apply --server-side --force-conflicts -f "${BUNDLE_DIR}/manifests/crds/"

  info "签发入口证书（自签根 CA：${PKI_DIR}/ca.crt）"
  sans="--dns=localhost --dns=matr-apiserver.${KERNEL_NS}.svc --ip=127.0.0.1"
  [ -n "${ADVERTISE_ADDRESS}" ] && sans="${sans} --ip=${ADVERTISE_ADDRESS}"
  [ -n "${NODE_NAME}" ] && sans="${sans} --dns=${NODE_NAME}"
  local host
  host="$(printf '%s' "${EXTERNAL_URL}" | sed -E 's#^https://##; s#[:/].*$##')"
  [ -n "${host}" ] && if printf '%s' "${host}" | grep -Eq '^[0-9.]+$'; then sans="${sans} --ip=${host}"; else sans="${sans} --dns=${host}"; fi
  IFS=',' read -r -a extra <<<"${EXTRA_SANS}"
  for ip in "${extra[@]:-}"; do
    [ -n "${ip}" ] || continue
    if printf '%s' "${ip}" | grep -Eq '^[0-9.]+$'; then sans="${sans} --ip=${ip}"; else sans="${sans} --dns=${ip}"; fi
  done
  # shellcheck disable=SC2086
  run "${MATRCTL}" pki ingress-cert --out "${PKI_DIR}" ${sans}
  kubectl -n "${KERNEL_NS}" create secret tls matr-apiserver-tls --cert "${PKI_DIR}/tls.crt" --key "${PKI_DIR}/tls.key" \
    --dry-run=client -o yaml | kubectl apply -f - >>"${LOG_FILE}" 2>&1 || die "写入入口证书失败"

  info "安装内核 chart（matr-apiserver、matr-controller-manager）"
  run "${HELM}" upgrade --install matrspace "${BUNDLE_DIR}/charts/matrspace.tgz" -n "${KERNEL_NS}" \
    --set global.imageRegistry="${registry}" \
    --set apiserver.tls.secretName=matr-apiserver-tls \
    --set apiserver.service.type=NodePort --set apiserver.service.nodePort="${NODE_PORT}" \
    --set apiserver.externalURL="${EXTERNAL_URL}" \
    --wait --timeout 10m
  retry 60 5 kubectl get clusters.cluster.matrspace.com host -o 'jsonpath={.spec.clusterID}' ||
    die "hub 没有注册为平台集群（kubectl -n ${KERNEL_NS} logs deploy/matr-controller-manager）"
  retry 60 5 kubectl wait --for=condition=Ready clusters.cluster.matrspace.com/host --timeout=5s ||
    warn "平台集群 host 还没有 Ready，稍后用 kubectl get pcl 查看"

  info "创建管理员 ${ADMIN_USER}"
  local pwfile="${ADMIN_PASSWORD_OUT}"
  if [ -n "${ADMIN_PASSWORD_FILE}" ]; then
    [ -r "${ADMIN_PASSWORD_FILE}" ] || die "读不到 ${ADMIN_PASSWORD_FILE}"
    head -n 1 "${ADMIN_PASSWORD_FILE}" >"${pwfile}.tmp"
    mv "${pwfile}.tmp" "${pwfile}"
  elif [ ! -s "${pwfile}" ]; then
    random_password >"${pwfile}"
  fi
  chmod 0600 "${pwfile}"
  run "${MATRCTL}" user create "${ADMIN_USER}" --display-name "Administrator" --global-role platform-admin --password-file "${pwfile}"
}

verify_install() {
  local url="https://${ADVERTISE_ADDRESS}:${NODE_PORT}"
  retry 30 2 curl -fsS --cacert "${PKI_DIR}/ca.crt" -o /dev/null "${url}/login" || die "访问 ${url}/login 失败"
  if [ "${SKIP_VERIFY}" = 1 ]; then return; fi
  info "端到端自检（tools/smoke-hub.sh）"
  if bash "${BUNDLE_DIR}/tools/smoke-hub.sh" --url "${url}" --user "${ADMIN_USER}" --password-file "${ADMIN_PASSWORD_OUT}" \
    --cacert "${PKI_DIR}/ca.crt" --image "${PAUSE_IMAGE}" >>"${LOG_FILE}" 2>&1; then
    info "自检通过"
  else
    die "端到端自检没有通过（日志末尾有逐项结果）"
  fi
}

summary() {
  cat <<EOF

${GREEN}${BOLD}MatrSpace ${VERSION} 已就绪。${RESET}

  控制台     ${EXTERNAL_URL}/console/
  用户名     ${ADMIN_USER}
  初始口令   ${ADMIN_PASSWORD_OUT}（${PASSWORD_HINT}）
  根证书     ${PKI_DIR}/ca.crt（浏览器提示不受信任时导入它）
  kubectl    ${KUBECONFIG_HINT}
  日志       ${LOG_FILE}

这是预览版（alpha）：不承诺升级到下一版本，不建议承载生产负载。
EOF
}

# ---------------------------------------------------------------- 入口

if [ "${MODE}" = push ]; then
  push_images
  exit 0
fi

if [ "${MODE}" = existing ]; then
  [ -w "$(pwd)" ] || { echo "当前目录 $(pwd) 不可写：换到可写的目录再运行 $0（口令、证书与日志写在当前目录）" >&2; exit 1; }
  have curl || { echo "需要 curl" >&2; exit 1; }
  LOG_FILE="$(pwd)/matrspace-install.log"
  : >"${LOG_FILE}"
  STEPS=4
  [ -r "${KUBECONFIG_PATH}" ] || die "读不到 kubeconfig ${KUBECONFIG_PATH}"
  export KUBECONFIG="${KUBECONFIG_PATH}"
  HELM="${BUNDLE_DIR}/bin/helm"
  MATRCTL="${BUNDLE_DIR}/bin/matrctl"
  KUBECTL="$(command -v kubectl || echo "${BUNDLE_DIR}/k8s/kubectl")"
  kubectl() { "${KUBECTL}" "$@"; }
  PKI_DIR="$(pwd)/matrspace-pki"
  ADMIN_PASSWORD_OUT="$(pwd)/matrspace-admin-password"
  PASSWORD_HINT="只有当前用户可读；请妥善保管"
  KUBECONFIG_HINT="${KUBECONFIG_PATH}"
  step "检查已有集群"
  ver="$(kubectl version -o json 2>>"${LOG_FILE}" | awk -F'"' '/"serverVersion"/ {s=1} s && /"gitVersion"/ {print $4; exit}')"
  [ -n "${ver}" ] || die "连不上集群（kubectl version）"
  version_ge "${ver#v}" 1.36 || die "Kubernetes ${ver} 低于 1.36：受限 impersonation 不可用，网关无法代理（总体设计 7.1）"
  info "Kubernetes ${ver}"
  if [ -z "${ADVERTISE_ADDRESS}" ]; then
    ADVERTISE_ADDRESS="$(kubectl get nodes -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}' 2>>"${LOG_FILE}")"
  fi
  NODE_NAME=""
  [ -n "${EXTERNAL_URL}" ] || EXTERNAL_URL="https://${ADVERTISE_ADDRESS}:${NODE_PORT}"
  if [ "${ASSUME_YES}" = 0 ] && [ -t 0 ]; then
    printf '将把 MatrSpace %s 装到 %s 所指的集群，入口 %s。继续？[y/N] ' "${VERSION}" "${KUBECONFIG_PATH}" "${EXTERNAL_URL}"
    read -r ans
    case "${ans}" in y | Y | yes) ;; *) echo "已取消"; exit 1 ;; esac
  fi
  step "安装 MatrSpace 内核"
  install_matrspace
  step "检查入口"
  SKIP_VERIFY=1
  verify_install
  step "完成"
  summary
  exit 0
fi

# 全新主机模式。
mkdir -p "$(dirname "${LOG_FILE}")"
: >"${LOG_FILE}" 2>/dev/null || { echo "需要 root：sudo ./install.sh" >&2; exit 1; }
chmod 0600 "${LOG_FILE}"
echo "MatrSpace ${VERSION} 一键部署 · 日志 ${LOG_FILE}"
echo "开始于 $(date -Is)" >>"${LOG_FILE}"

step "校验离线包"
(cd "${BUNDLE_DIR}" && sha256sum --quiet -c SHA256SUMS >>"${LOG_FILE}" 2>&1) || die "离线包内容与 SHA256SUMS 不符，请重新下载"
info "离线包完整（${VERSION}）"

step "预检"
preflight_host
[ -n "${EXTERNAL_URL}" ] || EXTERNAL_URL="https://${ADVERTISE_ADDRESS}:${NODE_PORT}"
case "${EXTERNAL_URL}" in https://*) ;; *) die "--external-url 必须是 https 地址" ;; esac
info "入口地址 ${EXTERNAL_URL}"
if [ "${ASSUME_YES}" = 0 ] && [ -t 0 ]; then
  if [ "${REINSTALL}" = 1 ]; then
    printf '将更新这台主机上的 MatrSpace 到 %s（Kubernetes 不动）。继续？[y/N] ' "${VERSION}"
  else
    printf '将在这台主机上安装 Kubernetes %s、Cilium %s 与 MatrSpace %s（会关闭 swap、改内核参数、把 SELinux 改为 permissive、停用 firewalld）。继续？[y/N] ' \
      "${KUBERNETES_VERSION}" "${CILIUM_VERSION}" "${VERSION}"
  fi
  read -r ans
  case "${ans}" in y | Y | yes) ;; *) echo "已取消，没有改动这台主机"; exit 1 ;; esac
fi

export KUBECONFIG=/etc/kubernetes/admin.conf
export PATH="/usr/local/bin:/usr/local/sbin:${PATH}"
HELM=/usr/local/bin/helm
MATRCTL=/usr/local/bin/matrctl
PKI_DIR="${STATE_DIR}/pki"
ADMIN_PASSWORD_OUT="${STATE_DIR}/admin-password"
PASSWORD_HINT="只有 root 可读；请妥善保管"
KUBECONFIG_HINT="sudo kubectl ...（/etc/kubernetes/admin.conf，已复制到 /root/.kube/config）"
mkdir -p "${STATE_DIR}"
chmod 0700 "${STATE_DIR}"

write_state() { # write_state <in-progress|complete>：uninstall.sh 据此识别本工具装的主机
  cat >"${STATE_DIR}/install.env" <<EOF
# MatrSpace 一键部署的记录（uninstall.sh 读取）。
MATRSPACE_VERSION=${VERSION}
MODE=host
INSTALL_STATE=$1
ADVERTISE_ADDRESS=${ADVERTISE_ADDRESS}
NODE_NAME=${NODE_NAME}
NODE_PORT=${NODE_PORT}
EXTERNAL_URL=${EXTERNAL_URL}
KUBERNETES_VERSION=${KUBERNETES_VERSION}
UPDATED_AT=$(date -Is)
EOF
}

if [ "${REINSTALL}" = 0 ]; then
  # 在改动主机之前写下记录：中途失败时 uninstall.sh 也能清理。
  write_state in-progress
  step "准备主机"
  prepare_host
  step "安装 containerd ${CONTAINERD_VERSION} 与 Kubernetes ${KUBERNETES_VERSION} 的二进制"
  install_runtime
  step "导入镜像"
  import_images
  step "初始化 Kubernetes（kubeadm，单节点）"
  kubeadm_init
  step "安装网络插件 Cilium ${CILIUM_VERSION}"
  install_cilium
else
  STEP=4
  step "更新二进制与镜像"
  run install -m 0755 "${BUNDLE_DIR}/bin/matrctl" /usr/local/bin/matrctl
  run install -m 0755 "${BUNDLE_DIR}/bin/helm" /usr/local/bin/helm
  import_images
  STEP=6
fi

step "安装 MatrSpace ${VERSION}"
install_matrspace

step "检查"
verify_install
write_state complete

step "完成"
echo "结束于 $(date -Is)" >>"${LOG_FILE}"
summary
