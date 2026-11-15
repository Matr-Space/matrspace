#!/usr/bin/env bash
# 在虚拟机上以 root 运行：把一台干净的一级系统主机准备成 kubeadm 能直接 init / join 的状态。
# 这一步在 RemoteMachine 的流程之外（RemoteMachine 不准备主机，CABPK 的引导数据假定 kubeadm、
# kubelet、containerd 已在主机上）。对应 RFC 0004 里主机 agent 的 Remediate 与 StageArtifacts。
# 参数：$1 = 放着缓存文件的目录（push-host.sh 复制过来的）
set -o errexit -o nounset -o pipefail
# Rocky 9 的 sudo 用 secure_path，不含 /usr/local/bin（containerd、ctr、crictl 在那里）
export PATH=/usr/local/sbin:/usr/local/bin:${PATH}

SRC="$1"
. "${SRC}/versions.env"
. /etc/os-release
echo "== ${PRETTY_NAME} $(uname -r)"

# 1. 系统包（软件源是 hack/lab 配好的国内镜像站）
case "${ID}" in
  ubuntu | debian)
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -q
    apt-get install -y -q conntrack socat ethtool iptables nftables ipset apparmor curl
    ;;
  rocky)
    dnf install -y -q conntrack-tools socat ethtool iptables-nft nftables ipset iproute-tc tar curl
    ;;
  *) echo "不支持的系统 ${ID}" >&2; exit 1 ;;
esac

# 2. 内核模块、sysctl、swap、SELinux、防火墙
cat >/etc/modules-load.d/v01-k8s.conf <<'EOF'
overlay
br_netfilter
EOF
modprobe overlay
modprobe br_netfilter
cat >/etc/sysctl.d/99-v01-k8s.conf <<'EOF'
net.ipv4.ip_forward = 1
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1
EOF
sysctl --system >/dev/null
swapoff -a
sed -ri 's/^([^#].*[[:space:]]swap[[:space:]].*)$/# \1/' /etc/fstab
if command -v getenforce >/dev/null 2>&1 && [ "$(getenforce)" != Disabled ]; then
  setenforce 0 || true
  sed -ri 's/^SELINUX=.*/SELINUX=permissive/' /etc/selinux/config
fi
if systemctl is-active --quiet firewalld 2>/dev/null; then
  systemctl disable --now firewalld
fi

# 3. containerd、runc、CNI 插件、crictl（上游静态二进制，sha256 已在服务器上核对）
tar -xzf "${SRC}/containerd-${CONTAINERD_VERSION}-linux-amd64.tar.gz" -C /usr/local
install -m 0755 "${SRC}/runc.amd64" /usr/local/sbin/runc
mkdir -p /opt/cni/bin /etc/cni/net.d
tar -xzf "${SRC}/cni-plugins-linux-amd64-${CNI_PLUGINS_VERSION}.tgz" -C /opt/cni/bin
tar -xzf "${SRC}/crictl-${CRICTL_VERSION}-linux-amd64.tar.gz" -C /usr/local/bin
install -m 0644 "${SRC}/containerd.service" /etc/systemd/system/containerd.service
mkdir -p /etc/containerd
/usr/local/bin/containerd config default >/etc/containerd/config.toml
# kubelet 默认 systemd cgroup 驱动；沙箱镜像与 kubeadm 1.36 / 1.37 期望的一致
sed -i "s#SystemdCgroup = false#SystemdCgroup = true#; s#sandbox = '.*'#sandbox = '${PAUSE_IMAGE}'#" /etc/containerd/config.toml
grep -q "SystemdCgroup = true" /etc/containerd/config.toml || {
  # containerd 2.x 的默认配置里没有这一行时补上
  sed -i "/\[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options\]/a\            SystemdCgroup = true" /etc/containerd/config.toml
}
cat >/etc/crictl.yaml <<'EOF'
runtime-endpoint: unix:///run/containerd/containerd.sock
image-endpoint: unix:///run/containerd/containerd.sock
timeout: 10
EOF
systemctl daemon-reload
systemctl enable --now containerd

# 4. kubeadm、kubelet、kubectl：各版本放在 /opt/v01/k8s/<版本>/，/usr/bin 下的链接指向当前版本
for v in ${K8S_VERSIONS_STAGED}; do
  install -d "/opt/v01/k8s/${v}"
  for b in kubeadm kubelet kubectl; do
    install -m 0755 "${SRC}/k8s/${v}/${b}" "/opt/v01/k8s/${v}/${b}"
  done
done
cat >/usr/local/sbin/v01-use-k8s <<'EOF'
#!/bin/sh
# 用法：v01-use-k8s <版本>，把 /usr/bin 下的 kubeadm、kubelet、kubectl 指向 /opt/v01/k8s/<版本>/
set -e
[ -x "/opt/v01/k8s/$1/kubeadm" ] || { echo "没有 /opt/v01/k8s/$1" >&2; exit 1; }
for b in kubeadm kubelet kubectl; do ln -sfn "/opt/v01/k8s/$1/$b" "/usr/bin/$b"; done
echo "$1" >/opt/v01/k8s/current
EOF
chmod 0755 /usr/local/sbin/v01-use-k8s
/usr/local/sbin/v01-use-k8s "${K8S_VERSION}"
install -m 0644 "${SRC}/kubelet.service" /etc/systemd/system/kubelet.service
install -d /etc/systemd/system/kubelet.service.d
install -m 0644 "${SRC}/10-kubeadm.conf" /etc/systemd/system/kubelet.service.d/10-kubeadm.conf
systemctl daemon-reload
systemctl enable kubelet

# 5. 镜像：导入服务器上按 digest 拉好的归档，再逐个核对 digest
ctr -n k8s.io images import --platform linux/amd64 "${SRC}/workload.tar" >/dev/null
bad=0
while read -r ref digest; do
  got="$(ctr -n k8s.io images ls "name==${ref}" | awk 'NR==2{print $3}')"
  if [ "${got}" != "${digest}" ]; then
    echo "digest 不符 ${ref}：${got:-无} != ${digest}" >&2
    bad=1
  fi
done <"${SRC}/workload.lock"
[ "${bad}" = 0 ]

# 6. 记录
cat >/etc/v01-prep.env <<EOF
PREPARED_AT=$(date -u +%FT%TZ)
OS="${PRETTY_NAME}"
KERNEL=$(uname -r)
CONTAINERD=$(/usr/local/bin/containerd --version | awk '{print $3}')
RUNC=$(/usr/local/sbin/runc --version | awk 'NR==1{print $3}')
K8S_ACTIVE=${K8S_VERSION}
K8S_STAGED="${K8S_VERSIONS_STAGED}"
EOF
cat /etc/v01-prep.env
crictl images | awk 'NR>1{print $1":"$2}' | sort | tr '\n' ' '
echo
