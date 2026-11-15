#!/usr/bin/env bash
# 第二段（升级与重入）的 Cluster API 对象。与第一段的 manifests/render.sh 相同的部分：RemoteCluster、
# 按池认领的 RemoteMachineTemplate、PooledRemoteMachine 与 SSH 密钥 Secret、kube-vip、清理脚本（第 3 版）。
# 不同的部分：
#  - 版本可选（K8S_VERSION），主机上的二进制按 upgrade/files/v01-pre-kubeadm.sh 的规则切换；
#  - 可钉住 etcd 补丁版本（ETCD_TAG → clusterConfiguration.etcd.local.imageTag，RFC 0004 §8.2 候选 A）；
#  - 同机重置重入：KubeadmControlPlane 三副本时 maxSurge=0；MachineDeployment maxSurge=0、maxUnavailable=1
#    （总体设计 4.5）。池里没有空闲主机，被删除的 Machine 释放的主机就是新 Machine 唯一能认领的主机；
#  - 工作节点的引导模板按版本命名（<集群>-md-<版本>），文件 /etc/v01/k8s-version 写版本；
#  - 不再放第一段的 S2 探针段落。
# 用法：
#   render.sh cluster <命名空间> <集群名> <控制面池 名字=地址,...> <工作节点池 名字=地址,...|-> > 输出
#   render.sh mdtemplate <命名空间> <集群名> <版本> > 输出      （升级工作节点池时新建的引导模板）
#   render.sh mhc <命名空间> <集群名> > 输出                     （RFC 0004 §12.4 判定标准 5 用的健康检查）
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../env.sh"

ind() { sed "s/^/$(printf '%*s' "$1" '')/"; }
tname() { echo "$1" | tr '.' '-'; }

PRE="$(cat "${SPIKE}/upgrade/files/v01-pre-kubeadm.sh")"
POST="$(cat "${SPIKE}/manifests/files/v01-post-kubeadm.sh")"
CLEAN="$(cat "${SPIKE}/manifests/files/v01-cleanup.sh")"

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
}

mdtemplate() {
  local ns="$1" c="$2" v="$3"
  cat <<EOF
apiVersion: bootstrap.cluster.x-k8s.io/v1beta2
kind: KubeadmConfigTemplate
metadata:
  name: ${c}-md-$(tname "${v}")
  namespace: ${ns}
spec:
  template:
    spec:
      joinConfiguration:
$(node_registration | ind 8)
      files:
$(common_files | ind 6)
      - path: /etc/v01/k8s-version
        owner: root:root
        permissions: "0644"
        content: "${v}"
      preKubeadmCommands:
      - /usr/local/sbin/v01-pre-kubeadm.sh
      postKubeadmCommands:
      - /usr/local/sbin/v01-post-kubeadm.sh
EOF
}

pool_entries() {
  local ns="$1" pool="$2" list="$3" item name addr key
  key="$(base64 -w0 <"${SSH_KEY}")"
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
  namespace: ${ns}
type: Opaque
data:
  value: ${key}
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: PooledRemoteMachine
metadata:
  name: ${name}
  namespace: ${ns}
spec:
  pool: ${pool}
  machine:
    address: ${addr}
    port: 22
    user: ${SSH_USER}
    useSudo: true
    cleanUpCommands:
    - /usr/local/sbin/v01-cleanup.sh
    sshKeyRef:
      name: ssh-${name}
EOF
  done
}

cluster() {
  local NS="$1" CLUSTER="$2" CP_POOL="$3" WK_POOL="$4"
  local CP_REPLICAS="${CP_REPLICAS:-3}" MD_REPLICAS="${MD_REPLICAS:-1}"
  local VIP_MANIFEST etcd_block="" surge=1
  VIP_MANIFEST="$(cat "${SPIKE}/manifests/kube-vip.yaml")"
  if [ -n "${ETCD_TAG:-}" ]; then
    etcd_block="$(printf 'clusterConfiguration:\n  etcd:\n    local:\n      imageTag: "%s"\n' "${ETCD_TAG}")"
  fi
  if [ "${CP_REPLICAS}" -ge 3 ]; then surge=0; fi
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
apiVersion: controlplane.cluster.x-k8s.io/v1beta2
kind: KubeadmControlPlane
metadata:
  name: ${CLUSTER}-cp
  namespace: ${NS}
spec:
  replicas: ${CP_REPLICAS}
  version: ${K8S_VERSION}
  rollout:
    strategy:
      type: RollingUpdate
      rollingUpdate:
        maxSurge: ${surge}
  machineTemplate:
    spec:
      infrastructureRef:
        apiGroup: infrastructure.cluster.x-k8s.io
        kind: RemoteMachineTemplate
        name: ${CLUSTER}-cp
  kubeadmConfigSpec:
$(printf '%s\n' "${etcd_block}" | grep . | ind 4 || true)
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
EOF
  pool_entries "${NS}" "${CLUSTER}-cp" "${CP_POOL}"
  [ "${WK_POOL}" != - ] || return 0
  cat <<EOF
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
$(mdtemplate "${NS}" "${CLUSTER}" "${K8S_VERSION}")
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineDeployment
metadata:
  name: ${CLUSTER}-md
  namespace: ${NS}
spec:
  clusterName: ${CLUSTER}
  replicas: ${MD_REPLICAS}
  rollout:
    strategy:
      type: RollingUpdate
      rollingUpdate:
        maxSurge: 0
        maxUnavailable: 1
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
          name: ${CLUSTER}-md-$(tname "${K8S_VERSION}")
      infrastructureRef:
        apiGroup: infrastructure.cluster.x-k8s.io
        kind: RemoteMachineTemplate
        name: ${CLUSTER}-md
EOF
  pool_entries "${NS}" "${CLUSTER}-md" "${WK_POOL}"
}

mhc() {
  local ns="$1" c="$2"
  cat <<EOF
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineHealthCheck
metadata:
  name: ${c}-cp
  namespace: ${ns}
spec:
  clusterName: ${c}
  selector:
    matchLabels:
      cluster.x-k8s.io/control-plane: ""
  checks:
    nodeStartupTimeoutSeconds: 600
    unhealthyNodeConditions:
    - type: Ready
      status: Unknown
      timeoutSeconds: 60
    - type: Ready
      status: "False"
      timeoutSeconds: 60
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineHealthCheck
metadata:
  name: ${c}-md
  namespace: ${ns}
spec:
  clusterName: ${c}
  selector:
    matchLabels:
      cluster.x-k8s.io/deployment-name: ${c}-md
  checks:
    nodeStartupTimeoutSeconds: 600
    unhealthyNodeConditions:
    - type: Ready
      status: Unknown
      timeoutSeconds: 60
    - type: Ready
      status: "False"
      timeoutSeconds: 60
EOF
}

sub="$1"
shift
case "${sub}" in
  cluster) cluster "$@" ;;
  mdtemplate) mdtemplate "$@" ;;
  mhc) mhc "$@" ;;
  *) echo "不认识的子命令 ${sub}" >&2; exit 2 ;;
esac
