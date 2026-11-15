#!/usr/bin/env bash
# 生成一个工作负载集群的 Cluster API 对象：Cluster、RemoteCluster、KubeadmControlPlane（kubeadm）、
# MachineDeployment、两个 RemoteMachineTemplate（按池认领）、PooledRemoteMachine 与 SSH 密钥 Secret。
# 用法：render.sh <命名空间> <集群名> <控制面池的“名字=地址”,...> <工作节点池的“名字=地址”,...> > 输出
#
# 全部是上游公开的 API，没有改上游代码。集成上要补的三处都用 CABPK 的 files 与前后命令完成：
#  1. 节点 IP（以及 PROVIDER_ID_ARG=1 时 kubelet 的 --provider-id，值为 RemoteMachine 写的
#     remote-machine://<地址>:<端口>）：CABPK 的模板对每台机器相同、RemoteMachine 不做 jinja 渲染，
#     所以模板里放占位符，由 preKubeadmCommands 按本机地址替换。PROVIDER_ID_ARG=0 时不设 --provider-id，
#     由 k0smotron 的 ProviderIDController 按地址匹配后补写 Node 的 spec.providerID；
#  2. kube-vip 的网卡名同样在主机上替换；首台控制面在 init 期间用 super-admin.conf（kubeadm ≥ 1.29）；
#  3. 清理：RemoteMachine 对非 k0s 的引导只执行 cleanUpCommands，这里指向 files 写下的 v01-cleanup.sh。
# 另放进了 RemoteMachine 不处理的段落（bootCommands、users、ntp、diskSetup、mounts），用来判定 S2。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../env.sh"

NS="$1"
CLUSTER="$2"
CP_POOL="$3"
WK_POOL="$4"
CP_REPLICAS="${CP_REPLICAS:-1}"
MD_REPLICAS="${MD_REPLICAS:-1}"
CLEANUP_MODE="${CLEANUP_MODE:-ssh}" # ssh：cleanUpCommands 走 SSH；hook：不写 cleanUpCommands（见 s3/）
PROVIDER_ID_ARG="${PROVIDER_ID_ARG:-1}"

ind() { sed "s/^/$(printf '%*s' "$1" '')/"; }

KEY_B64="$(base64 -w0 <"${SSH_KEY}")"
VIP_MANIFEST="$(cat "${SPIKE}/manifests/kube-vip.yaml")"
PRE="$(cat "${SPIKE}/manifests/files/v01-pre-kubeadm.sh")"
POST="$(cat "${SPIKE}/manifests/files/v01-post-kubeadm.sh")"
CLEAN="$(cat "${SPIKE}/manifests/files/v01-cleanup.sh")"

# S2 的探针段落：如果被执行，主机上会出现对应的痕迹（报告里逐条核对）
probe_sections() {
  cat <<'EOF'
bootCommands:
- "touch /var/tmp/v01-probe-bootcmd"
users:
- name: v01probe
  gecos: "v01 S2 probe"
  shell: /bin/sh
ntp:
  enabled: true
  servers:
  - 10.70.1.1
diskSetup:
  filesystems:
  - device: /dev/vdz
    filesystem: ext4
    label: v01probe
mounts:
- - tmpfs
  - /mnt/v01-probe
  - tmpfs
  - defaults,size=1m
  - "0"
  - "0"
EOF
}

common_files() {
  cat <<EOF
- path: /usr/local/sbin/v01-pre-kubeadm.sh
  owner: root:root
  permissions: "0755"
  content: |
$(printf '%s\n' "${PRE}" | ind 4)
- path: /usr/local/sbin/v01-post-kubeadm.sh
  owner: root:root
  permissions: "0755"
  content: |
$(printf '%s\n' "${POST}" | ind 4)
- path: /usr/local/sbin/v01-cleanup.sh
  owner: root:root
  permissions: "0755"
  content: |
$(printf '%s\n' "${CLEAN}" | ind 4)
EOF
}

node_registration() {
  cat <<'EOF'
nodeRegistration:
  kubeletExtraArgs:
  - name: node-ip
    value: "__V01_ADDR__"
EOF
  if [ "${PROVIDER_ID_ARG}" = 1 ]; then
    cat <<'EOF'
  - name: provider-id
    value: "remote-machine://__V01_ADDR__:22"
EOF
  fi
}

cat <<EOF
apiVersion: v1
kind: Namespace
metadata:
  name: ${NS}
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: Cluster
metadata:
  name: ${CLUSTER}
  namespace: ${NS}
spec:
  clusterNetwork:
    pods:
      cidrBlocks: ["${POD_CIDR}"]
    services:
      cidrBlocks: ["${SVC_CIDR}"]
  controlPlaneEndpoint:
    host: ${VIP}
    port: 6443
  controlPlaneRef:
    apiGroup: controlplane.cluster.x-k8s.io
    kind: KubeadmControlPlane
    name: ${CLUSTER}-cp
  infrastructureRef:
    apiGroup: infrastructure.cluster.x-k8s.io
    kind: RemoteCluster
    name: ${CLUSTER}
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: RemoteCluster
metadata:
  name: ${CLUSTER}
  namespace: ${NS}
spec:
  controlPlaneEndpoint:
    host: ${VIP}
    port: 6443
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: RemoteMachineTemplate
metadata:
  name: ${CLUSTER}-cp
  namespace: ${NS}
spec:
  template:
    spec:
      pool: ${CLUSTER}-cp
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: RemoteMachineTemplate
metadata:
  name: ${CLUSTER}-md
  namespace: ${NS}
spec:
  template:
    spec:
      pool: ${CLUSTER}-md
---
apiVersion: controlplane.cluster.x-k8s.io/v1beta2
kind: KubeadmControlPlane
metadata:
  name: ${CLUSTER}-cp
  namespace: ${NS}
spec:
  replicas: ${CP_REPLICAS}
  version: ${K8S_VERSION}
  machineTemplate:
    spec:
      infrastructureRef:
        apiGroup: infrastructure.cluster.x-k8s.io
        kind: RemoteMachineTemplate
        name: ${CLUSTER}-cp
  kubeadmConfigSpec:
    initConfiguration:
$(node_registration | ind 6)
    joinConfiguration:
$(node_registration | ind 6)
    files:
$(common_files | ind 4)
    - path: /etc/v01/kube-vip.yaml
      owner: root:root
      permissions: "0644"
      content: |
$(printf '%s\n' "${VIP_MANIFEST}" | ind 8)
    preKubeadmCommands:
    - /usr/local/sbin/v01-pre-kubeadm.sh
    postKubeadmCommands:
    - /usr/local/sbin/v01-post-kubeadm.sh
$(probe_sections | ind 4)
---
apiVersion: bootstrap.cluster.x-k8s.io/v1beta2
kind: KubeadmConfigTemplate
metadata:
  name: ${CLUSTER}-md
  namespace: ${NS}
spec:
  template:
    spec:
      joinConfiguration:
$(node_registration | ind 8)
      files:
$(common_files | ind 6)
      preKubeadmCommands:
      - /usr/local/sbin/v01-pre-kubeadm.sh
      postKubeadmCommands:
      - /usr/local/sbin/v01-post-kubeadm.sh
$(probe_sections | ind 6)
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineDeployment
metadata:
  name: ${CLUSTER}-md
  namespace: ${NS}
spec:
  clusterName: ${CLUSTER}
  replicas: ${MD_REPLICAS}
  selector:
    matchLabels: {}
  template:
    spec:
      clusterName: ${CLUSTER}
      version: ${K8S_VERSION}
      bootstrap:
        configRef:
          apiGroup: bootstrap.cluster.x-k8s.io
          kind: KubeadmConfigTemplate
          name: ${CLUSTER}-md
      infrastructureRef:
        apiGroup: infrastructure.cluster.x-k8s.io
        kind: RemoteMachineTemplate
        name: ${CLUSTER}-md
EOF

pool_entries() {
  local pool="$1" list="$2" item name addr
  IFS=, read -r -a items <<<"${list}"
  for item in "${items[@]}"; do
    name="${item%%=*}"
    addr="${item#*=}"
    cat <<EOF
---
apiVersion: v1
kind: Secret
metadata:
  name: ssh-${name}
  namespace: ${NS}
type: Opaque
data:
  value: ${KEY_B64}
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: PooledRemoteMachine
metadata:
  name: ${name}
  namespace: ${NS}
spec:
  pool: ${pool}
  machine:
    address: ${addr}
    port: 22
    user: ${SSH_USER}
    useSudo: true
EOF
    if [ "${CLEANUP_MODE}" = ssh ]; then
      cat <<'EOF'
    cleanUpCommands:
    - /usr/local/sbin/v01-cleanup.sh
EOF
    fi
    cat <<EOF
    sshKeyRef:
      name: ssh-${name}
EOF
  done
}
pool_entries "${CLUSTER}-cp" "${CP_POOL}"
pool_entries "${CLUSTER}-md" "${WK_POOL}"
